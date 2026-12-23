package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
)

func TestDKAN2SearchOrderPaginationAndFilters(t *testing.T) {
	var gotQueries []string
	srv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/1/search" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		gotQueries = append(gotQueries, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")

		q := r.URL.Query()
		if q.Get("fulltext") == "vacio" {
			_, _ = w.Write([]byte(`{"total":0,"results":[]}`))
			return
		}
		if q.Get("page") == "1" && q.Get("page-size") == "3" && q.Get("fulltext") == "" {
			// Object map with deliberate non-alphabetical key order to verify order preservation.
			_, _ = w.Write([]byte(`{
				"total":"10",
				"results":{
					"dkan_dataset/zzz-1":{"identifier":"zzz-1","title":"Primero","description":"<p>Texto <b>HTML</b> &amp; datos</p>","modified":"2026-12-01T00:00:00+00:00","publisher":{"name":"SEDIF"},"keyword":["salud"],"distribution":[{"title":"CSV 1","format":"csv","downloadURL":"https://datos.test/1.csv"}]},
					"dkan_dataset/aaa-2":{"identifier":"aaa-2","title":"Segundo","description":"Desc 2","modified":"2026-11-01T00:00:00+00:00"},
					"dkan_dataset/mmm-3":{"identifier":"mmm-3","title":"Tercero","description":"Desc 3","modified":"2026-10-01T00:00:00+00:00"}
				}
			}`))
			return
		}
		_, _ = w.Write([]byte(`{
			"total":"2",
			"results":{
				"dkan_dataset/d-1":{"identifier":"d-1","title":"Salud 1","modified":"2026-09-01T00:00:00+00:00"},
				"dkan_dataset/d-2":{"identifier":"d-2","title":"Salud 2","modified":"2026-08-01T00:00:00+00:00"}
			}
		}`))
	})

	hc := client.New(client.Options{Timeout: 2 * time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	provider := NewCKANProvider(hc, []CKANPortal{
		{ID: "puebla", Nombre: "Puebla", Plataforma: PlatformDKAN2, BaseURL: srv.URL},
	}, CKANOptions{DefaultFormat: format.FormatJSON})

	// 1. Empty query defaults to sort=modified&sort-order=desc (Puebla Estatal workaround) + preserves object key order + unaligned offset.
	res := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Limite: intRef(2), Inicio: intRef(1)})
	if res.IsError {
		t.Fatalf("DKAN2 empty search failed: %s", firstText(t, res))
	}
	var out SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, res)), &out); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if out.Total != 10 || out.Mostrados != 2 || !out.HayMas || out.SiguienteInicio == nil || *out.SiguienteInicio != 3 {
		t.Fatalf("unexpected DKAN2 pagination output: %+v", out)
	}
	if out.Conjuntos[0].ID != "aaa-2" || out.Conjuntos[1].ID != "mmm-3" {
		t.Fatalf("expected preserved key order [aaa-2 mmm-3], got [%s %s]", out.Conjuntos[0].ID, out.Conjuntos[1].ID)
	}
	if !strings.Contains(gotQueries[0], "sort=modified") || !strings.Contains(gotQueries[0], "sort-order=desc") {
		t.Fatalf("expected default sort=modified&sort-order=desc, got %q", gotQueries[0])
	}

	// 2. Empty PHP array results: [] with numeric total.
	emptyRes := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Consulta: "vacio"})
	if emptyRes.IsError {
		t.Fatalf("DKAN2 empty array failed: %s", firstText(t, emptyRes))
	}
	var emptyOut SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, emptyRes)), &emptyOut); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if emptyOut.Total != 0 || len(emptyOut.Conjuntos) != 0 {
		t.Fatalf("expected empty DKAN2 result, got %+v", emptyOut)
	}

	// 3. Filters: fulltext, publisher__name, keyword, and sort mapping.
	filtRes := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{
		Consulta:     "salud",
		Organizacion: "sedif",
		Etiqueta:     "salud",
		Orden:        "metadata_created asc",
		Limite:       intRef(2),
		Inicio:       intRef(0),
	})
	if filtRes.IsError {
		t.Fatalf("DKAN2 filtered search failed: %s", firstText(t, filtRes))
	}
	lastQ := gotQueries[len(gotQueries)-1]
	for _, needle := range []string{"fulltext=salud", "publisher__name=sedif", "keyword=salud", "sort=issued", "sort-order=asc", "page=1", "page-size=2"} {
		if !strings.Contains(lastQ, needle) {
			t.Errorf("expected DKAN2 query param %q in %q", needle, lastQ)
		}
	}

	// 4. Verify HTML stripping in summary description.
	alignRes := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Limite: intRef(3), Inicio: intRef(0)})
	if alignRes.IsError {
		t.Fatalf("DKAN2 aligned search failed: %s", firstText(t, alignRes))
	}
	var alignOut SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, alignRes)), &alignOut); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if alignOut.Conjuntos[0].Descripcion != "Texto HTML & datos" {
		t.Fatalf("expected stripped HTML description, got %q", alignOut.Conjuntos[0].Descripcion)
	}
}

func TestDKAN2DetailResourceAndDatastorePreview(t *testing.T) {
	var baseURL string
	srv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/1/metastore/schemas/dataset/items/ds-puebla":
			if r.URL.Query().Get("show-reference-ids") != "true" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var dists strings.Builder
			dists.WriteByte('[')
			for i := range 30 {
				if i > 0 {
					dists.WriteByte(',')
				}
				fmt.Fprintf(&dists, `{"identifier":"dist-%d","data":{"title":"Rec %d","format":"csv","description":"<p>D%d</p>","downloadURL":"%s/data.csv"}}`, i, i, i, baseURL)
			}
			dists.WriteByte(']')
			_, _ = fmt.Fprintf(w, `{
				"identifier":"ds-puebla",
				"title":"Hospitales Puebla",
				"description":"<p>Red\u202e estatal<br/>2026</p>",
				"issued":"2025-01-14T06:00:00+00:00",
				"modified":"2026-06-01T06:00:00+00:00",
				"license":"http://datos.gob.mx/libreuso.mx",
				"publisher":{"identifier":"pub-1","data":{"name":"SEDIF"}},
				"keyword":[{"identifier":"k-1","data":"salud"}],
				"distribution":%s
			}`, dists.String())
		case "/api/1/metastore/schemas/dataset/items/no-existe":
			w.WriteHeader(http.StatusNotFound)
		case "/api/1/metastore/schemas/distribution/items/dist-ds":
			_, _ = fmt.Fprintf(w, `{"identifier":"dist-ds","data":{"title":"Tabla DS","format":"csv","downloadURL":"%s/data.csv"}}`, baseURL)
		case "/api/1/metastore/schemas/distribution/items/dist-csv":
			_, _ = fmt.Fprintf(w, `{"identifier":"dist-csv","data":{"title":"Solo CSV","format":"csv","downloadURL":"%s/data.csv"}}`, baseURL)
		case "/api/1/datastore/query/dist-ds":
			_, _ = w.Write([]byte(`{
				"count": 14,
				"results": [{"municipio":"Puebla","valor":"42"}],
				"schema": {"dist-ds":{"fields":{"valor":{"type":"text"},"municipio":{"type":"text"}}}}
			}`))
		case "/api/1/datastore/query/dist-csv":
			w.WriteHeader(http.StatusNotFound)
		case "/data.csv":
			w.Header().Set("Content-Type", "text/csv")
			_, _ = w.Write([]byte("col_a,col_b\nuno,dos\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	baseURL = srv.URL

	hc := client.New(client.Options{Timeout: 2 * time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	provider := NewCKANProvider(hc, []CKANPortal{
		{ID: "puebla", Nombre: "Puebla", Plataforma: PlatformDKAN2, BaseURL: srv.URL},
	}, CKANOptions{DefaultFormat: format.FormatJSON})

	// 1. Dataset detail with show-reference-ids, HTML/Unicode sanitization, and max_recursos truncation.
	res := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "ds-puebla"})
	if res.IsError {
		t.Fatalf("DKAN2 detail failed: %s", firstText(t, res))
	}
	var detail DatasetDetailOutput
	if err := json.Unmarshal([]byte(firstText(t, res)), &detail); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if detail.TotalRecursos != 30 || detail.RecursosMostrados != 25 || !detail.RecursosTruncados {
		t.Fatalf("unexpected truncation: %+v", detail)
	}
	if detail.Organizacion != "SEDIF" || detail.Etiquetas[0] != "salud" || detail.Actualizado != "2026-06-01" {
		t.Fatalf("unexpected metadata: %+v", detail)
	}
	if strings.Contains(detail.Descripcion, "\u202e") || strings.Contains(detail.Descripcion, "<p>") {
		t.Fatalf("description not sanitized: %q", detail.Descripcion)
	}

	// 2. MCP resource template mexico://conjunto/puebla/ds-puebla works identically.
	rr, err := provider.handleReadDatasetTemplate(context.Background(), &mcp.ReadResourceRequest{
		Params: &mcp.ReadResourceParams{URI: "mexico://conjunto/puebla/ds-puebla"},
	})
	if err != nil || len(rr.Contents) != 1 || !strings.Contains(rr.Contents[0].Text, "Hospitales Puebla") {
		t.Fatalf("DKAN2 resource template failed: err=%v res=%+v", err, rr)
	}

	// 3. 404 returns Spanish not-found error.
	nfRes := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "no-existe"})
	if !nfRes.IsError || !strings.Contains(firstText(t, nfRes), "no se encontró") {
		t.Fatalf("expected Spanish 404, got %+v", nfRes)
	}

	// 4. Datastore preview preserves schema field order ("valor", "municipio") and warns on consulta.
	dsPrev := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "dist-ds", Limite: intRef(1), Consulta: "puebla"})
	if dsPrev.IsError {
		t.Fatalf("DKAN2 datastore preview failed: %s", firstText(t, dsPrev))
	}
	var dsOut PreviewResourceOutput
	if err := json.Unmarshal([]byte(firstText(t, dsPrev)), &dsOut); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if dsOut.Origen != "datastore" || dsOut.Total == nil || *dsOut.Total != 14 {
		t.Fatalf("unexpected datastore preview: %+v", dsOut)
	}
	if dsOut.Columnas[0] != "valor" || dsOut.Columnas[1] != "municipio" {
		t.Fatalf("expected schema field order [valor municipio], got %v", dsOut.Columnas)
	}
	if !strings.Contains(dsOut.Aviso, "consulta") {
		t.Fatalf("expected notice about ignored consulta filter, got %q", dsOut.Aviso)
	}

	// 5. Datastore 404 gracefully falls back to direct CSV FetchPrefix.
	csvPrev := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "dist-csv"})
	if csvPrev.IsError {
		t.Fatalf("DKAN2 CSV fallback failed: %s", firstText(t, csvPrev))
	}
	var csvOut PreviewResourceOutput
	if err := json.Unmarshal([]byte(firstText(t, csvPrev)), &csvOut); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if csvOut.Origen != "descarga_acotada" || csvOut.Columnas[0] != "col_a" || csvOut.Filas[0][0] != "uno" {
		t.Fatalf("unexpected CSV fallback output: %+v", csvOut)
	}
}

func TestDKAN2SSRFBlocksLegacyLocalhostDownloadURL(t *testing.T) {
	srv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/1/metastore/schemas/distribution/items/dist-local":
			_, _ = w.Write([]byte(`{"identifier":"dist-local","data":{"title":"Legacy","format":"csv","downloadURL":"http://127.0.0.1:8000/legacy.csv"}}`))
		case "/api/1/datastore/query/dist-local":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	// Explicit AllowPrivatePreviewHosts: false to verify SSRF blocking on preview downloads.
	hc := client.New(client.Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		AllowPrivatePreviewHosts: false,
		AllowedLoopbackHosts:     []string{strings.TrimPrefix(srv.URL, "http://")},
	})
	provider := NewCKANProvider(hc, []CKANPortal{
		{ID: "puebla_capital", Nombre: "Puebla Capital", Plataforma: PlatformDKAN2, BaseURL: srv.URL},
	}, CKANOptions{DefaultFormat: format.FormatJSON})

	res := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "dist-local"})
	if !res.IsError || !strings.Contains(firstText(t, res), "no está permitida") {
		t.Fatalf("expected SSRF block for legacy localhost downloadURL, got %+v", res)
	}
}

func TestDKAN1SearchDetailPreviewAndCaching(t *testing.T) {
	var listHits, dsHits atomic.Int32
	var baseURL string
	srv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/3/action/current_package_list_with_resources":
			listHits.Add(1)
			_, _ = w.Write([]byte(`{
				"success": true,
				"result": [[
					{
						"id": "z-1",
						"name": "investigacion-zapopan",
						"title": "Procedimientos de Investigación",
						"notes": "<p>Datos de <b>Zapopan</b>.</p>",
						"metadata_created": "Mar, 10/18/2022 - 17:11",
						"metadata_modified": "Lun, 12/14/2026 - 09:45",
						"organization": {"name": "contraloria", "title": "Contraloría"},
						"tags": [{"name": "transparencia", "display_name": "Transparencia"}],
						"resources": [{"id": "rz-1", "name": "Tabla 2026", "format": "csv", "url": "` + baseURL + `/z.csv"}]
					},
					{
						"id": "z-2",
						"name": "obras-publicas",
						"title": "Obras Públicas",
						"notes": "Infraestructura municipal.",
						"metadata_modified": "Mié, 01/05/2025 - 10:00",
						"organization": {"name": "obras", "title": "Obras"},
						"tags": [{"name": "ciudad", "display_name": "Ciudad"}],
						"resources": []
					}
				]]
			}`))
		case "/api/3/action/package_show":
			if r.URL.Query().Get("id") == "no-existe" {
				_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"success": true,
				"result": [{
					"id": "z-1",
					"name": "investigacion-zapopan",
					"title": "Procedimientos de Investigación",
					"notes": "<p>Detalle</p>",
					"metadata_modified": "Lun, 12/14/2026 - 09:45",
					"resources": [{"id": "rz-1", "name": "Tabla 2026", "format": "csv", "size": "10.03 KB", "last_modified": "Date changed Lun, 12/14/2026 - 09:01", "url": "` + baseURL + `/z.csv"}]
				}]
			}`))
		case "/api/3/action/resource_show":
			_, _ = fmt.Fprintf(w, `{"success":true,"result":{"id":"rz-1","name":"Tabla 2026","format":"csv","url":"%s/z.csv"}}`, baseURL)
		case "/api/action/datastore/search.json":
			dsHits.Add(1)
			_, _ = w.Write([]byte(`{"sql":"SELECT...","error":{"message":"Table doesn't exist"}}`))
		case "/z.csv":
			w.Header().Set("Content-Type", "text/csv")
			_, _ = w.Write([]byte("area,total\nContraloria,12\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	baseURL = srv.URL

	hc := client.New(client.Options{Timeout: 2 * time.Second, MaxAttempts: 1, CacheTTL: time.Minute, CacheMaxEntries: 20, AllowPrivatePreviewHosts: true})
	provider := NewCKANProvider(hc, []CKANPortal{
		{ID: "zapopan", Nombre: "Zapopan", Plataforma: PlatformDKAN1, BaseURL: srv.URL},
	}, CKANOptions{DefaultFormat: format.FormatJSON})

	// 1. Accent-insensitive search + org + tag filters + caching.
	res1 := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{
		Consulta:     "investigacion",
		Organizacion: "contraloria",
		Etiqueta:     "transparencia",
	})
	if res1.IsError {
		t.Fatalf("DKAN1 search failed: %s", firstText(t, res1))
	}
	var out1 SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, res1)), &out1); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if out1.Total != 1 || out1.Conjuntos[0].ID != "z-1" || out1.Conjuntos[0].Actualizado != "2026-12-14" {
		t.Fatalf("unexpected DKAN1 search output: %+v", out1)
	}
	if out1.Conjuntos[0].Descripcion != "Datos de Zapopan." {
		t.Fatalf("expected stripped HTML description, got %q", out1.Conjuntos[0].Descripcion)
	}

	// Second query reuses cached package list.
	res2 := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Orden: "metadata_modified asc", Limite: intRef(1)})
	if res2.IsError {
		t.Fatalf("DKAN1 sorted search failed: %s", firstText(t, res2))
	}
	var out2 SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, res2)), &out2); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if listHits.Load() != 1 {
		t.Fatalf("expected cached package list (1 hit), got %d", listHits.Load())
	}
	if out2.Conjuntos[0].ID != "z-2" {
		t.Fatalf("expected oldest dataset z-2 first, got %s", out2.Conjuntos[0].ID)
	}

	// 2. Detail unwraps 1-element array and normalizes Drupal dates.
	detRes := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "z-1"})
	if detRes.IsError {
		t.Fatalf("DKAN1 detail failed: %s", firstText(t, detRes))
	}
	var detail DatasetDetailOutput
	if err := json.Unmarshal([]byte(firstText(t, detRes)), &detail); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if detail.Actualizado != "2026-12-14" || detail.Recursos[0].Actualizado != "2026-12-14" {
		t.Fatalf("expected normalized Drupal dates, got detail=%q res=%q", detail.Actualizado, detail.Recursos[0].Actualizado)
	}

	nfRes := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "no-existe"})
	if !nfRes.IsError || !strings.Contains(firstText(t, nfRes), "no se encontró") {
		t.Fatalf("expected not-found for empty array, got %+v", nfRes)
	}

	// 3. Datastore error falls back to direct CSV FetchPrefix and does not cache the error.
	for range 2 {
		prev := provider.handlePreviewResource(context.Background(), PreviewResourceInput{RecursoID: "rz-1"})
		if prev.IsError {
			t.Fatalf("DKAN1 CSV fallback failed: %s", firstText(t, prev))
		}
		var prevOut PreviewResourceOutput
		if err := json.Unmarshal([]byte(firstText(t, prev)), &prevOut); err != nil {
			t.Fatalf("unmarshal failed: %v", err)
		}
		if prevOut.Origen != "descarga_acotada" || prevOut.Filas[0][0] != "Contraloria" {
			t.Fatalf("unexpected DKAN1 preview fallback: %+v", prevOut)
		}
	}
	if dsHits.Load() != 2 {
		t.Fatalf("expected DKAN1 datastore error NOT to be cached (2 hits), got %d", dsHits.Load())
	}
}

func TestMixedCKANAndDKANFederatedSearchAndAutoResolve(t *testing.T) {
	tr := initTestSentry(t)

	ckanSrv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/3/action/package_search":
			_, _ = w.Write([]byte(`{"success":true,"result":{"count":5,"results":[{"id":"c-1","name":"ckan-ds","title":"CKAN DS","resources":[]}]}}`))
		case "/api/3/action/package_show":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	dkan2Srv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/1/search":
			_, _ = w.Write([]byte(`{"total":"7","results":{"dkan_dataset/d2-1":{"identifier":"d2-1","title":"DKAN2 DS"}}}`))
		case "/api/1/metastore/schemas/dataset/items/d2-1":
			_, _ = w.Write([]byte(`{"identifier":"d2-1","title":"DKAN2 DS","description":"Detalle DKAN2"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	dkan1Srv := newTestMultiServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/3/action/current_package_list_with_resources":
			_, _ = w.Write([]byte(`{"success":true,"result":[[{"id":"d1-1","name":"dkan1-ds","title":"DKAN1 DS","resources":[]}]]}`))
		case "/api/3/action/package_show":
			_, _ = w.Write([]byte(`{"success":true,"result":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	brokenSrv := newTestMultiServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})

	portals := []CKANPortal{
		{ID: "datamx", Nombre: "Datamx", Plataforma: PlatformCKAN, BaseURL: ckanSrv.URL},
		{ID: "puebla", Nombre: "Puebla", Plataforma: PlatformDKAN2, BaseURL: dkan2Srv.URL},
		{ID: "zapopan", Nombre: "Zapopan", Plataforma: PlatformDKAN1, BaseURL: dkan1Srv.URL},
		{ID: "fallo", Nombre: "Fallo", Plataforma: PlatformDKAN2, BaseURL: brokenSrv.URL},
	}

	hc := client.New(client.Options{Timeout: 2 * time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	provider := NewCKANProvider(hc, portals, CKANOptions{DefaultFormat: format.FormatJSON, FederatedTimeout: 2 * time.Second})

	// 1. Mixed federated search interleaves all 3 platforms and isolates partial error without Sentry.
	res := provider.handleSearchDatasets(context.Background(), SearchDatasetsInput{Limite: intRef(3)})
	if res.IsError {
		t.Fatalf("mixed federated search failed: %s", firstText(t, res))
	}
	var out SearchDatasetsOutput
	if err := json.Unmarshal([]byte(firstText(t, res)), &out); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if out.PortalesConsultados != 4 || out.PortalesExitosos != 3 || out.Total != 13 || len(out.ErroresPortales) != 1 {
		t.Fatalf("unexpected mixed federated summary: %+v", out)
	}
	if out.Conjuntos[0].Portal != "datamx" || out.Conjuntos[1].Portal != "puebla" || out.Conjuntos[2].Portal != "zapopan" {
		t.Fatalf("expected round-robin across [datamx puebla zapopan], got %+v", out.Conjuntos)
	}
	if tr.count() != 0 {
		t.Fatalf("expected 0 Sentry events on partial failure, got %d", tr.count())
	}

	// 2. Auto-resolve locates DKAN 2 dataset across mixed platforms.
	detRes := provider.handleGetDataset(context.Background(), GetDatasetInput{ID: "d2-1"})
	if detRes.IsError {
		t.Fatalf("mixed auto-resolve failed: %s", firstText(t, detRes))
	}
	var detail DatasetDetailOutput
	if err := json.Unmarshal([]byte(firstText(t, detRes)), &detail); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if detail.Portal != "puebla" || detail.ID != "d2-1" {
		t.Fatalf("unexpected auto-resolved dataset: %+v", detail)
	}
}
