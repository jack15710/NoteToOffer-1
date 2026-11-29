package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestKeywordFamiliarSlotsRegistered 关键词流程只剩「通用能力句」这一条线：
//   - KEYWORD_FAMILIAR_EN/ZH 两份槽位可读、语言正确、变量齐、正文是「熟悉/了解」口径；
//   - 旧 KEYWORD_GAP_EN/ZH 已彻底删除（槽位文件 + 节点目录都不该再出现）。
func TestKeywordFamiliarSlotsRegistered(t *testing.T) {
	m, err := New(filepath.Join("..", "..", "config"))
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	wantVars := []string{"target_role", "language", "terms"}
	for _, tc := range []struct{ slot, lang string }{
		{"KEYWORD_FAMILIAR_EN", "en"},
		{"KEYWORD_FAMILIAR_ZH", "zh"},
	} {
		sl := m.Slot(tc.slot)
		if sl == nil {
			t.Fatalf("%s 未注册（config/prompts/keyword_familiar_*.json 缺失或 slot_id 不对）", tc.slot)
		}
		if sl.Language != tc.lang || sl.Status != "active" {
			t.Fatalf("%s language=%q status=%q", tc.slot, sl.Language, sl.Status)
		}
		body := ""
		for _, sec := range sl.Sections {
			body += sec.Body + "\n"
		}
		for _, v := range wantVars {
			if !strings.Contains(body, "${"+v+"}") {
				t.Fatalf("%s 正文缺变量 ${%s}", tc.slot, v)
			}
		}
		// 能力口径 + 输出 schema 必须在正文里（P2 的 P10 依赖它把 term 说成「熟悉」）。
		if !strings.Contains(body, `"items"`) || !strings.Contains(body, "statement") {
			t.Fatalf("%s 正文缺输出 schema（items/statement）", tc.slot)
		}
		if tc.lang == "en" {
			if !strings.Contains(body, "Familiar with") || !strings.Contains(body, "Forbidden verbs") {
				t.Fatalf("%s 正文缺能力口径/禁用动词规则", tc.slot)
			}
		} else {
			if !strings.Contains(body, "熟悉") || !strings.Contains(body, "禁用动词") {
				t.Fatalf("%s 正文缺能力口径/禁用动词规则", tc.slot)
			}
		}
	}
	// 旧槽位与旧节点必须删除。
	for _, gone := range []string{"KEYWORD_GAP_EN", "KEYWORD_GAP_ZH"} {
		if sl := m.Slot(gone); sl != nil {
			t.Fatalf("旧槽位 %s 不应再存在", gone)
		}
	}
	for _, gone := range []string{"keyword_gap_en", "keyword_gap_zh"} {
		if _, ok := NodeDescByID(gone); ok {
			t.Fatalf("旧节点 %s 不应再存在", gone)
		}
	}
	for _, tc := range []struct{ id, slot string }{
		{"keyword_familiar_en", "KEYWORD_FAMILIAR_EN"},
		{"keyword_familiar_zh", "KEYWORD_FAMILIAR_ZH"},
	} {
		nd, ok := NodeDescByID(tc.id)
		if !ok {
			t.Fatalf("节点目录缺 %s", tc.id)
		}
		if nd.Slot != tc.slot || nd.Lane != "resume" || nd.Kind != "llm" || !nd.Wired {
			t.Fatalf("%s 节点属性不对: slot=%s lane=%s kind=%s wired=%v", tc.id, nd.Slot, nd.Lane, nd.Kind, nd.Wired)
		}
	}
}
