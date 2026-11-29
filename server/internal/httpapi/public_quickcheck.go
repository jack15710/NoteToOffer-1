// public_quickcheck.go — r129：Web 匿名免费快检（规则引擎，不调模型、不落库）
// 与 reviews/{id}/units（三栏编辑器数据源）。
package httpapi

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"pivotpath/server/internal/account"
)

// ---------- 匿名限流（内存，单实例足够；多副本时用 Cloudflare 规则兜底） ----------

type qcBucket struct {
	count int
	reset time.Time
}

var (
	qcMu      sync.Mutex
	qcBuckets = map[string]*qcBucket{}
	qcLimit   = 20
	qcWindow  = 10 * time.Minute
)

func quickCheckAllow(ip string) bool {
	qcMu.Lock()
	defer qcMu.Unlock()
	now := time.Now()
	b := qcBuckets[ip]
	if b == nil || now.After(b.reset) {
		qcBuckets[ip] = &qcBucket{count: 1, reset: now.Add(qcWindow)}
		return true
	}
	if b.count >= qcLimit {
		return false
	}
	b.count++
	return true
}

// ---------- 规则 ----------

var (
	reEmail  = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	rePhone  = regexp.MustCompile(`(\+?\d[\d\s\-().]{7,}\d)`)
	reDate   = regexp.MustCompile(`(?i)(19|20)\d{2}|(jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)`)
	reNumber = regexp.MustCompile(`\d`)
)

var stopWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`a an and or the of to in for with on at by from as is are was were be been being
this that these those it its we you they he she i our your their my me us them
will would can could should may might must do does did done have has had
about into over under more most other some such no nor not only own same so than too very
job role work team teams year years experience experiences using use used
plus preferred required requirements responsibilities qualifications ability abilities skills
including etc across within while also new well strong good great excellent`) {
		stopWords[w] = true
	}
}

// stem 极简词干：只处理常见复数，够用于覆盖率比较。
func stem(w string) string {
	if len(w) > 5 && strings.HasSuffix(w, "ies") {
		return w[:len(w)-3] + "y"
	}
	if len(w) > 4 && strings.HasSuffix(w, "es") {
		return w[:len(w)-2]
	}
	if len(w) > 4 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
		return w[:len(w)-1]
	}
	return w
}

var sectionHeads = map[string][]string{
	"experience": {"experience", "employment", "work history", "professional experience"},
	"education":  {"education", "academic"},
	"skills":     {"skills", "technical skills", "core competencies"},
	"projects":   {"projects", "project experience", "selected projects"},
}

func normTokens(s string) []string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '+' || r == '#' || r == '/' || r == '.' {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	out := []string{}
	seen := map[string]bool{}
	for _, w := range strings.Fields(b.String()) {
		// 去掉词首尾标点（保留中间的 + # / .，如 c++、a/b、node.js）
		w = strings.Trim(w, ".+-/#")
		if len(w) < 3 || stopWords[w] || seen[w] {
			continue
		}
		hasLetter := false
		for _, r := range w {
			if unicode.IsLetter(r) {
				hasLetter = true
				break
			}
		}
		if !hasLetter {
			continue // 纯数字/符号（如 10+）
		}
		w = stem(w)
		if seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	return out
}

// ---------- 快检主体 ----------

func quickCheck(text, jd string) map[string]any {
	lines := strings.Split(text, "\n")
	words := len(strings.Fields(text))

	// 1) 可解析性
	parseWarn := []string{}
	if words < 60 {
		parseWarn = append(parseWarn, "简历内容过短，可能无法被解析为完整档案")
	}
	longLines := 0
	for _, l := range lines {
		if len([]rune(l)) > 140 {
			longLines++
		}
	}
	if longLines > 0 {
		parseWarn = append(parseWarn, "检测到超长行，可能是双栏/表格排版，ATS 解析容易错行")
	}
	if !reEmail.MatchString(text) {
		parseWarn = append(parseWarn, "未检测到邮箱地址")
	}
	parseOK := len(parseWarn) == 0

	// 2) 结构
	lower := strings.ToLower(text)
	issues := []string{}
	foundSection := 0
	for _, heads := range sectionHeads {
		ok := false
		for _, h := range heads {
			if strings.Contains(lower, h) {
				ok = true
				break
			}
		}
		if ok {
			foundSection++
		}
	}
	if foundSection < 2 {
		issues = append(issues, "缺少标准章节名（Experience / Education / Skills 至少两个）")
	}
	if !rePhone.MatchString(text) {
		issues = append(issues, "未检测到电话号码")
	}
	if !reDate.MatchString(text) {
		issues = append(issues, "未检测到可解析的年份/日期")
	}

	// 要点质量
	bullets := 0
	longBullets := 0
	quantified := 0
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if !(strings.HasPrefix(t, "-") || strings.HasPrefix(t, "•") || strings.HasPrefix(t, "*")) {
			continue
		}
		bullets++
		if len(strings.Fields(t)) > 40 {
			longBullets++
		}
		if reNumber.MatchString(t) {
			quantified++
		}
	}
	if bullets > 0 {
		if longBullets > 0 {
			issues = append(issues, "有要点超过 40 词，建议拆分")
		}
		if quantified*bullets < bullets/5*1 { // 少于 20%
			issues = append(issues, "带数字/结果的要点偏少，量化证据不足")
		}
	} else {
		issues = append(issues, "未检测到要点（bullet）结构")
	}

	// 3) 关键词覆盖
	coverage := 0.0
	missing := []string{}
	if strings.TrimSpace(jd) != "" {
		jdTok := normTokens(jd)
		resumeSet := map[string]bool{}
		for _, t := range normTokens(text) {
			resumeSet[t] = true
		}
		if len(jdTok) > 0 {
			hit := 0
			for _, t := range jdTok {
				if resumeSet[t] {
					hit++
				} else if len(missing) < 5 {
					missing = append(missing, t)
				}
			}
			coverage = float64(hit) / float64(len(jdTok))
		}
	}

	// 4) 打分
	score := 0.0
	if parseOK {
		score += 20
	} else {
		score += 20 * 0.5
	}
	structScore := 45.0
	structScore -= float64(len(issues)) * 6
	if structScore < 0 {
		structScore = 0
	}
	score += structScore
	if strings.TrimSpace(jd) != "" {
		score += coverage * 35
	} else {
		score += 35 * 0.6
	}
	if score > 100 {
		score = 100
	}

	return map[string]any{
		"score":     int(score + 0.5),
		"parse":     map[string]any{"ok": parseOK, "words": words, "warnings": parseWarn},
		"structure": map[string]any{"ok": len(issues) == 0, "issues": issues, "sections_found": foundSection, "bullets": bullets},
		"keywords":  map[string]any{"coverage": coverage, "missing_top": missing},
	}
}

// handlePublicQuickCheck POST /api/public/quick-check —— 匿名，不落库。
func (s *Server) handlePublicQuickCheck(w http.ResponseWriter, r *http.Request) {
	ip := turnstileClientIP(r)
	if !quickCheckAllow(ip) {
		WriteErr(w, http.StatusTooManyRequests, CodeValidationFailed, "请求过于频繁，请稍后再试")
		return
	}
	var req struct {
		ResumeText string `json:"resume_text"`
		JD         string `json:"jd"`
		CFToken    string `json:"cf_token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	if !verifyTurnstile(req.CFToken, ip) {
		WriteErr(w, http.StatusForbidden, CodeValidationFailed, "人机校验失败，请重试")
		return
	}
	text := strings.TrimSpace(req.ResumeText)
	if len([]rune(text)) < 80 {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请粘贴完整的简历文本")
		return
	}
	WriteJSON(w, http.StatusOK, quickCheck(text, req.JD))
}

// reviewUnitsView 把 units_json 归一成编辑器契约（专业线/学生线共用）。
func reviewUnitsView(unitsJSON string) []map[string]any {
	units := []map[string]any{}
	if strings.TrimSpace(unitsJSON) == "" {
		return units
	}
	var raw []map[string]any
	if json.Unmarshal([]byte(unitsJSON), &raw) == nil {
		for _, u := range raw {
			units = append(units, map[string]any{
				"id":      u["id"],
				"kind":    u["kind"],
				"section": u["section"],
				"text":    u["text"],
			})
		}
	}
	return units
}

// handleReviewUnits GET /api/resume/reviews/{id}/units —— 三栏编辑器数据源。
func (s *Server) handleReviewUnits(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	id := r.PathValue("id")
	var owner, unitsJSON string
	err := s.Store.DB.QueryRow(`SELECT account_id, COALESCE(units_json,'') FROM review_runs WHERE id=?`, id).Scan(&owner, &unitsJSON)
	if err != nil || owner != acc.ID {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "评审不存在")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"units": reviewUnitsView(unitsJSON)})
}
