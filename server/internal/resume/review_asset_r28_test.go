package resume

import (
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/reviewasset"
	"pivotpath/server/internal/store"
)

const r28P1 = `{
  "panel":[
    {"expert_id":"HR_EXPERT","simulated_professional_title":"HR 初筛","expertise":"匹配度","selection_rationale":"六秒过不过"},
    {"expert_id":"INITIAL_INTERVIEWER","simulated_professional_title":"一面","expertise":"技术真实度","selection_rationale":"核对指标"},
    {"expert_id":"HIRING_MANAGER","simulated_professional_title":"用人经理","expertise":"落地","selection_rationale":"90 天"},
    {"expert_id":"COMPANY_EXECUTIVE","simulated_professional_title":"高管","expertise":"成色","selection_rationale":"长期"},
    {"expert_id":"AI_SCREENING_EXPERT","simulated_professional_title":"ATS","expertise":"关键词","selection_rationale":"机器筛"}
  ],
  "expert_assessments":[
    {"expert_id":"INITIAL_INTERVIEWER","observations":["R001 指标自相矛盾"],"score_basis":"R001 是硬矛盾","decision":"request_clarification","decision_rationale":"先说口径"}
  ],
  "consolidated_findings":[
    {"finding_id":"F001","type":"inconsistency","title":"指标自相矛盾","expert_ids":["INITIAL_INTERVIEWER"],"priority":"P0","explanation":"营收翻倍但利润增长 10 倍","resume_source_ids":["R001"]}
  ],
  "missing_evidence_items":[],
  "keyword_plan":{"terms_to_add_or_strengthen":[],"terms_not_to_claim_without_evidence":[]},
  "scorecard":{"dimensions":[]}
}`

// TestFinalizeRewriteBindsReviewAsset：P2 finalize 与资产同事务写入，history_id=新版本。
func TestFinalizeRewriteBindsReviewAsset(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "r28.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_r28','r28@t.local',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,template_id,status,created_at)
		VALUES('rw_r28','acc_r28','rv_r28','sub_r28','t1','queued',?)`, now); err != nil {
		t.Fatal(err)
	}
	raw, err := reviewasset.ParseJSON(r28P1)
	if err != nil {
		t.Fatal(err)
	}
	asset := reviewasset.Build(reviewasset.BuildInput{
		AccountID: "acc_r28", ReviewID: "rv_r28", SnapshotID: "snap_r28", TargetRole: "Backend Engineer",
		Seat: reviewasset.DefaultSeat, Source: reviewasset.SourceReview, Raw: raw,
		ScoreJSON: `{"original_overall":60}`,
	})
	svc := &Service{DB: db}
	histID, err := svc.finalizeRewrite(rewriteFinalize{
		RewriteID: "rw_r28", AccountID: "acc_r28", TemplateID: "t1", Text: "新版本正文", Status: "done",
		P2Input: `{}`, P2Output: `{}`, Validation: `{}`, Applied: 1, Skipped: 0, Asset: asset,
	})
	if err != nil {
		t.Fatalf("finalizeRewrite: %v", err)
	}
	got, err := reviewasset.GetByHistory(db, "acc_r28", histID)
	if err != nil {
		t.Fatalf("finalize 后无资产：%v", err)
	}
	if got.ID != asset.ID || got.ReviewID != "rv_r28" || got.Source != reviewasset.SourceReview {
		t.Fatalf("资产绑定 = id %s review %s source %s", got.ID, got.ReviewID, got.Source)
	}
	if len(got.Findings()) != 1 || got.SeatDescription == "" {
		t.Fatalf("资产归一内容缺失：findings=%d desc=%q", len(got.Findings()), got.SeatDescription)
	}
	// 同一 rewrite 再 finalize 一个新版本 → 新资产（每版一条，不串版本）。
	histID2, err := svc.finalizeRewrite(rewriteFinalize{
		RewriteID: "rw_r28", AccountID: "acc_r28", TemplateID: "t2", Text: "又一代正文", Status: "done",
		P2Input: `{}`, P2Output: `{}`, Validation: `{}`, Asset: asset,
	})
	if err != nil {
		t.Fatalf("finalizeRewrite 2: %v", err)
	}
	if histID2 == histID {
		t.Fatalf("两次 finalize 返回同一 history")
	}
	if a2, err := reviewasset.GetByHistory(db, "acc_r28", histID2); err != nil || a2.Findings()[0].ID != "F001" {
		t.Fatalf("第二版资产未写入：%+v err=%v", a2, err)
	}
}

// TestVariantCopiesParentAsset：variant 生成时复制父版本资产（source=variant，seat 沿用父主席）。
func TestVariantCopiesParentAsset(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "r28v.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_v','v@t.local',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	for _, h := range []struct{ id, role string }{{"ver_parent", "Backend Engineer"}, {"ver_child", "Platform Engineer"}} {
		if _, err := db.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,position,direction_id,created_at)
			VALUES(?,?,'','variant','',0,'正文',?,?,'',?)`, h.id, "acc_v", "h_"+h.id, h.role, now); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := reviewasset.ParseJSON(r28P1)
	parent := reviewasset.Build(reviewasset.BuildInput{AccountID: "acc_v", ReviewID: "rv_p", HistoryID: "ver_parent",
		TargetRole: "Backend Engineer", Seat: "vera", Source: reviewasset.SourceReview, Raw: raw})
	if _, err := reviewasset.Insert(db, parent); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO variant_runs(id,account_id,mode,master_history_id,company_name,jd_hash,status,output_history_id,created_at,completed_at)
		VALUES('vr_r28','acc_v','standard','ver_parent','Acme','jd_v','done','ver_child',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	svc := &Service{DB: db}
	svc.copyReviewAssetForVariant("acc_v", "vr_r28", "ver_child", "Platform Engineer", "Acme", "jd_v")
	child, err := reviewasset.GetByHistory(db, "acc_v", "ver_child")
	if err != nil {
		t.Fatalf("variant 未继承资产：%v", err)
	}
	if child.Source != reviewasset.SourceVariant || child.Seat != "vera" || child.ReviewID != "rv_p" {
		t.Fatalf("variant 资产 = source %s seat %s review %s", child.Source, child.Seat, child.ReviewID)
	}
	if len(child.Findings()) != 1 || child.TargetRole != "Platform Engineer" {
		t.Fatalf("variant 资产内容/目标岗位 = findings %d role %q", len(child.Findings()), child.TargetRole)
	}
	// 没有父资产 → 留空，不复制别的版本。
	if _, err := db.Exec(`UPDATE variant_runs SET master_history_id='ver_none' WHERE id='vr_r28'`); err != nil {
		t.Fatal(err)
	}
	svc.copyReviewAssetForVariant("acc_v", "vr_r28", "ver_no_parent", "X", "Y", "z")
	if _, err := reviewasset.GetByHistory(db, "acc_v", "ver_no_parent"); err == nil {
		t.Fatal("无父资产时不应写入资产")
	}
}

const r28RunP1 = `{
  "panel":[{"expert_id":"HR_EXPERT","simulated_professional_title":"HR","expertise":"匹配","selection_rationale":"初筛"},{"expert_id":"INITIAL_INTERVIEWER","simulated_professional_title":"一面","expertise":"真实度","selection_rationale":"核指标"},{"expert_id":"HIRING_MANAGER","simulated_professional_title":"经理","expertise":"落地","selection_rationale":"90天"},{"expert_id":"COMPANY_EXECUTIVE","simulated_professional_title":"高管","expertise":"成色","selection_rationale":"长期"},{"expert_id":"AI_SCREENING_EXPERT","simulated_professional_title":"ATS","expertise":"关键词","selection_rationale":"机器"}],
  "expert_assessments":[{"expert_id":"INITIAL_INTERVIEWER","observations":["R001 指标缺少口径"],"score_basis":"R001 需追问","decision":"request_clarification","decision_rationale":"口径说不清"}],
  "consolidated_findings":[{"finding_id":"F001","type":"evidence_gap","title":"指标缺少口径","expert_ids":["INITIAL_INTERVIEWER"],"priority":"P1","explanation":"只有结果没有算法","resume_source_ids":["R001"]}],
  "revision_operations":[{"revision_id":"E001","finding_ids":["F001"],"category":"wording","operation":"replace","target_source_id":"R001","target_text_head":"","replacement_text":"Built a payments platform","application_status":"ready_to_apply","placeholder_tokens":[]}],
  "keyword_plan":{"terms_to_add_or_strengthen":[],"terms_not_to_claim_without_evidence":[]},
  "do_not_change":[]
}`

const r28P2 = `{
  "schema_version":"4.3",
  "status":"ok",
  "resume":{"header":{"name":"Alex Chen","headline":{"text":"Backend Engineer"},"contacts":[],"links":[]},
    "sections":[{"id":"summary","type":"paragraphs","title":"Summary","items":[{"text":"Backend engineer."}]}]},
  "applied_operations":[{"revision_id":"E001","outcome":"applied"}],
  "dropped_units":[],
  "warnings":[]
}`

// TestRunRewriteWritesReviewAsset：真实 P2 路径（RunRewrite）在 finalize 后落资产。
func TestRunRewriteWritesReviewAsset(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "r28run.db"))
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
	must(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_run','run@t.local',?,?)`, now, now)
	must(`INSERT INTO resume_profiles(account_id,name,contacts_json,links_json,updated_at) VALUES('acc_run','Alex Chen','[]','[]',?)`, now)
	must(`INSERT INTO resume_snapshots(id,account_id,source_history_id,cleaned_text,units_json,created_at)
		VALUES('snap_run','acc_run','','cleaned',? ,?)`, `[{"id":"R001","section":"experience","kind":"bullet","text":"Grew revenue 2x"}]`, now)
	must(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,company_name,jd_hash,kind,units_json,p1_output,derived_json,score_json,status,prompt_version,created_at)
		VALUES('rv_run','acc_run','snap_run','hash','professional','Backend Engineer','Acme','jd','full','[]',?, '{}', '{"original_overall":60}','done','4.3',?)`, r28RunP1, now)
	must(`INSERT INTO review_submissions(id,review_id,approved_revision_ids_json,answers_json,user_text_json,created_at)
		VALUES('sub_run','rv_run','["E001"]','[]','{}',?)`, now)
	must(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,template_id,status,quota_counted,created_at)
		VALUES('rw_run','acc_run','rv_run','sub_run','modern','queued',1,?)`, now)
	svc := New(db, nil, nil, "")
	svc.LLM = &fakeLLM{text: r28P2}
	svc.RunRewrite("rw_run")
	var histID, status string
	if err := db.QueryRow(`SELECT new_history_id,status FROM rewrite_runs WHERE id='rw_run'`).Scan(&histID, &status); err != nil {
		t.Fatal(err)
	}
	if status != "done" || histID == "" {
		t.Fatalf("RunRewrite = status %s history %s", status, histID)
	}
	a, err := reviewasset.GetByHistory(db, "acc_run", histID)
	if err != nil {
		t.Fatalf("P2 finalize 后无评审资产：%v", err)
	}
	if a.Source != reviewasset.SourceReview || a.ReviewID != "rv_run" || len(a.Findings()) != 1 {
		t.Fatalf("资产 = source %s review %s findings %d", a.Source, a.ReviewID, len(a.Findings()))
	}
	if a.SeatDescription == "" || a.SeatFocus == "" {
		t.Fatalf("资产席位描述/关注点为空")
	}
}
