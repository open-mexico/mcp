package tools

import (
	"fmt"
	"strings"

	"github.com/open-mexico/mcp-mexico/internal/format"
)

func renderINEGIIndicadoresCatalog(out INEGIIndicadoresCatalogOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Catálogo curado — %s\n\n", format.EscapeMarkdownText(out.Fuente, false))
		if out.Busqueda != "" {
			fmt.Fprintf(&b, "- **Búsqueda:** %s\n", format.EscapeMarkdownText(out.Busqueda, false))
		}
		if out.Tema != "" {
			fmt.Fprintf(&b, "- **Tema:** `%s`\n", out.Tema)
		}
		if out.FiltroBanco != "" {
			fmt.Fprintf(&b, "- **Banco:** `%s`\n", out.FiltroBanco)
		}
		fmt.Fprintf(&b, "- **Mostrados:** %d de %d\n\n", out.Mostrados, out.Total)
		if len(out.Indicadores) == 0 {
			b.WriteString("No se encontraron indicadores en el catálogo curado con esos filtros. Aún puedes consultar cualquier ID numérico oficial del INEGI directamente con `inegi_consultar_indicador`.\n")
			return strings.TrimSpace(b.String()), nil
		}
		headers := []string{"ID", "Nombre", "Banco", "Tema", "Periodicidad", "Unidad", "Cobertura"}
		rows := make([][]string, 0, len(out.Indicadores))
		for _, ind := range out.Indicadores {
			rows = append(rows, []string{ind.ID, ind.Nombre, ind.Fuente, ind.Tema, ind.Periodicidad, ind.Unidad, ind.Cobertura})
		}
		format.WriteMarkdownTable(&b, headers, rows)
		return strings.TrimSpace(b.String()), nil
	default:
		var w format.TOONWriter
		w.WriteField("fuente_catalogo", out.Fuente)
		w.WriteOptionalField("busqueda", out.Busqueda)
		w.WriteOptionalField("tema", out.Tema)
		w.WriteOptionalField("filtro_banco", out.FiltroBanco)
		w.WriteInt("total", out.Total)
		w.WriteInt("mostrados", out.Mostrados)
		headers := []string{"id_indicador", "nombre", "fuente", "tema", "periodicidad", "unidad", "cobertura"}
		rows := make([][]string, 0, len(out.Indicadores))
		for _, ind := range out.Indicadores {
			rows = append(rows, []string{ind.ID, ind.Nombre, ind.Fuente, ind.Tema, ind.Periodicidad, ind.Unidad, ind.Cobertura})
		}
		w.WriteTable("indicadores", headers, rows)
		return w.String(), nil
	}
}

func renderINEGIConsultarIndicador(out INEGIConsultarIndicadorOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## %s\n\n", format.EscapeMarkdownText(out.Fuente, false))
		fmt.Fprintf(&b, "- **Banco resuelto:** `%s`\n", out.BancoResuelto)
		fmt.Fprintf(&b, "- **Área geográfica:** %s\n", format.EscapeMarkdownText(out.AreaGeografica, false))
		fmt.Fprintf(&b, "- **Solo dato más reciente:** `%v`\n", out.Recientes)
		fmt.Fprintf(&b, "- **Series encontradas:** %d\n", out.TotalSeries)
		if out.Aviso != "" {
			fmt.Fprintf(&b, "- **Aviso:** %s\n", format.EscapeMarkdownText(out.Aviso, false))
		}
		b.WriteByte('\n')
		if len(out.Series) == 0 {
			b.WriteString("No se encontraron observaciones para los parámetros indicados.\n")
			return strings.TrimSpace(b.String()), nil
		}
		for _, s := range out.Series {
			title := s.IDIndicador
			if s.Nombre != "" {
				title = s.IDIndicador + " — " + s.Nombre
			}
			fmt.Fprintf(&b, "### %s\n\n", format.EscapeMarkdownText(title, false))
			if s.Unidad != "" {
				fmt.Fprintf(&b, "- **Unidad:** %s\n", format.EscapeMarkdownText(s.Unidad, false))
			}
			if s.Frecuencia != "" {
				fmt.Fprintf(&b, "- **Periodicidad:** %s\n", format.EscapeMarkdownText(s.Frecuencia, false))
			}
			if s.UltimaActualizacion != "" {
				fmt.Fprintf(&b, "- **Última actualización:** %s\n", format.EscapeMarkdownText(s.UltimaActualizacion, false))
			}
			if s.Truncado {
				fmt.Fprintf(&b, "- **Observaciones mostradas:** %d más recientes de %d totales\n", s.Mostradas, s.TotalObservaciones)
			}
			b.WriteByte('\n')
			headers := []string{"Periodo", "Valor", "Cobertura", "Estatus"}
			rows := make([][]string, 0, len(s.Observaciones))
			for _, o := range s.Observaciones {
				rows = append(rows, []string{o.Periodo, o.Valor, o.Area, o.Estatus})
			}
			format.WriteMarkdownTable(&b, headers, rows)
			b.WriteByte('\n')
		}
		return strings.TrimSpace(b.String()), nil
	default:
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		w.WriteField("banco_resuelto", out.BancoResuelto)
		w.WriteField("area_geografica", out.AreaGeografica)
		w.WriteBool("recientes", out.Recientes)
		w.WriteInt("total_series", out.TotalSeries)
		w.WriteOptionalField("aviso", out.Aviso)

		metaHeaders := []string{"id_indicador", "nombre", "frecuencia", "unidad", "ultima_actualizacion", "total_observaciones", "mostradas", "truncado"}
		metaRows := make([][]string, 0, len(out.Series))
		var obsRows [][]string
		for _, s := range out.Series {
			truncStr := "false"
			if s.Truncado {
				truncStr = "true"
			}
			metaRows = append(metaRows, []string{
				s.IDIndicador,
				s.Nombre,
				firstNonEmpty(s.Frecuencia, s.FrecuenciaClave),
				firstNonEmpty(s.Unidad, s.UnidadClave),
				s.UltimaActualizacion,
				fmt.Sprintf("%d", s.TotalObservaciones),
				fmt.Sprintf("%d", s.Mostradas),
				truncStr,
			})
			for _, o := range s.Observaciones {
				obsRows = append(obsRows, []string{s.IDIndicador, o.Periodo, o.Valor, o.Area, o.Estatus})
			}
		}
		w.WriteTable("series", metaHeaders, metaRows)
		w.WriteTable("observaciones", []string{"id_indicador", "periodo", "valor", "cobertura_geografica", "estatus"}, obsRows)
		return w.String(), nil
	}
}

func renderINEGIMetadatosIndicador(out INEGIMetadatosIndicadorOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		title := out.IDIndicador
		if out.Nombre != "" {
			title = out.IDIndicador + " — " + out.Nombre
		}
		fmt.Fprintf(&b, "## %s\n\n", format.EscapeMarkdownText(title, false))
		fmt.Fprintf(&b, "- **Fuente:** %s (`%s`)\n", format.EscapeMarkdownText(out.Fuente, false), out.BancoResuelto)
		if out.Unidad != "" || out.UnidadClave != "" {
			fmt.Fprintf(&b, "- **Unidad:** %s (clave `%s`)\n", format.EscapeMarkdownText(firstNonEmpty(out.Unidad, "N/D"), false), out.UnidadClave)
		}
		if out.Frecuencia != "" || out.FrecuenciaClave != "" {
			fmt.Fprintf(&b, "- **Periodicidad:** %s (clave `%s`)\n", format.EscapeMarkdownText(firstNonEmpty(out.Frecuencia, "N/D"), false), out.FrecuenciaClave)
		}
		if out.Tema != "" || out.TemaClave != "" {
			fmt.Fprintf(&b, "- **Tema:** %s (clave `%s`)\n", format.EscapeMarkdownText(firstNonEmpty(out.Tema, "N/D"), false), out.TemaClave)
		}
		if out.UltimaActualizacion != "" {
			fmt.Fprintf(&b, "- **Última actualización:** %s\n", format.EscapeMarkdownText(out.UltimaActualizacion, false))
		}
		if out.UltimoPeriodo != "" {
			fmt.Fprintf(&b, "- **Último dato nacional:** `%s` (%s)\n", out.UltimoValor, format.EscapeMarkdownText(out.UltimoPeriodo, false))
		}
		return strings.TrimSpace(b.String()), nil
	default:
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		w.WriteField("banco_resuelto", out.BancoResuelto)
		w.WriteField("id_indicador", out.IDIndicador)
		w.WriteOptionalField("nombre", out.Nombre)
		w.WriteOptionalField("unidad_clave", out.UnidadClave)
		w.WriteOptionalField("unidad", out.Unidad)
		w.WriteOptionalField("multiplicador_unidad", out.MultiplicadorUnidad)
		w.WriteOptionalField("frecuencia_clave", out.FrecuenciaClave)
		w.WriteOptionalField("frecuencia", out.Frecuencia)
		w.WriteOptionalField("tema_clave", out.TemaClave)
		w.WriteOptionalField("tema", out.Tema)
		w.WriteOptionalField("fuentes_clave", out.FuentesClave)
		w.WriteOptionalField("nota_clave", out.NotaClave)
		w.WriteOptionalField("ultima_actualizacion", out.UltimaActualizacion)
		w.WriteOptionalField("ultimo_periodo", out.UltimoPeriodo)
		w.WriteOptionalField("ultimo_valor", out.UltimoValor)
		return w.String(), nil
	}
}
