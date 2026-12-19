package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultShutdownTimeout = 10 * time.Second
	defaultReadHeaderTime  = 10 * time.Second
)

// ToolProvider registers one logical group of MCP tools (e.g. datamx.io, INEGI, Banxico).
type ToolProvider interface {
	Register(s *mcp.Server) error
}

// Config configures the MCP server instance.
type Config struct {
	Name      string
	Version   string
	Logger    *slog.Logger
	Providers []ToolProvider
}

// Server wraps an MCP server with stdio and stateless Streamable HTTP transports.
type Server struct {
	name    string
	version string
	logger  *slog.Logger
	mcp     *mcp.Server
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
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	mcpSrv := mcp.NewServer(&mcp.Implementation{
		Name:    name,
		Version: version,
	}, nil)

	for _, provider := range cfg.Providers {
		if provider == nil {
			continue
		}
		if err := provider.Register(mcpSrv); err != nil {
			return nil, fmt.Errorf("register tool provider: %w", err)
		}
	}

	return &Server{
		name:    name,
		version: version,
		logger:  logger,
		mcp:     mcpSrv,
	}, nil
}

// MCPServer returns the underlying SDK MCP server instance.
func (s *Server) MCPServer() *mcp.Server {
	return s.mcp
}

// HTTPHandler returns an http.Handler serving /mcp (stateless Streamable HTTP) and /healthz.
func (s *Server) HTTPHandler() http.Handler {
	mux := http.NewServeMux()

	mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return s.mcp
	}, &mcp.StreamableHTTPOptions{
		Logger:    s.logger,
		Stateless: true,
	})

	mux.Handle("/mcp", mcpHandler)
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	return mux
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

// RunStdio runs the MCP server over standard input/output.
// Callers must ensure all application logs go strictly to stderr.
func (s *Server) RunStdio(ctx context.Context) error {
	s.logger.Info("starting mcp server", "transport", "stdio", "name", s.name, "version", s.version)
	err := s.mcp.Run(ctx, &mcp.StdioTransport{})
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// RunHTTP runs the stateless Streamable HTTP MCP server on addr with graceful shutdown on ctx cancellation.
func (s *Server) RunHTTP(ctx context.Context, addr string) error {
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           s.HTTPHandler(),
		ReadHeaderTimeout: defaultReadHeaderTime,
	}

	errCh := make(chan error, 1)
	go func() {
		s.logger.Info("starting mcp server", "transport", "http", "addr", addr, "endpoint", "/mcp", "healthz", "/healthz", "name", s.name, "version", s.version)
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
