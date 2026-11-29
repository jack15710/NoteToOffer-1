package httpapi

import (
	"strings"
	"testing"
)

// TestLegacyAdminPromptsListRepairVariants r64：旧后台页（admin_page.go）的提示词分组只保留
// 在线业务槽位 + 解析修复三兄弟（REPAIR/REPAIR_EN/REPAIR_ZH），不再硬编码已退役的 S13-S21。
// 全量槽位以 /admin/platform/prompts 的按产品线分组为准。
func TestLegacyAdminPromptsListRepairVariants(t *testing.T) {
	start := strings.Index(adminPageHTML, "const groups=[")
	if start < 0 {
		t.Fatal("旧后台页找不到 loadPrompts 的 groups 定义")
	}
	end := strings.Index(adminPageHTML[start:], "];")
	if end < 0 {
		t.Fatal("旧后台页 groups 定义未闭合")
	}
	block := adminPageHTML[start : start+end+2]

	for _, want := range []string{"'REPAIR'", "'REPAIR_EN'", "'REPAIR_ZH'"} {
		if !strings.Contains(block, want) {
			t.Errorf("旧后台页提示词分组缺 %s", want)
		}
	}
	for _, retired := range []string{"'S11'", "'S12'", "'S13'", "'S15'", "'S16'", "'S17'", "'S18'", "'S19'", "'S20'", "'S21'", "'S26'", "'S27'"} {
		if strings.Contains(block, retired) {
			t.Errorf("旧后台页仍硬编码退役槽位 %s", retired)
		}
	}
	for _, active := range []string{"'S14'", "'S22'", "'S25'"} {
		if !strings.Contains(block, active) {
			t.Errorf("旧后台页缺在线业务槽位 %s", active)
		}
	}
	if !strings.Contains(adminPageHTML, "/admin/platform/prompts") {
		t.Error("旧后台页应指到 /admin/platform/prompts 查看全量/多语言分组")
	}
}
