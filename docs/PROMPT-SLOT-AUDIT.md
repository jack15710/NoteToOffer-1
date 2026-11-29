# 主流程 Prompt 槽位审计（v9.5.4）

## 结论（来自代码 + COLD-START 文档核对）
| 槽位 | 状态 | 说明 |
|---|---|---|
| S11 | v3 在役 | deepdig.run() 单次调用，输出评分卡/segments/directions/**seats（五席合并）**；代码引用 18 次 |
| **S30** | **退役** | v5.x 起 S11 合并五席，新单不再调用 S30；仅旧单无 seats 时兼容。已标记 `status=retired` |
| S58 / S59 | 在役 | 学生学期路径 / Career Record 文案；通过动态槽位名调用，静态 grep 统计为 0 属误报 |
| REPAIR | 在役 | 解析闸修复模式，按 `repair` 名调用，非 S/G 编号 |
| L1 | 不存在 | 由 `l1.json` 文件名误产生 |

## 审计方法
- 注册槽位：`server/config/prompts/*.json`（47 个，含 G1/G2）
- 代码引用：`server/**/*.go` 中字符串字面量 `"S51"`/`"G1"` 等
- 文档交叉核对：`COLD-START/02-ARCHITECTURE.md`（S30 明确写“退役”）、`07-PROMPT-REGISTRY.md`

## 已执行的变更
1. `s30.json` → `status: retired` + 退役原因（双目录同步：`server/config/prompts`、`onekey/config/prompts`）；
2. 配置平台（`/admin/legacy`）加载时会显示 S30 为 retired，不再作为可配槽位；
3. 代码保留 S30 兼容分支（旧单无 seats 时使用），不做物理删除，避免历史单无法回放。

## 仍需产品确认（唯一未决）
S11 v3 的 `seats` 结构若再变更，需要同步更新 `roundtable` 的解析与座位渲染；当前代码与 S11 v3 对齐。
