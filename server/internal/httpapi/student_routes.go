// student_routes.go — 学生端 API（09 §7 契约）。全部走 requireAuthOrDevice（设备号直连，首启免注册）。
package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/pdfdoc"
	"pivotpath/server/internal/student"
)

func (s *Server) routesStudent() {
	m := s.mux
	// 入口/模式（W1-01）
	m.HandleFunc("GET /api/student/entry", s.requireAuthOrDevice(s.handleStudentEntry))
	m.HandleFunc("POST /api/student/mode", s.requireAuthOrDevice(s.handleStudentMode))
	m.HandleFunc("GET /api/student/options", s.handleStudentOptions)
	// onboarding / profile（W1-02）
	m.HandleFunc("POST /api/student/onboarding", s.requireAuthOrDevice(s.handleStudentOnboarding))
	m.HandleFunc("GET /api/student/profile", s.requireAuthOrDevice(s.handleStudentProfileGet))
	m.HandleFunc("PUT /api/student/profile", s.requireAuthOrDevice(s.handleStudentProfilePut))
	// home / timeline（W1-03）
	m.HandleFunc("GET /api/student/home", s.requireAuthOrDevice(s.handleStudentHome))
	m.HandleFunc("GET /api/student/timeline", s.requireAuthOrDevice(s.handleStudentTimeline))
	// directions（W1-04）
	m.HandleFunc("GET /api/student/directions", s.requireAuthOrDevice(s.handleStudentDirections))
	m.HandleFunc("POST /api/student/directions/resolve", s.requireAuthOrDevice(s.handleStudentResolve))
	// paths（W1-05）
	m.HandleFunc("GET /api/student/paths", s.requireAuthOrDevice(s.handleStudentPaths))
	m.HandleFunc("GET /api/student/paths/plan", s.requireAuthOrDevice(s.handleStudentPlans))
	m.HandleFunc("POST /api/student/paths/plan", s.requireAuthOrDevice(s.handleStudentPlanAdd))
	// brag + 活动教练（W1-06）
	m.HandleFunc("GET /api/student/brags", s.requireAuthOrDevice(s.handleStudentBrags))
	m.HandleFunc("POST /api/student/brags", s.requireAuthOrDevice(s.handleStudentBragCreate))
	m.HandleFunc("POST /api/student/activity-advice", s.requireAuthOrDevice(s.handleStudentActivityAdvice))
	// 学生简历（W1-07）
	m.HandleFunc("GET /api/student/resume", s.requireAuthOrDevice(s.handleStudentResume))
	m.HandleFunc("PUT /api/student/resume/education", s.requireAuthOrDevice(s.handleStudentEducation))
	m.HandleFunc("PUT /api/student/resume/activities", s.requireAuthOrDevice(s.handleStudentActivities))
	m.HandleFunc("GET /api/student/resume/courses/suggestion", s.requireAuthOrDevice(s.handleStudentCourseSuggestion))
	m.HandleFunc("PUT /api/student/resume/courses", s.requireAuthOrDevice(s.handleStudentCourseApply))
	m.HandleFunc("POST /api/student/resume/export", s.requireAuthOrDevice(s.handleStudentResumeExport))
	// Career Record / 分享 / 权益（W1-08）
	m.HandleFunc("GET /api/student/record", s.requireAuthOrDevice(s.handleStudentRecord))
	m.HandleFunc("GET /api/student/record/export", s.requireAuthOrDevice(s.handleStudentRecordExport))
	m.HandleFunc("DELETE /api/student/data", s.requireAuthOrDevice(s.handleStudentDeleteData))
	m.HandleFunc("POST /api/student/outcome", s.requireAuthOrDevice(s.handleStudentOutcome))
	m.HandleFunc("POST /api/student/share-card", s.requireAuthOrDevice(s.handleStudentShareCard))
	m.HandleFunc("GET /api/student/share/{slug}", s.handleStudentPublicShare)
	m.HandleFunc("GET /api/student/referral", s.requireAuthOrDevice(s.handleStudentReferral))
	// 校方名单邀请码认领（绑定学校/专业/届别，并记为已验证）
	m.HandleFunc("POST /api/student/invite/claim", s.requireAuthOrDevice(s.handleStudentClaimInvite))
	m.HandleFunc("POST /api/student/referral/redeem", s.requireAuthOrDevice(s.handleStudentReferralRedeem))
	// 后台对账（admin token）：推荐奖励支出一览
	m.HandleFunc("GET /api/admin/referrals", s.requireAdmin(s.handleAdminReferrals))
	m.HandleFunc("GET /api/student/entitlements", s.requireAuthOrDevice(s.handleStudentEntitlements))
	m.HandleFunc("POST /api/student/org-code", s.requireAuthOrDevice(s.handleStudentOrgCode))
	// 学生身份验证（分级：0 未验证 / 1 学校邮箱已验证）
	m.HandleFunc("GET /api/student/verification", s.requireAuthOrDevice(s.handleVerificationInfo))
	m.HandleFunc("POST /api/student/verification/start", s.requireAuthOrDevice(s.handleVerificationStart))
	m.HandleFunc("POST /api/student/verification/confirm", s.requireAuthOrDevice(s.handleVerificationConfirm))
	// 投递板（W1-03 apply_checklist）
	m.HandleFunc("GET /api/student/applications", s.requireAuthOrDevice(s.handleApplications))
	m.HandleFunc("POST /api/student/applications", s.requireAuthOrDevice(s.handleApplicationCreate))
	m.HandleFunc("PATCH /api/student/applications/{id}", s.requireAuthOrDevice(s.handleApplicationPatch))
	m.HandleFunc("DELETE /api/student/applications/{id}", s.requireAuthOrDevice(s.handleApplicationDelete))
	m.HandleFunc("GET /api/student/apply/checklist", s.requireAuthOrDevice(s.handleApplyChecklist))
}

/* ---------- 错误出口 ---------- */

// studentErrorCodes 域码 → 信封码（未知码走 400）。
func writeStudentErr(w http.ResponseWriter, err error) {
	if code, msg, ok := student.AsErr(err); ok {
		status := http.StatusBadRequest
		switch code {
		case student.CodeNotFound:
			status = http.StatusNotFound
		case student.CodeTenantDenied:
			status = http.StatusForbidden
		case student.CodeSampleTooSmall:
			status = http.StatusConflict
		case student.CodeQuotaExceeded:
			status = http.StatusTooManyRequests
		case student.CodeProfileMissing:
			status = http.StatusConflict
		case student.CodeInternal:
			status = http.StatusInternalServerError
		}
		WriteErr(w, status, code, msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了，请稍后再试")
}

/* ---------- 入口/模式 ---------- */

// handleStudentEntry 首页两卡入口：copy + 当前模式 + 是否已 onboarding。
func (s *Server) handleStudentEntry(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if !s.Entitlements.Enabled("feature.student_mode") {
		WriteErr(w, http.StatusConflict, "FEATURE_DISABLED", "学生模式当前未开放（后台 feature.student_mode）")
		return
	}
	p, err := s.Student.GetProfile(acc.ID)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	mode := s.Student.Mode(acc.ID)
	WriteJSON(w, http.StatusOK, map[string]any{
		"mode":        mode,
		"has_profile": p != nil,
		"cards": []map[string]any{
			{
				"id": "student", "title": "我是学生", "subtitle": "从第一条 brag 到第一份 offer",
				"body":    "方向不确定也能开始：先记证据，再定方向，最后才写简历。",
				"cta":     "进入学生模式",
				"bullets": []string{"专业常见方向 4 条", "学期路径 + 学校活动", "学生简历：教育在前、无实习也合法"},
			},
			{
				"id": "professional", "title": "我是职场人", "subtitle": "深挖 → 圆桌评审 → 模板导出",
				"body": "现有主流程不变：简历深挖、评审、面试、成长档案。", "cta": "进入职场模式",
				"bullets": []string{"简历深挖与五席评审", "模拟面试", "模板导出（ATS 单栏）"},
			},
		},
		"note": "一个账户，两种模式；随时可切换，数据不复制、不丢失。",
	})
}

// handleStudentMode 切换模式（幂等；不重复 onboarding）。
func (s *Server) handleStudentMode(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if !s.Entitlements.Enabled("feature.student_mode") {
		WriteErr(w, http.StatusConflict, "FEATURE_DISABLED", "学生模式当前未开放（后台 feature.student_mode）")
		return
	}
	var req struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	if err := s.Student.SetMode(acc.ID, req.Mode); err != nil {
		writeStudentErr(w, err)
		return
	}
	p, _ := s.Student.GetProfile(acc.ID)
	s.track(acc.ID, req.Mode, "mode_selected", map[string]any{"feature": "mode", "mode": req.Mode})
	WriteJSON(w, http.StatusOK, map[string]any{"mode": req.Mode, "profile": p, "needs_onboarding": p == nil && req.Mode == "student"})
}

// handleStudentOptions onboarding 可选值（公开：无需登录即可看学校/专业列表）。
func (s *Server) handleStudentOptions(w http.ResponseWriter, r *http.Request) {
	schools, err := s.Student.ListSchools()
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"schools":         schools,
		"majors":          student.MajorList(),
		"degrees":         []string{"BS", "BA", "MS", "MA", "BBA", "MEng"},
		"grad_terms":      []string{"Spring", "Summer", "Fall", "Winter"},
		"consent_version": student.DefaultConsentVersion,
		"consent_copy": "你的记录属于你。学校只能看到匿名的 cohort 趋势，看不到你的随记原文。" +
			"你可以随时导出或删除全部记录；删除后只保留匿名计数。",
		"steps": []string{"学校（可跳过）", "专业 / 学位 / 毕业时间", "国际学生？目标方向（可不知道）", "隐私说明"},
	})
}

/* ---------- onboarding / profile ---------- */

func (s *Server) handleStudentOnboarding(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req student.OnboardingRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	p, err := s.Student.Onboard(acc.ID, req)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	s.track(acc.ID, "student", "onboarding_completed", map[string]any{"major": p.Major, "grad_year": p.GradYear})
	WriteJSON(w, http.StatusOK, map[string]any{"profile": p, "account_mode": "student"})
}

func (s *Server) handleStudentProfileGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	p, err := s.Student.GetProfile(acc.ID)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"profile": p, "mode": s.Student.Mode(acc.ID), "exists": p != nil,
		"plan": s.Student.Plan(acc.ID),
	})
}

func (s *Server) handleStudentProfilePut(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var patch map[string]any
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	p, err := s.Student.UpdateProfile(acc.ID, patch)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"profile": p})
}

/* ---------- home / timeline ---------- */

func (s *Server) handleStudentHome(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	home, err := s.Student.Home(acc.ID)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, home)
}

func (s *Server) handleStudentTimeline(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	nodes, err := s.Student.Timeline(acc.ID)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"nodes": nodes, "note": "学期窗口制：deadline 只到学期，不编具体日期"})
}

/* ---------- directions ---------- */

func (s *Server) handleStudentDirections(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	// ai=1：尝试 S51 v5 学生模式增强；未配置模型/调用失败自动回落确定性引擎（ai_used=false）
	if r.URL.Query().Get("ai") == "1" {
		d, _, err := s.Student.DirectionsWithLLM(r.Context(), acc.ID)
		if err != nil {
			writeStudentErr(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, d)
		return
	}
	d, err := s.Student.Directions(acc.ID)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, d)
}

func (s *Server) handleStudentResolve(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Direction string `json:"direction"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	// 方向重匹配走额度（free 1/90 天）——只在「重新探索」时扣，首次选择不扣
	if s.Student.SelectedDirection(acc.ID) != "" {
		if err := s.Student.CheckQuota(acc.ID, student.FeatureDirection); err != nil {
			writeStudentErr(w, err)
			return
		}
		res, err := s.Student.Resolve(acc.ID, req.Direction)
		if err != nil {
			writeStudentErr(w, err)
			return
		}
		_, _ = s.Student.Consume(acc.ID, student.FeatureDirection)
		s.track(acc.ID, "student", "feature_used", map[string]any{"feature": "direction", "direction": req.Direction, "rematch": true})
		WriteJSON(w, http.StatusOK, res)
		return
	}
	res, err := s.Student.Resolve(acc.ID, req.Direction)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	s.track(acc.ID, "student", "feature_used", map[string]any{"feature": "direction", "direction": req.Direction})
	WriteJSON(w, http.StatusOK, res)
}

/* ---------- paths ---------- */

func (s *Server) handleStudentPaths(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	direction := r.URL.Query().Get("direction")
	p, err := s.Student.Path(acc.ID, direction)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, p)
}

func (s *Server) handleStudentPlans(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	items, err := s.Student.Plans(acc.ID)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleStudentPlanAdd(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Direction  string `json:"direction"`
		Title      string `json:"title"`
		Evidence   string `json:"evidence"`
		Deadline   string `json:"deadline"`
		SourceKind string `json:"source_kind"`
		SourceRef  string `json:"source_ref"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	id, err := s.Student.AddPlan(acc.ID, req.Direction, req.Title, req.Evidence, req.Deadline, req.SourceKind, req.SourceRef)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"id": id})
}

/* ---------- brag / 活动教练 ---------- */

func (s *Server) handleStudentBrags(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	b, err := s.Student.ListBrags(acc.ID, 50)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"items": b, "note": "只有你能看到原文；学校 Console 永远拿不到这些文本"})
}

func (s *Server) handleStudentBragCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req student.BragRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	b, err := s.Student.CreateBrag(acc.ID, req)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	s.track(acc.ID, "student", "brag_created", map[string]any{"has_evidence": b.HasEvidence})
	// v9.15.3 §10.3/§10.9.2：学生记一条 = 真实使用 brag 功能（同时落 brag_created 与 feature_used）。
	s.track(acc.ID, "student", "feature_used", map[string]any{"feature": "brag"})
	WriteJSON(w, http.StatusOK, b)
}

func (s *Server) handleStudentActivityAdvice(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req student.AdviceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	adv, err := s.Student.ActivityAdvice(r.Context(), acc.ID, req)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, adv)
}

/* ---------- 学生简历 ---------- */

func (s *Server) handleStudentResume(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	res, err := s.Student.Resume(acc.ID)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	courses, _ := s.Student.SuggestCourses(acc.ID)
	WriteJSON(w, http.StatusOK, map[string]any{"resume": res, "course_suggestion": courses,
		"templates_note": "复用 20 套 ATS 单栏模板；Free 版 5 套"})
}

func (s *Server) handleStudentEducation(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var ed student.EducationDetails
	if err := json.NewDecoder(r.Body).Decode(&ed); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	res, err := s.Student.SaveEducation(acc.ID, ed)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	// v9.15.3 §10.9.2：保存学生简历教育信息 = 真实使用 resume 功能（不调 LLM）。
	s.track(acc.ID, "student", "feature_used", map[string]any{"feature": "resume"})
	WriteJSON(w, http.StatusOK, res)
}

func (s *Server) handleStudentActivities(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Activities []student.StudentActivity `json:"activities"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	res, err := s.Student.SaveActivities(acc.ID, req.Activities)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

func (s *Server) handleStudentCourseSuggestion(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if err := s.Student.CheckQuota(acc.ID, student.FeatureCourseTips); err != nil {
		writeStudentErr(w, err)
		return
	}
	cs, err := s.Student.SuggestCourses(acc.ID)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	_, _ = s.Student.Consume(acc.ID, student.FeatureCourseTips)
	WriteJSON(w, http.StatusOK, map[string]any{"suggestion": cs,
		"note": "只建议，不覆盖；应用前必须由你确认（requires_confirmation=true）"})
}

func (s *Server) handleStudentCourseApply(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Courses []string `json:"courses"`
		Confirm bool     `json:"confirm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	if !req.Confirm {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "需要 confirm=true：课程不会被静默覆盖")
		return
	}
	res, err := s.Student.ApplyCourses(acc.ID, req.Courses)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

func (s *Server) handleStudentResumeExport(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Format string `json:"format"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if err := s.Student.CheckQuota(acc.ID, student.FeatureExport); err != nil {
		writeStudentErr(w, err)
		return
	}
	st, err := s.Student.Consume(acc.ID, student.FeatureExport)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	s.Student.TrackExport(acc.ID, orStr(req.Format, "pdf"))
	s.track(acc.ID, "student", "resume_exported", map[string]any{"format": orStr(req.Format, "pdf")})
	WriteJSON(w, http.StatusOK, map[string]any{
		"allowed": true, "format": orStr(req.Format, "pdf"), "quota": st,
		"note": "PDF/DOCX 由客户端本地渲染（复用现有 ATS 模板与 CJK 字体）；服务端只记账与校验额度。",
	})
}

/* ---------- Career Record / 分享 ---------- */

func (s *Server) handleStudentRecord(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	rec, err := s.Student.Record(acc.ID)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, rec)
}

func (s *Server) handleStudentRecordExport(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	format := strings.ToLower(r.URL.Query().Get("format"))
	if format == "" {
		format = "json"
	}
	rec, err := s.Student.Record(acc.ID)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	switch format {
	case "json":
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="career-record.json"`)
		b, _ := json.MarshalIndent(rec, "", "  ")
		_, _ = w.Write(b)
	case "md", "markdown":
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="career-record.md"`)
		_, _ = w.Write([]byte(rec.Markdown()))
	case "pdf":
		// 服务端 PDF 仅英文（Helvetica）；中文版由 iOS 渲染（CJK 字体已修）
		doc := pdfdoc.New("Career Record (Student Edition)")
		doc.Sub("Generated " + rec.ExportedAt + " · schema " + rec.SchemaVersion)
		doc.Section("Profile")
		if rec.Profile != nil {
			doc.KV("Major", rec.Profile.Major)
			doc.KV("Degree", rec.Profile.Degree)
			doc.KV("Graduation", fmt.Sprintf("%d %s", rec.Profile.GradYear, rec.Profile.GradTerm))
			doc.KV("Direction", orStr(rec.Profile.TargetDirection, "(undecided)"))
			doc.KV("School", orStr(rec.Profile.SchoolName, "(not linked)"))
		}
		doc.Section("Education")
		doc.KV("School", orStr(rec.Education.School, "-"))
		doc.KV("GPA", orStr(rec.Education.GPA, "-"))
		doc.KV("Major GPA", orStr(rec.Education.MajorGPA, "-"))
		doc.KV("Courses", strings.Join(rec.Education.RelevantCoursework, ", "))
		doc.Section("Activities & Leadership")
		for _, a := range rec.Activities {
			doc.Line(fmt.Sprintf("- %s | %s | %s | %s", a.Organization, a.Role, a.Dates, a.Impact))
		}
		doc.Section("Evidence (brags)")
		for _, b := range rec.Brags {
			doc.Line(fmt.Sprintf("[%s] %s", b.OccurredAt, b.Text))
		}
		doc.Section("Timeline")
		for _, ev := range rec.Events {
			doc.Line(fmt.Sprintf("%s | %s | %s", ev.At, ev.Title, ev.Summary))
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="career-record.pdf"`)
		_, _ = w.Write(doc.Bytes())
	default:
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "format 只支持 json|md|pdf")
	}
}

func (s *Server) handleStudentDeleteData(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Confirm bool   `json:"confirm"`
		Reason  string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if !req.Confirm {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "需要 confirm=true：删除后明细不可恢复（保留匿名计数）")
		return
	}
	out, err := s.Student.DeleteData(acc.ID)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	s.track(acc.ID, "student", "data_deleted", map[string]any{"feature": "privacy", "scope": "student_data"})
	WriteJSON(w, http.StatusOK, map[string]any{"deleted": out,
		"note": "明细已删除；聚合只保留匿名计数（学校合同终止不影响你的账户）", "reason": req.Reason})
}

func (s *Server) handleStudentOutcome(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Term     string `json:"term"`
		Type     string `json:"type"`
		Employer string `json:"employer"`
		Role     string `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	o, err := s.Student.SaveOutcome(acc.ID, req.Term, req.Type, req.Employer, req.Role)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"outcome": o, "note": "自报数据：标记 self_reported，不伪造 verified"})
}

func (s *Server) handleStudentShareCard(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Kind string `json:"kind"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	card, err := s.Student.CreateShareCard(acc.ID, req.Kind)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, card)
}

func (s *Server) handleStudentPublicShare(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	card, err := s.Student.PublicShareCard(slug)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, card)
}

func (s *Server) handleStudentReferral(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	ref, err := s.Student.MyReferral(acc.ID)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, ref)
}

func (s *Server) handleStudentReferralRedeem(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	ref, err := s.Student.RedeemReferral(acc.ID, req.Code)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	s.track(acc.ID, "student", "referral_accepted", map[string]any{"feature": "referral", "code": req.Code})
	WriteJSON(w, http.StatusOK, ref)
}

func (s *Server) handleStudentOrgCode(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	out, err := s.Student.RedeemOrgCode(acc.ID, req.Code)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleApplications(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	items, err := s.Student.ListApplications(acc.ID)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	cl, _ := s.Student.Checklist(acc.ID)
	WriteJSON(w, http.StatusOK, map[string]any{"applications": items, "count": len(items), "checklist": cl,
		"note": "只记录你自己的投递；不会自动投递、不会登录招聘平台"})
}

func (s *Server) handleApplicationCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var in student.ApplicationInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	a, err := s.Student.CreateApplication(acc.ID, in)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, a)
}

func (s *Server) handleApplicationPatch(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var p student.ApplicationPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	a, err := s.Student.UpdateApplication(acc.ID, r.PathValue("id"), p)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, a)
}

func (s *Server) handleApplicationDelete(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if err := s.Student.DeleteApplication(acc.ID, r.PathValue("id")); err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleApplyChecklist(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	cl, err := s.Student.Checklist(acc.ID)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, cl)
}

func (s *Server) handleStudentClaimInvite(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Code) == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "code 必填")
		return
	}
	out, err := s.School.ClaimInvite(acc.ID, req.Code)
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminReferrals(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
		limit = v
	}
	rows, sum, err := s.Student.ListReferrals(r.URL.Query().Get("status"), limit)
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "读取推荐对账失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"rows": rows, "summary": sum})
}

func (s *Server) handleVerificationInfo(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	WriteJSON(w, http.StatusOK, s.Student.VerificationInfo(acc.ID))
}

func (s *Server) handleVerificationStart(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	out, err := s.Student.StartVerification(acc.ID, req.Email)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleVerificationConfirm(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Email string `json:"email"`
		Code  string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	st, err := s.Student.ConfirmVerification(acc.ID, req.Email, req.Code)
	if err != nil {
		writeStudentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleStudentEntitlements(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	WriteJSON(w, http.StatusOK, s.Student.EntitlementsView(acc.ID))
}

func orStr(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
