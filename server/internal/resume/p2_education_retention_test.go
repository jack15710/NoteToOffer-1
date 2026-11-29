package resume

import (
	"database/sql"
	"strings"
	"testing"
)

// r63 用户拍板的硬规则：输入有 education 段时，P2 输出不得把教育经历全删。
// 首次命中重发一次；重发仍 0 条 → needs_attention + warning（不静默删光，也不失败退款）。

const p2EduOneEntry = `{"schema_version":"4.3","status":"ok","language":"en","resume":{"header":{"name":"Alex Chen","headline":{"text":"Backend Engineer"},"contacts":[],"links":[]},"sections":[{"id":"experience","type":"experience","title":"Experience","entries":[{"organization":"Northwind","role":"Senior Backend Engineer","period":"2021 - Present","bullets":[{"text":"Rebuilt checkout, cutting p99 latency by 40 percent."}]}]},{"id":"education","type":"education","title":"Education","entries":[{"institution":"ABC University","credential":"B.Tech in Computer Science","period":"2018 - 2022","details":[]}]}]},"applied_operations":[{"revision_id":"E001","outcome":"applied"}],"dropped_units":[],"warnings":[]}`

const p2EduNoEntry = `{"schema_version":"4.3","status":"ok","language":"en","resume":{"header":{"name":"Alex Chen","headline":{"text":"Backend Engineer"},"contacts":[],"links":[]},"sections":[{"id":"experience","type":"experience","title":"Experience","entries":[{"organization":"Northwind","role":"Senior Backend Engineer","period":"2021 - Present","bullets":[{"text":"Rebuilt checkout, cutting p99 latency by 40 percent."}]}]}]},"applied_operations":[{"revision_id":"E001","outcome":"applied"}],"dropped_units":[],"warnings":[]}`

// newP2EducationSvc 在标准 P2 测试库上把快照 units 替换成「工作经验 + 两条教育」。
func newP2EducationSvc(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	svc, db := newP2TruncationSvc(t)
	units := `[{"id":"R001","seq":1,"section":"experience","kind":"bullet","text":"Grew revenue 2x"},` +
		`{"id":"R010","seq":10,"section":"education","kind":"bullet","text":"2018 - 2022 B.Tech in Computer Science"},` +
		`{"id":"R011","seq":11,"section":"education","kind":"bullet","text":"2023 - 2024 Higher Secondary"}]`
	if _, err := db.Exec(`UPDATE resume_snapshots SET units_json=? WHERE id='snap_trunc'`, units); err != nil {
		t.Fatal(err)
	}
	return svc, db
}

func runP2ForEducation(t *testing.T, svc *Service, texts ...string) *seqLLM {
	t.Helper()
	fake := &seqLLM{texts: texts}
	svc.LLM = fake
	svc.RunRewrite("rw_trunc")
	return fake
}

func p2StatusAndOutput(t *testing.T, db *sql.DB) (status, histID, p2out, validation string) {
	t.Helper()
	if err := db.QueryRow(`SELECT status, COALESCE(new_history_id,''), COALESCE(p2_output_json,''), COALESCE(validation_json,'')
		FROM rewrite_runs WHERE id='rw_trunc'`).Scan(&status, &histID, &p2out, &validation); err != nil {
		t.Fatal(err)
	}
	return
}

func TestP2EducationDroppedRetriesOnceAndRestores(t *testing.T) {
	svc, db := newP2EducationSvc(t)
	fake := runP2ForEducation(t, svc, p2EduNoEntry, p2EduOneEntry)

	if fake.calls != 2 {
		t.Fatalf("教育经历被删光应重发一次（2 次 LLM 调用），实际 %d 次", fake.calls)
	}
	status, histID, p2out, _ := p2StatusAndOutput(t, db)
	if status != "done" || histID == "" {
		t.Fatalf("重发后保留 1 条教育应成功：status=%s hist=%s", status, histID)
	}
	if !strings.Contains(p2out, `"type":"education"`) {
		t.Fatalf("最终 P2 输出应含 education 段: %s", p2out)
	}
}

func TestP2EducationDroppedTwiceNeedsAttentionWithWarning(t *testing.T) {
	svc, db := newP2EducationSvc(t)
	fake := runP2ForEducation(t, svc, p2EduNoEntry, p2EduNoEntry)

	if fake.calls != 2 {
		t.Fatalf("两次都删光教育应恰好重发一次，实际 %d 次", fake.calls)
	}
	status, histID, p2out, validation := p2StatusAndOutput(t, db)
	if status != "needs_attention" {
		t.Fatalf("重发仍 0 条应 needs_attention（不许静默删光），实际 %s", status)
	}
	if histID == "" {
		t.Fatal("needs_attention 仍应交付草稿（版本落库），不能失败退款")
	}
	if !strings.Contains(p2out, `"code":"education_dropped"`) {
		t.Fatalf("P2 输出缺 education_dropped warning: %s", p2out)
	}
	if !strings.Contains(validation, `"education_retention"`) || !strings.Contains(validation, FailEducationDropped) {
		t.Fatalf("validation 应记录 education_retention/error_code: %s", validation)
	}
}

func TestP2EducationKeptPassesFirstTry(t *testing.T) {
	svc, db := newP2EducationSvc(t)
	fake := runP2ForEducation(t, svc, p2EduOneEntry)

	if fake.calls != 1 {
		t.Fatalf("保留 1 条教育不应重发，实际 %d 次", fake.calls)
	}
	status, histID, _, _ := p2StatusAndOutput(t, db)
	if status != "done" || histID == "" {
		t.Fatalf("保留 1 条教育应通过：status=%s hist=%s", status, histID)
	}
}

func TestP2NoEducationInputNotBlocked(t *testing.T) {
	svc, db := newP2TruncationSvc(t) // 该库 units 只有 experience，无 education
	fake := runP2ForEducation(t, svc, p2EduNoEntry)

	if fake.calls != 1 {
		t.Fatalf("输入无 education 时不应拦截/重发，实际 %d 次", fake.calls)
	}
	status, histID, _, _ := p2StatusAndOutput(t, db)
	if status != "done" || histID == "" {
		t.Fatalf("输入无 education 应正常完成：status=%s hist=%s", status, histID)
	}
}

// 提示词（go:embed）必须与硬规则同步：EN/ZH 的不可协商原则都要有教育经历保留条款。
func TestP2PromptsCarryEducationRetentionRule(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"en", p2Template, "P9. Education retention"},
		{"zh", p2TemplateZH, "P9. 教育经历保留"},
	} {
		if !strings.Contains(tc.body, tc.want) {
			t.Fatalf("%s P2 提示词缺教育保留硬规则（%q）", tc.name, tc.want)
		}
	}
}
