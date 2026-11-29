package httpapi

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/config"
	"pivotpath/server/internal/store"
)

// r70 注册闭环 HTTP 契约：send-code / register / bind / check-username / login 未验证拦截 + 业务闸。

func newAuthHTTPServer(t *testing.T) (*Server, *sql.DB) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "auth_http.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg, err := config.New(filepath.Join("..", "..", "config"))
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	s := &Server{
		Cfg: cfg, Store: st, Accounts: account.New(st.DB), AdminToken: "test",
		mux: http.NewServeMux(),
	}
	s.routesAuth()
	s.routesResumeV71()
	return s, st.DB
}

type authEnvelope struct {
	OK        bool            `json:"ok"`
	Data      json.RawMessage `json:"data"`
	ErrorCode string          `json:"error_code"`
	Message   string          `json:"message"`
}

func authDo(t *testing.T, s *Server, ip, method, path string, body any, token string) (int, authEnvelope) {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = ip + ":12345"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, req)
	var env authEnvelope
	_ = json.Unmarshal(w.Body.Bytes(), &env)
	return w.Code, env
}

func (e authEnvelope) data(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(e.Data, &m); err != nil {
		t.Fatalf("data 不是对象: %v (%s)", err, string(e.Data))
	}
	return m
}

func TestAuthSendCodeHTTPLimits(t *testing.T) {
	s, _ := newAuthHTTPServer(t)
	// 首个：未配置 Resend → sent=false + delivery=log + 600s。
	code, env := authDo(t, s, "198.51.100.1", http.MethodPost, "/api/auth/email/send-code",
		map[string]string{"email": "one@example.com", "purpose": "register"}, "")
	if code != http.StatusOK || !env.OK {
		t.Fatalf("send-code status=%d env=%+v", code, env)
	}
	d := env.data(t)
	if d["sent"] != false || d["delivery"] != "log" || d["expires_in"] != float64(600) {
		t.Fatalf("send-code 返回 = %+v", d)
	}
	// 同邮箱 60 秒限频。
	if code, env = authDo(t, s, "198.51.100.1", http.MethodPost, "/api/auth/email/send-code",
		map[string]string{"email": "one@example.com", "purpose": "register"}, ""); code != http.StatusTooManyRequests || env.ErrorCode != CodeRateLimited {
		t.Fatalf("同邮箱重发应 429，实际 %d %s", code, env.ErrorCode)
	}
	// 单 IP 每小时 20 次（上面的两次已占 2 个额度，这里用新 IP 跑满 20）。
	ip := "198.51.100.9"
	for i := 0; i < 20; i++ {
		code, env = authDo(t, s, ip, http.MethodPost, "/api/auth/email/send-code",
			map[string]string{"email": "bulk" + string(rune('a'+i)) + "@example.com", "purpose": "register"}, "")
		if code != http.StatusOK {
			t.Fatalf("第 %d 次应成功，实际 %d %s", i+1, code, env.ErrorCode)
		}
	}
	if code, env = authDo(t, s, ip, http.MethodPost, "/api/auth/email/send-code",
		map[string]string{"email": "overflow@example.com", "purpose": "register"}, ""); code != http.StatusTooManyRequests || env.ErrorCode != CodeRateLimited {
		t.Fatalf("单 IP 第 21 次应 429，实际 %d %s", code, env.ErrorCode)
	}
}

func TestAuthRegisterLoginAndVerificationGateHTTP(t *testing.T) {
	s, db := newAuthHTTPServer(t)
	ip := "198.51.100.20"
	res, err := s.Accounts.IssueEmailCode("new@example.com", account.PurposeRegister, nil, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	// 弱密码反例：无大写。
	if code, env := authDo(t, s, ip, http.MethodPost, "/api/auth/register", map[string]string{
		"email": "new@example.com", "code": res.Code, "username": "new_user", "password": "weakpass1", "device": "d1",
	}, ""); code != http.StatusBadRequest || env.ErrorCode != CodePasswordWeak {
		t.Fatalf("弱密码应 400 PASSWORD_WEAK，实际 %d %s", code, env.ErrorCode)
	}
	// 注册成功（201）。
	status, env := authDo(t, s, ip, http.MethodPost, "/api/auth/register", map[string]string{
		"email": "new@example.com", "code": res.Code, "username": "New_User", "password": "Str0ngPass", "device": "d1",
	}, "")
	if status != http.StatusCreated || !env.OK {
		t.Fatalf("注册 status=%d env=%+v", status, env)
	}
	d := env.data(t)
	acct := d["account"].(map[string]any)
	if acct["username"] != "new_user" || acct["email_verified"] != true || acct["needs_verification"] != false {
		t.Fatalf("注册账号视图=%+v", acct)
	}
	tokens := d["tokens"].(map[string]any)
	access, _ := tokens["access_token"].(string)
	if access == "" {
		t.Fatal("注册未返回 tokens.access_token")
	}
	// 用户名已被占用。
	if got, env := authDo(t, s, ip, http.MethodGet, "/api/auth/check-username?u=NEW_USER", nil, ""); got != http.StatusOK || !env.OK {
		t.Fatalf("check-username status=%d", got)
	} else {
		cd := env.data(t)
		if cd["available"] != false || cd["reason"] != "taken" {
			t.Fatalf("已占用用户名返回=%+v", cd)
		}
	}
	// 邮箱重复注册 409。
	res2, _ := s.Accounts.IssueEmailCode("second@example.com", account.PurposeRegister, nil, time.Now().UTC())
	if code, env := authDo(t, s, ip, http.MethodPost, "/api/auth/register", map[string]string{
		"email": "NEW@example.com", "code": res2.Code, "username": "third_user", "password": "Str0ngPass",
	}, ""); code != http.StatusConflict || env.ErrorCode != CodeEmailTaken {
		t.Fatalf("重复邮箱应 409，实际 %d %s", code, env.ErrorCode)
	}
	// 用户名重复 409（新邮箱新码）。
	if _, err := db.Exec(`UPDATE email_verifications SET created_at=? WHERE email='second@example.com'`,
		time.Now().UTC().Add(-2*time.Minute).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	res3, err := s.Accounts.IssueEmailCode("second@example.com", account.PurposeRegister, nil, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if code, env := authDo(t, s, ip, http.MethodPost, "/api/auth/register", map[string]string{
		"email": "second@example.com", "code": res3.Code, "username": "new_user", "password": "Str0ngPass",
	}, ""); code != http.StatusConflict || env.ErrorCode != CodeUsernameTaken {
		t.Fatalf("重复用户名应 409，实际 %d %s", code, env.ErrorCode)
	}
	// 登录成功。
	if code, _ := authDo(t, s, ip, http.MethodPost, "/api/auth/login",
		map[string]string{"email": "new@example.com", "password": "Str0ngPass"}, ""); code != http.StatusOK {
		t.Fatalf("登录应成功，实际 %d", code)
	}
	// 业务闸：未验证时评审接口 403 EMAIL_NOT_VERIFIED（真实路由中间件）。
	if _, err := db.Exec(`UPDATE accounts SET email_verified_at='' WHERE email='new@example.com'`); err != nil {
		t.Fatal(err)
	}
	if code, env := authDo(t, s, ip, http.MethodPost, "/api/resume/reviews", map[string]any{}, access); code != http.StatusForbidden || env.ErrorCode != CodeEmailNotVerified {
		t.Fatalf("未验证业务接口应 403 EMAIL_NOT_VERIFIED，实际 %d %s", code, env.ErrorCode)
	}
	// 未验证登录 403。
	if code, env := authDo(t, s, ip, http.MethodPost, "/api/auth/login",
		map[string]string{"email": "new@example.com", "password": "Str0ngPass"}, ""); code != http.StatusForbidden || env.ErrorCode != CodeEmailNotVerified {
		t.Fatalf("未验证登录应 403，实际 %d %s", code, env.ErrorCode)
	}
}

// r130 缺陷 1：Authenticate 必须带回 username/email_verified_at——已验证邮箱账号不能
// 因为中间件读不到 email_verified_at 被 requireVerifiedAuth 误判 403。
func TestVerifiedEmailAccountPassesReviewGateHTTP(t *testing.T) {
	s, _ := newAuthHTTPServer(t)
	ip := "198.51.100.21"
	res, err := s.Accounts.IssueEmailCode("verified@example.com", account.PurposeRegister, nil, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	status, env := authDo(t, s, ip, http.MethodPost, "/api/auth/register", map[string]string{
		"email": "verified@example.com", "code": res.Code, "username": "Verified_User",
		"password": "Str0ngPass", "device": "verified-device",
	}, "")
	if status != http.StatusCreated || !env.OK {
		t.Fatalf("注册 status=%d env=%+v", status, env)
	}
	access := env.data(t)["tokens"].(map[string]any)["access_token"].(string)

	// /api/me 走 requireAuth → Authenticate：用户名与验证时间都必须被带出来。
	status, env = authDo(t, s, ip, http.MethodGet, "/api/me", nil, access)
	if status != http.StatusOK || !env.OK {
		t.Fatalf("/api/me status=%d env=%+v", status, env)
	}
	me := env.data(t)
	if me["username"] != "verified_user" || me["email_verified"] != true || me["email_verified_at"] == "" {
		t.Fatalf("Authenticate 字段缺失：%+v", me)
	}

	// 已验证邮箱账号通过评审创建的前置检查（空 body 应在 handler 里得到 400，而不是 403）。
	status, env = authDo(t, s, ip, http.MethodPost, "/api/resume/reviews", map[string]any{}, access)
	if status == http.StatusForbidden && env.ErrorCode == CodeEmailNotVerified {
		t.Fatalf("已验证账号被 EMAIL_NOT_VERIFIED 拦截：%d %s", status, env.ErrorCode)
	}
	if status != http.StatusBadRequest || env.ErrorCode != CodeValidationFailed {
		t.Fatalf("评审创建前置检查应放行到 handler（400 target_role 必填），实际 %d %s", status, env.ErrorCode)
	}
}

// r130 缺陷 2：注册/设备账号首次创建赠 1 次快速对齐；重复登录不叠加。
func TestSignupGrantsOneAlignHTTP(t *testing.T) {
	s, _ := newAuthHTTPServer(t)
	ip := "198.51.100.22"

	// 邮箱注册。
	res, err := s.Accounts.IssueEmailCode("grant@example.com", account.PurposeRegister, nil, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	status, env := authDo(t, s, ip, http.MethodPost, "/api/auth/register", map[string]string{
		"email": "grant@example.com", "code": res.Code, "username": "Grant_User",
		"password": "Str0ngPass", "device": "grant-device",
	}, "")
	if status != http.StatusCreated || !env.OK {
		t.Fatalf("注册 status=%d env=%+v", status, env)
	}
	access := env.data(t)["tokens"].(map[string]any)["access_token"].(string)
	assertPromoAlign(t, s, ip, access, 1, "signup")

	// 同一账号重复登录不叠加。
	status, env = authDo(t, s, ip, http.MethodPost, "/api/auth/login",
		map[string]string{"email": "grant@example.com", "password": "Str0ngPass"}, "")
	if status != http.StatusOK || !env.OK {
		t.Fatalf("登录 status=%d env=%+v", status, env)
	}
	access2 := env.data(t)["tokens"].(map[string]any)["access_token"].(string)
	assertPromoAlign(t, s, ip, access2, 1, "signup")

	// 设备账号首次创建同样赠 1 次；重复 device 登录不叠加。
	status, env = authDo(t, s, ip, http.MethodPost, "/api/auth/device", map[string]string{
		"device_id": "grant-http-device-1", "device": "ios",
	}, "")
	if status != http.StatusOK || !env.OK {
		t.Fatalf("device 登录 status=%d env=%+v", status, env)
	}
	devAccess := env.data(t)["tokens"].(map[string]any)["access_token"].(string)
	assertPromoAlign(t, s, ip, devAccess, 1, "signup")

	status, env = authDo(t, s, ip, http.MethodPost, "/api/auth/device", map[string]string{
		"device_id": "grant-http-device-1", "device": "ios",
	}, "")
	if status != http.StatusOK || !env.OK {
		t.Fatalf("device 重复登录 status=%d env=%+v", status, env)
	}
	devAccess2 := env.data(t)["tokens"].(map[string]any)["access_token"].(string)
	assertPromoAlign(t, s, ip, devAccess2, 1, "signup")
}

func assertPromoAlign(t *testing.T, s *Server, ip, access string, want int, wantSource string) {
	t.Helper()
	status, env := authDo(t, s, ip, http.MethodGet, "/api/promo/me", nil, access)
	if status != http.StatusOK || !env.OK {
		t.Fatalf("/api/promo/me status=%d env=%+v", status, env)
	}
	data := env.data(t)
	credits, _ := data["credits"].(map[string]any)
	if got := credits["align"]; got != float64(want) {
		t.Fatalf("credits.align=%v, want %d; data=%+v", got, want, data)
	}
	grants, _ := data["grants"].([]any)
	found := false
	for _, g := range grants {
		m, _ := g.(map[string]any)
		if m["source"] == wantSource && m["type"] == "align" && m["amount"] == float64(1) {
			found = true
		}
	}
	if !found {
		t.Fatalf("未找到 source=%s 的 align=1 流水: %+v", wantSource, grants)
	}
}

// r130 缺陷 3：TURNSTILE_SECRET 配置后，注册/登录缺少 cf_token 必须 403 TURNSTILE_FAILED；
// 未配置时放行（本地开发）。
func TestAuthTurnstileGateHTTP(t *testing.T) {
	t.Setenv("TURNSTILE_SECRET", "test-turnstile-secret")
	s, _ := newAuthHTTPServer(t)
	ip := "198.51.100.23"

	status, env := authDo(t, s, ip, http.MethodPost, "/api/auth/register", map[string]string{
		"email": "turnstile@example.com", "code": "123456", "username": "Turnstile_User",
		"password": "Str0ngPass",
	}, "")
	if status != http.StatusForbidden || env.ErrorCode != "TURNSTILE_FAILED" {
		t.Fatalf("register 缺 cf_token 应 403 TURNSTILE_FAILED，实际 %d %s", status, env.ErrorCode)
	}
	status, env = authDo(t, s, ip, http.MethodPost, "/api/auth/login",
		map[string]string{"email": "turnstile@example.com", "password": "Str0ngPass"}, "")
	if status != http.StatusForbidden || env.ErrorCode != "TURNSTILE_FAILED" {
		t.Fatalf("login 缺 cf_token 应 403 TURNSTILE_FAILED，实际 %d %s", status, env.ErrorCode)
	}

	// 未配置 secret：放行（不要求 token）。现有注册/登录测试也覆盖了此分支。
	t.Setenv("TURNSTILE_SECRET", "")
	if !verifyTurnstile("", "") {
		t.Fatal("TURNSTILE_SECRET 未配置时应放行")
	}
}

func TestAuthBindHTTPKeepsAccount(t *testing.T) {
	s, db := newAuthHTTPServer(t)
	ip := "198.51.100.30"
	acc, pair, err := s.Accounts.LoginDevice("bind-http-device", "ios")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO interview_sessions(id,account_id,mode,type,state,created_at,updated_at)
		VALUES('iv_bind_http',?,'live','standard','asking',?,?)`, acc.ID, now, now); err != nil {
		t.Fatal(err)
	}
	res, err := s.Accounts.IssueEmailCode("upgraded@example.com", account.PurposeBind, nil, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	status, env := authDo(t, s, ip, http.MethodPost, "/api/auth/bind", map[string]string{
		"email": "upgraded@example.com", "code": res.Code, "username": "Upgraded_1", "password": "Str0ngPass",
	}, pair.AccessToken)
	if status != http.StatusOK || !env.OK {
		t.Fatalf("绑定 status=%d env=%+v", status, env)
	}
	d := env.data(t)
	acct := d["account"].(map[string]any)
	if acct["id"] != acc.ID || acct["username"] != "upgraded_1" || acct["email_verified"] != true ||
		acct["is_device"] != false {
		t.Fatalf("绑定后账号=%+v（应保留原 id 并升级）", acct)
	}
	tokens := d["tokens"].(map[string]any)
	newAccess, _ := tokens["access_token"].(string)
	// 用新 token 访问 /api/me，历史数据还在。
	if code, _ := authDo(t, s, ip, http.MethodGet, "/api/me", nil, newAccess); code != http.StatusOK {
		t.Fatalf("新 token 访问 /api/me 失败: %d", code)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(1) FROM interview_sessions WHERE id='iv_bind_http' AND account_id=?`, acc.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("绑定后历史数据丢失 n=%d err=%v", n, err)
	}
}
