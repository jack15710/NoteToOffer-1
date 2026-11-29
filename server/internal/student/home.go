// home.go — 学生首页：Next Best Action（唯一主 CTA）+ 学期时间轴 + streak + readiness。
// 规则严格按 09 §3.2 / 10 §4 W1-03 的优先级，禁止「先改简历」给无方向用户。
package student

import (
	"database/sql"
	"fmt"
	"time"
)

// NextAction 首页唯一主 CTA。
type NextAction struct {
	Kind      string `json:"kind"`      // find_direction|record_brag|build_resume|practice_interview|apply_checklist
	Title     string `json:"title"`
	Body      string `json:"body"`
	CTA       string `json:"cta"`
	DeepLink  string          `json:"deep_link"`
	Rationale string          `json:"rationale"`
	Checklist []ChecklistItem `json:"checklist,omitempty"`
}

// TimelineNode 学期时间轴节点（deadline 只到学期窗口，不编具体日期）。
type TimelineNode struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Window   string `json:"window"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Kind     string `json:"kind"`     // explore|internship_apply|fulltime_apply|school
	Detail   string `json:"detail"`
	Status   string `json:"status"`   // upcoming|active
	Deadline string `json:"deadline"` // 学期窗口（不是精确日期）
	Source   string `json:"source"`   // calendar|school
}

// Streak 记录连续度（周维度）。
type Streak struct {
	Days           int    `json:"days"`
	ThisWeek       int    `json:"this_week"`
	LastCapturedAt string `json:"last_captured_at"`
}

// Readiness 状态条（方向/证据/简历/面试）。
type Readiness struct {
	DirectionSelected bool `json:"direction_selected"`
	BragCount         int  `json:"brag_count"`
	ResumeComplete    bool `json:"resume_complete"`
	InterviewCount    int  `json:"interview_count"`
}

// ActivityCard 学校活动/截止日（可空）。
type ActivityCard struct {
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	Type            string   `json:"type"`
	Deadline        string   `json:"deadline"`
	EvidencePrompts []string `json:"evidence_to_capture"`
}

// Home 学生首页载荷。
type Home struct {
	Mode             string         `json:"mode"`
	Major            string         `json:"major"`
	GradYear         int            `json:"grad_year"`
	Greeting         string         `json:"greeting"`
	WeekLine         string         `json:"week_line"`
	NextAction       NextAction     `json:"next_action"`
	Timeline         []TimelineNode `json:"timeline"`
	Streak           Streak         `json:"streak"`
	Readiness        Readiness      `json:"readiness"`
	SchoolActivities []ActivityCard `json:"school_activities"`
	Plan             string         `json:"plan"`
	Apply            *ApplyChecklist `json:"apply,omitempty"`
}

// Home 计算学生首页。
func (s *Service) Home(accountID string) (*Home, error) {
	p, err := s.GetProfile(accountID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, Err(CodeProfileMissing, "还没有学生档案，请先完成 onboarding")
	}
	readiness, err := s.Readiness(accountID, p)
	if err != nil {
		return nil, err
	}
	streak := s.streak(accountID)
	acts, err := s.SchoolActivities(p.SchoolID, 3)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	home := &Home{
		Mode:             "student",
		Major:            p.Major,
		GradYear:         p.GradYear,
		Greeting:         greeting(now),
		NextAction:       nextAction(p, readiness),
		Timeline:         s.timeline(p, acts, now),
		Streak:           streak,
		Readiness:        readiness,
		SchoolActivities: acts,
		Plan:             s.Plan(accountID),
	}
	// 投递季：把 checklist 挂到首页（有岗位时才展示完整卡；无岗位也返回空进度用于引导）
	if cl, cerr := s.Checklist(accountID); cerr == nil {
		home.Apply = cl
		if home.NextAction.Kind == "apply_checklist" {
			home.NextAction.Checklist = cl.Items
			home.NextAction.Body = cl.NextHint
		}
	}
	home.WeekLine = weekLine(p, readiness, streak)
	return home, nil
}

// Readiness 计算 readiness（供 Home / Console 复用统计口径）。
func (s *Service) Readiness(accountID string, p *Profile) (Readiness, error) {
	r := Readiness{DirectionSelected: p != nil && p.TargetDirection != ""}
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM work_events WHERE account_id=? AND status='active'`, accountID).Scan(&r.BragCount); err != nil {
		return r, err
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM resume_history WHERE account_id=?
		AND (length(full_text)>=80 OR education_details_json<>'' OR student_activities_json<>'')`, accountID).Scan(&n); err != nil {
		return r, err
	}
	r.ResumeComplete = n > 0
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM interview_sessions WHERE account_id=? AND state='reported'`,
		accountID).Scan(&r.InterviewCount); err != nil {
		return r, err
	}
	return r, nil
}

// nextAction 优先级（冻结，不得重排）：
// 1 无方向→找方向；2 有方向 0 brag→记第一条；3 有 brag 无简历→生成简历；
// 4 有简历未面试→练一场；5 都有→投递季 checklist。
func nextAction(p *Profile, r Readiness) NextAction {
	switch {
	case !r.DirectionSelected:
		return NextAction{
			Kind: "find_direction", Title: "先花 3 分钟，看看你专业常见的 4 条路。",
			Body: "不用现在决定，先知道有哪些选择。", CTA: "找方向", DeepLink: "student://directions",
			Rationale: "还没有选主方向",
		}
	case r.BragCount == 0:
		return NextAction{
			Kind: "record_brag", Title: "今天有什么小事值得记？10 秒就够。",
			Body: "一门课的项目、一次社团活动、一次比赛，都可以是第一条证据。", CTA: "记第一条", DeepLink: "student://brag",
			Rationale: "已有方向，但还没有任何记录",
		}
	case !r.ResumeComplete:
		return NextAction{
			Kind: "build_resume", Title: fmt.Sprintf("把你记的 %d 条，变成第一版学生简历。", r.BragCount),
			Body: "教育在前，课程和活动自动成稿，你只需要确认。", CTA: "生成学生简历", DeepLink: "student://resume",
			Rationale: "已经有证据，但还没有简历",
		}
	case r.InterviewCount == 0:
		return NextAction{
			Kind: "practice_interview", Title: "方向有了、简历有了——先练一场真实的。",
			Body: "行为面 + 项目追问，20 分钟；报告只给 2–3 个下一步。", CTA: "练一场", DeepLink: "student://interview",
			Rationale: "简历已完成，还没有面试记录",
		}
	default:
		return NextAction{
			Kind: "apply_checklist", Title: "投递季：本周把 checklist 走完。",
			Body: "选 3 个岗位 → 一键定制简历 → 投递后 5 天跟进。", CTA: "打开投递清单", DeepLink: "student://apply",
			Rationale: "方向/证据/简历/面试都已就绪",
		}
	}
}

// streak 最近 14 天记录连续天数 + 本周条数。
func (s *Service) streak(accountID string) Streak {
	var out Streak
	rows, err := s.DB.Query(`SELECT substr(captured_at,1,10) FROM work_events
		WHERE account_id=? AND status='active' ORDER BY captured_at DESC LIMIT 200`, accountID)
	if err != nil {
		return out
	}
	defer rows.Close()
	days := map[string]bool{}
	var latest string
	now := time.Now()
	weekStart := now.AddDate(0, 0, -int(now.Weekday()))
	weekStart = time.Date(weekStart.Year(), weekStart.Month(), weekStart.Day(), 0, 0, 0, 0, now.Location())
	for rows.Next() {
		var d string
		if rows.Scan(&d) == nil && d != "" {
			if latest == "" {
				latest = d
			}
			days[d] = true
			// ThisWeek 口径 = 本周「记录条数」（不是天数）；同一天多条要分别计数。
			if t, err := time.Parse("2006-01-02", d); err == nil && !t.Before(weekStart) {
				out.ThisWeek++
			}
		}
	}
	out.LastCapturedAt = latest
	// 连续天数：从今天/昨天往回数
	cursor := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if !days[cursor.Format("2006-01-02")] {
		cursor = cursor.AddDate(0, 0, -1)
	}
	for days[cursor.Format("2006-01-02")] {
		out.Days++
		cursor = cursor.AddDate(0, 0, -1)
		if out.Days > 365 {
			break
		}
	}
	return out
}

// SchoolActivities 学校活动（status=published；deadline 空=长期有效）。
func (s *Service) SchoolActivities(schoolID string, limit int) ([]ActivityCard, error) {
	out := []ActivityCard{}
	if schoolID == "" {
		return out, nil
	}
	if limit <= 0 {
		limit = 3
	}
	rows, err := s.DB.Query(`SELECT id,title,type,deadline,evidence_template_json FROM activity_opportunities
		WHERE school_id=? AND status='published' ORDER BY deadline='' ASC, deadline ASC LIMIT ?`, schoolID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a ActivityCard
		var ev string
		if err := rows.Scan(&a.ID, &a.Title, &a.Type, &a.Deadline, &ev); err != nil {
			return nil, err
		}
		_ = jsonUnmarshal(ev, &a.EvidencePrompts)
		if a.EvidencePrompts == nil {
			a.EvidencePrompts = []string{}
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// timeline 由毕业年份反推学期窗口，返回最近 3 个节点；学校活动单独以 source=school 合并。
func (s *Service) timeline(p *Profile, acts []ActivityCard, now time.Time) []TimelineNode {
	nodes := []TimelineNode{}
	if p != nil && p.GradYear > 2000 {
		g := p.GradYear
		type cyc struct{ startYear int; kind, title, detail string }
		cycles := []cyc{
			{g - 4, "explore", "打基础：课程 + 社团 + 第一个项目", "大一/大二：选 1 个社团 + 1 门硬课项目，把过程记成 brag。"},
			{g - 3, "explore", "第一次尝试：比赛/研究/校园项目", "挑一个能写出数字的活动，结束时至少拿到 3 条证据。"},
			{g - 2, "internship_apply", "暑期实习申请窗口", "9–12 月投递暑期实习；1–3 月补录。每投 3 个岗位定制一次简历。"},
			{g - 1, "fulltime_apply", "全职秋招 + return offer", "大四秋季：return offer 决策 + 全职秋招；春季补录。"},
			{g, "fulltime_apply", "毕业学期：收尾 + 入职准备", "毕业学期：入职材料、90 天复盘计划。"},
		}
		for _, c := range cycles {
			// 学年：9 月–次年 5 月；拆成 fall/spring 两个窗口便于排序展示
			fall := semesterNode(c.startYear, "fall", c.kind, c.title, c.detail, now)
			spring := semesterNode(c.startYear, "spring", c.kind, c.title, c.detail, now)
			for _, n := range []TimelineNode{fall, spring} {
				if n.End != "" && !passed(n.End, now) {
					nodes = append(nodes, n)
				}
			}
		}
	}
	for _, a := range acts {
		n := TimelineNode{
			ID: a.ID, Title: a.Title, Kind: "school", Source: "school",
			Window: a.Deadline, Start: a.Deadline, End: a.Deadline,
			Detail: "学校活动：" + a.Type + "；结束前拿到 2–3 条证据。",
			Status: "upcoming", Deadline: a.Deadline,
		}
		if a.Deadline == "" {
			n.Window = "长期"
			n.Detail = "学校长期活动：" + a.Type
		}
		nodes = append(nodes, n)
	}
	sortNodes(nodes)
	if len(nodes) > 3 {
		nodes = nodes[:3]
	}
	for i := range nodes {
		if nodes[i].Start != "" && !nodes[i].StartTimeAfter(now) && !passed(nodes[i].End, now) {
			nodes[i].Status = "active"
		}
	}
	return nodes
}

// StartTimeAfter 判断节点是否尚未开始（start 为空视为已开始）。
func (n TimelineNode) StartTimeAfter(now time.Time) bool {
	if n.Start == "" {
		return false
	}
	t, err := time.Parse("2006-01-02", n.Start)
	return err == nil && t.After(now)
}

func semesterNode(startYear int, term, kind, title, detail string, now time.Time) TimelineNode {
	var start, end time.Time
	var window string
	if term == "fall" {
		start = time.Date(startYear, 9, 1, 0, 0, 0, 0, now.Location())
		end = time.Date(startYear, 12, 20, 0, 0, 0, 0, now.Location())
		window = fmt.Sprintf("%d 秋（9–12 月）", startYear)
	} else {
		start = time.Date(startYear+1, 1, 10, 0, 0, 0, 0, now.Location())
		end = time.Date(startYear+1, 5, 20, 0, 0, 0, 0, now.Location())
		window = fmt.Sprintf("%d 春（1–5 月）", startYear+1)
	}
	return TimelineNode{
		ID: fmt.Sprintf("cal_%d_%s", startYear, term), Title: title, Window: window,
		Start: start.Format("2006-01-02"), End: end.Format("2006-01-02"),
		Kind: kind, Detail: detail, Status: "upcoming", Deadline: window, Source: "calendar",
	}
}

func passed(end string, now time.Time) bool {
	if end == "" {
		return false
	}
	t, err := time.Parse("2006-01-02", end)
	if err != nil {
		return false
	}
	return t.Before(now)
}

func sortNodes(n []TimelineNode) {
	// 有具体起点的按起点；学期窗口节点用 End 兜底；学校活动按 deadline。
	for i := 1; i < len(n); i++ {
		for j := i; j > 0; j-- {
			if nodeKey(n[j]) < nodeKey(n[j-1]) {
				n[j], n[j-1] = n[j-1], n[j]
			}
		}
	}
}

func nodeKey(n TimelineNode) string {
	if n.Start != "" {
		return n.Start
	}
	if n.End != "" {
		return n.End
	}
	return "9999-12-31"
}

func greeting(now time.Time) string {
	h := now.Hour()
	switch {
	case h < 6:
		return "还没睡？先记一条今天的收获。"
	case h < 12:
		return "早上好，今天先做一件小事。"
	case h < 18:
		return "下午好，投递季的进度怎么样了？"
	default:
		return "晚上好，花 10 秒记一条。"
	}
}

func weekLine(p *Profile, r Readiness, st Streak) string {
	if !r.DirectionSelected {
		return fmt.Sprintf("%s · 还差一步：先选一个方向", p.Major)
	}
	if r.BragCount == 0 {
		return "有方向了，但还没有证据 —— 从今天的一条开始"
	}
	if !r.ResumeComplete {
		return "证据够了，把它变成简历"
	}
	if r.InterviewCount == 0 {
		return "简历完成，练一场看看会被追问什么"
	}
	return fmt.Sprintf("本周已记 %d 条 · 连续 %d 天", st.ThisWeek, st.Days)
}

// Timeline 导出（GET /api/student/timeline）。
func (s *Service) Timeline(accountID string) ([]TimelineNode, error) {
	p, err := s.GetProfile(accountID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, Err(CodeProfileMissing, "还没有学生档案")
	}
	acts, err := s.SchoolActivities(p.SchoolID, 6)
	if err != nil {
		return nil, err
	}
	return s.timeline(p, acts, time.Now()), nil
}

var _ = sql.ErrNoRows
