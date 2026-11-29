// hardgap.go — v3.10.2 确定性硬缺口架构（存在性与叙述拆开）。
//
// 背景（2026-11-02 实测归因）：glm-5.3 在 v3.10.1 提示词下对同一简历多次输出全 safe 体检卡——
// 根因是提示词同时要求「30-40% gap 配比 + 至少 2 条 gap」，等于逼模型「证明不存在的东西存在」，
// 模型在编造与全 safe 之间二选一随机摆动。v3.10.1 的 gapN==0 兜底只在整场全 safe 时触发，
// 且依赖模型自己写的 benchmark gap 态——模型输出偏了兜底跟着偏。
//
// v3.10.2 架构（与 PRD R9/R12「确定性优先、宁缺毋假」一脉相承）：
//
//	存在性（纯代码，零 LLM，不受单次模型输出波动影响）
//	    = benchmark 的 gap/unwritten 态条目 − 简历文本命中
//	叙述（LLM）
//	    = gap 体检卡（锚点引用 + 解释 + 补齐路径）——LLM 只负责写卡，不负责决定有没有缺口
//	对账（服务端强制，run() 织入）
//	    硬缺口未被任何 gap 卡覆盖 → R12 同款拒收重生成（带违规明细定向补写）
//	    重生成仍漏 → 确定性模板合成（锚点 = 缺口关键词最邻近句，规则可算）——零 LLM
//	产品保证
//	    硬缺口清单非空时，用户界面必须呈现全部硬缺口（无论 LLM 返回什么）
package deepdig

import (
	"context"
	"fmt"
	"log"
	"strings"
	"unicode"

	"pivotpath/server/internal/trace"
)

// HardGap 硬缺口：存在性由纯代码判定（benchmark 条目 × 简历文本），叙述兜底可零 LLM 合成。
type HardGap struct {
	Topic  string // benchmark 条目名（如「容器化运维经验」）
	State  string // gap（真缺）| unwritten（疑似有没写——问句确认）
	Action string // 补齐路径 / 确认动作（benchmark action 原文）
	Anchor string // 最邻近原文句（规则算出；空 = 简历中完全无邻近句）
}

/* ---------- 关键词提取与命中（纯代码，可解释） ---------- */

// topicTokens 提取 topic 的判定关键词。
// 规则：按非文字字符切分 → ASCII/数字词（≥2 字符，小写化，如 k8s、mysql、ci/cd 拆成 ci、cd）
// + 中文连续段整段 + 长段（≥4 字）的 2 字滑窗（捕捉「高并发」「系统设计」这类部分命中）。
func topicTokens(topic string) []string {
	var toks []string
	var buf []rune
	flush := func() {
		if len(buf) == 0 {
			return
		}
		s := strings.TrimSpace(string(buf))
		buf = buf[:0]
		if s == "" {
			return
		}
		if isASCIIWord(s) {
			toks = append(toks, strings.ToLower(s))
			return
		}
		runes := []rune(s)
		if len(runes) >= 2 {
			toks = append(toks, s) // 整段（较具体）
		}
		if len(runes) >= 4 {
			for i := 0; i+2 <= len(runes); i++ {
				toks = append(toks, string(runes[i:i+2])) // 2 字滑窗（较宽松）
			}
		}
	}
	for _, r := range topic {
		if isWordRune(r) {
			buf = append(buf, r)
		} else {
			flush()
		}
	}
	flush()
	return toks
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// isASCIIWord 整词是否全 ASCII（字母/数字，含内嵌点与斜杠如 v2.x、ci/cd 由切分器保证无符号）
func isASCIIWord(s string) bool {
	for _, r := range s {
		if r >= 0x80 {
			return false
		}
	}
	return true
}

// resumeHit 简历文本是否命中 topic（任一关键词出现即命中）。
// 命中判定宁松勿紧：命中 = 不算硬缺口。硬缺口清单是「必须呈现的下限」，不是上限——
// 语义边缘情况（同义改写）由 LLM gap 卡与 benchmark 原文呈现补足，不靠这段代码穷举。
func resumeHit(resume, topic string) bool {
	resumeLower := strings.ToLower(resume)
	for _, t := range topicTokens(topic) {
		if len([]rune(t)) >= 2 && strings.Contains(resumeLower, t) {
			return true
		}
	}
	return false
}

// ComputeHardGaps 硬缺口清单：benchmark 的 gap / unwritten 态条目中简历文本未命中者。
// have / terminology 态不参与（简历已有该能力，只是写法或叫法问题）。
// benchmark 本身由 LLM 产出，但「简历里有没有写」这一步是纯代码复核——
// 模型说 gap 而简历实际命中 → 不算硬缺口；模型说 gap 且简历确实没有 → 铁的硬缺口。
func ComputeHardGaps(bench []BenchmarkItem, resume string) []HardGap {
	var out []HardGap
	for _, b := range bench {
		if b.State != "gap" && b.State != "unwritten" {
			continue
		}
		if strings.TrimSpace(b.Topic) == "" {
			continue
		}
		if resumeHit(resume, b.Topic) {
			continue // 简历文本命中：该能力已有落笔，不是硬缺口
		}
		out = append(out, HardGap{Topic: b.Topic, State: b.State, Action: b.Action})
	}
	return out
}

/* ---------- 覆盖对账（LLM gap 卡 vs 硬缺口清单） ---------- */

// GapCoverage 返回硬缺口清单中没有被任何 LLM gap 卡覆盖的部分。
// 覆盖判定：某张 suggestion_class=gap 的卡，其 issues/suggestion/question 文本
// 命中该硬缺口 topic 的任一关键词（锚点 quote 按定义不含缺口词，不参与判定）。
func GapCoverage(hards []HardGap, segs []SegmentLLM) []HardGap {
	if len(hards) == 0 {
		return nil
	}
	// 预拼 LLM gap 卡的可判定文本（小写化一次）
	var cardTexts []string
	for _, sg := range segs {
		if sg.SuggestionClass != "gap" {
			continue
		}
		joined := strings.ToLower(strings.Join(sg.Issues, " ") + " " + sg.Suggestion + " " + sg.Question)
		cardTexts = append(cardTexts, joined)
	}
	var missed []HardGap
	for _, h := range hards {
		covered := false
		for _, ct := range cardTexts {
			for _, t := range topicTokens(h.Topic) {
				if len([]rune(t)) >= 2 && strings.Contains(ct, t) {
					covered = true
					break
				}
			}
			if covered {
				break
			}
		}
		if !covered {
			missed = append(missed, h)
		}
	}
	return missed
}

/* ---------- 确定性锚点（缺口关键词最邻近句，规则可算） ---------- */

// splitSentences 分句（中英文句读 + 换行；保留原文逐字——锚点要过 quote 硬闸）。
func splitSentences(text string) []string {
	var out []string
	var buf []rune
	flush := func() {
		if len(buf) > 0 {
			out = append(out, string(buf))
			buf = buf[:0]
		}
	}
	for _, r := range text {
		switch r {
		case '。', '；', '!', '！', '?', '？', '\n', ';':
			flush()
		default:
			buf = append(buf, r)
		}
	}
	flush()
	// 过滤空白句
	var clean []string
	for _, s := range out {
		if strings.TrimSpace(s) != "" {
			clean = append(clean, s)
		}
	}
	return clean
}

// NearestSentence 锚点 = 离缺口关键词最邻近的简历原文句。
// 评分规则：句子与 topic 关键词的重叠数（去重后）最高者胜；平分取更早出现的句子；
// 全部零分回退 positionalAnchor（技能/技术栈清单=补齐落点）；仍无则返回空串。
func NearestSentence(resume, topic string) string {
	toks := dedupe(topicTokens(topic))
	if len(toks) == 0 {
		return ""
	}
	sents := splitSentences(resume)
	best, bestScore := "", 0
	for _, s := range sents {
		sl := strings.ToLower(s)
		score := 0
		for _, t := range toks {
			if strings.Contains(sl, t) {
				score++
			}
		}
		if score > bestScore {
			best, bestScore = s, score
		}
	}
	if bestScore == 0 {
		return PositionalAnchor(resume)
	}
	// 40 字封口（与 evidence.quote 同口径；锚点过长反而淹没缺口）
	if r := []rune(best); len(r) > 40 {
		best = string(r[:40])
	}
	return best
}

// PositionalAnchor 位置锚点：缺口与简历全文零重叠时的落点提示——
// 技能/技术栈清单所在句（补齐后它将出现在这里）。找不到返回空串。
func PositionalAnchor(resume string) string {
	sents := splitSentences(resume)
	markers := []string{"技能", "技术栈", "技术", "skills"}
	for i, s := range sents {
		low := strings.ToLower(s)
		for _, m := range markers {
			if strings.Contains(low, m) {
				// 标题行太短（如单独的「技能」两字）→ 取下一句（真正的清单内容）
				if len([]rune(s)) < 6 && i+1 < len(sents) {
					return clip40(sents[i+1])
				}
				return clip40(s)
			}
		}
	}
	return ""
}

func clip40(s string) string {
	if r := []rune(s); len(r) > 40 {
		return string(r[:40])
	}
	return s
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

/* ---------- 确定性模板合成（最终兜底，零 LLM） ---------- */

// SynthesizeGapSegment 用确定性模板为硬缺口合成 gap 体检卡。
// 纪律：锚点（若有）逐字取自简历原文（构造上必过 quote 硬闸）；不代写任何话术，
// 只给补齐路径；issues 首条显式声明「锚点≠证据」语义（PRD 真缺不代写）。
func SynthesizeGapSegment(hg HardGap, resume string) SegmentLLM {
	anchor := NearestSentence(resume, hg.Topic)
	// 锚点分两类：重叠锚点（现状句——缺口在其后）与位置锚点（技能清单=补齐落点）。
	// 判别：位置锚点一定来自 PositionalAnchor（技能/技术栈行）；重叠锚点与 topic 有 token 交集。
	positional := anchor != "" && !resumeHit(anchor, hg.Topic)
	issues := []string{}
	if hg.State == "unwritten" {
		issues = append(issues, "疑似有但没写出来：「"+hg.Topic+"」——若是真实经历请补写，不是则按补齐路径规划")
	} else {
		issues = append(issues, "真缺：「"+hg.Topic+"」——简历中未见相关内容")
	}
	suggestion := hg.Action
	if strings.TrimSpace(suggestion) == "" {
		suggestion = "补齐路径待规划：围绕「" + hg.Topic + "」做一个小项目/一次实践，把过程与结果沉淀成简历素材"
	}
	question := "简历中未见「" + hg.Topic + "」相关内容——需要补齐吗？"
	if anchor != "" {
		if positional {
			issues = append(issues, "上方锚点=建议补齐落点（技能/技术栈清单处）——当前简历未见该内容")
		} else {
			// 重叠锚点在场：声明锚点语义（锚点展示的是现状，缺口在其后——不是证据）
			issues = append(issues, "上方锚点≠证据：它展示的是简历现状，缺口在其后")
		}
	}
	return SegmentLLM{
		Quote:           anchor,
		Verdict:         "有问题",
		Issues:          issues,
		Suggestion:      suggestion,
		Question:        question,
		SuggestionClass: "gap",
		DefaultAction:   "none",
	}
}

/* ---------- 对账织入（run() 调用——拒收重生成 + 最终兜底清单） ---------- */

// reconcileHardGaps 硬缺口对账：LLM gap 卡覆盖全部硬缺口 → 返回空；
// 有漏 → R12 同款拒收重生成一次（带违规明细，模型定向补写 gap 卡）；
// 重生成结果先重过 R12 评分依据卡校验（不过则弃用重生成结果、保留原产物——
// 评分依据卡完整性优先于 gap 覆盖，缺口由确定性合成兜底，两头都不破）；
// 返回值 = 最终产物上仍漏的硬缺口清单（调用方逐条确定性合成，保证产品行为）。
func (s *Service) reconcileHardGaps(ctx context.Context, accountID, resume, intent, jd string, f1 *Fire1, prior *priorInfo, trRec *trace.Rec) []HardGap {
	hards := ComputeHardGaps(f1.Benchmark, resume)
	if trRec != nil {
		sp := trRec.Begin("hard_gap_compute", "硬缺口清单计算（benchmark gap/unwritten 态 − 简历文本命中，纯代码零 LLM）")
		if len(hards) == 0 {
			sp.Out("硬缺口 0 条（基准要求均有落笔或基准无 gap/unwritten 态）")
		} else {
			topics := make([]string, 0, len(hards))
			for _, h := range hards {
				topics = append(topics, h.Topic+"（"+h.State+"）")
			}
			sp.Out(fmt.Sprintf("硬缺口 %d 条：%s", len(hards), strings.Join(topics, "、")))
		}
		sp.End()
	}
	if len(hards) == 0 {
		return nil
	}
	missed := GapCoverage(hards, f1.Segments)
	if len(missed) == 0 {
		if trRec != nil {
			sp := trRec.Begin("hard_gap_covered", "硬缺口全部由 LLM gap 卡覆盖（对账通过）")
			sp.Out(fmt.Sprintf("%d 条硬缺口全部在场", len(hards)))
			sp.End()
		}
		return nil
	}
	// 拒收重生成（R12 同款）：带上违规明细让模型定向补写
	missTopics := make([]string, 0, len(missed))
	for _, h := range missed {
		missTopics = append(missTopics, h.Topic)
	}
	bizErr := fmt.Sprintf(
		"硬缺口对账不过：以下基准缺口在简历文本中零落笔，但 segments 中没有任何 gap 体检卡覆盖它们：%s。"+
			"必须在 segments 里为每个列出的缺口补一张 gap 卡（suggestion_class=gap）：quote 引用离该缺口最近的一句简历原文（锚点，必须逐字）；"+
			"issues 写缺什么（锚点≠证据——锚点展示的是现状，缺口在其后）；suggestion 只给补齐路径不给话术。"+
			"注意：已有 gap 卡与 safe 卡保持原样，不要改动其他内容；真没有的缺口不许编造，只补列出的这些。",
		strings.Join(missTopics, "、"))
	if trRec != nil {
		sp := trRec.Begin("hard_gap_reject", "硬缺口对账拒收（重生成补写 gap 卡）")
		sp.Out(bizErr)
		sp.End()
	}
	log.Printf("[deepdig] 硬缺口对账拒收（%d 条无 gap 卡覆盖：%s）——重生成补写", len(missTopics), strings.Join(missTopics, "、"))
	var f1b Fire1
	if err := s.LLM.RegenerateJSON(ctx, accountID, "S11", s11Vars(resume, intent, jd, prior),
		f1, bizErr, &f1b); err != nil { // v3.11.0：vars 含 prior 块（重生成不丢评分连续性纪律）
		if trRec != nil {
			sp := trRec.Begin("hard_gap_regen_fail", "重生成失败（走确定性合成兜底）")
			sp.Out(err.Error())
			sp.End()
		}
		return missed // 重生成通道失败：原产物 + 确定性合成（产品行为不变）
	}
	// 重生成结果必须先过 R12（评分依据卡是更高优先级的硬闸）
	if verr := s.validateScoreCards(&f1b, resume); verr != nil {
		if trRec != nil {
			sp := trRec.Begin("hard_gap_regen_reject", "重生成产物 R12 不过（弃用，保留原产物+确定性合成）")
			sp.Out(verr.Error())
			sp.End()
		}
		return missed
	}
	// R12 通过：重生成产物转正（分数口径同步），再对一次账
	if f1b.ScoreCards.Resume != nil {
		f1b.Scores.Resume = f1b.ScoreCards.Resume.Total
	}
	if f1b.ScoreCards.Ability != nil {
		f1b.Scores.Ability = f1b.ScoreCards.Ability.Total
	}
	hards2 := ComputeHardGaps(f1b.Benchmark, resume)
	missed2 := GapCoverage(hards2, f1b.Segments)
	if trRec != nil {
		sp := trRec.Begin("hard_gap_regen_done", "重生成产物对账")
		sp.Out(fmt.Sprintf("硬缺口 %d 条 → 仍漏 %d 条", len(hards2), len(missed2)))
		sp.End()
	}
	*f1 = f1b
	if len(missed2) == 0 {
		return nil
	}
	return missed2 // 仍漏：确定性合成兜底（产品保证不破）
}
