# PivotPath / NoteToOffer · 文档库

> 唯一代码基线：`PivotPath-v7.1-r98`（git tag `v7.1-r98`）。
> 本目录收录**产品与项目资料**（背景、竞品、PRD、冷启动、版本需求），与代码同仓版本化；
> 旧的散落目录已清理，历史版本以本目录为准。

## 目录

| 目录 | 内容 | 说明 |
|---|---|---|
| `product/` | 产品背景、竞品研究、PRD、GTM、交付报告 | **需求与背景的唯一入口** |
| `v71/` | v7.1 的对齐审计、实现对照表 | 决策/验收口径 |
| `coldstart/` | 各期冷启动档案（20261121 / 20261122 / 20261125 / **20261126**） | 只保留文档与证据，不含源码 |
| `archive/` | 旧版设计稿/评审（s38 等） | 历史归档 |

> 运维文档：`ADMIN-LLM-LOGS.md`（后台「平台 → LLM 调用」页：按日期/槽位查看每次调用的请求与响应全文）。

## product/（背景与需求）

| 文件 | 原始位置 | 内容 |
|---|---|---|
| `PRD-v4.2.md` | workspace 根 `pivotpath-prd-v4.2-2.md` | 初代 PRD（含市场/竞品/用户画像/玩法） |
| `COLDSTART-v4.2.md` | workspace 根 `pivotpath-coldstart-v4.2-2.md` | v4.2 冷启动（项目背景、范围、验收） |
| `QA-REVIEW-v4.2.md` | workspace 根 `pivotpath-qa-review-v4.2-2.md` | v4.2 QA 评审结论 |
| `DELIVERY-REPORT-v4.2.0.md` | workspace 根 `pivotpath-v4.2.0-交付报告.md` | v4.2.0 交付与遗留 |
| `WORKLOG-v4.2-legacy.md` | workspace 根 `WORKLOG.md` | v4.2 期工作日志（历史） |
| `PRODUCT-BRIEF-v7.1.md` | r35 包 `NOTETOOFFER-PRODUCT-BRIEF-v7.1.md` | **v7.1 产品简报（背景/定位/差异化）** |
| `COMPETITOR-RESEARCH-BRAG-v2.md` | r35 包 `BRAG-COMPETITOR-RESEARCH-v2.md` | **竞品分析（Brag 赛道 v2）** |
| `BACKGROUND-STRATEGY-MASTER50-01.md` | r35 包 `MASTER-50-v5需求包/…` | **背景与战略（MASTER-50 v5）** |
| `CAPTURE-PRODUCT-REVIEW.md` | r35 包 `docs/archive/…` | 随手记（Capture/Brag）产品复盘 |
| `GTM-PILOT-PRICING.md` | r35 包 `COLD-START/08-STUDENT-EDITION/…` | 学生版 GTM 与试点定价 |

> 说明：r35 包已删除，以上 5 份是从该包中挑出的**唯一副本**，请勿删。

## v71/

| 文件 | 内容 |
|---|---|
| `ALIGNMENT-AUDIT-r2.md` | v7.1 r2 需求对齐审计 |
| `IMPLEMENTATION-MAP-v7.1.md` | v7.1 实现对照表（需求 → 代码 → 验收） |

## coldstart/

| 期 | 内容 |
|---|---|
| `20261121/` | 00–04 交接文档、FROZEN-MANIFEST、SHA256SUMS、HANDOFF 证据（截图/PDF） |
| `20261122/` | 同上（含 DECISIONS / NEXT-STEPS / HOW-TO-VERIFY） |
| `20261125/` | 00-START-HERE / 01-CURRENT-STATE / 02-OPEN-REQUIREMENTS / 03-WORKLOG-LAST20 / 04-NEW-AGENT-PROMPT |
| `20261126/` | **当前交接**：00-START-HERE（环境/源码地址/启动/坑）、01-CURRENT-STATE、02-NEXT-STEPS（打印侧栏 v3 等）、03-HOW-TO-VERIFY、04-NEW-AGENT-PROMPT |

> 三期冷启动的 `SOURCE/`、`LATEST/`、`CONVERSATION/` 属代码与流水，未归档（代码以 git 为准）。

## 维护规矩

1. **新需求**：进入对应版本目录（如 `v71/` 或新建 `v72/`），文件名带版本与日期。
2. **背景/竞品更新**：更新 `product/` 同名文件并在文首写「更新日期 + 变更摘要」，旧版另存 `product/history/`。
3. 文档改动随代码一起 commit，tag 与发布包一致（`v7.1-r98`…）。
4. 不再新建散落在 workspace 根的 md；一律进本目录。
