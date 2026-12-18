
# syntax=docker/dockerfile:1

# =================================
# 1. Dependencies
# =================================
FROM golang:1.26.5-alpine AS deps

WORKDIR /app

COPY go.mod go.sum ./

RUN --mount=type=cache,id=gomod,target=/go/pkg/mod,sharing=locked \
    go mod download

# =================================
# 2. Shared source
# =================================
FROM deps AS source

COPY . .

# =================================
# 3. API builder
# =================================
FROM source AS server-builder

RUN --mount=type=cache,id=gomod,target=/go/pkg/mod,sharing=locked \
    --mount=type=cache,id=gobuild,target=/root/.cache/go-build,sharing=locked \
    mkdir -p /out && \
    CGO_ENABLED=0 GOOS=linux go build -p 2 \
    -o /out/server ./backend/cmd/server && \
    CGO_ENABLED=0 GOOS=linux go build -p 2 \
    -o /out/device-credentials ./backend/cmd/device-credentials

# =================================
# 4. Publisher builder
# =================================
FROM source AS publisher-builder

RUN --mount=type=cache,id=gomod,target=/go/pkg/mod,sharing=locked \
    --mount=type=cache,id=gobuild,target=/root/.cache/go-build,sharing=locked \
    mkdir -p /out && \
    CGO_ENABLED=0 GOOS=linux go build -p 2 \
    -o /out/publisher ./backend/cmd/publisher

# =================================
# 5. Ingestion builder
# =================================
FROM source AS ingestion-builder

RUN --mount=type=cache,id=gomod,target=/go/pkg/mod,sharing=locked \
    --mount=type=cache,id=gobuild,target=/root/.cache/go-build,sharing=locked \
    mkdir -p /out && \
    CGO_ENABLED=0 GOOS=linux go build -p 2 \
    -o /out/ingestion ./backend/cmd/ingestion

# =================================
# 6. Shared runtime base
# =================================
FROM alpine:latest AS runtime

WORKDIR /app

RUN apk --no-cache add ca-certificates

# =================================
# 7. API image
# =================================
FROM runtime AS server

COPY --from=server-builder /out/server ./server
COPY --from=server-builder /out/device-credentials ./device-credentials

CMD ["./server"]

# =================================
# 8. Publisher image
# =================================
FROM runtime AS publisher

COPY --from=publisher-builder /out/publisher ./publisher

CMD ["./publisher"]

# =================================
# 9. Ingestion image
# =================================
FROM runtime AS ingestion

COPY --from=ingestion-builder /out/ingestion ./ingestion

CMD ["./ingestion"]
