package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/jobs"
	"pivotpath/server/internal/llm"
)

func seedJob(t *testing.T, db *sql.DB, id, company, title, loc, desc, skills string, remote int) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,location,remote,url,description,posted_at,fetched_at,active,dedupe_hash,skills_json,visa_signal,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,1,?,?,?,?)`, id, "greenhouse", id, company, title, loc, remote,
		"https://example.com/"+id, desc, now, now, id, skills, "unknown", now)
	if err != nil {
		t.Fatal(err)
	}
}

func TestJobsUserAPIHandlers(t *testing.T) {
	s, db := testServer(t)
	seedJob(t, db, "job_1", "Stripe", "Senior Backend Engineer", "San Francisco, CA",
		"Go Kubernetes PostgreSQL", `["Go","Kubernetes"]`, 0)
	seedJob(t, db, "job_2", "Airbnb", "Data Scientist", "Remote - USA",
		"Python machine learning", `["Python"]`, 1)
	acc := &account.Account{ID: "acc_pay"}

	// 列表 q/location/remote/limit。
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/api/jobs?q=backend", 1},
		{"/api/jobs?location=United%20States", 2},
		{"/api/jobs?remote=1", 1},
		{"/api/jobs?limit=1", 1},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", tc.path, nil)
		s.handleJobsList(rec, req, acc)
		if rec.Code != 200 {
			t.Fatalf("%s 状态=%d %s", tc.path, rec.Code, rec.Body.String())
		}
		var env struct {
			Ok   bool `json:"ok"`
			Data struct {
				Items []map[string]any `json:"items"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || !env.Ok {
			t.Fatalf("%s 响应: %v %s", tc.path, err, rec.Body.String())
		}
		if len(env.Data.Items) != tc.want {
			t.Fatalf("%s items=%d want %d", tc.path, len(env.Data.Items), tc.want)
		}
	}

	// 详情 + 404。
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/jobs/job_1?q=backend", nil)
	req.SetPathValue("id", "job_1")
	s.handleJobDetail(rec, req, acc)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"match_reason"`) ||
		!strings.Contains(rec.Body.String(), `"visa_signal":"unknown"`) {
		t.Fatalf("detail: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/jobs/nope", nil)
	req.SetPathValue("id", "nope")
	s.handleJobDetail(rec, req, acc)
	if rec.Code != 404 {
		t.Fatalf("404 detail 状态=%d", rec.Code)
	}

	// 保存幂等。
	for i := 0; i < 2; i++ {
		rec = httptest.NewRecorder()
		req = httptest.NewRequest("POST", "/api/jobs/job_1/save", strings.NewReader(`{"status":"saved"}`))
		req.SetPathValue("id", "job_1")
		s.handleJobSave(rec, req, acc)
		if rec.Code != 200 {
			t.Fatalf("save 状态=%d %s", rec.Code, rec.Body.String())
		}
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM job_saves WHERE account_id='acc_pay' AND job_id='job_1'`).Scan(&n)
	if n != 1 {
		t.Fatalf("save 幂等失败 rows=%d", n)
	}

	// 他人/不存在简历 → 404。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/jobs?resume_id=ver_missing", nil)
	s.handleJobsList(rec, req, acc)
	if rec.Code != 404 {
		t.Fatalf("缺失简历应 404，got %d %s", rec.Code, rec.Body.String())
	}
}

func TestJobsAdminIngestAndCRUD(t *testing.T) {
	s, db := testServer(t)
	// 只留一个假源，避免测试打外网。
	var list []jobs.Source
	list = append(list, jobs.Source{Type: jobs.SourceGreenhouse, Token: "alpha", Company: "Alpha", Enabled: true})
	b, _ := json.Marshal(list)
	if _, err := db.Exec(`UPDATE config_items SET value_json=? WHERE key='jobs.sources'`, string(mustJSONString(b))); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/boards/alpha/jobs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jobs":[{"id":1,"title":"Backend Engineer","absolute_url":"https://example.com/a1","location":{"name":"Remote - USA"},"content":"Go Kubernetes"}]}`))
	})
	fake := httptest.NewServer(mux)
	defer fake.Close()
	s.Jobs.GreenhouseBase = fake.URL

	// requireAdmin：无 token 拒绝（既有中间件语义 401；兼容需求口径 403）。
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/admin/jobs/ingest", nil)
	s.requireAdmin(s.handleAdminJobsIngest)(rec, req)
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("无 admin token 状态=%d，期望 401/403", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/admin/jobs/ingest", nil)
	req.Header.Set("Authorization", "Bearer test-admin")
	s.requireAdmin(s.handleAdminJobsIngest)(rec, req)
	if rec.Code != 200 {
		t.Fatalf("ingest 状态=%d %s", rec.Code, rec.Body.String())
	}
	var rep jobs.IngestReport
	if err := json.Unmarshal(envelopeData(t, rec), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Inserted != 1 || rep.TotalFetched != 1 {
		t.Fatalf("ingest report=%+v", rep)
	}
	// 审计必须进 admin_audit。
	var audits int
	_ = db.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action='jobs_ingest'`).Scan(&audits)
	if audits != 1 {
		t.Fatalf("jobs_ingest 审计=%d", audits)
	}

	// sources GET/POST/DELETE。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/admin/jobs/sources", nil)
	req.Header.Set("Authorization", "Bearer test-admin")
	s.requireAdmin(s.handleAdminJobsSources)(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"alpha"`) {
		t.Fatalf("sources: %d %s", rec.Code, rec.Body.String())
	}
	body := `{"type":"lever","token":"beta","company":"Beta","enabled":true}`
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/admin/jobs/sources", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-admin")
	s.requireAdmin(s.handleAdminJobsSourceUpsert)(rec, req)
	if rec.Code != 200 {
		t.Fatalf("source upsert=%d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("DELETE", "/api/admin/jobs/sources?type=lever&token=beta", nil)
	req.Header.Set("Authorization", "Bearer test-admin")
	s.requireAdmin(s.handleAdminJobsSourceDelete)(rec, req)
	if rec.Code != 200 {
		t.Fatalf("source delete=%d %s", rec.Code, rec.Body.String())
	}

	// aliases CRUD。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/admin/jobs/h1b-aliases", strings.NewReader(`{"ats_name":"Acme","h1b_name":"ACME CORPORATION"}`))
	req.Header.Set("Authorization", "Bearer test-admin")
	s.requireAdmin(s.handleAdminH1BAliasUpsert)(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"Acme"`) {
		t.Fatalf("alias upsert=%d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("DELETE", "/api/admin/jobs/h1b-aliases?ats_name=Acme", nil)
	req.Header.Set("Authorization", "Bearer test-admin")
	s.requireAdmin(s.handleAdminH1BAliasDelete)(rec, req)
	if rec.Code != 200 {
		t.Fatalf("alias delete=%d %s", rec.Code, rec.Body.String())
	}

	// stats / jobs / deactivate。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/admin/jobs/stats", nil)
	req.Header.Set("Authorization", "Bearer test-admin")
	s.requireAdmin(s.handleAdminJobsStats)(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"active_jobs":1`) {
		t.Fatalf("stats=%d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/admin/jobs?active=1&limit=10", nil)
	req.Header.Set("Authorization", "Bearer test-admin")
	s.requireAdmin(s.handleAdminJobsList)(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"total":1`) {
		t.Fatalf("admin jobs=%d %s", rec.Code, rec.Body.String())
	}
	var jid string
	_ = db.QueryRow(`SELECT id FROM job_postings LIMIT 1`).Scan(&jid)
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/admin/jobs/"+jid+"/deactivate", nil)
	req.SetPathValue("id", jid)
	req.Header.Set("Authorization", "Bearer test-admin")
	s.requireAdmin(s.handleAdminJobDeactivate)(rec, req)
	if rec.Code != 200 {
		t.Fatalf("deactivate=%d %s", rec.Code, rec.Body.String())
	}
	var active int
	_ = db.QueryRow(`SELECT active FROM job_postings WHERE id=?`, jid).Scan(&active)
	if active != 0 {
		t.Fatal("下架未生效")
	}
}

func TestJobsH1BAdminIngest(t *testing.T) {
	s, db := testServer(t)
	csv := `"Fiscal Year",Employer,"Initial Approval","Initial Denial","Continuing Approval","Continuing Denial",NAICS,"Tax ID",State,City,ZIP
2023,"STRIPE, INC.",7,0,48,4,52,5600,CA,SOUTH SAN FRANCISCO,94080
2023,"FIGMA INC",0,0,10,0,54,1234,CA,SAN FRANCISCO,94107`
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(csv))
	}))
	defer fake.Close()
	s.Jobs.H1BCSVURL = fake.URL
	seedJob(t, db, "job_stripe", "Stripe", "Engineer", "SF", "Go", `["Go"]`, 0)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/admin/jobs/ingest-h1b", nil)
	req.Header.Set("Authorization", "Bearer test-admin")
	s.requireAdmin(s.handleAdminH1BIngest)(rec, req)
	if rec.Code != 200 {
		t.Fatalf("h1b ingest=%d %s", rec.Code, rec.Body.String())
	}
	var rep jobs.H1BReport
	if err := json.Unmarshal(envelopeData(t, rec), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Rows != 2 || rep.Employers != 2 || rep.FiscalYears[0] != 2023 {
		t.Fatalf("h1b report=%+v", rep)
	}
	var sig string
	_ = db.QueryRow(`SELECT visa_signal FROM job_postings WHERE id='job_stripe'`).Scan(&sig)
	if sig != "history" {
		t.Fatalf("H-1B 导入后 Stripe visa_signal=%s, want history", sig)
	}
	var audits int
	_ = db.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action='jobs_h1b_ingest'`).Scan(&audits)
	if audits != 1 {
		t.Fatalf("h1b audit=%d", audits)
	}
}

func TestAdminJobsPageAndForms(t *testing.T) {
	s, db := testServer(t)
	seedJob(t, db, "job_1", "Stripe", "Senior Backend Engineer", "San Francisco, CA", "Go", `["Go"]`, 0)

	// 未登录 → 302 到 login。
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/admin/product/jobs", nil)
	s.handleProductJobsPage(rec, req)
	if rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "/admin/os/login") {
		t.Fatalf("未登录页面=%d %s", rec.Code, rec.Header().Get("Location"))
	}
	// 登录后页面 200 + 关键区块。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/admin/product/jobs", nil)
	req.Header.Set("Authorization", "Bearer test-admin")
	s.handleProductJobsPage(rec, req)
	if rec.Code != 200 {
		t.Fatalf("后台页面=%d %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{"岗位发现 / H-1B", "岗位源", "H-1B 公司名别名", "岗位列表", "未匹配 H-1B 的公司"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("后台页面缺 %q", want)
		}
	}
	// 表单：新增源 → 302 + 配置写入 + 审计。
	form := url.Values{}
	form.Set("type", "greenhouse")
	form.Set("token", "example")
	form.Set("company", "Example")
	form.Set("enabled", "1")
	form.Set("actor", "tester")
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/admin/product/jobs/source/save", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer test-admin")
	s.handleJobsSourceSaveForm(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("source 表单=%d %s", rec.Code, rec.Body.String())
	}
	srcs, err := jobs.LoadSources(db)
	if err != nil || len(srcs) != 10 {
		t.Fatalf("表单保存后 sources=%d err=%v", len(srcs), err)
	}
	// 表单：下架岗位。
	form = url.Values{}
	form.Set("id", "job_1")
	form.Set("active", "0")
	form.Set("actor", "tester")
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/admin/product/jobs/job/active", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer test-admin")
	s.handleJobsJobActiveForm(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("下架表单=%d", rec.Code)
	}
	var active int
	_ = db.QueryRow(`SELECT active FROM job_postings WHERE id='job_1'`).Scan(&active)
	if active != 0 {
		t.Fatal("表单下架未生效")
	}
	var audits int
	_ = db.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action IN ('jobs_source_upsert','job_deactivate')`).Scan(&audits)
	if audits < 2 {
		t.Fatalf("表单审计=%d", audits)
	}
}

func mustJSONString(b []byte) []byte {
	out, _ := json.Marshal(string(b))
	return out
}

func envelopeData(t *testing.T, rec *httptest.ResponseRecorder) []byte {
	t.Helper()
	var env struct {
		OK   bool            `json:"ok"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || !env.OK {
		t.Fatalf("信封不合法: %v %s", err, rec.Body.String())
	}
	return env.Data
}

type fakeJobsLLM struct{ text string }

func (f *fakeJobsLLM) CompleteText(ctx context.Context, accountID, slot, system, user string, maxTokens int, temperature float64) (llm.Resp, error) {
	return llm.Resp{Text: f.text}, nil
}

func TestJobsRecommendSourcesAPI(t *testing.T) {
	s, db := testServer(t)
	base := []jobs.Source{{Type: jobs.SourceGreenhouse, Token: "stripe", Company: "Stripe", Enabled: true}}
	b, _ := json.Marshal(base)
	if _, err := db.Exec(`UPDATE config_items SET value_json=? WHERE key='jobs.sources'`, string(mustJSONString(b))); err != nil {
		t.Fatal(err)
	}
	ats := http.NewServeMux()
	ats.HandleFunc("/v1/boards/stripe/jobs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jobs":[{"id":1,"title":"Existing","absolute_url":"https://example.com/e","content":"Go"}]}`))
	})
	ats.HandleFunc("/v1/boards/goodco/jobs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jobs":[{"id":2,"title":"Backend Engineer","company_name":"GoodCo","absolute_url":"https://example.com/g","location":{"name":"Remote - USA"},"content":"Go Kubernetes"}]}`))
	})
	fake := httptest.NewServer(ats)
	defer fake.Close()
	s.Jobs.GreenhouseBase = fake.URL
	s.Jobs.LeverBase = fake.URL
	s.Jobs.LLM = &fakeJobsLLM{text: `{"sources":[{"company":"GoodCo","ats":"greenhouse","token":"goodco","reason":"US backend","confidence":"high"}]}`}

	// 权限拒绝（requireAdmin 既有 401；兼容 403 口径）。
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/admin/jobs/recommend-sources", strings.NewReader(`{"direction":"backend","count":5}`))
	s.requireAdmin(s.handleAdminJobsRecommend)(rec, req)
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("无 token 状态=%d", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/admin/jobs/recommend-sources", strings.NewReader(`{"direction":"backend","role":"Backend Engineer","count":5}`))
	req.Header.Set("Authorization", "Bearer test-admin")
	s.requireAdmin(s.handleAdminJobsRecommend)(rec, req)
	if rec.Code != 200 {
		t.Fatalf("recommend 状态=%d %s", rec.Code, rec.Body.String())
	}
	var rep jobs.RecommendReport
	if err := json.Unmarshal(envelopeData(t, rec), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Generated != 1 || rep.Verified != 1 || rep.Added != 1 || rep.Ingest == nil {
		t.Fatalf("recommend report=%+v", rep)
	}
	srcs, err := jobs.LoadSources(db)
	if err != nil || len(srcs) != 2 {
		t.Fatalf("recommend 后 sources=%d err=%v", len(srcs), err)
	}
	var audits int
	_ = db.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action='jobs_recommend_sources'`).Scan(&audits)
	if audits != 1 {
		t.Fatalf("recommend 审计=%d", audits)
	}
	// 页面包含 AI 推荐入口 + 最近结果。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/admin/product/jobs", nil)
	req.Header.Set("Authorization", "Bearer test-admin")
	s.handleProductJobsPage(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "AI 推荐岗位源") ||
		!strings.Contains(rec.Body.String(), "GoodCo") {
		t.Fatalf("推荐结果未出现在后台页面: %d", rec.Code)
	}
}

func TestJobsDiscoveryConfigAndTestAPI(t *testing.T) {
	s, db := testServer(t)
	key := "r21-http-test-secret"
	t.Setenv("R21_HTTP_TAVILY_KEY", key)
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"title":"Greenhouse jobs","url":"https://boards.greenhouse.io/x","content":"US roles"}]}`))
	}))
	defer fake.Close()

	// GET 默认 none。
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/admin/jobs/discovery-config", nil)
	req.Header.Set("Authorization", "Bearer test-admin")
	s.requireAdmin(s.handleAdminDiscoveryConfigGet)(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"provider":"none"`) {
		t.Fatalf("GET discovery-config=%d %s", rec.Code, rec.Body.String())
	}
	// PUT 保存 tavily + 假 base URL + env 名；响应不回显 key。
	body := `{"provider":"tavily","api_key_env":"R21_HTTP_TAVILY_KEY","base_url":"` + fake.URL + `","monthly_credit_limit":10,"auto_recommend_enabled":false,"min_sources":8,"daily_limit":5}`
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("PUT", "/api/admin/jobs/discovery-config", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer test-admin")
	s.requireAdmin(s.handleAdminDiscoveryConfigPut)(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"configured":true`) ||
		strings.Contains(rec.Body.String(), key) {
		t.Fatalf("PUT discovery-config=%d %s", rec.Code, rec.Body.String())
	}
	var audits int
	_ = db.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action='jobs_discovery_config_update'`).Scan(&audits)
	if audits != 1 {
		t.Fatalf("config 审计=%d", audits)
	}
	// POST test：真实发假 Tavily，返回 ok/latency/credit；不泄露 key。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/admin/jobs/discovery-test", strings.NewReader(`{"query":"backend US jobs"}`))
	req.Header.Set("Authorization", "Bearer test-admin")
	s.requireAdmin(s.handleAdminDiscoveryTest)(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) ||
		!strings.Contains(rec.Body.String(), `"credit_estimate":1`) || strings.Contains(rec.Body.String(), key) {
		t.Fatalf("discovery-test=%d %s", rec.Code, rec.Body.String())
	}
	// 页面包含 AI 发现卡片 + 状态。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/admin/product/jobs", nil)
	req.Header.Set("Authorization", "Bearer test-admin")
	s.handleProductJobsPage(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "AI 发现 · 搜索 Provider") ||
		!strings.Contains(rec.Body.String(), "已配置") {
		t.Fatalf("页面缺 AI 发现卡片: %d", rec.Code)
	}
	// 表单保存 302。
	form := url.Values{}
	form.Set("provider", "none")
	form.Set("api_key_env", "TAVILY_API_KEY")
	form.Set("base_url", "")
	form.Set("monthly_credit_limit", "1000")
	form.Set("min_sources", "8")
	form.Set("daily_limit", "1")
	form.Set("actor", "tester")
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/admin/product/jobs/discovery-config", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer test-admin")
	s.handleJobsDiscoveryConfigForm(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("AI 发现表单=%d %s", rec.Code, rec.Body.String())
	}
	cfg, _ := jobs.LoadDiscoveryConfig(db)
	if cfg.Provider != "none" {
		t.Fatalf("表单保存后 provider=%s", cfg.Provider)
	}
	// 权限拒绝。
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/admin/jobs/discovery-config", nil)
	s.requireAdmin(s.handleAdminDiscoveryConfigGet)(rec, req)
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("无 token 状态=%d", rec.Code)
	}
}
