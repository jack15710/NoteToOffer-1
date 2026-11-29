// review_routes.go — v5.0.0 评审报告（编辑模块数据源）路由组。
// GET  /api/review/report/{id}          报告全文（免费完整可看——看免费导出付费）
// POST /api/review/report/{id}/confirm  确认修改，生成简历（落版 origin=review_edit + 快照分）
package httpapi

import (
	"encoding/json"
	"net/http"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/deepdig"
)

func (s *Server) routesReview() {
	m := s.mux
	m.HandleFunc("GET /api/review/report/{id}", s.requireAuthOrDevice(s.handleReviewReport))
	m.HandleFunc("POST /api/review/report/{id}/confirm", s.requireAuthOrDevice(s.handleReviewConfirm))
}

func (s *Server) handleReviewReport(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	id := r.PathValue("id")
	out, err := s.Dig.ReviewReport(acc.ID, id)
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleReviewConfirm(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	id := r.PathValue("id")
	var req struct {
		Adoptions []deepdig.ConfirmAdoption `json:"adoptions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	out, err := s.Dig.ConfirmReview(acc.ID, id, req.Adoptions)
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}
