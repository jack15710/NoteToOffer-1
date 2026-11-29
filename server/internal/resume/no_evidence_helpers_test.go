package resume

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/store"
)

// 关键词流程（唯一来源 terms_not_to_claim）测试脚手架。

// captureLLM 按调用次序返回预置文本，记录槽位与提示词；failSlots 可让指定槽位返回错误。
type captureLLM struct {
	texts     []string
	provider  string
	model     string
	failSlots map[string]error
	fallback  *llm.ModelFallback
	calls     int
	prompts   []string
	slots     []string
}

func (f *captureLLM) CompleteText(_ context.Context, _, slot, _, user string, _ int, _ float64) (llm.Resp, error) {
	f.calls++
	f.slots = append(f.slots, slot)
	f.prompts = append(f.prompts, user)
	if err, ok := f.failSlots[slot]; ok {
		return llm.Resp{}, err
	}
	i := f.calls - 1
	if i >= len(f.texts) {
		i = len(f.texts) - 1
	}
	return llm.Resp{Text: f.texts[i], Provider: f.provider, Model: f.model, Fallback: f.fallback}, nil
}

// noEvidenceP1Minimal 一份通过 parse/validate 的最小 P1 输出（keyword_plan 带两条无证据关键词）。
const noEvidenceP1Minimal = `{
 "schema_version":"4.3",
 "input_status":{"jd_source":"employer_jd"},
 "job_description_basis":{},
 "context":{},
 "panel":[{"expert_id":"AI_SCREENING_EXPERT"},{"expert_id":"HR_EXPERT"},{"expert_id":"INITIAL_INTERVIEWER"},
  {"expert_id":"HIRING_MANAGER"},{"expert_id":"COMPANY_EXECUTIVE"}],
 "job_requirements":[],
 "requirement_alignment":[],
 "expert_assessments":[
  {"expert_id":"AI_SCREENING_EXPERT","criterion_scores":[3,3,3,3,3]},{"expert_id":"HR_EXPERT","criterion_scores":[3,3,3,3,3]},
  {"expert_id":"INITIAL_INTERVIEWER","criterion_scores":[3,3,3,3,3]},{"expert_id":"HIRING_MANAGER","criterion_scores":[3,3,3,3,3]},
  {"expert_id":"COMPANY_EXECUTIVE","criterion_scores":[3,3,3,3,3]}],
 "consolidated_findings":[],
 "candidate_questions":[],
 "revision_operations":[],
 "keyword_plan":{"terms_to_add_or_strengthen":[],
  "terms_not_to_claim_without_evidence":[
   "Kubernetes — not evidenced anywhere in the resume.",
   "Terraform — no IaC evidence in any unit."]},
 "structure_recommendations":{},
 "do_not_change":[],
 "scorecard":{"dimensions":[],"primary_projection_revision_ids":[]},
 "synthesis":{},
 "limitations":[]
}`

// newNoEvidenceReviewSvc 造一个可跑 RunReview 的最小库（done 后 derived 有 no_evidence_terms）。
func newNoEvidenceReviewSvc(t *testing.T) (*Service, *store.Store, *captureLLM) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ne.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg, err := config.New("../../config")
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_ne','ne@t.local',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO resume_snapshots(id,account_id,source_history_id,cleaned_text,units_json,created_at)
		VALUES('snap_ne','acc_ne','','Built REST services','[{"id":"R001","section":"experience","kind":"bullet","text":"Built REST services"}]',?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,company_name,jd_text,kind,status,created_at)
		VALUES('rv_ne','acc_ne','snap_ne','hash','professional','Backend Engineer','Acme','Design APIs','full','queued',?)`, now); err != nil {
		t.Fatal(err)
	}
	stub := &captureLLM{texts: []string{noEvidenceP1Minimal}, provider: "deepseek", model: "deepseek-chat"}
	svc := New(st.DB, nil, cfg, "")
	svc.LLM = stub
	return svc, st, stub
}

// runNoEvidenceReview 跑完 P1 并返回 ReviewPublic 结果。
func runNoEvidenceReview(t *testing.T, svc *Service) map[string]any {
	t.Helper()
	svc.RunReview("rv_ne")
	out, err := svc.ReviewPublic("acc_ne", "rv_ne")
	if err != nil {
		t.Fatalf("ReviewPublic: %v", err)
	}
	return out
}

// newNoEvidenceP2Svc P2 测试库：复用既有最小 P2 库 + 真实 config（KEYWORD_FAMILIAR 槽位可解析）。
func newNoEvidenceP2Svc(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	svc, db := newP2TruncationSvc(t)
	cfg, err := config.New("../../config")
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	svc.Cfg = cfg
	return svc, db
}

func mustJSONMap(t *testing.T, s string) map[string]any {
	t.Helper()
	m := map[string]any{}
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("json: %v", err)
	}
	return m
}
