package tools

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	// DefaultBanxicoSIEBaseURL is the official base URL for Banco de México's SIE REST API.
	DefaultBanxicoSIEBaseURL = "https://www.banxico.org.mx"

	banxicoSIEBasePath = "/SieAPIRest/service/v1"
	banxicoSIESource   = "Banco de México — Sistema de Información Económica (SIE API v1)"

	// BanxicoCatalogResourceURI is the static MCP resource URI exposing curated Banxico SIE series.
	BanxicoCatalogResourceURI = "mexico://banxico/sie/catalogo"
	promptConsultarBanxico    = "consultar_indicadores_banxico"

	banxicoMaxSeriesPerCall = 20
	banxicoDefaultHistObs   = 100
	banxicoMaxHistObs       = 500
	banxicoDefaultCatLim    = 25
	banxicoMaxCatLim        = 100
)

var banxicoCategories = []string{
	"tipo_cambio",
	"tasas_politica_monetaria",
	"inflacion_inpc",
	"udis_salarios",
	"sector_externo_remesas_reservas",
	"agregados_monetarios",
}

var banxicoAllowedIncrementos = []string{
	"PorcObsAnt",
	"PorcAnual",
	"PorcAcumAnual",
}

// BanxicoCuratedSeries describes a verified official Banco de México SIE time series.
type BanxicoCuratedSeries struct {
	IDSerie      string `json:"id_serie"`
	Titulo       string `json:"titulo"`
	Categoria    string `json:"categoria"`
	Periodicidad string `json:"periodicidad"`
	Unidad       string `json:"unidad"`
}

var banxicoCuratedSeries = []BanxicoCuratedSeries{
	// Tipo de cambio
	{IDSerie: "SF43718", Titulo: "Tipo de cambio Pesos por dólar E.U.A. Interbancario 48 hrs (FIX, fecha de determinación)", Categoria: "tipo_cambio", Periodicidad: "Diaria", Unidad: "Pesos por Dólar"},
	{IDSerie: "SF60653", Titulo: "Tipo de cambio Pesos por dólar E.U.A. para solventar obligaciones denominadas en moneda extranjera (fecha de liquidación)", Categoria: "tipo_cambio", Periodicidad: "Diaria", Unidad: "Pesos por Dólar"},
	{IDSerie: "SF46410", Titulo: "Cotización del Euro respecto al peso mexicano", Categoria: "tipo_cambio", Periodicidad: "Diaria", Unidad: "Pesos por Euro"},
	{IDSerie: "SF46406", Titulo: "Cotización del Yen japonés respecto al peso mexicano", Categoria: "tipo_cambio", Periodicidad: "Diaria", Unidad: "Pesos por Yen"},
	{IDSerie: "SF46407", Titulo: "Cotización de la Libra esterlina respecto al peso mexicano", Categoria: "tipo_cambio", Periodicidad: "Diaria", Unidad: "Pesos por Libra"},
	{IDSerie: "SF60632", Titulo: "Cotización del Dólar canadiense respecto al peso mexicano", Categoria: "tipo_cambio", Periodicidad: "Diaria", Unidad: "Pesos por Dólar Canadiense"},

	// Tasas de interés y política monetaria
	{IDSerie: "SF61745", Titulo: "Tasa objetivo de Banco de México (fondeo interbancario a un día)", Categoria: "tasas_politica_monetaria", Periodicidad: "Diaria", Unidad: "Por ciento anual"},
	{IDSerie: "SF331451", Titulo: "TIIE de Fondeo a un día hábil bancario (mediana ponderada por volumen)", Categoria: "tasas_politica_monetaria", Periodicidad: "Diaria", Unidad: "Por ciento anual"},
	{IDSerie: "SF43783", Titulo: "TIIE a 28 días (Tasa de interés interbancaria de equilibrio)", Categoria: "tasas_politica_monetaria", Periodicidad: "Diaria", Unidad: "Por ciento anual"},
	{IDSerie: "SF43878", Titulo: "TIIE a 91 días", Categoria: "tasas_politica_monetaria", Periodicidad: "Diaria", Unidad: "Por ciento anual"},
	{IDSerie: "SF111916", Titulo: "TIIE a 182 días", Categoria: "tasas_politica_monetaria", Periodicidad: "Semanal", Unidad: "Por ciento anual"},
	{IDSerie: "SF43936", Titulo: "CETES a 28 días — Tasa de rendimiento promedio en subasta primaria", Categoria: "tasas_politica_monetaria", Periodicidad: "Semanal", Unidad: "Por ciento anual"},
	{IDSerie: "SF43939", Titulo: "CETES a 91 días — Tasa de rendimiento promedio en subasta primaria", Categoria: "tasas_politica_monetaria", Periodicidad: "Semanal", Unidad: "Por ciento anual"},
	{IDSerie: "SF43942", Titulo: "CETES a 182 días — Tasa de rendimiento promedio en subasta primaria", Categoria: "tasas_politica_monetaria", Periodicidad: "Semanal", Unidad: "Por ciento anual"},
	{IDSerie: "SF43945", Titulo: "CETES a 364 días — Tasa de rendimiento promedio en subasta primaria", Categoria: "tasas_politica_monetaria", Periodicidad: "Mensual", Unidad: "Por ciento anual"},

	// Inflación e INPC
	{IDSerie: "SP1", Titulo: "Índice Nacional de Precios al Consumidor (INPC) — Índice general", Categoria: "inflacion_inpc", Periodicidad: "Mensual", Unidad: "Índice base 2a quincena julio 2018=100"},
	{IDSerie: "SP30578", Titulo: "Inflación general anual (variación porcentual anual del INPC)", Categoria: "inflacion_inpc", Periodicidad: "Mensual", Unidad: "Porcentaje"},
	{IDSerie: "SP30577", Titulo: "Inflación general mensual (variación porcentual mensual del INPC)", Categoria: "inflacion_inpc", Periodicidad: "Mensual", Unidad: "Porcentaje"},
	{IDSerie: "SP74665", Titulo: "Inflación subyacente anual", Categoria: "inflacion_inpc", Periodicidad: "Mensual", Unidad: "Porcentaje"},
	{IDSerie: "SP74662", Titulo: "Inflación no subyacente anual", Categoria: "inflacion_inpc", Periodicidad: "Mensual", Unidad: "Porcentaje"},

	// UDIS y salarios
	{IDSerie: "SP68257", Titulo: "Valor de la Unidad de Inversión (UDI) en pesos mexicanos", Categoria: "udis_salarios", Periodicidad: "Diaria", Unidad: "Pesos por UDI"},
	{IDSerie: "SL11298", Titulo: "Salario mínimo general nacional", Categoria: "udis_salarios", Periodicidad: "Mensual", Unidad: "Pesos por día"},

	// Sector externo, remesas y reservas
	{IDSerie: "SF43707", Titulo: "Reserva internacional del Banco de México", Categoria: "sector_externo_remesas_reservas", Periodicidad: "Semanal", Unidad: "Millones de Dólares"},
	{IDSerie: "SE27803", Titulo: "Ingresos por remesas familiares totales", Categoria: "sector_externo_remesas_reservas", Periodicidad: "Mensual", Unidad: "Millones de Dólares"},
	{IDSerie: "SE36655", Titulo: "Balanza comercial — Exportaciones totales de mercancías", Categoria: "sector_externo_remesas_reservas", Periodicidad: "Mensual", Unidad: "Millones de Dólares"},
	{IDSerie: "SE36672", Titulo: "Balanza comercial — Importaciones totales de mercancías", Categoria: "sector_externo_remesas_reservas", Periodicidad: "Mensual", Unidad: "Millones de Dólares"},

	// Agregados monetarios
	{IDSerie: "SF311408", Titulo: "Base monetaria (billetes y monedas en circulación más depósitos bancarios)", Categoria: "agregados_monetarios", Periodicidad: "Diaria", Unidad: "Millones de Pesos"},
}

// --- Tool Inputs & Outputs ---

// BanxicoCatalogInput defines parameters for banxico_buscar_catalogo.
type BanxicoCatalogInput struct {
	Busqueda  string `json:"busqueda,omitempty" jsonschema:"Palabra(s) clave para buscar series oficiales por nombre, sigla o id_serie (ej. fix, dolar, tiie, cetes, inflacion, udi, remesas)"`
	Categoria string `json:"categoria,omitempty" jsonschema:"Filtra por categoría: tipo_cambio, tasas_politica_monetaria, inflacion_inpc, udis_salarios, sector_externo_remesas_reservas o agregados_monetarios"`
	Limite    *int   `json:"limite,omitempty" jsonschema:"Máximo de series a devolver (1 a 100, default 25)"`
	Formato   string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// BanxicoCatalogOutput holds matching curated Banxico SIE series.
type BanxicoCatalogOutput struct {
	Fuente     string                 `json:"fuente_catalogo"`
	Busqueda   string                 `json:"busqueda,omitempty"`
	Categoria  string                 `json:"categoria,omitempty"`
	Total      int                    `json:"total"`
	Mostradas  int                    `json:"mostradas"`
	Categorias []string               `json:"categorias_disponibles"`
	Series     []BanxicoCuratedSeries `json:"series"`
}

// BanxicoOportunoInput defines parameters for banxico_datos_oportunos.
type BanxicoOportunoInput struct {
	Series     string `json:"series" jsonschema:"Uno o hasta 20 identificadores de serie del SIE separados por coma (ej. 'SF43718,SF61745,SP30578,SP68257')"`
	Incremento string `json:"incremento,omitempty" jsonschema:"Transformación porcentual opcional calculada por Banxico: PorcObsAnt (vs periodo anterior), PorcAnual (vs mismo periodo año previo) o PorcAcumAnual"`
	Idioma     string `json:"idioma,omitempty" jsonschema:"Idioma de los títulos devueltos por Banxico: 'es' (default) o 'en'"`
	Formato    string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// BanxicoHistoricoInput defines parameters for banxico_serie_historica.
type BanxicoHistoricoInput struct {
	Series              string `json:"series" jsonschema:"Uno o hasta 20 identificadores de serie del SIE separados por coma (ej. 'SF43718' o 'SF61745,SF43783')"`
	FechaInicio         string `json:"fecha_inicio" jsonschema:"Fecha inicial del rango en formato ISO YYYY-MM-DD (ej. '2025-01-01')"`
	FechaFin            string `json:"fecha_fin" jsonschema:"Fecha final del rango en formato ISO YYYY-MM-DD (ej. '2026-12-22')"`
	Incremento          string `json:"incremento,omitempty" jsonschema:"Transformación porcentual opcional: PorcObsAnt, PorcAnual o PorcAcumAnual"`
	LimiteObservaciones *int   `json:"limite_observaciones,omitempty" jsonschema:"Máximo de observaciones más recientes a conservar por serie (1 a 500, default 100)"`
	Idioma              string `json:"idioma,omitempty" jsonschema:"Idioma de los títulos: 'es' (default) o 'en'"`
	Formato             string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// BanxicoMetadatosInput defines parameters for banxico_metadatos_series.
type BanxicoMetadatosInput struct {
	Series  string `json:"series" jsonschema:"Uno o hasta 20 identificadores de serie del SIE separados por coma (ej. 'SF43718,SP68257')"`
	Idioma  string `json:"idioma,omitempty" jsonschema:"Idioma de los metadatos: 'es' (default) o 'en'"`
	Formato string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// BanxicoDatum represents one observation (fecha, dato) in a Banxico SIE time series.
type BanxicoDatum struct {
	Fecha string `json:"fecha"`
	Dato  string `json:"dato"`
}

// BanxicoSeriesData represents one time series with its observations in oportuno/histórico queries.
type BanxicoSeriesData struct {
	IDSerie            string         `json:"id_serie"`
	Titulo             string         `json:"titulo"`
	Incremento         string         `json:"incremento,omitempty"`
	TotalObservaciones int            `json:"total_observaciones"`
	Mostradas          int            `json:"mostradas"`
	Truncado           bool           `json:"truncado,omitempty"`
	ErrorSerie         string         `json:"error_serie,omitempty"`
	Datos              []BanxicoDatum `json:"datos"`
}

// BanxicoDataOutput holds the structured response of banxico_datos_oportunos and banxico_serie_historica.
type BanxicoDataOutput struct {
	Fuente      string              `json:"fuente"`
	Consulta    string              `json:"consulta"`
	FechaInicio string              `json:"fecha_inicio,omitempty"`
	FechaFin    string              `json:"fecha_fin,omitempty"`
	Incremento  string              `json:"incremento,omitempty"`
	TotalSeries int                 `json:"total_series"`
	Series      []BanxicoSeriesData `json:"series"`
}

// BanxicoSeriesMetadata represents metadata of one Banxico SIE series.
type BanxicoSeriesMetadata struct {
	IDSerie      string `json:"id_serie"`
	Titulo       string `json:"titulo"`
	Periodicidad string `json:"periodicidad,omitempty"`
	Cifra        string `json:"cifra,omitempty"`
	Unidad       string `json:"unidad,omitempty"`
	FechaInicio  string `json:"fecha_inicio,omitempty"`
	FechaFin     string `json:"fecha_fin,omitempty"`
	Versionada   bool   `json:"versionada"`
}

// BanxicoMetadatosOutput holds the structured response of banxico_metadatos_series.
type BanxicoMetadatosOutput struct {
	Fuente      string                  `json:"fuente"`
	TotalSeries int                     `json:"total_series"`
	Series      []BanxicoSeriesMetadata `json:"series"`
}

// --- Upstream Wire Payloads ---

type banxicoRawEnvelope struct {
	BMX struct {
		Series []banxicoRawSeries `json:"series"`
	} `json:"bmx"`
}

type banxicoRawSeries struct {
	IDSerie      string            `json:"idSerie"`
	Titulo       string            `json:"titulo"`
	Periodicidad string            `json:"periodicidad"`
	Cifra        string            `json:"cifra"`
	Unidad       string            `json:"unidad"`
	FechaInicio  string            `json:"fechaInicio"`
	FechaFin     string            `json:"fechaFin"`
	Versionada   bool              `json:"versionada"`
	Incrementos  string            `json:"incrementos"`
	Error        string            `json:"error"`
	Datos        []banxicoRawDatum `json:"datos"`
}

type banxicoRawDatum struct {
	Fecha string `json:"fecha"`
	Dato  string `json:"dato"`
}

type banxicoRawErrorEnvelope struct {
	Error struct {
		Mensaje        string      `json:"mensaje"`
		Detalle        string      `json:"detalle"`
		SecondsToReset json.Number `json:"secondsToReset"`
	} `json:"error"`
}

func parseBanxicoErrorSnippet(snippet string) string {
	trimmed := strings.TrimSpace(snippet)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return ""
	}
	var env banxicoRawErrorEnvelope
	if err := json.Unmarshal([]byte(trimmed), &env); err != nil {
		return ""
	}
	msg := cleanWhitespace(sanitizeUntrustedText(env.Error.Mensaje, false))
	det := cleanWhitespace(sanitizeUntrustedText(env.Error.Detalle, false))
	secs := strings.TrimSpace(env.Error.SecondsToReset.String())

	lower := strings.ToLower(msg + " " + det)
	if strings.Contains(lower, "token") {
		return "el token de la API SIE de Banxico no es válido o fue rechazado; verifica BANXICO_SIE_TOKEN / --banxico-sie-token (puedes generar uno gratuito en https://www.banxico.org.mx/SieAPIRest/service/v1/token)"
	}
	if secs != "" && secs != "0" {
		return fmt.Sprintf("se alcanzó temporalmente el límite de consultas del token de Banxico SIE (%s); reintenta en %s segundos", firstNonEmpty(msg, det, "cuota temporal agotada"), secs)
	}
	if msg != "" && det != "" {
		return truncateText(msg+": "+det, 260)
	}
	return truncateText(firstNonEmpty(msg, det), 260)
}
