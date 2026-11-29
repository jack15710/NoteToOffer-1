package configcatalog

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/store"
)

// 目录必须是“所有 config_items 键的完整定义”：新增键不登记 = 测试红。
func TestUpgradeLegacyBudgetDefaults(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "budget-upgrade.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	Seed(st.DB)
	if _, err := st.DB.Exec(`UPDATE config_items SET value_json='80000' WHERE key='model.p1_budget_out'`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE config_items SET value_json='60000' WHERE key='model.p2_budget_out'`); err != nil {
		t.Fatal(err)
	}
	if n := UpgradeLegacyBudgetDefaults(st.DB); n != 1 {
		t.Fatalf("升级键数 = %d，期望 1（只升级仍为旧默认 80000 的键）", n)
	}
	var p1, p2 string
	_ = st.DB.QueryRow(`SELECT value_json FROM config_items WHERE key='model.p1_budget_out'`).Scan(&p1)
	_ = st.DB.QueryRow(`SELECT value_json FROM config_items WHERE key='model.p2_budget_out'`).Scan(&p2)
	if p1 != "300000" {
		t.Fatalf("P1 预算 = %s，期望 300000", p1)
	}
	if p2 != "60000" {
		t.Fatalf("管理员显式值被覆盖: p2=%s（期望 60000）", p2)
	}
	if n := UpgradeLegacyBudgetDefaults(st.DB); n != 0 {
		t.Fatalf("幂等升级应 0，实际 %d", n)
	}
}

func TestCatalogCompleteness(t *testing.T) {
	defs := All()
	if len(defs) < 70 {
		t.Fatalf("目录只有 %d 键，期望 >=70", len(defs))
	}
	seen := map[string]bool{}
	for _, d := range defs {
		if strings.TrimSpace(d.Key) == "" {
			t.Fatal("存在空 key")
		}
		if seen[d.Key] {
			t.Fatalf("重复 key: %s", d.Key)
		}
		seen[d.Key] = true
		if strings.TrimSpace(d.Label) == "" || strings.TrimSpace(d.Description) == "" {
			t.Fatalf("%s 缺 label/description（每键必须有清晰中文定义）", d.Key)
		}
		if strings.TrimSpace(d.Unit) == "" {
			t.Fatalf("%s 缺 unit", d.Key)
		}
		if strings.TrimSpace(d.Reference) == "" {
			t.Fatalf("%s 缺 reference（标准引用点）", d.Key)
		}
		switch d.Scope {
		case "pricing", "quota", "model", "feature":
		default:
			t.Fatalf("%s scope=%s 不在四域内", d.Key, d.Scope)
		}
		switch d.Type {
		case "number", "bool", "string":
		default:
			t.Fatalf("%s type=%s 非法", d.Key, d.Type)
		}
		if !d.Legacy && !d.Hot {
			t.Fatalf("%s 非 legacy 必须 hot=true（改完必须热生效）", d.Key)
		}
		if d.Legacy && d.Seed && d.Key != "quota.review.rerun_soft_cap" {
			t.Fatalf("%s 标 legacy 却仍在种子（只允许 rerun 预留键）", d.Key)
		}
	}
	// v7.1 SKU 五参数 + 旧别名必须齐全
	for _, sku := range SKUs() {
		for _, field := range []string{"amount", "currency", "period_days", "store_product_id", "intro_price"} {
			if !seen[PricingKey(sku.ID, field)] {
				t.Fatalf("SKU %s 缺键 %s", sku.ID, PricingKey(sku.ID, field))
			}
		}
		if !seen[AliasKey(sku.ID)] {
			t.Fatalf("SKU %s 缺兼容别名 %s", sku.ID, AliasKey(sku.ID))
		}
	}
	// 旧 SKU legacy 必须在目录里（不能在代码里“可配置”却读文件）
	for _, k := range []string{"pricing.pro_quarterly", "pricing.campaign", "pricing.sprint_pack", "pricing.interview_pack"} {
		d, ok := ByKey(k)
		if !ok || !d.Legacy {
			t.Fatalf("旧 SKU 键 %s 必须登记且 legacy=true", k)
		}
	}
}

func TestSeedCoversCatalogAndKeepsAliasPrice(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "cat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// 模拟升级：旧库只有 34 键，且运营把 brag 月付改成 4.49；新 amount 键应继承 4.49 而不是默认 3.99。
	if _, err := st.DB.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES
		('pricing.brag_monthly','4.49','2026-11-16T00:00:00Z'),
		('quota.std.review_per_month','15','2026-11-16T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if n := Seed(st.DB); n < 60 {
		t.Fatalf("Seed 新增 %d 键，期望 >=60", n)
	}
	rows, err := st.DB.Query(`SELECT key,value_json FROM config_items`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cur := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		cur[k] = v
	}
	for _, d := range All() {
		if !d.Seed {
			continue
		}
		raw, ok := cur[d.Key]
		if !ok {
			t.Fatalf("Seed=true 的键 %s 没有写进 config_items", d.Key)
		}
		if d.Key == "pricing.brag_monthly.amount" {
			var v float64
			if json.Unmarshal([]byte(raw), &v) != nil || v != 4.49 {
				t.Fatalf("升级继承旧别名价失败：amount=%s，期望 4.49", raw)
			}
			continue
		}
		if d.Key == "pricing.brag_monthly" || d.Key == "quota.std.review_per_month" {
			continue // 已有运营值，不覆盖
		}
		var got, want any
		if err := json.Unmarshal([]byte(raw), &got); err != nil {
			t.Fatalf("%s value_json 非法: %v", d.Key, err)
		}
		want = d.Default
		gb, _ := json.Marshal(got)
		wb, _ := json.Marshal(want)
		if string(gb) != string(wb) {
			t.Fatalf("%s 默认值 = %s，目录定义 = %s", d.Key, gb, wb)
		}
	}
	// 反向：config_items 里每个键都必须有目录定义（未登记键不允许长期存在）
	for k := range cur {
		if _, ok := ByKey(k); !ok {
			t.Fatalf("config_items 有未登记键 %s（目录不完整）", k)
		}
	}
	// 幂等：第二次 Seed 0 新增
	if n := Seed(st.DB); n != 0 {
		t.Fatalf("第二次 Seed 新增 %d，期望 0", n)
	}
	// legacy 文件价不写进 config_items
	for _, k := range []string{"pricing.pro_quarterly", "pricing.campaign", "pricing.sprint_pack"} {
		if _, ok := cur[k]; ok {
			t.Fatalf("legacy 文件价 %s 不应写进 config_items", k)
		}
	}
}

func TestCheckValueRanges(t *testing.T) {
	if err := CheckValue("quota.std.review_per_month", float64(15)); err != nil {
		t.Fatalf("15 应合法: %v", err)
	}
	if err := CheckValue("quota.std.review_per_month", "15"); err == nil {
		t.Fatal("字符串应被拒")
	}
	if err := CheckValue("quota.std.review_per_month", float64(-1)); err == nil {
		t.Fatal("负数应被拒")
	}
	if err := CheckValue("pricing.brag_monthly.amount", float64(0)); err == nil {
		t.Fatal("0 价应被拒")
	}
	if err := CheckValue("model.p1_budget_out", float64(9999999)); err == nil {
		t.Fatal("超过 max 应被拒")
	}
	if err := CheckValue("feature.merge", "true"); err == nil {
		t.Fatal("布尔键写字符串应被拒")
	}
	if err := CheckValue("unknown.key", float64(1)); err == nil {
		t.Fatal("未登记键应被拒")
	}
	if err := CheckValue("feature.merge", true); err != nil {
		t.Fatalf("布尔 true 应合法: %v", err)
	}
}
