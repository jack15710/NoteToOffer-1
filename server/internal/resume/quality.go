package resume

import (
	"strings"
	"unicode"
)

// TextQualityIssue 检测“PDF 文本层乱序/多栏/扫描件”导致的不可用文本。
// 产品纪律：不做 OCR；读不出标准顺序 → 前端提示换文件/粘贴文本。
func cjkOnly(s string) bool {
	n := 0
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			n++
		case unicode.IsSpace(r):
		default:
			return false
		}
	}
	return n > 0 && n <= 8 && len([]rune(s)) <= 10
}

func TextQualityIssue(text string) string {
	lines := []string{}
	for _, ln := range strings.Split(text, "\n") {
		if strings.TrimSpace(ln) != "" {
			lines = append(lines, strings.TrimSpace(ln))
		}
	}
	if len(lines) < 6 {
		return "有效文本行太少"
	}
	short, punctEnd, spaced, letterLines, content := 0, 0, 0, 0, 0
	for _, ln := range lines {
		n := len([]rune(ln))
		if !strings.HasPrefix(ln, "- ") && !strings.HasPrefix(ln, "# ") {
			content++
			if n < 12 {
				t := strings.TrimSpace(ln)
				if !isSectionLine(t) && !cjkOnly(t) {
					short++
				}
			}
		}
		if strings.HasSuffix(ln, "、") || strings.HasSuffix(ln, "，") || strings.HasSuffix(ln, "和") ||
			strings.HasSuffix(ln, "的") || strings.HasSuffix(ln, ",") {
			punctEnd++
		}
		if strings.HasPrefix(ln, " ") || strings.Contains(ln, "  ") {
			spaced++
		}
		hasLetter := false
		for _, r := range ln {
			if unicode.IsLetter(r) {
				hasLetter = true
				break
			}
		}
		if hasLetter {
			letterLines++
		}
	}
	ratio := func(n int) float64 {
		if content == 0 {
			content = len(lines)
		}
		return float64(n) / float64(content)
	}
	if ratio(short) > 0.35 {
		return "多行文本过短（疑似多栏/乱序）"
	}
	if ratio(punctEnd) > 0.25 {
		return "句子在标点处被拆断（疑似乱序）"
	}
	if ratio(spaced) > 0.45 {
		return "行首/行内异常空格过多（疑似多栏）"
	}
	if ratio(letterLines) < 0.20 {
		return "有效文字占比过低（疑似扫描件或乱码）"
	}
	if strings.Contains(text, "、 、 、") {
		return "技能/列表被拆散（疑似乱序）"
	}
	return ""
}
