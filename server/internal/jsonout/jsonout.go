// Package jsonout — 大模型结构化输出的统一解析梯子（r61）。
//
// 背景与纪律（用户口径）：
//   - 模型偶尔给出括号不平衡、字符串未闭合、根对象提前闭合的长 JSON，**不能一失败就重发**：
//     重发一次 P1 就是 70s / 15k tokens 的真金白银，而且大概率复现同类畸形；
//   - 先自己修：确定性结构修复（分隔符级）→ 宽容解析（按 key/value 重抽取）→
//     最后按**必需字段**做正则/括号级宽提取；
//   - 只有「重要字段确实拿不出来」才允许调用方重发——由 Report.Missing 明确表达；
//   - 全程零内容编造：所有值都来自模型原文片段，只是把它重新装回合法结构。
//
// 调用方：resume（P1/P2/解析/organize/variant/tailor/roundtable）、studentresume 等
// 所有「拿模型原文 text 再自己 json.Unmarshal」的位置都应走这里。
package jsonout

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"pivotpath/server/internal/llm"
)

// Level 本次解析走到梯子的哪一级（留痕/统计用）。
type Level string

const (
	LevelStrict   Level = "strict"   // 一次 parse 成功（含多个顶层对象合并）
	LevelRepaired Level = "repaired" // 确定性结构修复（分隔符级）
	LevelLenient  Level = "lenient"  // 宽容解析（结构错误按 key/value 重抽取）
	LevelFields   Level = "fields"   // 必需字段级宽提取（前几级都救不回来时）
)

// Report 一次解析的结果说明。
type Report struct {
	Level     Level    `json:"level"`
	Note      string   `json:"note,omitempty"`
	Missing   []string `json:"missing,omitempty"`   // required 里仍然缺的键
	Objects   int      `json:"objects,omitempty"`   // 识别到的顶层对象个数
	RawChars  int      `json:"raw_chars,omitempty"` // 原始文本长度（rune 数）
	Repaired  bool     `json:"repaired"`
	NeedRetry bool     `json:"need_retry"` // 只有它=true 时调用方才应重发
	// Truncated=true：命中的宽容/字段级结果来自「EOF 时括号/引号仍未配平」的原文，
	// 也就意味着某个字段值可能只拿到半截（最后一条 bullet/一句总结被切断）。
	// 容错解析仍返回 map（P1 报告类调用方可以照旧使用），但交付物（P2/variant/tailor）
	// 必须把它视同 NeedRetry 重发一次——半截内容进了最终 PDF/DOCX 比重发贵得多。
	Truncated bool `json:"truncated"`
}

// Parse 解析模型输出文本；required 为业务必需字段（空表示不做字段级强校验）。
//   - 只要能拿到 map 就返回 map（即使 Required 缺字段），err 为 nil；
//   - Report.Missing 非空 → 调用方应把 NeedRetry 当依据决定要不要重发；
//   - 完全解析不出 map 才返回 err（此时调用方必须重发/失败）。
//
// 关键：四级都跑一遍再挑「能覆盖最多必需字段」的结果——不能因为一级碰巧解析出
// 一个错的/残缺的对象就提前收工（实测：正文里的某个小对象会被误当成根对象）。
func Parse(text string, required []string) (map[string]any, Report, error) {
	rep := Report{Level: LevelStrict, RawChars: len([]rune(text))}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil, rep, errors.New("jsonout: 输出为空")
	}
	// r63c：业务所有调用方都期望一个 JSON 对象。以前 normalize 会静默截到第一个 '{'，
	// 把 `[{...}]` 当成内层对象返回（数组语义被悄悄丢掉）。根是数组时显式报错，
	// 让调用方按坏 JSON 处理（重发/失败），绝不猜「大概想返回第一个元素」。
	if rootIsArray(trimmed) {
		return nil, rep, fmt.Errorf("jsonout: 根节点是数组（业务要求 JSON 对象），前 80 字：%s", clip(trimmed, 80))
	}

	core := normalize(trimmed)
	// 截断判定只对「可能把半截值当成功」的宽容/字段级结果有意义；严格/结构修复能成功，
	// 说明原文的顶层容器已经配平（修复级不补 EOF 缺失的括号/引号），不算截断。
	truncated := truncatedStructure(core)
	type cand struct {
		m         map[string]any
		level     Level
		note      string
		objects   int
		truncated bool
	}
	var cands []cand

	// ① 严格：剥围栏/前后噪声 → 顶层对象切分（模型常把一个大对象拆成多个根对象）。
	if m, n, ok := strictObjects(core, required); ok {
		note := ""
		if n > 1 {
			note = fmt.Sprintf("严格解析：合并 %d 个顶层对象", n)
		}
		cands = append(cands, cand{m: m, level: LevelStrict, note: note, objects: n})
	}
	// ② 确定性结构修复：只动分隔符，不动字符串内容。
	if m, ok := repaired(core); ok {
		cands = append(cands, cand{m: m, level: LevelRepaired, note: "确定性结构修复（分隔符级）"})
	}
	// ③ 宽容解析：按 key/value 重抽取，容忍多余闭合符/缺逗号/字符串未闭合。
	if m, ok := lenient(core); ok {
		cands = append(cands, cand{m: m, level: LevelLenient, note: "宽容解析（按 key/value 重抽取）", truncated: truncated})
	}
	// ④ 字段级宽提取：只保证 required 的顶层键能拿到（值仍是模型原文片段）。
	if len(required) > 0 {
		if m, got := extractFields(trimmed, required); len(got) > 0 {
			cands = append(cands, cand{m: m, level: LevelFields,
				note: fmt.Sprintf("字段级宽提取 %d/%d：%s", len(got), len(required), strings.Join(got, ",")), truncated: truncated})
		}
	}

	if len(cands) == 0 {
		return nil, rep, fmt.Errorf("jsonout: 无法解析（%d 字，前 80 字：%s）", rep.RawChars, clip(trimmed, 80))
	}

	best := cands[0]
	bestScore := score(best.m, required)
	for _, c := range cands[1:] { // 同级优先取更靠前的（严格 > 修复 > 宽容 > 字段）
		if s := score(c.m, required); s > bestScore {
			best, bestScore = c, s
		}
	}
	rep.Level, rep.Repaired, rep.Note, rep.Objects = best.level, best.level != LevelStrict, best.note, best.objects
	if rep.Level == LevelStrict && best.note != "" {
		rep.Note = best.note
	}
	rep.Truncated = best.truncated
	finish(&rep, best.m, required)
	return best.m, rep, nil
}

// score 用「命中的必需字段数」当分数；没有必需字段时用键数量（越大信息越全）。
func score(m map[string]any, required []string) int {
	if len(required) == 0 {
		return len(m)
	}
	n := 0
	for _, k := range required {
		if _, ok := m[k]; ok {
			n++
		}
	}
	return n
}

// finish 统一收口：算出 Missing / NeedRetry。
func finish(rep *Report, m map[string]any, required []string) {
	for _, k := range required {
		if _, ok := m[k]; !ok {
			rep.Missing = append(rep.Missing, k)
		}
	}
	// 缺必需字段 = 严重缺数据，调用方才应重发（0 成本修复优先）。
	rep.NeedRetry = len(rep.Missing) > 0
}

/* ---------- ① 严格：顶层对象切分与合并 ---------- */

func normalize(t string) string {
	t = strings.TrimSpace(t)
	t = strings.TrimPrefix(t, "```json")
	t = strings.TrimPrefix(t, "```")
	if i := strings.Index(t, "{"); i > 0 {
		t = t[i:]
	}
	return strings.TrimSpace(t)
}

// rootIsArray 判断（剥掉 code fence 后）文本是否以 '[' 开头，即根节点是数组。
func rootIsArray(t string) bool {
	t = strings.TrimSpace(t)
	t = strings.TrimPrefix(t, "```json")
	t = strings.TrimPrefix(t, "```")
	return strings.HasPrefix(strings.TrimSpace(t), "[")
}

// strictObjects 切分顶层对象；多个根对象时先选「根」，再用其余对象补缺键。
//
// r63c（审查 P2-10）：模型常先给一个「示例：{...}」，再给「正式结果：{...}」。
// 旧实现「先出现者优先」会让示例对象的小 panel/字段盖住正文答案。现在：
//   - 根对象 = 命中 required 最多者；同分再比键数（体量）；再同分才保留先出现者；
//   - 其它对象只用来补缺键（不覆盖根对象已有键）；其它对象之间仍先出现者优先。
func strictObjects(t string, required []string) (map[string]any, int, bool) {
	spans := splitTopLevelObjects(t)
	if len(spans) == 0 {
		return nil, 0, false
	}
	objs := make([]map[string]any, 0, len(spans))
	for _, sp := range spans {
		var m map[string]any
		if json.Unmarshal([]byte(sp), &m) == nil && m != nil && len(m) > 0 {
			objs = append(objs, m)
		}
	}
	if len(objs) == 0 {
		return nil, 0, false
	}
	root := 0
	for i := 1; i < len(objs); i++ {
		if betterTopObject(objs[i], objs[root], required) {
			root = i
		}
	}
	merged := objs[root]
	for i, m := range objs {
		if i == root {
			continue
		}
		mergeObject(merged, m) // 根对象已有键不覆盖；补缺时按原始出现顺序
	}
	return merged, len(objs), true
}

// betterTopObject 根对象优先级：命中 required 多者优先（无 required 时用键数），
// 同分比体量（键数），仍同分保留先出现者（返回 false）。
func betterTopObject(a, b map[string]any, required []string) bool {
	sa, sb := score(a, required), score(b, required)
	if sa != sb {
		return sa > sb
	}
	return len(a) > len(b)
}

// splitTopLevelObjects 提取深度 0 的 {...} 片段（字符串内的括号不计）。
func splitTopLevelObjects(t string) []string {
	out := []string{}
	depth, start := 0, -1
	inStr, esc := false, false
	for i := 0; i < len(t); i++ {
		c := t[i]
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{':
			if depth == 0 {
				start = i
			}
			depth++
		case '}':
			if depth > 0 {
				depth--
				if depth == 0 && start >= 0 {
					out = append(out, t[start:i+1])
					start = -1
				}
			}
		}
	}
	return out
}

// mergeObject 先出现的键优先；两边都是对象时递归补缺（不覆盖已有值）。
func mergeObject(dst, src map[string]any) {
	for k, v := range src {
		cur, exists := dst[k]
		if !exists {
			dst[k] = v
			continue
		}
		dm, dok := cur.(map[string]any)
		sm, sok := v.(map[string]any)
		if dok && sok {
			mergeObject(dm, sm)
		}
	}
}

/* ---------- ② / ③ 复用 llm 的修复能力 ---------- */

func repaired(t string) (map[string]any, bool) {
	var probe any
	jerr := json.Unmarshal([]byte(t), &probe)
	if jerr == nil {
		return nil, false // 严格已成功（理论上走不到这里）
	}
	fixed, ok, _ := llm.RepairJSON(t, jerr)
	if !ok {
		return nil, false
	}
	var m map[string]any
	if json.Unmarshal([]byte(fixed), &m) != nil || len(m) == 0 {
		return nil, false
	}
	return m, true
}

func lenient(t string) (map[string]any, bool) {
	b, err := llm.LenientJSON(t)
	if err != nil {
		return nil, false
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil || len(m) == 0 {
		return nil, false
	}
	return m, true
}

// truncatedStructure 判断「从第一个 { 开始的那个根对象」在 EOF 时是否还留在容器或字符串内部。
// 只回答结构是否被截断，不评价内容；根对象一旦闭合就返回 false（尾部散文里的引号/括号不算），
// 避免把「完整 JSON + 后面一段解释文字」误判成截断。
//
// 与 llm.LenientJSON 的解析范围一致：从第一个 '{' 起算、根对象闭合即停。
func truncatedStructure(t string) bool {
	i := strings.IndexByte(t, '{')
	if i < 0 {
		return false
	}
	depth := 0
	inStr, esc := false, false
	for k := i; k < len(t); k++ {
		c := t[k]
		if inStr {
			switch {
			case esc:
				esc = false
			case c == '\\':
				esc = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{', '[':
			depth++
		case '}', ']':
			if depth > 0 {
				depth--
			}
			if depth == 0 {
				return false // 根容器已闭合：结构完整
			}
		}
	}
	return depth > 0 || inStr
}

/* ---------- ④ 字段级宽提取 ---------- */

// extractFields 在原文里按顶层键抓值（对象/数组按括号平衡抓，标量按终止符抓）。
// 只用于 required 字段；抓到的值仍要能被 json 解码，否则丢弃。
func extractFields(text string, required []string) (map[string]any, []string) {
	m := map[string]any{}
	got := []string{}
	for _, key := range required {
		if v, ok := findValue(text, key); ok {
			m[key] = v
			got = append(got, key)
		}
	}
	return m, got
}

// findValue 在文本中查找 **根对象第一层（depth 1）** 的 "key" 值。
//
// r63c（审查 P2-11）：旧实现按 strings.Index 全文搜同名键，会抓到任意深度的
// 「模型复述 schema/示例」里的嵌套同名键，把示例值当成必需字段。现在只接受
// 顶层键；嵌套同名键、字符串里的同名字样都不算。
func findValue(text, key string) (any, bool) {
	needle := `"` + key + `"`
	depth := 0
	inStr, esc := false, false
	for i := 0; i < len(text); i++ {
		c := text[i]
		if inStr {
			if esc {
				esc = false
				continue
			}
			if c == '\\' {
				esc = true
				continue
			}
			if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '{', '[':
			depth++
		case '}', ']':
			if depth > 0 {
				depth--
			}
		case '"':
			// depth<=1：根对象第一层；depth=0 兼容「根 '{' 缺失、只剩 key:value」的
			// 字段级兜底（旧测试 TestParseFieldExtraction 的真实形态）。嵌套 depth>=2 不算顶层。
			if depth <= 1 && strings.HasPrefix(text[i:], needle) {
				j := i + len(needle)
				// 允许键后空白 + 冒号
				for j < len(text) && (text[j] == ' ' || text[j] == '\n' || text[j] == '\r' || text[j] == '\t') {
					j++
				}
				if j < len(text) && text[j] == ':' {
					j++
					for j < len(text) && (text[j] == ' ' || text[j] == '\n' || text[j] == '\r' || text[j] == '\t') {
						j++
					}
					if j < len(text) {
						if v, ok := decodeValueAt(text, j); ok {
							return v, true
						}
					}
				}
			}
			inStr = true // 进入字符串，跳过键/值内容
		}
	}
	return nil, false
}

func decodeValueAt(s string, i int) (any, bool) {
	switch s[i] {
	case '{', '[':
		end, ok := balancedEnd(s, i)
		frag := s[i:]
		if ok {
			frag = s[i:end]
		}
		var v any
		if json.Unmarshal([]byte(frag), &v) == nil {
			return v, true
		}
		// 片段本身也畸形 → 用宽容解析把它装回合法结构
		if b, err := llm.LenientJSON("{\"x\":" + frag + "}"); err == nil {
			var box map[string]any
			if json.Unmarshal(b, &box) == nil {
				if v, exists := box["x"]; exists {
					return v, true
				}
			}
		}
		return nil, false
	case '"':
		// 字符串：抓到下一个未转义引号；没闭合就截到行尾/上限（仍算拿到值）
		esc := false
		for k := i + 1; k < len(s); k++ {
			if esc {
				esc = false
				continue
			}
			switch s[k] {
			case '\\':
				esc = true
			case '"':
				var v string
				if json.Unmarshal([]byte(s[i:k+1]), &v) == nil {
					return v, true
				}
				return s[i+1 : k], true
			case '\n':
				return s[i+1 : k], true // 未闭合字符串：取到行尾
			}
		}
		return s[i+1:], true
	default:
		// 标量：读到 , } ] 或空白
		k := i
		for k < len(s) && !strings.ContainsRune(",}]\n\r\t ", rune(s[k])) {
			k++
		}
		if k == i {
			return nil, false
		}
		var v any
		if json.Unmarshal([]byte(strings.TrimSpace(s[i:k])), &v) == nil {
			return v, true
		}
		return nil, false
	}
}

// balancedEnd 返回从 i 开始的对象/数组的结束位置（含），字符串感知。
func balancedEnd(s string, i int) (int, bool) {
	open := s[i]
	closeC := byte('}')
	if open == '[' {
		closeC = ']'
	}
	depth := 0
	inStr, esc := false, false
	for k := i; k < len(s); k++ {
		c := s[k]
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case open:
			depth++
		case closeC:
			depth--
			if depth == 0 {
				return k + 1, true
			}
		}
	}
	return len(s), false
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
