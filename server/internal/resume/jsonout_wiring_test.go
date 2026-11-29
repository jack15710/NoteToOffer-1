package resume

import (
	"bytes"
	"encoding/json"
	"log"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

// r61 用户口径：模型 JSON 畸形时**先修再判**，不要一有问题就重发（一次 P1 约 70s/15k tokens）。
// 这组测试直接盯住「重发判定」的三个入口：解析梯子能否修回来、必需字段是否齐、业务校验是否过。

// validP1ForRepair 与 review_test.go 的合法 P1 载荷同构（能通过 validateAndDerive）。
func validP1ForRepair(units []Unit) map[string]any {
	return map[string]any{
		"schema_version":        "4.3",
		"input_status":          map[string]any{"jd_source": "generated_generic"},
		"job_description_basis": map[string]any{}, "context": map[string]any{"target_seniority": "mid"},
		"panel":            []any{map[string]any{"expert_id": "AI_SCREENING_EXPERT"}, map[string]any{"expert_id": "HR_EXPERT"}, map[string]any{"expert_id": "INITIAL_INTERVIEWER"}, map[string]any{"expert_id": "HIRING_MANAGER"}, map[string]any{"expert_id": "COMPANY_EXECUTIVE"}},
		"job_requirements": []any{}, "requirement_alignment": []any{}, "limitations": []any{},
		"expert_assessments": []any{
			map[string]any{"expert_id": "AI_SCREENING_EXPERT", "criterion_scores": []any{3, 3, 3, 3, 3}},
			map[string]any{"expert_id": "HR_EXPERT", "criterion_scores": []any{3, 3, 3, 3, 3}},
			map[string]any{"expert_id": "INITIAL_INTERVIEWER", "criterion_scores": []any{3, 3, 3, 3, 3}},
			map[string]any{"expert_id": "HIRING_MANAGER", "criterion_scores": []any{3, 3, 3, 3, 3}},
			map[string]any{"expert_id": "COMPANY_EXECUTIVE", "criterion_scores": []any{3, 3, 3, 3, 3}},
		},
		"consolidated_findings": []any{
			map[string]any{"finding_id": "F001", "type": "evidence_gap", "priority": "P1", "expert_ids": []any{"AI_SCREENING_EXPERT"}},
		},
		"candidate_questions": []any{map[string]any{"question_id": "Q001", "related_finding_ids": []any{"F001"}}},
		"revision_operations": []any{
			map[string]any{"revision_id": "E001", "operation": "replace", "target_source_id": "R002",
				"target_text_head": "负责库存同步系统，日均 5 万条", "replacement_text": "负责库存同步系统，日均 5 万条，积压率下降 90%。",
				"finding_ids": []any{"F001"}, "placeholder_tokens": []any{}, "application_status": "ready_to_apply", "application_order": 1},
		},
		"keyword_plan":              map[string]any{"terms_to_add_or_strengthen": []any{}, "terms_not_to_claim_without_evidence": []any{}},
		"structure_recommendations": map[string]any{}, "do_not_change": []any{},
		"scorecard": map[string]any{"primary_projection_revision_ids": []any{"E001"}, "dimensions": []any{
			map[string]any{"dimension_id": "JOB_ALIGNMENT", "original_score": 60.0, "projected_score": 70.0},
			map[string]any{"dimension_id": "EVIDENCE_AND_CREDIBILITY", "original_score": 60.0, "projected_score": 70.0},
			map[string]any{"dimension_id": "ACHIEVEMENT_AND_BUSINESS_IMPACT", "original_score": 60.0, "projected_score": 70.0},
			map[string]any{"dimension_id": "SCREENING_READINESS", "original_score": 60.0, "projected_score": 70.0},
			map[string]any{"dimension_id": "CLARITY_AND_POSITIONING", "original_score": 60.0, "projected_score": 70.0},
		}},
		"synthesis": map[string]any{},
	}
}

func repairUnits() []Unit {
	return []Unit{
		{ID: "R001", Seq: 1, Section: "summary", Kind: "paragraph", Text: "中级 Java 后端开发工程师"},
		{ID: "R002", Seq: 2, Section: "experience", Kind: "bullet", Text: "- 负责库存同步系统，日均 5 万条。"},
	}
}

// 真模型常见畸形：根对象没闭合 + 末尾字符串未闭合（r61 线上 P1 失败形态）。
// 期望：宽容解析救回 + 必需字段齐全 + 业务校验通过 ⇒ 不需要重发。
func TestP1MalformedJSONRepairedWithoutRetry(t *testing.T) {
	units := repairUnits()
	good, err := json.Marshal(validP1ForRepair(units))
	if err != nil {
		t.Fatal(err)
	}
	// 把尾部 "synthesis":{} 换成未闭合字符串，并去掉根对象的收尾括号
	broken := strings.Replace(string(good), `"synthesis":{}}`, `"synthesis":{"overall_recommendation":"advance_with`, 1)
	if broken == string(good) {
		t.Fatal("fixture 替换失败")
	}

	m, rep, perr := parseJSONObjectDetailed(broken, requiredP1Keys)
	if perr != nil {
		t.Fatalf("畸形 JSON 应被修复梯子救回，实际报错: %v", perr)
	}
	if rep.Level == "strict" {
		t.Fatalf("应走修复/宽容级，实际 strict")
	}
	if rep.NeedRetry {
		t.Fatalf("必需字段齐全时不得重发: %+v", rep)
	}
	if _, _, _, verr := validateAndDerive(m, units); verr != nil {
		t.Fatalf("修复后的数据应通过业务校验（否则会白花一次 LLM）: %v", verr)
	}
}

// 结构完好但缺必需字段（synthesis）→ 这才是「严重缺数据」，允许重发。
func TestP1MissingRequiredKeyNeedsRetry(t *testing.T) {
	units := repairUnits()
	payload := validP1ForRepair(units)
	delete(payload, "synthesis")
	good, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	_, rep, perr := parseJSONObjectDetailed(string(good), requiredP1Keys)
	if perr != nil {
		t.Fatalf("结构完好的 JSON 不应解析失败: %v", perr)
	}
	if !rep.NeedRetry {
		t.Fatalf("缺 synthesis 应判定需要重发: %+v", rep)
	}
	if strings.Join(rep.Missing, ",") != "synthesis" {
		t.Fatalf("Missing 应精确指出缺的字段: %v", rep.Missing)
	}
}

// P2 只有 resume 是「没了就交不了」的必需字段；元数据缺失不值得重发。
func TestP2RequiredKeysAreMinimal(t *testing.T) {
	good := `{"schema_version":"1.0","status":"ok","resume":{"header":{"name":"x"},"sections":[]}}`
	_, rep, err := parseJSONObjectDetailed(good, requiredP2Keys)
	if err != nil || rep.NeedRetry {
		t.Fatalf("缺 language 等元数据不应触发重发: err=%v %+v", err, rep)
	}
	noResume := `{"schema_version":"1.0","status":"ok"}`
	_, rep2, err2 := parseJSONObjectDetailed(noResume, requiredP2Keys)
	if err2 != nil {
		t.Fatalf("结构合法时不应报解析错: %v", err2)
	}
	if !rep2.NeedRetry {
		t.Fatal("缺 resume 必须判定需要重发")
	}
}

// 端到端（不接 HTTP）：真的是 RunReview 里「一次 LLM 调用」就完成，
// 而不是靠第二次重发。fakeLLM.calls 是唯一的判据。
func TestRunReviewBrokenJSONDoesNotRefireLLM(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "r61review.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	now := time.Now().UTC().Format(time.RFC3339)
	must := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("exec: %v", err)
		}
	}
	units := repairUnits()
	unitsJSON, _ := json.Marshal(units)
	must(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_r61','r61@t.local',?,?)`, now, now)
	must(`INSERT INTO resume_snapshots(id,account_id,source_history_id,cleaned_text,units_json,created_at)
		VALUES('snap_r61','acc_r61','','cleaned',?,?)`, string(unitsJSON), now)
	must(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,company_name,jd_hash,kind,units_json,status,prompt_version,output_language,report_language,resume_language,quota_counted,created_at)
		VALUES('rv_r61','acc_r61','snap_r61','hash','professional','Backend Engineer','Acme','jd','full','[]','queued','4.3','en','en','en',0,?)`, now)

	good, _ := json.Marshal(validP1ForRepair(units))
	broken := strings.Replace(string(good), `"synthesis":{}}`, `"synthesis":{"overall_recommendation":"advance_with`, 1)
	// 反证：旧实现（严格解析 + sanitizeJSON）在这条畸形输入上必然失败，
	// 所以下面的「1 次调用完成」确实是新修复梯子带来的，不是测试白过。
	if _, oldErr := decodeMergedObjects(sanitizeJSON(broken)); oldErr == nil {
		t.Fatal("fixture 不够畸形：旧实现也能解析，这条回归测试没有意义")
	}
	svc := New(db, nil, nil, "")
	fake := &fakeLLM{text: broken}
	svc.LLM = fake

	svc.RunReview("rv_r61")

	var status string
	if err := db.QueryRow(`SELECT status FROM review_runs WHERE id='rv_r61'`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "done" {
		var e, d string
		_ = db.QueryRow(`SELECT error, error_detail FROM review_runs WHERE id='rv_r61'`).Scan(&e, &d)
		t.Fatalf("畸形 JSON 应一次修复跑完，实际 status=%s err=%s detail=%s", status, e, d)
	}
	if fake.calls != 1 {
		t.Fatalf("可修复的畸形 JSON 不应重发，实际 LLM 调用 %d 次", fake.calls)
	}
}

// r63c（审查 P2-12）：修复日志必须在「是否重发」判定之后打印 need_retry，
// 不能先写「（未重发）」再进入重发分支；旧 no-op `resp = rsp` 一并删除。
func TestReviewRepairLogPrintsNeedRetryAfterDecision(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "r63log.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	now := time.Now().UTC().Format(time.RFC3339)
	must := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("exec: %v", err)
		}
	}
	units := repairUnits()
	unitsJSON, _ := json.Marshal(units)
	must(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_log','log@t.local',?,?)`, now, now)
	must(`INSERT INTO resume_snapshots(id,account_id,source_history_id,cleaned_text,units_json,created_at)
		VALUES('snap_log','acc_log','','cleaned',?,?)`, string(unitsJSON), now)
	must(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,company_name,jd_hash,kind,units_json,status,prompt_version,output_language,report_language,resume_language,quota_counted,created_at)
		VALUES('rv_log','acc_log','snap_log','hash','professional','Backend Engineer','Acme','jd','full','[]','queued','4.3','en','en','en',0,?)`, now)
	good, _ := json.Marshal(validP1ForRepair(units))
	broken := strings.Replace(string(good), `"synthesis":{}}`, `"synthesis":{"overall_recommendation":"advance_with`, 1)

	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(old)

	svc := New(db, nil, nil, "")
	svc.LLM = &fakeLLM{text: broken}
	svc.RunReview("rv_log")

	logs := buf.String()
	if !strings.Contains(logs, "need_retry=false") {
		t.Fatalf("修复日志应打印判定后的 need_retry=false，实际日志片段缺失：%s", logs)
	}
	if strings.Contains(logs, "json  repaired level=") {
		t.Fatalf("仍是旧的「先打未重发」日志：%s", logs)
	}
}
