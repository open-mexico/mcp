package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/format"
	"github.com/open-mexico/mcp-mexico/internal/telemetry"
)

const (
	defaultOrgsLimit = 25
	maxOrgsLimit     = 100
)

// ListOrganizationsInput defines parameters for listar_organizaciones.
type ListOrganizationsInput struct {
	Portal   string `json:"portal,omitempty" jsonschema:"Identificador del portal a consultar (obtenido con listar_portales; por defecto datamx o el primer portal activo)."`
	Busqueda string `json:"busqueda,omitempty" jsonschema:"Texto opcional para filtrar instituciones por nombre, siglas o slug (ej. salud, movilidad, hacienda)."`
	Limite   *int   `json:"limite,omitempty" jsonschema:"Número máximo de organizaciones a devolver (default 25, entre 1 y 100)."`
	Inicio   *int   `json:"inicio,omitempty" jsonschema:"Desplazamiento inicial para paginación (default 0, entre 0 y 10000)."`
	Formato  string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (compacto, por defecto), json o markdown."`
}

// ListOrganizationsOutput lists publishing institutions in an open-data portal.
type ListOrganizationsOutput struct {
	Portal          string                `json:"portal"`
	Fuente          string                `json:"fuente"`
	Busqueda        string                `json:"busqueda,omitempty"`
	Total           int                   `json:"total"`
	Inicio          int                   `json:"inicio"`
	Limite          int                   `json:"limite"`
	Mostradas       int                   `json:"mostradas"`
	HayMas          bool                  `json:"hay_mas"`
	SiguienteInicio *int                  `json:"siguiente_inicio,omitempty"`
	Organizaciones  []OrganizationSummary `json:"organizaciones"`
}

func (p *DataMXProvider) registerAnalyticalAndDiscoveryTools(s *mcp.Server) error {
	orgsSchema, err := buildListOrganizationsSchema(p.defaultFormat, p.portals)
	if err != nil {
		return fmt.Errorf("build schema for listar_organizaciones: %w", err)
	}
	const orgsTitle = "Listar organizaciones publicadoras de un portal"
	if err := registerTool[ListOrganizationsInput, ListOrganizationsOutput](s, &mcp.Tool{
		Name:        "listar_organizaciones",
		Title:       orgsTitle,
		Description: "Lista las dependencias, secretarías e instituciones publicadoras de un portal de datos abiertos junto con su identificador exacto (id/slug para el filtro organizacion de buscar_conjuntos_datos) y número de conjuntos publicados.",
		InputSchema: orgsSchema,
		Annotations: readOnlyOpenWorldAnnotations(orgsTitle),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args ListOrganizationsInput) *mcp.CallToolResult {
		return p.handleListOrganizations(ctx, args)
	}); err != nil {
		return err
	}

	querySchema, err := buildQueryResourceSchema(p.defaultFormat, p.portals)
	if err != nil {
		return fmt.Errorf("build schema for consultar_datos: %w", err)
	}
	const queryTitle = "Consultar y filtrar filas de un recurso tabular"
	if err := registerTool[QueryResourceInput, QueryResourceOutput](s, &mcp.Tool{
		Name:        "consultar_datos",
		Title:       queryTitle,
		Description: "Consulta, filtra por columnas exactas (filtros) o texto libre (consulta), proyecta columnas específicas (campos), ordena (orden) y extrae valores únicos (distintos) de un recurso tabular (DataStore CKAN/DKAN, CSV, TSV, JSON, GeoJSON, XLSX o ZIP).",
		InputSchema: querySchema,
		Annotations: readOnlyOpenWorldAnnotations(queryTitle),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args QueryResourceInput) *mcp.CallToolResult {
		return p.handleQueryResource(ctx, args)
	}); err != nil {
		return err
	}

	summarySchema, err := buildSummarizeResourceSchema(p.defaultFormat, p.portals)
	if err != nil {
		return fmt.Errorf("build schema for resumir_recurso: %w", err)
	}
	const summaryTitle = "Resumir estructura y estadísticas de un recurso tabular"
	if err := registerTool[SummarizeResourceInput, SummarizeResourceOutput](s, &mcp.Tool{
		Name:        "resumir_recurso",
		Title:       summaryTitle,
		Description: "Perfila las columnas de un recurso tabular (DataStore CKAN/DKAN, CSV, TSV, JSON, GeoJSON, XLSX o ZIP): infiere tipos de datos (numero, fecha, booleano, texto), cuenta valores nulos y únicos, calcula mínimo, máximo y promedio numérico, y muestra los valores más frecuentes.",
		InputSchema: summarySchema,
		Annotations: readOnlyOpenWorldAnnotations(summaryTitle),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args SummarizeResourceInput) *mcp.CallToolResult {
		return p.handleSummarizeResource(ctx, args)
	}); err != nil {
		return err
	}

	return nil
}

func buildListOrganizationsSchema(defaultFmt format.Format, portals []CKANPortal) (*jsonschema.Schema, error) {
	schema, err := buildSchemaWithFormatEnum[ListOrganizationsInput](defaultFmt)
	if err != nil {
		return nil, err
	}
	setPortalEnum(schema, portals)
	setIntConstraints(schema, "limite", floatPtr(1), floatPtr(maxOrgsLimit), defaultOrgsLimit)
	setIntConstraints(schema, "inicio", floatPtr(0), floatPtr(maxPaginationStart), 0)
	if prop, ok := schema.Properties["busqueda"]; ok {
		prop.MaxLength = intPtr(maxFilterRunes)
	}
	return schema, nil
}

func (p *DataMXProvider) handleListOrganizations(ctx context.Context, args ListOrganizationsInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(args.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}

	targetPortal, hasPortal, err := p.resolveRequestedPortal(args.Portal)
	if err != nil {
		return toolError(err.Error())
	}
	if !hasPortal {
		targetPortal = p.healthPortal
	}

	limit := defaultOrgsLimit
	if args.Limite != nil {
		limit = *args.Limite
		if limit < 1 || limit > maxOrgsLimit {
			return toolError(fmt.Sprintf("el parámetro limite debe estar entre 1 y %d (recibido: %d)", maxOrgsLimit, limit))
		}
	}

	start := 0
	if args.Inicio != nil {
		start = *args.Inicio
		if start < 0 || start > maxPaginationStart {
			return toolError(fmt.Sprintf("el parámetro inicio debe estar entre 0 y %d (recibido: %d)", maxPaginationStart, start))
		}
	}

	search := strings.TrimSpace(args.Busqueda)
	if utf8.RuneCountInString(search) > maxFilterRunes {
		return toolError(fmt.Sprintf("el parámetro busqueda excede el máximo de %d caracteres", maxFilterRunes))
	}
	for _, r := range search {
		if unicode.IsControl(r) && r != ' ' {
			return toolError("el parámetro busqueda contiene caracteres de control no permitidos")
		}
	}

	orgs, fetchErr := p.adapterFor(targetPortal).ListOrganizations(ctx, targetPortal)
	if fetchErr != nil {
		p.breaker.RecordFailure(ctx, targetPortal.ID, fetchErr)
		var apiErr *portalAPIError
		if errors.As(fetchErr, &apiErr) {
			return toolError(fmt.Sprintf("la API de %s respondió con error: %s", targetPortal.ID, apiErr.message))
		}
		telemetry.CapturePortalUpstreamError(ctx, targetPortal.platform()+".organization_list", targetPortal.ID, fetchErr)
		p.logger.Error("organization_list failed", "portal", targetPortal.ID, "platform", targetPortal.platform(), "error", fetchErr)
		return toolError(formatHTTPError("listar organizaciones en "+targetPortal.ID, fetchErr))
	}
	p.breaker.RecordSuccess(targetPortal.ID)

	if search != "" {
		needle := foldSearchText(search)
		filtered := make([]OrganizationSummary, 0, len(orgs))
		for _, org := range orgs {
			if strings.Contains(foldSearchText(org.ID), needle) ||
				strings.Contains(foldSearchText(org.Titulo), needle) ||
				strings.Contains(foldSearchText(org.Descripcion), needle) {
				filtered = append(filtered, org)
			}
		}
		orgs = filtered
	}

	slices.SortFunc(orgs, func(a, b OrganizationSummary) int {
		if a.NumConjuntos != b.NumConjuntos {
			return b.NumConjuntos - a.NumConjuntos
		}
		return strings.Compare(strings.ToLower(a.ID), strings.ToLower(b.ID))
	})

	total := len(orgs)
	var page []OrganizationSummary
	if start < total {
		end := min(start+limit, total)
		page = orgs[start:end]
	} else {
		page = []OrganizationSummary{}
	}

	shown := len(page)
	hasMore := start+shown < total && shown > 0
	var nextStart *int
	if hasMore {
		n := start + shown
		nextStart = &n
	}

	out := ListOrganizationsOutput{
		Portal:          targetPortal.ID,
		Fuente:          targetPortal.BaseURL,
		Busqueda:        search,
		Total:           total,
		Inicio:          start,
		Limite:          limit,
		Mostradas:       shown,
		HayMas:          hasMore,
		SiguienteInicio: nextStart,
		Organizaciones:  page,
	}

	rendered, err := renderOrganizationsOutput(out, outFmt)
	if err != nil {
		return toolError("error interno formateando la lista de organizaciones")
	}
	return structuredTextResult(rendered, out)
}

func renderOrganizationsOutput(out ListOrganizationsOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Organizaciones en `%s` (%s)\n\n", out.Portal, out.Fuente)
		if out.Busqueda != "" {
			fmt.Fprintf(&b, "- **Filtro:** %s\n", format.EscapeMarkdownText(out.Busqueda, false))
		}
		fmt.Fprintf(&b, "- **Total:** %d\n", out.Total)
		fmt.Fprintf(&b, "- **Mostradas:** %d (inicio: %d, límite: %d)\n", out.Mostradas, out.Inicio, out.Limite)
		if out.HayMas && out.SiguienteInicio != nil {
			fmt.Fprintf(&b, "- **Siguiente página:** `inicio=%d`\n", *out.SiguienteInicio)
		}
		b.WriteByte('\n')
		if len(out.Organizaciones) == 0 {
			b.WriteString("No se encontraron organizaciones con los criterios indicados.\n")
			return strings.TrimSpace(b.String()), nil
		}
		headers := []string{"ID (organizacion)", "Título", "Conjuntos", "Descripción"}
		rows := make([][]string, 0, len(out.Organizaciones))
		for _, org := range out.Organizaciones {
			rows = append(rows, []string{org.ID, org.Titulo, strconv.Itoa(org.NumConjuntos), org.Descripcion})
		}
		format.WriteMarkdownTable(&b, headers, rows)
		return strings.TrimSpace(b.String()), nil
	default:
		var w format.TOONWriter
		w.WriteField("portal", out.Portal)
		w.WriteField("fuente", out.Fuente)
		w.WriteOptionalField("busqueda", out.Busqueda)
		w.WriteInt("total", out.Total)
		w.WriteInt("inicio", out.Inicio)
		w.WriteInt("limite", out.Limite)
		w.WriteInt("mostradas", out.Mostradas)
		w.WriteBool("hay_mas", out.HayMas)
		if out.SiguienteInicio != nil {
			w.WriteInt("siguiente_inicio", *out.SiguienteInicio)
		}
		headers := []string{"id", "titulo", "num_conjuntos", "descripcion"}
		rows := make([][]string, 0, len(out.Organizaciones))
		for _, org := range out.Organizaciones {
			rows = append(rows, []string{org.ID, org.Titulo, strconv.Itoa(org.NumConjuntos), org.Descripcion})
		}
		w.WriteTable("organizaciones", headers, rows)
		return w.String(), nil
	}
}
