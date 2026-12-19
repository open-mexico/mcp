# AGENTS.md

Open-source instructions for AI coding agents working on **`mcp-mexico`**. Keep changes idiomatic, minimal, auditable, and aligned with the conventions below.

## Project Overview & Tech Stack

- **Purpose:** Go MCP (Model Context Protocol) server exposing Mexican open-data REST APIs (starting with [`https://datamx.io`](https://datamx.io) CKAN v3) to LLMs and AI agents.
- **Module:** `github.com/open-mexico/mcp-mexico`
- **Language:** Go `1.27` (MIT license)
- **Direct Dependencies (zero frameworks):**
  - `github.com/modelcontextprotocol/go-sdk v1.9.1`
  - `github.com/google/jsonschema-go v0.4.3`
- **Transports:** Dual mode — `stdio` (default, local clients) and stateless Streamable HTTP (`/mcp` + `GET /healthz`, VPS/serverless).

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

# Stdio stdout/stderr isolation smoke check (stdout must be pure JSON-RPC only)
python3 -c '
import json, subprocess
req = json.dumps({"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"smoke","version":"1.0.0"}}}) + "\n"
p = subprocess.Popen(["./bin/mcp-mexico","--transport=stdio"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
p.stdin.write(req); p.stdin.flush()
line = p.stdout.readline(); p.stdin.close(); p.wait(timeout=5)
assert json.loads(line)["id"] == 1
print("stdout OK:", line.strip()); print("stderr:", p.stderr.read().strip())
'
```

> Note: Tests in `internal/client`, `internal/tools`, and `internal/server` bind loopback sockets via `httptest.NewServer`. In restricted sandboxes that block `127.0.0.1`, run `go test` with loopback allowed.

## Architecture & Package Boundaries

```text
cmd/mcp-mexico/main.go   CLI flag parsing, slog->stderr, signal handling, wiring
internal/server/         MCP server setup, ToolProvider interface, stdio & HTTP transports
internal/client/         Reusable HTTP GET client (retries, timeout, 10 MiB cap) & LRU+TTL cache
internal/format/         Zero-dependency output formatters: toon (default), json, markdown
internal/tools/          One file per open-data source (currently datamx.go)
```

- **`cmd/mcp-mexico/main.go`**: Parses CLI flags (`--transport`, `--host`, `--port`, `--format`, `--datamx-url` / `DATAMX_BASE_URL`, `--http-timeout`, `--http-retries`, `--cache-ttl`, `--cache-max-entries`, `--log-level`), configures `slog` to `os.Stderr`, handles `SIGINT`/`SIGTERM`, and wires `server.ToolProvider` implementations.
- **`internal/server/server.go`**: Exposes `ToolProvider` (`Register(s *mcp.Server) error`), `RunStdio`, and `RunHTTP` (`StreamableHTTPHandler` with `Stateless: true` on `/mcp`, `GET /healthz`, `ReadHeaderTimeout: 10s`, 10s graceful shutdown). Keep this package free of provider-specific logic.
- **`internal/client/`**: Generic HTTP client (`http.go`) and thread-safe O(1) LRU+TTL byte cache (`cache.go`). No CKAN/INEGI/Banxico knowledge belongs here.
- **`internal/format/`**: Source-agnostic helpers (`format.go`, `toon.go`, `markdown.go`). **Never** import `internal/tools` or external libraries.
- **`internal/tools/`**: Decoupled data-source providers (e.g., `datamx.go`; future `inegi.go`, `banxico.go`, `datosgob.go`). Each provider implements `server.ToolProvider` and reuses `*client.Client` and `internal/format`.

## Core Engineering Rules & Code Idioms

### 1. Strict `stdout` / `stderr` Separation
- In `stdio` mode, `os.Stdout` is exclusively reserved for MCP JSON-RPC frames.
- Configure `log/slog` with `os.Stderr` only. Never call `fmt.Print*` or `log.Print*` targeting `stdout` anywhere in the codebase.

### 2. Stateless Streamable HTTP
- Mount `/mcp` with `Stateless: true` so deployments scale horizontally and run on serverless platforms without sticky sessions. In stateless mode, `GET` and `DELETE` on `/mcp` return `405 Method Not Allowed`.
- Phase 1 intentionally delegates authentication and TLS to a reverse proxy; do not add auth middleware unless explicitly requested.

### 3. MCP Go SDK (`v1.9.1`) & Schema Idioms
- Use `json:"name,omitempty"` for optional fields and omit `omitempty` for required fields (`jsonschema-go` infers `required` from `omitempty`).
- `jsonschema-go` does not derive `enum` from struct tags; attach `enum` programmatically after calling `jsonschema.For[T]`.
- Use `any` as the handler's second return type so `mcp.AddTool` omits a fixed JSON output schema and allows `toon`, `json`, or `markdown` text responses.
- Return domain, validation, and upstream API errors as `&mcp.CallToolResult{IsError: true, ...}` in Spanish — reserve non-nil Go errors for unrecoverable transport failures.

```go
schema, err := jsonschema.For[MyInput](&jsonschema.ForOptions{})
if err != nil {
    return err
}
if prop, ok := schema.Properties["formato"]; ok {
    prop.Enum = format.ValidValues()
}
mcp.AddTool(s, &mcp.Tool{
    Name:        "mi_herramienta",
    Description: "Descripción clara en español para el LLM.",
    InputSchema: schema,
}, func(ctx context.Context, _ *mcp.CallToolRequest, args MyInput) (*mcp.CallToolResult, any, error) {
    outFmt, err := format.Parse(args.Formato, p.defaultFormat)
    if err != nil {
        return toolError(err.Error()), nil, nil
    }
    // ... fetch via p.httpClient.GetJSON, render via internal/format ...
    return textResult(rendered), nil, nil
})
```

### 4. Multi-Format Output Contract
- Every MCP tool **must** accept an optional `formato` field (`toon` | `json` | `markdown`), defaulting to the provider's configured `--format` (`toon` globally).
- Reuse `internal/format`: `format.Parse`, `format.ValidValues`, `format.TOONWriter`, `format.MarshalJSON`, and `format.WriteMarkdownTable`.
- Note: `QuoteTOON` intentionally quotes numeric-looking strings (e.g., `"3"`) to keep string cells unambiguous.

### 5. HTTP Resilience, Caching & Defensive Parsing
- Always fetch upstream APIs through `*client.Client` (`GetJSON`). Do not use `http.DefaultClient` or `http.Get`.
- Keep the `10 MiB` body cap intact. Retry only transient network errors, HTTP `429` (honoring `Retry-After`), and HTTP `5xx`; never retry other `4xx` responses.
- Validate/unmarshal JSON **before** storing responses in cache so corrupt payloads are never cached.
- Sanitize user-supplied filter values (e.g., strip quotes/newlines/whitespace in CKAN `fq` parameters) to prevent query injection.
- Parse inconsistent government API fields defensively (nullable structs like `organization: null`, flexible types like `flexSize` for int/float/string/null).

### 6. Language Convention
- **English:** Go code, identifiers, comments, error logs (`slog`), commit messages, and `AGENTS.md`.
- **Spanish:** MCP tool names, JSON Schema descriptions, LLM-facing tool outputs/errors, and `README.md`.

## Adding a New Open-Data Provider

1. Create `internal/tools/<source>.go` (e.g., `inegi.go`, `banxico.go`).
2. Define a provider struct holding `*client.Client`, base URL, default `format.Format`, and `*slog.Logger`.
3. Implement `Register(s *mcp.Server) error` using `mcp.AddTool`, Spanish descriptions, and `formato` enum (`format.ValidValues()`).
4. Wire the provider into `Providers: []server.ToolProvider{...}` in `cmd/mcp-mexico/main.go` (and add any needed CLI flag/env fallback).
5. Add unit tests in `internal/tools/<source>_test.go` using `httptest.NewServer` covering all 3 formats and error cases, and document the new tools/flags in `README.md`.

## Testing Standards

- Prefer table-driven tests and always verify with `go test -race -v ./...`.
- Mock all upstream HTTP APIs with `net/http/httptest`; never hit live government endpoints during `go test`.
- Use injectable clocks (`now func() time.Time`) for TTL/expiration tests instead of `time.Sleep`.
- Test server wiring end-to-end with `mcp.NewInMemoryTransports()` and HTTP transport with `mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", DisableStandaloneSSE: true}`.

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
- Call `http.DefaultClient`, `http.Get`, or bypass `*client.Client` caching/body-size limits.
- Introduce live internet calls in automated test suites.
- Commit secrets, API tokens, or `.env` files.
- Edit `go.sum` by hand (always use `go get` / `go mod tidy`).

## Git, Commits & PR Checklist

- **Commit format:** Conventional Commits — `feat(tools): add inegi indicator search`, `fix(client): honor Retry-After HTTP-date`, `test(server): cover healthz endpoint`, `docs: update README flags`.
- **Before finishing a change:**
  1. `go vet ./...` passes with zero warnings.
  2. `go test -race -v ./...` passes for all packages.
  3. `make build` succeeds cleanly.
  4. For CLI/transport changes, run the stdio isolation smoke check above.
