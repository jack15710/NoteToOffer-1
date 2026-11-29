package deepdig

import "testing"

// FR-10 单元断言（QA-F16 前置）
func TestDetectDegradeStates(t *testing.T) {
	if d := detectDegrade("  \n "); d != DegradeNoTextLayer {
		t.Errorf("空文本应 no_text_layer，got %v", d)
	}
	if d := detectDegrade("李明 后端工程师 有经验"); d != DegradeUltraShort {
		t.Errorf("超短应 ultra_short，got %v", d)
	}
	long := ""
	for i := 0; i < 40; i++ {
		long += "参与核心系统模块的设计与开发工作，负责接口性能优化和稳定性保障，推动多个技术专项按期落地交付\n"
	}
	if d := detectDegrade(long); d != DegradeNone {
		t.Errorf("正常多行长句应 none，got %v", d)
	}
	jumbled := ""
	for i := 0; i < 30; i++ {
		jumbled += "Golang\n团队 12 人\n微服务\nKubernetes\n2020-2024\n性能优化\n"
	}
	if d := detectDegrade(jumbled); d != DegradeJumbledOrder {
		t.Errorf("双栏乱序应 jumbled_order，got %v", d)
	}
}

func TestSplitCandidatesLossless(t *testing.T) {
	text := "何强 · 大区销售总监 · 10 年\n工作经历\n- 带 32 人销售团队，年营收 1.2 亿\n\n教育经历\n某大学 本科"
	cs := splitCandidates(text)
	joined := ""
	for _, c := range cs {
		joined += c.RawText + "\n"
	}
	for _, keep := range []string{"何强", "32 人", "1.2 亿", "某大学 本科"} {
		if !containsStr(joined, keep) {
			t.Errorf("候选管道丢内容：%q", keep)
		}
	}
	uncl := 0
	for _, c := range cs {
		if c.Tag == "unclassified" {
			uncl++
		}
	}
	if uncl == 0 {
		t.Error("自由行应有 unclassified 候选（不丢内容 + 打标）")
	}
}

func TestInferProfileTiers(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"实习生 2024-2025 某公司数据标注实习", "intern"},
		{"2023-2024 助理专员，负责日常运营支持", "entry"},
		{"销售总监 2010-2024 带 300 人团队 营收 5 亿 副总裁经历", "executive"},
		{"高级后端工程师 2015-2024 主导微服务架构", "senior"},
		{"项目经理 2019-2024 带 5 人团队交付", "mid"},
	}
	for _, c := range cases {
		if got := inferProfile(c.text).Profile; got != c.want {
			t.Errorf("inferProfile(%q)=%s want %s", c.text, got, c.want)
		}
	}
}

func containsStr(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
