# 冷冻清单 / 包内容

## 基线与来源

| 项 | 值 |
|---|---|
| 源仓库 | `/Users/hejie/Documents/deepseek-harness/default-workspace/work/PivotPath-v7.1-dev` |
| git | `32be639` r60 |
| 包 | `LATEST/PivotPath-v7.1-core-20261121-r60-clean.zip` |
| 包 SHA256 | `8e9ddb023af3ef063aa91f6a11284cdcc1327263bb218be9274afdbb30a4053a` |
| schema | 71 |
| 后端测试 | `go test ./...` EXIT=0 |
| iOS | BUILD SUCCEEDED |
| 部署 | 未部署、未 push |

## 本目录包含

| 路径 | 内容 |
|---|---|
| `00-START-HERE.md` | 新 agent 提示词与阅读顺序 |
| `01-CURRENT-STATE.md` | 最新代码/流程/配置/边界 |
| `02-DECISIONS.md` | 已拍板产品/工程决策 |
| `03-NEXT-STEPS.md` | 下一步优先级 |
| `04-HOW-TO-VERIFY.md` | 构建/测试/测试服命令 |
| `SOURCE/` | 最新源码（旧 PRD/阶段报告已剔除） |
| `LATEST/` | **仅最新** r60 包 + SHA |
| `CONVERSATION/session.v4.jsonl` | 完整对话原始事件流（脱敏） |
| `CONVERSATION/transcript.md` | 可见 user/assistant 文本（脱敏） |
| `HANDOFF/` | r60 最新报告 + 关键证据截图 |
| `HANDOFF/EVIDENCE/` | r52–r54 最新截图/PDF |

## 本目录故意不包含

- 旧 PRD、分阶段需求、R33–R59 阶段报告、COLDSTART/HANDOFF 旧文件；
- `MASTER-50-v5需求包`、`COLD-START/`、`handoff/`、旧 `docs/`；
- r52–r58 旧 zip（只保留 r60）；
- `.git`、`onekey/data`、数据库、token、API key、构建缓存；
- 源包中的双平台 server 二进制（最新 r60 zip 已包含）。

## 清理说明

- 原始仓库未被删除/重写；旧文档仍在原仓库，但**新 agent 不应阅读**。
- 冷启动副本只保留最新代码与最新结果。
- 会话原始 JSONL 已脱敏：`sk-*`、admin token、Bearer token 替换为 `*_REDACTED`。
- 如果发现旧文档被新 agent 引用，视为违规，直接以本目录为准。
