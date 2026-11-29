package studentresume

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/store"
)

type fakeLLM struct {
	fail bool
	p1   string
	p2   string
	rt   string
	last string
}

func (f *fakeLLM) CompleteText(_ context.Context, _, slot, _, _ string, _ int, _ float64) (llm.Resp, error) {
	f.last = slot
	if f.fail {
		return llm.Resp{}, errors.New("fake llm failure")
	}
	if strings.HasPrefix(slot, "P1_STUDENT_") {
		return llm.Resp{Text: f.p1, TokensIn: 10, TokensOut: 5}, nil
	}
	if slot == "ROUNDTABLE_STUDENT" {
		return llm.Resp{Text: f.rt, TokensIn: 10, TokensOut: 5}, nil
	}
	return llm.Resp{Text: f.p2, TokensIn: 10, TokensOut: 5}, nil
}

const p1Fixture = `{"schema_version":"student-1.0","consolidated_findings":[{"finding_id":"F1","type":"evidence_gap","text":"Add course evidence"}],"candidate_questions":[{"question_id":"Q1","question":"Which course?"}],"revision_operations":[{"revision_id":"E1","operation":"replace","target_source_id":"R002","replacement_text":"Built a course project."}],"panel":[{"seat":"recruiter"}],"expert_assessments":[{"expert_id":"AI_SCREENING_EXPERT"}],"synthesis":{"verdict":"ok"},"keyword_plan":{"terms_to_add_or_strengthen":[]},"limitations":[{"note":"student"}],"scorecard":{"original_overall":50,"projected_overall":60}}`
const p2Fixture = `{"resume":{"header":{"name":"Student A","contacts":[],"links":[]},"sections":[{"id":"summary","type":"paragraphs","title":"Summary","items":[{"text":"CS student"}]},{"id":"education","type":"education","title":"Education","entries":[{"organization":"University of Example","role":"B.S. Computer Science","bullets":["Built a course project."]}]}]},"warnings":[]}`
const rtFixture = `{"schema_version":"student_roundtable_1.0","panel":[{"seat":"recruiter","view":"Add course evidence"},{"seat":"coach","view":"Practice project stories"}],"opinions":["Add course evidence","Practice project stories"],"findings":[{"finding_id":"RF1","text":"Missing course evidence"}],"risks":[{"risk_id":"RR1","text":"No metrics"}]}`

func newTestService(t *testing.T) (*Service, *fakeLLM) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "sr.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := EnsureSchema(st.DB); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsurePromptSlots(st.DB); err != nil {
		t.Fatal(err)
	}
	f := &fakeLLM{p1: p1Fixture, p2: p2Fixture, rt: rtFixture}
	svc := New(st.DB, f)
	svc.Async = false
	return svc, f
}

const sampleResume = `STUDENT A
SUMMARY
Computer science student interested in backend systems.
EDUCATION
University of Example - B.S. Computer Science
PROJECTS
- Built a course project with Go and SQL.
- Presented results to a class of 30 students.
SKILLS
Go, SQL, Git`

const sampleResumeZH = `张三
SUMMARY
计算机专业学生，关注后端系统。
EDUCATION
示例大学 - 计算机科学学士
PROJECTS
- 用 Go 和 SQL 完成课程项目。
- 向 30 人的班级展示结果。
SKILLS
Go, SQL, Git`

func TestStudentResumeEndToEndIsolated(t *testing.T) {
	svc, f := newTestService(t)
	sn, err := svc.CreateSnapshot("acct_a", "pasted", "", sampleResume)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	rv, err := svc.CreateReview("acct_a", sn.ID, "Backend Intern", "Example", "Go backend internship", "en")
	if err != nil {
		t.Fatalf("review: %v", err)
	}
	svc.RunReview(rv.ID)
	got, err := svc.GetReview("acct_a", rv.ID)
	if err != nil || got.Status != "done" {
		t.Fatalf("review state: %+v err=%v", got, err)
	}
	if got.PromptVersion != "pv_p1_student_en_v1" {
		t.Fatalf("P1 prompt_version=%q", got.PromptVersion)
	}
	if f.last != "P1_STUDENT_EN" {
		t.Fatalf("P1 slot=%q", f.last)
	}
	pub, err := svc.ReviewPublic("acct_a", rv.ID)
	if err != nil || pub["findings"] == nil || pub["operations"] == nil {
		t.Fatalf("report: %+v err=%v", pub, err)
	}
	if pub["input_language"] != "en" || pub["report_language"] != "en" || pub["resume_language"] != "en" {
		t.Fatalf("language fields: %+v", pub)
	}
	for _, k := range []string{"panel", "expert_assessments", "synthesis", "keyword_plan", "limitations"} {
		if _, ok := pub[k]; !ok {
			t.Fatalf("report missing %s: %+v", k, pub)
		}
	}
	if q := svc.AllQuotas("acct_a"); len(q) != 4 || q["student_review"].Period != "month" || q["student_review"].Limit != 1 {
		t.Fatalf("quota state: %+v", q)
	}
	sub, err := svc.Submit("acct_a", rv.ID, []string{"E1"}, []map[string]any{{"question_id": "Q1", "answer": "Course project"}}, map[string]string{"note": "confirmed"})
	if err != nil || sub == "" {
		t.Fatalf("submit: %s err=%v", sub, err)
	}
	rw, err := svc.Generate("acct_a", rv.ID, sub, "ats_classic")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	svc.RunRewrite(rw.ID)
	w, err := svc.GetRewrite("acct_a", rw.ID)
	if err != nil || w.Status != "done" || w.NewHistoryID == "" {
		t.Fatalf("rewrite: %+v err=%v", w, err)
	}
	if w.PromptVersion != "pv_p2_student_en_v1" {
		t.Fatalf("P2 prompt_version=%q", w.PromptVersion)
	}
	if f.last != "P2_STUDENT_EN" {
		t.Fatalf("P2 slot=%q", f.last)
	}
	h, err := svc.HistoryOne("acct_a", w.NewHistoryID)
	if err != nil || !strings.Contains(h.FullText, "course project") {
		t.Fatalf("history: %+v err=%v", h, err)
	}
	asset, err := svc.Asset("acct_a", rv.ID)
	if err != nil || asset["history_id"] != w.NewHistoryID {
		t.Fatalf("asset: %+v err=%v", asset, err)
	}
	// 普通表不得写入。
	for _, table := range []string{"review_runs", "rewrite_runs", "resume_history", "review_assets"} {
		var n int
		if err := svc.DB.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if n != 0 {
			t.Fatalf("普通表 %s 被写入 %d 行", table, n)
		}
	}
	// 学生表必须有行。
	for _, table := range []string{"student_resume_snapshots", "student_review_runs", "student_review_submissions", "student_rewrite_runs", "student_resume_history", "student_review_assets"} {
		var n int
		if err := svc.DB.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil || n == 0 {
			t.Fatalf("学生表 %s 无行/错误 n=%d err=%v", table, n, err)
		}
	}
	// 跨账号不可读。
	if _, err := svc.GetReview("acct_other", rv.ID); err == nil {
		t.Fatal("跨账号读取学生评审应失败")
	}
}

// TestStudentResumeChineseUsesZhSlots r63：中文学生链路的 P1/P2 必须选 P1_STUDENT_ZH /
// P2_STUDENT_ZH（不再复用专业线 P1_REVIEW_ZH / P2_REWRITE_ZH）。
func TestStudentResumeChineseUsesZhSlots(t *testing.T) {
	svc, f := newTestService(t)
	sn, err := svc.CreateSnapshot("acct_zh", "pasted", "", sampleResumeZH)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	rv, err := svc.CreateReview("acct_zh", sn.ID, "后端实习生", "示例公司", "Go 后端实习", "zh")
	if err != nil {
		t.Fatalf("review: %v", err)
	}
	svc.RunReview(rv.ID)
	got, err := svc.GetReview("acct_zh", rv.ID)
	if err != nil || got.Status != "done" {
		t.Fatalf("review state: %+v err=%v", got, err)
	}
	if f.last != "P1_STUDENT_ZH" {
		t.Fatalf("中文 P1 slot=%q，期望 P1_STUDENT_ZH", f.last)
	}
	if got.PromptVersion != "pv_p1_student_zh_v1" {
		t.Fatalf("中文 P1 prompt_version=%q", got.PromptVersion)
	}
	sub, err := svc.Submit("acct_zh", rv.ID, []string{"E1"}, []map[string]any{{"question_id": "Q1", "answer": "课程项目"}}, map[string]string{"note": "confirmed"})
	if err != nil || sub == "" {
		t.Fatalf("submit: %s err=%v", sub, err)
	}
	rw, err := svc.Generate("acct_zh", rv.ID, sub, "ats_classic")
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	svc.RunRewrite(rw.ID)
	if f.last != "P2_STUDENT_ZH" {
		t.Fatalf("中文 P2 slot=%q，期望 P2_STUDENT_ZH", f.last)
	}
	w, err := svc.GetRewrite("acct_zh", rw.ID)
	if err != nil || w.Status != "done" {
		t.Fatalf("rewrite: %+v err=%v", w, err)
	}
	if w.PromptVersion != "pv_p2_student_zh_v1" {
		t.Fatalf("中文 P2 prompt_version=%q", w.PromptVersion)
	}
}

func TestStudentQuotaAndFailureRefund(t *testing.T) {
	svc, f := newTestService(t)
	sn, err := svc.CreateSnapshot("acct_q", "pasted", "", sampleResume)
	if err != nil {
		t.Fatal(err)
	}
	rv, err := svc.CreateReview("acct_q", sn.ID, "Backend Intern", "", "", "en")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateReview("acct_q", sn.ID, "Backend Intern 2", "", "", "en"); err == nil {
		t.Fatal("第二学生评审应额度不足")
	}
	// 第一次失败 → 退款；退款后仍可创建。
	// 第一次评审失败 → 退学生 review 额度；之后可重新创建。
	f.fail = true
	svc.RunReview(rv.ID)
	got, _ := svc.GetReview("acct_q", rv.ID)
	if got.Status != "failed" {
		t.Fatalf("失败评审状态=%s", got.Status)
	}
	rv2, err := svc.CreateReview("acct_q", sn.ID, "Retry", "", "", "en")
	if err != nil {
		t.Fatalf("失败退款后应可重试: %v", err)
	}
	svc.RunReview(rv2.ID)
	if _, err := svc.CreateReview("acct_q", sn.ID, "After refund", "", "", "en"); err != nil {
		t.Fatalf("失败退款后第二次也应可创建: %v", err)
	}
}

func TestStudentPromptDefaultsIndependent(t *testing.T) {
	svc, _ := newTestService(t)
	var p1Body, p2Body string
	if err := svc.DB.QueryRow(`SELECT body FROM prompt_versions WHERE slot='P1_STUDENT_EN' AND status='active'`).Scan(&p1Body); err != nil {
		t.Fatal(err)
	}
	if err := svc.DB.QueryRow(`SELECT body FROM prompt_versions WHERE slot='P2_STUDENT_EN' AND status='active'`).Scan(&p2Body); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p1Body, `"schema_version": "4.3"`) || len(strings.Split(strings.TrimSpace(p2Body), "\n")) < 150 {
		t.Fatalf("学生默认正文不对: p1=%d p2lines=%d", len(p1Body), len(strings.Split(strings.TrimSpace(p2Body), "\n")))
	}
	var n int
	if err := svc.DB.QueryRow(`SELECT COUNT(*) FROM prompt_versions WHERE slot IN ('P1_REVIEW_EN','P2_REWRITE_EN')`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("学生测试不应注册普通 P1/P2: n=%d err=%v", n, err)
	}
}

func TestStudentChineseNameNotRejected(t *testing.T) {
	svc, _ := newTestService(t)
	text := "张三\nSUMMARY\n计算机专业学生，关注后端系统。\nEDUCATION\n示例大学 - 计算机科学学士\nPROJECTS\n- 用 Go 和 SQL 完成课程项目。\n- 向 30 人的班级展示结果。\nSKILLS\nGo, SQL, Git"
	sn, err := svc.CreateSnapshot("acct_cn", "pasted", "", text)
	if err != nil {
		t.Fatalf("中文姓名不应被拒绝: %v", err)
	}
	if _, err := svc.CreateReview("acct_cn", sn.ID, "后端实习生", "", "", "zh"); err != nil {
		t.Fatalf("中文输入/姓名创建评审失败: %v", err)
	}
}

func TestStudentExportPDFDOCXTextLayerAndIsolation(t *testing.T) {
	svc, _ := newTestService(t)
	sn, err := svc.CreateSnapshot("acct_exp", "pasted", "", sampleResume)
	if err != nil {
		t.Fatal(err)
	}
	rv, err := svc.CreateReview("acct_exp", sn.ID, "Intern", "", "", "en")
	if err != nil {
		t.Fatal(err)
	}
	svc.RunReview(rv.ID)
	sub, err := svc.Submit("acct_exp", rv.ID, []string{"E1"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	rw, err := svc.Generate("acct_exp", rv.ID, sub, "modern")
	if err != nil {
		t.Fatal(err)
	}
	svc.RunRewrite(rw.ID)
	w, _ := svc.GetRewrite("acct_exp", rw.ID)
	hist, err := svc.HistoryOne("acct_exp", w.NewHistoryID)
	if err != nil {
		t.Fatal(err)
	}
	if hist.ResumeJSON == "" || hist.ResumeJSON == "{}" {
		t.Fatal("history resume_json 未持久化")
	}
	pdf, ct, fn, err := svc.ExportFile("acct_exp", hist.ID, "pdf", "modern")
	if err != nil || ct != "application/pdf" || !strings.HasPrefix(string(pdf), "%PDF") || !strings.HasSuffix(fn, ".pdf") {
		t.Fatalf("pdf %v ct=%s fn=%s", err, ct, fn)
	}
	_ = os.WriteFile("/tmp/r39-student.pdf", pdf, 0600)
	docx, ct2, fn2, err := svc.ExportFile("acct_exp", hist.ID, "docx", "../../bad")
	if err != nil || !strings.Contains(ct2, "wordprocessingml") || !strings.HasSuffix(fn2, ".docx") {
		t.Fatalf("docx %v ct=%s fn=%s", err, ct2, fn2)
	}
	_ = os.WriteFile("/tmp/r39-student.docx", docx, 0600)
	zr, err := zip.NewReader(bytes.NewReader(docx), int64(len(docx)))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			rc, _ := f.Open()
			var b bytes.Buffer
			_, _ = b.ReadFrom(rc)
			rc.Close()
			found = strings.Contains(b.String(), "Course project") || strings.Contains(b.String(), "CS student")
		}
	}
	if !found {
		t.Fatal("DOCX 文本层缺少学生内容")
	}
	if _, _, _, err := svc.ExportFile("acct_other", hist.ID, "pdf", "modern"); err == nil {
		t.Fatal("跨账号导出应失败")
	}
	if !strings.Contains(fn2, "ats_classic") && !strings.Contains(fn2, "modern") {
		t.Fatalf("文件名未归一: %s", fn2)
	}
}
