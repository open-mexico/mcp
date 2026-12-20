package client

import (
	"context"
	"crypto/tls"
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
	"strconv"
	"strings"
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

	maxBodyBytes          = 10 << 20 // 10 MiB safety cap per response
	maxSnippetRunes       = 256
	maxRetryAfter         = 10 * time.Second
	minHTTPDateRetryAfter = 1 * time.Second
	maxPreviewRedirects   = 3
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
	netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
	netip.MustParsePrefix("240.0.0.0/4"),     // reserved / future use
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("64:ff9b::/96"),   // NAT64 well-known prefix
	netip.MustParsePrefix("64:ff9b:1::/48"), // NAT64 local-use prefix
	netip.MustParsePrefix("100::/64"),       // discard-only IPv6
	netip.MustParsePrefix("2001::/32"),      // Teredo tunneling
	netip.MustParsePrefix("2001:db8::/32"),  // documentation IPv6
	netip.MustParsePrefix("2002::/16"),      // 6to4
}

// Options configures a resilient HTTP Client with retry and in-memory caching.
type Options struct {
	Timeout                  time.Duration
	MaxAttempts              int
	BaseBackoff              time.Duration
	UserAgent                string
	CacheTTL                 time.Duration
	CacheMaxEntries          int
	CacheMaxBytes            int64
	CacheDisabled            bool
	Logger                   *slog.Logger
	HTTPClient               *http.Client
	AllowPrivatePreviewHosts bool
	AllowedLoopbackHosts     []string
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

// Client is a reusable HTTP GET client with timeouts, retries, and LRU+TTL caching.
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
	now                      func() time.Time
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
		now:                      time.Now,
	}
}

func newMainHTTPClient(timeout time.Duration, allowPrivate bool, allowedLoopbackHosts []string) *http.Client {
	dialer := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
	}
	allowedLoopback := normalizeLoopbackAllowlist(allowedLoopbackHosts)

	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if allowPrivate {
				return dialer.DialContext(ctx, network, addr)
			}
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid address %q", ErrUnsafeURL, addr)
			}
			if isAllowedLoopbackAddr(addr, host, allowedLoopback) {
				return dialer.DialContext(ctx, network, addr)
			}
			return dialPublicIPs(ctx, dialer, network, addr)
		},
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxPreviewRedirects {
				return fmt.Errorf("%w: too many redirects (max %d)", ErrUnsafeURL, maxPreviewRedirects)
			}
			return validateJSONTargetURL(req.URL)
		},
	}
}

func newPreviewHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:   timeout,
		KeepAlive: 15 * time.Second,
	}

	transport := &http.Transport{
		Proxy:                 nil, // prevent proxy bypass of destination IP validation
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if allowPrivate {
				return dialer.DialContext(ctx, network, addr)
			}
			return dialPublicIPs(ctx, dialer, network, addr)
		},
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxPreviewRedirects {
				return fmt.Errorf("%w: too many redirects (max %d)", ErrUnsafeURL, maxPreviewRedirects)
			}
			return validatePreviewURL(req.URL, allowPrivate)
		},
	}
}

func dialPublicIPs(ctx context.Context, dialer *net.Dialer, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid address %q", ErrUnsafeURL, addr)
	}
	ipAddrs, err := resolvePublicIPs(ctx, host)
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, ipAddr := range ipAddrs {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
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

// RedactURL strips query strings, fragments, and embedded user credentials from rawURL
// so sensitive search parameters or tokens never leak into error messages, logs, or Sentry.
func RedactURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		if idx := strings.IndexByte(trimmed, '?'); idx >= 0 {
			return trimmed[:idx]
		}
		return "invalid-url"
	}
	if u.Scheme == "" || u.Host == "" {
		u.RawQuery = ""
		u.Fragment = ""
		u.User = nil
		return u.String()
	}
	return u.Scheme + "://" + u.Host + u.Path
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
	if cached, ok := c.cache.Get(rawURL); ok {
		if err := json.Unmarshal(cached, dst); err == nil {
			RecordCacheStatus(ctx, true)
			c.logger.Debug("cache hit", "url", RedactURL(rawURL))
			return true, nil
		}
		// Remove corrupt entry and refetch cleanly.
		c.cache.Delete(rawURL)
		c.logger.Warn("cache entry corrupted; refetching", "url", RedactURL(rawURL))
	}

	body, err := c.fetchWithRetry(ctx, rawURL)
	if err != nil {
		RecordCacheStatus(ctx, false)
		return false, err
	}

	if err := json.Unmarshal(body, dst); err != nil {
		RecordCacheStatus(ctx, false)
		return false, fmt.Errorf("%w: decode json from %s: %v", ErrInvalidJSON, RedactURL(rawURL), err)
	}

	if shouldCache == nil || shouldCache() {
		c.cache.Set(rawURL, body)
	}
	RecordCacheStatus(ctx, false)
	return false, nil
}

// CheckEndpoint performs a single uncached GET request and verifies a 2xx status code.
func (c *Client) CheckEndpoint(ctx context.Context, rawURL string) error {
	_, _, _, err := c.doOnce(ctx, rawURL)
	return err
}

// FetchPrefix performs an SSRF-protected GET request reading at most maxBytes from the response body.
// It returns the bytes read, whether the body exceeded maxBytes (truncated), and the Content-Type header.
func (c *Client) FetchPrefix(ctx context.Context, rawURL string, maxBytes int64) ([]byte, bool, string, error) {
	if maxBytes <= 0 {
		return nil, false, "", fmt.Errorf("maxBytes must be greater than 0")
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, false, "", fmt.Errorf("%w: invalid url", ErrUnsafeURL)
	}
	if err := validatePreviewURL(parsed, c.allowPrivatePreviewHosts); err != nil {
		return nil, false, "", err
	}

	span := sentry.StartSpan(ctx, "http.client")
	span.Description = "GET " + RedactURL(parsed.String())
	defer span.Finish()
	ctx = span.Context()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, false, "", fmt.Errorf("build preview request: %w", err)
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.previewClient.Do(req)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return nil, false, "", ctx.Err()
		}
		if errors.Is(err, ErrUnsafeURL) {
			return nil, false, "", err
		}
		if isTimeoutError(err) {
			return nil, false, "", fmt.Errorf("%w: %v", ErrTimeout, redactNetErr(err))
		}
		return nil, false, "", fmt.Errorf("preview request failed: %w", redactNetErr(err))
	}
	defer resp.Body.Close()
	span.SetData("http.status_code", resp.StatusCode)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, false, resp.Header.Get("Content-Type"), &HTTPError{
			StatusCode:  resp.StatusCode,
			URL:         RedactURL(parsed.String()),
			BodySnippet: snippet(body, maxSnippetRunes),
		}
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil && len(data) == 0 {
		if isTimeoutError(err) {
			return nil, false, resp.Header.Get("Content-Type"), fmt.Errorf("%w: %v", ErrTimeout, err)
		}
		return nil, false, resp.Header.Get("Content-Type"), fmt.Errorf("read preview body: %w", err)
	}

	truncated := int64(len(data)) > maxBytes
	if truncated {
		data = data[:maxBytes]
	}
	return data, truncated, resp.Header.Get("Content-Type"), nil
}

func (c *Client) fetchWithRetry(ctx context.Context, rawURL string) ([]byte, error) {
	var lastErr error

	for attempt := 1; attempt <= c.maxAttempts; attempt++ {
		body, retryable, retryAfter, err := c.doOnce(ctx, rawURL)
		if err == nil {
			return body, nil
		}
		lastErr = err

		if !retryable || attempt == c.maxAttempts || ctx.Err() != nil {
			return nil, lastErr
		}

		delay := c.computeDelay(attempt, retryAfter)
		c.logger.Warn("retrying http request",
			"url", RedactURL(rawURL),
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

func (c *Client) doOnce(ctx context.Context, rawURL string) ([]byte, bool, time.Duration, error) {
	safeURL := RedactURL(rawURL)
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, false, 0, fmt.Errorf("%w: invalid url %s", ErrUnsafeURL, safeURL)
	}
	if err := validateJSONTargetURL(parsed); err != nil {
		return nil, false, 0, err
	}

	span := sentry.StartSpan(ctx, "http.client")
	span.Description = "GET " + safeURL
	defer span.Finish()
	ctx = span.Context()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, false, 0, fmt.Errorf("build request for %s: %w", safeURL, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return nil, false, 0, redactNetErr(err)
		}
		if errors.Is(err, ErrUnsafeURL) {
			return nil, false, 0, redactNetErr(err)
		}
		if isTimeoutError(err) {
			return nil, false, 0, fmt.Errorf("%w: request %s: %v", ErrTimeout, safeURL, redactNetErr(err))
		}
		return nil, true, 0, fmt.Errorf("request %s: %w", safeURL, redactNetErr(err))
	}
	defer resp.Body.Close()
	span.SetData("http.status_code", resp.StatusCode)

	body, err := readBodyLimited(resp.Body, maxBodyBytes)
	if err != nil {
		if errors.Is(err, ErrBodyTooLarge) {
			return nil, false, 0, fmt.Errorf("read body from %s: %w", safeURL, err)
		}
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return nil, false, 0, err
		}
		if isTimeoutError(err) {
			return nil, false, 0, fmt.Errorf("%w: read body from %s: %v", ErrTimeout, safeURL, err)
		}
		return nil, true, 0, fmt.Errorf("read body from %s: %w", safeURL, err)
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return body, false, 0, nil
	}

	httpErr := &HTTPError{
		StatusCode:  resp.StatusCode,
		URL:         safeURL,
		BodySnippet: snippet(body, maxSnippetRunes),
	}

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, true, parseRetryAfter(resp.Header.Get("Retry-After"), c.now()), httpErr
	}

	return nil, false, 0, httpErr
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
