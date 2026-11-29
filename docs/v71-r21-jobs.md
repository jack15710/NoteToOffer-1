# v7.1 r21 · 岗位发现 MVP + H-1B 公开历史（2026-11-17）

> 目标：真实岗位池 → 按方向/简历关键词匹配 → 首页/列表/详情 → 外链官网投递 + 用当前简历生成变体。
> 同期接入 USCIS H-1B 公开历史（不推断 sponsor）与运营后台。
> 范围外：不爬虫、不自动投递、不抓 LinkedIn/Indeed、不做招聘网站全量搜索、不调用 LLM 生成岗位或 JD。

## 0. 结论

- 真实抓取：**9 个公开 ATS 源、2,851 条岗位**（Greenhouse 7 家 + Lever 2 家）；连续抓取 0 新增/2,851 更新，**无重复行**。
- H-1B：USCIS **FY2023 CSV 33,332 行** → 解析 33,331 / 跳过 1 / 27,907 个雇主 / 31,873 条聚合行；导入 2.5s。
- 用户端：`GET /api/jobs` 支持 `q/direction/location/remote/visa/limit/cursor/resume_id`；
  `GET /api/jobs/{id}` 给 JD 原文/匹配理由/H-1B 徽章；`POST /api/jobs/{id}/save` 幂等。
- 后台：`/admin/product/jobs`（源 CRUD / 一键抓取 / H-1B 导入 / 别名 / 概览 / 岗位分页下架）；
  Admin API 全部 `requireAdmin`，写 `admin_audit`。
- iOS：`JobDiscoveryView`、`JobDetailView`；首页「最近简历」下方 3 条小卡 +「查看全部」；BUILD SUCCEEDED；UI 测试 3/3。
- 干净库：schema **58**、0 账号、0 api_key；config_items **95**、prompt_versions **55**。

## 1. 数据源（只允许公开 ATS/API）

默认配置在 `config_items.jobs.sources`（JSON 字符串，后台可增删改停用）：

| type | token | 公司 | 2026-11-17 实测 |
|---|---|---|---|
| greenhouse | stripe | Stripe | 200 / 790 条 |
| greenhouse | figma | Figma | 200 / 140 条 |
| greenhouse | datadog | Datadog | 200 / 382 条 |
| greenhouse | duolingo | Duolingo | 200 / 59 条 |
| greenhouse | airbnb | Airbnb | 200 / 208 条 |
| greenhouse | coinbase | Coinbase | 200 / 262 条 |
| greenhouse | reddit | Reddit | 200 / 148 条 |
| lever | spotify | Spotify | 200 / 88 条 |
| lever | gopuff | Gopuff | 200 / 774 条 |

- Greenhouse：`https://boards-api.greenhouse.io/v1/boards/{token}/jobs?content=true`
- Lever：`https://api.lever.co/v0/postings/{token}?mode=json`
- **Notion（greenhouse token=notion）实测 HTTP 404**，未放进默认启用源；后台可以自行添加/停用。
- 只保存公开职位 URL / 标题 / 公司 / 地点 / 公开 JD 正文；不保存申请人数据、不做自动投递、不代理申请。
- 页面所有投递按钮都外链公司公开 ATS 页面；PivotPath 不接管申请。

## 2. 数据模型（迁移 57 / 58）

### 2.1 迁移 57 `job_postings` / `job_saves`

`job_postings`：`id`、`source`、`source_job_id`、`company`、`title`、`location`、`remote`、`url`、
`description`、`posted_at`、`fetched_at`、`active`、`dedupe_hash`、`skills_json`、`visa_signal`、`created_at`。

- `UNIQUE(source, source_job_id)`：重复 ingest 只更新，不新增。
- `dedupe_hash` 索引：跨源同岗排查；不把同公司不同团队的同名岗位强行合并。
- `visa_signal` 默认 `unknown`；H-1B 导入后按公司规范化名重算为 `history` 或 `unknown`。
- 同类型多个 board 只按当前 `company` 下线本 board 未再出现的岗位（不会误伤其它 Greenhouse 公司）。

`job_saves`：`id`、`account_id`、`job_id`、`status(saved|applied)`、`created_at`，
`UNIQUE(account_id, job_id)` 保证保存幂等；`applied` 不会因再次保存降级。

### 2.2 迁移 58 `h1b_employers`

`id`、`normalized_name`、`display_name`、`fiscal_year`、`initial_approval`、`continuing_approval`、
`state`、`city`、`raw_json`、`created_at`；`normalized_name` 索引 + `(normalized_name,fiscal_year,state,city)` 唯一。
按 FY 整体替换（重抓幂等，不翻倍）。

## 3. 抓取与去重

- `POST /api/admin/jobs/ingest`（admin）：读 `jobs.sources`，**9 源并发拉取**，逐源解析/清洗/去重/事务 upsert；
  单源失败不影响其它源；总预算 90s；**不阻塞服务启动**（只在 admin 调用时执行）。
- 每源返回：`status/fetched/inserted/updated/skipped/deactivated/active/duration_ms/error/at`；
  汇总 `total_fetched/inserted/updated/skipped/deactivated/visa_signals_updated`。
- HTML → 纯文本：Greenhouse 二次转义先 unescape；Lever 原始 HTML 去标签；列表保留 `•`；段落换行；压缩空白。
- 技能抽取：内置技能词表 + 词边界（支持 C++/C#/node.js），按出现频次取前 20 存 `skills_json`。
- 同一 board 重复 ingest：`fetched=790, inserted=0, updated=790`；DB 行数不增加。
- 下线：本次未再出现的岗位 `active=0`（保留历史可读），不计入列表。

## 4. 匹配逻辑（确定性关键词，无 LLM）

`GET /api/jobs`：

| 参数 | 说明 |
|---|---|
| `q` | 标题/公司/JD/技能关键词；多词 AND；标题 5 / 公司 4 / 技能 3 / JD 1 |
| `direction` | 方向展开（backend/frontend/fullstack/mobile/data/ML/devops/security/product/design/marketing/sales/finance/people/operations/customer/software）；标题 4 / 技能 2 / JD 1 |
| `location` | 地点 LIKE；`United States/US/USA` 展开为美国州缩写 + `Remote - USA` 等写法 |
| `remote=1` | 只看远程 |
| `visa=history\|unknown` | 按 H-1B 历史信号过滤 |
| `limit` | 默认 20，最大 50 |
| `cursor` | 不透明游标；非法 → 400 |
| `resume_id` | 读本人 `resume_history.full_text` 抽技能，标题/技能各 3 分加权；他人/不存在 → 404 |

- 有关键词/方向/简历技能时按匹配分倒序；无上下文按 `posted_at`（缺失回退 `fetched_at`）倒序。
- 列表只返回 `summary`（≤260 字）；详情返回完整 JD + `matched_keywords` + `match_reason`。
- 匹配理由示例：`标题命中 backend；技能标签命中 Microservices、Python、Kubernetes；与你的简历技能匹配 …`。
- 匹配是关键词/技能层面，不代表录用概率。

## 5. H-1B 公开历史（USCIS FY2023）

- Admin：`POST /api/admin/jobs/ingest-h1b` 下载
  `https://www.uscis.gov/sites/default/files/document/data/h1b_datahubexport-2023.csv`
  （实测 2.1MB / 33,332 行），解析后按 `(normalized_name,fiscal_year,state,city)` 聚合、按 FY 替换。
- 公司名归一化：大写、标点/空格归一、去 `Inc/LLC/Corp/Ltd/Co/Company/Group/Holdings/LP/LLP/PLC/PBC/GmbH/AG/SA/BV/NV/PTY/Labs/USA/US` 等尾部后缀、`DBA` 取后段、去 `THE` 前缀。
  - `STRIPE, INC.` / `Stripe` → `STRIPE`
  - `Spotify USA Inc` → `SPOTIFY`
  - `Notion Labs Inc` → `NOTION`
  - `GOBRANDS INC DBA GOPUFF` → `GOPUFF`
- 别名：`config_items.jobs.h1b_aliases`（JSON 对象，ATS 公司名 → USCIS Employer），默认含
  Amazon/AWS/Facebook/Google/Meta/Microsoft 的常见差异；后台可增删；保存后立即重算 `visa_signal`。
- 输出：
  - 有记录 → `visa_signal=history`，`h1b_approvals`（initial+continuing 全部州汇总），`h1b_fy`（该雇主最近 FY），`h1b_note` 含 `"历史获批记录，不代表保证 sponsor。"`
  - 无记录 → `visa_signal=unknown`，**绝不返回 `no_sponsor`**。
- 默认 9 家公司在 FY2023 均有公开获批记录（合计 64/10/14/5/71/44/40/38/10 件）；
  unknown 分支由单测（Notion 未导入）覆盖。
- 免责声明在列表/详情/H-1B 卡片/页脚四处可见：公开历史数据，不代表保证 sponsor，不构成法律建议。

## 5.5 LLM 岗位源自动推荐（r21）

- **Prompt**：`server/internal/jobs/prompts/job_source_discovery_en.txt`（go:embed；2.4KB）。
- **Slot**：`JOB_SOURCE_DISCOVERY_EN`；启动 `resume.EnsureRuntimePromptSlots` 注册 v1 active
  （notes=`embed:job_source_discovery_en.txt`），后台 `/admin/platform/prompts` 可见/可改/可发布。
- **模型**：`ensureModelTables` 默认绑定 GLM-5.3（`quota`/后台可改）；输出 max_tokens 8000，temperature 0.35。
- **流程**：`POST /api/admin/jobs/recommend-sources`（body `{direction,role,count}`，count 默认 10、≤20）
  → LLM 返回 `{"sources":[{company,ats,token,careers_url,reason,confidence}]}` → 服务端**实测公开 ATS**：
  - Greenhouse `.../jobs?content=false`、Lever `...?mode=json`；
  - HTTP 200 且 jobs>0 → verified；404/0/超时/解析失败 → rejected（记录原因）；
  - 已有 token/company / 同批重复 → rejected（自动去重）；
  - 只有 verified 自动写入 `jobs.sources`（enabled=true，`source=llm_recommended`、
    `verified_job_count`、`verified_at`）并**立即 ingest 一次**；
  - 公司名与 token 不匹配只写 `company_mismatch_warning`，不阻断。
- **无人工审批**：后台只观察/停用/删除/再推荐；verified 全自动加入。
- **可选自动补源**：`jobs.auto_recommend_enabled`（默认 false）+ `jobs.auto_recommend_min_sources`
  （默认 6）；开启后仅在 admin ingest 后、启用源不足阈值时后台跑一次，24h 最多一次；默认不烧 LLM。
- **真实调用（1 次，临时库）**：2026-11-17 `count=5` → 生成 5 → 验证 4 → 自动加入 4
  （Dropbox 41 / Robinhood 166 / Lyft 145 / Samsara 315 个公开岗位）→ 触发 ingest 共 3,518 条；
  Plaid 返回 404 自动拒绝。耗时 23.1s；未出现 company mismatch。
  - **诚实说明**：当前环境没有 `DEEPSEEK_API_KEY`，临时库已有的是 Zhipu key，所以这次真实调用走的是
    `wm_智谱___GLM-5.3`（不是 DeepSeek）；模型/槽位可在后台改绑 DeepSeek 后再跑，代码路径相同。

## 5.6 AI 发现 · 可配置搜索 Provider（r21）

- **IA 区分**：只在 `/admin/product/jobs` 的「AI 发现」卡片；**不放进 `/admin/platform/sources`**
  （那是 RSS/F5Bot 对外内容来源）。
- **配置键（config_items，7 个）**：
  - `jobs.discovery.provider` = `tavily|brave|serpapi|none`（默认 none）
  - `jobs.discovery.api_key_env` = `TAVILY_API_KEY`（**只存 env 变量名，不存明文 key**）
  - `jobs.discovery.base_url`（可选；留空用 provider 官方地址）
  - `jobs.discovery.monthly_credit_limit`（默认 1000）
  - `jobs.discovery.auto_recommend_enabled`（默认 false）
  - `jobs.discovery.min_sources`（默认 8）
  - `jobs.discovery.daily_limit`（默认 1）
- **适配器** `jobs.SearchProvider`：Tavily / Brave / SerpAPI / None；`NewSearchProvider` 从 env 读 key，
  key 缺失返回错误（不回落明文）；测试/搜索按 1 credit 估算并写 `admin_audit`
  （`jobs_discovery_test` / `jobs_discovery_search` / `jobs_discovery_config_update`）。
- **API**：`GET/PUT /api/admin/jobs/discovery-config`、`POST /api/admin/jobs/discovery-test`
  （返回 ok/provider/latency_ms/credit_estimate/results/used/remaining；不回显 key）。
- **页面**：provider 下拉、env 变量名、base_url、本月额度/已用/剩余、自动开关、min_sources、
  daily_limit、测试查询按钮、最近测试结果；状态显示「已配置 / 未配置（环境变量缺失）/ none」。
- **回退**：provider=none 或 env 缺失 → 不阻塞；推荐继续走「LLM 提名 + 服务端 ATS 实测」。
  provider 已配置时，recommend 会把搜索结果作为**未验证线索**注入 prompt（仍必须 ATS 实测才写源）。
- **DeepSeek tool-calling**：`SearchProvider` 接口已留好；当前 recommend 用“搜索结果注入 prompt”
  而非 tool-call loop，报告里明确标注为未完成项。

## 6. API 契约

### 6.1 用户端（Bearer）

```http
GET /api/jobs?q=backend&location=United%20States&remote=1&visa=history&limit=3&resume_id=ver_x
GET /api/jobs/{id}?q=backend&resume_id=ver_x
POST /api/jobs/{id}/save
{"status":"saved"}   // 可省略；saved|applied
```

列表 `data`：`items[]`（id/source/company/title/location/remote/url/posted_at/summary/skills/
visa_signal/h1b_approvals/h1b_fy/h1b_note/match_score/matched_keywords/match_tags/saved/save_status）、
`next_cursor`、`total`、`resume_skills`、`note`。

详情 `data`：列表字段 + `description`（完整 JD，≤24,000 字）、`fetched_at`、`match_reason`、`apply_note`。

保存：`{"saved":true,"status":"saved|applied","job_id":"...","created":true|false,"note":"..."}`。
同一账号同一岗位重复保存只保留一行；`applied` 不降级。

### 6.2 Admin API（requireAdmin）

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/admin/jobs/ingest` | 抓取 jobs.sources；逐源统计；写审计 |
| POST | `/api/admin/jobs/ingest-h1b` | 下载/解析 USCIS CSV；写审计 |
| POST | `/api/admin/jobs/recommend-sources` | LLM 提名 → ATS 实测 → 自动加入并 ingest；写审计 |
| GET/PUT | `/api/admin/jobs/discovery-config` | AI 发现搜索 provider 配置（只存 env 名；不回显 key） |
| POST | `/api/admin/jobs/discovery-test` | 用配置 provider 发一条测试搜索；返回 ok/latency/credit |
| GET | `/api/admin/jobs/sources` | 源 + 上次抓取统计 |
| POST | `/api/admin/jobs/sources` | upsert（type+token 唯一） |
| DELETE | `/api/admin/jobs/sources?type=&token=` | 删除（至少保留一个） |
| GET/POST/DELETE | `/api/admin/jobs/h1b-aliases` | 别名 CRUD |
| GET | `/api/admin/jobs/stats` | active/history 比例/最近抓取/H-1B 行数 FY/未匹配 Top |
| GET | `/api/admin/jobs?q=&active=&limit=&offset=` | 岗位分页 |
| POST | `/api/admin/jobs/{id}/deactivate` \| `/activate` | 软下架/恢复 |

所有写操作写 `admin_audit`（action：`jobs_source_upsert/jobs_source_delete/jobs_alias_upsert/
jobs_alias_delete/jobs_ingest/jobs_h1b_ingest/job_deactivate/job_activate/jobs_visa_refresh`）。

### 6.3 后台页面

- URL：`/admin/product/jobs`（产品域子导航「岗位发现」；`/admin/product/skus` 顶部也有入口卡）。
- 能力：数据概览、最近一次抓取/H-1B 导入统计、源列表（上次抓取时间/条数/错误）+ 新增/编辑/停用/删除、
  一键抓取、**AI 推荐岗位源（方向/数量 → 结果表 company/token/验证状态/岗位数/是否加入/原因）**、
  **AI 发现搜索 Provider 配置/测试**、H-1B CSV 导入、visa 重算、别名列表/新增/删除、未匹配公司 Top 10、
  岗位分页列表（搜索/active 筛选/下架/恢复）。
- 表单使用后台 cookie 或 Bearer，POST 后 **302** 回页面；错误/成功提示在页面顶部。

## 7. iOS

- 新文件 `Features/Jobs/JobModels.swift`、`JobAPI.swift`、`JobDiscoveryView.swift`、`JobDetailView.swift`。
- `JobDiscoveryView`：搜索框、地点、仅远程、有 H-1B 历史、方向 chips、分页、空态/错误/重试、收藏；
  卡片展示 title/company/location/posted/匹配标签/H-1B 徽章。
- `JobDetailView`：公司/岗位/地点/JD 原文（可展开）、匹配关键词与理由、H-1B 卡片与免责声明、
  `去官网投递`（openURL）、`保存`、`用当前简历生成变体`（预填 JD/公司到 `VariantV71View`）。
- Home：`最近简历` 下方新增「为你匹配的岗位」3 条小卡（不改变 §1 唯一主 CTA、不做大卡），
  `查看全部` 进入 `JobDiscoveryView`；数据加载失败只降级本块。
- QA 深链（仅环境变量）：`PP_JOBS=1` 打开列表；`PP_JOB_ID=<job_id>` 直达详情；`PP_JOBS_Q/PP_JOBS_LOCATION/PP_JOBS_REMOTE` 预填筛选。
- 不碰邀请/付费/SKU/Info.plist/工作区域名。

## 8. 验证

### 8.1 真实抓取

- 首次：`total_fetched=2851, inserted=2851, duration_ms≈20s`，9 源全部 `status=ok`。
- 重复：`inserted=0, updated=2851, deactivated=0`，DB 仍 2,851 行。
- H-1B：`rows=33332, parsed=33331, skipped=1, employers=27907, imported=31873, FY2023, 2542ms`；
  重抓后行数不变、获批数不翻倍。
- 最终 DB：schema 58；`job_postings` 2,851（active 2,851）；`h1b_employers` 31,873；`visa_signal=history` 2,851。

### 8.2 API

| 请求 | 结果 |
|---|---|
| `q=backend&limit=3` | total 255；3 条；next_cursor 非空 |
| `q=backend&location=United States` | total 152（含 Seattle, WA / Remote - USA） |
| `q=backend&remote=1` | total 117 |
| `q=backend&visa=history` | total 255（占位符顺序修复后） |
| `visa=unknown` | 0（当前池全部 history） |
| `resume_id=ver_...` | 2,851 条按简历技能加权；`resume_skills` 返回 |
| `limit=1` + cursor | 第二页不重复 |
| `GET /api/jobs/{id}` | 完整 JD 2,426 字 + `matched_keywords` + `match_reason` + H-1B 64 件 FY2023 |
| `POST /api/jobs/{id}/save` ×2 | 第一次 `created=true`，第二次 `created=false`；`job_saves` 1 行 |
| 不存在 id | 404 `NOT_FOUND` |
| 他人简历 | 404（owner 校验） |
| `POST /api/admin/jobs/recommend-sources`（真实 1 次） | 5 提名 / 4 verified / 1 rejected（404）/ 4 added；+667 岗位；23.1s |
| 假 Tavily + `POST /api/admin/jobs/discovery-test` | ok=true、results=2、credit=1、响应不含 key；额度/每日上限拒绝路径单测覆盖 |

### 8.3 自动化

```bash
cd server && go test ./...          # 全绿（新增 jobs 9 个测试函数 + httpapi 4 个）
cd ios && xcodebuild ... build CODE_SIGNING_ALLOWED=NO   # ** BUILD SUCCEEDED **
xcodebuild test ... -only-testing:PivotPathUITests/V71JobsUITests  # 3/3 passed
```

新增单测覆盖：HTML/JD 解析、Greenhouse/Lever 解析、去重/重复 ingest、单源失败隔离、
源 CRUD/校验、别名 CRUD、H-1B CSV 解析/归一化/别名/重复导入、visa refresh、
q/location/remote/visa/resume 过滤、游标分页、详情 404、save 幂等、admin 页面 200/表单 302/权限拒绝。

### 8.4 截图

- `docs/v71-jobs-list.png`：真实岗位列表（2,851 条、匹配标签、H-1B 40/44 件徽章、简历技能加权）。
- `docs/v71-jobs-list-scroll.png`：列表滚动。
- `docs/v71-jobs-detail.png`：Stripe 岗位详情（匹配理由、去官网投递、H-1B 64 件 FY2023）。
- `docs/v71-jobs-detail-bottom.png`：JD/H-1B 免责声明/保存/生成变体。
- `docs/v71-jobs-home.png`：首页「为你匹配的岗位」3 条小卡。
- `docs/v71-jobs-admin.png`：后台 `/admin/product/jobs` 全页（概览/AI 发现 Provider/AI 推荐结果/
  源（含 LLM 推荐留痕）/别名/未匹配/岗位列表）；截图使用临时库（真实推荐加入 4 源 + H-1B 导入后）。

## 9. 合规与边界（诚实清单）

- **不抓 LinkedIn/Indeed**、不做招聘网站全量搜索；只调用公司公开 ATS 公共 API。
- **不代理申请**：投递按钮只 `openURL` 到公司官网/ATS 页面。
- **不做 H-1B 法律判断**：只展示 USCIS 公开历史获批数；未命中为 `unknown`，绝不标 `no_sponsor`；
  H-1B 数据为 FY2023，后续年份需运营重新导入/扩展。
- 不做 LLM 生成岗位/JD；匹配全部是确定性关键词。
- 岗位池非实时：需要 admin 手动触发抓取；同一 board 未再出现的岗位软下架（active=0）。
- 跨源同岗暂不做自动合并（`dedupe_hash` 只建索引；同源按 `source_job_id` 唯一）。
- LLM 源推荐只验证“公开 board 有岗位”，不验证岗位与方向的语义质量；rejected 原因会记录；
  真实调用用 GLM-5.3（环境无 DEEPSEEK_API_KEY，见 §5.5）。
- 自动补源默认关闭；开启后只由 admin ingest 触发（非启动/非用户请求），受
  `jobs.discovery.daily_limit` 限制（默认 1 次/天）。
- 外部搜索 provider 未做真实网络调用（环境无 Tavily/Brave/SerpAPI key）；已用假 HTTP 服务覆盖
  Tavily/Brave/SerpAPI 解析、额度、无 key 回退；DeepSeek tool-call loop 未接（接口已留）。
- 地点 `United States` 使用州缩写 + Remote-USA 等启发式，城市名不带州（如 "Chicago"）可能漏掉。
- 管理员鉴权沿用既有 `requireAdmin`：未带 token 返回 **401**（既有全局语义；本轮未改 401→403）。
- 本轮未接真实 StoreKit/支付；岗位发现本身不收费、不计配额、不调用模型。
- 工作副本干净库 0 账号 / 0 key；真实测试在 `/tmp/v71r21data`，不混入交付库账号。

## 11. 2026-11-17 真实 Tavily + DeepSeek 联调修正

第一次实测：Tavily 返回 6 条，但推荐仍全部来自 LLM 记忆（DoorDash/Cisco/Scribe/TaxGPT/Milliman），5/5 ATS 404。原因：搜索 query 用了 `site:A OR site:B`，Tavily 返回 LinkedIn/Indeed；LLM 未使用搜索结果。

修正：
- `searchForRecommendationMulti` 按 ATS 分别查询：`site:boards.greenhouse.io`、`site:job-boards.greenhouse.io`、`site:jobs.lever.co`；
- Tavily 请求带 `include_domains`；
- 服务端从搜索结果 URL 直接抽取 `board token`，作为候选**先于** LLM 候选合并；
- LLM 只补候选，不能替代真实 URL。

第二次实测（同一临时库，真实 Tavily + DeepSeek）：
- 搜索 3 个 ATS 域，生成 8 个候选；
- **8/8 通过 ATS 实测**：abnormalsecurity 88、databricks 892、moduscreate 15、thatch 29、robinhood 166、roblox 266、collate 17、veeva 859；
- 自动加入 8 个源并 ingest；无人工审批；
- 随后 H-1B FY2023 导入：33,332 行 / 31,873 聚合行 / 5,183 active jobs / H-1B history 4,009（77.3%）。

