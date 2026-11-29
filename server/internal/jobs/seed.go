// seed.go — r75 生产种子清单（config/jobs/seed_companies.full.json）加载。
//
// 与 settings.go 的启动种子（seed_companies.json / 逐家探测）不同，这里的数据来自
// 已确认 live 的公开 ATS 目录：运营在「运营 → 岗位源 → 生产种子清单」手动触发，
// 直接写入 enabled 的 job_sources（不逐家探测），写 admin_audit，并在后台按 8 路并发
// ingest 新加载的公司（单源失败隔离，不阻塞页面响应）。
//
// 幂等：job_sources 已有同 type+token 时跳过，重复加载不会重复添加。
package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// SeedFullFileName 生产种子文件名（与 seed_companies.json 同目录）。
	SeedFullFileName = "seed_companies.full.json"
	// SeedPageSize 生产种子清单每页家数。
	SeedPageSize = 50
	// SeedIngestConcurrency 加载种子后的后台抓取并发数。
	SeedIngestConcurrency = 8
	// maxJobSources 与 UpsertSource 的上限保持一致。
	maxJobSources  = 1000
	seedSourceNote = "seed_public_list"
)

// SeedCompany 生产种子清单一行的原始字段。
type SeedCompany struct {
	Name      string `json:"name"`
	ATS       string `json:"ats"`
	Token     string `json:"token"`
	Industry  string `json:"industry"`
	OpenRoles int    `json:"open_roles"`
}

// SeedCompanyRow 种子的展示行：附带是否已上线。
type SeedCompanyRow struct {
	Index int `json:"index"` // 全量清单中的 1-based 序号
	SeedCompany
	Online   bool `json:"online"`             // job_sources 中存在且 enabled
	Disabled bool `json:"disabled,omitempty"` // 存在但 enabled=false
}

// SeedPage 生产种子清单分页视图（含最近一次加载审计）。
type SeedPage struct {
	Items      []SeedCompanyRow `json:"items"`
	Total      int              `json:"total"`
	Online     int              `json:"online"`
	Page       int              `json:"page"`
	PageSize   int              `json:"page_size"`
	TotalPages int              `json:"total_pages"`
	LastLoad   *AuditEvent      `json:"last_load,omitempty"`
}

// SeedLoadResult 一次加载的结果（写入 admin_audit 的 after_json）。
type SeedLoadResult struct {
	Mode         string `json:"mode"`
	Page         int    `json:"page,omitempty"`
	Requested    int    `json:"requested"`
	Added        int    `json:"added"`
	Skipped      int    `json:"skipped"`
	Invalid      int    `json:"invalid"`
	Limited      int    `json:"limited,omitempty"`
	TotalSeeds   int    `json:"total_seeds"`
	OnlineBefore int    `json:"online_before"`
	OnlineAfter  int    `json:"online_after"`
	IngestQueued int    `json:"ingest_queued"`
	Actor        string `json:"actor,omitempty"`
}

// SeedFullPath 解析生产种子文件路径：
//  1. SeedFullFile 显式配置；
//  2. seed_companies.json 同目录下的 seed_companies.full.json；
//  3. 从工作目录向上最多 5 层查找 config/jobs/seed_companies.full.json
//     （生产 cwd=server/，测试 cwd=internal/<pkg> 都能命中）。
func (s *Service) SeedFullPath() string {
	if p := strings.TrimSpace(s.SeedFullFile); p != "" {
		return p
	}
	if p := strings.TrimSpace(s.SeedFile); p != "" {
		sibling := filepath.Join(filepath.Dir(p), SeedFullFileName)
		if fileExists(sibling) {
			return sibling
		}
	}
	rel := filepath.FromSlash("config/jobs/" + SeedFullFileName)
	if wd, err := os.Getwd(); err == nil {
		dir := wd
		for i := 0; i < 6; i++ {
			cand := filepath.Join(dir, rel)
			if fileExists(cand) {
				return cand
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return rel
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// loadSeedFile 读取种子文件，返回合法行 + 非法行数（不因个别坏行整批失败）。
func loadSeedFile(path string) ([]SeedCompany, int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, fmt.Errorf("读取生产种子文件失败（%s）：%w", path, err)
	}
	var raw []SeedCompany
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, 0, fmt.Errorf("生产种子文件不是合法 JSON 数组（%s）：%w", path, err)
	}
	rows := make([]SeedCompany, 0, len(raw))
	invalid := 0
	for _, row := range raw {
		row.ATS = strings.ToLower(strings.TrimSpace(row.ATS))
		row.Token = strings.TrimSpace(row.Token)
		row.Name = strings.TrimSpace(row.Name)
		row.Industry = strings.TrimSpace(row.Industry)
		if row.Token == "" || !validToken(row.Token) ||
			(row.ATS != SourceGreenhouse && row.ATS != SourceLever) {
			invalid++
			continue
		}
		if row.Name == "" {
			row.Name = row.Token
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, invalid, fmt.Errorf("生产种子文件没有可用公司（%s）", path)
	}
	return rows, invalid, nil
}

// sourceIndex 建立 type|token → enabled / 是否存在 的索引。
func sourceIndex(list []Source) map[string]Source {
	index := make(map[string]Source, len(list))
	for _, src := range list {
		index[src.Type+"|"+src.Token] = src
	}
	return index
}

// SeedCatalog 读取第 page 页种子清单，并标注 job_sources 是否已上线。
// 岗位源配置损坏时不阻塞页面（只显示未上线），避免整页 500。
func (s *Service) SeedCatalog(page, pageSize int) (*SeedPage, error) {
	rows, _, err := loadSeedFile(s.SeedFullPath())
	if err != nil {
		return nil, err
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = SeedPageSize
	}
	total := len(rows)
	totalPages := (total + pageSize - 1) / pageSize
	if totalPages < 1 {
		totalPages = 1
	}
	if page < 1 {
		page = 1
	}
	if page > totalPages {
		page = totalPages
	}

	index := map[string]Source{}
	if list, err := LoadSources(s.DB); err == nil {
		index = sourceIndex(list)
	}
	online := 0
	for _, row := range rows {
		if src, ok := index[row.ATS+"|"+row.Token]; ok && src.Enabled {
			online++
		}
	}
	start := (page - 1) * pageSize
	end := start + pageSize
	if end > total {
		end = total
	}
	out := &SeedPage{Total: total, Online: online, Page: page, PageSize: pageSize,
		TotalPages: totalPages, Items: make([]SeedCompanyRow, 0, pageSize)}
	for i := start; i < end; i++ {
		row := rows[i]
		item := SeedCompanyRow{Index: i + 1, SeedCompany: row}
		if src, ok := index[row.ATS+"|"+row.Token]; ok {
			item.Online = src.Enabled
			item.Disabled = !src.Enabled
		}
		out.Items = append(out.Items, item)
	}
	last, _ := LatestAudit(s.DB, ActionSeedLoad)
	out.LastLoad = last
	return out, nil
}

// seedSelection 把 tokens 拆成 {裸 token} 与 {ats/token} 两种匹配集合。
func seedSelection(tokens []string) (bare map[string]bool, typed map[string]bool) {
	bare, typed = map[string]bool{}, map[string]bool{}
	for _, raw := range tokens {
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if i := strings.IndexAny(part, "/:"); i > 0 {
				typ := strings.ToLower(strings.TrimSpace(part[:i]))
				tok := strings.TrimSpace(part[i+1:])
				if tok != "" {
					typed[typ+"|"+tok] = true
				}
				continue
			}
			bare[part] = true
		}
	}
	return bare, typed
}

func (s *Service) seedRowSelected(row SeedCompany, bare, typed map[string]bool) bool {
	if typed[row.ATS+"|"+row.Token] {
		return true
	}
	return bare[row.Token]
}

// LoadSeedCompanies 加载生产种子：
//   - mode=all：全量 490 家；
//   - mode=page：第 page 页（50 家）；
//   - mode=selected：tokens 勾选（支持 a,b,c 或 greenhouse/token）。
//
// 已存在 type+token 的源跳过（幂等）；写入后记 admin_audit 并后台触发新源 ingest。
func (s *Service) LoadSeedCompanies(mode string, page int, tokens []string, actor string) (*SeedLoadResult, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "page"
	}
	if mode != "all" && mode != "page" && mode != "selected" {
		return nil, fmt.Errorf("mode 只支持 all / page / selected")
	}
	if page < 1 {
		page = 1
	}
	rows, invalid, err := loadSeedFile(s.SeedFullPath())
	if err != nil {
		return nil, err
	}
	var selected []SeedCompany
	switch mode {
	case "all":
		selected = rows
	case "page":
		start := (page - 1) * SeedPageSize
		if start >= len(rows) {
			return nil, fmt.Errorf("第 %d 页超出种子范围（共 %d 家）", page, len(rows))
		}
		end := start + SeedPageSize
		if end > len(rows) {
			end = len(rows)
		}
		selected = rows[start:end]
	case "selected":
		bare, typed := seedSelection(tokens)
		if len(bare) == 0 {
			return nil, fmt.Errorf("未勾选任何公司")
		}
		for _, row := range rows {
			if s.seedRowSelected(row, bare, typed) {
				selected = append(selected, row)
			}
		}
		if len(selected) == 0 {
			return nil, fmt.Errorf("勾选的 token 不在生产种子清单中")
		}
	}

	list, err := LoadSources(s.DB)
	if err != nil {
		return nil, fmt.Errorf("读取岗位源失败：%w", err)
	}
	index := sourceIndex(list)
	// OnlineBefore/After 只统计「种子公司在 job_sources 中已上线」的数量（与页面口径一致）。
	onlineBefore := 0
	for _, row := range rows {
		if src, ok := index[row.ATS+"|"+row.Token]; ok && src.Enabled {
			onlineBefore++
		}
	}

	result := &SeedLoadResult{Mode: mode, Page: page, Requested: len(selected),
		Invalid: invalid, TotalSeeds: len(rows), OnlineBefore: onlineBefore, Actor: actor}
	addedSources := make([]Source, 0, len(selected))
	for _, row := range selected {
		key := row.ATS + "|" + row.Token
		if _, exists := index[key]; exists {
			result.Skipped++
			continue
		}
		if len(list)+len(addedSources) >= maxJobSources {
			result.Limited++
			continue
		}
		src := Source{Type: row.ATS, Token: row.Token, Company: row.Name, Enabled: true, Note: seedSourceNote}
		addedSources = append(addedSources, src)
		index[key] = src
		result.Added++
	}
	result.OnlineAfter = onlineBefore + result.Added

	if result.Added > 0 {
		if err := saveSources(s.DB, append(list, addedSources...)); err != nil {
			return nil, fmt.Errorf("写入岗位源失败：%w", err)
		}
	}
	// 无论是否新增都记审计：页面「最近一次加载时间与操作人」以该审计为准。
	_ = RecordAudit(s.DB, actor, ActionSeedLoad, "jobs.seed:"+mode, nil, result)
	result.IngestQueued = len(addedSources)
	s.triggerSeedIngest(addedSources)
	return result, nil
}

// triggerSeedIngest 后台触发一次 ingest（只抓本次新加载的公司）。
// AsyncIngest 为空时走 8 路并发；测试可覆盖该钩子避免真实网络请求。
func (s *Service) triggerSeedIngest(sources []Source) {
	if len(sources) == 0 {
		return
	}
	cp := append([]Source(nil), sources...)
	if s.AsyncIngest != nil {
		s.AsyncIngest(cp)
		return
	}
	s.StartIngestSourcesAsync(cp, SeedIngestConcurrency)
}

// StartIngestSourcesAsync 后台抓取指定源（并发可控；失败由 Ingest 逐源隔离）。
func (s *Service) StartIngestSourcesAsync(sources []Source, concurrency int) {
	if len(sources) == 0 {
		return
	}
	cp := append([]Source(nil), sources...)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		_ = s.ingest(ctx, cp, concurrency)
	}()
}
