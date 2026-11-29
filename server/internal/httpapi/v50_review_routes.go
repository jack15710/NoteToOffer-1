// v50_review_routes.go — v5.0.0 W3/W4/W5 服务端补充路由。
// POST /api/review/card/followup        编辑卡追问（S37——请求体仅该卡上下文，隐私+成本双断言 QA-F07）
// POST /api/integration/start           整合随手记（FR-50-37；40 条上限零付费——QA-F09）
// GET  /api/integration/{id}            整合状态/卡片
// POST /api/integration/{id}/confirm    落版 origin=integration「整合自 N 条随记」
package httpapi

import (
	"encoding/json"
	"net/http"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/deepdig"
)

func (s *Server) routesV50Review() {
	m := s.mux
	m.HandleFunc("POST /api/review/card/followup", s.requireAuthOrDevice(s.handleCardFollowup))
	m.HandleFunc("POST /api/integration/start", s.requireAuthOrDevice(s.handleIntegrationStart))
	m.HandleFunc("GET /api/integration/{id}", s.requireAuthOrDevice(s.handleIntegrationGet))
	m.HandleFunc("POST /api/integration/{id}/confirm", s.requireAuthOrDevice(s.handleIntegrationConfirm))
}

func (s *Server) handleCardFollowup(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		SectionTitle string `json:"section_title"`
		Original     string `json:"original"`
		Revised      string `json:"revised"`
		Instruction  string `json:"instruction"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Instruction == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "需要 instruction")
		return
	}
	out, err := s.Dig.CardFollowup(acc.ID, req.SectionTitle, req.Original, req.Revised, req.Instruction)
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleIntegrationStart(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		ResumeVersionID string   `json:"resume_version_id"`
		NoteIDs         []string `json:"note_ids"`
		JDText          string   `json:"jd_text"`
		Position        string   `json:"position"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	out, err := s.Dig.StartIntegration(acc.ID, req.ResumeVersionID, req.NoteIDs, req.JDText, req.Position)
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleIntegrationGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.Dig.GetIntegration(acc.ID, r.PathValue("id"))
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleIntegrationConfirm(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Adoptions []deepdig.ConfirmAdoption `json:"adoptions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	out, err := s.Dig.ConfirmIntegration(acc.ID, r.PathValue("id"), req.Adoptions)
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}
