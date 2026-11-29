package resume

import "testing"

// 可观测：评审/生成的 *_runs.model 必须记录实际 provider/model（自查「结果和以前不一样」）。

func TestReviewRecordsAndExposesModel(t *testing.T) {
	svc, st, stub := newNoEvidenceReviewSvc(t)
	stub.provider, stub.model = "deepseek", "deepseek-chat"
	svc.RunReview("rv_ne")

	var model string
	if err := st.DB.QueryRow(`SELECT COALESCE(model,'') FROM review_runs WHERE id='rv_ne'`).Scan(&model); err != nil {
		t.Fatal(err)
	}
	if model != "deepseek/deepseek-chat" {
		t.Fatalf("review_runs.model=%q，期望 deepseek/deepseek-chat", model)
	}
	out, err := svc.ReviewPublic("acc_ne", "rv_ne")
	if err != nil {
		t.Fatalf("ReviewPublic: %v", err)
	}
	if got := str(out["model"]); got != "deepseek/deepseek-chat" {
		t.Fatalf("GET review 应下发实际模型，实际 %q", got)
	}

	// 换成智谱再跑一次：记录必须是实际值，不能写死 DeepSeek。
	if _, err := st.DB.Exec(`UPDATE review_runs SET status='queued', error='', error_code='' WHERE id='rv_ne'`); err != nil {
		t.Fatal(err)
	}
	svc.LLM = &captureLLM{texts: []string{noEvidenceP1Minimal}, provider: "zhipu", model: "glm-5.3"}
	svc.RunReview("rv_ne")
	if err := st.DB.QueryRow(`SELECT COALESCE(model,'') FROM review_runs WHERE id='rv_ne'`).Scan(&model); err != nil {
		t.Fatal(err)
	}
	if model != "zhipu/glm-5.3" {
		t.Fatalf("换供应商后 review_runs.model=%q，期望 zhipu/glm-5.3", model)
	}
}

func TestRewriteRecordsModel(t *testing.T) {
	svc, db := newP2TruncationSvc(t)
	svc.LLM = &captureLLM{texts: []string{p2CompleteForTruncation}, provider: "deepseek", model: "deepseek-chat"}
	svc.RunRewrite("rw_trunc")

	var status, model string
	if err := db.QueryRow(`SELECT status, COALESCE(model,'') FROM rewrite_runs WHERE id='rw_trunc'`).
		Scan(&status, &model); err != nil {
		t.Fatal(err)
	}
	if status != "done" {
		t.Fatalf("rewrite status=%s", status)
	}
	if model != "deepseek/deepseek-chat" {
		t.Fatalf("rewrite_runs.model=%q，期望 deepseek/deepseek-chat", model)
	}
}
