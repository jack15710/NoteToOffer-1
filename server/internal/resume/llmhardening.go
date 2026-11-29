// llmhardening.go — r46a：P1/P2 失败可观测 + 截断/坏 JSON 硬化。
//
// 口径：
//   - 失败码稳定枚举（LLM_TRUNCATED / LLM_INVALID_JSON / LLM_TIMEOUT / LLM_ERROR / VALIDATION_FAILED）；
//   - review_runs / rewrite_runs 的 error 存人类可读短句，error_detail 存技术详情（原始错误/尝试次数）；
//   - 半截 JSON 只做「补齐容器 + 提取已完整顶层对象」，不伪造缺失字段；salvage 结果仍走业务校验；
//   - 重生成时追加更短输出约束（observations<=3 / synthesis<=120 词 / findings<=8 / questions<=6 /
//     interview_preparation<=5），temperature=0.2。
package resume

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"pivotpath/server/internal/llm"
)

// 稳定失败码（API/埋点/测试共用；不随供应商文案变化）。
const (
	FailLLMTruncated   = "LLM_TRUNCATED"
	FailLLMInvalidJSON = "LLM_INVALID_JSON"
	FailLLMTimeout     = "LLM_TIMEOUT"
	FailLLMError       = "LLM_ERROR"
	FailValidation     = "VALIDATION_FAILED"
	// FailEducationDropped：P2 硬规则——输入有 education 单元，输出却一条教育经历都没有。
	// 首次命中会重发一次；重发仍命中转 needs_attention + warning（不静默交付）。
	FailEducationDropped = "EDUCATION_DROPPED"
	FailInternal         = "INTERNAL"
)

func classifyLLMErr(err error) string {
	if err == nil {
		return ""
	}
	var te *llm.TruncatedError
	if errors.As(err, &te) {
		return FailLLMTruncated
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return FailLLMTimeout
	}
	s := strings.ToLower(err.Error())
	if strings.Contains(s, "timeout") || strings.Contains(s, "deadline") || strings.Contains(s, "空闲超时") {
		return FailLLMTimeout
	}
	if strings.Contains(s, "json") || strings.Contains(s, "no top-level") ||
		strings.Contains(s, "unexpected end") || strings.Contains(s, "unexpected eof") {
		return FailLLMInvalidJSON
	}
	return FailLLMError
}

// classifyFailText 非模型错误（如 snapshot 缺失）的兜底分类。
func classifyFailText(msg string) string {
	code := classifyLLMErr(errors.New(msg))
	if code == FailLLMError && !strings.Contains(strings.ToLower(msg), "llm") {
		return FailInternal
	}
	return code
}

// legacyReviewEventCode 埋点沿用历史低阶枚举（仪表盘兼容）。
func legacyReviewEventCode(code string) string {
	switch code {
	case FailLLMTruncated, FailLLMTimeout, FailLLMError:
		return "llm_error"
	case FailLLMInvalidJSON:
		return "p1_json_invalid"
	case FailValidation:
		return "p1_validation_failed"
	}
	return "unknown"
}

// legacyRewriteEventCode 同上（P2 埋点历史枚举）。
func legacyRewriteEventCode(code string) string {
	switch code {
	case FailLLMTruncated, FailLLMTimeout, FailLLMError:
		return "llm_error"
	case FailLLMInvalidJSON:
		return "p2_json_invalid"
	case FailValidation:
		return "p2_validation_failed"
	}
	return "unknown"
}

func humanReviewFail(code string) string {
	switch code {
	case FailLLMTruncated:
		return "这次模型输出过长被截断，自动重试后仍未完成。本次配额已退回，可以直接再试一次。"
	case FailLLMInvalidJSON:
		return "模型这次返回的格式不完整，自动重试后仍未成功。本次配额已退回，可以直接再试一次。"
	case FailLLMTimeout:
		return "模型响应超时，本次配额已退回，请稍后再试。"
	case FailLLMError:
		return "模型服务暂时不可用，本次配额已退回，请稍后再试。"
	case FailValidation:
		return "评审结果未通过一致性校验，本次配额已退回，可以直接再试一次。"
	}
	return "这次评审没有完成，本次配额已退回，可以直接再试一次。"
}

func humanRewriteFail(code string) string {
	switch code {
	case FailLLMTruncated:
		return "这次生成内容过长被截断，自动重试后仍未完成。本次生成配额已退回，可以直接再试一次。"
	case FailLLMInvalidJSON:
		return "模型这次返回的格式不完整，自动重试后仍未成功。本次生成配额已退回，可以直接再试一次。"
	case FailLLMTimeout:
		return "模型响应超时，本次生成配额已退回，请稍后再试。"
	case FailLLMError:
		return "模型服务暂时不可用，本次生成配额已退回，请稍后再试。"
	case FailValidation:
		return "生成结果未通过一致性校验，本次生成配额已退回，可以直接再试一次。"
	}
	return "这次生成没有完成，本次生成配额已退回，可以直接再试一次。"
}

// p1CompactHint 第 2/3 次调用追加的更短输出约束（不删顶层键）。
func p1CompactHint(attempt int) string {
	return fmt.Sprintf("\n\nRETRY OUTPUT BUDGET (attempt %d/3): Return ONLY one complete minified JSON object, no markdown, no text outside JSON. "+
		"Keep every required top-level key. Be shorter: observations <= 3 per expert; synthesis <= 120 words; "+
		"consolidated_findings <= 8; candidate_questions <= 6; interview_preparation <= 5; revision_operations <= 8. "+
		"Shorten prose instead of dropping keys.", attempt)
}

// p2CompactHint P2 失败后的紧凑重生成约束。
func p2CompactHint() string {
	return "\n\nRETRY OUTPUT BUDGET: Return ONLY one complete minified JSON object, no markdown, no text outside JSON. " +
		"Keep every required top-level key (schema_version/status/language/resume/applied_operations/dropped_units). " +
		"Target one concise page: shorten bullets and merge duplicates; never drop required keys."
}

// salvageJSONObject 从半截 JSON 里安全提取「已完整的顶层对象」：
//   - 只补齐未闭合的 } / ]（不新增字段、不改已有值）；
//   - 若结尾在字符串/半个值中间，回退到最后一个字符串外的逗号，丢掉该半个字段后再补齐；
//   - 解析失败/空对象 → false（调用方继续重生成，不伪造数据）。
func salvageJSONObject(text string) (map[string]any, bool) {
	i := strings.Index(text, "{")
	if i < 0 {
		return nil, false
	}
	s := strings.TrimSpace(text[i:])
	if m, ok := tryCloseAndDecode(s); ok {
		return m, true
	}
	cut := len(s)
	for tries := 0; tries < 40; tries++ {
		idx := lastCommaOutsideString(s, cut)
		if idx <= 0 {
			break
		}
		if m, ok := tryCloseAndDecode(s[:idx]); ok {
			return m, true
		}
		cut = idx
	}
	return nil, false
}

func tryCloseAndDecode(s string) (map[string]any, bool) {
	closed, ok := closeJSONContainers(s)
	if !ok {
		return nil, false
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(closed), &m); err != nil || len(m) == 0 {
		return nil, false
	}
	return m, true
}

// closeJSONContainers 扫描括号栈并补齐；字符串未闭合/结构非法 → false。
func closeJSONContainers(s string) (string, bool) {
	stack := make([]byte, 0, 16)
	inStr, esc := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{', '[':
			stack = append(stack, c)
		case '}':
			if len(stack) == 0 || stack[len(stack)-1] != '{' {
				return "", false
			}
			stack = stack[:len(stack)-1]
		case ']':
			if len(stack) == 0 || stack[len(stack)-1] != '[' {
				return "", false
			}
			stack = stack[:len(stack)-1]
		}
	}
	if inStr || esc {
		return "", false
	}
	var b strings.Builder
	b.WriteString(s)
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i] == '{' {
			b.WriteByte('}')
		} else {
			b.WriteByte(']')
		}
	}
	return b.String(), true
}

// lastCommaOutsideString 返回 before 之前最后一个「字符串外的逗号」下标；没有则 -1。
func lastCommaOutsideString(s string, before int) int {
	if before > len(s) {
		before = len(s)
	}
	inStr, esc, last := false, false, -1
	for i := 0; i < before; i++ {
		c := s[i]
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case ',':
			last = i
		}
	}
	return last
}
