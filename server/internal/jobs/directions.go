// directions.go — r72 岗位方向卡（账号级 ≤5）+ 三大类默认方向。
package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var ErrDirectionLimit = errors.New("direction limit reached")

// DirectionCard 用户端方向卡。
type DirectionCard struct {
	Direction      string `json:"direction"`
	Label          string `json:"label"`
	Count          int    `json:"count"`
	Items          []Item `json:"items"`
	CompanyFilter  string `json:"company_filter"`
	PositionFilter string `json:"position_filter"`
	PushEnabled    bool   `json:"push_enabled"`
	NewCount       int    `json:"new_count"`
}

type directionDef struct {
	Direction string   `json:"direction"`
	Label     string   `json:"label"`
	Terms     []string `json:"terms"`
}

var defaultDirectionDefs = []directionDef{
	{Direction: "engineering", Label: "技术", Terms: append(append(append(append([]string{}, directionGroups[0].Terms...),
		directionGroups[1].Terms...), directionGroups[3].Terms...), append(append(append(directionGroups[4].Terms,
		directionGroups[5].Terms...), directionGroups[6].Terms...), directionGroups[7].Terms...)...)},
	{Direction: "marketing", Label: "市场营销", Terms: directionGroups[10].Terms},
	{Direction: "admin", Label: "行政", Terms: append(append([]string{}, directionGroups[14].Terms...),
		[]string{"administrative assistant", "executive assistant", "office manager", "operations assistant"}...)},
}

// LoadDefaultDirections 读 config_items.jobs.default_directions（JSON 数组）；缺失/坏值回退出厂三张。
func LoadDefaultDirections(db *sql.DB) []directionDef {
	if db != nil {
		var raw string
		if err := db.QueryRow(`SELECT value_json FROM config_items WHERE key='jobs.default_directions'`).Scan(&raw); err == nil {
			var encoded string
			if json.Unmarshal([]byte(raw), &encoded) == nil {
				raw = encoded
			}
			var list []directionDef
			if json.Unmarshal([]byte(raw), &list) == nil && len(list) > 0 {
				return list
			}
		}
	}
	return append([]directionDef(nil), defaultDirectionDefs...)
}

func directionLabel(db *sql.DB, direction string) string {
	for _, d := range LoadDefaultDirections(db) {
		if strings.EqualFold(d.Direction, direction) {
			return d.Label
		}
	}
	return direction
}

func directionTermsFor(db *sql.DB, direction string) []string {
	for _, d := range LoadDefaultDirections(db) {
		if strings.EqualFold(d.Direction, direction) {
			return d.Terms
		}
	}
	return DirectionTerms(direction)
}

// ensureDefaultCards 首次访问自动落默认三张（≤5）。
func (s *Service) ensureDefaultCards(accountID string) error {
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM jobs_direction_cards WHERE account_id=?`, accountID).Scan(&n); err != nil || n > 0 {
		return err
	}
	now := s.now().UTC().Format(time.RFC3339)
	for i, d := range LoadDefaultDirections(s.DB) {
		if i >= 5 {
			break
		}
		_, _ = s.DB.Exec(`INSERT OR IGNORE INTO jobs_direction_cards(account_id,direction,position,suggested,created_at)
			VALUES(?,?,?,1,?)`, accountID, d.Direction, i, now)
	}
	return nil
}

// ListDirectionCards 返回 ≤5 张卡；每卡按 company/position 叠加筛选，并统计新岗位数。
func (s *Service) ListDirectionCards(ctx context.Context, accountID string, limit int) ([]DirectionCard, error) {
	if limit <= 0 || limit > 5 {
		limit = 5
	}
	if err := s.ensureDefaultCards(accountID); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(`SELECT direction,COALESCE(company_filter,''),COALESCE(position_filter,''),
		COALESCE(push_enabled,1),COALESCE(last_seen_job_at,'')
		FROM jobs_direction_cards WHERE account_id=?
		ORDER BY suggested ASC, CASE WHEN suggested=0 THEN created_at END DESC,
		         CASE WHEN suggested=0 THEN rowid END DESC, position ASC, rowid ASC LIMIT ?`, accountID, limit)
	if err != nil {
		return nil, err
	}
	type cardRow struct {
		direction, company, position, lastSeen string
		push                                   bool
	}
	var dirs []cardRow
	for rows.Next() {
		var c cardRow
		var push int
		if rows.Scan(&c.direction, &c.company, &c.position, &push, &c.lastSeen) == nil {
			c.push = push != 0
			dirs = append(dirs, c)
		}
	}
	rows.Close()
	out := make([]DirectionCard, 0, len(dirs))
	for _, d := range dirs {
		key := normalizeCacheKey(d.direction, d.company, d.position)
		ids, total, err := s.getOrBuildPage(ctx, key, 0)
		if err != nil {
			return nil, err
		}
		items, err := s.ItemsByIDs(ctx, accountID, ids)
		if err != nil {
			return nil, err
		}
		if len(items) > listingPageSize {
			items = items[:listingPageSize]
		}
		newCount := 0
		if d.lastSeen != "" {
			for _, it := range items {
				if it.PostedAt > d.lastSeen {
					newCount++
				}
			}
		}
		out = append(out, DirectionCard{Direction: d.direction, Label: directionLabel(s.DB, d.direction),
			Count: total, Items: items, CompanyFilter: d.company, PositionFilter: d.position,
			PushEnabled: d.push, NewCount: newCount})
		if d.lastSeen == "" || len(items) > 0 {
			_, _ = s.DB.Exec(`UPDATE jobs_direction_cards SET last_seen_job_at=? WHERE account_id=? AND direction=?`,
				s.now().UTC().Format(time.RFC3339), accountID, d.direction)
		}
	}
	return out, nil
}

// AddDirection 兼容旧调用（默认推送开启、无筛选）。
func (s *Service) AddDirection(accountID, direction string) error {
	return s.AddDirectionWithFilters(accountID, direction, "", "", true)
}

// AddDirectionWithFilters 新增方向卡；满 5 返回 ErrDirectionLimit（重复方向幂等）。
func (s *Service) AddDirectionWithFilters(accountID, direction, companyFilter, positionFilter string, pushEnabled bool) error {
	direction = strings.TrimSpace(direction)
	if direction == "" {
		return ErrBadSource
	}
	if err := s.ensureDefaultCards(accountID); err != nil {
		return err
	}
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM jobs_direction_cards WHERE account_id=? AND direction=?`, accountID, direction).Scan(&n)
	if n > 0 {
		// 已存在：POST 视为更新筛选项/推送开关（默认卡也允许补筛选）。
		_, err := s.DB.Exec(`UPDATE jobs_direction_cards SET company_filter=?, position_filter=?, push_enabled=?
			WHERE account_id=? AND direction=?`, strings.TrimSpace(companyFilter), strings.TrimSpace(positionFilter), boolInt(pushEnabled), accountID, direction)
		return err
	}
	var total int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM jobs_direction_cards WHERE account_id=?`, accountID).Scan(&total)
	if total >= 5 {
		return ErrDirectionLimit
	}
	now := s.now().UTC().Format(time.RFC3339)
	_, err := s.DB.Exec(`INSERT INTO jobs_direction_cards(account_id,direction,position,suggested,created_at,company_filter,position_filter,push_enabled)
		VALUES(?,?,?,0,?,?,?,?)`, accountID, direction, total, now,
		strings.TrimSpace(companyFilter), strings.TrimSpace(positionFilter), boolInt(pushEnabled))
	return err
}

// UpdateDirection 修改筛选项/推送开关；nil=不改。
func (s *Service) UpdateDirection(accountID, direction string, companyFilter, positionFilter *string, pushEnabled *bool) error {
	direction = strings.TrimSpace(direction)
	if direction == "" {
		return ErrBadSource
	}
	sets := []string{}
	args := []any{}
	if companyFilter != nil {
		sets = append(sets, "company_filter=?")
		args = append(args, strings.TrimSpace(*companyFilter))
	}
	if positionFilter != nil {
		sets = append(sets, "position_filter=?")
		args = append(args, strings.TrimSpace(*positionFilter))
	}
	if pushEnabled != nil {
		sets = append(sets, "push_enabled=?")
		args = append(args, boolInt(*pushEnabled))
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, accountID, direction)
	res, err := s.DB.Exec(`UPDATE jobs_direction_cards SET `+strings.Join(sets, ",")+` WHERE account_id=? AND direction=?`, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteDirection 删除方向卡（不存在幂等成功）。
func (s *Service) DeleteDirection(accountID, direction string) error {
	direction = strings.TrimSpace(direction)
	if direction == "" {
		return ErrBadSource
	}
	_, err := s.DB.Exec(`DELETE FROM jobs_direction_cards WHERE account_id=? AND direction=?`, accountID, direction)
	return err
}

// MarkStale 连续 staleDays 天未出现的岗位 active=0（last_seen_at 为空回退 fetched_at）。
func (s *Service) MarkStale(staleDays int) (int, error) {
	if staleDays <= 0 {
		staleDays = 3
	}
	cutoff := s.now().UTC().Add(-time.Duration(staleDays) * 24 * time.Hour).Format(time.RFC3339)
	res, err := s.DB.Exec(`UPDATE job_postings SET active=0
		WHERE active=1 AND COALESCE(NULLIF(last_seen_at,''),fetched_at) < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}
