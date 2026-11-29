// Package httpapi —— 行业风向路由（v3.5：库表化 + AI 日更 + 过审台）。
//
// 公开端点（无需登录）：GET /api/industry/brief——首页焦虑感数据源：
// benchmark（行业均分锚点）+ carousel（轮播 3 条）+ events（approved 全量）。
// App 内摘要不跳外链（source_url 永不下发，仅服务端存证）。
package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
)

// handleIndustryBrief GET /api/industry/brief
func (s *Server) handleIndustryBrief(w http.ResponseWriter, r *http.Request) {
	s.Cfg.MaybeReload()
	WriteJSON(w, http.StatusOK, s.Industry.Brief())
}

/* ---------- admin 面（运营过审台） ---------- */

func (s *Server) routesIndustryAdmin() {
	m := s.mux
	m.HandleFunc("GET /api/admin/industry/events", s.requireAdmin(s.handleAdminIndustryList))
	m.HandleFunc("POST /api/admin/industry/refresh", s.requireAdmin(s.handleAdminIndustryRefresh))
	m.HandleFunc("POST /api/admin/industry/status", s.requireAdmin(s.handleAdminIndustryStatus))
	m.HandleFunc("GET /api/admin/industry/runs", s.requireAdmin(s.handleAdminIndustryRuns))
}

func (s *Server) handleAdminIndustryList(w http.ResponseWriter, r *http.Request) {
	s.Cfg.MaybeReload()
	WriteJSON(w, http.StatusOK, map[string]any{"events": s.Industry.AdminList()})
}

// handleAdminIndustryRefresh POST /api/admin/industry/refresh —— 手动触发日更（白名单抓取 + S25 摘编）
func (s *Server) handleAdminIndustryRefresh(w http.ResponseWriter, r *http.Request) {
	s.Cfg.MaybeReload()
	res := s.Industry.Refresh("admin")
	if ok, _ := res["ok"].(bool); !ok {
		WriteJSON(w, http.StatusOK, map[string]any{"ok": false, "detail": res})
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "detail": res})
}

// handleAdminIndustryStatus POST /api/admin/industry/status {id, status} —— 过审/驳回/隐藏
func (s *Server) handleAdminIndustryStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法（需要 id + status）")
		return
	}
	if err := s.Industry.SetStatus(req.ID, req.Status); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "id": req.ID, "status": req.Status})
}

func (s *Server) handleAdminIndustryRuns(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"runs": s.Industry.RunsList()})
}

// sanitizeKind 兜底：kind 只允许 hiring/layoff（防配置脏数据下发）
func sanitizeKind(k string) string {
	k = strings.TrimSpace(k)
	if k == "hiring" || k == "layoff" {
		return k
	}
	return ""
}
