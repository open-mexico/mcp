package format

import "strings"

// EscapeMarkdownCell normalizes whitespace and escapes pipe characters so a value
// fits safely inside a single Markdown table cell.
func EscapeMarkdownCell(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, "|", `\|`)
	return s
}

// WriteMarkdownTable writes a GitHub-Flavored Markdown table to b.
func WriteMarkdownTable(b *strings.Builder, headers []string, rows [][]string) {
	if len(headers) == 0 {
		return
	}

	b.WriteString("| ")
	for i, h := range headers {
		if i > 0 {
			b.WriteString(" | ")
		}
		b.WriteString(EscapeMarkdownCell(h))
	}
	b.WriteString(" |\n| ")
	for i := range headers {
		if i > 0 {
			b.WriteString(" | ")
		}
		b.WriteString("---")
	}
	b.WriteString(" |\n")

	for _, row := range rows {
		b.WriteString("| ")
		for i := range headers {
			if i > 0 {
				b.WriteString(" | ")
			}
			var cell string
			if i < len(row) {
				cell = row[i]
			}
			b.WriteString(EscapeMarkdownCell(cell))
		}
		b.WriteString(" |\n")
	}
}
