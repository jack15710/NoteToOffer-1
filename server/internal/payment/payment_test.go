package payment

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

func testSvc(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "pay.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	cat := map[string]SKU{
		"student_season":        {ID: "student_season", Name: "学生投递季通行证", PriceNum: 14.99, Kind: "subscription", Period: "quarterly", Market: "US"},
		"student_annual":        {ID: "student_annual", Name: "学生年卡", PriceNum: 29.99, Kind: "subscription", Period: "yearly", Market: "US"},
		"student_interview_pack": {ID: "student_interview_pack", Name: "面试包 5 场", PriceNum: 9.99, Kind: "one_off", Market: "US"},
	}
	svc := New(st.DB, func() map[string]SKU { return cat })
	svc.Now = func() time.Time { return time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC) }
	return svc, st
}

func ensureAccount(t *testing.T, st *store.Store, id string) {
	t.Helper()
	if _, err := st.DB.Exec(`INSERT OR IGNORE INTO accounts (id,email,pass_hash,display_name,created_at,updated_at)
		VALUES(?,?, '', 'test', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, id, id+"@test.local"); err != nil {
		t.Fatalf("ensure account: %v", err)
	}
}

func TestQuoteWithCoupons(t *testing.T) {
	svc, st := testSvc(t)
	ensureAccount(t, st, "acc1")
	q, err := svc.Quote("acc1", "student_season", "")
	if err != nil {
		t.Fatal(err)
	}
	if q.ListCents != 1499 || q.AmountCents != 1499 {
		t.Fatalf("原价错误: %+v", q)
	}
	if _, err := svc.CreateCoupon(Coupon{Code: "OFF20", Kind: "percent", Percent: 20, Active: true}); err != nil {
		t.Fatal(err)
	}
	q, err = svc.Quote("acc1", "student_season", "off20")
	if err != nil {
		t.Fatal(err)
	}
	if q.AmountCents != 1199 || q.DiscountCents != 300 {
		t.Fatalf("八折计算错误: %+v", q)
	}
	if _, err := svc.CreateCoupon(Coupon{Code: "FIVEOFF", Kind: "amount", AmountCents: 500, Active: true}); err != nil {
		t.Fatal(err)
	}
	q, _ = svc.Quote("acc1", "student_season", "FIVEOFF")
	if q.AmountCents != 999 {
		t.Fatalf("满减错误: %+v", q)
	}
	// 超额减免 → 0（不能负）
	if _, err := svc.CreateCoupon(Coupon{Code: "BIG", Kind: "amount", AmountCents: 99999, Active: true}); err != nil {
		t.Fatal(err)
	}
	q, _ = svc.Quote("acc1", "student_season", "BIG")
	if q.AmountCents != 0 {
		t.Fatalf("不能为负: %+v", q)
	}
	// 加天券
	if _, err := svc.CreateCoupon(Coupon{Code: "PLUS30", Kind: "days", BonusDays: 30, Active: true}); err != nil {
		t.Fatal(err)
	}
	q, _ = svc.Quote("acc1", "student_season", "PLUS30")
	if q.BonusDays != 30 || q.AmountCents != 1499 {
		t.Fatalf("加天券错误: %+v", q)
	}
}

func TestCouponValidation(t *testing.T) {
	svc, st := testSvc(t)
	ensureAccount(t, st, "acc9")
	ensureAccount(t, st, "acc8")
	ensureAccount(t, st, "acc1")
	if _, err := svc.CreateCoupon(Coupon{Code: "BADPCT", Kind: "percent", Percent: 0, Active: true}); err == nil {
		t.Fatal("percent=0 应拒绝")
	}
	if _, err := svc.CreateCoupon(Coupon{Code: "OLD", Kind: "percent", Percent: 10, EndsAt: "2026-01-01T00:00:00Z", Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Quote("acc1", "student_season", "OLD"); err == nil {
		t.Fatal("过期券应拒绝")
	} else if code, _, _ := AsErr(err); code != CodeCouponInvalid {
		t.Fatalf("错误码应为 COUPON_INVALID: %v", err)
	}
	if _, err := svc.CreateCoupon(Coupon{Code: "ONLYANNUAL", Kind: "percent", Percent: 10, PlanScope: "student_annual", Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Quote("acc1", "student_season", "ONLYANNUAL"); err == nil {
		t.Fatal("范围外券应拒绝")
	}
	if _, err := svc.CreateCoupon(Coupon{Code: "ONCE", Kind: "percent", Percent: 10, MaxRedemptions: 1, Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.CreateOrder("acc9", "student_season", "ONCE", "idem-once", "mock"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Quote("acc8", "student_season", "ONCE"); err == nil {
		t.Fatal("名额用尽应拒绝")
	} else if code, _, _ := AsErr(err); code != CodeCouponExhausted {
		t.Fatalf("错误码应为 COUPON_EXHAUSTED: %v", err)
	}
	// 同一账户不能重复用同券（用不限名额的券独立验证，避免被「名额用尽」先命中）
	if _, err := svc.CreateCoupon(Coupon{Code: "ONCE2", Kind: "percent", Percent: 10, MaxRedemptions: 0, Active: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.CreateOrder("acc9", "student_season", "ONCE2", "idem-once2", "mock"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Quote("acc9", "student_season", "ONCE2"); err == nil {
		t.Fatal("同账户重复使用应拒绝")
	} else if code, _, _ := AsErr(err); code != CodeCouponUsed {
		t.Fatalf("错误码应为 COUPON_ALREADY_USED: %v", err)
	}
}

func TestMockOrderIdempotentAndGrant(t *testing.T) {
	svc, st := testSvc(t)
	ensureAccount(t, st, "acc1")
	o1, extra, err := svc.CreateOrder("acc1", "student_season", "", "key-1", "mock")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if o1.Status != "paid" || extra["auto_paid"] != true {
		t.Fatalf("mock 下单应立即支付: %+v", o1)
	}
	o2, extra2, err := svc.CreateOrder("acc1", "student_season", "", "key-1", "mock")
	if err != nil {
		t.Fatal(err)
	}
	if o2.ID != o1.ID || extra2["idempotent_replay"] != true {
		t.Fatalf("幂等应返回同一订单: %s vs %s", o1.ID, o2.ID)
	}
	var ents, subs, buys int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM entitlements WHERE account_id='acc1' AND sku='student_season'`).Scan(&ents)
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM subscriptions WHERE account_id='acc1' AND sku='student_season'`).Scan(&subs)
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM purchases WHERE account_id='acc1'`).Scan(&buys)
	if ents != 1 || subs != 1 || buys != 1 {
		t.Fatalf("权益/订阅/流水应各 1 条: ent=%d sub=%d buy=%d", ents, subs, buys)
	}
	var price int64
	_ = st.DB.QueryRow(`SELECT price_cents FROM grandfather_prices WHERE sku='student_season' AND account_id='acc1'`).Scan(&price)
	if price != 1499 {
		t.Fatalf("锁价应写入 1499，得到 %d", price)
	}
}

func TestGrandfatherPriceKeepsOldPrice(t *testing.T) {
	svc, st := testSvc(t)
	ensureAccount(t, st, "acc1")
	ensureAccount(t, st, "acc2")
	if _, _, err := svc.CreateOrder("acc1", "student_season", "", "g-1", "mock"); err != nil {
		t.Fatal(err)
	}
	// 涨价：SKU 目录改成 19.99
	svc.SKUs = func() map[string]SKU {
		return map[string]SKU{"student_season": {ID: "student_season", Name: "学生投递季通行证", PriceNum: 19.99, Kind: "subscription", Period: "quarterly", Market: "US"}}
	}
	q, err := svc.Quote("acc1", "student_season", "")
	if err != nil {
		t.Fatal(err)
	}
	if !q.Grandfathered || q.AmountCents != 1499 {
		t.Fatalf("老用户应按锁价 14.99: %+v", q)
	}
	q2, _ := svc.Quote("acc2", "student_season", "")
	if q2.AmountCents != 1999 || q2.Grandfathered {
		t.Fatalf("新用户应按新价 19.99: %+v", q2)
	}
}

func TestRefundRevokesEntitlement(t *testing.T) {
	svc, st := testSvc(t)
	ensureAccount(t, st, "acc1")
	o, _, err := svc.CreateOrder("acc1", "student_season", "", "r-1", "mock")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Refund(o.ID, "ops", "", o.AmountCents); err == nil {
		t.Fatal("无原因退款应拒绝")
	}
	// 部分退款：权益保留
	r, err := svc.Refund(o.ID, "ops", "用户投诉部分体验", 500)
	if err != nil {
		t.Fatalf("partial refund: %v", err)
	}
	if r.AmountCents != 500 {
		t.Fatalf("退款金额错误: %+v", r)
	}
	o2, _ := svc.Order(o.ID)
	if o2.Status != "partially_refunded" {
		t.Fatalf("部分退款状态错误: %s", o2.Status)
	}
	var active int
	_ = st.DB.QueryRow(`SELECT active FROM entitlements WHERE account_id='acc1' AND sku='student_season'`).Scan(&active)
	if active != 1 {
		t.Fatal("部分退款不应撤权益")
	}
	// 全额退款：撤权益
	if _, err := svc.Refund(o.ID, "ops", "误购全额退款", o2.AmountCents); err != nil {
		t.Fatal(err)
	}
	_ = st.DB.QueryRow(`SELECT active FROM entitlements WHERE account_id='acc1' AND sku='student_season'`).Scan(&active)
	if active != 0 {
		t.Fatal("全额退款应撤权益")
	}
	o3, _ := svc.Order(o.ID)
	if o3.Status != "refunded" {
		t.Fatalf("全额退款状态错误: %s", o3.Status)
	}
	var audits int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM config_audit WHERE action='payment_refund'`).Scan(&audits)
	if audits < 2 {
		t.Fatalf("退款必须写审计: %d", audits)
	}
}

func signStripe(secret, ts string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts))
	mac.Write([]byte("."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func TestStripeWebhookSignature(t *testing.T) {
	svc, st := testSvc(t)
	ensureAccount(t, st, "acc1")
	svc.WebhookSecret = func() string { return "whsec_test" }
	// 先建一个 stripe 订单（不会自动支付）
	o, _, err := svc.CreateOrder("acc1", "student_season", "", "s-1", "stripe")
	if err != nil && !isNotConfigured(err) {
		t.Fatalf("create stripe order: %v", err)
	}
	if o == nil {
		t.Fatalf("stripe create 应返回订单（pending）")
	}
	body, _ := json.Marshal(map[string]any{
		"type": "payment_intent.succeeded",
		"data": map[string]any{"object": map[string]any{"id": "pi_123", "metadata": map[string]string{"order_id": o.ID}}},
	})
	ts := "1794280000"
	// 签名错误 → SIGNATURE_INVALID
	if _, err := svc.HandleWebhook("stripe", map[string]string{"Stripe-Signature": "t=" + ts + ",v1=deadbeef"}, body); err == nil {
		t.Fatal("错误签名必须拒绝")
	} else if code, _, _ := AsErr(err); code != CodeSignature {
		t.Fatalf("错误码应为 SIGNATURE_INVALID: %v", err)
	}
	// 正确签名 → paid
	sig := "t=" + ts + ",v1=" + signStripe("whsec_test", ts, body)
	res, err := svc.HandleWebhook("stripe", map[string]string{"Stripe-Signature": sig}, body)
	if err != nil {
		t.Fatalf("valid webhook: %v", err)
	}
	if res["status"] != "paid" {
		t.Fatalf("webhook 应置 paid: %+v", res)
	}
	paid, _ := svc.Order(o.ID)
	if paid.ProviderRef != "pi_123" || paid.PaidAt == "" {
		t.Fatalf("订单未记录 provider_ref/paid_at: %+v", paid)
	}
	// 重复 webhook 幂等
	res2, err := svc.HandleWebhook("stripe", map[string]string{"Stripe-Signature": sig}, body)
	if err != nil || res2["idempotent"] != true {
		t.Fatalf("重复 webhook 应幂等: %v %+v", err, res2)
	}
}

func TestProviderNotConfigured(t *testing.T) {
	svc, st := testSvc(t)
	ensureAccount(t, st, "acc1")
	_, _, err := svc.CreateOrder("acc1", "student_season", "", "a-1", "apple_iap")
	if err == nil {
		t.Fatal("apple_iap 未接入必须报错")
	} else if code, _, _ := AsErr(err); code != CodeNotConfigured {
		t.Fatalf("错误码应为 PROVIDER_NOT_CONFIGURED: %v", err)
	}
	// stripe 无密钥 → 下单失败但订单留 created（可后续 webhook 完成）
	o, _, err := svc.CreateOrder("acc1", "student_season", "", "a-2", "stripe")
	if err == nil {
		t.Fatal("stripe 无密钥应报 NOT_CONFIGURED")
	}
	if o == nil || o.Status != "created" {
		t.Fatalf("订单应保留为 created: %+v", o)
	}
}

func isNotConfigured(err error) bool {
	code, _, ok := AsErr(err)
	return ok && code == CodeNotConfigured
}
