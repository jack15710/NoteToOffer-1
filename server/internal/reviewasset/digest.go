// digest.go — ReviewDigest：把一份评审资产压缩成面试 S14 可用的 ≤1500 tokens 摘要。
//
// 只放「该席描述 + 该席关注点 + 本版问题/风险 + 2–3 条证据」；绝不把整份 P1 塞进 S14。
// 同一份资产按不同主面试官生成不同摘要（Ruth/Vera/Dean/Sterling 各自镜头）。
package reviewasset

import (
	"fmt"
	"strings"
)

// DigestFinding 摘要中的一条问题。
type DigestFinding struct {
	ID       string `json:"id,omitempty"`
	Severity string `json:"severity,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Problem  string `json:"problem"`
	Evidence string `json:"evidence,omitempty"`
}

// Digest 面试出题用的紧凑评审摘要。
type Digest struct {
	AssetID         string          `json:"asset_id"`
	ReviewID        string          `json:"review_id"`
	HistoryID       string          `json:"history_id"`
	Seat            string          `json:"seat"`
	SeatName        string          `json:"seat_name"`
	TargetRole      string          `json:"target_role,omitempty"`
	CompanyName     string          `json:"company_name,omitempty"`
	SeatDescription string          `json:"seat_description,omitempty"`
	SeatFocus       string          `json:"seat_focus,omitempty"`
	Conclusion      string          `json:"conclusion,omitempty"`
	Findings        []DigestFinding `json:"findings"`
	Risks           []string        `json:"risks,omitempty"`
	Evidence        []string        `json:"evidence,omitempty"`
	Keywords        []string        `json:"keywords,omitempty"`
	FindingsCount   int             `json:"findings_count"`
	AssetSource     string          `json:"asset_source,omitempty"`
}

// MaxDigestTokens 摘要硬上限（4 字符/token 估算，与 resume.estimateTokens 同口径）。
const MaxDigestTokens = 1500

// DigestFor 生成某席的摘要并压到 ≤1500 tokens。
func DigestFor(a *Asset, seat string) Digest {
	if a == nil {
		return Digest{Seat: NormalizeSeat(seat), SeatName: SeatName(seat)}
	}
	seat = NormalizeSeat(seat)
	d := Digest{
		AssetID: a.ID, ReviewID: a.ReviewID, HistoryID: a.HistoryID,
		Seat: seat, SeatName: SeatName(seat), TargetRole: a.TargetRole, CompanyName: a.CompanyName,
		AssetSource: a.Source, FindingsCount: len(a.Findings()),
	}
	panel := a.Panel()
	if panel != nil {
		if sp, ok := panel.Seats[seat]; ok {
			d.SeatDescription = strings.TrimSpace(sp.Description)
			d.SeatFocus = strings.TrimSpace(sp.Focus)
			d.Conclusion = strings.TrimSpace(sp.Conclusion)
		}
		d.Keywords = append([]string{}, panel.Keywords...)
	}
	if d.SeatDescription == "" {
		d.SeatDescription = strings.TrimSpace(a.SeatDescription)
	}
	if d.SeatFocus == "" {
		d.SeatFocus = strings.TrimSpace(a.SeatFocus)
	}
	if d.SeatDescription == "" {
		d.SeatDescription = seatCharters[seat]
	}
	if d.SeatFocus == "" {
		d.SeatFocus = seatCharters[seat]
	}

	// 该席相关问题：只取本席（AI_SCREENING 已归 Ruth）。没有就明确留空——
	// 不拿其他席位的问题冒充该席，也不跨简历版本。
	all := a.Findings()
	seatFindings := []Finding{}
	for _, f := range all {
		if strings.EqualFold(f.Type, "strength") {
			continue
		}
		if containsSeat(f.Seats, seat) || f.Seat == seat {
			seatFindings = append(seatFindings, f)
		}
	}
	seatFindings = sortFindings(seatFindings)
	for _, f := range seatFindings {
		if len(d.Findings) >= 5 {
			break
		}
		d.Findings = append(d.Findings, DigestFinding{
			ID: f.ID, Severity: f.Severity, Kind: f.Type,
			Problem: capRunes(f.Problem, 180), Evidence: capRunes(f.Evidence, 180),
		})
	}

	// 风险：该席风险优先，再补本版其他 P0/P1 风险。
	risks := a.Risks()
	seatRisks := []string{}
	otherRisks := []string{}
	for _, r := range risks {
		line := renderRisk(r)
		if line == "" {
			continue
		}
		if containsSeat(r.Seats, seat) || r.Seat == seat {
			seatRisks = append(seatRisks, line)
		} else {
			otherRisks = append(otherRisks, line)
		}
	}
	// 只放该席风险；其他席位风险不混入（seat 选择必须有效）。
	_ = otherRisks
	d.Risks = dedupeStrings(seatRisks)
	if len(d.Risks) > 4 {
		d.Risks = d.Risks[:4]
	}

	// 证据 2–3 条：该席 observations → 问题行证据。
	evidence := a.Evidence()
	seatEvidence := []string{}
	otherEvidence := []string{}
	for _, e := range evidence {
		line := strings.TrimSpace(e.Text)
		if line == "" {
			continue
		}
		if e.Seat == seat {
			seatEvidence = append(seatEvidence, line)
		} else {
			otherEvidence = append(otherEvidence, line)
		}
	}
	_ = otherEvidence
	d.Evidence = dedupeStrings(seatEvidence)
	if len(d.Evidence) > 3 {
		d.Evidence = d.Evidence[:3]
	}
	if len(d.Keywords) > 6 {
		d.Keywords = d.Keywords[:6]
	}
	d.fit()
	return d
}

// DigestText 摘要渲染（供 S14 的 review_asset 变量；保证 ≤1500 tokens）。
func DigestText(a *Asset, seat string) (string, Digest) {
	d := DigestFor(a, seat)
	return d.Text(), d
}

// Text 渲染为提示词文本；字段顺序固定，便于测试/排查。
// 任何调用方拿到的文本都保证 ≤MaxDigestTokens（最终硬截断兜底）。
func (d Digest) Text() string {
	text := d.render()
	if EstimateTokens(text) <= MaxDigestTokens {
		return text
	}
	max := MaxDigestTokens * 4
	r := []rune(text)
	suffix := "…"
	keep := max - len([]rune(suffix))
	if keep < 0 {
		keep = 0
	}
	return string(r[:keep]) + suffix
}

func (d Digest) render() string {
	var b strings.Builder
	b.WriteString("【本版简历的评审资产（只属于本场选中的这份简历版本；不得引用其它版本）】\n")
	if d.HistoryID != "" {
		b.WriteString("简历版本：" + d.HistoryID + "\n")
	}
	if d.AssetID != "" {
		b.WriteString("资产编号：" + d.AssetID + "（review=" + d.ReviewID + "）\n")
	}
	if d.TargetRole != "" || d.CompanyName != "" {
		line := "目标："
		if d.TargetRole != "" {
			line += d.TargetRole
		}
		if d.CompanyName != "" {
			line += " @ " + d.CompanyName
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("主面试官：" + d.SeatName + "\n")
	b.WriteString("席位描述：" + d.SeatDescription + "\n")
	b.WriteString("该席关注点：" + d.SeatFocus + "\n")
	if d.Conclusion != "" {
		b.WriteString("该席评审结论：" + d.Conclusion + "\n")
	}
	b.WriteString(fmt.Sprintf("本版评审问题（资产内共 %d 条；下列为该席相关）：\n", d.FindingsCount))
	if len(d.Findings) == 0 {
		b.WriteString("-（该席在本版评审里没有结构化问题；按席位镜头 + 简历 + 岗位出题，不编造）\n")
	}
	for _, f := range d.Findings {
		line := "- "
		if f.Severity != "" {
			line += "[" + f.Severity + "]"
		}
		if f.Kind != "" {
			line += "[" + f.Kind + "]"
		}
		line += f.Problem
		if f.Evidence != "" {
			line += "（证据：" + f.Evidence + "）"
		}
		b.WriteString(line + "\n")
	}
	if len(d.Risks) > 0 {
		b.WriteString("风险/缺口：\n")
		for _, r := range d.Risks {
			b.WriteString(r + "\n")
		}
	}
	if len(d.Evidence) > 0 {
		b.WriteString("可引用证据：\n")
		for _, e := range d.Evidence {
			b.WriteString("- " + e + "\n")
		}
	}
	if len(d.Keywords) > 0 {
		b.WriteString("关键词：" + strings.Join(d.Keywords, " · ") + "\n")
	}
	return strings.TrimSpace(b.String())
}

func (d *Digest) fit() {
	if d == nil {
		return
	}
	// 逐级收缩：问题 → 风险 → 证据 → 描述/关注点 → 硬截断。
	for pass := 0; pass < 8 && EstimateTokens(d.render()) > MaxDigestTokens; pass++ {
		switch {
		case len(d.Findings) > 2:
			d.Findings = d.Findings[:len(d.Findings)-1]
		case len(d.Risks) > 1:
			d.Risks = d.Risks[:len(d.Risks)-1]
		case len(d.Evidence) > 1:
			d.Evidence = d.Evidence[:len(d.Evidence)-1]
		case len([]rune(d.SeatDescription)) > 240:
			d.SeatDescription = capRunes(d.SeatDescription, 240)
		case len([]rune(d.SeatFocus)) > 200:
			d.SeatFocus = capRunes(d.SeatFocus, 200)
		case len(d.Keywords) > 0:
			d.Keywords = d.Keywords[:len(d.Keywords)-1]
		default:
			text := d.Text()
			if EstimateTokens(text) <= MaxDigestTokens {
				return
			}
			// 兜底：保留前 1500*4 字符（含截断标记）。
			max := MaxDigestTokens * 4
			r := []rune(text)
			if len(r) > max {
				text = string(r[:max-len([]rune("\n[truncated]"))]) + "\n[truncated]"
			}
			// 这里无法再回写各字段；Text() 调用方感知不到截断。由调用方用 DigestText 返回的
			// 结构再次渲染；为保证 ≤1500，调用方在 Text() 结果上再做一次硬截断。
			return
		}
	}
}

// TextBounded 返回保证 ≤MaxDigestTokens 的摘要文本（兜底硬截断）。
func (d Digest) TextBounded() string {
	text := d.Text()
	if EstimateTokens(text) <= MaxDigestTokens {
		return text
	}
	max := MaxDigestTokens * 4
	r := []rune(text)
	suffix := "…"
	keep := max - len([]rune(suffix))
	if keep < 0 {
		keep = 0
	}
	return string(r[:keep]) + suffix
}

// EstimateTokens 与 resume.estimateTokens 同口径（4 字符/token）。
func EstimateTokens(s string) int {
	n := len([]rune(s))
	if n == 0 {
		return 0
	}
	return (n + 3) / 4
}

// Payload GET /api/resume/history/{id}/review-asset 的回包（owner-only；不含简历正文/P1 原文）。
func Payload(a *Asset, seat string) map[string]any {
	if a == nil {
		return nil
	}
	seat = NormalizeSeat(seat)
	d := DigestFor(a, seat)
	panel := a.Panel()
	out := map[string]any{
		"id": a.ID, "review_id": a.ReviewID, "history_id": a.HistoryID, "snapshot_id": a.SnapshotID,
		"target_role": a.TargetRole, "company_name": a.CompanyName, "jd_hash": a.JDHash,
		"seat": a.Seat, "seat_name": SeatName(a.Seat),
		"seat_description": a.SeatDescription, "seat_focus": a.SeatFocus,
		"source": a.Source, "created_at": a.CreatedAt,
		"findings": a.Findings(), "risks": a.Risks(), "evidence": a.Evidence(),
		"score": a.Score(), "findings_count": len(a.Findings()),
		"selected_seat": seat, "selected_seat_name": SeatName(seat),
		"digest": d, "digest_text": strings.TrimSpace(d.TextBounded()),
	}
	if panel != nil {
		out["panel"] = panel.Seats
		if panel.ATS != nil {
			out["panel_ats"] = panel.ATS
		}
		out["keywords"] = panel.Keywords
	} else {
		out["panel"] = map[string]SeatPanel{}
		out["keywords"] = []string{}
	}
	return out
}

func renderRisk(r Risk) string {
	text := strings.TrimSpace(r.Text)
	if text == "" {
		return ""
	}
	line := "- "
	if r.Severity != "" {
		line += "[" + r.Severity + "]"
	}
	if r.Kind != "" {
		line += "[" + r.Kind + "]"
	}
	line += text
	if r.Evidence != "" {
		line += "（" + r.Evidence + "）"
	}
	return line
}

func containsSeat(seats []string, seat string) bool {
	for _, s := range seats {
		if s == seat {
			return true
		}
	}
	return false
}

func sortFindings(in []Finding) []Finding {
	out := append([]Finding{}, in...)
	// 稳定排序：P0 < P1 < P2 < P3，其余排最后；同档保持原顺序。
	rank := func(s string) int {
		switch strings.ToUpper(strings.TrimSpace(s)) {
		case "P0":
			return 0
		case "P1":
			return 1
		case "P2":
			return 2
		case "P3":
			return 3
		}
		return 9
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && rank(out[j].Severity) < rank(out[j-1].Severity); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
