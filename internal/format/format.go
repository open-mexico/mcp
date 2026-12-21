package format

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Format identifies the serialization format returned by MCP tools.
type Format string

const (
	// FormatTOON renders Token-Oriented Object Notation (compact default for LLMs).
	FormatTOON Format = "toon"
	// FormatJSON renders indented JSON.
	FormatJSON Format = "json"
	// FormatMarkdown renders human-readable Markdown.
	FormatMarkdown Format = "markdown"
)

// Parse validates and normalizes a format name, falling back to fallback when raw is empty.
func Parse(raw string, fallback Format) (Format, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		if fallback == "" {
			return FormatTOON, nil
		}
		return Parse(string(fallback), FormatTOON)
	}

	switch Format(trimmed) {
	case FormatTOON:
		return FormatTOON, nil
	case FormatJSON:
		return FormatJSON, nil
	case FormatMarkdown:
		return FormatMarkdown, nil
	default:
		return "", fmt.Errorf("formato no soportado %q; valores permitidos: toon, json, markdown", raw)
	}
}

// ValidValues returns the supported format names as []any for JSON Schema enum constraints.
func ValidValues() []any {
	return []any{string(FormatTOON), string(FormatJSON), string(FormatMarkdown)}
}

// MarshalJSON encodes v as readable indented JSON.
func MarshalJSON(v any) (string, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// MarshalJSONCompact encodes v as compact single-line JSON.
func MarshalJSONCompact(v any) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
