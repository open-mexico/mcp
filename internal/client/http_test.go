package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

type samplePayload struct {
	OK    bool   `json:"ok"`
	Value string `json:"value"`
}

func TestClientGetJSONCachesAndSendsHeaders(t *testing.T) {
	var hits atomic.Int32
	var gotUA, gotAccept string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		gotUA = r.Header.Get("User-Agent")
		gotAccept = r.Header.Get("Accept")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"value":"transporte"}`))
	}))
	defer srv.Close()

	c := New(Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              3,
		BaseBackoff:              5 * time.Millisecond,
		UserAgent:                "mcp-mexico/test",
		CacheTTL:                 time.Minute,
		CacheMaxEntries:          10,
		AllowPrivatePreviewHosts: true,
	})

	var first, second samplePayload
	if err := c.GetJSON(context.Background(), srv.URL+"/search", &first); err != nil {
		t.Fatalf("first GetJSON failed: %v", err)
	}
	if err := c.GetJSON(context.Background(), srv.URL+"/search", &second); err != nil {
		t.Fatalf("second GetJSON failed: %v", err)
	}

	if hits.Load() != 1 {
		t.Fatalf("expected 1 upstream hit due to caching, got %d", hits.Load())
	}
	if gotUA != "mcp-mexico/test" {
		t.Fatalf("unexpected User-Agent: %q", gotUA)
	}
	if gotAccept != "application/json" {
		t.Fatalf("unexpected Accept: %q", gotAccept)
	}
	if !first.OK || first.Value != "transporte" || second != first {
		t.Fatalf("unexpected decoded payloads: first=%+v second=%+v", first, second)
	}
}

func TestClientRetriesOn503AndRecovers(t *testing.T) {
	var hits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("temporalmente no disponible"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"value":"recuperado"}`))
	}))
	defer srv.Close()

	c := New(Options{
		MaxAttempts:              3,
		BaseBackoff:              5 * time.Millisecond,
		CacheTTL:                 time.Minute,
		CacheMaxEntries:          10,
		AllowPrivatePreviewHosts: true,
	})

	var out samplePayload
	if err := c.GetJSON(context.Background(), srv.URL, &out); err != nil {
		t.Fatalf("expected retry recovery, got error: %v", err)
	}
	if hits.Load() != 3 {
		t.Fatalf("expected 3 attempts, got %d", hits.Load())
	}
	if out.Value != "recuperado" {
		t.Fatalf("unexpected value: %q", out.Value)
	}
}

func TestClientRetriesOn429WithRetryAfter(t *testing.T) {
	var hits atomic.Int32
	start := time.Now()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("rate limited"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"value":"ok-after-429"}`))
	}))
	defer srv.Close()

	c := New(Options{
		MaxAttempts:              2,
		BaseBackoff:              5 * time.Millisecond,
		AllowPrivatePreviewHosts: true,
	})

	var out samplePayload
	if err := c.GetJSON(context.Background(), srv.URL, &out); err != nil {
		t.Fatalf("expected recovery after 429, got: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 attempts, got %d", hits.Load())
	}
	if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
		t.Fatalf("expected Retry-After delay (~1s), elapsed=%v", elapsed)
	}
}

func TestClientDoesNotRetryOn404(t *testing.T) {
	var hits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"success":false,"error":{"message":"Not found"}}`))
	}))
	defer srv.Close()

	c := New(Options{
		MaxAttempts:              3,
		BaseBackoff:              5 * time.Millisecond,
		AllowPrivatePreviewHosts: true,
	})

	var out samplePayload
	err := c.GetJSON(context.Background(), srv.URL, &out)
	if err == nil {
		t.Fatal("expected error for HTTP 404")
	}
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("expected *HTTPError, got %T: %v", err, err)
	}
	if httpErr.StatusCode != http.StatusNotFound {
		t.Fatalf("expected status 404, got %d", httpErr.StatusCode)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected no retries on 404, got %d hits", hits.Load())
	}
}

func TestClientInvalidJSONNotCached(t *testing.T) {
	var hits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			_, _ = w.Write([]byte(`{not valid json`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"value":"valido"}`))
	}))
	defer srv.Close()

	c := New(Options{
		MaxAttempts:              1,
		CacheTTL:                 time.Minute,
		CacheMaxEntries:          10,
		AllowPrivatePreviewHosts: true,
	})

	var out samplePayload
	if err := c.GetJSON(context.Background(), srv.URL, &out); err == nil {
		t.Fatal("expected decode error on invalid json")
	}
	if err := c.GetJSON(context.Background(), srv.URL, &out); err != nil {
		t.Fatalf("expected valid second call (invalid json must not be cached), got: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 hits, got %d", hits.Load())
	}
	if out.Value != "valido" {
		t.Fatalf("unexpected value: %q", out.Value)
	}
}

func TestClientRespectsTimeoutAndContextCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(500 * time.Millisecond):
			_, _ = w.Write([]byte(`{"ok":true}`))
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()

	c := New(Options{
		Timeout:                  50 * time.Millisecond,
		MaxAttempts:              1,
		AllowPrivatePreviewHosts: true,
	})

	var out samplePayload
	err := c.GetJSON(context.Background(), srv.URL, &out)
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !errors.Is(err, context.DeadlineExceeded) && !strings.Contains(strings.ToLower(err.Error()), "timeout") {
		t.Fatalf("expected deadline/timeout error, got: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.GetJSON(ctx, srv.URL, &out); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got: %v", err)
	}
}

func TestClientBodyTooLargeDoesNotRetry(t *testing.T) {
	var hits atomic.Int32
	oversized := bytes.Repeat([]byte("a"), maxBodyBytes+16)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(oversized)
	}))
	defer srv.Close()

	c := New(Options{
		Timeout:                  5 * time.Second,
		MaxAttempts:              3,
		BaseBackoff:              5 * time.Millisecond,
		AllowPrivatePreviewHosts: true,
	})

	var out samplePayload
	err := c.GetJSON(context.Background(), srv.URL, &out)
	if !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("expected ErrBodyTooLarge, got: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 attempt without retry on body limit exceeded, got %d", hits.Load())
	}
}

func TestClientHeaderTimeoutSingleRetryAndDialTimeoutNoRetry(t *testing.T) {
	t.Run("response header timeout retries once and recovers", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) == 1 {
				select {
				case <-time.After(500 * time.Millisecond):
				case <-r.Context().Done():
				}
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"value":"recovered"}`))
		}))
		defer srv.Close()

		c := New(Options{
			Timeout:                  40 * time.Millisecond,
			MaxAttempts:              3,
			BaseBackoff:              5 * time.Millisecond,
			AllowPrivatePreviewHosts: true,
		})

		var out samplePayload
		if err := c.GetJSON(context.Background(), srv.URL, &out); err != nil {
			t.Fatalf("expected recovery on second attempt after header timeout, got: %v", err)
		}
		if !out.OK || out.Value != "recovered" {
			t.Fatalf("unexpected payload: %+v", out)
		}
		if hits.Load() != 2 {
			t.Fatalf("expected 2 attempts (1 header timeout + 1 recovery), got %d", hits.Load())
		}
	})

	t.Run("persistent response header timeout caps at 2 attempts even when MaxAttempts is 3", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			select {
			case <-time.After(500 * time.Millisecond):
				_, _ = w.Write([]byte(`{"ok":true}`))
			case <-r.Context().Done():
			}
		}))
		defer srv.Close()

		c := New(Options{
			Timeout:                  40 * time.Millisecond,
			MaxAttempts:              3,
			BaseBackoff:              5 * time.Millisecond,
			AllowPrivatePreviewHosts: true,
		})

		var out samplePayload
		err := c.GetJSON(context.Background(), srv.URL, &out)
		if !errors.Is(err, ErrTimeout) {
			t.Fatalf("expected ErrTimeout, got: %v", err)
		}
		if hits.Load() != 2 {
			t.Fatalf("expected at most 2 attempts (1 initial + 1 retry) on header timeout, got %d", hits.Load())
		}
	})

	t.Run("tight caller deadline skips header timeout retry", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			select {
			case <-time.After(500 * time.Millisecond):
			case <-r.Context().Done():
			}
		}))
		defer srv.Close()

		c := New(Options{
			Timeout:                  40 * time.Millisecond,
			MaxAttempts:              3,
			BaseBackoff:              10 * time.Millisecond,
			AllowPrivatePreviewHosts: true,
		})

		ctx, cancel := context.WithTimeout(context.Background(), 55*time.Millisecond)
		defer cancel()

		var out samplePayload
		err := c.GetJSON(ctx, srv.URL, &out)
		if err == nil {
			t.Fatal("expected timeout error")
		}
		if hits.Load() != 1 {
			t.Fatalf("expected 1 attempt when remaining context budget is insufficient, got %d", hits.Load())
		}
	})

	t.Run("dial and TLS handshake timeouts never retry", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
		}{
			{
				name: "tcp dial timeout",
				err: &net.OpError{
					Op:  "dial",
					Net: "tcp",
					Err: context.DeadlineExceeded,
				},
			},
			{
				name: "tls handshake timeout",
				err:  fmt.Errorf("%w: %w", errTLSHandshakeTimeout, context.DeadlineExceeded),
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var attempts atomic.Int32
				hc := &http.Client{
					Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
						attempts.Add(1)
						return nil, &url.Error{Op: "Get", URL: req.URL.String(), Err: tc.err}
					}),
				}
				c := New(Options{
					Timeout:     time.Second,
					MaxAttempts: 3,
					BaseBackoff: 5 * time.Millisecond,
					HTTPClient:  hc,
				})
				var out samplePayload
				err := c.GetJSON(context.Background(), "https://datos.qroo.gob.mx/api/3/action/package_search", &out)
				if !errors.Is(err, ErrTimeout) {
					t.Fatalf("expected ErrTimeout, got %v", err)
				}
				if attempts.Load() != 1 {
					t.Fatalf("expected 1 attempt without retry for %s, got %d", tc.name, attempts.Load())
				}
			})
		}
	})

	t.Run("HTTP2 ping budget completes within DefaultTimeout", func(t *testing.T) {
		cfg := newHTTP2Config(DefaultTimeout)
		if cfg.SendPingTimeout <= 0 || cfg.PingTimeout <= 0 {
			t.Fatalf("expected positive HTTP/2 ping timeouts, got %+v", cfg)
		}
		if cfg.SendPingTimeout+cfg.PingTimeout >= DefaultTimeout {
			t.Fatalf("SendPingTimeout (%v) + PingTimeout (%v) must be strictly less than DefaultTimeout (%v)", cfg.SendPingTimeout, cfg.PingTimeout, DefaultTimeout)
		}
	})
}

func TestParseRetryAfterHTTPDateFloorAndSeconds(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	if got := parseRetryAfter("", now); got != 0 {
		t.Errorf("empty: got %v, want 0", got)
	}
	if got := parseRetryAfter("-5", now); got != 0 {
		t.Errorf("negative seconds: got %v, want 0", got)
	}
	if got := parseRetryAfter("3", now); got != 3*time.Second {
		t.Errorf("seconds: got %v, want 3s", got)
	}
	// HTTP-date only 300ms in the future should be floored to 1s.
	nearFuture := now.Add(300 * time.Millisecond).Format(http.TimeFormat)
	// Truncation to second in http.TimeFormat means now.Add(1s) - now.Add(600ms) = 400ms.
	base := now.Add(600 * time.Millisecond)
	if got := parseRetryAfter(now.Add(1*time.Second).Format(http.TimeFormat), base); got != minHTTPDateRetryAfter {
		t.Errorf("near future HTTP-date: got %v, want %v (nearFuture=%s)", got, minHTTPDateRetryAfter, nearFuture)
	}
	// HTTP-date 5s in the future preserves duration.
	if got := parseRetryAfter(now.Add(5*time.Second).Format(http.TimeFormat), now); got != 5*time.Second {
		t.Errorf("future HTTP-date: got %v, want 5s", got)
	}
	// Past HTTP-date returns 0.
	if got := parseRetryAfter(now.Add(-2*time.Second).Format(http.TimeFormat), now); got != 0 {
		t.Errorf("past HTTP-date: got %v, want 0", got)
	}
}

func TestClientGetJSONConditionalAndTelemetry(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/fail" {
			_, _ = w.Write([]byte(`{"ok":false,"value":"err"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"value":"cached"}`))
	}))
	defer srv.Close()

	c := New(Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		CacheTTL:                 time.Minute,
		CacheMaxEntries:          10,
		AllowPrivatePreviewHosts: true,
	})

	// When shouldCache returns false, response must not be cached.
	var p samplePayload
	ctx, tel := WithCacheTelemetry(context.Background())
	hit, err := c.GetJSONConditional(ctx, srv.URL+"/fail", &p, func() bool { return p.OK })
	if err != nil || hit {
		t.Fatalf("first fail call: hit=%v err=%v", hit, err)
	}
	hit, err = c.GetJSONConditional(ctx, srv.URL+"/fail", &p, func() bool { return p.OK })
	if err != nil || hit {
		t.Fatalf("second fail call should miss cache: hit=%v err=%v", hit, err)
	}
	if hits.Load() != 2 || tel.Misses() != 2 || tel.Hits() != 0 {
		t.Fatalf("unexpected fail telemetry: upstream_hits=%d tel_hits=%d tel_misses=%d", hits.Load(), tel.Hits(), tel.Misses())
	}

	// When shouldCache returns true, second call hits cache.
	ctx2, tel2 := WithCacheTelemetry(context.Background())
	hit, err = c.GetJSONConditional(ctx2, srv.URL+"/ok", &p, func() bool { return p.OK })
	if err != nil || hit {
		t.Fatalf("first ok call: hit=%v err=%v", hit, err)
	}
	hit, err = c.GetJSONConditional(ctx2, srv.URL+"/ok", &p, func() bool { return p.OK })
	if err != nil || !hit {
		t.Fatalf("second ok call should hit cache: hit=%v err=%v", hit, err)
	}
	if hits.Load() != 3 || tel2.Hits() != 1 || tel2.Misses() != 1 {
		t.Fatalf("unexpected ok telemetry: upstream_hits=%d tel_hits=%d tel_misses=%d", hits.Load(), tel2.Hits(), tel2.Misses())
	}
}

func TestHTTPErrorAndInvalidJSONSentinel(t *testing.T) {
	e1 := &HTTPError{StatusCode: 500, URL: "https://example.com"}
	if got := e1.Error(); got != "http 500 from https://example.com" {
		t.Fatalf("unexpected HTTPError without snippet: %q", got)
	}
	e2 := &HTTPError{StatusCode: 400, URL: "https://example.com", BodySnippet: "bad request"}
	if got := e2.Error(); got != "http 400 from https://example.com: bad request" {
		t.Fatalf("unexpected HTTPError with snippet: %q", got)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not-json`))
	}))
	defer srv.Close()

	c := New(Options{MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	var p samplePayload
	if err := c.GetJSON(context.Background(), srv.URL, &p); !errors.Is(err, ErrInvalidJSON) {
		t.Fatalf("expected ErrInvalidJSON, got %v", err)
	}
}

func TestSnippetRuneSafeUTF8(t *testing.T) {
	input := strings.Repeat("áéíóú🚇", 20)
	got := snippet([]byte(input), 10)
	if !utf8.ValidString(got) {
		t.Fatalf("snippet produced invalid UTF-8: %q", got)
	}
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("expected ellipsis suffix, got %q", got)
	}
	withoutEllipsis := strings.TrimSuffix(got, "...")
	if utf8.RuneCountInString(withoutEllipsis) != 10 {
		t.Fatalf("expected 10 runes before ellipsis, got %d (%q)", utf8.RuneCountInString(withoutEllipsis), withoutEllipsis)
	}
}

func TestFetchPrefixSSRFAndTruncation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		_, _ = w.Write([]byte("col1,col2\n1,2\n3,4\n5,6\n"))
	}))
	defer srv.Close()

	// Default client blocks loopback and metadata IPs.
	safeClient := New(Options{Timeout: 2 * time.Second})
	for _, blockedURL := range []string{
		srv.URL,
		"http://127.0.0.1:80/secret",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]:80/secret",
		"file:///etc/passwd",
	} {
		if _, _, _, err := safeClient.FetchPrefix(context.Background(), blockedURL, 1024); !errors.Is(err, ErrUnsafeURL) {
			t.Errorf("FetchPrefix(%q): expected ErrUnsafeURL, got %v", blockedURL, err)
		}
	}

	// Test client allowing private hosts verifies bounded prefix reading.
	testClient := New(Options{
		Timeout:                  2 * time.Second,
		AllowPrivatePreviewHosts: true,
	})
	data, truncated, ct, err := testClient.FetchPrefix(context.Background(), srv.URL, 12)
	if err != nil {
		t.Fatalf("FetchPrefix failed: %v", err)
	}
	if !truncated || len(data) != 12 {
		t.Fatalf("expected truncated=true len=12, got truncated=%v len=%d data=%q", truncated, len(data), data)
	}
	if !strings.Contains(ct, "text/csv") {
		t.Fatalf("unexpected content type: %q", ct)
	}

	fullData, truncated, _, err := testClient.FetchPrefix(context.Background(), srv.URL, 1024)
	if err != nil || truncated || !strings.Contains(string(fullData), "5,6") {
		t.Fatalf("expected full read, got truncated=%v err=%v data=%q", truncated, err, fullData)
	}

	if err := testClient.CheckEndpoint(context.Background(), srv.URL); err != nil {
		t.Fatalf("CheckEndpoint failed: %v", err)
	}
	if _, _, _, err := testClient.FetchPrefix(context.Background(), srv.URL, 0); err == nil {
		t.Fatal("expected error for zero maxBytes")
	}
}

func TestIsBlockedIP(t *testing.T) {
	if !isBlockedIP(netip.Addr{}) {
		t.Error("expected invalid addr to be blocked")
	}
	blocked := []string{
		"0.0.0.0", "0.0.0.1", "127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1",
		"169.254.169.254", "100.64.0.1", "192.0.0.1", "192.0.2.1", "198.18.0.1",
		"198.51.100.1", "203.0.113.1", "240.0.0.1", "255.255.255.255",
		"::1", "fe80::1", "64:ff9b::169.254.169.254", "64:ff9b:1::1",
		"100::1", "2001::1", "2001:db8::1", "2002:7f00:0001::",
	}
	for _, s := range blocked {
		if !isBlockedIP(netip.MustParseAddr(s)) {
			t.Errorf("expected %s to be blocked", s)
		}
	}
	if isBlockedIP(netip.MustParseAddr("1.1.1.1")) {
		t.Error("expected public IP 1.1.1.1 to be allowed")
	}
}

func TestFetchPrefixBlocksPortsAndUserinfo(t *testing.T) {
	safeClient := New(Options{Timeout: 2 * time.Second})
	for _, raw := range []string{
		"http://1.1.1.1:22/banner",
		"http://1.1.1.1:6379/",
		"http://1.1.1.1:8080/data.csv",
		"http://user:pass@example.com/data.csv",
		"https://example.com:8443/data.csv",
	} {
		if _, _, _, err := safeClient.FetchPrefix(context.Background(), raw, 1024); !errors.Is(err, ErrUnsafeURL) {
			t.Errorf("FetchPrefix(%q): expected ErrUnsafeURL, got %v", raw, err)
		}
	}
}

func TestMainHTTPClientRedirectLimit(t *testing.T) {
	var hops atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hops.Add(1)
		http.Redirect(w, r, "/next", http.StatusFound)
		_ = n
	}))
	defer srv.Close()

	c := New(Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		AllowPrivatePreviewHosts: true,
	})
	var out samplePayload
	err := c.GetJSON(context.Background(), srv.URL+"/start", &out)
	if !errors.Is(err, ErrUnsafeURL) {
		t.Fatalf("expected ErrUnsafeURL for excessive redirects, got %v", err)
	}
	if hops.Load() > maxRedirects {
		t.Fatalf("followed too many redirects: %d", hops.Load())
	}
}

func TestCacheDisabledOptionOverridesDefaultBytes(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"value":"fresh"}`))
	}))
	defer srv.Close()

	c := New(Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		CacheTTL:                 time.Minute,
		CacheMaxEntries:          10,
		CacheMaxBytes:            0,
		CacheDisabled:            true,
		AllowPrivatePreviewHosts: true,
	})

	var p samplePayload
	if err := c.GetJSON(context.Background(), srv.URL+"/search", &p); err != nil {
		t.Fatalf("first call failed: %v", err)
	}
	if err := c.GetJSON(context.Background(), srv.URL+"/search", &p); err != nil {
		t.Fatalf("second call failed: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 upstream hits when CacheDisabled is true, got %d", hits.Load())
	}
}

func TestMainHTTPClientUnsafeRedirectDoesNotRetry(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
	}))
	defer srv.Close()

	c := New(Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              3,
		BaseBackoff:              5 * time.Millisecond,
		AllowPrivatePreviewHosts: true,
	})
	var out samplePayload
	err := c.GetJSON(context.Background(), srv.URL+"/start", &out)
	if !errors.Is(err, ErrUnsafeURL) {
		t.Fatalf("expected ErrUnsafeURL, got %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 attempt without retrying ErrUnsafeURL, got %d", hits.Load())
	}
}

func TestRedactURLAndErrorRedaction(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "", want: ""},
		{in: "https://user:pass@datamx.io/api/3/action/package_search?q=secreto#frag", want: "https://datamx.io/api/3/action/package_search"},
		{in: "https://datamx.io/path?a=1&b=2", want: "https://datamx.io/path"},
		{in: "/relative/path?token=xyz#h", want: "/relative/path"},
		{in: "://bad?secret=1", want: "://bad"},
		{in: "http://[::1", want: "invalid-url"},
	}
	for _, tc := range cases {
		if got := RedactURL(tc.in); got != tc.want {
			t.Errorf("RedactURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/err":
			w.WriteHeader(http.StatusInternalServerError)
		case "/badjson":
			_, _ = w.Write([]byte("{invalid"))
		case "/slow":
			select {
			case <-time.After(300 * time.Millisecond):
			case <-r.Context().Done():
			}
		}
	}))
	defer srv.Close()

	c := New(Options{Timeout: 50 * time.Millisecond, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	var p samplePayload

	err := c.GetJSON(context.Background(), srv.URL+"/err?q=datos_privados", &p)
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("expected *HTTPError, got %v", err)
	}
	if strings.Contains(httpErr.URL, "datos_privados") || strings.Contains(httpErr.Error(), "?") {
		t.Fatalf("HTTPError leaked query string: %q", httpErr.Error())
	}

	err = c.GetJSON(context.Background(), srv.URL+"/badjson?q=datos_privados", &p)
	if !errors.Is(err, ErrInvalidJSON) || strings.Contains(err.Error(), "datos_privados") || strings.Contains(err.Error(), "?") {
		t.Fatalf("ErrInvalidJSON leaked query string: %v", err)
	}

	err = c.GetJSON(context.Background(), srv.URL+"/slow?q=datos_privados", &p)
	if !errors.Is(err, ErrTimeout) || strings.Contains(err.Error(), "datos_privados") || strings.Contains(err.Error(), "?") {
		t.Fatalf("ErrTimeout leaked query string: %v", err)
	}
}

func TestResolvePublicIPs(t *testing.T) {
	ips, err := resolvePublicIPs(context.Background(), "1.1.1.1")
	if err != nil || len(ips) != 1 || ips[0].String() != "1.1.1.1" {
		t.Fatalf("expected [1.1.1.1], got ips=%v err=%v", ips, err)
	}
	for _, blocked := range []string{"127.0.0.1", "10.0.0.5", "169.254.169.254", "::1"} {
		if _, err := resolvePublicIPs(context.Background(), blocked); !errors.Is(err, ErrUnsafeURL) {
			t.Errorf("resolvePublicIPs(%q): expected ErrUnsafeURL, got %v", blocked, err)
		}
	}
}

func TestMainHTTPClientBlocksSSRFByDefaultAndAllowsExplicitLoopback(t *testing.T) {
	var allowedHits atomic.Int32
	allowedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowedHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"value":"loopback-ok"}`))
	}))
	defer allowedSrv.Close()

	var otherHits atomic.Int32
	otherSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"value":"should-block"}`))
	}))
	defer otherSrv.Close()

	// Default client blocks loopback, private, metadata, file://, and userinfo URLs without retrying.
	defaultClient := New(Options{Timeout: 2 * time.Second, MaxAttempts: 3, BaseBackoff: 5 * time.Millisecond})
	for _, blockedURL := range []string{
		allowedSrv.URL,
		"http://127.0.0.1:80/secret",
		"http://[::1]:80/secret",
		"http://10.0.0.1/secret",
		"http://169.254.169.254/latest/meta-data/",
		"file:///etc/passwd",
		"http://user:pass@example.com/api",
	} {
		var out samplePayload
		if err := defaultClient.GetJSON(context.Background(), blockedURL, &out); !errors.Is(err, ErrUnsafeURL) {
			t.Errorf("GetJSON(%q): expected ErrUnsafeURL, got %v", blockedURL, err)
		}
		if err := defaultClient.CheckEndpoint(context.Background(), blockedURL); !errors.Is(err, ErrUnsafeURL) {
			t.Errorf("CheckEndpoint(%q): expected ErrUnsafeURL, got %v", blockedURL, err)
		}
	}
	if allowedHits.Load() != 0 {
		t.Fatalf("expected 0 hits on blocked loopback server, got %d", allowedHits.Load())
	}

	// Explicit AllowedLoopbackHosts permits ONLY that exact loopback host:port on the main client
	// and never relaxes FetchPrefix or private non-loopback entries like 169.254.169.254.
	scopedClient := New(Options{
		Timeout:              2 * time.Second,
		MaxAttempts:          1,
		AllowedLoopbackHosts: []string{allowedSrv.Listener.Addr().String(), "169.254.169.254:80", "10.0.0.1:80"},
	})
	var out samplePayload
	if err := scopedClient.GetJSON(context.Background(), allowedSrv.URL+"/ok", &out); err != nil {
		t.Fatalf("expected explicitly allowed loopback server to succeed, got %v", err)
	}
	if !out.OK || out.Value != "loopback-ok" {
		t.Fatalf("unexpected payload: %+v", out)
	}
	if err := scopedClient.GetJSON(context.Background(), otherSrv.URL+"/blocked", &out); !errors.Is(err, ErrUnsafeURL) {
		t.Fatalf("expected other loopback port to stay blocked, got %v", err)
	}
	if err := scopedClient.GetJSON(context.Background(), "http://169.254.169.254:80/latest/meta-data/", &out); !errors.Is(err, ErrUnsafeURL) {
		t.Fatalf("expected non-loopback metadata IP ignored in AllowedLoopbackHosts, got %v", err)
	}
	if _, _, _, err := scopedClient.FetchPrefix(context.Background(), allowedSrv.URL+"/data.csv", 1024); !errors.Is(err, ErrUnsafeURL) {
		t.Fatalf("expected FetchPrefix to stay strictly SSRF-blocked even with AllowedLoopbackHosts, got %v", err)
	}
	if otherHits.Load() != 0 {
		t.Fatalf("expected 0 hits on non-allowlisted loopback server, got %d", otherHits.Load())
	}
}

func TestClientUpstreamLogHook(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/search":
			if attempts.Add(1) == 1 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"error":"busy"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"value":"presupuesto"}`))
		case "/api/large":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"value":"` + strings.Repeat("x", 128) + `"}`))
		case "/preview.csv":
			w.Header().Set("Content-Type", "text/csv")
			_, _ = w.Write([]byte("col1,col2\n1,2\n"))
		case "/health":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var (
		mu     sync.Mutex
		events []UpstreamLogEvent
	)
	c := New(Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              2,
		BaseBackoff:              1 * time.Millisecond,
		CacheTTL:                 time.Minute,
		CacheMaxEntries:          10,
		AllowPrivatePreviewHosts: true,
		UpstreamLogMaxBodyBytes:  64,
		UpstreamLogHook: func(ev UpstreamLogEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		},
	})

	ctx := WithRequestID(context.Background(), "req-abc123")

	// 1. Retryable 503 then 200 -> logs attempt 1 (503) and attempt 2 (200) with query string preserved.
	var out samplePayload
	searchURL := srv.URL + "/api/search?q=presupuesto&rows=5"
	if err := c.GetJSON(ctx, searchURL, &out); err != nil {
		t.Fatalf("GetJSON failed: %v", err)
	}
	if !out.OK || out.Value != "presupuesto" {
		t.Fatalf("unexpected payload: %+v", out)
	}

	// 2. Second identical call hits cache -> logs cache_hit: true.
	if err := c.GetJSON(ctx, searchURL, &out); err != nil {
		t.Fatalf("cached GetJSON failed: %v", err)
	}

	// 3. Large body exceeds UpstreamLogMaxBodyBytes (64) -> logs response_truncated: true.
	if err := c.GetJSON(ctx, srv.URL+"/api/large", &out); err != nil {
		t.Fatalf("large GetJSON failed: %v", err)
	}

	// 4. FetchPrefix -> logs kind: preview_fetch.
	if _, _, _, err := c.FetchPrefix(ctx, srv.URL+"/preview.csv?download=1", 1024); err != nil {
		t.Fatalf("FetchPrefix failed: %v", err)
	}

	// 5. CheckEndpoint (/readyz probe) -> must NOT emit an upstream log event.
	if err := c.CheckEndpoint(ctx, srv.URL+"/health"); err != nil {
		t.Fatalf("CheckEndpoint failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) != 5 {
		t.Fatalf("expected 5 upstream log events (2 attempts + 1 cache hit + 1 large + 1 preview), got %d: %+v", len(events), events)
	}

	if events[0].RequestID != "req-abc123" || events[0].Kind != "json_api" || events[0].Attempt != 1 || events[0].StatusCode != 503 || events[0].CacheHit {
		t.Fatalf("unexpected event[0]: %+v", events[0])
	}
	if events[0].URL != searchURL {
		t.Fatalf("expected full URL with query params %q, got %q", searchURL, events[0].URL)
	}

	if events[1].Attempt != 2 || events[1].StatusCode != 200 || events[1].CacheHit || events[1].Error != "" {
		t.Fatalf("unexpected event[1]: %+v", events[1])
	}
	rawBody, ok := events[1].ResponseBody.(json.RawMessage)
	if !ok || !strings.Contains(string(rawBody), `"presupuesto"`) {
		t.Fatalf("expected json.RawMessage response body on event[1], got %T (%v)", events[1].ResponseBody, events[1].ResponseBody)
	}

	if !events[2].CacheHit || events[2].Kind != "json_api" || events[2].StatusCode != 200 {
		t.Fatalf("expected cache hit event[2], got %+v", events[2])
	}

	if !events[3].ResponseTruncated || events[3].ResponseBytes <= 64 {
		t.Fatalf("expected truncated body on event[3], got %+v", events[3])
	}
	if _, ok := events[3].ResponseBody.(string); !ok {
		t.Fatalf("expected truncated response body stored as string, got %T", events[3].ResponseBody)
	}

	if events[4].Kind != "preview_fetch" || events[4].StatusCode != 200 || !strings.Contains(events[4].URL, "download=1") {
		t.Fatalf("unexpected preview event[4]: %+v", events[4])
	}
	if s, ok := events[4].ResponseBody.(string); !ok || !strings.Contains(s, "col1,col2") {
		t.Fatalf("expected CSV preview body string, got %T (%v)", events[4].ResponseBody, events[4].ResponseBody)
	}
}

func TestClientCoalescesConcurrentIdenticalRequestsAndCancellation(t *testing.T) {
	var hits atomic.Int32
	canceled := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/slow-ok":
			select {
			case <-time.After(60 * time.Millisecond):
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":true,"value":"coalesced"}`))
			case <-r.Context().Done():
			}
		case "/cancel-all":
			select {
			case <-time.After(2 * time.Second):
				_, _ = w.Write([]byte(`{"ok":true,"value":"late"}`))
			case <-r.Context().Done():
				select {
				case canceled <- struct{}{}:
				default:
				}
			}
		}
	}))
	defer srv.Close()

	c := New(Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		CacheTTL:                 time.Minute,
		CacheMaxEntries:          10,
		AllowPrivatePreviewHosts: true,
	})

	// 1. 20 concurrent cache misses coalesce into 1 upstream HTTP call.
	const callers = 20
	var wg sync.WaitGroup
	errs := make([]error, callers)
	vals := make([]string, callers)
	for i := range callers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			var p samplePayload
			if _, err := c.GetJSONConditional(context.Background(), srv.URL+"/slow-ok", &p, func() bool { return p.OK }); err != nil {
				errs[idx] = err
				return
			}
			vals[idx] = p.Value
		}(i)
	}
	wg.Wait()
	if got := hits.Load(); got != 1 {
		t.Fatalf("expected 1 upstream hit across %d concurrent callers, got %d", callers, got)
	}
	for i := range callers {
		if errs[i] != nil || vals[i] != "coalesced" {
			t.Fatalf("caller %d failed: val=%q err=%v", i, vals[i], errs[i])
		}
	}

	// 2. Partial cancellation: one caller cancels early while the second still succeeds.
	c2 := New(Options{Timeout: 2 * time.Second, MaxAttempts: 1, AllowPrivatePreviewHosts: true})
	hits.Store(0)
	ctxShort, cancelShort := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelShort()
	var p1, p2 samplePayload
	var err1, err2 error
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err1 = c2.GetJSONConditional(ctxShort, srv.URL+"/slow-ok", &p1, nil)
	}()
	go func() {
		defer wg.Done()
		_, err2 = c2.GetJSONConditional(context.Background(), srv.URL+"/slow-ok", &p2, nil)
	}()
	wg.Wait()
	if !errors.Is(err1, context.DeadlineExceeded) {
		t.Fatalf("expected short caller to fail with DeadlineExceeded, got %v", err1)
	}
	if err2 != nil || p2.Value != "coalesced" {
		t.Fatalf("expected surviving caller to succeed, got val=%q err=%v", p2.Value, err2)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("expected 1 upstream hit during partial cancel, got %d", got)
	}

	// 3. Full cancellation: when all callers cancel, the upstream request cancels immediately.
	ctxA, cancelA := context.WithTimeout(context.Background(), 25*time.Millisecond)
	ctxB, cancelB := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancelA()
	defer cancelB()
	wg.Add(2)
	go func() {
		defer wg.Done()
		var p samplePayload
		_, _ = c2.GetJSONConditional(ctxA, srv.URL+"/cancel-all", &p, nil)
	}()
	go func() {
		defer wg.Done()
		var p samplePayload
		_, _ = c2.GetJSONConditional(ctxB, srv.URL+"/cancel-all", &p, nil)
	}()
	wg.Wait()
	select {
	case <-canceled:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("expected upstream request to cancel once all coalesced callers canceled")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestFetchPrefixTransportCanceledWithActiveContext(t *testing.T) {
	c := New(Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		AllowPrivatePreviewHosts: true,
	})
	c.previewClient = &http.Client{
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			return nil, fmt.Errorf("aborted: %w", context.Canceled)
		}),
	}

	_, _, _, err := c.FetchPrefix(context.Background(), "https://example.com/file.csv", 1024)
	if err == nil {
		t.Fatal("expected non-nil error when transport returns context.Canceled with active caller context")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected error wrapping context.Canceled, got %v", err)
	}
}

func TestHardeningProxyBypassBlockedIPsRetriesAndCacheReset(t *testing.T) {
	// 1. Proxy env vars must NEVER bypass main client SSRF DialContext.
	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxyHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer proxySrv.Close()

	t.Setenv("HTTP_PROXY", proxySrv.URL)
	t.Setenv("HTTPS_PROXY", proxySrv.URL)

	strictClient := New(Options{Timeout: time.Second, MaxAttempts: 2})
	var p samplePayload
	if err := strictClient.GetJSON(context.Background(), "http://127.0.0.1:80/admin", &p); !errors.Is(err, ErrUnsafeURL) {
		t.Fatalf("expected HTTP_PROXY ignored and loopback blocked with ErrUnsafeURL, got %v", err)
	}
	if proxyHits.Load() != 0 {
		t.Fatalf("expected 0 proxy hits (Proxy: nil), got %d", proxyHits.Load())
	}

	// 2. Expanded IPv4/IPv6 transition ranges must be blocked.
	for _, addr := range []string{
		"192.88.99.1",
		"::ffff:0:127.0.0.1",
		"2001:2::1",
		"2001:10::1",
		"2001:20::1",
		"fec0::1",
	} {
		if _, err := resolvePublicIPs(context.Background(), addr); !errors.Is(err, ErrUnsafeURL) {
			t.Errorf("resolvePublicIPs(%q): expected ErrUnsafeURL, got %v", addr, err)
		}
	}

	// 3. RedactURL strips userinfo and fragment even on unparseable URLs.
	redacted := RedactURL("http://admin:supersecret@bad host:xyz/api?token=abc#frag")
	if strings.Contains(redacted, "supersecret") || strings.Contains(redacted, "token=abc") || strings.Contains(redacted, "frag") {
		t.Fatalf("RedactURL leaked credentials/query/fragment on invalid URL: %q", redacted)
	}

	// 4. Retry-After > maxRetryAfter (10s) and 501 Not Implemented must NOT retry;
	// cross-host redirect to non-80/443 port on main client must fail with ErrUnsafeURL.
	var retryLongHits, status501Hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/retry-too-long":
			retryLongHits.Add(1)
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
		case "/not-implemented":
			status501Hits.Add(1)
			w.WriteHeader(http.StatusNotImplemented)
		case "/cross-port-redirect":
			// Redirect to a different host on non-standard port 8443 (must fail validateRedirectPort before DNS/dial).
			http.Redirect(w, r, "https://example.com:8443/ok", http.StatusFound)
		}
	}))
	defer srv.Close()

	testClient := New(Options{
		Timeout:              2 * time.Second,
		MaxAttempts:          3,
		BaseBackoff:          time.Millisecond,
		CacheTTL:             45 * time.Second,
		CacheMaxEntries:      10,
		AllowedLoopbackHosts: []string{srv.Listener.Addr().String()},
	})
	if testClient.CacheTTL() != 45*time.Second {
		t.Fatalf("expected CacheTTL 45s, got %v", testClient.CacheTTL())
	}

	if err := testClient.GetJSON(context.Background(), srv.URL+"/retry-too-long", &p); err == nil {
		t.Fatal("expected 429 error on /retry-too-long")
	}
	if retryLongHits.Load() != 1 {
		t.Fatalf("expected Retry-After > 10s not to retry, got %d hits", retryLongHits.Load())
	}

	if err := testClient.GetJSON(context.Background(), srv.URL+"/not-implemented", &p); err == nil {
		t.Fatal("expected 501 error on /not-implemented")
	}
	if status501Hits.Load() != 1 {
		t.Fatalf("expected HTTP 501 not to retry, got %d hits", status501Hits.Load())
	}

	if err := testClient.GetJSON(context.Background(), srv.URL+"/cross-port-redirect", &p); !errors.Is(err, ErrUnsafeURL) {
		t.Fatalf("expected cross-host non-80/443 redirect blocked with ErrUnsafeURL, got %v", err)
	}

	// 5. Corrupt cached bytes must reset pre-populated dst fields before falling through to fresh fetch.
	freshSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`)) // omits "value"
	}))
	defer freshSrv.Close()

	cacheClient := New(Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		CacheTTL:                 time.Minute,
		CacheMaxEntries:          10,
		AllowPrivatePreviewHosts: true,
	})
	cacheClient.cache.Set(freshSrv.URL+"/item", []byte(`{corrupt`))
	dirty := samplePayload{OK: false, Value: "stale-secret"}
	if err := cacheClient.GetJSON(context.Background(), freshSrv.URL+"/item", &dirty); err != nil {
		t.Fatalf("expected fallback fetch after corrupt cache entry to succeed, got %v", err)
	}
	if !dirty.OK || dirty.Value != "" {
		t.Fatalf("expected dirty target struct zeroed before fresh decode, got %+v", dirty)
	}
}

func TestGetBytesConditionalCachingAndValidation(t *testing.T) {
	t.Parallel()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/invalid" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("not-xml"))
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte("<WFS_Capabilities><FeatureTypeList/></WFS_Capabilities>"))
	}))
	defer srv.Close()

	var events []UpstreamLogEvent
	var mu sync.Mutex
	c := New(Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              1,
		CacheTTL:                 time.Minute,
		CacheMaxEntries:          16,
		AllowPrivatePreviewHosts: true,
		UpstreamLogHook: func(ev UpstreamLogEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		},
	})

	validateWFS := func(b []byte) error {
		if !strings.Contains(string(b), "WFS_Capabilities") {
			return ErrInvalidJSON
		}
		return nil
	}

	// 1. Validation failure must not be cached.
	if _, _, err := c.GetBytesConditional(context.Background(), srv.URL+"/invalid", validateWFS); !errors.Is(err, ErrInvalidJSON) {
		t.Fatalf("expected ErrInvalidJSON on invalid payload, got %v", err)
	}
	if _, ok := c.cache.Get(srv.URL + "/invalid"); ok {
		t.Fatal("invalid payload should not be cached")
	}

	// 2. Valid payload caches cleanly and returns defensive copy.
	hits.Store(0)
	b1, hit1, err := c.GetBytesConditional(context.Background(), srv.URL+"/caps", validateWFS)
	if err != nil || hit1 || !strings.Contains(string(b1), "WFS_Capabilities") {
		t.Fatalf("unexpected first GetBytesConditional: hit=%v err=%v body=%q", hit1, err, string(b1))
	}
	b1[0] = 'X' // mutate caller slice; cache must remain intact
	b2, hit2, err := c.GetBytesConditional(context.Background(), srv.URL+"/caps", validateWFS)
	if err != nil || !hit2 || b2[0] != '<' || hits.Load() != 1 {
		t.Fatalf("expected immutable cached hit on second call: hit=%v hits=%d body=%q err=%v", hit2, hits.Load(), string(b2), err)
	}

	// 3. Corrupt cache entry is evicted and refetched.
	c.cache.Set(srv.URL+"/caps", []byte("corrupted"))
	b3, hit3, err := c.GetBytesConditional(context.Background(), srv.URL+"/caps", validateWFS)
	if err != nil || hit3 || !strings.Contains(string(b3), "WFS_Capabilities") || hits.Load() != 2 {
		t.Fatalf("expected corrupt cache eviction + refetch: hit=%v hits=%d err=%v", hit3, hits.Load(), err)
	}
}

func TestHTTP2HealthCheckConfig(t *testing.T) {
	c := New(Options{Timeout: 15 * time.Second})
	for _, tc := range []struct {
		name      string
		transport *http.Transport
	}{
		{name: "main", transport: c.httpClient.Transport.(*http.Transport)},
		{name: "preview", transport: c.previewClient.Transport.(*http.Transport)},
	} {
		if tc.transport.DialTLSContext == nil {
			t.Fatalf("%s transport missing DialTLSContext", tc.name)
		}
		if tc.transport.TLSHandshakeTimeout != defaultTLSHandshakeTimeout {
			t.Fatalf("%s TLSHandshakeTimeout = %v, want %v", tc.name, tc.transport.TLSHandshakeTimeout, defaultTLSHandshakeTimeout)
		}
		if tc.transport.ExpectContinueTimeout != defaultExpectContinueTimeout {
			t.Fatalf("%s ExpectContinueTimeout = %v, want %v", tc.name, tc.transport.ExpectContinueTimeout, defaultExpectContinueTimeout)
		}
		if tc.transport.ResponseHeaderTimeout != defaultResponseHeaderTimeout {
			t.Fatalf("%s ResponseHeaderTimeout = %v, want %v", tc.name, tc.transport.ResponseHeaderTimeout, defaultResponseHeaderTimeout)
		}
		if tc.transport.HTTP2 == nil {
			t.Fatalf("%s transport missing HTTP2 config", tc.name)
		}
		if tc.transport.HTTP2.SendPingTimeout != http2SendPingTimeout {
			t.Fatalf("%s SendPingTimeout = %v, want %v", tc.name, tc.transport.HTTP2.SendPingTimeout, http2SendPingTimeout)
		}
		if tc.transport.HTTP2.PingTimeout != http2PingTimeout {
			t.Fatalf("%s PingTimeout = %v, want %v", tc.name, tc.transport.HTTP2.PingTimeout, http2PingTimeout)
		}
		if tc.transport.HTTP2.WriteByteTimeout != http2WriteByteTimeout {
			t.Fatalf("%s WriteByteTimeout = %v, want %v", tc.name, tc.transport.HTTP2.WriteByteTimeout, http2WriteByteTimeout)
		}
	}

	short := New(Options{Timeout: 500 * time.Millisecond})
	shortTr := short.httpClient.Transport.(*http.Transport)
	if shortTr.TLSHandshakeTimeout != 500*time.Millisecond || shortTr.ExpectContinueTimeout != 500*time.Millisecond || shortTr.ResponseHeaderTimeout != 500*time.Millisecond {
		t.Fatalf("expected stage timeouts clamped to 500ms, got tls=%v expect=%v header=%v", shortTr.TLSHandshakeTimeout, shortTr.ExpectContinueTimeout, shortTr.ResponseHeaderTimeout)
	}
	if shortTr.HTTP2.SendPingTimeout != 500*time.Millisecond || shortTr.HTTP2.PingTimeout != 500*time.Millisecond || shortTr.HTTP2.WriteByteTimeout != 500*time.Millisecond {
		t.Fatalf("expected HTTP2 timeouts clamped to 500ms, got sendPing=%v ping=%v write=%v", shortTr.HTTP2.SendPingTimeout, shortTr.HTTP2.PingTimeout, shortTr.HTTP2.WriteByteTimeout)
	}
}

func TestRedactURLMasksINEGIDENUEToken(t *testing.T) {
	const secretToken = "11111111-2222-3333-4444-555555555555"

	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "Buscar endpoint",
			in:   "https://www.inegi.org.mx/app/api/denue/v1/consulta/Buscar/farmacia/19.4326,-99.1332/500/" + secretToken,
			want: "https://www.inegi.org.mx/app/api/denue/v1/consulta/Buscar/farmacia/19.4326,-99.1332/500/<redacted>",
		},
		{
			name: "Ficha endpoint with trailing slash and query",
			in:   "https://www.inegi.org.mx/app/api/denue/v1/consulta/Ficha/123456/" + secretToken + "/?extra=1",
			want: "https://www.inegi.org.mx/app/api/denue/v1/consulta/Ficha/123456/<redacted>",
		},
		{
			name: "Cuantificar endpoint",
			in:   "https://www.inegi.org.mx/app/api/denue/v1/consulta/Cuantificar/722511/09/0/" + secretToken,
			want: "https://www.inegi.org.mx/app/api/denue/v1/consulta/Cuantificar/722511/09/0/<redacted>",
		},
		{
			name: "INEGI Indicadores BISE endpoint",
			in:   "https://www.inegi.org.mx/app/api/indicadores/desarrolladores/jsonxml/INDICATOR/1002000001/es/00/true/BISE/2.0/" + secretToken + "?type=json",
			want: "https://www.inegi.org.mx/app/api/indicadores/desarrolladores/jsonxml/INDICATOR/1002000001/es/00/true/BISE/2.0/<redacted>",
		},
		{
			name: "INEGI Indicadores CL_INDICATOR BIE-BISE endpoint",
			in:   "https://www.inegi.org.mx/app/api/indicadores/desarrolladores/jsonxml/CL_INDICATOR/910392/es/BIE-BISE/2.0/" + secretToken + "?type=json",
			want: "https://www.inegi.org.mx/app/api/indicadores/desarrolladores/jsonxml/CL_INDICATOR/910392/es/BIE-BISE/2.0/<redacted>",
		},
		{
			name: "Non-DENUE path untouched",
			in:   "https://datamx.io/api/3/action/package_search?q=salud",
			want: "https://datamx.io/api/3/action/package_search",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactURL(tc.in)
			if got != tc.want {
				t.Fatalf("RedactURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if strings.Contains(got, secretToken) {
				t.Fatalf("RedactURL leaked token: %q", got)
			}
			stripped := stripURLUserInfo(tc.in)
			if strings.Contains(stripped, secretToken) {
				t.Fatalf("stripURLUserInfo leaked token: %q", stripped)
			}
		})
	}
}

func TestUpstreamLogAndHTTPErrorRedactDENUEToken(t *testing.T) {
	const secretToken = "deadbeef-cafe-4000-8000-123456789abc"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("invalid token"))
	}))
	defer srv.Close()

	var logged []UpstreamLogEvent
	c := New(Options{
		MaxAttempts:              1,
		AllowPrivatePreviewHosts: true,
		UpstreamLogHook: func(ev UpstreamLogEvent) {
			logged = append(logged, ev)
		},
	})

	var dst any
	err := c.GetJSON(context.Background(), srv.URL+"/app/api/denue/v1/consulta/Ficha/999/"+secretToken, &dst)
	if err == nil {
		t.Fatal("expected HTTP 401 error")
	}
	if strings.Contains(err.Error(), secretToken) {
		t.Fatalf("error message leaked DENUE token: %v", err)
	}
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("expected *HTTPError, got %T", err)
	}
	if !strings.HasSuffix(httpErr.URL, "/<redacted>") {
		t.Fatalf("expected redacted HTTPError.URL, got %q", httpErr.URL)
	}
	if len(logged) == 0 {
		t.Fatal("expected upstream log event")
	}
	for _, ev := range logged {
		if strings.Contains(ev.URL, secretToken) || strings.Contains(ev.Error, secretToken) {
			t.Fatalf("upstream log leaked DENUE token: %+v", ev)
		}
	}
}

func TestGetJSONWithHeadersAndPostFormJSONCachingAndRedaction(t *testing.T) {
	const (
		bmxTokenA  = "bmx-secret-token-aaaa111122223333"
		bmxTokenB  = "bmx-secret-token-bbbb444455556666"
		sakbeToken = "sakbe-secret-uuid-9999-8888-77776666"
	)

	var getHits, postHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/SieAPIRest/service/v1/series/SF43718/datos/oportuno":
			getHits.Add(1)
			tok := r.Header.Get("Bmx-Token")
			if tok != bmxTokenA && tok != bmxTokenB {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"mensaje":"Token inválido"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"value":"` + tok[len(tok)-4:] + `"}`))
		case "/sakbe_v3.1/combustible":
			postHits.Add(1)
			if r.Method != http.MethodPost || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			if err := r.ParseForm(); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.FormValue("key") != sakbeToken {
				_, _ = w.Write([]byte(`{"ok":false,"value":"Clave NO autorizada"}`))
				return
			}
			_, _ = w.Write([]byte(`{"ok":true,"value":"magna_24.15"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var (
		mu     sync.Mutex
		logged []UpstreamLogEvent
	)
	c := New(Options{
		Timeout:                  2 * time.Second,
		MaxAttempts:              2,
		CacheTTL:                 time.Minute,
		CacheMaxEntries:          20,
		AllowPrivatePreviewHosts: true,
		UpstreamLogHook: func(ev UpstreamLogEvent) {
			mu.Lock()
			logged = append(logged, ev)
			mu.Unlock()
		},
	})

	// 1. GetJSONWithHeadersConditional sends header, hits cache on repeat, and isolates cache across distinct headers.
	var p1, p2, p3 samplePayload
	hit, err := c.GetJSONWithHeadersConditional(context.Background(), srv.URL+"/SieAPIRest/service/v1/series/SF43718/datos/oportuno", map[string]string{"Bmx-Token": bmxTokenA}, &p1, nil)
	if err != nil || hit || p1.Value != "3333" {
		t.Fatalf("first GetJSONWithHeadersConditional unexpected: hit=%v err=%v payload=%+v", hit, err, p1)
	}
	hit, err = c.GetJSONWithHeadersConditional(context.Background(), srv.URL+"/SieAPIRest/service/v1/series/SF43718/datos/oportuno", map[string]string{"Bmx-Token": bmxTokenA}, &p2, nil)
	if err != nil || !hit || p2.Value != "3333" {
		t.Fatalf("second GetJSONWithHeadersConditional expected cache hit: hit=%v err=%v payload=%+v", hit, err, p2)
	}
	hit, err = c.GetJSONWithHeadersConditional(context.Background(), srv.URL+"/SieAPIRest/service/v1/series/SF43718/datos/oportuno", map[string]string{"Bmx-Token": bmxTokenB}, &p3, nil)
	if err != nil || hit || p3.Value != "6666" {
		t.Fatalf("distinct Bmx-Token must not share cache entry: hit=%v err=%v payload=%+v", hit, err, p3)
	}
	if getHits.Load() != 2 {
		t.Fatalf("expected 2 upstream GET hits, got %d", getHits.Load())
	}

	// 2. PostFormJSONConditional skips caching when shouldCache returns false (e.g. Sakbe HTTP 200 success=false), then caches valid result.
	var badPost, okPost1, okPost2 samplePayload
	hit, err = c.PostFormJSONConditional(context.Background(), srv.URL+"/sakbe_v3.1/combustible", url.Values{"type": {"json"}, "key": {"wrong-key"}}, &badPost, func() bool { return badPost.OK })
	if err != nil || hit || badPost.OK {
		t.Fatalf("expected uncached logical error response: hit=%v err=%v payload=%+v", hit, err, badPost)
	}
	hit, err = c.PostFormJSONConditional(context.Background(), srv.URL+"/sakbe_v3.1/combustible", url.Values{"type": {"json"}, "key": {sakbeToken}}, &okPost1, func() bool { return okPost1.OK })
	if err != nil || hit || okPost1.Value != "magna_24.15" {
		t.Fatalf("expected valid POST response: hit=%v err=%v payload=%+v", hit, err, okPost1)
	}
	hit, err = c.PostFormJSONConditional(context.Background(), srv.URL+"/sakbe_v3.1/combustible", url.Values{"type": {"json"}, "key": {sakbeToken}}, &okPost2, func() bool { return okPost2.OK })
	if err != nil || !hit || okPost2.Value != "magna_24.15" {
		t.Fatalf("expected cached POST response: hit=%v err=%v payload=%+v", hit, err, okPost2)
	}
	if postHits.Load() != 2 {
		t.Fatalf("expected 2 upstream POST hits, got %d", postHits.Load())
	}

	// 3. Verify stripURLUserInfo redacts sensitive query parameters while keeping benign params.
	strippedQuery := stripURLUserInfo("https://www.banxico.org.mx/SieAPIRest/service/v1/series/SP1/datos/oportuno?incremento=PorcAnual&token=" + bmxTokenA + "&key=" + sakbeToken)
	if strings.Contains(strippedQuery, bmxTokenA) || strings.Contains(strippedQuery, sakbeToken) || !strings.Contains(strippedQuery, "incremento=PorcAnual") {
		t.Fatalf("stripURLUserInfo failed to redact query secrets cleanly: %q", strippedQuery)
	}

	// 4. Upstream logs must never contain raw header tokens or POST form keys.
	mu.Lock()
	defer mu.Unlock()
	for _, ev := range logged {
		rawEv, _ := json.Marshal(ev)
		for _, secret := range []string{bmxTokenA, bmxTokenB, sakbeToken} {
			if strings.Contains(string(rawEv), secret) {
				t.Fatalf("upstream log event leaked secret %q: %s", secret, string(rawEv))
			}
		}
	}
}
