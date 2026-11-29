package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/llm"
)

func findTier(t *testing.T, data map[string]any, tier string) map[string]any {
	t.Helper()
	list, _ := data["tiers"].([]any)
	for _, x := range list {
		m, _ := x.(map[string]any)
		if m != nil && m["tier"] == tier {
			return m
		}
	}
	t.Fatalf("tiers 缺 %s: %v", tier, data["tiers"])
	return nil
}

func tierSlot(t *testing.T, tier map[string]any, key string) map[string]any {
	t.Helper()
	m, _ := tier[key].(map[string]any)
	if m == nil {
		t.Fatalf("tier %v 缺 %s", tier["tier"], key)
	}
	return m
}

func TestAdminLLMRoutesModelPolicyTiers(t *testing.T) {
	s, db := testServer(t)
	s.ensureModelTables()
	s.LLM = llm.NewManager(db, s.Cfg)
	// 默认模型库条目补 key（真实环境由 env 提供；测试直接写条目 key）。
	for _, id := range []string{configcatalog.ModelIDDeepSeekChat, configcatalog.ModelIDClaudeSonnet} {
		if _, err := db.Exec(`UPDATE wf_models SET api_key='sk-test', api_key_env='' WHERE id=?`, id); err != nil {
			t.Fatal(err)
		}
	}
	call := func() map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/admin/llm/routes", nil)
		req.Header.Set("Authorization", "Bearer "+s.AdminToken)
		s.handleLLMRoutes(rec, req)
		if rec.Code != 200 {
			t.Fatalf("routes = %d: %s", rec.Code, rec.Body.String())
		}
		return decodeEnvelope(t, rec)["data"].(map[string]any)
	}
	data := call()
	std := findTier(t, data, "standard")
	if std["sku"] != "std_monthly" {
		t.Fatalf("standard sku=%v", std["sku"])
	}
	p1 := tierSlot(t, std, "p1")
	if p1["provider"] != "anthropic" || p1["source"] != llm.RouteSourceSKUPolicy || p1["source_display"] != "sku_policy" || std["p1_source"] != "sku_policy" {
		t.Fatalf("standard p1 应为 Claude/SKU policy: %v", p1)
	}
	free := findTier(t, data, "free")
	fp1 := tierSlot(t, free, "p1")
	if fp1["provider"] != "deepseek" || fp1["source"] != llm.RouteSourceSKUPolicy {
		t.Fatalf("free p1 应为 DeepSeek/SKU policy: %v", fp1)
	}
	brag := findTier(t, data, "brag")
	bp1 := tierSlot(t, brag, "p1")
	if bp1["provider"] != "deepseek" || bp1["source"] != llm.RouteSourceSKUPolicy {
		t.Fatalf("brag p1 应为 DeepSeek/SKU policy: %v", bp1)
	}

	// 禁用 Claude 条目 → standard 自动回落全局（DeepSeek），tier 视图带 model_fallback。
	if _, err := db.Exec(`UPDATE wf_models SET enabled=0 WHERE id=?`, configcatalog.ModelIDClaudeSonnet); err != nil {
		t.Fatal(err)
	}
	data = call()
	std = findTier(t, data, "standard")
	p1 = tierSlot(t, std, "p1")
	fb, _ := p1["model_fallback"].(map[string]any)
	if p1["provider"] != "deepseek" || fb == nil || fb["reason"] != "model_disabled" {
		t.Fatalf("Claude 禁用后 standard p1 应回落 DeepSeek + fallback: %v", p1)
	}
	if p1["source_display"] != "config" && p1["source_display"] != "global" {
		t.Fatalf("回落 source_display=%v，期望 config/global", p1["source_display"])
	}
}
