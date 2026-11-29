package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestServerJSONSemanticSync r64：两份 server.json（源码/测试基准 vs 一键包部署）不要求逐字节
// 相同（历史上 key 顺序就不同），但关键语义必须一致：
//   - workflow.defaults.llm；
//   - model.providers.*.base_url（只比 URL，不碰 key）；
//   - catalog（当前两份都没有；未来出现时必须一致）；
//   - workflow.nodes（s33/s34 显式绑定，避免一份绑 zhipu、一份继承默认）。
//
// 同时锁住用户拍板的默认模型：deepseek-chat，且模型库条目必须有 endpoint。
func TestServerJSONSemanticSync(t *testing.T) {
	serverPath := filepath.Join("..", "..", "config", "server.json")
	bundlePath := filepath.Join("..", "..", "..", "onekey", "config", "server.json")
	if _, err := os.Stat(serverPath); err != nil {
		t.Skipf("server/config/server.json absent: %v", err)
	}
	if _, err := os.Stat(bundlePath); err != nil {
		t.Skipf("onekey/config/server.json absent: %v", err)
	}
	serverCfg := loadJSONMap(t, serverPath)
	bundleCfg := loadJSONMap(t, bundlePath)

	// 1) 默认模型：两份都必须是 deepseek-chat。
	for label, root := range map[string]map[string]any{"server/config": serverCfg, "onekey/config": bundleCfg} {
		got, ok := nested(root, "workflow", "defaults", "llm")
		if !ok {
			t.Fatalf("%s 缺 workflow.defaults.llm", label)
		}
		if got != "deepseek-chat" {
			t.Errorf("%s workflow.defaults.llm=%v，期望 deepseek-chat", label, got)
		}
	}

	// 2) model.providers.*.base_url 一致（只比 base_url，避免把 key 打进失败输出）。
	sp := nestedMap(t, serverCfg, "model", "providers")
	bp := nestedMap(t, bundleCfg, "model", "providers")
	if len(sp) != len(bp) {
		t.Fatalf("model.providers 数量不一致：server=%d onekey=%d", len(sp), len(bp))
	}
	for name, sraw := range sp {
		braw, ok := bp[name]
		if !ok {
			t.Errorf("onekey 缺 provider %s", name)
			continue
		}
		sm, _ := sraw.(map[string]any)
		bm, _ := braw.(map[string]any)
		su, _ := sm["base_url"].(string)
		bu, _ := bm["base_url"].(string)
		if su != bu {
			t.Errorf("provider %s base_url 不一致：server=%q onekey=%q", name, su, bu)
		}
	}

	// 3) catalog 若存在则必须语义一致（当前两份都没有，测试自动跳过这一项）。
	sc, sHas := serverCfg["catalog"]
	bc, bHas := bundleCfg["catalog"]
	if sHas != bHas {
		t.Errorf("catalog 存在性不一致：server=%v onekey=%v", sHas, bHas)
	} else if sHas && !reflect.DeepEqual(sc, bc) {
		t.Error("catalog 语义不一致")
	}

	// 4) 节点绑定：s33/s34 两份都必须显式绑 deepseek-chat（纯文本任务，非多模态）。
	sn := nestedMap(t, serverCfg, "workflow", "nodes")
	bn := nestedMap(t, bundleCfg, "workflow", "nodes")
	if !reflect.DeepEqual(sn, bn) {
		t.Errorf("workflow.nodes 不一致：server=%v onekey=%v", sn, bn)
	}
	for _, node := range []string{"s33", "s34"} {
		raw, ok := sn[node]
		if !ok {
			t.Fatalf("server/config workflow.nodes 缺 %s", node)
		}
		m, _ := raw.(map[string]any)
		if got := m["model_id"]; got != "deepseek-chat" {
			t.Errorf("%s.model_id=%v，期望 deepseek-chat", node, got)
		}
	}

	// 5) deepseek-chat 条目必须带 endpoint（base_url 非空；不校验 key 值）。
	for label, root := range map[string]map[string]any{"server/config": serverCfg, "onekey/config": bundleCfg} {
		if !hasLLMEndpoint(root, "deepseek-chat") {
			t.Errorf("%s 的模型库条目 deepseek-chat 缺 endpoint.base_url", label)
		}
	}
}

func loadJSONMap(t *testing.T, path string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s 不是合法 JSON: %v", path, err)
	}
	return out
}

func nested(root map[string]any, path ...string) (any, bool) {
	var cur any = root
	for _, key := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = m[key]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

func nestedMap(t *testing.T, root map[string]any, path ...string) map[string]any {
	t.Helper()
	v, ok := nested(root, path...)
	if !ok {
		t.Fatalf("缺 %v", path)
	}
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%v 不是对象", path)
	}
	return m
}

func hasLLMEndpoint(root map[string]any, id string) bool {
	reg, ok := nested(root, "model_registry", "models")
	if !ok {
		return false
	}
	models, ok := reg.([]any)
	if !ok {
		return false
	}
	for _, raw := range models {
		m, ok := raw.(map[string]any)
		if !ok || m["id"] != id {
			continue
		}
		ep, ok := m["endpoint"].(map[string]any)
		if !ok {
			return false
		}
		base, _ := ep["base_url"].(string)
		return base != ""
	}
	return false
}
