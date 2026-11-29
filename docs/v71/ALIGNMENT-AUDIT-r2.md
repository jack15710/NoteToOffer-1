# v7.1 r2 产品方案 vs 原始 Prompt 1/2 文档 · 对齐审核

> 原始文档：`/Users/hejie/Documents/NewWorld/PiovtPath/提示词工程claude,gpt/V4.2+/0-定稿用于本版本9.14开发的prompt1，以及prompt2，以及前后端方案.md`
> 产品方案：`.../PivotPath-v7.1-Rebuild-Spec-20261116-r2/00–11`
> 结论：**核心 Prompt 契约（P1 4.3 / P2 1.0 / B1–B8）已对齐；但不是"完全对齐"**——
> 发现 **11 处文档互相矛盾**（其中 3 处会直接害到实现：C1/C3/C10）、**16 处原始要求未落入 r2**、**2 处预算数字冲突**。
> 本文件只做审核，不改产品决策；需要你拍板的集中在 §4。

---

## 1. 已对齐（✅）

| # | 原始文档要求 | r2 方案 | 证据 |
|---|---|---|---|
| A1 | P1 输入含 `PREPROCESSING_NOTES`、units、JD、company、job title、candidate context、verified company info、research flag | 05 §3.1 全部列出 | `05:79-88` |
| A2 | B001 走 `OPTIONAL_CANDIDATE_CONTEXT`，不是 R unit | 05 §3.1 + 03 §2.8 + 07 A-R6 | `05:85-90`、`03:277-279`、`07:113-124` |
| A3 | P1 不输出整份简历、minified JSON | 05 §3.1/3.3 | `05:90-93`、`05:147` |
| A4 | operation 用 `target_text_head`，不输出 `original_text` | 05 §3.3 | `05:122-147` |
| A5 | `target_text_head` 校验（前 8 词；不匹配 `target_mismatch` 隐藏该 op，不整单拒收） | 05 §4.1 | `05:174` |
| A6 | findings 不引用 E/Q，只引用 R/J/M | 05 §3.3 + 04 §4 | `05:143`、`05:180` |
| A7 | `expert_assessments` 用 observations + criterion_scores（固定五维顺序） | 05 §3.2 | `05:108` |
| A8 | 后端派生 original_text/expert_ids/jd_requirement_ids/priority/question_ids/双向关联/projected set | 05 §3.3 + §4.3 | `05:144-145`、`05:191` |
| A9 | 五维权重 30/25/20/15/10，后端 half-up，<70% → overall null | 05 §3.4 | `05:149-164` |
| A10 | B1 清洗七步（编码/控制字符/模板残留/bullet 归一/合行/notes） | 05 §2.1 | `05:30-38` |
| A11 | B2 切分（一行一 unit、子 unit `R027.1`、join=cleaned text、重试+规则回落、ID 不可变、4 位仅 >999） | 05 §2.2 | `05:40-55` |
| A12 | Profile 抽取（姓名/联系方式移出；P1 只看 headline；P2 用 profile 生成 header；profile.name 生成前必填） | 05 §2.3 + 03 §2.1.2 | `05:57-62`、`03:112-124` |
| A13 | `resume_snapshots/resume_units/resume_profiles/resume_exports` | 03 §2.1.1/2.1.2/2.4.1 | `03:81-124`、`03:206-218` |
| A14 | P2 固定 10 blocks（RESUME_UNITS/PROFILE/TARGET/APPROVED_OPERATIONS/CANDIDATE_ANSWERS/DO_NOT_CHANGE/TERMS/KEYWORD_GUIDANCE/STRUCTURE_GUIDANCE/EMPHASIS_HINTS） | 05 §5.1 | `05:197-211` |
| A15 | 无独立 `MODIFIED_REVISIONS`；用户编辑进 `user_text` | 05 §5.1 + 03 §2.3 | `05:233`、`03:170` |
| A16 | 无独立 `CANDIDATE_CONTEXT`；B001 只进 P1 | 05 §5.1 + 10 §7 | `05:234`、`10:93` |
| A17 | P2 输出完整 `resume.sections` + `src/ops` | 05 §5.2 | `05:240-271` |
| A18 | `applied_operations/dropped_units/polish_log/changes_summary/warnings` | 05 §5.2 | `05:265-269` |
| A19 | 模板只读 `resume` JSON；预览编辑只改 JSON、无 LLM、重渲染 | 05 §5.4 | `05:300-305` |
| A20 | P2 校验：placeholder/Markdown、src/ops、unit 全覆盖、数字守卫、protected facts、terms、language、profile.name、长度 | 05 §5.3 | `05:287-298` |
| A21 | API 链路 snapshot → review → submit → rewrite（先 queued 再异步） | 04 §2/§3/§5/§6 | `04:63-311` |
| A22 | 清洗确认页（preprocessing_notes / cleaned_text / units / profile.name） | 02 §2.3.1 + 09 原型 | `02:143-152` |

---

## 2. 矛盾（❌ 必须修正；均为文档一致性问题，不改产品决策）

| # | 位置 | 现文案 | 与谁冲突 | 建议修正 |
|---|---|---|---|---|
| C1 | `11-CODE-AGENT-PROMPT.md:208` | 红线"**不让 P2 丢 modified/context**" | 同文件 `:76` 与 `05 §5.1` 已明确"不再有 MODIFIED_REVISIONS/CANDIDATE_CONTEXT" | 改为"不让 P2 丢 user_text/approved operations；B001 只进 P1" |
| C2 | `11:102` | M2 "review_submissions 存 approved/answers/**modified**" | `03 §2.3` 字段为 `user_text_json` | 改为 "approved/answers/user_text" |
| C3 | `04-API-CONTRACT.md:305` | generate 步骤 3 "组装 P2 输入（含 **modified revisions / candidate context**）" | `05 §5.1` 10 blocks | 改为 "按 05 §5.1 组装 10 blocks（user_text 在 operation 内）" |
| C4 | `04:146` | 错误 "`NOT_FOUND`：**history** 不属于本人" | review 入参已改为 `snapshot_id` | 改为 "snapshot 不属于本人" |
| C5 | `03-DATA-MODEL.md:519` | 一致性 "一个 review 绑定一个 `resume_history.id + resume_hash`" | `review_runs` 字段是 `snapshot_id` | 改为 "review 绑定 `snapshot_id + resume_hash`（snapshot.source_history_id 指向 history）" |
| C6 | `07-QA-ACCEPTANCE.md:175` | A-D2 "review 绑定 **history**/hash" | 同上 | 改为 "review 绑定 snapshot/hash" |
| C7 | `03:521` | "一个 rewrite `(review_id, submission_id, template_id)` 唯一" | 同文件 DDL `UNIQUE(review_id, submission_id)`（`03:201`） | 二者统一：建议 DDL 唯一键 `(review_id, submission_id)`；模板切换只重渲染不新建 rewrite |
| C8 | `06-ADMIN-CONFIG.md:132-133` | `model.p1_budget_out=25000`、`model.p2_budget_out=6000` | 原始文档：P1 目标 18K/硬顶 24K；P2 <9,000 tokens（`原文档:274`、`:954`） | 改为 P1 目标 18K/硬顶 24K、P2 9K；或明确"以 06 为准"（需你拍板，见 §4） |
| C9 | `08-IMPLEMENTATION-PLAN.md:35` | "免费终身 1 **套**/标准 13 月" | 产品口径"1 场评审" | 改错别字"1 场" |
| C10 | `03-DATA-MODEL.md:45` + `02:104` | 03 说 `resume_history.source = review_rewrite\|variant`（上传不写 history）；02 首页"最近版本"读 `GET /api/resume/history` | 上传后到第一次 P2 之前，首页"最近简历/版本"为空；与基线行为（upload 写 history）不同 | 二选一：①上传仍写 `resume_history(source=upload)`；②首页最近简历改读 snapshot。需你拍板 |
| C11 | `05:66` vs `03:84` | 05 写 `resume_snapshot(... history_id ...)`；03 写 `resume_snapshots(... source_history_id ...)` | 迁移建表字段名不一致 | 统一表名 `resume_snapshots`、字段 `source_history_id` |

---

## 3. 原始要求未落入 r2（⚠️ 需补齐或明确"不做"）

| # | 原始文档要求 | r2 现状 | 影响 | 建议 |
|---|---|---|---|---|
| G1 | P1 调用设置：温度 0.2–0.3、JSON mode、`max_tokens ≥40k`、reasoning tokens 单独记账（原 `:1053-1057`） | 05/06 未写 | P1 易截断/成本不可归因 | 写入 05 §3 或 06 模型配置；`llm_calls` 记 reasoning tokens |
| G2 | P1 硬校验失败：**一次定向 repair call**，再失败整单重试（原 `:1061`） | 05 §4.1 只列校验项，未写 repair 流程 | 真实模型偶发坏 JSON 时无兜底 | 补 B4 repair 策略（与 P2 的 auto-repair 对齐） |
| G3 | P2 分页溢出：试渲染超 `max_pages` → 用更小 `max_words` 重调一次；仍超用紧凑模板并警告（原 `:1139`） | 05 §5.3 只写 "length/max_words/pages" | 长简历可能溢出 | 补 B7 溢出处理 |
| G4 | P2 语言检查用脚本比例（script ratio），header name 必须等于 profile.name（原 `:1134`） | 05 只写 "language + profile.name 一致" | 中英混排可能漏检 | 明确 script-ratio 校验 |
| G5 | P2 warnings 的 code 枚举、polish_log ≤15、changes_summary ≤8、target <9,000 tokens（原 `:951-954`） | 05 §5.2 只给 schema 骨架 | 输出可能失控 | 写入 05 §5.2 约束 |
| G6 | Staleness 规则：answers/approvals/profile 变 → rewrite `stale`；JD/简历变 → 新 review；真 JD 到达 → 重跑 P1 且旧 approvals 不复用（原 `:1172`） | 03 只有 `rewrite_runs.stale` 列；无行为规则/端点 | 旧结果可能被误用 | 补 04/05 的 staleness 规则与 UI "Out of date" |
| G7 | Prompt 注入卫生：转义 content 内的 closing tag、单 unit 长度上限 ~2,000 字符（原 `:1040-1042`） | r2 未提 | 注入/超长 unit 风险 | 写入 B1/B2 或 B3 输入组装 |
| G8 | 清洗确认页可**编辑 cleaned_text 并重新切分**（原 `:1181`） | 02 §2.3.1 只写"预览" | 用户无法修正解析错误 | 明确是否提供 edit/re-split；若不做需在 02 写"只读" |
| G9 | 报告页含 **interview prep（likely_questions/interview_preparation）**、关键词覆盖（matched/weak/not-to-claim）、专家面板折叠（原 `:1184-1187`） | 02 §4 未列 interview prep；关键词只有 keyword_plan；五席卡在 | 报告信息缺失 | 02 §4 补三块（09 原型也缺） |
| G10 | 确认页：**全选 ready**、依赖自动勾选/取消、同 unit 冲突徽章、用户改出新 claim 的 warning、生成前 checklist（未答 P1 问题/冲突/缺 name，可带警告继续）（原 `:1196-1201`） | 02 §5 只有状态/占位符/依赖"提示" | 交互缺失，易误操作 | 02 §5 补齐；QA 增加断言 |
| G11 | 结果页：**inline 编辑（无 LLM）+ 用 src/ops 做 diff + 展示 skipped operations 及原因**（原 `:1204-1206`） | 02 §8 只有预览/模板/下载/变更/提醒 | 用户无法微调/看不到跳过原因 | 02 §8 补齐 |
| G12 | 无 JD 时的 banner（"No JD provided... Paste a real JD"）（原 `:1179`） | 02 无；09 只有输入框 placeholder | 用户不知道分数基于通用 JD | 02 §2/§4 补 banner 文案 |
| G13 | "Unverified claims" 提示 + 输入变化时 "Out of date" 标签（原 `:1212-1214`） | r2 无 | 合规/信任风险 | 02/05 补 |
| G14 | P1 输入 `OPTIONAL_VERIFIED_COMPANY_INFORMATION` 与 `EXTERNAL_RESEARCH_AUTHORIZATION`（原 `:1046-1052`） | 05 §3.1 列出，但 04 的 review 请求无对应字段 | 后端只能硬编码空/ NO | 04 增加可选字段，或注明固定 NO/空 |
| G15 | P2 `TARGET.constraints {max_pages, max_words, date_style}` 由用户/表单给定（原 `:836`、`:899`） | 05 §5.1 保留字段，但 04 没有设置入口、03 没有存储 | 长度/日期风格只能硬编码 | 明确默认值，或加 profile/模板约束字段 |
| G16 | B5 触发前置：profile.name、snapshot 未变、review 未 stale（原 `:1103`） | 04 §6 只校验 profile.name；无 snapshot/stale 校验 | 旧结果可能用到已变输入 | 与 G6 一起补 |

---

## 4. 需要你拍板（只列原文档与 r2 冲突、且不属于"已确认"的项）

> 已确认过的（P1 4.3 新字段、B1/B2 快照链、P2 1.0 十块、首页 1+2+状态条、学生模式、merge 只在 19.99 等）我不再问。

1. **P1/P2 预算以谁为准**：原始文档 P1 18K/硬顶 24K、P2 <9K；r2 `06` 写 25K/6K。选 A：按原始文档改 06；选 B：按 06 改原始口径（并说明为何）。
2. **C10 上传是否写 `resume_history`**：上传只写 snapshot（r2 现状）会让首页"最近简历"在首次 P2 前为空。选 A：上传仍写 `resume_history(source=upload)`（保持首页有内容）；选 B：首页最近简历改读 snapshot（需 02/04 改接口）。
3. **§3 的 G8–G11（清洗编辑/报告 interview prep/确认页全选与冲突/结果页 inline 编辑）**：这些是原始前端要求，r2 02/09 没写。选 A：按原始文档补进 02/09 与实现；选 B：本期不做（请在 02 明确"不做"并去掉原始文档对应句）。
4. **G6/G16 staleness**：是否本期实现完整 stale 规则（rewrite 标 stale、UI Out of date、真 JD 重跑 P1 且不复用旧 approvals）？还是仅保留 DB 列？
5. **G14/G15 公司研究与输出约束**：`verified_company_information` / `external_research_authorization` 是否开放？`max_pages/max_words/date_style` 用默认值还是给用户设置入口？

---

## 5. 审核结论

- **P1/P2 核心契约、后端 B1–B8、快照链、10-block、src/ops、校验项**：与原始文档一致 ✅。
- **阻断项**：C1–C7 是文档自相矛盾（尤其 C1 "不让 P2 丢 modified/context" 与 10-block 方案直接相反），建议先改文档再开发；C8 预算冲突需你定。
- **缺口项**：G1–G14 多为原始文档明确要求、r2 简化掉的内容；其中 G8–G13 涉及产品交互，需你确认"保留/不做"，我不会自行取舍。
- 确认后我按 r2 重出**实现对照表（v7.1-r2 版）**，再从 M0 开始（迁移 + 契约测试），不写 UI。
