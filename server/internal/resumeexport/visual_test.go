package resumeexport

import (
	"encoding/json"
	"strings"
	"testing"
)

const visualSampleJSON = `{"resume":{"header":{"name":"Alex Chen","headline":{"text":"Backend Engineer"},"location":{"city":"Shanghai","country":"China"},"work_authorization":"Authorized to work","contacts":[{"value":"alex@example.com"},{"value":"+86 138 0000 0000"}],"links":[]},"sections":[{"id":"summary","type":"summary","title":"Summary","items":["Backend engineer with eight years of experience building reliable payment systems.","Focused on measurable outcomes and cross-functional delivery."]},{"id":"skills","type":"skills","title":"Skills","groups":[{"label":"Languages","items":["Go","Python","SQL"]},{"label":"Platforms","items":["PostgreSQL","Kubernetes"]}]},{"id":"experience","type":"experience","title":"Experience","entries":[{"organization":"Acme Payments","role":"Senior Backend Engineer","period":"2021 - Present","location":"Shanghai","bullets":["Rebuilt checkout and cut p99 latency by 40 percent.","Led a team of five engineers across two time zones."]}]},{"id":"projects","type":"projects","title":"Projects","entries":[{"organization":"Ledger Kit","role":"Creator","period":"2024","bullets":["Open-source double-entry ledger used by 300 developers."]}]},{"id":"education","type":"education","title":"Education","entries":[{"institution":"State University","credential":"B.S. Computer Science","period":"2012 - 2016","location":"Hangzhou"}]}]}}`

func visualSample(t *testing.T) *Resume {
	t.Helper()
	r, err := ParseJSON([]byte(visualSampleJSON))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestVisualTemplatesRenderIndependently(t *testing.T) {
	r := visualSample(t)
	templates := VisualTemplates()
	if len(templates) != 9 {
		t.Fatalf("模板数=%d，期望 9（6 个 r70 版式 + 3 个 r125 打印模板同 id 版式）", len(templates))
	}
	seen := map[string]bool{}
	for _, tpl := range templates {
		if seen[tpl.ID] {
			t.Fatalf("模板 id 重复: %s", tpl.ID)
		}
		seen[tpl.ID] = true
		html := RenderVisualHTML(r, tpl.ID, "a4", "en")
		for _, want := range []string{"Alex Chen", "Experience", "Acme Payments", "Education", "State University", "Skills", `class="page tpl-` + tpl.ID + `"`, "@page { size: A4; margin: 14mm; }"} {
			if !strings.Contains(html, want) {
				t.Errorf("%s 缺 %q", tpl.ID, want)
			}
		}
		for _, forbidden := range []string{"http://", "https://", "<script", "<link", "@import", "url("} {
			if strings.Contains(strings.ToLower(html), forbidden) {
				t.Errorf("%s 含外部资源/脚本标记 %q", tpl.ID, forbidden)
			}
		}
	}
}

func TestVisualPaperAndLanguage(t *testing.T) {
	r := visualSample(t)
	letter := RenderVisualHTML(r, "classic_serif", "letter", "en")
	if !strings.Contains(letter, "@page { size: Letter; margin: 14mm; }") {
		t.Fatalf("Letter @page 缺失")
	}
	// 中文内容即使 hint=en 也按内容识别为 zh（避免英文模板把 CJK 排版错）。
	r.Name = "陈晨"
	r.Headline = "后端工程师"
	zh := RenderVisualHTML(r, "executive_sidebar", "a4", "zh")
	if !strings.Contains(zh, `lang="zh-CN"`) {
		t.Fatalf("中文内容应输出 zh-CN")
	}
	for _, want := range []string{"PingFang SC", "Songti SC"} {
		if !strings.Contains(zh, want) {
			t.Fatalf("中文字体 fallback 缺 %s", want)
		}
	}
	if !strings.Contains(zh, "陈晨") {
		t.Fatalf("中文姓名未渲染")
	}
}

func TestVisualSkipsMissingSections(t *testing.T) {
	r := &Resume{Name: "Minimal", Sections: []Section{{ID: "education", Type: "education", Title: "Education",
		Entries: []Entry{{Institution: "Only School", Credential: "B.A.", Period: "2020"}}}}}
	html := RenderVisualHTML(r, "modern_grid", "a4", "en")
	if !strings.Contains(html, "Only School") || !strings.Contains(html, "Education") {
		t.Fatal("教育区块未渲染")
	}
	for _, absent := range []string{"Experience", "Projects", "Summary", "Skills"} {
		if strings.Contains(html, `<h2 class="section-title">`+absent+`</h2>`) {
			t.Fatalf("缺失区块不应渲染: %s", absent)
		}
	}
}

func TestVisualUnknownTemplateFallsBack(t *testing.T) {
	html := RenderVisualHTML(visualSample(t), "not_a_template", "a4", "en")
	if !strings.Contains(html, "tpl-classic_serif") {
		t.Fatal("未知模板应回退 classic_serif")
	}
}

func TestVisualVariantsUsePaletteOnly(t *testing.T) {
	cases := []struct {
		id, base, palette string
	}{
		{"classic_serif_navy", "classic_serif", "navy"},
		{"executive_sidebar_burgundy", "executive_sidebar", "burgundy"},
		{"bold_header_burgundy", "bold_header", "burgundy"},
		{"modern_grid_navy", "modern_grid", "navy"},
	}
	for _, c := range cases {
		html := RenderVisualHTML(visualSample(t), c.id, "a4", "en")
		if !strings.Contains(html, "tpl-"+c.base+" palette-"+c.palette) {
			t.Fatalf("%s 未复用基础版式 %s / palette %s", c.id, c.base, c.palette)
		}
		if !strings.Contains(html, ".palette-"+c.palette) {
			t.Fatalf("%s 缺 palette CSS", c.id)
		}
		if !strings.Contains(html, "Alex Chen") || !strings.Contains(html, "Experience") || !strings.Contains(html, "Education") {
			t.Fatalf("%s 内容缺失", c.id)
		}
	}
}

func TestAllVisualTemplatesRegistry(t *testing.T) {
	all := allVisualTemplates()
	if len(all) != 23 {
		t.Fatalf("注册表应有 23 个（9 基础 + 4 变体 + 10 Kimi），实际 %d", len(all))
	}
	seen := map[string]bool{}
	var doc map[string]any
	_ = json.Unmarshal([]byte(visualSampleJSON), &doc)
	resume, _ := doc["resume"].(map[string]any)
	for _, tpl := range all {
		if tpl.ID == "" || tpl.Name == "" || tpl.Render == nil {
			t.Fatalf("模板元数据不完整: %+v", tpl)
		}
		if seen[tpl.ID] {
			t.Fatalf("模板 id 重复: %s", tpl.ID)
		}
		seen[tpl.ID] = true
		html := tpl.Render(resume, "en")
		for _, want := range []string{"Alex Chen", "Experience", "Acme Payments", "Education", "State University", "@page { size: A4; margin: 14mm; }"} {
			if !strings.Contains(html, want) {
				t.Errorf("%s Render 缺 %q", tpl.ID, want)
			}
		}
		for _, forbidden := range []string{"http://", "https://", "<script", "<link", "@import", "url("} {
			if strings.Contains(strings.ToLower(html), forbidden) {
				t.Errorf("%s 含外部资源 %q", tpl.ID, forbidden)
			}
		}
	}
	if infos := AllVisualTemplateInfos(); len(infos) != len(all) {
		t.Fatalf("AllVisualTemplateInfos=%d，注册表=%d", len(infos), len(all))
	}
}
