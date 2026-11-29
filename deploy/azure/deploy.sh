#!/usr/bin/env bash
# deploy.sh — PivotPath v7.1 → Azure Container Apps（Neon Postgres，Azure OpenAI 可选）。
#
# 设计（2026-11-17 成本优先版）：
#   - 默认镜像走 GHCR 公开仓库（ghcr.io/<owner>/pivotpath:<tag>）：ACA 免 registry 凭据、不建 ACR；
#     镜像请用 GitHub Actions 或本机 `--push-image`（docker buildx）推送。
#   - USE_ACR=true 才创建/使用 ACR Basic 并 `az acr build`（本机无 Docker 也可构建）。
#   - 不创建 Azure PostgreSQL：DATABASE_URL 必须是 Neon pooled 连接串（sslmode=require）。
#   - 密钥只通过 Bicep secure 参数 → ACA secret 注入，不写进镜像/server.json。
#
# 用法：
#   NEON_DATABASE_URL='postgresql://...-pooler.../neondb?sslmode=require' \
#   PIVOTPATH_ADMIN_TOKEN="$(openssl rand -hex 24)" \
#   ./deploy/azure/deploy.sh \
#     --resource-group pivotpath-rg --location eastus \
#     --image ghcr.io/<owner>/pivotpath:v7.1.0
#
# 常用参数：
#   --resource-group RG     资源组（默认 pivotpath-rg）
#   --location LOCATION     区域（默认 eastus）
#   --image IMAGE           镜像地址；省略时按 GHCR/GITHUB_REPOSITORY 推导
#   --neon-url URL          Neon pooled 连接串（也可 NEON_DATABASE_URL / DATABASE_URL）
#   --admin-token TOKEN     PIVOTPATH_ADMIN_TOKEN（省略则随机生成并打印一次）
#   --push-image            先 docker buildx build --push（本机需 docker + ghcr 登录）
#   --use-acr               创建/使用 ACR Basic 并 az acr build（替代 GHCR）
#   --acr-name NAME         USE_ACR=true 时必填（ACR 全局唯一）
#   --registry-username U   私有 GHCR 用户名（公开镜像不传）
#   --registry-password P   私有 GHCR PAT（read:packages）
#   --what-if               只做 Azure what-if，不真正部署
#   -h, --help              帮助
#
# 可选项通过环境变量注入（不传=不启用）：
#   TAVILY_API_KEY / DEEPSEEK_API_KEY / ZHIPU_API_KEY /
#   AZURE_OPENAI_ENDPOINT / AZURE_OPENAI_API_KEY /
#   AZURE_OPENAI_DEPLOYMENT / AZURE_OPENAI_API_VERSION
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
BICEP_FILE="$ROOT/deploy/azure/main.bicep"
DOCKERFILE="$ROOT/deploy/Dockerfile"

RESOURCE_GROUP="${AZURE_RESOURCE_GROUP:-pivotpath-rg}"
LOCATION="${AZURE_LOCATION:-eastus}"
APP_NAME="${APP_NAME:-pivotpath}"
IMAGE="${IMAGE:-}"
TAG="${TAG:-$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo v7.1.0)}"
NEON_URL="${NEON_DATABASE_URL:-${DATABASE_URL:-}}"
ADMIN_TOKEN="${PIVOTPATH_ADMIN_TOKEN:-}"
CREATE_ACR="false"
ACR_NAME="${ACR_NAME:-}"
USE_ACR="${USE_ACR:-false}"
PUSH_IMAGE="${PUSH_IMAGE:-false}"
REGISTRY_SERVER="${REGISTRY_SERVER:-ghcr.io}"
REGISTRY_USERNAME="${GHCR_USERNAME:-${REGISTRY_USERNAME:-}}"
REGISTRY_PASSWORD="${GHCR_TOKEN:-${REGISTRY_PASSWORD:-}}"
MIN_REPLICAS="${MIN_REPLICAS:-0}"
MAX_REPLICAS="${MAX_REPLICAS:-3}"
WHAT_IF="${WHAT_IF:-false}"

usage() {
  sed -n '2,/^set -euo pipefail/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'
}

need() {
  command -v "$1" >/dev/null 2>&1 || {
    echo "缺少命令：$1（$2）" >&2
    exit 1
  }
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --resource-group) RESOURCE_GROUP="${2:?}"; shift 2 ;;
    --location) LOCATION="${2:?}"; shift 2 ;;
    --image) IMAGE="${2:?}"; shift 2 ;;
    --tag) TAG="${2:?}"; shift 2 ;;
    --neon-url) NEON_URL="${2:?}"; shift 2 ;;
    --admin-token) ADMIN_TOKEN="${2:?}"; shift 2 ;;
    --app-name) APP_NAME="${2:?}"; shift 2 ;;
    --push-image) PUSH_IMAGE="true"; shift ;;
    --use-acr) USE_ACR="true"; shift ;;
    --acr-name) ACR_NAME="${2:?}"; USE_ACR="true"; shift 2 ;;
    --registry-server) REGISTRY_SERVER="${2:?}"; shift 2 ;;
    --registry-username) REGISTRY_USERNAME="${2:?}"; shift 2 ;;
    --registry-password) REGISTRY_PASSWORD="${2:?}"; shift 2 ;;
    --min-replicas) MIN_REPLICAS="${2:?}"; shift 2 ;;
    --max-replicas) MAX_REPLICAS="${2:?}"; shift 2 ;;
    --what-if) WHAT_IF="true"; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "未知参数：$1（用 --help 查看）" >&2; exit 2 ;;
  esac
done

need az "Azure CLI：https://learn.microsoft.com/cli/azure/install-azure-cli"
need curl "健康检查需要 curl"

if [[ "$WHAT_IF" == "true" && "$USE_ACR" == "true" ]]; then
  echo "--what-if 不支持 --use-acr（what-if 不构建镜像）；先构建，再用 --image 对已有镜像做 what-if" >&2
  exit 2
fi

if ! az account show >/dev/null 2>&1; then
  echo "未登录 Azure：先执行 az login（必要时 az account set --subscription <id>）" >&2
  exit 1
fi
if ! az bicep version >/dev/null 2>&1; then
  echo "Bicep CLI 不可用：先执行 az bicep install（或升级 Azure CLI）" >&2
  exit 1
fi

if [[ -z "$NEON_URL" ]]; then
  echo "缺少 Neon 连接串：--neon-url / NEON_DATABASE_URL / DATABASE_URL" >&2
  echo "  例：postgresql://user:pass@ep-xxx-pooler.us-east-2.aws.neon.tech/neondb?sslmode=require" >&2
  exit 1
fi
if [[ "$NEON_URL" != postgres://* && "$NEON_URL" != postgresql://* ]]; then
  echo "DATABASE_URL 必须是 postgres:// 或 postgresql:// 连接串（Neon）" >&2
  exit 1
fi
if [[ "$NEON_URL" != *sslmode=* ]]; then
  if [[ "$NEON_URL" == *\?* ]]; then NEON_URL="${NEON_URL}&sslmode=require"; else NEON_URL="${NEON_URL}?sslmode=require"; fi
  echo "[warn] Neon URL 未带 sslmode，已追加 sslmode=require"
fi
if [[ "$NEON_URL" != *-pooler* && "$NEON_URL" != *pooler.* ]]; then
  echo "[warn] 连接串看起来不是 Neon pooled 主机（建议用 -pooler 端点，避免 ACA 多副本打满直连数）"
fi

if [[ -z "$ADMIN_TOKEN" ]]; then
  need openssl "随机生成 PIVOTPATH_ADMIN_TOKEN；或显式传 --admin-token"
  ADMIN_TOKEN="$(openssl rand -hex 24)"
  GENERATED_ADMIN_TOKEN="true"
else
  GENERATED_ADMIN_TOKEN="false"
fi
if [[ ${#ADMIN_TOKEN} -lt 16 ]]; then
  echo "PIVOTPATH_ADMIN_TOKEN 太短（至少 16 字符；建议 32 字节随机串）" >&2
  exit 1
fi

if [[ "$MIN_REPLICAS" -gt "$MAX_REPLICAS" ]]; then
  echo "min-replicas 不能大于 max-replicas" >&2
  exit 1
fi

# ---- 资源组（ACR/GHCR 两种路径都要先有）----
if [[ "$WHAT_IF" != "true" ]] && ! az group show --name "$RESOURCE_GROUP" >/dev/null 2>&1; then
  echo "[infra] 创建资源组：$RESOURCE_GROUP（$LOCATION）"
  az group create --name "$RESOURCE_GROUP" --location "$LOCATION" >/dev/null
fi

# ---- 镜像选择：默认 GHCR 公开；USE_ACR 才走 ACR ----
if [[ "$USE_ACR" == "true" ]]; then
  CREATE_ACR="true"
# r128 部署策略：禁止 ACR（见 docs/DEPLOY-POLICY.md）。
if [ "$CREATE_ACR" = "true" ]; then
  echo "ERROR: --use-acr 已被禁用（ACR Basic 约 \$5/月，长期成本不可接受）。" >&2
  echo "       请走 GHCR：GitHub Actions 构建 ghcr.io/<owner>/pivotpath:latest，" >&2
  echo "       然后 ./deploy/azure/deploy.sh --image ghcr.io/<owner>/pivotpath:latest" >&2
  exit 1
fi

  if [[ -z "$ACR_NAME" ]]; then
    echo "--use-acr 需要 --acr-name（ACR 名称全局唯一）" >&2
    exit 1
  fi
  ACR_LOGIN_SERVER="${ACR_NAME}.azurecr.io"
  BIN="$ROOT/onekey/pivotpath-server-linux-amd64"
  if [[ -f "$BIN" && -n "$(find "$ROOT/server" -name '*.go' -newer "$BIN" -print -quit 2>/dev/null)" ]]; then
    echo "[warn] onekey 二进制早于 server/ 源码（含 Azure OpenAI/PG 支持）——先 ./deploy/build-linux.sh 再构建" >&2
  fi
  if ! az acr show --name "$ACR_NAME" --resource-group "$RESOURCE_GROUP" >/dev/null 2>&1; then
    echo "[1/4] 创建 ACR Basic：$ACR_NAME（$RESOURCE_GROUP / $LOCATION）"
    az acr create --resource-group "$RESOURCE_GROUP" --name "$ACR_NAME" --sku Basic --admin-enabled true --location "$LOCATION" >/dev/null
  fi
  # 已有 ACR 若未开 admin，az acr credential show 会失败；这里幂等开启
  az acr update --name "$ACR_NAME" --resource-group "$RESOURCE_GROUP" --admin-enabled true >/dev/null
  # ACR 内仓库名从 --image 里取（去掉 registry host）；未给则默认 pivotpath-server:<tag>
  if [[ -z "$IMAGE" ]]; then
    ACR_IMAGE="pivotpath-server:${TAG}"
  else
    ACR_IMAGE="${IMAGE##*/}"
    [[ "$ACR_IMAGE" == *:* ]] || ACR_IMAGE="${ACR_IMAGE}:${TAG}"
  fi
  IMAGE="${ACR_LOGIN_SERVER}/${ACR_IMAGE}"
  echo "[2/4] az acr build（linux/amd64，无需本机 Docker）：$IMAGE"
  az acr build \
    --registry "$ACR_NAME" \
    --resource-group "$RESOURCE_GROUP" \
    --image "$ACR_IMAGE" \
    --file "$DOCKERFILE" \
    --platform linux/amd64 \
    "$ROOT"
  REGISTRY_SERVER="$ACR_LOGIN_SERVER"
  REGISTRY_USERNAME="$ACR_NAME"
  REGISTRY_PASSWORD="$(az acr credential show --name "$ACR_NAME" --resource-group "$RESOURCE_GROUP" --query 'passwords[0].value' -o tsv)"
else
  CREATE_ACR="false"
  # 未显式给镜像时：从 GITHUB_REPOSITORY 推导 GHCR 地址；否则要求用户给镜像，绝不部署占位 owner。
  if [[ -z "$IMAGE" ]]; then
    if [[ -n "${GITHUB_REPOSITORY:-}" ]]; then
      GH_OWNER="${GITHUB_REPOSITORY%%/*}"
      IMAGE="ghcr.io/${GH_OWNER}/pivotpath:${TAG}"
    else
      echo "缺少 --image：默认走 GHCR 公开镜像，请给完整地址（不要部署占位 owner）：" >&2
      echo "  --image ghcr.io/<github-owner>/pivotpath:${TAG}" >&2
      exit 1
    fi
  fi
  if [[ "$PUSH_IMAGE" == "true" ]]; then
    need docker "docker buildx 推送 GHCR；或改用 --use-acr / GitHub Actions"
    echo "[1/4] docker buildx build --push：$IMAGE"
    docker buildx build --platform linux/amd64 -f "$DOCKERFILE" -t "$IMAGE" --push "$ROOT"
  else
    echo "[1/4] 使用已推送镜像：$IMAGE"
    echo "      若尚未推送，二选一："
    echo "        a) 本机：docker buildx build --platform linux/amd64 -f deploy/Dockerfile -t $IMAGE --push ."
    echo "        b) GitHub Actions 推 GHCR（见 deploy/azure/README.md）"
  fi
fi

# ---- 私有镜像凭据（公开 GHCR 不传）----
if [[ "$CREATE_ACR" != "true" ]]; then
  if [[ -n "$REGISTRY_USERNAME" && -z "$REGISTRY_PASSWORD" ]] || [[ -z "$REGISTRY_USERNAME" && -n "$REGISTRY_PASSWORD" ]]; then
    echo "私有镜像需要同时提供 registry-username 与 registry-password（PAT read:packages）" >&2
    exit 1
  fi
  if [[ -z "$REGISTRY_USERNAME" ]]; then
    REGISTRY_SERVER=""
  fi
else
  REGISTRY_SERVER="${ACR_NAME}.azurecr.io"
fi

# ---- Bicep 参数 ----
PARAMS=(
  "location=$LOCATION"
  "appName=$APP_NAME"
  "image=$IMAGE"
  "databaseUrl=$NEON_URL"
  "adminToken=$ADMIN_TOKEN"
  "createACR=$CREATE_ACR"
  "minReplicas=$MIN_REPLICAS"
  "maxReplicas=$MAX_REPLICAS"
)
[[ -n "$ACR_NAME" && "$CREATE_ACR" == "true" ]] && PARAMS+=("acrName=$ACR_NAME")
[[ -n "$REGISTRY_SERVER" ]] && PARAMS+=("registryServer=$REGISTRY_SERVER")
[[ -n "$REGISTRY_USERNAME" ]] && PARAMS+=("registryUsername=$REGISTRY_USERNAME")
[[ -n "$REGISTRY_PASSWORD" ]] && PARAMS+=("registryPassword=$REGISTRY_PASSWORD")
[[ -n "${TAVILY_API_KEY:-}" ]] && PARAMS+=("tavilyApiKey=$TAVILY_API_KEY")
[[ -n "${DEEPSEEK_API_KEY:-}" ]] && PARAMS+=("deepseekApiKey=$DEEPSEEK_API_KEY")
[[ -n "${ZHIPU_API_KEY:-}" ]] && PARAMS+=("zhipuApiKey=$ZHIPU_API_KEY")
[[ -n "${AZURE_OPENAI_ENDPOINT:-}" ]] && PARAMS+=("azureOpenAiEndpoint=$AZURE_OPENAI_ENDPOINT")
[[ -n "${AZURE_OPENAI_API_KEY:-}" ]] && PARAMS+=("azureOpenAiApiKey=$AZURE_OPENAI_API_KEY")
[[ -n "${AZURE_OPENAI_DEPLOYMENT:-}" ]] && PARAMS+=("azureOpenAiDeployment=$AZURE_OPENAI_DEPLOYMENT")
[[ -n "${AZURE_OPENAI_API_VERSION:-}" ]] && PARAMS+=("azureOpenAiApiVersion=$AZURE_OPENAI_API_VERSION")

DEPLOY_NAME="pivotpath-$(date +%Y%m%d%H%M%S)"

if [[ "$WHAT_IF" == "true" ]]; then
  echo "[3/4] az deployment group what-if（不部署）"
  az deployment group what-if \
    --resource-group "$RESOURCE_GROUP" \
    --name "$DEPLOY_NAME" \
    --template-file "$BICEP_FILE" \
    --parameters "${PARAMS[@]}"
  echo "[what-if] 完成；去掉 --what-if 执行真实部署"
  exit 0
fi

echo "[3/4] az deployment group create：$DEPLOY_NAME"
az deployment group create \
  --resource-group "$RESOURCE_GROUP" \
  --name "$DEPLOY_NAME" \
  --template-file "$BICEP_FILE" \
  --parameters "${PARAMS[@]}" \
  --output none

FQDN="$(az deployment group show \
  --resource-group "$RESOURCE_GROUP" \
  --name "$DEPLOY_NAME" \
  --query 'properties.outputs.containerAppFQDN.value' -o tsv)"
if [[ -z "$FQDN" || "$FQDN" == "null" ]]; then
  echo "部署完成但未取到 containerAppFQDN；检查 az deployment group show -g $RESOURCE_GROUP -n $DEPLOY_NAME" >&2
  exit 1
fi

# ---- 健康检查（minReplicas=0，冷启动 1-30s；最多等 ~4.5 分钟）----
echo "[4/4] 健康检查：https://$FQDN/api/health"
HTTP_CODE=""
for _ in $(seq 1 90); do
  HTTP_CODE="$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' "https://$FQDN/api/health" || true)"
  [[ "$HTTP_CODE" == "200" ]] && break
  sleep 3
done
if [[ "$HTTP_CODE" != "200" ]]; then
  echo "健康检查失败（最后 HTTP $HTTP_CODE）。排查：" >&2
  echo "  az containerapp logs show -g $RESOURCE_GROUP -n ${APP_NAME}-app --tail 100" >&2
  echo "  az containerapp revision list -g $RESOURCE_GROUP -n ${APP_NAME}-app -o table" >&2
  exit 1
fi

cat <<EOF

✅ PivotPath 已部署到 Azure Container Apps
   URL:          https://$FQDN
   健康检查:     https://$FQDN/api/health → 200
   镜像:         $IMAGE
   数据库:       Neon Postgres（DB_DRIVER=postgres；本模板未创建 Azure PG）
   副本:         min=$MIN_REPLICAS / max=$MAX_REPLICAS
   资源组:       $RESOURCE_GROUP
   部署名:       $DEPLOY_NAME
   Key Vault:    $(az deployment group show -g "$RESOURCE_GROUP" -n "$DEPLOY_NAME" --query 'properties.outputs.keyVaultUri.value' -o tsv 2>/dev/null || echo '见 Azure Portal')
$(if [[ "$GENERATED_ADMIN_TOKEN" == "true" ]]; then printf '   ADMIN TOKEN:  %s（只显示这一次，立即保存）\n' "$ADMIN_TOKEN"; fi)
   后台配置建议：/admin → 模型库绑定 Azure OpenAI 条目（provider=azure_openai，model=部署名），
   或保留默认 zhipu 绑定。Azure OpenAI 环境变量已随部署注入（如有传参）。
EOF
