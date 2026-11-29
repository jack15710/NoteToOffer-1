package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/account"
)

func TestApplyWithoutResumeReturns422(t *testing.T) {
	s, _ := testServer(t)
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.Store.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_apply','apply@test.local',?,?)`, now, now)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/jobs/jobx/apply", strings.NewReader(`{"status":"applied"}`))
	req.SetPathValue("id", "jobx")
	s.handleJobApply(rec, req, &account.Account{ID: "acc_apply"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	env := decodeEnvelope(t, rec)
	if env["error_code"] != "RESUME_REQUIRED" {
		t.Fatalf("error_code=%v", env["error_code"])
	}
}
