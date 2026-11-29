package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// r35：干净库不写死节点绑定；只设 global 时 P1/P2 继承 DeepSeek；override 后显示/清除。
func TestModelRoutesCleanGlobalAndOverride(t *testing.T) {
	s, db := testServer(t)
	s.ensureModelTables()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM wf_node_models`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("干净库不应 seed 节点绑定，实际 %d", n)
	}
	if _, err := db.Exec(`INSERT INTO wf_global_default(id,model_id,updated_at) VALUES(1,'wm_DeepSeek___Chat',datetime('now'))
		ON CONFLICT(id) DO UPDATE SET model_id='wm_DeepSeek___Chat'`); err != nil {
		t.Fatal(err)
	}
	for _, slot := range []string{"P1_REVIEW_EN", "P2_REWRITE_EN"} {
		prov, model, from := s.effectiveLLMRoute(slot)
		if prov != "deepseek" || model != "deepseek-chat" || from != "global" {
			t.Fatalf("%s 应继承 global DeepSeek，实际 %s/%s from=%s", slot, prov, model, from)
		}
	}
	if _, err := db.Exec(`INSERT INTO wf_node_models(node_id,model_id,updated_at) VALUES('P1_REVIEW_EN','wm_智谱___GLM-5.3',datetime('now'))`); err != nil {
		t.Fatal(err)
	}
	if s.nodeOverrideCount() != 1 || !s.hasNodeOverride("P1_REVIEW_EN") {
		t.Fatalf("override 未识别: count=%d", s.nodeOverrideCount())
	}
	prov, model, from := s.effectiveLLMRoute("P1_REVIEW_EN")
	if prov != "zhipu" || model != "glm-5.3" || from != "db_node" {
		t.Fatalf("override 应压过 global，实际 %s/%s from=%s", prov, model, from)
	}
	if n, err := s.clearNodeOverrides("test"); err != nil || n != 1 {
		t.Fatalf("clear overrides n=%d err=%v", n, err)
	}
	prov, model, from = s.effectiveLLMRoute("P1_REVIEW_EN")
	if prov != "deepseek" || model != "deepseek-chat" || from != "global" {
		t.Fatalf("清除后应回落 global，实际 %s/%s from=%s", prov, model, from)
	}
	if s.nodeOverrideCount() != 0 {
		t.Fatalf("清除后 override 应为 0")
	}
	var audited int
	_ = db.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action='model_node_overrides_clear'`).Scan(&audited)
	if audited == 0 {
		t.Fatal("清除覆盖未写审计")
	}
}

// r35：后台只读路由 API + 幂等清除 API。
func TestAdminModelRoutesAPIReadAndClear(t *testing.T) {
	s, db := testServer(t)
	s.ensureModelTables()
	s.routesAdminConfigCenter()
	if _, err := db.Exec(`INSERT INTO wf_global_default(id,model_id,updated_at) VALUES(1,'wm_DeepSeek___Chat',datetime('now'))
		ON CONFLICT(id) DO UPDATE SET model_id='wm_DeepSeek___Chat'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO wf_node_models(node_id,model_id,updated_at) VALUES('P1_REVIEW_EN','wm_智谱___GLM-5.3',datetime('now'))`); err != nil {
		t.Fatal(err)
	}
	get := func() map[string]any {
		req := httptest.NewRequest("GET", "/api/admin/model-routes", nil)
		req.Header.Set("Authorization", "Bearer test-admin")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("GET model-routes=%d（%s）", rec.Code, rec.Body.String())
		}
		var out struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Data
	}
	if got := int(toFloatTest(get()["override_count"])); got != 1 {
		t.Fatalf("override_count 应为 1，实际 %d", got)
	}
	req := httptest.NewRequest("POST", "/api/admin/model-overrides/clear", strings.NewReader(`{"actor":"qa"}`))
	req.Header.Set("Authorization", "Bearer test-admin")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("clear API=%d（%s）", rec.Code, rec.Body.String())
	}
	if got := int(toFloatTest(get()["override_count"])); got != 0 {
		t.Fatalf("清除后 override_count 应为 0，实际 %d", got)
	}
}
