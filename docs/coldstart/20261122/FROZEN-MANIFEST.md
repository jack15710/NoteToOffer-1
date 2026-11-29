# FROZEN MANIFEST — r64 冷启动包（2026-11-22）

## 包含

| 路径 | 内容 |
|---|---|
| `00-START-HERE.md` | 入口 + 给新 agent 的提示词 |
| `01-CURRENT-STATE.md` | 代码/模型/产品面/后台现状 |
| `02-DECISIONS.md` | 已拍板决策（A–F 旧 + G r61–r64 新增） |
| `03-NEXT-STEPS.md` | P0–P3 待办 |
| `04-HOW-TO-VERIFY.md` | 构建/测试/测试服/模拟器/导出验证 |
| `SOURCE/` | r64 源码与产物（= 包内容，已剔除旧文档与数据） |
| `LATEST/PivotPath-v7.1-core-20261121-r64.zip` + `.sha256` | 最新可运行包 |
| `HANDOFF/R64-MILESTONE.md` | r61→r64 汇总报告 |
| `HANDOFF/EVIDENCE/` | 模拟器截图、最终 PDF、分组与校验记录 |

## 排除

- `.git/`（用 `git log` 在 `PivotPath-v7.1-dev` 看历史）
- `onekey/data/`（数据库 / admin token / secret.key —— **绝不进包**）
- `docs/`、`MASTER-50-v5需求包/`、旧阶段报告（R33–R60）、旧 zip
- 历史包 `PivotPath-v7.1-core-20261121-r60.zip` 仍在旧冷启动目录，不删除

## 校验

```
shasum -a 256 LATEST/PivotPath-v7.1-core-20261121-r64.zip
# bebf554f11fc842c69365fb34cd3d579172c01d620c36036572d95b8be0b9d4f
```

## 关键事实（写死，避免漂移）

- git `1480b8f`（r64）；schema 71
- 默认模型 `deepseek-chat`；两份 `server.json` 逐字节一致
- 后端 `go test ./...` EXIT=0（34 包）；iOS `BUILD SUCCEEDED`
- Prompt 槽位 74 个（Active 运行时 7 / Active 配置 27 / 学生 5 / 退役兼容 36），0 重复 id
- Brag 方向版本保存要求 brag+；评审导入走 `context`
- 未部署、未 push、未提交商店
