package tools

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/format"
	"github.com/open-mexico/mcp-mexico/internal/telemetry"
)

const (
	defaultSummarySampleRows = 200
	minSummarySampleRows     = 10
	maxSummarySampleRows     = 500
	maxTopFrequentValues     = 5
)

// SummarizeResourceInput defines parameters for resumir_recurso.
type SummarizeResourceInput struct {
	RecursoID       string   `json:"recurso_id" jsonschema:"UUID o identificador global 'portal:recurso_id' del recurso tabular obtenido mediante obtener_conjunto_datos."`
	Portal          string   `json:"portal,omitempty" jsonschema:"Identificador opcional del portal de datos abiertos (auto-resuelto si se omite)."`
	Campos          []string `json:"campos,omitempty" jsonschema:"Subconjunto opcional de columnas a perfilar (por defecto hasta las primeras 50 columnas)."`
	MaxFilasMuestra *int     `json:"max_filas_muestra,omitempty" jsonschema:"Número máximo de filas de muestra a analizar para estadísticas (default 200, entre 10 y 500)."`
	Formato         string   `json:"formato,omitempty" jsonschema:"Formato de salida: toon (compacto, por defecto), json o markdown."`
}

// ValueFrequency holds one frequent categorical/text value and its count in the profiled sample.
type ValueFrequency struct {
	Valor  string `json:"valor"`
	Conteo int    `json:"conteo"`
}

// ColumnProfile summarizes the inferred type, completeness, range, and top values of one column.
type ColumnProfile struct {
	Columna           string           `json:"columna"`
	Tipo              string           `json:"tipo"`
	NoNulos           int              `json:"no_nulos"`
	Nulos             int              `json:"nulos"`
	UnicosMuestra     int              `json:"unicos_muestra"`
	Minimo            string           `json:"minimo,omitempty"`
	Maximo            string           `json:"maximo,omitempty"`
	Promedio          string           `json:"promedio,omitempty"`
	ValoresFrecuentes []ValueFrequency `json:"valores_frecuentes,omitempty"`
}

// SummarizeResourceOutput reports structural and statistical metadata across a tabular resource.
type SummarizeResourceOutput struct {
	Portal             string          `json:"portal"`
	Fuente             string          `json:"fuente"`
	RecursoID          string          `json:"recurso_id"`
	Nombre             string          `json:"nombre"`
	Formato            string          `json:"formato"`
	Origen             string          `json:"origen"`
	URL                string          `json:"url"`
	TotalFilas         *int            `json:"total_filas,omitempty"`
	FilasAnalizadas    int             `json:"filas_analizadas"`
	TotalColumnas      int             `json:"total_columnas"`
	ColumnasPerfiladas int             `json:"columnas_perfiladas"`
	TruncadoBytes      bool            `json:"truncado_por_bytes,omitempty"`
	Perfiles           []ColumnProfile `json:"perfiles"`
	Aviso              string          `json:"aviso,omitempty"`
}

func buildSummarizeResourceSchema(defaultFmt format.Format, portals []CKANPortal) (*jsonschema.Schema, error) {
	schema, err := buildSchemaWithFormatEnum[SummarizeResourceInput](defaultFmt)
	if err != nil {
		return nil, err
	}
	setPortalEnum(schema, portals)
	setIntConstraints(schema, "max_filas_muestra", floatPtr(minSummarySampleRows), floatPtr(maxSummarySampleRows), defaultSummarySampleRows)
	if prop, ok := schema.Properties["recurso_id"]; ok {
		prop.MaxLength = intPtr(maxScopedResourceRunes)
		prop.Pattern = scopedResourceSchemaPattern
	}
	return schema, nil
}

func (p *DataMXProvider) handleSummarizeResource(ctx context.Context, args SummarizeResourceInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(args.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}

	sampleLimit := defaultSummarySampleRows
	if args.MaxFilasMuestra != nil {
		sampleLimit = *args.MaxFilasMuestra
		if sampleLimit < minSummarySampleRows || sampleLimit > maxSummarySampleRows {
			return toolError(fmt.Sprintf("el parámetro max_filas_muestra debe estar entre %d y %d (recibido: %d)", minSummarySampleRows, maxSummarySampleRows, sampleLimit))
		}
	}

	fields, dsSafeFields, err := validateRequestedFields(args.Campos)
	if err != nil {
		return toolError(err.Error())
	}

	resolvedPortal, res, errMsg := p.resolveResourceMetadata(ctx, args.RecursoID, args.Portal)
	if errMsg != "" {
		return toolError(errMsg)
	}

	normFmt := normalizeResourceFormat(res.Format)
	name := truncateText(sanitizeUntrustedText(firstNonEmpty(res.Name, normFmt, res.ID), false), maxTitleRunes)

	// Step 1: Try DataStore sample when available.
	var dsFields []string
	if dsSafeFields {
		dsFields = fields
	}
	page, usedDS, dsErr := p.adapterFor(resolvedPortal).QueryDatastore(ctx, resolvedPortal, res, datastoreQuery{
		Fields: dsFields,
		Limit:  sampleLimit,
		Offset: 0,
	})
	if usedDS {
		if dsErr == nil {
			rawCols := page.RawColumns
			rows := make([][]string, 0, len(page.Records))
			for _, rec := range page.Records {
				row := make([]string, len(rawCols))
				for i, k := range rawCols {
					row[i] = stringifyValue(rec[k])
				}
				rows = append(rows, row)
			}
			total := page.Total
			out, profileErr := buildResourceSummary(resolvedPortal, res, normFmt, name, "datastore", rawCols, rows, &total, false, fields, page.Notices)
			if profileErr != "" {
				return toolError(profileErr)
			}
			rendered, err := renderSummaryOutput(out, outFmt)
			if err != nil {
				return toolError("error interno formateando el resumen del recurso")
			}
			return structuredTextResult(rendered, out)
		}
		if res.URL == "" || !isDirectTabularFormat(normFmt) {
			var apiErr *portalAPIError
			if errors.As(dsErr, &apiErr) {
				return toolError(fmt.Sprintf("el DataStore de %s respondió con error: %s", resolvedPortal.ID, apiErr.message))
			}
			telemetry.CapturePortalUpstreamError(ctx, resolvedPortal.platform()+".datastore_summary", resolvedPortal.ID, dsErr)
			p.logger.Error("datastore summary failed", "portal", resolvedPortal.ID, "resource_id", res.ID, "error", dsErr)
			return toolError(formatHTTPError("consultar el DataStore de "+resolvedPortal.ID, dsErr))
		}
		p.logger.Warn("datastore summary unavailable; falling back to direct file summary", "portal", resolvedPortal.ID, "resource_id", res.ID, "error", dsErr)
	}

	// Step 2: Direct file profiling (CSV, TSV, JSON, GeoJSON, XLSX, ZIP).
	if res.URL == "" {
		return toolError(fmt.Sprintf("el recurso %q no tiene DataStore activo ni URL HTTP/HTTPS válida de descarga", res.ID))
	}
	if !isDirectTabularFormat(normFmt) {
		if normFmt == "" {
			normFmt = "desconocido"
		}
		return toolError(fmt.Sprintf("el recurso %q (formato %s) no tiene DataStore activo ni soporta perfilado tabular directo; descárgalo en: %s", name, normFmt, res.URL))
	}

	parsed, parseErrMsg := p.fetchAndParseTabularFile(ctx, resolvedPortal, res, normFmt, sampleLimit)
	if parseErrMsg != "" {
		return toolError(parseErrMsg)
	}

	out, profileErr := buildResourceSummary(resolvedPortal, res, normFmt, name, "descarga_acotada", parsed.RawColumns, parsed.Rows, parsed.TotalKnown, parsed.TruncatedFile, fields, parsed.Notices)
	if profileErr != "" {
		return toolError(profileErr)
	}
	rendered, err := renderSummaryOutput(out, outFmt)
	if err != nil {
		return toolError("error interno formateando el resumen del recurso")
	}
	return structuredTextResult(rendered, out)
}

func buildResourceSummary(
	portal CKANPortal,
	res ckanResource,
	normFmt, name, origin string,
	rawCols []string,
	rows [][]string,
	totalKnown *int,
	truncatedBytes bool,
	requestedFields []string,
	baseNotices []string,
) (SummarizeResourceOutput, string) {
	notices := make([]string, 0, len(baseNotices)+2)
	notices = append(notices, baseNotices...)

	totalCols := len(rawCols)
	if totalCols == 0 {
		return SummarizeResourceOutput{
			Portal:        portal.ID,
			Fuente:        portal.BaseURL,
			RecursoID:     res.ID,
			Nombre:        name,
			Formato:       normFmt,
			Origen:        origin,
			URL:           res.URL,
			TotalFilas:    totalKnown,
			TruncadoBytes: truncatedBytes,
			Perfiles:      []ColumnProfile{},
			Aviso:         strings.Join(notices, " "),
		}, ""
	}

	_, allDisplayCols, _ := capAndSanitizeColumnPairs(rawCols, len(rawCols))
	indices := make([]int, 0, min(totalCols, maxPreviewColumns))
	if len(requestedFields) > 0 {
		availableHint := strings.Join(allDisplayCols[:min(len(allDisplayCols), 15)], ", ")
		for _, f := range requestedFields {
			idx, ok := resolveColumnIndex(rawCols, allDisplayCols, f)
			if !ok {
				return SummarizeResourceOutput{}, fmt.Sprintf("la columna %q indicada en campos no existe en el recurso (columnas disponibles: %s)", sanitizeUntrustedText(f, false), availableHint)
			}
			indices = append(indices, idx)
		}
	} else {
		capN := min(totalCols, maxPreviewColumns)
		for i := range capN {
			indices = append(indices, i)
		}
		if totalCols > maxPreviewColumns {
			notices = append(notices, fmt.Sprintf("Se perfilaron %d de %d columnas.", maxPreviewColumns, totalCols))
		}
	}

	selectedRaw := make([]string, len(indices))
	for i, idx := range indices {
		selectedRaw[i] = rawCols[idx]
	}
	_, displayCols, _ := capAndSanitizeColumnPairs(selectedRaw, len(selectedRaw))

	profiles := make([]ColumnProfile, len(indices))
	for i, colIdx := range indices {
		profiles[i] = profileSingleColumn(displayCols[i], rows, colIdx)
	}

	if totalKnown != nil && len(rows) < *totalKnown {
		notices = append(notices, fmt.Sprintf("Estadísticas calculadas sobre una muestra de %d de %d filas.", len(rows), *totalKnown))
	}

	return SummarizeResourceOutput{
		Portal:             portal.ID,
		Fuente:             portal.BaseURL,
		RecursoID:          res.ID,
		Nombre:             name,
		Formato:            normFmt,
		Origen:             origin,
		URL:                res.URL,
		TotalFilas:         totalKnown,
		FilasAnalizadas:    len(rows),
		TotalColumnas:      totalCols,
		ColumnasPerfiladas: len(profiles),
		TruncadoBytes:      truncatedBytes,
		Perfiles:           profiles,
		Aviso:              strings.Join(notices, " "),
	}, ""
}

func profileSingleColumn(colName string, rows [][]string, colIdx int) ColumnProfile {
	var (
		nonNull   int
		nullCount int
		numCount  int
		dateCount int
		boolCount int
		minNum    float64
		maxNum    float64
		sumNum    float64
		minDate   string
		maxDate   string
	)
	freq := make(map[string]int)

	for _, r := range rows {
		var raw string
		if colIdx < len(r) {
			raw = strings.TrimSpace(r[colIdx])
		}
		if raw == "" || strings.EqualFold(raw, "null") || strings.EqualFold(raw, "na") || strings.EqualFold(raw, "n/a") {
			nullCount++
			continue
		}
		clean := sanitizeCell(raw)
		if clean == "" {
			nullCount++
			continue
		}
		nonNull++
		freq[clean]++

		if num, err := parseFlexibleFloat(clean); err == nil && !math.IsNaN(num) && !math.IsInf(num, 0) {
			if numCount == 0 || num < minNum {
				minNum = num
			}
			if numCount == 0 || num > maxNum {
				maxNum = num
			}
			sumNum += num
			numCount++
			continue
		}
		lower := strings.ToLower(clean)
		if lower == "true" || lower == "false" || lower == "sí" || lower == "si" || lower == "no" {
			boolCount++
			continue
		}
		if d := extractISODateCandidate(clean); d != "" {
			if dateCount == 0 || d < minDate {
				minDate = d
			}
			if dateCount == 0 || d > maxDate {
				maxDate = d
			}
			dateCount++
		}
	}

	prof := ColumnProfile{
		Columna:       colName,
		Tipo:          "vacio",
		NoNulos:       nonNull,
		Nulos:         nullCount,
		UnicosMuestra: len(freq),
	}
	if nonNull == 0 {
		return prof
	}

	switch {
	case numCount == nonNull:
		prof.Tipo = "numero"
		prof.Minimo = formatStatNumber(minNum)
		prof.Maximo = formatStatNumber(maxNum)
		prof.Promedio = formatStatNumber(sumNum / float64(numCount))
	case dateCount == nonNull:
		prof.Tipo = "fecha"
		prof.Minimo = minDate
		prof.Maximo = maxDate
	case boolCount == nonNull:
		prof.Tipo = "booleano"
	default:
		prof.Tipo = "texto"
	}

	top := make([]ValueFrequency, 0, len(freq))
	for val, count := range freq {
		top = append(top, ValueFrequency{Valor: truncateText(val, 60), Conteo: count})
	}
	slices.SortFunc(top, func(a, b ValueFrequency) int {
		if a.Conteo != b.Conteo {
			return b.Conteo - a.Conteo
		}
		return strings.Compare(a.Valor, b.Valor)
	})
	if len(top) > maxTopFrequentValues {
		top = top[:maxTopFrequentValues]
	}
	prof.ValoresFrecuentes = top
	return prof
}

func extractISODateCandidate(s string) string {
	if len(s) >= 10 && isoDateRx.MatchString(s[:10]) {
		return s[:10]
	}
	if m := drupalDateRegex.FindStringSubmatch(s); len(m) == 4 {
		cand := m[3] + "-" + m[1] + "-" + m[2]
		if isoDateRx.MatchString(cand) {
			return cand
		}
	}
	return ""
}

func formatStatNumber(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(math.Round(v*10000)/10000, 'f', -1, 64)
}

func formatTopFrequencies(items []ValueFrequency) string {
	if len(items) == 0 {
		return ""
	}
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, fmt.Sprintf("%s (%d)", it.Valor, it.Conteo))
	}
	return strings.Join(parts, "; ")
}

func renderSummaryOutput(out SummarizeResourceOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Resumen de recurso: %s\n\n", format.EscapeMarkdownText(out.Nombre, false))
		fmt.Fprintf(&b, "- **Portal:** `%s` (%s)\n", out.Portal, out.Fuente)
		fmt.Fprintf(&b, "- **Recurso ID:** `%s`\n", out.RecursoID)
		if out.Formato != "" {
			fmt.Fprintf(&b, "- **Formato:** %s\n", format.EscapeMarkdownText(out.Formato, false))
		}
		fmt.Fprintf(&b, "- **Origen:** %s\n", out.Origen)
		if out.TotalFilas != nil {
			fmt.Fprintf(&b, "- **Total de filas:** %d\n", *out.TotalFilas)
		}
		fmt.Fprintf(&b, "- **Filas analizadas:** %d\n", out.FilasAnalizadas)
		fmt.Fprintf(&b, "- **Columnas perfiladas:** %d de %d\n", out.ColumnasPerfiladas, out.TotalColumnas)
		if out.Aviso != "" {
			fmt.Fprintf(&b, "- **Aviso:** %s\n", format.EscapeMarkdownText(out.Aviso, false))
		}
		b.WriteByte('\n')

		if len(out.Perfiles) == 0 {
			b.WriteString("El recurso no contiene columnas tabulares para perfilar.\n")
			return strings.TrimSpace(b.String()), nil
		}
		headers := []string{"Columna", "Tipo", "No nulos", "Nulos", "Únicos", "Mínimo", "Máximo", "Promedio", "Valores frecuentes"}
		rows := make([][]string, 0, len(out.Perfiles))
		for _, pr := range out.Perfiles {
			rows = append(rows, []string{
				pr.Columna,
				pr.Tipo,
				strconv.Itoa(pr.NoNulos),
				strconv.Itoa(pr.Nulos),
				strconv.Itoa(pr.UnicosMuestra),
				pr.Minimo,
				pr.Maximo,
				pr.Promedio,
				formatTopFrequencies(pr.ValoresFrecuentes),
			})
		}
		format.WriteMarkdownTable(&b, headers, rows)
		return strings.TrimSpace(b.String()), nil
	default:
		var w format.TOONWriter
		w.WriteField("portal", out.Portal)
		w.WriteField("fuente", out.Fuente)
		w.WriteField("recurso_id", out.RecursoID)
		w.WriteField("nombre", out.Nombre)
		w.WriteOptionalField("formato", out.Formato)
		w.WriteField("origen", out.Origen)
		w.WriteOptionalField("url", out.URL)
		if out.TotalFilas != nil {
			w.WriteInt("total_filas", *out.TotalFilas)
		}
		w.WriteInt("filas_analizadas", out.FilasAnalizadas)
		w.WriteInt("total_columnas", out.TotalColumnas)
		w.WriteInt("columnas_perfiladas", out.ColumnasPerfiladas)
		if out.TruncadoBytes {
			w.WriteBool("truncado_por_bytes", true)
		}
		w.WriteOptionalField("aviso", out.Aviso)

		headers := []string{"columna", "tipo", "no_nulos", "nulos", "unicos_muestra", "minimo", "maximo", "promedio", "valores_frecuentes"}
		rows := make([][]string, 0, len(out.Perfiles))
		for _, pr := range out.Perfiles {
			rows = append(rows, []string{
				pr.Columna,
				pr.Tipo,
				strconv.Itoa(pr.NoNulos),
				strconv.Itoa(pr.Nulos),
				strconv.Itoa(pr.UnicosMuestra),
				pr.Minimo,
				pr.Maximo,
				pr.Promedio,
				formatTopFrequencies(pr.ValoresFrecuentes),
			})
		}
		w.WriteTable("perfiles", headers, rows)
		return w.String(), nil
	}
}
