package invite

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/store"
)

func setup(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "invite.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if n := configcatalog.Seed(st.DB); n < 80 {
		t.Fatalf("config seed=%d，期望 >=80（种子不完整）", n)
	}
	// r90：免费基数默认改 50（测试期不设墙）。本包各用例按「旧基数」断言分层合成机制——
	// 显式钉住免费基数，使断言不随默认值漂移。
	legacy := map[string]int{
		"quota.free.review_total": 1, "quota.free.generate_per_month": 0,
		"quota.free.organize_per_month": 0, "quota.free.coach_per_month": 0,
		"quota.free.coach_per_day": 0, "quota.free.mining_deep_per_month": 1,
		"quota.free.direction_total": 1, "quota.free.align_per_month": 0,
		"quota.free.diag_per_month": 0, "quota.free.tailor_per_month": 1,
		"quota.free.interview_full_total": 1, "quota.free.interview_quick_total": 1,
		"quota.std.review_per_month": 0, "quota.std.generate_per_month": 0,
		"quota.std.organize_per_month": 0, "quota.std.coach_per_month": 0,
		"quota.std.coach_per_day": 0, "quota.std.align_per_month": 0,
		"quota.std.diag_per_month": 0, "quota.std.tailor_per_month": 0,
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for k, v := range legacy {
		b, _ := json.Marshal(v)
		if _, err := st.DB.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES(?,?,?)
			ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json, updated_at=excluded.updated_at`,
			k, string(b), now); err != nil {
			t.Fatalf("钉住 %s: %v", k, err)
		}
	}
	return New(st.DB), st.DB
}

func addAccount(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES(?,?,?,?)`,
		id, id+"@test.local", now, now); err != nil {
		t.Fatal(err)
	}
}

func setCfg(t *testing.T, db *sql.DB, key string, val any) {
	t.Helper()
	b, _ := json.Marshal(val)
	if _, err := db.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(b), time.Now().UTC().Format(time.RFC3339), key); err != nil {
		t.Fatalf("set %s: %v", key, err)
	}
}

func mustCode(t *testing.T, err error, code string) {
	t.Helper()
	e, ok := AsError(err)
	if !ok {
		t.Fatalf("期望 *invite.Error(%s)，实际 %#v", code, err)
	}
	if e.Code != code {
		t.Fatalf("错误码 = %s，期望 %s（%s）", e.Code, code, e.Msg)
	}
}

func hoursBetween(a, b time.Time) float64 { return b.Sub(a).Hours() }

// 生成 → 兑换：30 天（来自灰度 SKU period_days）、tier=standard、七项配额 3/3/2/1/1/10/1；
// 不写 purchases；重复兑换幂等。同时覆盖「码生成 / 重复 / entitlement 30 天」。
func TestGenerateRedeem30DaysAndQuotas(t *testing.T) {
	svc, db := setup(t)
	codes, err := svc.Generate("admin", 2, 0, 0, "reddit-batch", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 2 {
		t.Fatalf("生成 %d 个码，期望 2", len(codes))
	}
	if codes[0].Code == codes[1].Code {
		t.Fatal("批量生成出现重复码")
	}
	if codes[0].GrantDays != 30 {
		t.Fatalf("默认天数 = %d，期望 30（来自 catalog.gray_sku.period_days）", codes[0].GrantDays)
	}
	if len(CanonicalKey(codes[0].Code)) != 10 {
		t.Fatalf("码归一化长度 = %d（%s）", len(CanonicalKey(codes[0].Code)), codes[0].Code)
	}
	var audits int
	_ = db.QueryRow(`SELECT COUNT(*) FROM admin_audit WHERE action='invite_generate'`).Scan(&audits)
	if audits != 1 {
		t.Fatalf("admin_audit invite_generate = %d，期望 1", audits)
	}

	addAccount(t, db, "acc1")
	before := time.Now().UTC()
	res, err := svc.Redeem("acc1", codes[0].Code)
	if err != nil {
		t.Fatal(err)
	}
	if res.AlreadyActive {
		t.Fatal("首次兑换不应 already_active")
	}
	if res.SKU != "gray_invite_30d" || res.Days != 30 {
		t.Fatalf("兑换结果 = %+v，期望 sku=gray_invite_30d days=30", res)
	}
	exp, err := time.Parse(time.RFC3339, res.ExpiresAt)
	if err != nil {
		t.Fatalf("expires_at 非法: %v", err)
	}
	if h := hoursBetween(before, exp); h < 719 || h > 721 {
		t.Fatalf("权益时长 = %.1f 小时，期望约 720（30 天）", h)
	}
	// 只写 entitlements：不写 purchases、不扣钱。
	var purchases int
	_ = db.QueryRow(`SELECT COUNT(*) FROM purchases`).Scan(&purchases)
	if purchases != 0 {
		t.Fatalf("兑换写入了 %d 条 purchases（应为 0）", purchases)
	}
	var sku, source string
	if err := db.QueryRow(`SELECT sku, source FROM entitlements WHERE account_id='acc1'`).Scan(&sku, &source); err != nil {
		t.Fatal(err)
	}
	if sku != "gray_invite_30d" || source != "invite" {
		t.Fatalf("entitlement = %s/%s，期望 gray_invite_30d/invite", sku, source)
	}
	ent := entitlements.New(db)
	if tier, _ := ent.Tier("acc1"); tier != "standard" {
		t.Fatalf("tier = %s，期望 standard", tier)
	}
	want := map[string]int{
		"review": 3, "generate": 3, "align": 2, "diag": 1, "direction": 1, "coach": 10, "organize": 1,
	}
	features := map[string]string{
		"review": entitlements.FeatureReview, "generate": entitlements.FeatureGenerate,
		"align": entitlements.FeatureAlign, "diag": entitlements.FeatureDiag,
		"direction": entitlements.FeatureDirection, "coach": entitlements.FeatureCoach,
		"organize": entitlements.FeatureOrganize,
	}
	for name, feature := range features {
		dec := ent.Status("acc1", feature)
		if dec.Limit != want[name] {
			t.Fatalf("%s 配额 limit = %d，期望 %d（%+v）", name, dec.Limit, want[name], dec)
		}
		if dec.Remaining != want[name] {
			t.Fatalf("%s 剩余 = %d，期望 %d", name, dec.Remaining, want[name])
		}
	}
	// 重复兑换同一码：幂等返回已激活，不新增权益。
	res2, err := svc.Redeem("acc1", "  "+lowerDashes(codes[0].Code)+" ")
	if err != nil {
		t.Fatalf("重复兑换应幂等成功: %v", err)
	}
	if !res2.AlreadyActive || res2.SKU != "gray_invite_30d" {
		t.Fatalf("重复兑换 = %+v，期望 already_active=true sku=gray_invite_30d", res2)
	}
	var ents int
	_ = db.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id='acc1'`).Scan(&ents)
	if ents != 1 {
		t.Fatalf("重复兑换后权益行 = %d，期望 1", ents)
	}
}

func lowerDashes(s string) string {
	out := []rune(s)
	for i, r := range out {
		if r >= 'A' && r <= 'Z' {
			out[i] = r + 32
		}
	}
	return string(out)
}

// 过期 / 已用 / 撤销 / 超用 / 不存在 / 空码：必须给明确错误码（不是同一句“失败”）。
func TestRedeemErrors(t *testing.T) {
	svc, db := setup(t)
	addAccount(t, db, "a")
	addAccount(t, db, "b")

	if _, err := svc.Redeem("a", ""); err == nil {
		t.Fatal("空码应报错")
	} else {
		mustCode(t, err, CodeRequired)
	}
	if _, err := svc.Redeem("a", "PP-ZZZZ-ZZZZ"); err == nil {
		t.Fatal("不存在的码应报错")
	} else {
		mustCode(t, err, CodeNotFound)
	}

	// 已用：a 兑换后 b 再用。
	codes, err := svc.Generate("admin", 3, 10, 0, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Redeem("a", codes[0].Code); err != nil {
		t.Fatal(err)
	}
	_, err = svc.Redeem("b", codes[0].Code)
	mustCode(t, err, CodeUsed)

	// 撤销：生成后撤销 → 兑换报撤销。
	if _, err := svc.Revoke("admin", codes[1].Code, "test"); err != nil {
		t.Fatal(err)
	}
	_, err = svc.Redeem("b", codes[1].Code)
	mustCode(t, err, CodeRevoked)
	// 撤销幂等。
	if _, err := svc.Revoke("admin", codes[1].Code, "again"); err != nil {
		t.Fatalf("重复撤销应幂等: %v", err)
	}

	// 过期：把码的 expires_at 改到过去。
	past := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	if _, err := db.Exec(`UPDATE invite_codes SET expires_at=? WHERE code=?`, past, codes[2].Code); err != nil {
		t.Fatal(err)
	}
	_, err = svc.Redeem("b", codes[2].Code)
	mustCode(t, err, CodeExpired)

	// 超用（历史/并发留下的已用尽码）：max_uses=1、used_count=1、used_by=别人。
	if _, err := db.Exec(`INSERT INTO invite_codes(code,max_uses,used_count,used_by,used_at,grant_days,expires_at,note,created_by,created_at,revoked_at)
		VALUES('PP-USED-CODE',1,1,'other','2026-11-01T00:00:00Z',30,'','','admin','2026-11-01T00:00:00Z','')`); err != nil {
		t.Fatal(err)
	}
	_, err = svc.Redeem("b", "ppusedcode")
	mustCode(t, err, CodeUsed)
}

// 管理员改 catalog.skus 的 gray_invite：天数/次数/active 立即生效；码可显式指定天数。
// 旧 catalog.gray_sku 只作为新目录缺失时的兼容回退（冲突时新目录优先）。
func setCatalogInvite(t *testing.T, db *sql.DB, days int, grants map[string]int, active bool) {
	t.Helper()
	items := configcatalog.LoadCatalogSKUs(db)
	found := false
	for i := range items {
		if items[i].ID == configcatalog.InviteSKUID {
			items[i].PeriodDays = days
			items[i].Grants = grants
			items[i].Active = active
			found = true
		}
	}
	if !found {
		t.Fatal("catalog.skus 缺 gray_invite")
	}
	raw, _ := json.Marshal(items)
	setCfg(t, db, configcatalog.SKUsKey, string(raw))
}

func TestGraySKUConfigDrivesDaysAndQuotas(t *testing.T) {
	svc, db := setup(t)
	addAccount(t, db, "g1")
	addAccount(t, db, "g2")
	setCatalogInvite(t, db, 7, map[string]int{"review": 5, "generate": 4, "align": 0, "diag": 2, "direction": 2, "coach": 6, "organize": 0}, true)

	codes, err := svc.Generate("admin", 2, 0, 0, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if codes[0].GrantDays != 7 {
		t.Fatalf("默认天数 = %d，期望 7（读 catalog.skus.gray_invite）", codes[0].GrantDays)
	}
	res, err := svc.Redeem("g1", codes[0].Code)
	if err != nil {
		t.Fatal(err)
	}
	if res.SKU != "gray_invite_7d" || res.Days != 7 {
		t.Fatalf("兑换 = %+v，期望 gray_invite_7d/7", res)
	}
	ent := entitlements.New(db)
	if dec := ent.Status("g1", entitlements.FeatureReview); dec.Limit != 5 {
		t.Fatalf("review limit = %d，期望 5（catalog.skus.gray_invite.grants）", dec.Limit)
	}
	if dec := ent.Status("g1", entitlements.FeatureAlign); dec.Remaining != 0 || dec.Limit != 0 {
		t.Fatalf("align 应为 0（不含）：%+v", dec)
	}

	// Admin 显式指定天数覆盖 SKU 默认。
	codes2, err := svc.Generate("admin", 1, 14, 0, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if codes2[0].GrantDays != 14 {
		t.Fatalf("显式天数 = %d，期望 14", codes2[0].GrantDays)
	}
	res2, err := svc.Redeem("g2", codes2[0].Code)
	if err != nil {
		t.Fatal(err)
	}
	if res2.SKU != "gray_invite_14d" {
		t.Fatalf("sku = %s，期望 gray_invite_14d", res2.SKU)
	}

	// active=false：停止新兑换（已激活权益不受影响）。
	setCatalogInvite(t, db, 7, map[string]int{"review": 5}, false)
	codes3, err := svc.Generate("admin", 1, 0, 0, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Redeem("g2", codes3[0].Code); err == nil {
		t.Fatal("active=false 时新兑换应被拒")
	} else {
		mustCode(t, err, CodeClosed)
	}
	if tier, _ := ent.Tier("g1"); tier != "standard" {
		t.Fatalf("已有邀请权益不应因 active=false 失效，tier=%s", tier)
	}
	// 已激活权益仍按发放时的邀请 SKU grants 读（active=false 只停新兑换，不回收/不降配额）。
	if dec := ent.Status("g1", entitlements.FeatureReview); dec.Limit != 5 {
		t.Fatalf("active=false 后已激活邀请权益 review limit = %d，期望 5（不回收）", dec.Limit)
	}
}

// 第二张码：从「已有邀请权益到期时间」续起，不吞掉剩余天数。
func TestRedeemExtendsFromLatestExpiry(t *testing.T) {
	svc, db := setup(t)
	addAccount(t, db, "ex")
	codes, err := svc.Generate("admin", 2, 30, 0, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	r1, err := svc.Redeem("ex", codes[0].Code)
	if err != nil {
		t.Fatal(err)
	}
	r2, err := svc.Redeem("ex", codes[1].Code)
	if err != nil {
		t.Fatal(err)
	}
	e1, _ := time.Parse(time.RFC3339, r1.ExpiresAt)
	e2, _ := time.Parse(time.RFC3339, r2.ExpiresAt)
	if d := hoursBetween(e1, e2); d < 719 || d > 721 {
		t.Fatalf("第二张码续期 = %.1f 小时，期望约 720", d)
	}
}

/* ---------- r46b：邀请码按权益 SKU / 渠道 ---------- */

func TestInviteBySKUStandardBragStudentAndLegacyGray(t *testing.T) {
	svc, db := setup(t)
	setCfg(t, db, "quota.free.coach_per_month", 5) // r90：本用例按旧基数 5 断言叠加
	ent := entitlements.New(db)
	addAccount(t, db, "acc_std")
	addAccount(t, db, "acc_brag")
	addAccount(t, db, "acc_student")
	addAccount(t, db, "acc_gray")

	// std_monthly：兑换后 entitlements.sku=std_monthly，tier=standard，review 月额度=std grants 3。
	codes, err := svc.Generate("admin", 1, 0, 0, "batch", "std_monthly", "reddit", "autumn")
	if err != nil {
		t.Fatal(err)
	}
	if codes[0].SKU != "std_monthly" || codes[0].GrantDays != 30 || codes[0].Channel != "reddit" || codes[0].Campaign != "autumn" {
		t.Fatalf("std code 字段不符: %+v", codes[0])
	}
	res, err := svc.Redeem("acc_std", codes[0].Code)
	if err != nil {
		t.Fatal(err)
	}
	if res.SKU != "std_monthly" || res.Tier != "standard" || res.Channel != "reddit" || res.Campaign != "autumn" {
		t.Fatalf("std redeem=%+v", res)
	}
	var gotSKU string
	_ = db.QueryRow(`SELECT sku FROM entitlements WHERE account_id='acc_std' AND source='invite'`).Scan(&gotSKU)
	if gotSKU != "std_monthly" {
		t.Fatalf("entitlements.sku=%q，期望 std_monthly（不是 gray 合成 ID）", gotSKU)
	}
	if lim := ent.Status("acc_std", entitlements.FeatureReview).Limits[entitlements.PeriodMonth]; lim != 3 {
		t.Fatalf("std review 月额度=%d，期望 3（base free 0 + invite 3）", lim)
	}
	// 列表带 SKU/渠道/批次。
	items, _ := svc.List(10, "")
	found := false
	for _, it := range items {
		if it.Code == codes[0].Code && it.SKU == "std_monthly" && it.Channel == "reddit" && it.Campaign == "autumn" {
			found = true
		}
	}
	if !found {
		t.Fatalf("列表缺 SKU/channel/campaign: %+v", items)
	}
	// 第二个账号再用同码 → 409。
	addAccount(t, db, "acc_other")
	if _, err := svc.Redeem("acc_other", codes[0].Code); err == nil {
		t.Fatal("同码第二次兑换应 409")
	} else if e, ok := AsError(err); !ok || e.Code != CodeUsed {
		t.Fatalf("同码二次兑换错误码=%v", err)
	}

	// brag_monthly：tier=brag，coach 月额度=50。
	bcodes, err := svc.Generate("admin", 1, 0, 0, "", "brag_monthly", "xhs", "")
	if err != nil {
		t.Fatal(err)
	}
	bres, err := svc.Redeem("acc_brag", bcodes[0].Code)
	if err != nil {
		t.Fatal(err)
	}
	if bres.SKU != "brag_monthly" || bres.Tier != "brag" {
		t.Fatalf("brag redeem=%+v", bres)
	}
	if lim := ent.Status("acc_brag", entitlements.FeatureCoach).Limits[entitlements.PeriodMonth]; lim != 55 {
		t.Fatalf("brag coach 月额度=%d，期望 55（免费 base 5 + invite 50）", lim)
	}

	// student_season：tier=standard + student_* grants（目录解析）。
	scodes, err := svc.Generate("admin", 1, 0, 0, "", "student_season", "", "")
	if err != nil {
		t.Fatal(err)
	}
	sres, err := svc.Redeem("acc_student", scodes[0].Code)
	if err != nil {
		t.Fatal(err)
	}
	if sres.SKU != "student_season" || sres.Tier != "standard" {
		t.Fatalf("student redeem=%+v", sres)
	}
	item, ok := configcatalog.LoadCatalogSKU(db, "student_season")
	if !ok || item.Tier != "standard" || item.Grants["student_review"] < 1 || item.Grants["student_roundtable"] < 1 {
		t.Fatalf("student_season 目录不符: %+v ok=%v", item, ok)
	}

	// 旧码（无 sku_id）仍按 gray 发放。
	gcodes, err := svc.Generate("admin", 1, 0, 0, "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if gcodes[0].SKU != "" {
		t.Fatalf("旧码 sku_id 应为空: %+v", gcodes[0])
	}
	gres, err := svc.Redeem("acc_gray", gcodes[0].Code)
	if err != nil {
		t.Fatal(err)
	}
	if (!strings.HasPrefix(gres.SKU, "gray_invite") && !strings.HasPrefix(gres.SKU, "std_invite")) || gres.Tier != "standard" {
		t.Fatalf("旧 gray redeem=%+v", gres)
	}
}

func TestInviteGenerateRejectsBadSKU(t *testing.T) {
	svc, _ := setup(t)
	if _, err := svc.Generate("admin", 1, 0, 0, "", "no_such_sku", "", ""); err == nil {
		t.Fatal("无效 SKU 应 400")
	} else if e, ok := AsError(err); !ok || e.Code != CodeBadSKU || e.HTTP != 400 {
		t.Fatalf("无效 SKU 错误=%v", err)
	}
	// one_off（interview_pack）不允许做邀请码。
	if _, err := svc.Generate("admin", 1, 0, 0, "", "interview_pack", "", ""); err == nil {
		t.Fatal("one_off SKU 应被拒绝")
	} else if e, ok := AsError(err); !ok || e.Code != CodeBadSKU {
		t.Fatalf("one_off 错误=%v", err)
	}
}

/* ---------- r49：邀请批次 ---------- */

func TestInviteBatchesSwitchEntitlementsWithoutStacking(t *testing.T) {
	svc, db := setup(t)
	setCfg(t, db, "quota.free.coach_per_month", 5) // r90：本用例按旧基数 5 断言叠加
	ent := entitlements.New(db)
	a, err := svc.CreateBatch("admin", "A-标准", "std_monthly", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.CreateBatch("admin", "B-Brag", "brag_monthly", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if a.SKU != "std_monthly" || a.Days != 30 || b.SKU != "brag_monthly" || b.Days != 30 {
		t.Fatalf("batches=%+v / %+v", a, b)
	}
	codesA, err := svc.GenerateInBatch("admin", a.ID, 1, 0, "")
	if err != nil || codesA[0].BatchID != a.ID || codesA[0].SKU != "std_monthly" {
		t.Fatalf("codesA=%+v err=%v", codesA, err)
	}
	addAccount(t, db, "acc_batch")
	if _, err := svc.Redeem("acc_batch", codesA[0].Code); err != nil {
		t.Fatal(err)
	}
	if got := ent.Status("acc_batch", entitlements.FeatureReview).Limits[entitlements.PeriodMonth]; got != 3 {
		t.Fatalf("A review=%d，期望 3（base free 0 + A3）", got)
	}
	codesB, err := svc.GenerateInBatch("admin", b.ID, 1, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.Redeem("acc_batch", codesB[0].Code)
	if err != nil {
		t.Fatal(err)
	}
	if res.BatchID != b.ID || res.BatchName != "B-Brag" || res.Tier != "standard" {
		t.Fatalf("redeem B=%+v（standard 优先）", res)
	}
	// r49b：两条 invite 权益叠加，不清旧。
	var active, inactive int
	_ = db.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id='acc_batch' AND source='invite' AND active=1`).Scan(&active)
	_ = db.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id='acc_batch' AND source='invite' AND active=0`).Scan(&inactive)
	if active != 2 || inactive != 0 {
		t.Fatalf("invite active/inactive=%d/%d，期望 2/0（叠加）", active, inactive)
	}
	if got := ent.Status("acc_batch", entitlements.FeatureReview).Limits[entitlements.PeriodMonth]; got != 3 {
		t.Fatalf("A+B review=%d，期望 3（A3 + B0）", got)
	}
	if got := ent.Status("acc_batch", entitlements.FeatureCoach).Limits[entitlements.PeriodMonth]; got != 65 {
		t.Fatalf("A+B coach=%d，期望 65（免费 base 5 + A10 + B50）", got)
	}

	// 付费权益不被清零。
	addAccount(t, db, "acc_paid_batch")
	now := time.Now().UTC()
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES('ent_paid_b','acc_paid_batch','std_monthly','payment',1,?,?)`,
		now.Add(30*24*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	codesB2, _ := svc.GenerateInBatch("admin", b.ID, 1, 0, "")
	if _, err := svc.Redeem("acc_paid_batch", codesB2[0].Code); err != nil {
		t.Fatal(err)
	}
	var paidActive int
	_ = db.QueryRow(`SELECT active FROM entitlements WHERE id='ent_paid_b'`).Scan(&paidActive)
	if paidActive != 1 {
		t.Fatal("付费权益被批次兑换清零了")
	}
}

func TestInviteBatchInactiveAndLegacyCodes(t *testing.T) {
	svc, db := setup(t)
	b, err := svc.CreateBatch("admin", "停用批次", "std_monthly", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	codes, _ := svc.GenerateInBatch("admin", b.ID, 1, 0, "")
	if _, err := svc.SetBatchActive(b.ID, false, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GenerateInBatch("admin", b.ID, 1, 0, ""); err == nil {
		t.Fatal("停用批次不应能生成新码")
	} else if e, ok := AsError(err); !ok || e.Code != CodeBadBatch {
		t.Fatalf("停用批次错误=%v", err)
	}
	addAccount(t, db, "acc_b_inactive")
	if _, err := svc.Redeem("acc_b_inactive", codes[0].Code); err != nil {
		t.Fatalf("已发码应仍可兑: %v", err)
	}
	// 旧无批次码仍可兑。
	old, _ := svc.Generate("admin", 1, 0, 0, "", "", "", "")
	if old[0].BatchID != "" {
		t.Fatalf("旧码不应有 batch_id: %+v", old[0])
	}
	addAccount(t, db, "acc_old")
	if _, err := svc.Redeem("acc_old", old[0].Code); err != nil {
		t.Fatalf("旧码兑换失败: %v", err)
	}
}

/* ---------- r49b：邀请权益叠加 ---------- */

func TestInviteGrantsStackAdditively(t *testing.T) {
	svc, db := setup(t)
	ent := entitlements.New(db)
	// 自定义 SKU review=30；再加一路 A review=3。
	items := configcatalog.DefaultCatalogSKUs()
	items = append(items, configcatalog.CatalogSKU{
		ID: "std_review30", Name: "渠道30次", Kind: "subscription", Tier: "standard",
		Price: 0, Currency: "USD", PeriodDays: 30, Active: true,
		Grants: map[string]int{"review": 30},
	}, configcatalog.CatalogSKU{
		// 复制 gray_invite 后改名：ID 以 gray_invite_ 开头，但它是真实 catalog SKU，
		// 不能被 legacy gray 前缀兜底吞掉（用户实测 bug）。
		ID: "gray_invite_hejie_test", Name: "渠道自定义", Kind: "invite", Tier: "standard",
		Price: 0, Currency: "USD", PeriodDays: 30, Active: true,
		Grants: map[string]int{"review": 30},
	})
	raw, _ := json.Marshal(items)
	if _, err := db.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(raw), time.Now().UTC().Format(time.RFC3339), configcatalog.SKUsKey); err != nil {
		t.Fatal(err)
	}
	addAccount(t, db, "acc_stack")
	a, _ := svc.Generate("admin", 1, 0, 0, "", "std_monthly", "", "")
	if _, err := svc.Redeem("acc_stack", a[0].Code); err != nil {
		t.Fatal(err)
	}
	b, _ := svc.Generate("admin", 1, 0, 0, "", "std_review30", "", "")
	if _, err := svc.Redeem("acc_stack", b[0].Code); err != nil {
		t.Fatal(err)
	}
	if got := ent.Status("acc_stack", entitlements.FeatureReview).Limits[entitlements.PeriodMonth]; got != 33 {
		t.Fatalf("A+B review=%d，期望 33", got)
	}
	// 同码再次兑换幂等：总额不变，不新增权益。
	if _, err := svc.Redeem("acc_stack", a[0].Code); err != nil {
		t.Fatalf("同码重复兑换应幂等: %v", err)
	}
	var active int
	_ = db.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id='acc_stack' AND source='invite' AND active=1`).Scan(&active)
	if active != 2 {
		t.Fatalf("invite active=%d，期望 2（幂等不新增）", active)
	}
	if got := ent.Status("acc_stack", entitlements.FeatureReview).Limits[entitlements.PeriodMonth]; got != 33 {
		t.Fatalf("幂等后 review=%d，期望 33", got)
	}

	// 付费 std（base 7）+ 邀请 30 = 37；付费权益 active。
	setCfg(t, db, "quota.std.review_per_month", 7)
	addAccount(t, db, "acc_paid_stack")
	now := time.Now().UTC()
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES('ent_pay_stack','acc_paid_stack','std_monthly','payment',1,?,?)`,
		now.Add(30*24*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	c, _ := svc.Generate("admin", 1, 0, 0, "", "std_review30", "", "")
	if _, err := svc.Redeem("acc_paid_stack", c[0].Code); err != nil {
		t.Fatal(err)
	}
	if got := ent.Status("acc_paid_stack", entitlements.FeatureReview).Limits[entitlements.PeriodMonth]; got != 37 {
		t.Fatalf("paid+invite review=%d，期望 37", got)
	}
	var paidActive int
	_ = db.QueryRow(`SELECT active FROM entitlements WHERE id='ent_pay_stack'`).Scan(&paidActive)
	if paidActive != 1 {
		t.Fatal("付费权益被邀请兑换改了")
	}

	// 两条 legacy gray → 基础 + 2×gray grants（free review month base 0 → 6）。
	addAccount(t, db, "acc_gray2")
	g1, _ := svc.Generate("admin", 1, 0, 0, "", "", "", "")
	g2, _ := svc.Generate("admin", 1, 0, 0, "", "", "", "")
	_, _ = svc.Redeem("acc_gray2", g1[0].Code)
	_, _ = svc.Redeem("acc_gray2", g2[0].Code)
	if got := ent.Status("acc_gray2", entitlements.FeatureReview).Limits[entitlements.PeriodMonth]; got != 6 {
		t.Fatalf("2×gray review=%d，期望 6", got)
	}

	// 自定义 SKU ID 以 gray_invite_ 开头：必须精确匹配 catalog.skus，不能回退全局 gray 3。
	addAccount(t, db, "acc_gray_prefix_sku")
	gp, _ := svc.Generate("admin", 1, 0, 0, "", "gray_invite_hejie_test", "", "")
	if _, err := svc.Redeem("acc_gray_prefix_sku", gp[0].Code); err != nil {
		t.Fatal(err)
	}
	if got := ent.Status("acc_gray_prefix_sku", entitlements.FeatureReview).Limits[entitlements.PeriodMonth]; got != 30 {
		t.Fatalf("gray_invite_ 前缀自定义 SKU review=%d，期望 30（不是全局 gray 3）", got)
	}

	// 自定义 SKU grants 热更新 30→40，下一次 Status 立即 40。
	for i := range items {
		if items[i].ID == "std_review30" {
			items[i].Grants["review"] = 40
		}
	}
	raw, _ = json.Marshal(items)
	_, _ = db.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
		string(raw), time.Now().UTC().Format(time.RFC3339), configcatalog.SKUsKey)
	if got := ent.Status("acc_paid_stack", entitlements.FeatureReview).Limits[entitlements.PeriodMonth]; got != 47 {
		t.Fatalf("热更新后 paid+40=%d，期望 47", got)
	}
}
