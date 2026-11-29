// workflow_graph.go — 工作流数据流图（字段级）：可折叠节点 + 提示词全文 + 调用位置。
package httpapi

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/resume"
)

type nodeDetail struct {
	FieldsIn  []string `json:"fields_in"`
	FieldsOut []string `json:"fields_out"`
	Consumes  []string `json:"consumes"` // 上游节点:字段
	Call      string   `json:"call"`
	Artifacts []string `json:"artifacts"`
	Model     string   `json:"model"`
	Summary   string   `json:"summary"`
}

var nodeOverlay = map[string]nodeDetail{
	"s36a": {[]string{"简历粗稿/方向提示"}, []string{"3 轮探询题"}, nil, "v51_routes.go handleDiscoveryStart", nil, "flash", "先问清方向，再谈匹配"},
	"s36b": {[]string{"探询答案"}, []string{"3–4 张方向卡"}, []string{"s36a:探询题"}, "v51_routes.go handleDiscoveryDirections", []string{"direction_cards"}, "flash", "把回答变成可选方向"},
	"s36d": {[]string{"都不合适的反馈"}, []string{"新方向卡"}, []string{"s36b:方向卡"}, "v51_routes.go handleDiscoveryDeep", nil, "full", "用户说都不合适时深度重评"},
	"s51":  {[]string{"简历证据/方向"}, []string{"4 张卡 reasons（逐字引用）"}, []string{"s11:简历指纹（可选）"}, "student/directions.go · v51_routes.go handleDiscoveryMatch", nil, "flash", "方向匹配（initial_match / resolve）"},
	"s53":  {[]string{"方向名 + 简历"}, []string{"角色画像 + sample_writing"}, []string{"s51:方向"}, "v51_routes.go handleRoleProfile", nil, "flash", "方向画像"},
	"s11":  {[]string{"简历原文/意向/JD"}, []string{"fire1_json：指纹/双分/五维方向卡/差距/简历A+B/押题/搜索词 + seats 五席"}, []string{"s51:方向", "s53:画像"}, "deepdig/deepdig.go · Service.run()", []string{"deep_digs.fire1_json", "roundtable_opinions", "roundtable_events"}, "full", "深挖主产出"},
	"s12":  {[]string{"JD 原文 + s11 指纹"}, []string{"fire2_json：写X实际要Y/痛点卡/覆盖地图/押题/作战包/市场校准"}, []string{"s11:简历指纹"}, "deepdig/deepdig.go · Service.run()", []string{"deep_digs.fire2_json"}, "full", "JD 解码"},
	"s35":  {[]string{"原文/JD/段一摘要/意见"}, []string{"意见卡（≤10：原句/改写/严重度/指标来源）"}, []string{"s12:意见", "s11:段一摘要"}, "deepdig/review_stage.go", []string{"gap_items"}, "flash", "修改建议"},
	"s36":  {[]string{"编辑后全文"}, []string{"版本分快照（不占名额）"}, []string{"s35:改写句"}, "deepdig/review_confirm.go", []string{"resume_versions"}, "flash", "落版重评分"},
	"s27":  {[]string{"确认后的素材"}, []string{"resume_drafts（1+1 版本）"}, []string{"s11:八段素材", "s35:意见卡"}, "deepdig/interact.go", []string{"resume_drafts"}, "full", "1+1 简历生成"},
	"s33":  {[]string{"修订稿 + JD + 方向"}, []string{"要求清单/三向对照/parse_check"}, []string{"s12:JD 要求"}, "deepdig/screening.go", []string{"screening 报告"}, "flash", "投递预演"},
	"s31":  {[]string{"已编辑段落"}, []string{"逐段 diff"}, nil, "roundtable/service.go", nil, "flash", "轻量润色"},
	"s32":  {[]string{"新方向 + 冻结事实"}, []string{"权重 D1–D8 / delta"}, nil, "roundtable/service.go", []string{"direction_cards"}, "full", "方向重评"},
	// —— 面试线（v9.14 逐行核对 internal/interview/*.go + interview_routes.go）——
	"s14": {[]string{"resume_text", "jd_text", "session_type", "question_count", "scene_tip", "seat/seat_name/seat_charter", "tier/intent/company"},
		[]string{"questions[].q_id", "question", "dimension", "followup_directions[]", "expected_signals", "difficulty"}, nil,
		"interview/interview.go · prepareQuestions() → CompleteJSON(\"S14\")", nil, "flash", "题库/主张池缺口补题（建场备课）"},
	"iv_tts": {[]string{"question 文本", "voice（interviewer.TTSVoice）", "rate（persona.TTSRate）"},
		[]string{"audio.key", "audio.dur", "audio.wav/.vis/.tl 三件套"}, nil,
		"interview/tts.go · synthesizeTTS()", []string{"data/tts/{key}.wav", "data/tts/{key}.wav.vis", "data/tts/{key}.wav.tl"}, "tts/云端或端侧", "题目播报（缓存键 sha256(text|voice|rate)）"},
	"iv_asr": {[]string{"audio（WAV/MP4）", "mime", "text（端侧兜底）"},
		[]string{"text（云端转录权威文本）"}, nil,
		"interview/interview.go · AnswerWithAudio() → TranscribeAudio()", nil, "asr/云端或端侧", "作答转写（失败 ASR_FAIL，不静默吞）"},
	"s22": {[]string{"qa_pairs", "batch_size", "persona_directive", "direction", "seat", "resume_snapshot", "jd_snapshot", "scene_eval_tip"},
		[]string{"items[].qid", "score(0-10)", "comment", "tier", "evidence_quote", "why_not_next", "weakest_qid", "followup", "followup_question"}, []string{"s14:question", "iv_asr:text"},
		"interview/interview.go · evalBatch()", []string{"interview_turns"}, "flash", "分轮评估（evidence_quote 逐字硬闸）"},
	"s23": {[]string{"role_script", "question", "answer", "seat_name"},
		[]string{"action", "followup（≤40 字）", "industry_check"}, []string{"s22:weakest_qid", "s22:followup_question"},
		"interview/interview.go · Answer() 追问分支", []string{"interview_turns(kind=followup)"}, "flash", "追问句生成（失败回退 S22 建议）"},
	// —— 学生线（v9.15：逐行核对 internal/student/*.go + student_routes.go；S51S/S34S/S57 JSON 契约）——
	"student_onboard": {[]string{"school_id", "cohort_id", "major", "degree", "grad_term", "grad_year", "is_international", "target_direction", "consent_version", "consent_aggregate"},
		[]string{"student_profiles(major/degree/grad_term/grad_year/is_international/target_direction/visibility/account_mode=student)", "school_memberships(active)", "consent_records×2(school_console_aggregate/ai_processing)", "student_events(student_onboarded)"}, nil,
		"student/student.go · Service.Onboard()（POST /api/student/onboarding）", []string{"student_profiles", "school_memberships", "consent_records"}, "—", "学生档案（幂等 upsert；专业+毕业年为必填）"},
	"student_home": {[]string{"profile(major/grad_year/target_direction)", "readiness(direction/brag/resume/interview)", "streak", "school_activities", "checklist"},
		[]string{"home.next_action{kind,title,body,cta,deep_link,rationale,checklist[]}", "timeline[]{id,title,window,start,end,kind,detail,status,deadline,source}", "streak{days,this_week,last_captured_at}", "readiness{direction_selected,brag_count,resume_complete,interview_count}", "school_activities[]", "plan", "apply"}, nil,
		"student/home.go · Service.Home()（GET /api/student/home）", nil, "—", "唯一主 CTA：无方向先找方向，有方向才推路径/简历"},
	"student_directions": {[]string{"profile(major/grad_year/is_international)", "major_preset", "cohort_baseline(sample≥10 才显示比例)", "brag digest(≤8 条)"},
		[]string{"cards[].title", "match", "reasons[]{quote,link,source}", "typical_roles[]", "cohort_note", "major_note", "reasons_source", "ai_used"}, nil,
		"student/directions.go · Service.Directions()（GET /api/student/directions）", []string{"direction_cards(学生)"}, "flash", "确定性方向卡；无 cohort 时任何「本校 X%」都被剔除"},
	"student_activity": {[]string{"activity", "type", "hours", "direction", "major", "mode=student_activity", "quota(FeatureAIActions)"},
		[]string{"advice{verdict,reason,evidence_to_capture[],bullet_draft,alternative,source(llm|rule),disclaimer}"}, nil,
		"student/brags.go · Service.ActivityAdvice()（S34S→S34V2→ruleAdvice）", []string{"student_events(student_activity_advice)"}, "flash", "活动教练：数字必须来自学生自己；未接模型走规则版"},
	"student_brag": {[]string{"text", "occurred_at", "tags[]", "evidence{role,scale,action,result,number,artifact,tags[]}", "visibility(private|resume_ok)"},
		[]string{"work_events(transcript_text,student_tags_json,evidence_json,visibility)", "brag{id,text,occurred_at,captured_at,tags[],evidence,has_evidence,status}"}, nil,
		"student/brags.go · Service.CreateBrag()（POST /api/student/brags）", []string{"work_events"}, "—", "10 秒可存；学校 Console 永远拿不到原文"},
	"student_path": {[]string{"direction", "profile(grad_year/grad_term/school)", "major_preset", "alumni_paths(school+major+direction)", "school_activities"},
		[]string{"milestones[]{id,year,semester,action,evidence,deadline,deadline_kind,kind,source,status}", "courses[]", "activities[]", "note", "source", "sample_size", "confidence"}, nil,
		"student/paths.go · Service.Path()（GET /api/student/paths）", []string{"alumni_paths"}, "代码合成", "每学期 ≤3 个 action；deadline 只到学期窗口，不编具体日期"},
	"student_plan": {[]string{"direction", "title", "evidence", "deadline", "source_kind", "source_ref"},
		[]string{"student_plans(id,direction,title,evidence,deadline,status,source_kind,source_ref)"}, []string{"student_path:milestones"},
		"student/paths.go · Service.AddPlan()（POST /api/student/paths/plan）", []string{"student_plans"}, "—", "「加入我的计划」出口"},
	"student_resume": {[]string{"profile(school/major/degree/grad_term)", "resume_history(education_details_json,student_activities_json)"},
		[]string{"resume{resume_id,source,template_id,education{school,degree,major,grad_date,location,gpa,major_gpa,relevant_coursework[],honors[]},activities[]{organization,role,dates,impact},text_chars,gpa_displayed,gpa_advice,experience_free,note}", "course_suggestion"}, nil,
		"student/resume.go · Service.Resume()/SaveEducation()（GET/PUT /api/student/resume*）", []string{"resume_history"}, "规则", "教育在前；无实习经历也合法（experience_free=true）"},
	"student_course": {[]string{"major", "target_direction", "current_relevant_coursework", "typical_courses(preset)", "quota(FeatureCourseTips)"},
		[]string{"suggestion{keep[] 4-8（默认 6，最多 8）,drop[],reason,range=4-8,default_count=6,requires_confirmation=true,source=major_preset}"}, []string{"student_resume:education"},
		"student/resume.go · Service.SuggestCourses()/ApplyCourses()", nil, "规则", "只建议不覆盖；PUT 必须 confirm=true，最多 8 门"},
	"student_structure": {[]string{"source_text(简历全文)", "direction"},
		[]string{"ResumeContent{name,headline,contact,summary,skills,experience,projects,education,certifications,languages,custom_sections,course_suggestion}"}, []string{"student_resume:resume"},
		"v51_routes.go · handleResumeStructure()（POST /api/resume/structure）", nil, "flash", "只搬运不改写；导出前给 20 套 ATS 模板排版的燃料"},
	"student_export": {[]string{"format(pdf|docx)", "tier/entitlement", "quota(FeatureExport)"},
		[]string{"{allowed,format,quota}", "data/student_events(student_resume_exported)"}, []string{"student_structure:ResumeContent"},
		"student_routes.go · handleStudentResumeExport() + iOS 本地渲染", []string{"student_events"}, "客户端", "服务端只校验额度与记账；PDF/DOCX 客户端渲染"},
	"student_record": {[]string{"profile", "education", "activities", "brags", "events", "outcomes"},
		[]string{"CareerRecord{profile,education,activities,brags,events,outcomes,schema_version,exported_at}", "JSON/Markdown/PDF", "share_card{slug}"}, nil,
		"student/record.go · Service.Record()/CreateShareCard()（GET /api/student/record*）", []string{"share_cards"}, "—", "你的记录你可以带走；删除只留匿名计数"},
	"student_mode": {[]string{"mode(student|professional)", "existing profile"},
		[]string{"accounts.account_mode", "entry{needsOnboarding,cards[]}"}, nil,
		"student_routes.go · handleStudentMode()（POST /api/student/mode）", []string{"accounts"}, "—", "学生/职场互切；未建档直接拉起 onboarding"},
	"student_verify": {[]string{"school_email", "code", "school_id"},
		[]string{"verification{status,verified_at,school_id}"}, nil,
		"student_routes.go · handleVerificationStart/Confirm（/api/student/verification*）", []string{"student_verifications"}, "—", "学校邮箱验证；学校只拿聚合，不拿随记原文"},
	"student_entitlement": {[]string{"sku", "tier", "free quota"},
		[]string{"entitlements{tier,active,quotas}", "free quota 命中/升级 CTA"}, nil,
		"student_routes.go · handleStudentEntitlements() + commerce", []string{"entitlements"}, "—", "Free 额度与校园卡/季卡；价格只在产品页改"},
	"student_interview": {[]string{"resume/direction", "scene", "seat", "tier=student", "session_type"},
		[]string{"session{id,status,questions[]}", "report{score,verdict,question_notes[],diagnosis[],nace_scores,student_next_actions}"}, []string{"student_structure:ResumeContent"},
		"interview_routes.go · handleInterview* + report_v50.go InterviewReportV50", []string{"interview_sessions", "interview_reports"}, "full", "只评本场说了什么；学生档给 2-3 个下一步"},
	"student_apply": {[]string{"company", "role", "jd", "status", "applied_at"},
		[]string{"applications[]{id,company,role,status,live_url}"}, nil,
		"student_routes.go · handleApplications/Create/Patch", []string{"applications"}, "—", "只记录不代投；不登录第三方、不自动投递"},
	"student_offer": {[]string{"offer_date", "comp", "notes"},
		[]string{"application{status=offer,offer{date,comp}}"}, nil,
		"student_routes.go · handleApplicationPatch（PATCH /api/student/applications/{id}）", []string{"applications"}, "—", "offer 回填；不承诺结果"},
	"student_referral": {[]string{"record snapshot", "invite code"},
		[]string{"share_card{slug}", "referral{code,invited,redeemed}"}, nil,
		"student_routes.go · handleStudentShareCard/Referral", []string{"share_cards", "student_referrals"}, "—", "匿名分享卡 + 邀请码；不含随记原文"},
	"s38": {[]string{"transcript", "resume_text", "position/intent", "seat/seat_name/seat_charter", "tier", "session_type"},
		[]string{"score(0-100)", "verdict", "question_notes[]", "diagnosis[]（issue/severity/interview_evidence/fix_hint/card_ready）", "学生档 nace_scores/student_next_actions"}, nil,
		"interview/report_v50.go · InterviewReportV50()", []string{"interview_reports.rounds_json", "interview_reports.diagnosis_json"}, "full", "终场终评（报告首读一次）"},
}

func (s *Server) routesWorkflowGraph() {
	s.mux.HandleFunc("GET /api/admin/workflow/graph", s.requireAdmin(s.handleWorkflowGraphAPI))
	s.mux.HandleFunc("GET /admin/os/workflow/stream", s.handleWorkflowStream)
}

func (s *Server) rawGraphNodes() []map[string]any {
	out := []map[string]any{}
	for _, nd := range activeNodeCatalog() {
		nj := nodeJSON(nd.ID, nd.Slot, nd.Name, nd.Lane, nd.Stage, nodeDetail{}, "")
		nj["next"] = nd.Next
		out = append(out, nj)
	}
	for _, st := range studentGraphNodes {
		out = append(out, nodeJSON(st.ID, st.Slot, st.Name, st.Lane, st.Stage, nodeDetail{}, ""))
	}
	return out
}

// studentGraphNode 学生线合成节点（代码里没有 catalog 条目，图 API 与流程图共用同一份清单）。
type studentGraphNode struct{ ID, Slot, Name, Lane, Stage string }

// studentGraphNodes 学生线一等节点（v9.15：补 onboarding/home/活动教练/计划/课程/结构化/记录）。
var studentGraphNodes = []studentGraphNode{
	{"student_onboard", "", "学生 onboarding", "student", "首启学生卡 → 学校/专业/毕业时间/国际生"},
	{"student_home", "", "学生首页 · 主 CTA", "student", "每次进入学生 Tab"},
	{"student_directions", "S51", "学生方向匹配", "student", "onboarding 后第一屏 / 重新探索"},
	{"student_activity", "S34V2", "活动教练（S34V2→S34S→规则）", "student", "活动评估时"},
	{"student_brag", "", "随手记落库", "student", "随手记保存时（纯落库，无 LLM）"},
	{"student_path", "", "学期路径", "student", "选方向/改毕业时间后"},
	{"student_plan", "", "加入我的计划", "student", "路径节点「加入计划」"},
	{"student_resume", "", "学生简历（教育在前）", "student", "简历 Tab"},
	{"student_course", "", "课程建议（规则）", "student", "简历 Tab 课程卡"},
	{"student_structure", "S57", "导出前结构化", "student", "模板导出前（iOS TemplatePicker/EducationEditor）"},
	{"student_export", "", "简历导出", "student", "导出 PDF/DOCX"},
	{"student_record", "", "Career Record / 分享卡", "student", "我的 → 记录"},
	{"student_mode", "", "模式切换 · 学生门", "student", "学生/职场互切；未建档拉起 onboarding"},
	{"student_verify", "", "学生身份验证", "student", "学校邮箱验证（30 秒）"},
	{"student_entitlement", "", "付费 / 权益", "student", "Free 额度/升级/校园卡"},
	{"student_interview", "S38", "模拟面试（学生场）", "student", "简历/方向齐了 → 练一场"},
	{"student_apply", "", "投递板", "student", "只记录不代投"},
	{"student_offer", "", "Offer 记录", "student", "拿到 offer 后回填"},
	{"student_referral", "", "分享卡 / 推荐", "student", "匿名分享卡 + 邀请码"},
}

func mergeDetail(manual, auto nodeDetail) nodeDetail {
	if auto.FieldsIn != nil || auto.FieldsOut != nil {
		manual.FieldsIn, manual.FieldsOut, manual.Consumes = auto.FieldsIn, auto.FieldsOut, auto.Consumes
	}
	return manual
}

func (s *Server) graphNodes() []map[string]any {
	auto := s.buildAutoNodes(s.rawGraphNodes())
	// 面试终评 S38 是真实调用点（report_v50.go），不再与 S53 合并隐藏；S53 只承担方向画像。
	out := []map[string]any{}
	for _, nd := range activeNodeCatalog() {
		ov := mergeDetail(nodeOverlay[nd.ID], auto[nd.ID])
		jn := nodeJSON(nd.ID, nd.Slot, nd.Name, nd.Lane, nd.Stage, ov, s.promptText(nd.Slot))
		jn["consumes_confidence"] = s.confidenceOf(nd.Slot)
		out = append(out, jn)
	}
	// 学生线（代码里没有 catalog 条目，这里作为一等节点；清单与流程图同源）
	for _, st := range studentGraphNodes {
		ov := mergeDetail(nodeOverlay[st.ID], auto[st.ID])
		out = append(out, nodeJSON(st.ID, st.Slot, st.Name, st.Lane, st.Stage, ov, s.promptText(st.Slot)))
	}
	return out
}

func nodeJSON(id, slot, name, lane, stage string, ov nodeDetail, prompt string) map[string]any {
	m := map[string]any{"id": id, "slot": slot, "name": name, "lane": lane, "stage": stage}
	if ov.FieldsIn != nil || ov.FieldsOut != nil || ov.Call != "" {
		m["detail"] = ov
	}
	if prompt != "" {
		m["prompt"] = prompt
	}
	return m
}

func (s *Server) promptText(slot string) string {
	return slotPromptText(s.Cfg, slot)
}

// slotPromptText 槽位提示词正文（sections[].body 拼接）；包级函数便于测试与复用。
func slotPromptText(cfg *config.Manager, slot string) string {
	if slot == "" || cfg == nil {
		return ""
	}
	raw, ok := cfg.SlotRaw(strings.ToLower(slot))
	if !ok {
		raw, ok = cfg.SlotRaw(slot)
	}
	if !ok {
		raw, ok = cfg.SlotRaw(strings.ToUpper(slot))
	}
	if !ok {
		return ""
	}
	var doc struct {
		Sections []struct {
			Body string `json:"body"`
		} `json:"sections"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return string(raw)
	}
	parts := []string{}
	for _, x := range doc.Sections {
		parts = append(parts, x.Body)
	}
	return strings.Join(parts, "\n\n")
}

func (s *Server) handleWorkflowGraphAPI(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"nodes": s.graphNodes(), "lanes": config.WorkflowLanes})
}

type fstep struct {
	Kind  string // start|proc|decision|end
	Title string
	Sub   string
	Slot  string
	Call  string
	In    string
	Out   string
	Yes   string // decision 分支标签
	No    string
}

func flowFor(line string) []fstep {
	if line == "student" {
		// v9.15：按 internal/student/*.go + student_routes.go 逐行核对后的完整数据流。
		// 主线 = onboarding → 首页主 CTA → [方向 S51S | 路径 → 计划] → 记录 brag + 活动教练 S34S
		// → 学生简历（教育/活动/课程）→ S57 结构化 → 导出 → Career Record/分享卡。
		return []fstep{
			{Kind: "start", Title: "GET /api/student/entry + /api/student/options", Sub: "首启两卡（学生/职场）+ 学校/专业/学位/届别下拉",
				Call: "student_routes.go · handleStudentEntry / handleStudentOptions",
				In:   "account/mode · schools[] · majors[] · degrees[] · grad_terms[] · consent_version",
				Out:  "entry{mode,has_profile,cards[student|professional]} · options{steps[],consent_copy,consent_version}"},
			{Kind: "proc", Title: "模式切换 · 学生门", Sub: "POST /api/student/mode：学生/职场互切；未建档直接拉起 onboarding", Call: "student_routes.go · handleStudentMode",
				In:  "mode(student|professional) · existing profile",
				Out: "accounts.account_mode · pp.account_mode · entry{needsOnboarding,cards[]}"},
			{Kind: "proc", Title: "学生 onboarding", Sub: "POST /api/student/onboarding：专业+毕业年必填；幂等 upsert", Call: "student/student.go · Service.Onboard()",
				In:  "school_id · cohort_id · major · degree · grad_term · grad_year(2000-2040) · is_international · target_direction · consent_version · consent_aggregate",
				Out: "student_profiles(major/degree/grad_term/grad_year/is_international/target_direction/visibility/account_mode=student/onboarded_at) · school_memberships(active) · consent_records×2 · student_events(student_onboarded)"},
			{Kind: "proc", Title: "学生身份验证（学校邮箱）", Sub: "POST /api/student/verification/start|confirm；GET 状态", Call: "student_routes.go · handleVerificationStart/Confirm",
				In:  "school_email · code · school_id",
				Out: "verification{status,verified_at,school_id} · student_events"},
			{Kind: "proc", Title: "GET /api/student/home", Sub: "Next Best Action + 学期时间轴 + streak + readiness", Call: "student/home.go · Service.Home()",
				In:  "profile · readiness(direction/brag/resume/interview) · streak · school_activities · checklist",
				Out: "home{next_action{kind,title,body,cta,deep_link,rationale,checklist[]},timeline[],streak{days,this_week,last_captured_at},readiness{direction_selected,brag_count,resume_complete,interview_count},plan,apply}"},
			{Kind: "decision", Title: "有目标方向？", Sub: "无方向先找方向（禁止先推改简历）", Call: "student/home.go · nextAction() 规则",
				In:  "readiness.direction_selected · profile.target_direction",
				Out: "有 → 路径/简历；无 → 方向匹配",
				Yes: "有 → 路径/简历", No: "无 → 方向匹配"},
			{Kind: "proc", Title: "方向匹配（确定性引擎）", Sub: "GET /api/student/directions：4 张卡 + reasons 逐字引用", Call: "student/directions.go · Service.Directions()",
				In:  "profile(major/grad_year/is_international) · major_preset · cohort_baseline(sample≥10) · brag digest(≤8 条)",
				Out: "cards[].title/match/reasons[]{quote,link,source}/typical_roles[]/cohort_note/major_note/reasons_source · ai_used=false"},
			{Kind: "proc", Title: "S51S 方向增强（学生模式）", Sub: "ai=1 时调用；失败静默回退 S51 / 确定性结果", Slot: "S51S", Call: "student/directions.go · DirectionsWithLLM()（S51S→S51 回退）",
				In:  "mode=student_initial_match · resume_text(brag digest) · user_direction · major · grad_year · is_international · major_preset · cohort_baseline",
				Out: "cards[]{title,match,reasons[],typical_roles[],cohort_note,major_note,evidence_gap[]} · cohort_baseline_note · major_preset_note → 合并 ≤4 卡（无 cohort 剔除「本校 X%」）"},
			{Kind: "proc", Title: "确认/自填方向", Sub: "POST /api/student/directions/resolve；重匹配走额度（free 1/90 天）", Call: "student/directions.go · Service.Resolve() + handleStudentResolve",
				In:  "direction",
				Out: "matched · jd_ready · sub_paths[] · note · directions{cards[]} · selected（student_profiles.target_direction）"},
			{Kind: "proc", Title: "学期路径", Sub: "GET /api/student/paths：毕业年反推 Year1-4，每学期 ≤3 个 action", Call: "student/paths.go · Service.Path()",
				In:  "direction · profile(grad_year/grad_term/school) · major_preset · alumni_paths(school+major+direction) · school_activities",
				Out: "milestones[]{year,semester,action,evidence,deadline,deadline_kind,kind,source,status} · courses[] · activities[] · note · source · sample_size · confidence（deadline 只到学期窗口）"},
			{Kind: "proc", Title: "加入我的计划", Sub: "POST /api/student/paths/plan → student_plans；GET 读清单", Call: "student/paths.go · Service.AddPlan()",
				In:  "direction · title · evidence · deadline · source_kind · source_ref",
				Out: "student_plans(id,direction,title,evidence,deadline,status,source_kind,source_ref) · {items[]}"},
			{Kind: "proc", Title: "记录一条 brag", Sub: "POST /api/student/brags：10 秒纯文本即可，证据可选", Call: "student/brags.go · Service.CreateBrag()",
				In:  "text · occurred_at · tags[] · evidence{role,scale,action,result,number,artifact,tags[]} · visibility(private|resume_ok)",
				Out: "work_events(transcript_text,student_tags_json,evidence_json,visibility) · brag{id,text,occurred_at,captured_at,tags[],evidence,has_evidence,status} · student_events(student_brag_created)"},
			{Kind: "proc", Title: "活动教练", Sub: "POST /api/student/activity-advice：S34V2 → S34S → 规则版", Slot: "S34V2", Call: "student/brags.go · ActivityAdvice()（S34V2→S34S→ruleAdvice）",
				In:  "activity · type · hours · direction · major · mode=student_activity · quota(FeatureAIActions)",
				Out: "advice{verdict,reason,evidence_to_capture[],bullet_draft,alternative,source(llm|rule),disclaimer}（数字必须来自学生自己）"},
			{Kind: "decision", Title: "简历 / 记录？", Sub: "有方向且要投递 → 学生简历；日常 → 随手记", Call: "student/home.go · next_action 规则",
				In:  "readiness(brag_count/resume_complete) · apply.checklist",
				Out: "简历 → 教育/活动/课程；记录 → brag 时间线",
				Yes: "简历 → 教育/活动", No: "继续记录"},
			{Kind: "proc", Title: "学生简历（教育在前）", Sub: "GET/PUT /api/student/resume/education|activities", Call: "student/resume.go · Resume()/SaveEducation()/SaveActivities()",
				In:  "profile(school/major/degree/grad_term) · resume_history(education_details_json,student_activities_json) · education{school,degree,major,grad_date,location,gpa,major_gpa,relevant_coursework[],honors[]} · activities[]{organization,role,dates,impact}",
				Out: "resume{resume_id,source,template_id,education{...},activities[],text_chars,gpa_displayed,gpa_advice,experience_free=true,note} · course_suggestion"},
			{Kind: "proc", Title: "课程建议（规则，不覆盖）", Sub: "GET suggestion → PUT 必须 confirm=true，最多 8 门", Call: "student/resume.go · SuggestCourses()/ApplyCourses()",
				In:  "major · target_direction · current_relevant_coursework · typical_courses(preset) · quota(FeatureCourseTips)",
				Out: "suggestion{keep[] 4-8（默认 6，最多 8）,drop[],reason,range=4-8,default_count=6,requires_confirmation=true,source=major_preset} → 确认后写 education_details_json.relevant_coursework"},
			{Kind: "proc", Title: "付费 / 权益", Sub: "GET /api/student/entitlements · GET /api/paywall/entitlements；Free 额度与升级", Call: "student_routes.go · handleStudentEntitlements + commerce",
				In:  "sku(campus_season|campus_annual|interview_pack) · free quota",
				Out: "entitlements{tier,active,quotas} · 免费额度命中 · 升级 CTA"},
			{Kind: "proc", Title: "导出前结构化 S57", Sub: "POST /api/resume/structure：只搬运不改写（20 套 ATS 模板燃料）", Slot: "S57", Call: "v51_routes.go · handleResumeStructure()（iOS TemplatePicker/EducationEditor 调用）",
				In:  "source_text(简历全文) · direction",
				Out: "ResumeContent{name,headline,contact,summary,skills,experience,projects,education,certifications,languages,custom_sections,course_suggestion}"},
			{Kind: "proc", Title: "导出 PDF/DOCX", Sub: "POST /api/student/resume/export：服务端校验额度 + 记账，客户端渲染", Call: "student_routes.go · handleStudentResumeExport() + iOS 本地渲染",
				In:  "format(pdf|docx) · tier/entitlement · quota(FeatureExport)",
				Out: "{allowed,format,quota} · student_events(student_resume_exported)"},
			{Kind: "proc", Title: "模拟面试（学生场）", Sub: "面试场次：出题 → 播报 iv_tts → 作答 iv_asr → 评估 S22 → 报告 S38（学生档 nace_scores）", Slot: "S38", Call: "interview_routes.go · handleInterview* + interview/report_v50.go",
				In:  "resume/direction · scene · seat · tier=student · session_type",
				Out: "session{id,status,questions[]} · report{score,verdict,question_notes[],diagnosis[],nace_scores,student_next_actions}"},
			{Kind: "proc", Title: "投递板（只记录不代投）", Sub: "GET/POST /api/student/applications；PATCH 状态", Call: "student_routes.go · handleApplications/Create/Patch",
				In:  "company · role · jd · status(applied|interview|offer|rejected) · applied_at",
				Out: "applications[]{id,company,role,status,live_url}（不自动投递，不登录第三方）"},
			{Kind: "proc", Title: "Offer 记录", Sub: "PATCH /api/student/applications/{id}：status=offer + 薪资/日期", Call: "student_routes.go · handleApplicationPatch",
				In:  "offer_date · comp · notes",
				Out: "application{status=offer,offer{date,comp}} · student_events(student_offer)"},
			{Kind: "proc", Title: "分享卡 / 推荐", Sub: "POST /api/student/share-card · GET /api/student/referral", Call: "student_routes.go · handleStudentShareCard/Referral",
				In:  "record snapshot · invite code",
				Out: "share_card{slug} · referral{code,invited,redeemed}（匿名，不含随记原文）"},
			{Kind: "end", Title: "Career Record / 分享卡", Sub: "GET /api/student/record(+export) / share-card；删除只留匿名计数", Call: "student/record.go · Record()/CreateShareCard()",
				In:  "profile · education · activities · brags · events · outcomes",
				Out: "CareerRecord{profile,education,activities,brags,events,outcomes,schema_version,exported_at} → JSON/Markdown/PDF · share_card{slug}"},
		}
	}
	if line == "interview" {
		// v9.14：按 internal/interview/*.go + interview_routes.go 逐行核对后的完整数据流。
		// 主循环 = 出题(备课) → 播报 iv_tts → 作答/转写 iv_asr → 落题 → [追问 | 每 batch 评估 S22]
		// → S23 追问 → 推进 → 末题 → 报告（确定性 8 维）→ S38 终评 → 投影/账本。
		return []fstep{
			{Kind: "start", Title: "GET /api/interview/catalog", Sub: "开局面板：面试官名册 / 场景八选 / 人格三选 / 场次档 / VAD / 语音轨道",
				Call: "interview/interview.go · Service.Catalog()",
				In:   "config/server.json interview（interviewers/scenes/personas/profiles/vad/eval.batch_size）",
				Out:  "interviewers[] · scenes[] · personas[] · profiles{duration_sec,question_count,max_followups_per_question} · vad · asr{answer_track,answer_track_sprint} · tts{triple,fps,question_track} · dimensions[8] · rubric=rubric_v1"},
			{Kind: "proc", Title: "建场 + 准入校验", Sub: "POST /api/interview/sessions：模式/档位/场景/人格/席位/三参数 + 简历必选（快面豁免）", Call: "interview/interview.go · Service.Create()（前置校验段）",
				In:  "mode(drill|live|quick) · type(mini|standard|sprint) · scene_key · persona_key · interviewer_id · seat · resume_id/resume_history_id · resume_version_id · position · company · timbre/talk_speed/pressure · jd_text · text_only",
				Out: "校验后的 CreateRequest · prof.QuestionCount（quick=4；ruth6/vera8/dean6/sterling4）· resume 全文 · direction · position 强制取简历岗位快照"},
			{Kind: "decision", Title: "配额闸 · 面试权益开始即扣", Sub: "SKU interview_full/quick 优先 → 面试包 → 免费终身 fallback（sprint 走冲刺座）", Call: "interview/interview.go · Create() → entitlements.ConsumeInterview（ref=session_id）",
				In:  "account_id · mode · catalog.skus grants · quota_wallets/quota_ledger_entries · entitlements.sprint_pack · sprint_usage.used",
				Out: "通过 → 事务内扣 1 次并绑定 session_id → 出题；拒绝 → PAYWALL_REQUIRED / QUOTA_EXCEEDED（同一 session 重进不重复扣；放弃不退）",
				Yes: "通过 → 出题", No: "拒绝 → PAYWALL_REQUIRED/QUOTA_EXCEEDED"},
			{Kind: "proc", Title: "题目来源 ①主张池 + ②题库", Sub: "主张池抽样防背题 + qbank 场景感知抽题（零 LLM）", Call: "interview/ledger.go · claimQuestions() + qbank.Service.Pick()",
				In:  "claims(text/dimension/status) · directionToBank(direction) · directions.role_family · scene.weights · need",
				Out: "genQ[] source=claim（q_claim_N，挂 claim_id）· source=bank（qb_*，MarkUsed 记曝光）"},
			{Kind: "proc", Title: "S14 缺口出题", Sub: "题库/主张池不足时按简历+JD+席位现场补题", Slot: "S14", Call: "interview/interview.go · prepareQuestions() → llm.CompleteJSON(\"S14\")",
				In:  "resume_text · jd_text · session_type · question_count(缺口) · scene_tip · seat_name/seat_role_desc/seat_charter · seat_persona · review_asset（所选简历版本的评审摘要）· seat_review_focus（旧模板兼容）· mode · tier · intent · company · core_competencies",
				Out: "questions[].q_id/question/dimension/followup_directions[]/expected_signals/difficulty（新格式失败→旧数组格式二读）"},
			{Kind: "decision", Title: "题目够数？", Sub: "不足 → generic 兜底（无简历且 LLM 也失败才走到）", Call: "interview/interview.go · prepareQuestions() 尾部补齐",
				In:  "len(genQ) vs need · S14 成败",
				Out: "够 → 落库；不足 → q_gen_N（STAR+量化通用题，source=generic）",
				Yes: "够 → 落库", No: "不足 → generic 兜底"},
			{Kind: "proc", Title: "会话与题目落库（事务）", Sub: "interview_sessions + interview_turns 一次提交；出题成功才占冲刺座", Call: "interview/interview.go · Create() 事务段 + Bank.MarkUsed",
				In:  "qs[] · mode/type/scene/persona/interviewer/seat · resume/jd/direction · 三参数",
				Out: "interview_sessions(state=asking,status=running,q_total,q_index=0,current_qid,followup_max) · interview_turns(seq,qid,kind=question,question,intent,test_points_json,source,claim_id)"},
			{Kind: "proc", Title: "iv_tts 出题语音三件套", Sub: "云端合成 wav/.vis/.tl；绑端侧条目则不下发音频", Slot: "iv_tts", Call: "interview/tts.go · synthesizeTTS()",
				In:  "question 文本 · voice(interviewer.TTSVoice) · rate(persona.TTSRate)",
				Out: "audio{key,dur,wav,vis,tl} → onekey/data/tts/{key}.wav/.wav.vis/.wav.tl（缓存键 sha256(text|voice|rate)；失败省略 audio 键，题面照发）"},
			{Kind: "proc", Title: "首题下发", Sub: "POST /sessions 返回 session + first（含三件套地址）", Call: "httpapi/interview_routes.go · handleIVCreate → Service.turnView()",
				In:  "sid · qs[0] · persona · interviewer",
				Out: "{session{q_total,remaining_sec,cloud,seat,direction_id,resume_history_id}, first{qid,kind,question,intent,test_points,source,audio}}"},
			{Kind: "proc", Title: "作答提交", Sub: "文本 / JSON base64 音频 / multipart 音频（云轨免 base64 膨胀）", Call: "httpapi/interview_routes.go · handleIVAnswer / handleIVAnswerAudio",
				In:  "text（clamp answer）· audio_b64|audio 文件 + mime · qid（服务端取 current_qid，不信任客户端）",
				Out: "作答文本 + audio bytes → AnswerWithAudio()"},
			{Kind: "proc", Title: "iv_asr 作答转写", Sub: "云端转写权威；端侧文本兜底；都无 → 没听清再说一次", Slot: "iv_asr", Call: "interview/interview.go · AnswerWithAudio() → TranscribeAudio() → ASR.TranscribeVia",
				In:  "audio · mime · stage=live_answer · iv_asr 绑定条目（供应商/key 粒度优先）· text 端侧兜底",
				Out: "text（权威）→ Answer()；失败且无兜底 → ASR_FAIL（客户端重试；两次失败跳题记 untranscribed）"},
			{Kind: "proc", Title: "Answer() 落题", Sub: "写 answer/answered_at；追问已答走单题小分分支", Call: "interview/interview.go · Service.Answer()",
				In:  "sid · current_qid · text（≥2 字）",
				Out: "interview_turns.answer/answered_at · {session_id,answered_qid,kind}"},
			{Kind: "decision", Title: "这题是追问吗？", Sub: "kind=followup → 确定性单题小分后直接推进", Call: "interview/interview.go · Answer() followup 分支",
				In:  "interview_turns.kind · followup_count/followup_max",
				Out: "是 → evalOne 小分；否 → 评估轮判定",
				Yes: "是 → evalOne", No: "否 → 批评估判定"},
			{Kind: "proc", Title: "追问单题小分（零 LLM）", Sub: "长度/数字/结构词/第一人称确定性打分 0-10", Call: "interview/interview.go · evalOne() / answerScore()",
				In:  "追问回答原文",
				Out: "interview_turns.score/comment（追问回答：<verdict>）→ advanceAfterTurn"},
			{Kind: "decision", Title: "答满一批？", Sub: "answered_count % eval.batch_size == 0 且 Eval.Enabled", Call: "interview/interview.go · Answer() 评估轮判定",
				In:  "countAnswered(sid) · config interview.eval{batch_size,enabled}",
				Out: "满 → S22 评估；未满 → 直接推进下一题",
				Yes: "满 → S22", No: "未满 → 下一题"},
			{Kind: "proc", Title: "S22 分轮评估", Sub: "本轮每题 0-10 小分 + 三档 + 最弱一题追问决策", Slot: "S22", Call: "interview/interview.go · evalBatch()",
				In:  "qa_pairs · batch_size · persona_directive · direction · seat · resume_snapshot(≤2000) · jd_snapshot(≤1200) · scene_eval_tip",
				Out: "items[].score/comment/tier/evidence_quote/why_not_next · weakest_qid · followup · followup_question · reason（evidence_quote 不在原文即丢弃）"},
			{Kind: "decision", Title: "要追问？", Sub: "followup=true 且 followup_count < followup_max", Call: "interview/interview.go · Answer() 追问决策",
				In:  "eval.followup · eval.weakest_qid · sess.followup_count/followup_max",
				Out: "是 → S23 生成追问句；否 → 推进下一题",
				Yes: "是 → S23", No: "否 → 下一题"},
			{Kind: "proc", Title: "S23 追问引擎 + 插题", Sub: "追问句≤40 字；失败回退 S22 建议句", Slot: "S23", Call: "interview/interview.go · Answer() → CompleteJSON(\"S23\") + INSERT interview_turns(kind=followup)",
				In:  "role_script · question · answer · seat_name",
				Out: "interview_turns(qid=<weakest>_f1,kind=followup,is_followup_for=weakest_qid) · sessions(state=followup,followup_count+1,current_qid)"},
			{Kind: "proc", Title: "advanceAfterTurn 推进", Sub: "还有未答题 → 下一题（重播 iv_tts）；否则收束待报告", Call: "interview/interview.go · advanceAfterTurn()",
				In:  "下一条 answered_at IS NULL 的 kind=question 行",
				Out: "next=question（question+progress）或 next=report/need_finish=true（state=finished）"},
			{Kind: "decision", Title: "还有未答题？", Sub: "最后一题答完 → finish → 报告", Call: "interview/interview.go · nextQuestionRow()",
				In:  "interview_turns 未答题计数 · q_total",
				Out: "有 → 回到 iv_tts 播报下一题（循环）；无 → POST /finish",
				Yes: "有 → 下一题（回到 iv_tts）", No: "无 → 终场报告"},
			{Kind: "proc", Title: "终场报告（确定性 rubric_v1）", Sub: "8 维推导 + 抗压指数 + 覆盖度 + 建议卡；名额幂等扣减", Call: "interview/report.go · Finish()/buildReport() + report_v50.go · FinishSessionV50()",
				In:  "interview_turns(answer/score/comment/kind/is_followup_for) · sess(voice/persona/followup_count/scene) · claims/iv_ledgers",
				Out: "interview_reports.report_json（rubric/verdict/score/summary/dimensions[8]/pressure_index/answers/suggestions/best_answers/coverage/ability_ledger）· sessions(state=reported) · status done（quick|full ×1 幂等）"},
			{Kind: "proc", Title: "S38 终场终评（首读一次）", Sub: "高质量模型；免费用户同样可看（导出才付费）", Slot: "S38", Call: "interview/report_v50.go · InterviewReportV50()（GET /api/interview/report/{id}）",
				In:  "transcript(≤24000 字) · resume_text · position/intent · seat/seat_name/seat_charter · tier · session_type",
				Out: "score · verdict · question_notes[] · diagnosis[](issue/severity/interview_evidence/fix_hint/card_ready) → interview_reports(total_score,summary,rounds_json,diagnosis_json)"},
			{Kind: "proc", Title: "报告投影 + 能力分账本", Sub: "免费=免费字段+抗压指数；pro=全量；账本回写主张四态", Call: "httpapi/interview_routes.go · projectReport() + interview/ledger.go · appendAbilityLedger / AbilityCurve",
				In:  "report_json · tier(acc) · iv_ledgers · claims",
				Out: "免费：rubric/pressure_index/scene/persona/mode/generated_at/dimensions_light/answers_count/upgrade_note；pro：全量 8 维明细+逐题证据+建议卡；iv_ledgers + score_audit 能力分"},
			{Kind: "end", Title: "报告页 / 导出（付费墙）", Sub: "GET /api/interview/report/{id} → export=entitlement 决定", Call: "iOS IVReportView · interview/report_v50.go exportAllowed()",
				In:  "interview_id · total_score · summary · rounds · diagnosis · export",
				Out: "PDF/DOCX 导出（pro entitlement）"},
		}
	}
	return []fstep{
		{Kind: "start", Title: "POST /api/resume/snapshots", Sub: "简历原文清洗 + 切分为带 ID 的 units；客户端先解析 PDF（服务端不做 OCR）",
			Call: "httpapi.handleSnapshotCreate → resume.Service.CreateSnapshot / Clean", In: "text | base64 + file_name(docx/txt/md) · source",
			Out: "resume_snapshots(id, cleaned_text, units_json, profile_json) · 免费/会员入参长度门"},
		{Kind: "proc", Title: "P1 五席评审（异步）", Sub: "POST /api/resume/reviews → queued → RunReview；五席意见 + findings/questions/operations/scorecard",
			Slot: "P1_REVIEW_EN", Call: "resume/review.go · CreateReview / RunReview", In: "snapshot_id · target_role · company_name · jd_text · candidate_context · report_language · resume_language · merge_session_id",
			Out: "review_runs(queued→running→reported) · P1 JSON · review_assets(r28) · 扣 review 配额（review_pack 走单次包）"},
		{Kind: "decision", Title: "P1 JSON / 结构校验通过？", Yes: "通过 → 派生 findings/operations/scorecard", No: "失败 → REPAIR 一次（只修 JSON）；仍失败退款/报错"},
		{Kind: "proc", Title: "报告读取", Sub: "GET /api/resume/reviews/{id}（轮询） / GET /api/review/report/{id}（报告视图）",
			Call: "resume.ReviewPublic / validateAndDerive（隐藏/派生/分数按当前代码重算）", In: "review_id",
			Out: "findings · candidate_questions · revision_operations · scorecard · job_description_basis · limitations；报告首次读取埋点 report_viewed"},
		{Kind: "proc", Title: "用户确认 / 回答（审批≠确认）", Sub: "POST /api/resume/reviews/{id}/submit；只提交用户明确采纳的 revision / 回答",
			Call: "resume.Submit → review_submissions", In: "approved_revision_ids[] · confirmations[] · user_text{}",
			Out: "review_submissions(id, approved_revision_ids_json, answers_json, user_text_json) · 未确认 operation 不下传 P2 · 埋点 confirmation_submitted"},
		{Kind: "decision", Title: "P2 生成权限 / 额度？", Yes: "有 generate 额度 → StartRewrite", No: "402/429 或付费墙；免费同 submission 重试不重复扣"},
		{Kind: "proc", Title: "P2 重写（模板 + 生成）", Sub: "POST /api/resume/reviews/{id}/generate；可带 template_id；P2 失败自动退生成配额",
			Slot: "P2_REWRITE_EN", Call: "resume/rewrite.go · StartRewrite / RunRewrite", In: "submission_id · template_id · resume_language",
			Out: "rewrite_runs(queued→done, new_history_id) · resume_history 新版本 · applied/skipped · validation/number_warnings · 失败 Refund(generate)"},
		{Kind: "proc", Title: "轮询生成 / 查看新版本", Sub: "GET /api/resume/rewrites/{id}；返回 resume/full_text/applied_operations/dropped_units/validation",
			Call: "resume.RewritePublic", In: "rewrite_id", Out: "done 结果 · new_history_id · stale/quota_counted · warnings"},
		{Kind: "proc", Title: "模板选择（不重跑模型）", Sub: "POST /api/resume/rewrites/{id}/template；同步 resume_history.template_id，只影响导出重渲染",
			Call: "httpapi.handleRewriteTemplate → resume_history/rewrite_runs", In: "template_id", Out: "template_id · rerender=true · requires_llm=false · 埋点 template_selected"},
		{Kind: "proc", Title: "导出 / 版本史", Sub: "GET /api/resume/rewrites/{id}/export · GET /api/resume/history · GET /api/resume/version/{id}/export",
			Call: "resume_v71_export.go · RewriteExport / handleHistoryRowExport", In: "rewrite_id/history_id · format(pdf|docx)",
			Out: "PDF/DOCX（英文、可解析文本层）· resume_history 版本可追溯/预览"},
		{Kind: "proc", Title: "岗位变体（复用已确认简历）", Sub: "POST /api/resume/variants（align/light）→ variant_runs；不重新评审",
			Slot: "ALIGN_JD_EN / ALIGN_LIGHT_EN", Call: "resume/variant.go · StartVariant / RunVariant",
			In: "history_id · mode · jd_text · company · position · output_language", Out: "variant_runs · 新 resume_history · 复用 review_asset（r28）"},
		{Kind: "proc", Title: "岗位发现 / 保存", Sub: "GET /api/jobs · GET /api/jobs/{id} · POST /api/jobs/{id}/save",
			Call: "httpapi.jobs_routes → jobs.Service.Search/Save", In: "q/direction/location/remote/visa/resume_id · status(saved|applied)",
			Out: "job_postings/h1b_histories 结果 · applicant_job_saves · visa_signal=history|unknown（绝不 no_sponsor）"},
		{Kind: "proc", Title: "面试（复用评审资产）", Sub: "POST /api/interview/sessions（seat/scene/tier）→ 出题/作答/评估/终场报告",
			Slot: "S14/S22/S38", Call: "interview/* · resume review_asset_id", In: "review_asset_id/history_id · seat · scene · session_type(quick|full)",
			Out: "interview_sessions/turns/reports · 免费报告投影 vs pro 全量 · 面试额度按 SKU grants"},
		{Kind: "end", Title: "完成 / 可导出、投递或面试"},
	}
}

func (s *Server) handleWorkflowGraphPage(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login?next=/admin/platform/flow", http.StatusFound)
		return
	}
	line := r.URL.Query().Get("line")
	if line == "" {
		line = "resume"
	}
	flash := ""
	if m := r.URL.Query().Get("msg"); m != "" {
		flash = "✅ " + m
	}
	if e := r.URL.Query().Get("err"); e != "" {
		flash = "❌ " + e
	}
	if line == "models" {
		http.Redirect(w, r, "/admin/platform/ai", http.StatusMovedPermanently)
		return
	}
	if line == "assets" {
		http.Redirect(w, r, "/admin/platform/flow?line=resume", http.StatusMovedPermanently)
		return
	}
	s.ensureModelTables()
	steps := flowFor(line)
	var b strings.Builder
	if flash != "" {
		b.WriteString(`<div class="pp-card">` + html.EscapeString(flash) + `</div>`)
	}
	b.WriteString(`<style>
.flow{max-width:760px;margin:0 auto;display:flex;flex-direction:column;align-items:center}
.f-box{width:100%;background:#fff;border:1.5px solid #E2E8F0;border-radius:12px;padding:12px 16px;cursor:pointer;box-shadow:0 1px 3px rgba(15,23,42,.05)}
.f-box:hover{background:#F8FAFC}.f-start{background:#F0FDF4;border-color:#86EFAC}.f-end{background:#EFF6FF;border-color:#BFDBFE}
.f-dia{position:relative;width:78%;background:#FFFBEB;border:1.5px solid #FCD34D;border-radius:12px;padding:12px 16px;transform:none;text-align:center;cursor:pointer}
.f-arrow{font-size:20px;color:#2563EB;line-height:1.2;margin:2px 0}
.f-title{font-weight:600;font-size:14px}.f-sub{color:#64748B;font-size:12px;margin-top:3px}
.f-slot{display:inline-block;background:#EFF6FF;color:#1D4ED8;font-size:11px;padding:1px 7px;border-radius:999px;margin-left:6px}
.f-kind{display:inline-block;background:#DCFCE7;color:#166534;font-size:10px;padding:1px 6px;border-radius:999px;margin-left:6px}
.f-life{display:inline-block;font-size:10px;padding:1px 6px;border-radius:999px;margin-left:4px}
.f-retired{background:#FEE2E2;color:#991B1B}.f-compat{background:#FEF3C7;color:#92400E}
.f-branch{display:flex;gap:10px;width:100%;justify-content:center;margin-top:6px}
.f-branch span{font-size:12px;color:#334155;background:#F8FAFC;border:1px solid #E2E8F0;border-radius:8px;padding:2px 8px}
details.f-det{width:100%;margin-top:8px;background:#F8FAFC;border:1px solid #E2E8F0;border-radius:10px;padding:8px 12px}
</style>`)
	// 线切换
	fmt.Fprintf(&b, `<div style="display:flex;gap:8px;margin-bottom:14px">`)
	for _, ln := range []struct{ k, label string }{{"resume", "简历线（v7.1）"}, {"interview", "面试线"}, {"student", "学生线"}} {
		cls := "pp-nav-item"
		if ln.k == line {
			cls += " on"
		}
		fmt.Fprintf(&b, `<a class="%s" href="/admin/platform/flow?line=%s">%s</a>`, cls, ln.k, ln.label)
	}
	b.WriteString(`</div>`)
	// v9.15.2：生命周期筛选 + 徽章图例（Active / Compat / Retired）
	filter := r.URL.Query().Get("status")
	if filter == "" {
		filter = "active"
	}
	fmt.Fprintf(&b, `<div style="display:flex;gap:8px;align-items:center;margin-bottom:10px;flex-wrap:wrap"><span class="pp-muted">节点状态筛选：</span>`)
	for _, f := range []struct{ k, label string }{{"active", "Active 现役"}, {"all", "全部"}, {"retired", "Retired 退役"}, {"compat", "Compat 兼容"}} {
		cls := "pp-btn ghost"
		if f.k == filter {
			cls = "pp-btn"
		}
		fmt.Fprintf(&b, `<a class="%s" href="/admin/platform/flow?line=%s&status=%s">%s</a>`, cls, html.EscapeString(line), f.k, f.label)
	}
	b.WriteString(`<span class="pp-muted">· 徽章：LLM / 规则 / DB / 客户端 / 外部；Retired 不进主链</span></div>`)
	b.WriteString(`<div class="pp-card" style="margin-bottom:12px"><b>这个页面用来做什么：</b>按真实代码执行顺序看产品数据流（字段/调用/提示词/生效模型），只改绑定不写代码。 <span class="pp-muted">· 低频 · 平台工程</span></div>`)
	if filter != "active" {
		fmt.Fprintf(&b, `<div class="pp-card"><h3>节点目录（%s）</h3><table><tr><th>ID</th><th>槽位</th><th>名称</th><th>状态</th><th>说明</th></tr>`, html.EscapeString(filter))
		for _, nd := range config.WorkflowNodeCatalog {
			life := config.NodeLifecycle(nd.ID)
			if filter != "all" && life != filter {
				continue
			}
			fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td>%s</td><td>%s</td><td class="pp-muted">%s</td></tr>`,
				html.EscapeString(nd.ID), html.EscapeString(nd.Slot), html.EscapeString(nd.Name), html.EscapeString(life), html.EscapeString(nd.Desc))
		}
		b.WriteString(`</table></div>`)
	}
	if line != "models" {
		b.WriteString(s.modelRouteAuditHTML(line, "/admin/platform/flow?line="+urlQuery(line)))
	}
	b.WriteString(`<div class="flow">`)
	for i, st := range steps {
		cls := "f-box"
		if st.Kind == "start" {
			cls += " f-start"
		} else if st.Kind == "end" {
			cls += " f-end"
		} else if st.Kind == "decision" {
			cls += " f-dia"
		}
		idx := fmt.Sprintf("s%d", i)
		badges := ""
		if st.Slot != "" {
			kind, life := flowSlotKind(st.Slot), config.NodeLifecycle(strings.ToLower(st.Slot))
			kindLabel := map[string]string{"llm": "LLM", "tts": "语音", "asr": "语音", "rule": "规则", "db": "DB", "client": "客户端", "external": "外部"}[kind]
			if kindLabel == "" {
				kindLabel = "内部"
			}
			badges = fmt.Sprintf(`<span class="f-kind">%s</span>`, kindLabel)
			if life != "active" {
				badges += fmt.Sprintf(`<span class="f-life f-%s">%s</span>`, life, strings.ToUpper(life))
			}
			if s.hasNodeOverride(st.Slot) {
				badges += `<span class="f-life f-override">OVERRIDE</span>`
			}
		}
		fmt.Fprintf(&b, `<div class="%s" onclick="var d=document.getElementById('fd-'+'%s');if(d){d.open=!d.open;if(d.open)d.scrollIntoView({behavior:'smooth',block:'center'})}">
<div class="f-title">%s<span class="f-slot">%s</span>%s</div><div class="f-sub">%s</div>`,
			cls, idx, html.EscapeString(st.Title), html.EscapeString(st.Slot), badges, html.EscapeString(st.Sub))
		if st.Kind == "decision" {
			fmt.Fprintf(&b, `<div class="f-branch"><span>%s</span><span>%s</span></div>`, html.EscapeString(st.Yes), html.EscapeString(st.No))
		}
		b.WriteString(`</div>`)
		fmt.Fprintf(&b, `<details class="f-det" id="fd-%s"><summary class="pp-muted">详情（字段 / 调用 / 提示词）</summary>
<table><tr><th>调用</th><td><code>%s</code></td></tr>
<tr><th>输入字段</th><td><code>%s</code></td></tr>
<tr><th>输出字段</th><td><code>%s</code></td></tr></table>`,
			idx, html.EscapeString(st.Call), html.EscapeString(st.In), html.EscapeString(st.Out))
		if st.Slot != "" {
			kind := flowSlotKind(st.Slot)
			if kind == "tts" || kind == "asr" {
				// 语音节点不进 LLM 模型库：显示真实轨道（云端/端侧）而不是模型下拉。
				fmt.Fprintf(&b, `<div class="pp-muted" style="margin-top:8px">语音轨道 %s：%s</div>`, html.EscapeString(st.Slot), html.EscapeString(s.voiceTrackLine(st.Slot)))
			} else {
				opts := s.modelOptions()
				if len(opts) > 0 {
					fmt.Fprintf(&b, `<form method="post" action="/admin/platform/flow/bind" style="margin-top:8px;display:flex;gap:6px;align-items:center"><input type="hidden" name="node_id" value="%s"><input type="hidden" name="line" value="%s"><span class="pp-muted">模型：</span><select name="model_id" class="pp-input"><option value="">（继承全局默认 / 清除绑定）</option>`, html.EscapeString(st.Slot), html.EscapeString(line))
					cur := s.boundModel(st.Slot)
					for _, o := range opts {
						sel := ""
						if o.Name == cur {
							sel = " selected"
						}
						fmt.Fprintf(&b, `<option value="%s"%s>%s（%s）</option>`, html.EscapeString(o.ID), sel, html.EscapeString(o.Name), html.EscapeString(o.Model))
					}
					b.WriteString(`</select><button class="pp-btn">绑定</button></form>`)
				}
				fmt.Fprintf(&b, `<div class="pp-muted" style="margin-top:6px">当前生效：%s</div>`, html.EscapeString(s.effectiveModelLine(st.Slot)))
				fmt.Fprintf(&b, `<div style="margin-top:6px"><a class="pp-btn" style="text-decoration:none" href="/admin/platform/flow/stream?slot=%s" target="_blank" rel="noopener">流式试跑（真实调用）</a> <span class="pp-muted">新标签页应看到多条 data: {"delta":…} 与 data: [DONE]</span></div>`, html.EscapeString(st.Slot))
			}

			if pt := s.promptText(st.Slot); pt != "" {
				fmt.Fprintf(&b, `<details><summary class="pp-muted">槽位 %s 提示词原文（%d 字符）</summary><pre style="white-space:pre-wrap;max-height:320px;overflow:auto;font-size:12px">%s</pre></details>`,
					html.EscapeString(st.Slot), len(pt), html.EscapeString(pt))
			} else if rs, ok := runtimePromptSlot(st.Slot); ok {
				fmt.Fprintf(&b, `<div class="pp-muted">运行时槽位 <code>%s</code>：默认来源 <code>%s</code>；正文/版本/发布在 <a href="/admin/platform/prompts">平台 → Prompt</a>（P1 4.3 / P2 最新 embed）。</div>`,
					html.EscapeString(rs.Slot), html.EscapeString(rs.Source))
			} else if kind == "tts" || kind == "asr" {
				fmt.Fprintf(&b, `<div class="pp-muted">槽位 %s 是语音节点（无提示词）——轨道由模型库条目 provider=client_side 或云端供应商决定</div>`, html.EscapeString(st.Slot))
			} else {
				fmt.Fprintf(&b, `<div class="pp-muted">槽位 %s：未加载到 prompt 文件（config/prompts/%s.json 缺失）</div>`, html.EscapeString(st.Slot), html.EscapeString(strings.ToLower(st.Slot)))
			}
		}
		b.WriteString(`</details>`)
		if i < len(steps)-1 {
			b.WriteString(`<div class="f-arrow">↓</div>`)
		}
	}
	b.WriteString(`</div>`)
	if line == "resume" {
		b.WriteString(`<details class="pp-card" style="margin-top:14px"><summary style="cursor:pointer;font-weight:600">旧 deepdig v9 线（兼容只读，不是 v7.1 主流程）</summary>
<div class="pp-muted" style="margin:8px 0">` + "`/api/deepdig/*`、S11/S12/S35/S36A/S36B/S36D 等旧节点仍保留给旧客户端/历史数据兼容；当前 v7.1 主链是上方 snapshot → P1 → report → confirm → P2 → history/variant/jobs/interview。旧节点不画入主链，避免误导。" + `</div>
<table><tr><th>旧节点</th><th>状态</th><th>说明</th></tr>
<tr><td><code>S11/S12/S35</code></td><td><span class="pp-badge low">legacy</span></td><td>旧 deepdig 深挖/JD 解码/意见卡；由 /api/deepdig/* 兼容读取，不是 v7.1 简历线</td></tr>
<tr><td><code>S36A/S36B/S36D</code></td><td><span class="pp-badge low">compat</span></td><td>旧方向探索链；兼容旧报告/旧客户端</td></tr>
<tr><td><code>S30/S39/S40/S41</code></td><td><span class="pp-badge low">retired</span></td><td>圆桌/盘点旧槽位，不出现主链</td></tr>
</table></details>`)
	}
	sub := "从上到下按执行顺序；菱形是判断，点击任意节点展开调用/输入/输出。"
	if line == "resume" {
		sub = "v7.1 简历线（r31 当前 API）：snapshot → P1 五席 → 报告 → 用户确认 → P2 rewrite → history/模板 → 变体/岗位/面试；旧 v9 节点折叠在底部。"
	}
	s.writeAdminShell(w, "flow", "产品数据流", sub, b.String())
}

func (s *Server) confidenceOf(slot string) string {
	if len(s.declaredDeps(slot)) > 0 {
		return "declared"
	}
	if slot == "" {
		return "none"
	}
	return "heuristic"
}

// flowSlotKind 槽位类型（llm/tts/asr）；不在节点目录 → 空。
func runtimePromptSlot(slot string) (resume.RuntimePromptSlot, bool) {
	for _, sl := range resume.EmbeddedRuntimePromptSlots() {
		if strings.EqualFold(sl.Slot, slot) {
			return sl, true
		}
	}
	return resume.RuntimePromptSlot{}, false
}

func flowSlotKind(slot string) string {
	if nd, ok := config.NodeDescByID(strings.ToLower(slot)); ok {
		return nd.Kind
	}
	return ""
}

// voiceTrackLine 语音节点真实轨道（与服务端 VoiceTracks 同源；端侧=App 本地、云端=供应商）。
func (s *Server) voiceTrackLine(slot string) string {
	ttsTrack, ttsSup, asrTrack, asrSup := s.Cfg.VoiceTracks("")
	_, _, asrSprint, asrSprintSup := s.Cfg.VoiceTracks("sprint")
	label := func(track, sup string) string {
		if track == "client" {
			return "端侧（App 本地处理，零云成本）"
		}
		if sup != "" {
			return "云端 · 供应商 " + sup
		}
		return "云端（未绑定供应商——调用时硬报错，不伪造产物）"
	}
	switch strings.ToLower(slot) {
	case "iv_tts":
		return label(ttsTrack, ttsSup)
	case "iv_asr":
		return "日常场 " + label(asrTrack, asrSup) + "；冲刺场 " + label(asrSprint, asrSprintSup)
	}
	return "未识别"
}

// effectiveModelLine 当前生效模型来源（与 llm.Manager.resolveRoute 同序：DB > server.json 节点绑定 > 全局默认 > 报错）。
// dbModelInfo 模型库条目（wf_models）名称/供应商/模型名（全局默认可引用 wm_*）。
func (s *Server) dbModelInfo(id string) (name, prov, model string, ok bool) {
	if s == nil || s.Admin2 == nil || s.Admin2.DB == nil || id == "" {
		return "", "", "", false
	}
	err := s.Admin2.DB.QueryRow(`SELECT name,provider,model FROM wf_models WHERE id=? AND enabled=1`, id).
		Scan(&name, &prov, &model)
	return name, prov, model, err == nil && model != ""
}

// dbNodeBinding 节点显式绑定（wf_node_models → wf_models）。
func (s *Server) dbNodeBinding(slot string) (name, prov, model string, ok bool) {
	if s == nil || s.Admin2 == nil || s.Admin2.DB == nil {
		return "", "", "", false
	}
	err := s.Admin2.DB.QueryRow(`SELECT w.name,w.provider,w.model FROM wf_node_models b JOIN wf_models w ON w.id=b.model_id
		WHERE UPPER(b.node_id)=UPPER(?) AND w.enabled=1`, slot).Scan(&name, &prov, &model)
	return name, prov, model, err == nil && model != ""
}

// dbGlobalDefault 唯一的全局默认绑定（wf_global_default → wf_models）。
func (s *Server) dbGlobalDefault() (name, prov, model, id string, ok bool) {
	if s == nil || s.Admin2 == nil || s.Admin2.DB == nil {
		return "", "", "", "", false
	}
	err := s.Admin2.DB.QueryRow(`SELECT w.name,w.provider,w.model,w.id FROM wf_global_default g
		JOIN wf_models w ON w.id=g.model_id WHERE g.id=1 AND w.enabled=1`).Scan(&name, &prov, &model, &id)
	return name, prov, model, id, err == nil && model != ""
}

// effectiveLLMRoute 与 llm.Manager.resolveRoute 同序的「当前生效」视图：
// DB 节点 override → DB 全局默认 → server.json 节点绑定 → server.json 默认 → 未配置。
func (s *Server) effectiveLLMRoute(slot string) (prov, model, from string) {
	if _, p, m, ok := s.dbNodeBinding(slot); ok {
		return p, m, "db_node"
	}
	if _, p, m, _, ok := s.dbGlobalDefault(); ok {
		return p, m, "global"
	}
	key := strings.ToLower(slot)
	if b, ok := s.Cfg.NodeBinding(key); ok && b.ModelID != "" {
		if e, ok2 := s.Cfg.EntryByID(b.ModelID); ok2 && !e.Disabled {
			return e.Provider, e.Model, "node"
		}
		return "", "", "node"
	}
	sc := s.Cfg.Server()
	if nd, ok := config.NodeDescByID(key); ok {
		if def := sc.Workflow.Defaults[nd.Kind]; def != "" {
			if e, ok2 := s.Cfg.EntryByID(def); ok2 && !e.Disabled {
				return e.Provider, e.Model, "default"
			}
			if _, p, m, ok2 := s.dbModelInfo(def); ok2 {
				return p, m, "default"
			}
			return "", "", "default"
		}
	}
	// 学生独立槽位没有 server.json NodeDesc；实际 resolveRoute 也不会套用 server.json 默认，
	// 因此这里必须显示“未配置/待设 global”，不能误报 server.json default。
	if _, known := config.NodeDescByID(key); !known {
		return "", "", "legacy"
	}
	if p, m, fromEntry := llm.RouteView(*sc, slot); fromEntry {
		return p, m, "default"
	}
	return "", "", "legacy"
}

// effectiveModelLine 页面展示（含来源）。顺序与 resolveRoute 一致，保证「页面显示=实际调用」。
func (s *Server) effectiveModelLine(slot string) string {
	prov, model, from := s.effectiveLLMRoute(slot)
	label := ""
	switch from {
	case "db_node":
		if name, _, _, ok := s.dbNodeBinding(slot); ok {
			label = "节点覆盖 · " + name
		}
	case "global":
		if name, _, _, _, ok := s.dbGlobalDefault(); ok {
			label = "全局默认绑定 · " + name
		}
	case "node":
		label = "server.json 节点绑定"
	case "default":
		label = "跨线默认"
	default:
		return "未配置（调用即报错，不回退任何默认模型）"
	}
	if prov == "" && model == "" {
		return label + "（条目不存在——调用即报错）"
	}
	return fmt.Sprintf("%s（%s/%s）", label, prov, model)
}

// modelBindingCounts 每个模型条目当前被多少节点显式绑定（wf_node_models）。
func (s *Server) modelBindingCounts() (map[string]int, error) {
	out := map[string]int{}
	if s == nil || s.Admin2 == nil || s.Admin2.DB == nil {
		return out, nil
	}
	rows, err := s.Admin2.DB.Query(`SELECT model_id, COUNT(*) FROM wf_node_models GROUP BY model_id`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if rows.Scan(&id, &n) == nil {
			out[id] = n
		}
	}
	return out, nil
}
