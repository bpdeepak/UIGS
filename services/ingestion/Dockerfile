# Build context is the repo root so the shared ./pkg module is available.
FROM golang:1.26-alpine AS builder

WORKDIR /src

# Module files first so dependency downloads are cached between code changes.
COPY pkg/go.mod pkg/go.sum ./pkg/
COPY services/ingestion/go.mod services/ingestion/go.sum ./services/ingestion/
WORKDIR /src/services/ingestion
RUN go mod download

WORKDIR /src
COPY pkg ./pkg
COPY services/ingestion ./services/ingestion
WORKDIR /src/services/ingestion
RUN CGO_ENABLED=0 GOWORK=off go build -trimpath -ldflags="-s -w" -o /out/main ./cmd/server

FROM alpine:3.21

WORKDIR /app
RUN apk add --no-cache ca-certificates tzdata && adduser -D -g '' appuser
COPY --from=builder /out/main .
USER appuser

EXPOSE 8081
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -q --spider http://localhost:${PORT:-8081}/health || exit 1

CMD ["./main"]
