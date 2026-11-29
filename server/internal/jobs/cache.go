// cache.go — r72 岗位列表缓存（只存 job_id + total；每页 10，最多 5 页）。
package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	listingPageSize = 10
	listingMaxPages = 5
	listingTTL      = 24 * time.Hour
)

var (
	cacheBuildMu sync.Mutex
	cacheBuild   = map[string]bool{}
)

// normalizeCacheKey direction|company_filter|position_filter（小写、去空格、公司多选排序）。
func normalizeCacheKey(direction, company, position string) string {
	dir := strings.ToLower(strings.TrimSpace(direction))
	cs := strings.Split(company, ",")
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		if c = strings.ToLower(strings.TrimSpace(c)); c != "" {
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return dir + "|" + strings.Join(out, ",") + "|" + strings.ToLower(strings.TrimSpace(position))
}

func (s *Service) GetCachedPage(ctx context.Context, key string, page int) ([]string, int, string, bool) {
	var raw, at string
	var total int
	err := s.DB.QueryRowContext(ctx, `SELECT job_ids_json,total,computed_at FROM job_listing_cache WHERE cache_key=? AND page=?`, key, page).Scan(&raw, &total, &at)
	if err != nil {
		return nil, 0, "", false
	}
	var ids []string
	if json.Unmarshal([]byte(raw), &ids) != nil {
		return nil, 0, "", false
	}
	return ids, total, at, true
}

func (s *Service) BuildAndStorePage(ctx context.Context, key string, page int) ([]string, int, error) {
	parts := strings.SplitN(key, "|", 3)
	for len(parts) < 3 {
		parts = append(parts, "")
	}
	f := Filter{Direction: parts[0], Companies: strings.Split(parts[1], ","), Q: parts[2], Limit: listingPageSize, Cursor: encodeCursor(page * listingPageSize)}
	p, err := s.Search(ctx, "", f)
	if err != nil {
		return nil, 0, err
	}
	ids := make([]string, 0, len(p.Items))
	for _, it := range p.Items {
		ids = append(ids, it.ID)
		if len(ids) >= listingPageSize {
			break
		}
	}
	raw, _ := json.Marshal(ids)
	_, err = s.DB.ExecContext(ctx, `INSERT INTO job_listing_cache(cache_key,page,job_ids_json,total,computed_at)
		VALUES(?,?,?,?,?) ON CONFLICT(cache_key,page) DO UPDATE SET job_ids_json=excluded.job_ids_json,
		total=excluded.total, computed_at=excluded.computed_at`, key, page, string(raw), p.Total, s.now().UTC().Format(time.RFC3339))
	return ids, p.Total, err
}

func (s *Service) getOrBuildPage(ctx context.Context, key string, page int) ([]string, int, error) {
	ids, total, at, ok := s.GetCachedPage(ctx, key, page)
	if ok {
		if t, err := time.Parse(time.RFC3339, at); err == nil && s.now().UTC().Sub(t) <= listingTTL {
			return ids, total, nil
		}
		// 过期：先返回旧值，后台单飞重算。
		s.asyncRefresh(key, page)
		return ids, total, nil
	}
	// 未命中：同步算（首页首屏可接受）。
	return s.BuildAndStorePage(ctx, key, page)
}

func (s *Service) asyncRefresh(key string, page int) {
	cacheBuildMu.Lock()
	if cacheBuild[fmt.Sprintf("%s#%d", key, page)] {
		cacheBuildMu.Unlock()
		return
	}
	cacheBuild[fmt.Sprintf("%s#%d", key, page)] = true
	cacheBuildMu.Unlock()
	go func() {
		defer func() {
			cacheBuildMu.Lock()
			delete(cacheBuild, fmt.Sprintf("%s#%d", key, page))
			cacheBuildMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_, _, _ = s.BuildAndStorePage(ctx, key, page)
	}()
}

// ItemsByIDs 按缓存 ID 顺序补岗位摘要（含账号 saved 状态）。
func (s *Service) ItemsByIDs(ctx context.Context, accountID string, ids []string) ([]Item, error) {
	if len(ids) == 0 {
		return []Item{}, nil
	}
	ph := make([]string, len(ids))
	args := make([]any, 0, len(ids))
	for i, id := range ids {
		ph[i] = "?"
		args = append(args, id)
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id,source,company,title,location,remote,url,posted_at,description,fetched_at,skills_json,visa_signal
		FROM job_postings WHERE id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return nil, err
	}
	byID := map[string]Item{}
	for rows.Next() {
		var it Item
		var remote int
		var desc, fetched, skills, visa string
		if rows.Scan(&it.ID, &it.Source, &it.Company, &it.Title, &it.Location, &remote, &it.URL, &it.PostedAt, &desc, &fetched, &skills, &visa) == nil {
			it.Remote = remote == 1
			it.Skills = capStrings(parseSkillsJSON(skills), 8)
			it.VisaSignal = visa
			byID[it.ID] = it
		}
	}
	rows.Close()
	saved, _ := s.savedMap(accountID, ids)
	out := make([]Item, 0, len(ids))
	for _, id := range ids {
		if it, ok := byID[id]; ok {
			if st, ok := saved[id]; ok {
				it.Saved = true
				it.SaveStatus = st
			}
			out = append(out, it)
		}
	}
	return out, nil
}

// RefreshDailyCaches 默认三方向 + 所有自建卡的 distinct 筛选组合，重算 5 页。
func (s *Service) RefreshDailyCaches(ctx context.Context) (int, error) {
	set := map[string]bool{}
	for _, d := range defaultDirectionDefs {
		set[normalizeCacheKey(d.Direction, "", "")] = true
	}
	rows, err := s.DB.Query(`SELECT DISTINCT direction,COALESCE(company_filter,''),COALESCE(position_filter,'') FROM jobs_direction_cards`)
	if err == nil {
		for rows.Next() {
			var d, c, p string
			if rows.Scan(&d, &c, &p) == nil {
				set[normalizeCacheKey(d, c, p)] = true
			}
		}
		rows.Close()
	}
	n := 0
	for key := range set {
		for page := 0; page < listingMaxPages; page++ {
			if _, _, err := s.BuildAndStorePage(ctx, key, page); err == nil {
				n++
			}
		}
	}
	return n, nil
}

// StartDailyCacheRefresh 进程内每日刷新；启动时缓存表为空也跑一次（后台）。
func (s *Service) StartDailyCacheRefresh() {
	go func() {
		var n int
		_ = s.DB.QueryRow(`SELECT COUNT(1) FROM job_listing_cache`).Scan(&n)
		if n == 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			_, _ = s.RefreshDailyCaches(ctx)
			cancel()
		}
		t := time.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			<-t.C
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			_, _ = s.RefreshDailyCaches(ctx)
			cancel()
		}
	}()
}

// CachedDirectionPage 方向页 page 1-based（仅 q 空、page 1..5、page_size=10 走缓存）。
func (s *Service) CachedDirectionPage(ctx context.Context, accountID, direction string, page, pageSize int) (map[string]any, bool, error) {
	if page < 1 || page > listingMaxPages || pageSize != listingPageSize {
		return nil, false, nil
	}
	key := normalizeCacheKey(direction, "", "")
	ids, total, err := s.getOrBuildPage(ctx, key, page-1)
	if err != nil {
		return nil, false, err
	}
	items, err := s.ItemsByIDs(ctx, accountID, ids)
	if err != nil {
		return nil, false, err
	}
	pages := int(math.Ceil(float64(total) / float64(listingPageSize)))
	if pages < 1 {
		pages = 1
	}
	return map[string]any{"items": items, "total": total, "page": page, "page_size": listingPageSize,
		"pages": pages, "parsed": map[string]string{"company": "", "location": "", "role": ""}}, true, nil
}

var _ = sql.ErrNoRows
