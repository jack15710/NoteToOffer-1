package httpapi

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/applepay"
	"pivotpath/server/internal/config"
	"pivotpath/server/internal/payment"
	"pivotpath/server/internal/store"
)

// r71 IAP：/api/iap/verify 未配置闸 / 幂等 / 过期 / notify 验签失败 / products 映射。

func newIAPHTTPServer(t *testing.T, cfg applepay.Config) (*Server, *store.Store, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "iap_http.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfgMgr, err := config.New(filepath.Join("..", "..", "config"))
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	pay := payment.New(st.DB, func() map[string]payment.SKU {
		return map[string]payment.SKU{
			"student_interview_pack": {ID: "student_interview_pack", Name: "面试包", PriceNum: 9.99, Kind: "one_off", Market: "US"},
			"interview_pack":         {ID: "interview_pack", Name: "面试包 · 5 场", PriceNum: 9.99, Kind: "one_off", Market: "US"},
			"std_monthly":            {ID: "std_monthly", Name: "标准月付", PriceNum: 9.99, Kind: "subscription", Period: "monthly", Market: "US"},
		}
	})
	apple := applepay.New(cfg, pay, st.DB)
	apple.VerifyFn = func(token string) (*applepay.Transaction, error) {
		switch token {
		case "good":
			return &applepay.Transaction{
				TransactionID: "tx_http_1", OriginalTransactionID: "orig_http_1",
				ProductID: "com.notetooffer.app.student.interviewpack", BundleID: cfg.BundleID,
				Environment: "Sandbox", SKU: "student_interview_pack", Verified: true,
				ExpiresDate: time.Now().Add(24 * time.Hour).UnixMilli(),
			}, nil
		case "expired":
			return &applepay.Transaction{
				TransactionID: "tx_http_exp", OriginalTransactionID: "orig_http_exp",
				ProductID: "com.notetooffer.app.student.interviewpack", BundleID: cfg.BundleID,
				Environment: "Sandbox", SKU: "student_interview_pack", Verified: true,
				ExpiresDate: time.Now().Add(-time.Hour).UnixMilli(),
			}, nil
		default:
			return nil, applepay.Err(applepay.CodeSignature, "JWS 签名校验失败")
		}
	}
	s := &Server{Cfg: cfgMgr, Store: st, Accounts: account.New(st.DB), Payment: pay, Apple: apple, mux: http.NewServeMux()}
	s.routesIAP()
	_, pair, err := s.Accounts.LoginDevice("iap-http-device", "ios")
	if err != nil {
		t.Fatal(err)
	}
	return s, st, pair.AccessToken
}

func iapDo(t *testing.T, s *Server, method, path, token string, body any) (int, authEnvelope) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = "203.0.113.10:1234"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, req)
	var env authEnvelope
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	return w.Code, env
}

func TestIAPVerifyUnconfigured(t *testing.T) {
	s, _, access := newIAPHTTPServer(t, applepay.Config{}) // 无 bundle/根证书/凭据
	code, env := iapDo(t, s, http.MethodPost, "/api/iap/verify", access, map[string]string{"jws": "good", "product_id": "x"})
	if code != http.StatusNotImplemented || env.ErrorCode != CodeIAPNotConfigured {
		t.Fatalf("未配置应 501 IAP_NOT_CONFIGURED，实际 %d %s", code, env.ErrorCode)
	}
}

func TestIAPVerifyIdempotentExpiryAndProducts(t *testing.T) {
	cfg := applepay.Config{BundleID: "com.notetooffer.app", AllowUnverified: true}
	s, st, access := newIAPHTTPServer(t, cfg)

	// 首次发放。
	code, env := iapDo(t, s, http.MethodPost, "/api/iap/verify", access, map[string]string{
		"jws": "good", "product_id": "com.notetooffer.app.student.interviewpack",
	})
	if code != http.StatusOK || !env.OK {
		t.Fatalf("verify 首次 status=%d env=%+v", code, env)
	}
	d := env.data(t)
	if d["duplicate"] != false || d["sku"] != "student_interview_pack" {
		t.Fatalf("首次 verify 返回=%+v", d)
	}
	// 同一 transaction 重试：200 + duplicate=true，不重复发。
	code, env = iapDo(t, s, http.MethodPost, "/api/iap/verify", access, map[string]string{
		"jws": "good", "product_id": "com.notetooffer.app.student.interviewpack",
	})
	if code != http.StatusOK || env.data(t)["duplicate"] != true {
		t.Fatalf("重复 verify 应 duplicate=true，实际 %d %+v", code, env)
	}
	var n int
	if err := st.DB.QueryRow(`SELECT COUNT(1) FROM iap_transactions WHERE transaction_id='tx_http_1'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("iap_transactions 应 1 行: n=%d err=%v", n, err)
	}
	// product_id 不一致拒绝。
	if code, _ := iapDo(t, s, http.MethodPost, "/api/iap/verify", access, map[string]string{
		"jws": "good", "product_id": "com.notetooffer.app.pack.interview",
	}); code != http.StatusBadRequest {
		t.Fatalf("product_id 不一致应 400，实际 %d", code)
	}
	// 过期交易拒绝。
	if code, env := iapDo(t, s, http.MethodPost, "/api/iap/verify", access, map[string]string{
		"jws": "expired", "product_id": "com.notetooffer.app.student.interviewpack",
	}); code != http.StatusBadRequest || env.ErrorCode != CodeBadRequest {
		t.Fatalf("过期交易应 400，实际 %d %s", code, env.ErrorCode)
	}
	// 非法签名 → 401。
	if code, env := iapDo(t, s, http.MethodPost, "/api/iap/verify", access, map[string]string{
		"jws": "invalid", "product_id": "x",
	}); code != http.StatusUnauthorized || env.ErrorCode != applepay.CodeSignature {
		t.Fatalf("非法签名应 401，实际 %d %s", code, env.ErrorCode)
	}
	// 商品清单：默认关闭展示，但返回映射；包含 interview_pack。
	code, env = iapDo(t, s, http.MethodGet, "/api/iap/products", access, nil)
	if code != http.StatusOK || !env.OK {
		t.Fatalf("products status=%d", code)
	}
	pd := env.data(t)
	if pd["enabled"] != false || pd["configured"] != true {
		t.Fatalf("products enabled/configured=%v/%v", pd["enabled"], pd["configured"])
	}
	found := false
	for _, x := range pd["products"].([]any) {
		m := x.(map[string]any)
		if m["sku"] == "interview_pack" && m["product_id"] == "com.notetooffer.app.pack.interview" {
			found = true
		}
	}
	if !found {
		t.Fatalf("products 缺 interview_pack 映射: %v", pd["products"])
	}
}

func TestIAPNotifyRejectsInvalidSignature(t *testing.T) {
	cfg := applepay.Config{BundleID: "com.notetooffer.app", AllowUnverified: true}
	s, _, _ := newIAPHTTPServer(t, cfg)
	// 结构合法但签名/证书链不合法。
	bad := "eyJhbGciOiJFUzI1NiIsIng1YyI6WyJub3QtYS1jZXJ0Il19.eyJub3RpZmljYXRpb25UeXBlIjoiRElEX1JFTkVXIn0.c2ln"
	code, env := iapDo(t, s, http.MethodPost, "/api/iap/notify", "", map[string]string{"signedPayload": bad})
	if code != http.StatusUnauthorized || env.ErrorCode != applepay.CodeSignature {
		t.Fatalf("notify 验签失败应 401，实际 %d %s", code, env.ErrorCode)
	}
	// 非 JWS 直接拒绝。
	if code, _ := iapDo(t, s, http.MethodPost, "/api/iap/notify", "", map[string]string{"signedPayload": "garbage"}); code != http.StatusUnauthorized {
		t.Fatalf("notify 非 JWS 应 401，实际 %d", code)
	}
}

var _ = sql.ErrNoRows
