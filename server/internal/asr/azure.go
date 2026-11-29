// azure.go — Azure Speech 短音频识别（REST v1 单发；16k mono wav 内联）。
// 协议：POST https://{region}.stt.speech.microsoft.com/speech/recognition/conversation/cognitiveservices/v1?language=zh-CN&format=simple
//   Ocp-Apim-Subscription-Key + Content-Type: audio/wav; codecs=audio/pcm; samplerate=16000
// v3.9.11：改收合并后的供应商参数副本（条目级 key/region 已由网关合并优先）。
package asr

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

func transcribeAzure(ctx context.Context, pc config.ASRProviderCfg, audio []byte) (string, error) {
        key := pc.Key
        if pc.KeyEnv != "" {
                if v := os.Getenv(pc.KeyEnv); v != "" {
                        key = v
                }
        }
        if key == "" || pc.Region == "" {
                return "", fmt.Errorf("asr azure: 缺少凭据（编辑 ASR 条目填 Key + Region；或供应商级 asr.providers.azure）")
        }
        lang := orStr(pc.Language, "zh-CN")
        url := fmt.Sprintf("https://%s.stt.speech.microsoft.com/speech/recognition/conversation/cognitiveservices/v1?language=%s&format=simple", pc.Region, lang)
        req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(audio))
        if err != nil {
                return "", err
        }
        req.Header.Set("Ocp-Apim-Subscription-Key", key)
        req.Header.Set("Content-Type", "audio/wav; codecs=audio/pcm; samplerate=16000")
        req.Header.Set("Accept", "application/json")
        hc := &http.Client{Timeout: 60 * time.Second}
        resp, err := hc.Do(req)
        if err != nil {
                return "", err
        }
        defer resp.Body.Close()
        raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
        if resp.StatusCode != http.StatusOK {
                return "", fmt.Errorf("asr azure http %d: %.200s", resp.StatusCode, string(raw))
        }
        var out struct {
                RecognitionStatus string `json:"RecognitionStatus"`
                DisplayText        string `json:"DisplayText"`
        }
        if err := json.Unmarshal(raw, &out); err != nil {
                return "", fmt.Errorf("asr azure 响应解析失败: %w", err)
        }
        if out.RecognitionStatus != "Success" {
                return "", fmt.Errorf("asr azure: %s", out.RecognitionStatus)
        }
        return out.DisplayText, nil
}
