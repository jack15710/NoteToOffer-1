package interview

import "testing"

func TestQuickFourQuestionsNoFollowups180s(t *testing.T) {
	svc, _ := createP0Svc(t)
	box, err := svc.Create("a1", "free", CreateRequest{Mode: "quick", Position: "Backend Engineer"})
	if err != nil {
		t.Fatal(err)
	}
	sess := box["session"].(map[string]any)
	if sess["q_total"] != 4 || sess["planned_questions"] != 4 {
		t.Fatalf("quick q_total=%v planned=%v", sess["q_total"], sess["planned_questions"])
	}
	if sess["followup_max"].(int) != 0 || sess["followup_tier"] != "basic" {
		t.Fatalf("quick followup_max=%v tier=%v", sess["followup_max"], sess["followup_tier"])
	}
	if sess["remaining_sec"].(int) > 180 {
		t.Fatalf("quick remaining=%v >180", sess["remaining_sec"])
	}
}
