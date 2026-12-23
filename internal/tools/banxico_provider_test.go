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

func TestBanxicoSIEProviderEndToEnd(t *testing.T) {
	const validBMXToken = "dee2446e0000111122223333444455556666777788889999aaaabbbbccccbe51"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		tok := r.Header.Get("Bmx-Token")
		if tok == "rate-limited-token-123456" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"url":"https://www.banxico.org.mx/SieAPIRest/service/v1/limites","mensaje":"Límite excedido","detalle":"Máximo 80 consultas por minuto.","secondsToReset":42}}`))
			return
		}
		if tok != validBMXToken {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"url":"https://www.banxico.org.mx/SieAPIRest/service/v1/token","mensaje":"Token inválido","detalle":"El token enviado no es válido, favor de verificar."}}`))
			return
		}

		switch r.URL.Path {
		case "/SieAPIRest/service/v1/series/SF43718,SF61745/datos/oportuno":
			_, _ = w.Write([]byte(`{"bmx":{"series":[{"idSerie":"SF43718","titulo":"Tipo de cambio                                          Pesos por dólar E.U.A. FIX","datos":[{"fecha":"22/12/2026","dato":"19.9640"}]},{"idSerie":"SF61745","titulo":"Tasa objetivo","datos":[{"fecha":"23/12/2026","dato":"6.2500"}]}]}}`))
		case "/SieAPIRest/service/v1/series/SP1/datos/oportuno":
			if r.URL.Query().Get("incremento") != "PorcAnual" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"bmx":{"series":[{"idSerie":"SP1","titulo":"INPC General","incrementos":"PorcAnual","datos":[{"fecha":"01/11/2026","dato":"3.88"}]}]}}`))
		case "/SieAPIRest/service/v1/series/SF43718/datos/2026-12-01/2026-12-05":
			_, _ = w.Write([]byte(`{"bmx":{"series":[{"idSerie":"SF43718","titulo":"Tipo de cambio FIX","datos":[{"fecha":"01/12/2026","dato":"19.6533"},{"fecha":"02/12/2026","dato":"N/E"},{"fecha":"03/12/2026","dato":"19.7200"},{"fecha":"04/12/2026","dato":"19.8100"}]}]}}`))
		case "/SieAPIRest/service/v1/series/SF43718,SP68257":
			_, _ = w.Write([]byte(`{"bmx":{"series":[{"idSerie":"SF43718","titulo":"Tipo de cambio     Pesos por dólar","periodicidad":"Diaria","cifra":"Tipo de Cambio","unidad":"Pesos por Dólar","fechaInicio":"13/11/1991","fechaFin":"22/12/2026","versionada":false},{"idSerie":"SP68257","titulo":"Valor de UDIS","periodicidad":"Diaria","cifra":"Unidades de Inversión","unidad":"Pesos por UDI","fechaInicio":"04/04/1995","fechaFin":"25/12/2026","versionada":true}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"mensaje":"No encontrado"}}`))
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
	prov := NewBanxicoSIEProvider(hc, BanxicoSIEOptions{
		BaseURL:       srv.URL,
		Token:         validBMXToken,
		DefaultFormat: format.FormatTOON,
	})

	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0.0"}, nil)
	if err := prov.Register(mcpSrv); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	// 1. Local catalog search across all 3 formats.
	for _, fmtName := range []string{"toon", "json", "markdown"} {
		res := prov.handleSearchCatalog(context.Background(), nil, BanxicoCatalogInput{
			Busqueda:  "fix dolar",
			Categoria: "tipo_cambio",
			Formato:   fmtName,
		})
		if res.IsError {
			t.Fatalf("catalog (%s) failed: %+v", fmtName, res)
		}
		if !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "SF43718") {
			t.Fatalf("expected SF43718 in %s catalog output", fmtName)
		}
	}

	// 2. Datos oportunos collapses Banxico's 40 consecutive spaces in titulo and returns multiple series.
	opRes := prov.handleDatosOportunos(context.Background(), nil, BanxicoOportunoInput{
		Series:  "sf43718, sf61745",
		Formato: "markdown",
	})
	if opRes.IsError {
		t.Fatalf("oportuno failed: %+v", opRes)
	}
	opTxt := opRes.Content[0].(*mcp.TextContent).Text
	if strings.Contains(opTxt, "     ") {
		t.Fatalf("expected padded spaces collapsed in titulo, got:\n%s", opTxt)
	}
	for _, want := range []string{"SF43718", "19.9640", "SF61745", "6.2500"} {
		if !strings.Contains(opTxt, want) {
			t.Errorf("oportuno output missing %q:\n%s", want, opTxt)
		}
	}

	// 3. Incremento=PorcAnual parameter.
	incRes := prov.handleDatosOportunos(context.Background(), nil, BanxicoOportunoInput{
		Series:     "SP1",
		Incremento: "PorcAnual",
		Formato:    "toon",
	})
	if incRes.IsError || !strings.Contains(incRes.Content[0].(*mcp.TextContent).Text, "3.88") {
		t.Fatalf("incremento query failed: %+v", incRes)
	}

	// 4. Historical series keeps most recent limite_observaciones and preserves "N/E" when within window.
	limThree := 3
	histRes := prov.handleSerieHistorica(context.Background(), nil, BanxicoHistoricoInput{
		Series:              "SF43718",
		FechaInicio:         "2026-12-01",
		FechaFin:            "2026-12-05",
		LimiteObservaciones: &limThree,
		Formato:             "markdown",
	})
	if histRes.IsError {
		t.Fatalf("historico failed: %+v", histRes)
	}
	histTxt := histRes.Content[0].(*mcp.TextContent).Text
	if strings.Contains(histTxt, "01/12/2026") || !strings.Contains(histTxt, "N/E") || !strings.Contains(histTxt, "19.8100") {
		t.Fatalf("expected oldest datum truncated and N/E + newest preserved, got:\n%s", histTxt)
	}

	// 5. Series metadata.
	metaRes := prov.handleMetadatosSeries(context.Background(), nil, BanxicoMetadatosInput{
		Series:  "SF43718,SP68257",
		Formato: "json",
	})
	if metaRes.IsError || !strings.Contains(metaRes.Content[0].(*mcp.TextContent).Text, "Pesos por UDI") {
		t.Fatalf("metadatos failed: %+v", metaRes)
	}

	// 6. Invalid token and rate-limit secondsToReset errors are translated cleanly without leaking tokens.
	badProv := NewBanxicoSIEProvider(hc, BanxicoSIEOptions{BaseURL: srv.URL, Token: "bad-secret-bmx-token"})
	badRes := badProv.handleDatosOportunos(context.Background(), nil, BanxicoOportunoInput{Series: "SF43718"})
	if !badRes.IsError || strings.Contains(badRes.Content[0].(*mcp.TextContent).Text, "bad-secret-bmx-token") || !strings.Contains(badRes.Content[0].(*mcp.TextContent).Text, "BANXICO_SIE_TOKEN") {
		t.Fatalf("unexpected invalid token error: %+v", badRes)
	}

	rlProv := NewBanxicoSIEProvider(hc, BanxicoSIEOptions{BaseURL: srv.URL, Token: "rate-limited-token-123456"})
	rlRes := rlProv.handleDatosOportunos(context.Background(), nil, BanxicoOportunoInput{Series: "SF43718"})
	if !rlRes.IsError || !strings.Contains(rlRes.Content[0].(*mcp.TextContent).Text, "42 segundos") {
		t.Fatalf("expected secondsToReset in rate-limit error, got: %+v", rlRes)
	}
}
