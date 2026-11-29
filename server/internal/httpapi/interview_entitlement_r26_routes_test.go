package httpapi

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/interview"
	"pivotpath/server/internal/qbank"
	"pivotpath/server/internal/tts"
)

// r26：面试权益 HTTP 层验收（quota 字段 / 改 SKU 下一次开面生效 / 报告 seat）。
func ivR26Server(t *testing.T) (*Server, *sql.DB) {
	t.Helper()
	s, db := testServer(t)
	s.Entitlements = entitlements.New(db)
	bank := qbank.New(db)
	if n, err := bank.ImportSeeds("../../config/qbank_seeds"); err != nil || n == 0 {
		t.Fatalf("导入题库种子: n=%d err=%v", n, err)
	}
	s.IV = interview.New(db, s.Cfg, nil, bank, tts.New(db, s.Cfg), nil, t.TempDir())
	ts := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO directions(id,account_id,title,role_family,status,origin,created_at)
		VALUES('dir_r26','acc_pay','Backend Engineer','backend','active','manual',?)`, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_two','two@test.local',?,?)
		ON CONFLICT DO NOTHING`, ts, ts); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct{ id, acc, hash string }{{"ver_r26", "acc_pay", "h_r26"}, {"ver_two", "acc_two", "h_two"}} {
		if _, err := db.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,position,direction_id,created_at)
			VALUES(?,?,'','upload','',1,'简历正文',?,'Backend Engineer','dir_r26',?)`, row.id, row.acc, row.hash, ts); err != nil {
			t.Fatal(err)
		}
	}
	return s, db
}

func decodeIVBox(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	env := decodeEnvelope(t, rec)
	data, _ := env["data"].(map[string]any)
	if data == nil {
		t.Fatalf("响应缺 data：%s", rec.Body.String())
	}
	return data
}

func TestInterviewQuotaRouteR26(t *testing.T) {
	s, db := ivR26Server(t)
	now := time.Now().UTC()
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES('ent_r26_std','acc_pay','std_monthly','test',1,?,?)`,
		now.Add(30*24*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	// 1) 名额端点：SKU grants 优先（不是免费 1+1）。
	rec := httptest.NewRecorder()
	s.handleInterviewQuota(rec, httptest.NewRequest(http.MethodGet, "/api/interview/quota", nil), &account.Account{ID: "acc_pay"})
	if rec.Code != http.StatusOK {
		t.Fatalf("quota 状态码 = %d：%s", rec.Code, rec.Body.String())
	}
	q := decodeIVBox(t, rec)
	if q["source"] != "sku" || q["sku"] != "std_monthly" {
		t.Fatalf("quota source/sku = %v/%v，期望 sku/std_monthly", q["source"], q["sku"])
	}
	ent, _ := q["entitlement"].(map[string]any)
	full, _ := ent["full"].(map[string]any)
	quick, _ := ent["quick"].(map[string]any)
	if full["limit"] != float64(2) || quick["limit"] != float64(2) {
		t.Fatalf("quota 权益 = full %v quick %v，期望 2/2", full["limit"], quick["limit"])
	}
	// 2) 开面开始即扣：remaining 0，返回 quota/entitlement 字段。
	body := `{"mode":"live","type":"standard","resume_id":"ver_r26","resume_version_id":"ver_r26","seat":"ruth"}`
	rec = httptest.NewRecorder()
	s.handleIVCreate(rec, httptest.NewRequest(http.MethodPost, "/api/interview/sessions", strings.NewReader(body)), &account.Account{ID: "acc_pay"})
	if rec.Code != http.StatusOK {
		t.Fatalf("Create 状态码 = %d：%s", rec.Code, rec.Body.String())
	}
	box := decodeIVBox(t, rec)
	ent2, _ := box["entitlement"].(map[string]any)
	full2, _ := ent2["full"].(map[string]any)
	if full2["remaining"] != float64(0) {
		t.Fatalf("Create 返回 remaining = %v，期望 0（开始即扣）", full2["remaining"])
	}
	sess, _ := box["session"].(map[string]any)
	if sess["main_interviewer"] != "Ruth · 守门人" {
		t.Fatalf("session.main_interviewer = %v", sess["main_interviewer"])
	}
	// 3) 第二次开面：SKU 额度用尽，不回退免费。
	rec = httptest.NewRecorder()
	s.handleIVCreate(rec, httptest.NewRequest(http.MethodPost, "/api/interview/sessions", strings.NewReader(body)), &account.Account{ID: "acc_pay"})
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("第二次 Create 状态码 = %d，期望 429：%s", rec.Code, rec.Body.String())
	}
	// 4) 后台把 std_monthly.interview_full 改成 2 → 下一次开面按新配置（热更）。
	items := loadCatalog(t, db)
	for i := range items {
		if items[i].ID == "std_monthly" {
			items[i].Grants["interview_full"] = 2
		}
	}
	raw, _ := json.Marshal(items)
	if _, err := db.Exec(`UPDATE config_items SET value_json=? WHERE key='catalog.skus'`, string(raw)); err != nil {
		t.Fatal(err)
	}
	// 改配置后未开面前：limit 2、remaining 1（已用 1）。
	rec = httptest.NewRecorder()
	s.handleInterviewQuota(rec, httptest.NewRequest(http.MethodGet, "/api/interview/quota", nil), &account.Account{ID: "acc_pay"})
	q2 := decodeIVBox(t, rec)
	entBefore, _ := q2["entitlement"].(map[string]any)
	fullBefore, _ := entBefore["full"].(map[string]any)
	if fullBefore["limit"] != float64(4) || fullBefore["remaining"] != float64(2) {
		t.Fatalf("改 SKU 后未开面 = limit %v remaining %v，期望 4/2", fullBefore["limit"], fullBefore["remaining"])
	}
	rec = httptest.NewRecorder()
	s.handleIVCreate(rec, httptest.NewRequest(http.MethodPost, "/api/interview/sessions", strings.NewReader(body)), &account.Account{ID: "acc_pay"})
	if rec.Code != http.StatusOK {
		t.Fatalf("改 SKU 后 Create 状态码 = %d，期望 200：%s", rec.Code, rec.Body.String())
	}
	box = decodeIVBox(t, rec)
	ent3, _ := box["entitlement"].(map[string]any)
	full3, _ := ent3["full"].(map[string]any)
	if full3["limit"] != float64(4) || full3["remaining"] != float64(0) {
		t.Fatalf("改 SKU 后开面 = limit %v remaining %v，期望 4/0", full3["limit"], full3["remaining"])
	}
}

func loadCatalog(t *testing.T, db *sql.DB) []configcatalog.CatalogSKU {
	t.Helper()
	return configcatalog.LoadCatalogSKUs(db)
}

// TestInterviewQuickPackAndReportSeatR26：快面不消耗包；报告/历史带主面试官。
func TestInterviewQuickPackAndReportSeatR26(t *testing.T) {
	s, _ := ivR26Server(t)
	// 免费账号 acc_two 买 1 场面试包。
	if err := s.Entitlements.AddPackCredit("acc_two", "interview_pack", 1, "buy_r26_pack", "test"); err != nil {
		t.Fatal(err)
	}
	body := `{"mode":"live","type":"standard","resume_id":"ver_two","resume_version_id":"ver_two","seat":"vera"}`
	rec := httptest.NewRecorder()
	s.handleIVCreate(rec, httptest.NewRequest(http.MethodPost, "/api/interview/sessions", strings.NewReader(body)), &account.Account{ID: "acc_two"})
	if rec.Code != http.StatusOK {
		t.Fatalf("Create 状态码 = %d：%s", rec.Code, rec.Body.String())
	}
	box := decodeIVBox(t, rec)
	ent, _ := box["entitlement"].(map[string]any)
	if ent["pack_left"] != float64(0) {
		t.Fatalf("完整面试后包剩余 = %v，期望 0", ent["pack_left"])
	}
	full, _ := ent["full"].(map[string]any)
	// r90：免费终身额度默认 50 场（×2 units = 100）。
	if full["remaining"] != float64(100) {
		t.Fatalf("包扣减不应消耗免费完整面试，剩余 = %v", full["remaining"])
	}
	sess, _ := box["session"].(map[string]any)
	sid, _ := sess["id"].(string)
	if sess["main_interviewer"] != "Vera · 测谎仪" {
		t.Fatalf("主面试官 = %v", sess["main_interviewer"])
	}
	// 快面：不消耗包（包已 0，仍可开）。
	qbody := `{"mode":"quick","type":"mini","position":"Backend Engineer","seat":"sterling"}`
	rec = httptest.NewRecorder()
	s.handleIVCreate(rec, httptest.NewRequest(http.MethodPost, "/api/interview/sessions", strings.NewReader(qbody)), &account.Account{ID: "acc_two"})
	if rec.Code != http.StatusOK {
		t.Fatalf("快面 Create 状态码 = %d：%s", rec.Code, rec.Body.String())
	}
	qbox := decodeIVBox(t, rec)
	qent, _ := qbox["entitlement"].(map[string]any)
	if qent["pack_left"] != float64(0) {
		t.Fatalf("快面后包剩余 = %v，期望不变 0", qent["pack_left"])
	}
	// 报告：主面试官字段。
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/interview/sessions/"+sid+"/finish", nil)
	req.SetPathValue("sid", sid)
	s.handleIVFinish(rec, req, &account.Account{ID: "acc_two"})
	if rec.Code != http.StatusOK {
		t.Fatalf("Finish 状态码 = %d：%s", rec.Code, rec.Body.String())
	}
	rep := decodeIVBox(t, rec)
	if rep["main_interviewer"] != "Vera · 测谎仪" {
		t.Fatalf("报告 main_interviewer = %v", rep["main_interviewer"])
	}
	// 历史列表（List 行）带 seat/main_interviewer。
	list, err := s.IV.List("acc_two", "", "")
	if err != nil || len(list) == 0 {
		t.Fatalf("List: %v len=%d", err, len(list))
	}
	if list[0]["main_interviewer"] != "Sterling · 最终 Boss" {
		t.Fatalf("最近一场（快面）主面试官 = %v", list[0]["main_interviewer"])
	}
}
