# PivotPath v7.1 → Azure Container Apps + Neon Postgres

> 灰度部署方案（2026-11-17 成本优先版）。**不创建 Azure PostgreSQL**；数据库用 Neon
> Serverless Postgres，Azure OpenAI 可选。旧 VM/Caddy 方案见 `../AZURE-VM-DEPLOY.md`。

## 1. 资源与费用

| 资源 | 配置 | 说明 |
|---|---|---|
| Azure Container Apps | Consumption，min=0 / max=3，0.5 vCPU / 1 GiB | 空闲缩到 0；灰度期按住 max=3 防账单失控 |
| ACA Environment | 由 Log Analytics 托管 | 日志统一进 Log Analytics |
| Log Analytics | PerGB2018，保留 30 天 | 按量计费，量小 |
| Neon Postgres | Free / Launch（外部） | pooled 连接串，`sslmode=require`；**不建 Azure PG** |
| Azure Container Registry | **默认不建**（`createACR=false`） | 公开 GHCR 免凭据、免 $5/月；可选 ACR Basic |
| Key Vault | Standard，RBAC | 预留密钥轮换/审计（本模板不写 secret） |
| Azure OpenAI | 可选 | 没有订阅配额时用 DeepSeek/智谱即可 |

镜像默认公开：`ghcr.io/<owner>/pivotpath:<tag>`。**公开镜像不含任何密钥**——密钥全部由
ACA secret / 环境变量在运行时注入。私有 GHCR 才需要 PAT；PAT 轮换见 §8。

> SQLite 不是生产主库：容器里的 `/tmp/pivotpath-data` 只是临时回退目录，重建即丢。
> 生产以 `DATABASE_URL`（Neon）为准，`DB_DRIVER=postgres`。
> `store.Open` 的 Postgres 适配已落地（`DB_DRIVER=postgres` + `DATABASE_URL`）；本目录负责部署与 provider 接入。

## 2. 前置

- Azure CLI + Bicep（`az login`；首次可 `az bicep install`）
- Neon 项目（Region 选离用户近的，如 `us-east-2` / `ap-southeast-1`）
- 镜像已推送到 GHCR（public）或 ACR（可选）
- 本机可选：Docker（仅 `--push-image` 或本地验证用）；`az acr build` 不需要本机 Docker

## 3. 构建并推送镜像

### 3.1 默认：GHCR 公开镜像（推荐，零仓库费用）

```bash
# 本机（需 docker buildx 且已 ghcr.io 登录）
./deploy/build-linux.sh                 # 生成 onekey/pivotpath-server-linux-amd64
docker buildx build --platform linux/amd64 \
  -f deploy/Dockerfile \
  -t ghcr.io/<owner>/pivotpath:v7.1.0 --push .
```

或在 GitHub Actions 里构建（推荐，不依赖本机 Docker）：

```yaml
name: ghcr
on:
  push:
    tags: ["v*"]
  workflow_dispatch:
jobs:
  image:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      packages: write
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with: { go-version: "1.23" }
      - run: |
          cd server
          CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" \
            -o ../onekey/pivotpath-server-linux-amd64 ./cmd/pivotpath
      - uses: docker/login-action@v3
        with:
          registry: ghcr.io
          username: ${{ github.actor }}
          password: ${{ secrets.GITHUB_TOKEN }}
      - uses: docker/build-push-action@v6
        with:
          context: .
          file: deploy/Dockerfile
          platforms: linux/amd64
          push: true
          tags: ghcr.io/${{ github.repository_owner }}/pivotpath:${{ github.ref_name }}
```

推送后在 GitHub → Packages 把镜像设为 **Public**（公开镜像 ACA 不需要 registry 凭据）。
公开镜像只含二进制 + `onekey/config`，不含 `onekey/data`、`.db`、token、API key（见根 `.dockerignore`）。
Dockerfile 还会在构建时清空 `server.json` 里残留的 `api_key`/`secret_key`/`secret_id`/`token`/`key`
明文值——生产密钥只走 ACA secret → 环境变量。

### 3.2 可选：ACR Basic（`USE_ACR=true`）

```bash
./deploy/azure/build.sh --registry <acr-name> --tag v7.1.0
```

脚本用 `az acr build` 在 Azure 侧构建，本机无需 Docker。ACR 约 $5/月，非必要不建。

## 4. Neon 连接串

Neon Console → Connect → 勾选 **Pooled connection**（主机带 `-pooler`），复制连接串：

```text
postgresql://<user>:<pass>@ep-xxx-pooler.<region>.aws.neon.tech/neondb?sslmode=require
```

- 必须 `sslmode=require`（deploy.sh 缺失会自动补）；
- ACA 多副本/缩到 0 时用 **pooled** 端点，避免直连数打满；
- Neon Free 会休眠，冷启动首请求可能慢 1-2s，灰度可接受。

## 5. 部署

```bash
export NEON_DATABASE_URL='postgresql://...-pooler.../neondb?sslmode=require'
export PIVOTPATH_ADMIN_TOKEN="$(openssl rand -hex 24)"   # 也可省略让脚本生成并打印一次

# 公开 GHCR
./deploy/azure/deploy.sh \
  --resource-group pivotpath-rg --location eastus \
  --image ghcr.io/<owner>/pivotpath:v7.1.0

# 可选：Azure OpenAI / Tavily / DeepSeek / 智谱（只在传了才注入 secret）
export AZURE_OPENAI_ENDPOINT='https://<resource>.openai.azure.com'
export AZURE_OPENAI_API_KEY='<key>'
export AZURE_OPENAI_DEPLOYMENT='<deployment-name>'
export AZURE_OPENAI_API_VERSION='2024-10-21'
export TAVILY_API_KEY='<key>'
export DEEPSEEK_API_KEY='<key>'
export ZHIPU_API_KEY='<key>'          # 当前默认工作流绑定 zhipu，建议配置
```

脚本流程：资源组 → `az acr build`（仅 USE_ACR）→ `az deployment group create` →
输出 `containerAppFQDN` → 轮询 `https://<fqdn>/api/health` 直到 200。

常用开关：

| 参数 | 默认 | 说明 |
|---|---|---|
| `--image` | GHCR 占位/推导 | 完整镜像地址 |
| `--push-image` | false | 先 `docker buildx --push` 再部署 |
| `--use-acr` / `--acr-name` | false | 建/用 ACR Basic + `az acr build` |
| `--registry-username/--registry-password` | 空 | 私有 GHCR（PAT `read:packages`） |
| `--min-replicas/--max-replicas` | 0 / 3 | 灰度缩容策略 |
| `--what-if` | false | 只做 what-if，不部署 |

也可以用 Bicep 直接部署（CI/其他流水线）：

```bash
az deployment group create -g pivotpath-rg \
  -f deploy/azure/main.bicep \
  --parameters image=ghcr.io/<owner>/pivotpath:v7.1.0 \
               databaseUrl="$NEON_DATABASE_URL" \
               adminToken="$PIVOTPATH_ADMIN_TOKEN"
```

## 6. Bicep 资源清单

`deploy/azure/main.bicep`（`targetScope = resourceGroup`）：

1. `Microsoft.OperationalInsights/workspaces` — `<app>-logs`
2. `Microsoft.ContainerRegistry/registries` — **仅 `createACR=true`**，Basic，admin 凭据供 ACA 拉取
3. `Microsoft.KeyVault/vaults` — RBAC + soft delete，预留密钥轮换/审计
4. `Microsoft.App/managedEnvironments` — Consumption，日志接 Log Analytics
5. `Microsoft.App/containerApps` — external ingress 8080，`minReplicas=0`，`maxReplicas=3`，
   health probes（Startup/Readiness/Liveness 均 `/api/health`），CPU 0.5 / 1Gi

**不包含** `Microsoft.DBforPostgreSQL/*`：数据库在 Neon，模板只接收 `DATABASE_URL` secret。

### 环境变量 / secret

| 名称 | 类型 | 说明 |
|---|---|---|
| `DB_DRIVER` | env | 固定 `postgres` |
| `DATABASE_URL` | secret | Neon pooled 连接串（`sslmode=require`） |
| `PIVOTPATH_ADMIN_TOKEN` | secret | 后台 Bearer token |
| `PIVOTPATH_ADDR` | env | `:8080` |
| `PIVOTPATH_CONFIG` | env | `/app/config` |
| `PIVOTPATH_DATA` | env | `/tmp/pivotpath-data`（临时 SQLite 回退） |
| `TAVILY_API_KEY` | secret（可选） | AI 岗位源发现 |
| `DEEPSEEK_API_KEY` | secret（可选） | 回退 provider |
| `ZHIPU_API_KEY` | secret（可选） | 默认工作流绑定 |
| `AZURE_OPENAI_ENDPOINT` | env | `https://<resource>.openai.azure.com` |
| `AZURE_OPENAI_API_KEY` | secret（可选） | Azure OpenAI key（走 `api-key` 头） |
| `AZURE_OPENAI_DEPLOYMENT` | env | Azure 部署名（条目 `model` 优先） |
| `AZURE_OPENAI_API_VERSION` | env | 默认 `2024-10-21` |

输出：`containerAppFQDN`、`containerAppName`、`resourceGroupName`、`registryServer`、
`acrLoginServer`、`keyVaultUri`、`databaseDriver`。

## 7. Azure OpenAI 接入（可选）

代码已内置 `azure_openai` provider（`server/internal/llm/azure_openai.go`），与 OpenAI 兼容
链路复用流式/非流式解析、usage、截断检测、退避与留证日志；差异只有：

- URL：`/openai/deployments/<deployment>/chat/completions?api-version=<version>`
- Header：`api-key: <key>`（**不是** `Authorization: Bearer`）
- `model` 字段：Azure 部署名（部署名可与底层模型名不同）
- 流式：同样 `stream:true` + `stream_options.include_usage`

后台配置两种方式：

1. **环境变量**（推荐）：ACA 已注入 `AZURE_OPENAI_ENDPOINT/API_KEY/DEPLOYMENT/API_VERSION`；
   在 `/admin` → 模型库编辑 `azure-openai-*` 条目，`provider=azure_openai`，
   `model` 填 Azure 部署名，接入点/密钥留空即可走环境变量。
2. **条目级/DB 模型库**：`provider=azure_openai`、`base_url=https://<resource>.openai.azure.com`、
   `model=<deployment>`、`api_key_env=AZURE_OPENAI_API_KEY`（或直接填 key）。
   DB 条目（`wf_models`）同字段，工作流节点/全局默认可直接绑定。

不硬编码默认 provider：未绑定 `azure_openai` 时继续走现有 `zhipu`/`deepseek` 配置。
Azure 限流/不可用时按现有配置回退（工作流绑定优先级不变）。

## 8. 验证、运维、回滚

```bash
FQDN=$(az deployment group show -g pivotpath-rg -n <deploy-name> \
  --query 'properties.outputs.containerAppFQDN.value' -o tsv)
curl -fsS "https://$FQDN/api/health"
curl -fsS "https://$FQDN/api/version"
TOKEN='<PIVOTPATH_ADMIN_TOKEN>'
curl -fsS -H "Authorization: Bearer $TOKEN" "https://$FQDN/api/admin/config/catalog" | head
```

- 日志：`az containerapp logs show -g pivotpath-rg -n pivotpath-app --tail 100`
- 副本：`az containerapp revision list -g pivotpath-rg -n pivotpath-app -o table`
- 更新镜像：重跑 `deploy.sh --image ghcr.io/<owner>/pivotpath:<new-tag>`（Bicep 生成新 revision）
- 缩容/扩容：`--min-replicas 1`（工作时段防冷启动）或 `--max-replicas 5`
- 回滚：`az containerapp revision activate` 上一个 revision，或重跑 deploy.sh 指向旧 tag
- 私有 GHCR PAT 轮换：GitHub → Settings → Developer settings → PAT 重新签发 `read:packages`，
  重跑 `deploy.sh --registry-username <user> --registry-password <new-pat>`；旧 PAT 立即吊销
- Key Vault：模板只创建 vault（RBAC）。如需把 secret 迁入 KV，给 ACA 托管身份授
  `Key Vault Secrets User`，再把 ACA secret 改为 `keyVaultUrl` 引用；轮换时两处同步
- **不要**把 `/admin` 暴露公网：接入层加 IP allowlist / Front Door WAF（后续项）

## 9. 静态验证（无 Azure 凭据时）

```bash
bicep build deploy/azure/main.bicep --outfile /tmp/main.json
# 或
az bicep build --file deploy/azure/main.bicep --outfile /tmp/main.json

bash -n deploy/azure/deploy.sh deploy/azure/build.sh
cd server && go test ./... && go vet ./internal/llm ./internal/config
```

本次交付未真实 `az deployment group create`（无 Azure 凭据/订阅），Bicep 通过 `bicep build`
静态编译；GHCR 公开镜像、Neon、ACA 的端到端验证需在真实订阅执行。

## 10. 已知限制（灰度期）

- **配置热更不跨副本**：`server.json` / `prompts` 随镜像发布；后台保存写到容器本地 `/app/config`，
  ACA 重建或扩到多副本后不共享。灰度期建议「改配置 → 重新构建镜像/新 revision」；后续把配置中心
  迁到 DB 或 Azure Blob（不在本次范围）。
- **SQLite 回退不持久**：`/tmp/pivotpath-data` 仅用于未接 Postgres 时的本地/应急启动，容器重建即丢；
  生产必须设置 `DATABASE_URL`（本模板已强注入）。
- **后台模型库行内「试发」按钮**：它走简化的 Bearer 探测（`httpapi.testModel`），不识别 Azure 的
  `api-key`/部署路径；Azure 条目请用「试发台」（`llm.Probe`）或工作流节点验证。本次按范围未改
  `httpapi` 探测代码。
- **Azure OpenAI 需订阅配额**：模型/部署名以 Azure Portal 实际部署为准；`api-version` 默认
  2024-10-21，特殊区域/预览版按后台或 `AZURE_OPENAI_API_VERSION` 覆盖。
- **未做**：自定义域名/TLS 绑定（用 ACA 默认 `*.azurecontainerapps.io`）、WAF/IP allowlist、
  Azure OpenAI 自动故障转移（沿用现有工作流绑定/回退配置）。


## 9. 首次迁移顺序（必须）

1. ACA 先以空 Neon 启动：服务端迁移 58 条 + 创建 `wf_*` 运行时表；
2. 本机跑：

```bash
cd server
go run ./cmd/pgimport -sqlite ../onekey/data/pivotpath.db -pg "$NEON_DATABASE_URL" -truncate
```

3. 确认行数/checksum；再重启 ACA revision（或等下次请求）；
4. 若 `pgimport` 提示 `skip missing target table`，说明服务端还没启动过，先启动一次再重跑。

## 10. 自定义域名

1. ACA 默认 FQDN：`<app>.<env>.azurecontainerapps.io`；
2. `az containerapp hostname add -g <rg> -n <app> --hostname www.notetooffer.com`；
3. 按输出在域名 DNS 加 CNAME `www` → ACA FQDN（以及要求的 TXT 验证）；
4. `az containerapp hostname bind -g <rg> -n <app> --hostname www.notetooffer.com --environment <env> --validation-method CNAME`；
5. 等待托管证书签发，`curl -I https://www.notetooffer.com/api/health` 200。
