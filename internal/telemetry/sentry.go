package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/getsentry/sentry-go"

	"github.com/open-mexico/mcp-mexico/internal/client"
)

const (
	flushTimeout          = 2 * time.Second
	appModulePrefix       = "github.com/open-mexico/mcp-mexico"
	telemetryModule       = "github.com/open-mexico/mcp-mexico/internal/telemetry"
	maxTagRunes           = 64
	maxHostRunes          = 128
	defaultAlertCooldown  = 10 * time.Minute
	maxAlertDedupeEntries = 256
)

type mcpToolCtxKey struct{}

type alertDeduper struct {
	mu       sync.Mutex
	entries  map[string]time.Time
	cooldown time.Duration
	maxSize  int
	now      func() time.Time
}

func newAlertDeduper() *alertDeduper {
	return &alertDeduper{
		entries:  make(map[string]time.Time),
		cooldown: defaultAlertCooldown,
		maxSize:  maxAlertDedupeEntries,
		now:      time.Now,
	}
}

func (d *alertDeduper) shouldReport(portal, host, op, kind string) bool {
	if d == nil {
		return true
	}
	key := portal + "\x00" + host + "\x00" + op + "\x00" + kind
	d.mu.Lock()
	defer d.mu.Unlock()

	now := d.now()
	if exp, ok := d.entries[key]; ok && now.Before(exp) {
		return false
	}
	if _, exists := d.entries[key]; !exists && len(d.entries) >= d.maxSize {
		var oldestKey string
		var oldestExp time.Time
		for k, exp := range d.entries {
			if !now.Before(exp) {
				delete(d.entries, k)
				continue
			}
			if oldestKey == "" || exp.Before(oldestExp) {
				oldestKey = k
				oldestExp = exp
			}
		}
		if len(d.entries) >= d.maxSize && oldestKey != "" {
			delete(d.entries, oldestKey)
		}
	}
	d.entries[key] = now.Add(d.cooldown)
	return true
}

func (d *alertDeduper) clearPortal(portalID string) {
	if d == nil {
		return
	}
	safe := sanitizeTagValue(portalID, maxTagRunes)
	if safe == "" {
		return
	}
	prefix := safe + "\x00"
	d.mu.Lock()
	defer d.mu.Unlock()
	for k := range d.entries {
		if strings.HasPrefix(k, prefix) {
			delete(d.entries, k)
		}
	}
}

func (d *alertDeduper) reset() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	clear(d.entries)
	d.cooldown = defaultAlertCooldown
	d.now = time.Now
}

var globalAlertDeduper = newAlertDeduper()

// WithMCPTool attaches a verified registered MCP tool name to ctx and updates any active
// Sentry span description immediately so exceptions captured mid-execution carry the tool name.
// Callers must pass only registered server tool names (never unvalidated user input).
func WithMCPTool(ctx context.Context, toolName string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	safe := sanitizeTagValue(toolName, maxTagRunes)
	if safe == "" {
		return ctx
	}
	if sp := sentry.SpanFromContext(ctx); sp != nil {
		sp.Description = safe
	}
	return context.WithValue(ctx, mcpToolCtxKey{}, safe)
}

// MCPToolFromContext extracts the registered MCP tool name attached via WithMCPTool, if any.
func MCPToolFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	name, _ := ctx.Value(mcpToolCtxKey{}).(string)
	return name
}

// RecordPortalHealthy clears any active Sentry alert cooldown entries for portalID
// so a subsequent healthy -> unhealthy transition reports immediately.
func RecordPortalHealthy(portalID string) {
	globalAlertDeduper.clearPortal(portalID)
}

// ResetAlertDeduper clears in-memory Sentry alert deduplication windows (intended for tests).
func ResetAlertDeduper() {
	globalAlertDeduper.reset()
}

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
	"bmx-token":           {},
	"x-bmx-token":         {},
}

// Init initializes the global Sentry SDK when DSN is non-empty.
// When DSN is empty it returns a safe no-op flush function and performs no network activity.
func Init(cfg Config) (func(), error) {
	globalAlertDeduper.reset()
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
		normalizeStacktrace(event.Exception[i].Stacktrace)
	}

	for i := range event.Threads {
		normalizeStacktrace(event.Threads[i].Stacktrace)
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
// invalid JSON, oversized responses, TLS verification failures, and network failures)
// to Sentry while ignoring client validation errors, 4xx responses, cancellations, and SSRF rejections.
func CaptureUpstreamError(ctx context.Context, op string, err error) {
	CapturePortalUpstreamError(ctx, op, "", err)
}

// CapturePortalUpstreamError reports an upstream fault scoped to a specific open-data
// portal or data source ID, attaching structured tags (portal, upstream_host) and a
// deterministic fingerprint so faults on different portals never collide into one Sentry issue.
func CapturePortalUpstreamError(ctx context.Context, op, portalID string, err error) {
	if err == nil {
		return
	}
	kind, shouldSend := classifyError(err)
	if !shouldSend {
		return
	}

	safeOp := sanitizeTagValue(op, maxTagRunes)
	if safeOp == "" {
		safeOp = "upstream"
	}
	safePortal := sanitizeTagValue(portalID, maxTagRunes)
	upstreamHost := extractUpstreamHost(err)
	if safePortal != "" && !globalAlertDeduper.shouldReport(safePortal, upstreamHost, safeOp, kind) {
		return
	}

	fp := []string{"upstream", safeOp}
	if safePortal != "" {
		fp = append(fp, safePortal)
		if upstreamHost != "" && strings.HasPrefix(safeOp, "preview.") {
			fp = append(fp, upstreamHost)
		}
	} else if upstreamHost != "" {
		fp = append(fp, upstreamHost)
	}
	fp = append(fp, kind)

	mcpTool := MCPToolFromContext(ctx)

	hub := hubFromContext(ctx)
	hub.WithScope(func(scope *sentry.Scope) {
		scope.SetTag("op", safeOp)
		scope.SetTag("error_kind", kind)
		if safePortal != "" {
			scope.SetTag("portal", safePortal)
		}
		if upstreamHost != "" {
			scope.SetTag("upstream_host", upstreamHost)
		}
		if mcpTool != "" {
			scope.SetTag("mcp_tool", mcpTool)
		}
		scope.SetFingerprint(fp)
		hub.CaptureException(err)
	})
}

func normalizeStacktrace(st *sentry.Stacktrace) {
	if st == nil || len(st.Frames) == 0 {
		return
	}
	end := len(st.Frames)
	for end > 1 && isTelemetryWrapperFrame(st.Frames[end-1]) {
		end--
	}
	st.Frames = st.Frames[:end]
	for i := range st.Frames {
		st.Frames[i].InApp = isAppFrame(st.Frames[i])
	}
}

func isTelemetryWrapperFrame(f sentry.Frame) bool {
	return f.Module == telemetryModule || strings.HasPrefix(f.Module, telemetryModule+"/")
}

func isAppFrame(f sentry.Frame) bool {
	if isTelemetryWrapperFrame(f) {
		return false
	}
	return f.Module == appModulePrefix || strings.HasPrefix(f.Module, appModulePrefix+"/")
}

func sanitizeTagValue(raw string, maxRunes int) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, r := range trimmed {
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
		count++
		if maxRunes > 0 && count >= maxRunes {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

func extractUpstreamHost(err error) string {
	if err == nil {
		return ""
	}
	if hasMultipleSubErrors(err) {
		return ""
	}
	var httpErr *client.HTTPError
	if errors.As(err, &httpErr) && httpErr.URL != "" {
		if h := parseSafeHostname(httpErr.URL); h != "" {
			return h
		}
	}
	match := inlineURLRegex.FindString(err.Error())
	if match == "" {
		return ""
	}
	trimmed := strings.TrimRight(match, ":.,;)]}")
	return parseSafeHostname(trimmed)
}

func hasMultipleSubErrors(err error) bool {
	for cur := err; cur != nil; cur = errors.Unwrap(cur) {
		if multi, ok := cur.(interface{ Unwrap() []error }); ok {
			return len(multi.Unwrap()) > 1
		}
	}
	return false
}

func parseSafeHostname(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return sanitizeTagValue(strings.ToLower(u.Hostname()), maxHostRunes)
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
	case client.IsTLSCertError(err):
		return "tls_cert", true
	default:
		return "network", true
	}
}

func errorKindPriority(kind string) int {
	switch {
	case strings.HasPrefix(kind, "http_5"):
		return 6
	case kind == "timeout":
		return 5
	case kind == "body_too_large":
		return 4
	case kind == "invalid_json":
		return 3
	case kind == "tls_cert":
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
