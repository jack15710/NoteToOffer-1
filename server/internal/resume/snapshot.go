package resume

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
)

type Contact struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type Link struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

type Profile struct {
	Name              string    `json:"name"`
	HeadlineOverride  string    `json:"headline_override"`
	Email             string    `json:"email"`
	Phone             string    `json:"phone"`
	Contacts          []Contact `json:"contacts"`
	Links             []Link    `json:"links"`
	Location          string    `json:"location"`
	WorkAuthorization string    `json:"work_authorization"`
}

// BadInputError 输入质量不合格（422），与权益类 GateError（402）区分。
type BadInputError struct{ Msg string }

func (e *BadInputError) Error() string { return e.Msg }

type Unit struct {
	ID       string `json:"id"`
	Seq      int    `json:"seq"`
	Section  string `json:"section"`
	Kind     string `json:"kind"`
	Text     string `json:"text"`
	ParentID string `json:"parent_id"`
	// r43b：解析器在原文中的行号（1-based；0=未命中）。规则切分（Clean/Split）不带行号，
	// omitempty 保证旧快照/旧 API 形状不变。
	SourceStartLine int `json:"source_start_line,omitempty"`
	SourceEndLine   int `json:"source_end_line,omitempty"`
}

type Snapshot struct {
	ID                 string  `json:"snapshot_id"`
	AccountID          string  `json:"-"`
	SourceHistoryID    string  `json:"source_history_id"`
	CleanedText        string  `json:"cleaned_text"`
	PreprocessingNotes string  `json:"preprocessing_notes"`
	Profile            Profile `json:"profile"`
	Units              []Unit  `json:"units"`
	CreatedAt          string  `json:"created_at"`
}

var (
	reEmail = regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}`)
	// rePhoneCandidates 只负责找「像电话号码的片段」；是否真的是电话由 extractPhone/
	// isValidPhone 判定（≥7 位数字、括号成对、排除年份/日期区间）。
	// r63 回归：旧正则 `(?:\+?\d[\d\s\-()]{7,}\d)` 会把 "2023 - 2024" 当电话，
	// 且 `(415) 555-0100` 因正则从数字起匹配而丢掉左括号。
	// 结构：可选国家码 + 可选 (区号) + 3~4 位 + 3~4 位 (+ 2~4 位)，避免跨「空格-空格」吞日期。
	rePhoneCandidates = regexp.MustCompile(`(?:\+\d{1,3}[\s.-]?)?(?:\(\d{2,4}\)[\s.-]?)?\d{3,4}[\s.-]?\d{3,4}(?:[\s.-]?\d{2,4})?`)
	reURL             = regexp.MustCompile(`(?i)(https?://[^\s]+|www\.[^\s]+|linkedin\.com/[^\s]+)`)
	reBullet          = regexp.MustCompile(`^\s*[•·▪◦‣∙●○◆◇\-–—*]\s+`)
	reToken           = regexp.MustCompile(`\{\{[^{}]*\}\}`)
	reBracket         = regexp.MustCompile(`^\[[A-Za-z ]+\]$`)
)

var (
	reNameLabel  = regexp.MustCompile(`^(?:姓名|Name)\s*[:：]\s*(.+)$`)
	rePhoneLabel = regexp.MustCompile(`^(?:手机|电话|Phone|Tel|Mobile)\s*[:：]\s*(.+)$`)
	reEmailLabel = regexp.MustCompile(`^(?:邮箱|Email|E-mail)\s*[:：]\s*(.+)$`)
	reLocLabel   = regexp.MustCompile(`^(?:现居|地址|所在地|Location|Address)\s*[:：]\s*(.+)$`)
	rePIILabel   = regexp.MustCompile(`^(?:性别|出生年月|出生日期|年龄|政治面貌|婚姻状况|籍贯)\s*[:：]`)
)

var sectionNames = map[string]string{
	"summary": "summary", "profile": "summary", "objective": "summary", "about": "summary",
	"experience": "experience", "work experience": "experience", "employment": "experience", "professional experience": "experience",
	"education": "education", "projects": "projects", "project experience": "projects",
	"skills": "skills", "technical skills": "skills", "core competencies": "skills", "competencies": "skills",
	"certifications": "certifications", "certificates": "certifications",
	"awards": "awards", "honors": "awards", "publications": "other",
	"leadership": "experience", "activities": "experience", "volunteer": "experience",
	"教育背景": "education", "教育经历": "education", "学历": "education",
	"工作经历": "experience", "工作经验": "experience", "实习经历": "experience", "职业经历": "experience",
	"项目经历": "projects", "项目经验": "projects", "项目": "projects",
	"技能": "skills", "专业技能": "skills", "技能特长": "skills", "技术栈": "skills",
	"自我评价": "summary", "个人总结": "summary", "个人简介": "summary", "总结": "summary",
	"荣誉奖项": "awards", "获奖经历": "awards", "证书": "certifications", "资格证书": "certifications",
	"校园经历": "experience", "社团经历": "experience", "研究经历": "experience",
}

// Clean 执行 B1 清洗；返回 cleaned、notes、profile。
func Clean(raw string) (string, []string, Profile) {
	var prof Profile
	// B1 前置：去空行/修乱码/HTML/页码/断词（模型不再检查这些）
	raw, notes := Preprocess(raw)

	// 1) 控制字符/零宽/BOM/软连字符
	var b strings.Builder
	removed := 0
	for _, r := range raw {
		switch r {
		case '\uFEFF', '\u200B', '\u200C', '\u200D', '\u00AD', '\u2060':
			removed++
			continue
		case '\t':
			b.WriteRune(' ')
			continue
		}
		if r < 32 && r != '\n' {
			removed++
			continue
		}
		b.WriteRune(r)
	}
	raw = strings.ReplaceAll(b.String(), "\u00A0", " ")
	if removed > 0 {
		notes = append(notes, "removed control/zero-width/BOM chars")
	}

	lines := strings.Split(raw, "\n")
	// 2) 模板残留行 + 联系方式抽取
	kept := make([]string, 0, len(lines))
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" {
			kept = append(kept, "")
			continue
		}
		if strings.HasPrefix(t, "---PAGE") || strings.HasPrefix(t, "--- PAGE") || regexp.MustCompile(`^[-—]{2,}\s*PAGE`).MatchString(t) {
			continue
		}
		if reBracket.MatchString(t) || reToken.MatchString(t) && strings.TrimSpace(reToken.ReplaceAllString(t, "")) == "" {
			notes = append(notes, "template residue removed")
			continue
		}
		// 带标签的个人信息行：抽到 profile，不进 P1 units
		if m := reNameLabel.FindStringSubmatch(t); m != nil {
			prof.Name = strings.TrimSpace(m[1])
			notes = append(notes, "name moved to profile")
			continue
		}
		if m := rePhoneLabel.FindStringSubmatch(t); m != nil {
			if ph := extractPhone(m[1]); ph != "" {
				prof.Contacts = appendUniqueContact(prof.Contacts, "phone", ph)
			}
			continue
		}
		if m := reEmailLabel.FindStringSubmatch(t); m != nil {
			prof.Contacts = appendUniqueContact(prof.Contacts, "email", m[1])
			continue
		}
		if m := reLocLabel.FindStringSubmatch(t); m != nil {
			prof.Location = strings.TrimSpace(m[1])
			continue
		}
		if rePIILabel.MatchString(t) {
			continue
		}
		if em := reEmail.FindString(t); em != "" {
			prof.Contacts = appendUniqueContact(prof.Contacts, "email", em)
			t = strings.TrimSpace(reEmail.ReplaceAllString(t, ""))
		}
		if ph := extractPhone(t); ph != "" {
			prof.Contacts = appendUniqueContact(prof.Contacts, "phone", ph)
			t = strings.TrimSpace(strings.Replace(t, ph, "", 1))
		}
		if u := reURL.FindString(t); u != "" {
			prof.Links = append(prof.Links, Link{Label: "link", URL: strings.TrimSpace(u)})
			t = strings.TrimSpace(reURL.ReplaceAllString(t, ""))
		}
		// 只去掉纯联系行；行内还剩内容则保留剩余文本。
		if t == "" && i < 12 {
			continue
		}
		t = strings.Trim(t, " |·")
		for strings.Contains(t, "|  |") {
			t = strings.ReplaceAll(t, "|  |", "|")
		}
		t = strings.TrimSpace(t)
		if t == "" || t == "|" {
			continue
		}
		kept = append(kept, t)
	}
	lines = kept

	// 3) 姓名：首 12 行内、第一个章节标题之前、且不是章节名
	if prof.Name == "" {
		for i := 0; i < len(lines) && i < 12; i++ {
			t := strings.TrimSpace(lines[i])
			if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "-") {
				continue
			}
			if isSectionLine(t) {
				break
			}
			if isNameLine(t) {
				prof.Name = t
				lines[i] = ""
				notes = append(notes, "name moved to profile")
				break
			}
		}
	}

	// r18：中文姓名不能直接进英文简历；不自动音译，由用户在生成前填写拼音/英文名。
	if ContainsHan(prof.Name) {
		notes = append(notes, "profile.name 为中文名：生成英文简历前需用户确认拼音/英文名（系统不自动翻译）")
	}

	// 4) bullet/heading 归一 + 合并硬换行
	out := make([]string, 0, len(lines))
	joined := 0
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" {
			if len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
			continue
		}
		if reBullet.MatchString(t) {
			t = "- " + strings.TrimSpace(reBullet.ReplaceAllString(t, ""))
		} else {
			key := strings.ToLower(strings.TrimSuffix(t, ":"))
			if sec, ok := sectionNames[key]; ok {
				t = "# " + strings.TrimSpace(t)
				_ = sec
			} else if isUpperHeading(t) {
				t = "# " + strings.TrimSpace(t)
			}
		}
		if len(out) > 0 && out[len(out)-1] != "" && !strings.HasPrefix(t, "-") && !strings.HasPrefix(t, "#") &&
			!strings.HasPrefix(out[len(out)-1], "#") && !endsSentence(out[len(out)-1]) &&
			!isSectionLine(t) && !looksLikeEntryHeading(t) {
			out[len(out)-1] += " " + t
			joined++
			continue
		}
		out = append(out, t)
	}
	if joined > 0 {
		notes = append(notes, "joined hard-wrapped lines")
	}
	cleaned := strings.TrimSpace(strings.Join(out, "\n"))
	return cleaned, notes, prof
}

func appendUniqueContact(cs []Contact, typ, val string) []Contact {
	val = strings.TrimSpace(val)
	if val == "" {
		return cs
	}
	for _, c := range cs {
		if strings.EqualFold(c.Value, val) {
			return cs
		}
	}
	return append(cs, Contact{Type: typ, Value: val})
}

// extractPhone 返回一行里第一个「像电话」的片段；年份/日期区间、位数不足、
// 括号不成对的候选一律跳过（继续找后面的候选，避免日期在前时漏掉真电话）。
//
// r63 用户口径：教育年份（2018 - 2022、09/2023 - 06/2024）绝不能进 contacts；
// 电话必须 ≥7 位数字且括号成对（`(415) 555-0100` 要连左括号一起保留）。
func extractPhone(t string) string {
	for _, loc := range rePhoneCandidates.FindAllStringIndex(t, -1) {
		// `415) 555-0100`：正则从 555 起能匹配到 7 位，但前面紧挨着一个孤立的 ')'，
		// 说明区号括号残缺——这属于「括号必须成对」的拒绝场景，不能退化成半截号码。
		if precededByStrayCloseParen(t, loc[0]) {
			continue
		}
		cand := strings.TrimSpace(t[loc[0]:loc[1]])
		if isValidPhone(cand) {
			return cand
		}
	}
	return ""
}

func precededByStrayCloseParen(s string, start int) bool {
	for i := start - 1; i >= 0; i-- {
		switch s[i] {
		case ' ', '\t':
			continue
		case ')':
			return true
		default:
			return false
		}
	}
	return false
}

func isValidPhone(s string) bool {
	if s == "" {
		return false
	}
	if countDigits(s) < 7 {
		return false
	}
	if !phoneParensBalanced(s) {
		return false
	}
	return !looksLikeDateRange(s)
}

func countDigits(s string) int {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}

// phoneParensBalanced 要求左右括号数量相等且顺序合法（不允许 `)(`）。
func phoneParensBalanced(s string) bool {
	depth := 0
	for _, r := range s {
		switch r {
		case '(':
			depth++
			if depth > 1 {
				return false
			}
		case ')':
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}

// looksLikeDateRange 识别由年份/月份 token 组成的区间（2023 - 2024、2018-2022、
// 09/2023 - 06/2024、2018.09—2022.06），这类候选即使数字够 7 位也不能当电话。
func looksLikeDateRange(s string) bool {
	parts := strings.FieldsFunc(s, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', '-', '–', '—', '/', '.', '(', ')':
			return true
		}
		return false
	})
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if !isDateLikeToken(p) {
			return false
		}
	}
	return true
}

// isDateLikeToken：1–2 位月份/日期，或 19xx/20xx 四位年份。
func isDateLikeToken(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	for _, r := range p {
		if r < '0' || r > '9' {
			return false
		}
	}
	switch len(p) {
	case 1, 2:
		return true
	case 4:
		return strings.HasPrefix(p, "19") || strings.HasPrefix(p, "20")
	}
	return false
}

func isNameLine(t string) bool {
	if len(t) > 40 {
		return false
	}
	if reEmail.MatchString(t) || extractPhone(t) != "" || reURL.MatchString(t) {
		return false
	}
	if strings.ContainsAny(t, "|/·•") || strings.Contains(t, "@") {
		return false
	}
	cjk := 0
	for _, r := range t {
		if unicode.Is(unicode.Han, r) {
			cjk++
		}
	}
	if cjk >= 2 && cjk <= 6 && len([]rune(t)) <= 8 {
		return true
	}
	fields := strings.Fields(t)
	if len(fields) >= 2 && len(fields) <= 4 && !strings.Contains(t, ",") {
		ok := true
		for _, f := range fields {
			for _, r := range f {
				if !unicode.IsLetter(r) && r != '-' && r != '\'' && r != '.' {
					ok = false
					break
				}
			}
		}
		return ok
	}
	return false
}

func isUpperHeading(t string) bool {
	r := []rune(t)
	if len(r) < 3 || len(r) > 40 {
		return false
	}
	letters, upper := 0, 0
	for _, c := range r {
		if unicode.IsLetter(c) {
			letters++
			if unicode.IsUpper(c) {
				upper++
			}
		}
	}
	return letters >= 3 && upper == letters
}

func endsSentence(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	return strings.ContainsAny(s[len(s)-1:], ".!?。！？:：;；")
}

func isSectionLine(t string) bool {
	key := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(t, "# ")), ":"))
	_, ok := sectionNames[key]
	return ok
}

// Split 执行 B2 切分；保证 join(units) 与 cleaned 一致（忽略尾随空白）。
func Split(cleaned string) []Unit {
	lines := strings.Split(cleaned, "\n")
	units := make([]Unit, 0, len(lines))
	section := "header"
	seq := 0
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		seq++
		kind := "paragraph"
		if strings.HasPrefix(t, "# ") {
			kind = "heading"
			name := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(t, "# ")))
			if sec, ok := sectionNames[strings.TrimSuffix(name, ":")]; ok {
				section = sec
			}
		} else if strings.HasPrefix(t, "- ") {
			kind = "bullet"
		} else if section == "skills" {
			kind = "skills"
		} else if (section == "experience" || section == "education") && looksLikeEntryHeading(t) {
			kind = "entry_heading"
		}
		units = append(units, Unit{ID: unitID(seq), Seq: seq, Section: section, Kind: kind, Text: t})
	}
	// join check（忽略空行；Clean 会压缩空行，比较非空行序）
	var sb strings.Builder
	for i, u := range units {
		if i > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString(u.Text)
	}
	var rawLines []string
	for _, ln := range strings.Split(cleaned, "\n") {
		if strings.TrimSpace(ln) != "" {
			rawLines = append(rawLines, strings.TrimSpace(ln))
		}
	}
	if strings.TrimSpace(sb.String()) != strings.Join(rawLines, "\n") {
		// 回落：一行一 unit；section 逐行重算（不复用循环末值）
		units = units[:0]
		seq = 0
		sec := "header"
		for _, ln := range rawLines {
			seq++
			kind := "paragraph"
			if strings.HasPrefix(ln, "# ") {
				kind = "heading"
				name := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(ln, "# ")), ":"))
				if sc, ok := sectionNames[name]; ok {
					sec = sc
				}
			} else if strings.HasPrefix(ln, "- ") {
				kind = "bullet"
			} else if sec == "skills" {
				kind = "skills"
			}
			units = append(units, Unit{ID: unitID(seq), Seq: seq, Section: sec, Kind: kind, Text: ln})
		}
	}
	return units
}

func unitID(seq int) string {
	if seq > 999 {
		return "R" + pad4(seq)
	}
	return "R" + pad3(seq)
}

func pad3(n int) string {
	s := "000" + itoa(n)
	return s[len(s)-3:]
}
func pad4(n int) string {
	s := "0000" + itoa(n)
	return s[len(s)-4:]
}
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

var dateRe = regexp.MustCompile(`(?i)(19|20)\d{2}\s*[-–—/]\s*((19|20)\d{2}|present|now|至今)`)

func looksLikeEntryHeading(t string) bool {
	if len([]rune(t)) > 120 {
		return false
	}
	return dateRe.MatchString(t) || strings.Contains(t, " | ") || strings.Contains(t, "｜")
}

// CreateSnapshot B1/B2 + 落库（上传同时写 resume_history(source=upload)）。
func (s *Service) CreateSnapshot(accountID, source, fileName, text string) (*Snapshot, error) {
	if strings.TrimSpace(text) == "" {
		return nil, errf("resume text empty")
	}
	if issue := TextQualityIssue(text); issue != "" {
		return nil, &BadInputError{Msg: "简历文本无法按顺序读取（" + issue + "）；请换一份 PDF/DOCX，或直接粘贴文本"}
	}
	cleaned, notes, prof := Clean(text)
	if prof.Contacts == nil {
		prof.Contacts = []Contact{}
	}
	if prof.Links == nil {
		prof.Links = []Link{}
	}
	units := Split(cleaned)
	if prof.Name == "" {
		notes = append(notes, "name not detected; user must fill profile.name")
	}
	hash := sha256.Sum256([]byte(cleaned))
	hashHex := hex.EncodeToString(hash[:])
	now := nowISO()

	// 上传版本（首页最近简历可见）
	histID := newID("ver_")
	if _, err := s.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,full_text,text_hash,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, histID, accountID, "", "upload", "", cleaned, hashHex, now); err != nil {
		return nil, err
	}
	snapID := newID("sn_")
	unitsJSON := marshal(units)
	if _, err := s.DB.Exec(`INSERT INTO resume_snapshots(id,account_id,source_history_id,cleaned_text,preprocessing_notes,profile_json,units_json,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, snapID, accountID, histID, cleaned, strings.Join(notes, "; "), marshal(prof), unitsJSON, now); err != nil {
		return nil, err
	}
	for _, u := range units {
		_, _ = s.DB.Exec(`INSERT OR REPLACE INTO resume_units(snapshot_id,id,seq,section,kind,text,parent_id) VALUES(?,?,?,?,?,?,?)`,
			snapID, u.ID, u.Seq, u.Section, u.Kind, u.Text, u.ParentID)
	}
	_, _ = s.DB.Exec(`INSERT OR REPLACE INTO units_cache(resume_hash,resume_text,units_json,prompt_version,created_at) VALUES(?,?,?,?,?)`,
		hashHex, cleaned, unitsJSON, "rule-v1", now)
	// profile：r45b 起按字段 fill-only（已有 name 不再阻断 email/phone/location/links 回填）。
	existing, _ := s.GetProfile(accountID)
	if merged, changed := fillProfileOnly(existing, prof); changed {
		if err := s.SaveProfile(accountID, merged); err != nil {
			logParseWarn("profile 回填失败: %v", err)
		}
	}
	// 埋点：快照真实落库成功才记（P0-2 漏斗第 3 步；只放 source/units/长度，不放正文）。
	s.emit("resume_snapshot_created", accountID, map[string]any{
		"source":      enumProp(source, "unknown"),
		"units":       len(units),
		"cleaned_len": len([]rune(cleaned)),
	})
	return &Snapshot{ID: snapID, AccountID: accountID, SourceHistoryID: histID, CleanedText: cleaned,
		PreprocessingNotes: strings.Join(notes, "; "), Profile: prof, Units: units, CreatedAt: now}, nil
}

func (s *Service) GetSnapshot(accountID, id string) (*Snapshot, error) {
	var sn Snapshot
	var profJSON, unitsJSON string
	err := s.DB.QueryRow(`SELECT id,account_id,source_history_id,cleaned_text,preprocessing_notes,profile_json,units_json,created_at
		FROM resume_snapshots WHERE id=? AND account_id=?`, id, accountID).Scan(&sn.ID, &sn.AccountID, &sn.SourceHistoryID,
		&sn.CleanedText, &sn.PreprocessingNotes, &profJSON, &unitsJSON, &sn.CreatedAt)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(profJSON), &sn.Profile)
	_ = json.Unmarshal([]byte(unitsJSON), &sn.Units)
	if sn.Profile.Contacts == nil {
		sn.Profile.Contacts = []Contact{}
	}
	if sn.Profile.Links == nil {
		sn.Profile.Links = []Link{}
	}
	return &sn, nil
}

func (s *Service) GetProfile(accountID string) (Profile, error) {
	var p Profile
	var cj, lj string
	err := s.DB.QueryRow(`SELECT name,headline_override,email,phone,contacts_json,links_json,location,work_authorization
		FROM resume_profiles WHERE account_id=?`, accountID).
		Scan(&p.Name, &p.HeadlineOverride, &p.Email, &p.Phone, &cj, &lj, &p.Location, &p.WorkAuthorization)
	if err == sql.ErrNoRows {
		return Profile{Contacts: []Contact{}, Links: []Link{}}, nil
	}
	if err != nil {
		return p, err
	}
	_ = json.Unmarshal([]byte(cj), &p.Contacts)
	_ = json.Unmarshal([]byte(lj), &p.Links)
	if p.Contacts == nil {
		p.Contacts = []Contact{}
	}
	if p.Links == nil {
		p.Links = []Link{}
	}
	// 兼容旧数据（r45b 之前只存 contacts_json）：邮箱/电话从 contacts 兜底推导。
	for _, c := range p.Contacts {
		switch strings.ToLower(strings.TrimSpace(c.Type)) {
		case "email":
			if p.Email == "" {
				p.Email = strings.TrimSpace(c.Value)
			}
		case "phone":
			if p.Phone == "" {
				p.Phone = strings.TrimSpace(c.Value)
			}
		}
	}
	return p, nil
}

func (s *Service) SaveProfile(accountID string, p Profile) error {
	p.Name = strings.TrimSpace(p.Name)
	p.Email = strings.TrimSpace(p.Email)
	p.Phone = strings.TrimSpace(p.Phone)
	p.Location = strings.TrimSpace(p.Location)
	p.WorkAuthorization = strings.TrimSpace(p.WorkAuthorization)
	// contacts_json 保持向后兼容：email/phone/location 有值但 contacts 缺失时补进去。
	if p.Email != "" {
		p.Contacts = ensureContact(p.Contacts, "email", p.Email)
	}
	if p.Phone != "" {
		p.Contacts = ensureContact(p.Contacts, "phone", p.Phone)
	}
	if p.Location != "" {
		p.Contacts = ensureContact(p.Contacts, "location", p.Location)
	}
	_, err := s.DB.Exec(`INSERT INTO resume_profiles(account_id,name,headline_override,email,phone,contacts_json,links_json,location,work_authorization,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(account_id) DO UPDATE SET name=excluded.name, headline_override=excluded.headline_override,
		email=excluded.email, phone=excluded.phone, contacts_json=excluded.contacts_json, links_json=excluded.links_json,
		location=excluded.location, work_authorization=excluded.work_authorization, updated_at=excluded.updated_at`,
		accountID, p.Name, p.HeadlineOverride, p.Email, p.Phone, marshal(p.Contacts), marshal(p.Links), p.Location, p.WorkAuthorization, nowISO())
	return err
}

// fillProfileOnly 把解析结果按字段补进已有 profile：只填空，绝不覆盖用户已有值。
// 返回 (合并结果, 是否有变化)；headline_override 永不自动改。
func fillProfileOnly(dst, src Profile) (Profile, bool) {
	changed := false
	set := func(dstField *string, srcVal string) {
		if strings.TrimSpace(*dstField) == "" && strings.TrimSpace(srcVal) != "" {
			*dstField = strings.TrimSpace(srcVal)
			changed = true
		}
	}
	set(&dst.Name, src.Name)
	set(&dst.Email, src.Email)
	set(&dst.Phone, src.Phone)
	set(&dst.Location, src.Location)
	set(&dst.WorkAuthorization, src.WorkAuthorization)
	if len(dst.Links) == 0 && len(src.Links) > 0 {
		dst.Links = append([]Link{}, src.Links...)
		changed = true
	}
	if len(dst.Contacts) == 0 && len(src.Contacts) > 0 {
		dst.Contacts = append([]Contact{}, src.Contacts...)
		changed = true
	}
	return dst, changed
}

// mergeParseProfile 模型 contact 优先、规则抽取兜底，填进 ParseOutcome.Profile。
func mergeParseProfile(base Profile, contact map[string]any) Profile {
	if len(contact) == 0 {
		return base
	}
	name := firstNonEmpty(strings.TrimSpace(asString(contact["full_name"])), strings.TrimSpace(asString(contact["name_en"])))
	if strings.TrimSpace(base.Name) == "" {
		base.Name = name
	}
	if email := strings.TrimSpace(asString(contact["email"])); email != "" {
		if base.Email == "" {
			base.Email = email
		}
		base.Contacts = ensureContact(base.Contacts, "email", email)
	}
	if phone := strings.TrimSpace(asString(contact["phone"])); phone != "" {
		if base.Phone == "" {
			base.Phone = phone
		}
		base.Contacts = ensureContact(base.Contacts, "phone", phone)
	}
	if loc := parseContactLocation(contact["location"]); loc != "" {
		if base.Location == "" {
			base.Location = loc
		}
	}
	if len(base.Links) == 0 {
		for _, l := range arr(contact["links"]) {
			m := strMap(l)
			url := strings.TrimSpace(asString(m["url"]))
			if url == "" {
				continue
			}
			label := strings.TrimSpace(asString(m["label"]))
			if label == "" {
				label = strings.TrimSpace(asString(m["type"]))
			}
			base.Links = append(base.Links, Link{Label: label, URL: url})
		}
	}
	if wa := parseContactWorkAuth(contact["work_authorization"]); wa != "" && base.WorkAuthorization == "" {
		base.WorkAuthorization = wa
	}
	return base
}

func parseContactLocation(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	m := strMap(v)
	if m == nil {
		return ""
	}
	parts := []string{}
	for _, k := range []string{"city", "state", "country"} {
		if p := strings.TrimSpace(asString(m[k])); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ", ")
}

func parseContactWorkAuth(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	m := strMap(v)
	if m == nil {
		return ""
	}
	status := strings.TrimSpace(asString(m["status"]))
	if status != "" && !strings.EqualFold(status, "unknown") {
		return status
	}
	if b, _ := m["requires_sponsorship"].(bool); b {
		return "requires sponsorship"
	}
	return strings.TrimSpace(asString(m["note"]))
}

// ensureContact 若 contacts 里没有同类型同值，则追加（保持旧 contacts_json 语义）。
func ensureContact(in []Contact, typ, value string) []Contact {
	value = strings.TrimSpace(value)
	if value == "" {
		return in
	}
	for _, c := range in {
		if strings.EqualFold(strings.TrimSpace(c.Type), typ) && strings.EqualFold(strings.TrimSpace(c.Value), value) {
			return in
		}
	}
	return append(in, Contact{Type: typ, Value: value})
}
