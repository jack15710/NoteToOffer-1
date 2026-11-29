package interview

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/entitlements"
)

// r26：面试权益开始即扣 / 放弃不退 / 重进不重复 / full/quick/pack 分开 / seat 与提示词注入。
func grantIVSKU(t *testing.T, db *sql.DB, account, sku string) {
	t.Helper()
	now := time.Now().UTC()
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES(?,?,?,'test',1,?,?)`, "ent_"+account+"_"+sku, account, sku,
		now.Add(30*24*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

func createFull(t *testing.T, svc *Service, account, seat string) (string, map[string]any) {
	t.Helper()
	box, err := svc.Create(account, "free", CreateRequest{
		Mode: "live", Type: "standard", ResumeID: "ver_a", ResumeVersionID: "ver_a", Seat: seat,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sess, _ := box["session"].(map[string]any)
	sid, _ := sess["id"].(string)
	return sid, box
}

func quotaEnt(t *testing.T, box map[string]any) entitlements.InterviewEntitlement {
	t.Helper()
	switch v := box["entitlement"].(type) {
	case entitlements.InterviewEntitlement:
		return v
	case *entitlements.InterviewEntitlement:
		return *v
	case map[string]any:
		raw, _ := json.Marshal(v)
		var e entitlements.InterviewEntitlement
		_ = json.Unmarshal(raw, &e)
		return e
	}
	t.Fatalf("Create 未返回 entitlement：%+v", box)
	return entitlements.InterviewEntitlement{}
}

func TestCreateChargesAtStartAndAbandonNoRefund(t *testing.T) {
	svc, db := createP0Svc(t)
	sid, box := createFull(t, svc, "a1", "ruth")
	if sid == "" {
		t.Fatal("Create 未返回 session.id")
	}
	ent := quotaEnt(t, box)
	if ent.Full.Remaining != 0 || ent.Full.Limit != 2 || ent.Full.Source != entitlements.InterviewSourceFree {
		t.Fatalf("开面后返回权益 = %+v，期望 free 2/2 已扣到 0", ent.Full)
	}
	// 账本在“开始”就有一行，ref 绑定 session_id。
	var kind string
	if err := db.QueryRow(`SELECT kind FROM quota_ledger_entries WHERE account_id='a1' AND ref_id=? AND reason='spend'`, sid).Scan(&kind); err != nil {
		t.Fatalf("开始即扣未写账本: %v", err)
	}
	if kind != "interview_full_free" {
		t.Fatalf("账本 kind = %s，期望 interview_full_free", kind)
	}
	if left := svc.entitlements().ResolveInterview("a1").Full.Remaining; left != 0 {
		t.Fatalf("Create 后剩余 = %d，期望 0", left)
	}
	// 中途放弃：只改状态，不退款（不补回额度）。
	if _, err := db.Exec(`UPDATE interview_sessions SET state='abandoned', status='abandoned' WHERE id=?`, sid); err != nil {
		t.Fatal(err)
	}
	if left := svc.entitlements().ResolveInterview("a1").Full.Remaining; left != 0 {
		t.Fatalf("放弃后退回了额度：剩余 = %d", left)
	}
	var refund int
	_ = db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE account_id='a1' AND ref_id=? AND reason='refund'`, sid).Scan(&refund)
	if refund != 0 {
		t.Fatalf("放弃不应写退款账本，实际 %d 行", refund)
	}
	// 第二场完整面试：免费额度已用完。
	if _, err := svc.Create("a1", "free", CreateRequest{Mode: "live", Type: "standard", ResumeID: "ver_a", Seat: "ruth"}); err == nil {
		t.Fatal("免费额度用完后仍可再开完整面试")
	} else if code, _, _ := AsErr(err); code != "PAYWALL_REQUIRED" {
		t.Fatalf("免费额度用尽 code = %s，期望 PAYWALL_REQUIRED", code)
	}
}

func TestCreateQuickAndFullSeparate(t *testing.T) {
	svc, _ := createP0Svc(t)
	// 快面无简历豁免，只扣快面。
	qbox, err := svc.Create("a1", "free", CreateRequest{Mode: "quick", Type: "mini", Position: "Backend Engineer", Seat: "vera"})
	if err != nil {
		t.Fatalf("快面 Create: %v", err)
	}
	qent := quotaEnt(t, qbox)
	if qent.Quick.Remaining != 0 || qent.Full.Remaining != 2 {
		t.Fatalf("快面后权益 = quick %d full %d，期望 quick 0 / full 2", qent.Quick.Remaining, qent.Full.Remaining)
	}
	// 完整面试扣 full，不动 quick。
	fbox, err := svc.Create("a1", "free", CreateRequest{Mode: "live", Type: "standard", ResumeID: "ver_a", Seat: "dean"})
	if err != nil {
		t.Fatalf("完整 Create: %v", err)
	}
	fent := quotaEnt(t, fbox)
	if fent.Full.Remaining != 0 || fent.Quick.Remaining != 0 {
		t.Fatalf("完整后权益 = quick %d full %d，期望都 0", fent.Quick.Remaining, fent.Full.Remaining)
	}
	// 快面第二次失败，但 full 的失败/成功互不影响。
	if _, err := svc.Create("a1", "free", CreateRequest{Mode: "quick", Type: "mini", Position: "Backend Engineer"}); err == nil {
		t.Fatal("快面额度用完后仍可再开")
	}
}

func TestCreateSKUQuotaNoFreeStack(t *testing.T) {
	svc, db := createP0Svc(t)
	grantIVSKU(t, db, "a1", "std_monthly")
	if _, box := createFull(t, svc, "a1", "ruth"); quotaEnt(t, box).Source != entitlements.InterviewSourceSKU {
		t.Fatalf("标准会员开面 source = %s，期望 sku", quotaEnt(t, box).Source)
	}
	// SKU 1 次用尽：不得再吃免费终身 1 次。
	_, err := svc.Create("a1", "free", CreateRequest{Mode: "live", Type: "standard", ResumeID: "ver_a", Seat: "ruth"})
	if err == nil {
		t.Fatal("SKU 额度用尽后仍可开面——免费次数被叠加")
	}
	if code, _, _ := AsErr(err); code != "QUOTA_EXCEEDED" {
		t.Fatalf("标准会员额度用尽 code = %s，期望 QUOTA_EXCEEDED", code)
	}
}

func TestCreateBragFullZeroQuickOne(t *testing.T) {
	svc, db := createP0Svc(t)
	grantIVSKU(t, db, "a1", "brag_monthly")
	if _, err := svc.Create("a1", "free", CreateRequest{Mode: "live", Type: "standard", ResumeID: "ver_a", Seat: "ruth"}); err == nil {
		t.Fatal("Brag（interview_full:0）不应回退免费完整面试")
	}
	box, err := svc.Create("a1", "free", CreateRequest{Mode: "quick", Type: "mini", Position: "Backend Engineer", Seat: "sterling"})
	if err != nil {
		t.Fatalf("Brag 快面应可开: %v", err)
	}
	if q := quotaEnt(t, box); q.Quick.Remaining != 0 || q.Source != entitlements.InterviewSourceSKU {
		t.Fatalf("Brag 快面权益 = %+v", q)
	}
}

func TestCreatePackConsumedForFullOnly(t *testing.T) {
	svc, _ := createP0Svc(t)
	ent := svc.entitlements()
	if err := ent.AddPackCredit("a1", "interview_pack", 1, "buy_r26", "test"); err != nil {
		t.Fatal(err)
	}
	// 免费账号：完整面试先消耗包，免费终身 1 次保留。
	_, box := createFull(t, svc, "a1", "dean")
	if q := quotaEnt(t, box); q.PackLeft != 0 || q.Full.Remaining != 2 {
		t.Fatalf("包扣后 = pack %d free_full %d，期望 pack 0 / free 2", q.PackLeft, q.Full.Remaining)
	}
	// 快面不消耗包（此时包已 0，快面仍应成功）。
	if _, err := svc.Create("a1", "free", CreateRequest{Mode: "quick", Type: "mini", Position: "Backend Engineer"}); err != nil {
		t.Fatalf("快面应可开（不依赖面试包）: %v", err)
	}
	// 包用尽后完整面试回退免费 1 次。
	_, box2 := createFull(t, svc, "a1", "ruth")
	if q := quotaEnt(t, box2); q.Full.Remaining != 0 {
		t.Fatalf("回退免费后完整剩余 = %d，期望 0", q.Full.Remaining)
	}
	// 免费与包都用尽。
	if _, err := svc.Create("a1", "free", CreateRequest{Mode: "live", Type: "standard", ResumeID: "ver_a"}); err == nil {
		t.Fatal("包与免费都用尽后仍可开面")
	}
}

func TestCreateReentryDoesNotDoubleCharge(t *testing.T) {
	svc, db := createP0Svc(t)
	sid, _ := createFull(t, svc, "a1", "vera")
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE account_id='a1' AND ref_id=? AND reason='spend'`, sid).Scan(&n)
	if n != 1 {
		t.Fatalf("开面账本 = %d 行，期望 1", n)
	}
	// 重进房间 = Get/续场，不经过 Create；直接再调 consume（同一 ref）验证幂等。
	_, already, err := svc.entitlements().ConsumeInterview("a1", entitlements.FeatureInterviewFull, sid)
	if err != nil || !already {
		t.Fatalf("同一 session 重进应 already=true：err=%v already=%v", err, already)
	}
	if _, err := svc.Get("a1", sid); err != nil {
		t.Fatalf("Get 续场: %v", err)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE account_id='a1' AND ref_id=? AND reason='spend'`, sid).Scan(&n)
	if n != 1 {
		t.Fatalf("Get 后账本 = %d 行，期望仍为 1", n)
	}
}

func TestSeatPromptInjectionAndReport(t *testing.T) {
	svc, db := createP0Svc(t)
	// r28：评审资产绑定到「这份简历版本」（ver_a），不再按账号取最近 reported。
	ts := time.Now().UTC().Format(time.RFC3339)
	panel := `{"seats":{"vera":{"seat":"vera","expert_id":"INITIAL_INTERVIEWER","seat_name":"Vera · 测谎仪","description":"技术真实度优先","focus":"指标自相矛盾：营收翻倍但利润增长 10 倍","conclusion":"advance_with_reservations"}}}`
	findings := `[{"finding_id":"F001","seat":"vera","seats":["vera"],"type":"inconsistency","severity":"P1","problem":"指标自相矛盾：营收翻倍但利润增长 10 倍","evidence":"R001"}]`
	risks := `[{"seat":"vera","seats":["vera"],"kind":"inconsistency","severity":"P1","text":"指标自相矛盾","evidence":"R001"}]`
	evid := `[{"seat":"vera","text":"R001 营收增长 100%，利润增长 1000%","source_ids":["R001"]}]`
	if _, err := db.Exec(`INSERT INTO review_assets(id,account_id,review_id,history_id,seat,seat_description,seat_focus,findings_json,risks_json,evidence_json,panel_json,score_json,source,created_at)
		VALUES('ra_r26','a1','rv_r26','ver_a','vera','技术真实度优先','指标自相矛盾','`+findings+`','`+risks+`','`+evid+`','`+panel+`','{}','review',?)`, ts); err != nil {
		t.Fatal(err)
	}
	scene, _ := svc.sceneByKey("")
	vars := svc.seatQuestionVars("a1", CreateRequest{Seat: "vera", Mode: "live", Type: "standard", ResumeID: "ver_a", Position: "Backend Engineer"}, 3, scene, "A 的简历")
	if !strings.Contains(vars["seat_persona"], "技术真实度") || !strings.Contains(vars["seat_persona"], "交叉核对") {
		t.Fatalf("Vera 人设未注入：%q", vars["seat_persona"])
	}
	if !strings.Contains(vars["seat_review_focus"], "指标自相矛盾") {
		t.Fatalf("Vera 评审关注点未注入（旧模板兼容变量）：%q", vars["seat_review_focus"])
	}
	if !strings.Contains(vars["review_asset"], "指标自相矛盾") || !strings.Contains(vars["review_asset"], "技术真实度") {
		t.Fatalf("Vera 评审资产未注入 review_asset：%q", vars["review_asset"])
	}
	if vars["seat_name"] != "Vera · 测谎仪" {
		t.Fatalf("seat_name = %q", vars["seat_name"])
	}
	// 无评审账号（a2）→ 免费用户口径。
	noReview := svc.seatQuestionVars("a2", CreateRequest{Seat: "ruth", Mode: "live", Type: "standard"}, 3, scene, "B 的简历")
	if !strings.Contains(noReview["seat_review_focus"], "没有该简历版本的评审资产") {
		t.Fatalf("无资产口径 = %q", noReview["seat_review_focus"])
	}
	if !strings.Contains(noReview["seat_persona"], "六秒筛选") {
		t.Fatalf("Ruth 人设未注入：%q", noReview["seat_persona"])
	}
	for seat, want := range map[string]string{
		"ruth": "六秒筛选", "vera": "技术真实度", "dean": "管理落地", "sterling": "性格与眼缘",
	} {
		if got := seatPersona(seat); !strings.Contains(got, want) {
			t.Fatalf("%s 人设缺 %q：%q", seat, want, got)
		}
	}

	// 本场主面试官：持久化 + 房间/报告字段。
	_, box := createFull(t, svc, "a1", "sterling")
	sess, _ := box["session"].(map[string]any)
	sid, _ := sess["id"].(string)
	if sess["seat"] != "sterling" {
		t.Fatalf("session.seat = %v，期望 sterling", sess["seat"])
	}
	if sess["main_interviewer"] != "Sterling · 最终 Boss" {
		t.Fatalf("session.main_interviewer = %v", sess["main_interviewer"])
	}
	if sess["review_asset_id"] != "ra_r26" || sess["review_findings_count"] != 1 {
		t.Fatalf("session 评审资产回链 = %v/%v，期望 ra_r26/1", sess["review_asset_id"], sess["review_findings_count"])
	}
	if _, err := svc.Finish("a1", sid); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	rep, err := svc.ReportView("a1", sid, "free")
	if err != nil {
		t.Fatalf("ReportView: %v", err)
	}
	if rep["main_interviewer"] != "Sterling · 最终 Boss" || rep["seat"] != "sterling" {
		t.Fatalf("报告主面试官 = %v / seat %v", rep["main_interviewer"], rep["seat"])
	}
	raw, _ := json.Marshal(rep)
	if strings.Contains(string(raw), "四席") || strings.Contains(string(raw), "四轮") {
		t.Fatalf("报告出现四席/四轮文案：%s", string(raw))
	}
	// 历史/最近列表同样带 seat。
	list, err := svc.List("a1", "", "")
	if err != nil || len(list) == 0 {
		t.Fatalf("List: %v len=%d", err, len(list))
	}
	if list[0]["main_interviewer"] != "Sterling · 最终 Boss" {
		t.Fatalf("历史行主面试官 = %v", list[0]["main_interviewer"])
	}
}

func TestCreateSprintSkipsInterviewQuota(t *testing.T) {
	svc, db := createP0Svc(t)
	// 冲刺包座位：entitlement sprint_pack 1；type=sprint 不消耗完整/快面额度。
	now := time.Now().UTC()
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES('ent_sprint','a1','sprint_pack','test',1,?,?)`, now.Add(24*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create("a1", "free", CreateRequest{Mode: "drill", Type: "sprint", ResumeID: "ver_a", Seat: "dean"}); err != nil {
		t.Fatalf("冲刺场 Create: %v", err)
	}
	if got := svc.entitlements().ResolveInterview("a1").Full.Remaining; got != 2 {
		t.Fatalf("冲刺场不应消耗完整面试额度，剩余 = %d", got)
	}
}
