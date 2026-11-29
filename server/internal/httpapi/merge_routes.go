// merge_routes.go — v7.1 证据合并（Merge / B001）API（r10）。
//
// 口径：
//   - 证据来源 = work_events（capture / brag / interview_harvest 共用），不造记录、不写事件表；
//   - 只有标准会员可 merge（免费/brag → 402 PAYWALL_REQUIRED）；
//   - 合并结果 B001 ≤5k tokens；P1 创建评审时带 merge_session_id 注入；
//   - P2 完成后写 capture_usage（GET /api/merge/sessions/{id}/usage 可查）。
package httpapi

import (
	"encoding/json"
	"net/http"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/resume"
)

func (s *Server) routesMerge() {
	m := s.mux
	m.HandleFunc("POST /api/merge/sessions", s.requireAuth(s.handleMergeCreate))
	m.HandleFunc("GET /api/merge/sessions", s.requireAuth(s.handleMergeList))
	m.HandleFunc("GET /api/merge/sessions/{id}", s.requireAuth(s.handleMergeGet))
	m.HandleFunc("PUT /api/merge/sessions/{id}", s.requireAuth(s.handleMergeUpdate))
	m.HandleFunc("GET /api/merge/sessions/{id}/usage", s.requireAuth(s.handleMergeUsage))
}

type mergeReq struct {
	CaptureIDs       []string `json:"capture_ids"`
	IncludeSensitive bool     `json:"include_sensitive"`
}

// handleMergeCreate 创建合并：POST /api/merge/sessions {capture_ids?, include_sensitive?}
// capture_ids 为空 → 自动取最近 40 条 active 记录（跳过 sensitive=high）。
func (s *Server) handleMergeCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req mergeReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法（可选 {\"capture_ids\":[\"we_...\"]}）")
		return
	}
	ms, err := s.Resume.CreateMergeSession(acc.ID, req.CaptureIDs, req.IncludeSensitive)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	// 埋点：证据合并（B001）真实创建成功；只放单号/条数/token 估算/截断标记。
	s.trackV71(acc.ID, "merge_created", map[string]any{
		"session_id": ms.ID,
		"captures":   ms.CaptureCount,
		"tokens":     ms.ContextTokensEst,
		"truncated":  ms.Truncated,
	})
	WriteJSON(w, http.StatusOK, map[string]any{
		"merge_session": ms,
		"note":          "B001 证据摘要已生成（≤5k tokens）；创建评审时传 merge_session_id 即可注入 P1",
	})
}

func (s *Server) handleMergeList(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	list, err := s.Resume.ListMergeSessions(acc.ID, 20)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"merge_sessions": list, "count": len(list)})
}

func (s *Server) handleMergeGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	ms, err := s.Resume.GetMergeSession(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	usage, _ := s.Resume.MergeSessionUsage(acc.ID, ms.ID)
	if usage == nil {
		usage = []resume.MergeUsage{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"merge_session": ms, "capture_usage": usage})
}

// handleMergeUpdate 重建合并（仅未用于评审的 session）。
func (s *Server) handleMergeUpdate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req mergeReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	ms, err := s.Resume.UpdateMergeSession(acc.ID, r.PathValue("id"), req.CaptureIDs, req.IncludeSensitive)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"merge_session": ms, "note": "已按新选取的证据重建 B001"})
}

// handleMergeUsage P2 完成后 capture_usage 落账查询。
func (s *Server) handleMergeUsage(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	ms, err := s.Resume.GetMergeSession(acc.ID, r.PathValue("id"))
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	usage, err := s.Resume.MergeSessionUsage(acc.ID, ms.ID)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	if usage == nil {
		usage = []resume.MergeUsage{}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"merge_session_id": ms.ID, "review_id": ms.ReviewID,
		"capture_usage": usage, "count": len(usage),
		"note": "capture_usage 在 P2 生成完成后写入（stage=generated）；未生成时为 0 行"})
}
