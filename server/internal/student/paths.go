// paths.go — S58 学期路径：按毕业年份反推 Year1–4，每学期 ≤3 个 action。
// 纪律（09 §3.3 / 10 §4 W1-05）：不编具体 deadline（只用学期窗口）；学校活动可空；
// 「加入我的计划」与「记一条 brag」两个出口都要通。
package student

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Milestone 路径节点。
type Milestone struct {
	ID       string `json:"id"`
	Year     int    `json:"year"`     // 1..4（相对学生自己的年级），0=未知
	Semester string `json:"semester"` // Fall 2026 / Spring 2027 / 学期窗口
	Action   string `json:"action"`
	Evidence string `json:"evidence"`
	Deadline string `json:"deadline"` // 学期窗口（deadline_kind=semester_window）
	DeadlineKind string `json:"deadline_kind"`
	Kind     string `json:"kind"`   // core|internship|fulltime|school
	Source   string `json:"source"` // major_preset|school_survey|school_activity
	Status   string `json:"status"` // past|current|upcoming
}

// Path 一条方向的完整路径。
type Path struct {
	Direction   string      `json:"direction"`
	Major       string      `json:"major"`
	Title       string      `json:"title"`
	Source      string      `json:"source"`
	SampleSize  int         `json:"sample_size"`
	Confidence  string      `json:"confidence"`
	Milestones  []Milestone `json:"milestones"`
	Courses     []string    `json:"courses"`
	Activities  []string    `json:"activities"`
	Note        string      `json:"note"`
	SchoolPaths []string    `json:"school_paths"`
}

// Path 生成方向路径（GET /api/student/paths?direction=）。
func (s *Service) Path(accountID, direction string) (*Path, error) {
	p, err := s.GetProfile(accountID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, Err(CodeProfileMissing, "还没有学生档案")
	}
	preset, known := PresetFor(p.Major)
	if !known {
		preset = genericPreset
	}
	if strings.TrimSpace(direction) == "" {
		direction = p.TargetDirection
	}
	if strings.TrimSpace(direction) == "" {
		// 未选方向：用预设第一个方向给出一条「探索路径」，但明确标注
		direction = preset.Directions[0].Title
	}
	pd, ok := findPresetDirection(preset, direction)
	out := &Path{
		Direction: direction, Major: p.Major, Title: direction + " · 学期路径",
		Source: "major_preset", Note: "通用路径（专业预设）；本校数据接入后会替换为学长学姐真实节点。",
		Courses: pd.TypicalCourses, Activities: pd.TypicalActivities,
	}
	if !ok {
		out.Courses = preset.Courses
		out.Activities = preset.Activities
	}
	// 学校数据优先（alumni_paths）
	if p.SchoolID != "" {
		row := s.DB.QueryRow(`SELECT milestones_json, courses_json, activities_json, source, sample_size, confidence, title
			FROM alumni_paths WHERE school_id=? AND major=? AND direction=? ORDER BY sample_size DESC LIMIT 1`,
			p.SchoolID, p.Major, direction)
		var ms, cs, as, src, conf, title string
		var sample int
		if err := row.Scan(&ms, &cs, &as, &src, &sample, &conf, &title); err == nil {
			if title != "" {
				out.Title = title
			}
			out.Source, out.SampleSize, out.Confidence = src, sample, conf
			var parsed []Milestone
			if json.Unmarshal([]byte(ms), &parsed) == nil && len(parsed) > 0 {
				out.Milestones = parsed
			}
			_ = json.Unmarshal([]byte(cs), &out.Courses)
			_ = json.Unmarshal([]byte(as), &out.Activities)
			if src == "school_survey" || src == "alumni_opt_in" {
				out.Note = fmt.Sprintf("本校 %d 人走过这条路（%s，置信度 %s）；节点来自学校聚合数据。", sample, src, conf)
			}
		}
	}
	if len(out.Milestones) == 0 {
		out.Milestones = defaultMilestones(p, direction)
	}
	// 合并学校活动（source=school_activity，样式不同）
	acts, _ := s.SchoolActivities(p.SchoolID, 6)
	for _, a := range acts {
		out.Milestones = append(out.Milestones, Milestone{
			ID: "act_" + a.ID, Semester: a.Deadline, Action: "参加：" + a.Title,
			Evidence: strings.Join(a.EvidencePrompts, " / "), Deadline: a.Deadline,
			DeadlineKind: "school_deadline", Kind: "school", Source: "school_activity",
			Status: statusOf(a.Deadline),
		})
	}
	// 每学期 ≤3 个 action（超出截断，保护学生不焦虑）
	out.Milestones = capPerSemester(out.Milestones, 3)
	for i := range out.Milestones {
		if out.Milestones[i].Status == "" {
			out.Milestones[i].Status = statusOf(out.Milestones[i].Deadline)
		}
		if out.Milestones[i].ID == "" {
			out.Milestones[i].ID = fmt.Sprintf("ms_%d_%d", out.Milestones[i].Year, i)
		}
	}
	out.SchoolPaths = []string{}
	return out, nil
}

func findPresetDirection(p MajorPreset, direction string) (PresetDirection, bool) {
	for _, d := range p.Directions {
		if strings.EqualFold(d.Title, direction) || strings.Contains(strings.ToLower(d.Title), strings.ToLower(direction)) {
			return d, true
		}
	}
	return PresetDirection{}, false
}

// defaultMilestones 由毕业年份反推的通用 4 年节点（deadline 只用学期窗口）。
func defaultMilestones(p *Profile, direction string) []Milestone {
	g := p.GradYear
	if g < 2000 {
		g = time.Now().Year() + 2
	}
	type y struct {
		year   int
		window string
		items  []Milestone
	}
	blocks := []y{
		{g - 4, fmt.Sprintf("%d 秋", g-4), []Milestone{
			{Action: "选 1 门与 " + direction + " 直接相关的硬课（含项目产出）", Evidence: "课程项目：角色/规模/结果/数字", Kind: "core"},
			{Action: "加入 1 个能持续 2 个学期的社团或实验室", Evidence: "组织名/你的角色/参与人数", Kind: "core"},
		}},
		{g - 3, fmt.Sprintf("%d 春", g-3), []Milestone{
			{Action: "完成第一个可展示项目（课程外）", Evidence: "artifact 链接 + 3 条 bullet 素材", Kind: "core"},
			{Action: "尝试 1 次比赛或研究助理", Evidence: "团队人数/你的分工/排名或结论", Kind: "core"},
		}},
		{g - 2, fmt.Sprintf("%d 秋", g-2), []Milestone{
			{Action: "投递暑期实习（每周 ≥3 个定制简历）", Evidence: "投递清单 + 每岗定制点", Kind: "internship"},
			{Action: "准备 2 个 STAR 故事（技术/协作各一）", Evidence: "情境/任务/行动/结果 四段", Kind: "internship"},
			{Action: "把实习目标写成一个可验证的结果", Evidence: "「结束时我要拿到 ___」", Kind: "internship"},
		}},
		{g - 2, fmt.Sprintf("%d 春", g-2), []Milestone{
			{Action: "暑期实习补录 + 面试复盘", Evidence: "每场面试 1 条改进项", Kind: "internship"},
		}},
		{g - 1, fmt.Sprintf("%d 秋", g-1), []Milestone{
			{Action: "全职秋招：主投 3 类岗位", Evidence: "岗位画像 + 匹配证据", Kind: "fulltime"},
			{Action: "return offer 决策（如拿到）", Evidence: "对比表：成长/薪资/地点", Kind: "fulltime"},
		}},
		{g - 1, fmt.Sprintf("%d 春", g-1), []Milestone{
			{Action: "补录 + 谈薪准备", Evidence: "3 个筹码 + 底价", Kind: "fulltime"},
		}},
	}
	var out []Milestone
	baseYear := g - 4
	for _, b := range blocks {
		year := b.year - baseYear + 1
		if year < 1 {
			year = 1
		}
		if year > 4 {
			year = 4
		}
		for _, it := range b.items {
			it.Year = year
			it.Semester = b.window
			it.Deadline = b.window
			it.DeadlineKind = "semester_window"
			it.Source = "major_preset"
			it.Status = statusOf(b.window)
			out = append(out, it)
		}
	}
	return out
}

// statusOf 学期窗口 → past/current/upcoming（只按年份/季节粗判，不精确到日）。
func statusOf(window string) string {
	now := time.Now()
	var yr int
	if _, err := fmt.Sscanf(window, "%d", &yr); err != nil || yr == 0 {
		return "upcoming"
	}
	switch {
	case yr < now.Year():
		return "past"
	case yr > now.Year():
		return "upcoming"
	}
	if strings.Contains(window, "秋") && now.Month() >= 9 {
		return "current"
	}
	if strings.Contains(window, "春") && now.Month() <= 5 {
		return "current"
	}
	return "upcoming"
}

// capPerSemester 每学期最多 n 个 action（09 §3.3 验收）。
func capPerSemester(ms []Milestone, n int) []Milestone {
	count := map[string]int{}
	out := make([]Milestone, 0, len(ms))
	for _, m := range ms {
		key := m.Semester
		if key == "" {
			key = "-"
		}
		if count[key] >= n {
			continue
		}
		count[key]++
		out = append(out, m)
	}
	return out
}

// AddPlan 加入我的计划（POST /api/student/paths/plan）。
func (s *Service) AddPlan(accountID, direction, title, evidence, deadline, sourceKind, sourceRef string) (string, error) {
	if strings.TrimSpace(title) == "" {
		return "", Err(CodeBadRequest, "title 不能为空")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	id := NewID("pl_")
	if _, err := s.DB.Exec(`INSERT INTO student_plans
		(id,account_id,direction,source_kind,source_ref,title,evidence,deadline,status,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,'planned',?,?)`,
		id, accountID, direction, sourceKind, sourceRef, title, evidence, deadline, now, now); err != nil {
		return "", err
	}
	s.Track(accountID, s.schoolOf(accountID), "student_plan_added", map[string]any{"title": title, "deadline": deadline})
	return id, nil
}

// ListPlans 我的计划（GET /api/student/paths/plan）。
type PlanItem struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Evidence  string `json:"evidence"`
	Deadline  string `json:"deadline"`
	Direction string `json:"direction"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
}

// Plans 列出我的计划。
func (s *Service) Plans(accountID string) ([]PlanItem, error) {
	rows, err := s.DB.Query(`SELECT id,title,evidence,deadline,direction,status,created_at FROM student_plans
		WHERE account_id=? ORDER BY created_at DESC LIMIT 100`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlanItem{}
	for rows.Next() {
		var it PlanItem
		if err := rows.Scan(&it.ID, &it.Title, &it.Evidence, &it.Deadline, &it.Direction, &it.Status, &it.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}
