// etl_test.go — v7.1 日漏斗：固定 12 行 / 每一步计数 / ETL 幂等可重跑 / 跨日边界。
package analytics

import (
	"database/sql"
	"testing"
	"time"
)

func funnelUsers(t *testing.T, db *sql.DB, day string) map[string]int {
	t.Helper()
	rows, err := db.Query(`SELECT step,users FROM agg_funnel_daily WHERE date=?`, day)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var step string
		var n int
		if err := rows.Scan(&step, &n); err != nil {
			t.Fatal(err)
		}
		out[step] = n
	}
	if len(out) != 12 {
		t.Fatalf("agg_funnel_daily[%s] 行数 = %d，期望固定 12 行", day, len(out))
	}
	return out
}

func TestFunnelDailyTwelveRows(t *testing.T) {
	db := openTestDB(t)
	day := "2026-11-17"
	at := func(h int) time.Time { return time.Date(2026, 11, 17, h, 0, 0, 0, time.UTC) }
	emit := func(acc, name string, h int) {
		t.Helper()
		if err := Ingest(db, EventInput{EventName: name, AccountID: acc, OccurredAt: at(h),
			Source: "server", Platform: "server", Properties: map[string]any{"probe": name}}); err != nil {
			t.Fatalf("Ingest(%s/%s): %v", acc, name, err)
		}
	}

	// acc_a 走完整主链路；acc_b 只到快照（open/onboarding/paywall 也真实上报）。
	chain := []string{"app_open", "onboarding_completed", "resume_snapshot_created", "review_started",
		"review_completed", "report_viewed", "confirmation_submitted", "template_selected",
		"resume_generated", "resume_exported", "paywall_viewed", "purchase_succeeded"}
	for i, name := range chain {
		emit("acc_a", name, 9+i)
	}
	emit("acc_b", "app_open", 10)
	emit("acc_b", "onboarding_completed", 10)
	emit("acc_b", "resume_snapshot_created", 10)
	emit("acc_b", "paywall_viewed", 11)
	// 同账号同事件重复上报：COUNT DISTINCT account_id 不应翻倍。
	emit("acc_a", "review_completed", 12)
	// 次日事件（不应进入当天漏斗）。
	if err := Ingest(db, EventInput{EventName: "resume_snapshot_created", AccountID: "acc_c",
		OccurredAt: time.Date(2026, 11, 18, 0, 30, 0, 0, time.UTC), Source: "server", Platform: "server"}); err != nil {
		t.Fatal(err)
	}

	counts, err := RunETL(db, day)
	if err != nil {
		t.Fatalf("RunETL: %v", err)
	}
	if counts["agg_funnel_daily"] != 12 {
		t.Fatalf("RunETL counts[agg_funnel_daily] = %d，期望 12", counts["agg_funnel_daily"])
	}
	got := funnelUsers(t, db, day)
	want := map[string]int{
		"open": 2, "onboarding": 2, "snapshot": 2,
		"review_started": 1, "review_completed": 1, "report_viewed": 1,
		"confirmation": 1, "template": 1, "generated": 1, "exported": 1,
		"paywall": 2, "purchase": 1,
	}
	for step, n := range want {
		if got[step] != n {
			t.Errorf("step %s users = %d，期望 %d", step, got[step], n)
		}
	}

	// 幂等：同一天重跑不翻倍、不丢行（先删后算，单事务）。
	if _, err := RunETL(db, day); err != nil {
		t.Fatalf("RunETL 重跑: %v", err)
	}
	again := funnelUsers(t, db, day)
	for step, n := range want {
		if again[step] != n {
			t.Errorf("重跑后 step %s users = %d，期望 %d", step, again[step], n)
		}
	}

	// 完全没有事件的一天也要返回固定 12 行、全 0（固定行契约）。
	emptyDay := "2026-12-01"
	if _, err := RunETL(db, emptyDay); err != nil {
		t.Fatalf("RunETL 空日: %v", err)
	}
	empty := funnelUsers(t, db, emptyDay)
	for step, n := range empty {
		if n != 0 {
			t.Errorf("空日 %s users = %d，期望 0", step, n)
		}
	}

	// 旧 5 步中的 4 个 step 名仍在（兼容旧查询）；旧 feature 步由简历步骤替代。
	for _, legacy := range []string{"open", "onboarding", "paywall", "purchase"} {
		if _, ok := got[legacy]; !ok {
			t.Errorf("旧 step 名 %s 缺失", legacy)
		}
	}
	// 非法 day 必须报错（不写半截聚合）。
	if _, err := RunETL(db, "2026/11/17"); err == nil {
		t.Error("非法 day 应报错")
	}
}
