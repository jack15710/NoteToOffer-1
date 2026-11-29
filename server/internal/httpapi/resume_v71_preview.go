// resume_v71_preview.go — r110：与导出**完全同源**的 PDF 预览。
//
// 为什么需要它：旧预览走 /visual（另一套 visual 模板 + HTML 渲染），
// 和实际导出的 PDF（resumeexport t01…t20）版式不一致，用户看到"预览≠成品"。
// 本接口用与 /export 相同的 RenderPDFAdaptive + 同一模板 id，返回同一份 PDF，
// 只是不套用「标准会员才能导出」的权益闸（本人可预览），且 inline 展示。
package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/resumeexport"
)

func (s *Server) handleRewritePreviewPDF(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.Resume.RewritePublic(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	rm, _ := out["resume"].(map[string]any)
	if rm == nil || len(rm) == 0 {
		WriteErr(w, http.StatusConflict, CodeConflict, "该简历尚未生成完成，暂不能预览")
		return
	}
	requested := strings.TrimSpace(r.URL.Query().Get("template_id"))
	templateID := resumeexport.NormalizeTemplateID(requested)
	if requested == "" {
		templateID = resumeexport.NormalizeTemplateID(apiString(out["template_id"]))
	}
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
	doc := resumeexport.Parse(rm)
	fit := resumeexport.RenderPDFAdaptive(doc, templateID, targetPages)
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", `inline; filename="resume-preview.pdf"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(fit.Data)))
	w.Header().Set("X-PP-Template", templateID)
	w.Header().Set("X-PP-Pages", strconv.Itoa(fit.Pages))
	w.Header().Set("X-PP-Over-Length", strconv.FormatBool(fit.OverLength))
	if requested != "" && !resumeexport.IsKnownTemplateID(requested) {
		w.Header().Set("X-PP-Template-Fallback", "1")
		w.Header().Set("X-PP-Template-Requested", requested)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(fit.Data)
}
