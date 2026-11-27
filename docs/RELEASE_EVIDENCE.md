# Release evidence

Use the [trace workflow](../.github/workflows/ci.yml) for the exact checked-out revision and the following reports. A pull request can be tested from a synthetic merge commit. Check its source content against the proposed tip before treating it as evidence for the candidate.

| Subject | Evidence |
| --- | --- |
| Application tests | `go-test.jsonl` records every named test and outcome. |
| Real trace pipeline | `traces/integration.json`, the retained Jaeger responses and structured logs prove retrieval, topology, status, privacy and recovery. |
| Overhead | The [v0.1.0 baseline](measurements/v0.1.0-baseline.json) records the original synthetic measurement. `performance/benchmark.json` and the sampled traces from the public main run provide an independent comparison. |
| Source integrity | The source-candidate artifact contains the SHA-tagged ZIP and `SHA256SUMS.txt`. Its entries match the exact Git blobs. |

Native Windows results apply to the Go application and embedded SQLite. Container results apply to the tested Linux environment. The published release records the tested source revision, main and tag runs, test counts, service versions, trace evidence, and source checksum. [Public CI](https://github.com/soroushneyestani/opentelemetry-trace-demo/actions/workflows/ci.yml) · [Official release](https://github.com/soroushneyestani/opentelemetry-trace-demo/releases/tag/v0.1.0) · [Reproduction instructions](REPRODUCIBILITY.md)
