package ledger

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

func newTestService(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return New(st.DB), st
}

func addAccount(t *testing.T, svc *Service, id string) {
	t.Helper()
	now := "2026-11-16T00:00:00Z"
	if _, err := svc.DB.Exec(`INSERT INTO accounts(id,email,pass_hash,display_name,banned,created_at,updated_at)
		VALUES(?,?, '', 'test', 0, ?, ?)`, id, id+"@test.local", now, now); err != nil {
		t.Fatal(err)
	}
}

func addCapture(t *testing.T, svc *Service, accountID, id, date, text, tags, origin string) {
	t.Helper()
	if _, err := svc.DB.Exec(`INSERT INTO work_events(id,account_id,occurred_at,captured_at,transcript_text,tags,
		student_tags_json,evidence_json,sensitive_level,dedup_hash,status,origin,created_at)
		VALUES(?,?,?,?,?, '[]', ?, '{}', 'normal', ?, 'active', ?, ?)`,
		id, accountID, date, date, text, tags, id+"-dedup", origin, date); err != nil {
		t.Fatal(err)
	}
}

func countRows(t *testing.T, svc *Service, table string) int {
	t.Helper()
	var n int
	if err := svc.DB.QueryRow(`SELECT COUNT(1) FROM ` + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

// TestEpisodesCRUDAndOwnership 覆盖 episodes 创建/列表/详情/更新/归档 + 归属校验。
func TestEpisodesCRUDAndOwnership(t *testing.T) {
	svc, _ := newTestService(t)
	addAccount(t, svc, "acct_a")
	addAccount(t, svc, "acct_b")
	for i := 1; i <= 3; i++ {
		addCapture(t, svc, "acct_a", fmt.Sprintf("we_a%d", i), fmt.Sprintf("2026-11-0%d", i), fmt.Sprintf("evidence %d", i), `["backend"]`, "capture")
	}
	addCapture(t, svc, "acct_b", "we_b1", "2026-11-05", "b evidence", `["x"]`, "brag")

	ep, err := svc.CreateEpisode("acct_a", EpisodeInput{Title: "Billing migration", Kind: "project", Org: "Acme",
		Role: "Lead", StartedAt: "2026-01-01", EndedAt: "2026-06-30", CaptureIDs: &[]string{"we_a1", "we_a2"}})
	if err != nil {
		t.Fatalf("CreateEpisode: %v", err)
	}
	if ep.CaptureCount != 2 || ep.Status != "active" {
		t.Fatalf("episode 创建不对: %+v", ep)
	}
	caps, err := svc.EpisodeCaptures("acct_a", ep.ID)
	if err != nil || len(caps) != 2 {
		t.Fatalf("EpisodeCaptures: n=%d err=%v", len(caps), err)
	}

	// 更新：换标题 + 证据归属整体替换
	ep2, err := svc.UpdateEpisode("acct_a", ep.ID, EpisodeInput{Title: "Billing platform migration", CaptureIDs: &[]string{"we_a3"}})
	if err != nil {
		t.Fatalf("UpdateEpisode: %v", err)
	}
	if ep2.Title != "Billing platform migration" || ep2.CaptureCount != 1 {
		t.Fatalf("更新结果不对: %+v", ep2)
	}
	// we_a1 的 episode_id 被清空
	var eid string
	_ = svc.DB.QueryRow(`SELECT episode_id FROM work_events WHERE id='we_a1'`).Scan(&eid)
	if eid != "" {
		t.Fatalf("移出 episode 的证据应清空归属，实际 %q", eid)
	}

	// 列表 + 状态过滤
	list, err := svc.ListEpisodes("acct_a", "active")
	if err != nil || len(list) != 1 {
		t.Fatalf("ListEpisodes: n=%d err=%v", len(list), err)
	}
	// 跨账号：读不到、改不了
	if _, err := svc.GetEpisode("acct_b", ep.ID); err == nil {
		t.Fatalf("跨账号读取 episode 应失败")
	}
	if err := svc.ArchiveEpisode("acct_b", ep.ID); err == nil {
		t.Fatalf("跨账号归档应失败")
	}
	// 引用别人的 capture → 422
	if _, err := svc.CreateEpisode("acct_a", EpisodeInput{Title: "x", CaptureIDs: &[]string{"we_b1"}}); err == nil {
		t.Fatalf("引用他人 capture 应失败")
	} else if le, ok := err.(*Error); !ok || le.Code != "BAD_REQUEST" {
		t.Fatalf("应为 BAD_REQUEST，实际 %T %v", err, err)
	}

	// 归档 = 软删：仍可读，active 列表不含
	if err := svc.ArchiveEpisode("acct_a", ep.ID); err != nil {
		t.Fatalf("ArchiveEpisode: %v", err)
	}
	arch, err := svc.GetEpisode("acct_a", ep.ID)
	if err != nil || arch.Status != "archived" {
		t.Fatalf("归档后应仍可读且 status=archived: %+v err=%v", arch, err)
	}
	if list, _ := svc.ListEpisodes("acct_a", "active"); len(list) != 0 {
		t.Fatalf("active 列表不应包含 archived")
	}
}

// TestWeeklyDigestFromRealEvents 覆盖周整理：只聚合真实 work_events、week 窗口、标签/来源/
// episode 更新、重复生成原地刷新（不重复行）、归属性、且不写任何事件表。
func TestWeeklyDigestFromRealEvents(t *testing.T) {
	svc, _ := newTestService(t)
	addAccount(t, svc, "acct_a")
	addAccount(t, svc, "acct_b")

	week := "2026-11-09" // 周一
	addCapture(t, svc, "acct_a", "we_1", "2026-11-10", "Shipped billing migration", `["backend","billing"]`, "capture")
	addCapture(t, svc, "acct_a", "we_2", "2026-11-11", "Ran user interviews", `["research"]`, "brag")
	addCapture(t, svc, "acct_a", "we_3", "2026-11-15", "On-call incident postmortem", `["backend"]`, "interview_harvest")
	addCapture(t, svc, "acct_a", "we_old", "2026-11-01", "Last week entry", `["old"]`, "capture")
	addCapture(t, svc, "acct_b", "we_b", "2026-11-10", "other account", `["other"]`, "capture")

	ep, err := svc.CreateEpisode("acct_a", EpisodeInput{Title: "Billing", CaptureIDs: &[]string{"we_1", "we_3"}})
	if err != nil {
		t.Fatal(err)
	}
	beforeEvents := map[string]int{}
	for _, tbl := range []string{"fact_event", "analytics_events", "student_events", "payment_events", "agg_funnel_daily", "event_dictionary", "roundtable_events", "user_actions"} {
		beforeEvents[tbl] = countRows(t, svc, tbl)
	}

	d, err := svc.GenerateWeeklyDigest("acct_a", week, "standard")
	if err != nil {
		t.Fatalf("GenerateWeeklyDigest: %v", err)
	}
	if d.WeekStart != week || d.WeekEnd != "2026-11-16" {
		t.Fatalf("周窗口不对: %s → %s", d.WeekStart, d.WeekEnd)
	}
	if d.EntryCount != 3 {
		t.Fatalf("本周应有 3 条，实际 %d", d.EntryCount)
	}
	if d.ByOrigin["capture"] != 1 || d.ByOrigin["brag"] != 1 || d.ByOrigin["interview_harvest"] != 1 {
		t.Fatalf("来源分布不对: %+v", d.ByOrigin)
	}
	if strings.Join(d.Keywords, ",") != "backend,billing,research" {
		t.Fatalf("关键词（按频次/字典序）不对: %v", d.Keywords)
	}
	if len(d.EpisodeUpdates) != 1 || d.EpisodeUpdates[0].EpisodeID != ep.ID || d.EpisodeUpdates[0].Count != 2 {
		t.Fatalf("episode 更新不对: %+v", d.EpisodeUpdates)
	}
	if !strings.Contains(d.SummaryText, "Shipped billing migration") || !strings.Contains(d.SummaryText, "Billing") {
		t.Fatalf("summary 缺高光/episode: %s", d.SummaryText)
	}
	if strings.Contains(d.SummaryText, "Last week entry") || strings.Contains(d.SummaryText, "other account") {
		t.Fatalf("混入窗口外/他人记录")
	}

	// 重复生成：同一行原地刷新（id 稳定、行数不变）
	d2, err := svc.GenerateWeeklyDigest("acct_a", week, "standard")
	if err != nil {
		t.Fatal(err)
	}
	if d2.ID != d.ID {
		t.Fatalf("重复生成应复用同一行: %s != %s", d2.ID, d.ID)
	}
	if n := countRows(t, svc, "weekly_digests"); n != 1 {
		t.Fatalf("weekly_digests 应只有 1 行，实际 %d", n)
	}
	// 不同 tier 是不同行（(account, week, tier) 唯一）
	if _, err := svc.GenerateWeeklyDigest("acct_a", week, "brag"); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, svc, "weekly_digests"); n != 2 {
		t.Fatalf("不同 tier 应为独立行，实际 %d", n)
	}

	// 本周没有记录也能生成（诚实的空周报），不是 500
	empty, err := svc.GenerateWeeklyDigest("acct_b", "2025-01-06", "free")
	if err != nil || empty.EntryCount != 0 || !strings.Contains(empty.SummaryText, "No brag/capture entries") {
		t.Fatalf("空周报不对: %+v err=%v", empty, err)
	}

	// 归属：B 读不到 A 的周整理
	if _, err := svc.GetWeeklyDigest("acct_b", d.ID); err == nil {
		t.Fatalf("跨账号读取周整理应失败")
	}
	// 非法参数
	if _, err := svc.GenerateWeeklyDigest("acct_a", "not-a-date", "free"); err == nil {
		t.Fatalf("非法 week_start 应失败")
	}
	if _, err := svc.GenerateWeeklyDigest("acct_a", week, "platinum"); err == nil {
		t.Fatalf("非法 tier 应失败")
	}

	// 事件表 0 变化（不写假埋点）
	for tbl, n := range beforeEvents {
		if after := countRows(t, svc, tbl); after != n {
			t.Fatalf("%s 行数变化：%d → %d（账本不允许写事件表）", tbl, n, after)
		}
	}
}

// TestGrowthActions 覆盖成长动作：创建/列表/完成 + 引用归属校验。
func TestGrowthActions(t *testing.T) {
	svc, _ := newTestService(t)
	addAccount(t, svc, "acct_a")
	addAccount(t, svc, "acct_b")
	addCapture(t, svc, "acct_a", "we_1", "2026-11-10", "evidence", `["backend"]`, "capture")
	addCapture(t, svc, "acct_b", "we_b", "2026-11-10", "other", `["x"]`, "capture")
	now := "2026-11-16T00:00:00Z"
	if _, err := svc.DB.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,status,created_at)
		VALUES('rv_a','acct_a','snap','h','professional','Engineer','done',?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DB.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,status,created_at)
		VALUES('rv_b','acct_b','snap','h','professional','Engineer','done',?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DB.Exec(`INSERT INTO directions(id,account_id,title,role_family,origin,created_at)
		VALUES('dir_a','acct_a','Backend','engineering','user',?)`, now); err != nil {
		t.Fatal(err)
	}

	a, err := svc.CreateGrowthAction("acct_a", GrowthActionInput{
		Title: "Add a quantified billing outcome", Rationale: "P1 found missing evidence",
		Source: "review", SourceReviewID: "rv_a", DirectionID: "dir_a", LinkedBragIDs: []string{"we_1"},
	})
	if err != nil {
		t.Fatalf("CreateGrowthAction: %v", err)
	}
	if a.Status != "open" || len(a.LinkedBragIDs) != 1 || a.Source != "review" {
		t.Fatalf("成长动作创建不对: %+v", a)
	}
	if list, _ := svc.ListGrowthActions("acct_a", "open", 10); len(list) != 1 {
		t.Fatalf("open 列表应有 1 条")
	}
	done, err := svc.CompleteGrowthAction("acct_a", a.ID)
	if err != nil || done.Status != "done" || done.CompletedAt == "" {
		t.Fatalf("完成失败: %+v err=%v", done, err)
	}
	if done2, err := svc.CompleteGrowthAction("acct_a", a.ID); err != nil || done2.Status != "done" {
		t.Fatalf("重复完成应幂等: %v", err)
	}
	if list, _ := svc.ListGrowthActions("acct_a", "open", 10); len(list) != 0 {
		t.Fatalf("open 列表应为空")
	}
	if list, _ := svc.ListGrowthActions("acct_a", "done", 10); len(list) != 1 {
		t.Fatalf("done 列表应有 1 条")
	}

	// 引用校验：别人的 review / brag / direction / 非法 source 一律 422
	cases := []GrowthActionInput{
		{Title: "x", SourceReviewID: "rv_b"},
		{Title: "x", LinkedBragIDs: []string{"we_b"}},
		{Title: "x", DirectionID: "dir_nope"},
		{Title: "x", Source: "magic"},
	}
	for i, in := range cases {
		if _, err := svc.CreateGrowthAction("acct_a", in); err == nil {
			t.Fatalf("case %d 应失败: %+v", i, in)
		}
	}
	if _, err := svc.CreateGrowthAction("acct_a", GrowthActionInput{}); err == nil {
		t.Fatalf("缺 title 应失败")
	}
	// 跨账号读/完成
	if _, err := svc.GetGrowthAction("acct_b", a.ID); err == nil {
		t.Fatalf("跨账号读取成长动作应失败")
	}
	if _, err := svc.CompleteGrowthAction("acct_b", a.ID); err == nil {
		t.Fatalf("跨账号完成应失败")
	}
}

// TestSummary 概览计数来自真实记录。
func TestSummary(t *testing.T) {
	svc, _ := newTestService(t)
	addAccount(t, svc, "acct_a")
	week, _ := normalizeWeekStart("")
	today := time.Now().UTC().Format("2006-01-02")
	addCapture(t, svc, "acct_a", "we_1", today, "this week", `["a"]`, "capture")
	addCapture(t, svc, "acct_a", "we_2", today, "this week 2", `["b"]`, "brag")
	addCapture(t, svc, "acct_a", "we_old", "2025-01-01", "old", `["c"]`, "capture")
	if _, err := svc.CreateEpisode("acct_a", EpisodeInput{Title: "E"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateGrowthAction("acct_a", GrowthActionInput{Title: "A"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GenerateWeeklyDigest("acct_a", week, "free"); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.Summary("acct_a")
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if sum.CapturesTotal != 3 || sum.WeekEntries != 2 || sum.Episodes != 1 || sum.OpenActions != 1 {
		b, _ := json.Marshal(sum)
		t.Fatalf("summary 计数不对: %s", b)
	}
	if sum.ByOrigin["capture"] != 2 || sum.ByOrigin["brag"] != 1 {
		t.Fatalf("by_origin 不对: %+v", sum.ByOrigin)
	}
	if sum.WeeklyDigests != 1 || sum.LatestDigestID == "" {
		t.Fatalf("周整理计数不对: %+v", sum)
	}
	if sum.LastCapturedAt == "" {
		t.Fatalf("last_captured_at 不应为空")
	}
}

// TestDigestFallsBackToCaptureTags capture（非学生 brag）没有 student_tags_json，标签落在 tags 列；
// 周整理/episode 详情都必须回退读 tags（否则真实 capture 的关键词会丢）。
func TestDigestFallsBackToCaptureTags(t *testing.T) {
	svc, _ := newTestService(t)
	addAccount(t, svc, "acct_a")
	if _, err := svc.DB.Exec(`INSERT INTO work_events(id,account_id,occurred_at,captured_at,transcript_text,tags,
		student_tags_json,evidence_json,sensitive_level,dedup_hash,status,origin,created_at)
		VALUES('we_t','acct_a','2026-11-11','2026-11-11','Ran reliability review','["ops","reliability"]','','{}','normal','d1','active','capture','2026-11-11')`); err != nil {
		t.Fatal(err)
	}
	ep, err := svc.CreateEpisode("acct_a", EpisodeInput{Title: "Reliability", CaptureIDs: &[]string{"we_t"}})
	if err != nil {
		t.Fatal(err)
	}
	caps, err := svc.EpisodeCaptures("acct_a", ep.ID)
	if err != nil || len(caps) != 1 || len(caps[0].Tags) != 2 {
		t.Fatalf("episode capture 标签未回退 tags: %+v err=%v", caps, err)
	}
	d, err := svc.GenerateWeeklyDigest("acct_a", "2026-11-09", "free")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(d.Keywords, ",")
	if !strings.Contains(joined, "ops") || !strings.Contains(joined, "reliability") {
		t.Fatalf("周整理关键词未回退 tags: %v", d.Keywords)
	}
}
