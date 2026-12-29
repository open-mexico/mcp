package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/getsentry/sentry-go"
)

const (
	// DefaultTimeout is the default per-request HTTP timeout.
	DefaultTimeout = 15 * time.Second
	// DefaultMaxAttempts is the default total number of HTTP attempts (1 initial + 2 retries).
	DefaultMaxAttempts = 3
	// DefaultBaseBackoff is the initial exponential backoff delay before retrying.
	DefaultBaseBackoff = 300 * time.Millisecond
	// DefaultCacheTTL is the default time-to-live for cached responses.
	DefaultCacheTTL = 5 * time.Minute
	// DefaultCacheMaxEntries is the default maximum number of cached entries.
	DefaultCacheMaxEntries = 500
	// DefaultUserAgent is sent when no custom User-Agent is provided.
	DefaultUserAgent = "mcp-mexico/dev"
	// DefaultUpstreamLogMaxBodyBytes is the maximum response body size recorded per upstream dev log entry.
	DefaultUpstreamLogMaxBodyBytes = 512 << 10 // 512 KiB

	maxBodyBytes                 = 10 << 20 // 10 MiB safety cap per response
	maxSnippetRunes              = 512
	maxRetryAfter                = 10 * time.Second
	minHTTPDateRetryAfter        = 1 * time.Second
	minPerAddrDialTimeout        = 3 * time.Second
	maxRedirects                 = 3
	defaultDialTimeout           = 5 * time.Second
	defaultTLSHandshakeTimeout   = 5 * time.Second
	defaultExpectContinueTimeout = 1 * time.Second
	defaultResponseHeaderTimeout = 10 * time.Second
	defaultIdleConnTimeout       = 45 * time.Second
	http2SendPingTimeout         = 5 * time.Second
	http2PingTimeout             = 3 * time.Second
	http2WriteByteTimeout        = 10 * time.Second
	minHeaderRetryBudget         = 2 * time.Second
)

var (
	// ErrBodyTooLarge indicates an upstream HTTP response exceeded the maximum allowed size.
	ErrBodyTooLarge = errors.New("response body exceeds size limit")
	// ErrInvalidJSON indicates an upstream HTTP response body could not be decoded as JSON.
	ErrInvalidJSON = errors.New("invalid json response")
	// ErrTimeout indicates an upstream HTTP request timed out.
	ErrTimeout = errors.New("upstream request timed out")
	// ErrUnsafeURL indicates a target URL failed scheme or SSRF validation checks.
	ErrUnsafeURL = errors.New("unsafe or disallowed target url")
)

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),       // "this" network
	netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT (RFC 6598)
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1
	netip.MustParsePrefix("192.88.99.0/24"),  // 6to4 relay anycast (RFC 7526)
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved / future use
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("::/96"),           // deprecated IPv4-compatible IPv6 (RFC 4291)
	netip.MustParsePrefix("::ffff:0:0/96"),   // IPv4-mapped IPv6 prefix
	netip.MustParsePrefix("::ffff:0:0:0/96"), // IPv4-translated IPv6 SIIT (RFC 2765)
	netip.MustParsePrefix("64:ff9b::/96"),    // NAT64 well-known prefix
	netip.MustParsePrefix("64:ff9b:1::/48"),  // NAT64 local-use prefix
	netip.MustParsePrefix("100::/64"),        // discard-only IPv6
	netip.MustParsePrefix("2001::/32"),       // Teredo tunneling
	netip.MustParsePrefix("2001:2::/48"),     // benchmarking IPv6 (RFC 5180)
	netip.MustParsePrefix("2001:10::/28"),    // deprecated ORCHID (RFC 4843)
	netip.MustParsePrefix("2001:20::/28"),    // ORCHIDv2 (RFC 7343)
	netip.MustParsePrefix("2001:db8::/32"),   // documentation IPv6
	netip.MustParsePrefix("2002::/16"),       // 6to4
	netip.MustParsePrefix("fec0::/10"),       // deprecated site-local IPv6 (RFC 3879)
}

// UpstreamLogEvent captures a single upstream API request or cache lookup for local dev diagnostics.
type UpstreamLogEvent struct {
	Timestamp         time.Time `json:"timestamp"`
	RequestID         string    `json:"request_id,omitempty"`
	Kind              string    `json:"kind"`
	Method            string    `json:"method"`
	URL               string    `json:"url"`
	Attempt           int       `json:"attempt,omitempty"`
	CacheHit          bool      `json:"cache_hit"`
	StatusCode        int       `json:"status_code,omitempty"`
	ContentType       string    `json:"content_type,omitempty"`
	DurationMs        int64     `json:"duration_ms"`
	ResponseBytes     int       `json:"response_bytes"`
	ResponseTruncated bool      `json:"response_truncated,omitempty"`
	ResponseBody      any       `json:"response_body,omitempty"`
	Error             string    `json:"error,omitempty"`
}

// Options configures a resilient HTTP Client with retry and in-memory caching.
type Options struct {
	Timeout         time.Duration
	MaxAttempts     int
	BaseBackoff     time.Duration
	UserAgent       string
	CacheTTL        time.Duration
	CacheMaxEntries int
	CacheMaxBytes   int64
	CacheDisabled   bool
	Logger          *slog.Logger
	// HTTPClient overrides the main JSON client for local unit tests only (bypasses default SSRF dialer).
	HTTPClient *http.Client
	// AllowPrivatePreviewHosts disables SSRF IP/port blocking for local unit tests (httptest.NewServer) only.
	AllowPrivatePreviewHosts bool
	AllowedLoopbackHosts     []string
	UpstreamLogHook          func(UpstreamLogEvent)
	UpstreamLogMaxBodyBytes  int
}

// HTTPError represents a non-2xx HTTP response returned by an upstream API.
type HTTPError struct {
	StatusCode  int
	URL         string
	BodySnippet string
}

func (e *HTTPError) Error() string {
	if e.BodySnippet != "" {
		return fmt.Sprintf("http %d from %s: %s", e.StatusCode, e.URL, e.BodySnippet)
	}
	return fmt.Sprintf("http %d from %s", e.StatusCode, e.URL)
}

type inFlightCall struct {
	done               chan struct{}
	body               []byte
	err                error
	waiters            int
	cancel             context.CancelFunc
	hasUnboundedWaiter bool
	maxDeadline        time.Time
}

// Client is a reusable HTTP GET client with timeouts, retries, request coalescing, and LRU+TTL caching.
type Client struct {
	httpClient               *http.Client
	previewClient            *http.Client
	cache                    *Cache
	logger                   *slog.Logger
	timeout                  time.Duration
	maxAttempts              int
	baseBackoff              time.Duration
	userAgent                string
	allowPrivatePreviewHosts bool
	upstreamLogHook          func(UpstreamLogEvent)
	upstreamLogMaxBodyBytes  int
	now                      func() time.Time

	flightMu sync.Mutex
	inFlight map[string]*inFlightCall
}

// New constructs a Client using the provided options with sensible defaults.
func New(opts Options) *Client {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	maxAttempts := opts.MaxAttempts
	if maxAttempts < 1 {
		maxAttempts = DefaultMaxAttempts
	}

	baseBackoff := opts.BaseBackoff
	if baseBackoff <= 0 {
		baseBackoff = DefaultBaseBackoff
	}

	userAgent := strings.TrimSpace(opts.UserAgent)
	if userAgent == "" {
		userAgent = DefaultUserAgent
	}

	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	var cache *Cache
	if opts.CacheDisabled {
		cache = NewCacheWithLimits(0, 0, 0)
	} else {
		cacheMaxBytes := opts.CacheMaxBytes
		if cacheMaxBytes == 0 {
			cacheMaxBytes = DefaultCacheMaxBytes
		}
		cache = NewCacheWithLimits(opts.CacheTTL, opts.CacheMaxEntries, cacheMaxBytes)
	}

	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = newMainHTTPClient(timeout, opts.AllowPrivatePreviewHosts, opts.AllowedLoopbackHosts)
	}

	previewClient := newPreviewHTTPClient(timeout, opts.AllowPrivatePreviewHosts)

	upstreamLogMaxBody := opts.UpstreamLogMaxBodyBytes
	if upstreamLogMaxBody <= 0 {
		upstreamLogMaxBody = DefaultUpstreamLogMaxBodyBytes
	}

	return &Client{
		httpClient:               httpClient,
		previewClient:            previewClient,
		cache:                    cache,
		logger:                   logger,
		timeout:                  timeout,
		maxAttempts:              maxAttempts,
		baseBackoff:              baseBackoff,
		userAgent:                userAgent,
		allowPrivatePreviewHosts: opts.AllowPrivatePreviewHosts,
		upstreamLogHook:          opts.UpstreamLogHook,
		upstreamLogMaxBodyBytes:  upstreamLogMaxBody,
		now:                      time.Now,
		inFlight:                 make(map[string]*inFlightCall),
	}
}

func newMainHTTPClient(timeout time.Duration, allowPrivate bool, allowedLoopbackHosts []string) *http.Client {
	dialTimeout := clampDuration(defaultDialTimeout, timeout)
	tlsTimeout := clampDuration(defaultTLSHandshakeTimeout, timeout)
	expectContinueTimeout := clampDuration(defaultExpectContinueTimeout, timeout)
	responseHeaderTimeout := clampDuration(defaultResponseHeaderTimeout, timeout)

	baseDialer := &net.Dialer{
		Timeout:   dialTimeout,
		KeepAlive: 30 * time.Second,
	}
	publicDialer := &net.Dialer{
		Timeout:        dialTimeout,
		KeepAlive:      30 * time.Second,
		ControlContext: controlPublicSocketIP,
	}
	allowedLoopback := normalizeLoopbackAllowlist(allowedLoopbackHosts)

	aiaFetcher := sharedPublicAIAFetcher()
	if allowPrivate {
		aiaFetcher = newAIAFetcher(true, newAIACertCache())
	}

	rawDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if allowPrivate {
			return baseDialer.DialContext(ctx, network, addr)
		}
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid address %q", ErrUnsafeURL, addr)
		}
		if isAllowedLoopbackAddr(addr, host, allowedLoopback) {
			return baseDialer.DialContext(ctx, network, addr)
		}
		return dialPublicIPs(ctx, publicDialer, dialTimeout, network, addr)
	}

	transport := &http.Transport{
		Proxy:                 nil, // prevent HTTP_PROXY/HTTPS_PROXY from bypassing DialContext SSRF IP validation
		ForceAttemptHTTP2:     true,
		HTTP2:                 newHTTP2Config(timeout),
		MaxIdleConns:          128,
		MaxIdleConnsPerHost:   16,
		MaxConnsPerHost:       32,
		IdleConnTimeout:       defaultIdleConnTimeout,
		TLSHandshakeTimeout:   tlsTimeout,
		ExpectContinueTimeout: expectContinueTimeout,
		ResponseHeaderTimeout: responseHeaderTimeout,
		DialContext:           rawDial,
		DialTLSContext:        newTLSDialerWithAIA(rawDial, tlsTimeout, true, nil, aiaFetcher),
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("%w: too many redirects (max %d)", ErrUnsafeURL, maxRedirects)
			}
			if err := validateJSONTargetURL(req.URL); err != nil {
				return err
			}
			if !allowPrivate {
				if err := validateRedirectPort(req.URL, via[0].URL); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func newPreviewHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	dialTimeout := clampDuration(defaultDialTimeout, timeout)
	tlsTimeout := clampDuration(defaultTLSHandshakeTimeout, timeout)
	expectContinueTimeout := clampDuration(defaultExpectContinueTimeout, timeout)
	responseHeaderTimeout := clampDuration(defaultResponseHeaderTimeout, timeout)

	dialer := &net.Dialer{
		Timeout:   dialTimeout,
		KeepAlive: 15 * time.Second,
	}
	if !allowPrivate {
		dialer.ControlContext = controlPublicSocketIP
	}

	aiaFetcher := sharedPublicAIAFetcher()
	if allowPrivate {
		aiaFetcher = newAIAFetcher(true, newAIACertCache())
	}

	rawDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if allowPrivate {
			return dialer.DialContext(ctx, network, addr)
		}
		return dialPublicIPs(ctx, dialer, dialTimeout, network, addr)
	}

	transport := &http.Transport{
		Proxy:                 nil, // prevent proxy bypass of destination IP validation
		ForceAttemptHTTP2:     true,
		HTTP2:                 newHTTP2Config(timeout),
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		MaxConnsPerHost:       16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   tlsTimeout,
		ExpectContinueTimeout: expectContinueTimeout,
		ResponseHeaderTimeout: responseHeaderTimeout,
		DialContext:           rawDial,
		DialTLSContext:        newTLSDialerWithAIA(rawDial, tlsTimeout, true, nil, aiaFetcher),
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("%w: too many redirects (max %d)", ErrUnsafeURL, maxRedirects)
			}
			return validatePreviewURL(req.URL, allowPrivate)
		},
	}
}

func clampDuration(d, limit time.Duration) time.Duration {
	if limit > 0 && limit < d {
		return limit
	}
	return d
}

func newHTTP2Config(timeout time.Duration) *http.HTTP2Config {
	return &http.HTTP2Config{
		SendPingTimeout:  clampDuration(http2SendPingTimeout, timeout),
		PingTimeout:      clampDuration(http2PingTimeout, timeout),
		WriteByteTimeout: clampDuration(http2WriteByteTimeout, timeout),
	}
}

func controlPublicSocketIP(_ context.Context, _, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%w: invalid socket address %q", ErrUnsafeURL, address)
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil || isBlockedIP(ip) {
		return fmt.Errorf("%w: blocked destination IP", ErrUnsafeURL)
	}
	return nil
}

func validateRedirectPort(target, origin *url.URL) error {
	port := target.Port()
	if port == "" || port == "80" || port == "443" {
		return nil
	}
	if origin != nil && strings.EqualFold(target.Hostname(), origin.Hostname()) && port == origin.Port() {
		return nil
	}
	return fmt.Errorf("%w: disallowed redirect port %q", ErrUnsafeURL, port)
}

func dialPublicIPs(ctx context.Context, dialer *net.Dialer, totalTimeout time.Duration, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid address %q", ErrUnsafeURL, addr)
	}
	ipAddrs, err := resolvePublicIPs(ctx, host)
	if err != nil {
		return nil, err
	}
	perAddrTimeout := totalTimeout
	if len(ipAddrs) > 1 && totalTimeout > 0 {
		perAddrTimeout = max(totalTimeout/time.Duration(len(ipAddrs)), min(minPerAddrDialTimeout, totalTimeout))
	}
	var lastErr error
	for _, ipAddr := range ipAddrs {
		attemptCtx := ctx
		var cancel context.CancelFunc
		if len(ipAddrs) > 1 && perAddrTimeout > 0 {
			attemptCtx, cancel = context.WithTimeout(ctx, perAddrTimeout)
		}
		conn, dialErr := dialer.DialContext(attemptCtx, network, net.JoinHostPort(ipAddr.String(), port))
		if cancel != nil {
			cancel()
		}
		if dialErr == nil {
			return conn, nil
		}
		lastErr = dialErr
		if ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
}

func normalizeLoopbackAllowlist(hosts []string) map[string]struct{} {
	if len(hosts) == 0 {
		return nil
	}
	allowed := make(map[string]struct{}, len(hosts))
	for _, raw := range hosts {
		entry := strings.ToLower(strings.TrimSpace(raw))
		if entry == "" {
			continue
		}
		host := entry
		if h, _, err := net.SplitHostPort(entry); err == nil {
			host = h
		}
		host = strings.Trim(host, "[]")
		if !isLoopbackHostLiteral(host) {
			continue
		}
		allowed[entry] = struct{}{}
	}
	if len(allowed) == 0 {
		return nil
	}
	return allowed
}

func isAllowedLoopbackAddr(addr, host string, allowed map[string]struct{}) bool {
	if len(allowed) == 0 {
		return false
	}
	cleanHost := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if !isLoopbackHostLiteral(cleanHost) {
		return false
	}
	if _, ok := allowed[strings.ToLower(strings.TrimSpace(addr))]; ok {
		return true
	}
	_, ok := allowed[cleanHost]
	return ok
}

func isLoopbackHostLiteral(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}

func validateJSONTargetURL(u *url.URL) error {
	if u == nil {
		return fmt.Errorf("%w: empty url", ErrUnsafeURL)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("%w: unsupported scheme %q", ErrUnsafeURL, u.Scheme)
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return fmt.Errorf("%w: missing host", ErrUnsafeURL)
	}
	if u.User != nil {
		return fmt.Errorf("%w: url must not contain credentials", ErrUnsafeURL)
	}
	return nil
}

func validatePreviewURL(u *url.URL, allowPrivate bool) error {
	if u == nil {
		return fmt.Errorf("%w: empty url", ErrUnsafeURL)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("%w: unsupported scheme %q", ErrUnsafeURL, u.Scheme)
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return fmt.Errorf("%w: missing host", ErrUnsafeURL)
	}
	if u.User != nil {
		return fmt.Errorf("%w: url must not contain credentials", ErrUnsafeURL)
	}
	if !allowPrivate {
		if port := u.Port(); port != "" && port != "80" && port != "443" {
			return fmt.Errorf("%w: disallowed port %q", ErrUnsafeURL, port)
		}
	}
	return nil
}

// RedactURL strips query strings, fragments, embedded user credentials, and sensitive
// path-embedded API tokens (such as INEGI DENUE trailing token segments) from rawURL
// so sensitive search parameters or tokens never leak into error messages, logs, or Sentry.
func RedactURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		idx := strings.IndexAny(trimmed, "?#")
		if idx < 0 {
			return "invalid-url"
		}
		prefix := trimmed[:idx]
		if at := strings.LastIndexByte(prefix, '@'); at >= 0 {
			if sep := strings.Index(prefix, "://"); sep >= 0 && sep+3 <= at {
				return redactSensitivePath(prefix[:sep+3] + prefix[at+1:])
			}
			return "invalid-url"
		}
		return redactSensitivePath(prefix)
	}
	safePath := redactSensitivePath(u.Path)
	if u.Scheme == "" || u.Host == "" {
		u.Path = safePath
		u.RawPath = ""
		u.RawQuery = ""
		u.Fragment = ""
		u.User = nil
		return u.String()
	}
	return u.Scheme + "://" + u.Host + safePath
}

var sensitivePathMarkers = []string{
	"/denue/v1/consulta/",
	"/indicadores/desarrolladores/jsonxml/",
}

var sensitiveQueryParamNames = map[string]struct{}{
	"token":     {},
	"key":       {},
	"api_key":   {},
	"apikey":    {},
	"bmx-token": {},
}

// redactSensitivePath masks API tokens embedded as the final path segment of known
// path-authenticated endpoints (e.g. INEGI DENUE /app/api/denue/v1/consulta/<Method>/.../<token>
// and INEGI Indicadores /app/api/indicadores/desarrolladores/jsonxml/<Method>/.../<token>).
func redactSensitivePath(p string) string {
	lower := strings.ToLower(p)
	for _, marker := range sensitivePathMarkers {
		idx := strings.Index(lower, marker)
		if idx < 0 {
			continue
		}
		afterMarker := idx + len(marker)
		trimmed := strings.TrimRight(p, "/")
		if len(trimmed) <= afterMarker {
			continue
		}
		lastSlash := strings.LastIndexByte(trimmed, '/')
		if lastSlash < afterMarker {
			continue
		}
		return trimmed[:lastSlash+1] + "<redacted>"
	}
	return p
}

func resolvePublicIPs(ctx context.Context, host string) ([]netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		if isBlockedIP(addr) {
			return nil, fmt.Errorf("%w: disallowed IP address", ErrUnsafeURL)
		}
		return []netip.Addr{addr.Unmap()}, nil
	}

	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve host %q: %w", host, err)
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("%w: host resolved to no addresses", ErrUnsafeURL)
	}

	allowed := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		parsed, ok := netip.AddrFromSlice(a.IP)
		if !ok {
			return nil, fmt.Errorf("%w: invalid resolved IP", ErrUnsafeURL)
		}
		if isBlockedIP(parsed) {
			return nil, fmt.Errorf("%w: host resolves to disallowed IP address", ErrUnsafeURL)
		}
		allowed = append(allowed, parsed.Unmap())
	}
	if len(allowed) == 0 {
		return nil, fmt.Errorf("%w: no usable public IP address", ErrUnsafeURL)
	}
	return allowed, nil
}

func isBlockedIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return true
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

type requestSpec struct {
	method      string
	rawURL      string
	cacheKey    string
	headers     map[string]string
	formEncoded string
}

func headerDigestCacheKey(method, rawURL string, headers map[string]string) string {
	if len(headers) == 0 && method == http.MethodGet {
		return rawURL
	}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	h := sha256.New()
	for _, k := range keys {
		_, _ = io.WriteString(h, strings.ToLower(strings.TrimSpace(k)))
		_, _ = io.WriteString(h, ":")
		_, _ = io.WriteString(h, headers[k])
		_, _ = io.WriteString(h, "\n")
	}
	sum := h.Sum(nil)
	return method + "\x00" + rawURL + "\x00" + hex.EncodeToString(sum)
}

func formDigestCacheKey(rawURL, encodedForm string) string {
	sum := sha256.Sum256([]byte(encodedForm))
	return http.MethodPost + "\x00" + rawURL + "\x00" + hex.EncodeToString(sum[:])
}

// GetJSON fetches rawURL and unmarshals the JSON response into dst.
// Successful valid JSON responses are cached in memory by rawURL.
func (c *Client) GetJSON(ctx context.Context, rawURL string, dst any) error {
	_, err := c.GetJSONConditional(ctx, rawURL, dst, nil)
	return err
}

// GetJSONConditional fetches rawURL, unmarshals JSON into dst, and caches the raw body
// only when shouldCache is nil or returns true after decoding.
// It reports whether the response was served from cache and records the lookup in ctx telemetry.
func (c *Client) GetJSONConditional(ctx context.Context, rawURL string, dst any, shouldCache func() bool) (bool, error) {
	return c.doCachedJSON(ctx, requestSpec{
		method:   http.MethodGet,
		rawURL:   rawURL,
		cacheKey: rawURL,
	}, dst, shouldCache)
}

// GetJSONWithHeadersConditional fetches rawURL with custom HTTP headers (such as Bmx-Token),
// unmarshals JSON into dst, and caches valid responses isolated by a SHA-256 digest of headers
// without storing or logging secret header values.
func (c *Client) GetJSONWithHeadersConditional(ctx context.Context, rawURL string, headers map[string]string, dst any, shouldCache func() bool) (bool, error) {
	clonedHeaders := make(map[string]string, len(headers))
	for k, v := range headers {
		if trimmedKey := strings.TrimSpace(k); trimmedKey != "" {
			clonedHeaders[trimmedKey] = v
		}
	}
	return c.doCachedJSON(ctx, requestSpec{
		method:   http.MethodGet,
		rawURL:   rawURL,
		cacheKey: headerDigestCacheKey(http.MethodGet, rawURL, clonedHeaders),
		headers:  clonedHeaders,
	}, dst, shouldCache)
}

// PostFormJSONConditional sends an SSRF-protected application/x-www-form-urlencoded POST query
// (used by read-only RPC APIs such as INEGI Sakbe v3.1), unmarshals JSON into dst, and caches
// valid responses isolated by a SHA-256 digest of the encoded form without logging form secrets.
func (c *Client) PostFormJSONConditional(ctx context.Context, rawURL string, form url.Values, dst any, shouldCache func() bool) (bool, error) {
	var encoded string
	if form != nil {
		encoded = form.Encode()
	}
	return c.doCachedJSON(ctx, requestSpec{
		method:      http.MethodPost,
		rawURL:      rawURL,
		cacheKey:    formDigestCacheKey(rawURL, encoded),
		formEncoded: encoded,
	}, dst, shouldCache)
}

func (c *Client) doCachedJSON(ctx context.Context, spec requestSpec, dst any, shouldCache func() bool) (bool, error) {
	start := c.now()
	if cached, ok := c.cache.Get(spec.cacheKey); ok {
		if err := json.Unmarshal(cached, dst); err == nil {
			RecordCacheStatus(ctx, true)
			c.logger.Debug("cache hit", "method", spec.method, "url", RedactURL(spec.rawURL))
			if c.upstreamLogHook != nil {
				bodyVal, totalBytes, truncated := formatLogBody(cached, c.upstreamLogMaxBodyBytes)
				c.emitUpstreamLog(UpstreamLogEvent{
					RequestID:         RequestIDFromContext(ctx),
					Kind:              "json_api",
					Method:            spec.method,
					URL:               stripURLUserInfo(spec.rawURL),
					CacheHit:          true,
					StatusCode:        http.StatusOK,
					ContentType:       "application/json",
					DurationMs:        c.now().Sub(start).Milliseconds(),
					ResponseBytes:     totalBytes,
					ResponseTruncated: truncated,
					ResponseBody:      bodyVal,
				})
			}
			return true, nil
		}
		// Remove corrupt entry, zero partially decoded dst fields, and refetch cleanly.
		resetDecodeTarget(dst)
		c.cache.Delete(spec.cacheKey)
		c.logger.Warn("cache entry corrupted; refetching", "method", spec.method, "url", RedactURL(spec.rawURL))
	}

	body, err := c.fetchCoalescedSpec(ctx, spec)
	if err != nil {
		RecordCacheStatus(ctx, false)
		return false, err
	}

	if err := json.Unmarshal(body, dst); err != nil {
		RecordCacheStatus(ctx, false)
		return false, fmt.Errorf("%w: decode json from %s: %v", ErrInvalidJSON, RedactURL(spec.rawURL), err)
	}

	if shouldCache == nil || shouldCache() {
		c.cache.Set(spec.cacheKey, body)
	}
	RecordCacheStatus(ctx, false)
	return false, nil
}

// GetBytesConditional fetches rawURL using the resilient cached/coalesced client, validates the
// response payload when validate is non-nil, and caches valid payloads within cache size bounds.
func (c *Client) GetBytesConditional(ctx context.Context, rawURL string, validate func([]byte) error) ([]byte, bool, error) {
	start := c.now()
	if cached, ok := c.cache.Get(rawURL); ok {
		if validate == nil || validate(cached) == nil {
			RecordCacheStatus(ctx, true)
			c.logger.Debug("cache hit", "url", RedactURL(rawURL))
			if c.upstreamLogHook != nil {
				bodyVal, totalBytes, truncated := formatLogBody(cached, c.upstreamLogMaxBodyBytes)
				c.emitUpstreamLog(UpstreamLogEvent{
					RequestID:         RequestIDFromContext(ctx),
					Kind:              "raw_api",
					Method:            http.MethodGet,
					URL:               stripURLUserInfo(rawURL),
					CacheHit:          true,
					StatusCode:        http.StatusOK,
					DurationMs:        c.now().Sub(start).Milliseconds(),
					ResponseBytes:     totalBytes,
					ResponseTruncated: truncated,
					ResponseBody:      bodyVal,
				})
			}
			return bytes.Clone(cached), true, nil
		}
		c.cache.Delete(rawURL)
		c.logger.Warn("cache entry failed validation; refetching", "url", RedactURL(rawURL))
	}

	body, err := c.fetchCoalesced(ctx, rawURL)
	if err != nil {
		RecordCacheStatus(ctx, false)
		return nil, false, err
	}
	if validate != nil {
		if err := validate(body); err != nil {
			RecordCacheStatus(ctx, false)
			return nil, false, err
		}
	}
	c.cache.Set(rawURL, body)
	RecordCacheStatus(ctx, false)
	return bytes.Clone(body), false, nil
}

// CheckEndpoint performs a single uncached GET request and verifies a 2xx status code.
func (c *Client) CheckEndpoint(ctx context.Context, rawURL string) error {
	_, _, _, err := c.doOnce(ctx, requestSpec{
		method:   http.MethodGet,
		rawURL:   rawURL,
		cacheKey: rawURL,
	}, 1, false)
	return err
}

// CacheTTL reports the active cache TTL, or 0 when caching is disabled.
func (c *Client) CacheTTL() time.Duration {
	if c == nil || c.cache == nil || !c.cache.enabled() {
		return 0
	}
	return c.cache.ttl
}

// FetchPrefix performs an SSRF-protected GET request reading at most maxBytes from the response body.
// It returns the bytes read, whether the body exceeded maxBytes (truncated), and the Content-Type header.
func (c *Client) FetchPrefix(ctx context.Context, rawURL string, maxBytes int64) (data []byte, truncated bool, contentType string, err error) {
	start := c.now()
	var (
		logStatus int
		logBody   []byte
	)
	if c.upstreamLogHook != nil {
		defer func() {
			bodyVal, totalBytes, bodyTruncated := formatLogBody(logBody, c.upstreamLogMaxBodyBytes)
			ev := UpstreamLogEvent{
				RequestID:         RequestIDFromContext(ctx),
				Kind:              "preview_fetch",
				Method:            http.MethodGet,
				URL:               stripURLUserInfo(rawURL),
				Attempt:           1,
				CacheHit:          false,
				StatusCode:        logStatus,
				ContentType:       contentType,
				DurationMs:        c.now().Sub(start).Milliseconds(),
				ResponseBytes:     totalBytes,
				ResponseTruncated: truncated || bodyTruncated,
				ResponseBody:      bodyVal,
			}
			if err != nil {
				ev.Error = err.Error()
			}
			c.emitUpstreamLog(ev)
		}()
	}

	if maxBytes <= 0 {
		return nil, false, "", fmt.Errorf("maxBytes must be greater than 0")
	}
	parsed, parseErr := url.Parse(strings.TrimSpace(rawURL))
	if parseErr != nil {
		return nil, false, "", fmt.Errorf("%w: invalid url", ErrUnsafeURL)
	}
	if err := validatePreviewURL(parsed, c.allowPrivatePreviewHosts); err != nil {
		return nil, false, "", err
	}

	span := sentry.StartSpan(ctx, "http.client")
	span.Description = "GET " + RedactURL(parsed.String())
	defer span.Finish()
	ctx = span.Context()

	req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if reqErr != nil {
		return nil, false, "", fmt.Errorf("build preview request: %w", reqErr)
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, doErr := c.previewClient.Do(req)
	if doErr != nil {
		if ctx.Err() != nil {
			return nil, false, "", ctx.Err()
		}
		if errors.Is(doErr, context.Canceled) {
			return nil, false, "", redactNetErr(doErr)
		}
		if errors.Is(doErr, ErrUnsafeURL) {
			return nil, false, "", doErr
		}
		if isTimeoutError(doErr) {
			return nil, false, "", fmt.Errorf("%w: %v", ErrTimeout, redactNetErr(doErr))
		}
		return nil, false, "", fmt.Errorf("preview request failed: %w", redactNetErr(doErr))
	}
	defer func() { _ = resp.Body.Close() }()
	logStatus = resp.StatusCode
	contentType = resp.Header.Get("Content-Type")
	span.SetData("http.status_code", resp.StatusCode)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		logBody = body
		return nil, false, contentType, &HTTPError{
			StatusCode:  resp.StatusCode,
			URL:         RedactURL(parsed.String()),
			BodySnippet: snippet(body, maxSnippetRunes),
		}
	}

	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if readErr != nil {
		if ctx.Err() != nil {
			return nil, false, contentType, ctx.Err()
		}
		if errors.Is(readErr, context.Canceled) {
			return nil, false, contentType, redactNetErr(readErr)
		}
		if isTimeoutError(readErr) {
			return nil, false, contentType, fmt.Errorf("%w: %v", ErrTimeout, redactNetErr(readErr))
		}
		return nil, false, contentType, fmt.Errorf("read preview body: %w", redactNetErr(readErr))
	}

	truncated = int64(len(data)) > maxBytes
	if truncated {
		data = data[:maxBytes]
	}
	logBody = data
	return data, truncated, contentType, nil
}

// fetchCoalesced deduplicates concurrent identical GET requests (singleflight) while
// canceling the upstream call only when all waiting callers have canceled.
func (c *Client) fetchCoalesced(ctx context.Context, rawURL string) ([]byte, error) {
	return c.fetchCoalescedSpec(ctx, requestSpec{
		method:   http.MethodGet,
		rawURL:   rawURL,
		cacheKey: rawURL,
	})
}

func (c *Client) fetchCoalescedSpec(ctx context.Context, spec requestSpec) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	key := spec.cacheKey
	if key == "" {
		key = spec.rawURL
	}

	c.flightMu.Lock()
	if call, ok := c.inFlight[key]; ok {
		call.waiters++
		call.recordWaiterDeadlineLocked(ctx)
		c.flightMu.Unlock()
		return c.waitInFlight(ctx, key, call)
	}

	fetchCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	call := &inFlightCall{
		done:    make(chan struct{}),
		waiters: 1,
		cancel:  cancel,
	}
	call.recordWaiterDeadlineLocked(ctx)
	c.inFlight[key] = call
	c.flightMu.Unlock()

	go func() {
		body, err := c.fetchWithRetrySpec(fetchCtx, spec, func() (time.Time, bool) {
			return c.callEffectiveDeadline(call)
		})
		c.flightMu.Lock()
		if cur, ok := c.inFlight[key]; ok && cur == call {
			delete(c.inFlight, key)
		}
		c.flightMu.Unlock()
		cancel()
		call.body = body
		call.err = err
		close(call.done)
	}()

	return c.waitInFlight(ctx, key, call)
}

func (c *Client) waitInFlight(ctx context.Context, key string, call *inFlightCall) ([]byte, error) {
	select {
	case <-call.done:
		return call.body, call.err
	case <-ctx.Done():
		c.flightMu.Lock()
		call.waiters--
		if call.waiters == 0 {
			if cur, ok := c.inFlight[key]; ok && cur == call {
				delete(c.inFlight, key)
			}
			call.cancel()
		}
		c.flightMu.Unlock()
		return nil, ctx.Err()
	}
}

func (call *inFlightCall) recordWaiterDeadlineLocked(ctx context.Context) {
	if call.hasUnboundedWaiter {
		return
	}
	dl, ok := ctx.Deadline()
	if !ok {
		call.hasUnboundedWaiter = true
		return
	}
	if call.maxDeadline.IsZero() || dl.After(call.maxDeadline) {
		call.maxDeadline = dl
	}
}

func (c *Client) callEffectiveDeadline(call *inFlightCall) (time.Time, bool) {
	if call == nil {
		return time.Time{}, false
	}
	c.flightMu.Lock()
	defer c.flightMu.Unlock()
	if call.hasUnboundedWaiter || call.maxDeadline.IsZero() {
		return time.Time{}, false
	}
	return call.maxDeadline, true
}

func (c *Client) fetchWithRetrySpec(ctx context.Context, spec requestSpec, deadlineFn func() (time.Time, bool)) ([]byte, error) {
	var lastErr error

	for attempt := 1; attempt <= c.maxAttempts; attempt++ {
		body, retryable, retryAfter, err := c.doOnceWithDeadline(ctx, spec, attempt, true, deadlineFn)
		if err == nil {
			return body, nil
		}
		lastErr = err

		if !retryable || attempt == c.maxAttempts || ctx.Err() != nil {
			return nil, lastErr
		}

		delay := c.computeDelay(attempt, retryAfter)
		c.logger.Warn("retrying http request",
			"method", spec.method,
			"url", RedactURL(spec.rawURL),
			"attempt", attempt,
			"max_attempts", c.maxAttempts,
			"delay", delay.String(),
			"error", err,
		)

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return nil, ctx.Err()
		case <-timer.C:
		}
	}

	return nil, lastErr
}

func (c *Client) doOnce(ctx context.Context, spec requestSpec, attempt int, logUpstream bool) (body []byte, retryable bool, retryAfter time.Duration, err error) {
	return c.doOnceWithDeadline(ctx, spec, attempt, logUpstream, ctx.Deadline)
}

func (c *Client) doOnceWithDeadline(ctx context.Context, spec requestSpec, attempt int, logUpstream bool, deadlineFn func() (time.Time, bool)) (body []byte, retryable bool, retryAfter time.Duration, err error) {
	method := spec.method
	if method == "" {
		method = http.MethodGet
	}
	rawURL := spec.rawURL
	start := c.now()
	var (
		logStatus      int
		logContentType string
		logBody        []byte
	)
	if logUpstream && c.upstreamLogHook != nil {
		defer func() {
			bodyVal, totalBytes, truncated := formatLogBody(logBody, c.upstreamLogMaxBodyBytes)
			ev := UpstreamLogEvent{
				RequestID:         RequestIDFromContext(ctx),
				Kind:              "json_api",
				Method:            method,
				URL:               stripURLUserInfo(rawURL),
				Attempt:           attempt,
				CacheHit:          false,
				StatusCode:        logStatus,
				ContentType:       logContentType,
				DurationMs:        c.now().Sub(start).Milliseconds(),
				ResponseBytes:     totalBytes,
				ResponseTruncated: truncated,
				ResponseBody:      bodyVal,
			}
			if err != nil {
				ev.Error = err.Error()
			}
			c.emitUpstreamLog(ev)
		}()
	}

	safeURL := RedactURL(rawURL)
	parsed, parseErr := url.Parse(strings.TrimSpace(rawURL))
	if parseErr != nil {
		return nil, false, 0, fmt.Errorf("%w: invalid url %s", ErrUnsafeURL, safeURL)
	}
	if err := validateJSONTargetURL(parsed); err != nil {
		return nil, false, 0, err
	}

	span := sentry.StartSpan(ctx, "http.client")
	span.Description = method + " " + safeURL
	defer span.Finish()
	ctx = span.Context()

	var bodyReader io.Reader
	if method == http.MethodPost {
		bodyReader = strings.NewReader(spec.formEncoded)
	}
	req, reqErr := http.NewRequestWithContext(ctx, method, parsed.String(), bodyReader)
	if reqErr != nil {
		return nil, false, 0, fmt.Errorf("build request for %s: %w", safeURL, reqErr)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range spec.headers {
		req.Header.Set(k, v)
	}

	resp, doErr := c.httpClient.Do(req)
	if doErr != nil {
		if ctx.Err() != nil {
			return nil, false, 0, ctx.Err()
		}
		if errors.Is(doErr, context.Canceled) {
			return nil, false, 0, redactNetErr(doErr)
		}
		if errors.Is(doErr, ErrUnsafeURL) {
			return nil, false, 0, redactNetErr(doErr)
		}
		var dnsErr *net.DNSError
		if errors.As(doErr, &dnsErr) && dnsErr.IsNotFound {
			return nil, false, 0, fmt.Errorf("request %s: %w", safeURL, redactNetErr(doErr))
		}
		if IsTLSCertError(doErr) {
			return nil, false, 0, fmt.Errorf("request %s: %w", safeURL, redactNetErr(doErr))
		}
		if isTimeoutError(doErr) {
			retryHeaderStall := attempt == 1 && !isDialOrTLSTimeout(doErr) && hasHeaderRetryBudget(ctx, deadlineFn, c.timeout, c.baseBackoff)
			return nil, retryHeaderStall, 0, fmt.Errorf("%w: request %s: %v", ErrTimeout, safeURL, redactNetErr(doErr))
		}
		return nil, true, 0, fmt.Errorf("request %s: %w", safeURL, redactNetErr(doErr))
	}
	defer func() { _ = resp.Body.Close() }()
	logStatus = resp.StatusCode
	logContentType = resp.Header.Get("Content-Type")
	span.SetData("http.status_code", resp.StatusCode)

	body, readErr := readBodyLimited(resp.Body, maxBodyBytes)
	if readErr != nil {
		if errors.Is(readErr, ErrBodyTooLarge) {
			return nil, false, 0, fmt.Errorf("read body from %s: %w", safeURL, readErr)
		}
		if ctx.Err() != nil {
			return nil, false, 0, ctx.Err()
		}
		if errors.Is(readErr, context.Canceled) {
			return nil, false, 0, redactNetErr(readErr)
		}
		if isTimeoutError(readErr) {
			return nil, false, 0, fmt.Errorf("%w: read body from %s: %v", ErrTimeout, safeURL, redactNetErr(readErr))
		}
		return nil, true, 0, fmt.Errorf("read body from %s: %w", safeURL, redactNetErr(readErr))
	}
	logBody = body

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return body, false, 0, nil
	}

	httpErr := &HTTPError{
		StatusCode:  resp.StatusCode,
		URL:         safeURL,
		BodySnippet: snippet(body, maxSnippetRunes),
	}

	if isRetryableStatusCode(resp.StatusCode) {
		ra := parseRetryAfter(resp.Header.Get("Retry-After"), c.now())
		if ra > maxRetryAfter {
			return nil, false, 0, httpErr
		}
		return nil, true, ra, httpErr
	}

	return nil, false, 0, httpErr
}

func isRetryableStatusCode(code int) bool {
	switch code {
	case http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func resetDecodeTarget(dst any) {
	if dst == nil {
		return
	}
	rv := reflect.ValueOf(dst)
	if rv.Kind() == reflect.Pointer && !rv.IsNil() {
		rv.Elem().SetZero()
	}
}

func (c *Client) emitUpstreamLog(ev UpstreamLogEvent) {
	if c.upstreamLogHook == nil {
		return
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = c.now().UTC()
	}
	c.upstreamLogHook(ev)
}

func formatLogBody(body []byte, maxBytes int) (any, int, bool) {
	total := len(body)
	if total == 0 {
		return nil, 0, false
	}
	truncated := false
	payload := body
	if maxBytes > 0 && len(payload) > maxBytes {
		payload = payload[:maxBytes]
		truncated = true
	}
	if !truncated && json.Valid(payload) {
		raw := make(json.RawMessage, len(payload))
		copy(raw, payload)
		return raw, total, false
	}
	return strings.ToValidUTF8(string(payload), "\uFFFD"), total, truncated
}

func stripURLUserInfo(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return RedactURL(trimmed)
	}
	u.User = nil
	if safePath := redactSensitivePath(u.Path); safePath != u.Path {
		u.Path = safePath
		u.RawPath = ""
	}
	if u.RawQuery != "" {
		vals, qErr := url.ParseQuery(u.RawQuery)
		if qErr != nil {
			u.RawQuery = ""
		} else {
			modified := false
			for k := range vals {
				if _, sensitive := sensitiveQueryParamNames[strings.ToLower(strings.TrimSpace(k))]; sensitive {
					vals.Set(k, "<redacted>")
					modified = true
				}
			}
			if modified {
				u.RawQuery = vals.Encode()
			}
		}
	}
	return u.String()
}

func redactNetErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		cloned := *ue
		cloned.URL = RedactURL(ue.URL)
		return &cloned
	}
	return err
}

func isTimeoutError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func isDialOrTLSTimeout(err error) bool {
	if err == nil {
		return false
	}
	var tlsTimeoutErr *tlsHandshakeTimeoutError
	if errors.As(err, &tlsTimeoutErr) {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "tls handshake timeout")
}

func hasHeaderRetryBudget(ctx context.Context, deadlineFn func() (time.Time, bool), clientTimeout, baseBackoff time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	if deadlineFn == nil {
		return true
	}
	dl, ok := deadlineFn()
	if !ok {
		return true
	}
	minAttemptBudget := min(minHeaderRetryBudget, max(clientTimeout/2, 20*time.Millisecond))
	return time.Until(dl) >= baseBackoff+minAttemptBudget
}

func (c *Client) computeDelay(attempt int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		if retryAfter > maxRetryAfter {
			return maxRetryAfter
		}
		return retryAfter
	}

	delay := c.baseBackoff
	for i := 1; i < attempt; i++ {
		delay *= 2
		if delay > maxRetryAfter {
			delay = maxRetryAfter
			break
		}
	}

	// Add up to 25% jitter to spread concurrent retries.
	jitterMax := delay / 4
	if jitterMax > 0 {
		delay += rand.N(jitterMax)
	}
	if delay > maxRetryAfter {
		return maxRetryAfter
	}
	return delay
}

func readBodyLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w (%d bytes)", ErrBodyTooLarge, limit)
	}
	return data, nil
}

func parseRetryAfter(val string, now time.Time) time.Duration {
	val = strings.TrimSpace(val)
	if val == "" {
		return 0
	}
	if secs, err := strconv.Atoi(val); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(val); err == nil {
		if d := t.Sub(now); d > 0 {
			if d < minHTTPDateRetryAfter {
				return minHTTPDateRetryAfter
			}
			return d
		}
	}
	return 0
}

func snippet(b []byte, maxRunes int) string {
	s := strings.TrimSpace(string(b))
	if s == "" {
		return ""
	}
	s = strings.Join(strings.Fields(s), " ")
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes]) + "..."
}
