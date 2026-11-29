// outreach.go — 社区/博主 outreach 队列：草稿 → 复制或发送。
//
// 红线：不自动 DM、不自动登录；邮件只在已配置供应商且联系人有明确公开联系方式时发送，
// 否则返回可复制的邮件草稿（copy_ready）+ mailto 链接。
package growthos

import (
	"context"
	"strings"
	"time"

	"pivotpath/server/internal/notify"
)

// Outreach 对账/队列行。
type Outreach struct {
	ID            string   `json:"id"`
	OpportunityID string   `json:"opportunity_id"`
	Channel       string   `json:"channel"`
	Subject       string   `json:"subject"`
	Body          string   `json:"body"`
	Status        string   `json:"status"`
	ProviderID    string   `json:"provider_id"`
	SentAt        string   `json:"sent_at"`
	CreatedAt     string   `json:"created_at"`
	MailtoURL     string   `json:"mailto_url"`
	CopyBlocks    []string `json:"copy_blocks"`
}

// DraftOutreach 生成 outreach 草稿（LLM 可选；失败回落模板）。
func (s *Service) DraftOutreach(ctx context.Context, oppID, channel, goal string) (*Outreach, error) {
	var o Opportunity
	err := s.DB.QueryRow(`SELECT id,platform,community,source_url,rules_url,contact,member_count,relevance,risk,source_kind,note,created_at
		FROM growth_opportunities WHERE id=?`, oppID).
		Scan(&o.ID, &o.Platform, &o.Community, &o.SourceURL, &o.RulesURL, &o.Contact,
			&o.MemberCount, &o.Relevance, &o.Risk, &o.SourceKind, &o.Note, &o.CreatedAt)
	if err != nil {
		return nil, Err("NOT_FOUND", "机会不存在")
	}
	channel = strings.ToLower(strings.TrimSpace(channel))
	if channel == "" {
		channel = "email"
	}
	subject, body := outreachTemplate(o, goal)
	// LLM 可选增强（G1）；失败/无 key 用模板
	if s.LLM != nil {
		var out struct {
			Subject string `json:"subject"`
			Body    string `json:"body"`
		}
		vars := map[string]string{
			"task": "draft_outreach", "channel": channel, "community": o.Community,
			"platform": o.Platform, "goal": goal, "note": o.Note,
			"constraints": "不承诺 offer/薪资；不群发；80-140 词；中文或英文按社群语言",
		}
		if lerr := s.LLM.CompleteJSON(withCtx(ctx), "", "G1", vars, &out); lerr == nil {
			if strings.TrimSpace(out.Subject) != "" {
				subject = out.Subject
			}
			if strings.TrimSpace(out.Body) != "" {
				body = out.Body
			}
		}
	}
	id := newID("out")
	now := ts(time.Now().UTC())
	if _, err := s.DB.Exec(`INSERT INTO growth_outreach
		(id,opportunity_id,channel,subject,body,status,created_at) VALUES(?,?,?,?,?,'draft',?)`,
		id, oppID, channel, subject, body, now); err != nil {
		return nil, internalErr("保存 outreach 草稿", err)
	}
	return s.getOutreach(id)
}

// SendOrCopyOutreach 有邮件供应商且联系人可达则发送；否则返回 copy_ready（mailto + 素材）。
func (s *Service) SendOrCopyOutreach(ctx context.Context, id string) (*Outreach, error) {
	o, err := s.getOutreach(id)
	if err != nil {
		return nil, err
	}
	if o.Status == "sent" {
		return o, nil
	}
	var contact string
	_ = s.DB.QueryRow(`SELECT contact FROM growth_opportunities WHERE id=?`, o.OpportunityID).Scan(&contact)
	contact = strings.TrimSpace(contact)
	sender := notify.FromEnv()
	if o.Channel == "email" && contact != "" && strings.Contains(contact, "@") {
		if ok, why := s.canSendOutreach(contact); !ok {
			_, _ = s.DB.Exec(`UPDATE growth_outreach SET status=? WHERE id=?`, "blocked_"+why, id)
			return s.getOutreach(id)
		}
	}
	if o.Channel == "email" && contact != "" && strings.Contains(contact, "@") && sender != nil {
		// 每封带退订说明（回复 unsubscribe 即入抑制名单）
		o.Body = o.Body + "\n\n---\nUnsubscribe: reply \"unsubscribe\" and we will never email again."
		if err := sender(contact, o.Subject, o.Body); err == nil {
			now := ts(time.Now().UTC())
			_, _ = s.DB.Exec(`UPDATE growth_outreach SET status='sent', sent_at=?, provider_id='resend' WHERE id=?`, now, id)
			return s.getOutreach(id)
		} else {
			_, _ = s.DB.Exec(`UPDATE growth_outreach SET status='send_failed' WHERE id=?`, id)
			return s.getOutreach(id)
		}
	}
	_, _ = s.DB.Exec(`UPDATE growth_outreach SET status='copy_ready' WHERE id=?`, id)
	return s.getOutreach(id)
}

// ListOutreach 队列。
func (s *Service) ListOutreach(status string, limit int) ([]Outreach, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	q := `SELECT id,opportunity_id,channel,subject,body,status,provider_id,sent_at,created_at FROM growth_outreach`
	args := []any{}
	if st := strings.TrimSpace(status); st != "" {
		q += ` WHERE status=?`
		args = append(args, st)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, internalErr("读取 outreach", err)
	}
	defer rows.Close()
	out := []Outreach{}
	for rows.Next() {
		var o Outreach
		if err := rows.Scan(&o.ID, &o.OpportunityID, &o.Channel, &o.Subject, &o.Body, &o.Status,
			&o.ProviderID, &o.SentAt, &o.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, nil
}

func (s *Service) getOutreach(id string) (*Outreach, error) {
	var o Outreach
	var contact string
	err := s.DB.QueryRow(`SELECT o.id,o.opportunity_id,o.channel,o.subject,o.body,o.status,o.provider_id,o.sent_at,o.created_at,
		COALESCE(g.contact,'') FROM growth_outreach o LEFT JOIN growth_opportunities g ON g.id=o.opportunity_id WHERE o.id=?`, id).
		Scan(&o.ID, &o.OpportunityID, &o.Channel, &o.Subject, &o.Body, &o.Status, &o.ProviderID, &o.SentAt, &o.CreatedAt, &contact)
	if err != nil {
		return nil, Err("NOT_FOUND", "outreach 不存在")
	}
	o.CopyBlocks = []string{o.Subject, o.Body}
	if contact != "" {
		o.MailtoURL = "mailto:" + contact + "?subject=" + qesc(o.Subject) + "&body=" + qesc(o.Body)
	}
	return &o, nil
}

func outreachTemplate(o Opportunity, goal string) (string, string) {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		goal = "介绍 NotetoOffer 学生版，问是否愿意收录/转给需要的学生"
	}
	subject := "Quick note for " + o.Community + " students"
	body := "Hi " + o.Community + " team,\n\n" +
		"I'm building NotetoOffer, a student-first tool that turns course projects and activities into " +
		"resume bullets and a term-by-term plan. " + goal + ".\n\n" +
		"Happy to share a free cohort code for your members — no strings attached. " +
		"If this isn't a fit, just reply \"no\" and I won't follow up.\n\nThanks,\nNotetoOffer"
	if o.Platform == "reddit" {
		subject = "r/" + strings.TrimPrefix(o.Community, "r/") + " — resource for students (mod-approved?)"
		body = "Hi mods,\n\nLong-time reader. I built a free student tool (resume bullets from coursework, " +
			"term plan). Before posting I wanted to check your self-promo rules: " + o.RulesURL + ".\n\n" +
			"If allowed, I'll post one value-first writeup, no links in the body, and answer questions in comments. " +
			"If not, no worries — I'll skip it.\n\nThanks!"
	}
	return subject, body
}


