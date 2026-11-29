package jobs

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// 岗位列表 / 详情 / 保存（用户端）。匹配全部是确定性关键词，不调 LLM。
//
// 列表只返回摘要（summary），不返回全量 JD；详情才给 description。
// visa_signal / h1b_* 由公开 USCIS 历史数据匹配得出；未命中永远是 unknown。

type Filter struct {
	Q         string
	Direction string
	Location  string
	Company   string
	Companies []string
	Remote    bool
	Visa      string // history | unknown（空 = 不过滤）
	Limit     int
	Cursor    string
	ResumeID  string
	// Tags 方向标签（engineering/marketing/admin），走 job_direction_tags 索引。
	Tags []string
	// USOnly 只取美国地点（用于首页混排）。
	USOnly bool
}

type Item struct {
	ID              string   `json:"id"`
	Source          string   `json:"source"`
	Company         string   `json:"company"`
	Title           string   `json:"title"`
	Location        string   `json:"location"`
	Remote          bool     `json:"remote"`
	URL             string   `json:"url"`
	PostedAt        string   `json:"posted_at"`
	Summary         string   `json:"summary"`
	Skills          []string `json:"skills"`
	VisaSignal      string   `json:"visa_signal"`
	H1BApprovals    int      `json:"h1b_approvals"`
	H1BFY           int      `json:"h1b_fy"`
	H1BNote         string   `json:"h1b_note"`
	MatchScore      int      `json:"match_score"`
	MatchedKeywords []string `json:"matched_keywords"`
	MatchTags       []string `json:"match_tags"`
	Saved           bool     `json:"saved"`
	SaveStatus      string   `json:"save_status,omitempty"`
}

type Page struct {
	Items        []Item   `json:"items"`
	NextCursor   string   `json:"next_cursor"`
	Total        int      `json:"total"`
	ResumeSkills []string `json:"resume_skills,omitempty"`
	Note         string   `json:"note"`
}

type Detail struct {
	Item
	Description string `json:"description"`
	FetchedAt   string `json:"fetched_at"`
	MatchReason string `json:"match_reason"`
	ApplyNote   string `json:"apply_note"`
}

type scoreTerm struct {
	text     string
	titleW   int
	skillW   int
	descW    int
	companyW int
	resume   bool
}

// buildTerms 合并 q / direction / 简历技能；同一词取最高权重。
func buildTerms(f Filter, resumeSkills []string) []scoreTerm {
	byText := map[string]scoreTerm{}
	add := func(t scoreTerm) {
		key := strings.ToLower(strings.TrimSpace(t.text))
		if key == "" {
			return
		}
		t.text = strings.TrimSpace(t.text)
		old, ok := byText[key]
		if !ok {
			byText[key] = t
			return
		}
		if t.titleW > old.titleW {
			old.titleW = t.titleW
		}
		if t.skillW > old.skillW {
			old.skillW = t.skillW
		}
		if t.descW > old.descW {
			old.descW = t.descW
		}
		if t.companyW > old.companyW {
			old.companyW = t.companyW
		}
		old.resume = old.resume || t.resume
		byText[key] = old
	}
	short := func(s string) bool { return len([]rune(s)) <= 2 }
	for _, q := range TokenizeQuery(f.Q) {
		t := scoreTerm{text: q, titleW: 5, skillW: 3, descW: 1, companyW: 4}
		if short(q) {
			t.descW = 0
		}
		add(t)
	}
	if terms := DirectionTerms(f.Direction); len(terms) > 0 {
		for _, d := range terms {
			t := scoreTerm{text: d, titleW: 4, skillW: 2, descW: 1}
			if short(d) {
				t.descW = 0
			}
			add(t)
		}
	}
	for _, s := range resumeSkills {
		add(scoreTerm{text: s, titleW: 3, skillW: 3, descW: 0, resume: true})
	}
	out := make([]scoreTerm, 0, len(byText))
	for _, t := range byText {
		out = append(out, t)
	}
	// 稳定排序：q 权重高者在前（只影响匹配理由展示）。
	sortScoreTerms(out)
	return out
}

func sortScoreTerms(in []scoreTerm) {
	for i := 1; i < len(in); i++ {
		for j := i; j > 0; j-- {
			a, b := in[j-1], in[j]
			if a.titleW+a.skillW+a.descW+a.companyW >= b.titleW+b.skillW+b.descW+b.companyW {
				break
			}
			in[j-1], in[j] = in[j], in[j-1]
		}
	}
}

// Search 岗位列表：先 SQL 过滤，再按加权分排序；列表返回摘要。
func (s *Service) Search(ctx context.Context, accountID string, f Filter) (*Page, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}
	offset := 0
	if strings.TrimSpace(f.Cursor) != "" {
		n, err := decodeCursor(f.Cursor)
		if err != nil {
			return nil, ErrBadCursor
		}
		offset = n
	}
	var resumeSkills []string
	if strings.TrimSpace(f.ResumeID) != "" {
		skills, err := s.ResumeSkillsFor(accountID, f.ResumeID)
		if err != nil {
			return nil, err
		}
		resumeSkills = skills
	}
	tagMode := isKnownDirectionTag(f.Direction) && s.HasDirectionTags(strings.ToLower(strings.TrimSpace(f.Direction)))
	scoreFilter := f
	if tagMode {
		// 已打标签：方向过滤走索引，不把几十个方向词塞进评分 SQL（37k 行会慢到秒级）。
		scoreFilter.Direction = ""
	}
	terms := buildTerms(scoreFilter, resumeSkills)

	where := []string{"active=1"}
	var whereArgs []any
	qTerms := TokenizeQuery(f.Q)
	for _, q := range qTerms {
		like := "%" + strings.ToLower(q) + "%"
		where = append(where, `(lower(title) LIKE ? OR lower(description) LIKE ? OR lower(skills_json) LIKE ? OR lower(company) LIKE ?)`)
		whereArgs = append(whereArgs, like, like, like, like)
	}
	if tagMode {
		where = append(where, `EXISTS (SELECT 1 FROM job_direction_tags dt WHERE dt.job_id=job_postings.id AND dt.tag=?)`)
		whereArgs = append(whereArgs, strings.ToLower(strings.TrimSpace(f.Direction)))
	}
	if dirTerms := DirectionTerms(f.Direction); len(dirTerms) > 0 && !tagMode {
		ors := make([]string, 0, len(dirTerms))
		for _, d := range dirTerms {
			like := "%" + strings.ToLower(d) + "%"
			ors = append(ors, `lower(title) LIKE ? OR lower(description) LIKE ? OR lower(skills_json) LIKE ?`)
			whereArgs = append(whereArgs, like, like, like)
		}
		where = append(where, "("+strings.Join(ors, " OR ")+")")
	}
	if len(f.Companies) > 0 {
		ors := []string{}
		for _, c := range f.Companies {
			if c = strings.ToLower(strings.TrimSpace(c)); c != "" {
				ors = append(ors, `(lower(company)=? OR lower(company) LIKE ?)`)
				whereArgs = append(whereArgs, c, "%"+c+"%")
			}
		}
		if len(ors) > 0 {
			where = append(where, "("+strings.Join(ors, " OR ")+")")
		}
	} else if company := strings.TrimSpace(f.Company); company != "" {
		where = append(where, `(lower(company)=? OR lower(company) LIKE ?)`)
		whereArgs = append(whereArgs, strings.ToLower(company), "%"+strings.ToLower(company)+"%")
	}
	if loc := strings.TrimSpace(f.Location); loc != "" {
		clause, args := locationWhere(loc)
		where = append(where, clause)
		whereArgs = append(whereArgs, args...)
	}
	if len(f.Tags) > 0 {
		ph := make([]string, len(f.Tags))
		for i, t := range f.Tags {
			ph[i] = "?"
			whereArgs = append(whereArgs, t)
		}
		where = append(where, "EXISTS(SELECT 1 FROM job_direction_tags t WHERE t.job_id=job_postings.id AND t.tag IN ("+strings.Join(ph, ",")+"))")
	}
	if f.USOnly {
		where = append(where, "is_us=1")
	}
	if f.Remote {
		where = append(where, "remote=1")
	}
	if v := strings.ToLower(strings.TrimSpace(f.Visa)); v != "" {
		where = append(where, "lower(visa_signal)=?")
		whereArgs = append(whereArgs, v)
	}
	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM job_postings WHERE `+whereSQL, whereArgs...).Scan(&total); err != nil {
		return nil, err
	}

	scoreExpr, scoreArgs := scoreSQL(terms)
	order := "posted_at DESC, fetched_at DESC, id ASC"
	if len(terms) > 0 {
		order = "score DESC, " + order
	}
	query := `SELECT id,source,company,title,location,remote,url,posted_at,description,fetched_at,
		skills_json,visa_signal,` + scoreExpr + ` AS score
		FROM job_postings WHERE ` + whereSQL + ` ORDER BY ` + order + ` LIMIT ? OFFSET ?`
	// 占位符顺序必须与 SQL 文本一致：SELECT 里的 score 表达式在 WHERE 之前。
	args := append(append([]any{}, scoreArgs...), whereArgs...)
	args = append(args, limit+1, offset)
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type row struct {
		item      Item
		desc      string
		fetchedAt string
	}
	list := make([]row, 0, limit+1)
	for rows.Next() {
		var r row
		var remote int
		var skillsJSON, visa string
		var score int
		if err := rows.Scan(&r.item.ID, &r.item.Source, &r.item.Company, &r.item.Title, &r.item.Location,
			&remote, &r.item.URL, &r.item.PostedAt, &r.desc, &r.fetchedAt, &skillsJSON, &visa, &score); err != nil {
			return nil, err
		}
		r.item.Remote = remote == 1
		r.item.Skills = capStrings(parseSkillsJSON(skillsJSON), 8)
		r.item.VisaSignal = visa
		list = append(list, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 显式关闭 rows 再继续：下面 savedMap / LoadH1BAliases 还要查库。
	// defer rows.Close() 要到函数返回才释放连接——并发请求同时“持 rows 等第二条连接”
	// 会把 SQLite(4)/PG(10) 池占满并永久等待（v7.1 连接池审计根因同类；qa/v71/db-pool-audit.md）。
	// defer 保留：Scan 提前 return 的路径仍需兜底关闭。
	if err := rows.Close(); err != nil {
		return nil, err
	}
	next := ""
	if len(list) > limit {
		list = list[:limit]
		next = encodeCursor(offset + limit)
	}
	ids := make([]string, 0, len(list))
	for _, r := range list {
		ids = append(ids, r.item.ID)
	}
	saved, _ := s.savedMap(accountID, ids)
	aliases, _ := LoadH1BAliases(s.DB)
	h1bCache := map[string]H1BMatch{}
	items := make([]Item, 0, len(list))
	for _, r := range list {
		it := r.item
		it.Summary = summarize(r.desc)
		m := matchPosting(it.Title, it.Company, r.desc, it.Skills, terms)
		it.MatchScore = m.Score
		it.MatchedKeywords = m.Keywords
		it.MatchTags = capStrings(m.Tags, 3)
		if st, ok := saved[it.ID]; ok {
			it.Saved = true
			it.SaveStatus = st
		}
		h := h1bFromCache(s, it.Company, aliases, h1bCache)
		it.VisaSignal = h.Signal
		it.H1BApprovals = h.Approvals
		it.H1BFY = h.FiscalYear
		it.H1BNote = h.Note
		items = append(items, it)
	}
	return &Page{Items: items, NextCursor: next, Total: total, ResumeSkills: resumeSkills,
		Note: "岗位来自公司公开 ATS（Greenhouse / Lever）；申请在官网完成，PivotPath 不代投。H-1B 为公开历史数据，不代表保证 sponsor。"}, nil
}

func h1bFromCache(s *Service, company string, aliases map[string]string, cache map[string]H1BMatch) H1BMatch {
	if m, ok := cache[company]; ok {
		return m
	}
	m := s.lookupH1B(company, aliases)
	cache[company] = m
	return m
}

func scoreSQL(terms []scoreTerm) (string, []any) {
	var parts []string
	var args []any
	for _, t := range terms {
		like := "%" + strings.ToLower(t.text) + "%"
		if t.companyW > 0 {
			parts = append(parts, `(CASE WHEN lower(company) LIKE ? THEN `+strconv.Itoa(t.companyW)+` ELSE 0 END)`)
			args = append(args, like)
		}
		if t.titleW > 0 {
			parts = append(parts, `(CASE WHEN lower(title) LIKE ? THEN `+strconv.Itoa(t.titleW)+` ELSE 0 END)`)
			args = append(args, like)
		}
		if t.skillW > 0 {
			parts = append(parts, `(CASE WHEN lower(skills_json) LIKE ? THEN `+strconv.Itoa(t.skillW)+` ELSE 0 END)`)
			args = append(args, like)
		}
		if t.descW > 0 {
			parts = append(parts, `(CASE WHEN lower(description) LIKE ? THEN `+strconv.Itoa(t.descW)+` ELSE 0 END)`)
			args = append(args, like)
		}
	}
	if len(parts) == 0 {
		return "0", nil
	}
	return strings.Join(parts, " + "), args
}

func (s *Service) savedMap(accountID string, jobIDs []string) (map[string]string, error) {
	out := map[string]string{}
	if accountID == "" || len(jobIDs) == 0 {
		return out, nil
	}
	ph := make([]string, len(jobIDs))
	args := make([]any, 0, len(jobIDs)+1)
	args = append(args, accountID)
	for i, id := range jobIDs {
		ph[i] = "?"
		args = append(args, id)
	}
	rows, err := s.DB.Query(`SELECT job_id,status FROM job_saves WHERE account_id=? AND job_id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, status string
		if rows.Scan(&id, &status) == nil {
			out[id] = status
		}
	}
	return out, nil
}

// Get 岗位详情：返回完整 JD、匹配理由、H-1B 历史（如有）与免责声明。
func (s *Service) Get(ctx context.Context, accountID, jobID string, f Filter) (*Detail, error) {
	var d Detail
	var remote int
	var skillsJSON string
	err := s.DB.QueryRowContext(ctx, `SELECT id,source,company,title,location,remote,url,posted_at,description,
		fetched_at,skills_json,visa_signal FROM job_postings WHERE id=?`, jobID).
		Scan(&d.ID, &d.Source, &d.Company, &d.Title, &d.Location, &remote, &d.URL, &d.PostedAt,
			&d.Description, &d.FetchedAt, &skillsJSON, &d.VisaSignal)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.Remote = remote == 1
	d.Skills = capStrings(parseSkillsJSON(skillsJSON), 12)
	d.Summary = summarize(d.Description)
	var resumeSkills []string
	if strings.TrimSpace(f.ResumeID) != "" {
		resumeSkills, err = s.ResumeSkillsFor(accountID, f.ResumeID)
		if err != nil {
			return nil, err
		}
	}
	terms := buildTerms(f, resumeSkills)
	m := matchPosting(d.Title, d.Company, d.Description, d.Skills, terms)
	d.MatchScore = m.Score
	d.MatchedKeywords = m.Keywords
	d.MatchTags = capStrings(m.Tags, 3)
	d.MatchReason = m.Reason
	h := s.LookupH1B(d.Company)
	d.VisaSignal = h.Signal
	d.H1BApprovals = h.Approvals
	d.H1BFY = h.FiscalYear
	d.H1BNote = h.Note
	d.ApplyNote = "岗位来自公司公开 ATS；点击「去官网投递」将在公司网站完成申请，PivotPath 不代投、不抓 LinkedIn/Indeed。"
	if st, err := s.saveStatus(accountID, jobID); err == nil && st != "" {
		d.Saved = true
		d.SaveStatus = st
	}
	return &d, nil
}

func (s *Service) saveStatus(accountID, jobID string) (string, error) {
	if accountID == "" {
		return "", nil
	}
	var st string
	err := s.DB.QueryRow(`SELECT status FROM job_saves WHERE account_id=? AND job_id=?`, accountID, jobID).Scan(&st)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return st, err
}

type SaveResult struct {
	Saved   bool   `json:"saved"`
	Status  string `json:"status"`
	JobID   string `json:"job_id"`
	Created bool   `json:"created"`
	Note    string `json:"note"`
}

// Save 收藏/已投递；同一 (account, job) 幂等，重复保存不新增行、不降级 applied。
func (s *Service) Save(accountID, jobID, status string) (*SaveResult, error) {
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		status = "saved"
	}
	if status != "saved" && status != "applied" {
		return nil, fmt.Errorf("status 只允许 saved / applied")
	}
	var exists int
	if err := s.DB.QueryRow(`SELECT 1 FROM job_postings WHERE id=?`, jobID).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var old string
	err := s.DB.QueryRow(`SELECT status FROM job_saves WHERE account_id=? AND job_id=?`, accountID, jobID).Scan(&old)
	created := errors.Is(err, sql.ErrNoRows)
	if err != nil && !created {
		return nil, err
	}
	now := s.now().UTC().Format(timeRFC3339)
	id := saveID(accountID, jobID)
	_, err = s.DB.Exec(`INSERT INTO job_saves(id,account_id,job_id,status,created_at) VALUES(?,?,?,?,?)
		ON CONFLICT(account_id,job_id) DO UPDATE SET status=CASE
			WHEN job_saves.status='applied' THEN 'applied' ELSE excluded.status END`,
		id, accountID, jobID, status, now)
	if err != nil {
		return nil, err
	}
	var final string
	_ = s.DB.QueryRow(`SELECT status FROM job_saves WHERE account_id=? AND job_id=?`, accountID, jobID).Scan(&final)
	return &SaveResult{Saved: true, Status: final, JobID: jobID, Created: created,
		Note: "已保存到你的岗位清单；投递仍请在公司官网完成。"}, nil
}

func saveID(accountID, jobID string) string {
	sum := sha256Sum(accountID + "|" + jobID)
	return "jsv_" + sum[:16]
}

func encodeCursor(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset)))
}

func decodeCursor(s string) (int, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(string(b))
	if err != nil || n < 0 || n > 1_000_000 {
		return 0, ErrBadCursor
	}
	return n, nil
}

// ResumeSkillsFor 读本人 resume_history.full_text 并抽技能；他人/不存在统一 ErrNotFound。
func (s *Service) ResumeSkillsFor(accountID, resumeID string) ([]string, error) {
	var full string
	err := s.DB.QueryRow(`SELECT full_text FROM resume_history WHERE id=? AND account_id=?`, resumeID, accountID).Scan(&full)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return ResumeSkills(full), nil
}

/* ---------- 匹配（列表/详情共用） ---------- */

type matchResult struct {
	Score    int
	Keywords []string
	Tags     []string
	Reason   string
}

func matchPosting(title, company, desc string, skills []string, terms []scoreTerm) matchResult {
	if len(terms) == 0 {
		return matchResult{}
	}
	skillText := strings.Join(skills, " ")
	var titleHits, companyHits, skillHits, descHits, resumeHits []string
	score := 0
	add := func(dst *[]string, term string) {
		*dst = append(*dst, term)
	}
	for _, t := range terms {
		hit := false
		if t.companyW > 0 && containsTerm(company, t.text) {
			score += t.companyW
			add(&companyHits, t.text)
			hit = true
		}
		if t.titleW > 0 && containsTerm(title, t.text) {
			score += t.titleW
			add(&titleHits, t.text)
			hit = true
		}
		if t.skillW > 0 && containsTerm(skillText, t.text) {
			score += t.skillW
			add(&skillHits, t.text)
			hit = true
		}
		if t.descW > 0 && containsTerm(desc, t.text) {
			score += t.descW
			add(&descHits, t.text)
			hit = true
		}
		if hit && t.resume {
			add(&resumeHits, t.text)
		}
	}
	// 匹配标签：标题 > 技能 > 简历 > 公司 > JD，最多 6 个。
	keywords := make([]string, 0, 6)
	seenKw := map[string]bool{}
	for _, group := range [][]string{titleHits, skillHits, resumeHits, companyHits, descHits} {
		for _, k := range group {
			key := strings.ToLower(k)
			if seenKw[key] {
				continue
			}
			seenKw[key] = true
			keywords = append(keywords, k)
			if len(keywords) == 6 {
				break
			}
		}
	}
	var parts []string
	if len(titleHits) > 0 {
		parts = append(parts, "标题命中 "+joinCap(titleHits, 3))
	}
	if len(skillHits) > 0 {
		parts = append(parts, "技能标签命中 "+joinCap(skillHits, 3))
	}
	if len(companyHits) > 0 {
		parts = append(parts, "公司名命中 "+joinCap(companyHits, 2))
	}
	if len(resumeHits) > 0 {
		parts = append(parts, "与你的简历技能匹配 "+joinCap(resumeHits, 3))
	}
	if len(descHits) > 0 {
		parts = append(parts, "JD 提及 "+joinCap(descHits, 3))
	}
	return matchResult{Score: score, Keywords: keywords, Tags: keywords, Reason: strings.Join(parts, "；")}
}

func joinCap(in []string, n int) string {
	if len(in) > n {
		in = in[:n]
	}
	return strings.Join(in, "、")
}

func summarize(desc string) string {
	s := strings.Join(strings.Fields(desc), " ")
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= 260 {
		return s
	}
	cut := string(r[:260])
	if i := strings.LastIndex(cut, " "); i > 180 {
		cut = cut[:i]
	}
	return strings.TrimSpace(cut) + "…"
}

func capStrings(in []string, n int) []string {
	if n <= 0 {
		return nil
	}
	if len(in) > n {
		in = in[:n]
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

/* ---------- 地点过滤 ---------- */

var usStateAbbr = []string{"AL", "AK", "AZ", "AR", "CA", "CO", "CT", "DE", "FL", "GA", "HI", "ID", "IL", "IN",
	"IA", "KS", "KY", "LA", "ME", "MD", "MA", "MI", "MN", "MS", "MO", "MT", "NE", "NV", "NH", "NJ", "NM",
	"NY", "NC", "ND", "OH", "OK", "OR", "PA", "RI", "SC", "SD", "TN", "TX", "UT", "VT", "VA", "WA", "WV",
	"WI", "WY", "DC"}

func isUSQuery(loc string) bool {
	l := strings.ToLower(strings.TrimSpace(loc))
	switch l {
	case "united states", "united states of america", "us", "usa", "u.s.", "u.s.a.", "america":
		return true
	}
	return false
}

// locationWhere 地点过滤；“United States/US/USA”展开为美国州缩写 + Remote-USA 等常见写法，
// 避免用户在 UI 选“United States”时漏掉 “San Francisco, CA”“Remote - USA”。
func locationWhere(loc string) (string, []any) {
	if !isUSQuery(loc) {
		return "lower(location) LIKE ?", []any{"%" + strings.ToLower(strings.TrimSpace(loc)) + "%"}
	}
	ors := []string{
		"lower(location) LIKE '%united states%'",
		"lower(location) LIKE '%usa%'",
		"lower(location) LIKE '%us-remote%'",
		"lower(location) LIKE '%remote - us%'",
		"lower(location) LIKE '%remote in us%'",
		"lower(location) LIKE '%remote (us)%'",
		"lower(location) LIKE '%, us%'",
		"lower(location) LIKE '% us /%'",
		"lower(location) LIKE 'us%'",
	}
	for _, st := range usStateAbbr {
		ors = append(ors, fmt.Sprintf("lower(location) LIKE '%%, %s%%'", strings.ToLower(st)))
	}
	return "(" + strings.Join(ors, " OR ") + ")", nil
}

/* ---------- 小工具 ---------- */

func sha256Sum(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

const timeRFC3339 = "2006-01-02T15:04:05Z07:00"
