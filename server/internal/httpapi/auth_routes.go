// 认证路由组：注册/登录/刷新/登出/SIWA/我。
package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"pivotpath/server/internal/account"
)

/* ---------- 简易限流（auth 端点防刷；各桶 20 次/IP/分钟：register=注册/SIWA · session=登录/刷新 ·
   device=设备直连 · bind=绑邮箱，v3.9.6 后两桶独立——长走查/恶意刷注册不株连设备直连） ---------- */

type rateLimiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

var authRL = &rateLimiter{hits: map[string][]time.Time{}}

func (rl *rateLimiter) allow(bucket, ip string) bool {
	return rl.allowWindow(bucket, ip, 20, time.Minute)
}

// allowWindow 可配置窗口/上限的限流（r70：发码单 IP 每小时 20 次）。
func (rl *rateLimiter) allowWindow(bucket, ip string, max int, window time.Duration) bool {
	key := bucket + "|" + ip
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-window)
	list := rl.hits[key]
	kept := list[:0]
	for _, t := range list {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= max {
		rl.hits[key] = kept
		return false
	}
	rl.hits[key] = append(kept, now)
	return true
}

func clientIP(r *http.Request) string {
	// 反代场景信任 X-Forwarded-For 第一跳（单机部署直连时为 RemoteAddr）
	if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
		return strings.TrimSpace(strings.Split(xf, ",")[0])
	}
	i := strings.LastIndex(r.RemoteAddr, ":")
	if i > 0 {
		return r.RemoteAddr[:i]
	}
	return r.RemoteAddr
}

/* ---------- 路由注册（router.go routes() 调用） ---------- */

func (s *Server) routesAuth() {
	m := s.mux
	// r70 注册闭环：先验证邮箱（send-code → register）再设用户名+强密码；绑定复用同一套。
	m.HandleFunc("POST /api/auth/email/send-code", s.handleAuthSendCode)
	m.HandleFunc("GET /api/auth/check-username", s.handleAuthCheckUsername)
	m.HandleFunc("POST /api/auth/register", s.handleRegister)
	m.HandleFunc("POST /api/auth/login", s.handleLogin)
	m.HandleFunc("POST /api/auth/device", s.handleAuthDevice)
	m.HandleFunc("DELETE /api/account", s.requireAuth(s.handleAccountDelete)) // r126 合规：App 内删除账号
	m.HandleFunc("GET /api/promo/me", s.requireAuth(s.handlePromoMe))
	m.HandleFunc("POST /api/public/quick-check", s.handlePublicQuickCheck)     // r129 匿名快检（规则，不落库）
	m.HandleFunc("GET /api/public/role-keywords/{slug}", s.handleRoleKeywords) // r129 程序化 SEO 数据
	m.HandleFunc("POST /api/admin/role-keywords/rebuild", s.requireAdmin(s.handleRoleKeywordsRebuild))
	m.HandleFunc("GET /api/resume/reviews/{id}/units", s.requireAuth(s.handleReviewUnits))
	m.HandleFunc("POST /api/promo/code/redeem", s.requireAuth(s.handlePromoRedeem))
	m.HandleFunc("POST /api/promo/claim/post", s.requireAuth(s.handlePromoClaim))
	m.HandleFunc("GET /api/admin/promo/claims", s.requireAdmin(s.handlePromoClaimsAdmin))
	m.HandleFunc("POST /api/admin/promo/claims/{id}/review", s.requireAdmin(s.handlePromoClaimReview)) // v3.9.6：设备号直连（注册后置：首启免注册）
	m.HandleFunc("POST /api/auth/bind", s.requireAuth(s.handleBindEmail))                              // v3.9.6：设备号账户绑邮箱升级
	m.HandleFunc("POST /api/auth/refresh", s.handleRefresh)
	m.HandleFunc("POST /api/auth/logout", s.requireAuth(s.handleLogout))
	m.HandleFunc("POST /api/auth/apple", s.handleApple)
	m.HandleFunc("GET /api/me", s.requireAuth(s.handleMe))
	m.HandleFunc("GET /api/auth/me", s.requireAuth(s.handleMe)) // 兼容别名（老客户端 AppState 用的路径）
}

// requireAuth Bearer 认证中间件
func (s *Server) requireAuth(next func(w http.ResponseWriter, r *http.Request, acc *account.Account)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := bearerToken(r)
		if tok == "" {
			WriteErr(w, http.StatusUnauthorized, CodeUnauthorized, "请先登录")
			return
		}
		acc, err := s.Accounts.Authenticate(tok)
		if err != nil {
			writeAccountErr(w, err)
			return
		}
		setReqLogAcc(r, acc) // v5.0：请求日志带账号
		next(w, r, acc)
	}
}

// requireVerifiedAuth r70：未验证邮箱的正式账号拒绝业务动作（评审/生成/导出）。
// 设备号/SIWA 账号（pass_hash 为空）不受影响——注册后置产品形态不能因此断流。
func (s *Server) requireVerifiedAuth(next func(w http.ResponseWriter, r *http.Request, acc *account.Account)) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request, acc *account.Account) {
		if acc.NeedsEmailVerification() {
			WriteErr(w, http.StatusForbidden, CodeEmailNotVerified, "请先完成邮箱验证后再使用该功能（可在登录页重发验证码）")
			return
		}
		next(w, r, acc)
	})
}

// requireAuthOrDevice 软鉴权（v3.9.12 付费墙前动线）：有 token 验 token；无 token/失效
// → X-Device-ID（缺省按来源 IP 生成稳定匿名号）静默建号放行，token 对经 X-PP-Set-Tokens
// 响应头下发（客户端收到即存，后续请求复用同一账号）。
// 纪律：仅用于付费墙前的体验动线（深挖/今日/面试免费场）；用户资产与支付类接口仍走 requireAuth。
func (s *Server) requireAuthOrDevice(next func(w http.ResponseWriter, r *http.Request, acc *account.Account)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if tok := bearerToken(r); tok != "" {
			acc, err := s.Accounts.Authenticate(tok)
			if err == nil {
				setReqLogAcc(r, acc) // v5.0：请求日志带账号
				next(w, r, acc)
				return
			}
			// token 失效不拒绝：落入设备号轨道（注册后置产品形态，动线永不断）
		}
		if !authRL.allow("device", clientIP(r)) {
			WriteErr(w, http.StatusTooManyRequests, CodeRateLimited, "操作太频繁，稍后再试")
			return
		}
		devID := sanitizeDeviceID(r.Header.Get("X-Device-ID"), clientIP(r))
		acc, pair, created, err := s.Accounts.LoginDeviceWithStatus(devID, "ios-device")
		if err != nil {
			writeAccountErr(w, err)
			return
		}
		if created {
			s.grantSignupAlign(acc.ID) // r130：软鉴权静默建号时赠 1 次（仅首次创建）
		}
		if b, err := json.Marshal(pair); err == nil {
			w.Header().Set("X-PP-Set-Tokens", string(b))
		}
		setReqLogAcc(r, acc) // v5.0：请求日志带账号
		next(w, r, acc)
	}
}

// sanitizeDeviceID 匿名设备号清洗：非 [A-Za-z0-9_-] 一律换 '-'，保底 8-64 位（deviceIDRe 对齐）。
func sanitizeDeviceID(raw, fallbackIP string) string {
	clean := func(in string) string {
		var b []byte
		for i := 0; i < len(in) && len(b) < 64; i++ {
			c := in[i]
			switch {
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
				b = append(b, c)
			default:
				b = append(b, '-')
			}
		}
		return string(b)
	}
	if id := clean(raw); len(id) >= 8 {
		return id
	}
	if id := clean("anon-" + fallbackIP); len(id) >= 8 {
		return id
	}
	return "anon-device-fallback"
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

func writeAccountErr(w http.ResponseWriter, err error) {
	if code, msg, ok := account.AsAPIErr(err); ok {
		status := map[string]int{
			"EMAIL_INVALID": 400, "PASSWORD_WEAK": 400, "EMAIL_TAKEN": 409,
			"UNAUTHORIZED": 401, "TOKEN_EXPIRED": 401, "SIWA_INVALID": 401,
			"ACCOUNT_BANNED": 403, "INTERNAL": 500,
			"DEVICE_INVALID": 400, "ALREADY_BOUND": 400, // v3.9.6：设备直连/绑定邮箱
			// r70 注册闭环
			"EMAIL_NOT_VERIFIED": 403, "USERNAME_TAKEN": 409, "USERNAME_INVALID": 400,
			"CODE_INVALID": 400, "CODE_EXPIRED": 400, "RATE_LIMITED": 429,
		}[code]
		if status == 0 {
			status = 400
		}
		WriteErr(w, status, code, msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了，请稍后再试")
}

/* ---------- handlers ---------- */

type authReq struct {
	Email         string `json:"email"`
	Password      string `json:"password"`
	Code          string `json:"code"`     // r70：邮箱验证码
	Username      string `json:"username"` // r70：用户名
	RefreshToken  string `json:"refresh_token"`
	IdentityToken string `json:"identity_token"`
	Device        string `json:"device"`
	DeviceID      string `json:"device_id"` // v3.9.6：设备号直连（/api/auth/device）
	CFToken       string `json:"cf_token"`  // r130：Turnstile token（配置 secret 时必填）
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !authRL.allow("register", clientIP(r)) {
		WriteErr(w, http.StatusTooManyRequests, CodeRateLimited, "操作太频繁，稍后再试")
		return
	}
	var req authReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	if !verifyTurnstile(req.CFToken, turnstileClientIP(r)) {
		WriteErr(w, http.StatusForbidden, "TURNSTILE_FAILED", "人机校验失败，请重试")
		return
	}
	acc, pair, err := s.Accounts.RegisterWithCode(req.Email, req.Code, req.Username, req.Password, req.Device)
	if err != nil {
		writeAccountErr(w, err)
		return
	}
	s.grantSignupAlign(acc.ID) // r130：注册赠 1 次快速对齐（幂等）
	WriteJSON(w, http.StatusCreated, map[string]any{
		"account": accountView(acc),
		"tokens":  pair,
	})
}

// handleAuthSendCode 发送邮箱验证码（注册/绑定共用；60s/邮箱 + 单 IP 20 次/小时）。
func (s *Server) handleAuthSendCode(w http.ResponseWriter, r *http.Request) {
	if !authRL.allowWindow("emailcode", clientIP(r), 20, time.Hour) {
		WriteErr(w, http.StatusTooManyRequests, CodeRateLimited, "验证码发送太频繁，请稍后再试")
		return
	}
	var req struct {
		Email   string `json:"email"`
		Purpose string `json:"purpose"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	if req.Purpose != account.PurposeRegister && req.Purpose != account.PurposeBind {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "purpose 只支持 register / bind")
		return
	}
	res, err := s.Accounts.IssueEmailCode(req.Email, req.Purpose, s.AuthMailer, time.Now().UTC())
	if err != nil {
		writeAccountErr(w, err)
		return
	}
	out := map[string]any{
		"ok": true, "sent": res.Sent, "delivery": res.Delivery, "expires_in": res.ExpiresIn,
	}
	// 开发便利：AUTH_VERIFY_DEV=1 且未配置邮件通道时回 debug_code（生产禁止开启）。
	if os.Getenv("AUTH_VERIFY_DEV") == "1" && !res.Sent {
		out["debug_code"] = res.Code
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleAuthCheckUsername 用户名实时可用性（公开；只回 available/reason，不泄露账号信息）。
func (s *Server) handleAuthCheckUsername(w http.ResponseWriter, r *http.Request) {
	available, reason := s.Accounts.UsernameAvailable(r.URL.Query().Get("u"))
	WriteJSON(w, http.StatusOK, map[string]any{"available": available, "reason": reason})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !authRL.allow("session", clientIP(r)) {
		WriteErr(w, http.StatusTooManyRequests, CodeRateLimited, "操作太频繁，稍后再试")
		return
	}
	var req authReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	if !verifyTurnstile(req.CFToken, turnstileClientIP(r)) {
		WriteErr(w, http.StatusForbidden, "TURNSTILE_FAILED", "人机校验失败，请重试")
		return
	}
	acc, pair, err := s.Accounts.Login(req.Email, req.Password, req.Device)
	if err != nil {
		writeAccountErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"account": accountView(acc),
		"tokens":  pair,
	})
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if !authRL.allow("session", clientIP(r)) {
		WriteErr(w, http.StatusTooManyRequests, CodeRateLimited, "操作太频繁，稍后再试")
		return
	}
	var req authReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	if req.RefreshToken == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 refresh_token")
		return
	}
	pair, err := s.Accounts.Refresh(req.RefreshToken, req.Device)
	if err != nil {
		writeAccountErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"tokens": pair})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, _ *account.Account) {
	_ = s.Accounts.Logout(bearerToken(r))
	WriteJSON(w, http.StatusOK, nil)
}

// handleAuthDevice 设备号直连（v3.9.6）：device_id 找号或建号 → 签发 token 对。
// 注册后置产品形态：首启免注册直进主界面，注册/登录只发生在「我的」页或付费墙之后。
func (s *Server) handleAuthDevice(w http.ResponseWriter, r *http.Request) {
	if !authRL.allow("device", clientIP(r)) { // v3.9.6：设备直连独立限流桶（注册族桶被长套件耗尽时不受株连）
		WriteErr(w, http.StatusTooManyRequests, CodeRateLimited, "操作太频繁，稍后再试")
		return
	}
	var req authReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	if req.Device == "" {
		req.Device = "ios-device"
	}
	acc, pair, created, err := s.Accounts.LoginDeviceWithStatus(req.DeviceID, req.Device)
	if err != nil {
		writeAccountErr(w, err)
		return
	}
	if created {
		s.grantSignupAlign(acc.ID) // r130：设备账号首次创建同样赠 1 次（重复登录不叠加）
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"account": accountView(acc),
		"tokens":  pair,
	})
}

// handleBindEmail 设备号账户绑邮箱（r70：先验证码再设用户名+强密码）：
// 原地升级为正式账号（同 account_id，资产全保留），返回新 token 对。
func (s *Server) handleBindEmail(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if !authRL.allow("bind", clientIP(r)) { // v3.9.6：绑邮箱独立限流桶
		WriteErr(w, http.StatusTooManyRequests, CodeRateLimited, "操作太频繁，稍后再试")
		return
	}
	var req authReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	updated, pair, err := s.Accounts.BindWithCode(acc.ID, req.Email, req.Code, req.Username, req.Password, req.Device)
	if err != nil {
		writeAccountErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"account": accountView(updated),
		"tokens":  pair,
	})
}

// handleApple Sign in with Apple。
// 真实验签（Apple JWKS + ES256）接入前一律 501——绝不接受未验签的凭据。
func (s *Server) handleApple(w http.ResponseWriter, r *http.Request) {
	if !authRL.allow("register", clientIP(r)) {
		WriteErr(w, http.StatusTooManyRequests, CodeRateLimited, "操作太频繁，稍后再试")
		return
	}
	var req authReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	if req.IdentityToken == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 identity_token")
		return
	}
	_ = req.Device
	WriteErr(w, http.StatusNotImplemented, CodeSIWAUnverified, "SIWA 真实验签未接入——暂不可用 Apple 登录")
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	WriteJSON(w, http.StatusOK, accountView(acc))
}

/* ---------- 视图 ---------- */

func accountView(a *account.Account) map[string]any {
	return map[string]any{
		"id":                 a.ID,
		"email":              a.Email,
		"username":           a.Username,
		"display_name":       a.DisplayName,
		"has_password":       a.PassHash != "",
		"siwa_linked":        a.SIWASub != "",
		"email_verified":     a.EmailVerified(),
		"email_verified_at":  a.EmailVerifiedAt,
		"needs_verification": a.NeedsEmailVerification(),
		"is_device":          a.DeviceID != "" && a.PassHash == "", // v3.9.6：本机账户（未绑邮箱）
		"created_at":         a.CreatedAt,
	}
}
