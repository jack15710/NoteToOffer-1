package entitlements

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/admin2"
	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/store"
)

// r26：面试权益（interview_full / interview_quick）解析、SKU 优先、免费回退、包分离、幂等。
func ivSetup(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ent.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	configcatalog.Seed(st.DB)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES
		('acc_a','a@test.local',?,?),('acc_b','b@test.local',?,?)`, now, now, now, now); err != nil {
		t.Fatal(err)
	}
	return New(st.DB), st.DB
}

func grantActive(t *testing.T, db *sql.DB, account, sku string) {
	t.Helper()
	now := time.Now().UTC()
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES(?,?,?,'test',1,?,?)`, "ent_"+account+"_"+sku, account, sku,
		now.Add(30*24*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

func TestInterviewResolveFreeFallback(t *testing.T) {
	svc, _ := ivSetup(t)
	ent := svc.ResolveInterview("acc_a")
	if ent.Source != InterviewSourceFree || ent.Tier != "free" {
		t.Fatalf("free 账号 source=%s tier=%s，期望 free/free", ent.Source, ent.Tier)
	}
	// r90：免费终身额度默认 50 场（×2 units = 100）。
	if ent.Full.Limit != 100 || ent.Full.Remaining != 100 || ent.Quick.Limit != 100 || ent.Quick.Remaining != 100 {
		t.Fatalf("免费额度 = full %d/%d quick %d/%d，期望 100/100 + 100/100",
			ent.Full.Remaining, ent.Full.Limit, ent.Quick.Remaining, ent.Quick.Limit)
	}
	if ent.Full.Period != PeriodLifetime || ent.Full.Source != InterviewSourceFree {
		t.Fatalf("免费额度应为 lifetime/free：%+v", ent.Full)
	}
}

func TestInterviewSKUPriorityNoFreeStack(t *testing.T) {
	svc, db := ivSetup(t)
	grantActive(t, db, "acc_a", "std_monthly")
	ent := svc.ResolveInterview("acc_a")
	if ent.Source != InterviewSourceSKU || ent.SKU != "std_monthly" {
		t.Fatalf("标准会员 source=%s sku=%s，期望 sku/std_monthly", ent.Source, ent.SKU)
	}
	if ent.Full.Limit != 2 || ent.Quick.Limit != 2 {
		t.Fatalf("std grants = full %d quick %d，期望 2/2", ent.Full.Limit, ent.Quick.Limit)
	}
	// 开始即扣一次完整面试。
	after, already, err := svc.ConsumeInterview("acc_a", FeatureInterviewFull, "iv_sid_std_1")
	if err != nil || already {
		t.Fatalf("首次扣减 err=%v already=%v", err, already)
	}
	if after.Full.Remaining != 0 {
		t.Fatalf("扣后完整面试剩余 = %d，期望 0", after.Full.Remaining)
	}
	// 同一 session 重进不重复扣。
	again, already, err := svc.ConsumeInterview("acc_a", FeatureInterviewFull, "iv_sid_std_1")
	if err != nil || !already || again.Full.Remaining != 0 {
		t.Fatalf("重进应幂等：err=%v already=%v remaining=%d", err, already, again.Full.Remaining)
	}
	// SKU 额度用尽后**不得**回退免费终身 1 次。
	if _, _, err := svc.ConsumeInterview("acc_a", FeatureInterviewFull, "iv_sid_std_2"); err == nil {
		t.Fatal("SKU 额度用尽后仍可开面——免费次数被叠加了")
	}
	// 快面额度独立。
	if _, _, err := svc.ConsumeInterview("acc_a", FeatureInterviewQuick, "iv_sid_quick_1"); err != nil {
		t.Fatalf("快面首次扣减应成功: %v", err)
	}
}

func TestInterviewBragFullZeroDoesNotFallBackToFree(t *testing.T) {
	svc, db := ivSetup(t)
	grantActive(t, db, "acc_a", "brag_monthly")
	ent := svc.ResolveInterview("acc_a")
	if ent.Source != InterviewSourceSKU {
		t.Fatalf("brag 账号 source=%s，期望 sku", ent.Source)
	}
	if ent.Full.Limit != 0 || ent.Full.Remaining != 0 {
		t.Fatalf("brag 完整面试应为显式 0，实际 %d/%d", ent.Full.Remaining, ent.Full.Limit)
	}
	if ent.Quick.Remaining != 2 {
		t.Fatalf("brag 快面剩余 = %d，期望 2", ent.Quick.Remaining)
	}
	if _, _, err := svc.ConsumeInterview("acc_a", FeatureInterviewFull, "iv_brag_full"); err == nil {
		t.Fatal("brag 完整面试 0 时不应回退免费 1 次")
	}
	if _, _, err := svc.ConsumeInterview("acc_a", FeatureInterviewQuick, "iv_brag_quick"); err != nil {
		t.Fatalf("brag 快面应可开: %v", err)
	}
}

func TestInterviewLegacyInterviewAlias(t *testing.T) {
	svc, db := ivSetup(t)
	items := configcatalog.DefaultCatalogSKUs()
	for i := range items {
		if items[i].ID == "std_monthly" {
			items[i].Grants = map[string]int{"review": 3, "interview": 2} // 旧键 = full 别名
		}
	}
	raw, _ := json.Marshal(items)
	if _, err := db.Exec(`UPDATE config_items SET value_json=? WHERE key=?`,
		string(raw), configcatalog.SKUsKey); err != nil {
		t.Fatal(err)
	}
	grantActive(t, db, "acc_a", "std_monthly")
	ent := svc.ResolveInterview("acc_a")
	if ent.Full.Limit != 4 {
		t.Fatalf("旧 interview 别名 full limit = %d，期望 4", ent.Full.Limit)
	}
	if ent.Quick.Limit != 0 {
		t.Fatalf("未配置 interview_quick 时 quick limit = %d，期望 0", ent.Quick.Limit)
	}
}

func TestInterviewPackSeparatedFromQuickAndFree(t *testing.T) {
	svc, db := ivSetup(t)
	// 买 2 场面试包（one_off lifetime credits）。
	if err := svc.AddPackCredit("acc_a", "interview_pack", 2, "buy_pack_1", "test"); err != nil {
		t.Fatal(err)
	}
	// 免费账号：完整面试先消耗包，不烧免费终身 1 次。
	after, _, err := svc.ConsumeInterview("acc_a", FeatureInterviewFull, "iv_pack_1")
	if err != nil {
		t.Fatalf("包场次扣减失败: %v", err)
	}
	if after.PackLeft != 2 {
		t.Fatalf("包剩余 = %d，期望 2", after.PackLeft)
	}
	if after.Full.Remaining != 100 {
		t.Fatalf("包扣减不应消耗免费完整面试，剩余 = %d", after.Full.Remaining)
	}
	// 快面不消耗包。
	if _, _, err := svc.ConsumeInterview("acc_a", FeatureInterviewQuick, "iv_pack_quick"); err != nil {
		t.Fatalf("快面扣减失败: %v", err)
	}
	if got := svc.InterviewPackLeft("acc_a"); got != 2 {
		t.Fatalf("快面后包剩余 = %d，期望 2（包只抵完整面试）", got)
	}
	// 快面额度用尽，包仍在。（r90：默认免费快面已 50 场，本用例 upsert quick=1 验证机制）
	if _, err := db.Exec(`INSERT INTO config_items(key, value_json, updated_at) VALUES('quota.free.interview_quick_total', '1', ?)
		ON CONFLICT(key) DO UPDATE SET value_json='1', updated_at=excluded.updated_at`,
		time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.ConsumeInterview("acc_a", FeatureInterviewQuick, "iv_pack_quick_2"); err == nil {
		t.Fatal("快面第二次应失败（包不抵快面）")
	}
	if got := svc.InterviewPackLeft("acc_a"); got != 2 {
		t.Fatalf("快面失败后包剩余应不变，实际 %d", got)
	}
}

func TestInterviewChargeAuditableAndIdempotent(t *testing.T) {
	svc, db := ivSetup(t)
	if _, _, err := svc.ConsumeInterview("acc_a", FeatureInterviewFull, "iv_audit_1"); err != nil {
		t.Fatal(err)
	}
	kind, ok := svc.InterviewChargeOf("acc_a", "iv_audit_1")
	if !ok || kind != walletInterviewFullFree {
		t.Fatalf("扣减账本 = (%s,%v)，期望 %s", kind, ok, walletInterviewFullFree)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE account_id=? AND ref_id=? AND reason='spend'`, "acc_a", "iv_audit_1").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("账本行数 = %d，期望 1", n)
	}
	// 同一 ref 再扣：already=true 且钱包不动。
	before := svc.ResolveInterview("acc_a").Full.Remaining
	_, already, err := svc.ConsumeInterview("acc_a", FeatureInterviewFull, "iv_audit_1")
	if err != nil || !already {
		t.Fatalf("同 ref 重扣应幂等：err=%v already=%v", err, already)
	}
	if after := svc.ResolveInterview("acc_a").Full.Remaining; after != before {
		t.Fatalf("重扣动了钱包：%d → %d", before, after)
	}
}

func TestInterviewCrossAccountIsolation(t *testing.T) {
	svc, _ := ivSetup(t)
	if _, _, err := svc.ConsumeInterview("acc_a", FeatureInterviewFull, "iv_cross_a"); err != nil {
		t.Fatal(err)
	}
	entB := svc.ResolveInterview("acc_b")
	if entB.Full.Remaining != 100 || entB.Quick.Remaining != 100 {
		t.Fatalf("B 账号被 A 的扣减影响：full=%d quick=%d", entB.Full.Remaining, entB.Quick.Remaining)
	}
	if _, ok := svc.InterviewChargeOf("acc_b", "iv_cross_a"); ok {
		t.Fatal("B 账号读到了 A 的扣减记录")
	}
}

func TestInterviewSKUHotUpdateAndRollback(t *testing.T) {
	svc, db := ivSetup(t)
	grantActive(t, db, "acc_a", "std_monthly")
	if got := svc.ResolveInterview("acc_a").Full.Limit; got != 2 {
		t.Fatalf("初始 std 完整面试 limit = %d，期望 2", got)
	}
	// 后台改 catalog.skus.grants：std_monthly interview_full 1 → 3，下一次解析立即生效。
	items := configcatalog.DefaultCatalogSKUs()
	for i := range items {
		if items[i].ID == "std_monthly" {
			items[i].Grants["interview_full"] = 3
		}
	}
	raw, _ := json.Marshal(items)
	adm := admin2.New(db)
	draft, err := adm.CreateConfigDraft("tester", "r26 SKU 热更测试", map[string]any{
		configcatalog.SKUsKey: string(raw),
	})
	if err != nil {
		t.Fatalf("建配置草稿: %v", err)
	}
	if _, err := adm.PublishConfigDraft(draft.ID, "tester"); err != nil {
		t.Fatalf("发布配置草稿: %v", err)
	}
	if got := svc.ResolveInterview("acc_a").Full.Limit; got != 6 {
		t.Fatalf("热更后完整面试 limit = %d，期望 6", got)
	}
	// cap 热变：余额按差额平移（原 1 次未用 → 3）。
	if got := svc.ResolveInterview("acc_a").Full.Remaining; got != 6 {
		t.Fatalf("热更后剩余 = %d，期望 6", got)
	}
	// 回滚到旧 grants。
	if _, err := adm.RollbackConfigDraft(draft.ID, "tester", "回滚验证"); err != nil {
		t.Fatalf("回滚配置草稿: %v", err)
	}
	if got := svc.ResolveInterview("acc_a").Full.Limit; got != 2 {
		t.Fatalf("回滚后完整面试 limit = %d，期望 2", got)
	}
}

// TestStockR20CatalogMigrationUnlocksInterviewGrants r27：存量库（r20 目录）启动 ensure 后，
// std/brag/gray 账号按补齐的 interview_full/interview_quick 工作（brag 不再回退免费 1 次）。
func TestStockR20CatalogMigrationUnlocksInterviewGrants(t *testing.T) {
	svc, db := ivSetup(t)
	std := map[string]int{"review": 3, "generate": 3, "align": 2, "diag": 1, "direction": 1, "coach": 10, "organize": 1}
	brag := map[string]int{"review": 0, "generate": 0, "align": 1, "diag": 1, "direction": 0, "coach": 50, "coach_day": 10, "organize": 1}
	items := configcatalog.DefaultCatalogSKUs()
	for i := range items {
		switch {
		case items[i].ID == configcatalog.InviteSKUID:
			items[i].Grants = cloneGrantMap(std)
		case items[i].ID == "interview_pack":
			items[i].Grants = map[string]int{"interview": 5}
		case items[i].Tier == "brag":
			items[i].Grants = cloneGrantMap(brag)
		default:
			items[i].Grants = cloneGrantMap(std)
		}
	}
	raw, _ := json.Marshal(items)
	quoted, _ := json.Marshal(string(raw))
	if _, err := db.Exec(`UPDATE config_items SET value_json=? WHERE key=?`, string(quoted), configcatalog.SKUsKey); err != nil {
		t.Fatal(err)
	}
	grantActive(t, db, "acc_a", "std_monthly")
	grantActive(t, db, "acc_a", "brag_monthly")
	grantActive(t, db, "acc_a", "gray_invite_30d")
	// 迁移前：brag 没有面试键 → 解析跳过候选 → 错误地回退免费 1 次。
	if ent := svc.ResolveInterview("acc_a"); ent.Source != InterviewSourceFree || ent.Full.Limit != 100 {
		t.Fatalf("迁移前 brag 应回退免费（存量 bug）：source=%s full=%d", ent.Source, ent.Full.Limit)
	}

	// 启动 ensure（Seed 内含 r27 幂等补齐）。
	if n := configcatalog.Seed(db); n != 0 {
		t.Fatalf("ensure 新增 %d 键，期望 0", n)
	}

	// std：SKU 1/1；brag：显式 full 0（不回退免费）、quick 1；gray：1/1。
	for _, c := range []struct {
		sku   string
		full  int
		quick int
	}{
		{"std_monthly", 2, 2},
		{"brag_monthly", 0, 2},
		{"gray_invite_30d", 2, 2},
	} {
		// 逐个权益验证，避免同账号多权益按 tier 优先级互相覆盖。
		if _, err := db.Exec(`UPDATE entitlements SET active=CASE WHEN sku=? THEN 1 ELSE 0 END WHERE account_id='acc_a'`, c.sku); err != nil {
			t.Fatal(err)
		}
		ent := svc.ResolveInterview("acc_a")
		if ent.Source != InterviewSourceSKU {
			t.Fatalf("%s source = %s，期望 sku", c.sku, ent.Source)
		}
		if ent.Full.Limit != c.full || ent.Quick.Limit != c.quick {
			t.Fatalf("%s 面试额度 = full %d / quick %d，期望 %d/%d", c.sku, ent.Full.Limit, ent.Quick.Limit, c.full, c.quick)
		}
	}
}

func cloneGrantMap(in map[string]int) map[string]int {
	out := make(map[string]int, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
