package resume

// language.go — 语言字段（r18 中文简历 → 英文简历模式）。
//
// 口径（ZH-TO-EN-MODE-v7.1.md，用户已拍板）：
//   - 中文模式：report_language=zh（五席意见/findings/questions/interview_preparation 简体中文），
//     resume_language=en（最终简历英文）；
//   - 英文模式：report_language=en、resume_language=en；
//   - 旧 output_language 保留兼容：两字段都缺省时回退它；旧客户端只传 output_language 也能跑。
//
// 本文件只做**归一化/检测**，不调用模型、不写库。

import (
	"sort"
	"strings"
)

const (
	LangEnglish = "en"
	LangChinese = "zh"
)

// normalizeLangCode 把常见写法归一为 en/zh；未知值返回 ""。
func normalizeLangCode(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "zh", "zh-cn", "zh_cn", "zh-hans", "zh_hans", "cn", "chinese", "中文", "简体中文":
		return LangChinese
	case "en", "en-us", "en_us", "en-gb", "english", "英文", "英语":
		return LangEnglish
	}
	return ""
}

// NormalizeLanguages 归一化 (report, resume, legacy output_language)。
//
//   - 报告语言：report 优先，其次 legacy，最后 en；只接受 zh/en。
//   - 简历语言：resume 优先，其次 legacy，最后 en；**当前产品只产出英文**，
//     其它值归一为 en（字段保留，后续多语言只需放开这里 + P2 prompt）。
//   - zh 报告场景最终简历固定 en（用户拍板：中文报告 + 英文简历）。
//   - legacyOut 是写回 review_runs.output_language 的兼容值：历史上该列代表最终产物语言，
//     所以写 resume 语言（en），旧客户端/旧报表读到 en 不会误解。
//
// LangContractError 语言契约错误（400/422）。
type LangContractError struct {
	Code string
	Msg  string
	HTTP int
}

func (e *LangContractError) Error() string { return e.Msg }

// ValidateLanguageContract 多语言契约（r52a）：
//   - resume_language 只允许 en/zh；
//   - report_language 必须等于 resume_language（缺省则跟随）；
//   - 返回归一化后的 (report,resume,legacyOut)；不等 → REPORT_LANGUAGE_MUST_MATCH_RESUME。
func ValidateLanguageContract(report, resumeLang, legacy string) (string, string, string, error) {
	reportOut := normalizeLangCode(report)
	resumeOut := normalizeLangCode(resumeLang)
	if reportOut == "" && strings.TrimSpace(report) != "" {
		return "", "", "", &LangContractError{Code: "INVALID_LANGUAGE", Msg: "report_language 只支持 en / zh", HTTP: 400}
	}
	if resumeOut == "" && strings.TrimSpace(resumeLang) != "" {
		return "", "", "", &LangContractError{Code: "INVALID_LANGUAGE", Msg: "resume_language 只支持 en / zh", HTTP: 400}
	}
	legacyOut := normalizeLangCode(legacy)
	if reportOut == "" {
		reportOut = legacyOut
	}
	if resumeOut == "" {
		resumeOut = legacyOut
	}
	if reportOut == "" {
		reportOut = resumeOut
	}
	if resumeOut == "" {
		resumeOut = reportOut
	}
	if reportOut == "" {
		reportOut, resumeOut = LangEnglish, LangEnglish
	}
	if reportOut != resumeOut {
		return reportOut, resumeOut, resumeOut, &LangContractError{
			Code: "REPORT_LANGUAGE_MUST_MATCH_RESUME",
			Msg:  "report_language 必须与 resume_language 相同（当前产品不做翻译：报告/简历/提示词同语言）",
			HTTP: 400,
		}
	}
	return reportOut, resumeOut, resumeOut, nil
}

// NormalizeLanguages 兼容旧调用：严格契约，非法时回退 en/en（不返回错误）。
func NormalizeLanguages(report, resumeLang, legacy string) (reportOut, resumeOut, legacyOut string) {
	r, s, lo, err := ValidateLanguageContract(report, resumeLang, legacy)
	if err != nil {
		return LangEnglish, LangEnglish, LangEnglish
	}
	return r, s, lo
}

// CJKRatio 汉字占非空白字符比例（用于语言不匹配拦截；允许少量英文公司名/姓名）。
func CJKRatio(text string) float64 {
	total, cjk := 0, 0
	for _, r := range text {
		if r == ' ' || r == '\n' || r == '\t' || r == '\r' {
			continue
		}
		total++
		if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) || (r >= 0xF900 && r <= 0xFAFF) {
			cjk++
		}
	}
	if total == 0 {
		return 0
	}
	return float64(cjk) / float64(total)
}

// ValidateInputLanguage 在调模型前校验简历文本语言（en ≤10% CJK；zh ≥30% CJK）。
func ValidateInputLanguage(text, lang string) error {
	ratio := CJKRatio(text)
	switch normalizeLangCode(lang) {
	case LangEnglish:
		if ratio > 0.10 {
			return &LangContractError{Code: "RESUME_LANGUAGE_MISMATCH", HTTP: 422,
				Msg: "这份简历主要是中文，但语言选择了英文。请先自行翻译成英文（我们不做翻译），或把语言改成中文。"}
		}
	case LangChinese:
		if ratio < 0.30 {
			return &LangContractError{Code: "RESUME_LANGUAGE_MISMATCH", HTTP: 422,
				Msg: "这份简历主要是英文，但语言选择了中文。请先自行翻译成中文（我们不做翻译），或把语言改成英文。"}
		}
	}
	return nil
}

// ReportLanguageName P1 prompt 的自然语言语言名（zh → 简体中文）。
func ReportLanguageName(lang string) string {
	if normalizeLangCode(lang) == LangChinese {
		return "Simplified Chinese (简体中文)"
	}
	return "English"
}

// ReportLanguageCode P1 prompt 里 context.output_language 的取值。
func ReportLanguageCode(lang string) string {
	if normalizeLangCode(lang) == LangChinese {
		return LangChinese
	}
	return LangEnglish
}

// ContainsHan 是否含汉字（含扩展 A/兼容区）。
func ContainsHan(s string) bool {
	for _, r := range s {
		if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) || (r >= 0xF900 && r <= 0xFAFF) {
			return true
		}
	}
	return false
}

// ContainsCJKResidue 是否含中日韩文字或中文标点/全角字符（英文简历残留检查）。
// 只判 Han + CJK 标点 + 全角形式；日文假名/韩文也归入残留（产品只允许英文）。
func ContainsCJKResidue(s string) bool {
	for _, r := range s {
		switch {
		case r >= 0x4E00 && r <= 0x9FFF, // CJK Unified Ideographs
			r >= 0x3400 && r <= 0x4DBF, // Extension A
			r >= 0xF900 && r <= 0xFAFF, // Compatibility Ideographs
			r >= 0x3040 && r <= 0x30FF, // Hiragana / Katakana
			r >= 0xAC00 && r <= 0xD7AF, // Hangul
			r >= 0x3000 && r <= 0x303F, // CJK punctuation （）【】、。etc.
			r >= 0xFF00 && r <= 0xFFEF: // Fullwidth forms
			return true
		}
	}
	return false
}

// CJKResidue 英文-only 校验结果（结构化 warning / validation 用）。
type CJKResidue struct {
	Count   int      `json:"count"`
	Samples []string `json:"samples"`
}

// FindCJKResidue 返回 CJK 残留数量与前若干处上下文（按出现顺序去重）。
func FindCJKResidue(s string) CJKResidue {
	out := CJKResidue{Samples: []string{}}
	if s == "" {
		return out
	}
	rs := []rune(s)
	seen := map[string]bool{}
	for i, r := range rs {
		if !isCJKResidueRune(r) {
			continue
		}
		out.Count++
		if len(out.Samples) >= 5 {
			continue
		}
		lo, hi := i-12, i+13
		if lo < 0 {
			lo = 0
		}
		if hi > len(rs) {
			hi = len(rs)
		}
		sample := strings.TrimSpace(string(rs[lo:hi]))
		if !seen[sample] {
			seen[sample] = true
			out.Samples = append(out.Samples, sample)
		}
	}
	sort.Strings(out.Samples) // 稳定输出（便于测试/证据对比）
	return out
}

func isCJKResidueRune(r rune) bool {
	switch {
	case r >= 0x4E00 && r <= 0x9FFF,
		r >= 0x3400 && r <= 0x4DBF,
		r >= 0xF900 && r <= 0xFAFF,
		r >= 0x3040 && r <= 0x30FF,
		r >= 0xAC00 && r <= 0xD7AF,
		r >= 0x3000 && r <= 0x303F,
		r >= 0xFF00 && r <= 0xFFEF:
		return true
	}
	return false
}

// CJKResidueWarnings 把残留转成给用户看的 warning 文本（中文 UI，保留英文简历语境）。
func CJKResidueWarnings(res CJKResidue) []string {
	if res.Count == 0 {
		return nil
	}
	detail := "英文简历正文仍含 " + itoaSafe(res.Count) + " 个中文字符/全角符号"
	if len(res.Samples) > 0 {
		detail += "（例如：" + strings.Join(res.Samples, " / ") + "）"
	}
	detail += "；请修改为英文（姓名用拼音/英文名，公司/学校用英文名）。"
	return []string{detail}
}

func itoaSafe(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// ValidateReviewLanguages P1 输出语言校验（只 warning，不失败）：
//   - report_language=zh 时，报告自然语言里应有足够比例的中文；全英文 → 提醒；
//   - resume_language=en 时，operation.replacement_text 应为英文；含 CJK → 列 revision_id；
//   - 报告正文里引用的公司/学校中文名不算问题（只在 replacement_text 里检查）。
func ValidateReviewLanguages(raw map[string]any, reportLang, resumeLang string) map[string]any {
	out := map[string]any{
		"report_language":      reportLang,
		"resume_language":      resumeLang,
		"warnings":             []string{},
		"replacement_text_cjk": []string{},
	}
	warns := []string{}
	if raw == nil {
		out["warnings"] = warns
		return out
	}
	// 1) 报告语言比例：跳过 operation 的英文替换文本 / 纯 ID / URL。
	var reportStrings []string
	collectReportStrings(raw, &reportStrings)
	total, cjk := 0, 0
	for _, s := range reportStrings {
		s = strings.TrimSpace(s)
		if s == "" || isIDOnly(s) || strings.HasPrefix(s, "http") {
			continue
		}
		total++
		if ContainsHan(s) {
			cjk++
		}
	}
	if total >= 5 {
		ratio := float64(cjk) / float64(total)
		if reportLang == LangChinese && ratio < 0.30 {
			warns = append(warns, "report_language=zh 但报告自然语言中文比例偏低，可能未按中文输出")
		}
		if reportLang == LangEnglish && ratio > 0.30 {
			warns = append(warns, "report_language=en 但报告自然语言含较多中文，可能未按英文输出")
		}
	}
	// 2) 英文简历：P1 草稿 replacement_text 不得含 CJK（P2 仍会兜底翻译，但先提示）。
	if resumeLang == LangEnglish {
		cjkOps := []string{}
		for _, o := range arr(raw["revision_operations"]) {
			m := strMap(o)
			rid := str(m["revision_id"])
			txt := str(m["replacement_text"])
			if strings.TrimSpace(txt) == "" {
				continue
			}
			if ContainsCJKResidue(txt) {
				cjkOps = append(cjkOps, rid)
			}
		}
		sort.Strings(cjkOps)
		if len(cjkOps) > 0 {
			out["replacement_text_cjk"] = cjkOps
			warns = append(warns, "operation.replacement_text 含中文（应始终英文）："+strings.Join(cjkOps, ","))
		}
	}
	out["warnings"] = warns
	return out
}

// collectReportStrings 收集报告自然语言字符串；跳过最终简历文本/结构化 ID 字段。
func collectReportStrings(v any, out *[]string) {
	switch x := v.(type) {
	case string:
		*out = append(*out, x)
	case map[string]any:
		for k, val := range x {
			switch k {
			case "replacement_text", "target_text_head", "original_text", "output_language", "language",
				"revision_id", "finding_id", "question_id", "requirement_id", "missing_evidence_id",
				"expert_id", "dimension_id", "source_id", "target_source_id", "destination_source_id",
				"resume_source_ids", "jd_requirement_ids", "missing_evidence_ids", "finding_ids", "question_ids",
				"expert_ids", "depends_on_revision_ids", "token", "url", "schema_version":
				continue
			}
			collectReportStrings(val, out)
		}
	case []any:
		for _, it := range x {
			collectReportStrings(it, out)
		}
	}
}

func isIDOnly(s string) bool {
	if len(s) < 2 || len(s) > 12 {
		return false
	}
	if s[0] < 'A' || s[0] > 'Z' {
		return false
	}
	for _, r := range s[1:] {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	return true
}

// ResumeLanguageName P1/P2 prompt 的自然语言语言名。
func ResumeLanguageName(lang string) string {
	if normalizeLangCode(lang) == LangChinese {
		return "Simplified Chinese (简体中文)"
	}
	return "English"
}

// ReportLanguageRules P1 语言规则块（随 report_language 变化）。
// 英文模式尽量保持 r17 的英文口径；中文模式把「报告中文 + 简历英文」写死，避免模型把
// replacement_text 也写成中文，或把中文简历的中式表达直接升格。
func ReportLanguageRules(reportLang, resumeLang string) string {
	if normalizeLangCode(reportLang) == LangChinese {
		return `REPORT LANGUAGE AND US-MARKET RULES (report_language = zh; final resume language = en):
- Write EVERY natural-language report value in Simplified Chinese (简体中文): panel titles/expertise/selection rationale, observations, score_basis, decision rationale/conditions, assessment limits, role_specific text, finding title/explanation/practical_impact/recommendation, candidate questions, keyword plan strings, structure recommendations, do_not_change reasons/protected facts (keep figures unchanged), scorecard justifications/comparison/limits/disclaimer, synthesis text, interview preparation, limitations. Keep JSON keys and enum values in English.
- Set context.output_language to "zh". All report prose is Chinese even if the resume/JD is partly English.
- operation.replacement_text MUST be English: it is the final English resume wording. target_text_head MUST stay verbatim from the Chinese source unit. reason, missing_facts and question text are report values and must be Chinese.
- Proper nouns: keep company/school/product/tool names in their original form; when an official English name exists use it, otherwise propose ONE pinyin/English rendering and mark the operation requires_confirmation. Never translate the candidate's name and never invent an English name.
- Chinese-resume-specific checks (raise findings only where visible in the supplied units):
  (a) ownership wording: 参与/协助/配合 → contributed to / supported / participated in, and must never be upgraded to led/owned/drove; 负责 may be responsible for/owned only when the stated scope supports it;
  (b) dates: Chinese formats (2023.09, 至今) need US formatting (Sep 2023, Present) — flag as a wording/formatting finding when it affects clarity;
  (c) numbers/units: 万/亿/元 must convert traceably (5万 → 50,000; 1亿 → 100,000,000 or 100M); never invent a conversion, a currency, or a rounding;
  (d) company/school English names: if only Chinese is present, flag requires_confirmation and propose one consistent English rendering; never use multiple variants;
  (e) GPA/degree: 百分制/5.0/4.0 scales must be confirmed with the candidate before conversion; never auto-convert or invent a 4.0 equivalent;
  (f) Chinese self-evaluation clichés (认真负责/吃苦耐劳/沟通能力强) should be replaced by evidenced facts or removed;
  (g) photos, gender, date of birth, marital status, political affiliation, native place, ethnicity, ID number, height/weight: US resumes omit them. If PREPROCESSING_NOTES says they were removed, do NOT report their absence and do NOT create findings about them; if any remain visible, raise one removal finding.
- US hiring perspective: ATS keyword matching, one-to-two-page norms, quantified impact, ownership language, no photo/personal data, and no visa/work-authorization or salary claims. Never infer or add visa status, work authorization, compensation, or demographic facts.
- The report is Chinese but the final resume is English; quote resume evidence in Chinese and keep operation replacement_text in English.`
	}
	return `LANGUAGE AND US-MARKET RULES (report_language = en; final resume language = en):
- Write ALL natural-language values in English (this product targets the US market), regardless of the resume's language. Keep JSON keys and enum values in English.
- Set context.output_language to "en".
- operation.replacement_text follows the final resume language (English for this build); target_text_head stays verbatim from the target unit.
- If the source resume is Chinese, apply the same evidence rules: the downstream rewriting stage translates to English and must not upgrade ownership (参与/协助 ≠ led/owned), familiarity (了解 ≠ proficient), or scope. Do not add visa status, work authorization, compensation, or demographic facts.
- US hiring perspective: ATS keyword matching, one-to-two-page norms, quantified impact, ownership language, no photo/personal data.`
}
