package resume

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var cp1252Rev = map[rune]byte{
	'€': 0x80, '‚': 0x82, 'ƒ': 0x83, '„': 0x84, '…': 0x85, '†': 0x86, '‡': 0x87,
	'ˆ': 0x88, '‰': 0x89, 'Š': 0x8A, '‹': 0x8B, 'Œ': 0x8C, 'Ž': 0x8E,
	'‘': 0x91, '’': 0x92, '“': 0x93, '”': 0x94, '•': 0x95, '–': 0x96, '—': 0x97,
	'˜': 0x98, '™': 0x99, 'š': 0x9A, '›': 0x9B, 'œ': 0x9C, 'ž': 0x9E, 'Ÿ': 0x9F,
}

var mojibakeHints = []string{"Ã", "Â", "â€", "ï»¿", "å¤", "æ"}

func hasMojibake(s string) bool {
	for _, h := range mojibakeHints {
		if strings.Contains(s, h) {
			return true
		}
	}
	return false
}

// repairMojibake 尝试把「UTF-8 被当成 Latin-1/Windows-1252 解码」的文本还原。
func repairMojibake(s string) (string, bool) {
	if !hasMojibake(s) {
		return s, false
	}
	var buf []byte
	ok := true
	for _, r := range s {
		switch {
		case r <= 0xFF:
			buf = append(buf, byte(r))
		case cp1252Rev[r] != 0:
			buf = append(buf, cp1252Rev[r])
		default:
			ok = false
		}
		if !ok {
			break
		}
	}
	if ok && utf8.Valid(buf) {
		cand := string(buf)
		if mojibakeScore(cand) < mojibakeScore(s) {
			return cand, true
		}
	}
	// 已知顽固序列的兜底替换
	repl := strings.NewReplacer(
		"â€™", "'", "â€˜", "'", "â€œ", "\"", "â€\u009d", "\"", "â€“", "-", "â€”", "—",
		"Ã©", "é", "Ã¨", "è", "Ã¡", "á", "Ã³", "ó", "Ã¼", "ü", "Ã±", "ñ", "Ã§", "ç",
		"Ã¢â‚¬â„¢", "'", "Ã¢â‚¬Å“", "\"", "Ã¢â‚¬", "\"", "ï»¿", "", "Â ", " ", "Â", "",
	)
	out := repl.Replace(s)
	if out != s && mojibakeScore(out) < mojibakeScore(s) {
		return out, true
	}
	return s, false
}

func mojibakeScore(s string) int {
	score := 0
	for _, h := range mojibakeHints {
		score += strings.Count(s, h) * 10
	}
	score += strings.Count(s, "\uFFFD") * 20
	return score
}

var (
	reHTMLTag           = regexp.MustCompile(`(?i)</?(?:br|p|div|span|li|ul|ol|strong|b|em|i|h[1-6])\s*/?>`)
	rePageMarker        = regexp.MustCompile(`(?im)^\s*(?:page\s+\d+\s*(?:of\s+\d+)?|---\s*page\s+\d+\s*---|\d+\s*/\s*\d+)\s*$`)
	reMultiSpace        = regexp.MustCompile(`[ \t]{2,}`)
	reSpacePunct        = regexp.MustCompile(`\s+([,.;:!?，。；：！？])`)
	reHyphenBreakLetter = regexp.MustCompile(`([A-Za-z])-\n([a-z])`)
	reHyphenBreakDigit  = regexp.MustCompile(`([0-9])-\n([a-z])`)
)

// Preprocess B1 前置：去空行、修乱码、修明显错误；返回文本与处理记录。
func Preprocess(raw string) (string, []string) {
	notes := []string{}
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	// 0) BOM/零宽/软连字符
	for _, r := range []string{"\uFEFF", "\u200B", "\u200C", "\u200D", "\u00AD", "\u2060"} {
		s = strings.ReplaceAll(s, r, "")
	}

	// 0.5) 中文简历隐私/中式字段（r18）：照片、性别、出生年月、婚姻、政治面貌、籍贯、
	// 民族、身份证、身高体重等美国简历不应出现的字段整行移除；联系方式（手机/邮箱/现居）
	// 保留。只记 notes，不进正文；学历/经历一行不动。
	if stripped, removed := stripChinesePII(s); len(removed) > 0 {
		s = stripped
		notes = append(notes, "removed Chinese-resume sensitive fields (US resumes omit): "+strings.Join(removed, "/"))
	}
	// 中文简历的日期/数字单位归一留给 P2（例如 2023.09 → Sep 2023；5万 → 50,000；
	// 1.2亿 → 120,000,000/120M），这里只记录，不在清洗阶段改正文。
	if ContainsHan(s) {
		notes = append(notes, "中文简历：日期/单位归一留给 P2（2023.09→Sep 2023；5万→50,000；亿→100M），P2 数字来源校验兜底")
	}

	// 1) 编码/乱码
	if fixed, ok := repairMojibake(s); ok {
		s = fixed
		for _, r := range []string{"\uFEFF", "\u200B", "\u200C", "\u200D", "\u00AD", "\u2060"} {
			s = strings.ReplaceAll(s, r, "")
		}
		notes = append(notes, "repaired mojibake/encoding")
	}
	// 2) HTML 残留
	if reHTMLTag.MatchString(s) {
		s = reHTMLTag.ReplaceAllString(s, "\n")
		notes = append(notes, "removed HTML tags")
	}
	// 3) 常见实体 + 连字/引号归一
	repl := strings.NewReplacer(
		"&nbsp;", " ", "&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", "\"", "&#39;", "'",
		"ﬁ", "fi", "ﬂ", "fl", "ﬀ", "ff", "ﬃ", "ffi", "ﬄ", "ffl",
		"“", "\"", "”", "\"", "‘", "'", "’", "'",
		"–", "-", "—", "-",
	)
	before := s
	s = repl.Replace(s)
	if s != before {
		notes = append(notes, "normalized quotes/ligatures/entities")
	}
	// 4) 页眉页脚/页码/分页标记
	if rePageMarker.MatchString(s) {
		s = rePageMarker.ReplaceAllString(s, "")
		notes = append(notes, "removed page markers")
	}
	// 5) 断词连字符（foo-\nbar → foobar）
	if reHyphenBreakLetter.MatchString(s) || reHyphenBreakDigit.MatchString(s) {
		s = reHyphenBreakLetter.ReplaceAllString(s, "$1$2")
		s = reHyphenBreakDigit.ReplaceAllString(s, "$1-$2")
		notes = append(notes, "joined hyphenated line breaks")
	}
	// 6) 空白：去空行、折叠多空格、修正标点前空格
	lines := strings.Split(s, "\n")
	kept := make([]string, 0, len(lines))
	blank := 0
	for _, ln := range lines {
		ln = strings.TrimRight(ln, " \t")
		ln = reMultiSpace.ReplaceAllString(ln, " ")
		ln = reSpacePunct.ReplaceAllString(ln, "$1")
		if strings.TrimSpace(ln) == "" {
			blank++
			continue
		}
		kept = append(kept, ln)
	}
	if blank > 0 {
		notes = append(notes, "removed blank lines")
	}
	return strings.Join(kept, "\n"), notes
}

// stripChinesePII 移除中文简历里美国简历不应出现的隐私/中式字段整行。
// 返回新文本与被移除字段的中文标签（去重、按出现顺序），供 notes/证据使用。
func stripChinesePII(s string) (string, []string) {
	lines := strings.Split(s, "\n")
	kept := make([]string, 0, len(lines))
	removed := []string{}
	seen := map[string]bool{}
	record := func(label string) {
		if !seen[label] {
			seen[label] = true
			removed = append(removed, label)
		}
	}
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" {
			kept = append(kept, ln)
			continue
		}
		if matchChinesePIILine(t) != "" {
			record(matchChinesePIILine(t))
			continue
		}
		kept = append(kept, ln)
	}
	return strings.Join(kept, "\n"), removed
}

// zhPIILabels 中文简历隐私/中式字段标签（前缀匹配，必须有冒号或整行只有标签才移除）。
var zhPIILabels = []struct{ prefix, label string }{
	{"免冠照", "照片"}, {"证件照", "照片"}, {"照片", "照片"},
	{"性别", "性别"},
	{"出生年月", "出生年月"}, {"出生日期", "出生日期"}, {"生日", "出生日期"},
	{"年龄", "年龄"},
	{"婚姻状况", "婚姻状况"}, {"婚姻", "婚姻状况"},
	{"政治面貌", "政治面貌"},
	{"籍贯", "籍贯"}, {"民族", "民族"},
	{"身份证", "身份证"},
	{"身高", "身高体重"}, {"体重", "身高体重"},
	{"户口所在地", "户籍"}, {"户籍", "户籍"},
}

var rePhotoOnly = regexp.MustCompile(`^[\[\(（【]?\s*(?:照片|免冠照|证件照)\s*[\]\)）】]?$`)

func matchChinesePIILine(t string) string {
	if rePhotoOnly.MatchString(t) {
		return "照片"
	}
	for _, it := range zhPIILabels {
		if !strings.HasPrefix(t, it.prefix) {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(t, it.prefix))
		if rest == "" || strings.HasPrefix(rest, ":") || strings.HasPrefix(rest, "：") || strings.HasPrefix(rest, "/") {
			return it.label
		}
	}
	return ""
}
