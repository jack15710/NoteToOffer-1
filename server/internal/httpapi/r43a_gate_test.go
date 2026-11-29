package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"pivotpath/server/internal/entitlements"
)

// r43a P0：盘点闸只看权益月额度——不再要求 7 条/300 字/关键词命中/3 天冷却。

func setCfgJSON(t *testing.T, s *Server, key string, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.DB.Exec(`UPDATE config_items SET value_json=? WHERE key=?`, string(raw), key); err != nil {
		t.Fatal(err)
	}
}

func TestMiningGateReadyWithoutAnyRecords(t *testing.T) {
	s, db := testServer(t)
	var events int
	if err := db.QueryRow(`SELECT COUNT(*) FROM work_events WHERE account_id='acc_pay'`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 0 {
		t.Fatalf("前置条件：应 0 条记录，实际 %d", events)
	}
	g := s.v51MiningGate("acc_pay")
	if g["ready"] != true {
		t.Fatalf("0 条记录也应 ready（r43a 去掉 7 条/300 字/关键词/冷却）：%+v", g)
	}
	msg, _ := g["message"].(string)
	if !strings.Contains(msg, "本月剩余") || !strings.Contains(msg, "随时可盘点") {
		t.Fatalf("message 未改成“本月剩余 N 次，随时可盘点”：%q", msg)
	}
	if strings.Contains(msg, "再记") || strings.Contains(msg, "解锁盘点") {
		t.Fatalf("旧文案仍在：%q", msg)
	}
	// 旧字段保留（旧客户端非 Optional 解码），但恒 0。
	if g["need_notes"] != 0 || g["need_chars"] != 0 || g["cooldown_days"] != 0 {
		t.Fatalf("遗留字段应为 0：%+v", g)
	}
}

func TestMiningGateQuotaExhausted(t *testing.T) {
	s, _ := testServer(t)
	setCfgJSON(t, s, "quota.mining.per_month", 1)
	if _, err := s.Entitlements.Consume("acc_pay", entitlements.FeatureMining, "mine_test_1"); err != nil {
		t.Fatalf("Consume: %v", err)
	}
	g := s.v51MiningGate("acc_pay")
	if g["ready"] != false {
		t.Fatalf("额度用尽不应 ready：%+v", g)
	}
	msg, _ := g["message"].(string)
	if !strings.Contains(msg, "本月盘点次数已用完（1/1") {
		t.Fatalf("额度用尽文案不对：%q", msg)
	}
	if g["remaining"] != 0 {
		t.Fatalf("remaining = %v，期望 0", g["remaining"])
	}
}

func TestMiningGateDisabledByConfig(t *testing.T) {
	s, _ := testServer(t)
	setCfgJSON(t, s, "quota.mining.per_month", 0)
	g := s.v51MiningGate("acc_pay")
	if g["ready"] != false {
		t.Fatalf("limit=0 不应 ready：%+v", g)
	}
	if msg, _ := g["message"].(string); !strings.Contains(msg, "盘点当前未开放") {
		t.Fatalf("关闭态文案不对：%q", msg)
	}
}

// r43a P0：后台全局默认动作完成后回原页（AI 页 / 数据流页），只允许 /admin/ 前缀。

func postGlobalDefault(t *testing.T, s *Server, form url.Values, referer string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/admin/platform/flow/global-default", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+s.AdminToken)
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	rec := httptest.NewRecorder()
	s.handleWorkflowGlobalDefault(rec, req)
	return rec
}

func firstEnabledModel(t *testing.T, s *Server) string {
	t.Helper()
	s.ensureModelTables()
	var id string
	if err := s.Admin2.DB.QueryRow(`SELECT id FROM wf_models WHERE enabled=1 ORDER BY id LIMIT 1`).Scan(&id); err != nil {
		t.Fatalf("没有可用模型条目: %v", err)
	}
	return id
}

func TestGlobalDefaultReturnToHidden(t *testing.T) {
	s, _ := testServer(t)
	model := firstEnabledModel(t, s)

	form := url.Values{"model_id": {model}, "line": {"resume"}, "return_to": {"/admin/platform/ai"}}
	rec := postGlobalDefault(t, s, form, "")
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d，期望 302（%s）", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, "/admin/platform/ai?msg=") {
		t.Fatalf("return_to 未生效：Location=%q", loc)
	}
}

func TestGlobalDefaultReturnToReferer(t *testing.T) {
	s, _ := testServer(t)
	model := firstEnabledModel(t, s)

	form := url.Values{"model_id": {model}, "line": {"resume"}}
	rec := postGlobalDefault(t, s, form, "http://127.0.0.1:18080/admin/platform/flow?line=resume")
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d，期望 302", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, "/admin/platform/flow?line=resume&msg=") {
		t.Fatalf("Referer 回跳未生效：Location=%q", loc)
	}
}

func TestGlobalDefaultReturnToRejectsExternal(t *testing.T) {
	s, _ := testServer(t)
	model := firstEnabledModel(t, s)

	cases := []struct {
		name     string
		returnTo string
		referer  string
	}{
		{"absolute url", "https://evil.example/phish", ""},
		{"protocol relative", "//evil.example/admin/x", ""},
		{"non-admin path", "/api/admin/models", ""},
		{"dotdot", "/admin/../evil", ""},
		// Referer 只取 path：外站 Referer 的风险是“跳到非 admin 路径”，而不是 host
		// （Location 始终拼成站内相对路径，浏览器不会跳到外站）。
		{"external referer non-admin path", "", "https://evil.example/phish"},
	}
	for _, c := range cases {
		form := url.Values{"model_id": {model}, "line": {"resume"}}
		if c.returnTo != "" {
			form.Set("return_to", c.returnTo)
		}
		rec := postGlobalDefault(t, s, form, c.referer)
		if rec.Code != http.StatusFound {
			t.Fatalf("%s: status = %d，期望 302", c.name, rec.Code)
		}
		loc := rec.Header().Get("Location")
		if !strings.HasPrefix(loc, "/admin/platform/flow?line=resume&msg=") {
			t.Fatalf("%s: 恶意 return_to 未被拒绝，Location=%q", c.name, loc)
		}
	}
}
