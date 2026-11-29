// payment_routes.go — 支付层 API（报价/下单/开发确认/订单/优惠券/退款/Webhook）。
// 纪律：金额一律分；下单必须带 idempotency_key；webhook 只认 provider 签名，不认 admin token。
package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/analytics"
	"pivotpath/server/internal/payment"
)

func (s *Server) routesPayment() {
	m := s.mux
	// 学生侧
	m.HandleFunc("GET /api/student/payments/quote", s.requireAuthOrDevice(s.handlePaymentQuote))
	m.HandleFunc("POST /api/student/payments/orders", s.requireAuthOrDevice(s.handlePaymentCreateOrder))
	m.HandleFunc("POST /api/student/subscription/cancel", s.requireAuthOrDevice(s.handleSubscriptionCancel))
	m.HandleFunc("GET /api/student/payments/orders", s.requireAuthOrDevice(s.handlePaymentMyOrders))
	// 管理侧
	m.HandleFunc("GET /api/admin/payments/orders", s.requireAdmin(s.handleAdminOrders))
	m.HandleFunc("POST /api/admin/payments/orders/{id}/refund", s.requireAdmin(s.handleAdminRefund))
	m.HandleFunc("GET /api/admin/payments/refunds", s.requireAdmin(s.handleAdminRefunds))
	m.HandleFunc("GET /api/admin/payments/coupons", s.requireAdmin(s.handleAdminCoupons))
	m.HandleFunc("POST /api/admin/payments/coupons", s.requireAdmin(s.handleAdminCouponCreate))
	m.HandleFunc("GET /api/admin/payments/summary", s.requireAdmin(s.handleAdminPaymentSummary))
	// 页面表单
	m.HandleFunc("POST /admin/os/payments/coupon", s.handleOSCouponCreate)
	m.HandleFunc("POST /admin/os/payments/{id}/refund", s.handleOSRefund)
	// provider 回调（无 admin 鉴权，靠签名）
	m.HandleFunc("POST /api/payments/webhook/{provider}", s.handlePaymentWebhook)
}

func (s *Server) writePaymentErr(w http.ResponseWriter, err error) {
	if code, msg, ok := payment.AsErr(err); ok {
		status := http.StatusBadRequest
		switch code {
		case payment.CodeNotFound:
			status = http.StatusNotFound
		case payment.CodeConflict:
			status = http.StatusConflict
		case payment.CodeNotConfigured:
			status = http.StatusNotImplemented
		case payment.CodeSignature:
			status = http.StatusUnauthorized
		case payment.CodeCouponExhausted, payment.CodeCouponUsed:
			status = http.StatusConflict
		}
		WriteErr(w, status, code, msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
}

// studentSKU 学生侧只允许学生 SKU（职场 SKU 走原有 /api/purchase/mock，不混用）。
func studentSKU(sku string) bool {
	return strings.HasPrefix(sku, "student_")
}

func (s *Server) handlePaymentQuote(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	sku := strings.TrimSpace(r.URL.Query().Get("sku"))
	if !studentSKU(sku) {
		WriteErr(w, http.StatusBadRequest, payment.CodeSKUUnknown, "学生侧只支持 student_* 商品")
		return
	}
	q, err := s.Payment.Quote(acc.ID, sku, r.URL.Query().Get("coupon"))
	if err != nil {
		s.writePaymentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"quote": q,
		"note": "金额单位为分；锁价用户（grandfathered）优先于优惠券"})
}

func (s *Server) handlePaymentCreateOrder(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		SKU            string `json:"sku"`
		CouponCode     string `json:"coupon_code"`
		IdempotencyKey string `json:"idempotency_key"`
		Provider       string `json:"provider"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	if !studentSKU(req.SKU) {
		WriteErr(w, http.StatusBadRequest, payment.CodeSKUUnknown, "学生侧只支持 student_* 商品")
		return
	}
	if strings.TrimSpace(req.IdempotencyKey) == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "idempotency_key 必填（防重复扣费）")
		return
	}
	// 学生价闸门：配置中心打开 student.verify.required_for_discount 时，未验证不能买学生价商品。
	if s.Student.ParamBool("student.verify.required_for_discount") {
		if st := s.Student.VerificationInfo(acc.ID); st.Level < 1 {
			WriteErr(w, http.StatusForbidden, "STUDENT_VERIFICATION_REQUIRED",
				"学生价需要先验证学生身份（学校邮箱）；Free 功能不受影响")
			return
		}
	}
	o, extra, err := s.Payment.CreateOrder(acc.ID, req.SKU, req.CouponCode, req.IdempotencyKey, req.Provider)
	if err != nil && o == nil {
		s.writePaymentErr(w, err)
		return
	}
	if err != nil {
		// 订单已建但 provider 未配置：返回订单 + 错误码，前端可换通道
		WriteJSON(w, http.StatusOK, map[string]any{"order": o, "extra": extra,
			"provider_error": err.Error(),
			"note":           "订单已创建；当前通道未配置，切换 mock 或配置真实密钥后用 webhook 完成"})
		return
	}
	// v9.15.3 §10.3：学生侧真实支付成功 → 服务端权威 purchase_succeeded（此前只有职场 mock 购买发事件，
	// 导致学生季卡/年卡/面试包付款不进入漏斗与收入对账）。
	if o != nil && o.Status == "paid" {
		_ = analytics.Record(s.Store.DB, acc.ID, "", "purchase_succeeded",
			map[string]any{"sku": o.SKU, "feature": "student_upgrade"}, time.Now())
	}
	WriteJSON(w, http.StatusOK, map[string]any{"order": o, "extra": extra})
}

func (s *Server) handleSubscriptionCancel(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req payment.CancelRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	res, err := s.Payment.Cancel(acc.ID, req)
	if err != nil {
		if code, msg, ok := payment.AsErr(err); ok {
			WriteErr(w, http.StatusBadRequest, code, msg)
			return
		}
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "退订失败")
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

func (s *Server) handlePaymentMyOrders(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	items, err := s.Payment.Orders(acc.ID, 50)
	if err != nil {
		s.writePaymentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"orders": items})
}

func (s *Server) handleAdminOrders(w http.ResponseWriter, r *http.Request) {
	items, err := s.Payment.Orders(r.URL.Query().Get("account"), 100)
	if err != nil {
		s.writePaymentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"orders": items})
}

func (s *Server) handleAdminRefund(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AmountCents int64  `json:"amount_cents"`
		Reason      string `json:"reason"`
		Actor       string `json:"actor"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	ref, err := s.Payment.Refund(r.PathValue("id"), orStr(req.Actor, "admin"), req.Reason, req.AmountCents)
	if err != nil {
		s.writePaymentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"refund": ref,
		"note": "全额退款撤权益；部分退款保留权益（由运营决定是否另行处理）"})
}

func (s *Server) handleAdminRefunds(w http.ResponseWriter, r *http.Request) {
	items, err := s.Payment.Refunds(r.URL.Query().Get("order"), 100)
	if err != nil {
		s.writePaymentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"refunds": items})
}

func (s *Server) handleAdminCoupons(w http.ResponseWriter, r *http.Request) {
	items, err := s.Payment.Coupons()
	if err != nil {
		s.writePaymentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"coupons": items})
}

func (s *Server) handleAdminCouponCreate(w http.ResponseWriter, r *http.Request) {
	var c payment.Coupon
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	out, err := s.Payment.CreateCoupon(c)
	if err != nil {
		s.writePaymentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminPaymentSummary(w http.ResponseWriter, r *http.Request) {
	ov, _ := s.osOverview()
	items, _ := s.Payment.Orders("", 20)
	refs, _ := s.Payment.Refunds("", 20)
	coupons, _ := s.Payment.Coupons()
	WriteJSON(w, http.StatusOK, map[string]any{
		"revenue_usd_mock": ov["revenue_usd_mock"], "paid_accounts": ov["paid_accounts"],
		"orders": items, "refunds": refs, "coupons": coupons,
	})
}

func (s *Server) handlePaymentWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "读取 body 失败")
		return
	}
	headers := map[string]string{}
	for k := range r.Header {
		headers[k] = r.Header.Get(k)
	}
	res, err := s.Payment.HandleWebhook(r.PathValue("provider"), headers, body)
	if err != nil {
		s.writePaymentErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

/* ---------- Admin 页面表单 ---------- */

func (s *Server) handleOSCouponCreate(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	c := payment.Coupon{
		Code:      strings.ToUpper(strings.TrimSpace(r.FormValue("code"))),
		Kind:      orStr(r.FormValue("kind"), "percent"),
		PlanScope: orStr(r.FormValue("scope"), "all"),
		Active:    true,
	}
	if v := r.FormValue("percent"); v != "" {
		c.Percent = intAtoi(v)
	}
	if v := r.FormValue("amount_cents"); v != "" {
		c.AmountCents = int64(intAtoi(v))
	}
	if v := r.FormValue("bonus_days"); v != "" {
		c.BonusDays = intAtoi(v)
	}
	if v := r.FormValue("max_redemptions"); v != "" {
		c.MaxRedemptions = intAtoi(v)
	}
	if _, err := s.Payment.CreateCoupon(c); err != nil {
		s.renderOSFlash(w, "payments", "创建优惠券失败："+err.Error())
		return
	}
	s.renderOSFlash(w, "payments", "优惠券已创建："+c.Code)
}

func (s *Server) handleOSRefund(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	amount := int64(0)
	if v := r.FormValue("amount_cents"); v != "" {
		amount = int64(intAtoi(v))
	}
	if _, err := s.Payment.Refund(r.PathValue("id"), "admin", r.FormValue("reason"), amount); err != nil {
		s.renderOSFlash(w, "payments", "退款失败："+err.Error())
		return
	}
	s.renderOSFlash(w, "payments", "退款已记录（全额退款会撤权益）")
}

// intAtoi 宽松整数解析（表单空值/脏值回落 0，不 panic）。
func intAtoi(s string) int {
	v := 0
	for _, r := range strings.TrimSpace(s) {
		if r < '0' || r > '9' {
			return v
		}
		v = v*10 + int(r-'0')
	}
	return v
}

var _ = os.Getenv
