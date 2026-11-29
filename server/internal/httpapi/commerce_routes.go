// 付费墙/购买路由组。
package httpapi

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"

	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/analytics"
	"pivotpath/server/internal/cfgval"
	"pivotpath/server/internal/commerce"
	"pivotpath/server/internal/config"
	"pivotpath/server/internal/configcatalog"
)

func (s *Server) routesCommerce() {
	m := s.mux
	m.HandleFunc("GET /api/paywall/config", s.handlePaywallConfig) // 公开（营销定价信息）
	m.HandleFunc("GET /api/paywall/entitlements", s.requireAuth(s.handleEntitlements))
	m.HandleFunc("POST /api/purchase/mock", s.requireAuth(s.handlePurchaseMock)) // mock 购买解锁（真实 IAP 接入前的唯一通道）
	m.HandleFunc("POST /api/subscriptions/autorenew", s.requireAuth(s.handleAutoRenew))
}

// paywallCfg 客户端付费墙视图（v10 定价；过滤内部 note 成本信息）
type paywallCfg struct {
	Table             []paywallItem     `json:"table"`
	V71SKUs           []commerce.V71SKU `json:"v71_skus"`           // v7.1 两档 SKU（价格来自 config_items pricing.*）
	FoundingRemaining int               `json:"founding_remaining"` // v3.11.0 FR-E：founding 剩余名额（稀缺感；0=已售罄恢复价）
	// v3.13.0 FR-D：支付通道状态投影（= flags.payment_mock）——客户端据此前置置灰主 CTA，
	// 点不下去而不是点了报错；mock=一切照旧。
	PaymentChannel string `json:"payment_channel"` // mock | off
	// r17：邀请制灰度投影（feature.payments）。false 时客户端不展示购买按钮/价格，改为邀请码兑换。
	PaymentsEnabled bool                  `json:"payments_enabled"`
	InviteMode      bool                  `json:"invite_mode"`
	GraySKU         configcatalog.GraySKU `json:"gray_sku"`
}

type paywallItem struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Price    string  `json:"price"`
	PriceNum float64 `json:"price_num"`
	Kind     string  `json:"kind"`
	Period   string  `json:"period,omitempty"`
	Tier     string  `json:"tier"`
	Includes string  `json:"includes"`
	Note     string  `json:"note,omitempty"`   // v3.5：营销 note 下发（iOS 付费墙展示锚点/折合价文案）
	Legacy   bool    `json:"legacy,omitempty"` // r11：旧 CN SKU（价格在 server.json，不读 config_items）
}

func (s *Server) handlePaywallConfig(w http.ResponseWriter, r *http.Request) {
	s.Cfg.MaybeReload()
	items := config.ParsePricingTable(s.Cfg.Server().Pricing)
	out := []paywallItem{}
	for _, it := range items {
		// v4.0 §5.7：付费墙 SKU 表只列 pro_quarterly（founding 进度条引用 anchor 条目）——
		// sprint_pack/campaign 停售下架，不下发清单（PurchaseMock 停售硬闸同源）。
		if it.ID == "sprint_pack" || it.ID == "campaign" {
			continue
		}
		item := paywallItem{
			ID: it.ID, Name: it.Name, Price: it.Price, PriceNum: it.PriceNum,
			Kind: it.Kind, Period: it.Period, Tier: it.Tier, Includes: it.Includes, Note: it.Note,
		}
		// r11：旧 CN SKU 明确标 legacy（价格在 server.json，配置中心改不动它）。
		if it.ID == "pro_quarterly" || strings.HasPrefix(it.ID, "anchor_") {
			item.Legacy = true
		}
		// r11/r20：面试包价格/场次改读统一目录 catalog.skus（缺失时回退旧 pricing/quota 键），
		// 与 /api/interview/pack、v71_skus 同源。
		if it.ID == "interview_pack" {
			amount := cfgval.Float(s.Store.DB, "pricing.interview_pack.amount", 9.99)
			currency := cfgval.String(s.Store.DB, "pricing.interview_pack.currency", "USD")
			size := s.Entitlements.PackSize()
			if sku, ok := configcatalog.LoadCatalogSKU(s.Store.DB, "interview_pack"); ok {
				amount, currency = sku.Price, sku.Currency
				if n := sku.Grants["interview_full"]; n > 0 {
					size = n
				} else if n := sku.Grants["interview"]; n > 0 { // 旧目录 full 别名
					size = n
				}
			}
			item.Price = commerce.FormatMoney(currency, amount)
			item.PriceNum = amount
			item.Includes = fmt.Sprintf("%d 场完整模拟面试（主面试官单席出题，含追问与终评）", size)
		}
		out = append(out, item)
	}
	channel := "off"
	if s.Cfg.Server().Flags.PaymentMock {
		channel = "mock"
	}
	payments := s.paymentsEnabled()
	WriteJSON(w, http.StatusOK, paywallCfg{Table: out, V71SKUs: s.Commerce.V71SKUs(),
		FoundingRemaining: s.Commerce.FoundingRemaining(), PaymentChannel: channel,
		PaymentsEnabled: payments, InviteMode: !payments,
		GraySKU: configcatalog.LoadGraySKU(s.Store.DB)})
}

func (s *Server) handleEntitlements(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.Commerce.View(acc.ID)
	if err != nil {
		writeCommerceErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

// handlePurchaseMock mock 购买解锁（flags.payment_mock=true 时开放；iOS 付费墙 POST /api/purchase/mock 全动线）
func (s *Server) handlePurchaseMock(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	// r17：邀请制灰度不收费——feature.payments=false 时所有购买（含 v7.1 SKU）403 硬闸。
	// 价格/SKU 配置与购买代码保留，后续开付费只改这一开关。
	if !s.paymentsEnabled() {
		WriteErr(w, http.StatusForbidden, CodePaymentsDisabled, "邀请制内测期间不开放购买；请使用邀请码兑换权益")
		return
	}
	if !s.Cfg.Server().Flags.PaymentMock {
		WriteErr(w, http.StatusConflict, CodePaymentDisabled, "当前支付通道未开放")
		return
	}
	var req struct {
		SKU string `json:"sku"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SKU == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 sku")
		return
	}
	// v7.1/r20 SKU（catalog.skus 中的订阅/单次包/邀请制）走统一目录与落账路径：
	// 归档项明确拒绝；邀请制不售卖（SKU_NOT_SELLABLE）；只写真实购买/权益/额度表，不写假埋点。
	if sku, isV71 := s.Commerce.V71SKUAny(req.SKU); isV71 {
		if !sku.Active {
			WriteErr(w, http.StatusBadRequest, CodeSKUUnknown, "购买项已停用: "+req.SKU)
			return
		}
		res, err := s.Commerce.PurchaseMockV71(acc.ID, req.SKU)
		if err != nil {
			log.Printf("[purchase:v71] account=%s sku=%s err=%v", acc.ID, req.SKU, err)
			writeCommerceErr(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, res)
		return
	}
	res, err := s.Commerce.PurchaseMock(acc.ID, req.SKU)
	if err != nil {
		// v9.15.3：购买失败必须留服务端证据（此前只回 500，UI 文案与日志都对不上）
		log.Printf("[purchase] account=%s sku=%s err=%v", acc.ID, req.SKU, err)
		writeCommerceErr(w, err)
		return
	}
	// v4.0 §5.7 解锁即重评：购买成功（pro 到账）→ 后台发起重评 job（幂等：已有单可重评时才起）。
	// tier 已在 PurchaseMock 内生效（先解锁可见性——购买永不白等）；重评完成度由 job 轮询。
	go func() {
		digID, derr := s.Dig.LatestDigIDAnyState(acc.ID)
		if derr != nil {
			return
		}
		var s30Done bool
		_ = s.Store.DB.QueryRow(`SELECT COALESCE(s30_json,'')!='' FROM deep_digs WHERE id=?`, digID).Scan(&s30Done)
		if !s30Done {
			return // 本单无圆桌存货（旧报告/未完成）——无可重评
		}
		_, _ = s.Roundtable.StartRereview(acc.ID, digID)
	}()
	// v9.15.2：收入事实 + 付费事件（best-effort；订单已 paid 才入账；字段按 §10.1 精确）。
	if orders, oerr := s.Payment.Orders(acc.ID, 1); oerr == nil && len(orders) > 0 {
		o := orders[0]
		if o.Status == "paid" || o.Status == "succeeded" {
			_, _ = s.Store.DB.Exec(`INSERT OR REPLACE INTO fact_revenue(transaction_id,account_id,occurred_at,type,plan,market,gross_usd,net_usd,payment_fee_usd,coupon,channel)
				VALUES(?,?,?,'purchase',?,?,?,?,0,?,?)`,
				o.ID, o.AccountID, o.PaidAt, o.SKU, o.Currency, float64(o.AmountCents)/100.0, float64(o.AmountCents)/100.0, o.CouponCode, o.Provider)
			analytics.MarkPlan(s.Store.DB, acc.ID, o.SKU)
		}
	}
	_ = analytics.Record(s.Store.DB, acc.ID, "", "purchase_succeeded", map[string]any{"sku": req.SKU, "feature": "paywall"}, time.Now())
	if res.AlreadyOwned {
		_ = analytics.Record(s.Store.DB, acc.ID, "", "subscription_renewed", map[string]any{"sku": req.SKU, "feature": "subscription"}, time.Now())
	}
	WriteJSON(w, http.StatusOK, res)
}

func (s *Server) handleAutoRenew(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		AutoRenew bool `json:"auto_renew"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	if err := s.Commerce.SetAutoRenew(acc.ID, req.AutoRenew); err != nil {
		writeCommerceErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"auto_renew": req.AutoRenew})
}

func writeCommerceErr(w http.ResponseWriter, err error) {
	if code, msg, ok := commerce.AsErr(err); ok {
		status := map[string]int{
			"SKU_UNKNOWN": 400, "SKU_NOT_SELLABLE": 400, "PAYMENT_DISABLED": 409, "PAYMENTS_DISABLED": 403,
			"ENTITLEMENT_MISSING": 403, "INTERNAL": 500,
			"RATE_LIMITED": 429, "ALREADY_OWNED": 409, // v3.14.1 FR-A7/FR-B1：限流与消耗品拒买
		}[code]
		if status == 0 {
			status = 400
		}
		// 复用 httpapi 错误码枚举语义
		if code == "ENTITLEMENT_MISSING" {
			WriteErr(w, status, CodeEntMissing, msg)
			return
		}
		if code == "SKU_UNKNOWN" {
			WriteErr(w, status, CodeSKUUnknown, msg)
			return
		}
		if code == "SKU_NOT_SELLABLE" {
			WriteErr(w, status, CodeSKUNotSellable, msg)
			return
		}
		if code == "PAYMENT_DISABLED" {
			WriteErr(w, status, CodePaymentDisabled, msg)
			return
		}
		if code == "RATE_LIMITED" { // v3.14.1 FR-A7-3：购买限流 10 次/小时
			WriteErr(w, status, CodeRateLimited, msg)
			return
		}
		if code == "ALREADY_OWNED" { // v3.14.1 FR-B1：消耗品未用完拒买（专属码——iOS 按码分流，不复用 INTERNAL）
			WriteErr(w, status, CodeAlreadyOwned, msg)
			return
		}
		WriteErr(w, status, CodeInternal, msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
}
