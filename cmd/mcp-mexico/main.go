package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/format"
	"github.com/open-mexico/mcp-mexico/internal/server"
	"github.com/open-mexico/mcp-mexico/internal/tools"
)

const defaultMaxRequestBodyBytes int64 = 1 << 20 // 1 MiB

var version = "dev"

type config struct {
	transport           string
	host                string
	port                int
	defaultFormat       format.Format
	datamxURL           string
	httpTimeout         time.Duration
	httpRetries         int
	cacheTTL            time.Duration
	cacheMaxEntries     int
	corsAllowedOrigins  []string
	rateLimitPerSec     float64
	maxRequestBodyBytes int64
	enableMetrics       bool
	enablePprof         bool
	logLevel            slog.Level
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stderr io.Writer) error {
	cfg, err := parseFlags(args, stderr)
	if err != nil {
		return fmt.Errorf("configuración inválida: %w", err)
	}

	// Strictly route all logs to stderr so stdout remains reserved for JSON-RPC in stdio mode.
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{
		Level: cfg.logLevel,
	}))
	slog.SetDefault(logger)

	httpClient := client.New(client.Options{
		Timeout:         cfg.httpTimeout,
		MaxAttempts:     cfg.httpRetries,
		UserAgent:       "mcp-mexico/" + version,
		CacheTTL:        cfg.cacheTTL,
		CacheMaxEntries: cfg.cacheMaxEntries,
		Logger:          logger,
	})

	datamxProvider := tools.NewDataMXProvider(httpClient, cfg.datamxURL, cfg.defaultFormat, logger)

	writeTimeout := max(60*time.Second, cfg.httpTimeout*2)

	srv, err := server.New(server.Config{
		Name:                "mcp-mexico",
		Version:             version,
		Logger:              logger,
		Providers:           []server.ToolProvider{datamxProvider},
		ReadinessCheck:      datamxProvider.CheckHealth,
		HTTPWriteTimeout:    writeTimeout,
		MaxRequestBodyBytes: cfg.maxRequestBodyBytes,
		CORSAllowedOrigins:  cfg.corsAllowedOrigins,
		RateLimitPerSec:     cfg.rateLimitPerSec,
		EnableMetrics:       cfg.enableMetrics,
		EnablePprof:         cfg.enablePprof,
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

	defaultDataMXURL := strings.TrimSpace(os.Getenv("DATAMX_BASE_URL"))
	if defaultDataMXURL == "" {
		defaultDataMXURL = tools.DefaultDataMXBaseURL
	}

	var (
		transport           = fs.String("transport", "stdio", "Transporte MCP: stdio (default) o http")
		host                = fs.String("host", "", "Host de escucha en modo http (default: todas las interfaces)")
		port                = fs.Int("port", 8080, "Puerto de escucha en modo http")
		rawFormat           = fs.String("format", string(format.FormatTOON), "Formato de salida por defecto: toon, json o markdown")
		datamxURL           = fs.String("datamx-url", defaultDataMXURL, "URL base de la instancia CKAN (env: DATAMX_BASE_URL)")
		httpTimeout         = fs.Duration("http-timeout", client.DefaultTimeout, "Timeout por petición HTTP hacia APIs externas")
		httpRetries         = fs.Int("http-retries", client.DefaultMaxAttempts, "Número máximo de intentos HTTP ante errores transitorios (mínimo 1)")
		cacheTTL            = fs.Duration("cache-ttl", client.DefaultCacheTTL, "TTL de la caché en memoria (0 para desactivar)")
		cacheMaxEntries     = fs.Int("cache-max-entries", client.DefaultCacheMaxEntries, "Máximo de entradas en caché LRU (0 para desactivar)")
		corsOrigins         = fs.String("cors-allowed-origins", "", "Orígenes CORS permitidos separados por coma en modo http (vacío = desactivado)")
		rateLimit           = fs.Float64("rate-limit", 0, "Límite de peticiones por segundo por IP en modo http (0 para desactivar)")
		maxRequestBodyBytes = fs.Int64("max-request-body-bytes", defaultMaxRequestBodyBytes, "Tamaño máximo permitido del body HTTP en bytes")
		enableMetrics       = fs.Bool("enable-metrics", false, "Habilita el endpoint GET /metrics (formato Prometheus) en modo http")
		enablePprof         = fs.Bool("enable-pprof", false, "Habilita los endpoints /debug/pprof/ en modo http")
		rawLogLevel         = fs.String("log-level", "info", "Nivel de logging en stderr: debug, info, warn o error")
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
	if *rateLimit < 0 {
		return config{}, fmt.Errorf("--rate-limit no puede ser negativo")
	}
	if *maxRequestBodyBytes <= 0 {
		return config{}, fmt.Errorf("--max-request-body-bytes debe ser mayor que 0")
	}

	outFmt, err := format.Parse(*rawFormat, format.FormatTOON)
	if err != nil {
		return config{}, err
	}

	lvl, err := parseLogLevel(*rawLogLevel)
	if err != nil {
		return config{}, err
	}

	var parsedOrigins []string
	for _, o := range strings.Split(*corsOrigins, ",") {
		if trimmed := strings.TrimSpace(o); trimmed != "" {
			parsedOrigins = append(parsedOrigins, trimmed)
		}
	}

	return config{
		transport:           t,
		host:                strings.TrimSpace(*host),
		port:                *port,
		defaultFormat:       outFmt,
		datamxURL:           strings.TrimSpace(*datamxURL),
		httpTimeout:         *httpTimeout,
		httpRetries:         *httpRetries,
		cacheTTL:            *cacheTTL,
		cacheMaxEntries:     *cacheMaxEntries,
		corsAllowedOrigins:  parsedOrigins,
		rateLimitPerSec:     *rateLimit,
		maxRequestBodyBytes: *maxRequestBodyBytes,
		enableMetrics:       *enableMetrics,
		enablePprof:         *enablePprof,
		logLevel:            lvl,
	}, nil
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
