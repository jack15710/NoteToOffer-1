// email.go — Growth OS 邮件真发送（Resend 或注入的 Mailer）。
// 无供应商时返回 PROVIDER_NOT_CONFIGURED，绝不假装已发送。
package growthos

import (
	"strings"
	"time"

	"pivotpath/server/internal/notify"
)

// SendEmail 发送一封事务/营销邮件（过抑制名单与频率闸门）。
func (s *Service) SendEmail(to, subject, body string) (map[string]any, error) {
	to = strings.ToLower(strings.TrimSpace(to))
	if to == "" || !strings.Contains(to, "@") || strings.TrimSpace(subject) == "" || strings.TrimSpace(body) == "" {
		return nil, Err("BAD_REQUEST", "to/subject/body 必填")
	}
	if ok, why := s.canSendOutreach(to); !ok {
		return nil, Err("EMAIL_BLOCKED", "发送被拦截："+why)
	}
	sender := s.Mailer
	if sender == nil { sender = notify.FromEnv() }
	if sender == nil {
		return nil, Err("PROVIDER_NOT_CONFIGURED", "未配置邮件供应商（RESEND_API_KEY + NOTIFY_FROM）")
	}
	body = body + "\n\n---\nUnsubscribe: reply \"unsubscribe\" and we will never email again."
	id := newID("mail")
	now := ts(time.Now().UTC())
	if err := sender(to, subject, body); err != nil {
		_, _ = s.DB.Exec(`INSERT INTO growth_email_sends (id,to_email,subject,status,error,created_at) VALUES(?,?,?,'failed',?,?)`,
			id, to, subject, err.Error(), now)
		return map[string]any{"status": "failed", "error": err.Error()}, nil
	}
	_, _ = s.DB.Exec(`INSERT INTO growth_email_sends (id,to_email,subject,status,created_at) VALUES(?,?,?,'sent',?)`,
		id, to, subject, now)
	return map[string]any{"id": id, "to": to, "status": "sent", "subject": subject}, nil
}

// ListEmailSends 发送记录。
func (s *Service) ListEmailSends(limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 200 { limit = 100 }
	rows, err := s.DB.Query(`SELECT id,to_email,subject,status,error,created_at FROM growth_email_sends ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil { return nil, err }
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var id, to, subj, st, e, at string
		if err := rows.Scan(&id, &to, &subj, &st, &e, &at); err != nil { return nil, err }
		out = append(out, map[string]any{"id": id, "to": to, "subject": subj, "status": st, "error": e, "created_at": at})
	}
	return out, nil
}
