# Trace overhead experiment

The benchmark exercises the same `GET /items/demo` endpoint and real SQLite fixture with a no-op provider and with OTLP, the Collector and Jaeger. The request count, warmup, concurrency and persistent HTTP connections match in both cases. Trial order alternates to reduce order bias. The application is restarted into the selected mode between trials, and the no-op and OTLP trials use the same stack and source. Ratio 1 is used for the OTLP workload.

```bash
python3 -B scripts/benchmark.py --output bin/verify/performance \
  --revision "$(git rev-parse HEAD)"
```

The report records request outcomes, throughput and latency quantiles with per-trial variation. Backend lookup of sampled requests proves the active exporter delivers traces in the measured configuration. Those sampled lookups are delivery checks. Exact span delivery counts require receiver-side accounting. The separate outage checks document how a healthy request can outlive a transient observability failure.

Use absolute and relative differences between comparable trial summaries. Smaller or negative deltas can occur because of runner scheduling and noise. Observed latency includes the client, the HTTP service, the shared embedded database and local networking. It does not isolate span creation or transport costs. The measurements characterize this bounded synthetic workload and its runner. [Release evidence](RELEASE_EVIDENCE.md)

## v0.1.0 baseline

The original candidate benchmark ran on a GitHub-hosted Ubuntu 24.04 amd64 runner using Go 1.27.4, SQLite 3.54.1, OpenTelemetry SDK 1.47.0, Collector 0.166.0, Jaeger 2.23.0, Docker Engine 28.0.4 and Compose 2.38.2. It alternated three trials per mode. Each trial used 24 warm-up requests, 240 timed requests, four persistent connections and the same SQLite fixture. All 1,440 timed HTTP requests succeeded. Jaeger independently returned three sampled traces per OTLP trial for a total of nine sampled retrievals.

| Metric | No-op median (range) | OTLP median (range) | Change |
| --- | ---: | ---: | ---: |
| Throughput (requests/sec) | 2,413.103 (2,368.517–2,542.066) | 2,109.220 (2,038.498–2,176.965) | −12.59% |
| p50 (ms) | 1.442 (1.407–1.516) | 1.660 (1.621–1.690) | +15.15% |
| p95 (ms) | 2.860 (2.503–2.955) | 3.150 (3.080–4.021) | +10.16% |
| p99 (ms) | 4.980 (3.266–5.133) | 4.993 (4.681–6.238) | +0.26% |
| Mean (ms) | 1.600 (1.507–1.669) | 1.834 (1.787–1.903) | +14.66% |

Application process CPU was 50–60 ms per no-op trial and 70–80 ms per OTLP trial. The lifetime peak RSS observed for those processes was 18,852–18,920 KiB and 21,732–22,076 KiB respectively. The small observed p99 difference was untested for statistical significance. HTTP success describes the application outcome. Only the sampled lookups establish trace retrieval. The recorded overhead applies to the local synthetic experiment. [Machine-readable baseline with all per-trial measurements](measurements/v0.1.0-baseline.json)

## Source correspondence

The release retains the measured Go logic, dependency pins, SQLite queries and fixture, sampling, OTLP transport, Collector and Jaeger configuration, and benchmark procedure. The public module address and matching Go import paths are canonical repository locators. The independent source audit verified byte equality for benchmark inputs after reversing only those locator substitutions. Public main CI measures a separate run. Release-tag CI repeats integration and source verification. [Public workflow](https://github.com/soroushneyestani/opentelemetry-trace-demo/actions/workflows/ci.yml)
