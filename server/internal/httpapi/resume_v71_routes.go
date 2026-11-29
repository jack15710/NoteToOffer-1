// resume_v71_routes.go — v7.1 简历快照 / P1 / 确认 / P2 / 下载（04-API-CONTRACT r2）。
package httpapi

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"strings"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/resume"
)

func (s *Server) routesResumeV71() {
	m := s.mux
	m.HandleFunc("POST /api/resume/snapshots", s.requireAuth(s.handleSnapshotCreate))
	m.HandleFunc("GET /api/resume/snapshots/{id}", s.requireAuth(s.handleSnapshotGet))
	m.HandleFunc("GET /api/resume/profile", s.requireAuth(s.handleResumeProfileGet))
	m.HandleFunc("PUT /api/resume/profile", s.requireAuth(s.handleResumeProfilePut))
	m.HandleFunc("POST /api/resume/reviews", s.requireVerifiedAuth(s.handleReviewCreate))
	m.HandleFunc("GET /api/resume/reviews/{id}", s.requireAuth(s.handleReviewGet))
	m.HandleFunc("GET /api/resume/reviews/{id}/roundtable-view", s.requireAuth(s.handleReviewRoundtableView)) // r43b
	// 「补齐缺口」页保存：只存用户补充材料（derived_json.no_evidence_materials）。
	m.HandleFunc("PUT /api/resume/reviews/{id}/keyword-gaps", s.requireAuth(s.handleReviewKeywordGapsPut))
	m.HandleFunc("POST /api/resume/reviews/{id}/submit", s.requireAuth(s.handleReviewSubmit))
	m.HandleFunc("POST /api/resume/reviews/{id}/generate", s.requireVerifiedAuth(s.handleReviewGenerate))
	m.HandleFunc("GET /api/resume/generate/quota", s.requireAuth(s.handleGenerateQuota)) // r13：生成前查剩余
	m.HandleFunc("GET /api/resume/rewrites/{id}", s.requireAuth(s.handleRewriteGet))
	m.HandleFunc("GET /api/resume/rewrites/{id}/download", s.requireVerifiedAuth(s.handleRewriteDownload))
	m.HandleFunc("GET /api/resume/rewrites/{id}/resume", s.requireAuth(s.handleRewriteResumeGet))
	// r110：与导出同源的 PDF 预览（本人可看，不套导出权益闸）
	m.HandleFunc("GET /api/resume/rewrites/{id}/preview.pdf", s.requireAuth(s.handleRewritePreviewPDF))
	m.HandleFunc("GET /api/resume/rewrites/{id}/export", s.requireVerifiedAuth(s.handleRewriteExport))
	m.HandleFunc("GET /api/resume/rewrites/{id}/visual", s.requireAuth(s.handleRewriteVisual)) // r70 视觉版（无购买限制）
	m.HandleFunc("GET /api/resume/visuals", s.requireAuth(func(w http.ResponseWriter, r *http.Request, _ *account.Account) {
		s.handleVisualTemplateList(w, r)
	})) // r71 视觉模板注册表（20）
	m.HandleFunc("POST /api/resume/rewrites/{id}/template", s.requireAuth(s.handleRewriteTemplate))
	m.HandleFunc("POST /api/resume/rewrites/{id}/edit", s.requireAuth(s.handleRewriteEdit)) // r16：无模型数字修改
	m.HandleFunc("GET /api/home/status", s.requireAuth(s.handleHomeStatusV71))
}

func writeResumeErr(w http.ResponseWriter, err error) {
	// r11：配额/层级错误的明确 code（PAYWALL_REQUIRED / QUOTA_EXCEEDED / FEATURE_DISABLED），
	// 不让客户端按 message 猜；状态码按错误语义（402/429/409）。
	if ee, ok := entitlements.AsError(err); ok {
		WriteErr(w, ee.HTTPStatus(), ee.Code, ee.Message)
		return
	}
	if ge, ok := err.(*resume.GateError); ok {
		WriteErr(w, http.StatusPaymentRequired, ge.Code, ge.Msg)
		return
	}
	if le, ok := err.(*resume.LangContractError); ok {
		WriteErr(w, le.HTTP, le.Code, le.Msg)
		return
	}
	if be, ok := err.(*resume.BadInputError); ok {
		WriteErr(w, http.StatusUnprocessableEntity, CodeValidationFailed, be.Msg)
		return
	}
	if ce, ok := err.(*resume.ConflictError); ok {
		WriteErr(w, http.StatusConflict, CodeConflict, ce.Msg)
		return
	}
	msg := err.Error()
	code := CodeValidationFailed
	status := http.StatusBadRequest
	if errors.Is(err, sql.ErrNoRows) {
		// owner 校验：他人资源与不存在同样返回 404（不泄露存在性）。
		WriteErr(w, http.StatusNotFound, CodeNotFound, "not found")
		return
	}
	if strings.Contains(msg, "not found") || strings.Contains(msg, "unavailable") {
		status = http.StatusNotFound
		code = CodeNotFound
	}
	WriteErr(w, status, code, msg)
}

// handleResumeParse POST /api/resume/parse —— r43b：LLM 解析（us_resume_1.0）。
//
// 输入：{text} 或 {base64,file_name}（docx 复用现有提取；PDF 服务端仍不解析）。
// 输出契约见 R43-RESUME-PARSE-CONTRACT.md §5：snapshot_id/parse/units/display/warnings/
// fallback/parse_version/prompt_version/reused。
// 失败：not_resume → 422 NOT_A_RESUME（不建快照）；JSON 两次失败 → 规则兜底（fallback=true）。
func (s *Server) handleResumeParse(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	// 兼容老入口：multipart 上传仍走“只提取文本 + 指纹”（iOS 旧版），JSON 走 r43b LLM 解析。
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data") {
		s.handleResumeUploadParse(w, r, acc)
		return
	}
	var req struct {
		Text     string `json:"text"`
		Source   string `json:"source"`
		FileName string `json:"file_name"`
		Base64   string `json:"base64"`
		Language string `json:"language"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 12<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	language := strings.ToLower(strings.TrimSpace(req.Language))
	if language == "" {
		language = "en"
	}
	if language != "en" && language != "zh" {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "language 只支持 en / zh")
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" && req.Base64 != "" {
		raw, derr := base64.StdEncoding.DecodeString(req.Base64)
		if derr != nil {
			WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "base64 解码失败")
			return
		}
		name := strings.ToLower(req.FileName)
		switch {
		case strings.HasSuffix(name, ".docx"):
			t, xerr := extractDocxTextV71(raw)
			if xerr != nil {
				WriteErr(w, http.StatusUnprocessableEntity, CodeValidationFailed, "DOCX 解析失败："+xerr.Error())
				return
			}
			text = t
		case strings.HasSuffix(name, ".pdf"):
			WriteErr(w, http.StatusUnprocessableEntity, CodeValidationFailed, "PDF 请在 App 内解析后以 text 上传（服务端暂不解析 PDF）")
			return
		default:
			text = string(raw)
		}
	}
	if n := len([]rune(strings.TrimSpace(text))); n < 50 {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "简历太短（≥50 字）")
		return
	}
	src := strings.TrimSpace(req.Source)
	if src == "" {
		src = "paste"
	}
	out, err := s.Resume.ParseAndSnapshot(r.Context(), acc.ID, src, req.FileName, text, language)
	if err != nil {
		if _, ok := err.(*resume.NotResumeError); ok {
			WriteErr(w, http.StatusUnprocessableEntity, CodeNotAResume, "这看起来不是简历，请检查粘贴内容")
			return
		}
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"snapshot_id": out.SnapshotID,
		// r61：回传 profile 供客户端预填并保存。
		// r62：这里必须是**合并后**的账号当前 profile（fillProfileOnly(existing, parsed)），
		// 不是纯解析结果——客户端会把它整对象 PUT 回去，纯解析值会回滚用户手改的
		// 邮箱/电话/headline/额外联系方式。
		"profile":        out.Profile,
		"parse":          out.Parse,
		"units":          out.Units,
		"display":        out.Display,
		"warnings":       out.Warnings,
		"fallback":       out.Fallback,
		"parse_version":  out.ParseVersion,
		"prompt_version": out.PromptVersion,
		"reused":         out.Reused,
		"source":         src,
	})
}

func (s *Server) handleSnapshotCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Source   string `json:"source"`
		FileName string `json:"file_name"`
		Text     string `json:"text"`
		Base64   string `json:"base64"`
		Language string `json:"language"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 12<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	language := strings.ToLower(strings.TrimSpace(req.Language))
	if language == "" {
		language = "en"
	}
	if language != "en" && language != "zh" {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "language 只支持 en / zh")
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" && req.Base64 != "" {
		raw, err := base64.StdEncoding.DecodeString(req.Base64)
		if err != nil {
			WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "base64 解码失败")
			return
		}
		name := strings.ToLower(req.FileName)
		switch {
		case strings.HasSuffix(name, ".docx"):
			t, err := extractDocxTextV71(raw)
			if err != nil {
				WriteErr(w, http.StatusUnprocessableEntity, CodeValidationFailed, "DOCX 解析失败："+err.Error())
				return
			}
			text = t
		case strings.HasSuffix(name, ".txt") || strings.HasSuffix(name, ".md"):
			text = string(raw)
		case strings.HasSuffix(name, ".pdf"):
			WriteErr(w, http.StatusUnprocessableEntity, CodeValidationFailed, "PDF 请在 App 内解析后以 text 上传（服务端暂不解析 PDF）")
			return
		default:
			text = string(raw)
		}
	}
	if n := len([]rune(text)); n < 50 {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "简历太短（≥50 字）")
		return
	}
	sn, err := s.Resume.CreateSnapshot(acc.ID, req.Source, req.FileName, text)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, sn)
}

func (s *Server) handleSnapshotGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	sn, err := s.Resume.GetSnapshot(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, sn)
}

func (s *Server) handleResumeProfileGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	p, err := s.Resume.GetProfile(acc.ID)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, p)
}

// handleResumeProfilePut PUT /api/resume/profile —— r63 起 RFC 7386 merge patch：
// 只更新请求里出现的键（显式 ""/[]/null = 清空），未出现的键保持原值。
// 旧客户端的「全字段 PUT」行为不变；解析回填仍走 resume.Service.SaveProfile 整行写入。
func (s *Server) handleResumeProfilePut(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var patch map[string]json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&patch); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	if patch == nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体必须是 JSON 对象")
		return
	}
	p, err := s.Resume.MergeProfile(acc.ID, patch)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, p)
}

func (s *Server) handleReviewCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		SnapshotID       string `json:"snapshot_id"`
		TargetRole       string `json:"target_role"`
		CompanyName      string `json:"company_name"`
		JDText           string `json:"jd_text"`
		CandidateContext string `json:"candidate_context"`
		MergeSessionID   string `json:"merge_session_id"`
		// r18：语言拆分；两字段缺省时回退 output_language（旧客户端兼容）。
		ReportLanguage string `json:"report_language"`
		ResumeLanguage string `json:"resume_language"`
		OutputLanguage string `json:"output_language"`
		Kind           string `json:"kind"`
		// r43b：相似确认（requires_confirmation → 同 key + confirm_similar=true 重发）。
		ConfirmSimilar bool   `json:"confirm_similar"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	if strings.TrimSpace(req.TargetRole) == "" {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "target_role 必填")
		return
	}
	sn, err := s.Resume.GetSnapshot(acc.ID, req.SnapshotID)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	// merge：确认采用某次证据合并（只校验归属/状态；captures/tokens 用于埋点属性）。
	var mergeCaptures, mergeChars int
	if req.MergeSessionID != "" {
		var status, owner string
		if err := s.Store.DB.QueryRow(`SELECT status, account_id, COALESCE(json_array_length(facts_json),0), LENGTH(COALESCE(context_text,''))
			FROM merge_sessions WHERE id=?`, req.MergeSessionID).Scan(&status, &owner, &mergeCaptures, &mergeChars); err != nil || owner != acc.ID {
			WriteErr(w, http.StatusNotFound, CodeNotFound, "merge_session 不存在")
			return
		}
		if status != "done" {
			WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "merge_session 未完成")
			return
		}
	}
	rev, similar, err := s.Resume.CreateReviewGuarded(acc.ID, sn, resume.ReviewInput{
		TargetRole:       req.TargetRole,
		CompanyName:      req.CompanyName,
		JDText:           req.JDText,
		CandidateContext: req.CandidateContext,
		MergeSessionID:   req.MergeSessionID,
		Kind:             req.Kind,
		ReportLanguage:   req.ReportLanguage,
		ResumeLanguage:   req.ResumeLanguage,
		OutputLanguage:   req.OutputLanguage,
		ConfirmSimilar:   req.ConfirmSimilar,
		IdempotencyKey:   req.IdempotencyKey,
	})
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	// r43b：相似命中 → 200 requires_confirmation（不扣额、不建 run）；客户端确认后同 key 重发。
	if similar != nil {
		WriteJSON(w, http.StatusOK, map[string]any{
			"requires_confirmation": true,
			"similar_to":            similar,
			"message":               "这份简历与你已有的评审高度类似，重新评审会消耗 1 次评审权益，结果可能类似。",
		})
		return
	}
	// 埋点：merge_confirmed = 合并结果真实被用于一次评审（同一 session 只记一次）。
	if req.MergeSessionID != "" {
		s.trackV71Once(acc.ID, "merge_confirmed:"+req.MergeSessionID, "merge_confirmed", map[string]any{
			"session_id": req.MergeSessionID,
			"review_id":  rev.ID,
			"captures":   mergeCaptures,
			"tokens":     (mergeChars + 3) / 4,
		})
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{"review_id": rev.ID, "status": rev.Status, "estimated_seconds": 480})
}

// handleReviewRoundtableView GET /api/resume/reviews/{id}/roundtable-view —— r43b：
// P1 panel/expert_assessments 确定性映射成五席（不调模型）；queued/running 返回空 seats（200）。
func (s *Server) handleReviewRoundtableView(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.Resume.RoundtableView(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleReviewKeywordGapsPut PUT /api/resume/reviews/{id}/keyword-gaps —— 「补齐缺口」页保存材料。
//
// 请求 {"items":[{term, user_material}]}（term 用 GET review 的 no_evidence_terms 原样字符串）；
// 行为：只把用户补充材料存进 derived_json.no_evidence_materials（term → material）；
// 未知 term 忽略、空材料删除该条；评审必须 done（非 done 409）、他人评审 404。
// 返回 {"no_evidence_materials":{...},"updated":N}。
func (s *Server) handleReviewKeywordGapsPut(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Items []resume.NoEvidenceMaterialEdit `json:"items"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法（items 数组）")
		return
	}
	if len(req.Items) > 100 {
		WriteErr(w, http.StatusUnprocessableEntity, CodeValidationFailed, "一次性最多保存 100 条关键词材料")
		return
	}
	materials, updated, err := s.Resume.SaveNoEvidenceMaterials(acc.ID, r.PathValue("id"), req.Items)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"no_evidence_materials": materials, "updated": updated})
}

func (s *Server) handleReviewGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.Resume.ReviewPublic(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	// 埋点：报告首次成功读取（同一 review_id 幂等，不因刷新重复计数）。
	s.trackReportViewed(acc.ID, out)
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleReviewSubmit(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		ApprovedRevisionIDs []string          `json:"approved_revision_ids"`
		Confirmations       []map[string]any  `json:"confirmations"`
		UserText            map[string]string `json:"user_text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	sid, approved, needs, err := s.Resume.Submit(acc.ID, r.PathValue("id"), req.ApprovedRevisionIDs, req.Confirmations, req.UserText)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	// 埋点：确认提交真实成功（只放计数，不放用户填写的正文）。
	s.trackV71(acc.ID, "confirmation_submitted", map[string]any{
		"review_id":        r.PathValue("id"),
		"approved_count":   approved,
		"needs_info_count": needs,
		"answers_count":    len(req.Confirmations),
	})
	WriteJSON(w, http.StatusOK, map[string]any{"submission_id": sid, "approved_count": approved, "needs_info_count": needs})
}

func (s *Server) handleReviewGenerate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		SubmissionID   string `json:"submission_id"`
		TemplateID     string `json:"template_id"`
		ResumeLanguage string `json:"resume_language"`
		OutputLanguage string `json:"output_language"` // legacy
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	// r18：resume_language 优先，其次旧 output_language；空则由 review 行决定（StartRewrite 内兜底）。
	resumeLang := strings.TrimSpace(req.ResumeLanguage)
	if resumeLang == "" {
		resumeLang = strings.TrimSpace(req.OutputLanguage)
	}
	rw, err := s.Resume.StartRewrite(acc.ID, r.PathValue("id"), req.SubmissionID, req.TemplateID, resumeLang)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{"rewrite_id": rw.ID, "status": rw.Status, "quota_counted": rw.QuotaCounted == 1})
}

// handleGenerateQuota GET /api/resume/generate/quota —— 生成前先查剩余（iOS 提示“将消耗 1 次”）。
// 返回统一 Decision（limits/remaining_by），不改状态、不创建钱包行。
func (s *Server) handleGenerateQuota(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	tier, _ := s.Resume.Tier(acc.ID)
	dec := s.Entitlements.Status(acc.ID, entitlements.FeatureGenerate)
	WriteJSON(w, http.StatusOK, map[string]any{
		"tier":                       tier,
		"generate_quota":             dec,
		"generate_remaining":         dec.Remaining,
		"consumes_per_new_version":   1,
		"free_retry_same_submission": true,
	})
}

func (s *Server) handleRewriteGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.Resume.RewritePublic(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleRewriteDownload(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.Resume.RewritePublic(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	text, _ := out["full_text"].(string)
	if strings.TrimSpace(text) == "" {
		WriteErr(w, http.StatusConflict, CodeConflict, "该重写尚未生成完成")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="resume.txt"`)
	_, _ = io.WriteString(w, text)
}

// handleHomeStatusV71 首页状态条（brag/面试/额度）。
func (s *Server) handleHomeStatusV71(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var streak, week, total int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM work_events WHERE account_id=? AND status='active' AND occurred_at >= datetime('now','-7 days')`, acc.ID).Scan(&week)
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM work_events WHERE account_id=? AND status='active'`, acc.ID).Scan(&total)
	for i := 0; i < 30; i++ {
		var n int
		_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM work_events WHERE account_id=? AND status='active' AND date(occurred_at)=date('now',?)`, acc.ID, "-"+itoaV71(i)+" days").Scan(&n)
		if n == 0 {
			break
		}
		streak++
	}
	var iv int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM interview_sessions WHERE account_id=?`, acc.ID).Scan(&iv)
	tier, _ := s.Resume.Tier(acc.ID)
	reviewQuota := s.Entitlements.Status(acc.ID, entitlements.FeatureReview)
	generateQuota := s.Entitlements.Status(acc.ID, entitlements.FeatureGenerate)
	inviteSt := s.inviteStatusPayload(acc.ID)
	out := map[string]any{
		"brag":                  map[string]any{"streak": streak, "week": week, "total": total},
		"interview":             map[string]any{"sessions": iv},
		"tier":                  tier,
		"review_remaining":      reviewQuota.Remaining,
		"review_quota":          reviewQuota,
		"review_pack_remaining": s.Entitlements.ReviewPackRemaining(acc.ID), // r20：review_single 购买的剩余次数
		"generate_remaining":    generateQuota.Remaining,
		"generate_quota":        generateQuota,
		// r17：邀请制灰度——首页据 payments_enabled/invite 显示「内测 · 剩余 N 天」，不引导购买。
		"payments_enabled": inviteSt.PaymentsEnabled,
		"invite":           inviteSt.Invite,
		"gray_sku":         inviteSt.GraySKU,
	}
	// 首页「最近评审」：服务端优先，客户端不必只靠本机 UserDefaults。
	var rid, rstatus, rkind, rcreated string
	if err := s.Store.DB.QueryRow(`SELECT id,status,COALESCE(kind,''),created_at FROM review_runs WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, acc.ID).Scan(&rid, &rstatus, &rkind, &rcreated); err == nil && rid != "" {
		out["recent_review"] = map[string]any{"review_id": rid, "status": rstatus, "kind": rkind, "created_at": rcreated}
		out["recent_review_id"] = rid
	}
	WriteJSON(w, http.StatusOK, out)
}

func itoaV71(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// extractDocxTextV71 从 docx 提取正文（word/document.xml 的 w:t 节点）。
func extractDocxTextV71(raw []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", err
	}
	var doc *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			doc = f
			break
		}
	}
	if doc == nil {
		return "", io.ErrUnexpectedEOF
	}
	rc, err := doc.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	var b strings.Builder
	dec := xml.NewDecoder(rc)
	inText, inPara := false, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "p":
				inPara = true
			case "t":
				inText = true
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inText = false
			case "p":
				if inPara {
					b.WriteString("\n")
					inPara = false
				}
			}
		case xml.CharData:
			if inText {
				b.Write(t)
			}
		}
	}
	return strings.TrimSpace(b.String()), nil
}
