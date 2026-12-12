# Build context is the repo root so the shared ./pkg module is available.
FROM golang:1.26-alpine AS builder

WORKDIR /src

# Module files first so dependency downloads are cached between code changes.
COPY pkg/go.mod pkg/go.sum ./pkg/
COPY services/graph-engine/go.mod services/graph-engine/go.sum ./services/graph-engine/
WORKDIR /src/services/graph-engine
RUN go mod download

WORKDIR /src
COPY pkg ./pkg
COPY services/graph-engine ./services/graph-engine
WORKDIR /src/services/graph-engine
RUN CGO_ENABLED=0 GOWORK=off go build -trimpath -ldflags="-s -w" -o /out/graph-engine ./cmd/server

FROM alpine:3.21

WORKDIR /app
RUN apk add --no-cache ca-certificates tzdata && adduser -D -g '' appuser
COPY --from=builder /out/graph-engine .
USER appuser

EXPOSE 8082
HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -q --spider http://localhost:${PORT:-8082}/health || exit 1

CMD ["./graph-engine"]
