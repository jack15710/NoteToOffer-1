#!/usr/bin/env bash
# build.sh — 用 `az acr build` 在 Azure 侧构建/推送 linux/amd64 镜像（本机无需 Docker）。
#
# 这是「可选 ACR 路径」的独立构建脚本；默认 GHCR 公开镜像请用：
#   docker buildx build --platform linux/amd64 -f deploy/Dockerfile -t ghcr.io/<owner>/pivotpath:<tag> --push .
# 或 GitHub Actions（deploy/azure/README.md）。
#
# 用法：
#   ./deploy/azure/build.sh --registry pivotpathacr --tag v7.1.0
#   ./deploy/azure/build.sh -r pivotpathacr -t v7.1.0 --image-name pivotpath-server
#
# 前置：
#   - az login 且对 ACR 有 push 权限；
#   - onekey/pivotpath-server-linux-amd64 已由 deploy/build-linux.sh 生成
#     （镜像只复制预编译二进制，不在容器里编译 Go）。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
REGISTRY="${ACR_NAME:-}"
IMAGE_NAME="${IMAGE_NAME:-pivotpath-server}"
TAG="${TAG:-}"

usage() {
  sed -n '2,/^set -euo pipefail/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    -r|--registry) REGISTRY="${2:?}"; shift 2 ;;
    -i|--image-name) IMAGE_NAME="${2:?}"; shift 2 ;;
    -t|--tag) TAG="${2:?}"; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数：$1（用 --help 查看）" >&2; exit 2 ;;
  esac
done

command -v az >/dev/null 2>&1 || {
  echo "缺少 Azure CLI（az）。安装：https://learn.microsoft.com/cli/azure/install-azure-cli" >&2
  exit 1
}
if ! az account show >/dev/null 2>&1; then
  echo "未登录 Azure：先执行 az login" >&2
  exit 1
fi
if [[ -z "$REGISTRY" ]]; then
  echo "缺少 ACR 名称：--registry <acr-name>（或环境变量 ACR_NAME）" >&2
  exit 1
fi
if [[ -z "$TAG" ]]; then
  TAG="$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo v7.1.0)"
fi

BIN="$ROOT/onekey/pivotpath-server-linux-amd64"
CONFIG="$ROOT/onekey/config"
if [[ ! -f "$BIN" ]]; then
  echo "缺少预编译二进制：$BIN" >&2
  echo "先执行：./deploy/build-linux.sh（GOOS=linux GOARCH=amd64）" >&2
  exit 1
fi
if [[ -n "$(find "$ROOT/server" -name '*.go' -newer "$BIN" -print -quit 2>/dev/null)" ]]; then
  echo "[warn] 预编译二进制早于 server/ 源码（含 Azure OpenAI/PG 支持）——先 ./deploy/build-linux.sh 再构建，否则镜像运行旧代码" >&2
fi
if [[ ! -d "$CONFIG" || ! -f "$ROOT/deploy/Dockerfile" ]]; then
  echo "缺少 onekey/config 或 deploy/Dockerfile" >&2
  exit 1
fi

echo "[acr build] registry=$REGISTRY image=${IMAGE_NAME}:${TAG} platform=linux/amd64"
echo "[acr build] context=$ROOT dockerfile=deploy/Dockerfile"
az acr build \
  --registry "$REGISTRY" \
  --image "${IMAGE_NAME}:${TAG}" \
  --file "$ROOT/deploy/Dockerfile" \
  --platform linux/amd64 \
  "$ROOT"

echo "✅ 已推送：${REGISTRY}.azurecr.io/${IMAGE_NAME}:${TAG}"
echo "   ACA 部署示例："
echo "   ./deploy/azure/deploy.sh --use-acr --acr-name $REGISTRY \\"
echo "     --image ${REGISTRY}.azurecr.io/${IMAGE_NAME}:${TAG} \\"
echo "     --neon-url \"\$NEON_DATABASE_URL\""
