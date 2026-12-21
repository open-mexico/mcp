APP_NAME         := mcp-mexico
BIN_DIR          := bin
BIN_PATH         := $(BIN_DIR)/$(APP_NAME)
DIST_DIR         := dist
DIST_TARGETS     := darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64 windows/arm64
VERSION          ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS          := -s -w -X main.version=$(VERSION)
DOCKER_TAG       ?= $(APP_NAME):$(VERSION)
DEV_TRANSPORT    ?= http
DEV_HOST         ?= 127.0.0.1
PORT             ?= 8080
DEV_FORMAT       ?= toon
DEV_PORTALS      ?=
DEV_LOG_LEVEL    ?= debug
DEV_CACHE_TTL    ?= 30s
DEV_CORS_ORIGINS ?= http://localhost:6274,http://127.0.0.1:6274
DEV_LOGS_DIR     ?= logs
DEV_QUERY_LOG    ?= $(DEV_LOGS_DIR)/mcp-queries.jsonl
DEV_UPSTREAM_LOG ?= $(DEV_LOGS_DIR)/upstream-api.jsonl
GOPATH_BIN       := $(shell go env GOPATH)/bin
STATICCHECK_VER  ?= v0.8.2
GOVULNCHECK_VER  ?= v1.11.0

.PHONY: help build dist dev dev-mock dev-inspect run-stdio run-http smoke check lint vuln precommit install-hooks test vet tidy docker-build clean

help:
	@echo "mcp-mexico development & verification commands:"
	@echo "  make dev          Start local dev server with race detector, debug logs & JSONL trace files"
	@echo "                    Vars: DEV_TRANSPORT=$(DEV_TRANSPORT) DEV_HOST=$(DEV_HOST) PORT=$(PORT) DEV_FORMAT=$(DEV_FORMAT) DEV_PORTALS=<ids>"
	@echo "                          DEV_QUERY_LOG=$(DEV_QUERY_LOG) DEV_UPSTREAM_LOG=$(DEV_UPSTREAM_LOG)"
	@echo "  make dev-mock     Start local offline HTTP dev server backed by a mock CKAN API"
	@echo "  make dev-inspect  Launch interactive MCP Inspector over stdio (requires npx)"
	@echo "  make smoke        Run deterministic offline smoke test (stdio + http + 2026-07-28 + healthcheck)"
	@echo "  make check        Run gofmt, go vet, go mod verify, staticcheck/golangci-lint/govulncheck (if installed), go test -race"
	@echo "  make lint         Run go vet, gofmt, staticcheck, golangci-lint (if installed), and Python syntax check"
	@echo "  make vuln         Run mandatory govulncheck vulnerability scan against dependencies & stdlib"
	@echo "  make precommit    Run full pre-commit gate (staging hygiene, tidy -diff, lint, vuln, test -race, smoke)"
	@echo "  make install-hooks Configure Git to run scripts/git-hooks/pre-commit automatically on commit"
	@echo "  make build        Build stripped binary to ./$(BIN_PATH)"
	@echo "  make dist         Build cross-platform release binaries & SHA256SUMS.txt into ./$(DIST_DIR)/"
	@echo "  make run-stdio    Run server in stdio mode"
	@echo "  make run-http     Run server in HTTP mode on PORT=$(PORT)"
	@echo "  make test         Run verbose unit tests with race detector"
	@echo "  make vet          Run go vet ./..."
	@echo "  make tidy         Run go mod tidy"
	@echo "  make docker-build Build multi-stage distroless container image ($(DOCKER_TAG))"
	@echo "  make clean        Remove build artifacts and coverage files"

build:
	@mkdir -p $(BIN_DIR)
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_PATH) ./cmd/mcp-mexico

dist:
	@echo "==> Building cross-platform release binaries (VERSION=$(VERSION)) into ./$(DIST_DIR)/..."
	@rm -rf $(DIST_DIR)
	@mkdir -p $(DIST_DIR)
	@set -e; \
	for target in $(DIST_TARGETS); do \
		os="$${target%/*}"; \
		arch="$${target#*/}"; \
		ext=""; \
		if [ "$$os" = "windows" ]; then ext=".exe"; fi; \
		out="$(DIST_DIR)/$(APP_NAME)-$${os}-$${arch}$${ext}"; \
		echo "  -> $$out"; \
		CGO_ENABLED=0 GOOS="$$os" GOARCH="$$arch" go build -trimpath -ldflags "$(LDFLAGS)" -o "$$out" ./cmd/mcp-mexico; \
	done
	@cd $(DIST_DIR) && if command -v sha256sum >/dev/null 2>&1; then \
		sha256sum $(APP_NAME)-* > SHA256SUMS.txt; \
	else \
		shasum -a 256 $(APP_NAME)-* > SHA256SUMS.txt; \
	fi
	@echo "✅ Release artifacts ready in ./$(DIST_DIR)/:"
	@ls -lh $(DIST_DIR)

dev:
	@echo "Starting $(APP_NAME) in local dev mode (race detector, transport=$(DEV_TRANSPORT), log=$(DEV_LOG_LEVEL))..."
	@if [ "$(DEV_TRANSPORT)" = "http" ]; then \
		echo "  Landing page : http://$(DEV_HOST):$(PORT)/"; \
		echo "  MCP endpoint : http://$(DEV_HOST):$(PORT)/mcp"; \
		echo "  Liveness     : http://$(DEV_HOST):$(PORT)/healthz"; \
		echo "  Readiness    : http://$(DEV_HOST):$(PORT)/readyz"; \
		echo "  CORS origins : $(DEV_CORS_ORIGINS)"; \
		echo "  Format       : $(DEV_FORMAT)"; \
		if [ -n "$(DEV_PORTALS)" ]; then echo "  Portals      : $(DEV_PORTALS)"; fi; \
		if [ -n "$(DEV_QUERY_LOG)" ]; then echo "  Query log    : $(DEV_QUERY_LOG)"; fi; \
		if [ -n "$(DEV_UPSTREAM_LOG)" ]; then echo "  Upstream log : $(DEV_UPSTREAM_LOG)"; fi; \
		echo ""; \
		echo "Quick test commands (run in another terminal):"; \
		echo "  curl -s http://$(DEV_HOST):$(PORT)/healthz"; \
		echo "  curl -s http://$(DEV_HOST):$(PORT)/readyz"; \
		echo "  curl -s -X POST http://$(DEV_HOST):$(PORT)/mcp -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -H 'MCP-Protocol-Version: 2026-07-28' -H 'Mcp-Method: server/discover' -d '{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"server/discover\",\"params\":{\"_meta\":{\"io.modelcontextprotocol/protocolVersion\":\"2026-07-28\",\"io.modelcontextprotocol/clientCapabilities\":{}}}}'"; \
		echo "  curl -s -X POST http://$(DEV_HOST):$(PORT)/mcp -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -H 'MCP-Protocol-Version: 2026-07-28' -H 'Mcp-Method: tools/call' -H 'Mcp-Name: listar_portales' -d '{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"tools/call\",\"params\":{\"_meta\":{\"io.modelcontextprotocol/protocolVersion\":\"2026-07-28\",\"io.modelcontextprotocol/clientCapabilities\":{}},\"name\":\"listar_portales\",\"arguments\":{}}}'"; \
		echo "  Offline mock : make dev-mock   |   Smoke test : make smoke"; \
		echo ""; \
	fi
	go run -race ./cmd/mcp-mexico \
		--transport=$(DEV_TRANSPORT) \
		--host=$(DEV_HOST) \
		--port=$(PORT) \
		--format=$(DEV_FORMAT) \
		--log-level=$(DEV_LOG_LEVEL) \
		--cache-ttl=$(DEV_CACHE_TTL) \
		--cors-allowed-origins=$(DEV_CORS_ORIGINS) \
		$(if $(DEV_PORTALS),--portals=$(DEV_PORTALS),) \
		$(if $(DEV_QUERY_LOG),--query-log-file=$(DEV_QUERY_LOG),) \
		$(if $(DEV_UPSTREAM_LOG),--upstream-log-file=$(DEV_UPSTREAM_LOG),)

dev-mock: build
	python3 scripts/smoke.py --serve --binary ./$(BIN_PATH) --host $(DEV_HOST) --port $(PORT)

dev-inspect: build
	@if command -v npx >/dev/null 2>&1; then \
		npx -y @modelcontextprotocol/inspector ./$(BIN_PATH) --transport=stdio; \
	else \
		echo "npx is required for MCP Inspector. Install Node.js (https://nodejs.org/) or use 'make dev' / 'make smoke'."; \
		exit 1; \
	fi

run-stdio:
	go run ./cmd/mcp-mexico --transport=stdio

run-http:
	go run ./cmd/mcp-mexico --transport=http --port=$(PORT)

smoke: build
	python3 scripts/smoke.py ./$(BIN_PATH)

check: vet
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "Unformatted Go files:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	go mod verify
	@if command -v staticcheck >/dev/null 2>&1; then \
		staticcheck ./...; \
	elif [ -x "$(GOPATH_BIN)/staticcheck" ]; then \
		"$(GOPATH_BIN)/staticcheck" ./...; \
	else \
		echo "note: staticcheck not found in PATH or $(GOPATH_BIN); skipping"; \
	fi
	@if command -v golangci-lint >/dev/null 2>&1; then \
		golangci-lint run ./...; \
	elif [ -x "$(GOPATH_BIN)/golangci-lint" ]; then \
		"$(GOPATH_BIN)/golangci-lint" run ./...; \
	fi
	@if command -v govulncheck >/dev/null 2>&1; then \
		govulncheck ./...; \
	elif [ -x "$(GOPATH_BIN)/govulncheck" ]; then \
		"$(GOPATH_BIN)/govulncheck" ./...; \
	else \
		echo "note: govulncheck not found in PATH or $(GOPATH_BIN); skipping"; \
	fi
	go test -race -covermode=atomic ./...

lint: vet
	@echo "==> Checking Go formatting (gofmt)..."
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then \
		echo "Unformatted Go files:"; \
		echo "$$unformatted"; \
		exit 1; \
	fi
	@echo "==> Running staticcheck..."
	@if command -v staticcheck >/dev/null 2>&1; then \
		staticcheck ./...; \
	elif [ -x "$(GOPATH_BIN)/staticcheck" ]; then \
		"$(GOPATH_BIN)/staticcheck" ./...; \
	else \
		go run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VER) ./...; \
	fi
	@if command -v golangci-lint >/dev/null 2>&1; then \
		echo "==> Running golangci-lint..."; \
		golangci-lint run ./...; \
	elif [ -x "$(GOPATH_BIN)/golangci-lint" ]; then \
		echo "==> Running golangci-lint..."; \
		"$(GOPATH_BIN)/golangci-lint" run ./...; \
	fi
	@echo "==> Checking Go HTML templates integrity..."
	@if ls internal/server/web/*.html >/dev/null 2>&1; then \
		echo "Found .html file in internal/server/web/; use .gohtml to protect Go templates from HTML formatters."; \
		exit 1; \
	fi
	@if grep -En '\{ \{|\} \}| style="|<style' internal/server/web/*.gohtml; then \
		echo "Broken Go template delimiters or inline style detected in internal/server/web/*.gohtml"; \
		exit 1; \
	fi
	@echo "==> Checking Python scripts syntax..."
	@python3 -B -m py_compile scripts/smoke.py

vuln:
	@echo "==> Scanning dependencies & stdlib for vulnerabilities (govulncheck)..."
	@if command -v govulncheck >/dev/null 2>&1; then \
		govulncheck ./...; \
	elif [ -x "$(GOPATH_BIN)/govulncheck" ]; then \
		"$(GOPATH_BIN)/govulncheck" ./...; \
	else \
		go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VER) ./...; \
	fi

precommit:
	@echo "==> [1/6] Checking git staging hygiene (.env / trace logs)..."
	@if command -v git >/dev/null 2>&1 && git rev-parse --is-inside-work-tree >/dev/null 2>&1; then \
		forbidden="$$(git ls-files --cached | grep -E '(^|/)\.env(\..+)?$$|^logs/|^dist/' || true)"; \
		if [ -n "$$forbidden" ]; then \
			echo "Refusing commit: sensitive or local log files staged/tracked:"; \
			echo "$$forbidden"; \
			exit 1; \
		fi; \
	fi
	@echo "==> [2/6] Verifying go.mod / go.sum integrity and tidiness..."
	go mod verify
	go mod tidy -diff
	@echo "==> [3/6] Running formatters and static linters..."
	$(MAKE) lint
	@echo "==> [4/6] Auditing dependency vulnerabilities..."
	$(MAKE) vuln
	@echo "==> [5/6] Running unit & integration tests with race detector..."
	go test -race -covermode=atomic ./...
	@echo "==> [6/6] Running build & deterministic E2E smoke test (stdio + HTTP)..."
	$(MAKE) smoke
	@echo "✅ precommit passed: safe to commit."

install-hooks:
	chmod +x scripts/git-hooks/pre-commit
	git config core.hooksPath scripts/git-hooks
	@echo "✅ Git hooks installed (core.hooksPath = scripts/git-hooks)."

test:
	go test -race -v ./...

vet:
	go vet ./...

tidy:
	go mod tidy

docker-build:
	docker build --build-arg VERSION=$(VERSION) -t $(DOCKER_TAG) .

clean:
	rm -rf $(BIN_DIR) $(DIST_DIR) coverage.out *.test
