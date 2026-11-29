// parse_boundaries.go — v5.0.0 FR-10（FR-50-102/103，复核定案 2026-11-08）：
// 解析退化三态 + unclassified 候选管道 + 资历画像五档。
//
// 纪律（06 §2.10 日期真实性红线）：空窗/重叠/「至今」/Expected 毕业日期均为真实历史——
// 本文件只做「检测与打标」，永不修改用户文本、永不把日期当错误。
// 解析器职责 = 不丢内容 + 打候选标签（FR-50-102）：不可分类段落 → unclassified 候选
// 原样带入段一由 LLM 归类重组；三态退化流程不断（friction=0，退化文案由客户端承载）。
package deepdig

import (
	"math"
	"regexp"
	"strings"
)

// DegradeState 解析退化三态（04 §8；none=无退化）
// no_text_layer：扫描件/图片 PDF/乱码；jumbled_order：双栏乱序（Canva/Word 导出常见）；
// ultra_short：超短文档（<100 词——评分基准切学生/初级档）。
type DegradeState string

const (
	DegradeNone         DegradeState = "none"
	DegradeNoTextLayer  DegradeState = "no_text_layer"
	DegradeJumbledOrder DegradeState = "jumbled_order"
	DegradeUltraShort   DegradeState = "ultra_short"
)

// ParseCandidate 解析候选（04 §8 schema：{id, tag, raw_text, hint}）
type ParseCandidate struct {
	ID      string `json:"id"`
	Tag     string `json:"tag"` // classified | unclassified
	RawText string `json:"raw_text"`
	Hint    string `json:"hint,omitempty"`
}

// ResumeProfile 资历画像五档（FR-50-103）：注入四处——出题难度/评分基准/模板货架排序/整合亮点口径
type ResumeProfile struct {
	Profile string `json:"profile"` // intern | entry | mid | senior | executive
	Basis   string `json:"profile_basis"`
}

var (
	secHeaderRe = regexp.MustCompile(`^(工作经历|职业经历|教育经历|教育背景|技能|专业技能|项目经历|个人简介|个人总结|自我评价|证书|荣誉|奖项|语言|校园实践|实习经历|经历|summary|skills?|experience|education|projects?|certifications?|languages?|profile|objective|activities|honors?|awards?)\s*[:：]?\s*$`)
	dateHintRe  = regexp.MustCompile(`(19|20)\d{2}`)
	bulletRe    = regexp.MustCompile(`^\s*([-•·▪◦*]|\d+[.、)])\s*`)
)

// splitCandidates 段落切分（不丢内容：每个字符都进某个候选）。
// 规则：空行/节标题行切段；节标题行自身归入下一候选头部（hint=节名）。
func splitCandidates(text string) []ParseCandidate {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var out []ParseCandidate
	var cur strings.Builder
	hint := ""
	flush := func() {
		body := strings.TrimSpace(cur.String())
		cur.Reset()
		if body == "" {
			return
		}
		tag := "unclassified"
		if hint != "" || secHeaderRe.MatchString(strings.TrimSpace(strings.Split(body, "\n")[0])) {
			tag = "classified"
		}
		out = append(out, ParseCandidate{
			ID:      "p" + itoa02(len(out)+1),
			Tag:     tag,
			RawText: body,
			Hint:    hint,
		})
		hint = ""
	}
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" {
			flush()
			continue
		}
		if secHeaderRe.MatchString(t) {
			flush()
			hint = t
			continue
		}
		cur.WriteString(ln)
		cur.WriteString("\n")
	}
	flush()
	return out
}

func itoa02(n int) string {
	if n >= 10 {
		return string(rune('a'+n/10-1)) + string(rune('0'+n%10)) // p10 之后 a0,b1…仅内部键不外显
	}
	return string(rune('0' + n))
}

// detectDegrade 退化三态检测（纯本地零 LLM；判定顺序 no_text_layer → ultra_short → jumbled_order）。
// 双栏乱序启发式：大量极短行（<12 字符）且行数足够多 —— 列式导出的典型形态（正常简历正文行少有超短行）。
func detectDegrade(text string) DegradeState {
	compact := strings.TrimSpace(text)
	if len([]rune(compact)) < 10 { // 近乎无文本（扫描件/图片 PDF 提取空——可用文本层不存在）
		return DegradeNoTextLayer
	}
	// 词数口径：拉丁按空白切词 + CJK 按字（<100 词 → ultra_short，FR-50-102③）
	words := len(strings.Fields(compact))
	cjk := 0
	for _, r := range compact {
		if r >= 0x4e00 && r <= 0x9fff {
			cjk++
		}
	}
	if words+cjk < 100 {
		return DegradeUltraShort
	}
	lines := strings.Split(compact, "\n")
	short := 0
	total := 0
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" || bulletRe.MatchString(t) {
			continue
		}
		total++
		if len([]rune(t)) < 12 {
			short++
		}
	}
	if total >= 20 && float64(short)/math.Max(1, float64(total)) > 0.45 {
		return DegradeJumbledOrder
	}
	return DegradeNone
}

// inferProfile 资历画像五档推断（FR-50-103；纯内容启发，零 LLM）。
// 信号：日期区间计数（年数）、管理词（带 X 人/团队/经理/总监/VP/C-Level）、实习词。
func inferProfile(text string) ResumeProfile {
	lower := strings.ToLower(text)
	// 年数：日期区间跨度粗估（最早 19xx/20xx 年 vs 当前）
	years := dateHintRe.FindAllString(text, 32)
	span := 0
	if len(years) >= 2 {
		minY, maxY := 9999, 0
		for _, y := range years {
			n := int(y[0]-'0')*1000 + int(y[1]-'0')*100 + int(y[2]-'0')*10 + int(y[3]-'0')
			if n >= 1980 && n <= 2099 {
				if n < minY {
					minY = n
				}
				if n > maxY {
					maxY = n
				}
			}
		}
		if minY <= maxY && maxY >= 2000 {
			span = maxY - minY
			if span > 40 {
				span = 40
			}
		}
	}
	executive := strings.Contains(lower, "vp") || strings.Contains(lower, "vice president") ||
		strings.Contains(lower, "chief") || strings.Contains(lower, "cxo") ||
		strings.Contains(text, "首席") || strings.Contains(text, "副总裁") || strings.Contains(text, "总经理")
	seniorTitle := strings.Contains(text, "总监") || strings.Contains(text, "高级") || strings.Contains(text, "资深") ||
		strings.Contains(lower, "director") || strings.Contains(lower, "senior") || strings.Contains(lower, "lead")
	intern := strings.Contains(text, "实习") || strings.Contains(lower, "intern") || strings.Contains(text, "实习生")
	manager := strings.Contains(text, "经理") || strings.Contains(lower, "manager") || dateHintRe.MatchString(text) && span >= 2
	switch {
	case intern && span <= 2:
		return ResumeProfile{Profile: "intern", Basis: "实习/在校信号"}
	case span <= 2 && !seniorTitle:
		return ResumeProfile{Profile: "entry", Basis: "职业年数 ≤2 年（或超短文档按初级档基准）"}
	case executive || (span >= 12 && seniorTitle):
		return ResumeProfile{Profile: "executive", Basis: "高管职级信号 + 长年资"}
	case span >= 8 || seniorTitle:
		return ResumeProfile{Profile: "senior", Basis: "资深职级或 ≥8 年年资"}
	case manager && span >= 3:
		return ResumeProfile{Profile: "mid", Basis: "管理/独立贡献 3 年以上"}
	default:
		return ResumeProfile{Profile: "mid", Basis: "默认中级档（无强信号）"}
	}
}

// analyzeInput start 时一次算齐：degrade + candidates + profile（写入 stage1_json；段二 S35 带 profile）。
func analyzeInput(resumeText string) (DegradeState, []ParseCandidate, ResumeProfile) {
	return detectDegrade(resumeText), splitCandidates(resumeText), inferProfile(resumeText)
}
