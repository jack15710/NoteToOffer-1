// cors.go — 跨域支持（Web 前端 app.notetooffer.com → api.notetooffer.com）。
// 允许来源由 CORS_ORIGINS 环境变量控制（逗号分隔）；未配置时用内置默认。
package httpapi

import (
	"net/http"
	"os"
	"strings"
)

func corsAllowedOrigins() map[string]bool {
	raw := strings.TrimSpace(os.Getenv("CORS_ORIGINS"))
	if raw == "" {
		raw = "https://app.notetooffer.com,https://notetooffer-web.pages.dev,http://localhost:3000,http://127.0.0.1:3000"
	}
	set := map[string]bool{}
	for _, o := range strings.Split(raw, ",") {
		if o = strings.TrimSpace(o); o != "" {
			set[o] = true
		}
	}
	return set
}

// withCORS 处理预检并给实际响应加 CORS 头。不匹配的来源不加头（浏览器自行拦截）。
func (s *Server) withCORS(next http.Handler) http.Handler {
	allowed := corsAllowedOrigins()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" && allowed[origin] {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Vary", "Origin")
			h.Set("Access-Control-Expose-Headers", "Content-Disposition, Content-Type")
			if r.Method == http.MethodOptions {
				h.Set("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
				reqHeaders := strings.TrimSpace(r.Header.Get("Access-Control-Request-Headers"))
				if reqHeaders == "" {
					reqHeaders = "Authorization,Content-Type,X-Requested-With,Idempotency-Key"
				}
				h.Set("Access-Control-Allow-Headers", reqHeaders)
				h.Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
