package configcatalog

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

func TestSeedAppendsMissingStudentSKUsWithoutOverwriting(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "sku-add-defaults.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	Seed(st.DB)

	// 模拟存量旧库：9 个 SKU（无 student_season/annual），且 std_monthly 已被管理员改成 18.88。
	old := []CatalogSKU{}
	for _, it := range DefaultCatalogSKUs() {
		if it.ID == "student_season" || it.ID == "student_annual" {
			continue
		}
		if it.ID == "std_monthly" {
			it.Price = 18.88
		}
		old = append(old, it)
	}
	raw, _ := json.Marshal(old)
	if _, err := st.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(raw), time.Now().UTC().Format(time.RFC3339), SKUsKey); err != nil {
		t.Fatal(err)
	}

	// 再次启动 Seed → 幂等追加缺失 SKU，不覆盖已有 std_monthly 价格。
	Seed(st.DB)
	var stored string
	_ = st.DB.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, SKUsKey).Scan(&stored)
	items, perr := ParseCatalogSKUs(stored)
	if perr != nil || len(items) != 11 {
		t.Fatalf("迁移后目录=%d/%v，期望 11", len(items), perr)
	}
	byID := map[string]CatalogSKU{}
	for _, it := range items {
		byID[it.ID] = it
	}
	season, ok := byID["student_season"]
	if !ok || season.Price != 14.99 || season.PeriodDays != 90 || season.Grants["tailor"] != 3 || season.Grants["student_review"] != 3 {
		t.Fatalf("student_season=%+v ok=%v", season, ok)
	}
	if annual, ok := byID["student_annual"]; !ok || annual.Price != 29.99 || annual.PeriodDays != 365 {
		t.Fatalf("student_annual=%+v ok=%v", annual, ok)
	}
	if byID["std_monthly"].Price != 18.88 {
		t.Fatalf("已有 std_monthly 价格被覆盖: %v", byID["std_monthly"].Price)
	}
	// 有 release + audit。
	var rel, aud int
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM config_releases WHERE note LIKE '%r48a%'`).Scan(&rel)
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action='config_item_migrate' AND after_json LIKE '%student_season%'`).Scan(&aud)
	if rel < 1 || aud < 1 {
		t.Fatalf("缺 release/audit: rel=%d aud=%d", rel, aud)
	}
	// 幂等：再跑迁移 0 追加。
	if m, err := EnsureCatalogSKUMissingDefaults(st.DB); err != nil || len(m.Added) != 0 {
		t.Fatalf("第二次应 0 追加: %+v err=%v", m, err)
	}
}
