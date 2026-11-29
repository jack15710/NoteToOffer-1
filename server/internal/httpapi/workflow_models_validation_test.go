package httpapi

import (
	"strings"
	"testing"
)

// v9.15 P1-4：模型参数页「新增模型」校验回归。
// 旧版静默 upsert：空 model / 重名都能保存，结果「配了也不通」且节点绑定选不出来。
func TestValidateModelInput(t *testing.T) {
	existing := map[string]string{
		"wm_a": "智谱 · GLM-5.3",
		"wm_b": "OpenAI · GPT-4.1",
	}
	base := func() modelInput {
		return modelInput{ID: "wm_new", Name: "DeepSeek · Chat", Provider: "deepseek", Model: "deepseek-chat",
			BaseURL: "https://api.deepseek.com/v1", KeyEnv: "DEEPSEEK_API_KEY", Temperature: 0.7, MaxTokens: 0, TimeoutSec: 60, Enabled: 1}
	}

	if err := validateModelInput(base(), existing); err != nil {
		t.Fatalf("合法新增被拒: %v", err)
	}
	// 编辑自身不算重名
	self := base()
	self.ID, self.Name = "wm_a", "智谱 · GLM-5.3"
	if err := validateModelInput(self, existing); err != nil {
		t.Fatalf("编辑自身被判重名: %v", err)
	}

	cases := []struct {
		name string
		mut  func(*modelInput)
		want string
	}{
		{"空名称", func(m *modelInput) { m.Name = "  " }, "名称必填"},
		{"空 model", func(m *modelInput) { m.Model = " " }, "model（供应商模型名）必填"},
		{"空 provider", func(m *modelInput) { m.Provider = "" }, "provider 必填"},
		{"重名（大小写不敏感）", func(m *modelInput) { m.Name = "openai · gpt-4.1 " }, "已存在"},
		{"temperature 越界", func(m *modelInput) { m.Temperature = 2.5 }, "temperature"},
		{"max_tokens 负数", func(m *modelInput) { m.MaxTokens = -1 }, "max_tokens"},
		{"max_tokens 过大", func(m *modelInput) { m.MaxTokens = 500000 }, "max_tokens"},
		{"timeout 过小", func(m *modelInput) { m.TimeoutSec = 1 }, "timeout_seconds"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := base()
			c.mut(&in)
			err := validateModelInput(in, existing)
			if err == nil {
				t.Fatalf("应拒绝但通过了：%+v", in)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("错误文案不含 %q：%v", c.want, err)
			}
		})
	}
}
