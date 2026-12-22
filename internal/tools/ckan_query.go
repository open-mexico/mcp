package tools

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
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
	defaultQueryRowsLimit = 20
	maxQueryRowsLimit     = 100
	maxFilterPairs        = 10
	maxFilterValueRunes   = 200
)

// safeDatastoreColumnRx ensures column identifiers passed to upstream DataStore SQL-backed
// parameters (fields, sort, filters keys) never contain quotes, parentheses, semicolons, or comments.
var safeDatastoreColumnRx = regexp.MustCompile(`^[A-Za-z0-9À-ÖØ-öø-ÿ_][A-Za-z0-9À-ÖØ-öø-ÿ._ -]{0,127}$`)

// QueryResourceInput defines parameters for consultar_datos.
type QueryResourceInput struct {
	RecursoID string            `json:"recurso_id" jsonschema:"UUID o identificador global 'portal:recurso_id' del recurso tabular obtenido mediante obtener_conjunto_datos."`
	Portal    string            `json:"portal,omitempty" jsonschema:"Identificador opcional del portal de datos abiertos (auto-resuelto si se omite)."`
	Filtros   map[string]string `json:"filtros,omitempty" jsonschema:"Mapa opcional de filtros exactos por columna (máx. 10 pares {columna: valor}, ej. {\"entidad\":\"Jalisco\",\"anio\":\"2024\"})."`
	Consulta  string            `json:"consulta,omitempty" jsonschema:"Filtro de texto libre opcional sobre las filas (máx. 200 caracteres)."`
	Campos    []string          `json:"campos,omitempty" jsonschema:"Lista opcional de nombres de columnas a proyectar para reducir el consumo de tokens."`
	Orden     string            `json:"orden,omitempty" jsonschema:"Ordenamiento opcional por una columna: '<columna> asc' o '<columna> desc'."`
	Distintos bool              `json:"distintos,omitempty" jsonschema:"Si es true, elimina filas duplicadas (útil junto con campos para listar categorías o entidades únicas)."`
	Limite    *int              `json:"limite,omitempty" jsonschema:"Número máximo de filas a devolver (default 20, entre 1 y 100)."`
	Inicio    *int              `json:"inicio,omitempty" jsonschema:"Desplazamiento inicial de filas para paginación (default 0, entre 0 y 10000)."`
	Formato   string            `json:"formato,omitempty" jsonschema:"Formato de salida: toon (compacto, por defecto), json o markdown."`
}

// QueryResourceOutput holds filtered, projected, and sorted rows from a tabular resource.
type QueryResourceOutput struct {
	Portal           string            `json:"portal"`
	Fuente           string            `json:"fuente"`
	RecursoID        string            `json:"recurso_id"`
	Nombre           string            `json:"nombre"`
	Formato          string            `json:"formato"`
	Origen           string            `json:"origen"`
	URL              string            `json:"url"`
	FiltrosAplicados map[string]string `json:"filtros_aplicados,omitempty"`
	Columnas         []string          `json:"columnas"`
	Filas            [][]string        `json:"filas"`
	Total            *int              `json:"total,omitempty"`
	Inicio           int               `json:"inicio"`
	Limite           int               `json:"limite"`
	Mostradas        int               `json:"mostradas"`
	HayMas           bool              `json:"hay_mas"`
	SiguienteInicio  *int              `json:"siguiente_inicio,omitempty"`
	TruncadoBytes    bool              `json:"truncado_por_bytes,omitempty"`
	Aviso            string            `json:"aviso,omitempty"`
}

func buildQueryResourceSchema(defaultFmt format.Format, portals []CKANPortal) (*jsonschema.Schema, error) {
	schema, err := buildSchemaWithFormatEnum[QueryResourceInput](defaultFmt)
	if err != nil {
		return nil, err
	}
	setPortalEnum(schema, portals)
	setIntConstraints(schema, "limite", floatPtr(1), floatPtr(maxQueryRowsLimit), defaultQueryRowsLimit)
	setIntConstraints(schema, "inicio", floatPtr(0), floatPtr(maxPaginationStart), 0)
	if prop, ok := schema.Properties["recurso_id"]; ok {
		prop.MaxLength = intPtr(maxScopedResourceRunes)
		prop.Pattern = scopedResourceSchemaPattern
	}
	if prop, ok := schema.Properties["consulta"]; ok {
		prop.MaxLength = intPtr(maxPreviewQueryRunes)
	}
	if prop, ok := schema.Properties["orden"]; ok {
		prop.MaxLength = intPtr(maxSortRunes)
	}
	return schema, nil
}

func (p *DataMXProvider) handleQueryResource(ctx context.Context, args QueryResourceInput) *mcp.CallToolResult {
	outFmt, err := format.Parse(args.Formato, p.defaultFormat)
	if err != nil {
		return toolError(err.Error())
	}

	limit := defaultQueryRowsLimit
	if args.Limite != nil {
		limit = *args.Limite
		if limit < 1 || limit > maxQueryRowsLimit {
			return toolError(fmt.Sprintf("el parámetro limite debe estar entre 1 y %d (recibido: %d)", maxQueryRowsLimit, limit))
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

	filters, dsSafeFilters, err := validateQueryFilters(args.Filtros)
	if err != nil {
		return toolError(err.Error())
	}

	fields, dsSafeFields, err := validateRequestedFields(args.Campos)
	if err != nil {
		return toolError(err.Error())
	}

	sortCol, sortDesc, dsSafeSort, err := validateColumnSort(args.Orden)
	if err != nil {
		return toolError(err.Error())
	}

	resolvedPortal, res, errMsg := p.resolveResourceMetadata(ctx, args.RecursoID, args.Portal)
	if errMsg != "" {
		return toolError(errMsg)
	}

	normFmt := normalizeResourceFormat(res.Format)
	name := truncateText(sanitizeUntrustedText(firstNonEmpty(res.Name, normFmt, res.ID), false), maxTitleRunes)

	// Step 1: Use portal DataStore when active AND all column identifiers are safe for upstream query parameters.
	if dsSafeFilters && dsSafeFields && dsSafeSort {
		dsSortExpr := ""
		if sortCol != "" {
			if sortDesc {
				dsSortExpr = sortCol + " desc"
			} else {
				dsSortExpr = sortCol + " asc"
			}
		}
		page, usedDS, dsErr := p.adapterFor(resolvedPortal).QueryDatastore(ctx, resolvedPortal, res, datastoreQuery{
			Filters:  filters,
			Fields:   fields,
			Query:    q,
			SortExpr: dsSortExpr,
			Distinct: args.Distintos,
			Limit:    limit,
			Offset:   start,
		})
		if usedDS {
			if dsErr == nil {
				out := buildDatastoreQueryOutput(resolvedPortal, res, normFmt, name, limit, start, filters, args.Distintos, page)
				rendered, err := renderQueryOutput(out, outFmt)
				if err != nil {
					return toolError("error interno formateando los resultados de la consulta")
				}
				return structuredTextResult(rendered, out)
			}
			// Do not silently mask an explicit column/filter syntax error when the user asked for filters/fields/sort on an active DataStore without fallback URL.
			var apiErr *portalAPIError
			if errors.As(dsErr, &apiErr) && (len(filters) > 0 || len(fields) > 0 || sortCol != "" || res.URL == "" || !isDirectTabularFormat(normFmt)) {
				return toolError(fmt.Sprintf("el DataStore de %s rechazó la consulta: %s", resolvedPortal.ID, apiErr.message))
			}
			if res.URL == "" || !isDirectTabularFormat(normFmt) {
				telemetry.CapturePortalUpstreamError(ctx, resolvedPortal.platform()+".datastore_query", resolvedPortal.ID, dsErr)
				p.logger.Error("datastore query failed", "portal", resolvedPortal.ID, "resource_id", res.ID, "error", dsErr)
				return toolError(formatHTTPError("consultar el DataStore de "+resolvedPortal.ID, dsErr))
			}
			p.logger.Warn("datastore query failed; falling back to direct file query", "portal", resolvedPortal.ID, "resource_id", res.ID, "error", dsErr)
		}
	}

	// Step 2: Direct file tabular query engine (CSV, TSV, JSON, GeoJSON, XLSX, ZIP).
	if res.URL == "" {
		return toolError(fmt.Sprintf("el recurso %q no tiene DataStore activo ni URL HTTP/HTTPS válida de descarga", res.ID))
	}
	if !isDirectTabularFormat(normFmt) {
		if normFmt == "" {
			normFmt = "desconocido"
		}
		return toolError(fmt.Sprintf("el recurso %q (formato %s) no tiene DataStore activo ni soporta consulta tabular directa; descárgalo en: %s", name, normFmt, res.URL))
	}

	parsed, parseErrMsg := p.fetchAndParseTabularFile(ctx, resolvedPortal, res, normFmt, maxDirectTabularScanRows)
	if parseErrMsg != "" {
		return toolError(parseErrMsg)
	}

	out, evalErr := evaluateDirectTabularQuery(resolvedPortal, res, normFmt, name, parsed, filters, q, fields, sortCol, sortDesc, args.Distintos, limit, start)
	if evalErr != "" {
		return toolError(evalErr)
	}

	rendered, err := renderQueryOutput(out, outFmt)
	if err != nil {
		return toolError("error interno formateando los resultados de la consulta")
	}
	return structuredTextResult(rendered, out)
}

func validateQueryFilters(raw map[string]string) (cleaned map[string]string, dsSafe bool, err error) {
	if len(raw) == 0 {
		return nil, true, nil
	}
	if len(raw) > maxFilterPairs {
		return nil, false, fmt.Errorf("el parámetro filtros admite como máximo %d columnas", maxFilterPairs)
	}
	cleaned = make(map[string]string, len(raw))
	dsSafe = true
	for k, v := range raw {
		col := strings.TrimSpace(k)
		if col == "" || utf8.RuneCountInString(col) > maxFilterRunes {
			return nil, false, fmt.Errorf("nombre de columna inválido en filtros: %q", k)
		}
		for _, r := range col {
			if unicode.IsControl(r) {
				return nil, false, errors.New("nombre de columna en filtros contiene caracteres de control")
			}
		}
		if !safeDatastoreColumnRx.MatchString(col) || strings.Contains(col, "--") {
			dsSafe = false
		}
		val := strings.TrimSpace(v)
		if utf8.RuneCountInString(val) > maxFilterValueRunes {
			return nil, false, fmt.Errorf("el valor del filtro para %q excede %d caracteres", col, maxFilterValueRunes)
		}
		for _, r := range val {
			if unicode.IsControl(r) && r != ' ' {
				return nil, false, fmt.Errorf("el valor del filtro para %q contiene caracteres de control", col)
			}
		}
		cleaned[col] = val
	}
	return cleaned, dsSafe, nil
}

func validateRequestedFields(raw []string) ([]string, bool, error) {
	if len(raw) == 0 {
		return nil, true, nil
	}
	if len(raw) > maxPreviewColumns {
		return nil, false, fmt.Errorf("el parámetro campos admite como máximo %d columnas", maxPreviewColumns)
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	dsSafe := true
	for _, f := range raw {
		col := strings.TrimSpace(f)
		if col == "" {
			continue
		}
		if utf8.RuneCountInString(col) > maxFilterRunes {
			return nil, false, fmt.Errorf("el nombre de columna %q en campos excede %d caracteres", col, maxFilterRunes)
		}
		for _, r := range col {
			if unicode.IsControl(r) {
				return nil, false, errors.New("el parámetro campos contiene caracteres de control")
			}
		}
		if !safeDatastoreColumnRx.MatchString(col) || strings.Contains(col, "--") {
			dsSafe = false
		}
		if _, dup := seen[col]; dup {
			continue
		}
		seen[col] = struct{}{}
		out = append(out, col)
	}
	return out, dsSafe, nil
}

func validateColumnSort(raw string) (col string, desc bool, dsSafe bool, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false, true, nil
	}
	if utf8.RuneCountInString(trimmed) > maxSortRunes {
		return "", false, false, fmt.Errorf("el parámetro orden excede el máximo de %d caracteres", maxSortRunes)
	}
	if strings.Contains(trimmed, ",") {
		return "", false, false, errors.New("consultar_datos admite ordenar por una sola columna ('<columna> asc' o '<columna> desc')")
	}
	dir := "asc"
	colPart := trimmed
	if lastSpace := strings.LastIndexAny(trimmed, " \t"); lastSpace > 0 {
		suffix := strings.ToLower(strings.TrimSpace(trimmed[lastSpace+1:]))
		if suffix == "asc" || suffix == "desc" {
			dir = suffix
			colPart = strings.TrimSpace(trimmed[:lastSpace])
		}
	}
	if colPart == "" || utf8.RuneCountInString(colPart) > maxFilterRunes {
		return "", false, false, fmt.Errorf("columna de orden inválida %q", raw)
	}
	for _, r := range colPart {
		if unicode.IsControl(r) {
			return "", false, false, errors.New("el parámetro orden contiene caracteres de control")
		}
	}
	safe := safeDatastoreColumnRx.MatchString(colPart) && !strings.Contains(colPart, "--")
	return colPart, dir == "desc", safe, nil
}

func buildDatastoreQueryOutput(
	portal CKANPortal,
	res ckanResource,
	normFmt, name string,
	limit, start int,
	filters map[string]string,
	distinct bool,
	page datastorePage,
) QueryResourceOutput {
	rawKeys, displayCols, colNotice := capAndSanitizeColumnPairs(page.RawColumns, len(page.RawColumns))
	rows := make([][]string, 0, len(page.Records))
	seenRows := make(map[string]struct{})

	for _, rec := range page.Records {
		row := make([]string, len(rawKeys))
		for i, rawKey := range rawKeys {
			row[i] = sanitizeCell(stringifyValue(rec[rawKey]))
		}
		if distinct {
			sig := strings.Join(row, "\x00")
			if _, dup := seenRows[sig]; dup {
				continue
			}
			seenRows[sig] = struct{}{}
		}
		rows = append(rows, row)
	}

	total := page.Total
	shown := len(rows)
	hasMore := start+len(page.Records) < total && len(page.Records) > 0
	var nextStart *int
	if hasMore {
		n := start + len(page.Records)
		nextStart = &n
	}

	notices := make([]string, 0, len(page.Notices)+1)
	if colNotice != "" {
		notices = append(notices, colNotice)
	}
	notices = append(notices, page.Notices...)

	return QueryResourceOutput{
		Portal:           portal.ID,
		Fuente:           portal.BaseURL,
		RecursoID:        res.ID,
		Nombre:           name,
		Formato:          normFmt,
		Origen:           "datastore",
		URL:              res.URL,
		FiltrosAplicados: filters,
		Columnas:         displayCols,
		Filas:            rows,
		Total:            &total,
		Inicio:           start,
		Limite:           limit,
		Mostradas:        shown,
		HayMas:           hasMore,
		SiguienteInicio:  nextStart,
		Aviso:            strings.Join(notices, " "),
	}
}

func resolveColumnIndex(rawCols, displayCols []string, target string) (int, bool) {
	targetTrim := strings.TrimSpace(target)
	targetFold := foldSearchText(targetTrim)
	for i, c := range rawCols {
		if strings.EqualFold(strings.TrimSpace(c), targetTrim) {
			return i, true
		}
	}
	for i, c := range displayCols {
		if strings.EqualFold(strings.TrimSpace(c), targetTrim) {
			return i, true
		}
	}
	for i, c := range rawCols {
		if foldSearchText(c) == targetFold {
			return i, true
		}
	}
	for i, c := range displayCols {
		if foldSearchText(c) == targetFold {
			return i, true
		}
	}
	return -1, false
}

func evaluateDirectTabularQuery(
	portal CKANPortal,
	res ckanResource,
	normFmt, name string,
	parsed tabularFileData,
	filters map[string]string,
	query string,
	fields []string,
	sortCol string,
	sortDesc bool,
	distinct bool,
	limit, start int,
) (QueryResourceOutput, string) {
	notices := make([]string, 0, len(parsed.Notices)+3)
	notices = append(notices, parsed.Notices...)
	if parsed.HasMoreInScan && !parsed.TruncatedFile {
		notices = append(notices, fmt.Sprintf("Consulta evaluada sobre las primeras %d filas del archivo.", maxDirectTabularScanRows))
	}

	if len(parsed.RawColumns) == 0 {
		return QueryResourceOutput{
			Portal:        portal.ID,
			Fuente:        portal.BaseURL,
			RecursoID:     res.ID,
			Nombre:        name,
			Formato:       normFmt,
			Origen:        "descarga_acotada",
			URL:           res.URL,
			Columnas:      []string{},
			Filas:         [][]string{},
			Inicio:        start,
			Limite:        limit,
			TruncadoBytes: parsed.TruncatedFile,
			Aviso:         strings.Join(notices, " "),
		}, ""
	}

	_, allDisplayCols, _ := capAndSanitizeColumnPairs(parsed.RawColumns, len(parsed.RawColumns))
	availableHint := strings.Join(allDisplayCols[:min(len(allDisplayCols), 15)], ", ")

	// Resolve column equality filters.
	type colFilter struct {
		idx     int
		wantStr string
		wantNum float64
		hasNum  bool
	}
	resolvedFilters := make([]colFilter, 0, len(filters))
	for k, v := range filters {
		idx, ok := resolveColumnIndex(parsed.RawColumns, allDisplayCols, k)
		if !ok {
			return QueryResourceOutput{}, fmt.Sprintf("la columna %q indicada en filtros no existe en el recurso (columnas disponibles: %s)", sanitizeUntrustedText(k, false), availableHint)
		}
		num, numErr := parseFlexibleFloat(v)
		resolvedFilters = append(resolvedFilters, colFilter{
			idx:     idx,
			wantStr: foldSearchText(v),
			wantNum: num,
			hasNum:  numErr == nil,
		})
	}

	// Resolve sort column.
	sortIdx := -1
	if sortCol != "" {
		idx, ok := resolveColumnIndex(parsed.RawColumns, allDisplayCols, sortCol)
		if !ok {
			return QueryResourceOutput{}, fmt.Sprintf("la columna %q indicada en orden no existe en el recurso (columnas disponibles: %s)", sanitizeUntrustedText(sortCol, false), availableHint)
		}
		sortIdx = idx
	}

	// Resolve projected output columns.
	projIndices := make([]int, 0, min(len(parsed.RawColumns), maxPreviewColumns))
	var colNotice string
	if len(fields) > 0 {
		for _, f := range fields {
			idx, ok := resolveColumnIndex(parsed.RawColumns, allDisplayCols, f)
			if !ok {
				return QueryResourceOutput{}, fmt.Sprintf("la columna %q indicada en campos no existe en el recurso (columnas disponibles: %s)", sanitizeUntrustedText(f, false), availableHint)
			}
			projIndices = append(projIndices, idx)
		}
	} else {
		capCols := min(len(parsed.RawColumns), maxPreviewColumns)
		for i := range capCols {
			projIndices = append(projIndices, i)
		}
		if len(parsed.RawColumns) > maxPreviewColumns {
			colNotice = fmt.Sprintf("Se mostraron %d de %d columnas.", maxPreviewColumns, len(parsed.RawColumns))
		}
	}
	if colNotice != "" {
		notices = append(notices, colNotice)
	}

	selectedRawCols := make([]string, len(projIndices))
	for i, idx := range projIndices {
		selectedRawCols[i] = parsed.RawColumns[idx]
	}
	_, displayCols, _ := capAndSanitizeColumnPairs(selectedRawCols, len(selectedRawCols))

	queryNeedle := foldSearchText(query)
	matched := make([][]string, 0, len(parsed.Rows))
	for _, rawRow := range parsed.Rows {
		ok := true
		for _, cf := range resolvedFilters {
			var cell string
			if cf.idx < len(rawRow) {
				cell = strings.TrimSpace(rawRow[cf.idx])
			}
			if foldSearchText(cell) == cf.wantStr {
				continue
			}
			if cf.hasNum {
				if cellNum, err := parseFlexibleFloat(cell); err == nil && cellNum == cf.wantNum {
					continue
				}
			}
			ok = false
			break
		}
		if !ok {
			continue
		}
		if queryNeedle != "" {
			foundText := false
			for _, cell := range rawRow {
				if strings.Contains(foldSearchText(cell), queryNeedle) {
					foundText = true
					break
				}
			}
			if !foundText {
				continue
			}
		}
		matched = append(matched, rawRow)
	}

	if sortIdx >= 0 && len(matched) > 1 {
		slices.SortStableFunc(matched, func(a, b []string) int {
			var va, vb string
			if sortIdx < len(a) {
				va = strings.TrimSpace(a[sortIdx])
			}
			if sortIdx < len(b) {
				vb = strings.TrimSpace(b[sortIdx])
			}
			na, errA := parseFlexibleFloat(va)
			nb, errB := parseFlexibleFloat(vb)
			var c int
			if errA == nil && errB == nil {
				c = cmp.Compare(na, nb)
			} else {
				c = cmp.Compare(foldSearchText(va), foldSearchText(vb))
			}
			if sortDesc {
				return -c
			}
			return c
		})
	}

	// Project columns and optionally deduplicate.
	projected := make([][]string, 0, len(matched))
	var seen map[string]struct{}
	if distinct {
		seen = make(map[string]struct{}, len(matched))
	}
	for _, rawRow := range matched {
		row := make([]string, len(projIndices))
		for i, colIdx := range projIndices {
			if colIdx < len(rawRow) {
				row[i] = sanitizeCell(rawRow[colIdx])
			}
		}
		if distinct {
			sig := strings.Join(row, "\x00")
			if _, dup := seen[sig]; dup {
				continue
			}
			seen[sig] = struct{}{}
		}
		projected = append(projected, row)
	}

	totalMatched := len(projected)
	var pageRows [][]string
	if start < totalMatched {
		end := min(start+limit, totalMatched)
		pageRows = projected[start:end]
	} else {
		pageRows = [][]string{}
	}

	hasMore := start+len(pageRows) < totalMatched && len(pageRows) > 0
	var nextStart *int
	if hasMore {
		n := start + len(pageRows)
		nextStart = &n
	}

	return QueryResourceOutput{
		Portal:           portal.ID,
		Fuente:           portal.BaseURL,
		RecursoID:        res.ID,
		Nombre:           name,
		Formato:          normFmt,
		Origen:           "descarga_acotada",
		URL:              res.URL,
		FiltrosAplicados: filters,
		Columnas:         displayCols,
		Filas:            pageRows,
		Total:            &totalMatched,
		Inicio:           start,
		Limite:           limit,
		Mostradas:        len(pageRows),
		HayMas:           hasMore,
		SiguienteInicio:  nextStart,
		TruncadoBytes:    parsed.TruncatedFile,
		Aviso:            strings.Join(notices, " "),
	}, ""
}

func parseFlexibleFloat(raw string) (float64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, errors.New("empty")
	}
	s = strings.TrimPrefix(s, "$")
	s = strings.TrimSpace(s)
	// Strip thousands commas when formatted like 1,234,567.89.
	if strings.Contains(s, ",") && strings.Contains(s, ".") {
		s = strings.ReplaceAll(s, ",", "")
	} else if strings.Count(s, ",") >= 2 {
		s = strings.ReplaceAll(s, ",", "")
	}
	return strconv.ParseFloat(s, 64)
}

func renderQueryOutput(out QueryResourceOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Consulta de datos: %s\n\n", format.EscapeMarkdownText(out.Nombre, false))
		fmt.Fprintf(&b, "- **Portal:** `%s` (%s)\n", out.Portal, out.Fuente)
		fmt.Fprintf(&b, "- **Recurso ID:** `%s`\n", out.RecursoID)
		if out.Formato != "" {
			fmt.Fprintf(&b, "- **Formato:** %s\n", format.EscapeMarkdownText(out.Formato, false))
		}
		fmt.Fprintf(&b, "- **Origen:** %s\n", out.Origen)
		if len(out.FiltrosAplicados) > 0 {
			keys := make([]string, 0, len(out.FiltrosAplicados))
			for k := range out.FiltrosAplicados {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			parts := make([]string, 0, len(keys))
			for _, k := range keys {
				parts = append(parts, fmt.Sprintf("%s=%s", format.EscapeMarkdownText(k, false), format.EscapeMarkdownText(out.FiltrosAplicados[k], false)))
			}
			fmt.Fprintf(&b, "- **Filtros:** %s\n", strings.Join(parts, ", "))
		}
		if out.Total != nil {
			fmt.Fprintf(&b, "- **Total coincidencias:** %d\n", *out.Total)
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
			b.WriteString("No se encontraron filas con los filtros indicados.\n")
			return strings.TrimSpace(b.String()), nil
		}
		format.WriteMarkdownTable(&b, out.Columnas, out.Filas)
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
