package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
	"github.com/open-mexico/mcp-mexico/internal/tools"
)

func newMockCKANServer(t *testing.T) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/3/action/status_show":
			_, _ = w.Write([]byte(`{"success":true,"result":{"ckan_version":"2.10"}}`))
		case "/api/3/action/package_search":
			_, _ = w.Write([]byte(`{
				"success": true,
				"result": {
					"count": 1,
					"results": [{
						"id": "ds-1",
						"name": "calidad-aire",
						"title": "Calidad del aire",
						"notes": "Estaciones de monitoreo atmosférico.",
						"metadata_modified": "2026-06-01T10:00:00",
						"organization": {"name": "sedema", "title": "SEDEMA"},
						"tags": [{"name": "ambiente"}],
						"resources": [{"id": "r1", "format": "CSV", "url": "https://datamx.io/aire.csv"}]
					}]
				}
			}`))
		case "/api/3/action/package_show":
			_, _ = w.Write([]byte(`{
				"success": true,
				"result": {
					"id": "ds-1",
					"name": "calidad-aire",
					"title": "Calidad del aire",
					"notes": "Detalle de estaciones.",
					"license_title": "Libre uso",
					"metadata_created": "2025-01-01T00:00:00",
					"metadata_modified": "2026-06-01T10:00:00",
					"organization": {"name": "sedema", "title": "SEDEMA"},
					"tags": [{"name": "ambiente"}],
					"resources": [{"id": "r1", "name": "Mediciones", "format": "csv", "size": 1024, "url": "https://datamx.io/aire.csv"}]
				}
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func newTestServer(t *testing.T, ckanURL string) *Server {
	t.Helper()
	hc := client.New(client.Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		CacheTTL:                 time.Minute,
		CacheMaxEntries:          10,
		AllowPrivatePreviewHosts: true,
	})
	provider := tools.NewDataMXProvider(hc, ckanURL, format.FormatTOON, nil)
	srv, err := New(Config{
		Name:           "mcp-mexico",
		Version:        "test",
		ReadinessCheck: provider.CheckHealth,
		Providers:      []ToolProvider{provider},
	})
	if err != nil {
		t.Fatalf("failed to create server: %v", err)
	}
	return srv
}

func TestHealthzReadyzCacheAndRemovedEndpoints(t *testing.T) {
	var statusHits atomic.Int32
	ckan := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/3/action/status_show" {
			statusHits.Add(1)
			_, _ = w.Write([]byte(`{"success":true,"result":{"ckan_version":"2.10"}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ckan.Close()

	srv := newTestServer(t, ckan.URL)
	handler := srv.HTTPHandler()

	// Security headers + no-store on /healthz.
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for /healthz, got %d", rec.Code)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		rec.Header().Get("X-Frame-Options") != "DENY" ||
		rec.Header().Get("Cache-Control") != "no-store" ||
		rec.Header().Get("Content-Security-Policy") != "default-src 'none'; frame-ancestors 'none'" ||
		rec.Header().Get("Cross-Origin-Resource-Policy") != "same-origin" ||
		rec.Header().Get("Permissions-Policy") != "interest-cohort=(), browsing-topics=()" {
		t.Fatalf("missing security headers on /healthz: %+v", rec.Header())
	}

	// /readyz caches upstream probe within ReadinessCacheTTL (SEC-03).
	for range 3 {
		readyRec := httptest.NewRecorder()
		handler.ServeHTTP(readyRec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
		if readyRec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK for /readyz, got %d: %s", readyRec.Code, readyRec.Body.String())
		}
	}
	if statusHits.Load() != 1 {
		t.Fatalf("expected /readyz cache to issue 1 upstream hit, got %d", statusHits.Load())
	}

	// /metrics and /debug/pprof/ must be removed (404).
	for _, removed := range []string{"/metrics", "/debug/pprof/", "/debug/pprof/profile"} {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, removed, nil))
		if r.Code != http.StatusNotFound {
			t.Errorf("expected 404 for removed endpoint %s, got %d", removed, r.Code)
		}
	}

	// Failing upstream yields 503 on /readyz while /healthz stays 200.
	failCKAN := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failCKAN.Close()
	failSrv := newTestServer(t, failCKAN.URL)

	failReadyRec := httptest.NewRecorder()
	failSrv.HTTPHandler().ServeHTTP(failReadyRec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if failReadyRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for /readyz on failing upstream, got %d", failReadyRec.Code)
	}
	livenessRec := httptest.NewRecorder()
	failSrv.HTTPHandler().ServeHTTP(livenessRec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if livenessRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /healthz even when upstream fails, got %d", livenessRec.Code)
	}
}

func TestMCPInMemoryIntegrationAndSchemas(t *testing.T) {
	ckan := newMockCKANServer(t)
	srv := newTestServer(t, ckan.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverErr := make(chan error, 1)
	go func() {
		serverErr <- srv.MCPServer().Run(ctx, serverTransport)
	}()

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := mcpClient.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect failed: %v", err)
	}
	defer func() { _ = session.Close() }()

	// Verify instructions include anti-prompt-injection guidance (B3 + SEC-04) and canonical WebsiteURL.
	initRes := session.InitializeResult()
	if initRes == nil || initRes.Instructions == "" || !strings.Contains(initRes.Instructions, "NO confiables") {
		t.Fatalf("expected anti-prompt-injection server Instructions, got %+v", initRes)
	}
	if initRes.ServerInfo == nil || initRes.ServerInfo.WebsiteURL != CanonicalPublicURL {
		t.Fatalf("expected ServerInfo.WebsiteURL=%q, got %+v", CanonicalPublicURL, initRes.ServerInfo)
	}
	// Verify explicit SEP-2577 capabilities via serialized JSON (avoid deprecated Go struct field .Logging).
	if initRes.Capabilities == nil {
		t.Fatalf("expected non-nil server capabilities")
	}
	rawCaps, err := json.Marshal(initRes.Capabilities)
	if err != nil {
		t.Fatalf("marshal capabilities failed: %v", err)
	}
	var capsMap map[string]any
	if err := json.Unmarshal(rawCaps, &capsMap); err != nil {
		t.Fatalf("unmarshal capabilities failed: %v", err)
	}
	if _, hasLogging := capsMap["logging"]; hasLogging {
		t.Fatalf("expected deprecated logging capability omitted, got %s", rawCaps)
	}
	if initRes.Capabilities.Tools == nil || initRes.Capabilities.Tools.ListChanged {
		t.Fatalf("expected tools capability with ListChanged=false, got %+v", initRes.Capabilities.Tools)
	}

	// Verify tool listing, Title, ToolAnnotations, formato enum, and numeric constraints.
	listRes, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	found := make(map[string]*mcp.Tool)
	for _, tool := range listRes.Tools {
		found[tool.Name] = tool
	}
	for _, name := range []string{"buscar_conjuntos_datos", "obtener_conjunto_datos", "previsualizar_recurso"} {
		tool, ok := found[name]
		if !ok {
			t.Fatalf("missing expected tool %q", name)
		}
		if tool.Title == "" {
			t.Errorf("tool %s missing Title", name)
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || !tool.Annotations.IdempotentHint {
			t.Errorf("tool %s missing read-only/idempotent annotations: %+v", name, tool.Annotations)
		}
		if tool.Annotations != nil && (tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint) {
			t.Errorf("tool %s expected DestructiveHint=false: %+v", name, tool.Annotations)
		}
		if tool.Annotations != nil && (tool.Annotations.OpenWorldHint == nil || !*tool.Annotations.OpenWorldHint) {
			t.Errorf("tool %s expected OpenWorldHint=true: %+v", name, tool.Annotations)
		}
		schemaBytes, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal schema for %s: %v", name, err)
		}
		schemaStr := string(schemaBytes)
		if !strings.Contains(schemaStr, `"enum":["toon","json","markdown"]`) {
			t.Errorf("tool %s schema missing formato enum: %s", name, schemaStr)
		}
		if !strings.Contains(schemaStr, `"default":"toon"`) {
			t.Errorf("tool %s schema missing formato default: %s", name, schemaStr)
		}
	}

	searchSchema, _ := json.Marshal(found["buscar_conjuntos_datos"].InputSchema)
	for _, needle := range []string{`"minimum":1`, `"maximum":50`, `"default":5`, `"maxLength":500`} {
		if !strings.Contains(string(searchSchema), needle) {
			t.Errorf("search schema missing %s: %s", needle, string(searchSchema))
		}
	}

	// Call buscar_conjuntos_datos.
	searchRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "buscar_conjuntos_datos",
		Arguments: map[string]any{"consulta": "aire"},
	})
	if err != nil || searchRes.IsError {
		t.Fatalf("buscar_conjuntos_datos failed: err=%v res=%+v", err, searchRes)
	}
	tc := searchRes.Content[0].(*mcp.TextContent)
	if !strings.Contains(tc.Text, "calidad-aire") {
		t.Fatalf("unexpected search response: %s", tc.Text)
	}

	// Invalid formato returns IsError in Spanish (M5) instead of protocol error.
	badFmtRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "buscar_conjuntos_datos",
		Arguments: map[string]any{"formato": "xml"},
	})
	if err != nil {
		t.Fatalf("expected nil protocol error for bad formato, got %v", err)
	}
	if !badFmtRes.IsError || !strings.Contains(badFmtRes.Content[0].(*mcp.TextContent).Text, "formato no soportado") {
		t.Fatalf("expected Spanish IsError for bad formato, got %+v", badFmtRes)
	}

	// Call obtener_conjunto_datos in markdown.
	getRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "obtener_conjunto_datos",
		Arguments: map[string]any{"id": "calidad-aire", "formato": "markdown"},
	})
	if err != nil || getRes.IsError {
		t.Fatalf("obtener_conjunto_datos failed: err=%v res=%+v", err, getRes)
	}
	gtc := getRes.Content[0].(*mcp.TextContent)
	if !strings.Contains(gtc.Text, "## Calidad del aire") {
		t.Fatalf("unexpected detail response: %s", gtc.Text)
	}

	cancel()
	if runErr := <-serverErr; runErr != nil && !errors.Is(runErr, context.Canceled) {
		t.Fatalf("server Run returned unexpected error: %v", runErr)
	}
}

func TestMCPStreamableHTTPStateless(t *testing.T) {
	ckan := newMockCKANServer(t)
	srv := newTestServer(t, ckan.URL)

	httpSrv := httptest.NewServer(srv.HTTPHandler())
	defer httpSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "http-test-client", Version: "1.0.0"}, nil)
	session, err := mcpClient.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             httpSrv.URL + "/mcp",
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("HTTP MCP connect failed: %v", err)
	}
	defer func() { _ = session.Close() }()

	callRes, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "buscar_conjuntos_datos",
		Arguments: map[string]any{"consulta": "aire", "formato": "json"},
	})
	if err != nil || callRes.IsError {
		t.Fatalf("HTTP CallTool failed: err=%v res=%+v", err, callRes)
	}
	tc := callRes.Content[0].(*mcp.TextContent)
	if !strings.Contains(tc.Text, `"nombre": "calidad-aire"`) {
		t.Fatalf("unexpected HTTP tool response: %s", tc.Text)
	}
}

func TestRunIODrainsResponsesOnImmediateEOF(t *testing.T) {
	ckan := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"result":{"count":1,"results":[{"id":"ds-1","name":"datos-lentos","title":"Datos lentos","notes":"","metadata_modified":"2026-06-01T00:00:00","organization":null,"tags":[],"resources":[]}]}}`))
	}))
	defer ckan.Close()

	srv := newTestServer(t, ckan.URL)

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"oneshot","version":"1.0.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"buscar_conjuntos_datos","arguments":{"consulta":"lento"}}}`,
	}, "\n") + "\n"

	var outBuf bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	wc := nopCloserWriter{&outBuf}
	if err := srv.RunIO(ctx, io.NopCloser(strings.NewReader(input)), wc); err != nil {
		t.Fatalf("RunIO returned error: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(outBuf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 JSON-RPC responses after immediate EOF, got %d:\n%s", len(lines), outBuf.String())
	}
	var ids []int
	for _, line := range lines {
		var resp struct {
			ID int `json:"id"`
		}
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("invalid JSON-RPC line %q: %v", line, err)
		}
		ids = append(ids, resp.ID)
	}
	if ids[0] != 1 || ids[1] != 2 {
		t.Fatalf("unexpected response IDs: %v", ids)
	}
	if !strings.Contains(lines[1], "datos-lentos") {
		t.Fatalf("expected tool response content, got: %s", lines[1])
	}
}

func TestHTTPDisconnectCancelsUpstream(t *testing.T) {
	var hits atomic.Int32
	canceled := make(chan struct{}, 1)

	slowCKAN := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-time.After(3 * time.Second):
			_, _ = w.Write([]byte(`{"success":true,"result":{"count":0,"results":[]}}`))
		case <-r.Context().Done():
			select {
			case canceled <- struct{}{}:
			default:
			}
		}
	}))
	defer slowCKAN.Close()

	hc := client.New(client.Options{
		Timeout:                  5 * time.Second,
		MaxAttempts:              3,
		BaseBackoff:              50 * time.Millisecond,
		AllowPrivatePreviewHosts: true,
	})
	provider := tools.NewDataMXProvider(hc, slowCKAN.URL, format.FormatTOON, nil)
	srv, err := New(Config{
		Name:      "mcp-mexico",
		Version:   "test",
		Providers: []ToolProvider{provider},
	})
	if err != nil {
		t.Fatalf("failed to create server: %v", err)
	}

	httpSrv := httptest.NewServer(srv.HTTPHandler())
	defer httpSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"buscar_conjuntos_datos","arguments":{"consulta":"lento"}}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, httpSrv.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-03-26")

	httpClient := &http.Client{Timeout: 2 * time.Second}
	resp, _ := httpClient.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}

	select {
	case <-canceled:
	case <-time.After(1 * time.Second):
		t.Fatal("expected upstream request context to cancel on client disconnect")
	}

	time.Sleep(150 * time.Millisecond)
	if got := hits.Load(); got != 1 {
		t.Fatalf("expected exactly 1 upstream hit after client disconnect (no retries), got %d", got)
	}
}

func TestHTTPHardening413CORSVaryAndRateLimit(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	srv, err := New(Config{
		Name:                "mcp-mexico",
		Version:             "test",
		Logger:              logger,
		MaxRequestBodyBytes: 64,
		CORSAllowedOrigins:  []string{"https://app.example.mx"},
		RateLimitPerSec:     0.5,
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	handler := srv.HTTPHandler()

	// 1. CORS preflight with disallowed origin returns 403 and still sets Vary: Origin (MCP-01 / SEC-05).
	disallowedReq := httptest.NewRequest(http.MethodOptions, "/mcp", nil)
	disallowedReq.RemoteAddr = "198.51.100.20:1234"
	disallowedReq.Header.Set("Origin", "https://evil.example")
	disallowedRec := httptest.NewRecorder()
	handler.ServeHTTP(disallowedRec, disallowedReq)
	if disallowedRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed OPTIONS origin, got %d", disallowedRec.Code)
	}
	if disallowedRec.Header().Get("Vary") != "Origin" {
		t.Fatalf("expected Vary: Origin even on non-matching origin, got %q", disallowedRec.Header().Get("Vary"))
	}
	if disallowedRec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("disallowed origin must not receive ACAO header")
	}

	// 2. CORS preflight with allowed origin.
	optReq := httptest.NewRequest(http.MethodOptions, "/mcp", nil)
	optReq.RemoteAddr = "198.51.100.21:1234"
	optReq.Header.Set("Origin", "https://app.example.mx")
	optRec := httptest.NewRecorder()
	handler.ServeHTTP(optRec, optReq)
	if optRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for OPTIONS preflight, got %d", optRec.Code)
	}
	if got := optRec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.mx" {
		t.Fatalf("unexpected CORS header: %q", got)
	}
	if got := optRec.Header().Get("Access-Control-Expose-Headers"); !strings.Contains(got, "MCP-Protocol-Version") {
		t.Fatalf("expected Access-Control-Expose-Headers with MCP-Protocol-Version, got %q", got)
	}

	// 2b. POST with disallowed Origin returns 403 Forbidden.
	evilPost := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	evilPost.RemoteAddr = "198.51.100.22:1234"
	evilPost.Header.Set("Origin", "https://evil.example")
	evilPost.Header.Set("Content-Type", "application/json")
	evilPostRec := httptest.NewRecorder()
	handler.ServeHTTP(evilPostRec, evilPost)
	if evilPostRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed POST origin, got %d", evilPostRec.Code)
	}

	// 3. Body > 64 bytes yields 413 and logs a warning.
	bigBody := strings.Repeat("x", 200)
	bigReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(bigBody))
	bigReq.RemoteAddr = "198.51.100.10:1234"
	bigReq.Header.Set("Content-Type", "application/json")
	bigReq.Header.Set("Accept", "application/json, text/event-stream")
	bigRec := httptest.NewRecorder()
	handler.ServeHTTP(bigRec, bigReq)
	if bigRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized body, got %d", bigRec.Code)
	}
	if !strings.Contains(logBuf.String(), "request body too large") {
		t.Fatalf("expected 413 warning log, got: %s", logBuf.String())
	}

	// 4. Rate limit (burst=1 with rate=0.5): second immediate call from same IP gets 429.
	rlReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	rlReq.RemoteAddr = "198.51.100.10:1234"
	rlReq.Header.Set("Content-Type", "application/json")
	rlReq.Header.Set("Accept", "application/json, text/event-stream")
	rlRec := httptest.NewRecorder()
	handler.ServeHTTP(rlRec, rlReq)
	if rlRec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on rate limit, got %d", rlRec.Code)
	}
}

func TestRateLimiterIPv6Slash64AndLRUEviction(t *testing.T) {
	rl := newIPRateLimiter(0.5) // burst = 1

	// Two addresses in the same IPv6 /64 share one bucket.
	if !rl.allow("2001:db8:abcd:0001::1") {
		t.Fatal("first IPv6 request should be allowed")
	}
	if rl.allow("2001:db8:abcd:0001::9999") {
		t.Fatal("second request in same IPv6 /64 should be rate-limited")
	}

	// Filling beyond rateLimiterMaxBuckets must evict LRU instead of locking out new IPs.
	for i := range rateLimiterMaxBuckets + 10 {
		ip := fmt.Sprintf("203.0.%d.%d", (i/250)%250, i%250)
		_ = rl.allow(ip)
	}
	if !rl.allow("198.51.100.77") {
		t.Fatal("expected new legitimate IP to succeed via LRU eviction (no global lockout)")
	}
}

func TestIPExtractorTrustedProxies(t *testing.T) {
	untrusted := ipExtractor{}
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.RemoteAddr = "203.0.113.5:5555"
	req.Header.Set("X-Forwarded-For", "1.1.1.1")
	if got := untrusted.clientIP(req); got != "203.0.113.5" {
		t.Fatalf("expected spoofed XFF ignored without trusted proxies, got %q", got)
	}

	trusted := ipExtractor{
		trustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
	}
	req2 := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req2.RemoteAddr = "10.0.0.5:5555"
	req2.Header.Set("X-Forwarded-For", "9.9.9.9, 1.1.1.1, 10.0.0.2")
	if got := trusted.clientIP(req2); got != "1.1.1.1" {
		t.Fatalf("expected rightmost untrusted IP 1.1.1.1, got %q", got)
	}
}

func TestConcurrencyLimitAndPanicRecovery(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})

	slow := concurrencyLimitMiddleware(1, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
	}))

	done := make(chan struct{})
	go func() {
		defer close(done)
		slow.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/mcp", nil))
	}()
	<-started

	rec := httptest.NewRecorder()
	slow.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", nil))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("expected 503 with Retry-After: 1, got code=%d header=%q", rec.Code, rec.Header().Get("Retry-After"))
	}
	close(release)
	<-done

	// Panic recovery returns 500 JSON cleanly.
	srv := newTestServer(t, "http://127.0.0.1:0")
	panicker := srv.panicRecoveryMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	}))
	pRec := httptest.NewRecorder()
	panicker.ServeHTTP(pRec, httptest.NewRequest(http.MethodGet, "/test", nil))
	if pRec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 after panic recovery, got %d", pRec.Code)
	}
}

func TestRunHTTPAndGracefulShutdown(t *testing.T) {
	srv := newTestServer(t, "http://127.0.0.1:0")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.RunHTTP(ctx, addr)
	}()

	var resp *http.Response
	probeClient := &http.Client{Timeout: 2 * time.Second}
	for range 20 {
		resp, err = probeClient.Get("http://" + addr + "/healthz")
		if err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		cancel()
		t.Fatalf("server did not start listening on %s: %v", addr, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("expected 200 OK from RunHTTP /healthz, got %d", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("RunHTTP graceful shutdown returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RunHTTP did not shut down cleanly within timeout")
	}
}

func TestOriginProtectionDefaultEmptyAllowlistAndReadinessChecks(t *testing.T) {
	srv, err := New(Config{
		Name:    "mcp-mexico",
		Version: "test",
		ReadinessChecks: map[string]func(context.Context) error{
			"datamx": func(context.Context) error { return nil },
			"inegi":  func(context.Context) error { return fmt.Errorf("down") },
		},
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	handler := srv.HTTPHandler()

	// Cross-origin POST with empty CORS allowlist must be rejected with 403.
	evilReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	evilReq.Host = "127.0.0.1:8080"
	evilReq.Header.Set("Origin", "https://evil.example")
	evilReq.Header.Set("Content-Type", "application/json")
	evilRec := httptest.NewRecorder()
	handler.ServeHTTP(evilRec, evilReq)
	if evilRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin POST with empty allowlist, got %d", evilRec.Code)
	}

	// Sec-Fetch-Site: cross-site without Origin must also be rejected with 403.
	fetchReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	fetchReq.Host = "127.0.0.1:8080"
	fetchReq.Header.Set("Sec-Fetch-Site", "cross-site")
	fetchReq.Header.Set("Content-Type", "application/json")
	fetchRec := httptest.NewRecorder()
	handler.ServeHTTP(fetchRec, fetchReq)
	if fetchRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for Sec-Fetch-Site: cross-site, got %d", fetchRec.Code)
	}

	// Same-origin POST is allowed past origin middleware (reaches MCP handler).
	sameReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{}`))
	sameReq.Host = "127.0.0.1:8080"
	sameReq.Header.Set("Origin", "http://127.0.0.1:8080")
	sameReq.Header.Set("Content-Type", "application/json")
	sameRec := httptest.NewRecorder()
	handler.ServeHTTP(sameRec, sameReq)
	if sameRec.Code == http.StatusForbidden {
		t.Fatalf("same-origin POST must not be rejected as 403, got body=%s", sameRec.Body.String())
	}

	// Multi-source ReadinessChecks fails when any source fails.
	readyRec := httptest.NewRecorder()
	handler.ServeHTTP(readyRec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if readyRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when one ReadinessChecks entry fails, got %d", readyRec.Code)
	}
}

type mockSentryTransport struct {
	mu     sync.Mutex
	events []*sentry.Event
}

func (m *mockSentryTransport) Configure(sentry.ClientOptions) {}
func (m *mockSentryTransport) SendEvent(ev *sentry.Event) {
	m.mu.Lock()
	m.events = append(m.events, ev)
	m.mu.Unlock()
}
func (m *mockSentryTransport) Flush(time.Duration) bool              { return true }
func (m *mockSentryTransport) FlushWithContext(context.Context) bool { return true }
func (m *mockSentryTransport) Close()                                {}
func (m *mockSentryTransport) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.events)
}

func initTestSentry(t *testing.T) *mockSentryTransport {
	t.Helper()
	tr := &mockSentryTransport{}
	if err := sentry.Init(sentry.ClientOptions{
		Dsn:       "http://public@example.com/1",
		Transport: tr,
	}); err != nil {
		t.Fatalf("sentry.Init failed: %v", err)
	}
	t.Cleanup(func() {
		_ = sentry.Init(sentry.ClientOptions{})
	})
	return tr
}

func parseMCPResponseBody(t *testing.T, raw, contentType string) map[string]any {
	t.Helper()
	payload := raw
	if strings.Contains(contentType, "text/event-stream") {
		found := false
		for _, line := range strings.Split(raw, "\n") {
			if strings.HasPrefix(line, "data:") {
				payload = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("no SSE data line found in body: %q", raw)
		}
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(payload), &decoded); err != nil {
		t.Fatalf("invalid JSON-RPC response %q: %v", payload, err)
	}
	return decoded
}

func TestMCP20260728SessionlessDiscoverAndCacheable(t *testing.T) {
	ckan := newMockCKANServer(t)
	srv := newTestServer(t, ckan.URL)
	handler := srv.HTTPHandler()

	postMCP := func(body string, extraHeaders map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Host = "127.0.0.1:8080"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2026-07-28")
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. server/discover returns supportedVersions, Cacheable metadata, and no logging capability.
	discRec := postMCP(
		`{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`,
		map[string]string{"Mcp-Method": "server/discover"},
	)
	if discRec.Code != http.StatusOK {
		t.Fatalf("server/discover expected 200, got %d: %s", discRec.Code, discRec.Body.String())
	}
	discFrame := parseMCPResponseBody(t, discRec.Body.String(), discRec.Header().Get("Content-Type"))
	discResult, ok := discFrame["result"].(map[string]any)
	if !ok {
		t.Fatalf("missing result in server/discover response: %+v", discFrame)
	}
	if ttl, ok := discResult["ttlMs"].(float64); !ok || int(ttl) != defaultDiscoveryCacheTTLMs {
		t.Fatalf("expected ttlMs=%d, got %#v", defaultDiscoveryCacheTTLMs, discResult["ttlMs"])
	}
	if scope, ok := discResult["cacheScope"].(string); !ok || scope != "public" {
		t.Fatalf("expected cacheScope=public, got %#v", discResult["cacheScope"])
	}
	versions, _ := discResult["supportedVersions"].([]any)
	found2026 := false
	for _, v := range versions {
		if s, ok := v.(string); ok && s == "2026-07-28" {
			found2026 = true
		}
	}
	if !found2026 {
		t.Fatalf("expected 2026-07-28 in supportedVersions, got %#v", versions)
	}
	caps, _ := discResult["capabilities"].(map[string]any)
	if _, hasLogging := caps["logging"]; hasLogging {
		t.Fatalf("expected deprecated logging omitted in server/discover, got %#v", caps)
	}

	// 2. Sessionless tools/call directly under 2026-07-28 (no prior initialize).
	callRec := postMCP(
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}},"name":"buscar_conjuntos_datos","arguments":{"consulta":"aire"}}}`,
		map[string]string{"Mcp-Method": "tools/call", "Mcp-Name": "buscar_conjuntos_datos"},
	)
	if callRec.Code != http.StatusOK {
		t.Fatalf("sessionless tools/call expected 200, got %d: %s", callRec.Code, callRec.Body.String())
	}
	if !strings.Contains(callRec.Body.String(), "calidad-aire") {
		t.Fatalf("expected calidad-aire in sessionless tools/call response, got %s", callRec.Body.String())
	}

	// 3. Non-CORS OPTIONS without Origin falls through cleanly (not fake 204).
	optSrv, err := New(Config{Name: "mcp-mexico", Version: "test", CORSAllowedOrigins: []string{"https://app.example.mx"}})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	rawOpt := httptest.NewRequest(http.MethodOptions, "/mcp", nil)
	rawOpt.Host = "127.0.0.1:8080"
	rawOptRec := httptest.NewRecorder()
	optSrv.HTTPHandler().ServeHTTP(rawOptRec, rawOpt)
	if rawOptRec.Code == http.StatusNoContent {
		t.Fatalf("expected non-CORS OPTIONS without Origin to fall through (not 204), got %d", rawOptRec.Code)
	}
}

func TestToolHandlerPanicRecoveryAndUnknownToolCardinality(t *testing.T) {
	tr := initTestSentry(t)
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	srv, err := New(Config{
		Name:    "mcp-mexico",
		Version: "test",
		Logger:  logger,
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	srv.MCPServer().AddTool(&mcp.Tool{
		Name:        "herramienta_panico",
		InputSchema: map[string]any{"type": "object"},
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		panic("boom tool panic")
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	st, ct := mcp.NewInMemoryTransports()
	go func() { _ = srv.MCPServer().Run(ctx, st) }()

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1.0.0"}, nil)
	session, err := mcpClient.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer func() { _ = session.Close() }()

	// 1. Panicking tool returns localized IsError: true and captures fatal panic in Sentry.
	panicRes, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "herramienta_panico"})
	if err != nil {
		t.Fatalf("expected nil protocol error when tool panic is recovered, got %v", err)
	}
	if !panicRes.IsError || !strings.Contains(panicRes.Content[0].(*mcp.TextContent).Text, "error interno del servidor") {
		t.Fatalf("expected Spanish IsError after tool panic, got %+v", panicRes)
	}
	if tr.count() != 1 {
		t.Fatalf("expected 1 Sentry event for tool panic, got %d", tr.count())
	}

	// 2. Unknown tool collapses to _unknown in logs and does NOT consume Sentry quota.
	_, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "herramienta_inventada_12345"})
	if err == nil {
		t.Fatal("expected protocol error for unknown tool")
	}
	if tr.count() != 1 {
		t.Fatalf("expected unknown tool NOT to emit Sentry event, got %d total events", tr.count())
	}
	logs := logBuf.String()
	if !strings.Contains(logs, "tool=_unknown") || strings.Contains(logs, "herramienta_inventada_12345") {
		t.Fatalf("expected unknown tool collapsed to _unknown in logs, got:\n%s", logs)
	}
}

func TestPanicAfterResponseCommitted(t *testing.T) {
	tr := initTestSentry(t)
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	srv, err := New(Config{
		Name:    "mcp-mexico",
		Version: "test",
		Logger:  logger,
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	handler := srv.panicRecoveryMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("partial-sse-chunk"))
		panic("late stream panic")
	}))

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/stream", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status to remain 200 after committed write, got %d", rec.Code)
	}
	if rec.Body.String() != "partial-sse-chunk" {
		t.Fatalf("expected no JSON error appended after committed write, got %q", rec.Body.String())
	}
	if tr.count() != 1 {
		t.Fatalf("expected 1 Sentry event for late panic, got %d", tr.count())
	}
	if !strings.Contains(logBuf.String(), "headers_sent=true") {
		t.Fatalf("expected headers_sent=true in panic log, got %s", logBuf.String())
	}
}

func TestQueryLogHookAndUpstreamCorrelation(t *testing.T) {
	ckan := newMockCKANServer(t)
	defer ckan.Close()

	var (
		mu             sync.Mutex
		queryEvents    []QueryLogEvent
		upstreamEvents []client.UpstreamLogEvent
	)

	hc := client.New(client.Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		CacheTTL:                 time.Minute,
		AllowPrivatePreviewHosts: true,
		UpstreamLogHook: func(ev client.UpstreamLogEvent) {
			mu.Lock()
			upstreamEvents = append(upstreamEvents, ev)
			mu.Unlock()
		},
	})
	provider := tools.NewDataMXProvider(hc, ckan.URL, format.FormatJSON, nil)

	srv, err := New(Config{
		Name:      "mcp-mexico",
		Version:   "test",
		Providers: []ToolProvider{provider},
		QueryLogHook: func(ev QueryLogEvent) {
			mu.Lock()
			queryEvents = append(queryEvents, ev)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := srv.MCPServer().Connect(ctx, st, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	cli := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0"}, nil)
	session, err := cli.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	defer func() { _ = session.Close() }()

	if _, err := session.ListTools(ctx, &mcp.ListToolsParams{}); err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if _, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "buscar_conjuntos_datos",
		Arguments: map[string]any{"consulta": "educacion", "limite": 2},
	}); err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()

	var sawListTools bool
	var toolEvent *QueryLogEvent
	for i := range queryEvents {
		ev := &queryEvents[i]
		if ev.RequestID == "" {
			t.Fatalf("expected non-empty request_id on query event: %+v", ev)
		}
		if ev.Method == "tools/list" {
			sawListTools = true
		}
		if ev.Method == "tools/call" && ev.Tool == "buscar_conjuntos_datos" {
			toolEvent = ev
		}
	}
	if !sawListTools {
		t.Fatalf("expected tools/list to be captured in queryEvents, got %+v", queryEvents)
	}
	if toolEvent == nil {
		t.Fatalf("expected buscar_conjuntos_datos tools/call event, got %+v", queryEvents)
	}
	if toolEvent.IsError || toolEvent.Output == nil || toolEvent.Input == nil {
		t.Fatalf("expected non-error toolEvent with input and output, got %+v", toolEvent)
	}
	if len(upstreamEvents) == 0 {
		t.Fatalf("expected at least one upstream event from buscar_conjuntos_datos")
	}
	if upstreamEvents[0].RequestID != toolEvent.RequestID {
		t.Fatalf("expected upstream request_id %q to match MCP query request_id %q", upstreamEvents[0].RequestID, toolEvent.RequestID)
	}
	if !strings.Contains(upstreamEvents[0].URL, "package_search") {
		t.Fatalf("expected package_search URL in upstream event, got %q", upstreamEvents[0].URL)
	}
}

func TestCapabilitiesAndSecondaryMethodPanicRecovery(t *testing.T) {
	tr := initTestSentry(t)
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	ckan := newMockCKANServer(t)
	hc := client.New(client.Options{Timeout: 2 * time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	provider := tools.NewDataMXProvider(hc, ckan.URL, format.FormatTOON, logger)

	srv, err := New(Config{
		Name:      "mcp-mexico",
		Version:   "test",
		Logger:    logger,
		Providers: []ToolProvider{provider},
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	srv.MCPServer().AddResource(&mcp.Resource{
		URI:      "mexico://panico",
		Name:     "panico",
		MIMEType: "text/plain",
	}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		panic("boom resource panic")
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	st, ct := mcp.NewInMemoryTransports()
	go func() { _ = srv.MCPServer().Run(ctx, st) }()

	cli := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	sess, err := cli.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer func() { _ = sess.Close() }()

	// Assert advertised capabilities via JSON (avoid deprecated SEP-2577 Go fields).
	rawCaps, err := json.Marshal(sess.InitializeResult().Capabilities)
	if err != nil {
		t.Fatalf("marshal capabilities: %v", err)
	}
	var caps map[string]any
	if err := json.Unmarshal(rawCaps, &caps); err != nil {
		t.Fatalf("unmarshal capabilities: %v", err)
	}
	if _, hasLogging := caps["logging"]; hasLogging {
		t.Fatalf("unexpected deprecated logging capability: %s", rawCaps)
	}
	for _, want := range []string{"tools", "resources", "prompts", "completions"} {
		if _, ok := caps[want]; !ok {
			t.Errorf("expected capability %q in %s", want, rawCaps)
		}
	}

	// Valid resource read + prompt get + completion succeed and emit structured logs.
	if _, err := sess.ReadResource(ctx, &mcp.ReadResourceParams{URI: tools.PortalsCatalogResourceURI}); err != nil {
		t.Fatalf("ReadResource portales failed: %v", err)
	}
	if _, err := sess.GetPrompt(ctx, &mcp.GetPromptParams{Name: "explorar_tema_datos_abiertos", Arguments: map[string]string{"tema": "salud"}}); err != nil {
		t.Fatalf("GetPrompt failed: %v", err)
	}
	comp, err := sess.Complete(ctx, &mcp.CompleteParams{
		Ref:      &mcp.CompleteReference{Type: "ref/prompt", Name: "explorar_tema_datos_abiertos"},
		Argument: mcp.CompleteParamsArgument{Name: "formato", Value: "to"},
	})
	if err != nil || len(comp.Completion.Values) != 1 || comp.Completion.Values[0] != "toon" {
		t.Fatalf("Complete failed: err=%v comp=%+v", err, comp)
	}

	// Panicking resource handler is recovered safely and reported to Sentry.
	if _, err := sess.ReadResource(ctx, &mcp.ReadResourceParams{URI: "mexico://panico"}); err == nil {
		t.Fatal("expected error from panicking resource handler")
	}
	if tr.count() != 1 {
		t.Fatalf("expected 1 Sentry panic event for resource panic, got %d", tr.count())
	}
	if !strings.Contains(logBuf.String(), "method=resources/read") || !strings.Contains(logBuf.String(), "method=prompts/get") {
		t.Fatalf("expected structured logs for secondary MCP methods, got:\n%s", logBuf.String())
	}
}

type stubMultiProvider struct {
	values      []string
	cachePrefix string
	cacheTTLMs  int
}

func (p stubMultiProvider) Register(*mcp.Server) error { return nil }

func (p stubMultiProvider) Complete(_ context.Context, _ *mcp.CompleteRequest) (*mcp.CompleteResult, error) {
	return &mcp.CompleteResult{
		Completion: mcp.CompletionResultDetails{
			Values: p.values,
			Total:  len(p.values),
		},
	}, nil
}

func (p stubMultiProvider) ResourceCacheTTLMs(uri string) (int, bool) {
	if p.cachePrefix != "" && strings.HasPrefix(uri, p.cachePrefix) {
		return p.cacheTTLMs, true
	}
	return 0, false
}

func TestMultiProviderCachePolicyAndCompletionMerging(t *testing.T) {
	p1 := stubMultiProvider{values: []string{"cdmx", "jalisco"}, cachePrefix: "mexico://conjunto/", cacheTTLMs: 60_000}
	p2 := stubMultiProvider{values: []string{"jalisco", "inegi"}, cachePrefix: "mexico://inegi/", cacheTTLMs: 120_000}

	srv, err := New(Config{
		Name:      "mcp-mexico",
		Version:   "test",
		Providers: []ToolProvider{p1, p2},
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	// Verify ResourceCachePolicyProvider delegation.
	if ttl, ok := srv.cachePolicyProviders[0].ResourceCacheTTLMs("mexico://conjunto/cdmx/1"); !ok || ttl != 60_000 {
		t.Fatalf("expected p1 TTL 60000, got (%d, %v)", ttl, ok)
	}
	if ttl, ok := srv.cachePolicyProviders[1].ResourceCacheTTLMs("mexico://inegi/indicador"); !ok || ttl != 120_000 {
		t.Fatalf("expected p2 TTL 120000, got (%d, %v)", ttl, ok)
	}

	// Verify handleCompletion merges and deduplicates across providers.
	merged, err := srv.handleCompletion(context.Background(), &mcp.CompleteRequest{
		Params: &mcp.CompleteParams{Argument: mcp.CompleteParamsArgument{Name: "portal", Value: ""}},
	})
	if err != nil {
		t.Fatalf("handleCompletion failed: %v", err)
	}
	want := []string{"cdmx", "jalisco", "inegi"}
	if len(merged.Completion.Values) != len(want) || merged.Completion.Total != len(want) || merged.Completion.HasMore {
		t.Fatalf("unexpected merged completion: %+v", merged.Completion)
	}
	for i, w := range want {
		if merged.Completion.Values[i] != w {
			t.Fatalf("merged[%d] = %q, want %q", i, merged.Completion.Values[i], w)
		}
	}

	// Verify SetCacheable applies custom policy TTL via HTTP 2026-07-28 resources/read.
	srv.MCPServer().AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: "mexico://inegi/{id}",
		Name:        "inegi_item",
		MIMEType:    "application/json",
	}, func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return &mcp.ReadResourceResult{
			Contents: []*mcp.ResourceContents{{URI: req.Params.URI, MIMEType: "application/json", Text: "{}"}},
		}, nil
	})
	handler := srv.HTTPHandler()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"resources/read","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}},"uri":"mexico://inegi/123"}}`,
	))
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "resources/read")
	req.Header.Set("Mcp-Name", "mexico://inegi/123")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for resources/read, got %d: %s", rec.Code, rec.Body.String())
	}
	frame := parseMCPResponseBody(t, rec.Body.String(), rec.Header().Get("Content-Type"))
	result, _ := frame["result"].(map[string]any)
	if ttl, ok := result["ttlMs"].(float64); !ok || int(ttl) != 120_000 {
		t.Fatalf("expected custom ttlMs=120000 from ResourceCachePolicyProvider, got %#v", result)
	}
}

func TestHTTPBodyDeadlineGracefulShutdownAndReadinessHardening(t *testing.T) {
	tr := initTestSentry(t)

	// 1. Readiness: canceled caller must NOT poison cache; Sentry fires only on healthy->unhealthy transition.
	var probeHealthy atomic.Bool
	probeHealthy.Store(true)
	var probeCalls atomic.Int32

	srv, err := New(Config{
		Name:              "mcp-mexico",
		Version:           "test",
		HTTPReadTimeout:   80 * time.Millisecond,
		HTTPWriteTimeout:  2 * time.Second,
		PublicURL:         "https://mcp.open-mexico.com",
		TrustedProxies:    []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
		ReadinessCacheTTL: time.Second,
		ReadinessCheck: func(ctx context.Context) error {
			probeCalls.Add(1)
			if err := ctx.Err(); err != nil {
				return err
			}
			if !probeHealthy.Load() {
				return errors.New("upstream database 503")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	// Register a slow tool (180ms > HTTPReadTimeout 80ms) to verify body deadline does NOT kill slow tool handlers.
	startedTool := make(chan struct{}, 1)
	srv.MCPServer().AddTool(&mcp.Tool{
		Name:        "herramienta_lenta",
		InputSchema: map[string]any{"type": "object"},
	}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		select {
		case startedTool <- struct{}{}:
		default:
		}
		select {
		case <-time.After(180 * time.Millisecond):
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: "completado_sin_corte"}},
			}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})

	// Canceled /readyz HTTP caller should not poison cache because probe uses detached timeout context.
	cancelCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	canceledReq := httptest.NewRequest(http.MethodGet, "/readyz", nil).WithContext(cancelCtx)
	rec1 := httptest.NewRecorder()
	srv.HTTPHandler().ServeHTTP(rec1, canceledReq)
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected detached /readyz probe to succeed despite canceled caller, got %d: %s", rec1.Code, rec1.Body.String())
	}

	// Expire cache and transition healthy -> unhealthy twice: only 1 Sentry event must fire.
	srv.readyMu.Lock()
	srv.readyUntil = time.Time{}
	srv.readyMu.Unlock()
	probeHealthy.Store(false)

	recFail1 := httptest.NewRecorder()
	srv.HTTPHandler().ServeHTTP(recFail1, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if recFail1.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when unhealthy, got %d", recFail1.Code)
	}
	if tr.count() != 1 {
		t.Fatalf("expected 1 Sentry event on healthy->unhealthy transition, got %d", tr.count())
	}

	srv.readyMu.Lock()
	srv.readyUntil = time.Time{}
	srv.readyMu.Unlock()
	recFail2 := httptest.NewRecorder()
	srv.HTTPHandler().ServeHTTP(recFail2, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if tr.count() != 1 {
		t.Fatalf("expected repeated unhealthy probe deduplicated in Sentry, got %d", tr.count())
	}

	// 2. RunHTTP live socket test:
	// - slow tool (> HTTPReadTimeout) succeeds when body arrives fast;
	// - same-origin POST from PublicURL succeeds even when proxy rewrites Host;
	// - graceful shutdown drains an in-flight request without canceling BaseContext.
	runCtx, stopServer := context.WithCancel(context.Background())
	defer stopServer()

	// Pick an ephemeral loopback port.
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	runDone := make(chan error, 1)
	go func() {
		runDone <- srv.RunHTTP(runCtx, addr)
	}()

	hc := &http.Client{Timeout: 3 * time.Second}
	baseURL := "http://" + addr
	for range 40 {
		hReq, _ := http.NewRequest(http.MethodGet, baseURL+"/healthz", nil)
		resp, err := hc.Do(hReq)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}

	callSlowTool := func() (int, string, error) {
		body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}},"name":"herramienta_lenta","arguments":{}}}`
		req, err := http.NewRequest(http.MethodPost, baseURL+"/mcp", strings.NewReader(body))
		if err != nil {
			return 0, "", err
		}
		// Simulate reverse proxy rewriting Host while browser sends Origin matching PublicURL.
		req.Host = "internal-upstream:8080"
		req.Header.Set("Origin", "https://mcp.open-mexico.com")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2026-07-28")
		req.Header.Set("Mcp-Method", "tools/call")
		req.Header.Set("Mcp-Name", "herramienta_lenta")
		resp, err := hc.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer func() { _ = resp.Body.Close() }()
		raw, err := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw), err
	}

	// Start in-flight slow tool (>80ms HTTPReadTimeout) and trigger graceful shutdown mid-flight!
	type callOutcome struct {
		status int
		body   string
		err    error
	}
	outcomeCh := make(chan callOutcome, 1)
	go func() {
		code, raw, err := callSlowTool()
		outcomeCh <- callOutcome{status: code, body: raw, err: err}
	}()

	select {
	case <-startedTool:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for herramienta_lenta to start")
	}
	// Cancel server lifecycle while tool is mid-flight; BaseContext must NOT cancel it.
	stopServer()

	out := <-outcomeCh
	if out.err != nil || out.status != http.StatusOK || !strings.Contains(out.body, "completado_sin_corte") {
		t.Fatalf("expected in-flight slow tool to drain cleanly during shutdown (and pass PublicURL Origin check), got status=%d err=%v body=%s", out.status, out.err, out.body)
	}
	if err := <-runDone; err != nil {
		t.Fatalf("expected RunHTTP clean exit, got %v", err)
	}
}

func TestMultiHeaderXFFFlushPanicErrAbortAndDynamicVary(t *testing.T) {
	tr := initTestSentry(t)

	// 1. Multi-header X-Forwarded-For spoofing defense:
	// Client injects "X-Forwarded-For: 198.51.100.99" before proxy appends "X-Forwarded-For: 203.0.113.7".
	extractor := ipExtractor{trustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}}
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.RemoteAddr = "127.0.0.1:43210"
	req.Header.Add("X-Forwarded-For", "198.51.100.99")
	req.Header.Add("X-Forwarded-For", "203.0.113.7")
	if got := extractor.clientIP(req); got != "203.0.113.7" {
		t.Fatalf("expected rightmost untrusted IP 203.0.113.7 across multiple XFF headers, got %q", got)
	}

	// 2. Flush() marks wroteHeader=true so panicRecovery does not append corrupt 500 JSON;
	// http.ErrAbortHandler re-panics without consuming Sentry quota.
	srv, err := New(Config{Name: "mcp-mexico", Version: "test"})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	flushedHandler := srv.panicRecoveryMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		panic("panic after flush")
	}))
	recFlush := httptest.NewRecorder()
	flushedHandler.ServeHTTP(recFlush, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if recFlush.Body.Len() != 0 {
		t.Fatalf("expected empty body when panic happens after Flush(), got %q", recFlush.Body.String())
	}
	if tr.count() != 1 {
		t.Fatalf("expected 1 Sentry event for flush panic, got %d", tr.count())
	}

	abortHandler := srv.panicRecoveryMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	var sawAbort bool
	func() {
		defer func() {
			if r := recover(); r == http.ErrAbortHandler {
				sawAbort = true
			}
		}()
		abortHandler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/mcp", nil))
	}()
	if !sawAbort {
		t.Fatal("expected http.ErrAbortHandler to re-panic cleanly")
	}
	if tr.count() != 1 {
		t.Fatalf("expected http.ErrAbortHandler NOT to emit a Sentry panic event, got %d", tr.count())
	}

	// 3. Dynamic landing page without PublicURL sets Vary: Host.
	recLanding := httptest.NewRecorder()
	reqLanding := httptest.NewRequest(http.MethodGet, "/", nil)
	reqLanding.Host = "datos.ejemplo.mx"
	srv.HTTPHandler().ServeHTTP(recLanding, reqLanding)
	if !strings.Contains(recLanding.Header().Get("Vary"), "Host") {
		t.Fatalf("expected Vary: Host when PublicURL is unset, got %q", recLanding.Header().Get("Vary"))
	}

	// 4. DNS rebinding protection on loopback listener rejects untrusted Host with 403 Forbidden.
	loopbackLocalAddr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 8080}
	rebindCtx := context.WithValue(context.Background(), http.LocalAddrContextKey, loopbackLocalAddr)
	rebindReq := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)).WithContext(rebindCtx)
	rebindReq.RemoteAddr = "127.0.0.1:54321"
	rebindReq.Host = "rebind.evil.example"
	rebindRec := httptest.NewRecorder()
	srv.HTTPHandler().ServeHTTP(rebindRec, rebindReq)
	if rebindRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for DNS rebinding Host on loopback listener, got %d: %s", rebindRec.Code, rebindRec.Body.String())
	}
}

func TestServerWithINEGIDENUEProviderIntegration(t *testing.T) {
	ckan := newMockCKANServer(t)
	denueMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/app/api/denue/v1/consulta/Cuantificar/") {
			_, _ = w.Write([]byte(`[{"AE":"722511","AG":"09","Total":"1234"}]`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer denueMock.Close()

	hc := client.New(client.Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		CacheDisabled:            true,
		AllowPrivatePreviewHosts: true,
	})
	ckanProv := tools.NewDataMXProvider(hc, ckan.URL, format.FormatTOON, nil)
	denueProv := tools.NewINEGIDENUEProvider(hc, tools.INEGIDENUEOptions{
		BaseURL:       denueMock.URL,
		Token:         "11111111-2222-3333-4444-555555555555",
		DefaultFormat: format.FormatTOON,
	})

	srv, err := New(Config{
		Name:              "mcp-mexico",
		Version:           "test",
		INEGIDENUEEnabled: true,
		Providers:         []ToolProvider{ckanProv, denueProv},
	})
	if err != nil {
		t.Fatalf("server.New with DENUE failed: %v", err)
	}
	handler := srv.HTTPHandler()

	// 1. /llms.txt documents DENUE tools when enabled.
	recLLMs := httptest.NewRecorder()
	handler.ServeHTTP(recLLMs, httptest.NewRequest(http.MethodGet, "/llms.txt", nil))
	if recLLMs.Code != http.StatusOK || !strings.Contains(recLLMs.Body.String(), "denue_buscar_cerca") {
		t.Fatalf("expected /llms.txt to document DENUE tools, got %d:\n%s", recLLMs.Code, recLLMs.Body.String())
	}

	postMCP := func(method, name, body string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2026-07-28")
		req.Header.Set("Mcp-Method", method)
		if name != "" {
			req.Header.Set("Mcp-Name", name)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("MCP HTTP %d: %s", rec.Code, rec.Body.String())
		}
		var parsed map[string]any
		raw := strings.TrimSpace(rec.Body.String())
		// Handle optional SSE framing.
		if strings.HasPrefix(raw, "event:") || strings.HasPrefix(raw, "data:") {
			for _, line := range strings.Split(raw, "\n") {
				if strings.HasPrefix(line, "data:") {
					raw = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
					break
				}
			}
		}
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			t.Fatalf("unmarshal MCP response %q: %v", raw, err)
		}
		return parsed
	}

	// 2. tools/list advertises 11 tools (7 CKAN + 4 DENUE).
	listResp := postMCP("tools/list", "", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`)
	listResult := listResp["result"].(map[string]any)
	toolsArr := listResult["tools"].([]any)
	if len(toolsArr) != 11 {
		t.Fatalf("expected 11 tools with DENUE enabled, got %d", len(toolsArr))
	}

	// 3. tools/call invokes denue_cuantificar end-to-end.
	callResp := postMCP("tools/call", "denue_cuantificar", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}},"name":"denue_cuantificar","arguments":{"actividad":"722511","area_geografica":"09","formato":"json"}}}`)
	callResult := callResp["result"].(map[string]any)
	if isErr, _ := callResult["isError"].(bool); isErr {
		t.Fatalf("denue_cuantificar returned error: %+v", callResult)
	}
	structured := callResult["structuredContent"].(map[string]any)
	if int(structured["total"].(float64)) != 1234 {
		t.Fatalf("expected total=1234, got %+v", structured)
	}

	// 4. resources/read serves mexico://inegi/denue/catalogos.
	resResp := postMCP("resources/read", "mexico://inegi/denue/catalogos", `{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}},"uri":"mexico://inegi/denue/catalogos"}}`)
	resResult := resResp["result"].(map[string]any)
	contents := resResult["contents"].([]any)
	if len(contents) != 1 || !strings.Contains(contents[0].(map[string]any)["text"].(string), "Ciudad de México") {
		t.Fatalf("unexpected DENUE catalog resource: %+v", resResult)
	}

	// 5. completion/complete routes entidad to INEGIDENUEProvider.
	compResp := postMCP("completion/complete", "", `{"jsonrpc":"2.0","id":4,"method":"completion/complete","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}},"ref":{"type":"ref/prompt","name":"explorar_unidades_economicas_denue"},"argument":{"name":"entidad","value":"jal"}}}`)
	compResult := compResp["result"].(map[string]any)
	completion := compResult["completion"].(map[string]any)
	values := completion["values"].([]any)
	if len(values) != 1 || values[0].(string) != "14" {
		t.Fatalf("expected completion [\"14\"], got %+v", completion)
	}
}

func TestServerWithAllOptionalTokenProvidersIntegration(t *testing.T) {
	ckan := newMockCKANServer(t)
	hc := client.New(client.Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		CacheDisabled:            true,
		AllowPrivatePreviewHosts: true,
	})

	ckanProv := tools.NewDataMXProvider(hc, ckan.URL, format.FormatTOON, nil)
	denueProv := tools.NewINEGIDENUEProvider(hc, tools.INEGIDENUEOptions{
		BaseURL:       ckan.URL,
		Token:         "11111111-2222-3333-4444-555555555555",
		DefaultFormat: format.FormatTOON,
	})
	indProv := tools.NewINEGIIndicadoresProvider(hc, tools.INEGIIndicadoresOptions{
		BaseURL:       ckan.URL,
		Token:         "11111111-2222-3333-4444-555555555555",
		DefaultFormat: format.FormatTOON,
	})
	bmxProv := tools.NewBanxicoSIEProvider(hc, tools.BanxicoSIEOptions{
		BaseURL:       ckan.URL,
		Token:         "dee2446e0000111122223333444455556666777788889999aaaabbbbccccbe51",
		DefaultFormat: format.FormatTOON,
	})
	sakbeProv := tools.NewINEGISakbeProvider(hc, tools.INEGISakbeOptions{
		BaseURL:       ckan.URL,
		Token:         "sakbe-key-99887766-5544-3322-1100",
		DefaultFormat: format.FormatTOON,
	})

	srv, err := New(Config{
		Name:                    "mcp-mexico",
		Version:                 "test",
		INEGIDENUEEnabled:       true,
		INEGIIndicadoresEnabled: true,
		INEGISakbeEnabled:       true,
		BanxicoSIEEnabled:       true,
		Providers:               []ToolProvider{ckanProv, denueProv, indProv, bmxProv, sakbeProv},
	})
	if err != nil {
		t.Fatalf("server.New with all providers failed: %v", err)
	}
	handler := srv.HTTPHandler()

	call := func(protoVer, method, body string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", protoVer)
		req.Header.Set("Mcp-Method", method)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s HTTP %d: %s", method, rec.Code, rec.Body.String())
		}
		return parseMCPResponseBody(t, rec.Body.String(), rec.Header().Get("Content-Type"))
	}

	// 1. 7 CKAN + 4 DENUE + 3 Indicadores + 4 Banxico + 5 Sakbé = 23 tools.
	listResp := call("2026-07-28", "tools/list", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`)
	toolsArr := listResp["result"].(map[string]any)["tools"].([]any)
	if len(toolsArr) != 23 {
		t.Fatalf("expected 23 total tools with all 4 optional providers enabled, got %d", len(toolsArr))
	}

	// 2. Initialize instructions mention all 4 optional APIs.
	initResp := call("2025-11-25", "initialize", `{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"all-test","version":"1.0"}}}`)
	instr := initResp["result"].(map[string]any)["instructions"].(string)
	for _, needle := range []string{"denue_buscar_cerca", "inegi_consultar_indicador", "banxico_datos_oportunos", "sakbe_calcular_ruta"} {
		if !strings.Contains(instr, needle) {
			t.Errorf("server instructions missing %q", needle)
		}
	}

	// 3. Resources include all static catalogs.
	resResp := call("2026-07-28", "resources/list", `{"jsonrpc":"2.0","id":3,"method":"resources/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`)
	resArr := resResp["result"].(map[string]any)["resources"].([]any)
	if len(resArr) < 5 {
		t.Fatalf("expected >=5 static resources (portales + 4 API catalogs), got %d", len(resArr))
	}
}
