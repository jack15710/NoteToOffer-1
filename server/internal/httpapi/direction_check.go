// direction_check.go — r119：方向校验闸门（主流程与学生流程共用）。
//
// 目标：用户输入的方向必须是"一个可行方向"。多方向/无法识别 → 前端强制单选后才能继续。
// 模型：复用 DIRECTION_EXPLORE 槽位的模型绑定（DS），不新增路由配置。
package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"

	"pivotpath/server/internal/account"
)

const directionCheckSystem = `You validate a candidate's target-direction input for a resume review product.
Return ONE minified JSON object:
{"kind":"single|multiple|unclear|invalid","directions":[{"raw":"","normalized_title":"","level":"entry|mid|senior","confidence":"high|medium|low"}],"needs_choice":true,"note":""}
Rules:
- A feasible direction is any coherent OCCUPATION or industry+function combination, including niche ones (pet funeral operations, cold-chain dispatcher, bioinformatics analyst).
- kind=single when the input names exactly one feasible occupation.
- kind=multiple when the input names two or more DISTINCT occupations.
- kind=unclear when it is occupation-adjacent but not resolvable to one title.
- kind=invalid for gibberish, non-occupations ("success", "internet"), or vague wishes ("find a job").
- normalized_title must be a standard English job title used in North American job postings.
- Never judge whether the direction fits the candidate; only whether it is a feasible direction.
- needs_choice is true for multiple, unclear and invalid, false for single.`

// handleDirectionCheck POST /api/resume/direction-check  {text}
// 返回 kind/directions/needs_choice/normalized_title/note。失败时返回降级结果（unclear），不阻断前端兜底。
func (s *Server) handleDirectionCheck(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "方向不能为空")
		return
	}
	ctx := r.Context()
	resp, err := s.LLM.CompleteText(ctx, acc.ID, "DIRECTION_EXPLORE", directionCheckSystem,
		"TARGET DIRECTION INPUT: "+text, 600, 0)
	if err != nil {
		// 模型不可用时用确定性规则兜底，避免把用户卡死在方向闸门
		if out := directionHeuristic(text); out != nil {
			WriteJSON(w, http.StatusOK, out)
			return
		}
		// 模型不可用时不放行，也不崩：让前端走"重新描述/手动选择"兜底。
		WriteJSON(w, http.StatusOK, map[string]any{
			"kind": "unclear", "directions": []any{}, "needs_choice": true,
			"normalized_title": "", "note": "方向校验暂时不可用，请重新描述或从常见方向中选择",
		})
		return
	}
	raw := resp.Text
	i, j := strings.Index(raw, "{"), strings.LastIndex(raw, "}")
	if i < 0 || j <= i {
		if out := directionHeuristic(text); out != nil {
			WriteJSON(w, http.StatusOK, out)
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"kind": "unclear", "directions": []any{}, "needs_choice": true,
			"normalized_title": "", "note": "无法解析方向，请重新描述",
		})
		return
	}
	var out struct {
		Kind        string `json:"kind"`
		Directions  []struct {
			Raw             string `json:"raw"`
			NormalizedTitle string `json:"normalized_title"`
			Level           string `json:"level"`
			Confidence      string `json:"confidence"`
		} `json:"directions"`
		NeedsChoice bool   `json:"needs_choice"`
		Note        string `json:"note"`
	}
	if err := json.Unmarshal([]byte(raw[i:j+1]), &out); err != nil {
		WriteJSON(w, http.StatusOK, map[string]any{
			"kind": "unclear", "directions": []any{}, "needs_choice": true,
			"normalized_title": "", "note": "无法解析方向，请重新描述",
		})
		return
	}
	// 模型给出 unclear/invalid 时，用确定性规则再判一次（避免误拦正常输入）
	if out.Kind != "single" && out.Kind != "multiple" {
		if h := directionHeuristic(text); h != nil && h["kind"] != nil {
			WriteJSON(w, http.StatusOK, h)
			return
		}
	}
	normalized := ""
	if out.Kind == "single" && len(out.Directions) == 1 {
		normalized = out.Directions[0].NormalizedTitle
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"kind": out.Kind, "directions": out.Directions, "needs_choice": out.NeedsChoice,
		"normalized_title": normalized, "note": out.Note,
	})
}


// directionHeuristic 模型不可用时的确定性兜底：
// 明确多方向 → multiple；单一短语 → single；其余 unclear。永不返回 invalid（避免误拦）。
func directionHeuristic(text string) map[string]any {
	t := strings.TrimSpace(text)
	if t == "" {
		return nil
	}
	seps := []string{"、", "，", ",", "；", ";", " / ", "/", " and ", " or ", "或者", "以及", "同时"}
	parts := []string{t}
	for _, sep := range seps {
		if strings.Contains(strings.ToLower(t), sep) {
			raw := strings.FieldsFunc(t, func(r rune) bool {
				return strings.ContainsRune("、，,；;/", r) || r == '\n'
			})
			if len(raw) >= 2 {
				parts = nil
				for _, p := range raw {
					if v := strings.TrimSpace(p); v != "" {
						parts = append(parts, v)
					}
				}
			}
			break
		}
	}
	mk := func(raw string) map[string]any {
		title := strings.TrimSpace(raw)
		if title == "" {
			title = t
		}
		return map[string]any{"raw": raw, "normalized_title": title, "level": "mid", "confidence": "low"}
	}
	if len(parts) > 1 {
		dirs := []map[string]any{}
		for _, p := range parts {
			dirs = append(dirs, mk(p))
		}
		return map[string]any{"kind": "multiple", "directions": dirs, "needs_choice": true,
			"normalized_title": "", "note": "请选择一个方向后再继续"}
	}
	// 单一短语：含字母或中文字符，词数不太多，视为单一方向
	runes := []rune(t)
	if len(runes) >= 2 && len(runes) <= 40 && !strings.ContainsAny(t, "?？!！") {
		return map[string]any{"kind": "single", "directions": []map[string]any{mk(t)},
			"needs_choice": false, "normalized_title": t, "note": ""}
	}
	return nil
}
