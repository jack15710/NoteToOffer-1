package httpapi

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// PUT /api/resume/reviews/{id}/keyword-gaps 简化语义：
//   只存用户补充材料到 derived_json.no_evidence_materials；未知 term 忽略；
//   评审必须 done（409）；他人评审 404；返回 {"no_evidence_materials":{...},"updated":N}。

func intOfJSON(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	}
	return -1
}

const noEvidencePutTerms = `["Kubernetes — not evidenced anywhere in the resume.","Terraform — no IaC evidence in any unit."]`

const noEvidencePutP1 = `{"schema_version":"4.3","input_status":{},"job_description_basis":{},"context":{},
 "panel":[{"expert_id":"AI_SCREENING_EXPERT"},{"expert_id":"HR_EXPERT"},{"expert_id":"INITIAL_INTERVIEWER"},
  {"expert_id":"HIRING_MANAGER"},{"expert_id":"COMPANY_EXECUTIVE"}],
 "job_requirements":[],"requirement_alignment":[],
 "expert_assessments":[{"expert_id":"AI_SCREENING_EXPERT","criterion_scores":[3,3,3,3,3]},
  {"expert_id":"HR_EXPERT","criterion_scores":[3,3,3,3,3]},{"expert_id":"INITIAL_INTERVIEWER","criterion_scores":[3,3,3,3,3]},
  {"expert_id":"HIRING_MANAGER","criterion_scores":[3,3,3,3,3]},{"expert_id":"COMPANY_EXECUTIVE","criterion_scores":[3,3,3,3,3]}],
 "consolidated_findings":[],"candidate_questions":[],"revision_operations":[],
 "keyword_plan":{"terms_to_add_or_strengthen":[],"terms_not_to_claim_without_evidence":` + noEvidencePutTerms + `},
 "structure_recommendations":{},"do_not_change":[],
 "scorecard":{"dimensions":[],"primary_projection_revision_ids":[]},"synthesis":{},"limitations":[]}`

func noEvidencePutSetup(t *testing.T) (*Server, *httptest.Server, *sql.DB, string, string, string) {
	t.Helper()
	s, db, _ := testV71Server(t)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	acc, pair, err := s.Accounts.LoginDevice("ne-put-device-a", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	derived := `{"no_evidence_terms":` + noEvidencePutTerms + `,"no_evidence_materials":{}}`
	if _, err := db.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,company_name,jd_hash,kind,
		units_json,p1_output,derived_json,score_json,status,prompt_version,created_at)
		VALUES('rv_ne_put',?,'snap_ne','hash','professional','Backend Engineer','Acme','jd','full','[]',?,?,'{}','done','4.3',?)`,
		acc.ID, noEvidencePutP1, derived, now); err != nil {
		t.Fatal(err)
	}
	return s, ts, db, pair.AccessToken, "rv_ne_put", acc.ID
}

func TestNoEvidenceMaterialsPutOnlyStoresMaterial(t *testing.T) {
	_, ts, db, tok, reviewID, _ := noEvidencePutSetup(t)
	code, body, raw := v71JSON(t, ts, tok, http.MethodPut, "/api/resume/reviews/"+reviewID+"/keyword-gaps", map[string]any{
		"items": []any{
			map[string]any{"term": "Kubernetes — not evidenced anywhere in the resume.", "user_material": "课程项目里用 minikube 跑过服务"},
			map[string]any{"term": "unknown term", "user_material": "ignored"},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("PUT 状态=%d body=%s", code, raw)
	}
	if got := intOfJSON(body["updated"]); got != 1 {
		t.Fatalf("只应保存已知 term 的 1 条，updated=%d", got)
	}
	mat, _ := body["no_evidence_materials"].(map[string]any)
	if mat["Kubernetes — not evidenced anywhere in the resume."] != "课程项目里用 minikube 跑过服务" {
		t.Fatalf("材料未保存: %v", body["no_evidence_materials"])
	}
	if _, ok := mat["unknown term"]; ok {
		t.Fatal("未知 term 不应保存")
	}
	// 直接落库校验：derived_json 里只有 materials 变化，没有 gap_statement / status 等旧字段。
	var derivedJSON string
	if err := db.QueryRow(`SELECT derived_json FROM review_runs WHERE id='rv_ne_put'`).Scan(&derivedJSON); err != nil {
		t.Fatal(err)
	}
	var derived map[string]any
	_ = json.Unmarshal([]byte(derivedJSON), &derived)
	if _, ok := derived["keyword_gap"]; ok {
		t.Fatal("旧 keyword_gap 不应写入")
	}
	if _, ok := derived["keyword_gap_status"]; ok {
		t.Fatal("旧 keyword_gap_status 不应写入")
	}
	mats, _ := derived["no_evidence_materials"].(map[string]any)
	if mats["Kubernetes — not evidenced anywhere in the resume."] != "课程项目里用 minikube 跑过服务" {
		t.Fatalf("derived 落库不对: %v", derived["no_evidence_materials"])
	}
	// 空材料 = 删除。
	code2, body2, raw2 := v71JSON(t, ts, tok, http.MethodPut, "/api/resume/reviews/"+reviewID+"/keyword-gaps", map[string]any{
		"items": []any{map[string]any{"term": "Kubernetes — not evidenced anywhere in the resume."}},
	})
	if code2 != http.StatusOK {
		t.Fatalf("清空 PUT 状态=%d body=%s", code2, raw2)
	}
	if got := intOfJSON(body2["updated"]); got != 1 {
		t.Fatalf("清空应计 1 条，updated=%d", got)
	}
	// GET review 下发原样 terms + 材料表。
	code3, getBody, raw3 := v71JSON(t, ts, tok, http.MethodGet, "/api/resume/reviews/"+reviewID, nil)
	if code3 != http.StatusOK {
		t.Fatalf("GET 状态=%d body=%s", code3, raw3)
	}
	terms, _ := getBody["no_evidence_terms"].([]any)
	if len(terms) != 2 || terms[0] != "Kubernetes — not evidenced anywhere in the resume." {
		t.Fatalf("GET 应原样下发 no_evidence_terms: %v", getBody["no_evidence_terms"])
	}
	if _, ok := getBody["keyword_gap"]; ok {
		t.Fatal("GET 不应再下发旧 keyword_gap")
	}
}

func TestNoEvidenceMaterialsPutRequiresDoneAndOwner(t *testing.T) {
	s, ts, db, accTok, reviewID, _ := noEvidencePutSetup(t)
	// 非 done → 409。
	if _, err := db.Exec(`UPDATE review_runs SET status='running' WHERE id='rv_ne_put'`); err != nil {
		t.Fatal(err)
	}
	code, _, raw := v71JSON(t, ts, accTok, http.MethodPut, "/api/resume/reviews/"+reviewID+"/keyword-gaps", map[string]any{
		"items": []any{map[string]any{"term": "Kubernetes — not evidenced anywhere in the resume.", "user_material": "x"}},
	})
	if code != http.StatusConflict {
		t.Fatalf("未 done 应 409，实际 %d body=%s", code, raw)
	}
	// 恢复 done；他人评审 → 404。
	if _, err := db.Exec(`UPDATE review_runs SET status='done' WHERE id='rv_ne_put'`); err != nil {
		t.Fatal(err)
	}
	_, otherPair, err := s.Accounts.LoginDevice("ne-put-device-b", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	code2, _, raw2 := v71JSON(t, ts, otherPair.AccessToken, http.MethodPut, "/api/resume/reviews/"+reviewID+"/keyword-gaps", map[string]any{
		"items": []any{map[string]any{"term": "Kubernetes — not evidenced anywhere in the resume.", "user_material": "x"}},
	})
	if code2 != http.StatusNotFound {
		t.Fatalf("他人评审应 404，实际 %d body=%s", code2, raw2)
	}
}
