// Package student 学生版域（Student Edition M0）。
//
// 纪律（CODE-AGENT-PROMPT 冻结决策）：
//   - 一个账户、同一条 Career Record；模式只是 lens，不复制数据；
//   - 学生 owns 明细：所有查询都以 account_id 为唯一条件，学校侧永远拿不到原文；
//   - 没有 cohort 数据就明说，禁止伪造「本校 X%」（03 §3、09 §3.3）；
//   - 价格/额度/权益不写死：全部经 Params 读配置中心（13 §3）。
package student

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"pivotpath/server/internal/llm"
)

/* ---------- 错误 ---------- */

// CodedError 业务错误（httpapi 统一映射到信封 error_code）。
type CodedError struct {
	Code string
	Msg  string
}

func (e *CodedError) Error() string { return e.Code + ": " + e.Msg }

// Err 构造业务错误。
func Err(code, msg string) error { return &CodedError{Code: code, Msg: msg} }

// AsErr 提取业务错误。
func AsErr(err error) (code, msg string, ok bool) {
	if ce, is := err.(*CodedError); is {
		return ce.Code, ce.Msg, true
	}
	return "", "", false
}

// 错误码（与 httpapi/errors.go 对齐）
const (
	CodeBadRequest    = "BAD_REQUEST"
	CodeNotFound      = "NOT_FOUND"
	CodeTenantDenied  = "TENANT_DENIED"
	CodeSampleTooSmall = "SAMPLE_TOO_SMALL"
	CodeQuotaExceeded = "QUOTA_EXCEEDED"
	CodeProfileMissing = "PROFILE_MISSING"
	CodeInternal      = "INTERNAL"
)

/* ---------- 服务 ---------- */

// Params 配置中心读取口（admin2 注入；返回 (值, 是否存在)）。nil = 全部走内置默认值。
type Params func(key string) (any, bool)

// Service 学生版服务。
type Service struct {
	DB     *sql.DB
	LLM    *llm.Manager
	Params Params
	// DevVerifyCode 开发模式：验证码直接回给客户端（生产禁止；由 STUDENT_VERIFY_DEV=1 打开）
	DevVerifyCode bool
	// Mailer 事务邮件发送（nil=只写日志；配置 RESEND_API_KEY 后由 notify 注入）
	Mailer func(to, subject, body string) error
	// Logger 可选日志钩子（邮件失败等）
	Logger func(msg string)
}

// New 构造服务。
func New(db *sql.DB, llmM *llm.Manager, params Params) *Service {
	return &Service{DB: db, LLM: llmM, Params: params}
}

/* ---------- 模型 ---------- */

// Profile 学生档案（student_profiles）。
type Profile struct {
	AccountID       string `json:"account_id"`
	SchoolID        string `json:"school_id"`
	SchoolName      string `json:"school_name,omitempty"`
	CohortID        string `json:"cohort_id"`
	Major           string `json:"major"`
	Degree          string `json:"degree"`
	GradTerm        string `json:"grad_term"`
	GradYear        int    `json:"grad_year"`
	IsInternational bool   `json:"is_international"`
	TargetDirection string `json:"target_direction"`
	Visibility      string `json:"visibility"`
	AccountMode     string `json:"account_mode"`
	ConsentVersion  string `json:"consent_version"`
	OnboardedAt     string `json:"onboarded_at"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

// OnboardingRequest 学生 onboarding（09 §3.1：学校可选；专业/毕业年份必填）。
type OnboardingRequest struct {
	SchoolID        string `json:"school_id"`
	CohortID        string `json:"cohort_id"`
	Major           string `json:"major"`
	Degree          string `json:"degree"`
	GradTerm        string `json:"grad_term"`
	GradYear        int    `json:"grad_year"`
	IsInternational bool   `json:"is_international"`
	TargetDirection string `json:"target_direction"`
	ConsentVersion  string `json:"consent_version"`
	// ConsentAggregate 学校 Console 仅见聚合的授权（默认 true；可关闭 → 只留个人视角）
	ConsentAggregate *bool `json:"consent_aggregate"`
}

// Reason 方向卡理由（必须引用学生输入，禁止空话）。
type Reason struct {
	Quote  string `json:"quote"`
	Link   string `json:"link"`
	Source string `json:"source"` // brag | profile | major_preset
}

// CohortDistribution 本校分布单行。
type CohortDistribution struct {
	Direction string `json:"direction"`
	Pct       int    `json:"pct"`
	Count     int    `json:"count"`
}

// CohortBaseline 本校基线（仅 sample>=10 可展比例）。
type CohortBaseline struct {
	Available    bool                 `json:"available"`
	SampleSize   int                  `json:"sample_size"`
	YearRange    string               `json:"year_range"`
	Source       string               `json:"source"`
	Distribution []CohortDistribution `json:"distribution"`
	Note         string               `json:"note"`
	Demo         bool                 `json:"demo"`
}

// DirectionCard 方向卡。
type DirectionCard struct {
	Title            string   `json:"title"`
	Match            int      `json:"match"`
	Reasons          []Reason `json:"reasons"`
	TypicalRoles     []string `json:"typical_roles"`
	CohortNote       string   `json:"cohort_note"`
	MajorNote        string   `json:"major_note"`
	SponsorshipNote  string   `json:"sponsorship_note,omitempty"`
	ReasonsSource    string   `json:"reasons_source"`
	TypicalCourses   []string `json:"typical_courses,omitempty"`
	SuggestedActions []string `json:"suggested_actions,omitempty"`
}

// Directions 方向页数据。
type Directions struct {
	Major         string         `json:"major"`
	GradYear      int            `json:"grad_year"`
	MajorPreset   []string       `json:"major_preset"`
	CohortBaseline CohortBaseline `json:"cohort_baseline"`
	Cards         []DirectionCard `json:"cards"`
	Selected      string         `json:"selected"`
	Prompt        string         `json:"prompt"`
	Note          string         `json:"note"`
	AIUsed        bool           `json:"ai_used"`
}

/* ---------- 档案 ---------- */

const profileCols = `account_id,school_id,cohort_id,major,degree,grad_term,grad_year,is_international,
	target_direction,visibility,account_mode,consent_version,onboarded_at,created_at,updated_at`

// GetProfile 读取学生档案；不存在返回 (nil, nil)（不是错误——职场账户也调用同一入口）。
func (s *Service) GetProfile(accountID string) (*Profile, error) {
	row := s.DB.QueryRow(`SELECT `+profileCols+` FROM student_profiles WHERE account_id=?`, accountID)
	return s.scanProfile(row)
}

func (s *Service) scanProfile(row *sql.Row) (*Profile, error) {
	var p Profile
	var intl int
	err := row.Scan(&p.AccountID, &p.SchoolID, &p.CohortID, &p.Major, &p.Degree, &p.GradTerm,
		&p.GradYear, &intl, &p.TargetDirection, &p.Visibility, &p.AccountMode, &p.ConsentVersion,
		&p.OnboardedAt, &p.CreatedAt, &p.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p.IsInternational = intl == 1
	if p.SchoolID != "" {
		_ = s.schoolName(p.SchoolID, &p)
	}
	return &p, nil
}

func (s *Service) schoolName(schoolID string, p *Profile) error {
	return s.DB.QueryRow(`SELECT name FROM schools WHERE id=?`, schoolID).Scan(&p.SchoolName)
}

// Onboard 创建/更新学生档案 + school membership + consent（幂等：重复提交只更新）。
func (s *Service) Onboard(accountID string, req OnboardingRequest) (*Profile, error) {
	req.Major = strings.TrimSpace(req.Major)
	req.Degree = strings.TrimSpace(req.Degree)
	req.GradTerm = strings.TrimSpace(req.GradTerm)
	req.TargetDirection = strings.TrimSpace(req.TargetDirection)
	if req.Major == "" {
		return nil, Err(CodeBadRequest, "请选择专业（major 必填）")
	}
	if req.GradYear < 2000 || req.GradYear > 2040 {
		return nil, Err(CodeBadRequest, "毕业年份不合法（grad_year 必填）")
	}
	schoolID := strings.TrimSpace(req.SchoolID)
	if schoolID != "" {
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(1) FROM schools WHERE id=?`, schoolID).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, Err(CodeNotFound, "学校不存在（可留空）")
		}
	}
	consentVer := req.ConsentVersion
	if consentVer == "" {
		consentVer = DefaultConsentVersion
	}
	intl := 0
	if req.IsInternational {
		intl = 1
	}
	now := time.Now().UTC().Format(time.RFC3339)
	visibility := "private"
	aggregate := true
	if req.ConsentAggregate != nil {
		aggregate = *req.ConsentAggregate
	}
	if aggregate {
		visibility = "cohort_aggregate"
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// 幂等 upsert：已存在则保留 created_at 与 onboarded_at
	if _, err := tx.Exec(`INSERT INTO student_profiles
		(account_id,school_id,cohort_id,major,degree,grad_term,grad_year,is_international,target_direction,
		 visibility,account_mode,consent_version,onboarded_at,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(account_id) DO UPDATE SET
		 school_id=excluded.school_id, cohort_id=excluded.cohort_id, major=excluded.major,
		 degree=excluded.degree, grad_term=excluded.grad_term, grad_year=excluded.grad_year,
		 is_international=excluded.is_international, target_direction=excluded.target_direction,
		 visibility=excluded.visibility, account_mode='student',
		 consent_version=excluded.consent_version, updated_at=excluded.updated_at`,
		accountID, schoolID, strings.TrimSpace(req.CohortID), req.Major, req.Degree, req.GradTerm,
		req.GradYear, intl, req.TargetDirection, visibility, "student", consentVer, now, now, now); err != nil {
		return nil, err
	}
	if schoolID != "" {
		if _, err := tx.Exec(`INSERT INTO school_memberships (id,account_id,school_id,cohort_id,role,status,created_at)
			VALUES(?,?,?,?,?,?,?)
			ON CONFLICT(account_id,school_id) DO UPDATE SET status='active', cohort_id=excluded.cohort_id`,
			"mem_"+randomHex(8), accountID, schoolID, strings.TrimSpace(req.CohortID), "student", "active", now); err != nil {
			return nil, err
		}
	}
	// consent 记录（每次 onboarding 记一条，保留历史版本）
	for _, scope := range []string{"school_console_aggregate", "ai_processing"} {
		granted := 0
		if scope == "ai_processing" || aggregate {
			granted = 1
		}
		if _, err := tx.Exec(`INSERT INTO consent_records (id,account_id,school_id,scope,granted,version,created_at)
			VALUES(?,?,?,?,?,?,?)`, "cs_"+randomHex(8), accountID, schoolID, scope, granted, consentVer, now); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.SetMode(accountID, "student")
	s.Track(accountID, schoolID, "student_onboarded", map[string]any{
		"major": req.Major, "grad_year": req.GradYear, "has_school": schoolID != "",
		"knows_direction": req.TargetDirection != "", "international": req.IsInternational,
	})
	return s.GetProfile(accountID)
}

// UpdateProfile 局部更新（PUT /api/student/profile）。
func (s *Service) UpdateProfile(accountID string, patch map[string]any) (*Profile, error) {
	p, err := s.GetProfile(accountID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, Err(CodeProfileMissing, "还没有学生档案，请先完成 onboarding")
	}
	allowed := map[string]bool{
		"school_id": true, "cohort_id": true, "major": true, "degree": true, "grad_term": true,
		"grad_year": true, "is_international": true, "target_direction": true, "visibility": true,
	}
	sets := make([]string, 0, len(patch))
	args := make([]any, 0, len(patch)+2)
	for k, v := range patch {
		if !allowed[k] {
			continue
		}
		if k == "is_international" {
			if b, ok := v.(bool); ok {
				v = boolInt(b)
			}
		}
		sets = append(sets, k+"=?")
		args = append(args, v)
	}
	if len(sets) == 0 {
		return p, nil
	}
	sets = append(sets, "updated_at=?")
	args = append(args, time.Now().UTC().Format(time.RFC3339), accountID)
	if _, err := s.DB.Exec(`UPDATE student_profiles SET `+strings.Join(sets, ",")+` WHERE account_id=?`, args...); err != nil {
		return nil, err
	}
	return s.GetProfile(accountID)
}

// SetSelectedDirection 选定主方向（只允许一个；历史留痕在 student_events）。
func (s *Service) SetSelectedDirection(accountID, direction string) error {
	direction = strings.TrimSpace(direction)
	if direction == "" {
		return Err(CodeBadRequest, "direction 不能为空")
	}
	prev := s.SelectedDirection(accountID)
	if _, err := s.DB.Exec(`UPDATE student_profiles SET target_direction=?, updated_at=? WHERE account_id=?`,
		direction, time.Now().UTC().Format(time.RFC3339), accountID); err != nil {
		return err
	}
	if prev != direction {
		s.Track(accountID, s.schoolOf(accountID), "student_direction_selected",
			map[string]any{"direction": direction, "previous": prev})
	}
	return nil
}

// SelectedDirection 当前主方向（空=未定）。
func (s *Service) SelectedDirection(accountID string) string {
	var d string
	_ = s.DB.QueryRow(`SELECT target_direction FROM student_profiles WHERE account_id=?`, accountID).Scan(&d)
	return d
}

/* ---------- 模式 ---------- */

// Mode 读写账户模式（student | professional）。未选定返回 ""。
// 存储：已 onboarding → student_profiles.account_mode；未 onboarding → kv 表（不动账号）。
func (s *Service) Mode(accountID string) string {
	if p, _ := s.GetProfile(accountID); p != nil && p.AccountMode != "" {
		return p.AccountMode
	}
	var v string
	if err := s.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, "account_mode:"+accountID).Scan(&v); err == nil {
		return v
	}
	return ""
}

// SetMode 写入模式（幂等）。
func (s *Service) SetMode(accountID, mode string) error {
	if mode != "student" && mode != "professional" {
		return Err(CodeBadRequest, "mode 只能是 student 或 professional")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.DB.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, "account_mode:"+accountID, mode); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`UPDATE student_profiles SET account_mode=?, updated_at=? WHERE account_id=?`,
		mode, now, accountID); err != nil {
		return err
	}
	s.Track(accountID, s.schoolOf(accountID), "student_mode_switched", map[string]any{"mode": mode})
	return nil
}

/* ---------- 事件 ---------- */

// Track 写事件字典（student_events）。失败不阻断主流程。
func (s *Service) Track(accountID, schoolID, name string, props map[string]any) {
	if accountID == "" || name == "" {
		return
	}
	b, _ := json.Marshal(props)
	if b == nil {
		b = []byte("{}")
	}
	_, _ = s.DB.Exec(`INSERT INTO student_events (id,account_id,school_id,name,props_json,occurred_at)
		VALUES(?,?,?,?,?,?)`, "ev_"+randomHex(8), accountID, schoolID, name, string(b),
		time.Now().UTC().Format(time.RFC3339))
}

/* ---------- 学校小工具 ---------- */

func (s *Service) schoolOf(accountID string) string {
	var v string
	_ = s.DB.QueryRow(`SELECT school_id FROM student_profiles WHERE account_id=?`, accountID).Scan(&v)
	return v
}

// SchoolOf 导出给 httpapi/Console 用。
func (s *Service) SchoolOf(accountID string) string { return s.schoolOf(accountID) }

// Schools 可选学校列表（onboarding 第一步）。
type School struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Domain string `json:"domain"`
	Demo   bool   `json:"demo"`
}

// ListSchools 学校列表（Demo 只有 1 所 + 允许「暂时没有学校」）。
func (s *Service) ListSchools() ([]School, error) {
	rows, err := s.DB.Query(`SELECT id,name,domain,settings_json FROM schools ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []School{}
	for rows.Next() {
		var sc School
		var settings string
		if err := rows.Scan(&sc.ID, &sc.Name, &sc.Domain, &settings); err != nil {
			return nil, err
		}
		var st map[string]any
		_ = json.Unmarshal([]byte(settings), &st)
		if v, ok := st["demo"].(bool); ok {
			sc.Demo = v
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

/* ---------- 工具 ---------- */

// DefaultConsentVersion 隐私说明版本（onboarding 第 4 步）。
const DefaultConsentVersion = "2026-11-student-v1"

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func hashToken(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

// NewID 生成实体主键（前缀 + 16 hex）。
func NewID(prefix string) string { return prefix + randomHex(8) }
