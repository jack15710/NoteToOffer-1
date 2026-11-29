package resume

import "testing"

func TestBragCoachSlotRegistered(t *testing.T) {
	svc, st := newRuntimeTestService(t)
	if _, err := svc.EnsureRuntimePromptSlots(); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := st.DB.QueryRow(`SELECT COUNT(1) FROM prompt_versions WHERE slot='BRAG_COACH_EN'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("BRAG_COACH_EN 未注册进 prompt_versions")
	}
}
