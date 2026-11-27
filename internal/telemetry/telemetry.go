// Package telemetry owns the trace provider and the bounded OTLP export path.
package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
)

const (
	ServiceName    = "otel-trace-demo"
	ServiceVersion = "0.1.0"
	exportTimeout  = 750 * time.Millisecond
)

var environmentName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
var errTraceExport = errors.New("trace export failed")

// ConfigureErrorLogging makes otherwise unstructured SDK diagnostics safe for the service log.
func ConfigureErrorLogging(logger *slog.Logger) {
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		if !errors.Is(err, errTraceExport) {
			logger.Warn("trace SDK reported an error", "event", "trace_sdk_error")
		}
	}))
}

// Config controls trace recording and export for one service instance.
type Config struct {
	Mode        string
	Endpoint    string
	Environment string
	SampleRatio float64
}

func (cfg Config) Validate() error {
	if cfg.Mode != "off" && cfg.Mode != "otlp" {
		return errors.New("TRACE_MODE must be off or otlp")
	}
	if math.IsNaN(cfg.SampleRatio) || cfg.SampleRatio < 0 || cfg.SampleRatio > 1 {
		return errors.New("TRACE_SAMPLE_RATIO must be between zero and one")
	}
	if !environmentName.MatchString(cfg.Environment) {
		return errors.New("DEPLOYMENT_ENVIRONMENT must be a short lowercase environment label")
	}
	if cfg.Mode == "otlp" {
		endpoint, err := url.Parse(cfg.Endpoint)
		if err != nil || (endpoint.Scheme != "http" && endpoint.Scheme != "https") ||
			endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Path == "" ||
			endpoint.ForceQuery || endpoint.RawQuery != "" || endpoint.Fragment != "" {
			return errors.New("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT must be an HTTP or HTTPS URL with a path and no credentials, query, or fragment")
		}
	}
	return nil
}

// Runtime provides a tracer provider with an explicit, caller-bounded shutdown.
type Runtime struct {
	Provider trace.TracerProvider
	shutdown func(context.Context) error
}

func New(ctx context.Context, cfg Config, logger *slog.Logger) (*Runtime, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.Mode == "off" {
		return &Runtime{Provider: noop.NewTracerProvider(), shutdown: func(context.Context) error { return nil }}, nil
	}

	dialer := net.Dialer{Timeout: exportTimeout}
	transport := &http.Transport{
		DialContext:         dialer.DialContext,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        2,
		IdleConnTimeout:     30 * time.Second,
		TLSHandshakeTimeout: exportTimeout,
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   exportTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	exporter, err := otlptracehttp.New(ctx,
		otlptracehttp.WithEndpointURL(cfg.Endpoint),
		otlptracehttp.WithEncoding(otlptracehttp.EncodingProtobuf),
		otlptracehttp.WithCompression(otlptracehttp.NoCompression),
		otlptracehttp.WithHeaders(map[string]string{}),
		otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}),
		otlptracehttp.WithHTTPClient(client),
		otlptracehttp.WithTimeout(exportTimeout),
		otlptracehttp.WithMaxResponseSize(64<<10),
	)
	if err != nil {
		return nil, errors.New("could not initialize the OTLP exporter")
	}

	provider := sdktrace.NewTracerProvider(
		sdktrace.WithResource(resource.NewSchemaless(
			attribute.String("service.name", ServiceName),
			attribute.String("service.version", ServiceVersion),
			attribute.String("deployment.environment.name", cfg.Environment),
		)),
		sdktrace.WithSampler(sampler(cfg.SampleRatio)),
		sdktrace.WithBatcher(sanitizedExporter{SpanExporter: exporter, logger: logger},
			sdktrace.WithMaxQueueSize(2048), sdktrace.WithMaxExportBatchSize(256),
			sdktrace.WithBatchTimeout(200*time.Millisecond), sdktrace.WithExportTimeout(exportTimeout)),
	)
	return &Runtime{Provider: provider, shutdown: func(ctx context.Context) error {
		defer transport.CloseIdleConnections()
		return provider.Shutdown(ctx)
	}}, nil
}

func sampler(ratio float64) sdktrace.Sampler {
	local := sdktrace.TraceIDRatioBased(ratio)
	return sdktrace.ParentBased(local, sdktrace.WithRemoteParentSampled(local), sdktrace.WithRemoteParentNotSampled(local))
}

func (rt *Runtime) Shutdown(ctx context.Context) error {
	return rt.shutdown(ctx)
}

type sanitizedExporter struct {
	sdktrace.SpanExporter
	logger *slog.Logger
}

func (exp sanitizedExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	if err := exp.SpanExporter.ExportSpans(ctx, spans); err != nil {
		// A response body can contain arbitrary diagnostic or authentication text.
		exp.logger.Warn("trace export failed", "event", "trace_export_failed", "span_count", len(spans))
		return errTraceExport
	}
	return nil
}
