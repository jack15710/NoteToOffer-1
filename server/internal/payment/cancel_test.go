package payment

import (
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

func cancelSvc(t *testing.T) (*Service, *store.Store) {
	st, err := store.Open(filepath.Join(t.TempDir(), "cancel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cat := map[string]SKU{"student_season": {ID: "student_season", Name: "季卡", PriceNum: 14.99, Kind: "subscription", Period: "quarterly", Market: "US"}}
	svc := New(st.DB, func() map[string]SKU { return cat })
	if _, err := st.DB.Exec(`INSERT INTO accounts (id,email,pass_hash,display_name,created_at,updated_at)
		VALUES('acc_can','c@x.edu','','c','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	return svc, st
}

func TestCancelPauseThenCancel(t *testing.T) {
	svc, st := cancelSvc(t)
	if _, _, err := svc.CreateOrder("acc_can", "student_season", "", "idem-1", "mock"); err != nil {
		t.Fatalf("order: %v", err)
	}
	var endBefore string
	if err := st.DB.QueryRow(`SELECT period_end FROM subscriptions WHERE account_id='acc_can'`).Scan(&endBefore); err != nil {
		t.Fatalf("订阅未创建: %v", err)
	}
	// 非法原因
	if _, err := svc.Cancel("acc_can", CancelRequest{Reason: "because"}); err == nil {
		t.Fatal("非法原因应拒绝")
	}
	// 接受暂停 7 天
	res, err := svc.Cancel("acc_can", CancelRequest{Reason: "not_using", AcceptOffer: true})
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if res.Status != "paused" || res.Offer != "pause7" || res.DaysLeft < 7 {
		t.Fatalf("挽留结果错误: %+v", res)
	}
	var endAfter string
	if err := st.DB.QueryRow(`SELECT period_end FROM subscriptions WHERE account_id='acc_can'`).Scan(&endAfter); err != nil {
		t.Fatal(err)
	}
	b, _ := time.Parse(time.RFC3339, endBefore)
	a, _ := time.Parse(time.RFC3339, endAfter)
	if a.Sub(b) < 7*24*time.Hour-2*time.Hour {
		t.Fatalf("暂停未延长 7 天: %s -> %s", endBefore, endAfter)
	}
	// 再退（拒绝挽留）→ 到期不续
	res2, err := svc.Cancel("acc_can", CancelRequest{Reason: "too_expensive"})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Status != "canceled" {
		t.Fatalf("应设为到期不续: %+v", res2)
	}
	var autoRenew int
	var cancelAt string
	if err := st.DB.QueryRow(`SELECT auto_renew,COALESCE(cancel_at,'') FROM subscriptions WHERE account_id='acc_can'`).
		Scan(&autoRenew, &cancelAt); err != nil {
		t.Fatal(err)
	}
	if autoRenew != 0 || cancelAt == "" {
		t.Fatalf("订阅状态未更新: autoRenew=%d cancelAt=%s", autoRenew, cancelAt)
	}
	var rows int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM subscription_cancellations WHERE account_id='acc_can'`).Scan(&rows)
	if rows != 2 {
		t.Fatalf("流失记录应 2 条: %d", rows)
	}
}
