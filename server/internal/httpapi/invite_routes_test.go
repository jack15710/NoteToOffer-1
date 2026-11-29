package httpapi

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/admin2"
	"pivotpath/server/internal/commerce"
	"pivotpath/server/internal/config"
	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/invite"
	"pivotpath/server/internal/jobs"
	"pivotpath/server/internal/store"
)

func testServer(t *testing.T) (*Server, *sql.DB) {
	t.Helper()
	// 复制真实 config（server.json/public.json）到临时目录，避免测试写工作副本。
	tmp := t.TempDir()
	for _, f := range []string{"server.json", "public.json"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "config", f))
		if err != nil {
			t.Fatalf("读 config/%s: %v", f, err)
		}
		if err := os.WriteFile(filepath.Join(tmp, f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(tmp, "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join("..", "..", "config", "prompts"))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join("..", "..", "config", "prompts", e.Name()))
		if err != nil {
			t.Fatalf("读 config/prompts/%s: %v", e.Name(), err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "prompts", e.Name()), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := config.New(tmp)
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	configcatalog.Seed(st.DB)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_pay','pay@test.local',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	s := &Server{
		Cfg:          cfg,
		Store:        st,
		Commerce:     commerce.NewFromConfig(st.DB, cfg),
		Entitlements: entitlements.New(st.DB),
		Invite:       invite.New(st.DB),
		Jobs:         jobs.New(st.DB),
		Admin2:       admin2.New(st.DB),
		AdminToken:   "test-admin",
		mux:          http.NewServeMux(),
	}
	return s, st.DB
}

func setPayments(t *testing.T, db *sql.DB, on bool) {
	t.Helper()
	b, _ := json.Marshal(on)
	if _, err := db.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key='feature.payments'`,
		string(b), time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

func decodeEnvelope(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("响应不是 JSON：%v\n%s", err, rec.Body.String())
	}
	return m
}

// feature.payments=false → 403 PAYMENTS_DISABLED（不落 purchases）；true → mock 购买可用（不实际扣款）。
func TestPaymentsGateOnPurchaseMock(t *testing.T) {
	s, db := testServer(t)
	body := `{"sku":"std_monthly"}`

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/purchase/mock", strings.NewReader(body))
	s.handlePurchaseMock(rec, req, &account.Account{ID: "acc_pay"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("payments=false 状态码 = %d，期望 403（%s）", rec.Code, rec.Body.String())
	}
	if m := decodeEnvelope(t, rec); m["error_code"] != CodePaymentsDisabled {
		t.Fatalf("error_code = %v，期望 %s", m["error_code"], CodePaymentsDisabled)
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM purchases`).Scan(&n)
	if n != 0 {
		t.Fatalf("payments=false 仍写了 %d 条 purchases", n)
	}

	// payments=true：mock 购买可用（只写权益/订阅/账本，不实际扣款）。
	setPayments(t, db, true)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/purchase/mock", strings.NewReader(body))
	s.handlePurchaseMock(rec, req, &account.Account{ID: "acc_pay"})
	if rec.Code != http.StatusOK {
		t.Fatalf("payments=true 状态码 = %d，期望 200（%s）", rec.Code, rec.Body.String())
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM purchases`).Scan(&n)
	if n != 1 {
		t.Fatalf("payments=true purchases = %d，期望 1（mock 不扣款但留回执）", n)
	}
	var sku string
	_ = db.QueryRow(`SELECT sku FROM entitlements WHERE account_id='acc_pay'`).Scan(&sku)
	if sku != "std_monthly" {
		t.Fatalf("entitlement sku = %s，期望 std_monthly", sku)
	}
}

// 邀请兑换 HTTP 投影：tier=standard、expires_at、剩余天数、七项配额；重复兑换 already_active。
func TestInviteRedeemAndStatusHandler(t *testing.T) {
	s, db := testServer(t)
	acc := &account.Account{ID: "acc_pay"}
	codes, err := s.Invite.Generate("admin", 1, 0, 0, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/invite/redeem", strings.NewReader(`{"code":"`+codes[0].Code+`"}`))
	s.handleInviteRedeem(rec, req, acc)
	if rec.Code != http.StatusOK {
		t.Fatalf("兑换状态码 = %d（%s）", rec.Code, rec.Body.String())
	}
	var out struct {
		OK   bool `json:"ok"`
		Data struct {
			Tier          string         `json:"tier"`
			SKU           string         `json:"sku"`
			GrantDays     int            `json:"grant_days"`
			ExpiresAt     string         `json:"expires_at"`
			DaysRemaining int            `json:"days_remaining"`
			AlreadyActive bool           `json:"already_active"`
			Quotas        map[string]any `json:"quotas"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Data.Tier != "standard" || out.Data.SKU != "gray_invite_30d" {
		t.Fatalf("兑换响应 = %+v", out)
	}
	if out.Data.GrantDays != 30 || out.Data.DaysRemaining != 30 {
		t.Fatalf("天数 = %d / 剩余 = %d，期望 30/30", out.Data.GrantDays, out.Data.DaysRemaining)
	}
	if out.Data.ExpiresAt == "" {
		t.Fatal("缺 expires_at")
	}
	// r90：generate/align/diag/organize 读新默认基数 50；review/direction/coach 本用例显式设值。
	review, _ := out.Data.Quotas["review"].(map[string]any)
	if review == nil || int(review["limit"].(float64)) != 3 || int(review["remaining"].(float64)) != 3 {
		t.Fatalf("review 配额 = %+v，期望 limit/remaining=3（base free 0 + gray 3）", out.Data.Quotas["review"])
	}
	if int(out.Data.Quotas["generate"].(map[string]any)["limit"].(float64)) != 53 ||
		int(out.Data.Quotas["align"].(map[string]any)["limit"].(float64)) != 52 ||
		int(out.Data.Quotas["diag"].(map[string]any)["limit"].(float64)) != 51 ||
		int(out.Data.Quotas["direction"].(map[string]any)["limit"].(float64)) != 1 ||
		int(out.Data.Quotas["coach"].(map[string]any)["limit"].(float64)) != 10 || // 日上限仍 10（月叠加不影响日；本用例显式设 10）
		int(out.Data.Quotas["organize"].(map[string]any)["limit"].(float64)) != 51 {
		t.Fatalf("七项配额不符：%+v", out.Data.Quotas)
	}

	// 重复兑换：already_active=true（HTTP 200）。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/invite/redeem", strings.NewReader(`{"code":"`+codes[0].Code+`"}`))
	s.handleInviteRedeem(rec, req, acc)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"already_active":true`) {
		t.Fatalf("重复兑换 = %d（%s）", rec.Code, rec.Body.String())
	}

	// 状态端点：payments_enabled=false、invite.active=true、到期/剩余正确。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/invite/status", nil)
	s.handleInviteStatus(rec, req, acc)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, `"payments_enabled":false`) ||
		!strings.Contains(body, `"active":true`) || !strings.Contains(body, `"days_remaining":30`) {
		t.Fatalf("状态响应不符：%s", body)
	}

	// 过期后：invite.active=false、expired=true、tier 回 free。
	past := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	if _, err := db.Exec(`UPDATE entitlements SET expires_at=? WHERE account_id='acc_pay'`, past); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/invite/status", nil)
	s.handleInviteStatus(rec, req, acc)
	body := rec.Body.String()
	if !strings.Contains(body, `"expired":true`) || !strings.Contains(body, `"tier":"free"`) {
		t.Fatalf("到期状态不符：%s", body)
	}
}

// 付费墙公开配置：邀请模式投影（payments_enabled=false / invite_mode=true / gray_sku / 七项 SKU 仍保留）。
func TestPaywallConfigInviteMode(t *testing.T) {
	s, db := testServer(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/paywall/config", nil)
	s.handlePaywallConfig(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("paywall config = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{`"payments_enabled":false`, `"invite_mode":true`, `"v71_skus"`, `"id":"gray_invite"`, `"review":3`, `"kind":"one_off"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("paywall config 缺 %s：%s", want, body)
		}
	}
	setPayments(t, db, true)
	rec = httptest.NewRecorder()
	s.handlePaywallConfig(rec, httptest.NewRequest("GET", "/api/paywall/config", nil))
	if body := rec.Body.String(); !strings.Contains(body, `"payments_enabled":true`) || !strings.Contains(body, `"invite_mode":false`) {
		t.Fatalf("payments=true 投影不符：%s", body)
	}
}

// 边界：不删旧 entitlements/SKU——已有 mock 权益仍可读，且与邀请权益共存时 v71_tier 仍为 standard。
func TestExistingMockEntitlementStillReadable(t *testing.T) {
	s, db := testServer(t)
	acc := &account.Account{ID: "acc_pay"}
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES('ent_mock_old','acc_pay','std_monthly','mock',1,?,?)`, now.Add(10*24*time.Hour).Format(time.RFC3339), ts); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES('ent_inv_old','acc_pay','std_invite_30d','invite',1,?,?)`, now.Add(30*24*time.Hour).Format(time.RFC3339), ts); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.handleEntitlements(rec, httptest.NewRequest("GET", "/api/paywall/entitlements", nil), acc)
	if rec.Code != http.StatusOK {
		t.Fatalf("entitlements = %d（%s）", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"sku":"std_monthly"`, `"source":"mock"`, `"sku":"std_invite_30d"`, `"source":"invite"`, `"v71_tier":"standard"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("旧 mock 权益/邀请权益未同时可读，缺 %s：%s", want, body)
		}
	}
}

// r46b：管理员按 SKU/渠道生成邀请码；兑换按该 SKU 发放；列表带 SKU/渠道/批次。
func TestAdminInviteBySKUAndChannel(t *testing.T) {
	s, db := testServer(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/admin/invites",
		strings.NewReader(`{"count":1,"sku_id":"student_season","channel":"xhs","campaign":"fall","note":"校园渠道"}`))
	s.handleAdminInviteGenerate(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("generate: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		OK   bool `json:"ok"`
		Data struct {
			Codes []invite.Code `json:"codes"`
			Count int           `json:"count"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Data.Count != 1 || len(out.Data.Codes) != 1 {
		t.Fatalf("generate 响应=%s", rec.Body.String())
	}
	c := out.Data.Codes[0]
	if c.SKU != "student_season" || c.Channel != "xhs" || c.Campaign != "fall" || c.GrantDays != 90 {
		t.Fatalf("code 字段=%+v", c)
	}

	// 兑换：entitlements.sku=student_season，tier=standard，学生线 grant 可见。
	acc := &account.Account{ID: "acc_pay"}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/invite/redeem", strings.NewReader(`{"code":"`+c.Code+`"}`))
	s.handleInviteRedeem(rec, req, acc)
	if rec.Code != http.StatusOK {
		t.Fatalf("redeem: %d %s", rec.Code, rec.Body.String())
	}
	var rv struct {
		Data struct {
			SKU     string `json:"sku"`
			Tier    string `json:"tier"`
			Channel string `json:"channel"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &rv)
	if rv.Data.SKU != "student_season" || rv.Data.Tier != "standard" || rv.Data.Channel != "xhs" {
		t.Fatalf("redeem 响应=%s", rec.Body.String())
	}
	var sku string
	_ = db.QueryRow(`SELECT sku FROM entitlements WHERE account_id='acc_pay' AND source='invite'`).Scan(&sku)
	if sku != "student_season" {
		t.Fatalf("entitlements.sku=%q", sku)
	}

	// 列表带 SKU/渠道/批次。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/admin/invites?limit=10", nil)
	s.handleAdminInviteList(rec, req)
	if !strings.Contains(rec.Body.String(), `"sku_id":"student_season"`) ||
		!strings.Contains(rec.Body.String(), `"channel":"xhs"`) ||
		!strings.Contains(rec.Body.String(), `"campaign":"fall"`) {
		t.Fatalf("列表缺 SKU/channel/campaign: %s", rec.Body.String())
	}
}

// r49：批次 API + 按批次生成 + 后台表单字段。
func TestAdminInviteBatchesAPIAndForm(t *testing.T) {
	s, _ := testServer(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/admin/invite-batches",
		strings.NewReader(`{"name":"秋招-Reddit","sku_id":"std_monthly","actor":"qa"}`))
	s.handleAdminInviteBatchCreate(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("create batch: %d %s", rec.Code, rec.Body.String())
	}
	var cb struct {
		Data struct {
			Batch invite.Batch `json:"batch"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &cb)
	if cb.Data.Batch.ID == "" || cb.Data.Batch.SKU != "std_monthly" || cb.Data.Batch.Days != 30 {
		t.Fatalf("batch=%+v", cb.Data.Batch)
	}
	rec = httptest.NewRecorder()
	s.handleAdminInviteBatchList(rec, httptest.NewRequest("GET", "/api/admin/invite-batches", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "秋招-Reddit") {
		t.Fatalf("list batches: %d %s", rec.Code, rec.Body.String())
	}
	// 按批次生成：忽略手选 sku/days。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/admin/invites",
		strings.NewReader(`{"count":1,"batch_id":"`+cb.Data.Batch.ID+`","sku_id":"brag_monthly","days":999}`))
	s.handleAdminInviteGenerate(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"batch_id":"`+cb.Data.Batch.ID+`"`) ||
		!strings.Contains(rec.Body.String(), `"sku_id":"std_monthly"`) {
		t.Fatalf("generate in batch: %d %s", rec.Code, rec.Body.String())
	}
	// 后台页面：恢复 SKU 下拉；不再展示批次 UI。
	html := s.inviteCardHTML()
	for _, want := range []string{"批量生成", "sku_id"} {
		if !strings.Contains(html, want) {
			t.Fatalf("后台页面缺 %q", want)
		}
	}
	for _, forbid := range []string{"新建邀请批次", "邀请批次", "batch_id"} {
		if strings.Contains(html, forbid) {
			t.Fatalf("后台页面不应再出现批次 UI: %q", forbid)
		}
	}
}

// r49b：叠加后手机端 /api/invite/status 与 /api/home/status 立即显示新总额（不消费也显示）。
func TestInviteStackingVisibleInStatusEndpoints(t *testing.T) {
	s, db, _ := testV71Server(t)
	items := configcatalog.DefaultCatalogSKUs()
	items = append(items, configcatalog.CatalogSKU{
		ID: "std_review30", Name: "渠道30次", Kind: "subscription", Tier: "standard",
		Price: 0, Currency: "USD", PeriodDays: 30, Active: true, Grants: map[string]int{"review": 30},
	})
	raw, _ := json.Marshal(items)
	if _, err := db.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(raw), time.Now().UTC().Format(time.RFC3339), configcatalog.SKUsKey); err != nil {
		t.Fatal(err)
	}
	acc := &account.Account{ID: "acc_stack_http"}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES(?,?,?,?)`,
		acc.ID, "stack@test.local", now, now); err != nil {
		t.Fatal(err)
	}
	for _, sku := range []string{"std_monthly", "std_review30"} {
		codes, err := s.Invite.Generate("admin", 1, 0, 0, "", sku, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Invite.Redeem(acc.ID, codes[0].Code); err != nil {
			t.Fatal(err)
		}
	}
	rec := httptest.NewRecorder()
	s.handleInviteStatus(rec, httptest.NewRequest("GET", "/api/invite/status", nil), acc)
	if rec.Code != http.StatusOK {
		t.Fatalf("invite status: %d %s", rec.Code, rec.Body.String())
	}
	var ist struct {
		Data struct {
			Quotas map[string]struct {
				Limit int `json:"limit"`
			} `json:"quotas"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &ist)
	if ist.Data.Quotas["review"].Limit != 33 {
		t.Fatalf("invite/status review=%d，期望 33（%s）", ist.Data.Quotas["review"].Limit, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	s.handleHomeStatusV71(rec, httptest.NewRequest("GET", "/api/home/status", nil), acc)
	if rec.Code != http.StatusOK {
		t.Fatalf("home status: %d %s", rec.Code, rec.Body.String())
	}
	var hst struct {
		Data struct {
			ReviewQuota struct {
				Limits map[string]int `json:"limits"`
			} `json:"review_quota"`
			ReviewRemaining int `json:"review_remaining"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &hst)
	if hst.Data.ReviewQuota.Limits["month"] != 33 || hst.Data.ReviewRemaining != 33 {
		t.Fatalf("home/status review=%v remaining=%d，期望 33/33（%s）",
			hst.Data.ReviewQuota.Limits, hst.Data.ReviewRemaining, rec.Body.String())
	}
}
