package bragcoach

import (
	"context"
	"testing"
)

func TestCardReadsLatestVersionWithoutLegacyWrite(t *testing.T) {
	svc, db, _ := setup(t)
	addBrag(t, db, "acc1", "we_1", "我在支付团队做了一个结算服务，把对账失败率从 2% 降到 0.5%")
	if _, _, err := svc.Ask(context.Background(), "acc1", "we_1", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	card, err := svc.LegacyCard("acc1", "we_1")
	if err != nil || card == nil {
		t.Fatalf("card err=%v", err)
	}
	if card["version"].(int) != 1 || card["attention"] == "" || len(card["evidence_items"].([]string)) == 0 {
		t.Fatalf("card=%v", card)
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(1) FROM notes_coach_cards`).Scan(&n)
	if n != 0 {
		t.Fatalf("不应再写旧卡片表，rows=%d", n)
	}
	// 再问一版，卡片版本跟随最新版。
	if _, _, err := svc.Ask(context.Background(), "acc1", "we_1", "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	card, _ = svc.LegacyCard("acc1", "we_1")
	if card["version"].(int) != 2 {
		t.Fatalf("card version=%v，期望 2", card["version"])
	}
}
