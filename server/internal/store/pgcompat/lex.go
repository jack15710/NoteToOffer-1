// lex.go — SQLite→PostgreSQL SQL 重写用的小型词法器。
//
// 只求"够用且安全"：识别字符串字面量（'...'）、双引号/反引号标识符、行注释（--）、
// 块注释（/* */）与 dollar-quoted 字符串（$$...$$），据此把 SQL 切成"代码区/保护区"，
// 所有替换只在代码区生效——字符串里的 ? 或 'now' 绝不能被误改。
package pgcompat

import (
	"strings"
)

// mask 标记 SQL 中处于字符串/注释/引用标识符内的字节（true=保护区）。
type mask []bool

func (m mask) protected(i int) bool { return i >= 0 && i < len(m) && m[i] }

// buildMask 扫描 SQL 生成保护区掩码。
func buildMask(sql string) mask {
	m := make(mask, len(sql))
	n := len(sql)
	i := 0
	for i < n {
		c := sql[i]
		switch {
		case c == '\'':
			start := i
			i++
			for i < n {
				if sql[i] == '\'' {
					if i+1 < n && sql[i+1] == '\'' { // '' 转义
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			markProtected(m, start, i)
		case c == '"':
			start := i
			i++
			for i < n {
				if sql[i] == '"' {
					if i+1 < n && sql[i+1] == '"' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			markProtected(m, start, i)
		case c == '`':
			start := i
			i++
			for i < n {
				if sql[i] == '`' {
					i++
					break
				}
				i++
			}
			markProtected(m, start, i)
		case c == '-' && i+1 < n && sql[i+1] == '-':
			start := i
			i += 2
			for i < n && sql[i] != '\n' {
				i++
			}
			markProtected(m, start, i)
		case c == '/' && i+1 < n && sql[i+1] == '*':
			start := i
			i += 2
			depth := 1
			for i < n && depth > 0 {
				if sql[i] == '/' && i+1 < n && sql[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if sql[i] == '*' && i+1 < n && sql[i+1] == '/' {
					depth--
					i += 2
					continue
				}
				i++
			}
			markProtected(m, start, i)
		case c == '$':
			// $tag$...$tag$（$1 是占位符，不算）
			if end, ok := dollarQuoteEnd(sql, i); ok {
				markProtected(m, i, end)
				i = end
			} else {
				i++
			}
		default:
			i++
		}
	}
	return m
}

func markProtected(m mask, start, end int) {
	for k := start; k < end && k < len(m); k++ {
		m[k] = true
	}
}

// dollarQuoteEnd 若 sql[i:] 以 $tag$ 开头，返回配对结束位置（不含结束后的下标）。
func dollarQuoteEnd(sql string, i int) (int, bool) {
	if sql[i] != '$' {
		return i, false
	}
	j := i + 1
	for j < len(sql) && (isIdentChar(sql[j])) {
		j++
	}
	if j >= len(sql) || sql[j] != '$' {
		return i, false
	}
	tag := sql[i : j+1] // 含两端 $
	end := strings.Index(sql[j+1:], tag)
	if end < 0 {
		return len(sql), true
	}
	return j + 1 + end + len(tag), true
}

func isIdentChar(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// protectedToSpaces 把所有保护区替换成空格（保持长度/位置不变），供简单 DDL 解析使用。
func protectedToSpaces(sql string, m mask) string {
	b := []byte(sql)
	for i := range b {
		if m[i] {
			b[i] = ' '
		}
	}
	return string(b)
}

// stripSQLComments 只把注释（不是字符串）替换成空格，保留字面量原文。
func stripSQLComments(sql string) string {
	m := buildMask(sql)
	// 再用逐段扫描区分注释与字符串：注释起止重新识别，字符串保持原样。
	out := []byte(sql)
	i, n := 0, len(sql)
	for i < n {
		c := sql[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			q := c
			i++
			for i < n {
				if sql[i] == q {
					if i+1 < n && sql[i+1] == q {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
		case c == '-' && i+1 < n && sql[i+1] == '-':
			for i < n && sql[i] != '\n' {
				out[i] = ' '
				i++
			}
		case c == '/' && i+1 < n && sql[i+1] == '*':
			depth := 1
			out[i] = ' '
			i++
			out[i] = ' '
			i++
			for i < n && depth > 0 {
				if sql[i] == '/' && i+1 < n && sql[i+1] == '*' {
					depth++
					out[i], out[i+1] = ' ', ' '
					i += 2
					continue
				}
				if sql[i] == '*' && i+1 < n && sql[i+1] == '/' {
					depth--
					out[i], out[i+1] = ' ', ' '
					i += 2
					continue
				}
				out[i] = ' '
				i++
			}
		case c == '$':
			if end, ok := dollarQuoteEnd(sql, i); ok {
				i = end
			} else {
				i++
			}
		default:
			i++
		}
	}
	_ = m
	return string(out)
}

// codeSpans 返回代码区（非保护区）的连续区间 [start,end)。
func codeSpans(sql string, m mask) [][2]int {
	var spans [][2]int
	start := -1
	for i := 0; i < len(sql); i++ {
		if m.protected(i) {
			if start >= 0 {
				spans = append(spans, [2]int{start, i})
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		spans = append(spans, [2]int{start, len(sql)})
	}
	return spans
}

// skipSpaceAndComments 从 pos 起跳过空白与注释，返回下一个代码字节下标。
func skipSpaceAndComments(sql string, m mask, pos int) int {
	for pos < len(sql) {
		if m.protected(pos) {
			// 只跳过注释保护区；字符串/引用标识符的保护区不该被"跳过"——但作为语句开头
			// 只可能是注释，所以直接跳到该保护区末尾。
			j := pos
			for j < len(sql) && m[j] {
				j++
			}
			pos = j
			continue
		}
		if sql[pos] == ' ' || sql[pos] == '\t' || sql[pos] == '\n' || sql[pos] == '\r' {
			pos++
			continue
		}
		return pos
	}
	return pos
}

// firstWord 返回 SQL 的首个代码标识符（小写）及其起止位置。
func firstWord(sql string) (word string, start, end int, ok bool) {
	m := buildMask(sql)
	i := 0
	for i < len(sql) {
		// 跳过空白
		for i < len(sql) && (sql[i] == ' ' || sql[i] == '\t' || sql[i] == '\n' || sql[i] == '\r') {
			i++
		}
		if i >= len(sql) {
			return "", 0, 0, false
		}
		// 跳过注释
		if i+1 < len(sql) && ((sql[i] == '-' && sql[i+1] == '-') || (sql[i] == '/' && sql[i+1] == '*')) {
			j := i
			for j < len(sql) && m[j] {
				j++
			}
			if j == i {
				return "", 0, 0, false
			}
			i = j
			continue
		}
		break
	}
	if i >= len(sql) || !isIdentStart(sql[i]) {
		return "", 0, 0, false
	}
	j := i
	for j < len(sql) && isIdentChar(sql[j]) {
		j++
	}
	return strings.ToLower(sql[i:j]), i, j, true
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// replaceWordsFold 在代码区做大小写不敏感、词边界敏感的整词替换。
func replaceWordsFold(sql string, pairs map[string]string) string {
	m := buildMask(sql)
	var b strings.Builder
	i, n := 0, len(sql)
	for i < n {
		if m.protected(i) || !isIdentStart(sql[i]) {
			b.WriteByte(sql[i])
			i++
			continue
		}
		j := i
		for j < n && isIdentChar(sql[j]) {
			j++
		}
		w := strings.ToLower(sql[i:j])
		if repl, ok := pairs[w]; ok {
			b.WriteString(repl)
		} else {
			b.WriteString(sql[i:j])
		}
		i = j
	}
	return b.String()
}

// replaceWordsFold 对整个 SQL 的每个代码词做一个替换。
func replaceWordFold(sql, word, repl string) string {
	return replaceWordsFold(sql, map[string]string{strings.ToLower(word): repl})
}

// replaceSeqFold 在代码区把一段连续单词序列（允许任意空白）替换为 repl。
// 用于 `INTEGER PRIMARY KEY AUTOINCREMENT` 这类多词模式。返回替换次数。
func replaceSeqFold(sql string, words []string, repl string) (string, int) {
	m := buildMask(sql)
	var b strings.Builder
	i, n := 0, len(sql)
	count := 0
	for i < n {
		if !m.protected(i) && isIdentStart(sql[i]) {
			if after, ok := matchWordSeq(sql, m, i, words); ok {
				b.WriteString(repl)
				i = after
				count++
				continue
			}
		}
		b.WriteByte(sql[i])
		i++
	}
	return b.String(), count
}

// matchWordSeq 从 pos 起匹配 words（大小写不敏感，词间允许空白，不要求边界后的词边界）。
func matchWordSeq(sql string, m mask, pos int, words []string) (int, bool) {
	i := pos
	for idx, w := range words {
		if idx > 0 {
			for i < len(sql) && (sql[i] == ' ' || sql[i] == '\t' || sql[i] == '\n' || sql[i] == '\r') {
				i++
			}
		}
		if i+len(w) > len(sql) || strings.ToLower(sql[i:i+len(w)]) != w {
			return pos, false
		}
		// 词边界
		if i > 0 && isIdentChar(sql[i-1]) {
			return pos, false
		}
		end := i + len(w)
		if end < len(sql) && isIdentChar(sql[end]) {
			return pos, false
		}
		i = end
	}
	return i, true
}

// splitTopLevel 按代码区顶层逗号切分表达式（跳过括号内与保护区）。
func splitTopLevel(s string) []string {
	m := buildMask(s)
	var parts []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		if m.protected(i) {
			continue
		}
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}

// findCall 在 SQL 中查找函数调用；handler 决定替换文本（返回空表示保持原样）。
// 递归处理实参内的嵌套调用。返回重写后的 SQL。
func rewriteFuncCalls(sql string, handlers map[string]func(args []string) (string, bool)) (string, error) {
	m := buildMask(sql)
	var b strings.Builder
	i, n := 0, len(sql)
	for i < n {
		if m.protected(i) || !isIdentStart(sql[i]) {
			b.WriteByte(sql[i])
			i++
			continue
		}
		j := i
		for j < n && isIdentChar(sql[j]) {
			j++
		}
		name := strings.ToLower(sql[i:j])
		handler, ok := handlers[name]
		if !ok {
			b.WriteString(sql[i:j])
			i = j
			continue
		}
		// 找左括号（允许空白）
		k := j
		for k < n && (sql[k] == ' ' || sql[k] == '\t' || sql[k] == '\n' || sql[k] == '\r') {
			k++
		}
		if k >= n || sql[k] != '(' {
			b.WriteString(sql[i:j])
			i = j
			continue
		}
		close, ok := matchParen(sql, m, k)
		if !ok {
			b.WriteString(sql[i:j])
			i = j
			continue
		}
		rawArgs := sql[k+1 : close]
		args := splitTopLevel(rawArgs)
		for idx := range args {
			fixed, err := rewriteFuncCalls(args[idx], handlers)
			if err != nil {
				return "", err
			}
			args[idx] = fixed
		}
		if repl, changed := handler(args); changed {
			b.WriteString(repl)
		} else {
			b.WriteString(sql[i:j])
			b.WriteString(sql[j:k])
			b.WriteByte('(')
			b.WriteString(strings.Join(args, ","))
			b.WriteByte(')')
		}
		i = close + 1
	}
	return b.String(), nil
}

// matchParen 从 open（指向 '('）找配对的 ')' 下标。
func matchParen(sql string, m mask, open int) (int, bool) {
	depth := 0
	for i := open; i < len(sql); i++ {
		if m.protected(i) {
			continue
		}
		switch sql[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return 0, false
}
