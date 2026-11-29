// role_keywords.go — r129：程序化 SEO 数据源（按岗位族聚合关键词频率）。
//
// 数据来源：review_runs.p1_output 里的 job_description_basis.generated_jd
// （每次评审都会生成一份岗位画像，聚合后就是"真实 JD 语料"）。
//
// 公开接口只读预聚合表；重建走 admin 接口，可离线定时跑。
package httpapi

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

type roleTerm struct {
	Term string `json:"term"`
	Freq int    `json:"freq"`
}

func roleSlug(title string) string {
	t := strings.ToLower(strings.TrimSpace(title))
	var b strings.Builder
	prevDash := false
	for _, r := range t {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			prevDash = false
		default:
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

var slugClean = regexp.MustCompile(`-+`)

func (s *Server) ensureRoleKeywordTable() {
	_, _ = s.Store.DB.Exec(`CREATE TABLE IF NOT EXISTS role_keyword_stats(
		role_slug TEXT NOT NULL, role_title TEXT NOT NULL, term TEXT NOT NULL,
		freq INTEGER NOT NULL, sample INTEGER NOT NULL, updated_at TEXT NOT NULL,
		PRIMARY KEY(role_slug, term))`)
	_, _ = s.Store.DB.Exec(`CREATE INDEX IF NOT EXISTS idx_rks_slug ON role_keyword_stats(role_slug, freq DESC)`)
}

// rebuildRoleKeywordStats 扫描历史评审的 generated_jd，重建聚合表。
func (s *Server) rebuildRoleKeywordStats() (int, int, error) {
	s.ensureRoleKeywordTable()
	rows, err := s.Store.DB.Query(`SELECT COALESCE(p1_output,'') FROM review_runs WHERE COALESCE(p1_output,'')<>'' LIMIT 5000`)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()

	type agg struct {
		title string
		terms map[string]int
		docs  int
	}
	bySlug := map[string]*agg{}
	for rows.Next() {
		var out string
		if rows.Scan(&out) != nil {
			continue
		}
		i, j := strings.Index(out, "{"), strings.LastIndex(out, "}")
		if i < 0 || j <= i {
			continue
		}
		var doc struct {
			JDB struct {
				GeneratedJD struct {
					RoleTitle       string   `json:"role_title"`
					Qualifications  []string `json:"core_qualifications"`
					Tools           []string `json:"tools_methods_and_domain_terms"`
					Variants        []struct {
						Canonical string `json:"canonical_term"`
					} `json:"keyword_variants"`
				} `json:"generated_jd"`
			} `json:"job_description_basis"`
		}
		if json.Unmarshal([]byte(out[i:j+1]), &doc) != nil {
			continue
		}
		jd := doc.JDB.GeneratedJD
		slug := roleSlug(jd.RoleTitle)
		if slug == "" {
			continue
		}
		a := bySlug[slug]
		if a == nil {
			a = &agg{title: jd.RoleTitle, terms: map[string]int{}}
			bySlug[slug] = a
		}
		a.docs++
		seen := map[string]bool{}
		add := func(t string) {
			t = strings.TrimSpace(strings.ToLower(t))
			t = strings.Trim(t, " .;,:-—–\t\n\r")
			// 去掉括号补充说明：product analytics (e.g., amplitude) -> product analytics
			if i := strings.Index(t, "("); i > 0 {
				t = strings.TrimSpace(t[:i])
			}
			if len([]rune(t)) < 3 || len([]rune(t)) > 60 || seen[t] {
				return
			}
			// 丢弃整句/等价短语：超过 6 个词，或含 " or "、" such as "、" etc"
			if n := len(strings.Fields(t)); n > 6 {
				return
			}
			if strings.Contains(t, " or ") || strings.Contains(t, " such as") || strings.Contains(t, " etc") {
				return
			}
			seen[t] = true
			a.terms[t]++
		}
		for _, q := range jd.Qualifications {
			add(q)
		}
		for _, t := range jd.Tools {
			add(t)
		}
		for _, v := range jd.Variants {
			add(v.Canonical)
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.Store.DB.Begin()
	if err != nil {
		return 0, 0, err
	}
	if _, err := tx.Exec(`DELETE FROM role_keyword_stats`); err != nil {
		_ = tx.Rollback()
		return 0, 0, err
	}
	roles := 0
	for slug, a := range bySlug {
		type kv struct {
			t string
			n int
		}
		list := []kv{}
		for t, n := range a.terms {
			list = append(list, kv{t, n})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].n > list[j].n })
		if len(list) > 40 {
			list = list[:40]
		}
		for _, it := range list {
			if _, err := tx.Exec(`INSERT OR REPLACE INTO role_keyword_stats(role_slug,role_title,term,freq,sample,updated_at)
				VALUES(?,?,?,?,?,?)`, slugClean.ReplaceAllString(slug, "-"), a.title, it.t, it.n, a.docs, now); err != nil {
				_ = tx.Rollback()
				return 0, 0, err
			}
		}
		roles++
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return roles, len(bySlug), nil
}

// handleRoleKeywords GET /api/public/role-keywords/{slug}
func (s *Server) handleRoleKeywords(w http.ResponseWriter, r *http.Request) {
	s.ensureRoleKeywordTable()
	slug := strings.TrimSpace(r.PathValue("slug"))
	var title string
	var sample int
	// 优先用岗位语料（样本更大）；没有则回落到评审聚合
	err := s.Store.DB.QueryRow(`SELECT role_title, sample FROM job_role_keywords WHERE role_slug=? LIMIT 1`, slug).Scan(&title, &sample)
	table := "job_role_keywords"
	if err != nil {
		table = "role_keyword_stats"
		err = s.Store.DB.QueryRow(`SELECT role_title, sample FROM role_keyword_stats WHERE role_slug=? LIMIT 1`, slug).Scan(&title, &sample)
	}
	if err != nil {
		if err == sql.ErrNoRows {
			WriteErr(w, http.StatusNotFound, CodeNotFound, "该岗位暂无足够数据")
			return
		}
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "查询失败")
		return
	}
	rows, qerr := s.Store.DB.Query(`SELECT term, freq FROM `+table+` WHERE role_slug=? ORDER BY freq DESC, term ASC LIMIT 60`, slug)
	if qerr != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "查询失败")
		return
	}
	defer rows.Close()
	terms := []map[string]any{}
	for rows.Next() {
		var t string
		var n int
		if rows.Scan(&t, &n) == nil {
			pct := 0.0
			if sample > 0 {
				pct = float64(n) / float64(sample)
			}
			terms = append(terms, map[string]any{"term": t, "freq": n, "pct": pct})
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"role_slug": slug, "role_title": title, "sample_size": sample,
		"terms": terms, "min_sample_for_indexing": 20,
	})
}

// handleRoleKeywordsRebuild POST /api/admin/role-keywords/rebuild
func (s *Server) handleRoleKeywordsRebuild(w http.ResponseWriter, r *http.Request) {
	roles, _, err := s.rebuildRoleKeywordStats()
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "评审语料重建失败")
		return
	}
	jobRoles, postings, jerr := s.rebuildJobRoleKeywords(30000)
	if jerr != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "岗位语料重建失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok": true, "review_roles": roles, "job_roles": jobRoles, "postings_scanned": postings,
	})
}

var _ = os.Getenv
