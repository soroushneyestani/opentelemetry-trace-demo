Where does the time go when an HTTP request feels slow?

OpenTelemetry Trace Demo follows a real Go HTTP request into SQLite and exports its spans through a Collector to Jaeger. Compare a successful lookup, an actual SQL error, and a bounded slow query. Then follow a request ID from structured logs to the matching trace.

The project also benchmarks the same workload with a no-op provider and a live OTLP pipeline, with trace delivery checked in Jaeger.

#OpenTelemetry #GoLang #JaegerTracing #Observability #SQLite
