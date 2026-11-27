# Reproducing the evidence

Use the exact Git revision, Go 1.27.4, the pinned module graph, Linux/amd64 Docker, Compose v2 and the pinned service images. Verify the Go module content with `go mod verify`. The [Compose stack](../compose.yaml) and [Collector configuration](../infra/collector.yaml) define the receiver and exporter topology. The fixture seeds the same SQLite database at every start.

Re-run the [integration scenarios](TESTING.md) and [overhead experiment](PERFORMANCE.md) from that revision. Each invocation records the execution environment, the actual trace relationships and the benchmark settings. Random IDs, timestamps and timings change between runs. The structural assertions and source contents are repeatable.

The source package uses a reviewed allowlist, fixed ZIP metadata and raw Git blob data. Verify the complete contents and checksum from a checkout containing the source commit.

```bash
COMMIT=$(git rev-parse HEAD)
python3 -B scripts/release_source.py build "$COMMIT"
python3 -B scripts/release_source.py verify "$COMMIT"
```

Across environments the archive represents the same exact Git commit. Container image byte-for-byte reproducibility is outside the trace experiment. [Release evidence](RELEASE_EVIDENCE.md)
