package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/server"
	"github.com/open-mexico/mcp-mexico/internal/telemetry"
	"github.com/open-mexico/mcp-mexico/internal/tools"
)

const defaultHealthcheckTimeout = 2 * time.Second

var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			// Release signal interception after the first signal so a second SIGINT/SIGTERM forces exit.
			stop()
		case <-done:
		}
	}()
	defer func() {
		close(done)
		stop()
	}()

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

	allowedLoopback := extractExplicitLoopbackHosts(cfg.datamxURL)
	if cfg.inegiDENUEToken != "" {
		allowedLoopback = append(allowedLoopback, extractExplicitLoopbackHosts(cfg.inegiDENUEURL)...)
	}
	if cfg.inegiIndicadoresToken != "" {
		allowedLoopback = append(allowedLoopback, extractExplicitLoopbackHosts(cfg.inegiIndicadoresURL)...)
	}
	if cfg.inegiSakbeToken != "" {
		allowedLoopback = append(allowedLoopback, extractExplicitLoopbackHosts(cfg.inegiSakbeURL)...)
	}
	if cfg.banxicoSIEToken != "" {
		allowedLoopback = append(allowedLoopback, extractExplicitLoopbackHosts(cfg.banxicoSIEURL)...)
	}

	httpClient := client.New(client.Options{
		Timeout:              cfg.httpTimeout,
		MaxAttempts:          cfg.httpRetries,
		UserAgent:            "mcp-mexico/" + version,
		CacheTTL:             cfg.cacheTTL,
		CacheMaxEntries:      cfg.cacheMaxEntries,
		CacheMaxBytes:        cfg.cacheMaxBytes,
		CacheDisabled:        cfg.cacheTTL == 0 || cfg.cacheMaxEntries == 0 || cfg.cacheMaxBytes == 0,
		AllowedLoopbackHosts: allowedLoopback,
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

	portalSummaries := make([]server.PortalSummary, 0, len(portals))
	for _, p := range portals {
		platform := strings.TrimSpace(p.Plataforma)
		if platform == "" {
			platform = tools.PlatformCKAN
		}
		portalSummaries = append(portalSummaries, server.PortalSummary{
			ID:          p.ID,
			Name:        p.Nombre,
			Platform:    platform,
			Scope:       p.Ambito,
			Entity:      p.Entidad,
			BaseURL:     p.BaseURL,
			Description: p.Descripcion,
		})
	}

	providers := []server.ToolProvider{ckanProvider}
	inegiDENUEEnabled := cfg.inegiDENUEToken != ""
	if inegiDENUEEnabled {
		denueProvider := tools.NewINEGIDENUEProvider(httpClient, tools.INEGIDENUEOptions{
			BaseURL:       cfg.inegiDENUEURL,
			Token:         cfg.inegiDENUEToken,
			DefaultFormat: cfg.defaultFormat,
			Logger:        logger,
		})
		providers = append(providers, denueProvider)
		logger.Info("inegi denue provider enabled", "base_url", cfg.inegiDENUEURL)
	}
	inegiIndicadoresEnabled := cfg.inegiIndicadoresToken != ""
	if inegiIndicadoresEnabled {
		indProvider := tools.NewINEGIIndicadoresProvider(httpClient, tools.INEGIIndicadoresOptions{
			BaseURL:       cfg.inegiIndicadoresURL,
			Token:         cfg.inegiIndicadoresToken,
			DefaultFormat: cfg.defaultFormat,
			Logger:        logger,
		})
		providers = append(providers, indProvider)
		logger.Info("inegi indicadores provider enabled", "base_url", cfg.inegiIndicadoresURL)
	}
	inegiSakbeEnabled := cfg.inegiSakbeToken != ""
	if inegiSakbeEnabled {
		sakbeProvider := tools.NewINEGISakbeProvider(httpClient, tools.INEGISakbeOptions{
			BaseURL:       cfg.inegiSakbeURL,
			Token:         cfg.inegiSakbeToken,
			DefaultFormat: cfg.defaultFormat,
			Logger:        logger,
		})
		providers = append(providers, sakbeProvider)
		logger.Info("inegi sakbe provider enabled", "base_url", cfg.inegiSakbeURL)
	}
	banxicoSIEEnabled := cfg.banxicoSIEToken != ""
	if banxicoSIEEnabled {
		bmxProvider := tools.NewBanxicoSIEProvider(httpClient, tools.BanxicoSIEOptions{
			BaseURL:       cfg.banxicoSIEURL,
			Token:         cfg.banxicoSIEToken,
			DefaultFormat: cfg.defaultFormat,
			Logger:        logger,
		})
		providers = append(providers, bmxProvider)
		logger.Info("banxico sie provider enabled", "base_url", cfg.banxicoSIEURL)
	}

	writeTimeout := max(60*time.Second, cfg.httpTimeout*2, cfg.federatedTimeout*2)

	srv, err := server.New(server.Config{
		Name:                    "mcp-mexico",
		Version:                 version,
		PublicURL:               cfg.publicURL,
		Portals:                 portalSummaries,
		INEGIDENUEEnabled:       inegiDENUEEnabled,
		INEGIIndicadoresEnabled: inegiIndicadoresEnabled,
		INEGISakbeEnabled:       inegiSakbeEnabled,
		BanxicoSIEEnabled:       banxicoSIEEnabled,
		Logger:                  logger,
		Providers:               providers,
		ReadinessChecks: map[string]func(context.Context) error{
			"ckan": ckanProvider.CheckHealth,
		},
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
