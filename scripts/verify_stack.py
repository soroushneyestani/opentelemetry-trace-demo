#!/usr/bin/env python3
"""Exercise a real Compose stack and verify Jaeger's public v3 trace data."""

import argparse
import base64
import binascii
import http.client
import ipaddress
import json
import os
from pathlib import Path
import platform
import re
import secrets
import subprocess
import time
from contextlib import contextmanager
from datetime import datetime, timezone


ROOT = Path(__file__).resolve().parents[1]
SERVICE = "otel-trace-demo"
ITEM = {"id": "demo", "name": "Synthetic item", "score": 7}
READY = {"status": "ready"}
SLOW = {"iterations": 120000, "total": 7200060000}
ID = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]{0,63}")
SERVICES = {"app", "collector", "jaeger"}


def require(condition, explanation):
    if not condition:
        raise RuntimeError(explanation)


def save_json(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(data, indent=2, sort_keys=True) + "\n", encoding="utf-8", newline="\n")


def command(log, *args, env=None, timeout=30):
    with log.open("a", encoding="utf-8") as stream:
        stream.write(f"$ {' '.join(args)}\n")
        stream.flush()
        try:
            process = subprocess.run(args, cwd=ROOT, env=env, capture_output=True, text=True,
                                     encoding="utf-8", errors="replace", timeout=timeout, check=False)
        except subprocess.TimeoutExpired as error:
            for partial in (error.stdout, error.stderr):
                if partial:
                    stream.write(partial.decode("utf-8", errors="replace") if isinstance(partial, bytes) else partial)
            stream.write("\ncommand timed out\n")
            raise
        stream.write(f"{process.stdout}{process.stderr}")
        stream.write(f"\nexit={process.returncode}\n")
    require(process.returncode == 0, f"{' '.join(args[:3])} failed. See commands.log.")
    return process.stdout


def request(port, path, headers=None, host="127.0.0.1"):
    with http_connection(host, port) as connection:
        connection.request("GET", path, headers=headers or {})
        return response(connection)


@contextmanager
def http_connection(host, port):
    connection = http.client.HTTPConnection(host, port, timeout=4)
    try:
        yield connection
    finally:
        connection.close()


def response(connection):
    reply = connection.getresponse()
    body = reply.read(2**20)
    require(len(body) < 2**20, "The HTTP response exceeds the verification limit.")
    return reply.status, {key.lower(): value for key, value in reply.getheaders()}, body


def poll(description, attempt, timeout=18):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        result = attempt()
        if result is not None:
            return result
        time.sleep(0.2)
    raise RuntimeError(f"Timed out waiting for {description}.")


def healthy(port, path, host="127.0.0.1"):
    try:
        status, headers, body = request(port, path, host=host)
    except (OSError, http.client.HTTPException):
        return None
    return (headers, body) if status == 200 else None


class Stack:
    def __init__(self, path, revision):
        self.path = path
        self.log = path / "commands.log"
        self.log.write_text("", encoding="utf-8")
        self.project = "oteldemo" + secrets.token_hex(7)
        self.revision = revision
        self.started = False
        self.env = {key: value for key, value in os.environ.items() if not key.startswith("COMPOSE_")}
        self.env.update(APP_PORT="0", JAEGER_PORT="0", TRACE_MODE="otlp",
                        TRACE_SAMPLE_RATIO="1", DEPLOYMENT_ENVIRONMENT="development",
                        COMPOSE_DISABLE_ENV_FILE="1")

    def run(self, *args, timeout=30):
        return command(self.log, *args, env=self.env, timeout=timeout)

    def compose(self, *args, timeout=30):
        return self.run("docker", "compose", "--project-name", self.project, "--file", "compose.yaml",
                        *args, timeout=timeout)

    def container(self, service):
        container = self.compose("ps", "--all", "--quiet", service).strip()
        require(re.fullmatch(r"[0-9a-f]{12,64}", container), f"Expected one container for {service}.")
        label = '{{index .Config.Labels "com.docker.compose.project"}}'
        origin = self.run("docker", "inspect", "--format", label, container).strip()
        require(origin == self.project, f"The {service} container is outside the test namespace.")
        return container

    def state(self, service):
        return json.loads(self.run("docker", "inspect", "--format", "{{json .State}}", self.container(service)))

    def port(self, service, internal):
        mapping = self.compose("port", service, str(internal)).strip()
        match = re.fullmatch(r"127\.0\.0\.1:(\d+)", mapping)
        require(match, f"{service} must be published only on IPv4 loopback.")
        return int(match.group(1))

    def app_ready(self):
        self.app_port = self.port("app", 8080)
        _, body = poll("application and SQLite readiness", lambda: healthy(self.app_port, "/healthz"))
        require(json.loads(body) == READY, "SQLite readiness returned unexpected data.")

    def jaeger_ready(self):
        self.jaeger_port = self.port("jaeger", 16686)
        poll("Jaeger query API", lambda: healthy(self.jaeger_port, "/api/v3/services"))
        headers, _ = poll("Jaeger UI", lambda: healthy(self.jaeger_port, "/"))
        require("text/html" in headers.get("content-type", ""), "Jaeger's UI did not return HTML.")

    def collector_ready(self):
        network_format = "{{json .NetworkSettings.Networks}}"
        addresses = json.loads(self.run("docker", "inspect", "--format", network_format,
                                        self.container("collector")))
        require(len(addresses) == 1 and all(name.startswith(self.project + "_") for name in addresses),
                "Collector is attached to a network outside the test namespace.")
        address = ipaddress.ip_address(next(iter(addresses.values()))["IPAddress"])
        require(address.version == 4 and address.is_private and not address.is_loopback,
                "Collector health check requires a private IPv4 bridge address.")
        headers, _ = poll("Collector health endpoint", lambda: healthy(13133, "/", str(address)))
        return {"http_status": 200, "content_type": headers.get("content-type", "")}

    def start(self):
        require(self.run("git", "rev-parse", "HEAD").strip() == self.revision,
                "The requested revision differs from the checked-out commit.")
        require(not self.run("git", "status", "--porcelain=v1", "--untracked-files=all").strip(),
                "Run this verifier from a clean checkout.")
        endpoint = self.run("docker", "context", "inspect", "--format",
                            '{{(index .Endpoints "docker").Host}}').strip()
        if not self.env.get("DOCKER_CONTEXT"):
            endpoint = self.env.get("DOCKER_HOST") or endpoint
        require(platform.system() == "Linux" and endpoint.startswith("unix:///"),
                "Full verification needs a Linux workstation with a local Docker socket.")
        versions = json.loads(self.run("docker", "version", "--format", "{{json .}}"))
        require(versions["Server"]["Os"] == "linux" and versions["Server"]["Arch"] == "amd64",
                "Expected a Linux/amd64 Docker Engine.")
        require(not self.compose("ps", "--all", "--quiet").strip(),
                "Compose project already has containers.")
        config = json.loads(self.compose("config", "--format", "json"))
        require(set(config["services"]) == SERVICES, "Unexpected services in the verifier stack.")
        for name, port in (("app", 8080), ("collector", None), ("jaeger", 16686)):
            service = config["services"][name]
            require(not any(service.get(key) for key in
                            ("container_name", "privileged", "network_mode", "pid", "ipc", "devices")),
                    f"{name} uses a container identity or host boundary outside the fixture.")
            bindings = service.get("ports", [])
            expected = port is not None
            require(len(bindings) == int(expected), f"Unexpected port exposure for {name}.")
            if expected:
                require(bindings[0].get("host_ip") == "127.0.0.1" and bindings[0]["target"] == port
                        and str(bindings[0].get("published", "0")) == "0",
                        f"Expected an ephemeral loopback binding for {name}.")
        self.started = True
        self.compose("up", "--detach", "--build", timeout=600)
        self.app_ready()
        self.jaeger_ready()
        collector = self.collector_ready()
        images = {}
        for name in sorted(SERVICES):
            identity = self.run("docker", "inspect", "--format", "{{.Image}}", self.container(name)).strip()
            images[name] = {"image_id": identity, "configured_image": config["services"][name].get("image")}
        return {
            "platform": platform.platform(),
            "runner_image": os.environ.get("ImageOS"),
            "runner_image_version": os.environ.get("ImageVersion"),
            "python": platform.python_version(),
            "docker": versions,
            "compose": self.run("docker", "compose", "version", "--short").strip(),
            "images": images,
            "collector_readiness": collector,
            "jaeger_ui": "HTTP 200 text/html",
            "host_bindings": {"app": self.app_port, "jaeger": self.jaeger_port, "host": "127.0.0.1"},
        }

    def logs(self, service="app"):
        return self.compose("logs", "--no-color", "--no-log-prefix", "--tail", "200", service)

    def close(self):
        if self.started:
            self.compose("down", "--timeout", "8", timeout=35)


def canonical_id(value, size):
    if value is None or value == "":
        return None
    require(isinstance(value, str), "Jaeger returned a non-string span identifier.")
    if re.fullmatch(rf"[0-9a-fA-F]{{{size * 2}}}", value):
        decoded = bytes.fromhex(value)
    else:
        try:
            decoded = base64.b64decode(value, validate=True)
        except (binascii.Error, ValueError) as error:
            raise RuntimeError("Jaeger returned an invalid span identifier.") from error
    require(len(decoded) == size, "Jaeger returned an identifier with the wrong length.")
    return decoded.hex() if any(decoded) else None


def attributes(element):
    return {entry["key"]: next(iter(entry["value"].values())) for entry in element.get("attributes", [])}


def trace_spans(document):
    spans = []
    for resource in document["result"]["resourceSpans"]:
        metadata = attributes(resource["resource"])
        spans.extend((span, metadata) for scope in resource.get("scopeSpans", [])
                     for span in scope.get("spans", []))
    return spans


def query_complete_trace(stack, trace_id):
    status, _, body = request(stack.jaeger_port, f"/api/v3/traces/{trace_id}")
    if status == 404:
        return None
    require(status == 200, f"Jaeger returned HTTP {status} for a trace query.")
    document = json.loads(body)
    return document if len(trace_spans(document)) >= 3 else None


def retrieve_trace(stack, trace_id):
    return poll(f"complete trace {trace_id} in Jaeger", lambda: query_complete_trace(stack, trace_id))


def validate_trace(document, trace_id, server_id, route, status, parent=None):
    slow = route == "/scenarios/slow"
    names = [f"GET {route}", "scenario.aggregate" if slow else "item.lookup",
             "SELECT aggregate" if slow else "SELECT items"]
    pairs = trace_spans(document)
    require(len(pairs) == 3 and {span["name"] for span, _ in pairs} == set(names),
            "Unexpected span set in Jaeger.")
    spans = {span["name"]: span for span, _ in pairs}
    expected_parent = parent
    prior_time = None
    seen_ids = set()
    for name, kind, number in zip(names, ("SERVER", "INTERNAL", "CLIENT"), (2, 1, 3), strict=True):
        span = spans[name]
        span_id = canonical_id(span["spanId"], 8)
        require(span_id and span_id not in seen_ids and canonical_id(span["traceId"], 16) == trace_id,
                "Span identifiers are missing, duplicated, or outside the expected trace.")
        require(span["kind"] in (number, f"SPAN_KIND_{kind}"), f"Unexpected kind for {name}.")
        require(canonical_id(span.get("parentSpanId"), 8) == expected_parent,
                f"Incorrect parent for {name}.")
        start, end = int(span["startTimeUnixNano"]), int(span["endTimeUnixNano"])
        require(0 < start <= end and (prior_time is None or prior_time[0] <= start <= end <= prior_time[1]),
                f"Invalid timing for {name}.")
        prior_time, expected_parent = (start, end), span_id
        seen_ids.add(span_id)
        code = span.get("status", {}).get("code", 0)
        codes = (2, "STATUS_CODE_ERROR") if status >= 500 else (0, "STATUS_CODE_UNSET")
        require(code in codes, f"Incorrect status for {name}.")

    server, database = spans[names[0]], spans[names[2]]
    require(canonical_id(server["spanId"], 8) == server_id, "The response does not identify the server span.")
    server_tags, db_tags = attributes(server), attributes(database)
    require(server_tags.get("http.request.method") == "GET" and server_tags.get("http.route") == route
            and int(server_tags["http.response.status_code"]) == status, "Server semantic attributes are invalid.")
    require(db_tags.get("db.system.name") == "sqlite" and db_tags.get("db.operation.name") == "SELECT"
            and (slow or db_tags.get("db.collection.name") == "items"), "Database semantic attributes are invalid.")
    for _, metadata in pairs:
        require(metadata.get("service.name") == SERVICE and metadata.get("service.version") == "0.1.0"
                and metadata.get("deployment.environment.name") == "development",
                "The observed trace has unexpected service resource attributes.")
    for span in spans.values():
        keys = set(attributes(span))
        require(not keys.intersection({"db.query.text", "db.statement", "url.full", "url.query", "url.path",
                                      "http.url", "http.target", "request.id", "db.connection_string"})
                and not any(key.startswith(("db.query.parameter.", "http.request.header."))
                            for key in keys), "A telemetry attribute violates the privacy contract.")
    if status >= 500:
        require(bool(db_tags.get("error.type")), "The database failure lacks an error classification.")
        exception = next((event for event in database.get("events", [])
                          if event["name"] == "exception"), None)
        require(exception and attributes(exception).get("exception.message") == "database operation failed",
                "The database exception must use the sanitized message.")
    return {"span_count": len(pairs), "database_ns": prior_time[1] - prior_time[0]}


def app_request(stack, path, code, expected=None, headers=None):
    status, reply, body = request(stack.app_port, path, headers=headers)
    payload = json.loads(body)
    require(status == code and (expected is None or payload == expected),
            f"Unexpected application response for {path.split('?')[0]}.")
    request_id = reply.get("x-request-id", "")
    trace_id, span_id = reply.get("x-trace-id", ""), reply.get("x-span-id", "")
    require(ID.fullmatch(request_id) and re.fullmatch(r"[0-9a-f]{32}", trace_id) and any(int(ch, 16) for ch in trace_id)
            and re.fullmatch(r"[0-9a-f]{16}", span_id) and any(int(ch, 16) for ch in span_id),
            "Application did not return usable correlation and span identifiers.")
    return {"request_id": request_id, "trace_id": trace_id, "span_id": span_id, "http_status": code}


def observe(stack, label, receipt, route, parent=None, forbidden=(), document=None):
    if document is None:
        document = retrieve_trace(stack, receipt["trace_id"])
    summary = validate_trace(document, receipt["trace_id"], receipt["span_id"], route,
                             receipt["http_status"], parent=parent)
    flattened = json.dumps(document)
    require(not any(marker in flattened for marker in (*forbidden, receipt["request_id"])),
            "A request-private value reached Jaeger.")
    save_json(stack.path / "traces" / f"{label}.json", document)
    return {**receipt, **summary, "trace_artifact": f"traces/{label}.json", "remote_parent": parent}


def verify_jaeger_reconnect(stack):
    # Query readiness can return before the existing Collector connection recovers.
    # The demo disables retries, so a probe sent during that gap can be lost.
    latest = None
    next_probe = 0.0
    attempts = 0

    def check():
        nonlocal latest, next_probe, attempts
        if latest is not None:
            document = query_complete_trace(stack, latest["trace_id"])
            if document is not None:
                observed = observe(stack, "jaeger_recovery", latest, "/items/{id}", document=document)
                return {**observed, "fresh_probe_count": attempts}
        if attempts < 12 and time.monotonic() >= next_probe:
            latest = app_request(stack, "/items/demo", 200, ITEM)
            attempts += 1
            next_probe = time.monotonic() + 1.25
        return None

    return poll("a fresh trace after the Collector reconnects to Jaeger", check, timeout=24)


def parse_logs(log):
    rows = []
    for line in log.splitlines():
        try:
            row = json.loads(line)
        except json.JSONDecodeError:
            continue
        if isinstance(row, dict):
            rows.append(row)
    return rows


def verify_application(stack, evidence):
    token = secrets.token_hex(8)
    auth, query, baggage, vendor = (f"demo_{label}_{token}" for label in ("auth", "query", "baggage", "vendor"))
    trace_id, parent = secrets.token_hex(16), secrets.token_hex(8)
    request_id = "request-" + token
    receipt = app_request(stack, "/items/demo?note=" + query, 200, ITEM, {
        "traceparent": f"00-{trace_id}-{parent}-00", "Tracestate": f"demo={vendor}",
        "Baggage": f"hint={baggage}", "Authorization": f"Bearer {auth}", "X-Request-ID": request_id,
    })
    require(receipt["trace_id"] == trace_id and receipt["request_id"] == request_id,
            "The valid remote context or accepted correlation ID was lost.")
    sensitive = (auth, query, baggage, vendor)
    cases = {"success": observe(stack, "success", receipt, "/items/{id}", parent=parent, forbidden=sensitive)}
    invalid_id = "invalid request identifier"
    failed = app_request(stack, "/items/overflow", 500, {"error": "database operation failed"}, {
        "traceparent": f"00-{trace_id}-0000000000000000-01", "X-Request-ID": invalid_id,
    })
    require(failed["trace_id"] != trace_id and failed["request_id"] != invalid_id,
            "The malformed context or request ID was accepted.")
    cases["database_failure"] = observe(stack, "database_failure", failed, "/items/{id}")
    for label, path, status, expected, route in (
        ("missing_item", "/items/missing", 404, None, "/items/{id}"),
        ("slow_sql", "/scenarios/slow", 200, SLOW, "/scenarios/slow"),
        ("database_recovery", "/items/demo", 200, ITEM, "/items/{id}"),
    ):
        request_receipt = app_request(stack, path, status, expected)
        cases[label] = observe(stack, label, request_receipt, route)
    require(len({case["trace_id"] for case in cases.values()}) == len(cases),
            "Independent HTTP requests should produce independent traces.")
    logs = parse_logs(stack.logs())
    for label, case in cases.items():
        require(any(row.get("event") == "request_complete" and row.get("request_id") == case["request_id"]
                    and row.get("trace_id") == case["trace_id"] and row.get("span_id") == case["span_id"]
                    for row in logs), f"Structured log correlation was not found for {label}.")
    require(not any(marker in json.dumps(logs) for marker in (*sensitive, invalid_id)),
            "A request-private value reached application logs.")
    evidence["cases"] = cases
    evidence["privacy"] = {"synthetic_header_url_baggage_tracestate_values_absent": True,
                           "request_ids_excluded_from_traces": True, "log_correlation_verified": True}


def verify_resilience(stack, evidence):
    stack.container("collector")
    stack.compose("stop", "--timeout", "6", "collector")
    require(not stack.state("collector")["Running"], "The owned Collector did not stop.")
    before = sum(row.get("event") == "trace_export_failed" for row in parse_logs(stack.logs()))
    during_collector = app_request(stack, "/items/demo", 200, ITEM)
    poll("sanitized application exporter failure", lambda: True if sum(
        row.get("event") == "trace_export_failed" for row in parse_logs(stack.logs())) > before else None)
    status, _, _ = request(stack.jaeger_port, f"/api/v3/traces/{during_collector['trace_id']}")
    require(status == 404, "A trace unexpectedly reached Jaeger while the Collector was stopped.")
    stack.compose("start", "collector")
    stack.collector_ready()
    restored = app_request(stack, "/items/demo", 200, ITEM)
    recovered_collector = observe(stack, "collector_recovery", restored, "/items/{id}")

    stack.container("jaeger")
    stack.compose("stop", "--timeout", "6", "jaeger")
    require(not stack.state("jaeger")["Running"], "The owned Jaeger did not stop.")
    during_jaeger = app_request(stack, "/items/demo", 200, ITEM)
    require(healthy(stack.jaeger_port, "/api/v3/services") is None,
            "The Jaeger query API remained reachable during its controlled shutdown.")
    stack.compose("start", "jaeger")
    stack.jaeger_ready()
    recovered_jaeger = verify_jaeger_reconnect(stack)

    tail = app_request(stack, "/items/demo", 200, ITEM)
    start = time.monotonic()
    stack.compose("stop", "--timeout", "8", "app", timeout=15)
    stop_seconds = time.monotonic() - start
    state = stack.state("app")
    require(not state["Running"] and state["ExitCode"] == 0 and not state["OOMKilled"]
            and stop_seconds < 15, "Graceful application termination exceeded its bound or failed.")
    flushed = observe(stack, "shutdown_tail_trace", tail, "/items/{id}")
    evidence["resilience"] = {
        "collector_unavailable": {"business_status": during_collector["http_status"],
                                  "jaeger_status": status, "app_export_error_logged": True},
        "collector_recovery": recovered_collector,
        "jaeger_unavailable": {"business_status": during_jaeger["http_status"], "query_api_reachable": False},
        "jaeger_recovery": recovered_jaeger,
        "graceful_shutdown": {"seconds": stop_seconds, "exit_code": state["ExitCode"], "tail_trace": flushed},
    }


@contextmanager
def owned_stack(arguments, evidence):
    arguments.output.mkdir(parents=True, exist_ok=True)
    stack = Stack(arguments.output, arguments.revision)
    evidence.update({"source_commit": arguments.revision, "project": stack.project,
                     "verified_on": datetime.now(timezone.utc).isoformat(), "status": "failed"})
    try:
        evidence["environment"] = stack.start()
        yield stack
    finally:
        stack.close()
        evidence["scoped_cleanup"] = True


def parser(description):
    options = argparse.ArgumentParser(description=description)
    options.add_argument("--output", type=Path, required=True, help="output directory for verification receipts")
    options.add_argument("--revision", required=True, help="exact lowercase commit SHA")
    return options


def validate_options(options, arguments):
    if not re.fullmatch(r"[0-9a-f]{40}", arguments.revision):
        options.error("--revision requires a full lowercase Git commit SHA")


def main():
    options = parser(__doc__)
    arguments = options.parse_args()
    validate_options(options, arguments)
    evidence = {}
    try:
        with owned_stack(arguments, evidence) as stack:
            verify_application(stack, evidence)
            verify_resilience(stack, evidence)
            application_log = stack.logs()
            (stack.path / "app.log").write_text(application_log, encoding="utf-8", newline="\n")
            startup = next((row for row in parse_logs(application_log) if row.get("event") == "app_started"), {})
            evidence["application_startup"] = startup
        evidence["status"] = "passed"
        return 0
    except (RuntimeError, subprocess.TimeoutExpired, OSError, http.client.HTTPException, ValueError, KeyError) as error:
        evidence["error"] = str(error)
        print(f"Stack verification failed: {error}")
        return 1
    finally:
        save_json(arguments.output / "integration.json", evidence)


if __name__ == "__main__":
    raise SystemExit(main())
