package resume

import (
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/entitlements"
)

func TestSweepInterruptedRunsMarksFailedAndRefunds(t *testing.T) {
	svc, _ := rewriteSvc(t, "standard")
	now := time.Now().UTC()
	old := now.Add(-16 * time.Minute).Format(time.RFC3339)
	fresh := now.Format(time.RFC3339)

	reviewBase := svc.Remaining("a1", entitlements.FeatureReview)
	if _, err := svc.ent().Consume("a1", entitlements.FeatureReview, "rv_zombie"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DB.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,kind,status,quota_counted,created_at)
		VALUES('rv_zombie','a1','sn_1','hash','professional','Backend Engineer','full','running',1,?)`, old); err != nil {
		t.Fatal(err)
	}
	// 未超时的 running 不能被扫掉。
	if _, err := svc.DB.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,kind,status,quota_counted,created_at)
		VALUES('rv_fresh','a1','sn_1','hash','professional','Backend Engineer','full','running',1,?)`, fresh); err != nil {
		t.Fatal(err)
	}

	genBase := svc.Remaining("a1", entitlements.FeatureGenerate)
	if _, err := svc.ent().Consume("a1", entitlements.FeatureGenerate, "rw_zombie"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DB.Exec(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,status,quota_counted,created_at)
		VALUES('rw_zombie','a1','rv_zombie','sub_zombie','running',1,?)`, old); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DB.Exec(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,status,quota_counted,created_at)
		VALUES('rw_fresh','a1','rv_fresh','sub_fresh','running',1,?)`, fresh); err != nil {
		t.Fatal(err)
	}

	res, err := svc.SweepInterruptedRuns(15 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if res.Reviews != 1 || res.Rewrites != 1 {
		t.Fatalf("sweep=%+v，期望 reviews=1 rewrites=1", res)
	}

	var status, code, msg string
	if err := svc.DB.QueryRow(`SELECT status,error_code,error FROM review_runs WHERE id='rv_zombie'`).Scan(&status, &code, &msg); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || code != "INTERRUPTED" || !strings.Contains(msg, "评审中断") {
		t.Fatalf("review=%s/%s/%q", status, code, msg)
	}
	if got := svc.Remaining("a1", entitlements.FeatureReview); got != reviewBase {
		t.Fatalf("评审退额后 remaining=%d，期望 %d", got, reviewBase)
	}

	if err := svc.DB.QueryRow(`SELECT status,error_code,error FROM rewrite_runs WHERE id='rw_zombie'`).Scan(&status, &code, &msg); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || code != "INTERRUPTED" || !strings.Contains(msg, "生成中断") {
		t.Fatalf("rewrite=%s/%s/%q", status, code, msg)
	}
	if got := svc.Remaining("a1", entitlements.FeatureGenerate); got != genBase {
		t.Fatalf("生成退额后 remaining=%d，期望 %d", got, genBase)
	}

	// 未超时的 running 保持原状。
	if err := svc.DB.QueryRow(`SELECT status FROM review_runs WHERE id='rv_fresh'`).Scan(&status); err != nil || status != "running" {
		t.Fatalf("fresh review status=%s err=%v", status, err)
	}
	if err := svc.DB.QueryRow(`SELECT status FROM rewrite_runs WHERE id='rw_fresh'`).Scan(&status); err != nil || status != "running" {
		t.Fatalf("fresh rewrite status=%s err=%v", status, err)
	}

	// 幂等：再扫一次不再计数，也不重复退款。
	res2, err := svc.SweepInterruptedRuns(15 * time.Minute)
	if err != nil || res2.Reviews != 0 || res2.Rewrites != 0 {
		t.Fatalf("二次 sweep=%+v err=%v", res2, err)
	}
	if got := svc.Remaining("a1", entitlements.FeatureReview); got != reviewBase {
		t.Fatalf("二次 sweep 后评审 remaining=%d，期望 %d", got, reviewBase)
	}
}
