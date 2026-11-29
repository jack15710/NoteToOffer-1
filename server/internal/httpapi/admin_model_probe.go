package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"
)

type modelProbeRequest struct {
	ID     string `json:"id"`
	Prompt string `json:"prompt"`
}

// modelProbeResponse 是后台抽屉的稳定 JSON 契约；永不返回 Key/请求头。
type modelProbeResponse struct {
	OK              bool    `json:"ok"`
	Error           string  `json:"error,omitempty"`
	ModelID         string  `json:"model_id"`
	Name            string  `json:"name"`
	Provider        string  `json:"provider"`
	Model           string  `json:"model"`
	BaseURL         string  `json:"base_url"`
	Route           string  `json:"route"`
	KeySource       string  `json:"key_source"`
	KeySourceDetail string  `json:"key_source_detail"`
	Reply           string  `json:"reply,omitempty"`
	LatencyMs       int64   `json:"latency_ms"`
	TokensIn        int     `json:"tokens_in"`
	TokensOut       int     `json:"tokens_out"`
	CostYuan        float64 `json:"cost_yuan"`
}

// handleAdminModelProbe POST /admin/platform/ai/models/probe
// 独立抽屉使用：发任意试发内容到指定 wf_models 条目；不走保存表单 submit。
func (s *Server) handleAdminModelProbe(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req modelProbeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, "请求体不合法", http.StatusBadRequest)
		return
	}
	id := strings.TrimSpace(req.ID)
	prompt := strings.TrimSpace(req.Prompt)
	if id == "" || prompt == "" {
		http.Error(w, "模型 ID 和试发内容不能为空", http.StatusBadRequest)
		return
	}
	var name, prov, model, base, keyEnv, apiKey string
	err := s.Admin2.DB.QueryRow(`SELECT name,provider,model,base_url,api_key_env,api_key FROM wf_models WHERE id=?`, id).
		Scan(&name, &prov, &model, &base, &keyEnv, &apiKey)
	if err != nil {
		http.Error(w, "模型条目不存在", http.StatusNotFound)
		return
	}
	keySource, detail := "none", "none"
	if strings.TrimSpace(apiKey) != "" {
		keySource, detail = "entry", "entry:db"
	} else if strings.TrimSpace(keyEnv) != "" && os.Getenv(keyEnv) != "" {
		keySource, detail = "entry", "env:"+keyEnv
	}
	resp := modelProbeResponse{OK: false, ModelID: id, Name: name, Provider: prov, Model: model, BaseURL: base,
		Route: "wf_models:" + id, KeySource: keySource, KeySourceDetail: detail}
	if s.LLM == nil {
		resp.Error = "LLM manager 未初始化"
		WriteJSON(w, http.StatusOK, resp)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	pr, perr := s.LLM.ProbeDBModel(ctx, id, prompt)
	if pr != nil {
		resp.Provider, resp.Model, resp.BaseURL = pr.Provider, pr.Model, pr.BaseURL
		resp.KeySource, resp.KeySourceDetail = pr.KeySource, pr.KeySourceDetail
		resp.Reply, resp.LatencyMs = pr.Reply, pr.LatencyMs
		resp.TokensIn, resp.TokensOut, resp.CostYuan = pr.TokensIn, pr.TokensOut, pr.CostYuan
	}
	if perr != nil {
		resp.Error = perr.Error()
		WriteJSON(w, http.StatusOK, resp)
		return
	}
	resp.OK = true
	WriteJSON(w, http.StatusOK, resp)
}
