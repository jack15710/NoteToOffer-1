package applepay

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/payment"
	"pivotpath/server/internal/store"
)

/* ---------- 测试证书链（模拟 Apple 根 → 中间 → 叶子） ---------- */

type testChain struct {
	rootPEM []byte
	leaf    *x509.Certificate
	leafKey *ecdsa.PrivateKey
	inter   *x509.Certificate
	root    *x509.Certificate
}

func mkCert(t *testing.T, tmpl, parent *x509.Certificate, pub any, parentKey *ecdsa.PrivateKey) (*x509.Certificate, []byte) {
	t.Helper()
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, pub, parentKey)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse cert: %v", err)
	}
	return cert, der
}

func newChain(t *testing.T) *testChain {
	t.Helper()
	now := time.Now()
	rootKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	rootTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test Apple Root CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	root, rootDER := mkCert(t, rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	rootPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: rootDER})

	interKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	interTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "Test Apple Intermediate CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	inter, _ := mkCert(t, interTmpl, root, &interKey.PublicKey, rootKey)

	leafKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(3), Subject: pkix.Name{CommonName: "Test Apple Leaf"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature,
	}
	leaf, _ := mkCert(t, leafTmpl, inter, &leafKey.PublicKey, interKey)

	return &testChain{rootPEM: rootPEM, leaf: leaf, leafKey: leafKey, inter: inter, root: root}
}

func (c *testChain) signJWS(t *testing.T, payload map[string]any) string {
	t.Helper()
	x5c := []string{
		base64.StdEncoding.EncodeToString(c.leaf.Raw),
		base64.StdEncoding.EncodeToString(c.inter.Raw),
		base64.StdEncoding.EncodeToString(c.root.Raw),
	}
	header := map[string]any{"alg": "ES256", "x5c": x5c}
	hb, _ := json.Marshal(header)
	pb, _ := json.Marshal(payload)
	hb64 := base64.RawURLEncoding.EncodeToString(hb)
	pb64 := base64.RawURLEncoding.EncodeToString(pb)
	digest := sha256.Sum256([]byte(hb64 + "." + pb64))
	r, s, err := ecdsa.Sign(rand.Reader, c.leafKey, digest[:])
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return hb64 + "." + pb64 + "." + base64.RawURLEncoding.EncodeToString(sig)
}

/* ---------- 服务与数据库 ---------- */

func testSvc(t *testing.T, cfg Config) (*Service, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "apple.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	cat := map[string]payment.SKU{
		"student_season":         {ID: "student_season", Name: "学生投递季", PriceNum: 14.99, Kind: "subscription", Period: "quarterly", Market: "US"},
		"student_annual":         {ID: "student_annual", Name: "学生年卡", PriceNum: 29.99, Kind: "subscription", Period: "yearly", Market: "US"},
		"student_interview_pack": {ID: "student_interview_pack", Name: "面试包", PriceNum: 9.99, Kind: "one_off", Market: "US"},
	}
	pay := payment.New(st.DB, func() map[string]payment.SKU { return cat })
	svc := New(cfg, pay, st.DB)
	svc.Now = func() time.Time { return time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC) }
	return svc, st
}

func ensureAccount(t *testing.T, st *store.Store, id string) {
	t.Helper()
	if _, err := st.DB.Exec(`INSERT OR IGNORE INTO accounts (id,email,pass_hash,display_name,created_at,updated_at)
		VALUES(?,?, '', 'test', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, id, id+"@test.local"); err != nil {
		t.Fatalf("account: %v", err)
	}
}

func txnPayload(product, txID, origID string, expires time.Time) map[string]any {
	return map[string]any{
		"transactionId":         txID,
		"originalTransactionId": origID,
		"productId":             product,
		"bundleId":              "com.notetooffer.app",
		"environment":           "Sandbox",
		"purchaseDate":          time.Now().UnixMilli(),
		"expiresDate":           expires.UnixMilli(),
		"price":                 14990,
		"currency":              "USD",
	}
}

/* ---------- 测试 ---------- */

func TestVerifyStrictChain(t *testing.T) {
	ch := newChain(t)
	svc, st := testSvc(t, Config{BundleID: "com.notetooffer.app", RootPEM: ch.rootPEM})
	ensureAccount(t, st, "acc1")
	token := ch.signJWS(t, txnPayload("com.notetooffer.app.student.season", "tx_1", "tx_1", time.Now().Add(90*24*time.Hour)))
	tx, err := svc.VerifyTransaction(token)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if !tx.Verified || tx.SKU != "student_season" {
		t.Fatalf("严格模式应 verified=true 且映射 SKU: %+v", tx)
	}
	// 篡改 payload → 签名失败
	parts := splitJWS(token)
	bad := parts[0] + "." + base64.RawURLEncoding.EncodeToString([]byte(`{"transactionId":"x"}`)) + "." + parts[2]
	if _, err := svc.VerifyTransaction(bad); err == nil {
		t.Fatal("篡改 payload 应验签失败")
	} else if code, _, _ := AsErr(err); code != CodeSignature {
		t.Fatalf("错误码应为 SIGNATURE_INVALID: %v", err)
	}
}

func TestVerifyWrongRootRejected(t *testing.T) {
	ch := newChain(t)
	other := newChain(t)
	svc, _ := testSvc(t, Config{BundleID: "com.notetooffer.app", RootPEM: other.rootPEM})
	token := ch.signJWS(t, txnPayload("com.notetooffer.app.student.season", "tx_1", "tx_1", time.Now()))
	if _, err := svc.VerifyTransaction(token); err == nil {
		t.Fatal("非信任根证书应拒绝")
	} else if code, _, _ := AsErr(err); code != CodeSignature {
		t.Fatalf("错误码应为 SIGNATURE_INVALID: %v", err)
	}
}

func TestVerifyDevModeUnverified(t *testing.T) {
	ch := newChain(t)
	svc, _ := testSvc(t, Config{BundleID: "com.notetooffer.app", AllowUnverified: true})
	token := ch.signJWS(t, txnPayload("com.notetooffer.app.student.annual", "tx_2", "tx_2", time.Now()))
	tx, err := svc.VerifyTransaction(token)
	if err != nil {
		t.Fatalf("开发模式应放行自洽校验: %v", err)
	}
	if tx.Verified {
		t.Fatal("开发模式必须标记 verified=false")
	}
	if svc.TrustMode() != "unverified-dev" {
		t.Fatalf("信任模式错误: %s", svc.TrustMode())
	}
}

func TestVerifyClaimsRejected(t *testing.T) {
	ch := newChain(t)
	svc, _ := testSvc(t, Config{BundleID: "com.notetooffer.app", RootPEM: ch.rootPEM})
	// bundle 不匹配
	if _, err := svc.VerifyTransaction(ch.signJWS(t, map[string]any{
		"transactionId": "tx", "productId": "com.notetooffer.app.student.season",
		"bundleId": "com.evil.app", "environment": "Sandbox",
	})); err == nil {
		t.Fatal("bundleId 不匹配应拒绝")
	}
	// 未映射商品
	if _, err := svc.VerifyTransaction(ch.signJWS(t, txnPayload("com.notetooffer.app.unknown", "tx_3", "tx_3", time.Now()))); err == nil {
		t.Fatal("未知 productId 应拒绝")
	} else if code, _, _ := AsErr(err); code != CodeUnknownSKU {
		t.Fatalf("错误码应为 SKU_UNKNOWN: %v", err)
	}
}

func TestApplyTransactionIdempotent(t *testing.T) {
	ch := newChain(t)
	svc, st := testSvc(t, Config{BundleID: "com.notetooffer.app", RootPEM: ch.rootPEM})
	ensureAccount(t, st, "acc1")
	token := ch.signJWS(t, txnPayload("com.notetooffer.app.student.season", "tx_10", "orig_10", time.Now().Add(90*24*time.Hour)))
	tx, err := svc.VerifyTransaction(token)
	if err != nil {
		t.Fatal(err)
	}
	o1, err := svc.ApplyTransaction("acc1", tx)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	o2, err := svc.ApplyTransaction("acc1", tx)
	if err != nil {
		t.Fatal(err)
	}
	if o1.ID != o2.ID {
		t.Fatalf("同一交易应幂等: %s vs %s", o1.ID, o2.ID)
	}
	var orders, ents, subs int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM payment_orders WHERE provider='apple_iap'`).Scan(&orders)
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM entitlements WHERE account_id='acc1' AND sku='student_season'`).Scan(&ents)
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM apple_subscriptions WHERE original_transaction_id='orig_10'`).Scan(&subs)
	if orders != 1 || ents != 1 || subs != 1 {
		t.Fatalf("幂等失败: orders=%d ents=%d subs=%d", orders, ents, subs)
	}
	// 订单金额：14990 千分之一 → 1499 分
	var amount int64
	_ = st.DB.QueryRow(`SELECT amount_cents FROM payment_orders WHERE id=?`, o1.ID).Scan(&amount)
	if amount != 1499 {
		t.Fatalf("金额换算错误: %d", amount)
	}
}

func TestNotificationsRenewExpireRefund(t *testing.T) {
	ch := newChain(t)
	svc, st := testSvc(t, Config{BundleID: "com.notetooffer.app", RootPEM: ch.rootPEM})
	ensureAccount(t, st, "acc1")
	// 首购：客户端 verify 建立映射
	first := ch.signJWS(t, txnPayload("com.notetooffer.app.student.season", "tx_100", "orig_100", time.Now().Add(90*24*time.Hour)))
	tx, _ := svc.VerifyTransaction(first)
	if _, err := svc.ApplyTransaction("acc1", tx); err != nil {
		t.Fatal(err)
	}
	notif := func(typ string, inner string) *Notification {
		payload := map[string]any{
			"notificationType": typ,
			"bundleId":         "com.notetooffer.app",
			"environment":      "Sandbox",
			"data":             map[string]any{"signedTransactionInfo": inner},
		}
		tok := ch.signJWS(t, payload)
		n, err := svc.VerifyNotification(tok)
		if err != nil {
			t.Fatalf("verify notification %s: %v", typ, err)
		}
		return n
	}
	// 续订
	renew := ch.signJWS(t, txnPayload("com.notetooffer.app.student.season", "tx_101", "orig_100", time.Now().Add(180*24*time.Hour)))
	res, err := svc.ApplyNotification(notif("DID_RENEW", renew))
	if err != nil || res["status"] != "granted" {
		t.Fatalf("续订应发放: %v %+v", err, res)
	}
	// 过期：撤权益
	expire := ch.signJWS(t, txnPayload("com.notetooffer.app.student.season", "tx_101", "orig_100", time.Now().Add(-time.Hour)))
	res, err = svc.ApplyNotification(notif("EXPIRED", expire))
	if err != nil || res["status"] != "expired" {
		t.Fatalf("过期应撤权益: %v %+v", err, res)
	}
	var active int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM entitlements WHERE account_id='acc1' AND active=1`).Scan(&active)
	if active != 0 {
		t.Fatalf("过期后不应有生效权益: %d", active)
	}
}

func TestRefundNotificationRevokes(t *testing.T) {
	ch := newChain(t)
	svc, st := testSvc(t, Config{BundleID: "com.notetooffer.app", RootPEM: ch.rootPEM})
	ensureAccount(t, st, "acc1")
	first := ch.signJWS(t, txnPayload("com.notetooffer.app.student.interviewpack", "tx_200", "orig_200", time.Time{}))
	tx, _ := svc.VerifyTransaction(first)
	if _, err := svc.ApplyTransaction("acc1", tx); err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{
		"notificationType": "REFUND",
		"bundleId":         "com.notetooffer.app",
		"data":             map[string]any{"signedTransactionInfo": first},
	}
	res, err := svc.ApplyNotification(func() *Notification {
		n, e := svc.VerifyNotification(ch.signJWS(t, payload))
		if e != nil {
			t.Fatal(e)
		}
		return n
	}())
	if err != nil || res["status"] != "refunded" {
		t.Fatalf("退款通知应退款+撤权益: %v %+v", err, res)
	}
	var orders int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM payment_orders WHERE status='refunded'`).Scan(&orders)
	if orders != 1 {
		t.Fatalf("订单应标记 refunded: %d", orders)
	}
	var active int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM entitlements WHERE account_id='acc1' AND active=1`).Scan(&active)
	if active != 0 {
		t.Fatal("退款后权益应撤销")
	}
}

func splitJWS(tok string) []string {
	out := make([]string, 0, 3)
	start := 0
	for i := 0; i < len(tok); i++ {
		if tok[i] == '.' {
			out = append(out, tok[start:i])
			start = i + 1
		}
	}
	out = append(out, tok[start:])
	return out
}
