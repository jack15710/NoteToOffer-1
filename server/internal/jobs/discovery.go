package jobs

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// AI 发现 · 可配置搜索 Provider（r21）。
//
// 与 /admin/platform/sources（RSS/F5Bot 出站内容来源）是两套 IA：
//   - 这里配置的是“岗位源发现”的公开搜索 API（Tavily/Brave/SerpAPI/None）；
//   - 只存 env 变量名，不存明文 key；接口不回显 key；
//   - 环境变量缺失 / provider=none → 不阻塞，回退“LLM 提名 + 服务端 ATS 实测”；
//   - 每次测试/实际搜索按 1 credit 估算并写 admin_audit，用于本月额度/剩余展示。
//
// DeepSeek tool-calling 可按 SearchProvider 接口接入；当前 recommend 已把搜索结果
// 作为“未验证线索”注入 prompt（服务端仍必须 ATS 实测后才写源）。

const (
	DiscoveryProviderTavily  = "tavily"
	DiscoveryProviderBrave   = "brave"
	DiscoveryProviderSerpAPI = "serpapi"
	DiscoveryProviderNone    = "none"

	discKeyProvider      = "jobs.discovery.provider"
	discKeyAPIKeyEnv     = "jobs.discovery.api_key_env"
	discKeyBaseURL       = "jobs.discovery.base_url"
	discKeyMonthlyCredit = "jobs.discovery.monthly_credit_limit"
	discKeyAuto          = "jobs.discovery.auto_recommend_enabled"
	discKeyMinSources    = "jobs.discovery.min_sources"
	discKeyDailyLimit    = "jobs.discovery.daily_limit"
)

var apiKeyEnvRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

type DiscoveryConfig struct {
	Provider             string `json:"provider"`
	APIKeyEnv            string `json:"api_key_env"`
	BaseURL              string `json:"base_url"`
	MonthlyCreditLimit   int    `json:"monthly_credit_limit"`
	AutoRecommendEnabled bool   `json:"auto_recommend_enabled"`
	MinSources           int    `json:"min_sources"`
	DailyLimit           int    `json:"daily_limit"`
}

func defaultDiscoveryConfig() DiscoveryConfig {
	return DiscoveryConfig{Provider: DiscoveryProviderNone, APIKeyEnv: "TAVILY_API_KEY",
		MonthlyCreditLimit: 1000, AutoRecommendEnabled: false, MinSources: 8, DailyLimit: 1}
}

func DiscoveryProviders() []string {
	return []string{DiscoveryProviderTavily, DiscoveryProviderBrave, DiscoveryProviderSerpAPI, DiscoveryProviderNone}
}

// LoadDiscoveryConfig 读 config_items；缺省/坏值回退安全默认，不阻断推荐主流程。
func LoadDiscoveryConfig(db *sql.DB) (DiscoveryConfig, error) {
	cfg := defaultDiscoveryConfig()
	read := func(key string) (string, bool) {
		var raw string
		if err := db.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, key).Scan(&raw); err != nil {
			return "", false
		}
		return raw, true
	}
	if raw, ok := read(discKeyProvider); ok {
		var v string
		if json.Unmarshal([]byte(raw), &v) == nil {
			cfg.Provider = strings.ToLower(strings.TrimSpace(v))
		}
	}
	if !validDiscoveryProvider(cfg.Provider) {
		cfg.Provider = DiscoveryProviderNone
	}
	if raw, ok := read(discKeyAPIKeyEnv); ok {
		var v string
		if json.Unmarshal([]byte(raw), &v) == nil && apiKeyEnvRe.MatchString(strings.TrimSpace(v)) {
			cfg.APIKeyEnv = strings.TrimSpace(v)
		}
	}
	if raw, ok := read(discKeyBaseURL); ok {
		var v string
		if json.Unmarshal([]byte(raw), &v) == nil {
			cfg.BaseURL = strings.TrimSpace(v)
		}
	}
	if raw, ok := read(discKeyMonthlyCredit); ok {
		var v int
		if json.Unmarshal([]byte(raw), &v) == nil && v > 0 {
			cfg.MonthlyCreditLimit = v
		}
	}
	if raw, ok := read(discKeyAuto); ok {
		var v bool
		if json.Unmarshal([]byte(raw), &v) == nil {
			cfg.AutoRecommendEnabled = v
		}
	}
	if raw, ok := read(discKeyMinSources); ok {
		var v int
		if json.Unmarshal([]byte(raw), &v) == nil && v > 0 {
			cfg.MinSources = v
		}
	}
	if raw, ok := read(discKeyDailyLimit); ok {
		var v int
		if json.Unmarshal([]byte(raw), &v) == nil && v > 0 {
			cfg.DailyLimit = v
		}
	}
	cfg.MonthlyCreditLimit = clampInt(cfg.MonthlyCreditLimit, 1, 100000)
	cfg.MinSources = clampInt(cfg.MinSources, 1, 50)
	cfg.DailyLimit = clampInt(cfg.DailyLimit, 1, 24)
	return cfg, nil
}

func validDiscoveryProvider(p string) bool {
	switch p {
	case DiscoveryProviderTavily, DiscoveryProviderBrave, DiscoveryProviderSerpAPI, DiscoveryProviderNone:
		return true
	}
	return false
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ValidateDiscoveryConfig 校验并返回规范化后的配置（admin 保存/测试前调用）。
func ValidateDiscoveryConfig(in DiscoveryConfig) (DiscoveryConfig, error) {
	in.Provider = strings.ToLower(strings.TrimSpace(in.Provider))
	if !validDiscoveryProvider(in.Provider) {
		return in, fmt.Errorf("provider 只允许 tavily / brave / serpapi / none")
	}
	in.APIKeyEnv = strings.TrimSpace(in.APIKeyEnv)
	if in.APIKeyEnv == "" {
		in.APIKeyEnv = "TAVILY_API_KEY"
	}
	if !apiKeyEnvRe.MatchString(in.APIKeyEnv) {
		return in, fmt.Errorf("api_key_env 只允许大写字母/数字/下划线（如 TAVILY_API_KEY），不接收明文 key")
	}
	in.BaseURL = strings.TrimSpace(in.BaseURL)
	if in.BaseURL != "" {
		u, err := url.Parse(in.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			return in, fmt.Errorf("base_url 必须是 http(s)://host/path，且不能带用户信息")
		}
	}
	if in.MonthlyCreditLimit <= 0 || in.MonthlyCreditLimit > 100000 {
		return in, fmt.Errorf("monthly_credit_limit 必须在 1–100000")
	}
	if in.MinSources <= 0 || in.MinSources > 50 {
		return in, fmt.Errorf("min_sources 必须在 1–50")
	}
	if in.DailyLimit <= 0 || in.DailyLimit > 24 {
		return in, fmt.Errorf("daily_limit 必须在 1–24")
	}
	return in, nil
}

// SaveDiscoveryConfig 只写 env 变量名/配置，绝不写明文 key。
func SaveDiscoveryConfig(db *sql.DB, in DiscoveryConfig) (DiscoveryConfig, error) {
	cfg, err := ValidateDiscoveryConfig(in)
	if err != nil {
		return cfg, err
	}
	tx, err := db.Begin()
	if err != nil {
		return cfg, err
	}
	write := func(key string, val any) error {
		b, _ := json.Marshal(val)
		now := time.Now().UTC().Format(time.RFC3339)
		if _, err := tx.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES(?,?,?)
			ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json, updated_at=excluded.updated_at`,
			key, string(b), now); err != nil {
			return err
		}
		return nil
	}
	pairs := []struct {
		key string
		val any
	}{
		{discKeyProvider, cfg.Provider}, {discKeyAPIKeyEnv, cfg.APIKeyEnv},
		{discKeyBaseURL, cfg.BaseURL}, {discKeyMonthlyCredit, cfg.MonthlyCreditLimit},
		{discKeyAuto, cfg.AutoRecommendEnabled}, {discKeyMinSources, cfg.MinSources},
		{discKeyDailyLimit, cfg.DailyLimit},
	}
	for _, p := range pairs {
		if err := write(p.key, p.val); err != nil {
			_ = tx.Rollback()
			return cfg, err
		}
	}
	if err := tx.Commit(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

/* ---------- usage ---------- */

func monthStartUTC(now time.Time) time.Time {
	return time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
}

func dayStartUTC(now time.Time) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// DiscoveryUsage 从 admin_audit 的 jobs_discovery_test/jobs_discovery_search 统计 credit。
func DiscoveryUsage(db *sql.DB, now time.Time) (monthUsed, todayUsed int) {
	for _, row := range []struct {
		since time.Time
		used  *int
	}{{monthStartUTC(now), &monthUsed}, {dayStartUTC(now), &todayUsed}} {
		rows, err := db.Query(`SELECT after_json FROM admin_audit
			WHERE action IN ('jobs_discovery_test','jobs_discovery_search') AND created_at>=?`, row.since.Format(time.RFC3339))
		if err != nil {
			continue
		}
		for rows.Next() {
			var raw string
			if rows.Scan(&raw) != nil || strings.TrimSpace(raw) == "" {
				continue
			}
			var doc struct {
				CreditEstimate int  `json:"credit_estimate"`
				OK             bool `json:"ok"`
			}
			if json.Unmarshal([]byte(raw), &doc) == nil && doc.OK {
				n := doc.CreditEstimate
				if n <= 0 {
					n = 1
				}
				*row.used += n
			}
		}
		rows.Close()
	}
	return
}

// AutoRecommendCountToday 自动补源当天已执行次数（admin_audit）。
func AutoRecommendCountToday(db *sql.DB) int {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action='jobs_recommend_sources_auto' AND created_at>=?`,
		dayStartUTC(time.Now()).Format(time.RFC3339)).Scan(&n)
	return n
}

type DiscoveryAdminView struct {
	Config        DiscoveryConfig `json:"config"`
	Configured    bool            `json:"configured"`
	APIKeyPresent bool            `json:"api_key_present"`
	Status        string          `json:"status"`
	ProviderLabel string          `json:"provider_label"`
	Providers     []string        `json:"providers"`
	UsedThisMonth int             `json:"used_this_month"`
	Remaining     int             `json:"remaining"`
	UsedToday     int             `json:"used_today"`
	DailyLimit    int             `json:"daily_limit"`
}

func DiscoveryAdminStatus(db *sql.DB) (*DiscoveryAdminView, error) {
	cfg, err := LoadDiscoveryConfig(db)
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(os.Getenv(cfg.APIKeyEnv))
	usedMonth, usedToday := DiscoveryUsage(db, time.Now())
	v := &DiscoveryAdminView{Config: cfg, APIKeyPresent: key != "", Providers: DiscoveryProviders(),
		UsedThisMonth: usedMonth, Remaining: cfg.MonthlyCreditLimit - usedMonth,
		UsedToday: usedToday, DailyLimit: cfg.DailyLimit, ProviderLabel: discoveryProviderLabel(cfg.Provider)}
	v.Configured = cfg.Provider != DiscoveryProviderNone && key != ""
	switch {
	case cfg.Provider == DiscoveryProviderNone:
		v.Status = "未启用（provider=none；推荐仍走 LLM 提名 + ATS 实测）"
	case key == "":
		v.Status = "未配置（环境变量 " + cfg.APIKeyEnv + " 缺失）→ 自动回退 ATS 源验证"
	default:
		v.Status = "已配置（" + v.ProviderLabel + "）"
	}
	if v.Remaining < 0 {
		v.Remaining = 0
	}
	return v, nil
}

func discoveryProviderLabel(p string) string {
	switch p {
	case DiscoveryProviderTavily:
		return "Tavily"
	case DiscoveryProviderBrave:
		return "Brave Search"
	case DiscoveryProviderSerpAPI:
		return "SerpAPI"
	default:
		return "None"
	}
}

/* ---------- SearchProvider 适配器 ---------- */

type SearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}

type SearchProvider interface {
	Name() string
	Search(ctx context.Context, query string, limit int) ([]SearchResult, error)
}

type noneProvider struct{}

func (noneProvider) Name() string { return "none" }
func (noneProvider) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	return nil, errors.New("search provider disabled (none)")
}

func NewSearchProvider(cfg DiscoveryConfig) (SearchProvider, error) {
	if cfg.Provider == DiscoveryProviderNone {
		return noneProvider{}, nil
	}
	key := strings.TrimSpace(os.Getenv(cfg.APIKeyEnv))
	if key == "" {
		return nil, fmt.Errorf("环境变量 %s 未配置（不回落明文 key）", cfg.APIKeyEnv)
	}
	hc := &http.Client{Timeout: 20 * time.Second}
	switch cfg.Provider {
	case DiscoveryProviderTavily:
		base := cfg.BaseURL
		if base == "" {
			base = "https://api.tavily.com/search"
		}
		return &tavilyProvider{key: key, base: base, client: hc}, nil
	case DiscoveryProviderBrave:
		base := cfg.BaseURL
		if base == "" {
			base = "https://api.search.brave.com/res/v1/web/search"
		}
		return &braveProvider{key: key, base: base, client: hc}, nil
	case DiscoveryProviderSerpAPI:
		base := cfg.BaseURL
		if base == "" {
			base = "https://serpapi.com/search.json"
		}
		return &serpAPIProvider{key: key, base: base, client: hc}, nil
	}
	return nil, fmt.Errorf("不支持的 provider %q", cfg.Provider)
}

type tavilyProvider struct {
	key, base string
	client    *http.Client
}

func (p *tavilyProvider) Name() string { return "tavily" }

func (p *tavilyProvider) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	limit = clampInt(limit, 1, 20)
	payload := map[string]any{"api_key": p.key, "query": query,
		"max_results": limit, "search_depth": "basic", "include_answer": false}
	if domains := siteDomains(query); len(domains) > 0 {
		payload["include_domains"] = domains
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.base, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Tavily HTTP %d", resp.StatusCode)
	}
	var doc struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	out := make([]SearchResult, 0, len(doc.Results))
	for _, r := range doc.Results {
		out = append(out, SearchResult{Title: r.Title, URL: r.URL, Snippet: r.Content})
	}
	return out, nil
}

type braveProvider struct {
	key, base string
	client    *http.Client
}

func (p *braveProvider) Name() string { return "brave" }

func (p *braveProvider) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	limit = clampInt(limit, 1, 20)
	u := p.base + "?q=" + url.QueryEscape(query) + "&count=" + fmt.Sprintf("%d", limit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", p.key)
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Brave HTTP %d", resp.StatusCode)
	}
	var doc struct {
		Web struct {
			Results []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
			} `json:"results"`
		} `json:"web"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	out := make([]SearchResult, 0, len(doc.Web.Results))
	for _, r := range doc.Web.Results {
		out = append(out, SearchResult{Title: r.Title, URL: r.URL, Snippet: r.Description})
	}
	return out, nil
}

type serpAPIProvider struct {
	key, base string
	client    *http.Client
}

func (p *serpAPIProvider) Name() string { return "serpapi" }

func (p *serpAPIProvider) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	limit = clampInt(limit, 1, 20)
	u := p.base + "?engine=google&q=" + url.QueryEscape(query) + "&num=" +
		fmt.Sprintf("%d", limit) + "&api_key=" + url.QueryEscape(p.key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("SerpAPI HTTP %d", resp.StatusCode)
	}
	var doc struct {
		Organic []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
		} `json:"organic_results"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	out := make([]SearchResult, 0, len(doc.Organic))
	for _, r := range doc.Organic {
		out = append(out, SearchResult{Title: r.Title, URL: r.Link, Snippet: r.Snippet})
	}
	return out, nil
}

/* ---------- test ---------- */

type DiscoveryTestResult struct {
	OK             bool           `json:"ok"`
	Provider       string         `json:"provider"`
	Configured     bool           `json:"configured"`
	Query          string         `json:"query"`
	LatencyMS      int64          `json:"latency_ms"`
	CreditEstimate int            `json:"credit_estimate"`
	ResultsCount   int            `json:"results_count"`
	Results        []SearchResult `json:"results"`
	UsedThisMonth  int            `json:"used_this_month"`
	Remaining      int            `json:"remaining"`
	Error          string         `json:"error,omitempty"`
}

// RunDiscoveryTest 用配置的 provider 发一条测试查询；写 admin_audit；不回显 key。
// 额度/每日上限按 admin_audit 统计；失败不消耗 credit。
func (s *Service) RunDiscoveryTest(ctx context.Context, actor, query string) (*DiscoveryTestResult, error) {
	cfg, err := LoadDiscoveryConfig(s.DB)
	if err != nil {
		return nil, err
	}
	query = strings.TrimSpace(query)
	if query == "" {
		query = "US backend engineer jobs site:boards.greenhouse.io OR site:jobs.lever.co"
	}
	res := &DiscoveryTestResult{Provider: cfg.Provider, Query: query, Results: []SearchResult{}}
	if cfg.Provider == DiscoveryProviderNone {
		res.Error = "provider=none（未启用外部搜索；推荐回退 ATS 源验证）"
		_ = RecordAudit(s.DB, actor, ActionDiscoveryTest, "jobs.discovery-test", nil, map[string]any{
			"provider": cfg.Provider, "query": query, "ok": false, "credit_estimate": 0, "error": res.Error,
		})
		return res, nil
	}
	provider, perr := NewSearchProvider(cfg)
	if perr != nil {
		res.Error = perr.Error()
		res.UsedThisMonth, _ = DiscoveryUsage(s.DB, time.Now())
		res.Remaining = cfg.MonthlyCreditLimit - res.UsedThisMonth
		_ = RecordAudit(s.DB, actor, ActionDiscoveryTest, "jobs.discovery-test", nil, map[string]any{
			"provider": cfg.Provider, "query": query, "ok": false, "credit_estimate": 0,
			"error": res.Error, "results_count": 0,
		})
		return res, nil
	}
	res.Configured = true
	usedMonth, _ := DiscoveryUsage(s.DB, time.Now())
	if usedMonth+1 > cfg.MonthlyCreditLimit {
		res.Error = fmt.Sprintf("本月搜索额度已用尽（%d/%d）", usedMonth, cfg.MonthlyCreditLimit)
		res.UsedThisMonth, res.Remaining = usedMonth, 0
		_ = RecordAudit(s.DB, actor, ActionDiscoveryTest, "jobs.discovery-test", nil, map[string]any{
			"provider": cfg.Provider, "query": query, "ok": false, "credit_estimate": 0, "error": res.Error,
		})
		return res, nil
	}
	start := time.Now()
	results, serr := provider.Search(ctx, query, 5)
	res.LatencyMS = time.Since(start).Milliseconds()
	if serr != nil {
		res.Error = serr.Error()
		res.UsedThisMonth = usedMonth
		res.Remaining = cfg.MonthlyCreditLimit - usedMonth
		_ = RecordAudit(s.DB, actor, ActionDiscoveryTest, "jobs.discovery-test", nil, map[string]any{
			"provider": cfg.Provider, "query": query, "ok": false, "credit_estimate": 0,
			"latency_ms": res.LatencyMS, "error": res.Error, "results_count": 0,
		})
		return res, nil
	}
	res.OK = true
	res.ResultsCount = len(results)
	res.Results = capResults(results, 5)
	res.CreditEstimate = 1
	res.UsedThisMonth = usedMonth + 1
	res.Remaining = cfg.MonthlyCreditLimit - res.UsedThisMonth
	_ = RecordAudit(s.DB, actor, ActionDiscoveryTest, "jobs.discovery-test", nil, map[string]any{
		"provider": cfg.Provider, "query": query, "ok": true, "credit_estimate": 1,
		"latency_ms": res.LatencyMS, "results_count": res.ResultsCount,
	})
	return res, nil
}

func capResults(in []SearchResult, n int) []SearchResult {
	if len(in) > n {
		in = in[:n]
	}
	out := make([]SearchResult, len(in))
	copy(out, in)
	return out
}

// searchForRecommendationMulti 可选：provider 已配置且有额度时，按多个 site: 查询搜索，
// 把真实 ATS 搜索结果 URL 抽成候选 token（不依赖 LLM 记忆）。
// 无 key/无额度/失败一律返回空，不阻塞推荐主流程。
func (s *Service) searchForRecommendationMulti(ctx context.Context, queries []string) (string, []llmSourceCandidate) {
	cfg, err := LoadDiscoveryConfig(s.DB)
	if err != nil || cfg.Provider == DiscoveryProviderNone || len(queries) == 0 {
		return "", nil
	}
	usedMonth, _ := DiscoveryUsage(s.DB, time.Now())
	if usedMonth+len(queries) > cfg.MonthlyCreditLimit {
		return "", nil
	}
	p, err := NewSearchProvider(cfg)
	if err != nil {
		return "", nil
	}
	all := make([]SearchResult, 0, 24)
	okQueries := 0
	for _, q := range queries {
		if strings.TrimSpace(q) == "" {
			continue
		}
		results, err := p.Search(ctx, q, 6)
		if err != nil || len(results) == 0 {
			continue
		}
		okQueries++
		all = append(all, results...)
	}
	if len(all) == 0 {
		return "", nil
	}
	_ = RecordAudit(s.DB, "system", ActionDiscoverySearch, "jobs.discovery-search", nil, map[string]any{
		"provider": cfg.Provider, "queries": queries, "ok": true,
		"credit_estimate": okQueries, "results_count": len(all),
	})
	// 去重 URL，保留搜索顺序。
	seenURL := map[string]bool{}
	uniq := make([]SearchResult, 0, len(all))
	for _, r := range all {
		if r.URL == "" || seenURL[r.URL] {
			continue
		}
		seenURL[r.URL] = true
		uniq = append(uniq, r)
	}
	var b strings.Builder
	for _, r := range capResults(uniq, 12) {
		fmt.Fprintf(&b, "- %s | %s | %s\n", r.Title, r.URL, truncateRunes(r.Snippet, 200))
	}
	return b.String(), candidatesFromSearchResults(uniq)
}

func siteDomains(query string) []string {
	re := regexp.MustCompile(`(?i)site:([a-z0-9.-]+)`)
	ms := re.FindAllStringSubmatch(query, -1)
	out := make([]string, 0, len(ms))
	seen := map[string]bool{}
	for _, m := range ms {
		d := strings.ToLower(strings.TrimSpace(m[1]))
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

// candidatesFromSearchResults 只从 URL 抽取已验证格式的 ATS board token；
// 搜索结果是未验证线索，随后仍由 verifyPublicBoard 实测。
func candidatesFromSearchResults(results []SearchResult) []llmSourceCandidate {
	out := make([]llmSourceCandidate, 0, len(results))
	seen := map[string]bool{}
	for _, r := range results {
		c, ok := candidateFromATSURL(r.URL)
		if !ok || seen[c.ATS+":"+c.Token] {
			continue
		}
		seen[c.ATS+":"+c.Token] = true
		if strings.TrimSpace(c.Company) == "" {
			c.Company = c.Token
		}
		c.Confidence = "medium"
		c.Reason = "来自搜索结果的真实 ATS 链接（服务端已解析，待实测）"
		out = append(out, c)
		if len(out) >= 8 {
			break
		}
	}
	return out
}

func candidateFromATSURL(raw string) (llmSourceCandidate, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return llmSourceCandidate{}, false
	}
	host := strings.ToLower(u.Hostname())
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		return llmSourceCandidate{}, false
	}
	switch host {
	case "boards.greenhouse.io", "job-boards.greenhouse.io":
		if parts[0] == "embed" || parts[0] == "jobs" {
			return llmSourceCandidate{}, false
		}
		token := strings.TrimSpace(parts[0])
		if !validToken(token) {
			return llmSourceCandidate{}, false
		}
		return llmSourceCandidate{Company: token, ATS: SourceGreenhouse, Token: token, CareersURL: raw}, true
	case "jobs.lever.co":
		token := strings.TrimSpace(parts[0])
		if !validToken(token) {
			return llmSourceCandidate{}, false
		}
		return llmSourceCandidate{Company: token, ATS: SourceLever, Token: token, CareersURL: raw}, true
	default:
		return llmSourceCandidate{}, false
	}
}
