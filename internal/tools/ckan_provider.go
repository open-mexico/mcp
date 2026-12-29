package tools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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

	defaultSearchLimit     = 5
	maxSearchLimit         = 50
	maxPaginationStart     = 10_000
	defaultFacetLimit      = 10
	defaultMaxResources    = 25
	maxResourcesLimit      = 200
	maxQueryRunes          = 500
	maxQueryWildcards      = 2
	maxFilterRunes         = 128
	maxDatasetIDRunes      = 200
	maxScopedDatasetRunes  = maxPortalIDRunes + 1 + maxDatasetIDRunes
	maxScopedResourceRunes = maxPortalIDRunes + 1 + maxFilterRunes
	maxCursorRunes         = 2048
	maxSortClauses         = 3
	maxSortRunes           = 200
	maxSummaryRunes        = 280
	maxDetailDescRunes     = 4000
	maxResourceDescRunes   = 300
	maxTitleRunes          = 300
	maxCKANErrorRunes      = 300
	maxMarkdownDesc        = 120
	defaultHealthHedgeWait = 1200 * time.Millisecond
)

var (
	// ECMA-262 & RE2 portable patterns allowing Spanish accented letters and spaces
	// while blocking quotes, backslashes, colons, wildcards, and leading operators.
	orgFilterRegex = regexp.MustCompile(`^[A-Za-z0-9À-ÖØ-öø-ÿ][A-Za-z0-9À-ÖØ-öø-ÿ._ -]{0,127}$`)
	tagFilterRegex = regexp.MustCompile(`^[A-Za-z0-9À-ÖØ-öø-ÿ][A-Za-z0-9À-ÖØ-öø-ÿ._ -]{0,127}$`)

	// Strict bare IDs must start with alphanumeric or '_' (never '.' / '..' path traversal).
	datasetIDRx  = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,199}$`)
	resourceIDRx = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)

	// Scoped schema patterns also allow optional "<portal>:" global identifiers.
	scopedDatasetSchemaPattern  = `^([a-z0-9_]{1,64}:)?[a-zA-Z0-9_][a-zA-Z0-9._-]{0,199}$`
	scopedResourceSchemaPattern = `^([a-z0-9_]{1,64}:)?[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`

	isoDateRx = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

	allowedSortFields = map[string]struct{}{
		"score":             {},
		"metadata_modified": {},
		"metadata_created":  {},
		"name":              {},
		"title":             {},
		"views_recent":      {},
	}

	validPortalScopes = []string{"nacional", "federal", "estatal", "municipal", "academico"}

	reservedSolrKeywords = map[string]struct{}{
		"AND": {},
		"OR":  {},
		"NOT": {},
	}
)

// CKANOptions configures multi-portal CKAN/DKAN provider behavior.
type CKANOptions struct {
	DefaultFormat          format.Format
	FederatedTimeout       time.Duration
	FederatedConcurrency   int
	PortalFailureThreshold int
	PortalCooldown         time.Duration
	Logger                 *slog.Logger
}

// DataMXProvider exposes federated open-data tools across verified Mexican CKAN v3 and DKAN portals.
type DataMXProvider struct {
	httpClient           *client.Client
	portals              []CKANPortal
	portalByID           map[string]CKANPortal
	healthPortal         CKANPortal
	defaultFormat        format.Format
	federatedTimeout     time.Duration
	federatedConcurrency int
	breaker              *portalCircuitBreaker
	logger               *slog.Logger

	ckan       *ckanAdapter
	dkan2      *dkan2Adapter
	dkan1      *dkan1Adapter
	geonode2   *geonode2Adapter
	geonode1   *geonode1Adapter
	arcgishub  *arcgisHubAdapter
	arcgisREST *arcgisRESTAdapter
	wfs        *wfsAdapter
	tesseract  *tesseractAdapter
	pueblaSEI  *pueblaSEIAdapter
	pueblaSPED *pueblaSPEDAdapter
}

// CKANProvider aliases DataMXProvider to reflect its federated multi-portal scope.
type CKANProvider = DataMXProvider

// NewCKANProvider constructs a federated CKAN v3 + DKAN provider across portals.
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

	prov := &DataMXProvider{
		httpClient:           httpClient,
		portals:              normalized,
		portalByID:           byID,
		healthPortal:         healthPortal,
		defaultFormat:        defaultFmt,
		federatedTimeout:     fedTimeout,
		federatedConcurrency: fedConcurrency,
		breaker:              newPortalCircuitBreaker(opts.PortalFailureThreshold, opts.PortalCooldown),
		logger:               logger,
	}
	prov.ckan = &ckanAdapter{p: prov}
	prov.dkan2 = &dkan2Adapter{p: prov}
	prov.dkan1 = newDKAN1Adapter(prov)
	prov.geonode2 = &geonode2Adapter{p: prov}
	prov.geonode1 = &geonode1Adapter{p: prov}
	prov.arcgishub = newArcGISHubAdapter(prov)
	prov.arcgisREST = newArcGISRESTAdapter(prov)
	prov.wfs = newWFSAdapter(prov)
	prov.tesseract = newTesseractAdapter(prov)
	prov.pueblaSEI = newPueblaSEIAdapter(prov)
	prov.pueblaSPED = newPueblaSPEDAdapter(prov)
	return prov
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

// CheckHealth verifies reachability of the primary portal without caching, using a hedged
// fallback to up to 2 secondary enabled portals in multi-portal deployments: when the primary
// portal is healthy and fast, zero extra upstream traffic is generated; if the primary fails
// immediately or stalls past the hedge delay, secondary portals are probed concurrently so a
// stalled primary never exhausts the readiness budget.
func (p *DataMXProvider) CheckHealth(ctx context.Context) error {
	if len(p.portals) <= 1 {
		err := p.httpClient.CheckEndpoint(ctx, p.healthPortal.BaseURL+p.healthPortal.healthEndpoint())
		if err == nil {
			p.breaker.RecordSuccess(p.healthPortal.ID)
		}
		return err
	}

	var fallbacks []CKANPortal
	for _, pt := range p.portals {
		if pt.ID == p.healthPortal.ID {
			continue
		}
		fallbacks = append(fallbacks, pt)
		if len(fallbacks) == 2 {
			break
		}
	}

	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	type res struct {
		id  string
		err error
	}
	ch := make(chan res, 1+len(fallbacks))

	go func(portal CKANPortal) {
		err := p.httpClient.CheckEndpoint(probeCtx, portal.BaseURL+portal.healthEndpoint())
		ch <- res{id: portal.ID, err: err}
	}(p.healthPortal)

	hedgeDelay := defaultHealthHedgeWait
	if dl, ok := ctx.Deadline(); ok {
		if rem := time.Until(dl); rem > 0 && rem/3 < hedgeDelay {
			hedgeDelay = max(rem/3, 10*time.Millisecond)
		}
	}
	hedgeTimer := time.NewTimer(hedgeDelay)
	defer hedgeTimer.Stop()

	fallbacksLaunched := false
	launchFallbacks := func() {
		if fallbacksLaunched {
			return
		}
		fallbacksLaunched = true
		for _, pt := range fallbacks {
			go func(portal CKANPortal) {
				err := p.httpClient.CheckEndpoint(probeCtx, portal.BaseURL+portal.healthEndpoint())
				ch <- res{id: portal.ID, err: err}
			}(pt)
		}
	}

	var primaryErr, firstErr error
	pending := 1
	for pending > 0 {
		select {
		case r := <-ch:
			pending--
			if r.err == nil {
				cancel()
				p.breaker.RecordSuccess(r.id)
				if r.id != p.healthPortal.ID {
					p.logger.Warn("primary health portal unreachable or slow; fallback portal healthy",
						"primary", p.healthPortal.ID,
						"fallback", r.id,
						"primary_error", primaryErr,
					)
				}
				return nil
			}
			if r.id == p.healthPortal.ID {
				primaryErr = r.err
				if !fallbacksLaunched && ctx.Err() == nil {
					launchFallbacks()
					pending += len(fallbacks)
				}
			}
			if firstErr == nil {
				firstErr = r.err
			}
		case <-hedgeTimer.C:
			if !fallbacksLaunched && ctx.Err() == nil {
				launchFallbacks()
				pending += len(fallbacks)
			}
		}
	}
	if primaryErr != nil {
		return primaryErr
	}
	return firstErr
}

// SearchDatasetsInput defines parameters for buscar_conjuntos_datos.
type SearchDatasetsInput struct {
	Consulta        string `json:"consulta,omitempty" jsonschema:"Texto libre de búsqueda (máx. 500 caracteres; ej. transporte, salud, calidad del aire)."`
	Portal          string `json:"portal,omitempty" jsonschema:"Identificador opcional del portal de datos abiertos (obtenido con listar_portales). Si se omite, busca en paralelo en los portales activos; pásalo para enfocar o paginar un portal específico."`
	Ambito          string `json:"ambito,omitempty" jsonschema:"Filtra los portales consultados por ámbito institucional: nacional, federal, estatal, municipal o academico."`
	Organizacion    string `json:"organizacion,omitempty" jsonschema:"Slug (organizacion_id, obtenido con listar_organizaciones o en resultados previos) o nombre de la institución publicadora."`
	Etiqueta        string `json:"etiqueta,omitempty" jsonschema:"Etiqueta temática para filtrar conjuntos de datos (permite acentos y espacios, ej. salud pública)."`
	FormatoRecurso  string `json:"formato_recurso,omitempty" jsonschema:"Filtra conjuntos que incluyan recursos en este formato (ej. CSV, JSON, GEOJSON, XLSX, PDF)."`
	ModificadoDesde string `json:"modificado_desde,omitempty" jsonschema:"Fecha mínima de actualización en formato ISO YYYY-MM-DD (ej. 2025-01-01)."`
	ModificadoHasta string `json:"modificado_hasta,omitempty" jsonschema:"Fecha máxima de actualización en formato ISO YYYY-MM-DD (ej. 2026-12-31)."`
	IncluirFacetas  bool   `json:"incluir_facetas,omitempty" jsonschema:"Si es true, devuelve conteos agregados (facetas) por organización, formato de recurso y etiqueta."`
	Limite          *int   `json:"limite,omitempty" jsonschema:"Número máximo de conjuntos a devolver por página (default 5, entre 1 y 50)."`
	Inicio          *int   `json:"inicio,omitempty" jsonschema:"Desplazamiento inicial para paginación por portal (default 0, entre 0 y 10000)."`
	Cursor          string `json:"cursor,omitempty" jsonschema:"Cursor opaco (siguiente_cursor) para avanzar de página exacta en búsquedas federadas multi-portal."`
	Orden           string `json:"orden,omitempty" jsonschema:"Ordenamiento permitido: score, metadata_modified, metadata_created, name, title o views_recent con dirección asc o desc (ej. metadata_modified desc)."`
	Formato         string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (compacto, por defecto), json o markdown."`
}

// GetDatasetInput defines parameters for obtener_conjunto_datos.
type GetDatasetInput struct {
	ID          string `json:"id" jsonschema:"UUID, nombre corto (slug) o identificador global 'portal:id' del conjunto de datos."`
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

// SearchDatasetsOutput is the normalized representation of a single-portal or federated search response.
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
	SiguienteCursor     string              `json:"siguiente_cursor,omitempty"`
	Conjuntos           []DatasetSummary    `json:"conjuntos"`
	Facetas             *SearchFacets       `json:"facetas,omitempty"`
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
	OrganizacionID   string   `json:"organizacion_id,omitempty"`
	Organizacion     string   `json:"organizacion"`
	Etiquetas        []string `json:"etiquetas"`
	NumRecursos      int      `json:"num_recursos"`
	FormatosRecursos []string `json:"formatos_recursos"`
	Actualizado      string   `json:"actualizado"`
	URL              string   `json:"url"`

	rawModified string
	rawCreated  string
}

// DatasetDetailOutput is the normalized representation of a dataset detail response.
type DatasetDetailOutput struct {
	Portal            string           `json:"portal"`
	Fuente            string           `json:"fuente"`
	ID                string           `json:"id"`
	Nombre            string           `json:"nombre"`
	Titulo            string           `json:"titulo"`
	Descripcion       string           `json:"descripcion"`
	OrganizacionID    string           `json:"organizacion_id,omitempty"`
	Organizacion      string           `json:"organizacion"`
	Licencia          string           `json:"licencia"`
	Creado            string           `json:"creado"`
	Actualizado       string           `json:"actualizado"`
	Etiquetas         []string         `json:"etiquetas"`
	URL               string           `json:"url"`
	Aviso             string           `json:"aviso,omitempty"`
	TotalRecursos     int              `json:"total_recursos"`
	RecursosMostrados int              `json:"recursos_mostrados"`
	RecursosTruncados bool             `json:"recursos_truncados"`
	Recursos          []ResourceDetail `json:"recursos"`
}

// ResourceDetail holds normalized metadata for a downloadable resource.
type ResourceDetail struct {
	ID              string `json:"id"`
	Nombre          string `json:"nombre"`
	Formato         string `json:"formato"`
	DatastoreActivo bool   `json:"datastore_activo,omitempty"`
	Descripcion     string `json:"descripcion"`
	URL             string `json:"url"`
	Tamano          string `json:"tamano"`
	TamanoLegible   string `json:"tamano_legible,omitempty"`
	Actualizado     string `json:"actualizado"`
}

// Register adds all multi-portal open-data tools, resources, and prompts to the provided MCP server.
func (p *DataMXProvider) Register(s *mcp.Server) error {
	listSchema, err := buildListPortalsSchema(p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build schema for listar_portales: %w", err)
	}
	const listTitle = "Listar portales de datos abiertos disponibles"
	if err := registerTool[ListPortalsInput, ListPortalsOutput](s, &mcp.Tool{
		Name:        "listar_portales",
		Title:       listTitle,
		Description: "Lista el catálogo activo de portales de datos abiertos de México (CKAN v3 y DKAN) habilitados en el servidor (id, nombre, plataforma, ámbito, entidad, URL y descripción). Úsala primero si deseas conocer los identificadores válidos del parámetro portal.",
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
		Description: "Busca conjuntos de datos abiertos en todos los portales de México habilitados (CKAN v3 y DKAN en paralelo, best-effort) o en un portal/ámbito específico. Soporta filtros por organizacion (usa organizacion_id), etiqueta, formato_recurso y fechas modificado_desde/modificado_hasta, conteos agregados opcionales (incluir_facetas) y paginación federada exacta mediante cursor (siguiente_cursor). Flujo recomendado: buscar_conjuntos_datos -> obtener_conjunto_datos (pasando portal e id) -> consultar_datos o resumir_recurso.",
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
		Description: "Obtiene los metadatos completos y la lista acotada de recursos descargables (CSV, JSON, GeoJSON, XLSX, ZIP, PDF, etc., indicando si tienen datastore_activo) de un conjunto de datos usando su UUID, slug o identificador global 'portal:id'. Pasa el portal devuelto por buscar_conjuntos_datos para evitar ambigüedad, o déjalo vacío para localizarlo en paralelo.",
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
		Description: "Muestra una vista previa rápida y acotada de filas y columnas de un recurso usando su recurso_id (o 'portal:recurso_id'), soportando DataStore CKAN/DKAN y lectura directa segura de CSV, TSV, JSON, GeoJSON, XLSX y ZIP. Para filtrar por columnas, proyectar campos u ordenar filas usa consultar_datos; para estadísticas usa resumir_recurso.",
		InputSchema: previewSchema,
		Annotations: readOnlyOpenWorldAnnotations(previewTitle),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args PreviewResourceInput) *mcp.CallToolResult {
		return p.handlePreviewResource(ctx, args)
	}); err != nil {
		return err
	}

	if err := p.registerAnalyticalAndDiscoveryTools(s); err != nil {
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
	setIntConstraints(schema, "inicio", floatPtr(0), floatPtr(maxPaginationStart), 0)
	if prop, ok := schema.Properties["ambito"]; ok {
		enumVals := make([]any, len(validPortalScopes))
		for i, sc := range validPortalScopes {
			enumVals[i] = sc
		}
		prop.Enum = enumVals
	}
	if prop, ok := schema.Properties["consulta"]; ok {
		prop.MaxLength = intPtr(maxQueryRunes)
	}
	if prop, ok := schema.Properties["organizacion"]; ok {
		prop.MaxLength = intPtr(maxFilterRunes)
		prop.Pattern = orgFilterRegex.String()
	}
	if prop, ok := schema.Properties["etiqueta"]; ok {
		prop.MaxLength = intPtr(maxFilterRunes)
		prop.Pattern = tagFilterRegex.String()
	}
	if prop, ok := schema.Properties["formato_recurso"]; ok {
		prop.MaxLength = intPtr(maxFormatRunes)
	}
	for _, dateField := range []string{"modificado_desde", "modificado_hasta"} {
		if prop, ok := schema.Properties[dateField]; ok {
			prop.MaxLength = intPtr(10)
			prop.Pattern = isoDateRx.String()
		}
	}
	if prop, ok := schema.Properties["cursor"]; ok {
		prop.MaxLength = intPtr(maxCursorRunes)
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
		prop.MaxLength = intPtr(maxScopedDatasetRunes)
		prop.Pattern = scopedDatasetSchemaPattern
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
	setIntConstraints(schema, "inicio", floatPtr(0), floatPtr(maxPaginationStart), 0)
	if prop, ok := schema.Properties["recurso_id"]; ok {
		prop.MaxLength = intPtr(maxScopedResourceRunes)
		prop.Pattern = scopedResourceSchemaPattern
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

// resolveScopedIdentifier validates either a bare ID + optional portal parameter, or a
// global "portal:id" identifier when portal is omitted (or matches the prefix).
func (p *DataMXProvider) resolveScopedIdentifier(rawID, rawPortal string, rx *regexp.Regexp, paramName string) (string, CKANPortal, bool, error) {
	targetPortal, hasPortal, err := p.resolveRequestedPortal(rawPortal)
	if err != nil {
		return "", CKANPortal{}, false, err
	}

	trimmed := strings.TrimSpace(rawID)
	if trimmed == "" {
		return "", CKANPortal{}, false, fmt.Errorf("el parámetro %s es obligatorio", paramName)
	}

	if idx := strings.IndexByte(trimmed, ':'); idx > 0 {
		prefix := strings.ToLower(strings.TrimSpace(trimmed[:idx]))
		rest := strings.TrimSpace(trimmed[idx+1:])
		scopedPortal, ok := p.portalByID[prefix]
		if !ok {
			return "", CKANPortal{}, false, fmt.Errorf("portal desconocido %q en el identificador %q; portales disponibles: %s", prefix, trimmed, strings.Join(ValidPortalIDs(p.portals), ", "))
		}
		if hasPortal && targetPortal.ID != scopedPortal.ID {
			return "", CKANPortal{}, false, fmt.Errorf("el prefijo de portal %q en %s no coincide con el parámetro portal %q", scopedPortal.ID, paramName, targetPortal.ID)
		}
		targetPortal = scopedPortal
		hasPortal = true
		trimmed = rest
	}

	if strings.Contains(trimmed, "..") || !rx.MatchString(trimmed) {
		if paramName == "id" {
			return "", CKANPortal{}, false, errors.New("el parámetro id no es válido; debe iniciar con letra, número o '_' y contener solo caracteres ASCII alfanuméricos, '.', '_' o '-'")
		}
		return "", CKANPortal{}, false, fmt.Errorf("el parámetro %s contiene caracteres no permitidos", paramName)
	}
	return trimmed, targetPortal, hasPortal, nil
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

	scope, err := validateScopeFilter(args.Ambito)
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
		if start < 0 || start > maxPaginationStart {
			return toolError(fmt.Sprintf("el parámetro inicio debe estar entre 0 y %d (recibido: %d)", maxPaginationStart, start))
		}
	}

	var cursor *federatedCursor
	if strings.TrimSpace(args.Cursor) != "" {
		if args.Inicio != nil && *args.Inicio != 0 {
			return toolError("no combines 'cursor' e 'inicio' distinto de 0 en la misma búsqueda; usa solo 'cursor' para continuar la paginación federada")
		}
		decoded, decErr := decodeFederatedCursor(args.Cursor, p.portalByID)
		if decErr != nil {
			return toolError(decErr.Error())
		}
		cursor = &decoded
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
	resFmt, err := validateResourceFormatFilter(args.FormatoRecurso)
	if err != nil {
		return toolError(err.Error())
	}
	modFrom, modTo, err := validateDateRange(args.ModificadoDesde, args.ModificadoHasta)
	if err != nil {
		return toolError(err.Error())
	}
	sortExpr, err := validateSort(args.Orden)
	if err != nil {
		return toolError(err.Error())
	}

	facetLimit := 0
	if args.IncluirFacetas {
		facetLimit = defaultFacetLimit
	}

	params := searchParams{
		Query:        query,
		Org:          org,
		Tag:          tag,
		Format:       resFmt,
		ModifiedFrom: modFrom,
		ModifiedTo:   modTo,
		Limit:        limit,
		Start:        start,
		SortExpr:     sortExpr,
		FacetLimit:   facetLimit,
	}

	targetPortals := p.portals
	if !hasPortal && scope != "" {
		filtered := make([]CKANPortal, 0, len(p.portals))
		for _, pt := range p.portals {
			if normalizeScope(pt.Ambito) == scope {
				filtered = append(filtered, pt)
			}
		}
		if len(filtered) == 0 {
			return toolError(fmt.Sprintf("no hay portales activos para el ámbito %q", scope))
		}
		targetPortals = filtered
	}

	if hasPortal || len(targetPortals) == 1 {
		if !hasPortal {
			targetPortal = targetPortals[0]
		} else if scope != "" && normalizeScope(targetPortal.Ambito) != scope {
			return toolError(fmt.Sprintf("el portal %q pertenece al ámbito %q, no a %q", targetPortal.ID, targetPortal.Ambito, scope))
		}
		if cursor != nil {
			params.Start = cursor.Offsets[targetPortal.ID]
		}
		return p.searchSinglePortal(ctx, targetPortal, params, outFmt)
	}

	return p.searchFederated(ctx, req, targetPortals, params, cursor, outFmt)
}

type portalAPIError struct {
	portal  string
	message string
}

func (e *portalAPIError) Error() string {
	return e.message
}

type federatedCursor struct {
	Offsets    map[string]int `json:"o,omitempty"`
	NextPortal int            `json:"n,omitempty"`
}

func encodeFederatedCursor(c federatedCursor) string {
	cleaned := federatedCursor{NextPortal: c.NextPortal}
	if len(c.Offsets) > 0 {
		cleaned.Offsets = make(map[string]int, len(c.Offsets))
		for k, v := range c.Offsets {
			if v > 0 {
				cleaned.Offsets[k] = v
			}
		}
	}
	raw, err := json.Marshal(cleaned)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeFederatedCursor(raw string, validPortals map[string]CKANPortal) (federatedCursor, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) > maxCursorRunes {
		return federatedCursor{}, errors.New("el parámetro cursor excede la longitud máxima permitida")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(trimmed)
	if err != nil {
		return federatedCursor{}, errors.New("el parámetro cursor no tiene un formato válido")
	}
	var c federatedCursor
	dec := json.NewDecoder(bytes.NewReader(decoded))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return federatedCursor{}, errors.New("el parámetro cursor no es válido")
	}
	if c.NextPortal < 0 {
		return federatedCursor{}, errors.New("el parámetro cursor contiene un índice inválido")
	}
	for k, v := range c.Offsets {
		if _, ok := validPortals[k]; !ok {
			return federatedCursor{}, fmt.Errorf("el cursor hace referencia a un portal no habilitado (%q)", sanitizeUntrustedText(k, false))
		}
		if v < 0 || v > maxPaginationStart {
			return federatedCursor{}, fmt.Errorf("el desplazamiento en el cursor supera el máximo permitido (%d)", maxPaginationStart)
		}
	}
	if c.Offsets == nil {
		c.Offsets = make(map[string]int)
	}
	return c, nil
}

func (p *DataMXProvider) searchPortal(ctx context.Context, portal CKANPortal, params searchParams) (int, []DatasetSummary, *SearchFacets, error) {
	return p.adapterFor(portal).Search(ctx, portal, params)
}

func (p *DataMXProvider) searchSinglePortal(ctx context.Context, portal CKANPortal, params searchParams, outFmt format.Format) *mcp.CallToolResult {
	total, summaries, facets, err := p.searchPortal(ctx, portal, params)
	if err != nil {
		p.breaker.RecordFailure(ctx, portal.ID, err)
		var apiErr *portalAPIError
		if errors.As(err, &apiErr) {
			return toolError(fmt.Sprintf("la API de %s respondió con error: %s", portal.ID, apiErr.message))
		}
		telemetry.CapturePortalUpstreamError(ctx, portal.platform()+".search", portal.ID, err)
		p.logger.Error("portal search failed", "portal", portal.ID, "platform", portal.platform(), "error", err)
		return toolError(formatHTTPError("buscar conjuntos de datos en "+portal.ID, err))
	}
	p.breaker.RecordSuccess(portal.ID)

	shown := len(summaries)
	hasMore := params.Start+shown < total
	var nextStart *int
	if hasMore && shown > 0 {
		n := params.Start + shown
		nextStart = &n
	}

	out := SearchDatasetsOutput{
		Portal:          portal.ID,
		Fuente:          portal.BaseURL,
		Consulta:        params.Query,
		Total:           total,
		Inicio:          params.Start,
		Limite:          params.Limit,
		Mostrados:       shown,
		HayMas:          hasMore,
		SiguienteInicio: nextStart,
		Conjuntos:       summaries,
		Facetas:         facets,
	}

	rendered, err := renderSearchOutput(out, outFmt)
	if err != nil {
		return toolError("error interno formateando la respuesta")
	}
	return structuredTextResult(rendered, out)
}

type portalSearchOutcome struct {
	portal      CKANPortal
	portalStart int
	count       int
	summaries   []DatasetSummary
	facets      *SearchFacets
	ok          bool
	isAPIErr    bool
	errMsg      string
	rawErr      error
}

func (p *DataMXProvider) searchFederated(
	ctx context.Context,
	req *mcp.CallToolRequest,
	portals []CKANPortal,
	params searchParams,
	cursor *federatedCursor,
	outFmt format.Format,
) *mcp.CallToolResult {
	fedCtx, cancel := context.WithTimeout(ctx, p.federatedTimeout)
	defer cancel()

	outcomes := make([]portalSearchOutcome, len(portals))
	sem := make(chan struct{}, p.federatedConcurrency)
	var (
		wg        sync.WaitGroup
		completed atomic.Int32
	)
	totalPortals := float64(len(portals))

	// When a caller specifies inicio > 0 without cursor, fetch enough rows from 0 per portal
	// (capped at maxSearchLimit) so we can skip the first `inicio` merged items accurately
	// without advancing every portal simultaneously by `inicio` (which previously skipped 17*inicio items).
	skipMerged := 0
	perPortalRows := params.Limit
	if cursor == nil && params.Start > 0 {
		skipMerged = params.Start
		perPortalRows = min(maxSearchLimit, params.Start+params.Limit)
	}

	for i, portal := range portals {
		portalOffset := 0
		if cursor != nil {
			portalOffset = cursor.Offsets[portal.ID]
		}
		wg.Add(1)
		go func(idx int, pt CKANPortal, ptStart int) {
			defer wg.Done()
			defer func() {
				done := completed.Add(1)
				notifyToolProgress(fedCtx, req, float64(done), totalPortals, fmt.Sprintf("Consultado portal %s (%d/%d)", pt.ID, done, len(portals)))
			}()
			allowed, isProbe := p.breaker.AllowFederated(pt.ID)
			if !allowed {
				outcomes[idx] = portalSearchOutcome{
					portal:      pt,
					portalStart: ptStart,
					errMsg:      formatHTTPError("buscar en "+pt.ID, errPortalCooldown),
					rawErr:      fmt.Errorf("%s: %w", pt.ID, errPortalCooldown),
				}
				return
			}
			probeSettled := false
			if isProbe {
				defer func() {
					if !probeSettled {
						p.breaker.ReleaseProbe(pt.ID)
					}
				}()
			}
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-fedCtx.Done():
				outcomes[idx] = portalSearchOutcome{
					portal:      pt,
					portalStart: ptStart,
					errMsg:      formatHTTPError("buscar en "+pt.ID, fedCtx.Err()),
					rawErr:      fedCtx.Err(),
				}
				return
			}

			ptParams := params
			ptParams.Start = ptStart
			ptParams.Limit = perPortalRows

			total, summaries, facets, err := p.searchPortal(fedCtx, pt, ptParams)
			probeSettled = true
			if err != nil {
				p.breaker.RecordFailure(ctx, pt.ID, err)
				var apiErr *portalAPIError
				if errors.As(err, &apiErr) {
					outcomes[idx] = portalSearchOutcome{
						portal:      pt,
						portalStart: ptStart,
						isAPIErr:    true,
						errMsg:      fmt.Sprintf("error de la API en %s: %s", pt.ID, apiErr.message),
						rawErr:      apiErr,
					}
					return
				}
				outcomes[idx] = portalSearchOutcome{
					portal:      pt,
					portalStart: ptStart,
					errMsg:      formatHTTPError("buscar en "+pt.ID, err),
					rawErr:      fmt.Errorf("%s: %w", pt.ID, err),
				}
				return
			}
			p.breaker.RecordSuccess(pt.ID)
			outcomes[idx] = portalSearchOutcome{
				portal:      pt,
				portalStart: ptStart,
				count:       total,
				summaries:   summaries,
				facets:      facets,
				ok:          true,
			}
		}(i, portal, portalOffset)
	}
	wg.Wait()

	var (
		totalCount   int
		successCount int
		apiErrCount  int
		firstAPIErr  string
		counts       []PortalSearchCount
		portalErrors []PortalSearchError
		rawErrs      []error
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
			continue
		}
		if o.isAPIErr {
			apiErrCount++
			if firstAPIErr == "" {
				firstAPIErr = o.errMsg
			}
		} else if o.rawErr != nil {
			rawErrs = append(rawErrs, o.rawErr)
		}
		portalErrors = append(portalErrors, PortalSearchError{
			Portal: o.portal.ID,
			Error:  o.errMsg,
		})
	}

	if successCount == 0 {
		if apiErrCount > 0 && len(rawErrs) == 0 {
			return toolError(fmt.Sprintf("los portales rechazaron la consulta o criterio de ordenamiento (%s)", firstAPIErr))
		}
		joined := errors.Join(rawErrs...)
		telemetry.CaptureUpstreamError(ctx, "ckan.federated_package_search", joined)
		p.logger.Error("federated package_search failed across all portals", "portals", len(portals), "error", joined)
		return toolError("no fue posible consultar ninguno de los portales de datos abiertos en este momento")
	}

	if len(portalErrors) > 0 {
		for _, pe := range portalErrors {
			p.logger.Warn("federated search partial failure", "portal", pe.Portal, "error", pe.Error)
		}
	}

	startPortalIdx := 0
	if cursor != nil && len(outcomes) > 0 {
		startPortalIdx = cursor.NextPortal % len(outcomes)
	}

	merged, consumed, nextPortalIdx := mergeFederatedOutcomes(outcomes, params.Limit+skipMerged, params.SortExpr, startPortalIdx)
	if skipMerged > 0 {
		if skipMerged >= len(merged) {
			merged = []DatasetSummary{}
		} else {
			merged = merged[skipMerged:]
		}
	}

	nextOffsets := make(map[string]int, len(outcomes))
	alreadyConsumedTotal := 0
	hasRemainingInAnyPortal := false
	for i, o := range outcomes {
		off := o.portalStart + consumed[i]
		if off > 0 {
			nextOffsets[o.portal.ID] = off
		}
		alreadyConsumedTotal += off
		if o.ok && (off < o.count || consumed[i] < len(o.summaries)) {
			hasRemainingInAnyPortal = true
		}
	}

	effectiveStart := params.Start
	if cursor != nil {
		effectiveStart = alreadyConsumedTotal - len(merged)
	}

	hasMore := len(merged) > 0 && hasRemainingInAnyPortal && alreadyConsumedTotal < totalCount
	var nextCursor string
	var aviso string
	if hasMore {
		nextCursor = encodeFederatedCursor(federatedCursor{
			Offsets:    nextOffsets,
			NextPortal: nextPortalIdx,
		})
		aviso = "Usa 'cursor' con el valor de 'siguiente_cursor' para avanzar a la siguiente página federada, o especifica 'portal' para paginar un solo portal."
	}

	var mergedFacets *SearchFacets
	if params.FacetLimit > 0 {
		mergedFacets = mergeSearchFacets(outcomes, params.FacetLimit)
	}

	out := SearchDatasetsOutput{
		Fuente:              fmt.Sprintf("federado (%d/%d portales)", successCount, len(portals)),
		PortalesConsultados: len(portals),
		PortalesExitosos:    successCount,
		Consulta:            params.Query,
		Total:               totalCount,
		Inicio:              effectiveStart,
		Limite:              params.Limit,
		Mostrados:           len(merged),
		HayMas:              hasMore,
		SiguienteCursor:     nextCursor,
		Conjuntos:           merged,
		Facetas:             mergedFacets,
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

type parsedSortClause struct {
	field string
	desc  bool
}

func parseSortClauses(sortExpr string) []parsedSortClause {
	trimmed := strings.TrimSpace(sortExpr)
	if trimmed == "" {
		return nil
	}
	var out []parsedSortClause
	for _, part := range strings.Split(trimmed, ",") {
		toks := strings.Fields(strings.TrimSpace(part))
		if len(toks) == 0 {
			continue
		}
		field := strings.ToLower(toks[0])
		if field == "score" || field == "views_recent" {
			continue
		}
		desc := true
		if len(toks) >= 2 && strings.EqualFold(toks[1], "asc") {
			desc = false
		}
		out = append(out, parsedSortClause{field: field, desc: desc})
	}
	return out
}

func compareDatasetSummaries(a, b DatasetSummary, clauses []parsedSortClause) int {
	for _, cl := range clauses {
		var c int
		switch cl.field {
		case "metadata_modified":
			c = cmp.Compare(firstNonEmpty(a.rawModified, a.Actualizado), firstNonEmpty(b.rawModified, b.Actualizado))
		case "metadata_created":
			c = cmp.Compare(a.rawCreated, b.rawCreated)
		case "name":
			c = cmp.Compare(foldSearchText(a.Nombre), foldSearchText(b.Nombre))
		case "title":
			c = cmp.Compare(foldSearchText(a.Titulo), foldSearchText(b.Titulo))
		}
		if c != 0 {
			if cl.desc {
				return -c
			}
			return c
		}
	}
	return 0
}

// mergeFederatedOutcomes performs a sort-aware k-way merge when an explicit field sort is set
// (e.g. metadata_modified desc), or fair cursor-aware round-robin interleaving otherwise.
func mergeFederatedOutcomes(outcomes []portalSearchOutcome, want int, sortExpr string, startPortalIdx int) ([]DatasetSummary, []int, int) {
	n := len(outcomes)
	consumed := make([]int, n)
	if n == 0 || want <= 0 {
		return []DatasetSummary{}, consumed, 0
	}

	clauses := parseSortClauses(sortExpr)
	merged := make([]DatasetSummary, 0, want)

	if len(clauses) > 0 {
		for len(merged) < want {
			bestIdx := -1
			for i, o := range outcomes {
				if !o.ok || consumed[i] >= len(o.summaries) {
					continue
				}
				if bestIdx == -1 {
					bestIdx = i
					continue
				}
				cand := o.summaries[consumed[i]]
				best := outcomes[bestIdx].summaries[consumed[bestIdx]]
				if compareDatasetSummaries(cand, best, clauses) < 0 {
					bestIdx = i
				}
			}
			if bestIdx == -1 {
				break
			}
			merged = append(merged, outcomes[bestIdx].summaries[consumed[bestIdx]])
			consumed[bestIdx]++
		}
		return merged, consumed, 0
	}

	nextPortal := startPortalIdx % n
	for len(merged) < want {
		addedInPass := false
		for step := range n {
			idx := (nextPortal + step) % n
			o := outcomes[idx]
			if !o.ok || consumed[idx] >= len(o.summaries) {
				continue
			}
			merged = append(merged, o.summaries[consumed[idx]])
			consumed[idx]++
			addedInPass = true
			if len(merged) >= want {
				nextPortal = (idx + 1) % n
				return merged, consumed, nextPortal
			}
		}
		if !addedInPass {
			break
		}
	}
	return merged, consumed, nextPortal
}

func mergeSearchFacets(outcomes []portalSearchOutcome, limit int) *SearchFacets {
	type bucket struct {
		id    string
		label string
		total int
	}
	mergeGroup := func(extract func(*SearchFacets) []FacetCount) []FacetCount {
		m := make(map[string]*bucket)
		for _, o := range outcomes {
			if !o.ok || o.facets == nil {
				continue
			}
			for _, it := range extract(o.facets) {
				k := strings.ToLower(it.ID)
				if b, ok := m[k]; ok {
					b.total += it.Total
				} else {
					m[k] = &bucket{id: it.ID, label: firstNonEmpty(it.Nombre, it.ID), total: it.Total}
				}
			}
		}
		if len(m) == 0 {
			return nil
		}
		out := make([]FacetCount, 0, len(m))
		for _, b := range m {
			out = append(out, FacetCount{ID: b.id, Nombre: b.label, Total: b.total})
		}
		sortFacetCounts(out)
		if len(out) > limit {
			out = out[:limit]
		}
		return out
	}

	sf := &SearchFacets{
		Organizaciones: mergeGroup(func(f *SearchFacets) []FacetCount { return f.Organizaciones }),
		Formatos:       mergeGroup(func(f *SearchFacets) []FacetCount { return f.Formatos }),
		Etiquetas:      mergeGroup(func(f *SearchFacets) []FacetCount { return f.Etiquetas }),
	}
	if len(sf.Organizaciones) == 0 && len(sf.Formatos) == 0 && len(sf.Etiquetas) == 0 {
		return nil
	}
	return sf
}

func sortFacetCounts(items []FacetCount) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0; j-- {
			a, b := items[j-1], items[j]
			if a.Total > b.Total || (a.Total == b.Total && a.ID <= b.ID) {
				break
			}
			items[j-1], items[j] = items[j], items[j-1]
		}
	}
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
	breaker *portalCircuitBreaker,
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
			allowed, isProbe := breaker.AllowFederated(pt.ID)
			if !allowed {
				outcomes[idx] = portalResolveOutcome{err: errPortalCooldown}
				return
			}
			probeSettled := false
			if isProbe {
				defer func() {
					if !probeSettled {
						breaker.ReleaseProbe(pt.ID)
					}
				}()
			}
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-resolveCtx.Done():
				outcomes[idx] = portalResolveOutcome{err: resolveCtx.Err()}
				return
			}

			val, notFound, err := fetch(resolveCtx, pt)
			probeSettled = true
			if err == nil {
				breaker.RecordSuccess(pt.ID)
				if !notFound {
					winOnce.Do(func() {
						found = true
						winnerPortal = pt
						winnerVal = val
						cancelFound()
					})
					return
				}
			} else {
				breaker.RecordFailure(ctx, pt.ID, err)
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
	return p.adapterFor(portal).GetDataset(ctx, portal, id)
}

func (p *DataMXProvider) handleGetDataset(ctx context.Context, args GetDatasetInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(args.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}

	id, targetPortal, hasPortal, err := p.resolveScopedIdentifier(args.ID, args.Portal, datasetIDRx, "id")
	if err != nil {
		return toolError(err.Error())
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
			p.breaker.RecordFailure(ctx, targetPortal.ID, fetchErr)
			var apiErr *portalAPIError
			if errors.As(fetchErr, &apiErr) {
				return toolError(fmt.Sprintf("la API de %s respondió con error: %s", targetPortal.ID, apiErr.message))
			}
			telemetry.CapturePortalUpstreamError(ctx, targetPortal.platform()+".package_show", targetPortal.ID, fetchErr)
			p.logger.Error("package_show failed", "portal", targetPortal.ID, "platform", targetPortal.platform(), "url", client.RedactURL(datasetErrorEndpoint(targetPortal)), "error", fetchErr)
			return toolError(formatHTTPError("obtener conjunto de datos en "+targetPortal.ID, fetchErr))
		}
		p.breaker.RecordSuccess(targetPortal.ID)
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

	resolved := resolveAcrossPortals(ctx, p.portals, p.federatedTimeout, p.federatedConcurrency, p.breaker, func(rCtx context.Context, pt CKANPortal) (ckanPackage, bool, error) {
		return p.fetchDatasetFromPortal(rCtx, pt, id)
	})
	if !resolved.found {
		if resolved.notFoundCount == 0 && len(resolved.upstreamErrs) > 0 {
			joined := errors.Join(resolved.upstreamErrs...)
			telemetry.CaptureUpstreamError(ctx, "ckan.federated_package_show", joined)
			p.logger.Error("federated package_show failed across all portals", "dataset_id", id, "error", joined)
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

func formatSolrFilterValue(v string) string {
	if strings.ContainsRune(v, ' ') {
		return `"` + v + `"`
	}
	return v
}

func buildCKANSearchURL(baseURL string, p searchParams) string {
	params := url.Values{}
	if p.Query != "" {
		params.Set("q", p.Query)
	}

	var filters []string
	if p.Org != "" {
		filters = append(filters, "organization:"+formatSolrFilterValue(p.Org))
	}
	if p.Tag != "" {
		filters = append(filters, "tags:"+formatSolrFilterValue(p.Tag))
	}
	if p.Format != "" {
		lowerFmt := strings.ToLower(p.Format)
		if lowerFmt != p.Format {
			filters = append(filters, fmt.Sprintf("res_format:(%s OR %s)", formatSolrFilterValue(p.Format), formatSolrFilterValue(lowerFmt)))
		} else {
			filters = append(filters, "res_format:"+formatSolrFilterValue(p.Format))
		}
	}
	if p.ModifiedFrom != "" || p.ModifiedTo != "" {
		fromBound := "*"
		if p.ModifiedFrom != "" {
			fromBound = p.ModifiedFrom + "T00:00:00Z"
		}
		toBound := "*"
		if p.ModifiedTo != "" {
			toBound = p.ModifiedTo + "T23:59:59Z"
		}
		filters = append(filters, fmt.Sprintf("metadata_modified:[%s TO %s]", fromBound, toBound))
	}
	if len(filters) > 0 {
		params.Set("fq", strings.Join(filters, " "))
	}

	params.Set("rows", strconv.Itoa(p.Limit))
	params.Set("start", strconv.Itoa(p.Start))

	if p.SortExpr != "" {
		params.Set("sort", p.SortExpr)
	}
	if p.FacetLimit > 0 {
		params.Set("facet.field", `["organization","res_format","tags"]`)
		params.Set("facet.limit", strconv.Itoa(p.FacetLimit))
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

func containsReservedBooleanToken(v string) bool {
	for _, tok := range strings.Fields(v) {
		if _, reserved := reservedSolrKeywords[strings.ToUpper(tok)]; reserved {
			return true
		}
	}
	return false
}

func validateOrgFilter(raw string) (string, error) {
	v := cleanWhitespace(raw)
	if v == "" {
		return "", nil
	}
	if !orgFilterRegex.MatchString(v) {
		return "", fmt.Errorf("el parámetro organizacion %q no es válido; usa letras, números, espacios, '.', '_' o '-' sin comillas ni operadores (máx. 128)", v)
	}
	if containsReservedBooleanToken(v) {
		return "", fmt.Errorf("el parámetro organizacion %q no puede contener operadores booleanos reservados (AND, OR, NOT)", v)
	}
	return v, nil
}

func validateTagFilter(raw string) (string, error) {
	v := cleanWhitespace(raw)
	if v == "" {
		return "", nil
	}
	if !tagFilterRegex.MatchString(v) {
		return "", fmt.Errorf("el parámetro etiqueta %q no es válido; usa letras, números, espacios, '.', '_' o '-' sin comillas ni operadores como '*' o ':' (máx. 128)", v)
	}
	if containsReservedBooleanToken(v) {
		return "", fmt.Errorf("el parámetro etiqueta %q no puede contener operadores booleanos reservados (AND, OR, NOT)", v)
	}
	return v, nil
}

func validateResourceFormatFilter(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	norm := normalizeResourceFormat(trimmed)
	if norm == "" || !orgFilterRegex.MatchString(norm) || containsReservedBooleanToken(norm) {
		return "", fmt.Errorf("el parámetro formato_recurso %q no es válido (ej. CSV, JSON, GEOJSON, XLSX, PDF)", raw)
	}
	return norm, nil
}

func validateScopeFilter(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	norm := normalizeScope(trimmed)
	for _, allowed := range validPortalScopes {
		if norm == allowed {
			return norm, nil
		}
	}
	return "", fmt.Errorf("el parámetro ambito %q no es válido; valores permitidos: %s", raw, strings.Join(validPortalScopes, ", "))
}

func normalizeScope(s string) string {
	folded := foldSearchText(s)
	return folded
}

func validateDateRange(rawFrom, rawTo string) (string, string, error) {
	from := strings.TrimSpace(rawFrom)
	to := strings.TrimSpace(rawTo)
	if from != "" {
		if !isoDateRx.MatchString(from) {
			return "", "", fmt.Errorf("el parámetro modificado_desde %q debe tener formato ISO YYYY-MM-DD", rawFrom)
		}
		if _, err := time.Parse("2006-01-02", from); err != nil {
			return "", "", fmt.Errorf("el parámetro modificado_desde %q no es una fecha válida", rawFrom)
		}
	}
	if to != "" {
		if !isoDateRx.MatchString(to) {
			return "", "", fmt.Errorf("el parámetro modificado_hasta %q debe tener formato ISO YYYY-MM-DD", rawTo)
		}
		if _, err := time.Parse("2006-01-02", to); err != nil {
			return "", "", fmt.Errorf("el parámetro modificado_hasta %q no es una fecha válida", rawTo)
		}
	}
	if from != "" && to != "" && from > to {
		return "", "", fmt.Errorf("modificado_desde (%s) no puede ser posterior a modificado_hasta (%s)", from, to)
	}
	return from, to, nil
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
	orgID, orgTitle := extractPackagePublisher(pkg)

	return DatasetSummary{
		Portal:           portal.ID,
		ID:               sanitizeUntrustedText(pkg.ID, false),
		Nombre:           truncateText(sanitizeUntrustedText(pkg.Name, false), maxTitleRunes),
		Titulo:           truncateText(sanitizeUntrustedText(firstNonEmpty(pkg.Title, pkg.Name), false), maxTitleRunes),
		Descripcion:      truncateText(cleanWhitespace(sanitizeUntrustedText(stripHTMLTags(pkg.Notes), false)), maxSummaryRunes),
		OrganizacionID:   orgID,
		Organizacion:     orgTitle,
		Etiquetas:        extractTagNamesLimited(pkg.Tags, maxSummaryTags),
		NumRecursos:      len(pkg.Resources),
		FormatosRecursos: extractUniqueFormats(pkg.Resources),
		Actualizado:      shortDate(pkg.MetadataModified),
		URL:              datasetURL(portal.BaseURL, pkg.Name, pkg.ID),
		rawModified:      strings.TrimSpace(pkg.MetadataModified),
		rawCreated:       strings.TrimSpace(pkg.MetadataCreated),
	}
}

func (p *DataMXProvider) detailPackage(portal CKANPortal, pkg ckanPackage, maxRes int) DatasetDetailOutput {
	orgID, orgTitle := extractPackagePublisher(pkg)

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
			ID:              sanitizeUntrustedText(r.ID, false),
			Nombre:          truncateText(sanitizeUntrustedText(firstNonEmpty(r.Name, normFmt, r.ID), false), maxTitleRunes),
			Formato:         normFmt,
			DatastoreActivo: r.DatastoreActive,
			Descripcion:     truncateText(cleanWhitespace(sanitizeUntrustedText(stripHTMLTags(r.Description), false)), maxResourceDescRunes),
			URL:             normalizeResourceURL(r.URL),
			Tamano:          sanitizeUntrustedText(rawSize, false),
			TamanoLegible:   formatHumanSize(rawSize),
			Actualizado:     shortDate(firstNonEmpty(r.LastModified, r.MetadataModified)),
		})
	}

	var aviso string
	if strings.HasPrefix(strings.ToLower(portal.BaseURL), "http://") && !isLocalMockURL(portal.BaseURL) {
		aviso = "El portal de origen publica únicamente sobre HTTP sin cifrado TLS; verifica la integridad de los archivos descargados."
	}

	return DatasetDetailOutput{
		Portal:            portal.ID,
		Fuente:            portal.BaseURL,
		ID:                sanitizeUntrustedText(pkg.ID, false),
		Nombre:            truncateText(sanitizeUntrustedText(pkg.Name, false), maxTitleRunes),
		Titulo:            truncateText(sanitizeUntrustedText(firstNonEmpty(pkg.Title, pkg.Name), false), maxTitleRunes),
		Descripcion:       truncateText(strings.TrimSpace(sanitizeUntrustedText(stripHTMLTags(pkg.Notes), true)), maxDetailDescRunes),
		OrganizacionID:    orgID,
		Organizacion:      orgTitle,
		Licencia:          truncateText(sanitizeUntrustedText(firstNonEmpty(pkg.LicenseTitle, pkg.LicenseID), false), maxTitleRunes),
		Creado:            shortDate(pkg.MetadataCreated),
		Actualizado:       shortDate(pkg.MetadataModified),
		Etiquetas:         extractTagNamesLimited(pkg.Tags, maxDetailTags),
		URL:               datasetURL(portal.BaseURL, pkg.Name, pkg.ID),
		Aviso:             aviso,
		TotalRecursos:     totalRes,
		RecursosMostrados: len(resources),
		RecursosTruncados: truncated,
		Recursos:          resources,
	}
}

func isLocalMockURL(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func datasetURL(baseURL, name, id string) string {
	slug := firstNonEmpty(name, id)
	if slug == "" {
		return baseURL
	}
	return baseURL + "/dataset/" + url.PathEscape(slug)
}
