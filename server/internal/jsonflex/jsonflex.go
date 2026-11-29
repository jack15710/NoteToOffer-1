// Package jsonflex 容错 JSON 解析：模型输出形状漂移时（同一字段时而字符串、
// 时而对象/分组数组）不让整单 JSON 解析失败——按语义拍平成字符串数组。
//
// 背景（v9.14 真实走查发现）：S12 prompt 的 counter_asks 写「[12问按轮次分组]」，
// 真实模型会输出 [{"round":"一面","questions":[...]}]，而 Go 侧是 []string，
// 导致整份 fire2 解析失败、深挖失败。此处兜住形状漂移，日志/结构化细节仍保留在
// 调用侧（不改变模型原始输出落盘）。
package jsonflex

import (
	"encoding/json"
	"strings"
)

// strings 是 Strings 的底层切片（便于泛型式拍平）。
type anySlice = []any

// Strings 允许三种形态：["a","b"] / "a" / [{"questions":["a"]}, {"question":"b"}]
// / {"items":[...]}。拍平顺序 = 原顺序；空串丢弃。
type Strings []string

// UnmarshalJSON 实现 json.Unmarshaler。
func (s *Strings) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	out := []string{}
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case nil:
			return
		case string:
			if strings.TrimSpace(t) != "" {
				out = append(out, t)
			}
		case anySlice:
			for _, e := range t {
				walk(e)
			}
		case map[string]any:
			// 优先取单值字段（一个对象=一条），没有则展开分组字段
			for _, k := range []string{"question", "text", "ask", "title", "content", "value"} {
				if sv, ok := t[k].(string); ok && strings.TrimSpace(sv) != "" {
					out = append(out, sv)
					return
				}
			}
			for _, k := range []string{"questions", "items", "asks", "list", "values"} {
				if inner, ok := t[k]; ok {
					walk(inner)
				}
			}
		}
	}
	walk(v)
	*s = out
	return nil
}

// Slice 便于把 Strings 传给 []string 形参/序列化。
func (s Strings) Slice() []string { return []string(s) }
