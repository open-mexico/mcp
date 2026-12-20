package server

import (
	"container/list"
	"encoding/json"
	"math"
	"net"
	"net/http"
	"net/netip"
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
// and O(1) LRU eviction so attackers cannot trigger a global lockout.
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
	for elem := l.order.Back(); elem != nil; {
		prev := elem.Prev()
		b := elem.Value.(*rateBucket)
		if now.Sub(b.lastSeen) > rateLimiterIdleTTL {
			l.removeElementLocked(elem)
		}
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

func (e ipExtractor) clientIP(r *http.Request) string {
	peerRaw := r.RemoteAddr
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil && host != "" {
		peerRaw = host
	}
	peerAddr, err := netip.ParseAddr(strings.TrimSpace(peerRaw))
	if err != nil {
		return peerRaw
	}
	peerAddr = peerAddr.Unmap()

	if !e.isTrusted(peerAddr) {
		return peerAddr.String()
	}

	xff := r.Header.Get("X-Forwarded-For")
	if xff == "" {
		return peerAddr.String()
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
	return peerAddr.String()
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
		// Always advertise Vary: Origin when using an allowlist to prevent proxy cache poisoning.
		if len(exact) > 0 {
			w.Header().Add("Vary", "Origin")
		}

		origin := strings.TrimSpace(r.Header.Get("Origin"))
		matched := ""
		if origin != "" {
			if allowAll {
				matched = "*"
			} else if _, ok := exact[origin]; ok {
				matched = origin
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
