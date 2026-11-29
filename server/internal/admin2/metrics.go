// metrics.go — 指标字典 + 事件字典（12 §7：每个指标必须有定义/公式/数据源/刷新时间/样本规则）。
package admin2

import (
	"encoding/json"
	"os"
	"time"
)

const (
	adminSeedMarkerKey = "admin2.seed.version"
	adminSeedVersion   = "r134.1"
)

type metricDef struct {
	Key, Scope, Label, Definition, Formula, Source, Refresh, SampleRule string
}

var metricDefs = []metricDef{
	// 学生口径
	{"student.onboarding_started", "student", "Onboarding 开始", "触发了学生 onboarding 的账户数", "count(distinct account_id) where event=student_onboarded_started", "student_events", "realtime", ""},
	{"student.onboarding_completed", "student", "Onboarding 完成", "完成 4 步并写入 student_profiles 的账户数", "count(*) from student_profiles where onboarded_at<>''", "student_profiles", "realtime", ""},
	{"student.activation_rate", "student", "激活率", "完成 onboarding / 被邀请", "onboarding_completed / invited", "student_profiles, school_memberships", "daily", ""},
	{"student.weekly_active", "student", "周活", "最近 7 天有事件的学生数", "count(distinct account_id) from student_events where occurred_at>=now-7d", "student_events", "daily", ""},
	{"student.weekly_brag_rate", "student", "周 brag 率", "本周至少记 1 条的学生 / 激活学生", "count(distinct account_id from work_events last 7d) / activated", "work_events", "daily", ""},
	{"student.brag_total", "student", "brag 总数", "有效记录条数（status=active）", "count(*) from work_events where status='active'", "work_events", "realtime", ""},
	{"student.brag_per_student", "student", "人均 brag", "每激活学生的记录数", "brag_total / activated", "work_events, student_profiles", "daily", ""},
	{"student.direction_selected_rate", "student", "方向确定率", "已选主方向 / 激活", "count(target_direction<>'') / activated", "student_profiles", "daily", "cohort 样本<10 不展示百分比"},
	{"student.resume_completion_rate", "student", "简历完成率", "有简历版本 / 激活", "count(distinct account_id from resume_history) / activated", "resume_history", "daily", "cohort 样本<10 不展示百分比"},
	{"student.interview_completion_rate", "student", "面试完成率", "完成过一场（state=reported）/ 激活", "count(distinct account_id) / activated", "interview_sessions", "daily", "cohort 样本<10 不展示百分比"},
	{"student.retention_4w", "student", "4 周留存", "注册第 4 周仍有事件 / 注册当周激活", "cohort retention", "student_events", "weekly", "样本<30 只报区间"},
	{"student.at_risk", "student", "风险学生", "激活但 0 证据或 >14 天无活动", "count(risk in (watch,at_risk))", "work_events, student_events", "daily", ""},
	{"student.free_to_paid", "student", "Free→Pro", "购买季卡/年卡 / 免费活跃", "paid_students / active_free", "entitlements", "weekly", "样本<100 不宣布提升"},
	// 职场口径（沿用现有产品）
	{"pro.deepdig_started", "professional", "深挖开始", "深挖会话数", "count(*) from deep_digs", "deep_digs", "realtime", ""},
	{"pro.report_viewed", "professional", "报告查看", "报告打开事件", "count(*) from user_actions where kind='review'", "user_actions", "realtime", ""},
	{"pro.edit_adoption", "professional", "编辑采纳率", "采纳的改写 / 展示的改写", "adopted / shown", "review_reports", "daily", ""},
	{"pro.export_count", "professional", "导出次数", "PDF/DOCX 导出", "count(*) from user_actions", "user_actions", "realtime", ""},
	{"pro.trial_to_paid", "professional", "试用→付费", "付费 / 进入付费墙", "paid / paywall_view", "entitlements, user_actions", "weekly", ""},
	// 商业
	{"biz.arppu", "business", "ARPPU", "每付费用户平均收入", "revenue / paying_users", "purchases", "monthly", ""},
	{"biz.refund_rate", "business", "退款率", "退款 / 付费笔数", "refunds / purchases", "purchases", "monthly", ""},
	{"biz.churn", "business", "流失率", "到期未续 / 到期", "churned / renewals_due", "subscriptions", "monthly", ""},
	{"biz.gross_margin", "business", "毛利率", "(收入-直接成本)/收入", "(revenue - ai_cost - payment_fee) / revenue", "purchases, llm_calls", "monthly", "低于阈值禁止发布降价"},
	// AI 成本
	{"ai.cost_per_active_student", "ai", "每活跃学生 AI 成本", "月度 AI 成本 / 周活学生", "sum(cost_usd) / wau", "llm_calls", "daily", ""},
	{"ai.cost_per_slot", "ai", "每槽位成本", "按槽位归因", "sum(cost_usd) group by slot", "llm_calls", "daily", ""},
	{"ai.failure_rate", "ai", "AI 失败率", "失败调用 / 总调用", "count(ok=0) / count(*)", "llm_calls", "hourly", ""},
	{"ai.cost_per_growth_post", "ai", "每条内容成本", "Growth 内容生成成本", "sum(cost_usd) where feature='growth_content' / posts", "llm_calls", "weekly", ""},
	// 增长
	{"growth.new_contacts", "growth", "新增联系人", "合法来源入 CRM 数", "count(contacts created)", "contacts", "daily", ""},
	{"growth.email_click_rate", "growth", "邮件点击率", "点击 / 送达", "clicks / delivered", "growth_attribution", "daily", ""},
	{"growth.referral_k", "growth", "referral K 因子", "每位用户带来的新用户", "invites_accepted / users", "referrals", "weekly", ""},
	{"growth.assisted_publish_time", "growth", "assisted 发布耗时", "从任务 ready 到 complete 的中位分钟", "median(complete-started)", "ops_task_events", "weekly", ""},
	{"growth.task_completion_rate", "growth", "人工待办完成率", "完成 / 到期", "done / due", "ops_tasks", "daily", ""},
	{"growth.inbox_auto_resolved", "growth", "收件箱自动解决率", "自动回复 / 总量", "auto / total", "inbox_threads", "daily", ""},
	// 质量
	{"quality.prompt_eval_pass", "quality", "Prompt 评测通过", "30 条学生样例通过率", "passed / 30", "qa", "on demand", ""},
	{"quality.hallucination_flags", "quality", "幻觉/违规标记", "风险标记数", "count(risk_flags)", "content_variants", "daily", ""},
}

type eventDef struct {
	Name, Scope, Label, Trigger string
	Props                       []string
}

var eventDefs = []eventDef{
	{"student_onboarded", "student", "完成 onboarding", "POST /api/student/onboarding 成功", []string{"major", "grad_year", "has_school", "knows_direction", "international"}},
	{"student_mode_switched", "student", "模式切换", "POST /api/student/mode", []string{"mode"}},
	{"student_direction_selected", "student", "选定方向", "POST /api/student/directions/resolve", []string{"direction", "previous"}},
	{"student_brag_created", "student", "记录一条 brag", "POST /api/student/brags 新建", []string{"chars", "has_evidence", "visibility"}},
	{"student_plan_added", "student", "加入计划", "POST /api/student/paths/plan", []string{"title", "deadline"}},
	{"student_activity_advice", "student", "活动教练", "POST /api/student/activity-advice", []string{"verdict", "source"}},
	{"student_resume_education_saved", "student", "保存教育详情", "PUT /api/student/resume/education", []string{"courses", "gpa_set"}},
	{"student_resume_activities_saved", "student", "保存 Activities", "PUT /api/student/resume/activities", []string{"count"}},
	{"student_resume_exported", "student", "简历导出", "POST /api/student/resume/export", []string{"format"}},
	{"student_share_created", "student", "生成分享卡", "POST /api/student/share-card", []string{"kind"}},
	{"student_referral_redeemed", "student", "兑换邀请码", "POST /api/student/referral/redeem", []string{"code"}},
	{"student_outcome_reported", "student", "自报结果", "POST /api/student/outcome", []string{"type", "employer"}},
	{"growth_contact_created", "growth", "新增联系人", "POST /api/admin/growth/contacts", []string{"source", "segment"}},
	{"growth_content_generated", "growth", "内容生成", "POST /api/admin/growth/content/generate", []string{"platform", "variants"}},
	{"growth_content_approved", "growth", "内容审批", "POST /api/admin/growth/content/{id}/approve", []string{"platform"}},
	{"growth_post_published", "growth", "发布完成", "direct 发布成功 / assisted 任务完成", []string{"platform", "mode"}},
	{"growth_task_completed", "growth", "人工待办完成", "POST /api/admin/tasks/{id}/complete", []string{"kind", "live_url", "minutes"}},
	{"growth_task_skipped", "growth", "人工待办跳过", "POST /api/admin/tasks/{id}/skip", []string{"kind", "reason"}},
	{"growth_email_unsubscribed", "growth", "退订", "退订链接 / 回复 STOP", []string{"campaign"}},

	// ---------- v7.1 主链路（r19 P0-2；与 analytics.EventNames 白名单同名，两处必须同步） ----------
	// 纪律：属性只放 ID / 枚举 / 计数 / 时长；禁止简历正文、姓名、邮箱、电话、JD 原文。
	// core：漏斗前两步与通用功能事件（保留旧名，不改语义）。
	{"app_open", "core", "App 打开", "iOS 首启/回前台经 POST /api/events 或 /api/analytics/event 上报（source=client）；漏斗第 1 步", []string{"platform", "app_version"}},
	{"onboarding_completed", "core", "完成 onboarding", "客户端完成 onboarding 后上报；漏斗第 2 步（服务端不代写）", []string{"mode"}},
	{"feature_used", "core", "功能使用", "客户端上报，带 feature 枚举；服务端不伪造", []string{"feature"}},

	// monetization：付费墙/购买（iOS 上报 + 服务端支付成功）。
	{"paywall_viewed", "monetization", "看到付费墙", "iOS 打开付费墙后上报（原样保留）", []string{"reason", "tier"}},
	{"purchase_started", "monetization", "发起购买", "iOS 点击购买后上报（原样保留）", []string{"sku", "price"}},
	{"purchase_succeeded", "monetization", "购买成功", "服务端支付成功/Apple 通知落账后 analytics.Record（原样保留；邀请兑换不算购买）", []string{"sku", "price", "feature"}},

	// resume：v7.1 简历主链路（服务端真实业务点上报，禁止客户端补写）。
	{"resume_snapshot_created", "resume", "创建简历快照", "POST /api/resume/snapshots 成功（resume.CreateSnapshot 落库后），漏斗第 3 步", []string{"source", "units", "cleaned_len"}},
	{"review_started", "resume", "发起评审（P1 入队）", "POST /api/resume/reviews 或 /api/resume/diagnostics 成功入队（resume.CreateReview；含 diag，kind 区分）", []string{"review_id", "target_role", "tier", "kind", "jd_chars"}},
	{"review_completed", "resume", "评审完成（P1 完成）", "P1 异步完成并落库（resume.RunReview status=done；含 diag，kind 区分）", []string{"review_id", "findings", "ops", "duration_ms", "jd_source", "kind"}},
	{"review_failed", "resume", "评审失败（P1 失败）", "P1 异步失败（模型/JSON/校验/落库）；失败已退评审配额。error_code 为稳定枚举，不含模型原文", []string{"review_id", "error_code", "kind"}},
	{"report_viewed", "resume", "首次读取报告", "GET /api/resume/reviews/{id} 或 /diagnostics/{id} 首次成功读取；同一 review_id 只记一次（deterministic event_id）", []string{"review_id", "tier", "kind"}},
	{"confirmation_submitted", "resume", "提交确认（submit）", "POST /api/resume/reviews/{id}/submit 成功", []string{"review_id", "approved_count", "needs_info_count", "answers_count"}},
	{"template_selected", "resume", "选择简历模板", "POST /api/resume/rewrites/{id}/template 成功；同一 rewrite+template 只记一次", []string{"rewrite_id", "template_id", "tier"}},
	{"resume_generated", "resume", "简历生成完成（P2 完成）", "P2 异步完成并写入新版本（resume.RunRewrite finalize 成功）", []string{"rewrite_id", "review_id", "history_id", "applied", "skipped", "warnings", "duration_ms", "template_id"}},
	{"resume_generation_failed", "resume", "简历生成失败（P2 失败）", "P2 异步失败（模型/JSON/校验/落库）；失败已退生成配额。error_code 为稳定枚举，不含模型原文", []string{"rewrite_id", "review_id", "error_code"}},
	{"resume_exported", "resume", "导出简历（PDF/DOCX）", "GET /api/resume/rewrites/{id}/export 成功（真实渲染并返回文件）", []string{"rewrite_id", "format", "template_id", "tier"}},
	{"merge_created", "resume", "证据合并创建（B001）", "POST /api/merge/sessions 成功", []string{"session_id", "captures", "tokens", "truncated"}},
	{"merge_confirmed", "resume", "证据合并用于评审", "POST /api/resume/reviews 带 merge_session_id 成功入队（合并结果被确认采用）；同一 session 只记一次", []string{"session_id", "review_id", "captures", "tokens"}},
	{"brag_organized", "resume", "Brag 素材整理（完成/失败）", "POST /api/brag/organize：成功 status=done + materials；失败 status=failed + error_code（失败已退配额）", []string{"run_id", "status", "materials", "tier", "error_code"}},
	{"variant_created", "resume", "岗位对齐（变体）完成", "resume.RunVariant 完成并写入新版本（variant_runs status=done）", []string{"variant_id", "mode", "master_history_id", "history_id"}},
	{"direction_explored", "resume", "方向探索完成", "resume.RunDirection 完成（direction_runs status=done，directions ≥2）", []string{"direction_id", "cards"}},
	{"diagnostic_completed", "resume", "简历体检完成", "kind=diag 的 P1 完成（与 review_completed 同时记；本事件标识体检产品口径）", []string{"review_id", "findings"}},
}

// SeedDictionaries 指标/事件字典（幂等 upsert）。
func (s *Service) SeedDictionaries() (int, int, error) {
	now := s.nowStr()
	n1 := 0
	for _, m := range metricDefs {
		if _, err := s.DB.Exec(`INSERT INTO metric_dictionary (key,scope,label,definition,formula,source,refresh,sample_rule,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?)
			ON CONFLICT(key) DO UPDATE SET scope=excluded.scope,label=excluded.label,definition=excluded.definition,
			 formula=excluded.formula,source=excluded.source,refresh=excluded.refresh,sample_rule=excluded.sample_rule,
			 updated_at=excluded.updated_at`,
			m.Key, m.Scope, m.Label, m.Definition, m.Formula, m.Source, m.Refresh, m.SampleRule, now); err != nil {
			return n1, 0, err
		}
		n1++
	}
	n2 := 0
	for _, e := range eventDefs {
		props, _ := json.Marshal(e.Props)
		if _, err := s.DB.Exec(`INSERT INTO event_dictionary (name,scope,label,props_json,trigger,updated_at)
			VALUES(?,?,?,?,?,?)
			ON CONFLICT(name) DO UPDATE SET scope=excluded.scope,label=excluded.label,props_json=excluded.props_json,
			 trigger=excluded.trigger,updated_at=excluded.updated_at`,
			e.Name, e.Scope, e.Label, string(props), e.Trigger, now); err != nil {
			return n1, n2, err
		}
		n2++
	}
	return n1, n2, nil
}

// Metrics 指标字典（可按 scope 过滤；空=全部）。
func (s *Service) Metrics(scope string) ([]map[string]string, error) {
	q := `SELECT key,scope,label,definition,formula,source,refresh,sample_rule FROM metric_dictionary`
	args := []any{}
	if scope != "" {
		q += ` WHERE scope=?`
		args = append(args, scope)
	}
	q += ` ORDER BY scope,key`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]string{}
	for rows.Next() {
		var k, sc, l, d, f, src, r, sr string
		if err := rows.Scan(&k, &sc, &l, &d, &f, &src, &r, &sr); err != nil {
			return nil, err
		}
		out = append(out, map[string]string{"key": k, "scope": sc, "label": l, "definition": d,
			"formula": f, "source": src, "refresh": r, "sample_rule": sr})
	}
	return out, rows.Err()
}

// Events 事件字典。
func (s *Service) Events() ([]map[string]any, error) {
	rows, err := s.DB.Query(`SELECT name,scope,label,props_json,trigger FROM event_dictionary ORDER BY scope,name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var name, scope, label, props, trigger string
		if err := rows.Scan(&name, &scope, &label, &props, &trigger); err != nil {
			return nil, err
		}
		var p []string
		_ = json.Unmarshal([]byte(props), &p)
		out = append(out, map[string]any{"name": name, "scope": scope, "label": label, "props": p, "trigger": trigger})
	}
	return out, rows.Err()
}

// SeedAll 一次种全（参数 + 字典 + LLM profile/路由 + demo 实验）。
func (s *Service) SeedAll() (map[string]any, error) {
	// 快路径：生产库已种过，冷启动不应再逐条 upsert（Neon 每条 50–150ms）。
	var marker string
	_ = s.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, adminSeedMarkerKey).Scan(&marker)
	if marker == adminSeedVersion {
		return map[string]any{"skipped": true, "params": 0, "metrics": 0, "events": 0,
			"llm_profiles": 0, "experiments": 0, "config_version": s.Version(),
			"at": time.Now().UTC().Format(time.RFC3339)}, nil
	}
	// 升级兼容：旧库没有 marker 但数据已完整（本段代码上线前已种过）→ 一次计数查询后补 marker，直接跳过。
	if marker == "" && s.seedDataPresent() {
		if err := s.writeSeedMarker(); err != nil {
			return nil, err
		}
		return map[string]any{"skipped": true, "params": 0, "metrics": 0, "events": 0,
			"llm_profiles": 0, "experiments": 0, "config_version": s.Version(),
			"at": time.Now().UTC().Format(time.RFC3339)}, nil
	}
	np, err := s.SeedParams()
	if err != nil {
		return nil, err
	}
	nm, ne, err := s.SeedDictionaries()
	if err != nil {
		return nil, err
	}
	nl, err := s.SeedLLM()
	if err != nil {
		return nil, err
	}
	// v9.15.2：示例实验属于 demo 数据——生产不种（PIVOTPATH_SEED_DEMO=1 才种）。
	nexp := 0
	if os.Getenv("PIVOTPATH_SEED_DEMO") == "1" {
		nexp, err = s.SeedExperiments()
		if err != nil {
			return nil, err
		}
	}
	if err := s.writeSeedMarker(); err != nil {
		return nil, err
	}
	return map[string]any{"params": np, "metrics": nm, "events": ne, "llm_profiles": nl,
		"experiments": nexp, "config_version": s.Version(), "at": time.Now().UTC().Format(time.RFC3339)}, nil
}

// seedDataPresent 旧库无 marker 时的轻量兼容检查：各 seed 表至少已达到目录规模。
func (s *Service) seedDataPresent() bool {
	var params, metrics, events, profiles int
	err := s.DB.QueryRow(`SELECT
		(SELECT COUNT(*) FROM config_parameters),
		(SELECT COUNT(*) FROM metric_dictionary),
		(SELECT COUNT(*) FROM event_dictionary),
		(SELECT COUNT(*) FROM llm_profiles)`).Scan(&params, &metrics, &events, &profiles)
	if err != nil {
		return false
	}
	return params >= len(registry) && metrics >= len(metricDefs) &&
		events >= len(eventDefs) && profiles >= 3
}

func (s *Service) writeSeedMarker() error {
	_, err := s.DB.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, adminSeedMarkerKey, adminSeedVersion)
	return err
}
