FROM --platform=$BUILDPLATFORM golang:1.26.11-alpine AS build
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download && go mod verify

COPY openapi.go ./
COPY docs/openapi.yaml ./docs/
COPY cmd/ ./cmd/
COPY internal/ ./internal/

ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -mod=readonly -trimpath -ldflags="-s -w" -o /adapter ./cmd/proxy && \
    mkdir /data

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /adapter /adapter
COPY --from=build --chown=1001:1001 /data /data
LABEL org.opencontainers.image.title="kibana-victorialogs-adapter" \
      org.opencontainers.image.description="Go adapter for Kibana and VictoriaLogs" \
      org.opencontainers.image.licenses="MIT"
ENV PROXY_BOLT_PATH=/data/savedobjects.db
USER 1001:1001
EXPOSE 9200
ENTRYPOINT ["/adapter"]
