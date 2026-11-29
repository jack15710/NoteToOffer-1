// Package ledger — v7.1 brag 账本（r10）：episodes / weekly digests / growth actions。
//
// 口径（与 v7.1 交付约束一致）：
//   - **唯一数据来源 = work_events**（capture / brag / interview_harvest 三条线共用同一张表）
//     与账本自身的 episodes / weekly_digests / growth_actions；不插入任何“假埋点”，
//     不写 fact_event / analytics_events / student_events / payment_events 等事件表。
//   - 周整理是**确定性聚合**（不调 LLM、不产生 token 成本）：条目数/来源分布/标签/高光片段/
//     涉及 episode 全部来自用户真实记录；summary_text 用英文（核心内容英文，UI 中文）。
//   - episodes 删除 = 软归档（status=archived），不硬删历史行；work_events 的原文不受影响。
//   - growth_actions 允许挂在 review / weekly / direction / brag 上，但引用必须校验归属：
//     不属于当前账号的 review / brag / direction 一律 422，避免“凭空造来源”。
package ledger

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Service 账本服务（只依赖 DB）。
type Service struct{ DB *sql.DB }

func New(db *sql.DB) *Service { return &Service{DB: db} }

// Error 领域错误（httpapi 按 Code 映射状态码）。
type Error struct {
	Code string // BAD_REQUEST | NOT_FOUND | CONFLICT
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func badReq(msg string) error   { return &Error{Code: "BAD_REQUEST", Msg: msg} }
func notFound(msg string) error { return &Error{Code: "NOT_FOUND", Msg: msg} }

func nowISO() string { return time.Now().UTC().Format(time.RFC3339) }

func newID(prefix string) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s", prefix, time.Now().UnixNano(), randomish())))
	return prefix + hex.EncodeToString(h[:])[:16]
}

func randomish() string {
	return fmt.Sprintf("%d", time.Now().UnixNano()%1e9)
}

func marshal(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func nonNil(a []string) []string {
	if a == nil {
		return []string{}
	}
	return a
}

/* ---------- 通用校验 ---------- */

func validDateOrTime(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	if _, err := time.Parse("2006-01-02", s); err == nil {
		return true
	}
	if _, err := time.Parse(time.RFC3339, s); err == nil {
		return true
	}
	return false
}

func (s *Service) ownsReview(accountID, reviewID string) bool {
	if strings.TrimSpace(reviewID) == "" {
		return true
	}
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM review_runs WHERE id=? AND account_id=?`, reviewID, accountID).Scan(&n)
	return n > 0
}

func (s *Service) ownsBrag(accountID, bragID string) bool {
	if strings.TrimSpace(bragID) == "" {
		return false
	}
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM work_events WHERE id=? AND account_id=? AND status='active'`, bragID, accountID).Scan(&n)
	return n > 0
}

func (s *Service) ownsDirection(accountID, directionID string) bool {
	if strings.TrimSpace(directionID) == "" {
		return true
	}
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM directions WHERE id=? AND account_id=?`, directionID, accountID).Scan(&n)
	return n > 0
}

/* ---------- episodes ---------- */

// Episode 一段经历/项目（可挂 work_events.episode_id）。
type Episode struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Kind         string `json:"kind"`
	Org          string `json:"org"`
	Role         string `json:"role"`
	StartedAt    string `json:"started_at"`
	EndedAt      string `json:"ended_at"`
	Status       string `json:"status"`
	CreatedAt    string `json:"created_at"`
	CaptureCount int    `json:"capture_count"`
	LastCaptured string `json:"last_captured_at,omitempty"`
}

// EpisodeCapture episode 详情里的证据条目（原文 + 来源，便于“成长账本”展开）。
type EpisodeCapture struct {
	ID         string   `json:"id"`
	OccurredAt string   `json:"occurred_at"`
	Origin     string   `json:"origin"`
	Text       string   `json:"text"`
	Tags       []string `json:"tags"`
}

// EpisodeInput 创建/更新参数。更新时空字段保持原值；CaptureIDs 传指针区分“不传”和“清空”。
type EpisodeInput struct {
	Title      string    `json:"title"`
	Kind       string    `json:"kind"`
	Org        string    `json:"org"`
	Role       string    `json:"role"`
	StartedAt  string    `json:"started_at"`
	EndedAt    string    `json:"ended_at"`
	Status     string    `json:"status"`
	CaptureIDs *[]string `json:"capture_ids"`
}

var episodeStatuses = map[string]bool{"active": true, "closed": true, "archived": true}

func normalizeEpisodeStatus(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "active", nil
	}
	if !episodeStatuses[s] {
		return "", badReq("status 只能是 active | closed | archived")
	}
	return s, nil
}

// CreateEpisode 新建 episode（可同时把若干本人 capture 挂上去）。
func (s *Service) CreateEpisode(accountID string, in EpisodeInput) (*Episode, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, badReq("title 必填")
	}
	if len([]rune(title)) > 120 {
		return nil, badReq("title 不超过 120 字")
	}
	if !validDateOrTime(in.StartedAt) || !validDateOrTime(in.EndedAt) {
		return nil, badReq("started_at / ended_at 需要 YYYY-MM-DD 或 RFC3339")
	}
	status, err := normalizeEpisodeStatus(in.Status)
	if err != nil {
		return nil, err
	}
	id := newID("ep_")
	now := nowISO()
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO episodes(id,account_id,title,kind,org,role,started_at,ended_at,status,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, id, accountID, title, strings.TrimSpace(in.Kind), strings.TrimSpace(in.Org),
		strings.TrimSpace(in.Role), strings.TrimSpace(in.StartedAt), strings.TrimSpace(in.EndedAt), status, now); err != nil {
		return nil, err
	}
	if in.CaptureIDs != nil {
		if err := assignCaptures(tx, accountID, id, *in.CaptureIDs); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetEpisode(accountID, id)
}

// ListEpisodes 列表（默认全部状态；status=active|closed|archived 过滤）。
func (s *Service) ListEpisodes(accountID, status string) ([]Episode, error) {
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "" && !episodeStatuses[status] {
		return nil, badReq("status 只能是 active | closed | archived")
	}
	q := `SELECT id,title,kind,org,role,started_at,ended_at,status,created_at,
		(SELECT COUNT(1) FROM work_events w WHERE w.episode_id=e.id AND w.status='active'),
		COALESCE((SELECT MAX(w.occurred_at) FROM work_events w WHERE w.episode_id=e.id AND w.status='active'),'')
		FROM episodes e WHERE e.account_id=?`
	args := []any{accountID}
	if status != "" {
		q += ` AND e.status=?`
		args = append(args, status)
	}
	q += ` ORDER BY e.created_at DESC, e.id DESC LIMIT 200`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Episode{}
	for rows.Next() {
		var e Episode
		if err := rows.Scan(&e.ID, &e.Title, &e.Kind, &e.Org, &e.Role, &e.StartedAt, &e.EndedAt, &e.Status,
			&e.CreatedAt, &e.CaptureCount, &e.LastCaptured); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// GetEpisode 详情（含最多 100 条证据原文）。
func (s *Service) GetEpisode(accountID, id string) (*Episode, error) {
	var e Episode
	err := s.DB.QueryRow(`SELECT id,title,kind,org,role,started_at,ended_at,status,created_at,
		(SELECT COUNT(1) FROM work_events w WHERE w.episode_id=e.id AND w.status='active'),
		COALESCE((SELECT MAX(w.occurred_at) FROM work_events w WHERE w.episode_id=e.id AND w.status='active'),'')
		FROM episodes e WHERE e.id=? AND e.account_id=?`, id, accountID).
		Scan(&e.ID, &e.Title, &e.Kind, &e.Org, &e.Role, &e.StartedAt, &e.EndedAt, &e.Status, &e.CreatedAt, &e.CaptureCount, &e.LastCaptured)
	if err == sql.ErrNoRows {
		return nil, notFound("episode 不存在")
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// EpisodeCaptures episode 下的证据列表（原文；最多 100 条）。
func (s *Service) EpisodeCaptures(accountID, id string) ([]EpisodeCapture, error) {
	if _, err := s.GetEpisode(accountID, id); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(`SELECT id,occurred_at,origin,transcript_text,COALESCE(NULLIF(student_tags_json,''),tags)
		FROM work_events WHERE episode_id=? AND account_id=? AND status='active'
		ORDER BY occurred_at DESC, created_at DESC LIMIT 100`, id, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EpisodeCapture{}
	for rows.Next() {
		var c EpisodeCapture
		var tags string
		if err := rows.Scan(&c.ID, &c.OccurredAt, &c.Origin, &c.Text, &tags); err != nil {
			return nil, err
		}
		c.Tags = parseTags(tags)
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpdateEpisode 更新字段（空值保持原样）；CaptureIDs 非 nil 时整体替换该 episode 的证据归属。
func (s *Service) UpdateEpisode(accountID, id string, in EpisodeInput) (*Episode, error) {
	cur, err := s.GetEpisode(accountID, id)
	if err != nil {
		return nil, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = cur.Title
	}
	if len([]rune(title)) > 120 {
		return nil, badReq("title 不超过 120 字")
	}
	if !validDateOrTime(in.StartedAt) || !validDateOrTime(in.EndedAt) {
		return nil, badReq("started_at / ended_at 需要 YYYY-MM-DD 或 RFC3339")
	}
	status := cur.Status
	if strings.TrimSpace(in.Status) != "" {
		if status, err = normalizeEpisodeStatus(in.Status); err != nil {
			return nil, err
		}
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE episodes SET title=?,kind=?,org=?,role=?,started_at=?,ended_at=?,status=?
		WHERE id=? AND account_id=?`, title, pick(in.Kind, cur.Kind), pick(in.Org, cur.Org), pick(in.Role, cur.Role),
		pick(in.StartedAt, cur.StartedAt), pick(in.EndedAt, cur.EndedAt), status, id, accountID); err != nil {
		return nil, err
	}
	if in.CaptureIDs != nil {
		if err := assignCaptures(tx, accountID, id, *in.CaptureIDs); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetEpisode(accountID, id)
}

// ArchiveEpisode 软归档（DELETE 语义；不硬删行、不动证据原文）。
func (s *Service) ArchiveEpisode(accountID, id string) error {
	cur, err := s.GetEpisode(accountID, id)
	if err != nil {
		return err
	}
	if cur.Status == "archived" {
		return nil
	}
	_, err = s.DB.Exec(`UPDATE episodes SET status='archived' WHERE id=? AND account_id=?`, id, accountID)
	return err
}

func pick(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return strings.TrimSpace(v)
}

// assignCaptures 校验归属并把 evidence 挂到 episode；不在列表里的旧归属被清空（只清本 episode）。
func assignCaptures(tx *sql.Tx, accountID, episodeID string, ids []string) error {
	clean := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		var owner string
		err := tx.QueryRow(`SELECT account_id FROM work_events WHERE id=? AND status='active'`, id).Scan(&owner)
		if err == sql.ErrNoRows || owner != accountID {
			return badReq("记录不存在或不属于当前账号: " + id)
		}
		if err != nil {
			return err
		}
		clean = append(clean, id)
	}
	// 先清空本 episode 下不在新列表里的归属
	if len(clean) == 0 {
		if _, err := tx.Exec(`UPDATE work_events SET episode_id='' WHERE account_id=? AND episode_id=?`, accountID, episodeID); err != nil {
			return err
		}
		return nil
	}
	placeholders := strings.TrimRight(strings.Repeat("?,", len(clean)), ",")
	args := []any{accountID, episodeID}
	for _, id := range clean {
		args = append(args, id)
	}
	if _, err := tx.Exec(`UPDATE work_events SET episode_id='' WHERE account_id=? AND episode_id=? AND id NOT IN (`+placeholders+`)`, args...); err != nil {
		return err
	}
	for _, id := range clean {
		if _, err := tx.Exec(`UPDATE work_events SET episode_id=? WHERE id=? AND account_id=?`, episodeID, id, accountID); err != nil {
			return err
		}
	}
	return nil
}

/* ---------- weekly digests ---------- */

// EpisodeUpdate 周整理里“本周哪些 episode 有新证据”。
type EpisodeUpdate struct {
	EpisodeID string `json:"episode_id"`
	Title     string `json:"title"`
	Count     int    `json:"count"`
}

// WeeklyDigest 周整理结果（(account, week_start, tier) 唯一）。
type WeeklyDigest struct {
	ID             string          `json:"id"`
	WeekStart      string          `json:"week_start"`
	WeekEnd        string          `json:"week_end"`
	Tier           string          `json:"tier"`
	SummaryText    string          `json:"summary_text"`
	Keywords       []string        `json:"keywords"`
	EntryIDs       []string        `json:"entry_ids"`
	EpisodeUpdates []EpisodeUpdate `json:"episode_updates"`
	OrganizedAt    string          `json:"organized_at"`
	EntryCount     int             `json:"entry_count"`
	ByOrigin       map[string]int  `json:"by_origin"`
}

var digestTiers = map[string]bool{"free": true, "brag": true, "standard": true}

// GenerateWeeklyDigest 生成/刷新某周整理（确定性聚合，不调 LLM、不写事件表）。
func (s *Service) GenerateWeeklyDigest(accountID, weekStart, tier string) (*WeeklyDigest, error) {
	tier = strings.ToLower(strings.TrimSpace(tier))
	if tier == "" {
		tier = "free"
	}
	if !digestTiers[tier] {
		return nil, badReq("tier 只能是 free | brag | standard")
	}
	ws, err := normalizeWeekStart(weekStart)
	if err != nil {
		return nil, err
	}
	we := mustAddDays(ws, 7)
	rows, err := s.DB.Query(`SELECT id,occurred_at,origin,transcript_text,COALESCE(NULLIF(student_tags_json,''),tags),
		COALESCE(organized_json,''),COALESCE(episode_id,'')
		FROM work_events WHERE account_id=? AND status='active'
		AND date(occurred_at) >= date(?) AND date(occurred_at) < date(?)
		ORDER BY occurred_at ASC, created_at ASC LIMIT 500`, accountID, ws, we)
	if err != nil {
		return nil, err
	}
	entries := []digestEntry{}
	for rows.Next() {
		var e digestEntry
		if err := rows.Scan(&e.id, &e.occurred, &e.origin, &e.text, &e.tags, &e.organized, &e.episode); err != nil {
			rows.Close()
			return nil, err
		}
		entries = append(entries, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	byOrigin := map[string]int{}
	keywordCount := map[string]int{}
	entryIDs := []string{}
	episodeCount := map[string]int{}
	highlights := []string{}
	for _, e := range entries {
		entryIDs = append(entryIDs, e.id)
		byOrigin[orDefault(e.origin, "capture")]++
		for _, t := range parseTags(e.tags) {
			keywordCount[t]++
		}
		for _, t := range organizedTags(e.organized) {
			keywordCount[t]++
		}
		if e.episode != "" {
			episodeCount[e.episode]++
		}
		if len(highlights) < 3 {
			highlights = append(highlights, fmt.Sprintf("[%s] %s", shortDate(e.occurred), capRunes(strings.TrimSpace(e.text), 140)))
		}
	}
	keywords := topKeys(keywordCount, 8)
	episodeUpdates := []EpisodeUpdate{}
	if len(episodeCount) > 0 {
		epRows, err := s.DB.Query(`SELECT id,title FROM episodes WHERE account_id=?`, accountID)
		if err == nil {
			titles := map[string]string{}
			for epRows.Next() {
				var id, title string
				if epRows.Scan(&id, &title) == nil {
					titles[id] = title
				}
			}
			epRows.Close()
			for id, n := range episodeCount {
				title := titles[id]
				if title == "" {
					title = "(deleted episode)"
				}
				episodeUpdates = append(episodeUpdates, EpisodeUpdate{EpisodeID: id, Title: title, Count: n})
			}
			sort.Slice(episodeUpdates, func(i, j int) bool { return episodeUpdates[i].EpisodeID < episodeUpdates[j].EpisodeID })
		}
	}

	summary := buildDigestSummary(ws, we, entries, byOrigin, keywords, highlights, episodeUpdates)
	id := digestID(accountID, ws, tier)
	now := nowISO()
	if _, err := s.DB.Exec(`INSERT INTO weekly_digests(id,account_id,week_start,tier,summary_text,keywords_json,entry_ids_json,episode_updates_json,organized_at)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(account_id,week_start,tier) DO UPDATE SET
			summary_text=excluded.summary_text, keywords_json=excluded.keywords_json,
			entry_ids_json=excluded.entry_ids_json, episode_updates_json=excluded.episode_updates_json,
			organized_at=excluded.organized_at`,
		id, accountID, ws, tier, summary, marshal(keywords), marshal(entryIDs), marshal(episodeUpdates), now); err != nil {
		return nil, err
	}
	return s.GetWeeklyDigest(accountID, id)
}

// GetWeeklyDigest 读取（仅本人）。
func (s *Service) GetWeeklyDigest(accountID, id string) (*WeeklyDigest, error) {
	var d WeeklyDigest
	var kw, ids, eps string
	err := s.DB.QueryRow(`SELECT id,week_start,tier,summary_text,keywords_json,entry_ids_json,episode_updates_json,organized_at
		FROM weekly_digests WHERE id=? AND account_id=?`, id, accountID).
		Scan(&d.ID, &d.WeekStart, &d.Tier, &d.SummaryText, &kw, &ids, &eps, &d.OrganizedAt)
	if err == sql.ErrNoRows {
		return nil, notFound("周整理不存在")
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(kw), &d.Keywords)
	_ = json.Unmarshal([]byte(ids), &d.EntryIDs)
	_ = json.Unmarshal([]byte(eps), &d.EpisodeUpdates)
	d.Keywords = nonNil(d.Keywords)
	d.EntryIDs = nonNil(d.EntryIDs)
	if d.EpisodeUpdates == nil {
		d.EpisodeUpdates = []EpisodeUpdate{}
	}
	d.WeekEnd = mustAddDays(d.WeekStart, 7)
	d.EntryCount = len(d.EntryIDs)
	// 来源分布按“生成时记录下来的 entry_ids”统计（而不是读时实时窗口），保证与
	// summary_text / entry_count 同一快照。
	d.ByOrigin = s.originCountsByIDs(accountID, d.EntryIDs)
	return &d, nil
}

// ListWeeklyDigests 最近周整理（默认 12 周）。
func (s *Service) ListWeeklyDigests(accountID string, limit int) ([]WeeklyDigest, error) {
	if limit <= 0 || limit > 52 {
		limit = 12
	}
	rows, err := s.DB.Query(`SELECT id FROM weekly_digests WHERE account_id=? ORDER BY week_start DESC, tier DESC LIMIT ?`, accountID, limit)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []WeeklyDigest{}
	for _, id := range ids {
		if d, err := s.GetWeeklyDigest(accountID, id); err == nil {
			out = append(out, *d)
		}
	}
	return out, nil
}

// originCountsByIDs 按 entry_ids 统计来源分布（周整理快照口径）。
func (s *Service) originCountsByIDs(accountID string, ids []string) map[string]int {
	out := map[string]int{}
	if len(ids) == 0 {
		return out
	}
	placeholders := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
	args := []any{accountID}
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.DB.Query(`SELECT COALESCE(NULLIF(origin,''),'capture'), COUNT(1) FROM work_events
		WHERE account_id=? AND id IN (`+placeholders+`) GROUP BY 1`, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var n int
		if rows.Scan(&k, &n) == nil {
			out[k] = n
		}
	}
	return out
}

// digestEntry 生成周整理时的内部行（来自 work_events）。
type digestEntry struct {
	id, occurred, origin, text, tags, organized, episode string
}

func buildDigestSummary(ws, we string, entries []digestEntry, byOrigin map[string]int, keywords, highlights []string, eps []EpisodeUpdate) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Week of %s (UTC, %s → %s) · %d entries", ws, ws, we, len(entries)))
	if len(entries) == 0 {
		b.WriteString("\nNo brag/capture entries this week. Record one small thing next week — the ledger only uses what you actually wrote.\n")
		return b.String()
	}
	parts := []string{}
	for _, k := range []string{"brag", "capture", "interview_harvest"} {
		if n := byOrigin[k]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", k, n))
		}
	}
	for k, n := range byOrigin {
		if k != "brag" && k != "capture" && k != "interview_harvest" {
			parts = append(parts, fmt.Sprintf("%s %d", k, n))
		}
	}
	sort.Strings(parts)
	if len(parts) > 0 {
		b.WriteString("\nBy source: " + strings.Join(parts, " · "))
	}
	if len(keywords) > 0 {
		b.WriteString("\nTop tags: " + strings.Join(keywords, ", "))
	}
	if len(highlights) > 0 {
		b.WriteString("\nHighlights:")
		for _, h := range highlights {
			b.WriteString("\n- " + h)
		}
	}
	if len(eps) > 0 {
		b.WriteString("\nEpisodes touched:")
		for _, e := range eps {
			b.WriteString(fmt.Sprintf("\n- %s (%d)", e.Title, e.Count))
		}
	}
	b.WriteString("\n")
	return b.String()
}

// ---------- 小工具 ----------

func normalizeWeekStart(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		t := time.Now().UTC()
		// 周一为一周起点
		offset := (int(t.Weekday()) + 6) % 7
		return t.AddDate(0, 0, -offset).Format("2006-01-02"), nil
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return "", badReq("week_start 需要 YYYY-MM-DD")
	}
	offset := (int(t.Weekday()) + 6) % 7
	return t.AddDate(0, 0, -offset).Format("2006-01-02"), nil
}

func mustAddDays(date string, n int) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date
	}
	return t.AddDate(0, 0, n).Format("2006-01-02")
}

func digestID(accountID, week, tier string) string {
	h := sha256.Sum256([]byte(accountID + "|" + week + "|" + tier))
	return "wd_" + hex.EncodeToString(h[:8])
}

func parseTags(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}
	}
	var arr []string
	if json.Unmarshal([]byte(raw), &arr) == nil {
		out := []string{}
		for _, t := range arr {
			if t = strings.TrimSpace(t); t != "" {
				out = append(out, t)
			}
		}
		return out
	}
	return []string{}
}

func organizedTags(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return nil
	}
	var m struct {
		Tags []string `json:"tags"`
	}
	if json.Unmarshal([]byte(raw), &m) != nil {
		return nil
	}
	return m.Tags
}

func topKeys(m map[string]int, n int) []string {
	type kv struct {
		k string
		v int
	}
	list := make([]kv, 0, len(m))
	for k, v := range m {
		if k == "" {
			continue
		}
		list = append(list, kv{k, v})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].v != list[j].v {
			return list[i].v > list[j].v
		}
		return list[i].k < list[j].k
	})
	if len(list) > n {
		list = list[:n]
	}
	out := make([]string, 0, len(list))
	for _, it := range list {
		out = append(out, it.k)
	}
	return out
}

func shortDate(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func capRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

/* ---------- growth actions ---------- */

// GrowthAction 一条成长动作（来自评审缺口 / 周整理 / 用户自己）。
type GrowthAction struct {
	ID                      string   `json:"id"`
	DirectionID             string   `json:"direction_id,omitempty"`
	Source                  string   `json:"source"`
	SourceReviewID          string   `json:"source_review_id,omitempty"`
	SourceMissingEvidenceID string   `json:"source_missing_evidence_id,omitempty"`
	Title                   string   `json:"title"`
	Rationale               string   `json:"rationale"`
	Status                  string   `json:"status"`
	LinkedBragIDs           []string `json:"linked_brag_ids"`
	CreatedAt               string   `json:"created_at"`
	CompletedAt             string   `json:"completed_at,omitempty"`
}

// GrowthActionInput 创建参数。
type GrowthActionInput struct {
	DirectionID             string   `json:"direction_id"`
	Source                  string   `json:"source"`
	SourceReviewID          string   `json:"source_review_id"`
	SourceMissingEvidenceID string   `json:"source_missing_evidence_id"`
	Title                   string   `json:"title"`
	Rationale               string   `json:"rationale"`
	LinkedBragIDs           []string `json:"linked_brag_ids"`
}

var actionSources = map[string]bool{"manual": true, "review": true, "brag": true, "weekly": true, "direction": true}

// CreateGrowthAction 创建成长动作；引用（review/direction/brag）必须属于当前账号。
func (s *Service) CreateGrowthAction(accountID string, in GrowthActionInput) (*GrowthAction, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, badReq("title 必填")
	}
	if len([]rune(title)) > 200 {
		return nil, badReq("title 不超过 200 字")
	}
	source := strings.ToLower(strings.TrimSpace(in.Source))
	if source == "" {
		source = "manual"
	}
	if !actionSources[source] {
		return nil, badReq("source 只能是 manual | review | brag | weekly | direction")
	}
	if !s.ownsReview(accountID, in.SourceReviewID) {
		return nil, badReq("source_review_id 不存在或不属于当前账号")
	}
	if !s.ownsDirection(accountID, in.DirectionID) {
		return nil, badReq("direction_id 不存在或不属于当前账号")
	}
	linked := []string{}
	seen := map[string]bool{}
	for _, id := range in.LinkedBragIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		if !s.ownsBrag(accountID, id) {
			return nil, badReq("linked_brag_ids 含不存在或不属于当前账号的记录: " + id)
		}
		seen[id] = true
		linked = append(linked, id)
	}
	id := newID("ga_")
	if _, err := s.DB.Exec(`INSERT INTO growth_actions(id,account_id,direction_id,source,source_review_id,source_missing_evidence_id,
		title,rationale,status,linked_brag_ids_json,created_at,completed_at)
		VALUES(?,?,?,?,?,?,?,?,'open',?,?,'')`,
		id, accountID, strings.TrimSpace(in.DirectionID), source, strings.TrimSpace(in.SourceReviewID),
		strings.TrimSpace(in.SourceMissingEvidenceID), title, strings.TrimSpace(in.Rationale), marshal(linked), nowISO()); err != nil {
		return nil, err
	}
	return s.GetGrowthAction(accountID, id)
}

// GetGrowthAction 读取（仅本人）。
func (s *Service) GetGrowthAction(accountID, id string) (*GrowthAction, error) {
	var a GrowthAction
	var linked string
	err := s.DB.QueryRow(`SELECT id,direction_id,source,source_review_id,source_missing_evidence_id,title,rationale,status,
		linked_brag_ids_json,created_at,completed_at FROM growth_actions WHERE id=? AND account_id=?`, id, accountID).
		Scan(&a.ID, &a.DirectionID, &a.Source, &a.SourceReviewID, &a.SourceMissingEvidenceID, &a.Title, &a.Rationale,
			&a.Status, &linked, &a.CreatedAt, &a.CompletedAt)
	if err == sql.ErrNoRows {
		return nil, notFound("成长动作不存在")
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(linked), &a.LinkedBragIDs)
	a.LinkedBragIDs = nonNil(a.LinkedBragIDs)
	return &a, nil
}

// ListGrowthActions 列表（status=open|done|all，默认 all）。
func (s *Service) ListGrowthActions(accountID, status string, limit int) ([]GrowthAction, error) {
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "" && status != "open" && status != "done" && status != "all" {
		return nil, badReq("status 只能是 open | done | all")
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT id FROM growth_actions WHERE account_id=?`
	args := []any{accountID}
	if status == "open" || status == "done" {
		q += ` AND status=?`
		args = append(args, status)
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []GrowthAction{}
	for _, id := range ids {
		if a, err := s.GetGrowthAction(accountID, id); err == nil {
			out = append(out, *a)
		}
	}
	return out, nil
}

// CompleteGrowthAction 完成（幂等）：status=done + completed_at。
func (s *Service) CompleteGrowthAction(accountID, id string) (*GrowthAction, error) {
	a, err := s.GetGrowthAction(accountID, id)
	if err != nil {
		return nil, err
	}
	if a.Status == "done" {
		return a, nil
	}
	if _, err := s.DB.Exec(`UPDATE growth_actions SET status='done', completed_at=? WHERE id=? AND account_id=?`,
		nowISO(), id, accountID); err != nil {
		return nil, err
	}
	return s.GetGrowthAction(accountID, id)
}

/* ---------- summary ---------- */

// Summary 账本概览（全部来自真实 work_events + 账本表）。
type Summary struct {
	CapturesTotal  int            `json:"captures_total"`
	WeekEntries    int            `json:"week_entries"`
	ByOrigin       map[string]int `json:"by_origin"`
	Episodes       int            `json:"episodes"`
	OpenActions    int            `json:"open_actions"`
	DoneActions    int            `json:"done_actions"`
	WeeklyDigests  int            `json:"weekly_digests"`
	LastCapturedAt string         `json:"last_captured_at,omitempty"`
	LatestDigestID string         `json:"latest_digest_id,omitempty"`
}

// Summary 账本概览。
func (s *Service) Summary(accountID string) (*Summary, error) {
	out := &Summary{ByOrigin: map[string]int{}}
	rows, err := s.DB.Query(`SELECT COALESCE(NULLIF(origin,''),'capture'), COUNT(1) FROM work_events
		WHERE account_id=? AND status='active' GROUP BY 1`, accountID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k string
		var n int
		if rows.Scan(&k, &n) == nil {
			out.ByOrigin[k] = n
			out.CapturesTotal += n
		}
	}
	rows.Close()
	ws, _ := normalizeWeekStart("")
	we := mustAddDays(ws, 7)
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM work_events WHERE account_id=? AND status='active'
		AND date(occurred_at) >= date(?) AND date(occurred_at) < date(?)`, accountID, ws, we).Scan(&out.WeekEntries)
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM episodes WHERE account_id=? AND status<>'archived'`, accountID).Scan(&out.Episodes)
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM growth_actions WHERE account_id=? AND status='open'`, accountID).Scan(&out.OpenActions)
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM growth_actions WHERE account_id=? AND status='done'`, accountID).Scan(&out.DoneActions)
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM weekly_digests WHERE account_id=?`, accountID).Scan(&out.WeeklyDigests)
	_ = s.DB.QueryRow(`SELECT COALESCE(MAX(occurred_at),'') FROM work_events WHERE account_id=? AND status='active'`, accountID).Scan(&out.LastCapturedAt)
	_ = s.DB.QueryRow(`SELECT id FROM weekly_digests WHERE account_id=? ORDER BY week_start DESC LIMIT 1`, accountID).Scan(&out.LatestDigestID)
	return out, nil
}
