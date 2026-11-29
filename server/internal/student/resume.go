// resume.go — 学生简历增量：教育详情（GPA 双字段/课程/荣誉）+ Activities & Leadership
// + 课程建议（4–8 门、默认 6、只建议不覆盖 —— 09 §3.5 / 04 §3）。
package student

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// EducationDetails 教育详情（存在 resume_history.education_details_json）。
type EducationDetails struct {
	School          string   `json:"school"`
	Degree          string   `json:"degree"`
	Major           string   `json:"major"`
	GradDate        string   `json:"grad_date"`
	Location        string   `json:"location"`
	GPA             string   `json:"gpa"`       // cumulative
	MajorGPA        string   `json:"major_gpa"` // 双字段，可空
	RelevantCoursework []string `json:"relevant_coursework"`
	Honors          []string `json:"honors"`
}

// StudentActivity Activities & Leadership 一条。
type StudentActivity struct {
	Organization string `json:"organization"`
	Role         string `json:"role"`
	Dates        string `json:"dates"`
	Impact       string `json:"impact"`
}

// StudentResume 学生简历视图。
type StudentResume struct {
	ResumeID     string            `json:"resume_id"`
	Source       string            `json:"source"`
	TemplateID   string            `json:"template_id"`
	Education    EducationDetails  `json:"education"`
	Activities   []StudentActivity `json:"activities"`
	TextChars    int               `json:"text_chars"`
	CreatedAt    string            `json:"created_at"`
	GPAAdvice    string            `json:"gpa_advice"`
	GPADisplayed bool              `json:"gpa_displayed"`
	ExperienceFree bool            `json:"experience_free"`
	Note         string            `json:"note"`
}

// EducationDetails 读取教育详情（GET /api/student/resume）。
func (s *Service) EducationDetails(accountID string) (EducationDetails, error) {
	var raw, activities string
	var resumeID, source, templateID, createdAt string
	var textLen int
	err := s.DB.QueryRow(`SELECT id,source,template_id,length(full_text),created_at,education_details_json,student_activities_json
		FROM resume_history WHERE account_id=? ORDER BY created_at DESC LIMIT 1`, accountID).
		Scan(&resumeID, &source, &templateID, &textLen, &createdAt, &raw, &activities)
	var ed EducationDetails
	if err == nil {
		_ = json.Unmarshal([]byte(raw), &ed)
	}
	ed.RelevantCoursework = nonNil(ed.RelevantCoursework)
	ed.Honors = nonNil(ed.Honors)
	return ed, nil
}

// Resume 学生简历视图。
func (s *Service) Resume(accountID string) (*StudentResume, error) {
	p, err := s.GetProfile(accountID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, Err(CodeProfileMissing, "还没有学生档案")
	}
	var raw, activities, resumeID, source, templateID, createdAt string
	var textLen int
	row := s.DB.QueryRow(`SELECT id,source,template_id,length(full_text),created_at,education_details_json,student_activities_json
		FROM resume_history WHERE account_id=? ORDER BY created_at DESC LIMIT 1`, accountID)
	_ = row.Scan(&resumeID, &source, &templateID, &textLen, &createdAt, &raw, &activities)
	out := &StudentResume{
		ResumeID: resumeID, Source: source, TemplateID: templateID, TextChars: textLen, CreatedAt: createdAt,
		Activities: []StudentActivity{},
	}
	_ = json.Unmarshal([]byte(raw), &out.Education)
	_ = json.Unmarshal([]byte(activities), &out.Activities)
	if out.Education.RelevantCoursework == nil {
		out.Education.RelevantCoursework = []string{}
	}
	if out.Education.Honors == nil {
		out.Education.Honors = []string{}
	}
	// 学校/学位/毕业时间默认取 profile（可被教育详情覆盖）
	if out.Education.School == "" && p.SchoolName != "" {
		out.Education.School = p.SchoolName
	}
	if out.Education.Major == "" {
		out.Education.Major = p.Major
	}
	if out.Education.Degree == "" {
		out.Education.Degree = p.Degree
	}
	if out.Education.GradDate == "" && p.GradTerm != "" {
		out.Education.GradDate = p.GradTerm
	}
	out.GPADisplayed, out.GPAAdvice = gpaAdvice(out.Education)
	out.ExperienceFree = true // 学生简历允许无 experience（这是产品承诺，不是缺陷）
	out.Note = "学生简历：教育在前；无实习经历也合法；课程建议只建议，不覆盖你写的。"
	return out, nil
}

// gpaAdvice GPA ≥3.5 默认显示；<3.5 给建议但不自动隐藏（03 §3 冻结决策）。
func gpaAdvice(ed EducationDetails) (bool, string) {
	g := strings.TrimSpace(ed.GPA)
	if g == "" {
		return false, "还没填 GPA。可以不填（很多学生简历不写 GPA），填了随时可以改。"
	}
	v := parseGPA(g)
	if v <= 0 {
		return true, "GPA 格式看起来不是数字；仍然保留你填的内容，是否展示由你决定。"
	}
	if v >= 3.5 {
		return true, "GPA ≥3.5：默认显示（可在教育详情里隐藏，数据不会丢）。"
	}
	return true, "GPA <3.5：建议把 major GPA 或有含金量的课程放在前面；不会自动隐藏，是否展示由你决定。"
}

func parseGPA(s string) float64 {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "/"); i > 0 {
		s = s[:i]
	}
	var f float64
	if _, err := fmt.Sscanf(s, "%f", &f); err != nil {
		return 0
	}
	return f
}

// SaveEducation 保存教育详情（upsert 到最近一版简历；没有则建一版学生简历）。
func (s *Service) SaveEducation(accountID string, ed EducationDetails) (*StudentResume, error) {
	ed.RelevantCoursework = nonNil(ed.RelevantCoursework)
	ed.Honors = nonNil(ed.Honors)
	if len(ed.RelevantCoursework) > 8 {
		return nil, Err(CodeBadRequest, "相关课程最多 8 门（建议 4–8，默认 6）")
	}
	raw, _ := json.Marshal(ed)
	resumeID, err := s.ensureResumeRow(accountID)
	if err != nil {
		return nil, err
	}
	if _, err := s.DB.Exec(`UPDATE resume_history SET education_details_json=? WHERE id=?`, string(raw), resumeID); err != nil {
		return nil, err
	}
	s.Track(accountID, s.schoolOf(accountID), "student_resume_education_saved", map[string]any{
		"courses": len(ed.RelevantCoursework), "gpa_set": strings.TrimSpace(ed.GPA) != "",
	})
	return s.Resume(accountID)
}

// SaveActivities 保存 Activities & Leadership（可增删排序）。
func (s *Service) SaveActivities(accountID string, acts []StudentActivity) (*StudentResume, error) {
	if acts == nil {
		acts = []StudentActivity{}
	}
	if len(acts) > 12 {
		return nil, Err(CodeBadRequest, "Activities 最多 12 条")
	}
	raw, _ := json.Marshal(acts)
	resumeID, err := s.ensureResumeRow(accountID)
	if err != nil {
		return nil, err
	}
	if _, err := s.DB.Exec(`UPDATE resume_history SET student_activities_json=? WHERE id=?`, string(raw), resumeID); err != nil {
		return nil, err
	}
	s.Track(accountID, s.schoolOf(accountID), "student_resume_activities_saved", map[string]any{"count": len(acts)})
	return s.Resume(accountID)
}

// ensureResumeRow 最近一版简历 id；没有则建一条空白学生简历（无 experience 合法）。
func (s *Service) ensureResumeRow(accountID string) (string, error) {
	var id string
	err := s.DB.QueryRow(`SELECT id FROM resume_history WHERE account_id=? ORDER BY created_at DESC LIMIT 1`, accountID).Scan(&id)
	if err == nil && id != "" {
		return id, nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	id = NewID("ver_stu_")
	hash := hashToken(accountID + "|student|" + now)
	_, err = s.DB.Exec(`INSERT INTO resume_history (id,account_id,dig_id,source,parent_id,full_text,text_hash,scores,score_card,created_at)
		VALUES(?,?,'','student_manual','','',?,'','',?)`, id, accountID, hash[:12], now)
	if err != nil {
		return "", err
	}
	return id, nil
}

// CourseSuggestion 课程建议（4–8 门、默认 6、只建议不覆盖）。
type CourseSuggestion struct {
	Keep               []string `json:"keep"`
	Drop               []string `json:"drop"`
	Reason             string   `json:"reason"`
	Range              string   `json:"range"`
	DefaultCount       int      `json:"default_count"`
	RequiresConfirmation bool   `json:"requires_confirmation"`
	Source             string   `json:"source"`
}

// SuggestCourses 基于专业预设 + 当前已填课程给建议（有 LLM 时走 S57 课程段，失败回落规则）。
func (s *Service) SuggestCourses(accountID string) (*CourseSuggestion, error) {
	p, err := s.GetProfile(accountID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, Err(CodeProfileMissing, "还没有学生档案")
	}
	ed, _ := s.EducationDetails(accountID)
	current := ed.RelevantCoursework
	preset, known := PresetFor(p.Major)
	if !known {
		preset = genericPreset
	}
	pool := preset.Courses
	if pd, ok := findPresetDirection(preset, p.TargetDirection); ok && len(pd.TypicalCourses) > 0 {
		pool = append(append([]string{}, pd.TypicalCourses...), pool...)
	}
	keep := []string{}
	seen := map[string]bool{}
	for _, c := range current {
		if len(keep) >= 8 { // v9.15.2：4–8 门（不是 ≤6）；默认补到 6，已有 8 门保留
			break
		}
		if c != "" && !seen[strings.ToLower(c)] {
			keep = append(keep, c)
			seen[strings.ToLower(c)] = true
		}
	}
	for _, c := range pool {
		if len(keep) >= 6 {
			break
		}
		if c != "" && !seen[strings.ToLower(c)] {
			keep = append(keep, c)
			seen[strings.ToLower(c)] = true
		}
	}
	drop := []string{}
	for _, c := range current {
		if len(drop) >= 2 {
			break
		}
		if len(drop) < len(current)-4 && len(current) > 8 {
			drop = append(drop, c)
		}
	}
	return &CourseSuggestion{
		Keep: keep, Drop: drop, Range: "4-8", DefaultCount: 6, RequiresConfirmation: true, Source: "major_preset",
		Reason: fmt.Sprintf("来自 %s 的常见课程 + 你的方向 %s；只建议，不覆盖你写的课程。", preset.Major, orDash(p.TargetDirection)),
	}, nil
}

// ApplyCourses 用户确认后写入（唯一写口；绝不静默覆盖）。
func (s *Service) ApplyCourses(accountID string, courses []string) (*StudentResume, error) {
	clean := []string{}
	seen := map[string]bool{}
	for _, c := range courses {
		c = strings.TrimSpace(c)
		if c == "" || seen[strings.ToLower(c)] {
			continue
		}
		seen[strings.ToLower(c)] = true
		clean = append(clean, c)
	}
	if len(clean) > 8 {
		return nil, Err(CodeBadRequest, "相关课程最多 8 门（建议 4–8，默认 6）")
	}
	ed, _ := s.EducationDetails(accountID)
	ed.RelevantCoursework = clean
	return s.SaveEducation(accountID, ed)
}

// TrackExport 记一次导出（额度在 httpapi 层先扣）。
func (s *Service) TrackExport(accountID, format string) {
	s.Track(accountID, s.schoolOf(accountID), "student_resume_exported", map[string]any{"format": format})
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "未定"
	}
	return s
}
