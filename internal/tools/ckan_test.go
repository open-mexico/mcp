package tools

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
	"github.com/open-mexico/mcp-mexico/internal/telemetry"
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
	defer func() { _ = sess.Close() }()

	toolsRes, err := sess.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	if len(toolsRes.Tools) != 7 {
		t.Fatalf("expected 7 tools, got %d", len(toolsRes.Tools))
	}
	byName := make(map[string]*mcp.Tool, len(toolsRes.Tools))
	for _, tl := range toolsRes.Tools {
		byName[tl.Name] = tl
	}
	listTool, ok := byName["listar_portales"]
	if !ok {
		t.Fatal("missing listar_portales tool")
	}
	if listTool.Annotations == nil || listTool.Annotations.OpenWorldHint == nil || *listTool.Annotations.OpenWorldHint {
		t.Fatalf("expected listar_portales OpenWorldHint=false, got %+v", listTool.Annotations)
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
		"conjuntos[2]{portal,id,nombre,titulo,organizacion_id,organizacion,etiquetas,num_recursos,formatos,actualizado,url,descripcion}:",
		`datamx,uuid-1,rutas-transporte,Rutas de transporte público,semovi,SEMOVI,Movilidad|Educación,"3",CSV|XLS,2026-03-10`,
		"datamx,uuid-2,sin-organizacion,Dataset sin org",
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
		_, _ = fmt.Fprintf(w, `{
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
				_, _ = fmt.Fprintf(w, `{"success":true,"result":{"id":"res-csv","name":"Población CSV","format":"csv","datastore_active":false,"url":"%s/files/data.csv"}}`, fileServerURL)
			case "res-geo":
				_, _ = fmt.Fprintf(w, `{"success":true,"result":{"id":"res-geo","name":"Mapa GeoJSON","format":"geojson","datastore_active":false,"url":"%s/files/map.geojson"}}`, fileServerURL)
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
	// BiDi override, Unicode Tag chars (U+E0041), zero-width space, soft hyphen,
	// Mongolian vowel separator, word joiner, invisible operator, variation selectors,
	// and interlinear annotation controls must all be stripped.
	dirty := "Hola\u00ad\u180e\u202e\u2060\u2063\ufe0f\ufff9\U000E0041\U000E0100\u200b mundo \u0007café 🚇"
	cleaned := sanitizeUntrustedText(dirty, false)
	for _, bad := range []string{"\u00ad", "\u180e", "\u202e", "\u2060", "\u2063", "\ufe0f", "\ufff9", "\U000E0041", "\U000E0100", "\u200b", "\u0007"} {
		if strings.Contains(cleaned, bad) {
			t.Errorf("sanitizeUntrustedText failed to strip %q: %q", bad, cleaned)
		}
	}
	if !strings.Contains(cleaned, "café") || !strings.Contains(cleaned, "🚇") {
		t.Errorf("sanitizeUntrustedText damaged valid text: %q", cleaned)
	}

	// NewCKANProvider drops unsafe portal BaseURLs (non-http(s) or embedded credentials).
	hc := client.New(client.Options{Timeout: time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	prov := NewCKANProvider(hc, []CKANPortal{
		{ID: "evil1", Nombre: "Evil", BaseURL: "javascript:alert(1)"},
		{ID: "evil2", Nombre: "EvilCreds", BaseURL: "https://user:pass@datamx.io"},
		{ID: "valid", Nombre: "Valid", BaseURL: "https://datamx.io/"},
	}, CKANOptions{})
	if len(prov.portals) != 1 || prov.portals[0].ID != "valid" || prov.portals[0].BaseURL != "https://datamx.io" {
		t.Fatalf("expected only sanitized valid portal, got %+v", prov.portals)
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
			_, _ = fmt.Fprintf(w, `{"success":true,"result":{"id":"ds-big","name":"ds-big","title":"Big","notes":"%s","resources":[{"id":"r1","name":"Bad","format":"csv","url":"javascript:alert(1)"}]}}`, bigNotes)
		case "/api/3/action/resource_show":
			switch r.URL.Query().Get("id") {
			case "wide":
				_, _ = fmt.Fprintf(w, `{"success":true,"result":{"id":"wide","name":"Wide CSV","format":"csv","url":"%s/wide.csv"}}`, fileServerURL)
			case "disguised":
				_, _ = fmt.Fprintf(w, `{"success":true,"result":{"id":"disguised","name":"Fake CSV","format":"csv","url":"%s/fake.pdf"}}`, fileServerURL)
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
	searchSchema, err := buildSearchSchema(format.FormatTOON, DefaultPortals())
	if err != nil {
		t.Fatalf("buildSearchSchema failed: %v", err)
	}
	if prop := searchSchema.Properties["orden"]; prop == nil || prop.MaxLength == nil || *prop.MaxLength != maxSortRunes {
		t.Fatalf("expected orden maxLength=%d, got %+v", maxSortRunes, prop)
	}
	if prop := searchSchema.Properties["portal"]; prop == nil || len(prop.Enum) != 28 {
		t.Fatalf("expected portal enum with 28 portals, got %+v", prop)
	}
	previewSchema, err := buildPreviewSchema(format.FormatTOON, DefaultPortals())
	if err != nil {
		t.Fatalf("buildPreviewSchema failed: %v", err)
	}
	if prop := previewSchema.Properties["recurso_id"]; prop == nil || prop.MaxLength == nil || *prop.MaxLength != maxScopedResourceRunes {
		t.Fatalf("expected recurso_id maxLength=%d, got %+v", maxScopedResourceRunes, prop)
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
	telemetry.ResetAlertDeduper()
	tr := &mockSentryTransport{}
	if err := sentry.Init(sentry.ClientOptions{
		Dsn:       "http://public@example.com/1",
		Transport: tr,
	}); err != nil {
		t.Fatalf("sentry.Init failed: %v", err)
	}
	t.Cleanup(func() {
		telemetry.ResetAlertDeduper()
		_ = sentry.Init(sentry.ClientOptions{})
	})
	return tr
}

func TestDefaultPortalsCatalog(t *testing.T) {
	portals := DefaultPortals()
	if len(portals) != 28 {
		t.Fatalf("expected 28 default portals, got %d", len(portals))
	}

	seen := make(map[string]struct{}, len(portals))
	var (
		foundDatosGobMX, foundJalisco, foundSonora, foundNL bool
		foundPuebla, foundPueblaCap, foundZapopan           bool
		foundSedatu, foundSiegCDMX, foundMonterreyIDE       bool
		foundCigaUNAM, foundSGIRPC, foundGema               bool
		foundDataMexico, foundSEIPuebla, foundSPEDPuebla    bool
	)
	for _, p := range portals {
		if _, dup := seen[p.ID]; dup {
			t.Fatalf("duplicate portal id %q", p.ID)
		}
		seen[p.ID] = struct{}{}
		u, err := url.Parse(p.BaseURL)
		if err != nil {
			t.Fatalf("portal %q invalid URL %q: %v", p.ID, p.BaseURL, err)
		}
		if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
			t.Fatalf("portal %q unsafe URL %q", p.ID, p.BaseURL)
		}
		if strings.HasSuffix(p.BaseURL, "/") {
			t.Fatalf("portal %q BaseURL should not end with '/': %q", p.ID, p.BaseURL)
		}
		switch p.ID {
		case "datos_gob_mx":
			foundDatosGobMX = true
			if p.BaseURL != "https://www.datos.gob.mx" || p.platform() != PlatformCKAN || p.healthEndpoint() != defaultHealthPath {
				t.Fatalf("unexpected datos_gob_mx portal: %+v", p)
			}
		case "jalisco":
			foundJalisco = true
			if p.BaseURL != "https://iieg.jalisco.gob.mx/datos-abiertos" {
				t.Fatalf("unexpected jalisco BaseURL: %q", p.BaseURL)
			}
		case "sonora":
			foundSonora = true
			if p.healthEndpoint() != "/api/3/action/package_search?rows=0" {
				t.Fatalf("unexpected sonora healthEndpoint: %q", p.healthEndpoint())
			}
		case "nl":
			foundNL = true
			if p.BaseURL != "https://catalogodatos.nl.gob.mx" || p.platform() != PlatformCKAN {
				t.Fatalf("unexpected nl portal: %+v", p)
			}
		case "puebla":
			foundPuebla = true
			if p.platform() != PlatformDKAN2 || p.healthEndpoint() != defaultDKAN2HealthPath {
				t.Fatalf("unexpected puebla portal: %+v", p)
			}
		case "puebla_capital":
			foundPueblaCap = true
			if p.platform() != PlatformDKAN2 || p.healthEndpoint() != defaultDKAN2HealthPath {
				t.Fatalf("unexpected puebla_capital portal: %+v", p)
			}
		case "zapopan":
			foundZapopan = true
			if p.platform() != PlatformDKAN1 || p.healthEndpoint() != defaultDKAN1HealthPath {
				t.Fatalf("unexpected zapopan portal: %+v", p)
			}
		case "sedatu":
			foundSedatu = true
			if p.BaseURL != "https://ide.sedatu.gob.mx" || p.platform() != PlatformGeoNode2 || p.healthEndpoint() != defaultGeoNode2HealthPath {
				t.Fatalf("unexpected sedatu portal: %+v", p)
			}
		case "sieg_cdmx":
			foundSiegCDMX = true
			if p.BaseURL != "https://sieg.cdmx.gob.mx" || p.platform() != PlatformGeoNode1 || p.healthEndpoint() != defaultGeoNode1HealthPath {
				t.Fatalf("unexpected sieg_cdmx portal: %+v", p)
			}
		case "monterrey_ide":
			foundMonterreyIDE = true
			if p.BaseURL != "https://admide.monterrey.gob.mx" || p.platform() != PlatformGeoNode2 || p.healthEndpoint() != defaultGeoNode2HealthPath {
				t.Fatalf("unexpected monterrey_ide portal: %+v", p)
			}
		case "ciga_unam":
			foundCigaUNAM = true
			if p.BaseURL != "https://ciga-coronavirus-mexico-ciga-unam.hub.arcgis.com" || p.platform() != PlatformArcGISHub || p.healthEndpoint() != defaultArcGISHubHealthPath {
				t.Fatalf("unexpected ciga_unam portal: %+v", p)
			}
		case "sgirpc_cdmx":
			foundSGIRPC = true
			if p.BaseURL != "https://serviciosatlas.sgirpc.cdmx.gob.mx" || p.platform() != PlatformArcGISREST || p.healthEndpoint() != defaultArcGISRESTHealthPath {
				t.Fatalf("unexpected sgirpc_cdmx portal: %+v", p)
			}
		case "gema":
			foundGema = true
			if p.BaseURL != "https://gema.conahcyt.mx" || p.platform() != PlatformOGCWFS || p.healthEndpoint() != defaultWFSHealthPath {
				t.Fatalf("unexpected gema portal: %+v", p)
			}
		case "datamexico":
			foundDataMexico = true
			if p.BaseURL != "https://www.economia.gob.mx/apidatamexico/tesseract" || p.platform() != PlatformTesseract || p.healthEndpoint() != defaultTesseractHealthPath {
				t.Fatalf("unexpected datamexico portal: %+v", p)
			}
		case "sei_puebla":
			foundSEIPuebla = true
			if p.BaseURL != "https://sei.puebla.gob.mx/fichas" || p.platform() != PlatformPueblaSEI || p.healthEndpoint() != defaultPueblaSEIHealthPath {
				t.Fatalf("unexpected sei_puebla portal: %+v", p)
			}
		case "sped_puebla":
			foundSPEDPuebla = true
			if p.BaseURL != "https://sped.puebla.gob.mx" || p.platform() != PlatformPueblaSPED || p.healthEndpoint() != defaultPueblaSPEDHealthPath {
				t.Fatalf("unexpected sped_puebla portal: %+v", p)
			}
		}
	}
	if !foundDatosGobMX || !foundJalisco || !foundSonora || !foundNL ||
		!foundPuebla || !foundPueblaCap || !foundZapopan ||
		!foundSedatu || !foundSiegCDMX || !foundMonterreyIDE ||
		!foundCigaUNAM || !foundSGIRPC || !foundGema || !foundDataMexico ||
		!foundSEIPuebla || !foundSPEDPuebla {
		t.Fatalf("missing expected portals in default catalog")
	}

	// FilterPortals deduplicates case-insensitively and preserves order.
	filtered, err := FilterPortals(portals, []string{" CDMX ", "imss", "cdmx", ""})
	if err != nil {
		t.Fatalf("FilterPortals failed: %v", err)
	}
	if len(filtered) != 2 || filtered[0].ID != "cdmx" || filtered[1].ID != "imss" {
		t.Fatalf("unexpected filtered portals: %+v", filtered)
	}
	if _, err := FilterPortals(portals, []string{"inexistente"}); err == nil || !strings.Contains(err.Error(), "portal desconocido") {
		t.Fatalf("expected unknown portal error, got %v", err)
	}
	if _, err := FilterPortals(portals, []string{"  ", ""}); err == nil {
		t.Fatal("expected error for empty portal selection")
	}

	// OverridePortalURL returns a clone without mutating the source slice.
	overridden := OverridePortalURL(portals, "datamx", "http://127.0.0.1:9999/")
	if overridden[0].BaseURL != "http://127.0.0.1:9999" || portals[0].BaseURL != DefaultDataMXBaseURL {
		t.Fatalf("OverridePortalURL did not clone/trim cleanly: overridden=%q orig=%q", overridden[0].BaseURL, portals[0].BaseURL)
	}
}

func TestListPortalsFormats(t *testing.T) {
	hc := client.New(client.Options{Timeout: time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	provider := NewCKANProvider(hc, DefaultPortals(), CKANOptions{DefaultFormat: format.FormatTOON})

	resTOON := provider.handleListPortals(context.Background(), ListPortalsInput{})
	if resTOON.IsError {
		t.Fatalf("TOON list failed: %s", firstText(t, resTOON))
	}
	toonText := firstText(t, resTOON)
	for _, needle := range []string{"total: 28", "portales[28]{id,nombre,plataforma,ambito,entidad,url,descripcion}:", "datamx,", "datos_gob_mx,", "imss,", "jalisco,", "sonora,", "puebla,", "puebla_capital,", "zapopan,", "sedatu,", "sieg_cdmx,", "monterrey_ide,", "ciga_unam,", "sgirpc_cdmx,", "gema,", "datamexico,", "sei_puebla,", "sped_puebla,"} {
		if !strings.Contains(toonText, needle) {
			t.Errorf("TOON list missing %q:\n%s", needle, toonText)
		}
	}

	resJSON := provider.handleListPortals(context.Background(), ListPortalsInput{Formato: "json"})
	if resJSON.IsError {
		t.Fatalf("JSON list failed: %s", firstText(t, resJSON))
	}
	var out ListPortalsOutput
	if err := json.Unmarshal([]byte(firstText(t, resJSON)), &out); err != nil {
		t.Fatalf("invalid JSON list output: %v", err)
	}
	if out.Total != 28 || len(out.Portales) != 28 {
		t.Fatalf("expected 28 portals in JSON, got total=%d len=%d", out.Total, len(out.Portales))
	}

	resMD := provider.handleListPortals(context.Background(), ListPortalsInput{Formato: "markdown"})
	if resMD.IsError {
		t.Fatalf("Markdown list failed: %s", firstText(t, resMD))
	}
	mdText := firstText(t, resMD)
	if !strings.Contains(mdText, "## Portales de datos abiertos disponibles (28)") || !strings.Contains(mdText, "| datamx |") || !strings.Contains(mdText, "| datos_gob_mx |") || !strings.Contains(mdText, "| zapopan |") || !strings.Contains(mdText, "| sedatu |") || !strings.Contains(mdText, "| sieg_cdmx |") || !strings.Contains(mdText, "| sgirpc_cdmx |") || !strings.Contains(mdText, "| datamexico |") {
		t.Fatalf("unexpected Markdown list output:\n%s", mdText)
	}
}

func newTestMultiServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	return ts
}

func TestFederatedSearchRoundRobinAndCounts(t *testing.T) {
	makeHandler := func(prefix string, total int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/3/action/package_search" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"success":true,"result":{"count":%d,"results":[
				{"id":"%s-1","name":"%s-ds-1","title":"%s Dataset 1","metadata_modified":"2026-05-01T00:00:00","resources":[]},
				{"id":"%s-2","name":"%s-ds-2","title":"%s Dataset 2","metadata_modified":"2026-05-02T00:00:00","resources":[]}
			]}}`, total, prefix, prefix, prefix, prefix, prefix, prefix)
		}
	}
	s1 := newTestMultiServer(t, makeHandler("p1", 10))
	s2 := newTestMultiServer(t, makeHandler("p2", 5))
	s3 := newTestMultiServer(t, makeHandler("p3", 0))

	portals := []CKANPortal{
		{ID: "datamx", Nombre: "Datamx", BaseURL: s1.URL},
		{ID: "imss", Nombre: "IMSS", BaseURL: s2.URL},
		{ID: "cdmx", Nombre: "CDMX", BaseURL: s3.URL},
	}
	hc := client.New(client.Options{Timeout: 2 * time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	provider := NewCKANProvider(hc, portals, CKANOptions{DefaultFormat: format.FormatJSON, FederatedTimeout: 2 * time.Second})

	res := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Consulta: "salud", Limite: intRef(3)})
	if res.IsError {
		t.Fatalf("federated search failed: %s", firstText(t, res))
	}
	var out SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, res)), &out); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if out.PortalesConsultados != 3 || out.PortalesExitosos != 3 || out.Total != 15 || !out.HayMas {
		t.Fatalf("unexpected federated summary: %+v", out)
	}
	if len(out.ConteoPorPortal) != 2 || out.ConteoPorPortal[0].Portal != "datamx" || out.ConteoPorPortal[1].Portal != "imss" {
		t.Fatalf("unexpected conteo_por_portal: %+v", out.ConteoPorPortal)
	}
	if len(out.Conjuntos) != 3 {
		t.Fatalf("expected 3 round-robin results, got %d", len(out.Conjuntos))
	}
	gotOrder := []string{out.Conjuntos[0].ID, out.Conjuntos[1].ID, out.Conjuntos[2].ID}
	if gotOrder[0] != "p1-1" || gotOrder[1] != "p2-1" || gotOrder[2] != "p3-1" {
		t.Fatalf("expected round-robin [p1-1 p2-1 p3-1], got %v", gotOrder)
	}

	// Verify TOON and Markdown parity include portal counts.
	toonRes := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Consulta: "salud", Limite: intRef(3), Formato: "toon"})
	toonText := firstText(t, toonRes)
	for _, needle := range []string{"portales_consultados: 3", "portales_exitosos: 3", "conteo_por_portal[2]{portal,nombre,total}:", "datamx,Datamx,"} {
		if !strings.Contains(toonText, needle) {
			t.Errorf("TOON federated output missing %q:\n%s", needle, toonText)
		}
	}
	mdRes := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Consulta: "salud", Limite: intRef(3), Formato: "markdown"})
	mdText := firstText(t, mdRes)
	if !strings.Contains(mdText, "### Conteo por portal") || !strings.Contains(mdText, "| Portal |") {
		t.Fatalf("Markdown federated output missing portal sections:\n%s", mdText)
	}
}

func TestFederatedSearchBestEffortPartialErrors(t *testing.T) {
	tr := initTestSentry(t)

	okSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"result":{"count":1,"results":[{"id":"ok-1","name":"ok-ds","title":"OK DS","resources":[]}]}}`))
	})
	errSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"boom"}`))
	})
	slowSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	})

	portals := []CKANPortal{
		{ID: "datamx", Nombre: "Datamx", BaseURL: okSrv.URL},
		{ID: "imss", Nombre: "IMSS", BaseURL: errSrv.URL},
		{ID: "cdmx", Nombre: "CDMX", BaseURL: slowSrv.URL},
	}
	hc := client.New(client.Options{Timeout: 2 * time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	provider := NewCKANProvider(hc, portals, CKANOptions{DefaultFormat: format.FormatJSON, FederatedTimeout: 150 * time.Millisecond})

	res := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Consulta: "aire"})
	if res.IsError {
		t.Fatalf("expected partial success, got error: %s", firstText(t, res))
	}
	var out SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, res)), &out); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if out.PortalesExitosos != 1 || out.PortalesConsultados != 3 || len(out.ErroresPortales) != 2 {
		t.Fatalf("unexpected partial result: %+v", out)
	}
	for _, pe := range out.ErroresPortales {
		if strings.Contains(pe.Error, "http://") || strings.Contains(pe.Error, "https://") {
			t.Fatalf("error leaked raw URL: %q", pe.Error)
		}
	}
	if tr.count() != 0 {
		t.Fatalf("expected 0 Sentry events on partial federated failure, got %d", tr.count())
	}
}

func TestFederatedSearchAllFailCapturesSentry(t *testing.T) {
	tr := initTestSentry(t)

	errSrv1 := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	errSrv2 := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})

	portals := []CKANPortal{
		{ID: "datamx", Nombre: "Datamx", BaseURL: errSrv1.URL},
		{ID: "cdmx", Nombre: "CDMX", BaseURL: errSrv2.URL},
	}
	hc := client.New(client.Options{Timeout: time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	provider := NewCKANProvider(hc, portals, CKANOptions{DefaultFormat: format.FormatTOON, FederatedTimeout: time.Second})

	res := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Consulta: "aire"})
	if !res.IsError {
		t.Fatalf("expected error when all portals fail, got %s", firstText(t, res))
	}
	if tr.count() != 1 {
		t.Fatalf("expected exactly 1 Sentry event when all portals fail, got %d", tr.count())
	}
}

func TestSinglePortalFilterAndInvalidPortal(t *testing.T) {
	var datamxHits, cdmxHits atomic.Int32
	datamxSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		datamxHits.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":{"count":0,"results":[]}}`))
	})
	cdmxSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		cdmxHits.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":{"count":3,"results":[{"id":"c1","name":"cdmx-1","title":"CDMX 1","resources":[]}]}}`))
	})

	portals := []CKANPortal{
		{ID: "datamx", Nombre: "Datamx", BaseURL: datamxSrv.URL},
		{ID: "cdmx", Nombre: "CDMX", BaseURL: cdmxSrv.URL},
	}
	hc := client.New(client.Options{Timeout: time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	provider := NewCKANProvider(hc, portals, CKANOptions{DefaultFormat: format.FormatJSON})

	res := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Portal: "CDMX", Limite: intRef(1), Inicio: intRef(1)})
	if res.IsError {
		t.Fatalf("unexpected error: %s", firstText(t, res))
	}
	var out SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, res)), &out); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if out.Portal != "cdmx" || out.SiguienteInicio == nil || *out.SiguienteInicio != 2 {
		t.Fatalf("unexpected single-portal pagination output: %+v", out)
	}
	if cdmxHits.Load() != 1 || datamxHits.Load() != 0 {
		t.Fatalf("expected only cdmx hit (cdmx=%d datamx=%d)", cdmxHits.Load(), datamxHits.Load())
	}

	bad := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Portal: "desconocido"})
	if !bad.IsError || !strings.Contains(firstText(t, bad), "portal desconocido") {
		t.Fatalf("expected Spanish unknown portal error, got %+v", bad)
	}
}

func TestAutoResolveGetDatasetAndPreview(t *testing.T) {
	var slowCanceled atomic.Bool
	var csvURL string

	notFoundSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"success":false,"error":{"__type":"Not Found Error","message":"Not found"}}`))
	})
	ownerSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/3/action/package_show":
			if r.URL.Query().Get("id") == "ds-imss" {
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"ds-imss","name":"camas-imss","title":"Camas IMSS","resources":[]}}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case "/api/3/action/resource_show":
			switch r.URL.Query().Get("id") {
			case "res-ds":
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"res-ds","name":"Tabla DS","format":"CSV","datastore_active":true}}`))
				return
			case "res-csv":
				_, _ = fmt.Fprintf(w, `{"success":true,"result":{"id":"res-csv","name":"Archivo CSV","format":"CSV","datastore_active":false,"url":"%s/data.csv"}}`, csvURL)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case "/api/3/action/datastore_search":
			_, _ = w.Write([]byte(`{"success":true,"result":{"fields":[{"id":"estado","type":"text"}],"records":[{"estado":"CDMX"}],"total":1}}`))
		case "/data.csv":
			w.Header().Set("Content-Type", "text/csv")
			_, _ = w.Write([]byte("municipio,valor\nXalapa,42\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	csvURL = ownerSrv.URL

	slowSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			slowCanceled.Store(true)
		case <-time.After(2 * time.Second):
		}
	})

	portals := []CKANPortal{
		{ID: "datamx", Nombre: "Datamx", BaseURL: notFoundSrv.URL},
		{ID: "imss", Nombre: "IMSS", BaseURL: ownerSrv.URL},
		{ID: "cdmx", Nombre: "CDMX", BaseURL: slowSrv.URL},
	}
	hc := client.New(client.Options{Timeout: 2 * time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	provider := NewCKANProvider(hc, portals, CKANOptions{DefaultFormat: format.FormatJSON, FederatedTimeout: 2 * time.Second})

	// 1. Auto-resolve dataset across portals and verify cancellation of slow portal.
	dsRes := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "ds-imss"})
	if dsRes.IsError {
		t.Fatalf("auto-resolve dataset failed: %s", firstText(t, dsRes))
	}
	var detail DatasetDetailOutput
	if err := json.Unmarshal([]byte(firstText(t, dsRes)), &detail); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if detail.Portal != "imss" || detail.Fuente != ownerSrv.URL {
		t.Fatalf("unexpected resolved dataset portal: %+v", detail)
	}
	if !slowCanceled.Load() {
		t.Fatal("expected slow portal request to be canceled after first match")
	}

	// 2. Auto-resolve DataStore resource preview.
	dsPrev := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "res-ds"})
	if dsPrev.IsError {
		t.Fatalf("auto-resolve datastore preview failed: %s", firstText(t, dsPrev))
	}
	var prevOut PreviewResourceOutput
	if err := json.Unmarshal([]byte(firstText(t, dsPrev)), &prevOut); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if prevOut.Portal != "imss" || prevOut.Origen != "datastore" || len(prevOut.Filas) != 1 || prevOut.Filas[0][0] != "CDMX" {
		t.Fatalf("unexpected datastore preview output: %+v", prevOut)
	}

	// 3. Auto-resolve direct CSV resource preview.
	csvPrev := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "res-csv"})
	if csvPrev.IsError {
		t.Fatalf("auto-resolve csv preview failed: %s", firstText(t, csvPrev))
	}
	var csvOut PreviewResourceOutput
	if err := json.Unmarshal([]byte(firstText(t, csvPrev)), &csvOut); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if csvOut.Portal != "imss" || csvOut.Origen != "descarga_acotada" || len(csvOut.Filas) != 1 || csvOut.Filas[0][0] != "Xalapa" {
		t.Fatalf("unexpected csv preview output: %+v", csvOut)
	}

	// 4. Not found in any portal returns clean Spanish error.
	nfRes := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "no-existe-en-ninguno"})
	if !nfRes.IsError || !strings.Contains(firstText(t, nfRes), "ninguno de los 3 portales") {
		t.Fatalf("expected Spanish not-found across portals, got %+v", nfRes)
	}
}

func TestCheckHealthSonoraUsesPackageSearch(t *testing.T) {
	var gotPath, gotQuery string
	ts := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"success":true,"result":{"count":122,"results":[]}}`))
	})
	sonora := []CKANPortal{
		{
			ID:         "sonora",
			Nombre:     "Datos Abiertos Sonora",
			BaseURL:    ts.URL,
			HealthPath: "/api/3/action/package_search?rows=0",
		},
	}
	hc := client.New(client.Options{Timeout: time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	provider := NewCKANProvider(hc, sonora, CKANOptions{DefaultFormat: format.FormatTOON})
	if err := provider.CheckHealth(context.Background()); err != nil {
		t.Fatalf("CheckHealth failed: %v", err)
	}
	if gotPath != "/api/3/action/package_search" || gotQuery != "rows=0" {
		t.Fatalf("expected sonora health check on package_search?rows=0, got %s?%s", gotPath, gotQuery)
	}
}

func TestOutputSchemaStructuredContentAndPatterns(t *testing.T) {
	var fileServerURL string
	provider, ts := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/3/action/package_search":
			_, _ = w.Write([]byte(`{"success":true,"result":{"count":1,"results":[{"id":"ds-1","name":"aire","title":"Aire","notes":"Desc","resources":[]}]}}`))
		case "/api/3/action/package_show":
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"ds-1","name":"aire","title":"Aire","notes":"Detalle","resources":[]}}`))
		case "/api/3/action/resource_show":
			_, _ = fmt.Fprintf(w, `{"success":true,"result":{"id":"r-1","name":"Data","format":"csv","url":"%s/data.csv"}}`, fileServerURL)
		case "/data.csv":
			w.Header().Set("Content-Type", "text/csv")
			_, _ = w.Write([]byte("estado,valor\nCDMX,10\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}, format.FormatTOON)
	fileServerURL = ts.URL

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
	defer func() { _ = sess.Close() }()

	toolsRes, err := sess.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools failed: %v", err)
	}
	byName := make(map[string]*mcp.Tool, len(toolsRes.Tools))
	for _, tl := range toolsRes.Tools {
		byName[tl.Name] = tl
		if tl.OutputSchema == nil {
			t.Errorf("tool %s missing OutputSchema", tl.Name)
		}
	}

	// Verify ECMA-262 / RE2 portable patterns on identifier/slug inputs.
	for name, field := range map[string]string{
		"buscar_conjuntos_datos": "organizacion",
		"obtener_conjunto_datos": "id",
		"previsualizar_recurso":  "recurso_id",
	} {
		raw, _ := json.Marshal(byName[name].InputSchema)
		if !strings.Contains(string(raw), `"pattern"`) || !strings.Contains(string(raw), `"`+field+`"`) {
			t.Errorf("tool %s field %s expected pattern constraint in schema: %s", name, field, raw)
		}
	}

	// All 4 tools return StructuredContent on success while keeping TOON in TextContent.
	for _, tc := range []struct {
		name string
		args map[string]any
		key  string
	}{
		{"listar_portales", map[string]any{}, "portales"},
		{"buscar_conjuntos_datos", map[string]any{"consulta": "aire"}, "conjuntos"},
		{"obtener_conjunto_datos", map[string]any{"id": "aire"}, "recursos"},
		{"previsualizar_recurso", map[string]any{"recurso_id": "r-1"}, "filas"},
	} {
		res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: tc.name, Arguments: tc.args})
		if err != nil || res.IsError {
			t.Fatalf("%s failed: err=%v res=%+v", tc.name, err, res)
		}
		if res.StructuredContent == nil {
			t.Fatalf("%s missing StructuredContent", tc.name)
		}
		rawSC, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatalf("%s marshal StructuredContent: %v", tc.name, err)
		}
		if !strings.Contains(string(rawSC), `"`+tc.key+`"`) {
			t.Fatalf("%s StructuredContent missing %q: %s", tc.name, tc.key, rawSC)
		}
	}

	// Error results must omit StructuredContent.
	errRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "buscar_conjuntos_datos",
		Arguments: map[string]any{"formato": "xml"},
	})
	if err != nil || !errRes.IsError {
		t.Fatalf("expected IsError for invalid format, err=%v res=%+v", err, errRes)
	}
	if errRes.StructuredContent != nil {
		t.Fatalf("expected nil StructuredContent on IsError result, got %+v", errRes.StructuredContent)
	}
}

func TestFederatedSearchProgressNotificationsAndNativePrimitives(t *testing.T) {
	p1 := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/3/action/package_search":
			_, _ = w.Write([]byte(`{"success":true,"result":{"count":1,"results":[{"id":"p1-1","name":"aire-p1","title":"Aire P1","resources":[]}]}}`))
		case "/api/3/action/package_show":
			if r.URL.Query().Get("id") == "aire-p1" {
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"p1-1","name":"aire-p1","title":"Aire P1","notes":"Desc","resources":[]}}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	p2 := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"result":{"count":0,"results":[]}}`))
	})

	portals := []CKANPortal{
		{ID: "datamx", Nombre: "Datamx", Ambito: "nacional", Entidad: "Nacional", BaseURL: p1.URL},
		{ID: "cdmx", Nombre: "CDMX", Ambito: "estatal", Entidad: "CDMX", BaseURL: p2.URL},
	}
	hc := client.New(client.Options{Timeout: 2 * time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	provider := NewCKANProvider(hc, portals, CKANOptions{DefaultFormat: format.FormatTOON, FederatedTimeout: 2 * time.Second})

	srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ServerOptions{
		CompletionHandler: provider.Complete,
	})
	if err := provider.Register(srv); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	var mu sync.Mutex
	var progressEvents []*mcp.ProgressNotificationParams
	cli := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			if req != nil && req.Params != nil {
				mu.Lock()
				progressEvents = append(progressEvents, req.Params)
				mu.Unlock()
			}
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	st, ct := mcp.NewInMemoryTransports()
	go func() { _ = srv.Run(ctx, st) }()

	sess, err := cli.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer func() { _ = sess.Close() }()

	// 1. Federated search emits progress notifications when progressToken is provided.
	callParams := &mcp.CallToolParams{
		Name:      "buscar_conjuntos_datos",
		Arguments: map[string]any{"consulta": "aire"},
	}
	callParams.SetProgressToken("tok-fed-1")
	res, err := sess.CallTool(ctx, callParams)
	if err != nil || res.IsError {
		t.Fatalf("federated CallTool failed: err=%v res=%+v", err, res)
	}
	// Give async notification delivery a brief moment on in-memory transport.
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(progressEvents)
		mu.Unlock()
		if n >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	gotProgress := len(progressEvents)
	mu.Unlock()
	if gotProgress != 2 {
		t.Fatalf("expected 2 progress notifications (one per portal), got %d", gotProgress)
	}

	// 2. Resources & Resource Templates.
	resList, err := sess.ListResources(ctx, nil)
	if err != nil || len(resList.Resources) != 1 || resList.Resources[0].URI != PortalsCatalogResourceURI {
		t.Fatalf("unexpected ListResources: err=%v list=%+v", err, resList)
	}
	tmplList, err := sess.ListResourceTemplates(ctx, nil)
	if err != nil || len(tmplList.ResourceTemplates) != 2 {
		t.Fatalf("unexpected ListResourceTemplates: err=%v list=%+v", err, tmplList)
	}

	portalsRead, err := sess.ReadResource(ctx, &mcp.ReadResourceParams{URI: PortalsCatalogResourceURI})
	if err != nil || len(portalsRead.Contents) != 1 || !strings.Contains(portalsRead.Contents[0].Text, `"datamx"`) {
		t.Fatalf("unexpected ReadResource portales: err=%v res=%+v", err, portalsRead)
	}
	portalRead, err := sess.ReadResource(ctx, &mcp.ReadResourceParams{URI: "mexico://portal/cdmx"})
	if err != nil || !strings.Contains(portalRead.Contents[0].Text, `"CDMX"`) {
		t.Fatalf("unexpected ReadResource portal/cdmx: err=%v res=%+v", err, portalRead)
	}
	dsRead, err := sess.ReadResource(ctx, &mcp.ReadResourceParams{URI: "mexico://conjunto/datamx/aire-p1"})
	if err != nil || !strings.Contains(dsRead.Contents[0].Text, `"Aire P1"`) {
		t.Fatalf("unexpected ReadResource conjunto: err=%v res=%+v", err, dsRead)
	}
	if _, err := sess.ReadResource(ctx, &mcp.ReadResourceParams{URI: "mexico://conjunto/datamx/no-existe"}); err == nil {
		t.Fatal("expected not-found error reading nonexistent dataset resource")
	}
	if _, err := sess.ReadResource(ctx, &mcp.ReadResourceParams{URI: "mexico://portal/desconocido"}); err == nil {
		t.Fatal("expected not-found error reading unknown portal resource")
	}

	// 3. Prompts & Completions.
	promptsList, err := sess.ListPrompts(ctx, nil)
	if err != nil || len(promptsList.Prompts) != 3 {
		t.Fatalf("unexpected ListPrompts: err=%v list=%+v", err, promptsList)
	}
	promptRes, err := sess.GetPrompt(ctx, &mcp.GetPromptParams{
		Name:      "explorar_tema_datos_abiertos",
		Arguments: map[string]string{"tema": "calidad del aire", "portal": "cdmx", "formato": "json"},
	})
	if err != nil || len(promptRes.Messages) != 1 {
		t.Fatalf("unexpected GetPrompt explorar_tema_datos_abiertos: err=%v res=%+v", err, promptRes)
	}
	auditPrompt, err := sess.GetPrompt(ctx, &mcp.GetPromptParams{
		Name:      "auditar_conjunto_datos",
		Arguments: map[string]string{"id": "aire-p1"},
	})
	if err != nil || len(auditPrompt.Messages) != 1 {
		t.Fatalf("unexpected GetPrompt auditar_conjunto_datos: err=%v res=%+v", err, auditPrompt)
	}

	compPortal, err := sess.Complete(ctx, &mcp.CompleteParams{
		Ref:      &mcp.CompleteReference{Type: "ref/prompt", Name: "explorar_tema_datos_abiertos"},
		Argument: mcp.CompleteParamsArgument{Name: "portal", Value: "cd"},
	})
	if err != nil || len(compPortal.Completion.Values) != 1 || compPortal.Completion.Values[0] != "cdmx" {
		t.Fatalf("unexpected portal completion: err=%v res=%+v", err, compPortal)
	}
	compFmt, err := sess.Complete(ctx, &mcp.CompleteParams{
		Ref:      &mcp.CompleteReference{Type: "ref/prompt", Name: "explorar_tema_datos_abiertos"},
		Argument: mcp.CompleteParamsArgument{Name: "formato", Value: "ma"},
	})
	if err != nil || len(compFmt.Completion.Values) != 1 || compFmt.Completion.Values[0] != "markdown" {
		t.Fatalf("unexpected formato completion: err=%v res=%+v", err, compFmt)
	}
	compUnknown, err := sess.Complete(ctx, &mcp.CompleteParams{
		Ref:      &mcp.CompleteReference{Type: "ref/prompt", Name: "explorar_tema_datos_abiertos"},
		Argument: mcp.CompleteParamsArgument{Name: "otro", Value: "x"},
	})
	if err != nil || len(compUnknown.Completion.Values) != 0 {
		t.Fatalf("expected empty completion for unknown arg, err=%v res=%+v", err, compUnknown)
	}

	// Foreign provider prompt/resource refs must return empty completions (multi-provider isolation).
	compForeignPrompt, err := provider.Complete(ctx, &mcp.CompleteRequest{
		Params: &mcp.CompleteParams{
			Ref:      &mcp.CompleteReference{Type: "ref/prompt", Name: "otro_proveedor_prompt"},
			Argument: mcp.CompleteParamsArgument{Name: "portal", Value: "cd"},
		},
	})
	if err != nil || len(compForeignPrompt.Completion.Values) != 0 {
		t.Fatalf("expected empty completion for foreign prompt ref, err=%v res=%+v", err, compForeignPrompt)
	}
	compForeignRes, err := provider.Complete(ctx, &mcp.CompleteRequest{
		Params: &mcp.CompleteParams{
			Ref:      &mcp.CompleteReference{Type: "ref/resource", URI: "mexico://inegi/{id}"},
			Argument: mcp.CompleteParamsArgument{Name: "formato", Value: "to"},
		},
	})
	if err != nil || len(compForeignRes.Completion.Values) != 0 {
		t.Fatalf("expected empty completion for foreign resource ref, err=%v res=%+v", err, compForeignRes)
	}

	// Verify ResourceCacheTTLMs policy owned by CKAN provider.
	if ttl, ok := provider.ResourceCacheTTLMs("mexico://conjunto/datamx/aire-p1"); !ok || ttl != ckanDatasetResourceCacheTTLMs {
		t.Fatalf("expected dataset cache TTL %d, got (%d, %v)", ckanDatasetResourceCacheTTLMs, ttl, ok)
	}
	if ttl, ok := provider.ResourceCacheTTLMs(PortalsCatalogResourceURI); !ok || ttl != ckanStaticResourceCacheTTLMs {
		t.Fatalf("expected static catalog cache TTL %d, got (%d, %v)", ckanStaticResourceCacheTTLMs, ttl, ok)
	}
	if ttl, ok := provider.ResourceCacheTTLMs("mexico://inegi/indicador"); ok || ttl != 0 {
		t.Fatalf("expected unmatched foreign URI to return (0, false), got (%d, %v)", ttl, ok)
	}
}

func TestExtractPackagePublisher_DCATFallback(t *testing.T) {
	tests := []struct {
		name      string
		pkg       ckanPackage
		wantOrgID string
		wantOrg   string
	}{
		{
			name: "organization takes precedence over extras and author",
			pkg: ckanPackage{
				Organization: &ckanOrganization{Name: "inecc", Title: "INECC Oficial"},
				Author:       "Autor",
				Extras:       []ckanExtra{{Key: "dcat_publisher_name", Value: "Otro"}},
			},
			wantOrgID: "inecc",
			wantOrg:   "INECC Oficial",
		},
		{
			name: "dcat_publisher_name fallback when organization is nil",
			pkg: ckanPackage{
				Extras: []ckanExtra{
					{Key: "theme", Value: "Energía Y Medio Ambiente"},
					{Key: "dcat_publisher_name", Value: "INECC"},
				},
			},
			wantOrgID: "",
			wantOrg:   "INECC",
		},
		{
			name: "ignores JSON blob extra and falls back to author",
			pkg: ckanPackage{
				Author: "SEMARNAT",
				Extras: []ckanExtra{
					{Key: "dcat_publisher_name", Value: `{"nested":"json"}`},
				},
			},
			wantOrgID: "",
			wantOrg:   "SEMARNAT",
		},
		{
			name: "falls back to maintainer when author empty",
			pkg: ckanPackage{
				Maintainer: "Dirección de Calidad del Aire",
			},
			wantOrgID: "",
			wantOrg:   "Dirección de Calidad del Aire",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotID, gotOrg := extractPackagePublisher(tc.pkg)
			if gotID != tc.wantOrgID || gotOrg != tc.wantOrg {
				t.Fatalf("extractPackagePublisher() = (%q, %q), want (%q, %q)", gotID, gotOrg, tc.wantOrgID, tc.wantOrg)
			}
		})
	}
}

func TestFormatHTTPError_TLSCertError(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{name: "unknown authority", err: fmt.Errorf("wrap: %w", x509.UnknownAuthorityError{})},
		{name: "expired cert", err: fmt.Errorf("wrap: %w", x509.CertificateInvalidError{Reason: x509.Expired})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msg := formatHTTPError("leer el recurso CSV", tc.err)
			if !strings.Contains(msg, "certificado TLS") {
				t.Fatalf("expected TLS diagnostic message, got %q", msg)
			}
		})
	}
}

func TestNormalizeResourceURL_RewritesBetaINEGI(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "http www.beta.inegi.org.mx rewritten to https www.inegi.org.mx",
			in:   "http://www.beta.inegi.org.mx/contenidos/proyectos/registros/economicas/finanzas/datosabiertos/efipem_municipal_csv.zip",
			want: "https://www.inegi.org.mx/contenidos/proyectos/registros/economicas/finanzas/datosabiertos/efipem_municipal_csv.zip",
		},
		{
			name: "bare beta.inegi.org.mx with query preserved",
			in:   "http://beta.inegi.org.mx/contenidos/datos.csv?v=1",
			want: "https://www.inegi.org.mx/contenidos/datos.csv?v=1",
		},
		{
			name: "standard URL untouched",
			in:   "https://datamx.io/dataset/1/archivo.csv",
			want: "https://datamx.io/dataset/1/archivo.csv",
		},
		{
			name: "invalid scheme rejected",
			in:   "ftp://www.beta.inegi.org.mx/efipem.zip",
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeResourceURL(tc.in); got != tc.want {
				t.Fatalf("normalizeResourceURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestPortalCircuitBreaker_FederatedFastSkipAndSelfHealing(t *testing.T) {
	var okHits, flakyHits atomic.Int32
	var flakyHealthy atomic.Bool

	okSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		okHits.Add(1)
		switch {
		case strings.Contains(r.URL.Path, "package_search"):
			_, _ = w.Write([]byte(`{"success":true,"result":{"count":1,"results":[{"id":"ds-ok","name":"ds-ok","title":"OK Dataset","resources":[]}]}}`))
		case strings.Contains(r.URL.Path, "package_show"):
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"ds-ok","name":"ds-ok","title":"OK Dataset","resources":[]}}`))
		}
	})
	flakySrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "package_show") {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(500 * time.Millisecond):
			}
		}
		flakyHits.Add(1)
		if !flakyHealthy.Load() {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("upstream down"))
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"result":{"count":2,"results":[{"id":"ds-qroo","name":"ds-qroo","title":"QRoo Dataset","resources":[]}]}}`))
	})

	portals := []CKANPortal{
		{ID: "datamx", Nombre: "Datamx", BaseURL: okSrv.URL},
		{ID: "qroo", Nombre: "Quintana Roo", BaseURL: flakySrv.URL},
	}
	hc := client.New(client.Options{
		Timeout:                  time.Second,
		MaxAttempts:              1,
		CacheDisabled:            true,
		AllowPrivatePreviewHosts: true,
	})
	provider := NewCKANProvider(hc, portals, CKANOptions{
		DefaultFormat:          format.FormatJSON,
		FederatedTimeout:       2 * time.Second,
		PortalFailureThreshold: 2,
		PortalCooldown:         time.Minute,
	})

	now := time.Date(2026, 12, 28, 17, 0, 0, 0, time.UTC)
	provider.breaker.mu.Lock()
	provider.breaker.now = func() time.Time { return now }
	provider.breaker.mu.Unlock()

	// 1. Winner cancellation in resolveAcrossPortals must NOT count as a portal outage.
	getRes := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "ds-ok"})
	if getRes.IsError {
		t.Fatalf("expected handleGetDataset to succeed on datamx, got: %s", firstText(t, getRes))
	}

	// 2. Two consecutive 502 failures on qroo trip its circuit breaker into 60s cooldown.
	for i := range 2 {
		res := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Consulta: "salud"})
		if res.IsError {
			t.Fatalf("call %d: expected federated partial success, got: %s", i+1, firstText(t, res))
		}
	}
	hitsBeforeCooldown := flakyHits.Load()
	if hitsBeforeCooldown != 2 {
		t.Fatalf("expected 2 upstream hits to trip breaker, got %d", hitsBeforeCooldown)
	}

	// 3. Third federated search while in cooldown must fast-skip qroo with 0 new upstream hits.
	res3 := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Consulta: "salud"})
	if res3.IsError {
		t.Fatalf("call 3: expected federated partial success during cooldown, got: %s", firstText(t, res3))
	}
	if flakyHits.Load() != hitsBeforeCooldown {
		t.Fatalf("expected qroo to be fast-skipped during cooldown (hits=%d, want %d)", flakyHits.Load(), hitsBeforeCooldown)
	}
	var out3 SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, res3)), &out3); err != nil {
		t.Fatalf("unmarshal call 3: %v", err)
	}
	if out3.PortalesExitosos != 1 || len(out3.ErroresPortales) != 1 || out3.ErroresPortales[0].Portal != "qroo" {
		t.Fatalf("expected qroo cooldown reported in errores_portales, got: %+v", out3)
	}

	// 4. After cooldown expires and qroo recovers, half-open probe succeeds and closes the circuit.
	flakyHealthy.Store(true)
	provider.breaker.mu.Lock()
	now = now.Add(61 * time.Second)
	provider.breaker.mu.Unlock()

	res4 := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Consulta: "salud"})
	if res4.IsError {
		t.Fatalf("call 4: expected self-healed federated search, got: %s", firstText(t, res4))
	}
	var out4 SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, res4)), &out4); err != nil {
		t.Fatalf("unmarshal call 4: %v", err)
	}
	if out4.PortalesExitosos != 2 || len(out4.ErroresPortales) != 0 {
		t.Fatalf("expected both portals healthy after half-open recovery, got: %+v", out4)
	}
}

func TestFetchAndParseTabularFile_ThirdPartyLinkRotVsAffiliatedAndDumpFallback(t *testing.T) {
	t.Run("isPortalAffiliatedResourceURL classification", func(t *testing.T) {
		datamx := CKANPortal{ID: "datamx", BaseURL: "https://datamx.io"}
		datosGob := CKANPortal{ID: "datos_gob_mx", BaseURL: "https://www.datos.gob.mx"}

		if !isPortalAffiliatedResourceURL(datamx, "https://storage.datamx.io/file.csv") {
			t.Fatal("expected storage.datamx.io to be affiliated with datamx")
		}
		if isPortalAffiliatedResourceURL(datamx, "http://www.conapo.gob.mx/work/marginacion.csv") {
			t.Fatal("expected www.conapo.gob.mx to be unaffiliated with datamx")
		}
		if !isPortalAffiliatedResourceURL(datosGob, "https://repodatos.atdt.gob.mx/s_salud/datos.csv") {
			t.Fatal("expected repodatos.atdt.gob.mx to be affiliated with datos_gob_mx")
		}
		if isPortalAffiliatedResourceURL(datosGob, "http://www.conapo.gob.mx/work/marginacion.csv") {
			t.Fatal("expected www.conapo.gob.mx to be unaffiliated with datos_gob_mx")
		}
	})

	t.Run("formatHTTPError DNS NXDOMAIN diagnostic", func(t *testing.T) {
		dnsErr := &net.DNSError{Err: "no such host", Name: "legacy.invalid", IsNotFound: true}
		msg := formatHTTPError("leer el recurso ZIP", fmt.Errorf("preview: %w", dnsErr))
		if !strings.Contains(msg, "DNS") {
			t.Fatalf("expected DNS diagnostic in Spanish message, got %q", msg)
		}
	})

	t.Run("unaffiliated third-party link rot suppresses Sentry and names external host", func(t *testing.T) {
		tr := initTestSentry(t)

		// Portal runs on 127.0.0.1 while resource points to "localhost" (different hostname string -> unaffiliated) returning 502.
		var portalURL string
		srv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "resource_show") {
				u, _ := url.Parse(portalURL)
				extURL := "http://localhost:" + u.Port() + "/broken.csv"
				_, _ = fmt.Fprintf(w, `{"success":true,"result":{"id":"res-ext","name":"Marginacion","format":"CSV","datastore_active":false,"url":%q}}`, extURL)
				return
			}
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("bad gateway"))
		})
		portalURL = srv.URL

		hc := client.New(client.Options{Timeout: time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
		provider := NewCKANProvider(hc, []CKANPortal{{ID: "datamx", Nombre: "Datamx", BaseURL: portalURL}}, CKANOptions{DefaultFormat: format.FormatTOON})

		res := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "res-ext"})
		if !res.IsError {
			t.Fatalf("expected tool error on broken external CSV, got: %s", firstText(t, res))
		}
		errText := firstText(t, res)
		if !strings.Contains(errText, "servidor externo localhost") || !strings.Contains(errText, "portal datamx está activo") {
			t.Fatalf("expected external host attribution in Spanish error, got %q", errText)
		}
		if tr.count() != 0 {
			t.Fatalf("expected 0 Sentry events for unaffiliated third-party link rot, got %d", tr.count())
		}
	})

	t.Run("CKAN datastore dump fallback recovers on 502 when datastore_active is true", func(t *testing.T) {
		tr := initTestSentry(t)
		var portalURL string
		srv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.Contains(r.URL.Path, "/datastore/dump/res-dump"):
				w.Header().Set("Content-Type", "text/csv; charset=utf-8")
				_, _ = w.Write([]byte("entidad,total\nPuebla,42\n"))
			default:
				w.WriteHeader(http.StatusBadGateway)
			}
		})
		portalURL = srv.URL

		hc := client.New(client.Options{Timeout: time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
		portal := CKANPortal{ID: "datos_gob_mx", Nombre: "datos.gob.mx", Plataforma: PlatformCKAN, BaseURL: portalURL}
		provider := NewCKANProvider(hc, []CKANPortal{portal}, CKANOptions{DefaultFormat: format.FormatTOON})

		parsed, errMsg := provider.fetchAndParseTabularFile(context.Background(), portal, ckanResource{
			ID:              "res-dump",
			Format:          "CSV",
			DatastoreActive: true,
			URL:             portalURL + "/broken-direct.csv",
		}, "CSV", 10)
		if errMsg != "" {
			t.Fatalf("expected datastore dump fallback recovery, got error: %s", errMsg)
		}
		if len(parsed.Rows) != 1 || parsed.Rows[0][0] != "Puebla" {
			t.Fatalf("unexpected rows from datastore dump fallback: %+v", parsed)
		}
		if tr.count() != 0 {
			t.Fatalf("expected 0 Sentry events after successful dump recovery, got %d", tr.count())
		}
	})
}

func TestCheckHealth_ParallelFallbackDoesNotExhaustBudget(t *testing.T) {
	var primaryStall atomic.Bool
	var fallbackHits atomic.Int32

	primarySrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		if primaryStall.Load() {
			select {
			case <-time.After(1 * time.Second):
				_, _ = w.Write([]byte(`{"success":true,"result":{}}`))
			case <-r.Context().Done():
			}
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"result":{"ckan_version":"2.10"}}`))
	})
	fastFallback := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		fallbackHits.Add(1)
		_, _ = w.Write([]byte(`{"success":true,"result":{"ckan_version":"2.10"}}`))
	})

	portals := []CKANPortal{
		{ID: "datamx", Nombre: "Datamx", BaseURL: primarySrv.URL},
		{ID: "datos_gob_mx", Nombre: "datos.gob.mx", BaseURL: fastFallback.URL},
	}
	hc := client.New(client.Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		AllowPrivatePreviewHosts: true,
	})
	provider := NewCKANProvider(hc, portals, CKANOptions{DefaultFormat: format.FormatJSON})

	// 1. Healthy fast primary must NOT fan out unnecessary probe traffic to fallbacks.
	if err := provider.CheckHealth(context.Background()); err != nil {
		t.Fatalf("expected healthy primary CheckHealth to succeed, got: %v", err)
	}
	if got := fallbackHits.Load(); got != 0 {
		t.Fatalf("expected 0 fallback probes when primary responds fast, got %d", got)
	}

	// 2. Stalled primary triggers hedged fallback probe well before readiness deadline expires.
	primaryStall.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()

	start := time.Now()
	if err := provider.CheckHealth(ctx); err != nil {
		t.Fatalf("expected CheckHealth to succeed via hedged parallel fallback, got: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("CheckHealth took %v; expected hedged fallback (<200ms)", elapsed)
	}
	if got := fallbackHits.Load(); got != 1 {
		t.Fatalf("expected fallback portal to be probed once on primary stall, got %d", got)
	}
}
