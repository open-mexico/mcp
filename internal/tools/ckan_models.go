package tools

import (
	"encoding/json"
	"fmt"
	"strings"
)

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
