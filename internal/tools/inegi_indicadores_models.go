package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	// DefaultINEGIIndicadoresBaseURL is the official base URL for the INEGI Indicadores v2.0 API.
	DefaultINEGIIndicadoresBaseURL = "https://www.inegi.org.mx"

	inegiIndicadoresBasePath = "/app/api/indicadores/desarrolladores/jsonxml"
	inegiIndicadoresSource   = "INEGI — API del Banco de Indicadores v2.0 (BISE y BIE)"

	// INEGIIndicadoresCatalogResourceURI is the static MCP resource URI exposing curated INEGI indicators.
	INEGIIndicadoresCatalogResourceURI = "mexico://inegi/indicadores/catalogo"
	promptAnalizarIndicadorINEGI       = "analizar_indicador_inegi"

	inegiIndicadoresMaxIDsPerCall = 10
	inegiIndicadoresDefaultObs    = 60
	inegiIndicadoresMaxObs        = 500
	inegiIndicadoresDefaultCatLim = 25
	inegiIndicadoresMaxCatLim     = 100
)

// INEGICuratedIndicator describes a verified official INEGI BISE or BIE-BISE indicator.
type INEGICuratedIndicator struct {
	ID           string `json:"id_indicador"`
	Nombre       string `json:"nombre"`
	Tema         string `json:"tema"`
	Fuente       string `json:"fuente"`
	Periodicidad string `json:"periodicidad"`
	Unidad       string `json:"unidad"`
	Cobertura    string `json:"cobertura"`
}

var inegiIndicatorThemes = []string{
	"poblacion_demografia",
	"pib_actividad_economica",
	"empleo_ocupacion",
	"precios_inflacion",
	"educacion_salud_vivienda",
	"seguridad_gobierno",
	"comercio_industria_turismo",
}

// inegiCuratedIndicators provides instant zero-network discovery of high-demand official INEGI series.
// Note: In INEGI API v2.0, BIE indicators live under the "BIE-BISE" dissemination bank with national area "00".
var inegiCuratedIndicators = []INEGICuratedIndicator{
	// Población y demografía (BISE)
	{ID: "1002000001", Nombre: "Población total", Tema: "poblacion_demografia", Fuente: "BISE", Periodicidad: "Quinquenal", Unidad: "Personas", Cobertura: "Nacional (00) y Estatal (01..32)"},
	{ID: "1002000002", Nombre: "Población total hombres", Tema: "poblacion_demografia", Fuente: "BISE", Periodicidad: "Quinquenal", Unidad: "Personas", Cobertura: "Nacional (00) y Estatal (01..32)"},
	{ID: "1002000003", Nombre: "Población total mujeres", Tema: "poblacion_demografia", Fuente: "BISE", Periodicidad: "Quinquenal", Unidad: "Personas", Cobertura: "Nacional (00) y Estatal (01..32)"},
	{ID: "1002000026", Nombre: "Edad mediana de la población", Tema: "poblacion_demografia", Fuente: "BISE", Periodicidad: "Quinquenal", Unidad: "Años", Cobertura: "Nacional (00) y Estatal (01..32)"},
	{ID: "1002000030", Nombre: "Nacimientos registrados", Tema: "poblacion_demografia", Fuente: "BISE", Periodicidad: "Anual", Unidad: "Nacimientos", Cobertura: "Nacional (00) y Estatal (01..32)"},
	{ID: "1002000038", Nombre: "Defunciones generales registradas", Tema: "poblacion_demografia", Fuente: "BISE", Periodicidad: "Anual", Unidad: "Defunciones", Cobertura: "Nacional (00) y Estatal (01..32)"},
	{ID: "6200240338", Nombre: "Defunciones por accidentes de transporte", Tema: "poblacion_demografia", Fuente: "BISE", Periodicidad: "Anual", Unidad: "Defunciones", Cobertura: "Nacional (00) y Estatal (01..32)"},

	// PIB y actividad económica (BIE-BISE)
	{ID: "736181", Nombre: "Producto Interno Bruto (PIB) trimestral a precios constantes (base 2018)", Tema: "pib_actividad_economica", Fuente: "BIE-BISE", Periodicidad: "Trimestral", Unidad: "Millones de pesos a precios de 2018", Cobertura: "Nacional (00)"},
	{ID: "735879", Nombre: "Indicador Global de la Actividad Económica (IGAE) — serie original", Tema: "pib_actividad_economica", Fuente: "BIE-BISE", Periodicidad: "Mensual", Unidad: "Índice base 2018=100", Cobertura: "Nacional (00)"},
	{ID: "735978", Nombre: "Indicador Mensual de la Actividad Industrial (IMAI)", Tema: "pib_actividad_economica", Fuente: "BIE-BISE", Periodicidad: "Mensual", Unidad: "Índice base 2018=100", Cobertura: "Nacional (00)"},

	// Empleo y ocupación (ENOE — BIE-BISE / BISE)
	{ID: "444612", Nombre: "Tasa de desocupación nacional (ENOE)", Tema: "empleo_ocupacion", Fuente: "BIE-BISE", Periodicidad: "Mensual", Unidad: "Porcentaje de la PEA", Cobertura: "Nacional (00)"},
	{ID: "444666", Nombre: "Tasa de informalidad laboral TIL1 (ENOE)", Tema: "empleo_ocupacion", Fuente: "BIE-BISE", Periodicidad: "Trimestral", Unidad: "Porcentaje de la población ocupada", Cobertura: "Nacional (00)"},
	{ID: "1005000038", Nombre: "Población económicamente activa (PEA)", Tema: "empleo_ocupacion", Fuente: "BISE", Periodicidad: "Trimestral", Unidad: "Personas", Cobertura: "Nacional (00) y Estatal (01..32)"},

	// Precios e inflación (INPC — BIE-BISE)
	{ID: "910392", Nombre: "Índice Nacional de Precios al Consumidor (INPC) — Índice general", Tema: "precios_inflacion", Fuente: "BIE-BISE", Periodicidad: "Mensual", Unidad: "Índice base 2a quincena julio 2018=100", Cobertura: "Nacional (00)"},
	{ID: "910406", Nombre: "Inflación mensual del INPC (variación porcentual mensual)", Tema: "precios_inflacion", Fuente: "BIE-BISE", Periodicidad: "Mensual", Unidad: "Porcentaje", Cobertura: "Nacional (00)"},
	{ID: "910407", Nombre: "Inflación anual del INPC (variación porcentual anual)", Tema: "precios_inflacion", Fuente: "BIE-BISE", Periodicidad: "Mensual", Unidad: "Porcentaje", Cobertura: "Nacional (00)"},
	{ID: "628194", Nombre: "INPC Índice general (serie histórica previa)", Tema: "precios_inflacion", Fuente: "BIE-BISE", Periodicidad: "Mensual", Unidad: "Índice", Cobertura: "Nacional (00)"},

	// Educación, salud y vivienda (BISE)
	{ID: "1003000001", Nombre: "Total de viviendas particulares habitadas", Tema: "educacion_salud_vivienda", Fuente: "BISE", Periodicidad: "Quinquenal", Unidad: "Viviendas", Cobertura: "Nacional (00) y Estatal (01..32)"},
	{ID: "1005000012", Nombre: "Grado promedio de escolaridad de la población de 15 y más años", Tema: "educacion_salud_vivienda", Fuente: "BISE", Periodicidad: "Quinquenal", Unidad: "Años de escolaridad", Cobertura: "Nacional (00) y Estatal (01..32)"},
	{ID: "1004000001", Nombre: "Población afiliada a servicios de salud", Tema: "educacion_salud_vivienda", Fuente: "BISE", Periodicidad: "Quinquenal", Unidad: "Personas", Cobertura: "Nacional (00) y Estatal (01..32)"},

	// Seguridad y gobierno (BISE)
	{ID: "6200002200", Nombre: "Percepción de inseguridad en la entidad federativa (ENVIPE)", Tema: "seguridad_gobierno", Fuente: "BISE", Periodicidad: "Anual", Unidad: "Porcentaje", Cobertura: "Nacional (00) y Estatal (01..32)"},
	{ID: "6207067825", Nombre: "Tasa de prevalencia delictiva (ENVIPE)", Tema: "seguridad_gobierno", Fuente: "BISE", Periodicidad: "Anual", Unidad: "Por cada 100,000 habitantes", Cobertura: "Nacional (00) y Estatal (01..32)"},

	// Comercio, industria y turismo (BIE-BISE / BISE)
	{ID: "6207049014", Nombre: "Unidades económicas registradas (Censos Económicos)", Tema: "comercio_industria_turismo", Fuente: "BISE", Periodicidad: "Quinquenal", Unidad: "Unidades económicas", Cobertura: "Nacional (00) y Estatal (01..32)"},
}

var inegiCuratedByID = func() map[string]INEGICuratedIndicator {
	m := make(map[string]INEGICuratedIndicator, len(inegiCuratedIndicators))
	for _, ind := range inegiCuratedIndicators {
		m[ind.ID] = ind
	}
	return m
}()

var inegiFreqLabels = map[string]string{
	"1":  "Anual",
	"2":  "Semestral",
	"3":  "Anual",
	"4":  "Trimestral",
	"5":  "Bimestral",
	"6":  "Mensual",
	"7":  "Quinquenal",
	"8":  "Mensual",
	"9":  "Quincenal",
	"10": "Semanal",
	"11": "Diaria",
	"12": "Decenal",
}

// --- Tool Inputs & Outputs ---

// INEGIIndicadoresCatalogInput defines parameters for inegi_buscar_catalogo_indicadores.
type INEGIIndicadoresCatalogInput struct {
	Busqueda string `json:"busqueda,omitempty" jsonschema:"Palabra(s) clave para buscar indicadores oficiales por nombre, ID o unidad (ej. poblacion, pib, inflacion, desocupacion, vivienda)"`
	Tema     string `json:"tema,omitempty" jsonschema:"Filtra por tema: poblacion_demografia, pib_actividad_economica, empleo_ocupacion, precios_inflacion, educacion_salud_vivienda, seguridad_gobierno o comercio_industria_turismo"`
	Fuente   string `json:"fuente,omitempty" jsonschema:"Filtra por banco de origen: BISE o BIE (alias de BIE-BISE)"`
	Limite   *int   `json:"limite,omitempty" jsonschema:"Máximo de indicadores a devolver (1 a 100, default 25)"`
	Formato  string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// INEGIIndicadoresCatalogOutput lists matching curated INEGI indicators.
type INEGIIndicadoresCatalogOutput struct {
	Fuente      string                  `json:"fuente_catalogo"`
	Busqueda    string                  `json:"busqueda,omitempty"`
	Tema        string                  `json:"tema,omitempty"`
	FiltroBanco string                  `json:"filtro_banco,omitempty"`
	Total       int                     `json:"total"`
	Mostrados   int                     `json:"mostrados"`
	Temas       []string                `json:"temas_disponibles"`
	Indicadores []INEGICuratedIndicator `json:"indicadores"`
}

// INEGIConsultarIndicadorInput defines parameters for inegi_consultar_indicador.
type INEGIConsultarIndicadorInput struct {
	Indicadores         string `json:"indicadores" jsonschema:"Uno o hasta 10 IDs numéricos de indicadores del INEGI separados por coma (ej. '1002000001' Población total, '910392' INPC, '444612' Desocupación, '736181' PIB)"`
	AreaGeografica      string `json:"area_geografica,omitempty" jsonschema:"Clave geográfica INEGI: '00' para nacional (default), '01' a '32' para una entidad federativa (ej. '09' CDMX, '14' Jalisco), o clave municipal de 5 dígitos"`
	Recientes           *bool  `json:"recientes,omitempty" jsonschema:"Si es true (default), devuelve únicamente el dato más reciente; si es false, devuelve la serie histórica"`
	Fuente              string `json:"fuente,omitempty" jsonschema:"Banco de datos: 'auto' (default, auto-resuelve entre BISE y BIE-BISE), 'BISE' o 'BIE' ('BIE-BISE')"`
	LimiteObservaciones *int   `json:"limite_observaciones,omitempty" jsonschema:"Máximo de observaciones más recientes por serie cuando recientes=false (1 a 500, default 60)"`
	Idioma              string `json:"idioma,omitempty" jsonschema:"Idioma de la consulta: 'es' (default) o 'en'"`
	Formato             string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// INEGIObservation represents a single chronological data point in an INEGI indicator series.
type INEGIObservation struct {
	Periodo   string `json:"periodo"`
	Valor     string `json:"valor"`
	Area      string `json:"cobertura_geografica,omitempty"`
	Estatus   string `json:"estatus,omitempty"`
	Excepcion string `json:"excepcion,omitempty"`
}

// INEGISeriesResult represents one decoded indicator series returned by INEGI Indicadores v2.0.
type INEGISeriesResult struct {
	IDIndicador         string             `json:"id_indicador"`
	Nombre              string             `json:"nombre,omitempty"`
	FrecuenciaClave     string             `json:"frecuencia_clave,omitempty"`
	Frecuencia          string             `json:"frecuencia,omitempty"`
	UnidadClave         string             `json:"unidad_clave,omitempty"`
	Unidad              string             `json:"unidad,omitempty"`
	UltimaActualizacion string             `json:"ultima_actualizacion,omitempty"`
	TotalObservaciones  int                `json:"total_observaciones"`
	Mostradas           int                `json:"mostradas"`
	Truncado            bool               `json:"truncado,omitempty"`
	Observaciones       []INEGIObservation `json:"observaciones"`
}

// INEGIConsultarIndicadorOutput holds the structured response of inegi_consultar_indicador.
type INEGIConsultarIndicadorOutput struct {
	Fuente         string              `json:"fuente"`
	BancoResuelto  string              `json:"banco_resuelto"`
	AreaGeografica string              `json:"area_geografica"`
	Recientes      bool                `json:"recientes"`
	Idioma         string              `json:"idioma"`
	TotalSeries    int                 `json:"total_series"`
	Aviso          string              `json:"aviso,omitempty"`
	Series         []INEGISeriesResult `json:"series"`
}

// INEGIMetadatosIndicadorInput defines parameters for inegi_metadatos_indicador.
type INEGIMetadatosIndicadorInput struct {
	IDIndicador string `json:"id_indicador" jsonschema:"ID numérico del indicador del INEGI (ej. '1002000001' o '910392')"`
	Fuente      string `json:"fuente,omitempty" jsonschema:"Banco de datos: 'auto' (default, auto-resuelve entre BISE y BIE-BISE), 'BISE' o 'BIE' ('BIE-BISE')"`
	Idioma      string `json:"idioma,omitempty" jsonschema:"Idioma de los metadatos: 'es' (default) o 'en'"`
	Formato     string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// INEGIMetadatosIndicadorOutput holds resolved official metadata for an INEGI indicator.
type INEGIMetadatosIndicadorOutput struct {
	Fuente              string `json:"fuente"`
	BancoResuelto       string `json:"banco_resuelto"`
	IDIndicador         string `json:"id_indicador"`
	Nombre              string `json:"nombre"`
	UnidadClave         string `json:"unidad_clave,omitempty"`
	Unidad              string `json:"unidad,omitempty"`
	MultiplicadorUnidad string `json:"multiplicador_unidad,omitempty"`
	FrecuenciaClave     string `json:"frecuencia_clave,omitempty"`
	Frecuencia          string `json:"frecuencia,omitempty"`
	TemaClave           string `json:"tema_clave,omitempty"`
	Tema                string `json:"tema,omitempty"`
	FuentesClave        string `json:"fuentes_clave,omitempty"`
	NotaClave           string `json:"nota_clave,omitempty"`
	UltimaActualizacion string `json:"ultima_actualizacion,omitempty"`
	UltimoPeriodo       string `json:"ultimo_periodo,omitempty"`
	UltimoValor         string `json:"ultimo_valor,omitempty"`
}

// --- Upstream Wire Payloads ---

type inegiRawIndicatorEnvelope struct {
	Header struct {
		Name  string `json:"Name"`
		Email string `json:"Email"`
	} `json:"Header"`
	Series []inegiRawSeries `json:"Series"`
}

type inegiRawSeries struct {
	Indicador    string                `json:"INDICADOR"`
	Freq         string                `json:"FREQ"`
	Topic        string                `json:"TOPIC"`
	Unit         string                `json:"UNIT"`
	UnitMult     string                `json:"UNIT_MULT"`
	Note         string                `json:"NOTE"`
	Source       string                `json:"SOURCE"`
	LastUpdate   string                `json:"LASTUPDATE"`
	Observations []inegiRawObservation `json:"OBSERVATIONS"`
}

type inegiRawObservation struct {
	TimePeriod   string  `json:"TIME_PERIOD"`
	ObsValue     string  `json:"OBS_VALUE"`
	ObsException *string `json:"OBS_EXCEPTION"`
	ObsStatus    string  `json:"OBS_STATUS"`
	CoberGeo     string  `json:"COBER_GEO"`
}

type inegiRawCodeList struct {
	ID   string `json:"id"`
	Code []struct {
		Value       string `json:"value"`
		Description string `json:"Description"`
	} `json:"CODE"`
}

func decodeINEGIIndicatorPayload(raw json.RawMessage, maxObs int) ([]INEGISeriesResult, string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, "", fmt.Errorf("empty payload")
	}
	// INEGI returns a JSON string array on logical errors (e.g. ["ErrorInfo:No se encontraron resultados", ..., "ErrorCode:100"]).
	if trimmed[0] == '[' {
		var errArr []string
		if err := json.Unmarshal(trimmed, &errArr); err == nil {
			msg := cleanWhitespace(sanitizeUntrustedText(strings.Join(errArr, "; "), false))
			return nil, msg, nil
		}
	}

	var env inegiRawIndicatorEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, "", err
	}

	out := make([]INEGISeriesResult, 0, len(env.Series))
	for _, s := range env.Series {
		id := cleanWhitespace(sanitizeUntrustedText(s.Indicador, false))
		curated, hasCurated := inegiCuratedByID[id]

		freqCode := cleanWhitespace(sanitizeUntrustedText(s.Freq, false))
		freqLabel := inegiFreqLabels[freqCode]
		if freqLabel == "" && hasCurated {
			freqLabel = curated.Periodicidad
		}

		unitCode := cleanWhitespace(sanitizeUntrustedText(s.Unit, false))
		unitLabel := ""
		if hasCurated {
			unitLabel = curated.Unidad
		}

		name := ""
		if hasCurated {
			name = curated.Nombre
		}

		rawObs := s.Observations
		totalObs := len(rawObs)
		truncated := false
		// Keep the most recent observations regardless of whether INEGI orders ascending or descending.
		if maxObs > 0 && len(rawObs) > maxObs {
			truncated = true
			if len(rawObs) >= 2 && rawObs[0].TimePeriod < rawObs[len(rawObs)-1].TimePeriod {
				rawObs = rawObs[len(rawObs)-maxObs:]
			} else {
				rawObs = rawObs[:maxObs]
			}
		}

		obs := make([]INEGIObservation, 0, len(rawObs))
		for _, o := range rawObs {
			exc := ""
			if o.ObsException != nil {
				exc = truncateText(cleanWhitespace(sanitizeUntrustedText(*o.ObsException, false)), 80)
			}
			obs = append(obs, INEGIObservation{
				Periodo:   truncateText(cleanWhitespace(sanitizeUntrustedText(o.TimePeriod, false)), 40),
				Valor:     cleanINEGIObsValue(o.ObsValue),
				Area:      truncateText(cleanWhitespace(sanitizeUntrustedText(o.CoberGeo, false)), 20),
				Estatus:   truncateText(cleanWhitespace(sanitizeUntrustedText(o.ObsStatus, false)), 20),
				Excepcion: exc,
			})
		}

		out = append(out, INEGISeriesResult{
			IDIndicador:         id,
			Nombre:              name,
			FrecuenciaClave:     freqCode,
			Frecuencia:          freqLabel,
			UnidadClave:         unitCode,
			Unidad:              unitLabel,
			UltimaActualizacion: truncateText(cleanWhitespace(sanitizeUntrustedText(s.LastUpdate, false)), 80),
			TotalObservaciones:  totalObs,
			Mostradas:           len(obs),
			Truncado:            truncated,
			Observaciones:       obs,
		})
	}
	return out, "", nil
}

// cleanINEGIObsValue trims INEGI's 20-digit trailing decimal zeroes (e.g. "130911314.00000000000000000000" -> "130911314")
// while keeping meaningful fractional precision and leaving non-numeric markers untouched.
func cleanINEGIObsValue(raw string) string {
	s := cleanWhitespace(sanitizeUntrustedText(raw, false))
	if s == "" {
		return ""
	}
	dot := strings.IndexByte(s, '.')
	if dot < 0 {
		return truncateText(s, 64)
	}
	// Verify it looks like a plain decimal number before trimming zeroes.
	start := 0
	if s[0] == '-' || s[0] == '+' {
		start = 1
	}
	if start >= dot {
		return truncateText(s, 64)
	}
	for i := start; i < len(s); i++ {
		if i == dot {
			continue
		}
		if s[i] < '0' || s[i] > '9' {
			return truncateText(s, 64)
		}
	}
	trimmed := strings.TrimRight(s, "0")
	trimmed = strings.TrimSuffix(trimmed, ".")
	if trimmed == "" || trimmed == "-" || trimmed == "+" {
		return "0"
	}
	return trimmed
}
