package main

import (
	"slices"
	"testing"
	"time"
)

func TestConfigDefaults(t *testing.T) {
	cfg, err := loadConfig(func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.listen != "127.0.0.1:8080" || cfg.dbTimeout != 2*time.Second ||
		cfg.traces.Mode != "off" || cfg.traces.SampleRatio != 1 || cfg.traces.Environment != "development" ||
		cfg.traces.Endpoint != "http://127.0.0.1:4318/v1/traces" {
		t.Fatalf("unexpected configuration defaults: %+v", cfg)
	}
}

func TestConfigValidation(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
	}{
		{"invalid-instrumentation-mode", "TRACE_MODE", "broken"},
		{"malformed-listen-address", "LISTEN_ADDR", "example.invalid"},
		{"unbounded-port", "LISTEN_ADDR", ":65536"},
		{"named-port", "LISTEN_ADDR", ":http"},
		{"unbounded-query-deadline", "DB_TIMEOUT", "1m"},
		{"nonpositive-query-deadline", "DB_TIMEOUT", "-1s"},
		{"malformed-ratio", "TRACE_SAMPLE_RATIO", "abc"},
		{"not-a-number", "TRACE_SAMPLE_RATIO", "NaN"},
		{"ratio-over-one", "TRACE_SAMPLE_RATIO", "1.2"},
		{"ratio-under-zero", "TRACE_SAMPLE_RATIO", "-0.2"},
		{"endpoint-credentials", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "http://secret@127.0.0.1:4318/v1/traces"},
		{"endpoint-query", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "http://127.0.0.1:4318/v1/traces?foo=bar"},
		{"endpoint-missing-path", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "http://127.0.0.1:4318"},
		{"malformed-label", "DEPLOYMENT_ENVIRONMENT", "test production"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			values := map[string]string{"TRACE_MODE": "otlp", test.key: test.value}
			if _, err := loadConfig(func(key string) string { return values[key] }); err == nil {
				t.Fatalf("accepted invalid configuration for %s", test.key)
			}
		})
	}
}

func TestUnsupportedOTLPEnvironmentIsDiscarded(t *testing.T) {
	environ := []string{
		"OTEL_EXPORTER_OTLP_HEADERS=x-authorization=synthetic-canary",
		"OTEL_EXPORTER_OTLP_TRACES_CERTIFICATE=fixture-path",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=http://127.0.0.1:4318/v1/traces",
		"FIXTURE_UNRELATED=unchanged",
	}
	var removed []string
	if err := discardOTLPFallbacks(environ, func(key string) error {
		removed = append(removed, key)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(removed, []string{"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_TRACES_CERTIFICATE"}) {
		t.Fatalf("unexpected environment removal: %v", removed)
	}
}
