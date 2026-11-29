package configcatalog

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/store"
)

func TestDefaultCatalogSKUs(t *testing.T) {
	items := DefaultCatalogSKUs()
	if len(items) != 11 {
		t.Fatalf("默认 SKU 数 = %d，期望 11（6 订阅 + 2 学生订阅 + 2 单次包 + gray_invite）", len(items))
	}
	SortCatalogSKUs(items)
	kinds := map[string]int{}
	ids := map[string]bool{}
	for _, it := range items {
		kinds[it.Kind]++
		ids[it.ID] = true
		if it.ID == InviteSKUID {
			if it.Kind != "invite" || it.Price != 0 || it.PeriodDays != 30 {
				t.Fatalf("gray_invite 默认 = %+v", it)
			}
			want := map[string]int{"review": 3, "generate": 3, "align": 2, "diag": 1, "direction": 1, "coach": 10, "organize": 1,
				// r69：邀请制默认补 1 完整 + 1 快面（SKU 声明，ResolveInterview 直接读）。
				"interview_full": 1, "interview_quick": 1}
			for k, v := range want {
				if it.Grants[k] != v {
					t.Fatalf("gray_invite grants.%s = %d，期望 %d", k, it.Grants[k], v)
				}
			}
		}
	}
	if kinds["subscription"] != 8 || kinds["one_off"] != 2 || kinds["invite"] != 1 {
		t.Fatalf("kind 分布 = %+v", kinds)
	}
	for _, id := range []string{"std_monthly", "brag_monthly", "interview_pack", "review_single", InviteSKUID} {
		if !ids[id] {
			t.Fatalf("默认目录缺 %s", id)
		}
	}
	// 默认目录必须能通过严格校验（Seed 的默认值不能自己非法）。
	if err := ValidateCatalogSKUs(items); err != nil {
		t.Fatalf("默认目录校验失败: %v", err)
	}
}

func TestParseCatalogSKUsSortingAndValidation(t *testing.T) {
	raw := `[
	 {"id":"b_sku","name":"B","kind":"one_off","tier":"pack","price":2,"currency":"usd","period_days":0,"store_product_id":"","active":true,"sort":20,"grants":{"review":1}},
	 {"id":"a_sku","name":"A","kind":"subscription","tier":"standard","price":19.99,"period_days":30,"store_product_id":"com.test.a","active":false,"sort":10,"grants":{"review":3}}
	]`
	items, err := ParseCatalogSKUs(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != "a_sku" || items[1].ID != "b_sku" {
		t.Fatalf("sort 排序失败: %+v", items)
	}
	if items[0].Active || !items[1].Active {
		t.Fatalf("active 解析错误: %+v", items)
	}
	if items[1].Currency != "USD" {
		t.Fatalf("currency 未归一化: %s", items[1].Currency)
	}
	// config_items 里是 JSON 字符串包装，也要能读。
	quoted, _ := json.Marshal(raw)
	if _, err := ParseCatalogSKUs(string(quoted)); err != nil {
		t.Fatalf("JSON 字符串包装解析失败: %v", err)
	}

	badCases := []struct {
		name string
		raw  string
		want string
	}{
		{"重复 id", `[{"id":"x","name":"X","kind":"one_off","tier":"pack","price":1,"grants":{"review":1}},{"id":"x","name":"Y","kind":"one_off","tier":"pack","price":1,"grants":{"review":1}}]`, "重复"},
		{"非法 kind", `[{"id":"x","name":"X","kind":"coupon","tier":"pack","price":1,"grants":{"review":1}}]`, "kind"},
		{"负价格", `[{"id":"x","name":"X","kind":"one_off","tier":"pack","price":-1,"grants":{"review":1}}]`, "price"},
		{"订阅周期 0", `[{"id":"x","name":"X","kind":"subscription","tier":"standard","price":1,"period_days":0,"store_product_id":"s1"}]`, "period_days"},
		{"负 grants", `[{"id":"x","name":"X","kind":"one_off","tier":"pack","price":1,"grants":{"review":-1}}]`, "grants"},
		{"store id 重复", `[{"id":"x","name":"X","kind":"one_off","tier":"pack","price":1,"store_product_id":"same","grants":{"review":1}},{"id":"y","name":"Y","kind":"one_off","tier":"pack","price":1,"store_product_id":"same","grants":{"review":1}}]`, "store_product_id"},
	}
	for _, c := range badCases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ParseCatalogSKUs(c.raw); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("期望错误包含 %q，实际 %v", c.want, err)
			}
		})
	}
	// 空 store_product_id 允许重复。
	okRaw := `[{"id":"x","name":"X","kind":"one_off","tier":"pack","price":1,"grants":{"review":1}},{"id":"y","name":"Y","kind":"one_off","tier":"pack","price":1,"grants":{"interview":1}}]`
	if _, err := ParseCatalogSKUs(okRaw); err != nil {
		t.Fatalf("空 store_product_id 应可重复: %v", err)
	}
}

func TestLoadCatalogSKUsFallbackAndInvitePreference(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "skuscat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// 缺键 → 内置默认。
	items, source, perr := LoadCatalogSKUsWithSource(st.DB)
	if source != "defaults" || perr != nil || len(items) != 11 {
		t.Fatalf("缺键回退 = %s/%v/%d", source, perr, len(items))
	}
	// 坏 JSON → 回退默认（source=fallback）。
	if _, err := st.DB.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES(?,?,?)`,
		SKUsKey, `"{bad json"`, "2026-11-17T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	items, source, perr = LoadCatalogSKUsWithSource(st.DB)
	if source != "fallback" || perr == nil || len(items) != 11 {
		t.Fatalf("坏 JSON 回退 = %s/%v/%d", source, perr, len(items))
	}
	// 有效目录 → config_items。
	custom := DefaultCatalogSKUs()
	custom[0].Price = 7.77
	raw, _ := json.Marshal(custom)
	val, _ := json.Marshal(string(raw))
	if _, err := st.DB.Exec(`UPDATE config_items SET value_json=? WHERE key=?`, string(val), SKUsKey); err != nil {
		t.Fatal(err)
	}
	items, source, _ = LoadCatalogSKUsWithSource(st.DB)
	if source != "config_items" || items[0].Price != 7.77 {
		t.Fatalf("有效目录读取失败: %s/%v", source, items[0].Price)
	}

}

func TestGraySKUPreferenceAndCompatibility(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "graycat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	Seed(st.DB)
	// 旧键：7 天 + std_invite id。
	setRaw := func(key, val string) {
		t.Helper()
		b, _ := json.Marshal(val)
		if _, err := st.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
			string(b), "2026-11-17T00:00:00Z", key); err != nil {
			t.Fatal(err)
		}
	}
	setRaw(GraySKUKey, `{"id":"std_invite","name":"旧内测","kind":"invite","tier":"standard","period_days":7,"price":0,"grants":{"review":9},"active":true}`)
	// 新目录：5 天 + gray_invite。
	items := DefaultCatalogSKUs()
	for i := range items {
		if items[i].ID == InviteSKUID {
			items[i].PeriodDays = 5
			items[i].Grants["review"] = 4
		}
	}
	raw, _ := json.Marshal(items)
	setRaw(SKUsKey, string(raw))

	g := LoadGraySKU(st.DB)
	if g.ID != InviteSKUID || g.PeriodDays != 5 || g.Grants["review"] != 4 {
		t.Fatalf("新目录应优先：%+v", g)
	}
	ids := GraySKUCompatibleIDs(st.DB)
	joined := strings.Join(ids, ",")
	if !strings.Contains(joined, InviteSKUID) || !strings.Contains(joined, "std_invite") {
		t.Fatalf("兼容 id 缺旧/新：%v", ids)
	}
	// 删掉新目录键 → 回退旧 catalog.gray_sku。
	if _, err := st.DB.Exec(`DELETE FROM config_items WHERE key=?`, SKUsKey); err != nil {
		t.Fatal(err)
	}
	g = LoadGraySKU(st.DB)
	if g.ID != "std_invite" || g.PeriodDays != 7 || g.Grants["review"] != 9 {
		t.Fatalf("旧键回退失败：%+v", g)
	}
}

func TestGrayInviteMissingGrantMeansZero(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "graygrant.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	Seed(st.DB)
	items := DefaultCatalogSKUs()
	for i := range items {
		if items[i].ID == InviteSKUID {
			items[i].Grants = map[string]int{"review": 2}
		}
	}
	raw, _ := json.Marshal(items)
	setRaw := func(key, val string) {
		t.Helper()
		b, _ := json.Marshal(val)
		if _, err := st.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
			string(b), "2026-11-17T00:00:00Z", key); err != nil {
			t.Fatal(err)
		}
	}
	setRaw(SKUsKey, string(raw))
	g := LoadGraySKU(st.DB)
	if g.Grants["review"] != 2 {
		t.Fatalf("review = %d", g.Grants["review"])
	}
	for _, k := range []string{"generate", "align", "diag", "direction", "coach", "organize"} {
		if v, ok := g.Grant(k); !ok || v != 0 {
			t.Fatalf("缺省 grant %s 应为显式 0（不含），实际 %d/%v", k, v, ok)
		}
	}
}
