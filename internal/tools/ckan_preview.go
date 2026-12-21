package tools

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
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
	previewMaxBytes      = 256 << 10 // 256 KiB cap for direct file previews
	maxCellRunes         = 200
)

// PreviewResourceInput defines parameters for previsualizar_recurso.
type PreviewResourceInput struct {
	RecursoID string `json:"recurso_id" jsonschema:"UUID del recurso obtenido mediante obtener_conjunto_datos."`
	Portal    string `json:"portal,omitempty" jsonschema:"Identificador opcional del portal de datos abiertos (obtenido con listar_portales). Si se omite, el servidor localiza automáticamente el recurso en todos los portales activos."`
	Limite    *int   `json:"limite,omitempty" jsonschema:"Número máximo de filas a devolver (default 10, entre 1 y 50)."`
	Inicio    *int   `json:"inicio,omitempty" jsonschema:"Fila inicial para paginación (default 0, mínimo 0)."`
	Consulta  string `json:"consulta,omitempty" jsonschema:"Filtro de texto opcional (aplicado únicamente cuando el recurso tiene DataStore CKAN o DKAN 1 activo)."`
	Formato   string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (compacto, por defecto), json o markdown."`
}

// PreviewResourceOutput holds a bounded tabular preview of a CKAN resource.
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
	if portal.platform() == PlatformDKAN2 {
		return p.fetchDKAN2Resource(ctx, portal, resID)
	}
	params := url.Values{}
	params.Set("id", resID)
	showURL := portal.BaseURL + "/api/3/action/resource_show?" + params.Encode()

	var showResp ckanResponse[ckanResource]
	if _, err := p.httpClient.GetJSONConditional(ctx, showURL, &showResp, func() bool { return showResp.Success }); err != nil {
		var httpErr *client.HTTPError
		if errors.As(err, &httpErr) && httpErr.StatusCode == http.StatusNotFound {
			return ckanResource{}, true, nil
		}
		return ckanResource{}, false, err
	}
	if !showResp.Success {
		if isCKANNotFoundError(showResp.Error) {
			return ckanResource{}, true, nil
		}
		return ckanResource{}, false, fmt.Errorf("ckan api error: %s", extractCKANError(showResp.Error))
	}
	return showResp.Result, false, nil
}

func (p *DataMXProvider) handlePreviewResource(ctx context.Context, args PreviewResourceInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(args.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}

	targetPortal, hasPortal, err := p.resolveRequestedPortal(args.Portal)
	if err != nil {
		return toolError(err.Error())
	}

	resID := strings.TrimSpace(args.RecursoID)
	if resID == "" {
		return toolError("el parámetro recurso_id es obligatorio")
	}
	if !resourceIDRx.MatchString(resID) {
		return toolError("el parámetro recurso_id contiene caracteres no permitidos")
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
		if start < 0 {
			return toolError(fmt.Sprintf("el parámetro inicio debe ser mayor o igual a 0 (recibido: %d)", start))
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

	// Step 1: Resolve resource metadata from CKAN (never accept arbitrary user URLs).
	var (
		resolvedPortal CKANPortal
		res            ckanResource
	)
	if hasPortal || len(p.portals) == 1 {
		if !hasPortal {
			targetPortal = p.portals[0]
		}
		fetched, notFound, fetchErr := p.fetchResourceFromPortal(ctx, targetPortal, resID)
		if fetchErr != nil {
			telemetry.CaptureUpstreamError(ctx, "ckan.resource_show", fetchErr)
			p.logger.Error("ckan resource_show failed", "portal", targetPortal.ID, "url", client.RedactURL(targetPortal.BaseURL+"/api/3/action/resource_show"), "error", fetchErr)
			return toolError(formatHTTPError("consultar metadatos del recurso en "+targetPortal.ID, fetchErr))
		}
		if notFound {
			return toolError(fmt.Sprintf("no se encontró el recurso %q en %s", resID, targetPortal.ID))
		}
		resolvedPortal = targetPortal
		res = fetched
	} else {
		resolved := resolveAcrossPortals(ctx, p.portals, p.federatedTimeout, p.federatedConcurrency, func(rCtx context.Context, pt CKANPortal) (ckanResource, bool, error) {
			return p.fetchResourceFromPortal(rCtx, pt, resID)
		})
		if !resolved.found {
			if resolved.notFoundCount == 0 && len(resolved.upstreamErrs) > 0 {
				joined := errors.Join(resolved.upstreamErrs...)
				telemetry.CaptureUpstreamError(ctx, "ckan.federated_resource_show", joined)
				p.logger.Error("federated ckan resource_show failed across all portals", "resource_id", resID, "error", joined)
				return toolError("no fue posible consultar los portales de datos abiertos para localizar el recurso")
			}
			msg := fmt.Sprintf("no se encontró el recurso %q en ninguno de los %d portales consultados", resID, len(p.portals))
			if len(resolved.upstreamErrs) > 0 {
				msg += fmt.Sprintf(" (%d portales no estuvieron disponibles)", len(resolved.upstreamErrs))
			}
			return toolError(msg)
		}
		resolvedPortal = resolved.portal
		res = resolved.value
	}

	res.URL = sanitizeExternalURL(res.URL)
	normFmt := normalizeResourceFormat(res.Format)
	name := truncateText(sanitizeUntrustedText(firstNonEmpty(res.Name, normFmt, res.ID), false), maxTitleRunes)

	// Step 2: Prefer portal DataStore when active/available.
	switch resolvedPortal.platform() {
	case PlatformDKAN2:
		if out, used, errMsg := p.previewFromDKAN2Datastore(ctx, resolvedPortal, res, normFmt, name, limit, start, q); used {
			if errMsg != "" {
				return toolError(errMsg)
			}
			rendered, err := renderPreviewOutput(out, outFmt)
			if err != nil {
				return toolError("error interno formateando la vista previa")
			}
			return structuredTextResult(rendered, out)
		}
	case PlatformDKAN1:
		if out, used, errMsg := p.previewFromDKAN1Datastore(ctx, resolvedPortal, res, normFmt, name, limit, start, q); used {
			if errMsg != "" {
				return toolError(errMsg)
			}
			rendered, err := renderPreviewOutput(out, outFmt)
			if err != nil {
				return toolError("error interno formateando la vista previa")
			}
			return structuredTextResult(rendered, out)
		}
	default:
		if res.DatastoreActive {
			out, errMsg := p.previewFromDatastore(ctx, resolvedPortal, res, normFmt, name, limit, start, q)
			if errMsg != "" {
				return toolError(errMsg)
			}
			rendered, err := renderPreviewOutput(out, outFmt)
			if err != nil {
				return toolError("error interno formateando la vista previa")
			}
			return structuredTextResult(rendered, out)
		}
	}

	// Step 3: Direct SSRF-safe bounded prefix preview for supported text/tabular formats.
	if res.URL == "" {
		return toolError(fmt.Sprintf("el recurso %q no tiene DataStore activo ni URL HTTP/HTTPS válida de descarga", resID))
	}

	var out PreviewResourceOutput
	var errMsg string
	switch normFmt {
	case "CSV", "TSV":
		out, errMsg = p.previewFromCSV(ctx, resolvedPortal, res, normFmt, name, limit, start)
	case "JSON", "GEOJSON":
		out, errMsg = p.previewFromJSON(ctx, resolvedPortal, res, normFmt, name, limit, start)
	default:
		if normFmt == "" {
			normFmt = "desconocido"
		}
		return toolError(fmt.Sprintf("el recurso %q (formato %s) no tiene DataStore activo ni soporta vista previa directa; descárgalo en: %s", name, normFmt, res.URL))
	}
	if errMsg != "" {
		return toolError(errMsg)
	}

	if q != "" {
		notice := "El filtro 'consulta' se omitió porque este recurso no tiene DataStore activo."
		if out.Aviso != "" {
			out.Aviso = out.Aviso + " " + notice
		} else {
			out.Aviso = notice
		}
	}

	rendered, err := renderPreviewOutput(out, outFmt)
	if err != nil {
		return toolError("error interno formateando la vista previa")
	}
	return structuredTextResult(rendered, out)
}

func (p *DataMXProvider) previewFromDatastore(ctx context.Context, portal CKANPortal, res ckanResource, normFmt, name string, limit, start int, q string) (PreviewResourceOutput, string) {
	params := url.Values{}
	params.Set("resource_id", res.ID)
	params.Set("limit", strconv.Itoa(limit))
	params.Set("offset", strconv.Itoa(start))
	if q != "" {
		params.Set("q", q)
	}
	endpoint := portal.BaseURL + "/api/3/action/datastore_search?" + params.Encode()

	var resp ckanResponse[ckanDatastoreResult]
	if _, err := p.httpClient.GetJSONConditional(ctx, endpoint, &resp, func() bool { return resp.Success }); err != nil {
		telemetry.CaptureUpstreamError(ctx, "ckan.datastore_search", err)
		p.logger.Error("ckan datastore_search failed", "portal", portal.ID, "url", client.RedactURL(endpoint), "error", err)
		return PreviewResourceOutput{}, formatHTTPError("consultar el DataStore del recurso", err)
	}
	if !resp.Success {
		return PreviewResourceOutput{}, fmt.Sprintf("el DataStore de %s respondió con error: %s", portal.ID, extractCKANError(resp.Error))
	}

	cols := make([]string, 0, len(resp.Result.Fields))
	for _, f := range resp.Result.Fields {
		if f.ID != "" {
			cols = append(cols, f.ID)
		}
	}
	if len(cols) == 0 && len(resp.Result.Records) > 0 {
		for k := range resp.Result.Records[0] {
			cols = append(cols, k)
		}
		slices.Sort(cols)
	}
	rawColCount := len(cols)
	cols, colNotice := capAndSanitizeColumns(cols, rawColCount)

	rows := make([][]string, 0, len(resp.Result.Records))
	for _, rec := range resp.Result.Records {
		row := make([]string, len(cols))
		for i, col := range cols {
			row[i] = sanitizeCell(stringifyValue(rec[col]))
		}
		rows = append(rows, row)
	}

	total := resp.Result.Total
	shown := len(rows)
	hasMore := start+shown < total
	var nextStart *int
	if hasMore {
		n := start + shown
		nextStart = &n
	}

	return PreviewResourceOutput{
		Portal:          portal.ID,
		Fuente:          portal.BaseURL,
		RecursoID:       res.ID,
		Nombre:          name,
		Formato:         normFmt,
		Origen:          "datastore",
		URL:             res.URL,
		Columnas:        cols,
		Filas:           rows,
		Total:           &total,
		Inicio:          start,
		Limite:          limit,
		Mostradas:       shown,
		HayMas:          hasMore,
		SiguienteInicio: nextStart,
		Aviso:           colNotice,
	}, ""
}

func (p *DataMXProvider) previewFromCSV(ctx context.Context, portal CKANPortal, res ckanResource, normFmt, name string, limit, start int) (PreviewResourceOutput, string) {
	data, truncated, contentType, err := p.httpClient.FetchPrefix(ctx, res.URL, previewMaxBytes)
	if err != nil {
		telemetry.CaptureUpstreamError(ctx, "preview.csv", err)
		p.logger.Error("direct csv preview failed", "portal", portal.ID, "resource_id", res.ID, "url", client.RedactURL(res.URL), "error", err)
		return PreviewResourceOutput{}, formatHTTPError("previsualizar el recurso CSV/TSV", err)
	}
	if isIncompatibleBinaryContentType(contentType) {
		return PreviewResourceOutput{}, fmt.Sprintf("el servidor devolvió contenido binario no tabular (%s) para un recurso declarado como %s", cleanContentType(contentType), normFmt)
	}

	// Strip UTF-8 BOM if present.
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	// If truncated mid-stream, drop the incomplete trailing line so CSV parsing stays clean.
	if truncated {
		if idx := bytes.LastIndexByte(data, '\n'); idx >= 0 {
			data = data[:idx+1]
		}
	}

	delim := detectDelimiter(data, normFmt)
	reader := csv.NewReader(bytes.NewReader(data))
	reader.Comma = delim
	reader.LazyQuotes = true
	reader.FieldsPerRecord = -1

	header, err := reader.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return PreviewResourceOutput{
				Portal:        portal.ID,
				Fuente:        portal.BaseURL,
				RecursoID:     res.ID,
				Nombre:        name,
				Formato:       normFmt,
				Origen:        "descarga_acotada",
				URL:           strings.TrimSpace(res.URL),
				Columnas:      []string{},
				Filas:         [][]string{},
				Inicio:        start,
				Limite:        limit,
				TruncadoBytes: truncated,
				Aviso:         "El archivo está vacío.",
			}, ""
		}
		return PreviewResourceOutput{}, "no fue posible interpretar el contenido CSV/TSV del recurso"
	}

	rawCols := len(header)
	cols, colNotice := capAndSanitizeColumns(header, rawCols)

	rows := make([][]string, 0, limit)
	rowIdx := 0
	hasMore := false
	for {
		rec, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			break
		}
		if rowIdx < start {
			rowIdx++
			continue
		}
		if len(rows) >= limit {
			hasMore = true
			break
		}
		row := make([]string, len(cols))
		for i := range cols {
			if i < len(rec) {
				row[i] = sanitizeCell(rec[i])
			}
		}
		rows = append(rows, row)
		rowIdx++
	}
	if truncated {
		hasMore = true
	}

	var nextStart *int
	var aviso string
	if hasMore {
		n := start + len(rows)
		nextStart = &n
	}
	if truncated {
		aviso = "Vista previa generada a partir de los primeros 256 KiB del archivo."
	}
	if colNotice != "" {
		if aviso != "" {
			aviso = aviso + " " + colNotice
		} else {
			aviso = colNotice
		}
	}

	return PreviewResourceOutput{
		Portal:          portal.ID,
		Fuente:          portal.BaseURL,
		RecursoID:       res.ID,
		Nombre:          name,
		Formato:         normFmt,
		Origen:          "descarga_acotada",
		URL:             res.URL,
		Columnas:        cols,
		Filas:           rows,
		Inicio:          start,
		Limite:          limit,
		Mostradas:       len(rows),
		HayMas:          hasMore,
		SiguienteInicio: nextStart,
		TruncadoBytes:   truncated,
		Aviso:           aviso,
	}, ""
}

func (p *DataMXProvider) previewFromJSON(ctx context.Context, portal CKANPortal, res ckanResource, normFmt, name string, limit, start int) (PreviewResourceOutput, string) {
	data, truncated, contentType, err := p.httpClient.FetchPrefix(ctx, res.URL, previewMaxBytes)
	if err != nil {
		telemetry.CaptureUpstreamError(ctx, "preview.json", err)
		p.logger.Error("direct json preview failed", "portal", portal.ID, "resource_id", res.ID, "url", client.RedactURL(res.URL), "error", err)
		return PreviewResourceOutput{}, formatHTTPError("previsualizar el recurso JSON/GeoJSON", err)
	}
	if isIncompatibleBinaryContentType(contentType) {
		return PreviewResourceOutput{}, fmt.Sprintf("el servidor devolvió contenido binario no tabular (%s) para un recurso declarado como %s", cleanContentType(contentType), normFmt)
	}

	var parsed any
	if err := json.Unmarshal(data, &parsed); err != nil {
		if truncated {
			return PreviewResourceOutput{}, fmt.Sprintf("el archivo %s supera el límite de vista previa directa (256 KiB) y no pudo parsearse parcialmente; descárgalo en: %s", normFmt, res.URL)
		}
		return PreviewResourceOutput{}, "la respuesta del recurso no contiene JSON válido"
	}

	var records []map[string]any
	switch v := parsed.(type) {
	case []any:
		records = extractObjectSlice(v)
	case map[string]any:
		if features, ok := v["features"].([]any); ok {
			// GeoJSON FeatureCollection: flatten feature properties.
			records = make([]map[string]any, 0, len(features))
			for _, f := range features {
				fm, ok := f.(map[string]any)
				if !ok {
					continue
				}
				if props, ok := fm["properties"].(map[string]any); ok {
					records = append(records, props)
				}
			}
		} else {
			records = []map[string]any{v}
		}
	default:
		return PreviewResourceOutput{}, "el JSON del recurso no contiene un arreglo de objetos ni una colección GeoJSON previsualizable"
	}

	total := len(records)
	if start >= total {
		return PreviewResourceOutput{
			Portal:    portal.ID,
			Fuente:    portal.BaseURL,
			RecursoID: res.ID,
			Nombre:    name,
			Formato:   normFmt,
			Origen:    "descarga_acotada",
			URL:       strings.TrimSpace(res.URL),
			Columnas:  []string{},
			Filas:     [][]string{},
			Total:     &total,
			Inicio:    start,
			Limite:    limit,
			Mostradas: 0,
			HayMas:    false,
		}, ""
	}

	end := min(start+limit, total)
	slice := records[start:end]

	colSet := make(map[string]struct{})
	for _, rec := range slice {
		for k := range rec {
			colSet[k] = struct{}{}
		}
	}
	cols := make([]string, 0, len(colSet))
	for k := range colSet {
		cols = append(cols, k)
	}
	slices.Sort(cols)
	rawColCount := len(cols)
	cols, colNotice := capAndSanitizeColumns(cols, rawColCount)

	rows := make([][]string, 0, len(slice))
	for _, rec := range slice {
		row := make([]string, len(cols))
		for i, col := range cols {
			row[i] = sanitizeCell(stringifyValue(rec[col]))
		}
		rows = append(rows, row)
	}

	hasMore := end < total
	var nextStart *int
	if hasMore {
		nextStart = &end
	}

	return PreviewResourceOutput{
		Portal:          portal.ID,
		Fuente:          portal.BaseURL,
		RecursoID:       res.ID,
		Nombre:          name,
		Formato:         normFmt,
		Origen:          "descarga_acotada",
		URL:             res.URL,
		Columnas:        cols,
		Filas:           rows,
		Total:           &total,
		Inicio:          start,
		Limite:          limit,
		Mostradas:       len(rows),
		HayMas:          hasMore,
		SiguienteInicio: nextStart,
		Aviso:           colNotice,
	}, ""
}

func capAndSanitizeColumns(raw []string, total int) ([]string, string) {
	limit := min(len(raw), maxPreviewColumns)
	cols := make([]string, limit)
	for i := range limit {
		cols[i] = truncateText(cleanWhitespace(sanitizeUntrustedText(raw[i], false)), maxHeaderRunes)
	}
	var notice string
	if total > maxPreviewColumns {
		notice = fmt.Sprintf("Se mostraron %d de %d columnas.", maxPreviewColumns, total)
	}
	return cols, notice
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
	switch {
	case tabs > commas && tabs > semis:
		return '\t'
	case semis > commas:
		return ';'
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
		b, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprintf("%v", x)
		}
		return string(b)
	}
}

func renderPreviewOutput(out PreviewResourceOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Vista previa: %s\n\n", out.Nombre)
		if out.Portal != "" {
			fmt.Fprintf(&b, "- **Portal:** `%s` (%s)\n", out.Portal, out.Fuente)
		}
		fmt.Fprintf(&b, "- **Recurso ID:** `%s`\n", out.RecursoID)
		if out.Formato != "" {
			fmt.Fprintf(&b, "- **Formato:** %s\n", out.Formato)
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
			fmt.Fprintf(&b, "- **Aviso:** %s\n", out.Aviso)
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
