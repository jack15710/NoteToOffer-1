package interview

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// r28：面试 Create 只注入「所选简历版本」的评审资产；A/B 两版互不泄漏。
func insertAsset(t *testing.T, db *sql.DB, id, account, reviewID, historyID, seat, marker string) {
	t.Helper()
	ts := time.Now().UTC().Format(time.RFC3339)
	panel := `{"seats":{"` + seat + `":{"seat":"` + seat + `","expert_id":"INITIAL_INTERVIEWER","seat_name":"` + SeatDisplay(seat) + `","description":"` + marker + ` 席位描述","focus":"` + marker + ` 关注点","conclusion":"advance_with_reservations"}}}`
	findings := `[{"finding_id":"F_` + id + `","seat":"` + seat + `","seats":["` + seat + `"],"type":"inconsistency","severity":"P1","problem":"` + marker + ` 真实问题","evidence":"R001"}]`
	risks := `[{"seat":"` + seat + `","seats":["` + seat + `"],"kind":"inconsistency","severity":"P1","text":"` + marker + ` 风险","evidence":"R001"}]`
	evid := `[{"seat":"` + seat + `","text":"` + marker + ` 证据原文","source_ids":["R001"]}]`
	if _, err := db.Exec(`INSERT INTO review_assets(id,account_id,review_id,history_id,seat,seat_description,seat_focus,findings_json,risks_json,evidence_json,panel_json,score_json,source,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,'{}','review',?)`,
		id, account, reviewID, historyID, seat, marker+" 席位描述", marker+" 关注点", findings, risks, evid, panel, ts); err != nil {
		t.Fatalf("插入评审资产: %v", err)
	}
}

func TestCreateInjectsOnlySelectedVersionAsset(t *testing.T) {
	svc, db := createP0Svc(t)
	// a1 已绑定岗位的 ver_a；a2 的 ver_b 也绑定岗位（createP0Svc 里各有）。
	insertAsset(t, db, "ra_a", "a1", "rv_a", "ver_a", "vera", "A版指标矛盾")
	insertAsset(t, db, "ra_b", "a2", "rv_b", "ver_b", "vera", "B版团队规模")

	scene, _ := svc.sceneByKey("")
	varsA := svc.seatQuestionVars("a1", CreateRequest{Seat: "vera", Mode: "live", Type: "standard", ResumeID: "ver_a", Position: "Backend Engineer"}, 3, scene, "A 的简历")
	if !strings.Contains(varsA["review_asset"], "A版指标矛盾") {
		t.Fatalf("A 版评审资产未注入：%q", varsA["review_asset"])
	}
	for _, leaked := range []string{"B版团队规模", "B 的机密简历正文"} {
		if strings.Contains(varsA["review_asset"], leaked) || strings.Contains(varsA["seat_review_focus"], leaked) {
			t.Fatalf("A 版注入泄漏了 %q", leaked)
		}
	}
	varsB := svc.seatQuestionVars("a2", CreateRequest{Seat: "vera", Mode: "live", Type: "standard", ResumeID: "ver_b", Position: "Backend Engineer"}, 3, scene, "B 的简历")
	if !strings.Contains(varsB["review_asset"], "B版团队规模") || strings.Contains(varsB["review_asset"], "A版指标矛盾") {
		t.Fatalf("B 版评审资产未隔离：%q", varsB["review_asset"])
	}

	// Create 返回的 session 回链本版资产（不是最近 reported）。
	box, err := svc.Create("a1", "free", CreateRequest{Mode: "live", Type: "standard", ResumeID: "ver_a", ResumeVersionID: "ver_a", Seat: "vera"})
	if err != nil {
		t.Fatalf("Create a1: %v", err)
	}
	sess, _ := box["session"].(map[string]any)
	if sess["review_asset_id"] != "ra_a" || sess["review_findings_count"] != 1 {
		t.Fatalf("a1 session 资产回链 = %v/%v，期望 ra_a/1", sess["review_asset_id"], sess["review_findings_count"])
	}
	sid, _ := sess["id"].(string)
	if _, err := svc.Finish("a1", sid); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	rep, err := svc.ReportView("a1", sid, "free")
	if err != nil {
		t.Fatalf("ReportView: %v", err)
	}
	if rep["review_asset_id"] != "ra_a" || rep["review_findings_count"] != 1 {
		t.Fatalf("报告资产回链 = %v/%v", rep["review_asset_id"], rep["review_findings_count"])
	}
	list, err := svc.List("a1", "ver_a", "")
	if err != nil || len(list) == 0 {
		t.Fatalf("List: %v len=%d", err, len(list))
	}
	if list[0]["review_asset_id"] != "ra_a" {
		t.Fatalf("历史资产回链 = %v", list[0]["review_asset_id"])
	}
	// a2 未开面，但读取 a2 的 B 版本资产仍应是 B（跨账号隔离）。
	if a, err := reviewAssetRow(db, "a2", "ver_b"); err != nil || a != "ra_b" {
		t.Fatalf("a2 资产 = %q err=%v，期望 ra_b", a, err)
	}
}

func reviewAssetRow(db *sql.DB, account, history string) (string, error) {
	var id string
	err := db.QueryRow(`SELECT id FROM review_assets WHERE account_id=? AND history_id=?`, account, history).Scan(&id)
	return id, err
}

// TestSeatSelectionChangesDigest：同一版本资产，用户选不同主面试官 → 注入不同席位的描述/问题。
func TestSeatSelectionChangesDigest(t *testing.T) {
	svc, _ := createP0Svc(t)
	ts := time.Now().UTC().Format(time.RFC3339)
	panel := `{"seats":{
		"vera":{"seat":"vera","expert_id":"INITIAL_INTERVIEWER","seat_name":"Vera · 测谎仪","description":"VERA-DESC 技术真实度优先","focus":"VERA-FOCUS 指标自相矛盾","conclusion":"request_clarification"},
		"dean":{"seat":"dean","expert_id":"HIRING_MANAGER","seat_name":"Dean · Bar Raiser","description":"DEAN-DESC 管理落地优先","focus":"DEAN-FOCUS 90 天接不住","conclusion":"advance_with_reservations"}}}`
	findings := `[
		{"finding_id":"F001","seat":"vera","seats":["vera"],"type":"inconsistency","severity":"P0","problem":"VERA-PROBLEM 指标自相矛盾","evidence":"R003"},
		{"finding_id":"F002","seat":"dean","seats":["dean"],"type":"evidence_gap","severity":"P1","problem":"DEAN-PROBLEM 没有 90 天计划","evidence":"R005"}]`
	risks := `[{"seat":"vera","seats":["vera"],"kind":"inconsistency","severity":"P0","text":"VERA-RISK 指标矛盾"},{"seat":"dean","seats":["dean"],"kind":"evidence_gap","severity":"P1","text":"DEAN-RISK 缺 90 天计划"}]`
	evid := `[{"seat":"vera","text":"VERA-EVIDENCE R003","source_ids":["R003"]},{"seat":"dean","text":"DEAN-EVIDENCE R005","source_ids":["R005"]}]`
	if _, err := svc.DB.Exec(`INSERT INTO review_assets(id,account_id,review_id,history_id,seat,seat_description,seat_focus,findings_json,risks_json,evidence_json,panel_json,score_json,source,created_at)
		VALUES('ra_seat','a1','rv_seat','ver_a','ruth','RUTH-DESC','RUTH-FOCUS',?,?,?,?,'{}','review',?)`,
		findings, risks, evid, panel, ts); err != nil {
		t.Fatal(err)
	}
	scene, _ := svc.sceneByKey("")
	varsV := svc.seatQuestionVars("a1", CreateRequest{Seat: "vera", Mode: "live", Type: "standard", ResumeID: "ver_a"}, 3, scene, "A")
	if !strings.Contains(varsV["review_asset"], "VERA-DESC") || !strings.Contains(varsV["review_asset"], "VERA-PROBLEM") {
		t.Fatalf("Vera 摘要缺该席内容：%q", varsV["review_asset"])
	}
	for _, leaked := range []string{"DEAN-DESC", "DEAN-PROBLEM", "DEAN-RISK", "DEAN-EVIDENCE"} {
		if strings.Contains(varsV["review_asset"], leaked) {
			t.Fatalf("Vera 摘要泄漏 Dean 内容 %q：%s", leaked, varsV["review_asset"])
		}
	}
	varsD := svc.seatQuestionVars("a1", CreateRequest{Seat: "dean", Mode: "live", Type: "standard", ResumeID: "ver_a"}, 3, scene, "A")
	if !strings.Contains(varsD["review_asset"], "DEAN-DESC") || !strings.Contains(varsD["review_asset"], "DEAN-PROBLEM") {
		t.Fatalf("Dean 摘要缺该席内容：%q", varsD["review_asset"])
	}
	if strings.Contains(varsD["review_asset"], "VERA-PROBLEM") {
		t.Fatalf("Dean 摘要泄漏 Vera 问题：%s", varsD["review_asset"])
	}
	if !strings.Contains(varsV["seat_persona"], "技术真实度") || !strings.Contains(varsD["seat_persona"], "管理落地") {
		t.Fatalf("seat persona 未随席位切换")
	}
}

// TestNoAssetFallbackNoFabrication：无资产（免费/未评审/上传）→ 只给席位 persona + 明确禁止编造。
func TestNoAssetFallbackNoFabrication(t *testing.T) {
	svc, db := createP0Svc(t)
	// 有岗位但无资产的版本（模拟上传版本）。
	ts := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,position,direction_id,created_at)
		VALUES('ver_plain','a1','','upload','',0,'上传简历正文','hp','Backend Engineer','dir_backend',?)`, ts); err != nil {
		t.Fatal(err)
	}
	scene, _ := svc.sceneByKey("")
	vars := svc.seatQuestionVars("a1", CreateRequest{Seat: "ruth", Mode: "live", Type: "standard", ResumeID: "ver_plain"}, 3, scene, "上传简历正文")
	if !strings.Contains(vars["review_asset"], "没有该简历版本的评审资产") {
		t.Fatalf("无资产未走回退口径：%q", vars["review_asset"])
	}
	if !strings.Contains(vars["review_asset"], "不得编造评审发现") {
		t.Fatalf("无资产口径未禁止编造：%q", vars["review_asset"])
	}
	if strings.Contains(vars["review_asset"], "F001") || strings.Contains(vars["review_asset"], "问题") && strings.Contains(vars["review_asset"], "证据") {
		t.Fatalf("无资产却出现评审问题/证据：%q", vars["review_asset"])
	}
	if !strings.Contains(vars["seat_persona"], "六秒筛选") {
		t.Fatalf("无资产未回退席位 persona：%q", vars["seat_persona"])
	}
	// 空 historyID（快面）同样回退。
	q := svc.seatQuestionVars("a1", CreateRequest{Seat: "sterling", Mode: "quick", Type: "mini", Position: "Backend"}, 4, scene, "")
	if !strings.Contains(q["review_asset"], "没有该简历版本的评审资产") || !strings.Contains(q["seat_persona"], "性格与眼缘") {
		t.Fatalf("快面无资产回退异常：%q / %q", q["review_asset"], q["seat_persona"])
	}
}

// TestReviewAssetMetaOldSession：旧会话/无 resume_history_id 不报错，字段为空/0。
func TestReviewAssetMetaOldSession(t *testing.T) {
	svc, _ := createP0Svc(t)
	if id, n := svc.reviewAssetMetaBySession("iv_missing"); id != "" || n != 0 {
		t.Fatalf("旧会话 meta = %q/%d，期望空/0", id, n)
	}
	if id, n := svc.reviewAssetMeta("a1", "ver_missing"); id != "" || n != 0 {
		t.Fatalf("无资产 meta = %q/%d，期望空/0", id, n)
	}
	// reportView 对无资产会话不应多出坏字段。
	createFull(t, svc, "a1", "ruth")
	list, _ := svc.List("a1", "", "")
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), "review_asset_id\":\"ra_") {
		t.Fatalf("无资产历史不应带资产 id")
	}
}

// TestTwoVersionsSameAccountNoLeak：同账号两版简历/两次评审，分别开面只带各自资产。
func TestTwoVersionsSameAccountNoLeak(t *testing.T) {
	svc, db := createP0Svc(t)
	ts := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,position,direction_id,created_at)
		VALUES('ver_a2','a1','','review_rewrite','ver_a',0,'A2 正文','ha2','Backend Engineer','dir_backend',?)`, ts); err != nil {
		t.Fatal(err)
	}
	insertAsset(t, db, "ra_a1", "a1", "rv_a1", "ver_a", "vera", "A1版问题")
	insertAsset(t, db, "ra_a2", "a1", "rv_a2", "ver_a2", "vera", "A2版问题")
	// 两次开面额度：面试包 2 次（不占免费 1 次）。
	if err := svc.entitlements().AddPackCredit("a1", "interview_pack", 2, "test_r28", "test"); err != nil {
		t.Fatal(err)
	}
	boxA, err := svc.Create("a1", "free", CreateRequest{Mode: "live", Type: "standard", ResumeID: "ver_a", ResumeVersionID: "ver_a", Seat: "vera"})
	if err != nil {
		t.Fatalf("Create A: %v", err)
	}
	boxB, err := svc.Create("a1", "free", CreateRequest{Mode: "live", Type: "standard", ResumeID: "ver_a2", ResumeVersionID: "ver_a2", Seat: "vera"})
	if err != nil {
		t.Fatalf("Create B: %v", err)
	}
	sessA, _ := boxA["session"].(map[string]any)
	sessB, _ := boxB["session"].(map[string]any)
	if sessA["review_asset_id"] != "ra_a1" || sessB["review_asset_id"] != "ra_a2" {
		t.Fatalf("两版资产串场：A=%v B=%v", sessA["review_asset_id"], sessB["review_asset_id"])
	}
	// 各自题目会话的 resume_history_id 也必须是各自版本。
	if sessA["resume_history_id"] != "ver_a" || sessB["resume_history_id"] != "ver_a2" {
		t.Fatalf("resume_history_id 串版本：A=%v B=%v", sessA["resume_history_id"], sessB["resume_history_id"])
	}
}
