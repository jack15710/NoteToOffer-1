package resume

import (
	"context"
	"errors"
	"strings"
	"testing"

	"pivotpath/server/internal/llm"
)

func TestSalvageJSONObject(t *testing.T) {
	// 只缺闭合容器：补齐后可用。
	if m, ok := salvageJSONObject(`{"a":1,"b":[1,2]`); !ok || m["a"].(float64) != 1 || len(m["b"].([]any)) != 2 {
		t.Fatalf("salvage closers failed: %v ok=%v", m, ok)
	}
	// 结尾在半个字符串里：回退到最后一个字符串外逗号，丢掉半个字段（不伪造）。
	m, ok := salvageJSONObject(`{"a":1,"b":"half`)
	if !ok || m["a"].(float64) != 1 {
		t.Fatalf("salvage half-string: %v ok=%v", m, ok)
	}
	if _, has := m["b"]; has {
		t.Fatalf("不应伪造未完成的 b: %v", m)
	}
	// 嵌套数组中途截断：保留已完整元素，补齐容器。
	m, ok = salvageJSONObject(`{"items":[{"x":1},{"x":2},{"x":`)
	if !ok {
		t.Fatal("nested salvage failed")
	}
	items, _ := m["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items=%v，期望保留 2 个完整元素", items)
	}
	if _, ok := salvageJSONObject("not json at all"); ok {
		t.Fatal("非 JSON 不应 salvage 成功")
	}
}

func TestClassifyLLMErr(t *testing.T) {
	if got := classifyLLMErr(&llm.TruncatedError{Have: 10, Max: 300000, Partial: "{"}); got != FailLLMTruncated {
		t.Fatalf("truncated code=%s", got)
	}
	if got := classifyLLMErr(context.DeadlineExceeded); got != FailLLMTimeout {
		t.Fatalf("timeout code=%s", got)
	}
	if got := classifyLLMErr(errors.New("no top-level JSON object: unexpected end of JSON input")); got != FailLLMInvalidJSON {
		t.Fatalf("invalid json code=%s", got)
	}
	if got := classifyLLMErr(errors.New("llm provider 500")); got != FailLLMError {
		t.Fatalf("llm error code=%s", got)
	}
	if !strings.Contains(humanReviewFail(FailLLMTruncated), "配额已退回") {
		t.Fatal("human message 缺退款提示")
	}
}
