package resume

// numbers.go — P2 业绩数字来源校验（v7.1 r15 用户口径）。
//
// 目标：不阻断交付，只把“无法从证据（units / answers / user_text / profile / approved ops）
// 溯源且无法推导”的业绩数字做成结构化 warning；结果页置顶提醒用户修改。
//
// 口径（2026-11-16 用户最终决定）：
//   - 不硬失败、不退款：status=done 照常交付；
//   - 可推导数字（800ms→300ms = 62.5%、2019–2023 = 4 年、5万 = 50,000）不警告；
//   - 年份/章节/模板数等结构性数字不警告；
//   - 约数/区间、单位不一致只 warning；
//   - unit 覆盖率仍是 warning（本轮不扩大）。

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// NumberWarning 结构化数字警告（/rewrites/{id} → number_warnings）。
type NumberWarning struct {
	Number  string `json:"number"`
	Context string `json:"context"`
	Reason  string `json:"reason"`
}

type numToken struct {
	Raw     string
	Value   float64
	Unit    string // %, x, ms, s, currency, people, count, projects, versions, days, year_duration, month_duration, other
	Context string
	Approx  bool
}

var (
	reNumToken = regexp.MustCompile(`(?i)(?:([$¥￥])\s*)?([0-9][0-9,]*(?:\.[0-9]+)?)\s*(%|percent|亿|万|千|ms|[sxkm]\b|个月|年|月|天|日|周|星期|次|人|名|个|条|份|场|\b(?:users?|people|clients?|customers?|projects?|versions?|days?|weeks?|months?|years?|team|teams|revenue|dollars?)\b)?`)
	reYear     = regexp.MustCompile(`\b(19[0-9]{2}|20[0-9]{2})\b`)
	reDateSpan = regexp.MustCompile(`(?i)(?:(?:jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\s+)?((?:19|20)[0-9]{2})(?:[./-][0-9]{1,2})?\s*(?:-|–|—|~|to|至)\s*(?:(?:jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)[a-z]*\s+)?((?:19|20)[0-9]{2})(?:[./-][0-9]{1,2})?`)
)

var perfWords = []string{
	"revenue", "users", "user", "team", "people", "clients", "client", "customers", "customer",
	"projects", "project", "versions", "version", "days", "day", "backlog", "latency", "throughput",
	"growth", "increase", "increased", "reduce", "reduced", "cut", "saved", "save", "improve",
	"improved", "earned", "manage", "managed", "lead", "led", "own", "owned", "hired", "orders",
	"requests", "messages", "transactions", "conversion", "retention", "cost", "rate", "dollar",
	"营收", "用户", "团队", "客户", "项目", "版本", "增长", "降低", "提升", "节省", "管理", "负责", "带领", "性能", "延迟",
}

var structuralWords = []string{"模板", "template", "章节", "section", "步骤", "step", "第"}

// normalizeText 统一全角/中文标点与常见单位写法，便于抽数（不改变语义）。
func normalizeText(s string) string {
	r := strings.NewReplacer(
		"，", ",", "．", ".", "％", "%", "＄", "$", "￥", "¥", "－", "-", "–", "-", "—", "-",
		"～", "~", "：", ":", "；", ";", "（", "(", "）", ")", "\u00a0", " ",
	)
	return r.Replace(s)
}

func parseFloat(s string) float64 {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func unitGroup(u string) string {
	switch u {
	case "%":
		return "%"
	case "x":
		return "x"
	case "ms":
		return "ms"
	case "s":
		return "s"
	case "currency":
		return "currency"
	case "people":
		return "people"
	case "projects", "versions", "count":
		return "count"
	case "days":
		return "days"
	case "year_duration":
		return "year_duration"
	case "month_duration":
		return "month_duration"
	default:
		return ""
	}
}

func unitOfSuffix(suffix string, hasCurrency bool) (string, float64) {
	s := strings.ToLower(strings.TrimSpace(suffix))
	switch s {
	case "%", "percent":
		return "%", 1
	case "亿", "億":
		return "count", 100000000
	case "万":
		return "count", 10000
	case "千":
		return "count", 1000
	case "k":
		return "count", 1000
	case "m":
		return "count", 1000000
	case "ms":
		return "ms", 1
	case "s":
		return "s", 1
	case "x":
		return "x", 1
	case "年", "year", "years":
		return "year_duration", 1
	case "个月", "month", "months":
		return "month_duration", 1
	case "天", "日", "day", "days":
		return "days", 1
	case "次", "场":
		return "count", 1
	case "人", "名", "user", "users", "people":
		return "people", 1
	case "project", "projects", "version", "versions":
		return "count", 1
	case "client", "clients", "customer", "customers", "team", "teams":
		return "people", 1
	case "revenue", "dollar", "dollars":
		return "currency", 1
	case "周", "星期", "week", "weeks":
		return "days", 7
	}
	if hasCurrency {
		return "currency", 1
	}
	return "", 1
}

func contextAround(text string, start, end, radius int) string {
	// 用 rune 切，避免截断 UTF-8。
	rs := []rune(text)
	rsStart := utf8.RuneCountInString(text[:start])
	rsEnd := rsStart + utf8.RuneCountInString(text[start:end])
	lo, hi := rsStart-radius, rsEnd+radius
	if lo < 0 {
		lo = 0
	}
	if hi > len(rs) {
		hi = len(rs)
	}
	return strings.TrimSpace(strings.Join(strings.Fields(string(rs[lo:hi])), " "))
}

func isApprox(s string) bool {
	for _, m := range []string{"约", "大约", "近", "大概", "左右", "≈", "~"} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

func containsAny(s string, words []string) bool {
	low := strings.ToLower(s)
	for _, w := range words {
		if strings.Contains(low, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// extractNumTokens 抽数并归一化。跳过字母/下划线/编号前缀后的数字（R004/J006/v1.2 等）。
func extractNumTokens(text string) []numToken {
	text = normalizeText(text)
	ms := reNumToken.FindAllStringSubmatchIndex(text, -1)
	out := make([]numToken, 0, len(ms))
	for _, m := range ms {
		start, end := m[0], m[1]
		if start > 0 {
			prev := text[start-1]
			if (prev >= 'A' && prev <= 'Z') || (prev >= 'a' && prev <= 'z') || prev == '_' {
				continue
			}
		}
		raw := strings.TrimSpace(text[start:end])
		// leading currency / unit suffix groups
		numStr := ""
		hasCurrency := false
		suffix := ""
		for g := 2; g+1 < len(m); g += 2 {
			if m[g] < 0 {
				continue
			}
			if g == 2 {
				hasCurrency = true
			} else if g == 4 {
				numStr = text[m[g]:m[g+1]]
			} else if g == 6 {
				suffix = text[m[g]:m[g+1]]
			}
		}
		if numStr == "" {
			continue
		}
		unit, mult := unitOfSuffix(suffix, hasCurrency)
		val := parseFloat(numStr) * mult
		ctx := contextAround(text, start, end, 18)
		out = append(out, numToken{Raw: raw, Value: val, Unit: unit, Context: ctx, Approx: isApprox(ctx)})
	}
	return out
}

type allowedNumbers struct {
	byValue map[string]map[string]bool
}

func newAllowed() *allowedNumbers {
	return &allowedNumbers{byValue: map[string]map[string]bool{}}
}
func numKey(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
func (a *allowedNumbers) add(v float64, unit string) {
	if v < 0 {
		v = -v
	}
	k := numKey(v)
	if a.byValue[k] == nil {
		a.byValue[k] = map[string]bool{}
	}
	a.byValue[k][unit] = true
}
func (a *allowedNumbers) match(v float64, unit string) bool {
	k := numKey(v)
	units, ok := a.byValue[k]
	if !ok {
		return false
	}
	if unit == "" || units[""] {
		return true
	}
	if units[unit] {
		return true
	}
	g := unitGroup(unit)
	for u := range units {
		if g != "" && unitGroup(u) == g {
			return true
		}
	}
	return false
}

func (a *allowedNumbers) addDerived(src []numToken) {
	// 同单位两数 → 差值 / 百分比 / 倍数（800ms→300ms = 62.5%、500ms、2.67x）。
	byGroup := map[string][]numToken{}
	for _, t := range src {
		g := unitGroup(t.Unit)
		if g == "" || t.Value <= 0 {
			continue
		}
		byGroup[g] = append(byGroup[g], t)
	}
	for _, list := range byGroup {
		for i := 0; i < len(list); i++ {
			for j := i + 1; j < len(list); j++ {
				aVal, bVal := list[i].Value, list[j].Value
				if aVal < bVal {
					aVal, bVal = bVal, aVal
				}
				if aVal <= 0 || bVal <= 0 {
					continue
				}
				a.add(aVal-bVal, list[i].Unit)
				a.add((aVal-bVal)/aVal*100, "%")
				a.add((aVal-bVal)/bVal*100, "%")
				a.add(aVal/bVal, "x")
			}
		}
	}
}

func addDateDerivations(srcText string, a *allowedNumbers) {
	normalized := normalizeText(srcText)
	for _, m := range reDateSpan.FindAllStringSubmatch(normalized, -1) {
		y1, _ := strconv.Atoi(m[1])
		y2, _ := strconv.Atoi(m[2])
		if y1 > 0 && y2 > y1 {
			diff := float64(y2 - y1)
			a.add(diff, "year_duration")
			a.add(diff, "") // 4 年 / 4 years 均放行
		}
	}
	// 独立年份两两相减（2019 与 2023 都在证据里 → 4 年）。
	years := []float64{}
	for _, m := range reYear.FindAllString(normalized, -1) {
		if v, err := strconv.Atoi(m); err == nil {
			years = append(years, float64(v))
		}
	}
	for i := 0; i < len(years); i++ {
		for j := i + 1; j < len(years); j++ {
			d := years[i] - years[j]
			if d < 0 {
				d = -d
			}
			if d > 0 && d < 60 {
				a.add(d, "year_duration")
				a.add(d, "")
			}
		}
	}
}

// collectStrings 把任意 JSON 结构里的字符串拼起来（approved operations 的 replacement/user_text 等）。
func collectStrings(v any, b *strings.Builder) {
	switch x := v.(type) {
	case string:
		b.WriteString(" " + x)
	case map[string]any:
		for _, val := range x {
			collectStrings(val, b)
		}
	case []any:
		for _, it := range x {
			collectStrings(it, b)
		}
	}
}

// ValidateNumberClaims 返回结构化数字警告（不产生硬错误）。
func ValidateNumberClaims(outputText string, sources []string) []NumberWarning {
	srcText := strings.Join(sources, "\n")
	srcTokens := extractNumTokens(srcText)
	allowed := newAllowed()
	for _, t := range srcTokens {
		allowed.add(t.Value, t.Unit)
	}
	// 原始来源里的纯年份也加入（2023.09 的匹配值是 2023.09，额外补 2023）。
	for _, m := range reYear.FindAllString(normalizeText(srcText), -1) {
		if v, err := strconv.Atoi(m); err == nil {
			allowed.add(float64(v), "")
			allowed.add(float64(v), "year_duration")
		}
	}
	allowed.addDerived(srcTokens)
	addDateDerivations(srcText, allowed)

	outTokens := extractNumTokens(outputText)
	out := []NumberWarning{}
	seen := map[string]bool{}
	for _, t := range outTokens {
		if t.Value == 0 {
			continue
		}
		if strings.ContainsAny(t.Raw, "$¥") && t.Unit == "currency" {
			// 价格/金额也按来源校验；没有来源时仍 warning（不阻断）。
		}
		// 年份：可推导/证据里出现就不警告；4 位年份一律不作为业绩数字。
		intVal := int(t.Value)
		isYear := t.Unit == "" && float64(intVal) == t.Value && intVal >= 1900 && intVal <= 2100 &&
			!strings.Contains(t.Raw, ",") && !strings.Contains(t.Raw, ".")
		if isYear {
			continue
		}
		if allowed.match(t.Value, t.Unit) {
			continue
		}
		// 结构性数字（章节/模板数/步骤）不警告。
		if containsAny(t.Context, structuralWords) {
			continue
		}
		// 没有业绩语境、也不是百分比/倍数/时长等业绩单位 → 视为结构性/普通数字，不警告。
		perf := unitGroup(t.Unit) != "" || t.Unit != ""
		if !perf && !containsAny(t.Context, perfWords) {
			continue
		}
		reason := "未在证据（简历原文 / 回答 / 改写依据）中找到来源，也无法由证据推导"
		if t.Approx {
			reason = "约数/区间，未能自动验证来源；请确认后再使用"
		}
		key := t.Raw + "|" + reason
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, NumberWarning{Number: t.Raw, Context: t.Context, Reason: reason})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out
}

func numberWarningStrings(ws []NumberWarning) []string {
	out := make([]string, 0, len(ws))
	for _, w := range ws {
		out = append(out, fmt.Sprintf("number_not_sourced: %s (%s)", w.Number, w.Context))
	}
	return out
}
