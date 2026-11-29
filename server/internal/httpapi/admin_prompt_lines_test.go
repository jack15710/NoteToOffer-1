package httpapi

import "testing"

// r61 用户口径：Prompt 页按产品线分组（简历线/面试线/Brag 线/学生线/运营线/其它）。
func TestPromptLineOf(t *testing.T) {
	cases := []struct{ slot, kind, want string }{
		{"P1_REVIEW_EN", "runtime", promptLineResume},
		{"P2_REWRITE_ZH", "runtime", promptLineResume},
		{"RESUME_PARSE_EN", "runtime", promptLineResume},
		{"ALIGN_JD_EN", "runtime", promptLineResume},       // 变体对齐：退役但属简历线
		{"DIRECTION_EXPLORE", "runtime", promptLineResume}, // 方向挖掘：属简历线
		{"TAILOR_JD_EN", "config", promptLineResume},
		{"REPAIR_EN", "config", promptLineResume},
		{"S11", "config", promptLineResume},
		{"S51", "config", promptLineResume},
		{"S14", "config", promptLineInterview},
		{"S22", "config", promptLineInterview},
		{"S38", "config", promptLineInterview},
		{"S17", "config", promptLineInterview},
		{"BRAG_DIGEST_EN", "runtime", promptLineBrag},
		{"BRAG_COACH_EN", "config", promptLineBrag},
		{"S34", "config", promptLineBrag},
		{"S40", "config", promptLineBrag},
		{"P1_STUDENT_EN", "student", promptLineStudent},
		{"ROUNDTABLE_STUDENT", "config", promptLineStudent},
		{"S25", "config", promptLineOps},
		{"JOB_SOURCE_DISCOVERY_EN", "runtime", promptLineOps},
		{"WEIRD_LEGACY_X", "config", promptLineOther},
	}
	for _, c := range cases {
		if got := promptLineOf(c.slot, c.kind); got != c.want {
			t.Errorf("promptLineOf(%s,%s) = %s, want %s", c.slot, c.kind, got, c.want)
		}
	}
}

// 顺序固定：简历 → 面试 → Brag → 学生 → 运营 → 其它
func TestPromptLineOrder(t *testing.T) {
	order := promptLineOrder()
	want := []string{promptLineResume, promptLineInterview, promptLineBrag, promptLineStudent, promptLineOps, promptLineOther}
	if len(order) != len(want) {
		t.Fatalf("分组数 = %d, want %d", len(order), len(want))
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("第 %d 个分组 = %s, want %s", i+1, order[i], want[i])
		}
	}
}
