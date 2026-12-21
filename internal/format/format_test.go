package format

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		raw      string
		fallback Format
		want     Format
		wantErr  bool
	}{
		{raw: "", fallback: FormatTOON, want: FormatTOON},
		{raw: "  ", fallback: FormatJSON, want: FormatJSON},
		{raw: "", fallback: "", want: FormatTOON},
		{raw: "TOON", fallback: FormatJSON, want: FormatTOON},
		{raw: "json", fallback: FormatTOON, want: FormatJSON},
		{raw: " Markdown ", fallback: FormatTOON, want: FormatMarkdown},
		{raw: "yaml", fallback: FormatTOON, wantErr: true},
	}

	for _, tc := range cases {
		got, err := Parse(tc.raw, tc.fallback)
		if tc.wantErr {
			if err == nil {
				t.Errorf("Parse(%q, %q): expected error, got %q", tc.raw, tc.fallback, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("Parse(%q, %q): unexpected error: %v", tc.raw, tc.fallback, err)
		}
		if got != tc.want {
			t.Errorf("Parse(%q, %q): got %q, want %q", tc.raw, tc.fallback, got, tc.want)
		}
	}
}

func TestQuoteTOON(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "transporte", want: "transporte"},
		{in: "", want: `""`},
		{in: "a,b", want: `"a,b"`},
		{in: "a:b", want: `"a:b"`},
		{in: `dice "hola"`, want: `"dice \"hola\""`},
		{in: "linea1\nlinea2", want: `"linea1\nlinea2"`},
		{in: " espacio", want: `" espacio"`},
		{in: "espacio ", want: `"espacio "`},
		{in: "true", want: `"true"`},
		{in: "false", want: `"false"`},
		{in: "null", want: `"null"`},
		{in: "123", want: `"123"`},
		{in: "3.14", want: `"3.14"`},
		{in: "-item", want: `"-item"`},
		{in: "a[0]", want: `"a[0]"`},
		{in: "a{b}", want: `"a{b}"`},
		{in: "sep\u2028linea", want: `"sep\u2028linea"`},
		{in: "sep\u2029parrafo", want: `"sep\u2029parrafo"`},
		{in: "ctrl\x00nul", want: `"ctrl\u0000nul"`},
		{in: "c1\u0085nel", want: `"c1\u0085nel"`},
	}

	for _, tc := range cases {
		if got := QuoteTOON(tc.in); got != tc.want {
			t.Errorf("QuoteTOON(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTOONWriter(t *testing.T) {
	var w TOONWriter
	w.WriteField("fuente", "datamx.io")
	w.WriteOptionalField("vacio", "   ")
	w.WriteOptionalField("org", "INEGI")
	w.WriteBool("hay_mas", true)
	w.WriteBool("truncado", false)
	w.WriteInt("total", 2)
	w.WriteInlineList("etiquetas", []string{"movilidad", "transporte, publico"})
	w.WriteInlineList("vacias", nil)
	w.WriteTable("conjuntos", []string{"id", "titulo"}, [][]string{
		{"u1", "Rutas CDMX"},
		{"u2", "Líneas: Metro, Metrobús"},
	})
	w.WriteTable("sin_datos", []string{"id"}, nil)
	w.WriteTable("externos", []string{"id", "nombre,completo", "col{1}", "meta:v"}, [][]string{
		{"1", "CDMX", "a", "b"},
	})

	want := strings.Join([]string{
		"fuente: datamx.io",
		"org: INEGI",
		"hay_mas: true",
		"truncado: false",
		"total: 2",
		`etiquetas[2]: movilidad,"transporte, publico"`,
		"vacias[0]:",
		"conjuntos[2]{id,titulo}:",
		"  u1,Rutas CDMX",
		`  u2,"Líneas: Metro, Metrobús"`,
		"sin_datos[0]:",
		`externos[1]{id,"nombre,completo","col{1}","meta:v"}:`,
		`  "1",CDMX,a,b`,
	}, "\n")

	if got := w.String(); got != want {
		t.Fatalf("TOON mismatch:\n--- GOT ---\n%s\n--- WANT ---\n%s", got, want)
	}
}

func TestValidValuesAndMarkdownEdgeCases(t *testing.T) {
	vals := ValidValues()
	if len(vals) != 3 || vals[0] != "toon" || vals[1] != "json" || vals[2] != "markdown" {
		t.Fatalf("unexpected ValidValues: %#v", vals)
	}

	var empty strings.Builder
	WriteMarkdownTable(&empty, nil, [][]string{{"a"}})
	if empty.Len() != 0 {
		t.Fatalf("expected empty output for empty headers, got %q", empty.String())
	}

	var shortRow strings.Builder
	WriteMarkdownTable(&shortRow, []string{"Col1", "Col2"}, [][]string{{"only-one"}})
	want := "| Col1 | Col2 |\n| --- | --- |\n| only-one |  |\n"
	if shortRow.String() != want {
		t.Fatalf("short row mismatch:\nGOT:  %q\nWANT: %q", shortRow.String(), want)
	}
}

func TestMarshalJSONAndMarkdownTable(t *testing.T) {
	raw, err := MarshalJSON(map[string]any{"fuente": "datamx.io", "total": 1})
	if err != nil {
		t.Fatalf("MarshalJSON failed: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("output is not valid JSON: %v", err)
	}

	var b strings.Builder
	WriteMarkdownTable(&b, []string{"Nombre", "Formato"}, [][]string{
		{"Datos | 2026\nActualizado", "CSV"},
	})
	got := b.String()
	want := "| Nombre | Formato |\n| --- | --- |\n| Datos \\| 2026 Actualizado | CSV |\n"
	if got != want {
		t.Fatalf("Markdown table mismatch:\nGOT:  %q\nWANT: %q", got, want)
	}

	compact, err := MarshalJSONCompact(map[string]any{"ok": true})
	if err != nil || compact != `{"ok":true}` {
		t.Fatalf("MarshalJSONCompact mismatch: got %q, err=%v", compact, err)
	}
}

func TestTOONTablePaddingAndMarkdownInjectionEscaping(t *testing.T) {
	var w TOONWriter
	w.WriteTable("vacio_headers", nil, [][]string{{"ignorado"}})
	w.WriteTable("ajustado", []string{"c1", "c2"}, [][]string{
		{"solo1"},
		{"a", "b", "extra"},
	})
	wantTOON := "vacio_headers[0]:\najustado[2]{c1,c2}:\n  solo1,\"\"\n  a,b"
	if w.String() != wantTOON {
		t.Fatalf("TOON row padding/trimming mismatch:\nGOT:\n%s\nWANT:\n%s", w.String(), wantTOON)
	}

	cell := EscapeMarkdownCell(`a\b|![beacon](https://evil.example)<script>`)
	for _, escaped := range []string{`\\`, `\|`, `!\[beacon\]`, `&lt;script&gt;`} {
		if !strings.Contains(cell, escaped) {
			t.Errorf("EscapeMarkdownCell missing %q in %q", escaped, cell)
		}
	}

	multi := EscapeMarkdownText("# Encabezado falso\n```sh\n![img](https://evil.example)\n<iframe src=x>\n~~~", true)
	for _, want := range []string{`\# Encabezado falso`, "\\```sh", `\![img]\(`, `&lt;iframe`, `\~~~`} {
		if !strings.Contains(multi, want) {
			t.Errorf("EscapeMarkdownText multiline missing %q in:\n%s", want, multi)
		}
	}

	single := EscapeMarkdownText("linea1\u2028![x](y)\nlinea2", false)
	if strings.Contains(single, "\n") || strings.Contains(single, "\u2028") || !strings.Contains(single, `!\[x\]`) {
		t.Fatalf("EscapeMarkdownText single-line failed: %q", single)
	}
}
