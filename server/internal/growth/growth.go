// Package growth 成长飞轮域：每日摸题（差距清单驱动）→ 答前/答后自评（信心 EMA）→
// 搞明白闭环（差距关闭）→ 位置 +1（每 N 条闭环）→ 全面重验（Fire1 轻量版复跑）。
// 免费层每日 3 题；basic+「再来一组」无限（无限刷题权益）。
// 成长分析（曲线/重验）为高级版权益（v10 定价：证据分析+成长分析）。
package growth

import (
        "context"
        "crypto/rand"
        "database/sql"
        "encoding/hex"
        "encoding/json"
        "fmt"
        "time"

        "pivotpath/server/internal/config"
        "pivotpath/server/internal/llm"
        "pivotpath/server/internal/score"
)

/* ---------- 错误 ---------- */

type gErr struct{ Code, Msg string }

func (e *gErr) Error() string { return e.Code + ": " + e.Msg }

func err(code, msg string) error { return &gErr{Code: code, Msg: msg} }

// AsErr 提取业务错误码
func AsErr(e error) (code, msg string, ok bool) {
        if ge, is := e.(*gErr); is {
                return ge.Code, ge.Msg, true
        }
        return "", "", false
}

/* ---------- Service ---------- */

// Service 成长服务
type Service struct {
        DB  *sql.DB
        Cfg *config.Manager
        LLM *llm.Manager
}

// New 构造
func New(db *sql.DB, cfg *config.Manager, llmM *llm.Manager) *Service {
        return &Service{DB: db, Cfg: cfg, LLM: llmM}
}

/* ---------- 今日摸题 ---------- */

// hasReportedDig 该账号是否有 reported 深挖（= 简历在场；v3.14.0 FR-A A2 门禁守卫）
func (s *Service) hasReportedDig(accountID string) bool {
        var n int
        _ = s.DB.QueryRow(`SELECT COUNT(*) FROM deep_digs WHERE account_id=? AND state='reported'`, accountID).Scan(&n)
        return n > 0
}

// Today 今日题目（无则按差距清单生成；首批优先用深挖 first_batch）。
// v3.14.0 FR-A A2：has_resume 守卫——无 reported 深挖（无简历）停发兜底题
// （growth 原自动造 3 题违反自家规则「未上传简历不出刷题/摸题类功能」）；
// has_resume=false 下发空列表，客户端渲染「先完成第一次深挖」引导卡。
// capturedToday v4.5：今日随记数（开始页 hero「今天记过了」对勾态数据源——随记对无深挖用户照常可用）
func (s *Service) capturedToday(accountID string) int {
        var n int
        day := today()
        _ = s.DB.QueryRow(`SELECT COUNT(*) FROM work_events WHERE account_id=? AND status='active' AND occurred_at LIKE ?`, accountID, day+"%").Scan(&n)
        return n
}

func (s *Service) Today(accountID, tier string) (map[string]any, error) {
        day := today()
        if !s.hasReportedDig(accountID) {
                // v4.5：无深挖用户照常下发随记相关数据（captured_today / capture_enabled——
                // has_resume=false 只停摸题族数据，随记/时间线/工具全量可用——A-L1 旁路闭环）
                return map[string]any{
                        "day": day, "questions": []map[string]any{}, "streak": s.streakView(accountID),
                        "tier": tier, "position_plus": s.positionPlusToday(accountID),
                        "next_allowed": tier != "free",
                        "next_note":    map[string]bool{"free": false, "basic": true, "pro": true}[tier],
                        "has_resume":   false,
                        "captured_today": s.capturedToday(accountID), // v4.5：今日随记数（hero 对勾态）
                        "capture_enabled": s.Cfg.Server().DeepDig.Capture.CaptureEnabled,
                }, nil
        }
        qs, err := s.questionsFor(accountID, day)
        if err != nil {
                return nil, err
        }
        if len(qs) == 0 {
                if cerr := s.createBatch(accountID, day, 0, true); cerr != nil {
                        return nil, cerr
                }
                qs, err = s.questionsFor(accountID, day)
                if err != nil {
                        return nil, err
                }
        }
        gcfg := s.Cfg.Server().Growth
        view := map[string]any{
                "captured_today":  s.capturedToday(accountID), // v4.5：今日随记数（hero 对勾态）
                "day":           day,
                "questions":     qs,
                "streak":        s.streakView(accountID),
                "tier":          tier,
                "position_plus": s.positionPlusToday(accountID),
                "next_allowed":  tier != "free",
                "next_note":     map[string]bool{"free": false, "basic": true, "pro": true}[tier],
                "has_resume":    true,
        }
        _ = gcfg
        return view, nil
}

// NextBatch 「再来一组」（basic+ 无限；免费层拒绝）
func (s *Service) NextBatch(accountID, tier string) ([]map[string]any, error) {
        if tier == "free" {
                // v3.14.0 A7-3：basic 买断 SKU 退役口径不再出现在报错文案
                return nil, err("QUOTA_EXCEEDED", "免费层每日 3 题；订阅（¥29.7/季）解锁无限刷题")
        }
        day := today()
        var maxSeq int
        _ = s.DB.QueryRow(`SELECT COALESCE(MAX(seq),0) FROM daily_questions WHERE account_id=? AND day=?`, accountID, day).Scan(&maxSeq)
        if cerr := s.createBatch(accountID, day, maxSeq, false); cerr != nil {
                return nil, cerr
        }
        return s.questionsFor(accountID, day)
}

// createBatch 生成一批题：优先深挖 first_batch 未用题，否则按差距清单造题
func (s *Service) createBatch(accountID, day string, seqBase int, first bool) error {
        gcfg := s.Cfg.Server().Growth
        batch := gcfg.DailyBatchSize
        if first {
                if v := s.Cfg.Server().DeepDig; v != (config.DeepDigCfg{}) {
                        // nothing special here; batch size unchanged
                        _ = v
                }
        }
        now := time.Now().UTC().Format(time.RFC3339)

        type cand struct {
                gapID string
                title string
                text  string
                src   string
        }
        cands := []cand{}

        // 1) 首批：最新深挖的 first_batch_questions（未入库的）
        var fire1Raw string
        _ = s.DB.QueryRow(`SELECT fire1_json FROM deep_digs WHERE account_id=? AND state='reported' ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).Scan(&fire1Raw)
        if fire1Raw != "" {
                var f1 struct {
                        FirstBatchQuestions []string `json:"first_batch_questions"`
                }
                if json.Unmarshal([]byte(fire1Raw), &f1) == nil {
                        used := map[string]bool{}
                        rows, _ := s.DB.Query(`SELECT question_text FROM daily_questions WHERE account_id=? AND q_source='llm_first_batch'`, accountID)
                        if rows != nil {
                                for rows.Next() {
                                        var q string
                                        _ = rows.Scan(&q)
                                        used[q] = true
                                }
                                rows.Close()
                        }
                        for _, q := range f1.FirstBatchQuestions {
                                if len(cands) >= batch {
                                        break
                                }
                                if !used[q] {
                                        cands = append(cands, cand{gapID: "", title: "", text: q, src: "llm_first_batch"})
                                }
                        }
                }
        }
        // 2) 差距清单补足（open/doing 优先，已关闭的跳过）
        //    注意：循环内有 break 提前退出，rows 必须在 tx.Begin 之前显式 Close，
        //    否则连接池耗尽 → Begin 永久阻塞（MaxOpenConns 限制下的经典死锁）。
        if len(cands) < batch {
                rows, qerr := s.DB.Query(`SELECT id, title, description FROM gap_items WHERE account_id=? AND status != 'closed' ORDER BY CASE priority WHEN 'high' THEN 0 WHEN 'mid' THEN 1 ELSE 2 END, rowid`, accountID)
                if qerr == nil {
                        for rows.Next() {
                                if len(cands) >= batch {
                                        break
                                }
                                var gid, title, desc string
                                _ = rows.Scan(&gid, &title, &desc)
                                cands = append(cands, cand{gapID: gid, title: title, text: questionForGap(title, desc), src: "gap"})
                        }
                        rows.Close() // 显式关闭（含提前退出路径）
                }
        }
        // 3) 兜底：位置巩固题
        for len(cands) < batch {
                cands = append(cands, cand{gapID: "", title: "", text: "把简历里最复杂的一段经历按 STAR 结构重讲一遍（巩固题）", src: "gap"})
        }

        tx, terr := s.DB.Begin()
        if terr != nil {
                return err("INTERNAL", terr.Error())
        }
        defer tx.Rollback()
        for i, c := range cands {
                qid, _ := newID("dq")
                if _, ierr := tx.Exec(`INSERT INTO daily_questions(id,account_id,dig_id,gap_id,day,seq,question_text,q_source,created_at)
                        VALUES(?,?,?,?,?,?,?,?,?)`,
                        qid, accountID, "", c.gapID, day, seqBase+i+1, c.text, c.src, now); ierr != nil {
                        return err("INTERNAL", ierr.Error())
                }
        }
        return tx.Commit()
}

func questionForGap(title, desc string) string {
        switch title {
        case "量化成果表达":
                return "讲一个你量化过收益的项目：数字怎么算的？口径是什么？"
        case "复杂项目的端到端叙事":
                return "用 5 分钟讲你简历里最复杂的项目：背景、决策、权衡、结果。"
        case "行业与业务洞察":
                return "你所在业务的核心指标是什么？你的工作怎么影响它？"
        case "深水区难题经验":
                return "讲一次你解决的疑难问题：怎么定位的？最难的点在哪？"
        case "跨团队影响力":
                return "讲一次你推动其他团队做成的事：怎么说服的？结果如何？"
        case "薪资谈判素材":
                return "你的市场锚点是什么？列三条支撑你涨薪 30% 的证据。"
        default:
                return "围绕「" + title + "」：你最近一次相关实践是什么？（" + desc + "）"
        }
}

func (s *Service) questionsFor(accountID, day string) ([]map[string]any, error) {
        rows, qerr := s.DB.Query(`SELECT q.id, q.question_text, q.q_source, q.gap_id, q.answered_at IS NOT NULL, q.got_it, COALESCE(g.title,''), q.conf_before, q.conf_after, q.score
                FROM daily_questions q LEFT JOIN gap_items g ON g.id = q.gap_id
                WHERE q.account_id=? AND q.day=? ORDER BY q.seq`, accountID, day)
        if qerr != nil {
                return nil, err("INTERNAL", qerr.Error())
        }
        defer rows.Close()
        out := []map[string]any{}
        for rows.Next() {
                var id, text, src, gapID, gapTitle string
                var answered, gotIt bool
                var confB, confA, score sql.NullFloat64
                _ = rows.Scan(&id, &text, &src, &gapID, &answered, &gotIt, &gapTitle, &confB, &confA, &score)
                q := map[string]any{
                        "id": id, "question": text, "source": src, "gap_id": gapID, "gap_title": gapTitle,
                        "answered": answered, "got_it": gotIt,
                }
                if confB.Valid {
                        q["conf_before"] = confB.Float64
                }
                if confA.Valid {
                        q["conf_after"] = confA.Float64
                }
                if score.Valid {
                        q["score"] = score.Float64
                }
                out = append(out, q)
        }
        return out, nil
}

/* ---------- 答题（自评 + EMA + 讲评） ---------- */

// Answer 提交答案：记自评 → 更新差距信心 EMA → 讲评（确定性规则评分，非模型调用；rubric 明细为 pro 权益）
func (s *Service) Answer(accountID, questionID, answerText string, confBefore, confAfter *float64, tier string) (map[string]any, error) {
        if len([]rune(answerText)) < 5 {
                return nil, err("BAD_REQUEST", "答案太短了，认真写两句")
        }
        var gapID string
        var answeredAt sql.NullString
        var existingConfAfter sql.NullFloat64
        err0 := s.DB.QueryRow(`SELECT gap_id, answered_at, conf_after FROM daily_questions WHERE id=? AND account_id=?`,
                questionID, accountID).Scan(&gapID, &answeredAt, &existingConfAfter)
        if err0 == sql.ErrNoRows {
                return nil, err("QUESTION_NOT_FOUND", "题目不存在")
        }
        if err0 != nil {
                return nil, err("INTERNAL", err0.Error())
        }
        if answeredAt.Valid {
                return nil, err("BAD_REQUEST", "这题已经答过了")
        }

        now := time.Now().UTC().Format(time.RFC3339)
        rubric := ruleRubric(answerText) // 讲评（内容维度；确定性规则——非模型输出，诚实标注）
        rubricJSON, _ := json.Marshal(rubric)

        var gapConfAfter float64
        var gapDelta float64
        if gapID != "" {
                gapConfAfter, gapDelta = s.updateGapConfidence(accountID, gapID, questionID, confAfter)
        }
        tx, terr := s.DB.Begin()
        if terr != nil {
                return nil, err("INTERNAL", terr.Error())
        }
        defer tx.Rollback()
        var cb, ca any
        if confBefore != nil {
                cb = *confBefore
        }
        if confAfter != nil {
                ca = *confAfter
        }
        if _, uerr := tx.Exec(`UPDATE daily_questions SET answer_text=?, conf_before=?, conf_after=?, score=?, rubric_json=?, answered_at=? WHERE id=?`,
                answerText, cb, ca, rubric["score"], string(rubricJSON), now, questionID); uerr != nil {
                return nil, err("INTERNAL", uerr.Error())
        }
        if cerr := tx.Commit(); cerr != nil {
                return nil, err("INTERNAL", cerr.Error())
        }
        s.touchStreak(accountID)

        out := map[string]any{
                "question_id": questionID,
                "score":       rubric["score"],
                "verdict":     rubric["verdict"],
                "tips":        rubric["tips"],
        }
        // 证据分析（rubric 逐维明细 + 引用链）= 高级版权益
        if tier == "pro" {
                out["rubric"] = rubric["dims"]
                out["evidence"] = rubric["evidence"]
        }
        if gapID != "" {
                out["gap_confidence"] = gapConfAfter
                out["gap_confidence_delta"] = gapDelta
        }
        return out, nil
}

// updateGapConfidence 信心 EMA：gap.conf = conf*(1-α) + conf_after*α（无自评则按答案评分映射）
func (s *Service) updateGapConfidence(accountID, gapID, questionID string, confAfter *float64) (float64, float64) {
        gcfg := s.Cfg.Server().Growth
        var cur float64
        if err := s.DB.QueryRow(`SELECT confidence FROM gap_items WHERE id=?`, gapID).Scan(&cur); err != nil {
                return 0, 0
        }
        target := cur
        if confAfter != nil {
                target = *confAfter
        } else {
                target = cur + 5 // 无自评轻推
        }
        next := cur*(1-gcfg.ConfidenceEMA) + target*gcfg.ConfidenceEMA
        delta := next - cur
        now := time.Now().UTC().Format(time.RFC3339)
        _, _ = s.DB.Exec(`UPDATE gap_items SET confidence=?, status=CASE WHEN status='open' THEN 'doing' ELSE status END WHERE id=?`, next, gapID)
        _, _ = s.DB.Exec(`INSERT INTO confidence_events(account_id,gap_id,question_id,delta,after_value,created_at) VALUES(?,?,?,?,?,?)`,
                accountID, gapID, questionID, delta, next, now)
        return next, delta
}

/* ---------- 搞明白闭环 ---------- */

// GotIt 标记搞明白：conf_after ≥ 阈值 → 差距闭环；每 N 条闭环 → 位置 +1
func (s *Service) GotIt(accountID, questionID string) (map[string]any, error) {
        var gapID string
        var gotIt bool
        var confAfter sql.NullFloat64
        err0 := s.DB.QueryRow(`SELECT gap_id, got_it, conf_after FROM daily_questions WHERE id=? AND account_id=?`,
                questionID, accountID).Scan(&gapID, &gotIt, &confAfter)
        if err0 == sql.ErrNoRows {
                return nil, err("QUESTION_NOT_FOUND", "题目不存在")
        }
        if err0 != nil {
                return nil, err("INTERNAL", err0.Error())
        }
        if gotIt {
                return nil, err("BAD_REQUEST", "已经标记过搞明白了")
        }
        if !confAfter.Valid {
                return nil, err("BAD_REQUEST", "先答题并自评，再标记搞明白")
        }
        now := time.Now().UTC().Format(time.RFC3339)
        if _, uerr := s.DB.Exec(`UPDATE daily_questions SET got_it=1 WHERE id=?`, questionID); uerr != nil {
                return nil, err("INTERNAL", uerr.Error())
        }
        out := map[string]any{"question_id": questionID, "gap_closed": false}
        gcfg := s.Cfg.Server().Growth

        var closedNow bool
        if gapID != "" && confAfter.Float64 >= gcfg.ConfidenceClose {
                if _, uerr := s.DB.Exec(`UPDATE gap_items SET status='closed', closed_at=? WHERE id=? AND status != 'closed'`, now, gapID); uerr == nil {
                        closedNow = true
                        out["gap_closed"] = true
                }
        }
        // 位置 +1 事件（每 N 条闭环触发一次；按闭环总数整除判定）
        var closedTotal int
        _ = s.DB.QueryRow(`SELECT COUNT(*) FROM gap_items WHERE account_id=? AND status='closed'`, accountID).Scan(&closedTotal)
        out["closed_gaps_total"] = closedTotal

        if closedNow && closedTotal > 0 && closedTotal%gcfg.GapCloseToReverify == 0 {
                var lastPerc float64
                var resumeS, abilityS float64
                var digID string
                _ = s.DB.QueryRow(`SELECT dig_id, resume_score, ability_score, percentile FROM position_scores WHERE account_id=? ORDER BY id DESC LIMIT 1`,
                        accountID).Scan(&digID, &resumeS, &abilityS, &lastPerc)
                newPerc := lastPerc + float64(gcfg.PositionStep)
                if newPerc > float64(gcfg.PositionCap) {
                        newPerc = float64(gcfg.PositionCap)
                }
                if newPerc > lastPerc {
                        if _, ierr := s.DB.Exec(`INSERT INTO position_scores(account_id,dig_id,resume_score,ability_score,percentile,pool_type,note,created_at)
                                VALUES(?,?,?,?,?,?,?,?)`,
                                accountID, digID, resumeS, abilityS+1, newPerc, "通用中级候选池", "gap_closed +1", now); ierr == nil {
                                // 今日位置+1 标记（今日 Tab 触点 7 展示）
                                _, _ = s.DB.Exec(`INSERT INTO kv(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
                                        "position_plus:"+accountID+":"+today(), fmt.Sprintf("%.0f", newPerc))
                                out["position_plus"] = newPerc
                        }
                }
        }
        return out, nil
}

/* ---------- 成长分析（高级版权益） ---------- */

// Curve 成长曲线：位置历史 + 差距统计 + 信心走势（pro）
func (s *Service) Curve(accountID string) (map[string]any, error) {
        rows, qerr := s.DB.Query(`SELECT resume_score, ability_score, percentile, pool_type, note, created_at FROM position_scores WHERE account_id=? ORDER BY id`, accountID)
        if qerr != nil {
                return nil, err("INTERNAL", qerr.Error())
        }
        defer rows.Close()
        history := []map[string]any{}
        for rows.Next() {
                var rs, ab, pc float64
                var pool, note, at string
                _ = rows.Scan(&rs, &ab, &pc, &pool, &note, &at)
                history = append(history, map[string]any{
                        "resume_score": rs, "ability_score": ab, "percentile": pc, "pool": pool, "note": note, "at": at,
                })
        }
        var openN, doingN, closedN int
        _ = s.DB.QueryRow(`SELECT
                SUM(CASE WHEN status='open' THEN 1 ELSE 0 END),
                SUM(CASE WHEN status='doing' THEN 1 ELSE 0 END),
                SUM(CASE WHEN status='closed' THEN 1 ELSE 0 END)
                FROM gap_items WHERE account_id=?`, accountID).Scan(&openN, &doingN, &closedN)
        var avgConf sql.NullFloat64
        _ = s.DB.QueryRow(`SELECT AVG(confidence) FROM gap_items WHERE account_id=?`, accountID).Scan(&avgConf)

        out := map[string]any{
                "position_history":         history,
                "gaps":                     map[string]any{"open": openN, "doing": doingN, "closed": closedN},
                "streak":                   s.streakView(accountID),
                "confidence_events_recent": s.recentConfidence(accountID, 20),
        }
        if avgConf.Valid {
                out["avg_confidence"] = avgConf.Float64
        }
        return out, nil
}

// Gaps 差距清单看板（全员可见——每日引擎燃料；热力色客户端渲染）
func (s *Service) Gaps(accountID string) ([]map[string]any, error) {
        rows, qerr := s.DB.Query(`SELECT id, title, description, priority, confidence, status, created_at FROM gap_items WHERE account_id=? ORDER BY CASE priority WHEN 'high' THEN 0 WHEN 'mid' THEN 1 ELSE 2 END, rowid`, accountID)
        if qerr != nil {
                return nil, err("INTERNAL", qerr.Error())
        }
        defer rows.Close()
        out := []map[string]any{}
        for rows.Next() {
                var id, title, desc, prio, status, at string
                var conf float64
                _ = rows.Scan(&id, &title, &desc, &prio, &conf, &status, &at)
                heat := "red"
                if conf >= 70 {
                        heat = "green"
                } else if conf >= 40 {
                        heat = "yellow"
                }
                out = append(out, map[string]any{
                        "id": id, "title": title, "desc": desc, "priority": prio,
                        "confidence": conf, "status": status, "heat": heat, "created_at": at,
                })
        }
        return out, nil
}

// Reverify 全面重验（pro）：Fire1 轻量复跑 → 新双分 + 新位置（+5 封顶 85）+ A2 版简历
func (s *Service) Reverify(accountID, tier string) (map[string]any, error) {
        if tier != "pro" {
                return nil, err("ENTITLEMENT_MISSING", "全面重验属于高级版权益（成长分析）")
        }
        var resume, jd, intent string
        var mode string
        err0 := s.DB.QueryRow(`SELECT mode, resume_text, jd_text, intent FROM deep_digs WHERE account_id=? AND state='reported' ORDER BY created_at DESC, rowid DESC LIMIT 1`,
                accountID).Scan(&mode, &resume, &jd, &intent)
        if err0 == sql.ErrNoRows {
                return nil, err("NOT_FOUND", "先完成一次深挖，才能全面重验")
        }
        if err0 != nil {
                return nil, err("INTERNAL", err0.Error())
        }
        var lastPerc float64
        _ = s.DB.QueryRow(`SELECT percentile FROM position_scores WHERE account_id=? ORDER BY id DESC LIMIT 1`, accountID).Scan(&lastPerc)

        var f1 struct {
                Scores struct {
                        Resume  float64 `json:"resume"`
                        Ability float64 `json:"ability"`
                } `json:"scores"`
                Position struct {
                        Percentile float64 `json:"percentile"`
                        Wording    string  `json:"wording"`
                        Pool       string  `json:"pool"`
                } `json:"position"`
                ResumeA json.RawMessage `json:"resume_a"`
        }
        reverifyCtx := llm.WithBiz(context.Background(), llm.Biz{Type: "growth", ID: accountID}) // 每场成本归因（重验）
        // v3.11.0 FR-A：钱途档下线——上一轮差距清单查询（原为薪资档换算输入）随之移除
        if cerr := s.LLM.CompleteJSON(reverifyCtx, accountID, "S11", map[string]string{
                "resume": resume, "intent": intent, "jd": jd,
                "previous_percentile": fmt.Sprintf("%.0f", lastPerc),
        }, &f1); cerr != nil {
                return nil, err("INTERNAL", "重验生成失败: "+cerr.Error())
        }
        now := time.Now().UTC().Format(time.RFC3339)
        if _, ierr := s.DB.Exec(`INSERT INTO position_scores(account_id,dig_id,resume_score,ability_score,percentile,pool_type,note,created_at) VALUES(?,?,?,?,?,?,?,?)`,
                accountID, "", f1.Scores.Resume, f1.Scores.Ability, f1.Position.Percentile, f1.Position.Pool, "reverify", now); ierr != nil {
                return nil, err("INTERNAL", ierr.Error())
        }
        // A2 重验版简历
        vid, _ := newID("rv")
        var digID string
        _ = s.DB.QueryRow(`SELECT id FROM deep_digs WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).Scan(&digID)
        if _, ierr := s.DB.Exec(`INSERT INTO resume_versions(id,account_id,dig_id,ver,payload_json,created_at) VALUES(?,?,?,?,?,?)`,
                vid, accountID, digID, "A2", string(f1.ResumeA), now); ierr != nil {
                return nil, err("INTERNAL", ierr.Error())
        }
        // v3.14.1 FR-C2：复核出分口补 _display（与深挖报告同款算式 score.Round1(score.Smooth(raw,5,sm))）
        // ——成长 Tab 复核卡分数展示接入统一口径，服务端热更 score_calib 后不发版口径即跟随。
        sm := s.Cfg.ScoreSmoothing()
        return map[string]any{
                "scores":   map[string]any{"resume": f1.Scores.Resume, "ability": f1.Scores.Ability},
                "scores_display": map[string]any{
                        "resume":  score.Round1(score.Smooth(f1.Scores.Resume, 5, sm)),
                        "ability": score.Round1(score.Smooth(f1.Scores.Ability, 5, sm)),
                },
                "position": map[string]any{"percentile": f1.Position.Percentile, "wording": f1.Position.Wording, "pool": f1.Position.Pool},
                // v3.11.0 FR-A：全局钱途档（salary_band）下线——重验接口停填（iOS GrowthView 展示位已删，字段保留解码兼容）
                "note":       "全面重验完成",
                "version_id": vid,
        }, nil
}

/* ---------- streak ---------- */

type streakState struct {
        Count   int    `json:"count"`
        LastDay string `json:"last_day"`
}

func (s *Service) streakView(accountID string) map[string]any {
        var raw string
        _ = s.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, "streak:"+accountID).Scan(&raw)
        st := streakState{}
        _ = json.Unmarshal([]byte(raw), &st)
        today := today()
        active := st.LastDay == today
        return map[string]any{"count": st.Count, "active_today": active}
}

func (s *Service) touchStreak(accountID string) {
        gcfg := s.Cfg.Server().Growth
        today := today()
        var raw string
        _ = s.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, "streak:"+accountID).Scan(&raw)
        st := streakState{}
        _ = json.Unmarshal([]byte(raw), &st)
        switch {
        case st.LastDay == today:
                return // 今天已计
        case st.LastDay == prevDay(today) || (gcfg.StreakGraceDays >= 1 && st.LastDay == prevDay(prevDay(today))):
                st.Count++
        default:
                st.Count = 1
        }
        st.LastDay = today
        b, _ := json.Marshal(st)
        _, _ = s.DB.Exec(`INSERT INTO kv(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
                "streak:"+accountID, string(b))
}

func (s *Service) positionPlusToday(accountID string) any {
        var v string
        _ = s.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, "position_plus:"+accountID+":"+today()).Scan(&v)
        if v == "" {
                return nil
        }
        return v
}

func (s *Service) recentConfidence(accountID string, n int) []map[string]any {
        rows, _ := s.DB.Query(`SELECT delta, after_value, created_at FROM confidence_events WHERE account_id=? ORDER BY id DESC LIMIT ?`, accountID, n)
        if rows == nil {
                return []map[string]any{}
        }
        defer rows.Close()
        out := []map[string]any{}
        for rows.Next() {
                var d, a float64
                var at string
                _ = rows.Scan(&d, &a, &at)
                out = append(out, map[string]any{"delta": d, "after": a, "at": at})
        }
        return out
}

/* ---------- 规则讲评（v3.9.13 诚实标注：确定性规则评分，非模型输出） ---------- */

// ruleRubric 答案讲评（内容维度；无 LLM 依赖的确定性评分：长度+结构启发。
// 注意：这不是模型调用，也不冒充模型——证据文案明确标注规则来源）
func ruleRubric(answer string) map[string]any {
        r := []rune(answer)
        n := len(r)
        score := 40.0
        if n > 60 {
                score += 10
        }
        if n > 150 {
                score += 10
        }
        if containsAnyStr(answer, []string{"结果", "上线", "收益", "提升", "下降", "%", "万", "倍"}) {
                score += 15 // 量化痕迹
        }
        if containsAnyStr(answer, []string{"因为", "所以", "首先", "然后", "最后", "背景"}) {
                score += 10 // 结构痕迹
        }
        if n > 400 {
                score += 5
        }
        if score > 95 {
                score = 95
        }
        verdict := "骨架有了，缺血肉：把动作换成结果，把形容词换成数字。"
        if score >= 75 {
                verdict = "结构完整、有量化痕迹——照这个密度准备整场面试。"
        } else if score >= 60 {
                verdict = "方向对，深度差一口气：追问自己「然后呢？数字呢？」"
        }
        tips := []string{
                "每条经历检查：有没有数字？数字的口径能讲清吗？",
                "STAR 结构里最值钱的是 R（结果）——你的 R 占比太低。",
                "面试官会追问细节：把每条里的关键词各准备一个 5 分钟故事。",
        }
        dims := []map[string]any{
                {"dim": "内容深度", "score": clamp(score - 5), "comment": "具体事实的密度"},
                {"dim": "结构", "score": clamp(score), "comment": "叙事是否完整（背景-行动-结果）"},
                {"dim": "证据", "score": clamp(score - 10), "comment": "量化与口径"},
        }
        evidence := []string{"规则讲评（确定性启发式，非模型）：关键词命中=量化/结构痕迹；逐句证据引用需绑定模型后的讲评节点"}
        return map[string]any{"score": clamp(score), "verdict": verdict, "tips": tips, "dims": dims, "evidence": evidence}
}

func clamp(v float64) float64 { return float64(int(v)) }

func containsAnyStr(s string, subs []string) bool {
        for _, sub := range subs {
                if len(s) >= len(sub) && (s == sub || indexOf(s, sub) >= 0) {
                        return true
                }
        }
        return false
}

func indexOf(s, sub string) int {
        for i := 0; i+len(sub) <= len(s); i++ {
                if s[i:i+len(sub)] == sub {
                        return i
                }
        }
        return -1
}

/* ---------- 工具 ---------- */

func today() string { return time.Now().Format("2006-01-02") }
func prevDay(d string) string {
        t, _ := time.Parse("2006-01-02", d)
        return t.AddDate(0, 0, -1).Format("2006-01-02")
}

func newID(prefix string) (string, error) {
        b := make([]byte, 12)
        if _, err := rand.Read(b); err != nil {
                return "", err
        }
        return prefix + "_" + hex.EncodeToString(b), nil
}
