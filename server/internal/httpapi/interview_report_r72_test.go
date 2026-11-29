package httpapi

import (
	"encoding/json"
	"testing"
	"time"
)

func TestReportFreeFirstQuickThenProjection(t *testing.T) {
	s, _ := testServer(t)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.Store.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('rep_acc','rep@test.local',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	rep := map[string]any{"mode": "quick", "score": 80.0, "summary": "ok", "answers": []any{}, "dimensions": []any{}}
	raw, _ := json.Marshal(rep)
	if _, err := s.Store.DB.Exec(`INSERT INTO interview_reports(session_id,account_id,report_json,created_at,free_first_quick)
		VALUES('rep_s1','rep_acc',?,?,0)`, string(raw), now); err != nil {
		t.Fatal(err)
	}
	out := s.projectReport(rep, "rep_s1", "rep_acc")
	// r89：报告绑定场次——本场即解锁（reason=session_owner，free_first_quick 一次性门下线）。
	if out["report_unlocked"] != true || out["unlock_reason"] != "session_owner" {
		t.Fatalf("本场报告应解锁: %v", out)
	}
	rep2 := map[string]any{"mode": "quick", "score": 70.0, "summary": "ok"}
	raw2, _ := json.Marshal(rep2)
	_, _ = s.Store.DB.Exec(`INSERT INTO interview_reports(session_id,account_id,report_json,created_at,free_first_quick)
		VALUES('rep_s2','rep_acc',?,?,0)`, string(raw2), now)
	out2 := s.projectReport(rep2, "rep_s2", "rep_acc")
	// r89：报告绑定场次——第二场同样全量解锁。
	if out2["report_unlocked"] != true || out2["unlock_reason"] != "session_owner" {
		t.Fatalf("第二场也应解锁: %v", out2)
	}
}

func TestReportInviteEntitlementUnlocks(t *testing.T) {
	s, _ := testServer(t)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.Store.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('rep_ent','ent@test.local',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.DB.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,created_at)
		VALUES('ent_rep','rep_ent','campaign','grant',1,?)`, now); err != nil {
		t.Fatal(err)
	}
	rep := map[string]any{"mode": "quick", "score": 80.0, "summary": "ok"}
	raw, _ := json.Marshal(rep)
	_, _ = s.Store.DB.Exec(`INSERT INTO interview_reports(session_id,account_id,report_json,created_at) VALUES('rep_e','rep_ent',?,?)`, string(raw), now)
	out := s.projectReport(rep, "rep_e", "rep_ent")
	// r89：同上——所有权属场次一律全量。
	if out["report_unlocked"] != true || out["unlock_reason"] != "session_owner" {
		t.Fatalf("报告应全量: %v", out)
	}
}
