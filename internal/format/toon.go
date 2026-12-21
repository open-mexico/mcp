package format

import (
	"fmt"
	"strconv"
	"strings"
)

// QuoteTOON returns s formatted as a TOON scalar string, quoting and escaping
// only when necessary to preserve unambiguous round-tripping.
func QuoteTOON(s string) string {
	if needsTOONQuoting(s) {
		var b strings.Builder
		b.Grow(len(s) + 2)
		b.WriteByte('"')
		for _, r := range s {
			switch {
			case r == '\\':
				b.WriteString(`\\`)
			case r == '"':
				b.WriteString(`\"`)
			case r == '\n':
				b.WriteString(`\n`)
			case r == '\r':
				b.WriteString(`\r`)
			case r == '\t':
				b.WriteString(`\t`)
			case isTOONControlOrLineSep(r):
				fmt.Fprintf(&b, `\u%04x`, r)
			default:
				b.WriteRune(r)
			}
		}
		b.WriteByte('"')
		return b.String()
	}
	return s
}

func isTOONControlOrLineSep(r rune) bool {
	return r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == 0x2028 || r == 0x2029
}

func needsTOONQuoting(s string) bool {
	if s == "" {
		return true
	}
	if s == "true" || s == "false" || s == "null" {
		return true
	}
	if strings.TrimSpace(s) != s {
		return true
	}
	if strings.HasPrefix(s, "-") {
		return true
	}
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		return true
	}
	for _, r := range s {
		if isTOONControlOrLineSep(r) {
			return true
		}
		switch r {
		case ',', ':', '"', '\\', '\n', '\r', '\t', '[', ']', '{', '}':
			return true
		}
	}
	return false
}

// TOONWriter builds Token-Oriented Object Notation output using stdlib primitives.
type TOONWriter struct {
	b strings.Builder
}

// WriteField writes a scalar string field as `key: value`.
func (w *TOONWriter) WriteField(key, val string) {
	w.b.WriteString(key)
	w.b.WriteString(": ")
	w.b.WriteString(QuoteTOON(val))
	w.b.WriteByte('\n')
}

// WriteOptionalField writes a scalar string field only when val is non-empty after trimming whitespace.
func (w *TOONWriter) WriteOptionalField(key, val string) {
	if strings.TrimSpace(val) == "" {
		return
	}
	w.WriteField(key, val)
}

// WriteBool writes a boolean scalar field as `key: true` or `key: false`.
func (w *TOONWriter) WriteBool(key string, val bool) {
	w.b.WriteString(key)
	w.b.WriteString(": ")
	if val {
		w.b.WriteString("true")
	} else {
		w.b.WriteString("false")
	}
	w.b.WriteByte('\n')
}

// WriteInt writes an integer scalar field as `key: N`.
func (w *TOONWriter) WriteInt(key string, val int) {
	w.b.WriteString(key)
	w.b.WriteString(": ")
	w.b.WriteString(strconv.Itoa(val))
	w.b.WriteByte('\n')
}

// WriteInlineList writes a compact inline list as `key[N]: v1,v2` (or `key[0]:` when empty).
func (w *TOONWriter) WriteInlineList(key string, vals []string) {
	w.b.WriteString(key)
	w.b.WriteByte('[')
	w.b.WriteString(strconv.Itoa(len(vals)))
	w.b.WriteString("]:")
	if len(vals) == 0 {
		w.b.WriteByte('\n')
		return
	}
	w.b.WriteByte(' ')
	for i, v := range vals {
		if i > 0 {
			w.b.WriteByte(',')
		}
		w.b.WriteString(QuoteTOON(v))
	}
	w.b.WriteByte('\n')
}

// WriteTable writes a uniform tabular array as:
//
//	key[N]{h1,h2}:
//	  r1c1,r1c2
//
// When rows or headers is empty, it writes `key[0]:`.
// Rows are padded or trimmed to match len(headers) so column arity is always exact.
func (w *TOONWriter) WriteTable(key string, headers []string, rows [][]string) {
	w.b.WriteString(key)
	w.b.WriteByte('[')
	if len(rows) == 0 || len(headers) == 0 {
		w.b.WriteString("0]:\n")
		return
	}
	w.b.WriteString(strconv.Itoa(len(rows)))
	w.b.WriteString("]{")
	for i, h := range headers {
		if i > 0 {
			w.b.WriteByte(',')
		}
		w.b.WriteString(QuoteTOON(h))
	}
	w.b.WriteString("}:\n")

	for _, row := range rows {
		w.b.WriteString("  ")
		for i := range headers {
			if i > 0 {
				w.b.WriteByte(',')
			}
			var cell string
			if i < len(row) {
				cell = row[i]
			}
			w.b.WriteString(QuoteTOON(cell))
		}
		w.b.WriteByte('\n')
	}
}

// String returns the accumulated TOON output without trailing newlines.
func (w *TOONWriter) String() string {
	return strings.TrimRight(w.b.String(), "\n")
}
