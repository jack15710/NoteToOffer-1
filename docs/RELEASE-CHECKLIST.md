# 上线行动清单（r128）

> 目标：ACA + Neon 部署 → TestFlight 内测。
> 状态标记：⬜ 待办 / 🔄 进行中 / ✅ 完成

## A. 账号与权限（仅账号所有者可操作）

| # | 项 | 状态 | 说明 / 阻塞 |
|---|---|---|---|
| A1 | Apple Developer Program | ✅ | Team ID `F63X76PCN2` |
| A2 | App Store Connect 创建 App | ⬜ | Bundle ID 必须为 `com.notetooffer.app`；否则上传报"无 App 记录" |
| A3 | App Store Connect API Key | ⬜ | `.p8` 文件 + Key ID + Issuer ID；用于命令行上传 |
| A4 | Azure 订阅可登录 | ✅ | 订阅 `user05-sub01`，租户 `highstar2026.onmicrosoft.com` |
| A5 | Neon 项目（US East） | ⬜ | 需 `DATABASE_URL`（含 `sslmode=require`） |
| A6 | Cloudflare DNS 管理权 | ⬜ | `notetooffer.com`；需添加 `CNAME api` + `TXT asuid.api` |
| A7 | GitHub 私有仓库（可选） | ⬜ | 仅走 GHCR 镜像分发时需要 |

## B. 密钥与令牌

| # | 变量 | 获取方式 | 状态 |
|---|---|---|---|
| B1 | `PIVOTPATH_ADMIN_TOKEN` | `openssl rand -hex 24` | ⬜ |
| B2 | `PIVOTPATH_SECRET_KEY` | `openssl rand -hex 32` | ⬜ |
| B3 | `DEEPSEEK_API_KEY` | 已有 | ⬜ 待注入 ACA |
| B4 | 其他模型 key | 按 `wf_models.api_key_env` | ⬜ 可选 |
| B5 | `RESEND_API_KEY` | Resend 后台 | ⬜ 邮箱验证用 |
| B6 | `APPLE_ISSUER_ID` / `APPLE_KEY_ID` / `APPLE_PRIVATE_KEY` / `APPLE_BUNDLE_ID` / `APPLE_IAP_PRODUCTS` | ASC | ⬜ 支付轮次 |
| B7 | APNs Key | Developer 后台 | ⬜ 推送时 |

## C. 部署步骤（执行者：工程侧）

1. `az provider register -n Microsoft.App --wait`（一次性）
2. 创建资源组：`az group create -n notetooffer-rg -l eastus`
3. 构建并推送镜像（GHCR 或 `az containerapp up --source server`）
4. 部署：`./deploy/azure/deploy.sh --resource-group notetooffer-rg --location eastus --image <image>`
5. 注入环境变量：`DATABASE_URL`（Neon）、`DB_DRIVER=postgres`、B1/B2/B3/B5
6. 迁移数据：`go run ./cmd/pgimport -sqlite onekey/data/pivotpath.db -pg "$DATABASE_URL" -truncate`
7. 绑定域名：
   - `az containerapp hostname add ... --hostname api.notetooffer.com`
   - DNS 添加 `CNAME api` → FQDN、`TXT asuid.api` → 验证值
   - `az containerapp hostname bind ... --validation-method CNAME`
8. 验收：`https://api.notetooffer.com/api/health` → 200

## D. iOS 侧

| # | 项 | 状态 | 说明 |
|---|---|---|---|
| D1 | Bundle ID 改名为 `com.notetooffer.app` | ✅ | 已提交 `841cebe` |
| D2 | `PPAPIBaseURL = https://api.notetooffer.com` | ✅ | 工程已配 |
| D3 | App 图标 1024×1024（无透明） | ⬜ | 上传前必须有 |
| D4 | 隐私政策 URL | ⬜ | 外测/提审必需 |
| D5 | 支持 URL | ⬜ | 提审必需 |
| D6 | 出口合规（仅系统加密） | ⬜ | 每次上传勾选 |
| D7 | TestFlight 上传 | ⬜ | 需 A2 + A3 |

## E. 服务器可选

| # | 项 | 状态 | 说明 |
|---|---|---|---|
| E1 | `tesseract` + `chi_sim` 语言包 | ⬜ | 发帖截图 OCR；不装则全走人工审核 |
| E2 | Neon (`DB_DRIVER=postgres`) | ⬜ | 替代 SQLite（ACA 无持久盘） |

## 阻塞链

```
A4 ✅ ─┐
A5 ⬜ ─┼──→ ACA 部署 ──→ C(DNS) ──→ App 可连 api.notetooffer.com
B1-B3 ─┘
A2 ⬜ ──→ A3 ⬜ ──→ TestFlight 上传 ──→ 真机安装
```

## 当前建议顺序

1. **A5（Neon）** + **B1/B2**（生成）→ 我可立即部署 ACA
2. 部署成功后 **A6（DNS）** → 服务可访问
3. **A2 + A3** → 上传 TestFlight
