package jobs

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedJob(t *testing.T, db *sql.DB, id, company, title, loc, posted string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,location,remote,url,description,posted_at,fetched_at,last_seen_at,active,dedupe_hash,created_at)
		VALUES(?,?,?,?,?,?,0,'https://example.com/'||?, '', '', ?, ?, 1, ?, ?)`,
		id, "greenhouse", id, company, title, loc, id, posted, posted, id, posted); err != nil {
		t.Fatal(err)
	}
}

func TestDirectionCardsDefaultLimitAndDelete(t *testing.T) {
	svc, _ := testSvc(t)
	ctx := context.Background()
	cards, err := svc.ListDirectionCards(ctx, "acc", 5)
	if err != nil || len(cards) != 3 {
		t.Fatalf("默认方向卡=%d err=%v，期望 3", len(cards), err)
	}
	if cards[0].Direction != "engineering" || cards[1].Direction != "marketing" || cards[2].Direction != "admin" {
		t.Fatalf("默认方向顺序=%v", cards)
	}
	// 补到 5。
	if err := svc.AddDirection("acc", "design"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddDirection("acc", "sales"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddDirection("acc", "finance"); err != ErrDirectionLimit {
		t.Fatalf("第 6 张应 DIRECTION_LIMIT，实际 %v", err)
	}
	// 删除后可加。
	if err := svc.DeleteDirection("acc", "design"); err != nil {
		t.Fatal(err)
	}
	if err := svc.AddDirection("acc", "finance"); err != nil {
		t.Fatalf("删除后应可加: %v", err)
	}
}

func TestDirectionCardsCountsAndMixed(t *testing.T) {
	svc, db := testSvc(t)
	now := time.Now().UTC()
	seedJob(t, db, "j1", "Acme", "Backend Engineer", "San Francisco, CA", now.Add(-1*time.Hour).Format(time.RFC3339))
	seedJob(t, db, "j2", "Acme", "Frontend Engineer", "Remote", now.Add(-2*time.Hour).Format(time.RFC3339))
	seedJob(t, db, "j3", "Brand Co", "Growth Marketing Manager", "New York, NY", now.Add(-3*time.Hour).Format(time.RFC3339))
	cards, err := svc.ListDirectionCards(context.Background(), "acc2", 5)
	if err != nil || len(cards) == 0 {
		t.Fatalf("cards err=%v", err)
	}
	if cards[0].Count < 2 || len(cards[0].Items) > 5 {
		t.Fatalf("engineering count=%d items=%d", cards[0].Count, len(cards[0].Items))
	}
	// mixed=2 走 Search 最新两条。
	page, err := svc.Search(context.Background(), "acc2", Filter{Limit: 2})
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("mixed items=%d err=%v", len(page.Items), err)
	}
	if page.Items[0].ID != "j1" {
		t.Fatalf("最新岗位=%s，期望 j1", page.Items[0].ID)
	}
}

func TestCandidateProbeQualityGates(t *testing.T) {
	svc, _ := testSvc(t)
	body := `{"jobs":[
	 {"id":1,"title":"Backend Engineer","absolute_url":"https://example.com/1","location":{"name":"San Francisco, CA"},"content":"Go"},
	 {"id":2,"title":"Data Engineer","absolute_url":"https://example.com/2","location":{"name":"Remote - USA"},"content":"Python"},
	 {"id":3,"title":"Product Manager","absolute_url":"https://example.com/3","location":{"name":"New York, NY"},"content":"Roadmap"}
	]}`
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/boards/goodco/jobs", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) })
	mux.HandleFunc("/v1/boards/headhunt/jobs", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) })
	mux.HandleFunc("/v1/boards/badco/jobs", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", 500) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	svc.GreenhouseBase = srv.URL
	if err := svc.AddCandidate("Good Co", SourceGreenhouse, "goodco", "seed"); err != nil {
		t.Fatal(err)
	}
	list, _ := svc.ListCandidates("pending")
	if len(list) != 1 {
		t.Fatalf("candidates=%d", len(list))
	}
	c, err := svc.ProbeCandidate(context.Background(), list[0].ID)
	if err != nil || c.Status != "approved" {
		t.Fatalf("Good Co 应通过: %+v err=%v", c, err)
	}
	// 猎头词 → 灰名单 pending。
	_ = svc.AddCandidate("Headhunt Partners", SourceGreenhouse, "headhunt", "seed")
	list, _ = svc.ListCandidates("pending")
	var headID string
	for _, x := range list {
		if x.Name == "Headhunt Partners" {
			headID = x.ID
		}
	}
	h, _ := svc.ProbeCandidate(context.Background(), headID)
	if h.Status != "pending" {
		t.Fatalf("猎头应 pending，实际 %s", h.Status)
	}
	// 探测失败 → failed。
	_ = svc.AddCandidate("Bad Co", SourceGreenhouse, "badco", "seed")
	list, _ = svc.ListCandidates("pending")
	var badID string
	for _, x := range list {
		if x.Name == "Bad Co" {
			badID = x.ID
		}
	}
	// r72：失败重试 3 次，超过才进 failed。
	var bc *Candidate
	for i := 0; i < 3; i++ {
		bc, _ = svc.ProbeCandidate(context.Background(), badID)
	}
	if bc.Status != "failed" || len(mustList(svc, "failed")) == 0 {
		t.Fatalf("连续 3 次失败应进 failed: %+v", bc)
	}
}

func mustList(s *Service, status string) []Candidate {
	l, _ := s.ListCandidates(status)
	return l
}

func TestSeedImportDirectSources(t *testing.T) {
	svc, _ := testSvc(t)
	dir := t.TempDir()
	seed := `[{"name":"Good Seed","ats":"greenhouse","token":"goodseed","industry":"saas","open_roles":12},
	 {"name":"Lever Seed","ats":"lever","token":"leverseed","industry":"ai","open_roles":3}]`
	if err := os.WriteFile(filepath.Join(dir, "seed.json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}
	svc.SeedFile = filepath.Join(dir, "seed.json")
	n, err := svc.ImportSeedCompanies(context.Background())
	if err != nil || n != 2 {
		t.Fatalf("seed import n=%d err=%v", n, err)
	}
	list, err := LoadSources(svc.DB)
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, src := range list {
		if src.Token == "goodseed" || src.Token == "leverseed" {
			if !src.Enabled {
				t.Fatalf("seed 源应 active: %+v", src)
			}
			found++
		}
	}
	if found != 2 {
		t.Fatalf("seed sources=%d", found)
	}
}

func TestProbeBatchLimitAndRetries(t *testing.T) {
	svc, _ := testSvc(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/boards/boom/jobs", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", 500) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	svc.GreenhouseBase = srv.URL
	for i := 0; i < 60; i++ {
		_ = svc.AddCandidate("Boom "+string(rune('A'+i%26))+string(rune('a'+i/26)), SourceGreenhouse, "boom", "test")
	}
	n, _ := svc.ProbeBatch(context.Background(), 100) // 上限 50
	if n > 50 {
		t.Fatalf("批次=%d，应 ≤50", n)
	}
	// 重试 3 次后进 failed（每个候选 attempts=3）。
	pending, _ := svc.ListCandidates("pending")
	for _, c := range pending {
		for i := 0; i < 3; i++ {
			_, _ = svc.ProbeCandidate(context.Background(), c.ID)
		}
	}
	failed, _ := svc.ListCandidates("failed")
	if len(failed) == 0 {
		t.Fatal("重试 3 次后应有 failed")
	}
}

func TestSuspiciousJobsAndWhitelist(t *testing.T) {
	svc, db := testSvc(t)
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,location,remote,url,description,posted_at,fetched_at,last_seen_at,active,dedupe_hash,created_at)
		VALUES('s1','greenhouse','s1','Acme','Staffing Recruiter Needed','','0','https://x/1','',?,?,?,1,'h1',?)`, now, now, now, now)
	_, _ = db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,location,remote,url,description,posted_at,fetched_at,last_seen_at,active,dedupe_hash,created_at)
		VALUES('s2','greenhouse','s2','','BACKEND ENGINEER','','0','https://x/2','',?,?,?,1,'h2',?)`, now, now, now, now)
	_, _ = db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,location,remote,url,description,posted_at,fetched_at,last_seen_at,active,dedupe_hash,created_at)
		VALUES('s3','greenhouse','s3','Beta','Engineer','','0','https://x/2','',?,?,?,1,'h3',?)`, now, now, now, now)
	jobs, err := svc.ListSuspiciousJobs(context.Background(), 50)
	if err != nil || len(jobs) < 3 {
		t.Fatalf("suspicious=%d err=%v", len(jobs), err)
	}
	joined := ""
	for _, j := range jobs {
		joined += j.Reasons + ";"
	}
	for _, want := range []string{"staffing_keyword", "empty_company", "title_anomaly", "duplicate_url"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("reasons=%s 缺 %s", joined, want)
		}
	}
	// 白名单跳过。
	if err := svc.WhitelistCompany("Acme"); err != nil {
		t.Fatal(err)
	}
	jobs, _ = svc.ListSuspiciousJobs(context.Background(), 50)
	for _, j := range jobs {
		if j.Company == "Acme" {
			t.Fatalf("白名单公司仍出现: %+v", j)
		}
	}
	// 隐藏审计。
	if err := svc.ModerateJob("ops", "s1", false, "headhunter"); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(1) FROM admin_audit WHERE action='job_moderation_hide_or_restore' AND target='s1' AND admin_id='ops'`).Scan(&n)
	if n != 1 {
		t.Fatalf("audit n=%d", n)
	}
}

func TestDirectionFiltersPushAndNewCount(t *testing.T) {
	svc, db := testSvc(t)
	now := time.Now().UTC()
	seedJob(t, db, "f1", "Acme", "Backend Engineer", "San Francisco, CA", now.Add(-1*time.Hour).Format(time.RFC3339))
	seedJob(t, db, "f2", "Beta", "Backend Engineer", "San Francisco, CA", now.Add(-2*time.Hour).Format(time.RFC3339))
	seedJob(t, db, "f3", "Acme", "Product Manager", "San Francisco, CA", now.Add(-3*time.Hour).Format(time.RFC3339))
	if err := svc.AddDirectionWithFilters("accf", "engineering", "Acme", "Backend", true); err != nil {
		t.Fatal(err)
	}
	cards, err := svc.ListDirectionCards(context.Background(), "accf", 5)
	if err != nil {
		t.Fatal(err)
	}
	var eng *DirectionCard
	for i := range cards {
		if cards[i].Direction == "engineering" {
			eng = &cards[i]
		}
	}
	if eng == nil || eng.CompanyFilter != "Acme" || eng.PositionFilter != "Backend" || !eng.PushEnabled {
		t.Fatalf("card=%+v", eng)
	}
	if eng.Count != 1 || len(eng.Items) != 1 || eng.Items[0].ID != "f1" {
		t.Fatalf("筛选后 count=%d items=%v", eng.Count, eng.Items)
	}
	if err := svc.UpdateDirection("accf", "engineering", nil, nil, boolPtr(false)); err != nil {
		t.Fatal(err)
	}
	cards, _ = svc.ListDirectionCards(context.Background(), "accf", 5)
	if cards[0].PushEnabled {
		t.Fatal("push_enabled 应已关闭")
	}
}

func boolPtr(b bool) *bool { return &b }

func TestDirectionCardsCustomFirstThenDefaults(t *testing.T) {
	svc, _ := testSvc(t)
	// 先落默认三张。
	if _, err := svc.ListDirectionCards(context.Background(), "acc_order", 5); err != nil {
		t.Fatal(err)
	}
	// 新建两个自建方向，最新（design）应排第一。
	if err := svc.AddDirection("acc_order", "sales"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if err := svc.AddDirection("acc_order", "design"); err != nil {
		t.Fatal(err)
	}
	cards, err := svc.ListDirectionCards(context.Background(), "acc_order", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 5 {
		t.Fatalf("cards=%d", len(cards))
	}
	if cards[0].Direction != "design" {
		t.Fatalf("最新自建应第一，实际 %s（%v）", cards[0].Direction, cards)
	}
	for i := 0; i < 2; i++ {
		if cards[i].Direction == "engineering" || cards[i].Direction == "marketing" || cards[i].Direction == "admin" {
			t.Fatalf("默认卡不应排在自建之前: %v", cards)
		}
	}
	if cards[2].Direction != "engineering" {
		t.Fatalf("默认第一张应为 engineering，实际 %v", cards)
	}
}
