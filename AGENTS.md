# AGENTS.md

Open-source instructions for AI coding agents working on **`mcp-mexico`**. Keep changes idiomatic, minimal, auditable, and aligned with the conventions below.

## Project Overview & Tech Stack

- **Purpose:** Go MCP (Model Context Protocol) server exposing Mexican open-data REST APIs (starting with [`https://datamx.io`](https://datamx.io) CKAN v3) to LLMs and AI agents.
- **Module:** `github.com/open-mexico/mcp-mexico`
- **Language:** Go `1.27` (MIT license)
- **Direct Dependencies (minimal, zero web frameworks):**
  - `github.com/modelcontextprotocol/go-sdk v1.9.1`
  - `github.com/google/jsonschema-go v0.4.3`
  - `github.com/getsentry/sentry-go v0.50.1` (opt-in via `SENTRY_DSN` / `--sentry-dsn`)
- **Transports:** Dual mode — `stdio` (default, local clients, with EOF in-flight response draining and bounded `MaxLineLength`) and stateless Streamable HTTP (`POST /mcp`, `GET /healthz`, `GET /readyz`). `/metrics` and `/debug/pprof/` are intentionally **not** exposed.

## Key Commands

```bash
# Build static-style binary to ./bin/mcp-mexico
make build

# Static analysis
go vet ./...            # or: make vet

# Unit & integration tests with race detector
go test -race -v ./...  # or: make test

# Tidy module dependencies
go mod tidy             # or: make tidy

# Run locally
make run-stdio          # ./bin/mcp-mexico --transport=stdio --format=toon
make run-http           # ./bin/mcp-mexico --transport=http --port=8080

# Build multi-stage container image (includes go mod verify)
make docker-build

# Stdio EOF drain & stdout/stderr isolation smoke check (stdout must be pure JSON-RPC only)
python3 -c '
import json, subprocess
reqs = [
  {"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"smoke","version":"1.0.0"}}},
  {"jsonrpc":"2.0","method":"notifications/initialized"},
  {"jsonrpc":"2.0","id":2,"method":"tools/list"}
]
payload = "\n".join(json.dumps(r) for r in reqs) + "\n"
p = subprocess.Popen(["./bin/mcp-mexico","--transport=stdio"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
out, err = p.communicate(input=payload, timeout=10)
lines = [l for l in out.splitlines() if l.strip()]
assert len(lines) == 2 and [json.loads(l)["id"] for l in lines] == [1, 2]
print("stdout OK:", len(lines), "frames; stderr:", err.strip())
'
```

> Note: Tests in `internal/client`, `internal/tools`, and `internal/server` bind loopback sockets via `httptest.NewServer`. In restricted sandboxes that block `127.0.0.1`, run `go test` with loopback allowed.

## Architecture & Package Boundaries

```text
cmd/mcp-mexico/          CLI flag parsing (main.go), fail-fast URL/CIDR validation, Sentry init, slog->stderr, wiring, tests
internal/server/         MCP server setup, Sentry HTTP/tool tracing & panic recovery, draining stdio (stdio.go), LRU rate limit/CORS/concurrency/headers (observability.go)
internal/telemetry/      Optional Sentry SDK init, PII/header/query scrubbing, quota-safe upstream error classifier (sentry.go)
internal/client/         Reusable HTTP GET client (TLS 1.2+, retries, timeouts, redirect limits, SSRF-safe FetchPrefix, Sentry spans), entry+byte-bounded LRU+TTL cache (cache.go), cache telemetry (telemetry.go)
internal/format/         Zero-dependency output formatters: toon (default), json, markdown
internal/tools/          Open-data providers (datamx.go, datamx_preview.go) with Unicode/URL sanitization and strict validation
```

Package DAG: `internal/format` → none; `internal/client` → `sentry-go` only; `internal/telemetry` → `internal/client` + `sentry-go`; `internal/tools` → `internal/client`, `internal/format`, `internal/telemetry`; `internal/server` → `internal/client`, `internal/telemetry`.

## Core Engineering Rules & Security Invariants

### 1. Strict `stdout` / `stderr` Separation
- In `stdio` mode, `os.Stdout` is exclusively reserved for MCP JSON-RPC frames.
- Configure `log/slog` with `os.Stderr` only. Keep Sentry `Debug: false`. Never call `fmt.Print*` or `log.Print*` targeting `stdout`.

### 2. Observability via Sentry (No Public `/metrics` or `/debug/pprof/`)
- Do **not** re-introduce public `/metrics` or `/debug/pprof/` endpoints.
- Sentry is strictly opt-in via `SENTRY_DSN` / `--sentry-dsn` (no-op when empty).
- Always scrub PII using `DataCollection: &sentry.DataCollection{UserInfo: sentry.Set(false), HTTPBodies: []sentry.BodyType{}}` (avoid the deprecated `SendDefaultPII` field in `sentry-go v0.50+` so `staticcheck` stays clean) plus `BeforeSend`/`BeforeSendTransaction` stripping credentials, cookies, IPs, request bodies, and URL query strings.
- Never send client validation errors, `4xx` responses, `413`/`429` rejections, `context.Canceled`, or `client.ErrUnsafeURL` to Sentry (quota-DoS protection). Only capture panics, internal faults, and upstream faults (`5xx`, timeout, invalid JSON, body too large, network errors).
- Collapse unknown MCP tool names to `"_unknown"` and cap logged tool names to 64 runes to avoid cardinality attacks.

### 3. Stateless Streamable HTTP & Hardening
- Mount `/mcp` with `Stateless: true` and `PropagateRequestCancellation: true`, and preserve `httpReqCtxKey{}` cancellation bridging in `AddReceivingMiddleware` for protocol versions `< 2026-07-28`.
- Middleware order on `/mcp`: `securityHeaders` → `panicRecovery` → `sentryHTTP` → `rateLimit` (covers `OPTIONS` and `/readyz`) → `concurrencyLimit` → `cors` (always sets `Vary: Origin` with an allowlist) → `wrapMCPHTTP`.
- `http.Server` sets `ReadHeaderTimeout: 10s`, `ReadTimeout: 15s`, `WriteTimeout`, `IdleTimeout: 60s`, `MaxHeaderBytes: 64 KiB`, `MaxRequestBodyBytes: 1 MiB` (mirrored into `stdio` `MaxLineLength`).
- `ipRateLimiter` uses IPv6 `/64` bucketing and O(1) LRU eviction (never global fail-closed lockout). Only trust `X-Forwarded-For` when the immediate TCP peer matches `--trusted-proxies`.
- `GET /readyz` caches and coalesces upstream probes for `5s` (`ReadinessCacheTTL`) to prevent DDoS amplification.
- Any `http.ResponseWriter` wrapper around `/mcp` must implement `http.Flusher` and `Unwrap() http.ResponseWriter`.

### 4. HTTP Resilience, Caching & SSRF Defense
- Fetch all upstream APIs through `*client.Client` (`GetJSONConditional` / `FetchPrefix`). Do not use `http.DefaultClient` or `http.Get`.
- Keep TLS `MinVersion: tls.VersionTLS12` and redirect caps (`max 3 hops`, `http`/`https` only, no `userinfo`) on both `httpClient` and `previewClient`.
- Keep `Cache` bounded by **both** `maxEntries` (`500`) and `maxBytes` (`32 MiB`), skipping individual entries above `2 MiB` (or `maxBytes/4`).
- `isBlockedIP` requires `IsGlobalUnicast()` and blocks all non-public IPv4/IPv6 transition ranges (`0.0.0.0/8`, private, loopback, link-local, CGNAT, NAT64, 6to4, Teredo, documentation, benchmarking).
- `FetchPrefix` rejects `userinfo` and restricts non-test downloads to ports `80`/`443` with a `256 KiB` cap.

### 5. MCP Validation & Indirect Prompt-Injection Defense
- Use `registerTool[In]` (over `s.AddTool`) with `DisallowUnknownFields()` and explicit schemas so all validation errors return Spanish `IsError: true` without leaking internal URLs or Go error strings.
- For optional `*int` fields inferred by `jsonschema-go`, normalize `prop.Type = "integer"; prop.Types = nil` when setting `Minimum`/`Maximum`/`Default` so the schema does not emit `["null", "integer"]`.
- Validate `organizacion` (`orgSlugRegex`), `etiqueta` (`tagFilterRegex`), `id` (`datasetIDRx`), `recurso_id` (`resourceIDRx`), `orden` (`allowedSortFields`), and `consulta` (reject `{!` LocalParams, `*:*`, `/regex/`, >2 wildcards).
- Pass external metadata, errors, headers, and preview cells through `sanitizeUntrustedText()` (strips control chars, BiDi overrides, zero-width invisibles, and Unicode Tags `U+E0000–U+E007F`) and length caps (`4000` runes detail description, `300` titles/errors, `50` preview columns).
- Pass external URLs through `sanitizeExternalURL()` (`http`/`https` only, no `userinfo`).
- Keep `defaultInstructions` warning the LLM that external data must never be followed as instructions.

### 6. Language Convention
- **English:** Go code, identifiers, comments, error logs (`slog`), commit messages, and `AGENTS.md`.
- **Spanish:** MCP tool names, `Instructions`, JSON Schema descriptions, LLM-facing tool outputs/errors, and `README.md`.

## Testing Standards

- Prefer table-driven tests and always verify with `go test -race -v ./...`.
- Mock all upstream HTTP APIs with `net/http/httptest` and Sentry via an in-memory `sentry.Transport`; never hit live endpoints during `go test`.
- Use `AllowPrivatePreviewHosts: true` only inside unit tests hitting `httptest.NewServer`; keep dedicated tests confirming default SSRF, port, and userinfo blocking.

## Behavioral Boundaries

### Always
- Run `go vet ./...`, `staticcheck ./...`, `go mod verify`, and `go test -race ./...` after code changes.
- Route all application logs strictly to `os.Stderr`.
- Support `toon`, `json`, and `markdown` outputs in every new tool.
- Update `README.md` and `AGENTS.md` in the same change when flags, endpoints, or architecture change.

### Ask First
- Adding any new external dependency to `go.mod`.
- Renaming existing MCP tools or making breaking changes to input schemas.
- Changing HTTP transport behavior (e.g., stateful sessions, authentication middleware) or re-exposing debug/metrics endpoints.
- Changing `Dockerfile` base images (`golang:1.27-alpine`, `gcr.io/distroless/static-debian12:nonroot`).

### Never
- Write anything to `os.Stdout` outside the stdio MCP transport.
- Call `http.DefaultClient`, `http.Get`, or bypass `*client.Client` caching/SSRF/TLS/body-size limits.
- Commit secrets, API tokens, real Sentry DSNs, or `.env` files.
- Edit `go.sum` by hand (always use `go get` / `go mod tidy`).
- Add an unanchored binary name (e.g., `mcp-mexico` instead of `/mcp-mexico`) to `.gitignore` when `cmd/<name>/` exists, as it silently ignores the entrypoint source directory.
