package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"pivotpath/server/internal/account"
)

func TestCaptureRateLimiterPerAccountWindow(t *testing.T) {
	l := newCaptureRateLimiter()
	start := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	if !l.allow("account-a", start) {
		t.Fatal("first capture should be allowed")
	}
	if l.allow("account-a", start.Add(2*time.Second)) {
		t.Fatal("same account should be rate limited inside 3s window")
	}
	if !l.allow("account-a", start.Add(3*time.Second)) {
		t.Fatal("same account should be allowed at the 3s boundary")
	}
	if !l.allow("account-b", start.Add(3*time.Second)) {
		t.Fatal("different accounts should have independent windows")
	}
}

func TestCaptureRateLimiterConcurrentRequests(t *testing.T) {
	l := newCaptureRateLimiter()
	now := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	const workers = 64
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.allow("same-account", now) {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowed != 1 {
		t.Fatalf("expected exactly one concurrent request to pass, got %d", allowed)
	}
}

func TestCaptureRateLimiterPrunesExpiredAccounts(t *testing.T) {
	l := newCaptureRateLimiter()
	start := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	if !l.allow("old-account", start) {
		t.Fatal("initial capture should be allowed")
	}
	if !l.allow("new-account", start.Add(captureSubmitInterval)) {
		t.Fatal("new account should be allowed")
	}
	if _, exists := l.last["old-account"]; exists {
		t.Fatal("expired account entry should be pruned")
	}
}

func TestCaptureDetailCoachTextAndNoS34Queue(t *testing.T) {
	s, db := testServer(t)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('a_cap','cap@local',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	acc := &account.Account{ID: "a_cap"}
	// 创建随记：S34 退役后不得入 capture_organize 队列。
	req := httptest.NewRequest(http.MethodPost, "/api/captures", strings.NewReader(`{"transcript_text":"今天主导了支付迁移"}`))
	rec := httptest.NewRecorder()
	s.handleCaptureCreate(rec, req, acc)
	if rec.Code != http.StatusOK {
		t.Fatalf("capture create=%d %s", rec.Code, rec.Body.String())
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM writeback_events WHERE kind='capture_organize'`).Scan(&n)
	if n != 0 {
		t.Fatalf("S34 退役后不应入队，实际 %d", n)
	}
	// 直接塞教练版，详情返回 coach_text/display_text，transcript_text 不变。
	if _, err := db.Exec(`INSERT INTO brag_coach_versions(id,thread_id,account_id,note_id,version,source,edited_text,status,created_at)
		VALUES('bcv_det','th_det','a_cap','we_det',1,'ai','教练版：主导支付迁移，失败率降到 0.5%','done',?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO work_events(id,account_id,occurred_at,captured_at,transcript_text,organized_json,dedup_hash,created_at)
		VALUES('we_det','a_cap',?,?,?,'','hdet',?)`, now, now, "原始随记", now); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/captures/we_det", nil)
	req.SetPathValue("id", "we_det")
	rec = httptest.NewRecorder()
	s.handleCaptureGet(rec, req, acc)
	if rec.Code != http.StatusOK {
		t.Fatalf("capture get=%d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Data struct {
			Transcript  string `json:"transcript_text"`
			CoachText   string `json:"coach_text"`
			DisplayText string `json:"display_text"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Data.Transcript != "原始随记" || !strings.Contains(out.Data.CoachText, "教练版") || out.Data.DisplayText != out.Data.CoachText {
		t.Fatalf("capture detail=%+v", out.Data)
	}
	// 旧重试入口不再入队。
	req = httptest.NewRequest(http.MethodPost, "/api/captures/we_det/retry", nil)
	req.SetPathValue("id", "we_det")
	rec = httptest.NewRecorder()
	s.handleCaptureRetry(rec, req, acc)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "S34_RETIRED") {
		t.Fatalf("retry=%d %s", rec.Code, rec.Body.String())
	}
}
