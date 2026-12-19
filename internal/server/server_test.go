package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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
		Name:      "mcp-mexico",
		Version:   "test",
		Providers: []ToolProvider{provider},
	})
	if err != nil {
		t.Fatalf("failed to create server: %v", err)
	}
	return srv
}

func TestHealthzEndpoint(t *testing.T) {
	srv := newTestServer(t, "http://127.0.0.1:0")
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()

	srv.HTTPHandler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid healthz JSON: %v", err)
	}
	if body["status"] != "ok" || body["name"] != "mcp-mexico" || body["version"] != "test" {
		t.Fatalf("unexpected healthz body: %+v", body)
	}
}

func TestMCPInMemoryIntegration(t *testing.T) {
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

	// Verify tool listing and formato enum in input schema.
	listRes, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	found := make(map[string]*mcp.Tool)
	for _, tool := range listRes.Tools {
		found[tool.Name] = tool
	}
	for _, name := range []string{"buscar_conjuntos_datos", "obtener_conjunto_datos"} {
		tool, ok := found[name]
		if !ok {
			t.Fatalf("missing expected tool %q", name)
		}
		schemaBytes, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal schema for %s: %v", name, err)
		}
		if !strings.Contains(string(schemaBytes), `"enum":["toon","json","markdown"]`) {
			t.Errorf("tool %s schema missing formato enum: %s", name, string(schemaBytes))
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
}
