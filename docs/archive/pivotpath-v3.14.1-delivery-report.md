# PivotPath v3.14.1 交付报告（阻断修复与口径统一）

> 对账依据：《PivotPath-需求-v3.14.1-阻断修复与口径统一（附 v3.15 功能预告）》（A-E 五批 23 项发版门 / F 批 6 项自主研判 / G 批 4 项严禁）。
> 工作树：`pivotpath-v3.14.1-full-mac/`（自 v3.14.0-hotfix4 全绿树复制，含 hotfix1-4 全部修复）。
> 回归门：**54 断言回归全绿 + 本版新增 50 断言全绿**（需求下限 18 条）+ swift_lint 35 Swift + 26 shell 全绿 + go vet 零告警 + go test 全绿。
> 服务端有改动 → **darwin/arm64 已重编**（`onekey/pivotpath-server-darwin-arm64`，指纹 v3.14.1）。

---

## 0. 结论速览

| 批次 | 项数 | 状态 |
|---|---|---|
| A 阻断级 | 7 | ✅ 全部完成 |
| B 资金语义级 | 4 | ✅ 全部完成 |
| C 口径统一级 | 4 | ✅ 全部完成 |
| D 动线闭合级 | 6 | ✅ 全部完成（D1 按「两处」原文扩为三处收口，见 §4 说明） |
| E 契约加固级 | 2 | ✅ 全部完成（套件抓到 2 个存量契约缺陷，一并修复） |
| F 可带走项 | 6 | 带走 2（F3/F5）· 顺延 4（F1/F2/F4/F6，理由见 §5） |
| G v3.15 功能 | 4 | ⛔ 零实现（红线 grep 复核清零，见 §6） |

---

## 1. 批次 A · 阻断级（7/7 ✅）

| FR | 需求 | 实现 | 验证 |
|---|---|---|---|
| A1 | BuyBox 空结构体 | `AppState.swift` `struct BuyBox: Codable {}`（先例 APIClient.Nothing） | E2-3 purchase/mock 契约断言（PurchaseResult 6 键对齐） |
| A2 | ensureDigState 无条件刷新 | `OnePlusOneResumeView.ensureDigState` 无条件 `loadDigState()` + latestDig 兜底拉取 | 源码断言（P3 链路回归）；QA-1 场景由 A2-A4 组合根治 |
| A3 | finishReported 回写 digState | `DigAnimationView.finishReported` 补 `app.digState = box` | 源码断言 + P3 深挖完成链路 |
| A4 | 守卫尊重 latestDig | `needsDigGuard`：`!s.isReported && app.latestDig == nil` | 源码断言 |
| A5 | 备考详情死按钮 | sheet 内容包 `NavigationStack`（InterviewTabView:84） | 源码断言 + swift_lint |
| A6 | 版本史三出口 free 门控 | `prior.go`：ResumeHistory 截断 full_text（original/user_import 不受影响）/ HistoryRowExport 403 ENTITLEMENT_MISSING / HistoryRowDiff 仅 stats（`diff.go` blocks 键 omitempty——free 层不再下发 null 键） | P5 三断言（真二进制 free 账号实测：截断 / 403 / 仅 stats） |
| A7 | 购买幂等与 founding 防刷 | `commerce.go`：同账号同 SKU **60s 去重**（already_owned 回执）/ founding 扣占只在首次订阅且名额内（续订按 locked_price 不重复扣）/ **10 次/小时限流**（429 RATE_LIMITED，去重命中不计） | P2 六断言（去重回执不重落账 / founding 只 +1 / 限流第 11 次 429 / 幂等不堆叠） |

**Bug3（80→80）**：随 A2-A4 断根自动消失；显示层两瑕疵由 C3/C4 兜走（需求 §0 预告口径，无独立修复项）✓。

## 2. 批次 B · 资金语义级（4/4 ✅）

| FR | 实现 | 验证 |
|---|---|---|
| B1 | sprint_pack 移出永久幂等：未用完（座位=权益行数>used）**拒买 409 ALREADY_OWNED 不落账**；用尽放行复购累加。**工程决策**：拒买前置到 60s 去重窗与限流**之前**——否则窗内重买命中去重回执 200、窗外 409，同一状态两种响应（实现时发现的语义冲突，需求未细规定，按一致性原则落位）；拒买不占限流计数 | B1a/B1b 断言（409 + purchases 无新行） |
| B2 | 售罄 `res.Price = StandardQuarterly()=89.7` + purchases 落账同价 + iOS 价格行以恢复价为主文案（`PaywallView.proPriceLine`：「¥89.7/季（≈ ¥29.9/月）· founding 名额已满」），折合月价同步 | B2 断言（res.price=89.7 **且** DB 落账 89.7 双证） |
| B3 | `deepdig.fail()` 删该单 dig_free ledger 行（失败不烧额度；重复失败幂等；付费单无行天然无操作） | P3 断言（failed 后 remaining 恢复开挖前值） |
| B4 | `PaywallView.restore()` 真实分叉：loadPaywall 后 `isPaid` → 已到账弹窗；仍 free → 「没有可恢复的购买」+ 邮箱核对提示（死变量 restored 顺带清理） | iOS 静态断言（restoreNone + isPaid 分叉在场） |

## 3. 批次 C · 口径统一级（4/4 ✅）

| FR | 实现 | 验证 |
|---|---|---|
| C1 | `Models.swift` DigReport 增 `scores_display`（{resume, ability}，1 位小数）+ 统一读法四件套 `resumeDisplay/abilityDisplay`（Int 位）与 `resumeDisplay1/abilityDisplay1`（1 位小数位）——_display 优先，`InteractMath.smoothInt/smooth1` 镜像兑底 | E2-5b report 契约断言（双分数键在场） |
| C2 | GrowthView 四处接入（冲刺进度双分 :159/:164、场景入口卡对照分 :289-290、复核卡 :421-422）+ **服务端 reverify 出分口补 scores_display**（与深挖报告同款算式 `Round1(Smooth(raw,5,sm))`——复核回包此前无 _display，双轨收编必须服务端半边同落） | P6 断言（pro 账号 reverify 真回包 scores_display 双键） |
| C3 | `DirectionReportView` 两处 caption（projectedCaption/pipelineCaption）增量吸底（`Int(projectedBonus)` 正数截断即 floor，0.9 分显示 +0 不虚报 +1）+ 基准 s0 同步平滑镜像（与上方分数条同尺子，越界 106 类数字清零） | 源码断言 + 静态体检 |
| C4 | 体检页分数条 s0/projected 改 `smooth1` 1 位小数（样式对齐 1+1 scoreBar） | 源码断言 + 静态体检 |

## 4. 批次 D · 动线闭合级（6/6 ✅）

| FR | 实现 | 说明 |
|---|---|---|
| D1 | **三处重试真重启**：① 深挖失败卡 `retryStart` → POST start **空载荷**（服务端 `restartLatestFailed` 复用 failed 单 inputs 重开挖，不新增 ledger 行）；② 1+1 失败卡 `retryOnePlus1` → POST oneplus1 新 job（需求指名的两处）；③ 面试报告页错误态「重新生成报告」（POST finish 幂等 + 重新拉报告——房间页注释声称"报告页有重试"实为断链，顺手收口，非加戏） | 服务端半边：空载荷 start + failed 单 → 复用重启（含**修复一个实现期 bug**：`SET error=NULL` 违反 NOT NULL 约束导致重启静默失效，改 `error=''`）；QA 故障注入全链路验证（failed → 重启 → reported 且额度 0 重复扣） |
| D2 | `AppState.resetScopedState()`（latestDig/digState/tier/paywall/latestDigLoading/resumeDraftChars + 深链残留 pendingTab/pendingInterviewLaunch）；AuthView.submit 成功后先重置再 reloadAccount+loadPaywall；signOut 复用同清单（消除重复） | 深链残留清理是超出需求字面的加固（上个账号触发的跨 Tab 深链不应串进新会话），已注释说明 |
| D3 | `interact.go` scoresSnap 补 `ability`（取当次报告 snap.A0） | P3 断言（oneplus1 done 后 resume_1 行 scores.{resume,m2,ability} 三键在场） |
| D4 | 文案改「去开一场模拟面试 →」（诚实化）+ `pendingInterviewLaunch` 置位（tailCTA 与 pendingTab 同点触发）。**偏差说明**：需求原文写「InterviewHomeView.onAppear 消费」；实现复用 **InterviewTabView 既有 onReceive 消费点**（v3.14.0 深链中枢、成长页入口卡同款）——跨 Tab 深链一律走中枢是 A0 铁律 5 的既定纪律，且免去了「已在面试 Tab 时 onAppear 不触发」的新坑；消费语义与需求验收一致（切 Tab + 建场面板自动在场） | iOS 静态断言 + 全局「带上新简历」文案清零断言 |
| D5 | ① 入口收敛：PasteResumeView（全 App 深挖输入唯一宿主，4 Tab 6 入口）`.task` 拉状态 → **进行中单直达续看**（resumeDig=true 不重开挖不重粘贴，一处收敛全入口生效）；② 话术两套：「开始第一次深挖」（未挖过）/「查看深挖状态」（挖过报告不可见）——面试 Tab 门禁保留「去输入简历」语义；③ 假出口状态感知：1+1 守卫卡与 notStarted 卡在 latestDig 在场时按钮改「查看最新报告 →」（DirectionReportView），确无深挖才「开始第一次深挖」 | 「去深挖 →」「先去深挖一次 →」全仓清零断言 +「开始第一次深挖」在场断言（含注释字面量一并清理） |
| D6 | 服务端：List 前置收敛（asking/finished 超 2h → **abandoned** 终态；in_progress 防御性保留）+ `DELETE /api/interview/sessions/{sid}` 作废端点（软删 state='void'，列表过滤；只允许未完成场次）。iOS：未完成场次点入 **InterruptedSessionView**（题目数/已答数拉详情 + 中断说明 + 作废按钮）；reported ✓ 照旧、finished 可点（报告页有 D1-③ 重试兜底） | P4 四断言（asking 3h → abandoned / 报告 404 / DELETE 200 / 列表行消失） |

## 5. 批次 E · 契约加固级（2/2 ✅）

| FR | 实现 |
|---|---|
| E1 | `resume_routes.go` save 回包补 `"text": req.Text`（一行，iOS 不动）——E2-6 断言（回包 text 在场且等于提交值） |
| E2 | **`qa_v3141_local.py` 契约断言套件**：`contract_ok(payload, keys)` 原语（缺键/None 值即 False）覆盖 10 端点（需求点名 8 个 + oneplus1/status + resume/history 详表）：paywall/config（顶层 3 键 + table 行 7 键）、paywall/entitlements、purchase/mock（PurchaseResult 6 键）、deepdig/state、deepdig/report（含 scores_display 双分数）、resume/draft save、interview/sessions（行级 id/state/created_at/q_total）、resume/history（行级 id/source/generation/created_at）、oneplus1/status。**演练变红**：构造删 5 个关键字段的副本 → 同一断言函数 5/5 全 False（E2-9 断言——证明套件真断言非摆设）。auth 系列契约由 54 断言回归的注册/登录链路覆盖（token 结构逐字段消费） |

**E2 套件当场抓到并修复 2 个存量契约缺陷**（这正是套件的价值证明）：
1. **entitlements=null**：无权益账号 Go nil slice 序列化为 `null` → iOS `let entitlements: [EntitlementView]` 非 Optional 解码必败（新注册用户拉权益一直失败）→ View() 兜底空数组。
2. **ALREADY_OWNED 误映射 INTERNAL**：拒买错误码复用了 CodeInternal → iOS 按码分流展示错误文案时拿到错误类别 → 增补 `CodeAlreadyOwned` 专属码。

## 6. 批次 F · 自主研判（带走 2 / 顺延 4）

| # | 判定 | 理由 |
|---|---|---|
| F1 双 navigationDestination | ⛅ 顺延 v3.15 | iOS 17+ 多个 `navigationDestination(isPresented:)` 不同绑定同枝实际合法；v3.14.0 54 断言全绿基线含此结构。合并为 item 驱动路由枚举是导航结构重构，回归风险 > 收益。门禁「去输入简历」经 goPanel/goResumeInput 链路实测可达 |
| F2 跨 Tab 深链已在目标 Tab | ⛅ 顺延 v3.15 | 「弹栈到根」需要各 Tab NavigationStack 外提 path 绑定（与 F1 同族结构改动）。现状：pendingInterviewLaunch 消费（onReceive）在目标 Tab 内 push 面板可达（非死按钮）；完整弹栈随 F1 一并做 |
| F3 latestDig 选取 | ✅ **带走** | 服务端 Report 选取改 `WHERE state='reported'`（一行 SQL + 文案）——一次 failed 不再毒化体检/1+1/查看/导出/按需全下游。P3 断言：failed 单在场时 report 端点返回历史 reported 单 |
| F4 报告页冻结快照 | ⛅ 顺延 v3.15 | DirectionReportView 数据源从构造期 let 改读 app.latestDig 是视图层重构（涉及 12 处消费位）；下拉刷新 no-op 是体验瑕疵非阻断。与 v3.15 FR-G1（报告页标注出题来源）同批做 |
| F5 孤儿单终态化 | ✅ **带走** | `deepdig.New()` 启动即收敛：digging/fire1_done 全部置 failed（error 文案指路重试）+ **dig_free 行回补**（与 B3 同款）——服务重启不再留永久转圈单/10 分钟开挖锁误伤。iOS 侧轮询 8 分钟超时兜底原本就在（DigAnimationView:238）。重启场景 QA 沙盒不可复现 → 源码静态断言（P7） |
| F6 已答题回看 | ⛅ 顺延 v3.15 | 需求原文自注「或并入 v3.15 与 FR-G2/G3 同做」；DrillDetailView 状态机改动与续场（G3）同构，分开做会改两遍 |

## 7. 批次 G · v3.15 功能（4/4 ⛔ 零实现）

全仓 grep 复核：`1v1 / 一对一备考 / 日程提醒 / 日历 / 归因面板` 零命中；本版改动文件清单（iOS 12 + 服务端 10）逐一过审无 G 批功能夹带。面试闭环（FR-G1 真接通）/ JD 保底出题（FR-G2）/ 续场入口（FR-G3）/ 槽位二期（FR-G4）**均未动**——尾部 CTA 文案按需求要求诚实化（「带上新简历」→「去开一场模拟面试」），真接通留 v3.15。

## 8. 新增断言清单（50 条全绿，需求下限 18）

`server/scripts/qa_v3141_local.py`（假 SSE 网关 + 真二进制，与 v3.14.0 套件同基设）：

- **P0**（3）：health v3.14.1 / 工作流绑定 / 注册
- **P1 E2 契约**（10）：E2-1…E2-8 端点契约 + E2-9 演练删字段变红（5/5）+ E2-10 oneplus1/status
- **P2 资金**（8）：B1a/B1b sprint_pack 落账与拒买、A7-2 founding 首次扣占、A7-1 60s 去重、A7-3a 限流铺垫、B2 售罄换价双证、B2b 名额恒定、A7-3b/c 限流 429 + 幂等不堆叠
- **P3 深挖**（9）：D 第一单 reported 基线、D1a 故障 failed、B3 回补、F3 failed 不毒化、D1b 空载荷重启、D1c reported、D1d 额度 0 重复扣、D3+ E2-10 scoresSnap.ability + oneplus1 契约、A6a-预检 original 不截断
- **P4 面试**（4）：建场、D6a abandoned 收敛、D6b 报告 404、D6c 作废 + 列表行消失
- **P5 A6 free 门控**（3）：截断 / 导出 403 / 对照仅 stats
- **P6 C2**（1）：reverify scores_display
- **P7 iOS 静态**（8）：B4 分叉、D2 重置、D4 深链、D5 收敛、D4/D5 文案清零（两条）、F5/F3 源码断言

**回归**：`qa_v3140_local.py` 对 v3.14.1 二进制 54 断言全绿（health 断言按树内基线放宽为 v3.14.*，其余 53 条逐字不变）。

## 9. 工程纪律落实（需求 §8）

1. **单一状态源**：凡拉 state 必写回 digState——D5 入口收敛、D1 重试、A3 回写全部遵守；新增 InterruptedSessionView 详情为页面私有 @State（不进全局，读取型）。
2. **终态必须真实重启**：三处重试全部重新发起请求（D1）。
3. **信封契约同 PR**：本版全部响应结构变化（CodeAlreadyOwned / scores_display / entitlements 空数组 / blocks omitempty / voided）均在 E2 套件同批断言。

## 10. 交付物

1. `pivotpath-v3.14.1-full-mac.zip`（文件名无空格无序号——遵需求 §9）
2. 本报告 + 英文对照版（树根同目录）
3. README v3.14.1 速览章节（面向用户口径）+ onekey/VERSION.txt v3.14.1 条目 + check.sh 指纹 v3.14.1
4. onekey 同步：darwin/arm64 二进制（重编）+ config/scripts 原样（无配置变更）
5. iOS 改动 12 文件：Models / AppState / PivotPathApp / PaywallView / GrowthView / DirectionReportView / DigAnimationView / PasteResumeView / OnePlusOneResumeView / InterviewTabView / InterviewReportView / PathsView

## 11. 已知边界（诚实披露）

- 沙盒无 Xcode：iOS 侧经 swift_lint（35 Swift + 26 shell）+ 全仓 grep 模式清零 + 打包抽取实证；最终以你 Mac ⌘B 为准，有笔误回传 diff 我固化。
- D6 的「已答数」取自场次详情端点（GET /{sid} progress.answered）；被服务端 2h 收敛的场次在收敛前 iOS 行内不显示已答数（点入后显示）——需求未规定行内粒度，按最小实现。
- 限流计数含「窗外幂等回执」路径（所有非去重命中的购买请求都计数）；拒买（B1）不计数——实现期工程决策，已在 commerce.go 注释说明理由。
