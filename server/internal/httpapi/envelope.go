// Package httpapi 实现统一响应信封与业务错误类型。
// 信封规范（继承 alpha14，一字不改）：成功 {"ok":true,"data":...}；
// 失败 {"ok":false,"error_code":"...","message":"..."}。
package httpapi

import (
	"encoding/json"
	"net/http"
)

// Error 业务错误：携带 HTTP 状态码与稳定 error_code（客户端按码分支，不解析 message）。
type Error struct {
	HTTP int    // HTTP 状态码
	Code string // 稳定错误码（枚举见 errors.go）
	Msg  string // 人类可读说明（可随时改文案，客户端不得依赖）
}

func (e *Error) Error() string { return e.Code + ": " + e.Msg }

// NewErr 构造业务错误。
func NewErr(status int, code, msg string) *Error {
	return &Error{HTTP: status, Code: code, Msg: msg}
}

// WriteJSON 成功信封。
func WriteJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if data == nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "data": data})
}

// WriteErr 失败信封。
func WriteErr(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": code, "message": msg})
}

// WriteAPIErr 按 Error 类型输出；非业务错误一律 INTERNAL（细节只进服务端日志）。
func WriteAPIErr(w http.ResponseWriter, err error) {
	if ae, ok := err.(*Error); ok {
		WriteErr(w, ae.HTTP, ae.Code, ae.Msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, "INTERNAL", "服务开小差了，请稍后再试")
}
