// school_routes.go — 学校 Console Lite：API（/api/school/:id/*）+ 页面（/school/:id/*）。
// 鉴权：school_admins token（Bearer 或 HttpOnly cookie）；租户隔离在 EnsureTenant 强制。
package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"pivotpath/server/internal/pdfdoc"
	"pivotpath/server/internal/school"
)

const schoolCookie = "pp_school"

func (s *Server) routesSchool() {
	m := s.mux
	// 页面
	m.HandleFunc("GET /school", s.handleSchoolLoginPage)
	m.HandleFunc("GET /school/login", s.handleSchoolLoginPage)
	m.HandleFunc("POST /school/login", s.handleSchoolLoginSubmit)
	m.HandleFunc("GET /school/logout", s.handleSchoolLogout)
	m.HandleFunc("GET /school/{id}/overview", s.handleConsolePage("overview"))
	m.HandleFunc("GET /school/{id}/students", s.handleConsolePage("students"))
	m.HandleFunc("GET /school/{id}/reports", s.handleConsolePage("reports"))
	m.HandleFunc("GET /school/{id}/content", s.handleConsolePage("content"))
	m.HandleFunc("GET /school/{id}/settings", s.handleConsolePage("settings"))
	m.HandleFunc("POST /school/{id}/content/activity", s.handleConsoleActivityCreate)
	m.HandleFunc("POST /school/{id}/content/path", s.handleConsolePathCreate)
	m.HandleFunc("POST /school/{id}/settings", s.handleConsoleSettingsUpdate)
	// API（机读 + 导出）
	m.HandleFunc("GET /api/school/{id}/overview", s.handleSchoolOverviewAPI)
	m.HandleFunc("GET /api/school/{id}/students", s.handleSchoolStudentsAPI)
	m.HandleFunc("GET /api/school/{id}/report.csv", s.handleSchoolCSV)
	m.HandleFunc("GET /api/school/{id}/report.pdf", s.handleSchoolPDF)
	m.HandleFunc("GET /api/school/{id}/metrics", s.handleSchoolMetrics)
	m.HandleFunc("GET /api/school/{id}/paths", s.handleSchoolPaths)
	m.HandleFunc("POST /api/school/{id}/paths", s.handleSchoolPathCreate)
	m.HandleFunc("GET /api/school/{id}/activities", s.handleSchoolActivities)
	m.HandleFunc("POST /api/school/{id}/activities", s.handleSchoolActivityCreate)
	m.HandleFunc("GET /api/school/{id}/settings", s.handleSchoolSettings)
	m.HandleFunc("PUT /api/school/{id}/settings", s.handleSchoolSettingsUpdate)
	m.HandleFunc("GET /api/school/me", s.handleSchoolMe)
	// v6.14 名单导入（CSV）→ 一人一码；学生认领见 student_routes
	m.HandleFunc("POST /api/school/{id}/roster/import", s.handleSchoolRosterImport)
	m.HandleFunc("GET /api/school/{id}/roster", s.handleSchoolRosterList)
	m.HandleFunc("GET /school/{id}/roster", s.handleConsolePage("roster"))
	m.HandleFunc("POST /school/{id}/roster/import", s.handleConsoleRosterImport)
	m.HandleFunc("GET /school/{id}/roster.csv", s.handleConsoleRosterCSV)
}

/* ---------- 鉴权 ---------- */

func (s *Server) schoolAdmin(r *http.Request) (*school.Admin, error) {
	tok := ""
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		tok = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	}
	if tok == "" {
		if c, err := r.Cookie(schoolCookie); err == nil {
			tok = c.Value
		}
	}
	return s.School.Authenticate(tok)
}

// schoolAdminFor 鉴权 + 租户校验（失败时写信封并返回 nil）。
func (s *Server) schoolAdminFor(w http.ResponseWriter, r *http.Request) (*school.Admin, bool) {
	ad, err := s.schoolAdmin(r)
	if err != nil {
		WriteErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "Console 登录凭据无效或缺失")
		return nil, false
	}
	if err := school.EnsureTenant(ad, r.PathValue("id")); err != nil {
		WriteErr(w, http.StatusForbidden, "TENANT_DENIED", "无权访问该学校数据（租户隔离）")
		return nil, false
	}
	return ad, true
}

func (s *Server) handleConsoleRosterImport(w http.ResponseWriter, r *http.Request) {
	ad, err := s.schoolAdmin(r)
	if err != nil {
		http.Redirect(w, r, "/school/login", http.StatusFound)
		return
	}
	schoolID := r.PathValue("id")
	if school.EnsureTenant(ad, schoolID) != nil {
		http.Error(w, "403 TENANT_DENIED", http.StatusForbidden)
		return
	}
	_ = r.ParseForm()
	res, err := s.School.ImportRoster(schoolID, r.FormValue("csv"))
	if err != nil {
		http.Redirect(w, r, "/school/"+schoolID+"/roster?err="+url.QueryEscape(err.Error()), http.StatusFound)
		return
	}
	http.Redirect(w, r, "/school/"+schoolID+"/roster?ok="+strconv.Itoa(res.Imported), http.StatusFound)
}

func (s *Server) handleConsoleRosterCSV(w http.ResponseWriter, r *http.Request) {
	ad, err := s.schoolAdmin(r)
	if err != nil {
		http.Redirect(w, r, "/school/login", http.StatusFound)
		return
	}
	schoolID := r.PathValue("id")
	if school.EnsureTenant(ad, schoolID) != nil {
		http.Error(w, "403 TENANT_DENIED", http.StatusForbidden)
		return
	}
	rows, err := s.School.ListInvites(schoolID, 0)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="roster-`+schoolID+`.csv"`)
	var b strings.Builder
	b.WriteString("email_masked,major,grad_year,cohort,code,status\n")
	for _, x := range rows {
		b.WriteString(strings.Join([]string{x.Email, x.Major, strconv.Itoa(x.GradYear), x.Cohort, x.Code, x.Status}, ","))
		b.WriteString("\n")
	}
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) handleSchoolRosterImport(w http.ResponseWriter, r *http.Request) {
	ad, err := s.schoolAdmin(r)
	if err != nil {
		WriteErr(w, http.StatusUnauthorized, CodeUnauthorized, "学校管理员未登录")
		return
	}
	if ad.SchoolID != r.PathValue("id") {
		WriteErr(w, http.StatusForbidden, CodeForbidden, "无权访问该学校")
		return
	}
	var req struct {
		CSV string `json:"csv"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.CSV) == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 csv 内容（列：email,major,grad_year,cohort）")
		return
	}
	res, err := s.School.ImportRoster(ad.SchoolID, req.CSV)
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

func (s *Server) handleSchoolRosterList(w http.ResponseWriter, r *http.Request) {
	ad, err := s.schoolAdmin(r)
	if err != nil {
		WriteErr(w, http.StatusUnauthorized, CodeUnauthorized, "学校管理员未登录")
		return
	}
	if ad.SchoolID != r.PathValue("id") {
		WriteErr(w, http.StatusForbidden, CodeForbidden, "无权访问该学校")
		return
	}
	rows, err := s.School.ListInvites(ad.SchoolID, 0)
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "读取名单失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"rows": rows, "count": len(rows)})
}

func (s *Server) handleSchoolMe(w http.ResponseWriter, r *http.Request) {
	ad, err := s.schoolAdmin(r)
	if err != nil {
		WriteErr(w, http.StatusUnauthorized, "UNAUTHORIZED", "Console 登录凭据无效或缺失")
		return
	}
	WriteJSON(w, http.StatusOK, ad)
}

/* ---------- API ---------- */

func (s *Server) writeSchoolErr(w http.ResponseWriter, err error) {
	if code, msg, ok := school.AsErr(err); ok {
		status := http.StatusBadRequest
		switch code {
		case "UNAUTHORIZED":
			status = http.StatusUnauthorized
		case "TENANT_DENIED":
			status = http.StatusForbidden
		case "NOT_FOUND":
			status = http.StatusNotFound
		}
		WriteErr(w, status, code, msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
}

func (s *Server) handleSchoolOverviewAPI(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.schoolAdminFor(w, r); !ok {
		return
	}
	o, err := s.School.Overview(r.PathValue("id"), r.URL.Query().Get("term"))
	if err != nil {
		s.writeSchoolErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, o)
}

func (s *Server) handleSchoolStudentsAPI(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.schoolAdminFor(w, r); !ok {
		return
	}
	rows, err := s.School.Students(r.PathValue("id"), r.URL.Query().Get("risk"), r.URL.Query().Get("major"))
	if err != nil {
		s.writeSchoolErr(w, err)
		return
	}
	school.SortRowsByRisk(rows)
	WriteJSON(w, http.StatusOK, map[string]any{
		"students": rows, "count": len(rows),
		"privacy": "aggregate/flag only; no brag text, no resume full text, no names or emails",
	})
}

func (s *Server) handleSchoolCSV(w http.ResponseWriter, r *http.Request) {
	ad, ok := s.schoolAdminFor(w, r)
	if !ok {
		return
	}
	data, err := s.School.CSV(ad.SchoolID)
	if err != nil {
		s.writeSchoolErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="cohort-report.csv"`)
	_, _ = w.Write(data)
}

func (s *Server) handleSchoolPDF(w http.ResponseWriter, r *http.Request) {
	ad, ok := s.schoolAdminFor(w, r)
	if !ok {
		return
	}
	o, err := s.School.Overview(ad.SchoolID, "")
	if err != nil {
		s.writeSchoolErr(w, err)
		return
	}
	doc := pdfdoc.New("Career Center Cohort Report")
	doc.Sub("School: " + o.SchoolName + "  |  Generated: " + o.GeneratedAt)
	if o.Demo {
		doc.Sub("DEMO DATA - not a real cohort statistic")
	}
	doc.Rule()
	doc.Section("Engagement")
	doc.KV("Invited students", fmt.Sprint(o.Invited))
	doc.KV("Activated", fmt.Sprintf("%d (%.1f%%)", o.Activated, o.ActivationRate))
	doc.KV("Weekly active", fmt.Sprint(o.WeeklyActive))
	doc.KV("Brags recorded", fmt.Sprintf("%d (%.2f per active student)", o.BragTotal, o.BragPerStudent))
	doc.Section("Readiness")
	doc.KV("Resume completion", fmt.Sprintf("%.1f%%", o.ResumeRate))
	doc.KV("Interview completion", fmt.Sprintf("%.1f%%", o.InterviewRate))
	doc.KV("Direction selected", fmt.Sprintf("%.1f%%", o.DirectionRate))
	doc.KV("At-risk students", fmt.Sprint(o.AtRisk))
	doc.Section("By major")
	rows := make([][]string, 0, len(o.ByMajor))
	for _, m := range o.ByMajor {
		dirPct := "sample<10"
		resPct := "sample<10"
		if m.Activated >= 10 {
			dirPct = fmt.Sprintf("%.1f%%", m.DirectionPct)
			resPct = fmt.Sprintf("%.1f%%", m.ResumePct)
		}
		rows = append(rows, []string{m.Major, fmt.Sprint(m.Students), fmt.Sprint(m.Activated), fmt.Sprint(m.BragTotal), dirPct, resPct})
	}
	doc.Table([]string{"Major", "Students", "Activated", "Brags", "Direction", "Resume"}, rows)
	doc.Rule()
	doc.Sub("Definitions: see metric dictionary (Console > Reports). Aggregates only; no student PII.")
	doc.Sub("Sample rule: percentages are hidden when a cohort has fewer than 10 activated students.")
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `attachment; filename="cohort-report.pdf"`)
	_, _ = w.Write(doc.Bytes())
}

func (s *Server) handleSchoolMetrics(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.schoolAdminFor(w, r); !ok {
		return
	}
	defs, err := s.School.MetricDefs()
	if err != nil {
		s.writeSchoolErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"metrics": defs})
}

func (s *Server) handleSchoolPaths(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.schoolAdminFor(w, r); !ok {
		return
	}
	items, err := s.School.Paths(r.PathValue("id"))
	if err != nil {
		s.writeSchoolErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"paths": items})
}

func (s *Server) handleSchoolPathCreate(w http.ResponseWriter, r *http.Request) {
	ad, ok := s.schoolAdminFor(w, r)
	if !ok {
		return
	}
	var p school.SchoolPath
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	out, err := s.School.CreatePath(ad.SchoolID, p, ad.Email)
	if err != nil {
		s.writeSchoolErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleSchoolActivities(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.schoolAdminFor(w, r); !ok {
		return
	}
	items, err := s.School.Activities(r.PathValue("id"))
	if err != nil {
		s.writeSchoolErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"activities": items})
}

func (s *Server) handleSchoolActivityCreate(w http.ResponseWriter, r *http.Request) {
	ad, ok := s.schoolAdminFor(w, r)
	if !ok {
		return
	}
	var a school.Activity
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	out, err := s.School.CreateActivity(ad.SchoolID, a, ad.Email)
	if err != nil {
		s.writeSchoolErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleSchoolSettings(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.schoolAdminFor(w, r); !ok {
		return
	}
	v, err := s.School.Settings(r.PathValue("id"))
	if err != nil {
		s.writeSchoolErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleSchoolSettingsUpdate(w http.ResponseWriter, r *http.Request) {
	ad, ok := s.schoolAdminFor(w, r)
	if !ok {
		return
	}
	var patch map[string]any
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	v, err := s.School.UpdateSettings(ad.SchoolID, patch, ad.Email)
	if err != nil {
		s.writeSchoolErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

/* ---------- 页面 ---------- */

type consolePage struct {
	Admin        *school.Admin
	Tab          string
	Title        string
	BodyHTML     template.HTML
	Flash        string
	Overview     *school.Overview
	Students     []school.StudentRow
	Majors       []string
	Metrics      []map[string]string
	Activities   []school.Activity
	Paths        []school.SchoolPath
	Settings     map[string]any
	SettingRows  []kv
	BrandColor   string
	Term         string
	RiskFilter   string
	MajorFilter  string
	VerifiedOnly bool
	Invites      []school.InviteRow
	RosterMsg    string
	RosterErr    string
	MaxActive    int
	MaxBrags     int
}

type kv struct{ K, V string }

func (s *Server) renderConsole(w http.ResponseWriter, tab string, data *consolePage) {
	var body bytes.Buffer
	if err := consoleTmpl.ExecuteTemplate(&body, tab, data); err != nil {
		http.Error(w, "render: "+err.Error(), http.StatusInternalServerError)
		return
	}
	data.Tab = tab
	data.BodyHTML = template.HTML(body.String()) // 模板内部生成，非用户输入
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if err := consoleTmpl.ExecuteTemplate(w, "layout", data); err != nil {
		http.Error(w, "layout: "+err.Error(), http.StatusInternalServerError)
	}
}

func (s *Server) handleSchoolLoginPage(w http.ResponseWriter, r *http.Request) {
	s.renderConsole(w, "login", &consolePage{Title: "Sign in"})
}

func (s *Server) handleSchoolLoginSubmit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/school/login", http.StatusFound)
		return
	}
	tok := strings.TrimSpace(r.FormValue("token"))
	ad, err := s.School.Authenticate(tok)
	if err != nil {
		s.renderConsole(w, "login", &consolePage{Title: "Sign in", Flash: "Token 无效：请检查 school_admins 里的 demo token 或联系平台管理员。"})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: schoolCookie, Value: tok, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
		MaxAge: 8 * 60 * 60,
	})
	http.Redirect(w, r, "/school/"+ad.SchoolID+"/overview", http.StatusFound)
}

func (s *Server) handleSchoolLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: schoolCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	http.Redirect(w, r, "/school/login", http.StatusFound)
}

// handleConsolePage 页面壳：鉴权失败跳登录；租户错配 403 页。
func (s *Server) handleConsolePage(tab string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		schoolID := r.PathValue("id")
		ad, err := s.schoolAdmin(r)
		if err != nil {
			http.Redirect(w, r, "/school/login", http.StatusFound)
			return
		}
		if school.EnsureTenant(ad, schoolID) != nil {
			http.Error(w, "403 TENANT_DENIED: this account cannot access another school's data.", http.StatusForbidden)
			return
		}
		page := &consolePage{Admin: ad, Title: strings.Title(tab)}
		switch tab {
		case "overview":
			o, err := s.School.Overview(schoolID, r.URL.Query().Get("term"))
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			page.Overview = o
			for _, t := range o.Trend {
				if t.Active > page.MaxActive {
					page.MaxActive = t.Active
				}
				if t.Brags > page.MaxBrags {
					page.MaxBrags = t.Brags
				}
			}
		case "students":
			major := r.URL.Query().Get("major")
			risk := r.URL.Query().Get("risk")
			verifiedOnly := r.URL.Query().Get("verified") == "1"
			page.VerifiedOnly = verifiedOnly
			rows, err := s.School.StudentsFiltered(schoolID, risk, major, verifiedOnly)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			school.SortRowsByRisk(rows)
			page.Students = rows
			page.RiskFilter, page.MajorFilter = risk, major
			page.Majors = majorOptions(rows, s)
		case "reports":
			defs, _ := s.School.MetricDefs()
			page.Metrics = defs
		case "content":
			acts, _ := s.School.Activities(schoolID)
			paths, _ := s.School.Paths(schoolID)
			page.Activities, page.Paths = acts, paths
		case "roster":
			rows, err := s.School.ListInvites(schoolID, 0)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			page.Invites = rows
			if n := r.URL.Query().Get("ok"); n != "" {
				page.RosterMsg = "Imported " + n + " rows."
			}
			if e := r.URL.Query().Get("err"); e != "" {
				page.RosterErr = e
			}
		case "settings":
			st, err := s.School.Settings(schoolID)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			page.Settings = st
			page.SettingRows = settingsRows(st)
			page.BrandColor, _ = st["brand_color"].(string)
			page.Term, _ = st["term"].(string)
		}
		s.renderConsole(w, tab, page)
	}
}

func majorOptions(rows []school.StudentRow, s *Server) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range rows {
		if !seen[r.Major] {
			seen[r.Major] = true
			out = append(out, r.Major)
		}
	}
	return out
}

func settingsRows(st map[string]any) []kv {
	keys := make([]string, 0, len(st))
	for k := range st {
		keys = append(keys, k)
	}
	// 稳定排序
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	out := make([]kv, 0, len(keys))
	for _, k := range keys {
		out = append(out, kv{K: k, V: fmt.Sprint(st[k])})
	}
	return out
}

func (s *Server) handleConsoleActivityCreate(w http.ResponseWriter, r *http.Request) {
	ad, err := s.schoolAdmin(r)
	if err != nil {
		http.Redirect(w, r, "/school/login", http.StatusFound)
		return
	}
	id := r.PathValue("id")
	if school.EnsureTenant(ad, id) != nil {
		http.Error(w, "403 TENANT_DENIED", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/school/"+id+"/content", http.StatusFound)
		return
	}
	a := school.Activity{
		Title:           strings.TrimSpace(r.FormValue("title")),
		Type:            r.FormValue("type"),
		Deadline:        strings.TrimSpace(r.FormValue("deadline")),
		Status:          "draft",
		EvidencePrompts: splitCSV(r.FormValue("evidence")),
	}
	if r.FormValue("publish") == "1" {
		a.Status = "published"
	}
	if _, err := s.School.CreateActivity(id, a, ad.Email); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/school/"+id+"/content", http.StatusFound)
}

func (s *Server) handleConsolePathCreate(w http.ResponseWriter, r *http.Request) {
	ad, err := s.schoolAdmin(r)
	if err != nil {
		http.Redirect(w, r, "/school/login", http.StatusFound)
		return
	}
	id := r.PathValue("id")
	if school.EnsureTenant(ad, id) != nil {
		http.Error(w, "403 TENANT_DENIED", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/school/"+id+"/content", http.StatusFound)
		return
	}
	n, _ := strconv.Atoi(r.FormValue("sample_size"))
	p := school.SchoolPath{
		Major: r.FormValue("major"), Direction: r.FormValue("direction"),
		SampleSize: n, Confidence: r.FormValue("confidence"), Source: "school_survey",
		Milestones: []any{},
	}
	if _, err := s.School.CreatePath(id, p, ad.Email); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/school/"+id+"/content", http.StatusFound)
}

func (s *Server) handleConsoleSettingsUpdate(w http.ResponseWriter, r *http.Request) {
	ad, err := s.schoolAdmin(r)
	if err != nil {
		http.Redirect(w, r, "/school/login", http.StatusFound)
		return
	}
	id := r.PathValue("id")
	if school.EnsureTenant(ad, id) != nil {
		http.Error(w, "403 TENANT_DENIED", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/school/"+id+"/settings", http.StatusFound)
		return
	}
	patch := map[string]any{}
	if v := r.FormValue("brand_color"); v != "" {
		patch["brand_color"] = v
	}
	if v := r.FormValue("term"); v != "" {
		patch["term"] = v
	}
	if _, err := s.School.UpdateSettings(id, patch, ad.Email); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/school/"+id+"/settings", http.StatusFound)
}

func splitCSV(s string) []string {
	out := []string{}
	for _, part := range strings.Split(s, ",") {
		p := strings.TrimSpace(part)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

var _ = time.Now
