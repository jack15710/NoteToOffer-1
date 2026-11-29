package opsplan

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

func svc(t *testing.T) (*Service, *store.Store) {
	st, err := store.Open(filepath.Join(t.TempDir(), "plan.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return New(st.DB), st
}

func TestTemplatesAndNextRun(t *testing.T) {
	s, _ := svc(t)
	n, err := s.EnsureTemplates()
	if err != nil || n != 8 {
		t.Fatalf("模板应 8 个: %d %v", n, err)
	}
	// 幂等
	if again, _ := s.EnsureTemplates(); again != 0 {
		t.Fatalf("重复应 0: %d", again)
	}
	// 周二/周四 10:00 ET
	from := time.Date(2026, 1, 7, 0, 0, 0, 0, time.UTC) // 周三
	next := NextRun("0 10 * * 2,4", "America/New_York", from)
	if next == "" {
		t.Fatal("next 为空")
	}
	tm, _ := time.Parse(time.RFC3339, next)
	loc, _ := time.LoadLocation("America/New_York")
	lt := tm.In(loc)
	if lt.Hour() != 10 || (lt.Weekday() != time.Tuesday && lt.Weekday() != time.Thursday) {
		t.Fatalf("下次运行应为周二/周四 10:00 ET: %v", lt)
	}
}

func TestCreateUpdatePauseAndRun(t *testing.T) {
	s, st := svc(t)
	_, _ = s.EnsureTemplates()
	p, err := s.CreateFromTemplate("tpl_reddit", "Reddit 测试", "", "r/college")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if p.NextRunAt == "" || p.Status != "active" {
		t.Fatalf("计划初始状态错误: %+v", p)
	}
	// 改 cron → next_run 变化
	p2, err := s.Update(p.ID, "0 9 * * 1,3", "r/cscareerquestions", "")
	if err != nil {
		t.Fatal(err)
	}
	if p2.Cron != "0 9 * * 1,3" || p2.NextRunAt == p.NextRunAt {
		t.Fatalf("cron 未生效: %+v %s vs %s", p2, p.NextRunAt, p2.NextRunAt)
	}
	// paused 后 Tick 不触发
	if _, err := s.SetStatus(p.ID, "paused"); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Tick(nil); n != 0 {
		t.Fatalf("暂停后不应运行: %d", n)
	}
	// 恢复后 Run now：无已批准内容 → needs_content + 任务
	if _, err := s.SetStatus(p.ID, "active"); err != nil {
		t.Fatal(err)
	}
	run, err := s.RunNow(nil, p.ID, "")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if run.Status != "needs_content" {
		t.Fatalf("无内容应为 needs_content: %+v", run)
	}
	var tasks int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM ops_tasks WHERE kind='needs_content'`).Scan(&tasks)
	if tasks == 0 {
		t.Fatal("未生成 Human Task")
	}
}

func TestRunWithApprovedVariantQueuesJob(t *testing.T) {
	s, st := svc(t)
	_, _ = s.EnsureTemplates()
	// 造一条已批准的 CIE variant
	now := ts(time.Now().UTC())
	if _, err := st.DB.Exec(`INSERT INTO cie_content_variants (id,candidate_id,platform,title,body,status,created_at)
		VALUES('cvx1','cand1','reddit','t','b','approved',?)`, now); err != nil {
		t.Fatal(err)
	}
	p, _ := s.CreateFromTemplate("tpl_reddit", "Reddit 真实", "", "r/college")
	run, err := s.RunNow(nil, p.ID, "")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if run.Status != "queued" {
		t.Fatalf("应 queued: %+v", run)
	}
	var posts int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM scheduled_posts WHERE platform='reddit'`).Scan(&posts)
	if posts != 1 {
		t.Fatalf("应生成 publish job: %d", posts)
	}
	// 同分钟重复 Run now 幂等
	if r2, _ := s.RunNow(nil, p.ID, ""); r2.ID != run.ID {
		t.Fatalf("幂等失败: %s vs %s", r2.ID, run.ID)
	}
}

// TestDefaultPlansAreEastern 默认 8 个运营计划必须全部 America/New_York 且 next_run 可解析。
func TestDefaultPlansAreEastern(t *testing.T) {
	s, _ := svc(t)
	if _, err := s.EnsureDefaultPlans(); err != nil {
		t.Fatal(err)
	}
	plans, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	channels := map[string]bool{}
	for _, p := range plans {
		if !strings.HasPrefix(p.ID, "plan_def_") {
			continue
		}
		n++
		channels[p.Channel] = true
		if p.Timezone != "America/New_York" {
			t.Fatalf("计划 %s 时区应为 America/New_York，got %q", p.ID, p.Timezone)
		}
		if _, err := ParseCron(p.Cron); err != nil {
			t.Fatalf("计划 %s cron 非法 %q: %v", p.ID, p.Cron, err)
		}
		if p.NextRunAt == "" {
			t.Fatalf("计划 %s 无 next_run_at", p.ID)
		}
		tm, err := time.Parse(time.RFC3339, p.NextRunAt)
		if err != nil {
			t.Fatalf("计划 %s next_run_at 不是 RFC3339: %v", p.ID, err)
		}
		loc, _ := time.LoadLocation("America/New_York")
		if tm.Before(time.Now().Add(-2 * time.Minute)) {
			t.Fatalf("计划 %s 的 next_run_at 已过期: %s", p.ID, p.NextRunAt)
		}
		_ = tm.In(loc)
	}
	if n != 8 || len(channels) != 8 {
		t.Fatalf("默认计划应 8 个且渠道不重复: n=%d channels=%d", n, len(channels))
	}
}

// TestNextRunDSTTransitions 跨美国夏令时切换：10:00 ET 在春季转夏令时后 = 14:00Z，秋季转冬令时后 = 15:00Z。
func TestNextRunDSTTransitions(t *testing.T) {
	cases := []struct {
		name string
		from time.Time
		want string
	}{
		// 2026-03-08 02:00 EST → 03:00 EDT（春季前拨）。3/7 的 10:00 仍是 EST = 15:00Z。
		{"春季前（EST）", time.Date(2026, 3, 7, 0, 0, 0, 0, time.UTC), "2026-03-07T15:00:00Z"},
		// 3/8 当天 10:00 已是 EDT = 14:00Z。
		{"春季当天（EDT）", time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC), "2026-03-08T14:00:00Z"},
		// 2026-11-01 02:00 EDT → 01:00 EST（秋季回拨）。10/31 10:00 仍是 EDT = 14:00Z。
		{"秋季前（EDT）", time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC), "2026-10-31T14:00:00Z"},
		// 11/1 当天 10:00 已是 EST = 15:00Z。
		{"秋季当天（EST）", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), "2026-11-01T15:00:00Z"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := NextRun("0 10 * * *", "America/New_York", c.from)
			if got != c.want {
				t.Fatalf("NextRun=%s，期望 %s", got, c.want)
			}
		})
	}
}

// TestNextRunUnknownTimezoneFallsBackUTC 未知时区不 panic（回落 UTC；配置错误由页面可见）。
func TestNextRunUnknownTimezoneFallsBackUTC(t *testing.T) {
	from := time.Date(2026, 1, 7, 0, 0, 0, 0, time.UTC)
	got := NextRun("0 10 * * *", "Not/AZone", from)
	if got != "2026-01-07T10:00:00Z" {
		t.Fatalf("未知时区应回落 UTC 10:00Z，got %s", got)
	}
}

// TestImpossibleCronRejected 语法合法但一年内无匹配（2 月 30 日）必须在创建/更新时拒绝，
// 不能静默建成 next_run 为空的「永不运行」计划。
func TestImpossibleCronRejected(t *testing.T) {
	s, _ := svc(t)
	_, _ = s.EnsureTemplates()
	if _, err := s.CreateFromTemplate("tpl_reddit", "坏计划", "0 0 30 2 *", ""); err == nil {
		t.Fatal("2 月 30 日 cron 应被拒绝")
	}
	p, err := s.CreateFromTemplate("tpl_reddit", "好计划", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(p.ID, "0 0 30 2 *", "", ""); err == nil {
		t.Fatal("更新为 2 月 30 日应被拒绝")
	}
}
