// aliyun.go — 阿里云百炼 CosyVoice 语音合成（DashScope HTTP，产物 URL 回源下载）。
// 协议：POST https://dashscope.aliyuncs.com/api/v1/services/aigc/multimodal-generation/generation
//   {"model":"cosyvoice-v2","input":{"text":"…"},"parameters":{"voice":"…","format":"wav"}}
//   响应 output.audio.url（24h 有效）→ GET 下载音频。
package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"pivotpath/server/internal/config"
)

func synthAliyun(ctx context.Context, pc config.TTSProviderCfg, req SynthReq) ([]byte, string, error) {
	key := pc.APIKey
	if pc.APIKeyEnv != "" {
		if v := os.Getenv(pc.APIKeyEnv); v != "" {
			key = v
		}
	}
	if key == "" {
		return nil, "", fmt.Errorf("tts aliyun: 缺少密钥（api_key 或 %s）", pc.APIKeyEnv)
	}
	voice := req.Voice
	if voice == "" {
		voice = pc.Voice
	}
	if voice == "" {
		voice = "longxiaochun"
	}
	format := pc.OutputFormat
	if format == "" {
		format = "wav"
	}
	model := "cosyvoice-v2"
	if voice != "" && len(voice) > 12 && voice[0:5] == "cosyv" {
		model = voice // voice 字段直接给了模型名（后台配置宽容）
	}
	payload := map[string]any{
		"model": model,
		"input": map[string]any{"text": req.Text},
		"parameters": map[string]any{
			"voice":  voice,
			"format": format,
		},
	}
	body, _ := json.Marshal(payload)
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://dashscope.aliyuncs.com/api/v1/services/aigc/multimodal-generation/generation", bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	hreq.Header.Set("Authorization", "Bearer "+key)
	hreq.Header.Set("Content-Type", "application/json")
	hc := &http.Client{Timeout: 60 * time.Second}
	resp, err := hc.Do(hreq)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("tts aliyun http %d: %.200s", resp.StatusCode, string(raw))
	}
	var out struct {
		Output struct {
			Audio struct {
				URL string `json:"url"`
			} `json:"audio"`
		} `json:"output"`
		Code      string `json:"code"`
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, "", fmt.Errorf("tts aliyun 响应解析失败: %w", err)
	}
	if out.Output.Audio.URL == "" {
		return nil, "", fmt.Errorf("tts aliyun: 无音频 URL（%s %s）", out.Code, out.Message)
	}
	dl, err := http.NewRequestWithContext(ctx, http.MethodGet, out.Output.Audio.URL, nil)
	if err != nil {
		return nil, "", err
	}
	dresp, err := hc.Do(dl)
	if err != nil {
		return nil, "", err
	}
	defer dresp.Body.Close()
	audio, err := io.ReadAll(io.LimitReader(dresp.Body, 8<<20))
	if err != nil || len(audio) == 0 {
		return nil, "", fmt.Errorf("tts aliyun: 音频下载失败")
	}
	return audio, "audio/wav", nil
}
