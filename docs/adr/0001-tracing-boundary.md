# 0001 Trace one HTTP service and a real SQL workload

Accepted 2026-11-27.

Use Go 1.27.4, the OpenTelemetry Go API, SDK and OTLP HTTP exporter 1.47.0, and the pure-Go SQLite driver `modernc.org/sqlite` 1.63.0. The Go module mirror reports those released versions. The SQLite library executes real SQL without an extra server or C compiler, using deterministic synthetic records and one database connection. Its embedded boundary is one process. The Collector and Jaeger are separate telemetry processes.

Use the same SQL code with a no-op provider and with actual OTLP and collection for measurement. A numeric overflow exposes a real database failure without mutating fixtures. A bounded recursive SQL aggregate supplies a slower path without simulating latency. Request-local W3C propagation, typed status and fixed route templates make trace topology and failure independent of arbitrary IDs.

Use Collector core 0.166.0 with OTLP HTTP reception and OTLP gRPC export to Jaeger 2.23, with a loopback web UI and an internal telemetry network. Query Jaeger's supported HTTP v3 trace API to prove delivery. The SQLite driver and service are tested natively on Windows where available. The pinned Linux/amd64 Compose stack is verified on hosted Ubuntu when Docker is unavailable locally. [Go instrumentation](https://opentelemetry.io/docs/languages/go/instrumentation/) · [Database span conventions](https://opentelemetry.io/docs/specs/semconv/db/database-spans/) · [Collector configuration](https://opentelemetry.io/docs/collector/configuration/) · [Jaeger APIs](https://www.jaegertracing.io/docs/2.23/architecture/apis/)
