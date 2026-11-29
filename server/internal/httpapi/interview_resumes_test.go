package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestInterviewResumePasteCreatesHistory(t *testing.T) {
	s, db, _ := testV71Server(t)
	s.routesInterviewResumes()
	acc, pair, err := s.Accounts.LoginDevice("iv-resume-device", "ios")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO directions(id,account_id,title,role_family,status,origin,created_at)
		VALUES('dir_iv',?, 'Backend Engineer','backend','active','manual',?)`, acc.ID, now); err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	text := `Alex Chen
Senior Backend Engineer
Shanghai, China | alex.chen@example.com | +86 138 0000 0000

SUMMARY
Backend engineer with eight years of experience building reliable payment and ledger systems.
Focused on measurable outcomes, graceful degradation, and mentoring engineers.

EXPERIENCE
Acme Payments — Senior Backend Engineer
2021 - Present
- Rebuilt checkout orchestration for 2M daily transactions and cut p99 latency by 40%.
- Led a five-engineer platform team across two time zones.

EDUCATION
State University — B.S. Computer Science
2012 - 2016`
	code, body, raw := v71JSON(t, ts, pair.AccessToken, http.MethodPost, "/api/interview/resumes", map[string]any{
		"text": text, "position": "Backend Engineer", "direction_id": "dir_iv",
	})
	if code != http.StatusCreated {
		t.Fatalf("resumes status=%d body=%s", code, string(raw))
	}
	if body["source"] != "interview_paste" || body["history_id"] == "" {
		t.Fatalf("resumes body=%v", body)
	}
	var source, position, direction string
	if err := db.QueryRow(`SELECT source,position,direction_id FROM resume_history WHERE id=?`, body["history_id"]).Scan(&source, &position, &direction); err != nil {
		t.Fatal(err)
	}
	if source != "interview_paste" || position != "Backend Engineer" || direction != "dir_iv" {
		t.Fatalf("history = %s/%s/%s", source, position, direction)
	}
}
