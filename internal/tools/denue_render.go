package tools

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/open-mexico/mcp-mexico/internal/format"
)

func renderDENUESearchOutput(out DENUESearchOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## %s (%s)\n\n", format.EscapeMarkdownText(out.Fuente, false), format.EscapeMarkdownText(out.Metodo, false))
		fmt.Fprintf(&b, "- **Condición:** %s\n", format.EscapeMarkdownText(out.Condicion, false))
		if out.Entidad != "" {
			fmt.Fprintf(&b, "- **Entidad:** %s\n", format.EscapeMarkdownText(out.Entidad, false))
		}
		if out.Municipio != "" {
			fmt.Fprintf(&b, "- **Municipio:** `%s`\n", out.Municipio)
		}
		if out.Localidad != "" {
			fmt.Fprintf(&b, "- **Localidad:** `%s`\n", out.Localidad)
		}
		if out.Actividad != "" {
			fmt.Fprintf(&b, "- **Actividad SCIAN:** `%s`\n", out.Actividad)
		}
		if out.Estrato != "" {
			fmt.Fprintf(&b, "- **Estrato:** %s\n", format.EscapeMarkdownText(out.Estrato, false))
		}
		if out.Latitud != nil && out.Longitud != nil && out.RadioMetros != nil {
			fmt.Fprintf(&b, "- **Centro:** `%.6f, %.6f` (radio: %d m)\n", *out.Latitud, *out.Longitud, *out.RadioMetros)
		}
		if out.Inicio > 0 {
			fmt.Fprintf(&b, "- **Mostrados:** %d (inicio: %d, límite: %d)\n", out.Mostrados, out.Inicio, out.Limite)
		} else {
			fmt.Fprintf(&b, "- **Mostrados:** %d de %d devueltos por la API (límite: %d)\n", out.Mostrados, out.TotalDevueltosAPI, out.Limite)
		}
		if out.HayMas && out.SiguienteInicio != nil {
			fmt.Fprintf(&b, "- **Siguiente página:** `inicio=%d`\n", *out.SiguienteInicio)
		}
		if out.Aviso != "" {
			fmt.Fprintf(&b, "- **Aviso:** %s\n", format.EscapeMarkdownText(out.Aviso, false))
		}
		b.WriteByte('\n')

		if len(out.Establecimientos) == 0 {
			b.WriteString("No se encontraron establecimientos con los criterios indicados.\n")
			return strings.TrimSpace(b.String()), nil
		}

		headers := []string{"ID", "Nombre", "Clase de actividad", "Estrato", "Dirección", "Ubicación", "Teléfono", "Latitud", "Longitud"}
		rows := make([][]string, 0, len(out.Establecimientos))
		for _, e := range out.Establecimientos {
			addr := e.Direccion
			if e.Colonia != "" {
				if addr != "" {
					addr += ", Col. " + e.Colonia
				} else {
					addr = "Col. " + e.Colonia
				}
			}
			if e.CodigoPostal != "" {
				if addr != "" {
					addr += ", C.P. " + e.CodigoPostal
				} else {
					addr = "C.P. " + e.CodigoPostal
				}
			}
			rows = append(rows, []string{
				e.ID,
				e.Nombre,
				e.ClaseActividad,
				e.Estrato,
				addr,
				e.Ubicacion,
				e.Telefono,
				e.Latitud,
				e.Longitud,
			})
		}
		format.WriteMarkdownTable(&b, headers, rows)
		return strings.TrimSpace(b.String()), nil
	default: // format.FormatTOON
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		w.WriteField("metodo", out.Metodo)
		w.WriteField("condicion", out.Condicion)
		w.WriteOptionalField("entidad", out.Entidad)
		w.WriteOptionalField("municipio", out.Municipio)
		w.WriteOptionalField("localidad", out.Localidad)
		w.WriteOptionalField("actividad", out.Actividad)
		w.WriteOptionalField("estrato", out.Estrato)
		if out.Latitud != nil {
			w.WriteField("latitud", strconv.FormatFloat(*out.Latitud, 'f', -1, 64))
		}
		if out.Longitud != nil {
			w.WriteField("longitud", strconv.FormatFloat(*out.Longitud, 'f', -1, 64))
		}
		if out.RadioMetros != nil {
			w.WriteInt("radio_metros", *out.RadioMetros)
		}
		if out.Inicio > 0 {
			w.WriteInt("inicio", out.Inicio)
		}
		w.WriteInt("limite", out.Limite)
		w.WriteInt("total_devueltos_api", out.TotalDevueltosAPI)
		w.WriteInt("mostrados", out.Mostrados)
		w.WriteBool("hay_mas", out.HayMas)
		if out.SiguienteInicio != nil {
			w.WriteInt("siguiente_inicio", *out.SiguienteInicio)
		}
		w.WriteOptionalField("aviso", out.Aviso)

		headers := []string{"id", "clee", "nombre", "razon_social", "clase_actividad", "estrato", "direccion", "colonia", "codigo_postal", "ubicacion", "telefono", "sitio_web", "latitud", "longitud"}
		rows := make([][]string, 0, len(out.Establecimientos))
		for _, e := range out.Establecimientos {
			rows = append(rows, []string{
				e.ID,
				e.CLEE,
				e.Nombre,
				e.RazonSocial,
				e.ClaseActividad,
				e.Estrato,
				e.Direccion,
				e.Colonia,
				e.CodigoPostal,
				e.Ubicacion,
				e.Telefono,
				e.SitioWeb,
				e.Latitud,
				e.Longitud,
			})
		}
		w.WriteTable("establecimientos", headers, rows)
		return w.String(), nil
	}
}

func renderDENUEFichaOutput(out DENUEFichaOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		e := out.Establecimiento
		var b strings.Builder
		fmt.Fprintf(&b, "## %s\n\n", format.EscapeMarkdownText(firstNonEmpty(e.Nombre, "Establecimiento "+e.ID), false))
		fmt.Fprintf(&b, "- **Fuente:** %s\n", format.EscapeMarkdownText(out.Fuente, false))
		fmt.Fprintf(&b, "- **ID:** `%s`\n", e.ID)
		if e.CLEE != "" {
			fmt.Fprintf(&b, "- **CLEE:** `%s`\n", e.CLEE)
		}
		if e.RazonSocial != "" {
			fmt.Fprintf(&b, "- **Razón social:** %s\n", format.EscapeMarkdownText(e.RazonSocial, false))
		}
		if e.ClaseActividad != "" {
			fmt.Fprintf(&b, "- **Clase de actividad:** %s\n", format.EscapeMarkdownText(e.ClaseActividad, false))
		}
		if e.Estrato != "" {
			fmt.Fprintf(&b, "- **Estrato:** %s\n", format.EscapeMarkdownText(e.Estrato, false))
		}
		if e.Tipo != "" {
			fmt.Fprintf(&b, "- **Tipo:** %s\n", format.EscapeMarkdownText(e.Tipo, false))
		}
		if e.Direccion != "" {
			fmt.Fprintf(&b, "- **Dirección:** %s\n", format.EscapeMarkdownText(e.Direccion, false))
		}
		if e.Colonia != "" {
			fmt.Fprintf(&b, "- **Colonia:** %s\n", format.EscapeMarkdownText(e.Colonia, false))
		}
		if e.CodigoPostal != "" {
			fmt.Fprintf(&b, "- **Código postal:** `%s`\n", e.CodigoPostal)
		}
		if e.Ubicacion != "" {
			fmt.Fprintf(&b, "- **Ubicación:** %s\n", format.EscapeMarkdownText(e.Ubicacion, false))
		}
		if e.Telefono != "" {
			fmt.Fprintf(&b, "- **Teléfono:** %s\n", format.EscapeMarkdownText(e.Telefono, false))
		}
		if e.Correo != "" {
			fmt.Fprintf(&b, "- **Correo:** %s\n", format.EscapeMarkdownText(e.Correo, false))
		}
		if e.SitioWeb != "" {
			fmt.Fprintf(&b, "- **Sitio web:** %s\n", format.EscapeMarkdownText(e.SitioWeb, false))
		}
		if e.Latitud != "" && e.Longitud != "" {
			fmt.Fprintf(&b, "- **Coordenadas:** `%s, %s`\n", e.Latitud, e.Longitud)
		}
		if e.CentroComercial != "" {
			fmt.Fprintf(&b, "- **Centro comercial:** %s\n", format.EscapeMarkdownText(e.CentroComercial, false))
		}
		if e.TipoCentroComercial != "" {
			fmt.Fprintf(&b, "- **Tipo centro comercial:** %s\n", format.EscapeMarkdownText(e.TipoCentroComercial, false))
		}
		if e.NumeroLocal != "" {
			fmt.Fprintf(&b, "- **Número de local:** %s\n", format.EscapeMarkdownText(e.NumeroLocal, false))
		}
		return strings.TrimSpace(b.String()), nil
	default: // format.FormatTOON
		e := out.Establecimiento
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		w.WriteField("metodo", out.Metodo)
		w.WriteField("id", e.ID)
		w.WriteOptionalField("clee", e.CLEE)
		w.WriteOptionalField("nombre", e.Nombre)
		w.WriteOptionalField("razon_social", e.RazonSocial)
		w.WriteOptionalField("clase_actividad", e.ClaseActividad)
		w.WriteOptionalField("estrato", e.Estrato)
		w.WriteOptionalField("tipo", e.Tipo)
		w.WriteOptionalField("direccion", e.Direccion)
		w.WriteOptionalField("colonia", e.Colonia)
		w.WriteOptionalField("codigo_postal", e.CodigoPostal)
		w.WriteOptionalField("ubicacion", e.Ubicacion)
		w.WriteOptionalField("telefono", e.Telefono)
		w.WriteOptionalField("correo", e.Correo)
		w.WriteOptionalField("sitio_web", e.SitioWeb)
		w.WriteOptionalField("latitud", e.Latitud)
		w.WriteOptionalField("longitud", e.Longitud)
		w.WriteOptionalField("centro_comercial", e.CentroComercial)
		w.WriteOptionalField("tipo_centro_comercial", e.TipoCentroComercial)
		w.WriteOptionalField("numero_local", e.NumeroLocal)
		return w.String(), nil
	}
}

func renderDENUECountOutput(out DENUECountOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Conteo de establecimientos — %s\n\n", format.EscapeMarkdownText(out.Fuente, false))
		fmt.Fprintf(&b, "- **Actividad SCIAN:** `%s`\n", out.Actividad)
		fmt.Fprintf(&b, "- **Área geográfica:** %s\n", format.EscapeMarkdownText(out.AreaGeografica, false))
		fmt.Fprintf(&b, "- **Estrato:** %s\n", format.EscapeMarkdownText(out.Estrato, false))
		fmt.Fprintf(&b, "- **Total de establecimientos:** %d\n", out.Total)
		if out.Aviso != "" {
			fmt.Fprintf(&b, "- **Aviso:** %s\n", format.EscapeMarkdownText(out.Aviso, false))
		}
		if len(out.Desglose) > 0 {
			b.WriteString("\n### Desglose\n\n")
			headers := []string{"Actividad", "Área geográfica", "Total"}
			rows := make([][]string, 0, len(out.Desglose))
			for _, d := range out.Desglose {
				rows = append(rows, []string{d.Actividad, d.AreaGeografica, strconv.Itoa(d.Total)})
			}
			format.WriteMarkdownTable(&b, headers, rows)
		}
		return strings.TrimSpace(b.String()), nil
	default: // format.FormatTOON
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		w.WriteField("metodo", out.Metodo)
		w.WriteField("actividad", out.Actividad)
		w.WriteField("area_geografica", out.AreaGeografica)
		w.WriteField("estrato", out.Estrato)
		w.WriteInt("total", out.Total)
		w.WriteOptionalField("aviso", out.Aviso)
		if len(out.Desglose) > 0 {
			headers := []string{"actividad", "area_geografica", "total"}
			rows := make([][]string, 0, len(out.Desglose))
			for _, d := range out.Desglose {
				rows = append(rows, []string{d.Actividad, d.AreaGeografica, strconv.Itoa(d.Total)})
			}
			w.WriteTable("desglose", headers, rows)
		}
		return w.String(), nil
	}
}
