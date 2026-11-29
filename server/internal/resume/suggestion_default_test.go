// suggestion_default_test.go — r100：AI 建议回答「默认采用、主动弃用才算不要」。
package resume

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

// p1WithSuggestion 最小 P1：一个 requires_confirmation 操作 + 一条带建议的问题。
const p1WithSuggestion = `{
 "schema_version":"4.3",
 "input_status":{"jd_source":"employer_jd"},
 "job_description_basis":{},"context":{},
 "panel":[{"expert_id":"AI_SCREENING_EXPERT"},{"expert_id":"HR_EXPERT"},{"expert_id":"INITIAL_INTERVIEWER"},
  {"expert_id":"HIRING_MANAGER"},{"expert_id":"COMPANY_EXECUTIVE"}],
 "job_requirements":[],"requirement_alignment":[],
 "expert_assessments":[
  {"expert_id":"AI_SCREENING_EXPERT","criterion_scores":[3,3,3,3,3]},{"expert_id":"HR_EXPERT","criterion_scores":[3,3,3,3,3]},
  {"expert_id":"INITIAL_INTERVIEWER","criterion_scores":[3,3,3,3,3]},{"expert_id":"HIRING_MANAGER","criterion_scores":[3,3,3,3,3]},
  {"expert_id":"COMPANY_EXECUTIVE","criterion_scores":[3,3,3,3,3]}],
 "consolidated_findings":[],
 "candidate_questions":[{
   "question_id":"Q001",
   "question":"你直接管理的团队规模和结构是怎样的？",
   "why_it_matters":"JD 要求管理幅度",
   "related_finding_ids":[],
   "priority":"P1",
   "suggested_answer":"直接管理 21 人产品团队：高级产品经理 2 人、中级 5 人、初级 7 人、外包产品助理 7 人。",
   "suggested_numbers":[{"label":"总人数","value":21,"unit":"人"}],
   "suggestion_note":"按产品总监常见管理幅度估算，请按实际修改"
 }],
 "revision_operations":[{
   "revision_id":"E001","finding_ids":[],"category":"quantification","operation":"replace",
   "target_source_id":"R001","target_text_head":"Built REST services",
   "replacement_text":"直接管理[CONFIRM: 团队人数与职能结构]的产品团队，主导平台建设。",
   "reason":"补充管理幅度","missing_facts":["团队规模"],
   "placeholder_tokens":[{"token":"[CONFIRM: 团队人数与职能结构]","question_id":"Q001"}],
   "question_ids":["Q001"],"application_status":"requires_confirmation","application_order":1,
   "depends_on_revision_ids":[]
 }],
 "keyword_plan":{"terms_to_add_or_strengthen":[],"terms_not_to_claim_without_evidence":[]},
 "structure_recommendations":{},"do_not_change":[],
 "scorecard":{"dimensions":[],"primary_projection_revision_ids":[]},
 "synthesis":{},"limitations":[]
}`

func newSuggestionReview(t *testing.T) (*Service, *store.Store) {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/sg.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Now().UTC().Format(time.RFC3339)
	mustExec := func(q string, args ...any) {
		if _, err := st.DB.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	mustExec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_sg','sg@t.local',?,?)`, now, now)
	mustExec(`INSERT INTO resume_snapshots(id,account_id,source_history_id,cleaned_text,units_json,created_at)
		VALUES('snap_sg','acc_sg','','Built REST services','[{"id":"R001","section":"experience","kind":"bullet","text":"Built REST services"}]',?)`, now)
	mustExec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,status,p1_output,created_at)
		VALUES('rv_sg','acc_sg','snap_sg','h','professional','Product Director','done',?,?)`, p1WithSuggestion, now)
	svc := New(st.DB, nil, nil, "")
	return svc, st
}

// seedDerived 用真实 P1 后处理生成 derived_json（ReviewPublic.questions 来自它）。
func seedDerived(t *testing.T, st *store.Store) {
	t.Helper()
	raw, err := parseJSONObjectRequired(p1WithSuggestion, requiredP1Keys)
	if err != nil {
		t.Fatalf("parse p1: %v", err)
	}
	units := []Unit{{ID: "R001", Section: "experience", Kind: "bullet", Text: "Built REST services"}}
	derived, _, _, derr := validateAndDerive(raw, units)
	if derr != nil {
		t.Fatalf("derive: %v", derr)
	}
	if _, err := st.DB.Exec(`UPDATE review_runs SET derived_json=?, units_json=? WHERE id='rv_sg'`,
		marshal(derived), marshal([]any{map[string]any{"id": "R001", "section": "experience", "kind": "bullet", "text": "Built REST services"}})); err != nil {
		t.Fatal(err)
	}
}

func answersOf(t *testing.T, st *store.Store, submissionID string) []map[string]any {
	t.Helper()
	var raw string
	if err := st.DB.QueryRow(`SELECT answers_json FROM review_submissions WHERE id=?`, submissionID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// 不点弃用 = 默认采用：客户端没回传答案，也必须把建议写进 submission。
func TestSubmitAutoAdoptsSuggestedAnswer(t *testing.T) {
	svc, st := newSuggestionReview(t)
	sid, _, _, err := svc.Submit("acc_sg", "rv_sg", []string{"E001"}, nil, nil)
	if err != nil {
		t.Fatalf("默认采用后不应因缺答案失败: %v", err)
	}
	answers := answersOf(t, st, sid)
	if len(answers) != 1 || answers[0]["question_id"] != "Q001" {
		t.Fatalf("应自动写入 Q001: %v", answers)
	}
	if !strings.Contains(str(answers[0]["answer"]), "21 人") {
		t.Fatalf("答案应是建议原文: %v", answers[0])
	}
	if str(answers[0]["source"]) != "ai_suggestion_default" {
		t.Fatalf("应标注来源: %v", answers[0])
	}
}

// 用户主动弃用 → 视为没有答案，缺必答事实时应当失败（不会偷偷用建议）。
func TestSubmitDiscardedSuggestionIsNotUsed(t *testing.T) {
	svc, st := newSuggestionReview(t)
	_, _, _, err := svc.Submit("acc_sg", "rv_sg", []string{"E001"},
		[]map[string]any{{"question_id": "Q001", "answer": "", "discarded": true}}, nil)
	if err == nil || !strings.Contains(err.Error(), "missing answer for Q001") {
		t.Fatalf("弃用后缺答案应报错，实际 err=%v", err)
	}
	var n int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM review_submissions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("弃用后不应落 submission，实际 %d", n)
	}
}

// 用户改过的答案优先于建议；不覆盖用户输入。
func TestSubmitKeepsUserEditedAnswer(t *testing.T) {
	svc, st := newSuggestionReview(t)
	sid, _, _, err := svc.Submit("acc_sg", "rv_sg", []string{"E001"},
		[]map[string]any{{"question_id": "Q001", "answer": "我直接管理 12 人团队。"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	answers := answersOf(t, st, sid)
	if len(answers) != 1 || !strings.Contains(str(answers[0]["answer"]), "12 人") {
		t.Fatalf("应保留用户改过的答案: %v", answers)
	}
}

// P1 输出里的建议字段必须原样透传给客户端（ReviewPublic.questions）。
func TestReviewExposesSuggestedAnswer(t *testing.T) {
	_, st := newSuggestionReview(t)
	seedDerived(t, st)
	svc := New(st.DB, nil, nil, "")
	out, err := svc.ReviewPublic("acc_sg", "rv_sg")
	if err != nil {
		t.Fatal(err)
	}
	qs, _ := out["questions"].([]any)
	if len(qs) != 1 {
		t.Fatalf("questions=%v", out["questions"])
	}
	q := strMap(qs[0])
	if !strings.Contains(str(q["suggested_answer"]), "21 人") {
		t.Fatalf("建议答案没透传: %v", q)
	}
	if str(q["suggestion_note"]) == "" {
		t.Fatalf("建议依据没透传: %v", q)
	}
}
