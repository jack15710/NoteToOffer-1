package httpapi

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/account"
)

func newCreemTestServer(t *testing.T) *Server {
	t.Helper()
	s, db := testServer(t)
	s.Accounts = account.New(db)
	s.routesBilling()
	return s
}

func creemSign(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func TestCreemWebhookSignatureAndIdempotency(t *testing.T) {
	s := newCreemTestServer(t)
	t.Setenv("CREEM_WEBHOOK_SECRET", "whsec_test")
	acc, _, err := s.Accounts.LoginDevice("creem-owner", "ios")
	if err != nil {
		t.Fatal(err)
	}

	payload := map[string]any{
		"id": "evt_creem_test_1", "eventType": "checkout.completed", "created_at": time.Now().UnixMilli(),
		"object": map[string]any{
			"id": "ch_creem_test_1", "object": "checkout", "request_id": acc.ID, "status": "completed",
			"customer": map[string]any{"id": "cust_test", "object": "customer", "email": acc.Email},
			"order": map[string]any{"id": "ord_creem_test_1", "object": "order", "product": "prod_test",
				"amount": 1000, "currency": "USD", "status": "paid", "type": "recurring"},
			"subscription": map[string]any{"id": "sub_creem_test_1", "object": "subscription", "status": "active",
				"current_period_end_date": "2030-01-01T00:00:00.000Z"},
			"metadata": map[string]string{"account_id": acc.ID},
		},
	}
	body, _ := json.Marshal(payload)
	secret := "whsec_test"
	sig := creemSign(body, secret)

	post := func(signature string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/webhook/creem", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("creem-signature", signature)
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec
	}

	rec := post(sig)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid webhook=%d %s", rec.Code, rec.Body.String())
	}
	tier, err := s.Entitlements.Tier(acc.ID)
	if err != nil || tier != "standard" {
		t.Fatalf("开通后 tier=%s err=%v（期望 standard）", tier, err)
	}
	var status, end, subID string
	if err := s.Store.DB.QueryRow(`SELECT status,current_period_end,provider_subscription_id FROM billing_subscriptions WHERE account_id=?`, acc.ID).
		Scan(&status, &end, &subID); err != nil {
		t.Fatalf("billing_subscriptions: %v", err)
	}
	if status != "active" || !strings.HasPrefix(end, "2030-01-01") || subID != "sub_creem_test_1" {
		t.Fatalf("subscription=%s end=%s sub=%s", status, end, subID)
	}
	// r133：旧 tier 字段必须从 free 变为 pro（v71_tier 仍是 standard）。
	view, verr := s.Commerce.View(acc.ID)
	if verr != nil {
		t.Fatal(verr)
	}
	if view.Tier != "pro" || view.V71Tier != "standard" {
		t.Fatalf("legacy tier=%q v71_tier=%q，期望 pro/standard", view.Tier, view.V71Tier)
	}
	var orders, events, ents int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM billing_orders WHERE account_id=?`, acc.ID).Scan(&orders)
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM billing_events WHERE id='evt_creem_test_1'`).Scan(&events)
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id=? AND source='creem'`, acc.ID).Scan(&ents)
	if orders != 1 || events != 1 || ents != 1 {
		t.Fatalf("orders=%d events=%d entitlements=%d", orders, events, ents)
	}

	// 同 event id 重复投递：只处理一次。
	rec = post(sig)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"duplicate"`) {
		t.Fatalf("duplicate webhook=%d %s", rec.Code, rec.Body.String())
	}
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM billing_events WHERE id='evt_creem_test_1'`).Scan(&events)
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id=? AND source='creem'`, acc.ID).Scan(&ents)
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM billing_orders WHERE account_id=?`, acc.ID).Scan(&orders)
	if events != 1 || ents != 1 || orders != 1 {
		t.Fatalf("重复投递后 events=%d ents=%d orders=%d（应各 1）", events, ents, orders)
	}

	// 错误签名：401，且不写事件/订阅。
	other, _, err := s.Accounts.LoginDevice("creem-other", "ios")
	if err != nil {
		t.Fatal(err)
	}
	bad := bytes.Replace(body, []byte(acc.ID), []byte(other.ID), -1)
	bad = bytes.Replace(bad, []byte("evt_creem_test_1"), []byte("evt_creem_bad"), -1)
	req := httptest.NewRequest(http.MethodPost, "/api/webhook/creem", bytes.NewReader(bad))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("creem-signature", "deadbeef")
	rec = httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad signature=%d %s", rec.Code, rec.Body.String())
	}
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM billing_events WHERE id='evt_creem_bad'`).Scan(&events)
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id=? AND source='creem'`, other.ID).Scan(&ents)
	if events != 0 || ents != 0 {
		t.Fatalf("错误签名不应写数据：events=%d ents=%d", events, ents)
	}

	// subscription.canceled → 标记 canceled 并撤销 standard（导出闸回到 402）。
	cancelPayload := map[string]any{
		"id": "evt_creem_cancel", "eventType": "subscription.canceled", "created_at": time.Now().UnixMilli(),
		"object": map[string]any{
			"id": "sub_creem_test_1", "object": "subscription", "status": "canceled",
			"customer":                map[string]any{"id": "cust_test", "object": "customer", "email": acc.Email},
			"current_period_end_date": "2030-01-01T00:00:00.000Z",
		},
	}
	cancelBody, _ := json.Marshal(cancelPayload)
	req = httptest.NewRequest(http.MethodPost, "/api/webhook/creem", bytes.NewReader(cancelBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("creem-signature", creemSign(cancelBody, secret))
	rec = httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel webhook=%d %s", rec.Code, rec.Body.String())
	}
	if tier, _ = s.Entitlements.Tier(acc.ID); tier != "free" {
		t.Fatalf("cancel 后 tier=%s（期望 free）", tier)
	}
	_ = s.Store.DB.QueryRow(`SELECT status FROM billing_subscriptions WHERE account_id=?`, acc.ID).Scan(&status)
	if status != "canceled" {
		t.Fatalf("cancel 后 subscription status=%s", status)
	}
}

func TestCreemCheckoutNotConfigured(t *testing.T) {
	s := newCreemTestServer(t)
	t.Setenv("CREEM_API_KEY", "")
	t.Setenv("CREEM_PRODUCT_ID", "")
	_, pair, err := s.Accounts.LoginDevice("creem-checkout-unconfigured", "ios")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/billing/creem/checkout",
		strings.NewReader(`{"plan":"standard_monthly"}`))
	req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "BILLING_NOT_CONFIGURED") {
		t.Fatalf("未配置 checkout=%d %s", rec.Code, rec.Body.String())
	}
}

func TestCreemCheckoutCreatesSession(t *testing.T) {
	var captured map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/checkouts" || r.Header.Get("x-api-key") != "test-key" {
			t.Errorf("upstream path/key=%s/%s", r.URL.Path, r.Header.Get("x-api-key"))
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &captured)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"ch_test","checkout_url":"https://checkout.creem.io/ch_test"}`))
	}))
	defer upstream.Close()
	t.Setenv("CREEM_API_KEY", "test-key")
	t.Setenv("CREEM_PRODUCT_ID", "prod_test")
	t.Setenv("CREEM_API_BASE", upstream.URL)

	s := newCreemTestServer(t)
	acc, pair, err := s.Accounts.LoginDevice("creem-checkout", "ios")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/billing/creem/checkout", strings.NewReader(`{"plan":"standard_monthly"}`))
	req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "checkout.creem.io/ch_test") {
		t.Fatalf("checkout=%d %s", rec.Code, rec.Body.String())
	}
	if captured["product_id"] != "prod_test" || captured["request_id"] != acc.ID {
		t.Fatalf("upstream body=%v", captured)
	}
	if captured["success_url"] == "" || captured["cancel_url"] == "" {
		t.Fatalf("缺少 success_url/cancel_url: %v", captured)
	}
	meta, _ := captured["metadata"].(map[string]any)
	if meta["account_id"] != acc.ID {
		t.Fatalf("metadata=%v", meta)
	}
}
