package llm

import (
	"context"
	"net/http"
	"testing"
)

// r35：DB global fallback 明确；node override 优先，清除后回 global。
func TestDBGlobalFallbackAndNodeOverride(t *testing.T) {
	m, srv := testManager(t, func(w http.ResponseWriter, r *http.Request) {}, func(cfg map[string]any) {
		cfg["workflow"] = map[string]any{} // 排除 server.json 默认，确保只测 DB
	})
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS wf_models(id TEXT PRIMARY KEY,name TEXT,provider TEXT,model TEXT,base_url TEXT,api_key_env TEXT,api_key TEXT,temperature REAL,max_tokens INTEGER,timeout_seconds INTEGER,enabled INTEGER,updated_at TEXT)`,
		`CREATE TABLE IF NOT EXISTS wf_global_default(id INTEGER PRIMARY KEY,model_id TEXT,updated_at TEXT)`,
		`CREATE TABLE IF NOT EXISTS wf_node_models(node_id TEXT PRIMARY KEY,model_id TEXT,updated_at TEXT)`,
	} {
		if _, err := m.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	ins := `INSERT INTO wf_models(id,name,provider,model,base_url,api_key_env,api_key,temperature,max_tokens,timeout_seconds,enabled,updated_at)
		VALUES(?,?,?,?,?,'','sk-test',0.7,0,60,1,datetime('now'))`
	if _, err := m.DB.Exec(ins, "wm_ds", "DeepSeek Chat", "deepseek", "deepseek-chat", srv.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ins, "wm_glm", "GLM", "zhipu", "glm-5.3", srv.URL); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(`INSERT INTO wf_global_default(id,model_id) VALUES(1,'wm_ds')`); err != nil {
		t.Fatal(err)
	}
	for _, slot := range []string{"P1_REVIEW_EN", "P2_REWRITE_EN"} {
		rt, err := m.resolveRoute(slot)
		if err != nil || rt.Provider != "deepseek" || rt.Model != "deepseek-chat" {
			t.Fatalf("%s 无 override 应走 DB global DeepSeek: rt=%+v err=%v", slot, rt, err)
		}
	}
	if _, err := m.DB.Exec(`INSERT INTO wf_node_models(node_id,model_id) VALUES('P1_REVIEW_EN','wm_glm')`); err != nil {
		t.Fatal(err)
	}
	rt, err := m.resolveRoute("P1_REVIEW_EN")
	if err != nil || rt.Provider != "zhipu" || rt.Model != "glm-5.3" {
		t.Fatalf("override 应压过 global: rt=%+v err=%v", rt, err)
	}
	if _, err := m.DB.Exec(`DELETE FROM wf_node_models`); err != nil {
		t.Fatal(err)
	}
	rt, err = m.resolveRoute("P1_REVIEW_EN")
	if err != nil || rt.Provider != "deepseek" || rt.Model != "deepseek-chat" {
		t.Fatalf("清除 override 后应回 global: rt=%+v err=%v", rt, err)
	}
}

// r36：后台模型条目直接填 Key 的试发路径（ProbeDBModel）不依赖环境变量，Key 来源标记为 entry:db。
func TestProbeDBModelDirectEntryKey(t *testing.T) {
	m, srv := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"pong"}}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`))
	}, func(cfg map[string]any) { cfg["workflow"] = map[string]any{} })
	if _, err := m.DB.Exec(`CREATE TABLE IF NOT EXISTS wf_models(id TEXT PRIMARY KEY,name TEXT,provider TEXT,model TEXT,base_url TEXT,api_key_env TEXT,api_key TEXT,temperature REAL,max_tokens INTEGER,timeout_seconds INTEGER,enabled INTEGER,updated_at TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(`INSERT INTO wf_models(id,name,provider,model,base_url,api_key_env,api_key,temperature,max_tokens,timeout_seconds,enabled,updated_at)
		VALUES('wm_ds','DeepSeek Chat','deepseek','deepseek-chat',?,'', 'sk-test-direct',0.7,0,60,1,datetime('now'))`, srv.URL); err != nil {
		t.Fatal(err)
	}
	res, err := m.ProbeDBModel(context.Background(), "wm_ds", "ping")
	if err != nil {
		t.Fatalf("ProbeDBModel: %v", err)
	}
	if res.Reply != "pong" || res.KeySource != "entry" || res.KeySourceDetail != "entry:db" {
		t.Fatalf("probe result = %+v", res)
	}
}
