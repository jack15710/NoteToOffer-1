# 当前状态（r60，2026-11-21）

## 1. 代码与构建

| 项 | 值 |
|---|---|
| 工作目录 | `/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-dev` |
| git | `32be639` r60（最新） |
| schema | 71（r54 brag digest） |
| 后端 | Go，`server/` + `onekey/` 启动脚本/配置 |
| iOS | SwiftUI，`ios/PivotPath.xcodeproj` |
| 最新包 | `LATEST/PivotPath-v7.1-core-20261121-r60-clean.zip` |
| 包 SHA256 | `8e9ddb023af3ef063aa91f6a11284cdcc1327263bb218be9274afdbb30a4053a` |
| 后端测试 | `go test ./...` EXIT=0 |
| iOS 构建 | BUILD SUCCEEDED |
| 部署 | **未部署、未 push、未 App Store** |

当前源码在 `SOURCE/`（旧 PRD/阶段文档已剔除）；最新包在 `LATEST/`。

## 2. 产品主流程

### 简历线（专业）
```
输入简历（English / 中文，输入=报告=最终简历，不翻译）
→ RESUME_PARSE_EN/ZH（解析）
→ P1_REVIEW_EN/ZH（五席评审 + 报告 + 修改 operation）
→ 用户确认/编辑/回答
→ P2_REWRITE_EN/ZH（结构化最终简历）
→ 模板选择 / PDF/DOCX 导出
```
- 语言不匹配直接拦截：英文选中文（CJK>10%）或中文选英文（CJK<30%）422，不调 LLM。
- 中文 PDF 走 iOS `ResumePDFRenderer`；DOCX 服务端加 `w:eastAsia`。
- 历史版本可在 ReviewFlow 输入页 `Choose from saved versions` 选择；变体版本带 `variant_of/variant_mode` 标记。

### 学生线
- `P1_STUDENT_EN / P2_STUDENT_EN`，独立 API 前缀/表/额度。
- 学生圆桌 `ROUNDTABLE_STUDENT` 已退役，接口 410；学生报告只用 P1 五席 panel。
- 中文学生当前复用专业线 `P1_REVIEW_ZH/P2_REWRITE_ZH`（桥接，不是学生专属中文 Prompt）。

### Brag（核心并入简历链路）
```
Capture 页「Merge Brag into resume」
→ BragDigestView
→ 30 条 brag 一批（一次 LLM）
→ BRAG_DIGEST_EN/ZH → 30 条 note 摘要 + overall
→ top5 digest 摘要
→ 用户选 note（≤15）
→ createMergeSession
→ ReviewFlow P1 → P2
```
- 付费（brag/standard）；每次 digest 扣 1 次 `organize`；手动 <30 也允许；量触发，不按时间。
- 单条 brag 教练：`BRAG_COACH_EN`，`/api/brag/{note_id}/coach`，按次扣 coach。
- S34（旧逐条异步整理）已下线；timeline 展示最新教练版；`/api/captures/{id}` 返回 `coach_text/display_text`，原文不变。

### 面试线
- 仍保留旧 v5 面试链路：`S14` 出题 → TTS → 作答 → `S22` 分轮评估 → `S23` 追问 → `S38` 终场终评。
- 当前 v7.1 简历主链不依赖面试线。

### 投递版 1+1
- `TAILOR_JD_EN/ZH`，`tailor_runs`；读 master 生成一页投递版，不覆盖 master。
- 旧 deepdig `S27` 的“1+1 两份简历”已退役，仅历史兼容。

## 3. 后台 / Prompt / 配置

- Prompt 页：`/admin/platform/prompts`，顶部语言筛选：
  - 顺序 All / English / 中文 / 日本語 / 한국어 / Español / Deutsch / Français / Português / Italiano / Русский；
  - 只有 All/EN/ZH 有 Prompt；其他 disabled +“暂无 Prompt”；
  - 槽位语言来自显式 `Language` 属性（RuntimePromptSlot / student PromptSlot / config.Slot），**不再靠后缀**。
- 当前 Prompt 页计数（r60，语言 All）：
  - Active runtime 7
  - Active config 23
  - 工具槽位（已退役）6
  - 其他退役/兼容 31
- 工具槽位（退役）：`ALIGN_JD_EN/ZH`、`ALIGN_LIGHT_EN/ZH`、`DIRECTION_EXPLORE`、`BRAG_ORGANIZE_EN`。
- **Brag digest 不属于工具退役**：`BRAG_DIGEST_EN/ZH` Active。
- S53：方向探索线（DiscoveryFlowView 照镜子）→ role profile → material_items(answer) → assemble → **旧 deepdig** `/api/deepdig/start`；不是面试线。
- S57：导出线 TemplatePicker 的 `ResumeContent` 结构化；P2 已有结构化时是兜底；暂保留。
- 学生圆桌/S27/S34/S36/S30 等已退役/折叠。

## 4. 权益 / SKU / 邀请码

- 唯一权益入口：`entitlements`；SKU catalog `catalog.skus`，热更新。
- 邀请码按 SKU 发权益；**新码叠加，不清旧权益**；同码幂等；付费权益不受影响。
- 自定义 SKU 精确匹配 catalog.skus；`gray_invite_*` 自定义 ID 不再被旧 gray 前缀吞掉。
- 批次 UI 已移除；当前是 SKU 下拉直接生成邀请码；`invite_batches` 表保留兼容。
- 免费教练额度 = 现有 monthly coach 配置；Brag digest 付费专属。
- 30 条 digest：`organize` 权益，失败退款。

## 5. 当前服务器（本地测试）

- 18080：本地综合服，r60 二进制；数据目录 `onekey/data`。
- 18081：测试服，常用 `/tmp/run-r43-test.sh`，数据 `/tmp/pp-r43/data`。
- admin token：`onekey/data/admin-token.txt`。
- 18080 测试库已多次重置；不要假设历史测试账号仍存在。
- 启动：`cd onekey && ./run.sh 18080`；停止：`./stop.sh`。

## 6. 关键目录

```
ios/PivotPath/Features/Resume/ReviewFlowV71View.swift   主简历流程
ios/PivotPath/Features/Growth/BragDigestView.swift      Brag digest UI
ios/PivotPath/Features/Capture/CaptureTabView.swift     Brag 入口
server/internal/resume/                                 P1/P2/parse/variant/tailor
server/internal/bragcoach/                              coach + digest
server/internal/httpapi/admin_prompt_page.go            Prompt 管理/语言/退役分组
server/internal/config/config.go                        NodeLifecycle
server/internal/store/store.go                          schema/migrations
```

## 7. 已知边界 / 不要误判

- Prompt 数据流页还没有语言下拉；只有 Prompt 页有。
- 日语/韩语/西语/德语等只有筛选项，没有 Prompt 正文。
- BRAG_COACH 只有 EN；S53/S57 等是语言中立单 Prompt。
- Brag digest UI 截图目前只有空态；API 真实跑通过（30 条、摘要、top5、detail）。
- 工具页入口已从 Resume 移除；Brag digest 入口在 Capture，不要重新挂回 tools。
- 旧 API/旧表仍可能可调用，但 UI/主流程已退役；不要据此恢复旧流程。
