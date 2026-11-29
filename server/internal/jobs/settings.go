// settings.go — r72 岗位发现运营配置 + 种子/公开清单导入。
package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"pivotpath/server/internal/cfgval"
)

type Settings struct {
	StaleDays         int            `json:"stale_days"`
	ProbeBatch        int            `json:"probe_batch"`
	ProbeInterval     int            `json:"probe_interval_hours"`
	ProbeMinJobs      int            `json:"probe_min_jobs"`
	ProbeRetries      int            `json:"probe_retries"`
	StaffingWords     []string       `json:"staffing_keywords"`
	USRatioMin        float64        `json:"us_ratio_min"`
	IngestConcurrency int            `json:"ingest_concurrency"`
	PublicListURL     string         `json:"public_list_url"`
	DefaultDirections []directionDef `json:"default_directions"`
}

func defaultSettings() Settings {
	return Settings{StaleDays: 3, ProbeBatch: 50, ProbeInterval: 6, ProbeMinJobs: 3, ProbeRetries: 3,
		StaffingWords: headhunterWords, USRatioMin: 0.5, IngestConcurrency: 8, DefaultDirections: defaultDirectionDefs}
}

func LoadSettings(db *sql.DB) Settings {
	s := defaultSettings()
	if db == nil {
		return s
	}
	s.StaleDays = cfgval.Int(db, "jobs.stale_days", s.StaleDays)
	s.ProbeBatch = cfgval.Int(db, "jobs.probe_batch", s.ProbeBatch)
	s.ProbeInterval = cfgval.Int(db, "jobs.probe_interval_hours", s.ProbeInterval)
	s.ProbeMinJobs = cfgval.Int(db, "jobs.probe_min_jobs", s.ProbeMinJobs)
	s.ProbeRetries = cfgval.Int(db, "jobs.probe_retries", s.ProbeRetries)
	s.USRatioMin = cfgval.Float(db, "jobs.us_ratio_min", s.USRatioMin)
	s.PublicListURL = cfgval.String(db, "jobs.public_list_url", "")
	s.IngestConcurrency = cfgval.Int(db, "jobs.ingest_concurrency", s.IngestConcurrency)
	if raw := cfgval.String(db, "jobs.staffing_keywords", ""); strings.TrimSpace(raw) != "" {
		var list []string
		if json.Unmarshal([]byte(raw), &list) == nil && len(list) > 0 {
			s.StaffingWords = list
		}
	}
	if raw := cfgval.String(db, "jobs.default_directions", ""); strings.TrimSpace(raw) != "" {
		var list []directionDef
		if json.Unmarshal([]byte(raw), &list) == nil && len(list) > 0 {
			s.DefaultDirections = list
		}
	}
	if s.ProbeBatch < 1 {
		s.ProbeBatch = 1
	}
	if s.ProbeBatch > 50 {
		s.ProbeBatch = 50
	}
	if s.ProbeInterval < 1 {
		s.ProbeInterval = 6
	}
	if s.ProbeRetries < 1 {
		s.ProbeRetries = 1
	}
	if s.IngestConcurrency < 1 {
		s.IngestConcurrency = 1
	}
	if s.IngestConcurrency > 32 {
		s.IngestConcurrency = 32
	}
	return s
}

// ImportSeedCompanies 把种子公司直接并入 job_sources（active），不走逐家探测闸。
// 返回新增源数量（已存在 type+token 不重复）。
func (s *Service) ImportSeedCompanies(ctx context.Context) (int, error) {
	if strings.TrimSpace(s.SeedFile) == "" {
		return 0, fmt.Errorf("seed file not configured")
	}
	b, err := os.ReadFile(s.SeedFile)
	if err != nil {
		return 0, err
	}
	var rows []SeedCompany
	if err := json.Unmarshal(b, &rows); err != nil {
		return 0, err
	}
	list, err := LoadSources(s.DB)
	if err != nil {
		// 旧库无 jobs.sources 时用内置默认作为底。
		list = nil
	}
	index := map[string]int{}
	for i, src := range list {
		index[src.Type+"|"+src.Token] = i
	}
	added := 0
	for _, row := range rows {
		ats := strings.ToLower(strings.TrimSpace(row.ATS))
		token := strings.TrimSpace(row.Token)
		name := strings.TrimSpace(row.Name)
		if token == "" || !validToken(token) || (ats != SourceGreenhouse && ats != SourceLever) {
			continue
		}
		key := ats + "|" + token
		if i, ok := index[key]; ok {
			if strings.TrimSpace(list[i].Company) == "" {
				list[i].Company = name
			}
			continue
		}
		if name == "" {
			name = token
		}
		list = append(list, Source{Type: ats, Token: token, Company: name, Enabled: true, Note: "seed_public_list"})
		index[key] = len(list) - 1
		added++
	}
	if len(list) > 1000 {
		return 0, fmt.Errorf("job sources too many (%d)", len(list))
	}
	if err := saveSources(s.DB, list); err != nil {
		return 0, err
	}
	return added, nil
}

// StartSeedImport 启动时：源 <100 且种子存在 → 直接导入并触发一次后台 ingest（不阻塞）。
func (s *Service) StartSeedImport() {
	go func() {
		sources, err := LoadSources(s.DB)
		if err == nil && len(sources) >= 100 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		if _, err := s.ImportSeedCompanies(ctx); err != nil {
			return
		}
		s.StartIngestAsync()
	}()
}

// StartIngestAsync 后台抓取一轮（并发受 jobs.ingest_concurrency 控制）。
func (s *Service) StartIngestAsync() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		sources, err := LoadSources(s.DB)
		if err != nil {
			return
		}
		_ = s.Ingest(ctx, sources)
	}()
}

// StartProbeScheduler 每 N 小时探测一批（≤50）；启动时先跑一批。
func (s *Service) StartProbeScheduler() {
	go func() {
		for {
			set := LoadSettings(s.DB)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			_, _ = s.ProbeBatch(ctx, set.ProbeBatch)
			cancel()
			time.Sleep(time.Duration(set.ProbeInterval) * time.Hour)
		}
	}()
}

// ProbeBatch 探测 pending 候选（按创建时间）。
func (s *Service) ProbeBatch(ctx context.Context, limit int) (int, error) {
	if limit <= 0 || limit > 50 {
		limit = 50
	}
	rows, err := s.DB.Query(`SELECT id FROM job_company_candidates WHERE status='pending' ORDER BY created_at LIMIT ?`, limit)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	n := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		if _, err := s.ProbeCandidate(ctx, id); err == nil {
			n++
		}
	}
	return n, nil
}

// SyncPublicList 拉 jobs.public_list_url 的 JSON 数组并入候选（失败只返回错误）。
func (s *Service) SyncPublicList(ctx context.Context) (int, error) {
	set := LoadSettings(s.DB)
	if strings.TrimSpace(set.PublicListURL) == "" {
		return 0, fmt.Errorf("jobs.public_list_url 未配置")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, set.PublicListURL, nil)
	if err != nil {
		return 0, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("public list HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return 0, err
	}
	var rows []SeedCompany
	if err := json.Unmarshal(b, &rows); err != nil {
		return 0, err
	}
	n := 0
	for _, row := range rows {
		if row.Name == "" || row.Token == "" {
			continue
		}
		before := s.countCandidates()
		_ = s.AddCandidate(row.Name, row.ATS, row.Token, "public_list")
		if s.countCandidates() > before {
			n++
		}
	}
	return n, nil
}

func (s *Service) countCandidates() int {
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM job_company_candidates`).Scan(&n)
	return n
}
