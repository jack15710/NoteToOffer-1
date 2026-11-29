package configcatalog

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"pivotpath/server/internal/store"
)

func TestDefaultModelPolicies(t *testing.T) {
	items := DefaultCatalogSKUs()
	byID := map[string]CatalogSKU{}
	for _, it := range items {
		byID[it.ID] = it
	}
	std := byID["std_monthly"]
	if std.ModelPolicy[ModelPolicyP1] != ModelIDClaudeSonnet || std.ModelPolicy[ModelPolicyP2] != ModelIDClaudeSonnet {
		t.Fatalf("std_monthly P1/P2 = %v，期望 Claude Sonnet", std.ModelPolicy)
	}
	if std.ModelPolicy[ModelPolicyKeywordFamiliar] != ModelIDDeepSeekChat || std.ModelPolicy[ModelPolicyInterviewReport] != ModelIDDeepSeekChat {
		t.Fatalf("std_monthly 辅助槽位 = %v，期望 DeepSeek", std.ModelPolicy)
	}
	for _, id := range []string{"brag_monthly", InviteSKUID} {
		it := byID[id]
		for _, key := range ModelPolicyKeys() {
			if it.ModelPolicy[key] != ModelIDDeepSeekChat {
				t.Fatalf("%s %s=%q，期望 DeepSeek", id, key, it.ModelPolicy[key])
			}
		}
	}
	if byID["interview_pack"].ModelPolicy == nil || len(byID["interview_pack"].ModelPolicy) != 0 {
		t.Fatalf("one_off interview_pack 应显式空策略（不继承 tier）: %v", byID["interview_pack"].ModelPolicy)
	}
}

func TestValidateCatalogSKUsModelPolicy(t *testing.T) {
	if err := ValidateModelPolicy("x", map[string]string{"p9": ModelIDDeepSeekChat}); err == nil {
		t.Fatal("未知 model_policy 键应校验失败")
	}
	if err := ValidateModelPolicy("x", map[string]string{"p1": "  "}); err == nil {
		t.Fatal("空 model id 应校验失败")
	}
}

func TestEnsureCatalogSKUModelPolicies(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "mp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	// 旧目录：完全没有 model_policy 键（模拟 r68 存量库）。
	items := DefaultCatalogSKUs()
	rawItems := make([]map[string]any, 0, len(items))
	for _, it := range items {
		b, _ := json.Marshal(it)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		delete(m, "model_policy")
		rawItems = append(rawItems, m)
	}
	// 运营显式清空 std_quarterly：保留 {}，迁移不得覆盖。
	for i := range rawItems {
		if rawItems[i]["id"] == "std_quarterly" {
			rawItems[i]["model_policy"] = map[string]string{}
		}
	}
	raw, _ := json.Marshal(rawItems)
	if _, err := st.DB.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES(?,?,datetime('now'))`, SKUsKey, string(raw)); err != nil {
		t.Fatal(err)
	}
	n, err := EnsureCatalogSKUModelPolicies(st.DB)
	if err != nil || n == 0 {
		t.Fatalf("补齐 n=%d err=%v，期望 >0", n, err)
	}
	byID := map[string]CatalogSKU{}
	for _, it := range LoadCatalogSKUs(st.DB) {
		byID[it.ID] = it
	}
	if byID["std_monthly"].ModelPolicy[ModelPolicyP1] != ModelIDClaudeSonnet {
		t.Fatalf("std_monthly 未补齐 Claude: %v", byID["std_monthly"].ModelPolicy)
	}
	if byID["brag_monthly"].ModelPolicy[ModelPolicyP1] != ModelIDDeepSeekChat {
		t.Fatalf("brag_monthly 未补齐 DeepSeek: %v", byID["brag_monthly"].ModelPolicy)
	}
	if len(byID["std_quarterly"].ModelPolicy) != 0 {
		t.Fatalf("运营清空的 std_quarterly 被迁移覆盖: %v", byID["std_quarterly"].ModelPolicy)
	}
	// 幂等。
	if n2, err := EnsureCatalogSKUModelPolicies(st.DB); err != nil || n2 != 0 {
		t.Fatalf("第二次迁移 n=%d err=%v，期望 0", n2, err)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
