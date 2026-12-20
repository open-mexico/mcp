package server

import (
	"fmt"
	"math"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type toolMetric struct {
	calls      int64
	errors     int64
	durationMS int64
}

// Metrics collects lightweight Prometheus-compatible counters without external dependencies.
type Metrics struct {
	mu          sync.Mutex
	tools       map[string]*toolMetric
	cacheHits   atomic.Int64
	cacheMisses atomic.Int64
	http413     atomic.Int64
	http429     atomic.Int64
}

func newMetrics() *Metrics {
	return &Metrics{
		tools: make(map[string]*toolMetric),
	}
}

func (m *Metrics) recordTool(name string, duration time.Duration, isErr bool, cacheHits, cacheMisses int) {
	if m == nil {
		return
	}
	m.mu.Lock()
	tm, ok := m.tools[name]
	if !ok {
		tm = &toolMetric{}
		m.tools[name] = tm
	}
	tm.calls++
	if isErr {
		tm.errors++
	}
	tm.durationMS += duration.Milliseconds()
	m.mu.Unlock()

	if cacheHits > 0 {
		m.cacheHits.Add(int64(cacheHits))
	}
	if cacheMisses > 0 {
		m.cacheMisses.Add(int64(cacheMisses))
	}
}

func (m *Metrics) recordHTTP413() {
	if m != nil {
		m.http413.Add(1)
	}
}

func (m *Metrics) recordHTTP429() {
	if m != nil {
		m.http429.Add(1)
	}
}

// ServeHTTP renders metrics in Prometheus text exposition format 0.0.4.
func (m *Metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")

	var b strings.Builder
	b.WriteString("# HELP mcp_tool_calls_total Total MCP tool calls.\n")
	b.WriteString("# TYPE mcp_tool_calls_total counter\n")
	b.WriteString("# HELP mcp_tool_errors_total Total MCP tool calls returning an error.\n")
	b.WriteString("# TYPE mcp_tool_errors_total counter\n")
	b.WriteString("# HELP mcp_tool_duration_ms_sum Cumulative MCP tool call duration in milliseconds.\n")
	b.WriteString("# TYPE mcp_tool_duration_ms_sum counter\n")

	m.mu.Lock()
	names := make([]string, 0, len(m.tools))
	for name := range m.tools {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		tm := m.tools[name]
		escaped := escapePromLabel(name)
		fmt.Fprintf(&b, "mcp_tool_calls_total{tool=%q} %d\n", escaped, tm.calls)
		fmt.Fprintf(&b, "mcp_tool_errors_total{tool=%q} %d\n", escaped, tm.errors)
		fmt.Fprintf(&b, "mcp_tool_duration_ms_sum{tool=%q} %d\n", escaped, tm.durationMS)
	}
	m.mu.Unlock()

	b.WriteString("# HELP mcp_cache_hits_total Total upstream HTTP cache hits.\n")
	b.WriteString("# TYPE mcp_cache_hits_total counter\n")
	fmt.Fprintf(&b, "mcp_cache_hits_total %d\n", m.cacheHits.Load())

	b.WriteString("# HELP mcp_cache_misses_total Total upstream HTTP cache misses.\n")
	b.WriteString("# TYPE mcp_cache_misses_total counter\n")
	fmt.Fprintf(&b, "mcp_cache_misses_total %d\n", m.cacheMisses.Load())

	b.WriteString("# HELP mcp_http_rejections_total Total HTTP requests rejected by safety limits.\n")
	b.WriteString("# TYPE mcp_http_rejections_total counter\n")
	fmt.Fprintf(&b, "mcp_http_rejections_total{status=\"413\"} %d\n", m.http413.Load())
	fmt.Fprintf(&b, "mcp_http_rejections_total{status=\"429\"} %d\n", m.http429.Load())

	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

func escapePromLabel(s string) string {
	r := strings.NewReplacer(`\`, `\\`, "\n", `\n`, `"`, `\"`)
	return r.Replace(s)
}

const (
	rateLimiterMaxBuckets = 4096
	rateLimiterIdleTTL    = 5 * time.Minute
)

type rateBucket struct {
	tokens   float64
	lastSeen time.Time
}

type ipRateLimiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	now     func() time.Time
	buckets map[string]*rateBucket
}

func newIPRateLimiter(ratePerSec float64) *ipRateLimiter {
	burst := math.Max(1, math.Ceil(ratePerSec*2))
	return &ipRateLimiter{
		rate:    ratePerSec,
		burst:   burst,
		now:     time.Now,
		buckets: make(map[string]*rateBucket),
	}
}

func (l *ipRateLimiter) allow(ip string) bool {
	if l == nil || l.rate <= 0 {
		return true
	}

	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	b, ok := l.buckets[ip]
	if !ok {
		if len(l.buckets) >= rateLimiterMaxBuckets {
			l.evictStaleLocked(now)
		}
		if len(l.buckets) >= rateLimiterMaxBuckets {
			// Still at capacity; deny rather than growing unboundedly.
			return false
		}
		l.buckets[ip] = &rateBucket{
			tokens:   l.burst - 1,
			lastSeen: now,
		}
		return true
	}

	elapsed := now.Sub(b.lastSeen).Seconds()
	if elapsed > 0 {
		b.tokens = math.Min(l.burst, b.tokens+elapsed*l.rate)
		b.lastSeen = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

func (l *ipRateLimiter) evictStaleLocked(now time.Time) {
	for ip, b := range l.buckets {
		if now.Sub(b.lastSeen) > rateLimiterIdleTTL {
			delete(l.buckets, ip)
		}
	}
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func corsMiddleware(allowedOrigins []string, next http.Handler) http.Handler {
	allowAll := false
	exact := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		if o == "*" {
			allowAll = true
			continue
		}
		exact[o] = struct{}{}
	}
	if !allowAll && len(exact) == 0 {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		matched := ""
		if origin != "" {
			if allowAll {
				matched = "*"
			} else if _, ok := exact[origin]; ok {
				matched = origin
				w.Header().Add("Vary", "Origin")
			}
		}

		if matched != "" {
			w.Header().Set("Access-Control-Allow-Origin", matched)
			w.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Accept, MCP-Protocol-Version")
			w.Header().Set("Access-Control-Max-Age", "600")
		}

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Flush() {
	if f, ok := sr.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}
