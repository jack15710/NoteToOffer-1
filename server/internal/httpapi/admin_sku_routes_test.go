package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// r20：Admin SKU 目录 API —— 列表/新建/更新/归档/预览 + admin_audit + 付费墙立即生效。
func TestAdminSKURoutesCRUDAndPaywallHot(t *testing.T) {
	s, db := testServer(t)
	s.routesAdminSKUs()

	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		var rbody *strings.Reader
		if body == "" {
			rbody = strings.NewReader("")
		} else {
			rbody = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, rbody)
		req.Header.Set("Authorization", "Bearer test-admin")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec
	}

	// GET 列表：11 个默认 SKU，source=config_items。
	rec := call("GET", "/api/admin/skus", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/admin/skus = %d（%s）", rec.Code, rec.Body.String())
	}
	var list struct {
		OK   bool `json:"ok"`
		Data struct {
			Count  int    `json:"count"`
			Source string `json:"source"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if !list.OK || list.Data.Count != 11 || list.Data.Source != "config_items" {
		t.Fatalf("列表 = %+v", list)
	}

	// POST 新建 one_off。
	createBody := `{"id":"promo_review","name":"促销评审包","kind":"one_off","tier":"pack","price":4.99,"currency":"USD","period_days":0,"store_product_id":"com.pivotpath.promo.review","active":true,"sort":95,"grants":{"review":1},"actor":"qa"}`
	rec = call("POST", "/api/admin/skus", createBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/admin/skus = %d（%s）", rec.Code, rec.Body.String())
	}
	// PUT 改价。
	rec = call("PUT", "/api/admin/skus/promo_review", `{"price":2.99,"grants":{"review":3},"actor":"qa"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d（%s）", rec.Code, rec.Body.String())
	}

	// 热更关键字段：store_product_id / currency / sort / active 也必须从后台写进统一目录。
	rec = call("PUT", "/api/admin/skus/promo_review", `{"store_product_id":"com.pivotpath.promo.review.v2","currency":"USD","sort":7,"active":true,"actor":"qa"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT store/sort = %d（%s）", rec.Code, rec.Body.String())
	}
	// 付费墙立即读新目录（不用重启/发版）。
	rec = httptest.NewRecorder()
	s.handlePaywallConfig(rec, httptest.NewRequest("GET", "/api/paywall/config", nil))
	body := rec.Body.String()
	for _, want := range []string{`"id":"promo_review"`, `"price":"$2.99"`, `"review":3`, `"kind":"one_off"`, `"store_product_id":"com.pivotpath.promo.review.v2"`, `"currency":"USD"`, `"sort":7`, `"active":true`} {
		if !strings.Contains(body, want) {
			t.Fatalf("paywall 未立即反映目录改动，缺 %s", want)
		}
	}
	// active=false：付费墙不展示，但历史目录行仍保留（不删）。
	rec = call("PUT", "/api/admin/skus/promo_review", `{"active":false,"actor":"qa"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT active=false = %d（%s）", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handlePaywallConfig(rec, httptest.NewRequest("GET", "/api/paywall/config", nil))
	if strings.Contains(rec.Body.String(), `"id":"promo_review"`) {
		t.Fatal("active=false 的 SKU 仍出现在付费墙")
	}
	// 恢复 active，后续 archive 测试继续。
	if rec := call("PUT", "/api/admin/skus/promo_review", `{"active":true,"actor":"qa"}`); rec.Code != http.StatusOK {
		t.Fatalf("恢复 active = %d（%s）", rec.Code, rec.Body.String())
	}

	// 冲突/非法 → 400。
	if rec := call("POST", "/api/admin/skus", `{"id":"std_monthly","name":"重复","kind":"one_off","tier":"pack","price":1,"grants":{"review":1}}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("重复 id 状态 = %d，期望 400（%s）", rec.Code, rec.Body.String())
	}
	if rec := call("POST", "/api/admin/skus", `{"id":"bad","name":"非法","kind":"coupon","tier":"pack","price":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 kind 状态 = %d，期望 400", rec.Code)
	}

	// 预览（不落库）：返回 v71_skus。
	rec = call("POST", "/api/admin/skus/preview", `{"skus":[]}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"v71_skus"`) {
		t.Fatalf("preview = %d（%s）", rec.Code, rec.Body.String())
	}

	// 归档：付费墙不再出现、购买拒绝。
	if rec := call("POST", "/api/admin/skus/promo_review/archive", `{"actor":"qa","note":"测试"}`); rec.Code != http.StatusOK {
		t.Fatalf("archive = %d（%s）", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	s.handlePaywallConfig(rec, httptest.NewRequest("GET", "/api/paywall/config", nil))
	if strings.Contains(rec.Body.String(), `"id":"promo_review"`) {
		t.Fatal("归档 SKU 仍出现在付费墙")
	}

	// admin_audit：create/update/archive 各至少一条。
	for _, action := range []string{"sku_create", "sku_update", "sku_archive"} {
		var n int
		_ = db.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action=?`, action).Scan(&n)
		if n == 0 {
			t.Fatalf("admin_audit 缺 %s", action)
		}
	}

	// 未鉴权 → 401。
	req := httptest.NewRequest("GET", "/api/admin/skus", nil)
	rec = httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("无 token = %d，期望 401", rec.Code)
	}
}
