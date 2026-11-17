# Multi-stage build from source: docker build -f deploy/Dockerfile -t musicd .
FROM node:22-alpine AS web
WORKDIR /src/web
RUN corepack enable
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM golang:1.24-alpine AS go
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist/app ./web/dist/app
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/musicd ./cmd/musicd

FROM alpine:3.22
# ffmpeg is a separate program with its own license (LGPL/GPL); it is never linked into musicd.
RUN apk add --no-cache ffmpeg ca-certificates tzdata \
 && adduser -D -H -u 1000 musicd \
 && mkdir -p /data && chown musicd /data
COPY --from=go /out/musicd /usr/local/bin/musicd
USER musicd
ENV MUSICD_DATA_DIR=/data MUSICD_MUSIC_DIRS=/music
VOLUME ["/data"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=10s --start-period=15s --retries=3 \
  CMD ["/usr/local/bin/musicd", "-healthcheck"]
# Run with --network host so SSDP multicast reaches the LAN.
ENTRYPOINT ["/usr/local/bin/musicd"]
