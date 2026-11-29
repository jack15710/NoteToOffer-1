// Package bragcoach — r45a 随手记「问教练」v2。
//
// 口径（R45-IMPLEMENTATION-SPEC §1）：
//   - 一条 brag（work_events.id）= 一个 thread；每次「问教练」= 一个 version（source=ai）；
//   - PUT 保存编辑 = source=user（不扣权益）；旧 notes_coach_cards 双写兼容，legacy 卡片回填为 v1；
//   - 最多保留 3 版：v1（第一原始版）+ latest（最近输出）+ latest-1（上一个输入/编辑版）；
//   - 权益：每次 AI 生成扣 1 次 FeatureCoach，失败 Refund；同 idempotency key 不重复扣。
package bragcoach

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"pivotpath/server/internal/entitlements"
)

// Slot 教练提示词槽位（config/prompts/brag_coach_en.json）。
const Slot = "BRAG_COACH_EN"

// LLM 只依赖 CompleteJSON（生产 = *llm.Manager）。
type LLM interface {
	CompleteJSON(ctx context.Context, accountID, slot string, vars map[string]string, out any) error
}

// Service 教练 v2（无状态，每次读库）。
type Service struct {
	DB  *sql.DB
	LLM LLM
	Ent *entitlements.Service
	Now func() time.Time
	// ModelOf 返回槽位当前生效的模型名（用于审计/排查；nil = 不记录）。
	ModelOf func(slot string) string
}

func New(db *sql.DB, llm LLM, ent *entitlements.Service) *Service {
	return &Service{DB: db, LLM: llm, Ent: ent, Now: time.Now}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// 业务错误码（HTTP 层映射）。
const (
	CodeNotFound    = "NOT_FOUND"
	CodeForbidden   = "FORBIDDEN"
	CodeBadRequest  = "BAD_REQUEST"
	CodeLLMFailed   = "LLM_FAILED"
	CodeEmptyResult = "EMPTY_RESULT"
	CodeInternal    = "INTERNAL"
)

// Error 业务错误。
type Error struct {
	Code string
	Msg  string
	HTTP int
}

func (e *Error) Error() string { return e.Msg }

func errf(code string, http int, format string, args ...any) error {
	return &Error{Code: code, HTTP: http, Msg: fmt.Sprintf(format, args...)}
}

// AsErr 提取业务错误。
func AsErr(err error) (*Error, bool) {
	e, ok := err.(*Error)
	return e, ok
}

// Input 一轮输入（persist 进 versions.input_json）。
type Input struct {
	Note           string `json:"note"`
	PreviousNote   string `json:"previous_note"`
	UserUpdate     string `json:"user_update"`
	Direction      string `json:"direction"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

// Output 模型输出（契约 §1.3）。
type Output struct {
	MetricsToTrack     []string `json:"metrics_to_track"`
	HowToComplete      []string `json:"how_to_complete"`
	CareerContribution string   `json:"career_contribution"`
	NextActions        []string `json:"next_actions"`
	EditableNote       string   `json:"editable_note"`
}

func (o Output) empty() bool {
	return strings.TrimSpace(o.EditableNote) == "" && strings.TrimSpace(o.CareerContribution) == "" &&
		len(o.MetricsToTrack) == 0 && len(o.HowToComplete) == 0 && len(o.NextActions) == 0
}

// Thread 一条 brag 的教练线程。
type Thread struct {
	ID             string
	AccountID      string
	NoteID         string
	CurrentVersion int
	CreatedAt      string
	UpdatedAt      string
}

// Version 一版教练输出。
type Version struct {
	ID             string
	ThreadID       string
	AccountID      string
	NoteID         string
	Version        int
	Source         string
	Input          Input
	Output         Output
	EditedText     string
	InputVersionID string
	IdemKey        string
	PromptVersion  string
	Model          string
	Status         string
	CreatedAt      string
}

// State GET/versions 的返回投影。
type State struct {
	NoteID         string
	Thread         *Thread
	Latest         *Version
	Versions       []Version
	CurrentVersion int
}

// View 单版 API 投影（前端直接解码）。
func (v Version) View() map[string]any {
	out := map[string]any{
		"version_id":          v.ID,
		"version":             v.Version,
		"source":              v.Source,
		"status":              v.Status,
		"metrics_to_track":    nonNilStrings(v.Output.MetricsToTrack),
		"how_to_complete":     nonNilStrings(v.Output.HowToComplete),
		"career_contribution": v.Output.CareerContribution,
		"next_actions":        nonNilStrings(v.Output.NextActions),
		"editable_note":       v.Output.EditableNote,
		"edited_text":         v.EditedText,
		"input_version_id":    v.InputVersionID,
		"input":               v.Input,
		"prompt_version":      v.PromptVersion,
		"model":               v.Model,
		"created_at":          v.CreatedAt,
	}
	return out
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// StateView State → API JSON。
func (s State) View() map[string]any {
	versions := make([]map[string]any, 0, len(s.Versions))
	for _, v := range s.Versions {
		versions = append(versions, v.View())
	}
	out := map[string]any{
		"note_id":         s.NoteID,
		"current_version": s.CurrentVersion,
		"versions":        versions,
		"latest":          nil,
	}
	if s.Latest != nil {
		out["latest"] = s.Latest.View()
	}
	return out
}

/* ---------- 读取 ---------- */

func (s *Service) thread(accountID, noteID string) (*Thread, error) {
	var t Thread
	err := s.DB.QueryRow(`SELECT id, account_id, note_id, current_version, created_at, updated_at
		FROM brag_coach_threads WHERE account_id=? AND note_id=?`, accountID, noteID).
		Scan(&t.ID, &t.AccountID, &t.NoteID, &t.CurrentVersion, &t.CreatedAt, &t.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *Service) versions(threadID string, limit int) ([]Version, error) {
	q := `SELECT id, thread_id, account_id, note_id, version, source, input_json, output_json, edited_text,
		input_version_id, idem_key, prompt_version, model, status, created_at
		FROM brag_coach_versions WHERE thread_id=? ORDER BY version DESC`
	args := []any{threadID}
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Version{}
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func scanVersion(row interface{ Scan(...any) error }) (Version, error) {
	var v Version
	var in, outp string
	if err := row.Scan(&v.ID, &v.ThreadID, &v.AccountID, &v.NoteID, &v.Version, &v.Source, &in, &outp,
		&v.EditedText, &v.InputVersionID, &v.IdemKey, &v.PromptVersion, &v.Model, &v.Status, &v.CreatedAt); err != nil {
		return v, err
	}
	_ = json.Unmarshal([]byte(in), &v.Input)
	_ = json.Unmarshal([]byte(outp), &v.Output)
	return v, nil
}

// Get 最新 + 最多 3 版。
func (s *Service) Get(accountID, noteID string) (State, error) {
	st := State{NoteID: noteID, Versions: []Version{}}
	t, err := s.thread(accountID, noteID)
	if err != nil {
		return st, err
	}
	if t == nil {
		return st, nil
	}
	vs, err := s.versions(t.ID, 3)
	if err != nil {
		return st, err
	}
	st.Thread, st.CurrentVersion, st.Versions = t, t.CurrentVersion, vs
	if len(vs) > 0 {
		st.Latest = &vs[0]
	}
	return st, nil
}

// Versions 全部（最多 3）。
func (s *Service) Versions(accountID, noteID string) ([]Version, error) {
	t, err := s.thread(accountID, noteID)
	if err != nil || t == nil {
		return []Version{}, err
	}
	return s.versions(t.ID, 3)
}

/* ---------- 写入 ---------- */

func mkID(prefix string) string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

// dirOf 方向：学生主方向 → 最近简历岗位 → 空。
func (s *Service) dirOf(accountID string) string {
	var d string
	_ = s.DB.QueryRow(`SELECT COALESCE(target_direction,'') FROM student_profiles
		WHERE account_id=? AND COALESCE(target_direction,'')<>'' LIMIT 1`, accountID).Scan(&d)
	if strings.TrimSpace(d) != "" {
		return strings.TrimSpace(d)
	}
	_ = s.DB.QueryRow(`SELECT COALESCE(position,'') FROM resume_history
		WHERE account_id=? AND COALESCE(position,'')<>'' ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).Scan(&d)
	return strings.TrimSpace(d)
}

// noteText 取 brag 原文（rawNote 非空 = 旧接口 text-only 兼容）。
func (s *Service) noteText(accountID, noteID, rawNote string) (string, error) {
	if strings.TrimSpace(rawNote) != "" {
		return strings.TrimSpace(rawNote), nil
	}
	var text string
	err := s.DB.QueryRow(`SELECT transcript_text FROM work_events
		WHERE id=? AND account_id=? AND status='active'`, noteID, accountID).Scan(&text)
	if err == sql.ErrNoRows {
		return "", errf(CodeNotFound, 404, "这条 brag 不存在或已删除")
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(text), nil
}

// inputVersionFor 解析本轮输入对应的版本（用于 3 版保留）：
//   - previous_note 命中某条 user 编辑版 → 该版（用户真正编辑的那一版）；
//   - 否则 latest 是 AI 版 → 它；
//   - 否则最近一条 AI 版；没有任何版本 → ""。
func (s *Service) inputVersionFor(threadID, prev string, latest *Version) string {
	if prev != "" {
		var id string
		if err := s.DB.QueryRow(`SELECT id FROM brag_coach_versions
			WHERE thread_id=? AND source='user' AND edited_text=? ORDER BY version DESC LIMIT 1`,
			threadID, prev).Scan(&id); err == nil && id != "" {
			return id
		}
	}
	if latest != nil && latest.Source == "ai" {
		return latest.ID
	}
	var id string
	if err := s.DB.QueryRow(`SELECT id FROM brag_coach_versions
		WHERE thread_id=? AND source='ai' ORDER BY version DESC LIMIT 1`, threadID).Scan(&id); err == nil {
		return id
	}
	return ""
}

// Ask 问教练：扣 1 次 coach → 调模型 → 落新版本（source=ai）→ 裁剪到 3 版。
// rawNote 非空时用于旧接口 text-only 场景（noteID 仍需唯一，可为 synthetic）。
func (s *Service) Ask(ctx context.Context, accountID, noteID, rawNote, previousNote, userUpdate, idemKey string) (State, *entitlements.Decision, error) {
	state := State{NoteID: noteID, Versions: []Version{}}
	noteID = strings.TrimSpace(noteID)
	if noteID == "" {
		return state, nil, errf(CodeBadRequest, 400, "note_id 必填")
	}
	// 幂等：同 key 直接返回已有版本，不再扣费（spec §1.2）。
	if key := strings.TrimSpace(idemKey); key != "" {
		var tid string
		if err := s.DB.QueryRow(`SELECT thread_id FROM brag_coach_versions
			WHERE account_id=? AND note_id=? AND idem_key=? LIMIT 1`,
			accountID, noteID, key).Scan(&tid); err == nil && tid != "" {
			st, gerr := s.Get(accountID, noteID)
			return st, nil, gerr
		}
	}
	note, err := s.noteText(accountID, noteID, rawNote)
	if err != nil {
		return state, nil, err
	}
	if len([]rune(note)) < 8 {
		return state, nil, errf(CodeBadRequest, 400, "这条 brag 太短，先补一句具体做了什么")
	}
	t, err := s.thread(accountID, noteID)
	if err != nil {
		return state, nil, err
	}
	if t == nil {
		id := mkID("bct_")
		now := s.now().Format(time.RFC3339)
		if _, err := s.DB.Exec(`INSERT INTO brag_coach_threads(id,account_id,note_id,current_version,created_at,updated_at)
			VALUES(?,?,?,0,?,?) ON CONFLICT(account_id,note_id) DO NOTHING`, id, accountID, noteID, now, now); err != nil {
			return state, nil, err
		}
		if t, err = s.thread(accountID, noteID); err != nil || t == nil {
			return state, nil, errf(CodeInternal, 500, "教练线程创建失败")
		}
	}
	// 上一轮编辑正文：未显式传时取最新版的 edited_text（或模型 editable_note）。
	var latest *Version
	if vs, verr := s.versions(t.ID, 1); verr == nil && len(vs) > 0 {
		latest = &vs[0]
	}
	prev := strings.TrimSpace(previousNote)
	if prev == "" && latest != nil {
		prev = strings.TrimSpace(latest.EditedText)
		if prev == "" {
			prev = strings.TrimSpace(latest.Output.EditableNote)
		}
	}
	// r45a-fix：记录本轮输入对应的版本（用户编辑版优先），裁剪时保留它。
	inputVersionID := s.inputVersionFor(t.ID, prev, latest)
	if s.LLM == nil {
		return state, nil, errf(CodeLLMFailed, 502, "模型未配置，无法生成教练笔记")
	}
	versionID := mkID("bcv_")
	ref := versionID
	var quota *entitlements.Decision
	if s.Ent != nil {
		dec, cerr := s.Ent.Consume(accountID, entitlements.FeatureCoach, ref)
		if cerr != nil {
			return state, nil, cerr
		}
		quota = &dec
	}
	refund := func() {
		if s.Ent != nil {
			s.Ent.Refund(accountID, entitlements.FeatureCoach, ref)
		}
	}
	in := Input{Note: note, PreviousNote: prev, UserUpdate: strings.TrimSpace(userUpdate),
		Direction: s.dirOf(accountID), IdempotencyKey: strings.TrimSpace(idemKey)}
	vars := map[string]string{
		"note":          note,
		"previous_note": prev,
		"user_update":   in.UserUpdate,
		"direction":     in.Direction,
		"language":      "auto (same language as NOTE)",
	}
	var out Output
	if err := s.LLM.CompleteJSON(ctx, accountID, Slot, vars, &out); err != nil {
		refund()
		return state, nil, errf(CodeLLMFailed, 502, "教练生成失败：%v", err)
	}
	out.MetricsToTrack = trimList(out.MetricsToTrack, 6)
	out.HowToComplete = trimList(out.HowToComplete, 6)
	out.NextActions = trimList(out.NextActions, 5)
	out.CareerContribution = strings.TrimSpace(out.CareerContribution)
	out.EditableNote = strings.TrimSpace(out.EditableNote)
	if out.empty() {
		refund()
		return state, nil, errf(CodeEmptyResult, 502, "这次没有生成可用的教练笔记（已退回本次额度），可补充一句再问")
	}
	edited := out.EditableNote
	if edited == "" {
		edited = strings.TrimSpace(out.CareerContribution)
	}
	model := ""
	if s.ModelOf != nil {
		model = strings.TrimSpace(s.ModelOf(Slot))
	}
	now := s.now().Format(time.RFC3339)
	tx, err := s.DB.Begin()
	if err != nil {
		refund()
		return state, nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE brag_coach_threads SET current_version=current_version+1, updated_at=? WHERE id=?`, now, t.ID); err != nil {
		refund()
		return state, nil, err
	}
	var ver int
	if err := tx.QueryRow(`SELECT current_version FROM brag_coach_threads WHERE id=?`, t.ID).Scan(&ver); err != nil {
		refund()
		return state, nil, err
	}
	inJSON, _ := json.Marshal(in)
	outJSON, _ := json.Marshal(out)
	if _, err := tx.Exec(`INSERT INTO brag_coach_versions
		(id,thread_id,account_id,note_id,version,source,input_json,output_json,edited_text,input_version_id,idem_key,prompt_version,model,status,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		versionID, t.ID, accountID, noteID, ver, "ai", string(inJSON), string(outJSON), edited,
		inputVersionID, in.IdempotencyKey, Slot, model, "done", now); err != nil {
		refund()
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return state, nil, errf(CodeBadRequest, 409, "并发写入冲突，请重试")
		}
		return state, nil, err
	}
	if err := prune(tx, t.ID, ver, inputVersionID); err != nil {
		refund()
		return state, nil, err
	}
	// r72：教练卡统一读 brag_coach_versions，不再新增独立卡片存储。
	// 旧卡片双写已停用（统一读 brag_coach_versions）。
	if err := tx.Commit(); err != nil {
		refund()
		return state, nil, err
	}
	st, gerr := s.Get(accountID, noteID)
	return st, quota, gerr
}

// ConsumeSuggestion（r89）：某条建议被「补进记录」后从教练卡上删除并持久化——
// 按文本在最新版的 metrics_to_track / next_actions 里精确匹配移除，防止重复点击堆重复内容。
func (s *Service) ConsumeSuggestion(accountID, noteID, text string) (State, error) {
	state := State{NoteID: noteID}
	text = strings.TrimSpace(text)
	if text == "" {
		return state, errf(CodeBadRequest, 400, "text 必填")
	}
	t, err := s.thread(accountID, noteID)
	if err != nil {
		return state, err
	}
	if t == nil {
		return state, errf(CodeNotFound, 404, "还没有教练笔记，先问一次教练")
	}
	vs, err := s.versions(t.ID, 1)
	if err != nil {
		return state, err
	}
	if len(vs) == 0 {
		return state, errf(CodeNotFound, 404, "还没有教练笔记，先问一次教练")
	}
	latest := vs[0]
	removed := false
	met := make([]string, 0, len(latest.Output.MetricsToTrack))
	for _, it := range latest.Output.MetricsToTrack {
		if strings.TrimSpace(it) == text {
			removed = true
			continue
		}
		met = append(met, it)
	}
	act := make([]string, 0, len(latest.Output.NextActions))
	for _, it := range latest.Output.NextActions {
		if strings.TrimSpace(it) == text {
			removed = true
			continue
		}
		act = append(act, it)
	}
	if !removed {
		return state, errf(CodeNotFound, 404, "建议不在当前教练卡上")
	}
	latest.Output.MetricsToTrack = met
	latest.Output.NextActions = act
	if _, err := s.DB.Exec(`UPDATE brag_coach_versions SET output_json=? WHERE id=?`,
		mustJSON(latest.Output), latest.ID); err != nil {
		return state, err
	}
	return s.Get(accountID, noteID)
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// SaveEdit 保存编辑正文：不扣权益；最新版是 user 版则就地更新，否则新增 vN（source=user）。
func (s *Service) SaveEdit(accountID, noteID, editedText string) (State, error) {
	state := State{NoteID: noteID, Versions: []Version{}}
	editedText = strings.TrimSpace(editedText)
	if editedText == "" {
		return state, errf(CodeBadRequest, 400, "edited_text 不能为空")
	}
	t, err := s.thread(accountID, noteID)
	if err != nil {
		return state, err
	}
	if t == nil {
		return state, errf(CodeNotFound, 404, "还没有教练笔记，先问一次教练")
	}
	vs, err := s.versions(t.ID, 1)
	if err != nil {
		return state, err
	}
	if len(vs) == 0 {
		return state, errf(CodeNotFound, 404, "还没有教练笔记，先问一次教练")
	}
	latest := vs[0]
	now := s.now().Format(time.RFC3339)
	tx, err := s.DB.Begin()
	if err != nil {
		return state, err
	}
	defer tx.Rollback()
	if latest.Source == "user" {
		if _, err := tx.Exec(`UPDATE brag_coach_versions SET edited_text=?, created_at=? WHERE id=?`, editedText, now, latest.ID); err != nil {
			return state, err
		}
		if _, err := tx.Exec(`UPDATE brag_coach_threads SET updated_at=? WHERE id=?`, now, t.ID); err != nil {
			return state, err
		}
	} else {
		if _, err := tx.Exec(`UPDATE brag_coach_threads SET current_version=current_version+1, updated_at=? WHERE id=?`, now, t.ID); err != nil {
			return state, err
		}
		var ver int
		if err := tx.QueryRow(`SELECT current_version FROM brag_coach_threads WHERE id=?`, t.ID).Scan(&ver); err != nil {
			return state, err
		}
		inJSON, _ := json.Marshal(latest.Input)
		outJSON, _ := json.Marshal(latest.Output)
		if _, err := tx.Exec(`INSERT INTO brag_coach_versions
			(id,thread_id,account_id,note_id,version,source,input_json,output_json,edited_text,input_version_id,idem_key,prompt_version,model,status,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			mkID("bcv_"), t.ID, accountID, noteID, ver, "user", string(inJSON), string(outJSON), editedText,
			latest.ID, "", latest.PromptVersion, latest.Model, "done", now); err != nil {
			return state, err
		}
		if err := prune(tx, t.ID, ver, latest.ID); err != nil {
			return state, err
		}
	}
	// 兼容旧表：把编辑正文同步成 approach（旧端只读这一列也能看到最新）。
	// r72：旧 notes_coach_cards 只读，不再随编辑双写。
	if err := tx.Commit(); err != nil {
		return state, err
	}
	return s.Get(accountID, noteID)
}

// prune 只保留 v1 + latest + latest 的输入版本（r45a-fix：不再用 latest-1）。
// inputVersionID 为空/失效时回退 latest-1，兼容修复前写入的旧行。
// prune（r89 改口径）：每次再问教练只保留最新一版——不堆历史；用户编辑原样落在最新版
// （SaveEdit：最新版是 user 版就地更新，否则插入 user 版，随后下次 Ask 一并收敛到 1 版）。
func prune(tx *sql.Tx, threadID string, latest int, inputVersionID string) error {
	_, err := tx.Exec(`DELETE FROM brag_coach_versions WHERE thread_id=? AND version<>?`, threadID, latest)
	return err
}

// dualWriteLegacy 旧 notes_coach_cards 双写（旧 iOS GET 仍可读）；失败不阻断。
func dualWriteLegacy(tx *sql.Tx, accountID, noteID string, out Output, now string) error {
	ev, _ := json.Marshal(append(append([]string{}, out.MetricsToTrack...), out.NextActions...))
	attention := strings.TrimSpace(out.CareerContribution)
	approach := strings.TrimSpace(out.EditableNote)
	_, err := tx.Exec(`INSERT INTO notes_coach_cards(note_id,account_id,attention,approach,evidence_json,done_flags,created_at)
		VALUES(?,?,?,?,?,'{}',?)
		ON CONFLICT(note_id) DO UPDATE SET attention=excluded.attention, approach=excluded.approach, evidence_json=excluded.evidence_json`,
		noteID, accountID, attention, approach, string(ev), now)
	return err
}

// LegacyCard 旧 GET /api/coach/card 视图：从最新版本映射回 attention/approach/evidence_items。
func (s *Service) LegacyCard(accountID, noteID string) (map[string]any, error) {
	st, err := s.Get(accountID, noteID)
	if err != nil {
		return nil, err
	}
	if st.Latest == nil {
		return nil, nil
	}
	v := *st.Latest
	approach := strings.TrimSpace(v.EditedText)
	if approach == "" {
		approach = v.Output.EditableNote
	}
	evidence := append(append([]string{}, v.Output.MetricsToTrack...), v.Output.NextActions...)
	return map[string]any{
		"attention":      v.Output.CareerContribution,
		"approach":       approach,
		"evidence_items": nonNilStrings(evidence),
		"version":        v.Version,
		"version_id":     v.ID,
		"generated":      true,
	}, nil
}

// Backfill 把旧 notes_coach_cards 回填成 thread + v1（source=legacy）；幂等。
// 保留原 created_at，保证月度计数连续（切换计数源时不会“额度重置”）。
func (s *Service) Backfill() (int, error) {
	// 旧教练卡回填是一次性数据迁移；成功后打 marker，后续冷启动不再扫描 notes_coach_cards。
	var sentinel string
	if err := s.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, "bragcoach.legacy_backfill.v1").Scan(&sentinel); err == nil && sentinel == "1" {
		return 0, nil
	}
	rows, err := s.DB.Query(`SELECT note_id, account_id, attention, approach, evidence_json, created_at
		FROM notes_coach_cards WHERE COALESCE(note_id,'')<>''`)
	if err != nil {
		return 0, err
	}
	type card struct{ noteID, accountID, attention, approach, evidence, createdAt string }
	cards := []card{}
	for rows.Next() {
		var c card
		if rows.Scan(&c.noteID, &c.accountID, &c.attention, &c.approach, &c.evidence, &c.createdAt) == nil {
			cards = append(cards, c)
		}
	}
	rows.Close()
	n := 0
	for _, c := range cards {
		if t, _ := s.thread(c.accountID, c.noteID); t != nil {
			continue
		}
		var note string
		_ = s.DB.QueryRow(`SELECT transcript_text FROM work_events WHERE id=? AND account_id=?`, c.noteID, c.accountID).Scan(&note)
		var ev []string
		_ = json.Unmarshal([]byte(c.evidence), &ev)
		out := Output{
			MetricsToTrack:     ev,
			HowToComplete:      []string{},
			CareerContribution: c.attention,
			NextActions:        []string{},
			EditableNote:       strings.TrimSpace(c.attention + "\n\n" + c.approach),
		}
		in := Input{Note: note}
		inJSON, _ := json.Marshal(in)
		outJSON, _ := json.Marshal(out)
		tid := mkID("bct_")
		now := s.now().Format(time.RFC3339)
		tx, err := s.DB.Begin()
		if err != nil {
			return n, err
		}
		if _, err := tx.Exec(`INSERT INTO brag_coach_threads(id,account_id,note_id,current_version,created_at,updated_at)
			VALUES(?,?,?,1,?,?) ON CONFLICT(account_id,note_id) DO NOTHING`, tid, c.accountID, c.noteID, c.createdAt, now); err != nil {
			tx.Rollback()
			continue
		}
		if _, err := tx.Exec(`INSERT INTO brag_coach_versions
			(id,thread_id,account_id,note_id,version,source,input_json,output_json,edited_text,idem_key,prompt_version,model,status,created_at)
			VALUES(?,?,?,?,1,'legacy',?,?,?,?,?,?, 'done', ?)`,
			mkID("bcv_"), tid, c.accountID, c.noteID, string(inJSON), string(outJSON), out.EditableNote,
			"", "legacy", "", c.createdAt); err != nil {
			tx.Rollback()
			continue
		}
		if err := tx.Commit(); err != nil {
			return n, err
		}
		n++
	}
	_, _ = s.DB.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, "bragcoach.legacy_backfill.v1", "1")
	return n, nil
}

func trimList(in []string, max int) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
		if max > 0 && len(out) >= max {
			break
		}
	}
	return out
}
