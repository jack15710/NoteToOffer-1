// v50_routes.go — v5.0.0 新增路由（W8 模板持久化）。
// POST /api/resume/version/{id}/template {template_id, template_attrs{theme,pair,density}}
//
//	→ resume_history.template_id/template_attrs（迁移 #30 增列；只加不改）。
//
// 挂墙口径不变（FR-50-96）：保存模板选择全免费；导出判定沿既有 entitlement 通道。
package httpapi

import (
	"encoding/json"
	"net/http"

	"pivotpath/server/internal/account"
)

func (s *Server) routesV50() {
	m := s.mux
	m.HandleFunc("POST /api/resume/version/{id}/template", s.requireAuthOrDevice(s.handleSaveTemplate))
	m.HandleFunc("GET /api/resume/version/{id}/education", s.requireAuthOrDevice(s.handleGetEducation))
	// v9.15.2：所有者预览全文（模板缩略图渲染用；free 不截断，导出仍走付费墙）
	m.HandleFunc("GET /api/resume/version/{id}/preview", s.requireAuthOrDevice(s.handleResumePreview))
	m.HandleFunc("PUT /api/resume/version/{id}/education", s.requireAuthOrDevice(s.handleSaveEducation))
	m.HandleFunc("GET /api/me/actions", s.requireAuthOrDevice(s.handleMyActions)) // v5.0 首页动态卡（FR-50-14）
}

// handleMyActions GET /api/me/actions?limit=20 → {actions:[{kind,summary,occurred_at}]} 倒序
func (s *Server) handleMyActions(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		if n := atoiSafe(v); n > 0 && n <= 50 {
			limit = n
		}
	}
	rows, err := s.Store.ListUserActions(acc.ID, limit)
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "动态流读取失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"actions": rows})
}

func atoiSafe(v string) int {
	n := 0
	for _, c := range v {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

func (s *Server) handleSaveTemplate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	id := r.PathValue("id")
	var req struct {
		TemplateID string `json:"template_id"`
		Attrs      struct {
			Theme   string `json:"theme"`
			Pair    string `json:"pair"`
			Density string `json:"density"`
		} `json:"template_attrs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.TemplateID == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "需要 template_id")
		return
	}
	attrs, _ := json.Marshal(map[string]string{
		"theme": req.Attrs.Theme, "pair": req.Attrs.Pair, "density": req.Attrs.Density,
	})
	// 所有权校验（非本账号版本 → 同形 404，不泄露存在性）
	var n int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE id=? AND account_id=?`, id, acc.ID).Scan(&n)
	if n == 0 {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "版本不存在")
		return
	}
	if _, err := s.Store.DB.Exec(`UPDATE resume_history SET template_id=?, template_attrs=? WHERE id=? AND account_id=?`,
		req.TemplateID, string(attrs), id, acc.ID); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "保存失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"saved": true})
}

// handleGetEducation GET /api/resume/version/{id}/education → 已保存的教育详情（可空）
func (s *Server) handleGetEducation(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	id := r.PathValue("id")
	var raw string
	if err := s.Store.DB.QueryRow(`SELECT COALESCE(education_details_json,'') FROM resume_history WHERE id=? AND account_id=?`, id, acc.ID).Scan(&raw); err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "版本不存在")
		return
	}
	if raw == "" {
		WriteJSON(w, http.StatusOK, map[string]any{"education": []any{}, "saved": false})
		return
	}
	var edu any
	if json.Unmarshal([]byte(raw), &edu) != nil {
		WriteJSON(w, http.StatusOK, map[string]any{"education": []any{}, "saved": false})
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"education": edu, "saved": true})
}

// handleSaveEducation PUT /api/resume/version/{id}/education {education:[...]}
func (s *Server) handleSaveEducation(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	id := r.PathValue("id")
	var req struct {
		Education json.RawMessage `json:"education"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&req); err != nil || len(req.Education) == 0 {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "需要 education 数组")
		return
	}
	var probe []any
	if json.Unmarshal(req.Education, &probe) != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "education 必须是数组")
		return
	}
	if _, err := s.Store.DB.Exec(`UPDATE resume_history SET education_details_json=? WHERE id=? AND account_id=?`, string(req.Education), id, acc.ID); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "保存失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"saved": true})
}

// handleResumePreview GET /api/resume/version/{id}/preview → {full_text}
func (s *Server) handleResumePreview(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	text, err := s.Dig.PreviewText(acc.ID, r.PathValue("id"))
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"full_text": text})
}
