# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- Public root landing page (`GET /`) with embedded assets (`/app.js`, `/favicon.svg`, `/logo.png`, `/og-image.jpeg`), Open Graph / Twitter `summary_large_image` social metadata, Open México brand palette, AEO/SEO discovery files (`/llms.txt`, `/robots.txt`, `/sitemap.xml`), strict SHA-256 CSP (no `'unsafe-inline'`), gzip compression, LLM installation tabs first (Claude, Cursor, VS Code, Claude Code, Gemini CLI, ChatGPT/HTTP & stdio), Open México overview, dynamic active portals table, `FAQPage`/`HowTo`/`SoftwareApplication`/`Person`/`Organization` JSON-LD with author attribution (`Arturo Ortega`, `@macarthuror`), WCAG-compliant light/dark styling, and progressive WebMCP support (declarative `buscar_conjuntos_datos` form + imperative `document.modelContext` / `navigator.modelContext` tools).
- Landing page UI/UX and accessibility refresh: single MCP endpoint copy point per assistant panel, layout-shift-free copy buttons (icon swap + `role="status"` bubble, delegated handler, VoiceOver-safe repeats), exclusive `<details name="dev-config">` accordion for developer snippets, non-color selected-tab indicator with `#conectar-<tab>` deep links and remembered choice, scannable search results (portal badge, relative `Intl` dates, format chips, 3-line clamp, "Copiar pregunta para tu IA" / "Copiar ID"), spinner + skeleton loading, `AbortController`-superseded searches, plain-language errors with retry, actionable empty state, `<optgroup>`-grouped portal selector, trust badges and secondary hero CTA, sticky compact header (progressive `scroll-state` styling, icon-only theme toggle, `scroll-padding-top`), active-section `aria-current` navigation, and external-link indicators. Inline SVG sprite only; strict CSP unchanged.
- Optional `--public-url` CLI flag (`MCP_PUBLIC_URL` env var) with fail-fast URL validation for canonical URLs, sitemap, `llms.txt`, and installation snippets (safe Host/trusted-proxy fallback when unset).
- Native MCP enhancements (zero new dependencies):
  - `OutputSchema` and typed `StructuredContent` (SEP-2106) across all 4 tools while preserving compact `toon`/`json`/`markdown` `TextContent` (and omitting `StructuredContent` on `IsError: true`).
  - Portable JSON Schema `pattern` constraints on `organizacion`, `id`, and `recurso_id`.
  - Incremental `notifications/progress` events during federated search when the client supplies `_meta.progressToken`.
  - MCP Resources & RFC 6570 URI Templates (`mexico://portales`, `mexico://portal/{portal}`, `mexico://conjunto/{portal}/{id}`) reusing SSRF-safe caching and sanitization (`internal/tools/ckan_resources.go`).
  - Guided Spanish MCP Prompts (`explorar_tema_datos_abiertos`, `auditar_conjunto_datos`) and `CompletionProvider` autocompletion for `portal` and `formato`.
  - Low-cardinality panic recovery, Sentry spans, and structured logs for `resources/read`, `prompts/get`, and `completion/complete`.
- Stdlib ref-counted in-flight request coalescing (`fetchCoalesced` / singleflight) and tuned HTTP connection pools (`MaxIdleConnsPerHost: 16`, `MaxConnsPerHost: 32`) in `internal/client/http.go` to prevent cache stampedes on 1-vCPU deployments.
- Opt-in local dev JSONL trace logging (`--query-log-file` / `MCP_QUERY_LOG_FILE` and `--upstream-log-file` / `MCP_UPSTREAM_LOG_FILE`, enabled by default in `make dev` under gitignored `logs/mcp-queries.jsonl` and `logs/upstream-api.jsonl`) with shared `request_id` correlation across all MCP methods and upstream API/preview requests (including retries and cache hits, excluding `/readyz` probes).
- Federated multi-portal CKAN v3 + DKAN (v1 & v2) catalog (`internal/tools/portals.go`, `internal/tools/dkan.go`) expanding active coverage from 15 to 18 verified Mexican open-data portals by adding `puebla` (`https://datosabiertos.puebla.gob.mx`, DKAN 2), `puebla_capital` (`https://datos.pueblacapital.gob.mx`, DKAN 2), and `zapopan` (`https://datos.zapopan.gob.mx`, DKAN 1). `catalogodatos.nl.gob.mx` was already integrated as `nl`; `https://datos.guadalajara.gob.mx/` is documented as excluded due to redirecting to login and returning `404` on all CKAN/DKAN/DCAT endpoints.
- Added HTML tag stripping (`stripHTMLTags`) and Drupal Spanish date normalization (`shortDate`) in `internal/tools/sanitize.go`.
- Added `plataforma` discriminator (`ckan`, `dkan2`, `dkan1`) to `CKANPortal`, `listar_portales` output, and platform-aware health check endpoints.
- New `listar_portales` MCP tool (`openWorldHint: false`) supporting `toon`, `json`, and `markdown`.
- Optional `portal` parameter (with dynamic JSON Schema `enum`) on `buscar_conjuntos_datos`, `obtener_conjunto_datos`, and `previsualizar_recurso`.
- New CLI flags `--portals` (env `MCP_PORTALS`) and `--federated-timeout` (default `8s`) with fail-fast validation.
- Streamable HTTP `Origin`/CSRF protection via `http.CrossOriginProtection` rejecting disallowed `Origin` headers and cross-site `Sec-Fetch-Site` requests with `403 Forbidden`.
- Explicit MCP `ServerCapabilities` (removing deprecated `logging` per SEP-2577 and misleading `tools.listChanged: true`), enriched `Implementation` metadata, and `SetCacheable` hints for discovery caching (`5m`).
- `Title` and `ToolAnnotations` (`readOnlyHint`, `idempotentHint`, `destructiveHint: false`, `openWorldHint: true`) on all MCP tools.
- Multi-source `ReadinessChecks` support in `internal/server.Config`.
- Strict `make precommit` target (plus `make lint` and `make vuln`) enforcing git staging hygiene (`.env*`, `logs/`), `go mod verify`, `go mod tidy -diff`, `gofmt`, `go vet`, `staticcheck`, optional `golangci-lint`, `python3 -B -m py_compile scripts/smoke.py`, mandatory `govulncheck` vulnerability scanning, `go test -race -covermode=atomic ./...`, and `make smoke`.
- Optional `ResourceCachePolicyProvider` interface in `internal/server/server.go` so each `ToolProvider` owns its own MCP resource cache TTL policy without hardcoded URI prefixes in the transport layer.
- Multi-provider completion merging/deduplication in `server.handleCompletion` and `req.Params.Ref` scoping inside `DataMXProvider.Complete`.
- 12-Factor CLI improvements: `--version`, `PORT` env fallback, and `--log-format=text|json`.
- Developer experience targets: `make help`, configurable `make dev` (with copy-paste `curl` commands), `make dev-mock` (offline mock CKAN dev server), `make smoke` (`scripts/smoke.py`), `make check`, and `make dev-inspect`.
- Native `--healthcheck` flag and `Dockerfile` `HEALTHCHECK` compatible with `distroless/static`.
- 12-Factor environment variable fallbacks: `MCP_TRANSPORT`, `MCP_HOST`, `MCP_FORMAT`, `MCP_LOG_LEVEL`, and `MCP_LOG_FORMAT`.
- `MCP-Protocol-Version: 2026-07-28` automated tests and smoke checks covering sessionless `server/discover`, `Cacheable` hints (`ttlMs: 300000`, `cacheScope: "public"`), and direct `tools/call`.
- `Cross-Origin-Resource-Policy: same-origin` and `Permissions-Policy` HTTP security headers, plus `BaseContext` on `http.Server`.
- CI `go mod tidy` cleanliness check and optional `govulncheck` + `-covermode=atomic` in `make check`.
- Multi-arch `Dockerfile` build args (`TARGETOS`/`TARGETARCH`) and standard OCI image labels.
- International open-source governance and CI/CD: `.github/workflows/ci.yml`, `.github/dependabot.yml`, `.golangci.yml`, `SECURITY.md`, `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, and `CHANGELOG.md`.

### Changed
- Modularized `internal/tools/` (`mcp_helpers.go`, `sanitize.go`, `ckan_models.go`, `ckan_render.go`, `ckan_provider.go`, `ckan_preview.go`, `ckan_resources.go`, `ckan_test.go`), renamed `internal/server/observability.go` to `middleware.go`, extracted `cmd/mcp-mexico/config.go` from `main.go`, and wired `ReadinessChecks: {"ckan": ckanProvider.CheckHealth}`.
- Updated `.dockerignore` (`logs/`, `*.out`, `*.test`, `.env*`), `Dockerfile` OCI description label, and CI (`go mod tidy -diff` + Python syntax check).
- `buscar_conjuntos_datos` now searches all 18 enabled CKAN v3 and DKAN portals in parallel by default (`defaultFederatedConcurrency: 16`, bounded best-effort fan-out, round-robin interleaving, `conteo_por_portal`, and sanitized `errores_portales`), keeping exact pagination when `portal` is specified.
- `obtener_conjunto_datos` and `previsualizar_recurso` automatically resolve datasets/resources across all enabled portals in parallel (canceling remaining requests on first match) when `portal` is omitted.
- Partial federated search failures log via `slog.Warn` instead of emitting Sentry events, preserving Sentry quota; single-portal and total-outage failures still capture upstream errors.
- Reordered HTTP `/mcp` middleware so `rateLimit` and `Origin`/CSRF validation execute before Sentry tracing to protect Tracing quota.
- Exported `client.RedactURL` and redacted query strings across HTTP errors, logs, Sentry `Message`/`Exception`, and dropped `OPTIONS`/`403`/`413`/`429` Sentry transactions.
- Escaped TOON table headers with `QuoteTOON` to preserve syntax integrity on untrusted external CSV/JSON headers.
- Enforced `MaxLength` on `recurso_id` (`128`) and `orden` (`200`, schema and runtime), plus `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'` and `Access-Control-Expose-Headers`.
- Clamped `stdio` `MaxLineLength` against `math.MaxInt` and guarded `statusRecorder.WriteHeader` against duplicate calls.

### Fixed
- Bumped minimum Go patch directive in `go.mod` to `1.27.5` after `make precommit` / `govulncheck` flagged standard library CVEs `GO-2026-7052`, `GO-2026-7051`, `GO-2026-7049`, and `GO-2026-7038` in `go1.27.4`.
- Fixed `client.FetchPrefix` returning `nil` error when the HTTP transport wrapped `context.Canceled` while the caller context was still active, and renamed `maxPreviewRedirects` to `maxRedirects`.
- Unified SSRF `DialContext` IP validation across both the main CKAN JSON client and preview downloads (with scoped `AllowedLoopbackHosts` strictly for explicit loopback `--datamx-url` mocks).
- Added `statusRecorder.Write` tracking and SSE-safe `panicRecoveryMiddleware` so panics after committed response headers do not emit duplicate `WriteHeader` calls or corrupt SSE streams.
- Restricted `originAndCORSMiddleware` `OPTIONS` `204` short-circuiting to actual CORS preflight requests carrying an `Origin` header.
- Expanded `isInvisibleOrBidi` Unicode stripping (`U+00AD`, `U+180E`, `U+2060–U+2064`, `U+FE00–U+FE0F`, `U+FFF9–U+FFFB`, `U+E0100–U+E01EF`) and sanitized portal `BaseURL` entries in `NewCKANProvider`.
- Fixed `staticcheck` `SA1019` failure in `internal/server/server_test.go` by verifying omitted `logging` capability via serialized JSON instead of the deprecated Go struct field, and removed `http.DefaultClient` / `http.Get` calls from tests.
- Fixed `--cache-max-bytes=0` failing to disable caching by adding `client.Options.CacheDisabled`.
- Stopped retrying `client.ErrUnsafeURL` redirect rejections in the main HTTP client.
- Updated `resolvePublicIPs` to validate all resolved IPs and try them sequentially in `DialContext` to avoid dual-stack IPv6 failures on IPv4-only containers.

### Removed
- Removed stale `REPORTE-PRUEBAS.md` from repository root.
