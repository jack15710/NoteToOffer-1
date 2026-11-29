package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/configcatalog"
)

func ivAdminReq(method, path, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Authorization", "Bearer test-admin")
	return req
}

func TestInterviewConfigPageRenders(t *testing.T) {
	s, _ := testServer(t)
	rec := httptest.NewRecorder()
	s.handlePlatformInterview(rec, ivAdminReq(http.MethodGet, "/admin/platform/interview", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("page status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		"面试参数配置", "语音", "流程", "题量与时长", "报告", "额度",
		"interview.tts.speed", "interview.idle_prompt_seconds", "interview.profiles.mini.duration_sec",
		"interview.report_free_fields", "quota.interview_pack.size", "面试 SKU 权益",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page 缺 %q", want)
		}
	}
	// mini 必须锁定 300s/4 题。
	if !strings.Contains(body, "快面固定 300 秒") || !strings.Contains(body, "快面固定 4 题") {
		t.Error("mini 300s/4 题说明缺失")
	}
	// 最近更新人/时间卡片（无记录时 —）。
	if !strings.Contains(body, "最近更新") {
		t.Error("缺最近更新人/时间")
	}
}

func TestInterviewConfigSaveHotReloads(t *testing.T) {
	s, db := testServer(t)
	before := s.Cfg.Server().Interview.TTS.Speed
	if before != 0.77 {
		t.Fatalf("默认语速 = %v，期望 0.77", before)
	}
	form := url.Values{"actor": {"tester"}, "interview.tts.speed": {"0.91"}}
	rec := httptest.NewRecorder()
	s.handlePlatformInterviewSave(rec, ivAdminReq(http.MethodPost, "/admin/platform/interview/save", form.Encode()))
	if rec.Code != http.StatusFound {
		t.Fatalf("save status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := s.Cfg.Server().Interview.TTS.Speed; got != 0.91 {
		t.Fatalf("保存后 Cfg.Server().Interview.TTS.Speed=%v，期望 0.91（热更）", got)
	}
	// JSON API 同一次读取立即变化。
	rec = httptest.NewRecorder()
	s.handleAdminInterviewConfigJSON(rec, ivAdminReq(http.MethodGet, "/api/admin/interview/config", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("json status=%d", rec.Code)
	}
	var env struct {
		Data struct {
			Params    []ivParamRow `json:"params"`
			UpdatedBy string       `json:"updated_by"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	out := env.Data
	found := false
	for _, p := range out.Params {
		if p.Key == "interview.tts.speed" {
			found = true
			if fmt.Sprint(p.Current) != "0.91" {
				t.Fatalf("JSON current=%v，期望 0.91", p.Current)
			}
		}
	}
	if !found {
		t.Fatal("JSON 缺 interview.tts.speed")
	}
	if out.UpdatedBy != "tester" {
		t.Fatalf("最近更新人=%q，期望 tester", out.UpdatedBy)
	}
	var auditActor string
	if err := db.QueryRow(`SELECT admin_id FROM admin_audit WHERE action LIKE 'interview_config%' ORDER BY id DESC LIMIT 1`).Scan(&auditActor); err != nil || auditActor != "tester" {
		t.Fatalf("admin_audit actor=%q err=%v", auditActor, err)
	}

	// 报告开关（bool）与旧面试包折算（config_items）也必须热更。
	form = url.Values{"actor": {"tester"}, "interview.report_reference_answers": {"0"},
		"interview.default_difficulty": {"0"}, "quota.interview_pack.size": {"7"}}
	rec = httptest.NewRecorder()
	s.handlePlatformInterviewSave(rec, ivAdminReq(http.MethodPost, "/admin/platform/interview/save", form.Encode()))
	if rec.Code != http.StatusFound {
		t.Fatalf("save2 status=%d body=%s", rec.Code, rec.Body.String())
	}
	if v := s.Cfg.Server().Interview.ReportReferenceAnswers; v == nil || *v {
		t.Fatalf("report_reference_answers 应为 false，实际 %v", v)
	}
	if v := s.Cfg.Server().Interview.DefaultDifficulty; v == nil || *v != 0 {
		t.Fatalf("default_difficulty 应为 0，实际 %v", v)
	}
	if got := s.Entitlements.PackSize(); got != 7 {
		t.Fatalf("PackSize=%d，期望 7", got)
	}

	// 越界拒绝，且不写坏值。
	form = url.Values{"actor": {"tester"}, "interview.tts.speed": {"9"}}
	rec = httptest.NewRecorder()
	s.handlePlatformInterviewSave(rec, ivAdminReq(http.MethodPost, "/admin/platform/interview/save", form.Encode()))
	if rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "err=") {
		t.Fatalf("越界应 redirect err，实际 %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if got := s.Cfg.Server().Interview.TTS.Speed; got != 0.91 {
		t.Fatalf("越界后 speed=%v，应保持 0.91", got)
	}
}

func TestInterviewRoundsAndTiersEditable(t *testing.T) {
	s, db := testServer(t)
	iv := s.Cfg.Server().Interview
	form := url.Values{"actor": {"round-editor"}}
	for _, rd := range iv.Rounds {
		prefix := "round_" + rd.Key + "_"
		form.Set(prefix+"bank_size", fmt.Sprint(rd.BankSize))
		form.Set(prefix+"question_count", fmt.Sprint(rd.QuestionCount))
		form.Set(prefix+"difficulty_min", fmt.Sprintf("%.2f", rd.DifficultyMin))
		form.Set(prefix+"difficulty_max", fmt.Sprintf("%.2f", rd.DifficultyMax))
		form.Set(prefix+"role_brief", rd.RoleBrief)
		form.Set(prefix+"focus", rd.Focus)
		form.Set(prefix+"avoid", rd.Avoid)
	}
	for _, tc := range iv.FollowupTiers {
		form.Set("tier_"+tc.Key+"_followups", fmt.Sprint(tc.Followups))
		form.Set("tier_"+tc.Key+"_units", fmt.Sprint(tc.Units))
	}
	form.Set("round_r1_bank_size", "45")
	form.Set("round_r1_question_count", "12")
	form.Set("round_r1_difficulty_min", "0.50")
	form.Set("round_r1_difficulty_max", "0.95")
	form.Set("tier_gentle_followups", "5")
	form.Set("tier_gentle_units", "4")
	form.Set("default_tier", "strict")
	rec := httptest.NewRecorder()
	s.handlePlatformInterviewSave(rec, ivAdminReq(http.MethodPost, "/admin/platform/interview/save", form.Encode()))
	if rec.Code != http.StatusFound {
		t.Fatalf("save status=%d body=%s", rec.Code, rec.Body.String())
	}
	s.Cfg.MaybeReload()
	got := s.Cfg.Server().Interview
	var r1 config.RoundCfg
	for _, rd := range got.Rounds {
		if rd.Key == "r1" {
			r1 = rd
		}
	}
	if r1.BankSize != 45 || r1.QuestionCount != 12 || r1.DifficultyMax != 0.95 {
		t.Fatalf("r1 保存后=%+v", r1)
	}
	if got.DefaultFollowupTier != "strict" {
		t.Fatalf("default_tier=%s", got.DefaultFollowupTier)
	}
	for _, tc := range got.FollowupTiers {
		if tc.Key == "gentle" && (tc.Followups != 5 || tc.Units != 4) {
			t.Fatalf("gentle 保存后=%+v", tc)
		}
	}
	var actor string
	if err := db.QueryRow(`SELECT admin_id FROM admin_audit WHERE action='interview_config_save' ORDER BY id DESC LIMIT 1`).Scan(&actor); err != nil || actor != "round-editor" {
		t.Fatalf("audit actor=%s err=%v", actor, err)
	}
	form.Set("round_r1_bank_size", "0")
	rec = httptest.NewRecorder()
	s.handlePlatformInterviewSave(rec, ivAdminReq(http.MethodPost, "/admin/platform/interview/save", form.Encode()))
	if !strings.Contains(rec.Header().Get("Location"), "err=") {
		t.Fatalf("越界应重定向 err，Location=%s", rec.Header().Get("Location"))
	}
}

func TestSKUPageInterviewGrantsHotUpdate(t *testing.T) {
	s, db := testServer(t)
	s.routesAdminSKUPage()
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_iv','iv@test.local',?,?)`, ts, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES('ent_iv','acc_iv','std_monthly','test',1,?,?)`, now.Add(30*24*time.Hour).Format(time.RFC3339), ts); err != nil {
		t.Fatal(err)
	}
	if got := s.Entitlements.ResolveInterview("acc_iv").Full.Limit; got != 2 {
		t.Fatalf("初始 full limit=%d，期望 2", got)
	}
	items := configcatalog.LoadCatalogSKUs(db)
	var std configcatalog.CatalogSKU
	for _, it := range items {
		if it.ID == "std_monthly" {
			std = it
			break
		}
	}
	if std.ID == "" {
		t.Fatal("catalog 缺 std_monthly")
	}
	grants := map[string]int{}
	for k, v := range std.Grants {
		grants[k] = v
	}
	grants["interview_full"] = 2
	grants["interview_quick"] = 3
	keys := make([]string, 0, len(grants))
	for k := range grants {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, grants[k]))
	}
	form := url.Values{
		"id": {std.ID}, "name": {std.Name}, "price": {fmt.Sprintf("%.2f", std.Price)},
		"currency": {std.Currency}, "period_days": {fmt.Sprint(std.PeriodDays)}, "sort": {fmt.Sprint(std.Sort)},
		"active": {"1"}, "badge": {std.Badge}, "store_product_id": {std.StoreProductID},
		"grants": {strings.Join(parts, ", ")}, "actor": {"tester"},
	}
	rec := httptest.NewRecorder()
	s.handleProductSKUUpdateForm(rec, ivAdminReq(http.MethodPost, "/admin/product/skus/update", form.Encode()))
	if rec.Code != http.StatusFound {
		t.Fatalf("SKU update status=%d body=%s", rec.Code, rec.Body.String())
	}
	ent := s.Entitlements.ResolveInterview("acc_iv")
	if ent.Full.Limit != 4 || ent.Quick.Limit != 6 {
		t.Fatalf("SKU 改后 ResolveInterview full=%d quick=%d，期望 4/6", ent.Full.Limit, ent.Quick.Limit)
	}
}
