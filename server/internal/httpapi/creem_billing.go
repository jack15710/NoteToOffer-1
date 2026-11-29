// creem_billing.go — r132：Creem（Merchant of Record）Web 订阅。
//
//	POST /api/billing/creem/checkout  （Bearer）→ Creem checkout session
//	POST /api/webhook/creem           （无 Bearer；creem-signature HMAC-SHA256 原始 body）
//
// 订阅权益沿用项目现有机制：写 entitlements（sku=std_creem_monthly，source=creem），
// resume.Tier / commerce.View / 导出付费闸都会自动读到 standard；不新增 accounts.tier。
package httpapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"pivotpath/server/internal/account"
)

const (
	creemPlan     = "standard_monthly"
	creemSKU      = "std_creem_monthly"
	creemProvider = "creem"

	creemSuccessURL = "https://app.notetooffer.com/success"
	creemCancelURL  = "https://app.notetooffer.com/pricing"
)

type creemOrder struct {
	ID       string `json:"id"`
	Object   string `json:"object"`
	Product  string `json:"product"`
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
	Status   string `json:"status"`
	Type     string `json:"type"`
}

type creemSubscription struct {
	ID                   string          `json:"id"`
	Object               string          `json:"object"`
	Status               string          `json:"status"`
	CurrentPeriodEndDate string          `json:"current_period_end_date"`
	Customer             json.RawMessage `json:"customer"`
	Product              json.RawMessage `json:"product"`
	Metadata             map[string]any  `json:"metadata"`
}

type creemObject struct {
	ID                   string             `json:"id"`
	Object               string             `json:"object"`
	RequestID            string             `json:"request_id"`
	Status               string             `json:"status"`
	Customer             json.RawMessage    `json:"customer"`
	Product              json.RawMessage    `json:"product"`
	Metadata             map[string]any     `json:"metadata"`
	CurrentPeriodEndDate string             `json:"current_period_end_date"`
	Order                *creemOrder        `json:"order"`
	Subscription         *creemSubscription `json:"subscription"`
}

type creemEvent struct {
	ID        string          `json:"id"`
	EventType string          `json:"eventType"`
	CreatedAt int64           `json:"created_at"`
	Object    json.RawMessage `json:"object"`
}

// routesBilling 启动时建表（IF NOT EXISTS，可重复执行）。
func (s *Server) routesBilling() {
	// 表在 listen 后 warmup 建；路由注册不做 DDL，billing 请求前各自 ensure。
	m := s.mux
	m.HandleFunc("POST /api/billing/creem/checkout", s.requireAuth(s.handleCreemCheckout))
	// 路径按 Creem 后台填写的 URL，无 Bearer，靠签名。
	m.HandleFunc("POST /api/webhook/creem", s.handleCreemWebhook)
}

func (s *Server) ensureBillingTables() {
	// 快路径：三张表已存在时一条查询返回，避免每次启动重放 CREATE/INDEX DDL。
	var events, orders, subs int
	if err := s.Store.DB.QueryRow(`SELECT
		(SELECT COUNT(*) FROM billing_events),
		(SELECT COUNT(*) FROM billing_orders),
		(SELECT COUNT(*) FROM billing_subscriptions)`).Scan(&events, &orders, &subs); err == nil {
		return
	}
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS billing_events(
			id TEXT PRIMARY KEY, type TEXT NOT NULL, payload TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS billing_orders(
			id TEXT PRIMARY KEY, account_id TEXT NOT NULL, provider TEXT NOT NULL,
			provider_order_id TEXT NOT NULL, product_id TEXT NOT NULL, amount INTEGER NOT NULL,
			currency TEXT NOT NULL, status TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS billing_subscriptions(
			account_id TEXT PRIMARY KEY, plan TEXT NOT NULL, status TEXT NOT NULL,
			current_period_end TEXT NOT NULL, provider_subscription_id TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS idx_billing_events_type ON billing_events(type, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_billing_orders_account ON billing_orders(account_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_billing_sub_provider ON billing_subscriptions(provider_subscription_id)`,
	}
	for _, q := range stmts {
		if _, err := s.Store.DB.Exec(q); err != nil {
			log.Printf("[billing] ensure table failed: %v", err)
		}
	}
}

/* ---------- 接口 1：创建 Creem checkout ---------- */

func (s *Server) handleCreemCheckout(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	s.ensureBillingTables()
	var req struct {
		Plan string `json:"plan"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	plan := strings.TrimSpace(req.Plan)
	if plan == "" {
		plan = creemPlan
	}
	if plan != creemPlan {
		WriteErr(w, http.StatusBadRequest, "PLAN_NOT_SUPPORTED", "当前只支持 standard_monthly")
		return
	}
	apiKey := strings.TrimSpace(os.Getenv("CREEM_API_KEY"))
	productID := strings.TrimSpace(os.Getenv("CREEM_PRODUCT_ID"))
	if apiKey == "" || productID == "" {
		WriteErr(w, http.StatusServiceUnavailable, "BILLING_NOT_CONFIGURED", "Creem 支付未配置（CREEM_API_KEY / CREEM_PRODUCT_ID）")
		return
	}
	base := strings.TrimRight(envOr("CREEM_API_BASE", "https://api.creem.io"), "/")
	successURL := envOr("CREEM_SUCCESS_URL", creemSuccessURL)

	body := map[string]any{
		"product_id":  productID,
		"request_id":  acc.ID,
		"success_url": successURL,
		"metadata": map[string]string{
			"account_id":   acc.ID,
			"reference_id": acc.ID,
			"plan":         plan,
		},
	}
	// 设备匿名号是占位邮箱，不往 Creem 预填；正式邮箱才带 customer。
	if email := strings.TrimSpace(acc.Email); email != "" && !strings.HasSuffix(strings.ToLower(email), "@device.pivotpath.app") {
		body["customer"] = map[string]string{"email": email}
	}
	payload, _ := json.Marshal(body)

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	upReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/checkouts", bytes.NewReader(payload))
	if err != nil {
		WriteErr(w, http.StatusServiceUnavailable, "BILLING_NOT_CONFIGURED", "CREEM_API_BASE 不合法")
		return
	}
	upReq.Header.Set("Content-Type", "application/json")
	upReq.Header.Set("x-api-key", apiKey)
	resp, err := http.DefaultClient.Do(upReq)
	if err != nil {
		WriteErr(w, http.StatusBadGateway, "CREEM_UPSTREAM_ERROR", "Creem 请求失败："+err.Error())
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := truncateBillingText(strings.TrimSpace(string(raw)), 300)
		if msg == "" {
			msg = http.StatusText(resp.StatusCode)
		}
		WriteErr(w, http.StatusBadGateway, "CREEM_UPSTREAM_ERROR", fmt.Sprintf("Creem 创建结账失败（%d）：%s", resp.StatusCode, msg))
		return
	}
	var out struct {
		ID          string `json:"id"`
		CheckoutURL string `json:"checkout_url"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || strings.TrimSpace(out.CheckoutURL) == "" {
		WriteErr(w, http.StatusBadGateway, "CREEM_UPSTREAM_ERROR", "Creem 返回缺少 checkout_url")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"checkout_url": out.CheckoutURL, "checkout_id": out.ID})
}

/* ---------- 接口 2：Creem webhook ---------- */

func (s *Server) handleCreemWebhook(w http.ResponseWriter, r *http.Request) {
	secret := strings.TrimSpace(os.Getenv("CREEM_WEBHOOK_SECRET"))
	if secret == "" {
		WriteErr(w, http.StatusServiceUnavailable, "BILLING_NOT_CONFIGURED", "Creem webhook 未配置（CREEM_WEBHOOK_SECRET）")
		return
	}
	// 必须读原始 body 做签名；不能先 JSON 解码。
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "读取请求体失败")
		return
	}
	if len(body) > 1<<20 {
		WriteErr(w, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "webhook body 过大")
		return
	}
	sig := strings.TrimSpace(r.Header.Get("creem-signature"))
	if sig == "" {
		sig = strings.TrimSpace(r.Header.Get("X-Creem-Signature"))
	}
	if !verifyCreemSignature(body, sig, secret) {
		WriteErr(w, http.StatusUnauthorized, "INVALID_SIGNATURE", "Creem 签名校验失败")
		return
	}

	var ev creemEvent
	if err := json.Unmarshal(body, &ev); err != nil || strings.TrimSpace(ev.ID) == "" || strings.TrimSpace(ev.EventType) == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "webhook 事件格式不合法")
		return
	}
	var obj creemObject
	if len(ev.Object) > 0 {
		_ = json.Unmarshal(ev.Object, &obj)
	}

	s.ensureBillingTables()
	tx, err := s.Store.DB.Begin()
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "billing 写入失败")
		return
	}
	defer tx.Rollback()

	// 幂等：同 event id 只处理一次。ON CONFLICT DO NOTHING 同时处理并发重复投递。
	res, err := tx.Exec(`INSERT INTO billing_events(id,type,payload,created_at) VALUES(?,?,?,?)
		ON CONFLICT(id) DO NOTHING`, ev.ID, ev.EventType, string(body), creemEventTime(ev))
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "billing 写入失败")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_ = tx.Commit()
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "status": "duplicate"})
		return
	}

	if !creemHandledEvent(ev.EventType) {
		if err := tx.Commit(); err != nil {
			WriteErr(w, http.StatusInternalServerError, CodeInternal, "billing 写入失败")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "status": "ignored"})
		return
	}

	accountID, err := s.resolveCreemAccount(tx, obj, ev.EventType)
	if err != nil {
		// 不落事件行，交给 Creem 重试；避免 account 晚到后被幂等键永久吞掉。
		WriteErr(w, http.StatusUnprocessableEntity, "ACCOUNT_NOT_FOUND", "无法关联到账号（request_id / metadata / email 均未匹配）")
		return
	}
	if err := s.applyCreemEvent(tx, accountID, ev, obj); err != nil {
		log.Printf("[billing] creem %s event=%s apply failed: %v", ev.EventType, ev.ID, err)
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "billing 处理失败")
		return
	}
	if err := tx.Commit(); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "billing 写入失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "status": "processed", "account_id": accountID})
}

func verifyCreemSignature(body []byte, sig, secret string) bool {
	sig = strings.TrimSpace(sig)
	sig = strings.TrimPrefix(sig, "sha256=")
	if len(sig) != 64 || secret == "" {
		return false
	}
	got, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

func creemHandledEvent(eventType string) bool {
	switch eventType {
	case "checkout.completed", "subscription.active", "subscription.paid",
		"subscription.canceled", "subscription.expired", "subscription.past_due",
		"subscription.unpaid":
		return true
	}
	return false
}

func creemEventTime(ev creemEvent) string {
	if ev.CreatedAt > 0 {
		return time.UnixMilli(ev.CreatedAt).UTC().Format(time.RFC3339)
	}
	return time.Now().UTC().Format(time.RFC3339)
}

// resolveCreemAccount 按优先级：request_id → metadata.account_id/reference_id → 已存订阅号 → customer email。
func (s *Server) resolveCreemAccount(tx *sql.Tx, obj creemObject, eventType string) (string, error) {
	exists := func(id string) bool {
		id = strings.TrimSpace(id)
		if id == "" {
			return false
		}
		var one int
		return tx.QueryRow(`SELECT 1 FROM accounts WHERE id=? AND deleted_at IS NULL`, id).Scan(&one) == nil
	}
	candidates := []string{obj.RequestID}
	candidates = append(candidates, creemMetadataAccount(obj.Metadata)...)
	if obj.Subscription != nil {
		candidates = append(candidates, creemMetadataAccount(obj.Subscription.Metadata)...)
	}
	for _, c := range candidates {
		if exists(c) {
			return strings.TrimSpace(c), nil
		}
	}
	subID := creemSubscriptionID(obj, eventType)
	if subID != "" {
		var acct string
		if err := tx.QueryRow(`SELECT account_id FROM billing_subscriptions WHERE provider_subscription_id=?`, subID).Scan(&acct); err == nil && exists(acct) {
			return acct, nil
		}
	}
	email := creemCustomerEmail(obj)
	if email != "" {
		var acct string
		if err := tx.QueryRow(`SELECT id FROM accounts WHERE lower(email)=lower(?) AND deleted_at IS NULL`, email).Scan(&acct); err == nil && acct != "" {
			return acct, nil
		}
	}
	return "", fmt.Errorf("account not found")
}

func creemMetadataAccount(m map[string]any) []string {
	if m == nil {
		return nil
	}
	keys := []string{"account_id", "reference_id", "referenceId", "request_id"}
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			out = append(out, strings.TrimSpace(v))
		}
	}
	return out
}

func creemSubscriptionID(obj creemObject, eventType string) string {
	if strings.HasPrefix(eventType, "subscription.") || strings.HasPrefix(obj.ID, "sub_") {
		return strings.TrimSpace(obj.ID)
	}
	if obj.Subscription != nil {
		return strings.TrimSpace(obj.Subscription.ID)
	}
	return ""
}

func creemCustomerEmail(obj creemObject) string {
	if e := creemEmailFromRaw(obj.Customer); e != "" {
		return e
	}
	if obj.Subscription != nil {
		return creemEmailFromRaw(obj.Subscription.Customer)
	}
	return ""
}

func creemEmailFromRaw(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var m struct {
		Email string `json:"email"`
	}
	if json.Unmarshal(raw, &m) == nil {
		return strings.TrimSpace(m.Email)
	}
	return ""
}

func creemProductID(obj creemObject) string {
	if obj.Order != nil && strings.TrimSpace(obj.Order.Product) != "" {
		return strings.TrimSpace(obj.Order.Product)
	}
	if id := creemIDFromRaw(obj.Product); id != "" {
		return id
	}
	if obj.Subscription != nil {
		return creemIDFromRaw(obj.Subscription.Product)
	}
	return ""
}

func creemIDFromRaw(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var m struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &m) == nil {
		return strings.TrimSpace(m.ID)
	}
	return ""
}

func creemPeriodEnd(obj creemObject) string {
	iso := strings.TrimSpace(obj.CurrentPeriodEndDate)
	if iso == "" && obj.Subscription != nil {
		iso = strings.TrimSpace(obj.Subscription.CurrentPeriodEndDate)
	}
	if t, err := time.Parse(time.RFC3339, iso); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return time.Now().UTC().AddDate(0, 0, 30).Format(time.RFC3339)
}

func creemExistingPeriodEnd(tx *sql.Tx, accountID string) string {
	var end string
	if err := tx.QueryRow(`SELECT current_period_end FROM billing_subscriptions WHERE account_id=?`, accountID).Scan(&end); err == nil {
		return end
	}
	return time.Now().UTC().Format(time.RFC3339)
}

func (s *Server) applyCreemEvent(tx *sql.Tx, accountID string, ev creemEvent, obj creemObject) error {
	now := time.Now().UTC().Format(time.RFC3339)
	subID := creemSubscriptionID(obj, ev.EventType)
	status := "active"
	end := creemPeriodEnd(obj)
	activate := true
	switch ev.EventType {
	case "checkout.completed", "subscription.active", "subscription.paid":
		status, activate = "active", true
	case "subscription.canceled":
		status, activate = "canceled", false
	case "subscription.expired":
		status, activate = "expired", false
	case "subscription.past_due":
		status, activate = "past_due", false
		end = creemExistingPeriodEnd(tx, accountID)
	case "subscription.unpaid":
		status, activate = "unpaid", false
		end = creemExistingPeriodEnd(tx, accountID)
	}
	if activate {
		if _, err := tx.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
			VALUES(?,?,?,?,1,?,?)
			ON CONFLICT(id) DO UPDATE SET sku=excluded.sku,source=excluded.source,active=1,
				expires_at=excluded.expires_at,revoked_at=''`,
			"ent_creem_"+accountID, accountID, creemSKU, creemProvider, end, now); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(`UPDATE entitlements SET active=0, revoked_at=?
			WHERE account_id=? AND source=? AND sku=?`, now, accountID, creemProvider, creemSKU); err != nil {
			return err
		}
	}

	if _, err := tx.Exec(`INSERT INTO billing_subscriptions(account_id,plan,status,current_period_end,provider_subscription_id,updated_at)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(account_id) DO UPDATE SET plan=excluded.plan,status=excluded.status,
			current_period_end=excluded.current_period_end,
			provider_subscription_id=CASE WHEN excluded.provider_subscription_id<>'' THEN excluded.provider_subscription_id
				ELSE billing_subscriptions.provider_subscription_id END,
			updated_at=excluded.updated_at`,
		accountID, creemPlan, status, end, subID, now); err != nil {
		return err
	}

	if obj.Order != nil && strings.TrimSpace(obj.Order.ID) != "" {
		orderID := strings.TrimSpace(obj.Order.ID)
		orderStatus := strings.TrimSpace(obj.Order.Status)
		if orderStatus == "" {
			orderStatus = "paid"
		}
		currency := strings.TrimSpace(obj.Order.Currency)
		if currency == "" {
			currency = "USD"
		}
		createdAt := now
		if ev.CreatedAt > 0 {
			createdAt = time.UnixMilli(ev.CreatedAt).UTC().Format(time.RFC3339)
		}
		if _, err := tx.Exec(`INSERT INTO billing_orders(id,account_id,provider,provider_order_id,product_id,amount,currency,status,created_at)
			VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
			"bo_"+orderID, accountID, creemProvider, orderID, creemProductID(obj), obj.Order.Amount, currency, orderStatus, createdAt); err != nil {
			return err
		}
	}
	return nil
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func truncateBillingText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}
