# syntax=docker/dockerfile:1

# ---------- 构建阶段：静态编译 Go 后端（支持 amd64 / arm64 交叉构建） ----------
FROM --platform=$BUILDPLATFORM golang:1.23-alpine AS build

ARG TARGETOS=linux
ARG TARGETARCH

WORKDIR /src

# 依赖层单独缓存，源码变更时无需重新下载模块
COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w" -o /out/yumusic ./cmd/yumusic

# ---------- 运行阶段：精简 Alpine + FFmpeg，非 root 运行 ----------
FROM alpine:3.20

RUN apk add --no-cache ffmpeg ca-certificates tzdata \
    && addgroup -S -g 1000 yumusic \
    && adduser -S -D -H -u 1000 -G yumusic -h /data yumusic \
    && mkdir -p /data /data/covers /cache /cache/transcode /backups /music \
    && chown -R yumusic:yumusic /data /cache /backups /music \
    && chmod 0750 /data /data/covers /cache /cache/transcode /backups /music

COPY --from=build /out/yumusic /usr/local/bin/yumusic

ENV YM_PORT=8096 \
    YM_DATA_DIR=/data \
    YM_CACHE_DIR=/cache \
    YM_BACKUP_DIR=/backups \
    TZ=Asia/Shanghai

WORKDIR /data

USER yumusic

EXPOSE 8096

VOLUME ["/data", "/cache", "/backups"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
    CMD wget -qO- "http://127.0.0.1:${YM_PORT}/api/health" >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/usr/local/bin/yumusic"]
