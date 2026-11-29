package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/account"
)

func seedHTTPJob(t *testing.T, s *Server, id, title, loc, posted string) {
	t.Helper()
	if _, err := s.Store.DB.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,location,remote,url,description,posted_at,fetched_at,last_seen_at,active,dedupe_hash,created_at)
		VALUES(?,?,?,?,?,?,0,'https://example.com/','','',?, ?, 1, ?, ?)`,
		id, "greenhouse", id, "Acme", title, loc, posted, posted, id, posted); err != nil {
		t.Fatal(err)
	}
}

func TestJobsByDirectionAndMixedHTTP(t *testing.T) {
	s, _ := testServer(t)
	now := time.Now().UTC()
	seedHTTPJob(t, s, "hj1", "Backend Engineer", "San Francisco, CA", now.Add(-time.Hour).Format(time.RFC3339))
	seedHTTPJob(t, s, "hj2", "Frontend Engineer", "Remote", now.Add(-2*time.Hour).Format(time.RFC3339))
	seedHTTPJob(t, s, "hj3", "Growth Marketing Manager", "New York, NY", now.Add(-3*time.Hour).Format(time.RFC3339))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/jobs/by-direction", nil)
	s.handleJobsByDirection(rec, req, &account.Account{ID: "acc_dir"})
	if rec.Code != http.StatusOK {
		t.Fatalf("by-direction status=%d %s", rec.Code, rec.Body.String())
	}
	env := decodeEnvelope(t, rec)
	data := env["data"].(map[string]any)
	cards := data["cards"].([]any)
	if len(cards) != 3 {
		t.Fatalf("默认方向卡=%d，期望 3", len(cards))
	}
	first := cards[0].(map[string]any)
	if first["direction"] != "engineering" || first["count"].(float64) < 2 {
		t.Fatalf("engineering card=%v", first)
	}
	items := first["items"].([]any)
	if len(items) > 5 {
		t.Fatalf("每卡最多 5 条，实际 %d", len(items))
	}
	// mixed=1&limit=2 走列表接口。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/jobs?mixed=1&limit=2", nil)
	s.handleJobsList(rec, req, &account.Account{ID: "acc_dir"})
	if rec.Code != http.StatusOK {
		t.Fatalf("mixed status=%d", rec.Code)
	}
	md := decodeEnvelope(t, rec)["data"].(map[string]any)
	if len(md["items"].([]any)) != 2 {
		t.Fatalf("mixed items=%d", len(md["items"].([]any)))
	}
}

func TestJobsDirectionAddLimitDeleteHTTP(t *testing.T) {
	s, _ := testServer(t)
	acc := &account.Account{ID: "acc_dir2"}
	// 默认 3 → 加 2 → 第 6 张 409 DIRECTION_LIMIT。
	for _, d := range []string{"design", "sales"} {
		rec := httptest.NewRecorder()
		s.handleJobsDirectionAdd(rec, httptest.NewRequest(http.MethodPost, "/api/job-directions", strings.NewReader(`{"direction":"`+d+`"}`)), acc)
		if rec.Code != http.StatusOK {
			t.Fatalf("add %s status=%d %s", d, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	s.handleJobsDirectionAdd(rec, httptest.NewRequest(http.MethodPost, "/api/job-directions", strings.NewReader(`{"direction":"finance"}`)), acc)
	if rec.Code != http.StatusConflict || decodeEnvelope(t, rec)["error_code"] != "DIRECTION_LIMIT" {
		t.Fatalf("第 6 张应 409 DIRECTION_LIMIT，实际 %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handleJobsDirectionDelete(rec, httptest.NewRequest(http.MethodDelete, "/api/job-directions?direction=design", nil), acc)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete status=%d", rec.Code)
	}
}

func TestAdminJobsContentPageAndCandidateAPI(t *testing.T) {
	s, _ := testServer(t)
	_ = context.Background()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/content/jobs", nil)
	req.Header.Set("Authorization", "Bearer test-admin")
	s.handleAdminJobsContentPage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("page status=%d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "岗位源") || !strings.Contains(rec.Body.String(), "待审") {
		t.Fatalf("page 内容缺失")
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/admin/content/jobs/review", nil)
	req.Header.Set("Authorization", "Bearer test-admin")
	s.handleAdminJobsReviewPage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("review page status=%d", rec.Code)
	}
}

func TestJobsByDirectionCards1OnlyFirst(t *testing.T) {
	s, _ := testServer(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/jobs/by-direction?cards=1", nil)
	s.handleJobsByDirection(rec, req, &account.Account{ID: "acc_cards1"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
	data := decodeEnvelope(t, rec)["data"].(map[string]any)
	cards := data["cards"].([]any)
	if len(cards) != 1 {
		t.Fatalf("cards=1 应只返回一张，实际 %d", len(cards))
	}
	if cards[0].(map[string]any)["direction"] != "engineering" {
		t.Fatalf("第一张卡=%v", cards[0])
	}
}
