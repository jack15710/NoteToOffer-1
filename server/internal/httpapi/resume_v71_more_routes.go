// resume_v71_more_routes.go — 岗位对齐（variant）与方向探索（direction）。
package httpapi

import (
	"encoding/json"
	"net/http"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/resume"
)

func (s *Server) routesResumeV71More() {
	m := s.mux
	m.HandleFunc("POST /api/resume/diagnostics", s.requireAuth(s.handleDiagnosticCreate))
	m.HandleFunc("GET /api/resume/diagnostics/{id}", s.requireAuth(s.handleDiagnosticGet))
	m.HandleFunc("POST /api/directions/explore", s.requireAuth(s.handleDirectionCreate))
	m.HandleFunc("POST /api/resume/direction-check", s.requireAuth(s.handleDirectionCheck))
	m.HandleFunc("GET /api/directions/explore/{id}", s.requireAuth(s.handleDirectionGet))
}

func (s *Server) handleVariantCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Mode            string `json:"mode"`
		MasterHistoryID string `json:"master_history_id"`
		ResumeText      string `json:"resume_text"`
		JDText          string `json:"jd_text"`
		CompanyName     string `json:"company_name"`
		Position        string `json:"position"` // r25（IV-P0-02）：JD 目标岗位（岗位详情 jobTitle 直传；空则服务端回退 master/company）
		OutputLanguage  string `json:"output_language"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 12<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	id, err := s.Resume.StartVariant(acc.ID, req.Mode, req.MasterHistoryID, req.ResumeText, req.JDText, req.CompanyName, req.Position, req.OutputLanguage)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{"variant_id": id, "status": "queued"})
}

func (s *Server) handleVariantGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.Resume.GetVariant(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleDirectionCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		ResumeText     string `json:"resume_text"`
		TargetContext  string `json:"target_context"`
		OutputLanguage string `json:"output_language"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	id, err := s.Resume.StartDirection(acc.ID, req.ResumeText, req.TargetContext, req.OutputLanguage)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{"direction_id": id, "status": "queued"})
}

func (s *Server) handleDirectionGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	d, err := s.Resume.GetDirection(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, d)
}

func (s *Server) handleDiagnosticCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		SnapshotID       string `json:"snapshot_id"`
		TargetRole       string `json:"target_role"`
		CompanyName      string `json:"company_name"`
		JDText           string `json:"jd_text"`
		CandidateContext string `json:"candidate_context"`
		// r18：与主评审一致（缺省回退 output_language）。
		ReportLanguage string `json:"report_language"`
		ResumeLanguage string `json:"resume_language"`
		OutputLanguage string `json:"output_language"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	sn, err := s.Resume.GetSnapshot(acc.ID, req.SnapshotID)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	rev, err := s.Resume.CreateReview(acc.ID, sn, resume.ReviewInput{
		TargetRole:       req.TargetRole,
		CompanyName:      req.CompanyName,
		JDText:           req.JDText,
		CandidateContext: req.CandidateContext,
		Kind:             "diag",
		ReportLanguage:   req.ReportLanguage,
		ResumeLanguage:   req.ResumeLanguage,
		OutputLanguage:   req.OutputLanguage,
	})
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{"diagnostic_id": rev.ID, "status": rev.Status})
}

func (s *Server) handleDiagnosticGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.Resume.ReviewPublic(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	// 埋点：体检报告首次成功读取（同一 review_id 幂等）。
	s.trackReportViewed(acc.ID, out)
	WriteJSON(w, http.StatusOK, out)
}
