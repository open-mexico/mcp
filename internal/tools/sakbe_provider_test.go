package tools

import (
	"context"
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

func TestINEGISakbeProviderEndToEnd(t *testing.T) {
	const validSakbeKey = "sakbe-key-99887766-5544-3322-1100aabbccdd"
	var unauthHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json;charset=UTF-8")
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if err := r.ParseForm(); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.FormValue("key") != validSakbeKey {
			unauthHits.Add(1)
			// Real Sakbé v3.1 behavior verified live: HTTP 200 with response.success=false.
			_, _ = w.Write([]byte(`{"response":{"success":false,"message":"Clave NO autorizada. Para gestionar su acceso vaya a la siguiente dirección https://gaia.inegi.org.mx/sakbe_v3.1/genera_token.jsp"}}`))
			return
		}

		switch r.URL.Path {
		case "/sakbe_v3.1/buscadestino":
			_, _ = w.Write([]byte(`{"data":[{"id_dest":2486,"nombre":"Guadalajara","entidad":"Jalisco","municipio":"Guadalajara","tipo":"Localidad","x":"-103.3496","y":"20.6597"}],"response":{"success":true,"message":"OK"}}`))
		case "/sakbe_v3.1/buscalinea":
			_, _ = w.Write([]byte(`{"data":{"id_routing_net":88123,"source":101,"target":102,"nombre":"Av. Paseo de la Reforma","geojson":"{\"type\":\"LineString\",\"coordinates\":[[-99.1332,19.4326],[-99.14,19.43]]}"},"response":{"success":true}}`))
		case "/sakbe_v3.1/cuota":
			_, _ = w.Write([]byte(`{"data":{"long_km":548.4,"tiempo_min":342.5,"peaje":"t","costo_caseta":1185.0,"eje_excedente":0,"geojson":"{\"type\":\"LineString\",\"coordinates\":[[-99.13,19.43],[-103.35,20.66]]}"},"response":{"success":true}}`))
		case "/sakbe_v3.1/detalle_c":
			_, _ = w.Write([]byte(`{"data":[{"direccion":"Inicia por Autopista México-Maravatío (MEX-15D)","giro":0,"long_m":45200,"tiempo_min":28.5,"costo_caseta":210,"geojson":"{\"type\":\"Point\"}"},{"direccion":"Caseta Atlacomulco - Maravatío","giro":0,"long_m":88500,"tiempo_min":52.0,"costo_caseta":395},{"direccion":"Entronque Guadalajara Centro","giro":2,"long_m":12000,"tiempo_min":14.0,"costo_caseta":0}],"response":{"success":true}}`))
		case "/sakbe_v3.1/combustible":
			_, _ = w.Write([]byte(`{"data":[{"id":1,"tipo":"Magna","costo":24.15},{"id":2,"tipo":"Premium","costo":25.68},{"id":3,"tipo":"Diésel","costo":25.85}],"response":{"success":true}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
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
	prov := NewINEGISakbeProvider(hc, INEGISakbeOptions{
		BaseURL:       srv.URL,
		Token:         validSakbeKey,
		DefaultFormat: format.FormatTOON,
	})

	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0.0"}, nil)
	if err := prov.Register(mcpSrv); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	// 1. sakbe_buscar_destinos.
	destRes := prov.handleBuscarDestinos(context.Background(), nil, SakbeBuscarDestinosInput{
		Texto:   "Guadalajara",
		Formato: "markdown",
	})
	if destRes.IsError || !strings.Contains(destRes.Content[0].(*mcp.TextContent).Text, "2486") {
		t.Fatalf("sakbe_buscar_destinos failed: %+v", destRes)
	}

	// 2. sakbe_buscar_tramo_cercano omits GeoJSON by default and includes it when requested.
	tramoNoGeo := prov.handleBuscarTramo(context.Background(), nil, SakbeBuscarTramoInput{
		Latitud:  19.4326,
		Longitud: -99.1332,
		Formato:  "toon",
	})
	if tramoNoGeo.IsError || strings.Contains(tramoNoGeo.Content[0].(*mcp.TextContent).Text, "LineString") {
		t.Fatalf("expected GeoJSON omitted by default: %+v", tramoNoGeo)
	}
	tramoGeo := prov.handleBuscarTramo(context.Background(), nil, SakbeBuscarTramoInput{
		Latitud:          19.4326,
		Longitud:         -99.1332,
		IncluirGeometria: true,
		Formato:          "json",
	})
	if tramoGeo.IsError || !strings.Contains(tramoGeo.Content[0].(*mcp.TextContent).Text, "LineString") {
		t.Fatalf("expected GeoJSON included when IncluirGeometria=true: %+v", tramoGeo)
	}

	// 3. sakbe_calcular_ruta (mixed line origin -> destination ID + fuel estimate, GeoJSON omitted by default).
	kmL := 12.0
	priceL := 24.15
	rutaRes := prov.handleCalcularRuta(context.Background(), nil, SakbeCalcularRutaInput{
		IDRedOrigen:    "88123",
		SourceOrigen:   "101",
		TargetOrigen:   "102",
		IDDestinoFinal: "2486",
		Preferencia:    "cuota",
		RendimientoKmL: &kmL,
		PrecioLitroMXN: &priceL,
		Formato:        "markdown",
	})
	if rutaRes.IsError {
		t.Fatalf("sakbe_calcular_ruta failed: %+v", rutaRes)
	}
	rutaTxt := rutaRes.Content[0].(*mcp.TextContent).Text
	for _, want := range []string{"548.40 km", "1185.00 MXN", "45.70 L"} {
		if !strings.Contains(rutaTxt, want) {
			t.Errorf("sakbe_calcular_ruta missing %q:\n%s", want, rutaTxt)
		}
	}
	if strings.Contains(rutaTxt, "LineString") {
		t.Errorf("expected route GeoJSON omitted by default:\n%s", rutaTxt)
	}

	// 4. sakbe_itinerario_ruta preserves full totals even when step list is truncated.
	limTwo := 2
	itinRes := prov.handleItinerarioRuta(context.Background(), nil, SakbeItinerarioRutaInput{
		IDDestinoOrigen: "3600",
		IDDestinoFinal:  "2486",
		Preferencia:     "cuota",
		LimiteTramos:    &limTwo,
		Formato:         "markdown",
	})
	if itinRes.IsError {
		t.Fatalf("sakbe_itinerario_ruta failed: %+v", itinRes)
	}
	itinTxt := itinRes.Content[0].(*mcp.TextContent).Text
	for _, want := range []string{"605.00 MXN", "2 de 3", "145.70 km"} {
		if !strings.Contains(itinTxt, want) {
			t.Errorf("sakbe_itinerario_ruta missing %q:\n%s", want, itinTxt)
		}
	}

	// 5. sakbe_combustibles.
	fuelRes := prov.handleCombustibles(context.Background(), nil, SakbeCombustiblesInput{Formato: "toon"})
	if fuelRes.IsError || !strings.Contains(fuelRes.Content[0].(*mcp.TextContent).Text, "24.15") {
		t.Fatalf("sakbe_combustibles failed: %+v", fuelRes)
	}

	// 6. Unauthorized key (HTTP 200 response.success=false) is NOT cached and never leaks secret key.
	badProv := NewINEGISakbeProvider(hc, INEGISakbeOptions{BaseURL: srv.URL, Token: "general-inegi-token-not-sakbe"})
	bad1 := badProv.handleCombustibles(context.Background(), nil, SakbeCombustiblesInput{})
	bad2 := badProv.handleCombustibles(context.Background(), nil, SakbeCombustiblesInput{})
	if !bad1.IsError || !bad2.IsError || unauthHits.Load() != 2 {
		t.Fatalf("expected uncached HTTP 200 success=false rejection (2 hits), got hits=%d res=%+v", unauthHits.Load(), bad1)
	}
	badTxt := bad1.Content[0].(*mcp.TextContent).Text
	if strings.Contains(badTxt, "general-inegi-token-not-sakbe") || !strings.Contains(badTxt, "genera_token.jsp") {
		t.Fatalf("unexpected unauthorized Sakbe message: %s", badTxt)
	}
}
