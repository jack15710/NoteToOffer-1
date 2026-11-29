// azure.go — Azure Neural TTS（SSML；移植自 alpha14 面试主控模块 tts/azure.go）。
// 输出格式 riff-16khz-16bit-mono-pcm-wav（WAV 管线直用）；语速经 <prosody> 注入人格。
package tts

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"pivotpath/server/internal/config"
)

func synthAzure(ctx context.Context, pc config.TTSProviderCfg, req SynthReq) ([]byte, string, error) {
	key := pc.Key
	if pc.KeyEnv != "" {
		if v := os.Getenv(pc.KeyEnv); v != "" {
			key = v
		}
	}
	if key == "" || pc.Region == "" {
		return nil, "", fmt.Errorf("tts azure: 缺少凭据（key + region / %s）", pc.KeyEnv)
	}
	voice := req.Voice
	if voice == "" {
		voice = pc.Voice
	}
	if voice == "" {
		voice = "zh-CN-XiaoxiaoNeural"
	}
	format := pc.OutputFormat
	if format == "" {
		format = "riff-16khz-16bit-mono-pcm-wav"
	}
	var esc bytes.Buffer
	if err := xml.EscapeText(&esc, []byte(req.Text)); err != nil {
		return nil, "", err
	}
	inner := esc.String()
	// 人格语速（coldstart 增量 I：persona.tts_rate → <prosody rate>）
	if req.Rate > 0 && req.Rate != 1 {
		rate := fmt.Sprintf("%g", req.Rate)
		inner = fmt.Sprintf("<prosody rate=%q>%s</prosody>", rate, inner)
	}
	ssml := fmt.Sprintf(`<speak version="1.0" xmlns="http://www.w3.org/2001/10/synthesis" xml:lang="zh-CN"><voice name="%s">%s</voice></speak>`, voice, inner)
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost,
		fmt.Sprintf("https://%s.tts.speech.microsoft.com/cognitiveservices/v1", pc.Region), strings.NewReader(ssml))
	if err != nil {
		return nil, "", err
	}
	hreq.Header.Set("Ocp-Apim-Subscription-Key", key)
	hreq.Header.Set("Content-Type", "application/ssml+xml")
	hreq.Header.Set("X-Microsoft-OutputFormat", format)
	hreq.Header.Set("User-Agent", "pivotpath-server")
	hc := &http.Client{Timeout: 30 * time.Second}
	resp, err := hc.Do(hreq)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, "", fmt.Errorf("tts azure http %d: %.200s", resp.StatusCode, string(msg))
	}
	audio, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil || len(audio) == 0 {
		return nil, "", fmt.Errorf("tts azure: 空响应")
	}
	return audio, "audio/wav", nil
}
