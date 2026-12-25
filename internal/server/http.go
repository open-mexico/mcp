package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/getsentry/sentry-go"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/open-mexico/mcp-mexico/internal/telemetry"
)

// HTTPHandler returns an http.Handler serving / (public landing page & WebMCP explorer),
// /styles.css, /theme.js, /gtm-init.js, /app.js, /favicon.svg, /logo.png, /og-image.jpeg, /llms.txt (+ /llm.txt alias), /robots.txt, /sitemap.xml,
// /mcp (stateless Streamable HTTP), /healthz, and /readyz.
func (s *Server) HTTPHandler() http.Handler {
	mux := http.NewServeMux()

	mcpHandler := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return s.mcp
	}, &mcp.StreamableHTTPOptions{
		Logger:                       s.logger,
		Stateless:                    true,
		PropagateRequestCancellation: true,
		MaxRequestBodyBytes:          s.maxRequestBodyBytes,
		// DNS rebinding on loopback listeners is enforced in wrapMCPHTTP with awareness of
		// --public-url and --trusted-proxies so local reverse proxies (Caddy/Nginx) work cleanly.
		DisableLocalhostProtection: true,
	})

	// Order: rateLimit (covers OPTIONS too) -> Origin/CSRF+CORS -> concurrencyLimit ->
	// sentryHTTP -> body-read-deadline -> cancel/413 wrapper -> SDK.
	// Keeping rateLimit, Origin validation, and concurrencyLimit before sentryHTTP
	// protects Performance Tracing quota against 429/403/503 floods.
	mcpProtected := concurrencyLimitMiddleware(
		s.maxConcurrentRequests,
		s.sentryHTTPMiddleware("/mcp",
			requestBodyTimeoutMiddleware(s.httpReadTimeout, s.wrapMCPHTTP(mcpHandler)),
		),
	)
	mcpPipeline := s.rateLimitMiddleware(
		originAndCORSMiddleware(s.corsAllowedOrigins, s.publicURL, mcpProtected),
	)

	mux.HandleFunc("GET /{$}", s.handleLandingPage)
	mux.HandleFunc("GET /styles.css", s.handleLandingCSS)
	mux.HandleFunc("GET /theme.js", s.handleThemeJS)
	mux.HandleFunc("GET /gtm-init.js", s.handleGTMInitJS)
	mux.HandleFunc("GET /app.js", s.handleLandingJS)
	mux.HandleFunc("GET /favicon.svg", s.handleFaviconSVG)
	mux.HandleFunc("GET /logo.png", s.handleLogoPNG)
	mux.HandleFunc("GET /og-image.jpeg", s.handleOGImageJPEG)
	mux.HandleFunc("GET /llms.txt", s.handleLLMsTxt)
	mux.HandleFunc("GET /llm.txt", handleLLMTxtAlias)
	mux.HandleFunc("GET /robots.txt", s.handleRobotsTxt)
	mux.HandleFunc("GET /sitemap.xml", s.handleSitemapXML)
	mux.Handle("/mcp", mcpPipeline)
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.Handle("GET /readyz", s.rateLimitMiddleware(http.HandlerFunc(s.handleReadyz)))

	return securityHeadersMiddleware(s.panicRecoveryMiddleware(mux))
}

func (s *Server) panicRecoveryMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := ensureStatusRecorder(w)
		defer func() {
			if recPanic := recover(); recPanic != nil {
				if recPanic == http.ErrAbortHandler {
					panic(recPanic)
				}
				telemetry.CapturePanic(r.Context(), recPanic, "http")
				s.logger.Error("panic recovered in http handler", "path", r.URL.Path, "panic", fmt.Sprint(recPanic), "headers_sent", rec.wroteHeader)
				if rec.wroteHeader {
					return
				}
				rec.Header().Set("Content-Type", "application/json")
				rec.Header().Set("Cache-Control", "no-store")
				rec.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(rec).Encode(map[string]string{
					"error": "error interno del servidor",
				})
			}
		}()
		next.ServeHTTP(rec, r)
	})
}

func (s *Server) sentryHTTPMiddleware(route string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hub := sentry.CurrentHub().Clone()
		ctx := sentry.SetHubOnContext(r.Context(), hub)
		tx := sentry.StartTransaction(ctx, r.Method+" "+route, sentry.WithOpName("http.server"))
		defer tx.Finish()

		rec := ensureStatusRecorder(w)
		next.ServeHTTP(rec, r.WithContext(tx.Context()))
		tx.Status = sentry.HTTPtoSpanStatus(rec.status)
		tx.SetData("http.status_code", rec.status)
		tx.SetTag("http.status_code", strconv.Itoa(rec.status))
	})
}

func (s *Server) rateLimitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.rateLimiter != nil && !s.rateLimiter.allow(s.ips.clientIP(r)) {
			s.logger.Warn("rate limit exceeded", "remote_addr", r.RemoteAddr, "path", r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error": "límite de solicitudes excedido; intenta nuevamente en unos segundos",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) wrapMCPHTTP(next http.Handler) http.Handler {
	publicHost := extractHostFromBaseURL(s.publicURL)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.isDisallowedLoopbackHost(r, publicHost) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error": "encabezado Host no permitido en interfaz local",
			})
			return
		}
		// Store the HTTP request context so receiving middleware can cancel handlers
		// even on protocol versions where jsonrpc2 suppresses root context cancellation.
		r = r.WithContext(context.WithValue(r.Context(), httpReqCtxKey{}, r.Context()))
		rec := ensureStatusRecorder(w)
		next.ServeHTTP(rec, r)

		if rec.status == http.StatusRequestEntityTooLarge {
			s.logger.Warn("request body too large",
				"remote_addr", r.RemoteAddr,
				"content_length", r.ContentLength,
				"max_bytes", s.maxRequestBodyBytes,
			)
		}
	})
}

func (s *Server) isDisallowedLoopbackHost(r *http.Request, publicHost string) bool {
	localAddr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok || localAddr == nil || !isLoopbackHostOrAddr(localAddr.String()) {
		return false
	}
	if isLoopbackHostOrAddr(r.Host) {
		return false
	}
	if s.ips.isTrustedPeer(r) {
		return false
	}
	if publicHost != "" && strings.EqualFold(stripPortIfAny(r.Host), publicHost) {
		return false
	}
	return true
}

func isLoopbackHostOrAddr(hostport string) bool {
	host := stripPortIfAny(hostport)
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Unmap().IsLoopback()
	}
	return false
}

func stripPortIfAny(hostport string) string {
	trimmed := strings.TrimSpace(hostport)
	if host, _, err := net.SplitHostPort(trimmed); err == nil {
		return strings.Trim(host, "[]")
	}
	return strings.Trim(trimmed, "[]")
}

func extractHostFromBaseURL(raw string) string {
	origin := extractOriginFromBaseURL(raw)
	if origin == "" {
		return ""
	}
	return stripPortIfAny(strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://"))
}

// requestBodyTimeoutMiddleware bounds how long a client may take to upload a request body
// without leaving a read deadline active during long-running tool execution (avoiding
// net/http's backgroundRead canceling r.Context() after ReadTimeout on HTTP/1.1).
func requestBodyTimeoutMiddleware(timeout time.Duration, next http.Handler) http.Handler {
	if timeout <= 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.Body != http.NoBody {
			rc := http.NewResponseController(w)
			if err := rc.SetReadDeadline(time.Now().Add(timeout)); err == nil {
				r.Body = &deadlineClearingBody{
					ReadCloser: r.Body,
					clear: func() {
						_ = rc.SetReadDeadline(time.Time{})
					},
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

type deadlineClearingBody struct {
	io.ReadCloser
	once  sync.Once
	clear func()
}

func (b *deadlineClearingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if errors.Is(err, io.EOF) {
		b.once.Do(b.clear)
	}
	return n, err
}

func (b *deadlineClearingBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.clear)
	return err
}

// RunHTTP runs the stateless Streamable HTTP MCP server on addr with draining graceful shutdown on ctx cancellation.
func (s *Server) RunHTTP(ctx context.Context, addr string) error {
	// Detach BaseContext from the signal ctx so Shutdown(shutdownCtx) can drain in-flight
	// tool calls cleanly instead of canceling all request contexts at t=0 of SIGTERM.
	baseCtx, cancelBase := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelBase()

	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           s.HTTPHandler(),
		ReadHeaderTimeout: defaultReadHeaderTime,
		ReadTimeout:       0, // body read timeout is scoped per-request via requestBodyTimeoutMiddleware
		WriteTimeout:      s.httpWriteTimeout,
		IdleTimeout:       defaultHTTPIdleTimeout,
		MaxHeaderBytes:    defaultMaxHeaderBytes,
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
	}

	if s.publicURL == "" && isNonLoopbackBindAddr(addr) {
		s.logger.Warn("public-url not set on non-loopback http bind; configure --public-url (or MCP_PUBLIC_URL) in production",
			"addr", addr,
		)
	}

	errCh := make(chan error, 1)
	go func() {
		s.logger.Info("starting mcp server",
			"transport", "http",
			"addr", addr,
			"endpoint", "/mcp",
			"healthz", "/healthz",
			"readyz", "/readyz",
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
			_ = httpSrv.Close()
			return fmt.Errorf("graceful shutdown failed: %w", err)
		}
		return <-errCh
	}
}

func isNonLoopbackBindAddr(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		host = strings.TrimSpace(addr)
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return true
	}
	if strings.EqualFold(host, "localhost") {
		return false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return !ip.Unmap().IsLoopback()
	}
	return true
}
