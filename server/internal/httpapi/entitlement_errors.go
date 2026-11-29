// entitlement_errors.go — 配额/层级错误的 HTTP 出口（r11）。
//
// 口径：业务码必须明确（PAYWALL_REQUIRED 402 / QUOTA_EXCEEDED 429 / FEATURE_DISABLED 409），
// 不再用 generated:false 之类静默结果让客户端猜（教练额度事故的根因）。
package httpapi

import (
	"net/http"

	"pivotpath/server/internal/entitlements"
)

// writeEntitlementErr 把 entitlements.Error 写成统一错误信封；非配额错误回 500。
func writeEntitlementErr(w http.ResponseWriter, err error) {
	if ee, ok := entitlements.AsError(err); ok {
		WriteErr(w, ee.HTTPStatus(), ee.Code, ee.Message)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "权益校验失败："+err.Error())
}
