package interview

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestR72RoundCreateAndUnits(t *testing.T) {
	svc, db := createP0Svc(t)
	grantIVSKU(t, db, "a1", "interview_pack")
	box, err := svc.Create("a1", "free", CreateRequest{
		Mode: "live", Type: "standard", ResumeID: "ver_a", ResumeVersionID: "ver_a",
		Seat: "ruth", Round: "hr", FollowupTier: "basic", ResumeSource: "interview_paste",
	})
	if err != nil {
		t.Fatalf("r72 Create: %v", err)
	}
	sess := box["session"].(map[string]any)
	if sess["round"] != "hr" || sess["followup_tier"] != "basic" || sess["credits_units"] != 2 {
		t.Fatalf("session r72 字段=%v", sess)
	}
	if sess["planned_questions"].(int) < 8 {
		t.Fatalf("planned_questions=%v，期望含主线", sess["planned_questions"])
	}
	var units int
	_ = db.QueryRow(`SELECT credits_units FROM interview_sessions WHERE id=?`, sess["id"]).Scan(&units)
	if units != 2 {
		t.Fatalf("credits_units=%d，期望 2", units)
	}
}

func TestR72BankPickAtMostTwice(t *testing.T) {
	svc, db := createP0Svc(t)
	now := time.Now().UTC().Format(time.RFC3339)
	for i := 0; i < 5; i++ {
		if _, err := db.Exec(`INSERT INTO interview_question_bank
			(id,account_id,resume_history_id,round,position,question,dimension,difficulty,intent,followup_hint,usage_count,last_used_at,generated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,0,'',?)`,
			"iqb_test_"+string(rune('a'+i)), "a1", "ver_a", "r1", "Backend Engineer",
			"Question "+string(rune('A'+i)), []string{"technical", "evidence", "structure", "collab", "reasoning"}[i],
			0.3+float64(i)*0.15, "", "", now); err != nil {
			t.Fatal(err)
		}
	}
	p1 := svc.pickBankQuestions("a1", "ver_a", "r1", "Backend Engineer", 3)
	if len(p1) != 3 {
		t.Fatalf("首次选 %d 题，期望 3", len(p1))
	}
	// 5 题 × 每题最多 2 次 = 10 个题位；循环到无题可选。
	total := len(p1)
	for i := 0; i < 3; i++ {
		total += len(svc.pickBankQuestions("a1", "ver_a", "r1", "Backend Engineer", 3))
	}
	if total != 10 {
		t.Fatalf("5 题每题最多 2 次应共可选 10 题位，实际 %d", total)
	}
	if p3 := svc.pickBankQuestions("a1", "ver_a", "r1", "Backend Engineer", 3); len(p3) != 0 {
		t.Fatalf("用满两次后不应再出题，实际 %d", len(p3))
	}
	var over int
	_ = db.QueryRow(`SELECT COUNT(1) FROM interview_question_bank WHERE usage_count>2`).Scan(&over)
	if over != 0 {
		t.Fatalf("usage_count 超 2 的行=%d", over)
	}
}

func TestR72FollowupSelectsTopN(t *testing.T) {
	svc, db := createP0Svc(t)
	grantIVSKU(t, db, "a1", "interview_pack")
	box, err := svc.Create("a1", "free", CreateRequest{
		Mode: "live", Type: "standard", ResumeID: "ver_a", ResumeVersionID: "ver_a",
		Seat: "vera", Round: "r1", FollowupTier: "basic",
	})
	if err != nil {
		t.Fatal(err)
	}
	sid := box["session"].(map[string]any)["id"].(string)
	now := time.Now().UTC().Format(time.RFC3339)
	// 把前两题标为已答并给难度；basic N=1 只会追问难度最高的那题。
	rows, _ := db.Query(`SELECT qid FROM interview_turns WHERE session_id=? AND kind='question' ORDER BY seq LIMIT 2`, sid)
	var qids []string
	for rows.Next() {
		var q string
		_ = rows.Scan(&q)
		qids = append(qids, q)
	}
	rows.Close()
	if len(qids) < 2 {
		t.Fatal("题目不足")
	}
	_, _ = db.Exec(`UPDATE interview_turns SET answer='answer one', answered_at=?, score=5, difficulty=0.3 WHERE session_id=? AND qid=?`, now, sid, qids[0])
	_, _ = db.Exec(`UPDATE interview_turns SET answer='answer two', answered_at=?, score=7, difficulty=0.9 WHERE session_id=? AND qid=?`, now, sid, qids[1])
	sess, _ := svc.session("a1", sid)
	first := svc.ensureFollowups(sess, sid)
	if first == nil {
		t.Fatal("应产生追问")
	}
	var n int
	_ = db.QueryRow(`SELECT COUNT(1) FROM interview_turns WHERE session_id=? AND kind='followup'`, sid).Scan(&n)
	if n != 1 {
		t.Fatalf("basic 档应只追问 1 题，实际 %d", n)
	}
	var followFor string
	_ = db.QueryRow(`SELECT is_followup_for FROM interview_turns WHERE session_id=? AND kind='followup'`, sid).Scan(&followFor)
	if followFor != qids[1] {
		t.Fatalf("应追问难度最高的 %s，实际 %s", qids[1], followFor)
	}
}

func TestR72TerminalReportScoresAndDifficultyGroups(t *testing.T) {
	svc, db := createP0Svc(t)
	grantIVSKU(t, db, "a1", "interview_pack")
	sid, _ := createFull(t, svc, "a1", "ruth")
	// 标记所有主线已答（终场评分对象）。
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = db.Exec(`UPDATE interview_turns SET answer='evidence and result', answered_at=?, difficulty=0.75 WHERE session_id=? AND kind='question'`, now, sid)
	var qids []string
	rows, _ := db.Query(`SELECT qid FROM interview_turns WHERE session_id=? AND kind='question'`, sid)
	for rows.Next() {
		var q string
		_ = rows.Scan(&q)
		qids = append(qids, q)
	}
	rows.Close()
	svc.reportLLM = func(_ context.Context, _, _, _ string, _ int) (string, error) {
		answers := make([]map[string]any, 0, len(qids))
		for _, q := range qids {
			answers = append(answers, map[string]any{
				"qid": q, "score": 8, "comment": "clear evidence",
				"reference_answer": "model answer", "growth_advice": "collect metrics",
			})
		}
		b, _ := json.Marshal(map[string]any{"answers": answers})
		return string(b), nil
	}
	report, err := svc.Finish("a1", sid)
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}
	for _, x := range report["answers"].([]any) {
		a := x.(map[string]any)
		if a["score"] != float64(8) || a["comment"] != "clear evidence" || a["reference_answer"] != "model answer" {
			t.Fatalf("终场逐题字段未合并: %v", a)
		}
		if a["difficulty"] != "stretch" || a["dimension"] == nil {
			t.Fatalf("难度/维度字段: %v", a)
		}
	}
	dg, _ := report["difficulty_groups"].(map[string]any)
	if dg["high"] == nil {
		t.Fatalf("difficulty_groups 缺 high: %v", dg)
	}
	dims, _ := report["dimensions"].([]any)
	if len(dims) != 8 {
		t.Fatalf("dimensions=%d", len(dims))
	}
	first := dims[0].(map[string]any)
	if sc, _ := first["score"].(float64); sc != 80 {
		t.Fatalf("逐题分聚合维度=%v，期望 80", first["score"])
	}
}

func TestR72QuestionLanguageRules(t *testing.T) {
	zh := questionLanguageForCreate(CreateRequest{Position: "后端工程师"}, "中文简历正文：负责支付系统。")
	if zh != "zh" {
		t.Fatalf("中文简历应 zh，实际 %s", zh)
	}
	en := questionLanguageForCreate(CreateRequest{Position: "Backend Engineer"}, "English resume with payment systems.")
	if en != "en" {
		t.Fatalf("英文简历应 en，实际 %s", en)
	}
	if got := questionLanguageForCreate(CreateRequest{Position: "后端工程师", Company: "字节跳动"}, ""); got != "zh" {
		t.Fatalf("快面无简历中文岗位应 zh，实际 %s", got)
	}
	if got := questionLanguageForCreate(CreateRequest{Position: "Backend Engineer", Company: "Acme"}, ""); got != "en" {
		t.Fatalf("快面无简历英文岗位应 en，实际 %s", got)
	}
}

func TestR72S14SlotAndVoiceFollowLanguage(t *testing.T) {
	svc, _ := createP0Svc(t)
	if got := svc.s14Slot("zh"); got != "S14_ZH" {
		t.Fatalf("zh S14 slot=%s，期望 S14_ZH", got)
	}
	if got := svc.s14Slot("en"); got != "S14_EN" {
		t.Fatalf("en S14 slot=%s，期望 S14_EN", got)
	}
	cfg := svc.Cfg.Server().Interview.TTS
	if got := svc.voiceForLanguage("zh", ""); got != cfg.Voice {
		t.Fatalf("zh voice=%s，期望 %s", got, cfg.Voice)
	}
	if got := svc.voiceForLanguage("en", ""); got != cfg.VoiceEN || got == "" {
		t.Fatalf("en voice=%s，期望 %s", got, cfg.VoiceEN)
	}
}

func TestR72QuestionLanguageStoredAndReportSlotFollows(t *testing.T) {
	svc, db := createP0Svc(t)
	grantIVSKU(t, db, "a1", "interview_pack")
	sid, _ := createFull(t, svc, "a1", "ruth")
	var lang string
	_ = db.QueryRow(`SELECT question_language FROM interview_sessions WHERE id=?`, sid).Scan(&lang)
	if lang != "zh" { // createP0 的 ver_a 正文为中文
		t.Fatalf("session question_language=%s，期望 zh", lang)
	}
	if _, err := db.Exec(`UPDATE interview_sessions SET question_language='en' WHERE id=?`, sid); err != nil {
		t.Fatal(err)
	}
	var gotSlot string
	svc.reportLLM = func(_ context.Context, _, slot, _ string, _ int) (string, error) {
		gotSlot = slot
		return `{"answers":[]}`, nil
	}
	if _, err := svc.Finish("a1", sid); err != nil {
		t.Fatal(err)
	}
	if gotSlot != "INTERVIEW_REPORT_EN" {
		t.Fatalf("报告槽位=%s，期望 INTERVIEW_REPORT_EN", gotSlot)
	}
}
