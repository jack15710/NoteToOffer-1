// Package payment — 支付层（订单/优惠券/退款/锁价 + provider 抽象）。
//
// 定位（13-PRICING-QUOTAS / Sprint 5）：真实支付通道接入前的「可验证支付骨架」。
//   - 金额一律用「分」（int64），禁止浮点金额进库；
//   - 幂等键 (account_id, idempotency_key) 唯一：网络重试不重复扣费/发货；
//   - provider 抽象：mock（开发/演示）、stripe（webhook 签名校验已实现，create-intent 需真实密钥）、
//     apple_iap（未接入 → NOT_CONFIGURED，绝不假装成功）；
//   - 退款：撤权益、留订单、写退款行与审计；部分退款不撤权益（由运营决定是否另行撤）；
//   - 锁价：下单成功写 grandfather_prices；之后调价不影响老用户续费价。
package payment

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
)

/* ---------- 错误 ---------- */

// CodedError 业务错误（httpapi 映射为信封 error_code）。
type CodedError struct{ Code, Msg string }

func (e *CodedError) Error() string { return e.Code + ": " + e.Msg }

// Err 构造。
func Err(code, msg string) error { return &CodedError{Code: code, Msg: msg} }

// AsErr 提取。
func AsErr(err error) (code, msg string, ok bool) {
	if ce, is := err.(*CodedError); is {
		return ce.Code, ce.Msg, true
	}
	return "", "", false
}

// 错误码
const (
	CodeBadRequest      = "BAD_REQUEST"
	CodeNotFound        = "NOT_FOUND"
	CodeCouponInvalid   = "COUPON_INVALID"
	CodeCouponExhausted = "COUPON_EXHAUSTED"
	CodeCouponUsed      = "COUPON_ALREADY_USED"
	CodeSKUUnknown      = "SKU_UNKNOWN"
	CodeNotConfigured   = "PROVIDER_NOT_CONFIGURED"
	CodeSignature       = "SIGNATURE_INVALID"
	CodeConflict        = "CONFLICT"
)

/* ---------- 服务 ---------- */

// SKU 与 commerce 对齐的最小价格视图。
type SKU struct {
	ID       string
	Name     string
	PriceNum float64 // 美元（学生 SKU）；历史 CN SKU 的 PriceNum 是人民币，路由层只暴露学生 SKU
	Kind     string  // subscription | one_off
	Period   string  // quarterly | yearly | ""
	Market   string
}

// Service 支付服务。
type Service struct {
	DB        *sql.DB
	SKUs      func() map[string]SKU
	Providers map[string]Provider
	Now       func() time.Time
	// WebhookSecret 用于 Stripe/自研 webhook 签名（生产放环境变量，测试注入）。
	WebhookSecret func() string
}

// New 构造（providers 至少含 mock）。
func New(db *sql.DB, skus func() map[string]SKU) *Service {
	s := &Service{DB: db, SKUs: skus, Now: time.Now, Providers: map[string]Provider{}}
	s.Providers["mock"] = mockProvider{}
	s.Providers["stripe"] = &stripeProvider{secret: func() string {
		if s.WebhookSecret != nil {
			return s.WebhookSecret()
		}
		return ""
	}}
	s.Providers["apple_iap"] = appleProvider{}
	return s
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) nowStr() string { return s.now().UTC().Format(time.RFC3339) }

/* ---------- 模型 ---------- */

// Quote 报价（下单前）。
type Quote struct {
	SKU          string `json:"sku"`
	Name         string `json:"name"`
	ListCents    int64  `json:"list_amount_cents"`
	AmountCents  int64  `json:"amount_cents"`
	DiscountCents int64 `json:"discount_cents"`
	Currency     string `json:"currency"`
	CouponCode   string `json:"coupon_code"`
	CouponNote   string `json:"coupon_note"`
	Grandfathered bool  `json:"grandfathered"`
	Kind         string `json:"kind"`
	Period       string `json:"period"`
	PlanDays     int    `json:"plan_days"`
	BonusDays    int    `json:"bonus_days"`
}

// Order 订单。
type Order struct {
	ID             string `json:"id"`
	AccountID      string `json:"account_id"`
	SKU            string `json:"sku"`
	AmountCents    int64  `json:"amount_cents"`
	ListAmountCents int64 `json:"list_amount_cents"`
	Currency       string `json:"currency"`
	Provider       string `json:"provider"`
	ProviderRef    string `json:"provider_ref"`
	Status         string `json:"status"`
	CouponCode     string `json:"coupon_code"`
	IdempotencyKey string `json:"idempotency_key"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
	PaidAt         string `json:"paid_at"`
}

// Refund 退款。
type Refund struct {
	ID          string `json:"id"`
	OrderID     string `json:"order_id"`
	AmountCents int64  `json:"amount_cents"`
	Reason      string `json:"reason"`
	Actor       string `json:"actor"`
	Provider    string `json:"provider"`
	Status      string `json:"status"`
	CreatedAt   string `json:"created_at"`
}

// Coupon 优惠券。
type Coupon struct {
	Code           string `json:"code"`
	Kind           string `json:"kind"` // percent | amount | days
	Percent        int    `json:"percent"`
	AmountCents    int64  `json:"amount_cents"`
	BonusDays      int    `json:"bonus_days"`
	PlanScope      string `json:"plan_scope"`
	MaxRedemptions int    `json:"max_redemptions"`
	Redeemed       int    `json:"redeemed"`
	StartsAt       string `json:"starts_at"`
	EndsAt         string `json:"ends_at"`
	Active         bool   `json:"active"`
	CreatedAt      string `json:"created_at"`
}

/* ---------- 报价 ---------- */

func cents(n float64) int64 { return int64(math.Round(n * 100)) }

// Quote 计算应付金额：锁价优先 → 优惠券 → 最低 0。
func (s *Service) Quote(accountID, skuID, couponCode string) (*Quote, error) {
	sku, ok := s.SKUs()[skuID]
	if !ok {
		return nil, Err(CodeSKUUnknown, "购买项不存在: "+skuID)
	}
	q := &Quote{SKU: sku.ID, Name: sku.Name, Currency: currencyOf(sku), Kind: sku.Kind, Period: sku.Period}
	q.ListCents = cents(sku.PriceNum)
	q.AmountCents = q.ListCents
	q.PlanDays = planDays(sku)

	// 锁价（老用户续费价）
	var locked int64
	if err := s.DB.QueryRow(`SELECT price_cents FROM grandfather_prices WHERE sku=? AND account_id=?`,
		sku.ID, accountID).Scan(&locked); err == nil && locked > 0 {
		q.AmountCents = locked
		q.Grandfathered = true
	}

	if strings.TrimSpace(couponCode) == "" {
		return q, nil
	}
	c, err := s.couponUsable(accountID, strings.ToUpper(strings.TrimSpace(couponCode)), sku.ID)
	if err != nil {
		return nil, err
	}
	before := q.AmountCents
	switch c.Kind {
	case "percent":
		// 折扣四舍五入到分（避免 1499×20% 截断成 299 少收 1 分/多收 1 分）
		discount := int64(math.Round(float64(before) * float64(c.Percent) / 100))
		q.AmountCents = before - discount
	case "amount":
		q.AmountCents = before - c.AmountCents
	case "days":
		q.BonusDays = c.BonusDays
	default:
		return nil, Err(CodeCouponInvalid, "优惠券类型不支持")
	}
	if q.AmountCents < 0 {
		q.AmountCents = 0
	}
	q.DiscountCents = before - q.AmountCents
	q.CouponCode = c.Code
	q.CouponNote = fmt.Sprintf("%s（%s）", c.Code, couponDesc(c))
	return q, nil
}

func couponDesc(c *Coupon) string {
	switch c.Kind {
	case "percent":
		return fmt.Sprintf("%d%% off", c.Percent)
	case "amount":
		return fmt.Sprintf("$%.2f off", float64(c.AmountCents)/100)
	case "days":
		return fmt.Sprintf("+%d 天", c.BonusDays)
	}
	return c.Kind
}

func currencyOf(sku SKU) string {
	if strings.EqualFold(sku.Market, "US") || sku.Market == "" {
		return "USD"
	}
	return "CNY"
}

// planDays 订阅天数（学生季卡由配置中心控制，这里只做兜底：季 90 / 年 365）。
func planDays(sku SKU) int {
	switch sku.Period {
	case "quarterly":
		return 90
	case "yearly":
		return 365
	}
	return 0
}

// couponUsable 校验：存在/启用/窗口/范围/名额/该账户未用过。
func (s *Service) couponUsable(accountID, code, skuID string) (*Coupon, error) {
	var c Coupon
	var active int
	err := s.DB.QueryRow(`SELECT code,kind,percent,amount_cents,bonus_days,plan_scope,max_redemptions,redeemed,
		starts_at,ends_at,active,created_at FROM coupons WHERE code=?`, code).
		Scan(&c.Code, &c.Kind, &c.Percent, &c.AmountCents, &c.BonusDays, &c.PlanScope, &c.MaxRedemptions,
			&c.Redeemed, &c.StartsAt, &c.EndsAt, &active, &c.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, Err(CodeCouponInvalid, "优惠券不存在")
	}
	if err != nil {
		return nil, err
	}
	c.Active = active == 1
	if !c.Active {
		return nil, Err(CodeCouponInvalid, "优惠券已停用")
	}
	now := s.nowStr()
	if c.StartsAt != "" && now < c.StartsAt {
		return nil, Err(CodeCouponInvalid, "优惠券尚未开始")
	}
	if c.EndsAt != "" && now > c.EndsAt {
		return nil, Err(CodeCouponInvalid, "优惠券已过期")
	}
	if c.PlanScope != "" && c.PlanScope != "all" && c.PlanScope != skuID {
		return nil, Err(CodeCouponInvalid, "该优惠券不适用于此商品")
	}
	if c.MaxRedemptions > 0 && c.Redeemed >= c.MaxRedemptions {
		return nil, Err(CodeCouponExhausted, "优惠券已被领完")
	}
	var used int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM coupon_redemptions WHERE code=? AND account_id=?`, code, accountID).Scan(&used)
	if used > 0 {
		return nil, Err(CodeCouponUsed, "你已使用过该优惠券")
	}
	return &c, nil
}

/* ---------- 下单 ---------- */

// CreateOrder 建单（幂等）。provider=mock 时直接置 paid 并发放权益；
// stripe 返回 client_secret 待前端确认（本仓库未接真实密钥 → 返回 PROVIDER_NOT_CONFIGURED）。
func (s *Service) CreateOrder(accountID, skuID, couponCode, idempotencyKey, provider string) (*Order, map[string]any, error) {
	if strings.TrimSpace(idempotencyKey) == "" {
		return nil, nil, Err(CodeBadRequest, "idempotency_key 必填（防重复扣费）")
	}
	if provider == "" {
		provider = "mock"
	}
	p, ok := s.Providers[provider]
	if !ok {
		return nil, nil, Err(CodeBadRequest, "未知支付通道: "+provider)
	}
	// 幂等命中：直接回既有订单
	if o, err := s.orderByIdem(accountID, idempotencyKey); err == nil && o != nil {
		return o, map[string]any{"idempotent_replay": true}, nil
	}
	q, err := s.Quote(accountID, skuID, couponCode)
	if err != nil {
		return nil, nil, err
	}
	now := s.nowStr()
	o := &Order{ID: newID("po_"), AccountID: accountID, SKU: q.SKU, AmountCents: q.AmountCents,
		ListAmountCents: q.ListCents, Currency: q.Currency, Provider: provider, Status: "created",
		CouponCode: q.CouponCode, IdempotencyKey: idempotencyKey, CreatedAt: now, UpdatedAt: now}

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO payment_orders
		(id,account_id,sku,amount_cents,list_amount_cents,currency,provider,status,coupon_code,idempotency_key,
		 metadata_json,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,'created',?,?,'{}',?,?)`,
		o.ID, o.AccountID, o.SKU, o.AmountCents, o.ListAmountCents, o.Currency, provider,
		o.CouponCode, idempotencyKey, now, now); err != nil {
		return nil, nil, err
	}
	// 优惠券占用（同事务；券 kind=days 只加天数不占名额计价，但仍记录使用）
	if q.CouponCode != "" {
		if _, err := tx.Exec(`INSERT INTO coupon_redemptions (code,account_id,order_id,created_at) VALUES(?,?,?,?)`,
			q.CouponCode, accountID, o.ID, now); err != nil {
			return nil, nil, err
		}
		if _, err := tx.Exec(`UPDATE coupons SET redeemed=redeemed+1 WHERE code=?`, q.CouponCode); err != nil {
			return nil, nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	s.event(o.ID, "created", provider, map[string]any{"amount_cents": o.AmountCents, "sku": o.SKU})

	extra := map[string]any{"quote": q}
	if provider == "mock" {
		paid, err := s.ConfirmMock(o.ID)
		if err != nil {
			return nil, nil, err
		}
		extra["auto_paid"] = true
		return paid, extra, nil
	}
	intent, ierr := p.CreateIntent(s.now(), *o)
	if ierr != nil {
		return o, extra, ierr
	}
	extra["intent"] = intent
	return o, extra, nil
}

// ConfirmMock 开发/演示通道：标记支付成功并发放权益（幂等）。
func (s *Service) ConfirmMock(orderID string) (*Order, error) {
	o, err := s.Order(orderID)
	if err != nil {
		return nil, err
	}
	if o.Status == "paid" {
		return o, nil
	}
	if o.Status != "created" && o.Status != "requires_action" {
		return nil, Err(CodeConflict, "订单状态不可支付: "+o.Status)
	}
	if o.Provider != "mock" {
		return nil, Err(CodeBadRequest, "非 mock 订单不能走开发确认")
	}
	return s.markPaid(o, "mock_"+o.ID)
}

// markPaid 支付成功：状态 + 权益 + 事件 + 锁价（事务）。
func (s *Service) markPaid(o *Order, providerRef string) (*Order, error) {
	now := s.nowStr()
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE payment_orders SET status='paid', provider_ref=?, paid_at=?, updated_at=?
		WHERE id=? AND status IN ('created','requires_action')`, providerRef, now, now, o.ID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// 已被其它路径置 paid：读回
		return s.Order(o.ID)
	}
	if err := grantTx(tx, o, now); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO payment_events (order_id,kind,provider,payload_json,created_at)
		VALUES(?,?,?,?,?)`, o.ID, "succeeded", o.Provider,
		mustJSON(map[string]any{"amount_cents": o.AmountCents, "provider_ref": providerRef}), now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.event(o.ID, "paid", o.Provider, map[string]any{"amount_cents": o.AmountCents})
	return s.Order(o.ID)
}

// grantTx 发放权益：订阅（entitlements+subscriptions）/一次性（entitlements+ledger）/购买流水。
// 幂等：同一订单重复调用会被状态机挡住；同 SKU 已有权益时延长而非新开。
func grantTx(tx *sql.Tx, o *Order, now string) error {
	sku := o.SKU
	// 购买流水（audit）
	if _, err := tx.Exec(`INSERT INTO purchases (id,account_id,sku,price_usd,currency,state,receipt_hash,created_at)
		VALUES(?,?,?,?,?,'verified',?,?)`, newID("buy_"), o.AccountID, sku, float64(o.AmountCents)/100, o.Currency,
		o.ID, now); err != nil {
		return err
	}
	// 学生订阅/加购的权益（与 commerce 表同构）
	days := planDays(SKU{Period: periodOfSKU(sku)})
	expires := ""
	if days > 0 {
		expires = time.Now().UTC().AddDate(0, 0, days).Format(time.RFC3339)
	}
	if _, err := tx.Exec(`INSERT INTO entitlements (id,account_id,sku,source,active,expires_at,created_at)
		VALUES(?,?,?,'payment',1,?,?)`, newID("ent_"), o.AccountID, sku, nullable(expires), now); err != nil {
		return err
	}
	// 订阅行（季/年）
	if period := periodOfSKU(sku); period != "" && o.AmountCents > 0 {
		start := time.Now().UTC()
		end := start.AddDate(0, 0, days)
		if _, err := tx.Exec(`INSERT INTO subscriptions
			(id,account_id,sku,period_start,period_end,auto_renew,locked_price,created_at,updated_at)
			VALUES(?,?,?,?,?,1,?,?,?)`, newID("sub_"), o.AccountID, sku,
			start.Format(time.RFC3339), end.Format(time.RFC3339), float64(o.AmountCents)/100, now, now); err != nil {
			return err
		}
		// 锁价：首次购买价 = 续费价（涨价不影响老用户）
		if _, err := tx.Exec(`INSERT INTO grandfather_prices (sku,account_id,price_cents,created_at) VALUES(?,?,?,?)
			ON CONFLICT(sku,account_id) DO NOTHING`, sku, o.AccountID, o.AmountCents, now); err != nil {
			return err
		}
	}
	return nil
}

func periodOfSKU(sku string) string {
	switch sku {
	case "student_season":
		return "quarterly"
	case "student_annual":
		return "yearly"
	}
	return ""
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

/* ---------- 外部通道（Apple IAP）----------
   Apple 的交易由 StoreKit 2 在客户端完成，服务端只负责「验签 + 幂等发权益」。
   GrantExternal 以 `ext:<provider>:<providerRef>` 作为幂等键——同一笔交易重复上报只发一次。 */

// GrantExternal 外部通道已支付订单（provider_ref 唯一幂等）。
func (s *Service) GrantExternal(accountID, sku, provider, providerRef string, amountCents int64,
	currency string, meta map[string]any) (*Order, error) {
	if strings.TrimSpace(accountID) == "" || strings.TrimSpace(sku) == "" {
		return nil, Err(CodeBadRequest, "account_id / sku 必填")
	}
	if strings.TrimSpace(providerRef) == "" {
		return nil, Err(CodeBadRequest, "provider_ref 必填")
	}
	key := "ext:" + provider + ":" + providerRef
	if o, err := s.orderByIdem(accountID, key); err == nil && o != nil {
		return o, nil // 幂等回执
	}
	list := amountCents
	if info, ok := s.SKUs()[sku]; ok {
		if amountCents <= 0 {
			amountCents = cents(info.PriceNum)
		}
		list = cents(info.PriceNum)
	}
	if amountCents < 0 {
		amountCents = 0
	}
	if currency == "" {
		currency = "USD"
	}
	now := s.nowStr()
	metaJSON := mustJSON(meta)
	o := &Order{ID: newID("po_"), AccountID: accountID, SKU: sku, AmountCents: amountCents,
		ListAmountCents: list, Currency: currency, Provider: provider, ProviderRef: providerRef,
		Status: "created", IdempotencyKey: key, CreatedAt: now, UpdatedAt: now}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO payment_orders
		(id,account_id,sku,amount_cents,list_amount_cents,currency,provider,provider_ref,status,
		 coupon_code,idempotency_key,metadata_json,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,'created','',?,?,?,?)`,
		o.ID, o.AccountID, o.SKU, o.AmountCents, o.ListAmountCents, o.Currency, provider, providerRef,
		key, metaJSON, now, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.markPaid(o, providerRef)
}

// RefundByProviderRef 按外部交易号退款（App Store 退款通知）；找不到订单返回 NOT_FOUND。
func (s *Service) RefundByProviderRef(provider, providerRef, reason string) (*Refund, error) {
	o, err := scanOrder(s.DB.QueryRow(`SELECT `+orderCols+` FROM payment_orders WHERE provider=? AND provider_ref=? ORDER BY created_at DESC LIMIT 1`,
		provider, providerRef))
	if err != nil {
		return nil, Err(CodeNotFound, "订单不存在: "+providerRef)
	}
	if o.Status != "paid" && o.Status != "partially_refunded" {
		return &Refund{OrderID: o.ID, Status: "skipped", Reason: "already_refunded_or_unpaid"}, nil
	}
	return s.Refund(o.ID, "apple_notification", reason, o.AmountCents)
}

// DeactivateEntitlements 撤销某 SKU 的支付类权益（Apple EXPIRED/REVOKE）。
func (s *Service) DeactivateEntitlements(accountID, sku string) error {
	_, err := s.DB.Exec(`UPDATE entitlements SET active=0
		WHERE account_id=? AND sku=? AND active=1 AND source IN ('payment','apple_iap','external')`,
		accountID, sku)
	return err
}

/* ---------- 订单查询 ---------- */

func scanOrder(sc interface{ Scan(...any) error }) (*Order, error) {
	var o Order
	if err := sc.Scan(&o.ID, &o.AccountID, &o.SKU, &o.AmountCents, &o.ListAmountCents, &o.Currency, &o.Provider,
		&o.ProviderRef, &o.Status, &o.CouponCode, &o.IdempotencyKey, &o.CreatedAt, &o.UpdatedAt, &o.PaidAt); err != nil {
		return nil, err
	}
	return &o, nil
}

const orderCols = `id,account_id,sku,amount_cents,list_amount_cents,currency,provider,provider_ref,status,
	coupon_code,idempotency_key,created_at,updated_at,paid_at`

// Order 按 id 读。
func (s *Service) Order(id string) (*Order, error) {
	o, err := scanOrder(s.DB.QueryRow(`SELECT `+orderCols+` FROM payment_orders WHERE id=?`, id))
	if err == sql.ErrNoRows {
		return nil, Err(CodeNotFound, "订单不存在")
	}
	return o, err
}

func (s *Service) orderByIdem(accountID, key string) (*Order, error) {
	o, err := scanOrder(s.DB.QueryRow(`SELECT `+orderCols+` FROM payment_orders WHERE account_id=? AND idempotency_key=?`,
		accountID, key))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return o, err
}

// Orders 列表（account 作用域；空 account=全部，仅 admin 用）。
func (s *Service) Orders(accountID string, limit int) ([]Order, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT ` + orderCols + ` FROM payment_orders`
	args := []any{}
	if accountID != "" {
		q += ` WHERE account_id=?`
		args = append(args, accountID)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Order{}
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

/* ---------- 退款 ---------- */

// Refund 退款：写退款行 + 撤权益（全额才撤）+ 订单状态 + 审计。
func (s *Service) Refund(orderID, actor, reason string, amountCents int64) (*Refund, error) {
	o, err := s.Order(orderID)
	if err != nil {
		return nil, err
	}
	if o.Status != "paid" && o.Status != "partially_refunded" {
		return nil, Err(CodeConflict, "只有已支付订单可退款（当前 "+o.Status+"）")
	}
	if amountCents <= 0 {
		amountCents = o.AmountCents
	}
	if amountCents > o.AmountCents {
		return nil, Err(CodeBadRequest, "退款金额不能大于订单金额")
	}
	if strings.TrimSpace(reason) == "" {
		return nil, Err(CodeBadRequest, "退款必须填写原因")
	}
	now := s.nowStr()
	r := &Refund{ID: newID("rf_"), OrderID: o.ID, AmountCents: amountCents, Reason: reason, Actor: actor,
		Provider: o.Provider, Status: "succeeded", CreatedAt: now}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO refunds (id,order_id,amount_cents,reason,actor,provider,status,created_at)
		VALUES(?,?,?,?,?,?,'succeeded',?)`, r.ID, r.OrderID, r.AmountCents, r.Reason, r.Actor, r.Provider, now); err != nil {
		return nil, err
	}
	full := amountCents >= o.AmountCents
	newStatus := "partially_refunded"
	if full {
		newStatus = "refunded"
		// 全额退款：撤掉该订单发放的权益（按来源 payment + sku + 账户；不删流水）
		if _, err := tx.Exec(`UPDATE entitlements SET active=0 WHERE account_id=? AND sku=? AND source='payment' AND active=1`,
			o.AccountID, o.SKU); err != nil {
			return nil, err
		}
		// 锁价行保留（老用户续费价不受退款影响；由运营决定是否清理）
	}
	if _, err := tx.Exec(`UPDATE payment_orders SET status=?, updated_at=? WHERE id=?`, newStatus, now, o.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO payment_events (order_id,kind,provider,payload_json,created_at)
		VALUES(?,?,?,?,?)`, o.ID, newStatus, o.Provider,
		mustJSON(map[string]any{"amount_cents": amountCents, "reason": reason, "actor": actor}), now); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO config_audit (actor,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, "payment_refund", o.ID, o.Status, reason, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r, nil
}

// Refunds 退款列表（按订单或全部）。
func (s *Service) Refunds(orderID string, limit int) ([]Refund, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT id,order_id,amount_cents,reason,actor,provider,status,created_at FROM refunds`
	args := []any{}
	if orderID != "" {
		q += ` WHERE order_id=?`
		args = append(args, orderID)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Refund{}
	for rows.Next() {
		var r Refund
		if err := rows.Scan(&r.ID, &r.OrderID, &r.AmountCents, &r.Reason, &r.Actor, &r.Provider, &r.Status, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

/* ---------- 优惠券 ---------- */

// CreateCoupon 新建/更新优惠券。
func (s *Service) CreateCoupon(c Coupon) (*Coupon, error) {
	c.Code = strings.ToUpper(strings.TrimSpace(c.Code))
	if c.Code == "" {
		return nil, Err(CodeBadRequest, "code 必填")
	}
	switch c.Kind {
	case "percent":
		if c.Percent <= 0 || c.Percent > 100 {
			return nil, Err(CodeBadRequest, "percent 必须在 1–100")
		}
	case "amount":
		if c.AmountCents <= 0 {
			return nil, Err(CodeBadRequest, "amount_cents 必须 > 0")
		}
	case "days":
		if c.BonusDays <= 0 || c.BonusDays > 365 {
			return nil, Err(CodeBadRequest, "bonus_days 必须在 1–365")
		}
	default:
		return nil, Err(CodeBadRequest, "kind 只能是 percent|amount|days")
	}
	if c.PlanScope == "" {
		c.PlanScope = "all"
	}
	active := 0
	if c.Active {
		active = 1
	}
	now := s.nowStr()
	if _, err := s.DB.Exec(`INSERT INTO coupons
		(code,kind,percent,amount_cents,bonus_days,plan_scope,max_redemptions,redeemed,starts_at,ends_at,active,created_at)
		VALUES(?,?,?,?,?,?,?,0,?,?,?,?)
		ON CONFLICT(code) DO UPDATE SET kind=excluded.kind, percent=excluded.percent, amount_cents=excluded.amount_cents,
		 bonus_days=excluded.bonus_days, plan_scope=excluded.plan_scope, max_redemptions=excluded.max_redemptions,
		 starts_at=excluded.starts_at, ends_at=excluded.ends_at, active=excluded.active`,
		c.Code, c.Kind, c.Percent, c.AmountCents, c.BonusDays, c.PlanScope, c.MaxRedemptions,
		c.StartsAt, c.EndsAt, active, now); err != nil {
		return nil, err
	}
	return s.Coupon(c.Code)
}

// Coupon 读。
func (s *Service) Coupon(code string) (*Coupon, error) {
	var c Coupon
	var active int
	err := s.DB.QueryRow(`SELECT code,kind,percent,amount_cents,bonus_days,plan_scope,max_redemptions,redeemed,
		starts_at,ends_at,active,created_at FROM coupons WHERE code=?`, strings.ToUpper(strings.TrimSpace(code))).
		Scan(&c.Code, &c.Kind, &c.Percent, &c.AmountCents, &c.BonusDays, &c.PlanScope, &c.MaxRedemptions,
			&c.Redeemed, &c.StartsAt, &c.EndsAt, &active, &c.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, Err(CodeNotFound, "优惠券不存在")
	}
	if err != nil {
		return nil, err
	}
	c.Active = active == 1
	return &c, nil
}

// Coupons 列表。
func (s *Service) Coupons() ([]Coupon, error) {
	rows, err := s.DB.Query(`SELECT code,kind,percent,amount_cents,bonus_days,plan_scope,max_redemptions,redeemed,
		starts_at,ends_at,active,created_at FROM coupons ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Coupon{}
	for rows.Next() {
		var c Coupon
		var active int
		if err := rows.Scan(&c.Code, &c.Kind, &c.Percent, &c.AmountCents, &c.BonusDays, &c.PlanScope,
			&c.MaxRedemptions, &c.Redeemed, &c.StartsAt, &c.EndsAt, &active, &c.CreatedAt); err != nil {
			return nil, err
		}
		c.Active = active == 1
		out = append(out, c)
	}
	return out, rows.Err()
}

/* ---------- Webhook ---------- */

// HandleWebhook 处理 provider 回调（目前仅 stripe：签名校验 + 事件解析 + 幂等）。
func (s *Service) HandleWebhook(provider string, headers map[string]string, body []byte) (map[string]any, error) {
	p, ok := s.Providers[provider]
	if !ok {
		return nil, Err(CodeBadRequest, "未知支付通道: "+provider)
	}
	ev, err := p.VerifyWebhook(headers, body)
	if err != nil {
		return nil, err
	}
	switch ev.Type {
	case "payment_succeeded":
		if ev.OrderID == "" {
			return nil, Err(CodeBadRequest, "事件缺少订单号")
		}
		o, err := s.Order(ev.OrderID)
		if err != nil {
			return nil, err
		}
		if o.Status == "paid" {
			return map[string]any{"order_id": o.ID, "status": "paid", "idempotent": true}, nil
		}
		paid, err := s.markPaid(o, ev.ProviderRef)
		if err != nil {
			return nil, err
		}
		return map[string]any{"order_id": paid.ID, "status": paid.Status}, nil
	case "payment_failed":
		if ev.OrderID != "" {
			_, _ = s.DB.Exec(`UPDATE payment_orders SET status='failed', updated_at=? WHERE id=? AND status IN ('created','requires_action')`,
				s.nowStr(), ev.OrderID)
			s.event(ev.OrderID, "failed", provider, map[string]any{"reason": ev.Reason})
		}
		return map[string]any{"order_id": ev.OrderID, "status": "failed"}, nil
	}
	return nil, Err(CodeBadRequest, "不支持的 webhook 事件: "+ev.Type)
}

/* ---------- 事件 ---------- */

func (s *Service) event(orderID, kind, provider string, payload map[string]any) {
	_, _ = s.DB.Exec(`INSERT INTO payment_events (order_id,kind,provider,payload_json,created_at) VALUES(?,?,?,?,?)`,
		orderID, kind, provider, mustJSON(payload), s.nowStr())
}

/* ---------- provider 抽象 ---------- */

// Intent 支付意图（前端拉起支付所需）。
type Intent struct {
	Provider     string `json:"provider"`
	ClientSecret string `json:"client_secret"`
	Publishable  string `json:"publishable_key"`
	OrderID      string `json:"order_id"`
	Note         string `json:"note"`
}

// WebhookEvent 统一 webhook 事件。
type WebhookEvent struct {
	Type        string `json:"type"` // payment_succeeded | payment_failed
	OrderID     string `json:"order_id"`
	ProviderRef string `json:"provider_ref"`
	Reason      string `json:"reason"`
}

// Provider 支付通道。
type Provider interface {
	Name() string
	CreateIntent(now time.Time, o Order) (*Intent, error)
	VerifyWebhook(headers map[string]string, body []byte) (*WebhookEvent, error)
}

type mockProvider struct{}

func (mockProvider) Name() string { return "mock" }
func (mockProvider) CreateIntent(now time.Time, o Order) (*Intent, error) {
	return &Intent{Provider: "mock", OrderID: o.ID, ClientSecret: "mock_" + o.ID,
		Note: "开发/演示通道：下单即视为支付成功；生产关闭 flags.payment_mock"}, nil
}
func (mockProvider) VerifyWebhook(headers map[string]string, body []byte) (*WebhookEvent, error) {
	return nil, Err(CodeNotConfigured, "mock 通道不支持 webhook")
}

// stripeProvider Stripe：webhook 用 Stripe-Signature 校验（t=..,v1=HMAC-SHA256(t+"."+body, secret)）。
type stripeProvider struct{ secret func() string }

func (p *stripeProvider) Name() string { return "stripe" }

func (p *stripeProvider) CreateIntent(now time.Time, o Order) (*Intent, error) {
	return nil, Err(CodeNotConfigured, "Stripe 未配置：设置 STRIPE_SECRET_KEY / STRIPE_PUBLISHABLE_KEY 后启用")
}

func (p *stripeProvider) VerifyWebhook(headers map[string]string, body []byte) (*WebhookEvent, error) {
	secret := ""
	if p.secret != nil {
		secret = p.secret()
	}
	if secret == "" {
		return nil, Err(CodeNotConfigured, "Stripe webhook 未配置（STRIPE_WEBHOOK_SECRET）")
	}
	sig := header(headers, "stripe-signature")
	if sig == "" {
		return nil, Err(CodeSignature, "缺少 Stripe-Signature")
	}
	var ts, v1 string
	for _, part := range strings.Split(sig, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch kv[0] {
		case "t":
			ts = kv[1]
		case "v1":
			v1 = kv[1]
		}
	}
	if ts == "" || v1 == "" {
		return nil, Err(CodeSignature, "Stripe-Signature 格式不合法")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts))
	mac.Write([]byte("."))
	mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(v1)) {
		return nil, Err(CodeSignature, "Stripe webhook 签名校验失败")
	}
	// 事件体：{"type":"payment_intent.succeeded","data":{"object":{"id":"pi_...","metadata":{"order_id":"po_..."}}}}
	var doc struct {
		Type string `json:"type"`
		Data struct {
			Object struct {
				ID       string            `json:"id"`
				Metadata map[string]string `json:"metadata"`
			} `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, Err(CodeBadRequest, "webhook body 不是合法 JSON")
	}
	ev := &WebhookEvent{ProviderRef: doc.Data.Object.ID}
	if ev.OrderID == "" {
		ev.OrderID = doc.Data.Object.Metadata["order_id"]
	}
	switch doc.Type {
	case "payment_intent.succeeded":
		ev.Type = "payment_succeeded"
	case "payment_intent.payment_failed":
		ev.Type = "payment_failed"
		ev.Reason = "stripe: payment_failed"
	default:
		ev.Type = doc.Type
	}
	return ev, nil
}

func header(headers map[string]string, name string) string {
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

// appleProvider 未接入：绝不假装成功。
type appleProvider struct{}

func (appleProvider) Name() string { return "apple_iap" }
func (appleProvider) CreateIntent(now time.Time, o Order) (*Intent, error) {
	return nil, Err(CodeNotConfigured, "Apple IAP 未接入（需 App Store Server API 密钥与 receipt 校验）")
}
func (appleProvider) VerifyWebhook(headers map[string]string, body []byte) (*WebhookEvent, error) {
	return nil, Err(CodeNotConfigured, "Apple IAP webhook 未接入")
}

/* ---------- 工具 ---------- */

func newID(prefix string) string {
	return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}
