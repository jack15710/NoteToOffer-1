// Package notify 邮件发送（验证码等事务性邮件）。
// 供应商：Resend（HTTP，RESEND_API_KEY + NOTIFY_FROM）；未配置时只写日志（开发/演示）。
package notify

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

// Sender 发送一封纯文本邮件。
type Sender func(to, subject, body string) error

// FromEnv 按环境变量构造；未配置返回 nil（调用方回落到日志）。
func FromEnv() Sender {
	key := strings.TrimSpace(os.Getenv("RESEND_API_KEY"))
	from := strings.TrimSpace(os.Getenv("NOTIFY_FROM"))
	if key == "" || from == "" {
		return nil
	}
	return func(to, subject, body string) error {
		payload, _ := json.Marshal(map[string]any{"from": from, "to": []string{to}, "subject": subject, "text": body})
		req, err := http.NewRequest("POST", "https://api.resend.com/emails", bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			return fmt.Errorf("resend %d: %s", resp.StatusCode, string(b))
		}
		return nil
	}
}

// LogSender 开发用：只写日志。
var LogSender Sender = func(to, subject, body string) error {
	log.Printf("[notify] to=%s subject=%q\n%s", to, subject, body)
	return nil
}
