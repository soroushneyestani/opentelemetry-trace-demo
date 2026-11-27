# OpenTelemetry Trace Demo

An HTTP response time tells you that a request was slow. A trace can show how the request time was divided among transport handling, application logic, and a query. I built this independent lab around one Go HTTP service and a real SQLite workload using OpenTelemetry and Jaeger.

## A workload with three useful comparisons

The ordinary request reads one item with parameterized SQL. A second item deliberately contains the smallest signed 64-bit integer. The same query calls SQLite's `abs` function, which returns an overflow error on that value. The application returns an HTTP 500 response and remains available for the next request. A missing item returns 404 and leaves the span statuses unset. That distinguishes an expected result from a database error.

A separate route runs a bounded recursive SQL aggregate over 120,000 integers. SQLite computes the result itself. The aggregate creates a useful query-duration comparison without adding a fake wait or relying on external data. The service initializes its own fixture and can run natively with Go alone. [Workload specification](SPEC.md)

## From an HTTP request to Jaeger

The HTTP span uses the route template `GET /items/{id}`. An internal `item.lookup` span represents the application operation, and a `SELECT items` client span encloses the actual parameterized SQLite call. The three spans share a trace ID. Their parent IDs show the nesting, and their independent intervals show where the request spent time. The aggregate route has its own fixed names. The service uses one embedded database connection, so its scope is the HTTP-to-database path inside a single application process.

OpenTelemetry Go exports batches as OTLP over HTTP/protobuf. The Collector forwards them to Jaeger over OTLP/gRPC. I used Jaeger as a local backend and visualization tool. Its web UI is available on loopback, and the API lets the verifier retrieve an exact trace without relying on screenshots or visual interpretation. [Architecture](ARCHITECTURE.md) · [Jaeger walkthrough](JAEGER_GUIDE.md)

## Propagation, correlation and diagnosis

A valid W3C traceparent lets a request join an upstream trace. The server still creates its own span ID. Missing, malformed, oversized, or duplicate headers lead to a locally rooted trace. The service accepts at most one bounded request ID and generates one when needed. A structured log links the application request ID to the local trace ID and server span ID. The response exposes those same identifiers for a synthetic demo request.

Trace content is deliberately small. HTTP attributes record the method, route template, and status code. Database attributes record the SQLite system, operation, and applicable collection. The overflow produces a bounded classification and a sanitized exception event. The implementation leaves raw SQL values, full URLs, query strings, credentials, baggage, and arbitrary trace-state values out of spans. Database deadlines and caller cancellation reach `database/sql`. [Propagation rules](TRACE_CONTEXT.md) · [Privacy decisions](SECURITY.md)

## Tests and delivery evidence

The Go tests query the actual SQLite fixture and use an in-memory exporter to inspect independent span data. They check success, overflow, a missing record, the bounded aggregate, parent relationships, log correlation, rejected tracing headers, and database deadline and cancellation behavior.

The container verifier exercises the running app, Collector, and Jaeger on Linux/amd64. It queries Jaeger's v3 API by the response trace ID and checks the server span, operation span, database span and their relationships. Failure scenarios test the HTTP path while the observability components are unavailable, then verify delivery after recovery. A Jaeger process restart clears its in-memory traces. A returned trace ID identifies the attempted trace. Export queues, sampling and backend availability determine whether it can be retrieved. [Testing procedure](TESTING.md) · [Verification artifacts](RELEASE_EVIDENCE.md)

## Measuring the cost

The benchmark measures the same endpoint and SQL fixture twice under matched conditions. One mode uses a no-op provider. The other uses the real OTLP, Collector, and Jaeger path with deterministic sampling. Both use the same warmup, workload, concurrency, and HTTP connection reuse. Alternating trial order helps limit order bias. Successful backend lookup of sampled benchmark requests confirms that the enabled configuration transports actual spans.

The v0.1.0 baseline used Go 1.27.4, SQLite 3.54.1, OpenTelemetry SDK 1.47.0, Collector 0.166.0 and Jaeger 2.23.0 on a hosted Ubuntu 24.04 runner. All 1,440 timed HTTP requests succeeded. Jaeger retrieval independently confirmed nine sampled traces during measurement. HTTP success and trace retrieval measure different stages of the pipeline.

Comparing the medians of three trials per mode, p50 increased from 1.442 ms to 1.660 ms (+15.15%), p95 from 2.860 ms to 3.150 ms (+10.16%), and throughput fell from 2,413.10 to 2,109.22 requests/sec (−12.59%). The p99 moved from 4.980 to 4.993 ms (+0.26%), a small observed difference untested for statistical significance. The measurements include client, networking, SQLite and runner effects. The reported changes apply to this synthetic workload. [Performance methodology and variability](PERFORMANCE.md) · [Release evidence](RELEASE_EVIDENCE.md)

## Try the demo

Start the named Compose project, call the normal item and overflow routes, then paste each response's trace ID into Jaeger. Compare the two SQL spans and find their matching structured request logs. Run the native Go checks if Docker is unavailable. [Quickstart](../README.md#quickstart) · [Technical documentation](README.md)
