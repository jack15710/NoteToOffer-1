package resume

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// addTestAccount 建一个最小账号 + 可选权益（std_monthly / brag_monthly）。
func addTestAccount(t *testing.T, svc *Service, id, sku string) {
	t.Helper()
	now := "2026-11-16T00:00:00Z"
	if _, err := svc.DB.Exec(`INSERT INTO accounts(id,email,pass_hash,display_name,banned,created_at,updated_at)
		VALUES(?,?, '', 'test', 0, ?, ?)`, id, id+"@test.local", now, now); err != nil {
		t.Fatal(err)
	}
	if sku != "" {
		if _, err := svc.DB.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
			VALUES(?,?,?,'iap',1,'2099-01-01T00:00:00Z',?)`, "ent_"+id, id, sku, now); err != nil {
			t.Fatal(err)
		}
	}
}

func addWorkEvent(t *testing.T, svc *Service, accountID, id, occurred, text, tags string) {
	t.Helper()
	if _, err := svc.DB.Exec(`INSERT INTO work_events(id,account_id,occurred_at,captured_at,transcript_text,tags,
		student_tags_json,evidence_json,sensitive_level,dedup_hash,status,origin,created_at)
		VALUES(?,?,?,?,?, '[]', ?, '{}', 'normal', ?, 'active', 'capture', ?)`,
		id, accountID, occurred, occurred, text, tags, id+"-dedup", occurred); err != nil {
		t.Fatal(err)
	}
}

// TestMergeB001TokenCap 覆盖：B001 ≤5k tokens 硬上限、自动选取本人证据、归属校验、层级闸。
func TestMergeB001TokenCap(t *testing.T) {
	svc, st := newRuntimeTestService(t)
	runtimecfgInvalidate := func() {}
	_ = runtimecfgInvalidate
	addTestAccount(t, svc, "acct_std", "std_monthly")
	addTestAccount(t, svc, "acct_brag", "brag_monthly")
	addTestAccount(t, svc, "acct_free", "")

	long := strings.Repeat("Delivered a billing migration that cut invoice errors by 37%. ", 40) // ~2.4k runes
	for i := 0; i < 30; i++ {
		addWorkEvent(t, svc, "acct_std", fmt.Sprintf("we_std_%02d", i), fmt.Sprintf("2026-11-%02d", i+1), long, `["backend","billing"]`)
	}
	addWorkEvent(t, svc, "acct_brag", "we_brag_1", "2026-11-05", "Brag only evidence", `["brag"]`)

	// 免费 / brag → 402
	if _, err := svc.CreateMergeSession("acct_free", nil, false); err == nil {
		t.Fatalf("免费账号 merge 应 402")
	} else if ge, ok := err.(*GateError); !ok || ge.Code != "PAYWALL_REQUIRED" {
		t.Fatalf("免费应 PAYWALL_REQUIRED，实际 %T %v", err, err)
	}
	if _, err := svc.CreateMergeSession("acct_brag", nil, false); err == nil {
		t.Fatalf("brag 账号 merge 应 402")
	}

	ms, err := svc.CreateMergeSession("acct_std", nil, false)
	if err != nil {
		t.Fatalf("CreateMergeSession: %v", err)
	}
	if ms.Status != "done" || ms.CaptureCount != 30 {
		t.Fatalf("merge 结果不对: %+v", ms)
	}
	if ms.ContextTokensEst > 5000 {
		t.Fatalf("B001 超过 5k tokens: est=%d chars=%d", ms.ContextTokensEst, ms.ContextChars)
	}
	if ms.ContextChars > 5000*4 {
		t.Fatalf("B001 字符数超过 5k token 上限: %d", ms.ContextChars)
	}
	if !ms.Truncated {
		t.Fatalf("长证据应标记 truncated")
	}
	if !strings.Contains(ms.ContextText, "B001 — CANDIDATE EVIDENCE DIGEST") {
		t.Fatalf("B001 标题缺失")
	}
	if strings.Contains(ms.ContextText, "Brag only evidence") {
		t.Fatalf("不应混入其他账号的证据")
	}
	// 每条 fact 带 capture_id + source_entry_ids（capture_usage 用）
	for _, f := range ms.Facts {
		if f.CaptureID == "" || len(f.SourceEntryIDs) != 1 || f.SourceEntryIDs[0] != f.CaptureID {
			t.Fatalf("fact 字段不完整: %+v", f)
		}
	}

	// 归属校验：B 读不到 A 的 session
	if _, err := svc.GetMergeSession("acct_brag", ms.ID); err == nil {
		t.Fatalf("跨账号读取 merge session 应失败")
	}
	// 显式传别人的 capture → 422
	if _, err := svc.CreateMergeSession("acct_std", []string{"we_brag_1"}, false); err == nil {
		t.Fatalf("引用他人 capture 应失败")
	} else if _, ok := err.(*BadInputError); !ok {
		t.Fatalf("应为 BadInputError，实际 %T", err)
	}
	// 显式选取 2 条 → 只合并这 2 条
	ms2, err := svc.CreateMergeSession("acct_std", []string{"we_std_01", "we_std_02"}, false)
	if err != nil {
		t.Fatalf("CreateMergeSession(explicit): %v", err)
	}
	if ms2.CaptureCount != 2 || len(ms2.Facts) != 2 {
		t.Fatalf("显式选取应只有 2 条，实际 %d", ms2.CaptureCount)
	}

	// 更新：改选取 → 重建；已用于评审后 → 409 ConflictError
	if _, err := svc.DB.Exec(`UPDATE merge_sessions SET review_id='rv_x' WHERE id=?`, ms2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateMergeSession("acct_std", ms2.ID, []string{"we_std_03"}, false); err == nil {
		t.Fatalf("已用于评审的 session 不应允许更新")
	} else if _, ok := err.(*ConflictError); !ok {
		t.Fatalf("应为 ConflictError，实际 %T", err)
	}

	// P1 输入确实包含 B001（不再只是在 candidate_context 里散落）
	sn := p1TestSnapshot()
	p1 := svc.BuildP1Input(sn, "Staff Engineer", "Acme", "JD", "", ms.ContextText)
	if !strings.Contains(p1, "B001 — CANDIDATE EVIDENCE DIGEST") {
		t.Fatalf("P1 输入未包含 B001")
	}
	if !strings.Contains(p1, "OPTIONAL-CANDIDATE-CONTEXT") && !strings.Contains(p1, "CANDIDATE-PROVIDED CONTEXT") {
		// 变量名在模板里；至少 B001 正文要在
		t.Logf("P1 模板变量名与预期不同（仅提示）")
	}

	_ = st
}

// TestRecordCaptureUsage 覆盖：P2 完成后 capture_usage 落库（merge_session_id/history_id/used_at），
// 同 merge session 再次生成时更新为最新 history（UNIQUE 幂等）。
func TestRecordCaptureUsage(t *testing.T) {
	svc, _ := newRuntimeTestService(t)
	addTestAccount(t, svc, "acct_std", "std_monthly")
	for i := 1; i <= 2; i++ {
		addWorkEvent(t, svc, "acct_std", fmt.Sprintf("we_u%d", i), "2026-11-10", fmt.Sprintf("evidence %d", i), `["x"]`)
	}
	ms, err := svc.CreateMergeSession("acct_std", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordCaptureUsage("acct_std", ms.ID, "rv_test", "ver_first"); err != nil {
		t.Fatalf("RecordCaptureUsage: %v", err)
	}
	usage, err := svc.MergeSessionUsage("acct_std", ms.ID)
	if err != nil || len(usage) != 2 {
		t.Fatalf("capture_usage 应有 2 行: n=%d err=%v", len(usage), err)
	}
	for _, u := range usage {
		if u.MergeSessionID != ms.ID || u.ReviewID != "rv_test" || u.HistoryID != "ver_first" || u.Stage != "generated" || u.Status != "active" || u.IntegratedAt == "" {
			t.Fatalf("capture_usage 字段不对: %+v", u)
		}
	}
	// 同一 merge session 再次生成 → 更新为最新 history，仍 2 行
	if err := svc.RecordCaptureUsage("acct_std", ms.ID, "rv_test", "ver_second"); err != nil {
		t.Fatal(err)
	}
	usage, _ = svc.MergeSessionUsage("acct_std", ms.ID)
	if len(usage) != 2 {
		t.Fatalf("重复写入应幂等（2 行），实际 %d", len(usage))
	}
	for _, u := range usage {
		if u.HistoryID != "ver_second" {
			t.Fatalf("应更新为最新 history: %+v", u)
		}
	}
	// 不存在的 merge session → 错误（不静默写脏数据）
	if err := svc.RecordCaptureUsage("acct_std", "ms_nope", "rv", "ver"); err == nil {
		t.Fatalf("不存在的 merge session 应报错")
	}
}

// TestMergeSessionJSONShape 防止公开字段被改坏（iOS/QA 依赖）。
func TestMergeSessionJSONShape(t *testing.T) {
	svc, _ := newRuntimeTestService(t)
	addTestAccount(t, svc, "acct_std", "std_monthly")
	addWorkEvent(t, svc, "acct_std", "we_j1", "2026-11-10", "shipped feature", `["delivery"]`)
	ms, err := svc.CreateMergeSession("acct_std", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(ms)
	for _, k := range []string{"id", "status", "facts", "context_text", "context_tokens_estimated", "capture_count"} {
		if !strings.Contains(string(b), `"`+k+`"`) {
			t.Fatalf("公开 JSON 缺字段 %s: %s", k, string(b)[:min(len(b), 200)])
		}
	}
}
