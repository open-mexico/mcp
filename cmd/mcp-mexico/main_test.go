package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
	"github.com/open-mexico/mcp-mexico/internal/server"
)

var allConfigEnvKeys = []string{
	"PORT",
	"MCP_TRANSPORT",
	"MCP_HOST",
	"MCP_PUBLIC_URL",
	"MCP_FORMAT",
	"MCP_PORTALS",
	"MCP_LOG_LEVEL",
	"MCP_LOG_FORMAT",
	"MCP_QUERY_LOG_FILE",
	"MCP_UPSTREAM_LOG_FILE",
	"DATAMX_BASE_URL",
	"INEGI_TOKEN",
	"INEGI_DENUE_TOKEN",
	"INEGI_DENUE_BASE_URL",
	"INEGI_INDICADORES_TOKEN",
	"INEGI_INDICADORES_BASE_URL",
	"INEGI_SAKBE_TOKEN",
	"INEGI_SAKBE_BASE_URL",
	"BANXICO_SIE_TOKEN",
	"BANXICO_SIE_BASE_URL",
	"SENTRY_DSN",
	"SENTRY_ENVIRONMENT",
	"SENTRY_TRACES_SAMPLE_RATE",
}

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, k := range allConfigEnvKeys {
		t.Setenv(k, "")
	}
}

func TestParseFlagsDefaultsAndEnv(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("PORT", "9091")
	t.Setenv("MCP_PUBLIC_URL", "https://mcp.open-mexico.com/")
	t.Setenv("DATAMX_BASE_URL", "https://ckan.example.mx/")
	t.Setenv("INEGI_DENUE_TOKEN", "11111111-2222-3333-4444-555555555555")
	t.Setenv("INEGI_DENUE_BASE_URL", "https://inegi.example.mx/")
	t.Setenv("MCP_PORTALS", "cdmx, IMSS")
	t.Setenv("SENTRY_DSN", "https://key@sentry.example.mx/1")
	t.Setenv("SENTRY_ENVIRONMENT", "staging")
	t.Setenv("SENTRY_TRACES_SAMPLE_RATE", "0.25")
	t.Setenv("MCP_QUERY_LOG_FILE", "logs/mcp-queries.jsonl")
	t.Setenv("MCP_UPSTREAM_LOG_FILE", "logs/upstream-api.jsonl")

	cfg, err := parseFlags(nil, io.Discard)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.transport != "stdio" || cfg.port != 9091 || cfg.defaultFormat != format.FormatTOON || cfg.logFormat != "text" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.datamxURL != "https://ckan.example.mx" {
		t.Fatalf("expected env DATAMX_BASE_URL override trimmed, got %q", cfg.datamxURL)
	}
	if cfg.inegiDENUEToken != "11111111-2222-3333-4444-555555555555" || cfg.inegiDENUEURL != "https://inegi.example.mx" {
		t.Fatalf("unexpected INEGI DENUE env defaults: token=%q url=%q", cfg.inegiDENUEToken, cfg.inegiDENUEURL)
	}
	if cfg.publicURL != "https://mcp.open-mexico.com" {
		t.Fatalf("expected env MCP_PUBLIC_URL trimmed, got %q", cfg.publicURL)
	}
	if len(cfg.portalIDs) != 2 || cfg.portalIDs[0] != "cdmx" || cfg.portalIDs[1] != "imss" {
		t.Fatalf("expected env MCP_PORTALS [cdmx imss], got %#v", cfg.portalIDs)
	}
	if cfg.federatedTimeout != 8*time.Second {
		t.Fatalf("expected default federatedTimeout 8s, got %v", cfg.federatedTimeout)
	}
	if cfg.cacheMaxBytes != client.DefaultCacheMaxBytes || cfg.maxConcurrentRequests != server.DefaultMaxConcurrentRequests {
		t.Fatalf("unexpected safety defaults: %+v", cfg)
	}
	if cfg.sentryDSN != "https://key@sentry.example.mx/1" || cfg.sentryEnvironment != "staging" || cfg.sentrySampleRate != 0.25 {
		t.Fatalf("unexpected sentry env defaults: %+v", cfg)
	}
	if cfg.queryLogFile != "logs/mcp-queries.jsonl" || cfg.upstreamLogFile != "logs/upstream-api.jsonl" {
		t.Fatalf("unexpected dev log env defaults: query=%q upstream=%q", cfg.queryLogFile, cfg.upstreamLogFile)
	}
}

func TestParseFlagsOverrides(t *testing.T) {
	clearConfigEnv(t)
	cfg, err := parseFlags([]string{
		"--transport=http",
		"--host=127.0.0.1",
		"--port=9090",
		"--public-url=https://mcp.open-mexico.com/",
		"--format=markdown",
		"--datamx-url=https://datos.test",
		"--inegi-denue-token=aaaa-bbbb-cccc",
		"--inegi-denue-url=https://denue.test/",
		"--portals=datamx,jalisco,datamx",
		"--federated-timeout=4s",
		"--http-timeout=5s",
		"--http-retries=2",
		"--cache-ttl=0",
		"--cache-max-entries=100",
		"--cache-max-bytes=1048576",
		"--cors-allowed-origins=https://a.mx, https://b.mx",
		"--rate-limit=10.5",
		"--trusted-proxies=10.0.0.0/8, 127.0.0.1",
		"--max-request-body-bytes=2048",
		"--max-concurrent-requests=16",
		"--sentry-dsn=",
		"--sentry-environment=dev",
		"--sentry-traces-sample-rate=0.5",
		"--log-level=debug",
		"--query-log-file=/tmp/q.jsonl",
		"--upstream-log-file=/tmp/u.jsonl",
	}, io.Discard)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.transport != "http" || cfg.host != "127.0.0.1" || cfg.port != 9090 || cfg.publicURL != "https://mcp.open-mexico.com" || cfg.defaultFormat != format.FormatMarkdown {
		t.Fatalf("unexpected core overrides: %+v", cfg)
	}
	if cfg.httpTimeout != 5*time.Second || cfg.httpRetries != 2 || cfg.cacheTTL != 0 || cfg.cacheMaxEntries != 100 || cfg.cacheMaxBytes != 1048576 {
		t.Fatalf("unexpected client overrides: %+v", cfg)
	}
	if len(cfg.portalIDs) != 2 || cfg.portalIDs[0] != "datamx" || cfg.portalIDs[1] != "jalisco" || cfg.federatedTimeout != 4*time.Second {
		t.Fatalf("unexpected portal overrides: ids=%#v timeout=%v", cfg.portalIDs, cfg.federatedTimeout)
	}
	if len(cfg.corsAllowedOrigins) != 2 || cfg.corsAllowedOrigins[0] != "https://a.mx" || cfg.corsAllowedOrigins[1] != "https://b.mx" {
		t.Fatalf("unexpected CORS origins: %#v", cfg.corsAllowedOrigins)
	}
	if len(cfg.trustedProxies) != 2 {
		t.Fatalf("expected 2 trusted proxies, got %#v", cfg.trustedProxies)
	}
	if cfg.rateLimitPerSec != 10.5 || cfg.maxRequestBodyBytes != 2048 || cfg.maxConcurrentRequests != 16 || cfg.logLevel != slog.LevelDebug {
		t.Fatalf("unexpected security overrides: %+v", cfg)
	}
	if cfg.sentryEnvironment != "dev" || cfg.sentrySampleRate != 0.5 {
		t.Fatalf("unexpected sentry overrides: %+v", cfg)
	}
	if cfg.queryLogFile != "/tmp/q.jsonl" || cfg.upstreamLogFile != "/tmp/u.jsonl" {
		t.Fatalf("unexpected dev log overrides: query=%q upstream=%q", cfg.queryLogFile, cfg.upstreamLogFile)
	}
	if cfg.inegiDENUEToken != "aaaa-bbbb-cccc" || cfg.inegiDENUEURL != "https://denue.test" {
		t.Fatalf("unexpected INEGI DENUE overrides: token=%q url=%q", cfg.inegiDENUEToken, cfg.inegiDENUEURL)
	}

	// Fail-fast token validation must reject invalid tokens without echoing the secret value.
	const badToken = "bad token/with?chars"
	for _, flagName := range []string{
		"--inegi-token",
		"--inegi-denue-token",
		"--inegi-indicadores-token",
		"--inegi-sakbe-token",
		"--banxico-sie-token",
	} {
		if _, err := parseFlags([]string{flagName + "=" + badToken}, io.Discard); err == nil {
			t.Fatalf("expected fail-fast error for invalid %s", flagName)
		} else if strings.Contains(err.Error(), badToken) {
			t.Fatalf("error message for %s leaked invalid token: %v", flagName, err)
		}
	}
}

func TestParseFlagsINEGISharedTokenAndSeparateSakbeBanxico(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("INEGI_TOKEN", "shared-inegi-token-1234")
	t.Setenv("INEGI_DENUE_TOKEN", "")
	t.Setenv("INEGI_INDICADORES_TOKEN", "")
	t.Setenv("INEGI_SAKBE_TOKEN", "")
	t.Setenv("BANXICO_SIE_TOKEN", "")

	cfg, err := parseFlags(nil, io.Discard)
	if err != nil {
		t.Fatalf("parseFlags with shared INEGI_TOKEN failed: %v", err)
	}
	if cfg.inegiDENUEToken != "shared-inegi-token-1234" || cfg.inegiIndicadoresToken != "shared-inegi-token-1234" {
		t.Fatalf("expected INEGI_TOKEN to populate both DENUE and Indicadores tokens, got denue=%q ind=%q", cfg.inegiDENUEToken, cfg.inegiIndicadoresToken)
	}
	if cfg.inegiSakbeToken != "" || cfg.banxicoSIEToken != "" {
		t.Fatalf("expected Sakbe and Banxico tokens to remain strictly separate/empty, got sakbe=%q bmx=%q", cfg.inegiSakbeToken, cfg.banxicoSIEToken)
	}

	// Specific overrides take precedence over INEGI_TOKEN, while Sakbe & Banxico configure independently.
	cfgOverride, err := parseFlags([]string{
		"--inegi-indicadores-token=override-ind-token",
		"--inegi-indicadores-url=https://ind.test/",
		"--inegi-sakbe-token=sakbe-own-token-5678",
		"--inegi-sakbe-url=https://sakbe.test/",
		"--banxico-sie-token=banxico-own-token-12345678",
		"--banxico-sie-url=https://banxico.test/",
	}, io.Discard)
	if err != nil {
		t.Fatalf("parseFlags overrides failed: %v", err)
	}
	if cfgOverride.inegiDENUEToken != "shared-inegi-token-1234" {
		t.Fatalf("expected DENUE to still inherit INEGI_TOKEN, got %q", cfgOverride.inegiDENUEToken)
	}
	if cfgOverride.inegiIndicadoresToken != "override-ind-token" || cfgOverride.inegiIndicadoresURL != "https://ind.test" {
		t.Fatalf("unexpected Indicadores override: token=%q url=%q", cfgOverride.inegiIndicadoresToken, cfgOverride.inegiIndicadoresURL)
	}
	if cfgOverride.inegiSakbeToken != "sakbe-own-token-5678" || cfgOverride.inegiSakbeURL != "https://sakbe.test" {
		t.Fatalf("unexpected Sakbe override: token=%q url=%q", cfgOverride.inegiSakbeToken, cfgOverride.inegiSakbeURL)
	}
	if cfgOverride.banxicoSIEToken != "banxico-own-token-12345678" || cfgOverride.banxicoSIEURL != "https://banxico.test" {
		t.Fatalf("unexpected Banxico override: token=%q url=%q", cfgOverride.banxicoSIEToken, cfgOverride.banxicoSIEURL)
	}
}

func TestParseFlagsErrors(t *testing.T) {
	clearConfigEnv(t)
	cases := []struct {
		name string
		args []string
		want string
	}{
		{name: "bad transport", args: []string{"--transport=ws"}, want: "--transport"},
		{name: "port zero", args: []string{"--port=0"}, want: "--port"},
		{name: "port too high", args: []string{"--port=70000"}, want: "--port"},
		{name: "bad datamx scheme", args: []string{"--datamx-url=file:///etc/passwd"}, want: "--datamx-url"},
		{name: "bad public url scheme", args: []string{"--public-url=file:///etc/passwd"}, want: "--public-url"},
		{name: "public url userinfo", args: []string{"--public-url=https://u:p@example.mx"}, want: "credenciales"},
		{name: "datamx userinfo", args: []string{"--datamx-url=https://u:p@datamx.io"}, want: "credenciales"},
		{name: "datamx no host", args: []string{"--datamx-url=https://"}, want: "host"},
		{name: "unknown portal", args: []string{"--portals=cdmx,noexiste"}, want: "--portals"},
		{name: "non-positive federated timeout", args: []string{"--federated-timeout=0s"}, want: "--federated-timeout"},
		{name: "non-positive timeout", args: []string{"--http-timeout=0s"}, want: "--http-timeout"},
		{name: "zero retries", args: []string{"--http-retries=0"}, want: "--http-retries"},
		{name: "negative cache ttl", args: []string{"--cache-ttl=-1s"}, want: "--cache-ttl"},
		{name: "negative cache max", args: []string{"--cache-max-entries=-1"}, want: "--cache-max-entries"},
		{name: "negative cache bytes", args: []string{"--cache-max-bytes=-1"}, want: "--cache-max-bytes"},
		{name: "negative rate limit", args: []string{"--rate-limit=-0.1"}, want: "--rate-limit"},
		{name: "invalid trusted proxy", args: []string{"--trusted-proxies=not-an-ip"}, want: "--trusted-proxies"},
		{name: "non-positive max body", args: []string{"--max-request-body-bytes=0"}, want: "--max-request-body-bytes"},
		{name: "zero max concurrent", args: []string{"--max-concurrent-requests=0"}, want: "--max-concurrent-requests"},
		{name: "sample rate too low", args: []string{"--sentry-traces-sample-rate=-0.1"}, want: "--sentry-traces-sample-rate"},
		{name: "sample rate too high", args: []string{"--sentry-traces-sample-rate=1.5"}, want: "--sentry-traces-sample-rate"},
		{name: "bad format", args: []string{"--format=xml"}, want: "formato no soportado"},
		{name: "bad log level", args: []string{"--log-level=trace"}, want: "--log-level"},
		{name: "bad log format", args: []string{"--log-format=yaml"}, want: "--log-format"},
		{name: "removed enable-metrics", args: []string{"--enable-metrics"}, want: "flag provided"},
		{name: "removed enable-pprof", args: []string{"--enable-pprof"}, want: "flag provided"},
		{name: "cors bad scheme rejected", args: []string{"--cors-allowed-origins=ftp://a.mx"}, want: "--cors-allowed-origins"},
		{name: "cors path rejected", args: []string{"--cors-allowed-origins=https://a.mx/app"}, want: "--cors-allowed-origins"},
		{name: "cors userinfo rejected", args: []string{"--cors-allowed-origins=https://u:p@a.mx"}, want: "--cors-allowed-origins"},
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

func TestRunInvalidConfigAndVersionAndEnvPort(t *testing.T) {
	clearConfigEnv(t)
	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []string{"--version"}, &stdout, &stderr); err != nil {
		t.Fatalf("unexpected error for --version: %v", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(stdout.String()), "mcp-mexico ") {
		t.Fatalf("unexpected --version output: %q", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	err := run(context.Background(), []string{"--transport=invalid"}, &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "configuración inválida") {
		t.Fatalf("expected configuration error from run, got %v", err)
	}

	cfg, err := parseFlags([]string{"--log-format=json", "--cache-max-bytes=0"}, io.Discard)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.logFormat != "json" || cfg.cacheMaxBytes != 0 {
		t.Fatalf("unexpected overrides: logFormat=%q cacheMaxBytes=%d", cfg.logFormat, cfg.cacheMaxBytes)
	}

	t.Setenv("PORT", "invalid")
	if _, err := parseFlags(nil, io.Discard); err == nil || !strings.Contains(err.Error(), "PORT") {
		t.Fatalf("expected invalid PORT env error, got %v", err)
	}
}

func TestTwelveFactorEnvVarsAndSampleRateError(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("MCP_TRANSPORT", "http")
	t.Setenv("MCP_HOST", "127.0.0.1")
	t.Setenv("MCP_FORMAT", "json")
	t.Setenv("MCP_LOG_LEVEL", "warn")
	t.Setenv("MCP_LOG_FORMAT", "json")

	cfg, err := parseFlags(nil, io.Discard)
	if err != nil {
		t.Fatalf("unexpected error with 12-factor env vars: %v", err)
	}
	if cfg.transport != "http" || cfg.host != "127.0.0.1" || cfg.defaultFormat != format.FormatJSON || cfg.logLevel != slog.LevelWarn || cfg.logFormat != "json" {
		t.Fatalf("unexpected 12-factor config: %+v", cfg)
	}

	// CLI flag overrides env var.
	cfgOverride, err := parseFlags([]string{"--transport=stdio", "--format=markdown"}, io.Discard)
	if err != nil {
		t.Fatalf("unexpected error with CLI overrides: %v", err)
	}
	if cfgOverride.transport != "stdio" || cfgOverride.defaultFormat != format.FormatMarkdown {
		t.Fatalf("CLI flag did not override env: %+v", cfgOverride)
	}

	t.Setenv("SENTRY_TRACES_SAMPLE_RATE", "not-a-float")
	if _, err := parseFlags(nil, io.Discard); err == nil || !strings.Contains(err.Error(), "SENTRY_TRACES_SAMPLE_RATE") {
		t.Fatalf("expected invalid SENTRY_TRACES_SAMPLE_RATE error, got %v", err)
	}
}

func TestExtractExplicitLoopbackHosts(t *testing.T) {
	cases := []struct {
		raw  string
		want []string
	}{
		{raw: "https://datamx.io", want: nil},
		{raw: "http://169.254.169.254/latest/meta-data", want: nil},
		{raw: "http://10.0.0.5:8080", want: nil},
		{raw: "http://127.0.0.1:54321", want: []string{"127.0.0.1:54321"}},
		{raw: "http://127.0.0.1", want: []string{"127.0.0.1:80"}},
		{raw: "https://localhost", want: []string{"localhost:443"}},
		{raw: "http://[::1]:9000", want: []string{"[::1]:9000"}},
		{raw: "://invalid", want: nil},
	}
	for _, tc := range cases {
		got := extractExplicitLoopbackHosts(tc.raw)
		if len(got) != len(tc.want) || (len(got) == 1 && got[0] != tc.want[0]) {
			t.Errorf("extractExplicitLoopbackHosts(%q) = %#v, want %#v", tc.raw, got, tc.want)
		}
	}
}

func TestRunHealthcheckAndStdioCanceled(t *testing.T) {
	clearConfigEnv(t)
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()

	u, err := url.Parse(okSrv.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("parse port: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if err := run(context.Background(), []string{"--healthcheck", "--host=127.0.0.1", "--port=" + strconv.Itoa(port)}, &stdout, &stderr); err != nil {
		t.Fatalf("expected --healthcheck 200 OK to succeed, got %v", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected empty stdout during --healthcheck, got %q", stdout.String())
	}

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer failSrv.Close()
	fu, _ := url.Parse(failSrv.URL)
	fPort := fu.Port()
	if err := run(context.Background(), []string{"--healthcheck", "--host=127.0.0.1", "--port=" + fPort}, &stdout, &stderr); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("expected --healthcheck 503 error, got %v", err)
	}

	// Canceled stdio run exits cleanly without writing anything to stdout.
	stdout.Reset()
	stderr.Reset()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := run(ctx, []string{"--transport=stdio"}, &stdout, &stderr); err != nil {
		t.Fatalf("expected clean exit on canceled stdio context, got %v", err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("expected pure empty stdout on canceled stdio run, got %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "starting mcp server") {
		t.Fatalf("expected startup log on stderr, got %q", stderr.String())
	}
}
