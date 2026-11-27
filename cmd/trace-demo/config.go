package main

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/soroushneyestani/opentelemetry-trace-demo/internal/telemetry"
)

type config struct {
	listen    string
	dbTimeout time.Duration
	traces    telemetry.Config
}

func loadConfig(lookup func(string) string) (config, error) {
	value := func(key, defaultValue string) string {
		if configured := lookup(key); configured != "" {
			return configured
		}
		return defaultValue
	}
	cfg := config{
		listen: value("LISTEN_ADDR", "127.0.0.1:8080"),
		traces: telemetry.Config{
			Mode:        value("TRACE_MODE", "off"),
			Endpoint:    value("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "http://127.0.0.1:4318/v1/traces"),
			Environment: value("DEPLOYMENT_ENVIRONMENT", "development"),
		},
	}
	_, port, err := net.SplitHostPort(cfg.listen)
	if err != nil {
		return config{}, errors.New("LISTEN_ADDR must be a host and numeric port")
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return config{}, errors.New("LISTEN_ADDR must be a host and numeric port")
	}
	cfg.dbTimeout, err = time.ParseDuration(value("DB_TIMEOUT", "2s"))
	if err != nil || cfg.dbTimeout < time.Millisecond || cfg.dbTimeout > 5*time.Second {
		return config{}, errors.New("DB_TIMEOUT must be between 1ms and 5s")
	}
	cfg.traces.SampleRatio, err = strconv.ParseFloat(value("TRACE_SAMPLE_RATIO", "1"), 64)
	if err != nil {
		return config{}, errors.New("TRACE_SAMPLE_RATIO must be a number between zero and one")
	}
	if err := cfg.traces.Validate(); err != nil {
		return config{}, err
	}
	return cfg, nil
}

// The SDK reads fallbacks before applying explicit options. Keep that read
// within the application's supported configuration in this process.
func discardOTLPFallbacks(environ []string, unset func(string) error) error {
	for _, value := range environ {
		key, _, _ := strings.Cut(value, "=")
		upper := strings.ToUpper(key)
		if strings.HasPrefix(upper, "OTEL_EXPORTER_OTLP") && upper != "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT" {
			if err := unset(key); err != nil {
				return err
			}
		}
	}
	return nil
}
