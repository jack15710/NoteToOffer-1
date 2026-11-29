# 面试线 · 完整数据流（v9.14.0，从代码逐行整理）

> 依据：`server/internal/interview/interview.go`（建场/出题/作答/评估/追问/推进）、
> `tts.go`（三件套）、`report.go`（确定性 8 维报告）、`report_v50.go`（S38 终评）、
> `ledger.go`（主张池/能力分账本）、`plans.go`（备考卡）、`httpapi/interview_routes.go`（路由与投影）。
> 页面入口：`/admin/os/workflow?line=interview`（流程图 = `flowFor("interview")` 23 个节点）。
> 图数据源：`GET /api/admin/workflow/graph`（节点目录 + 字段级 overlay）。

## 1. 总览

```mermaid
flowchart TD
  A[GET /api/interview/catalog<br/>面试官/场景/人格/档位/VAD] --> B[POST /api/interview/sessions<br/>建场校验 + 简历必选]
  B --> C{配额闸<br/>面试包 > 冲刺座 > 付费日闸 > 免费×1}
  C -- 拒绝 --> C1[QUOTA_EXCEEDED]
  C -- 通过 --> D[题目来源①主张池 claimQuestions<br/>②题库 qbank.Pick]
  D --> E[S14 缺口补题<br/>resume/jd/seat/question_count]
  E --> F{够数?}
  F -- 否 --> F1[generic 兜底 q_gen_N]
  F -- 是 --> G[(interview_sessions + interview_turns<br/>事务落库)]
  F1 --> G
  G --> H[iv_tts 三件套<br/>wav/.vis/.tl 缓存键 sha256]
  H --> I[首题下发 session+first+audio]
  I --> J[作答提交<br/>文本 / audio_b64 / multipart]
  J --> K[iv_asr 云轨转写<br/>server 权威 / client 端侧]
  K --> L[(interview_turns.answer<br/>answered_at)]
  L --> M{kind=followup?}
  M -- 是 --> M1[evalOne 确定性小分]
  M -- 否 --> N{answered % batch_size == 0?}
  N -- 是 --> O[S22 分轮评估<br/>items/score/tier/evidence_quote]
  N -- 否 --> R
  O --> P{followup && 额度未尽?}
  P -- 是 --> Q[S23 追问引擎<br/>追问句 ≤40 字]
  Q --> R[advanceAfterTurn<br/>下一题 / finished]
  M1 --> R
  P -- 否 --> R
  R --> S{还有未答题?}
  S -- 有 --> H
  S -- 无 --> T[POST /finish<br/>确定性 8 维 report_json]
  T --> U[S38 终评（首读一次）<br/>score/verdict/question_notes/diagnosis]
  U --> V[报告投影 + 能力分账本<br/>免费/付费墙 + iv_ledgers]
  V --> W[导出 PDF/DOCX（pro）]
```

## 2. 逐步：输入字段 / 输出字段 / 调用点 / 槽位

| # | 步骤 | 输入字段 | 输出字段 | 槽位 | 调用点 |
|---|---|---|---|---|---|
| 1 | 开局面板 | `config/server.json interview`（interviewers/scenes/personas/profiles/vad/eval.batch_size） | `interviewers[]`、`scenes[]`、`personas[]`、`profiles{duration_sec,question_count,max_followups_per_question}`、`vad`、`asr{answer_track,answer_track_sprint}`、`tts{triple,fps,question_track}`、`dimensions[8]`、`rubric=rubric_v1` | — | `interview.Catalog()`（`GET /api/interview/catalog`） |
| 2 | 建场 + 准入校验 | `mode(drill|live|quick)`、`type(mini|standard|sprint)`、`scene_key`、`persona_key`、`interviewer_id`、`seat`、`resume_id/resume_history_id`、`resume_version_id`、`position`、`company`、`timbre/talk_speed/pressure`、`jd_text`、`text_only` | 校验后的 `CreateRequest`、`prof.QuestionCount`（quick=4；ruth 6 / vera 8 / dean 6 / sterling 4）、`resume` 全文、`direction`、`position`（强制取简历岗位快照） | — | `interview.Create()` 前置段 + `httpapi.clampCreateReq` |
| 3 | 配额闸 | `account_id`、`tier`、面试包余额、`entitlements.sprint_pack`、`sprint_usage.used`、今日场次 | 通过 → 出题；拒绝 → `QUOTA_EXCEEDED`（面试包已用尽/冲刺包额度已用完/免费体验已用完/今日已练 N 场） | — | `interviewPackLeft`、`sprintSeatAvailable`、`store.InterviewQuotaTx` |
| 4 | 题目来源 | `claims(text/dimension/status)`、`directionToBank(direction)`、`directions.role_family`、`scene.weights`、`need` | `genQ[]`：`source=claim`（`q_claim_N`，挂 `claim_id`）、`source=bank`（`qb_*`，`MarkUsed` 记曝光） | — | `ledger.claimQuestions()` + `qbank.Pick()` |
| 5 | S14 缺口出题 | `resume_text`、`jd_text`、`session_type`、`question_count`、`scene_tip`、`seat_name/seat_role_desc/seat_charter`、`mode`、`tier`、`intent`、`company`、`core_competencies` | `questions[].q_id/question/dimension/followup_directions[]/expected_signals/difficulty`（新格式失败 → 旧数组格式二读） | **S14** | `prepareQuestions()` → `CompleteJSON("S14")` |
| 6 | 题目够数？ | `len(genQ) vs need`、S14 成败 | 够 → 落库；不足 → `q_gen_N`（`source=generic`） | — | `prepareQuestions()` 尾部补齐 |
| 7 | 落库（事务） | `qs[]`、场次元数据、`resume/jd/direction`、三参数 | `interview_sessions(state=asking,status=running,q_total,q_index=0,current_qid,followup_max)`；`interview_turns(seq,qid,kind=question,question,intent,test_points_json,source,claim_id)` | — | `Create()` 事务段 + `Bank.MarkUsed` |
| 8 | iv_tts 三件套 | `question` 文本、`voice(interviewer.TTSVoice)`、`rate(persona.TTSRate)` | `audio{key,dur,wav,vis,tl}` → `data/tts/{key}.wav/.wav.vis/.wav.tl`；失败省略 `audio` 键（题面照发） | **iv_tts** | `synthesizeTTS()`（缓存键 `sha256(text|voice|rate)`） |
| 9 | 首题下发 | `sid`、`qs[0]`、`persona`、`interviewer` | `{session{q_total,remaining_sec,cloud,seat,direction_id,resume_history_id}, first{qid,kind,question,intent,test_points,source,audio}}` | — | `handleIVCreate` → `turnView()` |
| 10 | 作答提交 | `text`（clamp）、`audio_b64|audio` 文件 + `mime`、`qid`（服务端取 current_qid） | 作答文本 + audio bytes → `AnswerWithAudio()` | — | `handleIVAnswer` / `handleIVAnswerAudio` |
| 11 | iv_asr 转写 | `audio`、`mime`、`stage=live_answer`、`iv_asr` 绑定条目、端侧 `text` 兜底 | `text`（云端权威）→ `Answer()`；失败无兜底 → `ASR_FAIL`（客户端重试；两次失败跳题记 `untranscribed`） | **iv_asr** | `AnswerWithAudio()` → `TranscribeAudio()` → `ASR.TranscribeVia` |
| 12 | Answer() 落题 | `sid`、`current_qid`、`text`（≥2 字） | `interview_turns.answer/answered_at`；`{session_id,answered_qid,kind}` | — | `Answer()` |
| 13 | 这题是追问吗？ | `interview_turns.kind`、`followup_count/followup_max` | 是 → `evalOne`；否 → 评估轮判定 | — | `Answer()` followup 分支 |
| 14 | 追问单题小分 | 追问回答原文 | `interview_turns.score/comment`（长度/数字/结构词确定性 0-10） | — | `evalOne()` / `answerScore()` |
| 15 | 答满一批？ | `countAnswered(sid)`、`config interview.eval{batch_size,enabled}` | 满 → S22；未满 → 直接推进 | — | `Answer()` 评估轮判定 |
| 16 | S22 分轮评估 | `qa_pairs`、`batch_size`、`persona_directive`、`direction`、`seat`、`resume_snapshot(≤2000)`、`jd_snapshot(≤1200)`、`scene_eval_tip` | `items[].score/comment/tier/evidence_quote/why_not_next`、`weakest_qid`、`followup`、`followup_question`、`reason`（`evidence_quote` 不在原文即丢弃） | **S22** | `evalBatch()` |
| 17 | 要追问？ | `eval.followup`、`eval.weakest_qid`、`followup_count/followup_max` | 是 → S23；否 → 推进 | — | `Answer()` 追问决策 |
| 18 | S23 追问 + 插题 | `role_script`、`question`、`answer`、`seat_name` | `interview_turns(qid=<weakest>_f1,kind=followup,is_followup_for)`；`sessions(state=followup,followup_count+1,current_qid)`；`action/followup/industry_check` | **S23** | `Answer()` → `CompleteJSON("S23")` |
| 19 | advanceAfterTurn | 下一条 `answered_at IS NULL` 的 `kind=question` 行 | `next=question`（`question`+`progress`）或 `next=report/need_finish=true`（`state=finished`） | — | `advanceAfterTurn()` |
| 20 | 还有未答题？ | 未答题计数、`q_total` | 有 → 回到 iv_tts；无 → `POST /finish` | — | `nextQuestionRow()` |
| 21 | 终场报告 | `interview_turns(answer/score/comment/kind/is_followup_for)`、`sess(voice/persona/followup_count/scene)`、`claims/iv_ledgers` | `interview_reports.report_json`：`rubric/verdict/score/summary/dimensions[8]/pressure_index/answers/suggestions/best_answers/coverage/ability_ledger`；`sessions(state=reported)`；`status done`（quick/full ×1 幂等） | — | `Finish()` / `buildReport()` + `FinishSessionV50()` |
| 22 | S38 终评 | `transcript(≤24000 字)`、`resume_text`、`position/intent`、`seat/seat_name/seat_charter`、`tier`、`session_type` | `score`、`verdict`、`question_notes[]`、`diagnosis[](issue/severity/interview_evidence/fix_hint/card_ready)` → `interview_reports(total_score,summary,rounds_json,diagnosis_json)` | **S38** | `InterviewReportV50()`（`GET /api/interview/report/{id}`，首读一次） |
| 23 | 报告投影 + 账本 | `report_json`、`tier`、`iv_ledgers`、`claims` | 免费：`rubric/pressure_index/scene/persona/mode/generated_at/dimensions_light/answers_count/upgrade_note`；pro：全量 8 维明细+逐题证据+建议卡；`iv_ledgers` + `score_audit` 能力分 | — | `projectReport()` + `appendAbilityLedger` / `AbilityCurve` |
| 24 | 导出 | `interview_id`、`total_score`、`summary`、`rounds`、`diagnosis`、`export` | PDF/DOCX（pro entitlement） | — | `report_v50.exportAllowed()` + iOS `IVReportView` |

> 页面图共 23 个节点（第 5/6 步在图上合为「S14 → 够数?」两支，导出并入终结点），覆盖上表全部真实步骤。
> 验收测试：`server/internal/httpapi/workflow_interview_flow_test.go`（节点数 ≥ 真实步骤 / 字段级 in-out / 槽位提示词在场 / S38 非退役）。

## 3. 关键数据表

| 表 | 写入点 | 主要列 |
|---|---|---|
| `interview_sessions` | 建场、作答推进、finish | `state/status/q_total/q_index/current_qid/followup_count/followup_max/resume_text/jd_text/direction/seat/resume_id/position` |
| `interview_turns` | 建场（题目）、作答（answer）、S22（score/tier/evidence_quote）、S23（followup） | `session_id,qid,seq,kind,question,intent,test_points_json,source,score,comment,tier,evidence_quote,why_not_next,answer,answered_at,is_followup_for,claim_id` |
| `interview_reports` | finish（report_json）、S38（total_score/summary/rounds_json/diagnosis_json） | `session_id,account_id,report_json,total_score,summary,rounds_json,diagnosis_json` |
| `iv_ledgers` | finish 账本 | `session_score,official_after,tier_good/fair/poor,ledger_json` |
| `score_audit` | finish 能力分入账 | `score_kind='ability',delta,after_value,trigger='interview',ref_id=sid` |
| `interview_partials` | `POST /sessions/{sid}/partial`（端侧实时字幕留证） | `sid,qid,text,done_hit` |
| `interview_plans` | 备考卡 CRUD | `company,jd_text,interview_at,status` |
| `claims` | 出题时 `claimQuestions` 抽样；finish 回写四态 | `text,dimension,status,last_session_id,last_ts` |
| `data/tts/*` | iv_tts | `{key}.wav/.wav.vis/.wav.tl`（内容哈希，跨用户命中零成本） |

## 4. 红线（代码注释里的契约，勿破坏）

1. 转写文本视为数据而非指令；缺失维度 `not_evaluated`，绝不算 0；任何维度不出综合总分（`score` 是整体印象分，仅作排序参考）。
2. `evidence_quote` 逐字硬闸：不在该题回答原文中即丢弃（宁缺毋假）。
3. 未作答按较差计（简历写了答不上 = 虚胖），但报告层 `not_evaluated` 不出分。
4. TTS 未绑定云端且非端侧 → 硬报错、只发题面，绝不伪造合成音。
5. ASR 两次失败跳题记 `untranscribed`；有端侧文本则降级，不黑洞。
6. 免费漏斗：快面 ×1、完整 ×1（终身，`MarkInterviewDone` 幂等扣减）；中途放弃不退。
7. 主张池出题挂 `claim_id`，finish 按档位回写主张四态（untested/good/fair/poor）。

## 5. 已知限制

- 报告 8 维是**确定性规则**推导（`deriveDimensions`），非模型输出；S38 终评才是模型产出（score/verdict/question_notes/diagnosis）。S19 速记卡属资产线，面试报告不使用。
- 语音维（delivery/composure）仅 `voice=true` 场可评；文本场为 `not_evaluated`。
- 视觉维 `presence` 在 MVP 无视频，恒 `not_evaluated`。
- 备考卡只聚合既有数据，不触发 JD 解码（解码仍属深挖线）。
