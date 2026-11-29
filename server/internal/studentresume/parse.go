// parse.go — r43b：学生简历解析快照（复用 resume.ParseOnly 的模型/扁平化逻辑，表不同）。
package studentresume

import (
	"encoding/json"
	"strings"

	"pivotpath/server/internal/resume"
)

// ParsedSnapshot 学生解析接口返回体（与普通线同形，契约 §5）。
type ParsedSnapshot struct {
	SnapshotID    string                `json:"snapshot_id"`
	Parse         map[string]any        `json:"parse"`
	Units         []resume.Unit         `json:"units"`
	Display       map[string]any        `json:"display"`
	Warnings      []resume.ParseWarning `json:"warnings"`
	Fallback      bool                  `json:"fallback"`
	ParseVersion  string                `json:"parse_version"`
	PromptVersion string                `json:"prompt_version"`
	Reused        bool                  `json:"reused"`
}

// SaveParsedSnapshot 解析结果落 student_resume_snapshots（同账号同 text_hash 复用；
// 不写 student_resume_history——版本只在评审完成/生成完成时写）。
func (s *Service) SaveParsedSnapshot(accountID, source, text string, out *resume.ParseOutcome) (*ParsedSnapshot, error) {
	if s == nil || s.DB == nil {
		return nil, errf("INTERNAL", "studentresume DB 不可用")
	}
	norm := resume.NormalizedParseText(text)
	if strings.TrimSpace(norm) == "" {
		return nil, errf("VALIDATION_FAILED", "简历文本为空")
	}
	hash := resume.ParseTextHash(norm)
	var id, parseJSON, unitsJSON string
	err := s.DB.QueryRow(`SELECT id, COALESCE(parse_json,'{}'), COALESCE(units_json,'[]')
		FROM student_resume_snapshots WHERE account_id=? AND text_hash=? ORDER BY created_at DESC, rowid DESC LIMIT 1`,
		accountID, hash).Scan(&id, &parseJSON, &unitsJSON)
	if err == nil && id != "" {
		outSnap := &ParsedSnapshot{SnapshotID: id, Reused: true, ParseVersion: resume.ParseVersion}
		_ = json.Unmarshal([]byte(parseJSON), &outSnap.Parse)
		_ = json.Unmarshal([]byte(unitsJSON), &outSnap.Units)
		if outSnap.Parse == nil {
			outSnap.Parse = map[string]any{"schema_version": resume.ParseVersion, "sections": []any{}}
		}
		outSnap.Warnings = warningsOf(outSnap.Parse)
		outSnap.Fallback, _ = outSnap.Parse["fallback"].(bool)
		outSnap.Display = displayOf(outSnap.Units)
		return outSnap, nil
	}

	id = newID("srs_")
	src := strings.TrimSpace(source)
	if src == "" {
		src = "pasted"
	}
	notes := []string{}
	for _, w := range out.Warnings {
		if w.Message != "" {
			notes = append(notes, w.Code+":"+w.Message)
		}
	}
	if _, err := s.DB.Exec(`INSERT INTO student_resume_snapshots
		(id,account_id,source,cleaned_text,preprocessing_notes,profile_json,units_json,parse_json,text_hash,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		id, accountID, src, norm, jsonText(notes), jsonText(out.Profile), jsonText(out.Units),
		jsonText(out.Parse), hash, nowISO()); err != nil {
		return nil, err
	}
	return &ParsedSnapshot{
		SnapshotID: id, Parse: out.Parse, Units: out.Units, Display: out.Display,
		Warnings: out.Warnings, Fallback: out.Fallback, ParseVersion: out.ParseVersion,
		PromptVersion: out.PromptVersion,
	}, nil
}

func warningsOf(parse map[string]any) []resume.ParseWarning {
	out := []resume.ParseWarning{}
	arr, _ := parse["warnings"].([]any)
	for _, it := range arr {
		m, _ := it.(map[string]any)
		if m == nil {
			continue
		}
		code, _ := m["code"].(string)
		section, _ := m["section"].(string)
		msg, _ := m["message"].(string)
		excerpt, _ := m["excerpt"].(string)
		out = append(out, resume.ParseWarning{Code: code, Section: section, Message: msg, Excerpt: excerpt})
	}
	return out
}

func displayOf(units []resume.Unit) map[string]any {
	rows := make([]map[string]any, 0, len(units))
	for i, u := range units {
		rows = append(rows, map[string]any{"no": i + 1, "unit_id": u.ID, "text": u.Text})
	}
	return map[string]any{"numbered_lines": rows}
}
