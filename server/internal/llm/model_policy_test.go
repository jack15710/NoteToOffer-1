package llm

import (
	"context"
	"net/http"
	"testing"

	"pivotpath/server/internal/configcatalog"
)

func seedPolicyModels(t *testing.T, m *Manager, gateway string) {
	t.Helper()
	createWFModelTables(t, m)
	ins := `INSERT INTO wf_models(id,name,provider,model,base_url,api_key_env,api_key,temperature,max_tokens,timeout_seconds,enabled,updated_at)
		VALUES(?,?,?,?,?,?,?,0.7,0,60,?,datetime('now'))`
	rows := []struct {
		id, name, prov, model, keyEnv, key string
		enabled                            int
	}{
		{"wm_ds", "DeepSeek Chat", "deepseek", "deepseek-chat", "", "sk-test", 1},
		{"wm_claude", "Claude Sonnet", "anthropic", "claude-sonnet-4-20250514", "", "sk-test", 1},
		{"wm_disabled", "Disabled", "deepseek", "deepseek-chat", "", "sk-test", 0},
		{"wm_nokey", "No Key", "custom_r69", "custom-model", "NO_SUCH_KEY_R69", "", 1},
	}
	for _, r := range rows {
		if _, err := m.DB.Exec(ins, r.id, r.name, r.prov, r.model, gateway, r.keyEnv, r.key, r.enabled); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.DB.Exec(`INSERT INTO wf_global_default(id,model_id,updated_at) VALUES(1,'wm_ds',datetime('now'))`); err != nil {
		t.Fatal(err)
	}
}

func TestModelPolicyKeyForSlot(t *testing.T) {
	for slot, want := range map[string]string{
		"P1_REVIEW_EN": configcatalog.ModelPolicyP1, "P1_STUDENT_ZH": configcatalog.ModelPolicyP1,
		"STUDENT_P1_EN": configcatalog.ModelPolicyP1, "P2_REWRITE_EN": configcatalog.ModelPolicyP2,
		"KEYWORD_FAMILIAR_ZH": configcatalog.ModelPolicyKeywordFamiliar,
		"INTERVIEW_REPORT_EN": configcatalog.ModelPolicyInterviewReport,
		"S14":                 "",
	} {
		if got := ModelPolicyKeyForSlot(slot); got != want {
			t.Fatalf("slot %s → %q，期望 %q", slot, got, want)
		}
	}
}

func TestRouteFromSKUModelPolicyAndFallback(t *testing.T) {
	m, srv := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`))
	}, func(cfg map[string]any) { cfg["workflow"] = map[string]any{} })
	seedPolicyModels(t, m, srv.URL)
	m.SetModelPolicyResolver(func(accountID, key string) (string, string, bool) {
		switch accountID {
		case "acc_std":
			return "wm_claude", "std_monthly", true
		case "acc_free":
			return "wm_ds", "free", true
		case "acc_disabled":
			return "wm_disabled", "std_monthly", true
		case "acc_nokey":
			return "wm_nokey", "std_monthly", true
		case "acc_missing":
			return "wm_not_exist", "std_monthly", true
		default:
			return "", "", false
		}
	})
	// 策略命中：std → Claude，source=sku_policy。
	res := m.ResolveRouteFor("acc_std", "P1_REVIEW_EN")
	if !res.OK || res.Provider != "anthropic" || res.Source != RouteSourceSKUPolicy || res.SourceDisplay != "sku_policy" || res.Fallback != nil {
		t.Fatalf("std P1 应走 Claude/SKU policy: %+v", res)
	}
	if free := m.ResolveRouteFor("acc_free", "P1_REVIEW_EN"); free.Provider != "deepseek" || free.Source != RouteSourceSKUPolicy {
		t.Fatalf("free P1 应走 DeepSeek/SKU policy: %+v", free)
	}
	// 策略模型禁用/缺失/缺 key → 回落 db_global DeepSeek + model_fallback。
	for acc, reason := range map[string]string{
		"acc_disabled": "model_disabled",
		"acc_nokey":    "missing_key:NO_SUCH_KEY_R69",
		"acc_missing":  "model_not_found",
	} {
		got := m.ResolveRouteFor(acc, "P1_REVIEW_EN")
		if !got.OK || got.Provider != "deepseek" || got.Model != "deepseek-chat" || got.Source != RouteSourceDBGlobal {
			t.Fatalf("%s 应回落全局 DeepSeek: %+v", acc, got)
		}
		if got.Fallback == nil || got.Fallback.Reason != reason || got.Fallback.Used != "deepseek/deepseek-chat" {
			t.Fatalf("%s fallback = %+v，期望 reason=%s", acc, got.Fallback, reason)
		}
	}
	// 未配置策略 → 维持现状（db_global），不产生 fallback。
	base := m.ResolveRouteFor("acc_none", "P1_REVIEW_EN")
	if base.Source != RouteSourceDBGlobal || base.Fallback != nil {
		t.Fatalf("无策略应维持 db_global: %+v", base)
	}
	// CompleteText 也把 fallback 带回 Resp（review/rewrite 写 validation）。
	resp, err := m.CompleteText(context.Background(), "acc_nokey", "P1_REVIEW_EN", "sys", "user", 100, 0.1)
	if err != nil {
		t.Fatalf("CompleteText: %v", err)
	}
	if resp.Fallback == nil || resp.Provider != "deepseek" || resp.Fallback.Requested != "wm_nokey" {
		t.Fatalf("CompleteText fallback = %+v provider=%s", resp.Fallback, resp.Provider)
	}
}

func TestResolveRouteWithPolicy(t *testing.T) {
	m, srv := testManager(t, func(w http.ResponseWriter, r *http.Request) {}, func(cfg map[string]any) { cfg["workflow"] = map[string]any{} })
	seedPolicyModels(t, m, srv.URL)
	ok := m.ResolveRouteWithPolicy("P1_REVIEW_EN", "wm_claude")
	if !ok.OK || ok.Provider != "anthropic" || ok.Source != RouteSourceSKUPolicy {
		t.Fatalf("显式策略 Claude 解析失败: %+v", ok)
	}
	bad := m.ResolveRouteWithPolicy("P1_REVIEW_EN", "wm_disabled")
	if bad.Fallback == nil || bad.Fallback.Reason != "model_disabled" || bad.Source != RouteSourceDBGlobal {
		t.Fatalf("显式策略禁用应回落: %+v", bad)
	}
}
