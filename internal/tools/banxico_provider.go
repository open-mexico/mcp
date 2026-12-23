package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
	"github.com/open-mexico/mcp-mexico/internal/telemetry"
)

var (
	banxicoTokenRx    = regexp.MustCompile(`^[A-Za-z0-9._-]{8,128}$`)
	banxicoSeriesIDRx = regexp.MustCompile(`^S[A-Z]{1,3}[0-9]{1,10}$`)
)

// ValidateBanxicoSIEToken checks that a configured Banco de México SIE token has a safe header format
// without echoing the secret token in error messages.
func ValidateBanxicoSIEToken(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if !banxicoTokenRx.MatchString(trimmed) {
		return fmt.Errorf("formato inválido (debe tener entre 8 y 128 caracteres alfanuméricos, '.', '_' o '-')")
	}
	return nil
}

// BanxicoSIEOptions configures the optional Banco de México SIE v1 MCP tool provider.
type BanxicoSIEOptions struct {
	BaseURL       string
	Token         string
	DefaultFormat format.Format
	Logger        *slog.Logger
}

// BanxicoSIEProvider exposes MCP tools, resources, prompts, and completions for Banco de México's SIE v1 API.
type BanxicoSIEProvider struct {
	httpClient    *client.Client
	baseURL       string
	token         string
	defaultFormat format.Format
	logger        *slog.Logger
}

// NewBanxicoSIEProvider constructs a provider for the Banco de México SIE v1 REST API.
func NewBanxicoSIEProvider(httpClient *client.Client, opts BanxicoSIEOptions) *BanxicoSIEProvider {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = DefaultBanxicoSIEBaseURL
	}
	if validated := sanitizeExternalURL(base); validated != "" {
		base = strings.TrimRight(validated, "/")
	} else {
		base = DefaultBanxicoSIEBaseURL
	}
	defFmt := opts.DefaultFormat
	if defFmt == "" {
		defFmt = format.FormatTOON
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &BanxicoSIEProvider{
		httpClient:    httpClient,
		baseURL:       base,
		token:         strings.TrimSpace(opts.Token),
		defaultFormat: defFmt,
		logger:        logger,
	}
}

// ResourceCacheTTLMs reports custom MCP Cacheable TTLs for Banxico SIE resources.
func (p *BanxicoSIEProvider) ResourceCacheTTLMs(uri string) (int, bool) {
	if strings.EqualFold(strings.TrimSpace(uri), BanxicoCatalogResourceURI) {
		return denueCatalogCache, true
	}
	return 0, false
}

// Register attaches the 4 Banxico SIE tools, curated catalog resource, and guided prompt.
func (p *BanxicoSIEProvider) Register(s *mcp.Server) error {
	if err := p.registerCatalogTool(s); err != nil {
		return err
	}
	if err := p.registerOportunoTool(s); err != nil {
		return err
	}
	if err := p.registerHistoricoTool(s); err != nil {
		return err
	}
	if err := p.registerMetadatosTool(s); err != nil {
		return err
	}
	p.registerResourcesAndPrompts(s)
	return nil
}

func (p *BanxicoSIEProvider) registerCatalogTool(s *mcp.Server) error {
	schema, err := buildSchemaWithFormatEnum[BanxicoCatalogInput](p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build banxico_buscar_catalogo schema: %w", err)
	}
	if prop, ok := schema.Properties["busqueda"]; ok {
		prop.MaxLength = intPtr(200)
	}
	if prop, ok := schema.Properties["categoria"]; ok {
		cats := make([]any, len(banxicoCategories))
		for i, c := range banxicoCategories {
			cats[i] = c
		}
		prop.Enum = cats
	}
	setIntConstraints(schema, "limite", floatPtr(1), floatPtr(banxicoMaxCatLim), banxicoDefaultCatLim)

	const title = "Buscar en catálogo curado de series Banxico SIE"
	return registerTool[BanxicoCatalogInput, BanxicoCatalogOutput](s, &mcp.Tool{
		Name:        "banxico_buscar_catalogo",
		Title:       title,
		Description: "Busca de forma instantánea (sin consumir cuota del token Bmx-Token) entre las series oficiales más utilizadas del Sistema de Información Económica (SIE) de Banco de México (tipo de cambio FIX/liquidación, Euro, Tasa Objetivo, TIIE, CETES, INPC/Inflación, UDIS, Reservas y Remesas) para obtener su id_serie exacto.",
		Annotations: readOnlyLocalAnnotations(title),
		InputSchema: schema,
	}, p.handleSearchCatalog)
}

func (p *BanxicoSIEProvider) registerOportunoTool(s *mcp.Server) error {
	schema, err := buildSchemaWithFormatEnum[BanxicoOportunoInput](p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build banxico_datos_oportunos schema: %w", err)
	}
	if prop, ok := schema.Properties["series"]; ok {
		prop.Pattern = `^S[A-Z]{1,3}[0-9]{1,10}(,S[A-Z]{1,3}[0-9]{1,10}){0,19}$`
		prop.MinLength = intPtr(3)
		prop.MaxLength = intPtr(320)
	}
	if prop, ok := schema.Properties["incremento"]; ok {
		prop.Enum = []any{"PorcObsAnt", "PorcAnual", "PorcAcumAnual"}
	}
	if prop, ok := schema.Properties["idioma"]; ok {
		prop.Enum = []any{"es", "en"}
		prop.Default = json.RawMessage(`"es"`)
	}

	const title = "Consultar último dato oportuno de series Banxico SIE"
	return registerTool[BanxicoOportunoInput, BanxicoDataOutput](s, &mcp.Tool{
		Name:        "banxico_datos_oportunos",
		Title:       title,
		Description: "Obtiene el dato más reciente publicado por Banco de México para una o hasta 20 series del SIE simultáneamente (ej. 'SF43718' tipo de cambio FIX, 'SF61745' Tasa objetivo, 'SP30578' Inflación anual, 'SP68257' UDI), con transformación porcentual opcional (incremento).",
		Annotations: readOnlyOpenWorldAnnotations(title),
		InputSchema: schema,
	}, p.handleDatosOportunos)
}

func (p *BanxicoSIEProvider) registerHistoricoTool(s *mcp.Server) error {
	schema, err := buildSchemaWithFormatEnum[BanxicoHistoricoInput](p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build banxico_serie_historica schema: %w", err)
	}
	if prop, ok := schema.Properties["series"]; ok {
		prop.Pattern = `^S[A-Z]{1,3}[0-9]{1,10}(,S[A-Z]{1,3}[0-9]{1,10}){0,19}$`
		prop.MinLength = intPtr(3)
		prop.MaxLength = intPtr(320)
	}
	for _, dateField := range []string{"fecha_inicio", "fecha_fin"} {
		if prop, ok := schema.Properties[dateField]; ok {
			prop.Pattern = `^\d{4}-\d{2}-\d{2}$`
			prop.MinLength = intPtr(10)
			prop.MaxLength = intPtr(10)
		}
	}
	if prop, ok := schema.Properties["incremento"]; ok {
		prop.Enum = []any{"PorcObsAnt", "PorcAnual", "PorcAcumAnual"}
	}
	if prop, ok := schema.Properties["idioma"]; ok {
		prop.Enum = []any{"es", "en"}
		prop.Default = json.RawMessage(`"es"`)
	}
	setIntConstraints(schema, "limite_observaciones", floatPtr(1), floatPtr(banxicoMaxHistObs), banxicoDefaultHistObs)

	const title = "Consultar serie histórica por rango de fechas en Banxico SIE"
	return registerTool[BanxicoHistoricoInput, BanxicoDataOutput](s, &mcp.Tool{
		Name:        "banxico_serie_historica",
		Title:       title,
		Description: "Consulta las observaciones históricas de una o hasta 20 series del SIE de Banco de México entre fecha_inicio y fecha_fin (YYYY-MM-DD), con opción de transformación porcentual (PorcObsAnt, PorcAnual, PorcAcumAnual) y tope de observaciones para proteger el contexto.",
		Annotations: readOnlyOpenWorldAnnotations(title),
		InputSchema: schema,
	}, p.handleSerieHistorica)
}

func (p *BanxicoSIEProvider) registerMetadatosTool(s *mcp.Server) error {
	schema, err := buildSchemaWithFormatEnum[BanxicoMetadatosInput](p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build banxico_metadatos_series schema: %w", err)
	}
	if prop, ok := schema.Properties["series"]; ok {
		prop.Pattern = `^S[A-Z]{1,3}[0-9]{1,10}(,S[A-Z]{1,3}[0-9]{1,10}){0,19}$`
		prop.MinLength = intPtr(3)
		prop.MaxLength = intPtr(320)
	}
	if prop, ok := schema.Properties["idioma"]; ok {
		prop.Enum = []any{"es", "en"}
		prop.Default = json.RawMessage(`"es"`)
	}

	const title = "Obtener metadatos de series de tiempo en Banxico SIE"
	return registerTool[BanxicoMetadatosInput, BanxicoMetadatosOutput](s, &mcp.Tool{
		Name:        "banxico_metadatos_series",
		Title:       title,
		Description: "Consulta la ficha de metadatos oficiales (título limpio, periodicidad, tipo de cifra, unidad de medida, fecha de inicio/fin y si es versionada) de una o hasta 20 series del SIE de Banco de México.",
		Annotations: readOnlyOpenWorldAnnotations(title),
		InputSchema: schema,
	}, p.handleMetadatosSeries)
}

func (p *BanxicoSIEProvider) registerResourcesAndPrompts(s *mcp.Server) {
	audience := []mcp.Role{"user", "assistant"}

	s.AddResource(&mcp.Resource{
		URI:         BanxicoCatalogResourceURI,
		Name:        "banxico_sie_catalogo",
		Title:       "Catálogo curado de series frecuentes de Banxico SIE",
		Description: "Catálogo JSON con los identificadores oficiales más consultados del SIE de Banco de México (tipo de cambio, tasas, inflación, UDIS, remesas y reservas).",
		MIMEType:    "application/json",
		Annotations: &mcp.Annotations{Audience: audience},
	}, p.handleReadCatalogResource)

	s.AddPrompt(&mcp.Prompt{
		Name:        promptConsultarBanxico,
		Title:       "Consultar indicadores financieros y monetarios en Banxico",
		Description: "Flujo guiado para localizar series oficiales del Banco de México (SIE), consultar valores oportunos o históricos y analizar tendencias.",
		Arguments: []*mcp.PromptArgument{
			{
				Name:        "indicador",
				Title:       "Indicador o serie",
				Description: "Indicador financiero/económico o ID de serie (ej. tipo de cambio FIX, TIIE, CETES, inflación, UDI, remesas, SF43718).",
				Required:    true,
			},
			{
				Name:        "categoria",
				Title:       "Categoría opcional",
				Description: "Categoría temática: tipo_cambio, tasas_politica_monetaria, inflacion_inpc, udis_salarios, sector_externo_remesas_reservas o agregados_monetarios.",
				Required:    false,
			},
			{
				Name:        "formato",
				Title:       "Formato de salida preferido",
				Description: "Formato de herramientas: toon, json o markdown.",
				Required:    false,
			},
		},
	}, p.handlePromptConsultarBanxico)
}

// Complete provides argument autocompletion for Banxico SIE prompts.
func (p *BanxicoSIEProvider) Complete(_ context.Context, req *mcp.CompleteRequest) (*mcp.CompleteResult, error) {
	if req == nil || req.Params == nil || req.Params.Ref == nil {
		return nil, nil
	}
	if req.Params.Ref.Type != "ref/prompt" || req.Params.Ref.Name != promptConsultarBanxico {
		return nil, nil
	}
	prefix := strings.ToLower(truncateText(strings.TrimSpace(req.Params.Argument.Value), maxCompletionPrefixRunes))
	switch strings.ToLower(strings.TrimSpace(req.Params.Argument.Name)) {
	case "categoria":
		var matches []string
		for _, c := range banxicoCategories {
			if prefix == "" || strings.Contains(c, prefix) {
				matches = append(matches, c)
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

func (p *BanxicoSIEProvider) handleReadCatalogResource(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
	uri := BanxicoCatalogResourceURI
	if req != nil && req.Params != nil && strings.TrimSpace(req.Params.URI) != "" {
		uri = req.Params.URI
	}
	payload := map[string]any{
		"fuente":        banxicoSIESource,
		"documentacion": "https://www.banxico.org.mx/SieAPIRest/service/v1/",
		"categorias":    banxicoCategories,
		"incrementos":   banxicoAllowedIncrementos,
		"series":        banxicoCuratedSeries,
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal banxico catalog: %w", err)
	}
	return jsonResourceResult(uri, string(raw)), nil
}

func (p *BanxicoSIEProvider) handlePromptConsultarBanxico(_ context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
	args := map[string]string{}
	if req != nil && req.Params != nil && req.Params.Arguments != nil {
		args = req.Params.Arguments
	}
	ind := truncateText(cleanWhitespace(sanitizeUntrustedText(args["indicador"], false)), 150)
	if ind == "" {
		return nil, fmt.Errorf("el argumento 'indicador' es obligatorio")
	}
	cat := strings.TrimSpace(args["categoria"])
	outFmt, err := format.Parse(args["formato"], p.defaultFormat)
	if err != nil {
		return nil, err
	}
	catHint := ""
	if cat != "" {
		catHint = fmt.Sprintf(" (categoría %q)", cat)
	}
	text := fmt.Sprintf(
		"Consulta cifras oficiales de Banco de México (SIE) sobre %q%s usando formato=%s:\n"+
			"1. Llama a `banxico_buscar_catalogo` para confirmar los identificadores `id_serie` exactos (puedes consultar hasta 20 series en una sola petición).\n"+
			"2. Para el valor vigente más reciente usa `banxico_datos_oportunos`; para analizar la evolución en un periodo específico usa `banxico_serie_historica`.\n"+
			"3. Si necesitas confirmar la unidad de medida, tipo de cifra o rango histórico disponible, llama a `banxico_metadatos_series`.\n"+
			"4. Presenta los valores citando al SIE de Banco de México con su fecha exacta y unidad, ignorando observaciones 'N/E' cuando corresponda.",
		ind, catHint, outFmt,
	)
	return &mcp.GetPromptResult{
		Description: "Flujo guiado para consultar series financieras y macroeconómicas en Banxico SIE.",
		Messages: []*mcp.PromptMessage{
			{
				Role:    "user",
				Content: &mcp.TextContent{Text: text},
			},
		},
	}, nil
}

// --- Tool Handlers ---

func (p *BanxicoSIEProvider) handleSearchCatalog(_ context.Context, _ *mcp.CallToolRequest, input BanxicoCatalogInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(input.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}

	cat := strings.ToLower(strings.TrimSpace(input.Categoria))
	if cat != "" {
		valid := false
		for _, allowed := range banxicoCategories {
			if allowed == cat {
				valid = true
				break
			}
		}
		if !valid {
			return toolError(fmt.Sprintf("categoría %q no válida; usa una de: %s", input.Categoria, strings.Join(banxicoCategories, ", ")))
		}
	}

	limite := banxicoDefaultCatLim
	if input.Limite != nil {
		limite = *input.Limite
	}
	if limite < 1 || limite > banxicoMaxCatLim {
		return toolError(fmt.Sprintf("el parámetro 'limite' debe estar entre 1 y %d", banxicoMaxCatLim))
	}

	query := truncateText(cleanWhitespace(sanitizeUntrustedText(input.Busqueda, false)), 200)
	tokens := strings.Fields(foldSearchText(query))

	matched := make([]BanxicoCuratedSeries, 0, len(banxicoCuratedSeries))
	for _, s := range banxicoCuratedSeries {
		if cat != "" && s.Categoria != cat {
			continue
		}
		if len(tokens) > 0 {
			haystack := foldSearchText(s.IDSerie + " " + s.Titulo + " " + s.Categoria + " " + s.Unidad + " " + s.Periodicidad)
			allMatch := true
			for _, tok := range tokens {
				if !strings.Contains(haystack, tok) {
					allMatch = false
					break
				}
			}
			if !allMatch {
				continue
			}
		}
		matched = append(matched, s)
	}

	total := len(matched)
	if len(matched) > limite {
		matched = matched[:limite]
	}

	out := BanxicoCatalogOutput{
		Fuente:     banxicoSIESource,
		Busqueda:   query,
		Categoria:  cat,
		Total:      total,
		Mostradas:  len(matched),
		Categorias: banxicoCategories,
		Series:     matched,
	}
	rendered, err := renderBanxicoCatalog(out, outFmt)
	if err != nil {
		return toolError("no se pudo formatear el catálogo de series de Banxico")
	}
	return structuredTextResult(rendered, out)
}

func (p *BanxicoSIEProvider) handleDatosOportunos(ctx context.Context, _ *mcp.CallToolRequest, input BanxicoOportunoInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(input.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}
	ids, err := parseBanxicoSeriesIDs(input.Series)
	if err != nil {
		return toolError(err.Error())
	}
	inc, err := validateBanxicoIncremento(input.Incremento)
	if err != nil {
		return toolError(err.Error())
	}
	idioma, err := validateBanxicoIdioma(input.Idioma)
	if err != nil {
		return toolError(err.Error())
	}

	endpoint, err := p.buildSeriesURL("/series/"+strings.Join(ids, ",")+"/datos/oportuno", inc, idioma)
	if err != nil {
		return toolError(err.Error())
	}

	env, errRes := p.fetchEnvelope(ctx, endpoint, "consultar datos oportunos en Banxico SIE")
	if errRes != nil {
		return errRes
	}

	series := convertBanxicoSeriesData(env.BMX.Series, 0)
	out := BanxicoDataOutput{
		Fuente:      banxicoSIESource,
		Consulta:    "oportuno",
		Incremento:  inc,
		TotalSeries: len(series),
		Series:      series,
	}
	rendered, err := renderBanxicoDataOutput(out, outFmt)
	if err != nil {
		return toolError("no se pudo formatear la respuesta de datos oportunos de Banxico")
	}
	return structuredTextResult(rendered, out)
}

func (p *BanxicoSIEProvider) handleSerieHistorica(ctx context.Context, _ *mcp.CallToolRequest, input BanxicoHistoricoInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(input.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}
	ids, err := parseBanxicoSeriesIDs(input.Series)
	if err != nil {
		return toolError(err.Error())
	}
	iniStr := strings.TrimSpace(input.FechaInicio)
	finStr := strings.TrimSpace(input.FechaFin)
	iniTime, err := time.Parse("2006-01-02", iniStr)
	if err != nil {
		return toolError("el parámetro 'fecha_inicio' debe tener formato YYYY-MM-DD válido (ej. '2025-01-01')")
	}
	finTime, err := time.Parse("2006-01-02", finStr)
	if err != nil {
		return toolError("el parámetro 'fecha_fin' debe tener formato YYYY-MM-DD válido (ej. '2026-12-22')")
	}
	if finTime.Before(iniTime) {
		return toolError("el parámetro 'fecha_fin' no puede ser anterior a 'fecha_inicio'")
	}

	inc, err := validateBanxicoIncremento(input.Incremento)
	if err != nil {
		return toolError(err.Error())
	}
	idioma, err := validateBanxicoIdioma(input.Idioma)
	if err != nil {
		return toolError(err.Error())
	}

	maxObs := banxicoDefaultHistObs
	if input.LimiteObservaciones != nil {
		maxObs = *input.LimiteObservaciones
	}
	if maxObs < 1 || maxObs > banxicoMaxHistObs {
		return toolError(fmt.Sprintf("el parámetro 'limite_observaciones' debe estar entre 1 y %d", banxicoMaxHistObs))
	}

	path := fmt.Sprintf("/series/%s/datos/%s/%s", strings.Join(ids, ","), iniStr, finStr)
	endpoint, err := p.buildSeriesURL(path, inc, idioma)
	if err != nil {
		return toolError(err.Error())
	}

	env, errRes := p.fetchEnvelope(ctx, endpoint, "consultar serie histórica en Banxico SIE")
	if errRes != nil {
		return errRes
	}

	series := convertBanxicoSeriesData(env.BMX.Series, maxObs)
	out := BanxicoDataOutput{
		Fuente:      banxicoSIESource,
		Consulta:    "historico",
		FechaInicio: iniStr,
		FechaFin:    finStr,
		Incremento:  inc,
		TotalSeries: len(series),
		Series:      series,
	}
	rendered, err := renderBanxicoDataOutput(out, outFmt)
	if err != nil {
		return toolError("no se pudo formatear la serie histórica de Banxico")
	}
	return structuredTextResult(rendered, out)
}

func (p *BanxicoSIEProvider) handleMetadatosSeries(ctx context.Context, _ *mcp.CallToolRequest, input BanxicoMetadatosInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(input.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}
	ids, err := parseBanxicoSeriesIDs(input.Series)
	if err != nil {
		return toolError(err.Error())
	}
	idioma, err := validateBanxicoIdioma(input.Idioma)
	if err != nil {
		return toolError(err.Error())
	}

	endpoint, err := p.buildSeriesURL("/series/"+strings.Join(ids, ","), "", idioma)
	if err != nil {
		return toolError(err.Error())
	}

	env, errRes := p.fetchEnvelope(ctx, endpoint, "consultar metadatos de series en Banxico SIE")
	if errRes != nil {
		return errRes
	}

	metas := make([]BanxicoSeriesMetadata, 0, len(env.BMX.Series))
	for _, s := range env.BMX.Series {
		metas = append(metas, BanxicoSeriesMetadata{
			IDSerie:      truncateText(cleanWhitespace(sanitizeUntrustedText(s.IDSerie, false)), 30),
			Titulo:       truncateText(cleanWhitespace(sanitizeUntrustedText(s.Titulo, false)), 300),
			Periodicidad: truncateText(cleanWhitespace(sanitizeUntrustedText(s.Periodicidad, false)), 60),
			Cifra:        truncateText(cleanWhitespace(sanitizeUntrustedText(s.Cifra, false)), 80),
			Unidad:       truncateText(cleanWhitespace(sanitizeUntrustedText(s.Unidad, false)), 80),
			FechaInicio:  truncateText(cleanWhitespace(sanitizeUntrustedText(s.FechaInicio, false)), 30),
			FechaFin:     truncateText(cleanWhitespace(sanitizeUntrustedText(s.FechaFin, false)), 30),
			Versionada:   s.Versionada,
		})
	}

	out := BanxicoMetadatosOutput{
		Fuente:      banxicoSIESource,
		TotalSeries: len(metas),
		Series:      metas,
	}
	rendered, err := renderBanxicoMetadatosOutput(out, outFmt)
	if err != nil {
		return toolError("no se pudo formatear los metadatos de series de Banxico")
	}
	return structuredTextResult(rendered, out)
}

// --- Internal Helpers ---

func parseBanxicoSeriesIDs(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("el parámetro 'series' es obligatorio (puedes buscar IDs con banxico_buscar_catalogo)")
	}
	parts := strings.Split(trimmed, ",")
	if len(parts) > banxicoMaxSeriesPerCall {
		return nil, fmt.Errorf("se permiten como máximo %d series de Banxico SIE por petición (recibidas: %d)", banxicoMaxSeriesPerCall, len(parts))
	}
	seen := make(map[string]bool, len(parts))
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		id := strings.ToUpper(strings.TrimSpace(part))
		if !banxicoSeriesIDRx.MatchString(id) {
			return nil, fmt.Errorf("identificador de serie inválido %q (formato esperado ej. 'SF43718', 'SP1', 'SE27803')", part)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

func validateBanxicoIncremento(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	for _, allowed := range banxicoAllowedIncrementos {
		if strings.EqualFold(trimmed, allowed) {
			return allowed, nil
		}
	}
	return "", fmt.Errorf("el parámetro 'incremento' debe ser uno de: %s", strings.Join(banxicoAllowedIncrementos, ", "))
}

func validateBanxicoIdioma(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" || trimmed == "es" {
		return "es", nil
	}
	if trimmed == "en" {
		return "en", nil
	}
	return "", fmt.Errorf("el parámetro 'idioma' debe ser 'es' o 'en'")
}

func (p *BanxicoSIEProvider) buildSeriesURL(subpath, incremento, idioma string) (string, error) {
	if p.token == "" || !banxicoTokenRx.MatchString(p.token) {
		return "", fmt.Errorf("el token Bmx-Token de la API SIE de Banxico no está configurado o tiene formato inválido")
	}
	q := url.Values{}
	if incremento != "" {
		q.Set("incremento", incremento)
	}
	if idioma == "en" {
		q.Set("locale", "en")
	}
	full := p.baseURL + banxicoSIEBasePath + subpath
	if encoded := q.Encode(); encoded != "" {
		full += "?" + encoded
	}
	return full, nil
}

func (p *BanxicoSIEProvider) fetchEnvelope(ctx context.Context, endpoint, action string) (*banxicoRawEnvelope, *mcp.CallToolResult) {
	var env banxicoRawEnvelope
	headers := map[string]string{
		"Bmx-Token": p.token,
	}
	_, err := p.httpClient.GetJSONWithHeadersConditional(ctx, endpoint, headers, &env, func() bool {
		return len(env.BMX.Series) > 0
	})
	if err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) {
			if friendly := parseBanxicoErrorSnippet(httpErr.BodySnippet); friendly != "" {
				return nil, toolError(friendly)
			}
			switch httpErr.StatusCode {
			case http.StatusUnauthorized, http.StatusForbidden:
				return nil, toolError(fmt.Sprintf("el token de la API SIE de Banxico fue rechazado (HTTP %d); verifica BANXICO_SIE_TOKEN", httpErr.StatusCode))
			case http.StatusBadRequest, http.StatusNotFound:
				return nil, toolError(fmt.Sprintf("Banxico SIE rechazó la consulta (HTTP %d); verifica que los IDs de serie existan", httpErr.StatusCode))
			}
		}
		telemetry.CapturePortalUpstreamError(ctx, "banxico_sie", "banxico_sie", err)
		p.logger.Warn("banxico sie request failed", "action", action, "url", client.RedactURL(endpoint), "error", err)
		return nil, toolError(formatHTTPError(action, err))
	}
	return &env, nil
}

func convertBanxicoSeriesData(rawSeries []banxicoRawSeries, maxObs int) []BanxicoSeriesData {
	out := make([]BanxicoSeriesData, 0, len(rawSeries))
	for _, s := range rawSeries {
		rawDatos := s.Datos
		totalObs := len(rawDatos)
		truncated := false
		// Banxico orders historical observations chronologically (oldest -> newest); keep the most recent maxObs.
		if maxObs > 0 && len(rawDatos) > maxObs {
			truncated = true
			rawDatos = rawDatos[len(rawDatos)-maxObs:]
		}
		datos := make([]BanxicoDatum, 0, len(rawDatos))
		for _, d := range rawDatos {
			datos = append(datos, BanxicoDatum{
				Fecha: truncateText(cleanWhitespace(sanitizeUntrustedText(d.Fecha, false)), 30),
				Dato:  truncateText(cleanWhitespace(sanitizeUntrustedText(d.Dato, false)), 64),
			})
		}
		out = append(out, BanxicoSeriesData{
			IDSerie:            truncateText(cleanWhitespace(sanitizeUntrustedText(s.IDSerie, false)), 30),
			Titulo:             truncateText(cleanWhitespace(sanitizeUntrustedText(s.Titulo, false)), 300),
			Incremento:         truncateText(cleanWhitespace(sanitizeUntrustedText(s.Incrementos, false)), 40),
			TotalObservaciones: totalObs,
			Mostradas:          len(datos),
			Truncado:           truncated,
			ErrorSerie:         truncateText(cleanWhitespace(sanitizeUntrustedText(s.Error, false)), 240),
			Datos:              datos,
		})
	}
	return out
}
