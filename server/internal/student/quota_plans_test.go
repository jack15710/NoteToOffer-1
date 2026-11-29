package student

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/store"
)

func plansSvc(t *testing.T) (*Service, func(items []configcatalog.CatalogSKU)) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "student-plans.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	configcatalog.Seed(st.DB)
	svc := New(st.DB, nil, nil)
	write := func(items []configcatalog.CatalogSKU) {
		raw, _ := json.Marshal(items)
		if _, err := st.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
			string(raw), time.Now().UTC().Format(time.RFC3339), configcatalog.SKUsKey); err != nil {
			t.Fatal(err)
		}
	}
	return svc, write
}

func TestEntitlementsViewPlansFromCatalogSKU(t *testing.T) {
	svc, _ := plansSvc(t)
	v := svc.EntitlementsView("acc_plans")
	if len(v.Plans) != 2 {
		t.Fatalf("plans=%d，期望 2", len(v.Plans))
	}
	byID := map[string]StudentPlan{}
	for _, p := range v.Plans {
		byID[p.ID] = p
	}
	season, ok := byID["student_season"]
	if !ok || season.PriceUSD != 14.99 || season.Days != 90 || season.Period != "quarter" {
		t.Fatalf("season plan=%+v", season)
	}
	if season.Grants["tailor"] != 3 || season.Grants["student_review"] != 3 || season.Grants["student_generate"] != 3 {
		t.Fatalf("season grants=%v", season.Grants)
	}
	annual, ok := byID["student_annual"]
	if !ok || annual.PriceUSD != 29.99 || annual.Days != 365 || annual.Period != "year" {
		t.Fatalf("annual plan=%+v", annual)
	}
	// 旧字段仍在（老客户端兼容），且价格优先来自 SKU。
	if v.Prices["season_usd"] != 14.99 || v.Prices["annual_usd"] != 29.99 {
		t.Fatalf("旧 prices 键=%v", v.Prices)
	}
	for _, k := range []string{"season_days", "interview_pack", "pack_size"} {
		if _, ok := v.Prices[k]; !ok {
			t.Fatalf("旧 prices 缺 %s: %v", k, v.Prices)
		}
	}
}

func TestEntitlementsViewFollowsSKUPriceChange(t *testing.T) {
	svc, write := plansSvc(t)
	items := configcatalog.DefaultCatalogSKUs()
	for i := range items {
		switch items[i].ID {
		case "student_season":
			items[i].Price = 19.99
			items[i].Grants["tailor"] = 5
		case "student_annual":
			items[i].Price = 39.99
		}
	}
	write(items)
	v := svc.EntitlementsView("acc_plans")
	byID := map[string]StudentPlan{}
	for _, p := range v.Plans {
		byID[p.ID] = p
	}
	if byID["student_season"].PriceUSD != 19.99 || byID["student_annual"].PriceUSD != 39.99 {
		t.Fatalf("调价未跟随: %+v", byID)
	}
	if byID["student_season"].Grants["tailor"] != 5 {
		t.Fatalf("grants 未跟随: %v", byID["student_season"].Grants)
	}
	if v.Prices["season_usd"] != 19.99 || v.Prices["annual_usd"] != 39.99 {
		t.Fatalf("旧 prices 未跟随: %v", v.Prices)
	}
}

func TestStudentPlansAfterLegacyCatalogSeed(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "student-legacy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	configcatalog.Seed(st.DB)
	old := []configcatalog.CatalogSKU{}
	for _, it := range configcatalog.DefaultCatalogSKUs() {
		if it.ID != "student_season" && it.ID != "student_annual" {
			old = append(old, it)
		}
	}
	raw, _ := json.Marshal(old)
	if _, err := st.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(raw), time.Now().UTC().Format(time.RFC3339), configcatalog.SKUsKey); err != nil {
		t.Fatal(err)
	}
	// 存量库重启：Seed 幂等追加缺失的学生 SKU。
	configcatalog.Seed(st.DB)
	v := New(st.DB, nil, nil).EntitlementsView("acc_legacy")
	if len(v.Plans) != 2 {
		t.Fatalf("plans=%d，期望 2（存量库补齐后）", len(v.Plans))
	}
	byID := map[string]StudentPlan{}
	for _, p := range v.Plans {
		byID[p.ID] = p
	}
	if byID["student_season"].PriceUSD != 14.99 || byID["student_season"].Grants["tailor"] != 3 {
		t.Fatalf("season=%+v", byID["student_season"])
	}
	if byID["student_annual"].PriceUSD != 29.99 {
		t.Fatalf("annual=%+v", byID["student_annual"])
	}
}
