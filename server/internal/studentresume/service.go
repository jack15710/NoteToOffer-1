package studentresume

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/resume"
)

// LLM 只依赖文本调用接口，便于测试注入；生产为 *llm.Manager。
type LLM interface {
	CompleteText(ctx context.Context, accountID, slot, system, user string, maxTokens int, temperature float64) (llm.Resp, error)
}

type Service struct {
	DB    *sql.DB
	LLM   LLM
	Async bool
	Now   func() time.Time
}

func New(db *sql.DB, llmM LLM) *Service {
	return &Service{DB: db, LLM: llmM, Async: true, Now: time.Now}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func nowISO() string { return time.Now().UTC().Format(time.RFC3339) }

func newID(prefix string) string {
	var b [10]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

func hashText(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func jsonText(v any) string { b, _ := json.Marshal(v); return string(b) }

// CodedError HTTP 层映射。
type CodedError struct {
	Code string
	Msg  string
}

func (e *CodedError) Error() string { return e.Code + ": " + e.Msg }

func errf(code, msg string) error { return &CodedError{Code: code, Msg: msg} }

type Snapshot struct {
	ID                 string         `json:"snapshot_id"`
	AccountID          string         `json:"-"`
	Source             string         `json:"source"`
	CleanedText        string         `json:"cleaned_text"`
	PreprocessingNotes []string       `json:"preprocessing_notes"`
	Profile            resume.Profile `json:"profile"`
	Units              []resume.Unit  `json:"units"`
	CreatedAt          string         `json:"created_at"`
}

func (s *Service) CreateSnapshot(accountID, source, fileName, text string) (*Snapshot, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errf("VALIDATION_FAILED", "简历文本不能为空")
	}
	if issue := resume.TextQualityIssue(text); issue != "" {
		return nil, errf("VALIDATION_FAILED", "简历文本无法按顺序读取（"+issue+"）")
	}
	cleaned, notes, prof := resume.Clean(text)
	units := resume.Split(cleaned)
	if len(units) < 2 {
		return nil, errf("VALIDATION_FAILED", "学生简历有效文本行太少")
	}
	if prof.Contacts == nil {
		prof.Contacts = []resume.Contact{}
	}
	if prof.Links == nil {
		prof.Links = []resume.Link{}
	}
	sn := &Snapshot{ID: newID("srs_"), AccountID: accountID, Source: strings.TrimSpace(source), CleanedText: cleaned,
		PreprocessingNotes: notes, Profile: prof, Units: units, CreatedAt: nowISO()}
	if sn.Source == "" {
		sn.Source = "pasted"
	}
	_, err := s.DB.Exec(`INSERT INTO student_resume_snapshots
		(id,account_id,source,cleaned_text,preprocessing_notes,profile_json,units_json,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, sn.ID, accountID, sn.Source, sn.CleanedText, jsonText(notes), jsonText(prof), jsonText(units), sn.CreatedAt)
	if err != nil {
		return nil, err
	}
	_ = fileName
	return sn, nil
}

func (s *Service) GetSnapshot(accountID, id string) (*Snapshot, error) {
	var sn Snapshot
	var notes, prof, units string
	err := s.DB.QueryRow(`SELECT id,account_id,source,cleaned_text,preprocessing_notes,profile_json,units_json,created_at
		FROM student_resume_snapshots WHERE id=? AND account_id=?`, id, accountID).
		Scan(&sn.ID, &sn.AccountID, &sn.Source, &sn.CleanedText, &notes, &prof, &units, &sn.CreatedAt)
	if err != nil {
		return nil, errf("NOT_FOUND", "学生快照不存在")
	}
	_ = json.Unmarshal([]byte(notes), &sn.PreprocessingNotes)
	_ = json.Unmarshal([]byte(prof), &sn.Profile)
	_ = json.Unmarshal([]byte(units), &sn.Units)
	return &sn, nil
}

// QuotaState 学生独立额度（period=month；无 SKU 时走出厂免费兜底）。
type QuotaState struct {
	Limit     int    `json:"limit"`
	Used      int    `json:"used"`
	Remaining int    `json:"remaining"`
	Period    string `json:"period"`
}

func (s *Service) QuotaState(accountID, feature string) QuotaState {
	used, limit, _ := s.Quota(accountID, feature)
	if used > limit {
		used = limit
	}
	rem := limit - used
	if rem < 0 {
		rem = 0
	}
	return QuotaState{Limit: limit, Used: used, Remaining: rem, Period: "month"}
}

func (s *Service) AllQuotas(accountID string) map[string]QuotaState {
	out := map[string]QuotaState{}
	for _, f := range []string{"student_review", "student_generate", "student_roundtable", "student_align"} {
		out[f] = s.QuotaState(accountID, f)
	}
	return out
}

func (s *Service) Quota(accountID, feature string) (used, limit int, err error) {
	limit = s.limitFor(accountID, feature)
	window := s.now().Format("2006-01")
	_ = s.DB.QueryRow(`SELECT used FROM student_usage WHERE account_id=? AND feature=? AND window_key=?`,
		accountID, feature, window).Scan(&used)
	return used, limit, nil
}

func (s *Service) consume(accountID, feature, ref string) error {
	limit := s.limitFor(accountID, feature)
	window := s.now().Format("2006-01")
	var used int
	_ = s.DB.QueryRow(`SELECT used FROM student_usage WHERE account_id=? AND feature=? AND window_key=?`,
		accountID, feature, window).Scan(&used)
	if limit <= 0 || used >= limit {
		return errf("QUOTA_EXCEEDED", "学生额度已用完（"+feature+"）")
	}
	_, err := s.DB.Exec(`INSERT INTO student_usage(account_id,feature,window_key,used,updated_at)
		VALUES(?,?,?,1,?) ON CONFLICT(account_id,feature,window_key) DO UPDATE SET used=student_usage.used+1,updated_at=excluded.updated_at`,
		accountID, feature, window, nowISO())
	_ = ref
	return err
}

func (s *Service) refund(accountID, feature string) {
	window := s.now().Format("2006-01")
	_, _ = s.DB.Exec(`UPDATE student_usage SET used=CASE WHEN used>0 THEN used-1 ELSE 0 END, updated_at=?
		WHERE account_id=? AND feature=? AND window_key=?`, nowISO(), accountID, feature, window)
}

func (s *Service) limitFor(accountID, feature string) int {
	// 学生线独立 grants：读取该账号 active SKU 的 student_* 最大额度；不读普通 review/generate。
	grants := map[string]int{}
	if s.DB != nil {
		rows, err := s.DB.Query(`SELECT sku FROM entitlements WHERE account_id=? AND active=1
			AND (expires_at IS NULL OR expires_at='' OR expires_at>?)`, accountID, s.now().Format(time.RFC3339))
		if err == nil {
			skus := []string{}
			for rows.Next() {
				var sku string
				if rows.Scan(&sku) == nil {
					skus = append(skus, sku)
				}
			}
			rows.Close()
			for _, sku := range skus {
				var raw string
				if s.DB.QueryRow(`SELECT value_json FROM config_items WHERE key='catalog.skus'`).Scan(&raw) != nil {
					continue
				}
				var items []struct {
					ID     string         `json:"id"`
					Active bool           `json:"active"`
					Grants map[string]int `json:"grants"`
				}
				if json.Unmarshal([]byte(raw), &items) == nil {
					for _, it := range items {
						if !it.Active || !strings.EqualFold(it.ID, sku) {
							continue
						}
						if v := it.Grants[feature]; v > grants[feature] {
							grants[feature] = v
						}
					}
				}
			}
		}
	}
	if v := grants[feature]; v > 0 {
		return v
	}
	// 无学生 SKU 时出厂免费额度（独立于普通线；后台可用 SKU grants 覆盖）。
	defaults := map[string]int{"student_review": 1, "student_generate": 1, "student_roundtable": 1, "student_align": 1}
	return defaults[feature]
}

func (s *Service) ensureReady() error {
	if s == nil || s.DB == nil {
		return errf("INTERNAL", "studentresume DB 不可用")
	}
	if s.LLM == nil {
		return errf("INTERNAL", "studentresume LLM 不可用")
	}
	return nil
}
