// templates.go — v7.1 简历导出模板目录（r45d：20 套单栏 ATS-safe 模板 + 旧 id 别名）。
//
// 口径（R45-IMPLEMENTATION-SPEC §4）：
//   - 20 套模板与 iOS Resources/Templates/templates.json 的 id/name 对齐（t01…t20）；
//   - 全部单栏、纯段落、无表格/文本框/分栏/图片 → ATS-safe（ATSSafe=true）；
//   - 每套有独立 PDF/DOCX 样式（边距/字号/行距/标题线/强调色/大小写/字体）；
//   - 旧 id ats_classic/modern/executive 作为别名映射到 t01/t05/t09（旧客户端不改也能用）；
//   - 未知 id 仍回退 t01（= 旧 ats_classic），但调用方可经 IsKnownTemplateID 识别并回显实际 id。
package resumeexport

import (
	"fmt"
	"strings"

	"pivotpath/server/internal/pdfdoc"
)

// DocxStyle 是同一模板在 DOCX 侧的版式参数（与 PDF 侧保持一致的视觉差异）。
type DocxStyle struct {
	Font            string // 正文字体（w:rFonts）
	BodyHalf        int    // 正文字号（半磅；10.5pt = 21）
	NameHalf        int    // 姓名（半磅）
	SectionHalf     int    // 小节标题（半磅）
	MetaHalf        int    // 联系方式/辅助行（半磅）
	MarginTop       int    // twips（1/1440 英寸）
	MarginRight     int
	MarginBottom    int
	MarginLeft      int
	AccentHex       string // 小节标题颜色（6 位 hex，无 #）
	NameHex         string
	BodyHex         string
	RuleSize        int // 标题下边框粗细（1/8 磅；0 = 无）
	CapsSections    bool
	Placeholders    bool // r45b：缺失联系方式是否在 DOCX 留占位（PDF 永不占位）
	ParagraphAfter  int  // 段后间距（1/20 磅）
	BodyLineSpacing int  // 行距（240 = 单倍）
}

// Template 一套导出模板（PDF 与 DOCX 共用 id/name/分类元数据）。
type Template struct {
	ID       string
	Name     string // 与 iOS templates.json 的 name 一致（中文）
	NameEN   string // iOS JSON 的 en
	Category string // ATS | Modern | Executive | Technical | Early
	ATSSafe  bool
	PDF      pdfdoc.Style
	DOCX     DocxStyle
}

// legacyTemplates 旧 3 套模板（原样保留旧样式/旧 id；旧客户端与旧测试契约不变）。
// r45d：t01…t20 是新增 id；ats_classic/modern/executive 仍解析到这些旧样式，不做重映射。
var legacyTemplates = []Template{
	{
		ID: "ats_classic", Name: "ATS Classic", NameEN: "ATS Classic", Category: "ATS", ATSSafe: true,
		PDF: pdfdoc.Style{
			Margin: 54, TitleSize: 18, HeadingSize: 18, SectionSize: 11.5, BodySize: 10, SmallSize: 9,
			LineGap: 5, CharWidth: 0.5, RuleWidth: 0.5, PageNumbers: true,
			TitleColor: pdfdoc.Black(), HeadingColor: pdfdoc.Black(), SectionColor: pdfdoc.Black(),
			BodyColor: pdfdoc.Black(), MutedColor: pdfdoc.RGB{R: 0.25, G: 0.25, B: 0.25},
			RuleColor: pdfdoc.Black(), FooterColor: pdfdoc.RGB{R: 0.45, G: 0.45, B: 0.45},
		},
		DOCX: DocxStyle{
			Font: "Calibri", BodyHalf: 21, NameHalf: 40, SectionHalf: 22, MetaHalf: 18,
			MarginTop: 1080, MarginRight: 1080, MarginBottom: 1080, MarginLeft: 1080,
			AccentHex: "000000", NameHex: "000000", BodyHex: "1A1A1A",
			RuleSize: 0, CapsSections: false, Placeholders: true, ParagraphAfter: 60, BodyLineSpacing: 240,
		},
	},
	{
		ID: "modern", Name: "Modern", NameEN: "Modern", Category: "Modern", ATSSafe: true,
		PDF: pdfdoc.Style{
			Margin: 48, TitleSize: 20, HeadingSize: 18, SectionSize: 12, BodySize: 10.5, SmallSize: 9,
			LineGap: 5, CharWidth: 0.5, RuleWidth: 0.9, SectionRule: true, PageNumbers: true,
			TitleColor:   pdfdoc.RGB{R: 0.106, G: 0.310, B: 0.541},
			HeadingColor: pdfdoc.RGB{R: 0.106, G: 0.310, B: 0.541},
			SectionColor: pdfdoc.RGB{R: 0.106, G: 0.310, B: 0.541},
			BodyColor:    pdfdoc.RGB{R: 0.10, G: 0.10, B: 0.12},
			MutedColor:   pdfdoc.RGB{R: 0.35, G: 0.37, B: 0.42},
			RuleColor:    pdfdoc.RGB{R: 0.106, G: 0.310, B: 0.541},
			FooterColor:  pdfdoc.RGB{R: 0.35, G: 0.37, B: 0.42},
		},
		DOCX: DocxStyle{
			Font: "Calibri", BodyHalf: 21, NameHalf: 44, SectionHalf: 24, MetaHalf: 18,
			MarginTop: 1080, MarginRight: 1080, MarginBottom: 1080, MarginLeft: 1080,
			AccentHex: "1B4F8A", NameHex: "1B4F8A", BodyHex: "1A1A1F",
			RuleSize: 6, CapsSections: false, Placeholders: true, ParagraphAfter: 60, BodyLineSpacing: 240,
		},
	},
	{
		ID: "executive", Name: "Executive", NameEN: "Executive", Category: "Executive", ATSSafe: true,
		PDF: pdfdoc.Style{
			Margin: 62, TitleSize: 21, HeadingSize: 18, SectionSize: 12.5, BodySize: 10.8, SmallSize: 9.2,
			LineGap: 6, CharWidth: 0.5, RuleWidth: 1.4, SectionRule: true, PageNumbers: true,
			TitleColor:   pdfdoc.RGB{R: 0.13, G: 0.13, B: 0.13},
			HeadingColor: pdfdoc.RGB{R: 0.13, G: 0.13, B: 0.13},
			SectionColor: pdfdoc.RGB{R: 0.20, G: 0.20, B: 0.20},
			BodyColor:    pdfdoc.RGB{R: 0.08, G: 0.08, B: 0.08},
			MutedColor:   pdfdoc.RGB{R: 0.40, G: 0.40, B: 0.40},
			RuleColor:    pdfdoc.RGB{R: 0.25, G: 0.25, B: 0.25},
			FooterColor:  pdfdoc.RGB{R: 0.40, G: 0.40, B: 0.40},
		},
		DOCX: DocxStyle{
			Font: "Georgia", BodyHalf: 22, NameHalf: 46, SectionHalf: 24, MetaHalf: 18,
			MarginTop: 1440, MarginRight: 1440, MarginBottom: 1440, MarginLeft: 1440,
			AccentHex: "333333", NameHex: "212121", BodyHex: "141414",
			RuleSize: 8, CapsSections: true, Placeholders: true, ParagraphAfter: 80, BodyLineSpacing: 260,
		},
	},
}

var (
	colNavy     = pdfdoc.RGB{R: 0.106, G: 0.310, B: 0.541}
	colCharcoal = pdfdoc.RGB{R: 0.180, G: 0.180, B: 0.200}
	colSteel    = pdfdoc.RGB{R: 0.200, G: 0.360, B: 0.470}
	colSlate    = pdfdoc.RGB{R: 0.260, G: 0.300, B: 0.360}
	colBurgundy = pdfdoc.RGB{R: 0.420, G: 0.160, B: 0.220}
	colForest   = pdfdoc.RGB{R: 0.130, G: 0.330, B: 0.240}
	colTeal     = pdfdoc.RGB{R: 0.090, G: 0.360, B: 0.370}
	colPlum     = pdfdoc.RGB{R: 0.360, G: 0.200, B: 0.360}
	colBronze   = pdfdoc.RGB{R: 0.480, G: 0.360, B: 0.180}
)

// templateVariant 一套模板的可读参数（builder 生成 PDF/DOCX 两套样式）。
type templateVariant struct {
	id, name, nameEN, category  string
	font                        string
	margin                      float64 // pt
	title, section, body, small float64
	gap, rule                   float64
	sectionRule, pageNums       bool
	caps                        bool
	accent                      pdfdoc.RGB
	paraAfter, lineSpacing      int
}

func hexOf(c pdfdoc.RGB) string {
	return fmt.Sprintf("%02X%02X%02X", int(c.R*255+0.5), int(c.G*255+0.5), int(c.B*255+0.5))
}

func buildTemplate(v templateVariant) Template {
	tw := int(v.margin * 20)
	// r114：按模板族给出统一的版式层级（内容缩进/悬挂缩进/章节留白/编号）。
	contentIndent, bulletIndent, gapBefore, gapAfter, entryGap := 8.0, 3.0, 9.0, 7.0, 5.0
	numbered := false
	switch v.category {
	case "Modern", "Executive", "Technical":
		contentIndent, bulletIndent, gapBefore, gapAfter, entryGap = 10.0, 4.0, 12.0, 9.0, 7.0
		numbered = true
	}
	tpl := Template{
		ID: v.id, Name: v.name, NameEN: v.nameEN, Category: v.category, ATSSafe: true,
		PDF: pdfdoc.Style{
			Margin: v.margin, TitleSize: v.title, HeadingSize: 18, SectionSize: v.section,
			BodySize: v.body, SmallSize: v.small, LineGap: v.gap, CharWidth: 0.5,
			RuleWidth: v.rule, SectionRule: v.sectionRule, PageNumbers: v.pageNums,
			TitleColor: v.accent, HeadingColor: v.accent, SectionColor: v.accent,
			BodyColor:  pdfdoc.RGB{R: 0.09, G: 0.09, B: 0.11},
			ContentIndent: contentIndent, BulletIndent: bulletIndent,
			SectionGapBefore: gapBefore, SectionGapAfter: gapAfter, EntryGap: entryGap,
			SectionNumber: numbered,
			HeaderRule:     numbered,
			MutedColor: pdfdoc.RGB{R: 0.35, G: 0.37, B: 0.42},
			RuleColor:  v.accent,
			FooterColor: pdfdoc.RGB{
				R: 0.40, G: 0.42, B: 0.46,
			},
		},
		DOCX: DocxStyle{
			Font: v.font, BodyHalf: int(v.body * 2), NameHalf: int(v.title * 2),
			SectionHalf: int(v.section * 2), MetaHalf: int(v.small * 2),
			MarginTop: tw, MarginRight: tw, MarginBottom: tw, MarginLeft: tw,
			AccentHex: hexOf(v.accent), NameHex: hexOf(v.accent), BodyHex: "1A1A1A",
			RuleSize: int(v.rule * 8), CapsSections: v.caps, Placeholders: true,
			ParagraphAfter: v.paraAfter, BodyLineSpacing: v.lineSpacing,
		},
	}
	applyDesignTokens(&tpl)
	return tpl
}

// templates 20 套模板（稳定顺序 t01…t20；与 iOS templates.json 对齐）。
var templates = []Template{
	// —— ATS 经典系（4）——
	buildTemplate(templateVariant{"t01", "哈佛经典", "Harvard Classic", "ATS", "Calibri", 42, 18, 10.5, 9.8, 8.6, 4.0, 0.4, false, true, false, colNavy, 56, 236}),
	buildTemplate(templateVariant{"t02", "沃顿简洁", "Wharton Clean", "ATS", "Georgia", 44, 26, 11, 10, 9, 5, 0.6, true, true, false, colCharcoal, 60, 240}),
	buildTemplate(templateVariant{"t03", "耶鲁学术", "Yale Academic", "ATS", "Cambria", 46, 23, 11.5, 10.2, 9, 5.5, 0.8, true, true, true, colNavy, 64, 244}),
	buildTemplate(templateVariant{"t04", "华尔街一页", "Wall Street One-Page", "ATS", "Arial", 48, 22, 11, 9.6, 8.4, 4.5, 0.5, true, true, false, colCharcoal, 52, 232}),
	// —— 现代设计系（4）——
	buildTemplate(templateVariant{"t05", "现代留白", "Modern Whitespace", "Modern", "Calibri", 50, 26, 11.5, 10.4, 9.2, 6, 0.9, true, true, false, colSteel, 64, 248}),
	buildTemplate(templateVariant{"t06", "瑞士网格", "Swiss Grid", "Modern", "Helvetica", 52, 25, 12, 10.2, 9, 6.5, 1.0, false, true, false, colSlate, 68, 250}),
	buildTemplate(templateVariant{"t07", "编辑杂志", "Editorial", "Modern", "Garamond", 54, 26, 12, 10.6, 9.4, 7, 0.8, true, false, true, colBurgundy, 72, 252}),
	buildTemplate(templateVariant{"t08", "轻奢衬线", "Quiet Luxury", "Modern", "Palatino Linotype", 56, 25, 12.5, 10.8, 9.6, 7.5, 1.1, true, true, false, colBronze, 76, 254}),
	// —— 高管系（4）——
	buildTemplate(templateVariant{"t09", "高管摘要", "Executive Brief", "Executive", "Georgia", 58, 25, 11.5, 10.6, 9.4, 6, 0.9, true, false, true, colCharcoal, 64, 240}),
	buildTemplate(templateVariant{"t10", "董事会", "Boardroom", "Executive", "Cambria", 60, 26, 12, 10.8, 9.6, 7, 1.2, true, true, false, colNavy, 72, 246}),
	buildTemplate(templateVariant{"t11", "P&L 负责人", "P&L Leader", "Executive", "Times New Roman", 62, 24, 11, 9.8, 8.8, 5.5, 0.7, true, true, false, colBurgundy, 60, 238}),
	buildTemplate(templateVariant{"t12", "转型领袖", "Transformation Leader", "Executive", "Book Antiqua", 64, 24, 11.5, 10, 9, 6, 1.0, false, true, true, colPlum, 66, 242}),
	// —— 技术系（4）——
	buildTemplate(templateVariant{"t13", "工程栈", "Engineering Stack", "Technical", "Calibri", 66, 25, 11.5, 10, 8.8, 5, 0.6, true, true, false, colTeal, 58, 236}),
	buildTemplate(templateVariant{"t14", "数据科学", "Data Science", "Technical", "Consolas", 68, 23, 10.5, 9.6, 8.4, 4.5, 0.5, true, true, false, colForest, 54, 232}),
	buildTemplate(templateVariant{"t15", "AI 产品", "AI Product", "Technical", "Arial", 70, 25, 11.5, 10, 9, 5.5, 0.8, true, true, false, colSteel, 60, 238}),
	buildTemplate(templateVariant{"t16", "云与安全", "Cloud & Security", "Technical", "Helvetica", 72, 24, 11, 10.2, 9, 6, 0.9, false, true, true, colSlate, 64, 242}),
	// —— 学生/入门系（4）——
	buildTemplate(templateVariant{"t17", "应届一页", "First-Round", "Early", "Calibri", 74, 25, 11.5, 10, 9, 5.5, 0.7, true, true, false, colBurgundy, 60, 240}),
	buildTemplate(templateVariant{"t18", "实习直通", "Internship Track", "Early", "Georgia", 76, 24, 11, 10.2, 9, 6.5, 0.8, true, true, false, colBronze, 66, 244}),
	buildTemplate(templateVariant{"t19", "转行叙事", "Career Pivot", "Early", "Cambria", 78, 25, 11.5, 10.4, 9.2, 7, 0.9, false, false, true, colNavy, 70, 248}),
	buildTemplate(templateVariant{"t20", "校园领导", "Campus Leader", "Early", "Trebuchet MS", 80, 24, 11, 10.6, 9.4, 7.5, 1.0, true, true, false, colTeal, 72, 250}),
}

// Templates 返回全部模板（副本；顺序稳定 t01…t20）。
func Templates() []Template {
	out := make([]Template, len(templates))
	copy(out, templates)
	return out
}

// TemplateIDs 全部模板 id（顺序稳定 t01…t20）。
func TemplateIDs() []string {
	out := make([]string, 0, len(templates))
	for _, t := range templates {
		out = append(out, t.ID)
	}
	return out
}

// IsAliasID 是否是旧模板 id（ats_classic/modern/executive）。
func IsAliasID(id string) bool {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, t := range legacyTemplates {
		if t.ID == id {
			return true
		}
	}
	return false
}

// IsKnownTemplateID 是否是有效 id（新 t01…t20 或旧 id）。
func IsKnownTemplateID(id string) bool {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return false
	}
	for _, t := range templates {
		if t.ID == id {
			return true
		}
	}
	return IsAliasID(id)
}

// NormalizeTemplateID 归一化模板 id：
//   - 旧 id（ats_classic/modern/executive）原样保留（旧样式/旧文件名契约不变）；
//   - t01…t20 原样返回（有效 id 不会被静默回退）；
//   - 未知/空 → ats_classic（旧行为回退；调用方可用 IsKnownTemplateID 识别）。
func NormalizeTemplateID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, t := range templates {
		if t.ID == id {
			return t.ID
		}
	}
	for _, t := range legacyTemplates {
		if t.ID == id {
			return t.ID
		}
	}
	return "ats_classic"
}

// TemplateByID 按 id 取模板（旧 id 返回旧样式；t01…t20 返回新样式；未知回退 ats_classic）。
func TemplateByID(id string) Template {
	id = NormalizeTemplateID(id)
	for _, t := range templates {
		if t.ID == id {
			return t
		}
	}
	for _, t := range legacyTemplates {
		if t.ID == id {
			return t
		}
	}
	return legacyTemplates[0]
}

// applyDesignTokens r114：设计评审给出的两套主用 token（ATS t01 / 打印 t07）。
// 其他模板沿用按族分层级的默认值。
func applyDesignTokens(t *Template) {
	switch t.ID {
	case "t01": // ATS 主简历：克制、清晰、机器友好
		t.PDF.Margin = 52
		t.PDF.MarginTop = 54
		t.PDF.Tracking = 0.002
		t.PDF.SectionSize = 13.5
		t.PDF.BodySize = 10.0
		t.PDF.SmallSize = 8.8
		t.PDF.LineHeight = 1.42
		t.PDF.GapFactor = 1.0
		t.PDF.ContentIndent = 12
		t.PDF.BulletIndent = 4.5
		t.PDF.SectionGapBefore = 21
		t.PDF.SectionGapAfter = 4.5
		t.PDF.EntryGap = 8
		t.PDF.SectionRule = false
		t.PDF.SectionNumber = false
		t.PDF.HeaderRule = true
		t.PDF.RuleWidth = 0.5
		t.PDF.TitleColor = pdfdoc.RGB{R: 0x14 / 255.0, G: 0x14 / 255.0, B: 0x14 / 255.0}
		t.PDF.SectionColor = pdfdoc.RGB{R: 0x1B / 255.0, G: 0x3A / 255.0, B: 0x57 / 255.0}
		t.PDF.BodyColor = pdfdoc.RGB{R: 0x1F / 255.0, G: 0x1F / 255.0, B: 0x1F / 255.0}
		t.PDF.MutedColor = pdfdoc.RGB{R: 0x5C / 255.0, G: 0x61 / 255.0, B: 0x69 / 255.0}
		t.PDF.RuleColor = pdfdoc.RGB{R: 0xC2 / 255.0, G: 0xC7 / 255.0, B: 0xCC / 255.0}
		t.PDF.FooterColor = pdfdoc.RGB{R: 0x6E / 255.0, G: 0x73 / 255.0, B: 0x78 / 255.0}
	case "t07": // 线下打印：酒红 + 章节编号 + 通栏细线
		t.PDF.Margin = 52
		t.PDF.MarginTop = 54
		t.PDF.Tracking = 0.002
		t.PDF.TitleSize = 22
		t.PDF.SectionSize = 13.6
		t.PDF.BodySize = 10.0
		t.PDF.SmallSize = 9.0
		t.PDF.LineHeight = 1.42
		t.PDF.GapFactor = 1.0
		t.PDF.ContentIndent = 14
		t.PDF.BulletIndent = 5
		t.PDF.SectionGapBefore = 24
		t.PDF.SectionGapAfter = 16
		t.PDF.EntryGap = 10
		t.PDF.SectionRule = true
		t.PDF.SectionNumber = true
		t.PDF.PageNumbers = true
		t.PDF.HeaderRule = true
		t.PDF.RuleWidth = 0.8
		accent := pdfdoc.RGB{R: 0x7C / 255.0, G: 0x2D / 255.0, B: 0x3A / 255.0}
		t.PDF.TitleColor = accent
		t.PDF.SectionColor = accent
		t.PDF.RuleColor = accent
		t.PDF.BodyColor = pdfdoc.RGB{R: 0x1E / 255.0, G: 0x1E / 255.0, B: 0x20 / 255.0}
		t.PDF.MutedColor = pdfdoc.RGB{R: 0x6B / 255.0, G: 0x6B / 255.0, B: 0x6E / 255.0}
		t.PDF.FooterColor = pdfdoc.RGB{R: 0x8C / 255.0, G: 0x8C / 255.0, B: 0x8F / 255.0}
	}
}
