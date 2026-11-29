// ledger.go — v3.10.0 PRD v1.4 FR6.6/FR8.3/FR8.4：面试域能力分账本与主张核验。
//
//	· claimQuestions：主张池抽样出题（防背题：未经考验 > 曾较差 > 弱维/方向兜底）
//	· AbilityLedgerView：本场分数卡（R1）数据——session_score/三档计数/官方分前后/逐问依据
//	· ClaimUpdates：本场主张核验更新（四态地图 + 待复测高亮）
//	· AbilityCurve：能力分曲线（GET /api/score/ability/curve）
//	· ClaimsView：主张全量（GET /api/score/claims）
//
// 计分一律在 score 包完成（R10 零 LLM）；本文件只做收集、落库与视图投影。
package interview

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"pivotpath/server/internal/score"
)

/* ---------- 主张池抽样出题（FR8.3） ---------- */

// claimQuestions 从主张池按优先级抽样出题（need 条封顶）。
// 每题挂 claim_id + dimension；题目文本从主张生成（问句式深挖——考的是用户自己写上简历的主张）。
// 主张池为空（旧深挖报告/未做过深挖）返回 nil——走 bank/S14 原路径。
func (s *Service) claimQuestions(accountID string, need int) []genQ {
	if need <= 0 {
		return nil
	}
	rows, qerr := s.DB.Query(`SELECT id, text, dimension, status FROM claims WHERE account_id=? ORDER BY created_at, id`, accountID)
	if qerr != nil {
		return nil
	}
	var claims []score.Claim
	for rows.Next() {
		var c score.Claim
		_ = rows.Scan(&c.ID, &c.Text, &c.Dimension, &c.Status)
		claims = append(claims, c)
	}
	rows.Close()
	if len(claims) == 0 {
		return nil
	}
	picked := score.SampleClaims(claims, need)
	out := make([]genQ, 0, len(picked))
	for i, c := range picked {
		q := genQ{
			ID:         fmt.Sprintf("q_claim_%d", i+1),
			Source:     "claim",
			Intent:     "主张核验：" + c.Dimension,
			TestPoints: []string{"主张真实性与掌握深度"},
			Question:   fmt.Sprintf("你的简历里写了「%s」——展开讲讲：当时具体怎么做的、结果数字是多少、如果重来会改哪一步？", c.Text),
			ClaimID:    c.ID, // Create 事务内随题落库 claim_id——Finish 按主张回写核验状态
		}
		out = append(out, q)
	}
	return out
}

/* ---------- Finish 扩展：能力分账本 + 主张更新 ---------- */

// AbilityLedger R1 本场分数卡数据（PRD FR6.6-D 契约字段）
type AbilityLedger struct {
	SessionScore   float64          `json:"session_score"`
	TierCounts     score.TierCounts `json:"tier_counts"`
	OfficialBefore float64          `json:"official_before"`
	OfficialAfter  float64          `json:"official_after"`
	NSessions      int              `json:"n_sessions"`
	Baseline       float64          `json:"baseline"`
	PerQuestion    []PerQuestionLed `json:"per_question"`
}

// PerQuestionLed 逐问档位依据（R1 折叠区：逐字引用 + 为什么不是上一档）
type PerQuestionLed struct {
	Qid             string `json:"qid"`
	QuestionSummary string `json:"question_summary"`
	Tier            string `json:"tier"`
	EvidenceQuote   string `json:"evidence_quote"`
	WhyNotNext      string `json:"why_not_next"`
}

// ClaimUpdate 主张核验更新（R5 地图 + 气泡主张计数）
type ClaimUpdate struct {
	ClaimID   string `json:"claim_id"`
	ClaimText string `json:"claim_text"`
	Dimension string `json:"dimension"`
	Tier      string `json:"tier"`
	PrevTier  string `json:"prev_tier"`
}

// appendAbilityLedger Finish 时收集三档 → score 包算账 → 写回报告 JSON + 更新主张状态。
// A0 取最新深挖的 score_cards.ability.total（旧报告回退 fire1 scores.ability；都没有则不生成账本——判空降级）。
func (s *Service) appendAbilityLedger(accountID, sid string, report map[string]any) {
	// 逐问收集（kind=question；未作答按较差计——简历写了答不上=虚胖）
	rows, qerr := s.DB.Query(`SELECT qid, question, COALESCE(tier,''), COALESCE(evidence_quote,''), COALESCE(why_not_next,''), COALESCE(answer,''), COALESCE(claim_id,'')
		FROM interview_turns WHERE session_id=? AND kind='question' ORDER BY seq`, sid)
	if qerr != nil {
		return
	}
	type qRow struct {
		qid, question, tier, eq, wnn, answer, claimID string
	}
	var qs []qRow
	for rows.Next() {
		var r qRow
		_ = rows.Scan(&r.qid, &r.question, &r.tier, &r.eq, &r.wnn, &r.answer, &r.claimID)
		qs = append(qs, r)
	}
	rows.Close()
	if len(qs) == 0 {
		return
	}

	tiers := make([]string, 0, len(qs))
	perQ := make([]PerQuestionLed, 0, len(qs))
	tc := score.TierCounts{}
	for _, r := range qs {
		tier := r.tier
		if tier == "" {
			if r.answer == "" {
				tier = score.TierPoor // 未作答/弃答按较差计
			} else {
				tier = score.TierFair // 无档位但有作答（旧 S22 输出）：按一般计（诚实兜底）
			}
		}
		switch tier {
		case score.TierGood:
			tc.Good++
		case score.TierFair:
			tc.Fair++
		case score.TierPoor:
			tc.Poor++
		}
		tiers = append(tiers, tier)
		perQ = append(perQ, PerQuestionLed{
			Qid: r.qid, QuestionSummary: headRunes(r.question, 40), Tier: tier,
			EvidenceQuote: r.eq, WhyNotNext: r.wnn,
		})
	}

	// A0（简历一票）：最新深挖报告能力分基准
	a0 := s.auditBaseline(accountID)
	if a0 <= 0 {
		return // 无深挖基线：不出账本（能力分由面试定义的前提是"简历推断"在场）
	}

	// 历史场次实测分（score_audit 官方能力分轨迹的权威数据源：本场之前各场 session_score）
	var hist []float64
	hrows, _ := s.DB.Query(`SELECT session_score FROM iv_ledgers WHERE account_id=? AND session_id != ? ORDER BY created_at`, accountID, sid)
	for hrows.Next() {
		var m float64
		_ = hrows.Scan(&m)
		hist = append(hist, m)
	}
	hrows.Close()

	m := score.SessionScore(a0, tiers)
	officialBefore := score.OfficialAbility(a0, hist)
	officialAfter := score.OfficialAbility(a0, append(hist, m))

	ledger := AbilityLedger{
		SessionScore:   m,
		TierCounts:     tc,
		OfficialBefore: officialBefore,
		OfficialAfter:  officialAfter,
		NSessions:      len(hist) + 1,
		Baseline:       a0,
		PerQuestion:    perQ,
	}
	report["ability_ledger"] = ledger

	// 主张状态更新（每题 claim_id 回写四态）+ claim_updates 视图
	updates := []ClaimUpdate{}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, r := range qs {
		if r.claimID == "" {
			continue
		}
		tier := r.tier
		if tier == "" {
			if r.answer == "" {
				tier = score.TierPoor
			} else {
				tier = score.TierFair
			}
		}
		var prev, text, dim string
		_ = s.DB.QueryRow(`SELECT status, text, dimension FROM claims WHERE id=? AND account_id=?`, r.claimID, accountID).Scan(&prev, &text, &dim)
		newStatus := score.TierToClaimStatus(tier)
		_, _ = s.DB.Exec(`UPDATE claims SET status=?, last_session_id=?, last_ts=? WHERE id=? AND account_id=?`,
			newStatus, sid, now, r.claimID, accountID)
		updates = append(updates, ClaimUpdate{ClaimID: r.claimID, ClaimText: text, Dimension: dim, Tier: tier, PrevTier: prev})
	}
	if len(updates) > 0 {
		report["claim_updates"] = updates
	}

	// 账本持久化（曲线与历史回溯数据源）
	lraw, _ := json.Marshal(ledger)
	_, _ = s.DB.Exec(`INSERT INTO iv_ledgers(session_id,account_id,session_score,official_after,tier_good,tier_fair,tier_poor,ledger_json,created_at)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(session_id) DO UPDATE SET session_score=excluded.session_score, official_after=excluded.official_after,
		tier_good=excluded.tier_good, tier_fair=excluded.tier_fair, tier_poor=excluded.tier_poor, ledger_json=excluded.ledger_json`,
		sid, accountID, m, officialAfter, tc.Good, tc.Fair, tc.Poor, string(lraw), now)

	// score_audit：能力分入账（R11 每分可指认——本场一票）
	delta := officialAfter - officialBefore
	_, _ = s.DB.Exec(`INSERT INTO score_audit(account_id,score_kind,delta,after_value,trigger,ref_id,note,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		accountID, "ability", delta, officialAfter, "interview", sid,
		fmt.Sprintf("实测 %.0f（较好 %d · 一般 %d · 较差 %d）", m, tc.Good, tc.Fair, tc.Poor), now)
}

// auditBaseline 最新深挖能力分基准 A0
func (s *Service) auditBaseline(accountID string) float64 {
	var fire1Raw string
	if qerr := s.DB.QueryRow(`SELECT fire1_json FROM deep_digs WHERE account_id=? AND state='reported' ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).Scan(&fire1Raw); qerr != nil {
		return 0
	}
	var f1 struct {
		Scores struct {
			Ability float64 `json:"ability"`
		} `json:"scores"`
		ScoreCards struct {
			Ability *score.ScoreCard `json:"ability"`
		} `json:"score_cards"`
	}
	if json.Unmarshal([]byte(fire1Raw), &f1) != nil {
		return 0
	}
	if f1.ScoreCards.Ability != nil {
		return f1.ScoreCards.Ability.Total
	}
	return f1.Scores.Ability
}

// OfficialAbilityNow 当前官方能力分（深挖结果页 P0 chip2 已面试态 / 曲线尾部）
func (s *Service) OfficialAbilityNow(accountID string) (float64, int) {
	a0 := s.auditBaseline(accountID)
	if a0 <= 0 {
		return 0, 0
	}
	var hist []float64
	rows, _ := s.DB.Query(`SELECT session_score FROM iv_ledgers WHERE account_id=? ORDER BY created_at`, accountID)
	for rows.Next() {
		var m float64
		_ = rows.Scan(&m)
		hist = append(hist, m)
	}
	rows.Close()
	return score.OfficialAbility(a0, hist), len(hist)
}

/* ---------- 曲线 / 主张 / 历史视图（只读端点数据源，计分零逻辑） ---------- */

// AbilityCurve GET /api/score/ability/curve：{baseline, points[]}
func (s *Service) AbilityCurve(accountID string) (map[string]any, error) {
	a0 := s.auditBaseline(accountID)
	if a0 <= 0 {
		return nil, err("NOT_FOUND", "还没有深挖基线（能力分由面试定义的前提是简历推断在场）")
	}
	rows, qerr := s.DB.Query(`SELECT l.session_id, l.created_at, l.session_score, l.official_after, l.tier_good, l.tier_fair, l.tier_poor
		FROM iv_ledgers l JOIN interview_sessions sess ON sess.id = l.session_id
		WHERE l.account_id=? ORDER BY l.created_at`, accountID)
	if qerr != nil {
		return nil, err("INTERNAL", qerr.Error())
	}
	defer rows.Close()
	points := []map[string]any{}
	for rows.Next() {
		var sid, ts string
		var m, off float64
		var g, f, p int
		_ = rows.Scan(&sid, &ts, &m, &off, &g, &f, &p)
		points = append(points, map[string]any{
			"session_id": sid, "ts": ts, "m": m, "official_after": off,
			"tier_counts": map[string]int{"good": g, "fair": f, "poor": p},
		})
	}
	return map[string]any{"baseline": a0, "points": points}, nil
}

// ClaimsView GET /api/score/claims：主张全量（按能力五维分组客户端做）
func (s *Service) ClaimsView(accountID string) (map[string]any, error) {
	rows, qerr := s.DB.Query(`SELECT id, text, dimension, status, COALESCE(last_session_id,''), COALESCE(last_ts,'')
		FROM claims WHERE account_id=? ORDER BY created_at, id`, accountID)
	if qerr != nil {
		return nil, err("INTERNAL", qerr.Error())
	}
	defer rows.Close()
	claims := []map[string]any{}
	counts := map[string]int{"untested": 0, "good": 0, "fair": 0, "poor": 0}
	for rows.Next() {
		var id, text, dim, status, lastSID, lastTS string
		_ = rows.Scan(&id, &text, &dim, &status, &lastSID, &lastTS)
		if _, ok := counts[status]; !ok {
			status = "untested"
		}
		counts[status]++
		item := map[string]any{"id": id, "text": text, "dimension": dim, "status": status}
		if lastSID != "" {
			item["last_session_id"] = lastSID
		}
		if lastTS != "" {
			item["last_ts"] = lastTS
		}
		claims = append(claims, item)
	}
	verified := counts["good"] + counts["fair"] + counts["poor"]
	return map[string]any{
		"claims": claims, "counts": counts,
		"verified": verified, "total": len(claims),
	}, nil
}

// HistoryWithLedger 面试历史场次扩展（+m、+tier_counts——R11 历史列表数据源）
func (s *Service) HistoryWithLedger(accountID string, sessions []map[string]any) {
	for _, item := range sessions {
		sid, _ := item["id"].(string)
		if sid == "" {
			continue
		}
		var m float64
		var g, f, p int
		qerr := s.DB.QueryRow(`SELECT session_score, tier_good, tier_fair, tier_poor FROM iv_ledgers WHERE session_id=?`, sid).Scan(&m, &g, &f, &p)
		if qerr == sql.ErrNoRows {
			continue
		}
		if qerr != nil {
			continue
		}
		item["m"] = m
		item["tier_counts"] = map[string]int{"good": g, "fair": f, "poor": p}
	}
}

// LatestClaimUpdatesFor 某场次的主张更新（报告视图重投影用）
func (s *Service) LatestClaimUpdatesFor(sid string, report map[string]any) {
	if _, ok := report["claim_updates"]; ok {
		return
	}
	var raw string
	if qerr := s.DB.QueryRow(`SELECT ledger_json FROM iv_ledgers WHERE session_id=?`, sid).Scan(&raw); qerr != nil {
		return
	}
	var led AbilityLedger
	if json.Unmarshal([]byte(raw), &led) != nil {
		return
	}
	report["ability_ledger"] = led
}
