package telemetry

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getsentry/sentry-go"

	"github.com/open-mexico/mcp-mexico/internal/client"
)

type mockTransport struct {
	mu     sync.Mutex
	events []*sentry.Event
}

func (m *mockTransport) Configure(sentry.ClientOptions) {}

func (m *mockTransport) SendEvent(ev *sentry.Event) {
	m.mu.Lock()
	m.events = append(m.events, ev)
	m.mu.Unlock()
}

func (m *mockTransport) Flush(time.Duration) bool              { return true }
func (m *mockTransport) FlushWithContext(context.Context) bool { return true }
func (m *mockTransport) Close()                                {}
func (m *mockTransport) Events() []*sentry.Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*sentry.Event, len(m.events))
	copy(out, m.events)
	return out
}

func initMockSentry(t *testing.T) *mockTransport {
	t.Helper()
	ResetAlertDeduper()
	tr := &mockTransport{}
	if err := sentry.Init(sentry.ClientOptions{
		Dsn:                   "http://public@example.com/1",
		Transport:             tr,
		AttachStacktrace:      true,
		BeforeSend:            scrubEvent,
		BeforeSendTransaction: scrubTransaction,
		EnableTracing:         true,
		TracesSampleRate:      1.0,
	}); err != nil {
		t.Fatalf("sentry.Init mock failed: %v", err)
	}
	t.Cleanup(func() {
		ResetAlertDeduper()
		_ = sentry.Init(sentry.ClientOptions{})
	})
	return tr
}

func TestInitDisabledAndValidation(t *testing.T) {
	flush, err := Init(Config{DSN: ""})
	if err != nil {
		t.Fatalf("expected nil error for empty DSN, got %v", err)
	}
	flush()

	if _, err := Init(Config{DSN: "http://public@example.com/1", TracesSampleRate: 1.5}); err == nil {
		t.Fatal("expected error for invalid traces sample rate")
	}
}

func TestScrubEventStripsPIIAndSecrets(t *testing.T) {
	ev := &sentry.Event{
		User: sentry.User{
			ID:        "u1",
			Email:     "secret@example.mx",
			IPAddress: "203.0.113.10",
		},
		Request: &sentry.Request{
			URL:         "https://user:pass@datamx.io/api/3/action/package_search?q=secreto#frag",
			QueryString: "q=secreto",
			Cookies:     "sid=abc",
			Data:        `{"secret":"value"}`,
			Env:         map[string]string{"TOKEN": "xyz"},
			Headers: map[string]string{
				"Authorization":   "Bearer secret",
				"Bmx-Token":       "bmx-64char-secret-token",
				"Cookie":          "session=123",
				"X-Forwarded-For": "198.51.100.1",
				"Content-Type":    "application/json",
			},
		},
		Tags: map[string]string{
			"url": "https://datamx.io/search?token=abc",
		},
		Breadcrumbs: []*sentry.Breadcrumb{
			{Data: map[string]any{"url": "https://datamx.io/item?id=secret"}},
		},
	}

	got := scrubEvent(ev, nil)
	if got.User.ID != "" || got.User.Email != "" || got.User.IPAddress != "" || got.User.Data != nil {
		t.Fatalf("expected user to be cleared, got %+v", got.User)
	}
	if got.Request.Cookies != "" || got.Request.Data != "" || got.Request.QueryString != "" || got.Request.Env != nil {
		t.Fatalf("expected sensitive request fields cleared: %+v", got.Request)
	}
	if got.Request.URL != "https://datamx.io/api/3/action/package_search" {
		t.Fatalf("expected sanitized request URL, got %q", got.Request.URL)
	}
	if _, ok := got.Request.Headers["Authorization"]; ok {
		t.Error("expected Authorization header stripped")
	}
	if _, ok := got.Request.Headers["Bmx-Token"]; ok {
		t.Error("expected Bmx-Token header stripped")
	}
	if _, ok := got.Request.Headers["Cookie"]; ok {
		t.Error("expected Cookie header stripped")
	}
	if _, ok := got.Request.Headers["X-Forwarded-For"]; ok {
		t.Error("expected X-Forwarded-For header stripped")
	}
	if got.Request.Headers["Content-Type"] != "application/json" {
		t.Error("expected non-sensitive Content-Type header preserved")
	}
	if got.Tags["url"] != "https://datamx.io/search" {
		t.Fatalf("expected tag url stripped, got %q", got.Tags["url"])
	}
	if got.Breadcrumbs[0].Data["url"] != "https://datamx.io/item" {
		t.Fatalf("expected breadcrumb url stripped, got %v", got.Breadcrumbs[0].Data["url"])
	}

	// Inline URLs in message, exception, breadcrumbs, spans, and contexts must be redacted (case-insensitive scheme).
	ev2 := &sentry.Event{
		Message: "failed GET HTTPS://user:pass@datamx.io/api?q=secreto#frag: timeout",
		Exception: []sentry.Exception{
			{Value: "decode json from https://datamx.io/search?q=privado&rows=5: unexpected EOF"},
		},
		Breadcrumbs: []*sentry.Breadcrumb{
			{
				Message: "fetch HTTP://datamx.io/b?key=crumbsecret failed",
				Data:    map[string]any{"nested": []any{"https://datamx.io/n?token=listsecret"}},
			},
		},
		Spans: []*sentry.Span{
			{
				Description: "GET https://datamx.io/span?api_key=spansecret",
				Tags:        map[string]string{"http.url": "https://datamx.io/t?k=tagsecret"},
				Data:        map[string]any{"target": "https://datamx.io/d?k=datasecret"},
			},
		},
		Contexts: map[string]sentry.Context{
			"custom": {
				"endpoint":          "HTTPS://datamx.io/ctx?token=ctxsecret",
				"inegi_indicadores": "https://www.inegi.org.mx/app/api/indicadores/desarrolladores/jsonxml/INDICATOR/1002000001/es/00/true/BISE/2.0/inegi-secret-uuid?type=json",
			},
		},
	}
	got2 := scrubEvent(ev2, nil)
	if strings.Contains(got2.Message, "secreto") || strings.Contains(got2.Message, "user:pass") {
		t.Fatalf("expected uppercase-scheme message URL scrubbed, got %q", got2.Message)
	}
	if strings.Contains(got2.Exception[0].Value, "privado") || !strings.Contains(got2.Exception[0].Value, "https://datamx.io/search:") {
		t.Fatalf("expected exception URL scrubbed, got %q", got2.Exception[0].Value)
	}
	for _, forbidden := range []string{"crumbsecret", "listsecret", "spansecret", "tagsecret", "datasecret", "ctxsecret", "inegi-secret-uuid"} {
		rawJSON := fmt.Sprintf("%+v %+v %+v", got2.Breadcrumbs[0], got2.Spans[0], got2.Contexts)
		if strings.Contains(rawJSON, forbidden) {
			t.Fatalf("expected %q scrubbed from event metadata, got %s", forbidden, rawJSON)
		}
	}
}

func TestScrubTransactionDropsNoisyQuotaEvents(t *testing.T) {
	cases := []struct {
		name string
		ev   *sentry.Event
		drop bool
	}{
		{
			name: "options request dropped",
			ev:   &sentry.Event{Transaction: "OPTIONS /mcp"},
			drop: true,
		},
		{
			name: "403 tag dropped",
			ev:   &sentry.Event{Transaction: "POST /mcp", Tags: map[string]string{"http.status_code": "403"}},
			drop: true,
		},
		{
			name: "413 trace context data dropped",
			ev: &sentry.Event{
				Transaction: "POST /mcp",
				Contexts: map[string]sentry.Context{
					"trace": {"data": map[string]any{"http.status_code": 413}},
				},
			},
			drop: true,
		},
		{
			name: "429 trace context float64 dropped",
			ev: &sentry.Event{
				Transaction: "POST /mcp",
				Contexts: map[string]sentry.Context{
					"trace": {"data": map[string]any{"http.status_code": float64(429)}},
				},
			},
			drop: true,
		},
		{
			name: "200 kept and scrubbed",
			ev: &sentry.Event{
				Transaction: "POST /mcp",
				Tags:        map[string]string{"http.status_code": "200", "url": "https://datamx.io/s?q=secret"},
			},
			drop: false,
		},
		{
			name: "400 bad request tag dropped",
			ev:   &sentry.Event{Transaction: "POST /mcp", Tags: map[string]string{"http.status_code": "400"}},
			drop: true,
		},
		{
			name: "405 method not allowed tag dropped",
			ev:   &sentry.Event{Transaction: "DELETE /mcp", Tags: map[string]string{"http.status_code": "405"}},
			drop: true,
		},
		{
			name: "500 kept",
			ev:   &sentry.Event{Transaction: "POST /mcp", Tags: map[string]string{"http.status_code": "500"}},
			drop: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := scrubTransaction(tc.ev, nil)
			if tc.drop && got != nil {
				t.Fatalf("expected transaction dropped, got %+v", got)
			}
			if !tc.drop {
				if got == nil {
					t.Fatal("expected transaction kept, got nil")
				}
				if rawURL, ok := got.Tags["url"]; ok && strings.Contains(rawURL, "secret") {
					t.Fatalf("expected transaction URL scrubbed, got %q", rawURL)
				}
			}
		})
	}
}

func TestCaptureUpstreamErrorFiltering(t *testing.T) {
	tr := initMockSentry(t)

	// Ignored errors must not emit Sentry events.
	CaptureUpstreamError(context.Background(), "op", nil)
	CaptureUpstreamError(context.Background(), "op", context.Canceled)
	CaptureUpstreamError(context.Background(), "op", client.ErrUnsafeURL)
	CaptureUpstreamError(context.Background(), "op", &client.HTTPError{StatusCode: 404, URL: "https://datamx.io"})
	CaptureUpstreamError(context.Background(), "op", &client.HTTPError{StatusCode: 429, URL: "https://datamx.io"})
	if got := len(tr.Events()); got != 0 {
		t.Fatalf("expected 0 events for ignored errors, got %d", got)
	}

	// Captured upstream faults.
	CaptureUpstreamError(context.Background(), "search", &client.HTTPError{StatusCode: 502, URL: "https://datamx.io"})
	CaptureUpstreamError(context.Background(), "search", fmt.Errorf("wrap: %w", client.ErrTimeout))
	CaptureUpstreamError(context.Background(), "search", client.ErrInvalidJSON)
	CaptureUpstreamError(context.Background(), "search", client.ErrBodyTooLarge)
	CaptureUpstreamError(context.Background(), "search", errors.New("connection reset"))

	// Joined errors: 404 + Canceled must stay ignored, whereas 404 + 503 must capture http_503!
	CaptureUpstreamError(context.Background(), "federated", errors.Join(
		&client.HTTPError{StatusCode: 404, URL: "https://a.mx"},
		context.Canceled,
	))
	CaptureUpstreamError(context.Background(), "federated", errors.Join(
		&client.HTTPError{StatusCode: 404, URL: "https://a.mx"},
		&client.HTTPError{StatusCode: 503, URL: "https://b.mx"},
	))

	events := tr.Events()
	if len(events) != 6 {
		t.Fatalf("expected 6 captured upstream events, got %d", len(events))
	}
	wantKinds := []string{"http_502", "timeout", "invalid_json", "body_too_large", "network", "http_503"}
	for i, kind := range wantKinds {
		if events[i].Tags["error_kind"] != kind {
			t.Errorf("event %d: got error_kind=%q, want %q", i, events[i].Tags["error_kind"], kind)
		}
	}
}

func TestCapturePanic(t *testing.T) {
	tr := initMockSentry(t)
	CapturePanic(context.Background(), nil, "test")
	CapturePanic(context.Background(), "boom panic", "mcp_middleware")

	events := tr.Events()
	if len(events) != 1 {
		t.Fatalf("expected 1 panic event, got %d", len(events))
	}
	if events[0].Level != sentry.LevelFatal || events[0].Tags["component"] != "mcp_middleware" {
		t.Fatalf("unexpected panic event metadata: level=%s tags=%+v", events[0].Level, events[0].Tags)
	}
	if !strings.Contains(events[0].Message, "boom panic") && len(events[0].Exception) == 0 {
		t.Fatalf("expected panic payload in event: %+v", events[0])
	}
}

func TestScrubEventRedactsINEGIDENUEPathToken(t *testing.T) {
	const token = "99999999-aaaa-bbbb-cccc-dddddddddddd"
	rawURL := "https://www.inegi.org.mx/app/api/denue/v1/consulta/Buscar/cafe/19.43,-99.13/500/" + token

	ev := &sentry.Event{
		Message: "upstream failure calling " + rawURL,
		Exception: []sentry.Exception{
			{Value: "get " + rawURL + ": timeout"},
		},
		Tags: map[string]string{
			"url": rawURL,
		},
		Breadcrumbs: []*sentry.Breadcrumb{
			{
				Message: "calling " + rawURL,
				Data:    map[string]any{"url": rawURL},
			},
		},
		Spans: []*sentry.Span{
			{
				Description: "GET " + rawURL,
				Tags:        map[string]string{"url": rawURL},
				Data:        map[string]any{"http.url": rawURL},
			},
		},
	}

	got := scrubEvent(ev, nil)
	if strings.Contains(got.Message, token) || !strings.Contains(got.Message, "/<redacted>") {
		t.Fatalf("message not scrubbed: %q", got.Message)
	}
	if strings.Contains(got.Exception[0].Value, token) || !strings.Contains(got.Exception[0].Value, "/<redacted>") {
		t.Fatalf("exception not scrubbed: %q", got.Exception[0].Value)
	}
	if strings.Contains(got.Tags["url"], token) || !strings.HasSuffix(got.Tags["url"], "/<redacted>") {
		t.Fatalf("tag url not scrubbed: %q", got.Tags["url"])
	}
	if strings.Contains(got.Breadcrumbs[0].Message, token) || strings.Contains(got.Breadcrumbs[0].Data["url"].(string), token) {
		t.Fatalf("breadcrumb not scrubbed: %+v", got.Breadcrumbs[0])
	}
	if strings.Contains(got.Spans[0].Description, token) ||
		strings.Contains(got.Spans[0].Tags["url"], token) ||
		strings.Contains(got.Spans[0].Data["http.url"].(string), token) {
		t.Fatalf("span not scrubbed: %+v", got.Spans[0])
	}
}

func TestCapturePortalUpstreamError_FingerprintingTagsAndInAppFrames(t *testing.T) {
	tr := initMockSentry(t)

	timeoutErr := fmt.Errorf("%w: request https://datos.ciudadanos.cdmx.gob.mx/api/3/action/package_search: context deadline exceeded", client.ErrTimeout)
	CapturePortalUpstreamError(context.Background(), "ckan.search", "ciudadanos_cdmx", timeoutErr)
	CapturePortalUpstreamError(context.Background(), "ckan.search", "imss", &client.HTTPError{
		StatusCode: 502,
		URL:        "https://datos.imss.gob.mx/api/3/action/package_search",
	})
	CapturePortalUpstreamError(context.Background(), "preview.csv", "inecc", fmt.Errorf("tls: %w", x509.UnknownAuthorityError{}))

	events := tr.Events()
	if len(events) != 3 {
		t.Fatalf("expected 3 events, got %d", len(events))
	}

	ev0 := events[0]
	if ev0.Tags["portal"] != "ciudadanos_cdmx" || ev0.Tags["upstream_host"] != "datos.ciudadanos.cdmx.gob.mx" || ev0.Tags["error_kind"] != "timeout" {
		t.Fatalf("unexpected tags on portal timeout event: %+v", ev0.Tags)
	}
	wantFP0 := []string{"upstream", "ckan.search", "ciudadanos_cdmx", "timeout"}
	if !reflect.DeepEqual(ev0.Fingerprint, wantFP0) {
		t.Fatalf("fingerprint[0] = %v, want %v", ev0.Fingerprint, wantFP0)
	}

	ev1 := events[1]
	wantFP1 := []string{"upstream", "ckan.search", "imss", "http_502"}
	if !reflect.DeepEqual(ev1.Fingerprint, wantFP1) || ev1.Tags["upstream_host"] != "datos.imss.gob.mx" {
		t.Fatalf("unexpected fingerprint/tags on imss 502 event: fp=%v tags=%+v", ev1.Fingerprint, ev1.Tags)
	}
	if reflect.DeepEqual(ev0.Fingerprint, ev1.Fingerprint) {
		t.Fatal("distinct portal failures must not share the same Sentry fingerprint")
	}

	ev2 := events[2]
	if ev2.Tags["error_kind"] != "tls_cert" {
		t.Fatalf("expected tls_cert error_kind, got %q", ev2.Tags["error_kind"])
	}

	// Verify synthetic stacktrace normalization marks app modules InApp=true and strips trailing telemetry wrapper frames.
	synth := &sentry.Event{
		Exception: []sentry.Exception{{
			Type:  "*fmt.wrapError",
			Value: "upstream request timed out",
			Stacktrace: &sentry.Stacktrace{
				Frames: []sentry.Frame{
					{Module: "github.com/modelcontextprotocol/go-sdk/mcp", Function: "(*Server).callTool"},
					{Module: "github.com/open-mexico/mcp-mexico/internal/tools", Function: "(*DataMXProvider).searchSinglePortal"},
					{Module: "github.com/open-mexico/mcp-mexico/internal/telemetry", Function: "CapturePortalUpstreamError"},
					{Module: "github.com/open-mexico/mcp-mexico/internal/telemetry", Function: "CapturePortalUpstreamError.func1"},
				},
			},
		}},
	}
	scrubbed := scrubEvent(synth, nil)
	frames := scrubbed.Exception[0].Stacktrace.Frames
	if len(frames) != 2 {
		t.Fatalf("expected 2 frames after stripping telemetry wrapper frames, got %d: %+v", len(frames), frames)
	}
	if frames[0].InApp {
		t.Errorf("third-party SDK frame must have InApp=false: %+v", frames[0])
	}
	if !frames[1].InApp || frames[1].Function != "(*DataMXProvider).searchSinglePortal" {
		t.Errorf("expected top frame to be InApp searchSinglePortal, got %+v", frames[1])
	}
}

func TestCapturePortalUpstreamError_OutageDeduplicationAndMCPToolContext(t *testing.T) {
	tr := initMockSentry(t)

	now := time.Date(2026, 12, 28, 17, 0, 0, 0, time.UTC)
	globalAlertDeduper.mu.Lock()
	globalAlertDeduper.now = func() time.Time { return now }
	globalAlertDeduper.mu.Unlock()

	tx := sentry.StartTransaction(context.Background(), "mcp.tool", sentry.WithOpName("mcp.tool"))
	tx.Description = "mcp.tool"
	ctx := WithMCPTool(tx.Context(), "consultar_datos")
	if tx.Description != "consultar_datos" {
		t.Fatalf("expected active span description updated to consultar_datos, got %q", tx.Description)
	}
	if got := MCPToolFromContext(ctx); got != "consultar_datos" {
		t.Fatalf("MCPToolFromContext = %q, want consultar_datos", got)
	}

	qrooTimeout := fmt.Errorf("%w: request http://datos.qroo.gob.mx/api/3/action/package_search: dial tcp 148.235.148.85:80: i/o timeout", client.ErrTimeout)
	CapturePortalUpstreamError(ctx, "ckan.search", "qroo", qrooTimeout)
	// Duplicate within 10m cooldown must be suppressed.
	CapturePortalUpstreamError(ctx, "ckan.search", "qroo", qrooTimeout)
	if got := len(tr.Events()); got != 1 {
		t.Fatalf("expected duplicate portal timeout within cooldown to emit 1 event, got %d", got)
	}
	if tr.Events()[0].Tags["mcp_tool"] != "consultar_datos" {
		t.Fatalf("expected mcp_tool=consultar_datos tag, got %+v", tr.Events()[0].Tags)
	}

	// Recovery resets cooldown immediately so a fresh outage emits a new transition event.
	RecordPortalHealthy("qroo")
	CapturePortalUpstreamError(ctx, "ckan.search", "qroo", qrooTimeout)
	if got := len(tr.Events()); got != 2 {
		t.Fatalf("expected recovery reset to allow new transition event (total 2), got %d", got)
	}

	// Advancing past the 10m cooldown also re-arms alerting.
	globalAlertDeduper.mu.Lock()
	now = now.Add(defaultAlertCooldown + time.Second)
	globalAlertDeduper.mu.Unlock()
	CapturePortalUpstreamError(ctx, "ckan.search", "qroo", qrooTimeout)
	if got := len(tr.Events()); got != 3 {
		t.Fatalf("expected alert after cooldown expiry (total 3), got %d", got)
	}

	// Preview operations include both portal and upstream_host in the fingerprint.
	previewErr := fmt.Errorf("%w: Get \"https://repodatos.atdt.gob.mx/archivo.csv\": i/o timeout", client.ErrTimeout)
	CapturePortalUpstreamError(ctx, "preview.csv", "datos_gob_mx", previewErr)
	events := tr.Events()
	if len(events) != 4 {
		t.Fatalf("expected 4 events, got %d", len(events))
	}
	wantPreviewFP := []string{"upstream", "preview.csv", "datos_gob_mx", "repodatos.atdt.gob.mx", "timeout"}
	if !reflect.DeepEqual(events[3].Fingerprint, wantPreviewFP) {
		t.Fatalf("preview fingerprint = %v, want %v", events[3].Fingerprint, wantPreviewFP)
	}
	tx.Finish()
}
