package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/account"
)

func TestDeleteMeInvalidatesTokenDeletesDataAndAudits(t *testing.T) {
	s, db := testServer(t)
	s.Accounts = account.New(db)
	s.routesV45()
	acc, pair, err := s.Accounts.LoginDevice("dev_delete_r70", "iPhone")
	if err != nil {
		t.Fatalf("LoginDevice: %v", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,created_at)
		VALUES('ver_delete_r70',?,'','original','',0,'delete me','hash',?)`, acc.ID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO email_verifications(email,code_hash,purpose,expires_at,attempts,created_at,consumed_at)
		VALUES(?,'hash','register',?,0,?,'')`, acc.Email, now, now); err != nil {
		t.Fatal(err)
	}
	call := func(method, path string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
		s.mux.ServeHTTP(rec, req)
		return rec
	}
	// 删除前可先导出（客户端确认 sheet 同款入口）。
	if rec := call(http.MethodGet, "/api/me/export/all"); rec.Code != http.StatusOK {
		t.Fatalf("export before delete = %d: %s", rec.Code, rec.Body.String())
	}
	rec := call(http.MethodDelete, "/api/me")
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/me = %d: %s", rec.Code, rec.Body.String())
	}
	data := decodeEnvelope(t, rec)["data"].(map[string]any)
	if data["deleted"] != true || data["backup_retention_days"] != float64(30) {
		t.Fatalf("delete response = %v", data)
	}
	// token 立即失效（sessions 随账号级联删除）。
	if got, err := s.Accounts.Authenticate(pair.AccessToken); err == nil || got != nil {
		t.Fatalf("删除后 token 仍有效: %+v", got)
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM accounts WHERE id=?`, acc.ID).Scan(&n)
	if n != 0 {
		t.Fatalf("accounts 残留 %d", n)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE account_id=?`, acc.ID).Scan(&n)
	if n != 0 {
		t.Fatalf("resume_history 残留 %d", n)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE account_id=?`, acc.ID).Scan(&n)
	if n != 0 {
		t.Fatalf("sessions 残留 %d", n)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM email_verifications WHERE email=?`, acc.Email).Scan(&n)
	if n != 0 {
		t.Fatalf("email_verifications 残留 %d（删号后不应留邮箱验证码）", n)
	}
	// 审计只有 account id + 时间，不含个人信息。
	var adminID, action, target, before, after, created string
	if err := db.QueryRow(`SELECT admin_id,action,target,before_json,after_json,created_at
		FROM admin_audit WHERE action='account_delete' AND target=? ORDER BY id DESC LIMIT 1`, acc.ID).
		Scan(&adminID, &action, &target, &before, &after, &created); err != nil {
		t.Fatalf("缺 account_delete 审计: %v", err)
	}
	if adminID != "account-self" || action != "account_delete" || target != acc.ID || created == "" {
		t.Fatalf("audit = %s/%s/%s/%s", adminID, action, target, created)
	}
	if before != "" || after != "" {
		t.Fatalf("audit 不应含个人信息: before=%q after=%q", before, after)
	}
	if strings.Contains(target, "@") {
		t.Fatalf("audit target 不应含邮箱: %s", target)
	}
}
