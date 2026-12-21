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
		fmt.Fprintf(&b, "## Resultados en %s\n\n", format.EscapeMarkdownText(out.Fuente, false))
		if out.Portal != "" {
			fmt.Fprintf(&b, "- **Portal:** `%s`\n", out.Portal)
		}
		if out.Consulta != "" {
			fmt.Fprintf(&b, "- **Consulta:** %s\n", format.EscapeMarkdownText(out.Consulta, false))
		}
		fmt.Fprintf(&b, "- **Total encontrados:** %d\n", out.Total)
		fmt.Fprintf(&b, "- **Mostrados:** %d (inicio: %d, límite: %d)\n", out.Mostrados, out.Inicio, out.Limite)
		if out.HayMas && out.SiguienteInicio != nil {
			fmt.Fprintf(&b, "- **Siguiente página:** `inicio=%d`\n", *out.SiguienteInicio)
		}
		if out.HayMas && out.SiguienteCursor != "" {
			fmt.Fprintf(&b, "- **Siguiente cursor federado:** `cursor=%s`\n", out.SiguienteCursor)
		}
		if out.Aviso != "" {
			fmt.Fprintf(&b, "- **Aviso:** %s\n", format.EscapeMarkdownText(out.Aviso, false))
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
				orgLabel := ds.Organizacion
				if ds.OrganizacionID != "" && !strings.EqualFold(ds.OrganizacionID, ds.Organizacion) {
					if orgLabel != "" {
						orgLabel = orgLabel + " (" + ds.OrganizacionID + ")"
					} else {
						orgLabel = ds.OrganizacionID
					}
				}
				rows = append(rows, []string{
					ds.Portal,
					ds.Nombre,
					ds.Titulo,
					orgLabel,
					strconv.Itoa(ds.NumRecursos),
					strings.Join(ds.FormatosRecursos, ", "),
					ds.Actualizado,
					truncateText(ds.Descripcion, maxMarkdownDesc),
					ds.URL,
				})
			}
			format.WriteMarkdownTable(&b, headers, rows)
		}

		if out.Facetas != nil {
			writeMarkdownFacets(&b, out.Facetas)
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
		w.WriteOptionalField("siguiente_cursor", out.SiguienteCursor)
		w.WriteOptionalField("aviso", out.Aviso)

		headers := []string{"portal", "id", "nombre", "titulo", "organizacion_id", "organizacion", "etiquetas", "num_recursos", "formatos", "actualizado", "url", "descripcion"}
		rows := make([][]string, 0, len(out.Conjuntos))
		for _, ds := range out.Conjuntos {
			rows = append(rows, []string{
				ds.Portal,
				ds.ID,
				ds.Nombre,
				ds.Titulo,
				ds.OrganizacionID,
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

		if out.Facetas != nil {
			writeTOONFacets(&w, out.Facetas)
		}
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

func writeMarkdownFacets(b *strings.Builder, f *SearchFacets) {
	writeFacetGroup := func(title string, items []FacetCount) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(b, "\n\n### %s\n\n", title)
		rows := make([][]string, 0, len(items))
		for _, it := range items {
			rows = append(rows, []string{it.ID, firstNonEmpty(it.Nombre, it.ID), strconv.Itoa(it.Total)})
		}
		format.WriteMarkdownTable(b, []string{"ID", "Nombre", "Total"}, rows)
	}
	writeFacetGroup("Facetas: Organizaciones", f.Organizaciones)
	writeFacetGroup("Facetas: Formatos", f.Formatos)
	writeFacetGroup("Facetas: Etiquetas", f.Etiquetas)
}

func writeTOONFacets(w *format.TOONWriter, f *SearchFacets) {
	writeGroup := func(key string, items []FacetCount) {
		if len(items) == 0 {
			return
		}
		rows := make([][]string, 0, len(items))
		for _, it := range items {
			rows = append(rows, []string{it.ID, firstNonEmpty(it.Nombre, it.ID), strconv.Itoa(it.Total)})
		}
		w.WriteTable(key, []string{"id", "nombre", "total"}, rows)
	}
	writeGroup("facetas_organizaciones", f.Organizaciones)
	writeGroup("facetas_formatos", f.Formatos)
	writeGroup("facetas_etiquetas", f.Etiquetas)
}

func renderDetailOutput(out DatasetDetailOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## %s\n\n", format.EscapeMarkdownText(out.Titulo, false))
		if out.Portal != "" {
			fmt.Fprintf(&b, "- **Portal:** `%s` (%s)\n", out.Portal, out.Fuente)
		}
		fmt.Fprintf(&b, "- **ID:** `%s`\n", out.ID)
		fmt.Fprintf(&b, "- **Nombre (slug):** `%s`\n", format.EscapeMarkdownText(out.Nombre, false))
		if out.Organizacion != "" || out.OrganizacionID != "" {
			if out.OrganizacionID != "" && out.Organizacion != "" && !strings.EqualFold(out.Organizacion, out.OrganizacionID) {
				fmt.Fprintf(&b, "- **Organización:** %s (`%s`)\n", format.EscapeMarkdownText(out.Organizacion, false), format.EscapeMarkdownText(out.OrganizacionID, false))
			} else {
				fmt.Fprintf(&b, "- **Organización:** %s\n", format.EscapeMarkdownText(firstNonEmpty(out.Organizacion, out.OrganizacionID), false))
			}
		}
		if out.Licencia != "" {
			fmt.Fprintf(&b, "- **Licencia:** %s\n", format.EscapeMarkdownText(out.Licencia, false))
		}
		if out.Creado != "" {
			fmt.Fprintf(&b, "- **Creado:** %s\n", out.Creado)
		}
		if out.Actualizado != "" {
			fmt.Fprintf(&b, "- **Actualizado:** %s\n", out.Actualizado)
		}
		if len(out.Etiquetas) > 0 {
			escapedTags := make([]string, len(out.Etiquetas))
			for i, t := range out.Etiquetas {
				escapedTags[i] = format.EscapeMarkdownText(t, false)
			}
			fmt.Fprintf(&b, "- **Etiquetas:** %s\n", strings.Join(escapedTags, ", "))
		}
		if out.Aviso != "" {
			fmt.Fprintf(&b, "- **Aviso:** %s\n", format.EscapeMarkdownText(out.Aviso, false))
		}
		fmt.Fprintf(&b, "- **URL:** %s\n\n", out.URL)

		if out.Descripcion != "" {
			b.WriteString("### Descripción\n\n")
			b.WriteString(format.EscapeMarkdownText(out.Descripcion, true))
			b.WriteString("\n\n")
		}

		fmt.Fprintf(&b, "### Recursos (%d de %d)\n\n", out.RecursosMostrados, out.TotalRecursos)
		if len(out.Recursos) == 0 {
			b.WriteString("Este conjunto de datos no tiene recursos publicados.\n")
			return strings.TrimSpace(b.String()), nil
		}

		headers := []string{"ID", "Nombre", "Formato", "DataStore", "Tamaño", "Actualizado", "URL"}
		rows := make([][]string, 0, len(out.Recursos))
		for _, r := range out.Recursos {
			sizeDisplay := firstNonEmpty(r.TamanoLegible, r.Tamano)
			dsFlag := "no"
			if r.DatastoreActivo {
				dsFlag = "sí"
			}
			rows = append(rows, []string{r.ID, r.Nombre, r.Formato, dsFlag, sizeDisplay, r.Actualizado, r.URL})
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
		w.WriteOptionalField("organizacion_id", out.OrganizacionID)
		w.WriteOptionalField("organizacion", out.Organizacion)
		w.WriteOptionalField("licencia", out.Licencia)
		w.WriteOptionalField("creado", out.Creado)
		w.WriteOptionalField("actualizado", out.Actualizado)
		w.WriteField("url", out.URL)
		w.WriteOptionalField("aviso", out.Aviso)
		w.WriteOptionalField("descripcion", out.Descripcion)
		if len(out.Etiquetas) > 0 {
			w.WriteInlineList("etiquetas", out.Etiquetas)
		}
		w.WriteInt("total_recursos", out.TotalRecursos)
		w.WriteInt("recursos_mostrados", out.RecursosMostrados)
		w.WriteBool("recursos_truncados", out.RecursosTruncados)

		headers := []string{"id", "nombre", "formato", "datastore", "tamano_legible", "actualizado", "url", "descripcion"}
		rows := make([][]string, 0, len(out.Recursos))
		for _, r := range out.Recursos {
			sizeDisplay := firstNonEmpty(r.TamanoLegible, r.Tamano)
			dsStr := "false"
			if r.DatastoreActivo {
				dsStr = "true"
			}
			rows = append(rows, []string{r.ID, r.Nombre, r.Formato, dsStr, sizeDisplay, r.Actualizado, r.URL, r.Descripcion})
		}
		w.WriteTable("recursos", headers, rows)
		return w.String(), nil
	}
}
