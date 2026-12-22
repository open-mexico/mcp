package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/open-mexico/mcp-mexico/internal/client"
)

const (
	maxFormatRunes = 24
	maxSummaryTags = 10
	maxDetailTags  = 50
)

var ckanMessageSnippetRx = regexp.MustCompile(`"message"\s*:\s*"([^"]{1,240})"`)

var formatAliases = map[string]string{
	"VND.MS-EXCEL":             "XLS",
	"APPLICATION/VND.MS-EXCEL": "XLS",
	"VND.OPENXMLFORMATS-OFFICEDOCUMENT.SPREADSHEETML.SHEET":                   "XLSX",
	"APPLICATION/VND.OPENXMLFORMATS-OFFICEDOCUMENT.SPREADSHEETML.SHEET":       "XLSX",
	"VND.OPENXMLFORMATS-OFFICEDOCUMENT.WORDPROCESSINGML.DOCUMENT":             "DOCX",
	"APPLICATION/VND.OPENXMLFORMATS-OFFICEDOCUMENT.WORDPROCESSINGML.DOCUMENT": "DOCX",
	"APPLICATION/MSWORD":           "DOC",
	"TEXT/CSV":                     "CSV",
	"APPLICATION/CSV":              "CSV",
	"TEXT/COMMA-SEPARATED-VALUES":  "CSV",
	"TEXT/TAB-SEPARATED-VALUES":    "TSV",
	"APPLICATION/JSON":             "JSON",
	"APPLICATION/GEO+JSON":         "GEOJSON",
	"APPLICATION/VND.GEO+JSON":     "GEOJSON",
	"APPLICATION/PDF":              "PDF",
	"APPLICATION/ZIP":              "ZIP",
	"APPLICATION/X-ZIP":            "ZIP",
	"APPLICATION/X-ZIP-COMPRESSED": "ZIP",
	"APPLICATION/XML":              "XML",
	"TEXT/XML":                     "XML",
	"TEXT/PLAIN":                   "TXT",
	"TEXT/HTML":                    "HTML",
}

// CKAN API response structures.
type ckanResponse[T any] struct {
	Help    string `json:"help"`
	Success bool   `json:"success"`
	Result  T      `json:"result"`
	Error   any    `json:"error"`
}

type ckanSearchResult struct {
	Count        int                        `json:"count"`
	Results      []ckanPackage              `json:"results"`
	SearchFacets map[string]ckanSearchFacet `json:"search_facets,omitempty"`
}

type ckanSearchFacet struct {
	Title string              `json:"title"`
	Items []ckanFacetItemJSON `json:"items"`
}

type ckanFacetItemJSON struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Count       int    `json:"count"`
}

type ckanPackage struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Title            string            `json:"title"`
	Notes            string            `json:"notes"`
	Author           string            `json:"author,omitempty"`
	Maintainer       string            `json:"maintainer,omitempty"`
	LicenseID        string            `json:"license_id"`
	LicenseTitle     string            `json:"license_title"`
	MetadataCreated  string            `json:"metadata_created"`
	MetadataModified string            `json:"metadata_modified"`
	Organization     *ckanOrganization `json:"organization"`
	Extras           []ckanExtra       `json:"extras,omitempty"`
	Tags             []ckanTag         `json:"tags"`
	Resources        []ckanResource    `json:"resources"`
}

type ckanExtra struct {
	Key   string   `json:"key"`
	Value flexSize `json:"value"`
}

type ckanOrganization struct {
	ID           string `json:"id,omitempty"`
	Name         string `json:"name"`
	Title        string `json:"title"`
	Description  string `json:"description,omitempty"`
	PackageCount int    `json:"package_count,omitempty"`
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

func isCKANNotFoundError(raw any) bool {
	if raw == nil {
		return false
	}
	switch v := raw.(type) {
	case string:
		return strings.Contains(strings.ToLower(v), "not found")
	case map[string]any:
		if typ, ok := v["__type"].(string); ok && strings.Contains(strings.ToLower(typ), "not found") {
			return true
		}
		if msg, ok := v["message"].(string); ok && strings.Contains(strings.ToLower(msg), "not found") {
			return true
		}
	}
	return false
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
			typ = strings.TrimSpace(typ)
			var details []string
			for k, val := range v {
				if k == "__type" || k == "help" {
					continue
				}
				switch item := val.(type) {
				case string:
					if s := strings.TrimSpace(item); s != "" {
						details = append(details, s)
					}
				case []any:
					for _, elem := range item {
						if s, ok := elem.(string); ok && strings.TrimSpace(s) != "" {
							details = append(details, strings.TrimSpace(s))
						}
					}
				}
			}
			if len(details) > 0 {
				msg = typ + ": " + strings.Join(details, "; ")
			} else {
				msg = typ
			}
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

// extractCKANHTTPError parses CKAN 4xx JSON error envelopes (e.g. HTTP 400 / 409 Conflict
// returned on Solr query syntax errors or unsupported sort fields) from HTTPError.BodySnippet
// so agents receive actionable validation diagnostics instead of opaque outage errors.
func extractCKANHTTPError(err error) (msg string, isNotFound bool, isAPIError bool) {
	var httpErr *client.HTTPError
	if !errors.As(err, &httpErr) || httpErr == nil {
		return "", false, false
	}
	if httpErr.StatusCode == http.StatusNotFound {
		return "", true, true
	}
	if httpErr.StatusCode < 400 || httpErr.StatusCode >= 500 || httpErr.StatusCode == http.StatusTooManyRequests {
		return "", false, false
	}
	if httpErr.BodySnippet != "" {
		var env struct {
			Error any `json:"error"`
		}
		if json.Unmarshal([]byte(httpErr.BodySnippet), &env) == nil && env.Error != nil {
			if isCKANNotFoundError(env.Error) {
				return "", true, true
			}
			return extractCKANError(env.Error), false, true
		}
		if m := ckanMessageSnippetRx.FindStringSubmatch(httpErr.BodySnippet); len(m) == 2 {
			if strings.Contains(strings.ToLower(m[1]), "not found") {
				return "", true, true
			}
			return truncateText(cleanWhitespace(sanitizeUntrustedText(m[1], false)), maxCKANErrorRunes), false, true
		}
	}
	if httpErr.StatusCode == http.StatusConflict {
		return "consulta o criterio de ordenamiento no compatible con este portal (HTTP 409)", false, true
	}
	return "", false, false
}

func normalizeResourceFormat(raw string) string {
	cleaned := cleanWhitespace(sanitizeUntrustedText(raw, false))
	cleaned = strings.Trim(cleaned, `"'`)
	cleaned = strings.TrimLeft(cleaned, ".")
	cleaned = strings.ToUpper(strings.TrimSpace(cleaned))
	if cleaned == "" {
		return ""
	}
	if mapped, ok := formatAliases[cleaned]; ok {
		return mapped
	}
	// Strip MIME parameters if present (e.g. "TEXT/CSV; CHARSET=UTF-8").
	if idx := strings.IndexByte(cleaned, ';'); idx > 0 {
		base := strings.TrimSpace(cleaned[:idx])
		if mapped, ok := formatAliases[base]; ok {
			return mapped
		}
		cleaned = base
	}
	if utf8.RuneCountInString(cleaned) > maxFormatRunes {
		runes := []rune(cleaned)
		cleaned = strings.TrimSpace(string(runes[:maxFormatRunes]))
	}
	return cleaned
}

func extractTagNamesLimited(tags []ckanTag, maxTags int) []string {
	if len(tags) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, min(len(tags), max(1, maxTags)))
	extra := 0
	for _, t := range tags {
		name := cleanWhitespace(sanitizeUntrustedText(firstNonEmpty(t.DisplayName, t.Name), false))
		// Replace pipe separator used in TOON summary cells so tags never split ambiguously.
		name = strings.ReplaceAll(name, "|", "/")
		name = truncateText(name, maxTitleRunes)
		if name == "" {
			continue
		}
		fold := strings.ToLower(name)
		if _, dup := seen[fold]; dup {
			continue
		}
		seen[fold] = struct{}{}
		if maxTags > 0 && len(out) >= maxTags {
			extra++
			continue
		}
		out = append(out, name)
	}
	if extra > 0 {
		out = append(out, fmt.Sprintf("+%d", extra))
	}
	return out
}

var dcatPublisherExtraKeys = []string{
	"dcat_publisher_name",
	"publisher_name",
	"publisher",
	"organization",
	"institucion",
	"dependencia",
}

// extractPackagePublisher extracts the dataset publisher from CKAN organization metadata,
// falling back to DCAT/CKAN extras (e.g. dcat_publisher_name on harvested datamx.io datasets)
// and finally author/maintainer when organization is null or empty.
func extractPackagePublisher(pkg ckanPackage) (orgID, orgTitle string) {
	if pkg.Organization != nil {
		orgID = truncateText(cleanWhitespace(sanitizeUntrustedText(pkg.Organization.Name, false)), maxFilterRunes)
		orgTitle = truncateText(cleanWhitespace(sanitizeUntrustedText(firstNonEmpty(pkg.Organization.Title, pkg.Organization.Name), false)), maxTitleRunes)
	}
	if orgTitle != "" {
		return orgID, orgTitle
	}

	if len(pkg.Extras) > 0 {
		byKey := make(map[string]string, len(pkg.Extras))
		for _, ex := range pkg.Extras {
			k := strings.ToLower(strings.TrimSpace(ex.Key))
			if k == "" {
				continue
			}
			v := strings.TrimSpace(string(ex.Value))
			if v == "" || strings.HasPrefix(v, "{") || strings.HasPrefix(v, "[") {
				continue
			}
			if _, exists := byKey[k]; !exists {
				byKey[k] = v
			}
		}
		for _, key := range dcatPublisherExtraKeys {
			if raw, ok := byKey[key]; ok {
				if cleaned := truncateText(cleanWhitespace(sanitizeUntrustedText(raw, false)), maxTitleRunes); cleaned != "" {
					return orgID, cleaned
				}
			}
		}
	}

	for _, fallback := range []string{pkg.Author, pkg.Maintainer} {
		if cleaned := truncateText(cleanWhitespace(sanitizeUntrustedText(fallback, false)), maxTitleRunes); cleaned != "" {
			return orgID, cleaned
		}
	}
	return orgID, ""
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
