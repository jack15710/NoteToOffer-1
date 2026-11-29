// params.go — 配置中心参数读取口（学生域/成长域共用；唯一真源 = config_parameters 已发布值）。
package httpapi

import "encoding/json"

// ParamLookup 读取配置参数（DB 已发布值 → 不存在则返回 false，调用方用内置默认值）。
// 读不到/坏值都不报错：配置中心不可用不能拖垮学生动线。
func (s *Server) ParamLookup(key string) (any, bool) {
	var raw string
	if err := s.Store.DB.QueryRow(`SELECT value_json FROM config_parameters WHERE key=?`, key).Scan(&raw); err != nil || raw == "" {
		return nil, false
	}
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return nil, false
	}
	return v, true
}

// ParamFloat 数值参数（缺省 def）。
func (s *Server) ParamFloat(key string, def float64) float64 {
	v, ok := s.ParamLookup(key)
	if !ok {
		return def
	}
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case json.Number:
		f, err := x.Float64()
		if err == nil {
			return f
		}
	}
	return def
}

// ParamInt 整数参数。
func (s *Server) ParamInt(key string, def int) int {
	return int(s.ParamFloat(key, float64(def)))
}
