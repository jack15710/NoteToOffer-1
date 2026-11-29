package account

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

// r70 注册闭环：发码限频/过期/错误次数、注册/占用、绑定保留资产、未验证登录拦截、密码策略。

func newAccountSvc(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return New(st.DB), st
}

func codeOf(t *testing.T, svc *Service, email, purpose string) string {
	t.Helper()
	res, err := svc.IssueEmailCode(email, purpose, nil, time.Now().UTC())
	if err != nil {
		t.Fatalf("IssueEmailCode: %v", err)
	}
	return res.Code
}

// codeAfterCooldown 把上次发码时间拨回 61 秒，模拟「重发」。
func codeAfterCooldown(t *testing.T, svc *Service, st *store.Store, email, purpose string) string {
	t.Helper()
	old := time.Now().UTC().Add(-61 * time.Second).Format(time.RFC3339)
	_, _ = st.DB.Exec(`UPDATE email_verifications SET created_at=? WHERE email=?`, old, strings.ToLower(email))
	return codeOf(t, svc, email, purpose)
}

func TestEmailCodeRateLimitExpiryAttemptsAndSingleUse(t *testing.T) {
	svc, st := newAccountSvc(t)
	email := "User@Example.com"

	res, err := svc.IssueEmailCode(email, PurposeRegister, func(to, subj, body string) error { return nil }, time.Now().UTC())
	if err != nil {
		t.Fatalf("首次发码: %v", err)
	}
	if !res.Sent || res.Delivery != "resend" || res.ExpiresIn != 600 || len(res.Code) != 6 {
		t.Fatalf("首次发码结果=%+v", res)
	}
	// 60 秒/邮箱限频。
	if _, err := svc.IssueEmailCode(email, PurposeRegister, nil, time.Now().UTC()); err == nil {
		t.Fatal("60 秒内重发应被限频")
	} else if code, _, _ := AsAPIErr(err); code != "RATE_LIMITED" {
		t.Fatalf("限频错误码=%s", code)
	}
	// 拨回 61 秒后可重发。
	old := time.Now().UTC().Add(-61 * time.Second).Format(time.RFC3339)
	if _, err := st.DB.Exec(`UPDATE email_verifications SET created_at=? WHERE email=?`, old, strings.ToLower(email)); err != nil {
		t.Fatal(err)
	}
	code := codeAfterCooldown(t, svc, st, email, PurposeRegister)

	// 错 5 次作废。
	for i := 0; i < 4; i++ {
		if err := svc.ConsumeEmailCode(email, PurposeRegister, "000000", time.Now().UTC()); err == nil {
			t.Fatal("错误验证码不应通过")
		}
	}
	_ = svc.ConsumeEmailCode(email, PurposeRegister, "000000", time.Now().UTC())
	if err := svc.ConsumeEmailCode(email, PurposeRegister, code, time.Now().UTC()); err == nil {
		t.Fatal("错满 5 次后正确码也应作废")
	}

	// 过期。
	code = codeAfterCooldown(t, svc, st, email, PurposeRegister)
	if _, err := st.DB.Exec(`UPDATE email_verifications SET expires_at=? WHERE email=?`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339), strings.ToLower(email)); err != nil {
		t.Fatal(err)
	}
	if err := svc.ConsumeEmailCode(email, PurposeRegister, code, time.Now().UTC()); err == nil {
		t.Fatal("过期验证码不应通过")
	} else if c, _, _ := AsAPIErr(err); c != "CODE_EXPIRED" {
		t.Fatalf("过期错误码=%s", c)
	}

	// 同一码只能用一次。
	code = codeAfterCooldown(t, svc, st, email, PurposeRegister)
	if err := svc.ConsumeEmailCode(email, PurposeRegister, code, time.Now().UTC()); err != nil {
		t.Fatalf("首次消费: %v", err)
	}
	if err := svc.ConsumeEmailCode(email, PurposeRegister, code, time.Now().UTC()); err == nil {
		t.Fatal("同一码不应能二次使用")
	}
}

func TestRegisterWithCodeAndTaken(t *testing.T) {
	svc, _ := newAccountSvc(t)
	email := "Alice@Example.com"
	code := codeOf(t, svc, email, PurposeRegister)
	acc, pair, err := svc.RegisterWithCode(email, code, "Alice_01", "Str0ngPass", "dev-1")
	if err != nil {
		t.Fatalf("RegisterWithCode: %v", err)
	}
	if acc.Username != "alice_01" || acc.Email != "alice@example.com" || !acc.EmailVerified() || pair == nil {
		t.Fatalf("注册结果: %+v pair=%+v", acc, pair)
	}
	if !VerifyPassword("Str0ngPass", acc.PassHash) {
		t.Fatal("密码哈希不可校验")
	}
	// 登录（大小写不敏感）。
	if _, _, err := svc.Login("ALICE@example.com", "Str0ngPass", "dev-1"); err != nil {
		t.Fatalf("登录: %v", err)
	}

	// 邮箱占用（大小写不敏感）——重复注册直接 409 语义。
	if _, _, err := svc.RegisterWithCode("ALICE@example.com", "123456", "other_user", "Str0ngPass", ""); err == nil {
		t.Fatal("重复邮箱应被拒")
	} else if c, _, _ := AsAPIErr(err); c != "EMAIL_TAKEN" {
		t.Fatalf("重复邮箱错误码=%s", c)
	}
	// 用户名占用。
	code2 := codeOf(t, svc, "bob@example.com", PurposeRegister)
	if _, _, err := svc.RegisterWithCode("bob@example.com", code2, "Alice_01", "Str0ngPass", ""); err == nil {
		t.Fatal("重复用户名应被拒")
	} else if c, _, _ := AsAPIErr(err); c != "USERNAME_TAKEN" {
		t.Fatalf("重复用户名错误码=%s", c)
	}
}

func TestBindPreservesAccountAndData(t *testing.T) {
	svc, st := newAccountSvc(t)
	acc, _, err := svc.LoginDevice("bind-device-123", "ios")
	if err != nil {
		t.Fatalf("LoginDevice: %v", err)
	}
	// 设备账号已有业务数据（面试场次）。
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := st.DB.Exec(`INSERT INTO interview_sessions(id,account_id,mode,type,state,created_at,updated_at)
		VALUES('iv_bind_keep',?,'live','standard','asking',?,?)`, acc.ID, now, now); err != nil {
		t.Fatal(err)
	}
	code := codeOf(t, svc, "bound@example.com", PurposeBind)
	updated, pair, err := svc.BindWithCode(acc.ID, "bound@example.com", code, "BoundUser", "Str0ngPass", "ios")
	if err != nil {
		t.Fatalf("BindWithCode: %v", err)
	}
	if updated.ID != acc.ID {
		t.Fatalf("绑定必须保留 account_id：%s → %s", acc.ID, updated.ID)
	}
	if updated.Username != "bounduser" || !updated.EmailVerified() || pair == nil {
		t.Fatalf("绑定后账号: %+v", updated)
	}
	var n int
	if err := st.DB.QueryRow(`SELECT COUNT(1) FROM interview_sessions WHERE id='iv_bind_keep' AND account_id=?`, acc.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("绑定后历史数据丢失: n=%d err=%v", n, err)
	}
	// 正式账号不能重复绑定。
	if _, _, err := svc.BindWithCode(acc.ID, "other@example.com", "123456", "otheruser", "Str0ngPass", ""); err == nil {
		t.Fatal("已绑定账号不应能再次绑定")
	}
}

func TestValidatePasswordPolicy(t *testing.T) {
	cases := []struct {
		pw string
		ok bool
	}{
		{"Str0ngPass", true}, {"Abcdef12", true},
		{"short1A", false},                 // 长度不足
		{"abcdef12", false},                // 无大写
		{"ABCDEF12", false},                // 无小写
		{"Abcdefgh", false},                // 无数字
		{"        ", false},                // 纯空白
		{"Abc def12", true},                // 允许空格（只要含三类）
		{strings.Repeat("Aa1", 50), false}, // 超长
	}
	for _, c := range cases {
		if got := ValidatePassword(c.pw); got != c.ok {
			t.Fatalf("ValidatePassword(%q)=%v，期望 %v", c.pw, got, c.ok)
		}
	}
}

func TestUsernameRulesAndAvailability(t *testing.T) {
	svc, _ := newAccountSvc(t)
	for _, bad := range []string{"ab", "a b c", "用户123", "has-dash", strings.Repeat("a", 25)} {
		if ValidateUsername(bad) {
			t.Fatalf("非法用户名通过了: %q", bad)
		}
	}
	if !ValidateUsername("Alice_01") {
		t.Fatal("合法用户名未通过")
	}
	if ok, reason := svc.UsernameAvailable("free_name"); !ok || reason != "" {
		t.Fatalf("未占用用户名应可用: %v %s", ok, reason)
	}
	if ok, reason := svc.UsernameAvailable("ab"); ok || reason != "invalid" {
		t.Fatalf("非法用户名 reason=%s", reason)
	}
	code := codeOf(t, svc, "carol@example.com", PurposeRegister)
	if _, _, err := svc.RegisterWithCode("carol@example.com", code, "Carol_01", "Str0ngPass", ""); err != nil {
		t.Fatal(err)
	}
	if ok, reason := svc.UsernameAvailable("carol_01"); ok || reason != "taken" {
		t.Fatalf("已占用用户名应不可用: %v %s", ok, reason)
	}
}

func TestLoginRejectsUnverifiedEmail(t *testing.T) {
	svc, st := newAccountSvc(t)
	code := codeOf(t, svc, "dave@example.com", PurposeRegister)
	acc, _, err := svc.RegisterWithCode("dave@example.com", code, "Dave_01", "Str0ngPass", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE accounts SET email_verified_at='' WHERE id=?`, acc.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Login("dave@example.com", "Str0ngPass", ""); err == nil {
		t.Fatal("未验证账号登录应被拒")
	} else if c, _, _ := AsAPIErr(err); c != "EMAIL_NOT_VERIFIED" {
		t.Fatalf("未验证登录错误码=%s", c)
	}
	// 仍可重发验证码（账号存在）。
	if _, err := svc.IssueEmailCode("dave@example.com", PurposeRegister, nil, time.Now().Add(time.Minute)); err != nil {
		t.Fatalf("未验证账号应允许重发码: %v", err)
	}
}

func TestEmailCodeLogDeliveryWithoutMailer(t *testing.T) {
	svc, _ := newAccountSvc(t)
	res, err := svc.IssueEmailCode("log@example.com", PurposeRegister, nil, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if res.Sent || res.Delivery != "log" || len(res.Code) != 6 {
		t.Fatalf("未配置邮件通道应 sent=false/delivery=log: %+v", res)
	}
	if fmt.Sprint(res.ExpiresIn) != "600" {
		t.Fatalf("expires_in=%d", res.ExpiresIn)
	}
}
