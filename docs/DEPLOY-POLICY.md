# 部署策略（强制）

> **仓库（r130 起）**：`https://github.com/NoteToOffer/NoteToOffer`（私有→公开迁移已完成）
> **镜像**：`ghcr.io/notetooffer/pivotpath-app:latest`（私有包）
> **ACA 拉取凭据**：`az containerapp registry set --server ghcr.io --username NoteToOffer --password <PAT>`
> **PAT 需要 scopes**：`repo` + `workflow` + `write:packages`
> 旧仓库 `jack15710/NoteToOffer` 仅作归档，不再部署。

> 生效：r128 起。违反即视为部署事故。

## 铁律

**禁止使用 Azure Container Registry（ACR）。**

ACR Basic 约 $5/月且**从创建那一刻开始计费**，本项目长期处于低使用量，绝不允许为"构建镜像"引入固定月费。

## 唯一允许的构建与分发路径

```
GitHub 私有仓库（jack15710/NoteToOffer）
        │  push main / 手动 workflow_dispatch
        ▼
GitHub Actions：.github/workflows/ghcr.yml
  · Go 1.23 编译 linux/amd64 二进制
  · Docker build（deploy/Dockerfile，镜像内只放二进制 + config）
  · 推送 ghcr.io/<owner>/pivotpath:latest 与 :<sha>
        ▼
Azure Container Apps（消费计划，min=0 → 闲时 $0）
  从 ghcr.io 拉取；如包为私有，需给 ACA 配只读凭据或把包设为 Public
```

## 部署命令（不传 --use-acr）

```bash
./deploy/azure/deploy.sh \
  --resource-group notetooffer-rg \
  --location eastus \
  --image ghcr.io/jack15710/pivotpath:latest
```

`deploy.sh` 的 `--use-acr` 分支**保留但禁用**：脚本会在检测到该参数时退出并提示本策略。

## 运行环境变量（ACA secrets）

必需：
- `DATABASE_URL`（Neon pooled，sslmode=require）
- `DB_DRIVER=postgres`
- `PIVOTPATH_ADMIN_TOKEN`
- `PIVOTPATH_SECRET_KEY`
- `DEEPSEEK_API_KEY`

可选：
- `RESEND_API_KEY`（邮箱验证）
- `APPLE_*`（内购收据校验）
- `tesseract` 语言包（发帖截图 OCR；不装则走人工审核）

## 成本基线（低使用量）

| 资源 | 月成本 |
|---|---|
| Azure Container Apps | $0（闲时缩容） |
| Neon Postgres 免费档 | $0 |
| GitHub Actions（私有仓库 2000 分钟/月） | $0 |
| GHCR（公开包） | $0 |
| Cloudflare DNS | $0 |
| **合计** | **≈ 域名费用** |

## 历史教训

r128 曾用 `--use-acr` 部署，创建 ACR Basic 并产生计费（约 $0.02/小时）。虽然金额小，但属于**策略性错误**：用固定月费换取一次性构建能力不划算。此后一律走 GHCR。
