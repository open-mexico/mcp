package tools

import (
	"fmt"
	"strings"
	"time"

	"github.com/open-mexico/mcp-mexico/internal/format"
)

const (
	// DefaultFederatedTimeout is the default deadline for federated multi-portal open-data operations.
	DefaultFederatedTimeout     = 8 * time.Second
	defaultFederatedConcurrency = 16
	defaultHealthPath           = "/api/3/action/status_show"
	defaultDKAN2HealthPath      = "/api/1/search?page=1&page-size=1"
	defaultDKAN1HealthPath      = "/api/3/action/package_list"
	defaultGeoNode2HealthPath   = "/api/v2/datasets/?page=1&page_size=1"
	defaultGeoNode1HealthPath   = "/api/layers/?limit=1"
	defaultArcGISHubHealthPath  = "/api/search/v1/collections/dataset"
	defaultArcGISRESTHealthPath = "/arcgis/rest/services?f=pjson"
	defaultWFSHealthPath        = "/geoserver/ows?service=WFS&version=1.0.0&request=GetCapabilities"
	defaultTesseractHealthPath  = "/"
	defaultPueblaSEIHealthPath  = "/api/v1/municipios"
	defaultPueblaSPEDHealthPath = "/api/v1/indicadores?per_page=1&page=1"
	maxPortalIDRunes            = 64

	// PlatformCKAN identifies a standard CKAN v3 open-data portal.
	PlatformCKAN = "ckan"
	// PlatformDKAN2 identifies a DKAN 2.x (API v1) open-data portal.
	PlatformDKAN2 = "dkan2"
	// PlatformDKAN1 identifies a legacy DKAN 1.x (Drupal 7) open-data portal.
	PlatformDKAN1 = "dkan1"
	// PlatformGeoNode2 identifies a GeoNode 4.x (REST API v2) geospatial open-data portal.
	PlatformGeoNode2 = "geonode2"
	// PlatformGeoNode1 identifies a GeoNode 2.x/3.x (Tastypie API v1) geospatial open-data portal.
	PlatformGeoNode1 = "geonode1"
	// PlatformArcGISHub identifies an ArcGIS Hub open-data portal (DCAT-US 1.1 + Hub Download API v1).
	PlatformArcGISHub = "arcgishub"
	// PlatformArcGISREST identifies an ArcGIS Server REST Services Directory geospatial catalog.
	PlatformArcGISREST = "arcgis_rest"
	// PlatformOGCWFS identifies a standalone OGC Web Feature Service (GeoServer WFS) geospatial catalog.
	PlatformOGCWFS = "wfs"
	// PlatformTesseract identifies a Tesseract OLAP multidimensional statistical API (e.g. Data México).
	PlatformTesseract = "tesseract"
	// PlatformPueblaSEI identifies the CEIGEP / SEI Puebla municipal open-data REST API (OpenAPI 3.0.3).
	PlatformPueblaSEI = "puebla_sei"
	// PlatformPueblaSPED identifies the SPED Puebla state development indicators REST API.
	PlatformPueblaSPED = "puebla_sped"
)

// CKANPortal describes a verified Mexican open-data portal (CKAN v3, DKAN, or GeoNode).
type CKANPortal struct {
	ID          string `json:"id"`
	Nombre      string `json:"nombre"`
	Plataforma  string `json:"plataforma,omitempty"`
	Ambito      string `json:"ambito"`
	Entidad     string `json:"entidad"`
	BaseURL     string `json:"url"`
	Descripcion string `json:"descripcion"`
	HealthPath  string `json:"-"`
}

func (p CKANPortal) platform() string {
	switch strings.ToLower(strings.TrimSpace(p.Plataforma)) {
	case PlatformDKAN2:
		return PlatformDKAN2
	case PlatformDKAN1:
		return PlatformDKAN1
	case PlatformGeoNode2:
		return PlatformGeoNode2
	case PlatformGeoNode1:
		return PlatformGeoNode1
	case PlatformArcGISHub:
		return PlatformArcGISHub
	case PlatformArcGISREST:
		return PlatformArcGISREST
	case PlatformOGCWFS:
		return PlatformOGCWFS
	case PlatformTesseract:
		return PlatformTesseract
	case PlatformPueblaSEI:
		return PlatformPueblaSEI
	case PlatformPueblaSPED:
		return PlatformPueblaSPED
	default:
		return PlatformCKAN
	}
}

func (p CKANPortal) healthEndpoint() string {
	if trimmed := strings.TrimSpace(p.HealthPath); trimmed != "" {
		return trimmed
	}
	switch p.platform() {
	case PlatformDKAN2:
		return defaultDKAN2HealthPath
	case PlatformDKAN1:
		return defaultDKAN1HealthPath
	case PlatformGeoNode2:
		return defaultGeoNode2HealthPath
	case PlatformGeoNode1:
		return defaultGeoNode1HealthPath
	case PlatformArcGISHub:
		return defaultArcGISHubHealthPath
	case PlatformArcGISREST:
		return defaultArcGISRESTHealthPath
	case PlatformOGCWFS:
		return defaultWFSHealthPath
	case PlatformTesseract:
		return defaultTesseractHealthPath
	case PlatformPueblaSEI:
		return defaultPueblaSEIHealthPath
	case PlatformPueblaSPED:
		return defaultPueblaSPEDHealthPath
	default:
		return defaultHealthPath
	}
}

var defaultPortalsCatalog = []CKANPortal{
	{
		ID:          "datamx",
		Nombre:      "Datamx.io",
		Plataforma:  PlatformCKAN,
		Ambito:      "nacional",
		Entidad:     "Nacional",
		BaseURL:     "https://datamx.io",
		Descripcion: "Portal abierto comunitario de datos públicos de México.",
	},
	{
		ID:          "datos_gob_mx",
		Nombre:      "datos.gob.mx — Plataforma Nacional de Datos Abiertos (ATDT)",
		Plataforma:  PlatformCKAN,
		Ambito:      "federal",
		Entidad:     "Nacional",
		BaseURL:     "https://www.datos.gob.mx",
		Descripcion: "Catálogo federal oficial de datos abiertos del Gobierno de México operado por la ATDT (CKAN v3 + DataStore).",
	},
	{
		ID:          "imss",
		Nombre:      "IMSS — Portal de Datos Abiertos",
		Plataforma:  PlatformCKAN,
		Ambito:      "federal",
		Entidad:     "Nacional",
		BaseURL:     "https://datos.imss.gob.mx",
		Descripcion: "Datos abiertos del Instituto Mexicano del Seguro Social (salud, afiliación y seguridad social).",
	},
	{
		ID:          "cdmx",
		Nombre:      "Portal de Datos Abiertos CDMX",
		Plataforma:  PlatformCKAN,
		Ambito:      "estatal",
		Entidad:     "Ciudad de México",
		BaseURL:     "https://datos.cdmx.gob.mx",
		Descripcion: "Catálogo oficial de datos abiertos del Gobierno de la Ciudad de México.",
	},
	{
		ID:          "ciudadanos_cdmx",
		Nombre:      "Datos Ciudadanos CDMX",
		Plataforma:  PlatformCKAN,
		Ambito:      "estatal",
		Entidad:     "Ciudad de México",
		BaseURL:     "https://datos.ciudadanos.cdmx.gob.mx",
		Descripcion: "Portal de datos abiertos ciudadanos de la Ciudad de México.",
	},
	{
		ID:          "infocdmx",
		Nombre:      "INFO CDMX — Datos Abiertos de Transparencia",
		Plataforma:  PlatformCKAN,
		Ambito:      "estatal",
		Entidad:     "Ciudad de México",
		BaseURL:     "https://datosabiertos.infocdmx.org.mx",
		Descripcion: "Portal de datos abiertos de transparencia y acceso a la información de la CDMX (INFO CDMX).",
	},
	{
		ID:          "coahuila",
		Nombre:      "Datos Abiertos Coahuila (SEFIR)",
		Plataforma:  PlatformCKAN,
		Ambito:      "estatal",
		Entidad:     "Coahuila",
		BaseURL:     "https://datosabiertos.sefircoahuila.gob.mx",
		Descripcion: "Portal de datos abiertos de la Secretaría de Finanzas del Estado de Coahuila.",
	},
	{
		ID:          "jalisco",
		Nombre:      "IIEG Jalisco — Plataforma de Datos Abiertos",
		Plataforma:  PlatformCKAN,
		Ambito:      "estatal",
		Entidad:     "Jalisco",
		BaseURL:     "https://iieg.jalisco.gob.mx/datos-abiertos",
		Descripcion: "Instituto de Información Estadística y Geográfica de Jalisco.",
	},
	{
		ID:          "nl",
		Nombre:      "Catálogo de Datos Abiertos de Nuevo León",
		Plataforma:  PlatformCKAN,
		Ambito:      "estatal",
		Entidad:     "Nuevo León",
		BaseURL:     "https://catalogodatos.nl.gob.mx",
		Descripcion: "Catálogo oficial de datos abiertos del Gobierno del Estado de Nuevo León.",
	},
	{
		ID:          "qroo",
		Nombre:      "Datos Abiertos Quintana Roo",
		Plataforma:  PlatformCKAN,
		Ambito:      "estatal",
		Entidad:     "Quintana Roo",
		BaseURL:     "http://datos.qroo.gob.mx",
		Descripcion: "Portal de datos abiertos del Gobierno del Estado de Quintana Roo (HTTP).",
	},
	{
		ID:          "slp",
		Nombre:      "Datos Abiertos San Luis Potosí",
		Plataforma:  PlatformCKAN,
		Ambito:      "estatal",
		Entidad:     "San Luis Potosí",
		BaseURL:     "https://datos.slp.gob.mx",
		Descripcion: "Portal oficial de datos abiertos del Gobierno del Estado de San Luis Potosí.",
	},
	{
		ID:          "sonora",
		Nombre:      "Datos Abiertos Sonora",
		Plataforma:  PlatformCKAN,
		Ambito:      "estatal",
		Entidad:     "Sonora",
		BaseURL:     "https://datos.sonora.gob.mx",
		Descripcion: "Portal oficial de datos abiertos del Gobierno del Estado de Sonora.",
		HealthPath:  "/api/3/action/package_search?rows=0",
	},
	{
		ID:          "veracruz_mun",
		Nombre:      "Datos Abiertos Municipio de Veracruz",
		Plataforma:  PlatformCKAN,
		Ambito:      "municipal",
		Entidad:     "Veracruz (Municipio)",
		BaseURL:     "https://datos.veracruzmunicipio.gob.mx",
		Descripcion: "Portal de datos abiertos del H. Ayuntamiento de Veracruz.",
	},
	{
		ID:          "xalapa",
		Nombre:      "Datos Abiertos Ayuntamiento de Xalapa",
		Plataforma:  PlatformCKAN,
		Ambito:      "municipal",
		Entidad:     "Xalapa, Veracruz",
		BaseURL:     "https://datosabiertos.xalapa.gob.mx",
		Descripcion: "Portal de datos abiertos del H. Ayuntamiento de Xalapa.",
	},
	{
		ID:          "observatoriogeo",
		Nombre:      "Repositorio del Observatorio Metropolitano CentroGeo",
		Plataforma:  PlatformCKAN,
		Ambito:      "academico",
		Entidad:     "Nacional (CentroGeo)",
		BaseURL:     "https://repositorio.observatoriogeo.mx",
		Descripcion: "Repositorio geoespacial y metropolitano del CentroGeo.",
	},
	{
		ID:          "unison",
		Nombre:      "Observatorio Tecnológico Mar de Cortés (UNISON)",
		Plataforma:  PlatformCKAN,
		Ambito:      "academico",
		Entidad:     "Sonora (UNISON)",
		BaseURL:     "https://ot-fmc.unison.mx",
		Descripcion: "Portal de datos abiertos del Observatorio Tecnológico de la Universidad de Sonora.",
	},
	{
		ID:          "puebla",
		Nombre:      "Datos Abiertos Puebla",
		Plataforma:  PlatformDKAN2,
		Ambito:      "estatal",
		Entidad:     "Puebla",
		BaseURL:     "https://datosabiertos.puebla.gob.mx",
		Descripcion: "Portal oficial de datos abiertos del Gobierno del Estado de Puebla (DKAN 2).",
	},
	{
		ID:          "puebla_capital",
		Nombre:      "Datos Abiertos Puebla Capital",
		Plataforma:  PlatformDKAN2,
		Ambito:      "municipal",
		Entidad:     "Puebla, Puebla",
		BaseURL:     "https://datos.pueblacapital.gob.mx",
		Descripcion: "Portal oficial de datos abiertos del H. Ayuntamiento de Puebla (DKAN 2).",
	},
	{
		ID:          "zapopan",
		Nombre:      "Datos Abiertos Zapopan",
		Plataforma:  PlatformDKAN1,
		Ambito:      "municipal",
		Entidad:     "Zapopan, Jalisco",
		BaseURL:     "https://datos.zapopan.gob.mx",
		Descripcion: "Portal oficial de datos abiertos del Municipio de Zapopan, Jalisco (DKAN 1).",
	},
	{
		ID:          "sedatu",
		Nombre:      "IDE SEDATU — Infraestructura de Datos Espaciales",
		Plataforma:  PlatformGeoNode2,
		Ambito:      "federal",
		Entidad:     "Nacional",
		BaseURL:     "https://ide.sedatu.gob.mx",
		Descripcion: "Infraestructura de Datos Espaciales de la Secretaría de Desarrollo Agrario, Territorial y Urbano (GeoNode v2).",
	},
	{
		ID:          "sieg_cdmx",
		Nombre:      "SIEG CDMX — Sistema de Información Estadística y Geográfica",
		Plataforma:  PlatformGeoNode1,
		Ambito:      "estatal",
		Entidad:     "Ciudad de México",
		BaseURL:     "https://sieg.cdmx.gob.mx",
		Descripcion: "Sistema de Información Estadística y Geográfica de la Ciudad de México (GeoNode v1).",
	},
	{
		ID:          "monterrey_ide",
		Nombre:      "ADMIDE Monterrey — Infraestructura de Datos Espaciales",
		Plataforma:  PlatformGeoNode2,
		Ambito:      "municipal",
		Entidad:     "Monterrey, Nuevo León",
		BaseURL:     "https://admide.monterrey.gob.mx",
		Descripcion: "Infraestructura de Datos Espaciales del Municipio de Monterrey, Nuevo León (GeoNode v2 + GeoServer WFS).",
	},
	{
		ID:          "ciga_unam",
		Nombre:      "CIGA UNAM — Geoportal Epidemiológico y Territorial",
		Plataforma:  PlatformArcGISHub,
		Ambito:      "academico",
		Entidad:     "Nacional (UNAM)",
		BaseURL:     "https://ciga-coronavirus-mexico-ciga-unam.hub.arcgis.com",
		Descripcion: "Geoportal académico del Centro de Investigaciones en Geografía Ambiental de la UNAM (ArcGIS Hub DCAT-US).",
	},
	{
		ID:          "sgirpc_cdmx",
		Nombre:      "SGIRPC CDMX — Atlas de Riesgos de la Ciudad de México",
		Plataforma:  PlatformArcGISREST,
		Ambito:      "estatal",
		Entidad:     "Ciudad de México",
		BaseURL:     "https://serviciosatlas.sgirpc.cdmx.gob.mx",
		Descripcion: "Capas geoespaciales y tablas del Atlas de Riesgos de la CDMX (peligros sísmicos, hidrometeorológicos, geológicos, infraestructura crítica y vulnerabilidad) vía ArcGIS REST.",
	},
	{
		ID:          "gema",
		Nombre:      "GEMA — Geoportal Socioambiental (SECIHTI / CONAHCYT)",
		Plataforma:  PlatformOGCWFS,
		Ambito:      "federal",
		Entidad:     "Nacional",
		BaseURL:     "https://gema.conahcyt.mx",
		Descripcion: "Repositorio federal de capas geoespaciales socioambientales, hídricas, energéticas y de salud (GeoServer OGC WFS).",
	},
	{
		ID:          "datamexico",
		Nombre:      "Data México — Secretaría de Economía",
		Plataforma:  PlatformTesseract,
		Ambito:      "federal",
		Entidad:     "Nacional",
		BaseURL:     "https://www.economia.gob.mx/apidatamexico/tesseract",
		Descripcion: "Plataforma analítica federal de comercio exterior, inversión extranjera, empleo, censos económicos y complejidad (Tesseract OLAP).",
	},
	{
		ID:          "sei_puebla",
		Nombre:      "SEI Puebla — Sistema Estatal de Información (Fichas Municipales)",
		Plataforma:  PlatformPueblaSEI,
		Ambito:      "estatal",
		Entidad:     "Puebla",
		BaseURL:     "https://sei.puebla.gob.mx/fichas",
		Descripcion: "API pública OpenAPI y catálogos estadísticos municipales y regionales del CEIGEP Puebla.",
	},
	{
		ID:          "sped_puebla",
		Nombre:      "SPED Puebla — Indicadores de Planeación y Evaluación del Desarrollo",
		Plataforma:  PlatformPueblaSPED,
		Ambito:      "estatal",
		Entidad:     "Puebla",
		BaseURL:     "https://sped.puebla.gob.mx",
		Descripcion: "API pública de indicadores estratégicos y series anuales del Plan Estatal de Desarrollo del Estado de Puebla.",
	},
}

// DefaultPortals returns a defensive copy of the 28 verified Mexican open-data sources
// (16 CKAN v3 + 3 DKAN + 3 GeoNode + 1 ArcGIS Hub + 1 ArcGIS REST + 1 OGC WFS + 1 Tesseract OLAP + 2 Puebla REST APIs).
func DefaultPortals() []CKANPortal {
	out := make([]CKANPortal, len(defaultPortalsCatalog))
	copy(out, defaultPortalsCatalog)
	return out
}

// ValidPortalIDs returns the ordered list of IDs from portals (or DefaultPortals when empty).
func ValidPortalIDs(portals []CKANPortal) []string {
	if len(portals) == 0 {
		portals = defaultPortalsCatalog
	}
	ids := make([]string, len(portals))
	for i, p := range portals {
		ids[i] = p.ID
	}
	return ids
}

// FilterPortals selects portals matching ids case-insensitively, deduplicating while preserving caller order.
func FilterPortals(portals []CKANPortal, ids []string) ([]CKANPortal, error) {
	byID := make(map[string]CKANPortal, len(portals))
	for _, p := range portals {
		byID[strings.ToLower(strings.TrimSpace(p.ID))] = p
	}

	validList := strings.Join(ValidPortalIDs(portals), ", ")
	seen := make(map[string]struct{}, len(ids))
	out := make([]CKANPortal, 0, len(ids))
	for _, raw := range ids {
		id := strings.ToLower(strings.TrimSpace(raw))
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		portal, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("portal desconocido %q; valores válidos: %s", raw, validList)
		}
		seen[id] = struct{}{}
		out = append(out, portal)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("debe especificarse al menos un portal válido")
	}
	return out, nil
}

// OverridePortalURL returns a cloned slice with the BaseURL of id replaced when baseURL is non-empty.
func OverridePortalURL(portals []CKANPortal, id, baseURL string) []CKANPortal {
	out := make([]CKANPortal, len(portals))
	copy(out, portals)

	cleaned := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if cleaned == "" {
		return out
	}
	target := strings.ToLower(strings.TrimSpace(id))
	for i := range out {
		if strings.ToLower(strings.TrimSpace(out[i].ID)) == target {
			out[i].BaseURL = cleaned
		}
	}
	return out
}

// ListPortalsInput defines parameters for listar_portales.
type ListPortalsInput struct {
	Formato string `json:"formato,omitempty" jsonschema:"Formato de salida: toon (compacto, por defecto), json o markdown."`
}

// ListPortalsOutput lists all active CKAN v3 portals configured in the server.
type ListPortalsOutput struct {
	Total    int          `json:"total"`
	Portales []CKANPortal `json:"portales"`
}

func renderPortalsOutput(out ListPortalsOutput, outFmt format.Format) (string, error) {
	switch outFmt {
	case format.FormatJSON:
		return format.MarshalJSON(out)
	case format.FormatMarkdown:
		var b strings.Builder
		fmt.Fprintf(&b, "## Portales de datos abiertos disponibles (%d)\n\n", out.Total)
		if len(out.Portales) == 0 {
			b.WriteString("No hay portales configurados.\n")
			return strings.TrimSpace(b.String()), nil
		}
		headers := []string{"ID", "Nombre", "Plataforma", "Ámbito", "Entidad", "URL", "Descripción"}
		rows := make([][]string, 0, len(out.Portales))
		for _, p := range out.Portales {
			rows = append(rows, []string{p.ID, p.Nombre, p.platform(), p.Ambito, p.Entidad, p.BaseURL, p.Descripcion})
		}
		format.WriteMarkdownTable(&b, headers, rows)
		return strings.TrimSpace(b.String()), nil
	default: // format.FormatTOON
		var w format.TOONWriter
		w.WriteInt("total", out.Total)
		headers := []string{"id", "nombre", "plataforma", "ambito", "entidad", "url", "descripcion"}
		rows := make([][]string, 0, len(out.Portales))
		for _, p := range out.Portales {
			rows = append(rows, []string{p.ID, p.Nombre, p.platform(), p.Ambito, p.Entidad, p.BaseURL, p.Descripcion})
		}
		w.WriteTable("portales", headers, rows)
		return w.String(), nil
	}
}
