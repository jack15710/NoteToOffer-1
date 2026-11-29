# v7.1 P0 对齐回归（r15，2026-11-16）

- 范围：`ALIGNMENT-AUDIT-v7.1.md` 的 P0 批次 + 用户 2026-11-16 追加两项（merge 确认、P2 数字 warning）。
- 口径：`02-UX-FLOWS.md` §5/§6/§7/§9/§11.2、`01-PRD.md` §4/§5/§8/§9、`10-QA-FIX-LOG.md` §3 P1-2。
- 未改：学生模式（用户拍板 Keep 单独一套）、P2 五步 merge 向导、Home 目录。

## 1. 逐项对照

| 批次 | 审计行 | 本轮结果 | 证据 |
|---|---|---|---|
| P0-A | A.1#1/#11、B.4 付费墙/SKU、D.1#2 | 付费墙只出 Brag 3 + 标准 3，全部来自 `/api/paywall/config.v71_skus`；旧 pro/冲刺包/面试包/旧价格卡删除；生成/导出 402 只出标准 3；前端无 `$69/$39/$12.99/$6.99/$3.99/$19.99` | `PaywallView.swift`；`docs/v71-paywall.png`；`grep -rn '\$..'` 仅旧代码文件 |
| P0-A | B.4 面试包、D.2#11 | `pricing.interview_pack.amount=9.99`、`quota.interview_pack.size=5`；`/api/interview/pack` 实测 `price=$9.99,size=5`；已有库可由 admin 改 | `configcatalog/catalog.go`、`commerce_routes.go`、`v51_routes.go`、`entitlements.go`、`server.json` |
| P0-B | A.1#2/#5、B.2 模板、C#1、D.1#3 | 新增模板页 step 5：3 模板 `ats_classic/modern/executive` + 风格/ATS 标记 + 免费预览；`selectedTemplateID` 默认 `ats_classic`，`/generate` 传用户选择；结果页换模板仍走 `/template` 不重跑 LLM | `ReviewFlowV71View.swift`；`docs/v71-template.png` |
| P0-B | 081 三段展示 | 报告（五席+findings）→ 确认 → 模板+汇总（5 席/N 问题/M 修改/K 已批准）都在生成/付费墙前可见 | `docs/v71-template.png`、`docs/v71-checklist.png` |
| P0-C | B.2 确认、D.1#8 | 确认页 checklist（姓名/≥1 批准/必要答案/冲突/阻塞）；状态计数 ready/requires/blocked/skipped；全选 ready/单卡批准/跳过；未答/blocked/冲突徽章；必要答案未填阻止提交与生成；保留「消耗 1 次生成权益/同提交重试免费」alert | `ReviewFlowV71View.swift`；`docs/v71-checklist.png` |
| P0-D | A.1#4、B.2 报告、D.1#4 | `V71Expert.role_specific` 专用 Codable（AI matched/missing、HR scan、Interviewer likely_questions、HM gap/emphasize、Exec risks）；无字段不渲染；专家卡可展开完整意见（全部 observations/decision_conditions/score_basis） | `V71Models.swift`、`ReviewFlowV71View.swift`；`docs/v71-role-specific.png` |
| P0-E | A.1#3/#7、B.3 merge、D.1#1 | 随手记「整合进简历」CTA、mining attach 按钮、ResumeHub 整合入口全部下线；`IntegrationWizardView` 仅剩文件自身；后端 merge API 保留 | `CaptureTabView.swift`、`ResumeHubView.swift`；`grep IntegrationWizardView` |
| P0-E | A.1#6、B.3 变体、D.1#5 | 变体页标准模式：标准会员 + 有主简历 → 选版本调 `mode=standard`；无主/免费/Brag 仍走轻量/升级；版本列表来自 `/api/resume/history` 的 is_master/is_current | `V71ToolsView.swift`、`V71Models.swift`、`V71API.swift` |
| 追加 2 | — | 标准会员输入页「合并最近 brag 记录」→ `POST /api/merge/sessions` 预览 → 确认 Sheet（N 条/是否截断/B001 摘要）→ 确认后才把 `merge_session_id` 传给 `POST /reviews`；取消不注入 | `ReviewFlowV71View.swift`、`V71API.swift`；`docs/v71-merge-confirm.png` |
| 追加 1 | D.1#7（改为 warning 口径） | P2 数字来源校验不失败/不退款：可溯源/可推导（800→300=62.5%、2019–2023=4 年、5万=50,000）不警告；年份/章节/模板数不警告；约数/单位不一致 warning；结构化 `number_warnings` 置顶结果页 + 复制修改指引 | `server/internal/resume/numbers.go`、`rewrite.go`、`numbers_test.go`；`docs/v71-number-warning.png` |

## 2. 保留 / 未做（诚实清单）

| 项 | 状态 | 说明 |
|---|---|---|
| 学生模式合并为一套 | **Keep（用户拍板）** | 保留 `StudentHomeView/StudentResumeView/StudentBragView` 与 RootTab 路由；审计标记改为 Keep（后续再议） |
| Merge 五步向导（粗筛/范围/事实卡/…） | 未做 | 按用户决定只做“一键 B001 + 最终确认”，不做五步 |
| 数字警告的 inline 编辑端点 | 未做 | 本轮完成“置顶警告 + 结构化列表 + 复制修改指引”；服务端不调 LLM 的替换/删除端点与 iOS 编辑入口留到下一批 |
| P2 unit 覆盖硬校验 | 未做 | 仍为 warning（用户明确本轮不扩大） |
| 用户面内部 ID（rv_/ver_） | 未做 | 不在本轮 P0 清单 |
| `/api/paywall/restore`、StoreKit 真实验票 | 未做 | 沿用 mock/权益刷新 |
| 真实 LLM | 未跑 | 本轮 UI/模板/价格/校验，未调用真实模型 |

## 3. 验证

- `cd server && source ../goenv.sh && go test ./...` → **全绿**（含 `resume/numbers_test.go` 新增 3 组用例）。
- `xcodebuild ... build CODE_SIGNING_ALLOWED=NO` → **BUILD SUCCEEDED**。
- `xcodebuild test -only-testing:PivotPathUITests/V71P0UITests` → **4/4 passed**（role_specific / checklist+template / paywall / merge confirm）。
- 干净库：schema **54**、accounts **0**、`wf_models` 非空 api_key **0**、config_items **77**、prompt_versions **53**。
- 截图：`docs/v71-paywall.png`、`docs/v71-template.png`、`docs/v71-checklist.png`、`docs/v71-role-specific.png`、`docs/v71-merge-confirm.png`、`docs/v71-number-warning.png`。
