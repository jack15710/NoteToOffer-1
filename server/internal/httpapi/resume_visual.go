// resume_visual.go — r70 视觉版简历（打印/面试用），与 ATS PDF 同源、只换 HTML/CSS 渲染。
//
// 路由：GET /api/resume/rewrites/{id}/visual?template=<id>&paper=a4|letter
// 返回 text/html（内联 CSS，无图片/外部资源/网络字体）；不做购买限制（当前邀请制）。
//
// r118：打印版走引擎（resumeexport.RenderPrintHTML，1–2 页由 target_pages 决定）；
// onekey/config/print-templates/<id>.css 还没落地的 19 套继续走旧渲染器（迁移期不挂）。
// 纸张默认 Letter（北美），a4 仍可显式传。
package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/resumeexport"
)

func (s *Server) handleRewriteVisual(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.Resume.RewritePublic(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	rm, _ := out["resume"].(map[string]any)
	if rm == nil || len(rm) == 0 {
		WriteErr(w, http.StatusConflict, CodeConflict, "该简历尚未生成完成，暂不能生成视觉版")
		return
	}
	requestedTemplate := strings.TrimSpace(r.URL.Query().Get("template"))
	templateID := resumeexport.NormalizeVisualTemplate(requestedTemplate)
	requestedPaper := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("paper")))
	// 北美默认纸：只有显式 a4 才切 A4。
	paper := "letter"
	if requestedPaper == "a4" {
		paper = "a4"
	}
	doc := resumeexport.Parse(rm)
	lang := resumeexport.VisualLanguage(doc, apiString(out["resume_language"]))
	targetPages := rewritePrintTargetPages(out)
	// 模板 CSS 已落地的走打印引擎（引擎控页）；没有的继续旧渲染器。
	htmlDoc := ""
	if resumeexport.PrintTemplateAvailable(templateID) {
		htmlDoc = resumeexport.RenderPrintHTML(doc, templateID, paper, lang, targetPages)
	}
	if htmlDoc == "" {
		htmlDoc = resumeexport.RenderVisualHTMLFromMap(rm, templateID, paper, lang)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-PP-Visual-Template", templateID)
	w.Header().Set("X-PP-Paper", paper)
	w.Header().Set("X-PP-Language", lang)
	w.Header().Set("X-PP-Target-Pages", strconv.Itoa(targetPages))
	if requestedTemplate != "" && !resumeexport.IsVisualTemplate(requestedTemplate) {
		w.Header().Set("X-PP-Visual-Template-Fallback", "1")
		w.Header().Set("X-PP-Visual-Template-Requested", requestedTemplate)
	}
	if requestedPaper != "" && requestedPaper != "a4" && requestedPaper != "letter" {
		w.Header().Set("X-PP-Paper-Fallback", "1")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(htmlDoc)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(htmlDoc))
}

// handleVisualTemplateList GET /api/resume/visuals — 视觉模板注册表（iOS 轮播/后台共用）。
// 当前 6 基础 + 4 配色变体 + 10 Kimi（若已接入）= 20。
func (s *Server) handleVisualTemplateList(w http.ResponseWriter, r *http.Request) {
	infos := resumeexport.AllVisualTemplateInfos()
	out := make([]map[string]string, 0, len(infos))
	for _, t := range infos {
		out = append(out, map[string]string{
			"id": t.ID, "name": t.NameEN, "name_en": t.NameEN, "name_zh": t.NameZH,
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{"templates": out, "count": len(out)})
}

// rewritePrintTargetPages 从 rewrite 记录取 P1 定下的目标页数（condense.go 写入 validation.target_pages，
// RewritePublic 会把它平铺到顶层）；取不到默认 2，产品口径只接受 1/2。
func rewritePrintTargetPages(out map[string]any) int {
	if v, ok := out["target_pages"]; ok && v != nil {
		return resumeexport.NormalizeTargetPages(v)
	}
	if v, ok := out["validation"].(map[string]any); ok {
		return resumeexport.NormalizeTargetPages(v["target_pages"])
	}
	return 2
}
