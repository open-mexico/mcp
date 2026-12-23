package tools

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/open-mexico/mcp-mexico/internal/format"
)

func renderSakbeDestinos(out SakbeBuscarDestinosOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Destinos en Red Nacional de Caminos — %s\n\n", format.EscapeMarkdownText(out.Fuente, false))
		fmt.Fprintf(&b, "- **Búsqueda:** %s\n", format.EscapeMarkdownText(out.Texto, false))
		fmt.Fprintf(&b, "- **Mostrados:** %d (límite: %d)\n\n", out.Mostrados, out.Limite)
		if len(out.Destinos) == 0 {
			b.WriteString("No se encontraron destinos con ese nombre.\n")
			return strings.TrimSpace(b.String()), nil
		}
		headers := []string{"ID Destino", "Nombre", "Entidad", "Municipio", "Tipo", "Latitud", "Longitud"}
		rows := make([][]string, 0, len(out.Destinos))
		for _, d := range out.Destinos {
			rows = append(rows, []string{d.IDDestino, d.Nombre, d.Entidad, d.Municipio, d.Tipo, d.Latitud, d.Longitud})
		}
		format.WriteMarkdownTable(&b, headers, rows)
		return strings.TrimSpace(b.String()), nil
	default:
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		w.WriteField("texto", out.Texto)
		w.WriteInt("limite", out.Limite)
		w.WriteInt("mostrados", out.Mostrados)
		headers := []string{"id_destino", "nombre", "entidad", "municipio", "tipo", "latitud", "longitud"}
		rows := make([][]string, 0, len(out.Destinos))
		for _, d := range out.Destinos {
			rows = append(rows, []string{d.IDDestino, d.Nombre, d.Entidad, d.Municipio, d.Tipo, d.Latitud, d.Longitud})
		}
		w.WriteTable("destinos", headers, rows)
		return w.String(), nil
	}
}

func renderSakbeTramo(out SakbeBuscarTramoOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Tramo vial más cercano — %s\n\n", format.EscapeMarkdownText(out.Fuente, false))
		fmt.Fprintf(&b, "- **Coordenadas consultadas:** `%.6f, %.6f` (escala `%d`)\n", out.Latitud, out.Longitud, out.Escala)
		fmt.Fprintf(&b, "- **`id_red`:** `%s`\n", out.Tramo.IDRed)
		fmt.Fprintf(&b, "- **`source`:** `%s`\n", out.Tramo.Source)
		fmt.Fprintf(&b, "- **`target`:** `%s`\n", out.Tramo.Target)
		if out.Tramo.Nombre != "" {
			fmt.Fprintf(&b, "- **Vialidad:** %s\n", format.EscapeMarkdownText(out.Tramo.Nombre, false))
		}
		if out.Tramo.Geometria != "" {
			fmt.Fprintf(&b, "- **GeoJSON:** `%s`\n", format.EscapeMarkdownText(out.Tramo.Geometria, false))
		}
		return strings.TrimSpace(b.String()), nil
	default:
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		w.WriteField("latitud", strconv.FormatFloat(out.Latitud, 'f', -1, 64))
		w.WriteField("longitud", strconv.FormatFloat(out.Longitud, 'f', -1, 64))
		w.WriteInt("escala", out.Escala)
		w.WriteField("id_red", out.Tramo.IDRed)
		w.WriteField("source", out.Tramo.Source)
		w.WriteField("target", out.Tramo.Target)
		w.WriteOptionalField("nombre", out.Tramo.Nombre)
		w.WriteOptionalField("geojson", out.Tramo.Geometria)
		return w.String(), nil
	}
}

func renderSakbeRuta(out SakbeCalcularRutaOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Resumen de ruta (`%s`) — %s\n\n", out.Preferencia, format.EscapeMarkdownText(out.Fuente, false))
		fmt.Fprintf(&b, "- **Vehículo:** %s (ejes excedentes: `%d`)\n", format.EscapeMarkdownText(out.Vehiculo, false), out.EjesExcedentes)
		fmt.Fprintf(&b, "- **Distancia total:** `%.2f km`\n", out.DistanciaKm)
		fmt.Fprintf(&b, "- **Tiempo estimado:** `%s` (`%.1f min`)\n", out.TiempoLegible, out.TiempoMinutos)
		fmt.Fprintf(&b, "- **Casetas de peaje:** `$%.2f MXN` (usa peaje: `%v`)\n", out.CostoCasetasMXN, out.UsaPeaje)
		if out.CostoEjesExcedentesMXN > 0 {
			fmt.Fprintf(&b, "- **Ejes excedentes:** `$%.2f MXN`\n", out.CostoEjesExcedentesMXN)
		}
		if out.LitrosEstimados != nil {
			fmt.Fprintf(&b, "- **Combustible estimado:** `%.2f L`\n", *out.LitrosEstimados)
		}
		if out.CostoCombustibleMXN != nil {
			fmt.Fprintf(&b, "- **Costo combustible estimado:** `$%.2f MXN`\n", *out.CostoCombustibleMXN)
		}
		fmt.Fprintf(&b, "- **Costo total estimado del trayecto:** `$%.2f MXN`\n", out.CostoTotalViajeMXN)
		if out.GeometriaGeoJSON != "" {
			fmt.Fprintf(&b, "\n### Geometría GeoJSON\n\n```json\n%s\n```\n", out.GeometriaGeoJSON)
		}
		return strings.TrimSpace(b.String()), nil
	default:
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		w.WriteField("preferencia", out.Preferencia)
		w.WriteField("vehiculo", out.Vehiculo)
		w.WriteInt("ejes_excedentes", out.EjesExcedentes)
		w.WriteField("distancia_km", fmt.Sprintf("%.2f", out.DistanciaKm))
		w.WriteField("tiempo_minutos", fmt.Sprintf("%.2f", out.TiempoMinutos))
		w.WriteField("tiempo_estimado", out.TiempoLegible)
		w.WriteBool("usa_peaje", out.UsaPeaje)
		w.WriteField("costo_casetas_mxn", fmt.Sprintf("%.2f", out.CostoCasetasMXN))
		if out.CostoEjesExcedentesMXN > 0 {
			w.WriteField("costo_ejes_excedentes_mxn", fmt.Sprintf("%.2f", out.CostoEjesExcedentesMXN))
		}
		if out.LitrosEstimados != nil {
			w.WriteField("litros_combustible_estimados", fmt.Sprintf("%.2f", *out.LitrosEstimados))
		}
		if out.CostoCombustibleMXN != nil {
			w.WriteField("costo_combustible_estimado_mxn", fmt.Sprintf("%.2f", *out.CostoCombustibleMXN))
		}
		w.WriteField("costo_total_estimado_mxn", fmt.Sprintf("%.2f", out.CostoTotalViajeMXN))
		w.WriteOptionalField("geojson", out.GeometriaGeoJSON)
		return w.String(), nil
	}
}

func renderSakbeItinerario(out SakbeItinerarioRutaOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Itinerario paso a paso (`%s`) — %s\n\n", out.Preferencia, format.EscapeMarkdownText(out.Fuente, false))
		fmt.Fprintf(&b, "- **Vehículo:** %s\n", format.EscapeMarkdownText(out.Vehiculo, false))
		fmt.Fprintf(&b, "- **Distancia acumulada:** `%.2f km` · **Tiempo acumulado:** `%s`\n", out.DistanciaTotalKm, formatMinutesHuman(out.TiempoTotalMinutos))
		fmt.Fprintf(&b, "- **Casetas en ruta:** `%d` (`$%.2f MXN`)\n", out.TotalCasetas, out.CostoTotalCasetasMXN)
		fmt.Fprintf(&b, "- **Tramos mostrados:** %d de %d\n\n", out.TramosMostrados, out.TotalTramos)
		if len(out.Tramos) == 0 {
			b.WriteString("No se devolvieron tramos para el itinerario.\n")
			return strings.TrimSpace(b.String()), nil
		}
		headers := []string{"#", "Instrucción / Vialidad", "Giro", "Distancia (km)", "Tiempo (min)", "Caseta (MXN)"}
		rows := make([][]string, 0, len(out.Tramos))
		for _, s := range out.Tramos {
			toll := ""
			if s.CostoCasetaMXN > 0 {
				toll = fmt.Sprintf("%.2f", s.CostoCasetaMXN)
			}
			rows = append(rows, []string{
				strconv.Itoa(s.Orden),
				s.Instruccion,
				s.Giro,
				fmt.Sprintf("%.2f", s.DistanciaKm),
				fmt.Sprintf("%.1f", s.TiempoMinutos),
				toll,
			})
		}
		format.WriteMarkdownTable(&b, headers, rows)
		return strings.TrimSpace(b.String()), nil
	default:
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		w.WriteField("metodo", out.Metodo)
		w.WriteField("preferencia", out.Preferencia)
		w.WriteField("vehiculo", out.Vehiculo)
		w.WriteInt("total_tramos", out.TotalTramos)
		w.WriteInt("tramos_mostrados", out.TramosMostrados)
		w.WriteBool("truncado", out.Truncado)
		w.WriteField("distancia_total_km", fmt.Sprintf("%.2f", out.DistanciaTotalKm))
		w.WriteField("tiempo_total_minutos", fmt.Sprintf("%.2f", out.TiempoTotalMinutos))
		w.WriteInt("total_casetas", out.TotalCasetas)
		w.WriteField("costo_total_casetas_mxn", fmt.Sprintf("%.2f", out.CostoTotalCasetasMXN))

		headers := []string{"orden", "instruccion", "giro", "distancia_km", "tiempo_minutos", "costo_caseta_mxn"}
		rows := make([][]string, 0, len(out.Tramos))
		for _, s := range out.Tramos {
			rows = append(rows, []string{
				strconv.Itoa(s.Orden),
				s.Instruccion,
				s.Giro,
				fmt.Sprintf("%.2f", s.DistanciaKm),
				fmt.Sprintf("%.2f", s.TiempoMinutos),
				fmt.Sprintf("%.2f", s.CostoCasetaMXN),
			})
		}
		w.WriteTable("tramos", headers, rows)
		return w.String(), nil
	}
}

func renderSakbeCombustibles(out SakbeCombustiblesOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Precios de referencia de combustibles — %s\n\n", format.EscapeMarkdownText(out.Fuente, false))
		headers := []string{"ID", "Combustible", "Precio referencia (MXN/L)"}
		rows := make([][]string, 0, len(out.Combustibles))
		for _, f := range out.Combustibles {
			rows = append(rows, []string{f.ID, f.Tipo, fmt.Sprintf("%.2f", f.CostoLitroMXN)})
		}
		format.WriteMarkdownTable(&b, headers, rows)
		return strings.TrimSpace(b.String()), nil
	default:
		var w format.TOONWriter
		w.WriteField("fuente", out.Fuente)
		w.WriteInt("total", out.Total)
		headers := []string{"id", "tipo", "costo_litro_mxn"}
		rows := make([][]string, 0, len(out.Combustibles))
		for _, f := range out.Combustibles {
			rows = append(rows, []string{f.ID, f.Tipo, fmt.Sprintf("%.2f", f.CostoLitroMXN)})
		}
		w.WriteTable("combustibles", headers, rows)
		return w.String(), nil
	}
}
