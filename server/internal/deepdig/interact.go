// interact.go — v3.10.0 PRD v1.4：交互确认层（FR2）+ 事实库快照 + Round 2 生成（FR3/FR4）。
//
// 动线（P3 唯一提交流水线，与「跳过，直接生成」共用同一代码路径）：
//
//	① 增量提交全部未同步操作（SubmitInteract，每条操作即增量提交的持久层）
//	② 冻结事实库快照（FreezeSnapshot：版本+1；未处理 safe 按 default_action 计入）
//	③ 异步发起 Round 2（StartOnePlus1：同一 dig 幂等——进行中任务直接复用）
//	④ 客户端立即轮询 OnePlus1Status（等待由 1+1 简历页接管）
//	⑤ 任一步失败：停留 + 错误，不产生半完成快照
//
// 生成纪律：R7 出稿计分对账（每条已采纳建议必须织入简历 1 正文）+ M2 硬保证
// （M2 ≥ 简历 1 最终分；不满足自动重生成一次，仍不满足取持平+防守卡标注）。
package deepdig

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/roundtable"
	"pivotpath/server/internal/score"
)

/* ---------- R12 校验 ---------- */

// validateScoreCards 双基准分评分依据卡三重校验（维度和=总分 / quote 逐字 / 维度齐全）
func (s *Service) validateScoreCards(f1 *Fire1, resume string) error {
	if f1.ScoreCards.Resume == nil || f1.ScoreCards.Ability == nil {
		return fmt.Errorf("score_cards 缺失：简历分与能力分都必须携带评分依据卡（R12 裸分数不得入账）")
	}
	if err := score.ValidateScoreCard(f1.ScoreCards.Resume, resume, score.ResumeDimNames); err != nil {
		return fmt.Errorf("简历分依据卡：%w", err)
	}
	if err := score.ValidateScoreCard(f1.ScoreCards.Ability, resume, score.AbilityDimNames); err != nil {
		return fmt.Errorf("能力分依据卡：%w", err)
	}
	if f1.Scores.Resume > 0 && score.ScoreCardTotal(f1.ScoreCards.Resume) != f1.Scores.Resume {
		return fmt.Errorf("scores.resume(%.0f) 与依据卡 total 不一致", f1.Scores.Resume)
	}
	if f1.Scores.Ability > 0 && score.ScoreCardTotal(f1.ScoreCards.Ability) != f1.Scores.Ability {
		return fmt.Errorf("scores.ability(%.0f) 与依据卡 total 不一致", f1.Scores.Ability)
	}
	return nil
}

/* ---------- Fire1 产物落库（体检卡 + 主张池） ---------- */

// persistSegments 体检卡落库：quote 逐字硬闸（原文找不到即丢弃该条——宁缺毋假）；
// safe/gap 分数与默认动作规范化。
// v3.10.2：gap 呈现保证已前移到 run() 的硬缺口对账（reconcileHardGaps + 确定性合成，
// 见 hardgap.go）——此处只负责落库，不再做 gapN==0 补写（那会把「呈现全部硬缺口」
// 的产品保证缩水成「只补前 3 条」且依赖模型自写的 benchmark 态）。
func (s *Service) persistSegments(tx *sql.Tx, accountID, digID string, f1 Fire1, resume, now string) {
	for i, sg := range f1.Segments {
		if sg.Quote != "" && !strings.Contains(resume, sg.Quote) {
			continue // 硬闸：逐字校验不过丢弃
		}
		class := sg.SuggestionClass
		if class != score.ClassSafe && class != score.ClassGap {
			class = score.ClassSafe
		}
		def := sg.DefaultAction
		if class == score.ClassGap {
			def = "none"
		} else if def != "adopted" {
			def = "adopted"
		}
		issues, _ := json.Marshal(sg.Issues)
		id, _ := newID("isg")
		if _, err := tx.Exec(`INSERT INTO interact_segments(id,account_id,dig_id,seq,quote,verdict,issues_json,suggestion,question,suggestion_class,default_action,status,edited_text,created_at,updated_at)
                        VALUES(?,?,?,?,?,?,?,?,?,?,?, 'pending', '', ?, ?)`,
			id, accountID, digID, i+1, sg.Quote, sg.Verdict, string(issues), sg.Suggestion, sg.Question, class, def, now, now); err != nil {
			log.Printf("[deepdig] 体检卡落库失败 dig=%s seq=%d: %v", digID, i+1, err)
			continue
		}
	}
}

// persistClaims 主张池落库：每条体检卡（quote 非空）= 一个可验证主张；
// dimension 归属 = 能力五维轮转（最弱两维优先加权），供面试抽样（FR8.3）。
func (s *Service) persistClaims(tx *sql.Tx, accountID, digID string, f1 Fire1, weakDims []string, now string) {
	dims := score.AbilityDimNames
	if len(weakDims) > 0 {
		// 弱维优先：把最弱两维排前（兜底抽样优先打弱维主张）
		ordered := append([]string{}, weakDims...)
		for _, d := range dims {
			isWeak := false
			for _, w := range weakDims {
				if d == w {
					isWeak = true
					break
				}
			}
			if !isWeak {
				ordered = append(ordered, d)
			}
		}
		dims = ordered
	}
	i := 0
	for _, sg := range f1.Segments {
		if sg.Quote == "" {
			continue
		}
		claimText := sg.Quote
		if r := []rune(claimText); len(r) > 40 {
			claimText = string(r[:40])
		}
		id, _ := newID("clm")
		if _, err := tx.Exec(`INSERT INTO claims(id,account_id,dig_id,text,dimension,status,created_at) VALUES(?,?,?,?,?,'untested',?)`,
			id, accountID, digID, claimText, dims[i%len(dims)], now); err != nil {
			continue
		}
		// 反向挂到体检卡（面试答完按主张回写状态）
		if _, err := tx.Exec(`UPDATE interact_segments SET claim_id=? WHERE dig_id=? AND seq=?`, id, digID, i+1); err == nil {
		}
		i++
	}
}

/* ---------- 交互确认层（FR2：增量提交，服务端权威） ---------- */

// InteractUpdate 单条增量操作
type InteractUpdate struct {
	ID         string `json:"id"`
	Status     string `json:"status"` // 旧素材卡: adopted | edited | rejected | pending；v4.0 意见卡(op_前缀): accepted | edited | rejected | deferred | converted
	EditedText string `json:"edited_text,omitempty"`
	Reason     string `json:"reason,omitempty"` // v4.0 意见卡：rejected/converted 必填（说不通/其实没那么稳的申辩理由）
}

// SubmitInteract 增量提交：逐条校验归属与状态机（pending → adopted/edited/rejected；
// 已处理可撤销回 pending）。返回最新 score_state（服务端权威对账口径）。
// v4.0（§5.6.3 定案）：id 前缀路由两套契约——isg_ 前缀走旧素材卡（R8 简历总分账本，
// 上限 20，不动）；op_ 前缀走圆桌意见卡（五 status + reason；weight 服务端赋值，
// 只进维度展示账本 B_dim，不影响简历总分——两账本独立，附录 D2）。
func (s *Service) SubmitInteract(accountID string, updates []InteractUpdate) (map[string]any, error) {
	if len(updates) == 0 {
		return nil, derr("BAD_REQUEST", "没有可提交的操作")
	}
	digID, err0 := s.latestDigID(accountID)
	if err0 != nil {
		return nil, err0
	}
	now := time.Now().UTC().Format(time.RFC3339)
	// v9.15.3 修复：op_ 意见卡走 SubmitOpinion 自己的写事务（独立连接）。
	// 此前在外层 tx 内调用——外层若是 BEGIN IMMEDIATE（v9.15.3 起的 txlock），
	// 写锁被外层持有，SubmitOpinion 等锁 5s 后失败，编辑永不落库（织入重评退化成零编辑）。
	// 改为「op_ 直接提交；仅非 op_ 的体检卡增量才开外层事务」。
	var tx *sql.Tx
	defer func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}()
	hasOp := false
	for _, u := range updates {
		// v4.0：op_ 前缀 → 圆桌意见卡（独立状态机，非事务批次——逐条独立提交）
		if strings.HasPrefix(u.ID, "op_") || strings.HasPrefix(u.ID, "dop_") {
			op := roundtable.OpUpdate{ID: u.ID, Status: u.Status, EditedText: u.EditedText, Reason: u.Reason}
			if err := s.Roundtable.SubmitOpinion(accountID, digID, op); err != nil {
				return nil, normalizeRTErr(err)
			}
			hasOp = true
			continue
		}
		if tx == nil {
			t, terr := s.DB.Begin()
			if terr != nil {
				return nil, derr("INTERNAL", terr.Error())
			}
			tx = t
		}
		if u.Status != score.StatusAdopted && u.Status != score.StatusEdited && u.Status != score.StatusRejected && u.Status != score.StatusPending {
			return nil, derr("BAD_REQUEST", "非法状态："+u.Status)
		}
		// 归属与类别校验：gap 类不提供任何操作（R-B——「全部采纳」不得作用于此类）
		var class string
		if qerr := tx.QueryRow(`SELECT suggestion_class FROM interact_segments WHERE id=? AND account_id=? AND dig_id=?`, u.ID, accountID, digID).Scan(&class); qerr != nil {
			return nil, derr("NOT_FOUND", "体检卡不存在："+u.ID)
		}
		if class == score.ClassGap && u.Status != score.StatusPending {
			return nil, derr("BAD_REQUEST", "gap 类不提供操作（真缺不代写——R-B 红线）")
		}
		if u.Status == score.StatusEdited && strings.TrimSpace(u.EditedText) == "" {
			return nil, derr("BAD_REQUEST", "编辑落地不能为空")
		}
		if _, uerr := tx.Exec(`UPDATE interact_segments SET status=?, edited_text=?, updated_at=? WHERE id=? AND account_id=?`,
			u.Status, u.EditedText, now, u.ID, accountID); uerr != nil {
			return nil, derr("INTERNAL", uerr.Error())
		}
	}
	if tx != nil {
		if cerr := tx.Commit(); cerr != nil {
			return nil, derr("INTERNAL", cerr.Error())
		}
		tx = nil
	}
	state, serr := s.interactState(accountID, digID)
	if serr != nil {
		return nil, serr
	}
	// v4.0：意见卡提交 → 附维度展示账本（雷达上升对账口径；两账本同包返回）。
	// §10.4 红线：free 层只回 D1-D3（D4-D8 数值是付费交付物——组装层裁剪，与 minutes 同款）。
	if hasOp {
		if ledgers, lerr := s.Roundtable.DimensionState(digID); lerr == nil {
			if tier := s.roundtableTier(accountID); tier == "free" {
				free := make([]roundtable.DimensionLedger, 0, 3)
				for _, l := range ledgers {
					if l.Free {
						free = append(free, l)
					}
				}
				state["roundtable"] = free
			} else {
				state["roundtable"] = ledgers
			}
		}
	}
	return state, nil
}

// roundtableTier v4.0：interact 回包裁剪用的 tier 判定（commerce 视图；无权益=free）
func (s *Service) roundtableTier(accountID string) string {
	// 与 httpapi s.tier() 同源；deepdig 不 import httpapi/commerce（避免环）——
	// 通过 Roundtable 服务委托（其持有同 DB，直接查 entitlements 视图等价口径）
	return s.Roundtable.TierOf(accountID)
}

// normalizeRTErr roundtable 错误 → deepdig 错误码语义（httpapi writeDigErr 同通道）
func normalizeRTErr(err error) error {
	msg := err.Error()
	const p = "roundtable "
	if strings.HasPrefix(msg, p) {
		rest := msg[len(p):]
		if i := strings.Index(rest, ":"); i > 0 {
			return derr(rest[:i], strings.TrimSpace(rest[i+1:]))
		}
	}
	return derr("INTERNAL", msg)
}

// interactState 交互确认层状态（score 包同公式：客户端预览对账口径）
func (s *Service) interactState(accountID, digID string) (map[string]any, error) {
	rows, qerr := s.DB.Query(`SELECT suggestion_class, status FROM interact_segments WHERE dig_id=? AND account_id=? ORDER BY seq`, digID, accountID)
	if qerr != nil {
		return nil, derr("INTERNAL", qerr.Error())
	}
	defer rows.Close()
	var segs []score.SegmentState
	processed, total := 0, 0
	for rows.Next() {
		var st score.SegmentState
		_ = rows.Scan(&st.Class, &st.Status)
		segs = append(segs, st)
		total++
		if st.Status != score.StatusPending {
			processed++
		}
	}
	s0 := s.latestS0(accountID, digID)
	bonus, ledger := score.ResumeBonus(segs)
	// v3.13.0 FR-A 出分口（体检页实时投影）：n = 5 + 当前已处理段数（每条确认是一单元证据）；
	// projected_display 与 1+1 出稿口径同源（出稿时同一公式、同一快照状态）。
	sm := s.Cfg.ScoreSmoothing()
	nProj := 5 + processed
	s0d := score.Smooth(s0, 5, sm)
	projd := score.Smooth(score.ResumeFinal(s0, bonus), nProj, sm)
	state := map[string]any{
		"s0":                      s0,
		"confirmed_bonus":         bonus,
		"projected":               score.ResumeFinal(s0, bonus),
		"processed":               processed,
		"total":                   total,
		"s0_display":              score.Round1(s0d),
		"projected_display":       score.Round1(projd),
		"confirmed_bonus_display": score.Round1(projd - s0d),
	}
	if ledger != nil {
		state["ledger"] = ledger
	}
	return state, nil
}

// latestS0 取该 dig 的简历分基准（score_cards.resume.total；旧报告回退 fire1 scores.resume）
func (s *Service) latestS0(accountID, digID string) float64 {
	var fire1Raw string
	if qerr := s.DB.QueryRow(`SELECT fire1_json FROM deep_digs WHERE id=? AND account_id=?`, digID, accountID).Scan(&fire1Raw); qerr != nil {
		return 0
	}
	var f1 Fire1
	if json.Unmarshal([]byte(fire1Raw), &f1) != nil {
		return 0
	}
	if f1.ScoreCards.Resume != nil {
		return f1.ScoreCards.Resume.Total
	}
	return f1.Scores.Resume
}

// latestA0 取该账号最新能力分基准（A0——官方能力分的简历一票）
func (s *Service) latestA0(accountID string) float64 {
	var fire1Raw string
	if qerr := s.DB.QueryRow(`SELECT fire1_json FROM deep_digs WHERE account_id=? AND state='reported' ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).Scan(&fire1Raw); qerr != nil {
		return 0
	}
	var f1 Fire1
	if json.Unmarshal([]byte(fire1Raw), &f1) != nil {
		return 0
	}
	if f1.ScoreCards.Ability != nil {
		return f1.ScoreCards.Ability.Total
	}
	return f1.Scores.Ability
}

func (s *Service) latestDigID(accountID string) (string, error) {
	var digID, state string
	qerr := s.DB.QueryRow(`SELECT id, state FROM deep_digs WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).Scan(&digID, &state)
	if qerr == sql.ErrNoRows {
		return "", derr("NOT_FOUND", "还没有深挖记录")
	}
	if qerr != nil {
		return "", derr("INTERNAL", qerr.Error())
	}
	if state != "reported" {
		return "", derr("BAD_REQUEST", "深挖尚未完成")
	}
	return digID, nil
}

/* ---------- 事实库快照（FR2/FR3：所有简历生成的唯一事实来源） ---------- */

// Snapshot 事实库快照结构（冻结的"素材+确认记录"）
type Snapshot struct {
	DigID    string        `json:"dig_id"`
	Version  int           `json:"version"`
	Resume   string        `json:"resume"`
	Segments []SegmentSnap `json:"segments"`
	S0       float64       `json:"s0"`
	A0       float64       `json:"a0"`
	Intent   string        `json:"intent,omitempty"`
	// 确认后的最终文本素材（采纳/编辑的补写并入——Round 2 的输入以"原文+确认补写"双轨呈现）
	Confirmed []ConfirmedLine `json:"confirmed"`
}

// SegmentSnap 快照内的体检卡
type SegmentSnap struct {
	ID         string   `json:"id"`
	Seq        int      `json:"seq"`
	Quote      string   `json:"quote"`
	Verdict    string   `json:"verdict"`
	Issues     []string `json:"issues"`
	Suggestion string   `json:"suggestion"`
	Question   string   `json:"question"`
	Class      string   `json:"suggestion_class"`
	Status     string   `json:"status"`
	EditedText string   `json:"edited_text,omitempty"`
	FinalText  string   `json:"final_text"` // 该段的最终文本（status 决定取 suggestion/edited/原文）
}

// ConfirmedLine 确认补写行（R7 对账依据：这些必须织入简历 1 正文）
type ConfirmedLine struct {
	SegmentID string `json:"segment_id"`
	Text      string `json:"text"` // 采纳=建议表述；编辑=编辑文本
}

// FreezeSnapshot 冻结快照：未处理 safe 按 default_action（adopted）一次性计入（PRD FR2 跳过路径）；
// 每次提交版本 +1；快照是所有简历生成的唯一事实来源。
func (s *Service) FreezeSnapshot(accountID, digID string) (string, int, error) {
	// 未处理 safe → adopted（跳过语义；一次性计入）
	now := time.Now().UTC().Format(time.RFC3339)
	if _, uerr := s.DB.Exec(`UPDATE interact_segments SET status='adopted', updated_at=?
                WHERE dig_id=? AND account_id=? AND suggestion_class='safe' AND status='pending'`, now, digID, accountID); uerr != nil {
		return "", 0, derr("INTERNAL", uerr.Error())
	}

	var version int
	if qerr := s.DB.QueryRow(`SELECT snapshot_version FROM deep_digs WHERE id=?`, digID).Scan(&version); qerr != nil {
		return "", 0, derr("INTERNAL", qerr.Error())
	}
	version++

	var resumeText, intent string
	if qerr := s.DB.QueryRow(`SELECT resume_text, COALESCE(intent,'') FROM deep_digs WHERE id=?`, digID).Scan(&resumeText, &intent); qerr != nil {
		return "", 0, derr("INTERNAL", qerr.Error())
	}

	rows, qerr := s.DB.Query(`SELECT id, seq, quote, verdict, issues_json, suggestion, question, suggestion_class, status, COALESCE(edited_text,'')
                FROM interact_segments WHERE dig_id=? AND account_id=? ORDER BY seq`, digID, accountID)
	if qerr != nil {
		return "", 0, derr("INTERNAL", qerr.Error())
	}
	defer rows.Close()

	snap := Snapshot{DigID: digID, Version: version, Resume: resumeText, Intent: intent, S0: s.latestS0(accountID, digID), A0: s.latestA0(accountID)}
	for rows.Next() {
		var sg SegmentSnap
		var issuesRaw string
		_ = rows.Scan(&sg.ID, &sg.Seq, &sg.Quote, &sg.Verdict, &issuesRaw, &sg.Suggestion, &sg.Question, &sg.Class, &sg.Status, &sg.EditedText)
		_ = json.Unmarshal([]byte(issuesRaw), &sg.Issues)
		sg.FinalText = finalTextOf(sg)
		snap.Segments = append(snap.Segments, sg)
		if sg.Class == score.ClassSafe && (sg.Status == score.StatusAdopted || sg.Status == score.StatusEdited) {
			text := sg.Suggestion
			if sg.Status == score.StatusEdited && sg.EditedText != "" {
				text = sg.EditedText
			}
			snap.Confirmed = append(snap.Confirmed, ConfirmedLine{SegmentID: sg.ID, Text: text})
		}
	}
	snapJSON, _ := json.Marshal(snap)
	sid, _ := newID("fs")
	tx, terr := s.DB.Begin()
	if terr != nil {
		return "", 0, derr("INTERNAL", terr.Error())
	}
	defer tx.Rollback()
	if _, ierr := tx.Exec(`INSERT INTO fact_snapshots(id,account_id,dig_id,version,snapshot_json,created_at) VALUES(?,?,?,?,?,?)`,
		sid, accountID, digID, version, string(snapJSON), now); ierr != nil {
		return "", 0, derr("INTERNAL", ierr.Error())
	}
	if _, uerr := tx.Exec(`UPDATE deep_digs SET snapshot_version=?, updated_at=? WHERE id=?`, version, now, digID); uerr != nil {
		return "", 0, derr("INTERNAL", uerr.Error())
	}
	if cerr := tx.Commit(); cerr != nil {
		return "", 0, derr("INTERNAL", cerr.Error())
	}
	return sid, version, nil
}

// finalTextOf 该段最终文本：edited=编辑文本；adopted=建议表述；rejected/pending=原文 quote
func finalTextOf(sg SegmentSnap) string {
	switch sg.Status {
	case score.StatusEdited:
		if sg.EditedText != "" {
			return sg.EditedText
		}
		return sg.Suggestion
	case score.StatusAdopted:
		return sg.Suggestion
	default:
		return sg.Quote
	}
}

/* ---------- Round 2：1+1 生成（FR3，幂等） ---------- */

// OnePlus1Result S27 产物（付费墙投影前全量存档）
type OnePlus1Result struct {
	Resume1    ResumeDocOut `json:"resume_1"`
	Resume2    ResumeDocOut `json:"resume_2"`
	Coverage1  CoverOut     `json:"coverage_1"`
	Coverage2  CoverOut     `json:"coverage_2"`
	Structure2 struct {
		Checks []bool   `json:"checks"`
		Notes  []string `json:"notes"`
	} `json:"structure_2"`
	Focus2 struct {
		RelatedRatio float64 `json:"related_ratio"`
		RemovedNote  string  `json:"removed_note"`
	} `json:"focus_2"`
	DefenseCard []DefenseItem `json:"defense_card"`
	// 赋分模块回填（服务端计算，非模型输出）
	MatchFactors *score.MatchFactors `json:"match_factors,omitempty"`
	M2           int                 `json:"m2,omitempty"`
	M2Enforced   bool                `json:"m2_enforced,omitempty"`
	// R7 出稿对账差异（预计≠实得逐条列明）
	R7Misses       []R7Miss `json:"r7_misses,omitempty"`
	Resume1Final   float64  `json:"resume_1_final"`
	ConfirmedBonus float64  `json:"confirmed_bonus"`
	// v3.13.0 FR-A：展示口径元数据（随 raw 落库不动；出分口据此平滑——
	// s0_raw=本次快照基准；n_final=5+冻结时已处理段数，老结果（v3.12.0 及更早）无此字段=0，
	// 出分口检测到 0 时不下发 _display 字段（客户端回退 raw，不带病平滑））
	S0Raw  float64 `json:"s0_raw,omitempty"`
	NFinal int     `json:"n_final,omitempty"`
	// v3.14.0 FR-B：程序级行级 diff（生成时算好存档；旧产物无此字段=nil——客户端隐藏对照开关）
	Diff1 *DiffResult `json:"diff_1,omitempty"`
	Diff2 *DiffResult `json:"diff_2,omitempty"`
}

// ResumeDocOut 单份简历（sections + 定位摘要 + change_log）
type ResumeDocOut struct {
	Sections []struct {
		Title string   `json:"title"`
		Items []string `json:"items"`
	} `json:"sections"`
	FullText    string          `json:"full_text"`
	Positioning string          `json:"positioning"`
	ChangeLog   []ChangeLogItem `json:"change_log"`
	// v3.14.0 FR-B B2：resume_2 重构思路总述（3-5 句四要素；S27 v2 产出，旧产物无此字段=nil）
	RebuildThesis string `json:"rebuild_thesis,omitempty"`
}

type ChangeLogItem struct {
	SegmentID string `json:"segment_id"`
	Before    string `json:"before"`
	After     string `json:"after"`
	Reason    string `json:"reason"`
}

type CoverOut struct {
	WovenKeywords []string `json:"woven_keywords"`
	Missing       []struct {
		Keyword string `json:"keyword"`
		Note    string `json:"note"`
	} `json:"missing"`
}

type DefenseItem struct {
	Claim          string `json:"claim"`
	Question       string `json:"question"`
	AnswerSkeleton string `json:"answer_skeleton"`
	Risk           string `json:"risk"`
}

// R7Miss 出稿对账缺失（漏织入的确认条目：预计分与实得分不允许悄悄不一致）
type R7Miss struct {
	SegmentID string  `json:"segment_id"`
	Text      string  `json:"text"`
	Points    float64 `json:"points"`
}

// StartOnePlus1 P3 主按钮唯一提交流水线（幂等：同一 dig 进行中任务直接复用）。
// 步骤：冻结快照 → 建任务（pending→running）→ 后台 goroutine 跑 S27 → done/failed。
func (s *Service) StartOnePlus1(accountID string) (map[string]any, error) {
	digID, err0 := s.latestDigID(accountID)
	if err0 != nil {
		return nil, err0
	}
	// 幂等：进行中（pending/running）任务直接复用——不重复发起、不重复扣额度
	var jobID, state string
	qerr := s.DB.QueryRow(`SELECT id, state FROM resume_jobs WHERE account_id=? AND dig_id=? AND kind='oneplus1' AND state IN ('pending','running') ORDER BY created_at DESC LIMIT 1`,
		accountID, digID).Scan(&jobID, &state)
	if qerr == nil {
		var snapID string
		_ = s.DB.QueryRow(`SELECT snapshot_id FROM resume_jobs WHERE id=?`, jobID).Scan(&snapID)
		return map[string]any{"job_id": jobID, "snapshot_id": snapID, "state": state}, nil
	}

	snapID, version, ferr := s.FreezeSnapshot(accountID, digID)
	if ferr != nil {
		return nil, ferr
	}
	now := time.Now().UTC().Format(time.RFC3339)
	jobID, _ = newID("rj")
	if _, ierr := s.DB.Exec(`INSERT INTO resume_jobs(id,account_id,dig_id,snapshot_id,kind,state,created_at,updated_at)
                VALUES(?,?,?,?,?, 'running', ?, ?)`, jobID, accountID, digID, snapID, "oneplus1", now, now); ierr != nil {
		return nil, derr("INTERNAL", ierr.Error())
	}
	go s.runOnePlus1(accountID, digID, jobID, snapID, version)
	return map[string]any{"job_id": jobID, "snapshot_id": snapID, "state": "running", "snapshot_version": version}, nil
}

// runOnePlus1 Round 2 执行：S27 生成 → R7 对账 → M2 硬保证 → 落库
func (s *Service) runOnePlus1(accountID, digID, jobID, snapID string, version int) {
	ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "deepdig", ID: digID})
	fail := func(msg string) {
		_, _ = s.DB.Exec(`UPDATE resume_jobs SET state='failed', error=?, updated_at=? WHERE id=?`,
			msg, time.Now().UTC().Format(time.RFC3339), jobID)
	}

	var snapRaw string
	if qerr := s.DB.QueryRow(`SELECT snapshot_json FROM fact_snapshots WHERE id=?`, snapID).Scan(&snapRaw); qerr != nil {
		fail("快照读取失败：" + qerr.Error())
		return
	}
	var snap Snapshot
	if jerr := json.Unmarshal([]byte(snapRaw), &snap); jerr != nil {
		fail("快照解析失败：" + jerr.Error())
		return
	}
	// 方向：意向优先，否则方向卡第一张（转向方向决定权=用户——AI 不代选）
	direction := snap.Intent
	if direction == "" {
		_ = s.DB.QueryRow(`SELECT title FROM direction_cards WHERE account_id=? AND deep_dig_id=? ORDER BY rank LIMIT 1`, accountID, digID).Scan(&direction)
	}

	factsText := buildFactsText(snap)
	var out OnePlus1Result
	if cerr := s.LLM.CompleteJSON(ctx, accountID, "S27", map[string]string{
		"facts": factsText, "benchmark": "", "direction": direction,
	}, &out); cerr != nil {
		fail("S27 生成失败：" + cerr.Error())
		return
	}

	// R7 出稿计分对账：每条已采纳/编辑建议必须织入简历 1 正文（change_log 可查）
	r7misses, bonus := s.reconcileR7(&out, snap)
	out.R7Misses = r7misses
	out.ConfirmedBonus = bonus
	out.Resume1Final = score.ResumeFinal(snap.S0, bonus)

	// M2 三因子（赋分模块纯代码计算，非模型输出）+ 硬保证（重生成一次 → 仍不满足取持平+标注）
	factors := computeMatchFactors(&out)
	m2 := score.MatchTotal(factors)
	if m2 < int(out.Resume1Final) {
		// 自动重生成一次
		var out2 OnePlus1Result
		if cerr2 := s.LLM.RegenerateJSON(ctx, accountID, "S27", map[string]string{
			"facts": factsText, "benchmark": "", "direction": direction,
		}, &out, fmt.Sprintf("转向匹配分 %d 低于简历 1 最终分 %.0f（M2≥简历1 是产品硬规则）：请提升覆盖率/聚焦度/结构对齐（只许更充分地织入已有证据，不许新增事实）", m2, out.Resume1Final), &out2); cerr2 == nil {
			out = out2
			r7m, b2 := s.reconcileR7(&out, snap)
			out.R7Misses = r7m
			out.ConfirmedBonus = b2
			out.Resume1Final = score.ResumeFinal(snap.S0, b2)
			factors = computeMatchFactors(&out)
			m2 = score.MatchTotal(factors)
		}
		if m2 < int(out.Resume1Final) {
			m2f, enforced := score.EnforceM2(m2, int(out.Resume1Final))
			m2, out.M2Enforced = m2f, enforced
			// 防守卡标注「该方向素材厚度不足」
			out.DefenseCard = append(out.DefenseCard, DefenseItem{
				Claim: "（转向定制版整体）", Question: "为什么这份定制版没有更高？",
				AnswerSkeleton: "该方向素材厚度不足：可织入的相关证据有限，定制版按「只高不低」硬规则与现方向版持平——补齐方向基准差距后再生成可提升。", Risk: "yellow",
			})
		}
	}
	out.MatchFactors = &factors
	out.M2 = m2

	// v3.11.0 PRD v1.5 FR-D 不变式①：resume_1_final ≥ scores.resume（任何展示位）。
	// 账本构造上已满足（ResumeFinal = min(s0+实织入bonus, 100) ≥ s0，R7 只按实得计）；
	// 此处为防御性钳制 + QA 断言点——任何未来改动破坏此不变式时这里兜住（账本只加不减是产品硬承诺）。
	if out.Resume1Final < snap.S0 {
		out.Resume1Final = snap.S0
	}

	// v3.13.0 FR-A：展示口径元数据（raw 侧落库；n_final=5+冻结时已处理段数——
	// 每条确认（含拒绝）是一单元证据；拒绝也是决策证据，A4「已处理体检段数」取全量非 pending）
	out.S0Raw = snap.S0
	processedAtFreeze := 0
	for _, sg := range snap.Segments {
		if sg.Status != score.StatusPending {
			processedAtFreeze++
		}
	}
	out.NFinal = 5 + processedAtFreeze

	// v3.14.0 FR-B B1：程序级行级 diff（不信 LLM 自报——LCS 由程序完成，理由三级归类；
	// 生成时算好随 result_json 存档，轮询零增量）。confirmed = 快照已确认补写（R7 同源）。
	confirmedTexts := make([]string, 0, len(snap.Confirmed))
	for _, c := range snap.Confirmed {
		if strings.TrimSpace(c.Text) != "" {
			confirmedTexts = append(confirmedTexts, c.Text)
		}
	}
	out.Diff1 = ComputeDiff(snap.Resume, out.Resume1.FullText, confirmedTexts, out.Resume1.ChangeLog, false)
	out.Diff2 = ComputeDiff(snap.Resume, out.Resume2.FullText, confirmedTexts, out.Resume2.ChangeLog, true)

	raw, _ := json.Marshal(out)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, uerr := s.DB.Exec(`UPDATE resume_jobs SET state='done', result_json=?, updated_at=? WHERE id=?`, string(raw), now, jobID); uerr != nil {
		fail("结果落库失败：" + uerr.Error())
		return
	}
	// score_audit：简历分入账（R11 每分可指认）
	_, _ = s.DB.Exec(`INSERT INTO score_audit(account_id,score_kind,delta,after_value,trigger,ref_id,note,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		accountID, "resume", bonus, out.Resume1Final, "generate", jobID, fmt.Sprintf("1+1 出稿对账（快照 v%d）", version), now)

	// v3.11.0 FR-D：版本库 resume_1 / resume_2 行（交付终分回填——重投判定把「贴回优化版再补充」
	// 识别为只增不改，输入页重投提示与版本史同源同 hash）
	parentID := s.originalHistoryID(digID)
	// v3.14.1 FR-D3：scoresSnap 补 ability 键（取当次报告能力分 snap.A0）——用户贴回 1+1 生成版
	// 简历再深挖时，prior exact 分支不再把能力分钳到 0（「导出新简历 → 重投」正主动线上能力分保命）。
	scoresSnap, _ := json.Marshal(map[string]any{"resume": out.Resume1Final, "m2": out.M2, "ability": snap.A0})
	pos := s.digPosition(accountID, digID)
	s.writeHistoryRow(accountID, digID, "resume_1", parentID, out.Resume1.FullText, string(scoresSnap), "", pos)
	s.writeHistoryRow(accountID, digID, "resume_2", parentID, out.Resume2.FullText, string(scoresSnap), "", pos)
}

// buildFactsText 快照 → S27 facts 文本（原文 + 逐条体检卡状态 + 确认补写清单）
func buildFactsText(snap Snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## 简历原文\n%s\n\n## 逐块体检与用户确认（共 %d 条）\n", snap.Resume, len(snap.Segments))
	for _, sg := range snap.Segments {
		fmt.Fprintf(&b, "[%s] %s｜类别 %s｜状态 %s\n  问题：%s\n  建议：%s\n  最终文本：%s\n\n",
			sg.ID, sg.Quote, sg.Class, sg.Status, strings.Join(sg.Issues, "；"), sg.Suggestion, sg.FinalText)
	}
	b.WriteString("## 必须织入简历 1 的确认补写（R7 对账清单）\n")
	for _, c := range snap.Confirmed {
		fmt.Fprintf(&b, "- %s：%s\n", c.SegmentID, c.Text)
	}
	return b.String()
}

// reconcileR7 R7 出稿计分对账：已采纳/编辑条目必须在简历 1 正文（full_text 或 change_log.after）
// 中可查。漏织入 → 记 miss（扣回该条分值，交付页逐条标注——预计分与实得分不允许悄悄不一致）。
func (s *Service) reconcileR7(out *OnePlus1Result, snap Snapshot) ([]R7Miss, float64) {
	if len(snap.Confirmed) == 0 {
		return nil, 0
	}
	var misses []R7Miss
	hit := 0
	for _, c := range snap.Confirmed {
		woven := strings.Contains(out.Resume1.FullText, c.Text)
		if !woven {
			for _, cl := range out.Resume1.ChangeLog {
				if cl.SegmentID == c.SegmentID && (strings.Contains(cl.After, c.Text) || c.Text == cl.After) {
					woven = true
					break
				}
			}
		}
		if woven {
			hit++
		} else {
			misses = append(misses, R7Miss{SegmentID: c.SegmentID, Text: c.Text, Points: 2})
		}
	}
	// 账本按实得计（漏织入即扣回）
	safeCount := 0
	for _, sg := range snap.Segments {
		if sg.Class == score.ClassSafe {
			safeCount++
		}
	}
	w := score.SegmentWeight(safeCount)
	bonus := float64(hit) * w
	if bonus > score.BonusCap {
		bonus = score.BonusCap
	}
	return misses, bonus
}

// computeMatchFactors M2 三因子（赋分模块从产物算，非模型输出）
func computeMatchFactors(out *OnePlus1Result) score.MatchFactors {
	// 覆盖率：woven / (woven + missing)
	total := len(out.Coverage2.WovenKeywords)
	missingNotes := map[string]string{}
	for _, m := range out.Coverage2.Missing {
		missingNotes[m.Keyword] = m.Note
		total++
	}
	woven := out.Coverage2.WovenKeywords
	if total == 0 {
		total = 1
	}
	cov := score.CoverageFactor(
		makeKeywords(total),
		makeWoven(len(woven), total),
		missingNotes)
	focus := score.FocusFactor(out.Focus2.RelatedRatio, out.Focus2.RemovedNote)
	structure := score.StructureFactor(out.Structure2.Checks, out.Structure2.Notes)
	return score.MatchFactors{Coverage: cov, Focus: focus, Structure: structure}
}

// makeKeywords/makeWoven：覆盖率因子需要「关键词全集 + 织入子集」；
// 从 S27 产物只能拿到数量与 missing 明细——用占位关键词名构造（Detail 里的逐词指认以 missing 为准）。
func makeKeywords(total int) []string {
	out := make([]string, total)
	for i := range out {
		out[i] = fmt.Sprintf("kw_%d", i+1)
	}
	return out
}

func makeWoven(woven, total int) []string {
	out := make([]string, woven)
	for i := range out {
		out[i] = fmt.Sprintf("kw_%d", i+1)
	}
	_ = total
	return out
}

/* ---------- Round 2 状态（付费墙投影） ---------- */

// OnePlus1Status 轮询：免费=定位摘要+每节首 1 条（其余 locked）；订阅=全量。
func (s *Service) OnePlus1Status(accountID, tier string) (map[string]any, error) {
	digID, err0 := s.latestDigID(accountID)
	if err0 != nil {
		return nil, err0
	}
	// v3.14.0 FR-B B3：kind 扩为 oneplus1+ondemand（按需生成幻影链路根治——原查询只认
	// oneplus1，ondemand 任务永远查不到）；取该 dig 最新一条。同时透出
	// created_at/generated_at/job_kind（版本卡「生成于 X · 快照 vN · N 处改动」数据源）。
	var jobID, state, resultRaw, errText, createdAt, updatedAt, jobKind string
	qerr := s.DB.QueryRow(`SELECT id, state, COALESCE(result_json,''), COALESCE(error,''), created_at, COALESCE(updated_at,''), kind FROM resume_jobs
                        WHERE account_id=? AND dig_id=? AND kind IN ('oneplus1','ondemand') ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID, digID).
		Scan(&jobID, &state, &resultRaw, &errText, &createdAt, &updatedAt, &jobKind)
	if qerr == sql.ErrNoRows {
		return nil, derr("NOT_FOUND", "还没有生成任务（先在深挖结果页点「生成 1+1 可投放简历」")
	}
	if qerr != nil {
		return nil, derr("INTERNAL", qerr.Error())
	}
	out := map[string]any{"job_id": jobID, "state": state, "error": errText,
		"job_kind": jobKind, "created_at": createdAt, "generated_at": updatedAt}
	if state != "done" || resultRaw == "" {
		return out, nil
	}
	var res OnePlus1Result
	if jerr := json.Unmarshal([]byte(resultRaw), &res); jerr != nil {
		out["state"] = "failed"
		out["error"] = "产物解析失败"
		return out, nil
	}
	paid := tier != "free"
	out["snapshot_version"] = s.latestSnapshotVersion(digID)
	out["resume_1"] = projectResumeDoc(res.Resume1, paid)
	out["resume_2"] = projectResumeDoc(res.Resume2, paid)
	out["m2"] = res.M2
	out["m2_enforced"] = res.M2Enforced
	out["resume_1_final"] = res.Resume1Final
	out["confirmed_bonus"] = res.ConfirmedBonus
	// v3.13.0 FR-A 出分口 ②：1+1 分数条展示口径（增量字段；raw 字段不动）。
	// n_final=5+冻结时已处理段数；老结果无 s0_raw/n_final（=0）时不下发 _display（客户端回退 raw）。
	// 不变式②（M2 ≥ 简历1终分）保留在 RAW 层执法（EnforceM2 + 重生成循环，v1.5 既有钳制不动）；
	// 展示层两把尺子各自平滑、互不传染（简历分尺 vs 转向匹配尺——产品口径「永不同图对比」；
	// 顶格场景 M2 raw 被 EnforceM2 拉至 100 时 tab1 显示 90、tab0 显示 95.3，属证据权重差异的诚实展示，
	// 见交付报告偏差 d）。
	if res.S0Raw > 0 && res.NFinal > 0 {
		sm := s.Cfg.ScoreSmoothing()
		s0d := score.Smooth(res.S0Raw, 5, sm)
		find := score.Smooth(res.Resume1Final, res.NFinal, sm)
		out["s0_display"] = score.Round1(s0d)
		out["resume_1_final_display"] = score.Round1(find)
		out["confirmed_bonus_display"] = score.Round1(find - s0d)
		out["m2_display"] = score.Round1(score.Smooth(float64(res.M2), 5, sm))
	}
	if paid {
		out["defense_card"] = res.DefenseCard
		out["coverage_1"] = res.Coverage1
		out["coverage_2"] = res.Coverage2
		out["match_factors"] = res.MatchFactors
		out["r7_misses"] = res.R7Misses
		// v3.14.0 FR-B B3：补发三个「已生成未下发」的存量字段（订阅全量）——
		// structure_2 / focus_2 / resume_2.rebuild_thesis（rebuild_thesis 在 projectResumeDoc 内并入投影）
		out["structure_2"] = res.Structure2
		out["focus_2"] = res.Focus2
		if res.Diff1 != nil {
			out["diff_1"] = res.Diff1
		}
		if res.Diff2 != nil {
			out["diff_2"] = res.Diff2
		}
	} else {
		out["locked"] = true
		out["unlock_note"] = "订阅解锁 1+1 全量（现方向增强版 + 转向定制版 + 三件套）"
		// v3.14.0 FR-B B3：免费层 diff = stats 数字 + 前 3 条改动标题（D4 口径——转化钩子，标题不含全文）
		if res.Diff1 != nil {
			out["diff_1"] = DiffPreview(res.Diff1)
		}
		if res.Diff2 != nil {
			out["diff_2"] = DiffPreview(res.Diff2)
		}
	}
	return out, nil
}

func (s *Service) latestSnapshotVersion(digID string) int {
	var v int
	_ = s.DB.QueryRow(`SELECT snapshot_version FROM deep_digs WHERE id=?`, digID).Scan(&v)
	return v
}

// projectResumeDoc 免费预览：定位摘要 + 每节首 1 条；其余 locked（数据不出服务端）
func projectResumeDoc(doc ResumeDocOut, paid bool) map[string]any {
	sections := make([]map[string]any, 0, len(doc.Sections))
	for _, sec := range doc.Sections {
		items := make([]map[string]any, 0, len(sec.Items))
		for i, it := range sec.Items {
			if !paid && i >= 1 {
				items = append(items, map[string]any{"locked": true})
				continue
			}
			items = append(items, map[string]any{"text": it, "locked": false})
		}
		sections = append(sections, map[string]any{"heading": sec.Title, "items": items})
	}
	out := map[string]any{"sections": sections, "positioning": doc.Positioning}
	if paid {
		out["full_text"] = doc.FullText
		out["change_log"] = doc.ChangeLog
		// v3.14.0 FR-B B3：resume_2.rebuild_thesis（订阅全量；S27 v2 产物才有——旧产物 nil，客户端判空降级）
		if doc.RebuildThesis != "" {
			out["rebuild_thesis"] = doc.RebuildThesis
		}
	} else {
		out["locked"] = true
	}
	return out
}

/* ---------- 按需生成（FR4：付费后，任意方向 / 贴 JD；额度 10 次/日） ---------- */

// OnDemandDailyCap 按需生成日额度（可配置；PRD 默认 10 次/日）
const OnDemandDailyCap = 10

// StartOnDemand 按需生成：引用最新确认版事实库快照（无快照时先冻结）。
// tier 门槛：订阅（free 返回 ENTITLEMENT_MISSING）。
func (s *Service) StartOnDemand(accountID, tier, direction, jdText string) (map[string]any, error) {
	if tier == "free" {
		return nil, derr("ENTITLEMENT_MISSING", "按需生成属于订阅权益（无限次按额度）")
	}
	digID, err0 := s.latestDigID(accountID)
	if err0 != nil {
		return nil, err0
	}
	// 日额度（kind='ondemand' 当日计数）
	today := time.Now().UTC().Format("2006-01-02")
	var used int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM resume_jobs WHERE account_id=? AND kind='ondemand' AND created_at LIKE ?`, accountID, today+"%").Scan(&used)
	if used >= OnDemandDailyCap {
		return nil, derr("QUOTA_EXCEEDED", fmt.Sprintf("按需生成今日已用 %d/%d 次（防滥用额度，明日重置）", used, OnDemandDailyCap))
	}

	// 最新确认版快照（无则冻结当前状态）
	var snapID string
	qerr := s.DB.QueryRow(`SELECT id FROM fact_snapshots WHERE account_id=? AND dig_id=? ORDER BY version DESC LIMIT 1`, accountID, digID).Scan(&snapID)
	if qerr == sql.ErrNoRows {
		var ferr error
		snapID, _, ferr = s.FreezeSnapshot(accountID, digID)
		if ferr != nil {
			return nil, ferr
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	jobID, _ := newID("rj")
	if _, ierr := s.DB.Exec(`INSERT INTO resume_jobs(id,account_id,dig_id,snapshot_id,kind,direction,jd_text,state,created_at,updated_at)
                VALUES(?,?,?,?,?,?,?, 'running', ?, ?)`, jobID, accountID, digID, snapID, "ondemand", direction, jdText, now, now); ierr != nil {
		return nil, derr("INTERNAL", ierr.Error())
	}
	go s.runOnePlus1(accountID, digID, jobID, snapID, 0) // 同一生成能力，参数化触发
	return map[string]any{"job_id": jobID, "state": "running"}, nil
}

/* ---------- 查询辅助（interact 视图 / 曲线 / 主张） ---------- */

// InteractView 深挖报告的 interact 投影（segments + score_state）
func (s *Service) InteractView(accountID, digID string) (map[string]any, error) {
	rows, qerr := s.DB.Query(`SELECT id, seq, quote, verdict, issues_json, suggestion, question, suggestion_class, default_action, status, COALESCE(edited_text,'')
                FROM interact_segments WHERE dig_id=? AND account_id=? ORDER BY seq`, digID, accountID)
	if qerr != nil {
		return nil, derr("INTERNAL", qerr.Error())
	}
	defer rows.Close()
	segs := []map[string]any{}
	var states []score.SegmentState
	for rows.Next() {
		var id, quote, verdict, issuesRaw, suggestion, question, class, def, status, edited string
		var seq int
		_ = rows.Scan(&id, &seq, &quote, &verdict, &issuesRaw, &suggestion, &question, &class, &def, &status, &edited)
		var issues []string
		_ = json.Unmarshal([]byte(issuesRaw), &issues)
		item := map[string]any{
			"id": id, "seq": seq, "quote": quote, "verdict": verdict, "issues": issues,
			"suggestion": suggestion, "question": question, "suggestion_class": class,
			"default_action": def, "status": status,
		}
		if edited != "" {
			item["edited_text"] = edited
		}
		segs = append(segs, item)
		states = append(states, score.SegmentState{Class: class, Status: status})
	}
	bonus, _ := score.ResumeBonus(states)
	processed, total := 0, len(segs)
	for _, st := range states {
		if st.Status != score.StatusPending {
			processed++
		}
	}
	// v3.13.0 FR-A 出分口（interact 投影同源）：n = 5 + 当前已处理段数
	sm := s.Cfg.ScoreSmoothing()
	s0v := s.latestS0(accountID, digID)
	nProj := 5 + processed
	s0d := score.Smooth(s0v, 5, sm)
	projd := score.Smooth(score.ResumeFinal(s0v, bonus), nProj, sm)
	state := map[string]any{
		"s0": s0v, "confirmed_bonus": bonus,
		"projected":               score.ResumeFinal(s0v, bonus),
		"s0_display":              score.Round1(s0d),
		"projected_display":       score.Round1(projd),
		"confirmed_bonus_display": score.Round1(projd - s0d),
	}
	state["processed"] = processed
	state["total"] = total
	return map[string]any{"segments": segs, "score_state": state}, nil
}

// A0View 最新能力分基准（供面试域取 A0——简历一票）
func (s *Service) A0View(accountID string) float64 {
	return s.latestA0(accountID)
}

// ScoreCardsView 深挖报告的 score_cards 投影（旧报告无此字段时返回 nil——客户端判空降级）
func (s *Service) ScoreCardsView(accountID, digID string) map[string]any {
	var fire1Raw string
	if qerr := s.DB.QueryRow(`SELECT fire1_json FROM deep_digs WHERE id=? AND account_id=?`, digID, accountID).Scan(&fire1Raw); qerr != nil {
		return nil
	}
	var f1 Fire1
	if json.Unmarshal([]byte(fire1Raw), &f1) != nil || (f1.ScoreCards.Resume == nil && f1.ScoreCards.Ability == nil) {
		return nil
	}
	out := map[string]any{}
	if f1.ScoreCards.Resume != nil {
		out["resume"] = f1.ScoreCards.Resume
	}
	if f1.ScoreCards.Ability != nil {
		out["ability"] = f1.ScoreCards.Ability
	}
	// benchmark 四态对照（P2 gap 卡与气泡的基准段补充）
	if len(f1.Benchmark) > 0 {
		items := make([]map[string]any, 0, len(f1.Benchmark))
		for _, b := range f1.Benchmark {
			items = append(items, map[string]any{"topic": b.Topic, "state": b.State, "evidence": b.Evidence, "action": b.Action})
		}
		out["benchmark"] = items
	}
	return out
}

// LatestDigIDAnyState v4.0：最新深挖单（任意 state——圆桌直播/纪要在进行中单上工作，
// 终态语义由各视图自带：LiveView 按 ROUNDTABLE_NOT_READY / finished 表达）。
func (s *Service) LatestDigIDAnyState(accountID string) (string, error) {
	var digID string
	qerr := s.DB.QueryRow(`SELECT id FROM deep_digs WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID).Scan(&digID)
	if qerr == sql.ErrNoRows {
		return "", derr("NOT_FOUND", "还没有深挖记录")
	}
	if qerr != nil {
		return "", derr("INTERNAL", qerr.Error())
	}
	return digID, nil
}

// SnapshotFacts v4.0：冻结快照 → 事实文本（S32 方向重评输入；与 S27 facts 同构——
// 冻结语义复用 1+1 动线：未处理 safe 一次性计入、版本 +1）。
func (s *Service) SnapshotFacts(accountID, digID string) (string, error) {
	sid, _, err := s.FreezeSnapshot(accountID, digID)
	if err != nil {
		return "", err
	}
	var snapRaw string
	if qerr := s.DB.QueryRow(`SELECT snapshot_json FROM fact_snapshots WHERE id=?`, sid).Scan(&snapRaw); qerr != nil {
		return "", derr("INTERNAL", qerr.Error())
	}
	var snap Snapshot
	if err := json.Unmarshal([]byte(snapRaw), &snap); err != nil {
		return "", derr("INTERNAL", "快照解析失败")
	}
	return buildFactsText(snap), nil
}
