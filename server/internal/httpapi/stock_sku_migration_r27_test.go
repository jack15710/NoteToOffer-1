package httpapi

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/configcatalog"
)

// r20StockCatalogJSON 构造 r20 形态的 catalog.skus（9 SKU、无面试两键；pack 用旧 interview:5）。
func r20StockCatalogJSON(t *testing.T) string {
	t.Helper()
	std := map[string]int{"review": 3, "generate": 3, "align": 2, "diag": 1, "direction": 1, "coach": 10, "organize": 1}
	brag := map[string]int{"review": 0, "generate": 0, "align": 1, "diag": 1, "direction": 0, "coach": 50, "coach_day": 10, "organize": 1}
	items := configcatalog.DefaultCatalogSKUs()
	for i := range items {
		switch {
		case items[i].ID == configcatalog.InviteSKUID:
			items[i].Grants = cloneIntMap(std)
		case items[i].ID == "interview_pack":
			items[i].Grants = map[string]int{"interview": 5}
		case items[i].Tier == "brag":
			items[i].Grants = cloneIntMap(brag)
		default:
			items[i].Grants = cloneIntMap(std)
		}
	}
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func cloneIntMap(in map[string]int) map[string]int {
	out := make(map[string]int, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// TestStockCatalogInterviewGrantMigrationRoute r27：存量库启动确保后，
// 付费墙/后台配置中心即按新面试额度工作，且 draft/publish/rollback 不被破坏。
func TestStockCatalogInterviewGrantMigrationRoute(t *testing.T) {
	s, db := testServer(t)

	// 1) 模拟存量 Neon：把干净库的 catalog.skus 还原成 r20 形态（无 interview_full/quick）。
	stock, err := json.Marshal(r20StockCatalogJSON(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(stock), time.Now().UTC().Format(time.RFC3339), configcatalog.SKUsKey); err != nil {
		t.Fatal(err)
	}

	// 2) 启动 ensure（router 里 EnsureV71Config → configcatalog.Seed 的同一条路径）。
	if n := configcatalog.Seed(db); n != 0 {
		t.Fatalf("存量库 ensure 新增 %d 个配置键，期望 0（只补目录 grants）", n)
	}
	std, _ := configcatalog.LoadCatalogSKU(db, "std_monthly")
	if std.Grants["interview_full"] != 1 || std.Grants["interview_quick"] != 1 {
		t.Fatalf("ensure 后 std_monthly grants = %v", std.Grants)
	}

	// 3) 付费墙立即读新目录（在线服务无需发版/重启）。
	rec := httptest.NewRecorder()
	s.handlePaywallConfig(rec, httptest.NewRequest(http.MethodGet, "/api/paywall/config", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("paywall = %d：%s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data paywallCfg `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("paywall JSON: %v", err)
	}
	cfg := env.Data
	byID := map[string]commerceSKUGrants{}
	for _, sku := range cfg.V71SKUs {
		byID[sku.ID] = commerceSKUGrants{full: sku.Grants["interview_full"], quick: sku.Grants["interview_quick"]}
	}
	for _, c := range []struct {
		id    string
		full  int
		quick int
	}{
		{"gray_invite", 1, 1},
		{"std_monthly", 1, 1},
		{"std_quarterly", 1, 1},
		{"std_annual", 1, 1},
		{"brag_monthly", 0, 1},
		{"brag_intro_first_month", 0, 1},
		{"brag_annual", 0, 1},
		{"interview_pack", 5, 0},
		{"review_single", 0, 0},
	} {
		got, ok := byID[c.id]
		if !ok {
			t.Fatalf("paywall 缺 SKU %s", c.id)
		}
		if got.full != c.full || got.quick != c.quick {
			t.Fatalf("%s 面试额度 = full %d / quick %d，期望 %d/%d", c.id, got.full, got.quick, c.full, c.quick)
		}
	}
	if cfg.GraySKU.Grants["interview_full"] != 1 || cfg.GraySKU.Grants["interview_quick"] != 1 {
		t.Fatalf("paywall gray_sku 面试额度 = %v", cfg.GraySKU.Grants)
	}

	// 4) 后台配置中心：迁移发布单可见（走既有 config_releases，不另造机制）。
	s.routesAdminConfigCenter()
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var reader *bytes.Reader
		if body == nil {
			reader = bytes.NewReader(nil)
		} else {
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, path, reader)
		req.Header.Set("Authorization", "Bearer test-admin")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec
	}

	rec = call(http.MethodGet, "/api/admin/config/drafts", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET drafts = %d：%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "r27 存量 SKU") {
		t.Fatalf("配置中心看不到迁移发布单：%s", rec.Body.String())
	}

	// 5) 迁移后普通草稿发布/回滚照旧：std_monthly 完整面试 1 → 3 → 回滚 1。
	items := configcatalog.LoadCatalogSKUs(db)
	for i := range items {
		if items[i].ID == "std_monthly" {
			items[i].Grants["interview_full"] = 3
		}
	}
	raw, _ := json.Marshal(items)
	rec = call(http.MethodPost, "/api/admin/config/drafts", map[string]any{
		"note": "r27 迁移后热更", "actor": "qa",
		"items": map[string]any{configcatalog.SKUsKey: string(raw)},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("建草稿 = %d：%s", rec.Code, rec.Body.String())
	}
	var draftEnv struct {
		Data struct {
			Draft struct {
				ID string `json:"id"`
			} `json:"draft"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &draftEnv); err != nil {
		t.Fatal(err)
	}
	draftID := draftEnv.Data.Draft.ID
	if draftID == "" {
		t.Fatalf("草稿 id 为空：%s", rec.Body.String())
	}
	rec = call(http.MethodPost, "/api/admin/config/drafts/"+draftID+"/publish", map[string]any{"actor": "qa"})
	if rec.Code != http.StatusOK {
		t.Fatalf("发布 = %d：%s", rec.Code, rec.Body.String())
	}
	if got := catalogGrantsOf(t, db, "std_monthly")["interview_full"]; got != 3 {
		t.Fatalf("发布后 interview_full = %d，期望 3", got)
	}
	rec = call(http.MethodPost, "/api/admin/config/drafts/"+draftID+"/rollback", map[string]any{"actor": "qa", "reason": "验证"})
	if rec.Code != http.StatusOK {
		t.Fatalf("回滚 = %d：%s", rec.Code, rec.Body.String())
	}
	if got := catalogGrantsOf(t, db, "std_monthly")["interview_full"]; got != 1 {
		t.Fatalf("回滚后 interview_full = %d，期望 1", got)
	}

	// 6) 审计：迁移与发布/回滚都进 admin_audit。
	for _, action := range []string{"config_item_migrate", "config_item_publish", "config_item_rollback"} {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action=?`, action).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			t.Fatalf("admin_audit 缺 %s", action)
		}
	}
}

// commerceSKUGrants 测试内小投影。
type commerceSKUGrants struct {
	full  int
	quick int
}

// catalogGrantsOf 读目录里某个 SKU 的 grants（不存在直接 fail）。
func catalogGrantsOf(t *testing.T, db *sql.DB, id string) map[string]int {
	t.Helper()
	sku, ok := configcatalog.LoadCatalogSKU(db, id)
	if !ok {
		t.Fatalf("目录里没有 %s", id)
	}
	return sku.Grants
}
