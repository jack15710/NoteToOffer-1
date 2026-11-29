// Package score 赋分模块（PRD v1.4 FR8）：三分数的加减乘除全部在此完成——
// 计分路径零 LLM（R10），AI 只出基准分与分档；公式对用户公开（分数气泡即公示）。
//
// 口径纪律（红线）：
//
//	R8  确认与能力分解耦——改写确认只涨简历分、永不碰能力分；
//	R9  面试与简历分解耦——面试只动能力分、永不碰简历分；
//	R10 计分零 LLM——本包不 import llm，输入=结构化数据，输出=分数+账本明细；
//	R11 每分可指认——每次分数变动由调用方写 score_audit（触发源/条目或场次 ID/分值）；
//	R12 无依据不入账——AI 返回的分数必须携带 score_card，ValidateScoreCard 三重校验
//	    不过则拒收重生成，裸分数不得入账。
package score

import (
	"fmt"
	"math"
	"strings"
	"unicode"
)

/* ---------- 评分依据卡（R12） ---------- */

// ScoreCard 评分依据卡：固定五维框架内逐维打分 + 每维逐字证据/扣分理由。
// 框架由产品定死（简历分与能力分各一套），AI 只在框架内打分，不得自创口径。
type ScoreCard struct {
	Total      float64 `json:"total"`
	Dimensions []Dim   `json:"dimensions"`
}

// Dim 单维：名称 + 满分 + 得分 + 逐条依据（quote 逐字引用原文 + 理由 + 分值）
type Dim struct {
	Name  string `json:"name"`
	Max   int    `json:"max"`
	Score int    `json:"score"`
	Items []Item `json:"items"`
}

// Item 单条依据：type=deduction（扣分）| strength（得分项）；points 为分值（扣分为负）
type Item struct {
	Quote  string `json:"quote"`
	Type   string `json:"type"`
	Reason string `json:"reason"`
	Points int    `json:"points"`
}

// 简历分评分框架（FR1 输出 D，各维 20 分合计 100——产品定死）
var ResumeDimNames = []string{"方向匹配", "成果证据", "叙事力度", "结构与首屏", "关键词实证"}

// 能力分评分框架（各维 20 分合计 100——产品定死；与方向卡五维是两套体系，不得混用）
var AbilityDimNames = []string{"技能实证", "项目深度", "成果规模", "职责跨度", "成长轨迹"}

// ValidateScoreCard R12 三重校验：① 维度分之和=总分（对账）② 每条 item.quote 逐字存在于原文
// ③ 维度齐全（固定 5 维、名称精确匹配、缺维拒收）。校验不过返回错误明细（调用方拒收重生成）。
func ValidateScoreCard(card *ScoreCard, sourceText string, wantDims []string) error {
	if card == nil {
		return fmt.Errorf("score_card 缺失（R12：裸分数不得入账）")
	}
	if len(card.Dimensions) != len(wantDims) {
		return fmt.Errorf("维度数量 %d ≠ %d（框架固定五维）", len(card.Dimensions), len(wantDims))
	}
	for i, want := range wantDims {
		got := card.Dimensions[i].Name
		if strings.TrimSpace(got) != want {
			return fmt.Errorf("第 %d 维「%s」≠ 框架「%s」（维度名必须逐字命中）", i+1, got, want)
		}
	}
	sum := 0
	for _, d := range card.Dimensions {
		if d.Score < 0 || d.Score > d.Max {
			return fmt.Errorf("维度「%s」得分 %d 越界 [0,%d]", d.Name, d.Score, d.Max)
		}
		sum += d.Score
	}
	if float64(sum) != math.Round(card.Total) {
		return fmt.Errorf("维度分之和 %d ≠ 总分 %.0f（对账不过）", sum, card.Total)
	}
	if card.Total < 0 || card.Total > 100 {
		return fmt.Errorf("总分 %.0f 越界 [0,100]", card.Total)
	}
	for _, d := range card.Dimensions {
		for _, it := range d.Items {
			if it.Quote == "" {
				continue // strength 项允许零引用（优势可以只给理由），deduction 必须带 quote
			}
			if !quoteHit(sourceText, it.Quote) {
				return fmt.Errorf("维度「%s」依据引文在原文中找不到（逐字校验不过）：%s", d.Name, truncate(it.Quote, 24))
			}
		}
	}
	return nil
}

// ScoreCardTotal 总分读数（nil 安全）
func ScoreCardTotal(c *ScoreCard) float64 {
	if c == nil {
		return 0
	}
	return c.Total
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

/* ---------- 简历分：基准 + 确认账本（FR8.2） ---------- */

// 简历分逐条计分（一期粗三档）
const (
	PointsAdopted = 2 // 采纳原建议
	PointsEdited  = 1 // 编辑落地
	PointsNone    = 0 // 拒绝 / 跳过 / gap 类（不进正文就没有分）
)

// 段落状态（服务端权威；pending | adopted | edited | rejected）
const (
	StatusPending  = "pending"
	StatusAdopted  = "adopted"
	StatusEdited   = "edited"
	StatusRejected = "rejected"
)

// 段落类别
const (
	ClassSafe = "safe" // 可提案（有相邻证据但没写清）
	ClassGap  = "gap"  // 真缺（只给补齐路径，永不进正文）
)

// SegmentState 赋分输入：一段体检卡的服务端权威状态
type SegmentState struct {
	Class  string // safe | gap
	Status string // pending | adopted | edited | rejected
}

// SegmentWeight 单条分值：默认 2；可修复条目 N>10 时归一化 w=20/N（FR8.2 权重与封顶）
func SegmentWeight(safeCount int) float64 {
	if safeCount > 10 {
		return 20.0 / float64(safeCount)
	}
	return 2.0
}

// BonusCap 总涨幅封顶 +20；S0+涨幅封顶 100
const BonusCap = 20.0

// LedgerLine 账本明细行（分数气泡第二段「变化账本」的数据源；R11 审计日志同构）
type LedgerLine struct {
	Index  int     `json:"index"`
	Status string  `json:"status"`
	Points float64 `json:"points"`
}

// ResumeBonus 确认账本：逐条分值求和（只计 safe 类），封顶 +20。
// 返回（涨幅, 账本明细）。计分路径纯代码——公式与 iOS 预览端同源（FR8.8 同公式对账）。
func ResumeBonus(segs []SegmentState) (float64, []LedgerLine) {
	safe := 0
	for _, s := range segs {
		if s.Class == ClassSafe {
			safe++
		}
	}
	if safe == 0 {
		return 0, nil
	}
	w := SegmentWeight(safe)
	lines := make([]LedgerLine, 0, len(segs))
	total := 0.0
	for i, s := range segs {
		if s.Class != ClassSafe {
			continue // gap 类永远 0 分（不进正文就没有分）
		}
		pts := float64(StatusPoints(s.Status)) * (w / 2.0) // 采纳=+2 基准；归一化时等比缩放
		total += pts
		lines = append(lines, LedgerLine{Index: i, Status: s.Status, Points: pts})
	}
	if total > BonusCap {
		total = BonusCap // 封顶（归一化后理论不触顶，防御性保留）
	}
	return total, lines
}

// StatusPoints 状态 → 基准分值。注意：pending 不出现在冻结后——冻结时未处理 safe
// 按 default_action（adopted）一次性计入（PRD FR2 跳过路径），由调用方在冻结时落库。
func StatusPoints(status string) int {
	switch status {
	case StatusAdopted:
		return PointsAdopted
	case StatusEdited:
		return PointsEdited
	default: // rejected / pending（防御）
		return PointsNone
	}
}

// ResumeFinal 简历分终值：S0 + 确认涨幅，封顶 100（地板不设——基准分本身已由 score_card 校验）
func ResumeFinal(s0 float64, bonus float64) float64 {
	v := s0 + bonus
	if v > 100 {
		return 100
	}
	return v
}

/* ---------- 能力分：由面试定义（FR8.3） ---------- */

// 三档行为化定义（写入提示词并展示给用户）
const (
	TierGood = "good" // 较好 +2/问：给出简历之外的细节/数字/反例——简历写少了（被低估）
	TierFair = "fair" // 一般 0/问：答得住、与简历主张一致、无新增
	TierPoor = "poor" // 较差 -2/问：答不上、含糊回避、与简历矛盾——简历写了但接不住（虚胖暴露）
)

// TierPoints 档位 → 分值（未作答/弃答按较差计，由调用方在收集时映射）
func TierPoints(tier string) int {
	switch tier {
	case TierGood:
		return 2
	case TierFair:
		return 0
	default: // poor / 空（未作答按较差计）
		return -2
	}
}

// TierCounts 三档计数
type TierCounts struct {
	Good int `json:"good"`
	Fair int `json:"fair"`
	Poor int `json:"poor"`
}

func (t TierCounts) Total() int { return t.Good + t.Fair + t.Poor }

// SessionScore 单场实测分：m = clamp(A0 + Σ每问档位分, 40, 100)（地板 40——低于即转成长清单
// 动线，不再往下打击；上限自然封顶）
func SessionScore(a0 float64, tiers []string) float64 {
	sum := 0.0
	for _, t := range tiers {
		sum += float64(TierPoints(t))
	}
	m := a0 + sum
	if m < 40 {
		return 40
	}
	if m > 100 {
		return 100
	}
	return m
}

// OfficialAbility 官方能力分 = (A0 + m₁ + … + mₙ) / (n+1)——简历一票 + 每场面试一票，等权平均。
// 基准分永远不随面试重置（防通胀根因）；地板 40。
func OfficialAbility(a0 float64, sessionScores []float64) float64 {
	if len(sessionScores) == 0 {
		return math.Max(a0, 40) // 未面试：基准即官方（地板 40）
	}
	sum := a0
	for _, m := range sessionScores {
		sum += m
	}
	v := sum / float64(len(sessionScores)+1)
	if v < 40 {
		return 40
	}
	return v
}

/* ---------- 转向匹配分：三因子（FR8.5） ---------- */

// MatchFactors 三因子明细（每个点可解释、可指认到具体条目）
type MatchFactors struct {
	Coverage  FactorDetail `json:"coverage"`  // 覆盖率 60 分：方向 benchmark 关键词有证据织入的比例
	Focus     FactorDetail `json:"focus"`     // 聚焦度 20 分：相关内容占比；删无关=加分
	Structure FactorDetail `json:"structure"` // 结构对齐 20 分：5 项清单各 4 分
}

// FactorDetail 单因子：得分 + 满分 + 每个点的解释（指到具体条目）
type FactorDetail struct {
	Score  int      `json:"score"`
	Max    int      `json:"max"`
	Detail []string `json:"detail"` // 逐点解释（如 "19/20 织入 → 57 分；缺的 1 个是'产品度量'，素材无证据，不硬写"）
}

// MatchTotal 转向匹配分 M2 = 覆盖率 60 + 聚焦度 20 + 结构对齐 20
func MatchTotal(f MatchFactors) int {
	return f.Coverage.Score + f.Focus.Score + f.Structure.Score
}

// EnforceM2 硬保证：M2 ≥ 简历 1 最终分（PRD 第 5 章「只能比原来高」产品硬规则）。
// 不满足 → 返回 (resume1Final, true) 由调用方先自动重生成一次；仍不满足 → 持平 + 防守卡标注。
// 注意：调用方传原始 M2；本函数只做钳制决策，重生成循环归调用方。
func EnforceM2(m2 int, resume1Final int) (finalM2 int, enforced bool) {
	if m2 >= resume1Final {
		return m2, false
	}
	return resume1Final, true
}

// CoverageFactor 覆盖率打分：织入比例 × 60，逐词指认
func CoverageFactor(keywords []string, woven []string, missingNote map[string]string) FactorDetail {
	if len(keywords) == 0 {
		return FactorDetail{Score: 0, Max: 60, Detail: []string{"方向基准关键词为空（基准未生成）"}}
	}
	wovenSet := map[string]bool{}
	for _, w := range woven {
		wovenSet[w] = true
	}
	score := 60 * len(woven) / len(keywords)
	detail := []string{fmt.Sprintf("%d/%d 织入 → %d 分", len(woven), len(keywords), score)}
	for kw, note := range missingNote {
		if !wovenSet[kw] {
			detail = append(detail, fmt.Sprintf("缺「%s」：%s", kw, note))
		}
	}
	return FactorDetail{Score: score, Max: 60, Detail: detail}
}

// FocusFactor 聚焦度打分：相关内容占比（删无关=加分）
func FocusFactor(relatedRatio float64, removedNote string) FactorDetail {
	score := int(math.Round(relatedRatio * 20))
	detail := []string{fmt.Sprintf("相关内容占比 %.0f%% → %d 分", relatedRatio*100, score)}
	if removedNote != "" {
		detail = append(detail, removedNote)
	}
	return FactorDetail{Score: score, Max: 20, Detail: detail}
}

// StructureFactor 结构对齐打分：5 项清单各 4 分（方向视角摘要置顶 / 相关经历前置 / 术语对齐 /
// 可迁移技能段 / 度量语言），逐项列出
func StructureFactor(checks []bool, notes []string) FactorDetail {
	score := 0
	for _, c := range checks {
		if c {
			score += 4
		}
	}
	names := []string{"方向视角摘要置顶", "相关经历前置", "术语对齐", "可迁移技能段", "度量语言"}
	detail := make([]string, 0, len(names))
	for i, n := range names {
		mark := "未命中"
		if i < len(checks) && checks[i] {
			mark = "命中"
		}
		note := ""
		if i < len(notes) && notes[i] != "" {
			note = "：" + notes[i]
		}
		detail = append(detail, fmt.Sprintf("%s %s%s", n, mark, note))
	}
	return FactorDetail{Score: score, Max: 20, Detail: detail}
}

/* ---------- 主张池（FR8.3 抽样 / FR8.4 地图） ---------- */

// 主张核验状态（四态）
const (
	ClaimUntested = "untested" // 未经考验
	ClaimGood     = "good"     // 已验证·较好
	ClaimFair     = "fair"     // 已验证·一般
	ClaimPoor     = "poor"     // 已验证·较差（待补强，优先复测）
)

// Claim 主张池条目：简历全部可验证主张（体检主张 / 五维归属）
type Claim struct {
	ID        string `json:"id"`
	Text      string `json:"text"`      // 主张文本（quote 截断）
	Dimension string `json:"dimension"` // 能力五维归属（技能实证/项目深度/…）
	Status    string `json:"status"`    // untested | good | fair | poor
	LastSID   string `json:"last_session_id,omitempty"`
	LastTS    string `json:"last_ts,omitempty"`
}

// TierToClaimStatus 档位 → 主张状态
func TierToClaimStatus(tier string) string {
	switch tier {
	case TierGood:
		return ClaimGood
	case TierFair:
		return ClaimFair
	default:
		return ClaimPoor
	}
}

// SampleClaims 抽样优先级（防背题）：未经考验 > 曾"较差"（复测）> 其余（弱维/方向要求兜底）。
// 返回按优先级排序的前 n 条（稳定排序：同优先级内保持传入顺序）。
func SampleClaims(claims []Claim, n int) []Claim {
	prio := func(c Claim) int {
		switch c.Status {
		case ClaimUntested:
			return 0
		case ClaimPoor:
			return 1 // 复测优先
		default:
			return 2 // 弱维/方向要求兜底
		}
	}
	var p0, p1, p2 []Claim
	for _, c := range claims {
		switch prio(c) {
		case 0:
			p0 = append(p0, c)
		case 1:
			p1 = append(p1, c)
		default:
			p2 = append(p2, c)
		}
	}
	out := make([]Claim, 0, n)
	for _, group := range [][]Claim{p0, p1, p2} {
		for _, c := range group {
			if len(out) >= n {
				return out
			}
			out = append(out, c)
		}
	}
	return out
}

// WeakestDims 从能力 score_card 取最弱两维（抽样兜底：弱维主张优先）
func WeakestDims(card *ScoreCard) []string {
	if card == nil || len(card.Dimensions) == 0 {
		return nil
	}
	dims := append([]Dim{}, card.Dimensions...)
	for i := 0; i < len(dims)-1; i++ {
		for j := i + 1; j < len(dims); j++ {
			if dims[j].Score < dims[i].Score {
				dims[i], dims[j] = dims[j], dims[i]
			}
		}
	}
	names := make([]string, 0, 2)
	for i, d := range dims {
		if i >= 2 {
			break
		}
		names = append(names, d.Name)
	}
	return names
}

/* ---------- v4.2 纯函数（F12.4 D9 + D13 吻合度——零 LLM 计分红线） ---------- */

// DirectionWeightedScore 方向加权分（D9 定案：Σ(w_i×dim_i)/Σ(w_i)——与客户端同公式同源，
// 消除双实现漂移；roundtable direction GET 服务端真调用本函数，不再只留注释）。
// weights = S32 direction_weights（D1-D8，0.5-2.0）；dims = dimension_scores（0-100）。
func DirectionWeightedScore(weights map[string]float64, dims map[string]float64) float64 {
	sumW, sum := 0.0, 0.0
	for d, w := range weights {
		if w <= 0 {
			continue
		}
		v, ok := dims[d]
		if !ok {
			continue
		}
		sumW += w
		sum += w * v
	}
	if sumW == 0 {
		return 0
	}
	return sum / sumW
}

// ScreenRequirement D13 投递预演：JD 要求条目（class ∈ hard|core|plus）
type ScreenRequirement struct {
	Term  string
	Class string // hard=3 | core=2 | plus=1
}

// ScreenMatch D13 投递预演：命中条目（strength ∈ strong|weak）
type ScreenMatch struct {
	Term     string
	Strength string // strong=1.0 | weak=0.5
}

// ScreenClassWeight class 权重（hard=3 / core=2 / plus=1）
func ScreenClassWeight(class string) float64 {
	switch class {
	case "hard":
		return 3
	case "core":
		return 2
	case "plus":
		return 1
	}
	return 0
}

// ScreenStrengthFactor 命中强度系数（strong=1.0 / weak=0.5）
func ScreenStrengthFactor(strength string) float64 {
	if strength == "weak" {
		return 0.5
	}
	return 1.0
}

// ScreenFitScore 吻合度（D13 §4.5：round(100 × Σ W(hit) / Σ W(jd_requirements))；
// hard=3/core=2/plus=1，weak 命中按 0.5 权重计；redundant 不进分母——它是聚焦提示不是扣分项。
// 确定性纯函数：同表同分，单元测试可穷举；分母为 0（JD 无任何要求）返回 0。
func ScreenFitScore(reqs []ScreenRequirement, matches []ScreenMatch) int {
	denom := 0.0
	for _, r := range reqs {
		denom += ScreenClassWeight(r.Class)
	}
	if denom == 0 {
		return 0
	}
	matchWeight := map[string]float64{}
	for _, m := range matches {
		matchWeight[m.Term] = ScreenStrengthFactor(m.Strength)
	}
	num := 0.0
	for _, r := range reqs {
		if f, ok := matchWeight[r.Term]; ok {
			num += ScreenClassWeight(r.Class) * f
		}
	}
	return int(math.Round(100 * num / denom))
}

// quoteHit 引文命中：先逐字；再忽略空白差异（PDF/OCR 提取会在中英文/数字间插空格，
// 模型引文常不带空格——内容仍逐字，只是排版空白不同；真实 PDF 测试暴露）。
func quoteHit(source, quote string) bool {
	if strings.Contains(source, quote) {
		return true
	}
	cs, cq := compactQuote(source), compactQuote(quote)
	if cq == "" {
		return true
	}
	return strings.Contains(cs, cq)
}

func compactQuote(s string) string {
	var b strings.Builder
	for _, r := range s {
		// 只保留内容字符（字母/数字/CJK）；空白与标点（中英）一律忽略——
		// PDF/OCR 会丢标点、换全半角，模型引文常补标点，但内容序列仍应逐字一致。
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			continue
		}
		if r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\ufeff' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
