// entries.go — v7.1 Brag 可用性 P0：账本检索/筛选（P0-1）、待补全队列（P0-2）、活动热力图（P0-3）。
//
// 口径（用户拍板，本轮零 LLM / 零新表 / 零 schema）：
//   - 唯一数据源 = work_events（status='active'）里用户自己的记录；只读查询，不写事件表、
//     不写 analytics / 埋点、不计配额；不新增表、不改 schema。
//   - kind：按 work_events.origin 归类 —— origin='brag' → brag，其余（capture / interview_harvest /
//     历史空值）统一归 capture。历史学生 brag 行（r19 之前 origin 均为 capture）视为 capture，
//     不做数据回填（本轮不改历史）。
//   - missing 复用 student.Evidence 的六字段口径（Role/Scale/Action/Result/Number/Artifact）：
//     evidence = 六字段全空（含 evidence_json 为空/{}/[]）；number = 六字段有值但 Number 无数字。
//     evidence.tags 是能力标签，不算“有效证据”，避免“只打了标签”被当成补全。
//   - activity 按 UTC 日期聚合（date(occurred_at)），streak 与首页“连续有记录天数”同口径：
//     从今天（今天无记录则从昨天）往回数连续天数；跨时区统一 UTC。
//   - 唯一的写口是本文件末尾的用户主动补全 evidence（UPDATE 单列，不新增行、不伪造事件）。
package ledger

import (
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode"
)

/* ---------- 证据（与 student.Evidence 同形：六字段 + 能力标签） ---------- */

// Evidence 一条记录的结构化证据。JSON 形状与 student.Evidence 逐字段一致，
// 便于 iOS 复用同一套补全表单；tags 仅作能力标签，不参与“有效证据”判定。
type Evidence struct {
	Role     string   `json:"role"`
	Scale    string   `json:"scale"`
	Action   string   `json:"action"`
	Result   string   `json:"result"`
	Number   string   `json:"number"`
	Artifact string   `json:"artifact"`
	Tags     []string `json:"tags"`
}

// HasEvidence 六字段是否有任意一个非空（tags 不计）。
func (e Evidence) HasEvidence() bool {
	return strings.TrimSpace(e.Role) != "" ||
		strings.TrimSpace(e.Scale) != "" ||
		strings.TrimSpace(e.Action) != "" ||
		strings.TrimSpace(e.Result) != "" ||
		strings.TrimSpace(e.Number) != "" ||
		strings.TrimSpace(e.Artifact) != ""
}

// HasNumber Number 字段是否含数字（阿拉伯/全角/其它 Unicode 数字都算）。
func (e Evidence) HasNumber() bool {
	for _, r := range e.Number {
		if unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

// MissingKinds 该条记录还缺什么：evidence（无有效证据）| number（有证据但无数字）。
// 完整记录返回空切片（非 nil，便于 JSON 输出 []）。
func (e Evidence) MissingKinds() []string {
	if !e.HasEvidence() {
		return []string{"evidence"}
	}
	if !e.HasNumber() {
		return []string{"number"}
	}
	return []string{}
}

// Entry 账本条目（/api/ledger/entries 的 items[]，不返回学校 Console 范围的任何字段）。
type Entry struct {
	ID         string   `json:"id"`
	Text       string   `json:"text"`
	Kind       string   `json:"kind"` // capture | brag
	OccurredAt string   `json:"occurred_at"`
	Tags       []string `json:"tags"`
	Evidence   Evidence `json:"evidence"`
	Missing    []string `json:"missing"` // evidence | number；完整记录为 []
	CreatedAt  string   `json:"created_at"`
}

// EntryFilter 检索参数（q/kind/tag/from/to/missing/cursor/limit）。
type EntryFilter struct {
	Q       string
	Kind    string
	Tag     string
	From    string
	To      string
	Missing string
	Cursor  string
	Limit   int
}

// 检索上限：单账号候选行最多 2000（研究建议结果上限 200；这里留足分页余量，避免全表扫描）。
const entryCandidateLimit = 2000

var entryKinds = map[string]bool{"capture": true, "brag": true}
var entryMissing = map[string]bool{"evidence": true, "number": true}

// normalizeEntryFilter 校验/归一化参数（非法值返回 BAD_REQUEST，不做静默纠正）。
func normalizeEntryFilter(f EntryFilter) (EntryFilter, error) {
	f.Q = strings.TrimSpace(f.Q)
	f.Kind = strings.ToLower(strings.TrimSpace(f.Kind))
	f.Tag = strings.TrimSpace(f.Tag)
	f.From = strings.TrimSpace(f.From)
	f.To = strings.TrimSpace(f.To)
	f.Missing = strings.ToLower(strings.TrimSpace(f.Missing))
	f.Cursor = strings.TrimSpace(f.Cursor)

	if len([]rune(f.Q)) > 100 {
		return f, badReq("q 不超过 100 字")
	}
	if f.Kind != "" && !entryKinds[f.Kind] {
		return f, badReq("kind 只能是 capture | brag")
	}
	if f.Missing != "" && !entryMissing[f.Missing] {
		return f, badReq("missing 只能是 evidence | number")
	}
	if len([]rune(f.Tag)) > 40 {
		return f, badReq("tag 不超过 40 字")
	}
	if f.From != "" {
		if _, err := time.Parse("2006-01-02", f.From); err != nil {
			return f, badReq("from 需要 YYYY-MM-DD")
		}
	}
	if f.To != "" {
		if _, err := time.Parse("2006-01-02", f.To); err != nil {
			return f, badReq("to 需要 YYYY-MM-DD")
		}
	}
	if f.From != "" && f.To != "" && f.From > f.To {
		return f, badReq("from 不能晚于 to")
	}
	if f.Limit <= 0 {
		f.Limit = 40
	}
	if f.Limit > 50 {
		f.Limit = 50
	}
	return f, nil
}

// likePattern 生成 SQLite LIKE 参数：转义通配符，避免用户输入 % / _ 变成全表匹配。
func likePattern(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

// entryTags 标签并集：student_tags_json（brag 能力标签）→ tags（随记标签）→ organized_json.tags。
// 顺序稳定 + 去重（大小写不敏感），供 iOS 展示与 tag 筛选使用。
func entryTags(tagsRaw, studentRaw, organizedRaw string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, list := range [][]string{parseTags(studentRaw), parseTags(tagsRaw), organizedTags(organizedRaw)} {
		for _, t := range list {
			t = strings.TrimSpace(t)
			if t == "" {
				continue
			}
			key := strings.ToLower(t)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, t)
		}
	}
	return out
}

// entryKind origin → 对外 kind（见文件头口径）。
func entryKind(origin string) string {
	if strings.EqualFold(strings.TrimSpace(origin), "brag") {
		return "brag"
	}
	return "capture"
}

func parseEvidence(raw string) Evidence {
	ev := Evidence{Tags: []string{}}
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" || raw == "[]" || raw == "null" {
		return ev
	}
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		return Evidence{Tags: []string{}}
	}
	ev.Role = strings.TrimSpace(ev.Role)
	ev.Scale = strings.TrimSpace(ev.Scale)
	ev.Action = strings.TrimSpace(ev.Action)
	ev.Result = strings.TrimSpace(ev.Result)
	ev.Number = strings.TrimSpace(ev.Number)
	ev.Artifact = strings.TrimSpace(ev.Artifact)
	if ev.Tags == nil {
		ev.Tags = []string{}
	}
	return ev
}

// scanEntryRow 读一行 work_events → Entry（evidence/tag/missing 都在这一层算好）。
func scanEntryRow(sc rowScanner) (*Entry, error) {
	var (
		e                                             Entry
		origin, tagsRaw, studentRaw, evidenceRaw, org string
	)
	if err := sc.Scan(&e.ID, &e.Text, &e.OccurredAt, &e.CreatedAt, &origin,
		&tagsRaw, &studentRaw, &evidenceRaw, &org); err != nil {
		return nil, err
	}
	e.Kind = entryKind(origin)
	e.Tags = entryTags(tagsRaw, studentRaw, org)
	e.Evidence = parseEvidence(evidenceRaw)
	e.Missing = e.Evidence.MissingKinds()
	return &e, nil
}

// ListEntries 检索本人账本（游标 = "occurred_at|id"，与 /api/timeline 同款单调游标）。
// 返回：当前页 + 下一页游标（空 = 到底）+ 过滤后总数估计（total_estimate）。
func (s *Service) ListEntries(accountID string, f EntryFilter) ([]Entry, string, int, error) {
	f, err := normalizeEntryFilter(f)
	if err != nil {
		return nil, "", 0, err
	}
	q := `SELECT id,transcript_text,occurred_at,created_at,origin,tags,student_tags_json,evidence_json,
		COALESCE(organized_json,'') FROM work_events WHERE account_id=? AND status='active'`
	args := []any{accountID}
	switch f.Kind {
	case "brag":
		q += ` AND LOWER(COALESCE(origin,''))='brag'`
	case "capture":
		q += ` AND LOWER(COALESCE(origin,''))<>'brag'`
	}
	if f.Q != "" {
		like := likePattern(f.Q)
		q += ` AND (transcript_text LIKE ? ESCAPE '\' OR tags LIKE ? ESCAPE '\'` +
			` OR student_tags_json LIKE ? ESCAPE '\' OR organized_json LIKE ? ESCAPE '\')`
		args = append(args, like, like, like, like)
	}
	if f.From != "" {
		q += ` AND date(occurred_at) >= date(?)`
		args = append(args, f.From)
	}
	if f.To != "" {
		q += ` AND date(occurred_at) <= date(?)`
		args = append(args, f.To)
	}
	q += ` ORDER BY occurred_at DESC, id DESC LIMIT ` + strconv.Itoa(entryCandidateLimit)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, "", 0, err
	}
	defer rows.Close()

	filtered := []Entry{}
	for rows.Next() {
		e, err := scanEntryRow(rows)
		if err != nil {
			return nil, "", 0, err
		}
		if f.Tag != "" && !hasTag(e.Tags, f.Tag) {
			continue
		}
		if f.Missing != "" && !hasMissing(e.Missing, f.Missing) {
			continue
		}
		filtered = append(filtered, *e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", 0, err
	}
	total := len(filtered)

	// 游标：只保留严格早于 (occurred_at,id) 的行（与 SQL 的文本排序一致，不重不跳）。
	if f.Cursor != "" {
		at, id, ok := splitEntryCursor(f.Cursor)
		if !ok {
			return nil, "", 0, badReq("cursor 不合法（需要 occurred_at|id）")
		}
		start := 0
		for start < len(filtered) {
			it := filtered[start]
			if it.OccurredAt < at || (it.OccurredAt == at && it.ID < id) {
				break
			}
			start++
		}
		filtered = filtered[start:]
	}

	next := ""
	if len(filtered) > f.Limit {
		filtered = filtered[:f.Limit]
		last := filtered[len(filtered)-1]
		next = last.OccurredAt + "|" + last.ID
	}
	if filtered == nil {
		filtered = []Entry{}
	}
	return filtered, next, total, nil
}

// GetEntry 读取本人的一条记录（不存在 / 已删除 / 非本人 → NOT_FOUND，不泄漏归属）。
func (s *Service) GetEntry(accountID, id string) (*Entry, error) {
	row := s.DB.QueryRow(`SELECT id,transcript_text,occurred_at,created_at,origin,tags,student_tags_json,
		evidence_json,COALESCE(organized_json,'') FROM work_events
		WHERE id=? AND account_id=? AND status='active'`, strings.TrimSpace(id), accountID)
	e, err := scanEntryRow(row)
	if err == sql.ErrNoRows {
		return nil, notFound("记录不存在")
	}
	if err != nil {
		return nil, err
	}
	return e, nil
}

// UpdateEntryEvidence 用户主动补全证据（P0-2 的唯一写口：只 UPDATE evidence_json，
// 不新增行、不写事件表/埋点、不动其它列）。tags 传 null 时保留原值，避免误清空。
func (s *Service) UpdateEntryEvidence(accountID, id string, ev Evidence) (*Entry, error) {
	cur, err := s.GetEntry(accountID, id)
	if err != nil {
		return nil, err
	}
	if ev.Tags == nil {
		ev.Tags = cur.Evidence.Tags
	}
	ev, err = normalizeEvidenceInput(ev)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return nil, err
	}
	res, err := s.DB.Exec(`UPDATE work_events SET evidence_json=? WHERE id=? AND account_id=? AND status='active'`,
		string(raw), cur.ID, accountID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, notFound("记录不存在")
	}
	return s.GetEntry(accountID, id)
}

func normalizeEvidenceInput(ev Evidence) (Evidence, error) {
	fields := []*string{&ev.Role, &ev.Scale, &ev.Action, &ev.Result, &ev.Number, &ev.Artifact}
	for _, p := range fields {
		*p = strings.TrimSpace(*p)
		if len([]rune(*p)) > 500 {
			return ev, badReq("证据字段不超过 500 字")
		}
	}
	if len(ev.Tags) > 20 {
		return ev, badReq("tags 最多 20 个")
	}
	clean := []string{}
	seen := map[string]bool{}
	for _, t := range ev.Tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if len([]rune(t)) > 40 {
			return ev, badReq("单个 tag 不超过 40 字")
		}
		key := strings.ToLower(t)
		if seen[key] {
			continue
		}
		seen[key] = true
		clean = append(clean, t)
	}
	ev.Tags = clean
	return ev, nil
}

/* ---------- 活动热力图（P0-3） ---------- */

// ActivityDay 某一天（UTC）的记录条数。
type ActivityDay struct {
	Date  string `json:"date"`
	Count int    `json:"count"`
}

// Activity 活动热力图（最近 days 天，按 UTC 日期；total 为全部 active 记录数，与 /api/ledger 一致）。
type Activity struct {
	Days   int           `json:"days"`
	Series []ActivityDay `json:"series"`
	Streak int           `json:"streak"`
	Total  int           `json:"total"`
}

// Activity 聚合活动热力图（只读；一条 GROUP BY + 一条 streak 查询 + 一条 total）。
func (s *Service) Activity(accountID string, days int) (*Activity, error) {
	if days <= 0 {
		days = 90
	}
	if days > 366 {
		return nil, badReq("days 不超过 366")
	}
	now := time.Now().UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	start := today.AddDate(0, 0, -(days - 1))

	counts := map[string]int{}
	rows, err := s.DB.Query(`SELECT date(occurred_at), COUNT(1) FROM work_events
		WHERE account_id=? AND status='active' AND date(occurred_at) >= ?
		GROUP BY 1 ORDER BY 1`, accountID, start.Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var d string
		var n int
		if err := rows.Scan(&d, &n); err != nil {
			rows.Close()
			return nil, err
		}
		if d != "" {
			counts[d] = n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := &Activity{Days: days, Series: make([]ActivityDay, 0, days)}
	for i := 0; i < days; i++ {
		d := start.AddDate(0, 0, i).Format("2006-01-02")
		out.Series = append(out.Series, ActivityDay{Date: d, Count: counts[d]})
	}

	// 连续天数：从今天（今天无记录则从昨天）往回数（与首页“连续有记录天数”同口径）。
	dayset := map[string]bool{}
	drows, err := s.DB.Query(`SELECT DISTINCT COALESCE(date(occurred_at),'') FROM work_events
		WHERE account_id=? AND status='active' AND occurred_at<>'' ORDER BY 1 DESC LIMIT 400`, accountID)
	if err != nil {
		return nil, err
	}
	for drows.Next() {
		var d string
		if err := drows.Scan(&d); err != nil {
			drows.Close()
			return nil, err
		}
		if d != "" {
			dayset[d] = true
		}
	}
	drows.Close()
	if err := drows.Err(); err != nil {
		return nil, err
	}
	cursor := today
	if !dayset[cursor.Format("2006-01-02")] {
		cursor = cursor.AddDate(0, 0, -1)
	}
	for dayset[cursor.Format("2006-01-02")] {
		out.Streak++
		cursor = cursor.AddDate(0, 0, -1)
		if out.Streak > 365 {
			break
		}
	}

	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM work_events WHERE account_id=? AND status='active'`,
		accountID).Scan(&out.Total); err != nil {
		return nil, err
	}
	return out, nil
}

/* ---------- 小工具 ---------- */

func hasTag(tags []string, want string) bool {
	for _, t := range tags {
		if strings.EqualFold(strings.TrimSpace(t), want) {
			return true
		}
	}
	return false
}

func hasMissing(missing []string, want string) bool {
	for _, m := range missing {
		if m == want {
			return true
		}
	}
	return false
}

func splitEntryCursor(cursor string) (string, string, bool) {
	i := strings.LastIndex(cursor, "|")
	if i <= 0 || i == len(cursor)-1 {
		return "", "", false
	}
	return cursor[:i], cursor[i+1:], true
}

// rowScanner *sql.Row / *sql.Rows 的共同扫描口（便于 Get 与 List 复用解析）。
type rowScanner interface{ Scan(dest ...any) error }
