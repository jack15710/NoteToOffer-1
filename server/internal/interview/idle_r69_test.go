package interview

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/config"
)

// r69：沉默超时（20s 提示 + 20s 自动结束、后端 sweeper 兜底）+ 开始即扣/开始不退款。
// 只覆盖面试模块行为；跨模块只读 entitlements 结果。

func TestInterviewIdleConfigDefaultsAndOverride(t *testing.T) {
	cfg, err := config.New("../../config")
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	iv := cfg.Server().Interview
	if iv.IdlePromptSeconds != 20 || iv.IdleAbandonSeconds != 20 {
		t.Fatalf("默认沉默超时应为 20s+20s，实际 %d+%d", iv.IdlePromptSeconds, iv.IdleAbandonSeconds)
	}
	if iv.TTS.Speed != 0.77 {
		t.Fatalf("面试默认语速应为 0.77，实际 %v", iv.TTS.Speed)
	}
	if iv.TTS.Voice != "tongtong" {
		t.Fatalf("默认音色不应变化，实际 %q", iv.TTS.Voice)
	}
	svc := &Service{Cfg: cfg}
	cat := svc.Catalog()
	idle, _ := cat["idle"].(map[string]any)
	if idle["prompt_seconds"] != 20 || idle["abandon_seconds"] != 20 {
		t.Fatalf("catalog.idle 未下发默认值: %v", cat["idle"])
	}

	// 可配置：临时 config 副本改成 7s / 9s，Manager 读数生效。
	tmp := t.TempDir()
	for _, f := range []string{"server.json", "public.json"} {
		b, rerr := os.ReadFile(filepath.Join("../../config", f))
		if rerr != nil {
			t.Fatal(rerr)
		}
		if werr := os.WriteFile(filepath.Join(tmp, f), b, 0o644); werr != nil {
			t.Fatal(werr)
		}
	}
	if merr := os.MkdirAll(filepath.Join(tmp, "prompts"), 0o755); merr != nil {
		t.Fatal(merr)
	}
	entries, _ := os.ReadDir(filepath.Join("../../config", "prompts"))
	for _, e := range entries {
		b, rerr := os.ReadFile(filepath.Join("../../config", "prompts", e.Name()))
		if rerr != nil {
			t.Fatal(rerr)
		}
		if werr := os.WriteFile(filepath.Join(tmp, "prompts", e.Name()), b, 0o644); werr != nil {
			t.Fatal(werr)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(tmp, "server.json"))
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	ivd, _ := doc["interview"].(map[string]any)
	ivd["idle_prompt_seconds"] = 7
	ivd["idle_abandon_seconds"] = 9
	out, _ := json.Marshal(doc)
	if err := os.WriteFile(filepath.Join(tmp, "server.json"), out, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg2, err := config.New(tmp)
	if err != nil {
		t.Fatalf("config.New(tmp): %v", err)
	}
	if p, a := cfg2.Server().Interview.IdlePromptSeconds, cfg2.Server().Interview.IdleAbandonSeconds; p != 7 || a != 9 {
		t.Fatalf("可配置沉默超时未生效: %d/%d", p, a)
	}
}

func TestSweepIdleEndsSessionWithReport(t *testing.T) {
	svc, db := createP0Svc(t)
	sid, _ := createFull(t, svc, "a1", "ruth")

	// 0 回答 + 沉默超过窗口（20+20+30=70s）：自动结束并出报告。
	past := time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339)
	if _, err := db.Exec(`UPDATE interview_sessions SET last_activity_at=?, updated_at=? WHERE id=?`, past, past, sid); err != nil {
		t.Fatal(err)
	}
	if n := svc.SweepIdleSessions(time.Now()); n != 1 {
		t.Fatalf("应结束 1 场超时会话，实际 %d", n)
	}
	var state, endedReason string
	if err := db.QueryRow(`SELECT state, COALESCE(ended_reason,'') FROM interview_sessions WHERE id=?`, sid).
		Scan(&state, &endedReason); err != nil {
		t.Fatal(err)
	}
	if state != "reported" || endedReason != "idle_timeout" {
		t.Fatalf("state=%s ended_reason=%s，期望 reported/idle_timeout", state, endedReason)
	}
	report, err := svc.reportView("a1", sid)
	if err != nil {
		t.Fatalf("超时场次应出报告: %v", err)
	}
	if got := report["ended_reason"]; got != "idle_timeout" {
		t.Fatalf("报告 ended_reason=%v", got)
	}
	// 幂等：再扫一次不重复处理。
	if n := svc.SweepIdleSessions(time.Now()); n != 0 {
		t.Fatalf("已出报告不应重复结束，实际 %d", n)
	}
	// 默认列表：reported 场次在列表里（不再是进行中）。
	list, err := svc.List("a1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range list {
		if it["id"] == sid {
			found = true
			if it["state"] != "reported" || it["has_report"] != true {
				t.Fatalf("列表状态应 reported/has_report: %v", it)
			}
		}
	}
	if !found {
		t.Fatalf("reported 场次应出现在默认列表: %v", list)
	}
}

func TestSweepExpiredByDuration(t *testing.T) {
	svc, db := createP0Svc(t)
	sid, _ := createFull(t, svc, "a1", "ruth")
	// 活跃时间很近（不触发 idle），但建场已超过 30 分钟上限 → expired。
	old := time.Now().UTC().Add(-41 * time.Minute).Format(time.RFC3339)
	recent := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`UPDATE interview_sessions SET created_at=?, last_activity_at=?, updated_at=? WHERE id=?`, old, recent, recent, sid); err != nil {
		t.Fatal(err)
	}
	if n := svc.SweepIdleSessions(time.Now()); n != 1 {
		t.Fatalf("超时长场次应结束，实际 %d", n)
	}
	var endedReason string
	_ = db.QueryRow(`SELECT COALESCE(ended_reason,'') FROM interview_sessions WHERE id=?`, sid).Scan(&endedReason)
	if endedReason != "expired" {
		t.Fatalf("ended_reason=%s，期望 expired", endedReason)
	}
}

func TestSweepSkipsActiveAndReported(t *testing.T) {
	svc, db := createP0Svc(t)
	grantIVSKU(t, db, "a1", "interview_pack") // 多场测试：包额度足够
	active, _ := createFull(t, svc, "a1", "ruth")
	reported, _ := createFull(t, svc, "a1", "vera")
	if _, err := svc.Finish("a1", reported); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	old := time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339)
	// active 保持最近活跃；reported 即使很旧也不该被重复处理。
	if _, err := db.Exec(`UPDATE interview_sessions SET last_activity_at=?, updated_at=? WHERE id=?`, old, old, reported); err != nil {
		t.Fatal(err)
	}
	if n := svc.SweepIdleSessions(time.Now()); n != 0 {
		t.Fatalf("活跃/已报告场次不应被结束，实际 %d", n)
	}
	var state string
	_ = db.QueryRow(`SELECT state FROM interview_sessions WHERE id=?`, active).Scan(&state)
	if state != "asking" {
		t.Fatalf("活跃场次状态被改: %s", state)
	}
}

func TestHeartbeatExtendsActivity(t *testing.T) {
	svc, db := createP0Svc(t)
	sid, _ := createFull(t, svc, "a1", "ruth")
	old := time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339)
	if _, err := db.Exec(`UPDATE interview_sessions SET last_activity_at=?, updated_at=? WHERE id=?`, old, old, sid); err != nil {
		t.Fatal(err)
	}
	hb, err := svc.Heartbeat("a1", sid)
	if err != nil {
		t.Fatalf("Heartbeat: %v", err)
	}
	if hb["idle_prompt_seconds"] != 20 || hb["idle_abandon_seconds"] != 20 {
		t.Fatalf("心跳应下发阈值: %v", hb)
	}
	if n := svc.SweepIdleSessions(time.Now()); n != 1 {
		t.Fatalf("r72 心跳不刷新 last_activity，超时场次应仍被结束，实际 %d", n)
	}
}

func TestCreateCountsQuotaAndEmptyFinishProducesReport(t *testing.T) {
	svc, db := createP0Svc(t)
	sid, _ := createFull(t, svc, "a1", "ruth")

	var quotaCounted int
	if err := db.QueryRow(`SELECT quota_counted FROM interview_sessions WHERE id=?`, sid).Scan(&quotaCounted); err != nil {
		t.Fatal(err)
	}
	if quotaCounted != 1 {
		t.Fatalf("开始即扣应记 quota_counted=1，实际 %d", quotaCounted)
	}
	// 0 回答也必须能出报告；结束后 state=reported（不能同时「进行中」）。
	report, err := svc.Finish("a1", sid)
	if err != nil {
		t.Fatalf("0 回答 Finish: %v", err)
	}
	if report["ended_reason"] != "completed" {
		t.Fatalf("主动结束 ended_reason=%v，期望 completed", report["ended_reason"])
	}
	var state, endedReason string
	_ = db.QueryRow(`SELECT state, COALESCE(ended_reason,'') FROM interview_sessions WHERE id=?`, sid).Scan(&state, &endedReason)
	if state != "reported" || endedReason != "completed" {
		t.Fatalf("state=%s ended_reason=%s", state, endedReason)
	}
}

func TestQuickDoesNotConsumeFullQuota(t *testing.T) {
	svc, _ := createP0Svc(t)
	box, err := svc.Create("a1", "free", CreateRequest{Mode: "quick", Position: "Backend Engineer"})
	if err != nil {
		t.Fatalf("quick Create: %v", err)
	}
	ent := quotaEnt(t, box)
	if ent.Quick.Remaining != 0 || ent.Full.Remaining != 2 {
		t.Fatalf("快面扣减错位：quick=%d full=%d（快面不应占完整额度）", ent.Quick.Remaining, ent.Full.Remaining)
	}
}

func TestRefundInterviewOnlyForFailedCreate(t *testing.T) {
	svc, db := createP0Svc(t)
	sid, _ := createFull(t, svc, "a1", "ruth")
	if left := svc.entitlements().ResolveInterview("a1").Full.Remaining; left != 0 {
		t.Fatalf("开面后剩余应为 0，实际 %d", left)
	}
	// 建场失败回滚（唯一允许退款路径）：退回后剩余恢复，且幂等。
	svc.entitlements().RefundInterview("a1", "interview_full", sid)
	if left := svc.entitlements().ResolveInterview("a1").Full.Remaining; left != 2 {
		t.Fatalf("建场失败退款后应恢复 2 半次单位，实际 %d", left)
	}
	svc.entitlements().RefundInterview("a1", "interview_full", sid)
	if left := svc.entitlements().ResolveInterview("a1").Full.Remaining; left != 2 {
		t.Fatalf("退款应幂等，实际 %d", left)
	}
	var refunds int
	_ = db.QueryRow(`SELECT COUNT(1) FROM quota_ledger_entries WHERE account_id='a1' AND ref_id=? AND reason='refund'`, sid).Scan(&refunds)
	if refunds != 1 {
		t.Fatalf("退款账本应恰好 1 条，实际 %d", refunds)
	}
}

func TestVoidMovesSessionToHistory(t *testing.T) {
	svc, db := createP0Svc(t)
	sid, _ := createFull(t, svc, "a1", "ruth")
	if err := svc.Void("a1", sid); err != nil {
		t.Fatalf("Void: %v", err)
	}
	var state, reason string
	_ = db.QueryRow(`SELECT state, COALESCE(ended_reason,'') FROM interview_sessions WHERE id=?`, sid).Scan(&state, &reason)
	if state != "abandoned" || reason != "abandoned" {
		t.Fatalf("作废应收敛为 abandoned/abandoned，实际 %s/%s", state, reason)
	}
	list, _ := svc.List("a1", "", "")
	for _, it := range list {
		if it["id"] == sid {
			t.Fatalf("abandoned 不应出现在默认列表: %v", it)
		}
	}
	hist, _ := svc.ListWithHistory("a1", "", "", true)
	found := false
	for _, it := range hist {
		if it["id"] == sid {
			found = true
			if it["state"] != "abandoned" {
				t.Fatalf("历史状态应为 abandoned: %v", it)
			}
		}
	}
	if !found {
		t.Fatalf("作废场次应出现在历史列表: %v", hist)
	}
}

func TestListFiltersHistoryAndReported(t *testing.T) {
	svc, db := createP0Svc(t)
	grantIVSKU(t, db, "a1", "interview_pack") // 多场测试：包额度足够
	active, _ := createFull(t, svc, "a1", "ruth")
	reported, _ := createFull(t, svc, "a1", "vera")
	if _, err := svc.Finish("a1", reported); err != nil {
		t.Fatalf("Finish: %v", err)
	}
	abandoned, _ := createFull(t, svc, "a1", "dean")
	if _, err := db.Exec(`UPDATE interview_sessions SET state='abandoned', status='abandoned' WHERE id=?`, abandoned); err != nil {
		t.Fatal(err)
	}

	list, err := svc.List("a1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]map[string]any{}
	for _, it := range list {
		byID[it["id"].(string)] = it
	}
	if byID[active] == nil || byID[active]["state"] != "asking" {
		t.Fatalf("可继续场次应 asking: %v", byID[active])
	}
	if byID[reported] == nil || byID[reported]["state"] != "reported" {
		t.Fatalf("已报告场次应 reported: %v", byID[reported])
	}
	if byID[abandoned] != nil {
		t.Fatalf("abandoned 不应出现在默认列表: %v", byID[abandoned])
	}

	hist, err := svc.ListWithHistory("a1", "", "", true)
	if err != nil {
		t.Fatal(err)
	}
	histIDs := map[string]bool{}
	for _, it := range hist {
		histIDs[it["id"].(string)] = true
	}
	if !histIDs[abandoned] || histIDs[active] || histIDs[reported] {
		t.Fatalf("历史列表应只含 abandoned/expired: %v", histIDs)
	}
}
