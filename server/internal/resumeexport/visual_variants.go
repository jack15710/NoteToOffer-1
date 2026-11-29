// visual_variants.go — r71 视觉模板注册表 + 4 个配色变体。
//
// 模板分层：
//   - 9 个基础版式（visual.go：6 个 r70 版式 + 3 个 r125 打印模板同 id 版式）；
//   - 4 个复用同一版式、只换 palette 的变体（本文件）；
//   - 10 个 Kimi 风格模板由 visual_kimi.go 提供，通过 kimiProvider 注册。
//
// 总数 23（9 + 4 + 10）。kimi 文件未落地时 allVisualTemplates() 返回 13，不阻塞 build。
package resumeexport

import "strings"

// visualTemplate 注册表条目。Render 使用默认 A4；HTTP 的 A4/Letter 由
// RenderVisualHTML(paper) 负责，两者共享同一套渲染逻辑。
type visualTemplate struct {
	ID     string
	Name   string
	Render func(resume map[string]any, lang string) string
}

// kimiProvider 由 visual_kimi.go 的 init 接入（该文件尚未落地时为 nil）。
var kimiProvider func() []visualTemplate

// variantVisualTemplates 4 个配色变体：版式复用基础模板，仅换 CSS palette。
func variantVisualTemplates() []visualTemplate {
	return []visualTemplate{
		variant("classic_serif_navy", "Navy Serif"),
		variant("executive_sidebar_burgundy", "Burgundy Ledger"),
		variant("bold_header_burgundy", "Board Brief"),
		variant("modern_grid_navy", "Atlas"),
	}
}

func variant(id, name string) visualTemplate {
	tid := id
	return visualTemplate{
		ID: tid, Name: name,
		Render: func(resume map[string]any, lang string) string {
			return RenderVisualHTML(Parse(resume), tid, "a4", lang)
		},
	}
}

// allVisualTemplates 9 基础 + 4 变体 + 10 Kimi（若已注册）= 23。
func allVisualTemplates() []visualTemplate {
	out := make([]visualTemplate, 0, 23)
	for _, info := range VisualTemplates() {
		id := info.ID
		out = append(out, visualTemplate{
			ID: id, Name: info.NameEN,
			Render: func(resume map[string]any, lang string) string {
				return RenderVisualHTML(Parse(resume), id, "a4", lang)
			},
		})
	}
	out = append(out, variantVisualTemplates()...)
	if kimiProvider != nil {
		out = append(out, kimiProvider()...)
	}
	return out
}

// AllVisualTemplateInfos API/iOS 用的 id/name 列表（顺序 = 轮播顺序）。
func AllVisualTemplateInfos() []VisualTemplate {
	out := make([]VisualTemplate, 0, len(allVisualTemplates()))
	zh := map[string]string{
		"classic_serif":              "书卷",
		"executive_sidebar":          "高管栏",
		"editorial":                  "杂志",
		"modern_grid":                "瑞士网格",
		"classic_serif_navy":         "藏青衬线",
		"executive_sidebar_burgundy": "勃艮第账本",
		"bold_header_burgundy":       "董事会简报",
		"modern_grid_navy":           "轴线",
		"kimi_teal_sidebar":          "青绿侧栏",
		"kimi_indigo_sidebar":        "靛蓝机器栏",
		"kimi_warmgray_sidebar":      "暖灰",
		"kimi_orange_sidebar":        "暖橙侧栏",
		"kimi_turquoise_sidebar":     "绿松石侧栏",
		"kimi_rose_block":            "玫瑰色块",
		"kimi_navy_copper_sidebar":   "藏青铜线",
		"kimi_plum_band":             "梅紫标题带",
		"kimi_coral_lines":           "珊瑚线条",
		"kimi_brown_gold":            "棕金",
		// r125：与 onekey/config/print-templates/<id>.json 的 name_zh 一致
		"modern_split":  "现代分栏",
		"minimal_rule":  "极简细线",
		"timeline_dots": "时间轴圆点",
	}
	for _, t := range allVisualTemplates() {
		nameZH := zh[t.ID]
		if nameZH == "" {
			nameZH = t.Name
		}
		out = append(out, VisualTemplate{ID: t.ID, NameEN: t.Name, NameZH: nameZH})
	}
	return out
}

// visualVariantSpecs 通过 CSS 变量换色，不复制版式。
var visualVariantSpecs = map[string]struct {
	Base    string
	Palette string
}{
	"classic_serif_navy":         {Base: "classic_serif", Palette: "navy"},
	"executive_sidebar_burgundy": {Base: "executive_sidebar", Palette: "burgundy"},
	"bold_header_burgundy":       {Base: "bold_header", Palette: "burgundy"},
	"modern_grid_navy":           {Base: "modern_grid", Palette: "navy"},
}

func resolveVisualDesign(id string) (base, palette string) {
	id = lowerTrim(id)
	if v, ok := visualVariantSpecs[id]; ok {
		return v.Base, v.Palette
	}
	for _, t := range VisualTemplates() {
		if t.ID == id {
			return id, ""
		}
	}
	return "classic_serif", ""
}

func lowerTrim(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// RenderVisualHTMLFromMap 供 HTTP 层用原始 resume 对象渲染：Kimi 模板需要 map 输入，
// 基础/变体仍复用 RenderVisualHTML。paper=letter 时把 Kimi 文档的 A4 @page 改写为 Letter。
func RenderVisualHTMLFromMap(resume map[string]any, templateID, paper, langHint string) string {
	id := NormalizeVisualTemplate(templateID)
	for _, t := range allVisualTemplates() {
		if t.ID != id {
			continue
		}
		if !isBaseOrVariantVisual(id) {
			out := t.Render(resume, langHint)
			if NormalizeVisualPaper(paper) == "letter" {
				out = strings.ReplaceAll(out, "@page { size: A4;", "@page { size: Letter;")
			}
			return out
		}
		break
	}
	return RenderVisualHTML(Parse(resume), id, paper, langHint)
}

func isBaseOrVariantVisual(id string) bool {
	for _, t := range VisualTemplates() {
		if t.ID == id {
			return true
		}
	}
	_, ok := visualVariantSpecs[id]
	return ok
}
