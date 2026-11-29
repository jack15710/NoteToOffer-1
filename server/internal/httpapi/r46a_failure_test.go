package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"pivotpath/server/internal/llm"
)

type r46Reply struct {
	text string
	err  error
}

type r46LLM struct {
	p1, p2  []r46Reply
	p1Calls int
	p2Calls int
}

func (s *r46LLM) CompleteText(_ context.Context, _, slot, _, _ string, _ int, _ float64) (llm.Resp, error) {
	var seq []r46Reply
	n := 0
	switch slot {
	case "P1_REVIEW_EN":
		s.p1Calls++
		n, seq = s.p1Calls, s.p1
	case "P2_REWRITE_EN":
		s.p2Calls++
		n, seq = s.p2Calls, s.p2
	default:
		return llm.Resp{Text: "{}"}, nil
	}
	if len(seq) == 0 {
		return llm.Resp{Text: "{}"}, nil
	}
	r := seq[len(seq)-1]
	if n-1 < len(seq) {
		r = seq[n-1]
	}
	if r.err != nil {
		return llm.Resp{}, r.err
	}
	return llm.Resp{Text: r.text, Provider: "mock", Model: "mock", FinishReason: "stop"}, nil
}

func r46Setup(t *testing.T, p1, p2 []r46Reply) (*Server, *sql.DB, string, string, *httptest.Server, *r46LLM, string) {
	t.Helper()
	s, db, _ := testV71Server(t)
	setQuota(t, db, "quota.std.review_per_month", 20)
	setQuota(t, db, "quota.std.generate_per_month", 20)
	acc, pair, err := s.Accounts.LoginDevice("r46-device", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	grantStandard(t, db, acc.ID)
	stub := &r46LLM{p1: p1, p2: p2}
	s.Resume.LLM = stub
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)

	code, body, raw := v71JSON(t, ts, pair.AccessToken, http.MethodPost, "/api/resume/snapshots",
		map[string]any{"text": v71ResumeText, "source": "paste"})
	if code != http.StatusOK {
		t.Fatalf("snapshot: %d %s", code, raw)
	}
	snapID := apiString(body["snapshot_id"])
	if code, _, raw := v71JSON(t, ts, pair.AccessToken, http.MethodPut, "/api/resume/profile",
		map[string]any{"name": "Alex Chen"}); code != http.StatusOK {
		t.Fatalf("profile: %d %s", code, raw)
	}
	return s, db, pair.AccessToken, snapID, ts, stub, acc.ID
}

func r46CreateReview(t *testing.T, ts *httptest.Server, tok, snapID string) string {
	t.Helper()
	code, body, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "Backend Engineer",
			"jd_text": "We need a backend engineer for checkout services.", "report_language": "en"})
	if code != http.StatusAccepted {
		t.Fatalf("review: %d %s", code, raw)
	}
	id := apiString(body["review_id"])
	if id == "" {
		t.Fatalf("review id 缺失: %s", raw)
	}
	return id
}

func TestP1TruncatedThenSuccess(t *testing.T) {
	partial := `{"schema_version":"4.3","panel":[`
	_, db, tok, snapID, ts, stub, _ := r46Setup(t,
		[]r46Reply{{err: &llm.TruncatedError{Have: 40, Max: 300000, Partial: partial}}, {text: v71P1JSON}}, nil)
	revID := r46CreateReview(t, ts, tok, snapID)
	if st := waitRowStatus(t, db, "review_runs", revID); st != "done" {
		var emsg string
		_ = db.QueryRow(`SELECT error FROM review_runs WHERE id=?`, revID).Scan(&emsg)
		t.Fatalf("review status=%s error=%s", st, emsg)
	}
	if stub.p1Calls != 2 {
		t.Fatalf("P1 调用次数=%d，期望 2（截断后重生成）", stub.p1Calls)
	}
	var code, detail string
	_ = db.QueryRow(`SELECT error_code, error_detail FROM review_runs WHERE id=?`, revID).Scan(&code, &detail)
	if code != "" {
		t.Fatalf("成功 review 不应有 error_code: %q %q", code, detail)
	}
}

func TestP1AlwaysTruncatedFailsHumanReadable(t *testing.T) {
	partial := `{"schema_version":"4.3","panel":[`
	bad := &llm.TruncatedError{Have: 40, Max: 300000, Partial: partial}
	_, db, tok, snapID, ts, stub, _ := r46Setup(t,
		[]r46Reply{{err: bad}, {err: bad}, {err: bad}}, nil)
	revID := r46CreateReview(t, ts, tok, snapID)
	if st := waitRowStatus(t, db, "review_runs", revID); st != "failed" {
		t.Fatalf("review status=%s，期望 failed", st)
	}
	if stub.p1Calls != 3 {
		t.Fatalf("P1 调用次数=%d，期望 3（总 3 次）", stub.p1Calls)
	}
	var human, code, detail string
	if err := db.QueryRow(`SELECT error, error_code, error_detail FROM review_runs WHERE id=?`, revID).
		Scan(&human, &code, &detail); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(human, "配额已退回") || strings.Contains(human, "no top-level JSON") {
		t.Fatalf("error 应为人类可读短句，实际 %q", human)
	}
	if code != "LLM_TRUNCATED" {
		t.Fatalf("error_code=%q，期望 LLM_TRUNCATED", code)
	}
	if !strings.Contains(detail, "truncated") {
		t.Fatalf("error_detail 缺技术详情: %q", detail)
	}
	// API：retryable=true + error_code。
	code2, body, raw := v71JSON(t, ts, tok, http.MethodGet, "/api/resume/reviews/"+revID, nil)
	if code2 != http.StatusOK || body["retryable"] != true || body["error_code"] != "LLM_TRUNCATED" {
		t.Fatalf("review API retryable/error_code 不符: %d %s", code2, raw)
	}
	var refund int
	_ = db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE kind='review' AND reason='refund'`).Scan(&refund)
	if refund < 1 {
		t.Fatalf("失败应退款，refund=%d", refund)
	}
}

func TestP1SalvageTruncatedPartialSuccess(t *testing.T) {
	partial := strings.TrimRight(v71P1JSON, " \n")
	partial = partial[:len(partial)-1] // 去掉最后一个 }，其余顶层键都在
	_, db, tok, snapID, ts, stub, _ := r46Setup(t,
		[]r46Reply{{err: &llm.TruncatedError{Have: len([]rune(partial)), Max: 300000, Partial: partial}}}, nil)
	revID := r46CreateReview(t, ts, tok, snapID)
	if st := waitRowStatus(t, db, "review_runs", revID); st != "done" {
		var human, detail string
		_ = db.QueryRow(`SELECT error, error_detail FROM review_runs WHERE id=?`, revID).Scan(&human, &detail)
		t.Fatalf("salvage 应成功，status=%s error=%s detail=%s", st, human, detail)
	}
	if stub.p1Calls != 1 {
		t.Fatalf("salvage 成功不应再调模型，P1 calls=%d", stub.p1Calls)
	}
}

func TestP2InvalidThenCompactSuccess(t *testing.T) {
	_, db, tok, snapID, ts, stub, _ := r46Setup(t,
		[]r46Reply{{text: v71P1JSON}},
		[]r46Reply{{text: `{"schema_version":"1.0","resume":{`}, {text: v71P2JSON}})
	revID := r46CreateReview(t, ts, tok, snapID)
	if st := waitRowStatus(t, db, "review_runs", revID); st != "done" {
		t.Fatalf("review status=%s", st)
	}
	code, body, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews/"+revID+"/submit",
		map[string]any{"approved_revision_ids": []string{"E001"}, "confirmations": []any{}})
	if code != http.StatusOK {
		t.Fatalf("submit: %d %s", code, raw)
	}
	subID := apiString(body["submission_id"])
	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews/"+revID+"/generate",
		map[string]any{"submission_id": subID, "template_id": "ats_classic"})
	if code != http.StatusAccepted {
		t.Fatalf("generate: %d %s", code, raw)
	}
	rwID := apiString(body["rewrite_id"])
	if st := waitRowStatus(t, db, "rewrite_runs", rwID); st != "done" {
		var emsg string
		_ = db.QueryRow(`SELECT error FROM rewrite_runs WHERE id=?`, rwID).Scan(&emsg)
		t.Fatalf("rewrite status=%s error=%s", st, emsg)
	}
	if stub.p2Calls != 2 {
		t.Fatalf("P2 调用次数=%d，期望 2（一次 compact 重生成）", stub.p2Calls)
	}
}

func TestP2AlwaysInvalidFailsHumanReadable(t *testing.T) {
	bad := `{"schema_version":"1.0","resume":{`
	_, db, tok, snapID, ts, stub, _ := r46Setup(t,
		[]r46Reply{{text: v71P1JSON}},
		[]r46Reply{{text: bad}, {text: bad}})
	revID := r46CreateReview(t, ts, tok, snapID)
	if st := waitRowStatus(t, db, "review_runs", revID); st != "done" {
		t.Fatalf("review status=%s", st)
	}
	code, body, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews/"+revID+"/submit",
		map[string]any{"approved_revision_ids": []string{"E001"}, "confirmations": []any{}})
	if code != http.StatusOK {
		t.Fatalf("submit: %d %s", code, raw)
	}
	subID := apiString(body["submission_id"])
	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews/"+revID+"/generate",
		map[string]any{"submission_id": subID, "template_id": "ats_classic"})
	if code != http.StatusAccepted {
		t.Fatalf("generate: %d %s", code, raw)
	}
	rwID := apiString(body["rewrite_id"])
	if st := waitRowStatus(t, db, "rewrite_runs", rwID); st != "failed" {
		t.Fatalf("rewrite status=%s，期望 failed", st)
	}
	if stub.p2Calls != 2 {
		t.Fatalf("P2 调用次数=%d，期望 2", stub.p2Calls)
	}
	var human, ec, detail string
	_ = db.QueryRow(`SELECT error, error_code, error_detail FROM rewrite_runs WHERE id=?`, rwID).Scan(&human, &ec, &detail)
	if !strings.Contains(human, "生成配额已退回") || strings.Contains(human, "schema_version") {
		t.Fatalf("rewrite error 应为人类可读短句: %q", human)
	}
	// r61d：本例 fixture `{"schema_version":"1.0","resume":{` 是 EOF 未配平的输出，
	// jsonout.Report.Truncated 会把它识别为「没写完」；P2 侧映射为 LLM_TRUNCATED
	// （与 finish=length 同码：语义都是输出不完整、可重试，而不是「内容需要修改」）。
	if ec != "LLM_INVALID_JSON" && ec != "VALIDATION_FAILED" && ec != "LLM_TRUNCATED" {
		t.Fatalf("error_code=%q", ec)
	}
	code2, body, raw := v71JSON(t, ts, tok, http.MethodGet, "/api/resume/rewrites/"+rwID, nil)
	if code2 != http.StatusOK || body["retryable"] != true {
		t.Fatalf("rewrite API retryable 不符: %d %s", code2, raw)
	}
	var refund int
	_ = db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE kind='generate' AND reason='refund'`).Scan(&refund)
	if refund < 1 {
		t.Fatalf("P2 失败应退款，refund=%d", refund)
	}
}
