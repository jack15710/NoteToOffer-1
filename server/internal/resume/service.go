// Package resume — v7.1 快照/评审/重写服务（B1–B8）。
package resume

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/llm"
)

// LLMClient resume 包对模型管理器的最小依赖（生产 = *llm.Manager；单测可替换为假实现）。
type LLMClient interface {
	CompleteText(ctx context.Context, accountID, slot, system, user string, maxTokens int, temperature float64) (llm.Resp, error)
}

type Service struct {
	DB      *sql.DB
	LLM     LLMClient
	Cfg     *config.Manager
	DataDir string
	Ent     *entitlements.Service // r11：唯一配额/层级入口（review/diag/align/direction/merge）

	// Emit 服务端埋点钩子（httpapi 注入 analytics.Record；nil = 不记录）。
	// 只在真实业务成功/失败点调用，只传 ID/枚举/计数/时长；见 events.go。
	Emit func(name, accountID string, props map[string]any)

	// r107：P1 流式进度（评审进行中 GET review 下发的「已讨论字数」）。
	progressMu sync.Mutex
	progress   map[string]*llm.CharsCounter

	// asyncRewrite 是异步启动钩子（生产 nil → go RunRewrite；单测可替换为 no-op，
	// 避免 StartRewrite 的配额/幂等断言被后台 P2 调用干扰）。仅 StartRewrite 使用。
	asyncRewrite func(id string)
}

func New(db *sql.DB, llmM *llm.Manager, cfg *config.Manager, dataDir string) *Service {
	s := &Service{DB: db, Cfg: cfg, DataDir: dataDir, Ent: entitlements.New(db)}
	if llmM != nil { // 避免把 typed-nil 装进接口（单测 New(..., nil, ...)）
		s.LLM = llmM
	}
	return s
}

func nowISO() string { return time.Now().UTC().Format(time.RFC3339) }

func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func marshal(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func capRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// capTokens 粗略按 4 字符/token 截断（B001 ≤5k tokens）。
// 截断标记本身也计入预算——保证返回正文严格 ≤ tokens*4 字符（含标记），估算 ≤ tokens。
func capTokens(s string, tokens int) (string, bool) {
	if tokens <= 0 {
		return s, false
	}
	maxRunes := tokens * 4
	r := []rune(s)
	if len(r) <= maxRunes {
		return s, false
	}
	const suffix = "\n[truncated: brag/capture context exceeds token cap]"
	keep := maxRunes - len([]rune(suffix))
	if keep < 0 {
		keep = 0
	}
	return string(r[:keep]) + suffix, true
}

func nullStr(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func errf(format string, a ...any) error { return fmt.Errorf(format, a...) }

// tailRunes 返回末尾 n 个字符（诊断日志用，不改变业务）。
func tailRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

// progressStart 注册一次评审的流式字符计数器（P1 运行期间供 GET review 读取）。
func (s *Service) progressStart(reviewID string, ctr *llm.CharsCounter) {
	if s == nil || reviewID == "" || ctr == nil {
		return
	}
	s.progressMu.Lock()
	if s.progress == nil {
		s.progress = map[string]*llm.CharsCounter{}
	}
	s.progress[reviewID] = ctr
	s.progressMu.Unlock()
}

// progressStop 清理计数器。
func (s *Service) progressStop(reviewID string) {
	if s == nil {
		return
	}
	s.progressMu.Lock()
	delete(s.progress, reviewID)
	s.progressMu.Unlock()
}

// progressChars 当前已输出字符数（不在运行中返回 -1）。
func (s *Service) progressChars(reviewID string) int64 {
	if s == nil {
		return -1
	}
	s.progressMu.Lock()
	ctr := s.progress[reviewID]
	s.progressMu.Unlock()
	if ctr == nil {
		return -1
	}
	return ctr.Load()
}
