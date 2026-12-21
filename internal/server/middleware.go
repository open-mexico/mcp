package server

import (
	"container/list"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	rateLimiterMaxBuckets = 4096
	rateLimiterIdleTTL    = 5 * time.Minute
)

type rateBucket struct {
	key      string
	tokens   float64
	lastSeen time.Time
}

// ipRateLimiter is a thread-safe per-IP token bucket with IPv6 /64 bucketing
// and amortized O(1) LRU eviction so attackers cannot trigger a global lockout.
type ipRateLimiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	now     func() time.Time
	buckets map[string]*list.Element
	order   *list.List // front = most recently used, back = least recently used
}

func newIPRateLimiter(ratePerSec float64) *ipRateLimiter {
	burst := math.Max(1, math.Ceil(ratePerSec*2))
	return &ipRateLimiter{
		rate:    ratePerSec,
		burst:   burst,
		now:     time.Now,
		buckets: make(map[string]*list.Element),
		order:   list.New(),
	}
}

func (l *ipRateLimiter) allow(rawIP string) bool {
	if l == nil || l.rate <= 0 {
		return true
	}

	key := normalizeRateLimitKey(rawIP)
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	if elem, ok := l.buckets[key]; ok {
		b := elem.Value.(*rateBucket)
		elapsed := now.Sub(b.lastSeen).Seconds()
		if elapsed > 0 {
			b.tokens = math.Min(l.burst, b.tokens+elapsed*l.rate)
			b.lastSeen = now
		} else if now.After(b.lastSeen) {
			b.lastSeen = now
		}
		l.order.MoveToFront(elem)
		if b.tokens < 1 {
			return false
		}
		b.tokens--
		return true
	}

	if len(l.buckets) >= rateLimiterMaxBuckets {
		l.evictStaleLocked(now)
	}
	for len(l.buckets) >= rateLimiterMaxBuckets {
		back := l.order.Back()
		if back == nil {
			break
		}
		l.removeElementLocked(back)
	}

	elem := l.order.PushFront(&rateBucket{
		key:      key,
		tokens:   l.burst - 1,
		lastSeen: now,
	})
	l.buckets[key] = elem
	return true
}

func (l *ipRateLimiter) evictStaleLocked(now time.Time) {
	// order is strictly ordered from most-recently-seen (Front) to least-recently-seen (Back),
	// so we can stop as soon as we reach the first non-stale bucket.
	for elem := l.order.Back(); elem != nil; {
		prev := elem.Prev()
		b := elem.Value.(*rateBucket)
		if now.Sub(b.lastSeen) <= rateLimiterIdleTTL {
			break
		}
		l.removeElementLocked(elem)
		elem = prev
	}
}

func (l *ipRateLimiter) removeElementLocked(elem *list.Element) {
	l.order.Remove(elem)
	b := elem.Value.(*rateBucket)
	delete(l.buckets, b.key)
}

func normalizeRateLimitKey(rawIP string) string {
	addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
	if err != nil {
		return rawIP
	}
	addr = addr.Unmap()
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}

// ipExtractor resolves the client IP while honoring X-Forwarded-For only when
// the immediate TCP peer belongs to a configured trusted proxy CIDR.
type ipExtractor struct {
	trustedProxies []netip.Prefix
}

func parsePeerAddr(remoteAddr string) (netip.Addr, string, bool) {
	peerRaw := remoteAddr
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil && host != "" {
		peerRaw = host
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(peerRaw))
	if err != nil {
		return netip.Addr{}, peerRaw, false
	}
	unmapped := addr.Unmap()
	return unmapped, unmapped.String(), true
}

func (e ipExtractor) clientIP(r *http.Request) string {
	peerAddr, fallback, ok := parsePeerAddr(r.RemoteAddr)
	if !ok {
		return fallback
	}
	if !e.isTrusted(peerAddr) {
		return fallback
	}

	// Join all X-Forwarded-For header field lines in wire order so a client-injected
	// first header line cannot shadow a second header line appended by a trusted proxy.
	xffLines := r.Header.Values("X-Forwarded-For")
	if len(xffLines) == 0 {
		return fallback
	}
	xff := strings.Join(xffLines, ",")
	if strings.TrimSpace(xff) == "" {
		return fallback
	}
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		candidate := strings.TrimSpace(parts[i])
		addr, err := netip.ParseAddr(candidate)
		if err != nil {
			continue
		}
		addr = addr.Unmap()
		if !e.isTrusted(addr) {
			return addr.String()
		}
	}
	return fallback
}

func (e ipExtractor) isTrustedPeer(r *http.Request) bool {
	if len(e.trustedProxies) == 0 {
		return false
	}
	peerAddr, _, ok := parsePeerAddr(r.RemoteAddr)
	if !ok {
		return false
	}
	return e.isTrusted(peerAddr)
}

func (e ipExtractor) isTrusted(addr netip.Addr) bool {
	for _, prefix := range e.trustedProxies {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "interest-cohort=(), browsing-topics=()")
		next.ServeHTTP(w, r)
	})
}

func concurrencyLimitMiddleware(maxConcurrent int, next http.Handler) http.Handler {
	if maxConcurrent <= 0 {
		return next
	}
	sem := make(chan struct{}, maxConcurrent)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
			next.ServeHTTP(w, r)
		default:
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error": "servidor ocupado; intenta nuevamente en unos segundos",
			})
		}
	})
}

// ValidateCORSOrigin validates and normalizes a single CORS origin entry ("*" or "http(s)://host[:port]").
func ValidateCORSOrigin(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("origen CORS vacío")
	}
	if trimmed == "*" {
		return "*", nil
	}
	norm, ok := parseBareOrigin(trimmed)
	if !ok {
		return "", fmt.Errorf("origen CORS inválido %q (usa '*' o 'http(s)://host[:puerto]' sin ruta ni credenciales)", raw)
	}
	cop := http.NewCrossOriginProtection()
	if err := cop.AddTrustedOrigin(norm); err != nil {
		return "", fmt.Errorf("origen CORS inválido %q: %w", raw, err)
	}
	return norm, nil
}

func parseBareOrigin(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	if u.Host == "" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return "", false
	}
	return scheme + "://" + strings.ToLower(u.Host), true
}

func extractOriginFromBaseURL(baseURL string) string {
	trimmed := strings.TrimSpace(baseURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	return scheme + "://" + strings.ToLower(u.Host)
}

// originAndCORSMiddleware enforces MCP Streamable HTTP Origin/CSRF validation
// (rejecting disallowed Origins and cross-site Sec-Fetch-Site requests with 403 Forbidden)
// and emits CORS headers for explicitly allowed origins.
func originAndCORSMiddleware(allowedOrigins []string, publicURL string, next http.Handler) http.Handler {
	allowAll := false
	exact := make(map[string]struct{}, len(allowedOrigins))
	cop := http.NewCrossOriginProtection()
	for _, o := range allowedOrigins {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		if o == "*" {
			allowAll = true
			continue
		}
		if norm, ok := parseBareOrigin(o); ok {
			if err := cop.AddTrustedOrigin(norm); err == nil {
				exact[norm] = struct{}{}
			}
		}
	}
	publicOrigin := extractOriginFromBaseURL(publicURL)
	if publicOrigin != "" {
		_ = cop.AddTrustedOrigin(publicOrigin)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Always advertise Vary: Origin when using an allowlist to prevent proxy cache poisoning.
		if len(exact) > 0 {
			w.Header().Add("Vary", "Origin")
		}

		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" {
			normOrigin, validOrigin := parseBareOrigin(origin)
			_, inAllowlist := exact[normOrigin]
			sameOrigin := validOrigin && isSameOrigin(r, normOrigin, publicOrigin)
			if !validOrigin || (!allowAll && !inAllowlist && !sameOrigin) {
				writeForbiddenOrigin(w)
				return
			}
			if allowAll {
				w.Header().Set("Access-Control-Allow-Origin", "*")
				setCORSHeaders(w)
			} else if inAllowlist {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				setCORSHeaders(w)
			}
		}

		if !allowAll && r.Method != http.MethodOptions {
			if err := cop.Check(r); err != nil {
				writeForbiddenOrigin(w)
				return
			}
		}

		if r.Method == http.MethodOptions && origin != "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func setCORSHeaders(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Accept, MCP-Protocol-Version, Mcp-Session-Id, Last-Event-ID, Mcp-Method, Mcp-Name")
	w.Header().Set("Access-Control-Expose-Headers", "MCP-Protocol-Version, Mcp-Session-Id")
	w.Header().Set("Access-Control-Max-Age", "600")
}

func isSameOrigin(r *http.Request, normOrigin, publicOrigin string) bool {
	if publicOrigin != "" && strings.EqualFold(normOrigin, publicOrigin) {
		return true
	}
	u, err := url.Parse(normOrigin)
	if err != nil {
		return false
	}
	return u.Host != "" && r.Host != "" && strings.EqualFold(u.Host, r.Host)
}

func writeForbiddenOrigin(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error": "origen no permitido",
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func ensureStatusRecorder(w http.ResponseWriter) *statusRecorder {
	for cur := w; cur != nil; {
		if sr, ok := cur.(*statusRecorder); ok {
			return sr
		}
		u, ok := cur.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			break
		}
		cur = u.Unwrap()
	}
	return &statusRecorder{ResponseWriter: w, status: http.StatusOK}
}

func (sr *statusRecorder) WriteHeader(code int) {
	if sr.wroteHeader {
		return
	}
	sr.wroteHeader = true
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Write(b []byte) (int, error) {
	if !sr.wroteHeader {
		sr.wroteHeader = true
		if sr.status == 0 {
			sr.status = http.StatusOK
		}
	}
	return sr.ResponseWriter.Write(b)
}

func (sr *statusRecorder) Flush() {
	if !sr.wroteHeader {
		sr.wroteHeader = true
		if sr.status == 0 {
			sr.status = http.StatusOK
		}
	}
	if f, ok := sr.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}
