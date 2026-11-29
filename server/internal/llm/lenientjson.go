// lenientjson.go — v9.15.2：大模型超长输出的容错解析（结构不严格也能取到 key/value）。
//
// 背景（真实 PDF→S11 测试）：glm-5.3 输出 2 万字符级 JSON 时高频出现多余闭合符、
// 缺逗号、根对象提前闭合/末尾截断；严格 json.Unmarshal 与现有确定性修复都救不回来。
// 这里实现一个宽容解析器：只认 key/value 与字符串边界，括号/逗号错误尽量忽略，
// 解析成 map[string]any 后再 marshal 成合法 JSON 交给业务结构体（数值字符串由 score 层容错）。
package llm

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// LenientJSON 从文本中提取第一个 { 开始的宽容对象，返回合法 JSON 字节。
// 失败返回 error（调用方仍走原有修复/重生成链）。
func LenientJSON(text string) ([]byte, error) {
	i := strings.IndexByte(text, '{')
	if i < 0 {
		return nil, fmt.Errorf("lenient: 未找到 JSON 对象起点")
	}
	p := &lenientParser{s: text, i: i}
	v, err := p.value()
	if err != nil {
		return nil, err
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("lenient: 根节点不是对象")
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return nil, err
	}
	return b, nil
}

type lenientParser struct {
	s string
	i int
}

func (p *lenientParser) eof() bool { return p.i >= len(p.s) }
func (p *lenientParser) ch() byte {
	if p.eof() {
		return 0
	}
	return p.s[p.i]
}
func (p *lenientParser) skipWS() {
	for !p.eof() {
		switch p.ch() {
		case ' ', '\n', '\r', '\t':
			p.i++
		default:
			return
		}
	}
}

func (p *lenientParser) value() (any, error) {
	p.skipWS()
	if p.eof() {
		return nil, fmt.Errorf("lenient: EOF")
	}
	switch c := p.ch(); {
	case c == '{':
		return p.object()
	case c == '[':
		return p.array()
	case c == '"':
		return p.str()
	case c == 't' || c == 'f' || c == 'n':
		return p.literal()
	default:
		return p.number()
	}
}

func (p *lenientParser) object() (map[string]any, error) {
	out := map[string]any{}
	p.i++ // {
	for {
		p.skipWS()
		if p.eof() {
			return out, nil // 截断：已解析的键照常返回
		}
		if p.ch() == '}' {
			p.i++
			return out, nil
		}
		if p.ch() == ',' { // 多余逗号
			p.i++
			continue
		}
		if p.ch() != '"' { // 非法 token：跳到下一个 key 或结束
			if p.ch() == ']' {
				p.i++
				continue
			}
			p.i++
			continue
		}
		key, err := p.str()
		if err != nil {
			return out, nil
		}
		p.skipWS()
		if p.ch() == ':' {
			p.i++
		}
		v, err := p.value()
		if err != nil {
			return out, nil
		}
		out[key] = v
		p.skipWS()
		if p.ch() == ',' {
			p.i++
		} else if p.ch() == '}' {
			p.i++
			return out, nil
		}
	}
}

func (p *lenientParser) array() ([]any, error) {
	out := []any{}
	p.i++ // [
	for {
		p.skipWS()
		if p.eof() {
			return out, nil
		}
		if p.ch() == ']' {
			p.i++
			return out, nil
		}
		if p.ch() == ',' {
			p.i++
			continue
		}
		v, err := p.value()
		if err != nil {
			return out, nil
		}
		out = append(out, v)
		p.skipWS()
		if p.ch() == ',' {
			p.i++
		} else if p.ch() == ']' {
			p.i++
			return out, nil
		}
	}
}

func (p *lenientParser) str() (string, error) {
	p.i++ // "
	var b strings.Builder
	for !p.eof() {
		c := p.ch()
		p.i++
		if c == '"' {
			return b.String(), nil
		}
		if c == '\\' {
			if p.eof() {
				break
			}
			e := p.ch()
			p.i++
			switch e {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case 'u':
				if p.i+4 <= len(p.s) {
					if u, err := strconv.ParseUint(p.s[p.i:p.i+4], 16, 32); err == nil {
						b.WriteRune(rune(u))
						p.i += 4
						continue
					}
				}
			default:
				b.WriteByte(e)
			}
			continue
		}
		if c < utf8.RuneSelf {
			b.WriteByte(c)
		} else {
			// 多字节 UTF-8：原样拷贝（i 已越过首字节，回退 1 再按 rune 读取）
			p.i--
			r, size := utf8.DecodeRuneInString(p.s[p.i:])
			b.WriteRune(r)
			p.i += size
		}
	}
	return b.String(), nil // 未闭合字符串：截断到结尾
}

func (p *lenientParser) number() (any, error) {
	start := p.i
	for !p.eof() {
		c := p.ch()
		if (c >= '0' && c <= '9') || c == '-' || c == '+' || c == '.' || c == 'e' || c == 'E' {
			p.i++
			continue
		}
		break
	}
	if p.i == start {
		p.i++ // 未知字符，跳过
		return nil, nil
	}
	f, err := strconv.ParseFloat(p.s[start:p.i], 64)
	if err != nil {
		return nil, nil
	}
	return f, nil
}

func (p *lenientParser) literal() (any, error) {
	for _, lit := range []string{"true", "false", "null"} {
		if strings.HasPrefix(p.s[p.i:], lit) {
			p.i += len(lit)
			switch lit {
			case "true":
				return true, nil
			case "false":
				return false, nil
			default:
				return nil, nil
			}
		}
	}
	p.i++
	return nil, nil
}
