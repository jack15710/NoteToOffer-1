package jobs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/llm"
)

type fakeRecommendLLM struct {
	text   string
	err    error
	prompt string
	slot   string
}

func (f *fakeRecommendLLM) CompleteText(ctx context.Context, accountID, slot, system, user string, maxTokens int, temperature float64) (llm.Resp, error) {
	f.slot = slot
	f.prompt = user
	if f.err != nil {
		return llm.Resp{}, f.err
	}
	return llm.Resp{Text: f.text}, nil
}

func TestRecommendSourcesVerifiesAddsAndIngests(t *testing.T) {
	svc, db := testSvc(t)
	// 只保留一个已知源，避免默认 9 家都打假服务。
	if err := saveSources(db, []Source{{Type: SourceGreenhouse, Token: "stripe", Company: "Stripe", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	ats := http.NewServeMux()
	ats.HandleFunc("/v1/boards/stripe/jobs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jobs":[{"id":1,"title":"Existing","absolute_url":"https://example.com/e","location":{"name":"NY"},"content":"Go"}]}`))
	})
	ats.HandleFunc("/v1/boards/goodco/jobs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jobs":[{"id":2,"title":"Backend Engineer","company_name":"GoodCo","absolute_url":"https://example.com/g","location":{"name":"Remote - USA"},"content":"Go Kubernetes"}]}`))
	})
	ats.HandleFunc("/v0/postings/goodlever", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"id":"lv1","text":"Data Engineer","hostedUrl":"https://jobs.lever.co/goodlever/lv1","categories":{"location":"Remote - USA"},"descriptionPlain":"Python SQL"}]`))
	})
	ats.HandleFunc("/v1/boards/empty/jobs", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"jobs":[]}`)) })
	ats.HandleFunc("/v1/boards/missing/jobs", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", 404) })
	ats.HandleFunc("/v1/boards/slow/jobs", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1500 * time.Millisecond)
		_, _ = w.Write([]byte(`{"jobs":[{"id":3,"title":"Slow","absolute_url":"https://example.com/s","content":"Go"}]}`))
	})
	server := httptest.NewServer(ats)
	defer server.Close()
	svc.GreenhouseBase = server.URL
	svc.LeverBase = server.URL

	fake := &fakeRecommendLLM{text: `{"sources":[
	 {"company":"GoodCo","ats":"greenhouse","token":"goodco","reason":"US backend roles","confidence":"high"},
	 {"company":"GoodLever","ats":"lever","token":"goodlever","reason":"US data roles","confidence":"medium"},
	 {"company":"Missing","ats":"greenhouse","token":"missing","confidence":"high"},
	 {"company":"Empty","ats":"greenhouse","token":"empty","confidence":"high"},
	 {"company":"Stripe","ats":"greenhouse","token":"stripe","confidence":"high"},
	 {"company":"Bad ATS","ats":"workday","token":"bad","confidence":"low"}
	]}`}
	svc.LLM = fake
	rep, err := svc.RecommendSources(context.Background(), RecommendInput{Direction: "backend", Role: "Backend Engineer", Count: 8})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Generated != 6 || rep.Verified != 2 || rep.Rejected != 4 || rep.Added != 2 {
		t.Fatalf("recommend counts: %+v", rep)
	}
	if fake.slot != SourceDiscoverySlot || !strings.Contains(fake.prompt, "backend") ||
		!strings.Contains(fake.prompt, "greenhouse:stripe (Stripe)") {
		t.Fatalf("prompt 未注入方向/已知源: slot=%s prompt=%s", fake.slot, fake.prompt[:min(300, len(fake.prompt))])
	}
	if rep.Ingest == nil || rep.Ingest.Inserted < 2 {
		t.Fatalf("verified 源应触发 ingest: %+v", rep.Ingest)
	}
	var rows int
	_ = db.QueryRow(`SELECT COUNT(*) FROM job_postings`).Scan(&rows)
	if rows < 3 { // stripe(1) + goodco(1) + goodlever(1)
		t.Fatalf("ingest 后 job_postings=%d, want >=3", rows)
	}
	sources, err := LoadSources(db)
	if err != nil || len(sources) != 3 {
		t.Fatalf("sources=%d err=%v, want 3", len(sources), err)
	}
	foundGood := false
	for _, s := range sources {
		if s.Token == "goodco" {
			foundGood = s.Enabled && s.Origin == "llm_recommended" && s.VerifiedJobCount == 1 && s.VerifiedAt != ""
		}
	}
	if !foundGood {
		t.Fatalf("llm 推荐源未记录验证留痕: %+v", sources)
	}
	// 再推荐一次：全部已存在 → 0 新增/0 验证，不重复写。
	rep2, err := svc.RecommendSources(context.Background(), RecommendInput{Direction: "backend", Count: 8})
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Added != 0 || rep2.Verified != 0 || rep2.Ingest != nil {
		t.Fatalf("重复推荐应全部去重: %+v", rep2)
	}
	sources2, _ := LoadSources(db)
	if len(sources2) != 3 {
		t.Fatalf("重复推荐改变了 sources: %d", len(sources2))
	}
}

func TestRecommendSourcesBadJSONAndTimeout(t *testing.T) {
	svc, db := testSvc(t)
	if err := saveSources(db, []Source{{Type: SourceGreenhouse, Token: "stripe", Company: "Stripe", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	svc.LLM = &fakeRecommendLLM{text: "not a json object"}
	if _, err := svc.RecommendSources(context.Background(), RecommendInput{}); err == nil {
		t.Fatal("坏 JSON 应报错")
	}
	svc.LLM = nil
	if _, err := svc.RecommendSources(context.Background(), RecommendInput{}); err == nil {
		t.Fatal("LLM 未配置应报错")
	}

	// 超时：候选源 ATS 慢于 300ms context → rejected，不写入。
	ats := http.NewServeMux()
	ats.HandleFunc("/v1/boards/stripe/jobs", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"jobs":[]}`)) })
	ats.HandleFunc("/v1/boards/slow/jobs", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1500 * time.Millisecond)
		_, _ = w.Write([]byte(`{"jobs":[{"id":3,"title":"Slow","absolute_url":"https://example.com/s","content":"Go"}]}`))
	})
	server := httptest.NewServer(ats)
	defer server.Close()
	svc.GreenhouseBase = server.URL
	svc.LLM = &fakeRecommendLLM{text: `{"sources":[{"company":"Slow","ats":"greenhouse","token":"slow","confidence":"high"}]}`}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	rep, err := svc.RecommendSources(ctx, RecommendInput{Count: 1})
	if err != nil {
		t.Fatalf("超时应作为单候选 rejected，而不是整体失败: %v", err)
	}
	if rep.Added != 0 || rep.Verified != 0 || rep.Items[0].Status != "rejected" ||
		!strings.Contains(rep.Items[0].Error, "超时") {
		t.Fatalf("超时候选: %+v", rep)
	}
	sources, _ := LoadSources(db)
	if len(sources) != 1 {
		t.Fatal("超时源不应写入 jobs.sources")
	}
}

func TestCompanyMismatchWarning(t *testing.T) {
	if w := companyMismatch("GoodCo", SourceGreenhouse, "goodco", "GoodCo"); w != "" {
		t.Fatalf("同名不应警示: %s", w)
	}
	if w := companyMismatch("GoodCo", SourceGreenhouse, "goodco", "Other Co"); !strings.Contains(w, "company_mismatch_warning") {
		t.Fatalf("不同名应警示: %s", w)
	}
	if w := companyMismatch("GoodCo", SourceLever, "goodco", ""); w != "" {
		t.Fatalf("Lever token 与公司一致不应警示: %s", w)
	}
	if w := companyMismatch("GoodCo", SourceLever, "zzz", ""); !strings.Contains(w, "company_mismatch_warning") {
		t.Fatalf("Lever token 不匹配应警示: %s", w)
	}
}

func TestParseSourceRecommendationsToleratesFence(t *testing.T) {
	raw := "```json\n{\"sources\":[{\"company\":\"A\",\"ats\":\"greenhouse\",\"token\":\"a\"}]}\n```"
	c, err := parseSourceRecommendations(raw)
	if err != nil || len(c) != 1 || c[0].Company != "A" {
		t.Fatalf("fence parse: %+v %v", c, err)
	}
	// 前后有解释文字也应取第一个 JSON 对象。
	raw = "Here are candidates:\n{\"sources\":[{\"company\":\"B\",\"ats\":\"lever\",\"token\":\"b\"}]}\nDone."
	c, err = parseSourceRecommendations(raw)
	if err != nil || len(c) != 1 {
		t.Fatalf("explanation parse: %+v %v", c, err)
	}
	_ = json.Valid([]byte(raw))
}

func TestAutoRecommendConfig(t *testing.T) {
	svc, db := testSvc(t)
	enabled, min := AutoRecommendConfig(db)
	if enabled || min != 6 {
		t.Fatalf("默认 auto recommend=%v min=%d, want false/6", enabled, min)
	}
	now := "2026-11-17T00:00:00Z"
	_, _ = db.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES('jobs.auto_recommend_enabled','true',?)`, now)
	_, _ = db.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES('jobs.auto_recommend_min_sources','99',?)`, now)
	enabled, min = AutoRecommendConfig(db)
	if !enabled || min != 20 {
		t.Fatalf("auto recommend 读取/钳制错误: %v/%d", enabled, min)
	}
	_ = svc
}
