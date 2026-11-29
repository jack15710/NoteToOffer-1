// roundtable_view.go — r43b：把 P1 的 panel/expert_assessments 确定性映射成五席圆桌视图。
//
// 纪律（用户 2026-11-20 核对真实 P1 输出后拍板）：
//   - 不调模型、不改 P1 提示词；
//   - expert_assessments 是数组，每项含 expert_id/observations/decision/decision_rationale/
//     confidence/role_specific；panel 只有 expert_id/simulated_professional_title/expertise；
//   - seats[].opinion = decision_rationale（≤240 字符）；observations[0..3] 原样给；
//     quote = observations[0]；
//   - highlights/concerns 不猜正负（保留空数组）；缺失字段容错，不报 500；
//   - synthesis 是对象 {overall_recommendation, recommendation_rationale}，取 rationale。
package resume

import (
	"strings"
)

// 五席固定顺序（P1 提示词保证 panel/expert_assessments 各 5 项同序）。
var seatOrder = []string{"AI_SCREENING_EXPERT", "HR_EXPERT", "INITIAL_INTERVIEWER", "HIRING_MANAGER", "COMPANY_EXECUTIVE"}

var seatDefaultName = map[string]string{
	"AI_SCREENING_EXPERT": "AI Screening Expert",
	"HR_EXPERT":           "HR Expert",
	"INITIAL_INTERVIEWER": "Initial Interviewer",
	"HIRING_MANAGER":      "Hiring Manager",
	"COMPANY_EXECUTIVE":   "Company Executive",
}

// seatView 单席（契约 §2.3 的字段 + 真实 P1 的 observations/confidence）。
type seatView struct {
	Seat         string   `json:"seat"`
	Title        string   `json:"title"`
	Name         string   `json:"name"`
	Verdict      string   `json:"verdict"`
	Opinion      string   `json:"opinion"`
	Highlights   []string `json:"highlights"`
	Concerns     []string `json:"concerns"`
	Observations []string `json:"observations"`
	Confidence   string   `json:"confidence"`
	Quote        string   `json:"quote"`
}

// asMapSlice JSON 数组 → []map[string]any（容错：非数组/空返回 nil）。
func asMapSlice(v any) []map[string]any {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(arr))
	for _, it := range arr {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func seatStrSlice(v any, max int) []string {
	arr, ok := v.([]any)
	if !ok {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return []string{strings.TrimSpace(s)}
		}
		return []string{}
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		s, _ := it.(string)
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
		if max > 0 && len(out) >= max {
			break
		}
	}
	return out
}

// SynthesisText synthesis 对象 → 一句话（rationale 优先；兼容字符串旧形）。
func SynthesisText(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case map[string]any:
		rationale := strings.TrimSpace(asString(t["recommendation_rationale"]))
		overall := strings.TrimSpace(asString(t["overall_recommendation"]))
		if rationale != "" {
			return rationale
		}
		return overall
	}
	return ""
}

// BuildSeats 把 P1 JSON（panel + expert_assessments）映射成五席；学生线 report_json 同源复用。
// 容错：缺 panel/缺 assessments/字段类型不对 → 对应席位降级为空字段，绝不 panic/500。
func BuildSeats(raw map[string]any) []map[string]any {
	panel := asMapSlice(raw["panel"])
	assess := asMapSlice(raw["expert_assessments"])
	panelBy := map[string]map[string]any{}
	for _, p := range panel {
		if id := strings.TrimSpace(asString(p["expert_id"])); id != "" {
			panelBy[id] = p
		}
	}
	assessBy := map[string]map[string]any{}
	for _, a := range assess {
		if id := strings.TrimSpace(asString(a["expert_id"])); id != "" {
			assessBy[id] = a
		}
	}
	order := append([]string{}, seatOrder...)
	for _, p := range panel { // 容错：模型给了额外席位也按出现顺序补在后面（不丢信息）
		id := strings.TrimSpace(asString(p["expert_id"]))
		if id == "" {
			continue
		}
		dup := false
		for _, o := range order {
			if o == id {
				dup = true
				break
			}
		}
		if !dup {
			order = append(order, id)
		}
	}
	for _, a := range assess {
		id := strings.TrimSpace(asString(a["expert_id"]))
		if id == "" {
			continue
		}
		dup := false
		for _, o := range order {
			if o == id {
				dup = true
				break
			}
		}
		if !dup {
			order = append(order, id)
		}
	}
	if len(order) == 0 {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(order))
	for _, id := range order {
		p := panelBy[id]
		a := assessBy[id]
		title := firstNonEmpty(asString(p["simulated_professional_title"]), seatDefaultName[id], id)
		obs := seatStrSlice(a["observations"], 4)
		s := seatView{
			Seat: id, Title: title, Name: title,
			Verdict:      firstNonEmpty(asString(a["decision"]), "mixed"),
			Opinion:      capRunes(strings.TrimSpace(asString(a["decision_rationale"])), 240),
			Highlights:   []string{}, // 不猜正负：正/负证据以 observations 为准
			Concerns:     []string{},
			Observations: obs,
			Confidence:   strings.TrimSpace(asString(a["confidence"])),
			Quote:        "",
		}
		if len(obs) > 0 {
			s.Quote = capRunes(obs[0], 240)
		}
		out = append(out, map[string]any{
			"seat": s.Seat, "title": s.Title, "name": s.Name, "verdict": s.Verdict,
			"opinion": s.Opinion, "highlights": s.Highlights, "concerns": s.Concerns,
			"observations": s.Observations, "confidence": s.Confidence, "quote": s.Quote,
		})
	}
	return out
}

// RoundtableView GET /api/resume/reviews/{id}/roundtable-view：
// 未完成 → status=queued/running + seats=[]（200，客户端继续轮询）；不存在/他人 → 404。
func (s *Service) RoundtableView(accountID, reviewID string) (map[string]any, error) {
	r, err := s.GetReview(accountID, reviewID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"review_id": r.ID, "status": r.Status, "seats": []map[string]any{},
		"synthesis": "", "report_language": r.ReportLang(),
	}
	if strings.TrimSpace(r.P1Output) == "" {
		return out, nil // queued/running：不 500，客户端按 status 继续轮询
	}
	raw, perr := parseJSONObjectRequired(r.P1Output, requiredP1Keys)
	if perr != nil {
		return out, nil // 脏 JSON 容错：空 seats，不阻断报告页
	}
	out["seats"] = BuildSeats(raw)
	out["synthesis"] = SynthesisText(raw["synthesis"])
	return out, nil
}
