package resumeexport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// r125：modern_split / minimal_rule / timeline_dots 与打印模板同 id，视觉渲染器里也要出图。
// 这里用一个中英混合的小样本，既断言注册表，也断言「不崩 + 无外链 + CJK 正常」。
const visualPrintSampleJSON = `{"resume":{"header":{"name":"何杰 Jie He","headline":{"text":"AI Product Director · AI 产品总监"},"location":{"city":"San Jose","state":"CA"},"work_authorization":"US Work Authorized","contacts":[{"value":"jie.he@example.com"},{"value":"+1 (408) 555-0132"}],"links":["linkedin.com/in/jiehe-ai"]},"sections":[{"id":"summary","type":"summary","title":"Summary","items":["AI 产品总监，10 年 enterprise AI 产品经验：从 0 到 1 搭建搜索、推荐与生成式 BI 产品矩阵。"]},{"id":"skills","type":"skills","title":"Skills","groups":[{"label":"Product","items":["AI 产品战略","0 → 1 产品化","Roadmap"]},{"label":"AI / LLM","items":["LLM 应用","RAG","Agent 工作流"]}]},{"id":"experience","type":"experience","title":"Experience","entries":[{"organization":"华润万象生活 China Resources Mixc","role":"AI 产品总监 Director, AI Products","period":"2022 – 2025","location":"Shenzhen","bullets":["从 0 搭建集团 AI 中台，支撑 4 大区 40+ 项目落地。","管理 15 人产品团队，建立需求评审与职级体系。"]},{"organization":"腾讯 CSIG Tencent Cloud","role":"数字人产品组长 Product Lead","period":"2020 – 2022","location":"Shenzhen","bullets":["负责数字人产品线，落地银行、政务、文旅 3 个行业标杆客户。"]}]},{"id":"projects","type":"projects","title":"Projects","entries":[{"organization":"AI 中台 Copilot · Enterprise AI Platform","role":"Product Owner","period":"2023 – 2025","bullets":["统一 6 条业务线的模型接入、prompt 管理与评测体系。"]}]},{"id":"education","type":"education","title":"Education","entries":[{"institution":"北京大学 Peking University","credential":"工商管理硕士 MBA","period":"2018 – 2020","location":"Beijing"}]},{"id":"awards","type":"list","title":"Awards","items":["国资委集团级创新奖 · 项目负责人（2024）","华润集团 AI 创新大赛一等奖（2023）"]}]}}`

func visualPrintSample(t *testing.T) *Resume {
	t.Helper()
	r, err := ParseJSON([]byte(visualPrintSampleJSON))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestPrintStyleTemplatesRegistered 注册表接入：3 个 id 在 allVisualTemplates() 里，
// 总数 23（9 基础 + 4 变体 + 10 Kimi），名字与 print-template JSON 一致，
// NormalizeVisualTemplate 认它们、未知 id 的 classic_serif 回退不变。
func TestPrintStyleTemplatesRegistered(t *testing.T) {
	want := []struct{ id, en, zh string }{
		{"modern_split", "Modern Split", "现代分栏"},
		{"minimal_rule", "Minimal Rule", "极简细线"},
		{"timeline_dots", "Timeline Dots", "时间轴圆点"},
	}
	all := allVisualTemplates()
	if len(all) != 23 {
		t.Fatalf("allVisualTemplates=%d，期望 23（9 基础 + 4 变体 + 10 Kimi）", len(all))
	}
	byID := make(map[string]visualTemplate, len(all))
	for _, tpl := range all {
		byID[tpl.ID] = tpl
	}
	for _, w := range want {
		tpl, ok := byID[w.id]
		if !ok {
			t.Fatalf("注册表缺 %s", w.id)
		}
		if tpl.Name != w.en {
			t.Errorf("%s Name=%q，期望 %q", w.id, tpl.Name, w.en)
		}
		if tpl.Render == nil {
			t.Errorf("%s 缺 Render", w.id)
		}
		if got := NormalizeVisualTemplate(w.id); got != w.id {
			t.Errorf("NormalizeVisualTemplate(%q)=%q", w.id, got)
		}
		if !IsVisualTemplate(w.id) {
			t.Errorf("IsVisualTemplate(%q)=false", w.id)
		}
	}
	// 未知 id 的回退逻辑不受影响。
	if got := NormalizeVisualTemplate("not_a_template"); got != "classic_serif" {
		t.Fatalf("未知 id 应回退 classic_serif，实际 %q", got)
	}

	infos := AllVisualTemplateInfos()
	if len(infos) != len(all) {
		t.Fatalf("AllVisualTemplateInfos=%d，注册表=%d", len(infos), len(all))
	}
	infoByID := make(map[string]VisualTemplate, len(infos))
	for _, in := range infos {
		infoByID[in.ID] = in
	}
	for _, w := range want {
		in, ok := infoByID[w.id]
		if !ok {
			t.Fatalf("列表接口缺 %s", w.id)
		}
		if in.NameEN != w.en || in.NameZH != w.zh {
			t.Errorf("%s 列表名字=（%q,%q），期望（%q,%q）", w.id, in.NameEN, in.NameZH, w.en, w.zh)
		}
	}
}

// TestPrintStyleVisualRender 每套都能被视觉渲染器渲染：内容在、CJK 在、无外链、A4/Letter 正确。
func TestPrintStyleVisualRender(t *testing.T) {
	r := visualPrintSample(t)
	for _, id := range []string{"modern_split", "minimal_rule", "timeline_dots"} {
		html := RenderVisualHTML(r, id, "a4", "zh")
		mustHave := []string{
			"何杰 Jie He", "AI 产品总监", "AI Product Director",
			`class="page tpl-` + id + `"`,
			"@page { size: A4; margin: 14mm; }",
			"Experience", "华润万象生活 China Resources Mixc",
			"Education", "北京大学 Peking University",
		}
		for _, want := range mustHave {
			if !strings.Contains(html, want) {
				t.Errorf("%s 缺 %q", id, want)
			}
		}
		for _, forbidden := range []string{"http://", "https://", "<script", "<link", "@import", "url("} {
			if strings.Contains(strings.ToLower(html), forbidden) {
				t.Errorf("%s 含外部资源/脚本标记 %q", id, forbidden)
			}
		}
	}
	// 纸张切换由 RenderVisualHTML 统一负责（App 的 /visual?paper=letter）。
	letter := RenderVisualHTML(r, "minimal_rule", "letter", "zh")
	if !strings.Contains(letter, "@page { size: Letter; margin: 14mm; }") {
		t.Fatalf("Letter @page 缺失")
	}
	// 未知模板仍回退 classic_serif。
	if !strings.Contains(RenderVisualHTML(r, "not_a_template", "a4", "en"), "tpl-classic_serif") {
		t.Fatalf("未知模板应回退 classic_serif")
	}
}

// TestPrintStyleVisualRenderEN 英文 fixture 也走一遍（避免中文样本掩盖空 section / 断行问题）。
func TestPrintStyleVisualRenderEN(t *testing.T) {
	r := visualSample(t)
	for _, id := range []string{"modern_split", "minimal_rule", "timeline_dots"} {
		html := RenderVisualHTML(r, id, "a4", "en")
		for _, want := range []string{"Alex Chen", "Acme Payments", "State University", "Skills"} {
			if !strings.Contains(html, want) {
				t.Errorf("%s 缺 %q", id, want)
			}
		}
	}
}

// TestPrintStyleDumpPreview 只给截图流程用：VISUAL_HTML_DIR=<dir> 时把 3 份 HTML 写盘，
// 再用 Chrome headless 出 PDF/PNG。默认跳过，不拖慢 go test。
func TestPrintStyleDumpPreview(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("VISUAL_HTML_DIR"))
	if dir == "" {
		t.Skip("VISUAL_HTML_DIR 未设置")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	r := visualPrintSample(t)
	for _, id := range []string{"modern_split", "minimal_rule", "timeline_dots"} {
		html := RenderVisualHTML(r, id, "a4", "zh")
		if err := os.WriteFile(filepath.Join(dir, id+".html"), []byte(html), 0o644); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
	}
}
