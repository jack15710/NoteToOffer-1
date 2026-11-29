// Package pdfdoc 极简 PDF 生成器（仅 ASCII/拉丁文本，内置 Helvetica）。
//
// 用途：学校 Console 的「一页 PDF 报告」（09 §3.6 / 02 §C03，Console 语言=英文），
// 以及 v7.1 简历导出（r12：模板化字号/边距/标题线/颜色/自动分页）。
// 纪律：不做 Unicode/CJK 渲染——中文版导出走 iOS 现有 UIGraphicsPDFRenderer（已验证 CJK 字体）；
// 服务端只负责英文报告，避免为了 CJK 引入巨型字体子集化。拉丁扩展字符按 WinAnsiEncoding
// 输出（é/ü 等可被 pdftotext/PDFKit 正确回读），其余非拉丁字符替换为 '?'。
package pdfdoc

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// cjkFont 可选：嵌入的 CJK TrueType 字体（Noto Sans SC）。nil = 退回 STSong-Light。
var cjkFont *ttfFont

// LoadCJKFont 加载嵌入用 CJK 字体（路径不存在/解析失败时保持 nil，不影响启动）。
func LoadCJKFont(path string) error {
	f, err := loadTTF(path)
	if err != nil {
		return err
	}
	cjkFont = f
	return nil
}

// CJKFontLoaded 是否已加载嵌入字体。
func CJKFontLoaded() bool { return cjkFont != nil }

const (
	// 北美默认纸张：US Letter 8.5×11in = 612×792pt（A4 = 595×842pt，仅作参考）。
	// 所有版式计算（行宽/居中/页码/分页）都从这两个常量推导，不要另写魔法数字。
	pageW = 612.0 // Letter 宽（pt）
	pageH = 792.0 // Letter 高（pt）

	defaultMargin     = 48.0
	defaultLineGap    = 6.0
	defaultTitleSize  = 16.0
	defaultHeadSize   = 18.0
	defaultSection    = 12.5
	defaultBody       = 10.0
	defaultSmall      = 9.0
	defaultCharFactor = 0.5 // Helvetica 平均字宽 ≈ 0.5em
)

// RGB 颜色（0..1）。
type RGB struct{ R, G, B float64 }

// Black 黑色。
func Black() RGB { return RGB{} }

// Style 版式（零值字段在 normalized() 中补默认；模板只覆盖需要的项）。
type Style struct {
	Margin       float64 // 页面统一边距（兼容旧值；四边任一为 0 时回退到它）
	MarginTop    float64 // 上边距（0=用 Margin）
	MarginRight  float64 // 右边距（0=用 Margin）
	MarginBottom float64 // 下边距（0=用 Margin）
	MarginLeft   float64 // 左边距（0=用 Margin）
	Tracking     float64 // 字距（em；0=默认；印刷版常用 0.004–0.012）
	TitleSize    float64 // 文档标题字号
	HeadingSize  float64 // 一级标题字号
	SectionSize  float64 // 小节标题字号
	BodySize     float64 // 正文字号
	SmallSize    float64 // 辅助文字字号
	LineGap      float64 // 行间距（pt，0 表示无额外行距；LineHeight>0 时由 LineHeight 接管）
	LineHeight   float64 // 行高倍数（0=旧行为 size+LineGap；自适应最低 0.9）
	GapFactor    float64 // 段间距/标题线留白缩放（0/1=旧行为；自适应最低 0.4）
	CharWidth    float64 // 平均字宽系数（default 0.5）
	TitleColor   RGB
	HeadingColor RGB
	SectionColor RGB
	BodyColor    RGB
	MutedColor   RGB
	RuleColor    RGB
	RuleWidth    float64 // 分隔线宽（pt，default 0.5）
	SectionRule  bool    // 小节标题下自动画线（标题线）
	PageNumbers  bool    // 页脚 "Page i of n"
	// r113：版式层级（内容缩进 / 项目符号悬挂缩进 / 章节前后留白）。
	ContentIndent    float64 // 章节正文相对页边距的缩进（pt）
	BulletIndent     float64 // 项目符号额外的缩进（pt）
	SectionGapBefore float64 // 章节标题前留白（pt）
	SectionGapAfter  float64 // 章节标题/分隔线后留白（pt）
	EntryGap         float64 // 经历条目标题前留白（pt）
	SectionNumber    bool    // 章节标题前加 01/02 编号（打印版/设计版常用）
	HeaderRule       bool    // 抬头（姓名/联系方式）下画一条强调色细线（打印版）
	FooterSize       float64 // 页脚字号（default 8）
	FooterColor      RGB
}

// DefaultStyle 与历史版本一致的默认版式。
func DefaultStyle() Style {
	return Style{
		Margin:      defaultMargin,
		TitleSize:   defaultTitleSize,
		HeadingSize: defaultHeadSize,
		SectionSize: defaultSection,
		BodySize:    defaultBody,
		SmallSize:   defaultSmall,
		LineGap:     defaultLineGap,
		CharWidth:   defaultCharFactor,
		RuleWidth:   0.5,
		FooterSize:  8,
		FooterColor: RGB{0.45, 0.45, 0.45},
	}
}

func (s Style) normalized() Style {
	if s.Margin <= 0 {
		s.Margin = defaultMargin
	}
	if s.MarginTop <= 0 {
		s.MarginTop = s.Margin
	}
	if s.MarginRight <= 0 {
		s.MarginRight = s.Margin
	}
	if s.MarginBottom <= 0 {
		s.MarginBottom = s.Margin
	}
	if s.MarginLeft <= 0 {
		s.MarginLeft = s.Margin
	}
	if s.TitleSize <= 0 {
		s.TitleSize = defaultTitleSize
	}
	if s.HeadingSize <= 0 {
		s.HeadingSize = defaultHeadSize
	}
	if s.SectionSize <= 0 {
		s.SectionSize = defaultSection
	}
	if s.BodySize <= 0 {
		s.BodySize = defaultBody
	}
	if s.SmallSize <= 0 {
		s.SmallSize = defaultSmall
	}
	if s.CharWidth <= 0 {
		s.CharWidth = defaultCharFactor
	}
	if s.GapFactor <= 0 {
		s.GapFactor = 1
	}
	if s.RuleWidth <= 0 {
		s.RuleWidth = 0.5
	}
	if s.FooterSize <= 0 {
		s.FooterSize = 8
	}
	if s.Margin > 120 {
		s.Margin = 120
	}
	// r113：版式层级默认值（模板未显式设置时也给出一致的缩进/留白）。
	if s.ContentIndent <= 0 {
		s.ContentIndent = 10
	}
	if s.BulletIndent <= 0 {
		s.BulletIndent = 4
	}
	if s.SectionGapBefore <= 0 {
		s.SectionGapBefore = 9
	}
	if s.SectionGapAfter <= 0 {
		s.SectionGapAfter = 10
	}
	if s.EntryGap <= 0 {
		s.EntryGap = 6
	}
	// 章节标题至少比正文大 22%，否则层级层级看不出来（旧模板 section≈body）。
	if s.SectionSize < s.BodySize*1.22 {
		s.SectionSize = s.BodySize * 1.26
	}
	return s
}

type op struct {
	font      float64
	text      string
	bold      bool
	gap       float64
	rule      bool
	color     RGB
	prefix    string
	ruleAfter bool
	keepNext  bool
	// r113：版式位置
	indent     float64 // 相对页边距的左缩进
	hanging    float64 // 续行额外缩进（项目符号悬挂）
	gapBefore  float64 // 本 op 之前留白
	gapAfter   float64 // 本 op 之后留白
	label      string  // 行内加粗标签（如「AI 产品战略：」）
	labelColor RGB
	lineH      float64 // 本 op 的行高倍数（0=沿用全局；姓名/章节/条目标题分级）
}

// Doc 一份 PDF 文档。
type Doc struct {
	Title string
	style Style
	ops   []op
	// UnicodeText 为 true 时所有文字都用 CJK Type0 字体渲染（中英混排风格统一）。
	UnicodeText bool
	// r117：嵌入字体用到的字形（layoutPages 期间收集）
	usedGlyphs map[uint16]bool
	gidRune    map[uint16]rune
}

// New 构造文档（默认版式）。
func New(title string) *Doc { return NewStyled(title, DefaultStyle()) }

// NewStyled 按指定版式构造文档。
func NewStyled(title string, st Style) *Doc {
	return &Doc{Title: title, style: st.normalized()}
}

// Style 当前版式（只读副本）。
func (d *Doc) Style() Style { return d.style }

// Heading 一级标题（18pt）。
func (d *Doc) Heading(s string) {
	d.ops = append(d.ops, op{font: d.style.HeadingSize, text: s, bold: true, gap: 14, color: d.style.HeadingColor})
}

// Sub 副标题/说明（9pt 灰）。
func (d *Doc) Sub(s string) {
	d.ops = append(d.ops, op{font: d.style.SmallSize, text: s, gap: 10, color: d.style.MutedColor})
}

// Section 小节标题（12.5pt；SectionRule 版式会在标题下画线）。
func (d *Doc) Section(s string) {
	d.ops = append(d.ops, op{
		font: d.style.SectionSize, text: s, bold: true, gap: 2, color: d.style.SectionColor,
		ruleAfter: d.style.SectionRule, keepNext: true, lineH: 1.10,
		gapBefore: d.style.SectionGapBefore, gapAfter: d.style.SectionGapAfter,
	})
}

// Name 简历姓名（标题字号 + 加粗，TitleColor）。
func (d *Doc) Name(s string) {
	d.ops = append(d.ops, op{font: d.style.TitleSize + 4, text: s, bold: true, gap: 2, color: d.style.TitleColor, lineH: 1.02})
}

// Meta 姓名下的一行（联系方式/职位；SmallSize + MutedColor）。
func (d *Doc) Meta(s string) {
	d.ops = append(d.ops, op{font: d.style.SmallSize, text: s, gap: 2, color: d.style.MutedColor})
}

// MetaIndent 条目下的辅助行（学历/任期），与正文同缩进。
func (d *Doc) MetaIndent(s string) {
	d.ops = append(d.ops, op{font: d.style.SmallSize, text: s, gap: 1, color: d.style.MutedColor,
		indent: d.style.ContentIndent})
}

// Strong 正文加粗（BodySize + BodyColor）。
func (d *Doc) Strong(s string) {
	d.ops = append(d.ops, op{font: d.style.BodySize, text: s, bold: true, gap: 1, color: d.style.BodyColor,
		indent: d.style.ContentIndent})
}

// StrongKeep 正文加粗 + 尽量与后续内容同页（避免经历条目标题落在页尾成为孤行）。
func (d *Doc) StrongKeep(s string) {
	d.ops = append(d.ops, op{font: d.style.BodySize, text: s, bold: true, gap: 1, color: d.style.BodyColor, keepNext: true,
		indent: d.style.ContentIndent, gapBefore: d.style.EntryGap, lineH: 1.08})
}

// IndentedEm 按 em 额外缩进的正文行（技能里无标签的续项用）。
func (d *Doc) IndentedEm(text string, em float64) {
	extra := d.style.BodySize * em
	d.ops = append(d.ops, op{font: d.style.BodySize, text: text, gap: 1, color: d.style.BodyColor,
		indent: d.style.ContentIndent + extra})
}

// Labeled 一行带加粗标签 + 正文（技能分类用；标签用强调色，续行与正文左对齐）。
func (d *Doc) Labeled(label, text string) {
	label = asciiLabelColon(label)
	d.ops = append(d.ops, op{
		font: d.style.BodySize, text: text, gap: 1, color: d.style.BodyColor,
		indent: d.style.ContentIndent, label: label, labelColor: d.style.SectionColor,
	})
}

// Paragraph 正文段落（BodySize，自动换行）。
func (d *Doc) Paragraph(s string) {
	d.ops = append(d.ops, op{font: d.style.BodySize, text: s, gap: 2, color: d.style.BodyColor,
		indent: d.style.ContentIndent})
}

// Bullet 正文项目符号（"- " 前缀，续行缩进对齐）。
func (d *Doc) Bullet(s string) {
	d.ops = append(d.ops, op{font: d.style.BodySize, text: s, gap: 1, color: d.style.BodyColor, prefix: "-  ",
		indent:  d.style.ContentIndent + d.style.BulletIndent,
		hanging: d.style.BulletIndent + d.style.BodySize*0.9})
}

// KV 一行键值。
func (d *Doc) KV(k, v string) {
	d.ops = append(d.ops, op{font: d.style.BodySize, text: padRight(k, 34) + " " + v, gap: 4, color: d.style.BodyColor})
}

// Line 普通一行。
func (d *Doc) Line(s string) {
	d.ops = append(d.ops, op{font: d.style.BodySize, text: s, gap: 4, color: d.style.BodyColor})
}

// Rule 分隔线。
func (d *Doc) Rule() { d.ops = append(d.ops, op{rule: true, gap: 8, color: d.style.RuleColor}) }

// Gap 垂直留白（pt）。
func (d *Doc) Gap(h float64) { d.ops = append(d.ops, op{gap: h}) }

// Table 简易两列表（key/value 对齐）。
func (d *Doc) Table(header []string, rows [][]string) {
	if len(header) > 0 {
		d.ops = append(d.ops, op{font: d.style.BodySize, text: strings.Join(padRow(header), "  "), bold: true, gap: 5, color: d.style.BodyColor})
	}
	for _, r := range rows {
		d.ops = append(d.ops, op{font: d.style.BodySize - 0.5, text: strings.Join(padRow(r), "  "), gap: 3, color: d.style.BodyColor})
	}
	d.ops = append(d.ops, op{gap: 6})
}

func padRow(cells []string) []string {
	out := make([]string, len(cells))
	for i, c := range cells {
		out[i] = padRight(c, 22)
	}
	return out
}

// padRight 按显示宽度补空格（不截断；换行由 wrap 处理）。
func padRight(s string, width int) string {
	n := utf8.RuneCountInString(s)
	if n < width {
		return s + strings.Repeat(" ", width-n)
	}
	return s
}

// layoutPages 只做排版（自动分页 + 可选页脚页码），供 Bytes/PageCount/Build 复用。
func (d *Doc) layoutPages() [][]byte {
	st := d.style
	if d.usedGlyphs == nil {
		d.usedGlyphs = map[uint16]bool{}
		d.gidRune = map[uint16]rune{}
	}
	var pages [][]byte
	var cur bytes.Buffer
	left := st.MarginLeft
	right := st.MarginRight
	top := st.MarginTop
	bottom := st.MarginBottom
	margin := left
	y := pageH - top
	firstOp := true
	newPage := func() {
		cur = bytes.Buffer{}
		y = pageH - top
	}
	flush := func() {
		pages = append(pages, append([]byte(nil), cur.Bytes()...))
	}
	newPage()
	if d.Title != "" {
		cur.WriteString(fmt.Sprintf("%s BT /F1 %.1f Tf %.1f %.1f Td (%s) Tj ET\n",
			fill(st.TitleColor), st.TitleSize, margin, y, pdfText(d.Title)))
		y -= st.TitleSize + 10
	}
	for _, o := range d.ops {
		gap := o.gap
		if gap > 0 {
			gap *= st.GapFactor
		}
		// r113：章节前的留白（标题前多留一点，层级更清楚）。
		if o.gapBefore > 0 {
			// r118：章节标题前留白也随 GapFactor 收（原来写死 9pt，正文收紧了它不动，
			// 导致"板块之间大片空白"压不下去）。下限 3pt 保住层级。
			gb := o.gapBefore * st.GapFactor
			if gb < 10 {
				gb = 10
			}
			y -= gb
		}
		if o.rule {
			if y < bottom+30 {
				flush()
				newPage()
			}
			cur.WriteString(ruleLine(st.RuleColor, st.RuleWidth, left, pageW-right, y))
			y -= gap
			continue
		}
		if o.text == "" && gap > 0 {
			y -= gap
			continue
		}
		size := o.font
		if size == 0 {
			size = st.BodySize
		}
		// r114：首个基线补偿——姓名画在 margin 上时，字身会顶出/贴边。
		if firstOp && size >= 18 {
			y -= size * 0.88
			firstOp = false
		}
		if o.keepNext && y < margin+50 {
			flush()
			newPage()
		}
		// r111：按**实际字宽**换行（CJK 一个字节位，英文约 0.52 em）。
		// 旧实现用固定字数（按 0.5em 估算），中文行会横向溢出被裁掉——内容看起来"少了"。
		// r113：正文缩进进章节（内容不贴着页边距），项目符号另有悬挂缩进。
		baseX := margin + o.indent
		usable := pageW - left - right - 8 - o.indent
		textX := baseX
		if o.label != "" {
			lw := 0.0
			for _, r := range o.label {
				lw += boldRuneWidth(r, size) + st.Tracking*size
			}
			// 标签也走 drawMixedLine；必须一起登记字形，否则标签里独有的汉字
			// 不会进字体子集/ToUnicode，视觉缺字且提取丢字（r118 修）。
			d.noteGlyphs(o.label)
			cur.WriteString(drawMixedLine(o.label, size, baseX, y, "/F2", o.labelColor, true, st.Tracking))
			textX = baseX + lw
			usable -= lw
		}
		prefix := o.prefix
		lines := wrapToWidth(o.text, size, usable, st.Tracking)
		lastBase := y
		for i, ln := range lines {
			if y < bottom+20 {
				flush()
				newPage()
			}
			font := "/F1"
			if o.bold {
				font = "/F2"
			}
			x := textX
			if i > 0 && o.label == "" {
				x += o.hanging
			}
			if prefix != "" && i == 0 {
				ln = prefix + ln
			}
			// 中英混排：ASCII 段用 Helvetica（窄），CJK 段用 Type0（宽），
			// 每段单独定位；否则 CJK 字体里的 ASCII 是全角，会出现 "A I" 这种稀疏排版与右侧溢出。
			d.noteGlyphs(ln)
			cur.WriteString(drawMixedLine(ln, size, x, y, font, o.color, o.bold, st.Tracking))
			lh := st.LineHeight
			if o.lineH > 0 {
				lh = o.lineH
			}
			if lh > 0 {
				y -= size * lh
			} else {
				y -= size + st.LineGap
			}
		}
		if gap > 0 {
			y -= gap
		}
		if o.ruleAfter {
			// r114：线画在标题基线下方 0.32em（贴着标题），正文从线下方 10pt 开始。
			ruleY := lastBase - size*0.32
			if ruleY < margin+30 {
				flush()
				newPage()
				ruleY = margin + 40
			}
			cur.WriteString(ruleLine(st.RuleColor, st.RuleWidth, left, pageW-right, ruleY))
			after := st.SectionGapAfter
			if o.gapAfter > 0 {
				after = o.gapAfter
			}
			// r118：标题线后留白同样随 GapFactor 收（下限 3.5pt）。
			after *= st.GapFactor
			if after < 6 {
				after = 6
			}
			y = ruleY - after
		}
	}
	flush()
	if st.PageNumbers && len(pages) > 0 {
		n := len(pages)
		for i := range pages {
			footer := fmt.Sprintf("Page %d of %d", i+1, n)
			if st.SectionNumber {
				footer = fmt.Sprintf("第 %d 页 / 共 %d 页", i+1, n)
			}
			w := 0.0
			for _, r := range footer {
				w += runeWidth(r, st.FooterSize)
			}
			x := (pageW - w) / 2
			if x < left {
				x = left
			}
			// 页码页脚同样用 drawMixedLine（中文版是「第 i 页 / 共 n 页」），
			// 字形也要登记，否则页脚里的独有汉字不进子集（r118 修）。
			d.noteGlyphs(footer)
			pages[i] = append(pages[i], []byte(drawMixedLine(footer, st.FooterSize, x, bottom/2, "/F1", st.FooterColor, false, st.Tracking))...)
		}
	}
	return pages
}

// Bytes 生成 PDF（自动分页 + 可选页脚页码）。
func (d *Doc) Bytes() []byte {
	pages := d.layoutPages()
	var emb *embeddedCJK
	if cjkFont != nil && len(d.usedGlyphs) > 0 {
		emb = buildEmbeddedCJK(d.usedGlyphs, d.gidRune)
	}
	return buildPDF(pages, emb)
}

// Build 返回 PDF 与实测页数（同一次排版，避免重复计算）。
func (d *Doc) Build() ([]byte, int) {
	pages := d.layoutPages()
	var emb *embeddedCJK
	if cjkFont != nil && len(d.usedGlyphs) > 0 {
		emb = buildEmbeddedCJK(d.usedGlyphs, d.gidRune)
	}
	return buildPDF(pages, emb), len(pages)
}

// PageCount 实测页数（只排版，不生成 PDF 字节）。
func (d *Doc) PageCount() int { return len(d.layoutPages()) }

func fill(c RGB) string { return fmt.Sprintf("%.3f %.3f %.3f rg", c.R, c.G, c.B) }

// stroke 描边颜色（假粗用；必须与填充同色，否则会沿用上一条线的灰色）。
func stroke(c RGB) string { return fmt.Sprintf("%.3f %.3f %.3f RG", c.R, c.G, c.B) }

func ruleLine(c RGB, width, x1, x2, y float64) string {
	return fmt.Sprintf("%.3f %.3f %.3f RG %.2f w %.1f %.1f m %.1f %.1f l S\n", c.R, c.G, c.B, width, x1, y, x2, y)
}

func maxChars(size float64, st Style) int {
	usable := pageW - 2*st.Margin
	n := int(usable / (size * st.CharWidth))
	if n < 40 {
		n = 40
	}
	return n
}

func wrap(s string, max int) []string {
	if max < 10 {
		max = 10
	}
	if s == "" {
		return []string{""}
	}
	words := strings.Split(s, " ")
	var lines []string
	var line string
	lineLen := 0
	appendLine := func() {
		lines = append(lines, line)
		line = ""
		lineLen = 0
	}
	for _, w := range words {
		// 超长单词（URL 等）硬切，避免横向溢出。
		for utf8.RuneCountInString(w) > max {
			r := []rune(w)
			head := string(r[:max])
			if lineLen > 0 {
				appendLine()
			}
			lines = append(lines, head)
			w = string(r[max:])
		}
		wl := utf8.RuneCountInString(w)
		if lineLen > 0 && lineLen+1+wl > max {
			appendLine()
		}
		if lineLen == 0 {
			line = w
			lineLen = wl
		} else {
			line += " " + w
			lineLen += 1 + wl
		}
	}
	lines = append(lines, line)
	if len(lines) == 0 {
		lines = []string{""}
	}
	// 避免末行只剩 1–3 个字的"孤字行"：从上一行挪几个字下来。
	if len(lines) >= 2 {
		last := []rune(lines[len(lines)-1])
		if len(last) < 4 {
			prev := []rune(lines[len(lines)-2])
			need := 4 - len(last)
			if need > len(prev)/2 {
				need = len(prev) / 2
			}
			if need > 0 {
				moved := prev[len(prev)-need:]
				lines[len(lines)-2] = strings.TrimRight(string(prev[:len(prev)-need]), " ")
				lines[len(lines)-1] = string(moved) + string(last)
			}
		}
	}
	return lines
}

// pdfText 转义 PDF 字面量字符串：
//   - ASCII 原样；
//   - 常见排版标点折成 ASCII（en dash/弯引号/省略号/项目符号）；
//   - Latin-1 区（0xA0-0xFF）按 WinAnsiEncoding 输出八进制转义（é/ü/ñ 等可回读）；
//   - 其余（CJK/emoji）替换为 '?'（英文交付物不出现乱码方块）。
func pdfText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteByte(' ')
		case r < 32:
			continue
		case r == '(':
			b.WriteString(`\(`)
		case r == ')':
			b.WriteString(`\)`)
		case r == '\\':
			b.WriteString(`\\`)
		case r < 127:
			b.WriteRune(r)
		case r == 0x2013 || r == 0x2011 || r == 0x2212:
			b.WriteByte('-')
		case r == 0x2014:
			b.WriteString("--")
		case r == 0x2018 || r == 0x2019 || r == 0x2032:
			b.WriteByte('\'')
		case r == 0x201C || r == 0x201D || r == 0x2033:
			b.WriteByte('"')
		case r == 0x2026:
			b.WriteString("...")
		case r == 0x2022 || r == 0x00B7 || r == 0x25CF:
			b.WriteByte('-')
		case r == 0x00A0 || r == 0x2009 || r == 0x202F:
			b.WriteByte(' ')
		case r == 0x00AD || r == 0x200B || r == 0xFEFF:
			continue
		case r >= 0xA0 && r <= 0xFF:
			fmt.Fprintf(&b, "\\%03o", r)
		default:
			b.WriteByte('?')
		}
	}
	return b.String()
}

// buildPDF 组装 PDF（经典 xref 表）。
func buildPDF(pages [][]byte, emb *embeddedCJK) []byte {
	var out bytes.Buffer
	write := func(s string) { out.WriteString(s) }
	write("%PDF-1.4\n")
	offsets := make([]int, 0, len(pages)+6)
	obj := func(body string) {
		offsets = append(offsets, out.Len())
		write(body)
	}
	objStream := func(num int, dictExtra string, data []byte) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n<< /Length %d%s >>\nstream\n", num, len(data), dictExtra)
		out.Write(data)
		write("\nendstream\nendobj\n")
	}
	// 1 Catalog, 2 Pages, 3 F1, 4 F2, 5 F3(Type0 CJK), 6 Descendant ; 每页 2 个对象（Page, Contents）
	nPages := len(pages)
	pageObjStart := 8
	if emb != nil {
		// 5 F3 / 6 CIDFont / 7 Descriptor / 8 FontFile2 / 9 CIDToGID / 10 ToUnicode
		pageObjStart = 11
	}
	// ToUnicode（F1/F2 单字节 WinAnsi；F3 嵌入字体时为 GID→Unicode）。
	tuF1 := pageObjStart + nPages*2
	tuF2 := tuF1 + 1
	tuF3 := tuF1 + 2
	obj("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	var kids strings.Builder
	for i := 0; i < nPages; i++ {
		fmt.Fprintf(&kids, "%d 0 R ", pageObjStart+i*2)
	}
	obj(fmt.Sprintf("2 0 obj\n<< /Type /Pages /Kids [%s] /Count %d >>\nendobj\n", strings.TrimSpace(kids.String()), nPages))
	obj(fmt.Sprintf("3 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding /ToUnicode %d 0 R >>\nendobj\n", tuF1))
	obj(fmt.Sprintf("4 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica-Bold /Encoding /WinAnsiEncoding /ToUnicode %d 0 R >>\nendobj\n", tuF2))
	if emb != nil {
		// r117：嵌入子集 CJK 字体（Noto Sans SC）——CID = 原 GID，CIDToGIDMap 映射到子集 GID。
		obj(fmt.Sprintf("5 0 obj\n<< /Type /Font /Subtype /Type0 /BaseFont /%s /Encoding /Identity-H /DescendantFonts [6 0 R] /ToUnicode 10 0 R >>\nendobj\n", emb.baseFont))
		obj(fmt.Sprintf("6 0 obj\n<< /Type /Font /Subtype /CIDFontType2 /BaseFont /%s /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor 7 0 R /CIDToGIDMap 9 0 R /DW 1000 /W [%s] >>\nendobj\n", emb.baseFont, emb.widthArray()))
		obj(fmt.Sprintf("7 0 obj\n<< /Type /FontDescriptor /FontName /%s /Flags 4 /FontBBox [-100 -250 1100 950] /ItalicAngle 0 /Ascent 880 /Descent -220 /CapHeight 700 /StemV 80 /FontFile2 8 0 R >>\nendobj\n", emb.baseFont))
		objStream(8, " /Filter /FlateDecode", emb.fontFile)
		objStream(9, " /Filter /FlateDecode", emb.cidToGID)
		objStream(10, "", emb.toUnicode)
	} else {
		// 标准 CJK 字体（无需嵌入）：STSong-Light + Adobe-GB1 + UCS-2 编码。
		obj("5 0 obj\n<< /Type /Font /Subtype /Type0 /BaseFont /STSong-Light /Encoding /UniGB-UCS2-H /DescendantFonts [6 0 R] >>\nendobj\n")
		obj("6 0 obj\n<< /Type /Font /Subtype /CIDFontType0 /BaseFont /STSong-Light /CIDSystemInfo << /Registry (Adobe) /Ordering (GB1) /Supplement 4 >> /FontDescriptor 7 0 R >>\nendobj\n")
		obj("7 0 obj\n<< /Type /FontDescriptor /FontName /STSong-Light /Flags 4 /FontBBox [-25 -254 1000 880] /ItalicAngle 0 /Ascent 880 /Descent -120 /CapHeight 880 /StemV 80 >>\nendobj\n")
	}
	for i, p := range pages {
		pageNum := pageObjStart + i*2
		contentNum := pageNum + 1
		obj(fmt.Sprintf("%d 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.0f %.0f] /Resources << /Font << /F1 3 0 R /F2 4 0 R /F3 5 0 R >> >> /Contents %d 0 R >>\nendobj\n",
			pageNum, pageW, pageH, contentNum))
		stream := string(p)
		obj(fmt.Sprintf("%d 0 obj\n<< /Length %d >>\nstream\n%sendstream\nendobj\n", contentNum, len(stream), stream))
	}
	// ToUnicode CMap 流（放在页对象之后）
	writeCMap := func(num int, body string) {
		obj(fmt.Sprintf("%d 0 obj\n<< /Length %d >>\nstream\n%sendstream\nendobj\n", num, len(body), body))
	}
	writeCMap(tuF1, singleByteToUnicodeCMap())
	writeCMap(tuF2, singleByteToUnicodeCMap())
	_ = tuF3
	xrefPos := out.Len()
	write(fmt.Sprintf("xref\n0 %d\n", len(offsets)+1))
	write("0000000000 65535 f \n")
	for _, off := range offsets {
		write(fmt.Sprintf("%010d 00000 n \n", off))
	}
	write(fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xrefPos))
	return out.Bytes()
}

// hasCJK 文本中是否有中日韩字符。
func hasCJK(s string) bool {
	for _, r := range s {
		if (r >= 0x2E80 && r <= 0x9FFF) || (r >= 0xF900 && r <= 0xFAFF) ||
			(r >= 0xFF00 && r <= 0xFFEF) || (r >= 0x3000 && r <= 0x303F) {
			return true
		}
	}
	return false
}

// glyphHex 嵌入字体时用 GID 编码，否则退回 UTF-16（STSong-Light + UniGB-UCS2-H）。
func glyphHex(s string) string {
	if cjkFont == nil {
		return utf16Hex(s)
	}
	var b strings.Builder
	for _, r := range s {
		g := cjkFont.glyphForRune(r)
		fmt.Fprintf(&b, "%04X", g)
	}
	return b.String()
}

// utf16Hex 把一行文本编码成 UTF-16BE 十六进制（PDF Type0 字体用 <...> 表示）。
func utf16Hex(s string) string {
	us := utf16.Encode([]rune(s))
	var b strings.Builder
	for _, u := range us {
		fmt.Fprintf(&b, "%04X", u)
	}
	return b.String()
}

// runeWidth 单字符近似宽度（em）。
func runeWidth(r rune, size float64) float64 {
	switch {
	case r < 128:
		return size * afmWidth(r)
	case (r >= 0x2E80 && r <= 0x9FFF) || (r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFF00 && r <= 0xFFEF) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xAC00 && r <= 0xD7AF) ||
		(r >= 0x2000 && r <= 0x206F):
		if cjkFont != nil {
			if g := cjkFont.glyphForRune(r); g != 0 {
				return size * float64(cjkFont.glyphWidth1000(g)) / 1000.0
			}
		}
		// 兜底：1.02em 估算
		return size * 1.02
	default:
		return size * 0.60
	}
}

// helveticaBoldWidths Helvetica-Bold 的 AFM 宽度（ASCII 32..126，em）。
// 粗体标签/条目名用 F2 实际绘制，定位必须用真实粗体宽度；用 F1 宽度会让长标签
// 压到后面的正文（英文技能标签 "Commercialisation" 曾与 "recommendation" 重叠）。
var helveticaBoldWidths = [95]float64{
	0.278, 0.333, 0.474, 0.556, 0.556, 0.889, 0.722, 0.238, 0.333, 0.333, 0.389, 0.584, 0.278, 0.333, 0.278, 0.278,
	0.556, 0.556, 0.556, 0.556, 0.556, 0.556, 0.556, 0.556, 0.556, 0.556, 0.333, 0.333, 0.584, 0.584, 0.584, 0.611,
	0.975, 0.722, 0.722, 0.722, 0.722, 0.667, 0.611, 0.778, 0.722, 0.278, 0.556, 0.722, 0.611, 0.833, 0.722, 0.778,
	0.667, 0.778, 0.722, 0.667, 0.611, 0.722, 0.667, 0.944, 0.667, 0.667, 0.611, 0.333, 0.278, 0.333, 0.584, 0.556,
	0.333, 0.556, 0.611, 0.556, 0.611, 0.556, 0.333, 0.611, 0.611, 0.278, 0.278, 0.556, 0.278, 0.889, 0.611, 0.611,
	0.611, 0.611, 0.389, 0.556, 0.333, 0.611, 0.556, 0.778, 0.556, 0.556, 0.500, 0.389, 0.280, 0.389, 0.584,
}

// boldRuneWidth 粗体 ASCII 的定位宽度；CJK 走真实字形宽度（假粗不改变步进）。
func boldRuneWidth(r rune, size float64) float64 {
	if r >= 32 && r < 127 {
		return size * helveticaBoldWidths[r-32]
	}
	return runeWidth(r, size)
}

// asciiLabelColon 纯英文标签用半角冒号：全角「：」的 1em 字宽会在英文单词后
// 留下大空隙，且 ATS 文本里读起来不自然；中文标签保持全角。
func asciiLabelColon(label string) string {
	if !strings.HasSuffix(label, "：") {
		return label
	}
	base := strings.TrimSuffix(label, "：")
	if hasCJK(base) {
		return label
	}
	// 半角冒号 + 空格：英文「Label: value」需要词间空隙，也避免提取成 LabelValue。
	return base + ": "
}

func runesWidth(rs []rune, size float64) float64 {
	w := 0.0
	for _, r := range rs {
		w += runeWidth(r, size)
	}
	return w
}

// wrapToWidth 按可用宽度换行；中文逐字断行，英文优先在空格处断开。
func wrapToWidth(text string, size, usable float64, tracking float64) []string {
	if text == "" {
		return []string{""}
	}
	if usable <= 0 {
		usable = pageW - 2*40
	}
	var lines []string
	var cur []rune
	curW := 0.0
	flush := func() {
		lines = append(lines, strings.TrimRight(string(cur), " "))
		cur = nil
		curW = 0
	}
	for _, r := range text {
		rw := runeWidth(r, size) + tracking*size
		if curW+rw > usable && len(cur) > 0 && isNoStartRune(r) {
			// 行首禁则：标点不另起一行，允许挂在当前行尾。
			cur = append(cur, r)
			curW += rw
			continue
		}
		if curW+rw > usable && len(cur) > 0 {
			// 英文单词：断点落在字母/数字中间时，整词换行（避免 "B/I" "PO/C" 这种劈词）。
			if isWordRune(r) && isWordRune(cur[len(cur)-1]) {
				j := len(cur)
				for j > 0 && isWordRune(cur[j-1]) {
					j--
				}
				if j > 0 && j > len(cur)/4 {
					head := strings.TrimRight(string(cur[:j]), " ")
					word := append([]rune{}, cur[j:]...)
					lines = append(lines, head)
					cur = word
					curW = runesWidth(cur, size)
					cur = append(cur, r)
					curW += rw
					continue
				}
			}
			// 英文：优先在最后一个空格处断行，避免把单词劈开。
			sp := -1
			for i := len(cur) - 1; i > 0; i-- {
				if cur[i] == ' ' {
					sp = i
					break
				}
			}
			if sp > len(cur)/3 {
				head := strings.TrimRight(string(cur[:sp]), " ")
				tail := append([]rune{}, cur[sp+1:]...)
				lines = append(lines, head)
				cur = tail
				curW = runesWidth(cur, size)
			} else {
				flush()
			}
		}
		cur = append(cur, r)
		curW += rw
	}
	if len(cur) > 0 {
		flush()
	}
	if len(lines) == 0 {
		lines = []string{""}
	}
	// 避免末行只剩 1–3 个字的"孤字行"：从上一行挪几个字下来。
	if len(lines) >= 2 {
		last := []rune(lines[len(lines)-1])
		if len(last) < 4 {
			prev := []rune(lines[len(lines)-2])
			need := 4 - len(last)
			if need > len(prev)/2 {
				need = len(prev) / 2
			}
			if need > 0 {
				moved := prev[len(prev)-need:]
				lines[len(lines)-2] = strings.TrimRight(string(prev[:len(prev)-need]), " ")
				lines[len(lines)-1] = string(moved) + string(last)
			}
		}
	}
	return lines
}

// isCJKRune 是否用 CJK 字体渲染。
func isCJKRune(r rune) bool {
	return (r >= 0x2E80 && r <= 0x9FFF) || (r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFF00 && r <= 0xFFEF) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xAC00 && r <= 0xD7AF) ||
		(r >= 0x2000 && r <= 0x206F)
}

// drawMixedLine 把一行拆成 ASCII 段 / CJK 段分别绘制，按估算宽度推进 x。
func drawMixedLine(line string, size, x, y float64, asciiFont string, color RGB, bold bool, tracking float64) string {
	var b strings.Builder
	rs := []rune(line)
	i := 0
	for i < len(rs) {
		j := i
		cjk := isCJKRune(rs[i])
		for j < len(rs) && isCJKRune(rs[j]) == cjk {
			j++
		}
		seg := rs[i:j]
		w := 0.0
		tc := tracking * size
		if cjk {
			w = 0
			for _, r := range seg {
				w += size*runeWidth(r, size)/size + tc
			}
			if bold {
				// 中文没有真正的 Bold：用"填充+描边"模拟（2 Tr），视觉字重≈SemiBold。
				sw := size * 0.025
				if sw < 0.2 {
					sw = 0.2
				}
				b.WriteString(fmt.Sprintf("%s %s 2 Tr %.2f w BT /F3 %.1f Tf Tc %.3f %.1f %.1f Td <%s> Tj ET 0 Tr\n",
					fill(color), stroke(color), sw, size, tc, x, y, glyphHex(string(seg))))
			} else {
				b.WriteString(fmt.Sprintf("%s BT /F3 %.1f Tf Tc %.3f %.1f %.1f Td <%s> Tj ET\n",
					fill(color), size, tc, x, y, glyphHex(string(seg))))
			}
		} else {
			for _, r := range seg {
				if bold {
					w += boldRuneWidth(r, size) + tc
				} else {
					w += runeWidth(r, size) + tc
				}
			}
			b.WriteString(fmt.Sprintf("%s BT %s %.1f Tf Tc %.3f %.1f %.1f Td (%s) Tj ET\n",
				fill(color), asciiFont, size, tc, x, y, pdfText(string(seg))))
		}
		x += w
		i = j
	}
	return b.String()
}

// isWordRune 英文单词字符（字母/数字/常见连接符）。
func isWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
		r == '%' || r == '+' || r == '-' || r == '&' || r == '/' || r == '.'
}

// isNoStartRune 行首禁则字符（不能出现在行首）。
func isNoStartRune(r rune) bool {
	switch r {
	case '、', '。', '，', '）', '】', '》', '」', '』', '！', '？', '：', '；', '”', '’', ',', '.', ')', ']', '!', '?', ':', ';':
		return true
	}
	return false
}

// afmWidth Helvetica 字符宽度（em）。旧实现统一 0.55em，大写字母（0.67–0.83）
// 被低估，长串（eCPM/OCR/RAG）会与后面的中文重叠 —— 这是"塞在一起"的根因之一。
func afmWidth(r rune) float64 {
	switch {
	case r == ' ':
		return 0.278
	case r >= '0' && r <= '9':
		return 0.556
	case r >= 'a' && r <= 'z':
		switch r {
		case 'i', 'j', 'l':
			return 0.222
		case 'm':
			return 0.833
		case 'w':
			return 0.722
		case 'f', 'r', 't':
			return 0.333
		case 'c', 's', 'v', 'x', 'y', 'z', 'a', 'b', 'd', 'e', 'g', 'h', 'n', 'o', 'p', 'q', 'u':
			return 0.500
		default:
			return 0.556
		}
	case r >= 'A' && r <= 'Z':
		switch r {
		case 'A', 'B', 'C', 'D', 'E', 'F', 'G', 'H', 'I', 'K', 'L', 'N', 'P', 'S', 'T', 'U', 'V', 'X', 'Y', 'Z':
			return map[rune]float64{
				'A': 0.667, 'B': 0.667, 'C': 0.722, 'D': 0.722, 'E': 0.667, 'F': 0.611, 'G': 0.778,
				'H': 0.722, 'I': 0.278, 'K': 0.667, 'L': 0.556, 'N': 0.722, 'P': 0.667, 'S': 0.667,
				'T': 0.611, 'U': 0.722, 'V': 0.667, 'X': 0.667, 'Y': 0.667, 'Z': 0.611,
			}[r]
		case 'M':
			return 0.833
		case 'O', 'Q':
			return 0.778
		case 'R':
			return 0.722
		case 'W':
			return 0.944
		default:
			return 0.667
		}
	case r == '.' || r == ',' || r == ':' || r == ';':
		return 0.278
	case r == '-':
		return 0.333
	case r == '|':
		return 0.260
	case r == '(' || r == ')':
		return 0.333
	case r == '/' || r == '\\':
		return 0.278
	case r == '%':
		return 0.889
	case r == '@':
		return 1.015
	case r == '#':
		return 0.556
	case r == '=':
		return 0.584
	case r == '~':
		return 0.584
	case r == '_':
		return 0.556
	case r == '[' || r == ']':
		return 0.278
	case r == '{' || r == '}':
		return 0.334
	case r == '<' || r == '>':
		return 0.584
	case r == '+':
		return 0.584
	case r == '&':
		return 0.667
	case r == '\'' || r == '"':
		return 0.222
	default:
		return 0.556
	}
}

// singleByteToUnicodeCMap F1/F2（WinAnsi）的 ToUnicode：ASCII + Latin-1 恒等映射。
func singleByteToUnicodeCMap() string {
	return "" +
		"/CIDInit /ProcSet findresource begin\n" +
		"12 dict begin\n" +
		"begincmap\n" +
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n" +
		"/CMapName /Adobe-Identity-UCS def\n" +
		"/CMapType 2 def\n" +
		"1 begincodespacerange\n<00> <FF>\nendcodespacerange\n" +
		"2 beginbfrange\n<20> <7E> <0020>\n<A0> <FF> <00A0>\nendbfrange\n" +
		"endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n"
}

// twoByteIdentityCMap F3（Type0，当前 UTF-16/UCS2 编码）的 ToUnicode：双字节恒等映射。
func twoByteIdentityCMap() string {
	return "" +
		"/CIDInit /ProcSet findresource begin\n" +
		"12 dict begin\n" +
		"begincmap\n" +
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n" +
		"/CMapName /Adobe-Identity-UCS def\n" +
		"/CMapType 2 def\n" +
		"1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n" +
		"1 beginbfrange\n<0000> <FFFF> <0000>\nendbfrange\n" +
		"endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n"
}

// noteGlyphs 记录本页文本用到的 CJK 字形（嵌入字体子集用）。
func (d *Doc) noteGlyphs(line string) {
	if cjkFont == nil {
		return
	}
	if d.usedGlyphs == nil {
		d.usedGlyphs = map[uint16]bool{}
		d.gidRune = map[uint16]rune{}
	}
	for _, r := range line {
		if !isCJKRune(r) {
			continue
		}
		if g := cjkFont.glyphForRune(r); g != 0 {
			d.usedGlyphs[g] = true
			if d.gidRune == nil {
				d.gidRune = map[uint16]rune{}
			}
			d.gidRune[g] = r
		}
	}
}
