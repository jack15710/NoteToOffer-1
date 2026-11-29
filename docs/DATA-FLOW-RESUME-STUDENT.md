# 简历线 + 学生线 · 数据生产/消费流程图（v9.15.0，从代码整理）

> 依据：`config.WorkflowNodeCatalog`、`deepdig/*.go`、`student/*.go`、`v51_routes.go`、`asset_routes.go`。
> 与「工作流编排」现有图对比见文末。

## 1. 简历线（含前置方向挖掘）

```mermaid
flowchart TD
  A[简历原文/粗稿] --> B[S36A 探索探询题<br/>3 轮问方向]
  B --> C{用户回答}
  C --> D[S36B 方向卡 3-4 张]
  D --> E{都不合适?}
  E -- 是 --> F[S36D 深度重评 full×1]
  D --> G[S51 方向匹配 initial_match/resolve]
  F --> G
  G --> H[方向画像 S53/S38<br/>sample_writing 片段]
  H --> I[S11 深挖主产出]
  A --> I
  I --> I1[(fire1_json<br/>指纹/双分/五维方向卡/差距/简历A+B/押题/搜索词)]
  I1 --> I2[seats 五席<br/>persistS11Seats]
  I2 --> I3[(roundtable_opinions<br/>roundtable_events)]
  I1 --> J[S12 JD 解码]
  JD[JD 原文] --> J
  J --> J1[(fire2_json<br/>写X实际要Y/痛点卡/覆盖地图/押题/作战包/市场校准)]
  J1 --> K[S35 修改建议生成]
  I1 --> K
  K --> K1[(gap_items / review cards)]
  K1 --> L[用户编辑确认]
  L --> M[S36 落版重评分]
  M --> N[(resume_versions 快照)]
  N --> O[S27 1+1 简历生成]
  O --> P[(resume_drafts / interact)]
  N --> Q[S33 投递预演]
  JD --> Q
  Q --> Q1[(screening 报告)]
  N --> R[S31 轻量润色]
  N --> S[S32 方向重评]
  S --> S1[(direction_cards 权重)]
  N --> T[资产工坊 S13/S15/S16/S17/S18/S19/S20/S21/S26]
```

## 2. 简历线：每步输入/输出/槽位/消费方

| # | 步骤 | 输入 | 产出数据 | 槽位 | 调用点 | 消费方 |
|---|---|---|---|---|---|---|
| 1 | 方向探索探询 | 简历/粗稿、方向提示 | 3 轮探询题 | S36A | `v51_routes.go handleDiscoveryStart` | 方向探索页 |
| 2 | 方向卡 | 探询答案 | 3–4 张方向卡 | S36B | `handleDiscoveryDirections` | 方向探索页 |
| 3 | 深度重评 | “都不合适” + 历史 | 新方向卡 | S36D | `handleDiscoveryDeep` | 方向探索页 |
| 4 | 方向匹配 | 简历证据 + 方向 | 4 卡 reasons（逐字引用） | S51 | `student/directions.go` | 学生首页/方向页 |
| 5 | 方向画像 | 方向 + 简历 | 角色画像 + sample_writing | S53/S38 | `handleRoleProfile` | 方向详情 |
| 6 | 深挖主产出 | 简历、意向、JD（可选） | `fire1_json`：指纹/双分/五维卡/差距/简历A+B/押题/搜索词 | **S11** | `deepdig.run()` | fire1 落库 → 圆桌/报告 |
| 6.1 | 五席合并 | S11 的 seats | `roundtable_opinions` + `roundtable_events` | （S11 内） | `persistS11Seats` | 圆桌直播/纪要 |
| 7 | JD 解码 | JD + 指纹 | `fire2_json`：写X实际要Y/痛点/覆盖地图/押题/作战包/市场校准 | **S12** | `deepdig.run()` | 报告页/作战包 |
| 8 | 修改建议 | 原文+JD+段一+意见 | 意见卡（≤10） | **S35** | `review_stage.go` | 编辑确认页 |
| 9 | 落版重评分 | 编辑后全文 | 版本分快照 | S36 | `ConfirmReview()` | 版本列表 |
| 10 | 1+1 简历 | 确认后的素材 | `resume_drafts` | S27 | `interact.go runOnePlus1` | 简历编辑 |
| 11 | 投递预演 | 修订稿+JD+方向 | 要求清单/三向对照/parse_check | S33 | `screening.go` | 投递预演页 |
| 12 | 轻量润色 | 已编辑段落 | 逐段 diff | S31 | `roundtable.runPolish` | 纪要页 |
| 13 | 方向重评 | 新方向+冻结事实 | 权重 D1–D8/delta | S32 | `roundtable.runDirection` | 方向区 |
| 14 | 资产九槽 | 按槽位组装 vars | 资产 JSON | S13/S15/S16/S17/S18/S19/S20/S21/S26 | `POST /api/assets/run` | 资产工坊 |

## 3. 学生线（v9.15 逐行核对 internal/student/*.go + student_routes.go）

```mermaid
flowchart TD
  A[entry + options<br/>两卡/学校/专业/学位/届别] --> B[onboarding<br/>专业+毕业年必填]
  B --> C[(student_profiles / school_memberships / consent_records)]
  C --> D[GET /student/home<br/>Next Best Action + timeline]
  D --> E{有目标方向?}
  E -- 否 --> F[方向匹配 确定性<br/>4 卡 reasons 逐字]
  E -- 是 --> I[学期路径]
  F --> G[S51S 学生模式增强<br/>失败回退 S51]
  G --> H[resolve 确认/自填<br/>重匹配走额度]
  H --> I[GET /student/paths<br/>每学期 ≤3 action]
  I --> J[paths/plan 加入计划]
  D --> K[brags 随手记落库]
  K --> L[activity-advice<br/>S34S→S34V2→规则]
  D --> M{简历/记录?}
  M -- 简历 --> N[resume/education+activities<br/>教育在前]
  N --> O[课程建议 规则不覆盖]
  O --> P[S57 导出前结构化<br/>只搬运不改写]
  P --> Q[resume/export<br/>服务端记账 + 客户端渲染]
  M -- 记录 --> K
  Q --> R[Career Record / 分享卡]
```

| # | 步骤 | 输入字段 | 输出字段 | 槽位 | 调用点 |
|---|---|---|---|---|---|
| 1 | 入口/选项 | account、mode | `entry{mode,has_profile,cards[student|professional]}`、`options{schools[],majors[],degrees[],grad_terms[],consent_version,steps[]}` | — | `handleStudentEntry` / `handleStudentOptions` |
| 2 | onboarding | `school_id`、`cohort_id`、`major`、`degree`、`grad_term`、`grad_year`、`is_international`、`target_direction`、`consent_version`、`consent_aggregate` | `student_profiles(... visibility, account_mode=student)`、`school_memberships(active)`、`consent_records×2`、`student_events(student_onboarded)` | — | `student.Onboard` |
| 3 | 学生首页 | profile、readiness、streak、school_activities、checklist | `home{next_action{kind,title,body,cta,deep_link,rationale,checklist[]},timeline[],streak{},readiness{},plan,apply}` | — | `student.Home` |
| 4 | 有目标方向？ | `readiness.direction_selected`、`profile.target_direction` | 有 → 路径/简历；无 → 方向匹配 | — | `nextAction()` |
| 5 | 方向匹配 | profile(major/grad_year/is_international)、major_preset、cohort_baseline(sample≥10)、brag digest(≤8) | `cards[].title/match/reasons[]{quote,link,source}/typical_roles[]/cohort_note/major_note/reasons_source`、`ai_used` | — | `student.Directions` |
| 6 | S51S 方向增强 | `mode=student_initial_match`、`resume_text`、`user_direction`、`major`、`grad_year`、`is_international`、`major_preset`、`cohort_baseline` | `cards[]{title,match,reasons,typical_roles,cohort_note,major_note,evidence_gap[]}`、`cohort_baseline_note`、`major_preset_note`（合并 ≤4 卡；无 cohort 剔除「本校 X%」） | **S51S**（回退 S51） | `DirectionsWithLLM`（`?ai=1`） |
| 7 | 确认/自填方向 | `direction` | `matched`、`jd_ready`、`sub_paths[]`、`note`、`selected` | — | `student.Resolve`（重匹配 free 1/90 天） |
| 8 | 学期路径 | direction、profile(grad_year/grad_term/school)、major_preset、alumni_paths、school_activities | `milestones[]{year,semester,action,evidence,deadline,deadline_kind,kind,source,status}`、`courses[]`、`activities[]`、`note`、`source`、`sample_size`、`confidence` | — | `student.Path`（每学期 ≤3；deadline 只到学期窗口） |
| 9 | 加入我的计划 | direction、title、evidence、deadline、source_kind、source_ref | `student_plans(id,direction,title,evidence,deadline,status,source_kind,source_ref)` | — | `student.AddPlan` |
| 10 | 记录 brag | text、occurred_at、tags[]、`evidence{role,scale,action,result,number,artifact,tags[]}`、visibility | `work_events(transcript_text,student_tags_json,evidence_json,visibility)`、`brag{...has_evidence}`、`student_events(student_brag_created)` | — | `student.CreateBrag` |
| 11 | 活动教练 | activity、type、hours、direction、major、`mode=student_activity`、quota(FeatureAIActions) | `advice{verdict,reason,evidence_to_capture[],bullet_draft,alternative,source(llm|rule),disclaimer}` | **S34S**（回退 S34V2 → 规则） | `student.ActivityAdvice` |
| 12 | 简历/记录？ | readiness、apply.checklist | 简历 → 教育/活动；记录 → brag 时间线 | — | `nextAction()` |
| 13 | 学生简历 | profile、resume_history、education{school,degree,major,grad_date,location,gpa,major_gpa,relevant_coursework[],honors[]}、activities[]{organization,role,dates,impact} | `resume{resume_id,source,template_id,education{...},activities[],text_chars,gpa_displayed,gpa_advice,experience_free=true,note}`、`course_suggestion` | — | `student.Resume/SaveEducation/SaveActivities` |
| 14 | 课程建议 | major、target_direction、current_coursework、typical_courses、quota(FeatureCourseTips) | `suggestion{keep[]≤6,drop[],reason,range=4-8,default_count=6,requires_confirmation=true,source=major_preset}` → 确认后写 `education_details_json.relevant_coursework` | — | `SuggestCourses/ApplyCourses`（PUT 必须 confirm=true，≤8 门） |
| 15 | S57 导出前结构化 | `source_text`（简历全文）、`direction` | `ResumeContent{name,headline,contact,summary,skills,experience,projects,education,certifications,languages,custom_sections,course_suggestion}` | **S57** | `handleResumeStructure`（`POST /api/resume/structure`，iOS TemplatePicker/EducationEditor） |
| 16 | 导出 PDF/DOCX | format、tier、quota(FeatureExport) | `{allowed,format,quota}`、`student_events(student_resume_exported)` | — | `handleStudentResumeExport` + iOS 本地渲染 |
| 17 | Career Record / 分享卡 | profile、education、activities、brags、events、outcomes | `CareerRecord{...}`、JSON/Markdown/PDF、`share_card{slug}` | — | `student.Record/CreateShareCard` |

> 纠正 v9.13 的「S57 待核对」：S57 真实调用点是 `POST /api/resume/structure`
> （`v51_routes.go handleResumeStructure`），学生导出模板前由 iOS `TemplatePickerView` / `EducationEditorView`
> 调用；`internal/student` 自身不直接调 LLM（S51S/S34S 在 `student` 包内经 `llm.Manager` 调用）。
> 页面：`/admin/os/workflow?line=student` 共 17 个字段级节点；图 API 12 个合成节点（均带 in/out）。

## 4. 与「工作流编排」现有图的差异

| 项 | 现有配置图 | 实际代码数据流 |
|---|---|---|
| 形态 | 节点按顺序排一列 | 有分支（都不合适→S36D）、有并行（S31/S32/S33） |
| 前置挖掘 | **完全没有** | S36A→S36B→S36D→S51→S53/S38，在 S11 之前 |
| 学生线 | **没有** | S51/S34V2 + 代码合成路径 |
| 数据产物 | 只写“输出”文字 | 每步落库：fire1/fire2、roundtable、gap_items、resume_versions、direction_cards |
| 消费方 | 未标注 | 报告页/圆桌/编辑页/投递页/资产工坊 |

## 5. 建议的配置图改法（下一步）
1. 画布改为**泳道 + 数据产物节点**（DB 表作为菱形/圆柱）；
2. 补上 direction-discovery 子流程与学生线；
3. 节点卡显示 `slot / 输入 / 产出表 / 消费 API`；
4. 退役节点（S30/L30/L1）不画。
