package resume

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/store"
)

// seqLLM 按调用顺序返回预置文本；calls 是「是否重发」的唯一判据。
// 第一次给截断的 P2、第二次给完整 P2，用来验证截断会触发一次重发且最终产物完整。
type seqLLM struct {
	texts []string
	calls int
}

func (f *seqLLM) CompleteText(_ context.Context, _, _, _, _ string, _ int, _ float64) (llm.Resp, error) {
	i := f.calls
	f.calls++
	if i >= len(f.texts) {
		i = len(f.texts) - 1
	}
	return llm.Resp{Text: f.texts[i]}, nil
}

// p2CompleteForTruncation 是一份合法的 P2 输出（validateP2 可过）。
const p2CompleteForTruncation = `{"schema_version":"4.3","status":"ok","language":"en","resume":{"header":{"name":"Alex Chen","headline":{"text":"Backend Engineer"},"contacts":[],"links":[]},"sections":[{"id":"summary","type":"paragraphs","title":"Summary","items":[{"text":"Backend engineer focused on payments reliability."}]},{"id":"experience","type":"experience","title":"Experience","entries":[{"organization":"Northwind","role":"Senior Backend Engineer","period":"2021 - Present","bullets":[{"text":"Rebuilt checkout, cutting p99 latency by 40 percent."},{"text":"Designed inventory reservation system handling 50,000 orders per day."}]}]}]},"applied_operations":[{"revision_id":"E001","outcome":"applied"}],"dropped_units":[],"warnings":[]}`

// p2TruncatedForTest 在最后一个 bullet 的字符串中间切断（合法 JSON 的 EOF 截断形态）。
func p2TruncatedForTest() string {
	cut := strings.Index(p2CompleteForTruncation, "Designed inventory")
	if cut < 0 {
		panic("fixture: bullet not found")
	}
	return p2CompleteForTruncation[:cut+len("Designed inventory reservation sys")]
}

// newP2TruncationSvc 造一个可跑 RunRewrite 的最小库（seed 口径与 review_asset_r28_test.go 一致）。
func newP2TruncationSvc(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "p2trunc.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	db := st.DB
	now := time.Now().UTC().Format(time.RFC3339)
	must := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("exec: %v", err)
		}
	}
	must(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_trunc','trunc@t.local',?,?)`, now, now)
	must(`INSERT INTO resume_profiles(account_id,name,contacts_json,links_json,updated_at) VALUES('acc_trunc','Alex Chen','[]','[]',?)`, now)
	must(`INSERT INTO resume_snapshots(id,account_id,source_history_id,cleaned_text,units_json,created_at)
		VALUES('snap_trunc','acc_trunc','','cleaned',? ,?)`, `[{"id":"R001","section":"experience","kind":"bullet","text":"Grew revenue 2x"}]`, now)
	must(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,company_name,jd_hash,kind,units_json,p1_output,derived_json,score_json,status,prompt_version,created_at)
		VALUES('rv_trunc','acc_trunc','snap_trunc','hash','professional','Backend Engineer','Acme','jd','full','[]',?, '{}', '{"original_overall":60}','done','4.3',?)`, r28RunP1, now)
	must(`INSERT INTO review_submissions(id,review_id,approved_revision_ids_json,answers_json,user_text_json,created_at)
		VALUES('sub_trunc','rv_trunc','["E001"]','[]','{}',?)`, now)
	must(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,template_id,status,quota_counted,created_at)
		VALUES('rw_trunc','acc_trunc','rv_trunc','sub_trunc','modern','queued',1,?)`, now)
	svc := New(db, nil, nil, "")
	return svc, db
}

// 截断的 P2 不能交付：必须重发一次（calls=2），第二次完整内容才落版本/历史。
func TestP2TruncatedOutputRetriesBeforeDelivery(t *testing.T) {
	svc, db := newP2TruncationSvc(t)
	fake := &seqLLM{texts: []string{p2TruncatedForTest(), p2CompleteForTruncation}}
	svc.LLM = fake

	svc.RunRewrite("rw_trunc")

	if fake.calls != 2 {
		t.Fatalf("P2 截断应重发一次（共 2 次 LLM 调用），实际 %d 次", fake.calls)
	}
	var status, errCode, histID string
	if err := db.QueryRow(`SELECT status, COALESCE(error_code,''), COALESCE(new_history_id,'') FROM rewrite_runs WHERE id='rw_trunc'`).
		Scan(&status, &errCode, &histID); err != nil {
		t.Fatal(err)
	}
	if status != "done" || histID == "" {
		t.Fatalf("第二次完整输出应生成成功：status=%s hist=%s err=%s", status, histID, errCode)
	}
	var full string
	if err := db.QueryRow(`SELECT full_text FROM resume_history WHERE id=?`, histID).Scan(&full); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(full, "handling 50,000 orders per day") {
		t.Fatalf("最终版本应是第二次的完整 bullet，实际：%q", full)
	}
	if strings.Contains(full, "reservation sys\n") || strings.HasSuffix(strings.TrimSpace(full), "reservation sys") {
		t.Fatalf("最终版本仍含截断前缀：%q", full)
	}
}

// 两次都截断：失败退款，绝不落半截版本（宁可没有交付物，也不交付坏 PDF 的源头）。
func TestP2TruncatedTwiceFailsWithoutDelivery(t *testing.T) {
	svc, db := newP2TruncationSvc(t)
	fake := &seqLLM{texts: []string{p2TruncatedForTest(), p2TruncatedForTest()}}
	svc.LLM = fake

	svc.RunRewrite("rw_trunc")

	if fake.calls != 2 {
		t.Fatalf("两次都截断应恰好重发一次，实际 %d 次", fake.calls)
	}
	var status, errCode, histID string
	if err := db.QueryRow(`SELECT status, COALESCE(error_code,''), COALESCE(new_history_id,'') FROM rewrite_runs WHERE id='rw_trunc'`).
		Scan(&status, &errCode, &histID); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || errCode != FailLLMTruncated {
		t.Fatalf("两次截断应失败且 error_code=%s，实际 status=%s code=%s", FailLLMTruncated, status, errCode)
	}
	if histID != "" {
		t.Fatalf("截断失败不得落新版本，实际 hist=%s", histID)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE account_id='acc_trunc'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("截断失败不得写 resume_history，实际 %d 行", n)
	}
}

// p0VariantJSON 在 summary 字符串中间切断：variant（岗位对齐）同样不能交付半截 bullet。
func variantTruncatedForTest() string {
	cut := strings.Index(p0VariantJSON, "reliable checkout serv")
	if cut < 0 {
		panic("fixture: variant summary not found")
	}
	return p0VariantJSON[:cut+len("reliable checkout serv")]
}

func TestVariantTruncatedOutputRetriesBeforeDelivery(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "variant-trunc.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	now := time.Now().UTC().Format(time.RFC3339)
	must := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("exec: %v", err)
		}
	}
	must(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_vtr','vtr@t.local',?,?)`, now, now)
	must(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,created_at)
		VALUES('ver_parent_vtr','acc_vtr','','upload','',1,'OLD','h0',?)`, now)
	must(`INSERT INTO variant_runs(id,account_id,mode,master_history_id,jd_text,jd_hash,company_name,status,quota_counted,created_at)
		VALUES('vr_trunc','acc_vtr','standard','ver_parent_vtr','JD','jh','Acme','queued',1,?)`, now)
	svc := New(db, nil, nil, "")
	fake := &seqLLM{texts: []string{variantTruncatedForTest(), p0VariantJSON}}
	svc.LLM = fake

	svc.RunVariant(context.Background(), "vr_trunc", "acc_vtr", "standard", "MASTER", "JD", "Acme", "Backend Engineer", "en")

	if fake.calls != 2 {
		t.Fatalf("variant 截断应重发一次，实际 %d 次", fake.calls)
	}
	var status, histID string
	if err := db.QueryRow(`SELECT status, COALESCE(output_history_id,'') FROM variant_runs WHERE id='vr_trunc'`).Scan(&status, &histID); err != nil {
		t.Fatal(err)
	}
	if status != "done" || histID == "" {
		t.Fatalf("第二次完整输出应生成 variant：status=%s hist=%s", status, histID)
	}
	var full string
	if err := db.QueryRow(`SELECT full_text FROM resume_history WHERE id=?`, histID).Scan(&full); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(full, "reliable checkout services") {
		t.Fatalf("最终 variant 应是完整的 summary，实际：%q", full)
	}
}
