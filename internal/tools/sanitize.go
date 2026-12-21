package tools

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	htmlBreakRegex  = regexp.MustCompile(`(?i)<(?:br\s*/?|/p|/div|/li)>`)
	htmlTagRegex    = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
	drupalDateRegex = regexp.MustCompile(`\b(\d{2})/(\d{2})/(\d{4})\b`)
)

// stripHTMLTags converts basic HTML block breaks to newlines, removes markup tags
// without mangling math comparisons like "x < 5", and unescapes HTML entities.
func stripHTMLTags(s string) string {
	if s == "" || !strings.ContainsAny(s, "<&") {
		return s
	}
	out := htmlBreakRegex.ReplaceAllString(s, "\n")
	out = htmlTagRegex.ReplaceAllString(out, "")
	return html.UnescapeString(out)
}

// sanitizeUntrustedText removes control characters, BiDi overrides, zero-width invisibles,
// variation selectors, interlinear annotations, and Unicode Tag characters (U+E0000-U+E007F)
// commonly abused for indirect prompt injection.
func sanitizeUntrustedText(s string, preserveNewlines bool) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if isInvisibleOrBidi(r) {
			continue
		}
		if unicode.IsControl(r) {
			if preserveNewlines && (r == '\n' || r == '\t') {
				b.WriteRune(r)
				continue
			}
			if r == '\r' {
				continue
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isInvisibleOrBidi(r rune) bool {
	// Unicode Tags block (U+E0000..U+E007F) and Variation Selectors Supplement (U+E0100..U+E01EF)
	if (r >= 0xE0000 && r <= 0xE007F) || (r >= 0xE0100 && r <= 0xE01EF) {
		return true
	}
	// BiDi isolates, embeddings, overrides
	if (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
		return true
	}
	// Word Joiner & Invisible Operators (U+2060..U+2064)
	if r >= 0x2060 && r <= 0x2064 {
		return true
	}
	// Variation Selectors (U+FE00..U+FE0F) and Interlinear Annotation controls (U+FFF9..U+FFFB)
	if (r >= 0xFE00 && r <= 0xFE0F) || (r >= 0xFFF9 && r <= 0xFFFB) {
		return true
	}
	switch r {
	case 0x00AD, 0x061C, 0x180E, 0x200B, 0x200C, 0x200D, 0x200E, 0x200F, 0xFEFF:
		return true
	}
	return false
}

// sanitizeExternalURL permits only well-formed http/https URLs without embedded credentials.
func sanitizeExternalURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	if strings.TrimSpace(u.Hostname()) == "" || u.User != nil {
		return ""
	}
	return u.String()
}

func formatHumanSize(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	val, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || val < 0 {
		return trimmed
	}
	switch {
	case val >= 1<<30:
		return fmt.Sprintf("%.1f GB", val/(1<<30))
	case val >= 1<<20:
		return fmt.Sprintf("%.1f MB", val/(1<<20))
	case val >= 1<<10:
		return fmt.Sprintf("%.1f KB", val/(1<<10))
	default:
		return fmt.Sprintf("%.0f B", val)
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func cleanWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateText(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:maxRunes])) + "..."
}

func shortDate(ts string) string {
	ts = strings.TrimSpace(ts)
	if len(ts) >= 10 && ts[4] == '-' && ts[7] == '-' {
		return ts[:10]
	}
	if m := drupalDateRegex.FindStringSubmatch(ts); len(m) == 4 {
		return m[3] + "-" + m[1] + "-" + m[2]
	}
	if len(ts) >= 10 {
		return ts[:10]
	}
	return ts
}
