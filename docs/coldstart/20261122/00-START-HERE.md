# PivotPath / NoteToOffer v7.1 — 冷启动入口（r64 里程碑，2026-11-22）

> 这是**唯一入口**。新 agent 从这里开始；不要翻旧 PRD、R33–R63 阶段报告、旧 COLDSTART/HANDOFF 或旧 zip。

## 路径

```
/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-COLDSTART-20261122/
```

## 阅读顺序（必须按顺序）

1. `00-START-HERE.md`（本文件）
2. `01-CURRENT-STATE.md` — 当前代码/模型/流程/入口/边界
3. `02-DECISIONS.md` — 已拍板的产品与工程决策（含 r61–r64 新增）
4. `03-NEXT-STEPS.md` — 下一步优先级
5. `04-HOW-TO-VERIFY.md` — 构建、测试、模拟器验收、测试服
6. `FROZEN-MANIFEST.md` — 本包包含/排除了什么
7. `SOURCE/` — 最新源码（r64 包内容，已剔除旧文档）
8. `LATEST/PivotPath-v7.1-core-20261121-r64.zip` — 最新可运行包（含双平台 server 二进制）
9. `HANDOFF/R64-MILESTONE.md` — r61→r64 汇总报告
10. `HANDOFF/EVIDENCE/` — 模拟器截图、最终 PDF、分组/校验记录

## 给新 agent 的提示词（直接复制）

```text
你是继续 PivotPath / NoteToOffer v7.1 的工程 agent。

冷启动材料路径（唯一入口）：
/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-COLDSTART-20261122/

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
- git 1480b8f（r64）
- schema 71
- 最新包：LATEST/PivotPath-v7.1-core-20261121-r64.zip
  SHA256 见 LATEST/*.sha256
- 后端 go test ./... EXIT=0（34 包）；iOS BUILD SUCCEEDED
- 默认模型 DeepSeek（deepseek-chat），不再使用 GLM

约束：
- 不要从旧 PRD/阶段文档/旧 COLDSTART/旧 zip 推断需求；只信本目录。
- 不要从头重写，不要猜产品；先读代码和最新报告。
- 不部署、不 push、不提交 App Store/TestFlight，未经用户明确确认。
- 改动必须带测试；涉及 UI 要截图；涉及数据/迁移要说明兼容。
- 工作模式：agent 自己少写代码，多派子代理执行、自己做审核/回归/方案。
- 密钥/token 不进代码和报告。

第一步：
1) 读 01/02/03/04；
2) `git status`、`git log -5`；
3) 跑后端全量测试和 iOS 构建；
4) 从 03-NEXT-STEPS.md 的第 1 项开始，不要自行扩大范围。
报告时给出：改了什么、怎么验证、包/SHA（仅里程碑）、未完成项。
```

## 当前最重要的三件事

1. **Brag → 评审的完整商业闭环**：digest → 保存方向版本 → （升级后）导入评审 context 已跑通；
   但 brag 会员仍不能直接评审（按设计），需要确认升级引导的转化路径是否够顺。
2. **中文/多语言链路**：中文 P1/P2 已回到中文输出，S51 已多语言；下一步是把「新增语言 = 加一份
   `s51_<lang>.json` / `p1_review_<lang>`」这套机制写进文档并在后台暴露。
3. **里程碑节奏**：日常只 commit；打包/刷新冷启动只在里程碑做（本次是第一次）。

## 不要做的事

- 不要再用 GLM 作为默认模型（默认已切 DeepSeek；用户环境有 `DEEPSEEK_API_KEY`）；
- 不要把 Brag digest 当工具退役（它是 Brag 并入简历的核心）；
- 不要直接改 `prompt_versions` 就以为生效（有进程内缓存，必须走后台发布/恢复默认或重启）；
- 不要在未确认的情况下部署/push。
