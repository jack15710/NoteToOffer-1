// plans.go — v3.14.0 FR-A A2：备考卡（interview_plans 新表 + CRUD）。
//
// 实体：岗位名 + JD 原文 + 面试时间（可空）；状态 active|archived。
// 纪律：只聚合既有数据，不新增生成链路（JD 解码仍属深挖侧；备考卡本身不触发解码）——
// 备考详情页聚合 = JD 原文 + 押题清单（dig.first_batch_questions）+ 防守卡摘要（1+1 产物）。
package interview

import (
	"database/sql"
	"strings"
	"time"
)

// InterviewPlan 备考卡行
type InterviewPlan struct {
	ID          string `json:"id"`
	AccountID   string `json:"-"`
	Company     string `json:"company"`
	JDText      string `json:"jd_text"`
	InterviewAt string `json:"interview_at"` // 可空（RFC3339；空串=未设）
	Status      string `json:"status"`       // active | archived
	CreatedAt   string `json:"created_at"`
}

// ListPlans GET /api/interview/plans —— active 在前（created_at 倒序），archived 随后
func (s *Service) ListPlans(accountID string) ([]InterviewPlan, error) {
	rows, qerr := s.DB.Query(`SELECT id, company, jd_text, COALESCE(interview_at,''), status, created_at
			FROM interview_plans WHERE account_id=? ORDER BY CASE status WHEN 'active' THEN 0 ELSE 1 END, created_at DESC`, accountID)
	if qerr != nil {
		return nil, err("INTERNAL", qerr.Error())
	}
	defer rows.Close()
	out := make([]InterviewPlan, 0, 8)
	for rows.Next() {
		var p InterviewPlan
		if rows.Scan(&p.ID, &p.Company, &p.JDText, &p.InterviewAt, &p.Status, &p.CreatedAt) != nil {
			continue
		}
		p.AccountID = accountID
		out = append(out, p)
	}
	return out, nil
}

// plansView 统一响应形状（{plans:[...]}）
func plansView(plans []InterviewPlan) map[string]any {
	if plans == nil {
		plans = []InterviewPlan{}
	}
	return map[string]any{"plans": plans}
}

// CreatePlan POST /api/interview/plans {company, jd_text, interview_at?}
func (s *Service) CreatePlan(accountID, company, jdText, interviewAt string) (map[string]any, error) {
	company = strings.TrimSpace(company)
	jdText = strings.TrimSpace(jdText)
	if company == "" || len([]rune(jdText)) < 10 {
		return nil, err("BAD_REQUEST", "岗位名必填；JD 原文至少 10 字")
	}
	if len([]rune(company)) > 60 {
		company = string([]rune(company)[:60])
	}
	if len([]rune(jdText)) > 8000 {
		jdText = string([]rune(jdText)[:8000]) // 入参防滥用截断（与深挖入参闸同源纪律）
	}
	interviewAt = strings.TrimSpace(interviewAt)
	if interviewAt != "" {
		if _, perr := time.Parse(time.RFC3339, interviewAt); perr != nil {
			return nil, err("BAD_REQUEST", "interview_at 须为 RFC3339（可空）")
		}
	}
	id, _ := newID("plan")
	now := time.Now().UTC().Format(time.RFC3339)
	if _, ierr := s.DB.Exec(`INSERT INTO interview_plans(id,account_id,company,jd_text,interview_at,status,created_at)
			VALUES(?,?,?,?,?,'active',?)`,
		id, accountID, company, jdText, interviewAt, now); ierr != nil {
		return nil, err("INTERNAL", ierr.Error())
	}
	plans, lerr := s.ListPlans(accountID)
	if lerr != nil {
		return nil, lerr
	}
	return plansView(plans), nil
}

// UpdatePlan PUT /api/interview/plans/{id} {status?: archived|active, company?, jd_text?, interview_at?}
// —— 部分更新：仅更新出现的字段（「面完了」归档走 status=archived）
func (s *Service) UpdatePlan(accountID, planID string, fields map[string]string) (map[string]any, error) {
	var owner string
	qerr := s.DB.QueryRow(`SELECT account_id FROM interview_plans WHERE id=?`, planID).Scan(&owner)
	if qerr == sql.ErrNoRows || (qerr == nil && owner != accountID) {
		return nil, err("NOT_FOUND", "备考卡不存在")
	}
	if qerr != nil {
		return nil, err("INTERNAL", qerr.Error())
	}
	sets := []string{}
	args := []any{}
	if v, ok := fields["status"]; ok && (v == "active" || v == "archived") {
		sets = append(sets, "status=?")
		args = append(args, v)
	}
	if v, ok := fields["company"]; ok && strings.TrimSpace(v) != "" {
		sets = append(sets, "company=?")
		args = append(args, strings.TrimSpace(v))
	}
	if v, ok := fields["jd_text"]; ok && len(strings.TrimSpace(v)) >= 10 {
		sets = append(sets, "jd_text=?")
		args = append(args, strings.TrimSpace(v))
	}
	if v, ok := fields["interview_at"]; ok {
		v = strings.TrimSpace(v)
		if v != "" {
			if _, perr := time.Parse(time.RFC3339, v); perr != nil {
				return nil, err("BAD_REQUEST", "interview_at 须为 RFC3339（可空）")
			}
		}
		sets = append(sets, "interview_at=?")
		args = append(args, v)
	}
	if len(sets) > 0 {
		args = append(args, planID)
		if _, uerr := s.DB.Exec(`UPDATE interview_plans SET `+strings.Join(sets, ", ")+` WHERE id=?`, args...); uerr != nil {
			return nil, err("INTERNAL", uerr.Error())
		}
	}
	plans, lerr := s.ListPlans(accountID)
	if lerr != nil {
		return nil, lerr
	}
	return plansView(plans), nil
}

// DeletePlan DELETE /api/interview/plans/{id}
func (s *Service) DeletePlan(accountID, planID string) (map[string]any, error) {
	res, derr := s.DB.Exec(`DELETE FROM interview_plans WHERE id=? AND account_id=?`, planID, accountID)
	if derr != nil {
		return nil, err("INTERNAL", derr.Error())
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, err("NOT_FOUND", "备考卡不存在")
	}
	plans, lerr := s.ListPlans(accountID)
	if lerr != nil {
		return nil, lerr
	}
	return plansView(plans), nil
}
