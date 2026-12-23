package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
	"github.com/open-mexico/mcp-mexico/internal/telemetry"
)

var (
	sakbeNumericIDRx  = regexp.MustCompile(`^[0-9]{1,20}$`)
	sakbeAvoidLinesRx = regexp.MustCompile(`^[0-9]{1,20}(,[0-9]{1,20}){0,49}$`)
)

// ValidateINEGISakbeToken checks that a configured INEGI Sakbé v3.1 token has a safe format
// without echoing the secret token in error messages.
func ValidateINEGISakbeToken(raw string) error {
	return ValidateINEGIDENUEToken(raw)
}

// INEGISakbeOptions configures the optional INEGI Sakbé v3.1 MCP tool provider.
type INEGISakbeOptions struct {
	BaseURL       string
	Token         string
	DefaultFormat format.Format
	Logger        *slog.Logger
}

// INEGISakbeProvider exposes 5 1:1 MCP tools, catalogs resource, prompt, and completions for INEGI Sakbé v3.1.
type INEGISakbeProvider struct {
	httpClient    *client.Client
	baseURL       string
	token         string
	defaultFormat format.Format
	logger        *slog.Logger
}

// NewINEGISakbeProvider constructs a provider for the INEGI Sakbé v3.1 routing API.
func NewINEGISakbeProvider(httpClient *client.Client, opts INEGISakbeOptions) *INEGISakbeProvider {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = DefaultINEGISakbeBaseURL
	}
	if validated := sanitizeExternalURL(base); validated != "" {
		base = strings.TrimRight(validated, "/")
	} else {
		base = DefaultINEGISakbeBaseURL
	}
	defFmt := opts.DefaultFormat
	if defFmt == "" {
		defFmt = format.FormatTOON
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &INEGISakbeProvider{
		httpClient:    httpClient,
		baseURL:       base,
		token:         strings.TrimSpace(opts.Token),
		defaultFormat: defFmt,
		logger:        logger,
	}
}

// ResourceCacheTTLMs reports custom MCP Cacheable TTLs for Sakbé resources.
func (p *INEGISakbeProvider) ResourceCacheTTLMs(uri string) (int, bool) {
	if strings.EqualFold(strings.TrimSpace(uri), SakbeCatalogResourceURI) {
		return denueCatalogCache, true
	}
	return 0, false
}

// Register attaches the 5 Sakbé v3.1 tools, vehicle catalog resource, and guided prompt.
func (p *INEGISakbeProvider) Register(s *mcp.Server) error {
	if err := p.registerBuscarDestinosTool(s); err != nil {
		return err
	}
	if err := p.registerBuscarTramoTool(s); err != nil {
		return err
	}
	if err := p.registerCalcularRutaTool(s); err != nil {
		return err
	}
	if err := p.registerItinerarioRutaTool(s); err != nil {
		return err
	}
	if err := p.registerCombustiblesTool(s); err != nil {
		return err
	}
	p.registerResourcesAndPrompts(s)
	return nil
}

func (p *INEGISakbeProvider) registerBuscarDestinosTool(s *mcp.Server) error {
	schema, err := buildSchemaWithFormatEnum[SakbeBuscarDestinosInput](p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build sakbe_buscar_destinos schema: %w", err)
	}
	if prop, ok := schema.Properties["texto"]; ok {
		prop.MinLength = intPtr(2)
		prop.MaxLength = intPtr(150)
	}
	setIntConstraints(schema, "limite", floatPtr(1), floatPtr(sakbeMaxDestLimit), sakbeDefaultDestLimit)

	const title = "Buscar destinos en la Red Nacional de Caminos (INEGI Sakbé)"
	return registerTool[SakbeBuscarDestinosInput, SakbeBuscarDestinosOutput](s, &mcp.Tool{
		Name:        "sakbe_buscar_destinos",
		Title:       title,
		Description: "Busca ciudades, localidades, aeropuertos, puertos, cruces fronterizos y sitios de interés en INEGI Sakbé v3.1 (buscadestino) para obtener su id_destino antes de calcular rutas o itinerarios.",
		Annotations: readOnlyOpenWorldAnnotations(title),
		InputSchema: schema,
	}, p.handleBuscarDestinos)
}

func (p *INEGISakbeProvider) registerBuscarTramoTool(s *mcp.Server) error {
	schema, err := buildSchemaWithFormatEnum[SakbeBuscarTramoInput](p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build sakbe_buscar_tramo_cercano schema: %w", err)
	}
	if prop, ok := schema.Properties["latitud"]; ok {
		prop.Minimum = floatPtr(-90)
		prop.Maximum = floatPtr(90)
	}
	if prop, ok := schema.Properties["longitud"]; ok {
		prop.Minimum = floatPtr(-180)
		prop.Maximum = floatPtr(180)
	}
	setIntConstraints(schema, "escala", floatPtr(100), floatPtr(sakbeMaxScale), sakbeDefaultScale)

	const title = "Localizar tramo carretero más cercano a coordenadas (INEGI Sakbé)"
	return registerTool[SakbeBuscarTramoInput, SakbeBuscarTramoOutput](s, &mcp.Tool{
		Name:        "sakbe_buscar_tramo_cercano",
		Title:       title,
		Description: "Localiza el tramo vial más cercano de la Red Nacional de Caminos a una coordenada (latitud, longitud) mediante INEGI Sakbé v3.1 (buscalinea), devolviendo id_red, source y target para rutear desde o hacia coordenadas arbitrarias.",
		Annotations: readOnlyOpenWorldAnnotations(title),
		InputSchema: schema,
	}, p.handleBuscarTramo)
}

func (p *INEGISakbeProvider) registerCalcularRutaTool(s *mcp.Server) error {
	schema, err := buildSchemaWithFormatEnum[SakbeCalcularRutaInput](p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build sakbe_calcular_ruta schema: %w", err)
	}
	if prop, ok := schema.Properties["preferencia"]; ok {
		prop.Enum = []any{"optima", "cuota", "libre"}
		prop.Default = json.RawMessage(`"optima"`)
	}
	setIntConstraints(schema, "vehiculo", floatPtr(0), floatPtr(15), 1)
	setIntConstraints(schema, "ejes_excedentes", floatPtr(0), floatPtr(10), 0)

	const title = "Calcular ruta carretera, distancia, tiempo y peajes (INEGI Sakbé)"
	return registerTool[SakbeCalcularRutaInput, SakbeCalcularRutaOutput](s, &mcp.Tool{
		Name:        "sakbe_calcular_ruta",
		Title:       title,
		Description: "Calcula la ruta carretera entre dos puntos de México en INEGI Sakbé v3.1 (optima, cuota o libre), devolviendo distancia en km, tiempo estimado, costo total de casetas de peaje por tipo de vehículo/ejes excedentes y estimación opcional de combustible. Omite el GeoJSON por defecto para ahorrar tokens.",
		Annotations: readOnlyOpenWorldAnnotations(title),
		InputSchema: schema,
	}, p.handleCalcularRuta)
}

func (p *INEGISakbeProvider) registerItinerarioRutaTool(s *mcp.Server) error {
	schema, err := buildSchemaWithFormatEnum[SakbeItinerarioRutaInput](p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build sakbe_itinerario_ruta schema: %w", err)
	}
	if prop, ok := schema.Properties["preferencia"]; ok {
		prop.Enum = []any{"optima", "cuota", "libre"}
		prop.Default = json.RawMessage(`"optima"`)
	}
	setIntConstraints(schema, "vehiculo", floatPtr(0), floatPtr(15), 1)
	setIntConstraints(schema, "ejes_excedentes", floatPtr(0), floatPtr(10), 0)
	setIntConstraints(schema, "limite_tramos", floatPtr(1), floatPtr(sakbeMaxStepsLimit), sakbeDefaultStepsLimit)

	const title = "Obtener itinerario carretero paso a paso y casetas (INEGI Sakbé)"
	return registerTool[SakbeItinerarioRutaInput, SakbeItinerarioRutaOutput](s, &mcp.Tool{
		Name:        "sakbe_itinerario_ruta",
		Title:       title,
		Description: "Devuelve el itinerario paso a paso (vialidades, giros, distancias parciales, tiempos y el desglose individual de cada caseta de peaje) entre dos puntos usando INEGI Sakbé v3.1 (detalle_o, detalle_c o detalle_l).",
		Annotations: readOnlyOpenWorldAnnotations(title),
		InputSchema: schema,
	}, p.handleItinerarioRuta)
}

func (p *INEGISakbeProvider) registerCombustiblesTool(s *mcp.Server) error {
	schema, err := buildSchemaWithFormatEnum[SakbeCombustiblesInput](p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build sakbe_combustibles schema: %w", err)
	}

	const title = "Consultar precios de referencia de combustibles (INEGI Sakbé)"
	return registerTool[SakbeCombustiblesInput, SakbeCombustiblesOutput](s, &mcp.Tool{
		Name:        "sakbe_combustibles",
		Title:       title,
		Description: "Consulta los tipos de combustible (Magna, Premium, Diésel) y sus precios promedio de referencia por litro registrados en INEGI Sakbé v3.1 (combustible).",
		Annotations: readOnlyOpenWorldAnnotations(title),
		InputSchema: schema,
	}, p.handleCombustibles)
}

func (p *INEGISakbeProvider) registerResourcesAndPrompts(s *mcp.Server) {
	audience := []mcp.Role{"user", "assistant"}

	s.AddResource(&mcp.Resource{
		URI:         SakbeCatalogResourceURI,
		Name:        "inegi_sakbe_catalogos",
		Title:       "Catálogos de vehículos y modalidades de ruta INEGI Sakbé v3.1",
		Description: "Códigos oficiales de tipos de vehículo (0 a 15, desde motocicleta y automóvil hasta camión de 9 ejes) y modalidades de ruteo (optima, cuota, libre) para INEGI Sakbé.",
		MIMEType:    "application/json",
		Annotations: &mcp.Annotations{Audience: audience},
	}, p.handleReadCatalogResource)

	s.AddPrompt(&mcp.Prompt{
		Name:        promptPlanificarRutaSakbe,
		Title:       "Planificar ruta carretera, casetas y presupuesto de viaje en México",
		Description: "Flujo guiado para localizar origen y destino en la Red Nacional de Caminos (Sakbé), comparar ruta de cuota vs libre, listar casetas y estimar combustible.",
		Arguments: []*mcp.PromptArgument{
			{
				Name:        "origen",
				Title:       "Ciudad o punto de origen",
				Description: "Nombre de la ciudad/sitio de partida (ej. Ciudad de México).",
				Required:    true,
			},
			{
				Name:        "destino",
				Title:       "Ciudad o punto de destino",
				Description: "Nombre de la ciudad/sitio de llegada (ej. Guadalajara).",
				Required:    true,
			},
			{
				Name:        "preferencia",
				Title:       "Preferencia de ruta",
				Description: "Modalidad: optima, cuota o libre.",
				Required:    false,
			},
			{
				Name:        "formato",
				Title:       "Formato de salida preferido",
				Description: "Formato de herramientas: toon, json o markdown.",
				Required:    false,
			},
		},
	}, p.handlePromptPlanificarRuta)
}

// Complete provides argument autocompletion for Sakbé prompts.
func (p *INEGISakbeProvider) Complete(_ context.Context, req *mcp.CompleteRequest) (*mcp.CompleteResult, error) {
	if req == nil || req.Params == nil || req.Params.Ref == nil {
		return nil, nil
	}
	if req.Params.Ref.Type != "ref/prompt" || req.Params.Ref.Name != promptPlanificarRutaSakbe {
		return nil, nil
	}
	prefix := strings.ToLower(truncateText(strings.TrimSpace(req.Params.Argument.Value), maxCompletionPrefixRunes))
	switch strings.ToLower(strings.TrimSpace(req.Params.Argument.Name)) {
	case "preferencia":
		var matches []string
		for _, mode := range []string{"optima", "cuota", "libre"} {
			if prefix == "" || strings.HasPrefix(mode, prefix) {
				matches = append(matches, mode)
			}
		}
		return buildCompletionResult(matches), nil
	case "formato":
		var matches []string
		for _, f := range []string{"toon", "json", "markdown"} {
			if prefix == "" || strings.HasPrefix(f, prefix) {
				matches = append(matches, f)
			}
		}
		return buildCompletionResult(matches), nil
	default:
		return nil, nil
	}
}

func (p *INEGISakbeProvider) handleReadCatalogResource(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	uri := SakbeCatalogResourceURI
	if req != nil && req.Params != nil && strings.TrimSpace(req.Params.URI) != "" {
		uri = req.Params.URI
	}
	payload := map[string]any{
		"fuente":              sakbeSource,
		"documentacion":       "https://www.inegi.org.mx/servicios/api_sakbe.html",
		"registro_token":      "https://gaia.inegi.org.mx/sakbe_v3.1/genera_token.jsp",
		"preferencias_ruta":   []string{"optima", "cuota", "libre"},
		"proyeccion":          "GRS80",
		"tipos_vehiculo":      sakbeVehicles,
		"max_ejes_excedentes": 10,
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal sakbe catalog: %w", err)
	}
	return jsonResourceResult(uri, string(raw)), nil
}

func (p *INEGISakbeProvider) handlePromptPlanificarRuta(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	args := map[string]string{}
	if req != nil && req.Params != nil && req.Params.Arguments != nil {
		args = req.Params.Arguments
	}
	origen := truncateText(cleanWhitespace(sanitizeUntrustedText(args["origen"], false)), 120)
	destino := truncateText(cleanWhitespace(sanitizeUntrustedText(args["destino"], false)), 120)
	if origen == "" || destino == "" {
		return nil, fmt.Errorf("los argumentos 'origen' y 'destino' son obligatorios")
	}
	pref := strings.ToLower(strings.TrimSpace(args["preferencia"]))
	if pref == "" {
		pref = "cuota"
	}
	outFmt, err := format.Parse(args["formato"], p.defaultFormat)
	if err != nil {
		return nil, err
	}
	text := fmt.Sprintf(
		"Planifica la ruta carretera oficial entre %q y %q (preferencia=%s, formato=%s) usando la Red Nacional de Caminos (INEGI Sakbé v3.1):\n"+
			"1. Llama a `sakbe_buscar_destinos` para obtener el `id_destino` de %q y de %q (o usa `sakbe_buscar_tramo_cercano` si cuentas con coordenadas exactas).\n"+
			"2. Llama a `sakbe_combustibles` para conocer el precio vigente por litro de referencia.\n"+
			"3. Llama a `sakbe_calcular_ruta` con `preferencia=%s` pasando `precio_litro_mxn` y un rendimiento estimado para obtener distancia, tiempo, peajes y gasto total.\n"+
			"4. Si el usuario requiere el desglose de casetas y tramos, llama a `sakbe_itinerario_ruta`.",
		origen, destino, pref, outFmt, origen, destino, pref,
	)
	return &mcp.GetPromptResult{
		Description: "Flujo guiado para calcular rutas carreteras, casetas y presupuesto en México con INEGI Sakbé.",
		Messages: []*mcp.PromptMessage{
			{
				Role:    "user",
				Content: &mcp.TextContent{Text: text},
			},
		},
	}, nil
}

// --- Tool Handlers ---

func (p *INEGISakbeProvider) handleBuscarDestinos(ctx context.Context, _ *mcp.CallToolRequest, input SakbeBuscarDestinosInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(input.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}
	texto := truncateText(cleanWhitespace(sanitizeUntrustedText(input.Texto, false)), 150)
	if len([]rune(texto)) < 2 {
		return toolError("el parámetro 'texto' es obligatorio y debe tener al menos 2 caracteres (ej. 'Guadalajara')")
	}
	limite := sakbeDefaultDestLimit
	if input.Limite != nil {
		limite = *input.Limite
	}
	if limite < 1 || limite > sakbeMaxDestLimit {
		return toolError(fmt.Sprintf("el parámetro 'limite' debe estar entre 1 y %d", sakbeMaxDestLimit))
	}

	form := url.Values{
		"buscar": {texto},
		"num":    {strconv.Itoa(limite)},
		"proj":   {"GRS80"},
		"type":   {"json"},
	}
	dataRaw, errRes := p.postSakbe(ctx, "/buscadestino", form, "buscar destinos en INEGI Sakbé")
	if errRes != nil {
		return errRes
	}

	maps, err := decodeJSONMaps(dataRaw)
	if err != nil {
		telemetry.CapturePortalUpstreamError(ctx, "inegi_sakbe", "inegi_sakbe", fmt.Errorf("%w: %v", client.ErrInvalidJSON, err))
		return toolError("la respuesta de Sakbé buscadestino no tiene el formato JSON esperado")
	}
	if len(maps) > limite {
		maps = maps[:limite]
	}

	dests := make([]SakbeDestination, 0, len(maps))
	for _, m := range maps {
		id := mapFirstString(m, "id_dest", "id_destino", "id")
		if id == "" {
			continue
		}
		dests = append(dests, SakbeDestination{
			IDDestino: truncateText(id, 30),
			Nombre:    truncateText(mapFirstString(m, "nombre", "nom_dest", "destino"), 200),
			Entidad:   truncateText(mapFirstString(m, "entidad", "nom_ent", "estado"), 100),
			Municipio: truncateText(mapFirstString(m, "municipio", "nom_mun"), 100),
			Tipo:      truncateText(mapFirstString(m, "tipo", "categoria", "clase"), 80),
			Latitud:   truncateText(mapFirstString(m, "y", "lat", "latitud"), 32),
			Longitud:  truncateText(mapFirstString(m, "x", "lon", "lng", "longitud"), 32),
		})
	}

	out := SakbeBuscarDestinosOutput{
		Fuente:    sakbeSource,
		Texto:     texto,
		Limite:    limite,
		Mostrados: len(dests),
		Destinos:  dests,
	}
	rendered, err := renderSakbeDestinos(out, outFmt)
	if err != nil {
		return toolError("no se pudo formatear la lista de destinos de Sakbé")
	}
	return structuredTextResult(rendered, out)
}

func (p *INEGISakbeProvider) handleBuscarTramo(ctx context.Context, _ *mcp.CallToolRequest, input SakbeBuscarTramoInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(input.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}
	if math.IsNaN(input.Latitud) || math.IsInf(input.Latitud, 0) || input.Latitud < -90 || input.Latitud > 90 {
		return toolError("el parámetro 'latitud' debe estar entre -90 y 90")
	}
	if math.IsNaN(input.Longitud) || math.IsInf(input.Longitud, 0) || input.Longitud < -180 || input.Longitud > 180 {
		return toolError("el parámetro 'longitud' debe estar entre -180 y 180")
	}
	if input.Latitud == 0 && input.Longitud == 0 {
		return toolError("indica coordenadas válidas en México para 'latitud' y 'longitud' (ej. latitud=19.4326, longitud=-99.1332)")
	}
	escala := sakbeDefaultScale
	if input.Escala != nil {
		escala = *input.Escala
	}
	if escala < 100 || escala > sakbeMaxScale {
		return toolError(fmt.Sprintf("el parámetro 'escala' debe estar entre 100 y %d", sakbeMaxScale))
	}

	form := url.Values{
		"x":      {strconv.FormatFloat(input.Longitud, 'f', -1, 64)},
		"y":      {strconv.FormatFloat(input.Latitud, 'f', -1, 64)},
		"escala": {strconv.Itoa(escala)},
		"proj":   {"GRS80"},
		"type":   {"json"},
	}
	dataRaw, errRes := p.postSakbe(ctx, "/buscalinea", form, "buscar tramo cercano en INEGI Sakbé")
	if errRes != nil {
		return errRes
	}

	maps, err := decodeJSONMaps(dataRaw)
	if err != nil {
		telemetry.CapturePortalUpstreamError(ctx, "inegi_sakbe", "inegi_sakbe", fmt.Errorf("%w: %v", client.ErrInvalidJSON, err))
		return toolError("la respuesta de Sakbé buscalinea no tiene el formato JSON esperado")
	}
	if len(maps) == 0 {
		return toolError("no se encontró ningún tramo de la Red Nacional de Caminos cerca de las coordenadas indicadas; intenta aumentar 'escala'")
	}

	m := maps[0]
	idRed := mapFirstString(m, "id_routing_net", "id_red", "id")
	src := mapFirstString(m, "source")
	tgt := mapFirstString(m, "target")
	if idRed == "" && src == "" {
		return toolError("no se encontró un tramo vial ruteable en las coordenadas indicadas")
	}

	geom := ""
	if input.IncluirGeometria {
		geom, _ = capGeoJSON(mapFirstString(m, "geojson", "geom"))
	}

	out := SakbeBuscarTramoOutput{
		Fuente:   sakbeSource,
		Latitud:  input.Latitud,
		Longitud: input.Longitud,
		Escala:   escala,
		Tramo: SakbeRoadSegment{
			IDRed:     truncateText(idRed, 30),
			Source:    truncateText(src, 30),
			Target:    truncateText(tgt, 30),
			Nombre:    truncateText(mapFirstString(m, "nombre", "nom_vial", "carretera"), 200),
			Geometria: geom,
		},
	}
	rendered, err := renderSakbeTramo(out, outFmt)
	if err != nil {
		return toolError("no se pudo formatear el tramo vial de Sakbé")
	}
	return structuredTextResult(rendered, out)
}

func (p *INEGISakbeProvider) handleCalcularRuta(ctx context.Context, _ *mcp.CallToolRequest, input SakbeCalcularRutaInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(input.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}

	form, pref, vehCode, ejes, err := buildSakbeRouteForm(
		input.IDDestinoOrigen, input.IDRedOrigen, input.SourceOrigen, input.TargetOrigen,
		input.IDDestinoFinal, input.IDRedFinal, input.SourceFinal, input.TargetFinal,
		input.Preferencia, input.Vehiculo, input.EjesExcedentes, input.LineasEvitar,
	)
	if err != nil {
		return toolError(err.Error())
	}

	if input.RendimientoKmL != nil && (*input.RendimientoKmL <= 0 || *input.RendimientoKmL > 200 || math.IsNaN(*input.RendimientoKmL)) {
		return toolError("el parámetro 'rendimiento_km_litro' debe ser mayor que 0 y menor o igual a 200")
	}
	if input.PrecioLitroMXN != nil && (*input.PrecioLitroMXN < 0 || *input.PrecioLitroMXN > 500 || math.IsNaN(*input.PrecioLitroMXN)) {
		return toolError("el parámetro 'precio_litro_mxn' debe estar entre 0 y 500")
	}

	dataRaw, errRes := p.postSakbe(ctx, "/"+pref, form, "calcular ruta en INEGI Sakbé")
	if errRes != nil {
		return errRes
	}

	maps, err := decodeJSONMaps(dataRaw)
	if err != nil {
		telemetry.CapturePortalUpstreamError(ctx, "inegi_sakbe", "inegi_sakbe", fmt.Errorf("%w: %v", client.ErrInvalidJSON, err))
		return toolError("la respuesta de cálculo de ruta de Sakbé no tiene el formato JSON esperado")
	}
	if len(maps) == 0 {
		return toolError("Sakbé no encontró una ruta conectada entre el origen y el destino especificados")
	}

	m := maps[0]
	distKm := mapFirstFloat(m, "long_km", "distancia_km")
	if distKm == 0 {
		if distM := mapFirstFloat(m, "long_m", "longitud_m"); distM > 0 {
			distKm = distM / 1000.0
		}
	}
	tiempoMin := mapFirstFloat(m, "tiempo_min", "tiempo")
	peajeCost := mapFirstFloat(m, "costo_caseta", "peaje_costo")
	ejeExCost := mapFirstFloat(m, "eje_excedente", "costo_eje_excedente")
	usaPeaje := peajeCost > 0
	if v, ok := m["peaje"]; ok {
		usaPeaje = usaPeaje || anyToBool(v)
	}

	totalViaje := peajeCost + ejeExCost
	var litrosPtr, costoCombPtr *float64
	if input.RendimientoKmL != nil && *input.RendimientoKmL > 0 && distKm > 0 {
		litros := round2(distKm / *input.RendimientoKmL)
		litrosPtr = &litros
		if input.PrecioLitroMXN != nil && *input.PrecioLitroMXN > 0 {
			costoComb := round2(litros * *input.PrecioLitroMXN)
			costoCombPtr = &costoComb
			totalViaje += costoComb
		}
	}

	geom, geomTrunc := "", false
	if input.IncluirGeometria {
		geom, geomTrunc = capGeoJSON(mapFirstString(m, "geojson", "geom"))
	}

	out := SakbeCalcularRutaOutput{
		Fuente:                 sakbeSource,
		Preferencia:            pref,
		Vehiculo:               fmt.Sprintf("%d (%s)", vehCode, sakbeVehicleByCode[vehCode]),
		EjesExcedentes:         ejes,
		DistanciaKm:            round2(distKm),
		TiempoMinutos:          round2(tiempoMin),
		TiempoLegible:          formatMinutesHuman(tiempoMin),
		UsaPeaje:               usaPeaje,
		CostoCasetasMXN:        round2(peajeCost),
		CostoEjesExcedentesMXN: round2(ejeExCost),
		LitrosEstimados:        litrosPtr,
		CostoCombustibleMXN:    costoCombPtr,
		CostoTotalViajeMXN:     round2(totalViaje),
		GeometriaGeoJSON:       geom,
		GeometriaTruncada:      geomTrunc,
	}
	rendered, err := renderSakbeRuta(out, outFmt)
	if err != nil {
		return toolError("no se pudo formatear el resumen de ruta de Sakbé")
	}
	return structuredTextResult(rendered, out)
}

func (p *INEGISakbeProvider) handleItinerarioRuta(ctx context.Context, _ *mcp.CallToolRequest, input SakbeItinerarioRutaInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(input.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}

	form, pref, vehCode, _, err := buildSakbeRouteForm(
		input.IDDestinoOrigen, input.IDRedOrigen, input.SourceOrigen, input.TargetOrigen,
		input.IDDestinoFinal, input.IDRedFinal, input.SourceFinal, input.TargetFinal,
		input.Preferencia, input.Vehiculo, input.EjesExcedentes, input.LineasEvitar,
	)
	if err != nil {
		return toolError(err.Error())
	}

	limite := sakbeDefaultStepsLimit
	if input.LimiteTramos != nil {
		limite = *input.LimiteTramos
	}
	if limite < 1 || limite > sakbeMaxStepsLimit {
		return toolError(fmt.Sprintf("el parámetro 'limite_tramos' debe estar entre 1 y %d", sakbeMaxStepsLimit))
	}

	methodMap := map[string]string{
		"optima": "detalle_o",
		"cuota":  "detalle_c",
		"libre":  "detalle_l",
	}
	metodo := methodMap[pref]

	dataRaw, errRes := p.postSakbe(ctx, "/"+metodo, form, "obtener itinerario en INEGI Sakbé")
	if errRes != nil {
		return errRes
	}

	maps, err := decodeJSONMaps(dataRaw)
	if err != nil {
		telemetry.CapturePortalUpstreamError(ctx, "inegi_sakbe", "inegi_sakbe", fmt.Errorf("%w: %v", client.ErrInvalidJSON, err))
		return toolError("la respuesta de itinerario de Sakbé no tiene el formato JSON esperado")
	}

	var (
		totalDistKm  float64
		totalTimeMin float64
		totalTolls   int
		totalTollMXN float64
	)
	steps := make([]SakbeItineraryStep, 0, min(len(maps), limite))
	for i, m := range maps {
		distKm := mapFirstFloat(m, "long_km")
		if distKm == 0 {
			if distM := mapFirstFloat(m, "long_m", "longitud"); distM > 0 {
				distKm = distM / 1000.0
			}
		}
		tMin := mapFirstFloat(m, "tiempo_min", "tiempo")
		caseta := mapFirstFloat(m, "costo_caseta", "peaje")

		totalDistKm += distKm
		totalTimeMin += tMin
		if caseta > 0 {
			totalTolls++
			totalTollMXN += caseta
		}

		if i < limite {
			geom := ""
			if input.IncluirGeometria {
				geom, _ = capGeoJSON(mapFirstString(m, "geojson", "geom"))
			}
			steps = append(steps, SakbeItineraryStep{
				Orden:          i + 1,
				Instruccion:    truncateText(mapFirstString(m, "direccion", "instruccion", "nombre", "vialidad"), 240),
				Giro:           truncateText(mapFirstString(m, "giro", "maniobra"), 40),
				DistanciaKm:    round2(distKm),
				TiempoMinutos:  round2(tMin),
				CostoCasetaMXN: round2(caseta),
				Geometria:      geom,
			})
		}
	}

	out := SakbeItinerarioRutaOutput{
		Fuente:               sakbeSource,
		Metodo:               metodo,
		Preferencia:          pref,
		Vehiculo:             fmt.Sprintf("%d (%s)", vehCode, sakbeVehicleByCode[vehCode]),
		TotalTramos:          len(maps),
		TramosMostrados:      len(steps),
		Truncado:             len(maps) > limite,
		DistanciaTotalKm:     round2(totalDistKm),
		TiempoTotalMinutos:   round2(totalTimeMin),
		TotalCasetas:         totalTolls,
		CostoTotalCasetasMXN: round2(totalTollMXN),
		Tramos:               steps,
	}
	rendered, err := renderSakbeItinerario(out, outFmt)
	if err != nil {
		return toolError("no se pudo formatear el itinerario de Sakbé")
	}
	return structuredTextResult(rendered, out)
}

func (p *INEGISakbeProvider) handleCombustibles(ctx context.Context, _ *mcp.CallToolRequest, input SakbeCombustiblesInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(input.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}

	form := url.Values{"type": {"json"}}
	dataRaw, errRes := p.postSakbe(ctx, "/combustible", form, "consultar precios de combustibles en INEGI Sakbé")
	if errRes != nil {
		return errRes
	}

	maps, err := decodeJSONMaps(dataRaw)
	if err != nil {
		telemetry.CapturePortalUpstreamError(ctx, "inegi_sakbe", "inegi_sakbe", fmt.Errorf("%w: %v", client.ErrInvalidJSON, err))
		return toolError("la respuesta de combustibles de Sakbé no tiene el formato JSON esperado")
	}

	fuels := make([]SakbeFuelItem, 0, len(maps))
	for _, m := range maps {
		tipo := mapFirstString(m, "tipo", "combustible", "nombre", "descripcion")
		costo := mapFirstFloat(m, "costo", "precio", "valor")
		if tipo == "" && costo == 0 {
			continue
		}
		fuels = append(fuels, SakbeFuelItem{
			ID:            truncateText(mapFirstString(m, "id", "id_combustible", "clave"), 20),
			Tipo:          truncateText(tipo, 80),
			CostoLitroMXN: round2(costo),
		})
	}

	out := SakbeCombustiblesOutput{
		Fuente:       sakbeSource,
		Total:        len(fuels),
		Combustibles: fuels,
	}
	rendered, err := renderSakbeCombustibles(out, outFmt)
	if err != nil {
		return toolError("no se pudo formatear la tabla de combustibles de Sakbé")
	}
	return structuredTextResult(rendered, out)
}

// --- Internal Helpers ---

func buildSakbeRouteForm(
	destOrig, redOrig, srcOrig, tgtOrig string,
	destFin, redFin, srcFin, tgtFin string,
	rawPref string, vehPtr, ejesPtr *int, avoidRaw string,
) (url.Values, string, int, int, error) {
	form := url.Values{
		"proj": {"GRS80"},
		"type": {"json"},
	}

	// Validate origin (either id_destino_origen OR id_red_origen + source_origen + target_origen).
	dOrig := strings.TrimSpace(destOrig)
	rOrig, sOrig, tOrig := strings.TrimSpace(redOrig), strings.TrimSpace(srcOrig), strings.TrimSpace(tgtOrig)
	switch {
	case dOrig != "":
		if !sakbeNumericIDRx.MatchString(dOrig) {
			return nil, "", 0, 0, fmt.Errorf("el parámetro 'id_destino_origen' debe ser numérico (obtenido con sakbe_buscar_destinos)")
		}
		form.Set("dest_i", dOrig)
	case rOrig != "" && sOrig != "" && tOrig != "":
		if !sakbeNumericIDRx.MatchString(rOrig) || !sakbeNumericIDRx.MatchString(sOrig) || !sakbeNumericIDRx.MatchString(tOrig) {
			return nil, "", 0, 0, fmt.Errorf("los parámetros 'id_red_origen', 'source_origen' y 'target_origen' deben ser numéricos (obtenidos con sakbe_buscar_tramo_cercano)")
		}
		form.Set("id_i", rOrig)
		form.Set("source_i", sOrig)
		form.Set("target_i", tOrig)
	default:
		return nil, "", 0, 0, fmt.Errorf("especifica el punto de origen mediante 'id_destino_origen' (de sakbe_buscar_destinos) o la terna 'id_red_origen' + 'source_origen' + 'target_origen' (de sakbe_buscar_tramo_cercano)")
	}

	// Validate destination (either id_destino_final OR id_red_final + source_final + target_final).
	dFin := strings.TrimSpace(destFin)
	rFin, sFin, tFin := strings.TrimSpace(redFin), strings.TrimSpace(srcFin), strings.TrimSpace(tgtFin)
	switch {
	case dFin != "":
		if !sakbeNumericIDRx.MatchString(dFin) {
			return nil, "", 0, 0, fmt.Errorf("el parámetro 'id_destino_final' debe ser numérico (obtenido con sakbe_buscar_destinos)")
		}
		form.Set("dest_f", dFin)
	case rFin != "" && sFin != "" && tFin != "":
		if !sakbeNumericIDRx.MatchString(rFin) || !sakbeNumericIDRx.MatchString(sFin) || !sakbeNumericIDRx.MatchString(tFin) {
			return nil, "", 0, 0, fmt.Errorf("los parámetros 'id_red_final', 'source_final' y 'target_final' deben ser numéricos (obtenidos con sakbe_buscar_tramo_cercano)")
		}
		form.Set("id_f", rFin)
		form.Set("source_f", sFin)
		form.Set("target_f", tFin)
	default:
		return nil, "", 0, 0, fmt.Errorf("especifica el punto de destino mediante 'id_destino_final' (de sakbe_buscar_destinos) o la terna 'id_red_final' + 'source_final' + 'target_final' (de sakbe_buscar_tramo_cercano)")
	}

	pref := strings.ToLower(strings.TrimSpace(rawPref))
	if pref == "" {
		pref = "optima"
	}
	if pref != "optima" && pref != "cuota" && pref != "libre" {
		return nil, "", 0, 0, fmt.Errorf("el parámetro 'preferencia' debe ser 'optima', 'cuota' o 'libre'")
	}

	veh := 1
	if vehPtr != nil {
		veh = *vehPtr
	}
	if _, ok := sakbeVehicleByCode[veh]; !ok {
		return nil, "", 0, 0, fmt.Errorf("el parámetro 'vehiculo' debe estar entre 0 y 15 (1 = Automóvil; consulta mexico://inegi/sakbe/catalogos)")
	}
	form.Set("v", strconv.Itoa(veh))

	ejes := 0
	if ejesPtr != nil {
		ejes = *ejesPtr
	}
	if ejes < 0 || ejes > 10 {
		return nil, "", 0, 0, fmt.Errorf("el parámetro 'ejes_excedentes' debe estar entre 0 y 10")
	}
	if ejes > 0 {
		form.Set("e", strconv.Itoa(ejes))
	}

	if avoid := strings.ReplaceAll(strings.TrimSpace(avoidRaw), " ", ""); avoid != "" {
		if !sakbeAvoidLinesRx.MatchString(avoid) {
			return nil, "", 0, 0, fmt.Errorf("el parámetro 'lineas_evitar' debe contener IDs numéricos de tramo separados por coma")
		}
		form.Set("b", avoid)
	}

	return form, pref, veh, ejes, nil
}

func capGeoJSON(raw string) (string, bool) {
	if raw == "" {
		return "", false
	}
	runes := []rune(raw)
	if len(runes) > sakbeMaxGeoJSONRunes {
		return string(runes[:sakbeMaxGeoJSONRunes]) + "...[truncado]", true
	}
	return raw, false
}

func (p *INEGISakbeProvider) postSakbe(ctx context.Context, subpath string, form url.Values, action string) (json.RawMessage, *mcp.CallToolResult) {
	if p.token == "" || !denueSafeTokenRx.MatchString(p.token) {
		return nil, toolError("el token de la API de Ruteo Sakbé v3.1 no está configurado o tiene formato inválido; verifica INEGI_SAKBE_TOKEN")
	}
	cloned := make(url.Values, len(form)+1)
	for k, vals := range form {
		cloned[k] = append([]string(nil), vals...)
	}
	cloned.Set("key", p.token)

	endpoint := p.baseURL + sakbeBasePath + subpath
	var raw json.RawMessage
	_, err := p.httpClient.PostFormJSONConditional(ctx, endpoint, cloned, &raw, func() bool {
		// Never cache HTTP 200 envelopes where response.success == false (such as "Clave NO autorizada").
		_, _, ok, decErr := unwrapSakbeData(raw)
		return decErr == nil && ok
	})
	if err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && (httpErr.StatusCode == http.StatusUnauthorized || httpErr.StatusCode == http.StatusForbidden) {
			return nil, toolError(fmt.Sprintf("el token de INEGI Sakbé v3.1 fue rechazado (HTTP %d); verifica INEGI_SAKBE_TOKEN (generado en https://gaia.inegi.org.mx/sakbe_v3.1/genera_token.jsp)", httpErr.StatusCode))
		}
		telemetry.CapturePortalUpstreamError(ctx, "inegi_sakbe", "inegi_sakbe", err)
		p.logger.Warn("inegi sakbe request failed", "action", action, "url", client.RedactURL(endpoint), "error", err)
		return nil, toolError(formatHTTPError(action, err))
	}

	dataRaw, apiMsg, ok, decErr := unwrapSakbeData(raw)
	if decErr != nil {
		telemetry.CapturePortalUpstreamError(ctx, "inegi_sakbe", "inegi_sakbe", fmt.Errorf("%w: %v", client.ErrInvalidJSON, decErr))
		return nil, toolError("la respuesta de INEGI Sakbé v3.1 no contiene JSON válido")
	}
	if !ok {
		lower := strings.ToLower(apiMsg)
		if strings.Contains(lower, "clave no autorizada") || strings.Contains(lower, "token") {
			return nil, toolError("la llave configurada en INEGI_SAKBE_TOKEN no está autorizada en Sakbé v3.1 (nota: Sakbé requiere un token propio generado en https://gaia.inegi.org.mx/sakbe_v3.1/genera_token.jsp, independiente del token general de INEGI)")
		}
		return nil, toolError(fmt.Sprintf("INEGI Sakbé v3.1 reportó un error: %s", firstNonEmpty(apiMsg, "solicitud rechazada")))
	}
	return dataRaw, nil
}
