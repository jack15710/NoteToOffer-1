package admin2

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/store"
)

// legacyStoreProductID 把 r30 新商品 ID 还原成改名前的旧 ID（同后缀换前缀）。
// 8 个非学生 SKU 的旧/新 ID 正好是前缀替换，gray_invite 空值保持空。
func legacyStoreProductID(newID string) string {
	return strings.Replace(newID, "com.notetooffer.app.", "com.pivotpath.", 1)
}

// legacyStoreIDCatalogJSON 构造 r29 形态目录：字段/权益完整，8 个非学生 SKU 仍是旧 ID。
func legacyStoreIDCatalogJSON(t *testing.T) string {
	t.Helper()
	items := configcatalog.DefaultCatalogSKUs()
	for i := range items {
		items[i].StoreProductID = legacyStoreProductID(items[i].StoreProductID)
	}
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func installLegacyStoreIDCatalog(t *testing.T, st *store.Store) {
	t.Helper()
	val, err := json.Marshal(legacyStoreIDCatalogJSON(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(val), "2026-11-17T00:00:00Z", configcatalog.SKUsKey); err != nil {
		t.Fatal(err)
	}
}

func storeIDCatalogValueForDraft(t *testing.T, st *store.Store, mutate func([]configcatalog.CatalogSKU)) string {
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

// TestStoreProductIDMigrationConfigDraftRollback r30：
//   - 存量 r29 目录在 Seed（启动 ensure）时自动把 8 个旧商品 ID 改成新 ID，并生成后台可见的发布单；
//   - 迁移后配置中心 draft/publish/rollback 仍可用（针对 store_product_id 本身）；
//   - 迁移发布单本身可回滚回旧 ID，下次 ensure 会再次幂等改名。
func TestStoreProductIDMigrationConfigDraftRollback(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "storeidmig.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer st.Close()
	if n := configcatalog.Seed(st.DB); n < 80 {
		t.Fatalf("干净库 Seed = %d，期望 >=80", n)
	}
	installLegacyStoreIDCatalog(t, st)

	legacyStd, ok := configcatalog.LoadCatalogSKU(st.DB, "std_monthly")
	if !ok || legacyStd.StoreProductID != "com.pivotpath.std.monthly" {
		t.Fatalf("旧库目录构造失败: %+v/%v", legacyStd, ok)
	}

	// 启动 ensure（与 router 中 EnsureV71Config → Seed 同一条路径）。
	if n := configcatalog.Seed(st.DB); n != 0 {
		t.Fatalf("存量库第二次 Seed 新增 %d 键，期望 0（只做目录迁移）", n)
	}
	for id, want := range map[string]string{
		"brag_monthly":           "com.notetooffer.app.brag.monthly",
		"brag_intro_first_month": "com.notetooffer.app.brag.intro",
		"brag_annual":            "com.notetooffer.app.brag.annual",
		"std_monthly":            "com.notetooffer.app.std.monthly",
		"std_quarterly":          "com.notetooffer.app.std.quarterly",
		"std_annual":             "com.notetooffer.app.std.annual",
		"interview_pack":         "com.notetooffer.app.pack.interview",
		"review_single":          "com.notetooffer.app.pack.review",
	} {
		sku, ok := configcatalog.LoadCatalogSKU(st.DB, id)
		if !ok || sku.StoreProductID != want {
			t.Fatalf("%s store_product_id = %q/%v，期望 %q", id, sku.StoreProductID, ok, want)
		}
	}
	if sku, _ := configcatalog.LoadCatalogSKU(st.DB, configcatalog.InviteSKUID); sku.StoreProductID != "" {
		t.Fatalf("gray_invite 商品 ID 应为空，实际 %q", sku.StoreProductID)
	}

	// 迁移走现有发布机制：后台配置项草稿列表能看到一条 published 发布单。
	svc := New(st.DB)
	list, err := svc.ListConfigDrafts(10)
	if err != nil {
		t.Fatalf("ListConfigDrafts: %v", err)
	}
	var mig *ConfigDraft
	for i := range list {
		if strings.Contains(list[i].Note, "r30 非学生 SKU") {
			mig = &list[i]
			break
		}
	}
	if mig == nil {
		t.Fatalf("配置中心没有 r30 商品 ID 迁移发布单: %+v", list)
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

	// 普通配置草稿：改 std_monthly 商品 ID（新 ID → 促销 ID），发布/回滚照旧。
	draftValue := storeIDCatalogValueForDraft(t, st, func(items []configcatalog.CatalogSKU) {
		for i := range items {
			if items[i].ID == "std_monthly" {
				items[i].StoreProductID = "com.notetooffer.app.std.monthly.promo"
			}
		}
	})
	d, err := svc.CreateConfigDraft("tester", "r30 商品 ID 草稿验证", map[string]any{
		configcatalog.SKUsKey: draftValue,
	})
	if err != nil {
		t.Fatalf("CreateConfigDraft: %v", err)
	}
	if got, _ := configcatalog.LoadCatalogSKU(st.DB, "std_monthly"); got.StoreProductID != "com.notetooffer.app.std.monthly" {
		t.Fatalf("建草稿不应修改生效值，实际 %q", got.StoreProductID)
	}
	if _, err := svc.PublishConfigDraft(d.ID, "tester"); err != nil {
		t.Fatalf("PublishConfigDraft: %v", err)
	}
	if got, _ := configcatalog.LoadCatalogSKU(st.DB, "std_monthly"); got.StoreProductID != "com.notetooffer.app.std.monthly.promo" {
		t.Fatalf("发布后商品 ID = %q，期望 promo", got.StoreProductID)
	}
	if _, err := svc.RollbackConfigDraft(d.ID, "tester", "回滚验证"); err != nil {
		t.Fatalf("RollbackConfigDraft: %v", err)
	}
	if got, _ := configcatalog.LoadCatalogSKU(st.DB, "std_monthly"); got.StoreProductID != "com.notetooffer.app.std.monthly" {
		t.Fatalf("回滚后商品 ID = %q，期望新 ID", got.StoreProductID)
	}

	// 迁移发布单本身可回滚：回到旧 ID，审计落 admin_audit。
	if _, err := svc.RollbackConfigDraft(mig.ID, "tester", "回滚 r30 商品 ID 迁移验证"); err != nil {
		t.Fatalf("回滚迁移发布单: %v", err)
	}
	if got, _ := configcatalog.LoadCatalogSKU(st.DB, "std_monthly"); got.StoreProductID != "com.pivotpath.std.monthly" {
		t.Fatalf("回滚迁移后商品 ID = %q，期望旧 ID", got.StoreProductID)
	}
	if got, _ := configcatalog.LoadCatalogSKU(st.DB, "interview_pack"); got.StoreProductID != "com.pivotpath.pack.interview" {
		t.Fatalf("回滚迁移后 interview_pack 商品 ID = %q，期望旧 ID", got.StoreProductID)
	}
	var n int
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action='config_item_rollback'`).Scan(&n)
	if n == 0 {
		t.Fatal("回滚迁移没有写 audit")
	}

	// 再次启动 ensure：幂等改名（0 新增键），并写一条新的迁移发布单。
	if n := configcatalog.Seed(st.DB); n != 0 {
		t.Fatalf("回滚后再 Seed 新增 %d 键，期望 0", n)
	}
	if got, _ := configcatalog.LoadCatalogSKU(st.DB, "std_monthly"); got.StoreProductID != "com.notetooffer.app.std.monthly" {
		t.Fatalf("再次 ensure 后商品 ID = %q，期望新 ID", got.StoreProductID)
	}
	list, _ = svc.ListConfigDrafts(20)
	publishedMigrations, totalMigrations := 0, 0
	for _, d := range list {
		if strings.Contains(d.Note, "r30 非学生 SKU") {
			totalMigrations++
			if d.Status == "published" {
				publishedMigrations++
			}
		}
	}
	if totalMigrations != 2 || publishedMigrations != 1 {
		t.Fatalf("再次 ensure 后迁移发布单 total/published = %d/%d，期望 2/1（旧单已 rolled_back）",
			totalMigrations, publishedMigrations)
	}
}
