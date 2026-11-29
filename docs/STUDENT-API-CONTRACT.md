# 学生端 API 契约（v6.0 · Sprint 0 + W1 M0）

> 服务端唯一真源：`server/internal/httpapi/student_routes.go` + `server/internal/student/*`。
> 信封：`{"ok":true,"data":...}` / `{"ok":false,"error_code":"...","message":"..."}`。
> 鉴权：iOS 走设备号软鉴权（`X-Device-ID` / Bearer），首启自动建号。
> 错误码新增：`TENANT_DENIED`(403) · `SAMPLE_TOO_SMALL`(409) · `PROFILE_MISSING`(409) · `QUOTA_EXCEEDED`(429)。

## 0. 入口与模式（W1-01）

### GET /api/student/entry
```json
{ "mode": "", "has_profile": false,
  "cards": [
    {"id":"student","title":"我是学生","subtitle":"从第一条 brag 到第一份 offer","body":"...","cta":"进入学生模式",
     "bullets":["专业常见方向 4 条","学期路径 + 学校活动","学生简历：教育在前、无实习也合法"]},
    {"id":"professional","title":"我是职场人","subtitle":"深挖 → 圆桌评审 → 模板导出","body":"...","cta":"进入职场模式","bullets":["..."]}
  ],
  "note": "一个账户，两种模式；随时可切换，数据不复制、不丢失。" }
```

### POST /api/student/mode
请求 `{"mode":"student"}`；响应 `{"mode":"student","profile":null,"needs_onboarding":true}`。

### POST /api/student/org-code（社团/校园 code 直达学生模式，W1-01）
请求 `{"code":"DATACLUB30"}`；响应
```json
{"code":"DATACLUB30","kind":"org_code","pro_days":30,"expires_at":"2026-12-10T...","plan":"season","mode":"student",
 "note":"已开通 30 天 Pro 权益（社团/校园计划）；到期后回到 Free"}
```
无效/停用 code → 404 `NOT_FOUND` / 400 `BAD_REQUEST`。

## 1. Onboarding（W1-02）

### GET /api/student/options（公开，无需登录）
```json
{ "schools":[{"id":"demo_school","name":"Cascadia State University (Demo)","domain":"demo.edu","demo":true}],
  "majors":["Computer Science","Information Systems","..."],
  "degrees":["BS","BA","MS","MA","BBA","MEng"],
  "grad_terms":["Spring","Summer","Fall","Winter"],
  "consent_version":"2026-11-student-v1",
  "consent_copy":"你的记录属于你。学校只能看到匿名的 cohort 趋势，看不到你的随记原文。...",
  "steps":["学校（可跳过）","专业 / 学位 / 毕业时间","国际学生？目标方向（可不知道）","隐私说明"] }
```

### POST /api/student/onboarding
请求：`{"school_id":"","major":"Information Systems","degree":"BS","grad_term":"Spring","grad_year":2027,"is_international":false,"target_direction":"","consent_aggregate":true}`
- 必填：`major`、`grad_year`（学校可空：「还没有学校」合法）。
- 响应：`{"profile":{...},"account_mode":"student"}`。

Profile 字段：`account_id, school_id, school_name, cohort_id, major, degree, grad_term, grad_year, is_international, target_direction, visibility, account_mode, consent_version, onboarded_at, created_at, updated_at`。

### GET /api/student/profile → `{"profile":{...}|null, "mode":"student|professional|", "exists":true, "plan":"free|season|annual"}`
### PUT /api/student/profile → 任意白名单字段 patch（同上结构）

## 2. 学生 Home（W1-03）

### GET /api/student/home
```json
{ "mode":"student","major":"Information Systems","grad_year":2027,
  "greeting":"晚上好，花 10 秒记一条。","week_line":"证据够了，把它变成简历",
  "next_action":{"kind":"build_resume","title":"把你记的 1 条，变成第一版学生简历。","body":"...","cta":"生成学生简历","deep_link":"student://resume","rationale":"已经有证据，但还没有简历"},
  "timeline":[{"id":"cal_2026_fall","title":"全职秋招 + return offer","window":"2026 秋（9–12 月）","start":"2026-09-01","end":"2026-12-20","kind":"fulltime_apply","detail":"...","status":"active","deadline":"2026 秋（9–12 月）","source":"calendar"}],
  "streak":{"days":1,"this_week":1,"last_captured_at":"2026-11-10"},
  "readiness":{"direction_selected":true,"brag_count":1,"resume_complete":false,"interview_count":0},
  "school_activities":[{"id":"ao_demo_1","title":"Fall Career Fair（Demo）","type":"career_fair","deadline":"2026-12-01","evidence_to_capture":["投了几家","..."]}],
  "plan":"free",
  "apply":{"total":2,"applied":2,"interviewing":1,"offers":0,
    "items":[{"key":"pick","title":"选 3 个岗位","done":false,"hint":"目标：3 个同方向的岗位"}],
    "next_hint":"再补 1 个岗位就够第一轮了。","note":"投递板只记录你自己的投递；不会自动投递。"} }
```
Next action 优先级（服务端已算好，客户端只展示唯一主 CTA）：
`find_direction` → `record_brag` → `build_resume` → `practice_interview` → `apply_checklist`。

当 `next_action.kind=apply_checklist` 时，`next_action.checklist` 与 Home 的 `apply.items` 同源（4 步：选 3 个岗位 / 每岗一版定制简历 / 完成投递 / 设置跟进）。

### GET /api/student/timeline → `{"nodes":[...],"note":"..."}`

## 3. 方向（W1-04）

### GET /api/student/directions
> `?ai=1` 时尝试 S51 v5 学生模式增强；未配置模型或调用失败自动回落确定性引擎（响应带 `ai_used=false`）。默认（不带 ai 参数）永远是确定性结果，离线可演示。

```json
{ "major":"Information Systems","grad_year":2027,
  "major_preset":["Data Analytics","IT Consulting","Product Ops","Business Analyst"],
  "cohort_baseline":{"available":true,"sample_size":37,"year_range":"2023-2026","source":"school_survey",
    "distribution":[{"direction":"Data Analytics","pct":32,"count":12}],
    "note":"本校近 2023-2026 年 37 人：...（来源：school_survey）（demo 数据，非真实统计）","demo":true},
  "cards":[{"title":"Data Analytics","match":80,
    "reasons":[{"quote":"你的专业是 Information Systems，计划 2027 年毕业","link":"profile:major","source":"profile"}],
    "typical_roles":["Data Analyst","BI Analyst"],"cohort_note":"本校近 2023-2026 年 37 人中 32% 走 Data Analytics（样本 37）",
    "major_note":"Information Systems 常见方向（专业预设，非本校数据）","sponsorship_note":"",
    "reasons_source":"profile","typical_courses":["..."],"suggested_actions":["..."]}],
  "selected":"","prompt":"先选一个主方向，之后可以换；不确定也没关系。","note":"...","ai_used":false }
```
**硬约束**：`cohort_baseline.available=false` 或 `sample_size<10` 时，页面任何位置不得出现「本校 X%」；
`cohort_note` 此时为空字符串。`major_note` 永远标注「专业预设，非本校数据」。

### POST /api/student/directions/resolve `{"direction":"Data Analytics"}`
```json
{ "direction":"Data Analytics","matched":true,"jd_ready":true,"sub_paths":[],"note":"...","directions":{...同上} }
```

## 4. 路径（W1-05）

### GET /api/student/paths?direction=Data%20Analytics
```json
{ "direction":"Data Analytics","major":"Information Systems","title":"IS → 数据分析（本校路径）",
  "source":"school_survey","sample_size":12,"confidence":"high",
  "milestones":[{"id":"...","year":1,"semester":"2024 秋","action":"上 Database Management + 拿到 A",
    "evidence":"课程项目：用 SQL 做一份校园数据看板","deadline":"2024 秋","deadline_kind":"semester_window",
    "kind":"core","source":"school_survey","status":"past"}],
  "courses":["..."],"activities":["..."],"note":"...","school_paths":[] }
```
- 每学期 ≤3 个 action；`deadline_kind` 只有 `semester_window` / `school_deadline`（不编具体日期）。
- `source=school_activity` 的节点用不同样式（学校本地节点）。

### GET /api/student/paths/plan → `{"items":[{"id","title","evidence","deadline","direction","status","created_at"}]}`
### POST /api/student/paths/plan → `{"direction","title","evidence","deadline","source_kind","source_ref"}` → `{"id":"pl_..."}`

## 5. Brag + 活动教练（W1-06）

### GET /api/student/brags → `{"items":[Brag],"note":"只有你能看到原文；学校 Console 永远拿不到这些文本"}`
Brag：`{"id":"we_...","text":"...","occurred_at":"2026-11-10","captured_at":"...","tags":["比赛"],
  "evidence":{"role":"","scale":"","action":"","result":"","number":"","artifact":"","tags":[]},
  "visibility":"private|resume_ok","status":"active","has_evidence":false}`

### POST /api/student/brags
`{"text":"48h 数据分析比赛，3 人队，我负责 SQL 清洗和建模，排名前 10","tags":["比赛","SQL"],"occurred_at":"","visibility":"private","evidence":{...}}`
→ Brag。纯文本即可（10 秒记录）；`text` 为空 → 400。

### POST /api/student/activity-advice
`{"activity":"校内 48h 数据分析比赛","type":"competition","hours":24,"direction":"Data Analytics"}`
```json
{ "verdict":"worth_it|maybe|skip","reason":"...","evidence_to_capture":["团队人数","..."],
  "bullet_draft":"在「...」中担任〔你的角色〕...（待核实：数字与结果请替换成你的真实数据）",
  "alternative":"","source":"rule|llm","disclaimer":"..." }
```
计费：消耗 1 次 AI 教练额度（Free 5/月），超限 429 `QUOTA_EXCEEDED`。

## 6. 学生简历（W1-07）

### GET /api/student/resume
```json
{ "resume":{"resume_id":"ver_stu_...","source":"student_manual","template_id":"","text_chars":0,
    "education":{"school":"Cascadia State University (Demo)","degree":"BS","major":"Information Systems",
      "grad_date":"Spring","location":"","gpa":"3.4","major_gpa":"3.7","relevant_coursework":[],"honors":["Dean List"]},
    "activities":[{"organization":"Data Club","role":"Analyst","dates":"2025-2026","impact":"..."}],
    "created_at":"...","gpa_advice":"GPA <3.5：建议把 major GPA ... 不会自动隐藏","gpa_displayed":true,
    "experience_free":true,"note":"..."},
  "course_suggestion":{"keep":["Database Management","..."],"drop":[],"reason":"...","range":"4-8",
    "default_count":6,"requires_confirmation":true,"source":"major_preset"},
  "templates_note":"复用 20 套 ATS 单栏模板；Free 版 5 套" }
```

### PUT /api/student/resume/education（整对象覆盖 EducationDetails，课程 ≤8）
### PUT /api/student/resume/activities `{"activities":[{organization,role,dates,impact}]}`（≤12）
### GET /api/student/resume/courses/suggestion → `{"suggestion":{...},"note":"只建议，不覆盖；应用前必须由你确认"}`
### PUT /api/student/resume/courses `{"courses":["..."],"confirm":true}` → 学生简历（不 confirm → 400）
### POST /api/student/resume/export `{"format":"pdf"}` → `{"allowed":true,"format":"pdf","quota":{...},"note":"PDF/DOCX 由客户端本地渲染"}`
（PDF/DOCX 走 iOS 现有 `ResumeRenderer` / `DocxWriter`；服务端只扣额度。）

## 6.5 投递板（W1-03 apply_checklist）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/student/applications` | `{applications:[...],count,checklist:{...},note}` |
| POST | `/api/student/applications` | `{company(必填),role,direction,source,url,status,next_action,next_action_at,notes,resume_version_id}` |
| PATCH | `/api/student/applications/{id}` | 局部更新；`status` 改非 saved 时自动补 `applied_at` |
| DELETE | `/api/student/applications/{id}` | 物理删除（学生自己整理） |
| GET | `/api/student/apply/checklist` | 4 步 checklist + 计数 + next hint |

应用对象：`{id,company,role,direction,source,url,status,applied_at,next_action,next_action_at,notes,resume_version_id,created_at,updated_at}`
状态：`saved|applied|interviewing|offer|rejected|withdrawn`（非法 400；跨账户读写 → 404）。
checklist 口径：pick=岗位≥3；tailor=≥3 个岗位绑定 resume_version_id；apply=已投≥3；follow=≥3 个岗位设置 next_action/next_action_at。

## 7. Career Record / 分享 / 权益（W1-08）

### GET /api/student/record
`{"account_id","profile","events":[{"at","kind":"brag|direction|resume|interview|outcome|plan|share","title","summary"}],
 "brags":[...],"plans":[...],"outcomes":[...],"education":{...},"activities":[...],"exported_at","schema_version":"career_record_v1"}`

### GET /api/student/record/export?format=json|md|pdf
- `json`/`md`：文件下载（中文正常）。
- `pdf`：服务端英文一页（Helvetica）；**中文 PDF 由 iOS 本地渲染**（CJK 字体已验证）。

### DELETE /api/student/data `{"confirm":true,"reason":""}` → `{"deleted":{"brags":n,"resumes":n},"note":"..."}`

### POST /api/student/share-card `{"kind":"direction"}` →
`{"id","kind","slug":"sc_xxx","payload":{"major","direction","grad_year","brag_count","streak_days","resume_complete","interview_count","badge"},"valid":true,"note":"...","referral_code":"PP-XXXXXX"}`
（payload 绝不含 brag 原文/简历全文。）

### GET /api/student/share/{slug}（公开）→ 同上（无 referral_code）

### GET /api/student/referral → `{"code":"PP-XXXXXX","redeemed":0,"reward_ai_actions":3,"link":"https://notetoooffer.app/i/PP-XXXXXX"}`
### POST /api/student/referral/redeem `{"code":"PP-XXXXXX"}`

### GET /api/student/entitlements
`{"plan":"free","quotas":[{"feature":"ai_actions","plan":"free","limit":5,"used":1,"remaining":4,"window":"2026-11","reset_at":"2026-12-01"}],"prices":{"season_usd":14.99,...},"notes":[...]}`

### POST /api/student/outcome `{"term":"2027 Spring","type":"internship","employer":"Acme","role":"Data Analyst"}` → `{"outcome":{...},"note":"自报数据：标记 self_reported，不伪造 verified"}`

## 8. 学校 Console（Web，非 iOS）
- 页面：`/school/login`、`/school/:id/overview|students|reports|content|settings`
- API：`/api/school/:id/overview|students|report.csv|report.pdf|metrics|paths|activities|settings`
- 鉴权：`Authorization: Bearer <school_admin_token>` 或 `pp_school` cookie；
  跨校访问 → 403 `TENANT_DENIED`。
- Demo：school `demo_school`，token `demo-school-admin-token`（203 名学生、9 条路径、6 个活动）。

## 9. 配额（配置中心 → 学生域）
| key | 默认 | 说明 |
|---|---|---|
| free.ai_actions_per_month | 5 | Free AI 教练/月 |
| free.direction_per_90d | 1 | Free 方向重匹配/90 天 |
| free.resume_exports_per_month | 1 | Free 导出/月 |
| free.interviews_per_month | 1 | Free 面试/月 |
| free.template_count | 5 | Free 模板数 |
| student.season.price_usd | 14.99 | 投递季 |
| student.season.days | 90 | |
| student.season.ai_actions | 60 | |
| student.season.interviews | 6 | |
| student.annual.price_usd | 29.99 | |
| student.annual.ai_actions | 150 | |
| student.annual.interviews | 12 | |
| interview_pack.price_usd | 9.99 | |
| interview_pack.size | 5 | |
| campus_crew.pro_days | 90 | |
| org_code.pro_days | 30 | |
| referral.reward_ai_actions | 3 | 双方奖励 |
