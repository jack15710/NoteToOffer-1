# Admin Console 2.0 / Growth OS API 契约（v6.0）

> 鉴权：`Authorization: Bearer <admin-token>`（`data/admin-token.txt`）；页面用 `/admin/os/login` 表单 → HttpOnly cookie。
> 信封与错误码同学生端（`{ok:false,error_code,message}`）；新增 `CONFIG_OUT_OF_RANGE` / `CONFIG_LOCKED` / `LLM_ROUTE_MISSING` / `LLM_BUDGET_EXCEEDED` / `COMPLIANCE_BLOCKED`。

## 1. 配置中心

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/admin/config/parameters` | 全部参数（含影响/成本公式/风险/审批/回滚说明） |
| POST | `/api/admin/config/parameters` | 直接改值 → **自动生成 draft 发布单**（安全路径） |
| POST | `/api/admin/config/releases` | 建发布单 `{note, items:{key:value}}`，自动影响模拟 |
| GET | `/api/admin/config/releases` | 最近发布单 + 当前 `config_version` |
| GET | `/api/admin/config/releases/{id}` | 单张发布单（items/simulation/approvals） |
| POST | `/api/admin/config/releases/{id}/simulate` | 重算影响模拟（只读） |
| POST | `/api/admin/config/releases/{id}/approve` | 审批 `{actor,note}`；双人审批参数需两个不同 actor |
| POST | `/api/admin/config/releases/{id}/canary` | 灰度 `{pct:5}` |
| POST | `/api/admin/config/releases/{id}/publish` | 发布（写回参数 + 推进 `cfg_*` 版本 + 审计） |
| POST | `/api/admin/config/releases/{id}/rollback` | 回滚 `{reason}` |
| GET | `/api/admin/config/audit` | 审计（谁/何时/改了什么） |

状态机：`draft → approved → canary → published → rolled_back`（非法跃迁 400）。

**热下发**：发布后 `config_parameters.value_json` 立即生效；`GET /api/config/public` 返回 `cfg_version` 且参与 ETag。
**模拟口径**：线性估算（`cost_formula` / `revenue_formula`），示例：`free.ai_actions_per_month +1 ≈ +$0.006/活跃/月`。

## 2. 实验

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/admin/experiments` | 列表（含变体） |
| POST | `/api/admin/experiments` | `{name,hypothesis,unit,primary_metric,min_sample,holdout_pct,variants:[{key,name,weight,is_control,payload}]}` |
| POST | `/api/admin/experiments/{id}/status` | `{status:draft|running|paused|ended}` |
| POST | `/api/admin/experiments/{id}/assign` | `{unit_id}` → `{variant}`（持久化，重复调用同值；holdout 返回 `holdout`） |
| POST | `/api/admin/experiments/{id}/convert` | `{unit_id,metric}` |
| GET | `/api/admin/experiments/{id}/results` | `{variants:[{exposures,conversions,rate_pct,lift_pct,p_value,is_winner}],decision,winner,note}` |

`decision`：`insufficient_sample`（任一变体 < min_sample，**不宣布 winner**）/ `winner_declared`（lift>0 且 p<0.05）/ `no_winner`。

## 3. LLM Profiles / 路由 / 成本

| 方法 | 路径 | 说明 |
|---|---|---|
| GET/POST | `/api/admin/llm/profiles` | 档案（provider/model/温度/max_tokens/兜底/预算/允许任务）；api_key 只存掩码 |
| GET/POST | `/api/admin/llm/routes` | 路由 `{task_type,audience,platform,language,campaign,profile_id,weight,priority,enabled}` |
| GET | `/api/admin/llm/usage` | 30 天按 feature 的调用数/成本/失败 |

解析规则：`task_type + audience + platform + language + campaign` 过滤 → 加权选择（按 unit 稳定）；
无路由 → `LLM_ROUTE_MISSING`；日预算超限 → `LLM_BUDGET_EXCEEDED`。
任务类型：`student_direction` / `student_path` / `student_activity` / `student_course` / `student_resume` / `growth_content` / `growth_inbox`。

## 4. Prompt 版本

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/admin/prompts/versions` | 注册表（slot/version/status/checksum） |
| POST | `/api/admin/prompts/versions/seed` | 扫描 `config/prompts` 重新注册（幂等） |
| GET | `/api/admin/prompts/sync` | 双目录一致性（server/config + onekey/config 必须字节一致） |

已注册：S51 v5、S53 v7、S57 v4、S58 v1、S59 v1、s34v2 v5、S14 v5、S23、S38 v4、G1 v1、G2 v1。

## 5. 指标 / 事件字典

- `GET /api/admin/metrics/dictionary?scope=student|professional|business|ai|growth|quality`（34 条）
- `GET /api/admin/events/dictionary`（19 条，含 props 契约）

## 6. Growth OS

### CRM
| 方法 | 路径 |
|---|---|
| GET/POST | `/api/admin/growth/contacts` |
| POST | `/api/admin/growth/contacts/{email}/unsubscribe` |
| GET/POST | `/api/admin/growth/campaigns` |

### 内容工坊
| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/admin/growth/content/generate` | `{campaign_id,platform,goal,audience,tone,brief,variants}` → 3 版；含 compliance lint（承诺词 → `risk_flags` + `pending`） |
| GET | `/api/admin/growth/content?campaign=&status=` | 列表 |
| POST | `/api/admin/growth/content/{id}/approve` | 审批 |
| POST | `/api/admin/growth/content/{id}/reject` | 驳回 `{reason}` |

### 排期/发布
| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/admin/growth/schedule` | `{content_id,platform,scheduled_at}` |
| POST | `/api/admin/growth/publish/{post_id}` | `x/email` 直发；`reddit/tiktok/linkedin/instagram` → assisted 人工任务（不自动登录） |

### 人工待办（Human Task Center）
| 方法 | 路径 |
|---|---|
| GET | `/api/admin/tasks?status=` |
| POST | `/api/admin/tasks/{id}/claim|complete|skip|snooze` |

`complete` 需 live URL（或显式 `unverified`）；`skip` 必填原因；全部动作写 `ops_task_events`。
页面：`/admin/os/tasks`（复制素材 / 打开平台 / 回填 URL / 完成）。

### 收件箱 / 自动化 / 归因
| 方法 | 路径 |
|---|---|
| GET/POST | `/api/admin/growth/inbox`、`POST /api/admin/growth/inbox/{id}/reply|draft|auto-reply` |
| GET/POST | `/api/admin/growth/automations` |
| GET | `/api/admin/growth/analytics` |

合规：退订/抑制名单永不营销；每联系人每周营销动作 ≤ `freq_cap_week`（默认 2）；退款/法律/签证类邮件不自动回复。
