// llm_ping.go — 运维诊断：从服务端实际发一次极小模型调用，验证出网与供应商连通性。
package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

)

// handleLLMPing GET /api/admin/llm/ping?slot=P1_REVIEW_EN
func (s *Server) handleLLMPing(w http.ResponseWriter, r *http.Request) {
	slot := strings.TrimSpace(r.URL.Query().Get("slot"))
	if slot == "" {
		slot = "P1_REVIEW_EN"
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	resp, err := s.LLM.CompleteText(ctx, "admin-llm-ping", slot, "You are a connectivity probe. Reply with one word.", "ping", 8, 0)
	ms := time.Since(start).Milliseconds()
	if err != nil {
		WriteJSON(w, http.StatusOK, map[string]any{
			"ok": false, "slot": slot, "latency_ms": ms, "error": err.Error(),
		})
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok": true, "slot": slot, "latency_ms": ms, "chars": len([]rune(resp.Text)),
	})
}
