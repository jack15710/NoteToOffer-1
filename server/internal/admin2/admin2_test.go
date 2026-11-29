package admin2

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

func testSvc(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	t.Setenv("PIVOTPATH_SEED_DEMO", "1") // 测试要示例实验；生产默认不种 demo
	st, err := store.Open(filepath.Join(t.TempDir(), "admin2.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	svc := New(st.DB)
	if _, err := svc.SeedAll(); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return svc, st
}

func TestSeedRegistryComplete(t *testing.T) {
	svc, _ := testSvc(t)
	ps, err := svc.Params()
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) < 15 {
		t.Fatalf("核心配置 key 必须 ≥15，实际 %d", len(ps))
	}
	want := []string{
		"free.ai_actions_per_month", "free.direction_per_90d", "free.resume_exports_per_month",
		"free.interviews_per_month", "free.template_count", "student.season.price_usd", "student.season.days",
		"student.season.ai_actions", "student.season.interviews", "student.annual.price_usd",
		"student.annual.ai_actions", "student.annual.interviews", "interview_pack.price_usd",
		"interview_pack.size", "campus_crew.pro_days", "org_code.pro_days", "referral.reward_ai_actions",
	}
	have := map[string]bool{}
	for _, p := range ps {
		have[p.Key] = true
		if p.Impact == "" || p.CostFormula == "" || p.Risk == "" || p.Owner == "" || p.RollbackNote == "" {
			t.Fatalf("参数 %s 缺少影响说明/成本公式/风险/负责人/回滚说明", p.Key)
		}
	}
	for _, k := range want {
		if !have[k] {
			t.Fatalf("缺失核心配置 key: %s", k)
		}
	}
	ms, _ := svc.Metrics("")
	if len(ms) < 20 {
		t.Fatalf("指标字典太少: %d", len(ms))
	}
	es, _ := svc.Events()
	if len(es) < 10 {
		t.Fatalf("事件字典太少: %d", len(es))
	}
}

func TestConfigReleaseLifecycle(t *testing.T) {
	svc, st := testSvc(t)
	rel, err := svc.CreateRelease("ops-a", "降低免费 AI 成本", map[string]any{"free.ai_actions_per_month": 3})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if rel.Status != "draft" || len(rel.Items) != 1 {
		t.Fatalf("draft 状态错误: %+v", rel)
	}
	if rel.Simulation == nil {
		t.Fatal("创建发布单必须自动带影响模拟")
	}
	// 未审批不能发布
	if _, err := svc.Publish(rel.ID, "ops-a"); err == nil {
		t.Fatal("draft 状态不能发布")
	}
	if _, err := svc.Approve(rel.ID, "ops-a", "ok"); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if v, _ := svc.Get("free.ai_actions_per_month"); toInt(v) != 50 {
		t.Fatalf("审批后还未发布，值应保持默认 50（r89），得到 %v", v)
	}
	published, err := svc.Publish(rel.ID, "ops-a")
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if published.Status != "published" {
		t.Fatalf("状态应为 published: %s", published.Status)
	}
	if v, _ := svc.Get("free.ai_actions_per_month"); toInt(v) != 3 {
		t.Fatalf("发布后应热更到 3，得到 %v", v)
	}
	if !strings.HasPrefix(svc.Version(), "cfg_") {
		t.Fatalf("配置版本号格式错误: %s", svc.Version())
	}
	// 回滚
	if _, err := svc.Rollback(rel.ID, "ops-b", "成本异常"); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if v, _ := svc.Get("free.ai_actions_per_month"); toInt(v) != 50 {
		t.Fatalf("回滚后应恢复默认 50（r89），得到 %v", v)
	}
	var n int
	_ = st.DB.QueryRow(`SELECT COUNT(1) FROM config_audit`).Scan(&n)
	if n < 3 {
		t.Fatalf("审计记录不足: %d", n)
	}
}

func TestConfigRangeValidation(t *testing.T) {
	svc, _ := testSvc(t)
	if _, err := svc.CreateRelease("ops", "越界", map[string]any{"free.ai_actions_per_month": 999}); err == nil {
		t.Fatal("越界值必须拒绝")
	} else if code, _, ok := AsErr(err); !ok || code != "CONFIG_OUT_OF_RANGE" {
		t.Fatalf("错误码应为 CONFIG_OUT_OF_RANGE: %v", err)
	}
	if _, err := svc.CreateRelease("ops", "负价", map[string]any{"student.season.price_usd": -1}); err == nil {
		t.Fatal("负价格必须拒绝")
	}
	if _, err := svc.CreateRelease("ops", "未知 key", map[string]any{"nope.key": 1}); err == nil {
		t.Fatal("未知 key 必须拒绝")
	}
}

func TestDualApprovalRequiresTwoActors(t *testing.T) {
	svc, _ := testSvc(t)
	rel, err := svc.CreateRelease("ops", "面试额度（双人审批）", map[string]any{"free.interviews_per_month": 2})
	if err != nil {
		t.Fatal(err)
	}
	r1, err := svc.Approve(rel.ID, "ops-a", "ok")
	if err != nil {
		t.Fatal(err)
	}
	if r1.Status == "approved" {
		t.Fatal("双人审批参数不能一人通过")
	}
	if _, err := svc.Approve(rel.ID, "ops-a", "same"); err == nil {
		t.Fatal("同一人不能重复审批")
	}
	r2, err := svc.Approve(rel.ID, "finance-b", "ok")
	if err != nil {
		t.Fatal(err)
	}
	if r2.Status != "approved" {
		t.Fatalf("两个不同审批人后应 approved: %s", r2.Status)
	}
}

func TestExperimentAssignmentAndLowSample(t *testing.T) {
	svc, _ := testSvc(t)
	exps, err := svc.ListExperiments()
	if err != nil || len(exps) == 0 {
		t.Fatalf("示例实验缺失: %v", err)
	}
	exp := exps[0]
	k1, err := svc.Assign(exp.ID, "unit-1")
	if err != nil {
		t.Fatal(err)
	}
	k2, err := svc.Assign(exp.ID, "unit-1")
	if err != nil || k1 != k2 {
		t.Fatalf("分配必须持久化: %s vs %s", k1, k2)
	}
	if k1 != "A" && k1 != "B" {
		t.Fatalf("变体 key 异常: %s", k1)
	}
	// 少量数据：不应宣布 winner
	for i := 0; i < 10; i++ {
		_, _ = svc.TrackExposure(exp.ID, "low-"+itoa(i), "account")
	}
	res, err := svc.Results(exp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Decision != "insufficient_sample" {
		t.Fatalf("低样本应 insufficient_sample，得到 %s", res.Decision)
	}
	if res.Winner != "" {
		t.Fatal("低样本不得宣布 winner")
	}
}

func TestExperimentWinnerWithEnoughData(t *testing.T) {
	svc, _ := testSvc(t)
	exp, err := svc.CreateExperiment(Experiment{
		Name: "CTA 文案", Unit: "account", PrimaryMetric: "brag_rate", MinSample: 50,
		Variants: []Variant{{Key: "A", Name: "control", Weight: 50, IsControl: true},
			{Key: "B", Name: "treatment", Weight: 50}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetStatus(exp.ID, "running"); err != nil {
		t.Fatal(err)
	}
	// 600 个 unit：control 20% 转化，treatment 45% 转化（哈希分配不保证 50/50，样本要留足）
	for i := 0; i < 600; i++ {
		unit := "u" + itoa(i)
		key, err := svc.TrackExposure(exp.ID, unit, "account")
		if err != nil {
			t.Fatal(err)
		}
		conv := 0
		if key == "A" && i%5 == 0 {
			conv = 1
		}
		if key == "B" && i%20 < 9 {
			conv = 1
		}
		if conv == 1 {
			if err := svc.TrackConversion(exp.ID, unit, "brag_created"); err != nil {
				t.Fatal(err)
			}
		}
	}
	res, err := svc.Results(exp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Decision != "winner_declared" || res.Winner != "B" {
		t.Fatalf("应宣布 B 为 winner: %+v", res)
	}
}

func TestLLMRoutingAndBudget(t *testing.T) {
	svc, _ := testSvc(t)
	prof, route, err := svc.ResolveLLM("student_direction", "student", "ios", "zh", "", "unit-1")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if prof == nil || route == nil || prof.Model == "" {
		t.Fatal("路由结果不完整")
	}
	if _, _, err := svc.ResolveLLM("no_such_task", "student", "ios", "zh", "", "u"); err == nil {
		t.Fatal("无路由应报错")
	} else if code, _, _ := AsErr(err); code != "LLM_ROUTE_MISSING" {
		t.Fatalf("错误码应为 LLM_ROUTE_MISSING: %v", err)
	}
	// 预算：写一条超过日预算的调用后应拒绝
	if _, err := svc.DB.Exec(`UPDATE llm_profiles SET daily_budget_usd=0.01 WHERE id=?`, prof.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.RecordLLMCall("acc1", "S51", "student_direction", "", route.ID, prof.Model, 100, 50, 12, 0.02, true, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.ResolveLLM("student_direction", "student", "ios", "zh", "", "unit-1"); err == nil {
		t.Fatal("超预算应拒绝")
	} else if code, _, _ := AsErr(err); code != "LLM_BUDGET_EXCEEDED" {
		t.Fatalf("错误码应为 LLM_BUDGET_EXCEEDED: %v", err)
	}
	usage, err := svc.LLMUsage()
	if err != nil || len(usage) == 0 {
		t.Fatalf("成本看板应有数据: %v %v", usage, err)
	}
}

func TestSimulationIsExplainable(t *testing.T) {
	svc, _ := testSvc(t)
	rel, err := svc.CreateRelease("ops", "模拟", map[string]any{"free.interviews_per_month": 3})
	if err != nil {
		t.Fatal(err)
	}
	sim := rel.Simulation
	if sim["note"] == "" {
		t.Fatal("模拟必须带口径说明")
	}
	items, ok := sim["items"].([]map[string]any)
	if !ok || len(items) != 1 {
		t.Fatalf("模拟明细缺失: %#v", sim["items"])
	}
	if items[0]["impact"] == "" {
		t.Fatal("每个变更都要有影响说明")
	}
}

func toInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	}
	return -1
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [8]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}

var _ = time.Now

func TestSeedAllMarkerFastPath(t *testing.T) {
	svc, st := testSvc(t) // 首次 SeedAll 已写 marker
	// 删掉一条 seed 数据，第二次若走 marker fast path 不会回填；验证 marker 生效。
	if _, err := st.DB.Exec(`DELETE FROM config_parameters WHERE key='free.template_count'`); err != nil {
		t.Fatal(err)
	}
	out, err := svc.SeedAll()
	if err != nil {
		t.Fatal(err)
	}
	if out["skipped"] != true {
		t.Fatalf("已种库第二次 SeedAll 应 skipped，实际 %v", out)
	}
	var n int
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM config_parameters WHERE key='free.template_count'`).Scan(&n)
	if n != 0 {
		t.Fatalf("marker fast path 不应重新 upsert，n=%d", n)
	}
	// marker 版本变化 → 必须重新种。
	if _, err := st.DB.Exec(`UPDATE kv SET value='old-version' WHERE key=?`, adminSeedMarkerKey); err != nil {
		t.Fatal(err)
	}
	out, err = svc.SeedAll()
	if err != nil {
		t.Fatal(err)
	}
	if out["skipped"] == true {
		t.Fatalf("marker 版本变化不应跳过：%v", out)
	}
	_ = st.DB.QueryRow(`SELECT COUNT(*) FROM config_parameters WHERE key='free.template_count'`).Scan(&n)
	if n != 1 {
		t.Fatalf("版本变化后应重新 upsert，n=%d", n)
	}
}
