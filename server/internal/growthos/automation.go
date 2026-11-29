package growthos

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

/* ---------- DTO ---------- */

// Rule 自动化规则。
type Rule struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	TriggerKey  string         `json:"trigger_key"`
	Conditions  map[string]any `json:"conditions"`
	Actions     []string       `json:"actions"`
	FreqCapWeek int            `json:"freq_cap_week"`
	Enabled     bool           `json:"enabled"`
	CreatedAt   string         `json:"created_at"`
}

const ruleColumns = `id, name, trigger_key, conditions_json, actions_json, freq_cap_week, enabled, created_at`

func scanRule(sc rowScanner) (Rule, error) {
	var r Rule
	var cond, actions string
	var enabled int
	err := sc.Scan(&r.ID, &r.Name, &r.TriggerKey, &cond, &actions, &r.FreqCapWeek, &enabled, &r.CreatedAt)
	if err != nil {
		return Rule{}, err
	}
	r.Conditions = decodeAnyMap(cond)
	r.Actions = decodeStringSlice(actions)
	r.Enabled = enabled != 0
	return r, nil
}

/* ---------- 规则 CRUD ---------- */

// ListRules 规则列表。
func (s *Service) ListRules() ([]Rule, error) {
	rows, err := s.DB.Query(`SELECT ` + ruleColumns + ` FROM automation_rules ORDER BY created_at ASC, id ASC LIMIT 200`)
	if err != nil {
		return nil, internalErr("查询规则", err)
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, internalErr("查询规则", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, internalErr("查询规则", err)
	}
	return out, nil
}

// CreateRule 创建自动化规则；freqCap<=0 默认 2（每联系人每周上限）。
func (s *Service) CreateRule(name, trigger string, conditions map[string]any, actions []string, freqCap int, enabled bool) (*Rule, error) {
	name = strings.TrimSpace(name)
	trigger = strings.TrimSpace(trigger)
	if name == "" || trigger == "" {
		return nil, Err("BAD_REQUEST", "规则 name 与 trigger 必填")
	}
	if conditions == nil {
		conditions = map[string]any{}
	}
	if actions == nil {
		actions = []string{}
	}
	if freqCap <= 0 {
		freqCap = 2
	}
	if freqCap > 50 {
		freqCap = 50
	}
	condJSON, err := marshalJSON(conditions)
	if err != nil {
		return nil, internalErr("创建规则", err)
	}
	actionsJSON, err := marshalJSON(actions)
	if err != nil {
		return nil, internalErr("创建规则", err)
	}
	now := ts(s.now())
	id := newID("rule")
	enabledInt := 0
	if enabled {
		enabledInt = 1
	}
	if _, err := s.DB.Exec(`INSERT INTO automation_rules(
		id, name, trigger_key, conditions_json, actions_json, freq_cap_week, enabled, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		id, name, trigger, condJSON, actionsJSON, freqCap, enabledInt, now, now); err != nil {
		return nil, internalErr("创建规则", err)
	}
	return &Rule{
		ID: id, Name: name, TriggerKey: trigger, Conditions: conditions,
		Actions: actions, FreqCapWeek: freqCap, Enabled: enabled, CreatedAt: now,
	}, nil
}

/* ---------- 触发 ---------- */

// Trigger 触发自动化。返回本次执行的 action 数。
//
// 合规（强制）：
//   - suppression=1 / unsubscribed_at<>” → COMPLIANCE_BLOCKED，永不产生营销动作；
//   - 同一 rule+subject 24h 内只触发一次（幂等去重，静默跳过）；
//   - 每联系人每周营销动作 ≤ rule.FreqCapWeek（默认 2），超限 COMPLIANCE_BLOCKED。
func (s *Service) Trigger(ctx context.Context, trigger, subjectID string) (int, error) {
	_ = ctx // 当前 action 均为本地建任务/归因，不调用外部渠道；保留 ctx 供后续扩展
	trigger = strings.TrimSpace(trigger)
	subjectID = strings.TrimSpace(subjectID)
	if trigger == "" || subjectID == "" {
		return 0, Err("BAD_REQUEST", "trigger 与 subject_id 必填")
	}

	rules := []Rule{}
	rows, err := s.DB.Query(`SELECT `+ruleColumns+` FROM automation_rules
		WHERE trigger_key=? AND enabled=1 ORDER BY created_at ASC, id ASC LIMIT 200`, trigger)
	if err != nil {
		return 0, internalErr("触发自动化", err)
	}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			rows.Close()
			return 0, internalErr("触发自动化", err)
		}
		rules = append(rules, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, internalErr("触发自动化", err)
	}
	rows.Close()
	if len(rules) == 0 {
		return 0, nil
	}

	contact, err := s.resolveContact(subjectID)
	if err != nil {
		return 0, err
	}
	if contact.Suppression || contact.UnsubscribedAt != "" {
		return 0, Err("COMPLIANCE_BLOCKED", "联系人已退订/被抑制，禁止营销动作")
	}

	now := s.now()
	weekAgo := ts(now.Add(-7 * 24 * time.Hour))
	dayAgo := ts(now.Add(-24 * time.Hour))

	tx, err := s.DB.Begin()
	if err != nil {
		return 0, internalErr("触发自动化", err)
	}
	defer func() { _ = tx.Rollback() }()

	executed, blocked := 0, 0
	blockedReason := ""
	for _, r := range rules {
		if !conditionsMatch(r.Conditions, contact, now) {
			continue
		}
		var dup int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM growth_attribution
			WHERE subject_id=? AND subject_kind='contact' AND channel='automation'
			AND campaign=? AND event='automation_triggered' AND created_at>=?`,
			contact.ID, r.ID, dayAgo).Scan(&dup); err != nil {
			return 0, internalErr("触发自动化", err)
		}
		if dup > 0 {
			continue // 24h 去重
		}
		capWeek := r.FreqCapWeek
		if capWeek <= 0 {
			capWeek = 2
		}
		var used int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM growth_attribution
			WHERE subject_id=? AND subject_kind='contact' AND event='marketing_action' AND created_at>=?`,
			contact.ID, weekAgo).Scan(&used); err != nil {
			return 0, internalErr("触发自动化", err)
		}
		if used >= capWeek {
			blocked++
			blockedReason = "每联系人每周营销动作已达上限（" + strconv.Itoa(capWeek) + "）"
			continue
		}

		did, marketing, aerr := s.executeActionsTx(tx, r, contact, now)
		if aerr != nil {
			return 0, aerr
		}
		if err := trackAttributionTx(tx, contact.ID, "contact", "automation", r.ID,
			"", "", "", "", "automation_triggered", now); err != nil {
			return 0, err
		}
		if marketing {
			campaignID := conditionString(r.Conditions, "campaign_id", "campaign")
			if campaignID == "" {
				campaignID = contact.CampaignID
			}
			if err := trackAttributionTx(tx, contact.ID, "contact", "automation", campaignID,
				conditionString(r.Conditions, "platform"), "", "", "", "marketing_action", now); err != nil {
				return 0, err
			}
		}
		executed += did
	}

	if err := tx.Commit(); err != nil {
		return 0, internalErr("触发自动化", err)
	}
	if executed == 0 && blocked > 0 {
		return 0, Err("COMPLIANCE_BLOCKED", blockedReason)
	}
	return executed, nil
}

// resolveContact 支持 contact id 或 email。
func (s *Service) resolveContact(subject string) (Contact, error) {
	email := ""
	if strings.Contains(subject, "@") {
		email = normalizeEmail(subject)
	}
	var c Contact
	var suppression int
	err := s.DB.QueryRow(`SELECT id, email, name, campus, major, grad_year, org, role, consent_version,
			source, campaign_id, utm_source, utm_medium, utm_campaign, segment, suppression, unsubscribed_at, created_at
		FROM contacts WHERE id=? OR email=?
		ORDER BY CASE WHEN id=? THEN 0 ELSE 1 END LIMIT 1`, subject, email, subject).
		Scan(&c.ID, &c.Email, &c.Name, &c.Campus, &c.Major, &c.GradYear, &c.Org, &c.Role,
			&c.ConsentVersion, &c.Source, &c.CampaignID, &c.UTMSource, &c.UTMMedium,
			&c.UTMCampaign, &c.UTMSegmentTag, &suppression, &c.UnsubscribedAt, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Contact{}, Err("NOT_FOUND", "联系人不存在")
	}
	if err != nil {
		return Contact{}, internalErr("读取联系人", err)
	}
	c.Suppression = suppression != 0
	return c, nil
}

/* ---------- 条件与动作 ---------- */

// conditionsMatch 目前支持 segment/source/contact_campaign_id 过滤与 min_hours（onboarding stalled）。
func conditionsMatch(cond map[string]any, c Contact, now time.Time) bool {
	if seg := conditionString(cond, "segment"); seg != "" && c.UTMSegmentTag != seg {
		return false
	}
	if src := conditionString(cond, "source"); src != "" && c.Source != src {
		return false
	}
	if camp := conditionString(cond, "contact_campaign_id"); camp != "" && c.CampaignID != camp {
		return false
	}
	if hrs, ok := conditionFloat(cond, "min_hours", "stalled_hours"); ok && hrs > 0 {
		if created, err := parseTimeString(c.CreatedAt); err == nil {
			if now.Sub(created) < time.Duration(hrs*float64(time.Hour)) {
				return false
			}
		}
	}
	return true
}

func conditionString(cond map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := cond[k]; ok {
			switch t := v.(type) {
			case string:
				if strings.TrimSpace(t) != "" {
					return strings.TrimSpace(t)
				}
			case float64:
				return strconv.FormatFloat(t, 'f', -1, 64)
			}
		}
	}
	return ""
}

func conditionFloat(cond map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		if v, ok := cond[k]; ok {
			switch t := v.(type) {
			case float64:
				return t, true
			case int:
				return float64(t), true
			case string:
				if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
					return f, true
				}
			}
		}
	}
	return 0, false
}

// executeActionsTx 执行规则动作。返回 (执行动作数, 是否消耗营销配额, error)。
// 支持：email/welcome_email、task[:kind]、tag:<segment>、track/attribution、notify。
func (s *Service) executeActionsTx(tx *sql.Tx, r Rule, c Contact, now time.Time) (int, bool, error) {
	cond := r.Conditions
	campaignID := conditionString(cond, "campaign_id", "campaign")
	if campaignID == "" {
		campaignID = c.CampaignID
	}
	platform := conditionString(cond, "platform")
	if platform == "" {
		platform = "email"
	}
	executed := 0
	marketing := false
	for _, raw := range r.Actions {
		action := strings.ToLower(strings.TrimSpace(raw))
		if action == "" {
			continue
		}
		switch {
		case action == "email" || action == "welcome_email" || action == "send_email" ||
			action == "send_welcome_email" || action == "marketing_email":
			if err := s.createWelcomeEmailTaskTx(tx, r, c, campaignID, now); err != nil {
				return 0, false, err
			}
			executed++
			marketing = true
		case action == "track" || action == "attribution":
			executed++
		case action == "tag" || strings.HasPrefix(action, "tag:"):
			seg := strings.TrimSpace(strings.TrimPrefix(action, "tag:"))
			if seg == "" {
				seg = conditionString(cond, "segment")
			}
			if seg != "" {
				if _, err := tx.Exec(`UPDATE contacts SET segment=?, updated_at=? WHERE id=?`, seg, ts(now), c.ID); err != nil {
					return 0, false, internalErr("执行规则动作", err)
				}
				executed++
			}
		default:
			kind := ""
			if strings.HasPrefix(action, "task:") {
				kind = strings.TrimSpace(strings.TrimPrefix(action, "task:"))
			}
			if action != "task" && action != "create_task" && action != "notify" && kind == "" {
				continue // 未知动作：忽略，避免脏配置中断所有规则
			}
			if kind == "" {
				kind = conditionString(cond, "task_kind")
			}
			if kind == "" {
				if action == "notify" {
					kind = "ops_channel"
				} else {
					kind = "relationship_followup"
				}
			}
			if err := s.createAutomationTaskTx(tx, r, c, kind, platform, campaignID, now); err != nil {
				return 0, false, err
			}
			executed++
			if kind == "assisted_publish" {
				marketing = true
			}
		}
	}
	return executed, marketing, nil
}

func contactLabel(c Contact) string {
	if strings.TrimSpace(c.Name) != "" {
		return c.Name + " <" + c.Email + ">"
	}
	return c.Email
}

// createWelcomeEmailTaskTx 新联系人欢迎邮件 → assisted_publish 人工发送任务（不做自动群发）。
func (s *Service) createWelcomeEmailTaskTx(tx *sql.Tx, r Rule, c Contact, campaignID string, now time.Time) error {
	name := orDefault(c.Name, "同学")
	subject := "欢迎加入 NotetoOffer，" + name
	body := "Hi " + name + "：\n\n欢迎加入 NotetoOffer。先把这份〔主题〕清单收好：\n" +
		"1. 查清〔行业/岗位〕的投递窗口；\n" +
		"2. 用 brag 写法改一条简历经历（数据用〔真实数据〕）；\n" +
		"3. 留 30 分钟复盘上一轮投递。\n\n" +
		"退订：{{unsubscribe_url}}\n\n" +
		"（本邮件不含任何就业或薪资承诺，数据以你自己的〔真实情况〕为准。）"
	checklist := []string{
		"核对联系人是否 opt-in（consent_version/scope）",
		"确认邮件包含退订入口",
		"发送后回填记录 / live URL",
	}
	_, err := s.createTaskTx(tx, TaskInput{
		Kind:       "assisted_publish",
		Title:      "发送欢迎邮件给 " + contactLabel(c),
		Why:        "自动化规则「" + r.Name + "」触发（" + r.TriggerKey + "）：人工确认后发送欢迎邮件",
		CampaignID: campaignID,
		Platform:   "email",
		DueAt:      ts(now.Add(24 * time.Hour)),
		Priority:   "normal",
		Payload: map[string]any{
			"rule_id":     r.ID,
			"trigger":     r.TriggerKey,
			"contact_id":  c.ID,
			"email":       c.Email,
			"campaign_id": campaignID,
			"subject":     subject,
			"body":        body,
			"utm": map[string]string{
				"utm_source":   "email",
				"utm_medium":   "email",
				"utm_campaign": orDefault(campaignID, "organic"),
				"utm_content":  "welcome",
			},
		},
		Checklist: checklist,
	})
	return err
}

// createAutomationTaskTx 通用跟进任务（人工执行，不自动触碰渠道）。
func (s *Service) createAutomationTaskTx(tx *sql.Tx, r Rule, c Contact, kind, platform, campaignID string, now time.Time) error {
	title := conditionString(r.Conditions, "title")
	if title == "" {
		title = "跟进 " + contactLabel(c) + "（" + r.TriggerKey + "）"
	}
	dueHours := 24.0
	if f, ok := conditionFloat(r.Conditions, "due_hours"); ok && f > 0 {
		dueHours = f
	}
	priority := normalizePriority(conditionString(r.Conditions, "priority"))
	_, err := s.createTaskTx(tx, TaskInput{
		Kind:       kind,
		Title:      title,
		Why:        "自动化规则「" + r.Name + "」触发（" + r.TriggerKey + "）",
		CampaignID: campaignID,
		Platform:   platform,
		DueAt:      ts(now.Add(time.Duration(dueHours * float64(time.Hour)))),
		Priority:   priority,
		Payload: map[string]any{
			"rule_id":     r.ID,
			"trigger":     r.TriggerKey,
			"contact_id":  c.ID,
			"email":       c.Email,
			"campaign_id": campaignID,
		},
		Checklist: []string{"查看联系人上下文", "执行人工动作", "回填结果 / live URL"},
	})
	return err
}
