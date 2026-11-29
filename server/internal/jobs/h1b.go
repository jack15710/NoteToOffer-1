package jobs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// H-1B 历史数据（USCIS H-1B Employer Data Hub，FY2023 公开 CSV）。
//
// 口径纪律：
//   - 只展示公开历史获批数（Initial + Continuing），不推断未来是否 sponsor、不标 "no_sponsor"；
//   - 公司名归一化后匹配（去 Inc/LLC/Corp/Ltd/Co/Group/…、大小写/标点/空格归一、DBA 取后段）；
//   - 手动别名存 config_items.jobs.h1b_aliases（JSON 对象），用于修正归一化仍对不上的公司；
//   - 未命中 → unknown（不是“不 sponsor”）。

const (
	H1BCSVURLDefault = "https://www.uscis.gov/sites/default/files/document/data/h1b_datahubexport-2023.csv"
	H1BAliasesKey    = "jobs.h1b_aliases"
	H1BAliasesMax    = 200
)

type H1BMatch struct {
	Signal     string `json:"visa_signal"` // history | unknown
	Approvals  int    `json:"h1b_approvals"`
	FiscalYear int    `json:"h1b_fy"`
	Employer   string `json:"h1b_employer,omitempty"`
	Note       string `json:"h1b_note"`
}

type H1BReport struct {
	SourceURL   string `json:"source_url"`
	Rows        int    `json:"rows"`
	Parsed      int    `json:"parsed"`
	Skipped     int    `json:"skipped"`
	Employers   int    `json:"employers"`
	Imported    int    `json:"imported"`
	VisaUpdated int    `json:"visa_signals_updated"`
	FiscalYears []int  `json:"fiscal_years"`
	DurationMS  int64  `json:"duration_ms"`
	Note        string `json:"note"`
}

// legalSuffixes 只从末尾连续剥离；不剥离中间的 CO/GROUP 等真实词。
var legalSuffixes = map[string]bool{
	"INC": true, "INCORPORATED": true, "LLC": true, "L L C": true, "CORP": true,
	"CORPORATION": true, "LTD": true, "LIMITED": true, "CO": true, "COMPANY": true,
	"GROUP": true, "HOLDINGS": true, "HOLDING": true, "LP": true, "LLP": true,
	"PLC": true, "PBC": true, "GMBH": true, "AG": true, "SA": true, "BV": true,
	"NV": true, "PTY": true, "LABS": true, "LAB": true, "USA": true, "US": true,
	"U S A": true, "UNITED STATES": true, "AMERICAS": true,
}

// NormalizeEmployer 公司名归一化（ATS 公司名与 USCIS Employer 用同一函数）。
//
//	STRIPE, INC.                    -> STRIPE
//	Spotify USA Inc                 -> SPOTIFY
//	Notion Labs Inc                 -> NOTION
//	GOBRANDS INC DBA GOPUFF         -> GOPUFF
//	AMAZON.COM SERVICES LLC         -> AMAZON COM SERVICES
func NormalizeEmployer(name string) string {
	s := strings.ToUpper(strings.TrimSpace(name))
	if s == "" {
		return ""
	}
	repl := strings.NewReplacer(
		"&", " AND ", ".", " ", ",", " ", "'", "", "’", "", "`", "",
		"-", " ", "_", " ", "/", " ", "\\", " ", "(", " ", ")", " ", "[", " ", "]", " ",
		"{", " ", "}", " ", ":", " ", ";", " ", "\"", " ", "|", " ", "+", " ", "*", " ", "#", " ",
	)
	s = repl.Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	// DBA：取“doing business as”后面的对外名称（如 GOBRANDS INC DBA GOPUFF -> GOPUFF）。
	if i := strings.LastIndex(s, " DBA "); i >= 0 {
		s = strings.TrimSpace(s[i+5:])
	}
	if strings.HasPrefix(s, "THE ") {
		s = strings.TrimSpace(s[4:])
	}
	tokens := strings.Fields(s)
	for len(tokens) > 0 && legalSuffixes[tokens[len(tokens)-1]] {
		tokens = tokens[:len(tokens)-1]
	}
	return strings.Join(tokens, " ")
}

// builtinH1BAliases 常见 ATS 简称 → USCIS 归一化名（可被 config_items.jobs.h1b_aliases 覆盖/补充）。
var builtinH1BAliases = map[string][]string{
	"AMAZON":    {"AMAZON COM SERVICES", "AMAZON WEB SERVICES", "AMAZON COM"},
	"AWS":       {"AMAZON WEB SERVICES"},
	"FACEBOOK":  {"META PLATFORMS"},
	"META":      {"META PLATFORMS"},
	"GOOGLE":    {"GOOGLE"},
	"MICROSOFT": {"MICROSOFT"},
	"STRIPE":    {"STRIPE"},
	"SPOTIFY":   {"SPOTIFY"},
	"NOTION":    {"NOTION"},
	"GOPUFF":    {"GOPUFF"},
}

func unknownH1B() H1BMatch {
	return H1BMatch{Signal: "unknown", Note: "未匹配到公开 H-1B 历史获批记录；不代表不 sponsor。"}
}

func historyH1B(display string, fy, approvals int) H1BMatch {
	note := fmt.Sprintf("公开 H-1B 历史获批记录：%s · FY%d 共 %d 件（Initial + Continuing）；历史获批记录，不代表保证 sponsor。",
		display, fy, approvals)
	return H1BMatch{Signal: "history", Approvals: approvals, FiscalYear: fy, Employer: display, Note: note}
}

// LookupH1B 按公司名查公开 H-1B 历史；未命中永远 unknown（绝不返回 no_sponsor）。
func (s *Service) LookupH1B(company string) H1BMatch {
	aliases, _ := LoadH1BAliases(s.DB)
	return s.lookupH1B(company, aliases)
}

func (s *Service) lookupH1B(company string, aliases map[string]string) H1BMatch {
	norm := NormalizeEmployer(company)
	if norm == "" {
		return unknownH1B()
	}
	candidates := make([]string, 0, 4)
	add := func(v string) {
		v = NormalizeEmployer(v)
		if v == "" {
			return
		}
		for _, old := range candidates {
			if old == v {
				return
			}
		}
		candidates = append(candidates, v)
	}
	add(norm)
	for k, v := range aliases {
		if NormalizeEmployer(k) == norm {
			add(v)
		}
	}
	for _, v := range builtinH1BAliases[norm] {
		add(v)
	}
	for _, cand := range candidates {
		if m, ok := s.queryH1B(cand); ok {
			return m
		}
	}
	return unknownH1B()
}

// queryH1B 同一 employer 可能按州/城市多行；SUM 全州获批，取该雇主最近 FY。
func (s *Service) queryH1B(normalized string) (H1BMatch, bool) {
	var fy, initial, continuing int
	var display string
	err := s.DB.QueryRow(`SELECT fiscal_year, COALESCE(MAX(display_name),''),
		COALESCE(SUM(initial_approval),0), COALESCE(SUM(continuing_approval),0)
		FROM h1b_employers WHERE normalized_name=?
		GROUP BY fiscal_year ORDER BY fiscal_year DESC LIMIT 1`, normalized).
		Scan(&fy, &display, &initial, &continuing)
	if err != nil {
		return H1BMatch{}, false
	}
	return historyH1B(display, fy, initial+continuing), true
}

/* ---------- 别名 config ---------- */

// LoadH1BAliases 读 config_items.jobs.h1b_aliases（JSON 对象：ATS 公司名 → USCIS Employer）。
func LoadH1BAliases(db *sql.DB) (map[string]string, error) {
	var raw string
	err := db.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, H1BAliasesKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var encoded string
	if json.Unmarshal([]byte(raw), &encoded) == nil {
		raw = encoded
	}
	out := map[string]string{}
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "null" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, fmt.Errorf("jobs.h1b_aliases 必须是 JSON 对象: %w", err)
	}
	return out, nil
}

func saveH1BAliases(db *sql.DB, aliases map[string]string) error {
	b, err := json.Marshal(aliases)
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := db.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(b), now, H1BAliasesKey)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_, err = db.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES(?,?,?)`,
			H1BAliasesKey, string(b), now)
	}
	return err
}

/* ---------- ingest ---------- */

type h1bAgg struct {
	norm         string
	display      string
	fy           int
	state        string
	city         string
	initial      int
	continuing   int
	raw          map[string]string
	bestApproval int
}

// IngestH1B 下载/解析 USCIS 公开 CSV，按 (normalized_name, fiscal_year, state, city) 聚合后
// 按 fiscal_year 整体替换（幂等；重复导入不会翻倍）。
func (s *Service) IngestH1B(ctx context.Context, csvURL string) (*H1BReport, error) {
	start := s.now()
	if strings.TrimSpace(csvURL) == "" {
		csvURL = s.H1BCSVURL
	}
	if strings.TrimSpace(csvURL) == "" {
		csvURL = H1BCSVURLDefault
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, csvURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "PivotPath/7.1 job-discovery (public USCIS data)")
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载 USCIS CSV 失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil, fmt.Errorf("USCIS CSV 返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 USCIS CSV 失败: %w", err)
	}
	r := csv.NewReader(bytes.NewReader(body))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	header, err := r.Read()
	if err != nil {
		return nil, fmt.Errorf("CSV 表头读取失败: %w", err)
	}
	idx := map[string]int{}
	for i, h := range header {
		idx[normalizeHeader(h)] = i
	}
	required := []string{"fiscal year", "employer", "initial approval", "continuing approval"}
	for _, k := range required {
		if _, ok := idx[k]; !ok {
			return nil, fmt.Errorf("CSV 缺列 %q", k)
		}
	}
	rep := &H1BReport{SourceURL: csvURL,
		Note: "USCIS H-1B Employer Data Hub 公开数据；只展示历史获批数，不代表保证 sponsor。按 fiscal_year 整体替换（幂等）。"}
	groups := map[string]*h1bAgg{}
	fySet := map[int]bool{}
	employers := map[string]bool{}
	rowNo := 0
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			rep.Skipped++
			continue
		}
		rowNo++
		if rowNo%2000 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		get := func(key string) string {
			i, ok := idx[key]
			if !ok || i < 0 || i >= len(row) {
				return ""
			}
			return strings.TrimSpace(row[i])
		}
		emp := get("employer")
		if emp == "" {
			rep.Skipped++
			continue
		}
		fy, _ := strconv.Atoi(strings.ReplaceAll(get("fiscal year"), ",", ""))
		if fy <= 0 {
			rep.Skipped++
			continue
		}
		norm := NormalizeEmployer(emp)
		if norm == "" {
			rep.Skipped++
			continue
		}
		initial := parseCSVInt(get("initial approval"))
		continuing := parseCSVInt(get("continuing approval"))
		state := strings.ToUpper(get("state"))
		city := strings.ToUpper(get("city"))
		key := fmt.Sprintf("%d|%s|%s|%s", fy, norm, state, city)
		g := groups[key]
		if g == nil {
			g = &h1bAgg{norm: norm, fy: fy, state: state, city: city, raw: map[string]string{
				"fiscal_year": get("fiscal year"), "employer": emp, "naics": get("naics"),
				"tax_id": get("tax id"), "zip": get("zip"), "state": state, "city": city,
				"source_url": csvURL,
			}}
			groups[key] = g
		}
		g.initial += initial
		g.continuing += continuing
		if initial+continuing >= g.bestApproval {
			g.bestApproval = initial + continuing
			g.display = emp
		}
		fySet[fy] = true
		employers[norm] = true
		rep.Parsed++
	}
	rep.Rows = rowNo
	if len(groups) == 0 {
		return nil, fmt.Errorf("CSV 没有可用行（rows=%d skipped=%d）", rep.Rows, rep.Skipped)
	}
	var fys []int
	for fy := range fySet {
		fys = append(fys, fy)
	}
	rep.FiscalYears = fys
	rep.Employers = len(employers)

	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	for fy := range fySet {
		if _, err := tx.ExecContext(ctx, `DELETE FROM h1b_employers WHERE fiscal_year=?`, fy); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	}
	now := s.now().UTC().Format(time.RFC3339)
	// 31k 家雇主逐行 INSERT 在 Neon 上要跑几分钟（每条一个网络 RTT），
	// 这里按 90 行/批多值插入：900 个参数，兼容 SQLite 默认 999 参数上限，
	// 同时把 Neon 往返从 31k 次降到 ~370 次。
	h1bBatch := s.H1BBatchSize
	if h1bBatch <= 0 {
		h1bBatch = 90
	}
	keys := make([]*h1bAgg, 0, len(groups))
	for _, g := range groups {
		keys = append(keys, g)
	}
	for start := 0; start < len(keys); start += h1bBatch {
		end := start + h1bBatch
		if end > len(keys) {
			end = len(keys)
		}
		var b strings.Builder
		b.WriteString(`INSERT INTO h1b_employers(id,normalized_name,display_name,fiscal_year,
			initial_approval,continuing_approval,state,city,raw_json,created_at) VALUES `)
		args := make([]any, 0, (end-start)*10)
		for i := start; i < end; i++ {
			g := keys[i]
			if i > start {
				b.WriteByte(',')
			}
			b.WriteString(`(?,?,?,?,?,?,?,?,?,?)`)
			rawJSON, _ := json.Marshal(g.raw)
			args = append(args, h1bID(g.fy, g.norm, g.state, g.city), g.norm, g.display,
				g.fy, g.initial, g.continuing, g.state, g.city, string(rawJSON), now)
		}
		if _, err := tx.ExecContext(ctx, b.String(), args...); err != nil {
			_ = tx.Rollback()
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	rep.Imported = len(groups)
	if n, err := s.RefreshVisaSignals(ctx); err == nil {
		rep.VisaUpdated = n
	}
	rep.DurationMS = s.now().Sub(start).Milliseconds()
	return rep, nil
}

func normalizeHeader(h string) string {
	h = strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))
	return strings.ToLower(h)
}

func parseCSVInt(s string) int {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	if s == "" {
		return 0
	}
	n, _ := strconv.Atoi(s)
	if n < 0 {
		return 0
	}
	return n
}

func h1bID(fy int, norm, state, city string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%s|%s|%s", fy, norm, state, city)))
	return "h1b_" + hex.EncodeToString(sum[:])[:16]
}

// h1bIndex 一次性把 h1b_employers 聚合成 normalized_name -> 最近 FY 的 match。
// 批量刷新 visa_signal 时避免每家公司 2 次 Neon 往返（5k DAU 冷启动/导入都受影响）。
func (s *Service) h1bIndex(ctx context.Context) (map[string]H1BMatch, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT normalized_name, fiscal_year,
		COALESCE(MAX(display_name),''), COALESCE(SUM(initial_approval),0), COALESCE(SUM(continuing_approval),0)
		FROM h1b_employers GROUP BY normalized_name, fiscal_year`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type agg struct {
		fy        int
		display   string
		approvals int
	}
	raw := map[string]agg{}
	for rows.Next() {
		var name, display string
		var fy, initial, continuing int
		if err := rows.Scan(&name, &fy, &display, &initial, &continuing); err != nil {
			return nil, err
		}
		cur, ok := raw[name]
		if !ok || fy > cur.fy {
			raw[name] = agg{fy: fy, display: display, approvals: initial + continuing}
		} else if fy == cur.fy {
			cur.approvals += initial + continuing
			if display != "" {
				cur.display = display
			}
			raw[name] = cur
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make(map[string]H1BMatch, len(raw))
	for name, a := range raw {
		out[name] = historyH1B(a.display, a.fy, a.approvals)
	}
	return out, nil
}

func matchFromH1BIndex(company string, aliases map[string]string, idx map[string]H1BMatch) H1BMatch {
	norm := NormalizeEmployer(company)
	if norm == "" {
		return unknownH1B()
	}
	candidates := []string{norm}
	add := func(v string) {
		v = NormalizeEmployer(v)
		if v == "" {
			return
		}
		for _, old := range candidates {
			if old == v {
				return
			}
		}
		candidates = append(candidates, v)
	}
	for k, v := range aliases {
		if NormalizeEmployer(k) == norm {
			add(v)
		}
	}
	for _, v := range builtinH1BAliases[norm] {
		add(v)
	}
	for _, cand := range candidates {
		if m, ok := idx[cand]; ok {
			return m
		}
	}
	return unknownH1B()
}

// RefreshVisaSignals 按 h1b_employers + 别名重算 job_postings.visa_signal（只写 history/unknown）。
func (s *Service) RefreshVisaSignals(ctx context.Context) (int, error) {
	aliases, _ := LoadH1BAliases(s.DB)
	idx, err := s.h1bIndex(ctx)
	if err != nil {
		return 0, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT company FROM job_postings`)
	if err != nil {
		return 0, err
	}
	var companies []string
	for rows.Next() {
		var c string
		if rows.Scan(&c) == nil && strings.TrimSpace(c) != "" {
			companies = append(companies, c)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	updated := 0
	const batch = 90
	for start := 0; start < len(companies); start += batch {
		end := start + batch
		if end > len(companies) {
			end = len(companies)
		}
		var b strings.Builder
		b.WriteString(`UPDATE job_postings SET visa_signal=CASE company`)
		args := make([]any, 0, (end-start)*3)
		for _, c := range companies[start:end] {
			b.WriteString(` WHEN ? THEN ?`)
			args = append(args, c, matchFromH1BIndex(c, aliases, idx).Signal)
		}
		b.WriteString(` ELSE visa_signal END WHERE company IN (`)
		for i := start; i < end; i++ {
			if i > start {
				b.WriteByte(',')
			}
			b.WriteByte('?')
			args = append(args, companies[i])
		}
		b.WriteByte(')')
		res, err := tx.ExecContext(ctx, b.String(), args...)
		if err != nil {
			_ = tx.Rollback()
			return updated, err
		}
		n, _ := res.RowsAffected()
		updated += int(n)
	}
	if err := tx.Commit(); err != nil {
		return updated, err
	}
	return updated, nil
}
