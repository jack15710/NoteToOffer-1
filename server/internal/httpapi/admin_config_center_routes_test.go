package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 配置项草稿 → 发布 → 回滚：验证真实 config_items 生效值，不是只改 UI。
func TestAdminConfigDraftPublishRollbackHot(t *testing.T) {
	s, _ := testServer(t)
	s.routesAdminConfigCenter()
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-admin")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec
	}
	before, err := s.Admin2.ConfigItem("quota.free.review_total")
	if err != nil {
		t.Fatal(err)
	}
	oldV := int(toFloatTest(before.Value))
	next := oldV + 1
	rec := call("POST", "/api/admin/config/drafts", `{"note":"r34 hot test","actor":"qa","items":{"quota.free.review_total":`+itoa(next)+`}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("draft create = %d（%s）", rec.Code, rec.Body.String())
	}
	var d struct {
		OK   bool `json:"ok"`
		Data struct {
			Draft struct {
				ID string `json:"id"`
			} `json:"draft"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || d.Data.Draft.ID == "" {
		t.Fatalf("draft 响应 = %s err=%v", rec.Body.String(), err)
	}
	id := d.Data.Draft.ID
	// 草稿不影响 effective。
	if cur, _ := s.Admin2.ConfigItem("quota.free.review_total"); int(toFloatTest(cur.Value)) != oldV {
		t.Fatalf("draft 不应改变当前值: %v", cur.Value)
	}
	if rec := call("POST", "/api/admin/config/drafts/"+urlQuery(id)+"/publish", `{"actor":"qa"}`); rec.Code != http.StatusOK {
		t.Fatalf("publish = %d（%s）", rec.Code, rec.Body.String())
	}
	if cur, _ := s.Admin2.ConfigItem("quota.free.review_total"); int(toFloatTest(cur.Value)) != next {
		t.Fatalf("publish 后当前值应为 %d: %v", next, cur.Value)
	}
	if rec := call("POST", "/api/admin/config/drafts/"+urlQuery(id)+"/rollback", `{"actor":"qa","reason":"r34 rollback"}`); rec.Code != http.StatusOK {
		t.Fatalf("rollback = %d（%s）", rec.Code, rec.Body.String())
	}
	if cur, _ := s.Admin2.ConfigItem("quota.free.review_total"); int(toFloatTest(cur.Value)) != oldV {
		t.Fatalf("rollback 后当前值应恢复 %d: %v", oldV, cur.Value)
	}
}

func toFloatTest(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}
