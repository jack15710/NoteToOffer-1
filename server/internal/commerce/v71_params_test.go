package commerce

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/store"
)

func skuSetup(t *testing.T) (*Service, func(key string, val any)) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "skus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	configcatalog.Seed(st.DB)
	svc := &Service{DB: st.DB, PaymentMock: func() bool { return true },
		lastBuy: map[string]buyRecord{}, buyTimes: map[string][]time.Time{}}
	set := func(key string, val any) {
		b, _ := json.Marshal(val)
		if _, err := st.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
			string(b), time.Now().UTC().Format(time.RFC3339), key); err != nil {
			t.Fatalf("set %s: %v", key, err)
		}
	}
	return svc, set
}

func skuByID(skus []V71SKU, id string) (V71SKU, bool) {
	for _, s := range skus {
		if s.ID == id {
			return s, true
		}
	}
	return V71SKU{}, false
}

// updateCatalogSKU 读 catalog.skus → 修改一个 SKU → 写回（模拟 Admin 编辑目录）。
func updateCatalogSKU(t *testing.T, svc *Service, id string, mutate func(*configcatalog.CatalogSKU)) {
	t.Helper()
	items := configcatalog.LoadCatalogSKUs(svc.DB)
	found := false
	for i := range items {
		if items[i].ID == id {
			mutate(&items[i])
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("目录缺 %s", id)
	}
	raw, _ := json.Marshal(items)
	val, _ := json.Marshal(string(raw))
	if _, err := svc.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(val), time.Now().UTC().Format(time.RFC3339), configcatalog.SKUsKey); err != nil {
		t.Fatal(err)
	}
}

func TestV71SKUParamsHotRead(t *testing.T) {
	svc, set := skuSetup(t)
	updateCatalogSKU(t, svc, "std_monthly", func(s *configcatalog.CatalogSKU) {
		s.Price = 21.99
		s.Currency = "USD"
		s.PeriodDays = 45
		s.StoreProductID = "com.pivotpath.std.monthly.test"
		s.IntroPrice = 9.99
		s.Grants["review"] = 15
		s.Grants["coach"] = 60
		s.Grants["coach_day"] = 8
	})
	set("feature.payments", true)

	skus := svc.V71SKUs()
	if len(skus) != 11 {
		t.Fatalf("SKU 数量 = %d，期望 11（6 订阅 + 2 学生订阅 + 2 单次包 + gray_invite）", len(skus))
	}
	std, ok := skuByID(skus, "std_monthly")
	if !ok {
		t.Fatal("缺 std_monthly")
	}
	if std.Amount != 21.99 || std.Price != "$21.99" || std.PriceNum != 21.99 {
		t.Fatalf("价格参数未热读: %+v", std)
	}
	if std.PeriodDays != 45 || std.StoreProductID != "com.pivotpath.std.monthly.test" || std.IntroPrice != 9.99 || std.Currency != "USD" {
		t.Fatalf("5 参数未热读: %+v", std)
	}
	for _, want := range []string{"完整评审 15 次/月", "教练卡 60 次/月（每日 8 次）", "计费周期 45 天"} {
		if !strings.Contains(std.Includes, want) {
			t.Fatalf("std Includes 缺 %q：%s", want, std.Includes)
		}
	}
	if std.IncludesSource != "config_items:catalog.skus.grants" {
		t.Fatalf("includes_source = %s", std.IncludesSource)
	}
	if std.ConfigKey != "catalog.skus" || std.Legacy {
		t.Fatalf("config key/legacy 标记错误: %+v", std)
	}
	if len(std.Grants) == 0 || std.Grants["review"] != 15 {
		t.Fatalf("grants 未随目录下发: %+v", std.Grants)
	}

	brag, ok := skuByID(skus, "brag_monthly")
	if !ok {
		t.Fatal("缺 brag_monthly")
	}
	if !strings.Contains(brag.Includes, "不含完整评审") || !strings.Contains(brag.Includes, "岗位对齐 1 次/月") {
		t.Fatalf("brag Includes 未按 grants 生成：%s", brag.Includes)
	}

	// 改 brag grants → Includes 立即变（不用发版）
	updateCatalogSKU(t, svc, "brag_monthly", func(s *configcatalog.CatalogSKU) { s.Grants["align"] = 2 })
	brag2, _ := skuByID(svc.V71SKUs(), "brag_monthly")
	if !strings.Contains(brag2.Includes, "岗位对齐 2 次/月") {
		t.Fatalf("改 catalog.skus.brag_monthly.grants 后文案没变：%s", brag2.Includes)
	}

	// sort 生效：gray_invite 最后；把 review_single 排到最前
	updateCatalogSKU(t, svc, "review_single", func(s *configcatalog.CatalogSKU) { s.Sort = 1 })
	first := svc.V71SKUs()[0]
	if first.ID != "review_single" {
		t.Fatalf("sort 排序失败，第一项 = %s", first.ID)
	}
}

func TestV71AliasFallbackOnly(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "alias.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// r20 前旧库：没有 catalog.skus，只有兼容别名和 pricing.<sku>.amount。
	if _, err := st.DB.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES
		('pricing.brag_monthly','4.99','2026-11-16T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	svc := &Service{DB: st.DB, PaymentMock: func() bool { return true },
		lastBuy: map[string]buyRecord{}, buyTimes: map[string][]time.Time{}}
	skus := svc.V71SKUs()
	if len(skus) != 6 {
		t.Fatalf("旧库回退 SKU 数量 = %d，期望 6", len(skus))
	}
	brag, _ := skuByID(skus, "brag_monthly")
	if brag.Amount != 4.99 {
		t.Fatalf("别名回退失败：amount=%v", brag.Amount)
	}
	// 未配置的 SKU 用目录默认值
	stdAnnual, _ := skuByID(skus, "std_annual")
	if stdAnnual.Amount != 99.99 || stdAnnual.PeriodDays != 365 {
		t.Fatalf("默认值兜底失败: %+v", stdAnnual)
	}
}

func TestPurchaseV71UsesConfiguredAmountAndPeriod(t *testing.T) {
	svc, _ := skuSetup(t)
	if _, err := svc.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES
		('acc_buy','buy@test.local','2026-11-16T00:00:00Z','2026-11-16T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	updateCatalogSKU(t, svc, "brag_monthly", func(s *configcatalog.CatalogSKU) {
		s.Price = 4.49
		s.PeriodDays = 7
	})
	before := time.Now().UTC()
	res, err := svc.PurchaseMockV71("acc_buy", "brag_monthly")
	if err != nil {
		t.Fatal(err)
	}
	if res.Price != 4.49 || res.Kind != "subscription" {
		t.Fatalf("mock 购买金额/kind = %v/%s，期望 4.49/subscription", res.Price, res.Kind)
	}
	days := res.PeriodEnd.Sub(before).Hours() / 24
	if days < 6.9 || days > 7.1 {
		t.Fatalf("订阅周期 = %.2f 天，期望 7（catalog.skus.period_days）", days)
	}
	var price float64
	var currency, subEnd string
	_ = svc.DB.QueryRow(`SELECT price_usd,currency FROM purchases WHERE account_id='acc_buy'`).Scan(&price, &currency)
	if price != 4.49 || currency != "USD" {
		t.Fatalf("purchases 金额/币种 = %v/%s", price, currency)
	}
	_ = svc.DB.QueryRow(`SELECT period_end FROM subscriptions WHERE account_id='acc_buy'`).Scan(&subEnd)
	if subEnd == "" {
		t.Fatal("subscriptions 未落库")
	}
}

// 旧库（无 catalog.skus）仍接受 pricing.<sku> 与新键 pricing.<sku>.amount，按最后修改时间取较新者。
func TestV71AliasLastWriteWins(t *testing.T) {
	svc, _ := skuSetup(t)
	if _, err := svc.DB.Exec(`DELETE FROM config_items WHERE key=?`, configcatalog.SKUsKey); err != nil {
		t.Fatal(err)
	}
	// 先改旧键（更新时间更晚）→ 旧键生效
	if _, err := svc.DB.Exec(`UPDATE config_items SET value_json='4.49', updated_at='2026-11-16T10:00:00Z' WHERE key='pricing.brag_monthly'`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DB.Exec(`UPDATE config_items SET value_json='3.99', updated_at='2026-11-16T09:00:00Z' WHERE key='pricing.brag_monthly.amount'`); err != nil {
		t.Fatal(err)
	}
	if brag, _ := skuByID(svc.V71SKUs(), "brag_monthly"); brag.Amount != 4.49 {
		t.Fatalf("旧键更新更晚时应取 4.49，实际 %v", brag.Amount)
	}
	// 再改新键（时间更晚）→ 新键生效
	if _, err := svc.DB.Exec(`UPDATE config_items SET value_json='5.49', updated_at='2026-11-16T11:00:00Z' WHERE key='pricing.brag_monthly.amount'`); err != nil {
		t.Fatal(err)
	}
	if brag, _ := skuByID(svc.V71SKUs(), "brag_monthly"); brag.Amount != 5.49 {
		t.Fatalf("新键更新更晚时应取 5.49，实际 %v", brag.Amount)
	}
}
