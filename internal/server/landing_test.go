package server

import (
	"compress/gzip"
	"crypto/tls"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"regexp"
	"strings"
	"testing"
)

func samplePortals() []PortalSummary {
	return []PortalSummary{
		{ID: "datamx", Name: "Datamx.io", Platform: "ckan", Scope: "nacional", Entity: "Nacional", BaseURL: "https://datamx.io"},
		{ID: "puebla", Name: "Datos Abiertos Puebla", Platform: "dkan2", Scope: "estatal", Entity: "Puebla", BaseURL: "https://datosabiertos.puebla.gob.mx"},
		{ID: "sedatu", Name: "IDE SEDATU", Platform: "geonode2", Scope: "federal", Entity: "Nacional", BaseURL: "https://ide.sedatu.gob.mx"},
	}
}

func TestLandingPageSEOAEOWebMCPAndStrictCSP(t *testing.T) {
	srv, err := New(Config{
		Name:      "mcp-mexico",
		Version:   "v1.2.3",
		PublicURL: "https://mcp.open-mexico.com",
		Portals:   samplePortals(),
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	handler := srv.HTTPHandler()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET / expected 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}
	if coop := rec.Header().Get("Cross-Origin-Opener-Policy"); coop != "same-origin" {
		t.Fatalf("expected COOP same-origin, got %q", coop)
	}
	cc := rec.Header().Get("Cache-Control")
	if !strings.Contains(cc, "max-age=") || strings.Contains(cc, "no-store") {
		t.Fatalf("expected bfcache-friendly Cache-Control on /, got %q", cc)
	}

	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.HasPrefix(csp, "default-src 'none'") ||
		!strings.Contains(csp, "style-src 'self'") ||
		!strings.Contains(csp, "script-src 'self' https://www.googletagmanager.com https://*.googletagmanager.com") ||
		!strings.Contains(csp, "https://*.google-analytics.com") ||
		!strings.Contains(csp, "https://*.analytics.google.com") ||
		strings.Contains(csp, "unsafe-inline") ||
		strings.Contains(csp, "unsafe-eval") ||
		strings.Contains(csp, "sha256-") {
		t.Fatalf("unexpected CSP on /: %q", csp)
	}

	body := rec.Body.String()

	// No inline style attributes or inline <style> blocks (immune to HTML formatters and proxy minifiers).
	if strings.Contains(body, ` style="`) {
		t.Fatalf("landing HTML must not contain inline style attributes under strict CSP")
	}
	if strings.Contains(strings.ToLower(body), "<style") {
		t.Fatalf("landing HTML must load external /styles.css instead of inline <style> blocks")
	}
	if strings.Contains(body, "{ {") || strings.Contains(body, "} }") {
		t.Fatalf("landing HTML contains formatter-corrupted Go template delimiters")
	}
	// Only external scripts (/theme.js, /gtm-init.js, GTM container, /app.js) and non-executable application/ld+json <script> tags are allowed.
	if strings.Contains(body, "<script>") {
		t.Fatalf("landing HTML must not contain inline executable <script> blocks")
	}

	// Verify order: LLM installation section appears BEFORE project description.
	idxInstall := strings.Index(body, `id="instalar"`)
	idxProject := strings.Index(body, `id="proyecto"`)
	if idxInstall < 0 || idxProject < 0 || idxInstall >= idxProject {
		t.Fatalf("expected #instalar (%d) to appear before #proyecto (%d)", idxInstall, idxProject)
	}

	// Verify author attribution, canonical URL, Open México branding, and portals.
	for _, needle := range []string{
		`<html lang="es-MX">`,
		`<meta name="color-scheme" content="light dark">`,
		`<script src="/theme.js?v=`,
		`<script src="/gtm-init.js?v=`,
		`<script async src="https://www.googletagmanager.com/gtm.js?id=GTM-TX6GVNBJ"></script>`,
		`<link rel="stylesheet" href="/styles.css?v=`,
		`<script defer src="/app.js?v=`,
		`<meta name="author" content="Arturo Ortega (@macarthuror)">`,
		`<link rel="author" href="https://github.com/macarthuror">`,
		`<link rel="canonical" href="https://mcp.open-mexico.com/">`,
		`<link rel="sitemap" type="application/xml" title="Mapa del sitio XML (sitemap.xml)" href="/sitemap.xml">`,
		`<link rel="alternate" type="text/markdown" href="/llms.txt"`,
		`<link rel="apple-touch-icon" href="/logo.png?v=`,
		`<meta name="application-name" content="mcp-mexico">`,
		`<meta name="apple-mobile-web-app-title" content="mcp-mexico">`,
		`<meta name="theme-color" content="#ffffff" media="(prefers-color-scheme: light)">`,
		`<meta name="theme-color" content="#0d1117" media="(prefers-color-scheme: dark)">`,
		`viewport-fit=cover`,
		`id="nav-toggle"`,
		`popovertarget="site-menu"`,
		`id="site-menu"`,
		`id="theme-toggle"`,
		"Modo oscuro",
		"Modo claro",
		`id="tab-claude"`,
		`id="tab-chatgpt"`,
		`id="tab-dev"`,
		`id="claude-endpoint-url"`,
		`id="chatgpt-endpoint-url"`,
		`Explora el catálogo de datos`,
		`id="buscador-aviso"`,
		`aria-describedby="buscador-aviso"`,
		`no es una IA`,
		`data-example-query="calidad del aire"`,
		`data-example-portal="datos_gob_mx"`,
		`data-example-portal="datamexico"`,
		`data-copy-text="`,
		"Nacional y federal",
		"Gobiernos estatales",
		`class="tech-details"`,
		`<meta property="og:image" content="https://mcp.open-mexico.com/og-image.jpeg?v=`,
		`<meta property="og:image:url" content="https://mcp.open-mexico.com/og-image.jpeg?v=`,
		`<meta property="og:image:secure_url" content="https://mcp.open-mexico.com/og-image.jpeg?v=`,
		`<meta property="og:image:type" content="image/jpeg">`,
		`<meta property="og:image:width" content="2400">`,
		`<meta property="og:image:height" content="1260">`,
		`<meta property="og:image:alt" content="Open México — Código Abierto, Datos Libres (github.com/open-mexico)">`,
		`<meta name="twitter:card" content="summary_large_image">`,
		`<meta name="twitter:url" content="https://mcp.open-mexico.com/">`,
		`<meta name="twitter:image" content="https://mcp.open-mexico.com/og-image.jpeg?v=`,
		`<meta name="twitter:image:alt" content="Open México — Código Abierto, Datos Libres (github.com/open-mexico)">`,
		`src="/logo.png?v=`,
		"Arturo Ortega (@macarthuror)",
		"Open México",
		"https://mcp.open-mexico.com/mcp",
		"https://github.com/macarthuror",
		"https://github.com/open-mexico/mcp",
		"git clone https://github.com/open-mexico/mcp.git",
		"datamx",
		"puebla",
		`toolname="buscar_conjuntos_datos"`,
		`tooldescription="`,
		"toolautosubmit",
		`toolparamdescription="`,
		`<optgroup label="Nacional y federal">`,
		`name="dev-config"`,
		`class="copy-tip" role="status"`,
		`<use href="#i-copy"/>`,
		`data-portal-count="`,
		`data-total-source-count="3"`,
		`data-tool-count="7"`,
		`id="titulo-sugerir"`,
		"Sugerir fuente de datos",
		"https://forms.gle/hAfqmJLd1e8nS1f49",
		`id="titulo-mapa-sitio"`,
		"Mapa del sitio",
		`href="/sitemap.xml"`,
		`href="/robots.txt"`,
		`href="/readyz"`,
	} {
		if !strings.Contains(body, needle) {
			t.Errorf("landing HTML missing expected substring %q", needle)
		}
	}

	// The MCP endpoint copy bar must not be duplicated inside each assistant panel.
	if strings.Contains(body, `class="panel-url-bar"`) {
		t.Errorf("landing HTML should not render duplicated panel-url-bar endpoint copies")
	}
	// Every copy button must expose a role="status" feedback bubble next to it.
	if copyBtns, tips := strings.Count(body, `btn-copy"`), strings.Count(body, `class="copy-tip"`); copyBtns == 0 || copyBtns != tips {
		t.Errorf("expected one copy-tip per copy button, got %d buttons and %d tips", copyBtns, tips)
	}
	if strings.Contains(body, "https://github.com/open-mexico/mcp-mexico") {
		t.Errorf("landing HTML must use canonical repo URL https://github.com/open-mexico/mcp, not /mcp-mexico")
	}

	// Verify header renders brand identity and footer retains Open México attribution.
	headerRe := regexp.MustCompile(`(?s)<header class="site-header">(.*?)</header>`)
	headerMatch := headerRe.FindStringSubmatch(body)
	if len(headerMatch) != 2 || !strings.Contains(headerMatch[1], "mcp-mexico") {
		t.Fatalf("expected mcp-mexico brand in <header>")
	}
	footerRe := regexp.MustCompile(`(?s)<footer class="site-footer">(.*?)</footer>`)
	footerMatch := footerRe.FindStringSubmatch(body)
	if len(footerMatch) != 2 || !strings.Contains(footerMatch[1], "Open México") {
		t.Fatalf("expected Open México attribution in <footer>")
	}

	// Verify hero omits raw version/commit hash clutter for everyday users.
	heroRe := regexp.MustCompile(`(?s)<section class="hero"[^>]*>(.*?)</section>`)
	heroMatch := heroRe.FindStringSubmatch(body)
	if len(heroMatch) != 2 {
		t.Fatalf("expected hero section")
	}
	if strings.Contains(heroMatch[1], "v1.2.3") {
		t.Fatalf("hero should not display raw version string v1.2.3")
	}

	// Parse and validate JSON-LD @graph.
	ldRe := regexp.MustCompile(`(?s)<script type="application/ld\+json">(.*?)</script>`)
	ldMatch := ldRe.FindStringSubmatch(body)
	if len(ldMatch) != 2 {
		t.Fatalf("expected JSON-LD script block")
	}
	var graph struct {
		Context string           `json:"@context"`
		Graph   []map[string]any `json:"@graph"`
	}
	if err := json.Unmarshal([]byte(ldMatch[1]), &graph); err != nil {
		t.Fatalf("invalid JSON-LD: %v\nraw=%s", err, ldMatch[1])
	}
	if graph.Context != "https://schema.org" {
		t.Fatalf("unexpected JSON-LD @context: %q", graph.Context)
	}
	seenTypes := map[string]bool{}
	for _, node := range graph.Graph {
		if tp, ok := node["@type"].(string); ok {
			seenTypes[tp] = true
			if tp == "Organization" {
				if logo, ok := node["logo"].(map[string]any); !ok || !strings.Contains(logo["url"].(string), "/logo.png?v=") {
					t.Errorf("Organization JSON-LD missing logo ImageObject: %+v", node["logo"])
				}
				sameAs, _ := node["sameAs"].([]any)
				foundProdURL := false
				for _, entry := range sameAs {
					if entry == CanonicalPublicURL {
						foundProdURL = true
						break
					}
				}
				if !foundProdURL {
					t.Errorf("Organization JSON-LD sameAs missing CanonicalPublicURL %q: %+v", CanonicalPublicURL, node["sameAs"])
				}
			}
			if tp == "WebPage" || tp == "SoftwareApplication" {
				if img, ok := node["image"].(map[string]any); !ok || !strings.Contains(img["url"].(string), "/og-image.jpeg?v=") {
					t.Errorf("%s JSON-LD missing image ImageObject: %+v", tp, node["image"])
				}
			}
		}
	}
	for _, wantType := range []string{"Person", "Organization", "WebSite", "WebPage", "SoftwareApplication", "HowTo", "FAQPage"} {
		if !seenTypes[wantType] {
			t.Errorf("JSON-LD @graph missing @type %q (got %v)", wantType, seenTypes)
		}
	}
}

func TestLandingCompanionEndpointsAndGzipAnd404Preservation(t *testing.T) {
	srv, err := New(Config{
		Name:      "mcp-mexico",
		Version:   "v1.2.3",
		PublicURL: "https://mcp.open-mexico.com",
		Portals:   samplePortals(),
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	handler := srv.HTTPHandler()

	// Verify /styles.css (gzipped + immutable).
	cssReq := httptest.NewRequest(http.MethodGet, "/styles.css", nil)
	cssReq.Header.Set("Accept-Encoding", "gzip")
	cssRec := httptest.NewRecorder()
	handler.ServeHTTP(cssRec, cssReq)
	if cssRec.Code != http.StatusOK || cssRec.Header().Get("Content-Encoding") != "gzip" || !strings.HasPrefix(cssRec.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("GET /styles.css expected 200 gzip text/css, got code=%d enc=%q ct=%q", cssRec.Code, cssRec.Header().Get("Content-Encoding"), cssRec.Header().Get("Content-Type"))
	}
	if !strings.Contains(cssRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("expected immutable Cache-Control on /styles.css, got %q", cssRec.Header().Get("Cache-Control"))
	}
	cssGz, err := gzip.NewReader(cssRec.Body)
	if err != nil {
		t.Fatalf("gzip reader failed for /styles.css: %v", err)
	}
	cssRaw, err := io.ReadAll(cssGz)
	_ = cssGz.Close()
	if err != nil || !strings.Contains(string(cssRaw), ".site-header") {
		t.Fatalf("unexpected /styles.css payload (err=%v, len=%d)", err, len(cssRaw))
	}

	// Verify /theme.js (gzipped + immutable synchronous color-scheme init).
	themeReq := httptest.NewRequest(http.MethodGet, "/theme.js", nil)
	themeReq.Header.Set("Accept-Encoding", "gzip")
	themeRec := httptest.NewRecorder()
	handler.ServeHTTP(themeRec, themeReq)
	if themeRec.Code != http.StatusOK || themeRec.Header().Get("Content-Encoding") != "gzip" || !strings.HasPrefix(themeRec.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("GET /theme.js expected 200 gzip text/javascript, got code=%d enc=%q ct=%q", themeRec.Code, themeRec.Header().Get("Content-Encoding"), themeRec.Header().Get("Content-Type"))
	}
	if !strings.Contains(themeRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("expected immutable Cache-Control on /theme.js, got %q", themeRec.Header().Get("Cache-Control"))
	}
	themeGz, err := gzip.NewReader(themeRec.Body)
	if err != nil {
		t.Fatalf("gzip reader failed for /theme.js: %v", err)
	}
	themeRaw, err := io.ReadAll(themeGz)
	_ = themeGz.Close()
	if err != nil || !strings.Contains(string(themeRaw), "color-scheme") {
		t.Fatalf("unexpected /theme.js payload (err=%v)", err)
	}

	// Verify /gtm-init.js (gzipped + immutable GTM & gtag dataLayer bootstrap).
	gtmReq := httptest.NewRequest(http.MethodGet, "/gtm-init.js", nil)
	gtmReq.Header.Set("Accept-Encoding", "gzip")
	gtmRec := httptest.NewRecorder()
	handler.ServeHTTP(gtmRec, gtmReq)
	if gtmRec.Code != http.StatusOK || !strings.HasPrefix(gtmRec.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("GET /gtm-init.js expected 200 text/javascript, got code=%d ct=%q", gtmRec.Code, gtmRec.Header().Get("Content-Type"))
	}
	if !strings.Contains(gtmRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("expected immutable Cache-Control on /gtm-init.js, got %q", gtmRec.Header().Get("Cache-Control"))
	}
	var gtmRaw []byte
	if gtmRec.Header().Get("Content-Encoding") == "gzip" {
		gtmGz, err := gzip.NewReader(gtmRec.Body)
		if err != nil {
			t.Fatalf("gzip reader failed for /gtm-init.js: %v", err)
		}
		gtmRaw, err = io.ReadAll(gtmGz)
		_ = gtmGz.Close()
		if err != nil {
			t.Fatalf("read gzipped /gtm-init.js failed: %v", err)
		}
	} else {
		gtmRaw = gtmRec.Body.Bytes()
	}
	gtmText := string(gtmRaw)
	for _, needle := range []string{"window.dataLayer", "function gtag()", "gtag('js', new Date())", "'gtm.start'", "event: 'gtm.js'"} {
		if !strings.Contains(gtmText, needle) {
			t.Errorf("/gtm-init.js missing %q", needle)
		}
	}

	// Verify /app.js (gzipped + WebMCP imperative API without duplicate buscar_conjuntos_datos).
	jsReq := httptest.NewRequest(http.MethodGet, "/app.js", nil)
	jsReq.Header.Set("Accept-Encoding", "gzip")
	jsRec := httptest.NewRecorder()
	handler.ServeHTTP(jsRec, jsReq)
	if jsRec.Code != http.StatusOK || jsRec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("GET /app.js expected 200 gzip, got code=%d enc=%q", jsRec.Code, jsRec.Header().Get("Content-Encoding"))
	}
	if !strings.Contains(jsRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("expected immutable Cache-Control on /app.js, got %q", jsRec.Header().Get("Cache-Control"))
	}
	gzReader, err := gzip.NewReader(jsRec.Body)
	if err != nil {
		t.Fatalf("gzip reader failed for /app.js: %v", err)
	}
	jsBytes, err := io.ReadAll(gzReader)
	_ = gzReader.Close()
	if err != nil {
		t.Fatalf("read gzipped /app.js: %v", err)
	}
	jsText := string(jsBytes)
	for _, needle := range []string{"modelContext", "registerTool", "agentInvoked", "respondWith", "obtener_configuracion_instalacion", "sc.conjuntos", "item.actualizado", "theme-toggle", "nav-toggle", "site-menu", "detectConversationalQuery", "Este buscador no es una IA", "color-scheme", "data-example-query", "data-copy-text"} {
		if !strings.Contains(jsText, needle) {
			t.Errorf("/app.js missing %q", needle)
		}
	}
	if strings.Contains(jsText, "sc.resultados") {
		t.Errorf("/app.js must read sc.conjuntos (matching SearchDatasetsOutput JSON), not sc.resultados")
	}
	if strings.Contains(jsText, "name: 'buscar_conjuntos_datos'") {
		t.Errorf("/app.js must not re-register declarative tool buscar_conjuntos_datos imperatively")
	}

	// Verify /favicon.svg.
	iconRec := httptest.NewRecorder()
	handler.ServeHTTP(iconRec, httptest.NewRequest(http.MethodGet, "/favicon.svg", nil))
	if iconRec.Code != http.StatusOK || iconRec.Header().Get("Content-Type") != "image/svg+xml" || iconRec.Header().Get("Cross-Origin-Resource-Policy") != "cross-origin" {
		t.Fatalf("GET /favicon.svg unexpected response: code=%d ct=%q corp=%q", iconRec.Code, iconRec.Header().Get("Content-Type"), iconRec.Header().Get("Cross-Origin-Resource-Policy"))
	}

	// Verify /logo.png (binary, immutable, cross-origin CORP, no gzip).
	logoReq := httptest.NewRequest(http.MethodGet, "/logo.png", nil)
	logoReq.Header.Set("Accept-Encoding", "gzip")
	logoRec := httptest.NewRecorder()
	handler.ServeHTTP(logoRec, logoReq)
	if logoRec.Code != http.StatusOK || logoRec.Header().Get("Content-Type") != "image/png" || logoRec.Header().Get("Cross-Origin-Resource-Policy") != "cross-origin" || logoRec.Header().Get("Content-Encoding") != "" || !strings.Contains(logoRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("GET /logo.png unexpected headers: code=%d headers=%+v", logoRec.Code, logoRec.Header())
	}

	// Verify /og-image.jpeg (binary, immutable, cross-origin CORP, no gzip).
	ogReq := httptest.NewRequest(http.MethodGet, "/og-image.jpeg", nil)
	ogReq.Header.Set("Accept-Encoding", "gzip")
	ogRec := httptest.NewRecorder()
	handler.ServeHTTP(ogRec, ogReq)
	if ogRec.Code != http.StatusOK || ogRec.Header().Get("Content-Type") != "image/jpeg" || ogRec.Header().Get("Cross-Origin-Resource-Policy") != "cross-origin" || ogRec.Header().Get("Content-Encoding") != "" || !strings.Contains(ogRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("GET /og-image.jpeg unexpected headers: code=%d headers=%+v", ogRec.Code, ogRec.Header())
	}

	// Verify /llms.txt.
	llmsRec := httptest.NewRecorder()
	handler.ServeHTTP(llmsRec, httptest.NewRequest(http.MethodGet, "/llms.txt", nil))
	if llmsRec.Code != http.StatusOK || !strings.HasPrefix(llmsRec.Header().Get("Content-Type"), "text/markdown") {
		t.Fatalf("GET /llms.txt unexpected response: code=%d ct=%q", llmsRec.Code, llmsRec.Header().Get("Content-Type"))
	}
	if !strings.Contains(llmsRec.Body.String(), "# mcp-mexico") || !strings.Contains(llmsRec.Body.String(), "https://mcp.open-mexico.com/mcp") || !strings.Contains(llmsRec.Body.String(), "https://github.com/open-mexico/mcp") || !strings.Contains(llmsRec.Body.String(), "https://forms.gle/hAfqmJLd1e8nS1f49") || strings.Contains(llmsRec.Body.String(), "https://github.com/open-mexico/mcp-mexico") {
		t.Fatalf("unexpected /llms.txt content: %s", llmsRec.Body.String())
	}

	// Verify the singular /llm.txt alias permanently redirects to /llms.txt.
	llmAliasRec := httptest.NewRecorder()
	handler.ServeHTTP(llmAliasRec, httptest.NewRequest(http.MethodGet, "/llm.txt", nil))
	if llmAliasRec.Code != http.StatusMovedPermanently || llmAliasRec.Header().Get("Location") != "/llms.txt" {
		t.Fatalf("GET /llm.txt expected 301 -> /llms.txt, got code=%d location=%q", llmAliasRec.Code, llmAliasRec.Header().Get("Location"))
	}

	// Verify /robots.txt.
	robotsRec := httptest.NewRecorder()
	handler.ServeHTTP(robotsRec, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
	if robotsRec.Code != http.StatusOK || !strings.Contains(robotsRec.Body.String(), "Sitemap: https://mcp.open-mexico.com/sitemap.xml") {
		t.Fatalf("GET /robots.txt unexpected: code=%d body=%s", robotsRec.Code, robotsRec.Body.String())
	}

	// Verify /sitemap.xml parses cleanly.
	smRec := httptest.NewRecorder()
	handler.ServeHTTP(smRec, httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil))
	if smRec.Code != http.StatusOK || !strings.HasPrefix(smRec.Header().Get("Content-Type"), "application/xml") {
		t.Fatalf("GET /sitemap.xml unexpected: code=%d ct=%q", smRec.Code, smRec.Header().Get("Content-Type"))
	}
	var parsed sitemapURLSet
	if err := xml.Unmarshal(smRec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid sitemap.xml: %v", err)
	}
	if len(parsed.URLs) != 2 || parsed.URLs[0].Loc != "https://mcp.open-mexico.com/" {
		t.Fatalf("unexpected sitemap URLs: %+v", parsed.URLs)
	}

	// Exact-root route {$} must NOT swallow unknown paths or removed debug endpoints.
	for _, path := range []string{"/metrics", "/debug/pprof/", "/does-not-exist"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s expected 404, got %d", path, rec.Code)
		}
	}
}

func TestResolvePublicBaseURLSecurity(t *testing.T) {
	srv, err := New(Config{
		Name:           "mcp-mexico",
		Version:        "test",
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	// 1. Untrusted peer cannot spoof X-Forwarded-Proto: https.
	r1 := httptest.NewRequest(http.MethodGet, "/", nil)
	r1.Host = "datos.local:8080"
	r1.RemoteAddr = "203.0.113.10:1234"
	r1.Header.Set("X-Forwarded-Proto", "https")
	if got := srv.resolvePublicBaseURL(r1); got != "http://datos.local:8080" {
		t.Fatalf("untrusted XFP should be ignored, got %q", got)
	}

	// 2. Trusted proxy honors X-Forwarded-Proto: https.
	r2 := httptest.NewRequest(http.MethodGet, "/", nil)
	r2.Host = "mcp.open-mexico.com"
	r2.RemoteAddr = "10.0.0.2:4321"
	r2.Header.Set("X-Forwarded-Proto", "https, http")
	if got := srv.resolvePublicBaseURL(r2); got != "https://mcp.open-mexico.com" {
		t.Fatalf("trusted XFP should produce https URL, got %q", got)
	}

	// 3. Direct TLS request uses https.
	r3 := httptest.NewRequest(http.MethodGet, "/", nil)
	r3.Host = "mcp.open-mexico.com"
	r3.TLS = &tls.ConnectionState{}
	if got := srv.resolvePublicBaseURL(r3); got != "https://mcp.open-mexico.com" {
		t.Fatalf("TLS request should produce https URL, got %q", got)
	}

	// 4. Malformed Host header falls back safely.
	r4 := httptest.NewRequest(http.MethodGet, "/", nil)
	r4.Host = "evil.example/path@inject"
	if got := srv.resolvePublicBaseURL(r4); got != defaultFallbackBaseURL {
		t.Fatalf("malformed host should fall back, got %q", got)
	}

	// 5. Explicit PublicURL always takes precedence.
	srvExplicit, err := New(Config{Name: "mcp-mexico", Version: "test", PublicURL: CanonicalPublicURL})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if got := srvExplicit.resolvePublicBaseURL(r4); got != CanonicalPublicURL {
		t.Fatalf("explicit PublicURL must override request Host, got %q", got)
	}
}

func TestLandingLiveSearchMCPEndpointContract(t *testing.T) {
	ckan := newMockCKANServer(t)
	srv := newTestServer(t, ckan.URL)
	handler := srv.HTTPHandler()

	// Exact same-origin request shape sent by /app.js #buscar-datos-form.
	payload := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}},"name":"buscar_conjuntos_datos","arguments":{"consulta":"aire","limite":5,"formato":"json"}}}`
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(payload))
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Origin", "http://127.0.0.1:8080")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "tools/call")
	req.Header.Set("Mcp-Name", "buscar_conjuntos_datos")

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("live search POST /mcp expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	frame := parseMCPResponseBody(t, rec.Body.String(), rec.Header().Get("Content-Type"))
	result, ok := frame["result"].(map[string]any)
	if !ok {
		t.Fatalf("missing result in MCP response: %+v", frame)
	}
	sc, ok := result["structuredContent"].(map[string]any)
	if !ok {
		t.Fatalf("missing structuredContent in live search response: %+v", result)
	}
	conjuntos, ok := sc["conjuntos"].([]any)
	if !ok || len(conjuntos) == 0 {
		t.Fatalf("expected non-empty structuredContent.conjuntos, got %#v", sc)
	}
	first, ok := conjuntos[0].(map[string]any)
	if !ok {
		t.Fatalf("unexpected conjunto item: %#v", conjuntos[0])
	}
	for _, field := range []string{"titulo", "nombre", "portal", "organizacion", "actualizado", "url"} {
		if v, exists := first[field].(string); !exists || v == "" {
			t.Errorf("conjunto[0] missing non-empty field %q: %+v", field, first)
		}
	}
}

func TestLandingTemplateValidatorRejectsFormatterCorruption(t *testing.T) {
	validBase := `<!DOCTYPE html><html><head><script src="/theme.js?v={{.ThemeHash}}"></script><script src="/gtm-init.js?v={{.GTMInitHash}}"></script><script async src="https://www.googletagmanager.com/gtm.js?id=GTM-TX6GVNBJ"></script><link rel="stylesheet" href="/styles.css?v={{.CSSHash}}"><script defer src="/app.js?v={{.AssetHash}}"></script></head><body>{{.PortalCount}}</body></html>`
	if _, err := validateLandingTemplateSource(validBase); err != nil {
		t.Fatalf("expected valid template to pass, got %v", err)
	}

	cases := []struct {
		name string
		src  string
	}{
		{
			name: "spaced opening braces from HTML formatter",
			src:  strings.Replace(validBase, "{{.PortalCount}}", "{ {.PortalCount}}", 1),
		},
		{
			name: "spaced closing braces from HTML formatter",
			src:  strings.Replace(validBase, "{{.PortalCount}}", "{{.PortalCount} }", 1),
		},
		{
			name: "inline style attribute",
			src:  strings.Replace(validBase, "<body>", `<body style="margin:0">`, 1),
		},
		{
			name: "inline style block",
			src:  strings.Replace(validBase, "</head>", `<style>body{margin:0}</style></head>`, 1),
		},
		{
			name: "missing external stylesheet link",
			src:  strings.Replace(validBase, `<link rel="stylesheet" href="/styles.css?v={{.CSSHash}}">`, "", 1),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := validateLandingTemplateSource(tc.src); err == nil {
				t.Fatalf("expected validateLandingTemplateSource to reject %s", tc.name)
			}
		})
	}
}

func TestLandingPlatformCountsDistinguishSpecializedAPIs(t *testing.T) {
	portals := append(samplePortals(),
		PortalSummary{ID: "ciga_unam", Name: "CIGA UNAM", Platform: "arcgishub", Scope: "academico", Entity: "UNAM", BaseURL: "https://ciga-coronavirus-mexico-ciga-unam.hub.arcgis.com"},
		PortalSummary{ID: "gema", Name: "GEMA", Platform: "wfs", Scope: "federal", Entity: "Nacional", BaseURL: "https://gema.conahcyt.mx"},
		PortalSummary{ID: "datamexico", Name: "Data México", Platform: "tesseract", Scope: "federal", Entity: "Nacional", BaseURL: "https://www.economia.gob.mx/apidatamexico/tesseract"},
	)
	srv, err := New(Config{
		Name:      "mcp-mexico",
		Version:   "v1.3.0",
		PublicURL: "https://mcp.open-mexico.com",
		Portals:   portals,
	})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	h := srv.HTTPHandler()

	recHTML := httptest.NewRecorder()
	h.ServeHTTP(recHTML, httptest.NewRequest(http.MethodGet, "/", nil))
	if recHTML.Code != http.StatusOK {
		t.Fatalf("GET / status=%d", recHTML.Code)
	}
	htmlBody := recHTML.Body.String()
	if !strings.Contains(htmlBody, "1 portales CKAN v3, 1 DKAN, 1 GeoNode y 3 APIs abiertas especializadas") {
		t.Fatalf("expected specialized API count separated from CKAN in HTML, got snippet: %s", htmlBody)
	}

	recLLMs := httptest.NewRecorder()
	h.ServeHTTP(recLLMs, httptest.NewRequest(http.MethodGet, "/llms.txt", nil))
	if recLLMs.Code != http.StatusOK {
		t.Fatalf("GET /llms.txt status=%d", recLLMs.Code)
	}
	llmsBody := recLLMs.Body.String()
	if !strings.Contains(llmsBody, "6 portales verificados (1 CKAN v3 + 1 DKAN + 1 GeoNode + 3 APIs especializadas)") {
		t.Fatalf("expected specialized API breakdown in /llms.txt, got:\n%s", llmsBody)
	}
	if strings.Contains(htmlBody, "APIs oficiales especializadas <span") {
		t.Fatalf("did not expect optional token APIs card when none are enabled")
	}
	if !strings.Contains(htmlBody, `<option value="">Todas las fuentes (6)</option>`) {
		t.Errorf("expected portal dropdown to count 6 sources when no token APIs are enabled")
	}
	for _, forbidden := range []string{
		`<optgroup label="APIs oficiales especializadas">`,
		`<option value="banxico_sie"`,
		`<option value="inegi_indicadores"`,
		`<option value="inegi_denue"`,
		`<option value="inegi_sakbe"`,
		`data-example-portal="banxico_sie"`,
	} {
		if strings.Contains(htmlBody, forbidden) {
			t.Errorf("did not expect %q when token APIs are disabled", forbidden)
		}
	}

	// Now verify dynamic visibility when all 4 token-authenticated official APIs are enabled.
	srvWithAPIs, err := New(Config{
		Name:                    "mcp-mexico",
		Version:                 "v1.3.0",
		PublicURL:               CanonicalPublicURL,
		Portals:                 portals,
		INEGIDENUEEnabled:       true,
		INEGIIndicadoresEnabled: true,
		INEGISakbeEnabled:       true,
		BanxicoSIEEnabled:       true,
	})
	if err != nil {
		t.Fatalf("New with official APIs failed: %v", err)
	}
	hAPIs := srvWithAPIs.HTTPHandler()

	recHTML2 := httptest.NewRecorder()
	hAPIs.ServeHTTP(recHTML2, httptest.NewRequest(http.MethodGet, "/", nil))
	htmlBody2 := recHTML2.Body.String()
	for _, needle := range []string{
		"APIs oficiales especializadas <span class=\"count-badge\">4</span>",
		`data-total-source-count="10"`,
		`data-tool-count="23"`,
		"10 fuentes oficiales",
		"Herramientas MCP (23 activas):",
		"Banxico SIE — Sistema de Información Económica",
		"INEGI Indicadores v2.0 — Bancos BISE y BIE",
		"INEGI DENUE — Directorio Nacional de Unidades Económicas",
		"INEGI Sakbé v3.1 — Ruteo y Red Nacional de Caminos",
		"Consulta en Banco de México el tipo de cambio FIX actual",
		"Calcula con INEGI Sakbé la ruta en auto",
		`<option value="">Todas las fuentes (10)</option>`,
		`<optgroup label="APIs oficiales especializadas">`,
		`<option value="banxico_sie" data-api-kind="official">Banxico SIE — Sistema de Información Económica</option>`,
		`<option value="inegi_indicadores" data-api-kind="official">INEGI Indicadores v2.0 — Bancos BISE y BIE</option>`,
		`<option value="inegi_denue" data-api-kind="official">INEGI DENUE — Directorio Nacional de Unidades Económicas</option>`,
		`<option value="inegi_sakbe" data-api-kind="official">INEGI Sakbé v3.1 — Ruteo y Red Nacional de Caminos</option>`,
		`data-example-portal="banxico_sie"`,
		`data-example-portal="inegi_indicadores"`,
		`data-example-portal="inegi_denue"`,
		`data-example-portal="inegi_sakbe"`,
	} {
		if !strings.Contains(htmlBody2, needle) {
			t.Errorf("landing HTML with enabled token APIs missing %q", needle)
		}
	}

	// Verify /app.js dispatches official API selections to their dedicated MCP search tools.
	recJS := httptest.NewRecorder()
	hAPIs.ServeHTTP(recJS, httptest.NewRequest(http.MethodGet, "/app.js", nil))
	if recJS.Code != http.StatusOK {
		t.Fatalf("GET /app.js status=%d", recJS.Code)
	}
	jsBody := recJS.Body.String()
	for _, needle := range []string{
		"banxico_buscar_catalogo",
		"inegi_buscar_catalogo_indicadores",
		"denue_buscar",
		"sakbe_buscar_destinos",
		"renderFederatedAllResults",
		"renderOfficialAPIResults",
	} {
		if !strings.Contains(jsBody, needle) {
			t.Errorf("/app.js missing official API search integration %q", needle)
		}
	}

	recLLMs2 := httptest.NewRecorder()
	hAPIs.ServeHTTP(recLLMs2, httptest.NewRequest(http.MethodGet, "/llms.txt", nil))
	llmsBody2 := recLLMs2.Body.String()
	for _, needle := range []string{
		"Fuentes totales habilitadas:** 10 fuentes oficiales (6 portales abiertos + 4 APIs oficiales especializadas)",
		"Herramientas MCP activas:** 23 herramientas de solo lectura",
		"banxico_datos_oportunos",
		"inegi_consultar_indicador",
		"denue_cuantificar",
		"sakbe_calcular_ruta",
		"## APIs oficiales especializadas activas",
	} {
		if !strings.Contains(llmsBody2, needle) {
			t.Errorf("/llms.txt with enabled token APIs missing %q", needle)
		}
	}
}
