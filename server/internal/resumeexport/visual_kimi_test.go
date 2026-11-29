package resumeexport

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// r71 Kimi 风 10 模板：真实 P2 fixture（一页内容）+ 结构/安全/配色断言。

const kimiFixtureJSON = `{
  "resume": {
    "header": {
      "name": "Alex Chen",
      "headline": {"text": "Senior Backend Engineer"},
      "location": {"city": "Shanghai", "country": "China"},
      "work_authorization": "Authorized to work",
      "contacts": [
        {"type": "email", "value": "alex.chen@example.com"},
        {"type": "phone", "value": "+86 138 0000 0000"}
      ],
      "links": [
        {"label": "LinkedIn", "url": "linkedin.com/in/alexchen"},
        {"label": "GitHub", "url": "github.com/alexchen"}
      ]
    },
    "sections": [
      {"id": "summary", "type": "summary", "title": "Summary", "items": [
        {"text": "Backend engineer with eight years of experience building reliable payment and ledger systems for global products."},
        {"text": "Focused on measurable outcomes, graceful degradation, and mentoring engineers through ambiguous problems."}
      ]},
      {"id": "skills", "type": "skills", "title": "Skills", "groups": [
        {"label": "Languages", "items": [{"text": "Go"}, {"text": "Python"}, {"text": "SQL"}, {"text": "TypeScript"}]},
        {"label": "Platforms", "items": [{"text": "PostgreSQL"}, {"text": "Kubernetes"}, {"text": "Kafka"}, {"text": "AWS"}]},
        {"label": "Practices", "items": [{"text": "Distributed systems"}, {"text": "Observability"}, {"text": "Incident response"}]}
      ]},
      {"id": "experience", "type": "experience", "title": "Experience", "entries": [
        {"organization": "Acme Payments", "role": "Senior Backend Engineer", "period": "2021 – Present", "location": "Shanghai",
         "bullets": [
           {"text": "Rebuilt checkout orchestration for 2M daily transactions and cut p99 latency by 40%."},
           {"text": "Led a five-engineer platform team across two time zones; introduced error budgets and weekly reliability reviews."},
           {"text": "Designed an idempotent ledger pipeline that eliminated duplicate settlement incidents for three quarters."}
         ]},
        {"organization": "Northwind Cloud", "role": "Backend Engineer", "period": "2018 – 2021", "location": "Hangzhou",
         "bullets": [
           {"text": "Built a multi-tenant billing service processing $120M in annual invoices with 99.98% availability."},
           {"text": "Migrated 40 services to Kafka and reduced reconciliation lag from hours to under two minutes."}
         ]},
        {"organization": "Lumen Studio", "role": "Software Engineer", "period": "2016 – 2018", "location": "Nanjing",
         "bullets": [
           {"text": "Shipped internal tooling for content teams and automated a manual export workflow saving 30 hours weekly."}
         ]}
      ]},
      {"id": "projects", "type": "projects", "title": "Projects", "entries": [
        {"organization": "Ledger Kit", "role": "Creator", "period": "2024", "location": "Open source",
         "bullets": [
           {"text": "Open-source double-entry ledger library used by 300 developers; 1.2k GitHub stars."},
           {"text": "Published design notes on reconciliation, backfills, and exactly-once settlement."}
         ]}
      ]},
      {"id": "education", "type": "education", "title": "Education", "entries": [
        {"institution": "State University", "credential": "B.S. Computer Science", "period": "2012 – 2016", "location": "Hangzhou"}
      ]},
      {"id": "certifications", "type": "certifications", "title": "Certifications", "items": [
        {"text": "AWS Certified Solutions Architect – Professional, 2023"},
        {"text": "Certified Kubernetes Administrator, 2022"}
      ]}
    ]
  }
}`

func kimiFixture(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(kimiFixtureJSON), &m); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	return m
}

var kimiExpectedIDs = []string{
	"kimi_teal_sidebar", "kimi_indigo_sidebar", "kimi_warmgray_sidebar",
	"kimi_orange_sidebar", "kimi_turquoise_sidebar", "kimi_rose_block",
	"kimi_navy_copper_sidebar", "kimi_plum_band", "kimi_coral_lines", "kimi_brown_gold",
}

func TestKimiVisualTemplatesExactlyTenUnique(t *testing.T) {
	tpls := kimiVisualTemplates()
	if len(tpls) != 10 {
		t.Fatalf("模板数=%d，期望 10", len(tpls))
	}
	seen := map[string]bool{}
	for _, tpl := range tpls {
		if tpl.ID == "" || tpl.Name == "" || tpl.Render == nil {
			t.Fatalf("模板元数据不完整: %+v", tpl)
		}
		if seen[tpl.ID] {
			t.Fatalf("id 重复: %s", tpl.ID)
		}
		seen[tpl.ID] = true
	}
	for _, id := range kimiExpectedIDs {
		if !seen[id] {
			t.Fatalf("缺模板 %s", id)
		}
	}
	if kimiProvider == nil {
		t.Fatal("kimiProvider 未注册（init 未执行）")
	}
}

func TestKimiTemplatesRenderWithRealFixture(t *testing.T) {
	resume := kimiFixture(t)
	tpls := kimiVisualTemplates()
	sidebarIDs := map[string]bool{}
	for _, id := range []string{"kimi_teal_sidebar", "kimi_indigo_sidebar", "kimi_warmgray_sidebar",
		"kimi_orange_sidebar", "kimi_turquoise_sidebar", "kimi_rose_block", "kimi_navy_copper_sidebar"} {
		sidebarIDs[id] = true
	}
	for _, tpl := range tpls {
		html := tpl.Render(resume, "en")
		for _, want := range []string{
			"@page { size: A4; margin: 14mm; }",
			"Alex Chen", "Senior Backend Engineer",
			"Acme Payments", "State University", "Ledger Kit",
			"Experience", "Education",
			"break-inside:avoid", "line-height:1.4",
		} {
			if !strings.Contains(html, want) {
				t.Errorf("%s 缺 %q", tpl.ID, want)
			}
		}
		if !strings.Contains(html, `class="kimi-page`) {
			t.Errorf("%s 缺 kimi-page 根节点", tpl.ID)
		}
		if sidebarIDs[tpl.ID] {
			if !strings.Contains(html, "grid-template-columns:34% 1fr") && !strings.Contains(html, "grid-template-columns:1fr 34%") {
				t.Errorf("%s 侧栏不是 34%% 真分栏", tpl.ID)
			}
			if !strings.Contains(html, "kimi-side") || !strings.Contains(html, "Contact") || !strings.Contains(html, "Skills") {
				t.Errorf("%s 侧栏缺联系/技能", tpl.ID)
			}
		}
		for _, bad := range []string{"http://", "https://", "<script", "<link", "@import", "url("} {
			if strings.Contains(strings.ToLower(html), strings.ToLower(bad)) {
				t.Errorf("%s 含外部资源/脚本标记 %q", tpl.ID, bad)
			}
		}
	}
}

func TestKimiSidebarPlacementPerTemplate(t *testing.T) {
	resume := kimiFixture(t)
	byID := map[string]visualTemplate{}
	for _, tpl := range kimiVisualTemplates() {
		byID[tpl.ID] = tpl
	}
	// 颜色规格抽检（主色必须落在 HTML；灰度靠浅色 + 小面积深底）。
	colors := map[string]string{
		"kimi_teal_sidebar":        "#0F6B5C",
		"kimi_indigo_sidebar":      "#1E3A8A",
		"kimi_warmgray_sidebar":    "#EAE6DF",
		"kimi_orange_sidebar":      "#C2410C",
		"kimi_turquoise_sidebar":   "#E6FBF7",
		"kimi_rose_block":          "#F5E1E4",
		"kimi_navy_copper_sidebar": "#B87333",
		"kimi_plum_band":           "#5B2C4E",
		"kimi_coral_lines":         "#E8604C",
		"kimi_brown_gold":          "#B08D57",
	}
	for id, color := range colors {
		if !strings.Contains(byID[id].Render(resume, "en"), color) {
			t.Errorf("%s 缺主色 %s", id, color)
		}
	}
}

// TestKimiDumpScreenshots 只给截图流程用：KIMI_HTML_DIR=<dir> 时把 10 份 HTML 写盘。
func TestKimiDumpScreenshots(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("KIMI_HTML_DIR"))
	if dir == "" {
		t.Skip("KIMI_HTML_DIR 未设置")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	resume := kimiFixture(t)
	for _, tpl := range kimiVisualTemplates() {
		html := tpl.Render(resume, "en")
		if err := os.WriteFile(filepath.Join(dir, tpl.ID+".html"), []byte(html), 0o644); err != nil {
			t.Fatalf("%s: %v", tpl.ID, err)
		}
	}
}
