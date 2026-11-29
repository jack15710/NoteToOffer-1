// iap_routes.go — r71 IAP（StoreKit 2）对外契约：/api/iap/verify · /notify · /products。
//
// 口径（用户拍板）：
//   - App 内不出现购买入口（邀请码解锁维持现状）；以后开放只需打开 iap_enabled + UI 开关；
//   - 客户端只上报 StoreKit 给的 JWS，服务端验签后才发权益；
//   - 同一 transaction_id 只发一次（iap_transactions 唯一键 + payment_orders 外部幂等键双保险）；
//   - notify = App Store Server Notifications V2 webhook，验签失败拒绝；
//   - 未配置 Apple 凭据/根证书时 /verify 返回 IAP_NOT_CONFIGURED，不影响现有功能。
package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"os"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/applepay"
	"pivotpath/server/internal/cfgval"
	"pivotpath/server/internal/configcatalog"
)

func (s *Server) routesIAP() {
	m := s.mux
	m.HandleFunc("POST /api/iap/verify", s.requireAuth(s.handleIAPVerify))
	m.HandleFunc("POST /api/iap/notify", s.handleIAPNotify)
	m.HandleFunc("GET /api/iap/products", s.requireAuth(s.handleIAPProducts))
}

// writeIAPErr Apple 校验错误 → HTTP（签名非法 401；未映射商品 400；未配置 501）。
func (s *Server) writeIAPErr(w http.ResponseWriter, err error) {
	if code, msg, ok := applepay.AsErr(err); ok {
		status := http.StatusBadRequest
		switch code {
		case applepay.CodeSignature:
			status = http.StatusUnauthorized
		case applepay.CodeNotConfigured:
			status = http.StatusNotImplemented
		}
		WriteErr(w, status, code, msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
}

// handleIAPVerify POST /api/iap/verify：客户端 purchase 成功后上报 JWS。
func (s *Server) handleIAPVerify(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if !s.Apple.Configured() {
		WriteErr(w, http.StatusNotImplemented, CodeIAPNotConfigured,
			"Apple IAP 未配置（需要 APPLE_ROOT_CERTS_PEM + APPLE_ISSUER_ID/APPLE_KEY_ID/APPLE_PRIVATE_KEY；开发可设 APPLE_IAP_ALLOW_UNVERIFIED=1）")
		return
	}
	var req struct {
		JWS       string `json:"jws"`
		ProductID string `json:"product_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.JWS == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 jws（StoreKit 2 的 verification.jwsRepresentation）")
		return
	}
	tx, err := s.Apple.Verify(req.JWS)
	if err != nil {
		s.writeIAPErr(w, err)
		return
	}
	if req.ProductID != "" && req.ProductID != tx.ProductID {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "product_id 与交易不一致")
		return
	}
	order, duplicate, err := s.Apple.ApplyTransactionOnce(acc.ID, tx)
	if err != nil {
		if code, msg, ok := applepay.AsErr(err); ok {
			WriteErr(w, http.StatusBadRequest, code, msg)
			return
		}
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "发放权益失败，请重试")
		return
	}
	out := map[string]any{
		"ok": true, "duplicate": duplicate,
		"transaction": tx, "product_id": tx.ProductID, "sku": tx.SKU,
	}
	if order != nil {
		out["order"] = order
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleIAPNotify POST /api/iap/notify：App Store Server Notifications V2。
func (s *Server) handleIAPNotify(w http.ResponseWriter, r *http.Request) {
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
		s.writeIAPErr(w, err)
		return
	}
	res, err := s.Apple.ApplyNotification(n)
	if err != nil {
		s.writeIAPErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

// handleIAPProducts GET /api/iap/products：当前可售商品与映射（供以后 UI 使用）。
// 当前 App 不展示购买入口；enabled=false 时 UI 不应出现任何购买/调试入口（后台开关打开后再显示）。
func (s *Server) handleIAPProducts(w http.ResponseWriter, r *http.Request, _ *account.Account) {
	// 后台开关兼容两种键名：iap.enabled（配置中心点号）与 iap_enabled（产品口径）。
	enabled := cfgval.Bool(s.Store.DB, "iap.enabled", false) ||
		cfgval.Bool(s.Store.DB, "iap_enabled", false) ||
		os.Getenv("IAP_ENABLED") == "1"
	items, _, _ := configcatalog.LoadCatalogSKUsWithSource(s.Store.DB)
	rev := map[string]string{} // sku → product_id
	for productID, sku := range s.Apple.Products() {
		rev[sku] = productID
	}
	products := []map[string]any{}
	seen := map[string]bool{}
	for _, it := range items {
		if !it.Active || it.StoreProductID == "" {
			continue
		}
		if _, ok := rev[it.ID]; !ok {
			continue
		}
		seen[it.ID] = true
		products = append(products, map[string]any{
			"product_id": it.StoreProductID, "sku": it.ID, "name": it.Name,
			"kind": it.Kind, "tier": it.Tier, "price": it.Price, "currency": it.Currency,
			"period_days": it.PeriodDays, "grants": it.Grants, "badge": it.Badge,
		})
	}
	// 映射里有、目录里没有的（例如后台停用/自定义 product id）也给出来，便于配置核对。
	for productID, sku := range s.Apple.Products() {
		if seen[sku] {
			continue
		}
		products = append(products, map[string]any{"product_id": productID, "sku": sku, "catalog_missing": true})
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"enabled": enabled, "iap_enabled": enabled, "configured": s.Apple.Configured(),
		"bundle_id": s.Apple.Cfg.BundleID, "trust_mode": s.Apple.TrustMode(),
		"products": products,
		"note":     "当前 App 不展示购买入口；iap.enabled=true（或 IAP_ENABLED=1）后由客户端决定是否展示。",
	})
}
