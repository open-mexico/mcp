package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/client"
)

const (
	defaultShutdownTimeout     = 10 * time.Second
	defaultReadHeaderTime      = 10 * time.Second
	defaultHTTPWriteTimeout    = 60 * time.Second
	defaultHTTPIdleTimeout     = 60 * time.Second
	defaultMaxHeaderBytes      = 64 << 10 // 64 KiB
	defaultMaxRequestBodyBytes = 1 << 20  // 1 MiB
	defaultReadinessTimeout    = 3 * time.Second

	defaultInstructions = "Servidor MCP de datos abiertos de México (datamx.io / CKAN v3). Flujo recomendado: (1) usa buscar_conjuntos_datos para descubrir datasets (usa hay_mas y siguiente_inicio para paginar), (2) usa obtener_conjunto_datos con el UUID o slug para ver metadatos y recursos (usa max_recursos si el dataset tiene muchos), y (3) usa previsualizar_recurso con el recurso_id para leer muestras de datos tabulares (DataStore, CSV, TSV, JSON o GeoJSON). El formato por defecto es toon (compacto); puedes pedir json o markdown con el parámetro formato."
)

type httpReqCtxKey struct{}

// ToolProvider registers one logical group of MCP tools (e.g. datamx.io, INEGI, Banxico).
type ToolProvider interface {
	Register(s *mcp.Server) error
}

// Config configures the MCP server instance.
type Config struct {
	Name                string
	Version             string
	Instructions        string
	Logger              *slog.Logger
	Providers           []ToolProvider
	ReadinessCheck      func(ctx context.Context) error
	HTTPWriteTimeout    time.Duration
	MaxRequestBodyBytes int64
	CORSAllowedOrigins  []string
	RateLimitPerSec     float64
	EnableMetrics       bool
	EnablePprof         bool
}

// Server wraps an MCP server with stdio and stateless Streamable HTTP transports.
type Server struct {
	name                string
	version             string
	logger              *slog.Logger
	mcp                 *mcp.Server
	readinessCheck      func(ctx context.Context) error
	httpWriteTimeout    time.Duration
	maxRequestBodyBytes int64
	corsAllowedOrigins  []string
	rateLimiter         *ipRateLimiter
	metrics             *Metrics
	enableMetrics       bool
	enablePprof         bool
}

// New constructs an MCP server and registers all configured tool providers.
func New(cfg Config) (*Server, error) {
	name := cfg.Name
	if name == "" {
		name = "mcp-mexico"
	}
	version := cfg.Version
	if version == "" {
		version = "dev"
	}
	instructions := cfg.Instructions
	if instructions == "" {
		instructions = defaultInstructions
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	writeTimeout := cfg.HTTPWriteTimeout
	if writeTimeout <= 0 {
		writeTimeout = defaultHTTPWriteTimeout
	}
	maxBody := cfg.MaxRequestBodyBytes
	if maxBody <= 0 {
		maxBody = defaultMaxRequestBodyBytes
	}

	var limiter *ipRateLimiter
	if cfg.RateLimitPerSec > 0 {
		limiter = newIPRateLimiter(cfg.RateLimitPerSec)
	}

	mcpSrv := mcp.NewServer(&mcp.Implementation{
		Name:    name,
		Version: version,
	}, &mcp.ServerOptions{
		Instructions: instructions,
		Logger:       logger,
	})

	srv := &Server{
		name:                name,
		version:             version,
		logger:              logger,
		mcp:                 mcpSrv,
		readinessCheck:      cfg.ReadinessCheck,
		httpWriteTimeout:    writeTimeout,
		maxRequestBodyBytes: maxBody,
		corsAllowedOrigins:  cfg.CORSAllowedOrigins,
		rateLimiter:         limiter,
		metrics:             newMetrics(),
		enableMetrics:       cfg.EnableMetrics,
		enablePprof:         cfg.EnablePprof,
	}

	mcpSrv.AddReceivingMiddleware(srv.observabilityAndCancelMiddleware)

	for _, provider := range cfg.Providers {
		if provider == nil {
			continue
		}
		if err := provider.Register(mcpSrv); err != nil {
			return nil, fmt.Errorf("register tool provider: %w", err)
		}
	}

	return srv, nil
}

// observabilityAndCancelMiddleware propagates HTTP client disconnects into handler contexts
// across all MCP protocol versions (the SDK's built-in flag only covers >= 2026-07-28)
// and emits structured per-call logs/metrics to stderr.
func (s *Server) observabilityAndCancelMiddleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		callCtx := ctx
		var cancel context.CancelCauseFunc
		var stop func() bool

		if httpReqCtx, ok := ctx.Value(httpReqCtxKey{}).(context.Context); ok && httpReqCtx != nil {
			callCtx, cancel = context.WithCancelCause(ctx)
			stop = context.AfterFunc(httpReqCtx, func() {
				cancel(context.Cause(httpReqCtx))
			})
			defer func() {
				stop()
				cancel(nil)
			}()
		}

		if method != "tools/call" {
			return next(callCtx, method, req)
		}

		var tel *client.CacheTelemetry
		callCtx, tel = client.WithCacheTelemetry(callCtx)

		toolName := "unknown"
		if ctr, ok := req.(*mcp.CallToolRequest); ok && ctr.Params != nil && ctr.Params.Name != "" {
			toolName = ctr.Params.Name
		}

		start := time.Now()
		res, err := next(callCtx, method, req)
		dur := time.Since(start)

		isErr := err != nil
		if ctrRes, ok := res.(*mcp.CallToolResult); ok && ctrRes != nil && ctrRes.IsError {
			isErr = true
		}

		s.metrics.recordTool(toolName, dur, isErr, tel.Hits(), tel.Misses())
		s.logger.Info("mcp tool call",
			"tool", toolName,
			"duration_ms", dur.Milliseconds(),
			"is_error", isErr,
			"cache_hit", tel.Hit(),
			"cache_hits", tel.Hits(),
			"cache_misses", tel.Misses(),
			"canceled", callCtx.Err() != nil,
		)

		return res, err
	}
}

// MCPServer returns the underlying SDK MCP server instance.
func (s *Server) MCPServer() *mcp.Server {
	return s.mcp
}

// HTTPHandler returns an http.Handler serving /mcp (stateless Streamable HTTP), /healthz,
// /readyz, and optional /metrics and /debug/pprof/ endpoints.
func (s *Server) HTTPHandler() http.Handler {
	mux := http.NewServeMux()

	mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return s.mcp
	}, &mcp.StreamableHTTPOptions{
		Logger:                       s.logger,
		Stateless:                    true,
		PropagateRequestCancellation: true,
		MaxRequestBodyBytes:          s.maxRequestBodyBytes,
	})

	wrappedMCP := s.wrapMCPHTTP(mcpHandler)
	mux.Handle("/mcp", corsMiddleware(s.corsAllowedOrigins, wrappedMCP))
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("GET /readyz", s.handleReadyz)

	if s.enableMetrics {
		mux.Handle("GET /metrics", s.metrics)
	}
	if s.enablePprof {
		mux.HandleFunc("GET /debug/pprof/", pprof.Index)
		mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
		mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
		mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
		mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	}

	return mux
}

func (s *Server) wrapMCPHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.rateLimiter != nil && !s.rateLimiter.allow(clientIP(r)) {
			s.metrics.recordHTTP429()
			s.logger.Warn("rate limit exceeded", "remote_addr", r.RemoteAddr, "path", r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error": "límite de solicitudes excedido; intenta nuevamente en unos segundos",
			})
			return
		}

		// Store the HTTP request context so receiving middleware can cancel handlers
		// even on protocol versions where jsonrpc2 suppresses root context cancellation.
		r = r.WithContext(context.WithValue(r.Context(), httpReqCtxKey{}, r.Context()))
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		if rec.status == http.StatusRequestEntityTooLarge {
			s.metrics.recordHTTP413()
			s.logger.Warn("request body too large",
				"remote_addr", r.RemoteAddr,
				"content_length", r.ContentLength,
				"max_bytes", s.maxRequestBodyBytes,
			)
		}
	})
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "ok",
		"name":    s.name,
		"version": s.version,
	})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.readinessCheck != nil {
		ctx, cancel := context.WithTimeout(r.Context(), defaultReadinessTimeout)
		defer cancel()
		if err := s.readinessCheck(ctx); err != nil {
			s.logger.Warn("readiness check failed", "error", err)
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"status":  "not_ready",
				"name":    s.name,
				"version": s.version,
				"error":   "upstream no disponible",
			})
			return
		}
	}
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "ready",
		"name":    s.name,
		"version": s.version,
	})
}

// RunHTTP runs the stateless Streamable HTTP MCP server on addr with graceful shutdown on ctx cancellation.
func (s *Server) RunHTTP(ctx context.Context, addr string) error {
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           s.HTTPHandler(),
		ReadHeaderTimeout: defaultReadHeaderTime,
		WriteTimeout:      s.httpWriteTimeout,
		IdleTimeout:       defaultHTTPIdleTimeout,
		MaxHeaderBytes:    defaultMaxHeaderBytes,
	}

	errCh := make(chan error, 1)
	go func() {
		s.logger.Info("starting mcp server",
			"transport", "http",
			"addr", addr,
			"endpoint", "/mcp",
			"healthz", "/healthz",
			"readyz", "/readyz",
			"metrics", s.enableMetrics,
			"pprof", s.enablePprof,
			"name", s.name,
			"version", s.version,
		)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		s.logger.Info("shutting down http server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), defaultShutdownTimeout)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("graceful shutdown failed: %w", err)
		}
		return <-errCh
	}
}
