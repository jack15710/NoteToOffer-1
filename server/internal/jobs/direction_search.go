// direction_search.go — r72 方向卡一行搜索（公司 → 地点 → 岗位关键词）+ 分页。
package jobs

import (
	"context"
	"math"
	"strings"
)

var locationVocab = []string{
	"remote us", "remote", "united states", "usa", "us", "new york", "san francisco", "seattle", "boston",
	"austin", "los angeles", "chicago", "denver", "atlanta", "miami", "dallas", "washington dc", "washington",
	"bay area", "silicon valley", "california", "texas", "new york state", "ny", "ca", "wa", "ma", "tx", "il", "co", "ga", "fl", "dc",
}

// ParseDirectionQuery 从一行文本拆公司/地点/岗位；公司取 job_postings distinct 模糊最优匹配。
func (s *Service) ParseDirectionQuery(q string) map[string]string {
	out := map[string]string{"company": "", "location": "", "role": ""}
	rest := strings.TrimSpace(q)
	if rest == "" {
		return out
	}
	low := strings.ToLower(rest)
	// 1) 公司名：优先最长命中。
	rows, err := s.DB.Query(`SELECT DISTINCT company FROM job_postings WHERE active=1 AND company<>''`)
	if err == nil {
		best := ""
		for rows.Next() {
			var c string
			if rows.Scan(&c) == nil && c != "" && strings.Contains(low, strings.ToLower(c)) && len(c) > len(best) {
				best = c
			}
		}
		rows.Close()
		if best != "" {
			out["company"] = best
			rest = removeFold(rest, best)
			low = strings.ToLower(rest)
		}
	}
	// 2) 地点词表（长词优先）。
	for _, loc := range locationVocab {
		if strings.Contains(low, loc) {
			out["location"] = loc
			rest = removeFold(rest, loc)
			low = strings.ToLower(rest)
			break
		}
	}
	// 3) 剩余 token 作为岗位关键词。
	out["role"] = strings.Trim(strings.Join(strings.Fields(rest), " "), " ,，·-")
	return out
}

func removeFold(s, sub string) string {
	low := strings.ToLower(s)
	i := strings.Index(low, strings.ToLower(sub))
	if i < 0 {
		return s
	}
	return s[:i] + " " + s[i+len(sub):]
}

// SearchDirectionPage 方向列表分页 + 解析结果；master 缺失也照常返回。
func (s *Service) SearchDirectionPage(ctx context.Context, accountID, direction, q string, page, pageSize int) (map[string]any, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 10
	}
	if pageSize > 50 {
		pageSize = 50
	}
	if strings.TrimSpace(q) == "" && pageSize == listingPageSize {
		if v, ok, err := s.CachedDirectionPage(ctx, accountID, direction, page, pageSize); err != nil {
			return nil, err
		} else if ok {
			return v, nil
		}
	}
	parsed := s.ParseDirectionQuery(q)
	f := Filter{Direction: direction, Q: parsed["role"], Location: parsed["location"], Company: parsed["company"],
		Limit: pageSize, Cursor: encodeCursor((page - 1) * pageSize)}
	p, err := s.Search(ctx, accountID, f)
	if err != nil {
		return nil, err
	}
	pages := int(math.Ceil(float64(p.Total) / float64(pageSize)))
	if pages < 1 {
		pages = 1
	}
	return map[string]any{"items": p.Items, "total": p.Total, "page": page, "page_size": pageSize,
		"pages": pages, "parsed": parsed}, nil
}
