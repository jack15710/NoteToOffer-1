package growthos

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/secretbox"
	"pivotpath/server/internal/store"
)

func redditSvc(t *testing.T, handler http.Handler) (*Service, *store.Store, *httptest.Server) {
	st, err := store.Open(filepath.Join(t.TempDir(), "reddit.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	svc := New(st.DB, nil)
	box, err := secretbox.New([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	svc.Secrets = box
	svc.Reddit = &RedditClient{OAuthBase: srv.URL, APIBase: srv.URL, UserAgent: "test-ua", HTTP: srv.Client()}
	return svc, st, srv
}

func seedApprovedContent(t *testing.T, svc *Service) string {
	t.Helper()
	variants, err := svc.GenerateContent(nil, ContentBrief{Platform: "reddit", Brief: "大二找第一份实习最容易踩的 3 个坑", Variants: 1})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if _, err := svc.ApproveContent(variants[0].ID, "tester"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	return variants[0].ID
}

func fakeReddit(t *testing.T, submitStatus int) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/access_token", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "tok", "expires_in": 3600})
	})
	mux.HandleFunc("/api/v1/me", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"name": "studentdev", "link_karma": 120, "comment_karma": 30,
			"created_utc": time.Now().Add(-400 * 24 * time.Hour).Unix()})
	})
	mux.HandleFunc("/api/submit", func(w http.ResponseWriter, r *http.Request) {
		if submitStatus != 200 {
			w.WriteHeader(submitStatus)
			_, _ = w.Write([]byte(`{"error":"rate"}`))
			return
		}
		_ = r.ParseForm()
		if r.FormValue("sr") == "" || r.FormValue("title") == "" || r.FormValue("kind") != "self" {
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"json": map[string]any{
			"errors": []any{},
			"data":   map[string]any{"url": "https://www.reddit.com/r/college/comments/abc123/test/", "id": "abc123"},
		}})
	})
	mux.HandleFunc("/r/college/comments/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>ok</html>"))
	})
	return mux
}

func TestRedditDirectPublishLiveURL(t *testing.T) {
	svc, st, _ := redditSvc(t, fakeReddit(t, 200))
	acc, err := svc.ConnectReddit(nil, RedditConnectInput{Mode: "user_app", Username: "studentdev",
		ClientID: "cid", ClientSecret: "csec", RefreshToken: "rtok", DefaultSubreddit: "college"})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if acc.Karma < 100 || acc.AgeDays < 300 {
		t.Fatalf("connect 未回填 karma/age: %+v", acc)
	}
	t.Logf("account view: %+v", acc)
	cid := seedApprovedContent(t, svc)
	post, err := svc.Schedule(cid, "reddit", ts(time.Now().UTC().Add(-time.Minute)))
	if err != nil {
		t.Fatalf("schedule: %v", err)
	}
	got, err := svc.PublishPost(nil, post.ID)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if got.Status != "published" || !strings.Contains(got.LiveURL, "reddit.com/r/college/comments/") {
		var lastErr, detail string
		_ = st.DB.QueryRow(`SELECT last_error FROM scheduled_posts WHERE id=?`, post.ID).Scan(&lastErr)
		_ = st.DB.QueryRow(`SELECT detail FROM post_attempts WHERE post_id=? ORDER BY rowid DESC LIMIT 1`, post.ID).Scan(&detail)
		t.Fatalf("直发未回填 live URL: %+v lastErr=%q detail=%q", got, lastErr, detail)
	}
	var attempts int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM post_attempts WHERE post_id=? AND result='published'`, post.ID).Scan(&attempts)
	if attempts != 1 {
		t.Fatalf("审计应 1 条: %d", attempts)
	}
}

func TestRedditRateLimitedFallsBackToAssisted(t *testing.T) {
	svc, st, _ := redditSvc(t, fakeReddit(t, 429))
	if _, err := svc.ConnectReddit(nil, RedditConnectInput{Mode: "user_app", Username: "studentdev",
		ClientID: "cid", ClientSecret: "csec", RefreshToken: "rtok", DefaultSubreddit: "college"}); err != nil {
		t.Fatal(err)
	}
	cid := seedApprovedContent(t, svc)
	post, _ := svc.Schedule(cid, "reddit", ts(time.Now().UTC().Add(-time.Minute)))
	got, err := svc.PublishPost(nil, post.ID)
	if err != nil {
		t.Fatalf("429 应降级 assisted 而不是报错: %v", err)
	}
	if got.Status != "assisted_pending" {
		t.Fatalf("应转 assisted_pending: %+v", got)
	}
	var tasks int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM ops_tasks WHERE kind='reddit_warming'`).Scan(&tasks)
	if tasks == 0 {
		t.Fatal("未生成养号/人工待办")
	}
}

func TestRedditNewAccountSkipsDirect(t *testing.T) {
	svc, _, _ := redditSvc(t, fakeReddit(t, 200))
	if _, err := svc.ConnectReddit(nil, RedditConnectInput{Mode: "user_app", Username: "newbie",
		ClientID: "cid", ClientSecret: "csec", RefreshToken: "rtok", DefaultSubreddit: "college"}); err != nil {
		t.Fatal(err)
	}
	// 模拟新号：karma 0 / age 3 天
	if _, err := svc.DB.Exec(`UPDATE social_accounts SET karma=0, account_created_utc=?`, time.Now().Add(-3*24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	cid := seedApprovedContent(t, svc)
	post, _ := svc.Schedule(cid, "reddit", ts(time.Now().UTC().Add(-time.Minute)))
	got, err := svc.PublishPost(nil, post.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "assisted_pending" {
		t.Fatalf("新号应转 assisted: %+v", got)
	}
}
