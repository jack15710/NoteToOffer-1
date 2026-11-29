package resume

import (
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/store"
)

const editP2Input = `{"RESUME_UNITS":"[R001] Reduced onboarding time and shipped 12 features",
	"PROFILE":{"name":"Alex Chen"},"APPROVED_OPERATIONS":[],"CANDIDATE_ANSWERS":[]}`

const editP2Output = `{"schema_version":"p2_v1","resume":{"header":{"name":"Alex Chen"},
	"sections":[{"id":"summary","type":"paragraphs","title":"Summary",
	"items":[{"text":"Cut onboarding time by 35% and shipped 12 features."}]}]}}`

// editSvc 造一个已完成 P2（带 resume_history 交付文本）的最小库。
func editSvc(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/edit.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	svc := New(st.DB, nil, nil, "")
	svc.EnsureV71Config()
	ts := time.Now().UTC().Format(time.RFC3339)
	if _, err := st.DB.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('a1','a1@test.local',?,?),('a2','a2@test.local',?,?)`,
		ts, ts, ts, ts); err != nil {
		t.Fatal(err)
	}
	oldText := "Cut onboarding time by 35% and shipped 12 features."
	if _, err := st.DB.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,is_master,full_text,text_hash,template_id,created_at)
		VALUES('ver_1','a1','','review_rewrite','',1,?,?,'modern',?)`, oldText, hashText(oldText), ts); err != nil {
		t.Fatal(err)
	}
	validation := `{"warnings":["number_not_sourced: 35% (Cut onboarding time by 35%)","header name != profile.name"],
		"errors":[],"number_warnings":[{"number":"35%","context":"Cut onboarding time by 35%","reason":"x"}]}`
	if _, err := st.DB.Exec(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,template_id,status,
		p2_input_json,p2_output_json,validation_json,new_history_id,quota_counted,created_at)
		VALUES('rw_1','a1','rv_1','sub_1','modern','done',?,?,?,'ver_1',1,?)`,
		editP2Input, editP2Output, validation, ts); err != nil {
		t.Fatal(err)
	}
	return svc
}

// TestEditRewriteReplacesTextAndRecomputesWarnings 替换 → 新 full_text + 重算 warning + 同步交付文本。
func TestEditRewriteReplacesTextAndRecomputesWarnings(t *testing.T) {
	svc := editSvc(t)
	out, err := svc.EditRewriteText("a1", "rw_1", []TextEdit{{From: "35%", To: "30%"}})
	if err != nil {
		t.Fatalf("编辑失败: %v", err)
	}
	if out.EditsApplied != 1 || !strings.Contains(out.FullText, "30%") || strings.Contains(out.FullText, "35%") {
		t.Fatalf("替换结果不对: applied=%d text=%q", out.EditsApplied, out.FullText)
	}
	if out.QuotaCounted {
		t.Fatal("编辑不得扣配额")
	}
	if len(out.NumberWarnings) != 1 || out.NumberWarnings[0].Number != "30%" {
		t.Fatalf("应重算出 30%% 仍无来源，实际 %+v", out.NumberWarnings)
	}
	// p2_output_json 已更新（导出/再次读取走新文本）。
	var p2out, validation, hist string
	if err := svc.DB.QueryRow(`SELECT p2_output_json,validation_json FROM rewrite_runs WHERE id='rw_1'`).Scan(&p2out, &validation); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p2out, "30%") || strings.Contains(p2out, "35%") {
		t.Fatalf("p2_output_json 未更新: %s", p2out)
	}
	if err := svc.DB.QueryRow(`SELECT full_text FROM resume_history WHERE id='ver_1'`).Scan(&hist); err != nil {
		t.Fatal(err)
	}
	if hist != out.FullText {
		t.Fatalf("resume_history.full_text 未同步:\n got=%q\nwant=%q", hist, out.FullText)
	}
	if !strings.Contains(validation, `"manual_edits":1`) || !strings.Contains(validation, "30%") {
		t.Fatalf("validation_json 未重算: %s", validation)
	}
	if !strings.Contains(validation, "header name != profile.name") {
		t.Fatalf("非数字 warning 不应被清掉: %s", validation)
	}
	// 公开读接口同样返回新文本与新 warnings。
	pub, err := svc.RewritePublic("a1", "rw_1")
	if err != nil {
		t.Fatal(err)
	}
	if pub["full_text"] != out.FullText {
		t.Fatalf("RewritePublic full_text 未更新")
	}
}

// TestEditRewriteDeleteAndEmptyWarnings 删除数字（to 为空）→ 无来源 warning 清空。
func TestEditRewriteDeleteAndEmptyWarnings(t *testing.T) {
	svc := editSvc(t)
	if _, err := svc.EditRewriteText("a1", "rw_1", []TextEdit{{From: " by 35%", To: ""}}); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	pub, err := svc.RewritePublic("a1", "rw_1")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(pub["full_text"].(string), "35%") {
		t.Fatalf("删除后仍有 35%%：%s", pub["full_text"])
	}
	if nw, ok := pub["number_warnings"].([]any); !ok || len(nw) != 0 {
		t.Fatalf("删除后 number_warnings 应为空，实际 %#v", pub["number_warnings"])
	}
}

// TestEditRewriteRejectsNoMatch / 空 edits / 未完成 / 他人资源。
func TestEditRewriteRejectsBadInput(t *testing.T) {
	svc := editSvc(t)
	if _, err := svc.EditRewriteText("a1", "rw_1", []TextEdit{{From: "does-not-exist", To: "x"}}); err == nil {
		t.Fatal("没有匹配原文应报错")
	} else if _, ok := err.(*BadInputError); !ok {
		t.Fatalf("应为 BadInputError（422），实际 %#v", err)
	}
	if _, err := svc.EditRewriteText("a1", "rw_1", nil); err == nil {
		t.Fatal("空 edits 应报错")
	}
	if _, err := svc.EditRewriteText("a1", "rw_1", []TextEdit{{From: "  ", To: "x"}}); err == nil {
		t.Fatal("空 from 应报错")
	}
	if _, err := svc.EditRewriteText("a2", "rw_1", []TextEdit{{From: "35%", To: "30%"}}); err == nil {
		t.Fatal("他人 rewrite 应 404 语义（GetRewrite 报错）")
	}
	if _, err := svc.DB.Exec(`UPDATE rewrite_runs SET status='running' WHERE id='rw_1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EditRewriteText("a1", "rw_1", []TextEdit{{From: "35%", To: "30%"}}); err == nil {
		t.Fatal("未完成 rewrite 应 409")
	} else if _, ok := err.(*ConflictError); !ok {
		t.Fatalf("应为 ConflictError（409），实际 %#v", err)
	}
}

// TestEditRewriteNoQuotaLedger 编辑不写配额账本（不扣生成/其它权益）。
func TestEditRewriteNoQuotaLedger(t *testing.T) {
	svc := editSvc(t)
	before := 0
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries`).Scan(&before)
	if _, err := svc.EditRewriteText("a1", "rw_1", []TextEdit{{From: "12 features", To: "14 features"}}); err != nil {
		t.Fatal(err)
	}
	var after int
	_ = svc.DB.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries`).Scan(&after)
	if after != before {
		t.Fatalf("编辑写了配额账本：%d → %d", before, after)
	}
}
