package httpapi

// ledger_entries_test.go — v7.1 P0 账本检索/待补全/热力图 HTTP 层验收：
// 只读查询的返回形状、owner 404（不泄漏存在性）、evidence 补全写口 200/404、参数非法 400。
// 不依赖 config/prompts（直接构造最小 Server{Ledger}），不跑 LLM、不写事件表。

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/ledger"
	"pivotpath/server/internal/store"
)

func ledgerTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "http-ledger.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &Server{Ledger: ledger.New(st.DB)}, st
}

func insertLedgerEntry(t *testing.T, st *store.Store, accountID, id, occurred, text, evidence, origin string) {
	t.Helper()
	if _, err := st.DB.Exec(`INSERT INTO work_events(id,account_id,occurred_at,captured_at,transcript_text,tags,
		student_tags_json,evidence_json,sensitive_level,dedup_hash,status,origin,created_at)
		VALUES(?,?,?,?,?,'[]','[]',?,'normal',?,'active',?,?)`,
		id, accountID, occurred, occurred, text, evidence, id+"-dedup", origin, occurred); err != nil {
		t.Fatalf("insert %s: %v", id, err)
	}
}

func ledgerTestAccount(t *testing.T, st *store.Store, id string) {
	t.Helper()
	now := "2026-11-16T00:00:00Z"
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,pass_hash,display_name,banned,created_at,updated_at)
		VALUES(?,?,'','test',0,?,?)`, id, id+"@test.local", now, now); err != nil {
		t.Fatalf("insert account: %v", err)
	}
}

func decodeLedgerEnvelope(t *testing.T, rec *httptest.ResponseRecorder) (int, map[string]any, map[string]any) {
	t.Helper()
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("envelope 非法: %v body=%s", err, rec.Body.String())
	}
	data, _ := raw["data"].(map[string]any)
	return rec.Code, raw, data
}

func TestLedgerEntriesHandlersP0(t *testing.T) {
	s, st := ledgerTestServer(t)
	ledgerTestAccount(t, st, "acct_a")
	ledgerTestAccount(t, st, "acct_b")
	insertLedgerEntry(t, st, "acct_a", "we_a1", "2026-11-10", "团建活动组织", `{"role":"Lead"}`, "brag")
	insertLedgerEntry(t, st, "acct_a", "we_a2", "2026-11-11", "海报设计", `{}`, "capture")
	insertLedgerEntry(t, st, "acct_b", "we_b1", "2026-11-12", "团建（别人）", `{}`, "capture")

	// 检索：q=团建 只返回本人 1 条；owner 隔离在 SQL 层。
	req := httptest.NewRequest("GET", "/api/ledger/entries?q=%E5%9B%A2%E5%BB%BA", nil)
	rec := httptest.NewRecorder()
	s.handleLedgerEntries(rec, req, &account.Account{ID: "acct_a"})
	code, raw, data := decodeLedgerEnvelope(t, rec)
	if code != http.StatusOK || raw["ok"] != true {
		t.Fatalf("entries code=%d body=%s", code, rec.Body.String())
	}
	if data["total_estimate"].(float64) != 1 || data["next_cursor"] != "" {
		t.Fatalf("entries data=%+v", data)
	}
	items := data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != "we_a1" {
		t.Fatalf("items=%+v", items)
	}
	if _, leaked := items[0].(map[string]any)["sensitive_level"]; leaked {
		t.Fatalf("不应返回敏感字段: %+v", items[0])
	}

	// 待补全：missing=evidence 命中 acct_a 的 we_a2（空证据）。
	req = httptest.NewRequest("GET", "/api/ledger/entries?missing=evidence", nil)
	rec = httptest.NewRecorder()
	s.handleLedgerEntries(rec, req, &account.Account{ID: "acct_a"})
	_, _, data = decodeLedgerEnvelope(t, rec)
	if data["total_estimate"].(float64) != 1 || len(data["items"].([]any)) != 1 {
		t.Fatalf("missing=evidence data=%+v", data)
	}

	// 非法参数 → 400 VALIDATION_FAILED（信封 error_code 稳定）。
	req = httptest.NewRequest("GET", "/api/ledger/entries?missing=star", nil)
	rec = httptest.NewRecorder()
	s.handleLedgerEntries(rec, req, &account.Account{ID: "acct_a"})
	code, raw, _ = decodeLedgerEnvelope(t, rec)
	if code != http.StatusBadRequest || raw["error_code"] != CodeValidationFailed {
		t.Fatalf("invalid missing code=%d body=%s", code, rec.Body.String())
	}

	// 活动热力图：days=90 → 90 格；total 与 summary 同口径（本人 2 条）。
	req = httptest.NewRequest("GET", "/api/ledger/activity?days=90", nil)
	rec = httptest.NewRecorder()
	s.handleLedgerActivity(rec, req, &account.Account{ID: "acct_a"})
	code, raw, data = decodeLedgerEnvelope(t, rec)
	if code != http.StatusOK || raw["ok"] != true {
		t.Fatalf("activity code=%d body=%s", code, rec.Body.String())
	}
	if data["days"].(float64) != 90 || len(data["series"].([]any)) != 90 || data["total"].(float64) != 2 {
		t.Fatalf("activity data=%+v", data)
	}
}

func TestLedgerEntryEvidenceHandlerOwner404(t *testing.T) {
	s, st := ledgerTestServer(t)
	ledgerTestAccount(t, st, "acct_a")
	ledgerTestAccount(t, st, "acct_b")
	insertLedgerEntry(t, st, "acct_a", "we_a1", "2026-11-10", "社团招新", `{}`, "brag")
	insertLedgerEntry(t, st, "acct_b", "we_b1", "2026-11-10", "别人的记录", `{}`, "brag")

	put := func(id, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("PUT", "/api/ledger/entries/"+id+"/evidence", bytes.NewBufferString(body))
		req.SetPathValue("id", id)
		rec := httptest.NewRecorder()
		s.handleLedgerEntryEvidence(rec, req, &account.Account{ID: "acct_a"})
		return rec
	}

	// 本人：补全证据 → 200，返回 entry.missing 清空。
	rec := put("we_a1", `{"role":"Lead","scale":"12 人","action":"排流程","result":"+40%","number":"40%","artifact":""}`)
	code, raw, data := decodeLedgerEnvelope(t, rec)
	if code != http.StatusOK || raw["ok"] != true {
		t.Fatalf("evidence code=%d body=%s", code, rec.Body.String())
	}
	entry := data["entry"].(map[string]any)
	if len(entry["missing"].([]any)) != 0 || entry["evidence"].(map[string]any)["number"] != "40%" {
		t.Fatalf("entry=%+v", entry)
	}

	// owner 404：别人的记录 / 不存在 → 404 NOT_FOUND（不泄漏存在性）。
	for _, id := range []string{"we_b1", "we_nope"} {
		rec := put(id, `{"role":"x"}`)
		code, raw, _ := decodeLedgerEnvelope(t, rec)
		if code != http.StatusNotFound || raw["error_code"] != CodeNotFound {
			t.Fatalf("%s code=%d body=%s", id, code, rec.Body.String())
		}
	}

	// 请求体非法 → 400。
	req := httptest.NewRequest("PUT", "/api/ledger/entries/we_a1/evidence", bytes.NewBufferString(`not-json`))
	req.SetPathValue("id", "we_a1")
	rec = httptest.NewRecorder()
	s.handleLedgerEntryEvidence(rec, req, &account.Account{ID: "acct_a"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad body code=%d body=%s", rec.Code, rec.Body.String())
	}
}
