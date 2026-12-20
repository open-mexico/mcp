package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
	"github.com/open-mexico/mcp-mexico/internal/telemetry"
)

const (
	// DefaultDataMXBaseURL is the default CKAN portal base URL for Mexico open data.
	DefaultDataMXBaseURL = "https://datamx.io"

	defaultSearchLimit   = 5
	maxSearchLimit       = 50
	defaultMaxResources  = 25
	maxResourcesLimit    = 200
	maxQueryRunes        = 500
	maxQueryWildcards    = 2
	maxFilterRunes       = 128
	maxDatasetIDRunes    = 200
	maxSortClauses       = 3
	maxSortRunes         = 200
	maxSummaryRunes      = 280
	maxDetailDescRunes   = 4000
	maxResourceDescRunes = 300
	maxTitleRunes        = 300
	maxCKANErrorRunes    = 300
	maxMarkdownDesc      = 120
)

var (
	orgSlugRegex   = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)
	tagFilterRegex = regexp.MustCompile(`^[\p{L}\p{N}._-]{1,128}$`)
	datasetIDRx    = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,200}$`)
	resourceIDRx   = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)

	allowedSortFields = map[string]struct{}{
		"score":             {},
		"metadata_modified": {},
		"metadata_created":  {},
		"name":              {},
		"title":             {},
		"views_recent":      {},
	}

	reservedSolrKeywords = map[string]struct{}{
		"AND": {},
		"OR":  {},
		"NOT": {},
	}

	formatAliases = map[string]string{
		"VND.MS-EXCEL":             "XLS",
		"APPLICATION/VND.MS-EXCEL": "XLS",
		"VND.OPENXMLFORMATS-OFFICEDOCUMENT.SPREADSHEETML.SHEET":                   "XLSX",
		"APPLICATION/VND.OPENXMLFORMATS-OFFICEDOCUMENT.SPREADSHEETML.SHEET":       "XLSX",
		"VND.OPENXMLFORMATS-OFFICEDOCUMENT.WORDPROCESSINGML.DOCUMENT":             "DOCX",
		"APPLICATION/VND.OPENXMLFORMATS-OFFICEDOCUMENT.WORDPROCESSINGML.DOCUMENT": "DOCX",
		"APPLICATION/MSWORD":           "DOC",
		"TEXT/CSV":                     "CSV",
		"APPLICATION/CSV":              "CSV",
		"TEXT/TAB-SEPARATED-VALUES":    "TSV",
		"APPLICATION/JSON":             "JSON",
		"APPLICATION/GEO+JSON":         "GEOJSON",
		"APPLICATION/VND.GEO+JSON":     "GEOJSON",
		"APPLICATION/PDF":              "PDF",
		"APPLICATION/ZIP":              "ZIP",
		"APPLICATION/X-ZIP-COMPRESSED": "ZIP",
		"APPLICATION/XML":              "XML",
		"TEXT/XML":                     "XML",
		"TEXT/PLAIN":                   "TXT",
		"TEXT/HTML":                    "HTML",
	}
)

// CKANOptions configures multi-portal CKAN provider behavior.
type CKANOptions struct {
	DefaultFormat        format.Format
	FederatedTimeout     time.Duration
	FederatedConcurrency int
	Logger               *slog.Logger
}

// DataMXProvider exposes CKAN API v3 tools for one or more compatible Mexican CKAN portals.
type DataMXProvider struct {
	httpClient           *client.Client
	portals              []CKANPortal
	portalByID           map[string]CKANPortal
	healthPortal         CKANPortal
	defaultFormat        format.Format
	federatedTimeout     time.Duration
	federatedConcurrency int
	logger               *slog.Logger
}

// NewCKANProvider constructs a federated CKAN v3 provider across portals.
// When portals is empty, DefaultPortals() is used.
func NewCKANProvider(httpClient *client.Client, portals []CKANPortal, opts CKANOptions) *DataMXProvider {
	raw := portals
	if len(raw) == 0 {
		raw = DefaultPortals()
	}

	normalized := make([]CKANPortal, 0, len(raw))
	byID := make(map[string]CKANPortal, len(raw))
	for _, portal := range raw {
		id := strings.ToLower(strings.TrimSpace(portal.ID))
		baseURL := strings.TrimRight(sanitizeExternalURL(portal.BaseURL), "/")
		if id == "" || baseURL == "" {
			continue
		}
		if _, dup := byID[id]; dup {
			continue
		}
		portal.ID = id
		portal.BaseURL = baseURL
		normalized = append(normalized, portal)
		byID[id] = portal
	}
	if len(normalized) == 0 {
		for _, portal := range DefaultPortals() {
			normalized = append(normalized, portal)
			byID[portal.ID] = portal
		}
	}

	healthPortal := normalized[0]
	if primary, ok := byID["datamx"]; ok {
		healthPortal = primary
	}

	defaultFmt := opts.DefaultFormat
	if parsed, err := format.Parse(string(defaultFmt), format.FormatTOON); err == nil {
		defaultFmt = parsed
	} else {
		defaultFmt = format.FormatTOON
	}

	fedTimeout := opts.FederatedTimeout
	if fedTimeout <= 0 {
		fedTimeout = DefaultFederatedTimeout
	}

	fedConcurrency := opts.FederatedConcurrency
	if fedConcurrency <= 0 {
		fedConcurrency = defaultFederatedConcurrency
	}

	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	return &DataMXProvider{
		httpClient:           httpClient,
		portals:              normalized,
		portalByID:           byID,
		healthPortal:         healthPortal,
		defaultFormat:        defaultFmt,
		federatedTimeout:     fedTimeout,
		federatedConcurrency: fedConcurrency,
		logger:               logger,
	}
}

// NewDataMXProvider constructs a single-portal provider targeting baseURL.
// When baseURL is empty, DefaultDataMXBaseURL is used.
func NewDataMXProvider(httpClient *client.Client, baseURL string, defaultFormat format.Format, logger *slog.Logger) *DataMXProvider {
	cleaned := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if cleaned == "" {
		cleaned = DefaultDataMXBaseURL
	}
	return NewCKANProvider(httpClient, []CKANPortal{
		{
			ID:          "datamx",
			Nombre:      "Datamx.io",
			Ambito:      "nacional",
			Entidad:     "Nacional",
			BaseURL:     cleaned,
			Descripcion: "Portal abierto comunitario de datos públicos de México.",
		},
	}, CKANOptions{
		DefaultFormat: defaultFormat,
		Logger:        logger,
	})
}

// CheckHealth verifies reachability of the primary CKAN portal without caching.
func (p *DataMXProvider) CheckHealth(ctx context.Context) error {
	return p.httpClient.CheckEndpoint(ctx, p.healthPortal.BaseURL+p.healthPortal.healthEndpoint())
}

// SearchDatasetsInput defines parameters for buscar_conjuntos_datos.
type SearchDatasetsInput struct {
	Consulta     string `json:"consulta,omitempty" jsonschema:"Texto libre de búsqueda (máx. 500 caracteres; ej. transporte, salud, calidad del aire)."`
	Portal       string `json:"portal,omitempty" jsonschema:"Identificador opcional del portal CKAN (obtenido con listar_portales). Si se omite, busca en todos los portales activos en paralelo; úsalo para enfocar o paginar un portal específico."`
	Organizacion string `json:"organizacion,omitempty" jsonschema:"Slug exacto de la organización en el portal CKAN (solo letras ASCII, números, '.', '_' o '-')."`
	Etiqueta     string `json:"etiqueta,omitempty" jsonschema:"Etiqueta exacta para filtrar conjuntos de datos (sin espacios ni operadores Solr)."`
	Limite       *int   `json:"limite,omitempty" jsonschema:"Número máximo de conjuntos a devolver por página (default 5, entre 1 y 50)."`
	Inicio       *int   `json:"inicio,omitempty" jsonschema:"Desplazamiento inicial para paginación (default 0, mínimo 0)."`
	Orden        string `json:"orden,omitempty" jsonschema:"Ordenamiento CKAN permitido: campos score, metadata_modified, metadata_created, name, title o views_recent con dirección asc o desc (ej. metadata_modified desc)."`
	Formato      string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (compacto, por defecto), json o markdown."`
}

// GetDatasetInput defines parameters for obtener_conjunto_datos.
type GetDatasetInput struct {
	ID          string `json:"id" jsonschema:"UUID o nombre corto (slug) del conjunto de datos."`
	Portal      string `json:"portal,omitempty" jsonschema:"Identificador opcional del portal CKAN (obtenido con listar_portales). Si se omite, el servidor localiza automáticamente el conjunto en todos los portales activos."`
	MaxRecursos *int   `json:"max_recursos,omitempty" jsonschema:"Número máximo de recursos a listar (default 25, entre 1 y 200)."`
	Formato     string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (compacto, por defecto), json o markdown."`
}

// PortalSearchCount summarizes the total matching datasets reported by one portal during federated search.
type PortalSearchCount struct {
	Portal string `json:"portal"`
	Nombre string `json:"nombre"`
	Total  int    `json:"total"`
}

// PortalSearchError reports a sanitized failure message for one portal during federated search.
type PortalSearchError struct {
	Portal string `json:"portal"`
	Error  string `json:"error"`
}

// SearchDatasetsOutput is the normalized representation of a single-portal or federated CKAN package_search response.
type SearchDatasetsOutput struct {
	Portal              string              `json:"portal,omitempty"`
	Fuente              string              `json:"fuente"`
	PortalesConsultados int                 `json:"portales_consultados,omitempty"`
	PortalesExitosos    int                 `json:"portales_exitosos,omitempty"`
	Consulta            string              `json:"consulta"`
	Total               int                 `json:"total"`
	Inicio              int                 `json:"inicio"`
	Limite              int                 `json:"limite"`
	Mostrados           int                 `json:"mostrados"`
	HayMas              bool                `json:"hay_mas"`
	SiguienteInicio     *int                `json:"siguiente_inicio,omitempty"`
	Conjuntos           []DatasetSummary    `json:"conjuntos"`
	ConteoPorPortal     []PortalSearchCount `json:"conteo_por_portal,omitempty"`
	ErroresPortales     []PortalSearchError `json:"errores_portales,omitempty"`
	Aviso               string              `json:"aviso,omitempty"`
}

// DatasetSummary holds concise metadata for one dataset in search results.
type DatasetSummary struct {
	Portal           string   `json:"portal"`
	ID               string   `json:"id"`
	Nombre           string   `json:"nombre"`
	Titulo           string   `json:"titulo"`
	Descripcion      string   `json:"descripcion"`
	Organizacion     string   `json:"organizacion"`
	Etiquetas        []string `json:"etiquetas"`
	NumRecursos      int      `json:"num_recursos"`
	FormatosRecursos []string `json:"formatos_recursos"`
	Actualizado      string   `json:"actualizado"`
	URL              string   `json:"url"`
}

// DatasetDetailOutput is the normalized representation of a CKAN package_show response.
type DatasetDetailOutput struct {
	Portal            string           `json:"portal"`
	Fuente            string           `json:"fuente"`
	ID                string           `json:"id"`
	Nombre            string           `json:"nombre"`
	Titulo            string           `json:"titulo"`
	Descripcion       string           `json:"descripcion"`
	Organizacion      string           `json:"organizacion"`
	Licencia          string           `json:"licencia"`
	Creado            string           `json:"creado"`
	Actualizado       string           `json:"actualizado"`
	Etiquetas         []string         `json:"etiquetas"`
	URL               string           `json:"url"`
	TotalRecursos     int              `json:"total_recursos"`
	RecursosMostrados int              `json:"recursos_mostrados"`
	RecursosTruncados bool             `json:"recursos_truncados"`
	Recursos          []ResourceDetail `json:"recursos"`
}

// ResourceDetail holds normalized metadata for a downloadable CKAN resource.
type ResourceDetail struct {
	ID            string `json:"id"`
	Nombre        string `json:"nombre"`
	Formato       string `json:"formato"`
	Descripcion   string `json:"descripcion"`
	URL           string `json:"url"`
	Tamano        string `json:"tamano"`
	TamanoLegible string `json:"tamano_legible,omitempty"`
	Actualizado   string `json:"actualizado"`
}

func readOnlyOpenWorldAnnotations(title string) *mcp.ToolAnnotations {
	destructive := false
	openWorld := true
	return &mcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    true,
		IdempotentHint:  true,
		DestructiveHint: &destructive,
		OpenWorldHint:   &openWorld,
	}
}

func readOnlyLocalAnnotations(title string) *mcp.ToolAnnotations {
	destructive := false
	openWorld := false
	return &mcp.ToolAnnotations{
		Title:           title,
		ReadOnlyHint:    true,
		IdempotentHint:  true,
		DestructiveHint: &destructive,
		OpenWorldHint:   &openWorld,
	}
}

// Register adds all CKAN multi-portal tools to the provided MCP server.
func (p *DataMXProvider) Register(s *mcp.Server) error {
	listSchema, err := buildListPortalsSchema(p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build schema for listar_portales: %w", err)
	}
	const listTitle = "Listar portales CKAN disponibles"
	if err := registerTool[ListPortalsInput, ListPortalsOutput](s, &mcp.Tool{
		Name:        "listar_portales",
		Title:       listTitle,
		Description: "Lista el catálogo de portales de datos abiertos CKAN v3 de México habilitados en el servidor (id, nombre, ámbito, entidad, URL y descripción). Úsala para conocer los identificadores válidos del parámetro opcional portal.",
		InputSchema: listSchema,
		Annotations: readOnlyLocalAnnotations(listTitle),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args ListPortalsInput) *mcp.CallToolResult {
		return p.handleListPortals(ctx, args)
	}); err != nil {
		return err
	}

	searchSchema, err := buildSearchSchema(p.defaultFormat, p.portals)
	if err != nil {
		return fmt.Errorf("build schema for buscar_conjuntos_datos: %w", err)
	}
	const searchTitle = "Buscar conjuntos de datos abiertos de México"
	if err := registerTool[SearchDatasetsInput, SearchDatasetsOutput](s, &mcp.Tool{
		Name:        "buscar_conjuntos_datos",
		Title:       searchTitle,
		Description: "Busca conjuntos de datos abiertos en todos los portales CKAN v3 de México habilitados (API package_search en paralelo, best-effort). Devuelve resultados intercalados junto con el conteo por portal y errores parciales si algún portal no responde. Pasa el parámetro opcional portal para enfocar y paginar un portal específico (consulta listar_portales para ver los IDs).",
		InputSchema: searchSchema,
		Annotations: readOnlyOpenWorldAnnotations(searchTitle),
	}, p.handleSearchDatasetsWithReq); err != nil {
		return err
	}

	getSchema, err := buildGetSchema(p.defaultFormat, p.portals)
	if err != nil {
		return fmt.Errorf("build schema for obtener_conjunto_datos: %w", err)
	}
	const getTitle = "Obtener detalle de conjunto de datos"
	if err := registerTool[GetDatasetInput, DatasetDetailOutput](s, &mcp.Tool{
		Name:        "obtener_conjunto_datos",
		Title:       getTitle,
		Description: "Obtiene los metadatos completos y la lista acotada de recursos descargables (CSV, JSON, GeoJSON, PDF, etc.) de un conjunto de datos usando su UUID o nombre corto (slug). Si se omite el parámetro opcional portal, localiza automáticamente el conjunto en paralelo en todos los portales activos.",
		InputSchema: getSchema,
		Annotations: readOnlyOpenWorldAnnotations(getTitle),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args GetDatasetInput) *mcp.CallToolResult {
		return p.handleGetDataset(ctx, args)
	}); err != nil {
		return err
	}

	previewSchema, err := buildPreviewSchema(p.defaultFormat, p.portals)
	if err != nil {
		return fmt.Errorf("build schema for previsualizar_recurso: %w", err)
	}
	const previewTitle = "Previsualizar datos de un recurso"
	if err := registerTool[PreviewResourceInput, PreviewResourceOutput](s, &mcp.Tool{
		Name:        "previsualizar_recurso",
		Title:       previewTitle,
		Description: "Muestra una vista previa acotada de filas y columnas de un recurso usando su recurso_id (CKAN DataStore cuando está activo o lectura directa segura de los primeros 256 KiB para CSV, TSV, JSON y GeoJSON). Si se omite el parámetro opcional portal, localiza automáticamente el recurso en paralelo en todos los portales activos.",
		InputSchema: previewSchema,
		Annotations: readOnlyOpenWorldAnnotations(previewTitle),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args PreviewResourceInput) *mcp.CallToolResult {
		return p.handlePreviewResource(ctx, args)
	}); err != nil {
		return err
	}

	p.registerResourcesAndPrompts(s)

	return nil
}

// registerTool uses the low-level Server.AddTool API so the full InputSchema and
// OutputSchema (SEP-2106) are advertised in tools/list while all argument validation
// errors are returned in Spanish as CallToolResult{IsError: true} instead of English
// protocol errors.
func registerTool[In, Out any](s *mcp.Server, tool *mcp.Tool, fn func(context.Context, *mcp.CallToolRequest, In) *mcp.CallToolResult) error {
	if tool.OutputSchema == nil {
		outSchema, err := jsonschema.For[Out](&jsonschema.ForOptions{})
		if err != nil {
			return fmt.Errorf("build output schema for %s: %w", tool.Name, err)
		}
		tool.OutputSchema = outSchema
	}
	s.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args In
		var raw []byte
		if req != nil && req.Params != nil {
			raw = bytes.TrimSpace(req.Params.Arguments)
		}
		if len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&args); err != nil {
				return toolError(translateDecodeError(err)), nil
			}
			var extra any
			if err := dec.Decode(&extra); err != io.EOF {
				return toolError("los argumentos deben ser un único objeto JSON válido"), nil
			}
		}
		return fn(ctx, req, args), nil
	})
	return nil
}

func translateDecodeError(err error) string {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		if typeErr.Field != "" {
			return fmt.Sprintf("tipo inválido para el parámetro %q (recibido %s, se esperaba %s)", typeErr.Field, typeErr.Value, spanishGoType(typeErr.Type.String()))
		}
		return "los argumentos deben ser un objeto JSON con tipos válidos"
	}
	msg := err.Error()
	if strings.Contains(msg, "unknown field") {
		field := strings.TrimSpace(strings.TrimPrefix(msg, "json: unknown field "))
		return fmt.Sprintf("parámetro desconocido: %s", field)
	}
	return "los argumentos enviados no son JSON válido"
}

func spanishGoType(t string) string {
	switch {
	case strings.Contains(t, "int"):
		return "entero"
	case strings.Contains(t, "string"):
		return "texto"
	case strings.Contains(t, "bool"):
		return "booleano"
	default:
		return t
	}
}

func buildSchemaWithFormatEnum[T any](defaultFmt format.Format) (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[T](&jsonschema.ForOptions{})
	if err != nil {
		return nil, err
	}
	if prop, ok := schema.Properties["formato"]; ok {
		prop.Enum = format.ValidValues()
		if raw, err := json.Marshal(string(defaultFmt)); err == nil {
			prop.Default = raw
		}
	}
	return schema, nil
}

func setIntConstraints(schema *jsonschema.Schema, field string, minVal, maxVal *float64, defaultVal int) {
	prop, ok := schema.Properties[field]
	if !ok {
		return
	}
	// Normalize pointer-derived schema (["null", "integer"]) to plain "integer".
	prop.Type = "integer"
	prop.Types = nil
	prop.Minimum = minVal
	prop.Maximum = maxVal
	prop.Default = json.RawMessage(strconv.Itoa(defaultVal))
}

func setPortalEnum(schema *jsonschema.Schema, portals []CKANPortal) {
	prop, ok := schema.Properties["portal"]
	if !ok {
		return
	}
	prop.MaxLength = intPtr(maxPortalIDRunes)
	ids := ValidPortalIDs(portals)
	enumVals := make([]any, len(ids))
	for i, id := range ids {
		enumVals[i] = id
	}
	prop.Enum = enumVals
}

func buildListPortalsSchema(defaultFmt format.Format) (*jsonschema.Schema, error) {
	return buildSchemaWithFormatEnum[ListPortalsInput](defaultFmt)
}

func buildSearchSchema(defaultFmt format.Format, portals []CKANPortal) (*jsonschema.Schema, error) {
	schema, err := buildSchemaWithFormatEnum[SearchDatasetsInput](defaultFmt)
	if err != nil {
		return nil, err
	}
	setPortalEnum(schema, portals)
	setIntConstraints(schema, "limite", floatPtr(1), floatPtr(maxSearchLimit), defaultSearchLimit)
	setIntConstraints(schema, "inicio", floatPtr(0), nil, 0)
	if prop, ok := schema.Properties["consulta"]; ok {
		prop.MaxLength = intPtr(maxQueryRunes)
	}
	if prop, ok := schema.Properties["organizacion"]; ok {
		prop.MaxLength = intPtr(maxFilterRunes)
		prop.Pattern = orgSlugRegex.String()
	}
	if prop, ok := schema.Properties["etiqueta"]; ok {
		prop.MaxLength = intPtr(maxFilterRunes)
	}
	if prop, ok := schema.Properties["orden"]; ok {
		prop.MaxLength = intPtr(maxSortRunes)
	}
	return schema, nil
}

func buildGetSchema(defaultFmt format.Format, portals []CKANPortal) (*jsonschema.Schema, error) {
	schema, err := buildSchemaWithFormatEnum[GetDatasetInput](defaultFmt)
	if err != nil {
		return nil, err
	}
	setPortalEnum(schema, portals)
	setIntConstraints(schema, "max_recursos", floatPtr(1), floatPtr(maxResourcesLimit), defaultMaxResources)
	if prop, ok := schema.Properties["id"]; ok {
		prop.MaxLength = intPtr(maxDatasetIDRunes)
		prop.Pattern = datasetIDRx.String()
	}
	return schema, nil
}

func buildPreviewSchema(defaultFmt format.Format, portals []CKANPortal) (*jsonschema.Schema, error) {
	schema, err := buildSchemaWithFormatEnum[PreviewResourceInput](defaultFmt)
	if err != nil {
		return nil, err
	}
	setPortalEnum(schema, portals)
	setIntConstraints(schema, "limite", floatPtr(1), floatPtr(maxPreviewLimit), defaultPreviewLimit)
	setIntConstraints(schema, "inicio", floatPtr(0), nil, 0)
	if prop, ok := schema.Properties["recurso_id"]; ok {
		prop.MaxLength = intPtr(maxFilterRunes)
		prop.Pattern = resourceIDRx.String()
	}
	if prop, ok := schema.Properties["consulta"]; ok {
		prop.MaxLength = intPtr(maxPreviewQueryRunes)
	}
	return schema, nil
}

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }

func (p *DataMXProvider) resolveRequestedPortal(raw string) (CKANPortal, bool, error) {
	id := strings.ToLower(strings.TrimSpace(raw))
	if id == "" {
		return CKANPortal{}, false, nil
	}
	portal, ok := p.portalByID[id]
	if !ok {
		return CKANPortal{}, false, fmt.Errorf("portal desconocido %q; portales disponibles: %s", raw, strings.Join(ValidPortalIDs(p.portals), ", "))
	}
	return portal, true, nil
}

func (p *DataMXProvider) handleListPortals(_ context.Context, args ListPortalsInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(args.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}
	portals := make([]CKANPortal, len(p.portals))
	copy(portals, p.portals)
	out := ListPortalsOutput{
		Total:    len(portals),
		Portales: portals,
	}
	rendered, err := renderPortalsOutput(out, outFmt)
	if err != nil {
		return toolError("error interno formateando la lista de portales")
	}
	return structuredTextResult(rendered, out)
}

func (p *DataMXProvider) handleSearchDatasets(ctx context.Context, args SearchDatasetsInput) *mcp.CallToolResult {
	return p.handleSearchDatasetsWithReq(ctx, nil, args)
}

func (p *DataMXProvider) handleSearchDatasetsWithReq(ctx context.Context, req *mcp.CallToolRequest, args SearchDatasetsInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(args.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}

	targetPortal, hasPortal, err := p.resolveRequestedPortal(args.Portal)
	if err != nil {
		return toolError(err.Error())
	}

	limit := defaultSearchLimit
	if args.Limite != nil {
		limit = *args.Limite
		if limit < 1 || limit > maxSearchLimit {
			return toolError(fmt.Sprintf("el parámetro limite debe estar entre 1 y %d (recibido: %d)", maxSearchLimit, limit))
		}
	}

	start := 0
	if args.Inicio != nil {
		start = *args.Inicio
		if start < 0 {
			return toolError(fmt.Sprintf("el parámetro inicio debe ser mayor o igual a 0 (recibido: %d)", start))
		}
	}

	query, err := validateQuery(args.Consulta)
	if err != nil {
		return toolError(err.Error())
	}
	org, err := validateOrgFilter(args.Organizacion)
	if err != nil {
		return toolError(err.Error())
	}
	tag, err := validateTagFilter(args.Etiqueta)
	if err != nil {
		return toolError(err.Error())
	}
	sortExpr, err := validateSort(args.Orden)
	if err != nil {
		return toolError(err.Error())
	}

	if hasPortal || len(p.portals) == 1 {
		if !hasPortal {
			targetPortal = p.portals[0]
		}
		return p.searchSinglePortal(ctx, targetPortal, query, org, tag, limit, start, sortExpr, outFmt)
	}

	return p.searchFederated(ctx, req, query, org, tag, limit, start, sortExpr, outFmt)
}

func (p *DataMXProvider) searchSinglePortal(ctx context.Context, portal CKANPortal, query, org, tag string, limit, start int, sortExpr string, outFmt format.Format) *mcp.CallToolResult {
	endpoint := buildSearchURL(portal.BaseURL, query, org, tag, limit, start, sortExpr)

	var resp ckanResponse[ckanSearchResult]
	if _, err := p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success }); err != nil {
		telemetry.CaptureUpstreamError(ctx, "ckan.package_search", err)
		p.logger.Error("ckan package_search failed", "portal", portal.ID, "url", client.RedactURL(endpoint), "error", err)
		return toolError(formatHTTPError("buscar conjuntos de datos en "+portal.ID, err))
	}
	if !resp.Success {
		msg := extractCKANError(resp.Error)
		return toolError(fmt.Sprintf("la API de %s respondió con error: %s", portal.ID, msg))
	}

	shown := len(resp.Result.Results)
	hasMore := start+shown < resp.Result.Count
	var nextStart *int
	if hasMore {
		n := start + shown
		nextStart = &n
	}

	out := SearchDatasetsOutput{
		Portal:          portal.ID,
		Fuente:          portal.BaseURL,
		Consulta:        query,
		Total:           resp.Result.Count,
		Inicio:          start,
		Limite:          limit,
		Mostrados:       shown,
		HayMas:          hasMore,
		SiguienteInicio: nextStart,
		Conjuntos:       make([]DatasetSummary, 0, shown),
	}
	for _, pkg := range resp.Result.Results {
		out.Conjuntos = append(out.Conjuntos, p.summarizePackage(portal, pkg))
	}

	rendered, err := renderSearchOutput(out, outFmt)
	if err != nil {
		return toolError("error interno formateando la respuesta")
	}
	return structuredTextResult(rendered, out)
}

type portalSearchOutcome struct {
	portal    CKANPortal
	count     int
	summaries []DatasetSummary
	ok        bool
	errMsg    string
	rawErr    error
}

func (p *DataMXProvider) searchFederated(ctx context.Context, req *mcp.CallToolRequest, query, org, tag string, limit, start int, sortExpr string, outFmt format.Format) *mcp.CallToolResult {
	fedCtx, cancel := context.WithTimeout(ctx, p.federatedTimeout)
	defer cancel()

	outcomes := make([]portalSearchOutcome, len(p.portals))
	sem := make(chan struct{}, p.federatedConcurrency)
	var (
		wg        sync.WaitGroup
		completed atomic.Int32
	)
	totalPortals := float64(len(p.portals))

	for i, portal := range p.portals {
		wg.Add(1)
		go func(idx int, pt CKANPortal) {
			defer wg.Done()
			defer func() {
				done := completed.Add(1)
				notifyToolProgress(fedCtx, req, float64(done), totalPortals, fmt.Sprintf("Consultado portal %s (%d/%d)", pt.ID, done, len(p.portals)))
			}()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-fedCtx.Done():
				outcomes[idx] = portalSearchOutcome{
					portal: pt,
					errMsg: formatHTTPError("buscar en "+pt.ID, fedCtx.Err()),
					rawErr: fedCtx.Err(),
				}
				return
			}

			endpoint := buildSearchURL(pt.BaseURL, query, org, tag, limit, start, sortExpr)
			var resp ckanResponse[ckanSearchResult]
			if _, err := p.httpClient.GetJSONConditional(fedCtx, endpoint, &resp, func() bool { return resp.Success }); err != nil {
				outcomes[idx] = portalSearchOutcome{
					portal: pt,
					errMsg: formatHTTPError("buscar en "+pt.ID, err),
					rawErr: fmt.Errorf("%s: %w", pt.ID, err),
				}
				return
			}
			if !resp.Success {
				msg := extractCKANError(resp.Error)
				outcomes[idx] = portalSearchOutcome{
					portal: pt,
					errMsg: fmt.Sprintf("error de la API en %s: %s", pt.ID, msg),
					rawErr: fmt.Errorf("%s: ckan api error: %s", pt.ID, msg),
				}
				return
			}

			summaries := make([]DatasetSummary, 0, len(resp.Result.Results))
			for _, pkg := range resp.Result.Results {
				summaries = append(summaries, p.summarizePackage(pt, pkg))
			}
			outcomes[idx] = portalSearchOutcome{
				portal:    pt,
				count:     resp.Result.Count,
				summaries: summaries,
				ok:        true,
			}
		}(i, portal)
	}
	wg.Wait()

	var (
		totalCount   int
		successCount int
		counts       []PortalSearchCount
		portalErrors []PortalSearchError
		rawErrs      []error
		maxLen       int
	)
	for _, o := range outcomes {
		if o.ok {
			successCount++
			totalCount += o.count
			if o.count > 0 {
				counts = append(counts, PortalSearchCount{
					Portal: o.portal.ID,
					Nombre: o.portal.Nombre,
					Total:  o.count,
				})
			}
			if len(o.summaries) > maxLen {
				maxLen = len(o.summaries)
			}
			continue
		}
		portalErrors = append(portalErrors, PortalSearchError{
			Portal: o.portal.ID,
			Error:  o.errMsg,
		})
		if o.rawErr != nil {
			rawErrs = append(rawErrs, o.rawErr)
		}
	}

	if successCount == 0 {
		joined := errors.Join(rawErrs...)
		telemetry.CaptureUpstreamError(ctx, "ckan.federated_package_search", joined)
		p.logger.Error("federated ckan package_search failed across all portals", "portals", len(p.portals), "error", joined)
		return toolError("no fue posible consultar ninguno de los portales de datos abiertos en este momento")
	}

	if len(portalErrors) > 0 {
		for _, pe := range portalErrors {
			p.logger.Warn("federated search partial failure", "portal", pe.Portal, "error", pe.Error)
		}
	}

	// Interleave results round-robin across portals in deterministic catalog order.
	merged := make([]DatasetSummary, 0, min(limit, totalCount))
	for round := 0; round < maxLen && len(merged) < limit; round++ {
		for _, o := range outcomes {
			if !o.ok || round >= len(o.summaries) {
				continue
			}
			merged = append(merged, o.summaries[round])
			if len(merged) >= limit {
				break
			}
		}
	}

	hasMore := start+len(merged) < totalCount
	var aviso string
	if hasMore {
		aviso = "Para paginar resultados completos de un portal específico, especifica el parámetro 'portal' junto con 'inicio'."
	}

	out := SearchDatasetsOutput{
		Fuente:              fmt.Sprintf("federado (%d/%d portales)", successCount, len(p.portals)),
		PortalesConsultados: len(p.portals),
		PortalesExitosos:    successCount,
		Consulta:            query,
		Total:               totalCount,
		Inicio:              start,
		Limite:              limit,
		Mostrados:           len(merged),
		HayMas:              hasMore,
		Conjuntos:           merged,
		ConteoPorPortal:     counts,
		ErroresPortales:     portalErrors,
		Aviso:               aviso,
	}

	rendered, err := renderSearchOutput(out, outFmt)
	if err != nil {
		return toolError("error interno formateando la respuesta")
	}
	return structuredTextResult(rendered, out)
}

type portalResolveOutcome struct {
	notFound bool
	err      error
}

type portalResolveResult[T any] struct {
	portal        CKANPortal
	value         T
	found         bool
	notFoundCount int
	upstreamErrs  []error
}

// resolveAcrossPortals queries portals concurrently and cancels remaining requests as soon as one succeeds.
func resolveAcrossPortals[T any](
	ctx context.Context,
	portals []CKANPortal,
	timeout time.Duration,
	concurrency int,
	fetch func(ctx context.Context, portal CKANPortal) (value T, notFound bool, err error),
) portalResolveResult[T] {
	fedCtx, cancelTimeout := context.WithTimeout(ctx, timeout)
	defer cancelTimeout()
	resolveCtx, cancelFound := context.WithCancel(fedCtx)
	defer cancelFound()

	outcomes := make([]portalResolveOutcome, len(portals))
	sem := make(chan struct{}, concurrency)
	var (
		wg           sync.WaitGroup
		winOnce      sync.Once
		found        bool
		winnerPortal CKANPortal
		winnerVal    T
	)

	for i, portal := range portals {
		wg.Add(1)
		go func(idx int, pt CKANPortal) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-resolveCtx.Done():
				outcomes[idx] = portalResolveOutcome{err: resolveCtx.Err()}
				return
			}

			val, notFound, err := fetch(resolveCtx, pt)
			if err == nil && !notFound {
				winOnce.Do(func() {
					found = true
					winnerPortal = pt
					winnerVal = val
					cancelFound()
				})
				return
			}
			outcomes[idx] = portalResolveOutcome{notFound: notFound, err: err}
		}(i, portal)
	}
	wg.Wait()

	if found {
		return portalResolveResult[T]{
			portal: winnerPortal,
			value:  winnerVal,
			found:  true,
		}
	}

	var (
		notFoundCount int
		upstreamErrs  []error
	)
	for i, o := range outcomes {
		if o.notFound {
			notFoundCount++
			continue
		}
		if o.err != nil {
			upstreamErrs = append(upstreamErrs, fmt.Errorf("%s: %w", portals[i].ID, o.err))
		}
	}
	return portalResolveResult[T]{
		notFoundCount: notFoundCount,
		upstreamErrs:  upstreamErrs,
	}
}

func isCKANNotFoundError(raw any) bool {
	if raw == nil {
		return false
	}
	switch v := raw.(type) {
	case string:
		return strings.Contains(strings.ToLower(v), "not found")
	case map[string]any:
		if typ, ok := v["__type"].(string); ok && strings.Contains(strings.ToLower(typ), "not found") {
			return true
		}
		if msg, ok := v["message"].(string); ok && strings.Contains(strings.ToLower(msg), "not found") {
			return true
		}
	}
	return false
}

func (p *DataMXProvider) fetchDatasetFromPortal(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
	params := url.Values{}
	params.Set("id", id)
	endpoint := portal.BaseURL + "/api/3/action/package_show?" + params.Encode()

	var resp ckanResponse[ckanPackage]
	if _, err := p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success }); err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return ckanPackage{}, true, nil
		}
		return ckanPackage{}, false, err
	}
	if !resp.Success {
		if isCKANNotFoundError(resp.Error) {
			return ckanPackage{}, true, nil
		}
		return ckanPackage{}, false, fmt.Errorf("ckan api error: %s", extractCKANError(resp.Error))
	}
	return resp.Result, false, nil
}

func (p *DataMXProvider) handleGetDataset(ctx context.Context, args GetDatasetInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(args.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}

	targetPortal, hasPortal, err := p.resolveRequestedPortal(args.Portal)
	if err != nil {
		return toolError(err.Error())
	}

	id := strings.TrimSpace(args.ID)
	if id == "" {
		return toolError("el parámetro id es obligatorio (UUID o slug del conjunto de datos)")
	}
	if !datasetIDRx.MatchString(id) {
		return toolError("el parámetro id no es válido; usa solo letras ASCII, números, '.', '_' o '-' (máx. 200 caracteres)")
	}

	maxRes := defaultMaxResources
	if args.MaxRecursos != nil {
		maxRes = *args.MaxRecursos
		if maxRes < 1 || maxRes > maxResourcesLimit {
			return toolError(fmt.Sprintf("el parámetro max_recursos debe estar entre 1 y %d (recibido: %d)", maxResourcesLimit, maxRes))
		}
	}

	if hasPortal || len(p.portals) == 1 {
		if !hasPortal {
			targetPortal = p.portals[0]
		}
		pkg, notFound, fetchErr := p.fetchDatasetFromPortal(ctx, targetPortal, id)
		if fetchErr != nil {
			telemetry.CaptureUpstreamError(ctx, "ckan.package_show", fetchErr)
			p.logger.Error("ckan package_show failed", "portal", targetPortal.ID, "url", client.RedactURL(targetPortal.BaseURL+"/api/3/action/package_show"), "error", fetchErr)
			return toolError(formatHTTPError("obtener conjunto de datos en "+targetPortal.ID, fetchErr))
		}
		if notFound {
			return toolError(fmt.Sprintf("no se encontró el conjunto de datos %q en %s", id, targetPortal.ID))
		}
		out := p.detailPackage(targetPortal, pkg, maxRes)
		rendered, err := renderDetailOutput(out, outFmt)
		if err != nil {
			return toolError("error interno formateando la respuesta")
		}
		return structuredTextResult(rendered, out)
	}

	resolved := resolveAcrossPortals(ctx, p.portals, p.federatedTimeout, p.federatedConcurrency, func(rCtx context.Context, pt CKANPortal) (ckanPackage, bool, error) {
		return p.fetchDatasetFromPortal(rCtx, pt, id)
	})
	if !resolved.found {
		if resolved.notFoundCount == 0 && len(resolved.upstreamErrs) > 0 {
			joined := errors.Join(resolved.upstreamErrs...)
			telemetry.CaptureUpstreamError(ctx, "ckan.federated_package_show", joined)
			p.logger.Error("federated ckan package_show failed across all portals", "dataset_id", id, "error", joined)
			return toolError("no fue posible consultar los portales de datos abiertos para obtener el conjunto de datos")
		}
		msg := fmt.Sprintf("no se encontró el conjunto de datos %q en ninguno de los %d portales consultados", id, len(p.portals))
		if len(resolved.upstreamErrs) > 0 {
			msg += fmt.Sprintf(" (%d portales no estuvieron disponibles)", len(resolved.upstreamErrs))
		}
		return toolError(msg)
	}

	out := p.detailPackage(resolved.portal, resolved.value, maxRes)
	rendered, err := renderDetailOutput(out, outFmt)
	if err != nil {
		return toolError("error interno formateando la respuesta")
	}
	return structuredTextResult(rendered, out)
}

func buildSearchURL(baseURL, query, org, tag string, limit, start int, sortExpr string) string {
	params := url.Values{}
	if query != "" {
		params.Set("q", query)
	}

	var filters []string
	if org != "" {
		filters = append(filters, "organization:"+org)
	}
	if tag != "" {
		filters = append(filters, "tags:"+tag)
	}
	if len(filters) > 0 {
		params.Set("fq", strings.Join(filters, " "))
	}

	params.Set("rows", strconv.Itoa(limit))
	params.Set("start", strconv.Itoa(start))

	if sortExpr != "" {
		params.Set("sort", sortExpr)
	}

	return baseURL + "/api/3/action/package_search?" + params.Encode()
}

func validateQuery(raw string) (string, error) {
	q := strings.TrimSpace(raw)
	if q == "" {
		return "", nil
	}
	if utf8.RuneCountInString(q) > maxQueryRunes {
		return "", fmt.Errorf("el parámetro consulta excede el máximo de %d caracteres", maxQueryRunes)
	}
	wildcards := 0
	for _, r := range q {
		if unicode.IsControl(r) && r != ' ' {
			return "", fmt.Errorf("el parámetro consulta contiene caracteres de control no permitidos")
		}
		if r == '*' || r == '?' {
			wildcards++
		}
	}
	if strings.Contains(q, "{!") {
		return "", fmt.Errorf("el parámetro consulta contiene operadores no permitidos")
	}
	if q == "*:*" || q == "*" || strings.Contains(q, "*:*") {
		return "", fmt.Errorf("el parámetro consulta no acepta comodines globales como %q; omite consulta para listar resultados", "*:*")
	}
	if wildcards > maxQueryWildcards {
		return "", fmt.Errorf("el parámetro consulta permite como máximo %d comodines ('*' o '?')", maxQueryWildcards)
	}
	for _, tok := range strings.Fields(q) {
		if len(tok) >= 2 && strings.HasPrefix(tok, "/") && strings.HasSuffix(tok, "/") {
			return "", fmt.Errorf("el parámetro consulta no admite expresiones regulares")
		}
	}
	return q, nil
}

func validateOrgFilter(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	if !orgSlugRegex.MatchString(v) {
		return "", fmt.Errorf("el parámetro organizacion %q no es válido; usa solo letras ASCII, números, '.', '_' o '-' (máx. 128, sin espacios ni operadores)", v)
	}
	if _, reserved := reservedSolrKeywords[strings.ToUpper(v)]; reserved {
		return "", fmt.Errorf("el parámetro organizacion %q no puede ser un operador reservado", v)
	}
	return v, nil
}

func validateTagFilter(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	if !tagFilterRegex.MatchString(v) {
		return "", fmt.Errorf("el parámetro etiqueta %q no es válido; usa solo letras, números, '.', '_' o '-' (máx. 128, sin espacios ni operadores como '*' o ':')", v)
	}
	if _, reserved := reservedSolrKeywords[strings.ToUpper(v)]; reserved {
		return "", fmt.Errorf("el parámetro etiqueta %q no puede ser un operador reservado", v)
	}
	return v, nil
}

func validateSort(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if utf8.RuneCountInString(trimmed) > maxSortRunes {
		return "", fmt.Errorf("el parámetro orden excede el máximo de %d caracteres", maxSortRunes)
	}
	parts := strings.Split(trimmed, ",")
	if len(parts) > maxSortClauses {
		return "", fmt.Errorf("el parámetro orden admite máximo %d criterios separados por coma", maxSortClauses)
	}

	normalized := make([]string, 0, len(parts))
	for _, part := range parts {
		tokens := strings.Fields(strings.TrimSpace(part))
		if len(tokens) == 0 || len(tokens) > 2 {
			return "", fmt.Errorf("cláusula de orden inválida %q; usa '<campo> <asc|desc>' (campos permitidos: score, metadata_modified, metadata_created, name, title, views_recent)", strings.TrimSpace(part))
		}
		field := strings.ToLower(tokens[0])
		if _, ok := allowedSortFields[field]; !ok {
			return "", fmt.Errorf("campo de orden no permitido %q; valores válidos: score, metadata_modified, metadata_created, name, title, views_recent", tokens[0])
		}
		dir := "desc"
		if len(tokens) == 2 {
			dir = strings.ToLower(tokens[1])
			if dir != "asc" && dir != "desc" {
				return "", fmt.Errorf("dirección de orden inválida %q para %q; usa 'asc' o 'desc'", tokens[1], field)
			}
		}
		normalized = append(normalized, field+" "+dir)
	}
	return strings.Join(normalized, ", "), nil
}

func (p *DataMXProvider) summarizePackage(portal CKANPortal, pkg ckanPackage) DatasetSummary {
	org := ""
	if pkg.Organization != nil {
		org = truncateText(sanitizeUntrustedText(firstNonEmpty(pkg.Organization.Title, pkg.Organization.Name), false), maxTitleRunes)
	}

	return DatasetSummary{
		Portal:           portal.ID,
		ID:               sanitizeUntrustedText(pkg.ID, false),
		Nombre:           truncateText(sanitizeUntrustedText(pkg.Name, false), maxTitleRunes),
		Titulo:           truncateText(sanitizeUntrustedText(firstNonEmpty(pkg.Title, pkg.Name), false), maxTitleRunes),
		Descripcion:      truncateText(cleanWhitespace(sanitizeUntrustedText(pkg.Notes, false)), maxSummaryRunes),
		Organizacion:     org,
		Etiquetas:        extractTagNames(pkg.Tags),
		NumRecursos:      len(pkg.Resources),
		FormatosRecursos: extractUniqueFormats(pkg.Resources),
		Actualizado:      shortDate(pkg.MetadataModified),
		URL:              datasetURL(portal.BaseURL, pkg.Name, pkg.ID),
	}
}

func (p *DataMXProvider) detailPackage(portal CKANPortal, pkg ckanPackage, maxRes int) DatasetDetailOutput {
	org := ""
	if pkg.Organization != nil {
		org = truncateText(sanitizeUntrustedText(firstNonEmpty(pkg.Organization.Title, pkg.Organization.Name), false), maxTitleRunes)
	}

	totalRes := len(pkg.Resources)
	limit := totalRes
	truncated := false
	if maxRes > 0 && totalRes > maxRes {
		limit = maxRes
		truncated = true
	}

	resources := make([]ResourceDetail, 0, limit)
	for _, r := range pkg.Resources[:limit] {
		rawSize := string(r.Size)
		normFmt := normalizeResourceFormat(r.Format)
		resources = append(resources, ResourceDetail{
			ID:            sanitizeUntrustedText(r.ID, false),
			Nombre:        truncateText(sanitizeUntrustedText(firstNonEmpty(r.Name, normFmt, r.ID), false), maxTitleRunes),
			Formato:       normFmt,
			Descripcion:   truncateText(cleanWhitespace(sanitizeUntrustedText(r.Description, false)), maxResourceDescRunes),
			URL:           sanitizeExternalURL(r.URL),
			Tamano:        rawSize,
			TamanoLegible: formatHumanSize(rawSize),
			Actualizado:   shortDate(firstNonEmpty(r.LastModified, r.MetadataModified)),
		})
	}

	return DatasetDetailOutput{
		Portal:            portal.ID,
		Fuente:            portal.BaseURL,
		ID:                sanitizeUntrustedText(pkg.ID, false),
		Nombre:            truncateText(sanitizeUntrustedText(pkg.Name, false), maxTitleRunes),
		Titulo:            truncateText(sanitizeUntrustedText(firstNonEmpty(pkg.Title, pkg.Name), false), maxTitleRunes),
		Descripcion:       truncateText(strings.TrimSpace(sanitizeUntrustedText(pkg.Notes, true)), maxDetailDescRunes),
		Organizacion:      org,
		Licencia:          truncateText(sanitizeUntrustedText(firstNonEmpty(pkg.LicenseTitle, pkg.LicenseID), false), maxTitleRunes),
		Creado:            shortDate(pkg.MetadataCreated),
		Actualizado:       shortDate(pkg.MetadataModified),
		Etiquetas:         extractTagNames(pkg.Tags),
		URL:               datasetURL(portal.BaseURL, pkg.Name, pkg.ID),
		TotalRecursos:     totalRes,
		RecursosMostrados: len(resources),
		RecursosTruncados: truncated,
		Recursos:          resources,
	}
}

func datasetURL(baseURL, name, id string) string {
	slug := firstNonEmpty(name, id)
	if slug == "" {
		return baseURL
	}
	return baseURL + "/dataset/" + url.PathEscape(slug)
}

func renderSearchOutput(out SearchDatasetsOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Resultados en %s\n\n", out.Fuente)
		if out.Portal != "" {
			fmt.Fprintf(&b, "- **Portal:** `%s`\n", out.Portal)
		}
		if out.Consulta != "" {
			fmt.Fprintf(&b, "- **Consulta:** %s\n", out.Consulta)
		}
		fmt.Fprintf(&b, "- **Total encontrados:** %d\n", out.Total)
		fmt.Fprintf(&b, "- **Mostrados:** %d (inicio: %d, límite: %d)\n", out.Mostrados, out.Inicio, out.Limite)
		if out.HayMas && out.SiguienteInicio != nil {
			fmt.Fprintf(&b, "- **Siguiente página:** `inicio=%d`\n", *out.SiguienteInicio)
		}
		if out.Aviso != "" {
			fmt.Fprintf(&b, "- **Aviso:** %s\n", out.Aviso)
		}
		b.WriteByte('\n')

		if len(out.Conjuntos) == 0 {
			if out.Total > 0 && out.Inicio >= out.Total {
				fmt.Fprintf(&b, "No hay resultados en `inicio=%d`; el total disponible es %d. Usa un valor menor que %d.\n", out.Inicio, out.Total, out.Total)
			} else {
				b.WriteString("No se encontraron conjuntos de datos con los criterios indicados.\n")
			}
		} else {
			headers := []string{"Portal", "Nombre", "Título", "Organización", "Recursos", "Formatos", "Actualizado", "Descripción", "URL"}
			rows := make([][]string, 0, len(out.Conjuntos))
			for _, ds := range out.Conjuntos {
				rows = append(rows, []string{
					ds.Portal,
					ds.Nombre,
					ds.Titulo,
					ds.Organizacion,
					strconv.Itoa(ds.NumRecursos),
					strings.Join(ds.FormatosRecursos, ", "),
					ds.Actualizado,
					truncateText(ds.Descripcion, maxMarkdownDesc),
					ds.URL,
				})
			}
			format.WriteMarkdownTable(&b, headers, rows)
		}

		if len(out.ConteoPorPortal) > 0 {
			b.WriteString("\n\n### Conteo por portal\n\n")
			cHeaders := []string{"Portal", "Nombre", "Total"}
			cRows := make([][]string, 0, len(out.ConteoPorPortal))
			for _, c := range out.ConteoPorPortal {
				cRows = append(cRows, []string{c.Portal, c.Nombre, strconv.Itoa(c.Total)})
			}
			format.WriteMarkdownTable(&b, cHeaders, cRows)
		}
		if len(out.ErroresPortales) > 0 {
			b.WriteString("\n\n### Portales no disponibles\n\n")
			eHeaders := []string{"Portal", "Error"}
			eRows := make([][]string, 0, len(out.ErroresPortales))
			for _, e := range out.ErroresPortales {
				eRows = append(eRows, []string{e.Portal, e.Error})
			}
			format.WriteMarkdownTable(&b, eHeaders, eRows)
		}
		return strings.TrimSpace(b.String()), nil
	default: // format.FormatTOON
		var w format.TOONWriter
		w.WriteOptionalField("portal", out.Portal)
		w.WriteField("fuente", out.Fuente)
		if out.PortalesConsultados > 0 {
			w.WriteInt("portales_consultados", out.PortalesConsultados)
			w.WriteInt("portales_exitosos", out.PortalesExitosos)
		}
		w.WriteOptionalField("consulta", out.Consulta)
		w.WriteInt("total", out.Total)
		w.WriteInt("inicio", out.Inicio)
		w.WriteInt("limite", out.Limite)
		w.WriteInt("mostrados", out.Mostrados)
		w.WriteBool("hay_mas", out.HayMas)
		if out.SiguienteInicio != nil {
			w.WriteInt("siguiente_inicio", *out.SiguienteInicio)
		}
		w.WriteOptionalField("aviso", out.Aviso)

		headers := []string{"portal", "id", "nombre", "titulo", "organizacion", "etiquetas", "num_recursos", "formatos", "actualizado", "url", "descripcion"}
		rows := make([][]string, 0, len(out.Conjuntos))
		for _, ds := range out.Conjuntos {
			rows = append(rows, []string{
				ds.Portal,
				ds.ID,
				ds.Nombre,
				ds.Titulo,
				ds.Organizacion,
				strings.Join(ds.Etiquetas, "|"),
				strconv.Itoa(ds.NumRecursos),
				strings.Join(ds.FormatosRecursos, "|"),
				ds.Actualizado,
				ds.URL,
				ds.Descripcion,
			})
		}
		w.WriteTable("conjuntos", headers, rows)

		if len(out.ConteoPorPortal) > 0 {
			cHeaders := []string{"portal", "nombre", "total"}
			cRows := make([][]string, 0, len(out.ConteoPorPortal))
			for _, c := range out.ConteoPorPortal {
				cRows = append(cRows, []string{c.Portal, c.Nombre, strconv.Itoa(c.Total)})
			}
			w.WriteTable("conteo_por_portal", cHeaders, cRows)
		}
		if len(out.ErroresPortales) > 0 {
			eHeaders := []string{"portal", "error"}
			eRows := make([][]string, 0, len(out.ErroresPortales))
			for _, e := range out.ErroresPortales {
				eRows = append(eRows, []string{e.Portal, e.Error})
			}
			w.WriteTable("errores_portales", eHeaders, eRows)
		}
		return w.String(), nil
	}
}

func renderDetailOutput(out DatasetDetailOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## %s\n\n", out.Titulo)
		if out.Portal != "" {
			fmt.Fprintf(&b, "- **Portal:** `%s` (%s)\n", out.Portal, out.Fuente)
		}
		fmt.Fprintf(&b, "- **ID:** `%s`\n", out.ID)
		fmt.Fprintf(&b, "- **Nombre (slug):** `%s`\n", out.Nombre)
		if out.Organizacion != "" {
			fmt.Fprintf(&b, "- **Organización:** %s\n", out.Organizacion)
		}
		if out.Licencia != "" {
			fmt.Fprintf(&b, "- **Licencia:** %s\n", out.Licencia)
		}
		if out.Creado != "" {
			fmt.Fprintf(&b, "- **Creado:** %s\n", out.Creado)
		}
		if out.Actualizado != "" {
			fmt.Fprintf(&b, "- **Actualizado:** %s\n", out.Actualizado)
		}
		if len(out.Etiquetas) > 0 {
			fmt.Fprintf(&b, "- **Etiquetas:** %s\n", strings.Join(out.Etiquetas, ", "))
		}
		fmt.Fprintf(&b, "- **URL:** %s\n\n", out.URL)

		if out.Descripcion != "" {
			b.WriteString("### Descripción\n\n")
			b.WriteString(out.Descripcion)
			b.WriteString("\n\n")
		}

		fmt.Fprintf(&b, "### Recursos (%d de %d)\n\n", out.RecursosMostrados, out.TotalRecursos)
		if len(out.Recursos) == 0 {
			b.WriteString("Este conjunto de datos no tiene recursos publicados.\n")
			return strings.TrimSpace(b.String()), nil
		}

		headers := []string{"Nombre", "Formato", "Tamaño", "Actualizado", "URL"}
		rows := make([][]string, 0, len(out.Recursos))
		for _, r := range out.Recursos {
			sizeDisplay := firstNonEmpty(r.TamanoLegible, r.Tamano)
			rows = append(rows, []string{r.Nombre, r.Formato, sizeDisplay, r.Actualizado, r.URL})
		}
		format.WriteMarkdownTable(&b, headers, rows)
		if out.RecursosTruncados {
			fmt.Fprintf(&b, "\n> Se mostraron %d de %d recursos. Usa `max_recursos` (máx. %d) para ver más.\n", out.RecursosMostrados, out.TotalRecursos, maxResourcesLimit)
		}
		return strings.TrimSpace(b.String()), nil
	default: // format.FormatTOON
		var w format.TOONWriter
		w.WriteField("portal", out.Portal)
		w.WriteField("fuente", out.Fuente)
		w.WriteField("id", out.ID)
		w.WriteField("nombre", out.Nombre)
		w.WriteField("titulo", out.Titulo)
		w.WriteOptionalField("organizacion", out.Organizacion)
		w.WriteOptionalField("licencia", out.Licencia)
		w.WriteOptionalField("creado", out.Creado)
		w.WriteOptionalField("actualizado", out.Actualizado)
		w.WriteField("url", out.URL)
		w.WriteOptionalField("descripcion", out.Descripcion)
		if len(out.Etiquetas) > 0 {
			w.WriteInlineList("etiquetas", out.Etiquetas)
		}
		w.WriteInt("total_recursos", out.TotalRecursos)
		w.WriteInt("recursos_mostrados", out.RecursosMostrados)
		w.WriteBool("recursos_truncados", out.RecursosTruncados)

		headers := []string{"id", "nombre", "formato", "tamano_legible", "actualizado", "url", "descripcion"}
		rows := make([][]string, 0, len(out.Recursos))
		for _, r := range out.Recursos {
			sizeDisplay := firstNonEmpty(r.TamanoLegible, r.Tamano)
			rows = append(rows, []string{r.ID, r.Nombre, r.Formato, sizeDisplay, r.Actualizado, r.URL, r.Descripcion})
		}
		w.WriteTable("recursos", headers, rows)
		return w.String(), nil
	}
}

// CKAN API response structures.
type ckanResponse[T any] struct {
	Help    string `json:"help"`
	Success bool   `json:"success"`
	Result  T      `json:"result"`
	Error   any    `json:"error"`
}

type ckanSearchResult struct {
	Count   int           `json:"count"`
	Results []ckanPackage `json:"results"`
}

type ckanPackage struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Title            string            `json:"title"`
	Notes            string            `json:"notes"`
	LicenseID        string            `json:"license_id"`
	LicenseTitle     string            `json:"license_title"`
	MetadataCreated  string            `json:"metadata_created"`
	MetadataModified string            `json:"metadata_modified"`
	Organization     *ckanOrganization `json:"organization"`
	Tags             []ckanTag         `json:"tags"`
	Resources        []ckanResource    `json:"resources"`
}

type ckanOrganization struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

type ckanTag struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
}

type ckanResource struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Format           string   `json:"format"`
	Description      string   `json:"description"`
	URL              string   `json:"url"`
	Size             flexSize `json:"size"`
	DatastoreActive  bool     `json:"datastore_active"`
	LastModified     string   `json:"last_modified"`
	MetadataModified string   `json:"metadata_modified"`
}

// flexSize handles CKAN resource sizes encoded as null, integer, float, or string.
type flexSize string

func (f *flexSize) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = ""
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		*f = flexSize(strings.TrimSpace(s))
		return nil
	}
	var num json.Number
	if err := json.Unmarshal(data, &num); err == nil {
		*f = flexSize(num.String())
		return nil
	}
	*f = flexSize(strings.Trim(trimmed, `"`))
	return nil
}

func extractCKANError(raw any) string {
	if raw == nil {
		return "error desconocido"
	}
	var msg string
	switch v := raw.(type) {
	case string:
		msg = v
	case map[string]any:
		if m, ok := v["message"].(string); ok && strings.TrimSpace(m) != "" {
			msg = strings.TrimSpace(m)
		} else if typ, ok := v["__type"].(string); ok && strings.TrimSpace(typ) != "" {
			msg = strings.TrimSpace(typ)
		} else if data, err := json.Marshal(v); err == nil {
			msg = string(data)
		} else {
			msg = fmt.Sprintf("%v", v)
		}
	default:
		msg = fmt.Sprintf("%v", raw)
	}
	return truncateText(cleanWhitespace(sanitizeUntrustedText(msg, false)), maxCKANErrorRunes)
}

// sanitizeUntrustedText removes control characters, BiDi overrides, zero-width invisibles,
// variation selectors, interlinear annotations, and Unicode Tag characters (U+E0000-U+E007F)
// commonly abused for indirect prompt injection.
func sanitizeUntrustedText(s string, preserveNewlines bool) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if isInvisibleOrBidi(r) {
			continue
		}
		if unicode.IsControl(r) {
			if preserveNewlines && (r == '\n' || r == '\t') {
				b.WriteRune(r)
				continue
			}
			if r == '\r' {
				continue
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isInvisibleOrBidi(r rune) bool {
	// Unicode Tags block (U+E0000..U+E007F) and Variation Selectors Supplement (U+E0100..U+E01EF)
	if (r >= 0xE0000 && r <= 0xE007F) || (r >= 0xE0100 && r <= 0xE01EF) {
		return true
	}
	// BiDi isolates, embeddings, overrides
	if (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
		return true
	}
	// Word Joiner & Invisible Operators (U+2060..U+2064)
	if r >= 0x2060 && r <= 0x2064 {
		return true
	}
	// Variation Selectors (U+FE00..U+FE0F) and Interlinear Annotation controls (U+FFF9..U+FFFB)
	if (r >= 0xFE00 && r <= 0xFE0F) || (r >= 0xFFF9 && r <= 0xFFFB) {
		return true
	}
	switch r {
	case 0x00AD, 0x061C, 0x180E, 0x200B, 0x200C, 0x200D, 0x200E, 0x200F, 0xFEFF:
		return true
	}
	return false
}

// sanitizeExternalURL permits only well-formed http/https URLs without embedded credentials.
func sanitizeExternalURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	if strings.TrimSpace(u.Hostname()) == "" || u.User != nil {
		return ""
	}
	return u.String()
}

func formatHTTPError(action string, err error) string {
	var httpErr *client.HTTPError
	switch {
	case errors.As(err, &httpErr):
		return fmt.Sprintf("error HTTP %d al %s", httpErr.StatusCode, action)
	case errors.Is(err, context.Canceled):
		return fmt.Sprintf("la solicitud fue cancelada al %s", action)
	case errors.Is(err, client.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("se agotó el tiempo de espera al %s", action)
	case errors.Is(err, client.ErrBodyTooLarge):
		return fmt.Sprintf("la respuesta excede el tamaño máximo permitido al %s", action)
	case errors.Is(err, client.ErrInvalidJSON):
		return fmt.Sprintf("la respuesta del servidor no contiene JSON válido al %s", action)
	case errors.Is(err, client.ErrUnsafeURL):
		return fmt.Sprintf("la URL del recurso no está permitida por seguridad al %s", action)
	default:
		return fmt.Sprintf("no fue posible conectar con el servicio al %s", action)
	}
}

func normalizeResourceFormat(raw string) string {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.Trim(cleaned, `"'`)
	cleaned = strings.TrimLeft(cleaned, ".")
	cleaned = strings.ToUpper(strings.TrimSpace(cleaned))
	if cleaned == "" {
		return ""
	}
	if mapped, ok := formatAliases[cleaned]; ok {
		return mapped
	}
	return cleaned
}

func formatHumanSize(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	val, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || val < 0 {
		return trimmed
	}
	switch {
	case val >= 1<<30:
		return fmt.Sprintf("%.1f GB", val/(1<<30))
	case val >= 1<<20:
		return fmt.Sprintf("%.1f MB", val/(1<<20))
	case val >= 1<<10:
		return fmt.Sprintf("%.1f KB", val/(1<<10))
	default:
		return fmt.Sprintf("%.0f B", val)
	}
}

func extractTagNames(tags []ckanTag) []string {
	if len(tags) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		if name := truncateText(sanitizeUntrustedText(firstNonEmpty(t.DisplayName, t.Name), false), maxTitleRunes); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func extractUniqueFormats(resources []ckanResource) []string {
	seen := make(map[string]struct{}, len(resources))
	out := make([]string, 0, len(resources))
	for _, r := range resources {
		f := normalizeResourceFormat(r.Format)
		if f == "" {
			continue
		}
		if _, exists := seen[f]; exists {
			continue
		}
		seen[f] = struct{}{}
		out = append(out, f)
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func cleanWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateText(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:maxRunes])) + "..."
}

func shortDate(ts string) string {
	ts = strings.TrimSpace(ts)
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}

func structuredTextResult(text string, structured any) *mcp.CallToolResult {
	res := &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: text},
		},
	}
	if structured != nil {
		if raw, err := json.Marshal(structured); err == nil {
			res.StructuredContent = json.RawMessage(raw)
		}
	}
	return res
}

func notifyToolProgress(ctx context.Context, req *mcp.CallToolRequest, progress, total float64, message string) {
	if req == nil || req.Params == nil || req.Session == nil {
		return
	}
	token := req.Params.GetProgressToken()
	if token == nil {
		return
	}
	_ = req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
		ProgressToken: token,
		Progress:      progress,
		Total:         total,
		Message:       message,
	})
}

func toolError(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{
			&mcp.TextContent{Text: msg},
		},
	}
}
