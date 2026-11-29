// roster.go — 校方名单导入（CSV）与学生认领。
//
// 真实客户的第一个动作就是「把名单导进来」：学校管理员上传 email,major,grad_year,cohort，
// 系统一人一码（不可枚举、可撤销）；学生输入 code 认领 → 绑定学校/专业/届别，并记为已验证（学校来源）。
// 隐私：后台只展示打码邮箱；学生原文/内容永不出现在学校侧。
package school

import (
	"crypto/rand"
	"encoding/csv"
	"fmt"
	"strings"
	"time"
)

// RosterResult 导入结果。
type RosterResult struct {
	Total      int      `json:"total"`
	Imported   int      `json:"imported"`
	Duplicates int      `json:"duplicates"`
	Skipped    int      `json:"skipped"`
	Errors     []string `json:"errors"`
}

// InviteRow 名单行（邮箱打码）。
type InviteRow struct {
	Email     string `json:"email_masked"`
	Major     string `json:"major"`
	GradYear  int    `json:"grad_year"`
	Cohort    string `json:"cohort"`
	Code      string `json:"code"`
	Status    string `json:"status"`
	ClaimedAt string `json:"claimed_at"`
	CreatedAt string `json:"created_at"`
}

func maskEmail(e string) string {
	i := strings.LastIndex(e, "@")
	if i <= 0 {
		return "***"
	}
	local, domain := e[:i], e[i+1:]
	if len(local) <= 2 {
		return local[:1] + "***@" + domain
	}
	return local[:1] + "***" + local[len(local)-1:] + "@" + domain
}

func newInviteCode() string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	out := make([]byte, 8)
	for i := range out {
		out[i] = alphabet[int(b[i%len(b)])%len(alphabet)]
	}
	return string(out)
}

// ImportRoster 解析 CSV 并入库（幂等：同校同邮箱只保留一行）。
// 列：email,major,grad_year,cohort（表头可省略；多余列忽略）。
func (s *Service) ImportRoster(schoolID, body string) (*RosterResult, error) {
	r := csv.NewReader(strings.NewReader(strings.TrimSpace(body)))
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	records, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("CSV 解析失败：%w", err)
	}
	res := &RosterResult{Errors: []string{}}
	now := time.Now().UTC().Format(time.RFC3339)
	seen := map[string]bool{}
	for i, rec := range records {
		if len(rec) == 0 {
			continue
		}
		email := strings.ToLower(strings.TrimSpace(rec[0]))
		if i == 0 && (email == "email" || strings.Contains(email, "@") == false) {
			continue // 表头
		}
		res.Total++
		if !strings.Contains(email, "@") || strings.ContainsAny(email, " \t") {
			res.Skipped++
			res.Errors = append(res.Errors, fmt.Sprintf("第 %d 行邮箱不合法：%q", i+1, email))
			continue
		}
		if seen[email] {
			res.Duplicates++
			continue
		}
		seen[email] = true
		major := ""
		grad := 0
		cohort := ""
		if len(rec) > 1 {
			major = strings.TrimSpace(rec[1])
		}
		if len(rec) > 2 {
			fmt.Sscanf(strings.TrimSpace(rec[2]), "%d", &grad)
		}
		if len(rec) > 3 {
			cohort = strings.TrimSpace(rec[3])
		}
		code := newInviteCode()
		_, err := s.DB.Exec(`INSERT INTO school_invites
			(id,school_id,email,major,grad_year,cohort,code,status,created_at)
			VALUES(?,?,?,?,?,?,?,'issued',?)
			ON CONFLICT(school_id,email) DO NOTHING`,
			"inv_"+code, schoolID, email, major, grad, cohort, code, now)
		if err != nil {
			return nil, err
		}
		res.Imported++
	}
	return res, nil
}

// ListInvites 名单（打码邮箱 + code + 状态）。
func (s *Service) ListInvites(schoolID string, limit int) ([]InviteRow, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	rows, err := s.DB.Query(`SELECT email,major,grad_year,cohort,code,status,claimed_at,created_at
		FROM school_invites WHERE school_id=? ORDER BY created_at DESC LIMIT ?`, schoolID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []InviteRow{}
	for rows.Next() {
		var r InviteRow
		if err := rows.Scan(&r.Email, &r.Major, &r.GradYear, &r.Cohort, &r.Code, &r.Status, &r.ClaimedAt, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Email = maskEmail(r.Email)
		out = append(out, r)
	}
	return out, nil
}

// ClaimInvite 学生认领：绑定学校/专业/届别，并记为已验证（学校名单来源）。
func (s *Service) ClaimInvite(accountID, code string) (map[string]any, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	var id, schoolID, email, major, cohort string
	var grad int
	var status string
	err := s.DB.QueryRow(`SELECT id,school_id,email,major,grad_year,cohort,status FROM school_invites WHERE code=?`, code).
		Scan(&id, &schoolID, &email, &major, &grad, &cohort, &status)
	if err != nil {
		return nil, fmt.Errorf("邀请码无效")
	}
	if status != "issued" {
		return nil, fmt.Errorf("邀请码已被使用")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE school_invites SET status='claimed', claimed_by=?, claimed_at=? WHERE id=? AND status='issued'`,
		accountID, now, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, fmt.Errorf("邀请码已被使用")
	}
	if _, err := tx.Exec(`UPDATE student_profiles SET school_id=?, major=COALESCE(NULLIF(?,''),major),
		grad_year=CASE WHEN ?>0 THEN ? ELSE grad_year END, cohort_id=COALESCE(NULLIF(?,''),cohort_id),
		verification_level=1, verified_email=?, verified_at=?, updated_at=? WHERE account_id=?`,
		schoolID, major, grad, grad, cohort, email, now, now, accountID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO school_memberships (id,account_id,school_id,cohort_id,role,status,created_at)
		VALUES(?,?,?,?, 'student','active',?) ON CONFLICT(account_id,school_id) DO NOTHING`,
		"mem_"+accountID+"_"+schoolID, accountID, schoolID, cohort, now); err == nil {
		// ignore
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return map[string]any{"school_id": schoolID, "major": major, "grad_year": grad, "cohort": cohort,
		"verified_email_masked": maskEmail(email), "claimed_at": now}, nil
}
