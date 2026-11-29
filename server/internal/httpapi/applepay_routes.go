// applepay_routes.go — Apple 内购（StoreKit 2 验签 + App Store Server Notifications V2）。
//
// 边界：
//   - 客户端只上报 StoreKit 给的 JWS（signedTransactionInfo）；服务端验签后才发权益；
//   - webhook 只认 Apple 签名的 signedPayload，不认 admin token；
//   - 未配置 Apple 根证书时：生产拒绝；开发（APPLE_IAP_ALLOW_UNVERIFIED=1）只做自洽校验并标 verified=false。
package httpapi

import (
	"encoding/json"
	"io"
	"net/http"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/applepay"
)

func (s *Server) routesApplePay() {
	m := s.mux
	m.HandleFunc("GET /api/student/payments/apple/products", s.requireAuthOrDevice(s.handleAppleProducts))
	m.HandleFunc("POST /api/student/payments/apple/verify", s.requireAuthOrDevice(s.handleAppleVerify))
	m.HandleFunc("POST /api/payments/webhook/apple", s.handleAppleNotification)
}

func (s *Server) writeAppleErr(w http.ResponseWriter, err error) {
	if code, msg, ok := applepay.AsErr(err); ok {
		status := http.StatusBadRequest
		switch code {
		case applepay.CodeSignature:
			status = http.StatusUnauthorized
		case applepay.CodeNotConfigured:
			status = http.StatusNotImplemented
		case applepay.CodeUnknownSKU:
			status = http.StatusBadRequest
		}
		WriteErr(w, status, code, msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
}

func (s *Server) handleAppleProducts(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	WriteJSON(w, http.StatusOK, map[string]any{
		"bundle_id":  s.Apple.Cfg.BundleID,
		"products":   s.Apple.Products(),
		"trust_mode": s.Apple.TrustMode(),
		"note":       "product_id 与 App Store Connect 中一致；storekit 配置见 ios/PivotPath/Resources/StoreKit/PivotPath.storekit",
	})
}

func (s *Server) handleAppleVerify(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		SignedTransaction string `json:"signed_transaction"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SignedTransaction == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 signed_transaction（StoreKit 2 的 verification.jwsRepresentation）")
		return
	}
	tx, err := s.Apple.VerifyTransaction(req.SignedTransaction)
	if err != nil {
		s.writeAppleErr(w, err)
		return
	}
	o, err := s.Apple.ApplyTransaction(acc.ID, tx)
	if err != nil {
		s.writeAppleErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"order": o, "transaction": tx,
		"plan": s.Student.Plan(acc.ID),
		"note": "已验签并发放权益；verified=false 表示开发模式自洽校验（生产需配置 Apple 根证书）",
	})
}

func (s *Server) handleAppleNotification(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "读取 body 失败")
		return
	}
	var req struct {
		SignedPayload string `json:"signedPayload"`
	}
	if err := json.Unmarshal(body, &req); err != nil || req.SignedPayload == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 signedPayload")
		return
	}
	n, err := s.Apple.VerifyNotification(req.SignedPayload)
	if err != nil {
		s.writeAppleErr(w, err)
		return
	}
	res, err := s.Apple.ApplyNotification(n)
	if err != nil {
		s.writeAppleErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, res)
}
