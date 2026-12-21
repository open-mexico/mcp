package tools

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/open-mexico/mcp-mexico/internal/format"
)

func renderSearchOutput(out SearchDatasetsOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Resultados en %s\n\n", out.Fuente)
		if out.Portal != "" {
			fmt.Fprintf(&b, "- **Portal:** `%s`\n", out.Portal)
		}
		if out.Consulta != "" {
			fmt.Fprintf(&b, "- **Consulta:** %s\n", out.Consulta)
		}
		fmt.Fprintf(&b, "- **Total encontrados:** %d\n", out.Total)
		fmt.Fprintf(&b, "- **Mostrados:** %d (inicio: %d, límite: %d)\n", out.Mostrados, out.Inicio, out.Limite)
		if out.HayMas && out.SiguienteInicio != nil {
			fmt.Fprintf(&b, "- **Siguiente página:** `inicio=%d`\n", *out.SiguienteInicio)
		}
		if out.Aviso != "" {
			fmt.Fprintf(&b, "- **Aviso:** %s\n", out.Aviso)
		}
		b.WriteByte('\n')

		if len(out.Conjuntos) == 0 {
			if out.Total > 0 && out.Inicio >= out.Total {
				fmt.Fprintf(&b, "No hay resultados en `inicio=%d`; el total disponible es %d. Usa un valor menor que %d.\n", out.Inicio, out.Total, out.Total)
			} else {
				b.WriteString("No se encontraron conjuntos de datos con los criterios indicados.\n")
			}
		} else {
			headers := []string{"Portal", "Nombre", "Título", "Organización", "Recursos", "Formatos", "Actualizado", "Descripción", "URL"}
			rows := make([][]string, 0, len(out.Conjuntos))
			for _, ds := range out.Conjuntos {
				rows = append(rows, []string{
					ds.Portal,
					ds.Nombre,
					ds.Titulo,
					ds.Organizacion,
					strconv.Itoa(ds.NumRecursos),
					strings.Join(ds.FormatosRecursos, ", "),
					ds.Actualizado,
					truncateText(ds.Descripcion, maxMarkdownDesc),
					ds.URL,
				})
			}
			format.WriteMarkdownTable(&b, headers, rows)
		}

		if len(out.ConteoPorPortal) > 0 {
			b.WriteString("\n\n### Conteo por portal\n\n")
			cHeaders := []string{"Portal", "Nombre", "Total"}
			cRows := make([][]string, 0, len(out.ConteoPorPortal))
			for _, c := range out.ConteoPorPortal {
				cRows = append(cRows, []string{c.Portal, c.Nombre, strconv.Itoa(c.Total)})
			}
			format.WriteMarkdownTable(&b, cHeaders, cRows)
		}
		if len(out.ErroresPortales) > 0 {
			b.WriteString("\n\n### Portales no disponibles\n\n")
			eHeaders := []string{"Portal", "Error"}
			eRows := make([][]string, 0, len(out.ErroresPortales))
			for _, e := range out.ErroresPortales {
				eRows = append(eRows, []string{e.Portal, e.Error})
			}
			format.WriteMarkdownTable(&b, eHeaders, eRows)
		}
		return strings.TrimSpace(b.String()), nil
	default: // format.FormatTOON
		var w format.TOONWriter
		w.WriteOptionalField("portal", out.Portal)
		w.WriteField("fuente", out.Fuente)
		if out.PortalesConsultados > 0 {
			w.WriteInt("portales_consultados", out.PortalesConsultados)
			w.WriteInt("portales_exitosos", out.PortalesExitosos)
		}
		w.WriteOptionalField("consulta", out.Consulta)
		w.WriteInt("total", out.Total)
		w.WriteInt("inicio", out.Inicio)
		w.WriteInt("limite", out.Limite)
		w.WriteInt("mostrados", out.Mostrados)
		w.WriteBool("hay_mas", out.HayMas)
		if out.SiguienteInicio != nil {
			w.WriteInt("siguiente_inicio", *out.SiguienteInicio)
		}
		w.WriteOptionalField("aviso", out.Aviso)

		headers := []string{"portal", "id", "nombre", "titulo", "organizacion", "etiquetas", "num_recursos", "formatos", "actualizado", "url", "descripcion"}
		rows := make([][]string, 0, len(out.Conjuntos))
		for _, ds := range out.Conjuntos {
			rows = append(rows, []string{
				ds.Portal,
				ds.ID,
				ds.Nombre,
				ds.Titulo,
				ds.Organizacion,
				strings.Join(ds.Etiquetas, "|"),
				strconv.Itoa(ds.NumRecursos),
				strings.Join(ds.FormatosRecursos, "|"),
				ds.Actualizado,
				ds.URL,
				ds.Descripcion,
			})
		}
		w.WriteTable("conjuntos", headers, rows)

		if len(out.ConteoPorPortal) > 0 {
			cHeaders := []string{"portal", "nombre", "total"}
			cRows := make([][]string, 0, len(out.ConteoPorPortal))
			for _, c := range out.ConteoPorPortal {
				cRows = append(cRows, []string{c.Portal, c.Nombre, strconv.Itoa(c.Total)})
			}
			w.WriteTable("conteo_por_portal", cHeaders, cRows)
		}
		if len(out.ErroresPortales) > 0 {
			eHeaders := []string{"portal", "error"}
			eRows := make([][]string, 0, len(out.ErroresPortales))
			for _, e := range out.ErroresPortales {
				eRows = append(eRows, []string{e.Portal, e.Error})
			}
			w.WriteTable("errores_portales", eHeaders, eRows)
		}
		return w.String(), nil
	}
}

func renderDetailOutput(out DatasetDetailOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## %s\n\n", out.Titulo)
		if out.Portal != "" {
			fmt.Fprintf(&b, "- **Portal:** `%s` (%s)\n", out.Portal, out.Fuente)
		}
		fmt.Fprintf(&b, "- **ID:** `%s`\n", out.ID)
		fmt.Fprintf(&b, "- **Nombre (slug):** `%s`\n", out.Nombre)
		if out.Organizacion != "" {
			fmt.Fprintf(&b, "- **Organización:** %s\n", out.Organizacion)
		}
		if out.Licencia != "" {
			fmt.Fprintf(&b, "- **Licencia:** %s\n", out.Licencia)
		}
		if out.Creado != "" {
			fmt.Fprintf(&b, "- **Creado:** %s\n", out.Creado)
		}
		if out.Actualizado != "" {
			fmt.Fprintf(&b, "- **Actualizado:** %s\n", out.Actualizado)
		}
		if len(out.Etiquetas) > 0 {
			fmt.Fprintf(&b, "- **Etiquetas:** %s\n", strings.Join(out.Etiquetas, ", "))
		}
		fmt.Fprintf(&b, "- **URL:** %s\n\n", out.URL)

		if out.Descripcion != "" {
			b.WriteString("### Descripción\n\n")
			b.WriteString(out.Descripcion)
			b.WriteString("\n\n")
		}

		fmt.Fprintf(&b, "### Recursos (%d de %d)\n\n", out.RecursosMostrados, out.TotalRecursos)
		if len(out.Recursos) == 0 {
			b.WriteString("Este conjunto de datos no tiene recursos publicados.\n")
			return strings.TrimSpace(b.String()), nil
		}

		headers := []string{"Nombre", "Formato", "Tamaño", "Actualizado", "URL"}
		rows := make([][]string, 0, len(out.Recursos))
		for _, r := range out.Recursos {
			sizeDisplay := firstNonEmpty(r.TamanoLegible, r.Tamano)
			rows = append(rows, []string{r.Nombre, r.Formato, sizeDisplay, r.Actualizado, r.URL})
		}
		format.WriteMarkdownTable(&b, headers, rows)
		if out.RecursosTruncados {
			fmt.Fprintf(&b, "\n> Se mostraron %d de %d recursos. Usa `max_recursos` (máx. %d) para ver más.\n", out.RecursosMostrados, out.TotalRecursos, maxResourcesLimit)
		}
		return strings.TrimSpace(b.String()), nil
	default: // format.FormatTOON
		var w format.TOONWriter
		w.WriteField("portal", out.Portal)
		w.WriteField("fuente", out.Fuente)
		w.WriteField("id", out.ID)
		w.WriteField("nombre", out.Nombre)
		w.WriteField("titulo", out.Titulo)
		w.WriteOptionalField("organizacion", out.Organizacion)
		w.WriteOptionalField("licencia", out.Licencia)
		w.WriteOptionalField("creado", out.Creado)
		w.WriteOptionalField("actualizado", out.Actualizado)
		w.WriteField("url", out.URL)
		w.WriteOptionalField("descripcion", out.Descripcion)
		if len(out.Etiquetas) > 0 {
			w.WriteInlineList("etiquetas", out.Etiquetas)
		}
		w.WriteInt("total_recursos", out.TotalRecursos)
		w.WriteInt("recursos_mostrados", out.RecursosMostrados)
		w.WriteBool("recursos_truncados", out.RecursosTruncados)

		headers := []string{"id", "nombre", "formato", "tamano_legible", "actualizado", "url", "descripcion"}
		rows := make([][]string, 0, len(out.Recursos))
		for _, r := range out.Recursos {
			sizeDisplay := firstNonEmpty(r.TamanoLegible, r.Tamano)
			rows = append(rows, []string{r.ID, r.Nombre, r.Formato, sizeDisplay, r.Actualizado, r.URL, r.Descripcion})
		}
		w.WriteTable("recursos", headers, rows)
		return w.String(), nil
	}
}
