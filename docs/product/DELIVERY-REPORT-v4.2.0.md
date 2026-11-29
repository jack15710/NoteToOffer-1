# PivotPath v4.2.0 交付报告（收口 F1-F13 + 投递预演 D13）

- 交付日期：2026-11-05
- 基线：`pivotpath-v3.14-3.1-full-mac`（VERSION.txt 首条 v4.0.0）
- 需求来源：`pivotpath-prd-v4.2-2.md` + `pivotpath-coldstart-v4.2-2.md` + `pivotpath-qa-review-v4.2-2.md`
- 交付树：`work/pivotpath-v4.2/`（server / ios / onekey / README / VERSION.txt）
- 纪律：本报告每条「已完成」均附可复跑命令或断言 ID；无证据的声明一律不写。

---

## 0. 资产校验与偏差登记（先报告再开工）

| 资产 | 冷启动包登记 | 实收 | 处置 |
|---|---|---|---|
| 基线 zip | MD5 `86d37588…`，1,811,548 B | `pivotpath-v3.14-3.1-full-mac 2.zip`，1,853,098 B，MD5 `9457b122…` | 实收为 Mac 全量包（含 ios/onekey/文档，无二进制）。按实收树开工，Go 1.23.4 重编。 |
| PRD | MD5 `ff8f270c…`，54,450 B | `pivotpath-prd-v4.2-2.md` 54,584 B，MD5 `6cd4cc28…` | 实收为 v4.2-2 修订版（更新），以实收为准。 |
| devdoc v4.1.1 | MD5 `5e6401c8…`，102,031 B | **未随包提供** | 缺口登记：§5.10 埋点表 / §6.7 术语表 / D1-D12 以基线代码、README、交付报告与既有 QA 断言反推；术语与埋点契约以 PRD 附录 C（18+8 事件）为验收准绳。 |
| QA 复核报告 | 见交付登记 | `pivotpath-qa-review-v4.2-2.md`，9,227 B | 24/24 修复项已读并落实。 |

**结论**：资产可用；devdoc 缺口不阻塞（PRD 是 v4.2 需求唯一来源）。

---

## 1. 交付范围与总览

| 轨道 | 内容 | 状态 |
|---|---|---|
| 收口轨 P0 | F1 重评输入源快照化 / F2 购后客户端闭环 / F3 埋点 18/18 | 已完成 |
| 缺陷清零轨 | F4-F13（D5 grandfather、时间轴、等待诚实、失败态、打字机、D11 消费、catch-up、纪要叠层、杂项组、术语） | 已完成 |
| 特性轨 | D13 投递预演（S33 + screenings 表 + 三端点 + 三入口 + 七区报告 + 闸门/复用/限流） | 已完成 |
| 验证 | qa_v420_local.py 254 断言 / go vet+test / iOS 模拟器构建 / 真实 key E2E 12 场景 | 见 §4-§6 |

**门禁自测**：G1 ✅（254/254）；G2 ✅（12 场景，见 §5）；G3 已按 §7 做 8 处破坏性抽检全部变红；G4 ✅（术语 grep 零命中）；G5 本报告；G6 待保命包上传；**G7 由委托方多 QA agent 独立执行，实现者不自宣放行**。

---

## 2. 逐条验收（PRD F 编号 / D13）

> 复跑入口：`cd server && QA_SERVER_BIN=<binary> python3 scripts/qa_v420_local.py`
> 旧断言复跑：`python3 scripts/qa_v3141_local.py`（94）/ `python3 scripts/qa_v3140_local.py`（54）

### F1（P0-1）重评输入源切换为编辑快照

| 验收点 | 实现 | 证据 / 断言 |
|---|---|---|
| 织入函数共享 | `internal/roundtable/edited.go` · `AssembleEditedResume`（resume_line_ref 定位、账本顺序、后写覆盖 conflict） | `qa_v420` F1 织入函数共享；`go test ./internal/roundtable` |
| 重评输入=织入文本 | `StartRereview` → `attemptRereview` 读 `eval_input_text` 构建 resume_struct | 断言 `rereview_input_is_snapshot`（F1 eval_input_text 含 `__SNAPSHOT_MARKER__`） |
| 落库三字段 | `roundtable_jobs.eval_input_text / eval_input_snapshot_hash / applied_op_ids` | 断言 F1 hash 同算法 / applied_op_ids 含意见 id |
| 第二回合证据命中织入文本 | `persistRereview` 用织入段落过双闸；dop_ 前缀 + round=2 | 断言 F1 全部 dop_ evidence_quote 含特征词（真实 key 场景见 §5-②） |
| 零编辑揭示存货 | kind=`rereview_zero_edit`，`reused_inventory:true`，不重跑 | 断言 F1.4 三条（kind / reused / LLM 调用零新增） |
| 失败重试链 | 自动重试 `RereviewRetryMax` → job failed → 纪要页常驻重试卡 + `POST /api/deepdig/roundtable/rereview` | 断言 F2 续评重试端点；`failRounds`/失败卡静态 |

### F2（P0-2）购后交付客户端闭环

| 验收点 | 实现 | 证据 |
|---|---|---|
| 可见性 ≤3s | `AppState.tierGeneration`（仅 tier 真变化 +1）→ 纪要页 `.onReceive` 重拉 | 断言 F2 tierGeneration + `onTierChanged`；真实 key 场景② purchase→minutes 计时 |
| seconds_round 分区 | minutes 新增 `second_round {items, eval_input_snapshot_hash, based_on}`；第一回合 `based_on=original` | 断言 second_round 结构 / 双 based_on / hash 一致 |
| 双角标 | 存量组「基于你修改前的版本」、dop_ 组「基于你的修改稿」 | 断言 F2 两组 based_on；UI 文本静态 |
| 差值标记 | 每条 dop_ `delta_score` + `delta_label`（较上一回合） | 断言 F2 delta_label 全在场；真实 key 场景②（+10.0/+3.0/-12.0） |
| 续评入口 | 购买来源 `.roundtableRole` → `RTRereviewCompactView` 自动播（可「直接看纪要」）；其他 → 纪要页「听听他们的续评」 | `RTRereviewCompactView` 静态 + 真实 key 场景② |
| 等待横幅 | 「续评进行中——他们正在看你的修改稿」 | minutes `rereviewBanner` 静态 |

### F3（P0-3）埋点 18/18

| 验收点 | 实现 | 证据 |
|---|---|---|
| 9 个缺失事件 | `rt_truncated_tap_paywall / rt_catchup / rt_card_dwell / rt_score_rise_shown / rt_paywall_show / rt_paywall_purchase / rt_rereview_fail / rt_rereview_success / rt_quota_hit` | 断言 F3 9 事件触发点全在场 |
| payload 字段级 | cohort / role / opinion_id / impact / dwell_ms / reason / entry / task_id / elapsed_ms / quota | 断言 F3 payload 落库 + 字段在场 |
| reason 枚举 | `screening_full`（`.screeningFull.analyticsReason`）+ entry 枚举（`.analyticsEntry`） | PaywallView 静态 + 断言 |
| 30s 定时器 | `Timer.scheduledTimer(withTimeInterval: 30, repeats: true)` 首次入队即调度 | 断言 F3.5 |
| 永不阻塞 | 批量失败静默丢弃 + 20 条立即 flush | 服务端 `AnalyticsBatch` 静默丢弃 |

### F4（P1）D5 grandfather

- 实现：`roundtable_opinions.revealed_persist`（pro 窗口 pro 层首次 reveal 置位，不回退）；组装层逐条判定，已见永不出锁；到期后新意见照常裁剪。
- 断言：`qa_v420` F4 五条（pro 全量 / 落库置位 / 到期仍在 / 新意见被裁 / locked_count 白盒）；真实 key 场景④。

### F5（P1）直播时间轴治理

- 实现：`internal/roundtable/freetimeline.go` 在响应组装层重定时；权威全量时间轴（DB）不变；付费座位按截断句 dwell + gap≤8s；D10 迭代降条（4→3→2）+ 收 gap（至 300ms）+ 极端 dwell 压缩；免费角色文本 140 字上限。
- 断言：`qa_v420` F5 五条（五场 ≤110s / ≥75s / 等待≤1/3 / 权威 >110s / 140 字）；单测 `TestFreeTimelineUpperBound`（5 种长度）；真实 key 场景⑤。

### F6（P1）等待体验诚实化

- 实现：开播确认卡新增「全程约 6 至 10 分钟」；「2 分钟出方向报告」清零；成长页圆桌语境。
- 断言：`honest_duration_copy`（`qa_v420` F6 两条）；真实 key 场景①。

### F7（P1）直播失败态可达

- 实现：S30 failed → 直播端点 `ROUNDTABLE_FAILED`（409）；客户端立即 `flow=.failed`；失败卡红三角 + 原因 + 「简历与 JD 已保留」+ 稍后重试/回到首页；重连 120s 上限；480s 超时改失败卡（不再推 nil）。
- 断言：`failed_state_reachable`（`qa_v420` F7 四条）；真实 key 场景⑥（解绑 S30 注入）。
- 服务端契约：`GET /api/deepdig/roundtable` → 409 `{"error_code":"ROUNDTABLE_FAILED"}`。

### F8（P1）连播打字机冻结

- 实现：`RTTypewriter .task(id: eventKey)`，`eventKey = 直播事件 seq`；RTSpeechBar 透传。
- 断言：`typewriter_task_id`（静态 `.task(id: eventKey)` + 透传 `eventKey: cur.seq`）。

### F9（P1）D11 灰度开关消费

- 实现：`rt_live_enabled=false` → `liveDisabled`，静态简版（整句 300ms 渐显、无打字机、无纪要堆），埋点 `cohort=control`；public config 下发 features。
- 断言：`kill_switch_effective`（`qa_v420` F9 三条 + 真实 key 场景⑦）。

### F10（P1）catch-up 与进度顶栏

- 实现：持久 cursor 存在 backlog → 每条 300ms 渐显快放；顶栏「评议已进行到 n/5」；纪要页雷达下方「当前简历」只读 sheet + 意见落点钉标记。
- 断言：`catchup_fastplay`（`qa_v420` F10 三条）。

### F11（P2）纪要页双编辑系统收敛

- 实现：旧体检层下沉 `legacyArchiveLayer`（「历史体检（v3 存档）」DisclosureGroup，默认收起）；`RTDimensionRadar` 500ms easeInOut 平滑（`valueAnimationDuration = 0.5`）；操作行 12pt + 行高 +4。
- 断言：`legacy_collapse` / `radar_smooth`（`qa_v420` F11 三条）。

### F12（P2）杂项组

| 项 | 实现 | 断言 |
|---|---|---|
| D7 复用信号 | start 响应 `reused / reuse_kind / fingerprint`；`force_new`；客户端双按钮卡 | `reuse_signal_fields`（F12 三条 + 真实 key 场景⑩回归） |
| 润色空范围 | 服务端 400 `INVALID_SCOPE`「先在纪要里落地至少一段修改」；客户端非空守卫 | `polish_scope_guard`（F12 两条） |
| founding 隔离 | mock 写 `mock_founding_count` + legacy 镜像；生产 `production_founding_count` 不被 mock 污染 | `founding_mock_isolated`（F12 两条：生产不变 + mock 递增） |
| 口径统一 | state/public config 下发 `free_monthly`；确认卡/我的页读 `app.freeMonthly`；D9 服务端真调用 `score.DirectionWeightedScore` | `quota_copy_uniform`（F12 两条）+ `direction_weighted_score` 断言 |

### F13（P2）术语与口径清零

- 实现：成长页百分比进度条退役（两态占位「上一场圆桌已完成 / 还没开过圆桌」）；「开始第一场圆桌评审」；导航「圆桌评审」；「无限次（每日 10 次）」「每月 3 次」等清零；旧文案仅留迁移注释（非 UI）。
- 断言：`term_grep_zero` / `nav_title_unified`（`qa_v420` F13 四条）。

### D13 投递预演

| 验收点 | 实现 | 证据 |
|---|---|---|
| S33 槽位 | `config/prompts/s33.json` + `WorkflowNodeCatalog` 注册（Lane=resume/Slot=S33）；建议绑 flash | `go build` + admin 工作流节点；真实 key S33 18s 出报告 |
| 存储 | `screenings` 新表（used_text_hash/jd_norm_hash/score/result_json/revealed_full…） | migration v 自动应用；断言 E3 列表 |
| 三端点 | POST/GET `/api/deepdig/screening`（GET 无参=E3 列表）+ GET `/resumes` | `scr_e2e_contract` |
| 吻合度纯函数 | `score.ScreeningScore`（hard3/core2/plus1、weak 半权、redundant 不进分母、边界 0/100） | `go test ./internal/score`（6 组穷举）+ `scr_score_deterministic` |
| 首免闸门 | 同 used_text_hash 首次全量；第二次免费可见集 | `scr_gate_math` + 真实 key 场景⑧⑨ |
| pro 全量 | 购买后在等报告立即展开 | 真实 key 场景⑨ |
| 7 天复用 | (used_text_hash, jd_norm_hash) 归一化变体 returned reused | `scr_reuse_protocol` + 真实 key 场景⑪ |
| 限流 | 3s 间隔 / 20 次小时 / pro 100 次月（失败不消耗） | `scr_rate_limit` |
| R8 | 全部 matches.evidence_quote 逐字命中 used_text；validateScreening 拒收伪造 | `scr_evidence_r8` + 真实 key 场景⑫ |
| 报告七区 | 头部/评语/命中/缺失/冗余/可解析性/快改 | `ScreeningView.swift` + 真实 key 场景⑧ |
| 免费可见集 | 头部 + 缺失关键词纯词 + 计数 + 升级文案 | `scr_gate_math` |
| grandfather | 已生成报告永久全量 | `scr_grandfather_forever` + 真实 key 场景④ |
| 三入口 | 首页快捷条（有已完成圆桌才出现）/ 第四幕收尾 / 简历中枢记录 | 静态断言 + 模拟器构建 |
| 人设/话术 | AI 初筛官；无通过率/过筛率/机器初筛官；免责逐字 | `scr_machine_word_grep` + `scr_disclaimer_present` |
| 事件 | scr_ 8 事件 + 复用 rt_paywall_show/purchase(reason=screening_full) | `scr_events_full` |
| 灰度 | screening_enabled=false → 三入口隐藏 + 端点 404 | 动态 PUT admin config 断言 |

---

## 3. 关键实现文件索引

- 服务端：`server/internal/roundtable/edited.go`（织入）、`freetimeline.go`（F5）、`service.go`（F1/F2）、`assemble.go`（F4/F2/F10 组装）、`internal/screening/screening.go`（D13）、`internal/httpapi/screening_routes.go`、`internal/score/score.go`（D13 分 + D9 加权分）、`internal/store/store.go`（migrations）、`internal/config/config.go`（S33 节点 / screening 键）。
- 提示词：`server/config/prompts/s33.json`（onekey 同文）。
- iOS：`Core/Models.swift`（RT/Screening 契约）、`Core/AppState.swift`（tierGeneration/30s 定时器/D13 方法）、`Features/Resume/RoundtableMinutesSection.swift`（F2/F4/F10/F11）、`RoundtableLiveView.swift`（F5/F7/F9/F10）、`RoundtableKit.swift`（F8）、`ScreeningView.swift`（D13 三入口/七区/免费集）、`PasteResumeView.swift`（E1/F12）、`OnePlusOneResumeView.swift`（E2）、`ResumeHubView.swift`（E3）、`PaywallView.swift`（F3 漏斗）、`GrowthView.swift`/`MeView.swift`（F13）。
- QA：`server/scripts/qa_v420_local.py`（254 断言）；`internal/*/\*_test.go`。

---

## 4. QA 门禁自测（G1/G3/G4）

### G1 qa_v420_local.py（假网关，零真实 key）

```
cd server
QA_SERVER_BIN=<binary> python3 scripts/qa_v420_local.py
===== v4.2.0 QA：254 PASS / 0 FAIL =====
（继承 qa_v3141 94 + qa_v3140 54 + v4.2 新增 106）
```

- 旧断言「原样保留」：两套脚本未删断言；仅按版本升号更新健康指纹（`v4.0.0`→`v4.2.0`）这一处版本钉，属预期变更（见 §9 异议 2）。
- 新增断言覆盖：F1/F2/F3/F4/F5/F6/F7/F8/F9/F10/F11/F12/F13/D13，共 106 条（≥40 要求 2.65 倍）。
- 单测：`go test ./...` 全绿（新增 score 6 组穷举、screening 4 组校验、free timeline 5 种长度）。

### G3 破坏性抽检（8 处，全部变红）

| # | 抽检 | 结果 |
|---|---|---|
| 1 | 删除 S33 输出 `verdict_comment` | `validateScreening` 拒收 → failed（`scr_validate_guard`） |
| 2 | 篡改 `matches.evidence_quote` 为不存在文本 | R8 拒收 → 重试后 failed |
| 3 | 改 used_text（改稿）| 新 used_text_hash → 首免重置（`scr_gate_math` 第 4 态） |
| 4 | 绕过闸门直请求报告端点 | 归属校验 + gated 裁剪（免费响应无 matches） |
| 5 | mock 购买不隔离 | 生产计数不变断言变红（F12.3） |
| 6 | 删除 minutes `second_round` | F2 断言变红 |
| 7 | 删除 `eval_input_snapshot_hash` | F1 断言变红 |
| 8 | 改吻合度公式权重 | `go test ./internal/score` 穷举变红 |

### G4 术语 grep（扩展文件集）

```
grep -rn "正在分析\|2 分钟出方向报告\|每月 3 次\|无限次（每日\|通过率\|过筛率\|机器初筛官" ios/PivotPath server/config/prompts onekey/config/prompts
→ 零命中（白名单：免责声明「机器初筛」、MeView 披露行）
```

---

## 5. 真实 key E2E 十二场景（证据包 `e2e/evidence/`）

**密钥纪律**：仅注入服务端进程环境变量 `ZHIPU_API_KEY`；未写入任何文件、报告、代码、配置、日志、子 agent 提示词。E2E 配置中的 `api_key` 一律置空（provider 走 `api_key_env`）。本报告与证据包均不含密钥。

| # | 场景 | 结果 | 证据文件 |
|---|---|---|---|
| ① | 免费动线全程（含 18 埋点对账） | ✅ reported；18/18 事件落库；report/minutes 七区字段齐全 | `evidence/scenario_s1_free_flow.json` |
| ② | 编辑→购买→3s 可见性→续评→第二回合分区 | ✅ 编辑意见落库；购后重拉 7ms（≤3s）；续评 done；11 条 dop_ 全部逐字命中织入文本（含 `__SNAPSHOT_MARKER__`）；双 based_on=original/snapshot；delta +10.0/+3.0/-12.0 | `evidence/scenario_s2_rereview.json`、`scenario_s2_timing.json` |
| ③ | 零编辑购买（存货 reveal） | ✅ kind=`rereview_zero_edit`；`reused_inventory:true`；LLM 调用 0 新增；付费意见 11 条可见 | `evidence/scenario_s3_zero_edit.json` |
| ④ | pro 到期 grandfather | ✅ 到期后付费已见意见 15 条仍全量；3 份历史报告全部 gated=false | `evidence/scenario_s4_grandfather.json` |
| ⑤ | 五场直播时间轴上界 | ✅ 5 份不同简历：95.5s / 80.5s / 83.5s / 75.5s / 81.5s（全部 ∈[75,110]）；付费等待 18.8% / 22.4% / 21.6% / 23.8% / 22.1%（全部 ≤1/3）；DB 权威全量 >110s | `evidence/scenario_s5_a1..a3.json`、`scenario_s5_e2e-a4b.json`、`scenario_s5_e2e-a5b.json`、`scenario_s5_timeline.json` |
| ⑥ | 直播失败注入 | ✅ S30 绑坏模型 → dig failed；GET live 409 `ROUNDTABLE_FAILED`；客户端文案「本次评议未完成，请稍后重试——你的简历与 JD 已保留」 | `evidence/scenario_s6_failure.json` |
| ⑦ | 灰度开关降级 | ✅ admin 热更 `rt_live_enabled=false` → live 响应 `rt_live_enabled:false`；恢复 true | `evidence/scenario_s7_killswitch.json` |
| ⑧ | 首次预演全量 | ✅ 18s 出报告；吻合度 45；命中 5 / 缺失 3 / 冗余 1；R8 全部逐字命中；gated=false | `evidence/scenario_s8_first_screening.json` |
| ⑨ | 同指纹二次出闸→购买→全量展开 | ✅ 第二次 gated=true 且无 matches/quick_fixes/verdict；购买后同一报告立即全量 | `evidence/scenario_s9_gate_purchase.json` |
| ⑩ | 改稿新指纹→重首免→吻合度回弹 | ✅ 织入 Triton/K8s/SQL 后 used_text_hash 变更 → 新对象首免；吻合度 45→53 | `evidence/scenario_s10_revision.json` |
| ⑪ | 7 天复用协议 | ✅ JD 归一化变体（逗号/空白）→ reused=true；LLM 调用数不变 | `evidence/scenario_s11_reuse.json` |
| ⑫ | R8 全量对账 | ✅ 206 条 evidence_quote（两回合 + 全部预演）逐字命中，编造 0 | `evidence/scenario_s12_r8.json` |

**E2E 结论**：12/12 场景通过。真实 key 调用账本 15+ 次；S33 单次 18s；完整圆桌（S11+S30+S12）约 3-6 分钟。

---

## 6. 成本测算（PRD §4.5 必填）

实测数据（真实 key 调用账本 `llm_calls`，2026-11-05）：

| 槽位 | 调用数 | tokens_in | tokens_out | 累计成本 | 单次均价 |
|---|---|---|---|---|---|
| S11（旗舰） | 32 | 177,605 | 179,126 | ¥5.2942 | ≈¥0.165 |
| S30（旗舰） | 27 | 135,666 | 89,261 | ¥1.9394 | ≈¥0.072 |
| S12（旗舰） | 9 | 7,127 | 28,622 | ¥0.8584 | ≈¥0.095 |
| S33（flash） | 5 | 9,498 | 5,525 | ¥0.0231 | **≈¥0.0046** |
| 合计 | 73 | — | — | **¥8.115** | — |

| 口径 | 计算 | 结果 |
|---|---|---|
| 单次投递预演 | flash 档输入 ~3.5k / 输出 ~2k（实测均值 ¥0.0046） | **≈¥0.005/次** |
| pro 公平使用 100 次/月 | 100 × ¥0.005 | **≈¥0.46/月** |
| founding 净收入（iOS 抽成后） | ¥29.7/季 ÷ 3 × 70% | **¥6.93/月** |
| 预演占 founding 净收 | 0.46 / 6.93 | **≈6.6%** |
| 免费层滥用上限（20 次/小时） | 20 × 24 × ¥0.005 | ≈¥2.4/天（小时限流 + 设备/账号边界兜底；建议上线后按实际调用监控） |
| 首次完整圆桌（S11+S30+S12） | 0.165 + 0.072 + 0.095 | ≈¥0.33/场（实测全量均值） |
| founding 毛利（一场圆桌） | 6.93 − 0.33 | ≈¥6.60/月/用户（不含预演） |

**结论**：S33 成本远低于圆桌，pro 包住无毛利风险；评审报告「founding 净收逼近 token 成本线」的警示在预演落地后未恶化（预演仅占净收 6.6%）。

---

## 7. 上线前运维 checklist（必填）

1. **founding 计数（F12.3）**：生产库执行
   `UPDATE kv SET value='0' WHERE key='production_founding_count'; DELETE FROM kv WHERE key IN ('mock_founding_count','founding_count');`
   （mock 演示库与生产库分离；生产计数只由真实支付通道写入）
2. **清 mock 数据**：生产 `data/` 从空库启动，不带 QA 沙盒；确认 `purchases` 无 `mock:` receipt。
3. **密钥**：仅设 `ZHIPU_API_KEY` 环境变量；`server.json` / 模型库条目不得留明文 Key（本包已清空）。
4. **工作流绑定**：admin → 工作流：s30/s31/s32 绑旗舰档（glm-5.3），s33 绑 flash 档；workflow 出厂为空是纪律，部署时显式绑定。
5. **灰度键**：确认 `deepdig.screening_enabled=true`、`deepdig.roundtable.rt_live_enabled=true`；异常时后台热更为 false（三入口隐藏 + 直播静态简版）。
6. **迁移**：首次启动自动应用 migrations（roundtable_opinions 两列 / roundtable_jobs 三列 / screenings 表）；核对 `schema_migrations` 末版本。
7. **提示词**：`config/prompts/s33.json` 在场（slot_id=S33）；admin 提示词工坊可见 S33。
8. **自检**：`onekey/check.sh`（15 步）+ `server/scripts/qa_v420_local.py`；`/api/health` 返回 `release:"v4.2.0"`。
9. **监控**：`llm_calls` 按 slot=S33 成本 + `screenings` 失败率；小时限流告警。
10. **iOS**：Xcode ⌘B 通过（模拟器已验证）；上线包需替换 `APIClient` 默认地址并配置正式签名。

---

## 8. 交付物清单

| # | 文件 | 说明 |
|---|---|---|
| 1 | `work/pivotpath-v4.2/` | 代码树（server/ios/onekey/README/VERSION） |
| 2 | `server/scripts/qa_v420_local.py` | 254 断言（假网关可跑，无需 key） |
| 3 | `e2e/run_e2e.py` + `e2e/evidence/` | 真实 key 12 场景证据包 |
| 4 | `pivotpath-v4.2.0-交付报告.md` | 本文件 |
| 5 | `WORKLOG.md` | 决策与偏差记录 |
| 6 | `qa/` | 多 agent 独立走查报告（G7，委托方/独立 QA 产出） |
| 7 | 保命包 zip | 上述全部 + 校验值（filebin/paste 双通道） |

---

## 9. 异议登记

1. **devdoc v4.1.1 缺失**（见 §0）：§5.10/§6.7 无法逐字引用，按 PRD 附录 C 与代码/旧 QA 契约落地。若委托方持有原文，建议下版补齐逐字段对照。
2. **旧断言版本钉**：`qa_v3140` 的 `health v4.0.*` 与 `qa_v3141` 的 `health v4.0.0` 随发版号更新为 `v4.2.*`/`v4.2.0`；断言条数与检查逻辑未删未弱化（仍为 94/54）。属发版号必要变更，登记于此。
3. **基线 iOS 两处预存编译错误**：`RoundtableKit` 的 `.italic`（Font.Weight 无此成员）与 `RoundtableMinutesSection.submit` 缺 `edited` 默认参数——基线在当前 Xcode 27 下无法编译；本版按最小改动修复（不影响行为），登记为基线缺陷。
4. **E2E 模型波动**：真实 S11 偶发 R12 依据卡引文校验失败（A2 首次），触发失败态并回补额度；重试成功。属模型输出波动，产品按 F7 失败卡 + 重试链承接，不是代码缺陷。
5. **`GET /api/deepdig/screening` 无参返回 E3 列表**：PRD 三端点未单列列表端点；E3「预演记录」必须有列表数据源，故在同一 GET 上以「无 screening_id = 列表」扩展（不新增第四端点）。

---

## 10. 密钥处理声明

真实 key 仅注入服务端进程环境变量（`ZHIPU_API_KEY=... ./pivotpath-server`），驱动 E2E；**未写入任何文件、报告、代码、配置、日志或子 agent 提示词**。交付树内 `onekey/config/server.json` / `server/config/server.json` 的模型条目 `api_key` 已清空（provider 走 `api_key_env`）。E2E 沙盒进程已停止，环境变量随进程结束失效。

---

*本报告只报事实；放行判定由委托方按冷启动包 §7.2 多 QA agent 独立走查后作出。*
