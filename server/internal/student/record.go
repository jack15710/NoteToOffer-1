// record.go — Career Record（时间线/导出/删除）+ 分享卡 + referral。
// 纪律：学生可带走全部记录；分享卡不含 private 文本；删除 = 明细删除 + 聚合匿名（09 §3.6/§4.9）。
package student

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// RecordEvent 时间线事件。
type RecordEvent struct {
	At      string         `json:"at"`
	Kind    string         `json:"kind"` // brag|direction|resume|interview|outcome|plan|share
	Title   string         `json:"title"`
	Summary string         `json:"summary"`
	Props   map[string]any `json:"props,omitempty"`
}

// CareerRecord 学生全部记录（学生本人可导出/带走）。
type CareerRecord struct {
	AccountID    string            `json:"account_id"`
	Profile      *Profile          `json:"profile"`
	Events       []RecordEvent     `json:"events"`
	Brags        []Brag            `json:"brags"`
	Plans        []PlanItem        `json:"plans"`
	Outcomes     []Outcome         `json:"outcomes"`
	Education    EducationDetails  `json:"education"`
	Activities   []StudentActivity `json:"activities"`
	ExportedAt   string            `json:"exported_at"`
	SchemaVersion string           `json:"schema_version"`
}

// Outcome 自报结果（offer/实习）。
type Outcome struct {
	ID           string `json:"id"`
	Term         string `json:"term"`
	Type         string `json:"type"`     // internship|full_time|offer
	Employer     string `json:"employer"`
	Role         string `json:"role"`
	SelfReported bool   `json:"self_reported"`
	Verified     bool   `json:"verified"`
	CreatedAt    string `json:"created_at"`
}

// Record 聚合学生 Career Record。
func (s *Service) Record(accountID string) (*CareerRecord, error) {
	p, err := s.GetProfile(accountID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, Err(CodeProfileMissing, "还没有学生档案")
	}
	brags, err := s.ListBrags(accountID, 200)
	if err != nil {
		return nil, err
	}
	plans, err := s.Plans(accountID)
	if err != nil {
		return nil, err
	}
	outcomes, err := s.Outcomes(accountID)
	if err != nil {
		return nil, err
	}
	ed, _ := s.EducationDetails(accountID)
	var activities []StudentActivity
	if r, err := s.Resume(accountID); err == nil {
		activities = r.Activities
	}
	events := []RecordEvent{}
	for _, b := range brags {
		events = append(events, RecordEvent{At: b.CapturedAt, Kind: "brag", Title: "记录一条", Summary: truncateRunes(b.Text, 120),
			Props: map[string]any{"tags": b.Tags, "has_evidence": b.HasEvidence}})
	}
	for _, pl := range plans {
		events = append(events, RecordEvent{At: pl.CreatedAt, Kind: "plan", Title: "加入计划", Summary: pl.Title,
			Props: map[string]any{"deadline": pl.Deadline}})
	}
	for _, o := range outcomes {
		events = append(events, RecordEvent{At: o.CreatedAt, Kind: "outcome", Title: o.Type, Summary: o.Employer + " · " + o.Role})
	}
	// 方向/简历/面试/分享从事件字典取（只取学生自己的流水）
	rows, err := s.DB.Query(`SELECT occurred_at,name,props_json FROM student_events
		WHERE account_id=? AND name IN ('student_direction_selected','student_resume_education_saved',
		'student_resume_activities_saved','student_share_created','student_outcome_reported')
		ORDER BY occurred_at ASC LIMIT 300`, accountID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var at, name, props string
			if rows.Scan(&at, &name, &props) != nil {
				continue
			}
			var m map[string]any
			_ = json.Unmarshal([]byte(props), &m)
			events = append(events, RecordEvent{At: at, Kind: eventKind(name), Title: eventTitle(name), Summary: summarizeProps(m), Props: m})
		}
	}
	// 面试（reuse 现有表）
	ivRows, err := s.DB.Query(`SELECT created_at,state,direction FROM interview_sessions WHERE account_id=? ORDER BY created_at DESC LIMIT 50`, accountID)
	if err == nil {
		defer ivRows.Close()
		for ivRows.Next() {
			var at, state, dir string
			if ivRows.Scan(&at, &state, &dir) != nil {
				continue
			}
			events = append(events, RecordEvent{At: at, Kind: "interview", Title: "模拟面试", Summary: strings.TrimSpace(dir + " · " + state)})
		}
	}
	sortEvents(events)
	return &CareerRecord{
		AccountID: accountID, Profile: p, Events: events, Brags: brags, Plans: plans, Outcomes: outcomes,
		Education: ed, Activities: nonNilActivity(activities), ExportedAt: time.Now().UTC().Format(time.RFC3339),
		SchemaVersion: "career_record_v1",
	}, nil
}

func nonNilActivity(a []StudentActivity) []StudentActivity {
	if a == nil {
		return []StudentActivity{}
	}
	return a
}

func eventKind(name string) string {
	switch name {
	case "student_direction_selected":
		return "direction"
	case "student_share_created":
		return "share"
	case "student_outcome_reported":
		return "outcome"
	default:
		return "resume"
	}
}

func eventTitle(name string) string {
	switch name {
	case "student_direction_selected":
		return "选定方向"
	case "student_share_created":
		return "生成分享卡"
	case "student_outcome_reported":
		return "自报结果"
	default:
		return "更新简历"
	}
}

func summarizeProps(m map[string]any) string {
	if m == nil {
		return ""
	}
	if v, ok := m["direction"].(string); ok && v != "" {
		return v
	}
	if v, ok := m["count"].(float64); ok {
		return fmt.Sprintf("%d 项", int(v))
	}
	return ""
}

func sortEvents(e []RecordEvent) {
	for i := 1; i < len(e); i++ {
		for j := i; j > 0 && e[j].At < e[j-1].At; j-- {
			e[j], e[j-1] = e[j-1], e[j]
		}
	}
}

// RecordMarkdown 一页可读导出（Career Record 的文本版，便于学生带走）。
func (r *CareerRecord) Markdown() string {
	var b strings.Builder
	b.WriteString("# Career Record\n\n")
	if r.Profile != nil {
		fmt.Fprintf(&b, "- 专业：%s（%s）\n- 毕业：%d %s\n- 方向：%s\n- 学校：%s\n",
			r.Profile.Major, r.Profile.Degree, r.Profile.GradYear, r.Profile.GradTerm,
			orDash(r.Profile.TargetDirection), orDash(r.Profile.SchoolName))
	}
	fmt.Fprintf(&b, "- 导出时间：%s\n- Schema：%s\n\n", r.ExportedAt, r.SchemaVersion)
	b.WriteString("## 教育\n\n")
	fmt.Fprintf(&b, "- %s · %s · %s\n", orDash(r.Education.School), orDash(r.Education.Degree), orDash(r.Education.Major))
	if r.Education.GPA != "" || r.Education.MajorGPA != "" {
		fmt.Fprintf(&b, "- GPA：%s / Major GPA：%s\n", orDash(r.Education.GPA), orDash(r.Education.MajorGPA))
	}
	if len(r.Education.RelevantCoursework) > 0 {
		fmt.Fprintf(&b, "- 相关课程：%s\n", strings.Join(r.Education.RelevantCoursework, ", "))
	}
	if len(r.Education.Honors) > 0 {
		fmt.Fprintf(&b, "- 荣誉：%s\n", strings.Join(r.Education.Honors, ", "))
	}
	b.WriteString("\n## Activities & Leadership\n\n")
	for _, a := range r.Activities {
		fmt.Fprintf(&b, "- %s · %s · %s — %s\n", a.Organization, a.Role, a.Dates, a.Impact)
	}
	b.WriteString("\n## 证据（brag）\n\n")
	for _, br := range r.Brags {
		fmt.Fprintf(&b, "- [%s] %s\n", br.OccurredAt, br.Text)
	}
	b.WriteString("\n## 时间线\n\n")
	for _, ev := range r.Events {
		fmt.Fprintf(&b, "- %s · %s · %s\n", ev.At, ev.Title, ev.Summary)
	}
	return b.String()
}

/* ---------- Outcome ---------- */

// SaveOutcome 自报结果（self_reported=1，verified=0 —— 绝不伪造）。
func (s *Service) SaveOutcome(accountID, term, typ, employer, role string) (*Outcome, error) {
	if typ != "internship" && typ != "full_time" && typ != "offer" {
		return nil, Err(CodeBadRequest, "type 只能是 internship|full_time|offer")
	}
	if strings.TrimSpace(employer) == "" {
		return nil, Err(CodeBadRequest, "employer 不能为空")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	id := NewID("out_")
	if _, err := s.DB.Exec(`INSERT INTO student_outcomes (id,account_id,term,type,employer,role,self_reported,verified,created_at)
		VALUES (?,?,?,?,?,?,1,0,?)`, id, accountID, term, typ, employer, role, now); err != nil {
		return nil, err
	}
	s.Track(accountID, s.schoolOf(accountID), "student_outcome_reported", map[string]any{"type": typ, "employer": employer})
	return &Outcome{ID: id, Term: term, Type: typ, Employer: employer, Role: role, SelfReported: true, CreatedAt: now}, nil
}

// Outcomes 列出结果。
func (s *Service) Outcomes(accountID string) ([]Outcome, error) {
	rows, err := s.DB.Query(`SELECT id,term,type,employer,role,self_reported,verified,created_at
		FROM student_outcomes WHERE account_id=? ORDER BY created_at DESC`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Outcome{}
	for rows.Next() {
		var o Outcome
		var sr, v int
		if err := rows.Scan(&o.ID, &o.Term, &o.Type, &o.Employer, &o.Role, &sr, &v, &o.CreatedAt); err != nil {
			return nil, err
		}
		o.SelfReported, o.Verified = sr == 1, v == 1
		out = append(out, o)
	}
	return out, rows.Err()
}

/* ---------- 分享卡 / referral ---------- */

// ShareCard 分享卡（不含 private 文本）。
type ShareCard struct {
	ID       string         `json:"id"`
	Kind     string         `json:"kind"`
	Slug     string         `json:"slug"`
	Payload  map[string]any `json:"payload"`
	Valid    bool           `json:"valid"`
	Note     string         `json:"note"`
	Referral string         `json:"referral_code"`
}

// CreateShareCard 生成分享卡：只放聚合/非私密字段（方向/证据数/连续天数/专业）。
func (s *Service) CreateShareCard(accountID, kind string) (*ShareCard, error) {
	p, err := s.GetProfile(accountID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, Err(CodeProfileMissing, "还没有学生档案")
	}
	ready, _ := s.Readiness(accountID, p)
	st := s.streak(accountID)
	payload := map[string]any{
		"major": p.Major, "direction": p.TargetDirection, "grad_year": p.GradYear,
		"brag_count": ready.BragCount, "streak_days": st.Days,
		"resume_complete": ready.ResumeComplete, "interview_count": ready.InterviewCount,
		"badge": shareBadge(ready),
	}
	if kind == "" {
		kind = "direction"
	}
	slug := "sc_" + randomSlug(10)
	now := time.Now().UTC().Format(time.RFC3339)
	id := NewID("sh_")
	raw, _ := json.Marshal(payload)
	if _, err := s.DB.Exec(`INSERT INTO share_cards (id,account_id,kind,payload_json,public_slug,created_at)
		VALUES(?,?,?,?,?,?)`, id, accountID, kind, string(raw), slug, now); err != nil {
		return nil, err
	}
	code, _ := s.ensureReferralCode(accountID)
	s.Track(accountID, p.SchoolID, "student_share_created", map[string]any{"kind": kind})
	return &ShareCard{
		ID: id, Kind: kind, Slug: slug, Payload: payload, Valid: true, Referral: code,
		Note: "分享卡只包含方向/数量/连续天数，不包含你的随记原文和简历全文。",
	}, nil
}

func shareBadge(r Readiness) string {
	switch {
	case r.DirectionSelected && r.ResumeComplete && r.InterviewCount > 0:
		return "投递季就绪"
	case r.DirectionSelected && r.BragCount >= 5:
		return "证据积累中"
	case r.DirectionSelected:
		return "方向已定"
	default:
		return "探索中"
	}
}

// PublicShareCard 公开读取（无需登录；只有非私密字段）。
func (s *Service) PublicShareCard(slug string) (*ShareCard, error) {
	var id, kind, raw, created string
	err := s.DB.QueryRow(`SELECT id,kind,payload_json,created_at FROM share_cards WHERE public_slug=?`, slug).
		Scan(&id, &kind, &raw, &created)
	if err != nil {
		return nil, Err(CodeNotFound, "分享卡不存在")
	}
	var payload map[string]any
	_ = json.Unmarshal([]byte(raw), &payload)
	return &ShareCard{ID: id, Kind: kind, Slug: slug, Payload: payload, Valid: true,
		Note: "只展示方向与数量类信息。"}, nil
}

// StudentReferral referral 视图（保留类型别名，避免外部引用断裂）。
type StudentReferral struct{}

// Referral referral 视图。
type Referral struct {
	Code     string `json:"code"`
	Redeemed int    `json:"redeemed"`
	RewardAI int    `json:"reward_ai_actions"`
	Link     string `json:"link"`
}

func (s *Service) ensureReferralCode(accountID string) (string, error) {
	var code string
	err := s.DB.QueryRow(`SELECT code FROM referrals WHERE inviter_account=? AND status IN ('issued','redeemed') ORDER BY created_at LIMIT 1`, accountID).Scan(&code)
	if err == nil && code != "" {
		return code, nil
	}
	code = "PP-" + strings.ToUpper(randomSlug(6))
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.DB.Exec(`INSERT INTO referrals (id,code,inviter_account,status,created_at) VALUES(?,?,?,'issued',?)`,
		NewID("rf_"), code, accountID, now)
	return code, err
}

// MyReferral 我的推荐码。
func (s *Service) MyReferral(accountID string) (*Referral, error) {
	code, err := s.ensureReferralCode(accountID)
	if err != nil {
		return nil, err
	}
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM referrals WHERE inviter_account=? AND status='redeemed'`, accountID).Scan(&n)
	return &Referral{Code: code, Redeemed: n, RewardAI: s.ReferralRewardAI(),
		Link: "https://notetoooffer.app/i/" + code}, nil
}

// RedeemReferral 被邀请人兑换（奖励双方 AI 次数；同一被邀请人只能兑换一次）。
func (s *Service) RedeemReferral(accountID, code string) (*Referral, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return nil, Err(CodeBadRequest, "code 不能为空")
	}
	var id, inviter string
	if err := s.DB.QueryRow(`SELECT id,inviter_account FROM referrals WHERE code=? AND status='issued'`, code).
		Scan(&id, &inviter); err != nil {
		return nil, Err(CodeNotFound, "邀请码无效或已被使用")
	}
	if inviter == accountID {
		return nil, Err(CodeBadRequest, "不能使用自己的邀请码")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.DB.Exec(`UPDATE referrals SET status='redeemed', invited_account=?, redeemed_at=?, reward_applied=1
		WHERE id=? AND status='issued'`, accountID, now, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, Err(CodeBadRequest, "邀请码已被使用")
	}
	s.grantAIBonus(accountID)
	s.grantAIBonus(inviter)
	s.Track(accountID, s.schoolOf(accountID), "student_referral_redeemed", map[string]any{"code": code})
	return s.MyReferral(accountID)
}

// grantAIBonus 奖励次数（记在 student_usage 的 bonus 桶）。
func (s *Service) grantAIBonus(accountID string) {
	if accountID == "" {
		return
	}
	n := s.ReferralRewardAI()
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.DB.Exec(`INSERT INTO student_usage (account_id,feature,window_key,used,updated_at) VALUES(?,'ai_bonus','all',?,?)
		ON CONFLICT(account_id,feature,window_key) DO UPDATE SET used=student_usage.used+excluded.used, updated_at=excluded.updated_at`,
		accountID, n, now)
}

/* ---------- 删除 ---------- */

// DeleteData 学生删除个人明细（保留匿名聚合计数）。
// 返回删除的明细条数；账户本身不删（职场模式仍可用）。
func (s *Service) DeleteData(accountID string) (map[string]int, error) {
	out := map[string]int{}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// 1) 记录明细软删（保留 dedup 索引与审计，但内容清空）
	res, err := tx.Exec(`UPDATE work_events SET transcript_text='', organized_json='', evidence_json='', student_tags_json='',
		evidence_ptr='', status='deleted' WHERE account_id=? AND status='active'`, accountID)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	out["brags"] = int(n)
	// 2) 简历内容清空（保留版本壳，避免引用断裂）
	res, err = tx.Exec(`UPDATE resume_history SET full_text='', education_details_json='', student_activities_json=''
		WHERE account_id=?`, accountID)
	if err != nil {
		return nil, err
	}
	n, _ = res.RowsAffected()
	out["resumes"] = int(n)
	// 3) 计划/分享/结果/投递板/验证记录删除（v6.8：补 student_applications，删除此前漏掉）
	for _, stmt := range []string{
		`DELETE FROM student_plans WHERE account_id=?`,
		`DELETE FROM share_cards WHERE account_id=?`,
		`DELETE FROM student_outcomes WHERE account_id=?`,
		`DELETE FROM student_applications WHERE account_id=?`,
		`DELETE FROM student_verifications WHERE account_id=?`,
	} {
		if _, err := tx.Exec(stmt, accountID); err != nil {
			return nil, err
		}
	}
	// 4) 学生档案/成员关系删除
	if _, err := tx.Exec(`DELETE FROM student_profiles WHERE account_id=?`, accountID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM school_memberships WHERE account_id=?`, accountID); err != nil {
		return nil, err
	}
	// 5) consent 记一条撤回
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := tx.Exec(`INSERT INTO consent_records (id,account_id,school_id,scope,granted,version,created_at)
		VALUES(?,?,'','school_console_aggregate',0,?,?)`, NewID("cs_"), accountID, DefaultConsentVersion+":revoked", now); err != nil {
		return nil, err
	}
	// 6) 事件匿名化（保留计数，不保留 account_id）
	if _, err := tx.Exec(`UPDATE student_events SET account_id='anon' WHERE account_id=?`, accountID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// randomSlug 短随机串（分享/推荐码）。
func randomSlug(n int) string {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())[:n]
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}
