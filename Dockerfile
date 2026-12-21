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

# Do NOT pre-create /music so Docker mode fails fast if the user forgets to mount /music:ro.
RUN mkdir -p /data /cache/covers /cache/transcode /cache/lyrics /logs /config

COPY --from=builder /out/mini-subsonic /usr/local/bin/mini-subsonic

# Fixed container layout:
#   /music (must be mounted read-only; no empty placeholder dir)
#   <CONFIG_DIR>/config.toml
#   <DATA_DIR>/library.db, user.db
#   <CACHE_DIR>/covers, transcode, lyrics
ENV TZ=Asia/Shanghai \
    MINI_SUBSONIC_LISTEN=0.0.0.0:34533 \
    MINI_SUBSONIC_CONFIG_DIR=/config \
    MINI_SUBSONIC_DATA_DIR=/data \
    MINI_SUBSONIC_CACHE_DIR=/cache \
    MINI_SUBSONIC_LOG_DIR=/logs

EXPOSE 34533

VOLUME ["/data", "/cache", "/logs", "/config"]

ENTRYPOINT ["/usr/local/bin/mini-subsonic"]
CMD ["serve", "-docker"]
