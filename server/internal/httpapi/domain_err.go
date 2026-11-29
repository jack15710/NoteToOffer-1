// 域错误适配：deepdig / growth 的业务错误码 → HTTP 信封。
package httpapi

import (
	"net/http"

	"pivotpath/server/internal/deepdig"
	"pivotpath/server/internal/growth"
)

func deepdigAsErr(err error) (string, string, bool) { return deepdig.AsErr(err) }
func growthAsErr(err error) (string, string, bool)  { return growth.AsErr(err) }

// writeDomainErr 域错误统一出口（状态码映射 + httpapi 错误码枚举对齐）
func writeDomainErr(w http.ResponseWriter, code, msg string) {
	status := map[string]int{
		"BAD_REQUEST":         400,
		"NOT_FOUND":           404,
		"QUOTA_EXCEEDED":      429,
		"PAYWALL_REQUIRED":    402, // r26：面试权益用尽（免费/无额度）——升级/购买面试包入口
		"ENTITLEMENT_MISSING": 403,
		"QUESTION_NOT_FOUND":  404,
		"INTERNAL":            500,
		"RATE_LIMITED":        429, // v4.2 D13：投递预演防刷（3s 提交间隔）
	}[code]
	if status == 0 {
		status = 400
	}
	// 域码 → 信封码对齐（客户端只见信封码）
	switch code {
	case "QUOTA_EXCEEDED":
		WriteErr(w, status, CodeQuotaExceeded, msg)
	case "ENTITLEMENT_MISSING":
		WriteErr(w, status, CodeEntMissing, msg)
	case "QUESTION_NOT_FOUND":
		WriteErr(w, status, CodeQuestionMissing, msg)
	case "NOT_FOUND":
		WriteErr(w, status, CodeNotFound, msg)
	default:
		WriteErr(w, status, code, msg)
	}
}
