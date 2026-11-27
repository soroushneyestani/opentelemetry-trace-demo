# Architecture

```mermaid
flowchart LR
    Client --> API[Go HTTP API]
    API --> Operation[Application operation]
    Operation --> SQLite[(Embedded SQLite)]
    API -. bounded SDK export .-> Collector[OpenTelemetry Collector]
    Collector -. OTLP gRPC .-> Jaeger[Jaeger storage and query]
    Jaeger --> UI[Local Jaeger UI and API]
```

The request path waits for SQLite and the HTTP response. The OpenTelemetry Go SDK completes its spans as that work ends. A background processor sends sampled spans through OTLP HTTP/protobuf. The Collector receives and batches them, then exports through OTLP gRPC into Jaeger's in-memory store. Jaeger exposes its query API and visual timeline on one loopback host port.

| Area | Responsibility |
| --- | --- |
| `cmd/trace-demo` | Read explicit local settings, initialize dependencies, serve HTTP and coordinate shutdown. |
| `internal/demo` | HTTP route contracts, local request IDs and logs, application spans, SQLite fixtures and SQL client spans. |
| `internal/telemetry` | Provider, resource attributes, sampling policy, bounded OTLP exporter and shutdown. |
| `infra/collector.yaml` and `compose.yaml` | Collector pipeline, Jaeger, resource limits and local port publication. |
| `scripts/` | Native verification, real trace assertions, comparable workload measurements and source packaging. |

SQLite is a real embedded database in the Go process. The telemetry backend crosses process and network boundaries. The observed request tree contains one application service. Jaeger is a separate upstream dependency that receives and displays the traces. [Architecture decision](adr/0001-tracing-boundary.md)
