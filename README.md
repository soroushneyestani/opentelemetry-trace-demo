# OpenTelemetry Trace Demo

An independent demonstration using OpenTelemetry and Jaeger. One Go HTTP service queries an embedded SQLite database and sends telemetry through a Collector to Jaeger.

Follow an HTTP request through Go application code and a real SQLite query. OpenTelemetry exports the spans through a Collector to Jaeger, where you can compare an ordinary lookup, an actual SQL failure, and a bounded slow query. Structured logs connect each request ID to its trace and server span.

## Quickstart

Run these commands from the source checkout with Docker Engine, Compose v2, and Linux/amd64 containers. Use a unique Compose project name if the example name is in use.

```bash
docker compose -p trace-demo config --quiet
docker compose -p trace-demo up --build -d
curl --fail --retry 20 --retry-delay 1 --retry-connrefused http://127.0.0.1:8080/healthz
curl -i -H 'X-Request-ID: demo-success' http://127.0.0.1:8080/items/demo
curl -i -H 'X-Request-ID: demo-failure' http://127.0.0.1:8080/items/overflow
curl -i http://127.0.0.1:8080/scenarios/slow
docker compose -p trace-demo logs --no-log-prefix app
```

Open Jaeger at [127.0.0.1:16686](http://127.0.0.1:16686/). Select `otel-trace-demo` or insert the `X-Trace-ID` value into the trace URL `http://127.0.0.1:16686/trace/<trace-id>`. The exporter batches spans asynchronously, so allow a few seconds for the trace to appear. [Jaeger walkthrough](docs/JAEGER_GUIDE.md)

Remove this project's containers and network when finished.

```bash
docker compose -p trace-demo down
```

## Native application

Use Go 1.27.4. The default no-op tracing mode can run without Docker. Use `curl.exe` on Windows if PowerShell aliases `curl`.

```bash
go mod download
go test ./...
go run ./cmd/trace-demo
```

The embedded database is initialized on every start. The native listener defaults to `127.0.0.1:8080`. The OTLP example uses synthetic data and transient Jaeger storage. [Runtime configuration](docs/COMPOSE.md) · [Trace contract](docs/SPEC.md) · [Security and privacy](docs/SECURITY.md)

## Verification

Run `pwsh -NoProfile -File scripts/verify.ps1` for the native checks. The integration and benchmark tools create isolated Compose projects and verify traces against Jaeger's HTTP API. [Testing](docs/TESTING.md) · [Performance](docs/PERFORMANCE.md) · [Release evidence](docs/RELEASE_EVIDENCE.md) · [Documentation index](docs/README.md)

## Synthetic benchmark

The v0.1.0 baseline used Go 1.27.4, SQLite 3.54.1, OpenTelemetry SDK 1.47.0, Collector 0.166.0 and Jaeger 2.23.0 on a hosted Ubuntu 24.04 runner. Median throughput across three trials per mode was 2,413.10 requests/sec with the no-op provider and 2,109.22 requests/sec with OTLP enabled. The p99 moved from 4.980 ms to 4.993 ms (+0.26%). This small observed difference was untested for statistical significance. Latency and throughput depend on the workload and environment.

All 1,440 timed HTTP requests succeeded. Jaeger retrieval independently confirmed nine sampled traces during the benchmark. HTTP success describes application behavior. Trace delivery is separately checked using Jaeger, and delivery across the full workload was outside the measured scope. The synthetic timings apply to this fixture and environment. [Method, variability and per-trial results](docs/PERFORMANCE.md)

Jaeger uses in-memory storage. Backend outages, exporter queue saturation, and process restarts can result in trace loss. [Delivery and shutdown behavior](docs/ERROR_HANDLING.md)

This source is licensed under [MIT](LICENSE). [Third-party notices](THIRD_PARTY_NOTICES.md)
