package resume

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"pivotpath/server/internal/entitlements"
)

// merge.go — v7.1 证据合并（Merge）+ B001 候选证据上下文（r10）。
//
// 口径：
//   - 证据唯一来源 = work_events（capture / brag / interview_harvest 三条线共用同一张表）；
//     本文件不造任何“假埋点/假记录”，不写 analytics/student_events 等事件表。
//   - B001 = 从候选自己的 brag/capture 聚合出的证据摘要，硬上限 5k tokens
//     （config_items model.brag_context_max_tokens，缺省 5000；超过则按 4 字符/token 截断并标注）。
//   - 只有标准会员可 merge（brag 会员与免费 → 402 PAYWALL_REQUIRED）。
//   - P1 创建评审时携带 merge_session_id → RunReview 读 context_text 注入 P1 输入。
//   - P2 成功后写 capture_usage（merge_session_id / review_id / history_id / integrated_at）。
//   - merge_sessions.status：done（本版合并是确定性聚合，无 LLM；保留 building/failed 供后续扩展）。

// MergeFact 一条被合并进 B001 的证据（来源 = 一条 work_event）。
type MergeFact struct {
	CaptureID      string         `json:"capture_id"`       // work_events.id（we_...）
	SourceEntryIDs []string       `json:"source_entry_ids"` // 兼容 capture_usage：与 capture_id 同值
	OccurredAt     string         `json:"occurred_at"`
	Origin         string         `json:"origin"`     // capture | brag | interview_harvest
	Visibility     string         `json:"visibility"` // private | resume_ok
	Text           string         `json:"text"`
	Tags           []string       `json:"tags"`
	Evidence       map[string]any `json:"evidence,omitempty"`
	Organized      map[string]any `json:"organized,omitempty"`
	EpisodeID      string         `json:"episode_id,omitempty"`
}

// MergeSession merge_sessions 一行的公开视图。
type MergeSession struct {
	ID                  string      `json:"id"`
	Status              string      `json:"status"`
	ReviewID            string      `json:"review_id,omitempty"`
	CandidateEpisodeIDs []string    `json:"candidate_episode_ids"`
	Facts               []MergeFact `json:"facts"`
	ContextText         string      `json:"context_text"`
	ContextChars        int         `json:"context_chars"`
	ContextTokensEst    int         `json:"context_tokens_estimated"`
	Truncated           bool        `json:"truncated"`
	CaptureCount        int         `json:"capture_count"`
	Error               string      `json:"error,omitempty"`
	CreatedAt           string      `json:"created_at"`
	CompletedAt         string      `json:"completed_at,omitempty"`
}

// MergeUsage capture_usage 一行的公开视图（P2 完成后可查：哪条证据被哪份简历用掉）。
type MergeUsage struct {
	CaptureID      string `json:"capture_id"`
	ReviewID       string `json:"review_id"`
	HistoryID      string `json:"history_id"`
	MergeSessionID string `json:"merge_session_id"`
	Stage          string `json:"stage"`
	Status         string `json:"status"`
	IntegratedAt   string `json:"integrated_at"`
}

// ConflictError 409（已用于评审的 merge session 不允许再改）。
type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string { return e.Msg }

// cfgBool 读 config_items 布尔开关（缺失/非 bool → def）。
func (s *Service) cfgBool(key string, def bool) bool {
	var raw string
	if err := s.DB.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, key).Scan(&raw); err != nil {
		return def
	}
	var v any
	if json.Unmarshal([]byte(raw), &v) != nil {
		return def
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

// b001MaxTokens B001 硬上限：config model.brag_context_max_tokens（缺省 5000，钳制在 1000..5000）。
func (s *Service) b001MaxTokens() int {
	n := s.cfgInt("model.brag_context_max_tokens", 5000)
	if n <= 0 || n > 5000 {
		n = 5000
	}
	if n < 1000 {
		n = 1000
	}
	return n
}

// requireMergeTier Merge 层级/开关闸（唯一入口 entitlements.Check；不再散落硬编码 402）。
func (s *Service) requireMergeTier(accountID string) error {
	if _, err := s.ent().Check(accountID, entitlements.FeatureMerge); err != nil {
		if ee, ok := entitlements.AsError(err); ok {
			return &GateError{Code: ee.Code, Msg: ee.Message}
		}
		return err
	}
	return nil
}

// CreateMergeSession 创建一次证据合并：把候选的 brag/capture 聚合为 B001（≤5k tokens）。
// captureIDs 为空 → 自动取最近 N 条 active 记录（跳过 sensitive_level=high）；
// captureIDs 非空 → 必须是本人记录，顺序按传入顺序。
func (s *Service) CreateMergeSession(accountID string, captureIDs []string, includeSensitive bool) (*MergeSession, error) {
	if err := s.requireMergeTier(accountID); err != nil {
		return nil, err
	}
	facts, err := s.loadMergeFacts(accountID, captureIDs, includeSensitive)
	if err != nil {
		return nil, err
	}
	if len(facts) == 0 {
		return nil, &BadInputError{Msg: "没有可合并的 brag/capture 记录：先记一条（/api/student/brags 或 /api/captures）"}
	}
	ctx, truncated := s.buildB001Context(facts)
	episodeIDs := mergeEpisodeIDs(facts)
	id := newID("ms_")
	now := nowISO()
	if _, err := s.DB.Exec(`INSERT INTO merge_sessions(id,account_id,review_id,status,candidate_episode_ids_json,facts_json,context_text,error,created_at,completed_at)
		VALUES(?,?,'','done',?,?,?,'',?,?)`,
		id, accountID, marshal(episodeIDs), marshal(facts), ctx, now, now); err != nil {
		return nil, err
	}
	out := &MergeSession{ID: id, Status: "done", CandidateEpisodeIDs: episodeIDs, Facts: facts,
		ContextText: ctx, ContextChars: len([]rune(ctx)), ContextTokensEst: estimateTokens(ctx),
		Truncated: truncated, CaptureCount: len(facts), CreatedAt: now, CompletedAt: now}
	return out, nil
}

// UpdateMergeSession 重建一次合并（改选取的证据 / 是否包含敏感记录）。
// 已用于评审（review_id 非空）的 session 不允许再改，避免“评审当时的证据”被追溯篡改。
func (s *Service) UpdateMergeSession(accountID, id string, captureIDs []string, includeSensitive bool) (*MergeSession, error) {
	cur, err := s.GetMergeSession(accountID, id)
	if err != nil {
		return nil, err
	}
	if cur.Status != "done" {
		return nil, &ConflictError{Msg: "只有 done 状态的 merge session 可以更新"}
	}
	if strings.TrimSpace(cur.ReviewID) != "" {
		return nil, &ConflictError{Msg: "该 merge session 已用于评审，不能再改；请新建一次合并"}
	}
	if err := s.requireMergeTier(accountID); err != nil {
		return nil, err
	}
	facts, err := s.loadMergeFacts(accountID, captureIDs, includeSensitive)
	if err != nil {
		return nil, err
	}
	if len(facts) == 0 {
		return nil, &BadInputError{Msg: "没有可合并的 brag/capture 记录"}
	}
	ctx, truncated := s.buildB001Context(facts)
	episodeIDs := mergeEpisodeIDs(facts)
	if _, err := s.DB.Exec(`UPDATE merge_sessions SET candidate_episode_ids_json=?, facts_json=?, context_text=? WHERE id=? AND account_id=?`,
		marshal(episodeIDs), marshal(facts), ctx, id, accountID); err != nil {
		return nil, err
	}
	out, err := s.GetMergeSession(accountID, id)
	if err != nil {
		return nil, err
	}
	out.Truncated = truncated
	return out, nil
}

// GetMergeSession 读取一次合并（仅本人）。
func (s *Service) GetMergeSession(accountID, id string) (*MergeSession, error) {
	var m MergeSession
	var epJSON, factsJSON, ctx string
	err := s.DB.QueryRow(`SELECT id,review_id,status,candidate_episode_ids_json,facts_json,context_text,error,created_at,completed_at
		FROM merge_sessions WHERE id=? AND account_id=?`, id, accountID).
		Scan(&m.ID, &m.ReviewID, &m.Status, &epJSON, &factsJSON, &ctx, &m.Error, &m.CreatedAt, &m.CompletedAt)
	if err == sql.ErrNoRows {
		return nil, errf("merge session not found")
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(epJSON), &m.CandidateEpisodeIDs)
	if m.CandidateEpisodeIDs == nil {
		m.CandidateEpisodeIDs = []string{}
	}
	_ = json.Unmarshal([]byte(factsJSON), &m.Facts)
	if m.Facts == nil {
		m.Facts = []MergeFact{}
	}
	m.ContextText = ctx
	m.ContextChars = len([]rune(ctx))
	m.ContextTokensEst = estimateTokens(ctx)
	m.CaptureCount = len(m.Facts)
	// context 是否被截断：库里存的是截断后的正文，用“事实总字数 > 4*上限”判断原始是否超限。
	total := 0
	for _, f := range m.Facts {
		total += len([]rune(f.Text))
	}
	m.Truncated = total > s.b001MaxTokens()*4
	return &m, nil
}

// ListMergeSessions 最近合并（默认 20）。
func (s *Service) ListMergeSessions(accountID string, limit int) ([]MergeSession, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.DB.Query(`SELECT id FROM merge_sessions WHERE account_id=? ORDER BY created_at DESC, id DESC LIMIT ?`, accountID, limit)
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
	out := []MergeSession{}
	for _, id := range ids {
		if m, err := s.GetMergeSession(accountID, id); err == nil {
			out = append(out, *m)
		}
	}
	return out, nil
}

// MergeSessionUsage capture_usage 列表（证明 P2 用了哪些证据、落在哪份简历）。
func (s *Service) MergeSessionUsage(accountID, mergeSessionID string) ([]MergeUsage, error) {
	rows, err := s.DB.Query(`SELECT capture_id,review_id,history_id,merge_session_id,stage,status,integrated_at
		FROM capture_usage WHERE account_id=? AND merge_session_id=? ORDER BY integrated_at DESC, id DESC`, accountID, mergeSessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MergeUsage{}
	for rows.Next() {
		var u MergeUsage
		if err := rows.Scan(&u.CaptureID, &u.ReviewID, &u.HistoryID, &u.MergeSessionID, &u.Stage, &u.Status, &u.IntegratedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

/* ---------- 内部：取数与 B001 渲染 ---------- */

func (s *Service) loadMergeFacts(accountID string, captureIDs []string, includeSensitive bool) ([]MergeFact, error) {
	if len(captureIDs) > 0 {
		out := make([]MergeFact, 0, len(captureIDs))
		seen := map[string]bool{}
		for _, cid := range captureIDs {
			cid = strings.TrimSpace(cid)
			if cid == "" || seen[cid] {
				continue
			}
			seen[cid] = true
			f, err := s.mergeFactByID(accountID, cid)
			if err != nil {
				return nil, err
			}
			if f == nil {
				return nil, &BadInputError{Msg: "记录不存在或不属于当前账号: " + cid}
			}
			out = append(out, *f)
		}
		return out, nil
	}
	limit := s.cfgInt("merge.max_captures", 40)
	if limit <= 0 || limit > 200 {
		limit = 40
	}
	q := `SELECT id,occurred_at,origin,visibility,sensitive_level,transcript_text,tags,student_tags_json,evidence_json,organized_json,episode_id
		FROM work_events WHERE account_id=? AND status='active'`
	args := []any{accountID}
	if !includeSensitive {
		q += ` AND sensitive_level<>'high'`
	}
	q += ` ORDER BY occurred_at DESC, created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	facts := []MergeFact{}
	for rows.Next() {
		f, err := scanMergeFact(rows)
		if err != nil {
			return nil, err
		}
		facts = append(facts, *f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 时间线正序：B001 读起来像“经历回顾”，P1 更好引用。
	for i, j := 0, len(facts)-1; i < j; i, j = i+1, j-1 {
		facts[i], facts[j] = facts[j], facts[i]
	}
	return facts, nil
}

func (s *Service) mergeFactByID(accountID, id string) (*MergeFact, error) {
	row := s.DB.QueryRow(`SELECT id,occurred_at,origin,visibility,sensitive_level,transcript_text,tags,student_tags_json,evidence_json,organized_json,episode_id
		FROM work_events WHERE id=? AND account_id=? AND status='active'`, id, accountID)
	f, err := scanMergeFact(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}

type rowScanner interface{ Scan(dest ...any) error }

func scanMergeFact(sc rowScanner) (*MergeFact, error) {
	var (
		f                            MergeFact
		sensitive, tags, studentTags string
		evidence, organized          string
	)
	if err := sc.Scan(&f.CaptureID, &f.OccurredAt, &f.Origin, &f.Visibility, &sensitive, &f.Text,
		&tags, &studentTags, &evidence, &organized, &f.EpisodeID); err != nil {
		return nil, err
	}
	f.SourceEntryIDs = []string{f.CaptureID}
	tagSet := map[string]bool{}
	for _, raw := range []string{tags, studentTags} {
		var arr []string
		if json.Unmarshal([]byte(raw), &arr) == nil {
			for _, t := range arr {
				t = strings.TrimSpace(t)
				if t != "" {
					tagSet[t] = true
				}
			}
		}
	}
	f.Tags = make([]string, 0, len(tagSet))
	for t := range tagSet {
		f.Tags = append(f.Tags, t)
	}
	sortStrings(f.Tags)
	if strings.TrimSpace(evidence) != "" && evidence != "{}" {
		m := map[string]any{}
		if json.Unmarshal([]byte(evidence), &m) == nil && len(m) > 0 {
			f.Evidence = m
		}
	}
	if strings.TrimSpace(organized) != "" && organized != "{}" {
		m := map[string]any{}
		if json.Unmarshal([]byte(organized), &m) == nil && len(m) > 0 {
			f.Organized = m
		}
	}
	return &f, nil
}

// buildB001Context 渲染 B001（英文小节标题；用户证据原文不改写）并硬截断到上限。
func (s *Service) buildB001Context(facts []MergeFact) (string, bool) {
	maxTokens := s.b001MaxTokens()
	var b strings.Builder
	b.WriteString("B001 — CANDIDATE EVIDENCE DIGEST (brag / capture, user-provided, unverified)\n")
	b.WriteString(fmt.Sprintf("Entries: %d · max_tokens: %d\n", len(facts), maxTokens))
	for i, f := range facts {
		b.WriteString(fmt.Sprintf("\n[%d] %s · %s", i+1, orStr(f.OccurredAt, "date unknown"), orStr(f.Origin, "capture")))
		if len(f.Tags) > 0 {
			b.WriteString(" · tags: " + strings.Join(f.Tags, ", "))
		}
		if f.Visibility != "" {
			b.WriteString(" · visibility: " + f.Visibility)
		}
		b.WriteString("\n")
		b.WriteString(capRunes(strings.TrimSpace(f.Text), 1200))
		b.WriteString("\n")
		if f.Organized != nil {
			title := str(f.Organized["title"])
			summary := str(f.Organized["summary"])
			if title != "" || summary != "" {
				b.WriteString("Organized: " + strings.TrimSpace(title+" — "+summary) + "\n")
			}
		}
		var ev []string
		for _, k := range []string{"role", "scale", "action", "result", "number", "artifact"} {
			if v := strings.TrimSpace(str(f.Evidence[k])); v != "" {
				ev = append(ev, k+"="+v)
			}
		}
		if len(ev) > 0 {
			b.WriteString("Evidence fields: " + strings.Join(ev, "; ") + "\n")
		}
	}
	full := strings.TrimRight(b.String(), "\n")
	capped, truncated := capTokens(full, maxTokens)
	return capped, truncated
}

// estimateTokens 粗略 token 估算（4 字符/token，与 capTokens 口径一致）。
func estimateTokens(s string) int {
	n := len([]rune(s))
	if n == 0 {
		return 0
	}
	return (n + 3) / 4
}

func mergeEpisodeIDs(facts []MergeFact) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, f := range facts {
		if f.EpisodeID != "" && !seen[f.EpisodeID] {
			seen[f.EpisodeID] = true
			out = append(out, f.EpisodeID)
		}
	}
	sortStrings(out)
	return out
}

func sortStrings(a []string) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// RecordCaptureUsage P2 完成后写 capture_usage：merge_session 的每条证据 → 本次重写产物。
//
//   - 字段：account_id / capture_id / review_id / history_id / merge_session_id /
//     stage='generated' / status='active' / integrated_at（= “used_at”）。
//   - 同一 (capture_id, merge_session_id) 复用同一 merge session 再次生成时更新为最新 history
//     （usage 台账语义：一条证据在一份 merge 下当前指向的简历版本；历史版本仍可从
//     resume_history 追溯）。UNIQUE(capture_id, merge_session_id) 保证幂等。
func (s *Service) RecordCaptureUsage(accountID, mergeSessionID, reviewID, historyID string) error {
	if strings.TrimSpace(mergeSessionID) == "" {
		return nil
	}
	var factsJSON string
	if err := s.DB.QueryRow(`SELECT facts_json FROM merge_sessions WHERE id=? AND account_id=?`,
		mergeSessionID, accountID).Scan(&factsJSON); err != nil {
		if err == sql.ErrNoRows {
			return fmt.Errorf("merge session not found: %s", mergeSessionID)
		}
		return err
	}
	used := map[string]bool{}
	for _, f := range parseJSONArray(factsJSON) {
		fm := strMap(f)
		for _, rid := range arr(fm["source_entry_ids"]) {
			used[str(rid)] = true
		}
		if cid := str(fm["capture_id"]); cid != "" {
			used[cid] = true
		}
	}
	for cid := range used {
		if cid == "" {
			continue
		}
		if _, err := s.DB.Exec(`INSERT INTO capture_usage(account_id,capture_id,review_id,history_id,merge_session_id,stage,status,integrated_at)
			VALUES(?,?,?,?,?,'generated','active',?)
			ON CONFLICT(capture_id,merge_session_id) DO UPDATE SET
				account_id=excluded.account_id, review_id=excluded.review_id, history_id=excluded.history_id,
				stage='generated', status='active', integrated_at=excluded.integrated_at`,
			accountID, cid, reviewID, historyID, mergeSessionID, nowISO()); err != nil {
			return err
		}
	}
	return nil
}
