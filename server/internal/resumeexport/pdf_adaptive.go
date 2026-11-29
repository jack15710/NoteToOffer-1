package resumeexport

import (
	"fmt"
	"math"

	"pivotpath/server/internal/pdfdoc"
)

// r68：目标页数来自 P1（structure_recommendations.length_guidance）。
// 排版自适应只改版式、不调模型；顺序：页眉页脚（本渲染器只有 Page x of y，无可删项）
// → 边距 → 段间距 → 行距（最低 0.9）→ 正文字号（最低 9.5pt）。
const (
	adaptiveDefaultPages = 2
	adaptiveMinMargin    = 36.0
	adaptiveMarginStep   = 4.0
	adaptiveMinGap       = 0.12
	adaptiveGapStep      = 0.06
	adaptiveMinLine      = 1.08
	adaptiveLineStep     = 0.05
	adaptiveMinBody      = 9.4
	adaptiveBodyStep     = 0.5
)

// PDFFit 自适应排版结果（Data=最终 PDF；Pages=实测页数）。
type PDFFit struct {
	Data        []byte
	Pages       int
	TargetPages int
	OverLength  bool
	Style       pdfdoc.Style
	Steps       []string
}

// RenderPDFAdaptive 按目标页数逐档压缩版式；排到字号下限仍超页 → OverLength=true，
// 但绝不删内容，返回下限版式的 PDF 供“兜底交付”。
func RenderPDFAdaptive(r *Resume, templateID string, targetPages int) PDFFit {
	if targetPages <= 0 {
		targetPages = adaptiveDefaultPages
	}
	t := TemplateByID(templateID)
	render := func(st pdfdoc.Style) ([]byte, int) {
		return buildPDFDocWithStyle(r, t, st).Build()
	}

	st := t.PDF
	if st.GapFactor <= 0 {
		st.GapFactor = 1 // 模板零值 = 旧行为；显式化后才能逐档收
	}
	steps := []string{"base"}
	data, pages := render(st)
	if pages < targetPages {
		// r112：内容不足目标页数 → **放大排版**把两页填满（字号/行距/段距自适应），
		// 而不是停在 base 让第二页大半空白。
		return fillToTargetPages(render, st, data, pages, targetPages, steps)
	}
	if pages == targetPages {
		// 已经正好 N 页：再尝试用行距/段距轻微撑满（不改变页数），消除页尾大块空白。
		return stretchToFill(render, st, data, pages, targetPages, steps)
	}

	// 1) 页眉/页脚：PDF 渲染器除 “Page x of y” 外没有可选页眉页脚；页码保留，不做删除。
	steps = append(steps, "header/footer: only Page x of y exists; kept")

	// 页眉/页脚留白：招聘方可能线下打印，但上下留白不占内容，固定收到 32pt（≈11.3mm，
	// 高于多数打印机 0.25in=6.35mm 不可打印区）。左右边距单独决定行宽，不跟它联动。
	if st.MarginTop > 32 {
		st.MarginTop = 32
	}
	if st.MarginBottom > 32 {
		st.MarginBottom = 32
	}

	// 3) 段间距收（标题线后的 6pt 也一起缩放）。
	for _, f := range descend(st.GapFactor, adaptiveMinGap, adaptiveGapStep) {
		cand := st
		cand.GapFactor = f
		candData, candPages := render(cand)
		steps = append(steps, fmt.Sprintf("gap-factor=%.2f → %d pages", f, candPages))
		st = cand
		if candPages <= targetPages {
			return PDFFit{Data: candData, Pages: candPages, TargetPages: targetPages, Style: st, Steps: steps}
		}
	}

	// 4) 行距逐档下调，最低 0.9（不因“1.15 看起来还行”提前停）。
	startLine := st.LineHeight
	if startLine <= 0 {
		if st.BodySize > 0 {
			startLine = (st.BodySize + st.LineGap) / st.BodySize
		} else {
			startLine = 1.5
		}
	}
	if startLine > 1.45 {
		startLine = 1.45
	}
	for _, lh := range descend(startLine, adaptiveMinLine, adaptiveLineStep) {
		cand := st
		cand.LineHeight = lh
		candData, candPages := render(cand)
		steps = append(steps, fmt.Sprintf("line-height=%.2f → %d pages", lh, candPages))
		st = cand
		if candPages <= targetPages {
			return PDFFit{Data: candData, Pages: candPages, TargetPages: targetPages, Style: st, Steps: steps}
		}
	}

	// 5) 正文字号逐档下调，最低 9.5pt（SmallSize 不得大于正文）。
	for _, bs := range descend(st.BodySize, adaptiveMinBody, adaptiveBodyStep) {
		cand := st
		cand.BodySize = bs
		if cand.SmallSize > bs {
			cand.SmallSize = bs
		}
		candData, candPages := render(cand)
		steps = append(steps, fmt.Sprintf("body-size=%.1fpt → %d pages", bs, candPages))
		st = cand
		if candPages <= targetPages {
			return PDFFit{Data: candData, Pages: candPages, TargetPages: targetPages, Style: st, Steps: steps}
		}
	}

	// 排到下限仍超页：按当前（最低档）版式交付，不删内容。
	data, pages = render(st)

	// 6) 最后才动左右边距：内部已经压到底仍放不下，才牺牲打印安全区。
	for _, m := range descend(st.Margin, adaptiveMinMargin, adaptiveMarginStep) {
		cand := st
		cand.Margin = m
		candData, candPages := render(cand)
		steps = append(steps, fmt.Sprintf("margin=%.1fpt → %d pages", m, candPages))
		st = cand
		if candPages <= targetPages {
			return PDFFit{Data: candData, Pages: candPages, TargetPages: targetPages, Style: st, Steps: steps}
		}
	}
	steps = append(steps, fmt.Sprintf("floor reached → %d pages > target %d", pages, targetPages))
	return PDFFit{Data: data, Pages: pages, TargetPages: targetPages, OverLength: pages > targetPages, Style: st, Steps: steps}
}

// descend 返回 start-step, start-2*step, … 直到（并包含）min 的降序序列。
// start<=min 时返回空（没有可再收的档位）。
func descend(start, min, step float64) []float64 {
	if start <= min+1e-9 || step <= 0 {
		return nil
	}
	var out []float64
	for v := start - step; ; v -= step {
		if v < min {
			v = min
		}
		// 消除浮点尾差，保证 0.90 / 9.5 等边界值干净。
		v = math.Round(v*100) / 100
		out = append(out, v)
		if v <= min+1e-9 {
			break
		}
	}
	return out
}

// effectiveLineHeight 归一化行高倍数（0 表示旧行为）。
func effectiveLineHeight(st pdfdoc.Style) float64 {
	if st.LineHeight > 0 {
		return st.LineHeight
	}
	if st.BodySize > 0 {
		return (st.BodySize + st.LineGap) / st.BodySize
	}
	return 1.5
}

// scaleStyle 按比例放大字号/行距/段距（边距与页脚不变）。
func scaleStyle(st pdfdoc.Style, s float64) pdfdoc.Style {
	out := st
	out.TitleSize *= s
	out.HeadingSize *= s
	out.SectionSize *= s
	out.BodySize *= s
	out.SmallSize *= s
	out.LineGap *= s
	out.FooterSize *= s
	// 间距不随字号同比放大（否则 1.3×1.3≈1.69，越放越散）。
	out.GapFactor *= 1 + (s-1)*0.4
	out.RuleWidth *= s
	return out
}

// fillToTargetPages 内容不足 N 页时：先放大字号（1.02→1.30，步长 0.02），
// 到目标页数即停；若放大到上限仍不足，再用行距/段距最多 +12% 撑满。
func fillToTargetPages(render func(pdfdoc.Style) ([]byte, int), base pdfdoc.Style,
	data []byte, pages, target int, steps []string) PDFFit {
	best := PDFFit{Data: data, Pages: pages, TargetPages: target, Style: base, Steps: steps}
	steps = append(steps, fmt.Sprintf("fill: base %d/%d pages", pages, target))

	// 1) 放大字号
	for s := 1.02; s <= 1.3001; s += 0.02 {
		cand := scaleStyle(base, s)
		candData, candPages := render(cand)
		if candPages > target {
			steps = append(steps, fmt.Sprintf("fill scale=%.2f → %d pages (over, stop)", s, candPages))
			break
		}
		best = PDFFit{Data: candData, Pages: candPages, TargetPages: target, Style: cand, Steps: steps}
		steps = append(steps, fmt.Sprintf("fill scale=%.2f → %d pages", s, candPages))
		if candPages == target {
			return best
		}
	}

	// 2) 行距/段距撑满（最多 +12%）
	for k := 1.02; k <= 1.161; k += 0.02 {
		cand := best.Style
		cand.LineHeight = effectiveLineHeight(cand) * k
		cand.GapFactor *= 1 + (k-1)*1.5
		candData, candPages := render(cand)
		if candPages > target {
			steps = append(steps, fmt.Sprintf("fill spacing=%.2f → %d pages (over, stop)", k, candPages))
			break
		}
		best = PDFFit{Data: candData, Pages: candPages, TargetPages: target, Style: cand, Steps: steps}
		steps = append(steps, fmt.Sprintf("fill spacing=%.2f → %d pages", k, candPages))
		if candPages == target {
			break
		}
	}
	best.Steps = steps
	return best
}

// stretchToFill 已正好 N 页时，用行距/段距最多 +10% 消除页尾大块空白（保持页数不变）。
func stretchToFill(render func(pdfdoc.Style) ([]byte, int), base pdfdoc.Style,
	data []byte, pages, target int, steps []string) PDFFit {
	best := PDFFit{Data: data, Pages: pages, TargetPages: target, Style: base, Steps: steps}
	steps = append(steps, fmt.Sprintf("stretch: base exactly %d pages", pages))
	for k := 1.02; k <= 1.221; k += 0.02 {
		cand := best.Style
		cand.LineHeight = effectiveLineHeight(cand) * k
		cand.GapFactor *= 1 + (k-1)*1.2
		candData, candPages := render(cand)
		if candPages > target {
			steps = append(steps, fmt.Sprintf("stretch spacing=%.2f → %d pages (over, stop)", k, candPages))
			break
		}
		best = PDFFit{Data: candData, Pages: candPages, TargetPages: target, Style: cand, Steps: steps}
		steps = append(steps, fmt.Sprintf("stretch spacing=%.2f → %d pages", k, candPages))
	}
	best.Steps = steps
	return best
}
