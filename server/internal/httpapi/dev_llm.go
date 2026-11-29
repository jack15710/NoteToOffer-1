// dev_llm.go — r118 开发用的"任意提示词打任意模型"端点。
//
// 存在的理由：模型 Key 只在服务进程的环境变量里（wf_models.api_key 为空，
// 靠 api_key_env 从进程环境读），外部脚本无法直接调模型。做提示词实验
// （例如"DeepSeek 能不能造出高质量 JD"）必须借服务的进程跑。
//
// 安全：仅 `/api/admin/*` 下、需 admin token；只做单次补全，不落库、不进业务表。
// 关闭：环境变量 PIVOTPATH_DEV_LLM=0 时不注册（默认注册，方便实验）。
package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type devLLMReq struct {
	ModelID     string  `json:"model_id"`
	Prompt      string  `json:"prompt"`
	System      string  `json:"system"`
	Temperature float64 `json:"temperature"`
	MaxTokens   int     `json:"max_tokens"`
}

func (s *Server) handleDevLLM(w http.ResponseWriter, r *http.Request) {
	var req devLLMReq
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "请求体不合法: "+err.Error())
		return
	}
	req.ModelID = strings.TrimSpace(req.ModelID)
	req.Prompt = strings.TrimSpace(req.Prompt)
	if req.ModelID == "" || req.Prompt == "" {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "model_id / prompt 必填")
		return
	}
	if req.MaxTokens <= 0 || req.MaxTokens > 16000 {
		req.MaxTokens = 2048
	}
	if req.Temperature <= 0 {
		req.Temperature = 0.2
	}
	start := time.Now()
	text, err := s.devChat(req)
	if err != nil {
		WriteErr(w, http.StatusBadGateway, CodeInternal, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"model_id": req.ModelID,
		"text":     text,
		"ms":       time.Since(start).Milliseconds(),
		"chars":    len([]rune(text)),
	})
}

// devChat 单次补全：读 wf_models 的 provider/base/key_env，按 provider 组装请求。
func (s *Server) devChat(req devLLMReq) (string, error) {
	var name, prov, model, base, keyEnv, apiKey string
	err := s.Admin2.DB.QueryRow(
		`SELECT name,provider,model,base_url,api_key_env,api_key FROM wf_models WHERE id=?`,
		req.ModelID).Scan(&name, &prov, &model, &base, &keyEnv, &apiKey)
	if err != nil {
		return "", fmt.Errorf("模型不存在: %w", err)
	}
	key := ""
	if keyEnv != "" {
		key = strings.TrimSpace(os.Getenv(keyEnv))
	}
	if key == "" {
		key = strings.TrimSpace(apiKey)
	}
	if key == "" {
		return "", fmt.Errorf("模型 %s 没有可用 Key（环境变量 %s 为空，wf_models 里也没填）", model, keyEnv)
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return "", fmt.Errorf("模型 %s 没配 base_url", model)
	}

	var url string
	var body map[string]any
	headers := map[string]string{"Content-Type": "application/json"}
	if prov == "anthropic" || strings.Contains(strings.ToLower(base), "anthropic") {
		url = base + "/v1/messages"
		headers["x-api-key"] = key
		headers["anthropic-version"] = "2023-06-01"
		body = map[string]any{
			"model": model, "max_tokens": req.MaxTokens, "temperature": req.Temperature,
			"messages": []map[string]string{{"role": "user", "content": req.Prompt}},
		}
		if req.System != "" {
			body["system"] = req.System
		}
	} else {
		url = base + "/chat/completions"
		headers["Authorization"] = "Bearer " + key
		msgs := []map[string]string{}
		if req.System != "" {
			msgs = append(msgs, map[string]string{"role": "system", "content": req.System})
		}
		msgs = append(msgs, map[string]string{"role": "user", "content": req.Prompt})
		body = map[string]any{
			"model": model, "messages": msgs, "max_tokens": req.MaxTokens,
			"temperature": req.Temperature, "stream": false,
		}
	}
	raw, _ := json.Marshal(body)
	hr, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	for k, v := range headers {
		hr.Header.Set(k, v)
	}
	hc := &http.Client{Timeout: 120 * time.Second}
	resp, err := hc.Do(hr)
	if err != nil {
		return "", fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		if len(rb) > 400 {
			rb = rb[:400]
		}
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(rb))
	}
	if prov == "anthropic" {
		var out struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		}
		_ = json.Unmarshal(rb, &out)
		var b strings.Builder
		for _, c := range out.Content {
			b.WriteString(c.Text)
		}
		return b.String(), nil
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	_ = json.Unmarshal(rb, &out)
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("响应无 choices: %s", string(rb[:min(len(rb), 300)]))
	}
	return out.Choices[0].Message.Content, nil
}
