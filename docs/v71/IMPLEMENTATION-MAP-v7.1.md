# PivotPath v7.1（r2）实现对照表

> 基线：v9.15.3（工作副本将放 `work/PivotPath-v7.1-dev`）
> 依据：r2 `00–11` + `12-REPORT-AND-BUDGET-ADDENDUM.md`（评审意见展示/预算/缺口补齐）
> 已确认：P1 4.3、B1/B2 快照链、P2 1.0 十块、首页 1+2+状态条、学生模式、merge 仅 19.99、预算 100k/80k、B001≤5k。
> 本文是实施对照；未写代码前以本文为契约。

## 0. 本轮新增/关键决策

| 项 | 决定 |
|---|---|
| 评审报告 | 新增「评审意见页」：五席完整意见 + findings 正文 + 关键词/面试准备；报告→确认→修改 三段在付费墙前 |
| 预算 | P1/P2 输入 ≤100k、输出 ≤80k tokens；B001 ≤5k；不因预算降级模型 |
| 上传版本 | 上传写 `resume_history(source=upload,is_master=0)` + snapshot.source_history_id（首页最近简历有内容） |
| 文档矛盾 | 按修正语义实现：P2 10-block/user_text；review 绑 snapshot；rewrite 唯一键 (review_id,submission_id)；表名 resume_snapshots/source_history_id |
| Staleness | 完整实现（answers/approvals/profile 变 → stale；JD/简历变 → 新 review；真 JD 重跑 P1） |
| 公司研究 | 本期不开放；固定空/NO |
| G8–G13 | 全部做（清洗编辑/评审意见/生成前检查/结果 inline 编辑/banner/未验证声明） |

## 1. 对照表

### 1.1 全局 / 首页 / 模式

| 需求 | 页面 | API | 表 | 验收 |
|---|---|---|---|---|
| 首启两卡，写 account_mode | 改造 StudentEntryView→ModeSelectView | 复用 POST /api/student/mode、GET /api/student/entry | student_profiles.account_mode + kv | A-P2 |
| 首页 1 主 CTA + 2 次卡 + 状态条 + 最近简历 | 改造 HomeView | GET /api/resume/history、GET /api/paywall/entitlements、新增 GET /api/home/status | resume_history、entitlements、quota_wallets、work_events、interview_sessions | A-P1 |
| 能力地图（首启一次） | 新建 CapabilityMapView | GET /api/config/public | config_items(feature.*) | A-P1 |
| 5 Tab 保留；学生换皮 | 改造 RootTabView | — | — | A-P1/A-P2 |

### 1.2 简历输入 → 清洗 → 评审

| 需求 | 页面 | API | 表 | 验收 |
|---|---|---|---|---|
| 上传/粘贴 → B1/B2 → snapshot | 改造 ResumeInputView | POST /api/resume/snapshots | resume_snapshots/resume_units/resume_profiles、resume_history(source=upload)、units_cache | A-R1 |
| 清洗确认：notes/units/profile.name；可编辑重切 | 新建 CleaningConfirmView | PUT /api/resume/profile；POST /api/resume/snapshots（重新切分） | 同上 | A-R1b |
| 输入字段 + 发起评审（先 queued） | 同上 | POST /api/resume/reviews | review_runs(snapshot_id, candidate_context, output_language, merge_session_id) | A-R2/A-P4 |
| 等待页/圆桌动图 | 改造 RoundtableLiveView + 新建 ReviewWaitingView | GET /api/resume/reviews/{id} | review_runs(status) | A-R2 |
| P1 4.3（100k/80k，preprocessing_notes，target_text_head） | 无 UI（worker） | — | review_runs.p1_output/derived_json/validation_json/score_json、llm_calls | A-R2 |
| 报告页：综合/记分卡/五席一句话 | 改造 ReviewReportView | GET /api/resume/reviews/{id} | review_runs | A-R2 |
| **评审意见详情（五席完整）** | 新建 ReportOpinionsView（或报告页区块） | 同上 | p1_output.panel/expert_assessments | A-R7 |
| **findings 正文/筛选** | 报告页 | 同上 | p1_output.consolidated_findings | A-R7 |
| **面试准备/关键词三组** | 报告页折叠 | 同上 | p1_output.synthesis/keyword_plan | A-R7 |
| 成长计划 CTA | 报告页 | POST /api/growth/actions | growth_actions | A-R2 |

### 1.3 确认 → 模板 → 付费墙 → P2 → 结果

| 需求 | 页面 | API | 表 | 验收 |
|---|---|---|---|---|
| 问答 + 修改卡 + 顶部汇总 + 生成前 checklist | 改造 EditCardsFlowView→ReviewConfirmView | POST /api/resume/reviews/{id}/submit | review_submissions(answers/user_text) | A-R3/A-R8 |
| 补答重跑（只 P2，软顶 10） | 确认页 | POST /api/resume/reviews/{id}/rerun | rewrite_runs | A-R3 |
| 模板页 + 汇总（5席/N问题/M修改/K批准） | 改造 TemplatePickerView | GET /api/config/public | config_items | A-R5/A-R8 |
| 生成 → 付费墙（免费/3.99） | 模板页 | POST /api/resume/reviews/{id}/generate | rewrite_runs、entitlements、quota_wallets | A-P4/A-Pay2 |
| P2 1.0（10 blocks，user_text，完整 resume JSON） | 新建 RewriteProgressView | GET /api/resume/rewrites/{id} | rewrite_runs.p2_input_json/p2_output_json/validation_json/stale | A-R4 |
| 结果页：完整简历/变更/warnings/下载 | 改造结果页 | GET /api/resume/rewrites/{id}、.../download | resume_history(review_rewrite,is_master=1)、resume_exports、capture_usage | A-R5 |
| 结果 inline 编辑 / src-ops diff / skipped 原因 | 结果页 | 本地写回 JSON + 重渲染 | resume_history | A-R9 |
| 换模板（不重调 LLM） | 结果页 | POST /api/resume/rewrites/{id}/template | resume_exports | A-R5 |
| 体检 diag（只读，3.99/标准） | 新建 DiagView | POST/GET /api/resume/diagnostics | review_runs(kind=diag)、quota_wallets(diag) | A-P5 |

### 1.4 变体 / 方向

| 需求 | 页面 | API | 表 | 验收 |
|---|---|---|---|---|
| 标准变体（主简历+JD，Flash） | 新建 VariantView | POST /api/resume/variants、GET/download | variant_runs、resume_history(variant_mode=standard) | A-P6 |
| 3.99 轻量对齐（无主简历） | VariantView 空态 | POST /api/resume/variants(mode=light) | variant_runs、resume_history(variant_mode=light) | A-P5 |
| 方向探索（免费 1 次） | 改造 DirectionView | POST/GET /api/directions/explore | direction_runs、quota_wallets | A-P3 |

### 1.5 Brag / merge / 教练

| 需求 | 页面 | API | 表 | 验收 |
|---|---|---|---|---|
| 账本 Z0–Z6，无 merge/状态 | 改造 CaptureTabView+StudentBragView→BragLedgerView | GET /api/captures | work_events、weekly_digests | A-B1/A-B2 |
| 记一笔/整理卡/搜索/待补全 | 改造 BragComposer/BragDetail | POST/PUT/GET /api/captures、/retry | work_events | A-B1/A-B2 |
| 3.99 周整理/问账本 | 账本页 | POST /api/brags/organize、/ask | weekly_digests、quota_wallets | A-B3 |
| 教练（引用条目，5/50/50） | 新建 CoachView | POST /api/coach/ask | quota_wallets(coach) | A-P5/A-P6 |
| merge（仅 19.99，B001） | 改造 IntegrationWizardView→MergeSessionView | POST /api/brag/merge-sessions + scope/extract/facts/complete | merge_sessions、review_runs.merge_session_id、capture_usage | A-B4/A-R6 |
| episodes | 账本/merge | GET/POST/PUT/DELETE /api/episodes | episodes、work_events.episode_id | A-D5 |

### 1.6 支付 / 配置 / Admin

| 需求 | 页面 | API | 表 | 验收 |
|---|---|---|---|---|
| 权益矩阵 + 3 SKU + 恢复/退款 | 改造 PaywallView/MeView | GET /api/paywall/config、POST /api/payments/restore、POST /api/admin/payments/{id}/refund | entitlements(+revoked_at)、purchases/payment_orders、config_items | A-Pay1/A-Pay2 |
| 额度钱包/账本 | 我的/首页 | GET /api/config/public | quota_wallets/quota_ledger_entries | A-Pay2 |
| Admin：SKU/配额/提示词/P2 map/发布/审计 | 改造现有 6 域 | GET/POST /api/admin/config、drafts/approve/publish/rollback | config_items/config_versions/prompt_versions/p2_input_map_versions/admin_config_audit | 06 §9 |
| 预算配置 | 提示词/模型页 | 同上 | config_items(model.p1_budget_in=100000 等) | 06 §9 |

### 1.7 数据 / QA

| 需求 | 表/动作 | 验收 |
|---|---|---|
| 迁移只加不改 | 19 张新表 + 4 处加列（见下） | A-D1：二次启动零写入 |
| 一致性 | review↔snapshot/hash；submission↔review；rewrite 唯一键；merge 不建 history | A-D2/A-D3 |
| 成本 | llm_calls 扩列 | A-D4 |
| 报告/三段展示 | 07 新增 A-R7/A-R8/A-R9 | W1–W5 |

## 2. 迁移清单（编号 = schema max+1）

`work_events.episode_id`；`resume_snapshots`；`resume_units`（或 units_json）；`resume_profiles`；`resume_exports`；`review_runs`（snapshot_id/derived_json/validation_json/score_json/candidate_context/output_language/merge_session_id）；`review_submissions`（user_text_json）；`rewrite_runs`（p2_input/p2_output/validation/stale）；`growth_actions`；`episodes`；`weekly_digests`；`merge_sessions`；`capture_usage`；`quota_wallets`；`quota_ledger_entries`；`variant_runs`；`direction_runs`；`units_cache`；`config_items`；`config_versions`；`prompt_versions`；`p2_input_map_versions`；`admin_config_audit`。
加列：`resume_history.is_master/variant_of/variant_mode`；`entitlements.revoked_at`；`llm_calls`（biz_type/slot/prompt_version/ref_id/model/cost_usd/tokens_cache_read）；`work_events.episode_id`。

## 3. 里程碑

M0 迁移+契约测试 → M1 快照/P1/报告（含意见页） → M2 确认/模板/付费墙/P2/结果 → M3 brag 账本/教练 → M4 merge/变体/方向/首页 → M5 Admin/QA（W1–W5 + A-R7/8/9）。
