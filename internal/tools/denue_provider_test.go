package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
)

const testDENUEToken = "12345678-aaaa-bbbb-cccc-0123456789ab"

func newTestDENUEProvider(t *testing.T, handler http.HandlerFunc) (*INEGIDENUEProvider, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	hc := client.New(client.Options{
		MaxAttempts:              1,
		AllowPrivatePreviewHosts: true,
		CacheDisabled:            true,
	})
	p := NewINEGIDENUEProvider(hc, INEGIDENUEOptions{
		BaseURL:       srv.URL,
		Token:         testDENUEToken,
		DefaultFormat: format.FormatTOON,
	})
	return p, srv
}

func TestDENUESearchNearbyFormatsAndTruncation(t *testing.T) {
	var gotPath string
	p, _ := newTestDENUEProvider(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{
				"CLEE": "0901546411100001",
				"Id": "1001",
				"Nombre": "FARMACIA\u202E CENTRAL",
				"Razon_social": "FARMACIAS MEXICO SA DE CV",
				"Clase_actividad": "Farmacias sin minisúper",
				"Estrato": "6 a 10 personas",
				"Tipo_vialidad": "CALLE",
				"Calle": "MADERO",
				"Num_Exterior": "10",
				"Num_Interior": "A",
				"Colonia": "CENTRO",
				"Codigo_Postal": "06000",
				"Ubicacion": "CUAUHTEMOC, CIUDAD DE MEXICO",
				"Telefono": "5512345678",
				"Correo_electronico": "contacto@farmacia.mx",
				"Sitio_internet": "www.farmacia.mx",
				"Tipo": "Fijo",
				"Latitud": "19.4326",
				"Longitud": "-99.1332"
			},
			{
				"CLEE": "0901546411100002",
				"Id": 1002,
				"Nom_Estab": "BOTICA DEL SUR",
				"Raz_Social": "BOTICA SUR",
				"Clase_actividad": "Farmacias",
				"Sitio_internet": "javascript:alert(1)"
			}
		]`))
	})

	for _, tc := range []struct {
		fmt     string
		wantSub string
	}{
		{"toon", "establecimientos[1]{"},
		{"json", `"metodo": "Buscar"`},
		{"markdown", "## INEGI DENUE"},
	} {
		res := p.handleSearchNearby(context.Background(), nil, DENUESearchNearbyInput{
			Condicion: "farmacia",
			Latitud:   19.4326,
			Longitud:  -99.1332,
			Metros:    intPtr(1000),
			Limite:    intPtr(1),
			Formato:   tc.fmt,
		})
		if res.IsError {
			t.Fatalf("format %s unexpected error: %+v", tc.fmt, res.Content)
		}
		wantPath := "/app/api/denue/v1/consulta/Buscar/farmacia/19.4326,-99.1332/1000/" + testDENUEToken
		if gotPath != wantPath {
			t.Fatalf("got path %q, want %q", gotPath, wantPath)
		}
		txt := res.Content[0].(*mcp.TextContent).Text
		if !strings.Contains(txt, tc.wantSub) {
			t.Fatalf("format %s output missing %q:\n%s", tc.fmt, tc.wantSub, txt)
		}
		if strings.Contains(txt, "\u202E") {
			t.Fatalf("format %s did not strip BiDi override character", tc.fmt)
		}
		if strings.Contains(txt, testDENUEToken) {
			t.Fatalf("format %s leaked DENUE token", tc.fmt)
		}

		var out DENUESearchOutput
		if err := json.Unmarshal(res.StructuredContent.(json.RawMessage), &out); err != nil {
			t.Fatalf("unmarshal structured content: %v", err)
		}
		if out.TotalDevueltosAPI != 2 || out.Mostrados != 1 || !out.HayMas {
			t.Fatalf("unexpected truncation counts: %+v", out)
		}
		if out.Establecimientos[0].SitioWeb != "https://www.farmacia.mx" {
			t.Fatalf("unexpected normalized website: %q", out.Establecimientos[0].SitioWeb)
		}
	}

	// Verify unsafe javascript: URL is stripped when both rows are returned.
	resAll := p.handleSearchNearby(context.Background(), nil, DENUESearchNearbyInput{
		Condicion: "farmacia",
		Latitud:   19.4326,
		Longitud:  -99.1332,
		Limite:    intPtr(10),
		Formato:   "json",
	})
	if resAll.IsError {
		t.Fatalf("unexpected error: %+v", resAll.Content)
	}
	var outAll DENUESearchOutput
	if err := json.Unmarshal(resAll.StructuredContent.(json.RawMessage), &outAll); err != nil {
		t.Fatalf("unmarshal structured content: %v", err)
	}
	if len(outAll.Establecimientos) != 2 || outAll.Establecimientos[1].SitioWeb != "" {
		t.Fatalf("expected javascript: URL stripped, got %+v", outAll.Establecimientos)
	}
}

func TestDENUESearchRouting(t *testing.T) {
	var paths []string
	p, _ := newTestDENUEProvider(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"Id":"1","Nombre":"CAFE UNO"},{"Id":"2","Nombre":"CAFE DOS"}]`))
	})

	// 1. Default -> BuscarEntidad
	res1 := p.handleSearch(context.Background(), nil, DENUESearchInput{
		Condicion: "cafe",
		Entidad:   "09",
		Inicio:    intPtr(1),
		Limite:    intPtr(2),
	})
	if res1.IsError {
		t.Fatalf("BuscarEntidad failed: %+v", res1.Content)
	}
	var out1 DENUESearchOutput
	_ = json.Unmarshal(res1.StructuredContent.(json.RawMessage), &out1)
	if out1.Metodo != "BuscarEntidad" || !out1.HayMas || out1.SiguienteInicio == nil || *out1.SiguienteInicio != 3 {
		t.Fatalf("unexpected BuscarEntidad output: %+v", out1)
	}

	// 2. solo_nombre=true -> Nombre
	res2 := p.handleSearch(context.Background(), nil, DENUESearchInput{
		Condicion:  "oxxo",
		Entidad:    "19",
		SoloNombre: true,
		Inicio:     intPtr(11),
		Limite:     intPtr(5),
	})
	if res2.IsError {
		t.Fatalf("Nombre failed: %+v", res2.Content)
	}
	var out2 DENUESearchOutput
	_ = json.Unmarshal(res2.StructuredContent.(json.RawMessage), &out2)
	if out2.Metodo != "Nombre" || out2.HayMas {
		t.Fatalf("unexpected Nombre output: %+v", out2)
	}

	// 3. actividad/municipio/estrato -> BuscarAreaActEstr
	res3 := p.handleSearch(context.Background(), nil, DENUESearchInput{
		Condicion: "todos",
		Entidad:   "14",
		Municipio: "039",
		Localidad: "0001",
		Actividad: "722511",
		Estrato:   intPtr(2),
		Inicio:    intPtr(1),
		Limite:    intPtr(10),
	})
	if res3.IsError {
		t.Fatalf("BuscarAreaActEstr failed: %+v", res3.Content)
	}
	var out3 DENUESearchOutput
	_ = json.Unmarshal(res3.StructuredContent.(json.RawMessage), &out3)
	if out3.Metodo != "BuscarAreaActEstr" {
		t.Fatalf("unexpected BuscarAreaActEstr output: %+v", out3)
	}

	wantPaths := []string{
		"/app/api/denue/v1/consulta/BuscarEntidad/cafe/09/1/2/" + testDENUEToken,
		"/app/api/denue/v1/consulta/Nombre/oxxo/19/11/15/" + testDENUEToken,
		"/app/api/denue/v1/consulta/BuscarAreaActEstr/14/039/0001/0/0/72/722/7225/722511/0/1/10/0/2/" + testDENUEToken,
	}
	for i, want := range wantPaths {
		if i >= len(paths) || paths[i] != want {
			t.Fatalf("call %d path = %q, want %q", i, paths[i], want)
		}
	}
}

func TestDENUEFichaAndNoResults(t *testing.T) {
	p, _ := newTestDENUEProvider(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/Ficha/999999/") {
			_, _ = w.Write([]byte(`"No hay resultados."`))
			return
		}
		_, _ = w.Write([]byte(`[{
			"CLEE": "1903972251100001",
			"Id": "88888",
			"Nombre": "RESTAURANTE REGIO",
			"Razon_social": "RESTAURANTES DEL NORTE SA",
			"Clase_actividad": "Restaurantes con servicio a la carta",
			"Estrato": "11 a 30 personas",
			"Tipo_vialidad": "AVENIDA",
			"Calle": "CONSTITUCION",
			"Num_Exterior": "500",
			"Colonia": "CENTRO",
			"Codigo_Postal": "64000",
			"Ubicacion": "MONTERREY, NUEVO LEON",
			"Centrocomercial": "PLAZA CENTRO",
			"Tipocentrocomercial": "PLAZA COMERCIAL",
			"Numero_local": "12"
		}]`))
	})

	for _, fmtName := range []string{"toon", "json", "markdown"} {
		res := p.handleFicha(context.Background(), nil, DENUEFichaInput{
			ID:      "88888",
			Formato: fmtName,
		})
		if res.IsError {
			t.Fatalf("ficha %s unexpected error: %+v", fmtName, res.Content)
		}
		txt := res.Content[0].(*mcp.TextContent).Text
		if !strings.Contains(txt, "RESTAURANTE REGIO") {
			t.Fatalf("ficha %s missing establishment name: %s", fmtName, txt)
		}
	}

	missing := p.handleFicha(context.Background(), nil, DENUEFichaInput{ID: "999999"})
	if !missing.IsError {
		t.Fatal("expected IsError=true when establishment is not found")
	}
	if !strings.Contains(missing.Content[0].(*mcp.TextContent).Text, "No hay resultados") {
		t.Fatalf("expected INEGI notice in missing ficha error: %s", missing.Content[0].(*mcp.TextContent).Text)
	}
}

func TestDENUECuantificarVariants(t *testing.T) {
	cases := []struct {
		name      string
		body      string
		wantTotal int
		wantRows  int
	}{
		{
			name:      "array with string Total",
			body:      `[{"AE":"722511","AG":"09","Total":"14285"}]`,
			wantTotal: 14285,
			wantRows:  1,
		},
		{
			name:      "single object with numeric Total",
			body:      `{"Total": 420}`,
			wantTotal: 420,
			wantRows:  0,
		},
		{
			name:      "no results string",
			body:      `"No hay resultados."`,
			wantTotal: 0,
			wantRows:  0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := newTestDENUEProvider(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.body))
			})
			for _, fmtName := range []string{"toon", "json", "markdown"} {
				res := p.handleCount(context.Background(), nil, DENUECountInput{
					Actividad:      "722511",
					AreaGeografica: "09",
					Estrato:        intPtr(1),
					Formato:        fmtName,
				})
				if res.IsError {
					t.Fatalf("format %s unexpected error: %+v", fmtName, res.Content)
				}
				var out DENUECountOutput
				if err := json.Unmarshal(res.StructuredContent.(json.RawMessage), &out); err != nil {
					t.Fatalf("unmarshal count output: %v", err)
				}
				if out.Total != tc.wantTotal || len(out.Desglose) != tc.wantRows {
					t.Fatalf("got total=%d rows=%d, want total=%d rows=%d", out.Total, len(out.Desglose), tc.wantTotal, tc.wantRows)
				}
			}
		})
	}
}

func TestDENUEValidationAndAuthErrorsNeverLeakToken(t *testing.T) {
	p, _ := newTestDENUEProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("Token invalido"))
	})

	// Auth failure
	authRes := p.handleCount(context.Background(), nil, DENUECountInput{Actividad: "0", AreaGeografica: "0"})
	if !authRes.IsError {
		t.Fatal("expected error on HTTP 401")
	}
	msg := authRes.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(msg, "INEGI_DENUE_TOKEN") || strings.Contains(msg, testDENUEToken) {
		t.Fatalf("unexpected 401 message: %q", msg)
	}

	// Input validation cases
	if r := p.handleSearchNearby(context.Background(), nil, DENUESearchNearbyInput{Latitud: 19.4, Longitud: -99.1, Metros: intPtr(6000)}); !r.IsError {
		t.Fatal("expected error for metros > 5000")
	}
	if r := p.handleSearchNearby(context.Background(), nil, DENUESearchNearbyInput{Latitud: 0, Longitud: 0}); !r.IsError {
		t.Fatal("expected error for 0,0 coords")
	}
	if r := p.handleSearch(context.Background(), nil, DENUESearchInput{Condicion: "../secret", Entidad: "09"}); !r.IsError {
		t.Fatal("expected error for path traversal in condicion")
	}
	if r := p.handleSearch(context.Background(), nil, DENUESearchInput{Entidad: "99"}); !r.IsError {
		t.Fatal("expected error for invalid entidad 99")
	}
	if r := p.handleSearch(context.Background(), nil, DENUESearchInput{Entidad: "09", Actividad: "72251"}); !r.IsError {
		t.Fatal("expected error for 5-digit SCIAN in denue_buscar")
	}
	if r := p.handleFicha(context.Background(), nil, DENUEFichaInput{ID: "abc"}); !r.IsError {
		t.Fatal("expected error for non-numeric ficha id")
	}
	if r := p.handleCount(context.Background(), nil, DENUECountInput{AreaGeografica: "123"}); !r.IsError {
		t.Fatal("expected error for 3-digit area_geografica")
	}
}

func TestDENUERegisterResourcePromptAndCompletions(t *testing.T) {
	p, _ := newTestDENUEProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})

	s := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1.0.0"}, nil)
	if err := p.Register(s); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	if ttl, ok := p.ResourceCacheTTLMs(DENUECatalogResourceURI); !ok || ttl != denueCatalogCache {
		t.Fatalf("unexpected ResourceCacheTTLMs: ttl=%d ok=%v", ttl, ok)
	}

	res, err := p.handleReadCatalogResource(context.Background(), &mcp.ReadResourceRequest{
		Params: &mcp.ReadResourceParams{URI: DENUECatalogResourceURI},
	})
	if err != nil || len(res.Contents) != 1 || !strings.Contains(res.Contents[0].Text, "Ciudad de México") {
		t.Fatalf("unexpected catalog resource: res=%+v err=%v", res, err)
	}

	promptRes, err := p.handlePromptExplorarDENUE(context.Background(), &mcp.GetPromptRequest{
		Params: &mcp.GetPromptParams{
			Name:      promptExplorarDENUE,
			Arguments: map[string]string{"actividad_o_tema": "farmacias", "entidad": "09", "formato": "toon"},
		},
	})
	if err != nil || len(promptRes.Messages) != 1 {
		t.Fatalf("unexpected prompt result: %+v err=%v", promptRes, err)
	}

	comp, err := p.Complete(context.Background(), &mcp.CompleteRequest{
		Params: &mcp.CompleteParams{
			Ref:      &mcp.CompleteReference{Type: "ref/prompt", Name: promptExplorarDENUE},
			Argument: mcp.CompleteParamsArgument{Name: "entidad", Value: "jal"},
		},
	})
	if err != nil || comp == nil || len(comp.Completion.Values) != 1 || comp.Completion.Values[0] != "14" {
		t.Fatalf("expected Jalisco (14) completion, got %+v err=%v", comp, err)
	}
}
