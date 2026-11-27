# Third-party notices

The original application, infrastructure examples, verification scripts and documentation use the project [MIT License](LICENSE). Go module code is obtained at build time from the versions and checksums in [go.mod](go.mod) and [go.sum](go.sum). The source ZIP does not vendor dependencies, a compiler, container layers, or a compiled executable.

| Component | Applicable upstream terms |
| --- | --- |
| OpenTelemetry Go API, SDK, OTLP HTTP exporter and OTLP protocol modules | Apache-2.0. [OpenTelemetry Go 1.47.0](https://github.com/open-telemetry/opentelemetry-go/blob/v1.47.0/LICENSE) · [OTLP](https://github.com/open-telemetry/opentelemetry-proto/blob/main/LICENSE) |
| SQLite Go driver and support modules | BSD-style terms in the Go module licenses. SQLite itself is in the public domain. Respect the SQLite and libc modules' additional component notices. [modernc.org/sqlite 1.63.0](https://pkg.go.dev/modernc.org/sqlite@v1.63.0) · [SQLite copyright](https://www.sqlite.org/copyright.html) |
| Other dependencies | Apache-2.0 (such as gRPC and the Go logging interfaces), BSD-style terms (such as the Go libraries, uuids, and protocol buffer runtime), and MIT or equivalent permissive terms (such as backoff, xxhash and go-isatty). Their exact module versions and upstream license files apply. |
| Go toolchain and standard library | BSD-style terms. [Go 1.27.4 license](https://go.googlesource.com/go/+/refs/tags/go1.27.4/LICENSE) |
| Collector and Jaeger images | Apache-2.0 source licensing and additional notices for each upstream image. Images are pulled separately by operators. [Collector distribution](https://github.com/open-telemetry/opentelemetry-collector-releases/blob/v0.166.0/LICENSE) · [Jaeger](https://github.com/jaegertracing/jaeger/blob/v2.23.0/LICENSE) |

Redistribution of a compiled executable or container image requires retaining notices for the actual code and other materials it redistributes. This candidate supplies project source; upstream projects retain their names, marks and copyrights.
