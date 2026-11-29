// visual.go — 视觉版简历（r70）：与 ATS PDF 同源的结构化 resume，只换 HTML/CSS 渲染。
//
// 口径：
//   - 输出 text/html，内联 CSS；无 JS、无图片、无外部字体/资源、无网络请求；
//   - 9 个基础模板（含 r125 的 modern_split / minimal_rule / timeline_dots）；
//     @page A4/Letter；默认 1 页，内容自然溢出到第 2 页，条目不截断；
//   - 黑白打印可读：不使用大面积深色实心底，只用浅灰/细线/一个低饱和强调色；
//   - 语言跟简历（en/zh），字体用系统通用族 + PingFang/Songti 回退；
//   - 缺字段的区块直接跳过（Parse 已过滤空 section/entry）。
package resumeexport

import (
	"fmt"
	"html"
	"strings"
)

// VisualTemplate 后台/iOS 共用的模板元数据。
type VisualTemplate struct {
	ID     string `json:"id"`
	NameEN string `json:"name_en"`
	NameZH string `json:"name_zh"`
}

// VisualTemplates 视觉模板的基础版式列表（顺序 = iOS 横向卡片顺序）。
// 6 个 r70 版式 + 3 个 r125 新增模板；后者的 id 与
// onekey/config/print-templates/<id>.{json,css} 完全一致，同一 id 两条渲染路径都能出图。
func VisualTemplates() []VisualTemplate {
	return []VisualTemplate{
		{ID: "classic_serif", NameEN: "Bookman", NameZH: "书卷"},
		{ID: "executive_sidebar", NameEN: "The Rail", NameZH: "高管栏"},
		{ID: "editorial", NameEN: "Editorial", NameZH: "杂志"},
		{ID: "timeline", NameEN: "Timeline", NameZH: "竖向时间轴"},
		{ID: "bold_header", NameEN: "Bold Header", NameZH: "大标题"},
		{ID: "modern_grid", NameEN: "Swiss Grid", NameZH: "瑞士网格"},
		{ID: "modern_split", NameEN: "Modern Split", NameZH: "现代分栏"},
		{ID: "minimal_rule", NameEN: "Minimal Rule", NameZH: "极简细线"},
		{ID: "timeline_dots", NameEN: "Timeline Dots", NameZH: "时间轴圆点"},
	}
}

// IsVisualTemplate 是否合法视觉模板 id（含配色变体与 Kimi 注册表）。
func IsVisualTemplate(id string) bool {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, t := range allVisualTemplates() {
		if t.ID == id {
			return true
		}
	}
	return false
}

// NormalizeVisualTemplate 未知/空 → classic_serif（运行时永不因模板名挂掉）。
func NormalizeVisualTemplate(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if IsVisualTemplate(id) {
		return id
	}
	return "classic_serif"
}

// NormalizeVisualPaper 只接受 a4/letter；空/未知 → a4。
func NormalizeVisualPaper(paper string) string {
	if strings.EqualFold(strings.TrimSpace(paper), "letter") {
		return "letter"
	}
	return "a4"
}

// VisualLanguage 跟简历语言：优先传入的 resume_language，缺失时按内容是否含 CJK 推断。
func VisualLanguage(r *Resume, hint string) string {
	h := strings.ToLower(strings.TrimSpace(hint))
	if strings.HasPrefix(h, "zh") {
		return "zh"
	}
	if strings.HasPrefix(h, "en") {
		return "en"
	}
	if r == nil {
		return "en"
	}
	var b strings.Builder
	b.WriteString(r.Name)
	b.WriteString(r.Headline)
	b.WriteString(r.Location)
	for _, s := range r.Sections {
		b.WriteString(s.Title)
		b.WriteString(strings.Join(s.Items, " "))
		for _, g := range s.Groups {
			b.WriteString(g.Label)
			b.WriteString(strings.Join(g.Items, " "))
		}
		for _, e := range s.Entries {
			b.WriteString(e.Organization)
			b.WriteString(e.Role)
			b.WriteString(e.Institution)
			b.WriteString(e.Credential)
			b.WriteString(strings.Join(e.Summary, " "))
			b.WriteString(strings.Join(e.Bullets, " "))
			b.WriteString(strings.Join(e.Details, " "))
		}
	}
	for _, r := range b.String() {
		if r >= 0x4E00 && r <= 0x9FFF {
			return "zh"
		}
	}
	return "en"
}

type visualSections struct {
	summary, skills, experience, projects, education, certifications, other []Section
}

func splitVisualSections(r *Resume) visualSections {
	var out visualSections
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

// RenderVisualHTML 渲染一版视觉简历（完整 HTML 文档）。
func RenderVisualHTML(r *Resume, templateID, paper, langHint string) string {
	if r == nil {
		r = &Resume{}
	}
	tpl, palette := resolveVisualDesign(NormalizeVisualTemplate(templateID))
	paper = NormalizeVisualPaper(paper)
	lang := VisualLanguage(r, langHint)
	pageSize := "A4"
	htmlLang := "en"
	if paper == "letter" {
		pageSize = "Letter"
	}
	if lang == "zh" {
		htmlLang = "zh-CN"
	}
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"" + htmlLang + "\"><head><meta charset=\"utf-8\">")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">")
	b.WriteString("<title>" + esc(r.Name) + " — Resume</title>")
	b.WriteString("<style>")
	writeVisualBaseCSS(&b, pageSize, lang)
	writeVisualTemplateCSS(&b, tpl)
	if palette != "" {
		writeVisualPaletteCSS(&b, palette)
	}
	b.WriteString("</style></head><body>")
	pageClass := "page tpl-" + tpl
	if palette != "" {
		pageClass += " palette-" + palette
	}
	b.WriteString(`<div class="` + pageClass + `">`)

	secs := splitVisualSections(r)
	switch tpl {
	case "executive_sidebar":
		writeExecutive(&b, r, secs)
	case "editorial":
		writeEditorial(&b, r, secs)
	case "timeline":
		writeTimeline(&b, r, secs)
	case "bold_header":
		writeBoldHeader(&b, r, secs)
	case "modern_grid":
		writeModernGrid(&b, r, secs)
	case "modern_split":
		writeModernSplit(&b, r, secs)
	case "minimal_rule":
		writeMinimalRule(&b, r, secs)
	case "timeline_dots":
		writeTimelineDots(&b, r, secs)
	default:
		writeClassic(&b, r, secs)
	}
	footer := "Visual resume · NoteToOffer"
	if lang == "zh" {
		footer = "视觉版简历 · NoteToOffer"
	}
	b.WriteString(`<footer class="page-foot"><span class="foot-brand">` + esc(r.Name) + `</span><span>` + esc(footer) + `</span></footer>`)
	b.WriteString("</div></body></html>")
	return b.String()
}

func writeVisualBaseCSS(b *strings.Builder, pageSize, lang string) {
	fontSans := `Helvetica, "Helvetica Neue", Arial, "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", sans-serif`
	fontSerif := `Georgia, "Times New Roman", "Songti SC", SimSun, "PingFang SC", serif`
	if lang == "zh" {
		fontSans = `"PingFang SC", "Hiragino Sans GB", "Microsoft YaHei", Helvetica, Arial, sans-serif`
		fontSerif = `"Songti SC", "STSong", SimSun, Georgia, "Times New Roman", serif`
	}
	b.WriteString(fmt.Sprintf(`
@page { size: %s; margin: 14mm; }
*{box-sizing:border-box}
html,body{margin:0;padding:0;background:#fff;color:#111827}
body{font-family:%s;font-size:9.7pt;line-height:1.4;overflow-x:hidden;-webkit-print-color-adjust:exact;print-color-adjust:exact}
.page{--accent:#333333;--soft:#f6f6f5;--line:#d8dee7;--ink:#111827;--muted:#5f6b7a;max-width:100%%;width:100%%;margin:0 auto;overflow-wrap:anywhere;counter-reset:sec}
@media screen{.page{padding:14mm}}
h1,h2,h3,p,ul,blockquote{margin:0}
h1{font-size:30pt;line-height:1.02;letter-spacing:-.035em}
h2{font-family:%s;font-size:9.4pt;line-height:1.2;letter-spacing:.1em;text-transform:uppercase;color:var(--accent);font-weight:700}
p{margin:0 0 5px}
ul{list-style:none;margin:4px 0 7px;padding:0}
li{position:relative;padding-left:12px;margin:0 0 3px}
li::before{content:"";position:absolute;left:0;top:.63em;width:4px;height:1.5px;background:var(--accent);opacity:.9}
a{color:inherit;text-decoration:none}
.contact{font-size:8.7pt;color:var(--muted);line-height:1.55;overflow-wrap:anywhere}
.headline{font-size:9.4pt;color:#414b5a;margin-top:5px}
.section{counter-increment:sec;margin:0 0 20px;break-inside:auto;page-break-inside:auto}
.section-title{border-bottom:1px solid var(--line);padding-bottom:4px;margin:0 0 8px;break-after:avoid-page;page-break-after:avoid}
.section-title::before{content:counter(sec,decimal-leading-zero);display:inline-block;margin-right:7px;font-family:%s;font-size:8pt;font-weight:700;letter-spacing:.06em;color:var(--accent);vertical-align:1px;opacity:.9}
.entry{margin:0 0 11px;break-inside:avoid;page-break-inside:avoid}
.entry:last-child{margin-bottom:0}
.entry-head{display:flex;justify-content:space-between;gap:12px;align-items:baseline;break-inside:avoid;page-break-inside:avoid}
.entry-org{font-weight:700;font-size:10.7pt;color:var(--ink)}
.entry-role{font-weight:600;color:var(--accent);font-size:9.7pt}
.entry-meta{white-space:normal;max-width:46%%;color:var(--muted);font-size:8.3pt;text-align:right;line-height:1.35;overflow-wrap:anywhere;letter-spacing:.015em}
.entry-sub{color:var(--muted);font-size:9pt;margin-top:2px}
.bullets{margin-top:3px}
.tags{display:flex;flex-wrap:wrap;gap:5px;margin:2px 0 7px}
.tag{border:1px solid var(--line);background:var(--soft);color:var(--ink);padding:1.5px 6px;border-radius:3px;font-size:8.7pt;line-height:1.45}
.skill-group{margin:0 0 8px}
.skill-label{font-weight:700;font-size:8.6pt;color:var(--accent);margin-bottom:3px;letter-spacing:.03em}
.rule{border:0;border-top:1px solid var(--line);margin:12px 0 14px}
.muted{color:var(--muted)}
.dropcap::first-letter{float:left;font-family:%s;font-size:32pt;line-height:.8;padding:4px 7px 0 0;color:var(--accent)}
blockquote{margin:8px 0;padding:6px 10px;border-left:2px solid var(--accent);background:var(--soft);color:#384354;font-size:9.4pt}
.page-foot{display:flex;justify-content:space-between;align-items:baseline;gap:12px;margin-top:24px;border-top:1px solid var(--line);padding-top:7px;color:var(--muted);font-size:7.7pt;letter-spacing:.08em;text-transform:uppercase;break-inside:avoid}
.foot-brand{font-weight:700;color:var(--ink);letter-spacing:.12em}
`, pageSize, fontSans, fontSans, fontSans, fontSerif))
}

// writeVisualPaletteCSS 只覆盖 CSS 变量；4 个变体不复制版式。
func writeVisualPaletteCSS(b *strings.Builder, palette string) {
	switch palette {
	case "navy":
		b.WriteString(`
.palette-navy{--accent:#1F2A44;--panel:#1F2A44;--soft:#f2f4f7;--line:#cfd6e2}
`)
	case "burgundy":
		b.WriteString(`
.palette-burgundy{--accent:#6E2437;--panel:#6E2437;--soft:#f8f3f4;--line:#d8c8cc}
`)
	}
}

func writeVisualTemplateCSS(b *strings.Builder, tpl string) {
	switch tpl {
	case "classic_serif":
		b.WriteString(`
.tpl-classic_serif{--accent:#6E2437;--soft:#f7f1f2;--line:#d9c8cc;font-family:Georgia,"Times New Roman","Songti SC",SimSun,"PingFang SC",serif}
.tpl-classic_serif .classic-head{text-align:center;border-top:4px double var(--accent);border-bottom:1px solid var(--accent);padding:18px 0 14px;margin-bottom:20px}
.tpl-classic_serif h1{font-family:Georgia,"Times New Roman","Songti SC",SimSun,serif;font-size:40pt;font-weight:500;line-height:.92;letter-spacing:-.05em;color:var(--ink)}
.tpl-classic_serif .headline{font-family:Helvetica,Arial,"PingFang SC",sans-serif;font-size:8.7pt;letter-spacing:.17em;text-transform:uppercase;color:var(--accent);margin-top:9px;font-weight:600}
.tpl-classic_serif .contact{font-family:Helvetica,Arial,"PingFang SC",sans-serif;font-size:8.4pt;margin-top:9px;color:#4b5563}
.tpl-classic_serif .section-title{font-family:Helvetica,Arial,"PingFang SC",sans-serif;font-size:8.7pt;letter-spacing:.16em;border-bottom:1px solid var(--line);padding-bottom:4px}
.tpl-classic_serif .section:first-of-type p:first-of-type::first-letter{float:left;font-family:Georgia,"Songti SC",serif;font-size:35pt;line-height:.78;padding:5px 7px 0 0;color:var(--accent)}
.tpl-classic_serif .entry-org{font-family:Georgia,"Songti SC",serif;font-size:11pt}
.tpl-classic_serif .entry-role{font-family:Helvetica,Arial,"PingFang SC",sans-serif;font-weight:500}
.tpl-classic_serif .entry-meta{font-family:Helvetica,Arial,"PingFang SC",sans-serif;font-style:italic}
`)
	case "executive_sidebar":
		b.WriteString(`
.tpl-executive_sidebar{--accent:#1F2A44;--panel:#1F2A44;--line:#cfd6e2;font-family:Helvetica,Arial,"PingFang SC",sans-serif;display:grid;grid-template-columns:34% 1fr;column-gap:0;align-items:stretch}
.tpl-executive_sidebar .exec-side{background:var(--panel);color:#f8fafc;padding:24px 20px 26px;min-height:100%}
.tpl-executive_sidebar .exec-side h1{font-family:"Noto Sans SC","PingFang SC","Helvetica Neue",Arial,sans-serif;font-size:25pt;font-weight:700;line-height:1.05;letter-spacing:.01em;color:#fff;padding-bottom:10px;border-bottom:2px solid rgba(255,255,255,.55)}
.tpl-executive_sidebar .exec-side .headline{color:#dbe4f0;font-size:8.4pt;letter-spacing:.13em;text-transform:uppercase;margin-top:8px;line-height:1.5}
.tpl-executive_sidebar .exec-side .contact{color:#e5eaf2;font-size:8.3pt;line-height:1.6;margin-top:13px}
.tpl-executive_sidebar .exec-side .side-title{color:#fff;font-size:8.2pt;letter-spacing:.15em;text-transform:uppercase;font-weight:700;border-bottom:1px solid rgba(255,255,255,.32);padding-bottom:4px;margin:21px 0 8px}
.tpl-executive_sidebar .exec-side .tag{background:transparent;border-color:rgba(255,255,255,.35);color:#fff;border-radius:2px}
.tpl-executive_sidebar .exec-side .skill-label{color:#cbd5e1;font-size:8pt}
.tpl-executive_sidebar .exec-side .entry-org,.tpl-executive_sidebar .exec-side .entry-role{color:#fff;font-family:Helvetica,Arial,sans-serif;font-size:9.6pt}
.tpl-executive_sidebar .exec-side .entry-meta{color:#cbd5e1;text-align:left;max-width:none;font-size:8pt}
.tpl-executive_sidebar .exec-side .entry-sub{color:#dbe4f0;font-size:8.7pt}
.tpl-executive_sidebar .exec-side .bullets li::before{background:#cbd5e1}
.tpl-executive_sidebar .exec-main{padding:24px 0 0 22px}
.tpl-executive_sidebar .exec-main h2{font-size:9pt}
.tpl-executive_sidebar .exec-main .section:first-child{margin-top:0}
.tpl-executive_sidebar .page-foot{grid-column:1 / -1;border-top:1px solid var(--line);margin-top:18px}
.tpl-executive_sidebar .exec-side .side-skill-label{color:#fff;font-size:8.1pt;font-weight:700;letter-spacing:.02em;margin:7px 0 1px}
.tpl-executive_sidebar .exec-side .side-skill-text{color:#e2e8f0;font-size:8.3pt;line-height:1.5;margin-bottom:3px}
.tpl-executive_sidebar .side-block{margin:0 0 8px}
.tpl-executive_sidebar .side-item{color:#e2e8f0;font-size:8.6pt;line-height:1.45;margin-bottom:3px}
`)
	case "editorial":
		b.WriteString(`
.tpl-editorial{--accent:#6E2437;--soft:#f8f3f4;--line:#d8c8cc;font-family:Georgia,"Times New Roman","Songti SC",SimSun,"PingFang SC",serif}
.tpl-editorial .editorial-head{border-bottom:4px double var(--accent);padding:0 0 14px;margin-bottom:18px;display:flex;justify-content:space-between;align-items:flex-end;gap:22px}
.tpl-editorial h1{font-family:Georgia,"Songti SC",serif;font-size:42pt;font-weight:500;line-height:.9;letter-spacing:-.05em;color:var(--ink)}
.tpl-editorial .headline{font-family:Georgia,"Songti SC",serif;font-style:italic;font-size:11pt;color:#4b5563;margin-top:7px}
.tpl-editorial .contact{font-family:Helvetica,Arial,"PingFang SC",sans-serif;font-size:8.1pt;max-width:42%;text-align:right;line-height:1.55;padding-bottom:3px}
.tpl-editorial .editorial-standfirst{font-family:Georgia,"Songti SC",serif;font-size:11.2pt;line-height:1.55;color:#26303e;border-bottom:1px solid var(--line);padding-bottom:15px;margin-bottom:19px}
.tpl-editorial .editorial-standfirst .section{margin:0}
.tpl-editorial .editorial-standfirst .section-title{font-family:Helvetica,Arial,sans-serif;font-size:8.5pt;letter-spacing:.15em}
.tpl-editorial .editorial-grid{display:grid;grid-template-columns:1.48fr 1fr;column-gap:0;align-items:start}
.tpl-editorial .editorial-main{padding-right:21px}
.tpl-editorial .editorial-side{border-left:1px solid var(--line);padding-left:21px}
.tpl-editorial .editorial-main .section,.tpl-editorial .editorial-side .section{margin-bottom:20px}
.tpl-editorial .section-title{font-family:Helvetica,Arial,"PingFang SC",sans-serif;font-size:8.6pt;letter-spacing:.15em;border-bottom:1px solid var(--line)}
.tpl-editorial .entry-org{font-family:Georgia,"Songti SC",serif;font-size:10.8pt}
.tpl-editorial .entry-role{font-family:Helvetica,Arial,sans-serif;font-weight:500;font-size:9.3pt}
.tpl-editorial .dropcap::first-letter{font-size:36pt}
.tpl-editorial blockquote{font-family:Georgia,"Songti SC",serif;font-style:italic;border-left-color:var(--accent)}
`)
	case "timeline":
		b.WriteString(`
.tpl-timeline{--accent:#1F3D2B;--soft:#f3f7f4;--line:#c9d6cc;font-family:Helvetica,Arial,"PingFang SC",sans-serif}
.tpl-timeline .timeline-head{border-top:4px solid var(--accent);padding:18px 0 13px;margin-bottom:18px}
.tpl-timeline h1{font-family:Georgia,"Songti SC",serif;font-size:34pt;font-weight:500;line-height:.94;letter-spacing:-.04em;color:var(--ink)}
.tpl-timeline .headline{font-size:9pt;letter-spacing:.12em;text-transform:uppercase;color:var(--accent);margin-top:7px;font-weight:600}
.tpl-timeline .contact{font-size:8.4pt;margin-top:8px}
.tpl-timeline .section-title{font-size:8.7pt;letter-spacing:.15em;border-bottom:1px solid var(--line)}
.tpl-timeline .timeline-list{border-left:2px solid var(--accent);padding-left:22px;position:relative;margin-left:2px}
.tpl-timeline .timeline-entry{display:grid;grid-template-columns:82px 1fr;column-gap:14px;position:relative;padding:0 0 17px;break-inside:avoid;page-break-inside:avoid}
.tpl-timeline .timeline-entry::before{content:"";position:absolute;left:-29px;top:3px;width:10px;height:10px;border-radius:50%;background:#fff;border:2px solid var(--accent)}
.tpl-timeline .timeline-entry .entry-head{display:contents}
.tpl-timeline .timeline-entry .entry-head > div:first-child{grid-column:2;grid-row:1}
.tpl-timeline .timeline-entry .entry-meta{grid-column:1;grid-row:1;text-align:left;max-width:none;color:var(--accent);font-size:8.1pt;font-weight:700;line-height:1.4;letter-spacing:.01em}
.tpl-timeline .timeline-entry > .entry-sub,.tpl-timeline .timeline-entry > .bullets{grid-column:2;margin-left:0}
.tpl-timeline .timeline-entry > .entry-sub{margin-top:1px}
.tpl-timeline .entry-org{font-size:10.6pt}
.tpl-timeline .section{margin-bottom:20px}
`)
	case "bold_header":
		b.WriteString(`
.tpl-bold_header{--accent:#1F2A44;--soft:#f2f4f7;--line:#cfd6e2;font-family:Helvetica,Arial,"PingFang SC",sans-serif}
.tpl-bold_header .hero{background:var(--accent);color:#fff;padding:27px 24px 22px;margin:0 0 21px}
.tpl-bold_header .hero h1{font-family:Helvetica,Arial,"PingFang SC",sans-serif;font-size:40pt;font-weight:800;line-height:.9;letter-spacing:-.05em;color:#fff}
.tpl-bold_header .hero .headline{color:#dbe4f0;font-size:9.3pt;letter-spacing:.14em;text-transform:uppercase;margin-top:10px;font-weight:600}
.tpl-bold_header .hero .contact{color:#e2e8f0;font-size:8.5pt;margin-top:11px}
.tpl-bold_header .section-title{border:0;border-bottom:1px solid var(--line);padding:0 0 4px 10px;border-left:4px solid var(--accent);font-size:8.9pt;letter-spacing:.13em;color:var(--accent)}
.tpl-bold_header .section-title::before{margin-right:6px}
.tpl-bold_header .entry-org{font-size:11pt}
.tpl-bold_header .entry-role{font-weight:500}
.tpl-bold_header .page-foot{border-top-color:var(--line)}
`)
	case "modern_split":
		b.WriteString(visualModernSplitCSS)
	case "minimal_rule":
		b.WriteString(visualMinimalRuleCSS)
	case "timeline_dots":
		b.WriteString(visualTimelineDotsCSS)
	case "modern_grid":
		b.WriteString(`
.tpl-modern_grid{--accent:#333333;--soft:#f7f7f5;--line:#d7d7d5;font-family:Helvetica,Arial,"PingFang SC",sans-serif}
.tpl-modern_grid .grid-head{display:flex;justify-content:space-between;align-items:flex-end;gap:18px;border-bottom:2px solid var(--accent);padding-bottom:14px;margin-bottom:19px}
.tpl-modern_grid h1{font-family:Helvetica,Arial,"PingFang SC",sans-serif;font-size:33pt;font-weight:750;line-height:.94;letter-spacing:-.045em;color:var(--ink)}
.tpl-modern_grid .headline{font-size:9.3pt;letter-spacing:.1em;text-transform:uppercase;color:var(--accent);margin-top:7px;font-weight:600}
.tpl-modern_grid .grid-head .contact{max-width:58%;text-align:right;font-size:7.9pt;line-height:1.45;padding-bottom:2px}
.tpl-modern_grid .grid{display:grid;grid-template-columns:1fr 1fr;gap:12px;align-items:start}
.tpl-modern_grid .section{background:#fff;border:1px solid var(--line);border-radius:7px;padding:13px 14px;margin:0;box-shadow:0 1px 2px rgba(0,0,0,.055);break-inside:avoid;page-break-inside:avoid}
.tpl-modern_grid .section.wide{grid-column:1 / -1}
.tpl-modern_grid .section-title{font-size:8.6pt;letter-spacing:.12em;border-bottom:1px solid var(--line);padding-bottom:5px;margin-bottom:8px}
.tpl-modern_grid .entry{margin-bottom:9px}
.tpl-modern_grid .entry-org{font-size:10.4pt}
.tpl-modern_grid .tag{background:var(--soft);border-color:var(--line);border-radius:3px}
.tpl-modern_grid .page-foot{grid-column:1 / -1;border-top:1px solid var(--line)}
`)
	}
}

func writeClassic(b *strings.Builder, r *Resume, secs visualSections) {
	b.WriteString(`<header class="classic-head"><h1>` + esc(r.Name) + `</h1>`)
	if r.Headline != "" {
		b.WriteString(`<div class="headline">` + esc(r.Headline) + `</div>`)
	}
	if c := contactLine(r); c != "" {
		b.WriteString(`<div class="contact">` + c + `</div>`)
	}
	b.WriteString(`</header><hr class="rule">`)
	writeAllSections(b, secs, "")
}

func writeExecutive(b *strings.Builder, r *Resume, secs visualSections) {
	b.WriteString(`<aside class="exec-side"><h1>` + esc(r.Name) + `</h1>`)
	if r.Headline != "" {
		b.WriteString(`<div class="headline">` + esc(r.Headline) + `</div>`)
	}
	if c := contactLine(r); c != "" {
		b.WriteString(`<div class="contact">` + c + `</div>`)
	}
	if len(secs.skills) > 0 {
		b.WriteString(`<div class="side-title">Skills</div>`)
		for _, s := range secs.skills {
			writeSidebarSkills(b, s)
		}
	}
	if len(secs.certifications) > 0 {
		b.WriteString(`<div class="side-title">Certifications</div>`)
		for _, s := range secs.certifications {
			writeSidebarSection(b, s)
		}
	}
	b.WriteString(`</aside><main class="exec-main">`)
	writeSectionList(b, secs.summary)
	writeSectionList(b, secs.experience)
	writeSectionList(b, secs.projects)
	writeSectionList(b, secs.education)
	writeSectionList(b, secs.other)
	b.WriteString(`</main>`)
}

func writeEditorial(b *strings.Builder, r *Resume, secs visualSections) {
	b.WriteString(`<header class="editorial-head"><div><h1>` + esc(r.Name) + `</h1>`)
	if r.Headline != "" {
		b.WriteString(`<div class="headline">` + esc(r.Headline) + `</div>`)
	}
	b.WriteString(`</div><div class="contact">` + contactLine(r) + `</div></header>`)
	if len(secs.summary) > 0 {
		b.WriteString(`<div class="editorial-standfirst">`)
		writeEditorialLead(b, secs.summary)
		b.WriteString(`</div>`)
	}
	b.WriteString(`<div class="editorial-grid"><div class="editorial-main">`)
	writeSectionList(b, secs.experience)
	writeSectionList(b, secs.projects)
	writeSectionList(b, secs.other)
	b.WriteString(`</div><div class="editorial-side">`)
	writeSectionList(b, secs.skills)
	writeSectionList(b, secs.education)
	writeSectionList(b, secs.certifications)
	b.WriteString(`</div></div>`)
}

// writeEditorialLead 杂志版的引文块 + 首字下沉只出现在 editorial，避免其它模板误用。
func writeEditorialLead(b *strings.Builder, secs []Section) {
	for _, s := range secs {
		b.WriteString(`<section class="section">`)
		b.WriteString(`<h2 class="section-title">` + esc(s.DisplayTitle()) + `</h2>`)
		for i, it := range s.Items {
			switch i {
			case 0:
				b.WriteString(`<p class="dropcap">` + esc(it) + `</p>`)
			case 1:
				b.WriteString(`<blockquote>` + esc(it) + `</blockquote>`)
			default:
				b.WriteString(`<p>` + esc(it) + `</p>`)
			}
		}
		if len(s.Groups) > 0 {
			writeSkills(b, s)
		}
		b.WriteString(`</section>`)
	}
}

// writeSidebarSection 左侧深色栏里的证书/执照条目：紧凑、无 h2 编号。
func writeSidebarSection(b *strings.Builder, s Section) {
	b.WriteString(`<div class="side-block">`)
	if len(s.Items) > 0 {
		for _, it := range s.Items {
			b.WriteString(`<div class="side-item">` + esc(it) + `</div>`)
		}
	}
	for _, e := range s.Entries {
		b.WriteString(`<div class="side-entry">`)
		writeEntry(b, e)
		b.WriteString(`</div>`)
	}
	b.WriteString(`</div>`)
}

func writeTimeline(b *strings.Builder, r *Resume, secs visualSections) {
	b.WriteString(`<header class="timeline-head"><h1>` + esc(r.Name) + `</h1>`)
	if r.Headline != "" {
		b.WriteString(`<div class="headline">` + esc(r.Headline) + `</div>`)
	}
	if c := contactLine(r); c != "" {
		b.WriteString(`<div class="contact">` + c + `</div>`)
	}
	b.WriteString(`</header>`)
	writeSectionList(b, secs.summary)
	writeSectionList(b, secs.skills)
	for _, s := range append(append(append(append([]Section{}, secs.experience...), secs.projects...), secs.education...), secs.certifications...) {
		writeTimelineSection(b, s)
	}
	writeSectionList(b, secs.other)
}

func writeBoldHeader(b *strings.Builder, r *Resume, secs visualSections) {
	b.WriteString(`<header class="hero"><h1>` + esc(r.Name) + `</h1>`)
	if r.Headline != "" {
		b.WriteString(`<div class="headline">` + esc(r.Headline) + `</div>`)
	}
	if c := contactLine(r); c != "" {
		b.WriteString(`<div class="contact">` + c + `</div>`)
	}
	b.WriteString(`</header>`)
	writeAllSections(b, secs, "")
}

func writeModernGrid(b *strings.Builder, r *Resume, secs visualSections) {
	b.WriteString(`<header class="grid-head"><div><h1>` + esc(r.Name) + `</h1>`)
	if r.Headline != "" {
		b.WriteString(`<div class="headline">` + esc(r.Headline) + `</div>`)
	}
	b.WriteString(`</div><div class="contact">` + contactLine(r) + `</div></header><div class="grid">`)
	all := append(append(append(append(append([]Section{}, secs.summary...), secs.skills...), secs.experience...), secs.projects...), secs.education...)
	all = append(all, secs.certifications...)
	all = append(all, secs.other...)
	for _, s := range all {
		wide := ""
		if isWideVisualSection(s) {
			wide = " wide"
		}
		b.WriteString(`<section class="section` + wide + `">`)
		writeSectionBody(b, s, false)
		b.WriteString(`</section>`)
	}
	b.WriteString(`</div>`)
}

func writeAllSections(b *strings.Builder, secs visualSections, _ string) {
	writeSectionList(b, secs.summary)
	writeSectionList(b, secs.skills)
	writeSectionList(b, secs.experience)
	writeSectionList(b, secs.projects)
	writeSectionList(b, secs.education)
	writeSectionList(b, secs.certifications)
	writeSectionList(b, secs.other)
}

func writeSectionList(b *strings.Builder, secs []Section) {
	for _, s := range secs {
		b.WriteString(`<section class="section">`)
		writeSectionBody(b, s, false)
		b.WriteString(`</section>`)
	}
}

func writeTimelineSection(b *strings.Builder, s Section) {
	b.WriteString(`<section class="section timeline-list">`)
	writeSectionBody(b, s, true)
	b.WriteString(`</section>`)
}

func writeSectionBody(b *strings.Builder, s Section, timeline bool) {
	b.WriteString(`<h2 class="section-title">` + esc(s.DisplayTitle()) + `</h2>`)
	key := strings.ToLower(s.Type + " " + s.ID + " " + s.Title)
	isSkills := strings.Contains(key, "skill")
	if len(s.Items) > 0 && !isSkills {
		for _, it := range s.Items {
			b.WriteString(`<p>` + esc(it) + `</p>`)
		}
	}
	if isSkills || len(s.Groups) > 0 {
		writeSkills(b, s)
	}
	for _, e := range s.Entries {
		if timeline {
			b.WriteString(`<div class="timeline-entry">`)
		} else {
			b.WriteString(`<div class="entry">`)
		}
		writeEntry(b, e)
		b.WriteString(`</div>`)
	}
}

func writeSkills(b *strings.Builder, s Section) {
	if len(s.Groups) == 0 {
		if len(s.Items) == 0 {
			return
		}
		b.WriteString(`<div class="tags">`)
		for _, it := range s.Items {
			b.WriteString(`<span class="tag">` + esc(it) + `</span>`)
		}
		b.WriteString(`</div>`)
		return
	}
	for _, g := range s.Groups {
		b.WriteString(`<div class="skill-group">`)
		if g.Label != "" {
			b.WriteString(`<div class="skill-label">` + esc(g.Label) + `</div>`)
		}
		b.WriteString(`<div class="tags">`)
		for _, it := range g.Items {
			b.WriteString(`<span class="tag">` + esc(it) + `</span>`)
		}
		b.WriteString(`</div></div>`)
	}
}

func writeEntry(b *strings.Builder, e Entry) {
	org := e.Organization
	if org == "" {
		org = e.Institution
	}
	role := e.Role
	if role == "" {
		role = e.Credential
	}
	b.WriteString(`<div class="entry-head"><div>`)
	if org != "" {
		b.WriteString(`<span class="entry-org">` + esc(org) + `</span>`)
	}
	if role != "" {
		if org != "" {
			b.WriteString(` · `)
		}
		b.WriteString(`<span class="entry-role">` + esc(role) + `</span>`)
	}
	b.WriteString(`</div><div class="entry-meta">`)
	meta := []string{}
	if e.Period != "" {
		meta = append(meta, e.Period)
	}
	if e.Location != "" {
		meta = append(meta, e.Location)
	}
	b.WriteString(esc(strings.Join(meta, " · ")))
	b.WriteString(`</div></div>`)
	writeEntryBody(b, e)
}

// writeEntryBody 条目头之后的正文（摘要段 / 要点 / 详情）。供两段式条目头复用。
func writeEntryBody(b *strings.Builder, e Entry) {
	for _, p := range e.Summary {
		b.WriteString(`<div class="entry-sub">` + esc(p) + `</div>`)
	}
	if len(e.Bullets) > 0 {
		b.WriteString(`<ul class="bullets">`)
		for _, it := range e.Bullets {
			b.WriteString(`<li>` + esc(it) + `</li>`)
		}
		b.WriteString(`</ul>`)
	}
	for _, d := range e.Details {
		b.WriteString(`<p class="entry-sub">` + esc(d) + `</p>`)
	}
}

func contactLine(r *Resume) string {
	parts := []string{}
	for _, v := range []string{r.Location, r.WorkAuthorization} {
		if strings.TrimSpace(v) != "" {
			parts = append(parts, v)
		}
	}
	parts = append(parts, r.Contacts...)
	parts = append(parts, r.Links...)
	for i := range parts {
		parts[i] = esc(parts[i])
	}
	return strings.Join(parts, " · ")
}

func isWideVisualSection(s Section) bool {
	if len(s.Entries) > 0 {
		return true
	}
	key := strings.ToLower(s.Type + " " + s.ID + " " + s.Title)
	return strings.Contains(key, "experience") || strings.Contains(key, "project") || strings.Contains(key, "education") ||
		strings.Contains(key, "certif") || strings.Contains(key, "license") || strings.Contains(key, "award")
}

func esc(s string) string { return html.EscapeString(strings.TrimSpace(s)) }

// writeSidebarSkills 深色侧栏里的技能：类别小标题 + 逐行文字（不用标签盒子，更印刷感）。
func writeSidebarSkills(b *strings.Builder, s Section) {
	writeRow := func(label, text string) {
		if label != "" {
			b.WriteString(`<div class="side-skill-label">` + esc(label) + `</div>`)
		}
		b.WriteString(`<div class="side-skill-text">` + esc(text) + `</div>`)
	}
	split := func(text string) (string, string, bool) {
		for _, sep := range []string{"：", ":"} {
			if i := strings.Index(text, sep); i > 0 && i <= 30 {
				return strings.TrimSpace(text[:i]), strings.TrimSpace(text[i+len(sep):]), true
			}
		}
		return "", text, false
	}
	if len(s.Groups) > 0 {
		for _, g := range s.Groups {
			for _, it := range g.Items {
				if lab, rest, ok := split(it); ok {
					writeRow(lab, rest)
				} else if g.Label != "" {
					writeRow(g.Label, it)
				} else {
					writeRow("", it)
				}
			}
		}
		return
	}
	for _, it := range s.Items {
		if lab, rest, ok := split(it); ok {
			writeRow(lab, rest)
		} else {
			writeRow("", it)
		}
	}
}
