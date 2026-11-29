// discovery.go — 社区/博主发现（只抓公开数据，不需要任何账号）。
//
// 来源：
//   - Reddit 公开 JSON：/subreddits/search.json、/r/{sub}/about.json（UA 必带、限速 1 rps）
//   - Hacker News Algolia：hn.algolia.com/api/v1/search（公开 API）
// 产出 opportunities：社区、订阅数、规则链接、公开联系方式（若有）、相关度、风险。
package growthos

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Opportunity 社区/博主机会。
type Opportunity struct {
	ID          string `json:"id"`
	Platform    string `json:"platform"`
	Community   string `json:"community"`
	SourceURL   string `json:"source_url"`
	RulesURL    string `json:"rules_url"`
	Contact     string `json:"contact"`
	MemberCount int    `json:"member_count"`
	Relevance   int    `json:"relevance"`
	Risk        string `json:"risk"`
	SourceKind  string `json:"source_kind"`
	Note        string `json:"note"`
	CreatedAt   string `json:"created_at"`
}

// DiscoveryClient 公开数据抓取器（可注入 base 便于测试）。
type DiscoveryClient struct {
	RedditBase string
	HNBase     string
	UserAgent  string
	HTTP       *http.Client
}

// NewDiscoveryClient 默认线上地址；环境变量可覆盖（测试/代理）。
func NewDiscoveryClient() *DiscoveryClient {
	rb := strings.TrimRight(os.Getenv("REDDIT_PUBLIC_BASE"), "/")
	if rb == "" {
		rb = "https://www.reddit.com"
	}
	hb := strings.TrimRight(os.Getenv("HN_API_BASE"), "/")
	if hb == "" {
		hb = "https://hn.algolia.com"
	}
	return &DiscoveryClient{RedditBase: rb, HNBase: hb,
		UserAgent: "notetooffer-growth/1.0 (community discovery)", HTTP: &http.Client{Timeout: 15 * time.Second}}
}

// DiscoverReddit 搜索 subreddit（公开 JSON）。
func (d *DiscoveryClient) DiscoverReddit(ctx context.Context, query string, limit int) ([]Opportunity, error) {
	if limit <= 0 || limit > 25 {
		limit = 10
	}
	u := d.RedditBase + "/subreddits/search.json?limit=" + itoa(limit) + "&q=" + url.QueryEscape(query)
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	req.Header.Set("User-Agent", d.UserAgent)
	resp, err := d.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 {
		return nil, Err("RATE_LIMITED", "Reddit 公开 JSON 限频（429），稍后再试")
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Reddit search %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	var out struct {
		Data struct {
			Children []struct {
				Data struct {
					DisplayName       string  `json:"display_name"`
					Subscribers       int     `json:"subscribers"`
					PublicDescription string  `json:"public_description"`
					Over18            bool    `json:"over18"`
					URL               string  `json:"url"`
					SubmissionType    string  `json:"submission_type"`
					CreatedUTC        float64 `json:"created_utc"`
				} `json:"data"`
			} `json:"children"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("Reddit search 响应不可解析: %w", err)
	}
	opps := []Opportunity{}
	for _, c := range out.Data.Children {
		sd := c.Data
		if strings.TrimSpace(sd.DisplayName) == "" {
			continue
		}
		risk := "low"
		if sd.Over18 {
			risk = "high"
		}
		opps = append(opps, Opportunity{
			Platform: "reddit", Community: "r/" + sd.DisplayName,
			SourceURL: "https://www.reddit.com/r/" + sd.DisplayName + "/",
			RulesURL:  "https://www.reddit.com/r/" + sd.DisplayName + "/about/rules/",
			MemberCount: sd.Subscribers, Risk: risk, SourceKind: "reddit_public_json",
			Relevance: relevance(query, sd.DisplayName+" "+sd.PublicDescription, sd.Subscribers),
			Note:      clipRunes(sd.PublicDescription, 160),
		})
	}
	return opps, nil
}

// DiscoverHN Hacker News 搜索（Algolia 公开 API）。
func (d *DiscoveryClient) DiscoverHN(ctx context.Context, query string, limit int) ([]Opportunity, error) {
	if limit <= 0 || limit > 25 {
		limit = 10
	}
	u := d.HNBase + "/api/v1/search?tags=story&hitsPerPage=" + itoa(limit) + "&query=" + url.QueryEscape(query)
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	req.Header.Set("User-Agent", d.UserAgent)
	resp, err := d.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HN search %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	var out struct {
		Hits []struct {
			Title       string `json:"title"`
			URL         string `json:"url"`
			ObjectID    string `json:"objectID"`
			Points      int    `json:"points"`
			NumComments int    `json:"num_comments"`
			Author      string `json:"author"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, err
	}
	opps := []Opportunity{}
	for _, h := range out.Hits {
		if h.Title == "" {
			continue
		}
		src := h.URL
		if src == "" {
			src = "https://news.ycombinator.com/item?id=" + h.ObjectID
		}
		opps = append(opps, Opportunity{
			Platform: "hackernews", Community: clipRunes(h.Title, 90),
			SourceURL: src, MemberCount: h.Points, Risk: "low", SourceKind: "hn_algolia",
			Relevance: relevance(query, h.Title, h.Points),
			Note:      fmt.Sprintf("by %s · %d comments", h.Author, h.NumComments),
		})
	}
	return opps, nil
}

func relevance(q, text string, size int) int {
	score := 30
	for _, w := range strings.Fields(strings.ToLower(q)) {
		if len(w) >= 2 && strings.Contains(strings.ToLower(text), w) {
			score += 15
		}
	}
	switch {
	case size >= 100000:
		score += 25
	case size >= 10000:
		score += 15
	case size >= 1000:
		score += 8
	}
	if score > 100 {
		score = 100
	}
	return score
}

// SaveOpportunities 入库（按 platform+community 去重）。
func (s *Service) SaveOpportunities(opps []Opportunity) (int, error) {
	now := ts(time.Now().UTC())
	n := 0
	for _, o := range opps {
		id := oppID(o.Platform, o.Community)
		var exists int
		_ = s.DB.QueryRow(`SELECT COUNT(1) FROM growth_opportunities WHERE id=?`, id).Scan(&exists)
		if exists > 0 {
			if _, err := s.DB.Exec(`UPDATE growth_opportunities SET member_count=?, relevance=?, note=?,
				source_url=?, rules_url=?, contact=? WHERE id=?`,
				o.MemberCount, o.Relevance, o.Note, o.SourceURL, o.RulesURL, o.Contact, id); err != nil {
				return n, err
			}
			continue
		}
		if _, err := s.DB.Exec(`INSERT INTO growth_opportunities
			(id,platform,community,source_url,rules_url,contact,member_count,relevance,risk,source_kind,note,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, o.Platform, o.Community, o.SourceURL, o.RulesURL, o.Contact, o.MemberCount, o.Relevance,
			o.Risk, o.SourceKind, o.Note, now); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// ListOpportunities 机会库。
func (s *Service) ListOpportunities(platform string, limit int) ([]Opportunity, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	q := `SELECT id,platform,community,source_url,rules_url,contact,member_count,relevance,risk,source_kind,note,created_at
		FROM growth_opportunities`
	args := []any{}
	if p := strings.TrimSpace(platform); p != "" {
		q += ` WHERE platform=?`
		args = append(args, p)
	}
	q += ` ORDER BY relevance DESC, member_count DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, internalErr("读取机会库", err)
	}
	defer rows.Close()
	out := []Opportunity{}
	for rows.Next() {
		var o Opportunity
		if err := rows.Scan(&o.ID, &o.Platform, &o.Community, &o.SourceURL, &o.RulesURL, &o.Contact,
			&o.MemberCount, &o.Relevance, &o.Risk, &o.SourceKind, &o.Note, &o.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

func oppID(platform, community string) string {
	sum := sha256.Sum256([]byte(platform + "|" + strings.ToLower(community)))
	return "opp_" + hex.EncodeToString(sum[:])[:12]
}

// AddOpportunityManual 手动添加渠道（用户自己补的社区/博主）。
func (s *Service) AddOpportunityManual(platform, community, sourceURL, contact, note string) (*Opportunity, error) {
	if strings.TrimSpace(platform) == "" || strings.TrimSpace(community) == "" {
		return nil, Err("BAD_REQUEST", "platform 与 community 必填")
	}
	o := Opportunity{ID: oppID(platform, community), Platform: platform, Community: community,
		SourceURL: sourceURL, Contact: contact, SourceKind: "manual", Risk: "low", Relevance: 60, Note: note}
	if _, err := s.SaveOpportunities([]Opportunity{o}); err != nil {
		return nil, err
	}
	return &o, nil
}

var _ = http.MethodGet
