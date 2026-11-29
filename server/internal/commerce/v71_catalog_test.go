package commerce

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/store"
)

func catalogSetup(t *testing.T) (*Service, func() int) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "v71catalog.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	configcatalog.Seed(st.DB)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES
		('acc_pack','pack@test.local',?,?),('acc_invite','invite@test.local',?,?)`, now, now, now, now); err != nil {
		t.Fatal(err)
	}
	svc := &Service{DB: st.DB, PaymentMock: func() bool { return true },
		lastBuy: map[string]buyRecord{}, buyTimes: map[string][]time.Time{}}
	count := func() int {
		var n int
		_ = st.DB.QueryRow(`SELECT COUNT(*) FROM purchases`).Scan(&n)
		return n
	}
	return svc, count
}

// one_off：review_single → review_pack +1（可连续买）；interview_pack → interview_full 次数 +5；不写订阅。
func TestPurchaseOneOffGrantsCreditsNotSubscription(t *testing.T) {
	svc, purchases := catalogSetup(t)
	ent := entitlements.New(svc.DB)

	if rem := ent.ReviewPackRemaining("acc_pack"); rem != 0 {
		t.Fatalf("初始 review_pack = %d", rem)
	}
	res, err := svc.PurchaseMockV71("acc_pack", "review_single")
	if err != nil {
		t.Fatal(err)
	}
	if res.Kind != "one_off" || res.Granted["review"] != 1 || res.SubscriptionID != "" || res.CreditID == "" {
		t.Fatalf("review_single 回执 = %+v", res)
	}
	if rem := ent.ReviewPackRemaining("acc_pack"); rem != 1 {
		t.Fatalf("买 review_single 后 review_pack = %d，期望 1", rem)
	}
	// 单次包不参与 60s 去重：可连续买第二份（限流内）。
	if _, err := svc.PurchaseMockV71("acc_pack", "review_single"); err != nil {
		t.Fatalf("第二次购买 review_single 应成功: %v", err)
	}
	if rem := ent.ReviewPackRemaining("acc_pack"); rem != 2 {
		t.Fatalf("买两次后 review_pack = %d，期望 2", rem)
	}
	// interview_pack：+5 场，不写订阅。
	ires, err := svc.PurchaseMockV71("acc_pack", "interview_pack")
	if err != nil {
		t.Fatal(err)
	}
	if ires.Kind != "one_off" || ires.Granted["interview_full"] != 5 {
		t.Fatalf("interview_pack 回执 = %+v", ires)
	}
	if got := ent.PackCredit("acc_pack", "interview_pack"); got != 5 {
		t.Fatalf("interview_full 次数 = %d，期望 5", got)
	}
	var subs int
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM subscriptions WHERE account_id='acc_pack'`).Scan(&subs)
	if subs != 0 {
		t.Fatalf("one_off 不应写 subscriptions，实际 %d", subs)
	}
	if purchases() != 3 {
		t.Fatalf("purchases = %d，期望 3", purchases())
	}
	// 订阅不收 review_pack / interview 钱包。
	if _, err := svc.PurchaseMockV71("acc_pack", "std_monthly"); err != nil {
		t.Fatal(err)
	}
	if rem := ent.ReviewPackRemaining("acc_pack"); rem != 2 {
		t.Fatalf("订阅不应改动 review_pack，实际 %d", rem)
	}
}

// 邀请制 SKU 不售卖；归档 SKU 不出现在付费墙且不可购买。
func TestInviteNotSellableAndArchivedNotSold(t *testing.T) {
	svc, _ := catalogSetup(t)
	if _, err := svc.PurchaseMockV71("acc_invite", configcatalog.InviteSKUID); err == nil {
		t.Fatal("邀请制 SKU 不应可购买")
	} else if code, _, ok := AsErr(err); !ok || code != "SKU_NOT_SELLABLE" {
		t.Fatalf("邀请制购买错误 = %v，期望 SKU_NOT_SELLABLE", err)
	}
	// 归档 review_single。
	items := configcatalog.LoadCatalogSKUs(svc.DB)
	for i := range items {
		if items[i].ID == "review_single" {
			items[i].Active = false
		}
	}
	raw, _ := json.Marshal(items)
	val, _ := json.Marshal(string(raw))
	if _, err := svc.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(val), time.Now().UTC().Format(time.RFC3339), configcatalog.SKUsKey); err != nil {
		t.Fatal(err)
	}
	skus := svc.V71SKUs()
	for _, s := range skus {
		if s.ID == "review_single" {
			t.Fatal("归档 SKU 不应出现在 V71SKUs（付费墙）")
		}
	}
	if _, err := svc.PurchaseMockV71("acc_pack", "review_single"); err == nil {
		t.Fatal("归档 SKU 不应可购买")
	} else if code, _, ok := AsErr(err); !ok || code != "SKU_UNKNOWN" {
		t.Fatalf("归档购买错误 = %v，期望 SKU_UNKNOWN", err)
	}
}

// Includes 完全由 grants 生成（不手写次数）：改目录 grants 文案立即变。
func TestIncludesGeneratedFromGrants(t *testing.T) {
	svc, _ := catalogSetup(t)
	items := configcatalog.LoadCatalogSKUs(svc.DB)
	for i := range items {
		if items[i].ID == "review_single" {
			items[i].Grants = map[string]int{"review": 7}
		}
	}
	raw, _ := json.Marshal(items)
	val, _ := json.Marshal(string(raw))
	if _, err := svc.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(val), time.Now().UTC().Format(time.RFC3339), configcatalog.SKUsKey); err != nil {
		t.Fatal(err)
	}
	sku, ok := svc.V71SKU("review_single")
	if !ok {
		t.Fatal("缺 review_single")
	}
	if !strings.Contains(sku.Includes, "完整评审 7 次") {
		t.Fatalf("Includes 未按 grants 生成：%s", sku.Includes)
	}
	if sku.IncludesSource != "config_items:catalog.skus.grants" {
		t.Fatalf("includes_source = %s", sku.IncludesSource)
	}
}

// r26：默认目录的面试额度文案（interview_full/interview_quick），不再出现旧 interview 键。
func TestDefaultCatalogInterviewIncludesR26(t *testing.T) {
	svc, _ := catalogSetup(t)
	byID := map[string]V71SKU{}
	for _, sku := range svc.V71SKUs() {
		byID[sku.ID] = sku
	}
	std := byID["std_monthly"]
	if !strings.Contains(std.Includes, "完整面试 1 场") || !strings.Contains(std.Includes, "快面 1 场") {
		t.Fatalf("std Includes 缺面试额度：%s", std.Includes)
	}
	brag := byID["brag_monthly"]
	if !strings.Contains(brag.Includes, "不含完整面试") || !strings.Contains(brag.Includes, "快面 1 场") {
		t.Fatalf("brag Includes 缺面试额度：%s", brag.Includes)
	}
	pack := byID["interview_pack"]
	if !strings.Contains(pack.Includes, "完整面试 5 场") {
		t.Fatalf("interview_pack Includes = %s", pack.Includes)
	}
	invite := byID["gray_invite"]
	if !strings.Contains(invite.Includes, "完整面试 1 场") || !strings.Contains(invite.Includes, "快面 1 场") {
		t.Fatalf("gray_invite Includes 缺面试额度：%s", invite.Includes)
	}
	for _, sku := range []V71SKU{std, brag, pack, invite} {
		if _, legacy := sku.Grants["interview"]; legacy {
			t.Fatalf("%s 仍下发旧 interview 键：%v", sku.ID, sku.Grants)
		}
	}
}
