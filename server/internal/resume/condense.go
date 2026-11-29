package resume

// condense.go — r68：P1 目标页数 + P2 后置压缩兜底。
//
// 分工：
//   - 目标页数来自 P1 structure_recommendations.length_guidance（缺失/不可解析=2）；
//   - 排版自适应在 resumeexport（不调模型），排到下限仍超页才进入这里；
//   - 压缩只调 CONDENSE_EN/CONDENSE_ZH，输出同结构更短 resume；
//   - 硬不变量在服务端确定性校验（关键词/数字/公司学校职位/教育条目/技能分组/章节顺序），
//     任一不满足重试一次，最多 2 次；2 次仍超页 → 下限版式交付 + over_length，不删内容。

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"pivotpath/server/internal/llm"
)

// CondenseSlotForLanguage 压缩槽位：跟随最终简历语言。
func CondenseSlotForLanguage(lang string) string {
	if normalizeLangCode(lang) == LangChinese {
		return "CONDENSE_ZH"
	}
	return "CONDENSE_EN"
}

var (
	rePageRange        = regexp.MustCompile(`(\d+)\s*-\s*(\d+)`)
	rePageNum          = regexp.MustCompile(`\d+`)
	reCondenseNumToken = regexp.MustCompile(`[$€£¥]?\s*\d[\d,]*(?:\.\d+)?\s*%?`)
)

// parseLengthGuidance 把 P1 的 length_guidance 解析成目标页数（只支持 1/2 产品口径；
// 其它明确页数也接受 1..10，解析不到默认 2）。
func parseLengthGuidance(v any) int {
	s := ""
	switch x := v.(type) {
	case string:
		s = x
	case float64:
		s = strconv.Itoa(int(x))
	case int:
		s = strconv.Itoa(x)
	case json.Number:
		s = x.String()
	}
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return 2
	}
	s = strings.NewReplacer("–", "-", "—", "-", "−", "-").Replace(s)
	if m := rePageRange.FindStringSubmatch(s); m != nil {
		if n, err := strconv.Atoi(m[2]); err == nil {
			return clampPages(n)
		}
	}
	words := map[string]int{
		"single page": 1, "one page": 1, "one-page": 1, "single-page": 1,
		"two page": 2, "two pages": 2, "two-page": 2,
		"three pages": 3, "three-page": 3,
	}
	for w, n := range words {
		if strings.Contains(s, w) {
			return clampPages(n)
		}
	}
	if m := rePageNum.FindString(s); m != "" {
		if n, err := strconv.Atoi(m); err == nil {
			return clampPages(n)
		}
	}
	return 2
}

func clampPages(n int) int {
	if n < 1 {
		return 1
	}
	if n > 10 {
		return 10
	}
	return n
}

// condenseRatio 需要压缩的比例：1-target/actual，向上取整到 5% 的整数倍，再加 10% 余量。
// 例：2.6 页 → 2 页：23% → 25% + 10% = 35%。封顶 100%（只用于提示模型，不承诺物理可行）。
func condenseRatio(targetPages int, actualPages float64) float64 {
	if targetPages <= 0 || actualPages <= float64(targetPages) {
		return 0
	}
	raw := 1 - float64(targetPages)/actualPages
	steps := math.Ceil((raw-1e-9)/0.05) * 0.05
	ratio := steps + 0.10
	if ratio > 1 {
		ratio = 1
	}
	if ratio < 0 {
		ratio = 0
	}
	return math.Round(ratio*1000) / 1000
}

// condenseCandidate 一次通过不变量的压缩结果。
type condenseCandidate struct {
	Output map[string]any // 合并后的 P2 结构（resume 已替换）
	Text   string         // 最终简历纯文本（resume_history.full_text）
	Pages  int            // 压缩后实测页数
	Ratio  float64        // 本次要求压缩比（0.35 = 35%）
}

// condenseOutcome 压缩循环结果（Attempts=实际调模型次数）。
type condenseOutcome struct {
	Candidates []condenseCandidate
	Attempts   int
	FirstRatio float64
	Final      *condenseCandidate
	Errors     []string
	CostUSD    float64
}

// condenseForFit 在 basePages > targetPages 时最多调 2 次压缩；每次通过不变量才成为版本候选。
// render 由调用方注入（生产=PDF 自适应实测；单测=确定性假渲染）。
func (s *Service) condenseForFit(ctx context.Context, accountID, lang string, baseOut map[string]any,
	basePages float64, targetPages int, guidance any, p1Keywords map[string]bool,
	render func(map[string]any) (int, error)) *condenseOutcome {
	outcome := &condenseOutcome{}
	if baseOut == nil || basePages <= float64(targetPages) {
		return outcome
	}
	slot := CondenseSlotForLanguage(lang)
	currentOut, currentPages := baseOut, basePages
	for attempt := 1; attempt <= 2; attempt++ {
		ratio := condenseRatio(targetPages, currentPages)
		if outcome.FirstRatio == 0 {
			outcome.FirstRatio = ratio
		}
		outcome.Attempts++
		prompt := s.condensePrompt(slot, map[string]string{
			"RESUME_JSON":      jsonString(currentOut),
			"TARGET_PAGES":     strconv.Itoa(targetPages),
			"REDUCE_RATIO":     fmt.Sprintf("%d%%", int(math.Round(ratio*100))),
			"WRITING_GUIDANCE": jsonString(guidance),
		})
		resp, err := s.LLM.CompleteText(ctx, accountID, slot, "", prompt, 16000, 0.2)
		outcome.CostUSD += resp.CostUSD
		if err != nil {
			outcome.Errors = append(outcome.Errors, fmt.Sprintf("attempt=%d llm: %v", attempt, err))
			log.Printf("[resume] condense %s attempt=%d llm failed: %v", slot, attempt, err)
			continue
		}
		raw, jrep, perr := parseJSONObjectDetailed(resp.Text, []string{"resume"})
		if perr != nil || jrep.Truncated || jrep.NeedRetry || len(strMap(raw["resume"])) == 0 {
			outcome.Errors = append(outcome.Errors, fmt.Sprintf("attempt=%d parse: %v truncated=%v", attempt, perr, jrep.Truncated))
			log.Printf("[resume] condense %s attempt=%d parse failed: %v truncated=%v", slot, attempt, perr, jrep.Truncated)
			continue
		}
		merged := cloneTopMap(currentOut)
		merged["resume"] = raw["resume"]
		if cs, ok := raw["changes_summary"]; ok {
			merged["changes_summary"] = cs
		}
		if verr := validateCondenseInvariants(baseOut, merged, p1Keywords); verr != nil {
			outcome.Errors = append(outcome.Errors, fmt.Sprintf("attempt=%d invariant: %v", attempt, verr))
			log.Printf("[resume] condense %s attempt=%d rejected: %v", slot, attempt, verr)
			continue
		}
		pages, rerr := render(merged)
		if rerr != nil {
			outcome.Errors = append(outcome.Errors, fmt.Sprintf("attempt=%d render: %v", attempt, rerr))
			continue
		}
		cand := condenseCandidate{Output: merged, Text: renderResumeText(merged["resume"]), Pages: pages, Ratio: ratio}
		outcome.Candidates = append(outcome.Candidates, cand)
		outcome.Final = &outcome.Candidates[len(outcome.Candidates)-1]
		currentOut, currentPages = merged, float64(pages)
		log.Printf("[resume] condense %s attempt=%d accepted ratio=%.0f%% pages=%d target=%d",
			slot, attempt, ratio*100, pages, targetPages)
		if pages <= targetPages {
			break
		}
	}
	return outcome
}

// validateCondenseInvariants 确定性硬不变量（任一不满足 → error，调用方重试）。
func validateCondenseInvariants(original, condensed map[string]any, p1Keywords map[string]bool) error {
	origResume, condResume := strMap(original["resume"]), strMap(condensed["resume"])
	if len(origResume) == 0 || len(condResume) == 0 {
		return fmt.Errorf("missing resume")
	}
	// a) 关键词集合不变：P1 keyword_plan ∪ 原技能区；压缩后 ∪ P1 必须完全相同。
	origKW := unionSets(p1Keywords, resumeKeywordSet(origResume))
	condKW := unionSets(p1Keywords, resumeKeywordSet(condResume))
	if diff := setDiff(origKW, condKW); len(diff) > 0 {
		return fmt.Errorf("keywords lost: %v", diff)
	}
	if diff := setDiff(condKW, origKW); len(diff) > 0 {
		return fmt.Errorf("keywords added: %v", diff)
	}
	// b) 数字/百分比/金额集合不变。
	origNums, condNums := numberSet(origResume), numberSet(condResume)
	if diff := setDiff(origNums, condNums); len(diff) > 0 {
		return fmt.Errorf("numbers lost: %v", diff)
	}
	if diff := setDiff(condNums, origNums); len(diff) > 0 {
		return fmt.Errorf("numbers added: %v", diff)
	}
	// c) 公司名/学校名/职位名集合不变。
	origNames, condNames := resumeNameSet(origResume), resumeNameSet(condResume)
	if diff := setDiff(origNames, condNames); len(diff) > 0 {
		return fmt.Errorf("names lost: %v", diff)
	}
	if diff := setDiff(condNames, origNames); len(diff) > 0 {
		return fmt.Errorf("names added: %v", diff)
	}
	// d) 教育条目数不变、技能分组不减少。
	if a, b := educationEntryCount(origResume), educationEntryCount(condResume); a != b {
		return fmt.Errorf("education entries %d → %d", a, b)
	}
	if a, b := skillsGroupCount(origResume), skillsGroupCount(condResume); b < a {
		return fmt.Errorf("skills groups %d → %d", a, b)
	}
	// e) 章节顺序不变。
	if a, b := sectionOrder(origResume), sectionOrder(condResume); !reflect.DeepEqual(a, b) {
		return fmt.Errorf("section order changed")
	}
	return nil
}

func p1KeywordSet(rawRev map[string]any) map[string]bool {
	out := map[string]bool{}
	kp := strMap(rawRev["keyword_plan"])
	for _, it := range arr(kp["terms_to_add_or_strengthen"]) {
		if term := normalizeTerm(termText(it)); term != "" {
			out[term] = true
		}
	}
	for _, it := range arr(kp["terms_not_to_claim_without_evidence"]) {
		if term := normalizeTerm(termText(it)); term != "" {
			out[term] = true
		}
	}
	return out
}

func termText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	m := strMap(v)
	if t := str(m["term"]); t != "" {
		return t
	}
	return str(m["text"])
}

func normalizeTerm(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(s))), " ")
}

func itemText(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(str(strMap(v)["text"]))
}

func isSkillsSection(sec map[string]any) bool {
	id, typ := strings.ToLower(str(sec["id"])), strings.ToLower(str(sec["type"]))
	return id == "skills" || typ == "skills"
}

func isEducationSection(sec map[string]any) bool {
	id, typ := strings.ToLower(str(sec["id"])), strings.ToLower(str(sec["type"]))
	return id == "education" || typ == "education"
}

func resumeKeywordSet(resume map[string]any) map[string]bool {
	out := map[string]bool{}
	for _, sv := range arr(resume["sections"]) {
		sec := strMap(sv)
		if !isSkillsSection(sec) {
			continue
		}
		for _, it := range arr(sec["items"]) {
			if t := normalizeTerm(itemText(it)); t != "" {
				out[t] = true
			}
		}
		for _, gv := range arr(sec["groups"]) {
			for _, it := range arr(strMap(gv)["items"]) {
				if t := normalizeTerm(itemText(it)); t != "" {
					out[t] = true
				}
			}
		}
	}
	return out
}

func numberSet(resume map[string]any) map[string]bool {
	out := map[string]bool{}
	text := renderResumeText(resume)
	for _, tok := range reCondenseNumToken.FindAllString(text, -1) {
		tok = strings.ReplaceAll(tok, " ", "")
		tok = strings.ReplaceAll(tok, ",", "")
		if tok != "" {
			out[tok] = true
		}
	}
	return out
}

func resumeNameSet(resume map[string]any) map[string]bool {
	out := map[string]bool{}
	add := func(s string) {
		if v := strings.TrimSpace(s); v != "" {
			out[v] = true
		}
	}
	header := strMap(resume["header"])
	if hl := strMap(header["headline"]); hl != nil {
		add(str(hl["text"]))
	}
	for _, sv := range arr(resume["sections"]) {
		sec := strMap(sv)
		for _, ev := range arr(sec["entries"]) {
			em := strMap(ev)
			add(str(em["organization"]))
			add(str(em["institution"]))
			add(str(em["role"]))
			add(str(em["company"]))
		}
	}
	return out
}

func educationEntryCount(resume map[string]any) int {
	n := 0
	for _, sv := range arr(resume["sections"]) {
		sec := strMap(sv)
		if isEducationSection(sec) {
			n += len(arr(sec["entries"]))
		}
	}
	return n
}

func skillsGroupCount(resume map[string]any) int {
	n := 0
	for _, sv := range arr(resume["sections"]) {
		sec := strMap(sv)
		if isSkillsSection(sec) {
			n += len(arr(sec["groups"]))
		}
	}
	return n
}

func sectionOrder(resume map[string]any) []string {
	out := []string{}
	for _, sv := range arr(resume["sections"]) {
		sec := strMap(sv)
		id := strings.TrimSpace(str(sec["id"]))
		if id == "" {
			id = strings.TrimSpace(str(sec["type"]))
		}
		if id == "" {
			id = strings.TrimSpace(str(sec["title"]))
		}
		out = append(out, id)
	}
	return out
}

func unionSets(a, b map[string]bool) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

func setDiff(a, b map[string]bool) []string {
	out := []string{}
	for k := range a {
		if !b[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	if len(out) > 8 {
		out = append(out[:8], "…")
	}
	return out
}

func cloneTopMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// condensePrompt 优先用后台可热改的 config slot；测试/配置缺失时用内置等价指令兜底。
func (s *Service) condensePrompt(slot string, vars map[string]string) string {
	if s.Cfg != nil {
		if sl := s.Cfg.Slot(slot); sl != nil {
			if out := llm.Assemble(sl, s.Cfg, vars); strings.TrimSpace(out) != "" {
				return out
			}
		}
	}
	tmpl := condenseFallbackEN
	if strings.HasSuffix(slot, "_ZH") {
		tmpl = condenseFallbackZH
	}
	out := tmpl
	for k, v := range vars {
		out = strings.ReplaceAll(out, "${"+k+"}", v)
	}
	return out
}

const condenseFallbackEN = `Shorten the resume without losing facts. TARGET_PAGES=${TARGET_PAGES} REQUIRED_REDUCTION=${REDUCE_RATIO}
Keep the same section ids/types/order, education count, skills groups, companies, schools, titles, every number/percentage/currency, and every keyword/tool term. Only compress wording.
INPUT: ${RESUME_JSON}
GUIDANCE: ${WRITING_GUIDANCE}
Return one valid JSON object {"schema_version":"1.0","resume":{...},"changes_summary":[]}.`

const condenseFallbackZH = `在不丢事实的前提下压缩简历。目标页数=${TARGET_PAGES} 要求压缩比=${REDUCE_RATIO}
保持章节 id/type/顺序、教育条目数、技能分组、公司/学校/职位、所有数字/百分比/金额、所有关键词/工具词不变；只压缩措辞。
输入：${RESUME_JSON}
指示：${WRITING_GUIDANCE}
只返回一个合法 JSON 对象 {"schema_version":"1.0","resume":{...},"changes_summary":[]}。`

// saveCondensedVersions 把每次通过不变量的压缩结果写成 resume_history 版本行（source=condensed），
// 最后一行设为 master/new_history_id；原始 P2 版本保留、不覆盖。
func (s *Service) saveCondensedVersions(accountID, rewriteID, parentHistoryID, templateID string,
	candidates []condenseCandidate, validation map[string]any, attempts int, firstRatio float64) (string, error) {
	if len(candidates) == 0 {
		return parentHistoryID, nil
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var position, directionID, parentTemplate string
	_ = tx.QueryRow(`SELECT COALESCE(position,''), COALESCE(direction_id,''), COALESCE(template_id,'')
		FROM resume_history WHERE id=? AND account_id=?`, parentHistoryID, accountID).Scan(&position, &directionID, &parentTemplate)
	if strings.TrimSpace(templateID) == "" {
		templateID = parentTemplate
	}
	parent := parentHistoryID
	finalID := ""
	for _, cand := range candidates {
		id := newID("ver_")
		if _, err := tx.Exec(`INSERT INTO resume_history
			(id,account_id,dig_id,source,parent_id,is_master,variant_of,variant_mode,full_text,text_hash,template_id,position,direction_id,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, accountID, "", "condensed", parent, 0, "", "", cand.Text, hashText(cand.Text), templateID, position, directionID, nowISO()); err != nil {
			return "", fmt.Errorf("condensed history insert: %w", err)
		}
		parent = id
		finalID = id
	}
	if finalID == "" {
		return parentHistoryID, nil
	}
	if _, err := tx.Exec(`UPDATE resume_history SET is_master=0 WHERE account_id=? AND is_master=1`, accountID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(`UPDATE resume_history SET is_master=1 WHERE id=? AND account_id=?`, finalID, accountID); err != nil {
		return "", err
	}
	validation["condensed_history_id"] = finalID
	last := candidates[len(candidates)-1]
	if _, err := tx.Exec(`UPDATE rewrite_runs SET p2_output_json=?, validation_json=?, new_history_id=?,
		condense_attempts=?, condense_ratio=?, condensed_history_id=? WHERE id=? AND account_id=?`,
		jsonString(last.Output), jsonString(validation), finalID, attempts, firstRatio, finalID, rewriteID, accountID); err != nil {
		return "", fmt.Errorf("rewrite condensed update: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return finalID, nil
}
