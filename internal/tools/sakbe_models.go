package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	// DefaultINEGISakbeBaseURL is the official base URL for the INEGI Sakbé v3.1 routing API.
	DefaultINEGISakbeBaseURL = "https://gaia.inegi.org.mx"

	sakbeBasePath = "/sakbe_v3.1"
	sakbeSource   = "INEGI — API de Ruteo Sakbé v3.1 (Red Nacional de Caminos)"

	// SakbeCatalogResourceURI is the static MCP resource URI exposing Sakbé vehicle and route catalogs.
	SakbeCatalogResourceURI   = "mexico://inegi/sakbe/catalogos"
	promptPlanificarRutaSakbe = "planificar_ruta_carretera_sakbe"

	sakbeDefaultDestLimit  = 15
	sakbeMaxDestLimit      = 50
	sakbeDefaultScale      = 50_000
	sakbeMaxScale          = 1_000_000
	sakbeDefaultStepsLimit = 100
	sakbeMaxStepsLimit     = 300
	sakbeMaxGeoJSONRunes   = 32_000
)

// SakbeVehicleType describes an official INEGI Sakbé v3.1 vehicle classification for toll computation.
type SakbeVehicleType struct {
	Codigo int    `json:"codigo"`
	Nombre string `json:"nombre"`
	Ejes   int    `json:"ejes_base"`
}

var sakbeVehicles = []SakbeVehicleType{
	{Codigo: 0, Nombre: "Motocicleta", Ejes: 2},
	{Codigo: 1, Nombre: "Automóvil", Ejes: 2},
	{Codigo: 2, Nombre: "Automóvil con remolque de 1 eje", Ejes: 3},
	{Codigo: 3, Nombre: "Automóvil con remolque de 2 ejes", Ejes: 4},
	{Codigo: 4, Nombre: "Pick-up / Camioneta ligera", Ejes: 2},
	{Codigo: 5, Nombre: "Autobús de 2 ejes", Ejes: 2},
	{Codigo: 6, Nombre: "Autobús de 3 ejes", Ejes: 3},
	{Codigo: 7, Nombre: "Autobús de 4 ejes", Ejes: 4},
	{Codigo: 8, Nombre: "Camión de carga de 2 ejes", Ejes: 2},
	{Codigo: 9, Nombre: "Camión de carga de 3 ejes", Ejes: 3},
	{Codigo: 10, Nombre: "Camión de carga de 4 ejes", Ejes: 4},
	{Codigo: 11, Nombre: "Camión de carga de 5 ejes", Ejes: 5},
	{Codigo: 12, Nombre: "Camión de carga de 6 ejes", Ejes: 6},
	{Codigo: 13, Nombre: "Camión de carga de 7 ejes", Ejes: 7},
	{Codigo: 14, Nombre: "Camión de carga de 8 ejes", Ejes: 8},
	{Codigo: 15, Nombre: "Camión de carga de 9 ejes", Ejes: 9},
}

var sakbeVehicleByCode = func() map[int]string {
	m := make(map[int]string, len(sakbeVehicles))
	for _, v := range sakbeVehicles {
		m[v.Codigo] = v.Nombre
	}
	return m
}()

// --- Tool Inputs & Outputs ---

// SakbeBuscarDestinosInput defines parameters for sakbe_buscar_destinos.
type SakbeBuscarDestinosInput struct {
	Texto   string `json:"texto" jsonschema:"Nombre de la ciudad, localidad, aeropuerto, puerto, cruce fronterizo o sitio turístico a buscar en la Red Nacional de Caminos (ej. 'Guadalajara', 'Monterrey', 'Aeropuerto Cancún')"`
	Limite  *int   `json:"limite,omitempty" jsonschema:"Máximo de destinos a devolver (1 a 50, default 15)"`
	Formato string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// SakbeDestination represents one destination returned by Sakbé buscadestino.
type SakbeDestination struct {
	IDDestino string `json:"id_destino"`
	Nombre    string `json:"nombre"`
	Entidad   string `json:"entidad,omitempty"`
	Municipio string `json:"municipio,omitempty"`
	Tipo      string `json:"tipo,omitempty"`
	Latitud   string `json:"latitud,omitempty"`
	Longitud  string `json:"longitud,omitempty"`
}

// SakbeBuscarDestinosOutput holds the structured response of sakbe_buscar_destinos.
type SakbeBuscarDestinosOutput struct {
	Fuente    string             `json:"fuente"`
	Texto     string             `json:"texto"`
	Limite    int                `json:"limite"`
	Mostrados int                `json:"mostrados"`
	Destinos  []SakbeDestination `json:"destinos"`
}

// SakbeBuscarTramoInput defines parameters for sakbe_buscar_tramo_cercano.
type SakbeBuscarTramoInput struct {
	Latitud          float64 `json:"latitud" jsonschema:"Latitud en grados decimales (GRS80/WGS84) del punto en México (ej. 19.4326)"`
	Longitud         float64 `json:"longitud" jsonschema:"Longitud en grados decimales (GRS80/WGS84) del punto en México (ej. -99.1332)"`
	Escala           *int    `json:"escala,omitempty" jsonschema:"Escala cartográfica / radio de tolerancia para localizar el tramo vial más cercano (100 a 1000000, default 50000)"`
	IncluirGeometria bool    `json:"incluir_geometria,omitempty" jsonschema:"Si es true, incluye la geometría GeoJSON del tramo vial (default: false para ahorrar tokens)"`
	Formato          string  `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// SakbeRoadSegment represents a road link returned by Sakbé buscalinea.
type SakbeRoadSegment struct {
	IDRed     string `json:"id_red"`
	Source    string `json:"source"`
	Target    string `json:"target"`
	Nombre    string `json:"nombre,omitempty"`
	Geometria string `json:"geojson,omitempty"`
}

// SakbeBuscarTramoOutput holds the structured response of sakbe_buscar_tramo_cercano.
type SakbeBuscarTramoOutput struct {
	Fuente   string           `json:"fuente"`
	Latitud  float64          `json:"latitud"`
	Longitud float64          `json:"longitud"`
	Escala   int              `json:"escala"`
	Tramo    SakbeRoadSegment `json:"tramo"`
}

// SakbeCalcularRutaInput defines parameters for sakbe_calcular_ruta (and shared routing parameters).
type SakbeCalcularRutaInput struct {
	IDDestinoOrigen  string   `json:"id_destino_origen,omitempty" jsonschema:"ID del destino inicial obtenido con sakbe_buscar_destinos (alternativa a id_red_origen/source_origen/target_origen)"`
	IDRedOrigen      string   `json:"id_red_origen,omitempty" jsonschema:"ID de tramo vial inicial (id_red) obtenido con sakbe_buscar_tramo_cercano cuando el origen es una coordenada"`
	SourceOrigen     string   `json:"source_origen,omitempty" jsonschema:"Nodo source del tramo inicial obtenido con sakbe_buscar_tramo_cercano"`
	TargetOrigen     string   `json:"target_origen,omitempty" jsonschema:"Nodo target del tramo inicial obtenido con sakbe_buscar_tramo_cercano"`
	IDDestinoFinal   string   `json:"id_destino_final,omitempty" jsonschema:"ID del destino final obtenido con sakbe_buscar_destinos (alternativa a id_red_final/source_final/target_final)"`
	IDRedFinal       string   `json:"id_red_final,omitempty" jsonschema:"ID de tramo vial final (id_red) obtenido con sakbe_buscar_tramo_cercano cuando el destino es una coordenada"`
	SourceFinal      string   `json:"source_final,omitempty" jsonschema:"Nodo source del tramo final obtenido con sakbe_buscar_tramo_cercano"`
	TargetFinal      string   `json:"target_final,omitempty" jsonschema:"Nodo target del tramo final obtenido con sakbe_buscar_tramo_cercano"`
	Preferencia      string   `json:"preferencia,omitempty" jsonschema:"Modalidad de ruta: 'optima' (default, balance tiempo/distancia), 'cuota' (prioriza autopistas de peaje) o 'libre' (evita casetas)"`
	Vehiculo         *int     `json:"vehiculo,omitempty" jsonschema:"Código de tipo de vehículo (0=Moto, 1=Automóvil [default], 4=Pick-up, 5..7=Autobús 2-4 ejes, 8..15=Camión 2-9 ejes; ver mexico://inegi/sakbe/catalogos)"`
	EjesExcedentes   *int     `json:"ejes_excedentes,omitempty" jsonschema:"Número de ejes excedentes para recálculo de peaje (0 a 10, default 0)"`
	LineasEvitar     string   `json:"lineas_evitar,omitempty" jsonschema:"IDs opcionales de tramos viales (id_red) a bloquear/evitar separados por coma"`
	RendimientoKmL   *float64 `json:"rendimiento_km_litro,omitempty" jsonschema:"Rendimiento estimado del vehículo en km/litro (opcional, para estimar gasto de combustible junto con precio_litro_mxn)"`
	PrecioLitroMXN   *float64 `json:"precio_litro_mxn,omitempty" jsonschema:"Precio del combustible en MXN/litro (opcional, puedes consultarlo con sakbe_combustibles)"`
	IncluirGeometria bool     `json:"incluir_geometria,omitempty" jsonschema:"Si es true, incluye la geometría GeoJSON de la ruta completa acotada (default: false para ahorrar tokens)"`
	Formato          string   `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// SakbeCalcularRutaOutput holds the summary metrics of a calculated road route.
type SakbeCalcularRutaOutput struct {
	Fuente                 string   `json:"fuente"`
	Preferencia            string   `json:"preferencia"`
	Vehiculo               string   `json:"vehiculo"`
	EjesExcedentes         int      `json:"ejes_excedentes"`
	DistanciaKm            float64  `json:"distancia_km"`
	TiempoMinutos          float64  `json:"tiempo_minutos"`
	TiempoLegible          string   `json:"tiempo_estimado"`
	UsaPeaje               bool     `json:"usa_peaje"`
	CostoCasetasMXN        float64  `json:"costo_casetas_mxn"`
	CostoEjesExcedentesMXN float64  `json:"costo_ejes_excedentes_mxn,omitempty"`
	LitrosEstimados        *float64 `json:"litros_combustible_estimados,omitempty"`
	CostoCombustibleMXN    *float64 `json:"costo_combustible_estimado_mxn,omitempty"`
	CostoTotalViajeMXN     float64  `json:"costo_total_estimado_mxn"`
	GeometriaGeoJSON       string   `json:"geojson,omitempty"`
	GeometriaTruncada      bool     `json:"geojson_truncado,omitempty"`
}

// SakbeItinerarioRutaInput defines parameters for sakbe_itinerario_ruta.
type SakbeItinerarioRutaInput struct {
	IDDestinoOrigen  string `json:"id_destino_origen,omitempty" jsonschema:"ID del destino inicial obtenido con sakbe_buscar_destinos"`
	IDRedOrigen      string `json:"id_red_origen,omitempty" jsonschema:"ID de tramo vial inicial (id_red) obtenido con sakbe_buscar_tramo_cercano"`
	SourceOrigen     string `json:"source_origen,omitempty" jsonschema:"Nodo source del tramo inicial"`
	TargetOrigen     string `json:"target_origen,omitempty" jsonschema:"Nodo target del tramo inicial"`
	IDDestinoFinal   string `json:"id_destino_final,omitempty" jsonschema:"ID del destino final obtenido con sakbe_buscar_destinos"`
	IDRedFinal       string `json:"id_red_final,omitempty" jsonschema:"ID de tramo vial final (id_red) obtenido con sakbe_buscar_tramo_cercano"`
	SourceFinal      string `json:"source_final,omitempty" jsonschema:"Nodo source del tramo final"`
	TargetFinal      string `json:"target_final,omitempty" jsonschema:"Nodo target del tramo final"`
	Preferencia      string `json:"preferencia,omitempty" jsonschema:"Modalidad de itinerario: 'optima' (default -> detalle_o), 'cuota' (detalle_c) o 'libre' (detalle_l)"`
	Vehiculo         *int   `json:"vehiculo,omitempty" jsonschema:"Código de tipo de vehículo (0..15, default 1 Automóvil)"`
	EjesExcedentes   *int   `json:"ejes_excedentes,omitempty" jsonschema:"Número de ejes excedentes (0 a 10, default 0)"`
	LineasEvitar     string `json:"lineas_evitar,omitempty" jsonschema:"IDs opcionales de tramos viales a evitar separados por coma"`
	LimiteTramos     *int   `json:"limite_tramos,omitempty" jsonschema:"Máximo de indicaciones/tramos paso a paso a mostrar (1 a 300, default 100)"`
	IncluirGeometria bool   `json:"incluir_geometria,omitempty" jsonschema:"Si es true, incluye el GeoJSON individual de cada tramo mostrado (default: false para ahorrar tokens)"`
	Formato          string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// SakbeItineraryStep represents one maneuver or road segment in a step-by-step Sakbé itinerary.
type SakbeItineraryStep struct {
	Orden          int     `json:"orden"`
	Instruccion    string  `json:"instruccion"`
	Giro           string  `json:"giro,omitempty"`
	DistanciaKm    float64 `json:"distancia_km"`
	TiempoMinutos  float64 `json:"tiempo_minutos"`
	CostoCasetaMXN float64 `json:"costo_caseta_mxn,omitempty"`
	Geometria      string  `json:"geojson,omitempty"`
}

// SakbeItinerarioRutaOutput holds the step-by-step itinerary and full route totals.
type SakbeItinerarioRutaOutput struct {
	Fuente               string               `json:"fuente"`
	Metodo               string               `json:"metodo"`
	Preferencia          string               `json:"preferencia"`
	Vehiculo             string               `json:"vehiculo"`
	TotalTramos          int                  `json:"total_tramos"`
	TramosMostrados      int                  `json:"tramos_mostrados"`
	Truncado             bool                 `json:"truncado,omitempty"`
	DistanciaTotalKm     float64              `json:"distancia_total_km"`
	TiempoTotalMinutos   float64              `json:"tiempo_total_minutos"`
	TotalCasetas         int                  `json:"total_casetas"`
	CostoTotalCasetasMXN float64              `json:"costo_total_casetas_mxn"`
	Tramos               []SakbeItineraryStep `json:"tramos"`
}

// SakbeCombustiblesInput defines parameters for sakbe_combustibles.
type SakbeCombustiblesInput struct {
	Formato string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// SakbeFuelItem represents one reference fuel entry returned by Sakbé /combustible.
type SakbeFuelItem struct {
	ID            string  `json:"id,omitempty"`
	Tipo          string  `json:"tipo"`
	CostoLitroMXN float64 `json:"costo_litro_mxn"`
}

// SakbeCombustiblesOutput holds reference fuel prices from Sakbé v3.1.
type SakbeCombustiblesOutput struct {
	Fuente       string          `json:"fuente"`
	Total        int             `json:"total"`
	Combustibles []SakbeFuelItem `json:"combustibles"`
}

// --- Polymorphic Sakbé Wire Decoders ---

type sakbeStatusEnvelope struct {
	Data     json.RawMessage `json:"data"`
	Response *struct {
		Success *bool  `json:"success"`
		Message string `json:"message"`
	} `json:"response"`
}

func unwrapSakbeData(raw json.RawMessage) (json.RawMessage, string, bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, "", false, fmt.Errorf("empty sakbe response")
	}
	if trimmed[0] == '[' {
		return trimmed, "", true, nil
	}
	var env sakbeStatusEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, "", false, err
	}
	if env.Response != nil && env.Response.Success != nil && !*env.Response.Success {
		msg := cleanWhitespace(sanitizeUntrustedText(env.Response.Message, false))
		return nil, msg, false, nil
	}
	if len(bytes.TrimSpace(env.Data)) > 0 && !bytes.Equal(bytes.TrimSpace(env.Data), []byte("null")) {
		return bytes.TrimSpace(env.Data), "", true, nil
	}
	return trimmed, "", true, nil
}

func anyToString(v any) string {
	switch val := v.(type) {
	case nil:
		return ""
	case string:
		return cleanWhitespace(sanitizeUntrustedText(val, false))
	case float64:
		if val == math.Trunc(val) {
			return strconv.FormatInt(int64(val), 10)
		}
		return strconv.FormatFloat(val, 'f', -1, 64)
	case json.Number:
		return cleanWhitespace(sanitizeUntrustedText(val.String(), false))
	case bool:
		if val {
			return "true"
		}
		return "false"
	default:
		b, err := json.Marshal(val)
		if err != nil {
			return ""
		}
		return cleanWhitespace(sanitizeUntrustedText(string(b), false))
	}
}

func anyToFloat(v any) float64 {
	switch val := v.(type) {
	case float64:
		if math.IsNaN(val) || math.IsInf(val, 0) {
			return 0
		}
		return val
	case json.Number:
		f, _ := val.Float64()
		return f
	case string:
		cleaned := strings.ReplaceAll(strings.TrimSpace(val), ",", "")
		cleaned = strings.TrimPrefix(cleaned, "$")
		f, _ := strconv.ParseFloat(cleaned, 64)
		return f
	default:
		return 0
	}
}

func anyToBool(v any) bool {
	switch val := v.(type) {
	case bool:
		return val
	case string:
		lower := strings.ToLower(strings.TrimSpace(val))
		return lower == "t" || lower == "true" || lower == "si" || lower == "sí" || lower == "1"
	case float64:
		return val != 0
	default:
		return false
	}
}

func mapFirstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s := anyToString(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func mapFirstFloat(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if f := anyToFloat(v); f != 0 {
				return f
			}
		}
	}
	return 0
}

func decodeJSONMaps(raw json.RawMessage) ([]map[string]any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if trimmed[0] == '[' {
		var list []map[string]any
		if err := dec.Decode(&list); err != nil {
			return nil, err
		}
		return list, nil
	}
	var single map[string]any
	if err := dec.Decode(&single); err != nil {
		return nil, err
	}
	return []map[string]any{single}, nil
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func formatMinutesHuman(mins float64) string {
	if mins <= 0 {
		return "0 min"
	}
	totalMins := int(math.Round(mins))
	h := totalMins / 60
	m := totalMins % 60
	if h == 0 {
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%d h %d min", h, m)
}
