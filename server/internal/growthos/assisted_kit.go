package growthos

import (
	"context"
	"net/url"
	"strings"
	"time"
)

func qesc(s string) string { return url.QueryEscape(s) }

// AssistedKit 人工发布素材：点链接 → 登录 → 粘贴 → 回填 live URL。
type AssistedKit struct {
	PostID      string   `json:"post_id"`
	Platform    string   `json:"platform"`
	Mode        string   `json:"mode"`   // assisted
	DirectURL   string   `json:"direct_url"`
	CopyBlocks  []string `json:"copy_blocks"`
	Title       string   `json:"title"`
	Body        string   `json:"body"`
	Checklist   []string `json:"checklist"`
	UTMLink     string   `json:"utm_link"`
}

// AssistedKitFor 生成某条排期的 assisted 素材（Reddit 使用真实 submit 页）。
func (s *Service) AssistedKitFor(postID string) (*AssistedKit, error) {
	p, err := s.getPost(postID)
	if err != nil {
		return nil, err
	}
	c, err := s.getContent(p.ContentID)
	if err != nil {
		return nil, err
	}
	platform := p.Platform
	if platform == "" {
		platform = c.Platform
	}
	sr := strings.TrimSpace(p.Subreddit)
	if sr == "" {
		if acc, err := s.loadRedditAccount(p.AccountID); err == nil {
			sr = acc.Subreddit
		}
	}
	utmLink := ""
	if c.UTM != nil {
		if base := c.UTM["utm_link"]; base != "" {
			utmLink = base
		}
	}
	kit := &AssistedKit{PostID: p.ID, Platform: platform, Mode: "assisted",
		Title: c.Title, Body: c.Body, UTMLink: utmLink,
		Checklist: []string{
			"在浏览器登录你的平台账号（系统不做自动登录）",
			"复制标题与正文，UTM 链接按素材原样保留",
			"发布后把帖子 URL 回填到「回填 live URL」",
			"mod 删除/审核中请记录原因（removal）",
		}}
	switch platform {
	case "reddit":
		kit.DirectURL = s.AssistedRedditLink(sr, c.Title, c.Body)
	case "x":
		kit.DirectURL = "https://x.com/intent/tweet?text=" + qesc(c.Title+"\n\n"+c.Body)
	case "linkedin":
		kit.DirectURL = "https://www.linkedin.com/feed/?shareActive=true&text=" + qesc(c.Title+"\n\n"+c.Body)
	case "facebook":
		kit.DirectURL = "https://www.facebook.com/sharer/sharer.php?u=" + qesc(utmLink)
	case "instagram":
		kit.DirectURL = "https://www.instagram.com/"
	case "tiktok":
		kit.DirectURL = "https://www.tiktok.com/tiktokstudio/upload?from=upload"
	case "email":
		kit.DirectURL = "mailto:?subject=" + qesc(c.Title) + "&body=" + qesc(c.Body)
	default:
		kit.DirectURL = ""
	}
	kit.CopyBlocks = []string{c.Title, c.Body}
	if utmLink != "" {
		kit.CopyBlocks = append(kit.CopyBlocks, utmLink)
	}
	// 记录为 assisted_pending（如果还没发布）
	now := s.now()
	if p.Status != "published" {
		_, _ = s.DB.Exec(`UPDATE scheduled_posts SET status='assisted_pending', subreddit=?, updated_at=? WHERE id=?`,
			sr, ts(now), p.ID)
	}
	return kit, nil
}

// RecordLiveURL 人工发布后回填 live URL，并做一次可访问性检查。
func (s *Service) RecordLiveURL(ctx context.Context, postID, liveURL string) (*ScheduledPost, error) {
	liveURL = strings.TrimSpace(liveURL)
	if liveURL == "" || !strings.HasPrefix(liveURL, "http") {
		return nil, Err("BAD_REQUEST", "live_url 必须是以 http 开头的帖子地址")
	}
	p, err := s.getPost(postID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	code := 0
	if s.Reddit != nil && strings.Contains(liveURL, "reddit.com") {
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		code, _ = s.Reddit.VerifyLive(c, liveURL)
		cancel()
	}
	nowStr := ts(now)
	if _, err := s.DB.Exec(`UPDATE scheduled_posts SET status='published', live_url=?, attempts=attempts+1,
		live_checked_at=?, last_error='' WHERE id=?`, liveURL, nowStr, postID); err != nil {
		return nil, internalErr("回填 live URL", err)
	}
	detail := "manual live url recorded"
	if code >= 400 || code == 0 {
		detail += "（live check " + itoa(code) + "，需人工确认）"
	}
	if err := s.recordPostAttempt(postID, "published", detail, liveURL, now); err != nil {
		return nil, err
	}
	return s.getPost(p.ID)
}
