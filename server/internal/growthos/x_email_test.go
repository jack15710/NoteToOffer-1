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

func xsvc(t *testing.T, h http.Handler) (*Service, *store.Store) {
	st, err := store.Open(filepath.Join(t.TempDir(), "x.db"))
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	svc := New(st.DB, nil)
	box, _ := secretbox.New([]byte("0123456789abcdef0123456789abcdef"))
	svc.Secrets = box
	svc.X = &XClient{OAuthBase: srv.URL, APIBase: srv.URL, ClientID: "cid", HTTP: srv.Client()}
	return svc, st
}

func fakeX() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/2/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "refresh_token": "rt", "expires_in": 7200, "username": "studentdev"})
	})
	mux.HandleFunc("/2/users/me", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"username": "studentdev"}})
	})
	mux.HandleFunc("/2/tweets", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"id": "1234567890"}})
	})
	return mux
}

func TestXPublishAndEmail(t *testing.T) {
	svc, st := xsvc(t, fakeX())
	// PKCE 授权 URL
	u, err := svc.XStartURL("https://example.com/cb")
	if err != nil || !strings.Contains(u, "code_challenge_method=S256") { t.Fatalf("start: %v %s", err, u) }
	state := ""
	_ = st.DB.QueryRow(`SELECT state FROM oauth_states ORDER BY rowid DESC LIMIT 1`).Scan(&state)
	if _, err := svc.XCallback(nil, state, "code123"); err != nil { t.Fatalf("callback: %v", err) }
	// 直发
	cid := seedApprovedContent(t, svc)
	post, _ := svc.Schedule(cid, "x", ts(time.Now().UTC().Add(-time.Minute)))
	got, err := svc.PublishPost(nil, post.ID)
	if err != nil { t.Fatalf("publish: %v", err) }
	if got.Status != "published" || !strings.Contains(got.LiveURL, "x.com/i/web/status/1234567890") {
		t.Fatalf("X 直发失败: %+v", got)
	}
	// 邮件：无供应商 → 501 语义
	if _, err := svc.SendEmail("a@demo.edu", "hi", "body"); err == nil { t.Fatal("未配置供应商应报错") } else if ce, ok := err.(*CodedError); !ok || ce.Code != "PROVIDER_NOT_CONFIGURED" { t.Fatalf("错误码错误: %v", err) }
	// 注入 sender → sent
	var sentTo, sentSub string
	svc.Mailer = func(to, subject, body string) error { sentTo, sentSub = to, subject; return nil }
	out, err := svc.SendEmail("b@demo.edu", "weekly", "insight + action")
	if err != nil || out["status"] != "sent" || sentTo != "b@demo.edu" || sentSub != "weekly" {
		t.Fatalf("邮件发送失败: %v %+v %s %s", err, out, sentTo, sentSub)
	}
	// 抑制名单拦截
	_ = svc.Suppress("b@demo.edu", "unsubscribe")
	if _, err := svc.SendEmail("b@demo.edu", "x", "y"); err == nil { t.Fatal("抑制名单应拦截") }
}
