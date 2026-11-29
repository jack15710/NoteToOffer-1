# Web 代理同步 · r132（后端已上线）

> 线上后端：`https://api.notetooffer.com`，镜像 `56cbb4d`
> 仓库：`https://github.com/NoteToOffer/NoteToOffer`（CI 自动构建）

## 一、已上线、可直接用

| 能力 | 接口/变化 |
|---|---|
| 匿名快检 | `POST /api/public/quick-check`（规则引擎，不调模型） |
| 专业线 units | `GET /api/resume/reviews/{id}/units` |
| **学生线 units（新）** | `GET /api/student/resume/v2/reviews/{id}/units`（字段同专业线，非 owner 404） |
| **学生线修复** | 创建评审的 500 已修（Postgres 歧义），现在 202 正常 |
| 方向闸门 | **确定性实现，不依赖模型**：多方向 → `multiple`；中文无分隔也能拆（产品经理市场营销）；乱码 → `invalid` |
| 注册赠礼 | 新账号 `credits.align = 1` |
| **Promo 上传** | >60KB 返回 **413 `PAYLOAD_TOO_LARGE`**，提示「截图过大（上限 60KB）」 |
| **Creem 结账（新）** | `POST /api/billing/creem/checkout {"plan":"standard_monthly"}` → `{checkout_url}` |
| **Creem webhook（新）** | `POST /api/webhook/creem`（已上线，签名校验，无签名 401） |
| 手改持久化 | `POST /api/resume/rewrites/{id}/edit {"edits":[{"from","to"}]}` |

## 二、你要改的四件事

### 1. Promo 上传压缩到 60KB
ACA 入口硬限制 64KB，服务端 60KB 就拦。
- 压缩：最长边 ≤1200px，JPEG quality 0.6，目标 <55KB
- 显示服务端 413 的 message，不要吞掉
- 上传前若超限，先在客户端提示「截图过大，正在压缩…」

### 2. 学生线接入
- 换用 `GET /api/student/resume/v2/reviews/{id}/units`
- 学生/毕业 0–2 年入口从 Soon 改为可用
- 其余流程与专业线同构（submit → generate → rewrites/{id}/export）

### 3. 编辑器手改必须落库
生成后的手动编辑走：
```http
POST /api/resume/rewrites/{id}/edit
{"edits":[{"from":"原文精确片段","to":"新文本"}]}
```
- ≤20 条，每条 ≤600 字符
- `from` 匹配不到 → 422（前端要提示"这段已被修改，请刷新"）
- 成功后导出 PDF/DOCX 才会包含手改

### 4. Creem 订阅
```http
POST /api/billing/creem/checkout   (Bearer)
{"plan":"standard_monthly"}
→ {"checkout_url":"https://creem.io/test/checkout/..."}
```
- 前端直接 `window.location = checkout_url`
- 支付成功后回 `CREEM_SUCCESS_URL`（默认 `https://app.notetooffer.com/success`）——建议建这个页面
- 订阅状态：服务端写 `entitlements`，`tier` 变 `standard` 后导出 402 自动消失
- 未配置时返回 503 `BILLING_NOT_CONFIGURED`，UI 要显示"支付暂不可用"

## 三、暂不可用（别做）

| 项 | 原因 |
|---|---|
| 真实邮箱注册 | Resend 域名未验证，`delivery:"log"` |
| Turnstile 校验 | 服务端 Secret 未启用（等 Site Key 部署后开） |

## 四、仓库与提交

- 直接推到 `NoteToOffer/NoteToOffer` 的 `main`（若仍无权限，继续 fork + PR，我来合并）
- 禁止把密钥写进仓库
- 契约文件 `docs/API-CONTRACT.md` 已更新到 r132，改动前先读
