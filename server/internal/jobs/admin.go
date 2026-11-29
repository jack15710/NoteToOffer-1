package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Admin 侧：岗位源 / H-1B 别名 / 数据概览 / 岗位下架 / 审计。
// 所有写操作都写 admin_audit；数据量小，单事务即可。

const (
	ActionSourceUpsert    = "jobs_source_upsert"
	ActionSourceDelete    = "jobs_source_delete"
	ActionAliasUpsert     = "jobs_alias_upsert"
	ActionAliasDelete     = "jobs_alias_delete"
	ActionIngest          = "jobs_ingest"
	ActionH1BIngest       = "jobs_h1b_ingest"
	ActionJobDown         = "job_deactivate"
	ActionJobUp           = "job_activate"
	ActionVisaRefresh     = "jobs_visa_refresh"
	ActionRecommend       = "jobs_recommend_sources"
	ActionRecommendAuto   = "jobs_recommend_sources_auto"
	ActionDiscoveryConfig = "jobs_discovery_config_update"
	ActionDiscoveryTest   = "jobs_discovery_test"
	ActionDiscoverySearch = "jobs_discovery_search"
	ActionSeedLoad        = "jobs_seed_load"
)

type AuditEvent struct {
	Action    string          `json:"action"`
	Target    string          `json:"target"`
	Actor     string          `json:"actor,omitempty"`
	CreatedAt string          `json:"created_at"`
	Data      json.RawMessage `json:"data,omitempty"`
}

func RecordAudit(db *sql.DB, actor, action, target string, before, after any) error {
	if strings.TrimSpace(actor) == "" {
		actor = "admin"
	}
	bj, aj := "", ""
	if before != nil {
		if b, err := json.Marshal(before); err == nil {
			bj = string(b)
		}
	}
	if after != nil {
		if b, err := json.Marshal(after); err == nil {
			aj = string(b)
		}
	}
	_, err := db.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, action, target, bj, aj, time.Now().UTC().Format(time.RFC3339))
	return err
}

func LatestAudit(db *sql.DB, action string) (*AuditEvent, error) {
	var raw, target, actor, created string
	err := db.QueryRow(`SELECT COALESCE(after_json,''), target, admin_id, created_at FROM admin_audit
		WHERE action=? ORDER BY id DESC LIMIT 1`, action).Scan(&raw, &target, &actor, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ev := &AuditEvent{Action: action, Target: target, Actor: actor, CreatedAt: created}
	if strings.TrimSpace(raw) != "" {
		ev.Data = json.RawMessage(raw)
	}
	return ev, nil
}

/* ---------- sources ---------- */

type SourceView struct {
	Source
	Last *SourceReport `json:"last,omitempty"`
}

func (s *Service) ListSources() ([]Source, error) {
	return LoadSources(s.DB)
}

// UpsertSource 新增/编辑一个源（type+token 唯一）；enabled=false 即“停用”。
func (s *Service) UpsertSource(actor string, in Source) ([]Source, error) {
	in.Type = strings.ToLower(strings.TrimSpace(in.Type))
	in.Token = strings.TrimSpace(in.Token)
	in.Company = strings.TrimSpace(in.Company)
	in.Note = strings.TrimSpace(in.Note)
	if in.Type != SourceGreenhouse && in.Type != SourceLever {
		return nil, fmt.Errorf("type 只允许 greenhouse / lever")
	}
	if !validToken(in.Token) {
		return nil, fmt.Errorf("token 非法（A-Z a-z 0-9 _ -，最长 64）")
	}
	if in.Company == "" {
		in.Company = in.Token
	}
	if len([]rune(in.Company)) > 120 {
		return nil, fmt.Errorf("company 过长（≤120 字）")
	}
	if len([]rune(in.Note)) > 300 {
		return nil, fmt.Errorf("note 过长（≤300 字）")
	}
	list, err := LoadSources(s.DB)
	if err != nil {
		return nil, err
	}
	before := append([]Source(nil), list...)
	found := false
	for i := range list {
		if list[i].Type == in.Type && list[i].Token == in.Token {
			list[i] = in
			found = true
			break
		}
	}
	if !found {
		if len(list) >= 1000 {
			return nil, fmt.Errorf("岗位源最多 1000 个")
		}
		list = append(list, in)
	}
	if err := saveSources(s.DB, list); err != nil {
		return nil, err
	}
	_ = RecordAudit(s.DB, actor, ActionSourceUpsert, "jobs.sources:"+in.Type+"/"+in.Token, before, list)
	return list, nil
}

func (s *Service) DeleteSource(actor, typ, token string) ([]Source, error) {
	typ = strings.ToLower(strings.TrimSpace(typ))
	token = strings.TrimSpace(token)
	list, err := LoadSources(s.DB)
	if err != nil {
		return nil, err
	}
	before := append([]Source(nil), list...)
	out := make([]Source, 0, len(list))
	removed := false
	for _, src := range list {
		if src.Type == typ && src.Token == token {
			removed = true
			continue
		}
		out = append(out, src)
	}
	if !removed {
		return nil, fmt.Errorf("岗位源不存在")
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("至少保留一个岗位源；可用 enabled=false 停用")
	}
	if err := saveSources(s.DB, out); err != nil {
		return nil, err
	}
	_ = RecordAudit(s.DB, actor, ActionSourceDelete, "jobs.sources:"+typ+"/"+token, before, out)
	return out, nil
}

func saveSources(db *sql.DB, list []Source) error {
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := db.Exec(`UPDATE config_items SET value_json=?,updated_at=? WHERE key='jobs.sources'`, string(b), now)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_, err = db.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES('jobs.sources',?,?)`, string(b), now)
	}
	return err
}

/* ---------- H-1B 别名 ---------- */

func (s *Service) ListAliases() (map[string]string, error) {
	return LoadH1BAliases(s.DB)
}

func (s *Service) UpsertAlias(actor, atsName, h1bName string) (map[string]string, error) {
	atsName = strings.TrimSpace(atsName)
	h1bName = strings.TrimSpace(h1bName)
	if atsName == "" || h1bName == "" {
		return nil, fmt.Errorf("ATS 公司名与 H-1B 公司名都必填")
	}
	if len([]rune(atsName)) > 200 || len([]rune(h1bName)) > 300 {
		return nil, fmt.Errorf("公司名过长（ATS ≤200 字 / H-1B ≤300 字）")
	}
	if NormalizeEmployer(atsName) == "" || NormalizeEmployer(h1bName) == "" {
		return nil, fmt.Errorf("公司名归一化后为空，请检查输入")
	}
	aliases, err := LoadH1BAliases(s.DB)
	if err != nil {
		return nil, err
	}
	before := cloneMap(aliases)
	// 归一化后同名视为同一条，替换旧键，避免大小写重复。
	targetNorm := NormalizeEmployer(atsName)
	for k := range aliases {
		if NormalizeEmployer(k) == targetNorm {
			delete(aliases, k)
		}
	}
	if len(aliases) >= H1BAliasesMax {
		return nil, fmt.Errorf("别名最多 %d 条", H1BAliasesMax)
	}
	aliases[atsName] = h1bName
	if err := saveH1BAliases(s.DB, aliases); err != nil {
		return nil, err
	}
	_ = RecordAudit(s.DB, actor, ActionAliasUpsert, "jobs.h1b_aliases:"+atsName, before, aliases)
	_, _ = s.RefreshVisaSignals(context.Background()) // 别名保存后立即重算，下一次列表即可见
	return aliases, nil
}

func (s *Service) DeleteAlias(actor, atsName string) (map[string]string, error) {
	atsName = strings.TrimSpace(atsName)
	aliases, err := LoadH1BAliases(s.DB)
	if err != nil {
		return nil, err
	}
	before := cloneMap(aliases)
	removed := false
	for k := range aliases {
		if strings.EqualFold(strings.TrimSpace(k), atsName) {
			delete(aliases, k)
			removed = true
		}
	}
	if !removed {
		return nil, fmt.Errorf("别名不存在")
	}
	if err := saveH1BAliases(s.DB, aliases); err != nil {
		return nil, err
	}
	_ = RecordAudit(s.DB, actor, ActionAliasDelete, "jobs.h1b_aliases:"+atsName, before, aliases)
	_, _ = s.RefreshVisaSignals(context.Background())
	return aliases, nil
}

func cloneMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

/* ---------- 概览 ---------- */

type CompanyCount struct {
	Company string `json:"company"`
	Jobs    int    `json:"jobs"`
}

type Stats struct {
	ActiveJobs         int            `json:"active_jobs"`
	HistoryJobs        int            `json:"visa_history_jobs"`
	HistoryRatio       float64        `json:"h1b_history_ratio"`
	H1BRows            int            `json:"h1b_rows"`
	H1BEmployers       int            `json:"h1b_employers"`
	H1BFiscalYear      int            `json:"h1b_fiscal_year"`
	Sources            []SourceView   `json:"sources"`
	UnmatchedCompanies []CompanyCount `json:"unmatched_companies"`
	LastIngest         *AuditEvent    `json:"last_ingest,omitempty"`
	LastH1BIngest      *AuditEvent    `json:"last_h1b_ingest,omitempty"`
	GeneratedAt        string         `json:"generated_at"`
}

func (s *Service) Stats(ctx context.Context) (*Stats, error) {
	st := &Stats{GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Sources: []SourceView{}, UnmatchedCompanies: []CompanyCount{}}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM job_postings WHERE active=1`).Scan(&st.ActiveJobs); err != nil {
		return nil, err
	}
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM job_postings WHERE active=1 AND visa_signal='history'`).Scan(&st.HistoryJobs); err != nil {
		return nil, err
	}
	if st.ActiveJobs > 0 {
		st.HistoryRatio = float64(st.HistoryJobs) / float64(st.ActiveJobs) * 100
	}
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM h1b_employers`).Scan(&st.H1BRows)
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(DISTINCT normalized_name) FROM h1b_employers`).Scan(&st.H1BEmployers)
	_ = s.DB.QueryRowContext(ctx, `SELECT COALESCE(MAX(fiscal_year),0) FROM h1b_employers`).Scan(&st.H1BFiscalYear)

	sources, _ := LoadSources(s.DB)
	last, _ := LatestAudit(s.DB, ActionIngest)
	lastH1B, _ := LatestAudit(s.DB, ActionH1BIngest)
	st.LastIngest = last
	st.LastH1BIngest = lastH1B
	lastByKey := map[string]SourceReport{}
	if last != nil && len(last.Data) > 0 {
		var rep IngestReport
		if json.Unmarshal(last.Data, &rep) == nil {
			for _, sr := range rep.Sources {
				lastByKey[sr.Type+"|"+sr.Token] = sr
			}
		}
	}
	for _, src := range sources {
		sv := SourceView{Source: src}
		if sr, ok := lastByKey[src.Type+"|"+src.Token]; ok {
			cp := sr
			sv.Last = &cp
		}
		st.Sources = append(st.Sources, sv)
	}

	// 未匹配公司 Top：先按活跃岗位数取公司，再逐公司查 H-1B（默认 9 家，量很小）。
	rows, err := s.DB.QueryContext(ctx, `SELECT company, COUNT(*) c FROM job_postings WHERE active=1
		GROUP BY company ORDER BY c DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	type cc struct {
		company string
		n       int
	}
	var companies []cc
	for rows.Next() {
		var c string
		var n int
		if rows.Scan(&c, &n) == nil {
			companies = append(companies, cc{c, n})
		}
	}
	rows.Close()
	aliases, _ := LoadH1BAliases(s.DB)
	for _, c := range companies {
		if s.lookupH1B(c.company, aliases).Signal == "history" {
			continue
		}
		st.UnmatchedCompanies = append(st.UnmatchedCompanies, CompanyCount{Company: c.company, Jobs: c.n})
	}
	sort.Slice(st.UnmatchedCompanies, func(i, j int) bool {
		if st.UnmatchedCompanies[i].Jobs != st.UnmatchedCompanies[j].Jobs {
			return st.UnmatchedCompanies[i].Jobs > st.UnmatchedCompanies[j].Jobs
		}
		return st.UnmatchedCompanies[i].Company < st.UnmatchedCompanies[j].Company
	})
	if len(st.UnmatchedCompanies) > 10 {
		st.UnmatchedCompanies = st.UnmatchedCompanies[:10]
	}
	return st, nil
}

/* ---------- 后台岗位列表 / 下架 ---------- */

type AdminFilter struct {
	Q      string
	Active *bool
	Limit  int
	Offset int
}

type AdminJob struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Company      string `json:"company"`
	Source       string `json:"source"`
	Location     string `json:"location"`
	Remote       bool   `json:"remote"`
	URL          string `json:"url"`
	PostedAt     string `json:"posted_at"`
	FetchedAt    string `json:"fetched_at"`
	Active       bool   `json:"active"`
	VisaSignal   string `json:"visa_signal"`
	H1BApprovals int    `json:"h1b_approvals"`
	H1BFY        int    `json:"h1b_fy"`
}

type AdminJobPage struct {
	Items  []AdminJob `json:"items"`
	Total  int        `json:"total"`
	Limit  int        `json:"limit"`
	Offset int        `json:"offset"`
}

func (s *Service) AdminList(ctx context.Context, f AdminFilter) (*AdminJobPage, error) {
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	where := []string{"1=1"}
	var args []any
	if q := strings.TrimSpace(f.Q); q != "" {
		like := "%" + strings.ToLower(q) + "%"
		where = append(where, `(lower(title) LIKE ? OR lower(company) LIKE ?)`)
		args = append(args, like, like)
	}
	if f.Active != nil {
		where = append(where, "active=?")
		if *f.Active {
			args = append(args, 1)
		} else {
			args = append(args, 0)
		}
	}
	whereSQL := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM job_postings WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, err
	}
	qargs := append(append([]any{}, args...), limit, f.Offset)
	rows, err := s.DB.QueryContext(ctx, `SELECT id,title,company,source,location,remote,url,posted_at,fetched_at,active,visa_signal
		FROM job_postings WHERE `+whereSQL+` ORDER BY active DESC, COALESCE(NULLIF(posted_at,''),fetched_at) DESC, id ASC
		LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AdminJob, 0, limit)
	for rows.Next() {
		var it AdminJob
		var remote, active int
		if err := rows.Scan(&it.ID, &it.Title, &it.Company, &it.Source, &it.Location, &remote, &it.URL,
			&it.PostedAt, &it.FetchedAt, &active, &it.VisaSignal); err != nil {
			return nil, err
		}
		it.Remote = remote == 1
		it.Active = active == 1
		if it.VisaSignal == "history" {
			h := s.LookupH1B(it.Company)
			it.H1BApprovals = h.Approvals
			it.H1BFY = h.FiscalYear
		}
		out = append(out, it)
	}
	return &AdminJobPage{Items: out, Total: total, Limit: limit, Offset: f.Offset}, rows.Err()
}

// SetJobActive 后台下架/恢复单条岗位（软 active，不删除历史）。
func (s *Service) SetJobActive(actor, jobID string, active bool) error {
	var before int
	if err := s.DB.QueryRow(`SELECT active FROM job_postings WHERE id=?`, jobID).Scan(&before); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if _, err := s.DB.Exec(`UPDATE job_postings SET active=? WHERE id=?`, boolInt(active), jobID); err != nil {
		return err
	}
	action := ActionJobDown
	if active {
		action = ActionJobUp
	}
	_ = RecordAudit(s.DB, actor, action, "job:"+jobID, map[string]any{"active": before == 1}, map[string]any{"active": active})
	return nil
}

// AutoRecommendConfig 读 jobs.auto_recommend_enabled / jobs.auto_recommend_min_sources。
// 缺省 false / 6；min 钳制 1–20。
func AutoRecommendConfig(db *sql.DB) (bool, int) {
	read := func(key string) (string, bool) {
		var raw string
		if err := db.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, key).Scan(&raw); err != nil {
			return "", false
		}
		return raw, true
	}
	enabled := false
	if raw, ok := read("jobs.auto_recommend_enabled"); ok {
		_ = json.Unmarshal([]byte(raw), &enabled)
	}
	min := 6
	if raw, ok := read("jobs.auto_recommend_min_sources"); ok {
		var n int
		if json.Unmarshal([]byte(raw), &n) == nil && n > 0 {
			min = n
		}
	}
	if min < 1 {
		min = 1
	}
	if min > 20 {
		min = 20
	}
	return enabled, min
}
