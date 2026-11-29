package resume

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"regexp"
	"strings"

	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/resumeexport"
	"pivotpath/server/internal/reviewasset"
)

type Rewrite struct {
	ID             string
	AccountID      string
	ReviewID       string
	SubmissionID   string
	TemplateID     string
	PromptVersion  string
	Status         string
	P2InputJSON    string
	P2OutputJSON   string
	ValidationJSON string
	Stale          int
	NewHistoryID   string
	AppliedCount   int
	SkippedCount   int
	CostUSD        float64
	QuotaCounted   int
	OutputLanguage string // legacy：最终简历语言（r18 由 review.resume_language 归一）
	Error          string
	ErrorCode      string
	ErrorDetail    string
	// r68：页数自适应/压缩兜底（validation_json 仍保留完整明细）。
	CondenseAttempts   int
	CondenseRatio      float64
	CondensedHistoryID string
	CreatedAt          string
	CompletedAt        string
}

var (
	rePlaceholder = regexp.MustCompile(`\[[^\]]*(CONFIRM|ADD VERIFIED|TODO|TBD)[^\]]*\]`)
	reNumber      = regexp.MustCompile(`\d[\d,]*(?:\.\d+)?`)
)

// StartRewrite 新建一次 P2 生成（成本闸 + 版本线入口）。
//
// 扣费规则（AUDIT-version-line-v7.1.md）：
//   - 同 (review_id, submission_id) 幂等：直接返回已有 rewrite，不扣费；
//     若上次是 failed（已退款），同 submission 重新入队重试，仍不扣费；
//   - 新 submission = 新版本 = 扣 1 次 generate 配额（entitlements.Consume）；
//   - 扣费在写 rewrite_runs 之前；写库失败立即 Refund；
//   - 模板切换 / 重渲染 / 导出不经过本函数，天然不扣。
func (s *Service) StartRewrite(accountID, reviewID, submissionID, templateID, resumeLang string) (*Rewrite, error) {
	r, err := s.GetReview(accountID, reviewID)
	if err != nil {
		return nil, err
	}
	if r.Status != "done" {
		return nil, errf("review not done")
	}
	// r18：语言以 review.resume_language 为准；入参仅作兼容覆盖（空则用 review 的）。
	_, resumeLangOut, _ := NormalizeLanguages(r.ReportLanguage, orStr(resumeLang, r.ResumeLanguage), r.OutputLanguage)
	if resumeLangOut == "" {
		resumeLangOut = LangEnglish
	}
	// 同 submission 幂等（必须先于任何扣费）：新版本才收费，重试/重复点击免费。
	// r133：failed 的旧行不能复用（原实现把失败行改回 queued 再用，客户端会一直拿到同一个
	// 失败 rewrite_id，且状态机/前端缓存永远出不来）；queued/running/done 仍保持幂等。
	var existing string
	if err := s.DB.QueryRow(`SELECT id FROM rewrite_runs
		WHERE review_id=? AND submission_id=? AND account_id=? AND status IN ('queued','running','done')
		ORDER BY created_at DESC LIMIT 1`,
		reviewID, submissionID, accountID).Scan(&existing); err == nil && existing != "" {
		return s.GetRewrite(accountID, existing)
	}
	var failedExisting string
	failedRetry := false
	if err := s.DB.QueryRow(`SELECT id FROM rewrite_runs
		WHERE review_id=? AND submission_id=? AND account_id=? AND status='failed'
		ORDER BY created_at DESC LIMIT 1`,
		reviewID, submissionID, accountID).Scan(&failedExisting); err == nil && failedExisting != "" {
		failedRetry = true // 旧失败已退款：本次新建 row，重试免费（quota_counted=0）
	}
	prof, err := s.GetProfile(accountID)
	if err != nil || strings.TrimSpace(prof.Name) == "" {
		return nil, errf("profile.name required before generation")
	}
	// r18：英文简历不允许中文姓名直接进正文；不自动音译，要求用户先填写拼音/英文名。
	if resumeLangOut == LangEnglish && ContainsHan(prof.Name) {
		return nil, &BadInputError{Msg: "profile.name 需要英文/拼音写法再生成（当前为中文名：" + prof.Name + "）；请先改成拼音或英文名，系统不自动翻译姓名"}
	}
	id := newID("rw_")
	// 唯一配额入口：quota.<tier>.generate_per_month（free=0 / brag=0 / std=13 起，运营可改）。
	// 失败给 entitlements.Error：free/brag → 402 PAYWALL_REQUIRED；标准额度用尽 → 429 QUOTA_EXCEEDED。
	// failed 旧行已退款，同 submission 的新 row 不再扣费（沿用“失败重试免费”）。
	quotaCounted := 0
	if !failedRetry {
		if _, err := s.ent().Consume(accountID, entitlements.FeatureGenerate, id); err != nil {
			return nil, err
		}
		quotaCounted = 1
	}
	insertSQL := `INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,template_id,status,prompt_version,output_language,quota_counted,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`
	insertArgs := []any{id, accountID, reviewID, submissionID, templateID, "queued", s.promptVersionID(P2SlotForLanguage(resumeLangOut)), resumeLangOut, quotaCounted, nowISO()}
	if failedRetry {
		// 旧表有 UNIQUE(review_id, submission_id)：要新建 row 必须先在同一事务删掉 failed 旧行；
		// 新行 ID 不同，客户端不会再拿到永远失败的 rewrite_id。
		tx, terr := s.DB.Begin()
		if terr != nil {
			return nil, terr
		}
		defer tx.Rollback()
		if _, derr := tx.Exec(`DELETE FROM rewrite_runs WHERE review_id=? AND submission_id=? AND account_id=? AND status='failed'`,
			reviewID, submissionID, accountID); derr != nil {
			return nil, derr
		}
		if _, ierr := tx.Exec(insertSQL, insertArgs...); ierr != nil {
			return nil, ierr
		}
		if cerr := tx.Commit(); cerr != nil {
			return nil, cerr
		}
	} else {
		if _, err = s.DB.Exec(insertSQL, insertArgs...); err != nil {
			s.ent().Refund(accountID, entitlements.FeatureGenerate, id) // 写库失败立即退款（幂等）
			return nil, err
		}
	}
	s.dispatchRewrite(id)
	return s.GetRewrite(accountID, id)
}

// dispatchRewrite 启动异步 P2；单测可替换 asyncRewrite 为 no-op。
func (s *Service) dispatchRewrite(id string) {
	if s.asyncRewrite != nil {
		s.asyncRewrite(id)
		return
	}
	go s.RunRewrite(id)
}

func (s *Service) GetRewrite(accountID, id string) (*Rewrite, error) {
	var w Rewrite
	err := s.DB.QueryRow(`SELECT id,account_id,review_id,submission_id,template_id,status,prompt_version,p2_input_json,p2_output_json,validation_json,
		stale,new_history_id,applied_count,skipped_count,cost_usd,quota_counted,output_language,error,COALESCE(error_code,''),COALESCE(error_detail,''),
		condense_attempts,condense_ratio,COALESCE(condensed_history_id,''),created_at,completed_at
		FROM rewrite_runs WHERE id=? AND account_id=?`, id, accountID).
		Scan(&w.ID, &w.AccountID, &w.ReviewID, &w.SubmissionID, &w.TemplateID, &w.Status, &w.PromptVersion, &w.P2InputJSON, &w.P2OutputJSON,
			&w.ValidationJSON, &w.Stale, &w.NewHistoryID, &w.AppliedCount, &w.SkippedCount, &w.CostUSD, &w.QuotaCounted,
			&w.OutputLanguage, &w.Error, &w.ErrorCode, &w.ErrorDetail,
			&w.CondenseAttempts, &w.CondenseRatio, &w.CondensedHistoryID, &w.CreatedAt, &w.CompletedAt)
	if err != nil {
		return nil, err
	}
	return &w, nil
}

func (s *Service) RunRewrite(id string) {
	w, err := s.GetRewriteByID(id)
	if err != nil {
		return
	}
	_, _ = s.DB.Exec(`UPDATE rewrite_runs SET status='running' WHERE id=?`, id)
	failEx := func(code, human, detail string) {
		_, _ = s.DB.Exec(`UPDATE rewrite_runs SET status='failed', error=?, error_code=?, error_detail=?, completed_at=? WHERE id=?`,
			human, code, detail, nowISO(), id)
		// P2 失败（模型/校验/写库）退生成配额；Refund 幂等，成功生成不退。
		if w.QuotaCounted == 1 {
			s.ent().Refund(w.AccountID, entitlements.FeatureGenerate, id)
		}
		// 埋点：真实失败（error_code 为稳定枚举，不含模型/供应商原文）。
		// 埋点沿用历史低阶枚举（仪表盘兼容）；API/DB 的 error_code 用稳定大写 code。
		s.emit("resume_generation_failed", w.AccountID, map[string]any{
			"rewrite_id": id, "review_id": w.ReviewID, "error_code": legacyRewriteEventCode(code),
		})
		log.Printf("[resume] rewrite %s failed code=%s human=%q detail=%q", id, code, human, detail)
	}
	fail := func(msg string) { failEx(classifyFailText(msg), msg, msg) }
	rev, err := s.GetReview(w.AccountID, w.ReviewID)
	if err != nil || rev.Status != "done" {
		fail("review unavailable")
		return
	}
	sn, err := s.GetSnapshot(w.AccountID, rev.SnapshotID)
	if err != nil {
		fail("snapshot unavailable")
		return
	}
	prof, _ := s.GetProfile(w.AccountID)
	rawRev, err := parseJSONObjectRequired(rev.P1Output, requiredP1Keys)
	if err != nil {
		fail("p1 output unreadable")
		return
	}
	sub, approved, answers, userText, err := s.GetSubmission(w.AccountID, w.SubmissionID)
	if err != nil || sub != w.ReviewID {
		fail("submission unavailable")
		return
	}
	if len(approved) == 0 {
		fail("empty approval")
		return
	}
	ops := map[string]map[string]any{}
	for _, o := range arr(rawRev["revision_operations"]) {
		m := strMap(o)
		ops[str(m["revision_id"])] = m
	}
	ansByQ := map[string]map[string]any{}
	for _, a := range answers {
		if q := str(a["question_id"]); q != "" {
			ansByQ[q] = a
		}
	}
	approvedOps := make([]any, 0, len(approved))
	for _, rid := range approved {
		m, ok := ops[rid]
		if !ok {
			continue
		}
		cp := map[string]any{}
		for k, v := range m {
			cp[k] = v
		}
		if ut := userText[rid]; ut != "" {
			cp["user_text"] = ut
		} else {
			cp["user_text"] = nil
		}
		confirmations := []any{}
		qids := []string{}
		for _, q := range arr(m["question_ids"]) {
			qids = append(qids, str(q))
		}
		for _, pt := range arr(m["placeholder_tokens"]) {
			if q := str(strMap(pt)["question_id"]); q != "" {
				qids = append(qids, q)
			}
		}
		seen := map[string]bool{}
		for _, q := range qids {
			if q == "" || seen[q] {
				continue
			}
			seen[q] = true
			a := ansByQ[q]
			confirmations = append(confirmations, map[string]any{
				"question_id": q, "question": str(mapVal(a, "question")), "answer": str(mapVal(a, "answer")),
			})
		}
		cp["confirmations"] = confirmations
		approvedOps = append(approvedOps, cp)
	}
	if len(approvedOps) == 0 {
		fail("no valid approved operations")
		return
	}
	// r18：最终简历语言以 review.resume_language 为准（旧行回退 output_language）；当前只产出英文。
	resumeLang := rev.ResumeLang()
	if strings.TrimSpace(w.OutputLanguage) != "" {
		_, resumeLang, _ = NormalizeLanguages(rev.ReportLanguage, w.OutputLanguage, rev.OutputLanguage)
	}
	// r68：目标页数来自 P1 的 structure_recommendations.length_guidance（缺失/解析不到=2），
	// 不再写死 2；P2 提示词只拿 constraints.max_pages，不改提示词本身。
	targetPages := parseLengthGuidance(strMap(rawRev["structure_recommendations"])["length_guidance"])
	target := map[string]any{
		"target_title": rev.TargetRole, "language": resumeLang,
		"jd_source": rev.JDSource, "target_seniority": str(strMap(rawRev["context"])["target_seniority"]),
		"constraints": map[string]any{
			"max_pages": targetPages,
			// r18：中文日期（2023.09 / 至今）统一成英文月份缩写（Sep 2023 / Present）。
			"date_style": "Mon YYYY (e.g., Sep 2023); use Present for a current role",
		},
	}
	// emphasis hints
	strengths := []any{}
	for _, f := range arr(rawRev["consolidated_findings"]) {
		m := strMap(f)
		if str(m["type"]) == "strength" {
			strengths = append(strengths, map[string]any{"title": m["title"], "explanation": m["explanation"],
				"resume_source_ids": m["resume_source_ids"]})
		}
	}
	hmEmph := []any{}
	for _, ea := range arr(rawRev["expert_assessments"]) {
		m := strMap(ea)
		if str(m["expert_id"]) == "HIRING_MANAGER" {
			rs := strMap(m["role_specific"])
			for _, v := range rs {
				rm := strMap(v)
				hmEmph = append(hmEmph, arr(rm["emphasize_source_ids"])...)
			}
		}
	}
	kp := strMap(rawRev["keyword_plan"])
	// 关键词（唯一来源 = P1 terms_not_to_claim_without_evidence）：
	//   有 user_material 的 term 直接带进 REQUIRED_KEYWORDS（P2 融合）；
	//   没材料的 term → 一次 KEYWORD_FAMILIAR_<LANG> 调用生成「熟悉/了解」通用句（失败只降级）。
	derivedStored := map[string]any{}
	_ = json.Unmarshal([]byte(rev.DerivedJSON), &derivedStored)
	// 流式纪律：不设总超时（KEYWORD_FAMILIAR/P2 都只受 LLM 层断流 60s 约束）。
	ctx := context.Background()
	keywordPrep := s.prepareNoEvidenceKeywords(ctx, w.AccountID, derivedStored, rev.TargetRole, resumeLang)
	in := P2Input{
		ResumeUnits:        unitsText(sn.Units),
		Profile:            prof,
		Target:             target,
		ApprovedOperations: approvedOps,
		CandidateAnswers:   answers,
		DoNotChange:        rawRev["do_not_change"],
		// r98：下发**裸词**。原先把 P1 带括号注解的整串发给模型，模型会原样抄进技能区，
		// 校验器再按整串匹配 → 判"声称了无证据词"→ 两次重试全挂（v7.1 r97 真实事故）。
		TermsNotToClaim:   bareNoEvidenceTerms(kp),
		KeywordGuidance:   kp["terms_to_add_or_strengthen"],
		StructureGuidance: rawRev["structure_recommendations"],
		EmphasisHints:     map[string]any{"strengths": strengths, "emphasize_source_ids": hmEmph},
		RequiredKeywords:  keywordPrep.Keywords,
	}
	p2Slot := P2SlotForLanguage(resumeLang)
	prompt := s.RenderP2InputForLanguage(in, resumeLang)
	// r11：P2 预算热读（输入硬上限截断 + 输出 max_tokens），不再写死 80000。
	prompt = s.capInputPrompt("P2", prompt, s.p2BudgetIn())
	p2Out := s.p2BudgetOut()
	log.Printf("[resume] P2 max_tokens=%d (config model.p2_budget_out) input_chars=%d budget_in=%d",
		p2Out, len([]rune(prompt)), s.p2BudgetIn())
	// 流式纪律（用户拍板）：P2 不设总超时，只要持续有字节就继续；断流 60s 才失败（LLM 层判定）。
	var resp llm.Resp
	var out map[string]any
	var validation map[string]any
	lastCode := FailLLMError
	var lastErr error
	lastDetail := ""
	usedSalvage := false
	var keywordBackfill []map[string]any // r98：服务端补进来的通用能力句
	eduDropped := false                  // r63 硬规则：输入有 education 且重发后输出仍 0 条 → needs_attention
	for attempt := 1; attempt <= 2; attempt++ {
		p := prompt
		if attempt == 2 {
			p += p2CompactHint()
		}
		rsp, cerr := s.LLM.CompleteText(ctx, w.AccountID, p2Slot, "", p, p2Out, 0.2)
		if cerr != nil {
			lastErr, lastCode = cerr, classifyLLMErr(cerr)
			truncated := false
			var te *llm.TruncatedError
			if errors.As(cerr, &te) {
				truncated = true
				lastDetail = fmt.Sprintf("attempt=%d/2 truncated have=%d max=%d err=%v", attempt, te.Have, te.Max, cerr)
				if cand, ok := salvageJSONObject(te.Partial); ok {
					if added := applyKeywordBackfill(cand, keywordPrep.Keywords, resumeLang); len(added) > 0 {
						log.Printf("[resume] rewrite %s keyword_backfill(salvage)=%d %v", w.ID, len(added), added)
						keywordBackfill = added
					}
					if va, ve := validateP2(cand, sn.Units, prof, approvedOps, answers, userText, kp, keywordPrep.AllowedBullets); ve == nil {
						if p2EducationDropped(cand, sn.Units) {
							if attempt < 2 {
								lastCode = FailEducationDropped
								lastErr = fmt.Errorf("输入有教育经历，但截断补救结果里 0 条 education")
								lastDetail = fmt.Sprintf("attempt=%d/2 education dropped (salvage, input_units=%d)", attempt, inputEducationUnits(sn.Units))
								log.Printf("[resume] rewrite %s P2 attempt=%d/2 education dropped (salvage) → 重发", w.ID, attempt)
								continue
							}
							eduDropped = true
						}
						out, validation = cand, va
						usedSalvage = true
						resp = llm.Resp{Text: marshal(cand), Provider: rsp.Provider, Model: rsp.Model, FinishReason: "length", Fallback: rsp.Fallback}
						log.Printf("[resume] rewrite %s P2 salvaged truncated partial attempt=%d keys=%d", w.ID, attempt, len(cand))
						break
					} else {
						lastErr = ve
						lastDetail += "; salvage validate: " + ve.Error()
					}
				}
			} else {
				lastDetail = fmt.Sprintf("attempt=%d/2 err=%v", attempt, cerr)
			}
			log.Printf("[resume] rewrite %s P2 attempt=%d/2 slot=%s provider=%s model=%s finish=%s tokens_out=%d output_chars=%d truncated=%v err=%v",
				w.ID, attempt, p2Slot, rsp.Provider, rsp.Model, rsp.FinishReason, rsp.TokensOut, len([]rune(rsp.Text)), truncated, cerr)
			continue
		}
		resp = rsp
		// r61：与 P1 同一条修复梯子（严格→结构修复→宽容→必需字段提取）。
		out2, p2rep, perr := parseJSONObjectDetailed(rsp.Text, requiredP2Keys)
		if perr != nil {
			if cand, ok := salvageJSONObject(rsp.Text); ok {
				out2, perr, usedSalvage = cand, nil, true
				p2rep.NeedRetry = false // salvage 仍由后续校验把闸
			}
		}
		if p2rep.Repaired {
			log.Printf("[resume] rewrite %s P2 json repaired level=%s note=%s missing=%v truncated=%v（结构瑕疵先修，截断除外）",
				w.ID, p2rep.Level, p2rep.Note, p2rep.Missing, p2rep.Truncated)
		}
		if perr != nil {
			lastErr, lastCode = perr, FailLLMInvalidJSON
			lastDetail = fmt.Sprintf("attempt=%d/2 parse=%v out=%d tail=%q", attempt, perr, len([]rune(rsp.Text)), tailRunes(rsp.Text, 120))
			log.Printf("[resume] rewrite %s P2 attempt=%d/2 slot=%s provider=%s model=%s finish=%s tokens_out=%d output_chars=%d truncated=%v err=%v",
				w.ID, attempt, p2Slot, rsp.Provider, rsp.Model, rsp.FinishReason, rsp.TokensOut, len([]rune(rsp.Text)), rsp.FinishReason == "length", perr)
			continue
		}
		if p2rep.NeedRetry || p2rep.Truncated {
			// r61d：截断时必需字段（resume）可能「看起来齐了」，但最后一条 bullet/一句话是半截，
			// validateP2 对 unit 覆盖不足只给 warning → 半截内容会进最终 PDF/DOCX。
			// 交付物宁可多花一次重发：Truncated 视同 NeedRetry。
			if p2rep.Truncated {
				lastCode = FailLLMTruncated
				lastErr = fmt.Errorf("输出被截断（括号/引号在 EOF 未配平）")
			} else {
				lastCode = FailLLMInvalidJSON
				lastErr = fmt.Errorf("缺少必需字段: %s", strings.Join(p2rep.Missing, ","))
			}
			lastDetail = fmt.Sprintf("attempt=%d/2 truncated=%v missing=%v level=%s", attempt, p2rep.Truncated, p2rep.Missing, p2rep.Level)
			log.Printf("[resume] rewrite %s P2 attempt=%d/2 truncated=%v missing=%v（level=%s）→ 重发", w.ID, attempt, p2rep.Truncated, p2rep.Missing, p2rep.Level)
			continue
		}
		// r98：先做确定性覆盖兜底（缺词补模板句），再校验——保证关键词 100% 落下，
		// 且不会因为"模型漏词"把整次生成判失败。
		if added := applyKeywordBackfill(out2, keywordPrep.Keywords, resumeLang); len(added) > 0 {
			log.Printf("[resume] rewrite %s keyword_backfill=%d %v", w.ID, len(added), added)
			keywordBackfill = added
		}
		va, ve := validateP2(out2, sn.Units, prof, approvedOps, answers, userText, kp, keywordPrep.AllowedBullets)
		if ve != nil {
			lastErr, lastCode = ve, FailValidation
			lastDetail = fmt.Sprintf("attempt=%d/2 validate=%v keys=%d", attempt, ve, len(out2))
			log.Printf("[resume] rewrite %s P2 attempt=%d/2 validate failed: %v", w.ID, attempt, ve)
			continue
		}
		// r63 硬规则（用户拍板）：输入有 education 段时，输出必须至少保留 1 条教育经历。
		// 首次命中重发一次；重发仍 0 条 → 不失败退款、也不静默交付：needs_attention + warning。
		if p2EducationDropped(out2, sn.Units) {
			if attempt < 2 {
				lastCode = FailEducationDropped
				lastErr = fmt.Errorf("输入有教育经历（%d 个单元），输出 0 条 education", inputEducationUnits(sn.Units))
				lastDetail = fmt.Sprintf("attempt=%d/2 education dropped input_units=%d", attempt, inputEducationUnits(sn.Units))
				log.Printf("[resume] rewrite %s P2 attempt=%d/2 education dropped（input_units=%d）→ 重发", w.ID, attempt, inputEducationUnits(sn.Units))
				continue
			}
			eduDropped = true
			lastDetail = fmt.Sprintf("attempt=%d/2 education dropped；已重发一次仍未保留 → needs_attention", attempt)
			log.Printf("[resume] rewrite %s P2 attempt=%d/2 education dropped（重发后仍 0 条）→ needs_attention + warning", w.ID, attempt)
		}
		out, validation = out2, va
		break
	}
	if out == nil {
		failEx(lastCode, humanRewriteFail(lastCode), fmt.Sprintf("attempts=2 code=%s detail=%s err=%v", lastCode, lastDetail, lastErr))
		return
	}
	if usedSalvage {
		resp.Text = marshal(out)
	}
	if eduDropped {
		// 硬规则已重发一次仍 0 条：保留整份草稿（不退款、不静默失败），但标记 needs_attention，
		// 让结果页/导出前的检查能看到「教育经历被删光，需要用户补回」。
		out["status"] = "needs_attention"
		appendP2Warning(out, map[string]any{
			"severity": "high",
			"code":     "education_dropped",
			"detail": "The input resume has education entries, but the generated resume kept none even after one retry. " +
				"Add at least one education entry back before exporting; the draft is marked needs_attention.",
			"src": []any{},
		})
		validation["education_retention"] = map[string]any{
			"required": true, "input_units": inputEducationUnits(sn.Units), "kept_entries": 0,
			"retry_exhausted": true, "error_code": FailEducationDropped,
		}
		if ws, ok := validation["warnings"].([]string); ok {
			validation["warnings"] = append(ws, "education_dropped: input has education, output kept 0 (retry exhausted)")
		}
	}
	validation["resume_language"] = resumeLang
	// r69：SKU model_policy 指定的模型不可用 → 回落全局，validation 留证（requested/used/reason）。
	attachModelFallback(validation, resp)
	// r18b：匿名机构（某高校/某公司/（虚构））确定性泛化安全网。
	// 模型偶发仍会从 approved replacement_text 带出具体校名/公司名；这里只对匿名 unit 做泛化，
	// 不改真实机构、不改日期/职位/数字/学历，也不调用模型。
	if changes := GenericizeAnonymizedEntities(out["resume"], sn.Units); len(changes) > 0 {
		appendP2Warning(out, map[string]any{
			"severity": "info",
			"code":     "anonymized_entity_genericized",
			"detail":   AnonymizedGenericizedWarning(changes),
			"src":      []any{},
		})
		validation["anonymized_entity_changes"] = changes
	}
	// r98：服务端兜底补词的审计记录（哪些词由服务端补的，一眼可查）。
	if len(keywordBackfill) > 0 {
		validation["keyword_backfill"] = keywordBackfill
	}
	// 关键词准备阶段的降级 warning（KEYWORD_FAMILIAR 失败/漏句等）只记录，不阻塞交付。
	if len(keywordPrep.Warnings) > 0 {
		validation["no_evidence_keyword_warnings"] = keywordPrep.Warnings
		if ws, ok := validation["warnings"].([]string); ok {
			validation["warnings"] = append(ws, keywordPrep.Warnings...)
		}
	}
	text := renderResumeText(out["resume"])
	status := "done"
	if str(out["status"]) == "needs_attention" {
		status = "needs_attention"
	}
	// r18：英文简历 only 检查 —— 正文出现 CJK 不硬失败，转 needs_attention + warning，
	// 用户可在结果页看到并修改（与服务端 PDF/DOCX 只支持英文一致）。
	if resumeLang == LangEnglish {
		if cjk := FindCJKResidue(text); cjk.Count > 0 {
			status = "needs_attention"
			out["status"] = "needs_attention"
			appendP2Warning(out, map[string]any{
				"severity": "high",
				"code":     "cjk_remains",
				"detail":   strings.Join(CJKResidueWarnings(cjk), ""),
				"src":      []any{},
			})
			validation["cjk_residue"] = cjk
			validation["cjk_warnings"] = CJKResidueWarnings(cjk)
			if ws, ok := validation["warnings"].([]string); ok {
				validation["warnings"] = append(ws, "cjk_remains: "+itoaSafe(cjk.Count)+" chars")
			}
		}
	}
	// r18b：匿名机构（某高校/某公司/（虚构））不得被展开成具体校名/公司名。
	// 命中 → needs_attention + warning（不硬失败、不退款），用户可在结果页看到并修改。
	if anonIssues := ValidateAnonymizedEntities(out["resume"], sn.Units); len(anonIssues) > 0 {
		status = "needs_attention"
		out["status"] = "needs_attention"
		detail := strings.Join(AnonymizedEntityWarnings(anonIssues), "")
		appendP2Warning(out, map[string]any{
			"severity": "high",
			"code":     "anonymized_entity_specific",
			"detail":   detail,
			"src":      []any{},
		})
		validation["anonymized_entity_issues"] = anonIssues
		validation["anonymized_entity_warnings"] = AnonymizedEntityWarnings(anonIssues)
		if ws, ok := validation["warnings"].([]string); ok {
			validation["warnings"] = append(ws, "anonymized_entity_specific: "+itoaSafe(len(anonIssues))+" issue(s)")
		}
	}
	// r68：PDF 排版自适应 + 目标页数实测（不调模型）。
	// 目标页数已写进 P2 target.constraints.max_pages；这里只做交付前验页。
	baseFit := resumeexport.RenderPDFAdaptive(resumeexport.Parse(out["resume"]), w.TemplateID, targetPages)
	validation["target_pages"] = targetPages
	validation["actual_pages"] = baseFit.Pages
	validation["over_length"] = baseFit.OverLength
	validation["layout"] = map[string]any{
		"engine": "pdf", "margin": baseFit.Style.Margin, "gap_factor": baseFit.Style.GapFactor,
		"line_height": baseFit.Style.LineHeight, "body_size": baseFit.Style.BodySize, "steps": baseFit.Steps,
	}
	finalFit := baseFit
	outcome := &condenseOutcome{}
	if baseFit.OverLength {
		// 排版到底仍超页：进入 CONDENSE_<LANG> 兜底压缩（最多 2 次，硬不变量校验）。
		render := func(m map[string]any) (int, error) {
			f := resumeexport.RenderPDFAdaptive(resumeexport.Parse(m["resume"]), w.TemplateID, targetPages)
			return f.Pages, nil
		}
		outcome = s.condenseForFit(ctx, w.AccountID, resumeLang, out, float64(baseFit.Pages), targetPages,
			rawRev["structure_recommendations"], p1KeywordSet(rawRev), render)
		validation["condense_attempts"] = outcome.Attempts
		if outcome.FirstRatio > 0 {
			r := math.Round(outcome.FirstRatio*1000) / 1000
			validation["condense_ratio"] = r
			validation["condense_ratio_pct"] = int(math.Round(r * 100))
		}
		if len(outcome.Errors) > 0 {
			validation["condense_errors"] = outcome.Errors
		}
		if outcome.Final != nil {
			finalFit = resumeexport.RenderPDFAdaptive(resumeexport.Parse(outcome.Final.Output["resume"]), w.TemplateID, targetPages)
		}
		validation["actual_pages"] = finalFit.Pages
		validation["over_length"] = finalFit.Pages > targetPages
		validation["layout"] = map[string]any{
			"engine": "pdf", "margin": finalFit.Style.Margin, "gap_factor": finalFit.Style.GapFactor,
			"line_height": finalFit.Style.LineHeight, "body_size": finalFit.Style.BodySize, "steps": finalFit.Steps,
		}
	}
	log.Printf("[resume] rewrite %s pages target=%d actual=%d over=%v condense_attempts=%d",
		id, targetPages, validation["actual_pages"], validation["over_length"], outcome.Attempts)

	applied := 0
	skipped := 0
	for _, a := range arr(out["applied_operations"]) {
		if str(strMap(a)["outcome"]) == "applied" {
			applied++
		} else {
			skipped++
		}
	}
	// v7.1 r28：P1 的评审资产（五席描述/问题/风险/证据/评分）绑定到这次 P2 生成的版本。
	// P1 完成时还没有 history_id，所以资产只在 finalize 事务内写；与版本线同生共死。
	derivedRev := derivedStored
	asset := reviewasset.Build(reviewasset.BuildInput{
		AccountID: w.AccountID, ReviewID: rev.ID, SnapshotID: rev.SnapshotID,
		TargetRole: rev.TargetRole, CompanyName: rev.CompanyName, JDHash: rev.JDHash,
		Seat: reviewasset.DefaultSeat, Source: reviewasset.SourceReview,
		Raw: rawRev, Derived: derivedRev, ScoreJSON: rev.ScoreJSON,
	})
	// 版本线原子写：同一事务内旧 master 置 0 → 插入新 master → rewrite_runs 完成。
	// 任何一步失败整体回滚并退款；不会出现「新版本已写但旧 master 还在」或「多 master」。
	histID, err := s.finalizeRewrite(rewriteFinalize{
		RewriteID:        id,
		AccountID:        w.AccountID,
		TemplateID:       w.TemplateID,
		ParentFallback:   sn.SourceHistoryID,
		Text:             text,
		Status:           status,
		P2Input:          marshal(in),
		P2Output:         marshal(out),
		Validation:       marshal(validation),
		Applied:          applied,
		Skipped:          skipped,
		Model:            llm.RouteLabel(resp.Provider, resp.Model),
		CostUSD:          resp.CostUSD + keywordPrep.CostUSD + outcome.CostUSD,
		CondenseAttempts: outcome.Attempts,
		CondenseRatio:    outcome.FirstRatio,
		Asset:            asset,
	})
	if err != nil {
		fail("finalize: " + err.Error())
		return
	}
	// r68：压缩版本行（source=condensed）不覆盖原 P2 版本；最后一行设为 master/new_history_id。
	// 原始 version（review_rewrite）已由 finalize 落库，压缩失败/超页也不删除它。
	if len(outcome.Candidates) > 0 {
		condensedID, cerr := s.saveCondensedVersions(w.AccountID, id, histID, w.TemplateID, outcome.Candidates, validation, outcome.Attempts, outcome.FirstRatio)
		if cerr != nil {
			log.Printf("[resume] rewrite %s condensed version save failed: %v", id, cerr)
		} else if condensedID != "" {
			histID = condensedID
		}
	}
	// capture_usage（merge 事实来源）：P2 完成后落账“哪条 brag/capture 被哪份简历用掉”。
	// 失败不回滚已生成的简历（usage 是台账，可补写），但会记录日志便于排查。
	if rev.MergeSessionID != "" {
		if err := s.RecordCaptureUsage(w.AccountID, rev.MergeSessionID, w.ReviewID, histID); err != nil {
			log.Printf("[resume] rewrite %s capture_usage 写入失败: %v", id, err)
		}
	}
	// 埋点：P2 真实完成（新版本已落库）；只放 ID/计数/时长，不放简历正文。
	warns := 0
	if ws, ok := validation["warnings"].([]string); ok {
		warns = len(ws)
	}
	s.emit("resume_generated", w.AccountID, map[string]any{
		"rewrite_id": id, "review_id": w.ReviewID, "history_id": histID,
		"applied": applied, "skipped": skipped, "warnings": warns,
		"duration_ms": eventDurationMS(w.CreatedAt), "template_id": w.TemplateID,
	})
	log.Printf("[resume] rewrite %s %s (in=%d out=%d)", id, status, resp.TokensIn, resp.TokensOut)
}

// rewriteFinalize P2 成功后的原子落库参数（单测可直接调用 finalizeRewrite 验证版本线不变量）。
type rewriteFinalize struct {
	RewriteID        string
	AccountID        string
	TemplateID       string
	ParentFallback   string // 账号首份 master：上传快照的 source_history_id
	Text             string
	Status           string
	P2Input          string
	P2Output         string
	Validation       string
	Applied          int
	Skipped          int
	Model            string // 本次 P2 实际路由 provider/model（可观测：结果和以前不一样时先看这里）
	CostUSD          float64
	CondenseAttempts int
	CondenseRatio    float64
	// r28：P2 finalize 成功后在同一事务内绑定评审资产（history_id=新版本）。
	Asset *reviewasset.Asset
}

// finalizeRewrite 版本线唯一写入口：
//  1. UPDATE 该账号旧 is_master=1 → 0（同一事务，保证全局最多一条 master）；
//  2. INSERT 新 resume_history 行 is_master=1（parent_id 指向旧 master / 上传原稿）；
//  3. UPDATE rewrite_runs 完成 + new_history_id（同一事务）。
//
// 不改旧行正文、不删历史行；模板切换只改 template_id，不经过本函数。
func (s *Service) finalizeRewrite(f rewriteFinalize) (string, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var parent string
	_ = tx.QueryRow(`SELECT id FROM resume_history WHERE account_id=? AND is_master=1 ORDER BY created_at DESC LIMIT 1`, f.AccountID).Scan(&parent)
	if parent == "" {
		parent = f.ParentFallback
	}
	if _, err := tx.Exec(`UPDATE resume_history SET is_master=0 WHERE account_id=? AND is_master=1`, f.AccountID); err != nil {
		return "", fmt.Errorf("master reset: %w", err)
	}
	// v7.1 r25（IV-P0-02）：v7.1 新建版本必须自带岗位/方向，否则面试 Create 无法开面。
	// position 取 review_runs.target_role（评审目标岗位，权威来源）；direction_id 只在能唯一
	// 匹配到本账号 active 方向时写入——拿不到就留空，不猜（旧版本可经绑定端点补写）。
	position, directionID := s.reviewResumeMeta(f.AccountID, f.RewriteID, parent)
	histID := newID("ver_")
	if _, err := tx.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,variant_of,variant_mode,full_text,text_hash,template_id,position,direction_id,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, histID, f.AccountID, "", "review_rewrite", parent, 1, "", "", f.Text, hashText(f.Text), f.TemplateID, position, directionID, nowISO()); err != nil {
		return "", fmt.Errorf("history insert: %w", err)
	}
	res, err := tx.Exec(`UPDATE rewrite_runs SET status=?, p2_input_json=?, p2_output_json=?, validation_json=?, new_history_id=?,
		applied_count=?, skipped_count=?, model=?, cost_usd=?, condense_attempts=?, condense_ratio=?, completed_at=? WHERE id=?`,
		f.Status, f.P2Input, f.P2Output, f.Validation, histID, f.Applied, f.Skipped, f.Model, f.CostUSD,
		f.CondenseAttempts, f.CondenseRatio, nowISO(), f.RewriteID)
	if err != nil {
		return "", fmt.Errorf("rewrite update: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", fmt.Errorf("rewrite update: affected %d rows (rewrite 不存在)", n)
	}
	// r28：评审资产与版本同事务绑定；UNIQUE(history_id) 冲突保留已有（幂等重试不覆盖）。
	if f.Asset != nil {
		// 同一资产对象被复用于另一个版本时，重新生成 id（UNIQUE(history_id) 才是版本绑定键，
		// 不能让主键冲突把 finalize 打回失败）。
		if f.Asset.HistoryID != "" && f.Asset.HistoryID != histID {
			f.Asset.ID = ""
		}
		f.Asset.AccountID = f.AccountID
		f.Asset.HistoryID = histID
		if _, err := reviewasset.InsertTx(tx, f.Asset); err != nil {
			return "", fmt.Errorf("review asset: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit: %w", err)
	}
	return histID, nil
}

// reviewResumeMeta 为新版本解析岗位/方向（IV-P0-02）：
//   - position：review_runs.target_role（评审目标岗位，权威）；缺失才回退旧 master 的岗位快照；
//   - direction_id：只接受「与目标岗位同名的本账号 active 方向」或评审快照来源版本已锁定的
//     同名方向——拿不到就留空，不猜（旧版本走 PUT /api/resume/history/{id}/direction 补写）。
func (s *Service) reviewResumeMeta(accountID, rewriteID, parentID string) (position, directionID string) {
	var targetRole, snapshotID string
	_ = s.DB.QueryRow(`SELECT COALESCE(r.target_role,''), COALESCE(r.snapshot_id,'')
		FROM rewrite_runs w JOIN review_runs r ON r.id=w.review_id
		WHERE w.id=? AND w.account_id=? AND r.account_id=?`, rewriteID, accountID, accountID).Scan(&targetRole, &snapshotID)
	position = strings.TrimSpace(targetRole)
	if position == "" && parentID != "" {
		_ = s.DB.QueryRow(`SELECT COALESCE(position,'') FROM resume_history WHERE id=? AND account_id=?`, parentID, accountID).Scan(&position)
	}
	if directionID == "" && position != "" {
		_ = s.DB.QueryRow(`SELECT id FROM directions WHERE account_id=? AND status='active' AND title=? ORDER BY created_at DESC LIMIT 1`,
			accountID, position).Scan(&directionID)
	}
	if directionID == "" && snapshotID != "" {
		var snapDir, title string
		if s.DB.QueryRow(`SELECT COALESCE(h.direction_id,''), COALESCE(d.title,'')
			FROM resume_snapshots sn
			JOIN resume_history h ON h.id=sn.source_history_id AND h.account_id=sn.account_id
			LEFT JOIN directions d ON d.id=h.direction_id AND d.account_id=h.account_id
			WHERE sn.id=? AND sn.account_id=?`, snapshotID, accountID).Scan(&snapDir, &title) == nil {
			if snapDir != "" && (position == "" || strings.TrimSpace(title) == position) {
				directionID = snapDir
			}
		}
	}
	return position, directionID
}

// HistoryDirectionRow 版本岗位/方向绑定后的回包（IV-P0-02 修复卡）。
type HistoryDirectionRow struct {
	ID          string `json:"id"`
	Position    string `json:"position"`
	DirectionID string `json:"direction_id"`
}

// SetHistoryDirection 面试首页「绑定岗位/方向」写回（upload/review_rewrite/variant 三类版本均可）。
// 归属校验：非本账号行一律 not found（不泄露存在性）。direction_id 必须是本账号 active 方向；
// 只给 direction_id 时用方向标题补 position；只给 position 时按同名 active 方向补 direction_id。
func (s *Service) SetHistoryDirection(accountID, historyID, position, directionID string) (*HistoryDirectionRow, error) {
	position = strings.TrimSpace(capRunes(position, 120))
	directionID = strings.TrimSpace(directionID)
	if position == "" && directionID == "" {
		return nil, &BadInputError{Msg: "position 或 direction_id 至少填一个"}
	}
	var curPosition, curDirection string
	err := s.DB.QueryRow(`SELECT COALESCE(position,''), COALESCE(direction_id,'') FROM resume_history WHERE id=? AND account_id=?`,
		historyID, accountID).Scan(&curPosition, &curDirection)
	if err == sql.ErrNoRows {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	if directionID != "" {
		var title string
		if err := s.DB.QueryRow(`SELECT title FROM directions WHERE id=? AND account_id=? AND status='active'`,
			directionID, accountID).Scan(&title); err != nil {
			if err == sql.ErrNoRows {
				return nil, &BadInputError{Msg: "方向不存在或不属于当前账号"}
			}
			return nil, err
		}
		if position == "" {
			position = strings.TrimSpace(title)
		}
	}
	if position == "" {
		position = curPosition
	}
	if directionID == "" {
		_ = s.DB.QueryRow(`SELECT id FROM directions WHERE account_id=? AND status='active' AND title=? ORDER BY created_at DESC LIMIT 1`,
			accountID, position).Scan(&directionID)
	}
	if _, err := s.DB.Exec(`UPDATE resume_history SET position=?, direction_id=? WHERE id=? AND account_id=?`,
		position, directionID, historyID, accountID); err != nil {
		return nil, err
	}
	return &HistoryDirectionRow{ID: historyID, Position: position, DirectionID: directionID}, nil
}

func (s *Service) GetRewriteByID(id string) (*Rewrite, error) {
	var acc string
	if err := s.DB.QueryRow(`SELECT account_id FROM rewrite_runs WHERE id=?`, id).Scan(&acc); err != nil {
		return nil, err
	}
	return s.GetRewrite(acc, id)
}

func mapVal(m map[string]any, k string) any {
	if m == nil {
		return nil
	}
	return m[k]
}

func orStr(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func parseJSONArray(s string) []any {
	var a []any
	_ = json.Unmarshal([]byte(s), &a)
	return a
}

func validateP2(out map[string]any, units []Unit, prof Profile, approvedOps []any, answers []map[string]any, userText map[string]string, kp map[string]any, allowedBullets map[string]string) (map[string]any, error) {
	validation := map[string]any{"warnings": []string{}, "errors": []string{}}
	errs := []string{}
	warns := []string{}
	if str(out["schema_version"]) == "" {
		errs = append(errs, "missing schema_version")
	}
	resume := strMap(out["resume"])
	if resume == nil || len(resume) == 0 {
		errs = append(errs, "missing resume")
	}
	applied := arr(out["applied_operations"])
	if len(applied) != len(approvedOps) {
		warns = append(warns, fmt.Sprintf("applied_operations %d != approved %d", len(applied), len(approvedOps)))
	}
	text := renderResumeText(resume)
	if m := rePlaceholder.FindString(text); m != "" {
		errs = append(errs, "placeholder remains: "+m)
	}
	if strings.Contains(text, "**") || regexp.MustCompile(`(?m)^#{1,6}\s`).MatchString(text) {
		errs = append(errs, "markdown remains in resume text")
	}
	if strings.Contains(text, "[建议") || strings.Contains(text, "[suggest") || strings.Contains(text, "建议:") {
		errs = append(errs, "suggestion_marker_leak: 草稿里的建议数字标记漏进了最终简历")
	}
	// unit coverage
	src := map[string]bool{}
	collectSrc(out, src)
	dropped := map[string]bool{}
	for _, d := range arr(out["dropped_units"]) {
		dropped[str(strMap(d)["src"])] = true
	}
	missing := []string{}
	for _, u := range units {
		if !src[u.ID] && !dropped[u.ID] {
			missing = append(missing, u.ID)
		}
	}
	if len(missing) > 0 {
		warns = append(warns, "units not covered: "+strings.Join(missing, ","))
	}
	// number guard（r15）：只产生结构化 warning，绝不因数字失败/退款。
	// 可溯源/可推导（800ms→300ms=62.5%、2019–2023=4 年、5万=50,000）不警告；
	// 年份/章节/模板数等结构性数字不警告；约数/单位不一致只 warning。
	sourceParts := make([]string, 0, len(units)+len(answers)+len(userText)+2)
	for _, u := range units {
		sourceParts = append(sourceParts, u.Text)
	}
	for _, a := range answers {
		sourceParts = append(sourceParts, str(a["answer"]))
	}
	for _, v := range userText {
		sourceParts = append(sourceParts, v)
	}
	sourceParts = append(sourceParts, marshal(prof))
	var approvedText strings.Builder
	collectStrings(approvedOps, &approvedText)
	sourceParts = append(sourceParts, approvedText.String())
	numWarnings := ValidateNumberClaims(text, sourceParts)
	for _, w := range numWarnings {
		warns = append(warns, "number_not_sourced: "+w.Number+" ("+w.Context+")")
	}
	validation["number_warnings"] = numWarnings
	// terms（r98 新语义）
	// 用户口径：无证据关键词**必须落进简历**，但只允许以「熟悉/了解/掌握 + 词」的通用能力句出现；
	// 只有两种情况算违规：① 出现在经历/成果句里（升格声称）；② P1 的内部注解漏进正文。
	for _, t := range arr(kp["terms_not_to_claim_without_evidence"]) {
		raw := strings.TrimSpace(str(t))
		if raw == "" {
			continue
		}
		short := noEvidenceShortTerm(raw)
		if short == "" {
			continue
		}
		lowText := strings.ToLower(text)
		if raw != short && strings.Contains(lowText, strings.ToLower(raw)) {
			errs = append(errs, "internal_annotation_leak: "+raw)
		}
		if !strings.Contains(lowText, strings.ToLower(short)) {
			warns = append(warns, "keyword_missing: "+short)
			continue
		}
		// 用户补过真实素材 → 可以当经历写，放行。
		if userHasMaterial(short, answers, userText) {
			continue
		}
		// r101：用户确认/默认采用的项目锚点描述 → 该词写在这条描述里是允许的。
		if b := strings.TrimSpace(allowedBullets[normalizeKeywordTerm(short)]); b != "" {
			if strings.Contains(strings.ToLower(text), strings.ToLower(b)) {
				continue
			}
		}
		for _, seg := range keywordSegments(text) {
			if !strings.Contains(strings.ToLower(seg), strings.ToLower(short)) {
				continue
			}
			if allowedGenericLine(seg, short) {
				continue
			}
			errs = append(errs, "keyword_overclaim: "+short+" in: "+strings.TrimSpace(seg))
			break
		}
	}
	// profile name
	name := str(strMap(resume["header"])["name"])
	if strings.TrimSpace(name) != strings.TrimSpace(prof.Name) {
		warns = append(warns, "header name != profile.name")
	}
	validation["warnings"] = warns
	validation["errors"] = errs
	if len(errs) > 0 {
		return validation, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return validation, nil
}

// inputEducationUnits 输入单元中 education 段的有效条数（只看非空文本）。
func inputEducationUnits(units []Unit) int {
	n := 0
	for _, u := range units {
		if strings.EqualFold(strings.TrimSpace(u.Section), "education") && strings.TrimSpace(u.Text) != "" {
			n++
		}
	}
	return n
}

// resumeEducationEntries 输出 resume 中真正有内容的教育条目数。
// 只认 type/id = education 的 section（与 renderResumeText / 模板一致，不按标题语言猜）；
// 条目必须有 institution/credential/period 或 details 之一，空壳不算保留。
func resumeEducationEntries(resumeAny any) int {
	r := strMap(resumeAny)
	if len(r) == 0 {
		return 0
	}
	n := 0
	for _, sec := range arr(r["sections"]) {
		s := strMap(sec)
		typ := strings.ToLower(strings.TrimSpace(str(s["type"])))
		id := strings.ToLower(strings.TrimSpace(str(s["id"])))
		if typ != "education" && id != "education" {
			continue
		}
		for _, e := range arr(s["entries"]) {
			em := strMap(e)
			head := strings.TrimSpace(str(em["institution"]) + str(em["credential"]) + str(em["period"]))
			if head != "" || len(arr(em["details"])) > 0 {
				n++
			}
		}
	}
	return n
}

// p2EducationDropped 硬规则命中：输入有 education 单元，输出 0 条教育经历。
func p2EducationDropped(out map[string]any, units []Unit) bool {
	return inputEducationUnits(units) > 0 && resumeEducationEntries(out["resume"]) == 0
}

func collectSrc(v any, out map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if k == "src" {
				for _, s := range arr(val) {
					out[str(s)] = true
				}
			}
			collectSrc(val, out)
		}
	case []any:
		for _, it := range x {
			collectSrc(it, out)
		}
	}
}

func renderResumeText(resumeAny any) string {
	r := strMap(resumeAny)
	if r == nil {
		return ""
	}
	var b strings.Builder
	header := strMap(r["header"])
	name := str(header["name"])
	if name != "" {
		b.WriteString(name + "\n")
	}
	if hl := strMap(header["headline"]); hl != nil {
		if t := str(hl["text"]); t != "" {
			b.WriteString(t + "\n")
		}
	}
	var contacts []string
	for _, c := range arr(header["contacts"]) {
		m := strMap(c)
		if v := str(m["value"]); v != "" {
			contacts = append(contacts, v)
		}
	}
	for _, l := range arr(header["links"]) {
		m := strMap(l)
		if u := str(m["url"]); u != "" {
			contacts = append(contacts, u)
		}
	}
	if len(contacts) > 0 {
		b.WriteString(strings.Join(contacts, " · ") + "\n")
	}
	for _, sec := range arr(r["sections"]) {
		s := strMap(sec)
		title := str(s["title"])
		if title != "" {
			b.WriteString("\n" + title + "\n")
		}
		switch str(s["type"]) {
		case "paragraphs", "bullets", "list", "text":
			for _, it := range arr(s["items"]) {
				t := str(strMap(it)["text"])
				if t == "" {
					continue
				}
				if str(s["type"]) == "bullets" || str(s["type"]) == "list" {
					b.WriteString("- " + t + "\n")
				} else {
					b.WriteString(t + "\n")
				}
			}
		case "skills":
			for _, g := range arr(s["groups"]) {
				gm := strMap(g)
				var items []string
				for _, it := range arr(gm["items"]) {
					// r66-qa：variant P2 的 groups[].items 是纯字符串（review P2 是 {text} 对象）；
					// 旧实现只取 strMap(it)["text"]，字符串项全被渲染成空串，整行变成 " ·  ·  ·"。
					if sv, ok := it.(string); ok {
						if t := strings.TrimSpace(sv); t != "" {
							items = append(items, t)
						}
						continue
					}
					if t := strings.TrimSpace(str(strMap(it)["text"])); t != "" {
						items = append(items, t)
					}
				}
				if len(items) == 0 {
					continue
				}
				if label := str(gm["label"]); label != "" {
					b.WriteString(label + ": " + strings.Join(items, " · ") + "\n")
				} else {
					b.WriteString(strings.Join(items, " · ") + "\n")
				}
			}
		case "experience":
			for _, e := range arr(s["entries"]) {
				em := strMap(e)
				line := strings.TrimSpace(strings.Join([]string{str(em["organization"]), str(em["role"]), str(em["period"])}, " · "))
				if line != "" {
					b.WriteString(line + "\n")
				}
				for _, sm := range arr(em["summary"]) {
					if t := str(strMap(sm)["text"]); t != "" {
						b.WriteString(t + "\n")
					}
				}
				for _, bu := range arr(em["bullets"]) {
					if t := str(strMap(bu)["text"]); t != "" {
						b.WriteString("- " + t + "\n")
					}
				}
			}
		case "education":
			for _, e := range arr(s["entries"]) {
				em := strMap(e)
				// r66-qa：review P2 用 institution/credential，variant P2（flat→resume）用
				// organization/role；旧实现只读前者，variant 教育行渲染成 " ·  · 2027"。
				institution := str(em["institution"])
				if institution == "" {
					institution = str(em["organization"])
				}
				credential := str(em["credential"])
				if credential == "" {
					credential = str(em["role"])
				}
				period := str(em["period"])
				if period == "" {
					period = str(em["dates"])
				}
				line := strings.TrimSpace(strings.Join([]string{institution, credential, period}, " · "))
				if line != "" {
					b.WriteString(line + "\n")
				}
				for _, d := range arr(em["details"]) {
					if t := str(strMap(d)["text"]); t != "" {
						b.WriteString(t + "\n")
					}
				}
			}
		case "projects":
			// P2 的 projects 与 experience 同为 entries（organization/role/period + summary/bullets）；
			// 早期 renderResumeText 漏了这个 case，导致 API full_text / iOS 结果页看不到项目经历
			// （PDF/DOCX 导出正常）。r18 修复，不改变模型输出。
			for _, e := range arr(s["entries"]) {
				em := strMap(e)
				line := strings.TrimSpace(strings.Join([]string{str(em["organization"]), str(em["role"]), str(em["period"])}, " · "))
				if line != "" {
					b.WriteString(line + "\n")
				}
				for _, sm := range arr(em["summary"]) {
					if t := str(strMap(sm)["text"]); t != "" {
						b.WriteString(t + "\n")
					}
				}
				for _, bu := range arr(em["bullets"]) {
					if t := str(strMap(bu)["text"]); t != "" {
						b.WriteString("- " + t + "\n")
					}
				}
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func (s *Service) RewritePublic(accountID, id string) (map[string]any, error) {
	w, err := s.GetRewrite(accountID, id)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"rewrite_id": w.ID, "status": w.Status, "new_history_id": w.NewHistoryID,
		"prompt_version": w.PromptVersion,
		"template_id":    w.TemplateID, "error": w.Error, "error_code": w.ErrorCode, "error_detail": w.ErrorDetail,
		"retryable": w.Status == "failed", "stale": w.Stale == 1, "applied_count": w.AppliedCount,
		"skipped_count": w.SkippedCount, "quota_counted": w.QuotaCounted == 1,
		// r18：最终简历语言（报告语言在 review 上；这里只下发简历语言便于结果页标注）。
		"resume_language": orStr(w.OutputLanguage, LangEnglish),
		// r68：页数/压缩结果对 App 可见（失败/处理中也有默认值）。
		"over_length": false, "target_pages": 2, "actual_pages": 0,
		"condense_attempts": w.CondenseAttempts, "condense_ratio": w.CondenseRatio,
		"condense_ratio_pct": int(math.Round(w.CondenseRatio * 100)), "condensed_history_id": w.CondensedHistoryID,
	}
	if strings.TrimSpace(w.P2OutputJSON) == "" {
		return out, nil
	}
	raw, err := parseJSONObjectRequired(w.P2OutputJSON, requiredP2Keys)
	if err != nil {
		return out, nil
	}
	out["resume"] = raw["resume"]
	out["applied_operations"] = raw["applied_operations"]
	out["dropped_units"] = raw["dropped_units"]
	out["polish_log"] = raw["polish_log"]
	out["changes_summary"] = raw["changes_summary"]
	out["warnings"] = raw["warnings"]
	out["language"] = raw["language"]
	out["full_text"] = renderResumeText(raw["resume"])
	if strings.TrimSpace(w.ValidationJSON) != "" {
		if v, verr := parseJSONObject(w.ValidationJSON); verr == nil {
			out["validation"] = v
			out["number_warnings"] = v["number_warnings"]
			for _, k := range []string{"over_length", "target_pages", "actual_pages", "condense_attempts", "condense_ratio", "condense_ratio_pct", "condensed_history_id"} {
				if val, ok := v[k]; ok {
					out[k] = val
				}
			}
		}
	}
	return out, nil
}

// appendP2Warning 把后端生成的 warning 追加进 P2 输出（不改动模型原始其它字段）。
func appendP2Warning(out map[string]any, w map[string]any) {
	ws, _ := out["warnings"].([]any)
	out["warnings"] = append(ws, w)
}

// bareNoEvidenceTerms P1 的禁用词原始串 → 去注解的裸词（r98：只给模型/校验用裸词）。
func bareNoEvidenceTerms(kp map[string]any) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range arr(kp["terms_not_to_claim_without_evidence"]) {
		short := noEvidenceShortTerm(str(t))
		if short == "" {
			continue
		}
		k := normalizeKeywordTerm(short)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, short)
	}
	return out
}

// userHasMaterial 用户是否给这个词补过真实素材（答案或自由文本里出现过）。
func userHasMaterial(term string, answers []map[string]any, userText map[string]string) bool {
	tl := strings.ToLower(strings.TrimSpace(term))
	if tl == "" {
		return false
	}
	for _, a := range answers {
		if strings.Contains(strings.ToLower(str(a["answer"])), tl) {
			return true
		}
	}
	for _, v := range userText {
		if strings.Contains(strings.ToLower(v), tl) {
			return true
		}
	}
	return false
}
