package bragcoach

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/store"
)

type digestLLM struct {
	calls int
	slot  string
	vars  map[string]string
	fail  bool
	reply string
}

func (f *digestLLM) CompleteJSON(_ context.Context, _, slot string, vars map[string]string, out any) error {
	f.calls++
	f.slot, f.vars = slot, vars
	if f.fail {
		return fmt.Errorf("model down")
	}
	return json.Unmarshal([]byte(f.reply), out)
}

func digestFixture(ids []string) string {
	notes := []map[string]any{}
	for i, id := range ids {
		notes = append(notes, map[string]any{"note_id": id, "title": fmt.Sprintf("标题%d", i+1),
			"summary": fmt.Sprintf("摘要%d：主导支付迁移，失败率降到 0.5%%", i+1),
			"star":    map[string]string{"action": "主导迁移", "result": "0.5%"},
			"metrics": []string{"0.5%"}, "skills": []string{"Go"}, "fit_directions": []string{"后端"}, "sensitive": "normal"})
	}
	b, _ := json.Marshal(map[string]any{"notes": notes, "overall": map[string]any{
		"summary": "本批集中在支付后端迁移与稳定性", "themes": []string{"支付", "稳定性", "迁移"},
		"fit_directions": []string{"后端工程师", "支付平台"}, "evidence_ids": ids, "gaps": []string{}}})
	return string(b)
}

func digestSetup(t *testing.T, n int) (*DigestService, *digestLLM, *entitlements.Service, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "digest.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	configcatalog.Seed(st.DB)
	ent := entitlements.New(st.DB)
	now := time.Now().UTC().Format(time.RFC3339)
	acc := "a_digest"
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES(?,?,?,?)`, acc, "d@local", now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES('ent_digest',?,'brag_monthly','payment',1,?,?)`, acc,
		time.Now().UTC().Add(30*24*time.Hour).Format(time.RFC3339), now); err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("we_%02d", i)
		ids = append(ids, id)
		if _, err := st.DB.Exec(`INSERT INTO work_events(id,account_id,occurred_at,captured_at,transcript_text,organized_json,dedup_hash,created_at)
			VALUES(?,?,?,?,?,'',?,?)`, id, acc, now, now, fmt.Sprintf("第%d条：主导支付迁移，失败率 0.5%%", i+1), id, now); err != nil {
			t.Fatal(err)
		}
	}
	f := &digestLLM{reply: digestFixture(ids)}
	return NewDigest(st.DB, f, ent), f, ent, acc
}

func TestDigest30OneLLMAndConsumeOnce(t *testing.T) {
	svc, f, ent, acc := digestSetup(t, 30)
	before := ent.Status(acc, entitlements.FeatureOrganize).RemainingBy[entitlements.PeriodMonth]
	d, err := svc.StartDigest(context.Background(), acc, false)
	if err != nil {
		t.Fatal(err)
	}
	if f.calls != 1 || d.Status != "done" || d.NoteCount != 30 || len(d.Notes) != 30 || d.Overall["summary"] == nil {
		t.Fatalf("digest=%+v calls=%d", d, f.calls)
	}
	if !strings.HasPrefix(f.slot, "BRAG_DIGEST_") {
		t.Fatalf("slot=%s", f.slot)
	}
	after := ent.Status(acc, entitlements.FeatureOrganize).RemainingBy[entitlements.PeriodMonth]
	if after != before-1 {
		t.Fatalf("organize remaining %d→%d，期望扣 1", before, after)
	}
	var n int
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM brag_digest_notes WHERE digest_id=?`, d.ID).Scan(&n)
	if n != 30 {
		t.Fatalf("digest_notes=%d", n)
	}
	if p := svc.CountPending(acc); p != 0 {
		t.Fatalf("done 后 pending=%d，期望 0", p)
	}
}

func TestDigestFreeAndNoQuotaKeepPending(t *testing.T) {
	// 免费：不生成。
	st, _ := store.Open(filepath.Join(t.TempDir(), "free.db"))
	configcatalog.Seed(st.DB)
	ent := entitlements.New(st.DB)
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('a_free','f@local',?,?)`, now, now)
	for i := 0; i < 30; i++ {
		_, _ = st.DB.Exec(`INSERT INTO work_events(id,account_id,occurred_at,captured_at,transcript_text,dedup_hash,created_at)
			VALUES(?,?,?,?,?,?,?)`, fmt.Sprintf("wf_%02d", i), "a_free", now, now, "免费 brag 内容", fmt.Sprintf("hf%d", i), now)
	}
	f := &digestLLM{}
	svc := NewDigest(st.DB, f, ent)
	if _, err := svc.StartDigest(context.Background(), "a_free", false); err == nil {
		t.Fatal("免费用户不应生成 digest")
	}
	if f.calls != 0 || svc.CountPending("a_free") != 30 {
		t.Fatalf("free calls=%d pending=%d", f.calls, svc.CountPending("a_free"))
	}
	svc.MaybeAutoDigest("a_free")
	time.Sleep(100 * time.Millisecond)
	if f.calls != 0 {
		t.Fatal("免费用户不应自动生成")
	}
	_ = st.Close()

	// 付费但 organize=0：保持 pending、无 LLM。
	svc2, f2, _, acc := digestSetup(t, 3)
	_, _ = svc2.DB.Exec(`UPDATE config_items SET value_json='0' WHERE key='quota.brag.organize_per_month'`)
	if _, err := svc2.StartDigest(context.Background(), acc, false); err == nil {
		t.Fatal("额度 0 应失败")
	}
	if f2.calls != 0 || svc2.CountPending(acc) != 3 {
		t.Fatalf("quota0 calls=%d pending=%d", f2.calls, svc2.CountPending(acc))
	}
}

func TestDigestManualUnder30AndFailureRefund(t *testing.T) {
	svc, f, ent, acc := digestSetup(t, 3)
	d, err := svc.StartDigest(context.Background(), acc, false)
	if err != nil || d.NoteCount != 3 || f.calls != 1 {
		t.Fatalf("manual<30 d=%+v err=%v calls=%d", d, err, f.calls)
	}
	if svc.CountPending(acc) != 0 {
		t.Fatal("digest 后 pending 应为 0")
	}
	// 失败退款 + 保持 pending
	svc2, f2, ent2, acc2 := digestSetup(t, 3)
	f2.fail = true
	before := ent2.Status(acc2, entitlements.FeatureOrganize).RemainingBy[entitlements.PeriodMonth]
	d2, err := svc2.StartDigest(context.Background(), acc2, false)
	if err == nil || d2 == nil || d2.Status != "failed" {
		t.Fatalf("失败应 failed: %+v err=%v", d2, err)
	}
	after := ent2.Status(acc2, entitlements.FeatureOrganize).RemainingBy[entitlements.PeriodMonth]
	if after != before {
		t.Fatalf("失败应退款 remaining %d→%d", before, after)
	}
	if svc2.CountPending(acc2) != 3 {
		t.Fatal("失败后 pending 应保留")
	}
	_ = ent
}

func TestDigestAutoAt30AndListTop5(t *testing.T) {
	svc, f, _, acc := digestSetup(t, 30)
	svc.MaybeAutoDigest(acc)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM brag_digests WHERE account_id=? AND status='done'`, acc).Scan(&n)
		if n > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if f.calls != 1 {
		t.Fatalf("auto calls=%d", f.calls)
	}
	// 检索：构造一条不同 overall 的 done digest，direction 命中支付的后端排前。
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = svc.DB.Exec(`INSERT INTO brag_digests(id,account_id,seq,status,note_count,notes_json,overall_json,created_at)
		VALUES('bdg_other',?,99,'done',1,'[]','{"summary":"前端 React 设计系统","themes":["前端"],"fit_directions":["前端工程师"]}',?)`, acc, now)
	items, err := svc.ListDigests(acc, "支付 后端", "", 5)
	if err != nil || len(items) != 2 || items[0]["id"] == "bdg_other" {
		t.Fatalf("list=%+v err=%v", items, err)
	}
	// owner 校验
	if _, err := svc.GetDigest("a_other", "bdg_other"); err == nil {
		t.Fatal("跨账号应 404")
	}
}
