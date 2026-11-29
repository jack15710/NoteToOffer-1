package growthos

import (
	"database/sql"
	"errors"
	"time"
)

// SeedDemo 幂等写入 Growth OS 演示数据（kv 标记 growth_demo_v1 防重复）。
// 数据：2 campaigns / 6 contacts（含 1 位退订）/ 3 content（含 assisted 平台）/
// 2 ops_tasks / 2 inbox threads / 3 automation rules / 8 条 attribution / 3 social accounts。
func (s *Service) SeedDemo() error {
	var marker string
	err := s.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, "growth_demo_v1").Scan(&marker)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return internalErr("seed demo", err)
	}

	now := s.now()
	at := func(d time.Duration) string { return ts(now.Add(d)) }

	tx, err := s.DB.Begin()
	if err != nil {
		return internalErr("seed demo", err)
	}
	defer func() { _ = tx.Rollback() }()
	exec := func(q string, args ...any) error {
		if _, err := tx.Exec(q, args...); err != nil {
			return internalErr("seed demo", err)
		}
		return nil
	}

	/* 1. contacts: 合法来源（opt-in / referral / 活动 QR / B2B 公开邮箱），含 1 位退订。 */
	type seedContact struct {
		id, email, name, campus, major string
		gradYear                       int
		org, role                      string
		source, campaignID             string
		utmSource, utmMedium, utmCamp  string
		utmContent, segment            string
		suppression                    int
		unsubAt                        string
		createdAt                      string
	}
	contacts := []seedContact{
		{"demo_ct_lin", "lin.yuxin@example.edu", "林雨欣", "复旦大学", "金融", 2027, "NotetoOffer", "校园 crew",
			"opt_in", "demo_cmp_fall26", "xiaohongshu", "social", "welcome", "variant_A", "internship_2026", 0, "", at(-6 * 24 * time.Hour)},
		{"demo_ct_zhang", "zhang.hao@example.edu", "张昊", "上海交通大学", "计算机", 2028, "NotetoOffer", "用户",
			"referral", "demo_cmp_fall26", "referral", "invite", "lin2026", "variant_A", "internship_2026", 0, "", at(-5 * 24 * time.Hour)},
		{"demo_ct_wang", "wang.qi@example.edu", "王琪", "浙江大学", "会计", 2027, "浙大职协", "社团负责人",
			"campus_qr", "demo_cmp_crew", "qr", "offline", "career_fair", "variant_A", "campus_crew", 0, "", at(-4 * 24 * time.Hour)},
		{"demo_ct_chen", "chen.mo@example.edu", "陈默", "南京大学", "新闻", 2026, "南大传媒社", "社长",
			"referral", "demo_cmp_crew", "referral", "invite", "zhang2026", "variant_A", "campus_crew", 0, "", at(-3 * 24 * time.Hour)},
		{"demo_ct_liu", "liu.yang@example.edu", "刘洋", "同济大学", "机械", 2028, "NotetoOffer", "用户",
			"opt_in", "demo_cmp_fall26", "wechat", "social", "welcome", "variant_B", "internship_2026", 0, "", at(-2 * 24 * time.Hour)},
		{"demo_ct_he", "he.lan@example.edu", "何岚", "武汉大学", "英语", 2026, "某教育机构", "HR",
			"partner", "demo_cmp_crew", "partner", "b2b", "school_list", "variant_A", "b2b_school", 1, at(-1 * 24 * time.Hour), at(-24 * time.Hour)},
	}
	for _, c := range contacts {
		if err := exec(`INSERT OR IGNORE INTO contacts(
			id, email, name, campus, major, grad_year, org, role, consent_version, consent_scope,
			source, campaign_id, utm_source, utm_medium, utm_campaign, utm_content, segment,
			suppression, unsubscribed_at, created_at, updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			c.id, c.email, c.name, c.campus, c.major, c.gradYear, c.org, c.role,
			"2026-09-v1", "marketing_email,product_update", c.source, c.campaignID,
			c.utmSource, c.utmMedium, c.utmCamp, c.utmContent, c.segment,
			c.suppression, c.unsubAt, c.createdAt, c.createdAt); err != nil {
			return err
		}
	}

	/* 2. campaigns */
	if err := exec(`INSERT OR IGNORE INTO campaigns(
		id, name, goal, audience, status, channel_mix_json, start_at, end_at, created_at, updated_at)
		VALUES(?,?,?,?, 'active', ?,?,?,?,?)`,
		"demo_cmp_fall26", "2026 秋招实习冲刺",
		"用可执行的时间线内容带来 200 个有效 opt-in，并沉淀校园 crew 线索",
		"2027 届本科生（金融/咨询/互联网方向）",
		`["x","reddit","email"]`, at(-7*24*time.Hour), at(30*24*time.Hour),
		at(-8*24*time.Hour), at(-8*24*time.Hour)); err != nil {
		return err
	}
	if err := exec(`INSERT OR IGNORE INTO campaigns(
		id, name, goal, audience, status, channel_mix_json, start_at, end_at, created_at, updated_at)
		VALUES(?,?,?,?, 'active', ?,?,?,?,?)`,
		"demo_cmp_crew", "校园 Crew 招募 2026",
		"每校 2 名 crew，负责活动与内容共创；B2B 学校合作单独模板 + 退订",
		"校园社团负责人 / 活跃学生 / 高校就业办",
		`["instagram","linkedin","email"]`, at(-3*24*time.Hour), at(60*24*time.Hour),
		at(-4*24*time.Hour), at(-4*24*time.Hour)); err != nil {
		return err
	}

	/* 3. social accounts（direct vs assisted） */
	for _, sa := range []struct {
		id, platform, handle, mode string
	}{
		{"demo_sa_x", "x", "@notetooffer", "direct"},
		{"demo_sa_email", "email", "hello@notetooffer.example", "direct"},
		{"demo_sa_reddit", "reddit", "u/notetooffer", "assisted"},
	} {
		if err := exec(`INSERT OR IGNORE INTO social_accounts(id, platform, handle, mode, status, created_at)
			VALUES(?,?,?,?, 'active', ?)`, sa.id, sa.platform, sa.handle, sa.mode, at(-7*24*time.Hour)); err != nil {
			return err
		}
	}

	/* 4. content：x（direct，approved）/ reddit（assisted，approved）/ email（draft 待审） */
	if err := exec(`INSERT OR IGNORE INTO content_variants(
		id, campaign_id, platform, title, body, model_name, temperature, prompt_version,
		risk_flags_json, utm_json, status, variant_label, experiment_id, created_by,
		approved_by, approved_at, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?, '[]', ?,?,?, '', 'demo-ops', ?,?,?,?)`,
		"demo_cv_x", "demo_cmp_fall26", "x",
		"〔目标人群〕实习时间线：先把这 3 件事排进本周",
		"1/ 先定时间线：查清〔行业/岗位〕的投递窗口，倒排本周动作。\n"+
			"2/ 简历改成「动作 + 结果 + 数据」的 brag 写法，数据只用你自己的〔真实数据〕。\n"+
			"3/ 每投 10 份留 30 分钟复盘拒信原因。\n\n想要时间线模板？评论区留「时间线」。",
		"template", 0.7, "g1-v1",
		`{"utm_source":"x","utm_medium":"social","utm_campaign":"demo_cmp_fall26","utm_content":"variant_A"}`,
		"approved", "A", "demo-ops", at(-2*24*time.Hour), at(-3*24*time.Hour), at(-2*24*time.Hour)); err != nil {
		return err
	}
	if err := exec(`INSERT OR IGNORE INTO content_variants(
		id, campaign_id, platform, title, body, model_name, temperature, prompt_version,
		risk_flags_json, utm_json, status, variant_label, experiment_id, created_by,
		approved_by, approved_at, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?, '[]', ?,?,?, '', 'demo-ops', ?,?,?,?)`,
		"demo_cv_reddit", "demo_cmp_fall26", "reddit",
		"在〔学校〕准备〔岗位〕实习时踩过的 3 个坑（长文，无推广）",
		"背景：〔学校/专业/年级〕，目标是〔岗位方向〕。这篇只讲方法，无推广、不带链接、不卖课。\n\n"+
			"1. 时间线：先查〔行业〕投递窗口，再倒排简历与项目准备。\n"+
			"2. 简历：每条经历写成「动作 + 结果 + 你负责的部分」，数字用〔真实数据〕。\n"+
			"3. 复盘：拒信原因分三类，下一轮只改最影响转化的那一类。\n\n"+
			"关于数据：本文不写具体薪资，也不引用他人案例；请以你拿到的〔真实条件〕为准。\n\n"+
			"发帖前请先读 r/〔subreddit〕 规则，必要时联系 mod。",
		"template", 0.7, "g1-v1",
		`{"utm_source":"reddit","utm_medium":"social","utm_campaign":"demo_cmp_fall26","utm_content":"variant_A"}`,
		"approved", "A", "demo-ops", at(-2*24*time.Hour), at(-3*24*time.Hour), at(-2*24*time.Hour)); err != nil {
		return err
	}
	if err := exec(`INSERT OR IGNORE INTO content_variants(
		id, campaign_id, platform, title, body, model_name, temperature, prompt_version,
		risk_flags_json, utm_json, status, variant_label, experiment_id, created_by,
		approved_by, approved_at, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?, '[]', ?,?,?, '', 'demo-ops', '', '', ?, ?)`,
		"demo_cv_email", "demo_cmp_crew", "email",
		"〔名字〕，校园 Crew 招募说明（含退订入口）",
		"Preheader：每校 2 个名额，先看职责再决定。\n\n"+
			"Hi 〔名字〕：\n\n校园 Crew 的职责与权益以官网〔招募页〕为准：\n"+
			"1. 每月组织 1 次校内活动；\n2. 共创 1 篇内容；\n3. 对接社团/就业办。\n\n"+
			"报名：〔链接占位〕\n\n——\n你收到这封邮件，是因为你在 NotetoOffer 勾选了实习提醒。\n"+
			"退订：{{unsubscribe_url}}",
		"template", 0.7, "g1-v1",
		`{"utm_source":"email","utm_medium":"email","utm_campaign":"demo_cmp_crew","utm_content":"variant_A"}`,
		"draft", "A", at(-1*24*time.Hour), at(-1*24*time.Hour)); err != nil {
		return err
	}

	/* 5. ops_tasks：1 条已完成的 assisted_publish（用于算 assisted 平均耗时）+ 1 条校园跟进。 */
	task1Payload := `{"content_id":"demo_cv_reddit","campaign_id":"demo_cmp_fall26","platform":"reddit",` +
		`"title":"在〔学校〕准备〔岗位〕实习时踩过的 3 个坑（长文，无推广）",` +
		`"body":"背景：〔学校/专业/年级〕……（完整正文见内容库）",` +
		`"utm":{"utm_source":"reddit","utm_medium":"social","utm_campaign":"demo_cmp_fall26","utm_content":"variant_A"},` +
		`"steps":["登录 reddit 账号（人工）","复制标题与正文","发布后回填 live URL"]}`
	task1Checklist := `["登录 reddit 账号（人工）","复制标题与正文","发布后回填 live URL"]`
	if err := exec(`INSERT OR IGNORE INTO ops_tasks(
		id, kind, title, why, campaign_id, platform, payload_json, checklist_json, due_at,
		priority, status, assignee, live_url, skip_reason, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?, '', ?,?)`,
		"demo_task_reddit", "assisted_publish",
		"把 Reddit 长文发到 r/cscareerquestions",
		"campaign demo_cmp_fall26 的 assisted publish：reddit 只能人工发布",
		"demo_cmp_fall26", "reddit", task1Payload, task1Checklist, at(-1*time.Hour),
		"high", "done", "demo-ops", "https://www.reddit.com/r/cscareerquestions/comments/demo1/",
		at(-2*time.Hour), now); err != nil {
		return err
	}
	if err := exec(`INSERT OR IGNORE INTO ops_tasks(
		id, kind, title, why, campaign_id, platform, payload_json, checklist_json, due_at,
		priority, status, assignee, live_url, skip_reason, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?, 'ready', '', '', '', ?,?)`,
		"demo_task_campus", "outreach_campus",
		"联系复旦大学职业发展中心确认 12 月工作坊档期",
		"campaign demo_cmp_crew 的校园合作推进；需人工电话/邮件确认",
		"demo_cmp_crew", "linkedin",
		`{"contact_id":"demo_ct_lin","campaign_id":"demo_cmp_crew","school":"复旦大学"}`,
		`["准备合作一页纸","确认对接人与时间","回填会议纪要/live URL"]`,
		at(48*time.Hour), "high", at(-24*time.Hour), at(-24*time.Hour)); err != nil {
		return err
	}
	for _, ev := range []struct{ id, taskID, actor, action, note, created string }{
		{"demo_evt_t1_create", "demo_task_reddit", "system", "create", "seed demo", at(-2 * time.Hour)},
		{"demo_evt_t1_claim", "demo_task_reddit", "demo-ops", "claim", "from ready", at(-115 * time.Minute)},
		{"demo_evt_t1_done", "demo_task_reddit", "demo-ops", "complete", "https://www.reddit.com/r/cscareerquestions/comments/demo1/", ts(now)},
		{"demo_evt_t2_create", "demo_task_campus", "system", "create", "seed demo", at(-24 * time.Hour)},
	} {
		if err := exec(`INSERT OR IGNORE INTO ops_task_events(id, task_id, actor, action, note, created_at)
			VALUES(?,?,?,?,?,?)`, ev.id, ev.taskID, ev.actor, ev.action, ev.note, ev.created); err != nil {
			return err
		}
	}

	/* 6. inbox threads：support（已自动回复）+ refund（高风险待人工）。 */
	if err := exec(`INSERT OR IGNORE INTO inbox_threads(
		id, channel, from_email, subject, intent, status, priority, sla_due_at, last_message_at, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		"demo_th_support", "email", "student01@example.edu", "怎么导出简历 PDF？",
		"support", "replied", "normal", at(20*time.Hour), at(-178*time.Minute), at(-3*time.Hour)); err != nil {
		return err
	}
	if err := exec(`INSERT OR IGNORE INTO inbox_threads(
		id, channel, from_email, subject, intent, status, priority, sla_due_at, last_message_at, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		"demo_th_refund", "email", "parent02@example.edu", "课程退款申请（第 2 次提交）",
		"refund", "open", "high", at(2*time.Hour), at(-1*time.Hour), at(-1*time.Hour)); err != nil {
		return err
	}
	for _, msg := range []struct {
		id, threadID, direction, body, sentBy string
		auto                                  int
		created                               string
	}{
		{"demo_msg_support_in", "demo_th_support", "in",
			"你好，我在手机上完成深挖后找不到导出简历 PDF 的入口，点了导出没有反应。", "", 0, at(-3 * time.Hour)},
		{"demo_msg_support_auto", "demo_th_support", "out",
			"你好：\n\n已收到你关于「怎么导出简历 PDF？」的问题。请先确认使用的是最新版本，并在 Wi-Fi 下重试导出；如仍失败，回复设备型号与截图。\n\n——\nNotetoOffer 支持团队",
			"auto", 1, at(-178 * time.Minute)},
		{"demo_msg_refund_in", "demo_th_refund", "in",
			"孩子买了课程但没有使用，现在申请退款，请尽快处理，否则我们会走法律途径。", "", 0, at(-1 * time.Hour)},
	} {
		if err := exec(`INSERT OR IGNORE INTO inbox_messages(id, thread_id, direction, body, draft, sent_by, auto, created_at)
			VALUES(?,?,?,?, '', ?,?,?)`,
			msg.id, msg.threadID, msg.direction, msg.body, msg.sentBy, msg.auto, msg.created); err != nil {
			return err
		}
	}

	/* 7. automation rules（默认频次上限 2；referral 更克制） */
	for _, r := range []struct {
		id, name, trigger, conditions, actions string
		freqCap                                int
		created                                string
	}{
		{"demo_rule_welcome", "新联系人欢迎邮件", "contact_created",
			`{"platform":"email"}`, `["email"]`, 2, at(-7 * 24 * time.Hour)},
		{"demo_rule_stalled", "Onboarding 24h 未完成跟进", "onboarding_stalled_24h",
			`{"platform":"email","min_hours":24}`, `["email"]`, 2, at(-7 * 24 * time.Hour)},
		{"demo_rule_referral", "Referral 成功致谢与跟进", "referral_success",
			`{"platform":"email"}`, `["task:relationship_followup"]`, 1, at(-7 * 24 * time.Hour)},
	} {
		if err := exec(`INSERT OR IGNORE INTO automation_rules(
			id, name, trigger_key, conditions_json, actions_json, freq_cap_week, enabled, created_at, updated_at)
			VALUES(?,?,?,?,?,?,1,?,?)`,
			r.id, r.name, r.trigger, r.conditions, r.actions, r.freqCap, r.created, r.created); err != nil {
			return err
		}
	}

	/* 8. attribution：邮件漏斗 + referral + 社媒点击。 */
	for _, a := range []struct {
		id, subjectID, kind, channel, campaign, utmSource, utmMedium, utmContent, referral, event, created string
	}{
		{"demo_attr_email_sent", "demo_ct_lin", "contact", "email", "demo_cmp_fall26", "email", "email", "variant_A", "", "email_sent", at(-5 * 24 * time.Hour)},
		{"demo_attr_email_open", "demo_ct_lin", "contact", "email", "demo_cmp_fall26", "email", "email", "variant_A", "", "email_opened", at(-4 * 24 * time.Hour)},
		{"demo_attr_email_click", "demo_ct_lin", "contact", "email", "demo_cmp_fall26", "email", "email", "variant_A", "", "email_clicked", at(-4 * 24 * time.Hour)},
		{"demo_attr_unsub", "demo_ct_he", "contact", "email", "demo_cmp_crew", "partner", "b2b", "school_list", "", "email_unsub", at(-1 * 24 * time.Hour)},
		{"demo_attr_ref_sent_1", "demo_ct_lin", "contact", "referral", "demo_cmp_fall26", "referral", "invite", "", "LIN-2026", "referral_sent", at(-3 * 24 * time.Hour)},
		{"demo_attr_ref_sent_2", "demo_ct_zhang", "contact", "referral", "demo_cmp_crew", "referral", "invite", "", "ZHANG-2026", "referral_sent", at(-3 * 24 * time.Hour)},
		{"demo_attr_ref_success", "demo_ct_wang", "contact", "referral", "demo_cmp_fall26", "referral", "invite", "", "LIN-2026", "referral_success", at(-2 * 24 * time.Hour)},
		{"demo_attr_marketing", "demo_ct_lin", "contact", "automation", "demo_cmp_fall26", "email", "", "welcome", "", "marketing_action", at(-5 * 24 * time.Hour)},
	} {
		if err := exec(`INSERT OR IGNORE INTO growth_attribution(
			id, subject_id, subject_kind, channel, campaign, utm_source, utm_medium, utm_content,
			referral_code, event, created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			a.id, a.subjectID, a.kind, a.channel, a.campaign, a.utmSource, a.utmMedium,
			a.utmContent, a.referral, a.event, a.created); err != nil {
			return err
		}
	}

	/* 9. 幂等标记（最后写，保证中途失败可安全重试） */
	if err := exec(`INSERT OR REPLACE INTO kv(key, value) VALUES(?,?)`, "growth_demo_v1", ts(now)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return internalErr("seed demo", err)
	}
	return nil
}
