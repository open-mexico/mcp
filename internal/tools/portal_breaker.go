package tools

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/open-mexico/mcp-mexico/internal/client"
	"github.com/open-mexico/mcp-mexico/internal/telemetry"
)

const (
	defaultPortalFailureThreshold = 2
	defaultPortalCooldown         = 90 * time.Second
	portalCooldownErrMsg          = "portal temporalmente no disponible (en enfriamiento tras fallos de conexión recientes)"
)

var errPortalCooldown = errors.New(portalCooldownErrMsg)

type portalBreakerState struct {
	failures  int
	openUntil time.Time
	probing   bool
}

// portalCircuitBreaker tracks consecutive transport/5xx failures per open-data portal so
// temporarily unreachable servers (such as offline state portals) fast-skip during federated
// multi-portal fan-out instead of adding a multi-second dial stall to every request, while
// automatically probing and healing once the cooldown expires.
type portalCircuitBreaker struct {
	mu        sync.Mutex
	states    map[string]*portalBreakerState
	threshold int
	cooldown  time.Duration
	now       func() time.Time
}

func newPortalCircuitBreaker(threshold int, cooldown time.Duration) *portalCircuitBreaker {
	if threshold <= 0 {
		threshold = defaultPortalFailureThreshold
	}
	if cooldown <= 0 {
		cooldown = defaultPortalCooldown
	}
	return &portalCircuitBreaker{
		states:    make(map[string]*portalBreakerState),
		threshold: threshold,
		cooldown:  cooldown,
		now:       time.Now,
	}
}

// AllowFederated reports whether a federated multi-portal operation should query portalID.
// When a portal's cooldown has just expired, exactly one half-open probe request is allowed
// through (returning isHalfOpenProbe=true) while concurrent federated callers fast-skip.
func (b *portalCircuitBreaker) AllowFederated(portalID string) (allowed bool, isHalfOpenProbe bool) {
	if b == nil || portalID == "" {
		return true, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	st, ok := b.states[portalID]
	if !ok || st.openUntil.IsZero() {
		return true, false
	}
	if b.now().Before(st.openUntil) {
		return false, false
	}
	if st.probing {
		return false, false
	}
	st.probing = true
	return true, true
}

// ReleaseProbe clears the half-open probing flag when a probe goroutine exits due to
// caller/winner cancellation before observing either a success or an upstream outage error.
func (b *portalCircuitBreaker) ReleaseProbe(portalID string) {
	if b == nil || portalID == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if st, ok := b.states[portalID]; ok {
		st.probing = false
	}
}

// RecordSuccess resets any failure counter or active cooldown for portalID and re-arms
// healthy -> unhealthy Sentry transition alerting.
func (b *portalCircuitBreaker) RecordSuccess(portalID string) {
	if portalID == "" {
		return
	}
	if b != nil {
		b.mu.Lock()
		delete(b.states, portalID)
		b.mu.Unlock()
	}
	telemetry.RecordPortalHealthy(portalID)
}

// RecordFailure records an error from portalID, opening (or re-opening) the federated
// cooldown window only on genuine upstream transport/5xx/timeout outages not caused by
// caller cancellation.
func (b *portalCircuitBreaker) RecordFailure(parentCtx context.Context, portalID string, err error) {
	if b == nil || portalID == "" {
		return
	}
	outage := isPortalOutageError(parentCtx, err)

	b.mu.Lock()
	defer b.mu.Unlock()

	if !outage {
		if st, ok := b.states[portalID]; ok {
			st.probing = false
		}
		return
	}

	st, ok := b.states[portalID]
	if !ok {
		st = &portalBreakerState{}
		b.states[portalID] = st
	}
	wasProbing := st.probing
	st.probing = false
	st.failures++
	if wasProbing || st.failures >= b.threshold {
		st.openUntil = b.now().Add(b.cooldown)
	}
}

func isPortalOutageError(parentCtx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if parentCtx != nil && parentCtx.Err() != nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, errPortalCooldown) {
		return false
	}
	var apiErr *portalAPIError
	if errors.As(err, &apiErr) {
		return false
	}
	if errors.Is(err, client.ErrUnsafeURL) || errors.Is(err, client.ErrInvalidJSON) || errors.Is(err, client.ErrBodyTooLarge) {
		return false
	}
	var httpErr *client.HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode >= http.StatusInternalServerError && httpErr.StatusCode != http.StatusNotImplemented
	}
	return true
}
