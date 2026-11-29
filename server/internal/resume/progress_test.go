// progress_test.go — r107：评审中「已讨论字数」进度。
package resume

import (
	"testing"
	"time"

	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/store"
)

func TestReviewProgressCharsExposedWhileRunning(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/pg.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_pg','pg@t.local',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,status,created_at)
		VALUES('rv_pg','acc_pg','snap','h','professional','PM','running',?)`, now); err != nil {
		t.Fatal(err)
	}
	svc := New(st.DB, nil, nil, "")

	// 未运行时不下发
	out, err := svc.ReviewPublic("acc_pg", "rv_pg")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out["progress_chars"]; ok {
		t.Fatalf("未运行不应下发 progress_chars: %v", out["progress_chars"])
	}

	ctr := &llm.CharsCounter{}
	ctr.Add(1234)
	svc.progressStart("rv_pg", ctr)
	out, err = svc.ReviewPublic("acc_pg", "rv_pg")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := out["progress_chars"].(int64); got != 1234 {
		t.Fatalf("progress_chars=%v，期望 1234", out["progress_chars"])
	}

	svc.progressStop("rv_pg")
	out, _ = svc.ReviewPublic("acc_pg", "rv_pg")
	if _, ok := out["progress_chars"]; ok {
		t.Fatal("结束后不应再下发")
	}
}
