package growthos

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

/* ---------- 测试脚手架：直接执行迁移 #37 的建表 SQL（不依赖 store 包） ---------- */

const testSchema = `
CREATE TABLE IF NOT EXISTS kv (
        key   TEXT PRIMARY KEY,
        value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS contacts (
        id               TEXT PRIMARY KEY,
        email            TEXT NOT NULL UNIQUE,
        name             TEXT NOT NULL DEFAULT '',
        campus           TEXT NOT NULL DEFAULT '',
        major            TEXT NOT NULL DEFAULT '',
        grad_year        INTEGER NOT NULL DEFAULT 0,
        org              TEXT NOT NULL DEFAULT '',
        role             TEXT NOT NULL DEFAULT '',
        consent_version  TEXT NOT NULL DEFAULT '',
        consent_scope    TEXT NOT NULL DEFAULT '',
        source           TEXT NOT NULL DEFAULT '',
        campaign_id      TEXT NOT NULL DEFAULT '',
        utm_source       TEXT NOT NULL DEFAULT '',
        utm_medium       TEXT NOT NULL DEFAULT '',
        utm_campaign     TEXT NOT NULL DEFAULT '',
        utm_content      TEXT NOT NULL DEFAULT '',
        segment          TEXT NOT NULL DEFAULT '',
        suppression      INTEGER NOT NULL DEFAULT 0,
        unsubscribed_at  TEXT NOT NULL DEFAULT '',
        created_at       TEXT NOT NULL,
        updated_at       TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS campaigns (
        id               TEXT PRIMARY KEY,
        name             TEXT NOT NULL,
        goal             TEXT NOT NULL DEFAULT '',
        audience         TEXT NOT NULL DEFAULT '',
        status           TEXT NOT NULL DEFAULT 'draft',
        channel_mix_json TEXT NOT NULL DEFAULT '[]',
        start_at         TEXT NOT NULL DEFAULT '',
        end_at           TEXT NOT NULL DEFAULT '',
        created_at       TEXT NOT NULL,
        updated_at       TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS content_variants (
        id               TEXT PRIMARY KEY,
        campaign_id      TEXT NOT NULL DEFAULT '',
        platform         TEXT NOT NULL DEFAULT 'x',
        title            TEXT NOT NULL DEFAULT '',
        body             TEXT NOT NULL DEFAULT '',
        model_name       TEXT NOT NULL DEFAULT '',
        temperature      REAL NOT NULL DEFAULT 0,
        prompt_version   TEXT NOT NULL DEFAULT '',
        risk_flags_json  TEXT NOT NULL DEFAULT '[]',
        utm_json         TEXT NOT NULL DEFAULT '{}',
        status           TEXT NOT NULL DEFAULT 'draft',
        variant_label    TEXT NOT NULL DEFAULT 'A',
        experiment_id    TEXT NOT NULL DEFAULT '',
        created_by       TEXT NOT NULL DEFAULT '',
        approved_by      TEXT NOT NULL DEFAULT '',
        approved_at      TEXT NOT NULL DEFAULT '',
        created_at       TEXT NOT NULL,
        updated_at       TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS social_accounts (
        id         TEXT PRIMARY KEY,
        platform   TEXT NOT NULL,
        handle     TEXT NOT NULL DEFAULT '',
        mode       TEXT NOT NULL DEFAULT 'assisted',
        status     TEXT NOT NULL DEFAULT 'active',
        created_at TEXT NOT NULL,
        username TEXT NOT NULL DEFAULT '', client_id TEXT NOT NULL DEFAULT '',
        client_secret_enc TEXT NOT NULL DEFAULT '', refresh_token_enc TEXT NOT NULL DEFAULT '',
        access_token_enc TEXT NOT NULL DEFAULT '', token_expires_at TEXT NOT NULL DEFAULT '',
        default_subreddit TEXT NOT NULL DEFAULT '', karma INTEGER NOT NULL DEFAULT 0,
        account_created_utc INTEGER NOT NULL DEFAULT 0, connected_at TEXT NOT NULL DEFAULT '',
        last_error TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS scheduled_posts (
        id              TEXT PRIMARY KEY,
        content_id      TEXT NOT NULL,
        platform        TEXT NOT NULL DEFAULT '',
        account_id      TEXT NOT NULL DEFAULT '',
        scheduled_at    TEXT NOT NULL DEFAULT '',
        status          TEXT NOT NULL DEFAULT 'scheduled',
        attempts        INTEGER NOT NULL DEFAULT 0,
        live_url        TEXT NOT NULL DEFAULT '',
        last_error      TEXT NOT NULL DEFAULT '',
        created_at      TEXT NOT NULL,
        updated_at      TEXT NOT NULL,
        subreddit TEXT NOT NULL DEFAULT '', live_checked_at TEXT NOT NULL DEFAULT '',
        removed_reason TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS post_attempts (
        id           TEXT PRIMARY KEY,
        post_id      TEXT NOT NULL,
        attempted_at TEXT NOT NULL,
        result       TEXT NOT NULL DEFAULT '',
        detail       TEXT NOT NULL DEFAULT '',
        live_url     TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS inbox_threads (
        id              TEXT PRIMARY KEY,
        channel         TEXT NOT NULL DEFAULT 'email',
        from_email      TEXT NOT NULL DEFAULT '',
        subject         TEXT NOT NULL DEFAULT '',
        intent          TEXT NOT NULL DEFAULT 'support',
        status          TEXT NOT NULL DEFAULT 'open',
        priority        TEXT NOT NULL DEFAULT 'normal',
        sla_due_at      TEXT NOT NULL DEFAULT '',
        last_message_at TEXT NOT NULL DEFAULT '',
        created_at      TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS inbox_messages (
        id         TEXT PRIMARY KEY,
        thread_id  TEXT NOT NULL,
        direction  TEXT NOT NULL DEFAULT 'in',
        body       TEXT NOT NULL DEFAULT '',
        draft      TEXT NOT NULL DEFAULT '',
        sent_by    TEXT NOT NULL DEFAULT '',
        auto       INTEGER NOT NULL DEFAULT 0,
        created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS automation_rules (
        id              TEXT PRIMARY KEY,
        name            TEXT NOT NULL,
        trigger_key     TEXT NOT NULL,
        conditions_json TEXT NOT NULL DEFAULT '{}',
        actions_json    TEXT NOT NULL DEFAULT '[]',
        freq_cap_week   INTEGER NOT NULL DEFAULT 2,
        enabled         INTEGER NOT NULL DEFAULT 0,
        created_at      TEXT NOT NULL,
        updated_at      TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS ops_tasks (
        id             TEXT PRIMARY KEY,
        kind           TEXT NOT NULL,
        title          TEXT NOT NULL,
        why            TEXT NOT NULL DEFAULT '',
        campaign_id    TEXT NOT NULL DEFAULT '',
        platform       TEXT NOT NULL DEFAULT '',
        payload_json   TEXT NOT NULL DEFAULT '{}',
        checklist_json TEXT NOT NULL DEFAULT '[]',
        due_at         TEXT NOT NULL DEFAULT '',
        priority       TEXT NOT NULL DEFAULT 'normal',
        status         TEXT NOT NULL DEFAULT 'backlog',
        assignee       TEXT NOT NULL DEFAULT '',
        live_url       TEXT NOT NULL DEFAULT '',
        skip_reason    TEXT NOT NULL DEFAULT '',
        created_at     TEXT NOT NULL,
        updated_at     TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS ops_task_events (
        id         TEXT PRIMARY KEY,
        task_id    TEXT NOT NULL,
        actor      TEXT NOT NULL DEFAULT '',
        action     TEXT NOT NULL,
        note       TEXT NOT NULL DEFAULT '',
        created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS growth_attribution (
        id            TEXT PRIMARY KEY,
        subject_id    TEXT NOT NULL,
        subject_kind  TEXT NOT NULL DEFAULT 'contact',
        channel       TEXT NOT NULL DEFAULT '',
        campaign      TEXT NOT NULL DEFAULT '',
        utm_source    TEXT NOT NULL DEFAULT '',
        utm_medium    TEXT NOT NULL DEFAULT '',
        utm_content   TEXT NOT NULL DEFAULT '',
        referral_code TEXT NOT NULL DEFAULT '',
        event         TEXT NOT NULL DEFAULT 'visit',
        created_at    TEXT NOT NULL
);
`

type testClock struct {
	t time.Time
}

func (c *testClock) Now() time.Time          { return c.t }
func (c *testClock) Advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestService(t *testing.T) (*Service, *testClock) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "growthos.db")
	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(testSchema); err != nil {
		db.Close()
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	clk := &testClock{t: time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)}
	svc := New(db, nil)
	svc.Now = clk.Now
	return svc, clk
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望错误码 %s，实际 nil", code)
	}
	got, msg, ok := AsErr(err)
	if !ok {
		t.Fatalf("期望 CodedError %s，实际 %v", code, err)
	}
	if got != code {
		t.Fatalf("期望错误码 %s，实际 %s（%s）", code, got, msg)
	}
}

func mustNoErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

/* ---------- 1. 联系人 upsert / 校验 ---------- */

func TestCreateContactUpsertAndValidation(t *testing.T) {
	svc, _ := newTestService(t)

	c1, err := svc.CreateContact(ContactInput{
		Email: "  Lin.YuXin@Example.EDU ", Name: "林雨欣", Campus: "复旦大学",
		Major: "金融", GradYear: 2027, Source: "opt_in", Segment: "internship_2026",
		ConsentVersion: "2026-09-v1", ConsentScope: "marketing_email",
	})
	mustNoErr(t, err)
	if c1.Email != "lin.yuxin@example.edu" {
		t.Fatalf("邮箱未规范化: %q", c1.Email)
	}
	if c1.Suppression {
		t.Fatal("新联系人不应被抑制")
	}

	// 同邮箱第二次写入：ID 不变、非空字段更新、联系人总数仍为 1。
	c2, err := svc.CreateContact(ContactInput{
		Email: "LIN.YUXIN@example.edu", Name: "林雨欣（更新）", Campus: "复旦大学",
		Major: "金融科技", GradYear: 2027, Segment: "campus_crew",
	})
	mustNoErr(t, err)
	if c2.ID != c1.ID {
		t.Fatalf("upsert 应复用 ID：%s != %s", c2.ID, c1.ID)
	}
	if c2.Name != "林雨欣（更新）" || c2.Major != "金融科技" || c2.UTMSegmentTag != "campus_crew" {
		t.Fatalf("upsert 未更新字段: %+v", c2)
	}
	count, err := svc.CountContacts("")
	mustNoErr(t, err)
	if count != 1 {
		t.Fatalf("upsert 后联系人数量应为 1，实际 %d", count)
	}
	list, err := svc.ListContacts("campus_crew", 10)
	mustNoErr(t, err)
	if len(list) != 1 {
		t.Fatalf("分群过滤失败，期望 1，实际 %d", len(list))
	}

	_, err = svc.CreateContact(ContactInput{Email: "not-an-email"})
	wantCode(t, err, "BAD_REQUEST")
}

/* ---------- 2. 退订后自动化被拒 ---------- */

func TestUnsubscribeBlocksAutomation(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	c, err := svc.CreateContact(ContactInput{Email: "a@example.com", Name: "A", Campus: "复旦"})
	mustNoErr(t, err)
	_, err = svc.CreateRule("欢迎邮件", "contact_created",
		map[string]any{"platform": "email"}, []string{"email"}, 2, true)
	mustNoErr(t, err)

	n, err := svc.Trigger(ctx, "contact_created", c.ID)
	mustNoErr(t, err)
	if n != 1 {
		t.Fatalf("首次触发应执行 1 个 action，实际 %d", n)
	}
	tasks, err := svc.ListTasks("")
	mustNoErr(t, err)
	if len(tasks) != 1 || tasks[0].Kind != "assisted_publish" || tasks[0].Platform != "email" {
		t.Fatalf("welcome 应生成 email assisted_publish 任务: %+v", tasks)
	}

	mustNoErr(t, svc.Unsubscribe(c.Email, "user request"))
	updated, err := svc.getContact(c.ID)
	mustNoErr(t, err)
	if !updated.Suppression || updated.UnsubscribedAt == "" {
		t.Fatalf("退订未落库: %+v", updated)
	}

	if _, err := svc.Trigger(ctx, "contact_created", c.ID); err == nil {
		t.Fatal("退订后 Trigger 应被拒")
	} else {
		wantCode(t, err, "COMPLIANCE_BLOCKED")
	}
	// 按 email 触发同样被拒。
	if _, err := svc.Trigger(ctx, "contact_created", strings.ToUpper(c.Email)); err == nil {
		t.Fatal("退订后按 email Trigger 应被拒")
	} else {
		wantCode(t, err, "COMPLIANCE_BLOCKED")
	}
	// 退订幂等：重复调用不报错。
	mustNoErr(t, svc.Unsubscribe(c.Email, "again"))
}

/* ---------- 3. 内容 compliance lint → pending ---------- */

func TestContentLintSetsPending(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	bad, err := svc.GenerateContent(ctx, ContentBrief{
		Platform: "x", Goal: "拉新", Audience: "2027 届", Brief: "保证拿到 offer 的捷径", Variants: 2,
	})
	mustNoErr(t, err)
	if len(bad) != 2 {
		t.Fatalf("期望 2 个版本，实际 %d", len(bad))
	}
	for _, v := range bad {
		if v.Status != "pending" {
			t.Fatalf("违规内容应为 pending，实际 %s", v.Status)
		}
		found := false
		for _, f := range v.RiskFlags {
			if strings.HasPrefix(f, "forbidden_claim:") {
				found = true
			}
		}
		if !found {
			t.Fatalf("缺少 forbidden_claim risk flag: %+v", v.RiskFlags)
		}
	}
	pending, err := svc.ListContent("", "pending")
	mustNoErr(t, err)
	if len(pending) != 2 {
		t.Fatalf("pending 列表应为 2，实际 %d", len(pending))
	}

	clean, err := svc.GenerateContent(ctx, ContentBrief{
		Platform: "reddit", Goal: "分享", Audience: "同学", Brief: "实习时间线", Variants: 1,
	})
	mustNoErr(t, err)
	if clean[0].Status != "draft" || len(clean[0].RiskFlags) != 0 {
		t.Fatalf("干净内容应为 draft 且无 flag: %+v", clean[0])
	}
	if !strings.Contains(clean[0].Body, "无推广") {
		t.Fatalf("reddit 模板应强调无硬广: %s", clean[0].Body)
	}

	email, err := svc.GenerateContent(ctx, ContentBrief{Platform: "email", Brief: "实习提醒", Variants: 1})
	mustNoErr(t, err)
	if !strings.Contains(email[0].Body, "退订") || email[0].Status != "draft" {
		t.Fatalf("email 模板必须含退订说明且无 flag: %+v", email[0])
	}

	flags := lintContent("email", "主题", "这是一封没有退订入口的邮件")
	foundMissing := false
	for _, f := range flags {
		if f == "missing_unsubscribe" {
			foundMissing = true
		}
	}
	if !foundMissing {
		t.Fatalf("email 缺退订应标 missing_unsubscribe: %+v", flags)
	}
}

func TestContentApproveReject(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	vs, err := svc.GenerateContent(ctx, ContentBrief{Platform: "x", Brief: "时间线", Variants: 1})
	mustNoErr(t, err)
	id := vs[0].ID

	approved, err := svc.ApproveContent(id, "ops")
	mustNoErr(t, err)
	if approved.Status != "approved" || approved.ApprovedBy != "ops" || approved.ApprovedAt == "" {
		t.Fatalf("审批字段缺失: %+v", approved)
	}

	vs2, err := svc.GenerateContent(ctx, ContentBrief{Platform: "x", Brief: "简历", Variants: 1})
	mustNoErr(t, err)
	_, err = svc.RejectContent(vs2[0].ID, "ops", "")
	wantCode(t, err, "BAD_REQUEST")
	rejected, err := svc.RejectContent(vs2[0].ID, "ops", "承诺过强")
	mustNoErr(t, err)
	if rejected.Status != "rejected" {
		t.Fatalf("驳回后状态应为 rejected: %+v", rejected)
	}
	joined := strings.Join(rejected.RiskFlags, ",")
	if !strings.Contains(joined, "reject_reason:承诺过强") {
		t.Fatalf("驳回原因应写入 risk_flags: %+v", rejected.RiskFlags)
	}
}

/* ---------- 4. 排期 / 直发 / assisted ---------- */

func TestSchedulePublishDirectAndAssisted(t *testing.T) {
	svc, clk := newTestService(t)
	ctx := context.Background()

	cmp, err := svc.CreateCampaign(CampaignInput{Name: "秋招", Goal: "g", Audience: "a", ChannelMix: []string{"x", "reddit"}})
	mustNoErr(t, err)

	x, err := svc.GenerateContent(ctx, ContentBrief{CampaignID: cmp.ID, Platform: "x", Brief: "时间线", Variants: 1})
	mustNoErr(t, err)
	red, err := svc.GenerateContent(ctx, ContentBrief{CampaignID: cmp.ID, Platform: "reddit", Brief: "长文", Variants: 1})
	mustNoErr(t, err)

	// 排期只是计划：draft 可排期；但发布口必须过人工审批。
	xPost, err := svc.Schedule(x[0].ID, "x", ts(clk.t.Add(time.Hour)))
	mustNoErr(t, err)
	redPost, err := svc.Schedule(red[0].ID, "reddit", ts(clk.t.Add(2*time.Hour)))
	mustNoErr(t, err)
	_, err = svc.PublishPost(ctx, xPost.ID)
	wantCode(t, err, "COMPLIANCE_BLOCKED")
	_, err = svc.PublishPost(ctx, redPost.ID)
	wantCode(t, err, "COMPLIANCE_BLOCKED")

	_, err = svc.ApproveContent(x[0].ID, "ops")
	mustNoErr(t, err)
	_, err = svc.ApproveContent(red[0].ID, "ops")
	mustNoErr(t, err)

	due, err := svc.DuePosts(clk.t.Add(3*time.Hour), 10)
	mustNoErr(t, err)
	if len(due) != 2 {
		t.Fatalf("到期排期应为 2，实际 %d", len(due))
	}

	// v7.0：没有 X OAuth token 时不再伪造 live URL —— 必须降级 assisted。
	xPub, err := svc.PublishPost(ctx, xPost.ID)
	mustNoErr(t, err)
	if xPub.Status != "assisted_pending" || xPub.LiveURL != "" {
		t.Fatalf("无凭证的 x 发布应降级 assisted（不得伪造 URL）: %+v", xPub)
	}

	// 内容审批后又被驳回：发布必须被合规门禁拦住。
	beforeTasks, _ := svc.ListTasks("")
	redPub, err := svc.PublishPost(ctx, redPost.ID)
	mustNoErr(t, err)
	if redPub.Status != "assisted_pending" || redPub.LiveURL != "" {
		t.Fatalf("assisted 平台不应自动发布: %+v", redPub)
	}
	afterTasks, _ := svc.ListTasks("")
	if len(afterTasks) < len(beforeTasks)+1 {
		t.Fatalf("assisted 发布应新增人工任务: before=%d after=%d", len(beforeTasks), len(afterTasks))
	}
	var task *Task
	for i := range afterTasks {
		if afterTasks[i].Kind == "assisted_publish" && strings.EqualFold(afterTasks[i].Platform, "reddit") {
			if pid, _ := afterTasks[i].Payload["post_id"].(string); pid == redPost.ID {
				task = &afterTasks[i]
			}
		}
	}
	if task == nil {
		t.Fatalf("未找到 reddit assisted 任务: %+v", afterTasks)
	}
	if len(task.Checklist) == 0 || task.Payload["title"] == nil || task.Payload["body"] == nil || task.Payload["utm"] == nil {
		t.Fatalf("assisted 任务 payload/checklist 不完整: %+v", task)
	}

	var attempts int
	mustNoErr(t, svc.DB.QueryRow(`SELECT COUNT(*) FROM post_attempts WHERE post_id=?`, redPost.ID).Scan(&attempts))
	if attempts != 3 { // scheduled + blocked（未审批） + assisted_queued
		t.Fatalf("assisted 发布审计应为 3 条，实际 %d", attempts)
	}

	// 人工完成并回填 live URL → post 同步 published。
	done, err := svc.CompleteTask(task.ID, "ops", "https://www.reddit.com/r/test/comments/abc/")
	mustNoErr(t, err)
	if done.Status != "done" || done.LiveURL == "" {
		t.Fatalf("任务完成异常: %+v", done)
	}
	postAfter, err := svc.getPost(redPost.ID)
	mustNoErr(t, err)
	if postAfter.Status != "published" || postAfter.LiveURL != done.LiveURL {
		t.Fatalf("完成 assisted 任务应回填 post live_url: %+v", postAfter)
	}

	// 已审批内容被驳回后再发布 → COMPLIANCE_BLOCKED。
	late, err := svc.GenerateContent(ctx, ContentBrief{Platform: "x", Brief: "复盘", Variants: 1})
	mustNoErr(t, err)
	_, err = svc.ApproveContent(late[0].ID, "ops")
	mustNoErr(t, err)
	latePost, err := svc.Schedule(late[0].ID, "x", ts(clk.t.Add(3*time.Hour)))
	mustNoErr(t, err)
	_, err = svc.RejectContent(late[0].ID, "ops", "口径变化")
	mustNoErr(t, err)
	_, err = svc.PublishPost(ctx, latePost.ID)
	wantCode(t, err, "COMPLIANCE_BLOCKED")
}

/* ---------- 5. 任务 complete / skip / snooze 约束 ---------- */

func TestTaskLifecycleAndAudit(t *testing.T) {
	svc, clk := newTestService(t)

	t1, err := svc.CreateTask(TaskInput{
		Kind: "assisted_publish", Title: "发布 reddit", Platform: "reddit",
		DueAt: ts(clk.t.Add(time.Hour)), Priority: "high",
		Payload: map[string]any{"post_id": "missing-post"}, Checklist: []string{"复制素材"},
	})
	mustNoErr(t, err)
	if t1.Status != "backlog" {
		t.Fatalf("新任务状态应为 backlog: %s", t1.Status)
	}
	claimed, err := svc.ClaimTask(t1.ID, "ops")
	mustNoErr(t, err)
	if claimed.Status != "claimed" || claimed.Assignee != "ops" {
		t.Fatalf("认领失败: %+v", claimed)
	}
	if again, err := svc.ClaimTask(t1.ID, "ops"); err != nil || again.Status != "claimed" {
		t.Fatalf("同 actor 重复认领应幂等: %+v %v", again, err)
	}
	_, err = svc.ClaimTask(t1.ID, "other")
	wantCode(t, err, "BAD_REQUEST")

	done, err := svc.CompleteTask(t1.ID, "ops", "https://example.com/live")
	mustNoErr(t, err)
	if done.Status != "done" || done.LiveURL != "https://example.com/live" {
		t.Fatalf("完成任务异常: %+v", done)
	}
	events, err := svc.TaskEvents(t1.ID)
	mustNoErr(t, err)
	if len(events) < 3 { // create + claim + complete
		t.Fatalf("任务审计事件不足: %+v", events)
	}
	last := events[len(events)-1]
	if last["action"] != "complete" || last["note"] != "https://example.com/live" {
		t.Fatalf("complete 事件异常: %+v", last)
	}

	// 不回填 live URL：允许完成，但必须显式标记 unverified。
	t2, err := svc.CreateTask(TaskInput{Kind: "outreach_campus", Title: "联系学校"})
	mustNoErr(t, err)
	done2, err := svc.CompleteTask(t2.ID, "ops", "")
	mustNoErr(t, err)
	if done2.Status != "done" || done2.LiveURL != "" {
		t.Fatalf("未验证完成状态异常: %+v", done2)
	}
	ev2, err := svc.TaskEvents(t2.ID)
	mustNoErr(t, err)
	if len(ev2) == 0 || ev2[len(ev2)-1]["note"] != "unverified" {
		t.Fatalf("未回填 URL 的事件 note 应为 unverified: %+v", ev2)
	}

	// skip 必须填原因。
	t3, err := svc.CreateTask(TaskInput{Kind: "review_ugc", Title: "审核 UGC"})
	mustNoErr(t, err)
	_, err = svc.SkipTask(t3.ID, "ops", "  ")
	wantCode(t, err, "BAD_REQUEST")
	skipped, err := svc.SkipTask(t3.ID, "ops", "内容已过期")
	mustNoErr(t, err)
	if skipped.Status != "skipped" || skipped.SkipReason != "内容已过期" {
		t.Fatalf("跳过失败: %+v", skipped)
	}

	// snooze 必须给合法时间。
	t4, err := svc.CreateTask(TaskInput{Kind: "relationship_followup", Title: "下周跟进"})
	mustNoErr(t, err)
	_, err = svc.SnoozeTask(t4.ID, "ops", "not-a-time")
	wantCode(t, err, "BAD_REQUEST")
	snoozed, err := svc.SnoozeTask(t4.ID, "ops", ts(clk.t.Add(48*time.Hour)))
	mustNoErr(t, err)
	if snoozed.Status != "snoozed" || snoozed.DueAt != ts(clk.t.Add(48*time.Hour)) {
		t.Fatalf("snooze 失败: %+v", snoozed)
	}
}

/* ---------- 6. 每周频次上限 + 24h 去重 ---------- */

func TestWeeklyFrequencyCap(t *testing.T) {
	svc, clk := newTestService(t)
	ctx := context.Background()

	c, err := svc.CreateContact(ContactInput{Email: "cap@example.com", Name: "Cap"})
	mustNoErr(t, err)
	_, err = svc.CreateRule("欢迎", "contact_created", map[string]any{"platform": "email"}, []string{"email"}, 2, true)
	mustNoErr(t, err)

	n, err := svc.Trigger(ctx, "contact_created", c.ID)
	mustNoErr(t, err)
	if n != 1 {
		t.Fatalf("第 1 次触发应为 1，实际 %d", n)
	}
	// 24h 内同 rule+subject 去重（静默跳过）。
	n, err = svc.Trigger(ctx, "contact_created", c.ID)
	mustNoErr(t, err)
	if n != 0 {
		t.Fatalf("24h 内重复触发应跳过，实际 %d", n)
	}

	clk.Advance(25 * time.Hour)
	n, err = svc.Trigger(ctx, "contact_created", c.ID)
	mustNoErr(t, err)
	if n != 1 {
		t.Fatalf("第 2 次触发应为 1，实际 %d", n)
	}

	clk.Advance(25 * time.Hour)
	n, err = svc.Trigger(ctx, "contact_created", c.ID)
	wantCode(t, err, "COMPLIANCE_BLOCKED")
	if n != 0 {
		t.Fatalf("超限触发应返回 0，实际 %d", n)
	}

	var actions int
	mustNoErr(t, svc.DB.QueryRow(`SELECT COUNT(*) FROM growth_attribution
		WHERE subject_id=? AND event='marketing_action'`, c.ID).Scan(&actions))
	if actions != 2 {
		t.Fatalf("营销动作应计数 2（上限），实际 %d", actions)
	}
}

/* ---------- 7. Inbox 意图 / 高风险不自动回 ---------- */

func TestInboxIntentAndAutoReplyGuard(t *testing.T) {
	svc, _ := newTestService(t)
	ctx := context.Background()

	for _, tc := range []struct{ text, want string }{
		{"申请退款，请尽快处理", "refund"},
		{"已委托律师发律师函", "legal"},
		{"想了解套餐价格与报价", "sales"},
		{"校园社团合作怎么申请", "school"},
		{"媒体采访邀请", "press"},
		{"代发 SEO 推广服务", "spam"},
		{"导出 PDF 失败，怎么解决", "support"},
	} {
		if got := classifyIntent(tc.text); got != tc.want {
			t.Fatalf("classifyIntent(%q)=%s, want %s", tc.text, got, tc.want)
		}
	}

	refund, err := svc.CreateThread(ThreadInput{
		Channel: "email", FromEmail: "parent@example.com", Subject: "课程退款申请", Body: "请尽快退款",
	})
	mustNoErr(t, err)
	if refund.Intent != "refund" || refund.Priority != "high" || refund.SLADueAt == "" {
		t.Fatalf("退款线程分类/SLA 异常: %+v", refund)
	}
	_, err = svc.AutoReply(ctx, refund.ID)
	wantCode(t, err, "COMPLIANCE_BLOCKED")
	_, err = svc.Reply(refund.ID, "已转人工", "")
	wantCode(t, err, "COMPLIANCE_BLOCKED")
	replied, err := svc.Reply(refund.ID, "已转交客服核查，本邮件不构成退款承诺", "ops")
	mustNoErr(t, err)
	if replied.Status != "replied" {
		t.Fatalf("人工回复后状态应为 replied: %+v", replied)
	}
	last := replied.Messages[len(replied.Messages)-1]
	if last.Direction != "out" || last.SentBy != "ops" || last.Auto {
		t.Fatalf("人工回复消息标记异常: %+v", last)
	}

	support, err := svc.CreateThread(ThreadInput{
		Channel: "email", FromEmail: "student@example.com", Subject: "导出简历 PDF 失败", Body: "点导出没有反应",
	})
	mustNoErr(t, err)
	if support.Intent != "support" {
		t.Fatalf("support 意图识别失败: %s", support.Intent)
	}
	draft, err := svc.DraftReply(ctx, support.ID)
	mustNoErr(t, err)
	if strings.TrimSpace(draft) == "" {
		t.Fatal("DraftReply 不应返回空串")
	}
	supportDetail, err := svc.GetThread(support.ID)
	mustNoErr(t, err)
	hasDraft := false
	for _, m := range supportDetail.Messages {
		if m.Direction == "draft" && m.Draft != "" {
			hasDraft = true
		}
	}
	if !hasDraft {
		t.Fatal("DraftReply 应写 direction=draft 的 inbox_messages")
	}

	autoThread, err := svc.AutoReply(ctx, support.ID)
	mustNoErr(t, err)
	if autoThread.Status != "replied" {
		t.Fatalf("自动回复后状态应为 replied: %+v", autoThread)
	}
	autoCount := 0
	for _, m := range autoThread.Messages {
		if m.Direction == "out" && m.Auto {
			autoCount++
		}
	}
	if autoCount != 1 {
		t.Fatalf("自动回复消息数应为 1，实际 %d", autoCount)
	}
	// 幂等：再次 AutoReply 不重复发送。
	again, err := svc.AutoReply(ctx, support.ID)
	mustNoErr(t, err)
	countAgain := 0
	for _, m := range again.Messages {
		if m.Direction == "out" && m.Auto {
			countAgain++
		}
	}
	if countAgain != 1 {
		t.Fatalf("重复 AutoReply 不应新增自动消息，实际 %d", countAgain)
	}

	sales, err := svc.CreateThread(ThreadInput{Channel: "email", FromEmail: "buyer@example.com", Subject: "价格咨询", Body: "套餐多少钱"})
	mustNoErr(t, err)
	if sales.Intent != "sales" {
		t.Fatalf("sales 意图识别失败: %s", sales.Intent)
	}
	_, err = svc.AutoReply(ctx, sales.ID)
	wantCode(t, err, "COMPLIANCE_BLOCKED")
}

/* ---------- 8. SeedDemo 幂等 + Analytics 口径 ---------- */

func TestSeedDemoIdempotentAndAnalytics(t *testing.T) {
	svc, _ := newTestService(t)

	mustNoErr(t, svc.SeedDemo())
	mustNoErr(t, svc.SeedDemo()) // 幂等

	count := func(q string) int {
		var n int
		mustNoErr(t, svc.DB.QueryRow(q).Scan(&n))
		return n
	}
	if n := count(`SELECT COUNT(*) FROM campaigns`); n != 2 {
		t.Fatalf("campaigns 应为 2，实际 %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM contacts`); n != 6 {
		t.Fatalf("contacts 应为 6，实际 %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM content_variants`); n != 3 {
		t.Fatalf("content 应为 3，实际 %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM automation_rules`); n != 3 {
		t.Fatalf("rules 应为 3，实际 %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM inbox_threads`); n != 2 {
		t.Fatalf("threads 应为 2，实际 %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM ops_tasks`); n != 2 {
		t.Fatalf("tasks 应为 2，实际 %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM content_variants WHERE platform='reddit'`); n != 1 {
		t.Fatalf("seed 应含 assisted 平台（reddit）内容，实际 %d", n)
	}

	a, err := svc.Analytics()
	mustNoErr(t, err)
	if a.Contacts != 6 || a.NewContacts7d != 6 {
		t.Fatalf("Contacts/NewContacts7d 口径错误: %+v", a)
	}
	if a.EmailSent != 1 || a.EmailOpened != 1 || a.EmailClicked != 1 || a.EmailUnsub != 1 {
		t.Fatalf("邮件漏斗计数错误: %+v", a)
	}
	if a.ReferralK != 0.5 {
		t.Fatalf("ReferralK 应为 0.5（1 成功 / 2 推荐人），实际 %v", a.ReferralK)
	}
	if a.TasksDone != 1 || a.TasksOpen != 1 {
		t.Fatalf("任务计数错误: %+v", a)
	}
	if a.InboxOpen != 1 || a.AutoResolved != 1 {
		t.Fatalf("inbox 计数错误: %+v", a)
	}
	if a.AssistedAvgMinutes < 119 || a.AssistedAvgMinutes > 121 {
		t.Fatalf("assisted 平均耗时应约 120 分钟，实际 %v", a.AssistedAvgMinutes)
	}
	if a.ByChannel["opt_in"] != 2 || a.ByChannel["referral"] != 2 ||
		a.ByChannel["campus_qr"] != 1 || a.ByChannel["partner"] != 1 {
		t.Fatalf("ByChannel 口径错误: %+v", a.ByChannel)
	}

	// 再次 seed 后指标不翻倍。
	mustNoErr(t, svc.SeedDemo())
	a2, err := svc.Analytics()
	mustNoErr(t, err)
	if a2.Contacts != 6 || a2.EmailSent != 1 || a2.TasksDone != 1 {
		t.Fatalf("seed 非幂等，指标翻倍: %+v", a2)
	}
}

/* ---------- 9. 离线模板：LLM=nil 必须 3 条，reddit 无硬广承诺 ---------- */

func TestGenerateContentOfflineTemplates(t *testing.T) {
	svc, _ := newTestService(t)
	if svc.LLM != nil {
		t.Fatal("测试脚手架应使用 LLM=nil 的离线模式")
	}
	ctx := context.Background()

	x, err := svc.GenerateContent(ctx, ContentBrief{
		Platform: "x", Goal: "带来 opt-in", Audience: "2027 届", Brief: "实习时间线",
	})
	mustNoErr(t, err)
	if len(x) != 3 {
		t.Fatalf("LLM=nil 时 X 平台必须返回 3 条模板变体，实际 %d", len(x))
	}
	for _, v := range x {
		if v.ModelName != "template" || v.Status != "draft" {
			t.Fatalf("离线模板标记异常: %+v", v)
		}
	}

	reddit, err := svc.GenerateContent(ctx, ContentBrief{
		Platform: "reddit", Goal: "分享经验", Audience: "同学", Brief: "实习踩坑复盘",
	})
	mustNoErr(t, err)
	if len(reddit) != 3 {
		t.Fatalf("LLM=nil 时 reddit 必须返回 3 条模板变体，实际 %d", len(reddit))
	}
	banned := []string{"保证", "保offer", "保 offer", "包就业", "一定能拿", "内推保过"}
	for _, v := range reddit {
		if v.Status != "draft" {
			t.Fatalf("reddit 干净模板不应 pending: %+v", v)
		}
		if !strings.Contains(v.Body, "无推广") {
			t.Fatalf("reddit 模板应显式声明无推广: %s", v.Body)
		}
		for _, w := range banned {
			if strings.Contains(v.Body, w) || strings.Contains(v.Title, w) {
				t.Fatalf("reddit 模板含硬广承诺词 %q: %s", w, v.Body)
			}
		}
	}
}

/* ---------- 10. 对外结构体必须 snake_case JSON ---------- */

func TestJSONTagsSnakeCase(t *testing.T) {
	samples := []any{
		Contact{GradYear: 2027, Suppression: true, UTMSegmentTag: "seg"},
		Campaign{ChannelMix: []string{"x"}},
		ContentVariant{RiskFlags: []string{}, UTM: map[string]string{}},
		ScheduledPost{LiveURL: "u"},
		Task{Payload: map[string]any{}, Checklist: []string{}},
		Thread{Messages: []ThreadMessage{{Auto: true}}},
		Rule{Conditions: map[string]any{}},
		Analytics{ByChannel: map[string]int{}},
		ContactInput{GradYear: 2027},
		CampaignInput{ChannelMix: []string{}},
		ContentBrief{PromptVersion: "v1"},
		TaskInput{DueAt: "2026-11-10T09:00:00Z"},
		ThreadInput{FromEmail: "a@example.com"},
	}
	for _, sample := range samples {
		raw, err := json.Marshal(sample)
		if err != nil {
			t.Fatalf("marshal %T: %v", sample, err)
		}
		out := string(raw)
		for _, bad := range []string{"GradYear", "UTMSegmentTag", "LiveURL", "FromEmail",
			"PromptVersion", "FreqCapWeek", "ChannelMix", "NewContacts7d", "ReferralK", "AssistedAvgMinutes"} {
			if strings.Contains(out, bad) {
				t.Fatalf("%T 输出仍是 PascalCase（%s）：%s", sample, bad, out)
			}
		}
	}
	raw, _ := json.Marshal(Analytics{})
	for _, key := range []string{`"contacts"`, `"new_contacts_7d"`, `"by_channel"`, `"email_sent"`,
		`"referral_k"`, `"tasks_open"`, `"assisted_avg_minutes"`, `"inbox_open"`, `"auto_resolved"`} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("Analytics 缺少 JSON key %s：%s", key, raw)
		}
	}
}
