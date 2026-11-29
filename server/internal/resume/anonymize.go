package resume

// anonymize.go — r18b：匿名机构保护。
//
// 背景（用户复核）：源文「杭州某高校」在 P2 英文简历里被具体化为「Hangzhou University」，
// 属于编造机构名。产品规则：
//   - 源 unit 含「某高校/某大学/某公司/某集团/某银行/某医院/某单位/某学校/某企业」或
//     「（虚构）/(虚构)/虚构」时，视为**匿名机构**；
//   - P1 不得把它当真实机构，不得在 findings/questions/replacement_text 里展开成具体校名/公司名；
//   - P2 必须保持泛化：杭州某高校 → "a university in Hangzhou"；上海某公司（虚构）→
//     "a company in Shanghai"（可带行业描述，但不得出现具体专名）；
//   - 后端确定性校验：命中具体专名 → P1 warning；P2 needs_attention + warning（不硬失败）。
//
// 只做文本检测/校验，不调用模型、不写库。

import (
	"regexp"
	"sort"
	"strings"
)

// 匿名机构标记：中文「某+机构」或「（虚构）」。
var reAnonMarker = regexp.MustCompile(`某(?:高校|大学|公司|集团|银行|医院|单位|机构|学校|企业)|（虚构）|\(虚构\)|虚构`)

// 具体机构名：至少 1 个大写词 + 强机构后缀（University/College/…/Co., Ltd./Company/Group）。
// 不匹配小写泛化描述（a university in Hangzhou / a company in Shanghai）。
var reSpecificOrg = regexp.MustCompile(`\b(?:[A-Z][A-Za-z&'’.\-]*[ \t]+){1,6}(?:University|College|Institute|Academy|Corporation|Corp\.?|Incorporated|Inc\.?|Limited|Ltd\.?|Company|Co\.?|Group|Holdings)\b`)

// IsAnonymizedText 源 unit 是否被候选人匿名化（某高校/某公司/（虚构）等）。
func IsAnonymizedText(s string) bool {
	return reAnonMarker.MatchString(s)
}

// IsGenericEntityName 泛化机构名（可保留 location/行业，但不得是具体专名）。
// 允许：
//   - 空；
//   - "a/an/the ..." 开头（a university in Hangzhou / an e-commerce company in Shanghai）；
//   - "University in Hangzhou" / "company at ..." / 单独的 "Company" 等泛化名词。
//
// 不允许："Hangzhou University"、"Shanghai Beichen ... Co., Ltd."、"University of Hangzhou"。
func IsGenericEntityName(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return true
	}
	low := strings.ToLower(t)
	if strings.HasPrefix(low, "a ") || strings.HasPrefix(low, "an ") || strings.HasPrefix(low, "the ") {
		return true
	}
	for _, w := range []string{"university", "college", "institute", "academy", "company", "corporation",
		"firm", "employer", "organization", "organisation", "group", "school", "enterprise"} {
		if low == w || strings.HasPrefix(low, w+" in ") || strings.HasPrefix(low, w+" at ") {
			return true
		}
	}
	return false
}

// anonymizedUnits 返回 source unit ID 集合。
func anonymizedUnits(units []Unit) map[string]bool {
	out := map[string]bool{}
	for _, u := range units {
		if IsAnonymizedText(u.Text) {
			out[u.ID] = true
		}
	}
	return out
}

func srcHasAnonymized(src any, anon map[string]bool) bool {
	for _, x := range arr(src) {
		if anon[str(x)] {
			return true
		}
	}
	return false
}

func srcIDs(src any, anon map[string]bool) string {
	ids := []string{}
	for _, x := range arr(src) {
		id := str(x)
		if anon[id] {
			ids = append(ids, id)
		}
	}
	return strings.Join(ids, ",")
}

// AnonymizedEntityIssue P2 输出里的匿名机构具体化问题。
type AnonymizedEntityIssue struct {
	SourceID string `json:"source_id"`
	Field    string `json:"field"`
	Value    string `json:"value"`
	Reason   string `json:"reason"`
}

// ValidateAnonymizedOperations P1 校验：匿名 target unit 的 replacement_text 不得含具体机构名。
// 返回可直接写进 validation.warnings 的字符串（revision_id: 命中片段）。
func ValidateAnonymizedOperations(raw map[string]any, units []Unit) []string {
	anon := anonymizedUnits(units)
	if len(anon) == 0 {
		return nil
	}
	out := []string{}
	for _, o := range arr(raw["revision_operations"]) {
		m := strMap(o)
		target := str(m["target_source_id"])
		if !anon[target] {
			continue
		}
		txt := str(m["replacement_text"])
		if strings.TrimSpace(txt) == "" {
			continue
		}
		match := reSpecificOrg.FindString(txt)
		if match == "" || IsGenericEntityName(match) {
			continue
		}
		out = append(out, str(m["revision_id"])+": "+strings.TrimSpace(match))
	}
	sort.Strings(out)
	return out
}

// ValidateAnonymizedEntities P2 校验：匿名 unit 对应的 resume entry/文本里不得出现具体校名/公司名。
// 检查 organization/institution 字段（非泛化即命中）与 entry 的 summary/bullets/details 文本
// （命中强机构名且非泛化短语才报，避免 "supply chain technology" 这类行业词误报）。
func ValidateAnonymizedEntities(resumeAny any, units []Unit) []AnonymizedEntityIssue {
	anon := anonymizedUnits(units)
	if len(anon) == 0 {
		return nil
	}
	issues := []AnonymizedEntityIssue{}
	seen := map[string]bool{}
	add := func(src, field, value, reason string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		key := src + "|" + field + "|" + value
		if seen[key] {
			return
		}
		seen[key] = true
		issues = append(issues, AnonymizedEntityIssue{SourceID: src, Field: field, Value: value, Reason: reason})
	}

	r := strMap(resumeAny)
	for _, sec := range arr(r["sections"]) {
		s := strMap(sec)
		// 普通 items/groups（summary/skills/list/text 等）
		for _, it := range arr(s["items"]) {
			im := strMap(it)
			if !srcHasAnonymized(im["src"], anon) {
				continue
			}
			t := str(im["text"])
			if match := reSpecificOrg.FindString(t); match != "" && !IsGenericEntityName(match) {
				add(srcIDs(im["src"], anon), "text", match, "anonymous_entity_expanded")
			}
		}
		for _, g := range arr(s["groups"]) {
			for _, it := range arr(strMap(g)["items"]) {
				im := strMap(it)
				if !srcHasAnonymized(im["src"], anon) {
					continue
				}
				t := str(im["text"])
				if match := reSpecificOrg.FindString(t); match != "" && !IsGenericEntityName(match) {
					add(srcIDs(im["src"], anon), "group_item", match, "anonymous_entity_expanded")
				}
			}
		}
		// entries（experience/projects/education）
		for _, e := range arr(s["entries"]) {
			em := strMap(e)
			if !srcHasAnonymized(em["src"], anon) {
				continue
			}
			src := srcIDs(em["src"], anon)
			for _, f := range []string{"organization", "institution"} {
				v := str(em[f])
				if v != "" && !IsGenericEntityName(v) {
					add(src, f, v, "anonymous_entity_expanded")
				}
			}
			for _, grp := range []string{"summary", "bullets", "details"} {
				for _, it := range arr(em[grp]) {
					t := str(strMap(it)["text"])
					if match := reSpecificOrg.FindString(t); match != "" && !IsGenericEntityName(match) {
						add(src, grp, match, "anonymous_entity_in_text")
					}
				}
			}
		}
	}
	sort.SliceStable(issues, func(i, j int) bool {
		if issues[i].SourceID != issues[j].SourceID {
			return issues[i].SourceID < issues[j].SourceID
		}
		if issues[i].Field != issues[j].Field {
			return issues[i].Field < issues[j].Field
		}
		return issues[i].Value < issues[j].Value
	})
	return issues
}

// AnonymizedEntityWarnings P2 命中的中文 warning 文本（结果页可见；不暴露内部 ID）。
func AnonymizedEntityWarnings(issues []AnonymizedEntityIssue) []string {
	if len(issues) == 0 {
		return nil
	}
	parts := make([]string, 0, len(issues))
	for _, it := range issues {
		parts = append(parts, it.Value)
	}
	return []string{"源文中的匿名机构被写成了具体名称：" + strings.Join(parts, "；") +
		"。请保持泛化（例如 a university in Hangzhou / a company in Shanghai），不要编造校名/公司名。"}
}

// cityPairs 常见城市中英对照（顺序固定，避免 map 迭代不稳定）。
var cityPairs = [][2]string{
	{"杭州", "Hangzhou"}, {"上海", "Shanghai"}, {"北京", "Beijing"}, {"南京", "Nanjing"},
	{"深圳", "Shenzhen"}, {"广州", "Guangzhou"}, {"成都", "Chengdu"}, {"武汉", "Wuhan"},
	{"苏州", "Suzhou"}, {"西安", "Xi'an"}, {"天津", "Tianjin"}, {"重庆", "Chongqing"},
	{"长沙", "Changsha"}, {"青岛", "Qingdao"}, {"厦门", "Xiamen"}, {"合肥", "Hefei"},
	{"济南", "Jinan"}, {"郑州", "Zhengzhou"}, {"大连", "Dalian"}, {"宁波", "Ningbo"},
	{"无锡", "Wuxi"}, {"福州", "Fuzhou"}, {"东莞", "Dongguan"}, {"佛山", "Foshan"},
	{"珠海", "Zhuhai"}, {"昆明", "Kunming"}, {"南昌", "Nanchang"}, {"贵阳", "Guiyang"},
	{"沈阳", "Shenyang"}, {"哈尔滨", "Harbin"}, {"长春", "Changchun"}, {"石家庄", "Shijiazhuang"},
}

func detectCity(s, sourceText string) string {
	low := strings.ToLower(s)
	for _, p := range cityPairs {
		if strings.Contains(low, strings.ToLower(p[1])) {
			return p[1]
		}
	}
	for _, p := range cityPairs {
		if strings.Contains(sourceText, p[0]) {
			return p[1]
		}
	}
	return ""
}

// genericEntityPhrase 把具体机构名换成泛化短语；保留城市，不保留任何专名。
// isEducation=true：a university/college/institute in <city>；否则 a company in <city>。
func genericEntityPhrase(specific, sourceText string, isEducation bool) string {
	city := detectCity(specific, sourceText)
	low := strings.ToLower(specific)
	noun := "company"
	if isEducation {
		switch {
		case strings.Contains(low, "college"):
			noun = "college"
		case strings.Contains(low, "institute"), strings.Contains(low, "academy"):
			noun = "institute"
		default:
			noun = "university"
		}
	}
	if city != "" {
		return "a " + noun + " in " + city
	}
	return "a " + noun
}

// GenericizeAnonymizedEntities 对 P2 输出做确定性泛化（安全网）：
//   - 匿名 unit 对应的 experience/projects organization、education institution 若是具体专名，替换为泛化短语；
//   - 对应 summary/bullets/details/items/groups 文本里的具体机构名同样替换；
//   - 返回替换记录（"R005: Shanghai Beichen ... -> a company in Shanghai"），供 validation/warning。
//
// 只改匿名 unit 的内容，不碰真实公司/学校；不调用模型。
func GenericizeAnonymizedEntities(resumeAny any, units []Unit) []string {
	anon := anonymizedUnits(units)
	if len(anon) == 0 {
		return nil
	}
	srcText := map[string]string{}
	for _, u := range units {
		srcText[u.ID] = u.Text
	}
	joinedSrc := func(src any) string {
		parts := []string{}
		for _, x := range arr(src) {
			id := str(x)
			if anon[id] {
				parts = append(parts, srcText[id])
			}
		}
		return strings.Join(parts, " ")
	}
	changes := []string{}
	seen := map[string]bool{}
	record := func(srcID, from, to string) {
		key := srcID + "|" + from + "|" + to
		if from == "" || from == to || seen[key] {
			return
		}
		seen[key] = true
		changes = append(changes, srcID+": "+from+" -> "+to)
	}
	rewriteText := func(src any, isEducation bool, text string) string {
		srcID := srcIDs(src, anon)
		source := joinedSrc(src)
		out := text
		for _, match := range reSpecificOrg.FindAllString(text, -1) {
			if IsGenericEntityName(match) {
				continue
			}
			to := genericEntityPhrase(match, source, isEducation)
			out = strings.ReplaceAll(out, match, to)
			record(srcID, match, to)
		}
		return out
	}

	r := strMap(resumeAny)
	for _, sec := range arr(r["sections"]) {
		s := strMap(sec)
		isEducation := str(s["type"]) == "education"
		for _, it := range arr(s["items"]) {
			im := strMap(it)
			if !srcHasAnonymized(im["src"], anon) {
				continue
			}
			if t := str(im["text"]); t != "" {
				if nt := rewriteText(im["src"], isEducation, t); nt != t {
					im["text"] = nt
				}
			}
		}
		for _, g := range arr(s["groups"]) {
			for _, it := range arr(strMap(g)["items"]) {
				im := strMap(it)
				if !srcHasAnonymized(im["src"], anon) {
					continue
				}
				if t := str(im["text"]); t != "" {
					if nt := rewriteText(im["src"], isEducation, t); nt != t {
						im["text"] = nt
					}
				}
			}
		}
		for _, e := range arr(s["entries"]) {
			em := strMap(e)
			if !srcHasAnonymized(em["src"], anon) {
				continue
			}
			srcID := srcIDs(em["src"], anon)
			source := joinedSrc(em["src"])
			for _, f := range []string{"organization", "institution"} {
				v := str(em[f])
				if v == "" || IsGenericEntityName(v) {
					continue
				}
				to := genericEntityPhrase(v, source, isEducation || f == "institution")
				em[f] = to
				record(srcID, v, to)
			}
			for _, grp := range []string{"summary", "bullets", "details"} {
				for _, it := range arr(em[grp]) {
					im := strMap(it)
					t := str(im["text"])
					if t == "" {
						continue
					}
					if nt := rewriteText(em["src"], isEducation, t); nt != t {
						im["text"] = nt
					}
				}
			}
		}
	}
	return changes
}

// AnonymizedGenericizedWarning 泛化安全网的 info warning 文本。
// 用户面只报数量和动作，不回显被替换的具体校名/公司名（避免二次暴露）。
func AnonymizedGenericizedWarning(changes []string) string {
	if len(changes) == 0 {
		return ""
	}
	return "源文中的匿名机构已按泛化名称输出 " + itoaSafe(len(changes)) + " 处（保留城市，不编造校名/公司名）。"
}
