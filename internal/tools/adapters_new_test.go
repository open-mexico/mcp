package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
)

func buildMinimalXLSXBytes(t *testing.T, headers []string, rows [][]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	writeEntry := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}

	writeEntry("[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
</Types>`)

	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	all := append([][]string{headers}, rows...)
	for rIdx, row := range all {
		sheet.WriteString(`<row r="` + jsonNumber(rIdx+1) + `">`)
		for _, cell := range row {
			sheet.WriteString(`<c t="inlineStr"><is><t>` + cell + `</t></is></c>`)
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)
	writeEntry("xl/worksheets/sheet1.xml", sheet.String())

	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func jsonNumber(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestCKANDatastoreDumpFallbackWhenRawResourceReturns403(t *testing.T) {
	t.Parallel()

	var srvURL string
	srv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/3/action/resource_show":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true,"result":{"id":"res-atdt-1","name":"Sitios contaminados","format":"CSV","datastore_active":true,"url":"` + srvURL + `/blocked/raw.csv"}}`))
		case "/blocked/raw.csv":
			http.Error(w, "Access Denied (WAF)", http.StatusForbidden)
		case "/datastore/dump/res-atdt-1":
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			_, _ = w.Write([]byte("_id,estado de origen,sitios\n1,Chiapas,12\n2,Oaxaca,8\n"))
		default:
			http.NotFound(w, r)
		}
	})
	defer srv.Close()
	srvURL = srv.URL

	hc := client.New(client.Options{AllowPrivatePreviewHosts: true})
	prov := NewCKANProvider(hc, []CKANPortal{
		{ID: "datos_gob_mx", Nombre: "datos.gob.mx", Plataforma: PlatformCKAN, Ambito: "federal", BaseURL: srv.URL},
	}, CKANOptions{DefaultFormat: format.FormatJSON})

	// Column filter with spaces ("estado de origen") bypasses safeDatastoreColumnRx SQL path
	// and exercises fetchAndParseTabularFile -> 403 -> /datastore/dump/{id} CSV recovery.
	qRes := prov.handleQueryResource(context.Background(), QueryResourceInput{
		RecursoID: "datos_gob_mx:res-atdt-1",
		Filtros:   map[string]string{"estado de origen": "Chiapas"},
		Formato:   "json",
	})
	if qRes.IsError {
		t.Fatalf("expected /datastore/dump fallback success after 403, got error: %s", firstText(t, qRes))
	}
	var out QueryResourceOutput
	if err := json.Unmarshal([]byte(firstText(t, qRes)), &out); err != nil {
		t.Fatalf("unmarshal query output: %v", err)
	}
	if out.Mostradas != 1 || len(out.Filas) != 1 {
		t.Fatalf("expected 1 filtered row from datastore dump fallback, got %+v", out)
	}
}

func TestArcGISHubAdapterEndToEnd(t *testing.T) {
	t.Parallel()

	var baseURL string
	srv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/search/v1/collections/dataset":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"dataset","type":"Collection"}`))
		case "/api/feed/dcat-us/1.1.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"dataset": [
					{
						"identifier": "https://www.arcgis.com/home/item.html?id=97b9fe3287164f5cbd5450ea487772dd&sublayer=0",
						"landingPage": "` + baseURL + `/datasets/97b9fe3287164f5cbd5450ea487772dd_0",
						"title": "Casos COVID-19 por Municipio\u200b",
						"description": "Seguimiento territorial epidemiológico.",
						"keyword": ["epidemiología", "salud"],
						"issued": "2020-04-06T00:58:40.000Z",
						"modified": "2025-11-10T12:00:00.000Z",
						"license": "<b>CC-BY 4.0</b><br/><a href='https://creativecommons.org'>Ver</a>",
						"publisher": {"name": "CIGA UNAM"},
						"distribution": [
							{
								"title": "ArcGIS GeoService",
								"format": "ArcGIS GeoServices REST API",
								"mediaType": "application/json",
								"accessURL": "` + baseURL + `/arcgis/rest/services/covid/FeatureServer"
							}
						]
					},
					{
						"identifier": "https://www.arcgis.com/home/item.html?id=1b83cde29a354f3d864afe07d22ef7a5",
						"landingPage": "` + baseURL + `/maps/1b83cde29a354f3d864afe07d22ef7a5",
						"title": "Mapa Base Regional",
						"description": "{{description}}",
						"keyword": "cartografia",
						"theme": "",
						"issued": "2021-01-01T00:00:00.000Z",
						"modified": "2021-06-01T00:00:00.000Z",
						"publisher": {"name": "CIGA UNAM"},
						"distribution": [
							{
								"title": "Web Page",
								"format": "Web Page",
								"mediaType": "text/html",
								"accessURL": "` + baseURL + `/maps/1b83cde29a354f3d864afe07d22ef7a5"
							}
						]
					}
				]
			}`))
		case "/api/download/v1/items/97b9fe3287164f5cbd5450ea487772dd/csv":
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			_, _ = w.Write([]byte("cve_ent,entidad,casos\n09,Ciudad de México,150\n14,Jalisco,95\n"))
		default:
			http.NotFound(w, r)
		}
	})
	defer srv.Close()
	baseURL = srv.URL

	hc := client.New(client.Options{CacheTTL: time.Minute, AllowPrivatePreviewHosts: true})
	prov := NewCKANProvider(hc, []CKANPortal{
		{ID: "ciga_unam", Nombre: "CIGA UNAM", Plataforma: PlatformArcGISHub, Ambito: "academico", Entidad: "UNAM", BaseURL: srv.URL},
	}, CKANOptions{DefaultFormat: format.FormatJSON})

	if err := prov.CheckHealth(context.Background()); err != nil {
		t.Fatalf("ArcGIS Hub CheckHealth failed: %v", err)
	}

	// 1. Search with CSV format filter + facets.
	sRes := prov.handleSearchDatasets(context.Background(), SearchDatasetsInput{
		Consulta:       "municipio",
		FormatoRecurso: "CSV",
		IncluirFacetas: true,
		Formato:        "json",
	})
	if sRes.IsError {
		t.Fatalf("ArcGIS Hub search failed: %s", firstText(t, sRes))
	}
	var sOut SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, sRes)), &sOut); err != nil {
		t.Fatalf("unmarshal search: %v", err)
	}
	if sOut.Total != 1 || sOut.Conjuntos[0].ID != "97b9fe3287164f5cbd5450ea487772dd_0" || strings.ContainsRune(sOut.Conjuntos[0].Titulo, '\u200b') {
		t.Fatalf("unexpected ArcGIS Hub search result: %+v", sOut)
	}

	// 2. Organizations.
	orgRes := prov.handleListOrganizations(context.Background(), ListOrganizationsInput{Portal: "ciga_unam", Formato: "json"})
	if orgRes.IsError {
		t.Fatalf("ArcGIS Hub list orgs failed: %s", firstText(t, orgRes))
	}
	var orgOut ListOrganizationsOutput
	_ = json.Unmarshal([]byte(firstText(t, orgRes)), &orgOut)
	if orgOut.Total != 1 || orgOut.Organizaciones[0].NumConjuntos != 2 {
		t.Fatalf("unexpected ArcGIS Hub orgs: %+v", orgOut)
	}

	// 3. Dataset detail verifies HTML-stripped license and synthesized CSV download resource.
	dRes := prov.handleGetDataset(context.Background(), GetDatasetInput{ID: "97b9fe3287164f5cbd5450ea487772dd_0", Formato: "json"})
	if dRes.IsError {
		t.Fatalf("ArcGIS Hub get dataset failed: %s", firstText(t, dRes))
	}
	var dOut DatasetDetailOutput
	_ = json.Unmarshal([]byte(firstText(t, dRes)), &dOut)
	if strings.Contains(dOut.Licencia, "<b>") {
		t.Fatalf("expected HTML tags stripped from license, got %q", dOut.Licencia)
	}

	// 4. Preview & summarize synthesized Hub Download CSV resource.
	sumRes := prov.handleSummarizeResource(context.Background(), SummarizeResourceInput{
		RecursoID: "ciga_unam:97b9fe3287164f5cbd5450ea487772dd_0-csv",
		Formato:   "json",
	})
	if sumRes.IsError {
		t.Fatalf("ArcGIS Hub summarize CSV failed: %s", firstText(t, sumRes))
	}
	var sumOut SummarizeResourceOutput
	_ = json.Unmarshal([]byte(firstText(t, sumRes)), &sumOut)
	if sumOut.FilasAnalizadas != 2 || sumOut.TotalColumnas != 3 {
		t.Fatalf("unexpected ArcGIS Hub CSV summary: %+v", sumOut)
	}
}

func TestOGCWFSAdapterEndToEnd(t *testing.T) {
	t.Parallel()

	srv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/geoserver/ows" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		switch strings.ToLower(q.Get("request")) {
		case "getcapabilities":
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<WFS_Capabilities version="1.0.0" xmlns="http://www.opengis.net/wfs">
  <FeatureTypeList>
    <FeatureType>
      <Name>agua:agua_presas_21_xy_p</Name>
      <Title>agua_presas_21_xy_p</Title>
      <Abstract></Abstract>
      <Keywords>features, presas, hidrologia</Keywords>
      <SRS>EPSG:4326</SRS>
    </FeatureType>
    <FeatureType>
      <Name>salud:hospitales_publicos</Name>
      <Title>Hospitales Públicos</Title>
      <Abstract>Ubicación de hospitales.</Abstract>
      <Keywords>salud, hospitales</Keywords>
      <SRS>EPSG:4326</SRS>
    </FeatureType>
  </FeatureTypeList>
</WFS_Capabilities>`))
		case "getfeature":
			if q.Get("outputFormat") == "csv" {
				w.Header().Set("Content-Type", "text/csv; charset=utf-8")
				_, _ = w.Write([]byte("FID,nombre,estado,capacidad\np1,El Niágara,Aguascalientes,16.5\np2,La Boquilla,Chihuahua,2894.0\n"))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"type":"FeatureCollection","features":[{"type":"Feature","properties":{"nombre":"El Niágara","estado":"Aguascalientes"}}]}`))
		default:
			http.NotFound(w, r)
		}
	})
	defer srv.Close()

	hc := client.New(client.Options{CacheTTL: time.Minute, AllowPrivatePreviewHosts: true})
	prov := NewCKANProvider(hc, []CKANPortal{
		{ID: "gema", Nombre: "GEMA", Plataforma: PlatformOGCWFS, Ambito: "federal", Entidad: "Nacional", BaseURL: srv.URL},
	}, CKANOptions{DefaultFormat: format.FormatJSON})

	if err := prov.CheckHealth(context.Background()); err != nil {
		t.Fatalf("WFS CheckHealth failed: %v", err)
	}

	// 1. Organizations map WFS workspaces with Spanish humanization.
	orgRes := prov.handleListOrganizations(context.Background(), ListOrganizationsInput{Portal: "gema", Formato: "json"})
	if orgRes.IsError {
		t.Fatalf("WFS list orgs failed: %s", firstText(t, orgRes))
	}
	var orgOut ListOrganizationsOutput
	_ = json.Unmarshal([]byte(firstText(t, orgRes)), &orgOut)
	if orgOut.Total != 2 || orgOut.Organizaciones[0].ID != "agua" || orgOut.Organizaciones[0].Titulo != "Agua y Recursos Hídricos" {
		t.Fatalf("unexpected WFS organizations: %+v", orgOut)
	}

	// 2. Search filtered by workspace organization.
	sRes := prov.handleSearchDatasets(context.Background(), SearchDatasetsInput{
		Organizacion: "agua",
		Formato:      "json",
	})
	if sRes.IsError {
		t.Fatalf("WFS search failed: %s", firstText(t, sRes))
	}
	var sOut SearchDatasetsOutput
	_ = json.Unmarshal([]byte(firstText(t, sRes)), &sOut)
	if sOut.Total != 1 || sOut.Conjuntos[0].ID != "agua__agua_presas_21_xy_p" {
		t.Fatalf("unexpected WFS search output: %+v", sOut)
	}

	// 3. Bare layer alias resolution works alongside full workspace__layer ID.
	dRes := prov.handleGetDataset(context.Background(), GetDatasetInput{ID: "gema:agua_presas_21_xy_p", Formato: "json"})
	if dRes.IsError {
		t.Fatalf("WFS bare alias get dataset failed: %s", firstText(t, dRes))
	}

	// 4. Query WFS CSV resource directly.
	qRes := prov.handleQueryResource(context.Background(), QueryResourceInput{
		RecursoID: "gema:agua__agua_presas_21_xy_p-csv",
		Filtros:   map[string]string{"estado": "Chihuahua"},
		Formato:   "json",
	})
	if qRes.IsError {
		t.Fatalf("WFS query CSV failed: %s", firstText(t, qRes))
	}
	var qOut QueryResourceOutput
	_ = json.Unmarshal([]byte(firstText(t, qRes)), &qOut)
	if qOut.Mostradas != 1 {
		t.Fatalf("expected 1 filtered WFS CSV row, got %+v", qOut)
	}
}

func TestTesseractAndPueblaAdaptersEndToEnd(t *testing.T) {
	t.Parallel()

	// 1. Mock Data México Tesseract server.
	tessSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`{"status":"ok","tesseract_version":"0.14.13"}`))
		case "/cubes":
			_, _ = w.Write([]byte(`{
				"name": "datamexico",
				"cubes": [
					{
						"name": "fdi_10_year_country",
						"min_auth_level": 0,
						"annotations": {
							"table_es": "IED anual según país de origen",
							"topic_es": "Inversión Extranjera Directa",
							"subtopic": "Hidden",
							"source_name": "Secretaría de Economía"
						},
						"dimensions": [
							{"name": "Year", "type": "time", "hierarchies": [{"name": "Year", "levels": [{"name": "Year", "annotations": {"caption_es": "Año"}}]}]},
							{"name": "Country Origin", "type": "geo", "hierarchies": [{"name": "Country", "levels": [{"name": "Continent", "annotations": {"caption_es": "Continente"}}, {"name": "Country", "annotations": {"caption_es": "País"}}]}]}
						],
						"measures": [
							{"name": "Investment", "annotations": {"caption_es": "Inversión (MDD)"}},
							{"name": "Count", "annotations": {"caption_es": "Registros"}}
						]
					},
					{
						"name": "private_cube",
						"min_auth_level": 2,
						"annotations": {"table_es": "Privado"}
					}
				]
			}`))
		case "/data.csv":
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			_, _ = w.Write([]byte("Year,Country,Investment,Count\n2024,Estados Unidos,18500.5,120\n2025,Canadá,4200.0,45\n"))
		case "/data.jsonrecords":
			_, _ = w.Write([]byte(`{"data":[{"Year":2024,"Country":"Estados Unidos","Investment":18500.5,"Count":120}]}`))
		default:
			http.NotFound(w, r)
		}
	})
	defer tessSrv.Close()

	// 2. Mock SEI Puebla server (OpenAPI + XLSX).
	xlsxPayload := buildMinimalXLSXBytes(t, []string{"id", "nombre", "cvegeo"}, [][]string{
		{"1", "Acajete", "21001"},
		{"114", "Puebla", "21114"},
	})
	seiSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/municipios":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true,"data":[{"id":1,"nombre":"Acajete","cvegeo":"21001"},{"id":114,"nombre":"Puebla","cvegeo":"21114"}]}`))
		case "/api/v1/metadata":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"success": true,
				"data": {
					"dimensiones": [
						{"id": 1, "nombre": "Demográfica y Social", "nombre_tecnico": "demografica_y_social", "updated_at": "2026-07-21T19:04:11Z", "tematicas": [{"id": 32, "dimension_id": 1, "nombre": "Seguridad Vial", "nombre_tecnico": "seguridad_vial"}]}
					],
					"indicadores": [
						{"id": 143, "tematica_id": 32, "nombre_amigable": "Accidentes de tránsito terrestre", "nombre_tecnico": "accidentes_terrestres", "descripcion": "Total de accidentes.", "fuente": "INEGI", "tipo_dato": "absoluto", "updated_at": "2026-12-18T23:22:02Z"}
					]
				}
			}`))
		case "/datos-abiertos/exportar/municipios", "/datos-abiertos/exportar/indicadores":
			w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
			_, _ = w.Write(xlsxPayload)
		default:
			http.NotFound(w, r)
		}
	})
	defer seiSrv.Close()

	// 3. Mock SPED Puebla server (paginated indicators + annual series DataStore).
	spedSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/indicadores":
			page := r.URL.Query().Get("page")
			if page == "2" {
				_, _ = w.Write([]byte(`{"success":true,"total":2,"per_page":1,"current_page":2,"last_page":2,"data":[{"id":2,"nombre":"Cobertura de agua potable","slug":"cobertura-agua-potable","tematica":"Infraestructura","unidad_medida":"Porcentaje","anio_ultimo_dato_validado":2025,"ultimo_dato_validado":"94.2","institucion":{"id":5,"nombre":"CEASPUE"}}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"success":true,"total":2,"per_page":1,"current_page":1,"last_page":2,"data":[{"id":1,"nombre":"Población en situación de pobreza","slug":"porcentaje-poblacion-pobreza","tematica":"Bienestar","programa":"Humanismo con Bienestar","unidad_medida":"Porcentaje","meta_anio":2030,"meta":"48.53","anio_ultimo_dato_validado":2024,"ultimo_dato_validado":"43.4","institucion":{"id":2,"nombre":"Secretaría de Bienestar"}}]}`))
		case "/api/v1/indicadores/1":
			_, _ = w.Write([]byte(`{
				"success": true,
				"data": {
					"id": 1,
					"nombre": "Población en situación de pobreza",
					"slug": "porcentaje-poblacion-pobreza",
					"unidad_medida": "Porcentaje",
					"meta": "48.53",
					"periodicidad": "Bienal",
					"datos_anuales": [
						{"id": 1, "anio": 2020, "valor_dato": "62.4", "resultados": "Pandemia", "fecha_actualizacion": "2022-02-10"},
						{"id": 2, "anio": 2022, "valor_dato": "54.0", "resultados": "Reducción", "fecha_actualizacion": "2024-02-10"},
						{"id": 3, "anio": 2024, "valor_dato": "43.4", "resultados": "Mínimo histórico", "fecha_actualizacion": "2026-02-10"}
					]
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	})
	defer spedSrv.Close()

	hc := client.New(client.Options{CacheTTL: time.Minute, AllowPrivatePreviewHosts: true})
	prov := NewCKANProvider(hc, []CKANPortal{
		{ID: "datamexico", Nombre: "Data México", Plataforma: PlatformTesseract, Ambito: "federal", BaseURL: tessSrv.URL},
		{ID: "sei_puebla", Nombre: "SEI Puebla", Plataforma: PlatformPueblaSEI, Ambito: "estatal", BaseURL: seiSrv.URL},
		{ID: "sped_puebla", Nombre: "SPED Puebla", Plataforma: PlatformPueblaSPED, Ambito: "estatal", BaseURL: spedSrv.URL},
	}, CKANOptions{DefaultFormat: format.FormatJSON})

	// Federated search across all 3 specialized platforms (private Tesseract cube excluded).
	fedRes := prov.handleSearchDatasets(context.Background(), SearchDatasetsInput{Limite: intPtr(25), Formato: "json"})
	if fedRes.IsError {
		t.Fatalf("federated specialized search failed: %s", firstText(t, fedRes))
	}
	var fedOut SearchDatasetsOutput
	_ = json.Unmarshal([]byte(firstText(t, fedRes)), &fedOut)
	// 1 public Tesseract cube + (7 static catalogs + 1 indicator = 8 SEI) + 2 SPED = 11 total datasets.
	if fedOut.Total != 11 {
		t.Fatalf("expected 11 datasets across Tesseract + SEI + SPED, got %d (%+v)", fedOut.Total, fedOut.ConteoPorPortal)
	}

	// Tesseract CSV preview.
	tessPrev := prov.handlePreviewResource(context.Background(), PreviewResourceInput{
		RecursoID: "datamexico:fdi_10_year_country-csv",
		Formato:   "json",
	})
	if tessPrev.IsError {
		t.Fatalf("Tesseract CSV preview failed: %s", firstText(t, tessPrev))
	}
	var tessPrevOut PreviewResourceOutput
	_ = json.Unmarshal([]byte(firstText(t, tessPrev)), &tessPrevOut)
	if tessPrevOut.Mostradas != 2 {
		t.Fatalf("expected 2 rows in Tesseract CSV preview, got %+v", tessPrevOut)
	}

	// SEI Puebla XLSX preview + numeric indicator alias lookup.
	seiDetail := prov.handleGetDataset(context.Background(), GetDatasetInput{ID: "sei_puebla:143", Formato: "json"})
	if seiDetail.IsError {
		t.Fatalf("SEI numeric alias get dataset failed: %s", firstText(t, seiDetail))
	}
	seiPrev := prov.handlePreviewResource(context.Background(), PreviewResourceInput{
		RecursoID: "sei_puebla:catalogo_municipios-xlsx",
		Formato:   "json",
	})
	if seiPrev.IsError {
		t.Fatalf("SEI XLSX preview failed: %s", firstText(t, seiPrev))
	}
	var seiPrevOut PreviewResourceOutput
	_ = json.Unmarshal([]byte(firstText(t, seiPrev)), &seiPrevOut)
	if seiPrevOut.Mostradas != 2 {
		t.Fatalf("expected 2 municipalities in SEI XLSX preview, got %+v", seiPrevOut)
	}

	// SPED Puebla QueryDatastore filtering, projection, and sorting over datos_anuales.
	spedQuery := prov.handleQueryResource(context.Background(), QueryResourceInput{
		RecursoID: "sped_puebla:sped_1_serie",
		Campos:    []string{"anio", "valor_dato"},
		Orden:     "valor_dato asc",
		Formato:   "json",
	})
	if spedQuery.IsError {
		t.Fatalf("SPED QueryDatastore failed: %s", firstText(t, spedQuery))
	}
	var spedQueryOut QueryResourceOutput
	_ = json.Unmarshal([]byte(firstText(t, spedQuery)), &spedQueryOut)
	if spedQueryOut.Origen != "datastore" || spedQueryOut.Mostradas != 3 || spedQueryOut.Filas[0][0] != "2024" || spedQueryOut.Filas[0][1] != "43.4" {
		t.Fatalf("expected SPED annual series sorted ascending by valor_dato (2024=43.4 first), got %+v", spedQueryOut)
	}
}
