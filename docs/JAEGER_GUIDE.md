# Jaeger walkthrough

Start the named Compose project using the [quickstart](../README.md#quickstart). Wait for the application health endpoint, then send the normal item request, the overflow request and the bounded aggregate. Record the response's `X-Trace-ID` values. Opening the [Jaeger UI](http://127.0.0.1:16686/) and selecting `otel-trace-demo` shows recent traces. You can also go to `http://127.0.0.1:16686/trace/<trace-id>` for a specific trace.

Expand each of the three spans. For the normal request, follow the HTTP server through `item.lookup` to the successful `SELECT items` span. For the overflow, look at the HTTP 500 attribute, error status and the sanitized SQL exception. For the aggregate, compare the SQL span's duration with the enclosing operation's duration. Search `docker compose -p trace-demo logs --no-log-prefix app` for the same trace ID or the application's request ID.

Jaeger exposes machine-readable trace data through its v3 API. Replace the placeholder with the lowercase hexadecimal trace ID from the response header.

```bash
curl --fail http://127.0.0.1:16686/api/v3/traces/<trace-id>
```

Export and indexing are asynchronous. The verifier polls with a deadline. New runs can issue fresh requests if Jaeger restarted and lost its in-memory traces. [Jaeger API](https://www.jaegertracing.io/docs/2.23/architecture/apis/)

## Troubleshooting

- If the UI is empty, choose `otel-trace-demo`, broaden the search window, and confirm that Compose uses `TRACE_MODE=otlp` and ratio 1 for the deterministic demo.
- If the trace ID exists in logs and fails to appear in Jaeger, inspect Collector and Jaeger logs, and verify that the app targets `http://collector:4318/v1/traces`. Collector export uses gRPC on Jaeger's port 4317 within the project network.
- A missing upstream parent is normal for an external traceparent whose upstream span never reached this backend. For malformed input, expect a different trace ID and a locally rooted server span.
- Missing SQL spans warrant checking the actual endpoint. Health checks do not use the traced lookup handler. Query the trace by exact ID and inspect the client child of the internal operation.
- Let the batch interval elapse, and provide the normal shutdown grace before removing the stack. Immediate process termination can lose queued spans.
