// printdom_test.go — 打印排版引擎（契约 §3 的机器断言）。
//
// 断言口径（与 docs/design/00-PRINT-CONTRACT.md §2 对齐）：
//   - 页数 = data-pages（1/2）；2 页必有 .rh + .pf；1 页必无 .rh/.pf/.spine，且不得出现 "Page 1 of 1"；
//   - @page 纸张正确（letter/a4），DOM 有 <!--BALANCER--> 且均衡器已内联（data-pp-balancer）；
//   - 无品牌字样（NoteToOffer / 视觉版简历 / Visual resume）；
//   - 技能 ≤6 组且包含关系已合并（不出现 AI平台产品 与 AI平台 并存）；
//   - 模板 CSS 缺失 → RenderPrintHTML 返回 ""（调用方回退旧渲染器）；JSON 损坏只降级不 panic；
//   - slots.rail.page=[1] 时第 2 页没有 .rail（消灭跨页深色块）。
package resumeexport

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

/* ---------------- 测试资源定位（包目录向上找仓库根） ---------------- */

func repoPath(t *testing.T, rel string) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for i := 0; i < 8; i++ {
		p := filepath.Join(dir, rel)
		if _, err := os.Stat(p); err == nil {
			return p
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func scaffoldDir(t *testing.T) string {
	t.Helper()
	dir := repoPath(t, "onekey/config/print-templates")
	if dir == "" {
		t.Skip("onekey/config/print-templates 不存在（需从仓库内运行 go test）")
	}
	if _, err := os.Stat(filepath.Join(dir, "_scaffold.css")); err != nil {
		t.Skip("_scaffold.css 不存在")
	}
	return dir
}

func loadFixture(t *testing.T, name string) *Resume {
	t.Helper()
	p := repoPath(t, filepath.Join("design/fixtures", name+".json"))
	if p == "" {
		t.Skipf("design/fixtures/%s.json 不存在", name)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	r, err := ParseJSON(raw)
	if err != nil {
		t.Fatalf("parse fixture %s: %v", name, err)
	}
	return r
}

func renderScaffold(t *testing.T, fixture, paper string, pages int) string {
	t.Helper()
	dir := scaffoldDir(t)
	t.Setenv("PP_PRINT_TPL_DIR", dir)
	r := loadFixture(t, fixture)
	html := RenderPrintHTML(r, "_scaffold", paper, "en", pages)
	if html == "" {
		t.Fatalf("RenderPrintHTML 返回空（模板=%s dir=%s）", "_scaffold", dir)
	}
	return html
}

func countPageSections(html string) int {
	return strings.Count(html, `<section class="pg pg`)
}

/* ---------------- 2 页模式 ---------------- */

func TestRenderPrintHTMLTwoPagesLetter(t *testing.T) {
	html := renderScaffold(t, "real-en", "letter", 2)

	if got := countPageSections(html); got != 2 {
		t.Fatalf(".pg 数=%d，期望 2", got)
	}
	if strings.Count(html, `class="rh"`) != 1 {
		t.Fatalf(".rh 数=%d，期望 1", strings.Count(html, `class="rh"`))
	}
	if strings.Count(html, `class="pf"`) != 2 {
		t.Fatalf(".pf 数=%d，期望 2", strings.Count(html, `class="pf"`))
	}
	for _, want := range []string{
		`data-tpl="_scaffold"`, `data-paper="letter"`, `data-pages="2"`, `data-lang="en"`,
		`@page{size:Letter;margin:0}`,
		`.pg:last-child{break-after:auto;page-break-after:auto}`,
		`<article class="doc"`,
		`<section class="pg pg1"`, `<section class="pg pg2"`,
		`<main class="main">`,
		`Page 1 of 2`, `Page 2 of 2`,
		`class="rh-t"`, `class="pf-p"`,
		`<span class="sec-n">01</span>`,
		`<!--BALANCER-->`, `data-pp-balancer=`,
		`--pw:215.9mm`, `--ph:279.4mm`,
		`<span class="e-org">`, `<span class="e-role">`, `<span class="e-meta">`, `class="bul"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("2 页 HTML 缺 %q", want)
		}
	}
	for _, bad := range []string{"NoteToOffer", "NOTETOOFFER", "视觉版简历", "Visual resume", "Page 1 of 1"} {
		if strings.Contains(strings.ToLower(html), strings.ToLower(bad)) {
			t.Errorf("2 页 HTML 含禁止字样 %q", bad)
		}
	}
	// 契约 §3.2：模板必须用的变量都在。
	for _, v := range []string{"--ml:", "--mr:", "--mt:", "--mb:", "--body:", "--lead:", "--accent:", "--line:", "--ink:", "--muted:", "--soft:"} {
		if !strings.Contains(html, v) {
			t.Errorf("缺少注入变量 %s", v)
		}
	}
	// 章节名保留用户英文标题（real-en："Professional Summary" / "Selected Results"），
	// 中文标题才归一到英文规范名（见 printHasCJK）。
	for _, label := range []string{`>Professional Summary<`, `>Selected Results<`, `>Experience<`, `>Education<`, `>Skills<`, `>Awards<`} {
		if !strings.Contains(html, label) {
			t.Errorf("缺少英文章节名 %q", label)
		}
	}
}

/* ---------------- 1 页模式 ---------------- */

func TestRenderPrintHTMLOnePage(t *testing.T) {
	html := renderScaffold(t, "short-en", "letter", 1)

	if got := countPageSections(html); got != 1 {
		t.Fatalf(".pg 数=%d，期望 1", got)
	}
	if strings.Contains(html, `<section class="pg pg2"`) {
		t.Fatalf("1 页模式出现 pg2")
	}
	for _, bad := range []string{`class="rh"`, `class="pf"`, `class="spine"`, "Page 1 of 1", "Page 2 of 2"} {
		if strings.Contains(html, bad) {
			t.Errorf("1 页模式不应出现 %q", bad)
		}
	}
	for _, want := range []string{`data-pages="1"`, `class="pg pg1"`, `@page{size:Letter;margin:0}`} {
		if !strings.Contains(html, want) {
			t.Errorf("1 页 HTML 缺 %q", want)
		}
	}
}

/* ---------------- 纸张 ---------------- */

func TestRenderPrintHTMLA4(t *testing.T) {
	html := renderScaffold(t, "short-en", "a4", 2)
	for _, want := range []string{
		`@page{size:A4;margin:0}`,
		`data-paper="a4"`,
		`--pw:210.0mm`, `--ph:297.0mm`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("A4 HTML 缺 %q", want)
		}
	}
	// 空/未知纸张按北美默认 Letter。
	for _, paper := range []string{"", "unknown", "Letter"} {
		out := renderScaffold(t, "short-en", paper, 2)
		if !strings.Contains(out, `@page{size:Letter;margin:0}`) {
			t.Errorf("paper=%q 未回退 Letter", paper)
		}
	}
}

/* ---------------- 侧栏只在指定页 / spine ---------------- */

const (
	railTestCSS = `.doc[data-tpl="railtest"] .rail{background:#1F2A44;color:#fff}
`
	railTestJSON = `{
  "id": "railtest",
  "name_en": "Rail Test",
  "group": "executive",
  "slots": { "rail": { "width": "34%", "page": [1] }, "spine": { "width": "10mm", "page": [2] } },
  "map": { "skills": "rail", "education": "rail", "summary": "main", "experience": "main" },
  "density": { "body": "10pt", "lead": 1.42, "sec_gap": "7mm", "entry_gap": "4.2mm" }
}`
)

func TestPrintRailOnlyOnConfiguredPage(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "railtest.css"), []byte(railTestCSS), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "railtest.json"), []byte(railTestJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PP_PRINT_TPL_DIR", dir)

	r := visualSample(t) // visual_test.go 里的多 section 样本
	html := RenderPrintHTML(r, "railtest", "letter", "en", 2)
	if html == "" {
		t.Fatal("railtest 渲染为空")
	}
	i1 := strings.Index(html, `<section class="pg pg1"`)
	i2 := strings.Index(html, `<section class="pg pg2"`)
	if i1 < 0 || i2 < 0 {
		t.Fatalf("缺 pg1/pg2")
	}
	pg1 := html[i1:i2]
	pg2 := html[i2:]
	if !strings.Contains(pg1, `<aside class="rail">`) {
		t.Errorf("pg1 应有侧栏")
	}
	if strings.Contains(pg2, `<aside class="rail">`) {
		t.Errorf("slots.rail.page=[1]：pg2 不应出现侧栏（跨页深色块根因）")
	}
	if !strings.Contains(pg2, `<div class="spine"></div>`) {
		t.Errorf("pg2 应有 spine")
	}
	if strings.Contains(pg1, `<div class="spine"></div>`) {
		t.Errorf("pg1 不应有 spine（slots.spine.page=[2]）")
	}
	if strings.Count(html, `data-kind="skills"`) == 0 {
		t.Errorf("侧栏技能块缺失")
	}
}

/* ---------------- 降级 / 回退 ---------------- */

func TestPrintTemplateMissingFallsBack(t *testing.T) {
	t.Setenv("PP_PRINT_TPL_DIR", t.TempDir())
	if PrintTemplateAvailable("nope") {
		t.Fatalf("不存在的模板不应 available")
	}
	if got := RenderPrintHTML(&Resume{Name: "X"}, "nope", "letter", "en", 2); got != "" {
		t.Fatalf("模板缺失时应返回空串，got %d bytes", len(got))
	}
}

func TestPrintJSONBrokenDegrades(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "badtpl.css"), []byte(`/* minimal */`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "badtpl.json"), []byte(`{"id": "badtpl", "slots": `), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PP_PRINT_TPL_DIR", dir)
	if !PrintTemplateAvailable("badtpl") {
		t.Fatal("CSS 存在即应 available")
	}
	html := RenderPrintHTML(visualSample(t), "badtpl", "letter", "en", 2)
	if html == "" || countPageSections(html) != 2 {
		t.Fatalf("JSON 损坏时应降级为默认值渲染 2 页，got %d bytes", len(html))
	}
}

/* ---------------- 均衡器内联 ---------------- */

func TestPrintBalancerInlined(t *testing.T) {
	dir := t.TempDir()
	tplDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(tplDir, "b.css"), []byte(`/* b */`), 0o644); err != nil {
		t.Fatal(err)
	}
	jsPath := filepath.Join(dir, "balancer.js")
	if err := os.WriteFile(jsPath, []byte(`window.__PP_TEST_BALANCER__ = 1;`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PP_PRINT_TPL_DIR", tplDir)
	t.Setenv("PP_BALANCER_JS", jsPath)
	html := RenderPrintHTML(visualSample(t), "b", "letter", "en", 2)
	if !strings.Contains(html, `window.__PP_TEST_BALANCER__ = 1;`) {
		t.Fatalf("design/balancer.js 未内联")
	}
	if !strings.Contains(html, `data-pp-balancer="1"`) {
		t.Fatalf("缺少 data-pp-balancer 标记（shot.sh 会重复注入）")
	}
	if !strings.Contains(html, `<!--BALANCER-->`) {
		t.Fatalf("缺少 <!--BALANCER--> 原样注释")
	}
	if strings.Index(html, "<!--BALANCER-->") > strings.Index(html, "</body>") {
		t.Fatalf("<!--BALANCER--> 应在 </body> 前")
	}
}

/* ---------------- 技能归一化（引擎级） ---------------- */

func TestPrintSkillNormalization(t *testing.T) {
	dir := scaffoldDir(t)
	t.Setenv("PP_PRINT_TPL_DIR", dir)
	r := loadFixture(t, "real-zh")
	html := RenderPrintHTML(r, "_scaffold", "letter", "zh", 2)
	if html == "" {
		t.Fatal("real-zh 渲染为空")
	}
	if n := strings.Count(html, `class="sk-l"`); n == 0 || n > 6 {
		t.Errorf("技能组数=%d，期望 1..6", n)
	}
	for _, bad := range []string{"AI平台产品", "AI平台"} {
		if strings.Contains(html, bad) {
			t.Errorf("技能未归一化：仍含 %q", bad)
		}
	}
	if !strings.Contains(html, "AI 平台") {
		t.Errorf("技能规范名应补空格为 %q", "AI 平台")
	}
	if strings.Contains(html, "商业化增长") {
		t.Errorf("商业化增长 应合并为 商业化")
	}
	// 拉丁/中文之间必须补空格。
	if !strings.Contains(html, "AI 产品战略") {
		t.Errorf("缺 AI 产品战略（拉丁与中文之间补空格）")
	}
}

/* ---------------- 参数归一化 ---------------- */

func TestNormalizeTargetPages(t *testing.T) {
	cases := []struct {
		in   any
		want int
	}{
		{1, 1}, {2, 2}, {3, 2}, {0, 2}, {-1, 2},
		{float64(1), 1}, {float64(2.0), 2}, {float64(2.6), 2},
		{"1", 1}, {"2", 2}, {"", 2}, {"abc", 2}, {nil, 2},
	}
	for _, c := range cases {
		if got := NormalizeTargetPages(c.in); got != c.want {
			t.Errorf("NormalizeTargetPages(%v)=%d，期望 %d", c.in, got, c.want)
		}
	}
	if NormalizePrintPaper("LETTER") != "letter" || NormalizePrintPaper("") != "letter" || NormalizePrintPaper("a4") != "a4" {
		t.Errorf("NormalizePrintPaper 口径错误")
	}
	if NormalizePrintLang("") != "en" || NormalizePrintLang("zh-Hans") != "zh" || NormalizePrintLang("fr") != "en" {
		t.Errorf("NormalizePrintLang 口径错误")
	}
}

/* ---------------- 1 页模式：装不下也不静默丢内容 ---------------- */

func TestPrintOnePageNeverDropsContent(t *testing.T) {
	dir := scaffoldDir(t)
	t.Setenv("PP_PRINT_TPL_DIR", dir)
	r := loadFixture(t, "real-en")
	html := RenderPrintHTML(r, "_scaffold", "letter", "en", 1)
	if html == "" {
		t.Fatal("real-en 1 页渲染为空")
	}
	if got := countPageSections(html); got != 1 {
		t.Fatalf("1 页模式 .pg 数=%d，期望 1", got)
	}
	// 全部章节都要在（装不下由 .dense/.denser + 服务端告警兜底，不裁内容）。
	for _, want := range []string{`data-type="summary"`, `data-type="highlights"`, `data-type="experience"`,
		`data-type="education"`, `data-type="skills"`, `data-type="awards"`} {
		if !strings.Contains(html, want) {
			t.Errorf("1 页模式丢失章节 %s", want)
		}
	}
	if n := strings.Count(html, `class="entry"`); n < 5 {
		t.Errorf("1 页模式经历条目=%d，期望 5（不得静默丢内容）", n)
	}
	// 装不下时引擎必须显式降密度（.dense/.denser），而不是丢块。
	if !strings.Contains(html, `class="doc dense`) && !strings.Contains(html, `class="doc denser`) {
		t.Errorf("1 页溢出应带 .dense/.denser 兜底")
	}
	for _, bad := range []string{`class="rh"`, `class="pf"`, "Page 1 of 1"} {
		if strings.Contains(html, bad) {
			t.Errorf("1 页模式不应出现 %q", bad)
		}
	}
}

/* ---------------- G2：要点/角色字号不得低于 9.5pt ---------------- */

func TestPrintBodyFloorCSS(t *testing.T) {
	html := renderScaffold(t, "short-en", "letter", 2)
	if strings.Count(html, "max(9.5pt,.98em)") < 2 {
		t.Errorf("要点/角色字号必须用 max(9.5pt,.98em) 兜住 G2 下限")
	}
	for _, want := range []string{
		"font-size:max(9.5pt,.98em)",
		"--li-gap:", "--sec-head-gap:",
		".pg:last-child{break-after:auto",
		".pf{position:absolute;bottom:6mm;left:var(--ml);right:var(--mr)",
		".rh{position:absolute;top:12mm;left:var(--ml);right:var(--mr)",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("打印基线 CSS 缺 %q", want)
		}
	}
}
