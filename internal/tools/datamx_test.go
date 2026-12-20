package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
)

func intRef(v int) *int { return &v }

func newTestProvider(t *testing.T, handler http.HandlerFunc, defaultFmt format.Format) (*DataMXProvider, *httptest.Server) {
	t.Helper()
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)

	hc := client.New(client.Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		CacheTTL:                 time.Minute,
		CacheMaxEntries:          20,
		AllowPrivatePreviewHosts: true,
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

func TestRegisterAndSchemas(t *testing.T) {
	provider, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"result":{"count":0,"results":[]}}`))
	}, format.FormatTOON)

	srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	if err := provider.Register(srv); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	st, ct := mcp.NewInMemoryTransports()
	go func() { _ = srv.Run(ctx, st) }()

	c := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil)
	sess, err := c.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer sess.Close()

	toolsRes, err := sess.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if len(toolsRes.Tools) != 3 {
		t.Fatalf("expected 3 tools, got %d", len(toolsRes.Tools))
	}

	// Verify Spanish IsError on unknown argument and wrong type.
	badArg, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "buscar_conjuntos_datos",
		Arguments: map[string]any{"campo_inexistente": 1},
	})
	if err != nil || !badArg.IsError || !strings.Contains(firstText(t, badArg), "parámetro desconocido") {
		t.Fatalf("expected Spanish unknown field error, err=%v res=%+v", err, badArg)
	}

	badType, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "buscar_conjuntos_datos",
		Arguments: map[string]any{"limite": "cinco"},
	})
	if err != nil || !badType.IsError || !strings.Contains(firstText(t, badType), "tipo inválido") {
		t.Fatalf("expected Spanish type error, err=%v res=%+v", err, badType)
	}
}

func TestSearchDatasetsQueryParamsPaginationAndParity(t *testing.T) {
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
						"tags": [{"name": "movilidad", "display_name": "Movilidad"}, {"name": "educacion", "display_name": "Educación"}],
						"resources": [
							{"id": "r1", "format": "csv\"", "url": "https://datamx.io/r1.csv"},
							{"id": "r2", "format": "CSV", "url": "https://datamx.io/r2.csv"},
							{"id": "r3", "format": "VND.MS-EXCEL", "url": "https://datamx.io/r3.xls"}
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

	// 1. Default format (TOON) + valid Unicode tag filter + pagination fields.
	res := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{
		Consulta:     "transporte",
		Organizacion: "semovi-cdmx",
		Etiqueta:     "educación",
		Limite:       intRef(10),
		Inicio:       intRef(5),
		Orden:        "metadata_modified desc, name asc",
	})
	if res.IsError {
		t.Fatalf("unexpected tool error: %s", firstText(t, res))
	}
	if gotPath != "/api/3/action/package_search" {
		t.Fatalf("unexpected path: %q", gotPath)
	}
	if gotQ != "transporte" || gotRows != "10" || gotStart != "5" || gotSort != "metadata_modified desc, name asc" {
		t.Fatalf("unexpected query params: q=%q rows=%q start=%q sort=%q", gotQ, gotRows, gotStart, gotSort)
	}
	if gotFQ != "organization:semovi-cdmx tags:educación" {
		t.Fatalf("unexpected fq: %q", gotFQ)
	}

	toonOut := firstText(t, res)
	for _, needle := range []string{
		"total: 42",
		"mostrados: 2",
		"hay_mas: true",
		"siguiente_inicio: 7",
		"conjuntos[2]{id,nombre,titulo,organizacion,etiquetas,num_recursos,formatos,actualizado,url,descripcion}:",
		`uuid-1,rutas-transporte,Rutas de transporte público,SEMOVI,Movilidad|Educación,"3",CSV|XLS,2026-03-10`,
		"uuid-2,sin-organizacion,Dataset sin org",
	} {
		if !strings.Contains(toonOut, needle) {
			t.Errorf("TOON output missing %q:\n%s", needle, toonOut)
		}
	}

	// 2. JSON format override.
	resJSON := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{
		Consulta: "transporte",
		Formato:  "json",
	})
	if resJSON.IsError {
		t.Fatalf("JSON search failed: %s", firstText(t, resJSON))
	}
	var decoded SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, resJSON)), &decoded); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, firstText(t, resJSON))
	}
	if !decoded.HayMas || decoded.SiguienteInicio == nil || *decoded.SiguienteInicio != 2 {
		t.Fatalf("unexpected pagination JSON: %+v", decoded)
	}
	if decoded.Conjuntos[0].FormatosRecursos[0] != "CSV" || decoded.Conjuntos[0].FormatosRecursos[1] != "XLS" {
		t.Fatalf("formats were not normalized: %+v", decoded.Conjuntos[0].FormatosRecursos)
	}

	// 3. Markdown format includes description column & next page hint.
	resMD := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{
		Consulta: "transporte",
		Formato:  "markdown",
	})
	mdOut := firstText(t, resMD)
	for _, needle := range []string{"## Resultados en", "Descripción", "Red oficial de transporte", "inicio=2", "| rutas-transporte |"} {
		if !strings.Contains(mdOut, needle) {
			t.Errorf("Markdown output missing %q:\n%s", needle, mdOut)
		}
	}
}

func TestSearchOutOfRangeStartNotice(t *testing.T) {
	provider, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"result":{"count":10,"results":[]}}`))
	}, format.FormatMarkdown)

	res := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Inicio: intRef(999)})
	if res.IsError {
		t.Fatalf("unexpected error: %s", firstText(t, res))
	}
	text := firstText(t, res)
	if !strings.Contains(text, "inicio=999") || !strings.Contains(text, "total disponible es 10") {
		t.Fatalf("expected out-of-range pagination hint, got:\n%s", text)
	}
}

func TestGetDatasetDetailFlexSizeAndMaxRecursos(t *testing.T) {
	// Build a dataset with 300 resources to verify M8 truncation.
	var resJSON strings.Builder
	resJSON.WriteByte('[')
	for i := range 300 {
		if i > 0 {
			resJSON.WriteByte(',')
		}
		fmt.Fprintf(&resJSON, `{"id":"r-%d","name":"Rec %d","format":"csv","size":%d,"url":"https://datamx.io/r-%d.csv"}`, i, i, (i+1)*1024, i)
	}
	resJSON.WriteByte(']')

	provider, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/3/action/package_show" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if r.URL.Query().Get("id") == "no-existe" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"success":false,"error":{"message":"Not found"}}`))
			return
		}
		if r.URL.Query().Get("id") == "sin-extras" {
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"s1","name":"sin-extras","title":"Sin extras","organization":null,"tags":[],"resources":[]}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{
			"success": true,
			"result": {
				"id": "uuid-1",
				"name": "rutas-transporte",
				"title": "Rutas de transporte",
				"notes": "Detalle completo.",
				"license_title": "CC BY 4.0",
				"metadata_created": "2024-05-01T12:00:00",
				"metadata_modified": "2026-03-10T18:30:00",
				"organization": {"name": "semovi", "title": "SEMOVI"},
				"tags": [{"name": "movilidad", "display_name": "Movilidad"}],
				"resources": %s
			}
		}`, resJSON.String())
	}, format.FormatTOON)

	// Default max_recursos = 25 truncates 300 resources cleanly.
	res := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "rutas-transporte", Formato: "json"})
	if res.IsError {
		t.Fatalf("expected success, got %s", firstText(t, res))
	}
	var detail DatasetDetailOutput
	if err := json.Unmarshal([]byte(firstText(t, res)), &detail); err != nil {
		t.Fatalf("invalid detail JSON: %v", err)
	}
	if detail.TotalRecursos != 300 || detail.RecursosMostrados != 25 || !detail.RecursosTruncados || len(detail.Recursos) != 25 {
		t.Fatalf("unexpected truncation metadata: total=%d shown=%d trunc=%v len=%d", detail.TotalRecursos, detail.RecursosMostrados, detail.RecursosTruncados, len(detail.Recursos))
	}
	if detail.Recursos[0].TamanoLegible != "1.0 KB" {
		t.Fatalf("expected TamanoLegible '1.0 KB', got %q", detail.Recursos[0].TamanoLegible)
	}

	// Markdown truncation notice.
	resMD := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "rutas-transporte", Formato: "markdown"})
	if !strings.Contains(firstText(t, resMD), "Se mostraron 25 de 300 recursos") {
		t.Fatalf("expected truncation notice in Markdown:\n%s", firstText(t, resMD))
	}

	// TOON omits empty optional fields (M11).
	resEmpty := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "sin-extras", Formato: "toon"})
	emptyText := firstText(t, resEmpty)
	for _, forbidden := range []string{`organizacion: ""`, `licencia: ""`, `creado: ""`, `actualizado: ""`, `descripcion: ""`, `etiquetas[0]:`} {
		if strings.Contains(emptyText, forbidden) {
			t.Errorf("TOON detail should omit empty field %q:\n%s", forbidden, emptyText)
		}
	}

	// 404 yields friendly Spanish IsError.
	res404 := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "no-existe"})
	if !res404.IsError || !strings.Contains(firstText(t, res404), "no se encontró") {
		t.Fatalf("expected friendly Spanish 404 error, got: %s", firstText(t, res404))
	}
}

func TestSecurityValidationAndCKANErrorNoCaching(t *testing.T) {
	var hits atomic.Int32
	provider, _ := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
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
				return provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Formato: "xml"})
			},
			want: "formato no soportado",
		},
		{
			name: "explicit zero limit rejected",
			call: func() *mcp.CallToolResult {
				return provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Limite: intRef(0)})
			},
			want: "limite",
		},
		{
			name: "limit above max",
			call: func() *mcp.CallToolResult {
				return provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Limite: intRef(51)})
			},
			want: "limite",
		},
		{
			name: "negative start",
			call: func() *mcp.CallToolResult {
				return provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Inicio: intRef(-1)})
			},
			want: "inicio",
		},
		{
			name: "org injection quotes",
			call: func() *mcp.CallToolResult {
				return provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Organizacion: `semovi"bad`})
			},
			want: "organizacion",
		},
		{
			name: "org injection spaces and boolean",
			call: func() *mcp.CallToolResult {
				return provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Organizacion: "inegi AND tags:salud"})
			},
			want: "organizacion",
		},
		{
			name: "tag injection wildcard colon",
			call: func() *mcp.CallToolResult {
				return provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Etiqueta: "salud-OR-*:*"})
			},
			want: "etiqueta",
		},
		{
			name: "sort function query injection",
			call: func() *mcp.CallToolResult {
				return provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Orden: "function(query(){return 1})"})
			},
			want: "orden",
		},
		{
			name: "sort unknown field",
			call: func() *mcp.CallToolResult {
				return provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Orden: "password desc"})
			},
			want: "orden",
		},
		{
			name: "sort invalid direction",
			call: func() *mcp.CallToolResult {
				return provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Orden: "name sideways"})
			},
			want: "dirección",
		},
		{
			name: "query wildcard rejected",
			call: func() *mcp.CallToolResult {
				return provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Consulta: "*:*"})
			},
			want: "comodines",
		},
		{
			name: "query too long rejected",
			call: func() *mcp.CallToolResult {
				return provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Consulta: strings.Repeat("a", 501)})
			},
			want: "500 caracteres",
		},
		{
			name: "empty id on get",
			call: func() *mcp.CallToolResult {
				return provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "   "})
			},
			want: "obligatorio",
		},
		{
			name: "max_recursos out of range",
			call: func() *mcp.CallToolResult {
				return provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "abc", MaxRecursos: intRef(201)})
			},
			want: "max_recursos",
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

	// M3: CKAN success:false must NOT be cached.
	res1 := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Consulta: "agua"})
	res2 := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Consulta: "agua"})
	if !res1.IsError || !res2.IsError || !strings.Contains(firstText(t, res1), "Consulta inválida") {
		t.Fatalf("expected CKAN error twice, got %q / %q", firstText(t, res1), firstText(t, res2))
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 upstream hits because success:false must not be cached, got %d", hits.Load())
	}
}

func TestFormatHTTPErrorAndExtractCKANError(t *testing.T) {
	urlLeak := "http://internal-ckan.local:8080/api/secret"
	cases := []struct {
		name string
		err  error
		want string
	}{
		{name: "http error", err: &client.HTTPError{StatusCode: 502, URL: urlLeak}, want: "error HTTP 502"},
		{name: "canceled", err: context.Canceled, want: "cancelada"},
		{name: "timeout", err: fmt.Errorf("wrap: %w", client.ErrTimeout), want: "tiempo de espera"},
		{name: "body too large", err: fmt.Errorf("wrap: %w", client.ErrBodyTooLarge), want: "tamaño máximo"},
		{name: "invalid json", err: fmt.Errorf("decode %s: %w", urlLeak, client.ErrInvalidJSON), want: "JSON válido"},
		{name: "unsafe url", err: client.ErrUnsafeURL, want: "no está permitida"},
		{name: "generic", err: errors.New("dial tcp " + urlLeak + ": connection refused"), want: "no fue posible conectar"},
	}
	for _, tc := range cases {
		msg := formatHTTPError("buscar datos", tc.err)
		if !strings.Contains(msg, tc.want) {
			t.Errorf("%s: got %q, want substring %q", tc.name, msg, tc.want)
		}
		if strings.Contains(msg, urlLeak) {
			t.Errorf("%s: leaked internal URL in %q", tc.name, msg)
		}
	}

	if got := extractCKANError(nil); got != "error desconocido" {
		t.Errorf("nil: %q", got)
	}
	if got := extractCKANError("fallo"); got != "fallo" {
		t.Errorf("string: %q", got)
	}
	if got := extractCKANError(map[string]any{"__type": "Not Found Error"}); got != "Not Found Error" {
		t.Errorf("__type: %q", got)
	}
	if got := extractCKANError(map[string]any{"detail": "x"}); got != `{"detail":"x"}` {
		t.Errorf("generic map: %q", got)
	}
}

func TestNormalizeFormatAndHumanSize(t *testing.T) {
	if got := normalizeResourceFormat(`  csv" `); got != "CSV" {
		t.Errorf("csv quote: %q", got)
	}
	if got := normalizeResourceFormat("application/vnd.ms-excel"); got != "XLS" {
		t.Errorf("mime xls: %q", got)
	}
	if got := normalizeResourceFormat(".geojson"); got != "GEOJSON" {
		t.Errorf("dot geojson: %q", got)
	}
	if got := formatHumanSize("512"); got != "512 B" {
		t.Errorf("bytes: %q", got)
	}
	if got := formatHumanSize("2048"); got != "2.0 KB" {
		t.Errorf("kb: %q", got)
	}
	if got := formatHumanSize("5242880"); got != "5.0 MB" {
		t.Errorf("mb: %q", got)
	}
	if got := formatHumanSize(""); got != "" {
		t.Errorf("empty: %q", got)
	}
}

func TestPreviewResourceDatastoreCSVGeoJSONAndErrors(t *testing.T) {
	var fileServerURL string
	provider, ts := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/files/data.csv":
			w.Header().Set("Content-Type", "text/csv")
			_, _ = w.Write([]byte("estado;poblacion\nCDMX;9209944\nJalisco;8348151\nNL;5784442\n"))
		case "/files/map.geojson":
			w.Header().Set("Content-Type", "application/geo+json")
			_, _ = w.Write([]byte(`{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"estacion":"Centro","pm25":18.5}},{"type":"Feature","properties":{"estacion":"Norte","pm25":22.1}}]}`))
		case "/api/3/action/resource_show":
			id := r.URL.Query().Get("id")
			switch id {
			case "res-ds":
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"res-ds","name":"Estaciones DS","format":"CSV","datastore_active":true,"url":"https://datamx.io/ds.csv"}}`))
			case "res-csv":
				fmt.Fprintf(w, `{"success":true,"result":{"id":"res-csv","name":"Población CSV","format":"csv","datastore_active":false,"url":"%s/files/data.csv"}}`, fileServerURL)
			case "res-geo":
				fmt.Fprintf(w, `{"success":true,"result":{"id":"res-geo","name":"Mapa GeoJSON","format":"geojson","datastore_active":false,"url":"%s/files/map.geojson"}}`, fileServerURL)
			case "res-pdf":
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"res-pdf","name":"Manual PDF","format":"pdf","datastore_active":false,"url":"https://datamx.io/manual.pdf"}}`))
			default:
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"success":false,"error":{"message":"Not found"}}`))
			}
		case "/api/3/action/datastore_search":
			_, _ = w.Write([]byte(`{"success":true,"result":{"total":3,"fields":[{"id":"id","type":"int"},{"id":"nombre","type":"text"}],"records":[{"id":1,"nombre":"Alpha"},{"id":2,"nombre":"Beta"}]}}`))
		case "/api/3/action/status_show":
			_, _ = w.Write([]byte(`{"success":true,"result":{"ckan_version":"2.10"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}, format.FormatTOON)
	fileServerURL = ts.URL

	// Health check succeeds.
	if err := provider.CheckHealth(context.Background()); err != nil {
		t.Fatalf("CheckHealth failed: %v", err)
	}

	// 1. DataStore preview (TOON).
	dsRes := provider.handlePreviewResource(context.Background(), PreviewResourceInput{
		RecursoID: "res-ds",
		Limite:    intRef(2),
	})
	if dsRes.IsError {
		t.Fatalf("datastore preview failed: %s", firstText(t, dsRes))
	}
	dsText := firstText(t, dsRes)
	for _, needle := range []string{"origen: datastore", "total: 3", "hay_mas: true", "siguiente_inicio: 2", "filas[2]{id,nombre}:", "Alpha"} {
		if !strings.Contains(dsText, needle) {
			t.Errorf("datastore TOON missing %q:\n%s", needle, dsText)
		}
	}

	// 2. Direct CSV preview with semicolon delimiter & pagination (Markdown).
	csvRes := provider.handlePreviewResource(context.Background(), PreviewResourceInput{
		RecursoID: "res-csv",
		Limite:    intRef(1),
		Inicio:    intRef(1),
		Consulta:  "ignorado",
		Formato:   "markdown",
	})
	if csvRes.IsError {
		t.Fatalf("csv preview failed: %s", firstText(t, csvRes))
	}
	csvText := firstText(t, csvRes)
	for _, needle := range []string{"Jalisco", "8348151", "omit", "inicio=2"} {
		if !strings.Contains(csvText, needle) {
			t.Errorf("csv markdown missing %q:\n%s", needle, csvText)
		}
	}

	// 3. Direct GeoJSON preview (JSON).
	geoRes := provider.handlePreviewResource(context.Background(), PreviewResourceInput{
		RecursoID: "res-geo",
		Formato:   "json",
	})
	if geoRes.IsError {
		t.Fatalf("geojson preview failed: %s", firstText(t, geoRes))
	}
	var geoOut PreviewResourceOutput
	if err := json.Unmarshal([]byte(firstText(t, geoRes)), &geoOut); err != nil {
		t.Fatalf("invalid geojson preview output: %v", err)
	}
	if geoOut.Mostradas != 2 || geoOut.Columnas[0] != "estacion" || geoOut.Filas[0][0] != "Centro" {
		t.Fatalf("unexpected geojson preview: %+v", geoOut)
	}

	// 4. Unsupported binary format yields friendly Spanish error with download URL.
	pdfRes := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "res-pdf"})
	if !pdfRes.IsError || !strings.Contains(firstText(t, pdfRes), "https://datamx.io/manual.pdf") {
		t.Fatalf("expected unsupported format error with URL, got %+v", pdfRes)
	}

	// 5. Not found & invalid ID.
	nfRes := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "missing-id"})
	if !nfRes.IsError || !strings.Contains(firstText(t, nfRes), "no se encontró") {
		t.Fatalf("expected 404 error, got %+v", nfRes)
	}
	badID := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "../etc/passwd"})
	if !badID.IsError || !strings.Contains(firstText(t, badID), "caracteres no permitidos") {
		t.Fatalf("expected invalid ID error, got %+v", badID)
	}
}

func TestPreviewHelpersAndTruncateText(t *testing.T) {
	objs := extractObjectSlice([]any{map[string]any{"a": 1}, "solo"})
	if len(objs) != 2 || objs[0]["a"] != 1 || objs[1]["valor"] != "solo" {
		t.Fatalf("unexpected extractObjectSlice: %#v", objs)
	}
	if got := stringifyValue(nil); got != "" {
		t.Errorf("nil: %q", got)
	}
	if got := stringifyValue(true); got != "true" {
		t.Errorf("bool: %q", got)
	}
	if got := stringifyValue(12.5); got != "12.5" {
		t.Errorf("float: %q", got)
	}
	if got := stringifyValue(map[string]any{"k": "v"}); got != `{"k":"v"}` {
		t.Errorf("map: %q", got)
	}
	if got := truncateText("hola mundo cruel", 10); got != "hola mundo..." {
		t.Errorf("truncateText: %q", got)
	}
	if got := truncateText("corto", 10); got != "corto" {
		t.Errorf("truncateText short: %q", got)
	}
}

func TestSecuritySanitizationAndInputHardening(t *testing.T) {
	// BiDi override, Unicode Tag chars (U+E0041), zero-width space must be stripped.
	dirty := "Hola\u202e\U000E0041\u200b mundo \u0007café 🚇"
	cleaned := sanitizeUntrustedText(dirty, false)
	for _, bad := range []string{"\u202e", "\U000E0041", "\u200b", "\u0007"} {
		if strings.Contains(cleaned, bad) {
			t.Errorf("sanitizeUntrustedText failed to strip %q: %q", bad, cleaned)
		}
	}
	if !strings.Contains(cleaned, "café") || !strings.Contains(cleaned, "🚇") {
		t.Errorf("sanitizeUntrustedText damaged valid text: %q", cleaned)
	}

	// sanitizeExternalURL allows only http/https without credentials.
	if got := sanitizeExternalURL("https://datamx.io/data.csv"); got != "https://datamx.io/data.csv" {
		t.Errorf("valid https url rejected: %q", got)
	}
	for _, badURL := range []string{
		"javascript:alert(1)",
		"file:///etc/passwd",
		"data:text/html,<script>",
		"https://user:pass@datamx.io/data.csv",
	} {
		if got := sanitizeExternalURL(badURL); got != "" {
			t.Errorf("expected %q dropped, got %q", badURL, got)
		}
	}

	// validateQuery rejects Solr LocalParams, embedded *:*, regex, and >2 wildcards.
	for _, badQ := range []string{"{!func}foo", "agua OR *:*", "/.*secret.*/", "a*b*c*"} {
		if _, err := validateQuery(badQ); err == nil {
			t.Errorf("validateQuery(%q): expected error", badQ)
		}
	}
	for _, okQ := range []string{"calidad del aire 2026", `"transporte público"`, "salud*"} {
		if _, err := validateQuery(okQ); err != nil {
			t.Errorf("validateQuery(%q): unexpected error: %v", okQ, err)
		}
	}

	// extractCKANError truncates and strips invisible chars.
	longErr := strings.Repeat("x", 500) + "\u202e"
	gotErr := extractCKANError(longErr)
	if len([]rune(gotErr)) > maxCKANErrorRunes+3 || strings.Contains(gotErr, "\u202e") {
		t.Fatalf("extractCKANError not bounded/sanitized: len=%d", len([]rune(gotErr)))
	}
}

func TestDatasetIDNotesCapAndPreviewColumnAndContentTypeLimits(t *testing.T) {
	var fileServerURL string
	bigNotes := strings.Repeat("n", 5000)

	// Build CSV with 120 columns.
	var hdr, row strings.Builder
	for i := range 120 {
		if i > 0 {
			hdr.WriteByte(',')
			row.WriteByte(',')
		}
		fmt.Fprintf(&hdr, "col_%d", i)
		fmt.Fprintf(&row, "v_%d", i)
	}
	wideCSV := hdr.String() + "\n" + row.String() + "\n"

	provider, ts := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/3/action/package_show":
			fmt.Fprintf(w, `{"success":true,"result":{"id":"ds-big","name":"ds-big","title":"Big","notes":"%s","resources":[{"id":"r1","name":"Bad","format":"csv","url":"javascript:alert(1)"}]}}`, bigNotes)
		case "/api/3/action/resource_show":
			switch r.URL.Query().Get("id") {
			case "wide":
				fmt.Fprintf(w, `{"success":true,"result":{"id":"wide","name":"Wide CSV","format":"csv","url":"%s/wide.csv"}}`, fileServerURL)
			case "disguised":
				fmt.Fprintf(w, `{"success":true,"result":{"id":"disguised","name":"Fake CSV","format":"csv","url":"%s/fake.pdf"}}`, fileServerURL)
			}
		case "/wide.csv":
			w.Header().Set("Content-Type", "text/csv")
			_, _ = w.Write([]byte(wideCSV))
		case "/fake.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write([]byte("%PDF-1.7"))
		}
	}, format.FormatJSON)
	fileServerURL = ts.URL

	// 1. GetDatasetInput.ID rejects traversal/spaces/>200 chars.
	for _, badID := range []string{"../etc/passwd", "a b", strings.Repeat("a", 201)} {
		res := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: badID})
		if !res.IsError {
			t.Errorf("expected invalid dataset id %q rejected", badID)
		}
	}

	// 2. Long Notes truncated to maxDetailDescRunes and javascript: URL stripped.
	detailRes := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "ds-big"})
	if detailRes.IsError {
		t.Fatalf("unexpected error: %s", firstText(t, detailRes))
	}
	var detail DatasetDetailOutput
	if err := json.Unmarshal([]byte(firstText(t, detailRes)), &detail); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if len([]rune(detail.Descripcion)) > maxDetailDescRunes+3 {
		t.Fatalf("descripcion exceeded cap: %d runes", len([]rune(detail.Descripcion)))
	}
	if detail.Recursos[0].URL != "" {
		t.Fatalf("expected javascript: resource URL stripped, got %q", detail.Recursos[0].URL)
	}

	// 3. Wide CSV truncated to 50 columns with aviso.
	wideRes := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "wide"})
	if wideRes.IsError {
		t.Fatalf("wide preview failed: %s", firstText(t, wideRes))
	}
	var wideOut PreviewResourceOutput
	if err := json.Unmarshal([]byte(firstText(t, wideRes)), &wideOut); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if len(wideOut.Columnas) != maxPreviewColumns || !strings.Contains(wideOut.Aviso, "50 de 120") {
		t.Fatalf("expected 50 cols + notice, got cols=%d aviso=%q", len(wideOut.Columnas), wideOut.Aviso)
	}

	// 4. PDF disguised as CSV is rejected by Content-Type.
	pdfRes := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "disguised"})
	if !pdfRes.IsError || !strings.Contains(firstText(t, pdfRes), "binario") {
		t.Fatalf("expected binary Content-Type rejection, got %+v", pdfRes)
	}

	// 5. orden length cap (runtime and schema) and recurso_id schema MaxLength.
	if _, err := validateSort(strings.Repeat("a", maxSortRunes+1)); err == nil || !strings.Contains(err.Error(), "200") {
		t.Fatalf("expected validateSort length error, got %v", err)
	}
	searchSchema, err := buildSearchSchema(format.FormatTOON)
	if err != nil {
		t.Fatalf("buildSearchSchema failed: %v", err)
	}
	if prop := searchSchema.Properties["orden"]; prop == nil || prop.MaxLength == nil || *prop.MaxLength != maxSortRunes {
		t.Fatalf("expected orden maxLength=%d, got %+v", maxSortRunes, prop)
	}
	previewSchema, err := buildPreviewSchema(format.FormatTOON)
	if err != nil {
		t.Fatalf("buildPreviewSchema failed: %v", err)
	}
	if prop := previewSchema.Properties["recurso_id"]; prop == nil || prop.MaxLength == nil || *prop.MaxLength != maxFilterRunes {
		t.Fatalf("expected recurso_id maxLength=%d, got %+v", maxFilterRunes, prop)
	}

	// 6. Verify Title and ToolAnnotations for read-only open-world tools.
	ann := readOnlyOpenWorldAnnotations("Titulo")
	if ann.Title != "Titulo" || !ann.ReadOnlyHint || !ann.IdempotentHint {
		t.Fatalf("unexpected annotations: %+v", ann)
	}
	if ann.DestructiveHint == nil || *ann.DestructiveHint {
		t.Fatalf("expected DestructiveHint=false, got %+v", ann.DestructiveHint)
	}
	if ann.OpenWorldHint == nil || !*ann.OpenWorldHint {
		t.Fatalf("expected OpenWorldHint=true, got %+v", ann.OpenWorldHint)
	}
}
