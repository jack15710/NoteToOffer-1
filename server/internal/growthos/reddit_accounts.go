package growthos

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"time"
)

// RedditConnectInput 连接 Reddit 的入参（不接受密码）。
type RedditConnectInput struct {
	Mode           string `json:"mode"` // service_oauth | user_app | assisted
	Username       string `json:"username"`
	ClientID       string `json:"client_id"`
	ClientSecret   string `json:"client_secret"`
	RefreshToken   string `json:"refresh_token"`
	DefaultSubreddit string `json:"default_subreddit"`
}

// RedditAccountView 对外视图（不含密文）。
type RedditAccountView struct {
	ID          string `json:"id"`
	Mode        string `json:"mode"`
	Username    string `json:"username"`
	Subreddit   string `json:"default_subreddit"`
	Karma       int    `json:"karma"`
	AgeDays     int    `json:"account_age_days"`
	Status      string `json:"status"`
	ConnectedAt string `json:"connected_at"`
	LastError   string `json:"last_error"`
}

// ConnectReddit 保存凭证（加密）并尝试验证（失败也保存，标记错误，assisted 仍可用）。
func (s *Service) ConnectReddit(ctx context.Context, in RedditConnectInput) (*RedditAccountView, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		mode = "user_app"
	}
	if mode != "service_oauth" && mode != "user_app" && mode != "assisted" {
		return nil, Err("BAD_REQUEST", "mode 必须是 service_oauth/user_app/assisted")
	}
	if mode != "assisted" {
		if strings.TrimSpace(in.ClientID) == "" || strings.TrimSpace(in.ClientSecret) == "" ||
			strings.TrimSpace(in.RefreshToken) == "" {
			return nil, Err("BAD_REQUEST", "client_id/client_secret/refresh_token 必填（不接收密码）")
		}
	}
	id := newID("sacc")
	now := time.Now().UTC()
	enc := func(v string) string {
		if s.Secrets == nil || v == "" {
			return ""
		}
		out, _ := s.Secrets.Encrypt(v)
		return out
	}
	if _, err := s.DB.Exec(`INSERT INTO social_accounts
		(id,platform,handle,username,mode,status,client_id,client_secret_enc,refresh_token_enc,
		 default_subreddit,connected_at,created_at)
		VALUES(?,'reddit',?,?,?,'active',?,?,?,?,?,?)`,
		id, in.Username, in.Username, mode, in.ClientID, enc(in.ClientSecret), enc(in.RefreshToken),
		strings.TrimSpace(in.DefaultSubreddit), ts(now), ts(now)); err != nil {
		return nil, internalErr("保存 Reddit 账号", err)
	}
	if mode != "assisted" {
		if _, err := s.TestRedditAccount(ctx, id); err != nil {
			_, _ = s.DB.Exec(`UPDATE social_accounts SET last_error=? WHERE id=?`, err.Error(), id)
		}
	}
	return s.getRedditView(id)
}

// TestRedditAccount 调 /api/v1/me，回填 username/karma/age。
func (s *Service) TestRedditAccount(ctx context.Context, id string) (*RedditAccountView, error) {
	a, err := s.loadRedditAccount(id)
	if err != nil {
		return nil, err
	}
	tok, err := s.Reddit.token(ctx, a)
	if err != nil {
		return nil, err
	}
	me, err := s.Reddit.Me(ctx, tok)
	if err != nil {
		return nil, err
	}
	name, _ := me["name"].(string)
	karma := 0
	if v, ok := me["link_karma"].(float64); ok {
		karma += int(v)
	}
	if v, ok := me["comment_karma"].(float64); ok {
		karma += int(v)
	}
	var created int64
	if v, ok := me["created_utc"].(float64); ok {
		created = int64(v)
	}
	if _, err := s.DB.Exec(`UPDATE social_accounts SET username=?, handle=?, karma=?, account_created_utc=?,
		last_error='', status='active' WHERE id=?`, name, name, karma, created, id); err != nil {
		return nil, internalErr("回填 Reddit 账号", err)
	}
	return s.getRedditView(id)
}

// ListRedditAccounts 账号列表（视图）。
func (s *Service) ListRedditAccounts() ([]RedditAccountView, error) {
	rows, err := s.DB.Query(`SELECT id,username,mode,status,default_subreddit,karma,account_created_utc,connected_at,last_error
		FROM social_accounts WHERE platform='reddit' ORDER BY created_at DESC LIMIT 50`)
	if err != nil {
		return nil, internalErr("读取 Reddit 账号", err)
	}
	defer rows.Close()
	out := []RedditAccountView{}
	for rows.Next() {
		var v RedditAccountView
		var created int64
		if err := rows.Scan(&v.ID, &v.Username, &v.Mode, &v.Status, &v.Subreddit, &v.Karma, &created, &v.ConnectedAt, &v.LastError); err != nil {
			return nil, err
		}
		if created > 0 {
			v.AgeDays = int(time.Since(time.Unix(created, 0)).Hours() / 24)
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Service) getRedditView(id string) (*RedditAccountView, error) {
	var v RedditAccountView
	var created int64
	err := s.DB.QueryRow(`SELECT id,username,mode,status,default_subreddit,karma,account_created_utc,connected_at,last_error
		FROM social_accounts WHERE id=?`, id).
		Scan(&v.ID, &v.Username, &v.Mode, &v.Status, &v.Subreddit, &v.Karma, &created, &v.ConnectedAt, &v.LastError)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, Err("NOT_FOUND", "账号不存在")
	}
	if err != nil {
		return nil, err
	}
	if created > 0 {
		v.AgeDays = int(time.Since(time.Unix(created, 0)).Hours() / 24)
	}
	return &v, nil
}

// AssistedRedditLink 人工发布链接（标题/正文预填）。
func (s *Service) AssistedRedditLink(subreddit, title, body string) string {
	if strings.TrimSpace(subreddit) == "" {
		subreddit = "college"
	}
	return "https://www.reddit.com/r/" + url.PathEscape(subreddit) +
		"/submit?selftext=true&title=" + url.QueryEscape(title) + "&text=" + url.QueryEscape(body)
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// TestPost 发一条测试帖（真调用 /api/submit），返回 live URL；失败生成 assisted 待办。
func (s *Service) TestPost(ctx context.Context, id, subreddit, title, text string) (map[string]any, error) {
	if ctx == nil { ctx = context.Background() }
	acc, err := s.loadRedditAccount(id)
	if err != nil { return nil, err }
	sr := strings.TrimSpace(subreddit)
	if sr == "" { sr = acc.Subreddit }
	if sr == "" { sr = "test" }
	if strings.TrimSpace(title) == "" { title = "NotetoOffer connection test" }
	token, err := s.Reddit.token(ctx, acc)
	if err != nil {
		s.queueAssistedTask("reddit_test", "Reddit 测试帖失败：取 token 失败 "+err.Error())
		return nil, err
	}
	live, _, err := s.Reddit.Submit(ctx, token, sr, title, text)
	if err != nil {
		s.queueAssistedTask("reddit_test", "Reddit 测试帖失败："+err.Error())
		return nil, err
	}
	code, _ := s.Reddit.VerifyLive(ctx, live)
	return map[string]any{"live_url": live, "subreddit": sr, "http_status": code}, nil
}

func (s *Service) queueAssistedTask(kind, why string) {
	now := ts(s.now())
	_, _ = s.DB.Exec(`INSERT INTO ops_tasks (id,kind,title,why,platform,checklist_json,status,priority,due_at,created_at,updated_at)
		VALUES(?,?,?,?,'reddit','[]','open','high',?,?,?)`,
		newID("task"), kind, "Reddit 转人工发布（assisted）", why, ts(s.now().Add(24*time.Hour)), now, now)
}
