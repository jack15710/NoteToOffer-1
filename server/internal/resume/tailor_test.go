package resume

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/store"
)

const tailorMasterJSON = `{"resume":{"header":{"name":"Alex Chen","headline":{"text":"Backend Engineer"},"contacts":[{"type":"email","value":"alex@example.com"}],"links":[]},"sections":[{"id":"summary","type":"paragraphs","title":"Summary","items":[{"text":"Backend engineer with six years of experience building payment and checkout platforms."}]},{"id":"experience","type":"experience","title":"Experience","entries":[{"organization":"Northwind Commerce","role":"Senior Backend Engineer","period":"2021 - Present","bullets":[{"text":"Rebuilt the checkout service, cutting p99 latency by 40 percent."},{"text":"Designed an inventory reservation system handling 50,000 orders per day."},{"text":"Mentored four engineers."}]}]},{"id":"skills","type":"skills","title":"Skills","groups":[{"items":[{"text":"Go, Python, PostgreSQL"}]}]}]}}`

const tailorOutputJSON = `{"resume":{"header":{"name":"Alex Chen","headline":{"text":"Backend Engineer"},"contacts":[{"type":"email","value":"alex@example.com"}],"links":[]},"sections":[{"id":"summary","type":"paragraphs","title":"Summary","items":[{"text":"Backend engineer focused on checkout reliability at scale."}]},{"id":"experience","type":"experience","title":"Experience","entries":[{"organization":"Northwind Commerce","role":"Senior Backend Engineer","period":"2021 - Present","bullets":[{"text":"Rebuilt the checkout service, cutting p99 latency by 40 percent."}]}]},{"id":"skills","type":"skills","title":"Skills","groups":[{"items":[{"text":"Go, Python, PostgreSQL"}]}]}]},"dropped":[{"section":"experience","entry":"Northwind Commerce — Senior Backend Engineer","text":"Designed an inventory reservation system handling 50,000 orders per day.","reason":"low_signal"},{"section":"experience","entry":"Northwind Commerce — Senior Backend Engineer","text":"Mentored four engineers.","reason":"budget"}],"page_estimate":1,"warnings":[]}`

type tailorStub struct {
	reply   string
	replies []string // 非空时按调用次序取（第 n 次用 replies[n-1]，越界取最后一条）
	calls   int
	err     error
	prompt  string
	slot    string
}

func (s *tailorStub) CompleteText(_ context.Context, _, slot, _, user string, _ int, _ float64) (llm.Resp, error) {
	s.calls++
	s.slot, s.prompt = slot, user
	if s.err != nil {
		return llm.Resp{}, s.err
	}
	reply := s.reply
	if len(s.replies) > 0 {
		i := s.calls - 1
		if i >= len(s.replies) {
			i = len(s.replies) - 1
		}
		reply = s.replies[i]
	}
	return llm.Resp{Text: reply}, nil
}

func tailorSetup(t *testing.T) (*Service, *sql.DB, *tailorStub) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "tailor.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	configcatalog.Seed(st.DB)
	cfg, err := config.New(filepath.Join("..", "..", "config"))
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	stub := &tailorStub{reply: tailorOutputJSON}
	svc := &Service{DB: st.DB, Cfg: cfg, Ent: entitlements.New(st.DB), LLM: stub}
	return svc, st.DB, stub
}

func tailorSeedMaster(t *testing.T, db *sql.DB, accountID, historyID string) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES(?,?,?,?)
		ON CONFLICT(id) DO NOTHING`, accountID, accountID+"@test.local", now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,full_text,text_hash,created_at)
		VALUES(?,?,?,?,?,?,?)`, historyID, accountID, "dig_1", "resume_1", "Alex Chen resume master text", "h_"+historyID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,template_id,status,new_history_id,p2_output_json,created_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, "rw_"+historyID, accountID, "rv_"+historyID, "sub_"+historyID, "ats_classic",
		"done", historyID, tailorMasterJSON, now); err != nil {
		t.Fatal(err)
	}
}

func TestTailorCreatesDeliveryWithoutTouchingMaster(t *testing.T) {
	svc, db, stub := tailorSetup(t)
	tailorSeedMaster(t, db, "acc_tailor", "hist_tailor")
	id, err := svc.StartTailor("acc_tailor", "hist_tailor", "", "We need a backend engineer for checkout services in a payments team.", "Northwind", "Backend Engineer", "modern")
	if err != nil {
		t.Fatalf("StartTailor: %v", err)
	}
	svc.RunTailor(context.Background(), id)

	view, ok, err := svc.GetTailor("acc_tailor", id)
	if err != nil || !ok {
		t.Fatalf("GetTailor ok=%v err=%v", ok, err)
	}
	if view["status"] != "done" {
		t.Fatalf("status=%v error=%v", view["status"], view["error"])
	}
	out, _ := view["output"].(map[string]any)
	if out == nil {
		t.Fatal("output 为空")
	}
	if jsonText(out) == jsonText(mustMap(t, tailorMasterJSON)["resume"].(map[string]any)) {
		t.Fatal("投递版不应与 master 完全相同")
	}
	dropped, _ := view["dropped"].([]any)
	if len(dropped) < 2 {
		t.Fatalf("dropped 应可审计（>=2），实际 %v", view["dropped"])
	}
	if view["page_estimate"].(int) != 1 {
		t.Fatalf("page_estimate=%v", view["page_estimate"])
	}
	if view["template_id"] != "modern" {
		t.Fatalf("template_id=%v", view["template_id"])
	}
	if stub.slot != TailorSlot {
		t.Fatalf("slot=%s", stub.slot)
	}
	for _, want := range []string{"MASTER_RESUME_JSON", "TARGET_PAGES: 1", "checkout services"} {
		if !strings.Contains(stub.prompt, want) {
			t.Fatalf("prompt 缺 %q", want)
		}
	}

	// master 不变：p2_output_json / full_text 均未被改写。
	var p2, full string
	if err := db.QueryRow(`SELECT p2_output_json FROM rewrite_runs WHERE id='rw_hist_tailor'`).Scan(&p2); err != nil {
		t.Fatal(err)
	}
	if p2 != tailorMasterJSON {
		t.Fatal("master p2_output_json 被覆盖")
	}
	if err := db.QueryRow(`SELECT full_text FROM resume_history WHERE id='hist_tailor'`).Scan(&full); err != nil {
		t.Fatal(err)
	}
	if full != "Alex Chen resume master text" {
		t.Fatal("master full_text 被覆盖")
	}
	// 没有新增 resume_history 行。
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE account_id='acc_tailor'`).Scan(&n)
	if n != 1 {
		t.Fatalf("不应写 master 历史，实际 %d 行", n)
	}
}

func TestTailorFailureRefunds(t *testing.T) {
	svc, db, stub := tailorSetup(t)
	tailorSeedMaster(t, db, "acc_tailor", "hist_tailor")
	svc.LLM = &tailorStub{err: context.DeadlineExceeded}
	id, err := svc.StartTailor("acc_tailor", "hist_tailor", "", "We need a backend engineer for checkout services in a payments team.", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	svc.RunTailor(context.Background(), id)
	view, _, _ := svc.GetTailor("acc_tailor", id)
	if view["status"] != "failed" || view["error"] == "" {
		t.Fatalf("失败应落 failed+error: %v", view)
	}
	var refund int
	if err := db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE account_id='acc_tailor' AND kind='tailor' AND reason='refund'`).Scan(&refund); err != nil {
		t.Fatal(err)
	}
	if refund != 1 {
		t.Fatalf("失败应退款 1 次，实际 %d", refund)
	}
	// 退款后额度恢复：再建一次可成功（free 默认 1/月）。
	svc.LLM = stub
	id2, err := svc.StartTailor("acc_tailor", "hist_tailor", "", "We need a backend engineer for checkout services in a payments team.", "", "", "")
	if err != nil {
		t.Fatalf("退款后重试应成功: %v", err)
	}
	svc.RunTailor(context.Background(), id2)
	view2, _, _ := svc.GetTailor("acc_tailor", id2)
	if view2["status"] != "done" {
		t.Fatalf("重试 status=%v err=%v", view2["status"], view2["error"])
	}
}

func TestTailorRejectsMissingMasterJSON(t *testing.T) {
	svc, db, _ := tailorSetup(t)
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_tailor','a@b.c',?,?)`, now, now)
	_, _ = db.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,full_text,text_hash,created_at)
		VALUES('hist_x','acc_tailor','d','resume_1','text','h',?)`, now)
	if _, err := svc.StartTailor("acc_tailor", "hist_x", "", "We need a backend engineer for checkout services in a payments team.", "", "", ""); err == nil {
		t.Fatal("无结构化 master 应拒绝")
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM tailor_runs WHERE account_id='acc_tailor'`).Scan(&n)
	if n != 0 {
		t.Fatalf("预检失败不应落行/扣费，实际 %d", n)
	}
}

// 投递版是最终 PDF/DOCX 的来源：截断的最后一个字符串不能当成功，必须重发生成一次。
func TestTailorTruncatedOutputRetriesBeforeDelivery(t *testing.T) {
	svc, db, stub := tailorSetup(t)
	tailorSeedMaster(t, db, "acc_tailor", "hist_tailor")
	cut := strings.Index(tailorOutputJSON, "Go, Python")
	if cut < 0 {
		t.Fatal("fixture: skills text not found")
	}
	truncated := tailorOutputJSON[:cut+len("Go, Pyth")]
	stub.replies = []string{truncated, tailorOutputJSON}

	// 直接落 queued 行并同步调用 RunTailor：不走 StartTailor 的异步 goroutine，
	// 否则后台那次也会调 LLM，stub.calls 计数会抖动（同 id 并发跑两次）。
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO tailor_runs(id,account_id,line,history_id,review_id,jd,company,position,status,template_id,created_at,updated_at)
		VALUES('tr_trunc','acc_tailor','professional','hist_tailor','','We need a backend engineer for checkout services in a payments team.','Northwind','Backend Engineer','queued','modern',?,?)`, now, now); err != nil {
		t.Fatalf("seed tailor_runs: %v", err)
	}
	svc.RunTailor(context.Background(), "tr_trunc")
	id := "tr_trunc"

	if stub.calls != 2 {
		t.Fatalf("tailor 截断应重发一次，实际 %d 次", stub.calls)
	}
	view, ok, err := svc.GetTailor("acc_tailor", id)
	if err != nil || !ok {
		t.Fatalf("GetTailor ok=%v err=%v", ok, err)
	}
	if view["status"] != "done" {
		t.Fatalf("第二次完整输出应成功：status=%v error=%v", view["status"], view["error"])
	}
	out, _ := view["output"].(map[string]any)
	if out == nil || !strings.Contains(jsonText(out), "Go, Python, PostgreSQL") {
		t.Fatalf("最终投递版应含完整技能串：%v", view["output"])
	}
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func mustMap(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}
