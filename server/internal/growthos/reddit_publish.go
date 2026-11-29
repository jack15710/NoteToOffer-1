package growthos

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// publishReddit Reddit 直发（真实 API）；任何风险/失败都降级 assisted，不假装成功。
func (s *Service) publishReddit(ctx context.Context, p ScheduledPost, c *ContentVariant, now time.Time) (*ScheduledPost, error) {
	acc, err := s.loadRedditAccount(p.AccountID)
	if err != nil {
		// 没有可用凭证 → assisted（今天就能用）
		return s.queueAssistedPublish(p, c, "reddit", now)
	}
	sr := strings.TrimSpace(p.Subreddit)
	if sr == "" {
		sr = acc.Subreddit
	}
	if sr == "" {
		sr = "college"
	}
	// 限频：每账号 24h ≤2；同 subreddit 7d ≤2
	var n24, n7 int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM scheduled_posts WHERE account_id=? AND status='published'
		AND scheduled_at>=?`, acc.ID, ts(now.Add(-24*time.Hour))).Scan(&n24)
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM scheduled_posts WHERE subreddit=? AND status='published'
		AND scheduled_at>=?`, sr, ts(now.Add(-7*24*time.Hour))).Scan(&n7)
	if n24 >= 2 || n7 >= 2 {
		detail := "命中频率保护（账号 24h ≤2 / subreddit 7d ≤2），转 assisted"
		return s.fallbackAssisted(p, c, sr, detail, now)
	}
	// 新号/低 karma：不硬发
	ageDays := int64(0)
	if acc.CreatedUTC > 0 {
		ageDays = int64(now.Sub(time.Unix(acc.CreatedUTC, 0)).Hours() / 24)
	}
	if acc.Karma < 20 || (ageDays > 0 && ageDays < 14) {
		detail := "账号太新或 karma 不足（karma<20 或 age<14d），先养号再直发"
		return s.fallbackAssisted(p, c, sr, detail, now)
	}
	token, err := s.Reddit.token(ctx, acc)
	if err != nil {
		return s.fallbackAssisted(p, c, sr, "取 token 失败："+err.Error(), now)
	}
	liveURL, meta, err := s.Reddit.Submit(ctx, token, sr, c.Title, c.Body)
	if err != nil {
		return s.fallbackAssisted(p, c, sr, "直发失败："+err.Error(), now)
	}
	// 回填 + 验证
	code := 0
	if s.Reddit != nil {
		if c2, cancel := context.WithTimeout(ctx, 8*time.Second); true {
			code, _ = s.Reddit.VerifyLive(c2, liveURL)
			cancel()
		}
	}
	nowStr := ts(now)
	if _, err := s.DB.Exec(`UPDATE scheduled_posts SET status='published', attempts=attempts+1, live_url=?,
		last_error='', subreddit=?, live_checked_at=?, removed_reason='' WHERE id=?`,
		liveURL, sr, nowStr, p.ID); err != nil {
		return nil, internalErr("回填发布结果", err)
	}
	detail := "direct reddit submit ok"
	if code >= 400 || code == 0 {
		detail += "（live check " + itoa(code) + "，需人工确认；mod 可能稍后删除）"
	}
	if err := s.recordPostAttempt(p.ID, "published", detail, liveURL, now); err != nil {
		return nil, err
	}
	_ = meta
	return s.getPost(p.ID)
}

// fallbackAssisted 直发不可用 → 转 assisted + 生成养号/人工待办，返回 assisted_pending。
func (s *Service) fallbackAssisted(p ScheduledPost, c *ContentVariant, sr, reason string, now time.Time) (*ScheduledPost, error) {
	post, err := s.queueAssistedPublish(p, c, "reddit", now)
	if err != nil {
		return nil, err
	}
	nowStr := ts(now)
	_, _ = s.DB.Exec(`UPDATE scheduled_posts SET last_error=?, subreddit=? WHERE id=?`, reason, sr, p.ID)
	_, _ = s.DB.Exec(`INSERT INTO ops_tasks (id,kind,title,why,platform,checklist_json,status,priority,due_at,created_at,updated_at)
		VALUES(?,?,?,?,'reddit','[]','open','high',?,?,?)`,
		newID("task"), "reddit_warming", "Reddit 养号 / 转人工发布",
		reason+"\n请按 assisted 素材人工发布，并回填 live URL。", ts(now.Add(24*time.Hour)), nowStr, nowStr)
	return post, nil
}

func (s *Service) loadRedditAccount(preferred string) (RedditAccount, error) {
	cols := `id,username,client_id,client_secret_enc,refresh_token_enc,access_token_enc,default_subreddit,karma,account_created_utc`
	scan := func(row *sql.Row) (RedditAccount, error) {
		var a RedditAccount
		var csEnc, rtEnc, atEnc string
		if err := row.Scan(&a.ID, &a.Username, &a.ClientID, &csEnc, &rtEnc, &atEnc, &a.Subreddit, &a.Karma, &a.CreatedUTC); err != nil {
			return a, err
		}
		if s.Secrets != nil {
			a.ClientSecret, _ = s.Secrets.Decrypt(csEnc)
			a.RefreshToken, _ = s.Secrets.Decrypt(rtEnc)
			a.AccessToken, _ = s.Secrets.Decrypt(atEnc)
		}
		return a, nil
	}
	if preferred != "" {
		if a, err := scan(s.DB.QueryRow(`SELECT `+cols+` FROM social_accounts WHERE id=? AND platform='reddit'`, preferred)); err == nil {
			return a, nil
		}
	}
	a, err := scan(s.DB.QueryRow(`SELECT `+cols+` FROM social_accounts WHERE platform='reddit'
		AND status='active' AND refresh_token_enc<>'' ORDER BY connected_at DESC LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return a, Err("NOT_FOUND", "没有已连接的 Reddit 账号")
	}
	return a, err
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
