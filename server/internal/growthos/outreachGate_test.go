package growthos

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFeedAndContactDiscovery(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/feed.xml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0"?><rss version="2.0"><channel>
<title>CS Internship Weekly</title><link>https://blog.example.com/</link>
<item><title>How to get your first internship</title><link>https://blog.example.com/p1</link></item>
</channel></rss>`))
	})
	mux.HandleFunc("/about", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<html><head><link rel="alternate" type="application/rss+xml" href="/feed.xml"></head>
<body>Contact me: alice@blog.example.com</body></html>`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	svc, _ := discoverySvc(t)
	dc := &DiscoveryClient{UserAgent: "test", HTTP: srv.Client()}
	emails, feeds, err := dc.FindContacts(context.Background(), srv.URL+"/about")
	if err != nil || len(emails) != 1 || !strings.Contains(emails[0], "alice@") {
		t.Fatalf("邮箱提取失败: %v %v", err, emails)
	}
	if len(feeds) != 1 || !strings.HasSuffix(feeds[0], "feed.xml") {
		t.Fatalf("RSS 链接提取失败: %v", feeds)
	}
	feed, err := dc.FetchFeed(context.Background(), feeds[0])
	if err != nil || feed.Title != "CS Internship Weekly" || len(feed.Items) != 1 {
		t.Fatalf("feed 解析失败: %v %+v", err, feed)
	}
	saved, err := svc.SaveBlogOpportunities(feed, emails, feeds[0])
	if err != nil || saved != 1 {
		t.Fatalf("博主机会入库失败: %v %d", err, saved)
	}
	list, _ := svc.ListOpportunities("blog", 10)
	if len(list) != 1 || list[0].Contact != "alice@blog.example.com" {
		t.Fatalf("机会库内容错误: %+v", list)
	}
}

func TestOutreachSuppressionAndFrequency(t *testing.T) {
	svc, st := discoverySvc(t)
	o, _ := svc.AddOpportunityManual("blog", "CS Weekly", "https://blog.example.com/", "bob@blog.example.com", "")
	d, err := svc.DraftOutreach(context.Background(), o.ID, "email", "")
	if err != nil {
		t.Fatal(err)
	}
	// 没有 Resend key → copy_ready（不阻塞），不是 blocked
	got, _ := svc.SendOrCopyOutreach(context.Background(), d.ID)
	if got.Status != "copy_ready" {
		t.Fatalf("未配供应商应 copy_ready: %+v", got)
	}
	// 退订后进入抑制名单
	if err := svc.Suppress("bob@blog.example.com", "unsubscribe"); err != nil {
		t.Fatal(err)
	}
	ok, why := svc.canSendOutreach("bob@blog.example.com")
	if ok || why != "suppressed" {
		t.Fatalf("抑制名单未生效: %v %s", ok, why)
	}
	// 同邮箱 7 天内已发过 → frequency_7d
	_, _ = st.DB.Exec(`INSERT INTO growth_outreach (id,opportunity_id,channel,subject,body,status,sent_at,created_at)
		VALUES('x1',?,'email','s','to bob@blog.example.com','sent',?,?)`, o.ID, ts(svc.now()), ts(svc.now()))
	ok, why = svc.canSendOutreach("carol@blog.example.com")
	if !ok {
		t.Fatalf("新邮箱应可发: %s", why)
	}
	ok, why = svc.canSendOutreach("bob@blog.example.com")
	if ok || why != "suppressed" {
		t.Fatalf("抑制优先于频率: %v %s", ok, why)
	}
}
