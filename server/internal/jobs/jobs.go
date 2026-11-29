// Package jobs — 岗位发现 MVP（r21）。
//
// 数据来源只允许公司公开 ATS 公共 API：
//   - Greenhouse: https://boards-api.greenhouse.io/v1/boards/{token}/jobs?content=true
//   - Lever:      https://api.lever.co/v0/postings/{token}?mode=json
//
// 纪律（与产品红线一致）：
//   - 只保存公开职位 URL / 标题 / 公司 / 地点 / 公开 JD 正文；不存申请人、不做自动投递、
//     不抓 LinkedIn/Indeed、不代理申请。
//   - visa_signal 固定 unknown：未接入公开 LCA 数据，不判断/编造 sponsor。
//   - 匹配使用确定性关键词（title/description/skills + 简历技能），不调用 LLM。
//   - 同一 (source, source_job_id) 唯一；重复 ingest 只更新、不新增行。
package jobs

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"pivotpath/server/internal/cfgval"
	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/llm"
)

const (
	SourceGreenhouse = "greenhouse"
	SourceLever      = "lever"

	// DefaultLimit / MaxLimit 列表分页（上限 50，避免一次拉全量 JD）。
	DefaultLimit = 20
	MaxLimit     = 50

	// IngestTimeout 单次 ingest 的总预算（handler 也按此设置 context）。
	IngestTimeout = 180 * time.Second

	// maxDescription 入库 JD 正文字符上限（公开 JD；防止异常大页面拖垮 DB/列表）。
	maxDescription = 24000
)

var (
	ErrNotFound  = errors.New("job not found")
	ErrBadCursor = errors.New("invalid cursor")
	ErrBadSource = errors.New("invalid job sources")
)

// Source 一个公司 board。type=greenhouse|lever；token 是公开 board token。
type Source struct {
	Type    string `json:"type"`
	Token   string `json:"token"`
	Company string `json:"company"`
	Enabled bool   `json:"enabled"`
	Note    string `json:"note,omitempty"`
	// LLM 自动推荐来源的验证留痕（人工配置的源为空）。
	Origin              string `json:"source,omitempty"` // llm_recommended
	VerifiedJobCount    int    `json:"verified_job_count,omitempty"`
	VerifiedAt          string `json:"verified_at,omitempty"`
	CompanyMismatchWarn string `json:"company_mismatch_warning,omitempty"`
}

// UnmarshalJSON enabled 缺省为 true（运营在后台只写 type/token/company 也能用）。
func (s *Source) UnmarshalJSON(b []byte) error {
	var raw struct {
		Type                string `json:"type"`
		Token               string `json:"token"`
		Company             string `json:"company"`
		Enabled             *bool  `json:"enabled"`
		Note                string `json:"note"`
		Origin              string `json:"source"`
		VerifiedJobCount    int    `json:"verified_job_count"`
		VerifiedAt          string `json:"verified_at"`
		CompanyMismatchWarn string `json:"company_mismatch_warning"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	s.Type = strings.ToLower(strings.TrimSpace(raw.Type))
	s.Token = strings.TrimSpace(raw.Token)
	s.Company = strings.TrimSpace(raw.Company)
	s.Note = strings.TrimSpace(raw.Note)
	s.Origin = strings.TrimSpace(raw.Origin)
	s.VerifiedJobCount = raw.VerifiedJobCount
	s.VerifiedAt = strings.TrimSpace(raw.VerifiedAt)
	s.CompanyMismatchWarn = strings.TrimSpace(raw.CompanyMismatchWarn)
	s.Enabled = true
	if raw.Enabled != nil {
		s.Enabled = *raw.Enabled
	}
	return nil
}

// Service 岗位池（DB + 两个公开 ATS 客户端）。
type Service struct {
	DB     *sql.DB
	Client *http.Client

	// 仅测试可覆盖；生产固定官方域名。
	GreenhouseBase string
	LeverBase      string
	H1BCSVURL      string
	// H1BBatchSize 多值 INSERT 的批大小；SQLite 受 999 参数限制，Postgres 可更大。
	H1BBatchSize int

	Now func() time.Time

	// LLM 岗位源推荐（r21）；由 httpapi.New 注入 *llm.Manager，单测可替换为 fake。
	LLM LLMClient

	// SeedFile 内置公司种子文件（r72；httpapi 注入 config/jobs/seed_companies.json）。
	SeedFile string

	// VariantGen 岗位变体生成钩子（r72；httpapi 注入 resume 适配器）。
	VariantGen VariantGenerator

	// CatalogSeedFile 岗位库瘦身种子（空库启动自动导入）。
	CatalogSeedFile string
	// SeedFullFile 生产种子清单（r75；默认取 SeedFile 同目录的 seed_companies.full.json）。
	SeedFullFile string
	// AsyncIngest 加载种子后的后台抓取入口；仅测试可覆盖（nil → 8 路并发 ingest）。
	AsyncIngest func(sources []Source)
}

// LLMClient 与 resume.LLMClient 同签名（jobs 不依赖 resume，避免包循环）。
type LLMClient interface {
	CompleteText(ctx context.Context, accountID, slot, system, user string, maxTokens int, temperature float64) (llm.Resp, error)
}

func New(db *sql.DB) *Service {
	batch := 90
	if strings.EqualFold(strings.TrimSpace(os.Getenv("DB_DRIVER")), "postgres") {
		batch = 500
	}
	return &Service{
		DB:             db,
		Client:         &http.Client{Timeout: 60 * time.Second},
		GreenhouseBase: "https://boards-api.greenhouse.io",
		LeverBase:      "https://api.lever.co",
		H1BCSVURL:      H1BCSVURLDefault,
		H1BBatchSize:   batch,
		Now:            func() time.Time { return time.Now().UTC() },
	}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}

// LoadSources 读 config_items.jobs.sources（JSON 字符串；兼容直接存数组）。
// 键缺失 → 内置默认；JSON/条目非法 → ErrBadSource（不静默用默认，避免运营以为改了却没生效）。
func LoadSources(db *sql.DB) ([]Source, error) {
	var raw string
	err := db.QueryRow(`SELECT value_json FROM config_items WHERE key='jobs.sources'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		raw = configcatalog.JobsSourcesDefault
	} else if err != nil {
		return nil, err
	}
	// 常规形态是 JSON 字符串（value_json = "[{...}]"）；兼容直接数组。
	var encoded string
	if json.Unmarshal([]byte(raw), &encoded) == nil {
		raw = encoded
	}
	var list []Source
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil, fmt.Errorf("%w: jobs.sources 必须是 JSON 数组: %v", ErrBadSource, err)
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("%w: jobs.sources 为空（至少配置一个公司源）", ErrBadSource)
	}
	seen := map[string]bool{}
	out := make([]Source, 0, len(list))
	for _, src := range list {
		if src.Type == "" || src.Token == "" {
			return nil, fmt.Errorf("%w: 每个源必须包含 type/token", ErrBadSource)
		}
		if src.Type != SourceGreenhouse && src.Type != SourceLever {
			return nil, fmt.Errorf("%w: 不支持的源类型 %q（只允许 greenhouse / lever）", ErrBadSource, src.Type)
		}
		if !validToken(src.Token) {
			return nil, fmt.Errorf("%w: token %q 非法（只允许 A-Z a-z 0-9 _ -，最长 64）", ErrBadSource, src.Token)
		}
		if src.Company == "" {
			src.Company = src.Token
		}
		key := src.Type + ":" + src.Token
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, src)
	}
	return out, nil
}

func validToken(tok string) bool {
	if tok == "" || len(tok) > 64 {
		return false
	}
	for _, r := range tok {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

/* ---------- ingest ---------- */

type Posting struct {
	Source      string
	SourceJobID string
	Company     string
	Title       string
	Location    string
	Remote      bool
	URL         string
	Description string
	PostedAt    string
	Skills      []string
	DedupeHash  string
}

type SourceReport struct {
	Type        string `json:"type"`
	Token       string `json:"token"`
	Company     string `json:"company"`
	Enabled     bool   `json:"enabled"`
	At          string `json:"at"`
	Status      string `json:"status"` // ok | disabled | error
	Fetched     int    `json:"fetched"`
	Inserted    int    `json:"inserted"`
	Updated     int    `json:"updated"`
	Skipped     int    `json:"skipped"`
	Deactivated int    `json:"deactivated"`
	Active      int    `json:"active"`
	DurationMS  int64  `json:"duration_ms"`
	Error       string `json:"error,omitempty"`
}

type IngestReport struct {
	Sources       []SourceReport `json:"sources"`
	TotalFetched  int            `json:"total_fetched"`
	Inserted      int            `json:"inserted"`
	Updated       int            `json:"updated"`
	Skipped       int            `json:"skipped"`
	Deactivated   int            `json:"deactivated"`
	DurationMS    int64          `json:"duration_ms"`
	VisaUpdated   int            `json:"visa_signals_updated"`
	FetchedAt     string         `json:"fetched_at"`
	Note          string         `json:"note"`
	EnabledSource int            `json:"enabled_sources"`
}

type fetchResult struct {
	src      Source
	postings []Posting
	fetched  int
	err      error
	dur      time.Duration
}

// Ingest 按源并发拉取、解析、去重后逐源事务 upsert；单源失败不影响其它源。
// ctx 一般由 handler 设置 90s 预算；本方法自身不再放大超时。
func (s *Service) Ingest(ctx context.Context, sources []Source) *IngestReport {
	return s.ingest(ctx, sources, 0)
}

// ingest 是 Ingest 的实现；concurrency<=0 时读 jobs.ingest_concurrency（默认 8）。
// 生产种子加载走 StartIngestSourcesAsync(…, 8)，显式固定 8 路并发。
func (s *Service) ingest(ctx context.Context, sources []Source, concurrency int) *IngestReport {
	start := s.now()
	rep := &IngestReport{FetchedAt: start.Format(time.RFC3339),
		Note: "只抓取公司公开 ATS 公共职位页；不抓 LinkedIn/Indeed，不代理投递；visa_signal 固定 unknown。"}
	enabled := make([]Source, 0, len(sources))
	for _, src := range sources {
		if src.Enabled {
			enabled = append(enabled, src)
		} else {
			rep.Sources = append(rep.Sources, SourceReport{Type: src.Type, Token: src.Token,
				Company: src.Company, Enabled: false, At: rep.FetchedAt, Status: "disabled"})
		}
	}
	rep.EnabledSource = len(enabled)
	if len(enabled) == 0 {
		rep.DurationMS = s.now().Sub(start).Milliseconds()
		return rep
	}

	// 并发拉取：默认 8 并（jobs.ingest_concurrency），单家 15s 超时，失败隔离。
	conc := concurrency
	if conc <= 0 {
		conc = LoadSettings(s.DB).IngestConcurrency
	}
	if conc <= 0 {
		conc = 8
	}
	if conc > 32 {
		conc = 32
	}
	results := make([]fetchResult, len(enabled))
	sem := make(chan struct{}, conc)
	var wg sync.WaitGroup
	for i, src := range enabled {
		wg.Add(1)
		go func(i int, src Source) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			subCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			t0 := s.now()
			postings, fetched, err := s.fetch(subCtx, src)
			results[i] = fetchResult{src: src, postings: postings, fetched: fetched, err: err, dur: s.now().Sub(t0)}
		}(i, src)
	}
	wg.Wait()

	// 按配置顺序写库（SQLite 单写者；避免并发写锁）。
	for i := range results {
		r := results[i]
		sr := SourceReport{Type: r.src.Type, Token: r.src.Token, Company: r.src.Company,
			Enabled: true, At: rep.FetchedAt, Fetched: r.fetched, DurationMS: r.dur.Milliseconds()}
		if r.err != nil {
			sr.Status = "error"
			sr.Error = r.err.Error()
			s.recordSourceFailure(r.src, r.err)
			rep.Sources = append(rep.Sources, sr)
			continue
		}
		ins, upd, skip, deact, active, werr := s.storePostings(ctx, r.src, r.postings)
		if werr == nil {
			s.tagPostings(ctx, r.postings)
		}
		sr.Inserted, sr.Updated, sr.Skipped, sr.Deactivated, sr.Active = ins, upd, skip, deact, active
		if werr != nil {
			sr.Status = "error"
			sr.Error = "写库失败: " + werr.Error()
		} else {
			sr.Status = "ok"
		}
		rep.Sources = append(rep.Sources, sr)
	}
	rep.TotalFetched = 0
	for _, sr := range rep.Sources {
		rep.TotalFetched += sr.Fetched
		rep.Inserted += sr.Inserted
		rep.Updated += sr.Updated
		rep.Skipped += sr.Skipped
		rep.Deactivated += sr.Deactivated
	}
	if ctx.Err() == nil {
		if n, err := s.RefreshVisaSignals(ctx); err == nil {
			rep.VisaUpdated = n
		}
	}
	rep.DurationMS = s.now().Sub(start).Milliseconds()
	// r72：整体统计落 job_runs（运维可观测；失败不阻塞返回）。
	if stats, jerr := json.Marshal(rep); jerr == nil {
		now := s.now().UTC()
		_, _ = s.DB.Exec(`INSERT INTO job_runs(job,date,status,error,started_at,finished_at)
			VALUES('jobs_ingest',?,'ok',?,?,?)`, now.Format("2006-01-02"), string(stats),
			start.UTC().Format(time.RFC3339), now.Format(time.RFC3339))
	}
	return rep
}

// storePostings 单源事务：先把该源旧行置 inactive，再 upsert 本次抓到的岗位；
// 未再出现的岗位自然保持 inactive（下线职位不删历史，仍可按 id 读取详情）。
func (s *Service) storePostings(ctx context.Context, src Source, postings []Posting) (inserted, updated, skipped, deactivated, active int, err error) {
	// 批内按 source_job_id 去重（API 偶尔重复；保留第一条）。
	seen := map[string]bool{}
	clean := make([]Posting, 0, len(postings))
	for _, p := range postings {
		if seen[p.SourceJobID] {
			skipped++
			continue
		}
		seen[p.SourceJobID] = true
		clean = append(clean, p)
	}

	// 记录旧 active 集合，用于报告「本次下线」数量。
	// 同一 ATS 类型可能配置多个 board（如 7 家 Greenhouse）；下线只作用当前 company/board，
	// 不能把同类型其它公司的岗位一起置 inactive。
	oldActive := map[string]bool{}
	rows, qerr := s.DB.QueryContext(ctx, `SELECT source_job_id FROM job_postings WHERE source=? AND company=? AND active=1`,
		src.Type, src.Company)
	if qerr != nil {
		return 0, 0, skipped, 0, 0, qerr
	}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			oldActive[id] = true
		}
	}
	rows.Close()

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, skipped, 0, 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	// r72：不再一次抓取就全量下架；未出现只保持原状态，连续 stale_days 后才 active=0。
	now := s.now().UTC().Format(time.RFC3339)
	for _, p := range clean {
		var existing string
		qerr := tx.QueryRowContext(ctx, `SELECT id FROM job_postings WHERE source=? AND source_job_id=?`,
			p.Source, p.SourceJobID).Scan(&existing)
		switch {
		case qerr == nil:
			_, err = tx.ExecContext(ctx, `UPDATE job_postings SET company=?, title=?, location=?, remote=?, url=?,
				description=?, posted_at=?, fetched_at=?, last_seen_at=?, active=1, dedupe_hash=?, skills_json=?, visa_signal='unknown'
				WHERE id=?`,
				p.Company, p.Title, p.Location, boolInt(p.Remote), p.URL, p.Description, p.PostedAt,
				now, now, p.DedupeHash, mustSkillsJSON(p.Skills), existing)
			if err != nil {
				return inserted, updated, skipped, 0, 0, err
			}
			updated++
		case errors.Is(qerr, sql.ErrNoRows):
			_, err = tx.ExecContext(ctx, `INSERT INTO job_postings(id,source,source_job_id,company,title,location,remote,url,
				description,posted_at,fetched_at,last_seen_at,active,dedupe_hash,skills_json,visa_signal,created_at,is_us)
				VALUES(?,?,?,?,?,?,?,?,?,?,?,?,1,?,?,'unknown',?,?)`,
				jobID(p.Source, p.SourceJobID), p.Source, p.SourceJobID, p.Company, p.Title, p.Location,
				boolInt(p.Remote), p.URL, p.Description, p.PostedAt, now, now, p.DedupeHash, mustSkillsJSON(p.Skills), now, boolInt(isUSLocation(p.Location)))
			if err != nil {
				return inserted, updated, skipped, 0, 0, err
			}
			inserted++
		default:
			err = qerr
			return inserted, updated, skipped, 0, 0, err
		}
	}
	if err = tx.Commit(); err != nil {
		return inserted, updated, skipped, 0, 0, err
	}
	// r72：连续 stale_days 天未出现才下架（默认 3）。
	staleDays := cfgval.Int(s.DB, "jobs.stale_days", 3)
	if staleDays <= 0 {
		staleDays = 3
	}
	cutoff := s.now().UTC().Add(-time.Duration(staleDays) * 24 * time.Hour).Format(time.RFC3339)
	res, derr := s.DB.ExecContext(ctx, `UPDATE job_postings SET active=0
		WHERE source=? AND company=? AND active=1 AND COALESCE(NULLIF(last_seen_at,''),fetched_at) < ?`,
		src.Type, src.Company, cutoff)
	if derr == nil {
		if n, _ := res.RowsAffected(); n > 0 {
			deactivated = int(n)
		}
	}
	// 旧报告口径：本次未出现但尚未到 stale_days 的不计入 deactivated（由上面的实际下架数决定）。
	_ = oldActive
	_ = seen
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM job_postings WHERE source=? AND company=? AND active=1`,
		src.Type, src.Company).Scan(&active)
	return inserted, updated, skipped, deactivated, active, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func jobID(source, sourceJobID string) string {
	sum := sha256.Sum256([]byte(source + "|" + sourceJobID))
	return "job_" + hex.EncodeToString(sum[:])[:16]
}

// dedupeHash 用于跨源同岗排查：公司|标题|地点|源|源岗位 id。
// 唯一键仍是 (source, source_job_id)；dedupe_hash 只建索引，避免把同一公司不同团队的同名岗位误合并。
func dedupeHash(p Posting) string {
	norm := func(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }
	sum := sha256.Sum256([]byte(strings.Join([]string{
		norm(p.Company), norm(p.Title), norm(p.Location), p.Source, p.SourceJobID,
	}, "|")))
	return hex.EncodeToString(sum[:])[:16]
}

func mustSkillsJSON(skills []string) string {
	if skills == nil {
		skills = []string{}
	}
	b, err := json.Marshal(skills)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func parseSkillsJSON(raw string) []string {
	var out []string
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	clean := out[:0]
	for _, s := range out {
		s = strings.TrimSpace(s)
		if s != "" {
			clean = append(clean, s)
		}
	}
	return clean
}

// normalizePosting 统一清洗：空标题/空 URL 丢弃；地点/标题去多余空白；JD 截断。
func normalizePosting(p Posting) (Posting, bool) {
	p.Title = strings.Join(strings.Fields(p.Title), " ")
	p.Company = strings.Join(strings.Fields(p.Company), " ")
	p.Location = strings.Join(strings.Fields(p.Location), " ")
	p.URL = strings.TrimSpace(p.URL)
	if p.Title == "" || p.URL == "" {
		return p, false
	}
	if !strings.HasPrefix(p.URL, "https://") && !strings.HasPrefix(p.URL, "http://") {
		return p, false
	}
	if len(p.Title) > 300 {
		p.Title = p.Title[:300]
	}
	if len(p.Company) > 200 {
		p.Company = p.Company[:200]
	}
	if len(p.Location) > 500 {
		p.Location = p.Location[:500]
	}
	if len(p.Description) > maxDescription {
		p.Description = strings.TrimSpace(p.Description[:maxDescription]) + "\n[truncated]"
	}
	p.Description = strings.TrimSpace(p.Description)
	p.PostedAt = normalizeTime(p.PostedAt)
	p.DedupeHash = dedupeHash(p)
	p.Skills = ExtractSkills(p.Title + "\n" + truncateRunes(p.Description, 12000))
	return p, true
}

func normalizeTime(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05-0700", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return ""
}

func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// StartDailyIngest r72：进程内每日抓取（load sources → ingest → stale sweep）。
// 失败不影响进程；测试不启动。生产 main 调用一次。
func (s *Service) StartDailyIngest() {
	go func() {
		t := time.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			ctx, cancel := context.WithTimeout(context.Background(), IngestTimeout)
			if sources, err := LoadSources(s.DB); err == nil {
				_ = s.Ingest(ctx, sources)
			}
			_, _ = s.MarkStale(3)
			cancel()
			<-t.C
		}
	}()
}
