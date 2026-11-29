// tailor.go — r45e 投递版 1+1（独立槽位 TAILOR_JD_EN / 独立权益 tailor / 独立表 tailor_runs）。
//
// 口径（R45-IMPLEMENTATION-SPEC §5）：
//   - 只读 master（resume_history + rewrite_runs.p2_output_json / variant_runs.p2_output_json）；
//   - 输出存 tailor_runs，不写 resume_history，不覆盖 master；
//   - 只允许删/合并/调序/缩短措辞，禁止新增事实/数字/公司/技能；目标 1 页；
//   - 每次调用扣 1 次 FeatureTailor，失败退款（幂等）；异常/超时置 failed。
package resume

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/resumeexport"
)

// TailorSlot 投递版提示词槽位（server/config/prompts/tailor_jd_en.json）。
const TailorSlot = "TAILOR_JD_EN"

// TailorSlotForLanguage 投递版槽位：中文主简历用 TAILOR_JD_ZH。
func TailorSlotForLanguage(lang string) string {
	if normalizeLangCode(lang) == LangChinese {
		return "TAILOR_JD_ZH"
	}
	return TailorSlot
}

// tailorLanguage 从主简历 JSON 判断语言（不需要新增 DB 列）。
func tailorLanguage(masterJSON string) string {
	if CJKRatio(masterJSON) > 0.05 {
		return LangChinese
	}
	return LangEnglish
}

// TailorRun tailor_runs 一行。
type TailorRun struct {
	ID            string
	AccountID     string
	Line          string
	HistoryID     string
	ReviewID      string
	JD            string
	Company       string
	Position      string
	Status        string
	OutputJSON    string
	DroppedJSON   string
	PageEstimate  int
	TemplateID    string
	Error         string
	PromptVersion string
	Model         string
	CreatedAt     string
	UpdatedAt     string
}

// View API 投影（output = 同结构 resume JSON）。
func (r TailorRun) View() map[string]any {
	var output any
	if strings.TrimSpace(r.OutputJSON) != "" {
		var m map[string]any
		if json.Unmarshal([]byte(r.OutputJSON), &m) == nil {
			output = m
		}
	}
	dropped := []any{}
	if strings.TrimSpace(r.DroppedJSON) != "" {
		_ = json.Unmarshal([]byte(r.DroppedJSON), &dropped)
	}
	return map[string]any{
		"tailor_id":      r.ID,
		"line":           lineOrDefault(r.Line),
		"history_id":     r.HistoryID,
		"review_id":      r.ReviewID,
		"status":         r.Status,
		"output":         output,
		"dropped":        dropped,
		"page_estimate":  r.PageEstimate,
		"template_id":    r.TemplateID,
		"error":          r.Error,
		"prompt_version": r.PromptVersion,
		"model":          r.Model,
		"created_at":     r.CreatedAt,
		"updated_at":     r.UpdatedAt,
	}
}

// StartTailor 创建一次投递版任务：校验 → 扣 1 次 tailor → 落 queued → 异步生成。
func (s *Service) StartTailor(accountID, historyID, reviewID, jd, company, position, templateID string, lines ...string) (string, error) {
	line := "professional"
	if len(lines) > 0 {
		line = strings.ToLower(strings.TrimSpace(lines[0]))
	}
	if line != "professional" && line != "student" {
		return "", &BadInputError{Msg: "line 只支持 professional / student"}
	}
	accountID = strings.TrimSpace(accountID)
	historyID = strings.TrimSpace(historyID)
	jd = strings.TrimSpace(jd)
	if historyID == "" {
		return "", &BadInputError{Msg: "history_id 必填（先用完整版生成主简历）"}
	}
	if len([]rune(jd)) < 20 {
		return "", &BadInputError{Msg: "JD 太短：至少粘贴 20 字的岗位描述"}
	}
	var n int
	if line == "student" {
		_ = s.DB.QueryRow(`SELECT COUNT(*) FROM student_resume_history WHERE id=? AND account_id=?`, historyID, accountID).Scan(&n)
		if n == 0 {
			return "", &BadInputError{Msg: "学生简历版本不存在或不属于当前账号"}
		}
	} else {
		_ = s.DB.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE id=? AND account_id=?`, historyID, accountID).Scan(&n)
		if n == 0 {
			return "", &BadInputError{Msg: "主简历版本不存在或不属于当前账号"}
		}
	}
	if reviewID = strings.TrimSpace(reviewID); reviewID != "" {
		var rn int
		if line == "student" {
			_ = s.DB.QueryRow(`SELECT COUNT(*) FROM student_review_runs WHERE id=? AND account_id=?`, reviewID, accountID).Scan(&rn)
		} else {
			_ = s.DB.QueryRow(`SELECT COUNT(*) FROM review_runs WHERE id=? AND account_id=?`, reviewID, accountID).Scan(&rn)
		}
		if rn == 0 {
			return "", &BadInputError{Msg: "review_id 不存在或不属于当前账号"}
		}
	}
	// 先确认 master 有结构化 resume_json，避免扣了权益才发现无法生成。
	if _, _, err := s.masterResume(accountID, historyID, line); err != nil {
		return "", err
	}
	id := newID("tr_")
	if s.ent() != nil {
		if _, err := s.ent().Consume(accountID, entitlements.FeatureTailor, id); err != nil {
			return "", err
		}
	}
	now := nowISO()
	_, err := s.DB.Exec(`INSERT INTO tailor_runs
		(id,account_id,line,history_id,review_id,jd,company,position,status,template_id,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,'queued',?,?,?)`,
		id, accountID, line, historyID, reviewID, jd, strings.TrimSpace(company), strings.TrimSpace(position),
		resumeexport.NormalizeTemplateID(templateID), now, now)
	if err != nil {
		s.ent().Refund(accountID, entitlements.FeatureTailor, id)
		return "", err
	}
	go s.RunTailor(context.Background(), id)
	return id, nil
}

// RunTailor 执行一次投递版生成（异步由 StartTailor 触发；测试可直接调用）。
func (s *Service) RunTailor(ctx context.Context, id string) {
	var r TailorRun
	err := s.DB.QueryRow(`SELECT id,account_id,COALESCE(line,'professional'),history_id,review_id,jd,company,position,status,
		COALESCE(output_json,''),COALESCE(dropped_json,'[]'),COALESCE(page_estimate,0),COALESCE(template_id,''),created_at
		FROM tailor_runs WHERE id=?`, id).
		Scan(&r.ID, &r.AccountID, &r.Line, &r.HistoryID, &r.ReviewID, &r.JD, &r.Company, &r.Position, &r.Status,
			&r.OutputJSON, &r.DroppedJSON, &r.PageEstimate, &r.TemplateID, &r.CreatedAt)
	if err != nil {
		return
	}
	fail := func(msg string) {
		_, _ = s.DB.Exec(`UPDATE tailor_runs SET status='failed', error=?, updated_at=? WHERE id=?`, msg, nowISO(), id)
		if strings.TrimSpace(r.AccountID) != "" {
			s.ent().Refund(r.AccountID, entitlements.FeatureTailor, id)
		}
	}
	_, _ = s.DB.Exec(`UPDATE tailor_runs SET status='running', updated_at=? WHERE id=?`, nowISO(), id)
	master, masterJSON, err := s.masterResume(r.AccountID, r.HistoryID, r.Line)
	if err != nil {
		fail("主简历结构化数据不可用：" + err.Error())
		return
	}
	slot := TailorSlotForLanguage(tailorLanguage(masterJSON))
	if s.Cfg == nil || s.Cfg.Slot(slot) == nil {
		fail(slot + " 未配置（后台 Prompt 页缺失该槽位）")
		return
	}
	sl := s.Cfg.Slot(slot)
	// 例外（审计结论，保留）：投递版是「1 页压缩」的小产物（max_tokens 16k、最多 2 次尝试），
	// 5 分钟是产品时延上限而不是流式等待窗口；超时按失败退款，用户可重试。
	// （KEYWORD_FAMILIAR 也在这条业务上限内。）
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	// 关键词（唯一来源 = P1 terms_not_to_claim）：材料/通用句与 P2 同源；材料在压缩版里剥掉
	// （投递版只允许删/合并/缩短，不能拿新素材新增事实）。
	derived := s.noEvidenceDerivedForTailor(r.AccountID, r.HistoryID, r.ReviewID, r.Line)
	keywordPrep := s.prepareNoEvidenceKeywords(ctx, r.AccountID, derived, r.Position, tailorLanguage(masterJSON))
	for i := range keywordPrep.Keywords {
		keywordPrep.Keywords[i].UserMaterial = ""
	}
	vars := map[string]string{
		"master_resume_json": masterJSON,
		"jd":                 sanitize(r.JD),
		"target_pages":       "1",
		"company":            sanitize(r.Company),
		"position":           sanitize(r.Position),
		"required_keywords":  sanitize(mustJSON(requiredKeywordsOrEmpty(keywordPrep.Keywords))),
	}
	prompt := llm.Assemble(sl, s.Cfg, vars)
	if s.LLM == nil {
		fail("模型未配置")
		return
	}
	var raw map[string]any
	var perr error
	for attempt := 1; attempt <= 2; attempt++ {
		p := prompt
		if attempt == 2 {
			p += tailorTruncatedRetryHint()
		}
		resp, err := s.LLM.CompleteText(ctx, r.AccountID, TailorSlot, "", p, 16000, 0.2)
		if err != nil {
			fail("模型调用失败: " + err.Error())
			return
		}
		// r61d：投递版是最终交付物（PDF/DOCX），截断的最后一个 bullet 不能当成功。
		// 解析失败仍按原行为失败（不重发）；只有 Truncated 追加一次完整重生成。
		m, jrep, parseErr := parseJSONObjectDetailed(resp.Text, nil)
		raw, perr = m, parseErr
		if perr != nil {
			break
		}
		if !jrep.Truncated {
			break
		}
		if attempt == 2 {
			fail("投递版 JSON 被截断（重发后括号/引号仍未闭合），未交付半截内容")
			return
		}
		log.Printf("[resume] tailor %s 输出被截断（level=%s）→ 重发一次，不交付半截内容", id, jrep.Level)
	}
	if perr != nil {
		fail("投递版 JSON 不合法: " + perr.Error())
		return
	}
	resume, _ := raw["resume"].(map[string]any)
	if resume == nil || len(resume) == 0 {
		fail("投递版缺少 resume 对象")
		return
	}
	if !tailorHeaderOK(resume, master) {
		fail("投递版 header 丢失姓名（禁止改动/删除 master header）")
		return
	}
	dropped := arr(raw["dropped"])
	if dropped == nil {
		dropped = []any{}
	}
	pageEstimate := intOf(raw["page_estimate"], 0)
	if pageEstimate <= 0 {
		pageEstimate = 1
	}
	warnings := arr(raw["warnings"])
	if warnings == nil {
		warnings = []any{}
	}
	// 关键词准备阶段降级 warning（KEYWORD_FAMILIAR 失败/漏句）只记录，不阻塞投递版。
	for _, w := range keywordPrep.Warnings {
		warnings = append(warnings, w)
	}
	numberWarnings := tailorNumberWarnings(resume, masterJSON+"\n"+r.JD)
	out := map[string]any{
		"resume": resume, "dropped": dropped, "page_estimate": pageEstimate,
		"warnings": warnings, "number_warnings": numberWarnings,
	}
	outJSON, _ := json.Marshal(out)
	droppedJSON, _ := json.Marshal(dropped)
	_, err = s.DB.Exec(`UPDATE tailor_runs SET status='done', output_json=?, dropped_json=?, page_estimate=?,
		prompt_version=?, updated_at=? WHERE id=?`,
		string(outJSON), string(droppedJSON), pageEstimate, fmt.Sprintf("config:v%d", sl.Version), nowISO(), id)
	if err != nil {
		fail("投递版落库失败: " + err.Error())
	}
}

// tailorTruncatedRetryHint 第二次生成约束：上一次输出在字符串/容器中间被截断。
// 明确「补齐而不是交付半截」；同时压到一页，避免再次撞输出上限。
func tailorTruncatedRetryHint() string {
	return "\n\nRETRY: Your previous output was cut off mid-string (the JSON never closed). " +
		"Return ONLY one complete minified JSON object; close every string, array and object. " +
		"Keep it to ONE page: shorten or merge bullets instead of dropping fields. No markdown, no text outside JSON."
}

// GetTailor 单条（owner 校验；未知返回 ok=false）。
func (s *Service) GetTailor(accountID, id string) (map[string]any, bool, error) {
	r, err := s.tailorByID(accountID, id)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return r.View(), true, nil
}

// ListTailors 某主简历下的投递版（新的在前）。
func (s *Service) ListTailors(accountID, historyID string) ([]map[string]any, error) {
	q := `SELECT id,account_id,COALESCE(line,'professional'),history_id,review_id,jd,company,position,status,COALESCE(output_json,''),
		COALESCE(dropped_json,'[]'),COALESCE(page_estimate,0),COALESCE(template_id,''),COALESCE(error,''),
		COALESCE(prompt_version,''),COALESCE(model,''),created_at,updated_at
		FROM tailor_runs WHERE account_id=?`
	args := []any{accountID}
	if strings.TrimSpace(historyID) != "" {
		q += ` AND history_id=?`
		args = append(args, strings.TrimSpace(historyID))
	}
	q += ` ORDER BY created_at DESC LIMIT 50`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var r TailorRun
		if rows.Scan(&r.ID, &r.AccountID, &r.Line, &r.HistoryID, &r.ReviewID, &r.JD, &r.Company, &r.Position, &r.Status,
			&r.OutputJSON, &r.DroppedJSON, &r.PageEstimate, &r.TemplateID, &r.Error, &r.PromptVersion,
			&r.Model, &r.CreatedAt, &r.UpdatedAt) == nil {
			out = append(out, r.View())
		}
	}
	return out, rows.Err()
}

func (s *Service) tailorByID(accountID, id string) (TailorRun, error) {
	var r TailorRun
	err := s.DB.QueryRow(`SELECT id,account_id,COALESCE(line,'professional'),history_id,review_id,jd,company,position,status,COALESCE(output_json,''),
		COALESCE(dropped_json,'[]'),COALESCE(page_estimate,0),COALESCE(template_id,''),COALESCE(error,''),
		COALESCE(prompt_version,''),COALESCE(model,''),created_at,updated_at
		FROM tailor_runs WHERE id=? AND account_id=?`, id, accountID).
		Scan(&r.ID, &r.AccountID, &r.Line, &r.HistoryID, &r.ReviewID, &r.JD, &r.Company, &r.Position, &r.Status,
			&r.OutputJSON, &r.DroppedJSON, &r.PageEstimate, &r.TemplateID, &r.Error, &r.PromptVersion,
			&r.Model, &r.CreatedAt, &r.UpdatedAt)
	return r, err
}

// masterResume 读取 master 的结构化 resume（history → rewrite_runs / variant_runs 的 p2_output_json）。
func lineOrDefault(line string) string {
	line = strings.ToLower(strings.TrimSpace(line))
	if line == "student" {
		return "student"
	}
	return "professional"
}

func (s *Service) masterResume(accountID, historyID, line string) (map[string]any, string, error) {
	if lineOrDefault(line) == "student" {
		var raw string
		err := s.DB.QueryRow(`SELECT COALESCE(resume_json,'') FROM student_resume_history WHERE id=? AND account_id=?`,
			historyID, accountID).Scan(&raw)
		if err == sql.ErrNoRows {
			return nil, "", &BadInputError{Msg: "学生简历版本不存在或不属于当前账号"}
		}
		if err != nil {
			return nil, "", &BadInputError{Msg: "读取学生简历失败"}
		}
		if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "{}" {
			return nil, "", &BadInputError{Msg: "学生简历还没有结构化版本（先完成学生线生成）"}
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, "", &BadInputError{Msg: "学生简历结构化数据损坏"}
		}
		resume := m
		if v, ok := m["resume"].(map[string]any); ok {
			resume = v
		}
		if len(resume) == 0 {
			return nil, "", &BadInputError{Msg: "学生简历缺少结构化内容"}
		}
		b, _ := json.Marshal(resume)
		return resume, string(b), nil
	}
	var raw string
	_ = s.DB.QueryRow(`SELECT p2_output_json FROM rewrite_runs
		WHERE account_id=? AND new_history_id=? AND status='done' AND COALESCE(p2_output_json,'')<>''
		ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID, historyID).Scan(&raw)
	if strings.TrimSpace(raw) == "" {
		_ = s.DB.QueryRow(`SELECT p2_output_json FROM variant_runs
			WHERE account_id=? AND output_history_id=? AND status='done' AND COALESCE(p2_output_json,'')<>''
			ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID, historyID).Scan(&raw)
	}
	if strings.TrimSpace(raw) == "" {
		return nil, "", &BadInputError{Msg: "主简历还没有结构化版本（先完成完整版生成，再生成投递版）"}
	}
	m, err := parseJSONObject(raw)
	if err != nil {
		return nil, "", &BadInputError{Msg: "主简历结构化数据损坏，无法生成投递版"}
	}
	resume, _ := m["resume"].(map[string]any)
	if resume == nil || len(resume) == 0 {
		return nil, "", &BadInputError{Msg: "主简历缺少 resume 对象，无法生成投递版"}
	}
	b, _ := json.Marshal(resume)
	return resume, string(b), nil
}

// noEvidenceDerivedForTailor 取「投递版母版对应评审」的 derived_json（读 no_evidence_terms/materials）：
// 优先入参 review_id，其次由主简历版本反查 rewrite_runs.review_id（结果页直接点可能没带 review_id），
// 再沿 variant_runs.master_history_id 回到有评审的版本。学生线/老评审行 → nil（不带关键词，行为不变）。
func (s *Service) noEvidenceDerivedForTailor(accountID, historyID, reviewID, line string) map[string]any {
	if s.DB == nil || lineOrDefault(line) == "student" {
		return nil
	}
	rid := strings.TrimSpace(reviewID)
	lookupRewrite := func(hist string) string {
		var id string
		_ = s.DB.QueryRow(`SELECT COALESCE(review_id,'') FROM rewrite_runs
			WHERE account_id=? AND new_history_id=? AND status='done'
			ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID, hist).Scan(&id)
		return id
	}
	if rid == "" && strings.TrimSpace(historyID) != "" {
		rid = lookupRewrite(historyID)
		if rid == "" {
			// 投递版的 master 可能是岗位变体（variant_runs）产物：沿 master_history_id 回到有评审的版本。
			var masterHist string
			_ = s.DB.QueryRow(`SELECT COALESCE(master_history_id,'') FROM variant_runs
				WHERE account_id=? AND output_history_id=? AND status='done'
				ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID, historyID).Scan(&masterHist)
			if strings.TrimSpace(masterHist) != "" {
				rid = lookupRewrite(masterHist)
			}
		}
	}
	if rid == "" {
		return nil
	}
	var derivedJSON string
	if err := s.DB.QueryRow(`SELECT COALESCE(derived_json,'') FROM review_runs WHERE id=? AND account_id=?`,
		rid, accountID).Scan(&derivedJSON); err != nil || strings.TrimSpace(derivedJSON) == "" {
		return nil
	}
	var derived map[string]any
	if json.Unmarshal([]byte(derivedJSON), &derived) != nil {
		return nil
	}
	return derived
}

func tailorHeaderOK(resume, master map[string]any) bool {
	h, _ := resume["header"].(map[string]any)
	mh, _ := master["header"].(map[string]any)
	name := ""
	if h != nil {
		name = strings.TrimSpace(asString(h["name"]))
	}
	if name == "" {
		return false
	}
	if mh != nil {
		if mn := strings.TrimSpace(asString(mh["name"])); mn != "" && name != mn {
			return false
		}
	}
	return true
}

var reNumberToken = regexp.MustCompile(`\d[\d,]*(?:\.\d+)?`)

// tailorNumberWarnings 输出里出现、但 master+JD 里没有的数字（仅告警，不阻断；供审计）。
func tailorNumberWarnings(resume map[string]any, source string) []string {
	src := map[string]bool{}
	for _, m := range reNumberToken.FindAllString(source, -1) {
		src[normalizeNumber(m)] = true
	}
	outText := ""
	if b, err := json.Marshal(resume); err == nil {
		outText = string(b)
	}
	warns := []string{}
	seen := map[string]bool{}
	for _, m := range reNumberToken.FindAllString(outText, -1) {
		n := normalizeNumber(m)
		if n == "" || src[n] || seen[n] {
			continue
		}
		seen[n] = true
		warns = append(warns, "number_not_sourced: "+m)
	}
	return warns
}

func normalizeNumber(s string) string {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	s = strings.TrimRight(s, ".")
	return s
}

func intOf(v any, def int) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return int(n)
		}
	}
	return def
}
