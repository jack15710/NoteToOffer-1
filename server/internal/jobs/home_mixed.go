// home_mixed.go — 首页「Jobs for you」：按用户方向打标 + 美国优先 + 公司去重取最新 N 条。
package jobs

import (
	"context"
	"strings"
)

// HomeMixed 首页混排：优先「用户方向标签 + 美国地点」，不足时逐级放宽；同一公司最多一条。
func (s *Service) HomeMixed(ctx context.Context, accountID string, limit int) (*Page, error) {
	if limit <= 0 || limit > 10 {
		limit = 2
	}
	tags := s.accountDirectionTags(accountID)
	fetch := limit * 10

	if len(tags) > 0 {
		if p, err := s.Search(ctx, accountID, Filter{Tags: tags, USOnly: true, Limit: fetch}); err == nil {
			if picked := pickDistinctCompanies(p, limit); len(picked.Items) >= limit {
				return picked, nil
			}
		}
		if p, err := s.Search(ctx, accountID, Filter{Tags: tags, Limit: fetch}); err == nil {
			if picked := pickDistinctCompanies(p, limit); len(picked.Items) >= limit {
				return picked, nil
			}
		}
	}
	if p, err := s.Search(ctx, accountID, Filter{USOnly: true, Limit: fetch}); err == nil {
		if picked := pickDistinctCompanies(p, limit); len(picked.Items) >= limit {
			return picked, nil
		}
	}
	p, err := s.Search(ctx, accountID, Filter{Limit: fetch})
	if err != nil {
		return nil, err
	}
	return pickDistinctCompanies(p, limit), nil
}

// pickDistinctCompanies 保持原顺序，同一公司只取第一条。
func pickDistinctCompanies(p *Page, limit int) *Page {
	if p == nil {
		return &Page{}
	}
	out := &Page{Total: p.Total, NextCursor: p.NextCursor}
	seen := map[string]bool{}
	var rest []Item
	for _, it := range p.Items {
		key := strings.ToLower(strings.TrimSpace(it.Company))
		if key != "" && seen[key] {
			rest = append(rest, it)
			continue
		}
		seen[key] = true
		if len(out.Items) < limit {
			out.Items = append(out.Items, it)
		} else {
			rest = append(rest, it)
		}
	}
	// 去重后不足：用剩余条目补齐（同一公司可以出现，但排在后面）。
	for _, it := range rest {
		if len(out.Items) >= limit {
			break
		}
		out.Items = append(out.Items, it)
	}
	return out
}

func (s *Service) accountDirectionTags(accountID string) []string {
	_ = s.ensureDefaultCards(accountID)
	rows, err := s.DB.Query(`SELECT direction FROM jobs_direction_cards WHERE account_id=? ORDER BY position, rowid LIMIT 5`, accountID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	seen := map[string]bool{}
	var out []string
	for rows.Next() {
		var d string
		if rows.Scan(&d) == nil {
			d = strings.ToLower(strings.TrimSpace(d))
			if d != "" && !seen[d] {
				seen[d] = true
				out = append(out, d)
			}
		}
	}
	return out
}
