package student

import (
	"strings"
	"testing"
	"time"
)

func TestVerificationDomainRules(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "acc_v")

	for _, bad := range []string{"a@gmail.com", "b@qq.com", "c@outlook.com", "not-an-email"} {
		if _, err := svc.StartVerification("acc_v", bad); err == nil {
			t.Fatalf("公共邮箱/非法邮箱应拒绝: %s", bad)
		}
	}
	out, err := svc.StartVerification("acc_v", "Student@Demo.EDU")
	if err != nil {
		t.Fatalf("学校邮箱应放行: %v", err)
	}
	if out["domain"] != "demo.edu" {
		t.Fatalf("域名归一错误: %v", out["domain"])
	}
	if _, err := svc.StartVerification("acc_v", "x@example.com"); err == nil {
		t.Fatal("非 .edu/未登记域名应拒绝")
	}
	if _, err := svc.StartVerification("acc_v", "x@cs.stanford.edu"); err != nil {
		t.Fatalf(".edu 子域应放行: %v", err)
	}
}

func TestVerificationConfirmFlow(t *testing.T) {
	svc, st := newSvc(t, map[string]any{"student.verify.required_for_discount": false})
	seedSchool(t, st)
	onboard(t, svc, "acc_c")
	if got := svc.VerificationInfo("acc_c").Level; got != 0 {
		t.Fatalf("初始等级应为 0: %d", got)
	}
	if _, err := svc.StartVerification("acc_c", "stu@demo.edu"); err != nil {
		t.Fatal(err)
	}
	// 从库里拿 code 不可行（只存 hash）；用 DevVerifyCode 模式重开
	svc.DevVerifyCode = true
	out, err := svc.StartVerification("acc_c", "stu@demo.edu")
	if err != nil {
		t.Fatal(err)
	}
	code, _ := out["debug_code"].(string)
	if len(code) != 6 {
		t.Fatalf("验证码应为 6 位: %q", code)
	}
	if _, err := svc.ConfirmVerification("acc_c", "stu@demo.edu", "000000"); err == nil || !strings.Contains(err.Error(), "不正确") {
		t.Fatalf("错误验证码应拒绝: %v", err)
	}
	stt, err := svc.ConfirmVerification("acc_c", "stu@demo.edu", code)
	if err != nil {
		t.Fatalf("正确验证码应通过: %v", err)
	}
	if stt.Level != 1 || stt.VerifiedEmail != "stu@demo.edu" {
		t.Fatalf("验证后等级/邮箱错误: %+v", stt)
	}
	// 重复确认幂等
	stt2, err := svc.ConfirmVerification("acc_c", "stu@demo.edu", code)
	if err != nil || stt2.Level != 1 {
		t.Fatalf("重复确认应幂等: %v %+v", err, stt2)
	}
}

func TestVerificationExpiryAndAttempts(t *testing.T) {
	svc, st := newSvc(t, nil)
	seedSchool(t, st)
	onboard(t, svc, "acc_e")
	svc.DevVerifyCode = true
	out, _ := svc.StartVerification("acc_e", "e@demo.edu")
	id, _ := out["verification_id"].(string)
	// 手动把过期时间改成过去
	past := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	if _, err := st.DB.Exec(`UPDATE student_verifications SET expires_at=? WHERE id=?`, past, id); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConfirmVerification("acc_e", "e@demo.edu", "123456"); err == nil {
		t.Fatal("过期验证码应拒绝")
	}
	// 次数上限
	out2, _ := svc.StartVerification("acc_e", "e@demo.edu")
	id2, _ := out2["verification_id"].(string)
	if _, err := st.DB.Exec(`UPDATE student_verifications SET attempts=5 WHERE id=?`, id2); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ConfirmVerification("acc_e", "e@demo.edu", "123456"); err == nil {
		t.Fatal("超过 5 次应拒绝")
	}
}
