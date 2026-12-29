package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/telemetry"
)

const (
	previewArchiveMaxBytes   = 2 << 20 // 2 MiB cap for compressed .xlsx / .zip archives
	maxArchiveEntries        = 64
	maxSharedStringsBytes    = 2 << 20 // 2 MiB decompressed cap for xl/sharedStrings.xml
	maxWorksheetXMLBytes     = 4 << 20 // 4 MiB decompressed cap for xl/worksheets/*.xml
	maxZipMemberBytes        = 2 << 20 // 2 MiB decompressed cap for tabular member inside .zip
	maxSharedStringsCount    = 25_000
	maxXLSXColumnIndex       = 256
	maxDirectTabularScanRows = 2_000
)

var jsonRecordWrapperKeys = []string{
	"records", "results", "data", "items", "rows", "datos", "registros", "elementos",
}

// tabularFileData holds parsed raw columns and unpaginated (up to maxRows) stringified or map rows
// extracted safely from a direct CSV, TSV, JSON, GeoJSON, XLSX, or ZIP resource.
type tabularFileData struct {
	RawColumns    []string
	Rows          [][]string
	TotalKnown    *int
	TruncatedFile bool
	HasMoreInScan bool
	Notices       []string
}

func isDirectTabularFormat(normFmt string) bool {
	switch normFmt {
	case "CSV", "TSV", "TXT", "JSON", "GEOJSON", "XLSX", "ZIP":
		return true
	default:
		return false
	}
}

// fetchAndParseTabularFile downloads a bounded prefix (256 KiB for text, 2 MiB for XLSX/ZIP)
// and parses up to maxScanRows rows with automatic UTF-8 transcoding and zip-bomb limits.
func (p *DataMXProvider) fetchAndParseTabularFile(
	ctx context.Context,
	portal CKANPortal,
	res ckanResource,
	normFmt string,
	maxScanRows int,
) (tabularFileData, string) {
	if maxScanRows <= 0 {
		maxScanRows = maxDirectTabularScanRows
	}

	maxFetchBytes := int64(previewMaxBytes)
	isArchive := normFmt == "XLSX" || normFmt == "ZIP"
	if isArchive {
		maxFetchBytes = previewArchiveMaxBytes
	}

	targetURL := normalizeResourceURL(res.URL)
	if targetURL == "" {
		targetURL = res.URL
	}

	data, truncated, contentType, err := p.httpClient.FetchPrefix(ctx, targetURL, maxFetchBytes)
	if err != nil && ctx.Err() == nil {
		if httpsURL := upgradeHTTPOnConnRefused(targetURL, err); httpsURL != "" {
			if upData, upTrunc, upCT, upErr := p.httpClient.FetchPrefix(ctx, httpsURL, maxFetchBytes); upErr == nil {
				targetURL = httpsURL
				data, truncated, contentType, err = upData, upTrunc, upCT, nil
			}
		}
	}
	if err != nil {
		if ctx.Err() == nil {
			if dumpURL := ckanDatastoreDumpFallbackURL(portal, res, err); dumpURL != "" {
				if dumpData, dumpTrunc, dumpCT, dumpErr := p.httpClient.FetchPrefix(ctx, dumpURL, previewMaxBytes); dumpErr == nil && !isIncompatibleBinaryContentType(dumpCT) {
					p.logger.Info("direct resource unavailable; recovered via ckan datastore dump", "portal", portal.ID, "resource_id", res.ID)
					return parseCSVBytes(dumpData, "CSV", dumpTrunc, maxScanRows)
				}
			}
		}
		if isPortalAffiliatedResourceURL(portal, targetURL) {
			telemetry.CapturePortalUpstreamError(ctx, "preview."+strings.ToLower(normFmt), portal.ID, err)
			p.logger.Error("direct tabular fetch failed", "portal", portal.ID, "resource_id", res.ID, "format", normFmt, "url", client.RedactURL(targetURL), "error", err)
			return tabularFileData{}, formatHTTPError("leer el recurso "+normFmt, err)
		}
		p.logger.Warn("external third-party resource fetch failed", "portal", portal.ID, "resource_id", res.ID, "format", normFmt, "url", client.RedactURL(targetURL), "error", err)
		return tabularFileData{}, formatExternalResourceError(portal.ID, targetURL, normFmt, err)
	}

	if !isArchive && isIncompatibleBinaryContentType(contentType) {
		return tabularFileData{}, fmt.Sprintf("el servidor devolvió contenido binario no tabular (%s) para un recurso declarado como %s", cleanContentType(contentType), normFmt)
	}
	if isArchive && isDisallowedArchiveContentType(contentType) {
		return tabularFileData{}, fmt.Sprintf("el servidor devolvió un tipo de contenido incompatible (%s) para un archivo %s", cleanContentType(contentType), normFmt)
	}

	switch normFmt {
	case "CSV", "TSV", "TXT":
		return parseCSVBytes(data, normFmt, truncated, maxScanRows)
	case "JSON", "GEOJSON":
		return parseJSONBytes(data, normFmt, targetURL, truncated, maxScanRows)
	case "XLSX":
		if truncated {
			return tabularFileData{}, fmt.Sprintf("el archivo XLSX supera el límite de lectura directa (2 MB); descárgalo en: %s", targetURL)
		}
		return parseXLSXBytes(data, maxScanRows)
	case "ZIP":
		if truncated {
			return tabularFileData{}, fmt.Sprintf("el archivo ZIP supera el límite de lectura directa (2 MB); descárgalo en: %s", targetURL)
		}
		return parseZIPBytes(data, targetURL, maxScanRows)
	default:
		if normFmt == "" {
			normFmt = "desconocido"
		}
		return tabularFileData{}, fmt.Sprintf("el recurso (formato %s) no tiene DataStore activo ni soporta lectura tabular directa; descárgalo en: %s", normFmt, targetURL)
	}
}

func isDisallowedArchiveContentType(ct string) bool {
	base := cleanContentType(ct)
	if base == "" {
		return false
	}
	if strings.HasPrefix(base, "image/") || strings.HasPrefix(base, "video/") || strings.HasPrefix(base, "audio/") {
		return true
	}
	return base == "application/pdf" || base == "text/html"
}

func ckanDatastoreDumpFallbackURL(portal CKANPortal, res ckanResource, fetchErr error) string {
	if portal.platform() != PlatformCKAN || !res.DatastoreActive || strings.TrimSpace(res.ID) == "" {
		return ""
	}
	if fetchErr == nil || errors.Is(fetchErr, context.Canceled) || errors.Is(fetchErr, client.ErrUnsafeURL) {
		return ""
	}
	base := strings.TrimRight(strings.TrimSpace(portal.BaseURL), "/")
	if base == "" {
		return ""
	}
	return sanitizeExternalURL(base + "/datastore/dump/" + url.PathEscape(strings.TrimSpace(res.ID)))
}

func upgradeHTTPOnConnRefused(rawURL string, fetchErr error) string {
	if !errors.Is(fetchErr, syscall.ECONNREFUSED) {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Scheme, "http") {
		return ""
	}
	if port := u.Port(); port != "" && port != "80" {
		return ""
	}
	u.Scheme = "https"
	host := u.Hostname()
	if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	return sanitizeExternalURL(u.String())
}

// isPortalAffiliatedResourceURL reports whether resourceURL is hosted on the portal's own
// domain/subdomain or a known first-party storage host for that portal (as opposed to an
// unaffiliated third-party external URL embedded inside historical dataset metadata).
func isPortalAffiliatedResourceURL(portal CKANPortal, resourceURL string) bool {
	portalHost := canonicalHost(portal.BaseURL)
	resHost := canonicalHost(resourceURL)
	if portalHost == "" || resHost == "" {
		return true
	}
	if resHost == portalHost || strings.HasSuffix(resHost, "."+portalHost) || strings.HasSuffix(portalHost, "."+resHost) {
		return true
	}
	if portal.ID == "datos_gob_mx" && (resHost == "atdt.gob.mx" || strings.HasSuffix(resHost, ".atdt.gob.mx")) {
		return true
	}
	if portal.platform() == PlatformArcGISHub && (resHost == "arcgis.com" || strings.HasSuffix(resHost, ".arcgis.com")) {
		return true
	}
	if portal.ID == "monterrey_ide" && (resHost == "monterrey.gob.mx" || strings.HasSuffix(resHost, ".monterrey.gob.mx")) {
		return true
	}
	return false
}

func canonicalHost(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	return strings.TrimPrefix(host, "www.")
}

func formatExternalResourceError(portalID, targetURL, normFmt string, err error) string {
	if errors.Is(err, client.ErrUnsafeURL) || errors.Is(err, context.Canceled) {
		return formatHTTPError("leer el recurso "+normFmt, err)
	}
	u, parseErr := url.Parse(strings.TrimSpace(targetURL))
	var host string
	if parseErr == nil {
		host = sanitizeUntrustedText(strings.ToLower(strings.TrimSpace(u.Hostname())), false)
	}
	if host == "" {
		return formatHTTPError("leer el recurso "+normFmt, err)
	}
	base := formatHTTPError(fmt.Sprintf("leer el recurso %s desde el servidor externo %s", normFmt, host), err)
	return fmt.Sprintf("%s (el portal %s está activo, pero el enlace externo publicado en el conjunto de datos no responde)", base, portalID)
}

func parseCSVBytes(data []byte, normFmt string, truncated bool, maxScanRows int) (tabularFileData, string) {
	utf8Data, transcoded := ensureUTF8Text(data)
	if truncated {
		if idx := bytes.LastIndexByte(utf8Data, '\n'); idx >= 0 {
			utf8Data = utf8Data[:idx+1]
		}
	}

	var notices []string
	if truncated {
		notices = append(notices, "Lectura generada a partir de los primeros 256 KiB del archivo.")
	}
	if transcoded {
		notices = append(notices, "Codificación convertida automáticamente a UTF-8.")
	}

	delim := detectDelimiter(utf8Data, normFmt)
	reader := csv.NewReader(bytes.NewReader(utf8Data))
	reader.Comma = delim
	reader.LazyQuotes = true
	reader.FieldsPerRecord = -1

	header, err := reader.Read()
	if err != nil {
		if errors.Is(err, io.EOF) {
			notices = append(notices, "El archivo está vacío.")
			return tabularFileData{
				RawColumns:    []string{},
				Rows:          [][]string{},
				TruncatedFile: truncated,
				Notices:       notices,
			}, ""
		}
		return tabularFileData{}, "no fue posible interpretar el contenido CSV/TSV del recurso"
	}

	rows := make([][]string, 0, min(maxScanRows, 64))
	hasMoreInScan := false
	for {
		rec, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			break
		}
		if len(rows) >= maxScanRows {
			hasMoreInScan = true
			break
		}
		rows = append(rows, rec)
	}

	var totalKnown *int
	if !truncated && !hasMoreInScan {
		n := len(rows)
		totalKnown = &n
	}
	return tabularFileData{
		RawColumns:    header,
		Rows:          rows,
		TotalKnown:    totalKnown,
		TruncatedFile: truncated,
		HasMoreInScan: hasMoreInScan,
		Notices:       notices,
	}, ""
}

func parseJSONBytes(data []byte, normFmt, resURL string, truncated bool, maxScanRows int) (tabularFileData, string) {
	utf8Data, transcoded := ensureUTF8Text(data)
	var parsed any
	if err := json.Unmarshal(utf8Data, &parsed); err != nil {
		if truncated {
			return tabularFileData{}, fmt.Sprintf("el archivo %s supera el límite de lectura directa (256 KiB) y no pudo parsearse parcialmente; descárgalo en: %s", normFmt, resURL)
		}
		return tabularFileData{}, "la respuesta del recurso no contiene JSON válido"
	}

	records, ok := extractJSONRecords(parsed)
	if !ok {
		return tabularFileData{}, "el JSON del recurso no contiene un arreglo de objetos ni una colección GeoJSON previsualizable"
	}

	var notices []string
	if transcoded {
		notices = append(notices, "Codificación convertida automáticamente a UTF-8.")
	}

	total := len(records)
	hasMoreInScan := false
	if len(records) > maxScanRows {
		records = records[:maxScanRows]
		hasMoreInScan = true
	}

	// Collect columns deterministically across extracted records.
	colSet := make(map[string]struct{})
	for _, rec := range records {
		for k := range rec {
			colSet[k] = struct{}{}
		}
	}
	rawCols := make([]string, 0, len(colSet))
	for k := range colSet {
		rawCols = append(rawCols, k)
	}
	slices.Sort(rawCols)

	rows := make([][]string, 0, len(records))
	for _, rec := range records {
		row := make([]string, len(rawCols))
		for i, col := range rawCols {
			row[i] = stringifyValue(rec[col])
		}
		rows = append(rows, row)
	}

	return tabularFileData{
		RawColumns:    rawCols,
		Rows:          rows,
		TotalKnown:    &total,
		TruncatedFile: false,
		HasMoreInScan: hasMoreInScan,
		Notices:       notices,
	}, ""
}

func extractJSONRecords(parsed any) ([]map[string]any, bool) {
	switch v := parsed.(type) {
	case []any:
		return extractObjectSlice(v), true
	case map[string]any:
		if features, ok := v["features"].([]any); ok {
			records := make([]map[string]any, 0, len(features))
			for _, f := range features {
				fm, ok := f.(map[string]any)
				if !ok {
					continue
				}
				if props, ok := fm["properties"].(map[string]any); ok {
					records = append(records, props)
				}
			}
			return records, true
		}
		for _, key := range jsonRecordWrapperKeys {
			if arr, ok := v[key].([]any); ok {
				return extractObjectSlice(arr), true
			}
		}
		if len(v) == 1 {
			for _, onlyVal := range v {
				if arr, ok := onlyVal.([]any); ok {
					return extractObjectSlice(arr), true
				}
			}
		}
		return []map[string]any{v}, true
	default:
		return nil, false
	}
}

func parseZIPBytes(data []byte, resURL string, maxScanRows int) (tabularFileData, string) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return tabularFileData{}, "el archivo ZIP está dañado o no es un contenedor ZIP válido"
	}
	inspected := 0
	for _, f := range zr.File {
		if inspected >= maxArchiveEntries {
			break
		}
		inspected++
		if f.FileInfo().IsDir() {
			continue
		}
		cleanName := strings.TrimSpace(f.Name)
		if strings.HasPrefix(cleanName, "__MACOSX/") || strings.HasPrefix(path.Base(cleanName), "._") {
			continue
		}
		ext := strings.ToUpper(strings.TrimPrefix(path.Ext(cleanName), "."))
		switch ext {
		case "CSV", "TSV", "TXT", "JSON", "GEOJSON", "XLSX":
			rc, openErr := f.Open()
			if openErr != nil {
				continue
			}
			memberBytes, readErr := io.ReadAll(io.LimitReader(rc, maxZipMemberBytes+1))
			_ = rc.Close()
			if readErr != nil {
				return tabularFileData{}, "no fue posible descomprimir el archivo tabular dentro del ZIP"
			}
			memberTrunc := len(memberBytes) > maxZipMemberBytes
			if memberTrunc {
				memberBytes = memberBytes[:maxZipMemberBytes]
			}
			safeEntryName := truncateText(sanitizeUntrustedText(path.Base(cleanName), false), 80)
			var parsed tabularFileData
			var errMsg string
			switch ext {
			case "CSV", "TSV", "TXT":
				parsed, errMsg = parseCSVBytes(memberBytes, ext, memberTrunc, maxScanRows)
			case "JSON", "GEOJSON":
				parsed, errMsg = parseJSONBytes(memberBytes, ext, resURL, memberTrunc, maxScanRows)
			case "XLSX":
				if memberTrunc {
					return tabularFileData{}, fmt.Sprintf("el archivo XLSX dentro del ZIP supera 2 MB; descárgalo en: %s", resURL)
				}
				parsed, errMsg = parseXLSXBytes(memberBytes, maxScanRows)
			}
			if errMsg != "" {
				return tabularFileData{}, errMsg
			}
			parsed.Notices = slices.Insert(parsed.Notices, 0, fmt.Sprintf("Extraído de %q dentro del archivo ZIP.", safeEntryName))
			return parsed, ""
		}
	}
	return tabularFileData{}, fmt.Sprintf("el archivo ZIP no contiene archivos tabulares compatibles (CSV, TSV, JSON, GeoJSON o XLSX); descárgalo en: %s", resURL)
}

func parseXLSXBytes(data []byte, maxScanRows int) (tabularFileData, string) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return tabularFileData{}, "no fue posible abrir el libro XLSX (formato ZIP inválido)"
	}

	var sharedFile, sheetFile *zip.File
	var fallbackSheets []*zip.File
	for i, f := range zr.File {
		if i >= maxArchiveEntries {
			break
		}
		name := strings.TrimPrefix(f.Name, "/")
		switch {
		case strings.EqualFold(name, "xl/sharedStrings.xml"):
			sharedFile = f
		case strings.EqualFold(name, "xl/worksheets/sheet1.xml"):
			sheetFile = f
		case strings.HasPrefix(strings.ToLower(name), "xl/worksheets/") && strings.HasSuffix(strings.ToLower(name), ".xml"):
			fallbackSheets = append(fallbackSheets, f)
		}
	}
	if sheetFile == nil && len(fallbackSheets) > 0 {
		slices.SortFunc(fallbackSheets, func(a, b *zip.File) int {
			return strings.Compare(a.Name, b.Name)
		})
		sheetFile = fallbackSheets[0]
	}
	if sheetFile == nil {
		return tabularFileData{}, "el archivo XLSX no contiene hojas de cálculo legibles"
	}

	var sharedStrings []string
	if sharedFile != nil {
		ss, ssErr := readXLSXSharedStrings(sharedFile)
		if ssErr != nil {
			return tabularFileData{}, "no fue posible leer la tabla de textos del archivo XLSX"
		}
		sharedStrings = ss
	}

	rc, err := sheetFile.Open()
	if err != nil {
		return tabularFileData{}, "no fue posible abrir la hoja principal del archivo XLSX"
	}
	defer func() { _ = rc.Close() }()

	limited := io.LimitReader(rc, maxWorksheetXMLBytes)
	dec := xml.NewDecoder(limited)

	var (
		header        []string
		headerSet     bool
		rows          [][]string
		hasMoreInScan bool
	)

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if len(rows) > 0 || headerSet {
				hasMoreInScan = true
				break
			}
			return tabularFileData{}, "no fue posible interpretar el XML de la hoja XLSX"
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "row" {
			continue
		}
		cells, decErr := decodeXLSXRow(dec, se, sharedStrings)
		if decErr != nil {
			break
		}
		if isAllEmptyStrings(cells) {
			continue
		}
		if !headerSet {
			header = cells
			headerSet = true
			continue
		}
		if len(rows) >= maxScanRows {
			hasMoreInScan = true
			break
		}
		rows = append(rows, cells)
	}

	if !headerSet {
		return tabularFileData{
			RawColumns: []string{},
			Rows:       [][]string{},
			Notices:    []string{"La hoja XLSX está vacía."},
		}, ""
	}

	var totalKnown *int
	if !hasMoreInScan {
		n := len(rows)
		totalKnown = &n
	}
	return tabularFileData{
		RawColumns:    header,
		Rows:          rows,
		TotalKnown:    totalKnown,
		HasMoreInScan: hasMoreInScan,
	}, ""
}

func readXLSXSharedStrings(f *zip.File) ([]string, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()

	dec := xml.NewDecoder(io.LimitReader(rc, maxSharedStringsBytes))
	var out []string
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return out, nil
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "si" {
			continue
		}
		val, err := readXMLSubtreeText(dec, se.Name.Local)
		if err != nil {
			return out, nil
		}
		out = append(out, val)
		if len(out) >= maxSharedStringsCount {
			break
		}
	}
	return out, nil
}

func decodeXLSXRow(dec *xml.Decoder, _ xml.StartElement, shared []string) ([]string, error) {
	var cells []string
	nextCol := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			return cells, err
		}
		switch el := tok.(type) {
		case xml.EndElement:
			if el.Name.Local == "row" {
				return cells, nil
			}
		case xml.StartElement:
			if el.Name.Local != "c" {
				continue
			}
			var cellRef, cellType string
			for _, attr := range el.Attr {
				switch attr.Name.Local {
				case "r":
					cellRef = attr.Value
				case "t":
					cellType = attr.Value
				}
			}
			colIdx := nextCol
			if parsedIdx, ok := parseXLSXColIndex(cellRef); ok {
				colIdx = parsedIdx
			}
			val, err := decodeXLSXCellValue(dec, cellType, shared)
			if err != nil {
				return cells, err
			}
			if colIdx < maxXLSXColumnIndex {
				for len(cells) <= colIdx {
					cells = append(cells, "")
				}
				cells[colIdx] = val
				nextCol = colIdx + 1
			}
		}
	}
}

func decodeXLSXCellValue(dec *xml.Decoder, cellType string, shared []string) (string, error) {
	var vText, inlineText string
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch el := tok.(type) {
		case xml.EndElement:
			if el.Name.Local == "c" {
				switch cellType {
				case "s":
					idx, err := strconv.Atoi(strings.TrimSpace(vText))
					if err == nil && idx >= 0 && idx < len(shared) {
						return shared[idx], nil
					}
					return vText, nil
				case "inlineStr":
					return inlineText, nil
				case "b":
					if strings.TrimSpace(vText) == "1" {
						return "true", nil
					}
					if strings.TrimSpace(vText) == "0" {
						return "false", nil
					}
					return vText, nil
				default:
					return vText, nil
				}
			}
		case xml.StartElement:
			switch el.Name.Local {
			case "v":
				t, err := readXMLSubtreeText(dec, "v")
				if err != nil {
					return "", err
				}
				vText = t
			case "is":
				t, err := readXMLSubtreeText(dec, "is")
				if err != nil {
					return "", err
				}
				inlineText = t
			}
		}
	}
}

func readXMLSubtreeText(dec *xml.Decoder, endLocal string) (string, error) {
	var b strings.Builder
	depth := 1
	collectText := endLocal == "v"
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return b.String(), err
		}
		switch el := tok.(type) {
		case xml.StartElement:
			depth++
			if el.Name.Local == "t" {
				collectText = true
			}
		case xml.EndElement:
			if el.Name.Local == "t" && endLocal != "v" {
				collectText = false
			}
			depth--
		case xml.CharData:
			if collectText {
				b.Write(el)
			}
		}
	}
	return b.String(), nil
}

func parseXLSXColIndex(ref string) (int, bool) {
	if ref == "" {
		return 0, false
	}
	col := 0
	letters := 0
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		if c >= 'A' && c <= 'Z' {
			col = col*26 + int(c-'A'+1)
			letters++
			if col > maxXLSXColumnIndex {
				return maxXLSXColumnIndex, true
			}
			continue
		}
		break
	}
	if letters == 0 {
		return 0, false
	}
	return col - 1, true
}

func isAllEmptyStrings(vals []string) bool {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return false
		}
	}
	return true
}
