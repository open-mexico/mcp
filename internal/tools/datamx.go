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

// DataMXProvider exposes CKAN API v3 tools for datamx.io (or compatible CKAN instances).
type DataMXProvider struct {
	httpClient    *client.Client
	baseURL       string
	defaultFormat format.Format
	logger        *slog.Logger
}

// NewDataMXProvider constructs a provider targeting baseURL.
// When baseURL is empty, DefaultDataMXBaseURL is used.
func NewDataMXProvider(httpClient *client.Client, baseURL string, defaultFormat format.Format, logger *slog.Logger) *DataMXProvider {
	cleaned := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if cleaned == "" {
		cleaned = DefaultDataMXBaseURL
	}
	if parsed, err := format.Parse(string(defaultFormat), format.FormatTOON); err == nil {
		defaultFormat = parsed
	} else {
		defaultFormat = format.FormatTOON
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &DataMXProvider{
		httpClient:    httpClient,
		baseURL:       cleaned,
		defaultFormat: defaultFormat,
		logger:        logger,
	}
}

// CheckHealth verifies reachability of the upstream CKAN status endpoint without caching.
func (p *DataMXProvider) CheckHealth(ctx context.Context) error {
	return p.httpClient.CheckEndpoint(ctx, p.baseURL+"/api/3/action/status_show")
}

// SearchDatasetsInput defines parameters for buscar_conjuntos_datos.
type SearchDatasetsInput struct {
	Consulta     string `json:"consulta,omitempty" jsonschema:"Texto libre de búsqueda (máx. 500 caracteres; ej. transporte, salud, calidad del aire)."`
	Organizacion string `json:"organizacion,omitempty" jsonschema:"Slug exacto de la organización en datamx.io (solo letras ASCII, números, '.', '_' o '-')."`
	Etiqueta     string `json:"etiqueta,omitempty" jsonschema:"Etiqueta exacta para filtrar conjuntos de datos (sin espacios ni operadores Solr)."`
	Limite       *int   `json:"limite,omitempty" jsonschema:"Número máximo de conjuntos a devolver por página (default 5, entre 1 y 50)."`
	Inicio       *int   `json:"inicio,omitempty" jsonschema:"Desplazamiento inicial para paginación (default 0, mínimo 0)."`
	Orden        string `json:"orden,omitempty" jsonschema:"Ordenamiento CKAN permitido: campos score, metadata_modified, metadata_created, name, title o views_recent con dirección asc o desc (ej. metadata_modified desc)."`
	Formato      string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (compacto, por defecto), json o markdown."`
}

// GetDatasetInput defines parameters for obtener_conjunto_datos.
type GetDatasetInput struct {
	ID          string `json:"id" jsonschema:"UUID o nombre corto (slug) del conjunto de datos en datamx.io."`
	MaxRecursos *int   `json:"max_recursos,omitempty" jsonschema:"Número máximo de recursos a listar (default 25, entre 1 y 200)."`
	Formato     string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (compacto, por defecto), json o markdown."`
}

// SearchDatasetsOutput is the normalized representation of a CKAN package_search response.
type SearchDatasetsOutput struct {
	Fuente          string           `json:"fuente"`
	Consulta        string           `json:"consulta"`
	Total           int              `json:"total"`
	Inicio          int              `json:"inicio"`
	Limite          int              `json:"limite"`
	Mostrados       int              `json:"mostrados"`
	HayMas          bool             `json:"hay_mas"`
	SiguienteInicio *int             `json:"siguiente_inicio,omitempty"`
	Conjuntos       []DatasetSummary `json:"conjuntos"`
}

// DatasetSummary holds concise metadata for one dataset in search results.
type DatasetSummary struct {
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

// Register adds all datamx.io CKAN tools to the provided MCP server.
func (p *DataMXProvider) Register(s *mcp.Server) error {
	searchSchema, err := buildSearchSchema(p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build schema for buscar_conjuntos_datos: %w", err)
	}
	const searchTitle = "Buscar conjuntos de datos en datamx.io"
	registerTool(s, &mcp.Tool{
		Name:        "buscar_conjuntos_datos",
		Title:       searchTitle,
		Description: "Busca conjuntos de datos abiertos en datamx.io (API CKAN v3 package_search). Úsala para descubrir datasets públicos de México por palabra clave, organización o etiqueta antes de consultar el detalle con obtener_conjunto_datos.",
		InputSchema: searchSchema,
		Annotations: readOnlyOpenWorldAnnotations(searchTitle),
	}, p.handleSearchDatasets)

	getSchema, err := buildGetSchema(p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build schema for obtener_conjunto_datos: %w", err)
	}
	const getTitle = "Obtener detalle de conjunto de datos"
	registerTool(s, &mcp.Tool{
		Name:        "obtener_conjunto_datos",
		Title:       getTitle,
		Description: "Obtiene los metadatos completos y la lista acotada de recursos descargables (CSV, JSON, GeoJSON, PDF, etc.) de un conjunto de datos específico de datamx.io usando su UUID o nombre corto (slug).",
		InputSchema: getSchema,
		Annotations: readOnlyOpenWorldAnnotations(getTitle),
	}, p.handleGetDataset)

	previewSchema, err := buildPreviewSchema(p.defaultFormat)
	if err != nil {
		return fmt.Errorf("build schema for previsualizar_recurso: %w", err)
	}
	const previewTitle = "Previsualizar datos de un recurso"
	registerTool(s, &mcp.Tool{
		Name:        "previsualizar_recurso",
		Title:       previewTitle,
		Description: "Muestra una vista previa acotada de filas y columnas de un recurso de datamx.io usando su recurso_id (CKAN DataStore cuando está activo o lectura directa segura de los primeros 256 KiB para CSV, TSV, JSON y GeoJSON).",
		InputSchema: previewSchema,
		Annotations: readOnlyOpenWorldAnnotations(previewTitle),
	}, p.handlePreviewResource)

	return nil
}

// registerTool uses the low-level Server.AddTool API so the full JSON Schema is
// advertised in tools/list while all argument validation errors are returned
// in Spanish as CallToolResult{IsError: true} instead of English protocol errors.
func registerTool[In any](s *mcp.Server, tool *mcp.Tool, fn func(context.Context, In) *mcp.CallToolResult) {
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
		return fn(ctx, args), nil
	})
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

func buildSearchSchema(defaultFmt format.Format) (*jsonschema.Schema, error) {
	schema, err := buildSchemaWithFormatEnum[SearchDatasetsInput](defaultFmt)
	if err != nil {
		return nil, err
	}
	setIntConstraints(schema, "limite", floatPtr(1), floatPtr(maxSearchLimit), defaultSearchLimit)
	setIntConstraints(schema, "inicio", floatPtr(0), nil, 0)
	if prop, ok := schema.Properties["consulta"]; ok {
		prop.MaxLength = intPtr(maxQueryRunes)
	}
	if prop, ok := schema.Properties["organizacion"]; ok {
		prop.MaxLength = intPtr(maxFilterRunes)
	}
	if prop, ok := schema.Properties["etiqueta"]; ok {
		prop.MaxLength = intPtr(maxFilterRunes)
	}
	if prop, ok := schema.Properties["orden"]; ok {
		prop.MaxLength = intPtr(maxSortRunes)
	}
	return schema, nil
}

func buildGetSchema(defaultFmt format.Format) (*jsonschema.Schema, error) {
	schema, err := buildSchemaWithFormatEnum[GetDatasetInput](defaultFmt)
	if err != nil {
		return nil, err
	}
	setIntConstraints(schema, "max_recursos", floatPtr(1), floatPtr(maxResourcesLimit), defaultMaxResources)
	if prop, ok := schema.Properties["id"]; ok {
		prop.MaxLength = intPtr(maxDatasetIDRunes)
	}
	return schema, nil
}

func buildPreviewSchema(defaultFmt format.Format) (*jsonschema.Schema, error) {
	schema, err := buildSchemaWithFormatEnum[PreviewResourceInput](defaultFmt)
	if err != nil {
		return nil, err
	}
	setIntConstraints(schema, "limite", floatPtr(1), floatPtr(maxPreviewLimit), defaultPreviewLimit)
	setIntConstraints(schema, "inicio", floatPtr(0), nil, 0)
	if prop, ok := schema.Properties["recurso_id"]; ok {
		prop.MaxLength = intPtr(maxFilterRunes)
	}
	if prop, ok := schema.Properties["consulta"]; ok {
		prop.MaxLength = intPtr(maxPreviewQueryRunes)
	}
	return schema, nil
}

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }

func (p *DataMXProvider) handleSearchDatasets(ctx context.Context, args SearchDatasetsInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(args.Formato, p.defaultFormat)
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

	endpoint := p.buildSearchURL(query, org, tag, limit, start, sortExpr)

	var resp ckanResponse[ckanSearchResult]
	if _, err := p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success }); err != nil {
		telemetry.CaptureUpstreamError(ctx, "ckan.package_search", err)
		p.logger.Error("ckan package_search failed", "url", client.RedactURL(endpoint), "error", err)
		return toolError(formatHTTPError("buscar conjuntos de datos en datamx.io", err))
	}
	if !resp.Success {
		msg := extractCKANError(resp.Error)
		return toolError(fmt.Sprintf("la API de datamx.io respondió con error: %s", msg))
	}

	shown := len(resp.Result.Results)
	hasMore := start+shown < resp.Result.Count
	var nextStart *int
	if hasMore {
		n := start + shown
		nextStart = &n
	}

	out := SearchDatasetsOutput{
		Fuente:          p.baseURL,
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
		out.Conjuntos = append(out.Conjuntos, p.summarizePackage(pkg))
	}

	rendered, err := renderSearchOutput(out, outFmt)
	if err != nil {
		return toolError("error interno formateando la respuesta")
	}
	return textResult(rendered)
}

func (p *DataMXProvider) handleGetDataset(ctx context.Context, args GetDatasetInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(args.Formato, p.defaultFormat)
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

	params := url.Values{}
	params.Set("id", id)
	endpoint := p.baseURL + "/api/3/action/package_show?" + params.Encode()

	var resp ckanResponse[ckanPackage]
	if _, err := p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success }); err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return toolError(fmt.Sprintf("no se encontró el conjunto de datos %q en datamx.io", id))
		}
		telemetry.CaptureUpstreamError(ctx, "ckan.package_show", err)
		p.logger.Error("ckan package_show failed", "url", client.RedactURL(endpoint), "error", err)
		return toolError(formatHTTPError("obtener conjunto de datos en datamx.io", err))
	}
	if !resp.Success {
		msg := extractCKANError(resp.Error)
		return toolError(fmt.Sprintf("la API de datamx.io respondió con error: %s", msg))
	}

	out := p.detailPackage(resp.Result, maxRes)
	rendered, err := renderDetailOutput(out, outFmt)
	if err != nil {
		return toolError("error interno formateando la respuesta")
	}
	return textResult(rendered)
}

func (p *DataMXProvider) buildSearchURL(query, org, tag string, limit, start int, sortExpr string) string {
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

	return p.baseURL + "/api/3/action/package_search?" + params.Encode()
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

func (p *DataMXProvider) summarizePackage(pkg ckanPackage) DatasetSummary {
	org := ""
	if pkg.Organization != nil {
		org = truncateText(sanitizeUntrustedText(firstNonEmpty(pkg.Organization.Title, pkg.Organization.Name), false), maxTitleRunes)
	}

	return DatasetSummary{
		ID:               sanitizeUntrustedText(pkg.ID, false),
		Nombre:           truncateText(sanitizeUntrustedText(pkg.Name, false), maxTitleRunes),
		Titulo:           truncateText(sanitizeUntrustedText(firstNonEmpty(pkg.Title, pkg.Name), false), maxTitleRunes),
		Descripcion:      truncateText(cleanWhitespace(sanitizeUntrustedText(pkg.Notes, false)), maxSummaryRunes),
		Organizacion:     org,
		Etiquetas:        extractTagNames(pkg.Tags),
		NumRecursos:      len(pkg.Resources),
		FormatosRecursos: extractUniqueFormats(pkg.Resources),
		Actualizado:      shortDate(pkg.MetadataModified),
		URL:              p.datasetURL(pkg.Name, pkg.ID),
	}
}

func (p *DataMXProvider) detailPackage(pkg ckanPackage, maxRes int) DatasetDetailOutput {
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
		Fuente:            p.baseURL,
		ID:                sanitizeUntrustedText(pkg.ID, false),
		Nombre:            truncateText(sanitizeUntrustedText(pkg.Name, false), maxTitleRunes),
		Titulo:            truncateText(sanitizeUntrustedText(firstNonEmpty(pkg.Title, pkg.Name), false), maxTitleRunes),
		Descripcion:       truncateText(strings.TrimSpace(sanitizeUntrustedText(pkg.Notes, true)), maxDetailDescRunes),
		Organizacion:      org,
		Licencia:          truncateText(sanitizeUntrustedText(firstNonEmpty(pkg.LicenseTitle, pkg.LicenseID), false), maxTitleRunes),
		Creado:            shortDate(pkg.MetadataCreated),
		Actualizado:       shortDate(pkg.MetadataModified),
		Etiquetas:         extractTagNames(pkg.Tags),
		URL:               p.datasetURL(pkg.Name, pkg.ID),
		TotalRecursos:     totalRes,
		RecursosMostrados: len(resources),
		RecursosTruncados: truncated,
		Recursos:          resources,
	}
}

func (p *DataMXProvider) datasetURL(name, id string) string {
	slug := firstNonEmpty(name, id)
	if slug == "" {
		return p.baseURL
	}
	return p.baseURL + "/dataset/" + url.PathEscape(slug)
}

func renderSearchOutput(out SearchDatasetsOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Resultados en %s\n\n", out.Fuente)
		if out.Consulta != "" {
			fmt.Fprintf(&b, "- **Consulta:** %s\n", out.Consulta)
		}
		fmt.Fprintf(&b, "- **Total encontrados:** %d\n", out.Total)
		fmt.Fprintf(&b, "- **Mostrados:** %d (inicio: %d, límite: %d)\n", out.Mostrados, out.Inicio, out.Limite)
		if out.HayMas && out.SiguienteInicio != nil {
			fmt.Fprintf(&b, "- **Siguiente página:** `inicio=%d`\n\n", *out.SiguienteInicio)
		} else {
			b.WriteByte('\n')
		}

		if len(out.Conjuntos) == 0 {
			if out.Total > 0 && out.Inicio >= out.Total {
				fmt.Fprintf(&b, "No hay resultados en `inicio=%d`; el total disponible es %d. Usa un valor menor que %d.\n", out.Inicio, out.Total, out.Total)
			} else {
				b.WriteString("No se encontraron conjuntos de datos con los criterios indicados.\n")
			}
			return strings.TrimSpace(b.String()), nil
		}

		headers := []string{"Nombre", "Título", "Organización", "Recursos", "Formatos", "Actualizado", "Descripción", "URL"}
		rows := make([][]string, 0, len(out.Conjuntos))
		for _, ds := range out.Conjuntos {
			rows = append(rows, []string{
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
		return strings.TrimSpace(b.String()), nil
	default: // format.FormatTOON
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		w.WriteOptionalField("consulta", out.Consulta)
		w.WriteInt("total", out.Total)
		w.WriteInt("inicio", out.Inicio)
		w.WriteInt("limite", out.Limite)
		w.WriteInt("mostrados", out.Mostrados)
		w.WriteBool("hay_mas", out.HayMas)
		if out.SiguienteInicio != nil {
			w.WriteInt("siguiente_inicio", *out.SiguienteInicio)
		}

		headers := []string{"id", "nombre", "titulo", "organizacion", "etiquetas", "num_recursos", "formatos", "actualizado", "url", "descripcion"}
		rows := make([][]string, 0, len(out.Conjuntos))
		for _, ds := range out.Conjuntos {
			rows = append(rows, []string{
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
// and Unicode Tag characters (U+E0000-U+E007F) commonly abused for indirect prompt injection.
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
	// Unicode Tags block (U+E0000..U+E007F)
	if r >= 0xE0000 && r <= 0xE007F {
		return true
	}
	// BiDi isolates, embeddings, overrides
	if (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
		return true
	}
	switch r {
	case 0x061C, 0x200B, 0x200C, 0x200D, 0x200E, 0x200F, 0xFEFF:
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

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: text},
		},
	}
}

func toolError(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{
			&mcp.TextContent{Text: msg},
		},
	}
}
