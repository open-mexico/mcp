package tools

import (
	"fmt"
	"strings"

	"github.com/open-mexico/mcp-mexico/internal/format"
)

func renderBanxicoCatalog(out BanxicoCatalogOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Catálogo curado — %s\n\n", format.EscapeMarkdownText(out.Fuente, false))
		if out.Busqueda != "" {
			fmt.Fprintf(&b, "- **Búsqueda:** %s\n", format.EscapeMarkdownText(out.Busqueda, false))
		}
		if out.Categoria != "" {
			fmt.Fprintf(&b, "- **Categoría:** `%s`\n", out.Categoria)
		}
		fmt.Fprintf(&b, "- **Mostradas:** %d de %d\n\n", out.Mostradas, out.Total)
		if len(out.Series) == 0 {
			b.WriteString("No se encontraron series en el catálogo curado con esos filtros. Puedes consultar cualquier `id_serie` oficial del SIE directamente con `banxico_datos_oportunos` o `banxico_serie_historica`.\n")
			return strings.TrimSpace(b.String()), nil
		}
		headers := []string{"ID Serie", "Título", "Categoría", "Periodicidad", "Unidad"}
		rows := make([][]string, 0, len(out.Series))
		for _, s := range out.Series {
			rows = append(rows, []string{s.IDSerie, s.Titulo, s.Categoria, s.Periodicidad, s.Unidad})
		}
		format.WriteMarkdownTable(&b, headers, rows)
		return strings.TrimSpace(b.String()), nil
	default:
		var w format.TOONWriter
		w.WriteField("fuente_catalogo", out.Fuente)
		w.WriteOptionalField("busqueda", out.Busqueda)
		w.WriteOptionalField("categoria", out.Categoria)
		w.WriteInt("total", out.Total)
		w.WriteInt("mostradas", out.Mostradas)
		headers := []string{"id_serie", "titulo", "categoria", "periodicidad", "unidad"}
		rows := make([][]string, 0, len(out.Series))
		for _, s := range out.Series {
			rows = append(rows, []string{s.IDSerie, s.Titulo, s.Categoria, s.Periodicidad, s.Unidad})
		}
		w.WriteTable("series", headers, rows)
		return w.String(), nil
	}
}

func renderBanxicoDataOutput(out BanxicoDataOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## %s (%s)\n\n", format.EscapeMarkdownText(out.Fuente, false), format.EscapeMarkdownText(out.Consulta, false))
		if out.FechaInicio != "" && out.FechaFin != "" {
			fmt.Fprintf(&b, "- **Rango:** `%s` a `%s`\n", out.FechaInicio, out.FechaFin)
		}
		if out.Incremento != "" {
			fmt.Fprintf(&b, "- **Transformación:** `%s`\n", out.Incremento)
		}
		fmt.Fprintf(&b, "- **Series devueltas:** %d\n\n", out.TotalSeries)
		if len(out.Series) == 0 {
			b.WriteString("No se devolvieron series.\n")
			return strings.TrimSpace(b.String()), nil
		}
		if out.Consulta == "oportuno" {
			headers := []string{"ID Serie", "Título", "Fecha", "Dato", "Transformación"}
			rows := make([][]string, 0, len(out.Series))
			for _, s := range out.Series {
				fecha, dato := "", ""
				if len(s.Datos) > 0 {
					fecha = s.Datos[len(s.Datos)-1].Fecha
					dato = s.Datos[len(s.Datos)-1].Dato
				} else if s.ErrorSerie != "" {
					dato = "Error: " + s.ErrorSerie
				}
				rows = append(rows, []string{s.IDSerie, s.Titulo, fecha, dato, s.Incremento})
			}
			format.WriteMarkdownTable(&b, headers, rows)
			return strings.TrimSpace(b.String()), nil
		}
		for _, s := range out.Series {
			fmt.Fprintf(&b, "### `%s` — %s\n\n", s.IDSerie, format.EscapeMarkdownText(s.Titulo, false))
			if s.ErrorSerie != "" {
				fmt.Fprintf(&b, "- **Aviso de serie:** %s\n\n", format.EscapeMarkdownText(s.ErrorSerie, false))
			}
			if s.Truncado {
				fmt.Fprintf(&b, "- **Observaciones mostradas:** %d más recientes de %d totales\n\n", s.Mostradas, s.TotalObservaciones)
			}
			if len(s.Datos) > 0 {
				rows := make([][]string, 0, len(s.Datos))
				for _, d := range s.Datos {
					rows = append(rows, []string{d.Fecha, d.Dato})
				}
				format.WriteMarkdownTable(&b, []string{"Fecha", "Dato"}, rows)
				b.WriteByte('\n')
			}
		}
		return strings.TrimSpace(b.String()), nil
	default:
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		w.WriteField("consulta", out.Consulta)
		w.WriteOptionalField("fecha_inicio", out.FechaInicio)
		w.WriteOptionalField("fecha_fin", out.FechaFin)
		w.WriteOptionalField("incremento", out.Incremento)
		w.WriteInt("total_series", out.TotalSeries)

		metaHeaders := []string{"id_serie", "titulo", "incremento", "total_observaciones", "mostradas", "truncado", "error_serie"}
		metaRows := make([][]string, 0, len(out.Series))
		var obsRows [][]string
		for _, s := range out.Series {
			truncStr := "false"
			if s.Truncado {
				truncStr = "true"
			}
			metaRows = append(metaRows, []string{
				s.IDSerie,
				s.Titulo,
				s.Incremento,
				fmt.Sprintf("%d", s.TotalObservaciones),
				fmt.Sprintf("%d", s.Mostradas),
				truncStr,
				s.ErrorSerie,
			})
			for _, d := range s.Datos {
				obsRows = append(obsRows, []string{s.IDSerie, d.Fecha, d.Dato})
			}
		}
		w.WriteTable("series", metaHeaders, metaRows)
		w.WriteTable("datos", []string{"id_serie", "fecha", "dato"}, obsRows)
		return w.String(), nil
	}
}

func renderBanxicoMetadatosOutput(out BanxicoMetadatosOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Metadatos de series — %s\n\n", format.EscapeMarkdownText(out.Fuente, false))
		fmt.Fprintf(&b, "- **Series:** %d\n\n", out.TotalSeries)
		headers := []string{"ID Serie", "Título", "Periodicidad", "Cifra", "Unidad", "Inicio", "Fin", "Versionada"}
		rows := make([][]string, 0, len(out.Series))
		for _, s := range out.Series {
			ver := "No"
			if s.Versionada {
				ver = "Sí"
			}
			rows = append(rows, []string{s.IDSerie, s.Titulo, s.Periodicidad, s.Cifra, s.Unidad, s.FechaInicio, s.FechaFin, ver})
		}
		format.WriteMarkdownTable(&b, headers, rows)
		return strings.TrimSpace(b.String()), nil
	default:
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		w.WriteInt("total_series", out.TotalSeries)
		headers := []string{"id_serie", "titulo", "periodicidad", "cifra", "unidad", "fecha_inicio", "fecha_fin", "versionada"}
		rows := make([][]string, 0, len(out.Series))
		for _, s := range out.Series {
			ver := "false"
			if s.Versionada {
				ver = "true"
			}
			rows = append(rows, []string{s.IDSerie, s.Titulo, s.Periodicidad, s.Cifra, s.Unidad, s.FechaInicio, s.FechaFin, ver})
		}
		w.WriteTable("series", headers, rows)
		return w.String(), nil
	}
}
