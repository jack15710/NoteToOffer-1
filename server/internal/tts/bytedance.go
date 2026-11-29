// bytedance.go — 字节火山引擎 大模型语音合成（HTTP v1 单发，base64 返回）。
// 协议：POST https://openspeech.bytedance.com/api/v1/tts
//   Authorization: Bearer;{access_token}（火山特殊格式：Bearer 后带分号）
//   Resource-Id: volc.service_type.10029（大模型语音合成）
//   响应 {"code":3000,"data":"<base64 audio>","message":"success"}
package tts

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"pivotpath/server/internal/config"
)

type bdRequest struct {
	App struct {
		AppID  string `json:"appid"`
		Token  string `json:"token"`
		Cluster string `json:"cluster"`
	} `json:"app"`
	User    map[string]string `json:"user"`
	Audio   struct {
		VoiceType  string  `json:"voice_type"`
		Encoding   string  `json:"encoding"`
		SpeedRatio float64 `json:"speed_ratio"`
	} `json:"audio"`
	Request struct {
		ReqID     string `json:"reqid"`
		Text      string `json:"text"`
		TextType  string `json:"text_type"`
		Operation string `json:"operation"`
	} `json:"request"`
}

func synthBytedance(ctx context.Context, pc config.TTSProviderCfg, req SynthReq) ([]byte, string, error) {
	token := pc.APIKey
	if pc.APIKeyEnv != "" {
		if v := os.Getenv(pc.APIKeyEnv); v != "" {
			token = v
		}
	}
	if token == "" || pc.AppID == "" {
		return nil, "", fmt.Errorf("tts bytedance: 缺少凭据（api_key/app_id 或 %s）", pc.APIKeyEnv)
	}
	voice := req.Voice
	if voice == "" {
		voice = pc.Voice
	}
	rate := req.Rate
	if rate <= 0 {
		rate = 1.0
	}
	encoding := pc.OutputFormat
	if encoding == "" {
		encoding = "wav"
	}

	var b bdRequest
	b.App.AppID, b.App.Token, b.App.Cluster = pc.AppID, "access_token", orStr(pc.Cluster, "volcano_tts")
	b.User = map[string]string{"uid": "pivotpath"}
	b.Audio.VoiceType, b.Audio.Encoding, b.Audio.SpeedRatio = voice, encoding, rate
	b.Request.ReqID = fmt.Sprintf("pp-%d", time.Now().UnixNano())
	b.Request.Text, b.Request.TextType, b.Request.Operation = req.Text, "plain", "query"

	body, _ := json.Marshal(b)
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://openspeech.bytedance.com/api/v1/tts", bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	hreq.Header.Set("Authorization", "Bearer;"+token)
	hreq.Header.Set("Resource-Id", "volc.service_type.10029")
	hreq.Header.Set("Content-Type", "application/json")
	hc := &http.Client{Timeout: 60 * time.Second}
	resp, err := hc.Do(hreq)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("tts bytedance http %d: %.200s", resp.StatusCode, string(raw))
	}
	var out struct {
		Code    int    `json:"code"`
		Data    string `json:"data"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, "", fmt.Errorf("tts bytedance 响应解析失败: %w", err)
	}
	if out.Code != 3000 {
		return nil, "", fmt.Errorf("tts bytedance code %d: %s", out.Code, out.Message)
	}
	audio, err := base64.StdEncoding.DecodeString(out.Data)
	if err != nil {
		return nil, "", fmt.Errorf("tts bytedance 音频解码失败: %w", err)
	}
	return audio, "audio/wav", nil // encoding=wav 时容器为 WAV
}

func orStr(v, def string) string {
	if v != "" {
		return v
	}
	return def
}
