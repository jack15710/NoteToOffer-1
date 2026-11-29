package jobs

import (
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode"
)

// 关键词匹配（确定性、零 LLM）：
//   - q：标题 5 / 技能 3 / JD 1；短词（≤2 字符）不拿 JD 分，避免 "go" 命中 "going"。
//   - direction：标题 4 / 技能 2 / JD 1；方向先展开成同义技能组（后端/前端/数据…）。
//   - 简历技能：标题 3 / 技能 3 / JD 0（简历只用于“加分”，不改变筛选条件）。
// 所有命中都按词边界判断（C++/C#/node.js 等特殊字符也处理）。

type skillDef struct {
	Name    string
	Aliases []string
}

// 技能词表：只用于“从公开 JD/简历里找已知技能词”，不做语义推断、不生成内容。
var skillDefs = []skillDef{
	{"Go", []string{"go", "golang"}},
	{"Python", []string{"python"}},
	{"Java", []string{"java"}},
	{"JavaScript", []string{"javascript", "js"}},
	{"TypeScript", []string{"typescript", "ts"}},
	{"React", []string{"react", "react.js", "reactjs"}},
	{"React Native", []string{"react native"}},
	{"Node.js", []string{"node.js", "nodejs", "node"}},
	{"Vue", []string{"vue", "vue.js", "vuejs"}},
	{"Angular", []string{"angular"}},
	{"Swift", []string{"swift"}},
	{"iOS", []string{"ios"}},
	{"Android", []string{"android"}},
	{"Kotlin", []string{"kotlin"}},
	{"Rust", []string{"rust"}},
	{"C++", []string{"c++"}},
	{"C#", []string{"c#"}},
	{"Ruby", []string{"ruby"}},
	{"Rails", []string{"rails", "ruby on rails"}},
	{"PHP", []string{"php"}},
	{"Scala", []string{"scala"}},
	{"SQL", []string{"sql"}},
	{"PostgreSQL", []string{"postgresql", "postgres"}},
	{"MySQL", []string{"mysql"}},
	{"MongoDB", []string{"mongodb", "mongo"}},
	{"Redis", []string{"redis"}},
	{"Kafka", []string{"kafka"}},
	{"Spark", []string{"spark", "apache spark"}},
	{"Airflow", []string{"airflow", "apache airflow"}},
	{"Hadoop", []string{"hadoop"}},
	{"Snowflake", []string{"snowflake"}},
	{"BigQuery", []string{"bigquery"}},
	{"dbt", []string{"dbt"}},
	{"ETL", []string{"etl"}},
	{"Data Warehouse", []string{"data warehouse", "warehouse"}},
	{"Machine Learning", []string{"machine learning", "ml"}},
	{"Deep Learning", []string{"deep learning"}},
	{"NLP", []string{"nlp", "natural language processing"}},
	{"LLM", []string{"llm", "large language model", "large language models"}},
	{"PyTorch", []string{"pytorch"}},
	{"TensorFlow", []string{"tensorflow"}},
	{"Pandas", []string{"pandas"}},
	{"NumPy", []string{"numpy"}},
	{"Statistics", []string{"statistics", "statistical"}},
	{"A/B Testing", []string{"a/b testing", "ab testing", "experimentation"}},
	{"Data Analysis", []string{"data analysis", "data analytics", "analytics"}},
	{"Tableau", []string{"tableau"}},
	{"Looker", []string{"looker"}},
	{"Power BI", []string{"power bi"}},
	{"Excel", []string{"excel"}},
	{"AWS", []string{"aws", "amazon web services"}},
	{"GCP", []string{"gcp", "google cloud"}},
	{"Azure", []string{"azure"}},
	{"Kubernetes", []string{"kubernetes", "k8s"}},
	{"Docker", []string{"docker"}},
	{"Terraform", []string{"terraform"}},
	{"CI/CD", []string{"ci/cd", "cicd", "continuous integration", "continuous delivery"}},
	{"Linux", []string{"linux"}},
	{"Git", []string{"git"}},
	{"GraphQL", []string{"graphql"}},
	{"REST", []string{"rest", "restful"}},
	{"Microservices", []string{"microservices", "microservice"}},
	{"Distributed Systems", []string{"distributed systems", "distributed system"}},
	{"API", []string{"api", "apis"}},
	{"Security", []string{"security", "appsec", "infosec"}},
	{"IAM", []string{"iam", "identity and access management"}},
	{"SOC", []string{"soc", "security operations"}},
	{"Figma", []string{"figma"}},
	{"Sketch", []string{"sketch"}},
	{"UX", []string{"ux", "user experience"}},
	{"UI", []string{"ui", "user interface"}},
	{"Product Management", []string{"product management", "product manager"}},
	{"Roadmap", []string{"roadmap", "roadmapping"}},
	{"Agile", []string{"agile", "scrum"}},
	{"Jira", []string{"jira"}},
	{"Project Management", []string{"project management"}},
	{"Salesforce", []string{"salesforce"}},
	{"HubSpot", []string{"hubspot"}},
	{"SEO", []string{"seo", "search engine optimization"}},
	{"Content Marketing", []string{"content marketing"}},
	{"Growth", []string{"growth marketing", "growth"}},
	{"Sales", []string{"sales", "account executive", "business development"}},
	{"Customer Success", []string{"customer success"}},
	{"Recruiting", []string{"recruiting", "talent acquisition"}},
	{"HR", []string{"human resources", "people operations"}},
	{"Finance", []string{"finance", "financial modeling", "fp&a"}},
	{"Accounting", []string{"accounting", "gaap"}},
	{"Operations", []string{"operations", "business operations"}},
	{"Compliance", []string{"compliance", "regulatory"}},
	{"Communication", []string{"communication", "stakeholder management"}},
	{"Leadership", []string{"leadership", "people management"}},
}

type skillAlias struct {
	Skill string
	Alias string
	Re    *regexp.Regexp
}

var skillAliases []skillAlias

func init() {
	for _, d := range skillDefs {
		for _, a := range d.Aliases {
			skillAliases = append(skillAliases, skillAlias{Skill: d.Name, Alias: strings.ToLower(a), Re: termRegex(a)})
		}
	}
}

// termRegex 词边界：前后不能是字母/数字/技能符号；≤3 字符的短词额外排除连字符，
// 避免 "go" 命中 "go-to-market"、但保留 "Go, Python" / "C++" / "C#"。
func termRegex(term string) *regexp.Regexp {
	q := regexp.QuoteMeta(strings.ToLower(strings.TrimSpace(term)))
	boundary := `[^a-z0-9+#]`
	if len([]rune(term)) <= 3 {
		boundary = `[^a-z0-9+#-]`
	}
	return regexp.MustCompile(`(?i)(^|` + boundary + `)` + q + `(` + boundary + `|$)`)
}

var termReCache sync.Map // term -> *regexp.Regexp

func cachedTermRegex(term string) *regexp.Regexp {
	if v, ok := termReCache.Load(term); ok {
		return v.(*regexp.Regexp)
	}
	re := termRegex(term)
	termReCache.Store(term, re)
	return re
}

func containsTerm(text, term string) bool {
	if text == "" || term == "" {
		return false
	}
	return cachedTermRegex(term).MatchString(strings.ToLower(text))
}

// ExtractSkills 从公开 JD/简历文本里找已知技能词；按出现次数倒序，最多 20 个。
func ExtractSkills(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	lower := strings.ToLower(text)
	counts := map[string]int{}
	for _, a := range skillAliases {
		// 先用 Contains 粗筛（快），命中才跑正则（准）；避免每个技能都扫 24k 字符。
		if !strings.Contains(lower, a.Alias) {
			continue
		}
		if n := len(a.Re.FindAllStringIndex(lower, 4)); n > 0 {
			counts[a.Skill] += n
		}
	}
	type kv struct {
		name string
		n    int
	}
	list := make([]kv, 0, len(counts))
	for k, n := range counts {
		list = append(list, kv{k, n})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].n != list[j].n {
			return list[i].n > list[j].n
		}
		return list[i].name < list[j].name
	})
	out := make([]string, 0, 20)
	for _, it := range list {
		out = append(out, it.name)
		if len(out) == 20 {
			break
		}
	}
	return out
}

// ResumeSkills 简历技能词（最多 12 个），只用于加分/展示，不编造。
func ResumeSkills(text string) []string {
	all := ExtractSkills(text)
	if len(all) > 12 {
		all = all[:12]
	}
	return all
}

var queryStopwords = map[string]bool{
	"a": true, "an": true, "and": true, "or": true, "the": true, "of": true, "for": true,
	"in": true, "on": true, "at": true, "to": true, "with": true, "is": true, "are": true,
	"job": true, "jobs": true, "role": true, "roles": true, "position": true, "positions": true,
}

// TokenizeQuery 搜索词切分（空格/逗号/斜杠/中文顿号），去停用词与单字。
func TokenizeQuery(q string) []string {
	raw := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(q)), func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(",;/|，、。()（）[]【】", r)
	})
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, t := range raw {
		t = strings.TrimSpace(strings.Trim(t, `"'“”‘’`))
		if len([]rune(t)) < 2 || queryStopwords[t] || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
		if len(out) == 8 {
			break
		}
	}
	return out
}

type directionGroup struct {
	Aliases []string
	Terms   []string
}

// 方向组：值全部是英文关键词（岗位数据是英文）；方向输入可以是中文（后端/数据/产品…）。
// 顺序按“更具体优先”，避免 "Backend Engineer" 先命中泛化的 software engineer。
var directionGroups = []directionGroup{
	{[]string{"backend", "back-end", "back end", "server side", "server-side", "后端", "服务端"},
		[]string{"backend", "back-end", "server-side", "api", "distributed systems", "microservices",
			"golang", "go", "java", "python", "node", "ruby", "rails", "postgresql", "redis", "kafka"}},
	{[]string{"frontend", "front-end", "front end", "前端"},
		[]string{"frontend", "front-end", "react", "typescript", "javascript", "vue", "angular", "css", "html", "ui"}},
	{[]string{"full stack", "fullstack", "full-stack", "全栈"},
		[]string{"full stack", "fullstack", "backend", "frontend", "react", "node", "typescript", "api"}},
	{[]string{"mobile", "ios", "android", "移动端"},
		[]string{"mobile", "ios", "swift", "android", "kotlin", "react native"}},
	{[]string{"machine learning", "deep learning", "ml engineer", "ai engineer", "机器学习", "算法"},
		[]string{"machine learning", "deep learning", "ml", "ai", "llm", "nlp", "pytorch", "tensorflow"}},
	{[]string{"data scientist", "data science", "data analyst", "data engineer", "analytics", "数据"},
		[]string{"data", "analytics", "sql", "python", "spark", "airflow", "etl", "warehouse", "tableau", "looker"}},
	{[]string{"devops", "sre", "infrastructure", "platform engineer", "运维"},
		[]string{"devops", "sre", "infrastructure", "kubernetes", "docker", "terraform", "aws", "gcp", "azure", "ci/cd"}},
	{[]string{"security", "appsec", "infosec", "安全"},
		[]string{"security", "appsec", "infosec", "iam", "soc", "compliance"}},
	{[]string{"product manager", "product management", "product", "产品"},
		[]string{"product", "product management", "roadmap", "pm", "agile"}},
	{[]string{"designer", "design", "ux", "ui", "设计"},
		[]string{"design", "ux", "ui", "figma", "user research"}},
	{[]string{"marketing", "growth", "seo", "content", "市场", "增长"},
		[]string{"marketing", "growth", "seo", "content", "brand", "social"}},
	{[]string{"sales", "account executive", "business development", "销售"},
		[]string{"sales", "account executive", "business development", "customer success"}},
	{[]string{"finance", "accounting", "fp&a", "财务"},
		[]string{"finance", "accounting", "fp&a", "financial modeling", "gaap"}},
	{[]string{"recruiting", "talent", "people operations", "hr", "招聘"},
		[]string{"recruiting", "talent acquisition", "human resources", "people operations"}},
	{[]string{"operations", "program management", "运营"},
		[]string{"operations", "program management", "project management"}},
	{[]string{"customer success", "support", "客户成功"},
		[]string{"customer success", "support", "solutions"}},
	{[]string{"software engineer", "software engineering", "software developer", "swe", "developer", "软件工程师"},
		[]string{"software", "software engineer", "backend", "frontend", "full stack", "api",
			"distributed systems", "golang", "java", "python", "typescript", "react", "node", "sql"}},
}

// DirectionTerms 把方向（中文/英文、含职位名）展开为一组英文关键词；未知方向按普通搜索词处理。
func DirectionTerms(direction string) []string {
	d := strings.ToLower(strings.TrimSpace(direction))
	if d == "" {
		return nil
	}
	// r72 方向卡 key：engineering / marketing / admin（三大类合并词表）。
	for _, def := range defaultDirectionDefs {
		if d == strings.ToLower(def.Direction) {
			return append([]string(nil), def.Terms...)
		}
	}
	for _, g := range directionGroups {
		for _, alias := range g.Aliases {
			if matchPhrase(d, alias) {
				return append([]string(nil), g.Terms...)
			}
		}
	}
	return TokenizeQuery(direction)
}

// matchPhrase 用词边界判断方向别名；中文别名用 Contains（中文没有空格边界）。
func matchPhrase(text, phrase string) bool {
	phrase = strings.ToLower(strings.TrimSpace(phrase))
	if phrase == "" {
		return false
	}
	if hasCJK(phrase) {
		return strings.Contains(text, phrase)
	}
	return containsTerm(text, phrase)
}

func hasCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}
