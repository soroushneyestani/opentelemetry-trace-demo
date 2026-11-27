#!/usr/bin/env python3
"""Measure bounded HTTP/SQLite workloads with and without OTLP tracing."""

from concurrent.futures import ThreadPoolExecutor
import http.client
import json
import math
import os
from pathlib import Path
import re
import statistics
import subprocess
import threading
import time

from verify_stack import (ITEM, http_connection, observe, owned_stack, parse_logs, parser, require,
                          response, save_json, validate_options)


MODE_ORDER = (("off", "otlp"), ("otlp", "off"), ("off", "otlp"))
METRICS = ("throughput_rps", "p50_ms", "p95_ms", "p99_ms", "mean_ms", "error_rate")


def process_measurement(pid):
    if pid <= 0:
        return None
    try:
        proc = Path("/proc") / str(pid)
        stat = (proc / "stat").read_text(encoding="ascii").rpartition(") ")[2].split()
        ticks = int(stat[11]) + int(stat[12])
        status = (proc / "status").read_text(encoding="ascii")
        rss = re.search(r"(?m)^VmRSS:\s+(\d+) kB$", status)
        peak = re.search(r"(?m)^VmHWM:\s+(\d+) kB$", status)
        return {"cpu_ms": ticks * 1000 / os.sysconf("SC_CLK_TCK"),
                "rss_kib": int(rss[1]) if rss else None,
                "peak_rss_kib": int(peak[1]) if peak else None, "start_time_ticks": int(stat[19])}
    except (OSError, ValueError, IndexError):
        return None


def percentile(ordered, fraction):
    return ordered[math.ceil(len(ordered) * fraction) - 1]


def app_get(connection):
    connection.request("GET", "/items/demo")
    return response(connection)


def valid_headers(headers, mode):
    if mode == "off":
        return not (headers.get("x-trace-id") or headers.get("x-span-id"))
    trace_id, span_id = headers.get("x-trace-id", ""), headers.get("x-span-id", "")
    return bool(re.fullmatch(r"[0-9a-f]{32}", trace_id) and re.fullmatch(r"[0-9a-f]{16}", span_id)
                and int(trace_id, 16) and int(span_id, 16))


def good_response(result, mode):
    status, headers, body = result
    return status == 200 and json.loads(body) == ITEM and valid_headers(headers, mode)


def workload(port, pid, mode, requests, warmup, concurrency):
    window = {}

    def begin():
        window["initial"] = process_measurement(pid)
        window["start_ns"] = time.perf_counter_ns()
        window["deadline_ns"] = window["start_ns"] + 25_000_000_000

    barrier = threading.Barrier(concurrency, action=begin, timeout=15)

    def invoke():
        observations = []
        try:
            with http_connection("127.0.0.1", port) as connection:
                for _ in range(warmup // concurrency):
                    require(good_response(app_get(connection), mode), "Benchmark warm-up failed.")
                barrier.wait()
                for _ in range(requests // concurrency):
                    if time.perf_counter_ns() >= window["deadline_ns"]:
                        break
                    start = time.perf_counter_ns()
                    try:
                        result = app_get(connection)
                        success = good_response(result, mode)
                    except (OSError, ValueError, http.client.HTTPException):
                        observations.append((None, time.perf_counter_ns() - start))
                        break
                    observations.append((result[1] if success else None, time.perf_counter_ns() - start))
                return observations, time.perf_counter_ns()
        except (RuntimeError, OSError, ValueError, http.client.HTTPException, threading.BrokenBarrierError):
            barrier.abort()
            raise

    with ThreadPoolExecutor(max_workers=concurrency) as executor:
        workers = [executor.submit(invoke) for _ in range(concurrency)]
        completed = [worker.result() for worker in workers]
    elapsed = (max(end for _, end in completed) - window["start_ns"]) / 1e9
    final = process_measurement(pid)
    initial = window["initial"]
    if initial and final and initial["start_time_ticks"] == final["start_time_ticks"]:
        utilization = {"process_cpu_ms": final["cpu_ms"] - initial["cpu_ms"],
                       "rss_before_kib": initial["rss_kib"], "rss_after_kib": final["rss_kib"],
                       "process_peak_since_start_kib": final["peak_rss_kib"]}
    else:
        utilization = None
    measured = [measurement for observations, _ in completed for measurement in observations]
    latencies = sorted(duration / 1e6 for headers, duration in measured if headers is not None)
    successes = len(latencies)
    report = {
        "requested": requests,
        "completed_attempts": len(measured),
        "successes": successes,
        "failures": requests - successes,
        "error_rate": (requests - successes) / requests,
        "seconds": elapsed,
        "throughput_rps": successes / elapsed,
        "p50_ms": percentile(latencies, 0.50) if latencies else None,
        "p95_ms": percentile(latencies, 0.95) if latencies else None,
        "p99_ms": percentile(latencies, 0.99) if latencies else None,
        "mean_ms": statistics.fmean(latencies) if latencies else None,
        "process_measurements": utilization,
    }
    return report, measured


def benchmark_mode(stack, mode, pair, options):
    stack.env["TRACE_MODE"] = mode
    stack.compose("up", "--detach", "--no-deps", "--no-build", "--force-recreate", "app", timeout=45)
    stack.app_ready()
    process = stack.state("app")
    report, measured = workload(stack.app_port, process["Pid"], mode,
                                options.requests, options.warmup, options.concurrency)
    report.update({"pair": pair, "trace_mode": mode, "retained_traces": []})
    if report["failures"] or mode == "off":
        return report
    trace_ids = {headers["x-trace-id"] for headers, _ in measured}
    require(len(trace_ids) == options.requests, "Measured requests did not have unique local trace identifiers.")
    sample_indices = (0, len(measured) // 2, len(measured) - 1)
    for index, label in zip(sample_indices, ("first_connection", "middle_connection", "last_connection"), strict=True):
        headers, _ = measured[index]
        receipt = {"http_status": 200, "request_id": headers["x-request-id"],
                   "trace_id": headers["x-trace-id"], "span_id": headers["x-span-id"]}
        evidence = observe(stack, f"pair-{pair}-{label}", receipt, "/items/{id}")
        report["retained_traces"].append(evidence)
    logs = parse_logs(stack.compose("logs", "--no-color", "--no-log-prefix", "--tail", "1000", "app"))
    report["app_export_errors_logged"] = sum(row.get("event") == "trace_export_failed" for row in logs)
    report["unique_trace_headers"] = len(trace_ids)
    return report


def summarize(trials):
    modes = {}
    for mode in ("off", "otlp"):
        rows = [trial for trial in trials if trial["trace_mode"] == mode]
        modes[mode] = {}
        for metric in METRICS:
            fields = [trial[metric] for trial in rows]
            modes[mode][metric] = {"median": statistics.median(fields), "min": min(fields), "max": max(fields)}
    difference = {}
    for metric in METRICS:
        off = modes["off"][metric]["median"]
        otlp = modes["otlp"][metric]["median"]
        difference[metric] = {"otlp_minus_off": otlp - off,
                              "percentage_of_off": (otlp - off) / off * 100 if off else None}
    return modes, difference


def main():
    cli = parser(__doc__)
    cli.add_argument("--requests", type=int, default=240, help="measured requests per mode and pair")
    cli.add_argument("--warmup", type=int, default=24, help="warm-up requests per mode and pair")
    cli.add_argument("--concurrency", type=int, default=4, help="persistent connections per measurement")
    options = cli.parse_args()
    validate_options(cli, options)
    if not (1 <= options.concurrency <= 8 and 24 <= options.requests <= 600 and 4 <= options.warmup <= 80
            and options.requests % options.concurrency == options.warmup % options.concurrency == 0):
        cli.error("use 1–8 connections, 24–600 timed requests and 4–80 warm-up requests, evenly divided")
    evidence = {
        "fixture": "GET /items/demo against identical real SQLite seed rows",
        "modes": {"off": "no-op provider", "otlp": "ratio 1 with Collector and Jaeger"},
        "request_count_per_trial": options.requests,
        "warmup_count_per_trial": options.warmup,
        "connections": options.concurrency,
        "http_reuse": "Each worker retains its HTTP/1.1 connection from warm-up through measurement.",
        "percentiles": "Nearest-rank elapsed local HTTP round trips for successful requests.",
        "process_scope": "CPU ticks and RSS from the application process where visible. Peak RSS covers its lifetime.",
        "export_evidence": "Three measured requests per OTLP trial are retrieved from Jaeger after the timing window.",
        "trials": [],
    }
    try:
        with owned_stack(options, evidence) as stack:
            for pair, modes in enumerate(MODE_ORDER, start=1):
                for mode in modes:
                    report = benchmark_mode(stack, mode, pair, options)
                    evidence["trials"].append(report)
                    require(report["failures"] == 0, f"Pair {pair} {mode} did not complete all successful requests.")
                    if mode == "otlp":
                        require(len(report["retained_traces"]) == 3 and report["app_export_errors_logged"] == 0,
                                f"Pair {pair} failed the sampled export verification.")
        evidence["medians_and_spread"], evidence["otlp_overhead"] = summarize(evidence["trials"])
        evidence["status"] = "passed"
        return 0
    except (RuntimeError, OSError, subprocess.TimeoutExpired, ValueError, KeyError,
            http.client.HTTPException, threading.BrokenBarrierError) as error:
        evidence["error"] = str(error)
        print(f"Benchmark failed: {error}")
        return 1
    finally:
        save_json(options.output / "benchmark.json", evidence)


if __name__ == "__main__":
    raise SystemExit(main())
