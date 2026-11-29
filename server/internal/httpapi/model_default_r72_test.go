package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/account"
)

func TestGlobalDefaultDeepSeekAutoSet(t *testing.T) {
	s, _ := testServer(t)
	s.ensureModelTables()
	var got string
	_ = s.Admin2.DB.QueryRow(`SELECT model_id FROM wf_global_default WHERE id=1`).Scan(&got)
	if got != "wm_DeepSeek___Chat" {
		t.Fatalf("global default=%q", got)
	}
	// 已有值不被覆盖。
	if _, err := s.Admin2.DB.Exec(`UPDATE wf_global_default SET model_id='custom_model' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	s.ensureModelTables()
	_ = s.Admin2.DB.QueryRow(`SELECT model_id FROM wf_global_default WHERE id=1`).Scan(&got)
	if got != "custom_model" {
		t.Fatalf("已有全局默认被覆盖: %q", got)
	}
}

func TestJobVariantOtherResumeForbidden(t *testing.T) {
	s, _ := testServer(t)
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.Store.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES
		('me','me@test.local',?,?),('other','other@test.local',?,?)`, now, now, now, now)
	_, _ = s.Store.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,full_text,text_hash,created_at)
		VALUES('hist_other','other','','upload','','secret','h',?)`, now)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/jobs/j1/variant", strings.NewReader(`{"direction":"engineering","resume_history_id":"hist_other"}`))
	req.SetPathValue("id", "j1")
	s.handleJobVariantCreate(rec, req, &account.Account{ID: "me"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}
