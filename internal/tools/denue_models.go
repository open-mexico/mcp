package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const (
	// DefaultINEGIDENUEBaseURL is the official base URL for the INEGI DENUE v1 API.
	DefaultINEGIDENUEBaseURL = "https://www.inegi.org.mx"

	denueConsultaBasePath = "/app/api/denue/v1/consulta"
	denueSourceName       = "INEGI DENUE (Directorio Estadístico Nacional de Unidades Económicas)"

	// DENUECatalogResourceURI is the static MCP resource URI exposing INEGI DENUE reference catalogs.
	DENUECatalogResourceURI = "mexico://inegi/denue/catalogos"
	promptExplorarDENUE     = "explorar_unidades_economicas_denue"

	denueDefaultRadiusMeters = 500
	denueMaxRadiusMeters     = 5000
	denueDefaultLimit        = 10
	denueMaxLimit            = 50
	denueMaxPaginationStart  = 100_000
	denueMaxConditionRunes   = 150
	denueMaxFieldRunes       = 300
)

// DENUECatalogEntry describes a static INEGI reference code (entidad federativa or estrato).
type DENUECatalogEntry struct {
	Clave  string `json:"clave"`
	Nombre string `json:"nombre"`
}

// denueEntidades lists official INEGI two-digit state codes (00 = Nacional, 01..32 = states).
var denueEntidades = []DENUECatalogEntry{
	{Clave: "00", Nombre: "Nacional (todas las entidades)"},
	{Clave: "01", Nombre: "Aguascalientes"},
	{Clave: "02", Nombre: "Baja California"},
	{Clave: "03", Nombre: "Baja California Sur"},
	{Clave: "04", Nombre: "Campeche"},
	{Clave: "05", Nombre: "Coahuila de Zaragoza"},
	{Clave: "06", Nombre: "Colima"},
	{Clave: "07", Nombre: "Chiapas"},
	{Clave: "08", Nombre: "Chihuahua"},
	{Clave: "09", Nombre: "Ciudad de México"},
	{Clave: "10", Nombre: "Durango"},
	{Clave: "11", Nombre: "Guanajuato"},
	{Clave: "12", Nombre: "Guerrero"},
	{Clave: "13", Nombre: "Hidalgo"},
	{Clave: "14", Nombre: "Jalisco"},
	{Clave: "15", Nombre: "Estado de México"},
	{Clave: "16", Nombre: "Michoacán de Ocampo"},
	{Clave: "17", Nombre: "Morelos"},
	{Clave: "18", Nombre: "Nayarit"},
	{Clave: "19", Nombre: "Nuevo León"},
	{Clave: "20", Nombre: "Oaxaca"},
	{Clave: "21", Nombre: "Puebla"},
	{Clave: "22", Nombre: "Querétaro"},
	{Clave: "23", Nombre: "Quintana Roo"},
	{Clave: "24", Nombre: "San Luis Potosí"},
	{Clave: "25", Nombre: "Sinaloa"},
	{Clave: "26", Nombre: "Sonora"},
	{Clave: "27", Nombre: "Tabasco"},
	{Clave: "28", Nombre: "Tamaulipas"},
	{Clave: "29", Nombre: "Tlaxcala"},
	{Clave: "30", Nombre: "Veracruz de Ignacio de la Llave"},
	{Clave: "31", Nombre: "Yucatán"},
	{Clave: "32", Nombre: "Zacatecas"},
}

// denueEstratos lists official INEGI employment-size strata (0 = all, 1..7 = size buckets).
var denueEstratos = []DENUECatalogEntry{
	{Clave: "0", Nombre: "Todos los estratos"},
	{Clave: "1", Nombre: "0 a 5 personas"},
	{Clave: "2", Nombre: "6 a 10 personas"},
	{Clave: "3", Nombre: "11 a 30 personas"},
	{Clave: "4", Nombre: "31 a 50 personas"},
	{Clave: "5", Nombre: "51 a 100 personas"},
	{Clave: "6", Nombre: "101 a 250 personas"},
	{Clave: "7", Nombre: "251 y más personas"},
}

var denueEntidadByCode = func() map[string]string {
	m := make(map[string]string, len(denueEntidades))
	for _, e := range denueEntidades {
		m[e.Clave] = e.Nombre
	}
	return m
}()

var denueEstratoByCode = func() map[string]string {
	m := make(map[string]string, len(denueEstratos))
	for _, e := range denueEstratos {
		m[e.Clave] = e.Nombre
	}
	return m
}()

// --- Tool Input Schemas ---

// DENUESearchNearbyInput defines arguments for denue_buscar_cerca.
type DENUESearchNearbyInput struct {
	Condicion string  `json:"condicion,omitempty" jsonschema:"Palabra(s) clave a buscar en nombre, razón social, calle, colonia o actividad (separadas por coma), o 'todos' para no filtrar (default: todos)"`
	Latitud   float64 `json:"latitud" jsonschema:"Latitud en grados decimales del punto central (ej. 19.4326 para CDMX)"`
	Longitud  float64 `json:"longitud" jsonschema:"Longitud en grados decimales del punto central (ej. -99.1332 para CDMX)"`
	Metros    *int    `json:"metros,omitempty" jsonschema:"Radio de búsqueda en metros alrededor del punto (1 a 5000, default 500)"`
	Limite    *int    `json:"limite,omitempty" jsonschema:"Máximo de establecimientos a devolver en la respuesta (1 a 50, default 10)"`
	Formato   string  `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// DENUESearchInput defines arguments for denue_buscar.
type DENUESearchInput struct {
	Condicion  string `json:"condicion,omitempty" jsonschema:"Palabra(s) clave a buscar o 'todos' para no filtrar por texto (default: todos)"`
	Entidad    string `json:"entidad,omitempty" jsonschema:"Clave INEGI de 2 dígitos de la entidad federativa ('01' a '32', o '00' para todo el país; default: '00')"`
	Municipio  string `json:"municipio,omitempty" jsonschema:"Clave de municipio de 3 dígitos (ej. '015') o '0' para todos; al especificarlo activa consulta detallada BuscarAreaActEstr"`
	Localidad  string `json:"localidad,omitempty" jsonschema:"Clave de localidad de 4 dígitos (ej. '0001') o '0' para todas; al especificarlo activa BuscarAreaActEstr"`
	Actividad  string `json:"actividad,omitempty" jsonschema:"Clave SCIAN de actividad económica de 2 (sector), 3 (subsector), 4 (rama) o 6 (clase) dígitos (ej. '722511') o '0' para todas; al especificarlo activa BuscarAreaActEstr"`
	Estrato    *int   `json:"estrato,omitempty" jsonschema:"Estrato de personal ocupado: 0=todos, 1=0-5, 2=6-10, 3=11-30, 4=31-50, 5=51-100, 6=101-250, 7=251+ personas"`
	SoloNombre bool   `json:"solo_nombre,omitempty" jsonschema:"Si es true (y no se usan filtros de municipio/localidad/actividad/estrato), busca coincidencias únicamente en el nombre o razón social (método Nombre)"`
	Inicio     *int   `json:"inicio,omitempty" jsonschema:"Número de registro inicial base 1 para paginación (1 a 100000, default 1)"`
	Limite     *int   `json:"limite,omitempty" jsonschema:"Cantidad máxima de establecimientos por página (1 a 50, default 10)"`
	Formato    string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// DENUEFichaInput defines arguments for denue_obtener_ficha.
type DENUEFichaInput struct {
	ID      string `json:"id" jsonschema:"Identificador numérico único (Id) del establecimiento en el DENUE"`
	Formato string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// DENUECountInput defines arguments for denue_cuantificar.
type DENUECountInput struct {
	Actividad      string `json:"actividad,omitempty" jsonschema:"Clave SCIAN de actividad económica de 2 a 6 dígitos (ej. '722511' o '46') o '0' para todas (default: '0')"`
	AreaGeografica string `json:"area_geografica,omitempty" jsonschema:"Clave geoestadística: '0' (nacional), 2 dígitos (entidad, ej. '09'), 5 dígitos (municipio, ej. '09015') o 9 dígitos (localidad) (default: '0')"`
	Estrato        *int   `json:"estrato,omitempty" jsonschema:"Estrato de personal ocupado: 0=todos (default), 1=0-5, 2=6-10, 3=11-30, 4=31-50, 5=51-100, 6=101-250, 7=251+ personas"`
	Formato        string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (default, compacto), json o markdown"`
}

// --- Tool Output Models ---

// DENUEEstablishment is a sanitized, normalized economic unit returned by the INEGI DENUE v1 API.
type DENUEEstablishment struct {
	ID                  string `json:"id"`
	CLEE                string `json:"clee,omitempty"`
	Nombre              string `json:"nombre"`
	RazonSocial         string `json:"razon_social,omitempty"`
	ClaseActividad      string `json:"clase_actividad,omitempty"`
	Estrato             string `json:"estrato,omitempty"`
	Direccion           string `json:"direccion,omitempty"`
	Colonia             string `json:"colonia,omitempty"`
	CodigoPostal        string `json:"codigo_postal,omitempty"`
	Ubicacion           string `json:"ubicacion,omitempty"`
	Telefono            string `json:"telefono,omitempty"`
	Correo              string `json:"correo,omitempty"`
	SitioWeb            string `json:"sitio_web,omitempty"`
	Tipo                string `json:"tipo,omitempty"`
	Latitud             string `json:"latitud,omitempty"`
	Longitud            string `json:"longitud,omitempty"`
	CentroComercial     string `json:"centro_comercial,omitempty"`
	TipoCentroComercial string `json:"tipo_centro_comercial,omitempty"`
	NumeroLocal         string `json:"numero_local,omitempty"`
}

// DENUESearchOutput is the structured response for denue_buscar_cerca and denue_buscar.
type DENUESearchOutput struct {
	Fuente            string               `json:"fuente"`
	Metodo            string               `json:"metodo"`
	Condicion         string               `json:"condicion"`
	Entidad           string               `json:"entidad,omitempty"`
	Municipio         string               `json:"municipio,omitempty"`
	Localidad         string               `json:"localidad,omitempty"`
	Actividad         string               `json:"actividad,omitempty"`
	Estrato           string               `json:"estrato,omitempty"`
	Latitud           *float64             `json:"latitud,omitempty"`
	Longitud          *float64             `json:"longitud,omitempty"`
	RadioMetros       *int                 `json:"radio_metros,omitempty"`
	Inicio            int                  `json:"inicio,omitempty"`
	Limite            int                  `json:"limite"`
	TotalDevueltosAPI int                  `json:"total_devueltos_api"`
	Mostrados         int                  `json:"mostrados"`
	HayMas            bool                 `json:"hay_mas"`
	SiguienteInicio   *int                 `json:"siguiente_inicio,omitempty"`
	Aviso             string               `json:"aviso,omitempty"`
	Establecimientos  []DENUEEstablishment `json:"establecimientos"`
}

// DENUEFichaOutput is the structured response for denue_obtener_ficha.
type DENUEFichaOutput struct {
	Fuente          string             `json:"fuente"`
	Metodo          string             `json:"metodo"`
	Establecimiento DENUEEstablishment `json:"establecimiento"`
}

// DENUECountItem represents one count row returned by INEGI DENUE Cuantificar.
type DENUECountItem struct {
	Actividad      string `json:"actividad,omitempty"`
	AreaGeografica string `json:"area_geografica,omitempty"`
	Total          int    `json:"total"`
}

// DENUECountOutput is the structured response for denue_cuantificar.
type DENUECountOutput struct {
	Fuente         string           `json:"fuente"`
	Metodo         string           `json:"metodo"`
	Actividad      string           `json:"actividad"`
	AreaGeografica string           `json:"area_geografica"`
	Estrato        string           `json:"estrato"`
	Total          int              `json:"total"`
	Desglose       []DENUECountItem `json:"desglose,omitempty"`
	Aviso          string           `json:"aviso,omitempty"`
}

// --- Tolerant Raw JSON Decoding for INEGI DENUE v1 ---

// flexibleString decodes JSON strings or numbers (and nulls) into a string.
type flexibleString string

func (f *flexibleString) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*f = ""
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*f = flexibleString(s)
		return nil
	}
	var num json.Number
	if err := json.Unmarshal(trimmed, &num); err == nil {
		*f = flexibleString(num.String())
		return nil
	}
	*f = flexibleString(string(trimmed))
	return nil
}

type denueRawEstablishment struct {
	CLEE                flexibleString `json:"CLEE"`
	ID                  flexibleString `json:"Id"`
	Nombre              flexibleString `json:"Nombre"`
	NomEstab            flexibleString `json:"Nom_Estab"`
	RazonSocial         flexibleString `json:"Razon_social"`
	RazSocial           flexibleString `json:"Raz_Social"`
	ClaseActividad      flexibleString `json:"Clase_actividad"`
	Estrato             flexibleString `json:"Estrato"`
	TipoVialidad        flexibleString `json:"Tipo_vialidad"`
	TipoVial            flexibleString `json:"Tipo_vial"`
	Calle               flexibleString `json:"Calle"`
	NumExterior         flexibleString `json:"Num_Exterior"`
	NumExt              flexibleString `json:"Num_Ext"`
	NumInterior         flexibleString `json:"Num_Interior"`
	NumInt              flexibleString `json:"Num_Int"`
	Colonia             flexibleString `json:"Colonia"`
	CodigoPostal        flexibleString `json:"Codigo_Postal"`
	CodigoPostalLower   flexibleString `json:"Codigo_postal"`
	CP                  flexibleString `json:"CP"`
	Ubicacion           flexibleString `json:"Ubicacion"`
	Telefono            flexibleString `json:"Telefono"`
	CorreoElectronico   flexibleString `json:"Correo_electronico"`
	CorreoE             flexibleString `json:"Correo_e"`
	CorreoCorreo        flexibleString `json:"Correo_correo"`
	SitioInternet       flexibleString `json:"Sitio_internet"`
	Tipo                flexibleString `json:"Tipo"`
	TipoEstablecimiento flexibleString `json:"Tipo_establecimiento"`
	TipoUnid            flexibleString `json:"Tipo_unid"`
	Longitud            flexibleString `json:"Longitud"`
	Latitud             flexibleString `json:"Latitud"`
	CentroComercial     flexibleString `json:"Centrocomercial"`
	TipoCentroComercial flexibleString `json:"Tipocentrocomercial"`
	NumeroLocal         flexibleString `json:"Numero_local"`
}

func (r denueRawEstablishment) toNormalized() DENUEEstablishment {
	clean := func(vals ...flexibleString) string {
		for _, v := range vals {
			s := truncateText(cleanWhitespace(sanitizeUntrustedText(string(v), false)), denueMaxFieldRunes)
			if s != "" {
				return s
			}
		}
		return ""
	}

	tipoVial := clean(r.TipoVialidad, r.TipoVial)
	calle := clean(r.Calle)
	numExt := clean(r.NumExterior, r.NumExt)
	numInt := clean(r.NumInterior, r.NumInt)

	var addrParts []string
	if tipoVial != "" && calle != "" {
		addrParts = append(addrParts, tipoVial+" "+calle)
	} else if calle != "" {
		addrParts = append(addrParts, calle)
	} else if tipoVial != "" {
		addrParts = append(addrParts, tipoVial)
	}
	if numExt != "" && !strings.EqualFold(numExt, "S/N") && numExt != "0" {
		addrParts = append(addrParts, "No. "+numExt)
	} else if strings.EqualFold(numExt, "S/N") {
		addrParts = append(addrParts, "S/N")
	}
	if numInt != "" && numInt != "0" {
		addrParts = append(addrParts, "Int. "+numInt)
	}

	return DENUEEstablishment{
		ID:                  clean(r.ID),
		CLEE:                clean(r.CLEE),
		Nombre:              clean(r.Nombre, r.NomEstab),
		RazonSocial:         clean(r.RazonSocial, r.RazSocial),
		ClaseActividad:      clean(r.ClaseActividad),
		Estrato:             clean(r.Estrato),
		Direccion:           strings.Join(addrParts, ", "),
		Colonia:             clean(r.Colonia),
		CodigoPostal:        clean(r.CodigoPostal, r.CodigoPostalLower, r.CP),
		Ubicacion:           clean(r.Ubicacion),
		Telefono:            clean(r.Telefono),
		Correo:              clean(r.CorreoElectronico, r.CorreoE, r.CorreoCorreo),
		SitioWeb:            normalizeDENUEWebsite(string(r.SitioInternet)),
		Tipo:                clean(r.Tipo, r.TipoEstablecimiento, r.TipoUnid),
		Latitud:             clean(r.Latitud),
		Longitud:            clean(r.Longitud),
		CentroComercial:     clean(r.CentroComercial),
		TipoCentroComercial: clean(r.TipoCentroComercial),
		NumeroLocal:         clean(r.NumeroLocal),
	}
}

func normalizeDENUEWebsite(raw string) string {
	s := strings.TrimSpace(sanitizeUntrustedText(raw, false))
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		return sanitizeExternalURL(s)
	}
	// Reject schemes like javascript:, data:, mailto: or anything with whitespace/credentials.
	if strings.ContainsAny(s, ":@ \t\r\n") {
		return ""
	}
	if !strings.Contains(s, ".") {
		return ""
	}
	return sanitizeExternalURL("https://" + s)
}

func isDENUENoResultsJSON(raw json.RawMessage) (string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", true
	}
	if trimmed[0] == '"' {
		var msg string
		if err := json.Unmarshal(trimmed, &msg); err == nil {
			return truncateText(cleanWhitespace(sanitizeUntrustedText(msg, false)), denueMaxFieldRunes), true
		}
	}
	return "", false
}

func decodeDENUEEstablishments(raw json.RawMessage) ([]DENUEEstablishment, string, error) {
	if msg, isMsg := isDENUENoResultsJSON(raw); isMsg {
		return []DENUEEstablishment{}, msg, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var single denueRawEstablishment
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return nil, "", err
		}
		item := single.toNormalized()
		if item.ID == "" && item.Nombre == "" {
			return []DENUEEstablishment{}, "", nil
		}
		return []DENUEEstablishment{item}, "", nil
	}
	var items []denueRawEstablishment
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, "", err
	}
	out := make([]DENUEEstablishment, 0, len(items))
	for _, it := range items {
		norm := it.toNormalized()
		if norm.ID == "" && norm.Nombre == "" && norm.CLEE == "" {
			continue
		}
		out = append(out, norm)
	}
	return out, "", nil
}

type denueRawCountRow struct {
	AE    flexibleString `json:"AE"`
	AG    flexibleString `json:"AG"`
	Total flexibleString `json:"Total"`
}

func parseFlexibleInt(s flexibleString) (int, error) {
	cleaned := strings.TrimSpace(strings.ReplaceAll(string(s), ",", ""))
	if cleaned == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(cleaned)
	if err != nil {
		return 0, fmt.Errorf("invalid count %q: %w", cleaned, err)
	}
	return n, nil
}

func decodeDENUECount(raw json.RawMessage) (int, []DENUECountItem, string, error) {
	if msg, isMsg := isDENUENoResultsJSON(raw); isMsg {
		return 0, nil, msg, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var row denueRawCountRow
		if err := json.Unmarshal(trimmed, &row); err != nil {
			return 0, nil, "", err
		}
		total, err := parseFlexibleInt(row.Total)
		if err != nil {
			return 0, nil, "", err
		}
		return total, nil, "", nil
	}

	var rows []denueRawCountRow
	if err := json.Unmarshal(trimmed, &rows); err != nil {
		return 0, nil, "", err
	}
	if len(rows) == 0 {
		return 0, nil, "", nil
	}
	sum := 0
	items := make([]DENUECountItem, 0, len(rows))
	for _, r := range rows {
		n, err := parseFlexibleInt(r.Total)
		if err != nil {
			return 0, nil, "", err
		}
		sum += n
		ae := truncateText(cleanWhitespace(sanitizeUntrustedText(string(r.AE), false)), denueMaxFieldRunes)
		ag := truncateText(cleanWhitespace(sanitizeUntrustedText(string(r.AG), false)), denueMaxFieldRunes)
		items = append(items, DENUECountItem{
			Actividad:      ae,
			AreaGeografica: ag,
			Total:          n,
		})
	}
	if len(items) == 1 && items[0].Actividad == "" && items[0].AreaGeografica == "" {
		return sum, nil, "", nil
	}
	return sum, items, "", nil
}
