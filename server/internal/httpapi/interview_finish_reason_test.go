package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/interview"
)

func TestInterviewFinishAcceptsIdleTimeoutReason(t *testing.T) {
	s, db := ivR26Server(t)
	if err := s.Entitlements.AddPackCredit("acc_two", "interview_pack", 2, "finish_reason_pack", "test"); err != nil {
		t.Fatal(err)
	}
	box, err := s.IV.Create("acc_two", "free", interview.CreateRequest{
		Mode: "live", Type: "standard", ResumeID: "ver_two", ResumeVersionID: "ver_two", Seat: "ruth",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sid := box["session"].(map[string]any)["id"].(string)

	// reason=idle_timeout → 会话与报告都写 idle_timeout。
	req := httptest.NewRequest(http.MethodPost, "/api/interview/sessions/"+sid+"/finish", strings.NewReader(`{"reason":"idle_timeout"}`))
	req.SetPathValue("sid", sid)
	rec := httptest.NewRecorder()
	s.handleIVFinish(rec, req, &account.Account{ID: "acc_two"})
	if rec.Code != http.StatusOK {
		t.Fatalf("finish status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := decodeIVBox(t, rec)
	if body["ended_reason"] != "idle_timeout" {
		t.Fatalf("报告 ended_reason=%v，期望 idle_timeout", body["ended_reason"])
	}
	var dbReason string
	if err := db.QueryRow(`SELECT ended_reason FROM interview_sessions WHERE id=?`, sid).Scan(&dbReason); err != nil {
		t.Fatal(err)
	}
	if dbReason != "idle_timeout" {
		t.Fatalf("session ended_reason=%s，期望 idle_timeout", dbReason)
	}

	// 缺省/未知值 → completed。
	box2, err := s.IV.Create("acc_two", "free", interview.CreateRequest{
		Mode: "live", Type: "standard", ResumeID: "ver_two", ResumeVersionID: "ver_two", Seat: "ruth",
	})
	if err != nil {
		t.Fatalf("Create2: %v", err)
	}
	sid2 := box2["session"].(map[string]any)["id"].(string)
	req2 := httptest.NewRequest(http.MethodPost, "/api/interview/sessions/"+sid2+"/finish", strings.NewReader(`{"reason":"bogus"}`))
	req2.SetPathValue("sid", sid2)
	rec2 := httptest.NewRecorder()
	s.handleIVFinish(rec2, req2, &account.Account{ID: "acc_two"})
	body2 := decodeIVBox(t, rec2)
	if body2["ended_reason"] != "completed" {
		t.Fatalf("未知 reason 应 completed，实际 %v", body2["ended_reason"])
	}
}
