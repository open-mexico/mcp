# Stage 1: build static binary
FROM golang:1.27-alpine AS builder

ARG VERSION=dev
ARG TARGETOS=linux
ARG TARGETARCH

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download && go mod verify

COPY . .

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/mcp-mexico \
    ./cmd/mcp-mexico

# Stage 2: minimal non-root runtime with CA certificates
FROM gcr.io/distroless/static-debian12:nonroot

ARG VERSION=dev

LABEL org.opencontainers.image.title="mcp-mexico" \
      org.opencontainers.image.description="Unified Go MCP server for Mexican public open data (28 federated open-data portals + 4 opt-in INEGI & Banxico APIs, and expanding)" \
      org.opencontainers.image.url="https://mcp.open-mexico.com" \
      org.opencontainers.image.documentation="https://mcp.open-mexico.com/llms.txt" \
      org.opencontainers.image.source="https://github.com/open-mexico/mcp" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="${VERSION}"

COPY --from=builder /out/mcp-mexico /mcp-mexico

ENV MCP_TRANSPORT=http \
    PORT=8080

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 CMD ["/mcp-mexico", "--healthcheck"]

USER nonroot:nonroot

ENTRYPOINT ["/mcp-mexico"]
CMD ["--transport=http"]
