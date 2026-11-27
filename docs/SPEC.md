# OpenTelemetry Trace Demo contract

The service `otel-trace-demo` identifies itself as version `0.1.0` with the `deployment.environment.name` value `development` by default. One Go HTTP service accesses an embedded SQLite database. Its spans flow through an OpenTelemetry Collector to Jaeger. SQLite executes the queries in the same process, and this demonstration has no second HTTP application service.

| Request | Contract |
| --- | --- |
| `GET /items/demo` | 200 with a synthetic item and score 7 after a parameterized database lookup. |
| `GET /items/overflow` | 500 with a generic error after SQLite returns integer overflow while evaluating the same query against a designated synthetic row. |
| `GET /items/missing` | 404 for a missing item. The expected absence leaves the server, operation and client span statuses unset. |
| `GET /scenarios/slow` | 200 with `{"iterations":120000,"total":7200060000}` after running a real, bounded SQLite recursive aggregate. |
| `GET /healthz` | 200 when the SQLite ping succeeds and 503 otherwise. Health checks are outside application traces. |

Each traced item request produces a server span `GET /items/{id}`, an internal operation `item.lookup` and a SQLite client span `SELECT items`. For the bounded aggregate they are `GET /scenarios/slow`, `scenario.aggregate` and `SELECT aggregate`. The client spans use stable `db.system.name=sqlite` and `db.operation.name=SELECT` attributes. The item query adds `db.collection.name=items`. Server spans use route templates and `http.request.method`, `http.route` and `http.response.status_code`. Query strings, full URLs, SQL text and parameter values remain outside telemetry.

Operational errors set error status and use a bounded `error.type` and sanitized exception events. Query deadlines and cancellation reach the SQL context. Explicit timeouts may yield HTTP 504. A caller disconnect can prevent any response from reaching the caller.

Only a single valid W3C `traceparent` can join the incoming trace. Baggage and tracestate are excluded. An accepted `X-Request-ID` contains 1 to 64 ASCII alphanumerics, underscores, dots or hyphens and starts with an alphanumeric. Invalid or missing IDs are replaced with a random ID. The response returns `X-Request-ID`, and when a local span context is available returns its `X-Trace-ID` and `X-Span-ID`. Structured request logs correlate these IDs. Request IDs are excluded from span attributes.

The native default tracing mode is `off` with a no-op provider. Compose uses `otlp` with a bounded asynchronous span queue, OTLP over HTTP/protobuf and a local Collector endpoint. A ratio of 1 gives deterministic integration sampling. The local sampling policy constrains upstream influence. Telemetry I/O failure cannot fail a business response. Telemetry shutdown attempts a bounded flush. Jaeger uses transient in-memory storage.
