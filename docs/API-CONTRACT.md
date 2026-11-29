# API 契约 · v1

> **这个文件是 iOS / 后端 / Web 三方共享的接口真值。**
> 开发前先读它；改了接口必须在**同一个提交**里更新它。
> 破坏性变更需 owner 批准并在下方变更记录标注 `BREAKING`。

## 变更记录

| 日期 | 变更 | 类型 | 影响 |
|---|---|---|---|
| 2026-11-29 | 建立契约，登记现有接口 | 初始化 | — |
| 2026-11-29 | 新增 `POST /api/public/quick-check`（**已实现，STABLE**） | 增量 | Web 匿名快检 |
| 2026-11-29 | 新增 `GET /api/resume/reviews/{id}/units`（**已实现，STABLE**） | 增量 | Web 三栏编辑器 |
| 2026-11-30 | Web v1 联调修正：`auth/me`、`send-code`、review 响应为扁平结构；quick-check 实际仅接受 JSON；history export 实际为 text/plain | 文档修正（未改后端） | Web |
| 2026-11-30 | 新增 DRAFT 提案：鉴权 Turnstile、编辑器 units 持久化、评审结果 PDF/DOCX 导出、CORS 允许 | DRAFT | 待后端实现 |
| 2026-11-30 | Web v1 客户端实现记录（见 §8.7） | 实现记录 | Web |
| 2026-11-30 | P1 接口登记（面试/教练/随记/岗位）+ Creem DRAFT（见 §九） | 增量/ DRAFT | Web P1 |
| 2026-11-30 | Web 上线 Cloudflare Pages；导出链路改 submit→generate→rewrite export；域名 app.notetooffer.com | 部署/文档修正 | Web |
| 2026-11-29 | 新增 `GET /api/public/role-keywords/{slug}`（**已实现，STABLE**） | 增量 | 程序化 SEO 页面 |

## 规则（四条）

1. 接口任何变化（路径、字段、错误码、鉴权）必须同提交更新本文件，否则不合并。
2. 每个接口带 `status`：`DRAFT`（可开始对接）/ `STABLE`（冻结）/ `DEPRECATED`（将下线）。
3. 删除字段、改结构 = **BREAKING**：需 owner 同意 + 版本号 +1，并在变更记录标红。
4. 新增接口或新增可选字段 = 增量：只需登记，无需通知。

## 归属

| 目录 | 负责人 |
|---|---|
| `server/` | 后端 owner |
| `ios/` | 后端 owner |
| `web/` | Web 开发 |
| `docs/API-CONTRACT.md` | 双方共同维护 |

Web 发现缺接口 → 在本文件加一条 `DRAFT` 提案，由后端实现并改 `STABLE`。**不要直接改 `server/`。**

---

## 公共约定

| 项 | 值 |
|---|---|
| Base URL | `https://api.notetooffer.com` |
| 鉴权 | `Authorization: Bearer <access_token>` |
| 内容类型 | `application/json`；上传用 `multipart/form-data` |
| 成功体 | `{"ok":true,"data":{...}}` |
| 错误体 | `{"ok":false,"error_code":"CODE","message":"人话"}` |
| 幂等 | 写操作传 `idempotency_key`（字符串，客户端生成） |
| 时间 | ISO-8601 UTC |
| 分页 | 目前接口均为有限列表，未分页 |

常见错误码：`VALIDATION_FAILED` `NOT_FOUND` `UNAUTHORIZED` `CONFLICT` `QUOTA_EXCEEDED` `INTERNAL`。

---

# 一、鉴权

## POST /api/auth/register
- **status**: STABLE
- auth: none
- req: `{email, code, username, password, device}`
- res 201: `{data:{tokens:{access_token, refresh_token}, account:{id,email,...}}}`
- 说明：`code` 为邮箱验证码（先调 `/api/auth/email/send-code`）；密码需含大写与数字（弱密码返回 `PASSWORD_WEAK`）。

## POST /api/auth/email/send-code
- **status**: STABLE
- auth: none
- req: `{email, purpose:"register"|"bind"}`（`purpose` 必填，缺省会被拒）
- res 200: `{data:{ok, sent, delivery, expires_in, debug_code?}}`
- 说明：`debug_code` 仅在 `AUTH_VERIFY_DEV=1` 且未配置邮件通道时返回。

## POST /api/auth/login
- **status**: STABLE
- auth: none
- req: `{email, password, device}`
- res 200: `{data:{tokens:{...}, account:{...}}}`

## POST /api/auth/refresh
- **status**: STABLE
- auth: none
- req: `{refresh_token}`
- res 200: `{data:{tokens:{access_token, refresh_token}}}`

## POST /api/auth/logout
- **status**: STABLE
- auth: Bearer

## GET /api/auth/me
- **status**: STABLE
- auth: Bearer
- res: `{data:{id,email,username,...}}`（account 视图直接在 `data` 上，**不是** `data.account`）
- 已知缺陷（r129 HEAD）：`Authenticate` 的 SQL 未加载 `username` / `email_verified_at`，因此本接口会把已验证账号显示成未验证；`requireVerifiedAuth` 也会误拦邮箱账号。Web 用登录/注册返回的 account 缓存补齐展示字段，但无法绕过服务端拦截。

## POST /api/auth/device
- **status**: STABLE
- auth: none
- req: `{device_id}`（32 位 hex）
- res 200: `{data:{account:{...}, tokens:{...}}}`
- 说明：iOS 的免注册游客态；Web 可用于"先体验后注册"。

---

# 二、简历与评审（普通线）

## POST /api/resume/snapshots
- **status**: STABLE
- auth: Bearer
- req: `{text}`（纯文本简历）
- res 200: `{data:{snapshot_id, source_history_id, cleaned_text}}`

## GET /api/resume/snapshots/{id}
- **status**: STABLE
- auth: Bearer
- res: `{data:{snapshot:{...}}}`

## POST /api/resume/direction-check
- **status**: STABLE
- auth: Bearer
- req: `{text}`（用户输入的方向原文）
- res 200:
```json
{"data":{
  "kind":"single|multiple|unclear|invalid",
  "directions":[{"raw":"","normalized_title":"","level":"entry|mid|senior","confidence":"high|medium|low"}],
  "needs_choice":true,
  "normalized_title":"",
  "note":""
}}
```
- 说明：`kind=single` 才可直接提交；其余必须让用户**强制单选**后才能创建评审。`normalized_title` 同时用作目标岗位与 headline 建议。

## POST /api/resume/reviews
- **status**: STABLE（**冻结，不得改结构**，iOS 共用）
- auth: Bearer
- req:
```json
{"snapshot_id":"","target_role":"","jd_text":"","company_name":"",
 "kind":"full|align|diag","report_language":"en","resume_language":"en",
 "output_language":"en","confirm_similar":false,"idempotency_key":""}
```
- res 202: `{data:{review_id, status:"queued", estimated_seconds}}`
- res 200（相似简历）: `{data:{requires_confirmation:true, similar_to:{...}}}`
  - 客户端确认后用**同一个 `idempotency_key`** + `confirm_similar:true` 重发
- 语义：
  - `kind=full` 扣评审配额；`diag` 扣诊断配额；**`align` 扣"对齐"配额（不是评审次数）**
  - 失败时服务端自动退还对应配额

## GET /api/resume/reviews/{id}
- **status**: STABLE
- auth: Bearer
- res: `{data:{review_id,status:"queued|running|done|failed",kind,...,scorecard,findings,questions,revision_operations,keyword_plan,...}}`
- 说明：实际响应是**扁平结构**（review 字段 + P1 输出字段同层）；旧文档的 `{review,output}` 为草案。P1 输出为 schema 4.3，**结构由后端保证，Web 只读不改**；Web 同时兼容扁平与嵌套两种形状。

## POST /api/resume/reviews/{id}/generate
- **status**: STABLE
- auth: Bearer
- 说明：创建后触发执行（部分部署形态由服务端自动执行，Web 建议创建后直接轮询）。

## POST /api/resume/reviews/{id}/submit
- **status**: STABLE
- auth: Bearer
- 说明：提交补充信息后继续。

## GET /api/resume/reviews/{id}/units  ← 新增（已实现）
- **status**: STABLE
- auth: Bearer
- res:
```json
{"data":{"units":[{"id":"R001","kind":"paragraph|heading|entry_heading|bullet|skills|education","section":"experience","text":"..."}]}}
```
- 用途：**三栏编辑器的数据源**。块的 `id` 即 P1 的 `target_source_id`。

## GET /api/resume/history
- **status**: STABLE
- auth: Bearer
- res: `{data:{versions:[{id,title,created_at,...}]}}`

## 导出正确链路（重要）

Web 不需要新的"评审级导出"接口，现有链路即可：

```
POST /api/resume/reviews/{id}/submit   {approved_revision_ids:[...], confirmations:[], user_text:{}}
  → 200 {submission_id, approved_count, needs_info_count}
POST /api/resume/reviews/{id}/generate {submission_id, template_id, resume_language}
  → 202 {rewrite_id, status, quota_counted}
GET  /api/resume/rewrites/{id}         （轮询到 done/failed）
GET  /api/resume/rewrites/{id}/export?format=pdf|docx&template_id=tXX
  → 文件流；**需要 standard 会员**，否则 402 PAYWALL_REQUIRED
```

注意：`GET /api/resume/history/{id}/export` 只产出 `.txt`，不要用它做 PDF/DOCX。

## GET /api/resume/history/{id}/export
- **status**: STABLE（**实际行为与路径名不符，见下**）
- auth: Bearer
- query: `format=pdf|docx`（**当前实现忽略该参数**）
- res: 当前为 `text/plain` 附件（`.txt`），不是 PDF/DOCX
- 说明：服务端 PDF/DOCX 渲染只在 `GET /api/resume/rewrites/{id}/export?format=pdf|docx`（standard tier）。Web 的正确导出链路见 §8.4；**不要用 history export 做 PDF/DOCX**。

---

# 三、学生线

> 学生线与普通线**数据、配额、提示词完全独立**。学生/毕业 0–2 年走这条。

## POST /api/student/resume/v2/snapshots
- **status**: STABLE
- auth: Bearer
- req: `{text}`
- res: `{data:{snapshot_id,...}}`

## POST /api/student/resume/v2/parse
- **status**: STABLE
- auth: Bearer
- req: `{text, language?}`
- res: `{data:{sections:[...], contact:{...}, ...}}`
- 说明：结构化解析（教育、项目、联系信息）；Web 的"自动填充"可用它。

## POST /api/student/resume/v2/reviews
- **status**: STABLE
- auth: Bearer
- req: 同普通线（`target_role` 必填）
- res 202: `{data:{review_id,status,estimated_seconds}}`

## GET /api/student/resume/v2/reviews/{id}
- **status**: STABLE
- auth: Bearer
- res: 同普通线形状；`output` 为 `P1_STUDENT_*` 的输出。

## POST /api/student/resume/v2/reviews/{id}/generate
## POST /api/student/resume/v2/reviews/{id}/submit
- **status**: STABLE

## GET /api/student/resume/v2/history
## GET /api/student/resume/v2/history/{id}/export
- **status**: STABLE

---

# 四、推广

## GET /api/promo/me
- **status**: STABLE
- auth: Bearer
- res:
```json
{"data":{"invite_code":"ABC123",
 "credits":{"align":0,"direction":0,"coach":0},
 "grants":[{"type":"align","amount":5,"source":"invite_download","created_at":""}],
 "codes_used":0,"pending_claims":0}}
```

## POST /api/promo/code/redeem
- **status**: STABLE
- auth: Bearer
- req: `{code}`
- res 200: `{data:{ok:true, granted:{align:5,direction:5,coach:10}}}`
- 错误：`409 CODE_ALREADY_USED` 每个账号终身只能用一个码；用自己的码 → 400

## POST /api/promo/claim/post
- **status**: STABLE
- auth: Bearer
- req: `multipart/form-data`
  - `images[]`（1–6 张，字段名兼容 `images`）
  - `platform`: `reddit|tiktok|x|xiaohongshu|other`
  - `note?`
- res: `{data:{ok:true,status:"queued",claim_id}}`
- 说明：进人工审核队列；通过后由后台发放权益。

---

# 五、账号

## DELETE /api/account
- **status**: STABLE
- auth: Bearer
- res: `{data:{ok:true, deleted_at, grace_days:30}}`
- 说明：软删 + 匿名化 + 清业务表；前端必须二次确认（输入"删除"）。

---

# 六、待实现（DRAFT）

## POST /api/public/quick-check  ← 新增（已实现）
- **status**: STABLE
- auth: none（**必须**带 Turnstile token）
- req: `application/json`（**当前实现不支持 multipart / 文件上传**）
  - `resume_text`（必填，≥80 字符）
  - `jd?`（可选，用于关键词覆盖）
  - `cf_token`（Turnstile；`TURNSTILE_SECRET` 未配置时允许空）
- 说明：PDF/DOCX 由 Web 在浏览器提文本（pdf.js / mammoth），只提交 `resume_text`；文件本身不上传。
- res:
```json
{"data":{
  "score":62,
  "parse":{"ok":true,"words":461,"pages":1,"warnings":["检测到双栏排版"]},
  "structure":{"ok":false,"issues":["缺少标准章节名: Skills","3 条要点超过 40 词"],"sections_found":3,"bullets":8},
  "keywords":{"coverage":0.38,"missing_top":["A/B testing","SQL","roadmap"]}
}}
```
- 约束：
  - **不调模型**、**不落库**、结果 24h 内不保留
  - 限流：同 IP 20 次/10 分钟（Cloudflare 规则）
  - 错误：`403` 人机校验失败、`429` 限流（同 IP 20 次/10 分钟，内存计数）
- 实测：正常英文简历 + JD → `score=84`、`coverage=0.56`、`missing_top=[management, ai/ml, stakeholder, leadership]`

## GET /api/public/role-keywords/{slug}  ← 新增（已实现）
- **status**: STABLE
- auth: none
- res:
```json
{"data":{"role_slug":"product-manager","role_title":"Product Manager","sample_size":1,
 "terms":[{"term":"product roadmap","freq":1,"pct":1.0}],
 "min_sample_for_indexing":20}}
```
- 数据来源：聚合历史评审的 `generated_jd`（角色画像），按角色族统计术语频率
- 重建：`POST /api/admin/role-keywords/rebuild`（admin）
  - 响应：`{review_roles, job_roles, postings_scanned}`
  - 数据源两个：`role_keyword_stats`（评审生成 JD，样本小）与 `job_role_keywords`（岗位语料，样本大，**优先**）
  - 岗位语料实测：8,266 条 JD → 442 个角色族（software-engineer 样本 346）
- **建站规则**：`sample_size >= min_sample_for_indexing` 才允许生成程序化页面，否则返回 404 / noindex

## 注册赠礼（无新接口）
- **status**: DRAFT（行为约定）
- 账号首次注册成功 → 写入 1 次 `align` 权益，幂等键 `signup:align:<account_id>`
- Web 通过 `GET /api/promo/me` 的 `credits.align` 观察是否到账

---

# 七、Web 侧注意事项

1. **不要改 `/api/resume/reviews` 的请求/响应结构**——iOS 正在用。
2. P1 `output` 的字段是 schema 4.3，**只读**；要新字段走新增接口。
3. 时间字段一律 UTC，展示时前端转本地时区。
4. 上传图片要压到 ≤1600px、JPEG 质量 0.75（与 iOS 一致），避免服务端解析失败。
5. 轮询评审：5 秒一次，最长 30 分钟，`done|failed` 停止。
6. **Web 面试仅文字**：答题走文本轨；不要调用 `audio_b64` / live 轨道（语音面试只存在于 iOS）。


---

# 八、Web v1 联调记录与 DRAFT 提案（2026-11-30）

> 结论先行：**线上 `api.notetooffer.com` 仍是旧版（v7.1.0），r129 的四个 Web 关键接口返回 404**。Web 按本契约开发，联调用本地 HEAD 后端；上线前必须把 `server/` HEAD 部署到 ACA（GHCR 路径，禁止 ACR）。

## 8.1 部署/环境状态

| 项 | 实测 | Web 处理 |
|---|---|---|
| `POST /api/public/quick-check` | 线上 404；本地 HEAD 200 | 契约开发；本地上联调通过 |
| `GET /api/resume/reviews/{id}/units` | 线上 404；本地 HEAD 200 | 同上 |
| `POST /api/resume/direction-check` | 线上 404；本地 HEAD 200（无 LLM key 时降级 `unclear`） | 方向闸门按契约实现；后端未部署时无法开始评审 |
| `GET /api/promo/me` | 线上 404；本地 HEAD 200 | 页面显示“credit balance unavailable”，不阻塞免费完整评审 |
| CORS | 线上无 CORS 响应头 | Web 全部走同源 `/api/*`（next-on-pages worker rewrite / dev rewrite），不依赖 CORS |
| Web Pages | ✅ 已上线 | `https://notetooffer-web.pages.dev`；自定义域 `https://app.notetooffer.com` 已 active；`/api/health` 200，`/api/auth/login` 401 正常 |
| 注册赠礼 | 本地 HEAD 未写 `signup:align:<account_id>`，`credits.align=0` | Web 不伪造；Account 页显示真实余额并提示等待后端 |

## 8.2 DRAFT 提案 1：鉴权端点 Turnstile

**status: DRAFT**（待后端实现）

- 目标：让 `POST /api/auth/register` 与 `POST /api/auth/login` 也校验 Turnstile，而不只保护匿名快检。
- req 增量（可选字段，向后兼容）：`cf_token`（string，Turnstile response）
- 服务端：`TURNSTILE_SECRET` 已配置时必须校验；失败返回 `403 VALIDATION_FAILED`（与 quick-check 一致）。
- Web 现状：Widget 已渲染并提交 `cf_token`；后端未校验时字段被忽略。本地无 site key 时不渲染 Widget。

## 8.3 DRAFT 提案 2：编辑器 blocks 持久化

**status: DRAFT**（待后端实现）

```
PATCH /api/resume/reviews/{id}/units
auth: Bearer
req: {"units":[{"id":"R001","text":"..."}]}
res 200: {"data":{"ok":true,"updated_at":"..."}}
```

- 用途：三栏编辑器的文本编辑/应用建议结果需要落库，否则刷新或换设备会丢失。
- 约束：`id` 必须属于该 review；服务端仍需保证 `[CONFIRM: ...]` 占位符没有被静默清除（导出时二次校验）。
- Web 现状：编辑结果保存在浏览器 `localStorage`（按 review id），仅本机可见；导出预览基于本地 blocks。

## 8.4 导出链路（owner 确认 · STABLE）

**不再新增“评审级导出”接口，直接复用现有链路：**

```
POST /api/resume/reviews/{id}/submit
  req  {approved_revision_ids:[...], confirmations:[{question_id,answer}], user_text:{}}
  res  {submission_id, approved_count, needs_info_count}

POST /api/resume/reviews/{id}/generate
  req  {submission_id, template_id, resume_language}
  res  {rewrite_id, status, quota_counted}

GET  /api/resume/rewrites/{id}       # 轮询 queued/running → done|failed
GET  /api/resume/rewrites/{id}/export?format=pdf|docx&template_id=tXX
  res  文件流；非 standard 会员返回 402 PAYWALL_REQUIRED
```

- **不要用** `GET /api/resume/history/{id}/export` 做 PDF/DOCX；它只返回 `.txt`。
- Web 实现：先查 `GET /api/resume/generate/quota`（0 → 付费墙），再 submit → generate → 轮询 rewrite → export；任何一步 402 都打开付费墙。
- 免费用户的“水印预览”仍是 Web 本地 HTML 预览；真正的 PDF/DOCX 下载走上面的服务端链路，与 iOS 模板一致。
- 限制：Web 的自由编辑块（非 revision operation）尚未持久化，生成只应用用户批准的 `revision_operations` + confirmations；manual block edits 只影响本地水印预览，等 §8.3 持久化接口落地。

## 8.5 DRAFT 提案 4：注册赠礼与 CORS

- **注册赠礼**（行为约定，已有 DRAFT）：账号首次创建成功时写入一条 `promo_grants`，`type=align`、`amount=1`、幂等键 `signup:align:<account_id>`。验收方式：注册后立刻 `GET /api/promo/me`，`credits.align >= 1`。当前 HEAD 未实现，Web 无法在前端补齐。
- **CORS**（部署配置）：若 Web 改为浏览器直连 `https://api.notetooffer.com`（`NEXT_PUBLIC_API_PROXY=0`），后端需返回：
  - `Access-Control-Allow-Origin: https://app.notetooffer.com`（以及 `https://notetooffer-web.pages.dev` 预览域名）
  - `Access-Control-Allow-Headers: Authorization, Content-Type`
  - `Access-Control-Allow-Methods: GET, POST, PUT, PATCH, DELETE, OPTIONS`
  - `Access-Control-Max-Age: 86400`
  - 不要使用 `*` 与 `Access-Control-Allow-Credentials` 组合（Web 用 Bearer，不用 Cookie）。

## 8.6 Web v1 验收对照

| 验收项 | 状态 | 说明 |
|---|---|---|
| 匿名粘贴/上传 → 10s 内分数 + 问题 | ✅（本地 HEAD） | PDF 前端提文本；DOCX 保留列表；实测 PDF 86 分 / 3 bullets |
| 注册后 1 次免费 align | ⛔ 后端阻塞 | `credits.align=0`；契约行为 DRAFT 未实现 |
| 多方向强制单选 | ✅（UI + mock 联调） | 多方向未选时“Start full review”禁用；单选后解锁 |
| 三栏编辑器应用/撤销/编辑 | ✅（本地 demo + 真实 units 形状） | 编辑落 localStorage；撤销栈；占位符拦截 |
| 占位符未清空禁止导出 | ✅ | 单测 + 浏览器实测 |
| `pnpm build` | ✅ | Next Server build 通过；`pnpm pages:build` 生成 next-on-pages 产物 |
| 契约随改动更新 | ✅ | 本节 + 上方修正 |
| 线上 E2E | ⛔ 后端未部署 | Pages 已上线；r129/r130 接口仍 404；邮箱账号 verification bug |

## 8.7 Web v1 客户端实现记录（2026-11-30）

- 代码范围：仅 `web/`；`server/`、`ios/` 未改。部署路径为 Cloudflare Pages `notetooffer-web`，不涉及 ACR。
- P0 路由：`/`、`/ats-resume-checker`、`/login`、`/register`、`/app`、`/review`、`/report`、`/account`、`/pricing`；`/quick-check` 301 到 `/ats-resume-checker`。
- 匿名快检：浏览器内 pdf.js / mammoth 提文本，只提交 JSON `resume_text`；无模型调用、无落库。PDF 行重建会从文本坐标恢复缩进 bullet；实测生成 PDF 86 分 / 3 bullets。
- 方向闸门：多方向/不明确时“Start full review”禁用，必须单选一个方向后才解锁；与合同 §二 的 `kind` / `needs_choice` 对齐。
- 评审轮询：5 秒一次，30 分钟上限；失败展示 `error_code` 并提示服务端退款；相似简历用同一 `idempotency_key` + `confirm_similar=true` 重发。
- 三栏编辑器：数据源 `units`，建议源 `revision_operations`；支持 `replace` / `insert_before` / `insert_after` / `delete` / `move`、撤销/重做、块文本编辑、本地关键词覆盖、`[CONFIRM: …]` 占位符拦截。编辑结果按 review id 存 `localStorage`（等待 §8.3 持久化接口）。
- 桌面增强（v2 P0 #7）：`⌘Z / Ctrl+Z` 撤销、`⌘↵ / Ctrl+Enter` 打开预览（占位符未清空时聚焦确认区）、`⌘S / Ctrl+S` 立即本地保存；左右栏可拖拽调宽并持久化；批量应用 ready 建议；编辑历史抽屉列本地快照并可恢复。服务端版本历史待 §8.4 导出接口落地。
- 导出：水印预览 + 扣占位符闸门；下载走 submit → generate → rewrite export。非会员在 generate/export 收到 402 时打开付费墙；不再使用 history export。自由编辑块暂只进本地预览。
- SEO：`/ats-resume-checker` 为构建时预渲染 HTML（curl 可见 h1/正文/FAQ），包含 `SoftwareApplication`、`FAQPage`、`BreadcrumbList`；`sitemap.xml`/`robots.txt` 自动生成；`lang="en"`。
- 质量门：`pnpm typecheck`、`pnpm build`、`pnpm test`（20 个测试，含 no-audio）通过。Cloudflare Pages 线上 Lighthouse：
  - `https://notetooffer-web.pages.dev/`：Performance 100 / Accessibility 100 / Best Practices 100 / SEO 100；LCP 1.4s，CLS 0
  - `https://notetooffer-web.pages.dev/ats-resume-checker`：Performance 100 / Accessibility 100 / Best Practices 100 / SEO 100；LCP 1.3s，CLS 0
- 部署：Cloudflare Pages `notetooffer-web`，next-on-pages 1.13.16 + `_worker.js`；自定义域 `app.notetooffer.com`（www 留给营销站）。
- 未解决（需后端/环境）：线上旧版 404、注册赠礼未实现、邮箱账号 verification bug、units 持久化接口、Creem。


---

# 九、P1 功能接口（Web 全量复刻）

> 以下接口均已在服务端 HEAD 实现（除 Creem DRAFT）。Web 只调用 §9.1 的**文字**面试端点；音频端点仅 iOS 使用。

## 9.1 面试（文字轨）

### GET /api/interview/quota
- **status**: STABLE
- auth: Bearer
- res: `{data:{paid,tier,quick_left,full_left,quick_limit,full_limit,quick_used,full_used,pack_left,...}}`

### GET /api/interview/catalog
- **status**: STABLE
- auth: none
- res: `{data:{interviewers[],scenes[],personas[],profiles{},...}}`

### POST /api/interview/sessions
- **status**: STABLE
- auth: Bearer
- req:
```json
{"mode":"quick|drill|live","type":"mini|standard","position":"","company":"",
 "resume_id":"","round":"hr|r1|r2|final","followup_tier":"basic|gentle|strict",
 "scene_key":"","persona_key":"","text_only":true,"pace":0.5,"difficulty":0.5}
```
- res 200: `{data:{session:{...},first:{qid,question,intent,test_points},entitlement?,quota?}}`
- 说明：`quick` 只要 `position`；`drill/live` 需要 `resume_id`（resume_history.id）。Web 固定 `text_only=true`。

### GET /api/interview/sessions
- **status**: STABLE
- auth: Bearer
- query: `history=1` 查看已放弃/过期历史
- res: `{data:{sessions:[{id,mode,type,state,q_total,q_index,remaining_sec,has_report,...}]}}`

### GET /api/interview/sessions/{sid}
- **status**: STABLE
- auth: Bearer
- res: `{data:{session:{...},progress:{answered,total,...},question:{qid,question,intent,test_points}}}`

### POST /api/interview/sessions/{sid}/answer
- **status**: STABLE
- auth: Bearer
- req: `{"text":"..."}`（**Web 不传 `audio_b64` / `mime`**）
- res: `{data:{session_id,answered_qid,next,question?,progress?,eval?}}`
- 说明：`question` 为空且 `next=done` 时收束；客户端应调用 finish。

### POST /api/interview/sessions/{sid}/finish
- **status**: STABLE
- auth: Bearer
- req: `{"reason":"completed"}`（可选 `idle_timeout|silent_end|server_error`）
- res: 报告对象（同 `/report`，见下）

### GET /api/interview/sessions/{sid}/report
- **status**: STABLE
- auth: Bearer
- res: `{data:{rubric,verdict,score,score_display,summary,dimensions[],pressure_index,answers[],suggestions,best_answers,warnings}}`
- `answers[]`: `{qid,question,answer,score,comment,reference_answer,growth_advice,dimension,difficulty}`

### Web 禁止调用（仅 iOS）
- `POST /api/interview/sessions/{sid}/answer-audio`
- `POST /api/interview/sessions/{sid}/answer` 的 `audio_b64` / `mime`
- `GET /api/interview/audio/{key}`

## 9.2 AVA 教练（文字线程）

### GET /api/brag/{note_id}/coach
- **status**: STABLE
- auth: Bearer
- res: `{data:{note_id,current_version,latest,versions[]}}`
- `versions[]`: `{version_id,version,source,status,metrics_to_track[],how_to_complete[],career_contribution,next_actions[],editable_note,edited_text,input,created_at}`

### POST /api/brag/{note_id}/coach
- **status**: STABLE
- auth: Bearer
- req: `{previous_note?, user_update?, idempotency_key?}`
- res: 同 GET + `{generated:true,quota:{...}}`；扣 1 coach 权益，失败退还。
- 错误：`402 QUOTA_EXCEEDED` / `409` 等。

### PUT /api/brag/{note_id}/coach
- **status**: STABLE
- auth: Bearer
- req: `{edited_text}`；保存编辑，不扣权益。
- res: 同 GET + `{saved:true}`

### GET /api/brag/{note_id}/coach/versions
- **status**: STABLE
- auth: Bearer
- res: `{data:{note_id,versions[]}}`

## 9.3 随手记（Journal）

### GET /api/timeline
- **status**: STABLE
- auth: Bearer
- query: `limit`（默认 7，最大 50）、`cursor`、`kinds=capture`（可忽略，客户端仍按 `kind` 过滤）
- res: `{data:{events:[{kind,id,at,title,sub,ref_id,has_coach}],next_cursor}}`

### POST /api/captures
- **status**: STABLE
- auth: Bearer
- req: `{transcript_text,occurred_at,origin?,origin_ref?}`（1–2000 字；3s 防刷）
- res: `{data:{capture:{...},reused:boolean}}`

### GET /api/captures/{id}
- **status**: STABLE
- auth: Bearer
- res: `{data:{id,occurred_at,captured_at,transcript_text,tags[],sensitive_level,origin,origin_ref,created_at,coach_text,display_text}}`

### PUT /api/captures/{id}
- **status**: STABLE
- auth: Bearer
- req: `{transcript_text,occurred_at?}`
- res: 更新后的 capture

### DELETE /api/captures/{id}
- **status**: STABLE
- auth: Bearer
- res: `{data:{deleted:true}}`（软删 + 级联清理事实）

## 9.4 岗位（Jobs）

### GET /api/jobs
- **status**: STABLE
- auth: Bearer
- query: `q,direction,location,remote,visa,limit,cursor,resume_id`
- res: `{data:{items:[{id,company,title,location,remote,url,posted_at,summary,skills,visa_signal,h1b_approvals,h1b_fy,match_score,matched_keywords,saved,save_status}],next_cursor,total,resume_skills,note}}`
- 排序：确定性关键词匹配（服务端），`resume_id` 用于个性化；不调模型。

### GET /api/jobs/by-direction
- **status**: STABLE
- auth: Bearer
- res: `{data:{cards:[{direction,label,count,items,company_filter,position_filter,push_enabled,new_count}],pending_review}}`

### GET /api/jobs/{id}
- **status**: STABLE
- auth: Bearer
- res: `{data:{...item,description,fetched_at,match_reason,apply_note}}`

### POST /api/jobs/{id}/save
- **status**: STABLE
- auth: Bearer
- req: `{status:"saved"|"applied"}`
- res: `{data:{saved,status,job_id,created,note}}`
- 说明：`applied` 不降级；Web P1 只使用 `saved`，投递仍在公司官网完成。

### POST/GET/DELETE /api/job-directions
- **status**: STABLE
- auth: Bearer
- 用途：自建方向卡（≤5），字段 `direction,company_filter,position_filter,push_enabled`；Web 仅展示服务端方向卡，不实现 APNs 推送。

## 9.5 推广（Promo claim）

见 §四 `POST /api/promo/claim/post`。补充：
- multipart 字段：`images` 或 `images[]`（1–6 张）、`platform`（`reddit|tiktok|x|xiaohongshu|other`）、`note?`
- res: `{data:{ok,status:"queued",claim_id}}`；人工审核后通过后台发放权益。
- Web 在上传前用 canvas 压到长边 ≤1600px、JPEG 0.75。

## 9.6 Creem 订阅（server STABLE；Web checkout UI 待接）

### POST /api/billing/creem/checkout
- **status**: STABLE
- auth: Bearer
- req: `{"plan":"standard_monthly"}`
- res 200: `{data:{checkout_url, checkout_id}}`
- 服务端 env：`CREEM_API_KEY`、`CREEM_PRODUCT_ID`；success URL 默认 `https://app.notetooffer.com/success`（`CREEM_SUCCESS_URL` 可覆盖）。
- Web 现状：checkout 按钮尚未接；接入时调用此端点并跳转 `checkout_url`。

### POST /api/webhook/creem
- **status**: STABLE
- 线上 URL：`https://api.notetooffer.com/api/webhook/creem`
- auth: **无 Bearer**；`creem-signature`（兼容 `X-Creem-Signature`）HMAC-SHA256 原始 body；`CREEM_WEBHOOK_SECRET` 配置。
- req: Creem 事件 JSON（`id`、`eventType`、`object`）
- res 200: 成功处理；401 `INVALID_SIGNATURE`；503 `BILLING_NOT_CONFIGURED`；413 body >1MB。
- 说明：按 Creem event id / subscription id 幂等；写 `billing_subscriptions` + entitlements（`std_creem_monthly`, source=`creem`）。
- **不要用** `POST /api/payments/webhook/creem`（旧通用支付层，返回 `未知支付通道: creem`）。

> Web 仅做 success 页 `/success` 与权益确认；未接 checkout 按钮，不收集卡号。

## 9.7 Web P1 实现记录（2026-11-30）

- 路由：`/interview`、`/interview/session`、`/journal`、`/coach`、`/jobs`、`/promo`；AppShell 主导航加入 Interview / Journal / Jobs。
- 面试：`text_only:true`，只调用 `/api/interview/sessions/{sid}/answer` 的 `text`；无麦克风、无录音、无音频上传；`tests/no-audio.test.ts` 静态扫描禁止字段。
- 教练：以 journal note 为线程，GET/POST/PUT `/api/brag/{note_id}/coach`；版本历史随线程展示。
- 随手记：timeline + captures CRUD；2000 字上限；文本 only。
- 岗位：方向卡 + 搜索/地点/Remote/visa 过滤 + `resume_id` 个性化 + 详情/保存；无推送。
- 推广：邀请码/兑换复用账户页；截图 claim 走 multipart，前端压缩 ≤1600px / JPEG 0.75。
- Creem：契约 DRAFT；UI 占位，不伪造支付。
- 未解决：线上后端仍为旧版、注册赠礼未实现、邮箱 verification bug、review 导出/units 持久化 DRAFT、Creem 未接入。

---

## GET /api/student/resume/v2/reviews/{id}/units（r131 已实现）
- **status**: STABLE
- auth: 学生线守卫（同 `GET /api/student/resume/v2/reviews/{id}`）
- res: `{"units":[{"id","kind","section","text"}]}`，字段与专业线一致
- 数据源：`student_review_runs.snapshot_id` → `student_resume_snapshots.units_json`
- 非 owner / 不存在 → **404**
- Web：可接学生线三栏编辑器（与专业线同构）

---

## POST /api/resume/rewrites/{id}/edit（手改持久化）
- **status**: STABLE
- auth: Bearer
- req: `{"edits":[{"from":"原文精确片段","to":"新文本"}]}`（≤20 条，每条 ≤600 字符）
- res: `{"full_text":"..."}`；`from` 匹配不到 → 422
- 作用：更新 `rewrite_runs.p2_output_json` 与 `resume_history.full_text`，**导出 PDF/DOCX 会包含手改内容**
- 用途：编辑器里对**已生成简历**的手动修改必须走这里（units 只读）

### 手改 vs user_text
| 场景 | 接口 | key |
|---|---|---|
| 生成**前**、针对某条建议的措辞 | `POST /reviews/{id}/submit` 的 `user_text` | revision_id（如 E001） |
| 生成**后**、编辑器里改已生成文本 | `POST /rewrites/{id}/edit` | 原文精确片段 |

---

## POST /api/promo/claim/post 上传限制
- ACA 入口硬限制 **64KB**；服务端 60KB 直接返回 **413 `PAYLOAD_TOO_LARGE`**
- message：「截图过大（上限 60KB），请压缩后重试」
- 前端必须先压到 60KB 以内；`ParseMultipartForm` 失败返回 400「上传失败：请确认图片已压缩到 60KB 以内」
