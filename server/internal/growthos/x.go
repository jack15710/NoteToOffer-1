// x.go — X（Twitter）OAuth2 PKCE 授权与真直发。
// 无凭证时绝不伪造 live URL；发布失败/未授权一律降级 assisted（intent 链接）。
package growthos

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// XClient OAuth2 PKCE 客户端（base 可注入便于测试）。
type XClient struct {
	OAuthBase string
	APIBase   string
	ClientID  string
	HTTP      *http.Client
	Box       *SecretBox // 复用 secretbox.Box 的接口（见 x_box.go）
}

// SecretBox 最小加解密接口（避免循环依赖，便于测试）。
type SecretBox interface {
	Encrypt(string) (string, error)
	Decrypt(string) (string, error)
}

// NewXClient 从环境构造。
func NewXClient() *XClient {
	ob := strings.TrimRight(envOr("X_OAUTH_BASE", "https://twitter.com"), "/")
	ab := strings.TrimRight(envOr("X_API_BASE", "https://api.x.com"), "/")
	return &XClient{OAuthBase: ob, APIBase: ab, ClientID: os.Getenv("X_CLIENT_ID"),
		HTTP: &http.Client{Timeout: 15 * time.Second}}
}

func envOr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" { return v }
	return def
}

// PKCE 生成 verifier / challenge（S256）。
func PKCE() (verifier, challenge string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil { return }
	verifier = base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return
}

// StartURL 返回授权 URL，并把 state/verifier 落库。
func (s *Service) XStartURL(redirect string) (string, error) {
	if s.X == nil || s.X.ClientID == "" {
		return "", Err("PROVIDER_NOT_CONFIGURED", "未配置 X_CLIENT_ID")
	}
	verifier, challenge, err := PKCE()
	if err != nil { return "", err }
	state := randomHex(16)
	now := ts(s.now())
	if s.Secrets != nil {
		if enc, e := s.Secrets.Encrypt(verifier); e == nil { verifier = enc }
	}
	if _, err := s.DB.Exec(`INSERT INTO oauth_states (state,platform,verifier,redirect,created_at) VALUES(?,?,?,?,?)`,
		state, "x", verifier, redirect, now); err != nil { return "", err }
	q := url.Values{
		"response_type": {"code"}, "client_id": {s.X.ClientID}, "redirect_uri": {redirect},
		"scope": {"tweet.read tweet.write users.read offline.access"},
		"state": {state}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}
	return s.X.OAuthBase + "/i/oauth2/authorize?" + q.Encode(), nil
}

// XCallback 用 code 换 token，保存到 social_accounts（platform=x）。
func (s *Service) XCallback(ctx context.Context, state, code string) (*RedditAccountView, error) {
	if ctx == nil { ctx = context.Background() }
	var verifier, redirect string
	if err := s.DB.QueryRow(`SELECT verifier,redirect FROM oauth_states WHERE state=? AND platform='x'`, state).
		Scan(&verifier, &redirect); err != nil {
		return nil, Err("BAD_REQUEST", "state 无效或已过期")
	}
	if s.Secrets != nil {
		if v, e := s.Secrets.Decrypt(verifier); e == nil { verifier = v }
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect},
		"client_id": {s.X.ClientID}, "code_verifier": {verifier}}
	tok, err := s.xToken(ctx, form)
	if err != nil { return nil, err }
	if err := s.saveXAccount(ctx, tok); err != nil { return nil, err }
	_, _ = s.DB.Exec(`DELETE FROM oauth_states WHERE state=?`, state)
	return &RedditAccountView{ID: "x", Mode: "user_app", Username: tok.Username, Status: "active",
		ConnectedAt: ts(s.now())}, nil
}

type xTokenResp struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Username     string `json:"username"`
}

func (s *Service) xToken(ctx context.Context, form url.Values) (*xTokenResp, error) {
	if ctx == nil { ctx = context.Background() }
	req, _ := http.NewRequestWithContext(ctx, "POST", s.X.OAuthBase+"/2/oauth2/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.X.HTTP.Do(req)
	if err != nil { return nil, err }
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("X token %d: %s", resp.StatusCode, clipRunes(string(body), 200))
	}
	var out xTokenResp
	if err := json.Unmarshal(body, &out); err != nil { return nil, err }
	if out.AccessToken == "" { return nil, fmt.Errorf("X token 响应缺少 access_token") }
	return &out, nil
}

func (s *Service) saveXAccount(ctx context.Context, tok *xTokenResp) error {
	enc := func(v string) string { if s.Secrets == nil || v == "" { return "" }; o, _ := s.Secrets.Encrypt(v); return o }
	name := tok.Username
	if name == "" {
		if me, err := s.xMe(ctx, tok.AccessToken); err == nil { name, _ = me["username"].(string) }
	}
	exp := s.now().Add(time.Duration(tok.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)
	_, err := s.DB.Exec(`INSERT INTO social_accounts
		(id,platform,handle,username,mode,status,client_id,refresh_token_enc,access_token_enc,token_expires_at,connected_at,created_at)
		VALUES('sacc_x','x',?,?,'user_app','active',?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET username=excluded.username, refresh_token_enc=excluded.refresh_token_enc,
		 access_token_enc=excluded.access_token_enc, token_expires_at=excluded.token_expires_at, status='active'`,
		name, name, s.X.ClientID, enc(tok.RefreshToken), enc(tok.AccessToken), exp, ts(s.now()), ts(s.now()))
	return err
}

func (s *Service) xMe(ctx context.Context, token string) (map[string]any, error) {
	req, _ := http.NewRequestWithContext(ctx, "GET", s.X.APIBase+"/2/users/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := s.X.HTTP.Do(req)
	if err != nil { return nil, err }
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct{ Data map[string]any `json:"data"` }
	if err := json.Unmarshal(body, &out); err != nil { return nil, err }
	return out.Data, nil
}

// xTweet 真发推，返回帖子 URL。
func (s *Service) xTweet(ctx context.Context, token, text string) (string, error) {
	payload, _ := json.Marshal(map[string]any{"text": text})
	req, _ := http.NewRequestWithContext(ctx, "POST", s.X.APIBase+"/2/tweets", strings.NewReader(string(payload)))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.X.HTTP.Do(req)
	if err != nil { return "", err }
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == 429 { return "", Err("RATE_LIMITED", "X 限频（429）") }
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("X tweet %d: %s", resp.StatusCode, clipRunes(string(body), 200))
	}
	var out struct{ Data struct{ ID string `json:"id"` } `json:"data"` }
	if err := json.Unmarshal(body, &out); err != nil || out.Data.ID == "" {
		return "", errors.New("X 未返回 tweet id")
	}
	return "https://x.com/i/web/status/" + out.Data.ID, nil
}

// loadXAccount 读取 X 账号凭证。
func (s *Service) loadXAccount() (RedditAccount, error) {
	var a RedditAccount
	var atEnc, rtEnc string
	if err := s.DB.QueryRow(`SELECT id,username,access_token_enc,refresh_token_enc FROM social_accounts WHERE platform='x' ORDER BY connected_at DESC LIMIT 1`).
		Scan(&a.ID, &a.Username, &atEnc, &rtEnc); err != nil {
		return a, Err("NOT_FOUND", "没有已连接的 X 账号")
	}
	if s.Secrets != nil {
		a.AccessToken, _ = s.Secrets.Decrypt(atEnc)
		a.RefreshToken, _ = s.Secrets.Decrypt(rtEnc)
	}
	return a, nil
}

// publishX 真直发；失败降级 assisted。
func (s *Service) publishX(ctx context.Context, p ScheduledPost, c *ContentVariant, now time.Time) (*ScheduledPost, error) {
	acc, err := s.loadXAccount()
	if err != nil || acc.AccessToken == "" {
		return s.queueAssistedPublish(p, c, "x", now)
	}
	text := c.Body
	if len([]rune(text)) > 280 { text = string([]rune(text)[:277]) + "…" }
	live, err := s.xTweet(ctx, acc.AccessToken, text)
	if err != nil {
		return s.fallbackAssisted(p, c, "", "X 直发失败："+err.Error(), now)
	}
	if _, err := s.DB.Exec(`UPDATE scheduled_posts SET status='published', attempts=attempts+1, live_url=?, last_error='' WHERE id=?`, live, p.ID); err != nil {
		return nil, internalErr("回填 X 发布", err)
	}
	if err := s.recordPostAttempt(p.ID, "published", "direct x tweet ok", live, now); err != nil { return nil, err }
	return s.getPost(p.ID)
}
