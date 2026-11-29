package resume

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"strings"

	"pivotpath/server/internal/runtimecfg"
)

//go:embed prompts/p1_review_en.txt
var p1Template string

//go:embed prompts/p2_rewrite_en.txt
var p2Template string

//go:embed prompts/align_jd_en.txt
var alignJDTemplate string

//go:embed prompts/align_light_en.txt
var alignLightTemplate string

//go:embed prompts/align_jd_zh.txt
var alignJDTemplateZH string

//go:embed prompts/align_light_zh.txt
var alignLightTemplateZH string

//go:embed prompts/direction_explore_en.txt
var directionTemplate string

//go:embed prompts/brag_organize_en.txt
var bragOrganizeTemplate string

// r43b：简历解析（us_resume_1.0）。模型只抽取 sections；unit/行号由服务端生成
// （见 R43-RESUME-PARSE-CONTRACT.md）。提示词正文由产品/验证脚本维护，代码不改写。
//
//go:embed prompts/resume_parse_en.txt
var resumeParseTemplate string

/* ---------- 运行时 prompt（DB 优先，go:embed 兜底） ---------- */

// promptVersionID 当前运行时实际读取的 prompt 版本 ID：优先 prompt_versions.active 的非空 body；
// 没有 DB 行/body 为空时返回 embed:<slot>，便于 review_runs/rewrite_runs 追溯而不是只写死 "4.3"。
func (s *Service) promptVersionID(slot string) string {
	if s == nil || s.DB == nil {
		return "embed:" + strings.ToLower(slot)
	}
	var id, body string
	if err := s.DB.QueryRow(`SELECT id,COALESCE(body,'') FROM prompt_versions
		WHERE slot=? AND status='active' ORDER BY version DESC LIMIT 1`, slot).Scan(&id, &body); err == nil && strings.TrimSpace(body) != "" {
		return id
	}
	return "embed:" + strings.ToLower(slot)
}

// promptTemplate 返回本次调用应使用的模板：
//  1. prompt_versions 当前 active 的非空 body（后台配置中心可编辑/发布）；
//  2. 否则回退 go:embed 模板。
//
// 版本 ID 为空表示用了 embed；调用方把它写进日志，便于验证“发布后下一次调用生效”。
func (s *Service) promptTemplate(slot, embed string) (tmpl, versionID string) {
	if body, id, ok := runtimecfg.ActivePromptBody(s.DB, slot); ok {
		return body, id
	}
	return embed, ""
}

// promptSourceLabel 日志标签：embed 或 db:<prompt_versions.id>。
func promptSourceLabel(versionID string) string {
	if strings.TrimSpace(versionID) == "" {
		return "embed"
	}
	return "db:" + versionID
}

func renderPrompt(tmpl string, vars map[string]string) string {
	out := tmpl
	for k, v := range vars {
		out = strings.ReplaceAll(out, "{{"+k+"}}", v)
	}
	return out
}

// sanitize 把用户内容里的 closing tag 转义，避免 prompt 注入/提前闭合。
func sanitize(s string) string {
	for _, tag := range []string{"CANDIDATE_RESUME_UNITS", "PREPROCESSING_NOTES", "JOB_DESCRIPTION", "COMPANY_NAME",
		"JOB_TITLE", "OPTIONAL_CANDIDATE_CONTEXT", "OPTIONAL_VERIFIED_COMPANY_INFORMATION",
		"EXTERNAL_RESEARCH_AUTHORIZATION", "PROFILE", "TARGET", "RESUME_UNITS", "APPROVED_OPERATIONS",
		"CANDIDATE_ANSWERS", "DO_NOT_CHANGE", "TERMS_NOT_TO_CLAIM", "KEYWORD_GUIDANCE",
		"STRUCTURE_GUIDANCE", "EMPHASIS_HINTS", "REQUIRED_KEYWORDS", "MASTER_RESUME", "JD_TEXT", "RESUME_TEXT", "TARGET_CONTEXT", "OUTPUT_LANGUAGE", "JOB_DESCRIPTION"} {
		s = strings.ReplaceAll(s, "</"+tag+">", "&lt;/"+tag+"&gt;")
	}
	return s
}

func unitsText(units []Unit) string {
	var b strings.Builder
	for _, u := range units {
		b.WriteString("[")
		b.WriteString(u.ID)
		b.WriteString("] ")
		b.WriteString(capRunes(u.Text, 2000))
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// BuildP1Input 兼容入口（r17 及以前的单测/调用方）：默认英文报告 + 英文简历。
func (s *Service) BuildP1Input(sn *Snapshot, targetRole, company, jd, candidateContext, bragContext string) string {
	return s.BuildP1InputForLanguage(sn, targetRole, company, jd, candidateContext, bragContext, LangEnglish, LangEnglish)
}

// P1SlotForLanguage 语言 → P1 槽位（r52a：en/zh 单语言）。
func P1SlotForLanguage(lang string) string {
	if normalizeLangCode(lang) == LangChinese {
		return "P1_REVIEW_ZH"
	}
	return "P1_REVIEW_EN"
}

// P2SlotForLanguage 语言 → P2 槽位。
func P2SlotForLanguage(lang string) string {
	if normalizeLangCode(lang) == LangChinese {
		return "P2_REWRITE_ZH"
	}
	return "P2_REWRITE_EN"
}

// ParseSlotForLanguage 语言 → 简历解析槽位。
func ParseSlotForLanguage(lang string) string {
	if normalizeLangCode(lang) == LangChinese {
		return "RESUME_PARSE_ZH"
	}
	return "RESUME_PARSE_EN"
}

// BuildP1InputForLanguage r18：按报告语言/简历语言渲染 P1 提示词。
func (s *Service) BuildP1InputForLanguage(sn *Snapshot, targetRole, company, jd, candidateContext, bragContext, reportLang, resumeLang string) string {
	reportLang, resumeLang, _ = NormalizeLanguages(reportLang, resumeLang, "")
	vars := map[string]string{
		"CANDIDATE_RESUME_UNITS":                sanitize(unitsText(sn.Units)),
		"PREPROCESSING_NOTES":                   sanitize(sn.PreprocessingNotes),
		"JOB_DESCRIPTION":                       sanitize(jd),
		"COMPANY_NAME":                          sanitize(company),
		"JOB_TITLE":                             sanitize(targetRole),
		"OPTIONAL_CANDIDATE_CONTEXT":            sanitize(buildCandidateContext(candidateContext, bragContext)),
		"OPTIONAL_VERIFIED_COMPANY_INFORMATION": "",
		"EXTERNAL_RESEARCH_AUTHORIZATION":       "NO",
		// r18：报告语言 / 最终简历语言（P1 提示词语言规则变量）。
		"REPORT_LANGUAGE":       ReportLanguageName(reportLang),
		"REPORT_LANGUAGE_CODE":  ReportLanguageCode(reportLang),
		"RESUME_LANGUAGE":       ResumeLanguageName(resumeLang),
		"REPORT_LANGUAGE_RULES": ReportLanguageRules(reportLang, resumeLang),
	}
	slot := P1SlotForLanguage(resumeLang)
	embed := p1Template
	if slot == "P1_REVIEW_ZH" {
		embed = p1TemplateZH
	}
	tmpl, ver := s.promptTemplate(slot, embed)
	out := renderPrompt(tmpl, vars)
	log.Printf("[resume] P1 input prompt=%s source=%s report_language=%s resume_language=%s",
		slot, promptSourceLabel(ver), reportLang, resumeLang)
	return out
}

func buildCandidateContext(userCtx, brag string) string {
	var b strings.Builder
	if strings.TrimSpace(userCtx) != "" {
		b.WriteString("CANDIDATE-PROVIDED CONTEXT (not verified):\n")
		b.WriteString(strings.TrimSpace(userCtx))
	}
	if strings.TrimSpace(brag) != "" {
		capped, _ := capTokens(strings.TrimSpace(brag), 5000)
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(capped)
	}
	return b.String()
}

// P2Input P2 10-block 输入快照（存 rewrite_runs.p2_input_json）。
type P2Input struct {
	ResumeUnits        string `json:"RESUME_UNITS"`
	Profile            any    `json:"PROFILE"`
	Target             any    `json:"TARGET"`
	ApprovedOperations any    `json:"APPROVED_OPERATIONS"`
	CandidateAnswers   any    `json:"CANDIDATE_ANSWERS"`
	DoNotChange        any    `json:"DO_NOT_CHANGE"`
	TermsNotToClaim    any    `json:"TERMS_NOT_TO_CLAIM"`
	KeywordGuidance    any    `json:"KEYWORD_GUIDANCE"`
	StructureGuidance  any    `json:"STRUCTURE_GUIDANCE"`
	EmphasisHints      any    `json:"EMPHASIS_HINTS"`
	// RequiredKeywords P2 前的关键词列表（唯一来源：P1 terms_not_to_claim；材料/通用句在 rewrite 前组装）：
	// term/variants/gap_statement/priority/user_material。
	// P2 硬规则 P10 要求每一项都出现在最终简历里；服务端随后还会做一次确定性覆盖校验（零成本兜底）。
	RequiredKeywords any `json:"REQUIRED_KEYWORDS"`
}

// p2SourceToVar 把 P2 Input Map 的 source 标识映射到 P2Input 的 block key。
// 支持后台约定的来源名（resume_units/profile/target/approved_operations/answers/
// do_not_change/terms/keyword_guidance/structure_guidance/emphasis_hints）。
var p2SourceToVar = map[string]string{
	"resume_units":        "RESUME_UNITS",
	"profile":             "PROFILE",
	"target":              "TARGET",
	"jd":                  "TARGET",
	"approved_operations": "APPROVED_OPERATIONS",
	"operations":          "APPROVED_OPERATIONS",
	"answers":             "CANDIDATE_ANSWERS",
	"candidate_answers":   "CANDIDATE_ANSWERS",
	"do_not_change":       "DO_NOT_CHANGE",
	"terms":               "TERMS_NOT_TO_CLAIM",
	"terms_not_to_claim":  "TERMS_NOT_TO_CLAIM",
	"keyword_guidance":    "KEYWORD_GUIDANCE",
	"structure_guidance":  "STRUCTURE_GUIDANCE",
	"emphasis_hints":      "EMPHASIS_HINTS",
}

// p2BlockRE 每个 canonical block 的 <KEY>...</KEY> 片段（用于校验模板 materials 区只有这些块）。
var p2BlockRE = func() map[string]*regexp.Regexp {
	m := make(map[string]*regexp.Regexp, len(runtimecfg.CanonicalP2Keys))
	for _, k := range runtimecfg.CanonicalP2Keys {
		m[k] = regexp.MustCompile(`(?s)<` + k + `>.*?</` + k + `>`)
	}
	return m
}()

// RenderP2Input 渲染 P2 prompt：
//   - prompt 模板优先取 prompt_versions 当前 active body，其次 go:embed；
//   - 若 p2_input_map_versions 有已发布且合法的版本，按 map 的顺序/启用禁用/source
//     重建模板的 MATERIALS 区；无版本/非法/模板缺 10-block 标记时按模板原顺序渲染（r7 行为）。
func (s *Service) RenderP2Input(in P2Input) string {
	return s.RenderP2InputForLanguage(in, LangEnglish)
}

// RenderP2InputForLanguage r52a：按简历语言选 P2 槽位（en/zh 单语言）。
func (s *Service) RenderP2InputForLanguage(in P2Input, lang string) string {
	vars := map[string]string{
		"RESUME_UNITS":        sanitize(in.ResumeUnits),
		"PROFILE":             sanitize(mustJSON(in.Profile)),
		"TARGET":              sanitize(mustJSON(in.Target)),
		"APPROVED_OPERATIONS": sanitize(mustJSON(in.ApprovedOperations)),
		"CANDIDATE_ANSWERS":   sanitize(mustJSON(in.CandidateAnswers)),
		"DO_NOT_CHANGE":       sanitize(mustJSON(in.DoNotChange)),
		"TERMS_NOT_TO_CLAIM":  sanitize(mustJSON(in.TermsNotToClaim)),
		"KEYWORD_GUIDANCE":    sanitize(mustJSON(in.KeywordGuidance)),
		"STRUCTURE_GUIDANCE":  sanitize(mustJSON(in.StructureGuidance)),
		"EMPHASIS_HINTS":      sanitize(mustJSON(in.EmphasisHints)),
		"REQUIRED_KEYWORDS":   sanitize(mustJSON(requiredKeywordsOrEmpty(in.RequiredKeywords))),
	}
	slot := P2SlotForLanguage(lang)
	embed := p2Template
	if slot == "P2_REWRITE_ZH" {
		embed = p2TemplateZH
	}
	tmpl, ver := s.promptTemplate(slot, embed)
	out, mapInfo := s.renderP2Materials(tmpl, vars)
	log.Printf("[resume] P2 input prompt=%s source=%s map=%s", slot, promptSourceLabel(ver), mapInfo)
	return out
}

// renderP2Materials 按已发布的 P2 Input Map 重建 MATERIALS 区；返回 (prompt, 说明)。
func (s *Service) renderP2Materials(tmpl string, vars map[string]string) (string, string) {
	m, err := runtimecfg.PublishedP2Map(s.DB)
	if err != nil {
		return renderPrompt(tmpl, vars), "invalid(fallback-default)"
	}
	if m == nil {
		return renderPrompt(tmpl, vars), "none(fallback-default)"
	}
	start, end, ok := p2MaterialRegion(tmpl)
	if !ok {
		return renderPrompt(tmpl, vars), fmt.Sprintf("v%d(no-block-markers,fallback-template)", m.Version)
	}
	parts := make([]string, 0, len(m.Blocks))
	order := make([]string, 0, len(m.Blocks))
	for _, b := range m.Blocks {
		if !b.Enabled {
			continue
		}
		content := vars[b.Key]
		if b.Source != "" {
			if varKey, known := p2SourceToVar[b.Source]; known {
				if v, exists := vars[varKey]; exists {
					content = v
				}
			}
		}
		parts = append(parts, "<"+b.Key+">\n"+content+"\n</"+b.Key+">")
		order = append(order, b.Key)
	}
	rendered := renderPrompt(tmpl[:start], vars) + strings.Join(parts, "\n\n") + renderPrompt(tmpl[end:], vars)
	return rendered, fmt.Sprintf("v%d:%s", m.Version, strings.Join(order, ","))
}

// p2MaterialRegion 找到模板里 10 个 <KEY>...</KEY> 块构成的连续区域。
// 仅当该区域除这些块与空白外没有其它内容时才返回 ok，避免误删模板指令。
func p2MaterialRegion(tmpl string) (start, end int, ok bool) {
	start, end = -1, -1
	for _, key := range runtimecfg.CanonicalP2Keys {
		open, close := "<"+key+">", "</"+key+">"
		i := strings.Index(tmpl, open)
		j := strings.LastIndex(tmpl, close)
		if i < 0 || j < 0 || j < i {
			return 0, 0, false
		}
		if start < 0 || i < start {
			start = i
		}
		if j+len(close) > end {
			end = j + len(close)
		}
	}
	middle := tmpl[start:end]
	for _, key := range runtimecfg.CanonicalP2Keys {
		middle = p2BlockRE[key].ReplaceAllString(middle, "")
	}
	if strings.TrimSpace(middle) != "" {
		return 0, 0, false
	}
	return start, end, true
}

// requiredKeywordsOrEmpty nil 时传空数组：P2 的 <REQUIRED_KEYWORDS> 块永远是合法 JSON 数组，
// 避免 "null" 让模型以为没有约束。
func requiredKeywordsOrEmpty(v any) any {
	if v == nil {
		return []any{}
	}
	switch x := v.(type) {
	case []RequiredKeyword:
		if len(x) == 0 {
			return []any{}
		}
	case []any:
		if len(x) == 0 {
			return []any{}
		}
	}
	return v
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}

// r52a：中文单语言槽位（runtime embed）。
//
//go:embed prompts/p1_review_zh.txt
var p1TemplateZH string

//go:embed prompts/p2_rewrite_zh.txt
var p2TemplateZH string

//go:embed prompts/resume_parse_zh.txt
var resumeParseTemplateZH string
