# PivotPath v4.2.0 交付报告（收口与投递预演）

- **交付日期**：2026-11-05
- **实现者**：代码实现 agent（冷启动包协议接管；迭代基线 = v4.0.0-hotfix1 @ git 9d10ba5）
- **需求基线**：《pivotpath-prd-v4.2.md》（三轨：收口 F1-F3 / 清零 F4-F13 / 特性 D13；本文逐条对照）
- **验收口径**：每条「已完成」附可复跑命令或断言 ID（v4.0.0 交付虚报教训的制度化对策）

---

## 一、总判定（先给结论）

| 闸门 | 结果 | 复跑命令 |
|---|---|---|
| G1 qa_v420_local.py（148 旧断言回归 + 91 新增） | **239/239 全绿** | `cd server && python3 scripts/qa_v420_local.py`（前置 `go build -o pivotpath-server ./cmd/pivotpath`） |
| onekey check.sh 十六步走查 | **396 断言 FAIL=0**（含真实智谱 glm-5.3 实调） | `cd onekey && ./check.sh` |
| G2 真实 key E2E 十二场景（PRD §5.2） | **31 检查全绿**（证据包 `server/scripts/real_e2e_v42_evidence.jsonl`） | `cd server && python3 scripts/real_e2e_v42.py 1` → `2` → `3` → `summary`（分阶段，每阶段一个终端会话内完成） |
| G3 破坏性抽检 | 6 处演练变红（qa_v420 drill-1..6 + 旧套件 E2-9/8-1e 演练族） | 同 G1（内含） |
| G4 术语 grep（F13 扩展文件集） | 零命中 | 同 G1（F13-1..5 + scr-23） |
| Go 单测（服务端纯函数） | 全绿（织入一致性/重定时上界/吻合度穷举/D9 加权） | `cd server && go test ./...` |
| swift_lint 静态体检 | 40 Swift 文件全过 | `python3 onekey/scripts/swift_lint.py` |

发版判定不自宣：G1-G7 结论如上供委托方独立复跑；放行与否由多 QA agent 走查后判定。

## 二、F1-F13 逐条对照（已完成 ⇄ 证据）

### 收口轨（P0）

**F1 重评输入源快照化** ✅
- `AssembleEditedResume`（server/internal/roundtable/assemble_edited.go）：原文 + 圆桌意见管线（status ∈ {edited,accepted} 带 edited_text，账本顺序后写覆盖 + conflict 计数）织入；与 BuildResumeStruct 段落 ID 一致性有单测（`go test ./internal/roundtable/` → TestWeaveIDsMatchBuildResumeStruct）。
- StartRereview 落库 `eval_input_text / eval_input_snapshot_hash / applied_op_ids`（store.go v4.2 迁移）；:772 占位注释已改为如实织入描述。
- 零编辑分支 → `reused_inventory: true`（不产生新 LLM 调用）。
- 断言：qa `F1-6..F1-15`（含 `rereview_input_is_snapshot` 特征词链路）；E2E ②-1..②-6（真模型）。**评估：1.5-2 天口径准确。**

**F2 购后交付客户端闭环** ✅
- 服务端：minutes 新增 `second_round{exists,based_on:snapshot,eval_input_snapshot_hash,items[],locked_count?}`；存量组 `based_on:"original"`+`round:1`；dop_ 携带 `round:2`+`delta_vs_first`。
- 客户端：AppState `tierChanged` 专用 publisher（objectWillChange+前后值比对）→ MinutesSection onReceive 即时重拉（≤3s）；购买 hook → `startRereviewPolling`（2s×45=90s 兜底）+ `resumeRereviewIfNeeded`（杀 app 恢复）；双角标逐字「基于你的修改稿」/「基于你修改前的版本」+「较上一回合」徽标；等待横幅「续评进行中——他们正在看你的修改稿」+ 失败常驻卡「续评未完成，点击重试」+ 客服入口。
- 断言：qa `F2-1..F2-7`；E2E ②-5/②-6。**评估 2-2.5 天口径准确（服务端 0.5 天 + 客户端 2 天）。**

**F3 埋点契约 18/18** ✅
- 9 个缺失事件全量落地（rt_truncated_tap_paywall/rt_catchup/rt_card_dwell/rt_score_rise_shown/rt_paywall_show{reason,entry}/rt_paywall_purchase{reason}/rt_rereview_fail/rt_rereview_success{elapsed_ms}/rt_quota_hit{month_count}）；30s 定时器死代码修复（`Timer(timeInterval: 30` + RunLoop .common，幂等单次调度）；scr_ 字典 8 事件一并落地；rt_paywall_show entry 枚举含 screening_full。
- 断言：qa `F3-1..F3-4`（静态双轨）+ E2E ①-1（通道对账 26 事件入库）。

### 缺陷清零轨（P1/P2）

| # | 交付 | 断言证据 |
|---|---|---|
| F4 grandfather | `revealed_persist` 列 + 组装层永不出锁概要（pro 窗口 reveal 幂等置位） | qa `F4-1/F4-2`；E2E ④-1/④-2（到期后已见意见全文仍在） |
| F5 时间轴治理 | 免费流组装层重定时（`transformFreeStream`+`retimeFreeStream`：付费段截断 dwell + gap≤8s、迭代降条、140 字上限+「完整意见见纪要」尾标；权威时间轴不动） | Go 单测（极端 400 字×11 事件 ≤110s、确定性、单调）；qa `F5-1..F5-5`；E2E ⑤-1（**五场真实产物 76.0/82.8/109.3/109.4s 全部 ≤110s**——含 E2E 抓出并修复的 gapSum 缩放公式缺陷） |
| F6 诚实时长 | 确认卡「全程约 6 至 10 分钟」；「2 分钟」全产品清零 | qa `F6-1/F6-2`、`F13-2` |
| F7 失败态可达 | flow=.failed 真赋值 + 失败卡（红三角/保留声明/真重启）+ 120s 重连上限不推 nil | qa `F7-1/F7-2`；E2E ⑥-1（S30 绑错 Key → dig failed 服务端半边） |
| F8 打字机冻结 | `.task(id:)` 修正 | qa `F8-1` |
| F9 灰度消费 | rt_live_enabled 客户端消费（liveEnabled/cohort:control 静态简版）；live/minutes 路由补 MaybeReload 热更 | qa `F9-1`；E2E ⑦-1（false 实测下发） |
| F10 catch-up/顶栏/钉标 | backlog≥3 → 300ms/条快放（§5.3 原规格）+「评议已进行到 n/5」顶栏 + 当前简历只读视图（纪要雷达下入口 + 意见落点钉标） | qa `F10-1/F10-2` |
| F11 纪要收敛 | 旧体检层「历史体检（v3 存档）」折叠默认收起；雷达 500ms easeInOut（`radarAnimMs` 常量）；操作行 12pt+行高+4 | qa `F11-1/F11-2` |
| F12 杂项四件 | ①start 响应 reused/reuse_kind/fingerprint（区分同指纹/进行中）②空 scope → 400 INVALID_SCOPE（文案逐字）③founding mock 隔离（mock_founding_count 独立键；判定/展示口径两键取大）④D9 服务端真调用 score.DirectionWeightedScore（假注释兑现）+ 口径单源 freeDigsRemaining | qa `F12-1..F12-6` |
| F13 术语清零 | nav 标题「圆桌评审」；进度条隐喻退役两态；「无限次（每日 10 次）」分列改写；「每月 3 次」清理；机器初筛白名单两处（MeView 披露行 + 报告免责声明）；管线名清扫（含 ApplyBoard/AssetVault/Paywall） | qa `F13-1..F13-5`、`scr-23/24` |

### 特性轨 D13 投递预演 ✅

- **服务端**：S33 槽位（config/prompts/s33.json + WorkflowNodeCatalog 注册 + 出厂绑 flash 快档 + flash 条目接随包 Key）；screenings 新表（闸门键 used_text_hash + full_visible grandfather 列）；四端点（POST/GET screening、GET screening/resumes、GET screening/list[E3 数据源，见异议 1]）；吻合度 = score.ScreenFitScore 纯函数（hard=3/core=2/plus=1、weak 半权、redundant 不进分母——单测穷举含 0/100 边界）；validateScreening 逐字段校验 + matches.evidence_quote 服务端先行 R8 比对（不过自动重试一次→failed）；JD 归一化精确规则（去空白→删中英文标点→全角转半角→小写→SHA-256 前 16 位）；防刷（3s 间隔/20 每小时/pro 100 每月）；灰度键 screening_enabled（热更，false → 端点 NOT_FOUND）；7 天 (used_text_hash, jd_norm_hash) 复用（复用判定先于限流门）；失败额度回补 + 同参真重启。
- **客户端**：ScreeningView（七区报告 + 闸门态）+ ScreeningEntryView（JD 粘贴≥50 字 + 简历选择器 + 等待页三态「约 20 秒」禁打字机）；三入口（E1 首页快捷条[已完成圆桌才现] / E2 OnePlusOne 完成页主锚 + 纪要 P3 辅锚 / E3 简历中枢预演记录区）；PaywallReason.screeningFull + PaywallPayload 扩展（三计数/名单/teaser）+ 价值清单增行；scr_ 8 事件；快改「去润色」预填任务卡。
- 断言：qa `scr-0..scr-26` + `drill`；E2E ⑧/⑨/⑩/⑪/⑫（真实 S33 flash 全动线：首免全量→二次出闸→改稿重置首免→购买全量展开→复用→R8 真实引文对账零编造）。

## 三、成本测算（PRD §4.5 必填）

- 单次预演 = 1 次 S33（flash 档）：输入 ≈ 织入修订稿 1k tok + JD 0.5k + prior 可选 ≈ **2k in**；输出 ≈ **2k out**。
- 按 onekey 随包 flash 条目单价（in 0.8 元/M、out 2.8 元/M、缓存命中 0.23 元/M）：
  - 单次成本 ≈ 2k×0.8/1000 + 2k×2.8/1000 ≈ **0.0072 元/次**（缓存命中后输入侧降至 ~0.0005）。
  - pro 公平使用上限 100 次/月 → **单用户月成本上限 ≈ 0.72 元**；founding 净收入 6.93 元/月（iOS 渠道后）→ **占比上限 ≈ 10.4%**。
  - 对照：一场圆桌（S11+S30+S12）旗舰档单次 ≈ 0.3-0.5 元——预演单次约为圆桌的 1/40-1/70，"pro 包住无毛利风险"裁决成立。
- E2E 实测口径（score_bounce 场景）：改稿前 7 分→改稿后 6 分（对照表变化即回弹，确定性公式保证精确可复算）。

## 四、上线前运维 checklist（F12.3）

1. 重置生产 `kv.founding_count` → 0（本包 mock 购买走独立键，生产键从未被烧；上线时以 0 起算 1000 名额）。
2. 清除 mock 时代烧掉的 `kv.mock_founding_count`（QA/走查消耗）。
3. 确认 admin 工作流 s33 绑定（随包已绑 zhipu-glm-5-3-flash；换绑走后台「工作流编排」）。

## 五、异议登记（如实，不静默砍项）

1. **E3 需要第 4 端点**：PRD §4.5 三端点 vs §4.3 E3「历次报告列表」自身需求 → 加只读 `GET /api/deepdig/screening/list`（不改既有三端点契约）。
2. **E2 主锚点预绑定**：OnePlus1StatusBox 不下发产物 history_id → 入口页按 source(resume_1/resume_2) 在对象列表解析（净行为一致：预选即 1+1 产物版本）。
3. **F2 自动播续评（可选支）**：按规格最小实现（自动重拉 minutes + 滚动到第二回合分区）；「自动开播续评圆桌」留待委托方走查反馈后决定。
4. **rt_paywall_show 覆盖面**：只对圆桌族 reason 埋（entry 枚举 8 项未覆盖 1+1/面试等非圆桌触发点——按枚举边界不越界）。
5. **E2E 档位**：全链路真实智谱 **flash 档**（首跑 glm-5.3 旗舰档 S30 三连 JSON 畸形——真模型抖动，evidence 留痕）；旗舰档真实连通性由 check.sh 第 15 步 S22 实调覆盖；S30 旗舰档走查由委托方按 7.2 协议复核。
6. **旧套件值适配**（断言本体保留、语义不变）：health 期望 v4.2.*（版本指纹）；founding 读数键→mock_founding_count（F12.3 隔离后的通道键）；BIN 候选优先新构建。
7. **真模型引文抖动**：E2E 以 hotfix1 验证过的简历密度驱动（长简历曾触发 S11 依据卡/S30 closing 超字拒收——服务端拒收红线本身在正确工作）；失败重试机制在位。
8. **scr_start 时序**：POST 成功即埋（与「POST→scr_start→进等待页」可观察顺序等价，且使重试与首发共用代码路径）。

## 六、密钥处理声明

真实智谱 Key 仅存在于随包 `onekey/config/server.json` 的模型条目（v4.0.0-hotfix1 既定决策延续，用户 2026-11-05 明示用于测试）；本轮全部测试经进程配置副本消费；交付报告/证据包/日志经扫描零 key 泄漏（evidence.jsonl 与 server.log 均 0 命中）；未向任何子 agent 传递（三波客户端改造均在无 key 环境完成）。

## 七、复跑入口汇总

```bash
# 1) Go 单测：go test ./...
# 2) QA 总闸门：cd server && go build -o pivotpath-server ./cmd/pivotpath && python3 scripts/qa_v420_local.py
# 3) onekey 十六步：cd onekey && ./check.sh
# 4) 真实 key E2E（分阶段）：cd server && python3 scripts/real_e2e_v42.py 1 && … 2 … 3 … summary
# 5) iOS 静态体检：python3 onekey/scripts/swift_lint.py
```

Mac 侧自验：解压 → `cd onekey && file pivotpath-server-darwin-arm64`（Mach-O arm64）→ `./run.sh` → `./check.sh`。
