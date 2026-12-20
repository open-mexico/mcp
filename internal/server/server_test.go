package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
		Timeout:         2 * time.Second,
		MaxAttempts:     1,
		CacheTTL:        time.Minute,
		CacheMaxEntries: 10,
	})
	provider := tools.NewDataMXProvider(hc, ckanURL, format.FormatTOON, nil)
	srv, err := New(Config{
		Name:           "mcp-mexico",
		Version:        "test",
		ReadinessCheck: provider.CheckHealth,
		EnableMetrics:  true,
		Providers:      []ToolProvider{provider},
	})
	if err != nil {
		t.Fatalf("failed to create server: %v", err)
	}
	return srv
}

func TestHealthzAndReadyzEndpoints(t *testing.T) {
	ckan := newMockCKANServer(t)
	srv := newTestServer(t, ckan.URL)

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	srv.HTTPHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for /healthz, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid healthz JSON: %v", err)
	}
	if body["status"] != "ok" || body["name"] != "mcp-mexico" || body["version"] != "test" {
		t.Fatalf("unexpected healthz body: %+v", body)
	}

	readyReq := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	readyRec := httptest.NewRecorder()
	srv.HTTPHandler().ServeHTTP(readyRec, readyReq)
	if readyRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for /readyz, got %d: %s", readyRec.Code, readyRec.Body.String())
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
	defer session.Close()

	// Verify instructions are advertised during initialize (B3).
	if initRes := session.InitializeResult(); initRes == nil || initRes.Instructions == "" {
		t.Fatalf("expected non-empty server Instructions, got %+v", initRes)
	}

	// Verify tool listing, formato enum, and numeric constraints.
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
	<-serverErr
}

func TestMCPStreamableHTTPStatelessAndMetrics(t *testing.T) {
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
	defer session.Close()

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

	// Verify /metrics reports tool calls and cache misses.
	metricsResp, err := http.Get(httpSrv.URL + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics failed: %v", err)
	}
	defer metricsResp.Body.Close()
	raw, _ := io.ReadAll(metricsResp.Body)
	if !strings.Contains(string(raw), `mcp_tool_calls_total{tool="buscar_conjuntos_datos"} 1`) {
		t.Fatalf("unexpected metrics output:\n%s", string(raw))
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

	// Wrap output as WriteCloser.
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
		Timeout:     5 * time.Second,
		MaxAttempts: 3,
		BaseBackoff: 50 * time.Millisecond,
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

	resp, _ := http.DefaultClient.Do(req)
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

func TestHTTPHardening413CORSAndRateLimit(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))

	srv, err := New(Config{
		Name:                "mcp-mexico",
		Version:             "test",
		Logger:              logger,
		MaxRequestBodyBytes: 64,
		CORSAllowedOrigins:  []string{"https://app.example.mx"},
		RateLimitPerSec:     0.5,
		EnableMetrics:       true,
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	handler := srv.HTTPHandler()

	// 1. CORS preflight.
	optReq := httptest.NewRequest(http.MethodOptions, "/mcp", nil)
	optReq.Header.Set("Origin", "https://app.example.mx")
	optRec := httptest.NewRecorder()
	handler.ServeHTTP(optRec, optReq)
	if optRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for OPTIONS preflight, got %d", optRec.Code)
	}
	if got := optRec.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.mx" {
		t.Fatalf("unexpected CORS header: %q", got)
	}

	// 2. Body > 64 bytes yields 413 and logs a warning.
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

	// 3. Rate limit (burst=1 with rate=0.5): second immediate call from same IP gets 429.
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

func TestRunHTTPAndGracefulShutdown(t *testing.T) {
	srv := newTestServer(t, "http://127.0.0.1:0")

	// Find a free port cleanly.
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
	for range 20 {
		resp, err = http.Get("http://" + addr + "/healthz")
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
