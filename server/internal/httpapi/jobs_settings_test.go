package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"pivotpath/server/internal/jobs"
)

func TestJobsSettingsSaveHotReload(t *testing.T) {
	s, _ := testServer(t)
	form := url.Values{
		"jobs.stale_days": {"5"}, "jobs.probe_batch": {"20"}, "jobs.probe_interval_hours": {"8"},
		"jobs.probe_min_jobs": {"4"}, "jobs.probe_retries": {"2"}, "jobs.us_ratio_min": {"0.6"},
		"jobs.staffing_keywords": {"recruit,staffing"}, "jobs.public_list_url": {"https://example.com/list.json"},
		"actor": {"jobs-ops"},
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/product/jobs/settings", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer test-admin")
	rec := httptest.NewRecorder()
	s.handleJobsSettingsForm(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("settings save status=%d body=%s", rec.Code, rec.Body.String())
	}
	set := jobs.LoadSettings(s.Store.DB)
	if set.StaleDays != 5 || set.ProbeBatch != 20 || set.ProbeInterval != 8 || set.ProbeMinJobs != 4 || set.ProbeRetries != 2 {
		t.Fatalf("settings=%+v", set)
	}
	if set.USRatioMin != 0.6 || set.PublicListURL == "" || len(set.StaffingWords) != 2 {
		t.Fatalf("settings=%+v", set)
	}
}
