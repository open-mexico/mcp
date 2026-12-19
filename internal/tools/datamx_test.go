package tools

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
)

func newTestProvider(t *testing.T, handler http.HandlerFunc, defaultFmt format.Format) (*DataMXProvider, *httptest.Server) {
	t.Helper()
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)

	hc := client.New(client.Options{
		Timeout:         2 * time.Second,
		MaxAttempts:     1,
		CacheTTL:        time.Minute,
		CacheMaxEntries: 20,
	})
	return NewDataMXProvider(hc, ts.URL+"/", defaultFmt, nil), ts
}

func firstText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if res == nil || len(res.Content) == 0 {
		t.Fatal("expected non-empty tool result content")
	}
	tc, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("expected *mcp.TextContent, got %T", res.Content[0])
	}
	return tc.Text
}

func TestSearchDatasetsQueryParamsAndFormats(t *testing.T) {
	var gotPath, gotQ, gotFQ, gotRows, gotStart, gotSort string

	provider, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		q := r.URL.Query()
		gotQ = q.Get("q")
		gotFQ = q.Get("fq")
		gotRows = q.Get("rows")
		gotStart = q.Get("start")
		gotSort = q.Get("sort")

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"success": true,
			"result": {
				"count": 42,
				"results": [
					{
						"id": "uuid-1",
						"name": "rutas-transporte",
						"title": "Rutas de transporte público",
						"notes": "Red oficial de transporte,\nactualizada mensualmente.",
						"metadata_modified": "2026-03-10T18:30:00.123456",
						"organization": {"name": "semovi", "title": "SEMOVI"},
						"tags": [{"name": "movilidad", "display_name": "Movilidad"}],
						"resources": [
							{"id": "r1", "format": "csv", "url": "https://datamx.io/r1.csv"},
							{"id": "r2", "format": "CSV", "url": "https://datamx.io/r2.csv"},
							{"id": "r3", "format": "geojson", "url": "https://datamx.io/r3.geojson"}
						]
					},
					{
						"id": "uuid-2",
						"name": "sin-organizacion",
						"title": "Dataset sin org",
						"notes": "",
						"metadata_modified": "2026-01-01T00:00:00",
						"organization": null,
						"tags": [],
						"resources": []
					}
				]
			}
		}`))
	}, format.FormatTOON)

	// 1. Default format (TOON) + query param verification.
	res, _, err := provider.handleSearchDatasets(context.Background(), nil, SearchDatasetsInput{
		Consulta:     "transporte",
		Organizacion: `semovi"bad`,
		Etiqueta:     "movilidad urbana",
		Limite:       10,
		Inicio:       5,
		Orden:        "metadata_modified desc",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatalf("unexpected tool error: %s", firstText(t, res))
	}
	if gotPath != "/api/3/action/package_search" {
		t.Fatalf("unexpected path: %q", gotPath)
	}
	if gotQ != "transporte" || gotRows != "10" || gotStart != "5" || gotSort != "metadata_modified desc" {
		t.Fatalf("unexpected query params: q=%q rows=%q start=%q sort=%q", gotQ, gotRows, gotStart, gotSort)
	}
	if gotFQ != "organization:semovibad tags:movilidad-urbana" {
		t.Fatalf("unexpected sanitized fq: %q", gotFQ)
	}

	toonOut := firstText(t, res)
	for _, needle := range []string{
		"total: 42",
		"mostrados: 2",
		"conjuntos[2]{id,nombre,titulo,organizacion,num_recursos,formatos,actualizado,url,descripcion}:",
		`uuid-1,rutas-transporte,Rutas de transporte público,SEMOVI,"3",CSV|GEOJSON,2026-03-10`,
		"uuid-2,sin-organizacion,Dataset sin org",
	} {
		if !strings.Contains(toonOut, needle) {
			t.Errorf("TOON output missing %q:\n%s", needle, toonOut)
		}
	}

	// 2. JSON format override.
	resJSON, _, err := provider.handleSearchDatasets(context.Background(), nil, SearchDatasetsInput{
		Consulta: "transporte",
		Formato:  "json",
	})
	if err != nil || resJSON.IsError {
		t.Fatalf("JSON search failed: err=%v res=%v", err, resJSON)
	}
	var decoded SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, resJSON)), &decoded); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, firstText(t, resJSON))
	}
	if decoded.Total != 42 || len(decoded.Conjuntos) != 2 {
		t.Fatalf("unexpected decoded JSON output: %+v", decoded)
	}
	if decoded.Conjuntos[0].NumRecursos != 3 || len(decoded.Conjuntos[0].FormatosRecursos) != 2 {
		t.Fatalf("unexpected resource summary: %+v", decoded.Conjuntos[0])
	}

	// 3. Markdown format override.
	resMD, _, err := provider.handleSearchDatasets(context.Background(), nil, SearchDatasetsInput{
		Consulta: "transporte",
		Formato:  "markdown",
	})
	if err != nil || resMD.IsError {
		t.Fatalf("Markdown search failed: err=%v res=%v", err, resMD)
	}
	mdOut := firstText(t, resMD)
	for _, needle := range []string{"## Resultados en", "| Nombre | Título |", "| rutas-transporte |"} {
		if !strings.Contains(mdOut, needle) {
			t.Errorf("Markdown output missing %q:\n%s", needle, mdOut)
		}
	}
}

func TestGetDatasetDetailAndFlexSize(t *testing.T) {
	provider, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/3/action/package_show" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.URL.Query().Get("id") != "rutas-transporte" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"success":false,"error":{"message":"Not found"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"success": true,
			"result": {
				"id": "uuid-1",
				"name": "rutas-transporte",
				"title": "Rutas de transporte",
				"notes": "Detalle completo del dataset.",
				"license_title": "CC BY 4.0",
				"metadata_created": "2024-05-01T12:00:00",
				"metadata_modified": "2026-03-10T18:30:00",
				"organization": {"name": "semovi", "title": "SEMOVI"},
				"tags": [{"name": "movilidad", "display_name": "Movilidad"}],
				"resources": [
					{"id": "r1", "name": "Rutas CSV", "format": "csv", "size": 2048, "url": "https://datamx.io/r1.csv", "last_modified": "2026-03-09T09:00:00"},
					{"id": "r2", "name": "Mapa GeoJSON", "format": "geojson", "size": "4096", "url": "https://datamx.io/r2.geojson"},
					{"id": "r3", "name": "Notas PDF", "format": "pdf", "size": null, "url": "https://datamx.io/r3.pdf"}
				]
			}
		}`))
	}, format.FormatTOON)

	// JSON output checks numeric, string, and null sizes.
	res, _, err := provider.handleGetDataset(context.Background(), nil, GetDatasetInput{
		ID:      "rutas-transporte",
		Formato: "json",
	})
	if err != nil || res.IsError {
		t.Fatalf("expected success, err=%v text=%s", err, firstText(t, res))
	}
	var detail DatasetDetailOutput
	if err := json.Unmarshal([]byte(firstText(t, res)), &detail); err != nil {
		t.Fatalf("invalid detail JSON: %v", err)
	}
	if detail.Licencia != "CC BY 4.0" || len(detail.Recursos) != 3 {
		t.Fatalf("unexpected detail: %+v", detail)
	}
	if detail.Recursos[0].Tamano != "2048" || detail.Recursos[1].Tamano != "4096" || detail.Recursos[2].Tamano != "" {
		t.Fatalf("flexSize decoding failed: %+v", detail.Recursos)
	}

	// TOON output.
	resTOON, _, _ := provider.handleGetDataset(context.Background(), nil, GetDatasetInput{ID: "rutas-transporte"})
	if text := firstText(t, resTOON); !strings.Contains(text, "recursos[3]{id,nombre,formato,tamano,actualizado,url,descripcion}:") {
		t.Fatalf("unexpected TOON detail output:\n%s", text)
	}

	// Markdown output.
	resMD, _, _ := provider.handleGetDataset(context.Background(), nil, GetDatasetInput{ID: "rutas-transporte", Formato: "markdown"})
	if text := firstText(t, resMD); !strings.Contains(text, "### Recursos") || !strings.Contains(text, "| Rutas CSV | CSV | 2048 |") {
		t.Fatalf("unexpected Markdown detail output:\n%s", text)
	}

	// 404 yields friendly IsError result.
	res404, _, err := provider.handleGetDataset(context.Background(), nil, GetDatasetInput{ID: "no-existe"})
	if err != nil {
		t.Fatalf("expected nil Go error for 404 tool result, got %v", err)
	}
	if !res404.IsError || !strings.Contains(firstText(t, res404), "no se encontró") {
		t.Fatalf("expected friendly Spanish 404 error, got: %s", firstText(t, res404))
	}
}

func TestValidationAndCKANError(t *testing.T) {
	provider, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":false,"error":{"message":"Consulta inválida"}}`))
	}, format.FormatTOON)

	cases := []struct {
		name string
		call func() *mcp.CallToolResult
		want string
	}{
		{
			name: "invalid format on search",
			call: func() *mcp.CallToolResult {
				r, _, _ := provider.handleSearchDatasets(context.Background(), nil, SearchDatasetsInput{Formato: "xml"})
				return r
			},
			want: "formato no soportado",
		},
		{
			name: "limit above max",
			call: func() *mcp.CallToolResult {
				r, _, _ := provider.handleSearchDatasets(context.Background(), nil, SearchDatasetsInput{Limite: 51})
				return r
			},
			want: "limite",
		},
		{
			name: "negative start",
			call: func() *mcp.CallToolResult {
				r, _, _ := provider.handleSearchDatasets(context.Background(), nil, SearchDatasetsInput{Inicio: -1})
				return r
			},
			want: "inicio",
		},
		{
			name: "empty id on get",
			call: func() *mcp.CallToolResult {
				r, _, _ := provider.handleGetDataset(context.Background(), nil, GetDatasetInput{ID: "   "})
				return r
			},
			want: "obligatorio",
		},
		{
			name: "ckan success false",
			call: func() *mcp.CallToolResult {
				r, _, _ := provider.handleSearchDatasets(context.Background(), nil, SearchDatasetsInput{Consulta: "agua"})
				return r
			},
			want: "Consulta inválida",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := tc.call()
			if !res.IsError {
				t.Fatalf("expected IsError=true, got false: %s", firstText(t, res))
			}
			if !strings.Contains(firstText(t, res), tc.want) {
				t.Fatalf("expected error containing %q, got %q", tc.want, firstText(t, res))
			}
		})
	}
}
