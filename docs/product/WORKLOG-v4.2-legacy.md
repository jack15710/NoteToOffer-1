# PivotPath v4.2.0 开发 worklog

> 按冷启动包 §10 接手指令执行。所有结论先落盘再说话。

## 2026-11-05 接管

### 资产校验（冷启动包 §二）

| 资产 | 期望 MD5 | 实收 MD5 | 判定 |
|---|---|---|---|
| 基线代码树 zip | `86d37588bfe3a8fa58dfa7b3f95e0192`（1,811,548 B） | `9457b12229cff4bfe93395b7377f79f9`（1,853,098 B） | **DRIFT**：实收为 `pivotpath-v3.14-3.1-full-mac 2.zip`（Mac 全量包，含 ios/onekey/文档；缺二进制，需要 Go 重编）。VERSION.txt 首条 = v4.0.0，与「zip 名历史误差」说明一致。按实收树开工。 |
| pivotpath-prd-v4.2.md | `ff8f270c7f547f04b8f7c6f88ab4a3e4`（54,450 B） | 实收 `pivotpath-prd-v4.2-2.md` 54,584 B `6cd4cc285230ced55af04e6a0cd2d5ce` | **DRIFT**：实收为 v4.2-2 修订版（比冷启动包登记的版本新 134 B）；按实收版本为准。 |
| pivotpath-devdoc-v4.1.1.md | `5e6401c8b3d7540944350882df2d9b39`（102,031 B） | **缺失** | **GAP**：devdoc v4.1.1 未随包提供。已用基线代码树 + README + 交付报告 + 既有 QA 断言反推 §5.10/§6.7 契约；交付报告中登记此缺口。 |
| pivotpath-qa-review-v4.2.md | 见交付登记 | 实收 `pivotpath-qa-review-v4.2-2.md` 9,227 B | 已读，24/24 修复闭环。 |

### 理解自检（冷启动包 §三 三题）

1. **为什么「解锁即重评」必须用 FreezeSnapshot 而不是原文？**
   因为 FreezeSnapshot 记录的是用户确认/编辑后的素材与段落状态，是「用户最新修改」的服务端权威事实来源；直接拿原文重评 = 用户花钱买到的还是旧稿的评审，违背「基于你的最新修改重新评议」的商业承诺。v4.2 进一步裁决：重评输入 = 原文 + 圆桌意见管线已落地编辑的织入（AssembleEditedResume），而非 FreezeSnapshot.Resume（其值仍是原文）。
2. **为什么投递预演的吻合度由服务端纯函数计算，而不许 LLM 直接打分？**
   零 LLM 计分红线：同一对照表必须同分、可穷举、可审计；LLM 打分不可复现且可被提示词操纵，「改稿→再预演→分数回弹」的教育时刻需要确定性算术才能兑现。LLM 只产出对照表（命中/缺失/冗余），分值由 score.go 按 hard=3/core=2/plus=1、weak 半权、redundant 不进分母计算。
3. **为什么免费闸门键是 used_text_hash 而不是账号？**
   「谁在说」原则的落点：闸门管的是「这份拿去对照的稿子」而非人。同一对照对象首次全程免费；改稿后哈希变化 = 新对象 = 重置首免，奖励「对照→改→再对照」行为；批量投同一稿不动才会被闸住。账号维度做闸会把改稿循环也锁死，违背产品要教的行为。

### 开工计划

1. 环境：本机 macOS 26.6 arm64；无 Go（已装 go1.23.4 到 tools/）；Xcode 27.2 可用（iOS 模拟器编译/走查）。
2. 基线验证：`qa_v3141_local.py` 94 PASS / `qa_v3140_local.py` 54 PASS（基线二进制复跑全绿）。
3. 实现顺序：服务端共享织入函数 → F1/F2 服务端 → F4/F5 → F12/F13 → D13 服务端 → iOS 客户端（F2/F3/F7-F13 + D13 三入口）→ qa_v420_local.py → 真实 key E2E → 多 agent 走查 → 交付报告/保命包。
4. 安全：用户提供的智谱 key 仅经环境变量注入服务端进程；基线 config 中已存在的明文 key 在交付前清除，所有证据/日志/报告不得出现 key。

## 2026-11-05 实现进度（服务端 + iOS + QA）

### 服务端
- F1：`internal/roundtable/edited.go` 新增 `AssembleEditedResume`（resume_line_ref 定位、账本顺序、后写覆盖 conflict）；`StartRereview` 落库 `eval_input_text / eval_input_snapshot_hash / applied_op_ids`；零编辑 `rereview_zero_edit` + `reused_inventory:true`；重评输入改织入文本（`attemptRereview`）。
- F2：minutes 新增 `second_round {items, eval_input_snapshot_hash, based_on,badge}`；第一回合 `based_on=original`；dop_ 每条 `delta_score/delta_label`；新增 `POST /api/deepdig/roundtable/rereview`（失败重试真重启）。
- F3：服务端无需新表；18 事件契约由客户端触发 + analytics/batch 落库；reason 枚举 screening_full。
- F4：`roundtable_opinions.revealed_persist`；pro 窗口分钟层/直播层置位；组装层逐条裁剪。
- F5：`internal/roundtable/freetimeline.go` 响应组装层重定时（D10 迭代降条/收 gap/dwell 压缩）；免费流审计字段 `timeline_total_ms/paid_wait_ms/free_wait_ratio`。
- F7：LiveView 对 failed 单返回 `ROUNDTABLE_FAILED`；错误码映射 409。
- F12：start 响应 `reused/reuse_kind/fingerprint` + `force_new`；founding mock/production 隔离（production_founding_count 不被 mock 污染）；polish 空 scope 400 INVALID_SCOPE；direction 路由真调用 `score.DirectionWeightedScore`；state/public config 下发 free_monthly。
- D13：`internal/screening` 全套（候选/start/7 天复用/首免/pro 月额度/小时限流/3s 间隔/validateScreening/R8/免费可见集/grandfather/列表）；`screenings` 新表；三端点；S33 提示词 + WorkflowNodeCatalog 注册；config screening_enabled 显式 false 探针。
- 单元测试：score 6 组穷举、screening 4 组、free timeline 5 种长度。

### iOS
- F2：`tierGeneration` 专用 publisher + minutes `.onReceive` 重拉；续评横幅/失败重试/compact 播放；second_round 分区 + 双角标 + delta。
- F3：9 个缺失事件触发点 + 30s Timer + paywall entry/reason 枚举。
- F4/F5/F7/F9/F10/F11/F13 与 D13 三入口/七区报告/免费集/润色交接/当前简历钉标记全部落地。
- 基线两处预存编译错误修复（`.italic`、submit 缺省参数）。
- 模拟器构建：`** BUILD SUCCEEDED **`（Xcode 27.2，需 `-disable-sandbox` 规避环境嵌套沙箱）。

### 验证
- qa_v420（新断言）：106 PASS / 0 FAIL；继承 94 + 54 回归全绿（仅版本钉随发版更新）。
- go vet 零告警；go test 全绿。
- 真实 key：S33 单次 18s / score 60；完整圆桌（S11+S30+S12）real-key 成功；E2E 场景 1/2/3/4/8/9/10/11 已通过，5/6/7/12 进行中。
- check.sh：14/15 步绿；industry 步因本机外网信源不可达按红线跳过（见 qa/check_sh_note.md）。

### 偏差/决策
- `Fingerprint` 统一为原文 sha256 前 12 字节（与 `deep_digs.resume_hash` 同算法；不做存量化归一化）。
- D13 E3 列表复用 `GET /api/deepdig/screening`（无 screening_id），不新增第四端点。
