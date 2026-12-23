package tools

import (
	"archive/zip"
	"bytes"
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

// buildTestXLSX constructs an in-memory .xlsx archive with sharedStrings.xml and sparse cell references.
func buildTestXLSX(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	writeMember := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip member %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write zip member %s: %v", name, err)
		}
	}

	writeMember("xl/workbook.xml", `<?xml version="1.0" encoding="UTF-8"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <sheets><sheet name="Presupuesto" sheetId="1" r:id="rId1"/></sheets>
</workbook>`)

	writeMember("xl/_rels/workbook.xml.rels", `<?xml version="1.0" encoding="UTF-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
</Relationships>`)

	writeMember("xl/sharedStrings.xml", `<?xml version="1.0" encoding="UTF-8"?>
<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" count="7" uniqueCount="7">
  <si><t>Entidad</t></si>
  <si><t>Monto</t></si>
  <si><t>Fecha</t></si>
  <si><t>Jalisco</t></si>
  <si><t>Nuevo León</t></si>
  <si><t>CDMX</t></si>
  <si><t>Puebla</t></si>
</sst>`)

	// Row 2 has all 3 columns; Row 3 omits B3 (null Monto) and uses sparse cell reference C3!
	writeMember("xl/worksheets/sheet1.xml", `<?xml version="1.0" encoding="UTF-8"?>
<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
  <sheetData>
    <row r="1">
      <c r="A1" t="s"><v>0</v></c>
      <c r="B1" t="s"><v>1</v></c>
      <c r="C1" t="s"><v>2</v></c>
    </row>
    <row r="2">
      <c r="A2" t="s"><v>3</v></c>
      <c r="B2"><v>150.5</v></c>
      <c r="C2" t="inlineStr"><is><t>2026-01-15</t></is></c>
    </row>
    <row r="3">
      <c r="A3" t="s"><v>4</v></c>
      <c r="C3" t="inlineStr"><is><t>2026-03-20</t></is></c>
    </row>
    <row r="4">
      <c r="A4" t="s"><v>3</v></c>
      <c r="B4"><v>49.5</v></c>
      <c r="C4" t="inlineStr"><is><t>2026-02-10</t></is></c>
    </row>
  </sheetData>
</worksheet>`)

	if err := zw.Close(); err != nil {
		t.Fatalf("close xlsx zip: %v", err)
	}
	return buf.Bytes()
}

// buildTestZIPWithCSV packs a Windows-1252 CSV inside a .zip archive.
func buildTestZIPWithCSV(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("datos/poblacion_2026.csv")
	if err != nil {
		t.Fatalf("create csv in zip: %v", err)
	}
	// Windows-1252 bytes: "Población,Región\n1200,México\n800,Yucatán\n"
	// ó = 0xF3, é = 0xE9, á = 0xE1
	win1252 := []byte("Poblaci\xf3n,Regi\xf3n\n1200,M\xe9xico\n800,Yucat\xe1n\n")
	if _, err := w.Write(win1252); err != nil {
		t.Fatalf("write win1252 csv: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func TestXLSXZIPWin1252LongColumnsAnd409Extraction(t *testing.T) {
	xlsxBytes := buildTestXLSX(t)
	zipBytes := buildTestZIPWithCSV(t)
	longCol := strings.Repeat("columna_presupuestaria_muy_larga_", 3) // > 80 runes
	spacedCol := "Monto   Asignado\t2026"

	var baseURL string
	provider, ts := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/3/action/resource_show":
			id := r.URL.Query().Get("id")
			w.Header().Set("Content-Type", "application/json")
			switch id {
			case "res_xlsx":
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"res_xlsx","name":"Presupuesto.xlsx","format":"XLSX","url":"` + baseURL + `/files/p.xlsx"}}`))
			case "res_zip":
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"res_zip","name":"Poblacion.zip","format":"ZIP","url":"` + baseURL + `/files/p.zip"}}`))
			case "res_longcols":
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"res_longcols","name":"Largo","format":"CSV","datastore_active":true,"url":"` + baseURL + `/files/largo.csv"}}`))
			case "res_fallback":
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"res_fallback","name":"Fallback","format":"JSON","datastore_active":true,"url":"` + baseURL + `/files/wrapped.json"}}`))
			case "res_409":
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"res_409","name":"Roto","format":"BIN","datastore_active":true}}`))
			case "res_bigcsv":
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"res_bigcsv","name":"Grande.csv","format":"CSV","url":"` + baseURL + `/files/big.csv"}}`))
			}
		case "/api/3/action/datastore_search":
			id := r.URL.Query().Get("resource_id")
			w.Header().Set("Content-Type", "application/json")
			switch id {
			case "res_longcols":
				_, _ = w.Write([]byte(`{"success":true,"result":{"total":1,"fields":[{"id":"_id"},{"id":"` + longCol + `"},{"id":"` + strings.ReplaceAll(spacedCol, "\t", `\t`) + `"}],"records":[{"_id":1,"` + longCol + `":"VALOR_LARGO_OK","` + strings.ReplaceAll(spacedCol, "\t", `\t`) + `":"999.50"}]}}`))
			case "res_fallback":
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"success":false,"error":{"message":"Not found: Resource was not found in DataStore"}}`))
			case "res_409":
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"success":false,"error":{"__type":"Search Query Error","query":["Filtro inválido en columna"]}}`))
			}
		case "/files/p.xlsx":
			w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
			_, _ = w.Write(xlsxBytes)
		case "/files/p.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(zipBytes)
		case "/files/wrapped.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"records":[{"clave":"MX-01","valor":42}]}`))
		case "/files/big.csv":
			w.Header().Set("Content-Type", "text/csv")
			var b strings.Builder
			b.WriteString("id,relleno\n")
			for range 6000 {
				b.WriteString("1," + strings.Repeat("x", 60) + "\n")
			}
			_, _ = w.Write([]byte(b.String()))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}, format.FormatJSON)
	baseURL = ts.URL

	// 1. XLSX preview aligns sparse cell C3 ("2026-03-20") into column index 2 leaving Monto empty.
	xlsxRes := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "datamx:res_xlsx", Formato: "json"})
	if xlsxRes.IsError {
		t.Fatalf("XLSX preview failed: %s", firstText(t, xlsxRes))
	}
	var xlsxOut PreviewResourceOutput
	if err := json.Unmarshal([]byte(firstText(t, xlsxRes)), &xlsxOut); err != nil {
		t.Fatalf("unmarshal xlsx preview: %v", err)
	}
	if len(xlsxOut.Filas) != 3 || xlsxOut.Filas[1][0] != "Nuevo León" || xlsxOut.Filas[1][1] != "" || xlsxOut.Filas[1][2] != "2026-03-20" {
		t.Fatalf("expected sparse XLSX row aligned properly, got %+v", xlsxOut.Filas)
	}

	// 2. ZIP with Windows-1252 CSV transcodes accents cleanly to UTF-8.
	zipRes := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "res_zip", Formato: "json"})
	if zipRes.IsError {
		t.Fatalf("ZIP preview failed: %s", firstText(t, zipRes))
	}
	var zipOut PreviewResourceOutput
	if err := json.Unmarshal([]byte(firstText(t, zipRes)), &zipOut); err != nil {
		t.Fatalf("unmarshal zip preview: %v", err)
	}
	if zipOut.Columnas[0] != "Población" || zipOut.Filas[0][1] != "México" || zipOut.Filas[1][1] != "Yucatán" {
		t.Fatalf("expected Windows-1252 transcoded to UTF-8 in ZIP CSV, got cols=%v rows=%v", zipOut.Columnas, zipOut.Filas)
	}

	// 3. Long (>80 rune) & whitespace-heavy DataStore column names preserve their cell values!
	longRes := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "res_longcols", Formato: "json"})
	if longRes.IsError {
		t.Fatalf("long column preview failed: %s", firstText(t, longRes))
	}
	var longOut PreviewResourceOutput
	_ = json.Unmarshal([]byte(firstText(t, longRes)), &longOut)
	if len(longOut.Filas) != 1 || longOut.Filas[0][0] != "VALOR_LARGO_OK" || longOut.Filas[0][1] != "999.50" {
		t.Fatalf("expected long/whitespace columns to preserve cell values, got %+v", longOut)
	}

	// 4. DataStore 404 falls back to direct JSON wrapper {"records":[...]}.
	fbRes := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "res_fallback", Formato: "json"})
	if fbRes.IsError {
		t.Fatalf("DataStore->JSON fallback failed: %s", firstText(t, fbRes))
	}
	var fbOut PreviewResourceOutput
	_ = json.Unmarshal([]byte(firstText(t, fbRes)), &fbOut)
	if len(fbOut.Filas) != 1 || fbOut.Filas[0][0] != "MX-01" {
		t.Fatalf("unexpected fallback rows: %+v", fbOut)
	}

	// 5. CKAN 409 JSON error envelope extracts helpful message when no URL fallback exists.
	err409 := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "res_409"})
	if !err409.IsError || !strings.Contains(firstText(t, err409), "Filtro inválido en columna") {
		t.Fatalf("expected extracted CKAN 409 error message, got %s", firstText(t, err409))
	}

	// 6. Truncated >256 KiB CSV stops setting hay_mas=true once offset reaches end of parsed prefix.
	bigEnd := provider.handlePreviewResource(context.Background(), PreviewResourceInput{
		RecursoID: "res_bigcsv",
		Inicio:    intRef(9999),
		Formato:   "json",
	})
	if bigEnd.IsError {
		t.Fatalf("big CSV high offset failed: %s", firstText(t, bigEnd))
	}
	var bigOut PreviewResourceOutput
	_ = json.Unmarshal([]byte(firstText(t, bigEnd)), &bigOut)
	if bigOut.HayMas || bigOut.SiguienteInicio != nil {
		t.Fatalf("expected HayMas=false past 256 KiB prefix window to prevent infinite loop, got %+v", bigOut)
	}
}

func TestListOrganizationsQueryResourceAndSummarizeResource(t *testing.T) {
	xlsxBytes := buildTestXLSX(t)
	var gotDSFilters, gotDSFields, gotDSSort string
	var baseURL string

	provider, ts := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/3/action/organization_list":
			_, _ = w.Write([]byte(`{
				"success": true,
				"result": [
					{"name":"salud","title":"Secretaría de Salud","description":"Datos epidemiológicos","package_count":15},
					{"name":"semovi","title":"SEMOVI","description":"Movilidad urbana","package_count":40}
				]
			}`))
		case "/api/3/action/resource_show":
			switch r.URL.Query().Get("id") {
			case "res_ds":
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"res_ds","name":"Egresos","format":"CSV","datastore_active":true,"url":"` + baseURL + `/files/p.xlsx"}}`))
			case "res_xlsx":
				_, _ = w.Write([]byte(`{"success":true,"result":{"id":"res_xlsx","name":"Presupuesto.xlsx","format":"XLSX","url":"` + baseURL + `/files/p.xlsx"}}`))
			}
		case "/api/3/action/datastore_search":
			q := r.URL.Query()
			gotDSFilters = q.Get("filters")
			gotDSFields = q.Get("fields")
			gotDSSort = q.Get("sort")
			_, _ = w.Write([]byte(`{
				"success": true,
				"result": {
					"total": 2,
					"fields": [{"id":"entidad"},{"id":"monto"}],
					"records": [
						{"entidad":"Jalisco","monto":150.5},
						{"entidad":"Jalisco","monto":150.5}
					]
				}
			}`))
		case "/files/p.xlsx":
			w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
			_, _ = w.Write(xlsxBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}, format.FormatTOON)
	baseURL = ts.URL

	// 1. listar_organizaciones sorts by package_count desc and filters by busqueda across all 3 formats.
	orgsJSON := provider.handleListOrganizations(context.Background(), ListOrganizationsInput{Formato: "json"})
	if orgsJSON.IsError {
		t.Fatalf("listar_organizaciones failed: %s", firstText(t, orgsJSON))
	}
	var orgsOut ListOrganizationsOutput
	if err := json.Unmarshal([]byte(firstText(t, orgsJSON)), &orgsOut); err != nil {
		t.Fatalf("unmarshal orgs: %v", err)
	}
	if orgsOut.Total != 2 || orgsOut.Organizaciones[0].ID != "semovi" || orgsOut.Organizaciones[0].NumConjuntos != 40 {
		t.Fatalf("expected semovi (40) sorted first, got %+v", orgsOut)
	}
	orgsFiltered := provider.handleListOrganizations(context.Background(), ListOrganizationsInput{
		Busqueda: "epidemiologicos", // accent-insensitive match against "epidemiológicos"
		Formato:  "markdown",
	})
	if orgsFiltered.IsError || !strings.Contains(firstText(t, orgsFiltered), "| salud |") {
		t.Fatalf("expected accent-insensitive org filter in Markdown, got %s", firstText(t, orgsFiltered))
	}
	orgsTOON := provider.handleListOrganizations(context.Background(), ListOrganizationsInput{Formato: "toon"})
	if orgsTOON.IsError || !strings.Contains(firstText(t, orgsTOON), "organizaciones[2]{id,titulo,num_conjuntos,descripcion}:") {
		t.Fatalf("unexpected orgs TOON: %s", firstText(t, orgsTOON))
	}

	// 2. consultar_datos on DataStore with safe columns + distintos=true.
	qDS := provider.handleQueryResource(context.Background(), QueryResourceInput{
		RecursoID: "datamx:res_ds",
		Filtros:   map[string]string{"entidad": "Jalisco"},
		Campos:    []string{"entidad", "monto"},
		Orden:     "monto desc",
		Distintos: true,
		Formato:   "json",
	})
	if qDS.IsError {
		t.Fatalf("consultar_datos DataStore failed: %s", firstText(t, qDS))
	}
	if gotDSFilters != `{"entidad":"Jalisco"}` || gotDSFields != "entidad,monto" || gotDSSort != "monto desc" {
		t.Fatalf("unexpected DataStore query params: filters=%q fields=%q sort=%q", gotDSFilters, gotDSFields, gotDSSort)
	}
	var qDSOut QueryResourceOutput
	_ = json.Unmarshal([]byte(firstText(t, qDS)), &qDSOut)
	if qDSOut.Mostradas != 1 {
		t.Fatalf("expected Distintos=true to deduplicate identical rows to 1, got %+v", qDSOut)
	}

	// 3. consultar_datos with SQL-unsafe column key in Filtros bypasses DataStore SQL params and uses direct file safely!
	gotDSFilters = ""
	qUnsafe := provider.handleQueryResource(context.Background(), QueryResourceInput{
		RecursoID: "res_ds",
		Filtros:   map[string]string{"entidad); DROP TABLE x;--": "Jalisco"},
	})
	if !qUnsafe.IsError || gotDSFilters != "" {
		t.Fatalf("expected unsafe SQL column never sent to DataStore and rejected as unknown column in file, got filters=%q res=%s", gotDSFilters, firstText(t, qUnsafe))
	}

	// 4. consultar_datos on direct XLSX: filter Entidad=Jalisco, project Monto+Fecha, sort Monto asc.
	qXLSX := provider.handleQueryResource(context.Background(), QueryResourceInput{
		RecursoID: "res_xlsx",
		Filtros:   map[string]string{"entidad": "jalisco"},
		Campos:    []string{"Monto", "Fecha"},
		Orden:     "Monto asc",
		Formato:   "json",
	})
	if qXLSX.IsError {
		t.Fatalf("consultar_datos XLSX failed: %s", firstText(t, qXLSX))
	}
	var qXLSXOut QueryResourceOutput
	_ = json.Unmarshal([]byte(firstText(t, qXLSX)), &qXLSXOut)
	if len(qXLSXOut.Filas) != 2 || qXLSXOut.Filas[0][0] != "49.5" || qXLSXOut.Filas[1][0] != "150.5" {
		t.Fatalf("expected numeric ascending sort [49.5, 150.5] on XLSX query, got %+v", qXLSXOut.Filas)
	}
	// Also render TOON and Markdown for consultar_datos.
	for _, fmtName := range []string{"toon", "markdown"} {
		r := provider.handleQueryResource(context.Background(), QueryResourceInput{RecursoID: "res_xlsx", Formato: fmtName})
		if r.IsError {
			t.Fatalf("consultar_datos %s failed: %s", fmtName, firstText(t, r))
		}
	}

	// 5. resumir_recurso computes types, nulls, min/max/mean, and top frequent values across TOON/JSON/Markdown.
	sumJSON := provider.handleSummarizeResource(context.Background(), SummarizeResourceInput{
		RecursoID: "res_xlsx",
		Formato:   "json",
	})
	if sumJSON.IsError {
		t.Fatalf("resumir_recurso failed: %s", firstText(t, sumJSON))
	}
	var sumOut SummarizeResourceOutput
	if err := json.Unmarshal([]byte(firstText(t, sumJSON)), &sumOut); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if sumOut.FilasAnalizadas != 3 || len(sumOut.Perfiles) != 3 {
		t.Fatalf("unexpected summary counts: %+v", sumOut)
	}
	// Perfiles: [0]=Entidad (texto), [1]=Monto (numero: 150.5 & 49.5, 1 null, mean 100), [2]=Fecha (fecha: 2026-01-15..2026-03-20)
	if sumOut.Perfiles[1].Tipo != "numero" || sumOut.Perfiles[1].Nulos != 1 || sumOut.Perfiles[1].Minimo != "49.5" || sumOut.Perfiles[1].Maximo != "150.5" || sumOut.Perfiles[1].Promedio != "100" {
		t.Fatalf("unexpected numeric profile for Monto: %+v", sumOut.Perfiles[1])
	}
	if sumOut.Perfiles[2].Tipo != "fecha" || sumOut.Perfiles[2].Minimo != "2026-01-15" || sumOut.Perfiles[2].Maximo != "2026-03-20" {
		t.Fatalf("unexpected date profile for Fecha: %+v", sumOut.Perfiles[2])
	}
	for _, fmtName := range []string{"toon", "markdown"} {
		r := provider.handleSummarizeResource(context.Background(), SummarizeResourceInput{RecursoID: "res_xlsx", Formato: fmtName})
		if r.IsError {
			t.Fatalf("resumir_recurso %s failed: %s", fmtName, firstText(t, r))
		}
	}
}

func TestFederatedCursorKWaySortFiltersFacetsHealthFallbackAndPrompts(t *testing.T) {
	// Portal 1 (federal) fails status_show (503) so CheckHealth must fall back to Portal 2 (estatal)!
	p1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "status_show") {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		start := r.URL.Query().Get("start")
		if start == "1" {
			_, _ = w.Write([]byte(`{"success":true,"result":{"count":2,"results":[{"id":"p1-old","name":"p1-old","title":"P1 Antiguo","metadata_modified":"2025-05-01T00:00:00","organization":{"name":"imss","title":"IMSS"},"tags":[{"name":"salud"}],"resources":[{"id":"r1","format":"CSV"}]}]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"result":{"count":2,"results":[{"id":"p1-new","name":"p1-new","title":"P1 Reciente","metadata_modified":"2026-04-10T00:00:00","organization":{"name":"imss","title":"IMSS"},"tags":[{"name":"salud"}],"resources":[{"id":"r1","format":"CSV"}]}]}}`))
	}))
	defer p1.Close()

	p2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "status_show") {
			_, _ = w.Write([]byte(`{"success":true,"result":{"ckan_version":"2.10"}}`))
			return
		}
		start := r.URL.Query().Get("start")
		if start == "1" {
			_, _ = w.Write([]byte(`{"success":true,"result":{"count":2,"results":[{"id":"p2-old","name":"p2-old","title":"P2 Antiguo","metadata_modified":"2024-01-01T00:00:00","organization":{"name":"ssj","title":"Salud Jalisco"},"tags":[{"name":"salud"}],"resources":[{"id":"r2","format":"XLSX"}]}]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"result":{"count":2,"results":[{"id":"p2-mid","name":"p2-mid","title":"P2 Medio","metadata_modified":"2026-02-15T00:00:00","organization":{"name":"ssj","title":"Salud Jalisco"},"tags":[{"name":"salud"}],"resources":[{"id":"r2","format":"XLSX"}]}]}}`))
	}))
	defer p2.Close()

	hc := client.New(client.Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		AllowPrivatePreviewHosts: true,
	})
	provider := NewCKANProvider(hc, []CKANPortal{
		{ID: "imss", Nombre: "IMSS", BaseURL: p1.URL, Ambito: "Federal"},
		{ID: "jalisco", Nombre: "Jalisco", BaseURL: p2.URL, Ambito: "Estatal"},
	}, CKANOptions{DefaultFormat: format.FormatJSON})

	// 1. CheckHealth succeeds via secondary portal fallback when primary returns 503.
	if err := provider.CheckHealth(context.Background()); err != nil {
		t.Fatalf("expected CheckHealth multi-portal fallback to succeed, got %v", err)
	}

	// 2. Multi-word Spanish etiqueta/organizacion & path-traversal ID rejection & inicio > 10000 rejection.
	for _, badID := range []string{".", "..", "../secret"} {
		r := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: badID})
		if !r.IsError {
			t.Fatalf("expected traversal ID %q rejected", badID)
		}
	}
	tooDeep := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Inicio: intRef(10001)})
	if !tooDeep.IsError {
		t.Fatal("expected inicio > 10000 rejected")
	}

	// 3. Federated search with k-way sort (metadata_modified desc), incluir_facetas, and opaque cursor pagination!
	page1Res := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{
		Etiqueta:       "salud pública",
		Organizacion:   "Secretaría de Salud",
		Orden:          "metadata_modified desc",
		IncluirFacetas: true,
		Limite:         intRef(2),
		Formato:        "json",
	})
	if page1Res.IsError {
		t.Fatalf("federated page 1 failed: %s", firstText(t, page1Res))
	}
	var page1 SearchDatasetsOutput
	_ = json.Unmarshal([]byte(firstText(t, page1Res)), &page1)
	if len(page1.Conjuntos) != 2 || page1.Conjuntos[0].ID != "p1-new" || page1.Conjuntos[1].ID != "p2-mid" {
		t.Fatalf("expected k-way sorted page 1 [p1-new, p2-mid], got %+v", page1.Conjuntos)
	}
	if page1.SiguienteCursor == "" || page1.Facetas == nil || len(page1.Facetas.Formatos) == 0 {
		t.Fatalf("expected SiguienteCursor and Facetas on page 1, got cursor=%q facetas=%+v", page1.SiguienteCursor, page1.Facetas)
	}

	page2Res := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{
		Etiqueta:     "salud pública",
		Organizacion: "Secretaría de Salud",
		Orden:        "metadata_modified desc",
		Cursor:       page1.SiguienteCursor,
		Limite:       intRef(2),
		Formato:      "json",
	})
	if page2Res.IsError {
		t.Fatalf("federated page 2 via cursor failed: %s", firstText(t, page2Res))
	}
	var page2 SearchDatasetsOutput
	_ = json.Unmarshal([]byte(firstText(t, page2Res)), &page2)
	if len(page2.Conjuntos) != 2 || page2.Conjuntos[0].ID != "p1-old" || page2.Conjuntos[1].ID != "p2-old" {
		t.Fatalf("expected cursor page 2 [p1-old, p2-old], got %+v", page2.Conjuntos)
	}

	// 4. Filter by ambito=estatal, formato_recurso=XLSX, and modificado_desde.
	filteredRes := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{
		Ambito:          "estatal",
		FormatoRecurso:  "xlsx",
		ModificadoDesde: "2026-01-01",
		Formato:         "json",
	})
	if filteredRes.IsError {
		t.Fatalf("filtered search failed: %s", firstText(t, filteredRes))
	}
	var filteredOut SearchDatasetsOutput
	_ = json.Unmarshal([]byte(firstText(t, filteredRes)), &filteredOut)
	if len(filteredOut.Conjuntos) != 1 || filteredOut.Conjuntos[0].Portal != "jalisco" {
		t.Fatalf("expected only jalisco XLSX dataset >= 2026-01-01, got %+v", filteredOut.Conjuntos)
	}

	// 5. New prompt consultar_datos_cuantitativos and ambito completion.
	srv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ServerOptions{
		CompletionHandler: provider.Complete,
	})
	if err := provider.Register(srv); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	st, ct := mcp.NewInMemoryTransports()
	go func() { _ = srv.Run(ctx, st) }()
	cli := mcp.NewClient(&mcp.Implementation{Name: "c", Version: "1"}, nil)
	sess, err := cli.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer func() { _ = sess.Close() }()

	quantPrompt, err := sess.GetPrompt(ctx, &mcp.GetPromptParams{
		Name:      "consultar_datos_cuantitativos",
		Arguments: map[string]string{"pregunta": "egresos por estado", "ambito": "estatal"},
	})
	if err != nil || len(quantPrompt.Messages) != 1 || !strings.Contains(quantPrompt.Messages[0].Content.(*mcp.TextContent).Text, "resumir_recurso") {
		t.Fatalf("unexpected consultar_datos_cuantitativos prompt: err=%v res=%+v", err, quantPrompt)
	}

	compScope, err := sess.Complete(ctx, &mcp.CompleteParams{
		Ref:      &mcp.CompleteReference{Type: "ref/prompt", Name: "consultar_datos_cuantitativos"},
		Argument: mcp.CompleteParamsArgument{Name: "ambito", Value: "est"},
	})
	if err != nil || len(compScope.Completion.Values) != 1 || compScope.Completion.Values[0] != "estatal" {
		t.Fatalf("expected ambito completion 'estatal', got err=%v res=%+v", err, compScope)
	}
}
