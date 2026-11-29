// job_corpus.go — r130：岗位语料 → 角色关键词频率（pSEO 与岗位推荐共用）。
//
// 数据源：job_postings（Greenhouse/Lever 抓取，含 description 正文）。
// 产出：role_keyword_stats(source='jobs')，按角色族统计术语的文档出现率。
package httpapi

import (
	"database/sql"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

var reHTML = regexp.MustCompile(`<[^>]+>`)

func init() { initTitleNoise() }

// skillLexicon：技能/工具单词表（v1 种子；后续可替换为 ESCO 词表）。
var skillLexicon = map[string]bool{}

// bigramWhitelist：常见技能词组（两个词未必都在单词表里）。
var bigramWhitelist = map[string]bool{}

// boilerplate：招聘文案模板词（EEO/福利/公司介绍），一律剔除。
var boilerplate = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`python java javascript typescript golang rust ruby php scala kotlin swift
sql postgres postgresql mysql mongodb redis elasticsearch kafka rabbitmq spark hadoop hive airflow dbt snowflake
aws azure gcp kubernetes docker terraform ansible jenkins git github gitlab devops linux unix bash
react angular vue nodejs express django flask fastapi spring rails laravel
html css sass tailwind bootstrap webpack vite graphql rest api microservices serverless
ml llm nlp pytorch tensorflow keras sklearn pandas numpy
statistics regression classification clustering experimentation analytics tableau powerbi looker
excel vba matlab julia
figma sketch photoshop illustrator
jira confluence asana trello notion slack
salesforce sap oracle workday hubspot marketo
roadmap prd okr kpi metrics stakeholder agile scrum kanban
seo sem ppc crm branding
recruiting sourcing onboarding payroll compliance
accounting budgeting forecasting gaap
security encryption iam oauth saml
ios android flutter
qa selenium cypress jest pytest
monitoring observability prometheus grafana datadog
scalability optimization etl
retention conversion funnel
leadership mentoring hiring coaching
communication collaboration negotiation`) {
		skillLexicon[w] = true
	}
	for _, w := range strings.Fields(`machine learning deep learning a/b testing unit testing integration testing
cross functional product management program management project management customer success
distributed systems data pipeline data warehouse data modeling data visualization
continuous integration continuous delivery version control code review
stakeholder management team leadership agile scrum cloud architecture
product analytics product roadmap causal inference computer science
without regard`) {
		bigramWhitelist[w] = true
	}
	for _, w := range strings.Fields(`disability equal opportunity employer employees benefits salary compensation
diversity inclusion veteran status race religion sex gender identity orientation age marital
national origin ancestry citizenship genetic information sexual regard random
apply application applicants hiring process interview offer relocation visa sponsorship
world everyone company mission culture values team people learn learning build building
what who how why when where which this that these those
best great good excellent strong ability able work working works job jobs role roles
position positions candidate candidates experience years including plus preferred required
degree bachelor master phd school university college
please contact email phone address office offices remote hybrid onsite
minimum maximum range base bonus equity stock options
health dental vision insurance retirement vacation pto leave
website www http https`) {
		boilerplate[w] = true
	}
}

// titleNoise：职位名中的级别/地点/批次噪声词。
var titleNoise = map[string]bool{}

func initTitleNoise() {
	for _, w := range strings.Fields(`senior sr staff lead principal junior jr intern internship
	i ii iii iv v 1 2 3 new grad graduate entry mid level experienced remote hybrid onsite
	contract temporary fulltime parttime full time part us usa united states canada london berlin
	the of and for with at in on`) {
		titleNoise[w] = true
	}
}

// normalizeRoleTitle：把 "Senior Software Engineer (London, UK) - Summer 2027" 收敛成 "software engineer"
func normalizeRoleTitle(title string) string {
	t := strings.ToLower(title)
	if i := strings.Index(t, "("); i > 0 {
		t = t[:i]
	}
	if i := strings.Index(t, " - "); i > 0 {
		t = t[:i]
	}
	if i := strings.Index(t, "|"); i > 0 {
		t = t[:i]
	}
	var b strings.Builder
	for _, r := range t {
		if unicode.IsLetter(r) || unicode.IsSpace(r) || r == '/' {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	parts := []string{}
	for _, w := range strings.Fields(b.String()) {
		if titleNoise[w] || len(w) < 3 {
			continue
		}
		parts = append(parts, w)
	}
	if len(parts) > 4 {
		parts = parts[:4]
	}
	return strings.Join(parts, " ")
}

func tokenizeJD(s string) []string {
	s = strings.ToLower(reHTML.ReplaceAllString(s, " "))
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '+' || r == '#' || r == '/' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	out := []string{}
	for _, w := range strings.Fields(b.String()) {
		w = strings.Trim(w, ".+-/#")
		if len(w) < 3 || stopWords[w] {
			continue
		}
		has := false
		for _, r := range w {
			if unicode.IsLetter(r) {
				has = true
				break
			}
		}
		if has {
			out = append(out, w)
		}
	}
	return out
}

// rebuildJobRoleKeywords 从 job_postings 重建角色关键词；返回 (角色数, 岗位数)。
func (s *Server) rebuildJobRoleKeywords(limit int) (int, int, error) {
	rows, err := s.Store.DB.Query(`SELECT title, description FROM job_postings
		WHERE active=1 AND length(description)>200 LIMIT ?`, limit)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()

	type fam struct {
		title string
		docs  int
		df    map[string]int
	}
	fams := map[string]*fam{}
	total := 0
	for rows.Next() {
		var title, desc string
		if rows.Scan(&title, &desc) != nil {
			continue
		}
		family := normalizeRoleTitle(title)
		if family == "" {
			continue
		}
		slug := roleSlug(family)
		if slug == "" {
			continue
		}
		f := fams[slug]
		if f == nil {
			f = &fam{title: family, df: map[string]int{}}
			fams[slug] = f
		}
		f.docs++
		total++
		seen := map[string]bool{}
		toks := tokenizeJD(desc)
		for i, w := range toks {
			if !seen[w] {
				seen[w] = true
				f.df[w]++
			}
			// bigram（如 "machine learning"）
			if i+1 < len(toks) {
				bg := w + " " + toks[i+1]
				if !seen[bg] {
					seen[bg] = true
					f.df[bg]++
				}
			}
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.Store.DB.Begin()
	if err != nil {
		return 0, 0, err
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS job_role_keywords(
		role_slug TEXT NOT NULL, role_title TEXT NOT NULL, term TEXT NOT NULL,
		freq INTEGER NOT NULL, sample INTEGER NOT NULL, updated_at TEXT NOT NULL,
		PRIMARY KEY(role_slug, term))`); err != nil {
		_ = tx.Rollback()
		return 0, 0, err
	}
	if _, err := tx.Exec(`DELETE FROM job_role_keywords`); err != nil {
		_ = tx.Rollback()
		return 0, 0, err
	}
	roles := 0
	for slug, f := range fams {
		if f.docs < 3 {
			continue // 样本太少，不进语料
		}
		minDF := f.docs / 10
		if minDF < 2 {
			minDF = 2
		}
		type kv struct {
			t string
			n int
		}
		list := []kv{}
		for t, n := range f.df {
			if n < minDF {
				continue
			}
			if len([]rune(t)) > 40 {
				continue
			}
			if boilerplate[t] {
				continue
			}
			// 通用度过高（>85% 的岗位都出现）视为噪声
			if float64(n)/float64(f.docs) > 0.85 {
				continue
			}
			if strings.Contains(t, " ") {
				if !bigramWhitelist[t] {
					continue
				}
				bad := false
				for _, part := range strings.Fields(t) {
					if boilerplate[part] {
						bad = true
						break
					}
				}
				if bad {
					continue
				}
			} else if !skillLexicon[t] {
				continue
			}
			list = append(list, kv{t, n})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].n > list[j].n })
		if len(list) > 60 {
			list = list[:60]
		}
		for _, it := range list {
			if _, err := tx.Exec(`INSERT OR REPLACE INTO job_role_keywords
				(role_slug, role_title, term, freq, sample, updated_at)
				VALUES(?,?,?,?,?,?)`, slug, f.title, it.t, it.n, f.docs, now); err != nil {
				_ = tx.Rollback()
				return 0, 0, err
			}
		}
		roles++
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return roles, total, nil
}

var _ = sql.ErrNoRows
