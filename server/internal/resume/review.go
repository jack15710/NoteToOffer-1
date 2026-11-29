package resume

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/jsonout"
	"pivotpath/server/internal/llm"
)

type Review struct {
	ID               string
	AccountID        string
	SnapshotID       string
	ResumeHash       string
	Mode             string
	TargetRole       string
	CompanyName      string
	JDText           string
	JDHash           string
	JDSource         string
	Kind             string
	CandidateContext string
	OutputLanguage   string // legacy：旧客户端/旧行兼容（= 最终产物语言）
	ReportLanguage   string // r18：五席意见/findings/questions 语言（zh|en）
	ResumeLanguage   string // r18：最终简历语言（当前 en）
	MergeSessionID   string
	UnitsJSON        string
	P1Output         string
	DerivedJSON      string
	ValidationJSON   string
	ScoreJSON        string
	Status           string
	PromptVersion    string
	Model            string
	Error            string
	ErrorCode        string
	ErrorDetail      string
	QuotaCounted     int
	CostUSD          float64
	CreatedAt        string
	CompletedAt      string
}

// ReviewInput POST /api/resume/reviews 的业务字段（r18 增加两个语言字段）。
type ReviewInput struct {
	TargetRole       string
	CompanyName      string
	JDText           string
	CandidateContext string
	MergeSessionID   string
	Kind             string
	ReportLanguage   string
	ResumeLanguage   string
	OutputLanguage   string // legacy
	// r43b：相似确认 + 幂等键（同 key 重放返回同一 run；确认后才扣额建 run）。
	ConfirmSimilar bool
	IdempotencyKey string
}

// ReportLang 归一化后的报告语言；旧行为空时回退 output_language。
func (r *Review) ReportLang() string {
	report, _, _ := NormalizeLanguages(r.ReportLanguage, r.ResumeLanguage, r.OutputLanguage)
	return report
}

// ResumeLang 归一化后的最终简历语言；旧行为空时回退 output_language。
func (r *Review) ResumeLang() string {
	_, resume, _ := NormalizeLanguages(r.ReportLanguage, r.ResumeLanguage, r.OutputLanguage)
	return resume
}

var requiredP1Keys = []string{"schema_version", "input_status", "job_description_basis", "context", "panel",
	"job_requirements", "requirement_alignment", "expert_assessments", "consolidated_findings",
	"candidate_questions", "revision_operations", "keyword_plan", "structure_recommendations",
	"do_not_change", "scorecard", "synthesis", "limitations"}

// requiredP2Keys P2 真正「没有它就没法交付」的顶层字段——只有 resume。
// schema_version/status/language 属于元数据，缺了不值得再花一次 30k tokens 重发；
// 结构瑕疵一律先走修复梯子（jsonout），修不好才由调用方决定重发。
var requiredP2Keys = []string{"resume"}

var reAnyID = regexp.MustCompile(`\b([EJQMRF]\d{3})\b`)

// CreateReview 先落 queued（等待页 404 修复），再异步跑 P1。
//
// r18：语言拆分为 report_language（报告）/ resume_language（最终简历），
// 旧 output_language 仅作为缺省回退；写库时 output_language 写 resume 语言（兼容旧读法）。
//
// r43b：本函数保持旧语义（不做相似确认、不做幂等），供内部/旧调用方使用；
// HTTP 主流程用 CreateReviewGuarded（相似确认 + idempotency_key）。
func (s *Service) CreateReview(accountID string, sn *Snapshot, in ReviewInput) (*Review, error) {
	return s.createReview(accountID, sn, in)
}

// CreateReviewGuarded r43b：相似确认闸（扣额之前）+ idempotency 重放。
//
//   - 同 (account_id, idempotency_key) 已有 run → 直接返回该 run（不再扣额）；
//   - !confirm_similar 且命中 exact/≥0.85 → 返回 (nil, similar, nil)，不扣额、不建 run；
//   - 否则走 createReview（扣额 + 建 run + 异步 P1）。
func (s *Service) CreateReviewGuarded(accountID string, sn *Snapshot, in ReviewInput) (*Review, *SimilarInfo, error) {
	if key := strings.TrimSpace(in.IdempotencyKey); key != "" {
		if r, err := s.GetReviewByIdempotencyKey(accountID, key); err == nil && r != nil {
			return r, nil, nil
		}
	}
	if !in.ConfirmSimilar && sn != nil {
		if sim := s.FindSimilarResume(accountID, sn.CleanedText); sim != nil {
			return nil, sim, nil
		}
	}
	rev, err := s.createReview(accountID, sn, in)
	return rev, nil, err
}

// GetReviewByIdempotencyKey 幂等重放查询（无行返回 nil,nil）。
func (s *Service) GetReviewByIdempotencyKey(accountID, key string) (*Review, error) {
	var id string
	err := s.DB.QueryRow(`SELECT id FROM review_runs WHERE account_id=? AND idempotency_key=? LIMIT 1`, accountID, key).Scan(&id)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return s.GetReview(accountID, id)
}

func (s *Service) createReview(accountID string, sn *Snapshot, in ReviewInput) (*Review, error) {
	if strings.TrimSpace(in.TargetRole) == "" {
		return nil, errf("target_role required")
	}
	if in.Kind == "" {
		in.Kind = "full"
	}
	reportLang, resumeLang, legacyOut, lerr := ValidateLanguageContract(in.ReportLanguage, in.ResumeLanguage, in.OutputLanguage)
	if lerr != nil {
		return nil, lerr
	}
	// r52a：调模型前拦截语言不匹配（不翻译；en 允许少量 CJK，zh 要求 ≥30%）。
	if err := ValidateInputLanguage(sn.CleanedText, resumeLang); err != nil {
		return nil, err
	}
	rid := newID("rv_")
	now := nowISO()
	unitsJSON := marshal(sn.Units)
	// r11：唯一配额入口（cap 来自 quota.<tier>.<feature>_*，不再在这里写死 13/1/402）。
	// r20：完整评审在月/终身额度用尽后回退 review_single 购买产生的 review_pack 次数；
	// quota_counted=2 标记“本次扣的是单次包”，失败退款走 RefundReviewPack。
	// r118：快速对齐（kind=align）走同一套评审流程，但扣"对齐"权益而不是评审次数。
	feature := entitlements.FeatureReview
	switch in.Kind {
	case "diag":
		feature = entitlements.FeatureDiag
	case "align":
		feature = entitlements.FeatureAlign
	}
	quotaCounted := 1
	if feature == entitlements.FeatureReview {
		_, source, cerr := s.ent().ConsumeReview(accountID, rid)
		if cerr != nil {
			return nil, cerr
		}
		if source == "review_pack" {
			quotaCounted = 2
		}
	} else if _, err := s.ent().Consume(accountID, feature, rid); err != nil {
		return nil, err
	}
	idempotencyKey := strings.TrimSpace(in.IdempotencyKey)
	_, err := s.DB.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,company_name,jd_text,jd_hash,jd_source,
		kind,candidate_context,output_language,report_language,resume_language,merge_session_id,units_json,status,prompt_version,quota_counted,idempotency_key,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		rid, accountID, sn.ID, hashText(sn.CleanedText), "professional", strings.TrimSpace(in.TargetRole),
		strings.TrimSpace(in.CompanyName), strings.TrimSpace(in.JDText), hashText(in.JDText), "", in.Kind, strings.TrimSpace(in.CandidateContext),
		legacyOut, reportLang, resumeLang, in.MergeSessionID, unitsJSON, "queued", s.promptVersionID(P1SlotForLanguage(resumeLang)), quotaCounted, idempotencyKey, now)
	if err != nil {
		// r43b：并发同 key → 唯一索引冲突：退回已有 run（本次未扣额，先把刚扣的退掉）。
		if idempotencyKey != "" {
			if existing, qerr := s.GetReviewByIdempotencyKey(accountID, idempotencyKey); qerr == nil && existing != nil {
				if quotaCounted == 2 {
					s.ent().RefundReviewPack(accountID, rid)
				} else {
					s.ent().Refund(accountID, feature, rid)
				}
				return existing, nil
			}
		}
		if quotaCounted == 2 {
			s.ent().RefundReviewPack(accountID, rid)
		} else {
			s.ent().Refund(accountID, feature, rid)
		}
		return nil, err
	}
	if in.MergeSessionID != "" {
		_, _ = s.DB.Exec(`UPDATE merge_sessions SET review_id=? WHERE id=? AND account_id=?`, rid, in.MergeSessionID, accountID)
	}
	// 埋点：P1 真实入队成功才记（含 diag；上面任何失败都已 return，不记 started）。
	tier, _ := s.Tier(accountID)
	s.emit("review_started", accountID, map[string]any{
		"review_id":   rid,
		"target_role": capRunes(strings.TrimSpace(in.TargetRole), 64),
		"tier":        tier,
		"kind":        enumProp(in.Kind, "full"),
		"jd_chars":    len([]rune(strings.TrimSpace(in.JDText))),
	})
	go s.RunReview(rid)
	return s.GetReview(accountID, rid)
}

type GateError struct {
	Code string
	Msg  string
}

func (e *GateError) Error() string { return e.Msg }

func hashText(s string) string {
	h := sha256Hex(s)
	return h
}

func (s *Service) GetReview(accountID, id string) (*Review, error) {
	var r Review
	err := s.DB.QueryRow(`SELECT id,account_id,snapshot_id,resume_hash,mode,target_role,company_name,jd_text,jd_hash,jd_source,kind,
		candidate_context,output_language,report_language,resume_language,merge_session_id,units_json,p1_output,derived_json,validation_json,score_json,
		status,prompt_version,model,error,COALESCE(error_code,''),COALESCE(error_detail,''),quota_counted,cost_usd,created_at,completed_at
		FROM review_runs WHERE id=? AND account_id=?`, id, accountID).
		Scan(&r.ID, &r.AccountID, &r.SnapshotID, &r.ResumeHash, &r.Mode, &r.TargetRole, &r.CompanyName, &r.JDText, &r.JDHash, &r.JDSource, &r.Kind,
			&r.CandidateContext, &r.OutputLanguage, &r.ReportLanguage, &r.ResumeLanguage, &r.MergeSessionID, &r.UnitsJSON, &r.P1Output, &r.DerivedJSON, &r.ValidationJSON, &r.ScoreJSON,
			&r.Status, &r.PromptVersion, &r.Model, &r.Error, &r.ErrorCode, &r.ErrorDetail, &r.QuotaCounted, &r.CostUSD, &r.CreatedAt, &r.CompletedAt)
	if err != nil {
		return nil, err
	}
	// 旧行（r17 及以前）两列为空：读取时回退 output_language，调用方不用分支。
	r.ReportLanguage, r.ResumeLanguage, _ = NormalizeLanguages(r.ReportLanguage, r.ResumeLanguage, r.OutputLanguage)
	return &r, nil
}

func (s *Service) RunReview(id string) {
	var r Review
	err := s.DB.QueryRow(`SELECT id,account_id,snapshot_id,target_role,company_name,jd_text,kind,candidate_context,output_language,
		report_language,resume_language,merge_session_id,quota_counted,created_at FROM review_runs WHERE id=?`, id).
		Scan(&r.ID, &r.AccountID, &r.SnapshotID, &r.TargetRole, &r.CompanyName, &r.JDText, &r.Kind, &r.CandidateContext, &r.OutputLanguage,
			&r.ReportLanguage, &r.ResumeLanguage, &r.MergeSessionID, &r.QuotaCounted, &r.CreatedAt)
	if err != nil {
		return
	}
	r.ReportLanguage, r.ResumeLanguage, _ = NormalizeLanguages(r.ReportLanguage, r.ResumeLanguage, r.OutputLanguage)
	_, _ = s.DB.Exec(`UPDATE review_runs SET status='running' WHERE id=?`, id)
	failEx := func(code, human, detail string) {
		_, _ = s.DB.Exec(`UPDATE review_runs SET status='failed', error=?, error_code=?, error_detail=?, completed_at=? WHERE id=?`,
			human, code, detail, nowISO(), id)
		if r.QuotaCounted == 2 {
			s.ent().RefundReviewPack(r.AccountID, id) // 失败退单次包次数（幂等）
		} else if r.QuotaCounted == 1 {
			feature := entitlements.FeatureReview
			switch r.Kind {
			case "diag":
				feature = entitlements.FeatureDiag
			case "align":
				feature = entitlements.FeatureAlign
			}
			s.ent().Refund(r.AccountID, feature, id) // 失败退配额（幂等）
		}
		// 埋点：真实失败（error_code 为稳定枚举，不含模型/供应商原文）。
		// 埋点沿用历史低阶枚举（仪表盘兼容）；API/DB 的 error_code 用稳定大写下述 code。
		s.emit("review_failed", r.AccountID, map[string]any{
			"review_id": id, "error_code": legacyReviewEventCode(code), "kind": r.Kind,
		})
		log.Printf("[resume] review %s failed code=%s human=%q detail=%q", id, code, human, detail)
	}
	fail := func(msg string) { failEx(classifyFailText(msg), msg, msg) }
	sn, err := s.GetSnapshot(r.AccountID, r.SnapshotID)
	if err != nil {
		fail("snapshot not found: " + err.Error())
		return
	}
	brag := ""
	if r.MergeSessionID != "" {
		_ = s.DB.QueryRow(`SELECT context_text FROM merge_sessions WHERE id=? AND account_id=?`, r.MergeSessionID, r.AccountID).Scan(&brag)
		log.Printf("[resume] review %s merge_session=%s b001_chars=%d b001_tokens_est=%d（P1 注入 B001）",
			id, r.MergeSessionID, len([]rune(brag)), estimateTokens(brag))
	}
	p1Slot := P1SlotForLanguage(r.ResumeLang())
	promptVer := s.promptVersionID(p1Slot)
	prompt := s.BuildP1InputForLanguage(sn, r.TargetRole, r.CompanyName, r.JDText, r.CandidateContext, brag, r.ReportLang(), r.ResumeLang())
	// r11：P1 预算热读（输入硬上限截断 + 输出 max_tokens），不再写死 80000。
	prompt = s.capInputPrompt("P1", prompt, s.p1BudgetIn())
	p1Out := s.p1BudgetOut()
	log.Printf("[resume] P1 max_tokens=%d (config model.p1_budget_out) input_chars=%d budget_in=%d",
		p1Out, len([]rune(prompt)), s.p1BudgetIn())
	// 流式纪律（用户拍板）：P1 不设总超时。只要模型持续有字节返回就永不超时；
	// 只有 LLM 层「连续 60s 没有任何字节」才判失败（streamIdleTimeout + idleWatchdogReader）。
	ctx := context.Background()
	// r107：流式字符计数 —— 评审进行中前端显示「评审团已讨论 N 字」。
	ctx, p1Chars := llm.WithCharsCounter(ctx)
	s.progressStart(id, p1Chars)
	defer s.progressStop(id)
	p1Started := time.Now()
	log.Printf("[resume] review %s p1_start slot=%s kind=%s input_chars=%d", id, p1Slot, r.Kind, len([]rune(prompt)))
	var raw map[string]any
	var derived, validation, score map[string]any
	var resp llm.Resp
	lastCode := FailLLMError
	var lastErr error
	var lastDetail string
	usedSalvage := false
	const maxAttempts = 3
	attempts := 0
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		attempts = attempt
		p := prompt
		temp := 0.25
		if attempt > 1 {
			// r46a：第 2/3 次用更短输出约束（不删顶层键），temperature=0.2。
			p += p1CompactHint(attempt)
			temp = 0.2
		}
		rsp, cerr := s.LLM.CompleteText(ctx, r.AccountID, p1Slot, "", p, p1Out, temp)
		if cerr != nil {
			lastErr, lastCode = cerr, classifyLLMErr(cerr)
			truncated := false
			var te *llm.TruncatedError
			if errors.As(cerr, &te) {
				truncated = true
				lastDetail = fmt.Sprintf("attempt=%d/%d truncated have=%d max=%d err=%v", attempt, maxAttempts, te.Have, te.Max, cerr)
				if cand, ok := salvageJSONObject(te.Partial); ok {
					if dv, va, sc, ve := validateAndDerive(cand, sn.Units); ve == nil {
						raw, derived, validation, score = cand, dv, va, sc
						usedSalvage = true
						resp = llm.Resp{Text: marshal(cand), Provider: rsp.Provider, Model: rsp.Model, FinishReason: "length", Fallback: rsp.Fallback}
						log.Printf("[resume] review %s P1 salvaged truncated partial attempt=%d keys=%d", id, attempt, len(cand))
						break
					} else {
						// 主因仍是截断；校验失败只进详情（error_code 保持 LLM_TRUNCATED）。
						lastErr = ve
						lastDetail += "; salvage validate: " + ve.Error()
					}
				}
			} else {
				lastDetail = fmt.Sprintf("attempt=%d/%d err=%v", attempt, maxAttempts, cerr)
			}
			log.Printf("[resume] review %s P1 attempt=%d/%d slot=%s provider=%s model=%s finish=%s tokens_out=%d output_chars=%d truncated=%v err=%v",
				id, attempt, maxAttempts, p1Slot, rsp.Provider, rsp.Model, rsp.FinishReason, rsp.TokensOut, len([]rune(rsp.Text)), truncated, cerr)
			continue
		}
		resp = rsp
		// r61：解析走修复梯子（严格→结构修复→宽容→必需字段提取）。
		// 只有「重要字段确实拿不到」才重发；能修就不花第二次 LLM 的钱。
		raw2, jrep, perr := parseJSONObjectDetailed(rsp.Text, requiredP1Keys)
		if perr != nil {
			// r46a：坏 JSON 先安全 salvage（只补齐容器/丢半个字段，不伪造），仍走业务校验。
			if cand, ok := salvageJSONObject(rsp.Text); ok {
				raw2, perr, usedSalvage = cand, nil, true
				jrep.NeedRetry = false // salvage 结果仍由 validateAndDerive 把闸
			}
		}
		if perr != nil {
			lastErr, lastCode = perr, FailLLMInvalidJSON
			lastDetail = fmt.Sprintf("attempt=%d/%d parse=%v out=%d tail=%q", attempt, maxAttempts, perr, len([]rune(rsp.Text)), tailRunes(rsp.Text, 120))
			log.Printf("[resume] review %s P1 attempt=%d/%d slot=%s provider=%s model=%s finish=%s tokens_out=%d output_chars=%d truncated=%v err=%v",
				id, attempt, maxAttempts, p1Slot, rsp.Provider, rsp.Model, rsp.FinishReason, rsp.TokensOut, len([]rune(rsp.Text)), rsp.FinishReason == "length", perr)
			continue
		}
		if jrep.NeedRetry {
			// 修复后仍缺必需字段 = 严重缺数据，这时重发才有意义。
			lastErr = fmt.Errorf("缺少必需字段: %s", strings.Join(jrep.Missing, ","))
			lastCode = FailLLMInvalidJSON
			lastDetail = fmt.Sprintf("attempt=%d/%d missing=%v level=%s", attempt, maxAttempts, jrep.Missing, jrep.Level)
			log.Printf("[resume] review %s P1 attempt=%d/%d json repaired level=%s note=%s missing=%v need_retry=true → 重发",
				id, attempt, maxAttempts, jrep.Level, jrep.Note, jrep.Missing)
			continue
		}
		if jrep.Repaired {
			log.Printf("[resume] review %s P1 attempt=%d/%d json repaired level=%s note=%s missing=%v need_retry=false（接受，未重发）",
				id, attempt, maxAttempts, jrep.Level, jrep.Note, jrep.Missing)
		}
		dv, va, sc, ve := validateAndDerive(raw2, sn.Units)
		if ve != nil {
			lastErr, lastCode = ve, FailValidation
			lastDetail = fmt.Sprintf("attempt=%d/%d validate=%v keys=%d", attempt, maxAttempts, ve, len(raw2))
			log.Printf("[resume] review %s P1 attempt=%d/%d validate failed: %v", id, attempt, maxAttempts, ve)
			continue
		}
		raw, derived, validation, score = raw2, dv, va, sc
		break
	}
	if raw == nil {
		failEx(lastCode, humanReviewFail(lastCode), fmt.Sprintf("attempts=%d code=%s detail=%s err=%v", attempts, lastCode, lastDetail, lastErr))
		return
	}
	if usedSalvage {
		resp.Text = marshal(raw)
	}
	log.Printf("[resume] review %s p1_done elapsed_ms=%d attempts=%d salvage=%v tokens_in=%d tokens_out=%d",
		id, time.Since(p1Started).Milliseconds(), attempts, usedSalvage, resp.TokensIn, resp.TokensOut)
	if r.Kind == "diag" {
		// 体检不出修改卡（无 P2 入口）
		derived["operations"] = []any{}
		raw["revision_operations"] = []any{}
	}
	// r18：语言校验只进 validation（warning），不影响交付；报告语言比例 / replacement_text 中文残留。
	for k, v := range ValidateReviewLanguages(raw, r.ReportLang(), r.ResumeLang()) {
		validation[k] = v
	}
	// r18b：匿名机构校验（某高校/某公司/（虚构）不得被 P1 展开成具体校名/公司名）。
	if anon := ValidateAnonymizedOperations(raw, sn.Units); len(anon) > 0 {
		validation["anonymized_entity_warnings"] = anon
		if ws, ok := validation["warnings"].([]string); ok {
			if len(anon) > 0 {
				validation["warnings"] = append(ws, "anonymized_entity_expanded: "+strings.Join(anon, "; "))
			}
		}
	}
	// 关键词（唯一来源）：P1 的 keyword_plan.terms_not_to_claim_without_evidence 原样存下，
	// GET review 下发给 App「补齐缺口」页；用户材料在 P2 开始前才用（不再做缺口推导/补句/覆盖率校验）。
	if terms := noEvidenceTermsFromP1(raw); len(terms) > 0 {
		derived["no_evidence_terms"] = terms
	}
	// r101：P1 的「项目锚点」关键词建议（每条含真实项目单元 ID + 可直接用的经历描述）。
	if sugg := arr(raw["keyword_suggestions"]); len(sugg) > 0 {
		derived["keyword_suggestions"] = sugg
	}
	// r108：模型可能漏词——用简历里最匹配的单元生成一条「模板草稿」补齐（纯本地，不调模型）。
	if terms := noEvidenceTermsFromP1(raw); len(terms) > 0 {
		existing := arr(derived["keyword_suggestions"])
		merged, added := fillMissingKeywordSuggestions(terms, sn.Units, existing, r.ResumeLang(), r.TargetRole)
		if added > 0 {
			derived["keyword_suggestions"] = merged
			log.Printf("[resume] review %s keyword_suggestions template-filled=%d（P1 漏词兜底）", id, added)
		}
	}
	// r69：SKU model_policy 指定的模型不可用 → 回落全局，validation 留证（requested/used/reason）。
	attachModelFallback(validation, resp)
	jdsrc, _ := strMap(raw["input_status"])["jd_source"].(string)
	_, err = s.DB.Exec(`UPDATE review_runs SET status='done', p1_output=?, derived_json=?, validation_json=?, score_json=?,
		jd_source=?, prompt_version=?, model=?, cost_usd=?, completed_at=? WHERE id=?`,
		string(resp.Text), marshal(derived), marshal(validation), marshal(score), jdsrc, promptVer,
		llm.RouteLabel(resp.Provider, resp.Model), resp.CostUSD, nowISO(), id)
	if err != nil {
		fail("落库失败: " + err.Error())
		return
	}
	// 埋点：P1 真实完成（含 diag）；diag 另记 diagnostic_completed（体检口径）。
	findingsN := len(arr(raw["consolidated_findings"]))
	opsN := len(arr(raw["revision_operations"]))
	if r.Kind == "diag" {
		opsN = 0 // 体检不出修改卡，与 derived.operations=[] 口径一致
	}
	s.emit("review_completed", r.AccountID, map[string]any{
		"review_id": id, "findings": findingsN, "ops": opsN,
		"duration_ms": eventDurationMS(r.CreatedAt), "jd_source": jdsrc, "kind": r.Kind,
	})
	if r.Kind == "diag" {
		s.emit("diagnostic_completed", r.AccountID, map[string]any{
			"review_id": id, "findings": findingsN,
		})
	}
	log.Printf("[resume] review %s done total_ms=%d (in=%d out=%d)", id, eventDurationMS(r.CreatedAt), resp.TokensIn, resp.TokensOut)
}

func (s *Service) ReviewPublic(accountID, id string) (map[string]any, error) {
	r, err := s.GetReview(accountID, id)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"review_id": r.ID, "status": r.Status, "kind": r.Kind, "jd_source": r.JDSource,
		"error": r.Error, "error_code": r.ErrorCode, "error_detail": r.ErrorDetail,
		"retryable": r.Status == "failed", "created_at": r.CreatedAt,
		// r18：语言拆分（报告中文 / 简历英文）；旧 output_language 继续下发兼容旧客户端。
		"output_language": r.OutputLanguage,
		"report_language": r.ReportLang(),
		"resume_language": r.ResumeLang(),
		// 本次评审实际使用的模型（provider/model；老 run 为空）。用于自查「结果和以前不一样」。
		"model": r.Model,
	}
	// r107：评审进行中下发已讨论字数（结束后不再下发）。
	if n := s.progressChars(r.ID); n >= 0 {
		out["progress_chars"] = n
	}
	if strings.TrimSpace(r.P1Output) == "" {
		return out, nil
	}
	raw, err := parseJSONObjectRequired(r.P1Output, requiredP1Keys)
	if err != nil {
		return out, nil
	}
	derived := map[string]any{}
	_ = json.Unmarshal([]byte(r.DerivedJSON), &derived)
	// 关键词（唯一来源）不是当前校验器能重算的：先留一份，重算 derived 后原样放回。
	storedTerms, storedMaterials := derived["no_evidence_terms"], derived["no_evidence_materials"]
	storedBullets := derived["no_evidence_bullets"]
	storedSuggestions := derived["keyword_suggestions"]
	score := map[string]any{}
	_ = json.Unmarshal([]byte(r.ScoreJSON), &score)
	// 用当前校验器重算（隐藏/派生/分数随代码修复即时生效，不必重跑 P1）
	if sn, serr := s.GetSnapshot(accountID, r.SnapshotID); serr == nil {
		if dv, _, sc2, derr := validateAndDerive(raw, sn.Units); derr == nil {
			derived, score = dv, sc2
		}
	}
	if storedTerms != nil {
		derived["no_evidence_terms"] = storedTerms
	}
	if storedMaterials != nil {
		derived["no_evidence_materials"] = storedMaterials
	}
	if storedBullets != nil {
		derived["no_evidence_bullets"] = storedBullets
	}
	if storedSuggestions != nil {
		derived["keyword_suggestions"] = storedSuggestions
	}
	if r.Kind == "diag" {
		derived["operations"] = []any{}
	}
	sc, _ := raw["scorecard"].(map[string]any)
	if sc == nil {
		sc = map[string]any{}
	}
	for k, v := range score {
		sc[k] = v
	}
	for _, k := range []string{"panel", "expert_assessments", "consolidated_findings", "candidate_questions",
		"keyword_plan", "structure_recommendations", "synthesis", "input_status", "job_description_basis"} {
		out[k] = raw[k]
	}
	out["findings"] = derived["findings"]
	out["questions"] = derived["questions"]
	out["revision_operations"] = derived["operations"]
	// 关键词（唯一来源 = P1 keyword_plan.terms_not_to_claim_without_evidence，原样下发给 App）。
	terms := []any{}
	if v := derived["no_evidence_terms"]; v != nil {
		terms = arr(v)
	}
	out["no_evidence_terms"] = terms
	// r102：项目选择器的候选（只取可承载关键词的经历/项目单元，带上可选标签）。
	if sn, serr := s.GetSnapshot(accountID, r.SnapshotID); serr == nil {
		out["anchor_units"] = anchorUnits(sn.Units)
	}
	// r101：项目锚点建议 + 用户确认/弃用状态（前端补齐缺口页用）
	out["keyword_suggestions"] = arr(derived["keyword_suggestions"])
	out["no_evidence_bullets"] = derived["no_evidence_bullets"]
	materials := map[string]any{}
	if v := derived["no_evidence_materials"]; v != nil {
		materials = strMap(v)
		if materials == nil {
			materials = map[string]any{}
		}
	}
	out["no_evidence_materials"] = materials
	out["scorecard"] = sc
	out["preprocessing_notes"] = reviewNotes(s, r.SnapshotID, accountID)
	out["merge_session_id"] = r.MergeSessionID
	out["brag_context_used"] = r.MergeSessionID != ""
	if r.MergeSessionID != "" {
		var ctx string
		_ = s.DB.QueryRow(`SELECT context_text FROM merge_sessions WHERE id=? AND account_id=?`, r.MergeSessionID, accountID).Scan(&ctx)
		out["brag_context_chars"] = len([]rune(ctx))
		out["brag_context_tokens_estimated"] = estimateTokens(ctx)
	}
	prof, _ := s.GetProfile(accountID)
	out["profile"] = prof
	return out, nil
}

func reviewNotes(s *Service, snapshotID, accountID string) string {
	var notes string
	_ = s.DB.QueryRow(`SELECT preprocessing_notes FROM resume_snapshots WHERE id=? AND account_id=?`, snapshotID, accountID).Scan(&notes)
	return notes
}

// parseJSONObject 解析模型输出的 JSON 对象（r61：统一走 jsonout 的修复梯子）。
//
// 纪律（用户口径）：不要一解析失败就重发模型——先确定性结构修复，再宽容解析，
// 最后按必需字段宽提取；只有重要字段确实拿不到时才由调用方重发。
func parseJSONObject(text string) (map[string]any, error) {
	return parseJSONObjectRequired(text, nil)
}

// parseJSONObjectRequired 同上，但带业务必需字段：返回的 Report 里 Missing/NeedRetry
// 明确告诉调用方「值不值得重发」。
func parseJSONObjectRequired(text string, required []string) (map[string]any, error) {
	m, rep, err := jsonout.Parse(text, required)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, capRunes(text, 200))
	}
	if rep.Level != jsonout.LevelStrict {
		log.Printf("[resume] json 修复 level=%s note=%s missing=%v", rep.Level, rep.Note, rep.Missing)
	}
	return m, nil
}

// parseJSONObjectDetailed 返回修复报告（P1 用它决定「能否不重发」）。
func parseJSONObjectDetailed(text string, required []string) (map[string]any, jsonout.Report, error) {
	return jsonout.Parse(text, required)
}

// decodeMergedObjects 把文本里的多个顶层 JSON 对象合并成一个 map。
//   - 只处理顶层 `{...}`（字符串内的括号/转义不计入深度），对象之间可以有空白/逗号/散文；
//   - 合并规则：先出现的键优先；值都是对象时递归补缺；数组/标量不覆盖（避免把后半段
//     的局部内容当成权威值）；
//   - 至少解析出一个对象才算成功（坏片段忽略，交给业务校验兜底）。
func decodeMergedObjects(t string) (map[string]any, error) {
	spans := splitTopLevelJSONObjects(t)
	if len(spans) == 0 {
		return nil, fmt.Errorf("no top-level JSON object")
	}
	merged := map[string]any{}
	ok := 0
	var firstErr error
	for _, span := range spans {
		var m map[string]any
		if err := json.Unmarshal([]byte(span), &m); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		ok++
		mergeJSONObject(merged, m)
	}
	if ok == 0 {
		if firstErr == nil {
			firstErr = fmt.Errorf("no parseable JSON object")
		}
		return nil, firstErr
	}
	return merged, nil
}

// splitTopLevelJSONObjects 提取文本中所有顶层 `{...}` 片段（深度 0 起始/结束）。
func splitTopLevelJSONObjects(t string) []string {
	out := []string{}
	depth, start := 0, -1
	inStr, esc := false, false
	for i := 0; i < len(t); i++ {
		c := t[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			switch c {
			case '\\':
				esc = true
			case '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			if depth == 0 {
				start = i
			}
			depth++
		case '}':
			if depth > 0 {
				depth--
				if depth == 0 && start >= 0 {
					out = append(out, t[start:i+1])
					start = -1
				}
			}
		}
	}
	return out
}

// mergeJSONObject 把 src 合并进 dst：缺失键补入，嵌套对象递归补缺，已有值不覆盖。
func mergeJSONObject(dst, src map[string]any) {
	for k, v := range src {
		cur, exists := dst[k]
		if !exists {
			dst[k] = v
			continue
		}
		dm, ok1 := cur.(map[string]any)
		sm, ok2 := v.(map[string]any)
		if ok1 && ok2 {
			mergeJSONObject(dm, sm)
		}
	}
}

var (
	reTrailingComma = regexp.MustCompile(`,\s*([}\]])`)
	reEmptyValue    = regexp.MustCompile(`:\s*([}\]])`)
)

func sanitizeJSON(s string) string {
	// 去控制字符（保留 \n\t）
	var b strings.Builder
	for _, r := range s {
		if r < 32 && r != '\n' && r != '\t' && r != '\r' {
			continue
		}
		b.WriteRune(r)
	}
	s = b.String()
	s = reTrailingComma.ReplaceAllString(s, "$1")
	s = reEmptyValue.ReplaceAllString(s, ": null")
	return s
}

func strMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}
func arr(v any) []any {
	if a, ok := v.([]any); ok {
		return a
	}
	return nil
}
func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
func num(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case int:
		return float64(x), true
	}
	return 0, false
}

func unitByID(units []Unit, id string) (Unit, bool) {
	for _, u := range units {
		if u.ID == id {
			return u, true
		}
	}
	return Unit{}, false
}

func firstWords(s string, n int) string {
	f := strings.Fields(strings.ToLower(s))
	if len(f) > n {
		f = f[:n]
	}
	// 去掉常见标点便于比较
	out := make([]string, len(f))
	for i, w := range f {
		out[i] = strings.Trim(w, ".,;:!?()[]{}|·•-–—\"'")
	}
	return strings.Join(out, " ")
}

// normalizeHead 去掉空白与常见标点，便于中英文前缀比较。
func normalizeHead(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r == ' ' || r == '\t' || r == '\n' {
			continue
		}
		if strings.ContainsRune(".,;:!?()[]{}|·•-–—\"'、，。；：！？（）【】《》", r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// headMatches target_text_head 是目标 unit 的前缀（中英文都按字符前缀）。
// 模型有时少写/多写尾部，这里放宽为前缀匹配；完全不沾边才判 target_mismatch。
func headMatches(head, text string) bool {
	h, t := []rune(normalizeHead(head)), []rune(normalizeHead(text))
	if len(h) == 0 {
		return true
	}
	if len(t) == 0 {
		return false
	}
	n := len(h)
	if n > len(t) {
		n = len(t)
	}
	if n < 4 {
		return false
	}
	return string(h[:n]) == string(t[:n])
}

func priorityRank(p string) int {
	switch strings.ToUpper(p) {
	case "P0":
		return 0
	case "P1":
		return 1
	case "P2":
		return 2
	case "P3":
		return 3
	}
	return 9
}

func validateAndDerive(raw map[string]any, units []Unit) (map[string]any, map[string]any, map[string]any, error) {
	validation := map[string]any{"errors": []string{}, "warnings": []string{}, "target_mismatch": []string{}}
	errs := []string{}
	warns := []string{}
	mismatch := []string{}
	for _, k := range requiredP1Keys {
		if _, ok := raw[k]; !ok {
			errs = append(errs, "missing key: "+k)
		}
	}
	if len(arr(raw["panel"])) != 5 {
		errs = append(errs, "panel must have exactly 5 entries")
	}
	if len(arr(raw["expert_assessments"])) != 5 {
		errs = append(errs, "expert_assessments must have exactly 5 entries")
	}
	for i, ea := range arr(raw["expert_assessments"]) {
		m := strMap(ea)
		if cs := arr(m["criterion_scores"]); len(cs) != 5 {
			errs = append(errs, fmt.Sprintf("expert_assessments[%d].criterion_scores must have 5 values", i))
		}
	}
	// findings 不得引用 E/Q
	for _, f := range arr(raw["consolidated_findings"]) {
		m := strMap(f)
		b, _ := json.Marshal(m)
		for _, id := range reAnyID.FindAllString(string(b), -1) {
			if strings.HasPrefix(id, "E") || strings.HasPrefix(id, "Q") {
				errs = append(errs, "finding references E/Q id: "+id)
				break
			}
		}
	}
	if len(errs) > 0 {
		validation["errors"] = errs
		return nil, validation, nil, fmt.Errorf("%s", strings.Join(errs, "; "))
	}

	findings := arr(raw["consolidated_findings"])
	fByID := map[string]map[string]any{}
	for _, f := range findings {
		m := strMap(f)
		if id := str(m["finding_id"]); id != "" {
			fByID[id] = m
		}
	}
	opDerived := make([]map[string]any, 0, len(arr(raw["revision_operations"])))
	projected := []string{}
	for _, o := range arr(raw["revision_operations"]) {
		m := strMap(o)
		rid := str(m["revision_id"])
		tid := str(m["target_source_id"])
		if u, ok := unitByID(units, tid); ok {
			m["original_text"] = u.Text
			head := str(m["target_text_head"])
			if head != "" && !headMatches(head, u.Text) {
				m["target_mismatch"] = true
				m["hidden"] = true
				mismatch = append(mismatch, rid)
			}
		} else {
			m["target_mismatch"] = true
			m["hidden"] = true
			mismatch = append(mismatch, rid)
		}
		// 派生 expert/requirement/priority/question
		expertSet := map[string]bool{}
		jdSet := map[string]bool{}
		qSet := map[string]bool{}
		bestP := 9
		for _, fid := range arr(m["finding_ids"]) {
			if f, ok := fByID[str(fid)]; ok {
				for _, e := range arr(f["expert_ids"]) {
					expertSet[str(e)] = true
				}
				for _, j := range arr(f["jd_requirement_ids"]) {
					jdSet[str(j)] = true
				}
				if r := priorityRank(str(f["priority"])); r < bestP {
					bestP = r
				}
			}
		}
		for _, q := range arr(m["question_ids"]) {
			qSet[str(q)] = true
		}
		for _, pt := range arr(m["placeholder_tokens"]) {
			if q := str(strMap(pt)["question_id"]); q != "" {
				qSet[q] = true
			}
		}
		m["expert_ids"] = setKeys(expertSet)
		m["jd_requirement_ids"] = setKeys(jdSet)
		m["question_ids"] = setKeys(qSet)
		m["priority"] = "P" + strconv.Itoa(bestP)
		if bestP == 9 {
			m["priority"] = "P3"
		}
		m["requires_candidate_confirmation"] = str(m["application_status"]) != "ready_to_apply"
		if str(m["application_status"]) == "ready_to_apply" && !boolVal(m["hidden"]) {
			projected = append(projected, rid)
		}
		if str(m["application_status"]) == "ready_to_apply" && len(arr(m["placeholder_tokens"])) > 0 {
			warns = append(warns, "ready operation with placeholder: "+rid)
		}
		opDerived = append(opDerived, m)
	}
	// 反向链接
	for _, f := range findings {
		m := strMap(f)
		fid := str(m["finding_id"])
		revs := []string{}
		qs := []string{}
		for _, o := range opDerived {
			for _, x := range arr(o["finding_ids"]) {
				if str(x) == fid {
					revs = append(revs, str(o["revision_id"]))
				}
			}
			for _, q := range arr(o["question_ids"]) {
				_ = q
			}
		}
		m["revision_ids"] = revs
		m["question_ids"] = qs
	}
	questions := arr(raw["candidate_questions"])
	for _, q := range questions {
		m := strMap(q)
		qid := str(m["question_id"])
		rel := []string{}
		for _, o := range opDerived {
			for _, x := range arr(o["question_ids"]) {
				if str(x) == qid {
					rel = append(rel, str(o["revision_id"]))
				}
			}
		}
		m["related_revision_ids"] = rel
	}
	// projected set vs 模型自报
	sc := strMap(raw["scorecard"])
	modelProjected := []string{}
	for _, x := range arr(sc["primary_projection_revision_ids"]) {
		modelProjected = append(modelProjected, str(x))
	}
	sort.Strings(projected)
	sort.Strings(modelProjected)
	if strings.Join(projected, ",") != strings.Join(modelProjected, ",") {
		warns = append(warns, "primary_projection_revision_ids mismatch (backend overrides)")
		sc["primary_projection_revision_ids"] = projected
	}
	validation["warnings"] = warns
	validation["target_mismatch"] = mismatch
	derived := map[string]any{
		"operations": opDerived,
		"findings":   findings,
		"questions":  questions,
		"projected":  projected,
	}
	score := computeScores(sc)
	return derived, validation, score, nil
}

func setKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		if k != "" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func boolVal(v any) bool {
	b, _ := v.(bool)
	return b
}

var dimWeights = map[string]float64{"JOB_ALIGNMENT": 30, "EVIDENCE_AND_CREDIBILITY": 25,
	"ACHIEVEMENT_AND_BUSINESS_IMPACT": 20, "SCREENING_READINESS": 15, "CLARITY_AND_POSITIONING": 10}

func roundHalfUp1(x float64) float64 {
	return mathFloor(x*10+0.5) / 10
}
func mathFloor(x float64) float64 {
	if x >= 0 {
		return float64(int64(x))
	}
	return float64(int64(x) - 1)
}

func computeScores(sc map[string]any) map[string]any {
	out := map[string]any{}
	var sumO, sumP, sumC, wSum, cPct float64
	validC := true
	dims := arr(sc["dimensions"])
	for _, d := range dims {
		m := strMap(d)
		id := str(m["dimension_id"])
		w := dimWeights[id]
		if w == 0 {
			continue
		}
		if v, ok := num(m["original_score"]); ok {
			sumO += v * w
			sumP += 0
			wSum += w
			cPct += w
		}
		if v, ok := num(m["projected_score"]); ok {
			sumP += v * w
		}
		if v, ok := num(m["conditional_projected_score"]); ok {
			sumC += v * w
		} else {
			validC = false
		}
	}
	// 正确算法：分别按各档非空维度权重归一
	calc := func(field string) (float64, bool) {
		var s, w float64
		for _, d := range dims {
			m := strMap(d)
			id := str(m["dimension_id"])
			wt := dimWeights[id]
			if wt == 0 {
				continue
			}
			if v, ok := num(m[field]); ok {
				s += v * wt
				w += wt
			}
		}
		if w < 70 || w == 0 {
			return 0, false
		}
		return roundHalfUp1(s / w), true
	}
	orig, okO := calc("original_score")
	proj, okP := calc("projected_score")
	cond, okC := calc("conditional_projected_score")
	if okO {
		out["original_overall"] = orig
	}
	if okP {
		out["projected_overall"] = proj
	}
	if okC && validC {
		out["conditional_overall"] = cond
	}
	out["assessed_weight_percent"] = cPct
	if okO && okP {
		out["overall_delta"] = roundHalfUp1(proj - orig)
	}
	return out
}

// Submit 保存确认（approvals/answers/user_text）。
func (s *Service) Submit(accountID, reviewID string, approved []string, answers []map[string]any, userText map[string]string) (string, int, int, error) {
	r, err := s.GetReview(accountID, reviewID)
	if err != nil {
		return "", 0, 0, err
	}
	if r.Status != "done" {
		return "", 0, 0, errf("review not done")
	}
	if len(approved) == 0 {
		return "", 0, 0, errf("empty approval")
	}
	// 操作存在 + 必答校验
	raw, err := parseJSONObjectRequired(r.P1Output, requiredP1Keys)
	if err != nil {
		return "", 0, 0, err
	}
	ops := arr(raw["revision_operations"])
	opByID := map[string]map[string]any{}
	for _, o := range ops {
		m := strMap(o)
		opByID[str(m["revision_id"])] = m
	}
	answerByQ := map[string]string{}
	discardedQ := map[string]bool{}
	for _, a := range answers {
		q := str(a["question_id"])
		if q == "" {
			continue
		}
		answerByQ[q] = str(a["answer"])
		// r100：用户主动「弃用」的 AI 建议 → 该问题视为没有答案，不进入事实。
		// 兼容 bool 与字符串两种载荷（iOS 的 answers 是 [[String:String]]）。
		if b, _ := a["discarded"].(bool); b {
			discardedQ[q] = true
		} else if v := strings.ToLower(strings.TrimSpace(str(a["discarded"]))); v == "true" || v == "1" {
			discardedQ[q] = true
		}
	}
	// r100：AI 建议回答**默认采用**（用户不点弃用即视为确认；页面有明示）。
	// 这里在服务端兜底：即使客户端没回传，也不让 requires_confirmation 的操作卡住。
	suggestedByQ := map[string]string{}
	for _, q := range arr(raw["candidate_questions"]) {
		m := strMap(q)
		qid := str(m["question_id"])
		if sa := strings.TrimSpace(str(m["suggested_answer"])); qid != "" && sa != "" {
			suggestedByQ[qid] = sa
		}
	}
	for qid, sa := range suggestedByQ {
		if discardedQ[qid] || strings.TrimSpace(answerByQ[qid]) != "" {
			continue
		}
		answers = append(answers, map[string]any{
			"question_id": qid,
			"answer":      sa,
			"source":      "ai_suggestion_default",
		})
		answerByQ[qid] = sa
	}
	// 弃用的条目从入库答案里剔除，避免下游（P2/导出）把它当事实。
	if len(discardedQ) > 0 {
		kept := answers[:0]
		for _, a := range answers {
			q := str(a["question_id"])
			if q != "" && discardedQ[q] {
				continue
			}
			kept = append(kept, a)
		}
		answers = kept
	}
	needs := 0
	for _, id := range approved {
		m, ok := opByID[id]
		if !ok {
			return "", 0, 0, errf("unknown revision: " + id)
		}
		if str(m["application_status"]) == "requires_confirmation" {
			needs++
			for _, pt := range arr(m["placeholder_tokens"]) {
				q := str(strMap(pt)["question_id"])
				if strings.TrimSpace(answerByQ[q]) == "" {
					return "", 0, 0, errf("missing answer for " + q)
				}
			}
		}
	}
	id := newID("rs_")
	if userText == nil {
		userText = map[string]string{}
	}
	_, err = s.DB.Exec(`INSERT INTO review_submissions(id,review_id,approved_revision_ids_json,answers_json,user_text_json,created_at)
		VALUES(?,?,?,?,?,?)`, id, reviewID, marshal(approved), marshal(answers), marshal(userText), nowISO())
	if err != nil {
		return "", 0, 0, err
	}
	return id, len(approved), needs, nil
}

func (s *Service) GetSubmission(accountID, id string) (reviewID string, approved []string, answers []map[string]any, userText map[string]string, err error) {
	var aj, ansj, uj string
	err = s.DB.QueryRow(`SELECT review_id,approved_revision_ids_json,answers_json,user_text_json FROM review_submissions
		WHERE id=? AND review_id IN (SELECT id FROM review_runs WHERE account_id=?)`, id, accountID).Scan(&reviewID, &aj, &ansj, &uj)
	if err != nil {
		return
	}
	_ = json.Unmarshal([]byte(aj), &approved)
	_ = json.Unmarshal([]byte(ansj), &answers)
	_ = json.Unmarshal([]byte(uj), &userText)
	if userText == nil {
		userText = map[string]string{}
	}
	return
}

// BadInputError 已定义在 snapshot.go；此文件仅使用。

// anchorUnits r102：给「项目锚点」卡片提供可挑选的项目/经历单元。
// 只保留 experience/projects 段；标签取标题类单元优先，否则截断正文。
func anchorUnits(units []Unit) []map[string]any {
	out := []map[string]any{}
	heading := map[string]string{}
	for _, u := range units {
		if strings.EqualFold(u.Kind, "heading") || u.Kind == "summary" {
			heading[u.ID] = strings.TrimSpace(strings.TrimLeft(u.Text, "# "))
		}
	}
	for _, u := range units {
		sec := strings.ToLower(strings.TrimSpace(u.Section))
		if sec != "experience" && sec != "projects" && sec != "project" {
			continue
		}
		label := ""
		if h, ok := heading[u.ParentID]; ok && h != "" {
			label = h
		}
		if label == "" {
			label = strings.TrimSpace(strings.TrimLeft(u.Text, "# "))
		}
		label = truncateRunes(label, 60)
		if label == "" {
			continue
		}
		out = append(out, map[string]any{"id": u.ID, "label": label, "section": u.Section})
		if len(out) >= 60 {
			break
		}
	}
	return out
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// fillMissingKeywordSuggestions r108：P1 漏了某个词的建议时，用简历里最匹配的单元拼一条模板草稿。
// 纯本地字符串（不调模型）：保证「每个关键词都有建议卡」；source=template 便于前端标注。
func fillMissingKeywordSuggestions(terms []string, units []Unit, existing []any, lang, targetRole string) ([]any, int) {
	have := map[string]bool{}
	for _, x := range existing {
		m := strMap(x)
		if m == nil {
			continue
		}
		if k := normalizeKeywordTerm(noEvidenceShortTerm(str(m["term"]))); k != "" {
			have[k] = true
		}
	}
	added := 0
	out := append([]any{}, existing...)
	candidates := make([]Unit, 0, len(units))
	for _, u := range units {
		sec := strings.ToLower(strings.TrimSpace(u.Section))
		if sec == "experience" || sec == "projects" || sec == "project" {
			candidates = append(candidates, u)
		}
	}
	for _, raw := range terms {
		short := noEvidenceShortTerm(raw)
		key := normalizeKeywordTerm(short)
		if key == "" || have[key] {
			continue
		}
		best := bestUnitForTerm(short, candidates)
		title := ""
		draft := ""
		if best != nil {
			title = truncateRunes(strings.TrimSpace(strings.TrimLeft(best.Text, "# ")), 40)
			if normalizeLangCode(lang) == LangChinese {
				draft = fmt.Sprintf("在《%s》中负责%s相关工作：梳理需求、推动落地并跟踪结果，[建议: 1] 个季度内完成阶段性目标。", title, short)
			} else {
				draft = fmt.Sprintf("Worked on %s in %s: gathered requirements, drove delivery and tracked results within [suggest: 1] quarter.", short, title)
			}
		} else if normalizeLangCode(lang) == LangChinese {
			draft = fmt.Sprintf("负责%s相关工作：梳理需求、推动落地并跟踪结果（请补充具体项目与结果）。", short)
		} else {
			draft = fmt.Sprintf("Worked on %s: gathered requirements, drove delivery and tracked results (add the concrete project and outcome).", short)
		}
		out = append(out, map[string]any{
			"term":              short,
			"project_source_id": func() string { if best != nil { return best.ID }; return "" }(),
			"project_title":     title,
			"rationale":         "简历里没有完全匹配的项目，这是按最接近的经历生成的模板句，请按实际修改",
			"draft_bullet":      draft,
			"source":            "template",
		})
		have[key] = true
		added++
	}
	return out, added
}

// bestUnitForTerm 按「词与单元文本的字符重合度」挑最相关的经历/项目单元。
func bestUnitForTerm(term string, units []Unit) *Unit {
	runes := []rune(term)
	bestScore := 0
	var best *Unit
	for i := range units {
		u := units[i]
		text := u.Text
		score := 0
		for _, r := range runes {
			if strings.ContainsRune(text, r) {
				score++
			}
		}
		if score > bestScore {
			bestScore = score
			cp := u
			best = &cp
		}
	}
	if bestScore == 0 {
		return nil
	}
	return best
}
