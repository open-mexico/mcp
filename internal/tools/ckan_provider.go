package tools

import (
	"context"
	"errors"
	"fmt"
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

// CKANProvider aliases DataMXProvider to reflect its federated multi-portal CKAN v3 scope.
type CKANProvider = DataMXProvider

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
		portal.Plataforma = portal.platform()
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
	Portal       string `json:"portal,omitempty" jsonschema:"Identificador opcional del portal de datos abiertos (obtenido con listar_portales). Si se omite, busca en todos los portales activos (CKAN v3 y DKAN) en paralelo; úsalo para enfocar o paginar un portal específico."`
	Organizacion string `json:"organizacion,omitempty" jsonschema:"Slug exacto de la organización en el portal (solo letras ASCII, números, '.', '_' o '-')."`
	Etiqueta     string `json:"etiqueta,omitempty" jsonschema:"Etiqueta exacta para filtrar conjuntos de datos (sin espacios ni operadores Solr)."`
	Limite       *int   `json:"limite,omitempty" jsonschema:"Número máximo de conjuntos a devolver por página (default 5, entre 1 y 50)."`
	Inicio       *int   `json:"inicio,omitempty" jsonschema:"Desplazamiento inicial para paginación (default 0, mínimo 0)."`
	Orden        string `json:"orden,omitempty" jsonschema:"Ordenamiento permitido: campos score, metadata_modified, metadata_created, name, title o views_recent con dirección asc o desc (ej. metadata_modified desc)."`
	Formato      string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (compacto, por defecto), json o markdown."`
}

// GetDatasetInput defines parameters for obtener_conjunto_datos.
type GetDatasetInput struct {
	ID          string `json:"id" jsonschema:"UUID o nombre corto (slug) del conjunto de datos."`
	Portal      string `json:"portal,omitempty" jsonschema:"Identificador opcional del portal de datos abiertos (obtenido con listar_portales). Si se omite, el servidor localiza automáticamente el conjunto en todos los portales activos."`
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

// Register adds all CKAN multi-portal tools, resources, and prompts to the provided MCP server.
func (p *DataMXProvider) Register(s *mcp.Server) error {
	listSchema, err := buildListPortalsSchema(p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build schema for listar_portales: %w", err)
	}
	const listTitle = "Listar portales de datos abiertos disponibles"
	if err := registerTool[ListPortalsInput, ListPortalsOutput](s, &mcp.Tool{
		Name:        "listar_portales",
		Title:       listTitle,
		Description: "Lista el catálogo de portales de datos abiertos de México (CKAN v3 y DKAN) habilitados en el servidor (id, nombre, plataforma, ámbito, entidad, URL y descripción). Úsala para conocer los identificadores válidos del parámetro opcional portal.",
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
		Description: "Busca conjuntos de datos abiertos en todos los portales de México habilitados (CKAN v3 y DKAN en paralelo, best-effort). Devuelve resultados intercalados junto con el conteo por portal y errores parciales si algún portal no responde. Pasa el parámetro opcional portal para enfocar y paginar un portal específico (consulta listar_portales para ver los IDs).",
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
		Description: "Obtiene los metadatos completos y la lista acotada de recursos descargables (CSV, JSON, GeoJSON, PDF, etc.) de un conjunto de datos usando su UUID o nombre corto (slug). Si se omite el parámetro opcional portal, localiza automáticamente el conjunto en paralelo en todos los portales activos (CKAN v3 y DKAN).",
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
		Description: "Muestra una vista previa acotada de filas y columnas de un recurso usando su recurso_id (DataStore CKAN/DKAN cuando está activo o lectura directa segura de los primeros 256 KiB para CSV, TSV, JSON y GeoJSON). Si se omite el parámetro opcional portal, localiza automáticamente el recurso en paralelo en todos los portales activos.",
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

type portalAPIError struct {
	portal  string
	message string
}

func (e *portalAPIError) Error() string {
	return e.message
}

func (p *DataMXProvider) searchCKANPortal(ctx context.Context, portal CKANPortal, query, org, tag string, limit, start int, sortExpr string) (int, []DatasetSummary, error) {
	endpoint := buildSearchURL(portal.BaseURL, query, org, tag, limit, start, sortExpr)

	var resp ckanResponse[ckanSearchResult]
	if _, err := p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success }); err != nil {
		return 0, nil, err
	}
	if !resp.Success {
		return 0, nil, &portalAPIError{portal: portal.ID, message: extractCKANError(resp.Error)}
	}
	summaries := make([]DatasetSummary, 0, len(resp.Result.Results))
	for _, pkg := range resp.Result.Results {
		summaries = append(summaries, p.summarizePackage(portal, pkg))
	}
	return resp.Result.Count, summaries, nil
}

func (p *DataMXProvider) searchPortal(ctx context.Context, portal CKANPortal, query, org, tag string, limit, start int, sortExpr string) (int, []DatasetSummary, error) {
	switch portal.platform() {
	case PlatformDKAN2:
		return p.searchDKAN2Portal(ctx, portal, query, org, tag, limit, start, sortExpr)
	case PlatformDKAN1:
		return p.searchDKAN1Portal(ctx, portal, query, org, tag, limit, start, sortExpr)
	default:
		return p.searchCKANPortal(ctx, portal, query, org, tag, limit, start, sortExpr)
	}
}

func (p *DataMXProvider) searchSinglePortal(ctx context.Context, portal CKANPortal, query, org, tag string, limit, start int, sortExpr string, outFmt format.Format) *mcp.CallToolResult {
	total, summaries, err := p.searchPortal(ctx, portal, query, org, tag, limit, start, sortExpr)
	if err != nil {
		var apiErr *portalAPIError
		if errors.As(err, &apiErr) {
			return toolError(fmt.Sprintf("la API de %s respondió con error: %s", portal.ID, apiErr.message))
		}
		telemetry.CaptureUpstreamError(ctx, portal.platform()+".search", err)
		p.logger.Error("portal search failed", "portal", portal.ID, "platform", portal.platform(), "error", err)
		return toolError(formatHTTPError("buscar conjuntos de datos en "+portal.ID, err))
	}

	shown := len(summaries)
	hasMore := start+shown < total
	var nextStart *int
	if hasMore {
		n := start + shown
		nextStart = &n
	}

	out := SearchDatasetsOutput{
		Portal:          portal.ID,
		Fuente:          portal.BaseURL,
		Consulta:        query,
		Total:           total,
		Inicio:          start,
		Limite:          limit,
		Mostrados:       shown,
		HayMas:          hasMore,
		SiguienteInicio: nextStart,
		Conjuntos:       summaries,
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

			total, summaries, err := p.searchPortal(fedCtx, pt, query, org, tag, limit, start, sortExpr)
			if err != nil {
				var apiErr *portalAPIError
				if errors.As(err, &apiErr) {
					outcomes[idx] = portalSearchOutcome{
						portal: pt,
						errMsg: fmt.Sprintf("error de la API en %s: %s", pt.ID, apiErr.message),
						rawErr: fmt.Errorf("%s: api error: %s", pt.ID, apiErr.message),
					}
					return
				}
				outcomes[idx] = portalSearchOutcome{
					portal: pt,
					errMsg: formatHTTPError("buscar en "+pt.ID, err),
					rawErr: fmt.Errorf("%s: %w", pt.ID, err),
				}
				return
			}
			outcomes[idx] = portalSearchOutcome{
				portal:    pt,
				count:     total,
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

func (p *DataMXProvider) fetchDatasetFromPortal(ctx context.Context, portal CKANPortal, id string) (ckanPackage, bool, error) {
	switch portal.platform() {
	case PlatformDKAN2:
		return p.fetchDKAN2Dataset(ctx, portal, id)
	case PlatformDKAN1:
		return p.fetchDKAN1Dataset(ctx, portal, id)
	}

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
		Descripcion:      truncateText(cleanWhitespace(sanitizeUntrustedText(stripHTMLTags(pkg.Notes), false)), maxSummaryRunes),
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
			Descripcion:   truncateText(cleanWhitespace(sanitizeUntrustedText(stripHTMLTags(r.Description), false)), maxResourceDescRunes),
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
		Descripcion:       truncateText(strings.TrimSpace(sanitizeUntrustedText(stripHTMLTags(pkg.Notes), true)), maxDetailDescRunes),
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
