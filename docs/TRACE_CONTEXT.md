# Context and request correlation

The API accepts a single valid W3C `traceparent`. The server creates a local span whose parent matches the received span ID. Missing, malformed or ambiguous context starts a local trace. The service processes the traceparent field alone. Baggage and tracestate stay outside application context.

`X-Request-ID` is an application correlation identifier. It can come from the request if it matches the bounded contract or be generated locally. The server returns it in the response and writes it alongside the trace ID and local server span ID in structured logs. Use the trace ID to locate the Jaeger timeline. Use the request ID to find the log record. The server span ID identifies the precise request span inside that timeline. Request IDs are excluded from spans.

Trace and request identifiers are observability metadata and carry no authentication authority. The response can expose a valid local trace ID even when the sampling policy does not export the span. The structured log and trace existence are separate observations. [Trace contract](SPEC.md) · [W3C Trace Context](https://www.w3.org/TR/trace-context/)
