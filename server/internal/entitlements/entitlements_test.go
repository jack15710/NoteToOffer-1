package entitlements

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/store"
)

func setup(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ent.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if n := configcatalog.Seed(st.DB); n < 70 {
		t.Fatalf("configcatalog.Seed 写入 %d 键，期望 >=70（种子不完整）", n)
	}
	return New(st.DB), st.DB
}

func addAccount(t *testing.T, db *sql.DB, acc string) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT OR IGNORE INTO accounts(id,email,created_at,updated_at) VALUES(?,?,?,?)`,
		acc, acc+"@test.local", now, now); err != nil {
		t.Fatal(err)
	}
}

func grant(t *testing.T, db *sql.DB, acc, sku string, days int) {
	t.Helper()
	addAccount(t, db, acc)
	now := time.Now().UTC()
	exp := now.Add(time.Duration(days) * 24 * time.Hour).Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES(?,?,?,'test',1,?,?)`, "ent_"+acc+"_"+sku, acc, sku, exp, now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

func setCfg(t *testing.T, db *sql.DB, key string, val any) {
	t.Helper()
	b, _ := json.Marshal(val)
	if _, err := db.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(b), time.Now().UTC().Format(time.RFC3339), key); err != nil {
		t.Fatal(err)
	}
}

func mustCode(t *testing.T, err error, code string) {
	t.Helper()
	ee, ok := AsError(err)
	if !ok {
		t.Fatalf("期望 *entitlements.Error(%s)，得到 %T %v", code, err, err)
	}
	if ee.Code != code {
		t.Fatalf("错误码 = %s，期望 %s（%s）", ee.Code, code, ee.Message)
	}
}

/* ---------- tier ---------- */

// TestTierNoNestedQueryWhileRowsOpen 回归 v7.1 首页挂起：
// Tier 先读权益 rows、再读 gray sku 兼容 id。若 rows 未 Close 就发起第二次查询，
// 在单连接池（SetMaxOpenConns(1)）下会永久阻塞；并发 4 请求在 MaxOpenConns(4) 下同理。
// 这里用 1 连接池 + 看门狗把“持 rows 再查库”钉死为测试失败。
func TestTierNoNestedQueryWhileRowsOpen(t *testing.T) {
	svc, db := setup(t)
	grant(t, db, "nested", "std_monthly", 30)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	done := make(chan struct{})
	go func() {
		defer close(done)
		tier, err := svc.Tier("nested")
		if err != nil || tier != "standard" {
			t.Errorf("Tier = %q, %v；期望 standard", tier, err)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Tier 在 MaxOpenConns(1) 下 5s 未返回：rows 未关闭就发起了嵌套查询（连接池自锁）")
	}
}

func TestTierSingleImplementation(t *testing.T) {
	svc, db := setup(t)
	addAccount(t, db, "free1")
	if tier, _ := svc.Tier("free1"); tier != "free" {
		t.Fatalf("无权益 → %s，期望 free", tier)
	}
	grant(t, db, "brag1", "brag_monthly", 30)
	if tier, _ := svc.Tier("brag1"); tier != "brag" {
		t.Fatalf("brag_monthly → %s", tier)
	}
	grant(t, db, "std1", "std_monthly", 30)
	if tier, _ := svc.Tier("std1"); tier != "standard" {
		t.Fatalf("std_monthly → %s", tier)
	}
	// 过期 → free
	grant(t, db, "expired", "brag_annual", -1)
	if tier, _ := svc.Tier("expired"); tier != "free" {
		t.Fatalf("过期权益 → %s，期望 free", tier)
	}
	// revoked → 不算
	grant(t, db, "revoked", "std_annual", 30)
	if _, err := db.Exec(`UPDATE entitlements SET revoked_at=? WHERE account_id='revoked'`,
		time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if tier, _ := svc.Tier("revoked"); tier != "free" {
		t.Fatalf("已撤销权益 → %s，期望 free", tier)
	}
	// 标准优先于 brag
	grant(t, db, "both", "brag_monthly", 30)
	grant(t, db, "both", "std_annual", 30)
	if tier, _ := svc.Tier("both"); tier != "standard" {
		t.Fatalf("同时有 brag+std → %s，期望 standard", tier)
	}
}

/* ---------- review（月/终身/退款/cap 热变） ---------- */

func TestReviewMonthlyAndRefund(t *testing.T) {
	svc, db := setup(t)
	grant(t, db, "std", "std_monthly", 30)
	// r17：标准档默认配额 = 灰度 SKU grants.review（3 次/月；quota.std.review_per_month）
	d0 := svc.Status("std", FeatureReview)
	if d0.Limit != 3 || d0.Remaining != 3 || d0.Tier != "standard" {
		t.Fatalf("初始 review 状态 = %+v", d0)
	}
	for i := 0; i < 3; i++ {
		if _, err := svc.Consume("std", FeatureReview, fmt.Sprintf("rv_%d", i)); err != nil {
			t.Fatalf("第 %d 次应成功: %v", i+1, err)
		}
	}
	if _, err := svc.Consume("std", FeatureReview, "rv_4"); err == nil {
		t.Fatal("第 4 次应被拒")
	} else {
		mustCode(t, err, CodeQuotaExceeded)
	}
	if rem := svc.Remaining("std", FeatureReview); rem != 0 {
		t.Fatalf("用尽后剩余 = %d", rem)
	}
	// 失败退款 → 恢复 1 次
	svc.Refund("std", FeatureReview, "rv_2")
	if rem := svc.Remaining("std", FeatureReview); rem != 1 {
		t.Fatalf("退款后剩余 = %d，期望 1", rem)
	}
	if _, err := svc.Consume("std", FeatureReview, "rv_5"); err != nil {
		t.Fatalf("退款后应能用: %v", err)
	}
	// 退款幂等：同 ref 退两次只回补一次
	svc.Refund("std", FeatureReview, "rv_2")
	svc.Refund("std", FeatureReview, "rv_2")
	if rem := svc.Remaining("std", FeatureReview); rem != 0 {
		t.Fatalf("重复退款后剩余 = %d，期望 0", rem)
	}
}

func TestReviewCapHotChange(t *testing.T) {
	svc, db := setup(t)
	grant(t, db, "std", "std_monthly", 30)
	if _, err := svc.Consume("std", FeatureReview, "rv_1"); err != nil {
		t.Fatal(err)
	}
	if rem := svc.Remaining("std", FeatureReview); rem != 2 {
		t.Fatalf("初始剩余 = %d", rem)
	}
	// 3 → 15：同进程下一次读取立即按 15（余额按差额平移 +12）
	setCfg(t, db, "quota.std.review_per_month", 15)
	if rem := svc.Remaining("std", FeatureReview); rem != 14 {
		t.Fatalf("扩容到 15 后剩余 = %d，期望 14", rem)
	}
	d := svc.Status("std", FeatureReview)
	if d.Limit != 15 {
		t.Fatalf("扩容后 limit = %d，期望 15", d.Limit)
	}
	// 15 → 5：降额也应立即收敛（已用 1，剩余 4）
	setCfg(t, db, "quota.std.review_per_month", 5)
	if rem := svc.Remaining("std", FeatureReview); rem != 4 {
		t.Fatalf("降额到 5 后剩余 = %d，期望 4", rem)
	}
}

func TestMonthBoundaryIgnoresPreviousWallet(t *testing.T) {
	svc, db := setup(t)
	grant(t, db, "std", "std_monthly", 30)
	// 上个月的钱包余额 0（已用尽）
	prev := time.Now().UTC().AddDate(0, -1, 0).Format("2006-01") + "-01"
	if _, err := db.Exec(`INSERT INTO quota_wallets(account_id,kind,period_start,balance,cap,updated_at)
		VALUES('std','review',?,0,3,?)`, prev, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if rem := svc.Remaining("std", FeatureReview); rem != 3 {
		t.Fatalf("新的自然月应重新有 3 次，实际 %d", rem)
	}
}

func TestFreeLifetimeReviewAndPaywall(t *testing.T) {
	svc, db := setup(t)
	setCfg(t, db, "quota.free.review_total", 1) // r90：机制测试钉住配额（默认值已改 50）
	addAccount(t, db, "free")
	if _, err := svc.Consume("free", FeatureReview, "rv_free_1"); err != nil {
		t.Fatalf("免费首场应成功: %v", err)
	}
	if _, err := svc.Consume("free", FeatureReview, "rv_free_2"); err == nil {
		t.Fatal("免费第二场应被拒")
	} else {
		mustCode(t, err, CodePaywallRequired)
	}
	svc.Refund("free", FeatureReview, "rv_free_1")
	if _, err := svc.Consume("free", FeatureReview, "rv_free_3"); err != nil {
		t.Fatalf("退款后应能再用: %v", err)
	}

	// Brag 默认不含完整评审（quota.brag.review_* = 0）
	grant(t, db, "brag", "brag_monthly", 30)
	if _, err := svc.Consume("brag", FeatureReview, "rv_brag_1"); err == nil {
		t.Fatal("Brag 默认不应有完整评审")
	} else {
		mustCode(t, err, CodePaywallRequired)
	}
	// 把 Brag 的 review_per_month 调到 2 → 立即生效（不再硬编码 402）
	setCfg(t, db, "quota.brag.review_per_month", 2)
	if _, err := svc.Consume("brag", FeatureReview, "rv_brag_2"); err != nil {
		t.Fatalf("配置放开后 Brag 应能用: %v", err)
	}
	if _, err := svc.Consume("brag", FeatureReview, "rv_brag_3"); err != nil {
		t.Fatalf("Brag 第 2 次应成功: %v", err)
	}
	if _, err := svc.Consume("brag", FeatureReview, "rv_brag_4"); err == nil {
		t.Fatal("Brag 第 3 次应被拒")
	}
}

/* ---------- coach（brag_coach_versions 日/月计数，r45a） ---------- */

func addCoachCard(t *testing.T, db *sql.DB, acc, noteID string, at time.Time) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO brag_coach_versions
		(id,thread_id,account_id,note_id,version,source,input_json,output_json,edited_text,idem_key,prompt_version,model,status,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		"bcv_"+noteID, "bct_"+acc, acc, noteID,
		at.UTC().UnixNano()/1e6*1000+int64(noteID[len(noteID)-1]), "ai", "{}", "{}", "", "", "", "", "done",
		at.UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

func TestCoachDailyAndMonthlyCaps(t *testing.T) {
	svc, db := setup(t)
	grant(t, db, "brag", "brag_monthly", 30)
	// 日上限 2、月上限 50（默认）
	setCfg(t, db, "quota.brag.coach_per_day", 2)
	setCfg(t, db, "quota.brag.coach_per_month", 50)
	now := time.Now().UTC()
	addCoachCard(t, db, "brag", "n1", now)
	addCoachCard(t, db, "brag", "n2", now)
	if _, err := svc.Consume("brag", FeatureCoach, "coach_1"); err == nil {
		t.Fatal("日上限 2 已满，应被拒")
	} else {
		mustCode(t, err, CodeQuotaExceeded)
		ee, _ := AsError(err)
		if ee.Period != PeriodDay {
			t.Fatalf("应命中日上限，period=%s", ee.Period)
		}
	}
	// 日上限 3 → 下一次通过（月上限仍 50）
	setCfg(t, db, "quota.brag.coach_per_day", 3)
	if _, err := svc.Consume("brag", FeatureCoach, "coach_2"); err != nil {
		t.Fatalf("日上限调大后应通过: %v", err)
	}
	// 月上限 2 → 下一次被月上限拒（同一自然月已有 2 行；consume 只写 ledger 不写卡片，
	// 所以月计数仍按 2 行算，再生成前 ShouldFail）
	setCfg(t, db, "quota.brag.coach_per_month", 2)
	if _, err := svc.Consume("brag", FeatureCoach, "coach_3"); err == nil {
		t.Fatal("月上限 2 已满，应被拒")
	} else {
		ee, _ := AsError(err)
		if ee.Period != PeriodMonth {
			t.Fatalf("应命中月上限，period=%s", ee.Period)
		}
	}
	// 月上限 60（验收口径 50→60）：月计数 2 < 60，日计数 2 < 10 → 下一次通过
	setCfg(t, db, "quota.brag.coach_per_month", 60)
	setCfg(t, db, "quota.brag.coach_per_day", 10)
	d, err := svc.Consume("brag", FeatureCoach, "coach_4")
	if err != nil {
		t.Fatalf("月上限 60 后应通过: %v", err)
	}
	if d.Limits[PeriodMonth] != 60 {
		t.Fatalf("decision month limit = %d，期望 60", d.Limits[PeriodMonth])
	}
	// 上个月的卡片不计入本月
	prev := time.Now().UTC().AddDate(0, -1, -5)
	addCoachCard(t, db, "brag", "n_prev", prev)
	if got := svc.Status("brag", FeatureCoach).RemainingBy[PeriodMonth]; got != 58 {
		t.Fatalf("上月卡片不应计入本月：月剩余 = %d，期望 58", got)
	}
	// 退款写 audit ledger（不改卡片行）
	svc.Refund("brag", FeatureCoach, "coach_4")
	var refunds int
	_ = db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE account_id='brag' AND kind='coach' AND reason='refund'`).Scan(&refunds)
	if refunds != 1 {
		t.Fatalf("coach refund ledger = %d，期望 1", refunds)
	}
}

func TestCoachFreeTierDailyCap(t *testing.T) {
	svc, db := setup(t)
	addAccount(t, db, "free")
	// 免费默认 5 次/月 + 10 次/日；日上限收紧到 1
	setCfg(t, db, "quota.free.coach_per_day", 1)
	now := time.Now().UTC()
	addCoachCard(t, db, "free", "f1", now)
	if _, err := svc.Consume("free", FeatureCoach, "c_free"); err == nil {
		t.Fatal("免费日上限 1 已满，应被拒")
	}
}

/* ---------- discovery / mining ---------- */

func TestDiscoveryTotalAndDaily(t *testing.T) {
	svc, db := setup(t)
	addAccount(t, db, "acc")
	setCfg(t, db, "quota.discovery.total", 2)
	setCfg(t, db, "quota.discovery.daily", 1)
	if _, err := svc.Consume("acc", FeatureDiscovery, "d1"); err != nil {
		t.Fatalf("首次应成功: %v", err)
	}
	if _, err := svc.Consume("acc", FeatureDiscovery, "d2"); err == nil {
		t.Fatal("当日第 2 次应被日预算拒")
	} else {
		ee, _ := AsError(err)
		if ee.Period != PeriodDay {
			t.Fatalf("应命中日预算，period=%s", ee.Period)
		}
	}
	// 日预算放宽 → 第 2 次成功；第 3 次命中终身总预算
	setCfg(t, db, "quota.discovery.daily", 20)
	if _, err := svc.Consume("acc", FeatureDiscovery, "d3"); err != nil {
		t.Fatalf("日预算放宽后应成功: %v", err)
	}
	if _, err := svc.Consume("acc", FeatureDiscovery, "d4"); err == nil {
		t.Fatal("总预算 2 已满，应被拒")
	} else {
		ee, _ := AsError(err)
		if ee.Period != PeriodLifetime {
			t.Fatalf("应命中终身总预算，period=%s", ee.Period)
		}
	}
	// 退款恢复一次
	svc.Refund("acc", FeatureDiscovery, "d3")
	if rem := svc.Remaining("acc", FeatureDiscovery); rem != 1 {
		// 总预算 2 次已用 − d3 退款 = 1
		t.Fatalf("退款后总剩余 = %d，期望 1", rem)
	}
}

func TestMiningMonthlyCap(t *testing.T) {
	svc, db := setup(t)
	addAccount(t, db, "acc")
	setCfg(t, db, "quota.mining.per_month", 2)
	if _, err := svc.Consume("acc", FeatureMining, "m1"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Consume("acc", FeatureMining, "m2"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Consume("acc", FeatureMining, "m3"); err == nil {
		t.Fatal("月上限 2 已满，应被拒")
	} else {
		mustCode(t, err, CodeQuotaExceeded)
	}
	svc.Refund("acc", FeatureMining, "m2")
	if rem := svc.Remaining("acc", FeatureMining); rem != 1 {
		t.Fatalf("退款后剩余 = %d，期望 1", rem)
	}
}

/* ---------- merge / feature ---------- */

func TestMergeGate(t *testing.T) {
	svc, db := setup(t)
	addAccount(t, db, "free")
	if _, err := svc.Check("free", FeatureMerge); err == nil {
		t.Fatal("free 不应能 merge")
	} else {
		mustCode(t, err, CodePaywallRequired)
	}
	grant(t, db, "brag", "brag_monthly", 30)
	if _, err := svc.Check("brag", FeatureMerge); err == nil {
		t.Fatal("brag 默认不应能 merge")
	} else {
		mustCode(t, err, CodePaywallRequired)
	}
	// merge_requires_standard=false → brag 可用
	setCfg(t, db, "feature.merge_requires_standard", false)
	if _, err := svc.Check("brag", FeatureMerge); err != nil {
		t.Fatalf("放开后 brag 应能 merge: %v", err)
	}
	grant(t, db, "std", "std_monthly", 30)
	if _, err := svc.Check("std", FeatureMerge); err != nil {
		t.Fatalf("standard 应能 merge: %v", err)
	}
	// 总开关关闭 → FEATURE_DISABLED（即使 standard）
	setCfg(t, db, "feature.merge", false)
	if _, err := svc.Check("std", FeatureMerge); err == nil {
		t.Fatal("总开关关闭后不应能 merge")
	} else {
		mustCode(t, err, CodeFeatureDisabled)
	}
}

func TestFeatureSwitchesAndPackSize(t *testing.T) {
	svc, db := setup(t)
	if !svc.Enabled("feature.light_align") || !svc.Enabled("feature.student_mode") {
		t.Fatal("默认开关应为 true")
	}
	setCfg(t, db, "feature.light_align", false)
	if svc.Enabled("feature.light_align") {
		t.Fatal("关闭后应立即读到 false")
	}
	if svc.PackSize() != 5 {
		t.Fatalf("面试包默认 size = %d，期望 5", svc.PackSize())
	}
	setCfg(t, db, "quota.interview_pack.size", 12)
	if svc.PackSize() != 12 {
		t.Fatalf("改 size 后 = %d，期望 12", svc.PackSize())
	}
}

func TestQuotaKeyRules(t *testing.T) {
	cases := [][3]string{
		{"brag", FeatureReview, PeriodMonth},
		{"std", FeatureCoach, PeriodDay},
		{"free", FeatureDirection, PeriodLifetime},
	}
	want := []string{"quota.brag.review_per_month", "quota.std.coach_per_day", "quota.free.direction_total"}
	for i, c := range cases {
		if got := Key(c[0], c[1], c[2]); got != want[i] {
			t.Fatalf("Key(%v) = %s，期望 %s", c, got, want[i])
		}
	}
	if got := Key("brag", FeatureDiscovery, PeriodDay); got != "quota.discovery.daily" {
		t.Fatalf("discovery day key = %s", got)
	}
	if got := Key("brag", FeatureMining, PeriodMonth); got != "quota.mining.per_month" {
		t.Fatalf("mining key = %s", got)
	}
}

/* ---------- r20：review_single 单次包回退 ---------- */

func TestReviewPackFallbackAfterMonthlyExhausted(t *testing.T) {
	svc, db := setup(t)
	grant(t, db, "packuser", "std_monthly", 30)
	// 标准档月额度 3 次；先买 2 个单次包 credit。
	for i := 0; i < 2; i++ {
		if err := svc.AddPackCredit("packuser", FeatureReviewPack, 1, "buy_pack_"+string(rune('a'+i)), "review_single"); err != nil {
			t.Fatal(err)
		}
	}
	if rem := svc.ReviewPackRemaining("packuser"); rem != 2 {
		t.Fatalf("review_pack = %d，期望 2", rem)
	}
	// 3 次月额度 + 2 次单次包：前 3 次扣月额度，第 4/5 次回退单次包。
	for i := 0; i < 3; i++ {
		dec, source, err := svc.ConsumeReview("packuser", "rv_q_"+string(rune('a'+i)))
		if err != nil || source != "quota" {
			t.Fatalf("第 %d 次应扣月额度：source=%s err=%v dec=%+v", i+1, source, err, dec)
		}
	}
	for i := 0; i < 2; i++ {
		dec, source, err := svc.ConsumeReview("packuser", "rv_p_"+string(rune('a'+i)))
		if err != nil || source != "review_pack" {
			t.Fatalf("第 %d 次单次包应回退：source=%s err=%v dec=%+v", i+1, source, err, dec)
		}
		if dec.Period != PeriodLifetime {
			t.Fatalf("单次包 period = %s，期望 lifetime", dec.Period)
		}
	}
	if rem := svc.ReviewPackRemaining("packuser"); rem != 0 {
		t.Fatalf("两包用完后 review_pack = %d", rem)
	}
	if _, _, err := svc.ConsumeReview("packuser", "rv_p_c"); err == nil {
		t.Fatal("月额度 + 单次包都用完后应被拒")
	} else {
		mustCode(t, err, CodeQuotaExceeded)
	}
	// 失败退款：只退真正消耗的那一单（幂等）。
	svc.RefundReviewPack("packuser", "rv_p_a")
	if rem := svc.ReviewPackRemaining("packuser"); rem != 1 {
		t.Fatalf("退款后 review_pack = %d，期望 1", rem)
	}
	svc.RefundReviewPack("packuser", "rv_p_a")
	if rem := svc.ReviewPackRemaining("packuser"); rem != 1 {
		t.Fatalf("重复退款后 review_pack = %d，期望 1", rem)
	}
	// 没消耗单次包的 ref 不应凭空退款。
	svc.RefundReviewPack("packuser", "rv_q_a")
	if rem := svc.ReviewPackRemaining("packuser"); rem != 1 {
		t.Fatalf("未消耗 ref 退款不应加次数，实际 %d", rem)
	}
}

func TestReviewPackFallbackForFreeAfterLifetime(t *testing.T) {
	svc, db := setup(t)
	setCfg(t, db, "quota.free.review_total", 1) // r90：钉住配额
	addAccount(t, db, "freepack")
	// 免费终身评审默认 1 次；用完后用单次包。
	if _, source, err := svc.ConsumeReview("freepack", "rv_free_q"); err != nil || source != "quota" {
		t.Fatalf("免费首场应扣终身额度：source=%s err=%v", source, err)
	}
	if _, _, err := svc.ConsumeReview("freepack", "rv_free_x"); err == nil {
		t.Fatal("免费额度用完且无单次包时应 PAYWALL_REQUIRED")
	} else {
		mustCode(t, err, CodePaywallRequired)
	}
	if err := svc.AddPackCredit("freepack", FeatureReviewPack, 1, "buy_free_pack", ""); err != nil {
		t.Fatal(err)
	}
	if _, source, err := svc.ConsumeReview("freepack", "rv_free_p"); err != nil || source != "review_pack" {
		t.Fatalf("免费额度用尽后应回退单次包：source=%s err=%v", source, err)
	}
}

// 通用 Consume 也必须能在 review 额度用尽后回退 review_pack（防止非 resume 调用方绕过）。
func TestConsumeReviewFallsBackForGenericCallers(t *testing.T) {
	svc, db := setup(t)
	setCfg(t, db, "quota.free.review_total", 1) // r90：钉住配额
	addAccount(t, db, "genericpack")
	if _, err := svc.Consume("genericpack", FeatureReview, "g_free_1"); err != nil {
		t.Fatalf("免费首场: %v", err)
	}
	if err := svc.AddPackCredit("genericpack", FeatureReviewPack, 1, "g_buy_1", ""); err != nil {
		t.Fatal(err)
	}
	dec, err := svc.Consume("genericpack", FeatureReview, "g_pack_1")
	if err != nil {
		t.Fatalf("通用 Consume 应回退单次包: %v", err)
	}
	if dec.Period != PeriodLifetime || dec.Remaining != 0 {
		t.Fatalf("回退决策 = %+v", dec)
	}
	// 通用 Refund 也应识别“扣的是单次包”，只退 credit，不补月额度。
	normalBefore := svc.Remaining("genericpack", FeatureReview)
	svc.Refund("genericpack", FeatureReview, "g_pack_1")
	if rem := svc.ReviewPackRemaining("genericpack"); rem != 1 {
		t.Fatalf("通用 Refund 后 review_pack = %d，期望 1", rem)
	}
	if normalAfter := svc.Remaining("genericpack", FeatureReview); normalAfter != normalBefore {
		t.Fatalf("扣单次包后退款不应补月额度：before=%d after=%d", normalBefore, normalAfter)
	}
}

/* ---------- r46b：邀请码 SKU grants 覆盖 tier 月配额 ---------- */

func addInviteEnt(t *testing.T, db *sql.DB, acc, sku string, days int) {
	t.Helper()
	addAccount(t, db, acc)
	now := time.Now().UTC()
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES(?,?,?,'invite',1,?,?)`, "ent_inv_"+acc+"_"+sku, acc, sku,
		now.Add(time.Duration(days)*24*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

func TestInviteSKUGrantsAddToTierQuota(t *testing.T) {
	svc, db := setup(t)
	// tier 月配额设 7（用于证明 invite SKU grants 覆盖；也证明付费账号仍读 tier）。
	setCfg(t, db, "quota.std.review_per_month", 7)

	// 自定义渠道 SKU：review=5。
	items := configcatalog.DefaultCatalogSKUs()
	items = append(items, configcatalog.CatalogSKU{
		ID: "std_channel_a", Name: "渠道 A 标准版", Kind: "subscription", Tier: "standard",
		Price: 0, Currency: "USD", PeriodDays: 30, Active: true,
		Grants: map[string]int{"review": 5, "generate": 2, "coach": 20},
	})
	raw, _ := json.Marshal(items)
	if _, err := db.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(raw), time.Now().UTC().Format(time.RFC3339), configcatalog.SKUsKey); err != nil {
		t.Fatal(err)
	}

	// 1) 邀请码 SKU=std_monthly（review=3）→ 3，而不是 tier 的 7。
	addInviteEnt(t, db, "inv_std", "std_monthly", 30)
	st := svc.Status("inv_std", FeatureReview)
	if got := st.Limits[PeriodMonth]; got != 3 {
		t.Fatalf("std_monthly invite limit=%d，期望 3（base free 0 + SKU 3）", got)
	}
	if got := st.RemainingBy[PeriodMonth]; got != 3 {
		t.Fatalf("std_monthly invite remaining=%d，期望 3", got)
	}

	// 2) 邀请码 SKU=自定义 std_channel_a（review=5）→ 5；tier 仍 standard。
	addInviteEnt(t, db, "inv_chan", "std_channel_a", 30)
	if tier, err := svc.Tier("inv_chan"); err != nil || tier != "standard" {
		t.Fatalf("自定义渠道 SKU tier=%s err=%v", tier, err)
	}
	if got := svc.Status("inv_chan", FeatureReview).Limits[PeriodMonth]; got != 5 {
		t.Fatalf("std_channel_a limit=%d，期望 5（base free 0 + 5）", got)
	}
	if got := svc.Remaining("inv_chan", FeatureReview); got != 5 {
		t.Fatalf("std_channel_a remaining=%d，期望 5", got)
	}

	// 3) 普通付费 std_monthly（source!=invite）不受邀请 SKU grants 影响 → tier 7。
	grant(t, db, "paid_std", "std_monthly", 30)
	if got := svc.Status("paid_std", FeatureReview).Limits[PeriodMonth]; got != 7 {
		t.Fatalf("付费账号 limit=%d，期望 tier 7", got)
	}

	// 4) legacy gray 邀请仍走 grayGrant（catalog.gray_sku.grants.review=3），不被覆盖。
	addInviteEnt(t, db, "inv_gray", "gray_invite_30d", 30)
	if got := svc.Status("inv_gray", FeatureReview).Limits[PeriodMonth]; got != 3 {
		t.Fatalf("legacy gray limit=%d，期望 3（base free 0 + gray 3）", got)
	}
}
