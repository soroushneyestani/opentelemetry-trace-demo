package demo

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

const (
	parentHeader = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	parentTrace  = "4bf92f3577b34da6a3ce929d0e0e4736"
	parentSpan   = "00f067aa0ba902b7"
)

type fixture struct {
	server   http.Handler
	store    *Store
	exporter *tracetest.InMemoryExporter
	logs     *bytes.Buffer
}

func newFixture(t *testing.T, timeout time.Duration) fixture {
	t.Helper()
	store, err := Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	logs := &bytes.Buffer{}
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	t.Cleanup(func() {
		if err := provider.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	server := NewHandler(store, provider, slog.New(slog.NewJSONHandler(logs, nil)), timeout)
	return fixture{server: server, store: store, exporter: exporter, logs: logs}
}

func serve(server http.Handler, request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	return recorder
}

func checkResponse(t *testing.T, got *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	if got.Code != status || strings.TrimSpace(got.Body.String()) != body ||
		got.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got response %d %s %s, want %d %s",
			got.Code, got.Header().Get("Content-Type"), got.Body, status, body)
	}
}

func spansByKind(t *testing.T, exporter *tracetest.InMemoryExporter) map[trace.SpanKind]tracetest.SpanStub {
	t.Helper()
	spans := exporter.GetSpans()
	if len(spans) != 3 {
		t.Fatalf("got %d spans, want 3", len(spans))
	}
	result := make(map[trace.SpanKind]tracetest.SpanStub)
	for _, span := range spans {
		if !span.SpanContext.IsValid() || span.EndTime.Before(span.StartTime) {
			t.Fatalf("invalid trace identity or timing for %s", span.Name)
		}
		if _, duplicate := result[span.SpanKind]; duplicate {
			t.Fatalf("duplicate span kind %s", span.SpanKind)
		}
		result[span.SpanKind] = span
	}
	server, operation, query := result[trace.SpanKindServer], result[trace.SpanKindInternal], result[trace.SpanKindClient]
	for _, edge := range [][2]tracetest.SpanStub{{operation, server}, {query, operation}} {
		child, parent := edge[0], edge[1]
		if !parent.SpanContext.IsValid() || child.Parent.SpanID() != parent.SpanContext.SpanID() ||
			child.SpanContext.TraceID() != parent.SpanContext.TraceID() ||
			child.StartTime.Before(parent.StartTime) || child.EndTime.After(parent.EndTime) {
			t.Fatalf("bad parent relation between %q and %q", parent.Name, child.Name)
		}
	}
	return result
}

func attributes(span tracetest.SpanStub) map[attribute.Key]attribute.Value {
	result := make(map[attribute.Key]attribute.Value)
	for _, attr := range span.Attributes {
		result[attr.Key] = attr.Value
	}
	return result
}

func TestWorkloadTraces(t *testing.T) {
	for _, tc := range []struct {
		name, path, route, operation, query, collection, body, errorType string
		status                                                           int
	}{
		{"known item", "/items/demo", itemRoute, "item.lookup", "SELECT items", "items",
			`{"id":"demo","name":"Synthetic item","score":7}`, "", 200},
		{"database overflow", "/items/overflow", itemRoute, "item.lookup", "SELECT items", "items",
			`{"error":"database operation failed"}`, "sqlite_integer_overflow", 500},
		{"missing item", "/items/missing", itemRoute, "item.lookup", "SELECT items", "items",
			`{"error":"item not found"}`, "", 404},
		{"bounded SQL aggregate", slowRoute, slowRoute, "scenario.aggregate", "SELECT aggregate", "",
			`{"iterations":120000,"total":7200060000}`, "", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, 5*time.Second)
			got := serve(f.server, httptest.NewRequest(http.MethodGet, tc.path, nil))
			checkResponse(t, got, tc.status, tc.body)
			spans := spansByKind(t, f.exporter)
			server, operation, db := spans[trace.SpanKindServer], spans[trace.SpanKindInternal], spans[trace.SpanKindClient]
			if server.Parent.IsValid() || server.Name != "GET "+tc.route ||
				operation.Name != tc.operation || db.Name != tc.query {
				t.Fatalf("unexpected root and workload span names: %q, %q, %q", server.Name, operation.Name, db.Name)
			}
			if got.Header().Get("X-Trace-ID") != server.SpanContext.TraceID().String() ||
				got.Header().Get("X-Span-ID") != server.SpanContext.SpanID().String() {
				t.Fatal("response trace identifiers disagree with the server span")
			}
			a := attributes(server)
			if a["http.route"].AsString() != tc.route || a["http.request.method"].AsString() != http.MethodGet ||
				a["http.response.status_code"].AsInt64() != int64(tc.status) {
				t.Fatalf("wrong HTTP attributes: %v", a)
			}
			d := attributes(db)
			if d["db.system.name"].AsString() != "sqlite" || d["db.operation.name"].AsString() != "SELECT" ||
				d["db.collection.name"].AsString() != tc.collection {
				t.Fatalf("wrong SQLite attributes: %v", d)
			}
			for _, span := range spans {
				status, code := codes.Unset, ""
				if tc.errorType != "" {
					status, code = codes.Error, tc.errorType
				}
				if span.Status.Code != status || attributes(span)["error.type"].AsString() != code {
					t.Fatalf("unexpected error state on %q: %v", span.Name, span.Status)
				}
			}
			if tc.errorType != "" {
				if len(db.Events) != 1 || db.Events[0].Name != "exception" {
					t.Fatalf("expected one SQLite exception event, got %v", db.Events)
				}
				event := db.Events[0]
				var message string
				for _, attr := range event.Attributes {
					if attr.Key == "exception.message" {
						message = attr.Value.AsString()
					}
				}
				if message != "database operation failed" {
					t.Fatalf("diagnostic exception was not sanitized: %q", message)
				}
				checkResponse(t, serve(f.server, httptest.NewRequest(http.MethodGet, "/items/demo", nil)), 200,
					`{"id":"demo","name":"Synthetic item","score":7}`)
			} else if len(db.Events) != 0 {
				t.Fatalf("unexpected SQLite exception events: %v", db.Events)
			}
		})
	}
}

func TestTraceParentAdmission(t *testing.T) {
	for _, tc := range []struct {
		name    string
		headers []string
		joined  bool
	}{
		{"valid", []string{parentHeader}, true},
		{"absent", nil, false},
		{"malformed", []string{"00-not-a-trace"}, false},
		{"zero trace ID", []string{"00-00000000000000000000000000000000-00f067aa0ba902b7-01"}, false},
		{"multiple headers", []string{parentHeader, parentHeader}, false},
		{"oversize header", []string{parentHeader + strings.Repeat("-extra", 100)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, time.Second)
			request := httptest.NewRequest(http.MethodGet, "/items/demo", nil)
			for _, header := range tc.headers {
				request.Header.Add("traceparent", header)
			}
			request.Header.Set("tracestate", "demo=opaque-value")
			request.Header.Set("baggage", "user=synthetic-value")
			got := serve(f.server, request)
			server := spansByKind(t, f.exporter)[trace.SpanKindServer]
			if server.SpanContext.TraceState().Len() != 0 || got.Code != http.StatusOK {
				t.Fatal("unexpected propagated tracestate or HTTP failure")
			}
			if tc.joined {
				if !server.Parent.IsRemote() || server.Parent.SpanID().String() != parentSpan ||
					server.SpanContext.TraceID().String() != parentTrace {
					t.Fatal("valid incoming context was not selected as the parent")
				}
			} else if server.Parent.IsValid() || server.SpanContext.TraceID().String() == parentTrace {
				t.Fatal("unexpected inbound parent")
			}
		})
	}
}

func TestRequestIDsAndLogCorrelation(t *testing.T) {
	for _, tc := range []struct {
		name    string
		headers []string
		want    string
	}{
		{"preserved", []string{"request.09_test-1"}, "request.09_test-1"},
		{"missing", nil, ""},
		{"invalid", []string{"unsafe id"}, ""},
		{"oversized", []string{strings.Repeat("a", 65)}, ""},
		{"duplicates", []string{"first", "second"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, time.Second)
			request := httptest.NewRequest(http.MethodGet, "/items/demo", nil)
			for _, id := range tc.headers {
				request.Header.Add("X-Request-ID", id)
			}
			got := serve(f.server, request)
			requestID := got.Header().Get("X-Request-ID")
			if tc.want != "" && requestID != tc.want {
				t.Fatalf("got request ID %q, want %q", requestID, tc.want)
			}
			if tc.want == "" && !regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(requestID) {
				t.Fatalf("got invalid generated request ID %q", requestID)
			}
			var record map[string]any
			if err := json.Unmarshal(f.logs.Bytes(), &record); err != nil {
				t.Fatalf("decode structured log: %v", err)
			}
			if record["event"] != "request_complete" || record["request_id"] != requestID ||
				record["trace_id"] != got.Header().Get("X-Trace-ID") || record["span_id"] != got.Header().Get("X-Span-ID") ||
				record["route"] != itemRoute || record["status"] != float64(200) {
				t.Fatalf("log does not correspond to the response: %v", record)
			}
		})
	}
}

func TestTelemetryPrivacyAndSQLParameters(t *testing.T) {
	f := newFixture(t, time.Second)
	id := "demo' OR 1=1 --"
	request := httptest.NewRequest(http.MethodGet, "/items/"+url.PathEscape(id)+"?token=synthetic-query-value", nil)
	request.Header.Set("Authorization", "Bearer synthetic-credential-value")
	request.Header.Set("tracestate", "demo=synthetic-tracestate-value")
	request.Header.Set("baggage", "tenant=synthetic-baggage-value")
	request.Header.Set("X-Request-ID", "synthetic-correlation-value")
	request.Header.Set("traceparent", parentHeader)
	checkResponse(t, serve(f.server, request), 404, `{"error":"item not found"}`)

	snapshot, err := json.Marshal(f.exporter.GetSpans())
	if err != nil {
		t.Fatal(err)
	}
	for _, sample := range []string{id, "synthetic-query-value", "synthetic-credential-value",
		"synthetic-tracestate-value", "synthetic-baggage-value", itemSQL} {
		if bytes.Contains(snapshot, []byte(sample)) || strings.Contains(f.logs.String(), sample) {
			t.Fatalf("telemetry contains excluded request or database material: %q", sample)
		}
	}
	if bytes.Contains(snapshot, []byte("synthetic-correlation-value")) {
		t.Fatal("request ID was exported as a span attribute")
	}
}

func TestHealthReflectsDatabaseReadiness(t *testing.T) {
	f := newFixture(t, time.Second)
	checkResponse(t, serve(f.server, httptest.NewRequest(http.MethodGet, healthRoute, nil)), 200, `{"status":"ready"}`)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	checkResponse(t, serve(f.server, httptest.NewRequest(http.MethodGet, healthRoute, nil)), 503,
		`{"error":"database unavailable"}`)
	if len(f.exporter.GetSpans()) != 0 {
		t.Fatal("health checks should not enter the application trace pipeline")
	}
}

func TestSQLiteReportsEngineVersion(t *testing.T) {
	f := newFixture(t, time.Second)
	version, err := f.store.Version(context.Background())
	if err != nil || !regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(version) {
		t.Fatalf("SQLite engine version %q: %v", version, err)
	}
	if len(f.exporter.GetSpans()) != 0 {
		t.Fatal("startup engine inspection should not enter the application trace pipeline")
	}
}

func TestBoundedQueryDeadline(t *testing.T) {
	f := newFixture(t, 30*time.Millisecond)
	held, err := f.store.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	checkResponse(t, serve(f.server, httptest.NewRequest(http.MethodGet, "/items/demo", nil)), 504,
		`{"error":"database operation timed out"}`)
	assertQueryFailure(t, f.exporter, "deadline_exceeded")
	if f.store.db.Stats().WaitCount == 0 {
		t.Fatal("the request did not wait on the database connection")
	}
}

func TestRequestCancellationReachesSQL(t *testing.T) {
	f := newFixture(t, 5*time.Second)
	held, err := f.store.db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		finished <- serve(f.server, httptest.NewRequestWithContext(ctx, http.MethodGet, "/items/demo", nil))
	}()
	watchdog := time.Now().Add(2 * time.Second)
	for f.store.db.Stats().WaitCount == 0 && time.Now().Before(watchdog) {
		time.Sleep(time.Millisecond)
	}
	if f.store.db.Stats().WaitCount == 0 {
		t.Fatal("the request did not wait on the database connection")
	}
	cancel()
	select {
	case got := <-finished:
		checkResponse(t, got, 504, `{"error":"database operation timed out"}`)
	case <-time.After(2 * time.Second):
		t.Fatal("context cancellation did not interrupt the waiting SQL call")
	}
	assertQueryFailure(t, f.exporter, "canceled")
}

func assertQueryFailure(t *testing.T, exporter *tracetest.InMemoryExporter, expected string) {
	t.Helper()
	for _, span := range spansByKind(t, exporter) {
		if span.Status.Code != codes.Error || attributes(span)["error.type"].AsString() != expected {
			t.Fatalf("query failure status was not propagated to %s", span.Name)
		}
	}
}

func TestNoopModeLeavesOnlyApplicationCorrelation(t *testing.T) {
	f := newFixture(t, time.Second)
	server := NewHandler(f.store, noop.NewTracerProvider(), slog.New(slog.NewJSONHandler(f.logs, nil)), time.Second)
	request := httptest.NewRequest(http.MethodGet, "/items/demo", nil)
	request.Header.Set("traceparent", parentHeader)
	got := serve(server, request)
	checkResponse(t, got, 200, `{"id":"demo","name":"Synthetic item","score":7}`)
	if got.Header().Get("X-Request-ID") == "" ||
		got.Header().Get("X-Trace-ID") != "" || got.Header().Get("X-Span-ID") != "" {
		t.Fatal("no-op provider claimed a local trace identifier")
	}
}

func TestUnsupportedMethodsAndPaths(t *testing.T) {
	f := newFixture(t, time.Second)
	got := serve(f.server, httptest.NewRequest("UNKNOWN", "/items/demo", nil))
	checkResponse(t, got, 405, `{"error":"method not allowed"}`)
	if got.Header().Get("Allow") != http.MethodGet {
		t.Fatal("unexpected Allow header")
	}
	checkResponse(t, serve(f.server, httptest.NewRequest(http.MethodGet, "/unknown-path", nil)), 404,
		`{"error":"route not found"}`)
	spans := f.exporter.GetSpans()
	if len(spans) != 2 || spans[0].Name != "HTTP "+itemRoute ||
		attributes(spans[0])["http.request.method"].AsString() != "_OTHER" || spans[1].Name != http.MethodGet {
		t.Fatalf("unsupported requests should only have bounded server spans: %v", spans)
	}
}
