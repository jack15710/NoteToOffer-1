# syntax=docker/dockerfile:1
#
# PivotPath v7.1 运行镜像（linux/amd64）。
#
# 构建上下文 = 仓库根目录；镜像只装「预编译二进制 + config」，不在镜像里编译 Go，
# 也不带 data/qa/evidence/任何密钥（见仓库根 .dockerignore）。
#
#   az acr build --registry <acr> --image pivotpath-server:<tag> \
#     --file deploy/Dockerfile --platform linux/amd64 .
#
#   docker buildx build --platform linux/amd64 -f deploy/Dockerfile -t <image> --push .
#
# 运行约定：DATABASE_URL 由 ACA secret 注入（Neon pooled，sslmode=require）；
# /tmp/pivotpath-data 仅是 SQLite 临时回退目录（容器重建即丢，不作为生产主库）。

FROM debian:bookworm-slim

# ca-certificates：HTTPS 出站（Neon/Azure OpenAI/各供应商）；
# curl：镜像 HEALTHCHECK 用（不额外引入 wget/busybox）。
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl \
    && rm -rf /var/lib/apt/lists/*

# 非 root 运行（ACA 安全基线；/tmp 下数据目录归运行用户）
RUN groupadd --system --gid 10001 pivotpath \
    && useradd --system --uid 10001 --gid pivotpath --home-dir /app --shell /usr/sbin/nologin pivotpath

WORKDIR /app

# 预编译 linux/amd64 二进制（deploy/build-linux.sh 产物）
COPY onekey/pivotpath-server-linux-amd64 /app/pivotpath-server
COPY onekey/config /app/config

# 安全阀：公开 GHCR 镜像里即使源 server.json 曾填过明文密钥，也一律清空。
# 生产密钥走 ACA secret → 环境变量（AZURE_OPENAI_* / DEEPSEEK_API_KEY / ZHIPU_API_KEY…）。
RUN sed -i -E 's/("(api_key|secret_key|secret_id|token|key)"[[:space:]]*:[[:space:]]*")[^"]*"/\1"/g' /app/config/server.json

RUN chmod 0755 /app/pivotpath-server \
    && mkdir -p /tmp/pivotpath-data \
    && chown -R pivotpath:pivotpath /app /tmp/pivotpath-data

USER pivotpath

ENV PIVOTPATH_ADDR=:8080 \
    PIVOTPATH_CONFIG=/app/config \
    PIVOTPATH_DATA=/tmp/pivotpath-data

EXPOSE 8080
STOPSIGNAL SIGTERM

# /api/health 是服务端既有健康端点（Docker 本地起容器与 ACA 探针同口径）
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
    CMD curl -fsS http://127.0.0.1:8080/api/health || exit 1

ENTRYPOINT ["/app/pivotpath-server"]
CMD ["-addr", ":8080", "-config", "/app/config", "-data", "/tmp/pivotpath-data", "-seed", "off"]
