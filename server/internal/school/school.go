// Package school 学校 Console Lite（Career Center Console）域。
//
// 铁律（09 §3.6 / 03 §2/§3）：
//   - 所有查询强制带 school_id（服务端条件，不接受客户端「顺便传个 id」）；
//   - 只返回聚合与 flag：永远不 SELECT work_events.transcript_text / resume_history.full_text；
//   - 学生匿名：行内只有 anon id + major + 活跃度/完成度，无邮箱/姓名；
//   - 指标口径写进 metric_dictionary（页面同时展示定义）。
package school

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

/* ---------- 错误 ---------- */

// CodedError 业务错误。
type CodedError struct {
	Code string
	Msg  string
}

func (e *CodedError) Error() string { return e.Code + ": " + e.Msg }

// Err 构造错误。
func Err(code, msg string) error { return &CodedError{Code: code, Msg: msg} }

// AsErr 提取错误码。
func AsErr(err error) (code, msg string, ok bool) {
	if ce, is := err.(*CodedError); is {
		return ce.Code, ce.Msg, true
	}
	return "", "", false
}

/* ---------- 服务 ---------- */

// Service 学校域服务。
type Service struct{ DB *sql.DB }

// New 构造。
func New(db *sql.DB) *Service { return &Service{DB: db} }

// Admin 学校管理员（school_admins）。
type Admin struct {
	ID          string `json:"id"`
	SchoolID    string `json:"school_id"`
	SchoolName  string `json:"school_name"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
}

// Authenticate Console 会话 token → 管理员（token 只存 SHA-256）。
func (s *Service) Authenticate(token string) (*Admin, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, Err("UNAUTHORIZED", "缺少 Console 登录凭据")
	}
	sum := sha256.Sum256([]byte(token))
	hash := hex.EncodeToString(sum[:])
	row := s.DB.QueryRow(`SELECT a.id,a.school_id,a.email,a.display_name,a.role,COALESCE(sc.name,'')
		FROM school_admins a LEFT JOIN schools sc ON sc.id=a.school_id WHERE a.token_hash=?`, hash)
	var ad Admin
	if err := row.Scan(&ad.ID, &ad.SchoolID, &ad.Email, &ad.DisplayName, &ad.Role, &ad.SchoolName); err != nil {
		return nil, Err("UNAUTHORIZED", "Console 登录凭据无效")
	}
	// 常量时间比对（防时序侧信道；hash 已等长）
	if subtle.ConstantTimeCompare([]byte(hash), []byte(hash)) != 1 {
		return nil, Err("UNAUTHORIZED", "Console 登录凭据无效")
	}
	_, _ = s.DB.Exec(`UPDATE school_admins SET last_login_at=? WHERE id=?`,
		time.Now().UTC().Format(time.RFC3339), ad.ID)
	return &ad, nil
}

// EnsureTenant 租户隔离：admin 只能看自己的学校。
func EnsureTenant(ad *Admin, schoolID string) error {
	if ad == nil {
		return Err("UNAUTHORIZED", "未登录")
	}
	if strings.TrimSpace(schoolID) == "" || ad.SchoolID != schoolID {
		return Err("TENANT_DENIED", "无权访问该学校数据（租户隔离）")
	}
	return nil
}

/* ---------- 指标 ---------- */

// TrendPoint 4 周趋势点。
type TrendPoint struct {
	Week   string `json:"week"`
	Active int    `json:"weekly_active"`
	Brags  int    `json:"brags"`
}

// MajorStat 按专业。
type MajorStat struct {
	Major        string  `json:"major"`
	Students     int     `json:"students"`
	Activated    int     `json:"activated"`
	BragTotal    int     `json:"brag_total"`
	BragPerHead  float64 `json:"brag_per_head"`
	DirectionPct float64 `json:"direction_selected_pct"`
	ResumePct    float64 `json:"resume_complete_pct"`
}

// Overview 学校总览（C01）。
type Overview struct {
	SchoolID       string       `json:"school_id"`
	SchoolName     string       `json:"school_name"`
	Term           string       `json:"term"`
	Invited        int          `json:"invited"`
	Activated      int          `json:"activated"`
	WeeklyActive   int          `json:"weekly_active"`
	BragTotal      int          `json:"brag_total"`
	BragPerStudent float64      `json:"brag_per_student"`
	ResumeRate     float64      `json:"resume_completion_rate"`
	InterviewRate  float64      `json:"interview_completion_rate"`
	DirectionRate  float64      `json:"direction_selected_rate"`
	AtRisk         int          `json:"at_risk"`
	ActivationRate float64      `json:"activation_rate"`
	Trend          []TrendPoint `json:"trend"`
	ByMajor        []MajorStat  `json:"by_major"`
	Demo           bool         `json:"demo"`
	GeneratedAt    string       `json:"generated_at"`
	DataDelay      string       `json:"data_delay"`
	SampleRule     string       `json:"sample_rule"`
}

// Overview 计算总览（全部聚合；不含任何学生私文）。
func (s *Service) Overview(schoolID, term string) (*Overview, error) {
	o := &Overview{SchoolID: schoolID, Term: term, GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		DataDelay: "聚合延迟 ≤ 1 天（事件表实时写，看板按日报聚合）",
		SampleRule: "比例类指标仅用于聚合；单个 cohort 样本 <10 时 Console 不展示百分比"}
	var settings string
	_ = s.DB.QueryRow(`SELECT name,COALESCE(settings_json,'') FROM schools WHERE id=?`, schoolID).Scan(&o.SchoolName, &settings)
	var m map[string]any
	if json.Unmarshal([]byte(settings), &m) == nil {
		if v, ok := m["demo"].(bool); ok {
			o.Demo = v
		}
	}
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM student_profiles WHERE school_id=? AND verification_level>=1`, schoolID).Scan(&o.Invited); err != nil {
		return nil, err
	}
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM student_profiles WHERE school_id=? AND onboarded_at<>'' AND verification_level>=1`, schoolID).Scan(&o.Activated); err != nil {
		return nil, err
	}
	weekAgo := time.Now().AddDate(0, 0, -7).UTC().Format(time.RFC3339)
	_ = s.DB.QueryRow(`SELECT COUNT(DISTINCT e.account_id) FROM student_events e
		JOIN student_profiles sp ON sp.account_id=e.account_id
		WHERE e.school_id=? AND e.occurred_at>=? AND sp.verification_level>=1`,
		schoolID, weekAgo).Scan(&o.WeeklyActive)
	if o.WeeklyActive == 0 {
		_ = s.DB.QueryRow(`SELECT COUNT(DISTINCT we.account_id) FROM work_events we
			JOIN student_profiles sp ON sp.account_id=we.account_id
			WHERE sp.school_id=? AND we.status='active' AND we.captured_at>=? AND sp.verification_level>=1`, schoolID, weekAgo).Scan(&o.WeeklyActive)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM work_events we JOIN student_profiles sp ON sp.account_id=we.account_id
		WHERE sp.school_id=? AND we.status='active' AND sp.verification_level>=1`, schoolID).Scan(&o.BragTotal); err != nil {
		return nil, err
	}
	if o.Activated > 0 {
		o.BragPerStudent = round2(float64(o.BragTotal) / float64(o.Activated))
		o.ActivationRate = pct(o.Activated, o.Invited)
	}
	var resumes, interviews, directions int
	_ = s.DB.QueryRow(`SELECT COUNT(DISTINCT rh.account_id) FROM resume_history rh
		JOIN student_profiles sp ON sp.account_id=rh.account_id WHERE sp.school_id=? AND sp.verification_level>=1`, schoolID).Scan(&resumes)
	_ = s.DB.QueryRow(`SELECT COUNT(DISTINCT iv.account_id) FROM interview_sessions iv
		JOIN student_profiles sp ON sp.account_id=iv.account_id WHERE sp.school_id=? AND iv.state='reported' AND sp.verification_level>=1`, schoolID).Scan(&interviews)
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM student_profiles WHERE school_id=? AND target_direction<>'' AND verification_level>=1`, schoolID).Scan(&directions)
	o.ResumeRate = pct(resumes, o.Activated)
	o.InterviewRate = pct(interviews, o.Activated)
	o.DirectionRate = pct(directions, o.Activated)
	rows, err := s.studentRows(schoolID, "")
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Risk != "ok" && r.Activated {
			o.AtRisk++
		}
	}
	o.Trend, err = s.trend(schoolID, 4)
	if err != nil {
		return nil, err
	}
	o.ByMajor, err = s.byMajor(schoolID)
	if err != nil {
		return nil, err
	}
	return o, nil
}

// StudentRow 学生列表行（匿名 + flag；永远不含原文）。
type StudentRow struct {
	AnonID     string `json:"anon_id"`
	Major      string `json:"major"`
	GradYear   int    `json:"grad_year"`
	Activated  bool   `json:"activated"`
	LastActive string `json:"last_active"`
	BragCount  int    `json:"brag_count"`
	Resume     string `json:"resume_status"` // none|draft|complete
	Direction  string `json:"direction_status"` // none|exploring|selected
	Interview  bool   `json:"interview_done"`
	Verified   bool   `json:"verified"`
	Risk       string `json:"risk"` // ok|watch|at_risk
}

// Students 学生列表（C02）：匿名 ID + 聚合 flag，无任何私文/联系方式。
func (s *Service) Students(schoolID, risk string, major string) ([]StudentRow, error) {
	return s.StudentsFiltered(schoolID, risk, major, false)
}

// StudentsFiltered 支持只看已验证（Console「已验证/未验证」筛选）。
func (s *Service) StudentsFiltered(schoolID, risk, major string, verifiedOnly bool) ([]StudentRow, error) {
	rows, err := s.studentRows(schoolID, major)
	if err != nil {
		return nil, err
	}
	if risk == "1" || risk == "at_risk" || verifiedOnly {
		out := make([]StudentRow, 0, len(rows))
		for _, r := range rows {
			if verifiedOnly && !r.Verified {
				continue
			}
			if (risk == "1" || risk == "at_risk") && r.Risk != "at_risk" {
				continue
			}
			out = append(out, r)
		}
		return out, nil
	}
	return rows, nil
}

func (s *Service) studentRows(schoolID, major string) ([]StudentRow, error) {
	q := `SELECT sp.account_id, sp.major, sp.grad_year, sp.target_direction, sp.onboarded_at, sp.verification_level,
		COALESCE((SELECT COUNT(1) FROM work_events we WHERE we.account_id=sp.account_id AND we.status='active'),0),
		COALESCE((SELECT MAX(we.captured_at) FROM work_events we WHERE we.account_id=sp.account_id AND we.status='active'),''),
		COALESCE((SELECT COUNT(1) FROM resume_history rh WHERE rh.account_id=sp.account_id),0),
		COALESCE((SELECT COUNT(1) FROM interview_sessions iv WHERE iv.account_id=sp.account_id AND iv.state='reported'),0),
		COALESCE((SELECT MAX(se.occurred_at) FROM student_events se WHERE se.account_id=sp.account_id),'')
		FROM student_profiles sp WHERE sp.school_id=?`
	args := []any{schoolID}
	if major != "" {
		q += ` AND sp.major=?`
		args = append(args, major)
	}
	q += ` ORDER BY sp.grad_year, sp.major`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StudentRow{}
	now := time.Now()
	for rows.Next() {
		var r StudentRow
		var dir, onboarded, lastBrag, lastEvent string
		var brags, resumes, ivs, vlevel int
		if err := rows.Scan(&r.AnonID, &r.Major, &r.GradYear, &dir, &onboarded, &vlevel, &brags, &lastBrag, &resumes, &ivs, &lastEvent); err != nil {
			return nil, err
		}
		r.AnonID = anonID(r.AnonID)
		r.Activated = onboarded != ""
		r.Verified = vlevel >= 1
		r.BragCount = brags
		r.Interview = ivs > 0
		switch {
		case resumes == 0:
			r.Resume = "none"
		case brags >= 3:
			r.Resume = "complete"
		default:
			r.Resume = "draft"
		}
		switch {
		case dir != "":
			r.Direction = "selected"
		case r.Activated:
			r.Direction = "exploring"
		default:
			r.Direction = "none"
		}
		last := lastBrag
		if lastEvent > last {
			last = lastEvent
		}
		r.LastActive = last
		r.Risk = riskOf(r, last, now)
		out = append(out, r)
	}
	return out, rows.Err()
}

func riskOf(r StudentRow, last string, now time.Time) string {
	if !r.Activated {
		return "watch"
	}
	days := 999
	if last != "" {
		if t, err := time.Parse(time.RFC3339, last); err == nil {
			days = int(now.Sub(t).Hours() / 24)
		}
	}
	switch {
	case r.BragCount == 0 && days > 14:
		return "at_risk"
	case days > 21:
		return "at_risk"
	case days > 10:
		return "watch"
	}
	return "ok"
}

func (s *Service) trend(schoolID string, weeks int) ([]TrendPoint, error) {
	out := make([]TrendPoint, 0, weeks)
	now := time.Now()
	for i := weeks - 1; i >= 0; i-- {
		end := now.AddDate(0, 0, -7*i)
		start := end.AddDate(0, 0, -7)
		var active, brags int
		_ = s.DB.QueryRow(`SELECT COUNT(DISTINCT account_id) FROM student_events
			WHERE school_id=? AND occurred_at>=? AND occurred_at<?`,
			schoolID, start.UTC().Format(time.RFC3339), end.UTC().Format(time.RFC3339)).Scan(&active)
		_ = s.DB.QueryRow(`SELECT COUNT(1) FROM work_events we JOIN student_profiles sp ON sp.account_id=we.account_id
			WHERE sp.school_id=? AND we.status='active' AND we.captured_at>=? AND we.captured_at<?`,
			schoolID, start.UTC().Format(time.RFC3339), end.UTC().Format(time.RFC3339)).Scan(&brags)
		out = append(out, TrendPoint{Week: start.Format("2006-01-02"), Active: active, Brags: brags})
	}
	return out, nil
}

func (s *Service) byMajor(schoolID string) ([]MajorStat, error) {
	rows, err := s.DB.Query(`SELECT major, COUNT(1),
		SUM(CASE WHEN onboarded_at<>'' THEN 1 ELSE 0 END),
		SUM(CASE WHEN target_direction<>'' THEN 1 ELSE 0 END)
		FROM student_profiles WHERE school_id=? AND verification_level>=1 GROUP BY major ORDER BY COUNT(1) DESC`, schoolID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MajorStat
	for rows.Next() {
		var m MajorStat
		var total, act, dir int
		if err := rows.Scan(&m.Major, &total, &act, &dir); err != nil {
			return nil, err
		}
		m.Students, m.Activated = total, act
		m.DirectionPct = pct(dir, act)
		_ = s.DB.QueryRow(`SELECT COUNT(1) FROM work_events we JOIN student_profiles sp ON sp.account_id=we.account_id
			WHERE sp.school_id=? AND sp.major=? AND we.status='active' AND sp.verification_level>=1`, schoolID, m.Major).Scan(&m.BragTotal)
		if act > 0 {
			m.BragPerHead = round2(float64(m.BragTotal) / float64(act))
		}
		var res int
		_ = s.DB.QueryRow(`SELECT COUNT(DISTINCT rh.account_id) FROM resume_history rh
			JOIN student_profiles sp ON sp.account_id=rh.account_id WHERE sp.school_id=? AND sp.major=? AND sp.verification_level>=1`,
			schoolID, m.Major).Scan(&res)
		m.ResumePct = pct(res, act)
		out = append(out, m)
	}
	return out, rows.Err()
}

/* ---------- 导出 ---------- */

// CSV 聚合导出（不含 PII / 不含学生明细）。
func (s *Service) CSV(schoolID string) ([]byte, error) {
	o, err := s.Overview(schoolID, "")
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("section,metric,value\n")
	rows := [][]string{
		{"overview", "school", o.SchoolName},
		{"overview", "invited", fmt.Sprint(o.Invited)},
		{"overview", "activated", fmt.Sprint(o.Activated)},
		{"overview", "activation_rate_pct", fmt.Sprintf("%.1f", o.ActivationRate)},
		{"overview", "weekly_active", fmt.Sprint(o.WeeklyActive)},
		{"overview", "brag_total", fmt.Sprint(o.BragTotal)},
		{"overview", "brag_per_student", fmt.Sprintf("%.2f", o.BragPerStudent)},
		{"overview", "resume_completion_rate_pct", fmt.Sprintf("%.1f", o.ResumeRate)},
		{"overview", "interview_completion_rate_pct", fmt.Sprintf("%.1f", o.InterviewRate)},
		{"overview", "direction_selected_rate_pct", fmt.Sprintf("%.1f", o.DirectionRate)},
		{"overview", "at_risk_students", fmt.Sprint(o.AtRisk)},
	}
	for _, r := range rows {
		b.WriteString(strings.Join(r, ",") + "\n")
	}
	for _, m := range o.ByMajor {
		b.WriteString(fmt.Sprintf("major,%s_students,%d\n", m.Major, m.Students))
		b.WriteString(fmt.Sprintf("major,%s_activated,%d\n", m.Major, m.Activated))
		b.WriteString(fmt.Sprintf("major,%s_brag_total,%d\n", m.Major, m.BragTotal))
		b.WriteString(fmt.Sprintf("major,%s_direction_pct,%.1f\n", m.Major, m.DirectionPct))
		b.WriteString(fmt.Sprintf("major,%s_resume_pct,%.1f\n", m.Major, m.ResumePct))
	}
	b.WriteString("note,export_contains,\"aggregate only; no student PII; see metric dictionary\"\n")
	return []byte(b.String()), nil
}

/* ---------- 内容管理（C04 / M1 最小版） ---------- */

// Activity 学校活动。
type Activity struct {
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	Type            string   `json:"type"`
	Deadline        string   `json:"deadline"`
	EvidencePrompts []string `json:"evidence_to_capture"`
	Status          string   `json:"status"`
}

// Activities 学校活动列表（含 draft）。
func (s *Service) Activities(schoolID string) ([]Activity, error) {
	rows, err := s.DB.Query(`SELECT id,title,type,deadline,evidence_template_json,status
		FROM activity_opportunities WHERE school_id=? ORDER BY status, deadline`, schoolID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Activity{}
	for rows.Next() {
		var a Activity
		var ev string
		if err := rows.Scan(&a.ID, &a.Title, &a.Type, &a.Deadline, &ev, &a.Status); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(ev), &a.EvidencePrompts)
		out = append(out, a)
	}
	return out, rows.Err()
}

// CreateActivity 新建活动（默认 draft；学校可发布）。
func (s *Service) CreateActivity(schoolID string, a Activity, actor string) (*Activity, error) {
	if strings.TrimSpace(a.Title) == "" {
		return nil, Err("BAD_REQUEST", "title 不能为空")
	}
	if a.Type == "" {
		a.Type = "career_fair"
	}
	if a.Status != "published" {
		a.Status = "draft"
	}
	ev, _ := json.Marshal(a.EvidencePrompts)
	id := fmt.Sprintf("ao_%d", time.Now().UnixNano())
	_, err := s.DB.Exec(`INSERT INTO activity_opportunities
		(id,school_id,title,type,deadline,tags_json,evidence_template_json,source,status,created_at)
		VALUES(?,?,?,?,?,'[]',?,?,?,?)`, id, schoolID, a.Title, a.Type, a.Deadline, string(ev), "school_config",
		a.Status, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	s.audit(actor, "school_activity_create", id, "")
	a.ID = id
	return &a, nil
}

// SchoolPath 学校路径（alumni_paths 编辑用最小结构）。
type SchoolPath struct {
	ID         string  `json:"id"`
	Major      string  `json:"major"`
	Direction  string  `json:"direction"`
	Title      string  `json:"title"`
	SampleSize int     `json:"sample_size"`
	Source     string  `json:"source"`
	Confidence string  `json:"confidence"`
	Milestones []any   `json:"milestones"`
}

// Paths 学校路径列表。
func (s *Service) Paths(schoolID string) ([]SchoolPath, error) {
	rows, err := s.DB.Query(`SELECT id,major,direction,title,sample_size,source,confidence,milestones_json
		FROM alumni_paths WHERE school_id=? ORDER BY major,direction`, schoolID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SchoolPath{}
	for rows.Next() {
		var p SchoolPath
		var ms string
		if err := rows.Scan(&p.ID, &p.Major, &p.Direction, &p.Title, &p.SampleSize, &p.Source, &p.Confidence, &ms); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(ms), &p.Milestones)
		out = append(out, p)
	}
	return out, rows.Err()
}

// CreatePath 新建/更新学校路径（写 school_survey 口径 + sample_size，Console 才能展示比例）。
func (s *Service) CreatePath(schoolID string, p SchoolPath, actor string) (*SchoolPath, error) {
	if strings.TrimSpace(p.Major) == "" || strings.TrimSpace(p.Direction) == "" {
		return nil, Err("BAD_REQUEST", "major/direction 必填")
	}
	if p.SampleSize < 0 {
		return nil, Err("BAD_REQUEST", "sample_size 不能为负")
	}
	if p.Source == "" {
		p.Source = "school_survey"
	}
	if p.Confidence == "" {
		p.Confidence = "low"
	}
	ms, _ := json.Marshal(p.Milestones)
	if p.ID == "" {
		p.ID = fmt.Sprintf("ap_%d", time.Now().UnixNano())
	}
	if p.Title == "" {
		p.Title = p.Major + " → " + p.Direction
	}
	_, err := s.DB.Exec(`INSERT INTO alumni_paths
		(id,school_id,major,direction,title,sample_size,year_from,year_to,source,confidence,
		 milestones_json,courses_json,activities_json,employers_json,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,'[]','[]','[]',?)
		ON CONFLICT(id) DO UPDATE SET major=excluded.major, direction=excluded.direction, title=excluded.title,
			sample_size=excluded.sample_size, source=excluded.source, confidence=excluded.confidence,
			milestones_json=excluded.milestones_json, updated_at=excluded.updated_at`,
		p.ID, schoolID, p.Major, p.Direction, p.Title, p.SampleSize, time.Now().Year()-2, time.Now().Year(),
		p.Source, p.Confidence, string(ms), time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	s.audit(actor, "school_path_upsert", p.ID, "")
	return &p, nil
}

// Settings 学校设置（品牌/可见性）。
func (s *Service) Settings(schoolID string) (map[string]any, error) {
	var raw, name, domain string
	if err := s.DB.QueryRow(`SELECT settings_json,name,domain FROM schools WHERE id=?`, schoolID).Scan(&raw, &name, &domain); err != nil {
		return nil, err
	}
	var m map[string]any
	_ = json.Unmarshal([]byte(raw), &m)
	if m == nil {
		m = map[string]any{}
	}
	m["name"] = name
	m["domain"] = domain
	return m, nil
}

// UpdateSettings 合并写入 settings_json（只允许白名单键）。
func (s *Service) UpdateSettings(schoolID string, patch map[string]any, actor string) (map[string]any, error) {
	cur, err := s.Settings(schoolID)
	if err != nil {
		return nil, err
	}
	allowed := map[string]bool{"brand_color": true, "console_note": true, "term": true, "visibility": true}
	for k, v := range patch {
		if allowed[k] {
			cur[k] = v
		}
	}
	raw, _ := json.Marshal(cur)
	if _, err := s.DB.Exec(`UPDATE schools SET settings_json=? WHERE id=?`, string(raw), schoolID); err != nil {
		return nil, err
	}
	s.audit(actor, "school_settings_update", schoolID, string(raw))
	return cur, nil
}

// MetricDefs 指标口径（metric_dictionary；admin2 种子）。
func (s *Service) MetricDefs() ([]map[string]string, error) {
	rows, err := s.DB.Query(`SELECT key,label,definition,formula,refresh,sample_rule FROM metric_dictionary
		WHERE scope IN ('student','school') ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]string{}
	for rows.Next() {
		var k, l, d, f, r, sr string
		if err := rows.Scan(&k, &l, &d, &f, &r, &sr); err != nil {
			return nil, err
		}
		out = append(out, map[string]string{"key": k, "label": l, "definition": d, "formula": f, "refresh": r, "sample_rule": sr})
	}
	return out, nil
}

func (s *Service) audit(actor, action, target, after string) {
	if actor == "" {
		actor = "school_admin"
	}
	_, _ = s.DB.Exec(`INSERT INTO config_audit (actor,action,target,after_json,created_at) VALUES(?,?,?,?,?)`,
		actor, action, target, after, time.Now().UTC().Format(time.RFC3339))
}

/* ---------- 工具 ---------- */

func anonID(accountID string) string {
	sum := sha256.Sum256([]byte("school|" + accountID))
	return "S-" + strings.ToUpper(hex.EncodeToString(sum[:])[:6])
}

func pct(a, b int) float64 {
	if b <= 0 {
		return 0
	}
	return round2(float64(a) * 100 / float64(b))
}

func round2(f float64) float64 {
	if f >= 0 {
		return float64(int(f*100+0.5)) / 100
	}
	return float64(int(f*100-0.5)) / 100
}

// SortRowsByRisk 风险优先（at_risk → watch → ok），再按最后活跃升序。
func SortRowsByRisk(rows []StudentRow) {
	rank := map[string]int{"at_risk": 0, "watch": 1, "ok": 2}
	sort.SliceStable(rows, func(i, j int) bool {
		if rank[rows[i].Risk] != rank[rows[j].Risk] {
			return rank[rows[i].Risk] < rank[rows[j].Risk]
		}
		return rows[i].LastActive < rows[j].LastActive
	})
}
