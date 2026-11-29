package config

import "testing"

// r61：出厂默认模型必须是「模型库里真实存在且带接入点」的条目。
// 历史坑：workflow.defaults.llm 指向一个没有 endpoint 的条目（或写错 id），
// 空库第一次调用才会报「节点未配置模型」，运营排障成本很高。
func TestDefaultLLMPointsToUsableEntry(t *testing.T) {
	m, err := New("../../config")
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	def := m.Server().Workflow.Defaults["llm"]
	if def == "" {
		t.Fatal("workflow.defaults.llm 为空：空库将无法调用任何模型")
	}
	e, ok := m.EntryByID(def)
	if !ok {
		t.Fatalf("workflow.defaults.llm=%q 在模型库里不存在", def)
	}
	if e.Disabled {
		t.Fatalf("workflow.defaults.llm=%q 已禁用", def)
	}
	if e.Provider == "" || e.Model == "" {
		t.Fatalf("默认条目缺 provider/model：%+v", e)
	}
	prov := m.Server().Model.Providers[e.Provider]
	base := e.Endpoint.BaseURL // 非指针：零值即「未配条目级接入点」
	if base == "" && prov.BaseURL == "" {
		t.Fatalf("默认条目 %s 既没有条目级接入点也没有供应商级 base_url", def)
	}
}
