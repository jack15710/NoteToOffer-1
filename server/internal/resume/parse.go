// parse.go — r43b：简历解析（us_resume_1.0）。
//
// 分工（R43-RESUME-PARSE-CONTRACT.md §1）：
//   - 模型只输出 sections[]/contact/warnings（JSON）；不改写、不翻译、不编造；
//   - 服务端负责：JSON 校验 → 扁平化成 units（R001…/Seq/Section 8 桶/Kind/ParentID）
//     → 行号定位（在原文行序列中从上一个命中位置之后顺序查找）→ display.numbered_lines；
//   - 失败兜底：JSON 两次失败 → 现有规则 Clean/Split（fallback=true）；
//   - not_resume → 422 NOT_A_RESUME（不建快照）。
//
// 与 P1/P2 的契约不变：units 仍是 "[R001] text"（prompts.go unitsText）。
package resume

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"strings"
)

// ParseVersion 解析 schema 版本（与提示词/契约一致）。
const ParseVersion = "us_resume_1.0"

// NotResumeError 输入不像简历（HTTP 层 → 422 NOT_A_RESUME，不建快照）。
type NotResumeError struct{ Msg string }

func (e *NotResumeError) Error() string { return e.Msg }

// ParseWarning 契约 §2 的 warnings 元素。
type ParseWarning struct {
	Code    string `json:"code"`
	Section string `json:"section,omitempty"`
	Message string `json:"message,omitempty"`
	Excerpt string `json:"excerpt,omitempty"`
}

// ParseMetric 原文里出现的数字/百分比（只抽取，不推断）。
type ParseMetric struct {
	Raw  string `json:"raw"`
	Kind string `json:"kind,omitempty"`
}

// ParseBullet 一条 bullet（逐字原文）。
type ParseBullet struct {
	Text    string        `json:"text"`
	Metrics []ParseMetric `json:"metrics,omitempty"`
	Skills  []string      `json:"skills,omitempty"`
}

// ParseEntry 通用 entry（experience/projects/education/certifications/awards/publications/
// leadership/volunteer/languages 共用一个结构，避免 12 个近似结构体）。
type ParseEntry struct {
	EntryKey string `json:"entry_key,omitempty"`
	// experience
	Company        string `json:"company,omitempty"`
	CompanyContext string `json:"company_context,omitempty"`
	Title          string `json:"title,omitempty"`
	Location       string `json:"location,omitempty"`
	EmploymentType string `json:"employment_type,omitempty"`
	// projects
	Name string `json:"name,omitempty"`
	Role string `json:"role,omitempty"`
	Link string `json:"link,omitempty"`
	// education
	Institution string   `json:"institution,omitempty"`
	Degree      string   `json:"degree,omitempty"`
	DegreeLevel string   `json:"degree_level,omitempty"`
	Major       string   `json:"major,omitempty"`
	Minor       string   `json:"minor,omitempty"`
	GPA         string   `json:"gpa,omitempty"`
	GPAScale    string   `json:"gpa_scale,omitempty"`
	Coursework  []string `json:"coursework,omitempty"`
	Honors      []string `json:"honors,omitempty"`
	// certifications / awards / publications
	Issuer       string   `json:"issuer,omitempty"`
	Date         string   `json:"date,omitempty"`
	CredentialID string   `json:"credential_id,omitempty"`
	Context      string   `json:"context,omitempty"`
	Venue        string   `json:"venue,omitempty"`
	Authors      []string `json:"authors,omitempty"`
	URL          string   `json:"url,omitempty"`
	// leadership / volunteer
	Organization string `json:"organization,omitempty"`
	// languages
	Language    string `json:"language,omitempty"`
	Proficiency string `json:"proficiency,omitempty"`
	// 通用
	Start    string        `json:"start,omitempty"`
	End      string        `json:"end,omitempty"`
	Current  bool          `json:"current,omitempty"`
	RawDates string        `json:"raw_dates,omitempty"`
	Bullets  []ParseBullet `json:"bullets,omitempty"`
	Tech     []string      `json:"tech,omitempty"`
}

// ParseSkillGroup 技能分组。
type ParseSkillGroup struct {
	Group string   `json:"group"`
	Items []string `json:"items"`
}

// ParseSection 模型输出的 section（按原文顺序）。
type ParseSection struct {
	Type    string            `json:"type"`
	Heading string            `json:"heading,omitempty"`
	Text    string            `json:"text,omitempty"`
	Groups  []ParseSkillGroup `json:"groups,omitempty"`
	Entries []ParseEntry      `json:"entries,omitempty"`
}

// ParseResult 模型输出（us_resume_1.0）的强类型视图。
type ParseResult struct {
	SchemaVersion string         `json:"schema_version"`
	Language      string         `json:"language"`
	Contact       map[string]any `json:"contact"`
	Sections      []ParseSection `json:"sections"`
	Warnings      []ParseWarning `json:"warnings"`
	Completeness  map[string]any `json:"completeness"`
}

// ParseOutcome 解析 + 扁平化后的服务端产物（不落库）。
type ParseOutcome struct {
	Parse         map[string]any // API/persist 用的 parse JSON（模型输出 + 服务端补充）
	Units         []Unit         // 扁平化 units（P1/P2 直接消费）
	Display       map[string]any // {"numbered_lines":[{no,unit_id,text}]}
	Warnings      []ParseWarning
	Fallback      bool
	ParseVersion  string
	PromptVersion string
	Profile       Profile // 姓名/联系方式（来自规则 Clean，用于 profile 预填）
	Cleaned       string  // 规则清洗后的文本（fallback units 来源）
}

// parseSectionBucket 解析 section type → 现有 8 桶（P1/P2 只认这 8 个）。
var parseSectionBucket = map[string]string{
	"summary":        "summary",
	"skills":         "skills",
	"experience":     "experience",
	"projects":       "projects",
	"education":      "education",
	"certifications": "certifications",
	"awards":         "awards",
	"publications":   "other",
	"leadership":     "experience",
	"volunteer":      "experience",
	"languages":      "other",
	"additional":     "other",
}

// normalizeParseText 只做换行/空白归一，保留原文行结构（行号定位依赖它）。
func normalizeParseText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\u00a0", " ")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, ln := range lines {
		t := strings.TrimRight(ln, " \t")
		if strings.TrimSpace(t) == "" {
			blank++
			if blank > 1 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, t)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func textHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// NormalizedParseText 导出给学生线复用：同归一化 → 同 text_hash 去重（两张表各自存一份）。
func NormalizedParseText(s string) string { return normalizeParseText(s) }

// ParseTextHash 解析快照去重键（内部先归一化）。
func ParseTextHash(s string) string { return textHash(normalizeParseText(s)) }

// normLine 行归一化：小写、压缩空白、去 project 符号与常见 markdown 前缀。
func normLine(s string) string {
	t := strings.ToLower(strings.TrimSpace(s))
	for _, p := range []string{"# ", "- ", "* ", "• ", "· ", "▪ ", "◦ ", "‣ ", "● "} {
		if strings.HasPrefix(t, p) {
			t = strings.TrimSpace(strings.TrimPrefix(t, p))
			break
		}
	}
	return strings.Join(strings.Fields(t), " ")
}

// headingish 判断一行像不像章节标题：`# ` 前缀 / 全大写标题 / 已知 section 名。
// 作用：拼行只允许发生在正文连续行之间，标题行不得与下一行拼成一段（否则会把
// heading 行当成 summary/bullet 的起始行，行号整体前移）。
func headingish(raw string) bool {
	t := strings.TrimSpace(raw)
	if t == "" {
		return false
	}
	if strings.HasPrefix(t, "#") {
		return true
	}
	if isUpperHeading(t) || isSectionLine(t) {
		return true
	}
	return false
}

// findUnitLine 在原文行序列中从 start 之后顺序查找 probe。
//
// 规则（r43b 实测修正）：
//   - 先单行匹配：命中返回 (i+1, i+1)；下一次从同一行继续（同一行可承载多个 unit）；
//   - 只有**连续非空行**才允许拼成一段（硬换行）；遇到空行立即 break——
//     空行是段落边界，跨空行拼接会让 heading 命中前面无关行（实测 R001 从 5 变成 2）；
//   - 仍找不到 → (0,0)，调用方给 warning。
func findUnitLine(lines []string, probe string, start int) (int, int, int) {
	p := normLine(probe)
	if p == "" {
		return 0, 0, start
	}
	match := func(s string) bool {
		if s == "" {
			return false
		}
		if strings.Contains(s, p) {
			return true
		}
		// 反向包含只用于「整段长文本里的一行短文」这种极端情况；加长度门槛防误配。
		return len(s) >= 20 && len(p) >= len(s) && strings.Contains(p, s)
	}
	// Pass 1：单行匹配优先。正文 bullet/summary 基本都独占一行，先扫单行可避免把
	// 上一行 entry heading / 日期行拼进来（实测 R009 从 17 前移到 15 的根因）。
	for i := start; i < len(lines); i++ {
		line := normLine(lines[i])
		if line == "" {
			continue
		}
		if match(line) {
			return i + 1, i + 1, i
		}
	}
	// Pass 2：硬换行拼接（仅连续非空、非标题行；遇到空行/标题立即停）。
	for i := start; i < len(lines); i++ {
		line := normLine(lines[i])
		if line == "" || headingish(lines[i]) {
			continue
		}
		joined := line
		for j := i + 1; j < len(lines) && j < i+4; j++ {
			nj := normLine(lines[j])
			if nj == "" {
				break // 空行 = 段落边界：禁止跨空行拼接
			}
			if headingish(lines[j]) {
				break // 不把下一段标题拼进上一段
			}
			joined += " " + nj
			if match(joined) {
				return i + 1, j + 1, j
			}
		}
	}
	return 0, 0, start
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func joinNonEmpty(sep string, vals ...string) string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			out = append(out, strings.TrimSpace(v))
		}
	}
	return strings.Join(out, sep)
}

func entryDates(e ParseEntry) string {
	if strings.TrimSpace(e.RawDates) != "" {
		return strings.TrimSpace(e.RawDates)
	}
	end := e.End
	if e.Current || strings.EqualFold(end, "present") {
		end = "Present"
	}
	switch {
	case e.Start != "" && end != "":
		return e.Start + " – " + end
	case e.Start != "":
		return e.Start
	default:
		return end
	}
}

// entryHeadingText 各 section 的 entry_heading 文本（契约 §3）。
func entryHeadingText(sectionType string, e ParseEntry) string {
	dates := entryDates(e)
	switch sectionType {
	case "experience":
		return joinNonEmpty(" — ", e.Company, e.Title) + parenDates(dates)
	case "projects":
		return joinNonEmpty(" — ", e.Name, e.Role) + parenDates(dates)
	case "education":
		deg := joinNonEmpty(", ", e.Degree, e.Major)
		return joinNonEmpty(" — ", e.Institution, deg) + parenDates(dates)
	case "leadership", "volunteer":
		return joinNonEmpty(" — ", e.Organization, e.Role) + parenDates(dates)
	case "certifications":
		return joinNonEmpty(" | ", e.Name, e.Issuer, e.Date)
	case "awards":
		return joinNonEmpty(" | ", e.Name, e.Issuer, e.Date, e.Context)
	case "publications":
		return joinNonEmpty(" | ", e.Title, e.Venue, e.Date)
	case "languages":
		if strings.TrimSpace(e.Proficiency) != "" {
			return fmt.Sprintf("%s (%s)", e.Language, e.Proficiency)
		}
		return e.Language
	default:
		return joinNonEmpty(" — ", firstNonEmpty(e.Name, e.Company, e.Institution, e.Organization), e.Title)
	}
}

func parenDates(d string) string {
	if strings.TrimSpace(d) == "" {
		return ""
	}
	return " (" + d + ")"
}

func entryProbe(e ParseEntry) string {
	return firstNonEmpty(e.Company, e.Name, e.Institution, e.Organization, e.Title, e.Language)
}

// flattenSections 模型 sections → units（契约 §3 的生成规则）+ 行号。
func flattenSections(sections []ParseSection, rawText string) ([]Unit, []ParseWarning) {
	lines := strings.Split(rawText, "\n")
	units := make([]Unit, 0, len(sections)*4)
	warnings := []ParseWarning{}
	seq := 0
	searchFrom := 0
	nextID := func() string {
		seq++
		if seq > 999 {
			return "R" + pad4(seq)
		}
		return "R" + pad3(seq)
	}
	add := func(section, kind, text, parent, probe string) Unit {
		u := Unit{ID: nextID(), Seq: seq, Section: section, Kind: kind, Text: strings.TrimSpace(text), ParentID: parent}
		sl, el, next := findUnitLine(lines, probe, searchFrom)
		if sl > 0 {
			u.SourceStartLine, u.SourceEndLine = sl, el
			searchFrom = next
			if kind == "heading" {
				searchFrom = next + 1 // 标题独占一行：正文从下一行开始找
			}
		} else {
			warnings = append(warnings, ParseWarning{Code: "other", Section: section,
				Message: "line_not_found", Excerpt: capRunes(strings.TrimSpace(text), 80)})
		}
		units = append(units, u)
		return u
	}

	for _, sec := range sections {
		bucket := parseSectionBucket[strings.ToLower(strings.TrimSpace(sec.Type))]
		if bucket == "" {
			bucket = "other"
		}
		heading := strings.TrimSpace(sec.Heading)
		if heading != "" {
			add(bucket, "heading", "# "+heading, "", heading)
		}
		switch strings.ToLower(strings.TrimSpace(sec.Type)) {
		case "summary":
			if t := strings.TrimSpace(sec.Text); t != "" {
				add(bucket, "summary", t, "", firstWords(t, 8))
			}
		case "skills":
			for _, g := range sec.Groups {
				items := make([]string, 0, len(g.Items))
				for _, it := range g.Items {
					if t := strings.TrimSpace(it); t != "" {
						items = append(items, t)
					}
				}
				if len(items) == 0 {
					continue
				}
				text := strings.Join(items, ", ")
				if g.Group != "" {
					text = strings.TrimSpace(g.Group) + ": " + text
				}
				probe := items[0]
				if g.Group != "" {
					probe = g.Group
				}
				add(bucket, "skills", text, "", probe)
			}
		case "additional":
			if t := strings.TrimSpace(sec.Text); t != "" {
				add(bucket, "paragraph", t, "", firstWords(t, 8))
			}
		case "experience", "projects", "education", "leadership", "volunteer":
			for _, e := range sec.Entries {
				h := entryHeadingText(strings.ToLower(strings.TrimSpace(sec.Type)), e)
				if strings.TrimSpace(h) == "" {
					continue
				}
				head := add(bucket, "entry_heading", h, "", entryProbe(e))
				for _, b := range e.Bullets {
					if t := strings.TrimSpace(b.Text); t != "" {
						add(bucket, "bullet", t, head.ID, t)
					}
				}
			}
		default: // certifications / awards / publications / languages / unknown
			for _, e := range sec.Entries {
				h := entryHeadingText(strings.ToLower(strings.TrimSpace(sec.Type)), e)
				if strings.TrimSpace(h) == "" {
					continue
				}
				add(bucket, "entry", h, "", entryProbe(e))
			}
		}
	}
	return units, warnings
}

// buildDisplay 契约 §3 的 display.numbered_lines（显示序号连续，与原文行号分开）。
func buildDisplay(units []Unit) map[string]any {
	rows := make([]map[string]any, 0, len(units))
	for i, u := range units {
		rows = append(rows, map[string]any{"no": i + 1, "unit_id": u.ID, "text": u.Text})
	}
	return map[string]any{"numbered_lines": rows}
}

// parseResultFromMap 模型 JSON → 强类型（缺字段容错）。
func parseResultFromMap(raw map[string]any) (ParseResult, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return ParseResult{}, err
	}
	var pr ParseResult
	if err := json.Unmarshal(b, &pr); err != nil {
		return ParseResult{}, err
	}
	return pr, nil
}

// extractJSONObject 去掉 code fence/前后说明，取第一个 { 到最后一个 }。
func extractJSONObject(text string) (map[string]any, error) {
	t := strings.TrimSpace(text)
	if i := strings.Index(t, "```"); i >= 0 {
		t = t[i+3:]
		t = strings.TrimPrefix(t, "json")
		t = strings.TrimPrefix(t, "JSON")
		if j := strings.Index(t, "```"); j >= 0 {
			t = t[:j]
		}
	}
	start := strings.Index(t, "{")
	end := strings.LastIndex(t, "}")
	if start < 0 || end <= start {
		return nil, fmt.Errorf("parse: 输出中没有 JSON 对象")
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(t[start:end+1]), &m); err != nil {
		return nil, fmt.Errorf("parse: JSON 不合法: %w", err)
	}
	if len(m) == 0 {
		return nil, fmt.Errorf("parse: JSON 为空对象")
	}
	return m, nil
}

func hasNotResume(ws []ParseWarning) bool {
	for _, w := range ws {
		if strings.EqualFold(strings.TrimSpace(w.Code), "not_resume") {
			return true
		}
	}
	return false
}

// ParseOnly 调一次解析模型并扁平化（不落库；学生线复用）。
// 失败语义：JSON 两次失败 → 规则兜底（Fallback=true）；not_resume → *NotResumeError。
func (s *Service) ParseOnly(ctx context.Context, accountID, rawText string, langs ...string) (*ParseOutcome, error) {
	lang := LangEnglish
	if len(langs) > 0 {
		lang = normalizeLangCode(langs[0])
		if lang == "" {
			lang = LangEnglish
		}
	}
	parseSlot := ParseSlotForLanguage(lang)
	text := normalizeParseText(rawText)
	if strings.TrimSpace(text) == "" {
		return nil, &BadInputError{Msg: "简历文本为空"}
	}
	// 规则清洗同时给出 profile（姓名/联系方式）与兜底 units；解析成功时 units 用模型结果。
	cleaned, _, prof := Clean(text)
	out := &ParseOutcome{ParseVersion: ParseVersion, Profile: prof, Cleaned: cleaned}

	embed := resumeParseTemplate
	if parseSlot == "RESUME_PARSE_ZH" {
		embed = resumeParseTemplateZH
	}
	tmpl, ver := s.promptTemplate(parseSlot, embed)
	out.PromptVersion = promptSourceLabel(ver)
	// r43b：超长简历不静默截断——超过 24000 字符给 truncated warning（客户端解析页黄色提示）。
	parseText, truncWarnings := text, []ParseWarning{}
	if len([]rune(text)) > 24000 {
		parseText = capRunes(text, 24000)
		truncWarnings = append(truncWarnings, ParseWarning{
			Code: "truncated", Message: "resume truncated to 24000 characters for parsing",
			Excerpt: "原始长度 " + fmt.Sprint(len([]rune(text))) + " 字",
		})
	}
	prompt := renderPrompt(tmpl, map[string]string{
		"RESUME_TEXT":   sanitize(parseText),
		"LANGUAGE_HINT": "auto (detect from the resume; en or zh)",
	})

	var raw map[string]any
	var perr error
	if s.LLM == nil {
		perr = fmt.Errorf("parse: llm unavailable")
	} else {
		for attempt := 0; attempt < 2; attempt++ {
			p := prompt
			if attempt == 1 {
				p += "\n\nYour previous output was not valid JSON. Return ONLY one minified JSON object, no markdown, no explanation."
			}
			resp, err := s.LLM.CompleteText(ctx, accountID, parseSlot, p, "Return the JSON now.", 8192, 0)
			if err != nil {
				perr = err
				continue
			}
			raw, perr = extractJSONObject(resp.Text)
			if perr == nil {
				break
			}
			logParseWarn("JSON 解析失败 attempt=%d: %v", attempt+1, perr)
		}
	}

	if perr == nil {
		pr, verr := parseResultFromMap(raw)
		if verr != nil {
			perr = verr
		} else if hasNotResume(pr.Warnings) || len(pr.Sections) == 0 {
			return nil, &NotResumeError{Msg: "这看起来不是简历，请检查粘贴内容"}
		} else {
			out.Profile = mergeParseProfile(out.Profile, pr.Contact)
			units, lineWarnings := flattenSections(pr.Sections, text)
			warnings := append([]ParseWarning{}, truncWarnings...)
			warnings = append(warnings, pr.Warnings...)
			warnings = append(warnings, lineWarnings...)
			warnings = append(warnings, verifyUnitText(units, text)...)
			out.Units = units
			out.Warnings = warnings
			out.Display = buildDisplay(units)
			out.Parse = buildParsePayload(raw, warnings, false)
			out.Parse["prompt_version"] = out.PromptVersion
			return out, nil
		}
	}

	// 兜底：规则切分（fallback=true），保证 P1 仍可消费。
	units := Split(cleaned)
	if len(units) == 0 {
		return nil, &BadInputError{Msg: "简历文本无法切分（有效行太少）"}
	}
	log.Printf("[resume] parse fallback（AI 解析失败，使用规则切分）: %v", perr)
	warnings := append([]ParseWarning{}, truncWarnings...)
	warnings = append(warnings, ParseWarning{Code: "parse_fallback", Message: "AI parse unavailable — basic split only",
		Excerpt: capRunes(perr.Error(), 240)})
	warnings = append(warnings, verifyUnitText(units, text)...)
	out.Units = units
	out.Warnings = warnings
	out.Fallback = true
	out.Display = buildDisplay(units)
	out.Parse = buildParsePayload(map[string]any{
		"schema_version": ParseVersion, "language": "", "contact": map[string]any{},
		"sections": []any{}, "completeness": map[string]any{},
	}, warnings, true)
	out.Parse["prompt_version"] = out.PromptVersion
	return out, nil
}

// buildParsePayload API/persist 的 parse 对象（模型输出 + 服务端补充）。
func buildParsePayload(raw map[string]any, warnings []ParseWarning, fallback bool) map[string]any {
	out := map[string]any{}
	for k, v := range raw {
		out[k] = v
	}
	out["schema_version"] = firstNonEmpty(asString(raw["schema_version"]), ParseVersion)
	out["parse_version"] = ParseVersion
	out["warnings"] = warnings
	out["fallback"] = fallback
	if _, ok := out["contact"]; !ok {
		out["contact"] = map[string]any{}
	}
	if _, ok := out["sections"]; !ok {
		out["sections"] = []any{}
	}
	return out
}

// verifyUnitText 契约 §4.3：unit 文本（归一化后）应在原文出现；不命中保留但标 warning。
// 只校验逐字内容类 unit（summary/bullet/skills/paragraph），entry_heading 是服务端拼的，跳过。
func verifyUnitText(units []Unit, rawText string) []ParseWarning {
	hay := normLine(strings.ReplaceAll(rawText, "\n", " "))
	warnings := []ParseWarning{}
	for _, u := range units {
		if u.Kind == "heading" || u.Kind == "entry_heading" || u.Kind == "entry" {
			continue
		}
		needle := normLine(u.Text)
		if needle == "" {
			continue
		}
		// skills 文本形如 "Languages: Python, Go"，原文可能分行 → 用第一段做探针。
		if i := strings.Index(needle, ": "); i > 0 && u.Kind == "skills" {
			needle = needle[i+2:]
			if j := strings.Index(needle, ", "); j > 0 {
				needle = needle[:j]
			}
		}
		if !strings.Contains(hay, needle) {
			warnings = append(warnings, ParseWarning{Code: "other", Section: u.Section,
				Message: "unverified_text", Excerpt: capRunes(u.Text, 80)})
		}
	}
	return warnings
}

func asString(v any) string { s, _ := v.(string); return s }

// logParseWarn 解析告警（只在 JSON 失败/重试时打印，便于线上定位）。
func logParseWarn(format string, args ...any) { log.Printf("[resume] parse: "+format, args...) }

// ParseAndSnapshot 解析并落快照（同账号同 text_hash 复用；不写 resume_history）。
func (s *Service) ParseAndSnapshot(ctx context.Context, accountID, source, fileName, text string, langs ...string) (*ParsedSnapshot, error) {
	norm := NormalizedParseText(text)
	if strings.TrimSpace(norm) == "" {
		return nil, &BadInputError{Msg: "简历文本为空"}
	}
	hash := ParseTextHash(norm)
	// 去重：同账号同文本只保留一个快照（ephemeral 并发下取最新一条，幂等够用）。
	var existingID, parseJSON, unitsJSON, profJSON, notes, createdAt string
	err := s.DB.QueryRow(`SELECT id, COALESCE(parse_json,'{}'), COALESCE(units_json,'[]'), COALESCE(profile_json,'{}'),
		COALESCE(preprocessing_notes,''), created_at FROM resume_snapshots
		WHERE account_id=? AND text_hash=? ORDER BY created_at DESC, rowid DESC LIMIT 1`, accountID, hash).
		Scan(&existingID, &parseJSON, &unitsJSON, &profJSON, &notes, &createdAt)
	if err == nil && existingID != "" {
		snap, rerr := parsedSnapshotFromRow(existingID, parseJSON, unitsJSON, profJSON, notes, createdAt, true)
		if rerr != nil {
			return nil, rerr
		}
		// r62：复用快照同样要回填账号 profile。这里以前直接 return——第二次粘贴同一份
		// 简历时既不再解析、也不再回填，账号 profile 里的 email/phone/links 一旦为空
		// 就永远补不上，最终导出的简历丢联系方式。
		// 旧快照的 profile_json 可能只有 name（r45b 之前写入，或上一轮回填失败），
		// 用 parse_json.contact 兜底一轮；每一步都只填空，不覆盖用户已改的值。
		if contact, ok := snap.Parse["contact"].(map[string]any); ok {
			snap.Profile = mergeParseProfile(snap.Profile, contact)
		}
		// r62：响应里的 profile 必须是账号**当前** profile（合并后），不能用快照里的
		// 纯解析值——否则客户端拿它保存会把用户手改的邮箱/电话/headline/链接回滚。
		snap.Profile = s.backfillProfile(accountID, snap.Profile)
		return snap, nil
	}

	out, err := s.ParseOnly(ctx, accountID, norm, langs...)
	if err != nil {
		return nil, err
	}
	// profile：按字段 fill-only（r45b）——已有 name 不再阻断 email/phone/location/links 回填；
	// 任何字段都不覆盖用户已有值（姓名/邮箱/电话/地点/链接/work authorization 各自判断）。
	// r62：返回合并后的账号 profile（而不是纯解析结果），客户端据此预填/保存才不会回滚用户手改值。
	mergedProfile := s.backfillProfile(accountID, out.Profile)
	notesText := ""
	if out.Fallback {
		notesText = "parse_fallback; 规则切分"
	}
	snapID := newID("sn_")
	if _, err := s.DB.Exec(`INSERT INTO resume_snapshots
		(id,account_id,source_history_id,cleaned_text,preprocessing_notes,profile_json,units_json,parse_json,text_hash,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		snapID, accountID, "", norm, notesText, marshal(out.Profile), marshal(out.Units),
		marshal(out.Parse), hash, nowISO()); err != nil {
		return nil, err
	}
	for _, u := range out.Units {
		_, _ = s.DB.Exec(`INSERT OR REPLACE INTO resume_units(snapshot_id,id,seq,section,kind,text,parent_id) VALUES(?,?,?,?,?,?,?)`,
			snapID, u.ID, u.Seq, u.Section, u.Kind, u.Text, u.ParentID)
	}
	s.emit("resume_parse_completed", accountID, map[string]any{
		"snapshot_id": snapID, "units": len(out.Units), "fallback": out.Fallback,
		"warnings": len(out.Warnings), "source": enumProp(source, "paste"),
	})
	_ = fileName
	return &ParsedSnapshot{
		SnapshotID: snapID, Parse: out.Parse, Units: out.Units, Display: out.Display,
		Warnings: out.Warnings, Fallback: out.Fallback, ParseVersion: out.ParseVersion,
		PromptVersion: out.PromptVersion, Profile: mergedProfile, CreatedAt: nowISO(),
	}, nil
}

// backfillProfile 把解析出的姓名/联系方式按字段补进账号 profile：只填空，
// 绝不覆盖用户已改过的值（姓名/邮箱/电话/地点/链接/work authorization 各自判断）。
// 新解析与快照复用两条路径都必须调用——解析成功 ≠ 账号 profile 已落库。
// 返回值是合并后的账号 profile（无变化时即现有 profile），HTTP 层直接把它回给客户端，
// 保证 `/api/resume/parse` 响应的 profile 一定是「账号当前 profile」。
func (s *Service) backfillProfile(accountID string, parsed Profile) Profile {
	existing, err := s.GetProfile(accountID)
	if err != nil {
		existing = Profile{}
	}
	merged, changed := fillProfileOnly(existing, parsed)
	if !changed {
		return merged
	}
	if err := s.SaveProfile(accountID, merged); err != nil {
		logParseWarn("profile 回填失败: %v", err)
		return existing
	}
	return merged
}

// ParsedSnapshot 解析接口的返回体（HTTP 层直接序列化）。
type ParsedSnapshot struct {
	SnapshotID    string         `json:"snapshot_id"`
	Parse         map[string]any `json:"parse"`
	Units         []Unit         `json:"units"`
	Display       map[string]any `json:"display"`
	Warnings      []ParseWarning `json:"warnings"`
	Fallback      bool           `json:"fallback"`
	ParseVersion  string         `json:"parse_version"`
	PromptVersion string         `json:"prompt_version"`
	Profile       Profile        `json:"-"`
	Reused        bool           `json:"reused"`
	CreatedAt     string         `json:"created_at"`
}

func parsedSnapshotFromRow(id, parseJSON, unitsJSON, profJSON, notes, createdAt string, reused bool) (*ParsedSnapshot, error) {
	out := &ParsedSnapshot{SnapshotID: id, Reused: reused, CreatedAt: createdAt, ParseVersion: ParseVersion}
	_ = json.Unmarshal([]byte(parseJSON), &out.Parse)
	_ = json.Unmarshal([]byte(unitsJSON), &out.Units)
	_ = json.Unmarshal([]byte(profJSON), &out.Profile)
	if out.Profile.Contacts == nil {
		out.Profile.Contacts = []Contact{}
	}
	if out.Profile.Links == nil {
		out.Profile.Links = []Link{}
	}
	if out.Parse == nil {
		out.Parse = map[string]any{"schema_version": ParseVersion, "sections": []any{}, "warnings": []any{}}
	}
	out.Warnings = parseWarningsOf(out.Parse)
	out.Fallback, _ = out.Parse["fallback"].(bool)
	out.Display = buildDisplay(out.Units)
	if v, ok := out.Parse["prompt_version"].(string); ok {
		out.PromptVersion = v
	}
	_ = notes
	return out, nil
}

func parseWarningsOf(parse map[string]any) []ParseWarning {
	out := []ParseWarning{}
	arr, _ := parse["warnings"].([]any)
	for _, it := range arr {
		m, _ := it.(map[string]any)
		if m == nil {
			continue
		}
		w := ParseWarning{Code: asString(m["code"]), Section: asString(m["section"]),
			Message: asString(m["message"]), Excerpt: asString(m["excerpt"])}
		out = append(out, w)
	}
	return out
}
