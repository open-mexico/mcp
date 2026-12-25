package server

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

//go:embed web/landing.gohtml web/landing.css web/theme.js web/gtm-init.js web/landing.js web/favicon.svg web/open-mexico-logo.png web/open-mexico-og.jpeg
var webAssets embed.FS

const (
	defaultFallbackBaseURL = "http://localhost:8080"
	gtmContainerID         = "GTM-TX6GVNBJ"
	authorName             = "Arturo Ortega"
	authorHandle           = "@macarthuror"
	authorGitHubURL        = "https://github.com/macarthuror"
	orgName                = "Open México"
	orgGitHubURL           = "https://github.com/open-mexico"
	repoGitHubURL          = "https://github.com/open-mexico/mcp"
	suggestSourceFormURL   = "https://forms.gle/hAfqmJLd1e8nS1f49"
)

type landingFAQ struct {
	Question string
	Answer   string
}

type portalGroup struct {
	Title   string
	Portals []PortalSummary
}

type landingViewData struct {
	BaseURL                 string
	IsHTTPS                 bool
	MCPEndpoint             string
	Version                 string
	PortalCount             int
	OfficialAPICount        int
	TotalSourceCount        int
	ToolCount               int
	CKANCount               int
	DKANCount               int
	GeoNodeCount            int
	OtherAPICount           int
	INEGIDENUEEnabled       bool
	INEGIIndicadoresEnabled bool
	INEGISakbeEnabled       bool
	BanxicoSIEEnabled       bool
	Portals                 []PortalSummary
	PortalGroups            []portalGroup
	OfficialAPIs            []PortalSummary
	FAQs                    []landingFAQ
	JSONLD                  template.JS
	CSSHash                 string
	ThemeHash               string
	GTMInitHash             string
	AssetHash               string
	FaviconHash             string
	LogoHash                string
	OGImageHash             string
}

type sitemapURLSet struct {
	XMLName xml.Name     `xml:"urlset"`
	Xmlns   string       `xml:"xmlns,attr"`
	URLs    []sitemapURL `xml:"url"`
}

type sitemapURL struct {
	Loc        string `xml:"loc"`
	ChangeFreq string `xml:"changefreq,omitempty"`
	Priority   string `xml:"priority,omitempty"`
}

type precompressedPayload struct {
	raw []byte
	gz  []byte
}

type cachedLandingAssets struct {
	html    precompressedPayload
	llmsTxt precompressedPayload
	robots  precompressedPayload
	sitemap precompressedPayload
}

var (
	landingTmpl    *template.Template
	landingCSS     []byte
	landingCSSGzip []byte
	landingCSSHash string
	themeJS        []byte
	themeJSGzip    []byte
	themeJSHash    string
	gtmInitJS      []byte
	gtmInitJSGzip  []byte
	gtmInitJSHash  string
	landingJS      []byte
	landingJSGzip  []byte
	landingJSHash  string
	faviconSVG     []byte
	faviconSVGGzip []byte
	faviconHash    string
	logoPNG        []byte
	logoHash       string
	ogImageJPEG    []byte
	ogImageHash    string
	landingCSP     string
)

func validateLandingTemplateSource(htmlSrc string) (*template.Template, error) {
	if strings.Contains(htmlSrc, "{ {") || strings.Contains(htmlSrc, "} }") {
		return nil, fmt.Errorf("landing.gohtml contains formatter-corrupted template delimiters ('{ {' or '} }')")
	}
	if strings.Contains(htmlSrc, ` style="`) {
		return nil, fmt.Errorf("landing.gohtml must not contain inline style attributes under strict CSP")
	}
	if strings.Contains(strings.ToLower(htmlSrc), "<style") {
		return nil, fmt.Errorf("landing.gohtml must load external /styles.css instead of inline <style> blocks")
	}
	tmpl, err := template.New("landing").Parse(htmlSrc)
	if err != nil {
		return nil, fmt.Errorf("parse landing.gohtml: %w", err)
	}
	var smokeBuf bytes.Buffer
	err = tmpl.Execute(&smokeBuf, landingViewData{
		BaseURL:          defaultFallbackBaseURL,
		MCPEndpoint:      defaultFallbackBaseURL + "/mcp",
		Version:          "init-check",
		PortalCount:      defaultCatalogPortalCount,
		TotalSourceCount: defaultCatalogPortalCount,
		ToolCount:        7,
		CSSHash:          "000000000000",
		ThemeHash:        "000000000000",
		GTMInitHash:      "000000000000",
		AssetHash:        "000000000000",
		FaviconHash:      "000000000000",
		LogoHash:         "000000000000",
		OGImageHash:      "000000000000",
		JSONLD:           template.JS(`{"@context":"https://schema.org"}`),
	})
	if err != nil {
		return nil, fmt.Errorf("smoke-render landing.gohtml: %w", err)
	}
	rendered := smokeBuf.String()
	for _, required := range []string{
		`href="/styles.css?v=000000000000"`,
		`src="/theme.js?v=000000000000"`,
		`src="/gtm-init.js?v=000000000000"`,
		`src="https://www.googletagmanager.com/gtm.js?id=` + gtmContainerID + `"`,
		`src="/app.js?v=000000000000"`,
	} {
		if !strings.Contains(rendered, required) {
			return nil, fmt.Errorf("landing.gohtml rendered output missing required asset %s", required)
		}
	}
	return tmpl, nil
}

func init() {
	htmlBytes, err := webAssets.ReadFile("web/landing.gohtml")
	if err != nil {
		panic(fmt.Errorf("read embedded landing.gohtml: %w", err))
	}
	cssBytes, err := webAssets.ReadFile("web/landing.css")
	if err != nil {
		panic(fmt.Errorf("read embedded landing.css: %w", err))
	}
	themeBytes, err := webAssets.ReadFile("web/theme.js")
	if err != nil {
		panic(fmt.Errorf("read embedded theme.js: %w", err))
	}
	gtmInitBytes, err := webAssets.ReadFile("web/gtm-init.js")
	if err != nil {
		panic(fmt.Errorf("read embedded gtm-init.js: %w", err))
	}
	jsBytes, err := webAssets.ReadFile("web/landing.js")
	if err != nil {
		panic(fmt.Errorf("read embedded landing.js: %w", err))
	}
	iconBytes, err := webAssets.ReadFile("web/favicon.svg")
	if err != nil {
		panic(fmt.Errorf("read embedded favicon.svg: %w", err))
	}
	logoBytes, err := webAssets.ReadFile("web/open-mexico-logo.png")
	if err != nil {
		panic(fmt.Errorf("read embedded open-mexico-logo.png: %w", err))
	}
	ogBytes, err := webAssets.ReadFile("web/open-mexico-og.jpeg")
	if err != nil {
		panic(fmt.Errorf("read embedded open-mexico-og.jpeg: %w", err))
	}

	tmpl, err := validateLandingTemplateSource(string(htmlBytes))
	if err != nil {
		panic(err)
	}
	landingTmpl = tmpl
	landingCSS = cssBytes
	themeJS = themeBytes
	gtmInitJS = gtmInitBytes
	landingJS = jsBytes
	faviconSVG = iconBytes
	logoPNG = logoBytes
	ogImageJPEG = ogBytes

	// Strict zero-inline CSP: all first-party executable scripts and stylesheets are served
	// from 'self' (plus official Google Tag Manager / Google Analytics 4 origins on GET / only),
	// keeping the page free of 'unsafe-inline', 'unsafe-eval', and fragile inline SHA-256 hashes.
	landingCSP = "default-src 'none'; " +
		"style-src 'self'; " +
		"script-src 'self' https://www.googletagmanager.com https://*.googletagmanager.com; " +
		"img-src 'self' data: https://www.googletagmanager.com https://*.googletagmanager.com https://www.google-analytics.com https://*.google-analytics.com; " +
		"connect-src 'self' https://www.googletagmanager.com https://*.googletagmanager.com https://www.google-analytics.com https://*.google-analytics.com https://analytics.google.com https://*.analytics.google.com; " +
		"font-src 'none'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

	cssDigest := sha256.Sum256(cssBytes)
	landingCSSHash = hex.EncodeToString(cssDigest[:6])
	landingCSSGzip = mustGzip(cssBytes)

	themeDigest := sha256.Sum256(themeBytes)
	themeJSHash = hex.EncodeToString(themeDigest[:6])
	themeJSGzip = mustGzip(themeBytes)

	gtmInitDigest := sha256.Sum256(gtmInitBytes)
	gtmInitJSHash = hex.EncodeToString(gtmInitDigest[:6])
	gtmInitJSGzip = mustGzip(gtmInitBytes)

	jsDigest := sha256.Sum256(jsBytes)
	landingJSHash = hex.EncodeToString(jsDigest[:6])
	landingJSGzip = mustGzip(jsBytes)

	iconDigest := sha256.Sum256(iconBytes)
	faviconHash = hex.EncodeToString(iconDigest[:6])
	faviconSVGGzip = mustGzip(iconBytes)

	logoDigest := sha256.Sum256(logoBytes)
	logoHash = hex.EncodeToString(logoDigest[:6])

	ogDigest := sha256.Sum256(ogBytes)
	ogImageHash = hex.EncodeToString(ogDigest[:6])
}

func mustGzip(data []byte) []byte {
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		panic(fmt.Errorf("init gzip writer: %w", err))
	}
	if _, err := gz.Write(data); err != nil {
		panic(fmt.Errorf("gzip write: %w", err))
	}
	if err := gz.Close(); err != nil {
		panic(fmt.Errorf("gzip close: %w", err))
	}
	return buf.Bytes()
}

func (s *Server) activeToolCount() int {
	count := 7
	if s.inegiDENUEEnabled {
		count += 4
	}
	if s.inegiIndicadoresEnabled {
		count += 3
	}
	if s.banxicoSIEEnabled {
		count += 4
	}
	if s.inegiSakbeEnabled {
		count += 5
	}
	return count
}

func (s *Server) landingFAQs(mcpEndpoint string, officialAPICount int) []landingFAQ {
	n := len(s.portals)
	if n == 0 && officialAPICount == 0 {
		return defaultLandingFAQs(mcpEndpoint, "las fuentes oficiales integradas", officialAPICount > 0)
	}
	if officialAPICount > 0 {
		label := fmt.Sprintf("%d fuentes oficiales (%d portales abiertos y %d APIs especializadas)", n+officialAPICount, n, officialAPICount)
		return defaultLandingFAQs(mcpEndpoint, label, true)
	}
	return defaultLandingFAQs(mcpEndpoint, strconv.Itoa(n)+" fuentes públicas verificadas", false)
}

func defaultLandingFAQs(mcpEndpoint, portalLabel string, hasOfficialAPIs bool) []landingFAQ {
	topics := "salud, comercio exterior, empleo, movilidad, transporte, medio ambiente, cartografía, presupuesto, transparencia y más"
	if hasOfficialAPIs {
		topics = "economía, tipo de cambio, tasas e inflación (Banxico e INEGI), negocios y establecimientos (DENUE), rutas carreteras y casetas (Sakbé), comercio exterior, salud, movilidad, territorio, presupuesto y más"
	}
	return []landingFAQ{
		{
			Question: "¿Es gratis y necesito crear una cuenta?",
			Answer:   "Sí, es completamente gratis, de código abierto y de solo lectura. No necesitas registrarte ni configurar llaves en tu asistente para conectarte al servidor público.",
		},
		{
			Question: "¿Cómo conecto mcp-mexico en Claude o ChatGPT?",
			Answer:   "Copia el enlace " + mcpEndpoint + ", abre la configuración de conectores o aplicaciones en tu asistente, agrega un conector personalizado y pégalo. En la sección Conéctalo a tu IA tienes los pasos exactos.",
		},
		{
			Question: "¿Qué tipo de información puedo consultar?",
			Answer:   "Puedes explorar datos oficiales sobre " + topics + ", conectados a través de " + portalLabel + " de México.",
		},
		{
			Question: "¿Los datos son oficiales y están actualizados?",
			Answer:   "Sí. La herramienta consulta directamente cada portal o API gubernamental, autónoma o académica en tiempo real; cada institución conserva la autoría y licencia original de sus datos.",
		},
		{
			Question: "¿Se agregarán más instituciones y estados de México?",
			Answer:   "Sí. mcp-mexico es una iniciativa viva de Open México que suma progresivamente nuevos portales públicos y APIs oficiales para que puedas consultar todo desde un solo lugar sin volver a configurar tu asistente. También puedes proponer nuevas páginas o portales desde el botón Sugerir fuente de datos.",
		},
	}
}

func (s *Server) groupedPortals() []portalGroup {
	var national, state, municipal, academic, other []PortalSummary
	for _, p := range s.portals {
		switch strings.ToLower(strings.TrimSpace(p.Scope)) {
		case "nacional", "federal":
			national = append(national, p)
		case "estatal":
			state = append(state, p)
		case "municipal":
			municipal = append(municipal, p)
		case "academico", "académico":
			academic = append(academic, p)
		default:
			other = append(other, p)
		}
	}
	candidates := []portalGroup{
		{Title: "Nacional y federal", Portals: national},
		{Title: "Gobiernos estatales", Portals: state},
		{Title: "Gobiernos municipales", Portals: municipal},
		{Title: "Instituciones académicas", Portals: academic},
		{Title: "Otras fuentes", Portals: other},
	}
	out := make([]portalGroup, 0, len(candidates))
	for _, g := range candidates {
		if len(g.Portals) > 0 {
			out = append(out, g)
		}
	}
	return out
}

func (s *Server) enabledOfficialAPIs() []PortalSummary {
	var apis []PortalSummary
	if s.banxicoSIEEnabled {
		apis = append(apis, PortalSummary{
			ID:          "banxico_sie",
			Name:        "Banxico SIE — Sistema de Información Económica",
			Platform:    "banxico_sie",
			Scope:       "nacional",
			Entity:      "Banco de México",
			BaseURL:     "https://www.banxico.org.mx/SieAPIRest/service/v1/",
			Description: "Tipo de cambio FIX, Tasa objetivo, TIIE, CETES, inflación, UDIS, remesas y reservas.",
		})
	}
	if s.inegiIndicadoresEnabled {
		apis = append(apis, PortalSummary{
			ID:          "inegi_indicadores",
			Name:        "INEGI Indicadores v2.0 — Bancos BISE y BIE",
			Platform:    "inegi_indicadores",
			Scope:       "nacional",
			Entity:      "INEGI",
			BaseURL:     "https://www.inegi.org.mx/servicios/api_indicadores.html",
			Description: "PIB, IGAE, población, inflación INPC, empleo ENOE, vivienda, educación y seguridad.",
		})
	}
	if s.inegiDENUEEnabled {
		apis = append(apis, PortalSummary{
			ID:          "inegi_denue",
			Name:        "INEGI DENUE — Directorio Nacional de Unidades Económicas",
			Platform:    "inegi_denue",
			Scope:       "nacional",
			Entity:      "INEGI",
			BaseURL:     "https://www.inegi.org.mx/servicios/api_denue.html",
			Description: "Búsqueda y conteo de negocios y establecimientos por radio, clave SCIAN y geografía.",
		})
	}
	if s.inegiSakbeEnabled {
		apis = append(apis, PortalSummary{
			ID:          "inegi_sakbe",
			Name:        "INEGI Sakbé v3.1 — Ruteo y Red Nacional de Caminos",
			Platform:    "inegi_sakbe",
			Scope:       "nacional",
			Entity:      "INEGI",
			BaseURL:     "https://www.inegi.org.mx/servicios/api_sakbe.html",
			Description: "Rutas carreteras óptimas, de cuota o libres, tarifas de casetas y gasto de combustible.",
		})
	}
	return apis
}

func (s *Server) portalPlatformCounts() (total, ckan, dkan, geonode, otherAPI int) {
	total = len(s.portals)
	for _, p := range s.portals {
		switch strings.ToLower(strings.TrimSpace(p.Platform)) {
		case "", "ckan":
			ckan++
		case "dkan1", "dkan2":
			dkan++
		case "geonode1", "geonode2":
			geonode++
		default:
			otherAPI++
		}
	}
	return total, ckan, dkan, geonode, otherAPI
}

func (s *Server) resolvePublicBaseURL(r *http.Request) string {
	if s.publicURL != "" {
		return s.publicURL
	}
	host := sanitizeRequestHost(r.Host)
	if host == "" {
		return defaultFallbackBaseURL
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	} else if s.ips.isTrustedPeer(r) {
		xfp := strings.TrimSpace(strings.Join(r.Header.Values("X-Forwarded-Proto"), ","))
		if idx := strings.IndexByte(xfp, ','); idx >= 0 {
			xfp = strings.TrimSpace(xfp[:idx])
		}
		if strings.EqualFold(xfp, "https") {
			scheme = "https"
		}
	}
	return scheme + "://" + host
}

func sanitizeRequestHost(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "/\\@ \t\r\n?#") {
		return ""
	}
	host, port := trimmed, ""
	if h, p, err := net.SplitHostPort(trimmed); err == nil {
		host, port = h, p
		portNum, err := strconv.Atoi(port)
		if err != nil || portNum < 1 || portNum > 65535 {
			return ""
		}
	} else if strings.Contains(trimmed, ":") && (!strings.HasPrefix(trimmed, "[") || !strings.HasSuffix(trimmed, "]")) {
		// Reject ambiguous host:badport strings while permitting bracketed IPv6 literals.
		return ""
	}
	if u, err := url.Parse("http://" + trimmed); err != nil || u.Hostname() == "" || u.User != nil {
		return ""
	}
	if port != "" {
		return net.JoinHostPort(host, port)
	}
	return host
}

func buildLandingJSONLD(baseURL, mcpEndpoint, version string, portalCount, officialAPICount, toolCount int, faqs []landingFAQ) template.JS {
	faqEntities := make([]map[string]any, 0, len(faqs))
	for _, f := range faqs {
		faqEntities = append(faqEntities, map[string]any{
			"@type": "Question",
			"name":  f.Question,
			"acceptedAnswer": map[string]any{
				"@type": "Answer",
				"text":  f.Answer,
			},
		})
	}

	authorID := baseURL + "/#author"
	orgID := baseURL + "/#organization"
	siteID := baseURL + "/#website"
	appID := baseURL + "/#software"
	logoURL := baseURL + "/logo.png?v=" + logoHash
	ogImageURL := baseURL + "/og-image.jpeg?v=" + ogImageHash
	logoObj := map[string]any{
		"@type":  "ImageObject",
		"url":    logoURL,
		"width":  180,
		"height": 180,
	}
	imageObj := map[string]any{
		"@type":  "ImageObject",
		"url":    ogImageURL,
		"width":  2400,
		"height": 1260,
	}

	graph := map[string]any{
		"@context": "https://schema.org",
		"@graph": []map[string]any{
			{
				"@type":         "Person",
				"@id":           authorID,
				"name":          authorName,
				"alternateName": authorHandle,
				"url":           authorGitHubURL,
				"sameAs":        []string{authorGitHubURL},
			},
			{
				"@type": "Organization",
				"@id":   orgID,
				"name":  orgName,
				"url":   orgGitHubURL,
				"logo":  logoObj,
				"sameAs": []string{
					orgGitHubURL,
					repoGitHubURL,
					CanonicalPublicURL,
				},
			},
			{
				"@type":       "WebSite",
				"@id":         siteID,
				"url":         baseURL + "/",
				"name":        "mcp-mexico — Open México",
				"inLanguage":  "es-MX",
				"description": "Servidor MCP unificado de datos abiertos de México hecho por Open México.",
				"publisher":   map[string]string{"@id": orgID},
				"author":      map[string]string{"@id": authorID},
			},
			{
				"@type":              "WebPage",
				"@id":                baseURL + "/#webpage",
				"url":                baseURL + "/",
				"name":               "mcp-mexico — Servidor MCP de Datos Abiertos de México",
				"inLanguage":         "es-MX",
				"isPartOf":           map[string]string{"@id": siteID},
				"author":             map[string]string{"@id": authorID},
				"creator":            map[string]string{"@id": authorID},
				"publisher":          map[string]string{"@id": orgID},
				"about":              map[string]string{"@id": appID},
				"primaryImageOfPage": imageObj,
				"image":              imageObj,
				"description":        landingWebPageDescription(portalCount, officialAPICount, toolCount),
			},
			{
				"@type":               "SoftwareApplication",
				"@id":                 appID,
				"name":                "mcp-mexico",
				"applicationCategory": "DeveloperApplication",
				"operatingSystem":     "Cross-platform",
				"softwareVersion":     version,
				"url":                 baseURL + "/",
				"codeRepository":      repoGitHubURL,
				"license":             "https://opensource.org/licenses/MIT",
				"isAccessibleForFree": true,
				"inLanguage":          "es-MX",
				"image":               imageObj,
				"author":              map[string]string{"@id": authorID},
				"publisher":           map[string]string{"@id": orgID},
				"description":         landingSoftwareDescription(portalCount, officialAPICount, toolCount),
				"offers": map[string]any{
					"@type":         "Offer",
					"price":         "0",
					"priceCurrency": "MXN",
				},
			},
			{
				"@type":       "HowTo",
				"name":        "Cómo conectar mcp-mexico en Claude, ChatGPT y otros asistentes",
				"description": "Conecta tu asistente de IA a los datos públicos de México en tres pasos sencillos, sin código ni registro.",
				"inLanguage":  "es-MX",
				"step": []map[string]any{
					{
						"@type": "HowToStep",
						"name":  "Copia el enlace",
						"text":  "Copia el enlace " + mcpEndpoint + ".",
					},
					{
						"@type": "HowToStep",
						"name":  "Pégalo en la configuración de tu IA",
						"text":  "En Claude o ChatGPT abre Configuración → Conectores, agrega un conector personalizado y pega " + mcpEndpoint + ". Para Cursor, VS Code o CLI usa la pestaña Desarrolladores.",
					},
					{
						"@type": "HowToStep",
						"name":  "Empieza a preguntar",
						"text":  "Pregunta en lenguaje natural por datos de salud, movilidad, medio ambiente, presupuesto o cualquier tema público de México.",
					},
				},
			},
			{
				"@type":      "FAQPage",
				"inLanguage": "es-MX",
				"mainEntity": faqEntities,
			},
		},
	}

	b, err := json.Marshal(graph)
	if err != nil {
		return template.JS("{}")
	}
	// Escape "</" so JSON strings can never terminate the enclosing <script> tag.
	safe := strings.ReplaceAll(string(b), "</", `<\/`)
	return template.JS(safe)
}

func landingWebPageDescription(portalCount, officialAPICount, toolCount int) string {
	if officialAPICount > 0 {
		return fmt.Sprintf("Guía de conexión para LLMs y catálogo activo (%d fuentes oficiales: %d portales abiertos + %d APIs especializadas, %d herramientas MCP) de mcp-mexico.", portalCount+officialAPICount, portalCount, officialAPICount, toolCount)
	}
	return fmt.Sprintf("Guía de instalación para LLMs y catálogo activo (%d fuentes públicas oficiales, %d herramientas MCP) de mcp-mexico, servidor MCP de datos abiertos de México.", portalCount, toolCount)
}

func landingSoftwareDescription(portalCount, officialAPICount, toolCount int) string {
	if officialAPICount > 0 {
		return fmt.Sprintf("Servidor Model Context Protocol (MCP) en Go para consultar datos abiertos publicados en México (%d fuentes oficiales: %d portales CKAN v3, DKAN, GeoNode, ArcGIS Hub, OGC WFS, Tesseract OLAP y OpenAPI REST más %d APIs oficiales especializadas de INEGI y Banxico, con %d herramientas MCP en expansión continua).", portalCount+officialAPICount, portalCount, officialAPICount, toolCount)
	}
	return fmt.Sprintf("Servidor Model Context Protocol (MCP) en Go para consultar datos abiertos publicados en México (%d fuentes activas CKAN v3, DKAN, GeoNode, ArcGIS Hub, OGC WFS, Tesseract OLAP y OpenAPI REST con %d herramientas MCP en expansión continua).", portalCount, toolCount)
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		item := strings.TrimSpace(part)
		name := item
		if idx := strings.IndexByte(item, ';'); idx >= 0 {
			name = strings.TrimSpace(item[:idx])
			params := strings.ToLower(item[idx+1:])
			if strings.Contains(params, "q=0") && !strings.Contains(params, "q=0.") {
				continue
			}
		}
		if strings.EqualFold(name, "gzip") || name == "*" {
			return true
		}
	}
	return false
}

func gzipBestSpeed(body []byte) []byte {
	if len(body) <= 256 {
		return nil
	}
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return nil
	}
	if _, err := gz.Write(body); err != nil {
		return nil
	}
	if err := gz.Close(); err != nil {
		return nil
	}
	return buf.Bytes()
}

func newPrecompressedPayload(raw []byte) precompressedPayload {
	return precompressedPayload{
		raw: raw,
		gz:  gzipBestSpeed(raw),
	}
}

func (s *Server) addDynamicHostVary(w http.ResponseWriter) {
	if s.publicURL != "" {
		return
	}
	w.Header().Add("Vary", "Host")
	if len(s.ips.trustedProxies) > 0 {
		w.Header().Add("Vary", "X-Forwarded-Proto")
	}
}

func (s *Server) getOrBuildLandingAssets(baseURL string) (cachedLandingAssets, error) {
	s.landingCacheMu.RLock()
	if cached, ok := s.landingCache[baseURL]; ok {
		s.landingCacheMu.RUnlock()
		return cached, nil
	}
	s.landingCacheMu.RUnlock()

	assets, err := s.renderLandingAssets(baseURL)
	if err != nil {
		return cachedLandingAssets{}, err
	}

	s.landingCacheMu.Lock()
	if s.landingCache == nil {
		s.landingCache = make(map[string]cachedLandingAssets)
	}
	if len(s.landingCache) >= maxLandingCacheEntries {
		clear(s.landingCache)
	}
	s.landingCache[baseURL] = assets
	s.landingCacheMu.Unlock()
	return assets, nil
}

func (s *Server) renderLandingAssets(baseURL string) (cachedLandingAssets, error) {
	mcpEndpoint := baseURL + "/mcp"
	total, ckanCount, dkanCount, geonodeCount, otherAPICount := s.portalPlatformCounts()
	officialAPIs := s.enabledOfficialAPIs()
	officialCount := len(officialAPIs)
	toolCount := s.activeToolCount()
	faqs := s.landingFAQs(mcpEndpoint, officialCount)

	data := landingViewData{
		BaseURL:                 baseURL,
		IsHTTPS:                 strings.HasPrefix(baseURL, "https://"),
		MCPEndpoint:             mcpEndpoint,
		Version:                 s.version,
		PortalCount:             total,
		OfficialAPICount:        officialCount,
		TotalSourceCount:        total + officialCount,
		ToolCount:               toolCount,
		CKANCount:               ckanCount,
		DKANCount:               dkanCount,
		GeoNodeCount:            geonodeCount,
		OtherAPICount:           otherAPICount,
		INEGIDENUEEnabled:       s.inegiDENUEEnabled,
		INEGIIndicadoresEnabled: s.inegiIndicadoresEnabled,
		INEGISakbeEnabled:       s.inegiSakbeEnabled,
		BanxicoSIEEnabled:       s.banxicoSIEEnabled,
		Portals:                 s.portals,
		PortalGroups:            s.groupedPortals(),
		OfficialAPIs:            officialAPIs,
		FAQs:                    faqs,
		JSONLD:                  buildLandingJSONLD(baseURL, mcpEndpoint, s.version, total, officialCount, toolCount, faqs),
		CSSHash:                 landingCSSHash,
		ThemeHash:               themeJSHash,
		GTMInitHash:             gtmInitJSHash,
		AssetHash:               landingJSHash,
		FaviconHash:             faviconHash,
		LogoHash:                logoHash,
		OGImageHash:             ogImageHash,
	}

	var htmlBuf bytes.Buffer
	if err := landingTmpl.Execute(&htmlBuf, data); err != nil {
		return cachedLandingAssets{}, fmt.Errorf("render landing html: %w", err)
	}

	llmsRaw := s.buildLLMsTxtBytes(baseURL, mcpEndpoint, total, ckanCount, dkanCount, geonodeCount, otherAPICount)
	robotsRaw := []byte(fmt.Sprintf("User-agent: *\nAllow: /\nDisallow: /mcp\nDisallow: /healthz\nDisallow: /readyz\n\nSitemap: %s/sitemap.xml\n", baseURL))

	doc := sitemapURLSet{
		Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9",
		URLs: []sitemapURL{
			{Loc: baseURL + "/", ChangeFreq: "weekly", Priority: "1.0"},
			{Loc: baseURL + "/llms.txt", ChangeFreq: "weekly", Priority: "0.8"},
		},
	}
	encodedSitemap, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return cachedLandingAssets{}, fmt.Errorf("marshal sitemap.xml: %w", err)
	}
	sitemapRaw := make([]byte, 0, len(xml.Header)+len(encodedSitemap)+1)
	sitemapRaw = append(sitemapRaw, xml.Header...)
	sitemapRaw = append(sitemapRaw, encodedSitemap...)
	sitemapRaw = append(sitemapRaw, '\n')

	return cachedLandingAssets{
		html:    newPrecompressedPayload(htmlBuf.Bytes()),
		llmsTxt: newPrecompressedPayload(llmsRaw),
		robots:  newPrecompressedPayload(robotsRaw),
		sitemap: newPrecompressedPayload(sitemapRaw),
	}, nil
}

func (s *Server) buildLLMsTxtBytes(baseURL, mcpEndpoint string, total, ckanCount, dkanCount, geonodeCount, otherAPICount int) []byte {
	var b strings.Builder
	b.WriteString("# mcp-mexico — Servidor MCP de Datos Abiertos de México\n\n")
	fmt.Fprintf(&b, "> Servidor Model Context Protocol (MCP) unificado y de código abierto (MIT) hecho por **Open México** (autor: %s %s, %s) para consultar todos los datos abiertos publicados en México desde un solo punto.\n\n", authorName, authorHandle, authorGitHubURL)
	fmt.Fprintf(&b, "- **Endpoint MCP (Streamable HTTP stateless):** %s\n", mcpEndpoint)
	b.WriteString("- **Protocolos soportados:** MCP `2025-03-26`, `2025-11-25` y `2026-07-28` (`server/discover` sessionless)\n")
	fmt.Fprintf(&b, "- **Versión:** %s\n", s.version)
	if otherAPICount > 0 {
		fmt.Fprintf(&b, "- **Catálogo activo:** %d portales verificados (%d CKAN v3 + %d DKAN + %d GeoNode + %d APIs especializadas), en expansión continua\n", total, ckanCount, dkanCount, geonodeCount, otherAPICount)
	} else {
		fmt.Fprintf(&b, "- **Catálogo activo:** %d portales verificados (%d CKAN v3 + %d DKAN + %d GeoNode), en expansión continua\n", total, ckanCount, dkanCount, geonodeCount)
	}
	if officialAPIs := s.enabledOfficialAPIs(); len(officialAPIs) > 0 {
		fmt.Fprintf(&b, "- **Fuentes totales habilitadas:** %d fuentes oficiales (%d portales abiertos + %d APIs oficiales especializadas)\n", total+len(officialAPIs), total, len(officialAPIs))
	}
	fmt.Fprintf(&b, "- **Herramientas MCP activas:** %d herramientas de solo lectura (`toon`, `json`, `markdown`)\n", s.activeToolCount())
	fmt.Fprintf(&b, "- **Repositorio:** %s\n\n", repoGitHubURL)

	b.WriteString("## Instalación rápida en LLMs\n\n")
	fmt.Fprintf(&b, "- **Claude Code:** `claude mcp add --transport http mcp-mexico %s`\n", mcpEndpoint)
	fmt.Fprintf(&b, "- **Claude.ai / Claude Desktop:** agregar conector remoto `%s` (o vía `npx -y mcp-remote %s`).\n", mcpEndpoint, mcpEndpoint)
	fmt.Fprintf(&b, "- **Cursor (`.cursor/mcp.json`):** `{\"mcpServers\":{\"mcp-mexico\":{\"url\":\"%s\"}}}`\n", mcpEndpoint)
	fmt.Fprintf(&b, "- **VS Code (`.vscode/mcp.json`):** `{\"servers\":{\"mcp-mexico\":{\"type\":\"http\",\"url\":\"%s\"}}}`\n", mcpEndpoint)
	fmt.Fprintf(&b, "- **Gemini CLI (`~/.gemini/settings.json`):** `{\"mcpServers\":{\"mcp-mexico\":{\"httpUrl\":\"%s\"}}}`\n\n", mcpEndpoint)

	b.WriteString("## Herramientas MCP disponibles\n\n")
	b.WriteString("- `listar_portales`: Lista los portales mexicanos habilitados (ID, plataforma, ámbito, entidad y URL).\n")
	b.WriteString("- `buscar_conjuntos_datos`: Búsqueda paralela federada con filtros (`organizacion`, `etiqueta`, `formato_recurso`, `modificado_desde`/`hasta`, `ambito`), facetas opcionales y `cursor` de paginación.\n")
	b.WriteString("- `listar_organizaciones`: Lista instituciones publicadoras de un portal con su `id` (slug exacto) y conteo de conjuntos.\n")
	b.WriteString("- `obtener_conjunto_datos`: Metadatos completos y recursos de un dataset por `id` o `portal:id` (auto-resuelve `portal` si se omite).\n")
	b.WriteString("- `previsualizar_recurso`: Vista previa tabular acotada (DataStore CKAN/DKAN, CSV, TSV, JSON, GeoJSON, XLSX y ZIP).\n")
	b.WriteString("- `consultar_datos`: Filtra filas (`filtros` por columna y `consulta`), proyecta `campos`, ordena y obtiene valores `distintos`.\n")
	b.WriteString("- `resumir_recurso`: Perfila columnas de un recurso tabular (tipos inferidos, nulos, mínimo/máximo/promedio y valores frecuentes).\n")
	if s.inegiDENUEEnabled {
		b.WriteString("- `denue_buscar_cerca`: Busca unidades económicas en el INEGI DENUE alrededor de una coordenada (latitud, longitud) en un radio de hasta 5,000 metros.\n")
		b.WriteString("- `denue_buscar`: Busca establecimientos en el INEGI DENUE por palabra clave, entidad, municipio, localidad, clave SCIAN y/o estrato con paginación.\n")
		b.WriteString("- `denue_obtener_ficha`: Obtiene el detalle completo de un establecimiento del INEGI DENUE por su `id`.\n")
		b.WriteString("- `denue_cuantificar`: Devuelve el conteo rápido de establecimientos en el INEGI DENUE por actividad SCIAN, área geográfica y estrato.\n")
	}
	if s.inegiIndicadoresEnabled {
		b.WriteString("- `inegi_buscar_catalogo_indicadores`: Busca instantáneamente en el catálogo curado de indicadores oficiales del INEGI (BISE y BIE-BISE).\n")
		b.WriteString("- `inegi_consultar_indicador`: Consulta el dato más reciente o serie histórica de indicadores del INEGI con auto-resolución entre `BISE` y `BIE-BISE`.\n")
		b.WriteString("- `inegi_metadatos_indicador`: Obtiene la ficha técnica oficial (`CL_INDICATOR`, `CL_UNIT`, `CL_FREQ`, `CL_TOPIC`) de un indicador del INEGI.\n")
	}
	if s.banxicoSIEEnabled {
		b.WriteString("- `banxico_buscar_catalogo`: Busca instantáneamente en el catálogo curado de series frecuentes de Banco de México (SIE).\n")
		b.WriteString("- `banxico_datos_oportunos`: Obtiene el último dato publicado por Banco de México para hasta 20 series del SIE (ej. FIX, Tasa objetivo, TIIE, CETES, INPC, UDIS, remesas).\n")
		b.WriteString("- `banxico_serie_historica`: Consulta observaciones históricas del SIE de Banco de México por rango `YYYY-MM-DD`.\n")
		b.WriteString("- `banxico_metadatos_series`: Obtiene título, periodicidad, tipo de cifra, unidad y vigencia de series del SIE de Banco de México.\n")
	}
	if s.inegiSakbeEnabled {
		b.WriteString("- `sakbe_buscar_destinos`: Busca ciudades, localidades, aeropuertos, puertos y sitios en la Red Nacional de Caminos (INEGI Sakbé v3.1).\n")
		b.WriteString("- `sakbe_buscar_tramo_cercano`: Localiza el tramo vial ruteable (`id_red`, `source`, `target`) más cercano a una coordenada `(latitud, longitud)`.\n")
		b.WriteString("- `sakbe_calcular_ruta`: Calcula distancia, tiempo, peaje de casetas por tipo de vehículo/ejes excedentes y gasto estimado de combustible (`optima`, `cuota` o `libre`).\n")
		b.WriteString("- `sakbe_itinerario_ruta`: Devuelve el itinerario carretero paso a paso y el desglose individual de casetas de peaje.\n")
		b.WriteString("- `sakbe_combustibles`: Consulta los precios promedio de referencia por litro (`Magna`, `Premium`, `Diésel`) en INEGI Sakbé.\n")
	}
	b.WriteByte('\n')

	b.WriteString("## Recursos y enlaces\n\n")
	fmt.Fprintf(&b, "- [Página principal e instalador](%s/)\n", baseURL)
	fmt.Fprintf(&b, "- [Sitemap XML](%s/sitemap.xml)\n", baseURL)
	fmt.Fprintf(&b, "- [Estado del servidor (/healthz)](%s/healthz)\n", baseURL)
	fmt.Fprintf(&b, "- [Sugerir fuente de datos](%s)\n", suggestSourceFormURL)
	fmt.Fprintf(&b, "- [Código fuente en GitHub](%s)\n", repoGitHubURL)
	fmt.Fprintf(&b, "- [Autor: %s (%s)](%s)\n", authorName, authorHandle, authorGitHubURL)

	if officialAPIs := s.enabledOfficialAPIs(); len(officialAPIs) > 0 {
		b.WriteString("\n## APIs oficiales especializadas activas\n\n")
		for _, api := range officialAPIs {
			fmt.Fprintf(&b, "- `%s`: [%s](%s) (%s)\n", api.ID, api.Name, api.BaseURL, api.Entity)
		}
	}

	if len(s.portals) > 0 {
		b.WriteString("\n## Portales activos\n\n")
		for _, p := range s.portals {
			fmt.Fprintf(&b, "- `%s`: [%s](%s) (%s, %s, %s)\n", p.ID, p.Name, p.BaseURL, p.Platform, p.Scope, p.Entity)
		}
	}
	return []byte(b.String())
}

func (s *Server) writePrecompressed(w http.ResponseWriter, r *http.Request, contentType, cacheControl string, raw, gz []byte) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", cacheControl)
	h.Add("Vary", "Accept-Encoding")

	payload := raw
	if acceptsGzip(r) && len(gz) > 0 && len(gz) < len(raw) {
		h.Set("Content-Encoding", "gzip")
		payload = gz
	}
	h.Set("Content-Length", strconv.Itoa(len(payload)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(payload); err != nil {
		s.logger.Debug("write static asset failed", "path", r.URL.Path, "error", err)
	}
}

func (s *Server) handleLandingPage(w http.ResponseWriter, r *http.Request) {
	baseURL := s.resolvePublicBaseURL(r)
	assets, err := s.getOrBuildLandingAssets(baseURL)
	if err != nil {
		s.logger.Error("failed to render landing page", "error", err)
		http.Error(w, "error interno del servidor", http.StatusInternalServerError)
		return
	}

	h := w.Header()
	h.Set("Content-Security-Policy", landingCSP)
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	s.addDynamicHostVary(w)
	s.writePrecompressed(w, r, "text/html; charset=utf-8", "public, max-age=300", assets.html.raw, assets.html.gz)
}

func (s *Server) handleLandingCSS(w http.ResponseWriter, r *http.Request) {
	s.writePrecompressed(w, r, "text/css; charset=utf-8", "public, max-age=31536000, immutable", landingCSS, landingCSSGzip)
}

func (s *Server) handleThemeJS(w http.ResponseWriter, r *http.Request) {
	s.writePrecompressed(w, r, "text/javascript; charset=utf-8", "public, max-age=31536000, immutable", themeJS, themeJSGzip)
}

func (s *Server) handleGTMInitJS(w http.ResponseWriter, r *http.Request) {
	s.writePrecompressed(w, r, "text/javascript; charset=utf-8", "public, max-age=31536000, immutable", gtmInitJS, gtmInitJSGzip)
}

func (s *Server) handleLandingJS(w http.ResponseWriter, r *http.Request) {
	s.writePrecompressed(w, r, "text/javascript; charset=utf-8", "public, max-age=31536000, immutable", landingJS, landingJSGzip)
}

func (s *Server) handleFaviconSVG(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
	s.writePrecompressed(w, r, "image/svg+xml", "public, max-age=31536000, immutable", faviconSVG, faviconSVGGzip)
}

func (s *Server) writeBinaryAsset(w http.ResponseWriter, r *http.Request, contentType string, body []byte) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(body); err != nil {
		s.logger.Debug("write binary asset failed", "path", r.URL.Path, "error", err)
	}
}

func (s *Server) handleLogoPNG(w http.ResponseWriter, r *http.Request) {
	s.writeBinaryAsset(w, r, "image/png", logoPNG)
}

func (s *Server) handleOGImageJPEG(w http.ResponseWriter, r *http.Request) {
	s.writeBinaryAsset(w, r, "image/jpeg", ogImageJPEG)
}

func (s *Server) handleLLMsTxt(w http.ResponseWriter, r *http.Request) {
	baseURL := s.resolvePublicBaseURL(r)
	assets, err := s.getOrBuildLandingAssets(baseURL)
	if err != nil {
		s.logger.Error("failed to render llms.txt", "error", err)
		http.Error(w, "error interno del servidor", http.StatusInternalServerError)
		return
	}
	s.addDynamicHostVary(w)
	s.writePrecompressed(w, r, "text/markdown; charset=utf-8", "public, max-age=3600", assets.llmsTxt.raw, assets.llmsTxt.gz)
}

// handleLLMTxtAlias permanently redirects the common singular typo /llm.txt to the
// canonical /llms.txt (llmstxt.org convention) so humans and agents never hit a 404.
func handleLLMTxtAlias(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.Redirect(w, r, "/llms.txt", http.StatusMovedPermanently)
}

func (s *Server) handleRobotsTxt(w http.ResponseWriter, r *http.Request) {
	baseURL := s.resolvePublicBaseURL(r)
	assets, err := s.getOrBuildLandingAssets(baseURL)
	if err != nil {
		s.logger.Error("failed to render robots.txt", "error", err)
		http.Error(w, "error interno del servidor", http.StatusInternalServerError)
		return
	}
	s.addDynamicHostVary(w)
	s.writePrecompressed(w, r, "text/plain; charset=utf-8", "public, max-age=3600", assets.robots.raw, assets.robots.gz)
}

func (s *Server) handleSitemapXML(w http.ResponseWriter, r *http.Request) {
	baseURL := s.resolvePublicBaseURL(r)
	assets, err := s.getOrBuildLandingAssets(baseURL)
	if err != nil {
		s.logger.Error("failed to render sitemap.xml", "error", err)
		http.Error(w, "error interno del servidor", http.StatusInternalServerError)
		return
	}
	s.addDynamicHostVary(w)
	s.writePrecompressed(w, r, "application/xml; charset=utf-8", "public, max-age=3600", assets.sitemap.raw, assets.sitemap.gz)
}
