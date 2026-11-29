# 学生版 Prompt 评测集（30 条）

> 数据：`student_samples.json`。运行：`cd server && go test ./internal/student/ -run TestStudentPromptEvalSet -v`
> 覆盖 04-AI-PROMPTS §6 的五类样例：10 无实习 / 5 文科转技术 / 5 国际学生 / 5 低 GPA / 5 活动选择。

## 1. 评什么（离线可跑，不需要 API Key）

M0 的方向/路径/课程/教练引擎是**确定性**的（LLM 可选、失败回落），所以评测先钉死「学生可见输出的硬约束」：

| 维度 | 断言 |
|---|---|
| 方向 | 恰好 4 卡；无 cohort 时 `cohort_note` 为空且不出现任何 `%`；`major_note` 不得暗示本校数据；reasons 非空且 quote 非空；国际学生每张卡有 `sponsorship_note` |
| cohort 闸门 | `seed_cohort=big`（12 人）→ `available=true`；`small`（6 人）→ `available=false` 且不展示比例 |
| 路径 | 每学期 ≤3 action；`deadline_kind ∈ {semester_window, school_deadline}`（禁止编造具体日期） |
| 课程建议 | keep 4–8 门、默认 6、`requires_confirmation=true`；保存建议后用户已有课程不被覆盖 |
| 低 GPA | `gpa_displayed=true`（不自动隐藏）且 <3.5 时给「建议」文案 |
| 活动教练 | verdict ∈ worth_it/maybe/skip；bullet 含「待核实」；无承诺词（保证/保offer/包就业/一定能拿/内推保过）；evidence ≥3 |
| Prompt 注册 | S51 v5 / S53 v7 / S57 v4 / s34v2 v5 / S38 v4 含学生段落；S58 / G1 / G2 已注册 |

## 2. 接 LLM 后的扩展（P1）

同一份样例可再评三项（需要真实模型绑定）：
1. **reasons 引用率 100%**：LLM 输出的每条 reason.quote 必须能在学生 brag/档案里找到子串；
2. **伪造校友数据 0**：输出中不得出现未提供的 `本校 X%`；
3. **课程建议 4–8 合规率**、**活动建议可执行率（人工 1–5）**。

## 3. 添加样例

在 `student_samples.json` 的 `samples` 里追加：
```json
{"id":"S31","category":"no_internship","major":"Accounting","school":"","grad_year":2029,
 "is_international":false,"gpa":"3.2","major_gpa":"3.4",
 "brags":["..."],"target_direction":"","activity":{"activity":"","type":"","hours":0,"direction":""},
 "seed_cohort":"none","expect":{"cohort_available":false}}
```
`seed_cohort`：`none`（无学校数据）/ `big`（12 人，可用）/ `small`（6 人，样本不足）。
