// printdom.go — r118 打印排版引擎（docs/design/00-PRINT-CONTRACT.md 的唯一实现）。
//
// 口径（与契约 §1–§3 对齐）：
//   - 输出**完整 HTML 文档**，DOM 严格按契约 §3 的 canonical 结构：
//     .doc > .pg.pg1/.pg.pg2 > .hdr/.rail/.main/.rh/.pf/.spine；.main 内 .sec > .entry > .e-head(.e-org/.e-role/.e-meta) + .bul。
//   - 页数由 targetPages 决定（1 或 2），**引擎装页**：固定 .pg 高度 + overflow:hidden +
//     最后一页 break-after:auto，所以 Chrome 打印出来的页数永远等于 data-pages，绝不漏出第 3 页。
//   - 内容按"块"装箱：.entry 是原子块；章节标题与它的首条内容同页；尽量把每页填到 ≥85%。
//     估算用的密度来自 <id>.json 的 density，估算不准时逐级降密度（正文 ≥9.5pt），仍装不下才裁尾并告警。
//   - 模板 CSS / JSON 运行时读取 onekey/config/print-templates/<id>.{css,json}（每次渲染都读，改完刷新即生效）；
//     JSON 解析失败只降级为默认值，不 panic。模板 CSS 缺失时 RenderPrintHTML 返回 ""，
//     调用方（/visual）回退到旧渲染器（writeExecutive 等），保证迁移期 20 套不挂。
//   - 侧栏只出现在 slots.rail.page 指定的页（[1] = 只第 1 页），从根上消灭"第 2 页跨页黑块"。
//   - 技能归一化在引擎里做（所有模板共享）：包含关系合并为较短规范名、拉丁/中文补空格、
//     条目去重、最多 6 组，超出的组合并进第 6 组（不丢）。
//   - 章节标题编号 <span class="sec-n">01</span> 由引擎给，模板可隐藏。
//   - </body> 前留原样注释 <!--BALANCER-->；design/balancer.js 存在时内联成 <script>（不存在就跳过）。
//
// 给设计师的稳定性承诺：
//   - 引擎注入 --pw/--ph/--ml/--mr/--mt/--mb/--body/--lead/--accent/--line/--ink/--muted/--soft
//     （另有 --sec-gap/--entry-gap/--rail-w/--spine-w/--rh-reserve），模板必须用这些变量；
//   - 模板只能用 §3.2 的变量，不得改 .pg/.pf/.rh 的语义位置；.pg 的 padding 由引擎给，
//     内容区高度 = --ph - --mt - --mb（第 2 页顶部至少 19mm 让给 .rh）。
package resumeexport

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

/* =====================================================================================
   常量 / 默认值（契约 §1、§3.2）
   ===================================================================================== */

const (
	printLetterW = 215.9 // mm
	printLetterH = 279.4 // mm
	printA4W     = 210.0
	printA4H     = 297.0

	printMinMarginMM = 12.7 // G3：四边距 ≥ 0.5in
	printMinBodyPt   = 9.5  // G2：正文 ≥ 9.5pt
	printMaxBodyPt   = 11.0 // 契约 §3.2：body 9.5–11pt
	printMinLead     = 1.25
	printMaxLead     = 1.55

	printPTtoMM = 0.352777778

	// 第 2 页顶部留给 .rh（12mm 起 + 约 5mm 自身高度 + 2mm 呼吸）。
	printRunningHeadReserveMM = 19.0

	// 字号阶梯（契约 §5 + docs/design/01-DESIGN-SYSTEM-AND-MATRIX.md §2）：
	// 以 --body 为基准的 em 比例；必须与 printBaseCSS 里的字号一致（估算与渲染同源）。
	printNameEm     = 2.5  // Name 25pt @ body 10
	printTitleEm    = 1.0  // Headline 10pt
	printContactEm  = 0.86 // Contact 8.6pt
	printLinkEm     = 0.84
	printSecEm      = 0.92 // Section head 9.2pt
	printOrgEm      = 1.06 // Entry org 10.6pt
	printRoleEm     = 0.98
	printMetaEm     = 0.86
	printBulletEm   = 0.98 // Bullet 9.8pt
	printBulletLead = 1.38

	// 侧栏 / 页脚（固定 pt，G2 下限：rail ≥8.4、footer ≥7.5）。
	printRailPt   = 8.9
	printRailLead = 1.42
	printFooterPt = 7.6

	// 装页估算参数：
	// - 2 页模式：估算略保守（×0.94）以便两页都装满，残余溢出由 design/balancer.js 在浏览器里搬块兜底；
	// - 1 页模式：没有第 2 页可搬，必须保守（不缩放 + 94% 容量），宁少两行不裁半行。
	print2PageEstimateScale = 1.0
	print2PageCapSafety     = 0.97
	print1PageEstimateScale = 0.97
	print1PageCapSafety     = 0.96

	printTplEnv      = "PP_PRINT_TPL_DIR"
	printBalancerEnv = "PP_BALANCER_JS"
)

// 契约 §3.2 默认色板。
var printDefaultPalette = printPalette{
	Accent: "#1F2A44",
	Line:   "#cfd6e2",
	Ink:    "#111827",
	Muted:  "#5f6b7a",
	Soft:   "#f6f6f5",
}

var printTemplateIDRe = regexp.MustCompile(`^[a-z0-9_][a-z0-9_-]{0,63}$`)

// 简历阶段决定主栏章节顺序（北美习惯）。阶段由工作年限推断，模板不用关心。
//   newgrad 0–1 年：教育靠前、项目是主体
//   mid     2–10 年：经历为主，教育后置
//   senior  11+ 年：经历 → 教育 → 技能
const (
	printStageNewGrad = "newgrad"
	printStageMid     = "mid"
	printStageSenior  = "senior"
)

var printSectionOrders = map[string][]string{
	printStageNewGrad: {"summary", "highlights", "education", "skills", "experience", "projects", "leadership", "awards", "certs", "other"},
	printStageMid:     {"summary", "highlights", "experience", "projects", "skills", "education", "leadership", "certs", "awards", "other"},
	printStageSenior:  {"summary", "highlights", "experience", "projects", "education", "skills", "certs", "leadership", "awards", "other"},
}

// printSectionOrder 是 senior 默认顺序（历史行为，rail 章节也按它排序）。
var printSectionOrder = printSectionOrders[printStageSenior]

// printOrderFor 取某阶段的章节顺序；未知阶段回退 senior。
func printOrderFor(stage string) []string {
	if o, ok := printSectionOrders[stage]; ok {
		return o
	}
	return printSectionOrder
}

// printStageOf 按最早的工作年份推断阶段；没有可解析年份时按经历条数兜底。
func printStageOf(r *Resume) string {
	// 在校/应届优先按教育判断：实习不算工龄，否则两段暑期实习会被判成"2 年经验"。
	if printIsStudent(r) {
		return printStageNewGrad
	}
	minYear, entries := 0, 0
	for _, s := range r.Sections {
		if printSectionType(s) != "experience" {
			continue
		}
		for _, e := range s.Entries {
			entries++
			for _, y := range printYearsIn(e.Period) {
				if minYear == 0 || y < minYear {
					minYear = y
				}
			}
		}
	}
	if minYear == 0 {
		if entries >= 3 {
			return printStageMid
		}
		return printStageNewGrad
	}
	switch yrs := printCurrentYear() - minYear; {
	case yrs >= 11:
		return printStageSenior
	case yrs >= 2:
		return printStageMid
	default:
		return printStageNewGrad
	}
}


// printIsStudent 教育结束年份 >= 今年（或写着 Expected/在读）即视为应届。
func printIsStudent(r *Resume) bool {
	for _, s := range r.Sections {
		if printSectionType(s) != "education" {
			continue
		}
		for _, e := range s.Entries {
			p := strings.ToLower(strings.TrimSpace(e.Period))
			if strings.Contains(p, "expected") || strings.Contains(p, "present") {
				return true
			}
			for _, y := range printYearsIn(e.Period) {
				if y >= printCurrentYear() {
					return true
				}
			}
		}
	}
	return false
}

// printYearsIn 取出文本里的四位年份（1900–2099），用于推断工作年限。

// printHasCJK 判断是否含中日韩字符（中文标题不在英文模板里直出）。
func printHasCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
			return true
		}
	}
	return false
}

func printYearsIn(s string) []int {
	out := []int{}
	rs := []rune(s)
	for i := 0; i+3 < len(rs); i++ {
		if rs[i] < '1' || rs[i] > '2' {
			continue
		}
		ok := true
		for j := i; j < i+4; j++ {
			if rs[j] < '0' || rs[j] > '9' {
				ok = false
				break
			}
		}
		if !ok || (i > 0 && rs[i-1] >= '0' && rs[i-1] <= '9') {
			continue
		}
		y := 0
		for j := i; j < i+4; j++ {
			y = y*10 + int(rs[j]-'0')
		}
		if y >= 1900 && y <= 2099 {
			out = append(out, y)
		}
		i += 3
	}
	return out
}

func printCurrentYear() int { return time.Now().Year() }

// 章节类型 → 英文规范章节名（契约 §1：SUMMARY / EXPERIENCE / EDUCATION / SKILLS / CERTIFICATIONS / AWARDS）。
// 输出 Title Case，模板可用 text-transform:uppercase 变全大写（脚手架就是这么做的）。
var printSectionLabels = map[string]string{
	"summary":    "Summary",
	"highlights": "Highlights",
	"experience": "Experience",
	"projects":   "Projects",
	"education":  "Education",
	"skills":     "Skills",
	"certs":      "Certifications",
	"awards":     "Awards",
	"leadership": "Leadership",
}

/* =====================================================================================
   对外 API
   ===================================================================================== */

// RenderPrintHTML 渲染一版打印简历（完整 HTML 文档）。
//
// tplID 是 onekey/config/print-templates 下的模板 id；paper 为 letter（默认）或 a4；
// lang 为 en（默认）或 zh；targetPages 只接受 1/2（其它值按契约收敛到 2）。
//
// 模板 CSS 缺失时返回 ""，调用方应回退到旧渲染器（迁移期）。
func RenderPrintHTML(r *Resume, tplID, paper, lang string, targetPages int) string {
	if r == nil {
		r = &Resume{}
	}
	d, tplCSS, ok := loadPrintDesign(tplID)
	if !ok {
		return ""
	}
	target := NormalizeTargetPages(targetPages)
	ppr := NormalizePrintPaper(paper)
	lng := NormalizePrintLang(lang)

	dom := buildPrintDOM(r, d)
	plan, m := choosePrintPlan(dom, d, target, ppr)

	var b strings.Builder
	writePrintDocument(&b, dom, d, plan, m, tplCSS, ppr, lng, target)
	return b.String()
}

// PrintTemplateAvailable 模板是否可渲染（<id>.css 存在且可读）。
// /visual 用它决定走新引擎还是回退旧渲染器；JSON 缺失/损坏不算缺失（降级为默认值）。
func PrintTemplateAvailable(tplID string) bool {
	_, _, ok := loadPrintDesign(tplID)
	return ok
}

// NormalizeTargetPages 把 rewrite 记录里的 target_pages（float64/int/string/json.Number）
// 收敛到产品口径 {1,2}：取不到/非法 → 2（默认 2 页），>2 → 2。
func NormalizeTargetPages(v any) int {
	n := 0
	switch x := v.(type) {
	case int:
		n = x
	case int64:
		n = int(x)
	case float64:
		if !math.IsNaN(x) && !math.IsInf(x, 0) {
			n = int(math.Round(x))
		}
	case json.Number:
		if f, err := x.Float64(); err == nil {
			n = int(math.Round(f))
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			n = int(math.Round(f))
		}
	}
	if n <= 1 {
		if n == 1 {
			return 1
		}
		return 2
	}
	return 2
}

// NormalizePrintPaper 只接受 a4；空/未知/letter → letter（北美默认，契约 §1）。
func NormalizePrintPaper(paper string) string {
	if strings.EqualFold(strings.TrimSpace(paper), "a4") {
		return "a4"
	}
	return "letter"
}

// NormalizePrintLang 打印版只区分 en/zh；空/未知 → en（产品只上架北美）。
func NormalizePrintLang(lang string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(lang)), "zh") {
		return "zh"
	}
	return "en"
}

/* =====================================================================================
   模板热加载（每次渲染读盘）
   ===================================================================================== */

type printSlot struct {
	WidthCSS string
	Pages    []int
}

type printPalette struct {
	Accent string
	Line   string
	Ink    string
	Muted  string
	Soft   string
}

type printDensity struct {
	BodyPt       float64
	Lead         float64
	SecGapMM     float64
	EntryGapMM   float64
	LiGapMM      float64 // 要点之间（默认 0.9mm）
	PackCap      float64 // 2 页模式 p1 装页上限系数（1=满装；模板估不准时调小，交给均衡器回填）
	SecHeadGapMM float64 // 章节标题→首条（默认 2.8mm）
	MarginMM     float64 // >0 时四边距统一覆盖（降密度到 13mm 用，G3 下限 12.7）
}

// printDensityPatch 是 <id>.json 里 "density.pages.<1|2>" 的可选覆盖（0 = 未设置）。
type printDensityPatch struct {
	BodyPt, Lead, SecGapMM, EntryGapMM float64
	ML, MR, MT, MB                     float64
}

// printDesign 是一套模板的运行时描述（CSS 之外的布局/密度/色板）。
type printDesign struct {
	ID             string
	NameEN         string
	NameZH         string
	Group          string
	Rail           *printSlot
	Spine          *printSlot
	Header         string // "main"（默认）或 "rail"
	Map            map[string]string
	Palette        printPalette
	Density        printDensity
	PagePatches    map[int]printDensityPatch
	ML, MR, MT, MB float64
	Dir            string
}

func defaultPrintDesign(id string) *printDesign {
	return &printDesign{
		ID:          id,
		Header:      "main",
		Map:         map[string]string{},
		PagePatches: map[int]printDensityPatch{},
		Palette:     printDefaultPalette,
		Density:     printDensity{BodyPt: 10, Lead: 1.42, SecGapMM: 7, EntryGapMM: 4.2},
		ML:          14, MR: 14, MT: 14, MB: 14,
	}
}

// densityFor 取某页数状态下的密度（JSON 的 density.pages.<n> 覆盖 density 平铺值）。
func (d *printDesign) densityFor(target int) printDensity {
	den := d.Density
	pt, ok := d.PagePatches[target]
	if !ok {
		return den
	}
	if pt.BodyPt > 0 {
		den.BodyPt = pt.BodyPt
	}
	if pt.Lead > 0 {
		den.Lead = pt.Lead
	}
	if pt.SecGapMM > 0 {
		den.SecGapMM = pt.SecGapMM
	}
	if pt.EntryGapMM > 0 {
		den.EntryGapMM = pt.EntryGapMM
	}
	return den
}

// marginsFor 取某页数状态下的四边距（mm，已按 G3 收敛）。
func (d *printDesign) marginsFor(target int) (ml, mr, mt, mb float64) {
	ml, mr, mt, mb = d.ML, d.MR, d.MT, d.MB
	if pt, ok := d.PagePatches[target]; ok {
		if pt.ML > 0 {
			ml = pt.ML
		}
		if pt.MR > 0 {
			mr = pt.MR
		}
		if pt.MT > 0 {
			mt = pt.MT
		}
		if pt.MB > 0 {
			mb = pt.MB
		}
	}
	return clampF(ml, printMinMarginMM, 40), clampF(mr, printMinMarginMM, 40),
		clampF(mt, printMinMarginMM, 40), clampF(mb, printMinMarginMM, 40)
}

func (d *printDesign) slotFor(typ string) string {
	if v, ok := d.Map[typ]; ok {
		switch v {
		case "rail":
			if d.Rail != nil {
				return "rail"
			}
		case "wide":
			return "wide"
		case "main":
			return "main"
		}
	}
	return "main"
}

func (d *printDesign) railOn(page int) bool {
	if d.Rail == nil {
		return false
	}
	for _, p := range d.Rail.Pages {
		if p == page {
			return true
		}
	}
	return false
}

func (d *printDesign) spineOn(page int) bool {
	if d.Spine == nil {
		return false
	}
	for _, p := range d.Spine.Pages {
		if p == page {
			return true
		}
	}
	return false
}

// loadPrintDesign 读 <id>.css + <id>.json；CSS 缺失 → ok=false（调用方回退旧渲染器）。
func loadPrintDesign(tplID string) (*printDesign, string, bool) {
	id := strings.ToLower(strings.TrimSpace(tplID))
	dir := printTemplateDir()
	if dir == "" || !printTemplateIDRe.MatchString(id) {
		return nil, "", false
	}
	cssRaw, err := os.ReadFile(filepath.Join(dir, id+".css"))
	if err != nil {
		return nil, "", false
	}
	d := defaultPrintDesign(id)
	d.Dir = dir
	if raw, err := os.ReadFile(filepath.Join(dir, id+".json")); err == nil {
		applyPrintLayoutJSON(d, raw)
	}
	return d, string(cssRaw), true
}

// printTemplateDir 解析模板目录：env 优先，否则从 cwd 向上找 onekey/config/print-templates。
func printTemplateDir() string {
	if v := strings.TrimSpace(os.Getenv(printTplEnv)); v != "" {
		if st, err := os.Stat(v); err == nil && st.IsDir() {
			return v
		}
		return ""
	}
	return findUpPath("onekey/config/print-templates")
}

// findUpPath 从 cwd 向上最多 8 层找 rel（目录或文件）。
func findUpPath(rel string) string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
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

// applyPrintLayoutJSON 宽松解析布局描述；任何字段坏了都只回退该字段（绝不 panic）。
func applyPrintLayoutJSON(d *printDesign, raw []byte) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return
	}
	if s := printStr(doc["name_en"]); s != "" {
		d.NameEN = s
	}
	if s := printStr(doc["name_zh"]); s != "" {
		d.NameZH = s
	}
	if s := printStr(doc["group"]); s != "" {
		d.Group = s
	}

	if slots, ok := doc["slots"].(map[string]any); ok {
		if rawSlot, ok := slots["rail"]; ok {
			if s := parsePrintSlot(rawSlot, []int{1}); s != nil {
				d.Rail = s
			}
		}
		if rawSlot, ok := slots["spine"]; ok {
			if s := parsePrintSlot(rawSlot, []int{1}); s != nil {
				d.Spine = s
			}
		}
		if hs := strings.ToLower(strings.TrimSpace(printStr(slots["header"]))); hs == "rail" {
			d.Header = "rail"
		}
	}

	if mp, ok := doc["map"].(map[string]any); ok {
		for k, v := range mp {
			key := normalizePrintMapKey(k)
			val := strings.ToLower(strings.TrimSpace(printStr(v)))
			if key != "" && (val == "main" || val == "rail" || val == "wide") {
				d.Map[key] = val
			}
		}
	}

	if pal, ok := doc["palette"].(map[string]any); ok {
		if s := printStr(pal["accent"]); s != "" {
			d.Palette.Accent = s
		}
		if s := printStr(pal["line"]); s != "" {
			d.Palette.Line = s
		}
		if s := printStr(pal["ink"]); s != "" {
			d.Palette.Ink = s
		}
		if s := printStr(pal["muted"]); s != "" {
			d.Palette.Muted = s
		}
		if s := printStr(pal["soft"]); s != "" {
			d.Palette.Soft = s
		}
	}

	// 密度：body/lead/sec_gap/entry_gap + 可选 margin/ml/mr/mt/mb/rail_width + pages.<1|2>。
	if den, ok := doc["density"].(map[string]any); ok {
		if v, ok := den["body"]; ok {
			if f := parsePrintPt(v); f > 0 {
				d.Density.BodyPt = clampF(f, printMinBodyPt, printMaxBodyPt)
			}
		}
		if v, ok := den["lead"]; ok {
			if f := parsePrintNum(v); f > 0 {
				d.Density.Lead = clampF(f, printMinLead, printMaxLead)
			}
		}
		if v, ok := den["sec_gap"]; ok {
			if f := parsePrintMM(v); f > 0 {
				d.Density.SecGapMM = clampF(f, 3, 16)
			}
		}
		if v, ok := den["entry_gap"]; ok {
			if f := parsePrintMM(v); f > 0 {
				d.Density.EntryGapMM = clampF(f, 2, 12)
			}
		}
		if v, ok := den["pack"]; ok {
			if f := parsePrintNum(v); f > 0 {
				d.Density.PackCap = clampF(f, 0.45, 1.0)
			}
		}
		if v, ok := den["margin"]; ok {
			if f := parsePrintMM(v); f > 0 {
				m := clampF(f, printMinMarginMM, 40)
				d.ML, d.MR, d.MT, d.MB = m, m, m, m
			}
		}
		for k, dst := range map[string]*float64{"ml": &d.ML, "mr": &d.MR, "mt": &d.MT, "mb": &d.MB} {
			if v, ok := den[k]; ok {
				if f := parsePrintMM(v); f > 0 {
					*dst = clampF(f, printMinMarginMM, 40)
				}
			}
		}
		if pages, ok := den["pages"].(map[string]any); ok {
			for k, raw := range pages {
				n, err := strconv.Atoi(strings.TrimSpace(k))
				if err != nil || n < 1 || n > 2 {
					continue
				}
				pm, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				patch := printDensityPatch{}
				if v, ok := pm["body"]; ok {
					if f := parsePrintPt(v); f > 0 {
						patch.BodyPt = clampF(f, printMinBodyPt, printMaxBodyPt)
					}
				}
				if v, ok := pm["lead"]; ok {
					if f := parsePrintNum(v); f > 0 {
						patch.Lead = clampF(f, printMinLead, printMaxLead)
					}
				}
				if v, ok := pm["sec_gap"]; ok {
					if f := parsePrintMM(v); f > 0 {
						patch.SecGapMM = clampF(f, 3, 16)
					}
				}
				if v, ok := pm["entry_gap"]; ok {
					if f := parsePrintMM(v); f > 0 {
						patch.EntryGapMM = clampF(f, 2, 12)
					}
				}
				if v, ok := pm["margin"]; ok {
					if f := parsePrintMM(v); f > 0 {
						m := clampF(f, printMinMarginMM, 40)
						patch.ML, patch.MR, patch.MT, patch.MB = m, m, m, m
					}
				}
				for mk, dst := range map[string]*float64{"ml": &patch.ML, "mr": &patch.MR, "mt": &patch.MT, "mb": &patch.MB} {
					if v, ok := pm[mk]; ok {
						if f := parsePrintMM(v); f > 0 {
							*dst = clampF(f, printMinMarginMM, 40)
						}
					}
				}
				d.PagePatches[n] = patch
			}
		}
	}
}

func parsePrintSlot(raw any, defaultPages []int) *printSlot {
	switch x := raw.(type) {
	case nil:
		return nil
	case string:
		return &printSlot{WidthCSS: strings.TrimSpace(x), Pages: append([]int{}, defaultPages...)}
	case map[string]any:
		s := &printSlot{WidthCSS: strings.TrimSpace(printStr(x["width"])), Pages: parsePrintPages(x["page"])}
		if len(s.Pages) == 0 {
			s.Pages = append([]int{}, defaultPages...)
		}
		return s
	}
	return nil
}

func parsePrintPages(v any) []int {
	out := []int{}
	add := func(f float64) {
		n := int(math.Round(f))
		if n < 1 || n > 2 {
			return
		}
		for _, p := range out {
			if p == n {
				return
			}
		}
		out = append(out, n)
	}
	switch x := v.(type) {
	case []any:
		for _, it := range x {
			if f := parsePrintNum(it); f > 0 {
				add(f)
			}
		}
	case []int:
		for _, it := range x {
			add(float64(it))
		}
	case nil:
	case any:
		if f := parsePrintNum(x); f > 0 {
			add(f)
		}
	}
	return out
}

func normalizePrintMapKey(k string) string {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "summary", "profile", "objective", "about":
		return "summary"
	case "highlight", "highlights", "achievements", "results":
		return "highlights"
	case "experience", "employment", "work":
		return "experience"
	case "project", "projects":
		return "projects"
	case "education", "academic":
		return "education"
	case "skills", "skill":
		return "skills"
	case "cert", "certs", "certification", "certifications", "license", "licenses":
		return "certs"
	case "award", "awards", "honor", "honors":
		return "awards"
	case "other", "additional", "misc":
		return "other"
	}
	return ""
}

func printStr(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case nil:
		return ""
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

func parsePrintNum(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(strings.ToLower(x), "pt")), 64); err == nil {
			return f
		}
	}
	return 0
}

// parsePrintPt 读 "10.2pt" / 10.2 → pt 值。
func parsePrintPt(v any) float64 {
	if s, ok := v.(string); ok {
		s = strings.ToLower(strings.TrimSpace(s))
		s = strings.TrimSuffix(strings.TrimSuffix(s, "pt"), "px")
		if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
			return f
		}
		return 0
	}
	return parsePrintNum(v)
}

// parsePrintMM 读 "7mm" / "0.28in" / 7 → mm 值。
func parsePrintMM(v any) float64 {
	s, ok := v.(string)
	if !ok {
		return parsePrintNum(v)
	}
	s = strings.ToLower(strings.TrimSpace(s))
	switch {
	case strings.HasSuffix(s, "mm"):
		if f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, "mm")), 64); err == nil {
			return f
		}
	case strings.HasSuffix(s, "cm"):
		if f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, "cm")), 64); err == nil {
			return f * 10
		}
	case strings.HasSuffix(s, "in"):
		if f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, "in")), 64); err == nil {
			return f * 25.4
		}
	case strings.HasSuffix(s, "pt"):
		if f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, "pt")), 64); err == nil {
			return f * printPTtoMM
		}
	default:
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f
		}
	}
	return 0
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// cv 把 mm 里的宽度描述转成 mm（"34%" 需要 contentW）。
func printSlotWidthMM(s *printSlot, contentW float64) float64 {
	if s == nil {
		return 0
	}
	w := strings.ToLower(strings.TrimSpace(s.WidthCSS))
	if w == "" {
		return contentW * 0.34
	}
	if strings.HasSuffix(w, "%") {
		if f, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(w, "%")), 64); err == nil {
			return contentW * clampF(f, 15, 55) / 100
		}
		return contentW * 0.34
	}
	if mm := parsePrintMM(w); mm > 0 {
		return clampF(mm, 20, contentW*0.6)
	}
	return contentW * 0.34
}

/* =====================================================================================
   语言/文本归一化
   ===================================================================================== */

var (
	printDateDashRe = regexp.MustCompile(`(\d)\s*[-–—]\s*(\d)`)
	printDateWordRe = regexp.MustCompile(`(\d)\s*[-–—]\s*(Present|present|Now|now|至今)`)
	printSpaceRe    = regexp.MustCompile(`[ \t\x{00a0}]{2,}`)
)

// normalizeDateDash 把 "2022 - 2025" 统一成 en dash（契约 §1）。
func normalizeDateDash(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	s = printDateDashRe.ReplaceAllString(s, "$1 – $2")
	s = printDateWordRe.ReplaceAllString(s, "$1 – $2")
	s = strings.ReplaceAll(s, " - ", " – ")
	return s
}

// normalizeLatinCJK 在拉丁字母/数字与 CJK 之间补一个空格（AI平台 → AI 平台），
// 并把连续空格压成一个；全角标点不参与补空格（避免 "（ AI" 这种脏空格）。
func normalizeLatinCJK(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 4)
	var prev rune
	first := true
	for _, r := range s {
		if !first && printNeedCJKSpace(prev, r) {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		prev = r
		first = false
	}
	return printSpaceRe.ReplaceAllString(strings.TrimSpace(b.String()), " ")
}

func printNeedCJKSpace(a, b rune) bool {
	if unicode.IsSpace(a) || unicode.IsSpace(b) {
		return false
	}
	aLatin := printIsLatinDigit(a)
	bLatin := printIsLatinDigit(b)
	aCJK := printIsCJK(a)
	bCJK := printIsCJK(b)
	return (aLatin && bCJK) || (aCJK && bLatin)
}

func printIsLatinDigit(r rune) bool {
	return r < 0x2E80 && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

func printIsCJK(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) || unicode.Is(unicode.Hangul, r)
}

func printSectionType(s Section) string {
	key := strings.ToLower(strings.TrimSpace(s.Type + " " + s.ID + " " + s.Title))
	switch {
	case strings.Contains(key, "skill"):
		return "skills"
	case strings.Contains(key, "experience") || strings.Contains(key, "employment") || strings.Contains(key, "work"):
		return "experience"
	case strings.Contains(key, "project"):
		return "projects"
	case strings.Contains(key, "education") || strings.Contains(key, "academic"):
		return "education"
	case strings.Contains(key, "certif") || strings.Contains(key, "license") || strings.Contains(key, "award") || strings.Contains(key, "honor"):
		if strings.Contains(key, "certif") || strings.Contains(key, "license") {
			return "certs"
		}
		return "awards"
	case strings.Contains(key, "summary") || strings.Contains(key, "profile") || strings.Contains(key, "objective") || strings.Contains(key, "about"):
		return "summary"
	case strings.Contains(key, "leader") || strings.Contains(key, "activit") || strings.Contains(key, "involve") || strings.Contains(key, "volunteer"):
		return "leadership"
	case strings.Contains(key, "highlight") || strings.Contains(key, "achiev") || strings.Contains(key, "result"):
		return "highlights"
	}
	switch strings.ToLower(s.Type) {
	case "paragraphs", "paragraph", "text":
		return "summary"
	case "bullets", "list", "items":
		return "highlights"
	}
	return "other"
}

func printSectionOrderRank(order []string, typ string) int {
	for i, t := range order {
		if t == typ {
			return i
		}
	}
	return len(order) - 1
}

/* =====================================================================================
   技能归一化（引擎级，20 套共享）
   ===================================================================================== */

type printSkillRow struct {
	Label  string
	Values []string
}

func collectPrintSkillRows(secs []Section) []printSkillRow {
	rows := []printSkillRow{}
	for _, s := range secs {
		if len(s.Groups) > 0 {
			for _, g := range s.Groups {
				if strings.TrimSpace(g.Label) != "" {
					rows = append(rows, printSkillRow{Label: g.Label, Values: append([]string{}, g.Items...)})
					continue
				}
				for _, it := range g.Items {
					rows = append(rows, parsePrintSkillRow(it))
				}
			}
			continue
		}
		for _, it := range s.Items {
			rows = append(rows, parsePrintSkillRow(it))
		}
	}
	return rows
}

func parsePrintSkillRow(text string) printSkillRow {
	t := strings.TrimSpace(text)
	for _, sep := range []string{"：", ":"} {
		if i := strings.Index(t, sep); i > 0 && i <= 40 {
			label := strings.TrimSpace(t[:i])
			val := strings.TrimSpace(t[i+len(sep):])
			if label != "" && val != "" {
				return printSkillRow{Label: label, Values: []string{val}}
			}
		}
	}
	if t == "" {
		return printSkillRow{}
	}
	return printSkillRow{Values: []string{t}}
}

// normalizeSkillRows 把同名/包含关系的技能组合并成较短规范名、条目去重、最多 6 组，
// 超出的组合并进第 6 组（值全部保留，不丢）。
func normalizeSkillRows(rows []printSkillRow) []printSkillRow {
	// 1) 文本归一：拉丁/CJK 空格、去空。
	clean := make([]printSkillRow, 0, len(rows))
	for _, r := range rows {
		l := normalizeLatinCJK(strings.TrimSuffix(strings.TrimSpace(r.Label), "："))
		vals := make([]string, 0, len(r.Values))
		for _, v := range r.Values {
			v = normalizeLatinCJK(v)
			if v != "" {
				vals = append(vals, v)
			}
		}
		if l == "" && len(vals) == 0 {
			continue
		}
		clean = append(clean, printSkillRow{Label: l, Values: vals})
	}

	// 2) 包含关系合并：AI平台产品 / AI平台 → AI 平台；商业化增长 / 商业化 → 商业化。
	out := make([]printSkillRow, 0, len(clean))
	for _, r := range clean {
		merged := false
		for i := range out {
			if printSkillLabelMerge(out[i].Label, r.Label) {
				long, short := out[i].Label, r.Label
				if len([]rune(printCompact(out[i].Label))) <= len([]rune(printCompact(r.Label))) {
					short, long = out[i].Label, r.Label
				}
				_ = long
				out[i].Label = short
				out[i].Values = mergePrintValues(out[i].Values, r.Values)
				merged = true
				break
			}
		}
		if merged {
			continue
		}
		// 2b) 完全同名的空标签行只保留一次。
		dup := false
		for i := range out {
			if printCompact(out[i].Label) == printCompact(r.Label) && printCompact(r.Label) != "" {
				out[i].Values = mergePrintValues(out[i].Values, r.Values)
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		r.Values = mergePrintValues(r.Values, nil)
		out = append(out, r)
	}

	// 3) 最多 6 组：第 6 组吸收其余组（值全保留）。
	if len(out) > 6 {
		head := out[:5]
		tail := out[5:]
		merged := printSkillRow{Label: tail[0].Label, Values: append([]string{}, tail[0].Values...)}
		for _, r := range tail[1:] {
			merged.Values = append(merged.Values, r.Values...)
		}
		merged.Values = mergePrintValues(merged.Values, nil)
		out = append(head, merged)
	}
	return out
}

func printCompact(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsSpace(r) || r == '：' || r == ':' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// printSkillLabelMerge 两个非空标签是否有包含关系（compact 形式）。
func printSkillLabelMerge(a, b string) bool {
	ca, cb := printCompact(a), printCompact(b)
	if ca == "" || cb == "" || ca == cb {
		return false
	}
	return strings.Contains(ca, cb) || strings.Contains(cb, ca)
}

// mergePrintValues 合并技能值并去重（按 , ， 、 ; ； 切 token）。
func mergePrintValues(a, b []string) []string {
	tokens := make([]string, 0, len(a)+len(b))
	seen := map[string]bool{}
	for _, raw := range append(append([]string{}, a...), b...) {
		for _, tok := range strings.FieldsFunc(raw, func(r rune) bool {
			return r == ',' || r == '，' || r == '、' || r == ';' || r == '；'
		}) {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			key := printCompact(tok)
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			tokens = append(tokens, tok)
		}
	}
	return tokens
}

func printSkillRowText(r printSkillRow) (label, value string) {
	label = strings.TrimSpace(r.Label)
	value = strings.Join(r.Values, ", ")
	return label, value
}

/* =====================================================================================
   版面度量 + 估算
   ===================================================================================== */

type printMetrics struct {
	PW, PH           float64
	ML, MR, MT, MB   float64
	ContentW         float64
	BodyPt, Lead     float64
	SecGap, EntryGap float64
	LiGap            float64 // 要点之间（mm）
	SecHeadGap       float64 // 章节标题→首条（mm）
	RailFrac         float64
}

func printPaperSize(paper string) (float64, float64) {
	if NormalizePrintPaper(paper) == "a4" {
		return printA4W, printA4H
	}
	return printLetterW, printLetterH
}

func printMetricsFrom(d *printDesign, den printDensity, paper string, target int) printMetrics {
	pw, ph := printPaperSize(paper)
	ml, mr, mt, mb := d.marginsFor(target)
	if den.MarginMM > 0 {
		m := clampF(den.MarginMM, printMinMarginMM, 40)
		ml, mr, mt, mb = m, m, m, m
	}
	liGap := den.LiGapMM
	if liGap <= 0 {
		liGap = 0.9
	}
	secHeadGap := den.SecHeadGapMM
	if secHeadGap <= 0 {
		secHeadGap = 2.8
	}
	return printMetrics{
		PW: pw, PH: ph,
		ML: ml, MR: mr, MT: mt, MB: mb,
		ContentW:   pw - ml - mr,
		BodyPt:     den.BodyPt,
		Lead:       den.Lead,
		SecGap:     den.SecGapMM,
		EntryGap:   den.EntryGapMM,
		LiGap:      liGap,
		SecHeadGap: secHeadGap,
	}
}

// lineMM 正文行高（mm）。
func (m printMetrics) lineMM() float64 { return m.BodyPt * m.Lead * printPTtoMM }

// bulletPt 要点字号：设计阶梯 .98em，但 G2 硬门槛正文 ≥9.5pt，降密度时不得低于 9.5。
func (m printMetrics) bulletPt() float64 {
	return math.Max(printMinBodyPt, m.BodyPt*printBulletEm)
}

// cap1 第 1 页内容区高度（mm，已扣四边距）。
func (m printMetrics) cap1() float64 {
	return m.PH - max(m.MT, printMinMarginMM) - max(m.MB, printMinMarginMM)
}

// cap2 第 2 页内容区高度：顶部至少 19mm 让给 running head。
func (m printMetrics) cap2() float64 {
	return m.PH - max(m.MT, printRunningHeadReserveMM) - max(m.MB, printMinMarginMM)
}

// printDensityLadder 从模板 JSON 的密度往下走 4 档（正文不低于 9.5pt，行距不低于 1.25）。
func printDensityLadder(base printDensity) []printDensity {
	base.BodyPt = clampF(base.BodyPt, printMinBodyPt, printMaxBodyPt)
	base.Lead = clampF(base.Lead, printMinLead, printMaxLead)
	ladder := []printDensity{base}
	steps := []struct{ body, lead, gap float64 }{
		{0.99, 0.97, 0.93},
		{0.97, 0.94, 0.86},
		{0.95, 0.90, 0.80},
		{0.95, 0.86, 0.74},
	}
	for _, s := range steps {
		cand := printDensity{
			BodyPt:     clampF(math.Max(printMinBodyPt, base.BodyPt*s.body), printMinBodyPt, printMaxBodyPt),
			Lead:       clampF(math.Max(printMinLead, base.Lead*s.lead), printMinLead, printMaxLead),
			SecGapMM:   clampF(math.Max(3.0, base.SecGapMM*s.gap), 3, 16),
			EntryGapMM: clampF(math.Max(2.2, base.EntryGapMM*s.gap), 2, 12),
		}
		last := ladder[len(ladder)-1]
		if cand == last {
			continue
		}
		ladder = append(ladder, cand)
	}
	// 绝对下限：正文 9.5pt / 行距 1.25（G2 硬门槛）+ 13mm 边距（G3 下限 12.7），
	// 要点/章节标题间距再收紧一点：既能让"下一个完整条目"塞进第 1 页（G6），也不裁内容。
	floorDen := printDensity{
		BodyPt:       printMinBodyPt,
		Lead:         printMinLead,
		SecGapMM:     clampF(base.SecGapMM*0.60, 3, 16),
		EntryGapMM:   clampF(base.EntryGapMM*0.62, 2.2, 12),
		LiGapMM:      0.6,
		SecHeadGapMM: 2.2,
		MarginMM:     13.0,
	}
	if ladder[len(ladder)-1] != floorDen {
		ladder = append(ladder, floorDen)
	}
	return ladder
}

// printEmWidth 粗略的文本宽度（em）：Helvetica/Arial 一类无衬线 + CJK 全角。
func printEmWidth(s string, bold bool) float64 {
	total := 0.0
	for _, r := range s {
		total += printCharEm(r)
	}
	if bold {
		total *= 1.055
	}
	return total
}

func printCharEm(r rune) float64 {
	switch {
	case printIsCJK(r) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF01 && r <= 0xFF60):
		return 1.0
	case r == ' ':
		return 0.24
	case r >= '0' && r <= '9':
		return 0.54
	case r >= 'A' && r <= 'Z':
		return 0.62
	case r >= 'a' && r <= 'z':
		return 0.46
	case r == '.' || r == ',' || r == ':' || r == ';' || r == '\'' || r == '’' || r == '`' || r == '!':
		return 0.26
	case r == '–' || r == '—' || r == '-':
		return 0.38
	case r == '/' || r == '\\' || r == '(' || r == ')':
		return 0.35
	case r == '·':
		return 0.3
	case r == '%':
		return 0.89
	case r == '@':
		return 0.9
	case r == '&':
		return 0.72
	default:
		return 0.55
	}
}

// printLines 估算在 widthMM 宽度、fontPt 字号下要占几行（按 Helvetica 平均字宽标定）。
func printLines(em, widthMM, fontPt float64) int {
	if em <= 0 {
		return 1
	}
	if widthMM < 8 {
		widthMM = 8
	}
	total := em * fontPt * printPTtoMM
	n := int(math.Ceil(total / widthMM))
	if n < 1 {
		n = 1
	}
	return n
}

// printSecHeadMM 章节标题（含下边线/下边距）高度。
func printSecHeadMM(m printMetrics) float64 {
	pt := m.BodyPt * printSecEm
	return pt*1.25*printPTtoMM + 1.2 + 0.18 + m.SecHeadGap
}

func printRailTitleMM() float64 {
	return printRailPt*1.25*printPTtoMM + 1.0 + 0.18 + 1.5 + 4.0 // 标题 + 间距 + .blk 的 margin-bottom
}

/* =====================================================================================
   DOM 模型
   ===================================================================================== */

// printGapUnits 记录一个块里可"留白拉伸"的间距数量（G6：2 页装不满时按比例放大间距填满）。
type printGapUnits struct {
	Entry int // .entry 的 margin-bottom
	Li    int // .bul li 的 margin-bottom
	Head  int // .sec-t 的 margin-bottom
	Sec   int // .sec 的 margin-bottom（每节最后一块记 1）
}

func (g printGapUnits) mm(m printMetrics) float64 {
	return float64(g.Entry)*m.EntryGap + float64(g.Li)*m.LiGap +
		float64(g.Head)*m.SecHeadGap + float64(g.Sec)*m.SecGap
}

type printChunk struct {
	HTML string
	Head bool
	Gaps printGapUnits
	H    func(widthMM float64, m printMetrics) float64
}

type printSec struct {
	Type   string
	Label  string
	Num    string
	Wide   bool
	Chunks []printChunk
}

type printRailBlk struct {
	HTML string
	H    func(widthMM float64, m printMetrics) float64
}

type printDOM struct {
	tplID        string
	name         string
	title        string
	runningHead  string
	headerInRail bool
	hdrHTML      string
	hdrH         func(widthMM float64, m printMetrics) float64
	railSlot     *printSlot
	secs         []printSec
	rail         []printRailBlk
	railPages    []int
	spinePages   []int
	packCap      float64 // >0：2 页模式 p1 装页上限（模板估不准时调小，交给均衡器回填）
}

type printFlatRef struct {
	Sec, Idx int
}

func (dom *printDOM) flatten() []printFlatRef {
	out := make([]printFlatRef, 0, 16)
	for si := range dom.secs {
		for ci := range dom.secs[si].Chunks {
			out = append(out, printFlatRef{Sec: si, Idx: ci})
		}
	}
	return out
}

func (dom *printDOM) railOn(page int) bool {
	if len(dom.rail) == 0 {
		return false
	}
	for _, p := range dom.railPages {
		if p == page {
			return true
		}
	}
	return false
}

func (dom *printDOM) spineOn(page int) bool {
	for _, p := range dom.spinePages {
		if p == page {
			return true
		}
	}
	return false
}

/* =====================================================================================
   构建 DOM
   ===================================================================================== */

func buildPrintDOM(r *Resume, d *printDesign) *printDOM {
	dom := &printDOM{
		tplID:        d.ID,
		name:         strings.TrimSpace(r.Name),
		title:        strings.TrimSpace(r.Headline),
		headerInRail: d.Header == "rail",
		railSlot:     d.Rail,
		packCap:      d.Density.PackCap,
	}
	if d.Rail != nil {
		dom.railPages = append([]int{}, d.Rail.Pages...)
	}
	if d.Spine != nil {
		dom.spinePages = append([]int{}, d.Spine.Pages...)
	}

	// running head：Name · Title（契约 §1，8.4pt #8C8C8F 由 CSS 给）。
	switch {
	case dom.name != "" && dom.title != "":
		dom.runningHead = dom.name + " · " + dom.title
	case dom.name != "":
		dom.runningHead = dom.name
	default:
		dom.runningHead = dom.title
	}

	// ---- header ----
	var hb strings.Builder
	hb.WriteString(`<header class="hdr">`)
	if dom.name != "" {
		hb.WriteString(`<h1 class="hdr-name">` + esc(dom.name) + `</h1>`)
	}
	if dom.title != "" {
		hb.WriteString(`<p class="hdr-title">` + esc(dom.title) + `</p>`)
	}
	contact := printContactSpans(r)
	if contact != "" {
		hb.WriteString(`<p class="hdr-contact">` + contact + `</p>`)
	}
	links := printLinks(r)
	if links != "" {
		hb.WriteString(`<ul class="hdr-links">` + links + `</ul>`)
	}
	hb.WriteString(`</header>`)
	dom.hdrHTML = hb.String()

	nameEm := printEmWidth(dom.name, true)
	titleEm := printEmWidth(dom.title, false)

	var contactEm float64
	if contact != "" {
		contactEm = printEmWidth(r.ContactsLinePlain(), false)
	}
	var linksEm float64
	if links != "" {
		for _, l := range append(append([]string{}, r.Links...), "") {
			linksEm += printEmWidth(l, false) + 3.0 // 3mm margin-right
		}
	}
	dom.hdrH = func(widthMM float64, m printMetrics) float64 {
		h := 0.0
		if dom.name != "" {
			h += float64(printLines(nameEm, widthMM, m.BodyPt*printNameEm)) * (m.BodyPt * printNameEm * 1.05 * printPTtoMM)
		}
		if dom.title != "" {
			h += 1.2 + float64(printLines(titleEm, widthMM, m.BodyPt*printTitleEm))*(m.BodyPt*printTitleEm*1.25*printPTtoMM)
		}
		if contact != "" {
			h += 1.8 + float64(printLines(contactEm, widthMM, m.BodyPt*printContactEm))*(m.BodyPt*printContactEm*1.5*printPTtoMM)
		}
		if links != "" {
			h += 1.2 + float64(printLines(linksEm, widthMM, m.BodyPt*printLinkEm))*(m.BodyPt*printLinkEm*1.5*printPTtoMM)
		}
		return h + 5.0 // .hdr margin-bottom（与 _scaffold.css 一致；模板可用 CSS 覆盖，估算按 5mm）
	}

	// ---- sections（先按规范顺序排序；skills 合并为一处）----
	typed := make([]printTypedSec, 0, len(r.Sections))
	skills := []Section{}
	for _, s := range r.Sections {
		typ := printSectionType(s)
		if typ == "skills" {
			skills = append(skills, s)
			if len(skills) > 1 {
				continue
			}
		}
		typed = append(typed, printTypedSec{typ: typ, sec: s})
	}
	stage := printStageOf(r)
	typed = stableSortTyped(typed, printOrderFor(stage))

	skillRows := normalizeSkillRows(collectPrintSkillRows(skills))

	num := 0
	for _, ts := range typed {
		typ := ts.typ
		sec := ts.sec
		if typ == "skills" && len(skillRows) == 0 {
			continue
		}
		label := printSectionLabels[typ]
		// 用户自己的**英文**章节名优先（Leadership / Selected Results / Achievements / Certifications…）：
		// 章节名是内容不是样式，强行归一会把 "Leadership" 印成 "Awards"。
		// 中文标题仍归一到英文规范名（产品只上架北美，中文只是兼容输入，混排会破英文版面）。
		if t := strings.TrimSpace(sec.Title); t != "" && !printHasCJK(t) {
			label = t
		}
		if label == "" {
			label = strings.TrimSpace(sec.DisplayTitle())
			if label == "" {
				label = "Additional"
			}
		}
		slot := d.slotFor(typ)
		if slot == "rail" {
			blocks := buildPrintRailBlocks(typ, label, sec, skillRows)
			dom.rail = append(dom.rail, blocks...)
			continue
		}

		num++
		ps := printSec{Type: typ, Label: label, Num: fmt.Sprintf("%02d", num), Wide: slot == "wide"}
		ps.Chunks = buildPrintMainChunks(typ, label, sec, skillRows)
		addHeadHeightToChunks(ps.Chunks)
		if len(ps.Chunks) > 0 {
			dom.secs = append(dom.secs, ps)
		} else {
			num--
		}
	}
	return dom
}

type printTypedSec struct {
	typ string
	sec Section
}

// stableSortTyped 按契约章节顺序稳定排序（插入排序，20 以内的数组足够）。
func stableSortTyped(list []printTypedSec, order []string) []printTypedSec {
	out := append([]printTypedSec{}, list...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && printSectionOrderRank(order, out[j].typ) < printSectionOrderRank(order, out[j-1].typ); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func printContactSpans(r *Resume) string {
	parts := []string{}
	parts = append(parts, r.Contacts...)
	if loc := strings.TrimSpace(r.Location); loc != "" {
		parts = append(parts, loc)
	}
	if wa := strings.TrimSpace(r.WorkAuthorization); wa != "" {
		parts = append(parts, wa)
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		out = append(out, `<span class="c">`+esc(p)+`</span>`)
	}
	return strings.Join(out, " · ")
}

func printLinks(r *Resume) string {
	out := make([]string, 0, len(r.Links))
	for _, l := range r.Links {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		out = append(out, `<li>`+esc(l)+`</li>`)
	}
	return strings.Join(out, "")
}

// ContactsLinePlain 用于高度估算的纯文本（与 printContactSpans 同源）。
func (r *Resume) ContactsLinePlain() string {
	parts := []string{}
	parts = append(parts, r.Contacts...)
	if loc := strings.TrimSpace(r.Location); loc != "" {
		parts = append(parts, loc)
	}
	if wa := strings.TrimSpace(r.WorkAuthorization); wa != "" {
		parts = append(parts, wa)
	}
	return strings.Join(parts, " · ")
}

/* =====================================================================================
   章节块构建
   ===================================================================================== */

// buildPrintMainChunks 把主栏章节切成原子块：
//   - 有 entries 的章节：标题 + 首条 entry 同块（G12），其余每条 entry 一块；
//   - 列表/技能：标题 + 首组一块，其余每 3 条一组（块越小，装页填充率越高、裁得越少）；
//   - 段落：标题 + 首段一块，其余每段一块。
func buildPrintMainChunks(typ, label string, sec Section, skillRows []printSkillRow) []printChunk {
	switch {
	case typ == "skills":
		return printBulletChunksFromRows(skillRows)
	case len(sec.Entries) > 0:
		chunks := make([]printChunk, 0, len(sec.Entries))
		for i, e := range sec.Entries {
			chunks = append(chunks, printEntryChunk(e, i, i == 0))
		}
		addSecGapToLast(chunks)
		return chunks
	case typ == "summary" || (len(sec.Entries) == 0 && len(sec.Items) > 0 && typ == "other"):
		return printParagraphChunks(sec)
	default:
		return printBulletChunks(sec.Items)
	}
}

func addSecGapToLast(chunks []printChunk) {
	if len(chunks) == 0 {
		return
	}
	last := &chunks[len(chunks)-1]
	last.Gaps.Sec = 1
	old := last.H
	last.H = func(w float64, m printMetrics) float64 { return old(w, m) + m.SecGap }
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// addHeadHeightToChunks 把章节标题（.sec-t）高度算进带 Head 标记的块。
func addHeadHeightToChunks(chunks []printChunk) {
	for i := range chunks {
		if !chunks[i].Head {
			continue
		}
		old := chunks[i].H
		chunks[i].H = func(w float64, m printMetrics) float64 { return old(w, m) + printSecHeadMM(m) }
	}
}

func printParagraphChunks(sec Section) []printChunk {
	items := make([]string, 0, len(sec.Items))
	for _, it := range sec.Items {
		if it = strings.TrimSpace(it); it != "" {
			items = append(items, it)
		}
	}
	chunks := make([]printChunk, 0, len(items))
	for i, it := range items {
		em := printEmWidth(it, false)
		html := `<p class="sec-p">` + esc(it) + `</p>`
		chunks = append(chunks, printChunk{HTML: html, Head: i == 0, Gaps: printGapUnits{Head: boolInt(i == 0)},
			H: func(w float64, m printMetrics) float64 {
				return float64(printLines(em, w, m.BodyPt))*m.lineMM() + 1.4
			}})
	}
	addSecGapToLast(chunks)
	return chunks
}

// printBulletChunks 列表类章节：每 3 条一块，首块带标题。
func printBulletChunks(items []string) []printChunk {
	list := make([]string, 0, len(items))
	for _, it := range items {
		if it = strings.TrimSpace(it); it != "" {
			list = append(list, it)
		}
	}
	const per = 3
	chunks := make([]printChunk, 0, (len(list)+per-1)/per)
	for start := 0; start < len(list); start += per {
		end := min(start+per, len(list))
		var b strings.Builder
		b.WriteString(`<ul class="bul">`)
		ems := make([]float64, 0, end-start)
		for _, it := range list[start:end] {
			b.WriteString(`<li>` + esc(it) + `</li>`)
			ems = append(ems, printEmWidth(it, false))
		}
		b.WriteString(`</ul>`)
		chunks = append(chunks, printChunk{HTML: b.String(), Head: start == 0,
			Gaps: printGapUnits{Head: boolInt(start == 0), Li: len(ems)},
			H: func(w float64, m printMetrics) float64 {
				h := 1.4 // .bul margin-top
				bl := m.bulletPt() * printBulletLead * printPTtoMM
				for _, em := range ems {
					h += float64(printLines(em, w-3.4, m.bulletPt()))*bl + m.LiGap
				}
				return h
			}})
	}
	addSecGapToLast(chunks)
	return chunks
}

// printBulletChunksFromRows 技能：每 3 行一块，首块带标题。
func printBulletChunksFromRows(rows []printSkillRow) []printChunk {
	const per = 3
	chunks := make([]printChunk, 0, (len(rows)+per-1)/per)
	for start := 0; start < len(rows); start += per {
		end := min(start+per, len(rows))
		chunk := rows[start:end]
		var b strings.Builder
		labelEm := make([]float64, 0, len(chunk))
		valueEm := make([]float64, 0, len(chunk))
		b.WriteString(`<ul class="bul">`)
		for _, r := range chunk {
			label, value := printSkillRowText(r)
			b.WriteString(`<li>`)
			if label != "" {
				b.WriteString(`<span class="sk-l">` + esc(label) + `</span>`)
				if value != "" {
					b.WriteString(` `)
				}
			}
			if value != "" {
				b.WriteString(`<span class="sk-v">` + esc(value) + `</span>`)
			}
			b.WriteString(`</li>`)
			labelEm = append(labelEm, printEmWidth(label, true))
			valueEm = append(valueEm, printEmWidth(value, false))
		}
		b.WriteString(`</ul>`)
		chunks = append(chunks, printChunk{HTML: b.String(), Head: start == 0,
			Gaps: printGapUnits{Head: boolInt(start == 0), Li: len(labelEm)},
			H: func(w float64, m printMetrics) float64 {
				h := 1.4 // .bul margin-top
				bl := m.bulletPt() * printBulletLead * printPTtoMM
				for i := range labelEm {
					h += float64(printLines(labelEm[i]+valueEm[i]+0.3, w-3.4, m.bulletPt()))*bl + m.LiGap
				}
				return h
			}})
	}
	addSecGapToLast(chunks)
	return chunks
}

func printEntryChunk(e Entry, idx int, head bool) printChunk {
	org := strings.TrimSpace(e.Organization)
	if org == "" {
		org = strings.TrimSpace(e.Institution)
	}
	role := strings.TrimSpace(e.Role)
	if role == "" {
		role = strings.TrimSpace(e.Credential)
	}
	metaParts := []string{}
	if p := normalizeDateDash(e.Period); p != "" {
		metaParts = append(metaParts, p)
	}
	if l := strings.TrimSpace(e.Location); l != "" {
		metaParts = append(metaParts, l)
	}
	meta := strings.Join(metaParts, " · ")

	var b strings.Builder
	b.WriteString(fmt.Sprintf(`<article class="entry" data-i="%d">`, idx))
	b.WriteString(`<div class="e-head">`)
	if org != "" {
		b.WriteString(`<span class="e-org">` + esc(org) + `</span>`)
	}
	if role != "" {
		b.WriteString(`<span class="e-role">` + esc(role) + `</span>`)
	}
	if meta != "" {
		b.WriteString(`<span class="e-meta">` + esc(meta) + `</span>`)
	}
	b.WriteString(`</div>`)
	paraEm := make([]float64, 0, len(e.Summary))
	for _, p := range e.Summary {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		b.WriteString(`<p class="e-p">` + esc(p) + `</p>`)
		paraEm = append(paraEm, printEmWidth(p, false))
	}
	bullEm := make([]float64, 0, len(e.Bullets))
	if len(e.Bullets) > 0 {
		b.WriteString(`<ul class="bul">`)
		for _, it := range e.Bullets {
			it = strings.TrimSpace(it)
			if it == "" {
				continue
			}
			b.WriteString(`<li>` + esc(it) + `</li>`)
			bullEm = append(bullEm, printEmWidth(it, false))
		}
		b.WriteString(`</ul>`)
	}
	for _, d := range e.Details {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		b.WriteString(`<p class="e-p">` + esc(d) + `</p>`)
		paraEm = append(paraEm, printEmWidth(d, false))
	}
	b.WriteString(`</article>`)

	headEm := printEmWidth(org+" "+role, true) + printEmWidth(meta, false)*0.95

	return printChunk{HTML: b.String(), Head: head,
		Gaps: printGapUnits{Entry: 1, Head: boolInt(head), Li: len(bullEm)},
		H: func(w float64, m printMetrics) float64 {
			bodyLine := m.lineMM()
			headPt := m.BodyPt * printOrgEm
			headLine := headPt * 1.25 * printPTtoMM
			bulletLine := m.bulletPt() * printBulletLead * printPTtoMM
			h := 1.4 // .e-head margin-bottom（条目头→首要点）
			if org != "" || role != "" || meta != "" {
				h += float64(printLines(headEm, w, headPt)) * headLine
			}
			for _, em := range paraEm {
				h += float64(printLines(em, w, m.BodyPt))*bodyLine + 1.4
			}
			if len(bullEm) > 0 {
				h += 1.4 // .bul margin-top
			}
			for _, em := range bullEm {
				h += float64(printLines(em, w-3.4, m.bulletPt()))*bulletLine + m.LiGap
			}
			return h + m.EntryGap
		}}
}

// buildPrintRailBlocks 侧栏块（.blk[data-kind]）：技能一行一组，教育/证书/荣誉/列表按块切分。
func buildPrintRailBlocks(typ, label string, sec Section, skillRows []printSkillRow) []printRailBlk {
	blocks := []printRailBlk{}
	kind := typ
	if kind == "highlights" {
		kind = "highlights"
	}

	switch {
	case typ == "skills":
		// 技能按 4 行一块切（超长技能表在 rail 里也能装页）。
		const per = 4
		for start := 0; start < len(skillRows); start += per {
			end := min(start+per, len(skillRows))
			chunk := skillRows[start:end]
			var b strings.Builder
			b.WriteString(`<div class="blk" data-kind="skills">`)
			if start == 0 {
				b.WriteString(`<h3 class="blk-t">` + esc(label) + `</h3>`)
			}
			labelEm := make([]float64, 0, len(chunk))
			valueEm := make([]float64, 0, len(chunk))
			for _, r := range chunk {
				l, v := printSkillRowText(r)
				b.WriteString(`<div class="blk-row">`)
				if l != "" {
					b.WriteString(`<span class="blk-l">` + esc(l) + `</span>`)
					if v != "" {
						b.WriteString(` `)
					}
				}
				if v != "" {
					b.WriteString(`<span class="blk-v">` + esc(v) + `</span>`)
				}
				b.WriteString(`</div>`)
				labelEm = append(labelEm, printEmWidth(l, true))
				valueEm = append(valueEm, printEmWidth(v, false))
			}
			b.WriteString(`</div>`)
			blocks = append(blocks, printRailBlk{HTML: b.String(), H: func(w float64, m printMetrics) float64 {
				line := printRailPt * printRailLead * printPTtoMM
				h := 4.0
				if start == 0 {
					h += printRailTitleMM()
				}
				for i := range labelEm {
					h += float64(printLines(labelEm[i]+valueEm[i]+0.3, w, printRailPt))*line + 1.4
				}
				return h
			}})
		}

	case len(sec.Entries) > 0:
		for i, e := range sec.Entries {
			org := strings.TrimSpace(e.Organization)
			if org == "" {
				org = strings.TrimSpace(e.Institution)
			}
			cred := strings.TrimSpace(e.Role)
			if cred == "" {
				cred = strings.TrimSpace(e.Credential)
			}
			meta := normalizeDateDash(e.Period)
			if loc := strings.TrimSpace(e.Location); loc != "" {
				if meta != "" {
					meta += " · "
				}
				meta += loc
			}
			var b strings.Builder
			b.WriteString(`<div class="blk" data-kind="` + esc(kind) + `">`)
			if i == 0 {
				b.WriteString(`<h3 class="blk-t">` + esc(label) + `</h3>`)
			}
			b.WriteString(`<div class="blk-e">`)
			if org != "" {
				b.WriteString(`<span class="blk-e-t">` + esc(org) + `</span>`)
			}
			if cred != "" {
				b.WriteString(`<span class="blk-e-m">` + esc(cred) + `</span>`)
			}
			if meta != "" {
				b.WriteString(`<span class="blk-e-m">` + esc(meta) + `</span>`)
			}
			b.WriteString(`</div>`)
			if len(e.Summary) > 0 {
				b.WriteString(`<div class="blk-p">`)
				for _, p := range e.Summary {
					b.WriteString(`<span class="blk-e-m">` + esc(p) + `</span>`)
				}
				b.WriteString(`</div>`)
			}
			b.WriteString(`</div>`)
			orgEm := printEmWidth(org, true)
			credEm := printEmWidth(cred, false)
			metaEm := printEmWidth(meta, false)
			first := i == 0
			blocks = append(blocks, printRailBlk{HTML: b.String(), H: func(w float64, m printMetrics) float64 {
				line := printRailPt * printRailLead * printPTtoMM
				h := 4.0
				if first {
					h += printRailTitleMM()
				}
				if org != "" {
					h += float64(printLines(orgEm, w, printRailPt))*line + 0.2
				}
				if cred != "" {
					h += float64(printLines(credEm, w, printRailPt)) * line
				}
				if meta != "" {
					h += float64(printLines(metaEm, w, printRailPt)) * line
				}
				return h + 1.4
			}})
		}

	default:
		items := append([]string{}, sec.Items...)
		const per = 4
		for start := 0; start < len(items); start += per {
			end := min(start+per, len(items))
			chunk := items[start:end]
			var b strings.Builder
			b.WriteString(`<div class="blk" data-kind="` + esc(kind) + `">`)
			if start == 0 {
				b.WriteString(`<h3 class="blk-t">` + esc(label) + `</h3>`)
			}
			b.WriteString(`<ul class="blk-ul">`)
			ems := make([]float64, 0, len(chunk))
			for _, it := range chunk {
				it = strings.TrimSpace(it)
				if it == "" {
					continue
				}
				b.WriteString(`<li>` + esc(it) + `</li>`)
				ems = append(ems, printEmWidth(it, false))
			}
			b.WriteString(`</ul></div>`)
			first := start == 0
			blocks = append(blocks, printRailBlk{HTML: b.String(), H: func(w float64, m printMetrics) float64 {
				line := printRailPt * printRailLead * printPTtoMM
				h := 4.0
				if first {
					h += printRailTitleMM()
				}
				for _, em := range ems {
					h += float64(printLines(em, w-2.6, printRailPt))*line + 1.0
				}
				return h
			}})
		}
	}
	return blocks
}

/* =====================================================================================
   装页（引擎控制 1–2 页）
   ===================================================================================== */

type printPlan struct {
	mainPage []int // 0 = pg1, 1 = pg2, -1 = 裁掉（1 页模式不再裁，见 choosePrintPlan）
	railPage []int
	dropped  int
	dense    int        // 1 = .dense，2 = .denser（引擎兜底密度，模板用 .doc.dense/.denser 收紧）
	fill     [2]float64 // 每页的留白拉伸系数（--fill，1 = 不拉伸）
}

func (p printPlan) pageHasMain(page int) bool {
	for _, v := range p.mainPage {
		if v == page {
			return true
		}
	}
	return false
}

// choosePrintPlan 逐级降密度直到装得下 1/2 页；都不行就用最密的一档并裁尾（服务端告警）。
func choosePrintPlan(dom *printDOM, d *printDesign, target int, paper string) (printPlan, printMetrics) {
	ladder := printDensityLadder(d.densityFor(target))
	var fallback printPlan
	var fallbackM printMetrics
	haveFallback := false
	for _, den := range ladder {
		m := printMetricsFrom(d, den, paper, target)
		plan := planPrintPages(dom, m, target)
		if plan.dropped == 0 {
			return plan, m
		}
		fallback, fallbackM, haveFallback = plan, m, true
	}
	if haveFallback {
		// 绝不少给页、绝不悄悄丢内容：装不下就把剩余块放回目标页，
		// 由 .dense/.denser（模板收紧间距）和 balancer 兜底；服务端打告警（上游 condense 该负责压缩）。
		page := 1
		if target == 1 {
			page = 0
		}
		for i := range fallback.mainPage {
			if fallback.mainPage[i] < 0 {
				fallback.mainPage[i] = page
			}
		}
		if target == 1 {
			fallback.dense = 1
			if fallbackM.BodyPt <= printMinBodyPt+0.01 {
				fallback.dense = 2 // 已到 9.5pt 下限仍装不下：交给 .denser 再收紧
			}
		}
		log.Printf("[printdom] template=%s target=%d paper=%s 内容超出 %d 页容量（%d 块），已全部保留（上游应压缩内容；target=1 时 App 端由 condense 负责）",
			d.ID, target, paper, target, fallback.dropped)
		fallback.dropped = 0
		return fallback, fallbackM
	}
	m := printMetricsFrom(d, d.densityFor(target), paper, target)
	return planPrintPages(dom, m, target), m
}

// planPrintPages 单次装页（给定密度）。返回每条内容块的页码。
func planPrintPages(dom *printDOM, m printMetrics, target int) printPlan {
	flat := dom.flatten()
	plan := printPlan{mainPage: make([]int, len(flat)), railPage: make([]int, len(dom.rail))}
	for i := range plan.mainPage {
		plan.mainPage[i] = -1
	}
	for i := range plan.railPage {
		plan.railPage[i] = -1
	}

	railOn1 := dom.railOn(1)
	railOn2 := target == 2 && dom.railOn(2)
	railW := 0.0
	if railOn1 || railOn2 {
		railW = printSlotWidthMM(dom.railSlot, m.ContentW)
	}
	mainW1 := m.ContentW
	if railOn1 {
		mainW1 = m.ContentW - railW
	}
	mainW2 := m.ContentW
	if railOn2 {
		mainW2 = m.ContentW - railW
	}
	railInner1 := max(20.0, railW-8)
	railInner2 := railInner1

	estScale := print1PageEstimateScale
	capSafety := print1PageCapSafety
	if target == 2 {
		estScale = print2PageEstimateScale
		capSafety = print2PageCapSafety
		// 模板可在 JSON 里声明 pack<1：引擎故意少装，由 balancer 用真实测量回填。
		// 用于"引擎估算压不准"的版式（年份轨/窄栏/大标题块），比手调间距稳。
		if dom.packCap > 0 {
			capSafety = dom.packCap
		}
	}
	hdrH := 0.0
	if dom.hdrH != nil {
		hdrH = dom.hdrH(m.ContentW, m) * estScale
	}
	mainCap1 := m.cap1() - hdrH
	railCap1 := m.cap1() - hdrH
	if dom.headerInRail && railOn1 {
		mainCap1 = m.cap1()
	}
	if mainCap1 < 24 {
		mainCap1 = 24
	}
	cap2 := 0.0
	if target == 2 {
		cap2 = m.cap2()
	}

	h1 := make([]float64, len(flat))
	h2 := make([]float64, len(flat))
	total := 0.0
	for i, ref := range flat {
		ch := dom.secs[ref.Sec].Chunks[ref.Idx]
		h1[i] = ch.H(mainW1, m) * estScale
		h2[i] = ch.H(mainW2, m) * estScale
		total += h1[i]
	}

	// ---- 第 1 页装到哪 ----
	count1 := 0
	used1 := 0.0
	if target == 2 {
		share := mainCap1 / (mainCap1 + cap2)
		want := total * share
		for i := 0; i < len(flat); i++ {
			if used1+h1[i] > mainCap1*capSafety {
				break
			}
			if count1 > 0 && used1 >= want && (total-used1-h1[i]) <= cap2*capSafety {
				break
			}
			used1 += h1[i]
			count1++
		}
	} else {
		for i := 0; i < len(flat); i++ {
			if used1+h1[i] > mainCap1*capSafety {
				break
			}
			used1 += h1[i]
			count1++
		}
	}
	if count1 == 0 && len(flat) > 0 {
		// 首个块比整页还高：强制放第 1 页（会被 overflow:hidden 裁掉，但不会漏出第 3 页）。
		count1 = 1
		used1 = h1[0]
	}

	// ---- 第 2 页 ----
	count2 := 0
	used2 := 0.0
	if target == 2 {
		rest := total - used1
		if rest > cap2*capSafety {
			// 先把第 2 页开头几块挪回第 1 页（顺序不变），腾出空间。
			for count1 < len(flat) {
				next := h1[count1]
				if used1+next > mainCap1*capSafety {
					break
				}
				used1 += next
				count1++
			}
		}
		for i := count1; i < len(flat); i++ {
			if used2+h2[i] > cap2*capSafety {
				break
			}
			used2 += h2[i]
			count2++
		}
	}

	for i := 0; i < len(flat); i++ {
		switch {
		case i < count1:
			plan.mainPage[i] = 0
		case target == 2 && i < count1+count2:
			plan.mainPage[i] = 1
		default:
			plan.mainPage[i] = -1
			plan.dropped++
		}
	}

	// ---- 侧栏（只在 slots.rail.page 指定的页）----
	railCount1 := 0
	railUsed1 := 0.0
	for j := range dom.rail {
		h := dom.rail[j].H(railInner1, m) * estScale
		if railCount1 > 0 && railUsed1+h > railCap1*capSafety {
			break
		}
		if railUsed1+h > railCap1*capSafety && railCount1 == 0 {
			break
		}
		plan.railPage[j] = 0
		railUsed1 += h
		railCount1++
	}
	if railOn2 {
		railUsed2 := 0.0
		for j := railCount1; j < len(dom.rail); j++ {
			h := dom.rail[j].H(railInner2, m) * estScale
			if railUsed2+h > cap2*capSafety {
				break
			}
			plan.railPage[j] = 1
			railUsed2 += h
		}
	}
	for j := range plan.railPage {
		if plan.railPage[j] < 0 {
			plan.dropped++
		}
	}

	// ---- 留白拉伸（G6：2 页装不满时把间距按比例放大，把每页填到 ~95%）---
	plan.fill = [2]float64{1, 1}
	if len(plan.mainPage) > 0 {
		used := [2]float64{}
		gaps := [2]float64{}
		for i, ref := range flat {
			pg := plan.mainPage[i]
			if pg < 0 || pg > 1 {
				continue
			}
			ch := dom.secs[ref.Sec].Chunks[ref.Idx]
			w := mainW1
			if pg == 1 {
				w = mainW2
			}
			used[pg] += ch.H(w, m) * estScale
			gaps[pg] += ch.Gaps.mm(m)
		}
		limit := [2]float64{mainCap1, cap2}
		for pg := 0; pg < 2; pg++ {
			if pg == 1 && target != 2 {
				continue
			}
			// 两页都要铺满（G6）：第 2 页同样按剩余留白拉伸 --fill；
			// 若第 2 页本身已满（extra<=8）自然不会拉伸，溢出交给 balancer 的 .dense 收。
			if used[pg] <= 0 || gaps[pg] < 4 {
				continue
			}
			targetUsed := limit[pg] - 1.0 // 铺到内容区底部（估算偏保守：实际落点会高 6–10mm）
			if target == 1 {
				// 1 页模式没有第 2 页可搬，估算的保守量用"越过内容区底部 8mm（实测保守量约 7–9mm）"补偿，
				// 实际落点仍在底部留白/页脚之上（G1 不裁切、G6 底部空白 ≤2 行）。
				targetUsed = limit[pg] + 8.0
			}
			extra := targetUsed - used[pg]
			if extra <= 8.0 {
				continue // 已经接近满页：不再拉伸
			}
			f := 1 + extra/gaps[pg]
			plan.fill[pg] = clampF(f, 1, 2.9)
		}
	}
	return plan
}

/* =====================================================================================
   渲染
   ===================================================================================== */

func writePrintDocument(b *strings.Builder, dom *printDOM, d *printDesign, plan printPlan, m printMetrics,
	tplCSS, paper, lang string, target int) {
	htmlLang := "en"
	if lang == "zh" {
		htmlLang = "zh-CN"
	}
	pageSize := "Letter"
	if paper == "a4" {
		pageSize = "A4"
	}

	b.WriteString("<!doctype html>\n<html lang=\"" + htmlLang + "\"><head><meta charset=\"utf-8\">")
	b.WriteString(`<meta name="viewport" content="width=device-width,initial-scale=1">`)
	title := dom.name
	if title == "" {
		title = "Resume"
	}
	b.WriteString("<title>" + esc(title) + " — Resume</title>")
	b.WriteString("<style>")
	b.WriteString(strings.ReplaceAll(printBaseCSS, "__SIZE__", pageSize))
	b.WriteString("</style>")
	b.WriteString("<style>")
	b.WriteString(tplCSS)
	b.WriteString("</style>")
	b.WriteString("<style>")
	b.WriteString(printVarsCSS(d, m))
	b.WriteString("</style></head><body>")

	docClass := "doc"
	if plan.dense == 1 {
		docClass = "doc dense"
	} else if plan.dense >= 2 {
		docClass = "doc denser"
	}
	b.WriteString(fmt.Sprintf(`<article class="%s" data-tpl="%s" data-paper="%s" data-pages="%d" data-lang="%s"`,
		docClass, esc(dom.tplID), paper, target, lang))
	if printDensityChanged(d.densityFor(target), m) {
		b.WriteString(fmt.Sprintf(` style="--body:%.2fpt;--lead:%.2f;--sec-gap:%.2fmm;--entry-gap:%.2fmm;--li-gap:%.2fmm;--sec-head-gap:%.2fmm"`,
			m.BodyPt, m.Lead, m.SecGap, m.EntryGap, m.LiGap, m.SecHeadGap))
	}
	b.WriteString(">")

	writePrintPage(b, dom, plan, m, lang, target, paper, 1)
	if target == 2 {
		writePrintPage(b, dom, plan, m, lang, target, paper, 2)
	}
	b.WriteString("</article>")
	b.WriteString(printBalancerTag())
	b.WriteString("</body></html>")
}

func writePrintPage(b *strings.Builder, dom *printDOM, plan printPlan, m printMetrics, lang string, target int, paper string, page int) {
	if f := plan.fill[page-1]; f > 1.0001 {
		b.WriteString(fmt.Sprintf(`<section class="pg pg%d" style="--fill:%.3f">`, page, f))
	} else {
		b.WriteString(fmt.Sprintf(`<section class="pg pg%d">`, page))
	}

	if page == 2 {
		if target == 2 && dom.spineOn(2) {
			b.WriteString(`<div class="spine"></div>`)
		}
		b.WriteString(`<header class="rh"><span class="rh-t">` + esc(dom.runningHead) + `</span></header>`)
	}

	// header 只出现在第 1 页（契约 §3）。slots.header="rail" 时 DOM 仍是 .hdr 在 .rail 前，
	// 模板用 CSS 把它定位进侧栏（不改标签结构）。
	if page == 1 {
		b.WriteString(dom.headerHTML())
	}

	// 侧栏：只渲染 slots.rail.page 指定页，并且该页确实分到了块。
	if dom.railOn(page) {
		var railBlocks strings.Builder
		for j, blk := range dom.rail {
			if plan.railPage[j] == page-1 {
				railBlocks.WriteString(blk.HTML)
			}
		}
		if railBlocks.Len() > 0 {
			b.WriteString(`<aside class="rail">` + railBlocks.String() + `</aside>`)
		}
	}

	b.WriteString(`<main class="main">`)
	flat := 0
	for si := range dom.secs {
		sec := &dom.secs[si]
		open := false
		for ci := range sec.Chunks {
			p := plan.mainPage[flat]
			flat++
			if p != page-1 {
				continue
			}
			ch := sec.Chunks[ci]
			if !open {
				attr := ""
				if sec.Wide {
					attr = ` class="sec wide"`
				} else {
					attr = ` class="sec"`
				}
				b.WriteString(`<section` + attr + ` data-type="` + esc(sec.Type) + `">`)
				open = true
			}
			if ch.Head {
				b.WriteString(`<h2 class="sec-t"><span class="sec-n">` + esc(sec.Num) + `</span><span class="sec-l">` + esc(sec.Label) + `</span></h2>`)
			}
			b.WriteString(ch.HTML)
		}
		if open {
			b.WriteString(`</section>`)
		}
	}
	b.WriteString(`</main>`)

	if target == 2 {
		b.WriteString(`<footer class="pf"><span class="pf-p">` + esc(printPageLabel(lang, page, 2)) + `</span></footer>`)
	}
	b.WriteString(`</section>`)
}

func (dom *printDOM) headerHTML() string {
	if dom.hdrHTML == "" {
		return `<header class="hdr"></header>`
	}
	return dom.hdrHTML
}

func printPageLabel(lang string, page, total int) string {
	if lang == "zh" {
		return fmt.Sprintf("第 %d 页 / 共 %d 页", page, total)
	}
	return fmt.Sprintf("Page %d of %d", page, total)
}

func printDensityChanged(base printDensity, m printMetrics) bool {
	return math.Abs(base.BodyPt-m.BodyPt) > 0.001 ||
		math.Abs(base.Lead-m.Lead) > 0.001 ||
		math.Abs(base.SecGapMM-m.SecGap) > 0.001 ||
		math.Abs(base.EntryGapMM-m.EntryGap) > 0.001 ||
		math.Abs(base.LiGapMM-m.LiGap) > 0.001 ||
		math.Abs(base.SecHeadGapMM-m.SecHeadGap) > 0.001 ||
		(base.MarginMM > 0 && math.Abs(base.MarginMM-m.ML) > 0.001)
}

// printBalancerTag 在 </body> 前留 <!--BALANCER--> 原样注释，并把均衡器内联进来：
//   - design/balancer.js 存在 → 内联它（工具链/设计代理交付的完整版）；
//   - 不存在（如生产包只带 onekey/config）→ 内联本文件内置的最小均衡器（整块搬移 + .dense 兜底）；
//   - 实在没有 → 只留注释，绝不报错。
//
// script 带 data-pp-balancer="1" 标记，design/shot.sh 据此避免重复注入。
func printBalancerTag() string {
	js := ""
	path := strings.TrimSpace(os.Getenv(printBalancerEnv))
	if path == "" {
		path = findUpPath("design/balancer.js")
	}
	if path != "" {
		if raw, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
			js = string(raw)
		}
	}
	if strings.TrimSpace(js) == "" {
		js = printFallbackBalancer
	}
	if strings.TrimSpace(js) == "" {
		return "<!--BALANCER-->"
	}
	js = strings.ReplaceAll(js, "</script", "<\\/script")
	return "<!--BALANCER-->\n<script data-pp-balancer=\"1\">\n" + js + "\n</script>"
}

// printFallbackBalancer 最小可用均衡器（2 页模式）：pg1 裁切 → 把 .main 最后一个整块搬到
// pg2；pg2 仍溢出 → .doc 加 .dense/.denser（模板收紧间距）。同时写 data-fill / data-balance。
// 1 页模式不动 DOM（只记 data-fill）。
const printFallbackBalancer = `(function () {
  'use strict';
  if (window.__PP_BALANCER__) return;
  window.__PP_BALANCER__ = true;
  function run() {
    var doc = document.querySelector('.doc');
    if (!doc) return;
    var pgs = [].slice.call(doc.querySelectorAll('.pg'));
    if (pgs.length > 1 && doc.getAttribute('data-pages') === '2') {
      var pg1 = pgs[0], pg2 = pgs[1];
      var m1 = pg1.querySelector('.main'), m2 = pg2.querySelector('.main');
      var guard = 0;
      while (m1 && m2 && guard++ < 20 && clipped(pg1) && m1.children.length > 1) {
        m2.insertBefore(m1.lastElementChild, m2.firstChild);
      }
      var levels = ['dense', 'denser'], i = 0;
      while (i < levels.length && clipped(pg2)) { doc.classList.add(levels[i]); i++; }
      doc.setAttribute('data-balance', clipped(pg1) || clipped(pg2) ? 'overflow' : 'ok');
    }
    for (var k = 0; k < pgs.length; k++) pgs[k].setAttribute('data-fill', fill(pgs[k]).toFixed(2));
  }
  function floorOf(pg) {
    var b = pg.getBoundingClientRect().bottom - parseFloat(getComputedStyle(pg).paddingBottom);
    var pf = pg.querySelector('.pf');
    return pf ? Math.min(b, pf.getBoundingClientRect().top) : b;
  }
  function lastTextBottom(pg) {
    var walk = document.createTreeWalker(pg, NodeFilter.SHOW_TEXT, null), n, bottom = -1e9;
    while ((n = walk.nextNode())) {
      if (!n.nodeValue || !n.nodeValue.trim()) continue;
      var el = n.parentElement;
      if (!el || el.closest('.pf, .rh, .spine')) continue;
      var range = document.createRange();
      range.selectNodeContents(n);
      var rects = range.getClientRects();
      for (var i = 0; i < rects.length; i++) if (rects[i].height > 0) bottom = Math.max(bottom, rects[i].bottom);
    }
    return bottom;
  }
  function clipped(pg) { return lastTextBottom(pg) > floorOf(pg) + 0.5; }
  function fill(pg) {
    var top = pg.getBoundingClientRect().top + parseFloat(getComputedStyle(pg).paddingTop);
    var f = floorOf(pg), b = lastTextBottom(pg);
    if (!isFinite(b) || f <= top) return 0;
    return Math.max(0, Math.min(1, (b - top) / (f - top)));
  }
  if (document.readyState === 'complete') run();
  else window.addEventListener('load', run, { once: true });
})();`

/* =====================================================================================
   CSS：引擎基线 + 变量注入
   ===================================================================================== */

// printBaseCSS 是引擎基线（结构 + 语义位置）。模板 CSS 在它之后加载，可覆盖外观。
const printBaseCSS = `@page{size:__SIZE__;margin:0}
*{box-sizing:border-box}
html,body{margin:0;padding:0;background:#fff}
body{overflow-x:hidden;-webkit-print-color-adjust:exact;print-color-adjust:exact}
.doc{color:var(--ink);background:#fff;font-size:var(--body);line-height:var(--lead);
font-family:"Helvetica Neue",Helvetica,Arial,"PingFang SC","Hiragino Sans GB",sans-serif}
.doc :where(h1,h2,h3,p,ul,ol,li){margin:0;padding:0}
.pg{position:relative;width:var(--pw);height:var(--ph);overflow:hidden;
break-after:page;page-break-after:always;box-sizing:border-box;
padding:var(--mt) var(--mr) var(--mb) var(--ml);background:#fff}
.pg:last-child{break-after:auto;page-break-after:auto}
.pg2{padding-top:max(var(--mt),var(--rh-reserve))}
.hdr{margin:0 0 6mm}
.hdr-name{font-size:2.5em;line-height:1.05;font-weight:700;letter-spacing:-.01em}
.hdr-title{font-size:1em;line-height:1.25;color:var(--muted);margin-top:1.2mm}
.hdr-contact{font-size:.86em;line-height:1.5;color:var(--muted);margin-top:1.8mm;overflow-wrap:anywhere}
.hdr-links{list-style:none;margin:1.2mm 0 0;padding:0;font-size:.84em;line-height:1.5;color:var(--muted);overflow-wrap:anywhere}
.hdr-links li{display:inline;margin-right:3mm}
.main{min-width:0}
.sec{margin:0 0 calc(var(--sec-gap) * var(--fill,1))}
.pg > .main > .sec:last-child{margin-bottom:0}
.pg > .rail > .blk:last-child{margin-bottom:0}
.sec-t{display:flex;align-items:baseline;gap:2mm;margin:0 0 calc(var(--sec-head-gap) * var(--fill,1));padding-bottom:1.2mm;
border-bottom:.5pt solid var(--line);font-size:.92em;line-height:1.25;font-weight:700;
letter-spacing:.12em;text-transform:uppercase;color:var(--accent)}

.sec[data-cont] .sec-cont{font-weight:400;letter-spacing:0;text-transform:none;font-style:italic;color:var(--muted)}.sec-n{font-size:.85em;letter-spacing:.06em;color:var(--accent);font-variant-numeric:tabular-nums;font-weight:700}
.sec-p{margin:0 0 1.4mm;overflow-wrap:anywhere}
.sec-p:last-child{margin-bottom:0}
.entry{margin:0 0 calc(var(--entry-gap) * var(--fill,1));break-inside:avoid;page-break-inside:avoid}
.entry:last-child{margin-bottom:0}
.e-head{display:flex;flex-wrap:wrap;align-items:baseline;gap:0 2.5mm;margin:0 0 1.4mm}
.e-org{font-size:1.06em;line-height:1.25;font-weight:700;overflow-wrap:anywhere}
.e-role{font-size:max(9.5pt,.98em);line-height:1.25;color:var(--accent);overflow-wrap:anywhere}
.e-meta{margin-left:auto;font-size:.86em;line-height:1.3;color:var(--muted);white-space:nowrap;font-variant-numeric:tabular-nums}
.e-p{margin:0 0 1.4mm;overflow-wrap:anywhere}
.bul{list-style:none;margin:1.4mm 0 0;padding:0}
.bul li{position:relative;padding-left:3.4mm;margin:0 0 calc(var(--li-gap) * var(--fill,1));font-size:max(9.5pt,.98em);line-height:1.38;overflow-wrap:anywhere}
.bul li::before{content:"";position:absolute;left:0;top:.62em;width:1.5mm;height:1.5mm;background:var(--accent)}
.sk-l{font-weight:700;color:var(--accent)}
.sk-v{color:var(--ink)}
.rail{min-width:0;font-size:8.9pt;line-height:1.42;overflow-wrap:anywhere}
.pg:has(>.rail){display:grid;grid-template-columns:var(--rail-w) minmax(0,1fr);
grid-template-rows:auto minmax(0,1fr);align-content:start}
.pg:has(>.rail)>.hdr{grid-column:1/-1}
.pg:has(>.rail)>.rail{grid-column:1;grid-row:2}
.pg:has(>.rail)>.main{grid-column:2;grid-row:2}
.blk{margin:0 0 4mm}
.blk-t{font-size:8.9pt;line-height:1.25;font-weight:700;letter-spacing:.08em;text-transform:uppercase;
color:var(--accent);margin:0 0 1.5mm;padding-bottom:1mm;border-bottom:.5pt solid var(--line)}
.blk-row{margin:0 0 1.4mm}
.blk-l{font-weight:700;color:var(--accent)}
.blk-v{color:var(--muted)}
.blk-e{margin:0 0 1.4mm}
.blk-e-t{font-weight:700;display:block}
.blk-e-m{color:var(--muted);display:block}
.blk-ul{list-style:none;margin:0;padding:0}
.blk-ul li{position:relative;padding-left:2.6mm;margin:0 0 1mm}
.blk-ul li::before{content:"";position:absolute;left:0;top:.6em;width:1.2mm;height:1.2mm;background:var(--accent)}
.blk-p{margin:0 0 1.2mm}
.spine{position:absolute;top:0;bottom:0;left:0;width:var(--spine-w);background:var(--accent)}
.rh{position:absolute;top:12mm;left:var(--ml);right:var(--mr);font-size:8.4pt;line-height:1.2;
color:#8C8C8F;letter-spacing:.02em;border-bottom:.5pt solid var(--line);
padding-bottom:2mm;overflow-wrap:anywhere}
.pf{position:absolute;bottom:6mm;left:var(--ml);right:var(--mr);font-size:7.6pt;line-height:1.2;
color:var(--muted);border-top:.5pt solid var(--line);padding-top:2.5mm;letter-spacing:.04em}
.pf-p{display:block}
`

// printVarsCSS 注入契约 §3.2 的变量（模板必须用这些变量做尺寸）。
func printVarsCSS(d *printDesign, m printMetrics) string {
	var b strings.Builder
	b.WriteString(".doc{")
	fmt.Fprintf(&b, "--pw:%.1fmm;--ph:%.1fmm;--ml:%.2fmm;--mr:%.2fmm;--mt:%.2fmm;--mb:%.2fmm;",
		m.PW, m.PH, m.ML, m.MR, m.MT, m.MB)
	fmt.Fprintf(&b, "--body:%.2fpt;--lead:%.2f;--sec-gap:%.2fmm;--entry-gap:%.2fmm;--li-gap:%.2fmm;--sec-head-gap:%.2fmm;",
		m.BodyPt, m.Lead, m.SecGap, m.EntryGap, m.LiGap, m.SecHeadGap)
	fmt.Fprintf(&b, "--ink:%s;--muted:%s;--accent:%s;--line:%s;--soft:%s;",
		printCSSColor(d.Palette.Ink, printDefaultPalette.Ink),
		printCSSColor(d.Palette.Muted, printDefaultPalette.Muted),
		printCSSColor(d.Palette.Accent, printDefaultPalette.Accent),
		printCSSColor(d.Palette.Line, printDefaultPalette.Line),
		printCSSColor(d.Palette.Soft, printDefaultPalette.Soft))
	railCSS := "34%"
	if d.Rail != nil && strings.TrimSpace(d.Rail.WidthCSS) != "" {
		railCSS = strings.TrimSpace(d.Rail.WidthCSS)
	}
	spineCSS := "10mm"
	if d.Spine != nil && strings.TrimSpace(d.Spine.WidthCSS) != "" {
		spineCSS = strings.TrimSpace(d.Spine.WidthCSS)
	}
	fmt.Fprintf(&b, "--rail-w:%s;--spine-w:%s;--rh-reserve:%.1fmm}", railCSS, spineCSS, printRunningHeadReserveMM)
	return b.String()
}

func printCSSColor(v, def string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return def
	}
	if strings.ContainsAny(v, "{}<>\"'") || strings.Contains(v, "url") {
		return def
	}
	return v
}
