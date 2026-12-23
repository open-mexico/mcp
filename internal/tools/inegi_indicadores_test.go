package tools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
)

func TestINEGIIndicadoresProviderEndToEnd(t *testing.T) {
	const testToken = "29bcfb40-0000-4000-8000-testtoken123"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if !strings.HasSuffix(r.URL.Path, "/"+testToken) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`["ErrorInfo:Token invalido"]`))
			return
		}
		path := strings.TrimSuffix(r.URL.Path, "/"+testToken)
		switch path {
		case "/app/api/indicadores/desarrolladores/jsonxml/INDICATOR/1002000001/es/00/true/BISE/2.0":
			_, _ = w.Write([]byte(`{"Header":{"Name":"Datos compactos BISE","Email":"atencion.usuarios@inegi.org.mx"},"Series":[{"INDICADOR":"1002000001","FREQ":"7","TOPIC":"123","UNIT":"151","UNIT_MULT":"","NOTE":"1398","SOURCE":"2,3","LASTUPDATE":"24/09/2026 12:00:00 a. m.","OBSERVATIONS":[{"TIME_PERIOD":"2025","OBS_VALUE":"130911314.00000000000000000000","OBS_STATUS":"3","COBER_GEO":"00"}]}]}`))
		case "/app/api/indicadores/desarrolladores/jsonxml/INDICATOR/999888/es/00/false/BISE/2.0":
			// Simulate INEGI HTTP 400 ErrorCode:100 when querying a BIE-only indicator against BISE.
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`["ErrorInfo:No se encontraron resultados","ErrorDetails:No se encontraron resultados","ErrorCode:100"]`))
		case "/app/api/indicadores/desarrolladores/jsonxml/INDICATOR/999888/es/00/false/BIE-BISE/2.0":
			_, _ = w.Write([]byte(`{"Header":{"Name":"Datos compactos BIE"},"Series":[{"INDICADOR":"999888","FREQ":"8","TOPIC":"55","UNIT":"1051","LASTUPDATE":"09/12/2026","OBSERVATIONS":[{"TIME_PERIOD":"2026/09","OBS_VALUE":"146.1000000000","OBS_STATUS":"3","COBER_GEO":"00"},{"TIME_PERIOD":"2026/10","OBS_VALUE":"147.2500000000","OBS_STATUS":"3","COBER_GEO":"00"},{"TIME_PERIOD":"2026/11","OBS_VALUE":"148.1760000000","OBS_STATUS":"3","COBER_GEO":"00"}]}]}`))
		case "/app/api/indicadores/desarrolladores/jsonxml/CL_INDICATOR/999888/es/BIE-BISE/2.0":
			_, _ = w.Write([]byte(`{"id":"CL_INDICATOR","CODE":[{"value":"999888","Description":"Índice de prueba BIE"}]}`))
		case "/app/api/indicadores/desarrolladores/jsonxml/CL_UNIT/1051/es/BIE-BISE/2.0":
			_, _ = w.Write([]byte(`{"id":"CL_UNIT","CODE":[{"value":"1051","Description":"Índice base 2018=100"}]}`))
		case "/app/api/indicadores/desarrolladores/jsonxml/CL_INDICATOR/1002000001/es/BISE/2.0":
			_, _ = w.Write([]byte(`{"id":"CL_INDICATOR","CODE":[{"value":"1002000001","Description":"Población total"}]}`))
		case "/app/api/indicadores/desarrolladores/jsonxml/CL_UNIT/151/es/BISE/2.0":
			_, _ = w.Write([]byte(`{"id":"CL_UNIT","CODE":[{"value":"151","Description":"Personas"}]}`))
		case "/app/api/indicadores/desarrolladores/jsonxml/CL_FREQ/7/es/BISE/2.0":
			_, _ = w.Write([]byte(`{"id":"CL_FREQ","CODE":[{"value":"7","Description":"Quinquenal"}]}`))
		case "/app/api/indicadores/desarrolladores/jsonxml/CL_TOPIC/123/es/BISE/2.0":
			_, _ = w.Write([]byte(`{"id":"CL_TOPIC","CODE":[{"value":"123","Description":"Población"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`not found`))
		}
	}))
	defer srv.Close()

	hc := client.New(client.Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		CacheTTL:                 time.Minute,
		CacheMaxEntries:          50,
		AllowPrivatePreviewHosts: true,
	})
	prov := NewINEGIIndicadoresProvider(hc, INEGIIndicadoresOptions{
		BaseURL:       srv.URL,
		Token:         testToken,
		DefaultFormat: format.FormatTOON,
	})

	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0.0"}, nil)
	if err := prov.Register(mcpSrv); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	// 1. Local zero-network catalog search across formats.
	for _, fmtName := range []string{"toon", "json", "markdown"} {
		catRes := prov.handleSearchCatalog(context.Background(), nil, INEGIIndicadoresCatalogInput{
			Busqueda: "inflacion",
			Fuente:   "BIE",
			Formato:  fmtName,
		})
		if catRes.IsError {
			t.Fatalf("catalog search (%s) failed: %+v", fmtName, catRes)
		}
		txt := catRes.Content[0].(*mcp.TextContent).Text
		if !strings.Contains(txt, "910392") {
			t.Fatalf("expected INPC 910392 in %s catalog output, got:\n%s", fmtName, txt)
		}
	}

	// 2. BISE recent query trims 20-decimal trailing zeroes cleanly.
	biseRes := prov.handleQueryIndicator(context.Background(), nil, INEGIConsultarIndicadorInput{
		Indicadores: "1002000001",
		Formato:     "toon",
	})
	if biseRes.IsError {
		t.Fatalf("BISE query failed: %+v", biseRes)
	}
	biseTxt := biseRes.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(biseTxt, "130911314") || strings.Contains(biseTxt, "130911314.0000") {
		t.Fatalf("expected clean integer 130911314 without trailing zeroes, got:\n%s", biseTxt)
	}

	// 3. Auto-fallback from BISE (HTTP 400 ErrorCode:100) to BIE-BISE + observation cap + CL_INDICATOR enrichment.
	recFalse := false
	limTwo := 2
	bieRes := prov.handleQueryIndicator(context.Background(), nil, INEGIConsultarIndicadorInput{
		Indicadores:         "999888",
		Recientes:           &recFalse,
		LimiteObservaciones: &limTwo,
		Formato:             "markdown",
	})
	if bieRes.IsError {
		t.Fatalf("auto BIE-BISE fallback query failed: %+v", bieRes)
	}
	bieTxt := bieRes.Content[0].(*mcp.TextContent).Text
	for _, want := range []string{"BIE-BISE", "Índice de prueba BIE", "148.176", "2026/11", "2 más recientes de 3 totales"} {
		if !strings.Contains(bieTxt, want) {
			t.Errorf("expected %q in BIE-BISE markdown output, got:\n%s", want, bieTxt)
		}
	}
	if strings.Contains(bieTxt, "2026/09") {
		t.Errorf("expected oldest observation 2026/09 truncated when limite_observaciones=2, got:\n%s", bieTxt)
	}

	// 4. Metadata lookup resolves CL_INDICATOR, CL_UNIT, CL_FREQ, CL_TOPIC.
	metaRes := prov.handleIndicatorMetadata(context.Background(), nil, INEGIMetadatosIndicadorInput{
		IDIndicador: "1002000001",
		Formato:     "json",
	})
	if metaRes.IsError {
		t.Fatalf("metadata lookup failed: %+v", metaRes)
	}
	metaTxt := metaRes.Content[0].(*mcp.TextContent).Text
	for _, want := range []string{"Población total", "Personas", "Quinquenal", "Población", "130911314"} {
		if !strings.Contains(metaTxt, want) {
			t.Errorf("expected %q in metadata JSON output, got:\n%s", want, metaTxt)
		}
	}

	// 5. Rejected token never leaks secret token value in tool error.
	badProv := NewINEGIIndicadoresProvider(hc, INEGIIndicadoresOptions{
		BaseURL: srv.URL,
		Token:   "wrong-secret-token-value",
	})
	errRes := badProv.handleQueryIndicator(context.Background(), nil, INEGIConsultarIndicadorInput{Indicadores: "1002000001"})
	if !errRes.IsError {
		t.Fatal("expected IsError on unauthorized token")
	}
	errTxt := errRes.Content[0].(*mcp.TextContent).Text
	if strings.Contains(errTxt, "wrong-secret-token-value") || strings.Contains(errTxt, testToken) {
		t.Fatalf("error output leaked token: %s", errTxt)
	}

	// 6. Resource, Prompt, Completion & CacheTTL check.
	if ttl, ok := prov.ResourceCacheTTLMs(INEGIIndicadoresCatalogResourceURI); !ok || ttl != denueCatalogCache {
		t.Fatalf("unexpected ResourceCacheTTLMs: ttl=%d ok=%v", ttl, ok)
	}
	resOut, err := prov.handleReadCatalogResource(context.Background(), nil)
	if err != nil || len(resOut.Contents) == 0 || !strings.Contains(resOut.Contents[0].Text, "1002000001") {
		t.Fatalf("catalog resource read failed: err=%v res=%+v", err, resOut)
	}
	promptOut, err := prov.handlePromptAnalizarIndicador(context.Background(), &mcp.GetPromptRequest{
		Params: &mcp.GetPromptParams{Arguments: map[string]string{"tema_o_indicador": "inflación", "area_geografica": "09"}},
	})
	if err != nil || len(promptOut.Messages) == 0 {
		t.Fatalf("prompt failed: err=%v out=%+v", err, promptOut)
	}
	compOut, err := prov.Complete(context.Background(), &mcp.CompleteRequest{
		Params: &mcp.CompleteParams{
			Ref:      &mcp.CompleteReference{Type: "ref/prompt", Name: promptAnalizarIndicadorINEGI},
			Argument: mcp.CompleteParamsArgument{Name: "area_geografica", Value: "jal"},
		},
	})
	if err != nil || compOut == nil || len(compOut.Completion.Values) == 0 || compOut.Completion.Values[0] != "14" {
		t.Fatalf("expected Jalisco '14' completion, got err=%v out=%+v", err, compOut)
	}
}
