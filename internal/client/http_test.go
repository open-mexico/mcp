package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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
		Timeout:         2 * time.Second,
		MaxAttempts:     3,
		BaseBackoff:     5 * time.Millisecond,
		UserAgent:       "mcp-mexico/test",
		CacheTTL:        time.Minute,
		CacheMaxEntries: 10,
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
		MaxAttempts:     3,
		BaseBackoff:     5 * time.Millisecond,
		CacheTTL:        time.Minute,
		CacheMaxEntries: 10,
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
		MaxAttempts: 2,
		BaseBackoff: 5 * time.Millisecond,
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
		MaxAttempts: 3,
		BaseBackoff: 5 * time.Millisecond,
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
		MaxAttempts:     1,
		CacheTTL:        time.Minute,
		CacheMaxEntries: 10,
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
		Timeout:     50 * time.Millisecond,
		MaxAttempts: 1,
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
