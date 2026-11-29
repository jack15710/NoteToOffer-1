package resume

import (
	"context"
	"encoding/json"
	"testing"

	"pivotpath/server/internal/llm"
)

func TestAttachModelFallback(t *testing.T) {
	v := map[string]any{}
	attachModelFallback(v, llm.Resp{})
	if _, ok := v["model_fallback"]; ok {
		t.Fatal("正常命中不应写 model_fallback")
	}
	fb := &llm.ModelFallback{Requested: "wm_claude", Used: "deepseek/deepseek-chat", Reason: "missing_key:ANTHROPIC_API_KEY"}
	attachModelFallback(v, llm.Resp{Fallback: fb})
	got, ok := v["model_fallback"].(*llm.ModelFallback)
	if !ok || got.Requested != "wm_claude" || got.Reason != "missing_key:ANTHROPIC_API_KEY" {
		t.Fatalf("validation.model_fallback = %#v", v["model_fallback"])
	}
}

func TestReviewValidationRecordsModelFallback(t *testing.T) {
	svc, _, stub := newNoEvidenceReviewSvc(t)
	stub.fallback = &llm.ModelFallback{Requested: "wm_claude", Used: "deepseek/deepseek-chat", Reason: "missing_key:ANTHROPIC_API_KEY"}
	svc.RunReview("rv_ne")
	var status, raw, model string
	if err := svc.DB.QueryRow(`SELECT status, COALESCE(validation_json,''), COALESCE(model,'') FROM review_runs WHERE id='rv_ne'`).Scan(&status, &raw, &model); err != nil {
		t.Fatal(err)
	}
	if status != "done" {
		t.Fatalf("review status=%s", status)
	}
	if model != "deepseek/deepseek-chat" {
		t.Fatalf("review_runs.model=%q，期望实际回落模型", model)
	}
	var validation map[string]any
	if err := json.Unmarshal([]byte(raw), &validation); err != nil {
		t.Fatal(err)
	}
	fb, _ := validation["model_fallback"].(map[string]any)
	if fb["requested"] != "wm_claude" || fb["reason"] != "missing_key:ANTHROPIC_API_KEY" {
		t.Fatalf("validation.model_fallback = %v", validation["model_fallback"])
	}
}

type fallbackSeqLLM struct{ calls int }

func (f *fallbackSeqLLM) CompleteText(_ context.Context, _, _, _, _ string, _ int, _ float64) (llm.Resp, error) {
	f.calls++
	return llm.Resp{Text: p2CompleteForTruncation, Provider: "deepseek", Model: "deepseek-chat",
		Fallback: &llm.ModelFallback{Requested: "wm_claude", Used: "deepseek/deepseek-chat", Reason: "model_disabled"}}, nil
}

func TestRewriteValidationRecordsModelFallback(t *testing.T) {
	svc, db := newP2TruncationSvc(t)
	fake := &fallbackSeqLLM{}
	svc.LLM = fake
	svc.RunRewrite("rw_trunc")
	var status, raw, model string
	if err := db.QueryRow(`SELECT status, COALESCE(validation_json,''), COALESCE(model,'') FROM rewrite_runs WHERE id='rw_trunc'`).Scan(&status, &raw, &model); err != nil {
		t.Fatal(err)
	}
	if status != "done" {
		var e, d string
		_ = db.QueryRow(`SELECT error, error_detail FROM rewrite_runs WHERE id='rw_trunc'`).Scan(&e, &d)
		t.Fatalf("rewrite status=%s err=%s detail=%s", status, e, d)
	}
	if model != "deepseek/deepseek-chat" {
		t.Fatalf("rewrite_runs.model=%q，期望实际回落模型", model)
	}
	var validation map[string]any
	if err := json.Unmarshal([]byte(raw), &validation); err != nil {
		t.Fatal(err)
	}
	fb, _ := validation["model_fallback"].(map[string]any)
	if fb["requested"] != "wm_claude" || fb["reason"] != "model_disabled" {
		t.Fatalf("rewrite validation.model_fallback = %v", validation["model_fallback"])
	}
}
