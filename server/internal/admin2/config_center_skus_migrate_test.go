package admin2

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/store"
)

// r20CatalogJSON 构造存量库（r20 形态）的 catalog.skus：9 个 SKU、无面试两键，
// interview_pack 仍用旧 interview:5。
func r20CatalogJSON(t *testing.T) string {
	t.Helper()
	std := map[string]int{"review": 3, "generate": 3, "align": 2, "diag": 1, "direction": 1, "coach": 10, "organize": 1}
	brag := map[string]int{"review": 0, "generate": 0, "align": 1, "diag": 1, "direction": 0, "coach": 50, "coach_day": 10, "organize": 1}
	items := configcatalog.DefaultCatalogSKUs()
	for i := range items {
		switch {
		case items[i].ID == configcatalog.InviteSKUID:
			items[i].Grants = cloneG(std)
		case items[i].ID == "interview_pack":
			items[i].Grants = map[string]int{"interview": 5}
		case items[i].Tier == "brag":
			items[i].Grants = cloneG(brag)
		default:
			items[i].Grants = cloneG(std)
		}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func cloneG(in map[string]int) map[string]int {
	out := make(map[string]int, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func installStockCatalog(t *testing.T, st *store.Store) {
	t.Helper()
	val, err := json.Marshal(r20CatalogJSON(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(val), "2026-11-17T00:00:00Z", configcatalog.SKUsKey); err != nil {
		t.Fatal(err)
	}
}

func catalogValueForDraft(t *testing.T, st *store.Store, mutate func([]configcatalog.CatalogSKU)) string {
	t.Helper()
	items := configcatalog.LoadCatalogSKUs(st.DB)
	if mutate != nil {
		mutate(items)
	}
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func mustSKU(t *testing.T, st *store.Store, id string) configcatalog.CatalogSKU {
	t.Helper()
	sku, ok := configcatalog.LoadCatalogSKU(st.DB, id)
	if !ok {
		t.Fatalf("目录里没有 %s", id)
	}
	return sku
}

// TestStockSKUMigrationAndConfigDraftRollback r27：
//   - 存量 r20 目录在 Seed（启动 ensure）时自动补齐，并生成可在后台看到的发布单；
//   - 补齐后配置中心的 draft/publish/rollback 仍完全可用；
//   - 迁移发布单本身可回滚（回到 r20 形态），下次 ensure 会再次幂等补齐。
func TestStockSKUMigrationAndConfigDraftRollback(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "skumig.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer st.Close()
	if n := configcatalog.Seed(st.DB); n < 80 {
		t.Fatalf("干净库 Seed = %d，期望 >=80", n)
	}
	installStockCatalog(t, st)

	// 启动 ensure（与 router 中 EnsureV71Config → Seed 同一条路径）。
	if n := configcatalog.Seed(st.DB); n != 0 {
		t.Fatalf("存量库第二次 Seed 新增 %d 键，期望 0（只做目录补齐）", n)
	}
	std := mustSKU(t, st, "std_monthly")
	if std.Grants["interview_full"] != 1 || std.Grants["interview_quick"] != 1 {
		t.Fatalf("迁移后 std_monthly 面试额度 = %v", std.Grants)
	}
	pack := mustSKU(t, st, "interview_pack")
	if pack.Grants["interview_full"] != 5 || pack.Grants["interview"] != 5 {
		t.Fatalf("迁移后 interview_pack grants = %v（旧 interview 应保留）", pack.Grants)
	}

	// 迁移走现有发布机制：后台配置项草稿列表能看到一条 published 发布单。
	svc := New(st.DB)
	list, err := svc.ListConfigDrafts(10)
	if err != nil {
		t.Fatalf("ListConfigDrafts: %v", err)
	}
	var mig *ConfigDraft
	for i := range list {
		if strings.Contains(list[i].Note, "r27 存量 SKU") {
			mig = &list[i]
			break
		}
	}
	if mig == nil {
		t.Fatalf("配置中心没有迁移发布单: %+v", list)
	}
	if mig.Status != "published" || len(mig.Items) != 1 || mig.Items[0].Key != configcatalog.SKUsKey {
		t.Fatalf("迁移发布单 = %s items=%d", mig.Status, len(mig.Items))
	}
	if !mig.Items[0].Changed {
		t.Fatal("迁移发布单 old/new 不应相同")
	}
	if v, err := svc.GetConfigDraft(mig.ID); err != nil || v.Status != "published" {
		t.Fatalf("GetConfigDraft(%s) = %+v / %v", mig.ID, v, err)
	}

	// 普通配置草稿：改 std_monthly interview_full 1 → 3，发布/回滚照旧。
	draftValue := catalogValueForDraft(t, st, func(items []configcatalog.CatalogSKU) {
		for i := range items {
			if items[i].ID == "std_monthly" {
				items[i].Grants["interview_full"] = 3
			}
		}
	})
	d, err := svc.CreateConfigDraft("tester", "r27 迁移后热更验证", map[string]any{
		configcatalog.SKUsKey: draftValue,
	})
	if err != nil {
		t.Fatalf("CreateConfigDraft: %v", err)
	}
	if mustSKU(t, st, "std_monthly").Grants["interview_full"] != 1 {
		t.Fatal("建草稿不应修改生效值")
	}
	if _, err := svc.PublishConfigDraft(d.ID, "tester"); err != nil {
		t.Fatalf("PublishConfigDraft: %v", err)
	}
	if got := mustSKU(t, st, "std_monthly").Grants["interview_full"]; got != 3 {
		t.Fatalf("发布后 interview_full = %d，期望 3", got)
	}
	if _, err := svc.RollbackConfigDraft(d.ID, "tester", "回滚验证"); err != nil {
		t.Fatalf("RollbackConfigDraft: %v", err)
	}
	if got := mustSKU(t, st, "std_monthly").Grants["interview_full"]; got != 1 {
		t.Fatalf("回滚后 interview_full = %d，期望 1", got)
	}

	// 迁移发布单本身可回滚：回到 r20 形态（无面试两键），审计落 admin_audit。
	if _, err := svc.RollbackConfigDraft(mig.ID, "tester", "回滚迁移验证"); err != nil {
		t.Fatalf("回滚迁移发布单: %v", err)
	}
	rolled := mustSKU(t, st, "std_monthly")
	if _, ok := rolled.Grants["interview_full"]; ok {
		t.Fatalf("回滚迁移后 std_monthly 不应有 interview_full: %v", rolled.Grants)
	}
	var n int
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action='config_item_rollback'`).Scan(&n)
	if n == 0 {
		t.Fatal("回滚迁移没有写 audit")
	}

	// 再次启动 ensure：幂等补齐（0 新增键），并写一条新的迁移发布单。
	if n := configcatalog.Seed(st.DB); n != 0 {
		t.Fatalf("回滚后再 Seed 新增 %d 键，期望 0", n)
	}
	if got := mustSKU(t, st, "std_monthly").Grants["interview_full"]; got != 1 {
		t.Fatalf("再次 ensure 后 interview_full = %d，期望 1", got)
	}
	list, _ = svc.ListConfigDrafts(10)
	migrations := 0
	for _, d := range list {
		if strings.Contains(d.Note, "r27 存量 SKU") && d.Status == "published" {
			migrations++
		}
	}
	if migrations != 1 {
		t.Fatalf("再次 ensure 后处于 published 的迁移发布单 = %d，期望 1（旧单已 rolled_back）", migrations)
	}
}
