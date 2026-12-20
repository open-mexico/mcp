# AGENTS.md

Open-source instructions for AI coding agents working on **`mcp-mexico`**. Keep changes idiomatic, minimal, auditable, and aligned with the conventions below.

## Project Overview & Tech Stack

- **Purpose:** Go MCP (Model Context Protocol) server exposing Mexican open-data REST APIs (starting with [`https://datamx.io`](https://datamx.io) CKAN v3) to LLMs and AI agents.
- **Module:** `github.com/open-mexico/mcp-mexico`
- **Language:** Go `1.27` (MIT license)
- **Direct Dependencies (zero frameworks):**
  - `github.com/modelcontextprotocol/go-sdk v1.9.1`
  - `github.com/google/jsonschema-go v0.4.3`
- **Transports:** Dual mode — `stdio` (default, local clients, with EOF in-flight response draining) and stateless Streamable HTTP (`/mcp`, `GET /healthz`, `GET /readyz`, plus opt-in `/metrics` and `/debug/pprof/`).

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

# Build multi-stage container image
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
cmd/mcp-mexico/          CLI flag parsing (main.go), slog->stderr, signal handling, wiring, tests
internal/server/         MCP server setup, ToolProvider, draining stdio (stdio.go), HTTP hardening/metrics/CORS/rate-limit (observability.go)
internal/client/         Reusable HTTP GET client (retries, timeouts, 10 MiB cap, SSRF-safe FetchPrefix), LRU+TTL cache, cache telemetry (telemetry.go)
internal/format/         Zero-dependency output formatters: toon (default), json, markdown
internal/tools/          Open-data providers (datamx.go, datamx_preview.go)
```

- **`cmd/mcp-mexico/main.go`**: Parses CLI flags (`--transport`, `--host`, `--port`, `--format`, `--datamx-url` / `DATAMX_BASE_URL`, `--http-timeout`, `--http-retries`, `--cache-ttl`, `--cache-max-entries`, `--cors-allowed-origins`, `--rate-limit`, `--max-request-body-bytes`, `--enable-metrics`, `--enable-pprof`, `--log-level`), configures `slog` to `os.Stderr`, handles `SIGINT`/`SIGTERM`, and wires `server.ToolProvider` implementations via testable `run()`.
- **`internal/server/`**:
  - `server.go`: Exposes `ToolProvider`, `HTTPHandler`, `RunHTTP` (`ReadHeaderTimeout: 10s`, `WriteTimeout`, `IdleTimeout: 60s`, `MaxHeaderBytes: 64 KiB`, `MaxRequestBodyBytes`), `/healthz` (liveness), `/readyz` (readiness via `Config.ReadinessCheck`), `Instructions` in `mcp.ServerOptions`, and receiving middleware propagating HTTP request cancellation across all protocol versions plus per-call structured logging/metrics.
  - `stdio.go`: Implements `drainingIOTransport`/`drainingIOConn` around `mcp.IOTransport` so immediate `stdin` EOF waits for in-flight JSON-RPC call responses to flush before closing.
  - `observability.go`: Zero-dependency Prometheus text `Metrics`, bounded per-IP token-bucket `ipRateLimiter`, optional `corsMiddleware`, and `statusRecorder` (preserving `http.Flusher` / `Unwrap` for SSE).
- **`internal/client/`**: Generic HTTP client (`http.go`) with sentinel errors (`ErrBodyTooLarge`, `ErrInvalidJSON`, `ErrTimeout`, `ErrUnsafeURL`), conditional caching (`GetJSONConditional`), `CheckEndpoint`, SSRF-protected `FetchPrefix`, thread-safe O(1) LRU+TTL cache (`cache.go`), and request-scoped `CacheTelemetry` (`telemetry.go`). No CKAN/INEGI/Banxico knowledge belongs here.
- **`internal/format/`**: Source-agnostic helpers (`format.go`, `toon.go` with `WriteOptionalField`/`WriteBool`, `markdown.go`). **Never** import `internal/tools` or external libraries.
- **`internal/tools/`**: Decoupled data-source providers (`datamx.go`, `datamx_preview.go`). Each provider implements `server.ToolProvider` and reuses `*client.Client` and `internal/format`.

## Core Engineering Rules & Code Idioms

### 1. Strict `stdout` / `stderr` Separation
- In `stdio` mode, `os.Stdout` is exclusively reserved for MCP JSON-RPC frames.
- Configure `log/slog` with `os.Stderr` only. Never call `fmt.Print*` or `log.Print*` targeting `stdout` anywhere in the codebase.

### 2. Stateless Streamable HTTP & Cancellation
- Mount `/mcp` with `Stateless: true` and `PropagateRequestCancellation: true`.
- Because `go-sdk v1.9.1` wraps `req.Context()` with `jsonrpc2.notDone` for protocol versions `< 2026-07-28`, `server.go` stores the HTTP `req.Context()` under `httpReqCtxKey{}` and links it in `AddReceivingMiddleware` via `context.AfterFunc` so client disconnects always cancel upstream calls and abort retries.
- Any `http.ResponseWriter` wrapper around `/mcp` must implement `http.Flusher` and `Unwrap() http.ResponseWriter`.
- Keep auth out of scope (delegated to reverse proxy); CORS, rate limiting, `/metrics`, and `pprof` remain opt-in via CLI flags.

### 3. MCP Go SDK (`v1.9.1`) & Schema Idioms
- Use `registerTool[In]` (built on low-level `s.AddTool`) with `DisallowUnknownFields()` and explicit JSON Schemas so `tools/list` advertises complete constraints (`enum`, `default`, `minimum`, `maximum`, `maxLength`, `additionalProperties: false`) while all validation errors return Spanish `&mcp.CallToolResult{IsError: true}` instead of English protocol errors.
- Use pointer fields (`*int`) for optional numeric arguments where `0` is invalid (e.g., `limite`, `max_recursos`) and normalize their schema to `"type": "integer"` (dropping `jsonschema-go`'s default `["null", "integer"]`).
- Return domain, validation, and upstream API errors as `&mcp.CallToolResult{IsError: true, ...}` in Spanish without leaking internal URLs or raw Go error strings — log technical details to `stderr` via `slog`.

### 4. Multi-Format Output Contract
- Every MCP tool **must** accept an optional `formato` field (`toon` | `json` | `markdown`), defaulting to the provider's configured `--format` (`toon` globally).
- Reuse `internal/format`: `format.Parse`, `format.ValidValues`, `format.TOONWriter`, `format.MarshalJSON`, and `format.WriteMarkdownTable`.
- Note: `QuoteTOON` intentionally quotes numeric-looking strings (e.g., `"3"`) to keep string cells unambiguous.

### 5. HTTP Resilience, Caching, SSRF & Strict Input Validation
- Always fetch upstream APIs through `*client.Client` (`GetJSONConditional` / `FetchPrefix`). Do not use `http.DefaultClient` or `http.Get`.
- Keep the `10 MiB` body cap intact. Never retry `ErrBodyTooLarge`, timeouts (`ErrTimeout` / `context.DeadlineExceeded`), cancellations, or non-429 `4xx` responses. Retry only transient network errors, HTTP `429` (honoring `Retry-After` with a 1s floor for HTTP-dates), and HTTP `5xx`.
- Cache only validated, logically successful responses (e.g., `shouldCache: func() bool { return resp.Success }` for CKAN).
- Reject invalid filter/sort parameters explicitly (`orgSlugRegex`, `tagFilterRegex`, `allowedSortFields`, `validateQuery`) rather than silently rewriting user input.
- Direct resource downloads (like `previsualizar_recurso` fallback) must use `FetchPrefix`, which enforces `http`/`https`, caps redirects (max 3), validates resolved IPs in `DialContext` to block private/loopback/link-local/CGNAT/metadata hosts, and bounds bytes read (`256 KiB`).
- Keep `snippet()` and truncation helpers rune-safe for UTF-8.

### 6. Language Convention
- **English:** Go code, identifiers, comments, error logs (`slog`), commit messages, and `AGENTS.md`.
- **Spanish:** MCP tool names, `Instructions`, JSON Schema descriptions, LLM-facing tool outputs/errors, and `README.md`.

## Testing Standards

- Prefer table-driven tests and always verify with `go test -race -v ./...`.
- Mock all upstream HTTP APIs with `net/http/httptest`; never hit live government endpoints during `go test`.
- Use `AllowPrivatePreviewHosts: true` only inside unit tests hitting `httptest.NewServer` (keep a dedicated test confirming the default client blocks `127.0.0.1` and `169.254.169.254`).
- Use injectable clocks (`now func() time.Time`) for TTL/HTTP-date tests instead of `time.Sleep`.
- Test server wiring end-to-end with `mcp.NewInMemoryTransports()`, `RunIO` immediate-EOF draining, HTTP client disconnect cancellation, and `mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", DisableStandaloneSSE: true}`.

## Behavioral Boundaries

### Always
- Run `go vet ./...` and `go test -race ./...` after code changes.
- Route all application logs strictly to `os.Stderr`.
- Support `toon`, `json`, and `markdown` outputs in every new tool.
- Write tests for every new provider, tool, or bug fix.
- Update `README.md` (and this file when architecture or flags change) in the same change.

### Ask First
- Adding any new external dependency to `go.mod`.
- Renaming existing MCP tools or making breaking changes to input schemas.
- Changing HTTP transport behavior (e.g., stateful sessions, authentication middleware).
- Changing `Dockerfile` base images (`golang:1.27-alpine`, `gcr.io/distroless/static-debian12:nonroot`).

### Never
- Write anything to `os.Stdout` outside the stdio MCP transport.
- Call `http.DefaultClient`, `http.Get`, or bypass `*client.Client` caching/SSRF/body-size limits.
- Introduce live internet calls in automated test suites.
- Commit secrets, API tokens, or `.env` files.
- Edit `go.sum` by hand (always use `go get` / `go mod tidy`).
