package bragcoach

// digest.go — r54：Brag 批量 digest（30 条一次 LLM，量触发；不做时间触发）。
//
// 规则：
//   - 仅付费 tier（brag/standard）自动/手动；免费不生成；
//   - pending = active、非 high、未进过 done digest（或教练版比 digest 记录更新）；
//   - 一次 consume organize；失败退款；成功写 brag_digests + brag_digest_notes。

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"pivotpath/server/internal/entitlements"
)

const (
	DigestSlotEN = "BRAG_DIGEST_EN"
	DigestSlotZH = "BRAG_DIGEST_ZH"
	DigestBatch  = 30
)

var digestMu sync.Mutex
var digestInFlight = map[string]bool{}

// DigestNote 单条摘要（存 notes_json）。
type DigestNote struct {
	NoteID        string            `json:"note_id"`
	Title         string            `json:"title"`
	Summary       string            `json:"summary"`
	STAR          map[string]string `json:"star,omitempty"`
	Metrics       []string          `json:"metrics,omitempty"`
	Skills        []string          `json:"skills,omitempty"`
	FitDirections []string          `json:"fit_directions,omitempty"`
	Sensitive     string            `json:"sensitive,omitempty"`
}

// Digest 一次 digest。
// DigestService 复用 bragcoach.Service 的 DB/LLM/Ent/Now。
type DigestService struct{ *Service }

type Digest struct {
	ID            string         `json:"id"`
	Seq           int            `json:"seq"`
	Status        string         `json:"status"`
	NoteCount     int            `json:"note_count"`
	Notes         []DigestNote   `json:"notes,omitempty"`
	Overall       map[string]any `json:"overall,omitempty"`
	PromptVersion string         `json:"prompt_version,omitempty"`
	Model         string         `json:"model,omitempty"`
	Error         string         `json:"error,omitempty"`
	CreatedAt     string         `json:"created_at"`
	CompletedAt   string         `json:"completed_at,omitempty"`
}

type digestInput struct {
	NoteID         string   `json:"note_id"`
	OccurredAt     string   `json:"occurred_at"`
	Text           string   `json:"text"`
	CoachVersionID string   `json:"-"`
	Tags           []string `json:"tags,omitempty"`
	EvidencePtr    string   `json:"evidence,omitempty"`
	SensitiveLevel string   `json:"-"`
}

// latestCoachSQL 每条 note 最新教练版（edited_text + id）。
const latestCoachSQL = `COALESCE((SELECT bcv.id FROM brag_coach_versions bcv
	WHERE bcv.note_id=we.id AND bcv.account_id=we.account_id AND bcv.status='done' AND bcv.edited_text<>''
	ORDER BY bcv.created_at DESC, bcv.version DESC LIMIT 1),'')`

func (s *Service) pendingNotes(accountID string, limit int) ([]digestInput, error) {
	if limit <= 0 || limit > DigestBatch {
		limit = DigestBatch
	}
	rows, err := s.DB.Query(`SELECT we.id, we.occurred_at, we.transcript_text, we.tags, COALESCE(we.evidence_ptr,''),
		`+latestCoachSQL+` AS coach_id,
		COALESCE((SELECT bcv.edited_text FROM brag_coach_versions bcv
			WHERE bcv.note_id=we.id AND bcv.account_id=we.account_id AND bcv.status='done' AND bcv.edited_text<>''
			ORDER BY bcv.created_at DESC, bcv.version DESC LIMIT 1),'') AS coach_text
		FROM work_events we
		WHERE we.account_id=? AND we.status='active' AND COALESCE(we.sensitive_level,'normal')<>'high'
		ORDER BY we.occurred_at DESC, we.id DESC LIMIT 500`, accountID)
	if err != nil {
		return nil, fmt.Errorf("pending query: %w", err)
	}
	defer rows.Close()
	out := []digestInput{}
	for rows.Next() {
		var n digestInput
		var tags, raw, coach string
		if rows.Scan(&n.NoteID, &n.OccurredAt, &raw, &tags, &n.EvidencePtr, &n.CoachVersionID, &coach) != nil {
			continue
		}
		_ = json.Unmarshal([]byte(tags), &n.Tags)
		n.Text = raw
		if strings.TrimSpace(coach) != "" {
			n.Text = coach
		}
		if strings.TrimSpace(n.Text) == "" {
			continue
		}
		var covered int
		_ = s.DB.QueryRow(`SELECT COUNT(*) FROM brag_digest_notes dn JOIN brag_digests d ON d.id=dn.digest_id
			WHERE dn.note_id=? AND d.account_id=? AND d.status='done' AND dn.coach_version_id=?`,
			n.NoteID, accountID, n.CoachVersionID).Scan(&covered)
		if covered == 0 {
			out = append(out, n)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, rows.Err()
}

// CountPending 只计数（自动触发用）。
func (s *Service) CountPending(accountID string) int {
	ns, err := s.pendingNotes(accountID, DigestBatch)
	if err != nil {
		return 0
	}
	return len(ns)
}

// MaybeAutoDigest 量触发：付费 + pending>=30 时异步一次；免费/额度不足静默跳过。
func (s *Service) MaybeAutoDigest(accountID string) {
	if s == nil || s.Ent == nil || strings.TrimSpace(accountID) == "" {
		return
	}
	tier, err := s.Ent.Tier(accountID)
	if err != nil || (tier != "brag" && tier != "standard") {
		return
	}
	notes, err := s.pendingNotes(accountID, DigestBatch+1)
	if err != nil || len(notes) < DigestBatch {
		return
	}
	key := digestKey(accountID, notes[:DigestBatch])
	digestMu.Lock()
	if digestInFlight[key] {
		digestMu.Unlock()
		return
	}
	digestInFlight[key] = true
	digestMu.Unlock()
	go func() {
		defer func() {
			digestMu.Lock()
			delete(digestInFlight, key)
			digestMu.Unlock()
		}()
		_, _ = s.StartDigest(context.Background(), accountID, true)
	}()
}

func digestKey(accountID string, notes []digestInput) string {
	h := sha256.New()
	h.Write([]byte(accountID))
	for _, n := range notes {
		h.Write([]byte(n.NoteID + ":" + n.CoachVersionID + ";"))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func (s *Service) digestSlot(notes []digestInput) string {
	han, total := 0, 0
	for _, n := range notes {
		for _, r := range n.Text {
			total++
			if r >= 0x4E00 && r <= 0x9FFF {
				han++
			}
		}
	}
	if total > 0 && float64(han)/float64(total) > 0.3 {
		return DigestSlotZH
	}
	return DigestSlotEN
}

// StartDigest 手动/自动入口（同步执行，便于 API 返回结果）。auto=true 时余额不足静默返回 nil,nil。
func (s *Service) StartDigest(ctx context.Context, accountID string, auto bool) (*Digest, error) {
	tier, err := s.Ent.Tier(accountID)
	if err != nil {
		return nil, errf(CodeInternal, 500, "读取会员状态失败")
	}
	if tier != "brag" && tier != "standard" {
		return nil, errf("PAYWALL_REQUIRED", 402, "Brag digest 为付费功能（Brag/标准版），免费用户不生成摘要")
	}
	notes, err := s.pendingNotes(accountID, DigestBatch)
	if err != nil {
		return nil, errf(CodeInternal, 500, "读取 pending brag 失败: %v", err)
	}
	if len(notes) == 0 {
		return nil, errf("NO_PENDING_BRAGS", 422, "没有待整理的 brag（已整理或全部为敏感内容）")
	}
	if auto && len(notes) < DigestBatch {
		return nil, nil
	}
	if s.LLM == nil {
		return nil, errf(CodeLLMFailed, 502, "模型未配置，无法生成摘要")
	}
	id := mkID("bdg_")
	now := s.now().Format(time.RFC3339)
	// 先占位 seq（同账号 max+1）；并发用事务 + 唯一 seq？保留简单重试。
	var seq int
	_ = s.DB.QueryRow(`SELECT COALESCE(MAX(seq),0)+1 FROM brag_digests WHERE account_id=?`, accountID).Scan(&seq)
	noteIDs, _ := json.Marshal(func() []string {
		ids := []string{}
		for _, n := range notes {
			ids = append(ids, n.NoteID)
		}
		return ids
	}())
	pv := s.ModelOf // not use; prompt version resolved by LLM; keep slot name
	_ = pv
	slot := s.digestSlot(notes)
	// 扣 1 次 organize；失败时手动返回权益错误，自动静默。
	dec, cerr := s.Ent.Consume(accountID, entitlements.FeatureOrganize, id)
	if cerr != nil {
		if auto {
			if e, ok := entitlements.AsError(cerr); ok && (e.Code == "PAYWALL_REQUIRED" || e.Code == "QUOTA_EXCEEDED") {
				return nil, nil
			}
		}
		return nil, cerr
	}
	_ = dec
	_, err = s.DB.Exec(`INSERT INTO brag_digests(id,account_id,seq,status,quota_counted,note_count,note_ids_json,prompt_version,created_at)
		VALUES(?,?,?,'queued',1,?,?,?,?)`, id, accountID, seq, len(notes), string(noteIDs), slot, now)
	if err != nil {
		s.Ent.Refund(accountID, entitlements.FeatureOrganize, id)
		return nil, errf(CodeInternal, 500, "创建摘要失败")
	}
	d, gerr := s.runDigest(ctx, accountID, id, notes, slot)
	if gerr != nil && auto {
		return d, nil
	}
	return d, gerr
}

// runDigest 一次 LLM，落 notes/overall；失败退款 + failed。
func (s *Service) runDigest(ctx context.Context, accountID, id string, notes []digestInput, slot string) (*Digest, error) {
	fail := func(msg string) (*Digest, error) {
		now := s.now().Format(time.RFC3339)
		_, _ = s.DB.Exec(`UPDATE brag_digests SET status='failed',error=?,completed_at=? WHERE id=?`, msg, now, id)
		_, _ = s.DB.Exec(`UPDATE brag_digests SET quota_counted=0 WHERE id=?`, id)
		s.Ent.Refund(accountID, entitlements.FeatureOrganize, id)
		d, _ := s.GetDigest(accountID, id)
		return d, errf(CodeLLMFailed, 502, msg)
	}
	input := make([]map[string]any, 0, len(notes))
	for _, n := range notes {
		input = append(input, map[string]any{"note_id": n.NoteID, "occurred_at": n.OccurredAt,
			"text": n.Text, "tags": n.Tags, "evidence": n.EvidencePtr})
	}
	notesJSON, _ := json.Marshal(input)
	var out struct {
		Notes []struct {
			NoteID        string            `json:"note_id"`
			Title         string            `json:"title"`
			Summary       string            `json:"summary"`
			STAR          map[string]string `json:"star"`
			Metrics       []string          `json:"metrics"`
			Skills        []string          `json:"skills"`
			FitDirections []string          `json:"fit_directions"`
			Sensitive     string            `json:"sensitive"`
		} `json:"notes"`
		Overall map[string]any `json:"overall"`
	}
	if err := s.LLM.CompleteJSON(ctx, accountID, slot, map[string]string{"NOTES_JSON": string(notesJSON)}, &out); err != nil {
		return fail("生成摘要失败：" + err.Error())
	}
	allowed := map[string]bool{}
	for _, n := range notes {
		allowed[n.NoteID] = true
	}
	clean := []DigestNote{}
	seen := map[string]bool{}
	for _, n := range out.Notes {
		if !allowed[n.NoteID] || seen[n.NoteID] || strings.TrimSpace(n.Summary) == "" || strings.TrimSpace(n.Title) == "" {
			continue
		}
		seen[n.NoteID] = true
		clean = append(clean, DigestNote{NoteID: n.NoteID, Title: n.Title, Summary: n.Summary, STAR: n.STAR,
			Metrics: n.Metrics, Skills: n.Skills, FitDirections: n.FitDirections, Sensitive: n.Sensitive})
	}
	if len(clean) == 0 || out.Overall == nil || strings.TrimSpace(fmt.Sprint(out.Overall["summary"])) == "" {
		return fail("模型返回的摘要为空或格式不合法，请重试")
	}
	notesOut, _ := json.Marshal(clean)
	overallOut, _ := json.Marshal(out.Overall)
	now := s.now().Format(time.RFC3339)
	tx, err := s.DB.Begin()
	if err != nil {
		return fail("保存摘要失败")
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE brag_digests SET status='done',note_count=?,notes_json=?,overall_json=?,completed_at=? WHERE id=?`,
		len(clean), string(notesOut), string(overallOut), now, id); err != nil {
		return fail("保存摘要失败")
	}
	for _, n := range clean {
		coachID := ""
		for _, in := range notes {
			if in.NoteID == n.NoteID {
				coachID = in.CoachVersionID
				break
			}
		}
		if _, err := tx.Exec(`INSERT INTO brag_digest_notes(digest_id,note_id,coach_version_id,created_at) VALUES(?,?,?,?)`,
			id, n.NoteID, coachID, now); err != nil {
			return fail("保存摘要明细失败")
		}
	}
	if err := tx.Commit(); err != nil {
		return fail("保存摘要失败")
	}
	return s.GetDigest(accountID, id)
}

// ListDigests top5：只 done；direction/JD 关键词与 overall 简单打分。
func (s *Service) ListDigests(accountID, direction, jd string, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 5 {
		limit = 5
	}
	terms := []string{}
	for _, t := range strings.Fields(strings.ToLower(direction + " " + jd)) {
		t = strings.Trim(t, "，。,.!?;:()[]")
		if len([]rune(t)) >= 2 {
			terms = append(terms, t)
		}
	}
	rows, err := s.DB.Query(`SELECT id,seq,note_count,overall_json,created_at FROM brag_digests
		WHERE account_id=? AND status='done' ORDER BY created_at DESC LIMIT 50`, accountID)
	if err != nil {
		return nil, errf(CodeInternal, 500, "读取摘要失败")
	}
	defer rows.Close()
	type scored struct {
		score int
		at    string
		item  map[string]any
	}
	list := []scored{}
	for rows.Next() {
		var id, overall, at string
		var seq, count int
		if rows.Scan(&id, &seq, &count, &overall, &at) != nil {
			continue
		}
		var ov map[string]any
		_ = json.Unmarshal([]byte(overall), &ov)
		hay, _ := json.Marshal(ov)
		h := strings.ToLower(string(hay))
		score := 0
		for _, t := range terms {
			if strings.Contains(h, t) {
				score++
			}
		}
		list = append(list, scored{score, at, map[string]any{"id": id, "seq": seq, "note_count": count,
			"overall": ov, "summary": ov["summary"], "created_at": at}})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].score != list[j].score {
			return list[i].score > list[j].score
		}
		return list[i].at > list[j].at
	})
	out := []map[string]any{}
	for i := 0; i < len(list) && i < limit; i++ {
		out = append(out, list[i].item)
	}
	return out, rows.Err()
}

// GetDigest 详情（owner 校验）。
func (s *Service) GetDigest(accountID, id string) (*Digest, error) {
	var d Digest
	var notesJSON, overallJSON string
	err := s.DB.QueryRow(`SELECT id,seq,status,note_count,notes_json,overall_json,prompt_version,model,error,created_at,completed_at
		FROM brag_digests WHERE id=? AND account_id=?`, id, accountID).
		Scan(&d.ID, &d.Seq, &d.Status, &d.NoteCount, &notesJSON, &overallJSON, &d.PromptVersion, &d.Model, &d.Error, &d.CreatedAt, &d.CompletedAt)
	if err == sql.ErrNoRows {
		return nil, errf(CodeNotFound, 404, "摘要不存在")
	}
	if err != nil {
		return nil, errf(CodeInternal, 500, "读取摘要失败")
	}
	_ = json.Unmarshal([]byte(notesJSON), &d.Notes)
	_ = json.Unmarshal([]byte(overallJSON), &d.Overall)
	return &d, nil
}

// SelectNotes 校验 digest 归属 + note_ids ⊆ 该 digest 的 notes，返回按 digest 顺序排列的选中条目。
// 不存在返回 404、属于别人返回 403；空选择/越界返回 400。
// 只读、不调模型、不扣权益——供「保存成方向版本」复用同一份校验。
func (s *Service) SelectNotes(accountID, digestID string, noteIDs []string) ([]DigestNote, error) {
	// 归属校验：不存在 404；存在但属于别人 403（与接口契约「非 owner 403」一致）。
	var owner string
	if err := s.DB.QueryRow(`SELECT account_id FROM brag_digests WHERE id=?`, digestID).Scan(&owner); err != nil {
		if err == sql.ErrNoRows {
			return nil, errf(CodeNotFound, 404, "摘要不存在")
		}
		return nil, errf(CodeInternal, 500, "读取摘要失败")
	}
	if owner != accountID {
		return nil, errf(CodeForbidden, 403, "无权访问该摘要")
	}
	d, err := s.GetDigest(accountID, digestID)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, id := range noteIDs {
		if id = strings.TrimSpace(id); id != "" {
			want[id] = true
		}
	}
	if len(want) == 0 {
		return nil, errf(CodeBadRequest, 400, "note_ids 不能为空")
	}
	out := []DigestNote{}
	for _, n := range d.Notes {
		if want[n.NoteID] {
			out = append(out, n)
			delete(want, n.NoteID)
		}
	}
	if len(want) > 0 {
		return nil, errf(CodeBadRequest, 400, "note_ids 不属于该摘要")
	}
	return out, nil
}

// DigestQuota UI 展示：tier + organize limit/remaining/period。
func (s *Service) DigestQuota(accountID string) map[string]any {
	st := s.Ent.Status(accountID, entitlements.FeatureOrganize)
	limit, remaining, period := 0, 0, "month"
	if v, ok := st.Limits[entitlements.PeriodMonth]; ok {
		limit = v
		remaining = st.RemainingBy[entitlements.PeriodMonth]
	} else {
		for p, v := range st.Limits {
			limit, period = v, p
			remaining = st.RemainingBy[p]
			break
		}
	}
	return map[string]any{"tier": st.Tier, "limit": limit, "remaining": remaining, "period": period}
}

// NewDigest 构造 digest 服务。
func NewDigest(db *sql.DB, llm LLM, ent *entitlements.Service) *DigestService {
	return &DigestService{Service: &Service{DB: db, LLM: llm, Ent: ent, Now: time.Now}}
}
