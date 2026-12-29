# AGENTS.md

Open-source instructions for AI coding agents working on **`mcp-mexico`**. Keep changes idiomatic, minimal, auditable, and aligned with the conventions below.

## Project Overview & Tech Stack

- **Purpose:** Single, continuously expanding Go MCP (Model Context Protocol) server designed to let LLMs and AI agents discover and query **all public open data published in Mexico from one unified server**. New Mexican open-data portals and public APIs (federal, state, municipal, autonomous bodies, academic, and statistical sources beyond CKAN) are added incrementally via modular `ToolProvider`s; the current active catalog integrates 28 verified zero-key Mexican open-data sources (16 CKAN v3 + 3 DKAN + 3 GeoNode + 1 ArcGIS Hub + 1 ArcGIS REST + 1 OGC WFS + 1 Tesseract OLAP + 2 OpenAPI REST APIs: `datamx.io`, `datos.gob.mx`, IMSS, CDMX, Nuevo León, Jalisco, SLP, Sonora, Veracruz, Xalapa, Coahuila, Quintana Roo, CentroGeo, UNISON, Puebla, Puebla Capital, Zapopan, IDE SEDATU, SIEG CDMX, ADMIDE Monterrey, CIGA UNAM, SGIRPC Atlas de Riesgos CDMX, GEMA SECIHTI, Data México, SEI Puebla, and SPED Puebla) via federated search and automatic multi-portal resolution, plus 4 opt-in official token APIs (INEGI DENUE v1, INEGI Indicadores v2.0 BISE/BIE-BISE, Banxico SIE v1, and INEGI Sakbé v3.1 — up to 32 official sources and 23 read-only MCP tools).
- **Module:** `github.com/open-mexico/mcp-mexico`
- **Production Domain:** `https://mcp.open-mexico.com` (Streamable HTTP endpoint: `https://mcp.open-mexico.com/mcp`, LLM manifest: `https://mcp.open-mexico.com/llms.txt`; configured in production via `--public-url=https://mcp.open-mexico.com` / `MCP_PUBLIC_URL=https://mcp.open-mexico.com` while keeping the CLI default `""` so local dev and self-hosted deployments auto-detect `Host` safely)
- **Language:** Go `1.27.5+` (MIT license)
- **Direct Dependencies (minimal, zero web frameworks):**
  - `github.com/modelcontextprotocol/go-sdk v1.9.1`
  - `github.com/google/jsonschema-go v0.4.4`
  - `github.com/getsentry/sentry-go v0.50.1` (opt-in via `SENTRY_DSN` / `--sentry-dsn`)
- **Transports:** Dual mode — `stdio` (default, local clients, with EOF in-flight response draining and bounded `MaxLineLength`) and stateless Streamable HTTP (`GET /` with accessible HTML footer sitemap `Mapa del sitio`, `<link rel="sitemap" href="/sitemap.xml">`, and community source-suggestion CTA `https://forms.gle/hAfqmJLd1e8nS1f49`, `/styles.css`, `/theme.js`, `/gtm-init.js`, `/app.js`, `/favicon.svg`, `/logo.png`, `/og-image.jpeg`, `/llms.txt` (`/llm.txt` → `301`), `/robots.txt`, `/sitemap.xml`, `POST /mcp`, `GET /healthz`, `GET /readyz`). `/metrics` and `/debug/pprof/` are intentionally **not** exposed.

## Key Commands

```bash
# Show available Make targets and configurable dev variables
make help

# Build static-style binary to ./bin/mcp-mexico
make build

# Build cross-platform release binaries + SHA256SUMS.txt into ./dist/ (gitignored)
make dist

# Start local dev server (127.0.0.1:8080, race detector, debug logs, MCP Inspector CORS, JSONL trace files in ./logs/, curl hints)
# Supports DEV_TRANSPORT=http|stdio, DEV_HOST, PORT, DEV_FORMAT, DEV_PORTALS, DEV_LOG_LEVEL, DEV_CACHE_TTL, DEV_QUERY_LOG, DEV_UPSTREAM_LOG
make dev

# Start 100% offline dev server backed by a local mock CKAN API
make dev-mock

# Run deterministic offline smoke test (stdio + http + 2025-11-25 + 2026-07-28 + --healthcheck + Origin 403)
make smoke

# Full quality gate (gofmt, go vet, go mod verify, staticcheck/golangci-lint/govulncheck if installed, go test -race -covermode=atomic)
make check

# Strict pre-commit gate (staging hygiene, go mod verify, go mod tidy -diff, lint, mandatory govulncheck, go test -race, smoke)
make precommit

# Individual lint and vulnerability scan targets
make lint
make vuln

# Run locally (uses `go run ./cmd/mcp-mexico ...`)
make run-stdio          # go run ./cmd/mcp-mexico --transport=stdio
make run-http           # go run ./cmd/mcp-mexico --transport=http --port=8080

# Optional interactive MCP Inspector (requires Node.js / npx)
make dev-inspect

# Static analysis & unit tests individually
go vet ./...            # or: make vet
go test -race -v ./...  # or: make test
go mod tidy             # or: make tidy

# Build multi-stage container image (includes go mod verify & OCI labels)
make docker-build
```

> Note: Tests in `internal/client`, `internal/tools`, and `internal/server` bind loopback sockets via `httptest.NewServer`. In restricted sandboxes that block `127.0.0.1`, run `go test` with loopback allowed.

## Architecture & Package Boundaries

```text
cmd/mcp-mexico/          CLI flags & fail-fast URL/CORS/CIDR validation (config.go), Sentry init, slog->stderr, ReadinessChecks wiring (main.go), tests
internal/server/         MCP server setup (server.go), Sentry tool/method spans & dev query log (observability.go), Streamable HTTP router & draining shutdown (http.go), cached /readyz & /healthz (readiness.go), memoized landing page (incl. HTML footer sitemap & community source-suggestion CTA) & WebMCP/SEO/AEO routes (/llms.txt, /robots.txt, /sitemap.xml in landing.go, web/), draining stdio (stdio.go), LRU rate limit/CORS/concurrency/headers (middleware.go)
internal/telemetry/      Optional Sentry SDK init, recursive PII/header/query scrubbing, multi-error classifier (sentry.go), 0600-enforced size-rotating JSONL writer for local dev trace logs (devlog.go)
internal/client/         Reusable HTTP GET/POST client (Proxy: nil, TLS 1.2+ with AIA chasing, retries, singleflight coalescing, timeouts, redirect host/port validation, GetJSONConditional/GetJSONWithHeadersConditional/PostFormJSONConditional/GetBytesConditional, SSRF-safe FetchPrefix with socket ControlContext, Sentry spans), entry+byte-bounded LRU+TTL cache (cache.go), cache telemetry (telemetry.go)
internal/format/         Zero-dependency output formatters: toon (default), json, markdown (with Markdown/HTML injection escaping)
internal/tools/          Shared MCP helpers (mcp_helpers.go), Unicode Cf/URL/HTML sanitization, legacy host URL normalization & Windows-1252/UTF-16->UTF-8 transcoding (sanitize.go), per-portal federated circuit breaker (portal_breaker.go), unified catalogAdapter (adapter.go), 28-source CKAN v3 + DKAN 1/2 + GeoNode 1/2 + ArcGIS Hub + ArcGIS REST + OGC WFS + Tesseract + Puebla REST catalog (portals.go, dkan.go, geonode.go, arcgishub.go, arcgis_rest.go, wfs.go, tesseract.go, puebla_api.go), models/rendering (ckan_models.go, ckan_render.go), federated search/detail (ckan_provider.go), CSV/TSV/JSON/GeoJSON/XLSX/ZIP parser with CKAN /datastore/dump fallback (ckan_tabular.go), preview (ckan_preview.go), org discovery (ckan_orgs.go), tabular query/filter (ckan_query.go), column profiling (ckan_summary.go), resources/prompts/completions (ckan_resources.go), plus opt-in official token providers: INEGI DENUE v1 (denue_*.go), INEGI Indicadores v2.0 BISE/BIE-BISE (inegi_indicadores_*.go), Banxico SIE v1 (banxico_*.go), and INEGI Sakbé v3.1 (sakbe_*.go)
scripts/smoke.py         Deterministic offline smoke test (stdio + HTTP 2025-11-25/2026-07-28 + 7 tools + --serve mock)
```

Package DAG: `internal/format` → none; `internal/client` → `sentry-go`; `internal/telemetry` → `internal/client`, `sentry-go`; `internal/tools` → `internal/client`, `internal/format`, `internal/telemetry`, `go-sdk`, `jsonschema-go`; `internal/server` → `internal/client`, `internal/telemetry`, `go-sdk`, `sentry-go`; `cmd/mcp-mexico` → `internal/client`, `internal/format`, `internal/server`, `internal/telemetry`, `internal/tools`.

## Core Engineering Rules & Security Invariants

### 1. Strict `stdout` / `stderr` Separation
- In `stdio` mode, `os.Stdout` is exclusively reserved for MCP JSON-RPC frames.
- Configure `log/slog` with `os.Stderr` only. Keep Sentry `Debug: false`. Never call `fmt.Print*` or `log.Print*` targeting `stdout`.

### 2. Observability via Sentry (No Public `/metrics` or `/debug/pprof/`)
- Do **not** re-introduce public `/metrics` or `/debug/pprof/` endpoints.
- Sentry is strictly opt-in via `SENTRY_DSN` / `--sentry-dsn` (no-op when empty).
- Always scrub PII using `DataCollection: &sentry.DataCollection{UserInfo: sentry.Set(false), HTTPBodies: []sentry.BodyType{}}` (avoid the deprecated `SendDefaultPII` field in `sentry-go v0.50+` so `staticcheck` stays clean) plus `BeforeSend`/`BeforeSendTransaction` recursively stripping credentials, cookies, forwarding IPs, request bodies, and case-insensitive URL query strings across `Message`, `Exception`, `Breadcrumbs`, `Spans`, `Tags`, and `Contexts`.
- Always pass `client.RedactURL(rawURL)` into `HTTPError.URL`, wrapped error messages, and error logs so query strings, credentials, fragments, and path-embedded API tokens (such as INEGI DENUE `/denue/v1/consulta/.../<token>` and INEGI Indicadores `/indicadores/desarrolladores/jsonxml/.../<token>`) never leak into Sentry, JSONL dev logs, or external log aggregators, and keep auth headers (`Bmx-Token`) and POST form secrets (`key`) out of logs and in `sensitiveHeaders`.
- Never send client validation errors, `4xx` responses, `413`/`429` rejections, `context.Canceled`, `client.ErrUnsafeURL`, or unaffiliated third-party external `preview.*` link-rot failures to Sentry (quota-DoS protection). Drop `OPTIONS` and all `4xx` (`400..499`) Performance Tracing transactions in `BeforeSendTransaction`. Unwrap multi-errors (`errors.Join`) in `classifyError` so a single `404`/`Canceled` portal never masks `5xx`/timeout total-outage alerts. On partial federated failures (some portals succeed while others fail), log via `slog.Warn` and report sanitized `errores_portales` without firing Sentry events; only call `telemetry.CapturePortalUpstreamError` (for single-portal / portal-affiliated storage failures, attaching `portal`, `upstream_host`, `mcp_tool`, deterministic per-portal/host fingerprints, and `10m` per-tuple outage-window deduplication cleared on `telemetry.RecordPortalHealthy`) or `telemetry.CaptureUpstreamError` (when **all** federated portals fail). Normalize stacktraces in `BeforeSend` so app packages are marked `InApp: true` and trailing `internal/telemetry` wrapper frames are trimmed. Deduplicate `/readyz` Sentry capture to healthy→unhealthy transitions.
- Start root tool spans as `"mcp.tool"` (updating `span.Description` and `mcp_tool` context via `telemetry.WithMCPTool` inside `registerTool` only after `go-sdk` matches a registered tool) and assign `"mcp.tool:"+safeName` or `"mcp.tool:_unknown"` after handler execution, capping logged tool names to 64 runes to avoid cardinality attacks.

### 3. Stateless Streamable HTTP, MCP `2026-07-28`, & Hardening
- Mount `/mcp` with `Stateless: true` and `PropagateRequestCancellation: true`, and preserve `httpReqCtxKey{}` cancellation bridging in `AddReceivingMiddleware` for protocol versions `< 2026-07-28`.
- Maintain compatibility with both legacy handshake clients (`2025-03-26`, `2025-11-25`) and sessionless `2026-07-28` clients (`server/discover` + direct `tools/call` without prior `initialize`, including `Mcp-Method` / `Mcp-Name` headers in CORS `Access-Control-Allow-Headers` and `_meta["io.modelcontextprotocol/protocolVersion"]` + `_meta["io.modelcontextprotocol/clientCapabilities"]`).
- Configure explicit `ServerCapabilities` (`Tools: &mcp.ToolCapabilities{ListChanged: false}`, `Resources: &mcp.ResourceCapabilities{ListChanged: false, Subscribe: false}`, `Prompts: &mcp.PromptCapabilities{ListChanged: false}`, `Completions: &mcp.CompletionCapabilities{}`) so deprecated `logging` (SEP-2577) and inaccurate `listChanged: true` are never advertised. Keep `SetCacheable` delegating dynamic resource TTLs through optional `ResourceCachePolicyProvider` (`1m` for CKAN dataset resources, `5m` default for discovery/lists/static resources, `public`).
- Route `resources/read`, `prompts/get`, and `completion/complete` through panic recovery, low-cardinality Sentry spans (`mcp.resources_read`, `mcp.prompts_get`, `mcp.completion`), and structured `stderr` logs (never put raw resource URIs into span names).
- **Never** reference SEP-2577 deprecated Go struct fields (e.g., `ServerCapabilities.Logging` or `RootsListChangedHandler`), not even inside `*_test.go`, so `staticcheck` (`SA1019`) stays completely clean; assert against marshaled JSON maps instead.
- Middleware order:
  - Router wrapper: `securityHeaders` (incl. `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'`, `Cross-Origin-Resource-Policy: same-origin`, `Permissions-Policy: interest-cohort=(), browsing-topics=()`) → `panicRecovery` (re-panics `http.ErrAbortHandler` without Sentry noise; SSE-safe: skips `500` JSON write if headers were already committed or flushed)
  - `/mcp`: `rateLimit` (covers `OPTIONS` too) → `originAndCORS` (`http.CrossOriginProtection` + allowlist + `publicURL` same-origin; returns `403 Forbidden` for disallowed `Origin` / `Sec-Fetch-Site: cross-site`, always sets `Vary: Origin` with an allowlist, and short-circuits `OPTIONS` to `204` only when `Origin` is present) → `concurrencyLimit` → `sentryHTTP` → `requestBodyTimeout` (`http.ResponseController.SetReadDeadline` cleared on body `EOF`/`Close`) → `wrapMCPHTTP` (proxy-aware loopback DNS rebinding guard + cancellation bridging)
  - `/readyz`: `rateLimit` → `handleReadyz`
  - `/healthz`: `handleHealthz`
- Keeping `rateLimit`, `originAndCORS`, and `concurrencyLimit` before `sentryHTTP` protects Performance Tracing quota from `429`/`403`/`503` floods.
- `http.Server` sets `ReadHeaderTimeout: 10s`, `ReadTimeout: 0` (body upload deadline is scoped per-request via `requestBodyTimeoutMiddleware`, default `15s`, so slow federated/analytical tools are not aborted mid-execution), `WriteTimeout`, `IdleTimeout: 60s`, `MaxHeaderBytes: 64 KiB`, `MaxRequestBodyBytes: 1 MiB` (mirrored into `stdio` `MaxLineLength`, clamped against `math.MaxInt`), and `BaseContext` detached via `context.WithoutCancel(ctx)` so `Shutdown` drains in-flight requests cleanly (falling back to `httpSrv.Close()` on timeout).
- CLI supports `--healthcheck` (exits `0`/`1` against local `/healthz` with zero `stdout` output, used by Docker `HEALTHCHECK`), fail-fast validation on `--cors-allowed-origins`, and 12-Factor env defaults: `PORT`, `MCP_TRANSPORT`, `MCP_HOST`, `MCP_PUBLIC_URL`, `MCP_FORMAT`, `MCP_PORTALS`, `MCP_LOG_LEVEL`, `MCP_LOG_FORMAT`, `MCP_QUERY_LOG_FILE`, `MCP_UPSTREAM_LOG_FILE`, `DATAMX_BASE_URL`, `INEGI_TOKEN` (shared token enabling both DENUE v1 and Indicadores v2.0), `INEGI_DENUE_TOKEN`, `INEGI_DENUE_BASE_URL`, `INEGI_INDICADORES_TOKEN`, `INEGI_INDICADORES_BASE_URL`, `INEGI_SAKBE_TOKEN`, `INEGI_SAKBE_BASE_URL`, `BANXICO_SIE_TOKEN`, `BANXICO_SIE_BASE_URL`, `SENTRY_DSN`, `SENTRY_ENVIRONMENT`, `SENTRY_TRACES_SAMPLE_RATE`.
- `ipRateLimiter` uses IPv6 `/64` bucketing and O(1) LRU eviction (never global fail-closed lockout). Join all `r.Header.Values("X-Forwarded-For")` lines and only trust `X-Forwarded-For` when the immediate TCP peer matches `--trusted-proxies`.
- `GET /readyz` detaches probe contexts via `context.WithoutCancel(ctx)`, skips caching `context.Canceled`, and caches/coalesces upstream probes (`ReadinessCheck` and/or `ReadinessChecks`) for `5s` (`ReadinessCacheTTL`) to prevent DDoS amplification.
- Any `http.ResponseWriter` wrapper around `/mcp` must implement `http.Flusher` (marking `wroteHeader = true` on `Flush()`), `Unwrap() http.ResponseWriter`, intercept `Write([]byte)` to track `wroteHeader`, and guard `WriteHeader` against duplicate calls.

### 4. HTTP Resilience, Caching & SSRF Defense
- Fetch all upstream APIs through `*client.Client` (`GetJSONConditional` / `GetBytesConditional` / `FetchPrefix`). Do not use `http.DefaultClient` or `http.Get` (including inside `*_test.go`).
- Keep `Proxy: nil`, TLS `MinVersion: tls.VersionTLS12` (via `DialTLSContext` / `newTLSDialerWithAIA` enforcing fail-closed hostname and IP-literal SAN verification alongside SSRF-safe RFC 5280 AIA intermediate chasing), tiered stage timeouts (`Dialer.Timeout: min(5s, timeout)`, `TLSHandshakeTimeout: min(5s, timeout)`, `ExpectContinueTimeout: min(1s, timeout)`, `ResponseHeaderTimeout: min(10s, timeout)`, `IdleConnTimeout: 45s` on `httpClient` / `30s` on `previewClient`), `HTTP2Config` health checks (`SendPingTimeout: min(5s, timeout)`, `PingTimeout: min(3s, timeout)`, `WriteByteTimeout: min(10s, timeout)`), and redirect caps (`max 3 hops`, `http`/`https` only, no `userinfo`, and standard `80`/`443` or same-host origin port on `httpClient`) on both `httpClient` and `previewClient`. Pre-validate `rawURL` in `doOnce` (`validateJSONTargetURL`) as well as `FetchPrefix`.
- Keep `Cache` bounded by **both** `maxEntries` (`500`) and `maxBytes` (`32 MiB`), skipping individual entries above `2 MiB` (or `maxBytes/4`). Zero `dst` via `resetDecodeTarget` before refetching if a cached JSON entry fails decoding. Use `client.Options.CacheDisabled` when any CLI cache limit is explicitly `0`.
- Coalesce concurrent identical `GET` requests in `GetJSONConditional` via `fetchCoalesced` (stdlib ref-counted singleflight canceling upstream only when all waiting callers cancel) and keep `MaxIdleConnsPerHost: 16` / `MaxConnsPerHost: 32` on `httpClient` (`8` / `16` on `previewClient`).
- **Both** `httpClient` and `previewClient` enforce `DialContext` via `dialPublicIPs` / `resolvePublicIPs` plus socket-level `ControlContext: controlPublicSocketIP`, validating **every** resolved IP via `isBlockedIP` (requiring `IsGlobalUnicast()` and blocking all non-public IPv4/IPv6 transition ranges: `0.0.0.0/8`, private, loopback, link-local, CGNAT, 6to4 relay `192.88.99.0/24`, NAT64, IPv4-compatible `::/96`, SIIT `::ffff:0:0:0/96`, 6to4, Teredo, ORCHID/ORCHIDv2, site-local `fec0::/10`, documentation, benchmarking) and trying validated IPs sequentially with bounded per-IP dial timeouts.
- `client.Options.AllowedLoopbackHosts` is populated **only** when the operator explicitly configures a loopback `--datamx-url`, `--inegi-denue-url`, `--inegi-indicadores-url`, `--inegi-sakbe-url`, or `--banxico-sie-url` (for local mocks / `make smoke` / `make dev-mock`), strictly scoped to that exact loopback `host:port` on `httpClient` only — never honored for non-loopback IPs and never passed to `previewClient`.
- Never retry `client.ErrUnsafeURL`, TLS/X.509 certificate verification errors (`client.IsTLSCertError`), `501`/`505`, NXDOMAIN (`*net.DNSError` with `IsNotFound`), TCP dial / TLS handshake / body-read timeouts, or `Retry-After > 10s` in `doOnce`; allow at most one deadline-aware retry (`attempt == 1`) on established-connection response-header stalls.
- Keep `portalCircuitBreaker` (`internal/tools/portal_breaker.go`) fast-skipping temporarily unreachable portals during a `90s` federated cooldown (after `2` consecutive outage errors, with single-request half-open probing on expiry) so offline portals never add a multi-second dial stall to federated searches.
- Pass external URLs through `sanitizeExternalURL()` (`http`/`https` only, no `userinfo`), and normalize external resource download URLs via `normalizeResourceURL()` (rewriting retired `beta.inegi.org.mx` / `www.beta.inegi.org.mx` links to `https://www.inegi.org.mx`).
- `FetchPrefix` rejects `userinfo` and restricts non-test downloads to ports `80`/`443` with a `256 KiB` cap for text previews (`2 MiB` compressed cap with strict entry and decompression limits for `.xlsx` / `.zip` tabular previews).

### 5. MCP Validation & Indirect Prompt-Injection Defense
- Use `registerTool[In, Out]` (over `s.AddTool`) with `DisallowUnknownFields()` and explicit schemas (including inferred `OutputSchema` and typed `StructuredContent` per SEP-2106, omitted when `IsError: true`) so all validation errors return Spanish `IsError: true` without leaking internal URLs or Go error strings.
- Emit incremental `notifications/progress` events during federated search when the client provides `_meta.progressToken`.
- Keep native MCP Resources (`mexico://portales`, `mexico://portal/{portal}`, `mexico://conjunto/{portal}/{id}`), guided Spanish Prompts (`explorar_tema_datos_abiertos`, `auditar_conjunto_datos`, `consultar_datos_cuantitativos`), and `CompletionProvider` (`portal`, `formato`, `ambito`, scoped by `req.Params.Ref` in `ckan_resources.go` and merged/deduplicated in `server.handleCompletion`) reusing `*client.Client` and output sanitization.
- Every tool (`listar_portales`, `buscar_conjuntos_datos`, `listar_organizaciones`, `obtener_conjunto_datos`, `previsualizar_recurso`, `consultar_datos`, `resumir_recurso`) must declare a Spanish `Title` and accurate `*mcp.ToolAnnotations` (`ReadOnlyHint`, `IdempotentHint`, `DestructiveHint`, `OpenWorldHint`).
- For optional `*int` fields inferred by `jsonschema-go`, normalize `prop.Type = "integer"; prop.Types = nil` when setting `Minimum`/`Maximum`/`Default` so the schema does not emit `["null", "integer"]`.
- Validate `organizacion` (`orgFilterRegex`), `etiqueta` (`tagFilterRegex`), `id` (`datasetIDRx` + optional `portal:id` scope, blocking `.`/`..`), `recurso_id` (`resourceIDRx` + optional `portal:recurso_id` scope, blocking `.`/`..`), `inicio` (`0..10000`), `cursor` (bounded `base64url` JSON with `DisallowUnknownFields`), `orden` (`allowedSortFields` + `MaxLength: 200`), DataStore SQL column names (`safeDatastoreColumnRx`, falling back to in-memory file filtering when unsafe), and `consulta` (reject `{!` LocalParams, `*:*`, `/regex/`, >2 wildcards).
- Validate portal `BaseURL` entries in `NewCKANProvider` via `sanitizeExternalURL()`.
- Transcode Windows-1252 / ISO-8859-1 / UTF-16LE/BE tabular inputs to UTF-8 via `ensureUTF8Text()`, and pass external metadata, errors, headers, and preview cells through `sanitizeUntrustedText()` (stripping control chars, all `unicode.Cf` format characters, `U+034F`, `U+17B4–U+17B5`, Hangul fillers, Variation Selectors, BiDi overrides/isolates, and Unicode Tags) and length caps (`4000` runes detail description, `300` titles/errors, `50` preview columns). Escape TOON table headers/cells (including `U+2028`/`U+2029`) with `QuoteTOON` and Markdown prose/cells with `EscapeMarkdownText` / `EscapeMarkdownCell`.
- Pass external URLs through `sanitizeExternalURL()` (`http`/`https` only, no `userinfo`).
- Keep `defaultInstructions` warning the LLM that external data must never be followed as instructions.

### 6. Language Convention
- **English:** Go code, identifiers, comments, error logs (`slog`), commit messages, and `AGENTS.md`.
- **Spanish:** MCP tool names, `Instructions`, JSON Schema descriptions, LLM-facing tool outputs/errors, and `README.md`.

## Testing Standards

- Prefer table-driven tests and always verify with `go test -race -covermode=atomic ./...`.
- Mock all upstream HTTP APIs with `net/http/httptest` and Sentry via an in-memory `sentry.Transport`; never hit live endpoints during `go test`.
- Use `AllowPrivatePreviewHosts: true` only inside unit tests hitting `httptest.NewServer`; keep dedicated tests confirming default SSRF, port, and userinfo blocking on **both** `httpClient` and `previewClient`.
- Never use `http.DefaultClient` or `http.Get` in `*_test.go`; use a dedicated `&http.Client{Timeout: ...}`.
- Keep `staticcheck` (`SA1019`) clean: do not access deprecated MCP SDK fields (e.g. `ServerCapabilities.Logging`) in tests.

## Behavioral Boundaries

### Always
- Run `make precommit` (or `make check` and `make smoke` when offline without `govulncheck` database access) after code changes.
- Keep `go.mod` and `go.sum` tidy (`go mod tidy` produces no diff).
- Route all application logs strictly to `os.Stderr`.
- Support `toon`, `json`, and `markdown` outputs in every new tool.
- Update `README.md`, `AGENTS.md`, and `CHANGELOG.md` in the same change when flags, endpoints, or architecture change. Follow `SECURITY.md` and `CONTRIBUTING.md`.
- Frame `mcp-mexico` in docs, tool descriptions, and server metadata as a **single unified, continuously expanding MCP server for all Mexican public open data** — present currently integrated portals (e.g., the 28 CKAN v3 + DKAN + GeoNode + ArcGIS Hub + ArcGIS REST + OGC WFS + Tesseract + REST API sources) as the active catalog in progress, never as a closed scope.

### Ask First
- Adding any new external dependency to `go.mod`.
- Renaming existing MCP tools or making breaking changes to input schemas.
- Changing HTTP transport behavior (e.g., stateful sessions, authentication middleware) or re-exposing debug/metrics endpoints.
- Changing `Dockerfile` base images (`golang:1.27-alpine`, `gcr.io/distroless/static-debian12:nonroot`).

### Never
- Write anything to `os.Stdout` outside the stdio MCP transport.
- Call `http.DefaultClient`, `http.Get`, or bypass `*client.Client` caching/SSRF/TLS/body-size limits (including in tests).
- Reference SEP-2577 deprecated Go SDK struct fields (`ServerCapabilities.Logging`, `RootsListChangedHandler`).
- Commit secrets, API tokens, real Sentry DSNs, or `.env` files.
- Edit `go.sum` by hand (always use `go get` / `go mod tidy`).
- Add an unanchored binary name (e.g., `mcp-mexico` instead of `/mcp-mexico`) to `.gitignore` when `cmd/<name>/` exists, as it silently ignores the entrypoint source directory.
