# v7.1 r16 · Brag 素材整理（整理进简历）+ 数字 inline 修改 + 升级续接

- 日期：2026-11-16 · 包：`work/PivotPath-v7.1-core-20261116-r16.zip`
- 口径来源：用户本轮任务书（A/B/C）＋ 02 §1.2/§4.5/§6（本轮工作副本内无该 spec 文件，按任务书原文执行）
- schema：**54（不新增表/迁移）**；`config_items` 77 → **81**（新增 3 配额 + 1 输出预算）；
  `prompt_versions` 53 → **54**（新增 `BRAG_ORGANIZE_EN`）
- 不写事件/漏斗表；不写假埋点；不删历史；结果不落库（iOS 持有）

---

## A. `POST /api/brag/organize`（Brag 素材整理 / 整理进简历）

### A.1 产品语义

| 层级 | 行为 |
|---|---|
| Free | 402 `PAYWALL_REQUIRED`，**不跑 LLM**（配额先于模型调用） |
| Brag（3.99） | 填目标方向/岗位（可选 JD/公司）→ 模型只从 brag/capture 挑素材；默认 1 次/月 |
| Standard | 同样结果；勾选素材 → 一键 merge 预览（B001）→ 确认 → 进评审主流程（不自动写简历）；默认 3 次/月 |
| Variant | 不加此入口 |

- 只做素材整理：`materials[]` / `not_recommended[]` / `fit_summary`；**不生成简历、不出五席、不出分**。
- 同步返回（一次模型调用），不新增表/迁移；失败退款（`entitlements.Refund` 幂等）。

### A.2 请求 / 响应

```http
POST /api/brag/organize           Authorization: Bearer <device token>
{"target_direction":"Backend Engineer",        // 必填
 "role":"", "company":"", "jd_text":"",        // 可选（jd 为兼容别名）
 "capture_ids":["we_..."]}                     // 可选；空 = 最近 40 条 active，跳过 sensitive=high
```

```json
{"ok":true,"data":{
  "organize_id":"og_89427de16401c452","tier":"standard",
  "target_direction":"Backend Engineer",
  "fit_summary":{"overall":"strong","direction_fit":"The evidence is squarely backend-focused: ...",
                 "gaps":["No system scale or traffic volume context ..."]},
  "materials":[{"brag_id":"we_r16_01","section":"experience",
     "bullet":"Rebuilt the checkout retry pipeline in Go, cutting duplicate charges from 800 to 12 per week ...",
     "why_fit":"Directly backend engineering work: a Go service rebuild with measured reliability ...",
     "strength":"high","missing_facts":["Traffic volume or request rate ..."],
     "occurred_at":"2026-09-12T00:00:00Z","origin":"brag",
     "grounded":true,"number_issues":[]}],
  "not_recommended":[],"warnings":["..."],
  "entries_used":5,
  "quota":{"feature":"organize","tier":"standard","allowed":false,"limit":1,"used":1,"remaining":0,"period":"month",...},
  "prompt_source":"db:pv_brag_organize_en_v1","created_at":"2026-11-16T14:41:29Z"}}
```

错误码（沿用 r11 统一契约，iOS 按 `error_code` 分支，不解析 message）：

| HTTP | error_code | 场景 |
|---|---|---|
| 402 | `PAYWALL_REQUIRED` | 免费层（`quota.free.organize_per_month=0`）；或运营把该层配额关成 0 |
| 422 | `VALIDATION_FAILED` | 缺 `target_direction`；或没有任何 brag/capture 记录（提示“先记一笔”） |
| 429 | `QUOTA_EXCEEDED` | Brag/标准本月次数用完（默认 1/3） |
| 400/500 | `VALIDATION_FAILED`/`INTERNAL` | 请求体不合法 / 服务端异常 |

### A.3 配额（唯一入口 `internal/entitlements`）

| config_items 键 | 默认 | 单位 | 说明 |
|---|---|---|---|
| `quota.free.organize_per_month` | 0 | 次/月 | 0 = 不含 → 402（不跑模型） |
| `quota.brag.organize_per_month` | 1 | 次/月 | 用尽 → 429 |
| `quota.std.organize_per_month` | 3 | 次/月 | 用尽 → 429 |
| `model.brag_organize_budget_out` | 8000 | token | 单次输出 max_tokens（钳制 1k–20k，热生效） |

- 扣减：`entitlements.Consume(feature=organize, ref=og_...)`，钱包 `quota_wallets(kind=organize|organize_brag|organize_free)`。
- 退款：模型失败 / JSON 解析失败 / 0 条可用素材 → `Refund`（幂等，`quota_ledger_entries` reason=refund）。
- 目录 `internal/configcatalog` 84 → **85 键**；`Seed` 81 个 `config_items`；后台 `quota` 域自动出现，可改可回滚。

### A.4 Prompt 与热改

- 新槽位 **`BRAG_ORGANIZE_EN`**：`resume/prompts/brag_organize_en.txt`（英文正文、UI 中文），
  要求：只能引用 `<BRAG_ENTRIES>` 的 id / 只用条目里出现过的数字 / why_fit 必须引用具体事实 /
  bullet ≤240 字符 / 每条要么 materials 要么 not_recommended / 只输出一个 minified JSON。
- 启动 `EnsureRuntimePromptSlots` 以 go:embed v1 active 注册（`notes=embed:brag_organize_en.txt`），
  53 → **54**；后台 `PUT /api/admin/config/prompt-versions/{id}` 改正文 / `POST .../publish` 发布后
  **同进程下一次调用即生效**（日志 `source=db:pv_...`，真实 DeepSeek 已验证）。

### A.5 不虚构（服务端收敛，不只靠 prompt）

| 检查 | 行为 |
|---|---|
| `brag_id` 不在本次输入 | 丢弃 + warning（不虚构 id） |
| `bullet`/`why_fit` 为空 | 丢弃 + warning |
| `why_fit` grounding | 与该条证据无共同内容词（≥4 字符英文词 / 连续 2 个中文字符）→ `grounded=false` + warning（标记给用户核对，不静默放行） |
| 输出数字来源 | 每条素材的 bullet/why_fit 只允许用**该条证据**里出现的数字；否则 `number_issues[]` + warning（不阻断，沿用 r15 “warning 不硬失败”口径） |
| section / strength 枚举 | 未知 → `other` / `medium` |
| 模型漏掉的条目 | 进 `not_recommended`（reason=“模型未覆盖”，不编造“不符合方向”） |
| 0 条可用素材 | 视为失败并退款（不交付空结果） |

---

## B. `POST /api/resume/rewrites/{id}/edit`（数字 inline 修改，无模型）

```http
POST /api/resume/rewrites/{id}/edit    Authorization: Bearer <device token>
{"edits":[{"from":"93%","to":"90%"}]}          // to 为空 = 删除
→ 200 {"rewrite_id":"rw_...","new_history_id":"ver_...","template_id":"...",
       "full_text":"...","edits_applied":2,
       "number_warnings":[],"warnings":[],"quota_counted":false}
```

- owner 校验（他人/不存在 → 404 语义）；只允许 `done` / `needs_attention`（否则 409）。
- **只替换** `p2_output_json.resume` 下所有字符串里的精确文本（`from` 逐字匹配，不 trim）；一条都没命中 → 422。
- 重渲染 `full_text` 并**同事务**写 `rewrite_runs.p2_output_json/validation_json` + `resume_history.full_text/text_hash`。
- **重算 `number_warnings`**：来源仍取 `p2_input_json` 快照（units/answers/profile/approved ops），
  并同步 `validation.warnings` 里的 `number_not_sourced:` 行；`manual_edits` 计数 +1。
- **不调 LLM、不扣配额、不动版本线**（`llm_calls` 0 增量；`quota_ledger_entries` 0 新增）；
  导出 PDF/DOCX 直接读更新后的 `p2_output_json`（实测新文本生效）。

iOS（`ReviewFlowV71View`）：
- 「以下数字没有来源」每条 warning 新增 **「修改」** → Sheet（显示数字/上下文/原因 + 替换输入 + 删除 + 取消）
  → 保存后原地刷新 `full_text` 与 `number_warnings`，并提示“已修改：93% → 90%（导出将使用新文本）”。
- 保留原来的「复制修改指引」兜底；服务端 422 时错误文案原样展示（不假装成功）。

---

## C. 升级后自动续接（Brag → Standard）

- Brag 结果页 CTA：**「升级 Standard，合并选中的素材（N 条）」** → `PaywallView(context: .generic)`（Brag+标准两档，价格服务端下发）。
- 购买成功/返回后：`app.loadPaywall()` 刷新 `v71_tier`；页面 `.onChange(of: app.paywall?.v71_tier)`
  检测到 `standard` 且 `pendingUpgrade` → 自动用**已选素材**创建 merge 预览（`POST /api/merge/sessions`，B001 确定性聚合，不跑模型）。
- 为避免会员页/到账弹窗与 merge sheet 抢 presentation：升级续接只“自动生成预览”到状态里，
  结果页「下一步」显示绿色「已生成合并预览：N 条素材（B001，未跑模型）」+ **「继续合并预览（N 条）」**
  一键进入（不丢素材/方向）；另有 pending 期间的「已升级？继续合并」手动兜底。
- 确认 Sheet（`V71MergeConfirmSheet`，标题「确认合并选中的素材」）→ 确认后 `merge_session_id` 带进
  `ReviewFlowV71View(initialMergeSessionID:prefillTargetRole:)` → 主流程输入页显示“已合并 N 条证据（只注入本次 P1）”。
- **不自动写简历、不做假购买/假埋点**；merge 预览仅写 `merge_sessions`（r10 既有行为），P2 仍由用户在主流程确认后触发。

---

## D. 真实验证（`/tmp/v71r16run` = `/tmp/v71run` 的 sqlite backup 副本，端口 18125）

| 项 | 结果 |
|---|---|
| Free 402 | `POST /api/brag/organize`（免费账号，1 条 brag）→ HTTP **402** `PAYWALL_REQUIRED`；`llm_calls` 29 → 29（0 调用） |
| 缺 target | → HTTP **422** `VALIDATION_FAILED「target_direction 必填...」` |
| 无记录 | 单测覆盖：422「先记一笔」，不扣配额（`TestOrganizeValidationBeforeQuota`） |
| 标准真实 organize | 1 次 DeepSeek `deepseek-chat`：in **1,169** / out **894** / **6.1s** / $0.00385；`materials=5`、`not_recommended=0`、`warnings=1`；日志 `source=db:pv_brag_organize_en_v1` |
| Brag 真实 organize | 1 次 DeepSeek：in **1,163** / out **842** / **5.1s** / $0.00346；`materials=5`、`not_recommended=0`、`warnings=2`（模型自己提示“缺公司/职位/时间线”“社区/带教类偏弱”）；`tier=brag` 走 1 次/月额度 |
| 配额用尽 | 把 `quota.std.organize_per_month` 调 1 并跑 1 次后，第 2 次 → HTTP **429** `QUOTA_EXCEEDED「标准会员素材整理额度已用完（每月 1/1...）」`；`llm_calls` 30 → 30 |
| 失败退款 | 单测：模型失败 / 坏 JSON / 空素材三种都退款且可重试（`TestOrganizeFailureRefunds`） |
| 编辑端点 | `93% → 90%`（HTTP 200，`edits_applied=2`）；`number_warnings` 从 1 条（93%）→ 0；`resume_history.full_text` 同步 |
| 编辑 0 模型 | 编辑/导出前后 `llm_calls` 30 → 30；`quota_ledger_entries` 0 新增 |
| 导出用新文本 | `export?format=pdf` → 字节里含 `90%`、无 `93%`（`X-Pp-Template: modern`）；DOCX 同（document.xml 含 90%） |
| Admin 热改 | 用 admin `PUT /api/admin/config/quota.*.organize_per_month` 改 1 → 下一次请求立即 429（无需重启） |
| 目录 | `GET /api/admin/config/catalog` → `count=85`、`missing_in_db=0`、`undefined_in_catalog=0` |
| 升级续接（C） | Brag 整理 → 点升级 → 会员页买 `std_monthly`（真实 mock 通道）→ `std_monthly` entitlement 落库 → 自动 `POST /api/merge/sessions`（23ms，5 条 / 285 tokens）→ `继续合并预览` → `确认合并` → ReviewFlow 输入页「已合并 5 条证据 · 285 tokens」+ 目标岗位预填；全程无 P2 调用 |
| iOS | `BUILD SUCCEEDED`；`V71BragOrganizeUITests` **4/4 passed**（C 单独跑 163s，其余 3 个在同一功能定稿 build 上通过）；截图见下 |
| r15 UI 回归（对照） | `V71P0UITests` **3/4**：`testMergeConfirm` 失败是因为**并发 agent 在 22:37 重写了 HomeView**（主 CTA 改为「主简历评审优化」，“再改一版/把简历往前推一步”按钮已不存在），与本轮改动无关；merge 确认 Sheet 本身由 r16 的 C 用例在最终 build 上跑通（确认合并 → 进 ReviewFlow） |

截图（1170×2532，来自最终 build）：
- `docs/v71-brag-wall.png`：免费点「整理进简历」→ 402 → 会员页（Brag 3 档 + 标准 3 档，价格服务端下发）
- `docs/v71-brag-free-402.png`：关掉会员页后错误卡 + 「打开会员页升级」（服务端真闸）
- `docs/v71-brag-materials.png`：标准真实 organize 结果（方向匹配强 / 5 条素材 / 建议 bullet / why_fit / missing_facts / 本月剩余 0 次）
- `docs/v71-number-warning.png`：结果页数字 warning + 每条「修改」
- `docs/v71-number-edit-sheet.png`：修改 Sheet（93% → 输入 90%，可删除）
- `docs/v71-number-edit-done.png`：保存后“已修改：93% → 90%（导出将使用新文本）”，warning 消失
- `docs/v71-brag-upgrade-preview.png`：升级返回后自动生成合并预览（5 条/B001 未跑模型）+「继续合并预览」
- `docs/v71-brag-upgrade-merge.png`：确认 Sheet（标题「确认合并选中的素材」）
- `docs/v71-brag-upgrade-continue.png`：ReviewFlow 输入页（目标岗位预填 Backend Engineer + 已合并 5 条证据 · 285 tokens）

## E. 未做 / 边界（诚实清单）

- C 已用真实 Brag 账号跑通全流程（2 次 LLM 均为 organize：标准 1 次 + Brag 1 次；未跑 P2）。
  升级续接的“自动”部分 = 自动生成 B001 预览 + 一键继续（不自动弹 Sheet、不自动生成简历）。
- merge 确认后只进入评审输入页，用户仍需点「生成简历快照 → 继续评审」；这是主流程既有动线，未改。
- 整理结果不落库（按用户“结果由 iOS 持有”）；离开页面即丢弃，重新整理会再扣 1 次。
- `capture_ids` 只接受 work_events.id（`we_...`，与 merge/B001 同一套）；iOS 当前用“最近 40 条”默认（传空）。
- `from` 逐字匹配（不做归一化/正则）；大小写与全半角需用户按 warning 原样输入。
- 数字 warning 的 inline 编辑只作用于当前版本（同一 master 的 `resume_history.full_text` 同步更新），
  旧版本正文不改（版本线纪律）。
- 数字重算来源取自 `p2_input_json` 快照（不重新读当前简历/回答）；若快照缺失（历史数据）则 warning 置空并保留原有 validation 其它项。
- 用户面仍显示 `ver_...` 内部 ID（r15 遗留，未在本轮范围）。
