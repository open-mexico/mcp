package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"

	"github.com/open-mexico/mcp-mexico/internal/client"
)

const flushTimeout = 2 * time.Second

var inlineURLRegex = regexp.MustCompile(`(?i)https?://[^\s"'<>]+`)

// Config configures optional Sentry error reporting and performance tracing.
type Config struct {
	DSN              string
	Environment      string
	Release          string
	TracesSampleRate float64
	Logger           *slog.Logger
}

var sensitiveHeaders = map[string]struct{}{
	"authorization":       {},
	"proxy-authorization": {},
	"cookie":              {},
	"set-cookie":          {},
	"forwarded":           {},
	"x-forwarded-for":     {},
	"x-real-ip":           {},
	"x-client-ip":         {},
	"x-cluster-client-ip": {},
	"cf-connecting-ip":    {},
	"true-client-ip":      {},
	"fly-client-ip":       {},
	"x-api-key":           {},
}

// Init initializes the global Sentry SDK when DSN is non-empty.
// When DSN is empty it returns a safe no-op flush function and performs no network activity.
func Init(cfg Config) (func(), error) {
	dsn := strings.TrimSpace(cfg.DSN)
	if dsn == "" {
		return func() {}, nil
	}

	env := strings.TrimSpace(cfg.Environment)
	if env == "" {
		env = "production"
	}

	release := strings.TrimSpace(cfg.Release)
	if release != "" && !strings.Contains(release, "@") {
		release = "mcp-mexico@" + release
	}

	rate := cfg.TracesSampleRate
	if rate < 0 || rate > 1 {
		return nil, fmt.Errorf("sentry traces sample rate must be between 0 and 1 (got %v)", rate)
	}

	err := sentry.Init(sentry.ClientOptions{
		Dsn:              dsn,
		Environment:      env,
		Release:          release,
		Debug:            false, // never emit debug logs that could pollute stdio
		AttachStacktrace: true,
		EnableTracing:    rate > 0,
		TracesSampleRate: rate,
		DataCollection: &sentry.DataCollection{
			UserInfo:   sentry.Set(false),
			HTTPBodies: []sentry.BodyType{},
		},
		BeforeSend:            scrubEvent,
		BeforeSendTransaction: scrubTransaction,
	})
	if err != nil {
		return nil, fmt.Errorf("initialize sentry: %w", err)
	}

	if cfg.Logger != nil {
		cfg.Logger.Info("sentry initialized", "environment", env, "release", release, "traces_sample_rate", rate)
	}

	return func() {
		sentry.Flush(flushTimeout)
	}, nil
}

// scrubEvent strips PII, credentials, request bodies, and URL query strings before transmission.
func scrubEvent(event *sentry.Event, _ *sentry.EventHint) *sentry.Event {
	if event == nil {
		return nil
	}

	event.User = sentry.User{}

	if event.Request != nil {
		event.Request.Cookies = ""
		event.Request.Data = ""
		event.Request.QueryString = ""
		event.Request.Env = nil
		event.Request.URL = stripURLQuery(event.Request.URL)
		if len(event.Request.Headers) > 0 {
			cleaned := make(map[string]string, len(event.Request.Headers))
			for k, v := range event.Request.Headers {
				if _, blocked := sensitiveHeaders[strings.ToLower(strings.TrimSpace(k))]; blocked {
					continue
				}
				cleaned[k] = v
			}
			event.Request.Headers = cleaned
		}
	}

	if event.Tags != nil {
		for k, v := range event.Tags {
			if k == "url" {
				event.Tags[k] = stripURLQuery(v)
			} else if v != "" {
				event.Tags[k] = scrubInlineURLs(v)
			}
		}
	}

	if event.Message != "" {
		event.Message = scrubInlineURLs(event.Message)
	}

	for i := range event.Exception {
		if event.Exception[i].Value != "" {
			event.Exception[i].Value = scrubInlineURLs(event.Exception[i].Value)
		}
	}

	for _, crumb := range event.Breadcrumbs {
		if crumb == nil {
			continue
		}
		if crumb.Message != "" {
			crumb.Message = scrubInlineURLs(crumb.Message)
		}
		scrubMapValues(crumb.Data)
	}

	for _, sp := range event.Spans {
		if sp == nil {
			continue
		}
		if sp.Description != "" {
			sp.Description = scrubInlineURLs(sp.Description)
		}
		for k, v := range sp.Tags {
			if k == "url" {
				sp.Tags[k] = stripURLQuery(v)
			} else if v != "" {
				sp.Tags[k] = scrubInlineURLs(v)
			}
		}
		scrubMapValues(sp.Data)
	}

	for _, ctxMap := range event.Contexts {
		scrubMapValues(ctxMap)
	}

	return event
}

func scrubMapValues(m map[string]any) {
	for k, val := range m {
		m[k] = scrubAnyValue(k, val)
	}
}

func scrubAnyValue(key string, val any) any {
	switch v := val.(type) {
	case string:
		if v == "" {
			return v
		}
		if key == "url" {
			return stripURLQuery(v)
		}
		return scrubInlineURLs(v)
	case map[string]any:
		scrubMapValues(v)
		return v
	case []any:
		for i, item := range v {
			v[i] = scrubAnyValue(key, item)
		}
		return v
	case []string:
		for i, item := range v {
			if item == "" {
				continue
			}
			if key == "url" {
				v[i] = stripURLQuery(item)
			} else {
				v[i] = scrubInlineURLs(item)
			}
		}
		return v
	default:
		return val
	}
}

// scrubTransaction drops noisy/abusable client transactions (OPTIONS and 4xx responses
// including 400, 403, 405, 413, 415, 429) to protect Performance Tracing quota, then
// applies full PII scrubbing.
func scrubTransaction(event *sentry.Event, hint *sentry.EventHint) *sentry.Event {
	if event == nil {
		return nil
	}
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(event.Transaction)), "OPTIONS ") {
		return nil
	}
	if isDroppedTransactionStatus(event) {
		return nil
	}
	return scrubEvent(event, hint)
}

func isDroppedTransactionStatus(event *sentry.Event) bool {
	if event.Tags != nil {
		if code, err := strconv.Atoi(strings.TrimSpace(event.Tags["http.status_code"])); err == nil {
			if isDroppedHTTPCode(code) {
				return true
			}
		}
	}
	if event.Contexts != nil {
		if traceCtx, ok := event.Contexts["trace"]; ok {
			if data, ok := traceCtx["data"].(map[string]any); ok {
				if code, ok := statusCodeFromAny(data["http.status_code"]); ok && isDroppedHTTPCode(code) {
					return true
				}
			}
		}
	}
	return false
}

func isDroppedHTTPCode(code int) bool {
	return code >= 400 && code < 500
}

func statusCodeFromAny(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		return int(x), true
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return n, true
		}
	}
	return 0, false
}

func scrubInlineURLs(s string) string {
	return inlineURLRegex.ReplaceAllStringFunc(s, func(match string) string {
		// Preserve trailing punctuation common in error strings (e.g., ':', ',', ')').
		trimmed := strings.TrimRight(match, ":.,;)]}")
		suffix := match[len(trimmed):]
		return stripURLQuery(trimmed) + suffix
	})
}

func stripURLQuery(raw string) string {
	return client.RedactURL(raw)
}

// CaptureUpstreamError reports server-side and upstream faults (5xx, timeouts,
// invalid JSON, oversized responses, and network failures) to Sentry while
// ignoring client validation errors, 4xx responses, cancellations, and SSRF rejections.
func CaptureUpstreamError(ctx context.Context, op string, err error) {
	if err == nil {
		return
	}
	kind, shouldSend := classifyError(err)
	if !shouldSend {
		return
	}

	hub := hubFromContext(ctx)
	hub.WithScope(func(scope *sentry.Scope) {
		scope.SetTag("op", op)
		scope.SetTag("error_kind", kind)
		hub.CaptureException(err)
	})
}

func classifyError(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	// Unwrap multi-errors (e.g. errors.Join from federated total outages) so a single
	// 404 or context.Canceled portal does not mask genuine 5xx/timeout upstream faults.
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		bestKind := ""
		bestRank := 0
		for _, sub := range multi.Unwrap() {
			kind, ok := classifyError(sub)
			if !ok {
				continue
			}
			rank := errorKindPriority(kind)
			if rank > bestRank {
				bestRank = rank
				bestKind = kind
			}
		}
		if bestRank == 0 {
			return "", false
		}
		return bestKind, true
	}
	// Single-wrapper chains may wrap a multi-error underneath (e.g. fmt.Errorf("...: %w", joined)).
	if single := errors.Unwrap(err); single != nil {
		if _, isMulti := single.(interface{ Unwrap() []error }); isMulti {
			return classifyError(single)
		}
	}

	if errors.Is(err, context.Canceled) {
		return "", false
	}
	if errors.Is(err, client.ErrUnsafeURL) {
		return "", false
	}

	var httpErr *client.HTTPError
	if errors.As(err, &httpErr) {
		if httpErr.StatusCode >= 500 {
			return fmt.Sprintf("http_%d", httpErr.StatusCode), true
		}
		// Never burn Sentry quota on client/4xx errors (400, 404, 409, 429, etc.).
		return "", false
	}

	switch {
	case errors.Is(err, client.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		return "timeout", true
	case errors.Is(err, client.ErrInvalidJSON):
		return "invalid_json", true
	case errors.Is(err, client.ErrBodyTooLarge):
		return "body_too_large", true
	default:
		return "network", true
	}
}

func errorKindPriority(kind string) int {
	switch {
	case strings.HasPrefix(kind, "http_5"):
		return 5
	case kind == "timeout":
		return 4
	case kind == "body_too_large":
		return 3
	case kind == "invalid_json":
		return 2
	default:
		return 1
	}
}

// CapturePanic reports a recovered panic to Sentry with component context.
func CapturePanic(ctx context.Context, recovered any, component string) {
	if recovered == nil {
		return
	}
	hub := hubFromContext(ctx)
	hub.WithScope(func(scope *sentry.Scope) {
		scope.SetLevel(sentry.LevelFatal)
		scope.SetTag("component", component)
		hub.RecoverWithContext(ctx, recovered)
	})
}

func hubFromContext(ctx context.Context) *sentry.Hub {
	if ctx != nil {
		if hub := sentry.GetHubFromContext(ctx); hub != nil {
			return hub.Clone()
		}
	}
	return sentry.CurrentHub().Clone()
}
