# Compose deployment

The compose stack starts the app with embedded SQLite, a Collector with a mounted read-only configuration, and Jaeger with transient in-memory storage. It uses Linux/amd64 images. Jaeger and the Collector are pinned to exact upstream manifests in [compose.yaml](../compose.yaml). The builder image is pinned in the [Dockerfile](../Dockerfile). App and Jaeger published host ports use IPv4 loopback. Collector health and trace ingestion stay inside the project network.

| Setting | Default and use |
| --- | --- |
| `APP_PORT` | Host port 8080. An available alternative or 0 can be selected. |
| `JAEGER_PORT` | Host port 16686. An available alternative or 0 can be selected. |
| `TRACE_MODE` | `otlp` under Compose and `off` for native execution. |
| `TRACE_SAMPLE_RATIO` | 1 for deterministic sampling of valid traces. |
| `LISTEN_ADDR` | Native default `127.0.0.1:8080`. Compose binds the app to its container port. |
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | Complete SDK URL. Compose sets `http://collector:4318/v1/traces`. |
| `DEPLOYMENT_ENVIRONMENT` | `development` for the demo. |
| `DB_TIMEOUT` | 2 seconds by default. The operation inherits caller cancellation and its deadline. |

The health endpoint indicates application and SQLite availability. A request with a retrievable trace verifies the complete telemetry delivery path. Use `docker compose -p trace-demo ps` and service logs to diagnose startup, then check a trace by ID. A dynamic port can be discovered with `docker compose -p trace-demo port app 8080` or `docker compose -p trace-demo port jaeger 16686`.

Use Linux container mode on Docker Desktop. Without a Docker daemon, run native Go verification and rely on the recorded isolated Linux job for Collector/Jaeger evidence. Remove only the named Compose project with `docker compose -p trace-demo down`. [Testing](TESTING.md)
