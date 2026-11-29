package growthos

import (
	"database/sql"
	"errors"
	"strings"
)

/* ---------- DTO ---------- */

// ContactInput CRM 联系人写入入参。
type ContactInput struct {
	Email          string `json:"email"`
	Name           string `json:"name"`
	Campus         string `json:"campus"`
	Major          string `json:"major"`
	GradYear       int    `json:"grad_year"`
	Org            string `json:"org"`
	Role           string `json:"role"`
	ConsentVersion string `json:"consent_version"`
	ConsentScope   string `json:"consent_scope"`
	Source         string `json:"source"`
	CampaignID     string `json:"campaign_id"`
	UTMSource      string `json:"utm_source"`
	UTMMedium      string `json:"utm_medium"`
	UTMCampaign    string `json:"utm_campaign"`
	UTMContent     string `json:"utm_content"`
	Segment        string `json:"segment"`
}

// Contact CRM 联系人。
// 说明：表里的 segment 同时作为对外 UTM 标签暴露为 UTMSegmentTag（契约字段名如此）。
type Contact struct {
	ID             string `json:"id"`
	Email          string `json:"email"`
	Name           string `json:"name"`
	Campus         string `json:"campus"`
	Major          string `json:"major"`
	GradYear       int    `json:"grad_year"`
	Org            string `json:"org"`
	Role           string `json:"role"`
	ConsentVersion string `json:"consent_version"`
	Source         string `json:"source"`
	CampaignID     string `json:"campaign_id"`
	UTMSource      string `json:"utm_source"`
	UTMMedium      string `json:"utm_medium"`
	UTMCampaign    string `json:"utm_campaign"`
	UTMSegmentTag  string `json:"utm_segment_tag"`
	Suppression    bool   `json:"suppression"`
	UnsubscribedAt string `json:"unsubscribed_at"`
	CreatedAt      string `json:"created_at"`
}

// rowScanner 兼容 *sql.Row / *sql.Rows。
type rowScanner interface {
	Scan(dest ...any) error
}

const contactColumns = `id, email, name, campus, major, grad_year, org, role, consent_version,
	source, campaign_id, utm_source, utm_medium, utm_campaign, segment, suppression, unsubscribed_at, created_at`

func scanContact(sc rowScanner) (Contact, error) {
	var c Contact
	var suppression int
	err := sc.Scan(&c.ID, &c.Email, &c.Name, &c.Campus, &c.Major, &c.GradYear,
		&c.Org, &c.Role, &c.ConsentVersion, &c.Source, &c.CampaignID,
		&c.UTMSource, &c.UTMMedium, &c.UTMCampaign, &c.UTMSegmentTag,
		&suppression, &c.UnsubscribedAt, &c.CreatedAt)
	if err != nil {
		return Contact{}, err
	}
	c.Suppression = suppression != 0
	return c, nil
}

/* ---------- 写 ---------- */

// CreateContact 创建联系人；email 规范化（小写去空白）并校验合法性。
// 重复 email 走 upsert 更新（幂等，ID 不变，永不自动清除 suppression）。
func (s *Service) CreateContact(in ContactInput) (*Contact, error) {
	email := normalizeEmail(in.Email)
	if !validEmail(email) {
		return nil, Err("BAD_REQUEST", "邮箱格式不合法")
	}
	now := s.now()
	nowStr := ts(now)

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, internalErr("创建联系人", err)
	}
	defer func() { _ = tx.Rollback() }()

	var id string
	err = tx.QueryRow(`SELECT id FROM contacts WHERE email=?`, email).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		id = newID("ct")
		_, err = tx.Exec(`INSERT INTO contacts(
			id, email, name, campus, major, grad_year, org, role, consent_version, consent_scope,
			source, campaign_id, utm_source, utm_medium, utm_campaign, utm_content, segment,
			suppression, unsubscribed_at, created_at, updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,'',?,?)`,
			id, email, strings.TrimSpace(in.Name), strings.TrimSpace(in.Campus), strings.TrimSpace(in.Major),
			in.GradYear, strings.TrimSpace(in.Org), strings.TrimSpace(in.Role),
			strings.TrimSpace(in.ConsentVersion), strings.TrimSpace(in.ConsentScope),
			strings.TrimSpace(in.Source), strings.TrimSpace(in.CampaignID),
			strings.TrimSpace(in.UTMSource), strings.TrimSpace(in.UTMMedium), strings.TrimSpace(in.UTMCampaign),
			strings.TrimSpace(in.UTMContent), strings.TrimSpace(in.Segment),
			nowStr, nowStr)
		if err != nil {
			return nil, internalErr("创建联系人", err)
		}
		// 合法来源才入 CRM：首次入库留一条归因审计。
		if err := trackAttributionTx(tx, id, "contact", strings.TrimSpace(in.Source),
			strings.TrimSpace(in.CampaignID), strings.TrimSpace(in.UTMSource), strings.TrimSpace(in.UTMMedium),
			strings.TrimSpace(in.UTMContent), "", "contact_created", now); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, internalErr("创建联系人", err)
	default:
		// upsert：只覆盖非空字段，避免空入参抹掉已有资料；suppression 永远不清除。
		sets := []string{"updated_at=?"}
		args := []any{nowStr}
		add := func(col, val string) {
			if v := strings.TrimSpace(val); v != "" {
				sets = append(sets, col+"=?")
				args = append(args, v)
			}
		}
		add("name", in.Name)
		add("campus", in.Campus)
		add("major", in.Major)
		if in.GradYear > 0 {
			sets = append(sets, "grad_year=?")
			args = append(args, in.GradYear)
		}
		add("org", in.Org)
		add("role", in.Role)
		add("consent_version", in.ConsentVersion)
		add("consent_scope", in.ConsentScope)
		add("source", in.Source)
		add("campaign_id", in.CampaignID)
		add("utm_source", in.UTMSource)
		add("utm_medium", in.UTMMedium)
		add("utm_campaign", in.UTMCampaign)
		add("utm_content", in.UTMContent)
		add("segment", in.Segment)
		args = append(args, id)
		if _, err := tx.Exec(`UPDATE contacts SET `+strings.Join(sets, ", ")+` WHERE id=?`, args...); err != nil {
			return nil, internalErr("更新联系人", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, internalErr("创建联系人", err)
	}
	return s.getContact(id)
}

func (s *Service) getContact(id string) (*Contact, error) {
	c, err := scanContact(s.DB.QueryRow(`SELECT `+contactColumns+` FROM contacts WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, Err("NOT_FOUND", "联系人不存在")
	}
	if err != nil {
		return nil, internalErr("读取联系人", err)
	}
	return &c, nil
}

/* ---------- 读 ---------- */

// ListContacts 联系人列表；segment 非空时按分群过滤，limit 上限 200。
func (s *Service) ListContacts(segment string, limit int) ([]Contact, error) {
	limit = normalizeLimit(limit, 50)
	segment = strings.TrimSpace(segment)
	q := `SELECT ` + contactColumns + ` FROM contacts`
	args := []any{}
	if segment != "" {
		q += ` WHERE segment=?`
		args = append(args, segment)
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, internalErr("查询联系人", err)
	}
	defer rows.Close()
	out := []Contact{}
	for rows.Next() {
		c, err := scanContact(rows)
		if err != nil {
			return nil, internalErr("查询联系人", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, internalErr("查询联系人", err)
	}
	return out, nil
}

// CountContacts 统计联系人数量；segment 非空时按分群过滤（含已退订，口径与 ListContacts 一致）。
func (s *Service) CountContacts(segment string) (int, error) {
	segment = strings.TrimSpace(segment)
	q := `SELECT COUNT(*) FROM contacts`
	args := []any{}
	if segment != "" {
		q += ` WHERE segment=?`
		args = append(args, segment)
	}
	var n int
	if err := s.DB.QueryRow(q, args...).Scan(&n); err != nil {
		return 0, internalErr("统计联系人", err)
	}
	return n, nil
}

/* ---------- 退订 ---------- */

// Unsubscribe 退订：suppression=1 + unsubscribed_at（幂等，不覆盖首次退订时间）。
// reason 目前仅作为调用方审计语义入参：schema 无对应列，不落库。
func (s *Service) Unsubscribe(email, reason string) error {
	_ = reason
	email = normalizeEmail(email)
	if !validEmail(email) {
		return Err("BAD_REQUEST", "邮箱格式不合法")
	}
	now := s.now()
	nowStr := ts(now)

	tx, err := s.DB.Begin()
	if err != nil {
		return internalErr("退订", err)
	}
	defer func() { _ = tx.Rollback() }()

	var id, unsubAt string
	var suppression int
	err = tx.QueryRow(`SELECT id, suppression, unsubscribed_at FROM contacts WHERE email=?`, email).
		Scan(&id, &suppression, &unsubAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Err("NOT_FOUND", "联系人不存在")
	}
	if err != nil {
		return internalErr("退订", err)
	}
	if suppression != 0 && unsubAt != "" {
		return nil // 已退订，幂等返回，不重复写归因事件。
	}
	if _, err := tx.Exec(`UPDATE contacts SET suppression=1, unsubscribed_at=CASE WHEN unsubscribed_at='' THEN ? ELSE unsubscribed_at END, updated_at=? WHERE id=?`,
		nowStr, nowStr, id); err != nil {
		return internalErr("退订", err)
	}
	if err := trackAttributionTx(tx, id, "contact", "email", "", "", "", "", "", "email_unsub", now); err != nil {
		return internalErr("退订归因", err)
	}
	if err := tx.Commit(); err != nil {
		return internalErr("退订", err)
	}
	return nil
}
