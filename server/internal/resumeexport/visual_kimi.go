// visual_kimi.go — r71：10 个 Kimi 风视觉模板（7 个真分栏 + 3 个设计感强）。
//
// 契约（注册表由 visual_variants.go 合并）：
//
//	type visualTemplate { ID, Name string; Render func(resume map[string]any, lang string) string }
//	func kimiVisualTemplates() []visualTemplate
//
// 纪律：
//   - 自包含 HTML + 内联 CSS；无外部字体/图片/JS/网络请求；
//   - 侧栏是真分栏：34% 定宽 + 主列；侧栏放联系方式/技能/证书，主列放摘要/经历/项目/教育；
//   - 深色侧栏 ≤ 35% 页面积（34% 栏宽），灰度打印可读；正文行距 1.4；
//   - @page A4 / margin 14mm；条目 break-inside: avoid；
//   - 一页自然溢出到第二页，不截断内容。
package resumeexport

import (
	"fmt"
	"html"
	"strings"
)

func init() {
	// 由 visual_variants.go 的 allVisualTemplates() 合并（该文件未落地时也不影响本文件编译）。
	kimiProvider = kimiVisualTemplates
}

/* ---------- 侧栏模板规格 ---------- */

type kimiSidebarSpec struct {
	Key        string // css class / template id
	Name       string // 展示名
	Side       string // left | right
	SideDark   bool   // 深色底反白（≤35% 面积）
	SideName   bool   // 姓名放在侧栏（左侧深栏）
	SideBG     string
	SideInk    string
	SideMuted  string
	Accent     string
	Soft       string
	Line       string
	SideBorder string
}

func kimiSidebarCSS(s kimiSidebarSpec) string {
	cols := "34% 1fr"
	mainPad := "padding-left:22px"
	asideOrder, mainOrder := "1", "2"
	if s.Side == "right" {
		cols = "1fr 34%"
		mainPad = "padding-right:22px"
		asideOrder, mainOrder = "2", "1"
	}
	sideBorder := s.SideBorder
	if sideBorder == "" {
		sideBorder = s.Line
	}
	return fmt.Sprintf(`
.tpl-%[1]s{--k-accent:%[2]s;--k-soft:%[3]s;--k-line:%[4]s;--k-side-bg:%[5]s;--k-side-ink:%[6]s;--k-side-muted:%[7]s;--k-side-border:%[8]s}
.tpl-%[1]s{display:grid;grid-template-columns:%[9]s;grid-template-rows:1fr auto;align-items:stretch;column-gap:0;min-height:250mm}
.tpl-%[1]s .kimi-side{grid-column:%[10]s;grid-row:1;background:var(--k-side-bg);color:var(--k-side-ink);padding:20px 18px 22px;border-right:1px solid var(--k-side-border);min-height:100%%}
.tpl-%[1]s.side-right .kimi-side{border-right:0;border-left:1px solid var(--k-side-border)}
.tpl-%[1]s .kimi-main{grid-column:%[11]s;grid-row:1;%[12]s;min-width:0}
.tpl-%[1]s .kimi-foot{grid-column:1 / -1}
.tpl-%[1]s .kimi-side h1{color:var(--k-side-ink);font-size:22pt;line-height:1.06;letter-spacing:-.025em;font-weight:700}
.tpl-%[1]s .kimi-side .kimi-headline{color:var(--k-side-muted);font-size:8.2pt;letter-spacing:.12em;text-transform:uppercase;line-height:1.45;margin-top:6px}
.tpl-%[1]s .kimi-side-title{color:var(--k-side-ink);font-size:8pt;letter-spacing:.14em;text-transform:uppercase;font-weight:700;border-bottom:1px solid var(--k-side-border);padding-bottom:3px;margin:17px 0 7px}
.tpl-%[1]s .kimi-side-title:first-of-type{margin-top:18px}
.tpl-%[1]s .kimi-side-line{color:var(--k-side-muted);font-size:8.2pt;line-height:1.5;margin:0 0 2px;overflow-wrap:anywhere}
.tpl-%[1]s .kimi-side-item{color:var(--k-side-muted);font-size:8pt;line-height:1.45;margin:0 0 3px;padding-left:9px;position:relative;overflow-wrap:anywhere}
.tpl-%[1]s .kimi-side-item::before{content:"";position:absolute;left:0;top:.62em;width:3px;height:3px;border-radius:50%%;background:var(--k-accent);opacity:.9}
.tpl-%[1]s .kimi-side .kimi-tag{border-color:var(--k-side-border);color:var(--k-side-ink);background:transparent}
.tpl-%[1]s .kimi-side .kimi-skill-label{color:var(--k-side-ink);opacity:.85}
.tpl-%[1]s .kimi-side .kimi-contact-line{color:var(--k-side-muted)}
`, s.Key, s.Accent, s.Soft, s.Line, s.SideBG, s.SideInk, s.SideMuted, sideBorder, cols, asideOrder, mainOrder, mainPad)
}

/* ---------- 通用文档/内容 ---------- */

func kimiDoc(r *Resume, lang, pageClass, css string) (string, string) {
	htmlLang := "en"
	if lang == "zh" {
		htmlLang = "zh-CN"
	}
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"" + htmlLang + "\"><head><meta charset=\"utf-8\">")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">")
	b.WriteString("<title>" + kimiEsc(r.Name) + " — Resume</title><style>")
	b.WriteString(kimiBaseCSS(lang))
	b.WriteString(css)
	b.WriteString("</style></head><body>")
	b.WriteString(`<div class="kimi-page ` + pageClass + `">`)
	return b.String(), htmlLang
}

func kimiBaseCSS(lang string) string {
	sans := `Helvetica, "Helvetica Neue", Arial, "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif`
	serif := `Georgia, "Times New Roman", "Songti SC", SimSun, "PingFang SC", serif`
	if lang == "zh" {
		sans = `"PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", Helvetica, Arial, sans-serif`
		serif = `"Songti SC", "STSong", SimSun, Georgia, "Times New Roman", serif`
	}
	return fmt.Sprintf(`
@page { size: A4; margin: 14mm; }
*{box-sizing:border-box}
html,body{margin:0;padding:0;background:#fff;color:#1B2430}
body{font-family:%s;font-size:9.5pt;line-height:1.4;overflow-x:hidden;-webkit-print-color-adjust:exact;print-color-adjust:exact}
.page,.kimi-page{max-width:100%%;width:100%%;margin:0 auto;overflow-wrap:anywhere}
@media screen{.kimi-page{min-height:250mm;padding:14mm;background:#fff}}
h1,h2,h3,p,ul,blockquote{margin:0}
h1{font-family:%s;font-size:31pt;line-height:1.02;letter-spacing:-.03em;font-weight:700}
h2{font-family:%s;font-size:8.9pt;line-height:1.25;letter-spacing:.13em;text-transform:uppercase;font-weight:700}
p{margin:0 0 5px}
ul{list-style:none;margin:3px 0 6px;padding:0}
li{position:relative;padding-left:11px;margin:0 0 2.5px}
li::before{content:"";position:absolute;left:0;top:.64em;width:4px;height:1.5px;background:currentColor;opacity:.55}
a{color:inherit;text-decoration:none}
.kimi-headline{color:#4B5563;font-size:9pt;margin-top:5px}
.kimi-main-head{padding:0 0 13px;border-bottom:1px solid #D9E1E9;margin:0 0 16px}
.kimi-main-head .kimi-headline{margin-top:6px}
.kimi-section{margin:0 0 16px;break-inside:auto;page-break-inside:auto}
.kimi-section > h2{padding-bottom:4px;margin:0 0 7px;border-bottom:1px solid #D9E1E9;color:var(--k-accent,#1F2A44);break-after:avoid-page;page-break-after:avoid}
.kimi-entry{margin:0 0 10px;break-inside:avoid;page-break-inside:avoid}
.kimi-entry:last-child{margin-bottom:0}
.kimi-entry-head{display:flex;justify-content:space-between;align-items:baseline;gap:10px;break-inside:avoid}
.kimi-org{font-weight:700;font-size:10.4pt;color:#14202E}
.kimi-role{font-weight:600;color:var(--k-accent,#1F2A44);font-size:9.3pt}
.kimi-meta{color:#5F6B7A;font-size:8pt;text-align:right;line-height:1.4;max-width:44%%;overflow-wrap:anywhere}
.kimi-entry-sub{color:#4B5563;font-size:8.9pt;margin-top:2px}
.kimi-tags{display:flex;flex-wrap:wrap;gap:5px;margin:3px 0 6px}
.kimi-tag{display:inline-block;border:1px solid var(--k-line,#D9E1E9);background:var(--k-soft,#F5F7F9);color:#22303F;padding:1.5px 6px;border-radius:2px;font-size:8.4pt;line-height:1.4}
.kimi-skill-group{margin:0 0 7px}
.kimi-skill-label{font-weight:700;font-size:8.2pt;letter-spacing:.03em;color:var(--k-accent,#1F2A44);margin-bottom:3px}
.kimi-contact-line{font-size:8.3pt;color:#5F6B7A;line-height:1.5;overflow-wrap:anywhere}
.kimi-section p:last-child,.kimi-entry:last-child p:last-child{margin-bottom:0}
.kimi-foot{display:flex;justify-content:space-between;align-items:baseline;gap:12px;margin-top:18px;border-top:1px solid #D9E1E9;padding-top:6px;color:#7A8492;font-size:7.4pt;letter-spacing:.08em;text-transform:uppercase;break-inside:avoid}
.kimi-foot b{color:#26303E;letter-spacing:.12em}
`, sans, serif, sans)
}

/* ---------- 真分栏（7 个） ---------- */

func renderKimiSidebar(spec kimiSidebarSpec, resume map[string]any, lang string) string {
	r := kimiParse(resume)
	if lang == "" {
		lang = VisualLanguage(r, "")
	}
	secs := kimiSplit(r)
	pageClass := "tpl-" + spec.Key
	if spec.Side == "right" {
		pageClass += " side-right"
	}
	css := kimiSidebarCSS(spec)
	doc, _ := kimiDoc(r, lang, pageClass, css)
	var b strings.Builder
	b.WriteString(doc)

	b.WriteString(`<aside class="kimi-side">`)
	if spec.SideName {
		b.WriteString(`<h1>` + kimiEsc(r.Name) + `</h1>`)
		if r.Headline != "" {
			b.WriteString(`<div class="kimi-headline">` + kimiEsc(r.Headline) + `</div>`)
		}
	}
	kimiWriteSidebarContent(&b, r, secs)
	b.WriteString(`</aside>`)

	b.WriteString(`<main class="kimi-main">`)
	if !spec.SideName {
		b.WriteString(`<header class="kimi-main-head"><h1>` + kimiEsc(r.Name) + `</h1>`)
		if r.Headline != "" {
			b.WriteString(`<div class="kimi-headline">` + kimiEsc(r.Headline) + `</div>`)
		}
		b.WriteString(`</header>`)
	}
	for _, s := range append(append(append(append([]Section{}, secs.summary...), secs.experience...), secs.projects...), secs.education...) {
		kimiWriteSection(&b, s)
	}
	for _, s := range secs.other {
		kimiWriteSection(&b, s)
	}
	b.WriteString(`</main>`)
	b.WriteString(`<footer class="kimi-foot"><b>` + kimiEsc(r.Name) + `</b><span>Visual resume · NoteToOffer</span></footer>`)
	b.WriteString(`</div></body></html>`)
	return b.String()
}

func kimiWriteSidebarContent(b *strings.Builder, r *Resume, secs kimiSections) {
	if c := r.ContactLine(); c != "" {
		b.WriteString(`<div class="kimi-side-title">Contact</div>`)
		for _, part := range strings.Split(c, "  |  ") {
			if p := strings.TrimSpace(part); p != "" {
				b.WriteString(`<div class="kimi-side-line">` + kimiEsc(p) + `</div>`)
			}
		}
	}
	if len(secs.skills) > 0 {
		b.WriteString(`<div class="kimi-side-title">Skills</div>`)
		for _, s := range secs.skills {
			kimiWriteSideSkills(b, s)
		}
	}
	if len(secs.certifications) > 0 {
		b.WriteString(`<div class="kimi-side-title">Certifications</div>`)
		for _, s := range secs.certifications {
			for _, it := range s.Items {
				b.WriteString(`<div class="kimi-side-item">` + kimiEsc(it) + `</div>`)
			}
			for _, e := range s.Entries {
				line := strings.TrimSpace(strings.Join(kimiNonEmpty(e.Credential, e.Organization, e.Institution, e.Period), " · "))
				if line != "" {
					b.WriteString(`<div class="kimi-side-item">` + kimiEsc(line) + `</div>`)
				}
			}
		}
	}
}

func kimiWriteSideSkills(b *strings.Builder, s Section) {
	if len(s.Groups) == 0 {
		if len(s.Items) == 0 {
			return
		}
		b.WriteString(`<div class="kimi-tags">`)
		for _, it := range s.Items {
			b.WriteString(`<span class="kimi-tag">` + kimiEsc(it) + `</span>`)
		}
		b.WriteString(`</div>`)
		return
	}
	for _, g := range s.Groups {
		b.WriteString(`<div class="kimi-skill-group">`)
		if g.Label != "" {
			b.WriteString(`<div class="kimi-skill-label">` + kimiEsc(g.Label) + `</div>`)
		}
		b.WriteString(`<div class="kimi-tags">`)
		for _, it := range g.Items {
			b.WriteString(`<span class="kimi-tag">` + kimiEsc(it) + `</span>`)
		}
		b.WriteString(`</div></div>`)
	}
}

func kimiWriteSection(b *strings.Builder, s Section) {
	if len(s.Items) == 0 && len(s.Entries) == 0 && len(s.Groups) == 0 {
		return
	}
	b.WriteString(`<section class="kimi-section">`)
	b.WriteString(`<h2>` + kimiEsc(s.DisplayTitle()) + `</h2>`)
	for _, it := range s.Items {
		b.WriteString(`<p>` + kimiEsc(it) + `</p>`)
	}
	for _, e := range s.Entries {
		kimiWriteEntry(b, e)
	}
	b.WriteString(`</section>`)
}

func kimiWriteEntry(b *strings.Builder, e Entry) {
	org := strings.TrimSpace(e.Organization)
	if org == "" {
		org = strings.TrimSpace(e.Institution)
	}
	role := strings.TrimSpace(e.Role)
	if role == "" {
		role = strings.TrimSpace(e.Credential)
	}
	b.WriteString(`<div class="kimi-entry"><div class="kimi-entry-head"><div>`)
	if org != "" {
		b.WriteString(`<span class="kimi-org">` + kimiEsc(org) + `</span>`)
	}
	if role != "" {
		if org != "" {
			b.WriteString(` · `)
		}
		b.WriteString(`<span class="kimi-role">` + kimiEsc(role) + `</span>`)
	}
	b.WriteString(`</div><div class="kimi-meta">` + kimiEsc(strings.Join(kimiNonEmpty(e.Period, e.Location), " · ")) + `</div></div>`)
	for _, p := range e.Summary {
		b.WriteString(`<div class="kimi-entry-sub">` + kimiEsc(p) + `</div>`)
	}
	if len(e.Bullets) > 0 {
		b.WriteString(`<ul>`)
		for _, it := range e.Bullets {
			b.WriteString(`<li>` + kimiEsc(it) + `</li>`)
		}
		b.WriteString(`</ul>`)
	}
	for _, d := range e.Details {
		b.WriteString(`<p class="kimi-entry-sub">` + kimiEsc(d) + `</p>`)
	}
	b.WriteString(`</div>`)
}

/* ---------- 无侧栏设计模板（3 个） ---------- */

func renderKimiPlumBand(resume map[string]any, lang string) string {
	r := kimiParse(resume)
	if lang == "" {
		lang = VisualLanguage(r, "")
	}
	secs := kimiSplit(r)
	css := `
.tpl-kimi_plum_band{--k-accent:#5B2C4E;--k-soft:#F7F0F5;--k-line:#DCCBD7}
.tpl-kimi_plum_band .kimi-band{background:#5B2C4E;color:#fff;padding:19px 22px 17px;margin:0 0 17px;break-inside:avoid}
.tpl-kimi_plum_band .kimi-band h1{color:#fff;font-family:Georgia,"Songti SC",serif;font-size:30pt;font-weight:500;letter-spacing:-.025em}
.tpl-kimi_plum_band .kimi-band .kimi-headline{color:#EBD9E5;font-size:8.4pt;letter-spacing:.14em;text-transform:uppercase;margin-top:5px}
.tpl-kimi_plum_band .kimi-band .kimi-contact-line{color:#F1E4EE;margin-top:7px}
.tpl-kimi_plum_band .kimi-section{margin-bottom:14px}
.tpl-kimi_plum_band .kimi-section > h2{background:#5B2C4E;color:#fff;border:0;padding:3px 8px;font-size:8.1pt;letter-spacing:.15em}
.tpl-kimi_plum_band .kimi-section > h2::before{content:"";display:inline-block;width:5px;height:5px;background:#C9A6C0;margin-right:7px;vertical-align:1px}
`
	doc, _ := kimiDoc(r, lang, "tpl-kimi_plum_band", css)
	var b strings.Builder
	b.WriteString(doc)
	b.WriteString(`<header class="kimi-band"><h1>` + kimiEsc(r.Name) + `</h1>`)
	if r.Headline != "" {
		b.WriteString(`<div class="kimi-headline">` + kimiEsc(r.Headline) + `</div>`)
	}
	if c := r.ContactLine(); c != "" {
		b.WriteString(`<div class="kimi-contact-line">` + kimiEsc(c) + `</div>`)
	}
	b.WriteString(`</header>`)
	kimiWriteAllSections(&b, secs, true)
	b.WriteString(kimiFoot(r))
	b.WriteString(`</div></body></html>`)
	return b.String()
}

func renderKimiCoralLines(resume map[string]any, lang string) string {
	r := kimiParse(resume)
	if lang == "" {
		lang = VisualLanguage(r, "")
	}
	secs := kimiSplit(r)
	css := `
.tpl-kimi_coral_lines{--k-accent:#E8604C;--k-soft:#FDF1EE;--k-line:#EBD5D0}
.tpl-kimi_coral_lines .kimi-coral-head{padding:0 0 13px;margin:0 0 16px;border-top:3px solid #E8604C;break-inside:avoid}
.tpl-kimi_coral_lines .kimi-coral-head::after{content:"";display:block;height:1px;background:#E8604C;margin-top:9px}
.tpl-kimi_coral_lines h1{font-size:34pt;line-height:.94;font-weight:800;letter-spacing:-.045em;color:#17202B}
.tpl-kimi_coral_lines .kimi-headline{color:#495565;font-size:8.8pt;letter-spacing:.16em;text-transform:uppercase;font-weight:600;margin-top:6px}
.tpl-kimi_coral_lines .kimi-contact-line{margin-top:7px}
.tpl-kimi_coral_lines .kimi-section{margin-bottom:15px}
.tpl-kimi_coral_lines .kimi-section > h2{color:#C2412F;border-bottom:1px solid #EBD5D0;padding-left:9px;position:relative;font-size:8.3pt;letter-spacing:.15em}
.tpl-kimi_coral_lines .kimi-section > h2::before{content:"";position:absolute;left:0;top:2px;bottom:2px;width:3px;background:#E8604C}
.tpl-kimi_coral_lines .kimi-role{color:#C2412F}
.tpl-kimi_coral_lines .kimi-foot{border-top:2px solid #E8604C}
`
	doc, _ := kimiDoc(r, lang, "tpl-kimi_coral_lines", css)
	var b strings.Builder
	b.WriteString(doc)
	b.WriteString(`<header class="kimi-coral-head"><h1>` + kimiEsc(r.Name) + `</h1>`)
	if r.Headline != "" {
		b.WriteString(`<div class="kimi-headline">` + kimiEsc(r.Headline) + `</div>`)
	}
	if c := r.ContactLine(); c != "" {
		b.WriteString(`<div class="kimi-contact-line">` + kimiEsc(c) + `</div>`)
	}
	b.WriteString(`</header>`)
	kimiWriteAllSections(&b, secs, true)
	b.WriteString(kimiFoot(r))
	b.WriteString(`</div></body></html>`)
	return b.String()
}

func renderKimiBrownGold(resume map[string]any, lang string) string {
	r := kimiParse(resume)
	if lang == "" {
		lang = VisualLanguage(r, "")
	}
	secs := kimiSplit(r)
	css := `
.tpl-kimi_brown_gold{--k-accent:#B08D57;--k-soft:#F7F3EC;--k-line:#D9CBB6;font-family:Georgia,"Times New Roman","Songti SC",SimSun,serif}
.tpl-kimi_brown_gold .kimi-brown-head{background:#3B2A1E;color:#F8F1E6;padding:18px 22px 16px;margin:0 0 17px;border-bottom:4px solid #B08D57;break-inside:avoid}
.tpl-kimi_brown_gold .kimi-brown-head h1{color:#FBF6EC;font-family:Georgia,"Songti SC",serif;font-size:31pt;font-weight:500;line-height:1;letter-spacing:-.025em}
.tpl-kimi_brown_gold .kimi-brown-head .kimi-headline{color:#D9C6A8;font-family:Helvetica,Arial,sans-serif;font-size:7.9pt;letter-spacing:.18em;text-transform:uppercase;margin-top:6px}
.tpl-kimi_brown_gold .kimi-brown-head .kimi-contact-line{color:#EADCC7;font-family:Helvetica,Arial,sans-serif;margin-top:7px;font-size:8pt}
.tpl-kimi_brown_gold h2{font-family:Georgia,"Songti SC",serif;text-transform:uppercase;color:#3B2A1E;border-bottom:1px solid #B08D57;letter-spacing:.14em;font-size:8.3pt;padding-bottom:3px}
.tpl-kimi_brown_gold .kimi-section{margin-bottom:15px}
.tpl-kimi_brown_gold .kimi-org{font-family:Georgia,"Songti SC",serif;font-size:10.8pt;color:#2E2118}
.tpl-kimi_brown_gold .kimi-role{color:#8A6A3B;font-family:Helvetica,Arial,sans-serif;font-weight:600;font-size:9.1pt}
.tpl-kimi_brown_gold .kimi-meta{font-family:Helvetica,Arial,sans-serif;color:#6B5A46}
.tpl-kimi_brown_gold .kimi-foot{border-top:2px solid #B08D57;color:#6B5A46}
`
	doc, _ := kimiDoc(r, lang, "tpl-kimi_brown_gold", css)
	var b strings.Builder
	b.WriteString(doc)
	b.WriteString(`<header class="kimi-brown-head"><h1>` + kimiEsc(r.Name) + `</h1>`)
	if r.Headline != "" {
		b.WriteString(`<div class="kimi-headline">` + kimiEsc(r.Headline) + `</div>`)
	}
	if c := r.ContactLine(); c != "" {
		b.WriteString(`<div class="kimi-contact-line">` + kimiEsc(c) + `</div>`)
	}
	b.WriteString(`</header>`)
	kimiWriteAllSections(&b, secs, true)
	b.WriteString(kimiFoot(r))
	b.WriteString(`</div></body></html>`)
	return b.String()
}

/* ---------- 内容组织 ---------- */

type kimiSections struct {
	summary, skills, experience, projects, education, certifications, other []Section
}

func kimiSplit(r *Resume) kimiSections {
	var out kimiSections
	if r == nil {
		return out
	}
	for _, s := range r.Sections {
		key := strings.ToLower(strings.TrimSpace(s.Type + " " + s.ID + " " + s.Title))
		switch {
		case strings.Contains(key, "skill"):
			out.skills = append(out.skills, s)
		case strings.Contains(key, "experience") || strings.Contains(key, "employment") || strings.Contains(key, "work"):
			out.experience = append(out.experience, s)
		case strings.Contains(key, "education") || strings.Contains(key, "academic"):
			out.education = append(out.education, s)
		case strings.Contains(key, "project"):
			out.projects = append(out.projects, s)
		case strings.Contains(key, "certif") || strings.Contains(key, "license") || strings.Contains(key, "award"):
			out.certifications = append(out.certifications, s)
		case strings.Contains(key, "summary") || strings.Contains(key, "profile") || strings.Contains(key, "objective") || strings.Contains(key, "about"):
			out.summary = append(out.summary, s)
		default:
			out.other = append(out.other, s)
		}
	}
	return out
}

// kimiWriteAllSections 单列设计模板：摘要→经历→项目→教育→证书→其它。
// inlineSkills=true 时技能/证书在正文内联（无侧栏）。
func kimiWriteAllSections(b *strings.Builder, secs kimiSections, inlineSkills bool) {
	for _, s := range secs.summary {
		kimiWriteSection(b, s)
	}
	for _, s := range secs.experience {
		kimiWriteSection(b, s)
	}
	for _, s := range secs.projects {
		kimiWriteSection(b, s)
	}
	for _, s := range secs.education {
		kimiWriteSection(b, s)
	}
	if inlineSkills {
		for _, s := range secs.skills {
			b.WriteString(`<section class="kimi-section"><h2>` + kimiEsc(s.DisplayTitle()) + `</h2>`)
			kimiWriteInlineSkills(b, s)
			b.WriteString(`</section>`)
		}
		for _, s := range secs.certifications {
			b.WriteString(`<section class="kimi-section"><h2>` + kimiEsc(s.DisplayTitle()) + `</h2>`)
			for _, it := range s.Items {
				b.WriteString(`<p>` + kimiEsc(it) + `</p>`)
			}
			for _, e := range s.Entries {
				line := strings.TrimSpace(strings.Join(kimiNonEmpty(e.Credential, e.Organization, e.Institution, e.Period), " · "))
				if line != "" {
					b.WriteString(`<p>` + kimiEsc(line) + `</p>`)
				}
			}
			b.WriteString(`</section>`)
		}
	}
	for _, s := range secs.other {
		kimiWriteSection(b, s)
	}
}

func kimiWriteInlineSkills(b *strings.Builder, s Section) {
	if len(s.Groups) == 0 {
		b.WriteString(`<div class="kimi-tags">`)
		for _, it := range s.Items {
			b.WriteString(`<span class="kimi-tag">` + kimiEsc(it) + `</span>`)
		}
		b.WriteString(`</div>`)
		return
	}
	for _, g := range s.Groups {
		b.WriteString(`<div class="kimi-skill-group">`)
		if g.Label != "" {
			b.WriteString(`<div class="kimi-skill-label">` + kimiEsc(g.Label) + `</div>`)
		}
		b.WriteString(`<div class="kimi-tags">`)
		for _, it := range g.Items {
			b.WriteString(`<span class="kimi-tag">` + kimiEsc(it) + `</span>`)
		}
		b.WriteString(`</div></div>`)
	}
}

func kimiFoot(r *Resume) string {
	return `<footer class="kimi-foot"><b>` + kimiEsc(r.Name) + `</b><span>Visual resume · NoteToOffer</span></footer>`
}

func kimiNonEmpty(vals ...string) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			out = append(out, v)
		}
	}
	return out
}

func kimiEsc(s string) string { return html.EscapeString(strings.TrimSpace(s)) }

// kimiParse 兼容 {"resume":{...}} 与 resume 对象两种入参（Render 契约传 map）。
func kimiParse(resume map[string]any) *Resume {
	if inner, ok := resume["resume"].(map[string]any); ok && inner != nil {
		return Parse(inner)
	}
	return Parse(resume)
}

/* ---------- 10 个模板注册 ---------- */

func kimiVisualTemplates() []visualTemplate {
	return []visualTemplate{
		{ID: "kimi_teal_sidebar", Name: "Teal Sidebar", Render: renderKimiTealSidebar},
		{ID: "kimi_indigo_sidebar", Name: "Indigo Sidebar", Render: renderKimiIndigoSidebar},
		{ID: "kimi_warmgray_sidebar", Name: "Warm Gray Sidebar", Render: renderKimiWarmGraySidebar},
		{ID: "kimi_orange_sidebar", Name: "Warm Orange Sidebar", Render: renderKimiOrangeSidebar},
		{ID: "kimi_turquoise_sidebar", Name: "Turquoise Sidebar", Render: renderKimiTurquoiseSidebar},
		{ID: "kimi_rose_block", Name: "Rose Block", Render: renderKimiRoseBlock},
		{ID: "kimi_navy_copper_sidebar", Name: "Navy Copper Sidebar", Render: renderKimiNavyCopperSidebar},
		{ID: "kimi_plum_band", Name: "Plum Band", Render: renderKimiPlumBand},
		{ID: "kimi_coral_lines", Name: "Coral Lines", Render: renderKimiCoralLines},
		{ID: "kimi_brown_gold", Name: "Brown & Gold", Render: renderKimiBrownGold},
	}
}

/* ---------- 10 个 render 函数（每个模板一个） ---------- */

func renderKimiTealSidebar(resume map[string]any, lang string) string {
	return renderKimiSidebar(kimiSidebarSpec{
		Key: "kimi_teal_sidebar", Side: "left", SideDark: true, SideName: true,
		SideBG: "#0F6B5C", SideInk: "#FFFFFF", SideMuted: "#D8EFEA",
		Accent: "#0F6B5C", Soft: "#EEF7F5", Line: "#D7E4E0", SideBorder: "rgba(255,255,255,.28)",
	}, resume, lang)
}

func renderKimiIndigoSidebar(resume map[string]any, lang string) string {
	return renderKimiSidebar(kimiSidebarSpec{
		Key: "kimi_indigo_sidebar", Side: "left", SideDark: true, SideName: true,
		SideBG: "#1E3A8A", SideInk: "#FFFFFF", SideMuted: "#D7E0F7",
		Accent: "#1E3A8A", Soft: "#F0F3FB", Line: "#D6DEEE", SideBorder: "rgba(255,255,255,.26)",
	}, resume, lang)
}

func renderKimiWarmGraySidebar(resume map[string]any, lang string) string {
	return renderKimiSidebar(kimiSidebarSpec{
		Key: "kimi_warmgray_sidebar", Side: "right", SideDark: false, SideName: false,
		SideBG: "#EAE6DF", SideInk: "#3D352B", SideMuted: "#6B6053",
		Accent: "#8A5A3B", Soft: "#F6F3EE", Line: "#DDD6CB", SideBorder: "#D6CEC1",
	}, resume, lang)
}

func renderKimiOrangeSidebar(resume map[string]any, lang string) string {
	return renderKimiSidebar(kimiSidebarSpec{
		Key: "kimi_orange_sidebar", Side: "left", SideDark: true, SideName: true,
		SideBG: "#C2410C", SideInk: "#FFFFFF", SideMuted: "#FBE2D7",
		Accent: "#C2410C", Soft: "#FDF4EF", Line: "#ECD9D1", SideBorder: "rgba(255,255,255,.27)",
	}, resume, lang)
}

func renderKimiTurquoiseSidebar(resume map[string]any, lang string) string {
	return renderKimiSidebar(kimiSidebarSpec{
		Key: "kimi_turquoise_sidebar", Side: "right", SideDark: false, SideName: false,
		SideBG: "#E6FBF7", SideInk: "#134E4A", SideMuted: "#45756E",
		Accent: "#0F766E", Soft: "#F2FCFA", Line: "#C7E8E1", SideBorder: "#5EEAD4",
	}, resume, lang)
}

func renderKimiRoseBlock(resume map[string]any, lang string) string {
	return renderKimiSidebar(kimiSidebarSpec{
		Key: "kimi_rose_block", Side: "right", SideDark: false, SideName: false,
		SideBG: "#F5E1E4", SideInk: "#4C2A33", SideMuted: "#7C5660",
		Accent: "#9F3A50", Soft: "#FCF2F4", Line: "#E9CDD3", SideBorder: "#E5C6CC",
	}, resume, lang)
}

func renderKimiNavyCopperSidebar(resume map[string]any, lang string) string {
	return renderKimiSidebar(kimiSidebarSpec{
		Key: "kimi_navy_copper_sidebar", Side: "right", SideDark: true, SideName: false,
		SideBG: "#1F2A44", SideInk: "#F8F3E9", SideMuted: "#D9C9B0",
		Accent: "#B87333", Soft: "#F7F3EC", Line: "#DED4C5", SideBorder: "rgba(184,115,51,.55)",
	}, resume, lang)
}
