package interview

import (
	"testing"
	"time"

	"pivotpath/server/internal/config"
)

func TestR84ConfigDefaultsAndCatalog(t *testing.T) {
	cfg, err := config.New("../../config")
	if err != nil {
		t.Fatal(err)
	}
	iv := cfg.Server().Interview
	if iv.VAD.WaitNudgeMs != 15000 || iv.VAD.WaitConfirmMs != 25000 || iv.VAD.WaitForceEndMs != 35000 ||
		iv.VAD.WaitConfirmTimeoutMs != 10000 || iv.VAD.WaitMaxContinue != 2 || iv.VAD.AnswerEndMs != 6000 ||
		iv.VAD.ASRExtendMax != 2 || iv.VAD.ASRExtendMs != 1500 || iv.VAD.MinAnswerMs != 1500 || iv.VAD.MaxAnswerSec != 120 {
		t.Fatalf("r84 vad defaults=%+v", iv.VAD)
	}
	// r88：门限三元组必须有非零默认——server.json 的 vad 段不再携带旧字段，
	// 零值直出会把客户端 VAD 门限毒化成 0（静音判定全废，r87 P0 根因）。
	if iv.VAD.NoiseMult <= 0 || iv.VAD.ThreshMin <= 0 || iv.VAD.ThreshMax <= iv.VAD.ThreshMin {
		t.Fatalf("r88 vad threshold defaults poisoned: noise_mult=%v thresh_min=%v thresh_max=%v",
			iv.VAD.NoiseMult, iv.VAD.ThreshMin, iv.VAD.ThreshMax)
	}
	if len(iv.FinishPhrasesZH) != 5 || len(iv.FinishPhrasesEN) != 5 ||
		iv.FinishPhraseHoldMs != 2000 || iv.PreflightTimeoutMs != 3000 || iv.SubmitTimeoutMs != 10000 || iv.SubmitMaxFailures != 2 {
		t.Fatalf("r84 finish/submit defaults=%+v", iv)
	}
	svc, _ := createP0Svc(t)
	cat := svc.Catalog()
	vad := cat["vad"].(interface{})
	_ = vad
	for _, k := range []string{"wait_nudge_ms", "wait_confirm_ms", "wait_force_end_ms", "wait_confirm_timeout_ms",
		"wait_max_continue", "answer_end_ms", "asr_extend_max", "asr_extend_ms", "min_answer_ms", "max_answer_sec"} {
		if _, ok := cat["finish_phrases"].(map[string]any)[k]; ok {
			t.Fatalf("unexpected finish_phrases key %s", k)
		}
		_ = k
	}
	if v, ok := cat["vad"]; !ok || v == nil {
		t.Fatal("catalog vad missing")
	}
	if cat["finish_phrases"] == nil || cat["preflight_timeout_ms"] == nil || cat["submit_max_failures"] == nil {
		t.Fatalf("catalog r84 fields missing: %v", cat)
	}
}

func TestR84FinishNewReasons(t *testing.T) {
	for _, reason := range []string{"silent_end", "server_error"} {
		svc, _ := createP0Svc(t)
		sid, _ := createFull(t, svc, "a1", "ruth")
		// 允许全新 reason 落 session 与报告。
		_, err := svc.FinishWithReason("a1", sid, reason)
		if err != nil {
			t.Fatalf("%s: %v", reason, err)
		}
		var got string
		if err := svc.DB.QueryRow(`SELECT ended_reason FROM interview_sessions WHERE id=?`, sid).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != reason {
			t.Fatalf("ended_reason=%q，期望 %q", got, reason)
		}
		_ = time.Now()
	}
}
