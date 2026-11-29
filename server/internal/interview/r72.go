// r72.go — 四轮 / 追问档位 / 题库（懒生成 + 选 10 + 每题最多用 2 次）。
package interview

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/llm"
)

func normalizeRound(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "hr", "r1", "r2", "final":
		return strings.ToLower(strings.TrimSpace(s))
	}
	return ""
}

func roundFromSeat(seat string) string {
	switch normalizeSeat(seat) {
	case "ruth":
		return "hr"
	case "vera":
		return "r1"
	case "dean":
		return "r2"
	case "sterling":
		return "final"
	}
	return ""
}

func normalizeFollowupTier(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "basic", "gentle", "strict":
		return strings.ToLower(strings.TrimSpace(s))
	}
	return ""
}

func (s *Service) roundCfg(key string) (config.RoundCfg, bool) {
	key = normalizeRound(key)
	for _, r := range s.Cfg.Server().Interview.Rounds {
		if r.Key == key {
			return r, true
		}
	}
	return config.RoundCfg{}, false
}

func (s *Service) followupTierCfg(key string) (config.FollowupTierCfg, bool) {
	key = normalizeFollowupTier(key)
	for _, t := range s.Cfg.Server().Interview.FollowupTiers {
		if t.Key == key {
			return t, true
		}
	}
	return config.FollowupTierCfg{}, false
}

// difficultyScore 兼容旧 S14 的 basic|standard|stretch / L0-L4 与 0..1 数字。
func difficultyScore(q genQ) float64 {
	if q.Score > 0 {
		return clamp01(q.Score)
	}
	switch strings.ToLower(strings.TrimSpace(q.Difficulty)) {
	case "basic", "l0", "l1", "easy", "简单":
		return 0.25
	case "standard", "l2", "medium", "中等":
		return 0.55
	case "stretch", "l3", "l4", "hard", "困难":
		return 0.82
	}
	var f float64
	if _, err := fmt.Sscanf(strings.TrimSpace(q.Difficulty), "%f", &f); err == nil {
		return clamp01(f)
	}
	return 0.5
}

/* ---------- 题库 ---------- */

type bankQuestion struct {
	ID         string
	Question   string
	Dimension  string
	Difficulty float64
	Intent     string
	Hint       string
	Usage      int
}

// prepareRoundQuestions 按轮取题库；空则懒生成；失败返回 nil（Create 回退旧路径）。
func (s *Service) prepareRoundQuestions(sid string, req CreateRequest, prof config.ProfileCfg, scene config.SceneCfg,
	resume, direction, accountID string, round config.RoundCfg) []genQ {
	historyID := strings.TrimSpace(req.ResumeID)
	if historyID == "" {
		historyID = strings.TrimSpace(req.ResumeHistoryID)
	}
	if historyID == "" {
		return nil
	}
	need := round.QuestionCount
	if need <= 0 {
		need = prof.QuestionCount
	}
	if need <= 0 {
		need = 10
	}
	picked := s.pickBankQuestions(accountID, historyID, round.Key, req.Position, need)
	if len(picked) == 0 {
		if s.generateBank(accountID, historyID, round, req, scene, resume, direction, sid) == 0 {
			return nil
		}
		picked = s.pickBankQuestions(accountID, historyID, round.Key, req.Position, need)
	}
	out := make([]genQ, 0, len(picked))
	for _, q := range picked {
		out = append(out, genQ{
			ID: q.ID, Question: q.Question, Source: "bank", Intent: q.Dimension,
			TestPoints: splitHint(q.Hint), Difficulty: difficultyLabel(q.Difficulty), Score: q.Difficulty,
		})
	}
	return out
}

func splitHint(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ";")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func difficultyLabel(v float64) string {
	switch {
	case v >= 0.7:
		return "stretch"
	case v >= 0.4:
		return "standard"
	default:
		return "basic"
	}
}

// pickBankQuestions 选 N 题：usage 升序 → 难度分层 + 维度覆盖 + 去重；
// 每题最多用 2 次；全用满则整批重生成（由调用方 ensure）。
func (s *Service) pickBankQuestions(accountID, historyID, round, position string, need int) []bankQuestion {
	rows, err := s.DB.Query(`SELECT id,question,dimension,difficulty,intent,followup_hint,usage_count
		FROM interview_question_bank
		WHERE account_id=? AND resume_history_id=? AND round=? AND position=? AND usage_count<2`,
		accountID, historyID, round, position)
	if err != nil {
		return nil
	}
	var all []bankQuestion
	for rows.Next() {
		var q bankQuestion
		if rows.Scan(&q.ID, &q.Question, &q.Dimension, &q.Difficulty, &q.Intent, &q.Hint, &q.Usage) == nil {
			all = append(all, q)
		}
	}
	rows.Close()
	if len(all) == 0 {
		return nil
	}
	// usage 升序；同 usage 按难度分三层轮转，再按维度去重。
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Usage != all[j].Usage {
			return all[i].Usage < all[j].Usage
		}
		return all[i].Difficulty > all[j].Difficulty
	})
	buckets := [3][]bankQuestion{}
	for _, q := range all {
		switch {
		case q.Difficulty >= 0.68:
			buckets[0] = append(buckets[0], q)
		case q.Difficulty >= 0.4:
			buckets[1] = append(buckets[1], q)
		default:
			buckets[2] = append(buckets[2], q)
		}
	}
	out := make([]bankQuestion, 0, need)
	seenDim := map[string]bool{}
	seenQ := map[string]bool{}
	take := func(q bankQuestion) {
		if len(out) >= need || seenQ[q.ID] {
			return
		}
		seenQ[q.ID] = true
		seenDim[strings.ToLower(strings.TrimSpace(q.Dimension))] = true
		out = append(out, q)
	}
	// 第一轮：三档轮转 + 维度优先。
	for len(out) < need {
		added := false
		for i := 0; i < 3 && len(out) < need; i++ {
			for len(buckets[i]) > 0 {
				q := buckets[i][0]
				buckets[i] = buckets[i][1:]
				dim := strings.ToLower(strings.TrimSpace(q.Dimension))
				if dim != "" && seenDim[dim] {
					continue // 先尝试未覆盖维度；后面兜底再吃
				}
				take(q)
				added = true
				break
			}
		}
		if !added {
			break
		}
	}
	// 第二轮：补齐剩余（维度可重复，但仍去重题）。
	for _, q := range all {
		if len(out) >= need {
			break
		}
		if !seenQ[q.ID] {
			take(q)
		}
	}
	// 标记使用次数（每题最多 2 次）。
	now := time.Now().UTC().Format(time.RFC3339)
	for i := range out {
		_, _ = s.DB.Exec(`UPDATE interview_question_bank SET usage_count=usage_count+1, last_used_at=? WHERE id=?`, now, out[i].ID)
	}
	return out
}

// generateBank 懒生成一轮题库（15-40 题）；返回写入题数。
func (s *Service) generateBank(accountID, historyID string, round config.RoundCfg, req CreateRequest,
	scene config.SceneCfg, resume, direction, sid string) int {
	if s.LLM == nil {
		return 0
	}
	// 整批重生成：先删除旧题库（调用方已确认无可用题）。
	_, _ = s.DB.Exec(`DELETE FROM interview_question_bank WHERE account_id=? AND resume_history_id=? AND round=? AND position=?`,
		accountID, historyID, round.Key, req.Position)
	need := round.BankSize
	if need <= 0 {
		need = 20
	}
	vars := s.seatQuestionVars(accountID, req, need, scene, resume)
	vars["role_round"] = round.Key
	vars["role_brief"] = round.RoleBrief
	vars["focus"] = round.Focus
	vars["avoid"] = round.Avoid
	vars["difficulty_range"] = fmt.Sprintf("%.2f-%.2f", round.DifficultyMin, round.DifficultyMax)
	ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "interview", ID: sid})
	var pack struct {
		Questions []struct {
			QID          string     `json:"q_id"`
			Question     string     `json:"question"`
			Dimension    string     `json:"dimension"`
			Difficulty   jsonNumber `json:"difficulty"`
			FollowupHint jsonString `json:"followup_hint"`
			Intent       string     `json:"intent"`
		} `json:"questions"`
	}
	if err := s.LLM.CompleteJSON(ctx, accountID, s.s14Slot(req.questionLanguage), vars, &pack); err != nil || len(pack.Questions) == 0 {
		return 0
	}
	now := time.Now().UTC().Format(time.RFC3339)
	n := 0
	for i, q := range pack.Questions {
		question := strings.TrimSpace(q.Question)
		if question == "" {
			continue
		}
		id, _ := newID("iqb")
		if id == "" {
			id = fmt.Sprintf("iqb_%d_%d", time.Now().UnixNano(), i)
		}
		score := q.Difficulty.Float()
		if score <= 0 {
			score = 0.5
		}
		_, err := s.DB.Exec(`INSERT INTO interview_question_bank
			(id,account_id,resume_history_id,round,position,question,dimension,difficulty,intent,followup_hint,usage_count,last_used_at,generated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,0,'',?)`,
			id, accountID, historyID, round.Key, req.Position, question, strings.TrimSpace(q.Dimension),
			clamp01(score), strings.TrimSpace(q.Intent), q.FollowupHint.String(), now)
		if err == nil {
			n++
		}
	}
	return n
}

// jsonNumber/jsonString 兼容 S14 数字分与字符串。
type jsonNumber float64

func (n *jsonNumber) UnmarshalJSON(b []byte) error {
	var f float64
	if _, err := fmt.Sscanf(string(b), "%f", &f); err == nil {
		*n = jsonNumber(f)
	}
	return nil
}
func (n jsonNumber) Float() float64 { return float64(n) }

type jsonString string

func (s *jsonString) UnmarshalJSON(b []byte) error {
	*s = jsonString(strings.Trim(string(b), `"`))
	return nil
}
func (s jsonString) String() string { return strings.TrimSpace(string(s)) }

// ---------- 确定性追问（r72） ----------

func (s *Service) remainingSeconds(sess sessRow) int {
	prof, ok := s.Cfg.Server().Interview.Profiles[sess.Type]
	if !ok || prof.DurationSec <= 0 {
		return 40 * 60
	}
	if sess.Mode == "quick" {
		prof.DurationSec = 180
	}
	t, err := time.Parse(time.RFC3339, sess.CreatedAt)
	if err != nil {
		return prof.DurationSec
	}
	rem := prof.DurationSec - int(time.Since(t).Seconds())
	if rem < 0 {
		return 0
	}
	return rem
}

// ensureFollowups 主线答完时按 difficulty 降序取前 N 个已答题补追问（每题最多 1 个，
// 候选不足不补；剩余 < followup_stop_seconds 或 40 分钟到点不再追问）。
func (s *Service) ensureFollowups(sess sessRow, sid string) *genQ {
	iv := s.Cfg.Server().Interview
	if sess.Mode == "quick" { // 快面 4 题 0 追问
		return nil
	}
	if s.remainingSeconds(sess) < iv.FollowupStopSeconds {
		return nil
	}
	tier, ok := s.followupTierCfg(sess.FollowupTier)
	if !ok {
		tier, _ = s.followupTierCfg("basic")
	}
	limit := tier.Followups
	if limit <= 0 {
		return nil
	}
	rows, err := s.DB.Query(`SELECT t.qid, t.question, t.answer, COALESCE(t.difficulty,0)
		FROM interview_turns t
		WHERE t.session_id=? AND t.kind='question' AND t.answer<>''
		  AND NOT EXISTS (SELECT 1 FROM interview_turns f WHERE f.session_id=t.session_id AND f.is_followup_for=t.qid)
		ORDER BY COALESCE(t.difficulty,0) DESC, t.seq ASC LIMIT ?`, sid, limit)
	if err != nil {
		return nil
	}
	type cand struct {
		qid, question, answer string
		difficulty            float64
	}
	var cands []cand
	for rows.Next() {
		var c cand
		if rows.Scan(&c.qid, &c.question, &c.answer, &c.difficulty) == nil {
			cands = append(cands, c)
		}
	}
	rows.Close()
	if len(cands) == 0 {
		return nil
	}
	seatName, _ := seatMeta(sess.Seat)
	now := time.Now().UTC().Format(time.RFC3339)
	var first *genQ
	for i, c := range cands {
		q := s.followupQuestion(sess, sid, c.question, c.answer, seatName)
		if strings.TrimSpace(q) == "" {
			q = "能具体说说你刚才提到的「" + headRunes(c.question, 30) + "」吗？"
		}
		qid := c.qid + "_f1"
		if _, err := s.DB.Exec(`INSERT INTO interview_turns
			(session_id,qid,seq,kind,question,intent,test_points_json,source,score,is_followup_for,difficulty,created_at)
			VALUES(?,?,?,?,?,?,?,?,0,?,?,?)`,
			sid, qid, 1000+i, "followup", q, "追问：验证答案稳定性与深度", "[]", "followup", c.qid, c.difficulty, now); err != nil {
			continue
		}
		if first == nil {
			first = &genQ{ID: qid, Question: q, Source: "followup", Intent: "追问：验证答案稳定性与深度", Score: c.difficulty}
		}
	}
	if first == nil {
		return nil
	}
	_, _ = s.DB.Exec(`UPDATE interview_sessions SET followup_max=?, followup_count=followup_count+?,
		planned_questions=planned_questions+?, q_total=q_total+?, updated_at=? WHERE id=?`,
		limit, len(cands), len(cands), len(cands), now, sid)
	return first
}

// followupQuestion 调一次 S23；失败回退模板句（空串由调用方兜底）。
func (s *Service) followupQuestion(sess sessRow, sid, question, answer, seatName string) string {
	if s.LLM == nil {
		return ""
	}
	var fu struct {
		Action   string `json:"action"`
		Followup string `json:"followup"`
	}
	ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "interview", ID: sid})
	if err := s.LLM.CompleteJSON(ctx, sess.AccountID, "S23", map[string]string{
		"role_script": question, "question": question, "answer": answer, "seat_name": seatName,
	}, &fu); err != nil {
		return ""
	}
	if fu.Action != "followup" {
		return ""
	}
	return strings.TrimSpace(fu.Followup)
}

// IsLikelyEchoInput 粗略回声判定：partial 文本是当前题面/面试官台词的子串或高度重合，
// 不刷新 last_activity（ASR 回声修复的服务端兜底；主要修复仍在客户端硬静音）。
func (s *Service) IsLikelyEchoInput(accountID, sid, text string) bool {
	t := normalizeEcho(text)
	if len([]rune(t)) < 4 {
		return false
	}
	var qid, question string
	_ = s.DB.QueryRow(`SELECT current_qid FROM interview_sessions WHERE id=? AND account_id=?`, sid, accountID).Scan(&qid)
	if qid != "" {
		_ = s.DB.QueryRow(`SELECT question FROM interview_turns WHERE session_id=? AND qid=?`, sid, qid).Scan(&question)
	}
	q := normalizeEcho(question)
	if q == "" {
		return false
	}
	return strings.Contains(q, t) || strings.Contains(t, q)
}

func normalizeEcho(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (r >= 0x4E00 && r <= 0x9FFF) {
			b.WriteRune(r)
		}
	}
	return b.String()
}
