// Package reviewasset — v7.1 r28：评审资产（每份简历版本一条）。
//
// 背景：P1 评审产出五席描述/关注点、consolidated_findings（问题/严重度/证据）、
// 风险/缺口/关键词；P2 生成新简历版本时把这份资产绑定到新的 history_id。
// 面试 Create 按用户选中的简历版本读取资产，用该版本的评审问题 + 所选主面试官出题，
// 不再取账号「最近一份 reported」深挖（那会把 A 版简历的问题带进 B 版的面试）。
//
// 归一原则（只搬运、不编造）：
//   - 五席映射与 r26 一致：Ruth/Vera/Dean/Sterling；
//     P1 的 HR_EXPERT→Ruth、INITIAL_INTERVIEWER→Vera、HIRING_MANAGER→Dean、
//     COMPANY_EXECUTIVE→Sterling；AI_SCREENING_EXPERT 的发现归入 Ruth（初筛镜头）。
//   - findings/risks/evidence 的文本只来自 P1 的 panel/expert_assessments/
//     consolidated_findings/missing_evidence_items/keyword_plan；
//   - 找不到的字段留空，不猜、不补写评审结论。
package reviewasset

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	SourceReview   = "review"
	SourceVariant  = "variant"
	SourceBackfill = "backfill"

	// DefaultSeat 评审本身没有主面试官；资产的主席按 r26 默认 Ruth 归一。
	DefaultSeat = "ruth"
)

var seatOrder = []string{"ruth", "vera", "dean", "sterling"}

var seatNames = map[string]string{
	"ruth":     "Ruth · 守门人",
	"vera":     "Vera · 测谎仪",
	"dean":     "Dean · Bar Raiser",
	"sterling": "Sterling · 最终 Boss",
}

// 固定席位镜头（只用于 panel 缺该席结构化描述时的席位说明；不是评审发现）。
var seatCharters = map[string]string{
	"ruth":     "全景初筛：项目/产出/基本技能/年限/硬性条件，过或不过的第一道闸；六秒筛选 + 证据优先",
	"vera":     "真实性核查：指标矛盾、技能宣称与实证、时间线与规模合理性；技术真实度优先",
	"dean":     "用人经理：90 天能否接住岗位问题、承重墙经历深挖；管理落地优先",
	"sterling": "高管镜头：成长轨迹、天花板、战略层成色；性格与眼缘优先",
}

// P1 五席 expert_id → r26 四席；AI_SCREENING_EXPERT 不是独立席位，其发现归 Ruth。
var expertSeat = map[string]string{
	"HR_EXPERT":           "ruth",
	"AI_SCREENING_EXPERT": "ruth",
	"INITIAL_INTERVIEWER": "vera",
	"HIRING_MANAGER":      "dean",
	"COMPANY_EXECUTIVE":   "sterling",
}

var seatExperts = map[string][]string{
	"ruth":     {"HR_EXPERT", "AI_SCREENING_EXPERT"},
	"vera":     {"INITIAL_INTERVIEWER"},
	"dean":     {"HIRING_MANAGER"},
	"sterling": {"COMPANY_EXECUTIVE"},
}

// Asset review_assets 行（字段与迁移 59 一一对应）。
type Asset struct {
	ID              string
	AccountID       string
	ReviewID        string
	HistoryID       string
	SnapshotID      string
	TargetRole      string
	CompanyName     string
	JDHash          string
	Seat            string
	SeatDescription string
	SeatFocus       string
	FindingsJSON    string
	RisksJSON       string
	EvidenceJSON    string
	PanelJSON       string
	ScoreJSON       string
	Source          string
	CreatedAt       string
}

// BuildInput P2/backfill 归一入参。
type BuildInput struct {
	AccountID   string
	ReviewID    string
	HistoryID   string
	SnapshotID  string
	TargetRole  string
	CompanyName string
	JDHash      string
	Seat        string
	Source      string
	Raw         map[string]any // P1 JSON（panel/expert_assessments/consolidated_findings/...）
	Derived     map[string]any // review_runs.derived_json（findings 兜底）
	ScoreJSON   string         // review_runs.score_json
	CreatedAt   string
}

// SeatPanel 单席归一结果（panel_json.seats[seat]）。
type SeatPanel struct {
	Seat            string    `json:"seat"`
	ExpertID        string    `json:"expert_id"`
	SeatName        string    `json:"seat_name"`
	Description     string    `json:"description"`
	Focus           string    `json:"focus"`
	Conclusion      string    `json:"conclusion"`
	Decision        string    `json:"decision"`
	Confidence      string    `json:"confidence"`
	Observations    []string  `json:"observations,omitempty"`
	ScoreBasis      string    `json:"score_basis,omitempty"`
	CriterionScores []float64 `json:"criterion_scores,omitempty"`
}

// Finding 归一后的问题（findings_json）。
type Finding struct {
	ID             string   `json:"finding_id"`
	Seat           string   `json:"seat,omitempty"`
	Seats          []string `json:"seats,omitempty"`
	Experts        []string `json:"expert_ids,omitempty"`
	Type           string   `json:"type,omitempty"`
	Severity       string   `json:"severity,omitempty"` // P0/P1/P2/P3
	Problem        string   `json:"problem"`
	Detail         string   `json:"detail,omitempty"`
	Evidence       string   `json:"evidence,omitempty"`
	SourceIDs      []string `json:"resume_source_ids,omitempty"`
	RequirementIDs []string `json:"jd_requirement_ids,omitempty"`
	Recommendation string   `json:"recommendation,omitempty"`
}

// Risk 风险/缺口（risks_json）：来自非 strength findings + missing_evidence_items。
type Risk struct {
	Seat     string   `json:"seat,omitempty"`
	Seats    []string `json:"seats,omitempty"`
	Kind     string   `json:"kind,omitempty"`
	Severity string   `json:"severity,omitempty"`
	Text     string   `json:"text"`
	Evidence string   `json:"evidence,omitempty"`
}

// Evidence 该席可引用证据（evidence_json）：P1 的 observations 原句 + 依据 ID。
type Evidence struct {
	Seat      string   `json:"seat,omitempty"`
	FindingID string   `json:"finding_id,omitempty"`
	Text      string   `json:"text"`
	SourceIDs []string `json:"source_ids,omitempty"`
}

type panelDoc struct {
	Seats       map[string]SeatPanel `json:"seats"`
	ATS         *SeatPanel           `json:"ats,omitempty"`
	ExpertOrder []string             `json:"expert_order,omitempty"`
	Keywords    []string             `json:"keywords,omitempty"`
	Synthesis   map[string]any       `json:"synthesis,omitempty"`
}

// NewID 生成 review_assets.id（ra_ 前缀）。
func NewID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "ra_" + hex.EncodeToString(b)
}

// NormalizeSeat 席位归一（空/未知 → ruth，与 r26 一致）。
func NormalizeSeat(seat string) string {
	v := strings.ToLower(strings.TrimSpace(seat))
	if _, ok := seatNames[v]; ok {
		return v
	}
	return DefaultSeat
}

// SeatName 席位展示名（与 r26 seatMeta 一致）。
func SeatName(seat string) string {
	if n, ok := seatNames[NormalizeSeat(seat)]; ok {
		return n
	}
	return seatNames[DefaultSeat]
}

// SeatForExpert P1 expert_id → r26 席位（未知返回空）。
func SeatForExpert(expertID string) string {
	return expertSeat[strings.ToUpper(strings.TrimSpace(expertID))]
}

// ExpertsForSeat 席位 → P1 expert_id 列表。
func ExpertsForSeat(seat string) []string {
	out := append([]string{}, seatExperts[NormalizeSeat(seat)]...)
	return out
}

// Build 从 P1 JSON（+ derived 兜底）归一出一份资产。any 字段缺失都不报错。
func Build(in BuildInput) *Asset {
	seat := NormalizeSeat(in.Seat)
	src := strings.TrimSpace(in.Source)
	if src == "" {
		src = SourceReview
	}
	createdAt := strings.TrimSpace(in.CreatedAt)
	if createdAt == "" {
		createdAt = time.Now().UTC().Format(time.RFC3339)
	}
	a := &Asset{
		ID: NewID(), AccountID: in.AccountID, ReviewID: in.ReviewID, HistoryID: in.HistoryID,
		SnapshotID: in.SnapshotID, TargetRole: strings.TrimSpace(in.TargetRole),
		CompanyName: strings.TrimSpace(in.CompanyName), JDHash: strings.TrimSpace(in.JDHash),
		Seat: seat, Source: src, CreatedAt: createdAt,
		FindingsJSON: "[]", RisksJSON: "[]", EvidenceJSON: "[]", PanelJSON: "{}", ScoreJSON: "{}",
	}
	if in.Raw == nil {
		a.SeatDescription = seatCharters[seat]
		return a
	}
	panel := normalizePanel(in.Raw)
	seats, ats := buildSeatPanels(panel, in.Raw)
	findings := buildFindings(in.Raw, in.Derived)
	risks := buildRisks(findings, in.Raw)
	evidence := buildEvidence(findings, panel, in.Raw)
	keywords := buildKeywords(in.Raw)
	synthesis := mapOf(in.Raw["synthesis"])

	if sp, ok := seats[seat]; ok {
		a.SeatDescription = sp.Description
		a.SeatFocus = sp.Focus
	}
	if strings.TrimSpace(a.SeatDescription) == "" {
		a.SeatDescription = seatCharters[seat]
	}
	if strings.TrimSpace(a.SeatFocus) == "" {
		a.SeatFocus = "该席在本版评审中没有留下结构化关注点；按席位镜头 + 简历 + 岗位出题，不编造评审结论。"
	}

	doc := panelDoc{Seats: seats, ATS: ats, Keywords: keywords, Synthesis: synthesis}
	for _, f := range findings {
		doc.ExpertOrder = append(doc.ExpertOrder, f.Experts...)
	}
	doc.ExpertOrder = dedupeStrings(doc.ExpertOrder)
	a.PanelJSON = marshal(doc)
	a.FindingsJSON = marshal(findings)
	a.RisksJSON = marshal(risks)
	a.EvidenceJSON = marshal(evidence)
	a.ScoreJSON = normalizeScore(in.ScoreJSON, in.Raw)
	return a
}

type panelRaw struct {
	ExpertID   string
	Title      string
	Expertise  string
	Rationale  string
	Assessment map[string]any
}

func normalizePanel(raw map[string]any) map[string]panelRaw {
	out := map[string]panelRaw{}
	for _, item := range arrayOf(raw["panel"]) {
		m := mapOf(item)
		id := strings.ToUpper(strings.TrimSpace(stringOf(m["expert_id"])))
		if id == "" {
			continue
		}
		p := out[id]
		p.ExpertID = id
		p.Title = strings.TrimSpace(stringOf(m["simulated_professional_title"]))
		p.Expertise = strings.TrimSpace(stringOf(m["expertise"]))
		p.Rationale = strings.TrimSpace(stringOf(m["selection_rationale"]))
		out[id] = p
	}
	for _, item := range arrayOf(raw["expert_assessments"]) {
		m := mapOf(item)
		id := strings.ToUpper(strings.TrimSpace(stringOf(m["expert_id"])))
		if id == "" {
			continue
		}
		p := out[id]
		p.ExpertID = id
		p.Assessment = m
		out[id] = p
	}
	return out
}

func buildSeatPanels(panel map[string]panelRaw, raw map[string]any) (map[string]SeatPanel, *SeatPanel) {
	seats := map[string]SeatPanel{}
	for _, seat := range seatOrder {
		experts := seatExperts[seat]
		primary := experts[0]
		sp := SeatPanel{Seat: seat, ExpertID: primary, SeatName: seatNames[seat]}
		if p, ok := panel[primary]; ok {
			sp.Description = joinNonEmpty("；", []string{
				p.Title, prefixIf("专长：", p.Expertise), prefixIf("入选理由：", p.Rationale),
			})
			sp.Focus, sp.Conclusion, sp.Decision, sp.Confidence, sp.Observations, sp.ScoreBasis, sp.CriterionScores =
				assessmentView(p.Assessment, seat)
		}
		if strings.TrimSpace(sp.Description) == "" {
			sp.Description = seatCharters[seat]
		}
		if strings.TrimSpace(sp.Focus) == "" {
			sp.Focus = seatCharters[seat]
		}
		seats[seat] = sp
	}
	var ats *SeatPanel
	if p, ok := panel["AI_SCREENING_EXPERT"]; ok {
		sp := SeatPanel{Seat: "", ExpertID: "AI_SCREENING_EXPERT", SeatName: "AI 初筛（归入 Ruth 镜头）"}
		sp.Description = joinNonEmpty("；", []string{p.Title, prefixIf("专长：", p.Expertise), prefixIf("入选理由：", p.Rationale)})
		sp.Focus, sp.Conclusion, sp.Decision, sp.Confidence, sp.Observations, sp.ScoreBasis, sp.CriterionScores =
			assessmentView(p.Assessment, "ruth")
		ats = &sp
	}
	_ = raw
	return seats, ats
}

func assessmentView(m map[string]any, seat string) (focus, conclusion, decision, confidence string, observations []string, scoreBasis string, scores []float64) {
	if m == nil {
		return
	}
	for _, o := range arrayOf(m["observations"]) {
		if t := strings.TrimSpace(stringOf(o)); t != "" {
			observations = append(observations, capRunes(t, 300))
		}
	}
	scoreBasis = strings.TrimSpace(stringOf(m["score_basis"]))
	decision = strings.TrimSpace(stringOf(m["decision"]))
	confidence = strings.TrimSpace(stringOf(m["confidence"]))
	conclusion = strings.TrimSpace(stringOf(m["decision_rationale"]))
	if decision != "" && conclusion != "" {
		conclusion = decision + "：" + conclusion
	} else if decision != "" {
		conclusion = decision
	}
	// 关注点 = 模型给的 score_basis（自述评分依据）+ 前 2 条 observation。
	focus = scoreBasis
	if len(observations) > 0 {
		extra := strings.Join(observations[:minInt(2, len(observations))], "；")
		if focus != "" {
			focus += "；"
		}
		focus += extra
	}
	if strings.TrimSpace(focus) == "" {
		focus = seatCharters[seat]
	}
	for _, v := range arrayOf(m["criterion_scores"]) {
		if f, ok := floatOf(v); ok {
			scores = append(scores, f)
		}
	}
	return
}

func buildFindings(raw map[string]any, derived map[string]any) []Finding {
	items := arrayOf(raw["consolidated_findings"])
	if len(items) == 0 && derived != nil {
		items = arrayOf(derived["findings"])
	}
	out := []Finding{}
	for _, item := range items {
		m := mapOf(item)
		if len(m) == 0 {
			continue
		}
		f := Finding{
			ID:             strings.TrimSpace(stringOf(m["finding_id"])),
			Experts:        upperStrings(m["expert_ids"]),
			Type:           strings.TrimSpace(stringOf(m["type"])),
			Severity:       strings.ToUpper(strings.TrimSpace(stringOf(m["priority"]))),
			Problem:        strings.TrimSpace(stringOf(m["title"])),
			Detail:         strings.TrimSpace(stringOf(m["explanation"])),
			SourceIDs:      stringsOf(m["resume_source_ids"]),
			RequirementIDs: stringsOf(m["jd_requirement_ids"]),
			Recommendation: strings.TrimSpace(stringOf(m["recommendation"])),
		}
		if f.Problem == "" {
			f.Problem = firstSentence(f.Detail)
		}
		if f.Problem == "" {
			continue
		}
		if f.Severity == "" {
			f.Severity = "P2"
		}
		// 严重度/证据：问题行必须能看出「多严重 + 凭什么」。
		evParts := []string{}
		if len(f.SourceIDs) > 0 {
			evParts = append(evParts, strings.Join(f.SourceIDs, ","))
		}
		if status := strings.TrimSpace(stringOf(m["evidence_status"])); status != "" {
			evParts = append(evParts, "状态:"+status)
		}
		if impact := strings.TrimSpace(stringOf(m["practical_impact"])); impact != "" {
			evParts = append(evParts, "影响:"+capRunes(impact, 160))
		}
		f.Evidence = strings.Join(evParts, "；")
		for _, e := range f.Experts {
			if seat := SeatForExpert(e); seat != "" {
				f.Seats = append(f.Seats, seat)
			}
		}
		f.Seats = dedupeSeats(f.Seats)
		if len(f.Seats) > 0 {
			f.Seat = f.Seats[0]
		}
		out = append(out, f)
	}
	return out
}

func buildRisks(findings []Finding, raw map[string]any) []Risk {
	out := []Risk{}
	seen := map[string]bool{}
	add := func(r Risk) {
		key := r.Kind + "|" + r.Text
		if strings.TrimSpace(r.Text) == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, r)
	}
	for _, f := range findings {
		if strings.EqualFold(f.Type, "strength") {
			continue
		}
		add(Risk{Seat: f.Seat, Seats: f.Seats, Kind: f.Type, Severity: f.Severity, Text: f.Problem, Evidence: f.Evidence})
	}
	for _, item := range arrayOf(raw["missing_evidence_items"]) {
		m := mapOf(item)
		desc := strings.TrimSpace(stringOf(m["description"]))
		if desc == "" {
			continue
		}
		ids := stringsOf(m["resume_source_ids"])
		ev := strings.Join(ids, ",")
		if need := strings.TrimSpace(stringOf(m["needed_to_resolve"])); need != "" {
			if ev != "" {
				ev += "；"
			}
			ev += "需补：" + capRunes(need, 160)
		}
		add(Risk{Kind: "missing_evidence", Severity: "P1", Text: capRunes(desc, 240), Evidence: ev})
	}
	return out
}

func buildEvidence(findings []Finding, panel map[string]panelRaw, raw map[string]any) []Evidence {
	out := []Evidence{}
	seen := map[string]bool{}
	add := func(e Evidence) {
		key := e.Seat + "|" + e.Text
		if strings.TrimSpace(e.Text) == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, e)
	}
	for _, seat := range seatOrder {
		for _, expert := range seatExperts[seat] {
			p, ok := panel[expert]
			if !ok || p.Assessment == nil {
				continue
			}
			for _, o := range arrayOf(p.Assessment["observations"]) {
				t := strings.TrimSpace(stringOf(o))
				if t == "" {
					continue
				}
				add(Evidence{Seat: seat, Text: capRunes(t, 240), SourceIDs: idsIn(t)})
			}
		}
	}
	// 问题本身也作为证据行（带简历依据 ID），保证每个席至少能抽到 2–3 条。
	for _, f := range findings {
		if strings.EqualFold(f.Type, "strength") {
			continue
		}
		for _, seat := range f.Seats {
			add(Evidence{Seat: seat, FindingID: f.ID, Text: capRunes(f.Problem+"："+f.Detail, 260), SourceIDs: f.SourceIDs})
		}
	}
	_ = raw
	return out
}

func buildKeywords(raw map[string]any) []string {
	kp := mapOf(raw["keyword_plan"])
	out := []string{}
	for _, item := range arrayOf(kp["terms_to_add_or_strengthen"]) {
		switch v := item.(type) {
		case string:
			out = append(out, strings.TrimSpace(v))
		default:
			m := mapOf(item)
			if t := strings.TrimSpace(stringOf(m["term"])); t != "" {
				out = append(out, t)
			}
		}
	}
	for _, item := range arrayOf(kp["terms_not_to_claim_without_evidence"]) {
		if t := strings.TrimSpace(stringOf(item)); t != "" {
			out = append(out, t)
		}
	}
	out = dedupeStrings(out)
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

func normalizeScore(scoreJSON string, raw map[string]any) string {
	m := map[string]any{}
	if strings.TrimSpace(scoreJSON) != "" {
		_ = json.Unmarshal([]byte(scoreJSON), &m)
	}
	if len(m) == 0 {
		if sc := mapOf(raw["scorecard"]); len(sc) > 0 {
			m = sc
		}
	}
	return marshal(m)
}

// ParseJSON 解析 P1 输出（兼容 Markdown 围栏与模型把 JSON 拆成多个顶层对象）。
func ParseJSON(text string) (map[string]any, error) {
	t := strings.TrimSpace(text)
	t = strings.TrimPrefix(t, "```json")
	t = strings.TrimPrefix(t, "```")
	if i := strings.Index(t, "{"); i >= 0 {
		t = t[i:]
	}
	if j := strings.LastIndex(t, "}"); j >= 0 {
		t = t[:j+1]
	}
	if m, err := decodeMerged(t); err == nil {
		return m, nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(t), &m); err == nil {
		return m, nil
	}
	return nil, fmt.Errorf("P1 JSON 解析失败")
}

func decodeMerged(t string) (map[string]any, error) {
	spans := splitTopLevelObjects(t)
	if len(spans) == 0 {
		return nil, fmt.Errorf("no json object")
	}
	merged := map[string]any{}
	ok := 0
	for _, span := range spans {
		var m map[string]any
		if json.Unmarshal([]byte(span), &m) != nil {
			continue
		}
		ok++
		mergeObject(merged, m)
	}
	if ok == 0 {
		return nil, fmt.Errorf("no parseable json object")
	}
	return merged, nil
}

func splitTopLevelObjects(t string) []string {
	out := []string{}
	depth, start := 0, -1
	inStr, esc := false, false
	for i := 0; i < len(t); i++ {
		c := t[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			switch c {
			case '\\':
				esc = true
			case '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			if depth == 0 {
				start = i
			}
			depth++
		case '}':
			if depth > 0 {
				depth--
				if depth == 0 && start >= 0 {
					out = append(out, t[start:i+1])
					start = -1
				}
			}
		}
	}
	return out
}

func mergeObject(dst, src map[string]any) {
	for k, v := range src {
		cur, exists := dst[k]
		if !exists {
			dst[k] = v
			continue
		}
		dm, ok1 := cur.(map[string]any)
		sm, ok2 := v.(map[string]any)
		if ok1 && ok2 {
			mergeObject(dm, sm)
		}
	}
}

/* ---------- DB ---------- */

const assetCols = `id,account_id,review_id,history_id,snapshot_id,target_role,company_name,jd_hash,seat,
	seat_description,seat_focus,findings_json,risks_json,evidence_json,panel_json,score_json,source,created_at`

// GetByHistory 按简历版本读资产（owner 过滤）。无资产返回 sql.ErrNoRows。
func GetByHistory(db *sql.DB, accountID, historyID string) (*Asset, error) {
	if db == nil || strings.TrimSpace(accountID) == "" || strings.TrimSpace(historyID) == "" {
		return nil, sql.ErrNoRows
	}
	return scanAsset(db.QueryRow(`SELECT `+assetCols+` FROM review_assets WHERE account_id=? AND history_id=?`, accountID, historyID))
}

// GetByID 按资产 id 读（owner 过滤）。
func GetByID(db *sql.DB, accountID, id string) (*Asset, error) {
	if db == nil || strings.TrimSpace(accountID) == "" || strings.TrimSpace(id) == "" {
		return nil, sql.ErrNoRows
	}
	return scanAsset(db.QueryRow(`SELECT `+assetCols+` FROM review_assets WHERE account_id=? AND id=?`, accountID, id))
}

func scanAsset(row *sql.Row) (*Asset, error) {
	var a Asset
	if err := row.Scan(&a.ID, &a.AccountID, &a.ReviewID, &a.HistoryID, &a.SnapshotID, &a.TargetRole, &a.CompanyName, &a.JDHash,
		&a.Seat, &a.SeatDescription, &a.SeatFocus, &a.FindingsJSON, &a.RisksJSON, &a.EvidenceJSON,
		&a.PanelJSON, &a.ScoreJSON, &a.Source, &a.CreatedAt); err != nil {
		return nil, err
	}
	a.Seat = NormalizeSeat(a.Seat)
	if strings.TrimSpace(a.FindingsJSON) == "" {
		a.FindingsJSON = "[]"
	}
	if strings.TrimSpace(a.RisksJSON) == "" {
		a.RisksJSON = "[]"
	}
	if strings.TrimSpace(a.EvidenceJSON) == "" {
		a.EvidenceJSON = "[]"
	}
	if strings.TrimSpace(a.PanelJSON) == "" {
		a.PanelJSON = "{}"
	}
	if strings.TrimSpace(a.ScoreJSON) == "" {
		a.ScoreJSON = "{}"
	}
	return &a, nil
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// Insert 写资产；UNIQUE(history_id) 冲突时保留已有（不覆盖）。
func Insert(db *sql.DB, a *Asset) (bool, error) {
	if db == nil || a == nil {
		return false, nil
	}
	return insertExec(db, a)
}

// InsertTx 在 P2 finalize 事务内写资产（原子绑定新 history）。
func InsertTx(tx *sql.Tx, a *Asset) (bool, error) {
	if tx == nil || a == nil {
		return false, nil
	}
	return insertExec(tx, a)
}

func insertExec(e execer, a *Asset) (bool, error) {
	if strings.TrimSpace(a.ID) == "" {
		a.ID = NewID()
	}
	if strings.TrimSpace(a.CreatedAt) == "" {
		a.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	a.Seat = NormalizeSeat(a.Seat)
	if strings.TrimSpace(a.Source) == "" {
		a.Source = SourceReview
	}
	if strings.TrimSpace(a.FindingsJSON) == "" {
		a.FindingsJSON = "[]"
	}
	if strings.TrimSpace(a.RisksJSON) == "" {
		a.RisksJSON = "[]"
	}
	if strings.TrimSpace(a.EvidenceJSON) == "" {
		a.EvidenceJSON = "[]"
	}
	if strings.TrimSpace(a.PanelJSON) == "" {
		a.PanelJSON = "{}"
	}
	if strings.TrimSpace(a.ScoreJSON) == "" {
		a.ScoreJSON = "{}"
	}
	res, err := e.Exec(`INSERT INTO review_assets(id,account_id,review_id,history_id,snapshot_id,target_role,company_name,jd_hash,seat,
		seat_description,seat_focus,findings_json,risks_json,evidence_json,panel_json,score_json,source,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(history_id) DO NOTHING`,
		a.ID, a.AccountID, a.ReviewID, a.HistoryID, a.SnapshotID, a.TargetRole, a.CompanyName, a.JDHash,
		a.Seat, a.SeatDescription, a.SeatFocus, a.FindingsJSON, a.RisksJSON, a.EvidenceJSON,
		a.PanelJSON, a.ScoreJSON, a.Source, a.CreatedAt)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// CloneForVariant 把父版本的评审资产复制到 variant 新版本（source=variant/backfill）。
// seat 沿用父资产的主席（variant 没有自己的主面试官）；目标岗位/公司/ JD 用 variant 的。
func CloneForVariant(parent *Asset, accountID, historyID, targetRole, companyName, jdHash, source, createdAt string) *Asset {
	if parent == nil {
		return nil
	}
	seat := NormalizeSeat(parent.Seat)
	desc, focus := parent.SeatDescription, parent.SeatFocus
	if panel := parent.Panel(); panel != nil {
		if sp, ok := panel.Seats[seat]; ok {
			if strings.TrimSpace(sp.Description) != "" {
				desc = sp.Description
			}
			if strings.TrimSpace(sp.Focus) != "" {
				focus = sp.Focus
			}
		}
	}
	if strings.TrimSpace(desc) == "" {
		desc = seatCharters[seat]
	}
	if strings.TrimSpace(focus) == "" {
		focus = seatCharters[seat]
	}
	src := strings.TrimSpace(source)
	if src == "" {
		src = SourceVariant
	}
	if strings.TrimSpace(createdAt) == "" {
		createdAt = time.Now().UTC().Format(time.RFC3339)
	}
	role := strings.TrimSpace(targetRole)
	if role == "" {
		role = parent.TargetRole
	}
	return &Asset{
		ID: NewID(), AccountID: accountID, ReviewID: parent.ReviewID, HistoryID: historyID,
		SnapshotID: parent.SnapshotID, TargetRole: role, CompanyName: strings.TrimSpace(companyName),
		JDHash: strings.TrimSpace(jdHash), Seat: seat, SeatDescription: desc, SeatFocus: focus,
		FindingsJSON: parent.FindingsJSON, RisksJSON: parent.RisksJSON, EvidenceJSON: parent.EvidenceJSON,
		PanelJSON: parent.PanelJSON, ScoreJSON: parent.ScoreJSON, Source: src, CreatedAt: createdAt,
	}
}

// Backfill 旧数据安全回填（幂等、不覆盖已有、找不到 history_id 跳过）：
//  1. rewrite_runs.new_history_id + review_runs.p1_output/derived/score → source=backfill；
//  2. variant_runs.output_history_id 有父资产 → 复制（source=backfill）。
func Backfill(db *sql.DB, limit int) (int, error) {
	if db == nil {
		return 0, nil
	}
	if limit <= 0 {
		limit = 5000
	}
	n := 0
	rows, err := db.Query(`SELECT w.account_id, w.review_id, w.new_history_id, COALESCE(r.snapshot_id,''),
			COALESCE(r.target_role,''), COALESCE(r.company_name,''), COALESCE(r.jd_hash,''),
			COALESCE(r.p1_output,''), COALESCE(r.derived_json,''), COALESCE(r.score_json,'')
		FROM rewrite_runs w
		JOIN review_runs r ON r.id=w.review_id AND r.account_id=w.account_id
		JOIN resume_history h ON h.id=w.new_history_id AND h.account_id=w.account_id
		WHERE COALESCE(w.new_history_id,'')<>'' AND w.status IN ('done','needs_attention') AND r.status='done'
		  AND COALESCE(r.p1_output,'')<>''
		  AND NOT EXISTS (SELECT 1 FROM review_assets a WHERE a.history_id=w.new_history_id)
		ORDER BY w.completed_at ASC LIMIT ?`, limit)
	if err != nil {
		return 0, err
	}
	type cand struct {
		accountID, reviewID, historyID, snapshotID, targetRole, company, jdHash, p1, derived, score string
	}
	var items []cand
	for rows.Next() {
		var c cand
		if rows.Scan(&c.accountID, &c.reviewID, &c.historyID, &c.snapshotID, &c.targetRole, &c.company, &c.jdHash, &c.p1, &c.derived, &c.score) == nil {
			items = append(items, c)
		}
	}
	rows.Close()
	for _, c := range items {
		raw, err := ParseJSON(c.p1)
		if err != nil {
			log.Printf("[reviewasset] backfill 跳过 (rewrite review=%s history=%s)：P1 JSON 不可解析", c.reviewID, c.historyID)
			continue
		}
		derived := map[string]any{}
		_ = json.Unmarshal([]byte(c.derived), &derived)
		a := Build(BuildInput{
			AccountID: c.accountID, ReviewID: c.reviewID, HistoryID: c.historyID, SnapshotID: c.snapshotID,
			TargetRole: c.targetRole, CompanyName: c.company, JDHash: c.jdHash, Seat: DefaultSeat,
			Source: SourceBackfill, Raw: raw, Derived: derived, ScoreJSON: c.score,
		})
		if ok, err := Insert(db, a); err != nil {
			return n, err
		} else if ok {
			n++
		}
	}
	// variant 继承（父资产已在上一步或历史轮次写入）。
	vrows, err := db.Query(`SELECT v.account_id, v.output_history_id, v.master_history_id,
			COALESCE(v.company_name,''), COALESCE(v.jd_hash,''), COALESCE(h.position,'')
		FROM variant_runs v
		JOIN resume_history h ON h.id=v.output_history_id AND h.account_id=v.account_id
		WHERE COALESCE(v.output_history_id,'')<>'' AND v.status='done'
		  AND NOT EXISTS (SELECT 1 FROM review_assets a WHERE a.history_id=v.output_history_id)
		ORDER BY v.completed_at ASC LIMIT ?`, limit)
	if err != nil {
		return n, err
	}
	type vcand struct{ accountID, historyID, parentID, company, jdHash, position string }
	var vitems []vcand
	for vrows.Next() {
		var c vcand
		if vrows.Scan(&c.accountID, &c.historyID, &c.parentID, &c.company, &c.jdHash, &c.position) == nil {
			vitems = append(vitems, c)
		}
	}
	vrows.Close()
	for _, c := range vitems {
		parent, err := GetByHistory(db, c.accountID, c.parentID)
		if err != nil {
			continue // 无父资产：留空，不猜
		}
		child := CloneForVariant(parent, c.accountID, c.historyID, c.position, c.company, c.jdHash, SourceBackfill, "")
		if ok, err := Insert(db, child); err != nil {
			return n, err
		} else if ok {
			n++
		}
	}
	return n, nil
}

// EnsureForHistory 单版本懒回填：已有资产返回 false；旧 rewrite/variant 可推导则写入。
func EnsureForHistory(db *sql.DB, accountID, historyID string) (bool, error) {
	if db == nil || strings.TrimSpace(accountID) == "" || strings.TrimSpace(historyID) == "" {
		return false, nil
	}
	var exists int
	if err := db.QueryRow(`SELECT COUNT(1) FROM resume_history WHERE id=? AND account_id=?`, historyID, accountID).Scan(&exists); err != nil {
		return false, err
	}
	if exists == 0 {
		return false, sql.ErrNoRows // 不属于当前账号：不暴露存在性
	}
	if a, err := GetByHistory(db, accountID, historyID); err == nil && a != nil {
		return false, nil
	} else if err != nil && err != sql.ErrNoRows {
		return false, err
	}
	var reviewID, snapshotID, targetRole, company, jdHash, p1, derived, score string
	err := db.QueryRow(`SELECT w.review_id, COALESCE(r.snapshot_id,''), COALESCE(r.target_role,''), COALESCE(r.company_name,''),
			COALESCE(r.jd_hash,''), COALESCE(r.p1_output,''), COALESCE(r.derived_json,''), COALESCE(r.score_json,'')
		FROM rewrite_runs w
		JOIN review_runs r ON r.id=w.review_id AND r.account_id=w.account_id
		WHERE w.new_history_id=? AND w.account_id=? AND w.status IN ('done','needs_attention') AND r.status='done'
		ORDER BY w.completed_at DESC LIMIT 1`, historyID, accountID).
		Scan(&reviewID, &snapshotID, &targetRole, &company, &jdHash, &p1, &derived, &score)
	if err == nil && strings.TrimSpace(p1) != "" {
		raw, perr := ParseJSON(p1)
		if perr == nil {
			dv := map[string]any{}
			_ = json.Unmarshal([]byte(derived), &dv)
			a := Build(BuildInput{AccountID: accountID, ReviewID: reviewID, HistoryID: historyID, SnapshotID: snapshotID,
				TargetRole: targetRole, CompanyName: company, JDHash: jdHash, Seat: DefaultSeat, Source: SourceBackfill,
				Raw: raw, Derived: dv, ScoreJSON: score})
			return Insert(db, a)
		}
	}
	// variant：从父版本复制。
	var parentID, vCompany, vJdHash, position string
	if err := db.QueryRow(`SELECT COALESCE(master_history_id,''), COALESCE(company_name,''), COALESCE(jd_hash,''), COALESCE(h.position,'')
		FROM variant_runs v JOIN resume_history h ON h.id=v.output_history_id AND h.account_id=v.account_id
		WHERE v.output_history_id=? AND v.account_id=? AND v.status='done' ORDER BY v.completed_at DESC LIMIT 1`,
		historyID, accountID).Scan(&parentID, &vCompany, &vJdHash, &position); err == nil {
		if parent, perr := GetByHistory(db, accountID, parentID); perr == nil {
			child := CloneForVariant(parent, accountID, historyID, position, vCompany, vJdHash, SourceBackfill, "")
			return Insert(db, child)
		}
	}
	return false, nil
}

/* ---------- 解析辅助 ---------- */

func (a *Asset) Panel() *panelDoc {
	if a == nil || strings.TrimSpace(a.PanelJSON) == "" {
		return nil
	}
	var doc panelDoc
	if json.Unmarshal([]byte(a.PanelJSON), &doc) != nil {
		return nil
	}
	if doc.Seats == nil {
		doc.Seats = map[string]SeatPanel{}
	}
	return &doc
}

func (a *Asset) Findings() []Finding {
	out := []Finding{}
	if a == nil {
		return out
	}
	_ = json.Unmarshal([]byte(a.FindingsJSON), &out)
	return out
}

func (a *Asset) Risks() []Risk {
	out := []Risk{}
	if a == nil {
		return out
	}
	_ = json.Unmarshal([]byte(a.RisksJSON), &out)
	return out
}

func (a *Asset) Evidence() []Evidence {
	out := []Evidence{}
	if a == nil {
		return out
	}
	_ = json.Unmarshal([]byte(a.EvidenceJSON), &out)
	return out
}

func (a *Asset) Score() map[string]any {
	out := map[string]any{}
	if a == nil {
		return out
	}
	_ = json.Unmarshal([]byte(a.ScoreJSON), &out)
	return out
}

/* ---------- 小工具 ---------- */

func marshal(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func mapOf(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func arrayOf(v any) []any {
	if a, ok := v.([]any); ok {
		return a
	}
	return nil
}

func stringOf(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func stringsOf(v any) []string {
	out := []string{}
	for _, item := range arrayOf(v) {
		if s := strings.TrimSpace(stringOf(item)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func upperStrings(v any) []string {
	out := []string{}
	for _, s := range stringsOf(v) {
		out = append(out, strings.ToUpper(strings.TrimSpace(s)))
	}
	return dedupeStrings(out)
}

func floatOf(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case int:
		return float64(x), true
	}
	return 0, false
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func dedupeSeats(in []string) []string {
	allowed := map[string]bool{}
	for _, s := range seatOrder {
		allowed[s] = true
	}
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		s = NormalizeSeat(s)
		if !allowed[s] || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return seatIndex(out[i]) < seatIndex(out[j])
	})
	return out
}

func seatIndex(seat string) int {
	for i, s := range seatOrder {
		if s == seat {
			return i
		}
	}
	return len(seatOrder)
}

func capRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	for _, sep := range []string{"。", ". ", ";", "；"} {
		if i := strings.Index(s, sep); i > 0 {
			return strings.TrimSpace(s[:i])
		}
	}
	return capRunes(s, 120)
}

func joinNonEmpty(sep string, parts []string) string {
	out := []string{}
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, strings.TrimSpace(p))
		}
	}
	return strings.Join(out, sep)
}

func prefixIf(prefix, s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return prefix + strings.TrimSpace(s)
}

var reID = regexp.MustCompile(`\b([RJM]\d{3})\b`)

func idsIn(s string) []string {
	out := []string{}
	for _, m := range reID.FindAllString(s, -1) {
		out = append(out, m)
	}
	return dedupeStrings(out)
}
