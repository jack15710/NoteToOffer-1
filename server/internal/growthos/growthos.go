// Package growthos Growth OS 域（运营自动化 + 人工待办）。
//
// 覆盖：CRM/Contacts、Campaigns、Content Studio、Channels/Scheduler、
// Human Task Center、Inbox/Reply、Automations、Attribution/Analytics、Compliance。
//
// 业务红线（代码内强制）：
//  1. 合规：suppression=1 / unsubscribed_at<>” 的联系人永不产生营销动作；
//     每联系人每周营销动作 ≤ 规则 FreqCapWeek（默认 2）。
//  2. 内容生成必须过 compliance lint：违规承诺 → risk_flags_json + status=pending（人工必审）；
//     模板只用〔〕占位，不编造真实案例/薪资数字。
//  3. assisted 平台（reddit/tiktok/linkedin/instagram）禁止自动登录/模拟点击：
//     只生成 ops_task + 可复制素材，scheduled_posts 状态置 assisted_pending。
//  4. 状态变更写 ops_task_events / post_attempts 审计；时间统一 UTC RFC3339 文本。
//  5. SQL 全参数化；列表查询 limit 上限 200。
//  6. LLM（slot G1/G2）失败必须优雅回落到模板，离线 demo 可用。
package growthos

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/secretbox"
)

/* ---------- Service ---------- */

// Service Growth OS 服务。Now 仅用于测试注入（nil 时取 time.Now）。
type Service struct {
	DB      *sql.DB          `json:"-"`
	LLM     *llm.Manager     `json:"-"`
	Now     func() time.Time `json:"-"`
	Reddit  *RedditClient    `json:"-"`
	X       *XClient         `json:"-"`
	Mailer  func(to, subject, body string) error `json:"-"`
	Secrets *secretbox.Box   `json:"-"`
}

// New 构造 Growth OS 服务。
func New(db *sql.DB, llmM *llm.Manager) *Service {
	return &Service{DB: db, LLM: llmM, Reddit: NewRedditClient(), X: NewXClient()}
}

/* ---------- 错误 ---------- */

// CodedError 带业务错误码的错误（路由层据此映射 HTTP 状态）。
type CodedError struct {
	Code string `json:"code"`
	Msg  string `json:"msg"`
}

// Error 实现 error。
func (e *CodedError) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Msg
}

// Err 构造带错误码的错误。
func Err(code, msg string) error { return &CodedError{Code: code, Msg: msg} }

// AsErr 提取业务错误码；非 CodedError 返回 ok=false。
func AsErr(err error) (code, msg string, ok bool) {
	var ce *CodedError
	if errors.As(err, &ce) && ce != nil {
		return ce.Code, ce.Msg, true
	}
	return "", "", false
}

// internalErr 把底层错误收敛为 INTERNAL（避免把 sql 细节散落到路由层）。
func internalErr(op string, err error) error {
	if err == nil {
		return nil
	}
	return Err("INTERNAL", op+"失败："+err.Error())
}

/* ---------- 通用小工具 ---------- */

// now 统一取 UTC 时间；测试可注入 s.Now。
func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// ts 统一时间落库格式：UTC RFC3339 文本。
func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// newID 生成带前缀的随机 ID（不依赖全局计数器，避免并发碰撞）。
func newID(prefix string) string {
	var b [10]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand 不可用时退化为纳秒时间戳（仍保证唯一性足够 demo 使用）。
		return prefix + "_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}

// normalizeEmail 邮箱规范化：去空白 + 小写。
func normalizeEmail(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// validEmail 轻量邮箱合法性校验（不引入全局正则；拒绝空格/多 @/无点域名）。
func validEmail(email string) bool {
	if email == "" || len(email) > 254 {
		return false
	}
	if strings.ContainsAny(email, " \t\r\n<>\"") {
		return false
	}
	at := strings.IndexByte(email, '@')
	if at <= 0 || at != strings.LastIndexByte(email, '@') || at == len(email)-1 {
		return false
	}
	local, domain := email[:at], email[at+1:]
	if local == "" || domain == "" {
		return false
	}
	if strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return false
	}
	if strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return false
	}
	dot := strings.LastIndexByte(domain, '.')
	if dot <= 0 || dot == len(domain)-1 || len(domain)-dot-1 < 2 {
		return false
	}
	return true
}

// normalizeLimit 列表 limit 归一：<=0 取 default，上限 200。
func normalizeLimit(limit, def int) int {
	if limit <= 0 {
		limit = def
	}
	if limit > 200 {
		limit = 200
	}
	return limit
}

// parseTimeString 解析宽松时间入参（无时区按 UTC 解析）。
// 布局表放函数内，避免包级可变状态。
func parseTimeString(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, errors.New("时间为空")
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02T15:04",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("无法解析时间 %q（要求 RFC3339 或 2006-01-02[ 15:04[:05]]）", raw)
}

// normalizeTimeString 可选时间入参归一：空串保持空串。
func normalizeTimeString(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	t, err := parseTimeString(raw)
	if err != nil {
		return "", err
	}
	return ts(t), nil
}

// marshalJSON 序列化（nil 值由调用方先归一为空容器）。
func marshalJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// decodeStringSlice 容错解析字符串数组；坏数据返回空数组。
func decodeStringSlice(raw string) []string {
	out := []string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []string{}
	}
	if out == nil {
		out = []string{}
	}
	return out
}

// decodeStringMap 容错解析 string→string map。
func decodeStringMap(raw string) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return map[string]string{}
	}
	if out == nil {
		out = map[string]string{}
	}
	return out
}

// decodeAnyMap 容错解析任意 JSON 对象。
func decodeAnyMap(raw string) map[string]any {
	out := map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return map[string]any{}
	}
	if out == nil {
		out = map[string]any{}
	}
	return out
}

// clipRunes 按字符截断（避免切坏 UTF-8）。
func clipRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// withCtx 防止调用方传 nil ctx 导致 LLM 层 panic。
func withCtx(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
