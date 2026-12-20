APP_NAME         := mcp-mexico
BIN_DIR          := bin
BIN_PATH         := $(BIN_DIR)/$(APP_NAME)
VERSION          ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS          := -s -w -X main.version=$(VERSION)
DOCKER_TAG       ?= $(APP_NAME):$(VERSION)
DEV_HOST         ?= 127.0.0.1
PORT             ?= 8080
DEV_CORS_ORIGINS ?= http://localhost:6274,http://127.0.0.1:6274
GOPATH_BIN       := $(shell go env GOPATH)/bin

.PHONY: build dev dev-inspect run-stdio run-http smoke check test vet tidy docker-build clean

build:
	@mkdir -p $(BIN_DIR)
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_PATH) ./cmd/mcp-mexico

dev:
	@echo "Starting $(APP_NAME) in local dev mode (race detector, debug logs)..."
	@echo "  MCP endpoint : http://$(DEV_HOST):$(PORT)/mcp"
	@echo "  Liveness     : http://$(DEV_HOST):$(PORT)/healthz"
	@echo "  Readiness    : http://$(DEV_HOST):$(PORT)/readyz"
	@echo "  CORS origins : $(DEV_CORS_ORIGINS)"
	@echo "  Smoke test   : make smoke"
	go run -race ./cmd/mcp-mexico \
		--transport=http \
		--host=$(DEV_HOST) \
		--port=$(PORT) \
		--log-level=debug \
		--cache-ttl=30s \
		--cors-allowed-origins=$(DEV_CORS_ORIGINS)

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
	go test -race ./...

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
