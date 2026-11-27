# Verification

Run the Go verifier first. It checks formatting, pinned module integrity, static analysis, actual SQLite tests, in-memory trace topology and native compilation.

```bash
pwsh -NoProfile -File scripts/verify.ps1
```

From a source checkout, the end-to-end verifier launches a uniquely named Compose project with dynamic loopback ports, drives synthetic requests, and queries Jaeger by trace ID.

```bash
python3 -B scripts/verify_stack.py --output bin/verify/traces \
  --revision "$(git rev-parse HEAD)"
```

Checks cover application and Collector readiness, exact success and operational failure spans, an expected 404, the slow SQL path, incoming traceparent handling, log correlation, and recovery of trace delivery. The API responses and retrieved span data are tested independently. Synthetic test metadata provides a boundary check for privacy. Separate test cases cover cancellation and exporter failure. See the [release evidence guide](RELEASE_EVIDENCE.md) for the hosted report files.

Container scripts require an isolated Linux Docker environment. They manipulate only resources belonging to their own named Compose project and use bounded timeouts. Keep the exact source revision, commands and machine-readable trace evidence with the results.

After a Jaeger restart, query readiness can return before the Collector reconnects. The verifier polls for a bounded number of fresh probes and requires a complete recovered trace. The first probe may be lost under the no-retry policy.
