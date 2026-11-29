package resume

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/store"
)

// v7.1 r25（IV-P0-02）：v7.1 生成的版本必须落 position/direction_id，否则面试 Create 400。
// 这里直接验证版本线唯一写入口 finalizeRewrite。

func interviewP0Svc(t *testing.T) (*Service, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "p0.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := New(st.DB, nil, nil, "")
	if n := svc.EnsureV71Config(); n != wantSeedCount() {
		t.Fatalf("config seed=%d, want %d", n, wantSeedCount())
	}
	ts := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC).Format(time.RFC3339)
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('a1','a1@test.local',?,?)`, ts, ts); err != nil {
		t.Fatal(err)
	}
	// 评审目标岗位 + 同名 active 方向（方向解析的确定性来源）。
	if _, err := st.DB.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,status,created_at)
		VALUES('rv_p0','a1','sn_p0','h','professional','Backend Engineer','done',?)`, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO directions(id,account_id,title,role_family,status,origin,created_at)
		VALUES('dir_p0','a1','Backend Engineer','backend','active','manual',?)`, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,created_at)
		VALUES('ver_parent','a1','','upload','',1,'OLD','h0',?)`, ts); err != nil {
		t.Fatal(err)
	}
	return svc, ts
}

func TestFinalizeRewriteWritesPositionAndDirection(t *testing.T) {
	svc, ts := interviewP0Svc(t)
	if _, err := svc.DB.Exec(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,status,quota_counted,created_at)
		VALUES('rw_p0','a1','rv_p0','sub_p0','queued',1,?)`, ts); err != nil {
		t.Fatal(err)
	}
	histID, err := svc.finalizeRewrite(rewriteFinalize{
		RewriteID: "rw_p0", AccountID: "a1", TemplateID: "modern", ParentFallback: "ver_parent",
		Text: "NEW TEXT", Status: "done", P2Input: "{}", P2Output: "{}", Validation: "{}",
	})
	if err != nil {
		t.Fatalf("finalizeRewrite: %v", err)
	}
	var position, direction string
	if err := svc.DB.QueryRow(`SELECT position, direction_id FROM resume_history WHERE id=?`, histID).Scan(&position, &direction); err != nil {
		t.Fatal(err)
	}
	if position != "Backend Engineer" {
		t.Fatalf("position = %q，期望 review target_role", position)
	}
	if direction != "dir_p0" {
		t.Fatalf("direction_id = %q，期望同名 active 方向 dir_p0", direction)
	}
}

func TestSetHistoryDirectionBinding(t *testing.T) {
	svc, ts := interviewP0Svc(t)
	if _, err := svc.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,created_at)
		VALUES('ver_upload','a1','','upload','',0,'UPLOAD','h1',?)`, ts); err != nil {
		t.Fatal(err)
	}
	// 只给岗位：同名 active 方向自动补 direction_id。
	row, err := svc.SetHistoryDirection("a1", "ver_upload", "Backend Engineer", "")
	if err != nil {
		t.Fatalf("SetHistoryDirection position: %v", err)
	}
	if row.Position != "Backend Engineer" || row.DirectionID != "dir_p0" {
		t.Fatalf("只绑岗位结果 = %+v", row)
	}
	// 只给方向：标题补 position。
	if _, err := svc.DB.Exec(`INSERT INTO directions(id,account_id,title,role_family,status,origin,created_at)
		VALUES('dir_pm','a1','Product Manager','product','active','manual',?)`, ts); err != nil {
		t.Fatal(err)
	}
	row, err = svc.SetHistoryDirection("a1", "ver_upload", "", "dir_pm")
	if err != nil {
		t.Fatalf("SetHistoryDirection direction: %v", err)
	}
	if row.Position != "Product Manager" || row.DirectionID != "dir_pm" {
		t.Fatalf("只绑方向结果 = %+v", row)
	}
	// 跨账号：不存在（不泄露）。
	if _, err := svc.SetHistoryDirection("a2", "ver_upload", "Hacked", ""); err != sql.ErrNoRows {
		t.Fatalf("跨账号绑定错误 = %v，期望 sql.ErrNoRows", err)
	}
	var pos string
	_ = svc.DB.QueryRow(`SELECT position FROM resume_history WHERE id='ver_upload'`).Scan(&pos)
	if pos != "Product Manager" {
		t.Fatalf("跨账号请求改到了他人版本：%q", pos)
	}
}

const p0VariantJSON = `{
  "schema_version": "4.3",
  "resume": {
    "header": {"name": "Alex Chen", "headline": {"text": "Payments Platform Engineer"}, "contacts": [], "links": []},
    "sections": [
      {"id": "summary", "type": "paragraphs", "title": "Summary", "items": [
        {"text": "Payments platform engineer focused on reliable checkout services."}
      ]}
    ]
  },
  "change_log": ["aligned summary"],
  "keyword_coverage": {"Go": true}
}`

func TestVariantWritesPositionAndDirection(t *testing.T) {
	svc, ts := interviewP0Svc(t)
	if _, err := svc.DB.Exec(`INSERT INTO directions(id,account_id,title,role_family,status,origin,created_at)
		VALUES('dir_pay','a1','Payments Platform Engineer','backend','active','manual',?)`, ts); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DB.Exec(`INSERT INTO variant_runs(id,account_id,mode,master_history_id,jd_text,jd_hash,company_name,status,quota_counted,created_at)
		VALUES('vr_p0','a1','standard','ver_parent','JD','jh','Northwind','queued',1,?)`, ts); err != nil {
		t.Fatal(err)
	}
	svc.LLM = &fakeLLM{text: p0VariantJSON}
	svc.RunVariant(context.Background(), "vr_p0", "a1", "standard", "MASTER", "JD", "Northwind", "Payments Platform Engineer", "en")

	var histID string
	if err := svc.DB.QueryRow(`SELECT output_history_id FROM variant_runs WHERE id='vr_p0'`).Scan(&histID); err != nil {
		t.Fatalf("variant 未完成: %v", err)
	}
	var position, direction, source, variantOf, variantMode string
	if err := svc.DB.QueryRow(`SELECT position, direction_id, source, variant_of, variant_mode FROM resume_history WHERE id=?`, histID).Scan(&position, &direction, &source, &variantOf, &variantMode); err != nil {
		t.Fatal(err)
	}
	if source != "variant" || position != "Payments Platform Engineer" || direction != "dir_pay" ||
		variantOf != "vr_p0" || variantMode != "standard" {
		t.Fatalf("variant 版本 = source:%s position:%q direction:%q variant_of:%q mode:%q",
			source, position, direction, variantOf, variantMode)
	}
}

// 保持 llm.Resp 引用（fakeLLM 在其他测试文件已定义，可能被编译顺序影响——显式使用一次）。
var _ = llm.Resp{}
