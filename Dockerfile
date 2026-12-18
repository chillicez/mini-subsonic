# ---- Build stage ----
FROM golang:1.26-bookworm AS builder

WORKDIR /src
ENV GOTOOLCHAIN=auto

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/mini-subsonic ./cmd/mini-subsonic

# ---- Runtime stage ----
FROM debian:bookworm-slim

RUN apt-get update     && apt-get install -y --no-install-recommends ffmpeg ca-certificates tzdata     && rm -rf /var/lib/apt/lists/*

RUN mkdir -p /data /cache/covers /cache/transcode /cache/lyrics /logs /music

COPY --from=builder /out/mini-subsonic /usr/local/bin/mini-subsonic

ENV TZ=Asia/Shanghai     MINI_SUBSONIC_LISTEN=0.0.0.0:34533     MINI_SUBSONIC_MEDIA_ROOT=/music     MINI_SUBSONIC_DB_PATH=/data/library.db     MINI_SUBSONIC_COVER_CACHE_DIR=/cache/covers     MINI_SUBSONIC_TRANSCODE_CACHE_DIR=/cache/transcode \
    MINI_SUBSONIC_TRANSCODE_CACHE_MAX_MB=1024 \
    MINI_SUBSONIC_LYRICS_CACHE_DIR=/cache/lyrics \
    MINI_SUBSONIC_ONLINE_LYRICS_ENABLED=false \
    MINI_SUBSONIC_ONLINE_LYRICS_PROVIDER=lrclib \
    MINI_SUBSONIC_LYRICA_BASE_URL=""     MINI_SUBSONIC_LOG_DIR=/logs     MINI_SUBSONIC_LOG_LEVEL=info     MINI_SUBSONIC_TRANSCODE_MODE=lossless     MINI_SUBSONIC_TRANSCODE_FORMAT=opus     MINI_SUBSONIC_TRANSCODE_BITRATE=128 \
    MINI_SUBSONIC_TRANSCODE_WHITELIST=""

EXPOSE 34533

VOLUME ["/data", "/cache", "/logs", "/music"]

ENTRYPOINT ["/usr/local/bin/mini-subsonic"]
CMD ["serve"]
