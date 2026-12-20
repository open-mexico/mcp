package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/getsentry/sentry-go"

	"github.com/open-mexico/mcp-mexico/internal/client"
)

const flushTimeout = 2 * time.Second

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
	"x-forwarded-for":     {},
	"x-real-ip":           {},
	"cf-connecting-ip":    {},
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
		BeforeSendTransaction: scrubEvent,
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
		if rawURL, ok := event.Tags["url"]; ok {
			event.Tags["url"] = stripURLQuery(rawURL)
		}
	}

	for _, crumb := range event.Breadcrumbs {
		if crumb == nil || crumb.Data == nil {
			continue
		}
		if rawURL, ok := crumb.Data["url"].(string); ok {
			crumb.Data["url"] = stripURLQuery(rawURL)
		}
	}

	return event
}

func stripURLQuery(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		if idx := strings.IndexByte(trimmed, '?'); idx >= 0 {
			return trimmed[:idx]
		}
		return trimmed
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.User = nil
	return u.String()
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
		// Never burn Sentry quota on client/4xx errors (400, 404, 429, etc.).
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
