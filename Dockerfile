FROM golang:1.27.4-bookworm@sha256:8c4f7ee39e95f12739404475e5be21f2be462ddeb4470eb0f88f5edbd330a375 AS build
WORKDIR /source
ENV CGO_ENABLED=0 GOTOOLCHAIN=local
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN --network=none go build -trimpath -buildvcs=false -ldflags="-s -w" -o /out/trace-demo ./cmd/trace-demo

FROM scratch
COPY --from=build --chmod=0555 /out/trace-demo /trace-demo
USER 65532:65532
EXPOSE 8080/tcp
ENTRYPOINT ["/trace-demo"]
