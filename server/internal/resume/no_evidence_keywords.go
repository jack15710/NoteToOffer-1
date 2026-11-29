// no_evidence_keywords.go — 关键词流程（唯一来源：P1 的 keyword_plan.terms_not_to_claim_without_evidence）。
//
// 用户拍板（2026-11-23）：删除 requirements×alignment 缺口推导、覆盖率强制校验、缺词自动插 Skills、
// keyword_gap_status（pending/partial）机制；只保留这一条线：
//
//	P1 完成 → GET review 暴露 no_evidence_terms（P1 原样字符串）
//	用户在「补齐缺口」页填材料 → PUT /keyword-gaps 存 derived_json.no_evidence_materials
//	P2 开始前：
//	  - 有 user_material 的 term → 直接进 REQUIRED_KEYWORDS（P2 的 per-item user_material 逻辑融合）；
//	  - 没有 user_material 的 term → 一次 KEYWORD_FAMILIAR_<LANG> 调用生成「熟悉/了解」级通用能力句；
//	    调用失败只降级（该 term 不带句子 + warning），不阻塞 P2。
//
// 注意：这里没有总超时（流式纪律：只有 LLM 层断流 60s 才失败）。
package resume

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"strings"

	"pivotpath/server/internal/llm"
)

const (
	// FamiliarSlotEN/ZH 「没有用户材料」的 term 的通用能力句生成槽位（新槽位，非补句 gap 用途）。
	FamiliarSlotEN = "KEYWORD_FAMILIAR_EN"
	FamiliarSlotZH = "KEYWORD_FAMILIAR_ZH"

	familiarMaxTokens = 1200
	// noEvidenceMaterialMaxRunes 单条材料长度硬上限（防 prompt 灌爆）。
	noEvidenceMaterialMaxRunes = 2000
)

// FamiliarSlotForLanguage 语言 → 通用能力句槽位（en/zh 单语言）。
func FamiliarSlotForLanguage(lang string) string {
	if normalizeLangCode(lang) == LangChinese {
		return FamiliarSlotZH
	}
	return FamiliarSlotEN
}

// RequiredKeyword P2 / tailor 的 {{REQUIRED_KEYWORDS}} 一项（沿用既有 P2 输入结构）。
type RequiredKeyword struct {
	Term         string   `json:"term"`
	Variants     []string `json:"variants,omitempty"`
	GapStatement string   `json:"gap_statement,omitempty"`
	Priority     string   `json:"priority,omitempty"`
	// UserMaterial 用户补充的真实素材（仅 P2 当提示用；tailor 会剥掉，压缩版禁止新增事实）。
	UserMaterial string `json:"user_material,omitempty"`
	// GenericOnly r98：无材料、只能以「熟悉/了解」通用能力句出现（不上送模型，仅服务端校验/兜底用）。
	GenericOnly bool `json:"-"`
	// r101：项目锚点建议（来自 P1 keyword_suggestions / 用户确认）。P2 要把 project_bullet
	// 插到 project_source_id 对应的经历单元下，而不是写成技能。
	ProjectSourceID string `json:"project_source_id,omitempty"`
	ProjectBullet   string `json:"project_bullet,omitempty"`
	ProjectTitle    string `json:"project_title,omitempty"`
}

// NoEvidenceMaterialEdit PUT /api/resume/reviews/{id}/keyword-gaps 的一项。
// Term 用 GET review 下发的 no_evidence_terms 原样字符串；user_material 空 = 删除该条材料。
type NoEvidenceMaterialEdit struct {
	Term         string `json:"term"`
	UserMaterial string `json:"user_material"`
	// r101：用户可以改/采用/弃用 P1 给的项目锚点描述。
	ProjectSourceID string `json:"project_source_id,omitempty"`
	DraftBullet     string `json:"draft_bullet,omitempty"`
	// Discarded 用字符串承载：iOS 的 keyword-gaps 请求体是 [[String:String]]。
	// 取值 "true"/"1" = 用户主动弃用；空 = 未弃用（默认采用）。
	Discarded string `json:"discarded,omitempty"`
	Source    string `json:"source,omitempty"` // ai_suggestion_default | user
}

var (
	reKeywordTermSep   = regexp.MustCompile(`[\s_/\\\-–—|]+`)
	reKeywordTermPunct = regexp.MustCompile(`[.,;:!?()\[\]{}"'“”‘’、，。；：（）【】]+`)
	reTermDash         = regexp.MustCompile(`\s+[-–—]\s+|[-–—]\s+|\s+[-–—]`)
	// reTermAnnotation 去掉 P1 塞在词后面的内部注解（中英文括号都算），
	// 例：「产品路线图（简历未提供具体路线图制定方法证据）」→「产品路线图」。
	// 这些注解只能留在 UI/诊断里，绝不能进 prompt、更不能进简历正文（r98 事故）。
	reTermAnnotation = regexp.MustCompile(`[（(][^）)]*[）)]`)
	reTermParen        = regexp.MustCompile(`\([^)]*\)|（[^）]*）`)
	reTermAltSep       = regexp.MustCompile(`[/／|]`)
	reTermMeta         = regexp.MustCompile(`(?i)\s+(ownership|hands?[-\s]?on|experience|exposure|knowledge|familiarity|proficiency|skills?|work)\s*$`)
)

// normalizeKeywordTerm 归一（大小写/斜杠/连字符/空格 → 单空格，去标点），用于匹配与去重。
func normalizeKeywordTerm(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = reKeywordTermPunct.ReplaceAllString(s, " ")
	s = reKeywordTermSep.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// keywordTermHit term（或任一 variant）是否在归一后的文本里以词边界出现。
func keywordTermHit(normText, term string, variants []string) bool {
	hay := " " + normText + " "
	names := make([]string, 0, 1+len(variants))
	names = append(names, term)
	names = append(names, variants...)
	for _, n := range names {
		want := normalizeKeywordTerm(n)
		if want == "" {
			continue
		}
		if strings.Contains(hay, " "+want+" ") {
			return true
		}
	}
	return false
}

// noEvidenceShortTerm 「Kubernetes — not evidenced anywhere in the resume.」→「Kubernetes」。
// （P1 的原样字符串给 App 展示；P2 的 term 用这里的短名。）
func noEvidenceShortTerm(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.TrimSpace(reTermAnnotation.ReplaceAllString(s, ""))
	// r106：P1 也会写成「产品路线图：简历未明确呈现路线图制定方法」——冒号后是注解，不是词。
	if i := strings.IndexAny(s, "：:"); i > 0 {
		if head := strings.TrimSpace(s[:i]); head != "" {
			s = head
		}
	}
	if loc := reTermDash.FindStringIndex(s); loc != nil {
		s = strings.TrimSpace(s[:loc[0]])
	}
	return strings.TrimSpace(strings.TrimRight(s, " .;:,-–—，；："))
}

func termStripMetaSuffix(s string) string {
	for {
		trimmed := strings.TrimSpace(reTermMeta.ReplaceAllString(s, ""))
		if trimmed == s {
			return s
		}
		s = trimmed
	}
}

// termPluralVariant 多词短语的最后一段加/去复数（"Cloud platforms" ↔ "Cloud platform"）；单词不处理。
func termPluralVariant(s string) string {
	fields := strings.Fields(s)
	if len(fields) < 2 {
		return ""
	}
	last := fields[len(fields)-1]
	low := strings.ToLower(last)
	for _, suffix := range []string{"ing", "ness", "ity", "ment", "tion", "ship", "ance", "ence", "ics"} {
		if strings.HasSuffix(low, suffix) {
			return ""
		}
	}
	alt := last + "s"
	if strings.HasSuffix(low, "s") && len(last) > 3 {
		alt = last[:len(last)-1]
	}
	if len(alt) < 3 {
		return ""
	}
	fields[len(fields)-1] = alt
	return strings.Join(fields, " ")
}

// noEvidenceTermVariants 复合词的可接受字面变体（斜杠备选、去括号核心、去尾部泛化词、多词复数）。
// 只用于「P2 提示词/模型自检」与「通用能力句是否含词的验收」，不参与任何缺口推导。
func noEvidenceTermVariants(term string) []string {
	term = strings.TrimSpace(term)
	if term == "" {
		return nil
	}
	out := []string{}
	seen := map[string]bool{normalizeKeywordTerm(term): true}
	add := func(s string) {
		s = strings.TrimSpace(strings.Trim(s, " .,;:()[]{}，；：（）【】"))
		if len([]rune(s)) < 2 {
			return
		}
		key := normalizeKeywordTerm(s)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, s)
	}
	core := strings.TrimSpace(reTermParen.ReplaceAllString(term, " "))
	add(core)
	sources := []string{core}
	if !reTermParen.MatchString(term) {
		sources = append(sources, term)
	}
	for _, src := range sources {
		for _, part := range reTermAltSep.Split(src, -1) {
			part = strings.TrimSpace(part)
			add(part)
			if stripped := termStripMetaSuffix(part); stripped != "" && stripped != part {
				add(stripped)
			}
		}
	}
	for _, v := range append([]string{}, out...) {
		if p := termPluralVariant(v); p != "" {
			add(p)
		}
	}
	return out
}

// noEvidenceStringList 读 derived/JSON 里的字符串数组（去空、保序）。
// 同时兼容 []string（内存构造）与 []any（JSON 反序列化）。
func noEvidenceStringList(v any) []string {
	out := []string{}
	switch list := v.(type) {
	case []string:
		for _, s := range list {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	case []any:
		for _, x := range list {
			if s := strings.TrimSpace(str(x)); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// noEvidenceTermsFromP1 P1 → no_evidence_terms（keyword_plan.terms_not_to_claim_without_evidence 原样）。
func noEvidenceTermsFromP1(raw map[string]any) []string {
	return noEvidenceStringList(strMap(raw["keyword_plan"])["terms_not_to_claim_without_evidence"])
}

// noEvidenceMaterialsFromDerived 读 derived_json.no_evidence_materials（term 原样 → 用户材料）。
func noEvidenceMaterialsFromDerived(derived map[string]any) map[string]string {
	out := map[string]string{}
	switch m := derived["no_evidence_materials"].(type) {
	case map[string]any:
		for k, v := range m {
			if s := strings.TrimSpace(str(v)); s != "" {
				out[k] = s
			}
		}
	case map[string]string:
		for k, v := range m {
			if s := strings.TrimSpace(v); s != "" {
				out[k] = s
			}
		}
	}
	return out
}

// SaveNoEvidenceMaterials 保存用户对「无证据关键词」补充的材料（PUT /keyword-gaps 的唯一语义）。
//
// 规则：评审必须 done（否则 ConflictError → 409）；term 必须是 P1 下发的 no_evidence_terms
// （原样字符串，未知忽略、不新建）；user_material 空 = 删除该条；返回 (材料表, 实际变更条数)。
func (s *Service) SaveNoEvidenceMaterials(accountID, reviewID string, edits []NoEvidenceMaterialEdit) (map[string]string, int, error) {
	r, err := s.GetReview(accountID, reviewID) // owner 校验：他人/不存在 = sql.ErrNoRows → 404
	if err != nil {
		return nil, 0, err
	}
	if r.Status != "done" {
		return nil, 0, &ConflictError{Msg: "评审尚未完成（status=" + r.Status + "），暂不能保存关键词材料"}
	}
	derived := map[string]any{}
	if strings.TrimSpace(r.DerivedJSON) != "" {
		if err := json.Unmarshal([]byte(r.DerivedJSON), &derived); err != nil {
			return nil, 0, &ConflictError{Msg: "评审数据损坏，无法保存关键词材料"}
		}
	}
	terms := noEvidenceStringList(derived["no_evidence_terms"])
	known := map[string]string{} // 归一 term → 原样 term
	for _, t := range terms {
		known[normalizeKeywordTerm(t)] = t
		if st := normalizeKeywordTerm(noEvidenceShortTerm(t)); st != "" {
			if _, ok := known[st]; !ok {
				known[st] = t
			}
		}
	}
	materials := noEvidenceMaterialsFromDerived(derived)
	updated := 0
	for _, e := range edits {
		key := normalizeKeywordTerm(e.Term)
		rawTerm, ok := known[key]
		if !ok {
			continue // 未知 term：忽略，不新建
		}
		material := capRunes(strings.TrimSpace(e.UserMaterial), noEvidenceMaterialMaxRunes)
		if material == "" {
			if _, exists := materials[rawTerm]; exists {
				delete(materials, rawTerm)
				updated++
			}
			continue
		}
		if materials[rawTerm] != material {
			materials[rawTerm] = material
			updated++
		}
	}
	derived["no_evidence_materials"] = materials
	// r101：项目锚点（用户确认/修改/弃用）。持久化到 derived.no_evidence_bullets：
	//   {归一短词: {project_source_id, text, discarded, source}}
	bullets := noEvidenceBulletsFromDerived(derived)
	for _, e := range edits {
		key := normalizeKeywordTerm(e.Term)
		rawTerm, ok := known[key]
		if !ok {
			continue
		}
		short := noEvidenceShortTerm(rawTerm)
		sk := normalizeKeywordTerm(short)
		if sk == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(e.Discarded), "true") || strings.TrimSpace(e.Discarded) == "1" {
			bullets[sk] = map[string]any{
				"term": rawTerm, "project_source_id": "", "text": "", "discarded": true, "source": "user",
			}
			updated++
			continue
		}
		text := capRunes(strings.TrimSpace(e.DraftBullet), noEvidenceMaterialMaxRunes)
		if text == "" {
			delete(bullets, sk)
			continue
		}
		bullets[sk] = map[string]any{
			"term": rawTerm, "project_source_id": strings.TrimSpace(e.ProjectSourceID),
			"text": text, "discarded": false, "source": orStr(e.Source, "user"),
		}
		updated++
	}
	derived["no_evidence_bullets"] = bullets
	if _, err := s.DB.Exec(`UPDATE review_runs SET derived_json=? WHERE id=? AND account_id=?`,
		marshal(derived), r.ID, accountID); err != nil {
		return nil, 0, fmt.Errorf("保存关键词材料失败: %w", err)
	}
	return materials, updated, nil
}

// noEvidenceKeywordPrep P2 开始前的关键词准备结果。
type noEvidenceKeywordPrep struct {
	Keywords []RequiredKeyword
	Warnings []string
	CostUSD  float64
	// r101：归一短词 → 用户确认/默认采用的项目锚点原文（P2 校验时放行这些词）
	AllowedBullets map[string]string
}

// prepareNoEvidenceKeywords 组装 P2/tailor 的 REQUIRED_KEYWORDS（唯一来源 = terms_not_to_claim）。
//
//   - 有 user_material：term + user_material 直接进列表（P2 用它融合，不原样粘贴）；
//   - 没有材料：一次 KEYWORD_FAMILIAR_<LANG> 调用生成通用能力句（失败只降级 + warning）。
func (s *Service) prepareNoEvidenceKeywords(ctx context.Context, accountID string, derived map[string]any,
	targetRole, lang string) noEvidenceKeywordPrep {
	prep := noEvidenceKeywordPrep{Keywords: []RequiredKeyword{}, AllowedBullets: map[string]string{}}
	terms := noEvidenceStringList(derived["no_evidence_terms"])
	if len(terms) == 0 {
		return prep
	}
	materials := noEvidenceMaterialsFromDerived(derived)
	materialByShort := map[string]string{}
	for k, v := range materials {
		materialByShort[normalizeKeywordTerm(noEvidenceShortTerm(k))] = v
	}
	bullets := noEvidenceBulletsFromDerived(derived)
	suggestions := keywordSuggestionsFromDerived(derived)
	need := []string{} // 需要通用能力句的短 term
	seen := map[string]bool{}
	termIndex := map[string]int{}
	for _, raw := range terms {
		short := noEvidenceShortTerm(raw)
		key := normalizeKeywordTerm(short)
		if short == "" || key == "" || seen[key] {
			continue
		}
		seen[key] = true
		rk := RequiredKeyword{Term: short, Variants: noEvidenceTermVariants(short), Priority: "nice"}
		if m := strings.TrimSpace(materials[raw]); m != "" {
			rk.UserMaterial = m
		} else if m := strings.TrimSpace(materialByShort[key]); m != "" {
			rk.UserMaterial = m
		} else {
			// r101：项目锚点优先。用户确认/改过的 > P1 建议默认采用 > 通用句兜底。
			attached := false
			discardedByUser := false
			if b := strMap(bullets[key]); b != nil {
				if discarded, _ := b["discarded"].(bool); discarded {
					discardedByUser = true
				} else if text := strings.TrimSpace(str(b["text"])); text != "" {
					rk.ProjectSourceID = strings.TrimSpace(str(b["project_source_id"]))
					rk.ProjectBullet = cleanSuggestionMarkers(text)
					attached = true
				}
			}
			if !attached && !discardedByUser {
				if sug, ok := suggestions[key]; ok && sug.DraftBullet != "" {
					rk.ProjectSourceID = sug.ProjectSourceID
					rk.ProjectBullet = cleanSuggestionMarkers(sug.DraftBullet)
					rk.ProjectTitle = sug.ProjectTitle
					attached = true
				}
			}
			if !attached {
				need = append(need, short)
			} else {
				prep.AllowedBullets[key] = rk.ProjectBullet
			}
		}
		termIndex[key] = len(prep.Keywords)
		prep.Keywords = append(prep.Keywords, rk)
	}
	if len(need) == 0 {
		return prep
	}
	// r98（用户拍板）：不再为通用句单独调一次模型——用确定性模板生成，
	// P2 只需原样嵌入；生成后若仍缺词，由 applyKeywordBackfill 服务端补行，保证 100% 覆盖。
	// generateFamiliarStatements 保留（运营可用 KEYWORD_FAMILIAR 槽位改写措辞），默认不调用。
	for _, term := range need {
		if idx, ok := termIndex[normalizeKeywordTerm(term)]; ok {
			prep.Keywords[idx].GapStatement = familiarStatement(term, lang)
			prep.Keywords[idx].GenericOnly = true
		}
	}
	return prep
}

// generateFamiliarStatements 调一次 KEYWORD_FAMILIAR_<LANG>，为「没有用户材料」的 term 生成
// 「熟悉/了解」级通用能力句。失败只返回 warning（不阻塞生成）。
func (s *Service) generateFamiliarStatements(ctx context.Context, accountID, targetRole, lang string,
	terms []string) (map[string]string, []string, float64) {
	out := map[string]string{}
	warns := []string{}
	slot := FamiliarSlotForLanguage(lang)
	if s.LLM == nil {
		return out, []string{"no_evidence_familiar_skipped: llm unavailable"}, 0
	}
	if s.Cfg == nil || s.Cfg.Slot(slot) == nil {
		log.Printf("[resume] keyword_familiar slot=%s 未配置，降级（%d 个 term 不带通用句）", slot, len(terms))
		return out, []string{"no_evidence_familiar_skipped: slot " + slot + " not configured"}, 0
	}
	sl := s.Cfg.Slot(slot)
	termList := make([]any, 0, len(terms))
	for _, t := range terms {
		termList = append(termList, t)
	}
	vars := map[string]string{
		"target_role": sanitize(targetRole),
		"language":    lang,
		"terms":       sanitize(mustJSON(termList)),
	}
	resp, err := s.LLM.CompleteText(ctx, accountID, slot, "", llm.Assemble(sl, s.Cfg, vars), familiarMaxTokens, 0)
	if err != nil {
		log.Printf("[resume] keyword_familiar slot=%s 调用失败，降级（%d 个 term 不带通用句）: %v", slot, len(terms), err)
		return out, []string{"no_evidence_familiar_failed: " + err.Error()}, 0
	}
	parsed, perr := parseJSONObject(resp.Text)
	if perr != nil {
		log.Printf("[resume] keyword_familiar slot=%s 输出非法 JSON，降级: %v", slot, perr)
		return out, []string{"no_evidence_familiar_invalid_json: " + perr.Error()}, resp.CostUSD
	}
	wanted := map[string]string{} // 归一 term → 原短名
	for _, t := range terms {
		wanted[normalizeKeywordTerm(t)] = t
	}
	variants := map[string][]string{}
	for _, t := range terms {
		variants[normalizeKeywordTerm(t)] = noEvidenceTermVariants(t)
	}
	for _, x := range arr(parsed["items"]) {
		m := strMap(x)
		if m == nil {
			continue
		}
		key := normalizeKeywordTerm(str(m["term"]))
		if _, ok := wanted[key]; !ok {
			continue
		}
		stmt := strings.TrimSpace(str(m["statement"]))
		if stmt == "" {
			continue
		}
		// 硬闸：句子必须含 term 或可接受变体（否则 P2 收到也没法用）。
		if !keywordTermHit(normalizeKeywordTerm(stmt), wanted[key], variants[key]) {
			warns = append(warns, "no_evidence_statement_missing_term: "+wanted[key])
			continue
		}
		out[wanted[key]] = stmt
	}
	for _, t := range terms {
		if out[t] == "" {
			warns = append(warns, "no_evidence_familiar_missing: "+t)
		}
	}
	return out, warns, resp.CostUSD
}

// familiarStatement 无证据词的「通用能力句」确定性模板（不调模型，保证 100% 可预期）。
func familiarStatement(term, lang string) string {
	term = strings.TrimSpace(term)
	if term == "" {
		return ""
	}
	if normalizeLangCode(lang) == LangChinese {
		return "熟悉" + term
	}
	return "Familiar with " + term
}

// allowedGenericPrefixes 允许承载「无证据词」的句式前缀（只有能力级陈述，不是经历声明）。
func allowedGenericPrefixes() []string {
	return []string{"熟悉", "了解", "掌握", "familiar with", "knowledge of", "exposure to"}
}

// allowedGenericLine 该行是否属于允许的通用能力句（前缀 + 词）。
func allowedGenericLine(line, term string) bool {
	l := strings.TrimSpace(line)
	l = strings.TrimLeft(l, "-•·*–— \t")
	low := strings.ToLower(l)
	tl := strings.ToLower(strings.TrimSpace(term))
	if tl == "" {
		return false
	}
	for _, p := range allowedGenericPrefixes() {
		pl := strings.ToLower(p)
		if !strings.HasPrefix(low, pl) {
			continue
		}
		rest := strings.TrimSpace(low[len(pl):])
		rest = strings.TrimLeft(rest, "：: \t")
		if strings.HasPrefix(rest, tl) {
			return true
		}
	}
	return false
}

// reKeywordSegmentSplit 技能区是「A · B · C」拼一行的，判断句式前要先切成逻辑条目。
var reKeywordSegmentSplit = regexp.MustCompile(`\s*[·|；;、]\s*|\s+·\s+`)

// keywordSegments 把渲染文本切成「逻辑条目」（先按行，再按技能分隔符）。
func keywordSegments(text string) []string {
	out := []string{}
	for _, line := range strings.Split(text, "\n") {
		for _, seg := range reKeywordSegmentSplit.Split(line, -1) {
			if s := strings.TrimSpace(seg); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// keywordPresentInAllowedForm 该词是否已经以「允许的通用能力句」出现。
func keywordPresentInAllowedForm(text, term string) bool {
	tl := strings.ToLower(strings.TrimSpace(term))
	if tl == "" {
		return true
	}
	for _, seg := range keywordSegments(text) {
		if !strings.Contains(strings.ToLower(seg), tl) {
			continue
		}
		if allowedGenericLine(seg, term) {
			return true
		}
	}
	return false
}

// appendSkillItem 把一条能力句插进 skills 章节（没有该章节就建一个）。
func appendSkillItem(resume map[string]any, text, lang string) {
	if resume == nil || strings.TrimSpace(text) == "" {
		return
	}
	sections := arr(resume["sections"])
	var skills map[string]any
	for _, sec := range sections {
		m := strMap(sec)
		if m == nil {
			continue
		}
		if str(m["id"]) == "skills" || str(m["type"]) == "skills" {
			skills = m
			break
		}
	}
	if skills == nil {
		// 章节标题必须跟随简历语言：英文简历里出现中文标题会被 CJK 残留检查判 needs_attention。
		title := "Skills"
		if normalizeLangCode(lang) == LangChinese {
			title = "技能"
		}
		skills = map[string]any{
			"id": "skills", "type": "skills", "title": title, "src": []any{},
			"groups": []any{map[string]any{"label": nil, "items": []any{}}},
		}
		resume["sections"] = append(sections, skills)
	}
	groups := arr(skills["groups"])
	if len(groups) == 0 {
		groups = []any{map[string]any{"label": nil, "items": []any{}}}
		skills["groups"] = groups
	}
	g := strMap(groups[0])
	if g == nil {
		g = map[string]any{"label": nil, "items": []any{}}
		skills["groups"] = []any{g}
	}
	items := arr(g["items"])
	g["items"] = append(items, map[string]any{"text": text, "src": []any{}, "ops": []any{}})
}

// applyKeywordBackfill r98：P2 产出后做确定性覆盖检查——无证据词若没有以允许句式出现，
// 服务端直接补一行模板句（不重试、不让用户重来），保证「关键词 100% 落入简历」。
// 返回补了哪些词（写进 validation 供后台审计）。
func applyKeywordBackfill(out map[string]any, kws []RequiredKeyword, lang string) []map[string]any {
	if out == nil {
		return nil
	}
	resume := strMap(out["resume"])
	if resume == nil {
		return nil
	}
	text := renderResumeText(resume)
	added := []map[string]any{}
	for _, kw := range kws {
		if !kw.GenericOnly {
			continue
		}
		term := strings.TrimSpace(kw.Term)
		if term == "" || keywordPresentInAllowedForm(text, term) {
			continue
		}
		stmt := familiarStatement(term, lang)
		appendSkillItem(resume, stmt, lang)
		added = append(added, map[string]any{"term": term, "text": stmt, "inserted_by": "server"})
		text = renderResumeText(resume)
	}
	return added
}

// noEvidenceBulletsFromDerived 用户确认过的项目锚点 {归一短词: {...}}。
func noEvidenceBulletsFromDerived(derived map[string]any) map[string]any {
	out := map[string]any{}
	if v := strMap(derived["no_evidence_bullets"]); v != nil {
		for k, item := range v {
			out[k] = item
		}
	}
	return out
}

// keywordSuggestion 一条 P1 生成的项目锚点建议。
type keywordSuggestion struct {
	Term            string
	ProjectSourceID string
	ProjectTitle    string
	Rationale       string
	DraftBullet     string
}

// keywordSuggestionsFromDerived P1 keyword_suggestions → 归一短词 → 建议。
func keywordSuggestionsFromDerived(derived map[string]any) map[string]keywordSuggestion {
	out := map[string]keywordSuggestion{}
	for _, x := range arr(derived["keyword_suggestions"]) {
		m := strMap(x)
		if m == nil {
			continue
		}
		term := strings.TrimSpace(str(m["term"]))
		key := normalizeKeywordTerm(noEvidenceShortTerm(term))
		if key == "" {
			continue
		}
		out[key] = keywordSuggestion{
			Term:            term,
			ProjectSourceID: strings.TrimSpace(str(m["project_source_id"])),
			ProjectTitle:    strings.TrimSpace(str(m["project_title"])),
			Rationale:       strings.TrimSpace(str(m["rationale"])),
			DraftBullet:     strings.TrimSpace(str(m["draft_bullet"])),
		}
	}
	return out
}

// reSuggestionMarker 「[建议: 3]」/「[建议：3]」/「[suggest: 3]」——草稿里的建议数字标记。
var reSuggestionMarker = regexp.MustCompile(`\[(?:建议|suggest)\s*[:：]\s*([^\]]+)\]`)

// cleanSuggestionMarkers 用户确认后的正文里只保留数字（红字提示只在草稿卡里出现）。
func cleanSuggestionMarkers(text string) string {
	return reSuggestionMarker.ReplaceAllString(text, "$1")
}
