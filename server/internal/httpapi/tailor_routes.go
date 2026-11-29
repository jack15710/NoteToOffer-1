// tailor_routes.go — r45e 投递版 1+1（独立权益 tailor / 独立槽位 TAILOR_JD_EN / 独立表 tailor_runs）。
//
//	POST /api/resume/tailor             {history_id, review_id?, jd, company?, position?, template_id?}
//	GET  /api/resume/tailor/{id}        {status, output, dropped, page_estimate, error}
//	GET  /api/resume/tailors?history_id=
//	GET  /api/resume/tailor/{id}/export?format=docx|pdf
package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/resumeexport"
)

func (s *Server) routesTailor() {
	// r68：投递版接口整体下线（代码保留；仅路由返回 410 Gone）。
	m := s.mux
	m.HandleFunc("POST /api/resume/tailor", s.handleTailorRetired)
	m.HandleFunc("GET /api/resume/tailor/{id}", s.handleTailorRetired)
	m.HandleFunc("GET /api/resume/tailor/{id}/export", s.handleTailorRetired)
	m.HandleFunc("GET /api/resume/tailors", s.handleTailorRetired)
}

// handleTailorRetired 投递版相关路由统一 410（不鉴权、不落库、不调模型）。
func (s *Server) handleTailorRetired(w http.ResponseWriter, r *http.Request) {
	WriteErr(w, http.StatusGone, "ENDPOINT_RETIRED", "投递版接口已下线；请使用简历评审/生成与 PDF/DOCX 导出")
}

func (s *Server) handleTailorCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		HistoryID  string `json:"history_id"`
		ReviewID   string `json:"review_id"`
		JD         string `json:"jd"`
		Company    string `json:"company"`
		Position   string `json:"position"`
		TemplateID string `json:"template_id"`
		Line       string `json:"line"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	line := strings.ToLower(strings.TrimSpace(req.Line))
	if line == "" {
		line = "professional"
	}
	if line != "professional" && line != "student" {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "line 只支持 professional / student")
		return
	}
	id, err := s.Resume.StartTailor(acc.ID, req.HistoryID, req.ReviewID, req.JD, req.Company, req.Position, req.TemplateID, line)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{"tailor_id": id, "status": "queued", "line": line})
}

func (s *Server) handleTailorGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	view, ok, err := s.Resume.GetTailor(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	if !ok {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "投递版不存在")
		return
	}
	WriteJSON(w, http.StatusOK, view)
}

func (s *Server) handleTailorList(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	items, err := s.Resume.ListTailors(acc.ID, r.URL.Query().Get("history_id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"tailors": items})
}

func (s *Server) handleTailorExport(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	view, ok, err := s.Resume.GetTailor(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	if !ok {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "投递版不存在")
		return
	}
	if apiString(view["status"]) != "done" {
		WriteErr(w, http.StatusConflict, CodeConflict, "投递版尚未生成完成，暂不能导出")
		return
	}
	output, _ := view["output"].(map[string]any)
	if output == nil {
		WriteErr(w, http.StatusConflict, CodeConflict, "投递版输出为空，暂不能导出")
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "docx"
	}
	if format != "pdf" && format != "docx" {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "format 只支持 pdf / docx")
		return
	}
	resumeObj, _ := output["resume"].(map[string]any)
	if resumeObj == nil {
		WriteErr(w, http.StatusConflict, CodeConflict, "投递版缺少 resume 对象，暂不能导出")
		return
	}
	templateID := resumeexport.NormalizeTemplateID(apiString(view["template_id"]))
	doc := resumeexport.Parse(resumeObj)
	var data []byte
	var contentType string
	if format == "pdf" {
		data = resumeexport.RenderPDF(doc, templateID)
		contentType = "application/pdf"
	} else {
		data, err = resumeexport.RenderDOCX(doc, templateID)
		if err != nil {
			WriteErr(w, http.StatusInternalServerError, CodeInternal, "投递版 DOCX 生成失败")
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
	w.Header().Set("X-PP-Missing-Fields", strings.Join(doc.MissingFields(), ","))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
