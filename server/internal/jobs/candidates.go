// candidates.go — r72 自动收录公司候选池 + 公开 board 探测/质量闸。
package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type Candidate struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ATS         string `json:"ats"`
	Token       string `json:"token"`
	Source      string `json:"source"`
	Status      string `json:"status"` // pending | approved | rejected | failed
	ProbeResult string `json:"probe_result"`
	JobCount    int    `json:"job_count"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

var headhunterWords = []string{"recruit", "staffing", "talent", "headhunt", "consult", "agency", "search firm", "outsourc"}

// ListCandidates status 空=全部；待审只应展示灰名单 pending。
func (s *Service) ListCandidates(status string) ([]Candidate, error) {
	q := `SELECT id,name,ats,token,source,status,probe_result,job_count,created_at,updated_at FROM job_company_candidates`
	args := []any{}
	if strings.TrimSpace(status) != "" {
		q += ` WHERE status=?`
		args = append(args, status)
	}
	q += ` ORDER BY created_at DESC LIMIT 200`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Candidate{}
	for rows.Next() {
		var c Candidate
		if rows.Scan(&c.ID, &c.Name, &c.ATS, &c.Token, &c.Source, &c.Status, &c.ProbeResult, &c.JobCount, &c.CreatedAt, &c.UpdatedAt) == nil {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *Service) ReviewCandidate(id, action string) error {
	status := "rejected"
	if action == "approve" {
		status = "approved"
	}
	var name, ats, token string
	_ = s.DB.QueryRow(`SELECT name,ats,token FROM job_company_candidates WHERE id=?`, id).Scan(&name, &ats, &token)
	if _, err := s.DB.Exec(`UPDATE job_company_candidates SET status=?, updated_at=? WHERE id=?`,
		status, s.now().UTC().Format(time.RFC3339), id); err != nil {
		return err
	}
	if status == "approved" && name != "" {
		_, _ = s.UpsertSource("candidate-review", Source{Type: ats, Token: token, Company: name, Enabled: true, Note: "candidate approved"})
	}
	return nil
}

// AddCandidate 去重后入候选池（默认 pending）。
func (s *Service) AddCandidate(name, ats, token, source string) error {
	name, ats, token = strings.TrimSpace(name), strings.ToLower(strings.TrimSpace(ats)), strings.TrimSpace(token)
	if name == "" {
		return ErrBadSource
	}
	if ats == "" {
		ats = SourceGreenhouse
	}
	if token == "" {
		token = strings.ToLower(strings.ReplaceAll(name, " ", "-"))
	}
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM job_company_candidates WHERE lower(name)=lower(?) AND ats=? AND token=?`, name, ats, token).Scan(&n)
	if n > 0 {
		return nil
	}
	now := s.now().UTC().Format(time.RFC3339)
	id := fmt.Sprintf("cand_%d", time.Now().UnixNano())
	_, err := s.DB.Exec(`INSERT INTO job_company_candidates(id,name,ats,token,source,status,probe_result,job_count,created_at,updated_at)
		VALUES(?,?,?,?,?,'pending','',0,?,?)`, id, name, ats, token, source, now, now)
	return err
}

// probeResult 探测结果（JSON 化，便于后台展示失败原因）。
type probeResult struct {
	JobCount   int      `json:"job_count"`
	USRatio    float64  `json:"us_ratio"`
	Headhunter bool     `json:"headhunter"`
	Anomaly    int      `json:"title_anomaly"`
	Reason     string   `json:"reason"`
	Samples    []string `json:"samples,omitempty"`
	ElapsedMS  int64    `json:"elapsed_ms,omitempty"`
}

// ProbeCandidate 用公开 board 探测：≥3 在招 + 非猎头 + 美国占比≥50% + 标题异常过滤 → approved；
// 岗位 <3 / 名字歧义 / 探测失败 → pending/failed。
func (s *Service) ProbeCandidate(ctx context.Context, id string) (*Candidate, error) {
	var c Candidate
	var attempts int
	if err := s.DB.QueryRow(`SELECT id,name,ats,token,source,status,probe_result,job_count,created_at,updated_at,COALESCE(attempts,0)
		FROM job_company_candidates WHERE id=?`, id).Scan(&c.ID, &c.Name, &c.ATS, &c.Token, &c.Source, &c.Status, &c.ProbeResult, &c.JobCount, &c.CreatedAt, &c.UpdatedAt, &attempts); err != nil {
		return nil, err
	}
	attempts++
	set := LoadSettings(s.DB)
	start := time.Now()
	src := Source{Type: c.ATS, Token: c.Token, Company: c.Name, Enabled: true}
	postings, fetched, err := s.fetch(ctx, src)
	res := probeResult{Samples: []string{}}
	if err != nil {
		res.Reason = "probe_failed: " + err.Error()
		if strings.Contains(err.Error(), "HTTP 404") || attempts >= set.ProbeRetries {
			c.Status = "failed" // 404 确定性失败，不重试
		} else {
			c.Status = "pending"
		}
	} else {
		res.JobCount, res.Reason = fetched, ""
		us := 0
		for _, p := range postings {
			if isUSLocation(p.Location) {
				us++
			}
			if badTitle(p.Title) {
				res.Anomaly++
			}
			if len(res.Samples) < 3 {
				res.Samples = append(res.Samples, p.Title)
			}
		}
		if fetched > 0 {
			res.USRatio = float64(us) / float64(fetched)
		}
		low := strings.ToLower(c.Name)
		for _, w := range set.StaffingWords {
			if strings.Contains(low, w) {
				res.Headhunter = true
				break
			}
		}
		switch {
		case res.Headhunter:
			c.Status, res.Reason = "pending", "headhunter_keyword"
		case res.Anomaly*3 > fetched && fetched > 0:
			c.Status, res.Reason = "pending", "title_anomaly"
		case fetched < set.ProbeMinJobs:
			c.Status, res.Reason = "pending", "too_few_jobs"
		case res.USRatio < set.USRatioMin:
			c.Status, res.Reason = "pending", "us_ratio_below_50"
		default:
			c.Status, res.Reason = "approved", "passed"
		}
		c.JobCount = fetched
	}
	res.ElapsedMS = time.Since(start).Milliseconds()
	raw, _ := json.Marshal(res)
	now := s.now().UTC().Format(time.RFC3339)
	_, _ = s.DB.Exec(`UPDATE job_company_candidates SET status=?, probe_result=?, job_count=?, attempts=?, updated_at=? WHERE id=?`,
		c.Status, string(raw), c.JobCount, attempts, now, c.ID)
	if c.Status == "approved" {
		src.Enabled = true
		src.Note = "auto-probed " + now
		_, _ = s.UpsertSource("auto-probe", src)
	}
	c.ProbeResult, c.UpdatedAt = string(raw), now
	return &c, nil
}

func isUSLocation(loc string) bool {
	l := strings.ToLower(strings.TrimSpace(loc))
	if l == "" {
		return false
	}
	if strings.Contains(l, "united states") || strings.Contains(l, "usa") || strings.Contains(l, ", us") || strings.Contains(l, "remote - us") || strings.Contains(l, "remote (us)") || strings.Contains(l, "remote in us") || strings.Contains(l, "u.s.") {
		return true
	}
	// 常见美国州缩写（", CA" / ", NY"）。海外常见国家不在此列。
	for _, st := range []string{"al", "ak", "az", "ar", "ca", "co", "ct", "de", "fl", "ga", "hi", "id", "il", "in", "ia", "ks", "ky", "la", "me", "md", "ma", "mi", "mn", "ms", "mo", "mt", "ne", "nv", "nh", "nj", "nm", "ny", "nc", "nd", "oh", "ok", "or", "pa", "ri", "sc", "sd", "tn", "tx", "ut", "vt", "va", "wa", "wv", "wi", "wy", "dc"} {
		if strings.HasSuffix(l, ", "+st) || strings.Contains(l, ", "+st+" ") || strings.Contains(l, ", "+st+",") {
			return true
		}
	}
	return false
}

func badTitle(t string) bool {
	t = strings.TrimSpace(strings.ToLower(t))
	if len([]rune(t)) < 3 || len([]rune(t)) > 160 {
		return true
	}
	for _, w := range []string{"test job", "lorem ipsum", "apply now", "hiring immediately", "work from home"} {
		if strings.Contains(t, w) {
			return true
		}
	}
	return false
}

// StatsCandidates 后台状态条。
func (s *Service) StatsCandidates() map[string]int {
	var online, todayN, pending, failed int
	if sources, err := LoadSources(s.DB); err == nil {
		for _, src := range sources {
			if src.Enabled {
				online++
			}
		}
	}
	today := time.Now().UTC().Format("2006-01-02")
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM job_postings WHERE substr(fetched_at,1,10)=?`, today).Scan(&todayN)
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM job_company_candidates WHERE status='pending'`).Scan(&pending)
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM job_company_candidates WHERE status='failed'`).Scan(&failed)
	return map[string]int{"online": online, "today": todayN, "pending": pending, "failed": failed}
}

// recordSourceFailure 连续失败计数（写入候选池 probe_result.fail_count）；连续 3 次进 failed 列表。
func (s *Service) recordSourceFailure(src Source, err error) {
	if err == nil {
		return
	}
	var id, raw string
	_ = s.DB.QueryRow(`SELECT id,COALESCE(probe_result,'') FROM job_company_candidates
		WHERE lower(name)=lower(?) AND ats=? AND token=? ORDER BY created_at DESC LIMIT 1`,
		src.Company, src.Type, src.Token).Scan(&id, &raw)
	fail := 1
	var prev map[string]any
	if json.Unmarshal([]byte(raw), &prev) == nil {
		if n, ok := prev["fail_count"].(float64); ok {
			fail = int(n) + 1
		}
	}
	status := "pending"
	if fail >= 3 {
		status = "failed"
	}
	payload, _ := json.Marshal(map[string]any{"fail_count": fail, "reason": "ingest_failed: " + err.Error()})
	now := s.now().UTC().Format(time.RFC3339)
	if id != "" {
		_, _ = s.DB.Exec(`UPDATE job_company_candidates SET status=?, probe_result=?, updated_at=? WHERE id=?`, status, string(payload), now, id)
		return
	}
	_, _ = s.DB.Exec(`INSERT INTO job_company_candidates(id,name,ats,token,source,status,probe_result,job_count,created_at,updated_at)
		VALUES(?,?,?,?,?,'pending',?,0,?,?)`, fmt.Sprintf("cand_fail_%d", time.Now().UnixNano()), src.Company, src.Type, src.Token, "ingest", string(payload), now, now)
}
