package telemetry

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	tracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestOffProviderDoesNotCreateTrace(t *testing.T) {
	cfg := Config{Mode: "off", Environment: "test", SampleRatio: 1}
	rt, err := New(t.Context(), cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	_, span := rt.Provider.Tracer("fixture").Start(t.Context(), "noop")
	defer span.End()
	if span.IsRecording() || span.SpanContext().IsValid() {
		t.Fatal("off mode recorded a span or generated a trace identity")
	}
	if err := rt.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteSampleFlagDoesNotOverrideLocalRatio(t *testing.T) {
	traceID := trace.TraceID{1}
	for _, test := range []struct {
		name   string
		ratio  float64
		remote trace.TraceFlags
		record bool
	}{
		{"sampled-remote-local-off", 0, trace.FlagsSampled, false},
		{"unsampled-remote-local-off", 0, 0, false},
		{"sampled-remote-local-on", 1, trace.FlagsSampled, true},
		{"unsampled-remote-local-on", 1, 0, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			parent := trace.NewSpanContext(trace.SpanContextConfig{
				TraceID: traceID, SpanID: trace.SpanID{2}, Remote: true, TraceFlags: test.remote,
			})
			ctx := trace.ContextWithRemoteSpanContext(t.Context(), parent)
			provider := sdktrace.NewTracerProvider(sdktrace.WithSampler(sampler(test.ratio)))
			t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
			_, span := provider.Tracer("fixture").Start(ctx, "child")
			defer span.End()
			child := span.SpanContext()
			if child.TraceID() != traceID || child.IsRemote() || child.SpanID() == parent.SpanID() ||
				span.IsRecording() != test.record || child.IsSampled() != test.record {
				t.Fatalf("unexpected child context or sampling decision: %+v", child)
			}
		})
	}
}

func TestOTLPTransportFlushesAndRecoversWithoutRetryOrSecretHeaders(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "x-auth=synthetic-canary")
	type received struct {
		method      string
		path        string
		contentType string
		auth        string
		request     *tracepb.ExportTraceServiceRequest
		err         error
	}
	requests := make(chan received, 4)
	var attempts atomic.Int64
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		message := &tracepb.ExportTraceServiceRequest{}
		if err == nil {
			err = proto.Unmarshal(data, message)
		}
		requests <- received{r.Method, r.URL.Path, r.Header.Get("Content-Type"), r.Header.Get("x-auth"), message, err}
		if attempts.Add(1) == 1 {
			http.Error(w, "synthetic-private-backend-diagnostic", http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(endpoint.Close)
	logs := &lockedLog{}
	rt := startTestExporter(t, endpoint.URL, logs)
	tracer := rt.Provider.Tracer("fixture")
	_, first := tracer.Start(t.Context(), "first")
	first.End()

	checkRequest := func(name string) {
		t.Helper()
		select {
		case actual := <-requests:
			if actual.err != nil || actual.method != "POST" || actual.path != "/v1/traces" ||
				actual.auth != "" || actual.contentType != "application/x-protobuf" {
				t.Fatalf("unexpected OTLP HTTP envelope for %s: %+v", name, actual)
			}
			resources := actual.request.GetResourceSpans()
			if len(resources) != 1 || len(resources[0].GetScopeSpans()) != 1 {
				t.Fatal("unexpected OTLP resource or scope count")
			}
			spans := resources[0].GetScopeSpans()[0].GetSpans()
			if len(spans) != 1 || spans[0].GetName() != name {
				t.Fatalf("OTLP did not contain exactly the %s span: %v", name, spans)
			}
			fields := make(map[string]string)
			for _, attribute := range resources[0].GetResource().GetAttributes() {
				fields[attribute.GetKey()] = attribute.GetValue().GetStringValue()
			}
			if len(fields) != 3 || fields["service.name"] != ServiceName ||
				fields["service.version"] != ServiceVersion || fields["deployment.environment.name"] != "test" {
				t.Fatalf("unexpected exported resource attributes: %v", fields)
			}
		case <-time.After(4 * time.Second):
			t.Fatalf("OTLP endpoint did not receive %s", name)
		}
	}
	checkRequest("first")
	_, second := tracer.Start(t.Context(), "second")
	second.End()
	shutdownTestExporter(t, rt)
	checkRequest("second")
	if attempts.Load() != 2 {
		t.Fatalf("expected one attempt per batch, observed %d", attempts.Load())
	}
	text := logs.String()
	if !strings.Contains(text, `"event":"trace_export_failed"`) ||
		strings.Contains(text, "synthetic-private-backend-diagnostic") || strings.Contains(text, "synthetic-canary") {
		t.Fatalf("missing sanitized failure or leaked exporter diagnostic: %s", text)
	}
}

func TestStalledOTLPRequestHasBoundedShutdown(t *testing.T) {
	started, canceled := make(chan struct{}, 1), make(chan struct{}, 1)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		started <- struct{}{}
		select {
		case <-r.Context().Done():
			canceled <- struct{}{}
		case <-time.After(4 * time.Second):
		}
	}))
	t.Cleanup(endpoint.Close)
	logs := &lockedLog{}
	rt := startTestExporter(t, endpoint.URL, logs)
	_, span := rt.Provider.Tracer("fixture").Start(t.Context(), "stalled")
	span.End()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("the controlled endpoint did not receive an export")
	}
	shutdownTestExporter(t, rt)
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("the client did not cancel the stalled export")
	}
	if !strings.Contains(logs.String(), `"event":"trace_export_failed"`) {
		t.Fatal("the bounded export failure was not reported")
	}
}

func startTestExporter(t *testing.T, endpoint string, logs io.Writer) *Runtime {
	t.Helper()
	cfg := Config{Mode: "otlp", Environment: "test", SampleRatio: 1, Endpoint: endpoint + "/v1/traces"}
	rt, err := New(t.Context(), cfg, slog.New(slog.NewJSONHandler(logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { shutdownTestExporter(t, rt) })
	return rt
}

func shutdownTestExporter(t *testing.T, rt *Runtime) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := rt.Shutdown(ctx); err != nil {
		t.Fatalf("bounded trace shutdown: %v", err)
	}
}

type lockedLog struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (log *lockedLog) Write(data []byte) (int, error) {
	log.mu.Lock()
	defer log.mu.Unlock()
	return log.text.Write(data)
}

func (log *lockedLog) String() string {
	log.mu.Lock()
	defer log.mu.Unlock()
	return log.text.String()
}
