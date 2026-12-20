package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
	"github.com/open-mexico/mcp-mexico/internal/server"
	"github.com/open-mexico/mcp-mexico/internal/telemetry"
	"github.com/open-mexico/mcp-mexico/internal/tools"
)

const (
	defaultMaxRequestBodyBytes   int64   = 1 << 20 // 1 MiB
	defaultMaxConcurrentRequests int     = 64
	defaultSentrySampleRate      float64 = 0.1
	defaultHealthcheckTimeout            = 2 * time.Second
)

var version = "dev"

type config struct {
	showVersion           bool
	healthcheck           bool
	transport             string
	host                  string
	port                  int
	defaultFormat         format.Format
	datamxURL             string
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

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	cfg, err := parseFlags(args, stderr)
	if err != nil {
		return fmt.Errorf("configuración inválida: %w", err)
	}
	if cfg.showVersion {
		_, err := fmt.Fprintf(stdout, "mcp-mexico %s\n", version)
		return err
	}
	if cfg.healthcheck {
		return runHealthcheck(ctx, cfg.host, cfg.port)
	}

	// Strictly route all logs to stderr so stdout remains reserved for JSON-RPC in stdio mode.
	handlerOpts := &slog.HandlerOptions{Level: cfg.logLevel}
	var logHandler slog.Handler
	if cfg.logFormat == "json" {
		logHandler = slog.NewJSONHandler(stderr, handlerOpts)
	} else {
		logHandler = slog.NewTextHandler(stderr, handlerOpts)
	}
	logger := slog.New(logHandler)
	slog.SetDefault(logger)

	flushSentry, err := telemetry.Init(telemetry.Config{
		DSN:              cfg.sentryDSN,
		Environment:      cfg.sentryEnvironment,
		Release:          version,
		TracesSampleRate: cfg.sentrySampleRate,
		Logger:           logger,
	})
	if err != nil {
		logger.Error("failed to initialize sentry", "error", err)
		return err
	}
	defer flushSentry()

	var upstreamLogHook func(client.UpstreamLogEvent)
	if cfg.upstreamLogFile != "" {
		upstreamWriter, err := telemetry.OpenJSONLWriter(cfg.upstreamLogFile)
		if err != nil {
			logger.Error("failed to open upstream log file", "path", cfg.upstreamLogFile, "error", err)
			return fmt.Errorf("no se pudo abrir --upstream-log-file: %w", err)
		}
		defer func() {
			if closeErr := upstreamWriter.Close(); closeErr != nil {
				logger.Warn("failed to close upstream log file", "path", cfg.upstreamLogFile, "error", closeErr)
			}
		}()
		logger.Info("upstream api jsonl logging enabled", "path", cfg.upstreamLogFile)
		upstreamLogHook = func(ev client.UpstreamLogEvent) {
			if writeErr := upstreamWriter.WriteEvent(ev); writeErr != nil {
				logger.Warn("failed to write upstream log event", "path", cfg.upstreamLogFile, "error", writeErr)
			}
		}
	}

	var queryLogHook func(server.QueryLogEvent)
	if cfg.queryLogFile != "" {
		queryWriter, err := telemetry.OpenJSONLWriter(cfg.queryLogFile)
		if err != nil {
			logger.Error("failed to open query log file", "path", cfg.queryLogFile, "error", err)
			return fmt.Errorf("no se pudo abrir --query-log-file: %w", err)
		}
		defer func() {
			if closeErr := queryWriter.Close(); closeErr != nil {
				logger.Warn("failed to close query log file", "path", cfg.queryLogFile, "error", closeErr)
			}
		}()
		logger.Info("mcp query jsonl logging enabled", "path", cfg.queryLogFile)
		queryLogHook = func(ev server.QueryLogEvent) {
			if writeErr := queryWriter.WriteEvent(ev); writeErr != nil {
				logger.Warn("failed to write query log event", "path", cfg.queryLogFile, "error", writeErr)
			}
		}
	}

	httpClient := client.New(client.Options{
		Timeout:              cfg.httpTimeout,
		MaxAttempts:          cfg.httpRetries,
		UserAgent:            "mcp-mexico/" + version,
		CacheTTL:             cfg.cacheTTL,
		CacheMaxEntries:      cfg.cacheMaxEntries,
		CacheMaxBytes:        cfg.cacheMaxBytes,
		CacheDisabled:        cfg.cacheTTL == 0 || cfg.cacheMaxEntries == 0 || cfg.cacheMaxBytes == 0,
		AllowedLoopbackHosts: extractExplicitLoopbackHosts(cfg.datamxURL),
		Logger:               logger,
		UpstreamLogHook:      upstreamLogHook,
	})

	portals := tools.OverridePortalURL(tools.DefaultPortals(), "datamx", cfg.datamxURL)
	if len(cfg.portalIDs) > 0 {
		var err error
		portals, err = tools.FilterPortals(portals, cfg.portalIDs)
		if err != nil {
			return fmt.Errorf("configuración inválida de portales: %w", err)
		}
	}
	ckanProvider := tools.NewCKANProvider(httpClient, portals, tools.CKANOptions{
		DefaultFormat:    cfg.defaultFormat,
		FederatedTimeout: cfg.federatedTimeout,
		Logger:           logger,
	})

	writeTimeout := max(60*time.Second, cfg.httpTimeout*2, cfg.federatedTimeout*2)

	srv, err := server.New(server.Config{
		Name:                  "mcp-mexico",
		Version:               version,
		Logger:                logger,
		Providers:             []server.ToolProvider{ckanProvider},
		ReadinessCheck:        ckanProvider.CheckHealth,
		HTTPWriteTimeout:      writeTimeout,
		MaxRequestBodyBytes:   cfg.maxRequestBodyBytes,
		MaxConcurrentRequests: cfg.maxConcurrentRequests,
		CORSAllowedOrigins:    cfg.corsAllowedOrigins,
		RateLimitPerSec:       cfg.rateLimitPerSec,
		TrustedProxies:        cfg.trustedProxies,
		QueryLogHook:          queryLogHook,
	})
	if err != nil {
		logger.Error("failed to initialize mcp server", "error", err)
		return err
	}

	switch cfg.transport {
	case "stdio":
		err = srv.RunStdio(ctx)
	case "http":
		addr := net.JoinHostPort(cfg.host, strconv.Itoa(cfg.port))
		err = srv.RunHTTP(ctx, addr)
	default:
		err = fmt.Errorf("transporte no soportado %q; usa stdio o http", cfg.transport)
	}

	if err != nil {
		logger.Error("server exited with error", "error", err)
		return err
	}
	return nil
}

func parseFlags(args []string, output io.Writer) (config, error) {
	fs := flag.NewFlagSet("mcp-mexico", flag.ContinueOnError)
	if output == nil {
		output = os.Stderr
	}
	fs.SetOutput(output)

	defaultTransport := envOrDefault("MCP_TRANSPORT", "stdio")
	defaultHost := strings.TrimSpace(os.Getenv("MCP_HOST"))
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
		rawFormat             = fs.String("format", defaultFormat, "Formato de salida por defecto: toon, json o markdown (env: MCP_FORMAT)")
		datamxURL             = fs.String("datamx-url", defaultDataMXURL, "URL base de la instancia CKAN principal datamx (env: DATAMX_BASE_URL)")
		rawPortals            = fs.String("portals", defaultPortalsRaw, "IDs de portales CKAN a habilitar separados por coma (env: MCP_PORTALS; vacío = todos los portales)")
		federatedTimeout      = fs.Duration("federated-timeout", tools.DefaultFederatedTimeout, "Timeout máximo para búsquedas y resoluciones federadas en múltiples portales")
		httpTimeout           = fs.Duration("http-timeout", client.DefaultTimeout, "Timeout por petición HTTP hacia APIs externas")
		httpRetries           = fs.Int("http-retries", client.DefaultMaxAttempts, "Número máximo de intentos HTTP ante errores transitorios (mínimo 1)")
		cacheTTL              = fs.Duration("cache-ttl", client.DefaultCacheTTL, "TTL de la caché en memoria (0 para desactivar)")
		cacheMaxEntries       = fs.Int("cache-max-entries", client.DefaultCacheMaxEntries, "Máximo de entradas en caché LRU (0 para desactivar)")
		cacheMaxBytes         = fs.Int64("cache-max-bytes", client.DefaultCacheMaxBytes, "Presupuesto máximo de memoria en bytes para la caché LRU (0 para desactivar)")
		corsOrigins           = fs.String("cors-allowed-origins", "", "Orígenes CORS permitidos separados por coma en modo http (vacío = solo same-origin/sin Origin)")
		rateLimit             = fs.Float64("rate-limit", 0, "Límite de peticiones por segundo por IP en modo http (0 para desactivar)")
		trustedProxiesRaw     = fs.String("trusted-proxies", "", "CIDRs o IPs de proxies confiables separados por coma para leer X-Forwarded-For")
		maxRequestBodyBytes   = fs.Int64("max-request-body-bytes", defaultMaxRequestBodyBytes, "Tamaño máximo permitido del body HTTP y líneas stdio en bytes")
		maxConcurrentRequests = fs.Int("max-concurrent-requests", defaultMaxConcurrentRequests, "Máximo de peticiones HTTP concurrentes en /mcp")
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
			parsedOrigins = append(parsedOrigins, trimmed)
		}
	}

	return config{
		showVersion:           *showVersion,
		healthcheck:           *showHealthcheck,
		transport:             t,
		host:                  strings.TrimSpace(*host),
		port:                  *port,
		defaultFormat:         outFmt,
		datamxURL:             validatedURL,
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

func runHealthcheck(ctx context.Context, host string, port int) error {
	targetHost := strings.TrimSpace(host)
	if targetHost == "" || targetHost == "0.0.0.0" || targetHost == "::" {
		targetHost = "127.0.0.1"
	}
	targetURL := "http://" + net.JoinHostPort(targetHost, strconv.Itoa(port)) + "/healthz"

	checkCtx, cancel := context.WithTimeout(ctx, defaultHealthcheckTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(checkCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return fmt.Errorf("healthcheck: solicitud inválida: %w", err)
	}
	hc := &http.Client{Timeout: defaultHealthcheckTimeout}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("healthcheck falló en %s: %w", targetURL, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck devolvió HTTP %d en %s", resp.StatusCode, targetURL)
	}
	return nil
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
