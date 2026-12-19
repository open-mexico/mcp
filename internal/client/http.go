package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"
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

	maxBodyBytes    = 10 << 20 // 10 MiB safety cap per response
	maxSnippetBytes = 512
	maxRetryAfter   = 10 * time.Second
)

// Options configures a resilient HTTP Client with retry and in-memory caching.
type Options struct {
	Timeout         time.Duration
	MaxAttempts     int
	BaseBackoff     time.Duration
	UserAgent       string
	CacheTTL        time.Duration
	CacheMaxEntries int
	Logger          *slog.Logger
	HTTPClient      *http.Client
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
	httpClient  *http.Client
	cache       *Cache
	logger      *slog.Logger
	maxAttempts int
	baseBackoff time.Duration
	userAgent   string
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

	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: timeout}
	}

	return &Client{
		httpClient:  httpClient,
		cache:       NewCache(opts.CacheTTL, opts.CacheMaxEntries),
		logger:      logger,
		maxAttempts: maxAttempts,
		baseBackoff: baseBackoff,
		userAgent:   userAgent,
	}
}

// GetJSON fetches rawURL and unmarshals the JSON response into dst.
// Successful valid JSON responses are cached in memory by rawURL.
func (c *Client) GetJSON(ctx context.Context, rawURL string, dst any) error {
	if cached, ok := c.cache.Get(rawURL); ok {
		if err := json.Unmarshal(cached, dst); err == nil {
			c.logger.Debug("cache hit", "url", rawURL)
			return nil
		}
		// Remove corrupt entry and refetch cleanly.
		c.cache.Delete(rawURL)
		c.logger.Warn("cache entry corrupted; refetching", "url", rawURL)
	}

	body, err := c.fetchWithRetry(ctx, rawURL)
	if err != nil {
		return err
	}

	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("decode json from %s: %w", rawURL, err)
	}

	c.cache.Set(rawURL, body)
	return nil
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
			"url", rawURL,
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false, 0, fmt.Errorf("build request for %s: %w", rawURL, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return nil, false, 0, err
		}
		return nil, true, 0, fmt.Errorf("request %s: %w", rawURL, err)
	}
	defer resp.Body.Close()

	body, err := readBodyLimited(resp.Body, maxBodyBytes)
	if err != nil {
		return nil, true, 0, fmt.Errorf("read body from %s: %w", rawURL, err)
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return body, false, 0, nil
	}

	httpErr := &HTTPError{
		StatusCode:  resp.StatusCode,
		URL:         rawURL,
		BodySnippet: snippet(body, maxSnippetBytes),
	}

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, true, parseRetryAfter(resp.Header.Get("Retry-After")), httpErr
	}

	return nil, false, 0, httpErr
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
		return nil, fmt.Errorf("response body exceeds %d bytes limit", limit)
	}
	return data, nil
}

func parseRetryAfter(val string) time.Duration {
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
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

func snippet(b []byte, maxBytes int) string {
	s := strings.TrimSpace(string(b))
	if s == "" {
		return ""
	}
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "..."
}
