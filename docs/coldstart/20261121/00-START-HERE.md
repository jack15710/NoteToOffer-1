# PivotPath / NoteToOffer v7.1 — 冷启动入口

> 这是**唯一入口**。新 agent 从这里开始，不要再去翻旧 PRD、R33–R59 阶段报告、旧 `COLDSTART/HANDOFF` 或旧 zip。

## 路径

```
/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-COLDSTART-20261121/
```

## 阅读顺序（必须按顺序）

1. `00-START-HERE.md`（本文件）
2. `01-CURRENT-STATE.md` — 当前代码/流程/配置/边界
3. `02-DECISIONS.md` — 已拍板的产品与工程决策
4. `03-NEXT-STEPS.md` — 下一步优先级
5. `04-HOW-TO-VERIFY.md` — 构建、测试、测试服
6. `FROZEN-MANIFEST.md` — 本包包含/排除了什么
7. `SOURCE/` — 最新源码（旧文档已剔除）
8. `LATEST/PivotPath-v7.1-core-20261121-r60-clean.zip` — 最新可运行包（含双平台 server 二进制）
9. `CONVERSATION/session.v4.jsonl` — 完整对话原始事件流（已脱敏）
10. `CONVERSATION/transcript.md` — 可见 user/assistant 消息（便于快速读）

## 给新 agent 的提示词（直接复制）

```text
你是继续 PivotPath / NoteToOffer v7.1 的工程 agent。

冷启动材料路径（唯一入口）：
/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-COLDSTART-20261121/

先按顺序读：
00-START-HERE.md
01-CURRENT-STATE.md
02-DECISIONS.md
03-NEXT-STEPS.md
04-HOW-TO-VERIFY.md
FROZEN-MANIFEST.md

工作目录：
/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-dev

最新状态：
- git 32be639（r60）
- schema 71
- 最新包：/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-COLDSTART-20261121/LATEST/PivotPath-v7.1-core-20261121-r60-clean.zip
  SHA256 8e9ddb023af3ef063aa91f6a11284cdcc1327263bb218be9274afdbb30a4053a
- 后端 go test ./... EXIT=0
- iOS BUILD SUCCEEDED

约束：
- 不要从旧 PRD/阶段文档/旧 COLDSTART/旧 zip 推断需求；只信本目录。
- 不要从头重写，不要猜产品；先读代码和最新报告。
- 不部署、不 push、不提交 App Store/TestFlight，未经用户明确确认。
- 改动必须带测试；涉及 UI 要截图；涉及数据/迁移要说明兼容。
- 不要覆盖 master/旧数据；不要删除历史，只新增/修复。
- 密钥/token 不进代码和报告。

第一步：
1) 读 01/02/03/04；
2) `git status`、`git log -5`；
3) 跑后端全量测试和 iOS 构建；
4) 从 03-NEXT-STEPS.md 的第 1 项开始，不要自行扩大范围。
报告时给出：改了什么、怎么验证、包/SHA/未完成项。
```

## 当前最重要的三件事

1. **Brag digest 端到端验证**：Capture 页入口 `Merge Brag into resume` → `BragDigestView` → 30 条摘要 → 选 note → merge → P1。
2. **S53 / S57 产品决策**：S53 是方向探索/旧 deepdig 链路，不是面试线；S57 是模板导出前结构化兜底。先决定是否退役/改造，再动代码。
3. **后台数据流语言筛选 + Prompt 分区**：Prompt 页已有语言属性/筛选；数据流页还没有同款语言下拉；槽位应按 简历/面试/Brag/学生/运营/工具 分区。

## 不要做的事

- 不要打开/沿用旧 `MASTER-50-v5需求包`、`COLD-START`、`handoff/`、旧 `R33–R59` 报告；
- 不要把 r52–r58 的旧 zip 当作最新；
- 不要把 Brag digest 当工具退役（它是 Brag 并入简历核心）；
- 不要在没有确认的情况下部署。
