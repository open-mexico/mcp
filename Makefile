APP_NAME    := mcp-mexico
BIN_DIR     := bin
BIN_PATH    := $(BIN_DIR)/$(APP_NAME)
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS     := -s -w -X main.version=$(VERSION)
DOCKER_TAG  ?= $(APP_NAME):$(VERSION)
PORT        ?= 8080

.PHONY: build run-stdio run-http test vet tidy docker-build clean

build:
	@mkdir -p $(BIN_DIR)
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN_PATH) ./cmd/mcp-mexico

run-stdio:
	go run ./cmd/mcp-mexico --transport=stdio

run-http:
	go run ./cmd/mcp-mexico --transport=http --port=$(PORT)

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
