package tools

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

var (
	htmlBreakRegex  = regexp.MustCompile(`(?i)<(?:br\s*/?|/p|/div|/li)>`)
	htmlTagRegex    = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
	drupalDateRegex = regexp.MustCompile(`\b(\d{2})/(\d{2})/(\d{4})\b`)
)

// cp1252C1Table maps Windows-1252 bytes 0x80..0x9F to Unicode runes (0 = undefined control).
var cp1252C1Table = [32]rune{
	0x20AC, 0, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0, 0x017D, 0,
	0, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0, 0x017E, 0x0178,
}

// ensureUTF8Text strips UTF BOMs and automatically transcodes UTF-16 (with BOM) or
// Windows-1252 / ISO-8859-1 byte slices (very common in Mexican government CSV exports)
// into valid UTF-8 using only the Go standard library. It reports whether transcoding occurred.
func ensureUTF8Text(data []byte) ([]byte, bool) {
	if len(data) == 0 {
		return data, false
	}
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		data = data[3:]
		if utf8.Valid(data) {
			return data, false
		}
	}
	if len(data) >= 2 {
		if data[0] == 0xFF && data[1] == 0xFE {
			return decodeUTF16Bytes(data[2:], binary.LittleEndian), true
		}
		if data[0] == 0xFE && data[1] == 0xFF {
			return decodeUTF16Bytes(data[2:], binary.BigEndian), true
		}
	}
	if utf8.Valid(data) {
		return data, false
	}

	var b strings.Builder
	b.Grow(len(data) + len(data)/4)
	for _, c := range data {
		switch {
		case c < 0x80:
			b.WriteByte(c)
		case c < 0xA0:
			if r := cp1252C1Table[c-0x80]; r != 0 {
				b.WriteRune(r)
			} else {
				b.WriteByte(' ')
			}
		default:
			b.WriteRune(rune(c))
		}
	}
	return []byte(b.String()), true
}

func decodeUTF16Bytes(raw []byte, order binary.ByteOrder) []byte {
	n := len(raw) / 2
	u16 := make([]uint16, n)
	for i := range n {
		u16[i] = order.Uint16(raw[i*2 : i*2+2])
	}
	runes := utf16.Decode(u16)
	var b strings.Builder
	b.Grow(len(runes))
	for _, r := range runes {
		b.WriteRune(r)
	}
	return []byte(b.String())
}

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

// sanitizeUntrustedText removes control characters, Unicode format/BiDi controls (Cf),
// line/paragraph separators (Zl/Zp), zero-width invisibles, variation selectors, Hangul fillers,
// interlinear annotations, and Unicode Tag characters (U+E0000-U+E007F) commonly abused for
// indirect prompt injection.
func sanitizeUntrustedText(s string, preserveNewlines bool) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == utf8.RuneError {
			continue
		}
		if isInvisibleOrBidi(r) {
			continue
		}
		if r == 0x2028 || r == 0x2029 {
			if preserveNewlines {
				b.WriteByte('\n')
			} else {
				b.WriteByte(' ')
			}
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
	// Drop every Unicode Format character (Cf): covers U+00AD, U+061C, U+180E,
	// U+200B..U+200F, BiDi U+202A..U+202E / U+2066..U+2069, Word Joiner & invisible
	// operators U+2060..U+2064, deprecated U+206A..U+206F, U+FEFF, U+FFF9..U+FFFB,
	// musical formatting U+1D173..U+1D17A, and Unicode Tags U+E0000..U+E007F.
	if unicode.Is(unicode.Cf, r) {
		return true
	}
	// Variation Selectors (U+FE00..U+FE0F) and Supplement (U+E0100..U+E01EF)
	if (r >= 0xFE00 && r <= 0xFE0F) || (r >= 0xE0100 && r <= 0xE01EF) {
		return true
	}
	switch r {
	case 0x034F, // Combining Grapheme Joiner
		0x115F, 0x1160, 0x3164, 0xFFA0, // Hangul Choseong/Jungseong/Halfwidth fillers
		0x17B4, 0x17B5, // Khmer vowel inherent Aq/Aa
		0x180E: // Mongolian Vowel Separator (Cf in older Unicode, Zs in newer)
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

// normalizeResourceURL validates external http/https resource download URLs and rewrites
// retired official Mexican open-data hostnames (such as INEGI's former beta subdomain
// www.beta.inegi.org.mx) to their active production HTTPS equivalents.
func normalizeResourceURL(raw string) string {
	safe := sanitizeExternalURL(raw)
	if safe == "" {
		return ""
	}
	u, err := url.Parse(safe)
	if err != nil {
		return safe
	}
	switch strings.ToLower(u.Hostname()) {
	case "www.beta.inegi.org.mx", "beta.inegi.org.mx":
		if port := u.Port(); port == "" || port == "80" || port == "443" {
			u.Scheme = "https"
			u.Host = "www.inegi.org.mx"
			return u.String()
		}
	}
	return safe
}

func formatHumanSize(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	val, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || val < 0 {
		return sanitizeUntrustedText(trimmed, false)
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
	return sanitizeUntrustedText(ts, false)
}
