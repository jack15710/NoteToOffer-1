// direction_tags.go — r72 岗位方向标签（关键词分类；ingest 落标签，查询走索引）。
package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"pivotpath/server/internal/cfgval"
)

var defaultDirectionKeywords = map[string][]string{
	"engineering": {"software engineer", "solutions engineer", "backend", "back-end", "frontend", "front-end",
		"full stack", "fullstack", "algorithm", "machine learning", "data scientist", "data engineer",
		"devops", "sre", "site reliability", "security engineer", "qa", "test engineer", "mobile engineer",
		"ios", "android", "platform engineer", "infrastructure", "developer", "architect", "engineer",
		"后端", "前端", "算法", "数据", "数据科学", "科学家", "测试", "运维", "安全", "开发", "架构", "机器学习", "研发"},
	"marketing": {"marketing", "growth", "brand", "content", "seo", "social media", "demand gen",
		"communications", "market", "市场", "营销", "增长", "品牌", "内容", "公关", "推广"},
	"admin": {"administrative", "executive assistant", "office manager", "operations", "coordinator",
		"receptionist", "business operations", "admin", "行政", "运营", "助理", "协调", "前台", "总助"},
}

// JobDirectionTags 返回 engineering/marketing/admin（可多 tag；total>=4）。
func JobDirectionTags(title, skillsJSON, description string) []string {
	return jobDirectionTagsWith(title, skillsJSON, description, defaultDirectionKeywords)
}

func jobDirectionTagsWith(title, skillsJSON, description string, words map[string][]string) []string {
	t := strings.ToLower(title)
	s := strings.ToLower(skillsJSON)
	d := strings.ToLower(description)
	out := []string{}
	for _, tag := range []string{"engineering", "marketing", "admin"} {
		score := 0
		for _, w := range words[tag] {
			w = strings.ToLower(strings.TrimSpace(w))
			if w == "" {
				continue
			}
			if strings.Contains(t, w) {
				score += 3
			}
			if strings.Contains(s, w) {
				score += 2
			}
			if strings.Contains(d, w) {
				score++ // 描述单 tag 最多 3 分，下面封顶
			}
		}
		descScore := 0
		for _, w := range words[tag] {
			w = strings.ToLower(strings.TrimSpace(w))
			if w != "" && strings.Contains(d, w) {
				descScore++
			}
		}
		// 上面的循环已把每个描述命中计入 1；把描述总贡献压到最多 3。
		baseDesc := descScore
		if baseDesc > 3 {
			score -= baseDesc - 3
		}
		if score >= 4 {
			out = append(out, tag)
		}
	}
	return out
}

// LoadDirectionKeywords 读 jobs.direction_keywords（JSON 对象），缺省内置。
func LoadDirectionKeywords(db *sql.DB) map[string][]string {
	if db == nil {
		return defaultDirectionKeywords
	}
	raw := cfgval.String(db, "jobs.direction_keywords", "")
	if strings.TrimSpace(raw) == "" {
		return defaultDirectionKeywords
	}
	var m map[string][]string
	if json.Unmarshal([]byte(raw), &m) == nil && len(m) > 0 {
		for _, k := range []string{"engineering", "marketing", "admin"} {
			if len(m[k]) == 0 {
				m[k] = defaultDirectionKeywords[k]
			}
		}
		return m
	}
	return defaultDirectionKeywords
}

// tagPostings 批量给一批岗位打标签（每 500 条一个事务）。
func (s *Service) tagPostings(ctx context.Context, postings []Posting) int {
	words := LoadDirectionKeywords(s.DB)
	n := 0
	for start := 0; start < len(postings); start += 500 {
		end := start + 500
		if end > len(postings) {
			end = len(postings)
		}
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			continue
		}
		for _, p := range postings[start:end] {
			jobID := jobID(p.Source, p.SourceJobID)
			skills, _ := json.Marshal(p.Skills)
			for _, tag := range jobDirectionTagsWith(p.Title, string(skills), p.Description, words) {
				if _, err := tx.Exec(`INSERT OR IGNORE INTO job_direction_tags(job_id,tag) VALUES(?,?)`, jobID, tag); err == nil {
					n++
				}
			}
		}
		_ = tx.Commit()
	}
	return n
}

// RebuildDirectionTags 分批（5000）重算存量岗位标签；返回 job 数/tag 数。
func (s *Service) RebuildDirectionTags(ctx context.Context) (int, int, error) {
	words := LoadDirectionKeywords(s.DB)
	offset, jobsN, tagsN := 0, 0, 0
	for {
		rows, err := s.DB.QueryContext(ctx, `SELECT id,title,COALESCE(skills_json,''),COALESCE(description,'')
			FROM job_postings ORDER BY id LIMIT 5000 OFFSET ?`, offset)
		if err != nil {
			return jobsN, tagsN, err
		}
		type row struct{ id, title, skills, desc string }
		var list []row
		for rows.Next() {
			var r row
			if rows.Scan(&r.id, &r.title, &r.skills, &r.desc) == nil {
				list = append(list, r)
			}
		}
		rows.Close()
		if len(list) == 0 {
			break
		}
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return jobsN, tagsN, err
		}
		for _, r := range list {
			_, _ = tx.Exec(`DELETE FROM job_direction_tags WHERE job_id=?`, r.id)
			for _, tag := range jobDirectionTagsWith(r.title, r.skills, r.desc, words) {
				_, _ = tx.Exec(`INSERT OR IGNORE INTO job_direction_tags(job_id,tag) VALUES(?,?)`, r.id, tag)
				tagsN++
			}
			jobsN++
		}
		_ = tx.Commit()
		offset += len(list)
	}
	return jobsN, tagsN, nil
}

// HasDirectionTags 表内是否已有某 tag 数据（迁移期回退 LIKE 的开关）。
func (s *Service) HasDirectionTags(tag string) bool {
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM job_direction_tags WHERE tag=? LIMIT 1`, tag).Scan(&n)
	return n > 0
}

// StartDirectionTagBackfill 表为空时后台回填一次（不阻塞启动）。
func (s *Service) StartDirectionTagBackfill() {
	go func() {
		var n int
		_ = s.DB.QueryRow(`SELECT COUNT(1) FROM job_direction_tags`).Scan(&n)
		if n > 0 {
			return
		}
		_, _, _ = s.RebuildDirectionTags(context.Background())
	}()
}

func isKnownDirectionTag(direction string) bool {
	switch strings.ToLower(strings.TrimSpace(direction)) {
	case "engineering", "marketing", "admin":
		return true
	}
	return false
}
