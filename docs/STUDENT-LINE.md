# 学生线（独立后端模块 + 独立槽位）

## 结构
- 模块：`server/internal/student`（独立于 deepdig/roundtable，共用 DB/账号/模型库）
- 槽位：`S51S`（方向匹配·学生版）、`S34S`（随记整理·学生版）
- 回退：S51S 失败 → S51；S34S 失败 → S34V2（保证旧配置可用）
- prompt：`config/prompts/s51s.json`、`s34s.json`（学生语境追加，不污染主线）

## 调用链
```
POST /api/student/onboarding → student.Onboard → student_profiles
GET  /api/student/home       → 汇总方向/路径/brag/简历/投递
POST /api/student/directions/resolve → LLM S51S → student_profiles.target_direction
POST /api/student/brags      → LLM S34S → work_events.organized_json
GET  /api/student/paths      → 代码合成学期节点 → student_plans
PUT  /api/student/resume/education → resume_history（课程建议规则模板）
```

## 备注
- `s38.json` 曾被误判退役并归档；**v9.14 核对**：它是面试线「终场终评」prompt，`interview/report_v50.go` 在报告首读时真实调用（不是「无直接调用」）。student 评测集另需其 student 段落。
- 评测：`go test ./internal/student/` 通过（30 条评测集 + prompt 段检查）。

## v9.15 更新：字段级数据流
- `/admin/os/workflow?line=student` 已从 6 个概括节点扩到 **17 个字段级节点**（in/out/call/slot，判断带 Yes/No）。
- 覆盖真实链路：entry/options → onboarding → home（Next Best Action）→ 方向匹配（确定性）→ **S51S** 增强
  （回退 S51）→ resolve → 学期路径（每学期 ≤3）→ 加入计划 → brag 落库 → **活动教练 S34S**
  （回退 S34V2 → 规则）→ 学生简历（教育在前）→ 课程建议（规则，不覆盖）→ **S57 导出前结构化** →
  导出 → Career Record/分享卡。
- 图 API 学生合成节点 5 → 12（全部字段级 overlay）。逐字段表见 `docs/DATA-FLOW-RESUME-STUDENT.md` §3。
- 明确纠正：S57 不是「待核对」——`POST /api/resume/structure` 真实调用，学生导出前由 iOS 触发。
