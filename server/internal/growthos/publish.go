package growthos

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

/* ---------- DTO ---------- */

// ScheduledPost 排期/发布记录。
type ScheduledPost struct {
	ID          string `json:"id"`
	ContentID   string `json:"content_id"`
	Platform    string `json:"platform"`
	AccountID   string `json:"account_id"`
	ScheduledAt string `json:"scheduled_at"`
	Status      string `json:"status"`
	LiveURL     string `json:"live_url"`
	LastError   string `json:"last_error"`
	Attempts    int    `json:"attempts"`
	Subreddit   string `json:"subreddit"`
}

const postColumns = `id, content_id, platform, account_id, scheduled_at, status, attempts, live_url, last_error, subreddit`

func scanPost(sc rowScanner) (ScheduledPost, error) {
	var p ScheduledPost
	err := sc.Scan(&p.ID, &p.ContentID, &p.Platform, &p.AccountID, &p.ScheduledAt,
		&p.Status, &p.Attempts, &p.LiveURL, &p.LastError, &p.Subreddit)
	if err != nil {
		return ScheduledPost{}, err
	}
	return p, nil
}

/* ---------- 排期 ---------- */

// Schedule 排期发布。draft/pending 也可排期（排期只是计划），
// 但 PublishPost 会强制要求内容 approved——人工必审红线在发布口。rejected 不可排期。
func (s *Service) Schedule(contentID, platform, scheduledAt string) (*ScheduledPost, error) {
	contentID = strings.TrimSpace(contentID)
	if contentID == "" {
		return nil, Err("BAD_REQUEST", "content_id 必填")
	}
	c, err := s.getContent(contentID)
	if err != nil {
		return nil, err
	}
	if c.Status == "rejected" {
		return nil, Err("BAD_REQUEST", "内容已驳回，不能排期")
	}
	p := strings.ToLower(strings.TrimSpace(platform))
	if p == "" {
		p = c.Platform
	}
	p, err = normalizePlatform(p)
	if err != nil {
		return nil, err
	}
	at := strings.TrimSpace(scheduledAt)
	if at == "" {
		at = ts(s.now().Add(time.Hour))
	} else {
		t, perr := parseTimeString(at)
		if perr != nil {
			return nil, Err("BAD_REQUEST", "scheduled_at 不合法："+perr.Error())
		}
		at = ts(t)
	}
	accountID, err := s.ensureAccount(p)
	if err != nil {
		return nil, err
	}
	id := newID("sp")
	now := s.now()
	nowStr := ts(now)
	if _, err := s.DB.Exec(`INSERT INTO scheduled_posts(
		id, content_id, platform, account_id, scheduled_at, status, attempts, live_url, last_error, created_at, updated_at)
		VALUES(?,?,?,?,?, 'scheduled', 0, '', '', ?, ?)`,
		id, contentID, p, accountID, at, nowStr, nowStr); err != nil {
		return nil, internalErr("排期", err)
	}
	if err := s.recordPostAttempt(id, "scheduled", "scheduled_at="+at, "", now); err != nil {
		return nil, err
	}
	return s.getPost(id)
}

// DuePosts 到期待发布列表（status=scheduled 且 scheduled_at<=now）。
func (s *Service) DuePosts(now time.Time, limit int) ([]ScheduledPost, error) {
	if now.IsZero() {
		now = s.now()
	}
	limit = normalizeLimit(limit, 50)
	rows, err := s.DB.Query(`SELECT `+postColumns+` FROM scheduled_posts
		WHERE status='scheduled' AND scheduled_at<>'' AND scheduled_at<=?
		ORDER BY scheduled_at ASC, id ASC LIMIT ?`, ts(now), limit)
	if err != nil {
		return nil, internalErr("查询到期排期", err)
	}
	defer rows.Close()
	out := []ScheduledPost{}
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, internalErr("查询到期排期", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, internalErr("查询到期排期", err)
	}
	return out, nil
}

/* ---------- 发布 ---------- */

// PublishPost 发布单条排期。
//
// 平台策略（硬约束）：
//   - x / email：direct，写 post_attempts，status=published；
//     x 用 https://x.com/i/status/<id>，email 落 mailto 投递记录。
//   - reddit / tiktok / linkedin / instagram：assisted，绝不自动登录/模拟点击；
//     只生成 ops_task（kind=assisted_publish），post 状态=assisted_pending。
func (s *Service) PublishPost(ctx context.Context, postID string) (*ScheduledPost, error) {
	// LLM 不参与发布；ctx 保留给后续平台适配器/LLM 辅助生成。
	_ = ctx
	postID = strings.TrimSpace(postID)
	if postID == "" {
		return nil, Err("BAD_REQUEST", "post_id 必填")
	}
	p, err := s.getPost(postID)
	if err != nil {
		return nil, err
	}
	switch p.Status {
	case "published", "assisted_pending":
		return p, nil // 幂等
	case "scheduled", "failed", "":
		// 继续
	default:
		return nil, Err("BAD_REQUEST", "当前状态不可发布："+p.Status)
	}

	c, err := s.getContent(p.ContentID)
	if err != nil {
		return nil, err
	}
	if p.Platform == "" {
		p.Platform = c.Platform
	}
	platform, perr := normalizePlatform(p.Platform)
	if perr != nil {
		return nil, perr
	}
	now := s.now()
	nowStr := ts(now)

	if c.Status != "approved" {
		detail := "内容未审批通过（status=" + c.Status + "），拒绝发布"
		_ = s.recordPostAttempt(p.ID, "blocked", detail, "", now)
		_, _ = s.DB.Exec(`UPDATE scheduled_posts SET last_error=?, updated_at=? WHERE id=?`, detail, nowStr, p.ID)
		return nil, Err("COMPLIANCE_BLOCKED", detail)
	}

	if !isDirectPlatform(platform) {
		return s.queueAssistedPublish(*p, c, platform, now)
	}
	return s.publishDirect(*p, c, platform, now)
}

// queueAssistedPublish assisted 平台：只建人工任务 + 可复制素材，不做任何自动操作。
func (s *Service) queueAssistedPublish(p ScheduledPost, c *ContentVariant, platform string, now time.Time) (*ScheduledPost, error) {
	checklist := []string{
		"登录 " + platform + " 账号（人工操作，禁止自动登录/模拟点击）",
		"复制标题与正文，UTM 参数按素材原样保留",
		"按平台规则检查标签、置顶评论与 subreddit/mod 规则",
		"发布后回填 live URL",
		"回到任务中心完成任务（不回填 URL 需显式标记未验证）",
	}
	utm := c.UTM
	if utm == nil {
		utm = map[string]string{}
	}
	title := "发布 " + strings.ToUpper(platform) + "：" + clipRunes(c.Title, 60)
	why := "campaign " + orDefault(c.CampaignID, "（未绑定）") + " 的 assisted publish：平台限制只能人工发布"
	due := p.ScheduledAt
	if _, err := parseTimeString(due); err != nil {
		due = ts(now.Add(24 * time.Hour))
	}
	task, terr := s.CreateTask(TaskInput{
		Kind:       "assisted_publish",
		Title:      title,
		Why:        why,
		CampaignID: c.CampaignID,
		Platform:   platform,
		DueAt:      due,
		Priority:   "high",
		Payload: map[string]any{
			"post_id":     p.ID,
			"content_id":  c.ID,
			"campaign_id": c.CampaignID,
			"platform":    platform,
			"account_id":  p.AccountID,
			"title":       c.Title,
			"body":        c.Body,
			"utm":         utm,
			"steps":       checklist,
			"notice":      "assisted publish：禁止自动登录/模拟点击，仅提供可复制素材",
		},
		Checklist: checklist,
	})
	if terr != nil {
		detail := "创建人工发布任务失败：" + terr.Error()
		_ = s.recordPostAttempt(p.ID, "failed", detail, "", now)
		_, _ = s.DB.Exec(`UPDATE scheduled_posts SET status='failed', last_error=?, updated_at=? WHERE id=?`, detail, ts(now), p.ID)
		return nil, terr
	}
	nowStr := ts(now)
	if _, err := s.DB.Exec(`UPDATE scheduled_posts SET status='assisted_pending', attempts=attempts+1, last_error='', updated_at=? WHERE id=?`,
		nowStr, p.ID); err != nil {
		return nil, internalErr("assisted 发布", err)
	}
	if err := s.recordPostAttempt(p.ID, "assisted_queued", "human task "+task.ID+"（未自动发布）", "", now); err != nil {
		return nil, err
	}
	return s.getPost(p.ID)
}

// publishDirect x / email 直发（当前无外部平台凭证：x 生成 live URL，email 落 mailto 记录）。
func (s *Service) publishDirect(p ScheduledPost, c *ContentVariant, platform string, now time.Time) (*ScheduledPost, error) {
	var liveURL, detail string
	switch platform {
	case "x":
		return s.publishX(context.Background(), p, c, now)
	case "reddit":
		return s.publishReddit(context.Background(), p, c, now)
	case "email":
		// 未接入邮件供应商前不假装已发送 → assisted（返回 mailto 素材）
		return s.queueAssistedPublish(p, c, "email", now)
	default:
		return nil, Err("BAD_REQUEST", "平台不支持直发："+platform)
	}
	nowStr := ts(now)
	if _, err := s.DB.Exec(`UPDATE scheduled_posts SET status='published', attempts=attempts+1, live_url=?, last_error='', updated_at=? WHERE id=?`,
		liveURL, nowStr, p.ID); err != nil {
		return nil, internalErr("发布", err)
	}
	if err := s.recordPostAttempt(p.ID, "published", detail, liveURL, now); err != nil {
		return nil, err
	}
	if platform == "email" {
		utm := c.UTM
		if err := s.TrackAttribution(p.ID, "post", "email", c.CampaignID,
			utm["utm_source"], utm["utm_medium"], utm["utm_content"], "", "email_sent"); err != nil {
			return nil, err
		}
	}
	return s.getPost(p.ID)
}

/* ---------- 辅助 ---------- */

func (s *Service) getPost(id string) (*ScheduledPost, error) {
	p, err := scanPost(s.DB.QueryRow(`SELECT `+postColumns+` FROM scheduled_posts WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, Err("NOT_FOUND", "排期不存在")
	}
	if err != nil {
		return nil, internalErr("读取排期", err)
	}
	return &p, nil
}

func (s *Service) recordPostAttempt(postID, result, detail, liveURL string, at time.Time) error {
	if _, err := s.DB.Exec(`INSERT INTO post_attempts(id, post_id, attempted_at, result, detail, live_url)
		VALUES(?,?,?,?,?,?)`, newID("pa"), postID, ts(at), result, detail, liveURL); err != nil {
		return internalErr("写发布审计", err)
	}
	return nil
}

func (s *Service) ensureAccount(platform string) (string, error) {
	var id string
	err := s.DB.QueryRow(`SELECT id FROM social_accounts WHERE platform=? AND status='active' ORDER BY created_at ASC LIMIT 1`, platform).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", internalErr("读取社媒账号", err)
	}
	mode := "assisted"
	if isDirectPlatform(platform) {
		mode = "direct"
	}
	id = newID("sa")
	handle := "pivotpath"
	if platform == "email" {
		handle = "hello@notetooffer.example"
	}
	now := ts(s.now())
	if _, err := s.DB.Exec(`INSERT INTO social_accounts(id, platform, handle, mode, status, created_at)
		VALUES(?,?,?,?, 'active', ?)`, id, platform, handle, mode, now); err != nil {
		return "", internalErr("创建社媒账号", err)
	}
	return id, nil
}

// ListPosts 发布记录列表（status 可选）。
func (s *Service) ListPosts(status string, limit int) ([]ScheduledPost, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	q := `SELECT ` + postColumns + ` FROM scheduled_posts`
	args := []any{}
	if st := strings.TrimSpace(status); st != "" {
		q += ` WHERE status=?`
		args = append(args, st)
	}
	q += ` ORDER BY scheduled_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, internalErr("读取发布记录", err)
	}
	defer rows.Close()
	out := []ScheduledPost{}
	for rows.Next() {
		p, err := scanPost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}
