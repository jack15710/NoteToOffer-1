// Package opsplan — 运营计划编排（cron/板块/账号/审批/发布/日志）。
// 边界：不自动登录、不模拟点击；API 失败自动转 Assisted + Human Task。
package opsplan

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type Plan struct {
	ID, Name, Channel, AccountID, Target, Cron, Timezone, Source, Approver, Status string
	StepsJSON                                                                      string
	NextRunAt, LastRunAt, CreatedAt, UpdatedAt                                     string
}

type Run struct {
	ID, PlanID, Status, StartedAt, FinishedAt, LiveURL, Error, WindowKey string
	CostCents                                                            int
}

type Step struct {
	ID, RunID, Node, Status, Detail string
	MS                              int
	CreatedAt                       string
}

type Service struct {
	DB  *sql.DB
	Now func() time.Time
}

func New(db *sql.DB) *Service { return &Service{DB: db} }
func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Template 默认模板。
type Template struct {
	Channel, Name, Cron, Timezone, Target, Source, Approver, Publish, Mix string
}

// Templates 8 个渠道默认模板（ET 时区）。
func Templates() []Template {
	return []Template{
		{"reddit", "Reddit · 价值贴（默认 assisted）", "0 10 * * 2,4", "America/New_York", "r/college", "radar", "human", "assisted", "value 80% / product 20%"},
		{"x", "X · 每日 3 条", "30 8,12,17 * * *", "America/New_York", "students", "radar", "human", "api", "value 70% / product 30%"},
		{"email", "Email · 周报", "0 10 * * 2", "America/New_York", "all", "radar", "human", "api", "value 90%"},
		{"linkedin", "LinkedIn · 观点", "0 9 * * 1,3,5", "America/New_York", "students", "radar", "human", "assisted", "value 80%"},
		{"instagram", "Instagram · 图文", "0 12 * * 2,4", "America/New_York", "students", "radar", "human", "assisted", "visual"},
		{"tiktok", "TikTok · 短视频", "0 19 * * 1-5", "America/New_York", "students", "radar", "human", "assisted", "video"},
		{"facebook", "Facebook · Page/Groups", "0 10 * * 2,4", "America/New_York", "page_groups", "radar", "human", "assisted", "value"},
		{"discord", "Discord · 公告", "0 18 * * 1,3", "America/New_York", "own_server", "radar", "human", "bot", "announcement"},
	}
}

// EnsureSchema 幂等补建计划表（修复旧库未跑迁移 #54 的情况）。
func (s *Service) EnsureSchema() error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS ops_plans (id TEXT PRIMARY KEY,name TEXT NOT NULL,channel TEXT NOT NULL,account_id TEXT NOT NULL DEFAULT '',target TEXT NOT NULL DEFAULT '',cron TEXT NOT NULL,timezone TEXT NOT NULL DEFAULT 'America/New_York',source TEXT NOT NULL DEFAULT 'radar',approver TEXT NOT NULL DEFAULT 'human',status TEXT NOT NULL DEFAULT 'draft',steps_json TEXT NOT NULL DEFAULT '[]',next_run_at TEXT NOT NULL DEFAULT '',last_run_at TEXT NOT NULL DEFAULT '',is_template INTEGER NOT NULL DEFAULT 0,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS ops_plan_runs (id TEXT PRIMARY KEY,plan_id TEXT NOT NULL,status TEXT NOT NULL DEFAULT 'running',started_at TEXT NOT NULL,finished_at TEXT NOT NULL DEFAULT '',live_url TEXT NOT NULL DEFAULT '',error TEXT NOT NULL DEFAULT '',window_key TEXT NOT NULL DEFAULT '',cost_cents INTEGER NOT NULL DEFAULT 0,created_at TEXT NOT NULL)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_plan_window ON ops_plan_runs(plan_id, window_key)`,
		`CREATE TABLE IF NOT EXISTS ops_plan_steps (id TEXT PRIMARY KEY,run_id TEXT NOT NULL,node TEXT NOT NULL,status TEXT NOT NULL,detail TEXT NOT NULL DEFAULT '',ms INTEGER NOT NULL DEFAULT 0,created_at TEXT NOT NULL)`,
	} {
		if _, err := s.DB.Exec(ddl); err != nil {
			return err
		}
	}
	return nil
}

// EnsureDefaultPlans 为 8 个渠道各建一个可直接运行的默认计划（幂等；用户可再新建流水线）。
func (s *Service) EnsureDefaultPlans() (int, error) {
	now := s.now().UTC()
	steps := mustJSON([]map[string]string{
		{"node": "trigger", "detail": "cron"}, {"node": "source", "detail": "内容雷达"},
		{"node": "content", "detail": "已批准内容 / 生成 3 版"}, {"node": "approval", "detail": "人工"},
		{"node": "publish", "detail": "API / Assisted"}, {"node": "verify", "detail": "live URL"},
		{"node": "metrics", "detail": "24h/7d"},
	})
	n := 0
	for _, t := range Templates() {
		id := "plan_def_" + t.Channel
		next := NextRun(t.Cron, t.Timezone, now)
		res, err := s.DB.Exec(`INSERT INTO ops_plans
			(id,name,channel,account_id,target,cron,timezone,source,approver,status,steps_json,next_run_at,is_template,created_at,updated_at)
			VALUES(?,?,?,'',?,?,?,?,?,'active',?,?,0,?,?)
			ON CONFLICT(id) DO NOTHING`,
			id, "默认 · "+t.Name, t.Channel, t.Target, t.Cron, t.Timezone, t.Source, t.Approver, steps, next, ts(now), ts(now))
		if err == nil {
			if rows, _ := res.RowsAffected(); rows > 0 {
				n++
			}
		}
	}
	return n, nil
}

// EnsureTemplates 首次打开时预置 8 个模板（幂等）。
func (s *Service) EnsureTemplates() (int, error) {
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM ops_plans WHERE is_template=1`).Scan(&n)
	if n >= 8 {
		return 0, nil
	}
	now := s.now().UTC()
	added := 0
	for _, t := range Templates() {
		id := "tpl_" + t.Channel
		next := NextRun(t.Cron, t.Timezone, now)
		steps := mustJSON([]map[string]string{
			{"node": "trigger", "detail": t.Cron + " " + t.Timezone},
			{"node": "source", "detail": "内容雷达"},
			{"node": "content", "detail": "选 candidate / 生成 3 版"},
			{"node": "compliance", "detail": "禁用词/承诺/链接"},
			{"node": "approval", "detail": "人工审批"},
			{"node": "publish", "detail": t.Publish},
			{"node": "verify", "detail": "live URL / removal"},
			{"node": "metrics", "detail": "24h/7d"},
		})
		if _, err := s.DB.Exec(`INSERT INTO ops_plans
			(id,name,channel,account_id,target,cron,timezone,source,approver,status,steps_json,next_run_at,is_template,created_at,updated_at)
			VALUES(?,?,?,'',?,?,?,?,?,'draft',?,?,1,?,?) ON CONFLICT(id) DO NOTHING`,
			id, t.Name, t.Channel, t.Target, t.Cron, t.Timezone, t.Source, t.Approver, steps, next, ts(now), ts(now)); err != nil {
			return added, err
		}
		added++
	}
	return added, nil
}

// List 计划列表（模板 + 实例）。
func (s *Service) List() ([]Plan, error) {
	rows, err := s.DB.Query(`SELECT id,name,channel,account_id,target,cron,timezone,source,approver,status,steps_json,
		next_run_at,last_run_at,created_at,updated_at FROM ops_plans ORDER BY is_template DESC, created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Plan{}
	for rows.Next() {
		var p Plan
		if err := rows.Scan(&p.ID, &p.Name, &p.Channel, &p.AccountID, &p.Target, &p.Cron, &p.Timezone,
			&p.Source, &p.Approver, &p.Status, &p.StepsJSON, &p.NextRunAt, &p.LastRunAt, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// CreateFromTemplate 从模板创建计划（可覆盖 cron/target）。
func (s *Service) CreateFromTemplate(templateID, name, cron, target string) (*Plan, error) {
	var t Plan
	if err := s.DB.QueryRow(`SELECT id,name,channel,target,cron,timezone,source,approver FROM ops_plans WHERE id=? AND is_template=1`, templateID).
		Scan(&t.ID, &t.Name, &t.Channel, &t.Target, &t.Cron, &t.Timezone, &t.Source, &t.Approver); err != nil {
		return nil, fmt.Errorf("模板不存在")
	}
	if strings.TrimSpace(name) == "" {
		name = t.Name
	}
	if strings.TrimSpace(cron) == "" {
		cron = t.Cron
	}
	if strings.TrimSpace(target) == "" {
		target = t.Target
	}
	if _, err := ParseCron(cron); err != nil {
		return nil, err
	}
	id := "plan_" + h8(name+ts(s.now()))
	next := NextRun(cron, t.Timezone, s.now())
	if next == "" { // v9.15：2 月 30 日这类「语法合法但一年内无匹配」的 cron 不能静默建成永不运行的坑
		return nil, fmt.Errorf("cron 在一年内没有匹配时间：%s（检查 月/日 组合）", cron)
	}
	steps := mustJSON([]map[string]string{
		{"node": "trigger", "detail": cron + " " + t.Timezone},
		{"node": "source", "detail": "内容雷达"},
		{"node": "content", "detail": "选 candidate / 生成 3 版"},
		{"node": "compliance", "detail": "禁用词/承诺/链接"},
		{"node": "approval", "detail": "人工审批"},
		{"node": "publish", "detail": "API / Assisted"},
		{"node": "verify", "detail": "live URL / removal"},
		{"node": "metrics", "detail": "24h/7d"},
	})
	now := ts(s.now())
	if _, err := s.DB.Exec(`INSERT INTO ops_plans
		(id,name,channel,account_id,target,cron,timezone,source,approver,status,steps_json,next_run_at,is_template,created_at,updated_at)
		VALUES(?,?,?,'',?,?,?,?,?,'active',?,?,0,?,?)`,
		id, name, t.Channel, target, cron, t.Timezone, t.Source, t.Approver, steps, next, now, now); err != nil {
		return nil, err
	}
	return s.Get(id)
}

func (s *Service) Get(id string) (*Plan, error) {
	var p Plan
	err := s.DB.QueryRow(`SELECT id,name,channel,account_id,target,cron,timezone,source,approver,status,steps_json,
		next_run_at,last_run_at,created_at,updated_at FROM ops_plans WHERE id=?`, id).
		Scan(&p.ID, &p.Name, &p.Channel, &p.AccountID, &p.Target, &p.Cron, &p.Timezone, &p.Source,
			&p.Approver, &p.Status, &p.StepsJSON, &p.NextRunAt, &p.LastRunAt, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("计划不存在")
	}
	return &p, nil
}

// Duplicate 复制一个计划（新 id，名称加「· 副本」，状态 draft；cron/板块/步骤照搬）。
func (s *Service) Duplicate(id string) (*Plan, error) {
	p, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	newID := "plan_" + h8(p.Name+"|dup|"+ts(now))
	next := NextRun(p.Cron, p.Timezone, now)
	if next == "" {
		return nil, fmt.Errorf("cron 在一年内没有匹配时间：%s", p.Cron)
	}
	if _, err := s.DB.Exec(`INSERT INTO ops_plans
		(id,name,channel,account_id,target,cron,timezone,source,approver,status,steps_json,next_run_at,is_template,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,'draft',?,?,0,?,?)`,
		newID, p.Name+" · 副本", p.Channel, p.AccountID, p.Target, p.Cron, p.Timezone, p.Source, p.Approver, p.StepsJSON, next, ts(now), ts(now)); err != nil {
		return nil, err
	}
	return s.Get(newID)
}

// Update 更新 cron/target/status，并立即重算下次运行。
func (s *Service) Update(id, cron, target, status string) (*Plan, error) {
	p, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cron) != "" {
		if _, err := ParseCron(cron); err != nil {
			return nil, err
		}
		p.Cron = cron
	}
	if strings.TrimSpace(target) != "" {
		p.Target = target
	}
	if status == "active" || status == "paused" || status == "draft" {
		p.Status = status
	}
	next := NextRun(p.Cron, p.Timezone, s.now())
	if p.Status == "active" && next == "" {
		return nil, fmt.Errorf("cron 在一年内没有匹配时间：%s（检查 月/日 组合）", p.Cron)
	}
	if p.Status != "active" {
		next = ""
	}
	if _, err := s.DB.Exec(`UPDATE ops_plans SET cron=?,target=?,status=?,next_run_at=?,steps_json=?,updated_at=? WHERE id=?`,
		p.Cron, p.Target, p.Status, next, p.StepsJSON, ts(s.now()), id); err != nil {
		return nil, err
	}
	return s.Get(id)
}

// Pause / Resume
func (s *Service) SetStatus(id, status string) (*Plan, error) { return s.Update(id, "", "", status) }

// RunNow 立即执行：取最近已批准 variant → 建 publish job → 记 run/step。
// 无可用内容时返回 needs_content（不假装成功）。
func (s *Service) RunNow(ctx context.Context, planID, candidateID string) (*Run, error) {
	p, err := s.Get(planID)
	if err != nil {
		return nil, err
	}
	if p.Status == "paused" {
		return nil, fmt.Errorf("计划已暂停（先 Resume）")
	}
	window := ts(s.now().Truncate(time.Minute))
	if r, _ := s.runByWindow(planID, window); r != nil {
		return r, nil
	} // 幂等

	runID := "run_" + h8(planID+window)
	now := ts(s.now())
	if _, err := s.DB.Exec(`INSERT INTO ops_plan_runs (id,plan_id,status,started_at,window_key,created_at)
		VALUES(?,?,'running',?,?,?)`, runID, planID, now, window, now); err != nil {
		return nil, err
	}
	step := func(node, status, detail string) {
		_, _ = s.DB.Exec(`INSERT INTO ops_plan_steps (id,run_id,node,status,detail,created_at) VALUES(?,?,?,?,?,?)`,
			"st_"+h8(runID+node), runID, node, status, detail, ts(s.now()))
	}
	step("trigger", "ok", "manual run")
	// 内容来源：最近 approved variant（可选指定 candidate）
	var variantID, contentID, platform string
	q := `SELECT v.id, c.campaign_id, v.platform FROM content_variants v
		JOIN content_campaigns c ON 1=1 WHERE v.status='approved'`
	_ = q
	var cvID string
	if candidateID != "" {
		_ = s.DB.QueryRow(`SELECT id,platform FROM cie_content_variants WHERE candidate_id=? AND status='approved' ORDER BY created_at DESC LIMIT 1`, candidateID).
			Scan(&cvID, &platform)
	}
	if cvID == "" {
		_ = s.DB.QueryRow(`SELECT id,platform FROM cie_content_variants WHERE status='approved' ORDER BY created_at DESC LIMIT 1`).
			Scan(&cvID, &platform)
	}
	if cvID == "" {
		step("source", "failed", "没有已批准内容：先去内容雷达批准一条")
		_, _ = s.DB.Exec(`UPDATE ops_plan_runs SET status='needs_content', finished_at=?, error=? WHERE id=?`,
			ts(s.now()), "无已批准内容", runID)
		s.createTask(p, "needs_content", "计划缺少已批准内容，请去内容雷达批准后重跑")
		return s.GetRun(runID)
	}
	step("source", "ok", "approved variant "+cvID)
	// 建立 publish job（scheduled_posts），平台取计划渠道
	var title, body string
	_ = s.DB.QueryRow(`SELECT COALESCE(title,''),body FROM cie_content_variants WHERE id=?`, cvID).Scan(&title, &body)
	if strings.TrimSpace(title) == "" {
		title = p.Name
	}
	nowJob := ts(s.now())
	postID := "sp_" + h8(planID+cvID+window)
	if _, err := s.DB.Exec(`INSERT INTO content_variants
		(id,campaign_id,platform,title,body,status,variant_label,created_by,approved_by,approved_at,created_at,updated_at)
		VALUES(?,?,?,?,?,'approved','OPS','opsplan','opsplan',?,?,?) ON CONFLICT(id) DO NOTHING`,
		"cv_"+h8(cvID+planID), "opsplan", p.Channel, title, body, nowJob, nowJob, nowJob); err != nil {
		return nil, err
	}
	if _, err := s.DB.Exec(`INSERT INTO scheduled_posts
		(id,content_id,platform,account_id,scheduled_at,status,attempts,live_url,last_error,subreddit,created_at,updated_at)
		VALUES(?,?,?,?,?,'scheduled',0,'','',?,?,?) ON CONFLICT(id) DO NOTHING`,
		postID, "cv_"+h8(cvID+planID), p.Channel, p.AccountID, nowJob, p.Target, nowJob, nowJob); err != nil {
		return nil, err
	}
	step("publish", "queued", "publish job "+postID+" → "+p.Target)
	step("approval", "ok", "内容已批准（variant "+cvID+"）")
	step("verify", "pending", "等待 GrowthOS 发布/assisted")
	_, _ = s.DB.Exec(`UPDATE ops_plan_runs SET status='queued', live_url='' WHERE id=?`, runID)
	_, _ = s.DB.Exec(`UPDATE ops_plans SET last_run_at=? WHERE id=?`, now, planID)
	_ = variantID
	_ = contentID
	_ = platform
	return s.GetRun(runID)
}

func (s *Service) GetRun(id string) (*Run, error) {
	var r Run
	err := s.DB.QueryRow(`SELECT id,plan_id,status,started_at,COALESCE(finished_at,''),COALESCE(live_url,''),COALESCE(error,''),window_key,cost_cents
		FROM ops_plan_runs WHERE id=?`, id).
		Scan(&r.ID, &r.PlanID, &r.Status, &r.StartedAt, &r.FinishedAt, &r.LiveURL, &r.Error, &r.WindowKey, &r.CostCents)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Service) runByWindow(planID, window string) (*Run, error) {
	var id string
	err := s.DB.QueryRow(`SELECT id FROM ops_plan_runs WHERE plan_id=? AND window_key=?`, planID, window).Scan(&id)
	if err != nil {
		return nil, err
	}
	return s.GetRun(id)
}

// ListRuns 运行日志。
func (s *Service) ListRuns(planID string, limit int) ([]Run, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	q := `SELECT id,plan_id,status,started_at,COALESCE(finished_at,''),COALESCE(live_url,''),COALESCE(error,''),window_key,cost_cents
		FROM ops_plan_runs`
	args := []any{}
	if planID != "" {
		q += ` WHERE plan_id=?`
		args = append(args, planID)
	}
	q += ` ORDER BY started_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var r Run
		if err := rows.Scan(&r.ID, &r.PlanID, &r.Status, &r.StartedAt, &r.FinishedAt, &r.LiveURL, &r.Error, &r.WindowKey, &r.CostCents); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Service) ListSteps(runID string) ([]Step, error) {
	rows, err := s.DB.Query(`SELECT id,run_id,node,status,detail,ms,created_at FROM ops_plan_steps WHERE run_id=? ORDER BY created_at`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Step{}
	for rows.Next() {
		var st Step
		if err := rows.Scan(&st.ID, &st.RunID, &st.Node, &st.Status, &st.Detail, &st.MS, &st.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

// Tick 调度器：active 且 next_run_at<=now 的计划入队并推进下次时间；paused 不触发。
func (s *Service) Tick(ctx context.Context) (int, error) {
	now := s.now()
	rows, err := s.DB.Query(`SELECT id FROM ops_plans WHERE is_template=0 AND status='active' AND next_run_at<>'' AND next_run_at<=?`, ts(now))
	if err != nil {
		return 0, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	n := 0
	for _, id := range ids {
		if _, err := s.RunNow(ctx, id, ""); err == nil {
			n++
		}
		p, _ := s.Get(id)
		if p != nil {
			_, _ = s.DB.Exec(`UPDATE ops_plans SET next_run_at=? WHERE id=?`, NextRun(p.Cron, p.Timezone, now), id)
		}
	}
	return n, nil
}

func (s *Service) createTask(p *Plan, kind, why string) {
	now := ts(s.now())
	_, _ = s.DB.Exec(`INSERT INTO ops_tasks (id,kind,title,why,platform,checklist_json,status,priority,due_at,created_at,updated_at)
		VALUES(?,?,?,?,?,'[]','open','high',?,?,?)`, "task_"+h8(p.ID+kind+now), kind,
		"运营计划："+p.Name, why, p.Channel, ts(s.now().Add(24*time.Hour)), now, now)
}

/* ---------- cron ---------- */

type Cron struct{ Min, Hour, Dom, Mon, Dow map[int]bool }

// ParseCron 支持 5 段：分 时 日 月 周（*、数字、范围、逗号、*/n）。
func ParseCron(expr string) (*Cron, error) {
	f := strings.Fields(strings.TrimSpace(expr))
	if len(f) != 5 {
		return nil, fmt.Errorf("cron 需要 5 段：%q", expr)
	}
	mk := func(s string, lo, hi int) (map[int]bool, error) {
		out := map[int]bool{}
		for _, part := range strings.Split(s, ",") {
			step := 1
			if i := strings.Index(part, "/"); i >= 0 {
				n, err := strconv.Atoi(part[i+1:])
				if err != nil || n <= 0 {
					return nil, fmt.Errorf("cron 步长非法：%s", part)
				}
				step = n
				part = part[:i]
			}
			start, end := lo, hi
			if part != "*" {
				if i := strings.Index(part, "-"); i >= 0 {
					a, e1 := strconv.Atoi(part[:i])
					b, e2 := strconv.Atoi(part[i+1:])
					if e1 != nil || e2 != nil {
						return nil, fmt.Errorf("cron 范围非法：%s", part)
					}
					start, end = a, b
				} else {
					v, err := strconv.Atoi(part)
					if err != nil {
						return nil, fmt.Errorf("cron 非法：%s", part)
					}
					start, end = v, v
				}
			}
			if start < lo || end > hi || start > end {
				return nil, fmt.Errorf("cron 越界：%s", part)
			}
			for v := start; v <= end; v += step {
				out[v] = true
			}
		}
		return out, nil
	}
	c := &Cron{}
	var err error
	if c.Min, err = mk(f[0], 0, 59); err != nil {
		return nil, err
	}
	if c.Hour, err = mk(f[1], 0, 23); err != nil {
		return nil, err
	}
	if c.Dom, err = mk(f[2], 1, 31); err != nil {
		return nil, err
	}
	if c.Mon, err = mk(f[3], 1, 12); err != nil {
		return nil, err
	}
	if c.Dow, err = mk(f[4], 0, 6); err != nil {
		return nil, err
	}
	return c, nil
}

// NextRun 计算 tz 时区下下一次运行时间（最多找 366 天）。
func NextRun(expr, tz string, from time.Time) string {
	c, err := ParseCron(expr)
	if err != nil {
		return ""
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	t := from.In(loc).Truncate(time.Minute).Add(time.Minute)
	for i := 0; i < 366*24*60; i++ {
		if c.Min[t.Minute()] && c.Hour[t.Hour()] && c.Mon[int(t.Month())] && c.Dom[t.Day()] && c.Dow[int(t.Weekday())] {
			return t.UTC().Format(time.RFC3339)
		}
		t = t.Add(time.Minute)
	}
	return ""
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }
func h8(s string) string    { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:])[:8] }
func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
