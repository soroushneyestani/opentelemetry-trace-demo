# Failures and recovery

The overflow fixture runs a real query and returns a generic HTTP 500. The database span captures the sanitized failure. Its enclosing operation and HTTP spans carry the error classification. The missing item returns 404 as an expected result and does not set error status. SQL context cancellation and deadline failures are bounded. The server can return a 504 for a database timeout while it still owns the connection.

Collector loss can prevent the SDK from delivering spans. The exporter logs a generic failure event and continues servicing the application. Jaeger loss after Collector acceptance can drop spans inside the backend pipeline. An accepted OTLP request from the SDK is therefore intermediate evidence. The Jaeger query establishes delivery. When the components return, new requests can produce new retrievable traces. The stack does not promise replay of lost traces.

On termination HTTP shutdown gives current requests time to finish. The telemetry runtime attempts a bounded flush. It releases the database and exits after the configured shutdown limits. [Verification scenarios](TESTING.md)
