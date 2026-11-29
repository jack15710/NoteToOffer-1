package interview

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// r69 A4：报告每题必须含 question / answer（完整）/ score / reference_answer / growth_advice；
// 参考答案来自 INTERVIEW_REPORT_<LANG> 一次调用，失败降级（字段空 + warning）不阻塞报告。

func answerTurnDirect(t *testing.T, svc *Service, sid, answer string) (qid string) {
	t.Helper()
	if err := svc.DB.QueryRow(`SELECT qid FROM interview_turns WHERE session_id=? AND kind='question' ORDER BY seq LIMIT 1`, sid).Scan(&qid); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := svc.DB.Exec(`UPDATE interview_turns SET answer=?, answered_at=? WHERE session_id=? AND qid=?`, answer, now, sid, qid); err != nil {
		t.Fatal(err)
	}
	return qid
}

func allQuestionQids(t *testing.T, svc *Service, sid string) []string {
	t.Helper()
	rows, err := svc.DB.Query(`SELECT qid FROM interview_turns WHERE session_id=? AND kind='question' ORDER BY seq`, sid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var q string
		if rows.Scan(&q) == nil {
			out = append(out, q)
		}
	}
	return out
}

func TestReportAnswersHaveFullAnswerAndReferenceFields(t *testing.T) {
	svc, _ := createP0Svc(t)
	sid, _ := createFull(t, svc, "a1", "ruth")
	longAnswer := strings.Repeat("Led the migration with concrete evidence. ", 4) // > 60 chars
	firstQid := answerTurnDirect(t, svc, sid, longAnswer)
	qids := allQuestionQids(t, svc, sid)

	var gotSlot, gotPrompt string
	svc.reportLLM = func(_ context.Context, _, slot, prompt string, _ int) (string, error) {
		gotSlot, gotPrompt = slot, prompt
		answers := make([]map[string]string, 0, len(qids))
		for i, q := range qids {
			answers = append(answers, map[string]string{
				"qid":              q,
				"reference_answer": fmt.Sprintf("Model answer %d for %s.", i+1, q),
				"growth_advice":    fmt.Sprintf("Accumulate evidence for %s.", q),
			})
		}
		b, _ := json.Marshal(map[string]any{"answers": answers})
		return string(b), nil
	}
	report, err := svc.Finish("a1", sid)
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}
	if !strings.HasPrefix(gotSlot, "INTERVIEW_REPORT_") {
		t.Fatalf("报告槽位=%q，期望 INTERVIEW_REPORT_EN/ZH", gotSlot)
	}
	if !strings.Contains(gotPrompt, firstQid) || !strings.Contains(gotPrompt, "concrete evidence") {
		t.Fatalf("报告生成提示词应含全部题目与完整回答:\n%s", gotPrompt)
	}

	answersAny, _ := report["answers"].([]any)
	if len(answersAny) != len(qids) {
		t.Fatalf("报告应覆盖所有题目：answers=%d q_total=%d", len(answersAny), len(qids))
	}
	foundFirst := false
	for _, x := range answersAny {
		a, _ := x.(map[string]any)
		if a == nil {
			t.Fatal("answer 项不是对象")
		}
		for _, key := range []string{"question", "answer", "score", "reference_answer", "growth_advice"} {
			if _, ok := a[key]; !ok {
				t.Fatalf("每题缺字段 %s: %v", key, a)
			}
		}
		if !strings.HasPrefix(a["reference_answer"].(string), "Model answer") {
			t.Fatalf("参考回答未合并: %v", a["reference_answer"])
		}
		if !strings.HasPrefix(a["growth_advice"].(string), "Accumulate") {
			t.Fatalf("能力建议未合并: %v", a["growth_advice"])
		}
		if a["qid"] == firstQid {
			foundFirst = true
			if a["answer"] != longAnswer {
				t.Fatalf("answer 必须是完整回答（不是 head 60）: %q", a["answer"])
			}
			if a["transcript_head"] == longAnswer {
				t.Fatal("transcript_head 应保留 60 字摘要口径")
			}
		}
	}
	if !foundFirst {
		t.Fatalf("首题 %s 未出现在报告 answers", firstQid)
	}
}

func TestReportReferenceFailureDegradesWithWarning(t *testing.T) {
	svc, _ := createP0Svc(t)
	sid, _ := createFull(t, svc, "a1", "ruth")
	answerTurnDirect(t, svc, sid, "I built a service and measured latency.")
	svc.reportLLM = func(context.Context, string, string, string, int) (string, error) {
		return "", fmt.Errorf("upstream timeout")
	}
	report, err := svc.Finish("a1", sid)
	if err != nil {
		t.Fatalf("参考答案失败不得阻塞报告: %v", err)
	}
	warns, _ := report["warnings"].([]any)
	joined := fmt.Sprint(warns...)
	if !strings.Contains(joined, "interview_report_llm_failed") {
		t.Fatalf("报告应记录降级 warning，实际 %v", report["warnings"])
	}
	for _, x := range report["answers"].([]any) {
		a, _ := x.(map[string]any)
		if a["reference_answer"] != "" || a["growth_advice"] != "" {
			t.Fatalf("失败时字段应置空: %v", a)
		}
	}
	// 已落库：报告可重复读取。
	if _, err := svc.reportView("a1", sid); err != nil {
		t.Fatalf("报告应已落库: %v", err)
	}
}

func TestFinishedStateNormalizedToAsking(t *testing.T) {
	svc, db := createP0Svc(t)
	sid, _ := createFull(t, svc, "a1", "ruth")
	if _, err := db.Exec(`UPDATE interview_sessions SET state='finished', current_qid='' WHERE id=?`, sid); err != nil {
		t.Fatal(err)
	}
	view, err := svc.Get("a1", sid)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	sess, _ := view["session"].(map[string]any)
	if sess["state"] != "asking" || sess["report_pending"] != true {
		t.Fatalf("finished 应归一为 asking + report_pending: %v", sess)
	}
}
