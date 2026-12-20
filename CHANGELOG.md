# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- Streamable HTTP `Origin`/CSRF protection via `http.CrossOriginProtection` rejecting disallowed `Origin` headers and cross-site `Sec-Fetch-Site` requests with `403 Forbidden`.
- Explicit MCP `ServerCapabilities` (removing deprecated `logging` per SEP-2577 and misleading `tools.listChanged: true`), enriched `Implementation` metadata, and `SetCacheable` hints for discovery caching (`5m`).
- `Title` and `ToolAnnotations` (`readOnlyHint`, `idempotentHint`, `destructiveHint: false`, `openWorldHint: true`) on all MCP tools.
- Multi-source `ReadinessChecks` support in `internal/server.Config`.
- 12-Factor CLI improvements: `--version`, `PORT` env fallback, and `--log-format=text|json`.
- Developer experience targets: `make dev`, `make smoke` (`scripts/smoke.py`), `make check`, and `make dev-inspect`.
- Multi-arch `Dockerfile` build args (`TARGETOS`/`TARGETARCH`) and standard OCI image labels.
- International open-source governance and CI/CD: `.github/workflows/ci.yml`, `.github/dependabot.yml`, `.golangci.yml`, `SECURITY.md`, `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, and `CHANGELOG.md`.

### Changed
- Reordered HTTP `/mcp` middleware so `rateLimit` and `Origin`/CSRF validation execute before Sentry tracing to protect Tracing quota.
- Exported `client.RedactURL` and redacted query strings across HTTP errors, logs, Sentry `Message`/`Exception`, and dropped `OPTIONS`/`403`/`413`/`429` Sentry transactions.
- Escaped TOON table headers with `QuoteTOON` to preserve syntax integrity on untrusted external CSV/JSON headers.
- Enforced `MaxLength` on `recurso_id` (`128`) and `orden` (`200`, schema and runtime), plus `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'` and `Access-Control-Expose-Headers`.
- Clamped `stdio` `MaxLineLength` against `math.MaxInt` and guarded `statusRecorder.WriteHeader` against duplicate calls.

### Fixed
- Fixed `--cache-max-bytes=0` failing to disable caching by adding `client.Options.CacheDisabled`.
- Stopped retrying `client.ErrUnsafeURL` redirect rejections in the main HTTP client.
- Updated `resolvePublicIPs` to validate all resolved IPs and try them sequentially in `DialContext` to avoid dual-stack IPv6 failures on IPv4-only containers.

### Removed
- Removed stale `REPORTE-PRUEBAS.md` from repository root.
