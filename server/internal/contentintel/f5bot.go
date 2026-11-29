// f5bot.go — v9.15.2 F5Bot 关键词邮件入站（真实内容源，不依赖 Reddit OAuth/用户建 App）。
//
// F5Bot 把 Reddit/HN 命中的关键词帖发到邮箱；后台把邮件正文转成 trend_items：
//   - 入站：POST /api/admin/content/f5bot/ingest {mailbox,subject,body}
//   - 抓取：Refresh() 读 f5bot_inbox 未消费行（saved_items=0）
//
// 只用公开帖子链接；不自动评论/不自动发帖/不登录 Reddit。
package contentintel

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var f5botURLRe = regexp.MustCompile(`https?://[^\s<>"']+`)

// ensureF5BotSource 幂等创建 F5Bot 来源（第三/第四条；URL = 关键词列表）。
func (s *Service) ensureF5BotSource() (Source, error) {
	id := "src_f5bot"
	now := s.now().UTC().Format(time.RFC3339)
	kw := strings.Join(F5BotKeywords, ",")
	_, err := s.DB.Exec(`INSERT INTO trend_sources(id,name,type,url,config_json,status,created_at)
		VALUES(?,?,?,?,'{}','active',?) ON CONFLICT(id) DO NOTHING`, id, "F5Bot 关键词邮件", "f5bot", kw, now)
	if err != nil {
		return Source{}, err
	}
	return Source{ID: id, Name: "F5Bot 关键词邮件", Type: "f5bot", URL: kw, Status: "active"}, nil
}

// IngestF5Bot 收一封 F5Bot 邮件：落 f5bot_inbox，并立即转成 trend_items。
func (s *Service) IngestF5Bot(mailbox, subject, body string) (int, error) {
	mailbox = strings.TrimSpace(mailbox)
	if mailbox == "" {
		mailbox = F5BotMailbox()
	}
	subject = strings.TrimSpace(subject)
	body = strings.TrimSpace(body)
	if body == "" {
		return 0, errf("BAD_REQUEST", "邮件正文不能为空")
	}
	now := s.now().UTC().Format(time.RFC3339)
	res, err := s.DB.Exec(`INSERT INTO f5bot_inbox(mailbox,subject,body,received_at,created_at) VALUES(?,?,?,?,?)`,
		mailbox, subject, body, now, now)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	src, err := s.ensureF5BotSource()
	if err != nil {
		return 0, err
	}
	items := parseF5BotMail(src, subject, body)
	saved := 0
	for _, it := range items {
		n, e := s.saveItem(src.ID, it)
		if e == nil {
			saved += n
		}
	}
	_, _ = s.DB.Exec(`UPDATE f5bot_inbox SET saved_items=? WHERE id=?`, saved, id)
	return saved, nil
}

// fetchF5Bot Refresh 时消费未处理邮件。
func (s *Service) fetchF5Bot(src Source) ([]item, error) {
	rows, err := s.DB.Query(`SELECT id,subject,body FROM f5bot_inbox WHERE saved_items=0 ORDER BY id LIMIT 20`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []item{}
	for rows.Next() {
		var id int
		var subj, body string
		if rows.Scan(&id, &subj, &body) != nil {
			continue
		}
		out = append(out, parseF5BotMail(src, subj, body)...)
		_, _ = s.DB.Exec(`UPDATE f5bot_inbox SET saved_items=1 WHERE id=?`, id)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("F5Bot 无新邮件（把 F5Bot 关键词邮件转发/粘贴到入站接口）")
	}
	return out, nil
}

// parseF5BotMail 从邮件正文抽「标题 + 公开链接」；没有链接的行跳过（不编造）。
func parseF5BotMail(src Source, subject, body string) []item {
	out := []item{}
	seen := map[string]bool{}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		m := f5botURLRe.FindString(line)
		if m == "" {
			continue
		}
		if strings.Contains(m, "f5bot.com") && !strings.Contains(m, "reddit.com") && !strings.Contains(m, "news.ycombinator.com") {
			continue // 退订/设置链接不当作内容
		}
		title := strings.TrimSpace(strings.Replace(line, m, "", 1))
		title = strings.Trim(title, "-–—·:：|[]()（）")
		if title == "" {
			title = subject
		}
		if title == "" || seen[m] {
			continue
		}
		seen[m] = true
		community := "f5bot"
		if u, err := url.Parse(m); err == nil {
			if strings.Contains(u.Host, "reddit.com") {
				community = "reddit"
			} else if strings.Contains(u.Host, "ycombinator.com") {
				community = "hackernews"
			}
		}
		out = append(out, item{URL: m, Title: clip(title, 160), Summary: clip(strip(line), 300),
			Community: community, Published: time.Now().UTC().Format(time.RFC3339)})
	}
	if len(out) == 0 && subject != "" {
		// F5Bot 的纯文本摘要邮件没有逐条链接：整封作为一条候选（链接指向来源首页，不伪造帖子）。
		out = append(out, item{URL: "https://f5bot.com/", Title: clip(subject, 160), Summary: clip(strip(body), 300),
			Community: "f5bot", Published: time.Now().UTC().Format(time.RFC3339)})
	}
	return out
}

// CountInbox F5Bot 邮件数（来源页展示）。
func (s *Service) CountInbox() (int, int) {
	var total, pending int
	_ = s.DB.QueryRow(`SELECT COUNT(*), COALESCE(SUM(CASE WHEN saved_items=0 THEN 1 ELSE 0 END),0) FROM f5bot_inbox`).Scan(&total, &pending)
	return total, pending
}
