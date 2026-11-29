package resumeexport

import (
	"fmt"
	"strings"

	"pivotpath/server/internal/pdfdoc"
)

// RenderPDF 把结构化简历渲染成英文 PDF（模板差异：字号/边距/标题线/颜色）。
// 空简历也会返回一页可打开的 PDF（标题行 + 提示），不会产出 0 字节文件。
func RenderPDF(r *Resume, templateID string) []byte {
	return buildPDFDoc(r, TemplateByID(templateID)).Bytes()
}

// buildPDFDoc 按模板样式组装 PDF 文档（RenderPDF 与自适应排版共用）。
// atsSectionTitle 把章节名归一到 ATS 认可的常用词。
// ATS 解析器只认 Experience / Education / Skills / Certifications / Projects / Awards / Summary，
// "Career Journey"、"About Me"、"职业概览" 这类标题会被归错类或直接丢弃。
// 打印版（visual/printdom）保留用户标题；只有 ATS 的 PDF / DOCX 走这里。
func atsSectionTitle(sec Section) string {
	key := strings.ToLower(strings.TrimSpace(sec.Type + " " + sec.ID + " " + sec.Title))
	switch {
	case strings.Contains(key, "skill"):
		return "Skills"
	case strings.Contains(key, "certif") || strings.Contains(key, "license"):
		return "Certifications"
	case strings.Contains(key, "award") || strings.Contains(key, "honor"):
		return "Awards"
	case strings.Contains(key, "project"):
		return "Projects"
	case strings.Contains(key, "education") || strings.Contains(key, "academic"):
		return "Education"
	case strings.Contains(key, "experience") || strings.Contains(key, "employment") || strings.Contains(key, "work"):
		return "Experience"
	case strings.Contains(key, "leader") || strings.Contains(key, "activit") || strings.Contains(key, "involve") || strings.Contains(key, "volunteer"):
		return "Leadership"
	case strings.Contains(key, "summary") || strings.Contains(key, "profile") || strings.Contains(key, "objective") || strings.Contains(key, "about"):
		return "Summary"
	case strings.Contains(key, "highlight") || strings.Contains(key, "achiev") || strings.Contains(key, "result"):
		return "Highlights"
	}
	return sec.DisplayTitle()
}

func buildPDFDoc(r *Resume, t Template) *pdfdoc.Doc {
	d := pdfdoc.NewStyled("", t.PDF)
	writeHeaderPDF(d, r)
	for i, sec := range r.Sections {
		title := atsSectionTitle(sec)
		if title == "" {
			continue
		}
		if t.DOCX.CapsSections {
			title = strings.ToUpper(title)
		}
		if t.PDF.SectionNumber {
			title = fmt.Sprintf("%02d  %s", i+1, title)
		}
		d.Section(title)
		writeSectionPDF(d, sec)
	}
	if r.Name == "" && len(r.Sections) == 0 {
		d.Paragraph("This resume export contains no content yet.")
	}
	return d
}

// buildPDFDocWithStyle 自适应排版：用改过的 Style 重建同一份内容。
func buildPDFDocWithStyle(r *Resume, t Template, st pdfdoc.Style) *pdfdoc.Doc {
	t.PDF = st
	return buildPDFDoc(r, t)
}

func writeHeaderPDF(d *pdfdoc.Doc, r *Resume) {
	if name := strings.TrimSpace(r.Name); name != "" {
		d.Name(name)
	}
	if hl := strings.TrimSpace(r.Headline); hl != "" {
		d.Meta(hl)
	}
	if line := r.ContactLine(); line != "" {
		d.Meta(line)
	}
	d.Gap(4)
	if d.Style().HeaderRule {
		d.Rule()
	}
}

func writeSectionPDF(d *pdfdoc.Doc, sec Section) {
	if len(sec.Groups) > 0 {
		isSkills := strings.EqualFold(strings.TrimSpace(sec.Type), "skills")
		for _, g := range sec.Groups {
			if isSkills {
				// r114：技能槽实际把「类别：条目」放在 items 里 → 每类一行、标签假粗。
				for _, it := range g.Items {
					if label, rest, ok := splitSkillLabel(it); ok {
						d.Labeled(label+"：", rest)
						continue
					}
					// 无标签的技能续项：缩进 2em（与标签后的文字对齐）。
					d.IndentedEm(it, 2.0)
				}
				continue
			}
			line := strings.Join(g.Items, ", ")
			if g.Label != "" {
				d.Labeled(g.Label+"：", line)
			} else {
				d.Paragraph(line)
			}
		}
	}
	for _, e := range sec.Entries {
		writeEntryPDF(d, sec, e)
	}
	if len(sec.Items) > 0 {
		if sec.IsBulletList() {
			for _, it := range sec.Items {
				d.Bullet(it)
			}
		} else {
			isSkills := strings.EqualFold(strings.TrimSpace(sec.Type), "skills")
			for _, it := range sec.Items {
				// r114：技能类「类别：条目」按类别拆成多行，标签假粗 + 悬挂。
				if isSkills {
					if segs := splitSkillSegments(it); len(segs) > 0 {
						for _, sg := range segs {
							d.Labeled(sg.Label+"：", sg.Text)
						}
						continue
					}
				}
				if label, rest, ok := splitSkillLabel(it); ok {
					d.Labeled(label+"：", rest)
					continue
				}
				d.Paragraph(it)
			}
		}
	}
	d.Gap(2)
}

func writeEntryPDF(d *pdfdoc.Doc, sec Section, e Entry) {
	title := strings.TrimSpace(strings.Join(nonEmpty(e.Role, e.Organization), " | "))
	if title == "" {
		title = strings.TrimSpace(e.Institution)
	}
	if e.Institution != "" && e.Credential != "" {
		title = e.Institution
	}
	if title != "" {
		d.StrongKeep(title)
	}
	if e.Institution != "" && e.Credential != "" {
		meta := strings.TrimSpace(strings.Join(nonEmpty(e.Credential, e.Period), "  ·  "))
		if meta != "" {
			d.MetaIndent(meta)
		}
	} else {
		meta := strings.TrimSpace(strings.Join(nonEmpty(e.Period, e.Location), "  ·  "))
		if meta != "" {
			d.MetaIndent(meta)
		}
	}
	for _, s := range e.Summary {
		d.Paragraph(s)
	}
	for _, b := range e.Bullets {
		d.Bullet(b)
	}
	for _, det := range e.Details {
		d.Bullet(det)
	}
}

func nonEmpty(vals ...string) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// resumeHasCJK 简历里是否有中文（决定 PDF 是否整体使用 CJK 字体）。
func resumeHasCJK(r *Resume) bool {
	var b strings.Builder
	b.WriteString(r.Name)
	b.WriteString(r.Headline)
	for _, sec := range r.Sections {
		b.WriteString(sec.Title)
		for _, it := range sec.Items {
			b.WriteString(it)
		}
		for _, g := range sec.Groups {
			b.WriteString(g.Label)
			for _, it := range g.Items {
				b.WriteString(it)
			}
		}
		for _, e := range sec.Entries {
			b.WriteString(e.Organization)
			b.WriteString(e.Role)
			for _, s := range e.Summary {
				b.WriteString(s)
			}
			for _, bl := range e.Bullets {
				b.WriteString(bl)
			}
		}
	}
	return hasCJKText(b.String())
}

func hasCJKText(s string) bool {
	for _, r := range s {
		if (r >= 0x2E80 && r <= 0x9FFF) || (r >= 0xF900 && r <= 0xFAFF) ||
			(r >= 0xFF00 && r <= 0xFFEF) || (r >= 0x3000 && r <= 0x303F) {
			return true
		}
	}
	return false
}

// splitSkillLabel 把「AI 产品战略：企业 AI 智能化战略规划，…」拆成标签 + 正文。
// 只接受短标签（≤12 字），避免误把正文句号当分隔。
func splitSkillLabel(s string) (label, rest string, ok bool) {
	for _, sep := range []string{"：", ":"} {
		if i := strings.Index(s, sep); i > 0 && i <= 24 {
			label = strings.TrimSpace(s[:i])
			rest = strings.TrimSpace(s[i+len(sep):])
			if label != "" && rest != "" {
				return label, rest, true
			}
		}
	}
	return "", "", false
}

type skillSeg struct{ Label, Text string }

// splitSkillSegments 把「L1：T1，L2：T2，L3：T3」拆成多段（每段一行）。
// 只在每个标签都很短（≤12 字）时启用，避免误拆正文里的冒号。
func splitSkillSegments(s string) []skillSeg {
	parts := strings.Split(strings.ReplaceAll(s, ":", "："), "：")
	if len(parts) < 2 {
		return nil
	}
	segs := make([]skillSeg, 0, len(parts)-1)
	for i := 0; i < len(parts)-1; i++ {
		orig := strings.TrimSpace(parts[i])
		label := orig
		if i > 0 {
			if end := lastSkillDelimEnd(orig); end > 0 {
				label = strings.TrimSpace(orig[end:])
			}
		}
		if label == "" || len([]rune(label)) > 12 {
			return nil
		}
		if i > 0 && len(segs) > 0 {
			prev := segs[len(segs)-1].Text
			prev = strings.TrimSuffix(prev, label)
			prev = strings.TrimRight(prev, "，,；; ")
			segs[len(segs)-1].Text = strings.TrimSpace(prev)
		}
		segs = append(segs, skillSeg{Label: label, Text: strings.TrimSpace(parts[i+1])})
	}
	return segs
}

// lastSkillDelimEnd 返回最后一个分隔符之后的字节下标（无则 0）。
func lastSkillDelimEnd(s string) int {
	best := 0
	for _, d := range []string{"，", ",", "；", ";", "。"} {
		if i := strings.LastIndex(s, d); i >= 0 && i+len(d) > best {
			best = i + len(d)
		}
	}
	return best
}
