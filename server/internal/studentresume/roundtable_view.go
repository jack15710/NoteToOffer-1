// roundtable_view.go — r43b：学生圆桌视图（与普通线同形；数据源 student_review_runs.p1_output）。
// 复用 resume.BuildSeats/SynthesisText（P1 schema 同源），不额外调用模型、不消耗配额。
package studentresume

import (
	"encoding/json"
	"strings"

	"pivotpath/server/internal/resume"
)

// RoundtableView GET /api/student/resume/v2/reviews/{id}/roundtable-view
func (s *Service) RoundtableView(accountID, reviewID string) (map[string]any, error) {
	r, err := s.GetReview(accountID, reviewID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"review_id": r.ID, "status": r.Status, "seats": []map[string]any{},
		"synthesis": "", "report_language": "en", "resume_language": "en",
	}
	if strings.TrimSpace(r.P1Output) == "" {
		return out, nil
	}
	var raw map[string]any
	if jerr := json.Unmarshal([]byte(r.P1Output), &raw); jerr != nil {
		return out, nil // 脏 JSON 容错；不 500
	}
	out["seats"] = resume.BuildSeats(raw)
	out["synthesis"] = resume.SynthesisText(raw["synthesis"])
	return out, nil
}
