// visual_print.go — r125：把打印引擎的三套新模板接进视觉渲染器（App 模板列表）。
//
// 背景：onekey/config/print-templates/{modern_split,minimal_rule,timeline_dots}.* 是
// 分页打印版，DOM 固定为 .pg/.hdr/.rail/.main/.sec/.entry/.e-*/...（由 printdom.go 生成，
// 靠 --pw/--ph 和 1–2 页装页）。视觉渲染器走的是另一条流式 DOM：
// .page > header + .section/.entry/.entry-*/.tags，@page 由 RenderVisualHTML 统一给 14mm。
// 两套 class 没有交集，直接套用 print CSS 会整段失效，所以这里按视觉 DOM 重写**等价样式**
// （同一套设计语言：报头、软色侧栏、大写追踪小节头 + 细线、时间轴圆点、圆角技能 chips）。
//
// 注册（visual.go）：
//
//	VisualTemplates() 追加 3 条 → allVisualTemplates() = 9 基础 + 4 变体 + 10 Kimi = 23；
//	NormalizeVisualTemplate / IsVisualTemplate 自动接纳这 3 个 id，未知 id 仍回退 classic_serif。
//
// 纪律：只输出 HTML + 内联 CSS；无脚本/图片/外链/外部字体；条目 break-inside: avoid。
package resumeexport

import (
	"fmt"
	"strings"
)

/* =====================================================================================
   共用小工具（只被本文件的 3 个视觉模板使用）
   ===================================================================================== */

// visualContactParts 把联系方式拆成逐条，顺序与 contactLine 一致
// （城市 → 工作许可 → 电话/邮箱 → 链接），便于侧栏逐行或右对齐分栏。
func visualContactParts(r *Resume) []string {
	out := make([]string, 0, 8)
	add := func(v string) {
		if t := strings.TrimSpace(v); t != "" {
			out = append(out, t)
		}
	}
	add(r.Location)
	add(r.WorkAuthorization)
	for _, c := range r.Contacts {
		add(c)
	}
	for _, l := range r.Links {
		add(l)
	}
	return out
}

// writeVBullets 列表型小节（highlights / awards / certifications）的点状列表。
func writeVBullets(b *strings.Builder, items []string) {
	written := 0
	for _, it := range items {
		if strings.TrimSpace(it) == "" {
			continue
		}
		if written == 0 {
			b.WriteString(`<ul class="bullets">`)
		}
		b.WriteString(`<li>` + esc(it) + `</li>`)
		written++
	}
	if written > 0 {
		b.WriteString(`</ul>`)
	}
}

// writeVParagraphs 段落型小节（summary / profile）。
func writeVParagraphs(b *strings.Builder, items []string) {
	for _, it := range items {
		if strings.TrimSpace(it) == "" {
			continue
		}
		b.WriteString(`<p>` + esc(it) + `</p>`)
	}
}

// writeVEntries 经历/项目/教育条目：沿用视觉渲染器的 .entry + writeEntry（三段式头）。
func writeVEntries(b *strings.Builder, entries []Entry) {
	for _, e := range entries {
		b.WriteString(`<div class="entry">`)
		writeEntry(b, e)
		b.WriteString(`</div>`)
	}
}

// writeVSkillRows 技能按「类别 + 值」逐行（minimal_rule 的紧凑列表 / modern_split 的侧栏）。
func writeVSkillRows(b *strings.Builder, rowClass, lblClass, valClass string, s Section) {
	if len(s.Groups) == 0 {
		for _, it := range s.Items {
			if strings.TrimSpace(it) == "" {
				continue
			}
			b.WriteString(`<div class="` + rowClass + `">` + esc(it) + `</div>`)
		}
		return
	}
	for _, g := range s.Groups {
		if len(g.Items) == 0 {
			continue
		}
		b.WriteString(`<div class="` + rowClass + `">`)
		if g.Label != "" {
			b.WriteString(`<span class="` + lblClass + `">` + esc(g.Label) + `</span>`)
		}
		b.WriteString(`<span class="` + valClass + `">` + esc(strings.Join(g.Items, ", ")) + `</span>`)
		b.WriteString(`</div>`)
	}
}

// writeVEntrySplit modern_split 的两段式条目头：公司 + 日期一行，职位第二行。
func writeVEntrySplit(b *strings.Builder, e Entry) {
	org := strings.TrimSpace(e.Organization)
	if org == "" {
		org = strings.TrimSpace(e.Institution)
	}
	role := strings.TrimSpace(e.Role)
	if role == "" {
		role = strings.TrimSpace(e.Credential)
	}
	b.WriteString(`<div class="entry-head">`)
	if org != "" {
		b.WriteString(`<span class="entry-org">` + esc(org) + `</span>`)
	}
	meta := make([]string, 0, 2)
	if p := strings.TrimSpace(e.Period); p != "" {
		meta = append(meta, p)
	}
	if l := strings.TrimSpace(e.Location); l != "" {
		meta = append(meta, l)
	}
	if len(meta) > 0 {
		b.WriteString(`<span class="entry-meta">` + esc(strings.Join(meta, " · ")) + `</span>`)
	}
	if role != "" {
		b.WriteString(`<span class="entry-role">` + esc(role) + `</span>`)
	}
	b.WriteString(`</div>`)
	writeEntryBody(b, e)
}

/* =====================================================================================
   modern_split — 通栏报头 + 30% 软色侧栏 | 主栏
   ===================================================================================== */

func writeModernSplit(b *strings.Builder, r *Resume, secs visualSections) {
	b.WriteString(`<header class="ms-head"><h1>` + esc(r.Name) + `</h1>`)
	if r.Headline != "" {
		b.WriteString(`<div class="headline">` + esc(r.Headline) + `</div>`)
	}
	b.WriteString(`</header>`)

	b.WriteString(`<div class="ms-split"><aside class="ms-rail">`)
	if parts := visualContactParts(r); len(parts) > 0 {
		b.WriteString(`<div class="ms-label">Contact</div><div class="ms-contact">`)
		for _, p := range parts {
			b.WriteString(`<span class="ms-c">` + esc(p) + `</span>`)
		}
		b.WriteString(`</div>`)
	}
	if len(secs.skills) > 0 {
		b.WriteString(`<div class="ms-label">Skills</div>`)
		for _, s := range secs.skills {
			writeVSkillRows(b, "ms-rail-skill", "ms-lbl", "ms-val", s)
		}
	}
	if len(secs.education) > 0 {
		b.WriteString(`<div class="ms-label">Education</div>`)
		for _, s := range secs.education {
			for _, e := range s.Entries {
				writeVMSRailEntry(b, e)
			}
			for _, it := range s.Items {
				if strings.TrimSpace(it) != "" {
					b.WriteString(`<div class="ms-edu"><span class="ms-edu-meta">` + esc(it) + `</span></div>`)
				}
			}
		}
	}
	b.WriteString(`</aside><main class="ms-main">`)

	idx := 0
	write := func(list []Section, bullets bool) {
		for _, s := range list {
			idx++
			writeVMSMainSection(b, s, idx, bullets)
		}
	}
	write(secs.summary, false)
	write(secs.other, true)
	write(secs.experience, false)
	write(secs.projects, false)
	write(secs.certifications, true)
	b.WriteString(`</main></div>`)
}

func writeVMSRailEntry(b *strings.Builder, e Entry) {
	org := strings.TrimSpace(e.Organization)
	if org == "" {
		org = strings.TrimSpace(e.Institution)
	}
	cred := strings.TrimSpace(e.Role)
	if cred == "" {
		cred = strings.TrimSpace(e.Credential)
	}
	meta := make([]string, 0, 2)
	if p := strings.TrimSpace(e.Period); p != "" {
		meta = append(meta, p)
	}
	if l := strings.TrimSpace(e.Location); l != "" {
		meta = append(meta, l)
	}
	if org == "" && cred == "" && len(meta) == 0 {
		return
	}
	b.WriteString(`<div class="ms-edu">`)
	if org != "" {
		b.WriteString(`<div class="ms-edu-org">` + esc(org) + `</div>`)
	}
	if cred != "" {
		b.WriteString(`<div class="ms-edu-meta">` + esc(cred) + `</div>`)
	}
	if len(meta) > 0 {
		b.WriteString(`<div class="ms-edu-meta">` + esc(strings.Join(meta, " · ")) + `</div>`)
	}
	b.WriteString(`</div>`)
}

// writeVMSMainSection 主栏小节：细线在上、大写标签、编号靠右（01 02 …）。
func writeVMSMainSection(b *strings.Builder, s Section, idx int, bullets bool) {
	b.WriteString(`<section class="section">`)
	b.WriteString(`<h2 class="section-title"><span class="ms-l">` + esc(s.DisplayTitle()) + `</span>`)
	b.WriteString(`<span class="ms-num">` + fmt.Sprintf("%02d", idx) + `</span></h2>`)
	if bullets {
		writeVBullets(b, s.Items)
	} else {
		writeVParagraphs(b, s.Items)
	}
	if len(s.Groups) > 0 || hasVisualSkillKey(s) {
		writeVSkillRows(b, "ms-rail-skill", "ms-lbl", "ms-val", s)
	}
	for _, e := range s.Entries {
		b.WriteString(`<div class="entry">`)
		writeVEntrySplit(b, e)
		b.WriteString(`</div>`)
	}
	b.WriteString(`</section>`)
}

/* =====================================================================================
   minimal_rule — 单栏、极简、细线
   ===================================================================================== */

func writeMinimalRule(b *strings.Builder, r *Resume, secs visualSections) {
	b.WriteString(`<header class="mr-head"><h1>` + esc(r.Name) + `</h1>`)
	if r.Headline != "" {
		b.WriteString(`<div class="headline">` + esc(r.Headline) + `</div>`)
	}
	if c := contactLine(r); c != "" {
		b.WriteString(`<div class="contact">` + c + `</div>`)
	}
	b.WriteString(`</header>`)

	write := func(list []Section, kind string) {
		for _, s := range list {
			b.WriteString(`<section class="section">`)
			b.WriteString(`<h2 class="section-title">` + esc(s.DisplayTitle()) + `</h2>`)
			switch kind {
			case "paragraphs":
				writeVParagraphs(b, s.Items)
			case "bullets":
				writeVBullets(b, s.Items)
			case "skills":
				writeVSkillRows(b, "mr-skill", "mr-lbl", "mr-val", s)
			}
			writeVEntries(b, s.Entries)
			b.WriteString(`</section>`)
		}
	}
	write(secs.summary, "paragraphs")
	write(secs.other, "bullets")
	write(secs.experience, "")
	write(secs.projects, "")
	write(secs.skills, "skills")
	write(secs.education, "")
	write(secs.certifications, "bullets")
}

/* =====================================================================================
   timeline_dots — 报头左右分栏、小节圆点、经历时间轴 + 技能 chips
   ===================================================================================== */

func writeTimelineDots(b *strings.Builder, r *Resume, secs visualSections) {
	b.WriteString(`<header class="td-head"><div class="td-id"><h1>` + esc(r.Name) + `</h1>`)
	if r.Headline != "" {
		b.WriteString(`<div class="headline">` + esc(r.Headline) + `</div>`)
	}
	b.WriteString(`</div>`)
	if parts := visualContactParts(r); len(parts) > 0 {
		b.WriteString(`<div class="contact">`)
		for _, part := range parts {
			b.WriteString(`<span class="td-c">` + esc(part) + `</span>`)
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`</header>`)

	write := func(list []Section, kind string) {
		for _, s := range list {
			b.WriteString(`<section class="section">`)
			b.WriteString(`<h2 class="section-title">` + esc(s.DisplayTitle()) + `</h2>`)
			switch kind {
			case "paragraphs":
				writeVParagraphs(b, s.Items)
			case "bullets":
				writeVBullets(b, s.Items)
			case "skills":
				writeSkills(b, s)
			}
			if len(s.Entries) > 0 {
				b.WriteString(`<div class="td-items">`)
				writeVEntries(b, s.Entries)
				b.WriteString(`</div>`)
			}
			b.WriteString(`</section>`)
		}
	}
	write(secs.summary, "paragraphs")
	write(secs.other, "bullets")
	write(secs.experience, "")
	write(secs.projects, "")
	write(secs.skills, "skills")
	write(secs.education, "")
	write(secs.certifications, "bullets")
}

// hasVisualSkillKey 小节是否技能类（视觉 DOM 里没有 data-type，只能看 id/type/title）。
func hasVisualSkillKey(s Section) bool {
	key := strings.ToLower(s.Type + " " + s.ID + " " + s.Title)
	return strings.Contains(key, "skill")
}

/* =====================================================================================
   CSS（全部作用域在 .tpl-<id> 下；色板与 print-template JSON 一致）
   ===================================================================================== */

const visualModernSplitCSS = `
.tpl-modern_split{--accent:#12525E;--ink:#10242A;--muted:#5A7076;--line:#CBDDE1;--soft:#EDF5F6;font-family:"Helvetica Neue",Helvetica,Arial,"Noto Sans SC","PingFang SC","Hiragino Sans GB",sans-serif;color:var(--ink)}
.tpl-modern_split h1{font-size:32pt;line-height:1.02;font-weight:700;letter-spacing:-.03em;color:var(--ink)}
.tpl-modern_split .ms-head .headline{font-size:9pt;line-height:1.3;letter-spacing:.15em;text-transform:uppercase;color:var(--muted);margin-top:7px;font-weight:600}
.tpl-modern_split .ms-head::after{content:"";display:block;width:22mm;height:3px;background:var(--accent);margin-top:11px}
.tpl-modern_split .ms-split{display:grid;grid-template-columns:30% 1fr;align-items:stretch;margin-top:4mm}
.tpl-modern_split .ms-rail{background:var(--soft);padding:14px 13px 20px}
.tpl-modern_split .ms-main{padding:1px 0 0 18px;min-width:0}
.tpl-modern_split .ms-label{font-size:8pt;line-height:1.3;font-weight:700;letter-spacing:.18em;text-transform:uppercase;color:var(--accent);border-top:1px solid #C3DADF;padding-top:5px;margin:0 0 8px}
.tpl-modern_split .ms-label:not(:first-child){margin-top:16px}
.tpl-modern_split .ms-c{display:block;font-size:8.5pt;line-height:1.55;color:var(--ink);overflow-wrap:anywhere}
.tpl-modern_split .ms-rail-skill{margin:0 0 7px;font-size:8.6pt;line-height:1.42;color:var(--ink);overflow-wrap:anywhere}
.tpl-modern_split .ms-rail-skill:last-child{margin-bottom:0}
.tpl-modern_split .ms-rail-skill .ms-lbl{font-size:8pt;font-weight:700;letter-spacing:.05em;text-transform:uppercase;color:var(--accent);margin-right:3px}
.tpl-modern_split .ms-edu{margin:0 0 9px}
.tpl-modern_split .ms-edu:last-child{margin-bottom:0}
.tpl-modern_split .ms-edu-org{font-size:8.8pt;line-height:1.3;font-weight:700;color:var(--ink)}
.tpl-modern_split .ms-edu-meta{font-size:8.3pt;line-height:1.4;color:var(--muted)}
.tpl-modern_split .section{margin:0 0 15px}
.tpl-modern_split .section:last-child{margin-bottom:0}
.tpl-modern_split .section-title{display:flex;align-items:baseline;gap:8px;border:0;border-top:1px solid var(--line);padding:5px 0 0;margin:0 0 7px;font-size:9pt;line-height:1.3;letter-spacing:.15em;text-transform:uppercase;color:var(--ink);font-weight:700}
.tpl-modern_split .section-title::before{content:none}
.tpl-modern_split .ms-num{margin-left:auto;font-size:7.9pt;line-height:1;font-weight:500;letter-spacing:.05em;color:var(--accent)}
.tpl-modern_split .entry{margin:0 0 11px}
.tpl-modern_split .entry:last-child{margin-bottom:0}
.tpl-modern_split .entry-head{display:flex;flex-wrap:wrap;align-items:baseline;gap:0 10px;justify-content:flex-start}
.tpl-modern_split .entry-org{order:1;font-size:10.6pt;line-height:1.28;font-weight:700;color:var(--ink)}
.tpl-modern_split .entry-meta{order:2;margin-left:auto;max-width:48%;font-size:8.3pt;line-height:1.3;text-align:right;color:var(--muted);white-space:normal}
.tpl-modern_split .entry-role{order:3;flex:1 0 100%;margin-top:1px;font-size:9.6pt;line-height:1.32;font-weight:500;color:var(--accent)}
.tpl-modern_split .entry-sub{font-size:9.2pt;line-height:1.45;color:var(--ink);margin:2px 0 0}
.tpl-modern_split .section>p{font-size:9.3pt;line-height:1.5;margin:0 0 4px;color:var(--ink)}
.tpl-modern_split .bullets{margin:2px 0 0}
.tpl-modern_split .bullets li{padding-left:11px;margin:0 0 3px;font-size:9.2pt;line-height:1.4;color:var(--ink)}
.tpl-modern_split .bullets li::before{width:4px;height:4px;border-radius:50%;background:var(--accent);top:.62em;opacity:1}
`

const visualMinimalRuleCSS = `
.tpl-minimal_rule{--accent:#4C5B6A;--ink:#191B1D;--muted:#70767C;--line:#DEE0E2;--soft:#F6F6F4;font-family:"Helvetica Neue",Helvetica,Arial,"Noto Sans SC","PingFang SC","Hiragino Sans GB",sans-serif;color:var(--ink)}
.tpl-minimal_rule h1{font-size:34pt;line-height:1.02;font-weight:500;letter-spacing:-.018em;color:var(--ink)}
.tpl-minimal_rule .mr-head{border-bottom:1.2pt solid var(--ink);padding-bottom:11px;margin-bottom:18px}
.tpl-minimal_rule .mr-head .headline{font-size:9.4pt;line-height:1.3;letter-spacing:.13em;text-transform:uppercase;color:var(--accent);margin-top:8px;font-weight:500}
.tpl-minimal_rule .mr-head .contact{font-size:8.5pt;line-height:1.6;color:var(--muted);margin-top:8px}
.tpl-minimal_rule .section{margin:0 0 19px}
.tpl-minimal_rule .section:last-child{margin-bottom:0}
.tpl-minimal_rule .section-title{display:flex;align-items:baseline;gap:12px;border:0;margin:0 0 8px;padding:0;font-size:8.8pt;line-height:1.3;letter-spacing:.24em;text-transform:uppercase;color:var(--ink);font-weight:600}
.tpl-minimal_rule .section-title::before{content:none}
.tpl-minimal_rule .section-title::after{content:"";flex:1 1 auto;height:1px;background:var(--line);transform:translateY(-2px)}
.tpl-minimal_rule .section>p{font-size:9.6pt;line-height:1.62;margin:0 0 4px;color:var(--ink)}
.tpl-minimal_rule .entry{margin:0 0 12px}
.tpl-minimal_rule .entry:last-child{margin-bottom:0}
.tpl-minimal_rule .entry-head{display:flex;align-items:baseline;gap:10px;justify-content:space-between}
.tpl-minimal_rule .entry-head>div{min-width:0}
.tpl-minimal_rule .entry-org{font-size:10.4pt;line-height:1.3;font-weight:600;color:var(--ink)}
.tpl-minimal_rule .entry-role{font-size:9.4pt;line-height:1.3;font-weight:400;color:var(--accent)}
.tpl-minimal_rule .entry-meta{flex:0 0 auto;max-width:46%;font-size:8.4pt;line-height:1.3;text-align:right;color:var(--muted)}
.tpl-minimal_rule .entry-sub{font-size:9.2pt;line-height:1.5;color:var(--muted)}
.tpl-minimal_rule .bullets{margin:2px 0 0}
.tpl-minimal_rule .bullets li{padding-left:11px;margin:0 0 3px;font-size:9.4pt;line-height:1.48;color:var(--ink)}
.tpl-minimal_rule .bullets li::before{width:3px;height:3px;border-radius:50%;background:var(--muted);top:.68em;opacity:1}
.tpl-minimal_rule .mr-skill{font-size:9.4pt;line-height:1.55;margin:0 0 3px;color:var(--ink)}
.tpl-minimal_rule .mr-skill .mr-lbl{font-weight:600;letter-spacing:.05em;text-transform:uppercase}
.tpl-minimal_rule .mr-skill .mr-lbl::after{content:"";display:inline-block;width:11px;height:1px;background:var(--line);margin:0 8px;vertical-align:.28em}
.tpl-minimal_rule .mr-skill .mr-val{color:var(--muted)}
`

const visualTimelineDotsCSS = `
.tpl-timeline_dots{--accent:#9C4A33;--ink:#1C1512;--muted:#6F605A;--line:#E2D2CA;--soft:#FAF3EF;font-family:"Helvetica Neue",Helvetica,Arial,"Noto Sans SC","PingFang SC","Hiragino Sans GB",sans-serif;color:var(--ink)}
.tpl-timeline_dots h1{font-size:28pt;line-height:1;font-weight:700;letter-spacing:-.025em;text-transform:uppercase;color:var(--ink)}
.tpl-timeline_dots .td-head{display:grid;grid-template-columns:1fr auto;gap:14px;align-items:start;border-bottom:1px solid var(--line);padding-bottom:10px;margin-bottom:16px}
.tpl-timeline_dots .td-head .headline{font-size:9.6pt;line-height:1.3;color:var(--accent);margin-top:5px;font-weight:500}
.tpl-timeline_dots .td-head .contact{font-size:8.4pt;line-height:1.55;text-align:right;color:var(--muted);max-width:66mm;min-width:0}
.tpl-timeline_dots .td-c{display:block}
.tpl-timeline_dots .section{margin:0 0 17px}
.tpl-timeline_dots .section:last-child{margin-bottom:0}
.tpl-timeline_dots .section-title{display:flex;align-items:center;gap:9px;border:0;margin:0 0 9px;padding:0;font-size:9pt;line-height:1.3;letter-spacing:.15em;text-transform:uppercase;color:var(--ink);font-weight:700}
.tpl-timeline_dots .section-title::before{content:"";display:block;flex:0 0 auto;width:7px;height:7px;margin:0;border-radius:50%;background:var(--accent);font-size:0;opacity:1;vertical-align:middle}
.tpl-timeline_dots .section-title::after{content:"";flex:1 1 auto;height:1px;background:var(--line)}
.tpl-timeline_dots .td-items{border-left:1px solid #D9C4B9;margin-left:3px;padding-left:15px}
.tpl-timeline_dots .td-items .entry{position:relative;margin:0 0 13px}
.tpl-timeline_dots .td-items .entry:last-child{margin-bottom:0}
.tpl-timeline_dots .td-items .entry::before{content:"";position:absolute;left:-19.5px;top:3.5pt;width:7px;height:7px;border-radius:50%;background:#fff;border:1.5px solid var(--accent)}
.tpl-timeline_dots .td-items .entry:first-child::before{background:var(--accent)}
.tpl-timeline_dots .entry-head{display:flex;align-items:baseline;gap:10px;justify-content:space-between}
.tpl-timeline_dots .entry-head>div{min-width:0}
.tpl-timeline_dots .entry-org{font-size:10.4pt;line-height:1.3;font-weight:700;color:var(--ink)}
.tpl-timeline_dots .entry-role{font-size:9.4pt;line-height:1.3;font-weight:400;color:var(--accent)}
.tpl-timeline_dots .entry-meta{flex:0 0 auto;max-width:46%;font-size:8.4pt;line-height:1.3;text-align:right;color:var(--muted)}
.tpl-timeline_dots .entry-sub{font-size:9.2pt;line-height:1.45;color:var(--ink)}
.tpl-timeline_dots .bullets{margin:2px 0 0}
.tpl-timeline_dots .bullets li{padding-left:10px;margin:0 0 3px;font-size:9.2pt;line-height:1.4;color:var(--ink)}
.tpl-timeline_dots .bullets li::before{width:6px;height:1px;border-radius:0;background:#D9C4B9;top:.66em;opacity:1}
.tpl-timeline_dots .tags{gap:4px;margin:2px 0 0}
.tpl-timeline_dots .tag{background:var(--soft);border:1px solid var(--line);border-radius:3px;color:var(--ink);font-size:8.6pt;line-height:1.4;padding:2px 7px}
.tpl-timeline_dots .skill-group{margin:0 0 7px}
.tpl-timeline_dots .skill-group:last-child{margin-bottom:0}
.tpl-timeline_dots .skill-label{font-size:8.4pt;line-height:1.3;font-weight:700;letter-spacing:.05em;text-transform:uppercase;color:var(--accent);margin-bottom:4px}
`
