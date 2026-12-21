package format

import "strings"

var markdownCellReplacer = strings.NewReplacer(
	`\`, `\\`,
	`|`, `\|`,
	`<`, `&lt;`,
	`>`, `&gt;`,
	`[`, `\[`,
	`]`, `\]`,
)

var markdownInlineReplacer = strings.NewReplacer(
	`<`, `&lt;`,
	`>`, `&gt;`,
	`![`, `\![`,
	`](`, `]\(`,
)

// EscapeMarkdownCell normalizes whitespace and escapes backslashes, pipes, raw HTML
// angle brackets, and Markdown link/image brackets so untrusted external metadata
// fits safely inside a single Markdown table cell without exfiltration beacons.
func EscapeMarkdownCell(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return markdownCellReplacer.Replace(s)
}

// EscapeMarkdownText neutralizes Markdown image/link beacons, raw HTML tags, and
// structural block markers (headings, blockquotes, code fences) in untrusted prose
// while preserving readable line breaks when multiline is true.
func EscapeMarkdownText(s string, multiline bool) string {
	if s == "" {
		return ""
	}
	if !multiline {
		return EscapeMarkdownCell(s)
	}
	normalized := strings.NewReplacer("\r\n", "\n", "\u2028", "\n", "\u2029", "\n").Replace(s)
	lines := strings.Split(normalized, "\n")
	for i, line := range lines {
		line = markdownInlineReplacer.Replace(line)
		trimmed := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmed, "#") ||
			strings.HasPrefix(trimmed, "```") ||
			strings.HasPrefix(trimmed, "~~~") {
			prefixLen := len(line) - len(trimmed)
			line = line[:prefixLen] + `\` + trimmed
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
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
