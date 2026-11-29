// resume_v71_export.go — v7.1 简历导出（r12）：结构化 resume / PDF / DOCX / 换模板。
//
// 口径：
//   - `GET /api/resume/rewrites/{id}/resume`：本人 rewrite 的结构化 resume JSON（owner 校验）；
//   - `GET /api/resume/rewrites/{id}/export?format=pdf|docx&template_id=...`：服务端渲染英文
//     PDF/DOCX（不调模型）。标准会员可导出；free/brag → 402 PAYWALL_REQUIRED；
//   - `POST /api/resume/rewrites/{id}/template`：更新 rewrite_runs.template_id（并同步
//     resume_history.template_id）；再次导出时按新模板重渲染，**不重跑 LLM**；
//   - 未知 template_id 回退 ats_classic；文件名纯英文。
package httpapi

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/resume"
	"pivotpath/server/internal/resumeexport"
)

func (s *Server) handleRewriteResumeGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.Resume.RewritePublic(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	templateID := resumeexport.NormalizeTemplateID(apiString(out["template_id"]))
	// r45b：缺失联系方式（email/phone/linkedin）——iOS 在导出前提示；不返回具体值。
	missingFields := []string{}
	if out["resume"] != nil {
		missingFields = resumeexport.Parse(out["resume"]).MissingFields()
	}
	resp := map[string]any{
		"rewrite_id":     out["rewrite_id"],
		"status":         out["status"],
		"template_id":    templateID,
		"new_history_id": out["new_history_id"],
		"resume":         out["resume"],
		"full_text":      out["full_text"],
		"language":       out["language"],
		"templates":      templateSummaries(),
		"applied_count":  out["applied_count"],
		"skipped_count":  out["skipped_count"],
		"missing_fields": missingFields,
		// r68：页数自适应/兜底压缩结果（App 结果页显示“超出目标页数，可继续精简”）。
		"over_length":          out["over_length"],
		"target_pages":         out["target_pages"],
		"actual_pages":         out["actual_pages"],
		"condense_attempts":    out["condense_attempts"],
		"condense_ratio":       out["condense_ratio"],
		"condense_ratio_pct":   out["condense_ratio_pct"],
		"condensed_history_id": out["condensed_history_id"],
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRewriteExport(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	// 权益闸：导出属于标准会员权益（复用 tier/entitlements，不是新配额）。
	tier, err := s.Resume.Tier(acc.ID)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	if tier != "standard" {
		writeResumeErr(w, &resume.GateError{Code: "PAYWALL_REQUIRED", Msg: "导出 PDF / DOCX 属于标准会员权益"})
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "pdf"
	}
	if format != "pdf" && format != "docx" {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "format 只支持 pdf / docx")
		return
	}
	out, err := s.Resume.RewritePublic(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	rm, _ := out["resume"].(map[string]any)
	if rm == nil || len(rm) == 0 {
		WriteErr(w, http.StatusConflict, CodeConflict, "该简历尚未生成完成，暂不能导出")
		return
	}
	// 模板优先级：query 显式指定 > rewrite_runs.template_id > t01（旧 ats_classic）。
	requestedTemplate := strings.TrimSpace(r.URL.Query().Get("template_id"))
	templateID := resumeexport.NormalizeTemplateID(requestedTemplate)
	if requestedTemplate == "" {
		templateID = resumeexport.NormalizeTemplateID(apiString(out["template_id"]))
	}
	// r45d：有效 id 不再静默回退；未知 id 仍回退 t01，但回显实际 id + 标记，便于前端发现。
	if requestedTemplate != "" && !resumeexport.IsKnownTemplateID(requestedTemplate) {
		log.Printf("[resumeexport] unknown template_id=%q fallback=%s rewrite=%s", requestedTemplate, templateID, r.PathValue("id"))
		w.Header().Set("X-PP-Template-Fallback", "1")
		w.Header().Set("X-PP-Template-Requested", requestedTemplate)
	}
	doc := resumeexport.Parse(rm)
	missing := doc.MissingFields()
	// r68：目标页数来自 P1（写入 rewrite validation）；导出时按同一目标重跑自适应排版，
	// 换模板也能重新实测页数（不调模型、不改内容）。
	targetPages := 2
	switch v := out["target_pages"].(type) {
	case float64:
		if v >= 1 {
			targetPages = int(v)
		}
	case int:
		if v >= 1 {
			targetPages = v
		}
	}
	var data []byte
	var contentType string
	pdfPages := 0
	pdfOver := false
	if format == "pdf" {
		fit := resumeexport.RenderPDFAdaptive(doc, templateID, targetPages)
		data = fit.Data
		pdfPages = fit.Pages
		pdfOver = fit.OverLength
		contentType = "application/pdf"
	} else {
		data, err = resumeexport.RenderDOCX(doc, templateID)
		if err != nil {
			WriteErr(w, http.StatusInternalServerError, "INTERNAL", "DOCX 生成失败")
			return
		}
		contentType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	}
	filename := exportFilename(doc.Name, templateID, format)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("X-PP-Template", templateID)
	w.Header().Set("X-PP-Format", format)
	w.Header().Set("X-PP-Target-Pages", strconv.Itoa(targetPages))
	if format == "pdf" {
		w.Header().Set("X-PP-Pages", strconv.Itoa(pdfPages))
		w.Header().Set("X-PP-Over-Length", strconv.FormatBool(pdfOver))
	}
	// r45b：缺失项（逗号分隔，纯字段名，不含值）；DOCX 已在正文留占位，PDF 不占位。
	w.Header().Set("X-PP-Missing-Fields", strings.Join(missing, ","))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	// 埋点：PDF/DOCX 真实渲染并返回成功（每次导出都是真实动作；不含简历正文/姓名）。
	s.trackV71(acc.ID, "resume_exported", map[string]any{
		"rewrite_id": r.PathValue("id"), "format": format, "template_id": templateID, "tier": tier,
	})
}

func (s *Server) handleRewriteTemplate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		TemplateID string `json:"template_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	requested := strings.TrimSpace(req.TemplateID)
	templateID := resumeexport.NormalizeTemplateID(requested)
	fallback := requested != "" && !resumeexport.IsKnownTemplateID(requested)
	if fallback {
		log.Printf("[resumeexport] unknown template_id=%q fallback=%s rewrite=%s (save)", requested, templateID, r.PathValue("id"))
	}
	res, err := s.Store.DB.Exec(`UPDATE rewrite_runs SET template_id=? WHERE id=? AND account_id=?`,
		templateID, r.PathValue("id"), acc.ID)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "rewrite 不存在")
		return
	}
	// 同步版本史模板（旧模板页/版本详情读 resume_history.template_id）；失败不影响主流程。
	_, _ = s.Store.DB.Exec(`UPDATE resume_history SET template_id=? WHERE account_id=? AND id IN
		(SELECT new_history_id FROM rewrite_runs WHERE id=? AND account_id=?)`,
		templateID, acc.ID, r.PathValue("id"), acc.ID)
	// 埋点：模板真实保存成功（同一 rewrite+template 只记一次，避免客户端重试刷量）。
	s.trackV71Once(acc.ID, "template_selected:"+r.PathValue("id")+":"+templateID, "template_selected", map[string]any{
		"rewrite_id": r.PathValue("id"), "template_id": templateID, "tier": s.tierOf(acc.ID),
	})
	WriteJSON(w, http.StatusOK, map[string]any{
		"rewrite_id":         r.PathValue("id"),
		"template_id":        templateID,
		"template_requested": requested,
		"template_fallback":  fallback,
		"rerender":           true,
		"requires_llm":       false,
		"note":               "模板已保存；再次导出按新模板重渲染，不重跑模型",
	})
}

func templateSummaries() []map[string]any {
	list := resumeexport.Templates()
	out := make([]map[string]any, 0, len(list))
	for _, t := range list {
		out = append(out, map[string]any{
			"id": t.ID, "name": t.Name, "name_en": t.NameEN,
			"category": t.Category, "ats_safe": t.ATSSafe,
		})
	}
	return out
}

// exportFilename 生成纯英文导出文件名（姓名 → ASCII slug；空则 resume）。
func exportFilename(name, templateID, format string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range name {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case r == ' ' || r == '-' || r == '_' || r == '.' || r == ',' || r == '\'':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		default:
			// 非 ASCII 姓名不进入文件名（文件名保持英文/可移植）
		}
	}
	base := strings.Trim(b.String(), "-")
	if base == "" {
		base = "resume"
	}
	if len(base) > 48 {
		base = strings.TrimRight(base[:48], "-")
	}
	return base + "-" + templateID + "." + format
}

func apiString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
