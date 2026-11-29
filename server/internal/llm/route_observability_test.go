package llm

import (
	"bytes"
	"log"
	"net/http"
	"strings"
	"testing"
)

// 用户反馈「同一份简历结果大相径庭」→ 必须能自证实际用的是什么模型。
// 这组用例锁定：source 如实反映优先级（node_binding > db_global > config_default），
// 且非 DeepSeek 供应商在启动自检里明确 WARN。

func createWFModelTables(t *testing.T, m *Manager) {
	t.Helper()
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS wf_models(id TEXT PRIMARY KEY,name TEXT,provider TEXT,model TEXT,base_url TEXT,api_key_env TEXT,api_key TEXT,temperature REAL,max_tokens INTEGER,timeout_seconds INTEGER,enabled INTEGER,updated_at TEXT)`,
		`CREATE TABLE IF NOT EXISTS wf_global_default(id INTEGER PRIMARY KEY,model_id TEXT,updated_at TEXT)`,
		`CREATE TABLE IF NOT EXISTS wf_node_models(node_id TEXT PRIMARY KEY,model_id TEXT,updated_at TEXT)`,
	} {
		if _, err := m.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

func seedWFModels(t *testing.T, m *Manager, gatewayURL string) {
	t.Helper()
	ins := `INSERT INTO wf_models(id,name,provider,model,base_url,api_key_env,api_key,temperature,max_tokens,timeout_seconds,enabled,updated_at)
		VALUES(?,?,?,?,?,'','sk-test',0.7,0,60,1,datetime('now'))`
	if _, err := m.DB.Exec(ins, "wm_ds", "DeepSeek Chat", "deepseek", "deepseek-chat", gatewayURL); err != nil {
		t.Fatal(err)
	}
	if _, err := m.DB.Exec(ins, "wm_glm", "GLM", "zhipu", "glm-5.3", gatewayURL); err != nil {
		t.Fatal(err)
	}
}

func setDBGlobalDefault(t *testing.T, m *Manager, modelID string) {
	t.Helper()
	if _, err := m.DB.Exec(`INSERT INTO wf_global_default(id,model_id,updated_at) VALUES(1,?,datetime('now'))
		ON CONFLICT(id) DO UPDATE SET model_id=excluded.model_id,updated_at=datetime('now')`, modelID); err != nil {
		t.Fatal(err)
	}
}

func TestRouteResolutionSourceAndNonDeepSeekWarn(t *testing.T) {
	m, srv := testManager(t, func(w http.ResponseWriter, r *http.Request) {}, func(cfg map[string]any) {
		cfg["workflow"] = map[string]any{} // 排除 server.json 默认，只测 DB 优先级
	})
	createWFModelTables(t, m)
	seedWFModels(t, m, srv.URL)

	// 1) DB 全局默认 = DeepSeek → source=db_global，provider 如实例。
	setDBGlobalDefault(t, m, "wm_ds")
	for _, slot := range KeyRouteSlots {
		res := m.ResolveRoute(slot)
		if !res.OK || res.Provider != "deepseek" || res.Model != "deepseek-chat" || res.Source != RouteSourceDBGlobal {
			t.Fatalf("%s 应走 DB 全局 DeepSeek: %+v", slot, res)
		}
		if res.Label() != "deepseek/deepseek-chat" {
			t.Fatalf("%s Label=%q", slot, res.Label())
		}
	}

	// 2) DB 全局默认 = 智谱 → 路由如实反映 + 启动自检 WARN（这就是「结果变了」的证据）。
	setDBGlobalDefault(t, m, "wm_glm")
	var buf bytes.Buffer
	oldOut := log.Writer()
	log.SetOutput(&buf)
	results := m.LogRouteSelfCheck()
	log.SetOutput(oldOut)
	logText := buf.String()
	var p1 RouteResolution
	for _, r := range results {
		if r.Slot == "P1_REVIEW_EN" {
			p1 = r
		}
	}
	if p1.Provider != "zhipu" || p1.Model != "glm-5.3" || p1.Source != RouteSourceDBGlobal {
		t.Fatalf("P1 应解析到 DB 全局的智谱: %+v", p1)
	}
	if !strings.Contains(logText, "[llm] slot=P1_REVIEW_EN provider=zhipu model=glm-5.3 source=db_global") {
		t.Fatalf("启动自检日志缺实际路由行:\n%s", logText)
	}
	if !strings.Contains(logText, "[llm] WARN slot=P1_REVIEW_EN 使用非 DeepSeek 供应商 provider=zhipu model=glm-5.3 source=db_global") {
		t.Fatalf("非 DeepSeek 供应商应额外 WARN:\n%s", logText)
	}

	// 3) 恢复 DeepSeek → 一致，且不再 WARN。
	setDBGlobalDefault(t, m, "wm_ds")
	buf.Reset()
	log.SetOutput(&buf)
	_ = m.LogRouteSelfCheck()
	log.SetOutput(oldOut)
	if strings.Contains(buf.String(), "WARN slot=P1_REVIEW_EN 使用非 DeepSeek") {
		t.Fatalf("恢复 DeepSeek 后不应再 WARN:\n%s", buf.String())
	}
	if res := m.ResolveRoute("P1_REVIEW_EN"); res.Provider != "deepseek" || res.Source != RouteSourceDBGlobal {
		t.Fatalf("恢复后路由不对: %+v", res)
	}

	// 4) 节点绑定优先于 DB 全局（source=node_binding）。
	if _, err := m.DB.Exec(`INSERT INTO wf_node_models(node_id,model_id,updated_at) VALUES('P1_REVIEW_EN','wm_glm',datetime('now'))`); err != nil {
		t.Fatal(err)
	}
	res := m.ResolveRoute("P1_REVIEW_EN")
	if res.Provider != "zhipu" || res.Source != RouteSourceNodeBinding {
		t.Fatalf("节点绑定应压过 DB 全局: %+v", res)
	}
}

// TestRouteConfigDefaultSource server.json 默认（config_default）也必须可见：
// 干净库没有 wf_global_default 时，P1/P2/KEYWORD_FAMILIAR 用 workflow.defaults.llm = deepseek-chat。
func TestRouteConfigDefaultSource(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {}, func(cfg map[string]any) {
		cfg["workflow"] = map[string]any{"defaults": map[string]any{"llm": "deepseek-chat"}}
	})
	for _, slot := range KeyRouteSlots {
		res := m.ResolveRoute(slot)
		if !res.OK || res.Provider != "deepseek" || res.Model != "deepseek-chat" || res.Source != RouteSourceConfigDefault {
			t.Fatalf("%s 应走 server.json 默认（config_default）: %+v", slot, res)
		}
	}
}
