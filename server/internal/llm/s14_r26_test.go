package llm

import (
	"strings"
	"testing"
)

// r26/r28：S14 提示词「主面试官」段——seat persona + 本版评审资产必须真正注入，
// 且整场只由这一位出题（四席不是四轮）。r28 起模板用 ${review_asset}，旧模板变量
// ${seat_review_focus} 由调用方继续提供（兼容存量 DB active body）。
func TestS14MainInterviewerPromptInjection(t *testing.T) {
	m, _ := testManager(t, nil, nil)
	sl := m.cfg.Slot("S14")
	if sl == nil {
		t.Fatal("S14 未装载")
	}
	if sl.Version < 7 {
		t.Fatalf("S14 应为 v7（评审资产段），实际 v%d", sl.Version)
	}
	prompt := Assemble(sl, m.cfg, map[string]string{
		"resume_text":       "RESUME-R26",
		"jd_text":           "JD-R26",
		"session_type":      "standard",
		"question_count":    "2",
		"scene_tip":         "混合",
		"mode":              "live",
		"seat":              "vera",
		"seat_name":         "Vera · 测谎仪",
		"seat_role_desc":    "真实性核查",
		"seat_charter":      "真实性核查",
		"seat_persona":      "VERA-PERSONA-MARKER：技术真实度优先",
		"seat_review_focus": "REVIEW-FOCUS-MARKER：指标自相矛盾",
		"review_asset":      "REVIEW-ASSET-MARKER：指标自相矛盾（P1）",
		"tier":              "mid",
		"intent":            "Backend Engineer",
		"company":           "",
		"core_competencies": "",
	})
	for _, want := range []string{"VERA-PERSONA-MARKER", "REVIEW-ASSET-MARKER", "本场只有一位主面试官", "四席不是四轮", "RESUME-R26", "Vera · 测谎仪"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("S14 装配缺 %q", want)
		}
	}
	// 变量占位必须全部被替换（未注入的 ${seat_*} 不得漏进模型输入）。
	for _, leaked := range []string{"${seat_persona}", "${review_asset}", "${seat_name}"} {
		if strings.Contains(prompt, leaked) {
			t.Errorf("S14 装配残留占位 %s", leaked)
		}
	}
}
