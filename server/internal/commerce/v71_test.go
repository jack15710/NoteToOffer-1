package commerce

import (
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/resume"
	"pivotpath/server/internal/store"
)

func TestV71SKUsFromConfigItems(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "v71sku.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.DB.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES
		('pricing.brag_monthly','4.99','2026-11-16T00:00:00Z'),
		('pricing.std_monthly','19.99','2026-11-16T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	svc := &Service{DB: st.DB, PaymentMock: func() bool { return true },
		lastBuy: map[string]buyRecord{}, buyTimes: map[string][]time.Time{}}
	skus := svc.V71SKUs()
	if len(skus) != 6 {
		t.Fatalf("v7.1 SKU 数量 = %d，期望 6", len(skus))
	}
	byID := map[string]V71SKU{}
	for _, s := range skus {
		byID[s.ID] = s
	}
	if byID["brag_monthly"].PriceNum != 4.99 {
		t.Fatalf("价格应读 config_items（4.99），实际 %v", byID["brag_monthly"].PriceNum)
	}
	// 未配置的 key 用默认值兜底
	if byID["std_annual"].PriceNum != 99.99 {
		t.Fatalf("std_annual 默认价 = %v", byID["std_annual"].PriceNum)
	}
	if byID["brag_monthly"].Tier != "brag" || byID["std_monthly"].Tier != "standard" {
		t.Fatalf("tier 映射错误: %+v", byID)
	}
}

func TestPurchaseMockV71WritesEntitlements(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "v71buy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := "2026-11-16T00:00:00Z"
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_v71','v71@test.com',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	svc := &Service{DB: st.DB, PaymentMock: func() bool { return true },
		lastBuy: map[string]buyRecord{}, buyTimes: map[string][]time.Time{}}

	// brag 月付
	res, err := svc.PurchaseMockV71("acc_v71", "brag_monthly")
	if err != nil {
		t.Fatalf("brag_monthly: %v", err)
	}
	if res.Price != 3.99 || res.EntitlementID == "" || res.SubscriptionID == "" {
		t.Fatalf("brag 回执不完整: %+v", res)
	}
	var sku, exp string
	if err := st.DB.QueryRow(`SELECT sku, COALESCE(expires_at,'') FROM entitlements WHERE account_id='acc_v71' AND sku='brag_monthly'`).
		Scan(&sku, &exp); err != nil || sku != "brag_monthly" || exp == "" {
		t.Fatalf("entitlement 未落账: sku=%q exp=%q err=%v", sku, exp, err)
	}
	var purchases, subs, ledger int
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM purchases WHERE account_id='acc_v71'`).Scan(&purchases)
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM subscriptions WHERE account_id='acc_v71'`).Scan(&subs)
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM ledger_entries WHERE account_id='acc_v71'`).Scan(&ledger)
	if purchases != 1 || subs != 1 || ledger != 1 {
		t.Fatalf("落账行数 purchase=%d sub=%d ledger=%d", purchases, subs, ledger)
	}
	// 不写假埋点
	var events int
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM analytics_events WHERE account_id='acc_v71'`).Scan(&events)
	if events != 0 {
		t.Fatalf("mock 购买不应写 analytics_events，实际 %d", events)
	}

	// tier 前缀映射（brag / standard）
	rs := resume.New(st.DB, nil, nil, "")
	if tier, _ := rs.Tier("acc_v71"); tier != "brag" {
		t.Fatalf("brag entitlement → tier=%s", tier)
	}

	// std 月付（新账号避免 60s 去重与购买限流干扰）
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_v71b','v71b@test.com',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PurchaseMockV71("acc_v71b", "std_monthly"); err != nil {
		t.Fatalf("std_monthly: %v", err)
	}
	if tier, _ := rs.Tier("acc_v71b"); tier != "standard" {
		t.Fatalf("std entitlement → tier=%s", tier)
	}

	// 首月体验每个账号限一次（清 60s 去重窗后第二次应报 ALREADY_OWNED）
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_v71c','v71c@test.com',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PurchaseMockV71("acc_v71c", "brag_intro_first_month"); err != nil {
		t.Fatalf("intro 首次: %v", err)
	}
	svc.mu.Lock()
	svc.lastBuy = map[string]buyRecord{}
	svc.mu.Unlock()
	if _, err := svc.PurchaseMockV71("acc_v71c", "brag_intro_first_month"); err == nil {
		t.Fatal("首月体验第二次应被拒绝")
	}

	// 未知 SKU
	if _, err := svc.PurchaseMockV71("acc_v71c", "nope"); err == nil {
		t.Fatal("未知 SKU 应被拒绝")
	}
}
