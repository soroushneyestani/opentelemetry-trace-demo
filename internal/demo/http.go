package demo

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const (
	healthRoute = "/healthz"
	itemRoute   = "/items/{id}"
	slowRoute   = "/scenarios/slow"
)

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

type responseError struct {
	Error string `json:"error"`
}

type response struct {
	status  int
	body    any
	failure failure
}

type handler struct {
	store     *Store
	tracer    trace.Tracer
	logger    *slog.Logger
	dbTimeout time.Duration
}

// NewHandler builds the HTTP transport with an explicitly scoped trace provider.
func NewHandler(store *Store, provider trace.TracerProvider, logger *slog.Logger, dbTimeout time.Duration) http.Handler {
	api := handler{
		store: store, tracer: provider.Tracer("otel-trace-demo"), logger: logger, dbTimeout: dbTimeout,
	}
	mux := http.NewServeMux()
	mux.HandleFunc(healthRoute, api.health)
	mux.HandleFunc(itemRoute, api.traced(itemRoute, api.lookup))
	mux.HandleFunc(slowRoute, api.traced(slowRoute, api.aggregate))
	mux.HandleFunc("/", api.traced("", func(*http.Request) response {
		return response{status: http.StatusNotFound, body: responseError{"route not found"}}
	}))
	return mux
}

func (h handler) health(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("X-Request-ID", requestID(request))
	if request.Method != http.MethodGet {
		writer.Header().Set("Allow", http.MethodGet)
		writeJSON(writer, http.StatusMethodNotAllowed, responseError{"method not allowed"})
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), h.dbTimeout)
	defer cancel()
	if err := h.store.db.PingContext(ctx); err != nil {
		writeJSON(writer, http.StatusServiceUnavailable, responseError{"database unavailable"})
		return
	}
	writeJSON(writer, http.StatusOK, map[string]string{"status": "ready"})
}

func (h handler) traced(route string, process func(*http.Request) response) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		method := normalizedMethod(request.Method)
		name := method
		if method == "_OTHER" {
			name = "HTTP"
		}
		attributes := []attribute.KeyValue{attribute.String("http.request.method", method)}
		if route != "" {
			name += " " + route
			attributes = append(attributes, attribute.String("http.route", route))
		}
		incoming := traceParent(request)
		ctx, span := h.tracer.Start(incoming, name, trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(attributes...))
		defer span.End()

		id := requestID(request)
		writer.Header().Set("X-Request-ID", id)
		fields := []slog.Attr{slog.String("event", "request_complete"), slog.String("request_id", id),
			slog.String("route", route)}
		if local := span.SpanContext(); local.IsValid() && !local.IsRemote() {
			traceID, spanID := local.TraceID().String(), local.SpanID().String()
			writer.Header().Set("X-Trace-ID", traceID)
			writer.Header().Set("X-Span-ID", spanID)
			fields = append(fields, slog.String("trace_id", traceID), slog.String("span_id", spanID))
		}

		var result response
		if route != "" && request.Method != http.MethodGet {
			writer.Header().Set("Allow", http.MethodGet)
			result = response{status: http.StatusMethodNotAllowed, body: responseError{"method not allowed"}}
		} else {
			result = process(request.WithContext(ctx))
		}
		span.SetAttributes(attribute.Int("http.response.status_code", result.status))
		markError(span, result.failure)
		writeJSON(writer, result.status, result.body)
		fields = append(fields, slog.Int("status", result.status))
		h.logger.LogAttrs(ctx, slog.LevelInfo, "request complete", fields...)
	}
}

func traceParent(request *http.Request) context.Context {
	values := request.Header.Values("traceparent")
	if len(values) != 1 || len(values[0]) > 512 {
		return request.Context()
	}
	// Admit only the bounded parent header. Baggage and tracestate may carry user data.
	carrier := propagation.MapCarrier{"traceparent": values[0]}
	return (propagation.TraceContext{}).Extract(request.Context(), carrier)
}

func requestID(request *http.Request) string {
	values := request.Header.Values("X-Request-ID")
	if len(values) == 1 && len(values[0]) <= 64 && requestIDPattern.MatchString(values[0]) {
		return values[0]
	}
	var id [16]byte
	rand.Read(id[:])
	return hex.EncodeToString(id[:])
}

func normalizedMethod(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete,
		http.MethodConnect, http.MethodOptions, http.MethodTrace, http.MethodPatch, "QUERY":
		return method
	default:
		return "_OTHER"
	}
}

func (h handler) lookup(request *http.Request) response {
	id := request.PathValue("id")
	if len(id) > 64 {
		return response{status: http.StatusBadRequest, body: responseError{"invalid item identifier"}}
	}
	return h.query(request.Context(), "item.lookup", "SELECT items", "items",
		func(ctx context.Context) (any, error) { return h.store.lookup(ctx, id) })
}

func (h handler) aggregate(request *http.Request) response {
	return h.query(request.Context(), "scenario.aggregate", "SELECT aggregate", "",
		func(ctx context.Context) (any, error) { return h.store.sum(ctx) })
}

func (h handler) query(ctx context.Context, operation, query, collection string,
	read func(context.Context) (any, error),
) response {
	operationCtx, operationSpan := h.tracer.Start(ctx, operation)
	defer operationSpan.End()
	timeoutCtx, cancel := context.WithTimeout(operationCtx, h.dbTimeout)
	defer cancel()
	attributes := []attribute.KeyValue{
		attribute.String("db.system.name", "sqlite"), attribute.String("db.operation.name", "SELECT"),
	}
	if collection != "" {
		attributes = append(attributes, attribute.String("db.collection.name", collection))
	}
	queryCtx, querySpan := h.tracer.Start(timeoutCtx, query, trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attributes...))
	defer querySpan.End()
	value, err := read(queryCtx)
	switch {
	case err == nil:
		return response{status: http.StatusOK, body: value}
	case errors.Is(err, sql.ErrNoRows):
		return response{status: http.StatusNotFound, body: responseError{"item not found"}}
	}

	problem := classifyFailure(err, queryCtx.Err())
	markError(querySpan, problem)
	markError(operationSpan, problem)
	querySpan.RecordError(errors.New("database operation failed"))
	if problem == queryDeadline || problem == queryCanceled {
		return response{status: http.StatusGatewayTimeout, body: responseError{"database operation timed out"},
			failure: problem}
	}
	return response{status: http.StatusInternalServerError, body: responseError{"database operation failed"},
		failure: problem}
}

func markError(span trace.Span, problem failure) {
	if problem == "" {
		return
	}
	span.SetAttributes(attribute.String("error.type", string(problem)))
	span.SetStatus(codes.Error, string(problem))
}

func writeJSON(writer http.ResponseWriter, status int, body any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(body)
}
