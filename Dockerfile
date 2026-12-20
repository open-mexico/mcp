# Stage 1: build static binary
FROM golang:1.27-alpine AS builder

ARG VERSION=dev

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download && go mod verify

COPY . .

RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/mcp-mexico \
    ./cmd/mcp-mexico

# Stage 2: minimal non-root runtime with CA certificates
FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /out/mcp-mexico /mcp-mexico

EXPOSE 8080

USER nonroot:nonroot

ENTRYPOINT ["/mcp-mexico"]
CMD ["--transport=http", "--port=8080"]
