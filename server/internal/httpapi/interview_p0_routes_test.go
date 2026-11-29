package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/interview"
	"pivotpath/server/internal/qbank"
	"pivotpath/server/internal/resume"
	"pivotpath/server/internal/tts"
)

// v7.1 r25（IV-P0-02 / IV-P1-05 / IV-P1-07）：路由层验证「绑定岗位/方向」端点与 Create 4xx。
func TestHistoryDirectionEndpointR25(t *testing.T) {
	s, db := testServer(t)
	s.Resume = resume.New(db, nil, s.Cfg, t.TempDir())
	ts := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO directions(id,account_id,title,role_family,status,origin,created_at)
		VALUES('dir_be','acc_pay','Backend Engineer','backend','active','manual',?)`, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,created_at)
		VALUES('ver_up','acc_pay','','upload','',0,'UPLOAD','h1',?)`, ts); err != nil {
		t.Fatal(err)
	}
	// 只绑岗位（同名方向自动补 direction_id）。
	body := `{"position":"Backend Engineer"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/resume/history/ver_up/direction", strings.NewReader(body))
	req.SetPathValue("id", "ver_up")
	s.handleHistoryDirectionSet(rec, req, &account.Account{ID: "acc_pay"})
	if rec.Code != http.StatusOK {
		t.Fatalf("绑定岗位状态码 = %d：%s", rec.Code, rec.Body.String())
	}
	var pos, dir string
	_ = db.QueryRow(`SELECT position, direction_id FROM resume_history WHERE id='ver_up'`).Scan(&pos, &dir)
	if pos != "Backend Engineer" || dir != "dir_be" {
		t.Fatalf("绑定结果 position=%q direction=%q", pos, dir)
	}
	// 跨账号：同一版本用他人账号绑定 → 404（不泄露存在性）。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/resume/history/ver_up/direction", strings.NewReader(`{"position":"Hack"}`))
	req.SetPathValue("id", "ver_up")
	s.handleHistoryDirectionSet(rec, req, &account.Account{ID: "acc_other"})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("跨账号绑定状态码 = %d，期望 404：%s", rec.Code, rec.Body.String())
	}
	// 空参数 → 422 VALIDATION_FAILED（输入校验，非账号问题）。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/resume/history/ver_up/direction", strings.NewReader(`{}`))
	req.SetPathValue("id", "ver_up")
	s.handleHistoryDirectionSet(rec, req, &account.Account{ID: "acc_pay"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("空参数状态码 = %d，期望 422：%s", rec.Code, rec.Body.String())
	}
}

// Create 4xx 路由映射：未绑定岗位的版本返回 400 BAD_REQUEST（不是 500/静默成功）。
func TestIVCreateUnboundResumeRoute400(t *testing.T) {
	s, db := testServer(t)
	bank := qbank.New(db)
	s.IV = interview.New(db, s.Cfg, nil, bank, tts.New(db, s.Cfg), nil, t.TempDir())
	ts := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,created_at)
		VALUES('ver_unbound','acc_pay','','upload','',0,'UPLOAD','h1',?)`, ts); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/interview/sessions",
		strings.NewReader(`{"mode":"live","type":"standard","resume_id":"ver_unbound"}`))
	s.handleIVCreate(rec, req, &account.Account{ID: "acc_pay"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("Create 状态码 = %d，期望 400：%s", rec.Code, rec.Body.String())
	}
	env := decodeEnvelope(t, rec)
	if code, _ := env["error_code"].(string); code != "BAD_REQUEST" {
		t.Fatalf("错误 code = %q，期望 BAD_REQUEST：%s", code, rec.Body.String())
	}
}
