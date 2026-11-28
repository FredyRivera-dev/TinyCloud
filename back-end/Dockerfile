# syntax=docker/dockerfile:1

# The API supervises cloudflared as a child process; it is not a separate
# service, so the connector shares the API's network namespace and lifecycle.
FROM cloudflare/cloudflared:2026.10.3 AS cloudflared

FROM golang:1.27-alpine AS builder
WORKDIR /src
# Cache module downloads separately from source changes.
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath -ldflags="-s -w" \
    -o /out/tinycloud-api ./cmd/api

FROM alpine:3
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 10001 tinycloud \
    && adduser -S -D -H -u 10001 -G tinycloud tinycloud \
    && mkdir -p /home/tinycloud \
    && chown tinycloud:tinycloud /home/tinycloud

COPY --from=cloudflared /usr/local/bin/cloudflared /usr/local/bin/cloudflared
COPY --from=builder /out/tinycloud-api /usr/local/bin/tinycloud-api

ENV HOME=/home/tinycloud
USER tinycloud
EXPOSE 5950

HEALTHCHECK --interval=10s --timeout=3s --start-period=10s --retries=6 \
    CMD wget -q -O /dev/null http://127.0.0.1:5950/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/tinycloud-api"]
