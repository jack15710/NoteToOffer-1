package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"pivotpath/server/internal/llm"
)

// r43b：P1/P2 JSON 截断/格式漂移 → 自动重试 1 次模型调用；成功则 done、只扣 1 次，失败才退款。

type seqLLM struct {
	mu      sync.Mutex
	replies map[string][]string
	calls   map[string]int
}

func (f *seqLLM) CompleteText(_ context.Context, _, slot, _, _ string, _ int, _ float64) (llm.Resp, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	n := f.calls[slot]
	f.calls[slot] = n + 1
	list := f.replies[slot]
	if len(list) == 0 {
		return llm.Resp{Text: "{}"}, nil
	}
	if n >= len(list) {
		n = len(list) - 1
	}
	return llm.Resp{Text: list[n]}, nil
}

func (f *seqLLM) set(slot string, replies ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.replies == nil {
		f.replies = map[string][]string{}
	}
	f.replies[slot] = replies
}

func (f *seqLLM) count(slot string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[slot]
}

func r43RetrySetup(t *testing.T) (*Server, *httptest.Server, *seqLLM, string) {
	t.Helper()
	s, db, _ := testV71Server(t)
	s.routesResume()
	stub := &seqLLM{}
	s.Resume.LLM = stub
	setQuota(t, db, "quota.std.review_per_month", 20)
	setQuota(t, db, "quota.std.generate_per_month", 20)
	acc, pair, err := s.Accounts.LoginDevice("r43-retry-device", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	grantStandard(t, db, acc.ID)
	return s, httptest.NewServer(s.Handler()), stub, pair.AccessToken
}

func TestP1JSONRetryOnceThenDone(t *testing.T) {
	s, ts, stub, tok := r43RetrySetup(t)
	defer ts.Close()
	db := s.Store.DB
	stub.set("P1_REVIEW_EN", "not json at all", v71P1JSON)

	_, snap, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/snapshots",
		map[string]any{"source": "paste", "text": v71ResumeText})
	snapID, _ := snap["snapshot_id"].(string)
	if snapID == "" {
		t.Fatalf("snapshot: %s", raw)
	}
	code, body, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "Backend Engineer", "report_language": "en"})
	if code != http.StatusAccepted {
		t.Fatalf("review: %d %s", code, raw)
	}
	reviewID, _ := body["review_id"].(string)
	if st := waitRowStatus(t, db, "review_runs", reviewID); st != "done" {
		t.Fatalf("重试后 review 状态 = %s（期望 done）", st)
	}
	if n := stub.count("P1_REVIEW_EN"); n != 2 {
		t.Fatalf("P1 调用次数 = %d，期望 2（首次坏 JSON + 重试 1 次）", n)
	}
	var spend, refund int
	_ = db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE kind LIKE 'review%' AND delta<0`).Scan(&spend)
	_ = db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE kind LIKE 'review%' AND delta>0`).Scan(&refund)
	if spend != 1 {
		t.Fatalf("评审扣额次数 = %d，期望 1（成功不重复扣）", spend)
	}
	if refund != 0 {
		t.Fatalf("成功评审不应退款，refund 行 = %d", refund)
	}
	var p1 string
	_ = db.QueryRow(`SELECT p1_output FROM review_runs WHERE id=?`, reviewID).Scan(&p1)
	if len(p1) < 100 {
		t.Fatalf("p1_output 未落库：len=%d", len(p1))
	}
}

func TestP2JSONRetryOnceThenDone(t *testing.T) {
	s, ts, stub, tok := r43RetrySetup(t)
	defer ts.Close()
	db := s.Store.DB
	stub.set("P1_REVIEW_EN", v71P1JSON)
	stub.set("P2_REWRITE_EN", "not json", v71P2JSON)

	_, snap, _ := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/snapshots",
		map[string]any{"source": "paste", "text": v71ResumeText})
	snapID, _ := snap["snapshot_id"].(string)
	if code, _, raw := v71JSON(t, ts, tok, http.MethodPut, "/api/resume/profile",
		map[string]any{"name": "Alex Chen", "contacts": []any{}, "links": []any{}}); code != http.StatusOK {
		t.Fatalf("profile: %d %s", code, raw)
	}
	code, body, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "Backend Engineer",
			"jd_text": "We need a backend engineer for checkout services.", "report_language": "en"})
	if code != http.StatusAccepted {
		t.Fatalf("review: %d %s", code, raw)
	}
	reviewID, _ := body["review_id"].(string)
	if st := waitRowStatus(t, db, "review_runs", reviewID); st != "done" {
		t.Fatalf("review 状态 = %s", st)
	}
	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews/"+reviewID+"/submit",
		map[string]any{"approved_revision_ids": []string{"E001"}, "confirmations": []any{}})
	if code != http.StatusOK {
		t.Fatalf("submit: %d %s", code, raw)
	}
	subID, _ := body["submission_id"].(string)
	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews/"+reviewID+"/generate",
		map[string]any{"submission_id": subID, "template_id": "ats_classic"})
	if code != http.StatusAccepted {
		t.Fatalf("generate: %d %s", code, raw)
	}
	rewriteID, _ := body["rewrite_id"].(string)
	if st := waitRowStatus(t, db, "rewrite_runs", rewriteID); st != "done" {
		t.Fatalf("重试后 rewrite 状态 = %s（期望 done）", st)
	}
	if n := stub.count("P2_REWRITE_EN"); n != 2 {
		t.Fatalf("P2 调用次数 = %d，期望 2（首次坏 JSON + 重试 1 次）", n)
	}
	var spend, refund int
	_ = db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE kind LIKE 'generate%' AND delta<0`).Scan(&spend)
	_ = db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE kind LIKE 'generate%' AND delta>0`).Scan(&refund)
	if spend != 1 || refund != 0 {
		t.Fatalf("生成扣额/退款 = %d/%d，期望 1/0（成功只扣 1 次）", spend, refund)
	}
}
