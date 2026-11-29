package resume

import (
	"path/filepath"
	"strings"
	"testing"

	"pivotpath/server/internal/store"
)

// r43b 相似确认：语料口径回归。
// 关键：parse 去重 → 同一份简历第二次评审用同一个 snapshot_id，必须仍能命中（不能排除当前快照）。

const simTextA = `Alex Chen
Backend Engineer | alex@example.com

SUMMARY
Backend engineer with 4 years building payment systems for high-growth fintech companies.

EXPERIENCE
Stripe — Software Engineer
Jun 2022 – Present
- Built a fraud scoring service handling 1.2M requests/day, cutting chargebacks by 18%.
- Led migration from a Rails monolith to 6 Go microservices, reducing p99 latency by 40%.
- Mentored 3 junior engineers and ran the weekly design review.

SKILLS
Languages: Python, Go, SQL
Cloud: AWS, GCP`

type simFixture struct {
	svc *Service
	db  *store.Store
}

func simSvc(t *testing.T) *simFixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "sim.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &simFixture{svc: &Service{DB: st.DB}, db: st}
}

func (f *simFixture) snapshot(t *testing.T, id, account, text string) {
	t.Helper()
	if _, err := f.db.DB.Exec(`INSERT INTO resume_snapshots(id,account_id,source_history_id,cleaned_text,preprocessing_notes,profile_json,units_json,created_at)
		VALUES(?,?,'',?,'','{}','[]','2026-11-20T00:00:00Z')`, id, account, text); err != nil {
		t.Fatal(err)
	}
}

func (f *simFixture) doneReview(t *testing.T, id, account, snapshotID, role string) {
	t.Helper()
	if _, err := f.db.DB.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,status,created_at)
		VALUES(?,?,?,'h','professional',?,'done','2026-11-20T00:00:00Z')`, id, account, snapshotID, role); err != nil {
		t.Fatal(err)
	}
}

func TestSimilarityScoreBasics(t *testing.T) {
	if got := Similarity(simTextA, simTextA); got != 1 {
		t.Fatalf("相同文本 similarity = %v，期望 1", got)
	}
	other := "Registered nurse with ICU experience. Patient triage, medication administration, and family communication."
	if got := Similarity(simTextA, other); got >= SimilarityThreshold {
		t.Fatalf("完全不同的简历 similarity = %v，不应 ≥ %.2f", got, SimilarityThreshold)
	}
	// 少量改动（改数字/加一行）仍应 ≥0.85
	edited := strings.ReplaceAll(simTextA, "1.2M", "2.4M") + "\n- Added a new bullet about mentoring."
	if got := Similarity(simTextA, edited); got < SimilarityThreshold {
		t.Fatalf("小改简历 similarity = %v，期望 ≥ %.2f", got, SimilarityThreshold)
	}
	// 中文：双字组 + 改动一字仍应高相似
	zh := "负责风控规则引擎，日均处理 800 万次请求，将误拦截率降低 12%。主导单体服务拆分。"
	zh2 := "负责风控规则引擎，日均处理 900 万次请求，将误拦截率降低 12%。主导单体服务拆分。"
	if got := Similarity(zh, zh2); got < 0.7 {
		t.Fatalf("中文小改 similarity = %v，偏低", got)
	}
}

// 新 snapshot、无 done 评审 → 不弹（第一次评审）。
func TestFindSimilarResumeFreshSnapshotNoHit(t *testing.T) {
	f := simSvc(t)
	f.snapshot(t, "sn_1", "a1", simTextA)
	if got := f.svc.FindSimilarResume("a1", simTextA); got != nil {
		t.Fatalf("首次评审不应命中相似：%+v", got)
	}
}

// 同一 snapshot 已有 done 评审 → 再评同一文本必须命中（parse 去重后 snapshot_id 不变）。
func TestFindSimilarResumeSameSnapshotAfterDoneReview(t *testing.T) {
	f := simSvc(t)
	f.snapshot(t, "sn_1", "a1", simTextA)
	f.doneReview(t, "rv_1", "a1", "sn_1", "Backend Engineer")
	got := f.svc.FindSimilarResume("a1", simTextA)
	if got == nil {
		t.Fatal("同 snapshot 二次评审应命中相似（不能按 snapshot_id 排除当前快照）")
	}
	if got.Similarity != 1 {
		t.Fatalf("sim = %v，期望 1", got.Similarity)
	}
	if got.SnapshotID != "sn_1" || got.Title != "Backend Engineer" || got.CreatedAt == "" {
		t.Fatalf("similar_to 字段不全：%+v", got)
	}
	if got.Title == "" {
		t.Fatalf("similar_to.title 不得为空：%+v", got)
	}
}

// 不同文本不弹。
func TestFindSimilarResumeDifferentTextNoHit(t *testing.T) {
	f := simSvc(t)
	f.snapshot(t, "sn_1", "a1", simTextA)
	f.doneReview(t, "rv_1", "a1", "sn_1", "Backend Engineer")
	got := f.svc.FindSimilarResume("a1", "Registered nurse with ICU experience. Patient triage and medication administration.")
	if got != nil {
		t.Fatalf("不同简历不应命中：%+v", got)
	}
}

// 旧库 upload 历史行不参与（否则首次评审会命中解析前的自己）；非 upload 历史行参与。
func TestFindSimilarResumeSkipsLegacyUploadHistory(t *testing.T) {
	f := simSvc(t)
	if _, err := f.db.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('a1','a1@test.local','2026-11-20T00:00:00Z','2026-11-20T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	ins := func(id, source string) {
		if _, err := f.db.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,created_at)
			VALUES(?,?,?,?, '',0,?,'h','2026-11-20T00:00:00Z')`, id, "a1", "", source, simTextA); err != nil {
			t.Fatal(err)
		}
	}
	ins("ver_upload", "upload")
	if got := f.svc.FindSimilarResume("a1", simTextA); got != nil {
		t.Fatalf("upload 旧行不应参与相似确认：%+v", got)
	}
	ins("ver_review", "review_rewrite")
	got := f.svc.FindSimilarResume("a1", simTextA)
	if got == nil || got.HistoryID != "ver_review" || got.Source != "history" {
		t.Fatalf("非 upload 历史行应命中：%+v", got)
	}
	if got.Title != "Master resume" {
		t.Fatalf("position 为空时 title 应为 Master resume，实际 %q", got.Title)
	}
}

// title 兜底优先级：target_role → company_name → Master resume（UI 不能显示空标题）。
func TestFindSimilarResumeTitleFallback(t *testing.T) {
	f := simSvc(t)
	f.snapshot(t, "sn_1", "a1", simTextA)
	if _, err := f.db.DB.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,company_name,status,created_at)
		VALUES('rv_1','a1','sn_1','h','professional','','Acme Corp','done','2026-11-20T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	got := f.svc.FindSimilarResume("a1", simTextA)
	if got == nil || got.Title != "Acme Corp" {
		t.Fatalf("role 为空应回退 company：%+v", got)
	}
	if !strings.Contains(got.CreatedAt, "T") {
		t.Fatalf("created_at 应为 ISO 时间（客户端自行格式化）：%q", got.CreatedAt)
	}
	if _, err := f.db.DB.Exec(`UPDATE review_runs SET company_name='' WHERE id='rv_1'`); err != nil {
		t.Fatal(err)
	}
	got = f.svc.FindSimilarResume("a1", simTextA)
	if got == nil || got.Title != "Master resume" {
		t.Fatalf("role/company 都为空应为 Master resume：%+v", got)
	}
}
