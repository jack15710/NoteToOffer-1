package admin2

import (
	"path/filepath"
	"testing"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/store"
)

func skuSvc(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "adminskus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	configcatalog.Seed(st.DB)
	return New(st.DB)
}

func auditCount(t *testing.T, svc *Service, action string) int {
	t.Helper()
	var n int
	if err := svc.DB.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action=?`, action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAdminSKUCRUDArchiveAudit(t *testing.T) {
	svc := skuSvc(t)
	list, err := svc.SKUList()
	if err != nil {
		t.Fatal(err)
	}
	if want := len(configcatalog.DefaultCatalogSKUs()); list.Source != "config_items" || list.Count != want {
		t.Fatalf("初始目录 = %s/%d，期望 config_items/%d", list.Source, list.Count, want)
	}
	// 新建 one_off 单次评审包。
	price := 4.99
	period := 0
	grants := map[string]int{"review": 2}
	in := SKUInput{ID: strp("review_twin"), Name: strp("双次评审包"), Kind: strp("one_off"),
		Tier: strp("pack"), Price: &price, PeriodDays: &period, Grants: &grants, Active: boolp(true),
		StoreProductID: strp("com.pivotpath.pack.twin")}
	sku, err := svc.CreateSKU("qa", in, "")
	if err != nil {
		t.Fatal(err)
	}
	if sku.ID != "review_twin" || sku.Sort <= 90 {
		t.Fatalf("新建 SKU 未自动排序/落值: %+v", sku)
	}
	if n := auditCount(t, svc, "sku_create"); n != 1 {
		t.Fatalf("sku_create audit = %d", n)
	}
	list, _ = svc.SKUList()
	if want := len(configcatalog.DefaultCatalogSKUs()) + 1; list.Count != want {
		t.Fatalf("新建后 count = %d，期望 %d", list.Count, want)
	}
	// 改价 / grants / active / sort。
	newPrice := 6.66
	newSort := 5
	newGrants := map[string]int{"review": 3}
	updated, err := svc.UpdateSKU("qa", "review_twin", SKUInput{Price: &newPrice, Sort: &newSort, Grants: &newGrants})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Price != 6.66 || updated.Sort != 5 || updated.Grants["review"] != 3 {
		t.Fatalf("更新未生效: %+v", updated)
	}
	if n := auditCount(t, svc, "sku_update"); n != 1 {
		t.Fatalf("sku_update audit = %d", n)
	}
	// 复制：自动 id + 新名称 + 自动排序。
	cp, err := svc.CreateSKU("qa", SKUInput{Name: strp("双次评审包（复制）")}, "review_twin")
	if err != nil {
		t.Fatal(err)
	}
	if cp.ID == "" || cp.ID == "review_twin" {
		t.Fatalf("复制 id 非法: %+v", cp)
	}
	if cp.Price != 6.66 || cp.Grants["review"] != 3 {
		t.Fatalf("复制未继承底稿: %+v", cp)
	}
	if cp.StoreProductID != "" {
		t.Fatalf("复制件应清空 store_product_id（全局唯一，需运营改新商品 ID）: %+v", cp)
	}
	if n := auditCount(t, svc, "sku_create"); n != 2 {
		t.Fatalf("复制应再写一条 sku_create，实际 %d", n)
	}
	// 归档。
	archived, err := svc.ArchiveSKU("qa", "review_twin", "测试归档")
	if err != nil {
		t.Fatal(err)
	}
	if archived.Active {
		t.Fatal("归档后 active 应为 false")
	}
	if n := auditCount(t, svc, "sku_archive"); n != 1 {
		t.Fatalf("sku_archive audit = %d", n)
	}
	// 归档项仍可读（不物理删除），但预览 active_only 不包含。
	all, _ := svc.SKUList()
	found := false
	for _, it := range all.Items {
		if it.ID == "review_twin" && !it.Active {
			found = true
		}
	}
	if !found {
		t.Fatal("归档项应从目录列表可读（active=false）")
	}
	preview, err := svc.PreviewSKUs(all.Items)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview) != all.Count {
		t.Fatalf("预览 count = %d", len(preview))
	}
}

func TestAdminSKUValidationAndConflicts(t *testing.T) {
	svc := skuSvc(t)
	price := 1.0
	grants := map[string]int{"review": 1}
	// 重复 id。
	if _, err := svc.CreateSKU("qa", SKUInput{ID: strp("std_monthly"), Name: strp("重复"),
		Kind: strp("one_off"), Tier: strp("pack"), Price: &price, Grants: &grants}, ""); err == nil {
		t.Fatal("重复 id 应 400")
	} else if code, _, _ := AsErr(err); code != "BAD_REQUEST" {
		t.Fatalf("重复 id 错误码 = %s", code)
	}
	// 非法 kind。
	if _, err := svc.CreateSKU("qa", SKUInput{ID: strp("bad_kind"), Name: strp("非法"),
		Kind: strp("coupon"), Tier: strp("pack"), Price: &price, Grants: &grants}, ""); err == nil {
		t.Fatal("非法 kind 应 400")
	}
	// 负价格。
	neg := -1.0
	if _, err := svc.CreateSKU("qa", SKUInput{ID: strp("bad_price"), Name: strp("负价"),
		Kind: strp("one_off"), Tier: strp("pack"), Price: &neg, Grants: &grants}, ""); err == nil {
		t.Fatal("负价格应 400")
	}
	// store_product_id 冲突（r30：默认 std_monthly 商品 ID 已改 com.notetooffer.app.std.monthly）。
	if _, err := svc.CreateSKU("qa", SKUInput{ID: strp("dup_store"), Name: strp("重复商品"),
		Kind: strp("one_off"), Tier: strp("pack"), Price: &price, StoreProductID: strp("com.notetooffer.app.std.monthly"),
		Grants: &grants}, ""); err == nil {
		t.Fatal("store_product_id 冲突应 400")
	}
	// 不存在的更新/归档 → 404。
	if _, err := svc.UpdateSKU("qa", "nope", SKUInput{Price: &price}); err == nil {
		t.Fatal("不存在 SKU 更新应 404")
	} else if code, _, _ := AsErr(err); code != "NOT_FOUND" {
		t.Fatalf("不存在错误码 = %s", code)
	}
	if _, err := svc.ArchiveSKU("qa", "nope", ""); err == nil {
		t.Fatal("不存在 SKU 归档应 404")
	}
	// 校验失败不落库、不写审计。
	var n int
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action IN ('sku_create','sku_update','sku_archive')`).Scan(&n)
	if n != 0 {
		t.Fatalf("校验失败不应写审计，实际 %d", n)
	}
}

func TestSKUListFallbackDoesNotCrash(t *testing.T) {
	svc := skuSvc(t)
	if _, err := svc.DB.Exec(`UPDATE config_items SET value_json=? WHERE key=?`, `"{bad`, configcatalog.SKUsKey); err != nil {
		t.Fatal(err)
	}
	res, err := svc.SKUList()
	if err != nil {
		t.Fatal(err)
	}
	if want := len(configcatalog.DefaultCatalogSKUs()); res.Source != "fallback" || res.Count != want || res.Warning == "" {
		t.Fatalf("坏 JSON 回退 = %+v", res)
	}
	// 预览当前生效（回退）目录也应可用。
	if _, err := svc.PreviewSKUs(nil); err != nil {
		t.Fatal(err)
	}
	// 新建应基于回退默认目录写入完整默认数 + 1（不会丢掉内置 SKU）。
	price := 1.0
	grants := map[string]int{"review": 1}
	if _, err := svc.CreateSKU("qa", SKUInput{ID: strp("new_after_bad"), Name: strp("修复后新建"),
		Kind: strp("one_off"), Tier: strp("pack"), Price: &price, Grants: &grants}, ""); err != nil {
		t.Fatal(err)
	}
	var raw string
	_ = svc.DB.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, configcatalog.SKUsKey).Scan(&raw)
	items, perr := configcatalog.ParseCatalogSKUs(raw)
	if want := len(configcatalog.DefaultCatalogSKUs()) + 1; perr != nil || len(items) != want {
		t.Fatalf("修复后目录 = %d/%v", len(items), perr)
	}
}

func strp(s string) *string { return &s }
func boolp(b bool) *bool    { return &b }
