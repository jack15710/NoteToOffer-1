package resumeexport

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"time"
)

// RenderDOCX 把结构化简历渲染成最小 OOXML 包（word/document.xml +
// [Content_Types].xml + rels + styles），可被 Word/LibreOffice 打开。
// 模板差异：页面边距、正文字体/字号、强调色、小节标题下边框、标题全大写。
func RenderDOCX(r *Resume, templateID string) ([]byte, error) {
	t := TemplateByID(templateID)
	doc := documentXML(r, t)
	styles := stylesXML(t)
	contentTypes := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/>
<Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/>
</Types>`
	rootRels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/>
</Relationships>`
	docRels := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>
</Relationships>`

	files := []struct{ name, body string }{
		{"[Content_Types].xml", contentTypes},
		{"_rels/.rels", rootRels},
		{"word/document.xml", doc},
		{"word/_rels/document.xml.rels", docRels},
		{"word/styles.xml", styles},
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mod := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, f := range files {
		h := &zip.FileHeader{Name: f.name, Method: zip.Deflate, Modified: mod}
		w, err := zw.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write([]byte(f.body)); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type paraStyle struct {
	sizeHalf  int
	color     string
	bold      bool
	font      string
	after     int
	line      int
	rule      int // 标题下边框（1/8 磅，0 = 无）
	ruleColor string
	bullet    bool
}

func paragraph(text string, st paraStyle) string {
	var b strings.Builder
	b.WriteString("<w:p><w:pPr>")
	if st.rule > 0 {
		fmt.Fprintf(&b, `<w:pBdr><w:bottom w:val="single" w:sz="%d" w:space="1" w:color="%s"/></w:pBdr>`, st.rule, st.ruleColor)
	}
	after := st.after
	if after <= 0 {
		after = 60
	}
	line := st.line
	if line <= 0 {
		line = 240
	}
	fmt.Fprintf(&b, `<w:spacing w:after="%d" w:line="%d" w:lineRule="auto"/>`, after, line)
	if st.bullet {
		b.WriteString(`<w:ind w:left="360" w:hanging="180"/>`)
	}
	b.WriteString(`</w:pPr><w:r><w:rPr>`)
	fmt.Fprintf(&b, `<w:rFonts w:ascii="%s" w:hAnsi="%s" w:eastAsia="Microsoft YaHei"/>`, st.font, st.font)
	if st.bold {
		b.WriteString("<w:b/>")
	}
	fmt.Fprintf(&b, `<w:color w:val="%s"/><w:sz w:val="%d"/><w:szCs w:val="%d"/>`, st.color, st.sizeHalf, st.sizeHalf)
	b.WriteString(`</w:rPr>`)
	b.WriteString(`<w:t xml:space="preserve">`)
	b.WriteString(xmlEscape(text))
	b.WriteString(`</w:t></w:r></w:p>`)
	return b.String()
}

func documentXML(r *Resume, t Template) string {
	ds := t.DOCX
	nameStyle := paraStyle{sizeHalf: ds.NameHalf, color: ds.NameHex, bold: true, font: ds.Font, after: 40}
	metaStyle := paraStyle{sizeHalf: ds.MetaHalf, color: "555555", font: ds.Font, after: 20}
	sectionStyle := paraStyle{sizeHalf: ds.SectionHalf, color: ds.AccentHex, bold: true, font: ds.Font, after: 80,
		rule: ds.RuleSize, ruleColor: ds.AccentHex}
	bodyStyle := paraStyle{sizeHalf: ds.BodyHalf, color: ds.BodyHex, font: ds.Font, after: ds.ParagraphAfter, line: ds.BodyLineSpacing}
	bulletStyle := bodyStyle
	bulletStyle.bullet = true
	bulletStyle.after = 20
	strongStyle := bodyStyle
	strongStyle.bold = true
	strongStyle.after = 20

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	b.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	if r.Name != "" {
		b.WriteString(paragraph(r.Name, nameStyle))
	}
	if r.Headline != "" {
		b.WriteString(paragraph(r.Headline, metaStyle))
	}
	if line := r.ContactLine(); line != "" {
		b.WriteString(paragraph(line, metaStyle))
	}
	// r45b：DOCX 缺失联系方式留占位（用户可在 Word 里填）；PDF 不渲染。
	if ds.Placeholders {
		if ph := r.DocxPlaceholderLine(); ph != "" {
			b.WriteString(paragraph(ph, metaStyle))
		}
	}
	for _, sec := range r.Sections {
		title := atsSectionTitle(sec)
		if title == "" {
			continue
		}
		if ds.CapsSections {
			title = strings.ToUpper(title)
		}
		b.WriteString(paragraph(title, sectionStyle))
		if len(sec.Groups) > 0 {
			for _, g := range sec.Groups {
				line := strings.Join(g.Items, ", ")
				if g.Label != "" {
					line = g.Label + ": " + line
				}
				b.WriteString(paragraph(line, bodyStyle))
			}
		}
		for _, e := range sec.Entries {
			title := strings.TrimSpace(strings.Join(nonEmpty(e.Role, e.Organization), " | "))
			if e.Institution != "" {
				title = e.Institution
			}
			if title != "" {
				b.WriteString(paragraph(title, strongStyle))
			}
			var meta string
			if e.Institution != "" && e.Credential != "" {
				meta = strings.Join(nonEmpty(e.Credential, e.Period), "  ·  ")
			} else {
				meta = strings.Join(nonEmpty(e.Period, e.Location), "  ·  ")
			}
			if meta != "" {
				b.WriteString(paragraph(meta, metaStyle))
			}
			for _, s := range e.Summary {
				b.WriteString(paragraph(s, bodyStyle))
			}
			for _, bu := range e.Bullets {
				b.WriteString(paragraph("- "+bu, bulletStyle))
			}
			for _, det := range e.Details {
				b.WriteString(paragraph("- "+det, bulletStyle))
			}
		}
		if len(sec.Items) > 0 {
			for _, it := range sec.Items {
				if sec.IsBulletList() {
					b.WriteString(paragraph("- "+it, bulletStyle))
				} else {
					b.WriteString(paragraph(it, bodyStyle))
				}
			}
		}
	}
	fmt.Fprintf(&b, `<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="%d" w:right="%d" w:bottom="%d" w:left="%d" w:header="720" w:footer="720" w:gutter="0"/></w:sectPr>`,
		ds.MarginTop, ds.MarginRight, ds.MarginBottom, ds.MarginLeft)
	b.WriteString(`</w:body></w:document>`)
	return b.String()
}

func stylesXML(t Template) string {
	ds := t.DOCX
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:styles xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">
<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="%s" w:hAnsi="%s" w:eastAsia="Microsoft YaHei"/><w:sz w:val="%d"/><w:szCs w:val="%d"/></w:rPr></w:rPrDefault>
<w:pPrDefault><w:pPr><w:spacing w:after="%d" w:line="%d" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults>
<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/><w:qFormat/></w:style>
</w:styles>`, ds.Font, ds.Font, ds.BodyHalf, ds.BodyHalf, ds.ParagraphAfter, ds.BodyLineSpacing)
}

// xmlEscape 转义 XML 文本（去掉 XML 1.0 不允许的控制字符）。
func xmlEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&apos;")
		case '\n':
			b.WriteString(" ")
		case '\r', '\t':
			b.WriteString(" ")
		default:
			if r < 32 {
				continue
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}
