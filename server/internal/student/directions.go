// directions.go — 方向页：4 卡 + major preset + cohort baseline（sample>=10 才显示比例）。
// 铁律（09 §3.3）：没有 cohort 数据时页面任何位置不得出现「本校 X%」；reasons 必须引用学生输入。
package student

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// genericPreset 未收录专业时的通用兜底（明确标注「通用方向」，不冒充本校数据）。
var genericPreset = MajorPreset{
	Major: "General",
	Directions: []PresetDirection{
		{Title: "Business Analyst", Roles: []string{"Business Analyst", "Operations Analyst"},
			Keywords:       []string{"分析", "流程", "数据", "Excel", "项目", "汇报"},
			TypicalCourses: []string{"Statistics", "Business Analytics", "Project Management"}, TypicalActivities: []string{"案例赛", "学生组织", "实习"}},
		{Title: "Data Analytics", Roles: []string{"Data Analyst", "BI Analyst"},
			Keywords:       []string{"SQL", "数据", "报表", "可视化", "指标"},
			TypicalCourses: []string{"Database Management", "Statistics", "Data Visualization"}, TypicalActivities: []string{"数据分析比赛", "课程项目", "数据社团"}},
		{Title: "Marketing / Growth", Roles: []string{"Marketing Analyst", "Growth Intern"},
			Keywords:       []string{"营销", "增长", "内容", "用户", "社媒", "转化"},
			TypicalCourses: []string{"Marketing", "Consumer Behavior", "Digital Marketing"}, TypicalActivities: []string{"社媒运营", "营销社团", "广告比赛"}},
		{Title: "Operations", Roles: []string{"Operations Analyst", "Program Coordinator"},
			Keywords:       []string{"运营", "项目", "流程", "组织", "协作", "活动"},
			TypicalCourses: []string{"Operations Management", "Project Management", "Supply Chain"}, TypicalActivities: []string{"活动策划", "学生组织", "实习"}},
	},
	Courses:    []string{"Statistics", "Business Analytics", "Project Management", "Marketing", "Database Management", "Operations Management"},
	Activities: []string{"商业案例赛", "学生组织", "数据分析比赛", "社媒运营", "实习"},
}

// BragLite 用于方向卡引用的学生证据（只取摘要，不暴露给学校）。
type BragLite struct {
	ID      string
	Quote   string
	Tags    []string
	Created string
}

// Directions 生成方向页（确定性；无 LLM 依赖，可在测试与离线 demo 中稳定复现）。
func (s *Service) Directions(accountID string) (*Directions, error) {
	p, err := s.GetProfile(accountID)
	if err != nil {
		return nil, err
	}
	if p == nil {
		return nil, Err(CodeProfileMissing, "还没有学生档案，请先完成 onboarding")
	}
	preset, known := PresetFor(p.Major)
	if !known {
		preset = genericPreset
	}
	baseline, err := s.CohortBaseline(p.SchoolID, p.Major)
	if err != nil {
		return nil, err
	}
	brags, err := s.bragLites(accountID, 30)
	if err != nil {
		return nil, err
	}
	cards := buildCards(p, preset, baseline, brags, known)
	out := &Directions{
		Major:          p.Major,
		GradYear:       p.GradYear,
		MajorPreset:    presetTitles(preset),
		CohortBaseline: baseline,
		Cards:          cards,
		Selected:       p.TargetDirection,
		Prompt:         "先选一个主方向，之后可以换；不确定也没关系。",
		Note:           directionsNote(known, baseline),
	}
	return out, nil
}

func presetTitles(p MajorPreset) []string {
	out := make([]string, 0, len(p.Directions))
	for _, d := range p.Directions {
		out = append(out, d.Title)
	}
	return out
}

func directionsNote(known bool, b CohortBaseline) string {
	var parts []string
	if !known {
		parts = append(parts, "你的专业暂未收录预设，下面是通用方向（不是本校统计）。")
	}
	if !b.Available {
		if b.SampleSize > 0 {
			parts = append(parts, "本校样本不足（样本 <10），不展示百分比；先按专业常见方向探索。")
		} else {
			parts = append(parts, "还没有本校聚合数据 —— 以下是该专业的常见路径，标注为「专业预设」，不是本校统计。")
		}
	}
	return strings.Join(parts, " ")
}

// CohortBaseline 本校基线（只允许 sample>=10 展示比例 —— 03 §3/§4）。
func (s *Service) CohortBaseline(schoolID, major string) (CohortBaseline, error) {
	out := CohortBaseline{Source: "major_preset", Distribution: []CohortDistribution{}}
	if schoolID == "" {
		out.Note = "你还没有绑定学校；方向卡使用专业预设。"
		return out, nil
	}
	rows, err := s.DB.Query(`SELECT direction, SUM(sample_size), MIN(year_from), MAX(year_to), MAX(source)
		FROM alumni_paths WHERE school_id=? AND major=? GROUP BY direction ORDER BY SUM(sample_size) DESC`, schoolID, major)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	total := 0
	type row struct {
		dir      string
		count    int
		yf, yt   int
		src      string
	}
	var list []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.dir, &r.count, &r.yf, &r.yt, &r.src); err != nil {
			return out, err
		}
		total += r.count
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	out.SampleSize = total
	if total == 0 {
		out.Note = "还没有本校聚合数据；使用专业预设。"
		return out, nil
	}
	src := "school_survey"
	yf, yt := 9999, 0
	bestCount := -1
	for _, r := range list {
		if r.src != "" && r.count > bestCount {
			src, bestCount = r.src, r.count
		}
		if r.yf > 0 && r.yf < yf {
			yf = r.yf
		}
		if r.yt > yt {
			yt = r.yt
		}
	}
	out.Source = src
	if yf < 9999 && yt > 0 {
		out.YearRange = fmt.Sprintf("%d-%d", yf, yt)
	}
	out.Demo = s.isDemoSchool(schoolID)
	if total < 10 {
		out.Available = false
		out.Note = fmt.Sprintf("本校样本 %d 人（<10）：样本不足，不展示比例，改用专业常见方向。", total)
		return out, nil
	}
	out.Available = true
	for _, r := range list {
		pct := int(float64(r.count)*100/float64(total) + 0.5)
		out.Distribution = append(out.Distribution, CohortDistribution{Direction: r.dir, Pct: pct, Count: r.count})
	}
	note := fmt.Sprintf("本校近 %s 年 %d 人：", out.YearRange, total)
	for i, d := range out.Distribution {
		if i > 0 {
			note += " · "
		}
		note += fmt.Sprintf("%s %d%%", d.Direction, d.Pct)
	}
	note += "（来源：" + src + "）"
	if out.Demo {
		note += "（demo 数据，非真实统计）"
	}
	out.Note = note
	return out, nil
}

func (s *Service) isDemoSchool(schoolID string) bool {
	var settings string
	if err := s.DB.QueryRow(`SELECT settings_json FROM schools WHERE id=?`, schoolID).Scan(&settings); err != nil {
		return false
	}
	var m map[string]any
	if json.Unmarshal([]byte(settings), &m) != nil {
		return false
	}
	v, _ := m["demo"].(bool)
	return v
}

// buildCards 组装 4 张方向卡。
func buildCards(p *Profile, preset MajorPreset, cohort CohortBaseline, brags []BragLite, known bool) []DirectionCard {
	dirs := preset.Directions
	// 有 cohort 时按本校分布排序（但仍是 4 张）
	if cohort.Available && len(cohort.Distribution) > 0 {
		byTitle := map[string]PresetDirection{}
		for _, d := range dirs {
			byTitle[d.Title] = d
		}
		used := map[string]bool{}
		var ordered []PresetDirection
		for _, c := range cohort.Distribution {
			used[c.Direction] = true
			if d, ok := byTitle[c.Direction]; ok {
				ordered = append(ordered, d)
			} else {
				// cohort 里出现但 preset 没有：按最小信息补一张卡（不编造角色）
				ordered = append(ordered, PresetDirection{Title: c.Direction, Roles: []string{c.Direction}})
			}
		}
		for _, d := range dirs {
			if !used[d.Title] {
				ordered = append(ordered, d)
			}
		}
		if len(ordered) >= 4 {
			dirs = ordered[:4]
		}
	}
	cards := make([]DirectionCard, 0, 4)
	pctOf := map[string]int{}
	for _, d := range cohort.Distribution {
		pctOf[d.Direction] = d.Pct
	}
	for i, d := range dirs {
		reasons, hits, src := reasonsFor(p, d, brags)
		match := int(baseMatch(i, known))
		if pct, ok := pctOf[d.Title]; ok && cohort.Available {
			match += pct / 4
		}
		match += hits * 6
		if match > 95 {
			match = 95
		}
		if match < 45 {
			match = 45
		}
		card := DirectionCard{
			Title: d.Title, Match: match, Reasons: reasons, TypicalRoles: d.Roles,
			CohortNote: "", ReasonsSource: src,
			TypicalCourses: d.TypicalCourses, SuggestedActions: d.TypicalActivities,
			MajorNote: fmt.Sprintf("%s 常见方向（专业预设，非本校数据）", preset.Major),
		}
		if cohort.Available {
			if pct, ok := pctOf[d.Title]; ok {
				card.CohortNote = fmt.Sprintf("本校近 %s 年 %d 人中 %d%% 走 %s（样本 %d）",
					cohort.YearRange, cohort.SampleSize, pct, d.Title, cohort.SampleSize)
			} else {
				card.CohortNote = fmt.Sprintf("本校样本中没有明显占比的方向（样本 %d）", cohort.SampleSize)
			}
		}
		if p.IsInternational {
			card.SponsorshipNote = "国际学生提示：部分岗位需要 sponsorship；筛选时注意 CPT/OPT 限制（仅信息提示，不构成移民建议）。"
		}
		cards = append(cards, card)
	}
	return cards
}

func baseMatch(index int, known bool) float64 {
	base := []float64{72, 68, 64, 60}
	if index < len(base) {
		if !known {
			return base[index] - 4
		}
		return base[index]
	}
	return 55
}

// reasonsFor 生成理由：优先引用学生自己的 brag 原文；没有 brag 时引用档案输入（诚实的来源标注）。
func reasonsFor(p *Profile, d PresetDirection, brags []BragLite) ([]Reason, int, string) {
	var reasons []Reason
	hits := 0
	for _, b := range brags {
		if hit := matchKeywords(b, d.Keywords); hit != "" {
			hits++
			if len(reasons) < 2 {
				reasons = append(reasons, Reason{
					Quote: truncateRunes(hit, 90), Link: "work_event:" + b.ID, Source: "brag",
				})
			}
		}
	}
	if len(reasons) > 0 {
		return reasons, hits, "brag"
	}
	// 没有 brag：引用档案（专业/目标/毕业年份）——这是学生自己的输入，不是空话
	reasons = append(reasons, Reason{
		Quote: fmt.Sprintf("你的专业是 %s，计划 %d 年毕业", p.Major, p.GradYear),
		Link: "profile:major", Source: "profile",
	})
	if p.TargetDirection != "" {
		reasons = append(reasons, Reason{Quote: "你填过的目标方向：" + p.TargetDirection, Link: "profile:target", Source: "profile"})
	} else {
		reasons = append(reasons, Reason{
			Quote: "你还没有记录证据——先记 1–2 条课程/社团项目，理由会换成你自己的原话",
			Link: "profile:evidence_gap", Source: "profile",
		})
	}
	return reasons, 0, "profile"
}

func matchKeywords(b BragLite, keywords []string) string {
	text := b.Quote + " " + strings.Join(b.Tags, " ")
	lower := strings.ToLower(text)
	for _, k := range keywords {
		if k == "" {
			continue
		}
		if strings.Contains(lower, strings.ToLower(k)) {
			return b.Quote
		}
	}
	return ""
}

// bragLites 取最近 brag 摘要（只给方向卡引用，绝不外传学校）。
func (s *Service) bragLites(accountID string, limit int) ([]BragLite, error) {
	rows, err := s.DB.Query(`SELECT id, transcript_text, student_tags_json, created_at FROM work_events
		WHERE account_id=? AND status='active' ORDER BY created_at DESC LIMIT ?`, accountID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BragLite
	for rows.Next() {
		var b BragLite
		var tags string
		if err := rows.Scan(&b.ID, &b.Quote, &tags, &b.Created); err != nil {
			return nil, err
		}
		_ = jsonUnmarshal(tags, &b.Tags)
		out = append(out, b)
	}
	return out, rows.Err()
}

// ResolveDirection 自填方向 → 归一 / 细分建议（POST /api/student/directions/resolve）。
type ResolveResult struct {
	Direction  string          `json:"direction"`
	Matched    bool            `json:"matched"`
	JDReady    bool            `json:"jd_ready"`
	SubPaths   []string        `json:"sub_paths"`
	Note       string          `json:"note"`
	Directions *Directions     `json:"directions"`
}

// Resolve 处理自填方向：命中预设 → matched + jd_ready；否则给出 3–4 个细分候选。
func (s *Service) Resolve(accountID, direction string) (*ResolveResult, error) {
	direction = strings.TrimSpace(direction)
	if direction == "" {
		return nil, Err(CodeBadRequest, "direction 不能为空")
	}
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
	res := &ResolveResult{Direction: direction, SubPaths: []string{}}
	lower := strings.ToLower(direction)
	for _, d := range preset.Directions {
		if strings.EqualFold(d.Title, direction) {
			res.Matched, res.JDReady, res.Note = true, true, "已匹配到专业方向，可以开始生成路径"
			break
		}
		if strings.Contains(strings.ToLower(d.Title), lower) || strings.Contains(lower, strings.ToLower(d.Title)) {
			res.SubPaths = append(res.SubPaths, d.Title)
		}
	}
	if !res.Matched {
		if len(res.SubPaths) > 0 {
			res.Note = "看起来接近这些方向；选一个更具体的，JD 定制会更准"
		} else {
			// 未知方向：给出专业内 3 个最接近的候选（诚实标注为「可能接近」）
			for i, d := range preset.Directions {
				if i >= 3 {
					break
				}
				res.SubPaths = append(res.SubPaths, d.Title)
			}
			res.Note = "这是自定义方向：我们会把它当作主方向；下面的专业方向可参考，不强制"
		}
	}
	if err := s.SetSelectedDirection(accountID, direction); err != nil {
		return nil, err
	}
	if ds, err := s.Directions(accountID); err == nil {
		res.Directions = ds
	}
	return res, nil
}

// SortCards 稳定排序（match 降序，title 升序）——给 admin/Console 复用。
func SortCards(cards []DirectionCard) {
	sort.SliceStable(cards, func(i, j int) bool {
		if cards[i].Match != cards[j].Match {
			return cards[i].Match > cards[j].Match
		}
		return cards[i].Title < cards[j].Title
	})
}

func truncateRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

var _ = time.Now

/* ---------- 可选 LLM 增强（S51 v5 学生模式） ---------- */

// llmDirectionOut S51 学生模式输出（可选字段，缺失合法）。
type llmDirectionOut struct {
	Mode  string `json:"mode"`
	Cards []struct {
		Title        string   `json:"title"`
		Match        int      `json:"match"`
		Reasons      []Reason `json:"reasons"`
		TypicalRoles []string `json:"typical_roles"`
		CohortNote   string   `json:"cohort_note"`
		MajorNote    string   `json:"major_note"`
		EvidenceGap  []string `json:"evidence_gap"`
	} `json:"cards"`
	CohortBaselineNote string `json:"cohort_baseline_note"`
	MajorPresetNote    string `json:"major_preset_note"`
	EvidenceGap        []string `json:"evidence_gap"`
}

// DirectionsWithLLM 尝试用 S51 增强方向卡；失败/未配置时静默回落确定性结果（ai_used=false）。
// 纪律：LLM 输出同样要过 cohort 闸门——没有可用基线时，任何含「本校」的文案都会被丢弃。
func (s *Service) DirectionsWithLLM(ctx context.Context, accountID string) (*Directions, bool, error) {
	ds, err := s.Directions(accountID)
	if err != nil {
		return nil, false, err
	}
	if s.LLM == nil {
		return ds, false, nil
	}
	p, err := s.GetProfile(accountID)
	if err != nil || p == nil {
		return ds, false, nil
	}
	preset, known := PresetFor(p.Major)
	if !known {
		preset = genericPreset
	}
	brags, _ := s.bragLites(accountID, 8)
	var digest strings.Builder
	for _, b := range brags {
		digest.WriteString("- " + truncateRunes(b.Quote, 120) + "\n")
	}
	cj, _ := json.Marshal(presetTitles(preset))
	cb, _ := json.Marshal(ds.CohortBaseline)
	vars := map[string]string{
		"mode": "student_initial_match", "resume_text": digest.String(), "user_direction": p.TargetDirection,
		"major": p.Major, "grad_year": fmt.Sprintf("%d", p.GradYear), "is_international": fmt.Sprintf("%v", p.IsInternational),
		"major_preset": string(cj), "cohort_baseline": string(cb),
	}
	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var out llmDirectionOut
	err = s.LLM.CompleteJSON(cctx, accountID, "S51S", vars, &out)
	if err != nil || len(out.Cards) == 0 {
		err = s.LLM.CompleteJSON(cctx, accountID, "S51", vars, &out)
	}
	if err != nil || len(out.Cards) == 0 {
		return ds, false, nil
	}
	// 合并：LLM 卡优先（只取前 4 张），但硬闸门照旧
	merged := make([]DirectionCard, 0, 4)
	for _, c := range out.Cards {
		if len(merged) >= 4 {
			break
		}
		if c.Title == "" {
			continue
		}
		// 闸门：无 cohort 时剔除任何「本校 X%」文案
		if !ds.CohortBaseline.Available {
			c.CohortNote = ""
			c.Reasons = stripCohortClaims(c.Reasons)
			if strings.Contains(c.MajorNote, "本校") && !strings.Contains(c.MajorNote, "非本校") {
				c.MajorNote = ""
			}
		}
		match := c.Match
		if match <= 0 || match > 99 {
			match = 60
		}
		merged = append(merged, DirectionCard{
			Title: c.Title, Match: match, Reasons: nonNilReasons(c.Reasons), TypicalRoles: nonNil(c.TypicalRoles),
			CohortNote: c.CohortNote, MajorNote: c.MajorNote, ReasonsSource: "llm",
			SuggestedActions: c.EvidenceGap,
		})
	}
	if len(merged) < 2 {
		return ds, false, nil
	}
	ds.Cards = merged
	ds.AIUsed = true
	if ds.CohortBaseline.Available && out.CohortBaselineNote != "" {
		ds.Note = strings.TrimSpace(ds.Note + " " + out.CohortBaselineNote)
	}
	return ds, true, nil
}

func stripCohortClaims(reasons []Reason) []Reason {
	out := make([]Reason, 0, len(reasons))
	for _, r := range reasons {
		if strings.Contains(r.Quote, "本校") && strings.Contains(r.Quote, "%") {
			continue
		}
		out = append(out, r)
	}
	return out
}

func nonNilReasons(r []Reason) []Reason {
	if r == nil {
		return []Reason{}
	}
	return r
}
