package tools

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
	"github.com/open-mexico/mcp-mexico/internal/telemetry"
)

const (
	defaultPreviewLimit  = 10
	maxPreviewLimit      = 50
	maxPreviewColumns    = 50
	maxHeaderRunes       = 80
	maxPreviewQueryRunes = 200
	previewMaxBytes      = 256 << 10 // 256 KiB cap for direct text file previews
	maxCellRunes         = 200
)

// PreviewResourceInput defines parameters for previsualizar_recurso.
type PreviewResourceInput struct {
	RecursoID string `json:"recurso_id" jsonschema:"UUID o identificador global 'portal:recurso_id' obtenido mediante obtener_conjunto_datos."`
	Portal    string `json:"portal,omitempty" jsonschema:"Identificador opcional del portal de datos abiertos (obtenido con listar_portales). Si se omite, el servidor localiza automáticamente el recurso en todos los portales activos."`
	Limite    *int   `json:"limite,omitempty" jsonschema:"Número máximo de filas a devolver (default 10, entre 1 y 50)."`
	Inicio    *int   `json:"inicio,omitempty" jsonschema:"Fila inicial para paginación (default 0, entre 0 y 10000)."`
	Consulta  string `json:"consulta,omitempty" jsonschema:"Filtro de texto opcional (aplicado cuando el recurso tiene DataStore CKAN o DKAN 1 activo)."`
	Formato   string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (compacto, por defecto), json o markdown."`
}

// PreviewResourceOutput holds a bounded tabular preview of a CKAN or DKAN resource.
type PreviewResourceOutput struct {
	Portal          string     `json:"portal"`
	Fuente          string     `json:"fuente"`
	RecursoID       string     `json:"recurso_id"`
	Nombre          string     `json:"nombre"`
	Formato         string     `json:"formato"`
	Origen          string     `json:"origen"`
	URL             string     `json:"url"`
	Columnas        []string   `json:"columnas"`
	Filas           [][]string `json:"filas"`
	Total           *int       `json:"total,omitempty"`
	Inicio          int        `json:"inicio"`
	Limite          int        `json:"limite"`
	Mostradas       int        `json:"mostradas"`
	HayMas          bool       `json:"hay_mas"`
	SiguienteInicio *int       `json:"siguiente_inicio,omitempty"`
	TruncadoBytes   bool       `json:"truncado_por_bytes,omitempty"`
	Aviso           string     `json:"aviso,omitempty"`
}

type ckanDatastoreResult struct {
	Fields  []ckanDatastoreField `json:"fields"`
	Records []map[string]any     `json:"records"`
	Total   int                  `json:"total"`
}

type ckanDatastoreField struct {
	ID   string `json:"id"`
	Type string `json:"type"`
}

func (p *DataMXProvider) fetchResourceFromPortal(ctx context.Context, portal CKANPortal, resID string) (ckanResource, bool, error) {
	return p.adapterFor(portal).GetResource(ctx, portal, resID)
}

func (p *DataMXProvider) resolveResourceMetadata(ctx context.Context, rawResID, rawPortal string) (CKANPortal, ckanResource, string) {
	resID, targetPortal, hasPortal, err := p.resolveScopedIdentifier(rawResID, rawPortal, resourceIDRx, "recurso_id")
	if err != nil {
		return CKANPortal{}, ckanResource{}, err.Error()
	}

	if hasPortal || len(p.portals) == 1 {
		if !hasPortal {
			targetPortal = p.portals[0]
		}
		fetched, notFound, fetchErr := p.fetchResourceFromPortal(ctx, targetPortal, resID)
		if fetchErr != nil {
			p.breaker.RecordFailure(ctx, targetPortal.ID, fetchErr)
			var apiErr *portalAPIError
			if errors.As(fetchErr, &apiErr) {
				return CKANPortal{}, ckanResource{}, fmt.Sprintf("la API de %s respondió con error: %s", targetPortal.ID, apiErr.message)
			}
			telemetry.CapturePortalUpstreamError(ctx, targetPortal.platform()+".resource_show", targetPortal.ID, fetchErr)
			p.logger.Error("resource_show failed", "portal", targetPortal.ID, "platform", targetPortal.platform(), "url", client.RedactURL(resourceErrorEndpoint(targetPortal)), "error", fetchErr)
			return CKANPortal{}, ckanResource{}, formatHTTPError("consultar metadatos del recurso en "+targetPortal.ID, fetchErr)
		}
		p.breaker.RecordSuccess(targetPortal.ID)
		if notFound {
			return CKANPortal{}, ckanResource{}, fmt.Sprintf("no se encontró el recurso %q en %s", resID, targetPortal.ID)
		}
		fetched.URL = normalizeResourceURL(fetched.URL)
		return targetPortal, fetched, ""
	}

	resolved := resolveAcrossPortals(ctx, p.portals, p.federatedTimeout, p.federatedConcurrency, p.breaker, func(rCtx context.Context, pt CKANPortal) (ckanResource, bool, error) {
		return p.fetchResourceFromPortal(rCtx, pt, resID)
	})
	if !resolved.found {
		if resolved.notFoundCount == 0 && len(resolved.upstreamErrs) > 0 {
			joined := errors.Join(resolved.upstreamErrs...)
			telemetry.CaptureUpstreamError(ctx, "ckan.federated_resource_show", joined)
			p.logger.Error("federated resource_show failed across all portals", "resource_id", resID, "error", joined)
			return CKANPortal{}, ckanResource{}, "no fue posible consultar los portales de datos abiertos para localizar el recurso"
		}
		msg := fmt.Sprintf("no se encontró el recurso %q en ninguno de los %d portales consultados", resID, len(p.portals))
		if len(resolved.upstreamErrs) > 0 {
			msg += fmt.Sprintf(" (%d portales no estuvieron disponibles)", len(resolved.upstreamErrs))
		}
		return CKANPortal{}, ckanResource{}, msg
	}
	res := resolved.value
	res.URL = normalizeResourceURL(res.URL)
	return resolved.portal, res, ""
}

func resourceErrorEndpoint(portal CKANPortal) string {
	switch portal.platform() {
	case PlatformDKAN2:
		return portal.BaseURL + "/api/1/metastore/schemas/distribution/items"
	case PlatformGeoNode2:
		return portal.BaseURL + "/api/v2/datasets"
	case PlatformGeoNode1:
		return portal.BaseURL + "/api/layers"
	case PlatformArcGISHub:
		return portal.BaseURL + "/api/feed/dcat-us/1.1.json"
	case PlatformArcGISREST:
		return portal.BaseURL + defaultArcGISRESTHealthPath
	case PlatformOGCWFS:
		return portal.BaseURL + "/geoserver/ows"
	case PlatformTesseract:
		return portal.BaseURL + "/cubes"
	case PlatformPueblaSEI:
		return portal.BaseURL + "/api/v1/metadata"
	case PlatformPueblaSPED:
		return portal.BaseURL + "/api/v1/indicadores"
	default:
		return portal.BaseURL + "/api/3/action/resource_show"
	}
}

func (p *DataMXProvider) handlePreviewResource(ctx context.Context, args PreviewResourceInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(args.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}

	limit := defaultPreviewLimit
	if args.Limite != nil {
		limit = *args.Limite
		if limit < 1 || limit > maxPreviewLimit {
			return toolError(fmt.Sprintf("el parámetro limite debe estar entre 1 y %d (recibido: %d)", maxPreviewLimit, limit))
		}
	}

	start := 0
	if args.Inicio != nil {
		start = *args.Inicio
		if start < 0 || start > maxPaginationStart {
			return toolError(fmt.Sprintf("el parámetro inicio debe estar entre 0 y %d (recibido: %d)", maxPaginationStart, start))
		}
	}

	q := strings.TrimSpace(args.Consulta)
	if utf8.RuneCountInString(q) > maxPreviewQueryRunes {
		return toolError(fmt.Sprintf("el parámetro consulta excede el máximo de %d caracteres", maxPreviewQueryRunes))
	}
	for _, r := range q {
		if unicode.IsControl(r) && r != ' ' {
			return toolError("el parámetro consulta contiene caracteres de control no permitidos")
		}
	}

	// Step 1: Resolve resource metadata from the portal (never accept arbitrary user URLs).
	resolvedPortal, res, errMsg := p.resolveResourceMetadata(ctx, args.RecursoID, args.Portal)
	if errMsg != "" {
		return toolError(errMsg)
	}

	normFmt := normalizeResourceFormat(res.Format)
	name := truncateText(sanitizeUntrustedText(firstNonEmpty(res.Name, normFmt, res.ID), false), maxTitleRunes)

	// Step 2: Prefer portal DataStore when active/available, falling back cleanly to direct
	// file preview when DataStore fails and a valid download URL is available.
	adapter := p.adapterFor(resolvedPortal)
	page, usedDS, dsErr := adapter.QueryDatastore(ctx, resolvedPortal, res, datastoreQuery{
		Query:  q,
		Limit:  limit,
		Offset: start,
	})
	if usedDS {
		if dsErr == nil {
			out := buildDatastorePreviewOutput(resolvedPortal, res, normFmt, name, limit, start, page)
			rendered, err := renderPreviewOutput(out, outFmt)
			if err != nil {
				return toolError("error interno formateando la vista previa")
			}
			return structuredTextResult(rendered, out)
		}
		if res.URL == "" || !isDirectTabularFormat(normFmt) {
			var apiErr *portalAPIError
			if errors.As(dsErr, &apiErr) {
				return toolError(fmt.Sprintf("el DataStore de %s respondió con error: %s", resolvedPortal.ID, apiErr.message))
			}
			telemetry.CapturePortalUpstreamError(ctx, resolvedPortal.platform()+".datastore_preview", resolvedPortal.ID, dsErr)
			p.logger.Error("datastore preview failed", "portal", resolvedPortal.ID, "platform", resolvedPortal.platform(), "resource_id", res.ID, "error", dsErr)
			return toolError(formatHTTPError("consultar el DataStore de "+resolvedPortal.ID, dsErr))
		}
		p.logger.Warn("datastore unavailable; falling back to direct preview", "portal", resolvedPortal.ID, "platform", resolvedPortal.platform(), "resource_id", res.ID, "error", dsErr)
	}

	// Step 3: Direct SSRF-safe bounded preview for supported text/tabular/archive formats.
	if res.URL == "" {
		return toolError(fmt.Sprintf("el recurso %q no tiene DataStore activo ni URL HTTP/HTTPS válida de descarga", res.ID))
	}
	if !isDirectTabularFormat(normFmt) {
		if normFmt == "" {
			normFmt = "desconocido"
		}
		return toolError(fmt.Sprintf("el recurso %q (formato %s) no tiene DataStore activo ni soporta vista previa directa; descárgalo en: %s", name, normFmt, res.URL))
	}

	parsed, parseErrMsg := p.fetchAndParseTabularFile(ctx, resolvedPortal, res, normFmt, start+limit)
	if parseErrMsg != "" {
		return toolError(parseErrMsg)
	}

	out := buildDirectPreviewOutput(resolvedPortal, res, normFmt, name, limit, start, q, parsed)
	rendered, err := renderPreviewOutput(out, outFmt)
	if err != nil {
		return toolError("error interno formateando la vista previa")
	}
	return structuredTextResult(rendered, out)
}

func buildDatastorePreviewOutput(portal CKANPortal, res ckanResource, normFmt, name string, limit, start int, page datastorePage) PreviewResourceOutput {
	rawKeys, displayCols, colNotice := capAndSanitizeColumnPairs(page.RawColumns, len(page.RawColumns))
	rows := make([][]string, 0, len(page.Records))
	for _, rec := range page.Records {
		row := make([]string, len(rawKeys))
		for i, rawKey := range rawKeys {
			row[i] = sanitizeCell(stringifyValue(rec[rawKey]))
		}
		rows = append(rows, row)
	}

	total := page.Total
	shown := len(rows)
	hasMore := start+shown < total
	var nextStart *int
	if hasMore && shown > 0 {
		n := start + shown
		nextStart = &n
	}

	notices := make([]string, 0, len(page.Notices)+1)
	if colNotice != "" {
		notices = append(notices, colNotice)
	}
	notices = append(notices, page.Notices...)

	return PreviewResourceOutput{
		Portal:          portal.ID,
		Fuente:          portal.BaseURL,
		RecursoID:       res.ID,
		Nombre:          name,
		Formato:         normFmt,
		Origen:          "datastore",
		URL:             res.URL,
		Columnas:        displayCols,
		Filas:           rows,
		Total:           &total,
		Inicio:          start,
		Limite:          limit,
		Mostradas:       shown,
		HayMas:          hasMore,
		SiguienteInicio: nextStart,
		Aviso:           strings.Join(notices, " "),
	}
}

func buildDirectPreviewOutput(portal CKANPortal, res ckanResource, normFmt, name string, limit, start int, ignoredQuery string, parsed tabularFileData) PreviewResourceOutput {
	notices := make([]string, 0, len(parsed.Notices)+3)
	notices = append(notices, parsed.Notices...)

	if len(parsed.RawColumns) == 0 {
		if ignoredQuery != "" {
			notices = append(notices, "El filtro 'consulta' se omitió en vista previa directa; usa consultar_datos para filtrar filas.")
		}
		return PreviewResourceOutput{
			Portal:        portal.ID,
			Fuente:        portal.BaseURL,
			RecursoID:     res.ID,
			Nombre:        name,
			Formato:       normFmt,
			Origen:        "descarga_acotada",
			URL:           res.URL,
			Columnas:      []string{},
			Filas:         [][]string{},
			Total:         parsed.TotalKnown,
			Inicio:        start,
			Limite:        limit,
			Mostradas:     0,
			HayMas:        false,
			TruncadoBytes: parsed.TruncatedFile,
			Aviso:         strings.Join(notices, " "),
		}
	}

	_, displayCols, colNotice := capAndSanitizeColumnPairs(parsed.RawColumns, len(parsed.RawColumns))
	if colNotice != "" {
		notices = append(notices, colNotice)
	}

	var slice [][]string
	if start < len(parsed.Rows) {
		end := min(start+limit, len(parsed.Rows))
		slice = parsed.Rows[start:end]
	} else if parsed.TruncatedFile {
		notices = append(notices, "El desplazamiento 'inicio' supera las filas contenidas en la ventana de 256 KiB; descarga el archivo completo para filas posteriores.")
	}

	rows := make([][]string, 0, len(slice))
	for _, rawRow := range slice {
		row := make([]string, len(displayCols))
		for i := range displayCols {
			if i < len(rawRow) {
				row[i] = sanitizeCell(rawRow[i])
			}
		}
		rows = append(rows, row)
	}

	// Only advertise HayMas / SiguienteInicio when more rows can actually be served
	// (preventing infinite pagination loops when a 256 KiB prefix window reaches EOF).
	hasMore := false
	if len(rows) > 0 {
		if parsed.TotalKnown != nil && start+len(rows) < *parsed.TotalKnown {
			hasMore = true
		} else if start+len(rows) < len(parsed.Rows) || parsed.HasMoreInScan {
			hasMore = true
		}
	}
	var nextStart *int
	if hasMore {
		n := start + len(rows)
		nextStart = &n
	}

	if ignoredQuery != "" {
		notices = append(notices, "El filtro 'consulta' se omitió porque este recurso no tiene DataStore activo (usa consultar_datos para filtrar archivos directos).")
	}

	return PreviewResourceOutput{
		Portal:          portal.ID,
		Fuente:          portal.BaseURL,
		RecursoID:       res.ID,
		Nombre:          name,
		Formato:         normFmt,
		Origen:          "descarga_acotada",
		URL:             res.URL,
		Columnas:        displayCols,
		Filas:           rows,
		Total:           parsed.TotalKnown,
		Inicio:          start,
		Limite:          limit,
		Mostradas:       len(rows),
		HayMas:          hasMore,
		SiguienteInicio: nextStart,
		TruncadoBytes:   parsed.TruncatedFile,
		Aviso:           strings.Join(notices, " "),
	}
}

// capAndSanitizeColumnPairs preserves the exact raw column keys for map lookups while
// producing sanitized, length-capped, deduplicated display column names so long or
// whitespace-heavy Spanish headers never result in silent empty cells.
func capAndSanitizeColumnPairs(raw []string, total int) (rawKeys []string, displayCols []string, notice string) {
	limit := min(len(raw), maxPreviewColumns)
	rawKeys = make([]string, limit)
	displayCols = make([]string, limit)
	seen := make(map[string]int, limit)

	for i := range limit {
		rawKeys[i] = raw[i]
		name := truncateText(cleanWhitespace(sanitizeUntrustedText(raw[i], false)), maxHeaderRunes)
		if name == "" {
			name = fmt.Sprintf("col_%d", i+1)
		}
		seen[name]++
		if count := seen[name]; count > 1 {
			name = fmt.Sprintf("%s (%d)", name, count)
		}
		displayCols[i] = name
	}
	if total > maxPreviewColumns {
		notice = fmt.Sprintf("Se mostraron %d de %d columnas.", maxPreviewColumns, total)
	}
	return rawKeys, displayCols, notice
}

func sanitizeCell(s string) string {
	return truncateText(cleanWhitespace(sanitizeUntrustedText(s, false)), maxCellRunes)
}

func cleanContentType(ct string) string {
	ct = strings.ToLower(strings.TrimSpace(ct))
	if idx := strings.IndexByte(ct, ';'); idx >= 0 {
		ct = strings.TrimSpace(ct[:idx])
	}
	return sanitizeUntrustedText(ct, false)
}

func isIncompatibleBinaryContentType(ct string) bool {
	base := cleanContentType(ct)
	if base == "" {
		return false
	}
	if strings.HasPrefix(base, "image/") || strings.HasPrefix(base, "video/") || strings.HasPrefix(base, "audio/") {
		return true
	}
	switch base {
	case "application/pdf", "application/zip", "application/x-zip-compressed", "application/gzip", "application/x-tar", "application/x-7z-compressed", "application/octet-stream":
		return true
	}
	return false
}

func extractObjectSlice(items []any) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		} else {
			out = append(out, map[string]any{"valor": item})
		}
	}
	return out
}

func detectDelimiter(data []byte, normFmt string) rune {
	if normFmt == "TSV" {
		return '\t'
	}
	firstLine := string(data)
	if idx := strings.IndexByte(firstLine, '\n'); idx >= 0 {
		firstLine = firstLine[:idx]
	}
	commas := strings.Count(firstLine, ",")
	semis := strings.Count(firstLine, ";")
	tabs := strings.Count(firstLine, "\t")
	pipes := strings.Count(firstLine, "|")
	switch {
	case tabs > commas && tabs > semis && tabs >= pipes:
		return '\t'
	case semis > commas && semis >= pipes:
		return ';'
	case pipes > commas && pipes > semis && commas == 0:
		return '|'
	default:
		return ','
	}
}

func stringifyValue(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		b, err := summarizeJSONScalar(x)
		if err != nil {
			return fmt.Sprintf("%v", x)
		}
		return b
	}
}

func summarizeJSONScalar(x any) (string, error) {
	b, err := format.MarshalJSONCompact(x)
	if err != nil {
		return "", err
	}
	return b, nil
}

func renderPreviewOutput(out PreviewResourceOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Vista previa: %s\n\n", format.EscapeMarkdownText(out.Nombre, false))
		if out.Portal != "" {
			fmt.Fprintf(&b, "- **Portal:** `%s` (%s)\n", out.Portal, out.Fuente)
		}
		fmt.Fprintf(&b, "- **Recurso ID:** `%s`\n", out.RecursoID)
		if out.Formato != "" {
			fmt.Fprintf(&b, "- **Formato:** %s\n", format.EscapeMarkdownText(out.Formato, false))
		}
		fmt.Fprintf(&b, "- **Origen:** %s\n", out.Origen)
		if out.Total != nil {
			fmt.Fprintf(&b, "- **Total de filas:** %d\n", *out.Total)
		}
		fmt.Fprintf(&b, "- **Mostradas:** %d (inicio: %d, límite: %d)\n", out.Mostradas, out.Inicio, out.Limite)
		if out.HayMas && out.SiguienteInicio != nil {
			fmt.Fprintf(&b, "- **Siguiente página:** `inicio=%d`\n", *out.SiguienteInicio)
		}
		if out.Aviso != "" {
			fmt.Fprintf(&b, "- **Aviso:** %s\n", format.EscapeMarkdownText(out.Aviso, false))
		}
		b.WriteByte('\n')

		if len(out.Filas) == 0 || len(out.Columnas) == 0 {
			b.WriteString("No hay filas para mostrar con los parámetros indicados.\n")
			return strings.TrimSpace(b.String()), nil
		}
		format.WriteMarkdownTable(&b, out.Columnas, out.Filas)
		return strings.TrimSpace(b.String()), nil
	default: // format.FormatTOON
		var w format.TOONWriter
		w.WriteField("portal", out.Portal)
		w.WriteField("fuente", out.Fuente)
		w.WriteField("recurso_id", out.RecursoID)
		w.WriteField("nombre", out.Nombre)
		w.WriteOptionalField("formato", out.Formato)
		w.WriteField("origen", out.Origen)
		w.WriteOptionalField("url", out.URL)
		if out.Total != nil {
			w.WriteInt("total", *out.Total)
		}
		w.WriteInt("inicio", out.Inicio)
		w.WriteInt("limite", out.Limite)
		w.WriteInt("mostradas", out.Mostradas)
		w.WriteBool("hay_mas", out.HayMas)
		if out.SiguienteInicio != nil {
			w.WriteInt("siguiente_inicio", *out.SiguienteInicio)
		}
		if out.TruncadoBytes {
			w.WriteBool("truncado_por_bytes", true)
		}
		w.WriteOptionalField("aviso", out.Aviso)
		w.WriteTable("filas", out.Columnas, out.Filas)
		return w.String(), nil
	}
}
