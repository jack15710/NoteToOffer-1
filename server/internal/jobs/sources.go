package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// maxSourceBytes 单个 board 响应上限（Stripe/Gopuff 全量含 JD 约 6–8MB；64MB 留足余量）。
const maxSourceBytes = 64 << 20

var (
	// 只移除真实 HTML 标签；不碰 "C++ < Java" 这类文本比较。
	htmlTagRe     = regexp.MustCompile(`(?is)<\s*/?\s*(?:a|abbr|article|aside|b|blockquote|body|br|button|code|div|em|figcaption|figure|footer|h[1-6]|head|header|hr|html|i|img|li|link|main|meta|nav|ol|p|pre|section|small|span|strong|style|table|tbody|td|tfoot|th|thead|tr|u|ul|script)(?:\s[^>]*)?/?\s*>`)
	htmlCommentRe = regexp.MustCompile(`(?is)<!--.*?-->`)
)

type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" || s == "" {
		*f = ""
		return nil
	}
	if s[0] == '"' {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*f = flexString(v)
		return nil
	}
	// 数字 id / 毫秒时间戳
	*f = flexString(strings.Trim(s, `"`))
	return nil
}

// fetch 拉取一个 board 并解析。返回 fetched=API 原始条数（含被丢弃的缺 URL/标题）。
func (s *Service) fetch(ctx context.Context, src Source) ([]Posting, int, error) {
	var url string
	if src.Type == SourceGreenhouse {
		url = strings.TrimRight(s.GreenhouseBase, "/") + "/v1/boards/" + src.Token + "/jobs?content=true"
	} else {
		url = strings.TrimRight(s.LeverBase, "/") + "/v0/postings/" + src.Token + "?mode=json"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "PivotPath/7.1 job-discovery (public ATS; contact: support@notetooffer.com)")
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("请求 %s 失败: %w", src.Token, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, 0, fmt.Errorf("%s board 不可访问（HTTP %d）", src.Token, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxSourceBytes+1))
	if err != nil {
		return nil, 0, fmt.Errorf("读取 %s 响应失败: %w", src.Token, err)
	}
	if len(body) > maxSourceBytes {
		return nil, 0, fmt.Errorf("%s 响应超过 64MB，已跳过", src.Token)
	}
	if src.Type == SourceGreenhouse {
		return parseGreenhouse(src, body)
	}
	return parseLever(src, body)
}

type greenhouseDoc struct {
	Jobs []struct {
		ID             flexString `json:"id"`
		Title          string     `json:"title"`
		AbsoluteURL    string     `json:"absolute_url"`
		CompanyName    string     `json:"company_name"`
		Content        string     `json:"content"`
		FirstPublished string     `json:"first_published"`
		UpdatedAt      string     `json:"updated_at"`
		Location       struct {
			Name string `json:"name"`
		} `json:"location"`
	} `json:"jobs"`
}

func parseGreenhouse(src Source, body []byte) ([]Posting, int, error) {
	var doc greenhouseDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, 0, fmt.Errorf("Greenhouse %s 响应不是合法 JSON: %w", src.Token, err)
	}
	out := make([]Posting, 0, len(doc.Jobs))
	for _, j := range doc.Jobs {
		company := src.Company
		if company == "" {
			company = strings.TrimSpace(j.CompanyName)
		}
		if company == "" {
			company = src.Token
		}
		p := Posting{
			Source:      SourceGreenhouse,
			SourceJobID: strings.TrimSpace(string(j.ID)),
			Company:     company,
			Title:       j.Title,
			Location:    j.Location.Name,
			URL:         strings.TrimSpace(j.AbsoluteURL),
			Description: HTMLToText(j.Content),
			PostedAt:    firstNonEmpty(j.FirstPublished, j.UpdatedAt),
			Remote:      looksRemote(j.Location.Name, j.Title),
		}
		p, ok := normalizePosting(p)
		if !ok {
			continue
		}
		out = append(out, p)
	}
	return out, len(doc.Jobs), nil
}

type leverRow struct {
	ID               flexString `json:"id"`
	Text             string     `json:"text"`
	HostedURL        string     `json:"hostedUrl"`
	ApplyURL         string     `json:"applyUrl"`
	Description      string     `json:"description"`
	DescriptionPlain string     `json:"descriptionPlain"`
	Opening          string     `json:"opening"`
	OpeningPlain     string     `json:"openingPlain"`
	AdditionalPlain  string     `json:"additionalPlain"`
	CreatedAt        flexString `json:"createdAt"`
	WorkplaceType    string     `json:"workplaceType"`
	Country          string     `json:"country"`
	Categories       struct {
		Location     string   `json:"location"`
		AllLocations []string `json:"allLocations"`
		Department   string   `json:"department"`
		Team         string   `json:"team"`
	} `json:"categories"`
	Lists []struct {
		Text    string `json:"text"`
		Content string `json:"content"`
	} `json:"lists"`
}

func parseLever(src Source, body []byte) ([]Posting, int, error) {
	var rows []leverRow
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, 0, fmt.Errorf("Lever %s 响应不是合法 JSON: %w", src.Token, err)
	}
	out := make([]Posting, 0, len(rows))
	for _, r := range rows {
		loc := r.Categories.Location
		if len(r.Categories.AllLocations) > 1 {
			uniq := make([]string, 0, 4)
			seen := map[string]bool{}
			for _, l := range r.Categories.AllLocations {
				l = strings.TrimSpace(l)
				if l == "" || seen[l] {
					continue
				}
				seen[l] = true
				uniq = append(uniq, l)
				if len(uniq) == 3 {
					break
				}
			}
			if len(uniq) > 0 {
				loc = strings.Join(uniq, " • ")
			}
		}
		desc := strings.TrimSpace(r.DescriptionPlain)
		if desc == "" {
			desc = HTMLToText(r.Description)
		}
		open := strings.TrimSpace(r.OpeningPlain)
		if open == "" {
			open = HTMLToText(r.Opening)
		}
		parts := []string{desc}
		if open != "" && open != desc {
			parts = append(parts, open)
		}
		for _, l := range r.Lists {
			t := strings.TrimSpace(l.Text)
			c := HTMLToText(l.Content)
			if t != "" {
				parts = append(parts, t)
			}
			if c != "" {
				parts = append(parts, c)
			}
		}
		if strings.TrimSpace(r.AdditionalPlain) != "" {
			parts = append(parts, strings.TrimSpace(r.AdditionalPlain))
		}
		url := strings.TrimSpace(r.HostedURL)
		if url == "" {
			url = strings.TrimSpace(r.ApplyURL)
		}
		p := Posting{
			Source:      SourceLever,
			SourceJobID: strings.TrimSpace(string(r.ID)),
			Company:     src.Company,
			Title:       r.Text,
			Location:    loc,
			URL:         url,
			Description: strings.Join(nonEmpty(parts), "\n\n"),
			PostedAt:    leverTime(string(r.CreatedAt)),
			Remote:      strings.EqualFold(strings.TrimSpace(r.WorkplaceType), "remote") || looksRemote(loc, r.Text),
		}
		p, ok := normalizePosting(p)
		if !ok {
			continue
		}
		out = append(out, p)
	}
	return out, len(rows), nil
}

func leverTime(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if ms, err := strconv.ParseInt(raw, 10, 64); err == nil {
		// Lever 的 createdAt 是毫秒时间戳（字符串）。
		return time.UnixMilli(ms).UTC().Format(time.RFC3339)
	}
	return raw
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func nonEmpty(in []string) []string {
	out := in[:0]
	for _, s := range in {
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

func looksRemote(location, title string) bool {
	s := strings.ToLower(location + " " + title)
	return strings.Contains(s, "remote") || strings.Contains(s, "anywhere") || strings.Contains(s, "distributed")
}

// HTMLToText 把公开 ATS 的 HTML JD 转纯文本：
//   - Greenhouse content 是二次转义（&lt;p&gt;）→ 先 unescape 一次再剥标签；
//   - Lever description/lists 是原始 HTML；
//   - 列表项保留 "• "，段落/标题/div/br 转换行；压缩连续空白与多余空行。
func HTMLToText(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	s := html.UnescapeString(raw)
	s = htmlCommentRe.ReplaceAllString(s, "")
	// 块级标签 → 换行；li → 项目符号（在剥标签前替换）。
	blockOpen := regexp.MustCompile(`(?is)<\s*(?:br|/p|/div|/h[1-6]|/li|/tr|/section|/article|/blockquote|/pre)\s*/?\s*>`)
	listOpen := regexp.MustCompile(`(?is)<\s*li(?:\s[^>]*)?>`)
	s = listOpen.ReplaceAllString(s, "\n• ")
	s = blockOpen.ReplaceAllString(s, "\n")
	s = htmlTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := false
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			if len(out) > 0 && !blank {
				out = append(out, "")
				blank = true
			}
			continue
		}
		out = append(out, line)
		blank = false
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
