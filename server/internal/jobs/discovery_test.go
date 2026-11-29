package jobs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiscoveryConfigDefaultsAndValidation(t *testing.T) {
	_, db := testSvc(t)
	cfg, err := LoadDiscoveryConfig(db)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Provider != DiscoveryProviderNone || cfg.APIKeyEnv != "TAVILY_API_KEY" ||
		cfg.MonthlyCreditLimit != 1000 || cfg.MinSources != 8 || cfg.DailyLimit != 1 || cfg.AutoRecommendEnabled {
		t.Fatalf("默认 AI 发现配置=%+v", cfg)
	}
	bad := []DiscoveryConfig{
		{Provider: "google", APIKeyEnv: "X_KEY", MonthlyCreditLimit: 10, MinSources: 8, DailyLimit: 1},
		{Provider: "tavily", APIKeyEnv: "lower_case", MonthlyCreditLimit: 10, MinSources: 8, DailyLimit: 1},
		{Provider: "tavily", APIKeyEnv: "X_KEY", BaseURL: "ftp://x", MonthlyCreditLimit: 10, MinSources: 8, DailyLimit: 1},
		{Provider: "tavily", APIKeyEnv: "X_KEY", MonthlyCreditLimit: 0, MinSources: 8, DailyLimit: 1},
		{Provider: "tavily", APIKeyEnv: "X_KEY", MonthlyCreditLimit: 10, MinSources: 0, DailyLimit: 1},
		{Provider: "tavily", APIKeyEnv: "X_KEY", MonthlyCreditLimit: 10, MinSources: 8, DailyLimit: 0},
	}
	for _, in := range bad {
		if _, err := ValidateDiscoveryConfig(in); err == nil {
			t.Fatalf("应拒绝配置 %+v", in)
		}
	}
	good := DiscoveryConfig{Provider: "brave", APIKeyEnv: "BRAVE_KEY", BaseURL: "https://example.com/search",
		MonthlyCreditLimit: 10, AutoRecommendEnabled: true, MinSources: 8, DailyLimit: 2}
	saved, err := SaveDiscoveryConfig(db, good)
	if err != nil || saved.Provider != "brave" {
		t.Fatalf("保存失败: %+v %v", saved, err)
	}
	got, _ := LoadDiscoveryConfig(db)
	if got.Provider != "brave" || got.APIKeyEnv != "BRAVE_KEY" || !got.AutoRecommendEnabled || got.DailyLimit != 2 {
		t.Fatalf("读取失败: %+v", got)
	}
}

func TestRunDiscoveryTestTavily(t *testing.T) {
	svc, db := testSvc(t)
	key := "r21-test-secret-key"
	t.Setenv("R21_TAVILY_KEY", key)
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("Tavily 应为 POST, got %s", r.Method)
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req["api_key"] != key || req["query"] == "" {
			t.Errorf("请求缺 key/query: %+v", req)
		}
		_, _ = w.Write([]byte(`{"results":[{"title":"Backend jobs","url":"https://boards.greenhouse.io/acme","content":"US backend roles"},{"title":"Lever jobs","url":"https://jobs.lever.co/acme","content":"More roles"}]}`))
	}))
	defer fake.Close()
	cfg := DiscoveryConfig{Provider: "tavily", APIKeyEnv: "R21_TAVILY_KEY", BaseURL: fake.URL,
		MonthlyCreditLimit: 10, MinSources: 8, DailyLimit: 5}
	if _, err := SaveDiscoveryConfig(db, cfg); err != nil {
		t.Fatal(err)
	}
	st, err := DiscoveryAdminStatus(db)
	if err != nil || !st.Configured || !st.APIKeyPresent {
		t.Fatalf("configured status: %+v %v", st, err)
	}
	res, err := svc.RunDiscoveryTest(context.Background(), "tester", "backend engineer jobs")
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.ResultsCount != 2 || res.CreditEstimate != 1 || res.LatencyMS < 0 {
		t.Fatalf("test result=%+v", res)
	}
	raw, _ := json.Marshal(res)
	if strings.Contains(string(raw), key) {
		t.Fatal("测试响应泄露了 key")
	}
	var audits int
	_ = db.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action='jobs_discovery_test'`).Scan(&audits)
	if audits != 1 {
		t.Fatalf("测试审计=%d", audits)
	}
	// 第二次：本月累计 1，仍可（上限 10）。
	res2, _ := svc.RunDiscoveryTest(context.Background(), "tester", "data engineer jobs")
	if !res2.OK || res2.UsedThisMonth != 2 || res2.Remaining != 8 {
		t.Fatalf("第二次 test=%+v", res2)
	}
	// 额度用尽：上限=已用。
	cfg.MonthlyCreditLimit = 2
	_, _ = SaveDiscoveryConfig(db, cfg)
	res3, _ := svc.RunDiscoveryTest(context.Background(), "tester", "third")
	if res3.OK || !strings.Contains(res3.Error, "额度已用尽") {
		t.Fatalf("额度用尽应拒绝: %+v", res3)
	}
}

func TestRunDiscoveryTestNoKeyAndNone(t *testing.T) {
	svc, db := testSvc(t)
	cfg := DiscoveryConfig{Provider: "tavily", APIKeyEnv: "R21_MISSING_KEY", MonthlyCreditLimit: 10, MinSources: 8, DailyLimit: 5}
	t.Setenv("R21_MISSING_KEY", "")
	_, _ = SaveDiscoveryConfig(db, cfg)
	res, err := svc.RunDiscoveryTest(context.Background(), "tester", "x")
	if err != nil {
		t.Fatal(err)
	}
	if res.Configured || res.OK || !strings.Contains(res.Error, "环境变量") {
		t.Fatalf("无 key 应未配置/失败: %+v", res)
	}
	cfg.Provider = "none"
	_, _ = SaveDiscoveryConfig(db, cfg)
	res, _ = svc.RunDiscoveryTest(context.Background(), "tester", "x")
	if res.OK || !strings.Contains(res.Error, "provider=none") {
		t.Fatalf("none provider: %+v", res)
	}
}

func TestBraveAndSerpAPIAdapters(t *testing.T) {
	t.Setenv("R21_BRAVE_KEY", "brave-key")
	brave := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Subscription-Token") != "brave-key" || r.URL.Query().Get("q") == "" {
			t.Errorf("Brave 请求错误: %s", r.URL.String())
		}
		_, _ = w.Write([]byte(`{"web":{"results":[{"title":"Brave job","url":"https://boards.greenhouse.io/b","description":"brave snippet"}]}}`))
	}))
	defer brave.Close()
	p, err := NewSearchProvider(DiscoveryConfig{Provider: "brave", APIKeyEnv: "R21_BRAVE_KEY", BaseURL: brave.URL})
	if err != nil {
		t.Fatal(err)
	}
	rs, err := p.Search(context.Background(), "q", 3)
	if err != nil || len(rs) != 1 || rs[0].Title != "Brave job" {
		t.Fatalf("brave search: %+v %v", rs, err)
	}

	t.Setenv("R21_SERP_KEY", "serp-key")
	serp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("api_key") != "serp-key" || r.URL.Query().Get("engine") != "google" {
			t.Errorf("SerpAPI 请求错误: %s", r.URL.String())
		}
		_, _ = w.Write([]byte(`{"organic_results":[{"title":"Serp job","link":"https://jobs.lever.co/s","snippet":"serp snippet"}]}`))
	}))
	defer serp.Close()
	p, err = NewSearchProvider(DiscoveryConfig{Provider: "serpapi", APIKeyEnv: "R21_SERP_KEY", BaseURL: serp.URL})
	if err != nil {
		t.Fatal(err)
	}
	rs, err = p.Search(context.Background(), "q", 3)
	if err != nil || len(rs) != 1 || rs[0].URL != "https://jobs.lever.co/s" {
		t.Fatalf("serp search: %+v %v", rs, err)
	}
}
