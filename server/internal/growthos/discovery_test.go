package growthos

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/store"
)

func discoverySvc(t *testing.T) (*Service, *store.Store) {
	st, err := store.Open(filepath.Join(t.TempDir(), "disc.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return New(st.DB, nil), st
}

func TestDiscoveryRedditAndHN(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/subreddits/search.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"children": []any{
			map[string]any{"data": map[string]any{"display_name": "college", "subscribers": 1200000,
				"public_description": "College life and internships", "over18": false}},
			map[string]any{"data": map[string]any{"display_name": "cscareerquestions", "subscribers": 900000,
				"public_description": "CS internships", "over18": false}},
		}}})
	})
	mux.HandleFunc("/api/v1/search", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"hits": []any{
			map[string]any{"title": "Show HN: resume helper for students", "url": "https://example.com/x",
				"objectID": "1", "points": 120, "num_comments": 30, "author": "alice"},
		}})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	svc, st := discoverySvc(t)
	dc := &DiscoveryClient{RedditBase: srv.URL, HNBase: srv.URL, UserAgent: "test", HTTP: srv.Client()}
	opps, err := dc.DiscoverReddit(context.Background(), "internship", 10)
	if err != nil || len(opps) != 2 {
		t.Fatalf("reddit discovery: %v %d", err, len(opps))
	}
	if opps[0].Community != "r/college" || opps[0].MemberCount != 1200000 || !strings.Contains(opps[0].RulesURL, "/about/rules") {
		t.Fatalf("reddit 解析错误: %+v", opps[0])
	}
	hn, err := dc.DiscoverHN(context.Background(), "resume", 10)
	if err != nil || len(hn) != 1 || hn[0].Platform != "hackernews" {
		t.Fatalf("hn discovery: %v %+v", err, hn)
	}
	saved, err := svc.SaveOpportunities(append(opps, hn...))
	if err != nil || saved != 3 {
		t.Fatalf("入库失败: %v saved=%d", err, saved)
	}
	// 幂等：再存一次不新增
	if again, _ := svc.SaveOpportunities(opps); again > 0 {
		t.Fatalf("重复入库应去重: %d", again)
	}
	list, err := svc.ListOpportunities("reddit", 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("列表错误: %v %d", err, len(list))
	}
	var n int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM growth_opportunities`).Scan(&n)
	if n != 3 {
		t.Fatalf("机会库应 3 条: %d", n)
	}
}

func TestOutreachDraftAndCopy(t *testing.T) {
	svc, _ := discoverySvc(t)
	o, err := svc.AddOpportunityManual("reddit", "r/college", "https://www.reddit.com/r/college/", "mods@college.edu", "mod team")
	if err != nil {
		t.Fatal(err)
	}
	d, err := svc.DraftOutreach(context.Background(), o.ID, "email", "ask mods about self-promo rules")
	if err != nil {
		t.Fatalf("draft: %v", err)
	}
	if d.Status != "draft" || !strings.Contains(d.Body, "rules") {
		t.Fatalf("草稿内容错误: %+v", d)
	}
	// 没有 Resend key → copy_ready + mailto
	got, err := svc.SendOrCopyOutreach(context.Background(), d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "copy_ready" || !strings.HasPrefix(got.MailtoURL, "mailto:mods@college.edu") {
		t.Fatalf("无供应商应 copy_ready: %+v", got)
	}
	if len(got.CopyBlocks) < 2 {
		t.Fatalf("应返回可复制素材: %+v", got.CopyBlocks)
	}
}
