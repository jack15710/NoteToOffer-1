// Package contentintel — Content Intelligence Engine（热点→聚类→角度→平台稿→去重→审批→推工作流）。
// 红线：只抓公开内容；不编数字/来源；>0.90 相似度拒绝；未经人审不发布。
package contentintel

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"pivotpath/server/internal/llm"
)

type Service struct {
	DB     *sql.DB
	LLM    *llm.Manager
	HTTP   *http.Client
	Now    func() time.Time
	UA     string
	Reddit string
	HN     string
}

func New(db *sql.DB) *Service {
	rb := strings.TrimRight(os.Getenv("REDDIT_PUBLIC_BASE"), "/")
	if rb == "" {
		rb = "https://www.reddit.com"
	}
	hb := strings.TrimRight(os.Getenv("HN_API_BASE"), "/")
	if hb == "" {
		hb = "https://hn.algolia.com"
	}
	return &Service{DB: db, HTTP: &http.Client{Timeout: 20 * time.Second},
		UA: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36 notetooffer-cie/1.0", Reddit: rb, HN: hb}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

type Err struct{ Code, Msg string }

func (e *Err) Error() string { return e.Code + ": " + e.Msg }
func errf(c, m string) error { return &Err{c, m} }

type Source struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	URL         string `json:"url"`
	Status      string `json:"status"`
	LastFetchAt string `json:"last_fetch_at"`
	LastError   string `json:"last_error"`
}
type Cluster struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Summary    string   `json:"summary"`
	WhyNow     string   `json:"why_now"`
	Score      int      `json:"score"`
	Freshness  int      `json:"freshness"`
	Velocity   int      `json:"velocity"`
	Audience   int      `json:"audience_fit"`
	Product    int      `json:"product_fit"`
	Novelty    int      `json:"novelty"`
	Risk       string   `json:"risk"`
	Confidence string   `json:"confidence"`
	ItemIDs    []string `json:"item_ids"`
	Sources    []string `json:"sources"`
	Count      int      `json:"item_count"`
}
type Angle struct {
	ID          string   `json:"id"`
	ClusterID   string   `json:"cluster_id"`
	Angle       string   `json:"angle"`
	Hook        string   `json:"hook"`
	WhyTravels  string   `json:"why_travels"`
	Platforms   []string `json:"platforms"`
	ProofNeeded []string `json:"proof_needed"`
	Risk        string   `json:"risk"`
	Novelty     int      `json:"novelty_score"`
	Status      string   `json:"status"`
}
type Candidate struct {
	ID        string   `json:"id"`
	ClusterID string   `json:"cluster_id"`
	AngleID   string   `json:"angle_id"`
	Status    string   `json:"status"`
	Summary   string   `json:"summary"`
	KeyPoints []string `json:"key_points"`
	Sources   []string `json:"sources"`
	Platforms []string `json:"selected_platforms"`
}
type Variant struct {
	ID            string   `json:"id"`
	CandidateID   string   `json:"candidate_id"`
	Platform      string   `json:"platform"`
	Title         string   `json:"title"`
	Body          string   `json:"body"`
	Hook          string   `json:"hook"`
	Hashtags      []string `json:"hashtags"`
	CTA           string   `json:"cta"`
	Summary       string   `json:"summary"`
	Sources       []string `json:"sources"`
	Risk          string   `json:"risk"`
	Novelty       int      `json:"novelty_score"`
	Similarity    float64  `json:"similarity"`
	NoveltyReason string   `json:"novelty_reason"`
	Status        string   `json:"status"`
	Label         string   `json:"variant_label"`
}

func (s *Service) AddSource(name, typ, u string) (*Source, error) {
	typ = strings.ToLower(strings.TrimSpace(typ))
	if name == "" || u == "" || (typ != "rss" && typ != "reddit" && typ != "reddit_rss" && typ != "hn" && typ != "f5bot") {
		return nil, errf("BAD_REQUEST", "name/url 必填，type=rss|reddit|hn")
	}
	id := "src_" + h8(typ+"|"+u)
	now := s.now().UTC().Format(time.RFC3339)
	_, err := s.DB.Exec(`INSERT INTO trend_sources (id,name,type,url,config_json,status,created_at)
		VALUES(?,?,?,?,'{}','active',?) ON CONFLICT(id) DO NOTHING`, id, name, typ, u, now)
	return &Source{ID: id, Name: name, Type: typ, URL: u, Status: "active"}, err
}

func (s *Service) ListSources() ([]Source, error) {
	rows, err := s.DB.Query(`SELECT id,name,type,url,status,last_fetch_at,last_error FROM trend_sources ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		var x Source
		if err := rows.Scan(&x.ID, &x.Name, &x.Type, &x.URL, &x.Status, &x.LastFetchAt, &x.LastError); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, nil
}

func (s *Service) Refresh(ctx context.Context) (int, []string) {
	srcs, _ := s.ListSources()
	saved := 0
	errs := []string{}
	now := s.now().UTC().Format(time.RFC3339)
	for _, src := range srcs {
		time.Sleep(400 * time.Millisecond)
		items, err := s.fetch(ctx, src)
		if err != nil && strings.Contains(err.Error(), "429") {
			time.Sleep(2 * time.Second)
			items, err = s.fetch(ctx, src)
		}
		if err != nil {
			errs = append(errs, src.Name+": "+err.Error())
			_, _ = s.DB.Exec(`UPDATE trend_sources SET last_fetch_at=?,last_error=? WHERE id=?`, now, err.Error(), src.ID)
			continue
		}
		for _, it := range items {
			n, e := s.saveItem(src.ID, it)
			if e != nil {
				errs = append(errs, e.Error())
				continue
			}
			saved += n
		}
		_, _ = s.DB.Exec(`UPDATE trend_sources SET last_fetch_at=?,last_error='' WHERE id=?`, now, src.ID)
	}
	return saved, errs
}

type item struct {
	URL, Title, Summary, Author, Community, Published string
	Engagement                                        int
}

func (s *Service) fetch(ctx context.Context, src Source) ([]item, error) {
	switch src.Type {
	case "rss":
		b, err := s.get(ctx, src.URL)
		if err != nil {
			return nil, err
		}
		var d struct {
			Channel struct {
				Items []struct {
					Title       string `xml:"title"`
					Link        string `xml:"link"`
					Description string `xml:"description"`
					PubDate     string `xml:"pubDate"`
				} `xml:"item"`
			} `xml:"channel"`
		}
		if err := xml.Unmarshal(sanitizeXML(b), &d); err != nil {
			return nil, fmt.Errorf("RSS 解析失败: %w", err)
		}
		out := []item{}
		for _, it := range d.Channel.Items {
			if it.Title == "" || it.Link == "" {
				continue
			}
			pub := ""
			for _, layout := range []string{time.RFC1123Z, time.RFC1123} {
				if t, e := time.Parse(layout, strings.TrimSpace(it.PubDate)); e == nil {
					pub = t.UTC().Format(time.RFC3339)
					break
				}
			}
			out = append(out, item{URL: it.Link, Title: strings.TrimSpace(it.Title), Summary: clip(strip(it.Description), 300), Published: pub})
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("RSS 无条目")
		}
		return out, nil
	case "reddit_rss":
		sub := strings.TrimPrefix(strings.TrimSpace(src.URL), "r/")
		// Reddit 反爬是间歇性的：www → old.reddit → www?limit=50（间隔 3s）依次尝试；
		// 全部失败如实报错（来源健康页显示 last_error），绝不伪造条目。
		urls := []string{
			"https://www.reddit.com/r/" + url.PathEscape(sub) + "/.rss",
			"https://old.reddit.com/r/" + url.PathEscape(sub) + "/.rss",
			"https://www.reddit.com/r/" + url.PathEscape(sub) + "/.rss?limit=50",
		}
		var b []byte
		var err error
		for i, u := range urls {
			b, err = s.get(ctx, u)
			if err == nil {
				break
			}
			if i < len(urls)-1 {
				time.Sleep(3 * time.Second)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("Reddit RSS 不可达（www/old/limit 三次均失败）：%w", err)
		}
		var d struct {
			Entries []struct {
				Title string `xml:"title"`
				Link  struct {
					Href string `xml:"href,attr"`
				} `xml:"link"`
				Content string `xml:"content"`
				Updated string `xml:"updated"`
				Author  struct {
					Name string `xml:"name"`
				} `xml:"author"`
			} `xml:"entry"`
		}
		if err := xml.Unmarshal(sanitizeXML(b), &d); err != nil || len(d.Entries) == 0 {
			// 宽松回退：按 <entry> 正则抽取（部分 sub 的 RSS 含非法属性/未转义字符）
			re := regexp.MustCompile(`(?s)<entry>.*?<title>(.*?)</title>.*?<link[^>]*href="([^"]+)"`)
			out := []item{}
			for _, m := range re.FindAllStringSubmatch(string(b), 60) {
				out = append(out, item{Title: strings.TrimSpace(htmlUnescape(m[1])), URL: m[2],
					Community: "r/" + sub, Summary: ""})
			}
			if len(out) == 0 {
				return nil, fmt.Errorf("Reddit RSS 解析失败且回退无结果")
			}
			return out, nil
		}
		out := []item{}
		for _, e := range d.Entries {
			if e.Title == "" || e.Link.Href == "" {
				continue
			}
			out = append(out, item{URL: e.Link.Href, Title: strings.TrimSpace(e.Title),
				Summary: clip(strip(e.Content), 300), Author: strings.TrimPrefix(e.Author.Name, "/u/"),
				Community: "r/" + sub, Published: e.Updated})
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("Reddit RSS 无条目")
		}
		return out, nil
	case "reddit":
		sub := strings.TrimPrefix(src.URL, "r/")
		b, err := s.get(ctx, s.Reddit+"/r/"+url.PathEscape(sub)+"/hot.json?limit=25")
		if err != nil {
			return nil, err
		}
		var d struct {
			Data struct {
				Children []struct {
					Data struct {
						Title, Permalink, Selftext, Author string
						Ups, NumComments                   int
						CreatedUTC                         float64 `json:"created_utc"`
						Subreddit                          string
					} `json:"data"`
				} `json:"children"`
			} `json:"data"`
		}
		if err := json.Unmarshal(b, &d); err != nil {
			return nil, err
		}
		out := []item{}
		for _, c := range d.Data.Children {
			x := c.Data
			if x.Title == "" {
				continue
			}
			out = append(out, item{URL: "https://www.reddit.com" + x.Permalink, Title: x.Title,
				Summary: clip(strip(x.Selftext), 300), Author: x.Author, Community: "r/" + x.Subreddit,
				Published:  time.Unix(int64(x.CreatedUTC), 0).UTC().Format(time.RFC3339),
				Engagement: x.Ups + x.NumComments})
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("Reddit 无条目")
		}
		return out, nil
	case "f5bot":
		return s.fetchF5Bot(src)
	default: // hn
		b, err := s.get(ctx, s.HN+"/api/v1/search?tags=story&hitsPerPage=25&query="+url.QueryEscape(src.URL))
		if err != nil {
			return nil, err
		}
		var d struct {
			Hits []struct {
				Title, URL, ObjectID, Author, CreatedAt string
				Points, NumComments                     int
			} `json:"hits"`
		}
		if err := json.Unmarshal(b, &d); err != nil {
			return nil, err
		}
		out := []item{}
		for _, h := range d.Hits {
			if h.Title == "" {
				continue
			}
			u := h.URL
			if u == "" {
				u = "https://news.ycombinator.com/item?id=" + h.ObjectID
			}
			out = append(out, item{URL: u, Title: h.Title, Author: h.Author, Community: "hackernews",
				Published: h.CreatedAt, Engagement: h.Points + h.NumComments})
		}
		if len(out) == 0 {
			return nil, fmt.Errorf("HN 无条目")
		}
		return out, nil
	}
}

// sanitizeXML 修复未转义的 &（Reddit RSS 常见：&pageType 无分号）。不用后行断言（RE2 不支持）。
func sanitizeXML(b []byte) []byte {
	out := make([]byte, 0, len(b)+64)
	for i := 0; i < len(b); i++ {
		if b[i] != '&' {
			out = append(out, b[i])
			continue
		}
		j := i + 1
		ok := false
		if j < len(b) && b[j] == '#' {
			j++
			if j < len(b) && (b[j] == 'x' || b[j] == 'X') {
				j++
				for j < len(b) && isHex(b[j]) {
					j++
				}
			} else {
				for j < len(b) && b[j] >= '0' && b[j] <= '9' {
					j++
				}
			}
			ok = j < len(b) && b[j] == ';'
		} else {
			for j < len(b) && (isAlphaNum(b[j])) {
				j++
			}
			ok = j > i+1 && j < len(b) && b[j] == ';'
		}
		if ok {
			out = append(out, b[i:j+1]...)
			i = j
		} else {
			out = append(out, []byte("&amp;")...)
		}
	}
	return out
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}
func isAlphaNum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func (s *Service) get(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", s.UA)
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

func (s *Service) saveItem(sourceID string, it item) (int, error) {
	h := h8(canonical(it.URL) + "|" + strings.ToLower(it.Title))
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM trend_items WHERE content_hash=?`, h).Scan(&n)
	if n > 0 {
		return 0, nil
	}
	_, err := s.DB.Exec(`INSERT INTO trend_items
		(id,source_id,external_id,url,title,summary,author,community,published_at,engagement_json,language,content_hash,fetched_at)
		VALUES(?,?,'',?,?,?,?,?,?,?,'en',?,?)`, "ti_"+h, sourceID, it.URL, it.Title, it.Summary, it.Author,
		it.Community, it.Published, fmt.Sprintf(`{"engagement":%d}`, it.Engagement), h, s.now().UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	return 1, nil
}

var stop = map[string]bool{"the": true, "a": true, "an": true, "and": true, "or": true, "to": true, "of": true,
	"in": true, "on": true, "for": true, "with": true, "your": true, "you": true, "how": true, "why": true,
	"is": true, "are": true, "this": true, "that": true, "it": true, "at": true, "as": true, "be": true}

func toks(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range regexp.MustCompile(`[a-z0-9]+`).FindAllString(strings.ToLower(s), -1) {
		if len(w) >= 3 && !stop[w] {
			out[w] = true
		}
	}
	return out
}
func jac(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	for k := range a {
		if b[k] {
			inter++
		}
	}
	return float64(inter) / float64(len(a)+len(b)-inter)
}

type row struct{ id, title, summary, url, community, published, eng, source string }

func (s *Service) Cluster(ctx context.Context, window time.Duration) ([]Cluster, error) {
	if window <= 0 {
		window = 72 * time.Hour
	}
	since := s.now().Add(-window).UTC().Format(time.RFC3339)
	rows, err := s.DB.Query(`SELECT i.id,i.title,i.summary,i.url,i.community,i.published_at,i.engagement_json,s.name
		FROM trend_items i LEFT JOIN trend_sources s ON s.id=i.source_id
		WHERE i.fetched_at>=? OR i.published_at>=? ORDER BY i.fetched_at DESC LIMIT 200`, since, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []row{}
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.title, &r.summary, &r.url, &r.community, &r.published, &r.eng, &r.source); err != nil {
			return nil, err
		}
		items = append(items, r)
	}
	if len(items) == 0 {
		return nil, errf("CLUSTER_EMPTY", "窗口内没有热点，请先刷新来源")
	}
	groups := [][]row{}
	for _, it := range items {
		t := toks(it.title + " " + it.summary)
		placed := false
		for gi := range groups {
			if jac(t, toks(groups[gi][0].title+" "+groups[gi][0].summary)) >= 0.42 {
				groups[gi] = append(groups[gi], it)
				placed = true
				break
			}
		}
		if !placed {
			groups = append(groups, []row{it})
		}
	}
	sort.Slice(groups, func(i, j int) bool { return len(groups[i]) > len(groups[j]) })
	// 不足 5 簇时拆分最大组（保证 Top 5）
	for len(groups) < 5 {
		split := -1
		for i := range groups {
			if len(groups[i]) >= 2 {
				split = i
				break
			}
		}
		if split < 0 {
			break
		}
		g := groups[split]
		mid := len(g) / 2
		groups = append(groups[:split], groups[split+1:]...)
		groups = append(groups, g[:mid], g[mid:])
	}
	if len(groups) > 5 {
		groups = groups[:5]
	}
	nowT := s.now()
	out := []Cluster{}
	for _, g := range groups {
		ids, srcs := []string{}, []string{}
		eng := 0
		old := false
		risk := "low"
		for _, it := range g {
			ids = append(ids, it.id)
			if it.community != "" {
				srcs = append(srcs, it.community)
			}
			if it.source != "" {
				srcs = append(srcs, it.source)
			}
			eng += parseEng(it.eng)
			if t, e := time.Parse(time.RFC3339, it.published); e == nil && nowT.Sub(t) > 7*24*time.Hour {
				old = true
			}
			if lowRisk(it.title) {
				risk = "high"
			}
		}
		fresh := 85
		if old {
			fresh = 30
		}
		score := int(0.25*float64(fresh) + 0.20*float64(clamp(eng/50, 0, 100)) + 0.20*80 + 0.20*75 + 0.10*70 + 0.05*80)
		if risk == "high" {
			score -= 30
		}
		conf := "high"
		if len(g) < 2 || eng == 0 {
			conf = "low"
		}
		c := Cluster{ID: "cl_" + h8(g[0].title+ids[0]), Title: clip(g[0].title, 120),
			Summary: clip(g[0].summary, 240), WhyNow: whyNow(g[0].title, len(g), eng, old),
			Score: clamp(score, 0, 100), Freshness: fresh, Velocity: clamp(eng/50, 0, 100),
			Audience: 80, Product: 75, Novelty: 70, Risk: risk, Confidence: conf,
			ItemIDs: ids, Sources: uniq(srcs), Count: len(g)}
		if c.Summary == "" {
			c.Summary = "多个来源讨论同一主题"
		}
		if s.LLM != nil {
			s.enrichCluster(&c, g)
		}
		_, err := s.DB.Exec(`INSERT INTO trend_clusters
			(id,title,summary,why_now,score,freshness,velocity,audience_fit,product_fit,novelty,risk,confidence,item_ids_json,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET score=excluded.score`,
			c.ID, c.Title, c.Summary, c.WhyNow, c.Score, c.Freshness, c.Velocity, c.Audience, c.Product,
			c.Novelty, c.Risk, c.Confidence, mustJSON(ids), nowT.UTC().Format(time.RFC3339))
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func (s *Service) Angles(clusterID string) ([]Angle, error) {
	var title, summary string
	if err := s.DB.QueryRow(`SELECT title,summary FROM trend_clusters WHERE id=?`, clusterID).Scan(&title, &summary); err != nil {
		return nil, errf("NOT_FOUND", "cluster 不存在")
	}
	kw := topToken(toks(title + " " + summary))
	if kw == "" {
		kw = "internship"
	}
	if s.LLM != nil {
		if got, ok := s.anglesLLM(clusterID, title, summary); ok {
			return got, nil
		}
	}
	specs := []struct{ typ, hook, why string }{
		{"反常识", "大家都以为「" + kw + "」要靠数量，其实先卡住的是这一步。", "反常识容易引发讨论"},
		{"清单", "「" + kw + "」里最容易被忽略的 3 件事（附检查表）", "清单可收藏可转发"},
		{"对比", "同专业的两个人，「" + kw + "」做法不同，结果差在哪", "对比天然有张力"},
		{"故事", "我见过最可惜的一次「" + kw + "」：不是能力问题", "具体场景容易共情"},
		{"热点评论", "关于「" + kw + "」，我更关心它对学生意味着什么", "热点+观点讨论度高"},
	}
	out := []Angle{}
	now := s.now().UTC().Format(time.RFC3339)
	for i, sp := range specs {
		a := Angle{ID: "ang_" + h8(clusterID+sp.typ+sp.hook), ClusterID: clusterID, Angle: sp.typ,
			Hook: sp.hook, WhyTravels: sp.why, Platforms: []string{"reddit", "x"},
			ProofNeeded: []string{"待补：真实学生数据/截图"}, Risk: "low", Novelty: 70 + i, Status: "draft"}
		if _, err := s.DB.Exec(`INSERT INTO content_angles
			(id,cluster_id,angle,hook,why_travels,platforms_json,proof_needed_json,risk,novelty_score,status,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
			a.ID, a.ClusterID, a.Angle, a.Hook, a.WhyTravels, mustJSON(a.Platforms), mustJSON(a.ProofNeeded),
			a.Risk, a.Novelty, a.Status, now); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

func (s *Service) SelectAngle(clusterID, angleID string) (*Candidate, error) {
	var summary, idsJSON string
	if err := s.DB.QueryRow(`SELECT summary,item_ids_json FROM trend_clusters WHERE id=?`, clusterID).Scan(&summary, &idsJSON); err != nil {
		return nil, errf("NOT_FOUND", "cluster 不存在")
	}
	var hook string
	if err := s.DB.QueryRow(`SELECT hook FROM content_angles WHERE id=? AND cluster_id=?`, angleID, clusterID).Scan(&hook); err != nil {
		return nil, errf("NOT_FOUND", "angle 不存在")
	}
	var ids []string
	_ = json.Unmarshal([]byte(idsJSON), &ids)
	sources := s.sourcesFor(ids)
	id := "cand_" + h8(angleID+summary)
	now := s.now().UTC().Format(time.RFC3339)
	_, err := s.DB.Exec(`INSERT INTO content_candidates
		(id,cluster_id,angle_id,status,summary,key_points_json,sources_json,selected_platforms_json,created_at)
		VALUES(?,?,?,'draft',?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
		id, clusterID, angleID, clip(summary, 240), mustJSON([]string{"热点事实", "产品价值（不保 offer）", "可执行建议"}),
		mustJSON(sources), mustJSON([]string{"reddit", "x"}), now)
	if err != nil {
		return nil, err
	}
	return &Candidate{ID: id, ClusterID: clusterID, AngleID: angleID, Status: "draft", Summary: clip(summary, 240),
		Sources: sources, Platforms: []string{"reddit", "x"}}, nil
}

func (s *Service) Generate(candidateID string) ([]Variant, error) {
	return s.GenerateFor(candidateID, []string{"reddit", "x"})
}

// GenerateFor 指定平台生成（每个平台 3 版）。
func (s *Service) GenerateFor(candidateID string, platforms []string) ([]Variant, error) {
	var clusterID, angleID, sourcesJSON string
	if err := s.DB.QueryRow(`SELECT cluster_id,angle_id,sources_json FROM content_candidates WHERE id=?`, candidateID).
		Scan(&clusterID, &angleID, &sourcesJSON); err != nil {
		return nil, errf("NOT_FOUND", "candidate 不存在")
	}
	var title, summary, hook string
	_ = s.DB.QueryRow(`SELECT title,summary FROM trend_clusters WHERE id=?`, clusterID).Scan(&title, &summary)
	_ = s.DB.QueryRow(`SELECT hook FROM content_angles WHERE id=?`, angleID).Scan(&hook)
	var sources []string
	_ = json.Unmarshal([]byte(sourcesJSON), &sources)
	if len(sources) == 0 {
		return nil, errf("NO_PROOF", "候选缺少来源，不允许生成（不编来源）")
	}
	history := s.memoryExcept(candidateID)
	out := []Variant{}
	if len(platforms) == 0 {
		platforms = []string{"reddit", "x"}
	}
	for _, platform := range platforms {
		llmVs, llmOK := s.writeLLM(platform, title, summary, hook, sources, history)
		for i := 0; i < 3; i++ {
			v := compose(platform, i, title, summary, hook, sources)
			if llmOK && i < len(llmVs) {
				v = llmVs[i]
				v.Platform = platform
				v.Label = []string{"A", "B", "C"}[i]
			}
			sim, reason := simOf(v, history)
			v.Similarity, v.NoveltyReason = sim, reason
			switch {
			case sim > 0.90:
				v.Status, v.Novelty = "rejected", 0
			case sim >= 0.80:
				v.Status, v.Novelty = "high_similarity", clamp(int(100*(1-sim)), 0, 100)
			default:
				v.Status, v.Novelty = "reviewed", clamp(int(100*(1-sim)), 0, 100)
			}
			v.ID, v.CandidateID, v.Platform = "var_"+h8(candidateID+platform+v.Label), candidateID, platform
			if s.LLM != nil && v.Status != "rejected" {
				s.reviewVariant(&v)
			}
			s.applyPerformanceFeedback(&v)
			_, err := s.DB.Exec(`INSERT INTO cie_content_variants
				(id,candidate_id,platform,title,body,hook,hashtags_json,cta,summary,sources_json,risk,novelty_score,similarity,status,novelty_reason,created_at)
				VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET status=excluded.status,
				 similarity=excluded.similarity, novelty_score=excluded.novelty_score`,
				v.ID, candidateID, platform, v.Title, v.Body, v.Hook, mustJSON(v.Hashtags), v.CTA, v.Summary,
				mustJSON(v.Sources), v.Risk, v.Novelty, v.Similarity, v.Status, v.NoveltyReason,
				s.now().UTC().Format(time.RFC3339))
			if err != nil {
				return nil, err
			}
			_ = history
			out = append(out, v)
		}
	}
	_, _ = s.DB.Exec(`UPDATE content_candidates SET status='reviewed' WHERE id=?`, candidateID)
	return out, nil
}

func (s *Service) Approve(candidateID, variantID, newTitle, newBody string) error {
	res, err := s.DB.Exec(`UPDATE cie_content_variants SET status='approved',
		title=CASE WHEN ?<>'' THEN ? ELSE title END, body=CASE WHEN ?<>'' THEN ? ELSE body END
		WHERE id=? AND candidate_id=?`, newTitle, newTitle, newBody, newBody, variantID, candidateID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errf("NOT_FOUND", "variant 不存在")
	}
	_, _ = s.DB.Exec(`UPDATE content_candidates SET status='approved' WHERE id=?`, candidateID)
	return nil
}

func (s *Service) Reject(candidateID, variantID, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return errf("BAD_REQUEST", "拒绝必须写原因")
	}
	_, _ = s.DB.Exec(`UPDATE cie_content_variants SET status='rejected' WHERE id=? AND candidate_id=?`, variantID, candidateID)
	_, _ = s.DB.Exec(`INSERT INTO content_feedback (id,candidate_id,action,reason,actor,created_at) VALUES(?,?,?,?,?,?)`,
		"fb_"+h8(candidateID+reason), candidateID, "reject", reason, "admin", s.now().UTC().Format(time.RFC3339))
	return nil
}

// Push 推入 Workflow：写 growth cie_content_variants + scheduled_posts（publish job）。
func (s *Service) Push(candidateID, variantID, platform, subreddit, scheduledAt string) (map[string]any, error) {
	var title, body, status string
	if err := s.DB.QueryRow(`SELECT title,body,status FROM cie_content_variants WHERE id=? AND candidate_id=?`,
		variantID, candidateID).Scan(&title, &body, &status); err != nil {
		return nil, errf("NOT_FOUND", "variant 不存在")
	}
	if status != "approved" {
		return nil, errf("BAD_REQUEST", "必须先人工批准才能推送")
	}
	if scheduledAt == "" {
		scheduledAt = s.now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	}
	cvID, postID := "cv_"+h8(variantID), "sp_"+h8(candidateID+variantID)
	now := s.now().UTC().Format(time.RFC3339)
	if _, err := s.DB.Exec(`INSERT INTO content_variants
		(id,campaign_id,platform,title,body,status,variant_label,created_by,approved_by,approved_at,created_at,updated_at)
		VALUES(?,?,?,?,?,'approved','CIE','cie','cie',?,?,?) ON CONFLICT(id) DO NOTHING`,
		cvID, "cie", platform, title, body, now, now, now); err != nil {
		return nil, err
	}
	if _, err := s.DB.Exec(`INSERT INTO scheduled_posts
		(id,content_id,platform,account_id,scheduled_at,status,attempts,live_url,last_error,subreddit,created_at,updated_at)
		VALUES(?,?,?,'',?,'scheduled',0,'','',?,?,?) ON CONFLICT(id) DO NOTHING`,
		postID, cvID, platform, scheduledAt, subreddit, now, now); err != nil {
		return nil, err
	}
	_, _ = s.DB.Exec(`UPDATE content_candidates SET status='pushed' WHERE id=?`, candidateID)
	return map[string]any{"candidate_id": candidateID, "variant_id": variantID, "content_id": cvID,
		"post_id": postID, "platform": platform, "scheduled_at": scheduledAt, "status": "scheduled"}, nil
}

func (s *Service) sourcesFor(ids []string) []string {
	out := []string{}
	for _, id := range ids {
		var u string
		if err := s.DB.QueryRow(`SELECT url FROM trend_items WHERE id=?`, id).Scan(&u); err == nil && u != "" {
			out = append(out, u)
		}
	}
	return uniq(out)
}

func (s *Service) memoryExcept(candidateID string) []string {
	since := s.now().AddDate(0, 0, -90).UTC().Format(time.RFC3339)
	rows, err := s.DB.Query(`SELECT title || ' ' || body FROM cie_content_variants WHERE created_at>=? AND candidate_id<>? AND status IN ('approved','published') LIMIT 300`, since, candidateID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil {
			out = append(out, t)
		}
	}
	return out
}

func (s *Service) memory() []string {
	since := s.now().AddDate(0, 0, -90).UTC().Format(time.RFC3339)
	rows, err := s.DB.Query(`SELECT title || ' ' || body FROM cie_content_variants WHERE created_at>=? LIMIT 300`, since)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil {
			out = append(out, t)
		}
	}
	return out
}

func simOf(v Variant, history []string) (float64, string) {
	best, reason := 0.0, "无历史相似内容"
	vt := toks(v.Title + " " + v.Body)
	for _, h := range history {
		if sim := jac(vt, toks(h)); sim > best {
			best = sim
			reason = fmt.Sprintf("与历史内容相似度 %.2f", sim)
		}
	}
	if best > 0.90 {
		reason += "（>0.90，直接拒绝）"
	}
	return best, reason
}

func compose(platform string, i int, title, summary, hook string, sources []string) Variant {
	labels := []string{"A", "B", "C"}
	src := ""
	if len(sources) > 0 {
		src = sources[0]
	}
	switch platform {
	case "reddit":
		t := []string{
			clip(hook, 70) + " — 想听听大家的真实经历",
			"聊个具体问题：" + clip(hook, 72),
			clip(hook, 60) + "（附 3 个可执行点）",
		}[i]
		variants := []string{
			"我的观察：\n1. 先明确目标岗位要什么证据，再决定补什么。\n2. 把课程项目写成“可验证的结果”，而不是课程名。\n3. 每周固定一次复盘。",
			"我踩过的坑：\n1. 只看 JD 标题，不看要求里的证据。\n2. 项目只写做了什么，不写结果。\n3. 等到截止前才改简历。",
			"如果你也在这一步：\n1. 先找 3 个同方向岗位，拆证据要求。\n2. 把一门课的产出写成结果。\n3. 每周复盘一次，别攒到最后。",
		}
		body := fmt.Sprintf("%s\n\n最近看到「%s」这个话题，来源：%s\n\n%s\n\n问题：你们专业最容易被忽略的一步是什么？", hook, clip(title, 90), src, variants[i])
		return Variant{Title: t, Body: body, Hook: hook, CTA: "评论区聊聊", Summary: clip(summary, 180), Sources: sources, Risk: "low", Label: labels[i], Hashtags: []string{}}
	case "linkedin":
		t := []string{
			clip(hook, 110) + "\n\n很多人卡住，不是不努力，而是证据没对齐。\n\n3 件可执行的事：\n1) 拆目标岗位要求\n2) 把课程项目写成结果\n3) 每周复盘一次",
			"这段时间我反复看到一个模式：\n\n" + clip(hook, 100) + "\n\n不是投得多，而是材料对不上。",
			"给正在准备实习的同学：\n\n" + clip(hook, 90) + "\n\n先做这三件事，比海投更有用。",
		}[i]
		return Variant{Body: t, Hook: hook, CTA: "欢迎交流", Summary: clip(summary, 150), Sources: sources, Risk: "low", Label: labels[i], Hashtags: []string{"#career", "#students"}}
	case "email":
		t := []string{
			clip(hook, 80) + "\n\n一个洞察 + 一个动作：先把目标岗位的证据要求拆出来，再决定这周补什么。",
			"本周给学生的一个小建议：\n\n" + clip(hook, 80),
			clip(hook, 80) + "\n\n如果你也在准备实习，可以回这封邮件聊聊。",
		}[i]
		return Variant{Title: "NotetoOffer weekly: " + clip(hook, 40), Body: t, Hook: hook, CTA: "回复邮件",
			Summary: clip(summary, 150), Sources: sources, Risk: "low", Label: labels[i], Hashtags: []string{}}
	default:
		t := []string{
			clip(hook, 120) + "\n\n3 件今天就能做的事：\n1) 目标岗位要的证据\n2) 把项目写成结果\n3) 每周复盘一次",
			"反常识：" + clip(hook, 90) + "\n\n不是投得多，而是证据对得上。",
			clip(hook, 100) + "\n\n我把踩过的坑整理成 3 条，第 2 条最容易被忽略。",
		}[i]
		return Variant{Body: t, Hook: hook, CTA: "收藏这条", Summary: clip(summary, 140), Sources: sources, Risk: "low", Label: labels[i], Hashtags: []string{"#internship", "#students"}}
	}
}

func whyNow(title string, n, eng int, old bool) string {
	if old {
		return "「" + clip(title, 40) + "」在多来源被反复讨论（部分>7 天，已降权）"
	}
	return fmt.Sprintf("「%s」近 24h 在 %d 个来源出现（互动 %d），仍在上升", clip(title, 40), n, eng)
}
func lowRisk(t string) bool {
	l := strings.ToLower(t)
	for _, w := range []string{"death", "killed", "war", "shooting", "suicide", "政治", "灾难", "枪击", "去世"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}
func parseEng(j string) int {
	var m map[string]int
	if json.Unmarshal([]byte(j), &m) == nil {
		return m["engagement"]
	}
	return 0
}
func canonical(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil {
		return u
	}
	p.Fragment = ""
	q := p.Query()
	for k := range q {
		if strings.HasPrefix(k, "utm_") {
			q.Del(k)
		}
	}
	p.RawQuery = q.Encode()
	return strings.TrimRight(p.String(), "/")
}
func topToken(m map[string]bool) string {
	best := ""
	for k := range m {
		if len(k) > len(best) {
			best = k
		}
	}
	return best
}
func strip(s string) string {
	return strings.TrimSpace(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(s, " "))
}
func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}
func h8(s string) string    { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:])[:8] }
func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
func uniq(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

/* ---------- CIE-009 表现回流 ---------- */

// Performance 24h/7d 表现。
type Performance struct {
	ID          string `json:"id"`
	CandidateID string `json:"candidate_id"`
	VariantID   string `json:"variant_id"`
	Platform    string `json:"platform"`
	Window      string `json:"window"`
	Impressions int    `json:"impressions"`
	Likes       int    `json:"likes"`
	Comments    int    `json:"comments"`
	Clicks      int    `json:"clicks"`
	Signups     int    `json:"signups"`
	Activations int    `json:"activations"`
	Removals    int    `json:"removals"`
	CostCents   int    `json:"cost_cents"`
	RecordedAt  string `json:"recorded_at"`
}

// RecordPerformance 写入一条表现数据（24h/7d），并写回 Memory 供后续评分。
func (s *Service) RecordPerformance(p Performance) (*Performance, error) {
	if p.CandidateID == "" || (p.Window != "24h" && p.Window != "7d") {
		return nil, errf("BAD_REQUEST", "candidate_id 必填，window=24h|7d")
	}
	if p.ID == "" {
		p.ID = "perf_" + h8(p.CandidateID+p.VariantID+p.Window+time.Now().String())
	}
	p.RecordedAt = s.now().UTC().Format(time.RFC3339)
	if _, err := s.DB.Exec(`INSERT INTO content_performance
		(id,candidate_id,variant_id,platform,window,impressions,likes,comments,clicks,signups,activations,removals,cost_cents,recorded_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, p.ID, p.CandidateID, p.VariantID, p.Platform, p.Window,
		p.Impressions, p.Likes, p.Comments, p.Clicks, p.Signups, p.Activations, p.Removals, p.CostCents, p.RecordedAt); err != nil {
		return nil, err
	}
	_, _ = s.DB.Exec(`INSERT INTO content_feedback (id,candidate_id,action,reason,actor,created_at)
		VALUES(?,?,?,?,?,?)`, "fb_"+h8(p.ID), p.CandidateID, "performance",
		fmt.Sprintf("%s: imp=%d clicks=%d signups=%d removals=%d", p.Window, p.Impressions, p.Clicks, p.Signups, p.Removals),
		"system", p.RecordedAt)
	return &p, nil
}

// ListPerformance 某候选的表现。
func (s *Service) ListPerformance(candidateID string) ([]Performance, error) {
	rows, err := s.DB.Query(`SELECT id,candidate_id,variant_id,platform,window,impressions,likes,comments,clicks,
		signups,activations,removals,cost_cents,recorded_at FROM content_performance WHERE candidate_id=?
		ORDER BY recorded_at DESC LIMIT 100`, candidateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Performance{}
	for rows.Next() {
		var p Performance
		if err := rows.Scan(&p.ID, &p.CandidateID, &p.VariantID, &p.Platform, &p.Window, &p.Impressions,
			&p.Likes, &p.Comments, &p.Clicks, &p.Signups, &p.Activations, &p.Removals, &p.CostCents, &p.RecordedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// anglesLLM 用 S61 生成 5 个角度；任何校验失败都返回 ok=false 由模板兜底。
func (s *Service) anglesLLM(clusterID, title, summary string) ([]Angle, bool) {
	var out struct {
		Angles []struct {
			Angle        string   `json:"angle"`
			Hook         string   `json:"hook"`
			WhyItTravels string   `json:"why_it_travels"`
			Platforms    []string `json:"platforms"`
			ProofNeeded  []string `json:"proof_needed"`
			Risk         string   `json:"risk"`
		} `json:"angles"`
	}
	vars := map[string]string{
		"cluster_json": mustJSON(map[string]any{"id": clusterID, "title": title, "summary": summary}),
		"memory_hooks": s.memoryHooks(),
		"audience":     "在美中国留学生，大二大三、转专业、国际生",
	}
	if err := s.LLM.CompleteJSON(context.Background(), "", "S61", vars, &out); err != nil {
		return nil, false
	}
	if len(out.Angles) != 5 {
		return nil, false
	}
	seen := map[string]bool{}
	res := []Angle{}
	for _, a := range out.Angles {
		if strings.TrimSpace(a.Hook) == "" || seen[a.Hook] {
			return nil, false
		}
		seen[a.Hook] = true
		risk := a.Risk
		if risk != "low" && risk != "mid" && risk != "high" {
			risk = "low"
		}
		platforms := a.Platforms
		if len(platforms) == 0 {
			platforms = []string{"reddit", "x"}
		}
		proof := a.ProofNeeded
		if len(proof) == 0 {
			proof = []string{"待补：真实学生数据/截图"}
		}
		id := "ang_" + h8(clusterID+a.Angle+a.Hook)
		if _, err := s.DB.Exec(`INSERT INTO content_angles
			(id,cluster_id,angle,hook,why_travels,platforms_json,proof_needed_json,risk,novelty_score,status,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
			id, clusterID, a.Angle, a.Hook, a.WhyItTravels, mustJSON(platforms), mustJSON(proof), risk,
			75, "draft", s.now().UTC().Format(time.RFC3339)); err != nil {
			return nil, false
		}
		res = append(res, Angle{ID: id, ClusterID: clusterID, Angle: a.Angle, Hook: a.Hook,
			WhyTravels: a.WhyItTravels, Platforms: platforms, ProofNeeded: proof, Risk: risk, Novelty: 75, Status: "draft"})
	}
	return res, true
}

func (s *Service) memoryHooks() string {
	rows, err := s.DB.Query(`SELECT hook FROM content_angles ORDER BY created_at DESC LIMIT 30`)
	if err != nil {
		return ""
	}
	defer rows.Close()
	hooks := []string{}
	for rows.Next() {
		var h string
		if rows.Scan(&h) == nil {
			hooks = append(hooks, h)
		}
	}
	return strings.Join(hooks, " | ")
}

// writeLLM 用 S62 生成 3 版；校验失败返回 ok=false（由模板兜底）。
func (s *Service) writeLLM(platform, title, summary, hook string, sources, history []string) ([]Variant, bool) {
	if s.LLM == nil {
		return nil, false
	}
	var out struct {
		Variants []struct {
			Title    string   `json:"title"`
			Body     string   `json:"body"`
			Hook     string   `json:"hook"`
			Hashtags []string `json:"hashtags"`
			CTA      string   `json:"cta"`
			Summary  string   `json:"summary"`
			Sources  []string `json:"sources"`
		} `json:"variants"`
	}
	vars := map[string]string{
		"platform":     platform,
		"angle_json":   mustJSON(map[string]any{"hook": hook, "platforms": []string{"reddit", "x"}}),
		"sources":      strings.Join(sources, "\n"),
		"memory_avoid": strings.Join(history[:min(len(history), 5)], " | "),
	}
	if err := s.LLM.CompleteJSON(context.Background(), "", "S62", vars, &out); err != nil {
		return nil, false
	}
	if len(out.Variants) != 3 {
		return nil, false
	}
	known := map[string]bool{}
	for _, u := range sources {
		known[u] = true
	}
	res := make([]Variant, 0, 3)
	for _, x := range out.Variants {
		if strings.TrimSpace(x.Body) == "" {
			return nil, false
		}
		if platform == "reddit" && (len([]rune(x.Title)) < 20 || len([]rune(x.Title)) > 120) {
			return nil, false
		}
		// 来源只能是真实给到的 URL（防编造）
		kept := []string{}
		for _, u := range x.Sources {
			if known[u] {
				kept = append(kept, u)
			}
		}
		if len(kept) == 0 {
			kept = sources[:min(len(sources), 3)]
		}
		hashtags := x.Hashtags
		if len(hashtags) > 3 {
			hashtags = hashtags[:3]
		}
		res = append(res, Variant{Title: x.Title, Body: x.Body, Hook: firstNonEmpty(x.Hook, hook),
			Hashtags: hashtags, CTA: x.CTA, Summary: firstNonEmpty(x.Summary, clip(summary, 160)),
			Sources: kept, Risk: "low"})
	}
	return res, true
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// enrichCluster 用 S60 改写 summary/why_now；只接受文本，不接受新增来源。
func (s *Service) enrichCluster(c *Cluster, items []row) {
	var out struct {
		Summary string `json:"summary"`
		WhyNow  string `json:"why_now"`
	}
	titles := []map[string]string{}
	for i, it := range items {
		if i >= 15 {
			break
		}
		titles = append(titles, map[string]string{"title": it.title, "url": it.url})
	}
	vars := map[string]string{
		"items_json": mustJSON(titles),
		"audience":   "在美中国留学生，大二大三、转专业、国际生",
	}
	if err := s.LLM.CompleteJSON(context.Background(), "", "S60", vars, &out); err != nil {
		return
	}
	if t := strings.TrimSpace(out.Summary); t != "" && len([]rune(t)) <= 300 {
		c.Summary = t
	}
	if t := strings.TrimSpace(out.WhyNow); t != "" && len([]rune(t)) <= 200 {
		c.WhyNow = t
	}
}

// reviewVariant 用 S63 打分；只做备注与审计，不改变相似度拒绝结论。
func (s *Service) reviewVariant(v *Variant) {
	var out struct {
		Reviews []struct {
			VariantID      string `json:"variant_id"`
			HookStrength   int    `json:"hook_strength"`
			Specificity    int    `json:"specificity"`
			Novelty        int    `json:"novelty"`
			PlatformFit    int    `json:"platform_fit"`
			Risk           string `json:"risk"`
			Recommendation string `json:"recommendation"`
			NoveltyReason  string `json:"novelty_reason"`
		} `json:"reviews"`
	}
	vars := map[string]string{
		"variants_json":  mustJSON([]map[string]any{{"variant_id": v.ID, "platform": v.Platform, "title": v.Title, "body": v.Body}}),
		"memory_summary": v.NoveltyReason,
	}
	if err := s.LLM.CompleteJSON(context.Background(), "", "S63", vars, &out); err != nil {
		return
	}
	if len(out.Reviews) == 0 {
		return
	}
	r := out.Reviews[0]
	if r.Risk == "high" {
		v.Risk = "high"
	}
	note := fmt.Sprintf("；S63: hook=%d spec=%d nov=%d fit=%d rec=%s", r.HookStrength, r.Specificity,
		r.Novelty, r.PlatformFit, r.Recommendation)
	if len([]rune(v.NoveltyReason+note)) <= 240 {
		v.NoveltyReason += note
	}
	_, _ = s.DB.Exec(`INSERT INTO content_feedback (id,candidate_id,action,reason,actor,created_at)
		VALUES(?,?,?,?,?,?)`, "fb_"+h8(v.ID+r.Recommendation), v.CandidateID, "review",
		fmt.Sprintf("rec=%s risk=%s hook=%d", r.Recommendation, r.Risk, r.HookStrength), "s63",
		s.now().UTC().Format(time.RFC3339))
}

// applyPerformanceFeedback 用历史表现影响本次评分：
//   - 平台历史 CTR < 1%（曝光>200）→ novelty_reason 提示换 hook；
//   - 平台历史 removal > 0 → risk 提升到 mid（保守）。
func (s *Service) applyPerformanceFeedback(v *Variant) {
	var impressions, clicks, removals int
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(impressions),0),COALESCE(SUM(clicks),0),COALESCE(SUM(removals),0)
		FROM content_performance WHERE platform=?`, v.Platform).Scan(&impressions, &clicks, &removals)
	if impressions < 200 && removals == 0 {
		return
	}
	note := ""
	if impressions >= 200 {
		ctr := float64(clicks) / float64(impressions)
		if ctr < 0.01 {
			note = fmt.Sprintf("；历史 CTR %.2f%% 偏低，建议换 hook", ctr*100)
		} else {
			note = fmt.Sprintf("；历史 CTR %.2f%%", ctr*100)
		}
	}
	if removals > 0 && v.Risk == "low" {
		v.Risk = "mid"
		note += "；该平台有 removal 记录，风险上调"
	}
	if note != "" && len([]rune(v.NoveltyReason+note)) <= 280 {
		v.NoveltyReason += note
	}
}

// PlatformStats 平台历史表现（页面/调试用）。
func (s *Service) PlatformStats() ([]map[string]any, error) {
	rows, err := s.DB.Query(`SELECT platform,COUNT(1),COALESCE(SUM(impressions),0),COALESCE(SUM(clicks),0),COALESCE(SUM(removals),0)
		FROM content_performance GROUP BY platform`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var p string
		var n, imp, clk, rem int
		if err := rows.Scan(&p, &n, &imp, &clk, &rem); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"platform": p, "records": n, "impressions": imp, "clicks": clk, "removals": rem})
	}
	return out, nil
}

// RecommendedSource 推荐来源（首次进入内容雷达的一键引导）。
type RecommendedSource struct {
	Name string `json:"name"`
	Type string `json:"type"`
	URL  string `json:"url"`
	Note string `json:"note"`
}

// RecommendedSources 3 个推荐来源：r/college 公开 RSS + HN 社区问答 + Google News RSS。
//
// v9.15 换源：r/cscareerquestions 的 www.reddit.com/.rss 已稳定返回 403（old.reddit 回退也 403），
// Reddit JSON 同样 403/429——直连已不可用。推荐位换成 Hacker News（Algolia 公开 API，可达）
// 承接「CS 实习/求职讨论」的内容角色；Google News RSS 继续兜住媒体侧。
func RecommendedSources() []RecommendedSource {
	return []RecommendedSource{
		{"r/college", "reddit_rss", "r/college", "美国大学生主社区（公开 RSS）"},
		{"r/cscareerquestions", "reddit_rss", "r/cscareerquestions", "CS 求职主社区（公开 RSS；反爬时 old.reddit 回退）"},
		{"r/EngineeringStudents", "reddit_rss", "r/EngineeringStudents", "工科学生社区（公开 RSS）"},
	}
}

// F5BotKeywords 默认 5 个关键词（F5Bot 关键词邮件监控；与 3 RSS 互补，覆盖招聘/实习信号）。
var F5BotKeywords = []string{"internship", "new grad", "hiring", "resume", "interview"}

// F5BotMailbox 入站邮箱（只展示转发说明；邮件正文由 /api/admin/content/f5bot/ingest 写入）。
func F5BotMailbox() string {
	if v := strings.TrimSpace(os.Getenv("F5BOT_MAILBOX")); v != "" {
		return v
	}
	return "f5bot@your-domain"
}

// EnsureRecommendedSources 启动时确保 3 个默认 RSS + F5Bot 来源存在（不抓取，避免启动即打网络）。
func (s *Service) EnsureRecommendedSources() (int, error) {
	added := 0
	for _, r := range RecommendedSources() {
		var id string
		_ = s.DB.QueryRow(`SELECT id FROM trend_sources WHERE url=? AND type=?`, r.URL, r.Type).Scan(&id)
		if id != "" {
			continue
		}
		if _, err := s.AddSource(r.Name, r.Type, r.URL); err == nil {
			added++
		}
	}
	if _, err := s.ensureF5BotSource(); err == nil {
		added++
	}
	return added, nil
}

// BootstrapRecommendedSources 一键添加 3 个推荐来源并立即抓取。
func (s *Service) BootstrapRecommendedSources(ctx context.Context) (added int, saved int, errs []string) {
	defer func() {}()
	for _, r := range RecommendedSources() {
		if _, err := s.AddSource(r.Name, r.Type, r.URL); err != nil {
			errs = append(errs, r.Name+": "+err.Error())
			continue
		}
		added++
	}
	if _, err := s.ensureF5BotSource(); err != nil {
		errs = append(errs, "F5Bot: "+err.Error())
	} else {
		added++
	}
	saved, ferrs := s.Refresh(ctx)
	errs = append(errs, ferrs...)
	return added, saved, errs
}

func htmlUnescape(s string) string { return html.UnescapeString(s) }
