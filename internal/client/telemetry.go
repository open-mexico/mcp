package client

import (
	"context"
	"sync/atomic"
)

type cacheTelemetryKey struct{}
type requestIDKey struct{}

// WithRequestID attaches a correlation request ID to ctx for local dev logging.
func WithRequestID(ctx context.Context, id string) context.Context {
	if ctx == nil || id == "" {
		return ctx
	}
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestIDFromContext retrieves the correlation request ID stored in ctx, if any.
func RequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// CacheTelemetry records cache hit/miss counts for a single logical request.
type CacheTelemetry struct {
	hits   atomic.Int32
	misses atomic.Int32
}

// WithCacheTelemetry attaches a new CacheTelemetry tracker to ctx.
func WithCacheTelemetry(ctx context.Context) (context.Context, *CacheTelemetry) {
	t := &CacheTelemetry{}
	return context.WithValue(ctx, cacheTelemetryKey{}, t), t
}

// RecordCacheStatus increments the hit or miss counter on the tracker stored in ctx, if any.
func RecordCacheStatus(ctx context.Context, hit bool) {
	if ctx == nil {
		return
	}
	t, ok := ctx.Value(cacheTelemetryKey{}).(*CacheTelemetry)
	if !ok || t == nil {
		return
	}
	if hit {
		t.hits.Add(1)
	} else {
		t.misses.Add(1)
	}
}

// Hits returns the number of cache hits recorded for this request.
func (t *CacheTelemetry) Hits() int {
	if t == nil {
		return 0
	}
	return int(t.hits.Load())
}

// Misses returns the number of cache misses recorded for this request.
func (t *CacheTelemetry) Misses() int {
	if t == nil {
		return 0
	}
	return int(t.misses.Load())
}

// Hit reports whether at least one lookup occurred and every lookup hit the cache.
func (t *CacheTelemetry) Hit() bool {
	if t == nil {
		return false
	}
	return t.hits.Load() > 0 && t.misses.Load() == 0
}
