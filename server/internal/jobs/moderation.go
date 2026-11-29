// moderation.go — r72 岗位审核：可疑规则 + 白名单 + 隐藏审计。
package jobs

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode"
)

type SuspiciousJob struct {
	ID      string `json:"id"`
	Company string `json:"company"`
	Title   string `json:"title"`
	URL     string `json:"url"`
	Active  bool   `json:"active"`
	Reasons string `json:"reasons"`
}

func (s *Service) WhitelistCompany(company string) error {
	company = strings.TrimSpace(company)
	if company == "" {
		return ErrBadSource
	}
	_, err := s.DB.Exec(`INSERT OR IGNORE INTO job_moderation_whitelist(company,created_at) VALUES(?,?)`,
		strings.ToLower(company), s.now().UTC().Format(time.RFC3339))
	return err
}

func (s *Service) UnwhitelistCompany(company string) error {
	_, err := s.DB.Exec(`DELETE FROM job_moderation_whitelist WHERE company=lower(?)`, strings.TrimSpace(company))
	return err
}

func (s *Service) ListWhitelist() ([]string, error) {
	rows, err := s.DB.Query(`SELECT company FROM job_moderation_whitelist ORDER BY company`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var c string
		if rows.Scan(&c) == nil {
			out = append(out, c)
		}
	}
	return out, nil
}

// ListSuspiciousJobs 可疑岗位（白名单公司跳过）：猎头词/同 URL 重复/公司为空/全大写或符号过多标题。
func (s *Service) ListSuspiciousJobs(ctx context.Context, limit int) ([]SuspiciousJob, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	set := LoadSettings(s.DB)
	white := map[string]bool{}
	if list, err := s.ListWhitelist(); err == nil {
		for _, c := range list {
			white[strings.ToLower(strings.TrimSpace(c))] = true
		}
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,company,title,url,active FROM job_postings
		WHERE active=1 OR active=0 ORDER BY posted_at DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	type row struct {
		id, company, title, url string
		active                  bool
	}
	var all []row
	urlCount := map[string]int{}
	for rows.Next() {
		var r row
		if rows.Scan(&r.id, &r.company, &r.title, &r.url, &r.active) == nil {
			all = append(all, r)
			urlCount[strings.TrimSpace(r.url)]++
		}
	}
	rows.Close()
	out := []SuspiciousJob{}
	for _, r := range all {
		if white[strings.ToLower(strings.TrimSpace(r.company))] {
			continue
		}
		var reasons []string
		lowTitle := strings.ToLower(r.title)
		for _, w := range set.StaffingWords {
			if strings.Contains(lowTitle, strings.ToLower(w)) {
				reasons = append(reasons, "staffing_keyword")
				break
			}
		}
		if strings.TrimSpace(r.url) != "" && urlCount[r.url] > 1 {
			reasons = append(reasons, "duplicate_url")
		}
		if strings.TrimSpace(r.company) == "" {
			reasons = append(reasons, "empty_company")
		}
		if badReviewTitle(r.title) {
			reasons = append(reasons, "title_anomaly")
		}
		if len(reasons) == 0 {
			continue
		}
		out = append(out, SuspiciousJob{ID: r.id, Company: r.company, Title: r.title, URL: r.url,
			Active: r.active, Reasons: strings.Join(reasons, ",")})
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func badReviewTitle(t string) bool {
	t = strings.TrimSpace(t)
	if t == "" {
		return true
	}
	runes := []rune(t)
	upper, letters := 0, 0
	symbols := 0
	for _, r := range runes {
		if unicode.IsLetter(r) {
			letters++
			if unicode.IsUpper(r) {
				upper++
			}
		} else if !unicode.IsDigit(r) && !unicode.IsSpace(r) {
			symbols++
		}
	}
	if letters >= 10 && upper == letters {
		return true
	}
	return len(runes) > 80 || float64(symbols)/float64(len(runes)) > 0.25
}

// ModerateJob 隐藏/恢复 + 原因/操作人写 admin_audit。
func (s *Service) ModerateJob(actor, jobID string, active bool, reason string) error {
	if err := s.SetJobActive(actor, jobID, active); err != nil {
		return err
	}
	now := s.now().UTC().Format(time.RFC3339)
	payload, _ := json.Marshal(map[string]any{"active": active, "reason": strings.TrimSpace(reason)})
	_, _ = s.DB.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, "job_moderation_hide_or_restore", jobID, "{}", string(payload), now)
	return nil
}
