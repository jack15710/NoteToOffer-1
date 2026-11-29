package growthos

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

/* ---------- DTO ---------- */

// TaskInput 人工待办写入入参。
type TaskInput struct {
	Kind       string         `json:"kind"`
	Title      string         `json:"title"`
	Why        string         `json:"why"`
	CampaignID string         `json:"campaign_id"`
	Platform   string         `json:"platform"`
	DueAt      string         `json:"due_at"`
	Priority   string         `json:"priority"`
	Payload    map[string]any `json:"payload"`
	Checklist  []string       `json:"checklist"`
}

// Task 人工待办。
type Task struct {
	ID         string         `json:"id"`
	Kind       string         `json:"kind"`
	Title      string         `json:"title"`
	Why        string         `json:"why"`
	CampaignID string         `json:"campaign_id"`
	Platform   string         `json:"platform"`
	DueAt      string         `json:"due_at"`
	Priority   string         `json:"priority"`
	Status     string         `json:"status"`
	Assignee   string         `json:"assignee"`
	LiveURL    string         `json:"live_url"`
	SkipReason string         `json:"skip_reason"`
	CreatedAt  string         `json:"created_at"`
	Payload    map[string]any `json:"payload"`
	Checklist  []string       `json:"checklist"`
}

const taskColumns = `id, kind, title, why, campaign_id, platform, due_at, priority, status,
	assignee, live_url, skip_reason, payload_json, checklist_json, created_at`

func scanTask(sc rowScanner) (Task, error) {
	var t Task
	var payload, checklist string
	err := sc.Scan(&t.ID, &t.Kind, &t.Title, &t.Why, &t.CampaignID, &t.Platform, &t.DueAt,
		&t.Priority, &t.Status, &t.Assignee, &t.LiveURL, &t.SkipReason, &payload, &checklist, &t.CreatedAt)
	if err != nil {
		return Task{}, err
	}
	t.Payload = decodeAnyMap(payload)
	t.Checklist = decodeStringSlice(checklist)
	return t, nil
}

/* ---------- 写 ---------- */

// CreateTask 创建人工待办（状态默认 backlog；创建事件写 ops_task_events）。
func (s *Service) CreateTask(in TaskInput) (*Task, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, internalErr("创建任务", err)
	}
	defer func() { _ = tx.Rollback() }()
	t, err := s.createTaskTx(tx, in)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, internalErr("创建任务", err)
	}
	return t, nil
}

func (s *Service) createTaskTx(tx *sql.Tx, in TaskInput) (*Task, error) {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind == "" {
		return nil, Err("BAD_REQUEST", "task kind 必填")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, Err("BAD_REQUEST", "task title 必填")
	}
	due, err := normalizeTimeString(in.DueAt)
	if err != nil {
		return nil, Err("BAD_REQUEST", "due_at 不合法："+err.Error())
	}
	priority := normalizePriority(in.Priority)
	payload := in.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	payloadJSON, jerr := marshalJSON(payload)
	if jerr != nil {
		return nil, internalErr("创建任务", jerr)
	}
	checklist := in.Checklist
	if checklist == nil {
		checklist = []string{}
	}
	checklistJSON, jerr := marshalJSON(checklist)
	if jerr != nil {
		return nil, internalErr("创建任务", jerr)
	}
	now := s.now()
	nowStr := ts(now)
	id := newID("task")
	if _, err := tx.Exec(`INSERT INTO ops_tasks(
		id, kind, title, why, campaign_id, platform, payload_json, checklist_json, due_at,
		priority, status, assignee, live_url, skip_reason, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?, 'backlog', '', '', '', ?, ?)`,
		id, kind, title, strings.TrimSpace(in.Why), strings.TrimSpace(in.CampaignID),
		strings.ToLower(strings.TrimSpace(in.Platform)), payloadJSON, checklistJSON, due,
		priority, nowStr, nowStr); err != nil {
		return nil, internalErr("创建任务", err)
	}
	if err := addTaskEventTx(tx, id, "system", "create", "created via growthos", now); err != nil {
		return nil, err
	}
	return &Task{
		ID: id, Kind: kind, Title: title, Why: strings.TrimSpace(in.Why),
		CampaignID: strings.TrimSpace(in.CampaignID), Platform: strings.ToLower(strings.TrimSpace(in.Platform)),
		DueAt: due, Priority: priority, Status: "backlog", CreatedAt: nowStr,
		Payload: payload, Checklist: checklist,
	}, nil
}

func normalizePriority(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "urgent", "p0":
		return "urgent"
	case "high", "p1":
		return "high"
	case "low", "p3":
		return "low"
	case "normal", "medium", "p2", "":
		return "normal"
	default:
		return "normal"
	}
}

func addTaskEventTx(tx *sql.Tx, taskID, actor, action, note string, at time.Time) error {
	if _, err := tx.Exec(`INSERT INTO ops_task_events(id, task_id, actor, action, note, created_at)
		VALUES(?,?,?,?,?,?)`, newID("evt"), taskID, strings.TrimSpace(actor), action, note, ts(at)); err != nil {
		return internalErr("写任务审计", err)
	}
	return nil
}

/* ---------- 读 ---------- */

// ListTasks 任务列表。status 为空/all 返回全部；status=open 返回未完成（非 done/skipped/expired）。
func (s *Service) ListTasks(status string) ([]Task, error) {
	status = strings.ToLower(strings.TrimSpace(status))
	q := `SELECT ` + taskColumns + ` FROM ops_tasks`
	args := []any{}
	switch status {
	case "", "all":
		// 不过滤
	case "open":
		q += ` WHERE status NOT IN ('done','skipped','expired')`
	default:
		q += ` WHERE status=?`
		args = append(args, status)
	}
	q += ` ORDER BY CASE status
			WHEN 'ready' THEN 0 WHEN 'backlog' THEN 1 WHEN 'claimed' THEN 2
			WHEN 'in_progress' THEN 3 WHEN 'snoozed' THEN 4 ELSE 5 END,
		CASE priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 WHEN 'normal' THEN 2 ELSE 3 END,
		due_at ASC, created_at DESC LIMIT 200`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, internalErr("查询任务", err)
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, internalErr("查询任务", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, internalErr("查询任务", err)
	}
	return out, nil
}

// GetTask 任务详情。
func (s *Service) GetTask(id string) (*Task, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, Err("BAD_REQUEST", "task id 必填")
	}
	t, err := scanTask(s.DB.QueryRow(`SELECT `+taskColumns+` FROM ops_tasks WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, Err("NOT_FOUND", "任务不存在")
	}
	if err != nil {
		return nil, internalErr("读取任务", err)
	}
	return &t, nil
}

// TaskEvents 任务审计事件（时间升序）。
func (s *Service) TaskEvents(id string) ([]map[string]string, error) {
	if _, err := s.GetTask(id); err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(`SELECT id, task_id, actor, action, note, created_at
		FROM ops_task_events WHERE task_id=? ORDER BY created_at ASC, rowid ASC LIMIT 200`, id)
	if err != nil {
		return nil, internalErr("查询任务事件", err)
	}
	defer rows.Close()
	out := []map[string]string{}
	for rows.Next() {
		var eid, tid, actor, action, note, created string
		if err := rows.Scan(&eid, &tid, &actor, &action, &note, &created); err != nil {
			return nil, internalErr("查询任务事件", err)
		}
		out = append(out, map[string]string{
			"id": eid, "task_id": tid, "actor": actor,
			"action": action, "note": note, "created_at": created,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, internalErr("查询任务事件", err)
	}
	return out, nil
}

/* ---------- 状态流转 ---------- */

// ClaimTask 认领：backlog/ready → claimed；同一 assignee 重复认领幂等。
func (s *Service) ClaimTask(id, actor string) (*Task, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return nil, Err("BAD_REQUEST", "claim 需要 actor")
	}
	t, err := s.GetTask(id)
	if err != nil {
		return nil, err
	}
	switch t.Status {
	case "backlog", "ready":
		// 继续
	case "claimed", "in_progress":
		if t.Assignee == actor {
			return t, nil
		}
		return nil, Err("BAD_REQUEST", "任务已被 "+orDefault(t.Assignee, "他人")+" 认领")
	default:
		return nil, Err("BAD_REQUEST", "当前状态不可认领："+t.Status)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, internalErr("认领任务", err)
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now()
	if _, err := tx.Exec(`UPDATE ops_tasks SET status='claimed', assignee=?, updated_at=? WHERE id=?`,
		actor, ts(now), t.ID); err != nil {
		return nil, internalErr("认领任务", err)
	}
	if err := addTaskEventTx(tx, t.ID, actor, "claim", "from "+t.Status, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, internalErr("认领任务", err)
	}
	return s.GetTask(t.ID)
}

// CompleteTask 完成任务。
// liveURL 为空时仍可完成，但 status=done / live_url="" 且事件 note="unverified"（显式未验证）。
func (s *Service) CompleteTask(id, actor, liveURL string) (*Task, error) {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = "system"
	}
	liveURL = strings.TrimSpace(liveURL)
	t, err := s.GetTask(id)
	if err != nil {
		return nil, err
	}
	if t.Status == "done" {
		return t, nil
	}
	if t.Status == "skipped" {
		return nil, Err("BAD_REQUEST", "已跳过的任务不可完成")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, internalErr("完成任务", err)
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now()
	nowStr := ts(now)
	note := "unverified"
	if liveURL != "" {
		note = liveURL
	}
	if _, err := tx.Exec(`UPDATE ops_tasks SET status='done', live_url=?,
		assignee=CASE WHEN assignee='' THEN ? ELSE assignee END, updated_at=? WHERE id=?`,
		liveURL, actor, nowStr, t.ID); err != nil {
		return nil, internalErr("完成任务", err)
	}
	if err := addTaskEventTx(tx, t.ID, actor, "complete", note, now); err != nil {
		return nil, err
	}
	// assisted_publish 完成且回填 live URL：同步 scheduled_posts 为 published（审计留痕）。
	if t.Kind == "assisted_publish" && liveURL != "" {
		if postID, _ := t.Payload["post_id"].(string); strings.TrimSpace(postID) != "" {
			var postStatus string
			perr := tx.QueryRow(`SELECT status FROM scheduled_posts WHERE id=?`, postID).Scan(&postStatus)
			if perr == nil && postStatus != "published" {
				if _, err := tx.Exec(`UPDATE scheduled_posts SET status='published', live_url=?, last_error='', updated_at=? WHERE id=?`,
					liveURL, nowStr, postID); err != nil {
					return nil, internalErr("完成任务", err)
				}
				if _, err := tx.Exec(`INSERT INTO post_attempts(id, post_id, attempted_at, result, detail, live_url)
					VALUES(?,?,?,?,?,?)`, newID("pa"), postID, nowStr, "published_assisted",
					"task "+t.ID+" completed by "+actor, liveURL); err != nil {
					return nil, internalErr("完成任务", err)
				}
			} else if perr != nil && !errors.Is(perr, sql.ErrNoRows) {
				return nil, internalErr("完成任务", perr)
			}
		}
	}
	// 邮件 assisted 任务完成且带联系人：记 email_sent（发送完成口径）。
	if t.Kind == "assisted_publish" && strings.EqualFold(t.Platform, "email") && liveURL != "" {
		contactID, _ := t.Payload["contact_id"].(string)
		if strings.TrimSpace(contactID) != "" {
			campaignID := t.CampaignID
			if v, ok := t.Payload["campaign_id"].(string); ok && v != "" {
				campaignID = v
			}
			if err := trackAttributionTx(tx, contactID, "contact", "email", campaignID, "", "", "", "", "email_sent", now); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, internalErr("完成任务", err)
	}
	return s.GetTask(t.ID)
}

// SkipTask 跳过任务：reason 必填。
func (s *Service) SkipTask(id, actor, reason string) (*Task, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, Err("BAD_REQUEST", "skip 必须填写原因")
	}
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = "system"
	}
	t, err := s.GetTask(id)
	if err != nil {
		return nil, err
	}
	if t.Status == "skipped" {
		return t, nil
	}
	if t.Status == "done" {
		return nil, Err("BAD_REQUEST", "已完成的任务不可跳过")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, internalErr("跳过任务", err)
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now()
	if _, err := tx.Exec(`UPDATE ops_tasks SET status='skipped', skip_reason=?,
		assignee=CASE WHEN assignee='' THEN ? ELSE assignee END, updated_at=? WHERE id=?`,
		reason, actor, ts(now), t.ID); err != nil {
		return nil, internalErr("跳过任务", err)
	}
	if err := addTaskEventTx(tx, t.ID, actor, "skip", reason, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, internalErr("跳过任务", err)
	}
	return s.GetTask(t.ID)
}

// SnoozeTask 稍后处理：until 必填；due_at 顺延到 until。
func (s *Service) SnoozeTask(id, actor, until string) (*Task, error) {
	until = strings.TrimSpace(until)
	if until == "" {
		return nil, Err("BAD_REQUEST", "snooze 需要 until")
	}
	t, err := parseTimeString(until)
	if err != nil {
		return nil, Err("BAD_REQUEST", "until 不合法："+err.Error())
	}
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = "system"
	}
	task, err := s.GetTask(id)
	if err != nil {
		return nil, err
	}
	if task.Status == "done" || task.Status == "skipped" {
		return nil, Err("BAD_REQUEST", "终态任务不可 snooze")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, internalErr("snooze 任务", err)
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now()
	if _, err := tx.Exec(`UPDATE ops_tasks SET status='snoozed', due_at=?,
		assignee=CASE WHEN assignee='' THEN ? ELSE assignee END, updated_at=? WHERE id=?`,
		ts(t), actor, ts(now), task.ID); err != nil {
		return nil, internalErr("snooze 任务", err)
	}
	note := fmt.Sprintf("until=%s; previous_due=%s", ts(t), orDefault(task.DueAt, "none"))
	if err := addTaskEventTx(tx, task.ID, actor, "snooze", note, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, internalErr("snooze 任务", err)
	}
	return s.GetTask(task.ID)
}
