package main

import (
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
	"github.com/open-mexico/mcp-mexico/internal/server"
	"github.com/open-mexico/mcp-mexico/internal/tools"
)

const (
	defaultSentrySampleRate float64 = 0.1
)

type config struct {
	showVersion           bool
	healthcheck           bool
	transport             string
	host                  string
	port                  int
	publicURL             string
	defaultFormat         format.Format
	datamxURL             string
	inegiToken            string
	inegiDENUEToken       string
	inegiDENUEURL         string
	inegiIndicadoresToken string
	inegiIndicadoresURL   string
	inegiSakbeToken       string
	inegiSakbeURL         string
	banxicoSIEToken       string
	banxicoSIEURL         string
	portalIDs             []string
	federatedTimeout      time.Duration
	httpTimeout           time.Duration
	httpRetries           int
	cacheTTL              time.Duration
	cacheMaxEntries       int
	cacheMaxBytes         int64
	corsAllowedOrigins    []string
	rateLimitPerSec       float64
	trustedProxies        []netip.Prefix
	maxRequestBodyBytes   int64
	maxConcurrentRequests int
	sentryDSN             string
	sentryEnvironment     string
	sentrySampleRate      float64
	logLevel              slog.Level
	logFormat             string
	queryLogFile          string
	upstreamLogFile       string
}

func parseFlags(args []string, output io.Writer) (config, error) {
	fs := flag.NewFlagSet("mcp-mexico", flag.ContinueOnError)
	if output == nil {
		output = os.Stderr
	}
	fs.SetOutput(output)

	defaultTransport := envOrDefault("MCP_TRANSPORT", "stdio")
	defaultHost := strings.TrimSpace(os.Getenv("MCP_HOST"))
	defaultPublicURL := strings.TrimSpace(os.Getenv("MCP_PUBLIC_URL"))
	defaultFormat := envOrDefault("MCP_FORMAT", string(format.FormatTOON))
	defaultLogLevel := envOrDefault("MCP_LOG_LEVEL", "info")
	defaultLogFormat := envOrDefault("MCP_LOG_FORMAT", "text")
	defaultQueryLogFile := strings.TrimSpace(os.Getenv("MCP_QUERY_LOG_FILE"))
	defaultUpstreamLogFile := strings.TrimSpace(os.Getenv("MCP_UPSTREAM_LOG_FILE"))

	defaultPort := 8080
	if rawPort := strings.TrimSpace(os.Getenv("PORT")); rawPort != "" {
		parsedPort, err := strconv.Atoi(rawPort)
		if err != nil || parsedPort < 1 || parsedPort > 65535 {
			return config{}, fmt.Errorf("valor inválido para PORT: %q (debe estar entre 1 y 65535)", rawPort)
		}
		defaultPort = parsedPort
	}
	defaultDataMXURL := strings.TrimSpace(os.Getenv("DATAMX_BASE_URL"))
	if defaultDataMXURL == "" {
		defaultDataMXURL = tools.DefaultDataMXBaseURL
	}
	defaultINEGIToken := strings.TrimSpace(os.Getenv("INEGI_TOKEN"))
	defaultINEGIDENUEToken := strings.TrimSpace(os.Getenv("INEGI_DENUE_TOKEN"))
	defaultINEGIDENUEURL := strings.TrimSpace(os.Getenv("INEGI_DENUE_BASE_URL"))
	if defaultINEGIDENUEURL == "" {
		defaultINEGIDENUEURL = tools.DefaultINEGIDENUEBaseURL
	}
	defaultINEGIIndicadoresToken := strings.TrimSpace(os.Getenv("INEGI_INDICADORES_TOKEN"))
	defaultINEGIIndicadoresURL := strings.TrimSpace(os.Getenv("INEGI_INDICADORES_BASE_URL"))
	if defaultINEGIIndicadoresURL == "" {
		defaultINEGIIndicadoresURL = tools.DefaultINEGIIndicadoresBaseURL
	}
	defaultINEGISakbeToken := strings.TrimSpace(os.Getenv("INEGI_SAKBE_TOKEN"))
	defaultINEGISakbeURL := strings.TrimSpace(os.Getenv("INEGI_SAKBE_BASE_URL"))
	if defaultINEGISakbeURL == "" {
		defaultINEGISakbeURL = tools.DefaultINEGISakbeBaseURL
	}
	defaultBanxicoSIEToken := strings.TrimSpace(os.Getenv("BANXICO_SIE_TOKEN"))
	defaultBanxicoSIEURL := strings.TrimSpace(os.Getenv("BANXICO_SIE_BASE_URL"))
	if defaultBanxicoSIEURL == "" {
		defaultBanxicoSIEURL = tools.DefaultBanxicoSIEBaseURL
	}
	defaultPortalsRaw := strings.TrimSpace(os.Getenv("MCP_PORTALS"))
	defaultSentryDSN := strings.TrimSpace(os.Getenv("SENTRY_DSN"))
	defaultSentryEnv := strings.TrimSpace(os.Getenv("SENTRY_ENVIRONMENT"))
	if defaultSentryEnv == "" {
		defaultSentryEnv = "production"
	}
	defaultSampleRate := defaultSentrySampleRate
	if rawRate := strings.TrimSpace(os.Getenv("SENTRY_TRACES_SAMPLE_RATE")); rawRate != "" {
		parsedRate, err := strconv.ParseFloat(rawRate, 64)
		if err != nil {
			return config{}, fmt.Errorf("valor inválido para SENTRY_TRACES_SAMPLE_RATE: %q", rawRate)
		}
		defaultSampleRate = parsedRate
	}

	var (
		showVersion           = fs.Bool("version", false, "Muestra la versión del servidor y termina")
		showHealthcheck       = fs.Bool("healthcheck", false, "Verifica /healthz del servidor HTTP local y termina con código 0 o 1")
		transport             = fs.String("transport", defaultTransport, "Transporte MCP: stdio (default) o http (env: MCP_TRANSPORT)")
		host                  = fs.String("host", defaultHost, "Host de escucha en modo http (env: MCP_HOST; default: todas las interfaces)")
		port                  = fs.Int("port", defaultPort, "Puerto de escucha en modo http (env: PORT)")
		rawPublicURL          = fs.String("public-url", defaultPublicURL, "URL pública base del servidor para la página raíz, canonical, sitemap y snippets de instalación (ej. https://mcp.open-mexico.com; env: MCP_PUBLIC_URL; vacío = autodetectar)")
		rawFormat             = fs.String("format", defaultFormat, "Formato de salida por defecto: toon, json o markdown (env: MCP_FORMAT)")
		datamxURL             = fs.String("datamx-url", defaultDataMXURL, "URL base de la instancia CKAN principal datamx (env: DATAMX_BASE_URL)")
		inegiToken            = fs.String("inegi-token", defaultINEGIToken, "Token compartido del Portal de Desarrolladores del INEGI que habilita tanto DENUE v1 como Indicadores v2.0 BISE/BIE (env: INEGI_TOKEN; vacío = desactivado)")
		inegiDENUEToken       = fs.String("inegi-denue-token", defaultINEGIDENUEToken, "Override opcional de token específico para la API INEGI DENUE v1 (env: INEGI_DENUE_TOKEN; vacío = usa INEGI_TOKEN si existe)")
		inegiDENUEURL         = fs.String("inegi-denue-url", defaultINEGIDENUEURL, "URL base de la API INEGI DENUE v1 (env: INEGI_DENUE_BASE_URL)")
		inegiIndicadoresToken = fs.String("inegi-indicadores-token", defaultINEGIIndicadoresToken, "Override opcional de token específico para la API INEGI Indicadores v2.0 BISE/BIE (env: INEGI_INDICADORES_TOKEN; vacío = usa INEGI_TOKEN si existe)")
		inegiIndicadoresURL   = fs.String("inegi-indicadores-url", defaultINEGIIndicadoresURL, "URL base de la API INEGI Indicadores v2.0 (env: INEGI_INDICADORES_BASE_URL)")
		inegiSakbeToken       = fs.String("inegi-sakbe-token", defaultINEGISakbeToken, "Token gratuito independiente de la API INEGI Ruteo Sakbé v3.1 para habilitar herramientas sakbe_* (env: INEGI_SAKBE_TOKEN; vacío = desactivado)")
		inegiSakbeURL         = fs.String("inegi-sakbe-url", defaultINEGISakbeURL, "URL base de la API INEGI Sakbé v3.1 (env: INEGI_SAKBE_BASE_URL)")
		banxicoSIEToken       = fs.String("banxico-sie-token", defaultBanxicoSIEToken, "Token gratuito Bmx-Token de la API SIE v1 de Banco de México para habilitar herramientas banxico_* (env: BANXICO_SIE_TOKEN; vacío = desactivado)")
		banxicoSIEURL         = fs.String("banxico-sie-url", defaultBanxicoSIEURL, "URL base de la API SIE v1 de Banco de México (env: BANXICO_SIE_BASE_URL)")
		rawPortals            = fs.String("portals", defaultPortalsRaw, "IDs de fuentes de datos abiertos a habilitar separados por coma (env: MCP_PORTALS; vacío = todas las fuentes activas)")
		federatedTimeout      = fs.Duration("federated-timeout", tools.DefaultFederatedTimeout, "Timeout máximo para búsquedas y resoluciones federadas en múltiples portales")
		httpTimeout           = fs.Duration("http-timeout", client.DefaultTimeout, "Timeout por petición HTTP hacia APIs externas")
		httpRetries           = fs.Int("http-retries", client.DefaultMaxAttempts, "Número máximo de intentos HTTP ante errores transitorios (mínimo 1)")
		cacheTTL              = fs.Duration("cache-ttl", client.DefaultCacheTTL, "TTL de la caché en memoria (0 para desactivar)")
		cacheMaxEntries       = fs.Int("cache-max-entries", client.DefaultCacheMaxEntries, "Máximo de entradas en caché LRU (0 para desactivar)")
		cacheMaxBytes         = fs.Int64("cache-max-bytes", client.DefaultCacheMaxBytes, "Presupuesto máximo de memoria en bytes para la caché LRU (0 para desactivar)")
		corsOrigins           = fs.String("cors-allowed-origins", "", "Orígenes CORS permitidos separados por coma en modo http (vacío = solo same-origin/sin Origin)")
		rateLimit             = fs.Float64("rate-limit", 0, "Límite de peticiones por segundo por IP en modo http (0 para desactivar)")
		trustedProxiesRaw     = fs.String("trusted-proxies", "", "CIDRs o IPs de proxies confiables separados por coma para leer X-Forwarded-For")
		maxRequestBodyBytes   = fs.Int64("max-request-body-bytes", server.DefaultMaxRequestBodyBytes, "Tamaño máximo permitido del body HTTP y líneas stdio en bytes")
		maxConcurrentRequests = fs.Int("max-concurrent-requests", server.DefaultMaxConcurrentRequests, "Máximo de peticiones HTTP concurrentes en /mcp")
		sentryDSN             = fs.String("sentry-dsn", defaultSentryDSN, "DSN de Sentry para errores, panics y tracing (env: SENTRY_DSN; vacío = desactivado)")
		sentryEnv             = fs.String("sentry-environment", defaultSentryEnv, "Entorno reportado a Sentry (env: SENTRY_ENVIRONMENT)")
		sentrySampleRate      = fs.Float64("sentry-traces-sample-rate", defaultSampleRate, "Tasa de muestreo de traces en Sentry entre 0 y 1 (env: SENTRY_TRACES_SAMPLE_RATE)")
		rawLogLevel           = fs.String("log-level", defaultLogLevel, "Nivel de logging en stderr: debug, info, warn o error (env: MCP_LOG_LEVEL)")
		rawLogFormat          = fs.String("log-format", defaultLogFormat, "Formato de logging en stderr: text o json (env: MCP_LOG_FORMAT)")
		queryLogFile          = fs.String("query-log-file", defaultQueryLogFile, "Archivo JSONL para registrar entradas y salidas MCP en desarrollo (env: MCP_QUERY_LOG_FILE; vacío = desactivado)")
		upstreamLogFile       = fs.String("upstream-log-file", defaultUpstreamLogFile, "Archivo JSONL para registrar peticiones y respuestas a APIs externas en desarrollo (env: MCP_UPSTREAM_LOG_FILE; vacío = desactivado)")
	)

	if err := fs.Parse(args); err != nil {
		return config{}, err
	}

	t := strings.ToLower(strings.TrimSpace(*transport))
	if t != "stdio" && t != "http" {
		return config{}, fmt.Errorf("valor inválido para --transport: %q (usa stdio o http)", *transport)
	}
	if *port < 1 || *port > 65535 {
		return config{}, fmt.Errorf("valor inválido para --port: %d (debe estar entre 1 y 65535)", *port)
	}
	validatedURL, err := validateBaseURL(*datamxURL)
	if err != nil {
		return config{}, fmt.Errorf("valor inválido para --datamx-url: %w", err)
	}
	validatedINEGIDENUEURL, err := validateBaseURL(*inegiDENUEURL)
	if err != nil {
		return config{}, fmt.Errorf("valor inválido para --inegi-denue-url: %w", err)
	}
	validatedINEGIIndicadoresURL, err := validateBaseURL(*inegiIndicadoresURL)
	if err != nil {
		return config{}, fmt.Errorf("valor inválido para --inegi-indicadores-url: %w", err)
	}
	validatedINEGISakbeURL, err := validateBaseURL(*inegiSakbeURL)
	if err != nil {
		return config{}, fmt.Errorf("valor inválido para --inegi-sakbe-url: %w", err)
	}
	validatedBanxicoSIEURL, err := validateBaseURL(*banxicoSIEURL)
	if err != nil {
		return config{}, fmt.Errorf("valor inválido para --banxico-sie-url: %w", err)
	}

	trimmedINEGIToken := strings.TrimSpace(*inegiToken)
	if err := tools.ValidateINEGIToken(trimmedINEGIToken); err != nil {
		return config{}, fmt.Errorf("valor inválido para --inegi-token: %w", err)
	}
	trimmedDENUEToken := strings.TrimSpace(*inegiDENUEToken)
	if err := tools.ValidateINEGIDENUEToken(trimmedDENUEToken); err != nil {
		return config{}, fmt.Errorf("valor inválido para --inegi-denue-token: %w", err)
	}
	trimmedIndicadoresToken := strings.TrimSpace(*inegiIndicadoresToken)
	if err := tools.ValidateINEGIIndicadoresToken(trimmedIndicadoresToken); err != nil {
		return config{}, fmt.Errorf("valor inválido para --inegi-indicadores-token: %w", err)
	}
	trimmedSakbeToken := strings.TrimSpace(*inegiSakbeToken)
	if err := tools.ValidateINEGISakbeToken(trimmedSakbeToken); err != nil {
		return config{}, fmt.Errorf("valor inválido para --inegi-sakbe-token: %w", err)
	}
	trimmedBanxicoToken := strings.TrimSpace(*banxicoSIEToken)
	if err := tools.ValidateBanxicoSIEToken(trimmedBanxicoToken); err != nil {
		return config{}, fmt.Errorf("valor inválido para --banxico-sie-token: %w", err)
	}

	resolvedDENUEToken := trimmedDENUEToken
	if resolvedDENUEToken == "" {
		resolvedDENUEToken = trimmedINEGIToken
	}
	resolvedIndicadoresToken := trimmedIndicadoresToken
	if resolvedIndicadoresToken == "" {
		resolvedIndicadoresToken = trimmedINEGIToken
	}
	var validatedPublicURL string
	if trimmedPublicURL := strings.TrimSpace(*rawPublicURL); trimmedPublicURL != "" {
		validatedPublicURL, err = validateBaseURL(trimmedPublicURL)
		if err != nil {
			return config{}, fmt.Errorf("valor inválido para --public-url: %w", err)
		}
	}
	var portalIDs []string
	if trimmedPortals := strings.TrimSpace(*rawPortals); trimmedPortals != "" {
		rawIDs := strings.Split(trimmedPortals, ",")
		filtered, err := tools.FilterPortals(tools.DefaultPortals(), rawIDs)
		if err != nil {
			return config{}, fmt.Errorf("valor inválido para --portals: %w", err)
		}
		portalIDs = tools.ValidPortalIDs(filtered)
	}
	if *federatedTimeout <= 0 {
		return config{}, fmt.Errorf("--federated-timeout debe ser mayor que 0")
	}
	if *httpTimeout <= 0 {
		return config{}, fmt.Errorf("--http-timeout debe ser mayor que 0")
	}
	if *httpRetries < 1 {
		return config{}, fmt.Errorf("--http-retries debe ser al menos 1")
	}
	if *cacheTTL < 0 {
		return config{}, fmt.Errorf("--cache-ttl no puede ser negativo")
	}
	if *cacheMaxEntries < 0 {
		return config{}, fmt.Errorf("--cache-max-entries no puede ser negativo")
	}
	if *cacheMaxBytes < 0 {
		return config{}, fmt.Errorf("--cache-max-bytes no puede ser negativo")
	}
	if *rateLimit < 0 {
		return config{}, fmt.Errorf("--rate-limit no puede ser negativo")
	}
	if *maxRequestBodyBytes <= 0 {
		return config{}, fmt.Errorf("--max-request-body-bytes debe ser mayor que 0")
	}
	if *maxConcurrentRequests < 1 {
		return config{}, fmt.Errorf("--max-concurrent-requests debe ser al menos 1")
	}
	if *sentrySampleRate < 0 || *sentrySampleRate > 1 {
		return config{}, fmt.Errorf("--sentry-traces-sample-rate debe estar entre 0 y 1")
	}

	trustedProxies, err := parseTrustedProxies(*trustedProxiesRaw)
	if err != nil {
		return config{}, err
	}

	outFmt, err := format.Parse(*rawFormat, format.FormatTOON)
	if err != nil {
		return config{}, err
	}

	lvl, err := parseLogLevel(*rawLogLevel)
	if err != nil {
		return config{}, err
	}

	logFmt := strings.ToLower(strings.TrimSpace(*rawLogFormat))
	if logFmt != "text" && logFmt != "json" {
		return config{}, fmt.Errorf("valor inválido para --log-format: %q (usa text o json)", *rawLogFormat)
	}

	var parsedOrigins []string
	for _, o := range strings.Split(*corsOrigins, ",") {
		if trimmed := strings.TrimSpace(o); trimmed != "" {
			normOrigin, err := server.ValidateCORSOrigin(trimmed)
			if err != nil {
				return config{}, fmt.Errorf("valor inválido en --cors-allowed-origins: %w", err)
			}
			parsedOrigins = append(parsedOrigins, normOrigin)
		}
	}

	return config{
		showVersion:           *showVersion,
		healthcheck:           *showHealthcheck,
		transport:             t,
		host:                  strings.TrimSpace(*host),
		port:                  *port,
		publicURL:             validatedPublicURL,
		defaultFormat:         outFmt,
		datamxURL:             validatedURL,
		inegiToken:            trimmedINEGIToken,
		inegiDENUEToken:       resolvedDENUEToken,
		inegiDENUEURL:         validatedINEGIDENUEURL,
		inegiIndicadoresToken: resolvedIndicadoresToken,
		inegiIndicadoresURL:   validatedINEGIIndicadoresURL,
		inegiSakbeToken:       trimmedSakbeToken,
		inegiSakbeURL:         validatedINEGISakbeURL,
		banxicoSIEToken:       trimmedBanxicoToken,
		banxicoSIEURL:         validatedBanxicoSIEURL,
		portalIDs:             portalIDs,
		federatedTimeout:      *federatedTimeout,
		httpTimeout:           *httpTimeout,
		httpRetries:           *httpRetries,
		cacheTTL:              *cacheTTL,
		cacheMaxEntries:       *cacheMaxEntries,
		cacheMaxBytes:         *cacheMaxBytes,
		corsAllowedOrigins:    parsedOrigins,
		rateLimitPerSec:       *rateLimit,
		trustedProxies:        trustedProxies,
		maxRequestBodyBytes:   *maxRequestBodyBytes,
		maxConcurrentRequests: *maxConcurrentRequests,
		sentryDSN:             strings.TrimSpace(*sentryDSN),
		sentryEnvironment:     strings.TrimSpace(*sentryEnv),
		sentrySampleRate:      *sentrySampleRate,
		logLevel:              lvl,
		logFormat:             logFmt,
		queryLogFile:          strings.TrimSpace(*queryLogFile),
		upstreamLogFile:       strings.TrimSpace(*upstreamLogFile),
	}, nil
}

func validateBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("URL malformada")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("esquema no soportado %q (usa http o https)", u.Scheme)
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return "", fmt.Errorf("falta el host")
	}
	if u.User != nil {
		return "", fmt.Errorf("la URL no debe contener credenciales embebidas")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func parseTrustedProxies(raw string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range strings.Split(raw, ",") {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		if prefix, err := netip.ParsePrefix(trimmed); err == nil {
			out = append(out, prefix.Masked())
			continue
		}
		if addr, err := netip.ParseAddr(trimmed); err == nil {
			addr = addr.Unmap()
			out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		return nil, fmt.Errorf("valor inválido en --trusted-proxies: %q (usa IP o CIDR)", trimmed)
	}
	return out, nil
}

func parseLogLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("valor inválido para --log-level: %q (usa debug, info, warn o error)", raw)
	}
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// extractExplicitLoopbackHosts returns the exact host:port when the operator explicitly
// configures a loopback base URL (e.g. for local mocks or smoke tests), keeping SSRF
// protection active for all other hosts and ports.
func extractExplicitLoopbackHosts(rawURL string) []string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil
	}
	hostname := strings.ToLower(strings.TrimSpace(u.Hostname()))
	isLoopback := hostname == "localhost"
	if !isLoopback {
		if addr, err := netip.ParseAddr(hostname); err == nil {
			isLoopback = addr.Unmap().IsLoopback()
		}
	}
	if !isLoopback {
		return nil
	}
	port := u.Port()
	if port == "" {
		if strings.EqualFold(u.Scheme, "https") {
			port = "443"
		} else {
			port = "80"
		}
	}
	return []string{net.JoinHostPort(hostname, port)}
}
