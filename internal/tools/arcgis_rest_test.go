package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
)

func TestArcGISRESTAdapterEndToEnd(t *testing.T) {
	var (
		lastWhere   atomic.Value
		lastOutFlds atomic.Value
		lastOrderBy atomic.Value
		lastGeom    atomic.Value
		authHits    atomic.Int32
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch r.URL.Path {
		case "/arcgis/rest/services":
			_, _ = w.Write([]byte(`{
				"currentVersion": 10.81,
				"folders": ["AtlasCapasPublicas", "DGAR", "Utilities", "Imagery"],
				"services": [
					{"name": "peligros_MIL2", "type": "MapServer"},
					{"name": "ExportTool", "type": "GPServer"}
				]
			}`))
		case "/arcgis/rest/services/AtlasCapasPublicas":
			_, _ = w.Write([]byte(`{
				"currentVersion": 10.81,
				"folders": [],
				"services": [
					{"name": "AtlasCapasPublicas/Basicas", "type": "MapServer"},
					{"name": "AtlasCapasPublicas/Basicas", "type": "FeatureServer"},
					{"name": "AtlasCapasPublicas/Escenarios_sismo", "type": "MapServer"},
					{"name": "AtlasCapasPublicas/Ortofoto", "type": "ImageServer"}
				]
			}`))
		case "/arcgis/rest/services/DGAR":
			authHits.Add(1)
			// ArcGIS returns HTTP 200 with error.code=499 for token-protected folders.
			_, _ = w.Write([]byte(`{"error":{"code":499,"message":"Token Required","details":[]}}`))
		case "/arcgis/rest/services/Utilities", "/arcgis/rest/services/Imagery":
			t.Errorf("non-data folder %s should have been skipped", r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		case "/arcgis/rest/services/AtlasCapasPublicas/Basicas/FeatureServer":
			_, _ = w.Write([]byte(`{
				"serviceDescription": "<p>Infraestructura básica <b>CDMX</b>\u202E</p>",
				"description": "Capas estratégicas",
				"copyrightText": "SGIRPC CDMX",
				"capabilities": "Map,Query,Data",
				"maxRecordCount": 1000,
				"layers": [
					{"id": 0, "name": "ANTENAS_INEGI_2018"},
					{"id": 1, "name": "Grupo_Interno", "subLayerIds": [2]},
					{"id": 2, "name": "TANQUE_AGUA"}
				],
				"tables": [
					{"id": 10, "name": "CATALOGO_ALCALDIAS"}
				]
			}`))
		case "/arcgis/rest/services/AtlasCapasPublicas/Basicas/FeatureServer/0":
			_, _ = w.Write([]byte(`{
				"id": 0,
				"name": "ANTENAS_INEGI_2018",
				"type": "Feature Layer",
				"description": "Antenas de telecomunicaciones",
				"geometryType": "esriGeometryPoint",
				"capabilities": "Map,Query,Data",
				"maxRecordCount": 1000,
				"fields": [
					{"name": "objectid", "type": "esriFieldTypeOID", "alias": "OID"},
					{"name": "nombre", "type": "esriFieldTypeString", "alias": "Nombre"},
					{"name": "alcaldia", "type": "esriFieldTypeString", "alias": "Alcaldía"},
					{"name": "altura_m", "type": "esriFieldTypeDouble", "alias": "Altura"},
					{"name": "fecha_reg", "type": "esriFieldTypeDate", "alias": "Fecha"},
					{"name": "shape", "type": "esriFieldTypeGeometry", "alias": "Shape"}
				]
			}`))
		case "/arcgis/rest/services/AtlasCapasPublicas/Basicas/FeatureServer/1":
			_, _ = w.Write([]byte(`{
				"id": 1,
				"name": "Grupo_Interno",
				"type": "Group Layer",
				"capabilities": "Map"
			}`))
		case "/arcgis/rest/services/AtlasCapasPublicas/Basicas/FeatureServer/0/query":
			q := r.URL.Query()
			if q.Get("returnCountOnly") == "true" {
				_, _ = w.Write([]byte(`{"count": 42}`))
				return
			}
			lastWhere.Store(q.Get("where"))
			lastOutFlds.Store(q.Get("outFields"))
			lastOrderBy.Store(q.Get("orderByFields"))
			lastGeom.Store(q.Get("returnGeometry"))
			_, _ = w.Write([]byte(`{
				"fields": [
					{"name": "objectid", "type": "esriFieldTypeOID"},
					{"name": "nombre", "type": "esriFieldTypeString"},
					{"name": "alcaldia", "type": "esriFieldTypeString"},
					{"name": "altura_m", "type": "esriFieldTypeDouble"},
					{"name": "fecha_reg", "type": "esriFieldTypeDate"}
				],
				"features": [
					{"attributes": {"objectid": 1, "nombre": "Antena Norte", "alcaldia": "Coyoacán", "altura_m": 32.5, "fecha_reg": 1704067200000}},
					{"attributes": {"objectid": 2, "nombre": "Antena Sur", "alcaldia": "Iztapalapa", "altura_m": 18.0, "fecha_reg": 1704196800000}}
				],
				"exceededTransferLimit": false
			}`))
		default:
			_, _ = w.Write([]byte(`{"error":{"code":404,"message":"Invalid URL"}}`))
		}
	}))
	defer srv.Close()

	httpClient := client.New(client.Options{
		Timeout:                  5 * time.Second,
		CacheTTL:                 time.Minute,
		AllowPrivatePreviewHosts: true,
		AllowedLoopbackHosts:     []string{strings.TrimPrefix(srv.URL, "http://")},
	})
	portal := CKANPortal{
		ID:          "sgirpc_cdmx",
		Nombre:      "SGIRPC CDMX — Atlas de Riesgos",
		Plataforma:  PlatformArcGISREST,
		Ambito:      "estatal",
		Entidad:     "Ciudad de México",
		BaseURL:     srv.URL,
		Descripcion: "Atlas de Riesgos CDMX",
	}
	prov := NewCKANProvider(httpClient, []CKANPortal{portal}, CKANOptions{DefaultFormat: format.FormatJSON})

	// 1. Search deduplicates FeatureServer/MapServer, skips GPServer/ImageServer/499 folders.
	searchRes := prov.handleSearchDatasets(context.Background(), SearchDatasetsInput{
		Portal:  "sgirpc_cdmx",
		Formato: "json",
	})
	if searchRes.IsError {
		t.Fatalf("search failed: %s", firstText(t, searchRes))
	}
	var searchOut SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, searchRes)), &searchOut); err != nil {
		t.Fatalf("unmarshal search output: %v", err)
	}
	if searchOut.Total != 3 {
		t.Fatalf("expected 3 deduplicated services (peligros_MIL2, Basicas, Escenarios_sismo), got %d: %+v", searchOut.Total, searchOut.Conjuntos)
	}
	if authHits.Load() != 1 {
		t.Fatalf("expected DGAR 499 folder to be probed once and skipped, got %d", authHits.Load())
	}

	// 2. ListOrganizations groups by folder with humanized Spanish titles.
	orgRes := prov.handleListOrganizations(context.Background(), ListOrganizationsInput{
		Portal:  "sgirpc_cdmx",
		Formato: "json",
	})
	if orgRes.IsError {
		t.Fatalf("list orgs failed: %s", firstText(t, orgRes))
	}
	if !strings.Contains(firstText(t, orgRes), "Atlas de Capas Públicas") {
		t.Fatalf("expected humanized folder title in orgs output: %s", firstText(t, orgRes))
	}

	// 3. GetDataset lazily expands queryable layers & tables, skips Group Layer, sanitizes HTML/BiDi.
	detailRes := prov.handleGetDataset(context.Background(), GetDatasetInput{
		ID:      "sgirpc_cdmx:atlascapaspublicas__basicas",
		Formato: "json",
	})
	if detailRes.IsError {
		t.Fatalf("get dataset failed: %s", firstText(t, detailRes))
	}
	var detailOut DatasetDetailOutput
	if err := json.Unmarshal([]byte(firstText(t, detailRes)), &detailOut); err != nil {
		t.Fatalf("unmarshal detail output: %v", err)
	}
	if strings.Contains(detailOut.Descripcion, "<p>") || strings.ContainsRune(detailOut.Descripcion, '\u202E') {
		t.Fatalf("expected sanitized description without HTML or BiDi, got %q", detailOut.Descripcion)
	}
	if len(detailOut.Recursos) != 3 {
		t.Fatalf("expected 3 queryable resources (layer 0, layer 2, table 10; skipping group layer 1), got %d: %+v", len(detailOut.Recursos), detailOut.Recursos)
	}
	if detailOut.Recursos[0].ID != "atlascapaspublicas__basicas__l0" || !detailOut.Recursos[0].DatastoreActivo {
		t.Fatalf("unexpected first layer resource: %+v", detailOut.Recursos[0])
	}

	// 4. QueryDatastore pushes safe SQL filters + orderBy + returnGeometry=false and formats dates.
	queryRes := prov.handleQueryResource(context.Background(), QueryResourceInput{
		RecursoID: "sgirpc_cdmx:atlascapaspublicas__basicas__l0",
		Filtros:   map[string]string{"alcaldia": "Coyoacán", "altura_m": "32.5"},
		Campos:    []string{"nombre", "alcaldia", "fecha_reg"},
		Orden:     "nombre desc",
		Formato:   "json",
	})
	if queryRes.IsError {
		t.Fatalf("query resource failed: %s", firstText(t, queryRes))
	}
	if got := lastGeom.Load(); got != "false" {
		t.Fatalf("expected returnGeometry=false, got %v", got)
	}
	if got := lastWhere.Load(); got != "alcaldia = 'Coyoacán' AND altura_m = 32.5" {
		t.Fatalf("unexpected where clause: %v", got)
	}
	if got := lastOutFlds.Load(); got != "nombre,alcaldia,fecha_reg" {
		t.Fatalf("unexpected outFields: %v", got)
	}
	if got := lastOrderBy.Load(); got != "nombre DESC" {
		t.Fatalf("unexpected orderByFields: %v", got)
	}
	var queryOut QueryResourceOutput
	if err := json.Unmarshal([]byte(firstText(t, queryRes)), &queryOut); err != nil {
		t.Fatalf("unmarshal query output: %v", err)
	}
	if queryOut.Total == nil || *queryOut.Total != 42 {
		t.Fatalf("expected total=42 from returnCountOnly, got %v", queryOut.Total)
	}
	if len(queryOut.Filas) != 2 || queryOut.Filas[0][2] != "2024-01-01" || queryOut.Filas[1][2] != "2024-01-02T12:00:00Z" {
		t.Fatalf("expected ISO-8601 formatted esriFieldTypeDate values, got %+v", queryOut.Filas)
	}

	// 5. Free-text query runs safely in-memory without injecting into SQL where.
	freeRes := prov.handleQueryResource(context.Background(), QueryResourceInput{
		RecursoID: "sgirpc_cdmx:atlascapaspublicas__basicas__l0",
		Consulta:  "iztapalapa",
		Formato:   "json",
	})
	if freeRes.IsError {
		t.Fatalf("free-text query failed: %s", firstText(t, freeRes))
	}
	var freeOut QueryResourceOutput
	if err := json.Unmarshal([]byte(firstText(t, freeRes)), &freeOut); err != nil {
		t.Fatalf("unmarshal free-text output: %v", err)
	}
	if len(freeOut.Filas) != 1 || freeOut.Filas[0][1] != "Antena Sur" {
		t.Fatalf("expected 1 matching row for iztapalapa, got %+v", freeOut.Filas)
	}

	// 6. Group Layer resource returns clean not-found error.
	grpRes := prov.handlePreviewResource(context.Background(), PreviewResourceInput{
		RecursoID: "sgirpc_cdmx:atlascapaspublicas__basicas__l1",
		Formato:   "json",
	})
	if !grpRes.IsError || !strings.Contains(firstText(t, grpRes), "no se encontró") {
		t.Fatalf("expected not-found for Group Layer, got err=%v text=%s", grpRes.IsError, firstText(t, grpRes))
	}
}

func TestArcGISRESTSecurityAndIDBoundaries(t *testing.T) {
	t.Run("SQLWhereSanitization", func(t *testing.T) {
		canon := map[string]string{
			"nombre":   "nombre",
			"objectid": "objectid",
			"altura":   "altura",
		}
		types := map[string]string{
			"nombre":   "esriFieldTypeString",
			"objectid": "esriFieldTypeOID",
			"altura":   "esriFieldTypeDouble",
		}

		// Escapes single quotes safely.
		w, unpushed, err := buildArcGISWhereClause(map[string]string{"nombre": "O'Higgins' OR 1=1 --"}, canon, types)
		if err != nil || len(unpushed) != 0 {
			t.Fatalf("unexpected error/unpushed: err=%v unpushed=%v", err, unpushed)
		}
		if w != "nombre = 'O''Higgins'' OR 1=1 --'" {
			t.Fatalf("expected escaped single quotes, got %q", w)
		}

		// Rejects non-integer SQL injection attempt on OID column.
		if _, _, err := buildArcGISWhereClause(map[string]string{"objectid": "1 OR 1=1"}, canon, types); err == nil {
			t.Fatalf("expected integer parse error for SQL injection on numeric column")
		}

		// Rejects NaN / Inf on float column.
		for _, bad := range []string{"NaN", "Inf", "-Inf", "1; DROP TABLE x"} {
			if _, _, err := buildArcGISWhereClause(map[string]string{"altura": bad}, canon, types); err == nil {
				t.Fatalf("expected numeric parse error for %q", bad)
			}
		}

		// Rejects control characters in string value.
		if _, _, err := buildArcGISWhereClause(map[string]string{"nombre": "abc\x00def"}, canon, types); err == nil {
			t.Fatalf("expected control char rejection")
		}

		// Unknown column is never interpolated into SQL where.
		w2, unpushed2, err := buildArcGISWhereClause(map[string]string{"1=1; DROP": "x"}, canon, types)
		if err != nil || w2 != "1=1" || len(unpushed2) != 1 {
			t.Fatalf("expected unknown column to stay out of SQL where, got where=%q unpushed=%v err=%v", w2, unpushed2, err)
		}
	})

	t.Run("LongServiceIDFitsResourceIDRx", func(t *testing.T) {
		longSvc := "AtlasCapasAlcaldias/" + strings.Repeat("Vulnerabilidad_Infraestructura_Critica_", 6)
		dsID := makeArcGISDatasetID(longSvc, 0)
		if !datasetIDRx.MatchString(dsID) {
			t.Fatalf("dataset ID %q failed datasetIDRx", dsID)
		}
		resID := makeArcGISLayerResourceID(dsID, 9999)
		if !resourceIDRx.MatchString(resID) {
			t.Fatalf("resource ID %q (len=%d) failed resourceIDRx", resID, len(resID))
		}
		parsedDS, parsedLayer, ok := parseArcGISLayerResourceID(resID)
		if !ok || parsedDS != strings.ToLower(dsID) || parsedLayer != 9999 {
			t.Fatalf("round-trip parse failed: ok=%v ds=%q layer=%d", ok, parsedDS, parsedLayer)
		}
	})

	t.Run("PathTraversalRejected", func(t *testing.T) {
		for _, bad := range []string{"", "../secret", "a/../../b", "foo?bar", "foo\\bar", "a\nb"} {
			if _, ok := escapeArcGISPathSegments(bad); ok {
				t.Fatalf("expected path %q to be rejected", bad)
			}
		}
	})
}
