// Package cfgval — config_items 类型化读取（唯一读取原语）。
//
// 口径：业务代码不直接 unmarshal value_json；统一走这里，缺键回退 configcatalog 的默认值。
// 每次读都查库（SQLite 本地单行查询，成本可忽略），因此后台改完 config_items 后，
// 同进程下一次请求立即读到新值——无需重启、无需缓存失效。
package cfgval

import (
	"database/sql"
	"encoding/json"

	"pivotpath/server/internal/configcatalog"
)

// Raw 读原始值（缺失/坏 JSON → false）。
func Raw(db *sql.DB, key string) (any, bool) {
	v, _, ok := RawWithUpdated(db, key)
	return v, ok
}

// RawWithUpdated 读原始值 + 该行 updated_at（跨键比较“谁最后被改”用，例如
// pricing.<sku> 旧别名与 pricing.<sku>.amount 的双写兼容）。
func RawWithUpdated(db *sql.DB, key string) (any, string, bool) {
	if db == nil {
		return nil, "", false
	}
	var raw, updated string
	if err := db.QueryRow(`SELECT value_json, COALESCE(updated_at,'') FROM config_items WHERE key=?`, key).Scan(&raw, &updated); err != nil {
		return nil, "", false
	}
	var v any
	if json.Unmarshal([]byte(raw), &v) != nil {
		return nil, "", false
	}
	return v, updated, true
}

// Int 数值键：DB → def。缺键/类型不符 → def。
func Int(db *sql.DB, key string, def int) int {
	v, ok := Raw(db, key)
	if !ok {
		return def
	}
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	}
	return def
}

// IntCat 数值键：DB → configcatalog 默认值 → fallback。
func IntCat(db *sql.DB, key string, fallback int) int {
	return Int(db, key, configcatalog.IntDefault(key, fallback))
}

// Float 数值键：DB → def。整数值也接受（JSON 解码后统一 float64）。
func Float(db *sql.DB, key string, def float64) float64 {
	v, ok := Raw(db, key)
	if !ok {
		return def
	}
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	}
	return def
}

// Bool 布尔键：DB → def。
func Bool(db *sql.DB, key string, def bool) bool {
	v, ok := Raw(db, key)
	if !ok {
		return def
	}
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

// BoolCat 布尔键：DB → configcatalog 默认值 → fallback。
func BoolCat(db *sql.DB, key string, fallback bool) bool {
	return Bool(db, key, configcatalog.BoolDefault(key, fallback))
}

// String 字符串键：DB → def。
func String(db *sql.DB, key string, def string) string {
	v, ok := Raw(db, key)
	if !ok {
		return def
	}
	if s, ok := v.(string); ok {
		return s
	}
	return def
}

// StringCat 字符串键：DB → configcatalog 默认值 → fallback。
func StringCat(db *sql.DB, key string, fallback string) string {
	return String(db, key, configcatalog.StringDefault(key, fallback))
}
