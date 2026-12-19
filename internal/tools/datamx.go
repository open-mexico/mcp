package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
)

const (
	// DefaultDataMXBaseURL is the default CKAN portal base URL for Mexico open data.
	DefaultDataMXBaseURL = "https://datamx.io"

	defaultSearchLimit = 5
	maxSearchLimit     = 50
	maxSummaryRunes    = 280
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

// SearchDatasetsInput defines parameters for buscar_conjuntos_datos.
type SearchDatasetsInput struct {
	Consulta     string `json:"consulta,omitempty" jsonschema:"Texto libre de búsqueda (ej. transporte, salud, calidad del aire). Si se omite, devuelve los conjuntos que coincidan con los filtros."`
	Organizacion string `json:"organizacion,omitempty" jsonschema:"Slug de la organización en datamx.io para filtrar resultados (ej. codeandomexico)."`
	Etiqueta     string `json:"etiqueta,omitempty" jsonschema:"Etiqueta o tag para filtrar conjuntos de datos (ej. movilidad)."`
	Limite       int    `json:"limite,omitempty" jsonschema:"Número máximo de conjuntos a devolver por página (default 5, máximo 50)."`
	Inicio       int    `json:"inicio,omitempty" jsonschema:"Desplazamiento inicial para paginación (default 0)."`
	Orden        string `json:"orden,omitempty" jsonschema:"Criterio de ordenamiento CKAN (ej. score desc, metadata_modified desc)."`
	Formato      string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (compacto, por defecto), json o markdown."`
}

// GetDatasetInput defines parameters for obtener_conjunto_datos.
type GetDatasetInput struct {
	ID      string `json:"id" jsonschema:"UUID o nombre corto (slug) del conjunto de datos en datamx.io."`
	Formato string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (compacto, por defecto), json o markdown."`
}

// SearchDatasetsOutput is the normalized representation of a CKAN package_search response.
type SearchDatasetsOutput struct {
	Fuente    string           `json:"fuente"`
	Consulta  string           `json:"consulta"`
	Total     int              `json:"total"`
	Inicio    int              `json:"inicio"`
	Limite    int              `json:"limite"`
	Mostrados int              `json:"mostrados"`
	Conjuntos []DatasetSummary `json:"conjuntos"`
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
	Fuente       string           `json:"fuente"`
	ID           string           `json:"id"`
	Nombre       string           `json:"nombre"`
	Titulo       string           `json:"titulo"`
	Descripcion  string           `json:"descripcion"`
	Organizacion string           `json:"organizacion"`
	Licencia     string           `json:"licencia"`
	Creado       string           `json:"creado"`
	Actualizado  string           `json:"actualizado"`
	Etiquetas    []string         `json:"etiquetas"`
	URL          string           `json:"url"`
	Recursos     []ResourceDetail `json:"recursos"`
}

// ResourceDetail holds normalized metadata for a downloadable CKAN resource.
type ResourceDetail struct {
	ID          string `json:"id"`
	Nombre      string `json:"nombre"`
	Formato     string `json:"formato"`
	Descripcion string `json:"descripcion"`
	URL         string `json:"url"`
	Tamano      string `json:"tamano"`
	Actualizado string `json:"actualizado"`
}

// Register adds all datamx.io CKAN tools to the provided MCP server.
func (p *DataMXProvider) Register(s *mcp.Server) error {
	searchSchema, err := buildSchemaWithFormatEnum[SearchDatasetsInput]()
	if err != nil {
		return fmt.Errorf("build schema for buscar_conjuntos_datos: %w", err)
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "buscar_conjuntos_datos",
		Description: "Busca conjuntos de datos abiertos en datamx.io (API CKAN v3 package_search). Úsala para descubrir datasets públicos de México por palabra clave, organización o etiqueta antes de consultar el detalle con obtener_conjunto_datos.",
		InputSchema: searchSchema,
	}, p.handleSearchDatasets)

	getSchema, err := buildSchemaWithFormatEnum[GetDatasetInput]()
	if err != nil {
		return fmt.Errorf("build schema for obtener_conjunto_datos: %w", err)
	}
	mcp.AddTool(s, &mcp.Tool{
		Name:        "obtener_conjunto_datos",
		Description: "Obtiene los metadatos completos y la lista de recursos descargables (CSV, JSON, GeoJSON, PDF, etc.) de un conjunto de datos específico de datamx.io usando su UUID o nombre corto (slug).",
		InputSchema: getSchema,
	}, p.handleGetDataset)

	return nil
}

func buildSchemaWithFormatEnum[T any]() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[T](&jsonschema.ForOptions{})
	if err != nil {
		return nil, err
	}
	if prop, ok := schema.Properties["formato"]; ok {
		prop.Enum = format.ValidValues()
	}
	return schema, nil
}

func (p *DataMXProvider) handleSearchDatasets(ctx context.Context, _ *mcp.CallToolRequest, args SearchDatasetsInput) (*mcp.CallToolResult, any, error) {
	outFmt, err := format.Parse(args.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error()), nil, nil
	}

	limit := args.Limite
	if limit == 0 {
		limit = defaultSearchLimit
	}
	if limit < 0 || limit > maxSearchLimit {
		return toolError(fmt.Sprintf("el parámetro limite debe estar entre 1 y %d (recibido: %d)", maxSearchLimit, limit)), nil, nil
	}
	if args.Inicio < 0 {
		return toolError(fmt.Sprintf("el parámetro inicio debe ser mayor o igual a 0 (recibido: %d)", args.Inicio)), nil, nil
	}

	endpoint, err := p.buildSearchURL(args, limit)
	if err != nil {
		return toolError(fmt.Sprintf("error construyendo URL de búsqueda: %v", err)), nil, nil
	}

	var resp ckanResponse[ckanSearchResult]
	if err := p.httpClient.GetJSON(ctx, endpoint, &resp); err != nil {
		p.logger.Error("ckan package_search failed", "url", endpoint, "error", err)
		return toolError(formatHTTPError("buscar conjuntos de datos en datamx.io", err)), nil, nil
	}
	if !resp.Success {
		msg := extractCKANError(resp.Error)
		return toolError(fmt.Sprintf("la API de datamx.io respondió con error: %s", msg)), nil, nil
	}

	out := SearchDatasetsOutput{
		Fuente:    p.baseURL,
		Consulta:  strings.TrimSpace(args.Consulta),
		Total:     resp.Result.Count,
		Inicio:    args.Inicio,
		Limite:    limit,
		Mostrados: len(resp.Result.Results),
		Conjuntos: make([]DatasetSummary, 0, len(resp.Result.Results)),
	}
	for _, pkg := range resp.Result.Results {
		out.Conjuntos = append(out.Conjuntos, p.summarizePackage(pkg))
	}

	rendered, err := renderSearchOutput(out, outFmt)
	if err != nil {
		return toolError(fmt.Sprintf("error formateando respuesta: %v", err)), nil, nil
	}
	return textResult(rendered), nil, nil
}

func (p *DataMXProvider) handleGetDataset(ctx context.Context, _ *mcp.CallToolRequest, args GetDatasetInput) (*mcp.CallToolResult, any, error) {
	outFmt, err := format.Parse(args.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error()), nil, nil
	}

	id := strings.TrimSpace(args.ID)
	if id == "" {
		return toolError("el parámetro id es obligatorio (UUID o slug del conjunto de datos)"), nil, nil
	}

	params := url.Values{}
	params.Set("id", id)
	endpoint := p.baseURL + "/api/3/action/package_show?" + params.Encode()

	var resp ckanResponse[ckanPackage]
	if err := p.httpClient.GetJSON(ctx, endpoint, &resp); err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return toolError(fmt.Sprintf("no se encontró el conjunto de datos %q en datamx.io", id)), nil, nil
		}
		p.logger.Error("ckan package_show failed", "url", endpoint, "error", err)
		return toolError(formatHTTPError("obtener conjunto de datos en datamx.io", err)), nil, nil
	}
	if !resp.Success {
		msg := extractCKANError(resp.Error)
		return toolError(fmt.Sprintf("la API de datamx.io respondió con error: %s", msg)), nil, nil
	}

	out := p.detailPackage(resp.Result)
	rendered, err := renderDetailOutput(out, outFmt)
	if err != nil {
		return toolError(fmt.Sprintf("error formateando respuesta: %v", err)), nil, nil
	}
	return textResult(rendered), nil, nil
}

func (p *DataMXProvider) buildSearchURL(args SearchDatasetsInput, limit int) (string, error) {
	params := url.Values{}
	if q := strings.TrimSpace(args.Consulta); q != "" {
		params.Set("q", q)
	}

	var filters []string
	if org := sanitizeFilterValue(args.Organizacion); org != "" {
		filters = append(filters, "organization:"+org)
	}
	if tag := sanitizeFilterValue(args.Etiqueta); tag != "" {
		filters = append(filters, "tags:"+tag)
	}
	if len(filters) > 0 {
		params.Set("fq", strings.Join(filters, " "))
	}

	params.Set("rows", strconv.Itoa(limit))
	params.Set("start", strconv.Itoa(args.Inicio))

	if sort := strings.TrimSpace(args.Orden); sort != "" {
		params.Set("sort", sort)
	}

	return p.baseURL + "/api/3/action/package_search?" + params.Encode(), nil
}

func (p *DataMXProvider) summarizePackage(pkg ckanPackage) DatasetSummary {
	org := ""
	if pkg.Organization != nil {
		org = firstNonEmpty(pkg.Organization.Title, pkg.Organization.Name)
	}

	tags := extractTagNames(pkg.Tags)
	formats := extractUniqueFormats(pkg.Resources)

	return DatasetSummary{
		ID:               pkg.ID,
		Nombre:           pkg.Name,
		Titulo:           firstNonEmpty(pkg.Title, pkg.Name),
		Descripcion:      truncateText(cleanWhitespace(pkg.Notes), maxSummaryRunes),
		Organizacion:     org,
		Etiquetas:        tags,
		NumRecursos:      len(pkg.Resources),
		FormatosRecursos: formats,
		Actualizado:      shortDate(pkg.MetadataModified),
		URL:              p.datasetURL(pkg.Name, pkg.ID),
	}
}

func (p *DataMXProvider) detailPackage(pkg ckanPackage) DatasetDetailOutput {
	org := ""
	if pkg.Organization != nil {
		org = firstNonEmpty(pkg.Organization.Title, pkg.Organization.Name)
	}

	resources := make([]ResourceDetail, 0, len(pkg.Resources))
	for _, r := range pkg.Resources {
		resources = append(resources, ResourceDetail{
			ID:          r.ID,
			Nombre:      firstNonEmpty(r.Name, r.Format, r.ID),
			Formato:     strings.ToUpper(strings.TrimSpace(r.Format)),
			Descripcion: cleanWhitespace(r.Description),
			URL:         strings.TrimSpace(r.URL),
			Tamano:      string(r.Size),
			Actualizado: shortDate(firstNonEmpty(r.LastModified, r.MetadataModified)),
		})
	}

	return DatasetDetailOutput{
		Fuente:       p.baseURL,
		ID:           pkg.ID,
		Nombre:       pkg.Name,
		Titulo:       firstNonEmpty(pkg.Title, pkg.Name),
		Descripcion:  strings.TrimSpace(pkg.Notes),
		Organizacion: org,
		Licencia:     firstNonEmpty(pkg.LicenseTitle, pkg.LicenseID),
		Creado:       shortDate(pkg.MetadataCreated),
		Actualizado:  shortDate(pkg.MetadataModified),
		Etiquetas:    extractTagNames(pkg.Tags),
		URL:          p.datasetURL(pkg.Name, pkg.ID),
		Recursos:     resources,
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
		fmt.Fprintf(&b, "- **Mostrados:** %d (inicio: %d, límite: %d)\n\n", out.Mostrados, out.Inicio, out.Limite)

		if len(out.Conjuntos) == 0 {
			b.WriteString("No se encontraron conjuntos de datos con los criterios indicados.\n")
			return strings.TrimSpace(b.String()), nil
		}

		headers := []string{"Nombre", "Título", "Organización", "Recursos", "Formatos", "Actualizado", "URL"}
		rows := make([][]string, 0, len(out.Conjuntos))
		for _, ds := range out.Conjuntos {
			rows = append(rows, []string{
				ds.Nombre,
				ds.Titulo,
				ds.Organizacion,
				strconv.Itoa(ds.NumRecursos),
				strings.Join(ds.FormatosRecursos, ", "),
				ds.Actualizado,
				ds.URL,
			})
		}
		format.WriteMarkdownTable(&b, headers, rows)
		return strings.TrimSpace(b.String()), nil
	default: // format.FormatTOON
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		if out.Consulta != "" {
			w.WriteField("consulta", out.Consulta)
		}
		w.WriteInt("total", out.Total)
		w.WriteInt("inicio", out.Inicio)
		w.WriteInt("limite", out.Limite)
		w.WriteInt("mostrados", out.Mostrados)

		headers := []string{"id", "nombre", "titulo", "organizacion", "num_recursos", "formatos", "actualizado", "url", "descripcion"}
		rows := make([][]string, 0, len(out.Conjuntos))
		for _, ds := range out.Conjuntos {
			rows = append(rows, []string{
				ds.ID,
				ds.Nombre,
				ds.Titulo,
				ds.Organizacion,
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

		b.WriteString("### Recursos\n\n")
		if len(out.Recursos) == 0 {
			b.WriteString("Este conjunto de datos no tiene recursos publicados.\n")
			return strings.TrimSpace(b.String()), nil
		}

		headers := []string{"Nombre", "Formato", "Tamaño", "Actualizado", "URL"}
		rows := make([][]string, 0, len(out.Recursos))
		for _, r := range out.Recursos {
			rows = append(rows, []string{r.Nombre, r.Formato, r.Tamano, r.Actualizado, r.URL})
		}
		format.WriteMarkdownTable(&b, headers, rows)
		return strings.TrimSpace(b.String()), nil
	default: // format.FormatTOON
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		w.WriteField("id", out.ID)
		w.WriteField("nombre", out.Nombre)
		w.WriteField("titulo", out.Titulo)
		w.WriteField("organizacion", out.Organizacion)
		w.WriteField("licencia", out.Licencia)
		w.WriteField("creado", out.Creado)
		w.WriteField("actualizado", out.Actualizado)
		w.WriteField("url", out.URL)
		w.WriteField("descripcion", out.Descripcion)
		w.WriteInlineList("etiquetas", out.Etiquetas)

		headers := []string{"id", "nombre", "formato", "tamano", "actualizado", "url", "descripcion"}
		rows := make([][]string, 0, len(out.Recursos))
		for _, r := range out.Recursos {
			rows = append(rows, []string{r.ID, r.Nombre, r.Formato, r.Tamano, r.Actualizado, r.URL, r.Descripcion})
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
	switch v := raw.(type) {
	case string:
		return v
	case map[string]any:
		if msg, ok := v["message"].(string); ok && strings.TrimSpace(msg) != "" {
			return strings.TrimSpace(msg)
		}
		if typ, ok := v["__type"].(string); ok && strings.TrimSpace(typ) != "" {
			return strings.TrimSpace(typ)
		}
		data, err := json.Marshal(v)
		if err == nil {
			return string(data)
		}
	}
	return fmt.Sprintf("%v", raw)
}

func formatHTTPError(action string, err error) string {
	var httpErr *client.HTTPError
	if errors.As(err, &httpErr) {
		return fmt.Sprintf("error HTTP %d al %s", httpErr.StatusCode, action)
	}
	return fmt.Sprintf("no fue posible %s: %v", action, err)
}

func sanitizeFilterValue(val string) string {
	val = strings.TrimSpace(val)
	if val == "" {
		return ""
	}
	// Strip quotes, newlines, and Solr control whitespace to prevent filter query injection.
	replacer := strings.NewReplacer(`"`, "", `'`, "", "\n", "", "\r", "", "\t", "")
	cleaned := replacer.Replace(val)
	cleaned = strings.Join(strings.Fields(cleaned), "-")
	return cleaned
}

func extractTagNames(tags []ckanTag) []string {
	if len(tags) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		if name := firstNonEmpty(t.DisplayName, t.Name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func extractUniqueFormats(resources []ckanResource) []string {
	seen := make(map[string]struct{}, len(resources))
	out := make([]string, 0, len(resources))
	for _, r := range resources {
		f := strings.ToUpper(strings.TrimSpace(r.Format))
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
