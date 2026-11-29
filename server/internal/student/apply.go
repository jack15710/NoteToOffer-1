// apply.go — 学生投递板（apply checklist）：选岗 → 定制简历 → 投递 → 跟进。
//
// 纪律：
//   - 一行一个岗位；状态机 saved→applied→interviewing→offer|rejected|withdrawn；
//   - 只记学生自己的投递，不做自动投递/自动登录平台（红线）；
//   - 跟进日期只做提醒文案，不触发营销消息。
package student

import (
	"strings"
	"time"
)

// Application 一条投递记录。
type Application struct {
	ID              string `json:"id"`
	Company         string `json:"company"`
	Role            string `json:"role"`
	Direction       string `json:"direction"`
	Source          string `json:"source"`
	URL             string `json:"url"`
	Status          string `json:"status"`
	AppliedAt       string `json:"applied_at"`
	NextAction      string `json:"next_action"`
	NextActionAt    string `json:"next_action_at"`
	Notes           string `json:"notes"`
	ResumeVersionID string `json:"resume_version_id"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

// ApplicationInput 新建请求。
type ApplicationInput struct {
	Company         string `json:"company"`
	Role            string `json:"role"`
	Direction       string `json:"direction"`
	Source          string `json:"source"`
	URL             string `json:"url"`
	Status          string `json:"status"`
	AppliedAt       string `json:"applied_at"`
	NextAction      string `json:"next_action"`
	NextActionAt    string `json:"next_action_at"`
	Notes           string `json:"notes"`
	ResumeVersionID string `json:"resume_version_id"`
}

// ApplicationPatch 局部更新（指针=未传不改）。
type ApplicationPatch struct {
	Company         *string `json:"company"`
	Role            *string `json:"role"`
	Direction       *string `json:"direction"`
	Source          *string `json:"source"`
	URL             *string `json:"url"`
	Status          *string `json:"status"`
	NextAction      *string `json:"next_action"`
	NextActionAt    *string `json:"next_action_at"`
	Notes           *string `json:"notes"`
	ResumeVersionID *string `json:"resume_version_id"`
}

// ChecklistItem 投递季 checklist 一项。
type ChecklistItem struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
	Hint  string `json:"hint"`
}

// ApplyChecklist 投递季进度。
type ApplyChecklist struct {
	Total        int             `json:"total"`
	Applied      int             `json:"applied"`
	Interviewing int             `json:"interviewing"`
	Offers       int             `json:"offers"`
	Items        []ChecklistItem `json:"items"`
	NextHint     string          `json:"next_hint"`
	Note         string          `json:"note"`
}

var applicationStatuses = map[string]bool{
	"saved": true, "applied": true, "interviewing": true,
	"offer": true, "rejected": true, "withdrawn": true,
}

// ListApplications 投递列表（最近更新在前）。
func (s *Service) ListApplications(accountID string) ([]Application, error) {
	rows, err := s.DB.Query(`SELECT id,company,role,direction,source,url,status,applied_at,next_action,next_action_at,
		notes,resume_version_id,created_at,updated_at FROM student_applications
		WHERE account_id=? ORDER BY updated_at DESC LIMIT 200`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Application{}
	for rows.Next() {
		var a Application
		if err := rows.Scan(&a.ID, &a.Company, &a.Role, &a.Direction, &a.Source, &a.URL, &a.Status,
			&a.AppliedAt, &a.NextAction, &a.NextActionAt, &a.Notes, &a.ResumeVersionID,
			&a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CreateApplication 新建（company 必填；状态默认 saved）。
func (s *Service) CreateApplication(accountID string, in ApplicationInput) (*Application, error) {
	in.Company = strings.TrimSpace(in.Company)
	in.Role = strings.TrimSpace(in.Role)
	if in.Company == "" {
		return nil, Err(CodeBadRequest, "company 不能为空")
	}
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if status == "" {
		status = "saved"
	}
	if !applicationStatuses[status] {
		return nil, Err(CodeBadRequest, "status 只能是 saved|applied|interviewing|offer|rejected|withdrawn")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	appliedAt := strings.TrimSpace(in.AppliedAt)
	if appliedAt == "" && status != "saved" {
		appliedAt = now
	}
	id := NewID("app_")
	if _, err := s.DB.Exec(`INSERT INTO student_applications
		(id,account_id,company,role,direction,source,url,status,applied_at,next_action,next_action_at,notes,
		 resume_version_id,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, accountID, in.Company, in.Role, in.Direction, in.Source, in.URL, status, appliedAt,
		in.NextAction, in.NextActionAt, in.Notes, in.ResumeVersionID, now, now); err != nil {
		return nil, err
	}
	s.Track(accountID, s.schoolOf(accountID), "student_application_created", map[string]any{
		"company": in.Company, "status": status, "has_url": in.URL != "",
	})
	return s.GetApplication(accountID, id)
}

// GetApplication 单条（account 作用域，防越权）。
func (s *Service) GetApplication(accountID, id string) (*Application, error) {
	var a Application
	err := s.DB.QueryRow(`SELECT id,company,role,direction,source,url,status,applied_at,next_action,next_action_at,
		notes,resume_version_id,created_at,updated_at FROM student_applications
		WHERE account_id=? AND id=?`, accountID, id).
		Scan(&a.ID, &a.Company, &a.Role, &a.Direction, &a.Source, &a.URL, &a.Status, &a.AppliedAt,
			&a.NextAction, &a.NextActionAt, &a.Notes, &a.ResumeVersionID, &a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return nil, Err(CodeNotFound, "投递记录不存在")
	}
	return &a, nil
}

// UpdateApplication 局部更新（状态变化自动补 applied_at）。
func (s *Service) UpdateApplication(accountID, id string, p ApplicationPatch) (*Application, error) {
	cur, err := s.GetApplication(accountID, id)
	if err != nil {
		return nil, err
	}
	sets := []string{}
	args := []any{}
	add := func(col string, v any) { sets = append(sets, col+"=?"); args = append(args, v) }
	if p.Company != nil {
		if strings.TrimSpace(*p.Company) == "" {
			return nil, Err(CodeBadRequest, "company 不能为空")
		}
		add("company", strings.TrimSpace(*p.Company))
	}
	if p.Role != nil {
		add("role", strings.TrimSpace(*p.Role))
	}
	if p.Direction != nil {
		add("direction", *p.Direction)
	}
	if p.Source != nil {
		add("source", *p.Source)
	}
	if p.URL != nil {
		add("url", *p.URL)
	}
	if p.Notes != nil {
		add("notes", *p.Notes)
	}
	if p.NextAction != nil {
		add("next_action", *p.NextAction)
	}
	if p.NextActionAt != nil {
		add("next_action_at", *p.NextActionAt)
	}
	if p.ResumeVersionID != nil {
		add("resume_version_id", *p.ResumeVersionID)
	}
	statusChanged := false
	if p.Status != nil {
		st := strings.ToLower(strings.TrimSpace(*p.Status))
		if !applicationStatuses[st] {
			return nil, Err(CodeBadRequest, "status 不合法")
		}
		add("status", st)
		statusChanged = st != cur.Status
		if statusChanged && st != "saved" && cur.AppliedAt == "" {
			add("applied_at", time.Now().UTC().Format(time.RFC3339))
		}
	}
	if len(sets) == 0 {
		return cur, nil
	}
	sets = append(sets, "updated_at=?")
	args = append(args, time.Now().UTC().Format(time.RFC3339), accountID, id)
	if _, err := s.DB.Exec(`UPDATE student_applications SET `+strings.Join(sets, ",")+` WHERE account_id=? AND id=?`, args...); err != nil {
		return nil, err
	}
	if statusChanged {
		s.Track(accountID, s.schoolOf(accountID), "student_application_status", map[string]any{
			"from": cur.Status, "to": *p.Status, "company": cur.Company,
		})
	}
	return s.GetApplication(accountID, id)
}

// DeleteApplication 删除（学生会自己整理，允许物理删）。
func (s *Service) DeleteApplication(accountID, id string) error {
	res, err := s.DB.Exec(`DELETE FROM student_applications WHERE account_id=? AND id=?`, accountID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Err(CodeNotFound, "投递记录不存在")
	}
	return nil
}

// Checklist 投递季 checklist（Home 的 apply_checklist 主 CTA 的数据源）。
func (s *Service) Checklist(accountID string) (*ApplyChecklist, error) {
	apps, err := s.ListApplications(accountID)
	if err != nil {
		return nil, err
	}
	out := &ApplyChecklist{Total: len(apps), Items: []ChecklistItem{}}
	custom := 0
	followUps := 0
	for _, a := range apps {
		switch a.Status {
		case "applied":
			out.Applied++
		case "interviewing":
			out.Applied++
			out.Interviewing++
		case "offer":
			out.Applied++
			out.Interviewing++
			out.Offers++
		case "rejected", "withdrawn":
			if a.AppliedAt != "" {
				out.Applied++
			}
		}
		if a.ResumeVersionID != "" {
			custom++
		}
		if a.NextAction != "" || a.NextActionAt != "" {
			followUps++
		}
	}
	items := []ChecklistItem{
		{Key: "pick", Title: "选 3 个岗位", Done: out.Total >= 3,
			Hint: "目标：3 个同方向的岗位（公司/角色写清楚）"},
		{Key: "tailor", Title: "每岗一版定制简历", Done: custom >= 3,
			Hint: "至少 3 个岗位绑定了简历版本（改动 1–2 条 bullet 即可）"},
		{Key: "apply", Title: "完成投递（状态改为 applied）", Done: out.Applied >= 3,
			Hint: "投完就把状态改掉，别靠记忆"},
		{Key: "follow", Title: "设置跟进提醒", Done: followUps >= 3,
			Hint: "投递后 5 天跟进一次；写下具体一句话"},
	}
	out.Items = items
	switch {
	case out.Total == 0:
		out.NextHint = "先从「选 3 个岗位」开始：写上公司 + 角色，其他信息可以后补。"
	case out.Total < 3:
		out.NextHint = "再补 " + itoa(3-out.Total) + " 个岗位就够第一轮了。"
	case out.Applied < 3:
		out.NextHint = "岗位够了，今天先投掉 " + itoa(3-out.Applied) + " 个（每个改 1–2 条 bullet）。"
	case followUps < 3:
		out.NextHint = "投递完成，给未回复的岗位设置跟进日期。"
	default:
		out.NextHint = "这一轮走完了；等回复期间去练一场面试保持手感。"
	}
	out.Note = "投递板只记录你自己的投递；不会自动投递、不会登录招聘平台、不会替你发消息。"
	return out, nil
}

func itoa(i int) string {
	if i <= 0 {
		return "0"
	}
	digits := []byte{}
	for i > 0 {
		digits = append([]byte{byte('0' + i%10)}, digits...)
		i /= 10
	}
	return string(digits)
}
