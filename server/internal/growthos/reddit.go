// reddit.go — Reddit 真实发布（service_oauth / user_app 直发 + assisted 降级）。
//
// 红线：不存明文密码；只用 refresh_token 换 access token；不自动登录、不模拟点击；
// 低 karma/新账号/触发限频/子版规则拒绝 → 自动转 assisted + 养号待办，绝不硬发。
package growthos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"pivotpath/server/internal/secretbox"
)

// RedditClient 真实 Reddit API 客户端（可注入 base 便于测试）。
type RedditClient struct {
	OAuthBase string // 默认 https://www.reddit.com
	APIBase   string // 默认 https://oauth.reddit.com
	UserAgent string // 必须带，Reddit 会 429 默认 UA
	HTTP      *http.Client
	Box       *secretbox.Box
}

// NewRedditClient 从环境构造（测试可改 OAuthBase/APIBase）。
func NewRedditClient() *RedditClient {
	ua := strings.TrimSpace(getenv("REDDIT_USER_AGENT"))
	if ua == "" {
		ua = "notetooffer-growth/1.0 (contact: ops@notetooffer.app)"
	}
	oauth := strings.TrimRight(getenv("REDDIT_OAUTH_BASE"), "/")
	if oauth == "" {
		oauth = "https://www.reddit.com"
	}
	api := strings.TrimRight(getenv("REDDIT_API_BASE"), "/")
	if api == "" {
		api = "https://oauth.reddit.com"
	}
	return &RedditClient{OAuthBase: oauth, APIBase: api, UserAgent: ua,
		HTTP: &http.Client{Timeout: 15 * time.Second}}
}

// RedditAccount 账号凭证（已解密）。
type RedditAccount struct {
	ID           string
	Username     string
	ClientID     string
	ClientSecret string
	RefreshToken string
	AccessToken  string
	ExpiresAt    string
	Subreddit    string
	Karma        int
	CreatedUTC   int64
}

// token 用 refresh_token 换 access token（password grant 不实现：不存密码）。
func (r *RedditClient) token(ctx context.Context, acc RedditAccount) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if acc.RefreshToken == "" {
		if acc.AccessToken != "" {
			return acc.AccessToken, nil
		}
		return "", errors.New("缺少 refresh_token（assisted 模式？）")
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {acc.RefreshToken}}
	req, err := http.NewRequestWithContext(ctx, "POST", r.OAuthBase+"/api/v1/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(acc.ClientID, acc.ClientSecret)
	req.Header.Set("User-Agent", r.UserAgent)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := r.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("Reddit token 请求失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("Reddit token %d: %s", resp.StatusCode, clipRunes(string(body), 200))
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return "", fmt.Errorf("Reddit token 响应不可解析: %s", clipRunes(string(body), 160))
	}
	return out.AccessToken, nil
}

// Me 调 /api/v1/me 验证连接。
func (r *RedditClient) Me(ctx context.Context, token string) (map[string]any, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", r.APIBase+"/api/v1/me", nil)
	req.Header.Set("Authorization", "bearer "+token)
	req.Header.Set("User-Agent", r.UserAgent)
	resp, err := r.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Reddit /me %d: %s", resp.StatusCode, clipRunes(string(body), 200))
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// Submit 发 self post，返回 live URL。
func (r *RedditClient) Submit(ctx context.Context, token, subreddit, title, text string) (string, map[string]any, error) {
	form := url.Values{
		"sr": {subreddit}, "title": {title}, "kind": {"self"}, "text": {text}, "api_type": {"json"},
	}
	req, err := http.NewRequestWithContext(ctx, "POST", r.APIBase+"/api/submit", strings.NewReader(form.Encode()))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Authorization", "bearer "+token)
	req.Header.Set("User-Agent", r.UserAgent)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := r.HTTP.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("Reddit submit 失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == 429 {
		return "", nil, Err("RATE_LIMITED", "Reddit 限频（429），转 assisted")
	}
	if resp.StatusCode != 200 {
		return "", nil, fmt.Errorf("Reddit submit %d: %s", resp.StatusCode, clipRunes(string(body), 240))
	}
	var out struct {
		JSON struct {
			Errors [][]any `json:"errors"`
			Data   struct {
				URL  string `json:"url"`
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"data"`
		} `json:"json"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", nil, fmt.Errorf("Reddit submit 响应不可解析: %s", clipRunes(string(body), 200))
	}
	if len(out.JSON.Errors) > 0 {
		return "", nil, Err("PLATFORM_REJECTED", fmt.Sprintf("Reddit 拒绝: %v", out.JSON.Errors))
	}
	live := out.JSON.Data.URL
	if live == "" {
		return "", nil, fmt.Errorf("Reddit 未返回 URL: %s", clipRunes(string(body), 200))
	}
	return live, map[string]any{"id": out.JSON.Data.ID, "name": out.JSON.Data.Name}, nil
}

// VerifyLive 发布后确认 URL 可访问（mod 删除/权限问题会 403/404）。
func (r *RedditClient) VerifyLive(ctx context.Context, liveURL string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", liveURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", r.UserAgent)
	resp, err := r.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, nil
}

// RedditAssistedURL 生成 subreddit 发帖页（人工复制粘贴，不需要任何 app）。
func RedditAssistedURL(subreddit, title, text string) string {
	sr := strings.TrimSpace(subreddit)
	if sr == "" {
		sr = "college"
	}
	return "https://www.reddit.com/r/" + url.PathEscape(sr) +
		"/submit?selftext=true&title=" + url.QueryEscape(title) + "&text=" + url.QueryEscape(text)
}

func getenv(k string) string { return strings.TrimSpace(os.Getenv(k)) }
