// anthropic.go — Anthropic Messages API（流式 SSE，v9.12.4）。
package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func (m *Manager) anthropicChat(ctx context.Context, model string, msgs []chatMessage, temperature float64, maxTokens int, baseURL, key string) (Resp, error) {
	system := ""
	out := make([]map[string]string, 0, len(msgs))
	for _, mm := range msgs {
		if mm.Role == "system" {
			system += mm.Content + "\n"
			continue
		}
		out = append(out, map[string]string{"role": mm.Role, "content": mm.Content})
	}
	if maxTokens <= 0 {
		maxTokens = 2048
	}
	body := map[string]any{"model": model, "max_tokens": maxTokens, "temperature": temperature, "messages": out, "stream": true}
	if strings.TrimSpace(system) != "" {
		body["system"] = strings.TrimSpace(system)
	}
	raw, _ := json.Marshal(body)
	url := strings.TrimRight(baseURL, "/") + "/v1/messages"
	started := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return Resp{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", key)
	req.Header.Set("anthropic-version", "2023-06-01")
	hc := m.hc
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return Resp{}, fmt.Errorf("anthropic: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return Resp{}, fmt.Errorf("anthropic: HTTP %d: %s", resp.StatusCode, clipBytes(b, 300))
	}
	var sb strings.Builder
	in, outTok := 0, 0
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var ev struct {
			Type  string `json:"type"`
			Delta struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"delta"`
			Message struct {
				Usage struct {
					InputTokens int `json:"input_tokens"`
				} `json:"usage"`
			} `json:"message"`
			Usage struct {
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(data), &ev) != nil {
			continue
		}
		switch ev.Type {
		case "message_start":
			in = ev.Message.Usage.InputTokens
		case "content_block_delta":
			sb.WriteString(ev.Delta.Text)
			emitStream(ctx, ev.Delta.Text)
		case "message_delta":
			outTok = ev.Usage.OutputTokens
		}
	}
	return Resp{Text: sb.String(), TokensIn: in, TokensOut: outTok, LatencyMs: time.Since(started).Milliseconds()}, nil
}

func clipBytes(b []byte, n int) string {
	s := string(b)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
