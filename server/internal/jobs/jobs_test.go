package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

func testSvc(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return New(st.DB), st.DB
}

func TestNormalizeEmployer(t *testing.T) {
	cases := map[string]string{
		"Stripe":                     "STRIPE",
		"STRIPE, INC.":               "STRIPE",
		"Spotify":                    "SPOTIFY",
		"Spotify USA Inc":            "SPOTIFY",
		"Notion":                     "NOTION",
		"Notion Labs Inc":            "NOTION",
		"GOBRANDS INC DBA GOPUFF":    "GOPUFF",
		"Gopuff":                     "GOPUFF",
		"AMAZON.COM SERVICES LLC":    "AMAZON COM SERVICES",
		"Meta Platforms, Inc.":       "META PLATFORMS",
		"  Figma   Inc  ":            "FIGMA",
		"The New York Times Company": "NEW YORK TIMES",
		"Datadog, Inc.":              "DATADOG",
	}
	for in, want := range cases {
		if got := NormalizeEmployer(in); got != want {
			t.Fatalf("NormalizeEmployer(%q)=%q, want %q", in, got, want)
		}
	}
}

func TestHTMLToText(t *testing.T) {
	raw := `&lt;h2&gt;Who we are&lt;/h2&gt;&lt;p&gt;Stripe &amp;amp; Co &amp;lt;3&lt;/p&gt;&lt;ul&gt;&lt;li&gt;Go&lt;/li&gt;&lt;li&gt;Kubernetes&lt;/li&gt;&lt;/ul&gt;`
	got := HTMLToText(raw)
	for _, want := range []string{"Who we are", "Stripe & Co", "• Go", "• Kubernetes"} {
		if !strings.Contains(got, want) {
			t.Fatalf("HTMLToText 缺少 %q:\n%s", want, got)
		}
	}
	for _, tag := range []string{"<h2>", "<p>", "<li>", "&lt;", "&amp;"} {
		if strings.Contains(got, tag) {
			t.Fatalf("HTML 未清理干净（%s）：%q", tag, got)
		}
	}
}

func TestParseGreenhouseAndLever(t *testing.T) {
	gh := `{"jobs":[
	 {"id":101,"title":"Backend Engineer","absolute_url":"https://stripe.com/jobs/1",
	  "company_name":"Stripe","location":{"name":"Remote - USA"},"first_published":"2026-11-01T10:00:00-04:00",
	  "content":"&lt;p&gt;Go, Kubernetes and PostgreSQL&lt;/p&gt;"},
	 {"id":102,"title":"No URL","absolute_url":"","location":{"name":"NY"}}
	]}`
	postings, fetched, err := parseGreenhouse(Source{Type: SourceGreenhouse, Token: "stripe", Company: "Stripe", Enabled: true}, []byte(gh))
	if err != nil || fetched != 2 {
		t.Fatalf("parseGreenhouse err=%v fetched=%d", err, fetched)
	}
	if len(postings) != 1 {
		t.Fatalf("缺 URL 的岗位应丢弃，got %d", len(postings))
	}
	p := postings[0]
	if p.Remote != true || !strings.HasPrefix(p.PostedAt, "2026-11-01T14:00:00") {
		t.Fatalf("remote/posted_at 解析错误: %+v", p)
	}
	if !contains(p.Skills, "Go") || !contains(p.Skills, "Kubernetes") {
		t.Fatalf("skills 解析错误: %v", p.Skills)
	}
	if p.DedupeHash == "" || jobID("greenhouse", "101") == "" {
		t.Fatal("dedupe_hash/job id 不能为空")
	}

	lv := `[{"id":"abc","text":"Product Designer","hostedUrl":"https://jobs.lever.co/spotify/abc",
	 "createdAt":"1792767640768","workplaceType":"remote",
	 "categories":{"location":"New York, NY","allLocations":["New York, NY","Remote - USA"]},
	 "descriptionPlain":"Figma, UX and user research",
	 "lists":[{"text":"What You'll Do","content":"<ul><li>Design systems</li></ul>"}]}]`
	lp, lf, err := parseLever(Source{Type: SourceLever, Token: "spotify", Company: "Spotify", Enabled: true}, []byte(lv))
	if err != nil || lf != 1 || len(lp) != 1 {
		t.Fatalf("parseLever err=%v fetched=%d out=%d", err, lf, len(lp))
	}
	l := lp[0]
	if l.Remote != true || !strings.Contains(l.Location, "Remote - USA") || !strings.Contains(l.Description, "Design systems") {
		t.Fatalf("Lever 解析错误: %+v", l)
	}
	if !contains(l.Skills, "Figma") {
		t.Fatalf("Lever skills: %v", l.Skills)
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func TestIngestDedupesAndDeactivates(t *testing.T) {
	svc, db := testSvc(t)
	ghBody := `{"jobs":[
	 {"id":1,"title":"Backend Engineer","absolute_url":"https://example.com/1","location":{"name":"San Francisco, CA"},"content":"Go and Kubernetes"},
	 {"id":2,"title":"Data Scientist","absolute_url":"https://example.com/2","location":{"name":"Remote - USA"},"content":"Python and machine learning"}
	]}`
	lvBody := `[{"id":"l1","text":"Product Designer","hostedUrl":"https://jobs.lever.co/x/l1",
	 "categories":{"location":"New York, NY"},"descriptionPlain":"Figma and UX"}]`
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/boards/alpha/jobs", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(ghBody)) })
	mux.HandleFunc("/v0/postings/beta", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(lvBody)) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	svc.GreenhouseBase = srv.URL
	svc.LeverBase = srv.URL
	sources := []Source{
		{Type: SourceGreenhouse, Token: "alpha", Company: "Alpha", Enabled: true},
		{Type: SourceLever, Token: "beta", Company: "Beta", Enabled: true},
		{Type: SourceGreenhouse, Token: "off", Company: "Off", Enabled: false},
	}
	rep := svc.Ingest(context.Background(), sources)
	if len(rep.Sources) != 3 || rep.Inserted != 3 || rep.TotalFetched != 3 {
		t.Fatalf("第一次 ingest: %+v", rep)
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM job_postings`).Scan(&n)
	if n != 3 {
		t.Fatalf("job_postings=%d, want 3", n)
	}
	// 重复 ingest：不新增、全部走 update。
	rep2 := svc.Ingest(context.Background(), sources)
	if rep2.Inserted != 0 || rep2.Updated != 3 {
		t.Fatalf("重复 ingest 应 0 新增/3 更新: %+v", rep2)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM job_postings`).Scan(&n)
	if n != 3 {
		t.Fatalf("重复 ingest 后行数=%d, want 3（dedupe 失败）", n)
	}
	// 源里只剩 1 条：另一条应 active=0（不删历史）。
	ghBody = `{"jobs":[{"id":1,"title":"Backend Engineer","absolute_url":"https://example.com/1","location":{"name":"San Francisco, CA"},"content":"Go"}]}`
	rep3 := svc.Ingest(context.Background(), sources)
	// r72：一次未出现不立即下架；连续 stale_days(默认3) 后 MarkStale 才 active=0。
	if rep3.Deactivated != 0 {
		t.Fatalf("未到 stale_days 不应下线，got %+v", rep3)
	}
	var active int
	_ = db.QueryRow(`SELECT COUNT(*) FROM job_postings WHERE source='greenhouse' AND active=1`).Scan(&active)
	if active != 2 {
		t.Fatalf("greenhouse active=%d, want 2", active)
	}
	old := time.Now().UTC().Add(-4 * 24 * time.Hour).Format(time.RFC3339)
	if _, err := db.Exec(`UPDATE job_postings SET last_seen_at=? WHERE source='greenhouse' AND source_job_id='2'`, old); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.MarkStale(3); err != nil {
		t.Fatal(err)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM job_postings WHERE source='greenhouse' AND active=1`).Scan(&active)
	if active != 1 {
		t.Fatalf("stale 后 greenhouse active=%d, want 1", active)
	}
}

func TestIngestSourceErrorDoesNotBlockOthers(t *testing.T) {
	svc, db := testSvc(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/boards/bad/jobs", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", 500) })
	mux.HandleFunc("/v1/boards/good/jobs", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"jobs":[{"id":9,"title":"Engineer","absolute_url":"https://example.com/9","content":"Go"}]}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	svc.GreenhouseBase = srv.URL
	rep := svc.Ingest(context.Background(), []Source{
		{Type: SourceGreenhouse, Token: "bad", Company: "Bad", Enabled: true},
		{Type: SourceGreenhouse, Token: "good", Company: "Good", Enabled: true},
	})
	if len(rep.Sources) != 2 || rep.Sources[0].Status != "error" || rep.Sources[1].Status != "ok" || rep.Inserted != 1 {
		t.Fatalf("单源失败不应影响其它源: %+v", rep)
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM job_postings`).Scan(&n)
	if n != 1 {
		t.Fatalf("good 源应写入 1 条，got %d", n)
	}
}

func TestSourceConfigValidation(t *testing.T) {
	svc, db := testSvc(t)
	// 默认键不存在时用内置默认（9 个源）。
	list, err := LoadSources(db)
	if err != nil || len(list) != 9 {
		t.Fatalf("默认源 = %d, err=%v", len(list), err)
	}
	if _, err := svc.UpsertSource("tester", Source{Type: "workday", Token: "x", Company: "X", Enabled: true}); err == nil {
		t.Fatal("不支持的源类型应报错")
	}
	if _, err := svc.UpsertSource("tester", Source{Type: "greenhouse", Token: "bad token!", Company: "X", Enabled: true}); err == nil {
		t.Fatal("非法 token 应报错")
	}
	list, err = svc.UpsertSource("tester", Source{Type: "greenhouse", Token: "example", Company: "Example", Enabled: true})
	if err != nil || len(list) != 10 {
		t.Fatalf("新增源失败: %d %v", len(list), err)
	}
	list, err = svc.UpsertSource("tester", Source{Type: "greenhouse", Token: "example", Company: "Example 2", Enabled: false})
	if err != nil || len(list) != 10 {
		t.Fatalf("编辑源不应新增: %d %v", len(list), err)
	}
	var found Source
	for _, s := range list {
		if s.Token == "example" {
			found = s
		}
	}
	if found.Company != "Example 2" || found.Enabled {
		t.Fatalf("编辑未生效: %+v", found)
	}
	if _, err := svc.DeleteSource("tester", "greenhouse", "example"); err != nil {
		t.Fatal(err)
	}
	var audits int
	_ = db.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action IN ('jobs_source_upsert','jobs_source_delete')`).Scan(&audits)
	if audits < 3 {
		t.Fatalf("审计行数=%d，want >=3", audits)
	}
}

func TestH1BIngestAndLookup(t *testing.T) {
	svc, db := testSvc(t)
	csvBody := `"Fiscal Year",Employer,"Initial Approval","Initial Denial","Continuing Approval","Continuing Denial",NAICS,"Tax ID",State,City,ZIP
2023,"STRIPE, INC.",7,0,48,4,52,5600,CA,SOUTH SAN FRANCISCO,94080
2023,"STRIPE, INC.",0,0,9,0,52,5600,NY,NEW YORK,10001
2023,"GOBRANDS INC DBA GOPUFF",0,0,10,0,44,1234,CA,SAN FRANCISCO,94107
2023,"AMAZON.COM SERVICES LLC",2,0,30,1,51,1111,WA,SEATTLE,98101
2023,"UNKNOWN CO",0,0,0,0,99,9999,,,`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(csvBody))
	}))
	defer srv.Close()
	svc.H1BCSVURL = srv.URL
	rep, err := svc.IngestH1B(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Rows != 5 || rep.Parsed != 5 || rep.Employers != 4 || rep.Imported != 5 {
		t.Fatalf("H-1B report=%+v", rep)
	}
	m := svc.LookupH1B("Stripe")
	if m.Signal != "history" || m.Approvals != 64 || m.FiscalYear != 2023 {
		t.Fatalf("Stripe H-1B=%+v, want history 64 FY2023", m)
	}
	if m := svc.LookupH1B("Gopuff"); m.Signal != "history" || m.Approvals != 10 {
		t.Fatalf("Gopuff H-1B=%+v", m)
	}
	if m := svc.LookupH1B("Amazon"); m.Signal != "history" || m.Approvals != 32 {
		t.Fatalf("Amazon 别名 H-1B=%+v", m)
	}
	if m := svc.LookupH1B("Notion"); m.Signal != "unknown" || m.Approvals != 0 {
		t.Fatalf("Notion 未命中应 unknown: %+v", m)
	}
	// 重复导入不翻倍（按 FY 整体替换）。
	if _, err := svc.IngestH1B(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	var rows int
	_ = db.QueryRow(`SELECT COUNT(*) FROM h1b_employers`).Scan(&rows)
	if rows != 5 {
		t.Fatalf("重复导入后 h1b rows=%d, want 5", rows)
	}
	if m := svc.LookupH1B("Stripe"); m.Approvals != 64 {
		t.Fatalf("重复导入后获批数翻倍: %+v", m)
	}

	// 岗位 visa_signal 刷新：Stripe -> history，Notion -> unknown。
	now := time.Now().UTC().Format(time.RFC3339)
	for i, company := range []string{"Stripe", "Notion"} {
		id := fmt.Sprintf("job_%d", i)
		_, err := db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,fetched_at,dedupe_hash,created_at)
			VALUES(?,?,?,?,?,?,?,?)`, id, "greenhouse", fmt.Sprintf("s%d", i), company, "Engineer", now, id, now)
		if err != nil {
			t.Fatal(err)
		}
	}
	if n, err := svc.RefreshVisaSignals(context.Background()); err != nil || n < 2 {
		t.Fatalf("RefreshVisaSignals n=%d err=%v", n, err)
	}
	var sig, title string
	_ = db.QueryRow(`SELECT visa_signal,title FROM job_postings WHERE company='Stripe'`).Scan(&sig, &title)
	if sig != "history" {
		t.Fatalf("Stripe visa_signal=%s", sig)
	}
	_ = db.QueryRow(`SELECT visa_signal FROM job_postings WHERE company='Notion'`).Scan(&sig)
	if sig != "unknown" {
		t.Fatalf("Notion 未命中必须是 unknown（不能 no_sponsor），got %s", sig)
	}
}

func TestH1BAliasCRUD(t *testing.T) {
	svc, db := testSvc(t)
	aliases, err := svc.UpsertAlias("tester", "Acme", "ACME CORPORATION")
	if err != nil || aliases["Acme"] != "ACME CORPORATION" {
		t.Fatalf("alias upsert: %v %v", aliases, err)
	}
	// 大小写不同的同名 key 应替换而不是重复。
	aliases, err = svc.UpsertAlias("tester", "ACME", "ACME LLC")
	if err != nil || len(aliases) != 1 {
		t.Fatalf("alias dedupe: %v %v", aliases, err)
	}
	if _, err := svc.DeleteAlias("tester", "acme"); err != nil {
		t.Fatal(err)
	}
	aliases, _ = svc.ListAliases()
	if len(aliases) != 0 {
		t.Fatalf("alias delete 后仍有: %v", aliases)
	}
	var audits int
	_ = db.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action IN ('jobs_alias_upsert','jobs_alias_delete')`).Scan(&audits)
	if audits < 3 {
		t.Fatalf("alias 审计=%d, want >=3", audits)
	}
}

func TestSearchFiltersPaginationAndSave(t *testing.T) {
	svc, db := testSvc(t)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc','acc@test.local',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	insert := func(id, company, title, loc, desc, skills, posted string, remote int) {
		_, err := db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,location,remote,url,description,posted_at,fetched_at,active,dedupe_hash,skills_json,visa_signal,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,1,?,?,?,?)`, id, "greenhouse", id, company, title, loc, remote,
			"https://example.com/"+id, desc, posted, now, id, skills, "unknown", now)
		if err != nil {
			t.Fatal(err)
		}
	}
	insert("job_1", "Stripe", "Senior Backend Engineer", "San Francisco, CA", "Go Kubernetes PostgreSQL distributed systems", `["Go","Kubernetes","PostgreSQL"]`, "2026-11-10T00:00:00Z", 0)
	insert("job_2", "Airbnb", "Data Scientist", "Remote - USA", "Python machine learning SQL", `["Python","Machine Learning","SQL"]`, "2026-11-12T00:00:00Z", 1)
	insert("job_3", "Figma", "Product Designer", "New York, NY", "Figma UX user research", `["Figma","UX"]`, "2026-11-11T00:00:00Z", 0)
	insert("job_4", "Coinbase", "Backend Engineer", "Remote - United States", "Go API microservices", `["Go","API"]`, "2026-11-09T00:00:00Z", 1)
	insert("job_5", "Reddit", "Marketing Manager", "London, United Kingdom", "Marketing growth SEO", `["Marketing","SEO"]`, "2026-11-08T00:00:00Z", 0)

	page, err := svc.Search(context.Background(), "acc", Filter{Q: "backend"})
	if err != nil || len(page.Items) != 2 || page.Total != 2 {
		t.Fatalf("q=backend: %+v err=%v", page, err)
	}
	if page.Items[0].ID != "job_1" {
		t.Fatalf("title 命中应排前，got %+v", page.Items)
	}
	for _, q := range []string{"", "United States", "CA"} {
		p, err := svc.Search(context.Background(), "acc", Filter{Location: q})
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Items) == 0 {
			t.Fatalf("location=%q 应至少 1 条", q)
		}
		for _, it := range p.Items {
			if q == "United States" && strings.Contains(it.Location, "London") {
				t.Fatalf("US 过滤混入非美地点: %s", it.Location)
			}
		}
	}
	pVis, err := svc.Search(context.Background(), "acc", Filter{Q: "backend", Visa: "history"})
	if err != nil {
		t.Fatal(err)
	}
	// 测试数据全是 unknown；history 过滤应为 0（不能因为占位符错位返回错行）。
	if len(pVis.Items) != 0 || pVis.Total != 0 {
		t.Fatalf("visa=history 过滤错误: %+v", pVis)
	}
	_, _ = db.Exec(`UPDATE job_postings SET visa_signal='history' WHERE id IN ('job_1','job_4')`)
	pVis, _ = svc.Search(context.Background(), "acc", Filter{Q: "backend", Visa: "history"})
	if pVis.Total != 2 || len(pVis.Items) != 2 {
		t.Fatalf("visa=history 过滤/占位符顺序错误: %+v", pVis)
	}
	pLoc, _ := svc.Search(context.Background(), "acc", Filter{Q: "backend", Location: "CA"})
	if pLoc.Total != 1 || len(pLoc.Items) != 1 || pLoc.Items[0].ID != "job_1" {
		t.Fatalf("q+location 占位符顺序错误: %+v", pLoc)
	}
	pRemote, _ := svc.Search(context.Background(), "acc", Filter{Remote: true})
	if len(pRemote.Items) != 2 {
		t.Fatalf("remote 过滤=%d, want 2", len(pRemote.Items))
	}
	pLimit, _ := svc.Search(context.Background(), "acc", Filter{Limit: 2})
	if len(pLimit.Items) != 2 || pLimit.NextCursor == "" {
		t.Fatalf("分页首页: %+v", pLimit)
	}
	pNext, err := svc.Search(context.Background(), "acc", Filter{Limit: 2, Cursor: pLimit.NextCursor})
	if err != nil || len(pNext.Items) != 2 || pNext.Items[0].ID == pLimit.Items[0].ID {
		t.Fatalf("分页第二页: %+v err=%v", pNext, err)
	}
	if _, err := svc.Search(context.Background(), "acc", Filter{Cursor: "not-base64"}); err != ErrBadCursor {
		t.Fatalf("非法 cursor err=%v, want ErrBadCursor", err)
	}

	// 简历技能加分（不改变筛选条件）。
	_, _ = db.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,full_text,text_hash,created_at)
		VALUES('ver_1','acc','dig_1','upload','','Go Kubernetes AWS','h1',?)`, now)
	pResume, err := svc.Search(context.Background(), "acc", Filter{ResumeID: "ver_1"})
	if err != nil || len(pResume.ResumeSkills) == 0 || pResume.Items[0].ID != "job_1" {
		t.Fatalf("简历匹配: %+v err=%v", pResume, err)
	}
	if _, err := svc.Search(context.Background(), "other", Filter{ResumeID: "ver_1"}); err != ErrNotFound {
		t.Fatalf("他人简历必须 404, err=%v", err)
	}

	// 详情：JD 原文 + 匹配理由 + H-1B unknown 免责声明。
	d, err := svc.Get(context.Background(), "acc", "job_1", Filter{Q: "backend"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(d.Description, "Kubernetes") || !strings.Contains(d.MatchReason, "标题命中") {
		t.Fatalf("detail: %+v", d)
	}
	if d.VisaSignal != "unknown" || !strings.Contains(d.H1BNote, "不代表不 sponsor") {
		t.Fatalf("detail visa: %+v", d)
	}
	if _, err := svc.Get(context.Background(), "acc", "job_missing", Filter{}); err != ErrNotFound {
		t.Fatalf("404 want ErrNotFound, got %v", err)
	}

	// 保存幂等：第二次 created=false；applied 不降级。
	r1, err := svc.Save("acc", "job_1", "saved")
	if err != nil || !r1.Saved || !r1.Created {
		t.Fatalf("首次 save: %+v %v", r1, err)
	}
	r2, err := svc.Save("acc", "job_1", "saved")
	if err != nil || r2.Created {
		t.Fatalf("重复 save 应幂等: %+v %v", r2, err)
	}
	r3, err := svc.Save("acc", "job_1", "applied")
	if err != nil || r3.Status != "applied" {
		t.Fatalf("applied: %+v %v", r3, err)
	}
	r4, _ := svc.Save("acc", "job_1", "saved")
	if r4.Status != "applied" {
		t.Fatalf("applied 不应降级: %+v", r4)
	}
	var saves int
	_ = db.QueryRow(`SELECT COUNT(*) FROM job_saves WHERE account_id='acc' AND job_id='job_1'`).Scan(&saves)
	if saves != 1 {
		t.Fatalf("job_saves 行数=%d, want 1", saves)
	}
	dp, _ := svc.Search(context.Background(), "acc", Filter{Q: "backend"})
	if len(dp.Items) == 0 || !dp.Items[0].Saved || dp.Items[0].SaveStatus != "applied" {
		t.Fatalf("列表应带收藏状态: %+v", dp.Items)
	}
	if _, err := svc.Save("acc", "job_missing", "saved"); err != ErrNotFound {
		t.Fatalf("保存不存在岗位 err=%v", err)
	}
	if _, err := svc.Save("acc", "job_1", "weird"); err == nil {
		t.Fatal("非法 status 应报错")
	}
}

func TestAdminListAndDeactivate(t *testing.T) {
	svc, db := testSvc(t)
	now := time.Now().UTC().Format(time.RFC3339)
	for i := 0; i < 3; i++ {
		id := fmt.Sprintf("job_%d", i)
		_, _ = db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,fetched_at,dedupe_hash,created_at)
			VALUES(?,?,?,?,?,?,?,?)`, id, "greenhouse", id, "Stripe", "Engineer", now, id, now)
	}
	page, err := svc.AdminList(context.Background(), AdminFilter{Limit: 2})
	if err != nil || page.Total != 3 || len(page.Items) != 2 {
		t.Fatalf("AdminList: %+v err=%v", page, err)
	}
	if err := svc.SetJobActive("tester", "job_0", false); err != nil {
		t.Fatal(err)
	}
	active := true
	p2, _ := svc.AdminList(context.Background(), AdminFilter{Active: &active})
	if p2.Total != 2 {
		t.Fatalf("下架后 active total=%d, want 2", p2.Total)
	}
	var a int
	_ = db.QueryRow(`SELECT active FROM job_postings WHERE id='job_0'`).Scan(&a)
	if a != 0 {
		t.Fatalf("job_0 active=%d", a)
	}
	var audit int
	_ = db.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action='job_deactivate'`).Scan(&audit)
	if audit != 1 {
		t.Fatalf("下架审计=%d", audit)
	}
}

func TestStatsCounts(t *testing.T) {
	svc, db := testSvc(t)
	now := time.Now().UTC().Format(time.RFC3339)
	for i, comp := range []string{"Stripe", "Unknown"} {
		id := fmt.Sprintf("job_%d", i)
		_, _ = db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,fetched_at,dedupe_hash,created_at,visa_signal)
			VALUES(?,?,?,?,?,?,?,?,?)`, id, "greenhouse", id, comp, "Engineer", now, id, now, "unknown")
	}
	st, err := svc.Stats(context.Background())
	if err != nil || st.ActiveJobs != 2 || st.HistoryJobs != 0 {
		t.Fatalf("stats: %+v err=%v", st, err)
	}
	if len(st.UnmatchedCompanies) != 2 {
		t.Fatalf("unmatched=%+v", st.UnmatchedCompanies)
	}
	_, _ = json.Marshal(st)
}
