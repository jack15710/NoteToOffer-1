// events.go — v7.1 服务端埋点（resume 域）：只产生事件，不依赖 analytics 包。
//
// 纪律（PRODUCTION-READINESS-v7.1 §2 P0-2）：
//   - 只在真实业务成功/失败点调用（落库成功 / 状态翻 done 或 failed），不写假事件；
//   - 属性只放 ID / 枚举 / 计数 / 时长；禁止简历正文、姓名、邮箱、电话、JD 原文；
//   - 失败事件只带稳定 error_code 枚举，不放大模型/供应商原文；
//   - 事件名必须命中 analytics.EventNames；由 httpapi 注入 Emit=analytics.Record。
package resume

import (
	"strings"
	"time"
)

// emit 埋点（nil 钩子 = 单测/离线零副作用；空账号不记）。
func (s *Service) emit(name, accountID string, props map[string]any) {
	if s.Emit == nil || strings.TrimSpace(accountID) == "" {
		return
	}
	s.Emit(name, accountID, props)
}

// eventDurationMS 业务开始→当前 的毫秒数（时间戳来自 *_runs.created_at；解析失败记 0）。
func eventDurationMS(startedAt string) int64 {
	t, err := time.Parse(time.RFC3339, startedAt)
	if err != nil {
		return 0
	}
	d := time.Since(t).Milliseconds()
	if d < 0 {
		return 0
	}
	return d
}

// enumProp 客户端来源/类型等自由字段进事件前收敛成枚举：只保留 [A-Za-z0-9_-]，上限 32 字符，
// 空则回落 def（避免把路径/姓名/任意文本写进事件属性）。
func enumProp(v, def string) string {
	v = strings.TrimSpace(v)
	var b strings.Builder
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		}
		if b.Len() >= 32 {
			break
		}
	}
	if b.Len() == 0 {
		return def
	}
	return b.String()
}

// reviewFailCode 把 P1 失败原因归类为稳定枚举（review_failed.error_code）。
// 只返回短枚举，不返回模型/供应商原文。
func reviewFailCode(msg string) string {
	switch {
	case strings.HasPrefix(msg, "llm:"):
		return "llm_error"
	case strings.HasPrefix(msg, "P1 JSON"):
		return "p1_json_invalid"
	case strings.HasPrefix(msg, "P1 校验"):
		return "p1_validation_failed"
	case strings.HasPrefix(msg, "落库"):
		return "persist_failed"
	case strings.HasPrefix(msg, "snapshot not found"):
		return "snapshot_missing"
	default:
		return "unknown"
	}
}

// rewriteFailCode 把 P2 失败原因归类为稳定枚举（resume_generation_failed.error_code）。
func rewriteFailCode(msg string) string {
	switch {
	case strings.HasPrefix(msg, "review unavailable"):
		return "review_unavailable"
	case strings.HasPrefix(msg, "snapshot unavailable"):
		return "snapshot_unavailable"
	case strings.HasPrefix(msg, "p1 output unreadable"):
		return "p1_unreadable"
	case strings.HasPrefix(msg, "submission unavailable"):
		return "submission_unavailable"
	case strings.HasPrefix(msg, "empty approval"):
		return "empty_approval"
	case strings.HasPrefix(msg, "no valid approved operations"):
		return "no_valid_operations"
	case strings.HasPrefix(msg, "llm:"):
		return "llm_error"
	case strings.HasPrefix(msg, "P2 JSON"):
		return "p2_json_invalid"
	case strings.HasPrefix(msg, "P2 校验"):
		return "p2_validation_failed"
	case strings.HasPrefix(msg, "finalize"):
		return "persist_failed"
	default:
		return "unknown"
	}
}
