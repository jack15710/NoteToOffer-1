package applepay

import (
	"testing"
	"time"
)

// r71 IAP：配置闸 / 同一 transaction 只发一次 / 过期与撤销拒绝。

func TestIAPConfigured(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want bool
	}{
		{"empty", Config{}, false},
		{"bundle only", Config{BundleID: "com.notetooffer.app"}, false},
		{"dev unverified", Config{BundleID: "com.notetooffer.app", AllowUnverified: true}, true},
		{"prod root only", Config{BundleID: "com.notetooffer.app", RootPEM: []byte("x")}, false},
		{"prod all", Config{BundleID: "com.notetooffer.app", RootPEM: []byte("x"), IssuerID: "iss", KeyID: "kid", PrivateKey: "pk"}, true},
	}
	for _, c := range cases {
		s := New(c.cfg, nil, nil)
		if got := s.Configured(); got != c.want {
			t.Fatalf("%s Configured()=%v，期望 %v", c.name, got, c.want)
		}
	}
}

func TestApplyTransactionOnceIdempotentAndLedger(t *testing.T) {
	chain := newChain(t)
	svc, st := testSvc(t, Config{BundleID: "com.notetooffer.app", RootPEM: chain.rootPEM, Products: DefaultProducts})
	ensureAccount(t, st, "acc_iap")
	token := chain.signJWS(t, txnPayload("com.notetooffer.app.student.interviewpack", "tx_once_1", "orig_once_1",
		svc.Now().Add(30*24*time.Hour)))
	tx, err := svc.VerifyTransaction(token)
	if err != nil {
		t.Fatalf("VerifyTransaction: %v", err)
	}
	o, dup, err := svc.ApplyTransactionOnce("acc_iap", tx)
	if err != nil || dup || o == nil {
		t.Fatalf("首次发放 order=%v dup=%v err=%v", o, dup, err)
	}
	var n int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM iap_transactions WHERE transaction_id='tx_once_1'`).Scan(&n)
	if n != 1 {
		t.Fatalf("iap_transactions 应有 1 行，实际 %d", n)
	}
	// 同一 transaction 再上报：不得重复发权益。
	o2, dup2, err := svc.ApplyTransactionOnce("acc_iap", tx)
	if err != nil || !dup2 || o2 != nil {
		t.Fatalf("重复交易应 duplicate=true 且不再发放: order=%v dup=%v err=%v", o2, dup2, err)
	}
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM iap_transactions WHERE transaction_id='tx_once_1'`).Scan(&n)
	if n != 1 {
		t.Fatalf("重复后 iap_transactions 仍应 1 行，实际 %d", n)
	}
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM apple_subscriptions WHERE original_transaction_id='orig_once_1'`).Scan(&n)
	if n != 1 {
		t.Fatalf("订阅映射应 1 行，实际 %d", n)
	}
}

func TestValidateForGrantExpiredAndRevoked(t *testing.T) {
	svc := New(Config{BundleID: "com.notetooffer.app"}, nil, nil)
	svc.Now = func() time.Time { return time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC) }
	past := &Transaction{ExpiresDate: svc.Now().Add(-time.Minute).UnixMilli()}
	if err := svc.ValidateForGrant(past); err == nil {
		t.Fatal("过期交易应被拒绝")
	}
	if err := svc.ValidateForGrant(&Transaction{ExpiresDate: svc.Now().Add(time.Hour).UnixMilli()}); err != nil {
		t.Fatalf("未过期交易不应被拒: %v", err)
	}
	if err := svc.ValidateForGrant(&Transaction{Revoked: true}); err == nil {
		t.Fatal("撤销交易应被拒绝")
	}
}
