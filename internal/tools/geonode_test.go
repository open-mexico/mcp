package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
)

func TestGeoNode2SearchDetailPreviewAndOrganizations(t *testing.T) {
	t.Parallel()

	var capturedSearchQueries []string
	var capturedDetailPaths []string

	srv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/datasets/":
			capturedSearchQueries = append(capturedSearchQueries, r.URL.RawQuery)
			if r.URL.Query().Get("filter{uuid}") == "5c214efd-d79d-4324-b1ae-1e5a5fbd6325" {
				_, _ = w.Write([]byte(`{
					"total": 1,
					"page": 1,
					"page_size": 1,
					"datasets": [{
						"pk": "11764",
						"uuid": "5c214efd-d79d-4324-b1ae-1e5a5fbd6325",
						"name": "vivienda_2026",
						"alternate": "geonode:vivienda_2026",
						"title": "Mapa de Vivienda 2026",
						"raw_abstract": "<p>Cobertura de vivienda nacional</p>",
						"created": "2026-01-10T10:00:00Z",
						"last_updated": "2026-03-15T12:00:00Z",
						"subtype": "vector",
						"detail_url": "/catalogue/#/dataset/11764",
						"download_url": "/datasets/geonode:vivienda_2026/dataset_download",
						"license": {"identifier": "CC-BY-4.0", "name": "Creative Commons Attribution 4.0"},
						"group": {"name": "01_PIT", "title": "Planeación Territorial"},
						"keywords": [{"name": "vivienda", "slug": "vivienda"}, "urbano"],
						"links": [
							{"extension": "html", "link_type": "OGC:WFS", "name": "WFS", "url": "/geoserver/ows"},
							{"extension": "html", "link_type": "OGC:WMS", "name": "WMS", "url": "/geoserver/ows"},
							{"extension": "pdf", "link_type": "image", "name": "PDF", "url": "/geoserver/ows?format=application/pdf"}
						]
					}]
				}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"total": 2,
				"page": 1,
				"page_size": 5,
				"datasets": [
					{
						"pk": "11764",
						"uuid": "5c214efd-d79d-4324-b1ae-1e5a5fbd6325",
						"name": "vivienda_2026",
						"alternate": "geonode:vivienda_2026",
						"title": "Mapa de Vivienda 2026",
						"raw_abstract": "<p>Cobertura de vivienda nacional</p>",
						"created": "2026-01-10T10:00:00Z",
						"last_updated": "2026-03-15T12:00:00Z",
						"subtype": "vector",
						"detail_url": "/catalogue/#/dataset/11764",
						"download_url": "/datasets/geonode:vivienda_2026/dataset_download",
						"group": {"name": "01_PIT", "title": "Planeación Territorial"},
						"keywords": [{"name": "vivienda", "slug": "vivienda"}],
						"links": [{"extension": "html", "link_type": "OGC:WFS", "name": "WFS", "url": "/geoserver/ows"}]
					},
					{
						"pk": "11765",
						"uuid": "6d214efd-d79d-4324-b1ae-1e5a5fbd6326",
						"name": "ortofoto_2025",
						"alternate": "geonode:ortofoto_2025",
						"title": "Ortofoto Raster 2025",
						"abstract": "Imagen satelital",
						"created": "2025-06-01T00:00:00Z",
						"last_updated": "2025-06-02T00:00:00Z",
						"subtype": "raster",
						"detail_url": "/catalogue/#/dataset/11765"
					}
				]
			}`))
		case "/api/v2/datasets/11764":
			capturedDetailPaths = append(capturedDetailPaths, r.URL.Path)
			_, _ = w.Write([]byte(`{
				"dataset": {
					"pk": "11764",
					"uuid": "5c214efd-d79d-4324-b1ae-1e5a5fbd6325",
					"name": "vivienda_2026",
					"alternate": "geonode:vivienda_2026",
					"title": "Mapa de Vivienda 2026",
					"raw_abstract": "<p>Cobertura de vivienda nacional</p>",
					"created": "2026-01-10T10:00:00Z",
					"last_updated": "2026-03-15T12:00:00Z",
					"subtype": "vector",
					"detail_url": "/catalogue/#/dataset/11764",
					"download_url": "/datasets/geonode:vivienda_2026/dataset_download",
					"license": {"identifier": "CC-BY-4.0", "name": "Creative Commons Attribution 4.0"},
					"group": {"name": "01_PIT", "title": "Planeación Territorial"},
					"keywords": [{"name": "vivienda", "slug": "vivienda"}],
					"links": [{"extension": "html", "link_type": "OGC:WFS", "name": "WFS", "url": "/geoserver/ows"}]
				}
			}`))
		case "/api/v2/datasets/99999":
			http.NotFound(w, r)
		case "/api/v2/groups/":
			_, _ = w.Write([]byte(`{
				"total": 2,
				"group_profiles": [
					{"pk": 20, "title": "Aguascalientes PIT", "slug": "01_PIT", "group": {"name": "01_PIT"}, "description": "<p>Grupo estatal</p>"},
					{"pk": 21, "title": "Baja California PIT", "slug": "02_PIT", "group": {"name": "02_PIT"}, "description": "Planeación BC"}
				]
			}`))
		case "/geoserver/ows":
			if r.URL.Query().Get("outputFormat") == "csv" {
				w.Header().Set("Content-Type", "text/csv; charset=utf-8")
				_, _ = w.Write([]byte("fid,entidad,viviendas\n1,CDMX,2750000\n2,Jalisco,2300000\n"))
				return
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	})
	defer srv.Close()

	hc := client.New(client.Options{AllowPrivatePreviewHosts: true})
	prov := NewCKANProvider(hc, []CKANPortal{
		{ID: "sedatu", Nombre: "IDE SEDATU", Plataforma: PlatformGeoNode2, Ambito: "federal", Entidad: "Nacional", BaseURL: srv.URL},
	}, CKANOptions{DefaultFormat: format.FormatJSON})

	ctx := context.Background()

	// 1. Search with query, org, tag, date range, sort, and facets.
	limit := 5
	res := prov.handleSearchDatasets(ctx, SearchDatasetsInput{
		Portal:          "sedatu",
		Consulta:        "vivienda",
		Organizacion:    "01_PIT",
		Etiqueta:        "vivienda",
		ModificadoDesde: "2026-01-01",
		ModificadoHasta: "2026-12-31",
		Orden:           "metadata_modified desc",
		IncluirFacetas:  true,
		Limite:          &limit,
		Formato:         "json",
	})
	if res.IsError {
		t.Fatalf("expected GeoNode2 search success, got error: %s", firstText(t, res))
	}
	var searchOut SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, res)), &searchOut); err != nil {
		t.Fatalf("unmarshal searchOut: %v", err)
	}
	if searchOut.Total != 2 || len(searchOut.Conjuntos) != 2 {
		t.Fatalf("unexpected search results: total=%d len=%d", searchOut.Total, len(searchOut.Conjuntos))
	}
	if searchOut.Conjuntos[0].ID != "11764" || searchOut.Conjuntos[0].Portal != "sedatu" {
		t.Fatalf("unexpected first dataset: %+v", searchOut.Conjuntos[0])
	}
	if searchOut.Facetas == nil || len(searchOut.Facetas.Organizaciones) == 0 {
		t.Fatalf("expected facets from GeoNode2 search, got %+v", searchOut.Facetas)
	}
	if len(capturedSearchQueries) == 0 ||
		!strings.Contains(capturedSearchQueries[0], "search=vivienda") ||
		!strings.Contains(capturedSearchQueries[0], "search_fields=title") ||
		!strings.Contains(capturedSearchQueries[0], "ordering=-last_updated") {
		t.Fatalf("unexpected GeoNode2 search query: %v", capturedSearchQueries)
	}

	// 2. Search filtered by format=CSV should keep only the vector dataset (11764).
	fmtRes := prov.handleSearchDatasets(ctx, SearchDatasetsInput{
		Portal:         "sedatu",
		FormatoRecurso: "CSV",
		Formato:        "json",
	})
	if fmtRes.IsError {
		t.Fatalf("expected GeoNode2 format filter success, got error: %s", firstText(t, fmtRes))
	}
	var fmtOut SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, fmtRes)), &fmtOut); err != nil {
		t.Fatalf("unmarshal fmtOut: %v", err)
	}
	if fmtOut.Total != 1 || len(fmtOut.Conjuntos) != 1 || fmtOut.Conjuntos[0].ID != "11764" {
		t.Fatalf("expected only vector dataset 11764 for CSV filter, got %+v", fmtOut.Conjuntos)
	}

	// 3. GetDataset by numeric PK and by UUID.
	detailRes := prov.handleGetDataset(ctx, GetDatasetInput{Portal: "sedatu", ID: "11764", Formato: "json"})
	if detailRes.IsError {
		t.Fatalf("expected GetDataset(11764) success, got: %s", firstText(t, detailRes))
	}
	var detailOut DatasetDetailOutput
	if err := json.Unmarshal([]byte(firstText(t, detailRes)), &detailOut); err != nil {
		t.Fatalf("unmarshal detailOut: %v", err)
	}
	if detailOut.Licencia != "Creative Commons Attribution 4.0" {
		t.Fatalf("unexpected license: %q", detailOut.Licencia)
	}
	var foundCSV bool
	for _, r := range detailOut.Recursos {
		if r.ID == "11764-csv" && r.Formato == "CSV" && strings.Contains(r.URL, "/geoserver/ows?") {
			foundCSV = true
		}
	}
	if !foundCSV {
		t.Fatalf("expected synthesized WFS CSV resource 11764-csv, got %+v", detailOut.Recursos)
	}
	if len(capturedDetailPaths) == 0 || capturedDetailPaths[0] != "/api/v2/datasets/11764" {
		t.Fatalf("expected direct detail endpoint call, got %v", capturedDetailPaths)
	}

	uuidRes := prov.handleGetDataset(ctx, GetDatasetInput{Portal: "sedatu", ID: "5c214efd-d79d-4324-b1ae-1e5a5fbd6325", Formato: "json"})
	if uuidRes.IsError {
		t.Fatalf("expected GetDataset(uuid) success, got: %s", firstText(t, uuidRes))
	}

	notFoundRes := prov.handleGetDataset(ctx, GetDatasetInput{Portal: "sedatu", ID: "99999", Formato: "json"})
	if !notFoundRes.IsError {
		t.Fatalf("expected 404 for unknown dataset 99999")
	}

	// 4. Preview synthesized WFS CSV resource via previsualizar_recurso.
	prevRes := prov.handlePreviewResource(ctx, PreviewResourceInput{
		Portal:    "sedatu",
		RecursoID: "11764-csv",
		Formato:   "json",
	})
	if prevRes.IsError {
		t.Fatalf("expected WFS CSV preview success, got: %s", firstText(t, prevRes))
	}
	var prevOut PreviewResourceOutput
	if err := json.Unmarshal([]byte(firstText(t, prevRes)), &prevOut); err != nil {
		t.Fatalf("unmarshal prevOut: %v", err)
	}
	if len(prevOut.Columnas) != 3 || len(prevOut.Filas) != 2 || prevOut.Filas[0][1] != "CDMX" {
		t.Fatalf("unexpected WFS CSV preview data: cols=%v rows=%v", prevOut.Columnas, prevOut.Filas)
	}

	// 5. ListOrganizations via /api/v2/groups/.
	orgRes := prov.handleListOrganizations(ctx, ListOrganizationsInput{Portal: "sedatu", Formato: "json"})
	if orgRes.IsError {
		t.Fatalf("expected ListOrganizations success, got: %s", firstText(t, orgRes))
	}
	var orgOut ListOrganizationsOutput
	if err := json.Unmarshal([]byte(firstText(t, orgRes)), &orgOut); err != nil {
		t.Fatalf("unmarshal orgOut: %v", err)
	}
	if orgOut.Total != 2 || orgOut.Organizaciones[0].ID != "01_PIT" {
		t.Fatalf("unexpected organizations: %+v", orgOut)
	}
}

func TestGeoNode1SearchDetailAndOrganizations(t *testing.T) {
	t.Parallel()

	var layerPaths []string

	srv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/layers/":
			layerPaths = append(layerPaths, r.URL.RawQuery)
			_, _ = w.Write([]byte(`{
				"meta": {"limit": 5, "offset": 0, "total_count": 2},
				"objects": [
					{
						"id": 2972,
						"uuid": "5bc563a4-7a5a-11f1-a5f8-c9819a3d48ae",
						"title": "Cobertura arbórea por alcaldía",
						"abstract": "Porcentaje de vegetación arbórea en la CDMX.",
						"date": "2026-07-01T14:19:00",
						"category__gn_description": "Ambiental",
						"detail_url": "/layers/geonode%3Aporc_cob_arbor",
						"distribution_url": "https://sieg.cdmx.gob.mx/layers/geonode%3Aporc_cob_arbor",
						"owner__username": "hrodriguez",
						"srid": "EPSG:4326"
					},
					{
						"id": 2973,
						"uuid": "6bc563a4-7a5a-11f1-a5f8-c9819a3d48af",
						"title": "Modelo Digital de Elevación",
						"abstract": "Raster topográfico",
						"date": "2025-02-01T00:00:00",
						"category__gn_description": "Relieve",
						"detail_url": "/layers/geonode%3Amde_cdmx",
						"storeType": "coverageStore",
						"srid": "EPSG:4326"
					}
				]
			}`))
		case "/api/layers/2972/":
			_, _ = w.Write([]byte(`{
				"id": 2972,
				"uuid": "5bc563a4-7a5a-11f1-a5f8-c9819a3d48ae",
				"name": "porc_cob_arbor",
				"typename": "geonode:porc_cob_arbor",
				"title": "Cobertura arbórea por alcaldía",
				"abstract": "Porcentaje de vegetación arbórea en la CDMX.",
				"date": "2026-07-01T14:19:00",
				"detail_url": "/layers/geonode%3Aporc_cob_arbor",
				"distribution_url": "https://sieg.cdmx.gob.mx/layers/geonode%3Aporc_cob_arbor",
				"category": {"identifier": "environment", "gn_description": "Ambiental"},
				"srid": "EPSG:4326"
			}`))
		case "/api/layers/9999/":
			http.NotFound(w, r)
		case "/api/groups/":
			_, _ = w.Write([]byte(`{
				"meta": {"total_count": 1},
				"objects": [
					{"id": 5, "slug": "medio-ambiente", "title": "Medio Ambiente CDMX", "description": "Capas ambientales"}
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	})
	defer srv.Close()

	hc := client.New(client.Options{AllowPrivatePreviewHosts: true})
	prov := NewCKANProvider(hc, []CKANPortal{
		{ID: "sieg_cdmx", Nombre: "SIEG CDMX", Plataforma: PlatformGeoNode1, Ambito: "estatal", Entidad: "Ciudad de México", BaseURL: srv.URL},
	}, CKANOptions{DefaultFormat: format.FormatJSON})

	ctx := context.Background()

	// 1. Search with Tastypie params.
	res := prov.handleSearchDatasets(ctx, SearchDatasetsInput{
		Portal:          "sieg_cdmx",
		Consulta:        "arbol",
		ModificadoDesde: "2026-01-01",
		Orden:           "metadata_modified desc",
		Formato:         "json",
	})
	if res.IsError {
		t.Fatalf("expected GeoNode1 search success, got: %s", firstText(t, res))
	}
	var out SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, res)), &out); err != nil {
		t.Fatalf("unmarshal out: %v", err)
	}
	if out.Total != 2 || len(out.Conjuntos) != 2 || out.Conjuntos[0].ID != "2972" {
		t.Fatalf("unexpected GeoNode1 search results: %+v", out)
	}
	if len(layerPaths) == 0 || !strings.Contains(layerPaths[0], "title__icontains=arbol") || !strings.Contains(layerPaths[0], "order_by=-date") {
		t.Fatalf("unexpected Tastypie search query: %v", layerPaths)
	}

	// 2. GetDataset numeric ID + non-numeric short-circuit.
	detRes := prov.handleGetDataset(ctx, GetDatasetInput{Portal: "sieg_cdmx", ID: "2972", Formato: "json"})
	if detRes.IsError {
		t.Fatalf("expected GeoNode1 GetDataset(2972) success, got: %s", firstText(t, detRes))
	}
	var det DatasetDetailOutput
	if err := json.Unmarshal([]byte(firstText(t, detRes)), &det); err != nil {
		t.Fatalf("unmarshal det: %v", err)
	}
	if det.Organizacion != "Ambiental" || len(det.Recursos) < 3 {
		t.Fatalf("unexpected GeoNode1 detail: org=%q resources=%+v", det.Organizacion, det.Recursos)
	}

	// Non-numeric ID should return not found without failing with 400.
	nonNum := prov.handleGetDataset(ctx, GetDatasetInput{Portal: "sieg_cdmx", ID: "non-numeric-ckan-slug", Formato: "json"})
	if !nonNum.IsError {
		t.Fatalf("expected not found for non-numeric GeoNode1 ID")
	}

	// 3. GetResource for synthesized WFS GeoJSON resource.
	gn1 := prov.geonode1
	portal := prov.portalByID["sieg_cdmx"]
	r, notFound, err := gn1.GetResource(ctx, portal, "2972-geojson")
	if err != nil || notFound || r.Format != "GEOJSON" || !strings.Contains(r.URL, "typeName=geonode%3Aporc_cob_arbor") {
		t.Fatalf("unexpected GeoNode1 GetResource result: res=%+v notFound=%v err=%v", r, notFound, err)
	}

	// Non-GeoNode resource ID short-circuits to notFound.
	_, notFound, err = gn1.GetResource(ctx, portal, "a1b2c3d4-ckan-uuid")
	if err != nil || !notFound {
		t.Fatalf("expected notFound for non-GeoNode resource ID, got notFound=%v err=%v", notFound, err)
	}

	// 4. ListOrganizations via /api/groups/.
	orgRes := prov.handleListOrganizations(ctx, ListOrganizationsInput{Portal: "sieg_cdmx", Formato: "json"})
	if orgRes.IsError {
		t.Fatalf("expected ListOrganizations success, got: %s", firstText(t, orgRes))
	}
	var orgOut ListOrganizationsOutput
	if err := json.Unmarshal([]byte(firstText(t, orgRes)), &orgOut); err != nil {
		t.Fatalf("unmarshal orgOut: %v", err)
	}
	if orgOut.Total != 1 || orgOut.Organizaciones[0].ID != "medio-ambiente" {
		t.Fatalf("unexpected GeoNode1 organizations: %+v", orgOut)
	}
}

func TestFederatedMixedCKANDKANGeoNode(t *testing.T) {
	t.Parallel()

	ckanSrv := newTestMultiServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"result":{"count":1,"results":[{"id":"ck-1","name":"ck-1","title":"CKAN DS","resources":[]}]}}`))
	})
	defer ckanSrv.Close()

	gn2Srv := newTestMultiServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"total":1,"datasets":[{"pk":"100","name":"gn2-ds","title":"GeoNode2 DS","subtype":"vector"}]}`))
	})
	defer gn2Srv.Close()

	gn1Srv := newTestMultiServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"meta":{"total_count":1},"objects":[{"id":200,"title":"GeoNode1 DS","detail_url":"/layers/geonode%3Agn1"}]}`))
	})
	defer gn1Srv.Close()

	hc := client.New(client.Options{AllowPrivatePreviewHosts: true})
	prov := NewCKANProvider(hc, []CKANPortal{
		{ID: "datamx", Nombre: "Datamx", Plataforma: PlatformCKAN, Ambito: "nacional", BaseURL: ckanSrv.URL},
		{ID: "sedatu", Nombre: "IDE SEDATU", Plataforma: PlatformGeoNode2, Ambito: "federal", BaseURL: gn2Srv.URL},
		{ID: "sieg_cdmx", Nombre: "SIEG CDMX", Plataforma: PlatformGeoNode1, Ambito: "estatal", BaseURL: gn1Srv.URL},
	}, CKANOptions{DefaultFormat: format.FormatJSON})

	res := prov.handleSearchDatasets(context.Background(), SearchDatasetsInput{Formato: "json"})
	if res.IsError {
		t.Fatalf("expected federated search success, got: %s", firstText(t, res))
	}
	var out SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, res)), &out); err != nil {
		t.Fatalf("unmarshal out: %v", err)
	}
	if out.Total != 3 || len(out.Conjuntos) != 3 {
		t.Fatalf("expected 3 federated results across CKAN + GeoNode2 + GeoNode1, got total=%d len=%d", out.Total, len(out.Conjuntos))
	}
}

func TestGeoNode2ExternalOWSURLResolution(t *testing.T) {
	t.Parallel()

	owsSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/geoserver/ows" && r.URL.Query().Get("outputFormat") == "csv" {
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			_, _ = w.Write([]byte("FID,tipo,altura\nluminarias_re.1,Luminaria,591.3\n"))
			return
		}
		http.NotFound(w, r)
	})
	defer owsSrv.Close()

	gnSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v2/datasets/21660" {
			_, _ = w.Write([]byte(`{"dataset":{"pk":"21660","name":"luminarias_re","alternate":"geonode:luminarias_re","title":"Luminarias Monterrey","subtype":"vector","ows_url":"` + owsSrv.URL + `/geoserver/ows"}}`))
			return
		}
		http.NotFound(w, r)
	})
	defer gnSrv.Close()

	hc := client.New(client.Options{AllowPrivatePreviewHosts: true})
	prov := NewCKANProvider(hc, []CKANPortal{
		{ID: "monterrey_ide", Nombre: "ADMIDE Monterrey", Plataforma: PlatformGeoNode2, Ambito: "municipal", BaseURL: gnSrv.URL},
	}, CKANOptions{DefaultFormat: format.FormatJSON})

	prevRes := prov.handlePreviewResource(context.Background(), PreviewResourceInput{
		RecursoID: "monterrey_ide:21660-csv",
		Formato:   "json",
	})
	if prevRes.IsError {
		t.Fatalf("expected external ows_url WFS CSV preview success, got: %s", firstText(t, prevRes))
	}
	var out PreviewResourceOutput
	if err := json.Unmarshal([]byte(firstText(t, prevRes)), &out); err != nil {
		t.Fatalf("unmarshal preview: %v", err)
	}
	if !strings.HasPrefix(out.URL, owsSrv.URL+"/geoserver/ows?") || out.Mostradas != 1 {
		t.Fatalf("expected preview routed to external OWS server %s, got url=%q rows=%d", owsSrv.URL, out.URL, out.Mostradas)
	}
}
