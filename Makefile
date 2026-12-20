APP_NAME         := mcp-mexico
BIN_DIR          := bin
BIN_PATH         := $(BIN_DIR)/$(APP_NAME)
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

.PHONY: help build dev dev-mock dev-inspect run-stdio run-http smoke check test vet tidy docker-build clean

help:
	@echo "mcp-mexico development & verification commands:"
	@echo "  make dev          Start local dev server with race detector, debug logs & JSONL trace files"
	@echo "                    Vars: DEV_TRANSPORT=$(DEV_TRANSPORT) DEV_HOST=$(DEV_HOST) PORT=$(PORT) DEV_FORMAT=$(DEV_FORMAT) DEV_PORTALS=<ids>"
	@echo "                          DEV_QUERY_LOG=$(DEV_QUERY_LOG) DEV_UPSTREAM_LOG=$(DEV_UPSTREAM_LOG)"
	@echo "  make dev-mock     Start local offline HTTP dev server backed by a mock CKAN API"
	@echo "  make dev-inspect  Launch interactive MCP Inspector over stdio (requires npx)"
	@echo "  make smoke        Run deterministic offline smoke test (stdio + http + 2026-07-28 + healthcheck)"
	@echo "  make check        Run gofmt, go vet, go mod verify, staticcheck, govulncheck (if installed), go test -race"
	@echo "  make build        Build stripped binary to ./$(BIN_PATH)"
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

dev:
	@echo "Starting $(APP_NAME) in local dev mode (race detector, transport=$(DEV_TRANSPORT), log=$(DEV_LOG_LEVEL))..."
	@if [ "$(DEV_TRANSPORT)" = "http" ]; then \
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
	@if command -v govulncheck >/dev/null 2>&1; then \
		govulncheck ./...; \
	elif [ -x "$(GOPATH_BIN)/govulncheck" ]; then \
		"$(GOPATH_BIN)/govulncheck" ./...; \
	else \
		echo "note: govulncheck not found in PATH or $(GOPATH_BIN); skipping"; \
	fi
	go test -race -covermode=atomic ./...

test:
	go test -race -v ./...

vet:
	go vet ./...

tidy:
	go mod tidy

docker-build:
	docker build --build-arg VERSION=$(VERSION) -t $(DOCKER_TAG) .

clean:
	rm -rf $(BIN_DIR) coverage.out
