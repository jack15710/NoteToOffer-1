// catalog.go — r72 岗位库瘦身导出/导入（NDJSON.gz；不含 description，导入后由每日 ingest 补全）。
package jobs

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pivotpath/server/internal/cfgval"
)

type catalogJob struct {
	ID          string `json:"id"`
	Source      string `json:"source"`
	SourceJobID string `json:"source_job_id"`
	Company     string `json:"company"`
	Title       string `json:"title"`
	Location    string `json:"location"`
	Remote      int    `json:"remote"`
	URL         string `json:"url"`
	PostedAt    string `json:"posted_at"`
	FetchedAt   string `json:"fetched_at"`
	Active      int    `json:"active"`
	DedupeHash  string `json:"dedupe_hash"`
	SkillsJSON  string `json:"skills_json"`
	VisaSignal  string `json:"visa_signal"`
	CreatedAt   string `json:"created_at"`
	LastSeenAt  string `json:"last_seen_at"`
}

type catalogTag struct {
	Type  string `json:"t"`
	JobID string `json:"job_id"`
	Tag   string `json:"tag"`
}

// ExportCatalog 流式导出 gzip NDJSON：先岗位行，再 tag 行（{"t":"tag",...}）。
func (s *Service) ExportCatalog(w io.Writer) (int, int, error) {
	gz := gzip.NewWriter(w)
	enc := json.NewEncoder(gz)
	rows, err := s.DB.Query(`SELECT id,source,source_job_id,company,title,location,remote,url,posted_at,fetched_at,
		active,dedupe_hash,skills_json,visa_signal,created_at,last_seen_at FROM job_postings ORDER BY id`)
	if err != nil {
		return 0, 0, err
	}
	jobsN := 0
	for rows.Next() {
		var j catalogJob
		if err := rows.Scan(&j.ID, &j.Source, &j.SourceJobID, &j.Company, &j.Title, &j.Location, &j.Remote, &j.URL,
			&j.PostedAt, &j.FetchedAt, &j.Active, &j.DedupeHash, &j.SkillsJSON, &j.VisaSignal, &j.CreatedAt, &j.LastSeenAt); err != nil {
			rows.Close()
			return jobsN, 0, err
		}
		if err := enc.Encode(j); err != nil {
			rows.Close()
			return jobsN, 0, err
		}
		jobsN++
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return jobsN, 0, err
	}
	tagsN := 0
	trows, err := s.DB.Query(`SELECT t.job_id,t.tag FROM job_direction_tags t
		WHERE EXISTS (SELECT 1 FROM job_postings p WHERE p.id=t.job_id) ORDER BY t.job_id,t.tag`)
	if err == nil {
		for trows.Next() {
			var jobID, tag string
			if trows.Scan(&jobID, &tag) == nil {
				if err := enc.Encode(catalogTag{Type: "tag", JobID: jobID, Tag: tag}); err != nil {
					trows.Close()
					return jobsN, tagsN, err
				}
				tagsN++
			}
		}
		trows.Close()
	}
	if err := gz.Close(); err != nil {
		return jobsN, tagsN, err
	}
	return jobsN, tagsN, nil
}

// ImportCatalog 流式导入（自动识别 gzip；每 1000 条一个事务；可重复执行）。
func (s *Service) ImportCatalog(r io.Reader) (jobsAdded, tagsAdded int, err error) {
	br := bufio.NewReaderSize(r, 1<<20)
	magic, _ := br.Peek(2)
	var reader io.Reader = br
	if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, gerr := gzip.NewReader(br)
		if gerr != nil {
			return 0, 0, gerr
		}
		defer gz.Close()
		reader = gz
	}
	sc := bufio.NewScanner(reader)
	sc.Buffer(make([]byte, 0, 1<<20), 8<<20)
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, 0, err
	}
	pending := 0
	commit := func() error {
		if tx == nil {
			return nil
		}
		err := tx.Commit()
		tx = nil
		return err
	}
	rollback := func() {
		if tx != nil {
			_ = tx.Rollback()
		}
	}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if tx == nil {
			tx, err = s.DB.Begin()
			if err != nil {
				return jobsAdded, tagsAdded, err
			}
		}
		var probe struct {
			T     string `json:"t"`
			JobID string `json:"job_id"`
			Tag   string `json:"tag"`
		}
		if err := json.Unmarshal([]byte(line), &probe); err != nil {
			rollback()
			return jobsAdded, tagsAdded, fmt.Errorf("catalog 行非法: %w", err)
		}
		if probe.T == "tag" {
			res, e := tx.Exec(`INSERT OR IGNORE INTO job_direction_tags(job_id,tag) VALUES(?,?)`, probe.JobID, probe.Tag)
			if e != nil {
				rollback()
				return jobsAdded, tagsAdded, e
			}
			if n, _ := res.RowsAffected(); n > 0 {
				tagsAdded++
			}
		} else {
			var j catalogJob
			if err := json.Unmarshal([]byte(line), &j); err != nil {
				rollback()
				return jobsAdded, tagsAdded, fmt.Errorf("job 行非法: %w", err)
			}
			if j.ID == "" || j.Source == "" || j.SourceJobID == "" {
				continue
			}
			if j.Active == 0 && j.FetchedAt != "" {
				// 保留导出时的 active 值（0 表示历史下架），不默认改 1。
			}
			res, e := tx.Exec(`INSERT OR IGNORE INTO job_postings
				(id,source,source_job_id,company,title,location,remote,url,description,posted_at,fetched_at,active,dedupe_hash,skills_json,visa_signal,created_at,last_seen_at)
				VALUES(?,?,?,?,?,?,?,?,'',?,?,?,?,?,?,?,?)`,
				j.ID, j.Source, j.SourceJobID, j.Company, j.Title, j.Location, j.Remote, j.URL,
				j.PostedAt, j.FetchedAt, j.Active, j.DedupeHash, j.SkillsJSON, j.VisaSignal, j.CreatedAt, j.LastSeenAt)
			if e != nil {
				rollback()
				return jobsAdded, tagsAdded, e
			}
			if n, _ := res.RowsAffected(); n > 0 {
				jobsAdded++
			}
		}
		pending++
		if pending >= 1000 {
			if err := commit(); err != nil {
				return jobsAdded, tagsAdded, err
			}
			pending = 0
		}
	}
	if err := sc.Err(); err != nil {
		rollback()
		return jobsAdded, tagsAdded, err
	}
	if err := commit(); err != nil {
		return jobsAdded, tagsAdded, err
	}
	return jobsAdded, tagsAdded, nil
}

// ImportCatalogFile 打开文件导入（空库启动/测试用）。
func (s *Service) ImportCatalogFile(path string) (int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	return s.ImportCatalog(f)
}

// StartCatalogImport 空库且种子存在时后台导入（不阻塞启动；已有岗位不重复）。
func (s *Service) StartCatalogImport() {
	go func() {
		var n int
		_ = s.DB.QueryRow(`SELECT COUNT(1) FROM job_postings`).Scan(&n)
		if n > 0 {
			return
		}
		path := s.catalogSeedPath()
		if strings.TrimSpace(path) == "" {
			return
		}
		if _, err := os.Stat(path); err != nil {
			return
		}
		start := time.Now()
		jobsN, tagsN, err := s.ImportCatalogFile(path)
		if err != nil {
			log.Printf("[jobs] catalog seed import failed: %v", err)
			return
		}
		log.Printf("[jobs] catalog seed imported: jobs=%d tags=%d in %s", jobsN, tagsN, time.Since(start))
	}()
}

// CatalogCounts 后台状态条用。
func (s *Service) CatalogCounts() (jobsN, tagsN int) {
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM job_postings`).Scan(&jobsN)
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM job_direction_tags`).Scan(&tagsN)
	return
}

func (s *Service) catalogSeedPath() string {
	if p := strings.TrimSpace(cfgval.String(s.DB, "jobs.catalog_seed", "")); p != "" {
		if filepath.IsAbs(p) {
			return p
		}
		// 相对路径优先按当前工作目录解析；失败再按配置文件所在目录解析。
		if _, err := os.Stat(p); err == nil {
			return p
		}
		base := filepath.Dir(filepath.Dir(s.CatalogSeedFile)) // config/jobs/x -> config
		candidate := filepath.Join(base, p)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return s.CatalogSeedFile
}
