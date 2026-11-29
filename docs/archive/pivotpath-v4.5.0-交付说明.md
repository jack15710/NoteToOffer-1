# PivotPath v4.5.0（五 Tab 随手记波 · 服务端收口 + 打包修复）交付说明

- **日期**：2026-11-06 · **性质**：MASTER-42 v4.5 三波（A/B/C iOS）之后的服务端收口小刀 + 上会话中断遗留修复
- **版本指纹**：沿用 `v4.2.0`（与上会话 v4.5 波次既定口径一致——qa_v420 / real_e2e_v45 的 health 断言不动）
- **验收**：qa_v450_local.py **51/51**（44 旧 + QA3 收口族 7 新）· qa_v420 239/239 · qa_v441 23/23 ·
  qa_v3141 94/94 · qa_v3140 54/54 · go vet/test 零告警 · swift_typecheck 48 文件 + swift_lint 48 Swift + 27 shell 全绿 ·
  **真实智谱 Key E2E（real_e2e_v45.py）24/24 全绿** · onekey check.sh **十六步 396 断言全绿（含 glm-5.3 真模型实调终验）**

## R1 随记整理打包事故修复（真 bug——上会话中断遗留）

- **根因**：`onekey/config/prompts/` 缺 `s34.json`（server/config 有、随包没有）→ 槽位扫描加载后
  `llm: 槽位不存在 S34` → 随记整理（S34）全链路死 → career_facts 不落 → 方向生成连锁报
  「还没有可用的经历沉淀」。
- **修复**：s34.json 同步进随包配置；真实 Key E2E 实测 S34 flash 整理出稿（summary/tags/quantifiers 全维）。

## R2 版本评分快照补写（Wave B 遗留②收口）

- `directions.go runGenerate`：ondemand 物化版本 INSERT 补写 `scores` + `score_card` 两列。
- **口径**：沿用账号最近一次**已评估**版本的快照（04 §6.5「版本分=快照、禁读实时分」）；
  绝不实时打分、绝不编造分数——纯随记新用户无评估基线 → 留空，客户端「还没有评分快照」降级卡保留。
- **点亮面**：方向详情版本时间线分数列 / VersionDetailView 双评分条 / 简历中枢 Hub 卡 latest_score 分数环。
- 断言：V45-49a（无基线留空降级保留）/ 49b（基线沿用逐字比对）/ 49c（Hub 卡 78.6 环点亮）三段。

## R3 冲刺实体字段下发（Wave A/C 遗留⑦③收口）

- `GET /api/today` 增 `sprint`（开始页冲刺卡数据源——TodayBox.sprint）；`GET /api/growth/radar` 增 `sprint`
  （「我的」页冲刺剩余行——GrowthRadarBox.sprint）；两处同源 `Store.ActiveSprint` 单一读取口。
- 客户端 DTO 全可选解码（上会话已就位），本刀补服务端字段即点亮，旧客户端零影响。
- 断言：V45-47 / V45-48。

## R4 场次详情深链两键直下发（Wave B 遗留④收口）

- `interview.go sessionView` 补 `direction_id` / `resume_history_id` 两键——
  面试报告页「回到这版简历」回链不再依赖 GET /api/interview/sessions 列表反查（>50 场旧法失效问题根治）。
- 断言：V45-46。

## R5 测试与自检修缮（本轮实抓实修）

| # | 位置 | 问题 | 修复 |
|---|---|---|---|
| 1 | real_e2e_v45.py 45E-6 | source_ref 漏 `we:` 前缀（事实表实际已有行） | 对齐 qa_v450 V45-9 口径 `we:<id>` |
| 2 | real_e2e_v45.py 45E-13/14 | 轮询 Direction Detail 的 full_text——该端点按契约只给分数/字数元数据 | 改轮询 latest_history_id 回填（与客户端同语义）+ 全文走 `/api/resume/history` 真实客户端路径 |
| 3 | real_e2e_v45.py 45E-17 | offer 申报缺 direction_id（服务端与 iOS OfferReportSheet 契约必带） | 补 direction_id + 认证卡方向名/署名断言 |
| 4 | walkthrough-workflow.sh | 节点目录断言 22 节点未跟上 v4.5 s34 入图（实际 23） | 期望值改 23（注明 v4.2 s33 + v4.5 s34） |
| 5 | check.sh 第 15 步 | 只认配置内明文 Key；密钥纪律升级为环境变量注入后真模型终验恒跳过 | 兼容 `api_key_env`（provider 级回退）——Key 不落盘也能完成实调终验 |

## R6 交付物重铸（三平台二进制）

- `go vet ./...` 零告警 + `go test ./...` 全绿后重编：
  `onekey/pivotpath-server-linux-amd64`（沙箱实测用）· `pivotpath-server-darwin-arm64` / `-amd64`
  （交叉编译重铸——恢复「Mac 打开即用」；纯 Go 依赖栈 modernc.org/sqlite 交叉编译安全）。
- check.sh 十六步在本沙箱（Linux x86_64）真跑通过；Mac 侧按手把手文档 ⌘B 装 iOS 即可。

## 密钥处理声明

- 真实智谱 Key 仅经 `ZHIPU_API_KEY` 环境变量注入进程（qa/走查/E2E 同一口径）；不打印、不写配置、不落证据档。
- 全树 + /tmp 证据目录扫描（含 evidence.jsonl / server.log / check 日志）**零泄漏**。

## 复跑命令

```bash
cd server && go build -o pivotpath-server ./cmd/pivotpath
QA_SERVER_BIN=pivotpath-server python3 scripts/qa_v450_local.py     # 51/51
QA_SERVER_BIN=pivotpath-server python3 scripts/qa_v420_local.py     # 239/239
python3 scripts/qa_v441_local.py && python3 scripts/qa_v3141_local.py && python3 scripts/qa_v3140_local.py
ZHIPU_API_KEY=<你的key> QA_SERVER_BIN=pivotpath-server python3 scripts/real_e2e_v45.py   # 24/24
cd ../onekey && ZHIPU_API_KEY=<你的key> ./check.sh                  # 十六步 396 断言（含真模型终验）
python3 scripts/swift_typecheck.py ../ios/PivotPath                # 48 文件四族体检
```

## 剩余事项（如实登记，不影响本版验收）

1. **服务端 P-04 SKU 细分**（Wave C 遗留①）：L1 双卡（pro_yearly/pro_monthly 各自 SKU + intro 价落账）——
   当前双卡同走 pro 条目 mock SKU，上架前需扩 commerce 价目与 verify 契约。
2. **sprint_pack 复售开闸**（Wave C 遗留②）：v4.0 停售硬闸期，iOS「买一包」错误透传真实原因（纪律行为）；
   开售恢复同 SKU 即通，sprints DAO 与下发字段本轮已全部就位。
3. **iOS 侧遗留**（严禁越界文件，留给后续波）：InterviewTabView 内页 navigationTitle「面试」、
   统计微条「累计 N 条」近似值、回流横幅双源近似——均为体验微调非缺陷。
4. 版本史列表端点（/api/resume/history）暂不下发 score_card——VersionDetailView 评分依据卡继续走降级说明，
   待服务端补投影后自动点亮（本刀已把 score_card 落库，后续零迁移）。
