// inputlimit.go — v3.9.5 入参防滥用（截断语义，API 边界第一道闸）。
//
// 分层纪律：
//
//	本层（httpapi）：按 config input_limits 截断——超长内容静默截断不再拒单
//	  （防滥用：LLM 成本/DB 膨胀/提示词注入面全部受控）；
//	业务层（deepdig/interview）：min/max 校验维持拒绝语义（太短仍是真错误）。
//	截断先行：远超上限的简历（如测试用的 3 万字“炮弹”，非上限！上限仍是 3000）
//	  先截到 3000 再过业务校验，不再触发“超长”拒单。
//
// 请求体上限三档制（withBase 挂载，v3.9.5 收紧：原 4MB/72MB 过松）：
//
//	/api/admin/*                            8MB  —— 试发台 ASR 试转写收 base64 wav
//	/api/interview/sessions/*/answer-audio  32MB —— multipart WAV 云轨（免 base64 膨胀）
//	其余（App 文本接口）                  64KB —— 最坏合法 body≈20KB（3000字中文 UTF-8 9KB
//	  × JSON 转义最坏 2x），3 倍冗余；10KB 不可行——会误伤满额合法简历。
//	64KB 档隐含行为：简历超约 9600 字直接 400（App 输入框已预截 3000，此闸只拦
//	“绕过 App 直打 API”的恶意大包）。超限 → MaxBytesReader 读错误 → JSON/multipart
//	解析失败 → 400。数值全部在 config input_limits，0 = 用内置默认。
package httpapi

import (
	"net/http"
	"strings"
)

// clampRunes 按“字”截断（中文友好：rune 计数而非字节）；max<=0 不限。
// 快路径：字节长度不超 max 时 rune 数必不超 max，免转 []rune。
func clampRunes(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// clampInput 服务端当前配置的截断器（handler 里 s.clampResume 之类的实现源）
type inputClamp struct{ resume, jd, answer, generic int }

func (s *Server) inputClamp() inputClamp {
	il := s.Cfg.Server().InputLimits
	return inputClamp{resume: il.ResumeMaxChars, jd: il.JDMaxChars, answer: il.AnswerMaxChars, generic: il.GenericMaxChars}
}

// bodyLimitFor 请求体上限（字节），三档制，每请求读热更配置。
func (s *Server) bodyLimitFor(path string) int64 {
	il := s.Cfg.Server().InputLimits
	if strings.HasPrefix(path, "/api/admin/") {
		return int64(il.AdminBodyMaxBytes)
	}
	if strings.HasPrefix(path, "/api/interview/sessions/") && strings.HasSuffix(path, "/answer-audio") {
		return int64(il.AudioBodyMaxBytes)
	}
	// 支付 provider webhook 的签名覆盖原始 body，不能被 64KB 文本闸截断；handler 内仍限 1MB。
	if path == "/api/webhook/creem" {
		return 1 << 20
	}
	return int64(il.BodyMaxBytes)
}

// wrapBodyLimit 请求体上限包裹（withBase 内层：日志仍记录原请求）
func (s *Server) wrapBodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.ContentLength != 0 {
			r.Body = http.MaxBytesReader(w, r.Body, s.bodyLimitFor(r.URL.Path))
		}
		next.ServeHTTP(w, r)
	})
}
