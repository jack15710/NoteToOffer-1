// openai_whitelist_test.go — v3.14.0 FR-C 断言 42：supportsUsageInStream 含 openai +
// Capabilities 能力矩阵含 openai 条目（protocol: openai-compat）。
package llm

import "testing"

func TestSupportsUsageInStreamIncludesOpenAI(t *testing.T) {
	if !supportsUsageInStream("openai") {
		t.Fatal("supportsUsageInStream 应包含 openai（stream_options.include_usage——Prompt Caching 记账需要）")
	}
	for _, p := range []string{"ark", "dashscope", "deepseek"} {
		if !supportsUsageInStream(p) {
			t.Fatalf("既有供应商 %s 不应回退", p)
		}
	}
	if supportsUsageInStream("zhipu") {
		t.Fatal("zhipu 保守不发（v3.9.13 实测口径不应被本版改动）")
	}
}

func TestCapabilitiesIncludesOpenAI(t *testing.T) {
	found := false
	for _, c := range Capabilities {
		if c.Provider == "openai" {
			found = true
			if c.Protocol != "openai-compat" {
				t.Fatalf("openai 条目 protocol 应为 openai-compat，got %s", c.Protocol)
			}
			if c.Name == "" || c.CacheNote == "" {
				t.Fatal("openai 条目 Name/CacheNote 不应为空")
			}
		}
	}
	if !found {
		t.Fatal("Capabilities 能力矩阵应包含 openai 条目（FR-C C4）")
	}
}
