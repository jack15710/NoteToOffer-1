// turnstile.go — Cloudflare Turnstile 服务端校验（r130：quick-check / 注册 / 登录共用）。
package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
)

// turnstileClientIP 取 Turnstile 校验用的客户端 IP（Cloudflare 头优先，反代 XFF 次之）。
func turnstileClientIP(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); ip != "" {
		return ip
	}
	return clientIP(r)
}

// verifyTurnstile 校验 Turnstile token。TURNSTILE_SECRET 未配置时放行（本地开发）；
// 配置后 token 为空或校验失败一律拒绝。失败的错误码由调用方决定（注册/登录用 TURNSTILE_FAILED）。
func verifyTurnstile(token, ip string) bool {
	secret := strings.TrimSpace(os.Getenv("TURNSTILE_SECRET"))
	if secret == "" {
		return true
	}
	if strings.TrimSpace(token) == "" {
		return false
	}
	body := "secret=" + secret + "&response=" + token + "&remoteip=" + ip
	resp, err := http.Post("https://challenges.cloudflare.com/turnstile/v0/siteverify",
		"application/x-www-form-urlencoded", strings.NewReader(body))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var out struct {
		Success bool `json:"success"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) != nil {
		return false
	}
	return out.Success
}
