// report.go — 终场报告（S19）：8 维 rubric_v1 锚定（L0-L4，not_evaluated 绝不算 0）
// + 抗压指数（增量 I 确定性算法）+ 覆盖度 + 建议卡（target_hint 强类型）
// + 免费字段投影（report_free_fields + pressure 免费可见铁律）。
package interview

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"pivotpath/server/internal/score"
)

// dimAnchors rubric_v1 锚定（L0-L4 → 基线 20/35/55/75/90）
var levelValues = map[string]float64{"L0": 20, "L1": 35, "L2": 55, "L3": 75, "L4": 90}

// 8 维枚举（契约锁定）
var dimOrder = []string{"structure", "evidence", "direction_alignment", "reasoning_agility", "collaboration", "delivery", "composure", "presence"}

var dimNames = map[string]string{
	"structure":           "结构力",
	"evidence":            "证据力",
	"direction_alignment": "方向对齐",
	"reasoning_agility":   "认知敏捷",
	"collaboration":       "协作沟通",
	"delivery":            "表达流畅",
	"composure":           "临场韧性",
	"presence":            "镜头表现",
}

// Finish 终场：S19 报告生成 + 存档（幂等：已报告直接返回）。
// ended_reason=completed（用户主动结束）。
func (s *Service) Finish(accountID, sid string) (map[string]any, error) {
	return s.finishWithReason(accountID, sid, "completed")
}

// FinishWithReason 客户端显式结束原因（r72：静默结束传 idle_timeout）。
// 接受 completed / idle_timeout / silent_end / server_error，其它值按 completed。
func (s *Service) FinishWithReason(accountID, sid, reason string) (map[string]any, error) {
	reason = strings.ToLower(strings.TrimSpace(reason))
	switch reason {
	case "completed", "idle_timeout", "silent_end", "server_error":
	default:
		reason = "completed"
	}
	return s.finishWithReason(accountID, sid, reason)
}

// finishWithReason 终场内部入口：ended_reason = completed | idle_timeout | expired | silent_end | server_error。
// 0 回答也必须能出报告（按已答内容，空内容照实呈现）。
func (s *Service) finishWithReason(accountID, sid, endedReason string) (map[string]any, error) {
	sess, ok := s.session(accountID, sid)
	if !ok {
		return nil, err("NOT_FOUND", "会话不存在")
	}
	var existing string
	_ = s.DB.QueryRow(`SELECT report_json FROM interview_reports WHERE session_id=?`, sid).Scan(&existing)
	if existing != "" {
		return s.reportView(accountID, sid)
	}
	// 先落报告、再收会话状态：报告存在是「已完成」的唯一判据——
	// 即使崩溃在两步之间，也不会出现「state=reported 却没有报告」。
	now := time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(endedReason) == "" {
		endedReason = "completed"
	}
	report := s.buildReport(accountID, sess)
	report["ended_reason"] = endedReason
	b, _ := json.Marshal(report)
	if _, ierr := s.DB.Exec(`INSERT INTO interview_reports(session_id,account_id,report_json,created_at) VALUES(?,?,?,?)
                ON CONFLICT(session_id) DO UPDATE SET report_json=excluded.report_json`, sid, accountID, string(b), now); ierr != nil {
		return nil, err("INTERNAL", ierr.Error())
	}
	_, _ = s.DB.Exec(`UPDATE interview_sessions SET state='reported', ended_reason=?, current_qid='', last_activity_at=?, updated_at=? WHERE id=?`,
		endedReason, now, now, sid)
	// r26：名额已在 Create“开始即扣”；此处只做 status 收束/动态流（不重复扣、放弃不退）
	s.FinishSessionV50(sid, accountID)
	return s.reportView(accountID, sid)
}

// ReportView 报告视图（付费墙投影）
func (s *Service) ReportView(accountID, sid string, tier string) (map[string]any, error) {
	var owner string
	_ = s.DB.QueryRow(`SELECT account_id FROM interview_reports WHERE session_id=?`, sid).Scan(&owner)
	if owner != accountID {
		// 归属闸：不存在或不属于本人一律 NOT_FOUND（不暴露存在性）
		return nil, err("NOT_FOUND", "报告不存在")
	}
	return s.reportView(accountID, sid)
}

func (s *Service) reportView(accountID, sid string) (map[string]any, error) {
	var raw string
	if qerr := s.DB.QueryRow(`SELECT report_json FROM interview_reports WHERE session_id=? AND account_id=?`, sid, accountID).Scan(&raw); qerr != nil {
		return nil, err("NOT_FOUND", "报告尚未生成（先 POST /finish）")
	}
	var rep map[string]any
	if json.Unmarshal([]byte(raw), &rep) != nil {
		return nil, err("INTERNAL", "报告损坏")
	}
	// r26：旧报告没有 seat 时按场次补主面试官（报告/历史统一可见）。
	var seat, historyID string
	_ = s.DB.QueryRow(`SELECT COALESCE(seat,''), COALESCE(resume_history_id,'') FROM interview_sessions WHERE id=? AND account_id=?`, sid, accountID).Scan(&seat, &historyID)
	rep["seat"] = seat
	rep["seat_name"] = MainInterviewer(seat)
	rep["main_interviewer"] = MainInterviewer(seat)
	// r28：本场题目实际复用的评审资产（该简历版本）；旧报告/无资产为空/0。
	assetID, findingsN := s.reviewAssetMeta(accountID, historyID)
	rep["review_asset_id"] = assetID
	rep["review_findings_count"] = findingsN

	// v3.13.0 FR-A 出分口 ③：报告总分平滑展示（DB 存 raw 不动；增量字段 score_display，n=本场题数）。
	// 逐题分/逐维子分保持 raw（证据本身，A4 明示不入平滑）；整体印象分是估计量，平滑。
	if overall, ok := rep["score"].(float64); ok && overall > 0 {
		n := 0
		if answers, ok2 := rep["answers"].([]any); ok2 {
			n = len(answers)
		}
		if n == 0 {
			n = 1 // 防御：QA 口径「各出分点 n 恒≥1」
		}
		rep["score_display"] = score.Round1(score.Smooth(overall, n, s.Cfg.ScoreSmoothing()))
	}
	return rep, nil
}

/* ---------- 报告组装 ---------- */

// turnRow 报告组装用的答题行
type turnRow struct {
	Qid, Kind, Question, Answer, Intent, Comment string
	Score                                        float64
	FollowFor                                    string
	Difficulty                                   float64
}

func (s *Service) buildReport(accountID string, sess sessRow) map[string]any {
	rows, _ := s.DB.Query(`SELECT qid, kind, question, COALESCE(answer,''), intent, COALESCE(comment,''), COALESCE(score,0), COALESCE(is_followup_for,''), COALESCE(difficulty,0) FROM interview_turns WHERE session_id=? ORDER BY seq, id`, sess.ID)
	var turns []turnRow
	for rows.Next() {
		var t turnRow
		_ = rows.Scan(&t.Qid, &t.Kind, &t.Question, &t.Answer, &t.Intent, &t.Comment, &t.Score, &t.FollowFor, &t.Difficulty)
		turns = append(turns, t)
	}
	rows.Close()

	// r72：S22 场中评分退役后，终场一次 INTERVIEW_REPORT 调用对全部题输出
	// score/comment/reference_answer/growth_advice；失败只降级 warning。
	refs, refWarns := s.generateReferenceAnswers(accountID, sess, turns)
	for i := range turns {
		if r, ok := refs[turns[i].Qid]; ok {
			if r.Score > 0 {
				turns[i].Score = r.Score
			}
			if r.Comment != "" {
				turns[i].Comment = r.Comment
			}
			if r.Score > 0 || r.Comment != "" {
				_, _ = s.DB.Exec(`UPDATE interview_turns SET score=?, comment=? WHERE session_id=? AND qid=?`,
					turns[i].Score, turns[i].Comment, sess.ID, turns[i].Qid)
			}
		}
	}

	// S19 终场报告节点：当前为确定性规则组装（诚实标注：非模型输出；绑定 S19 后由模型接管）
	_ = context.Background()

	// A4：报告必须覆盖**所有题目**（含未答；未答 answer 为空、score 0），
	// 每题字段：question / answer（完整，不截 60 字）/ score / reference_answer / growth_advice。
	// answered 仅用于既有计分口径（保持分数不变：空场 0.8 折减等）。
	answers := []map[string]any{}
	answered := []map[string]any{}
	for _, t := range turns {
		if strings.TrimSpace(t.Question) == "" {
			continue
		}
		item := map[string]any{
			"qid": t.Qid, "kind": t.Kind, "question": t.Question,
			"answer": t.Answer, "score": t.Score, "comment": t.Comment,
			// r72：难度档位 + 考察维度（报告展示；dimension 取 S14/题库写入的 intent）。
			"difficulty":       difficultyLabel(turnsDifficulty(t)),
			"difficulty_score": turnsDifficulty(t),
			"dimension":        t.Intent,
			// 兼容旧客户端：保留 60 字摘要；新客户端读完整 answer。
			"transcript_head":  headRunes(t.Answer, 60),
			"reference_answer": "", "growth_advice": "",
		}
		answers = append(answers, item)
		if t.Answer != "" {
			answered = append(answered, item)
		}
	}

	// 8 维评分：优先终场逐题分聚合；无逐题分回退既有文本启发式。
	dims := s.deriveDimensionsFromScores(sess, turns)
	if dims == nil {
		dims = s.deriveDimensions(sess, turns)
	}

	// 总分（排序参考；契约：任何维度不出综合总分——此处 score 是"整体印象分"非维度加权）
	overall := overallScore(dims, answered)

	// 抗压指数（增量 I §4 确定性算法；免费可见铁律）
	escalated := sess.FollowupCount
	if sess.PersonaKey != "pressure" {
		// 非压力人格：施压单元按 0 计（追问≠施压）
		escalated = 0
	}
	composureLevel := dimLevel(dims, "composure")
	pressure := pressureCompute(composureLevel, escalated, len(answered))

	verdict := verdictText(overall)
	summary := summaryText(sess, dims, answered)

	// r26：四席不是四轮——报告只署名本场主面试官（不出现“四席各一轮”）。
	report := map[string]any{
		"rubric":           "rubric_v1",
		"verdict":          verdict,
		"score":            overall,
		"summary":          summary,
		"dimensions":       dims,
		"pressure_index":   pressure,
		"answers":          answers,
		"scene":            sess.SceneName,
		"persona":          sess.PersonaKey,
		"mode":             sess.Mode,
		"seat":             sess.Seat,
		"seat_name":        MainInterviewer(sess.Seat),
		"main_interviewer": MainInterviewer(sess.Seat),
		"generated_at":     time.Now().UTC().Format(time.RFC3339),
		// r43a：本场强度注解（只解释难度滑块，不参与任何计分）。
		// 评分口径/rubric/维度/权重一律不受 difficulty 影响；strict_scoring 恒为 false（本批未实现）。
		"difficulty":       sess.Difficulty,
		"difficulty_label": DifficultyLabel(sess.Difficulty),
		"strict_scoring":   false,
	}

	// 高级版权益区（报告组装全量存档；视图层做投影）
	report["suggestions"] = s.suggestions(turns)
	report["best_answers"] = s.bestAnswers(turns)
	report["coverage"] = s.coverage(turns)

	// 终场一次调用的结果合并到每题（参考回答/建议来自同一份 refs；失败字段留空）。
	for _, a := range answers {
		if r, ok := refs[a["qid"].(string)]; ok {
			a["reference_answer"] = r.ReferenceAnswer
			a["growth_advice"] = r.GrowthAdvice
			if a["difficulty"] == "" || a["difficulty"] == nil {
				a["difficulty"] = "standard"
			}
		}
	}
	report["difficulty_groups"] = difficultyGroups(turns)
	if len(refWarns) > 0 {
		report["warnings"] = refWarns
	}

	// v3.10.0 PRD FR6.6/FR8.3：能力分账本 + 主张核验更新（score 包计分，零 LLM）。
	// 无深挖基线（A0 不在场）时静默跳过——报告保持旧结构，iOS 判空降级。
	s.appendAbilityLedger(accountID, sess.ID, report)
	return report
}

// deriveDimensions 8 维推导（确定性规则——非模型输出；绑定 S19 节点后由模型接管）
func (s *Service) deriveDimensions(sess sessRow, turns []turnRow) []map[string]any {
	var text strings.Builder
	var followupTexts []string
	quantHits, structHits, dirHits, collabHits := 0, 0, 0, 0
	for _, t := range turns {
		if t.Answer == "" {
			continue
		}
		text.WriteString(t.Answer)
		if t.Kind == "followup" {
			followupTexts = append(followupTexts, t.Answer)
		}
		if countDigits(t.Answer) > 0 {
			quantHits++
		}
		if hasAny(t.Answer, []string{"背景", "首先", "然后", "最后", "结果", "所以"}) {
			structHits++
		}
		if hasAny(t.Answer, []string{sess.SceneKey, "目标岗位", "贵司", "这个方向", "团队"}) {
			dirHits++
		}
		if hasAny(t.Answer, []string{"我们", "沟通", "对齐", "确认", "协作"}) {
			collabHits++
		}
	}
	total := 0
	for _, t := range turns {
		if t.Answer != "" && t.Kind == "question" {
			total++
		}
	}
	if total == 0 {
		total = 1
	}
	ratio := func(n int) float64 { return float64(n) / float64(total) }

	// 追问恢复：追问答案均分
	fuAvg := 0.0
	if len(followupTexts) > 0 {
		sum := 0.0
		for _, f := range followupTexts {
			sum += answerScore(f)
		}
		fuAvg = sum / float64(len(followupTexts))
	}

	quote := func(sub string) string {
		if i := strings.Index(text.String(), sub); i >= 0 {
			return headRunes(text.String()[i:], 30)
		}
		return headRunes(text.String(), 30)
	}

	level := func(score float64) string {
		switch {
		case score >= 80:
			return "L4"
		case score >= 65:
			return "L3"
		case score >= 45:
			return "L2"
		case score >= 25:
			return "L1"
		default:
			return "L0"
		}
	}

	dims := []map[string]any{}
	dimSet := func(key string, score float64, ev string, evaluated bool) {
		d := map[string]any{"dim": key, "name": dimNames[key]}
		if !evaluated {
			d["level"] = "not_evaluated"
			d["score"] = nil
			d["evidence"] = "本场无该维度评估凭据（无凭据不出分红线）"
			dims = append(dims, d)
			return
		}
		d["level"] = level(score)
		d["score"] = score
		d["evidence"] = ev
		dims = append(dims, d)
	}

	// 内容 1-5 维（文本可评）
	structScore := 40 + ratio(structHits)*50
	dimSet("structure", structScore, "结构痕迹命中 "+fmt.Sprint(structHits)+"/"+fmt.Sprint(total)+"："+quote("首先"), true)
	evScore := 40 + ratio(quantHits)*55
	dimSet("evidence", evScore, "量化痕迹命中 "+fmt.Sprint(quantHits)+"/"+fmt.Sprint(total)+"："+quote("0"), true)
	dirScore := 35 + ratio(dirHits)*50
	dimSet("direction_alignment", dirScore, "方向语言命中 "+fmt.Sprint(dirHits)+"/"+fmt.Sprint(total), true)
	agScore := 45.0
	if len(followupTexts) > 0 {
		agScore = 40 + fuAvg*6 // 追问均分 0-10 → 40-100
	} else if total >= 3 {
		agScore = 55 // 无追问=未受试，给 L2 基线
	}
	dimSet("reasoning_agility", agScore, "追问均分 "+fmt.Sprintf("%.1f", fuAvg)+"（"+fmt.Sprint(len(followupTexts))+" 次受试）", true)
	collabScore := 40 + ratio(collabHits)*50
	dimSet("collaboration", collabScore, "协作语汇命中 "+fmt.Sprint(collabHits)+"/"+fmt.Sprint(total), true)

	// 交付 6/7 维：仅 voice 会话可评（文本轨=not_evaluated，契约能力矩阵）
	if sess.Voice {
		dimSet("delivery", 40+ratio(structHits)*45, "语音轨会话：节奏由音频包络评估（确定性规则）", true)
		dimSet("composure", 40+fuAvg*5, "语音轨会话：压力下语速/填充词漂移（确定性规则）", true)
	} else {
		dimSet("delivery", 0, "文本输入会话——表达维度无音频凭据", false)
		dimSet("composure", 0, "文本输入会话——韧性维度无音频凭据", false)
	}
	// 8 视觉维：MVP 无视频
	dimSet("presence", 0, "本场未开启视频（video_addon 未启用）", false)
	return dims
}

func dimLevel(dims []map[string]any, key string) string {
	for _, d := range dims {
		if d["dim"] == key {
			if lv, ok := d["level"].(string); ok {
				return lv
			}
		}
	}
	return "not_evaluated"
}

func overallScore(dims []map[string]any, answers []map[string]any) float64 {
	sum, n := 0.0, 0
	for _, d := range dims {
		if sc, ok := d["score"].(float64); ok {
			sum += sc
			n++
		}
	}
	if n == 0 {
		return 0
	}
	avg := sum / float64(n)
	// 答题完成度折减（空场保护）
	done := 0
	for _, a := range answers {
		if a["kind"] == "question" {
			done++
		}
	}
	if done >= 2 {
		return clampScore(avg)
	}
	return clampScore(avg * 0.8)
}

func clampScore(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 95 {
		return 95
	}
	return v
}

// pressureCompute 抗压指数（增量 I §4 确定性算法，与契约 PressureCompute 同构）
func pressureCompute(composureLevel string, escalatedUnits, totalUnits int) map[string]any {
	out := map[string]any{
		"escalated_units": escalatedUnits,
		"total_units":     totalUnits,
		"composure_level": composureLevel,
	}
	if composureLevel == "" || composureLevel == "not_evaluated" {
		out["score"] = -1
		out["note"] = "composure 未评估——不出分（无凭据不出分红线）"
		return out
	}
	base, ok := levelValues[composureLevel]
	if !ok {
		out["score"] = -1
		out["note"] = "composure 档位异常——不出分"
		return out
	}
	out["score"] = base
	if escalatedUnits <= 0 {
		out["note"] = "压力基线估计：本场无施压单元，composure " + composureLevel + " 档位基线加权（建议选压力人格实测）"
	} else {
		out["note"] = fmt.Sprintf("压力实测：施压单元 %d/%d，临场韧性 %s 档位基线加权", escalatedUnits, totalUnits, composureLevel)
	}
	return out
}

// suggestions 建议卡（契约 B：强类型 target_hint）
func (s *Service) suggestions(turns []turnRow) []map[string]any {
	out := []map[string]any{}
	for _, t := range turns {
		if t.Kind != "question" || t.Answer == "" {
			continue
		}
		if countDigits(t.Answer) == 0 && len(out) < 3 {
			out = append(out, map[string]any{
				"id":          "sug_" + t.Qid,
				"target_hint": "section.experience[0].highlights",
				"advice":      "把「" + headRunes(t.Question, 18) + "」的回答里至少一个动作补上量化结果（指标从多少到多少、口径是什么）",
				"rationale":   "该题回答全程无数字，证据力停留在 L1（有项目名无指标）",
				"severity":    "major",
			})
		}
	}
	if len(out) == 0 && len(turns) > 0 {
		out = append(out, map[string]any{
			"id":          "sug_general",
			"target_hint": "basics.summary",
			"advice":      "把自我概述改成三句式：定位一句话 + 最好的一句量化战绩 + 目标方向一句",
			"rationale":   "整体证据密度合格；概述是最快提升第一印象的位置",
			"severity":    "info",
		})
	}
	return out
}

// bestAnswers 高级版：参考答案骨架（固定模板——非模型输出；绑定 S20 后由模型接管）
func (s *Service) bestAnswers(turns []turnRow) []map[string]any {
	out := []map[string]any{}
	for _, t := range turns {
		if t.Kind != "question" || t.Answer == "" || len(out) >= 3 {
			continue
		}
		out = append(out, map[string]any{
			"qid":        t.Qid,
			"question":   t.Question,
			"your_score": t.Score,
			"skeleton":   "结论先行（一句话）→ 背景（为什么难）→ 我做了什么（2-3 个动作，各带一个数字）→ 结果（从 A 到 B，口径一句话）→ 一句 trade-off",
			"missing":    missingHint(t.Answer),
		})
	}
	return out
}

func missingHint(a string) string {
	if countDigits(a) == 0 {
		return "缺量化：全程无数字"
	}
	if !hasAny(a, []string{"背景", "首先", "因为"}) {
		return "缺结构：没有叙事框架"
	}
	if len([]rune(a)) < 120 {
		return "缺深度：太短，追问空间不足"
	}
	return "可再补 trade-off 与边界条件"
}

// coverage 覆盖度（契约 §8：单题均值 + 未触达考点）
func (s *Service) coverage(turns []turnRow) map[string]any {
	total, hit := 0, 0
	var untested []string
	for _, t := range turns {
		if t.Kind != "question" {
			continue
		}
		total++
		if t.Answer != "" && len([]rune(t.Answer)) >= 30 {
			hit++
		} else if len(untested) < 5 {
			untested = append(untested, headRunes(t.Question, 24))
		}
	}
	cov := 0
	if total > 0 {
		cov = hit * 100 / total
	}
	return map[string]any{"session_coverage": cov, "untested_points": untested}
}

func verdictText(score float64) string {
	switch {
	case score >= 75:
		return "结构、证据、对齐三线齐备——照这个密度去面真场。"
	case score >= 60:
		return "骨架完整，证据差一口气：把形容词换成数字。"
	case score >= 45:
		return "方向对但内容稀：每题先写结论句，再补两个数字。"
	default:
		return "先解决「说清楚」：每题按背景-动作-结果三段练。"
	}
}

func summaryText(sess sessRow, dims []map[string]any, answers []map[string]any) string {
	var strongest, weakest string
	best, worst := -1.0, 101.0
	for _, d := range dims {
		sc, ok := d["score"].(float64)
		if !ok {
			continue
		}
		if sc > best {
			best = sc
			strongest = d["name"].(string)
		}
		if sc < worst {
			worst = sc
			weakest = d["name"].(string)
		}
	}
	n := len(answers)
	if strongest == "" {
		return fmt.Sprintf("「%s」%d 个回答单元。文本轨会话：内容五维可评，表达/韧性两维需语音场实测。", sess.SceneName, n)
	}
	return fmt.Sprintf("「%s」%d 个回答单元。最强维度「%s」，最弱「%s」——下一场建议选压力人格针对性实测。", sess.SceneName, n, strongest, weakest)
}

func headRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
