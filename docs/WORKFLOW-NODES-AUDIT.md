# 工作流编排节点逐一核对（v9.15.0）

共 39 个节点；退役不展示：S30/L30/L1（代码保留）。页面可见 **38** 个（v9.14 把 S38 从退役名单移出——
它是面试线「终场终评」的真实调用点，旧目录误标为「方向画像」）。

| # | 节点ID | 名称 | 槽位 | 槽位状态 | 页面展示 |
|---|---|---|---|---|---|
| 1 | `s11` | 深挖主产出 | S11 | active | ✅ 展示 |
| 2 | `s12` | JD 解码 | S12 | active | ✅ 展示 |
| 3 | `s30` | 圆桌评审 | S30 | retired | ❌ 隐藏 |
| 4 | `s31` | 轻量润色 | S31 | active | ✅ 展示 |
| 5 | `s32` | 方向重评 | S32 | active | ✅ 展示 |
| 6 | `s33` | 投递预演 | S33 | active | ✅ 展示 |
| 7 | `s35` | 修改建议生成 | S35 | active | ✅ 展示 |
| 8 | `s36a` | 探索探询题 | S36A | active | ✅ 展示 |
| 9 | `s36b` | 方向卡 | S36B | active | ✅ 展示 |
| 10 | `s36d` | 深度重评 | S36D | active | ✅ 展示 |
| 11 | `s51` | 方向匹配 | S51 | active | ✅ 展示 |
| 12 | `s53` | 方向画像 v5.2 | S53 | active | ✅ 展示 |
| 13 | `s38` | 终场终评（v9.14 纠正：原误标「方向画像」） | S38 | active | ✅ 展示 |
| 14 | `s39` | 触发式盘点 | S39 | active | ✅ 展示 |
| 15 | `s40` | brag 深度分析 | S40 | active | ✅ 展示 |
| 16 | `s57` | 简历结构化 | S57 | active | ✅ 展示 |
| 17 | `s54` | 周度盘点 | S54 | active | ✅ 展示 |
| 18 | `s55` | 深度分析 | S55 | active | ✅ 展示 |
| 19 | `s34v2` | 整理+教练 | S34V2 | active | ✅ 展示 |
| 20 | `s41` | Ava 教练卡 | S41 | active | ✅ 展示 |
| 21 | `s36` | 落版重评分 | S36 | active | ✅ 展示 |
| 22 | `s34` | 随手记整理 | S34 | active | ✅ 展示 |
| 23 | `s27` | 1+1 简历生成 | S27 | active | ✅ 展示 |
| 24 | `s23` | 追问引擎 | S23 | active | ✅ 展示 |
| 25 | `s14` | 建场出题 | S14 | active | ✅ 展示 |
| 26 | `iv_tts` | 出题语音 |  | active | ✅ 展示 |
| 27 | `iv_asr` | 作答转写 |  | active | ✅ 展示 |
| 28 | `s22` | 分轮评估 | S22 | active | ✅ 展示 |
| 29 | `s25` | 行业日更 | S25 | active | ✅ 展示 |
| 30 | `repair` | JSON 修复 | REPAIR | active | ✅ 展示 |
| 31 | `s13` | 简历结构化 | S13 | active | ✅ 展示 |
| 32 | `s15` | 简历编辑 | S15 | active | ✅ 展示 |
| 33 | `s16` | 简历诊断 | S16 | active | ✅ 展示 |
| 34 | `s17` | 押题二十 | S17 | active | ✅ 展示 |
| 35 | `s18` | JD 关键词 | S18 | active | ✅ 展示 |
| 36 | `s19` | 速记卡 | S19 | active | ✅ 展示 |
| 37 | `s20` | 英文简历 | S20 | active | ✅ 展示 |
| 38 | `s21` | 打招呼 | S21 | active | ✅ 展示 |
| 39 | `s26` | 投递去向 | S26 | active | ✅ 展示 |

## 退役处理
- `S30`：S11 v3 已合并五席（seats），新单不调用；代码兼容旧单。
- `L30`/`L1`：历史遗留别名，不在当前 catalog 中，加入页面黑名单防止旧数据带出。
- catalog 服务端过滤：`activeNodeCatalog()`，并清理指向退役节点的 `Next`。

## v9.14 面试线核对结论（P0-1）
- `s38` **不是**方向画像：`config/prompts/s38.json` 实文是「终场终评官」，变量 transcript/resume_text/intent/seat/…，
  唯一调用点 `interview/report_v50.go InterviewReportV50()`（GET /api/interview/report/{id} 首读一次）。
  方向画像由 `s53` 承担（`v51_routes.go handleRoleProfile`）。v9.7.0 的「S38 彻底移除」只对画像角色成立。
- `s36b` 的 `next` 由 `s38` 纠正为 `s51`（方向卡 → 方向匹配；运行时不再调用 S38 画像）。
- `s22` 的 `next` 由 `s14` 纠正为 `s23`/`iv_tts`（评估后：追问或下一题播报；S14 只在建场出题一次）。
- 面试线流程图节点 6 → 23（字段级 in/out/调用/槽位），详见 `docs/DATA-FLOW-INTERVIEW.md`。
- 图 API (`/api/admin/workflow/graph`) 现包含 `s38` 及其字段级 overlay。

## v9.15 学生线核对结论（P1）
- 目录层仍是 39 条（38 可见）——学生线是**合成节点**（代码里没有 catalog 条目），不占目录；
  `flowFor("student")` 17 节点、图 API `studentGraphNodes` 12 节点，节点清单单一数据源。
- 学生线 LLM 槽位：**S51S**（方向增强，回退 S51）、**S34S**（活动教练，回退 S34V2 → 规则）、
  **S57**（简历结构化，`POST /api/resume/structure`）。S51S/S34S 只存在于 `config/prompts`，不在目录；
  页面绑定/「当前生效」按槽位键工作，不要用 `NodeDescByID("s51s")` 查。
- S57 的调用方是 iOS 导出前结构化（TemplatePickerView / EducationEditorView），不是 `internal/student` 直调。
