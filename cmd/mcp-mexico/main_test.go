package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/open-mexico/mcp-mexico/internal/format"
)

func TestParseFlagsDefaultsAndEnv(t *testing.T) {
	t.Setenv("DATAMX_BASE_URL", "https://ckan.example.mx")

	cfg, err := parseFlags(nil, io.Discard)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.transport != "stdio" || cfg.port != 8080 || cfg.defaultFormat != format.FormatTOON {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.datamxURL != "https://ckan.example.mx" {
		t.Fatalf("expected env DATAMX_BASE_URL override, got %q", cfg.datamxURL)
	}
	if cfg.maxRequestBodyBytes != defaultMaxRequestBodyBytes || cfg.enableMetrics || cfg.enablePprof || cfg.rateLimitPerSec != 0 {
		t.Fatalf("unexpected hardening defaults: %+v", cfg)
	}
}

func TestParseFlagsOverrides(t *testing.T) {
	cfg, err := parseFlags([]string{
		"--transport=http",
		"--host=127.0.0.1",
		"--port=9090",
		"--format=markdown",
		"--datamx-url=https://datos.test",
		"--http-timeout=5s",
		"--http-retries=2",
		"--cache-ttl=0",
		"--cache-max-entries=100",
		"--cors-allowed-origins=https://a.mx, https://b.mx",
		"--rate-limit=10.5",
		"--max-request-body-bytes=2048",
		"--enable-metrics=true",
		"--enable-pprof=true",
		"--log-level=debug",
	}, io.Discard)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.transport != "http" || cfg.host != "127.0.0.1" || cfg.port != 9090 || cfg.defaultFormat != format.FormatMarkdown {
		t.Fatalf("unexpected core overrides: %+v", cfg)
	}
	if cfg.httpTimeout != 5*time.Second || cfg.httpRetries != 2 || cfg.cacheTTL != 0 || cfg.cacheMaxEntries != 100 {
		t.Fatalf("unexpected client overrides: %+v", cfg)
	}
	if len(cfg.corsAllowedOrigins) != 2 || cfg.corsAllowedOrigins[0] != "https://a.mx" || cfg.corsAllowedOrigins[1] != "https://b.mx" {
		t.Fatalf("unexpected CORS origins: %#v", cfg.corsAllowedOrigins)
	}
	if cfg.rateLimitPerSec != 10.5 || cfg.maxRequestBodyBytes != 2048 || !cfg.enableMetrics || !cfg.enablePprof || cfg.logLevel != slog.LevelDebug {
		t.Fatalf("unexpected observability/security overrides: %+v", cfg)
	}
}

func TestParseFlagsErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{name: "bad transport", args: []string{"--transport=ws"}, want: "--transport"},
		{name: "port zero", args: []string{"--port=0"}, want: "--port"},
		{name: "port too high", args: []string{"--port=70000"}, want: "--port"},
		{name: "non-positive timeout", args: []string{"--http-timeout=0s"}, want: "--http-timeout"},
		{name: "zero retries", args: []string{"--http-retries=0"}, want: "--http-retries"},
		{name: "negative cache ttl", args: []string{"--cache-ttl=-1s"}, want: "--cache-ttl"},
		{name: "negative cache max", args: []string{"--cache-max-entries=-1"}, want: "--cache-max-entries"},
		{name: "negative rate limit", args: []string{"--rate-limit=-0.1"}, want: "--rate-limit"},
		{name: "non-positive max body", args: []string{"--max-request-body-bytes=0"}, want: "--max-request-body-bytes"},
		{name: "bad format", args: []string{"--format=xml"}, want: "formato no soportado"},
		{name: "bad log level", args: []string{"--log-level=trace"}, want: "--log-level"},
		{name: "unknown flag", args: []string{"--unknown=1"}, want: "flag provided"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseFlags(tc.args, io.Discard); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("parseFlags(%v): want error containing %q, got %v", tc.args, tc.want, err)
			}
		})
	}
}

func TestParseLogLevel(t *testing.T) {
	cases := []struct {
		in      string
		want    slog.Level
		wantErr bool
	}{
		{"debug", slog.LevelDebug, false},
		{"INFO", slog.LevelInfo, false},
		{"warn", slog.LevelWarn, false},
		{"warning", slog.LevelWarn, false},
		{"error", slog.LevelError, false},
		{"verbose", 0, true},
	}
	for _, tc := range cases {
		got, err := parseLogLevel(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseLogLevel(%q): expected error", tc.in)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("parseLogLevel(%q) = (%v, %v), want (%v, nil)", tc.in, got, err, tc.want)
		}
	}
}

func TestRunInvalidConfig(t *testing.T) {
	var stderr bytes.Buffer
	err := run(context.Background(), []string{"--transport=invalid"}, &stderr)
	if err == nil || !strings.Contains(err.Error(), "configuración inválida") {
		t.Fatalf("expected configuration error from run, got %v", err)
	}
}
