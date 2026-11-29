# 程序逻辑流程图（代码结构 + 数据流动）

> 依据代码：`httpapi/*_routes.go` → `deepdig/*.go` / `student/*.go` / `roundtable/*.go` → `llm.Manager.CompleteJSON` → 表。
> 与「节点卡片图」不同：本图是**程序执行顺序 + 数据落库 + 谁读谁**。

## 1. 主线（简历深挖）执行流程

```mermaid
flowchart TD
  subgraph API[入口 API]
    A1[POST /api/dig/start]
    A2[POST /api/deepdig/:id/confirm]
    A3[GET /api/deepdig/:id]
  end
  A1 --> B[deepdig.Service.Start]
  B --> B1[(deep_digs: state=digging)]
  B --> C[goroutine Service.run]
  C --> D[LLM S11 深挖主产出]
  D --> D1{JSON 解析成功?}
  D1 -- 否 --> D2[REPAIR 二发]
  D1 -- 是 --> E[(fire1_json 落库)]
  E --> F[persistS11Seats<br/>seats→roundtable_opinions/events]
  E --> G[LLM S12 JD 解码]
  G --> G1[(fire2_json)]
  G1 --> H[buildReviewStage → LLM S35]
  H --> H1[(gap_items / 意见卡)]
  H1 --> I[state=reported]
  A3 --> J[GET 报告: 读 fire1/fire2/gap/roundtable]
  A2 --> K[ConfirmReview → LLM S36 重评分 → resume_versions]
```

## 2. 学生线执行流程（与主线共享数据，不共享入口）

```mermaid
flowchart TD
  S1[POST /api/student/onboarding] --> S2[(student_profiles)]
  S2 --> S3[GET /api/student/home]
  S3 --> S4[汇总: 方向/路径/brag/简历/投递]
  S5[POST /api/student/directions/resolve] --> S6[LLM S51 方向匹配] --> S7[(student_profiles.target_direction)]
  S8[POST /api/student/brags] --> S9[LLM S34V2 整理+教练] --> S10[(work_events)]
  S11[PUT /api/student/resume/education] --> S12[(resume_history)]
  S12 --> S13[SuggestCourses 规则模板]
  S14[POST /api/student/applications] --> S15[(student_applications)]
  S16[GET /api/student/paths] --> S17[代码合成学期节点 → student_plans]
```

## 3. 两条线的关系（关键）

| 数据 | 主线（career） | 学生线 | 是否共享 |
|---|---|---|---|
| 简历原文 | 深挖 S11 输入 | 教育/活动表单 | 否（不同表：`deep_digs.resume_text` vs `resume_history`） |
| 方向 | S51/S53/S36B | S51 | **共用槽位，prompt 相同** |
| 证据/brag | S11 的 achievements | S34V2 整理 | 否（不同入口/不同 prompt） |
| 圆桌意见 | S11 seats | 无 | 否 |
| 学期路径 | 无 | 代码合成 | 否 |

**结论**：学生线与主线**共享“方向匹配（S51）”**，其余都是独立实现；不存在“两套内容互相覆盖”。学生线没有专门的深挖/S12/S35 流程。

## 4. 学生线 prompt 现状（如实说）

- 学生方向：直接复用 **S51**（主线方向匹配的 prompt），没有学生专属精调；
- 学生 brag：复用 **S34V2**（主线“随记整理+教练”），仅在 `student/brags.go` 传不同 vars；
- 学生简历/路径/课程：**不调 LLM**（规则模板/代码合成）；
- `S57/S58/S59` 注册但 `internal/student` 未调用（状态：待核对/未接线）。

## 5. 合并请求的风险（你提到的点）

若把学生线与主线**合并成一次 LLM 请求**（省 token/延迟）：
- 必须在该 prompt 内做**分流讨论**（先判定 mode=career|student，再分别给字段），否则字段会互相污染；
- 输出 JSON 需要 `mode` 字段 + 两套 schema 分支，解析端按 mode 取；
- 现有代码是**分开发请求**（S51 独立），合并属于新设计，不是现状。

## 6. 程序调用树（文本）

```
POST /api/dig/start
└─ deepdig.Start → go run()
   ├─ llm.CompleteJSON(S11)
   ├─ persistS11Seats → roundtable_opinions/events
   ├─ llm.CompleteJSON(S12)
   ├─ buildReviewStage → llm.CompleteJSON(S35)
   └─ UPDATE deep_digs state=reported

POST /api/student/brags
└─ student.CreateBrag → llm.CompleteJSON(S34V2) → work_events

POST /api/student/directions/resolve
└─ student.Resolve → llm.CompleteJSON(S51) → student_profiles
```
