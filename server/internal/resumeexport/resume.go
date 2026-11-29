// Package resumeexport — v7.1 P2 简历 JSON → 英文 PDF / DOCX（r12）。
//
// 口径：
//   - 输入是 rewrite_runs.p2_output_json 里的完整 resume JSON（header + sections）；
//   - 只渲染英文内容（拉丁扩展字符按 WinAnsi 处理；CJK 替换为 '?'，交付物不出现乱码）；
//   - 模板差异只影响版式（字号/边距/标题线/颜色/字体），**不调用任何模型**；
//   - 未知 template_id 一律回退 ats_classic（导出永不因模板名失败）。
package resumeexport

import (
	"encoding/json"
	"strings"
)

// Resume 可渲染的简历结构（P2 resume 子集的只读投影）。
type Resume struct {
	Name              string
	Headline          string
	Location          string
	WorkAuthorization string
	Contacts          []string
	Links             []string
	Sections          []Section
}

// Section 小节。
type Section struct {
	ID      string
	Title   string
	Type    string
	Items   []string
	Groups  []SkillGroup
	Entries []Entry
}

// SkillGroup 技能分组（label 可为空）。
type SkillGroup struct {
	Label string
	Items []string
}

// Entry 经历/教育条目。
type Entry struct {
	Organization string
	Role         string
	Location     string
	Period       string
	Institution  string
	Credential   string
	Summary      []string
	Bullets      []string
	Details      []string
}

// ParseJSON 解析 P2 输出（兼容整份 {"resume":...} 或只给 resume 对象）。
func ParseJSON(raw []byte) (*Resume, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if v, ok := doc["resume"]; ok && v != nil {
		return Parse(v), nil
	}
	return Parse(doc), nil
}

// Parse 从 P2 resume 对象投影出可渲染结构（缺失字段按空处理，不报错）。
func Parse(v any) *Resume {
	m := asMap(v)
	r := &Resume{}
	if m == nil {
		return r
	}
	h := asMap(m["header"])
	r.Name = asString(h["name"])
	if hl := asMap(h["headline"]); hl != nil {
		r.Headline = asString(hl["text"])
	}
	r.Location = headerText(h["location"], []string{"city", "state", "country"}, ", ")
	r.WorkAuthorization = headerWorkAuth(h["work_authorization"])
	for _, c := range asSlice(h["contacts"]) {
		cm := asMap(c)
		if val := strings.TrimSpace(asString(cm["value"])); val != "" {
			r.Contacts = append(r.Contacts, val)
		}
	}
	for _, l := range asSlice(h["links"]) {
		// r118：links 允许三种写法——
		//   "linkedin.com/in/x"                   纯字符串（北美简历最常见）
		//   {"url": "...", "label": "LinkedIn"}   带标签对象
		//   {"type": "linkedin", "url": "..."}    带类型对象（label 缺省用 type 首字母大写）
		// 之前只认对象，纯字符串会被静默丢掉，导致 LinkedIn 永远不显示。
		if s := strings.TrimSpace(asString(l)); s != "" {
			r.Links = append(r.Links, prettyLink(s))
			continue
		}
		lm := asMap(l)
		if lm == nil {
			continue
		}
		u := strings.TrimSpace(asString(lm["url"]))
		if u == "" {
			u = strings.TrimSpace(asString(lm["href"]))
		}
		if u == "" {
			u = strings.TrimSpace(asString(lm["value"]))
		}
		if u == "" {
			continue
		}
		label := strings.TrimSpace(asString(lm["label"]))
		if label == "" {
			label = strings.TrimSpace(asString(lm["type"]))
			if label != "" {
				label = strings.ToUpper(label[:1]) + label[1:]
			}
		}
		pu := prettyLink(u)
		// label 已含在 URL 里（"LinkedIn: linkedin.com/in/x"）就别重复。
		if label != "" && !strings.HasPrefix(strings.ToLower(pu), strings.ToLower(label)) {
			r.Links = append(r.Links, label+": "+pu)
		} else {
			r.Links = append(r.Links, pu)
		}
	}
	for _, sv := range asSlice(m["sections"]) {
		sm := asMap(sv)
		if sm == nil {
			continue
		}
		sec := Section{
			ID:    strings.TrimSpace(asString(sm["id"])),
			Title: strings.TrimSpace(asString(sm["title"])),
			Type:  strings.ToLower(strings.TrimSpace(asString(sm["type"]))),
		}
		for _, it := range asSlice(sm["items"]) {
			if t := textOf(it); t != "" {
				sec.Items = append(sec.Items, t)
			}
		}
		for _, gv := range asSlice(sm["groups"]) {
			gm := asMap(gv)
			if gm == nil {
				continue
			}
			g := SkillGroup{Label: strings.TrimSpace(asString(gm["label"]))}
			for _, it := range asSlice(gm["items"]) {
				if t := textOf(it); t != "" {
					g.Items = append(g.Items, t)
				}
			}
			if len(g.Items) > 0 {
				sec.Groups = append(sec.Groups, g)
			}
		}
		for _, ev := range asSlice(sm["entries"]) {
			em := asMap(ev)
			if em == nil {
				continue
			}
			e := Entry{
				Organization: strings.TrimSpace(asString(em["organization"])),
				Role:         strings.TrimSpace(asString(em["role"])),
				Location:     strings.TrimSpace(asString(em["location"])),
				Period:       strings.TrimSpace(asString(em["period"])),
				Institution:  strings.TrimSpace(asString(em["institution"])),
				Credential:   strings.TrimSpace(asString(em["credential"])),
			}
			for _, sv := range asSlice(em["summary"]) {
				if t := textOf(sv); t != "" {
					e.Summary = append(e.Summary, t)
				}
			}
			for _, bv := range asSlice(em["bullets"]) {
				if t := textOf(bv); t != "" {
					e.Bullets = append(e.Bullets, t)
				}
			}
			for _, dv := range asSlice(em["details"]) {
				if t := textOf(dv); t != "" {
					e.Details = append(e.Details, t)
				}
			}
			if e.empty() {
				continue
			}
			sec.Entries = append(sec.Entries, e)
		}
		if sec.empty() {
			continue
		}
		r.Sections = append(r.Sections, sec)
	}
	return r
}

func (e Entry) empty() bool {
	return e.Organization == "" && e.Role == "" && e.Institution == "" && e.Credential == "" &&
		e.Period == "" && e.Location == "" && len(e.Summary) == 0 && len(e.Bullets) == 0 && len(e.Details) == 0
}

func (s Section) empty() bool {
	return len(s.Items) == 0 && len(s.Groups) == 0 && len(s.Entries) == 0
}

// DisplayTitle 小节标题：优先用 P2 给的标题，缺失时按 id/type 回退（英文）。
func (s Section) DisplayTitle() string {
	if t := strings.TrimSpace(s.Title); t != "" {
		return t
	}
	switch strings.ToLower(s.ID) {
	case "summary":
		return "Summary"
	case "highlights":
		return "Highlights"
	case "skills":
		return "Skills"
	case "experience":
		return "Experience"
	case "projects":
		return "Projects"
	case "education":
		return "Education"
	case "certifications":
		return "Certifications"
	case "awards":
		return "Awards"
	}
	switch strings.ToLower(s.Type) {
	case "paragraphs":
		return "Summary"
	case "bullets", "list":
		return "Highlights"
	case "skills":
		return "Skills"
	case "experience":
		return "Experience"
	case "education":
		return "Education"
	}
	return ""
}

// IsBulletList 该小节是否逐条渲染（bullets/list）。
func (s Section) IsBulletList() bool {
	switch strings.ToLower(s.Type) {
	case "bullets", "list":
		return true
	}
	return false
}

// ContactLine 联系方式单行（PDF/DOCX 共用，英文分隔符）。
// r45b：Location / WorkAuthorization 有值才拼入（不编造、不占位）。
func (r *Resume) ContactLine() string {
	parts := append([]string{}, r.Contacts...)
	if loc := strings.TrimSpace(r.Location); loc != "" {
		parts = append(parts, loc)
	}
	parts = append(parts, r.Links...)
	if wa := strings.TrimSpace(r.WorkAuthorization); wa != "" {
		parts = append(parts, wa)
	}
	return strings.Join(parts, "  |  ")
}

// MissingFields 缺失的联系方式项（r45b）：email / phone / linkedin（小写，固定顺序）。
// 只用于导出提示与 DOCX 占位；PDF 永不渲染占位。
func (r *Resume) MissingFields() []string {
	out := []string{}
	hasEmail, hasPhone, hasLinkedIn := false, false, false
	for _, c := range r.Contacts {
		v := strings.TrimSpace(c)
		if v == "" {
			continue
		}
		if strings.Contains(strings.ToLower(v), "linkedin") {
			hasLinkedIn = true
			continue
		}
		if strings.Contains(v, "@") && !strings.HasPrefix(strings.ToLower(v), "http") {
			hasEmail = true
			continue
		}
		digits := 0
		for _, ru := range v {
			if ru >= '0' && ru <= '9' {
				digits++
			}
		}
		if digits >= 7 && !strings.Contains(strings.ToLower(v), "linkedin") {
			hasPhone = true
		}
	}
	for _, l := range r.Links {
		if strings.Contains(strings.ToLower(l), "linkedin") {
			hasLinkedIn = true
		}
	}
	if !hasEmail {
		out = append(out, "email")
	}
	if !hasPhone {
		out = append(out, "phone")
	}
	if !hasLinkedIn {
		out = append(out, "linkedin")
	}
	return out
}

// DocxPlaceholderLine 缺失项占位（纯 ASCII 单词 + 下划线；仅 DOCX 使用）。
func (r *Resume) DocxPlaceholderLine() string {
	parts := []string{}
	for _, f := range r.MissingFields() {
		switch f {
		case "email":
			parts = append(parts, "Email:__________")
		case "phone":
			parts = append(parts, "Phone:__________")
		case "linkedin":
			parts = append(parts, "LinkedIn:__________")
		}
	}
	return strings.Join(parts, " · ")
}

func headerText(v any, keys []string, sep string) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	m := asMap(v)
	if m == nil {
		return ""
	}
	parts := []string{}
	for _, k := range keys {
		if p := strings.TrimSpace(asString(m[k])); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, sep)
}

func headerWorkAuth(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	m := asMap(v)
	if m == nil {
		return ""
	}
	if st := strings.TrimSpace(asString(m["status"])); st != "" && !strings.EqualFold(st, "unknown") {
		return st
	}
	if b, _ := m["requires_sponsorship"].(bool); b {
		return "requires sponsorship"
	}
	return strings.TrimSpace(asString(m["note"]))
}

// prettyLink 打印用链接：去掉 scheme / www. / 尾部斜杠。
// 北美简历习惯写 "linkedin.com/in/name" 而不是完整 URL（省一行、更像印刷品）。
func prettyLink(s string) string {
	s = strings.TrimSpace(s)
	low := strings.ToLower(s)
	for _, p := range []string{"https://", "http://"} {
		if strings.HasPrefix(low, p) {
			s, low = s[len(p):], low[len(p):]
			break
		}
	}
	if strings.HasPrefix(low, "www.") {
		s, low = s[4:], low[4:]
	}
	return strings.TrimRight(s, "/")
}

/* ---------- JSON 宽松读取 ---------- */

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func asSlice(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

// textOf 读取 P2 text item（{"text": "..."}），兼容纯字符串。
func textOf(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	m := asMap(v)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(asString(m["text"]))
}
