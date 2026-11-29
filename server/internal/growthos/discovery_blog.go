// discovery_blog.go — 博主/ newsletter 发现：RSS/Atom 解析 + 公开主页邮箱 + 退订抑制。
//
// 边界：只读公开页面（一次请求、带 UA），不登录、不抓私域、不猜邮箱；只取页面里明确出现的
// mailto/email 与 RSS 链接。找到的联系方式进入机会库，outreach 发送前统一过「抑制名单 + 频率上限」。
package growthos

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// FeedItem RSS/Atom 条目。
type FeedItem struct {
	Title   string `json:"title"`
	Link    string `json:"link"`
	Author  string `json:"author"`
	Email   string `json:"email"`
	PubDate string `json:"pub_date"`
}

// Feed RSS/Atom 解析结果。
type Feed struct {
	Title string     `json:"title"`
	Link  string     `json:"link"`
	Items []FeedItem `json:"items"`
}

type rssXML struct {
	Channel struct {
		Title string `xml:"title"`
		Link  string `xml:"link"`
		Items []struct {
			Title   string `xml:"title"`
			Link    string `xml:"link"`
			Author  string `xml:"author"`
			PubDate string `xml:"pubDate"`
		} `xml:"item"`
	} `xml:"channel"`
}

type atomXML struct {
	Title string `xml:"title"`
	Link  []struct {
		Href string `xml:"href,attr"`
	} `xml:"link"`
	Entries []struct {
		Title string `xml:"title"`
		Link  struct {
			Href string `xml:"href,attr"`
		} `xml:"link"`
		Author struct {
			Name string `xml:"name"`
		} `xml:"author"`
		Updated string `xml:"updated"`
	} `xml:"entry"`
}

var emailRe = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)

// FetchFeed 拉取并解析 RSS/Atom。
func (d *DiscoveryClient) FetchFeed(ctx context.Context, feedURL string) (*Feed, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", feedURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", d.UserAgent)
	resp, err := d.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("feed %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	f := &Feed{}
	var rss rssXML
	if xml.Unmarshal(body, &rss) == nil && rss.Channel.Title != "" {
		f.Title, f.Link = rss.Channel.Title, rss.Channel.Link
		for _, it := range rss.Channel.Items {
			f.Items = append(f.Items, FeedItem{Title: it.Title, Link: it.Link, Author: it.Author, PubDate: it.PubDate})
		}
		return f, nil
	}
	var atom atomXML
	if xml.Unmarshal(body, &atom) == nil && (atom.Title != "" || len(atom.Entries) > 0) {
		f.Title = atom.Title
		if len(atom.Link) > 0 {
			f.Link = atom.Link[0].Href
		}
		for _, e := range atom.Entries {
			f.Items = append(f.Items, FeedItem{Title: e.Title, Link: e.Link.Href, Author: e.Author.Name, PubDate: e.Updated})
		}
		return f, nil
	}
	return nil, fmt.Errorf("既不是 RSS 也不是 Atom")
}

// FindContacts 从公开主页提取 mailto/邮箱与 RSS 链接（只读一次）。
func (d *DiscoveryClient) FindContacts(ctx context.Context, pageURL string) (emails []string, feeds []string, err error) {
	req, err := http.NewRequestWithContext(ctx, "GET", pageURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", d.UserAgent)
	resp, err := d.HTTP.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, nil, fmt.Errorf("page %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	text := string(body)
	seen := map[string]bool{}
	for _, m := range emailRe.FindAllString(text, 20) {
		e := strings.ToLower(m)
		if strings.HasSuffix(e, ".png") || strings.HasSuffix(e, ".jpg") || seen[e] {
			continue
		}
		// 过滤 sentry/example 之类
		if strings.Contains(e, "@example.") || strings.HasPrefix(e, "sentry@") {
			continue
		}
		seen[e] = true
		emails = append(emails, e)
	}
	feedRe := regexp.MustCompile(`(?i)<link[^>]+type=["']application/(rss|atom)\+xml["'][^>]*>`)
	for _, tag := range feedRe.FindAllString(text, 5) {
		if m := regexp.MustCompile(`href=["']([^"']+)`).FindStringSubmatch(tag); len(m) == 2 {
			u, perr := url.Parse(pageURL)
			if perr == nil {
				abs := u.ResolveReference(&url.URL{Path: m[1]})
				if strings.HasPrefix(m[1], "http") {
					feeds = append(feeds, m[1])
					continue
				}
				feeds = append(feeds, abs.String())
			}
		}
	}
	return emails, feeds, nil
}

// SaveBlogOpportunities 把博主/新闻信机会入库（platform=blog）。
func (s *Service) SaveBlogOpportunities(feed *Feed, emails []string, sourceURL string) (int, error) {
	contact := ""
	if len(emails) > 0 {
		contact = emails[0]
	}
	o := Opportunity{Platform: "blog", Community: clipRunes(feed.Title, 80),
		SourceURL: sourceURL, Contact: contact, MemberCount: len(feed.Items),
		Risk: "low", SourceKind: "rss_public", Relevance: 55,
		Note: clipRunes(feed.Link, 120)}
	if strings.TrimSpace(o.Community) == "" {
		o.Community = clipRunes(sourceURL, 80)
	}
	return s.SaveOpportunities([]Opportunity{o})
}

// Suppress 加入抑制名单（退订/投诉）。
func (s *Service) Suppress(email, reason string) error {
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || !strings.Contains(email, "@") {
		return Err("BAD_REQUEST", "email 不合法")
	}
	_, err := s.DB.Exec(`INSERT INTO outreach_suppressions (email,reason,created_at) VALUES(?,?,?)
		ON CONFLICT(email) DO UPDATE SET reason=excluded.reason`, email, reason, ts(time.Now().UTC()))
	return err
}

// ListSuppressions 抑制名单。
func (s *Service) ListSuppressions() ([]map[string]string, error) {
	rows, err := s.DB.Query(`SELECT email,reason,created_at FROM outreach_suppressions ORDER BY created_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]string{}
	for rows.Next() {
		var e, r, c string
		if err := rows.Scan(&e, &r, &c); err != nil {
			return nil, err
		}
		out = append(out, map[string]string{"email": e, "reason": r, "created_at": c})
	}
	return out, nil
}

// canSendOutreach 发送前闸门：抑制名单 / 同邮箱 7 天 1 封 / 全局日上限。
func (s *Service) canSendOutreach(email string) (bool, string) {
	email = strings.ToLower(strings.TrimSpace(email))
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM outreach_suppressions WHERE email=?`, email).Scan(&n)
	if n > 0 {
		return false, "suppressed"
	}
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM growth_outreach WHERE status='sent' AND channel='email'
		AND body LIKE ? AND sent_at>=?`, "%"+email+"%", ts(time.Now().UTC().AddDate(0, 0, -7))).Scan(&n)
	if n > 0 {
		return false, "frequency_7d"
	}
	cap := 20
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM growth_outreach WHERE status='sent' AND sent_at>=?`,
		ts(time.Now().UTC().Truncate(24*time.Hour))).Scan(&n)
	if n >= cap {
		return false, "daily_cap"
	}
	return true, ""
}
