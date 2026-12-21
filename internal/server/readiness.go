package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/open-mexico/mcp-mexico/internal/telemetry"
)

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "ok",
		"name":    s.name,
		"version": s.version,
	})
}

func (s *Server) checkReadinessCached(ctx context.Context) error {
	if s.readinessCheck == nil && len(s.readinessChecks) == 0 {
		return nil
	}

	s.readyMu.Lock()
	if s.readyChecked && s.now().Before(s.readyUntil) {
		err := s.readyErr
		s.readyMu.Unlock()
		return err
	}
	// Hold lock while probing upstream so concurrent /readyz callers coalesce into one check.
	defer s.readyMu.Unlock()

	// Detach from caller disconnection so an aborted /readyz request cannot poison the
	// shared 5s readiness cache and trigger false 503 pod evictions.
	baseCtx := context.Background()
	if ctx != nil {
		baseCtx = context.WithoutCancel(ctx)
	}
	checkCtx, cancel := context.WithTimeout(baseCtx, defaultReadinessTimeout)
	defer cancel()

	var errs []error
	if s.readinessCheck != nil {
		if err := s.readinessCheck(checkCtx); err != nil {
			errs = append(errs, err)
		}
	}
	if len(s.readinessChecks) > 0 {
		names := make([]string, 0, len(s.readinessChecks))
		for name := range s.readinessChecks {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			check := s.readinessChecks[name]
			if check == nil {
				continue
			}
			if err := check(checkCtx); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, err))
			}
		}
	}

	err := errors.Join(errs...)
	if err != nil && errors.Is(err, context.Canceled) {
		return err
	}

	s.readyErr = err
	s.readyChecked = true
	s.readyUntil = s.now().Add(s.readinessCacheTTL)

	// Report to Sentry only on healthy -> unhealthy transitions so sustained upstream
	// outages do not emit an event every 5 seconds per replica.
	if err != nil {
		if !s.readyWasUnhealthy {
			s.readyWasUnhealthy = true
			telemetry.CaptureUpstreamError(baseCtx, "readiness_check", err)
		}
	} else {
		s.readyWasUnhealthy = false
	}
	return err
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := s.checkReadinessCached(r.Context()); err != nil {
		s.logger.Warn("readiness check failed", "error", err)
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":  "not_ready",
			"name":    s.name,
			"version": s.version,
			"error":   "upstream no disponible",
		})
		return
	}
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"status":  "ready",
		"name":    s.name,
		"version": s.version,
	})
}
