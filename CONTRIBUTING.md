# Contributing to `mcp-mexico`

Thank you for contributing to **`mcp-mexico`**! We aim to keep this repository idiomatic, minimal, auditable, and easy to run locally.

## Prerequisites

- **Go 1.27+**
- **Python 3** (stdlib only, for `make smoke`)
- Optional: `staticcheck`, `govulncheck`, `docker`, and Node.js/`npx` (for MCP Inspector)

## Local Development Workflow

```bash
# List all commands and configurable dev variables
make help

# Start local HTTP dev server (127.0.0.1:8080, race detector, debug logs, MCP Inspector CORS, curl hints)
make dev

# Start offline dev server backed by a local mock CKAN API
make dev-mock

# Run deterministic offline smoke test (stdio + http + 2025-11-25 + 2026-07-28 + --healthcheck + Origin 403)
make smoke

# Run full quality gate (gofmt, go vet, go mod verify, staticcheck/golangci-lint/govulncheck if present, go test -race -covermode=atomic)
make check

# Run strict pre-commit gate (staging hygiene, go mod tidy -diff, lint, mandatory govulncheck, go test -race, smoke)
make precommit

# Individual lint and dependency vulnerability audit targets
make lint
make vuln

# Build binary to ./bin/mcp-mexico
make build

# Optional: inspect tools interactively with MCP Inspector (requires npx)
make dev-inspect
```

## Conventions

- **Language:** Write Go code, identifiers, comments, logs (`slog`), commit messages, and engineering docs in **English**. Write MCP tool names, `Instructions`, JSON Schema descriptions, LLM-facing outputs/errors, and `README.md` in **Spanish**.
- **Minimal dependencies:** Do not add external dependencies to `go.mod` without discussing first.
- **Tests:** Prefer table-driven tests and mock upstream APIs with `net/http/httptest`. Never hit live endpoints during `go test`.
- **Security invariants:** Read [AGENTS.md](AGENTS.md) and [SECURITY.md](SECURITY.md) before modifying HTTP clients, caching, telemetry, or MCP tool handlers.

## Adding a New Open-Data Provider

1. Create a provider file under `internal/tools/` (e.g., `internal/tools/inegi.go`).
2. Implement `server.ToolProvider` (`Register(s *mcp.Server) error`).
3. Reuse `*client.Client` (`GetJSONConditional` / `FetchPrefix`), `internal/format` (`toon`, `json`, `markdown`), `internal/telemetry.CaptureUpstreamError`, and `readOnlyOpenWorldAnnotations`.
4. Register the provider and readiness check in `cmd/mcp-mexico/main.go`.
5. Update `README.md` and `AGENTS.md` in the same pull request.

## Pull Requests

1. Keep changes focused and atomic (conventional commits preferred: `feat:`, `fix:`, `security:`, `docs:`, `chore:`).
2. Ensure `make precommit` passes (or `make check` and `make smoke` in offline environments).
3. Update `CHANGELOG.md` under `[Unreleased]` for user-visible changes.
