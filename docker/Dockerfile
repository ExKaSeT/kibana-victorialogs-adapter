# syntax=docker/dockerfile:1.7
# Build stage
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder

RUN apk add --no-cache git ca-certificates

WORKDIR /app

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    go mod download

COPY . .

ARG TARGETOS TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /proxy ./cmd/proxy

# Runtime stage
FROM alpine:3.19

RUN apk add --no-cache ca-certificates tzdata wget && \
    addgroup -g 1001 -S proxy && \
    adduser -S proxy -u 1001 -G proxy && \
    mkdir -p /data && chown proxy:proxy /data

LABEL org.opencontainers.image.source="https://github.com/ekarisky/kibana-victorialogs-adapter" \
      org.opencontainers.image.title="kibana-victorialogs-adapter" \
      org.opencontainers.image.description="API gateway translating Kibana/OpenSearch API to VictoriaLogs" \
      org.opencontainers.image.licenses="MIT"

WORKDIR /app

COPY --from=builder /proxy /usr/local/bin/proxy
COPY configs/config.yaml /app/config.yaml

USER proxy

EXPOSE 9200

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s \
    CMD wget --no-verbose --tries=1 --spider http://localhost:9200/_cluster/health || exit 1

CMD ["proxy"]
