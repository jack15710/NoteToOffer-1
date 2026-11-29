package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/configcatalog"
)

func TestSKUPageModelPolicyEditAndHotUpdate(t *testing.T) {
	s, db := testServer(t)
	s.ensureModelTables()
	page := s.skuCardHTML()
	if !strings.Contains(page, "model_policy_p1") || !strings.Contains(page, "模型策略") {
		t.Fatalf("SKU 页缺模型策略下拉")
	}
	items := configcatalog.LoadCatalogSKUs(db)
	var std configcatalog.CatalogSKU
	for _, it := range items {
		if it.ID == "std_monthly" {
			std = it
		}
	}
	if std.ID == "" {
		t.Fatal("缺 std_monthly")
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_policy','p@t.local',?,?)`, nowStr, nowStr); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES('ent_policy','acc_policy','std_monthly','test',1,?,?)`, now.Add(30*24*time.Hour).Format(time.RFC3339), nowStr); err != nil {
		t.Fatal(err)
	}
	form := url.Values{
		"id": {std.ID}, "name": {std.Name}, "price": {fmt.Sprintf("%.2f", std.Price)},
		"currency": {std.Currency}, "period_days": {fmt.Sprint(std.PeriodDays)}, "sort": {fmt.Sprint(std.Sort)},
		"active": {"1"}, "badge": {std.Badge}, "store_product_id": {std.StoreProductID},
		"grants":                        {"review=3, generate=3, align=2, diag=1, direction=1, coach=10, organize=1, interview_full=1, interview_quick=1"},
		"model_policy_p1":               {configcatalog.ModelIDDeepSeekChat},
		"model_policy_p2":               {configcatalog.ModelIDClaudeSonnet},
		"model_policy_keyword_familiar": {configcatalog.ModelIDDeepSeekChat},
		"model_policy_interview_report": {configcatalog.ModelIDDeepSeekChat},
		"actor":                         {"tester"},
	}
	rec := httptest.NewRecorder()
	s.handleProductSKUUpdateForm(rec, ivAdminReq(http.MethodPost, "/admin/product/skus/update", form.Encode()))
	if rec.Code != http.StatusFound {
		t.Fatalf("SKU 保存 = %d: %s", rec.Code, rec.Body.String())
	}
	got, ok := configcatalog.LoadCatalogSKU(db, "std_monthly")
	if !ok || got.ModelPolicy[configcatalog.ModelPolicyP1] != configcatalog.ModelIDDeepSeekChat ||
		got.ModelPolicy[configcatalog.ModelPolicyP2] != configcatalog.ModelIDClaudeSonnet {
		t.Fatalf("保存后策略 = %v", got.ModelPolicy)
	}
	modelID, sku, ok := s.Entitlements.ModelPolicyFor("acc_policy", configcatalog.ModelPolicyP1)
	if !ok || modelID != configcatalog.ModelIDDeepSeekChat || sku != "std_monthly" {
		t.Fatalf("保存后 Resolve 策略 = %q/%q/%v，期望立即 DeepSeek", modelID, sku, ok)
	}
	// 页面回显新策略。
	if page2 := s.skuCardHTML(); !strings.Contains(page2, `value="`+configcatalog.ModelIDDeepSeekChat+`" selected`) {
		t.Fatal("页面未回显新模型策略")
	}
}
