package entitlements

import (
	"encoding/json"
	"testing"

	"pivotpath/server/internal/configcatalog"
)

func setSKUModelPolicy(t *testing.T, svc *Service, id string, policy map[string]string) {
	t.Helper()
	items := configcatalog.LoadCatalogSKUs(svc.DB)
	found := false
	for i := range items {
		if items[i].ID == id {
			items[i].ModelPolicy = policy
			found = true
		}
	}
	if !found {
		t.Fatalf("catalog 缺 %s", id)
	}
	raw, _ := json.Marshal(items)
	if _, err := svc.DB.Exec(`UPDATE config_items SET value_json=?, updated_at=datetime('now') WHERE key='catalog.skus'`, string(raw)); err != nil {
		t.Fatal(err)
	}
}

func TestAccountModelPolicyByTier(t *testing.T) {
	svc, db := setup(t)
	grant(t, db, "acc_std", "std_monthly", 30)
	grant(t, db, "acc_brag", "brag_monthly", 30)
	grant(t, db, "acc_gray", "gray_invite_30d", 30)
	addAccount(t, db, "acc_free")

	for _, c := range []struct {
		acc, key, want, sku string
	}{
		{"acc_std", configcatalog.ModelPolicyP1, configcatalog.ModelIDClaudeSonnet, "std_monthly"},
		{"acc_std", configcatalog.ModelPolicyP2, configcatalog.ModelIDClaudeSonnet, "std_monthly"},
		{"acc_std", configcatalog.ModelPolicyKeywordFamiliar, configcatalog.ModelIDDeepSeekChat, "std_monthly"},
		{"acc_brag", configcatalog.ModelPolicyP1, configcatalog.ModelIDDeepSeekChat, "brag_monthly"},
		{"acc_gray", configcatalog.ModelPolicyP1, configcatalog.ModelIDDeepSeekChat, "gray_invite"},
		{"acc_free", configcatalog.ModelPolicyP1, configcatalog.ModelIDDeepSeekChat, "free"},
	} {
		got, sku, ok := svc.ModelPolicyFor(c.acc, c.key)
		if !ok || got != c.want || sku != c.sku {
			t.Fatalf("%s %s = (%q,%q,%v)，期望 (%q,%q,true)", c.acc, c.key, got, sku, ok, c.want, c.sku)
		}
	}
}

func TestAccountModelPolicyHotUpdateAndEmpty(t *testing.T) {
	svc, db := setup(t)
	grant(t, db, "acc_std", "std_monthly", 30)
	setSKUModelPolicy(t, svc, "std_monthly", map[string]string{
		configcatalog.ModelPolicyP1: configcatalog.ModelIDDeepSeekChat,
		configcatalog.ModelPolicyP2: configcatalog.ModelIDDeepSeekChat,
	})
	if got, _, ok := svc.ModelPolicyFor("acc_std", configcatalog.ModelPolicyP1); !ok || got != configcatalog.ModelIDDeepSeekChat {
		t.Fatalf("改 SKU 后 P1 = %q ok=%v，期望立即 DeepSeek", got, ok)
	}
	// 空对象 = 明确走现有节点/全局；不是回退 free 默认。
	setSKUModelPolicy(t, svc, "std_monthly", map[string]string{})
	if _, sku, ok := svc.ModelPolicyFor("acc_std", configcatalog.ModelPolicyP1); ok || sku != "std_monthly" {
		t.Fatalf("空策略应 ok=false sku=std_monthly，实际 sku=%q ok=%v", sku, ok)
	}
	pol, sku, found := svc.AccountModelPolicy("acc_std")
	if !found || sku != "std_monthly" || len(pol) != 0 {
		t.Fatalf("AccountModelPolicy 空对象 = %v/%q/%v", pol, sku, found)
	}
}

func TestModelPolicyForTier(t *testing.T) {
	svc, _ := setup(t)
	for _, c := range []struct {
		tier, sku, p1 string
	}{
		{"free", "free", configcatalog.ModelIDDeepSeekChat},
		{"brag", "brag_monthly", configcatalog.ModelIDDeepSeekChat},
		{"standard", "std_monthly", configcatalog.ModelIDClaudeSonnet},
		{"invite", "gray_invite", configcatalog.ModelIDDeepSeekChat},
	} {
		pol, sku, ok := svc.ModelPolicyForTier(c.tier)
		if !ok || sku != c.sku || pol[configcatalog.ModelPolicyP1] != c.p1 {
			t.Fatalf("%s tier = sku %q p1 %q ok=%v，期望 %q/%q", c.tier, sku, pol[configcatalog.ModelPolicyP1], ok, c.sku, c.p1)
		}
	}
}
