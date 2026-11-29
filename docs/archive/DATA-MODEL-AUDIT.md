# 底层数据模型审核（v5.0.4）

用户口径：**一份简历 = 一个方向职位；所有数据流转以简历版本 id 为核心**。审核结论如下。

## 1. 中心实体
`resume_history`（id = `ver_...`）是简历版本唯一中心：
- `account_id` / `dig_id` / `source`（original | resume_1 | resume_2 | review_edit | integration | ondemand）/ `parent_id` / `full_text` / `text_hash` / `scores` / `score_card` / `generation` / `direction_id` / `origin` / `origin_meta` / `template_*`。
- 新增 `position`（v5.0.4）：**创建时的方向岗位快照**（方向改名不影响历史版本）。`direction_id` 保留关联键。
- 版本由 `deep_digs`（简历原文/评分/圆桌）派生，但下游（1+1、评审、面试）必须引用 `ver_...`，不再只引用 dig。

## 2. 发现并修复的问题
1. **方向字段实际从未写入**：`interview.resumeDirectionByID` 查 `direction_cards WHERE dig_id=?`，但表实际列名是 `deep_dig_id` → SQL 恒失败、方向恒空，面试只能依赖用户手填岗位（正是用户看到的「自己填写容易错」）。
   已改为 `deep_dig_id`，并按 `resume_history.position → directions.title → direction_cards` 优先级取。
2. **面试岗位可被客户端任意覆盖**：`Create` 先校验 `req.Position` 非空并原样落库。
   已改为：完整面试必须带简历；**岗位强制来自所选简历的 position**（客户端传值被服务端覆盖）；快面（无简历豁免）是唯一允许手填的模式。
3. **面试未精确落版本 id**：`interview_sessions` 已有 `resume_id/resume_version_id`，但客户端只传 `resume_id`、`resume_version_id` 为空。
   已改为客户端同时传两者，服务端空时回填为 `resume_id`；本次实测落库 `resume_id = resume_version_id = ver_...`。
4. **`resume_history.position` 无值**：新增迁移 #31；写入路径全部补 position：
   - `writeOriginalHistory`：S11 首方向；
   - 1+1 `resume_1/2`：继承该 dig 的 position；
   - `review_edit`：stage1 主方向；
   - `integration`：源版本 position；
   - ondemand：directions.title。
   旧行惰性回填：`GET /api/resume/history` 时从 `directions.title` / `direction_cards(deep_dig_id)` 推导并 UPDATE。
5. **S35 跨模块幻觉**：模型在意见卡里写「峰值另见随记」，但 S35 输入根本没有随手记数据（随手记为空）。
   已加提示词红线 + 服务端过滤：`revised/reason/context/section_title` 命中「随手记/随记/笔记/备忘录/记录本」即丢弃；存量报告读取时同样过滤；全部丢弃则 stage2_status=failed。

## 3. 表关系（收口后）
```
accounts
  └─ deep_digs (原始简历 + 评分 + 圆桌)
       ├─ resume_history (ver_ 版本中心；position 快照)
       │    ├─ review_reports.resume_version_id（确认落版后回填）
       │    ├─ interview_sessions.resume_id = resume_version_id
       │    ├─ integration_runs.resume_version_id
       │    └─ directions.latest_history_id
       ├─ direction_cards (deep_dig_id；首卡=主方向)
       └─ roundtable_opinions / roundtable_events
```

## 4. 仍保留的合理例外
- `direction_cards` 锚 `deep_dig_id`（不是版本 id）：它是「这次深挖给出的候选方向」，版本通过 position 快照引用，符合快照语义。
- `interview_plans` 只有公司/岗位/JD/时间，不绑简历：它是「备考计划」，开面时才选简历；不构成数据流断裂。
- `daily_questions` 锚 `dig_id/gap_id`：摸题来自深挖差距，不直接消费简历版本。
- `resume_versions`（A/B 旧表）为历史兼容保留，新链路已用 `resume_history`。

## 5. 接口变化
- `GET /api/resume/history`：每行新增 `position`、`direction_id`。
- `POST /api/interview/sessions`：`resume_version_id` 与 `resume_id` 同时落库；`position` 服务端以简历为准覆盖。
- `GET /api/review/report/{id}`：stage2 卡片读取时过滤跨模块引用。
