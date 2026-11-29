// llmlog.go — 真实 LLM 调用的原始留证（v3.5.1，移植主控 alpha10 纪律）。
//
// 主控生产事故的教训全部沉淀在这里："大模型输出 2000 多字就不动了"这类问题，
// 靠事后回忆永远查不清——所有请求体/响应/耗时/参数成对落盘，每条结果自带
// 可直接执行的 curl 命令：export LLM_API_KEY=你的key 后原样复现这次调用。
//
// 纪律（与主控同源）：
//   - API KEY 永不落盘——文件里只出现脱敏掩码，curl 命令用 $LLM_API_KEY 占位；
//   - 每次调用（含退避重试的每次 attempt）成对写两个文件：
//     {HHMMSSmmm}_{slot}_a{n}_body.json  纯请求体（curl --data @ 直接可用）
//     {HHMMSSmmm}_{slot}_a{n}_res.json   结果元数据 + 完整输出 + curl 命令
//   - 按天分目录 data/llm_logs/YYYY-MM-DD/；keep_files/keep_days 热调裁剪
//     （server.json model.llm_log，默认开/200/14）；
//   - 调用前先落 body（hang 住/进程被杀也有据可查）。
package llm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// CallLogger 原始调用留证器（nil-safe：所有方法对 nil 接收器直接返回）。
// Enabled/KeepF/KeepD 为热调闭包（读 server.json model.llm_log）。
type CallLogger struct {
	Dir     string      // 根目录（data/llm_logs）
	Enabled func() bool // 热调：model.llm_log.enabled（默认开）
	KeepF   func() int  // 热调：keep_files（当天文件数上限，默认 200）
	KeepD   func() int  // 热调：keep_days（默认 14，按天目录保留）

	mu sync.Mutex // 文件名时间戳唯一性 + 裁剪互斥
}

// MaskKey KEY 脱敏：sk-abcdefghijk → sk-ab****ijk（日志文件里唯一允许出现的形式）
func MaskKey(k string) string {
	if len(k) <= 8 {
		return strings.Repeat("*", len(k))
	}
	return k[:6] + "****" + k[len(k)-4:]
}

func (l *CallLogger) enabled() bool {
	return l != nil && l.Dir != "" && (l.Enabled == nil || l.Enabled())
}

func (l *CallLogger) keepFiles() int {
	if l != nil && l.KeepF != nil {
		if n := l.KeepF(); n > 0 {
			return n
		}
	}
	return 200
}

func (l *CallLogger) keepDays() int {
	if l != nil && l.KeepD != nil {
		if n := l.KeepD(); n > 0 {
			return n
		}
	}
	return 14
}

// dayDir 当天目录（懒创建）
func (l *CallLogger) dayDir() string {
	d := filepath.Join(l.Dir, time.Now().Format("2006-01-02"))
	_ = os.MkdirAll(d, 0o755)
	return d
}

// LogRequest 请求发出前写纯 body 文件（返回文件名供 res 引用与 curl 使用）。
func (l *CallLogger) LogRequest(slot string, attempt int, model string, rawBody []byte) string {
	if !l.enabled() {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	t := time.Now()
	name := fmt.Sprintf("%s%03d_%s_a%d_body.json", t.Format("150405"), t.Nanosecond()/1e6, strings.ToLower(slot), attempt)
	if err := os.WriteFile(filepath.Join(l.dayDir(), name), rawBody, 0o644); err != nil {
		return ""
	}
	return name
}

// CallResult 一次调用结束后的全部留证（缓存计量与截断判定第一手证据）
type CallResult struct {
	Kind                string `json:"slot"`
	Model               string `json:"model"`
	Attempt             int    `json:"attempt"`
	Stream              bool   `json:"stream"`
	StartedAt           string `json:"started_at"`
	DurationMS          int64  `json:"duration_ms"`
	URL                 string `json:"url"`
	HTTPStatus          int    `json:"http_status"`
	FinishReason        string `json:"finish_reason,omitempty"`
	ContentChars        int    `json:"content_chars"`
	SSEChunks           int    `json:"sse_chunks,omitempty"`
	TokensIn            int    `json:"tokens_in"`
	TokensOut           int    `json:"tokens_out"`
	CachedTokens        int    `json:"cached_tokens"`
	CacheMode           string `json:"cache_mode,omitempty"`
	Error               string `json:"error,omitempty"`
	Truncated           bool   `json:"truncated"`
	MaxTokens           int    `json:"max_tokens"`
	MaxTokensDowngraded int    `json:"max_tokens_downgraded,omitempty"`
	AuthShown           string `json:"auth_shown"` // 脱敏后的 KEY 形态（仅展示）
	BodyFile            string `json:"body_file"`
	Curl                string `json:"curl"`
	CurlNote            string `json:"curl_note"`
	Content             string `json:"content"` // 模型完整输出（含半截）——排查截断的第一手证据
}

// LogResult 调用结束（成功/失败/截断/超时一律）写结果文件。
func (l *CallLogger) LogResult(r CallResult, bodyFile string) {
	if !l.enabled() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if bodyFile == "" {
		bodyFile = r.BodyFile
	}
	r.BodyFile = bodyFile
	// curl 复现命令按鉴权形态生成：Azure OpenAI 用 api-key 头，其余 OpenAI 兼容/Bearer。
	authHeader := "-H 'Authorization: Bearer $LLM_API_KEY'"
	if strings.HasPrefix(r.AuthShown, "api-key:") {
		authHeader = "-H 'api-key: $LLM_API_KEY'"
	}
	r.Curl = fmt.Sprintf("curl -N '%s' %s -H 'Content-Type: application/json' --data @%s", r.URL, authHeader, bodyFile)
	r.CurlNote = "在 body 文件所在目录执行：export LLM_API_KEY=你的key，然后原样粘贴 curl 即可复现这次调用"
	t := time.Now()
	name := fmt.Sprintf("%s%03d_%s_a%d_res.json", t.Format("150405"), t.Nanosecond()/1e6, strings.ToLower(r.Kind), r.Attempt)
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(l.dayDir(), name), b, 0o644)
	l.prune()
}

// prune 裁剪：当天目录文件数超上限删最老；根目录下超保留期的日期目录整删。
func (l *CallLogger) prune() {
	// 1) 当天目录文件数
	entries, err := os.ReadDir(l.dayDir())
	if err == nil {
		if n := len(entries); n > l.keepFiles() {
			sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
			for _, e := range entries[:n-l.keepFiles()] {
				_ = os.Remove(filepath.Join(l.dayDir(), e.Name()))
			}
		}
	}
	// 2) 过期日期目录
	dirs, err := os.ReadDir(l.Dir)
	if err != nil {
		return
	}
	cutoff := time.Now().AddDate(0, 0, -l.keepDays()).Format("2006-01-02")
	for _, d := range dirs {
		if !d.IsDir() || len(d.Name()) != 10 || d.Name() >= cutoff {
			continue
		}
		_ = os.RemoveAll(filepath.Join(l.Dir, d.Name()))
	}
}
