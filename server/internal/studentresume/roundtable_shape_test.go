package studentresume

import (
	"strings"
	"testing"
)

// r63c（审查 P2-16）：圆桌走 jsonout 修复梯子后，非 strict 解析不能把半截 panel/opinions
// 当成功；至少 2 席 + opinions 非空，否则 fail 退款（与旧实现严格 JSON 失败即 fail 一致）。

func roundtableSetup(t *testing.T) (*Service, *fakeLLM, string) {
	t.Helper()
	svc, f := newTestService(t)
	acct := "acct_rt_shape"
	sn, err := svc.CreateSnapshot(acct, "pasted", "", sampleResume)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	rv, err := svc.CreateReview(acct, sn.ID, "Backend Intern", "Example", "Go backend internship", "en")
	if err != nil {
		t.Fatalf("review: %v", err)
	}
	svc.RunReview(rv.ID)
	got, err := svc.GetReview(acct, rv.ID)
	if err != nil || got.Status != "done" {
		t.Fatalf("review state: %+v err=%v", got, err)
	}
	return svc, f, rv.ID
}

func roundtableRunStatus(t *testing.T, svc *Service, reviewID string) string {
	t.Helper()
	var status string
	if err := svc.DB.QueryRow(`SELECT status FROM student_roundtable_runs WHERE review_id=? ORDER BY created_at DESC LIMIT 1`, reviewID).Scan(&status); err != nil {
		t.Fatalf("roundtable run: %v", err)
	}
	return status
}

func TestStudentRoundtableStrictShapePasses(t *testing.T) {
	svc, f, reviewID := roundtableSetup(t)
	f.rt = rtFixture
	out, err := svc.Roundtable("acct_rt_shape", reviewID)
	if err != nil {
		t.Fatalf("strict 圆桌应成功: %v", err)
	}
	if got := len(asSliceAny(out["panel"])); got < 2 {
		t.Fatalf("panel=%d，期望 >=2", got)
	}
	if got := len(asSliceAny(out["opinions"])); got == 0 {
		t.Fatal("opinions 不应为空")
	}
	if roundtableRunStatus(t, svc, reviewID) != "done" {
		t.Fatal("run 应为 done")
	}
}

func TestStudentRoundtableRejectsTruncatedPanel(t *testing.T) {
	svc, f, reviewID := roundtableSetup(t)
	f.rt = `{"schema_version":"student_roundtable_1.0","panel":[{"seat":"recruiter","view":"Add course evidence"` // 截断：仅 1 席
	_, err := svc.Roundtable("acct_rt_shape", reviewID)
	if err == nil || !strings.Contains(err.Error(), "roundtable JSON incomplete") {
		t.Fatalf("截断 panel 应 fail，实际 err=%v", err)
	}
	if got := roundtableRunStatus(t, svc, reviewID); got != "failed" {
		t.Fatalf("run status=%s，期望 failed", got)
	}
}

func TestStudentRoundtableRejectsEmptyOpinions(t *testing.T) {
	svc, f, reviewID := roundtableSetup(t)
	f.rt = `{"schema_version":"student_roundtable_1.0","panel":[{"seat":"recruiter"},{"seat":"coach"}],"opinions":[]` // 2 席但无 opinions（也未闭合）
	_, err := svc.Roundtable("acct_rt_shape", reviewID)
	if err == nil || !strings.Contains(err.Error(), "opinions empty") {
		t.Fatalf("空 opinions 应 fail，实际 err=%v", err)
	}
	if got := roundtableRunStatus(t, svc, reviewID); got != "failed" {
		t.Fatalf("run status=%s，期望 failed", got)
	}
}

// 结构被确定性修复（level != strict）但 panel/opinions 完整：应放行，不能误杀。
func TestStudentRoundtableRepairedFullShapePasses(t *testing.T) {
	svc, f, reviewID := roundtableSetup(t)
	f.rt = rtFixture + "]" // 多余根闭合符：strict 失败，修复后内容完整
	out, err := svc.Roundtable("acct_rt_shape", reviewID)
	if err != nil {
		t.Fatalf("修复后形状完整应放行: %v", err)
	}
	if got := len(asSliceAny(out["panel"])); got < 2 {
		t.Fatalf("panel=%d，期望 >=2", got)
	}
}
