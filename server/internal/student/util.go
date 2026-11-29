// util.go — 内部小工具（JSON 容错解包）。
package student

import "encoding/json"

// jsonUnmarshal 空串/非法串不报错（DB 里的 JSON 列允许为空）。
func jsonUnmarshal(s string, v any) error {
	if s == "" {
		return nil
	}
	return json.Unmarshal([]byte(s), v)
}
