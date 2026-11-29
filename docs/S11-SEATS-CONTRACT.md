# S11 v3 · seats → 圆桌（S30 退役）契约测试

测试：`server/internal/deepdig/seats_test.go::TestPersistS11SeatsContract`（`go test ./internal/deepdig/ -run TestPersistS11SeatsContract`）

## 输入（S11 v3 输出）
- `seats[]`：5 个席位（HR/业务/技术/同行/潜力），每席 `verdict` + `points[]`（kind=strength|weakness）
- `verdict_line`：level + reason
- `merged_questions[]`：question/roles/anchor/priority/standard_ref

## 断言（全部通过）
| 项 | 期望 | 实际 |
|---|---|---|
| 圆桌意见 | 10 条（5 strength→pro，5 weakness→con） | ✅ |
| 座位数 | 5 个不同 role | ✅ |
| 直播事件 | 11 条（10 reveal + 1 verdict） | ✅ |
| verdict payload | 含 `kind=verdict` / `headline` / `closing` | ✅ |
| S30 标记 | `deep_digs.s30_json = {"seats":true}` | ✅ |
| 幂等 | 重复落库仍 10 条 | ✅ |

## 说明
- S30 已退役（`server/config/prompts/s30.json` status=retired），新单只走 seats；
- 旧单无 seats 时保留 S30 兼容分支（历史回放）；
- 前端圆桌渲染读取 `roundtable_opinions` + `roundtable_events`，字段与上述一致。
