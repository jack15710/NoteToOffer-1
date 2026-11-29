// model_fallback.go — r69 SKU model_policy 回落留痕（review/rewrite validation 共用）。
package resume

import "pivotpath/server/internal/llm"

// attachModelFallback 把 LLM 层返回的 {requested,used,reason} 写进 validation。
// nil 安全；正常策略命中（Fallback=nil）不写任何键。
func attachModelFallback(validation map[string]any, resp llm.Resp) {
	if validation == nil || resp.Fallback == nil {
		return
	}
	validation["model_fallback"] = resp.Fallback
}
