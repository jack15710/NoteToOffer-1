package httpapi

import (
	"net/http/httptest"
	"testing"

	"pivotpath/server/internal/llm"
)

// TestAdminLLMRoutesExposesResolvedSlots 管理接口必须回答「这次到底会用哪个模型」：
// 每个关键槽位的 provider/model/source + DB 全局默认（覆盖 server.json 的那条）都要可见。
func TestAdminLLMRoutesExposesResolvedSlots(t *testing.T) {
	s, db := testServer(t)
	if _, err := s.Admin2.SeedAll(); err != nil {
		t.Fatalf("admin2 seed: %v", err)
	}
	s.LLM = llm.NewManager(db, s.Cfg)
	s.ensureModelTables()
	ins := `INSERT INTO wf_models(id,name,provider,model,base_url,api_key_env,api_key,temperature,max_tokens,timeout_seconds,enabled,updated_at)
		VALUES(?,?,?,?,?,'','sk-test',0.7,0,60,1,datetime('now'))`
	if _, err := db.Exec(ins, "wm_test_ds", "DeepSeek Chat", "deepseek", "deepseek-chat", "https://api.deepseek.com/v1"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ins, "wm_test_glm", "GLM", "zhipu", "glm-5.3", "https://open.bigmodel.cn/api/paas/v4"); err != nil {
		t.Fatal(err)
	}
	setGlobal := func(modelID string) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO wf_global_default(id,model_id,updated_at) VALUES(1,?,datetime('now'))
			ON CONFLICT(id) DO UPDATE SET model_id=excluded.model_id,updated_at=datetime('now')`, modelID); err != nil {
			t.Fatal(err)
		}
	}
	call := func() map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/admin/llm/routes", nil)
		req.Header.Set("Authorization", "Bearer "+s.AdminToken)
		s.handleLLMRoutes(rec, req)
		if rec.Code != 200 {
			t.Fatalf("GET /api/admin/llm/routes = %d：%s", rec.Code, rec.Body.String())
		}
		body := decodeEnvelope(t, rec)
		data, _ := body["data"].(map[string]any)
		if data == nil {
			t.Fatalf("响应缺 data: %s", rec.Body.String())
		}
		return data
	}
	slotOf := func(data map[string]any, slot string) map[string]any {
		t.Helper()
		list, _ := data["slots"].([]any)
		for _, x := range list {
			m, _ := x.(map[string]any)
			if m != nil && m["slot"] == slot {
				return m
			}
		}
		t.Fatalf("接口未返回槽位 %s: %v", slot, data["slots"])
		return nil
	}

	// 1) DB 全局默认 = 智谱（覆盖 server.json 的 deepseek-chat）→ 接口如实反映。
	setGlobal("wm_test_glm")
	data := call()
	if data["db_global_default"] != "wm_test_glm" {
		t.Fatalf("db_global_default=%v", data["db_global_default"])
	}
	if data["config_default_llm"] != "deepseek-chat" {
		t.Fatalf("config_default_llm=%v（server.json 默认应仍是 deepseek-chat）", data["config_default_llm"])
	}
	for _, slot := range llm.KeyRouteSlots {
		got := slotOf(data, slot)
		if got["provider"] != "zhipu" || got["model"] != "glm-5.3" || got["source"] != llm.RouteSourceDBGlobal || got["ok"] != true {
			t.Fatalf("%s 应显示 DB 全局智谱: %v", slot, got)
		}
	}

	// 2) 恢复 DeepSeek → 接口一致。
	setGlobal("wm_test_ds")
	data = call()
	for _, slot := range llm.KeyRouteSlots {
		got := slotOf(data, slot)
		if got["provider"] != "deepseek" || got["model"] != "deepseek-chat" || got["source"] != llm.RouteSourceDBGlobal {
			t.Fatalf("%s 恢复后应显示 DeepSeek: %v", slot, got)
		}
	}
}
