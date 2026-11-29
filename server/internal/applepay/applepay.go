// Package applepay — Apple 内购（StoreKit 2 / App Store Server Notifications V2）。
//
// 定位：iOS 数字订阅必须走 Apple IAP（App Store Review 3.1.1）。本包只做服务端该做的事：
//   - 校验 StoreKit 2 的 JWS（ES256 + x5c 证书链 + bundleId/productId/environment）；
//   - 幂等发放权益（同一 transactionId 只发一次，通过 payment_orders 的外部幂等键）；
//   - 处理 App Store Server Notifications V2（续订/过期/退款/撤销）。
//
// 信任模型（必须说清）：
//   - 生产必须配置 Apple 根证书（APPLE_ROOT_CERTS_PEM 指向下载的 AppleRootCA-G3.pem 等），
//     校验 leaf→intermediate→root 链 + root 指纹，Verified=true；
//   - 本地 StoreKit Configuration/Xcode 的 JWS 不来自 Apple 生产根证书，无法做信任校验；
//     开发模式 APPLE_IAP_ALLOW_UNVERIFIED=1 时只做「ES256 自洽 + claims 校验」，Verified=false，
//     并在订单 metadata 里记录 verified=false，绝不把它当生产凭据。
package applepay

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"time"

	"pivotpath/server/internal/payment"
)

/* ---------- 错误 ---------- */

type CodedError struct{ Code, Msg string }

func (e *CodedError) Error() string { return e.Code + ": " + e.Msg }

func Err(code, msg string) error { return &CodedError{Code: code, Msg: msg} }

func AsErr(err error) (code, msg string, ok bool) {
	if ce, is := err.(*CodedError); is {
		return ce.Code, ce.Msg, true
	}
	return "", "", false
}

const (
	CodeBadRequest    = "BAD_REQUEST"
	CodeSignature     = "SIGNATURE_INVALID"
	CodeNotConfigured = "PROVIDER_NOT_CONFIGURED"
	CodeUnknownSKU    = "SKU_UNKNOWN"
)

/* ---------- 配置 ---------- */

// DefaultProducts 默认 product_id → SKU 映射（App Store Connect 里用同一组 ID；
// 与 configcatalog 的 store_product_id 常量保持一致）。
var DefaultProducts = map[string]string{
	// v7.1 正式订阅/单次包（以后开放付费墙时直接可用；当前 App 不展示购买入口）。
	"com.notetooffer.app.std.monthly":    "std_monthly",
	"com.notetooffer.app.std.quarterly":  "std_quarterly",
	"com.notetooffer.app.std.annual":     "std_annual",
	"com.notetooffer.app.brag.monthly":   "brag_monthly",
	"com.notetooffer.app.brag.intro":     "brag_intro_first_month",
	"com.notetooffer.app.brag.annual":    "brag_annual",
	"com.notetooffer.app.pack.interview": "interview_pack",
	"com.notetooffer.app.pack.review":    "review_single",
	// r46b 学生订阅（既有）。
	"com.notetooffer.app.student.season":        "student_season",
	"com.notetooffer.app.student.annual":        "student_annual",
	"com.notetooffer.app.student.interviewpack": "student_interview_pack",
}

// Config 验签配置。
type Config struct {
	BundleID string            // 例如 com.notetooffer.app（APPLE_BUNDLE_ID）
	Products map[string]string // product_id → SKU（APPLE_IAP_PRODUCTS 可覆盖）
	RootPEM  []byte            // Apple 根证书（APPLE_ROOT_CERTS_PEM 文件路径）；为空 → 不能做信任校验
	// r71：App Store Server API 凭据（环境变量 APPLE_ISSUER_ID / APPLE_KEY_ID / APPLE_PRIVATE_KEY）。
	// 本服务只做 JWS 验签与通知处理，不调用 Server API；凭据用于「IAP 是否已配置」闸与后续扩展。
	IssuerID        string
	KeyID           string
	PrivateKey      string
	AllowUnverified bool // 仅开发：无根证书时允许「自洽校验」通过（Verified=false）
}

// Configured IAP 是否可用（未配置时 /api/iap/verify 返回 IAP_NOT_CONFIGURED）：
//   - 开发（AllowUnverified=1）：只要求 bundle；
//   - 生产：必须有 Apple 根证书 + Server API 凭据（issuer/key/private）。
func (s *Service) Configured() bool {
	if s == nil || strings.TrimSpace(s.Cfg.BundleID) == "" {
		return false
	}
	if s.Cfg.AllowUnverified {
		return true
	}
	return len(s.Cfg.RootPEM) > 0 &&
		strings.TrimSpace(s.Cfg.IssuerID) != "" &&
		strings.TrimSpace(s.Cfg.KeyID) != "" &&
		strings.TrimSpace(s.Cfg.PrivateKey) != ""
}

// Service Apple IAP 服务。
type Service struct {
	Cfg Config
	Pay *payment.Service
	DB  *sql.DB
	Now func() time.Time

	// VerifyFn / VerifyNotificationFn 可注入校验器（测试用；nil=走内置 ES256 验签）。
	VerifyFn             func(token string) (*Transaction, error)
	VerifyNotificationFn func(signedPayload string) (*Notification, error)
}

// Verify 校验交易 JWS（生产走内置验签；测试可注入 VerifyFn）。
func (s *Service) Verify(token string) (*Transaction, error) {
	if s.VerifyFn != nil {
		return s.VerifyFn(token)
	}
	return s.VerifyTransaction(token)
}

// VerifyNotification 校验 V2 通知 JWS（生产走内置验签；测试可注入）。
func (s *Service) VerifyNotification(signedPayload string) (*Notification, error) {
	if s.VerifyNotificationFn != nil {
		return s.VerifyNotificationFn(signedPayload)
	}
	return s.verifyNotificationJWS(signedPayload)
}

// New 构造。
func New(cfg Config, pay *payment.Service, db *sql.DB) *Service {
	if cfg.BundleID == "" {
		cfg.BundleID = "com.notetooffer.app"
	}
	if len(cfg.Products) == 0 {
		cfg.Products = DefaultProducts
	}
	return &Service{Cfg: cfg, Pay: pay, DB: db, Now: time.Now}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

/* ---------- JWS ---------- */

type jwsParts struct {
	headerB64  string
	payloadB64 string
	sig        []byte
	header     map[string]any
	payload    map[string]any
	certs      []*x509.Certificate
	signingIn  []byte
}

func parseJWS(token string) (*jwsParts, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, Err(CodeSignature, "JWS 格式不合法（需要三段）")
	}
	hRaw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, Err(CodeSignature, "JWS header 解码失败")
	}
	pRaw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, Err(CodeSignature, "JWS payload 解码失败")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, Err(CodeSignature, "JWS signature 解码失败")
	}
	j := &jwsParts{headerB64: parts[0], payloadB64: parts[1], sig: sig,
		signingIn: []byte(parts[0] + "." + parts[1])}
	if err := json.Unmarshal(hRaw, &j.header); err != nil {
		return nil, Err(CodeSignature, "JWS header 不是 JSON")
	}
	if err := json.Unmarshal(pRaw, &j.payload); err != nil {
		return nil, Err(CodeSignature, "JWS payload 不是 JSON")
	}
	if alg, _ := j.header["alg"].(string); alg != "ES256" {
		return nil, Err(CodeSignature, "只支持 ES256，收到 "+alg)
	}
	x5c, _ := j.header["x5c"].([]any)
	for _, c := range x5c {
		s, _ := c.(string)
		der, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, Err(CodeSignature, "x5c 证书 base64 不合法")
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return nil, Err(CodeSignature, "x5c 证书解析失败")
		}
		j.certs = append(j.certs, cert)
	}
	if len(j.certs) == 0 {
		return nil, Err(CodeSignature, "JWS 缺少 x5c 证书链")
	}
	// 签名自洽：用 leaf 公钥验 ES256（r||s）
	pub, ok := j.certs[0].PublicKey.(*ecdsa.PublicKey)
	if !ok {
		return nil, Err(CodeSignature, "leaf 证书不是 ECDSA 公钥")
	}
	if len(sig) != 64 {
		return nil, Err(CodeSignature, "ES256 签名长度应为 64 字节")
	}
	r := new(big.Int).SetBytes(sig[:32])
	ss := new(big.Int).SetBytes(sig[32:])
	digest := sha256.Sum256(j.signingIn)
	if !ecdsa.Verify(pub, digest[:], r, ss) {
		return nil, Err(CodeSignature, "JWS 签名校验失败")
	}
	return j, nil
}

// chainVerified 用配置的 Apple 根证书验 leaf→intermediate→root；未配置根证书返回 false。
func (s *Service) chainVerified(certs []*x509.Certificate) bool {
	if len(s.Cfg.RootPEM) == 0 || len(certs) == 0 {
		return false
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(s.Cfg.RootPEM) {
		return false
	}
	inter := x509.NewCertPool()
	for _, c := range certs[1:] {
		inter.AddCert(c)
	}
	_, err := certs[0].Verify(x509.VerifyOptions{
		Roots:         roots,
		Intermediates: inter,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	})
	return err == nil
}

/* ---------- 交易 ---------- */

// Transaction 已解码的 StoreKit 交易（JWSTransactionDecodedPayload 子集）。
type Transaction struct {
	TransactionID         string `json:"transaction_id"`
	OriginalTransactionID string `json:"original_transaction_id"`
	ProductID             string `json:"product_id"`
	BundleID              string `json:"bundle_id"`
	Environment           string `json:"environment"`
	PurchaseDate          int64  `json:"purchase_date_ms"`
	ExpiresDate           int64  `json:"expires_date_ms"`
	Price                 int64  `json:"price"` // 千分之一货币单位（Apple 口径）
	Currency              string `json:"currency"`
	Revoked               bool   `json:"revoked"`
	Verified              bool   `json:"verified"`
	SKU                   string `json:"sku"`
}

// VerifyTransaction 校验交易 JWS 并映射 SKU。
func (s *Service) VerifyTransaction(token string) (*Transaction, error) {
	j, err := parseJWS(token)
	if err != nil {
		return nil, err
	}
	verified := s.chainVerified(j.certs)
	if !verified && !s.Cfg.AllowUnverified {
		if len(s.Cfg.RootPEM) == 0 {
			return nil, Err(CodeNotConfigured, "未配置 Apple 根证书（APPLE_ROOT_CERTS_PEM）；开发可用 APPLE_IAP_ALLOW_UNVERIFIED=1")
		}
		return nil, Err(CodeSignature, "证书链无法验证到 Apple 根证书")
	}
	t := &Transaction{Verified: verified}
	get := func(k string) any { return j.payload[k] }
	t.TransactionID, _ = get("transactionId").(string)
	t.OriginalTransactionID, _ = get("originalTransactionId").(string)
	t.ProductID, _ = get("productId").(string)
	t.BundleID, _ = get("bundleId").(string)
	t.Environment, _ = get("environment").(string)
	if v, ok := get("revocationDate").(float64); ok && v > 0 {
		t.Revoked = true
	}
	if v, ok := get("purchaseDate").(float64); ok {
		t.PurchaseDate = int64(v)
	}
	if v, ok := get("expiresDate").(float64); ok {
		t.ExpiresDate = int64(v)
	}
	if v, ok := get("price").(float64); ok {
		t.Price = int64(v)
	}
	if v, ok := get("currency").(string); ok {
		t.Currency = v
	}
	if t.TransactionID == "" {
		return nil, Err(CodeBadRequest, "交易缺少 transactionId")
	}
	if t.OriginalTransactionID == "" {
		t.OriginalTransactionID = t.TransactionID
	}
	if t.BundleID != "" && t.BundleID != s.Cfg.BundleID {
		return nil, Err(CodeSignature, "bundleId 不匹配: "+t.BundleID)
	}
	sku, ok := s.Cfg.Products[t.ProductID]
	if !ok {
		return nil, Err(CodeUnknownSKU, "未映射的 productId: "+t.ProductID)
	}
	t.SKU = sku
	if t.Environment != "" && t.Environment != "Sandbox" && t.Environment != "Production" && t.Environment != "Xcode" {
		return nil, Err(CodeBadRequest, "未知 environment: "+t.Environment)
	}
	return t, nil
}

// ApplyTransaction 发放权益（幂等：transactionId 为外部幂等键）。
func (s *Service) ApplyTransaction(accountID string, t *Transaction) (*payment.Order, error) {
	if t.Revoked {
		if _, err := s.Pay.RefundByProviderRef("apple_iap", t.TransactionID, "apple revoked"); err != nil {
			return nil, err
		}
		return nil, Err(CodeBadRequest, "交易已撤销")
	}
	amount := int64(0)
	if t.Price > 0 {
		amount = t.Price / 10 // 千分之一 → 分
	}
	meta := map[string]any{
		"product_id":              t.ProductID,
		"original_transaction_id": t.OriginalTransactionID,
		"environment":             t.Environment,
		"verified":                t.Verified,
		"expires_date_ms":         t.ExpiresDate,
	}
	o, err := s.Pay.GrantExternal(accountID, t.SKU, "apple_iap", t.TransactionID, amount, t.Currency, meta)
	if err != nil {
		return nil, err
	}
	expires := ""
	if t.ExpiresDate > 0 {
		expires = time.UnixMilli(t.ExpiresDate).UTC().Format(time.RFC3339)
	}
	now := s.now().UTC().Format(time.RFC3339)
	if _, err := s.DB.Exec(`INSERT INTO apple_subscriptions
		(original_transaction_id,account_id,sku,product_id,environment,status,expires_at,updated_at,created_at)
		VALUES(?,?,?,?,?,'active',?,?,?)
		ON CONFLICT(original_transaction_id) DO UPDATE SET account_id=excluded.account_id, sku=excluded.sku,
		 product_id=excluded.product_id, environment=excluded.environment, status='active',
		 expires_at=excluded.expires_at, updated_at=excluded.updated_at`,
		t.OriginalTransactionID, accountID, t.SKU, t.ProductID, t.Environment, expires, now, now); err != nil {
		return nil, err
	}
	if err := s.recordIAPTransaction(accountID, t); err != nil {
		return nil, err
	}
	return o, nil
}

// ValidateForGrant 校验「可发放」条件：未撤销、订阅未过期（一次性商品 expires_date_ms=0 不判过期）。
func (s *Service) ValidateForGrant(t *Transaction) error {
	if t.Revoked {
		return Err(CodeBadRequest, "交易已撤销（revoked），不能发放权益")
	}
	if t.ExpiresDate > 0 && !s.now().UTC().Before(time.UnixMilli(t.ExpiresDate)) {
		return Err(CodeBadRequest, "交易已过期（expiresDate 早于当前时间）")
	}
	return nil
}

// ApplyTransactionOnce /api/iap/verify 专用：同一 transaction_id 只发一次权益。
// 返回 duplicate=true 表示已处理过（不再发放，客户端可安全重试）。
func (s *Service) ApplyTransactionOnce(accountID string, t *Transaction) (*payment.Order, bool, error) {
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM iap_transactions WHERE transaction_id=?`, t.TransactionID).Scan(&n); err != nil {
		return nil, false, err
	}
	if n > 0 {
		return nil, true, nil
	}
	if err := s.ValidateForGrant(t); err != nil {
		return nil, false, err
	}
	o, err := s.ApplyTransaction(accountID, t)
	if err != nil {
		return nil, false, err
	}
	return o, false, nil
}

// recordIAPTransaction 交易账本（transaction_id 唯一；重复只忽略，不重复发权益）。
func (s *Service) recordIAPTransaction(accountID string, t *Transaction) error {
	raw, _ := json.Marshal(t)
	_, err := s.DB.Exec(`INSERT OR IGNORE INTO iap_transactions
		(transaction_id,original_transaction_id,account_id,product_id,sku,environment,
		 purchase_date_ms,expires_date_ms,verified,revoked,raw_json,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		t.TransactionID, t.OriginalTransactionID, accountID, t.ProductID, t.SKU, t.Environment,
		t.PurchaseDate, t.ExpiresDate, boolInt(t.Verified), boolInt(t.Revoked), string(raw),
		s.now().UTC().Format(time.RFC3339))
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

/* ---------- Notifications V2 ---------- */

// Notification 已解码通知。
type Notification struct {
	Type        string `json:"notification_type"`
	Subtype     string `json:"subtype"`
	BundleID    string `json:"bundle_id"`
	Environment string `json:"environment"`
	Transaction *Transaction
	Verified    bool
}

// VerifyNotification 校验 signedPayload（外层 JWS + data.signedTransactionInfo 内层 JWS）。
func (s *Service) verifyNotificationJWS(signedPayload string) (*Notification, error) {
	outer, err := parseJWS(signedPayload)
	if err != nil {
		return nil, err
	}
	verified := s.chainVerified(outer.certs)
	if !verified && !s.Cfg.AllowUnverified {
		if len(s.Cfg.RootPEM) == 0 {
			return nil, Err(CodeNotConfigured, "未配置 Apple 根证书；开发可用 APPLE_IAP_ALLOW_UNVERIFIED=1")
		}
		return nil, Err(CodeSignature, "通知证书链无法验证")
	}
	n := &Notification{Verified: verified}
	n.Type, _ = outer.payload["notificationType"].(string)
	n.Subtype, _ = outer.payload["subtype"].(string)
	n.BundleID, _ = outer.payload["bundleId"].(string)
	n.Environment, _ = outer.payload["environment"].(string)
	if n.BundleID != "" && n.BundleID != s.Cfg.BundleID {
		return nil, Err(CodeSignature, "通知 bundleId 不匹配: "+n.BundleID)
	}
	data, _ := outer.payload["data"].(map[string]any)
	if data != nil {
		if st, ok := data["signedTransactionInfo"].(string); ok && st != "" {
			// 内层交易同样验签（自洽 + claims）；生产同样要求根证书链
			t, err := s.VerifyTransaction(st)
			if err != nil {
				return nil, err
			}
			n.Transaction = t
		}
	}
	if n.Type == "" {
		return nil, Err(CodeBadRequest, "通知缺少 notificationType")
	}
	return n, nil
}

// ApplyNotification 处理通知：SUBSCRIBED/DID_RENEW 发权益；EXPIRED 停权益；REFUND/REVOKE 退款+停权益。
// 返回处理摘要（便于审计与 webhook 回执）。
func (s *Service) ApplyNotification(n *Notification) (map[string]any, error) {
	if n.Transaction == nil {
		return nil, Err(CodeBadRequest, "通知缺少交易信息")
	}
	orig := n.Transaction.OriginalTransactionID
	var accountID string
	_ = s.DB.QueryRow(`SELECT account_id FROM apple_subscriptions WHERE original_transaction_id=?`, orig).Scan(&accountID)

	res := map[string]any{"type": n.Type, "subtype": n.Subtype, "original_transaction_id": orig,
		"product_id": n.Transaction.ProductID, "verified": n.Verified}
	switch n.Type {
	case "SUBSCRIBED", "DID_RENEW", "OFFER_REDEEMED":
		if accountID == "" {
			// 首次订阅通知：没有账户映射时无法发放（客户端 verify 会先建立映射）
			res["status"] = "needs_identity"
			return res, nil
		}
		if _, err := s.ApplyTransaction(accountID, n.Transaction); err != nil {
			return nil, err
		}
		res["status"] = "granted"
	case "EXPIRED", "GRACE_PERIOD_EXPIRED":
		if accountID != "" {
			if err := s.Pay.DeactivateEntitlements(accountID, n.Transaction.SKU); err != nil {
				return nil, err
			}
			_, _ = s.DB.Exec(`UPDATE apple_subscriptions SET status='expired', updated_at=? WHERE original_transaction_id=?`,
				s.now().UTC().Format(time.RFC3339), orig)
		}
		res["status"] = "expired"
	case "REFUND", "REVOKE":
		if _, err := s.Pay.RefundByProviderRef("apple_iap", n.Transaction.TransactionID, "apple "+n.Type); err != nil {
			if code, _, ok := payment.AsErr(err); !ok || code != payment.CodeNotFound {
				return nil, err
			}
		}
		if accountID != "" {
			_ = s.Pay.DeactivateEntitlements(accountID, n.Transaction.SKU)
			_, _ = s.DB.Exec(`UPDATE apple_subscriptions SET status='refunded', updated_at=? WHERE original_transaction_id=?`,
				s.now().UTC().Format(time.RFC3339), orig)
		}
		res["status"] = "refunded"
	case "DID_CHANGE_RENEWAL_STATUS":
		res["status"] = "renewal_status_changed"
	default:
		res["status"] = "ignored"
	}
	return res, nil
}

/* ---------- 查询 ---------- */

// Subscription Apple 订阅状态（调试/后台用）。
func (s *Service) Subscription(originalTransactionID string) (map[string]any, error) {
	var accountID, sku, productID, env, status, expires, updated string
	err := s.DB.QueryRow(`SELECT account_id,sku,product_id,environment,status,expires_at,updated_at
		FROM apple_subscriptions WHERE original_transaction_id=?`, originalTransactionID).
		Scan(&accountID, &sku, &productID, &env, &status, &expires, &updated)
	if err == sql.ErrNoRows {
		return nil, Err("NOT_FOUND", "订阅不存在")
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"original_transaction_id": originalTransactionID, "account_id": accountID, "sku": sku,
		"product_id": productID, "environment": env, "status": status, "expires_at": expires, "updated_at": updated}, nil
}

// Products product_id → SKU 映射（客户端/后台展示）。
func (s *Service) Products() map[string]string {
	out := map[string]string{}
	for k, v := range s.Cfg.Products {
		out[k] = v
	}
	return out
}

// TrustMode 当前信任模式（strict | unverified-dev）。
func (s *Service) TrustMode() string {
	if len(s.Cfg.RootPEM) > 0 {
		return "strict"
	}
	if s.Cfg.AllowUnverified {
		return "unverified-dev"
	}
	return "not-configured"
}

var _ = fmt.Sprintf
