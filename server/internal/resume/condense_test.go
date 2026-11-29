package resume

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"pivotpath/server/internal/llm"
)

type condenseLLM struct {
	replies []string
	slots   []string
	prompts []string
}

func (f *condenseLLM) CompleteText(_ context.Context, _, slot, _, user string, _ int, _ float64) (llm.Resp, error) {
	f.slots = append(f.slots, slot)
	f.prompts = append(f.prompts, user)
	if len(f.replies) == 0 {
		return llm.Resp{}, context.DeadlineExceeded
	}
	r := f.replies[0]
	f.replies = f.replies[1:]
	return llm.Resp{Text: r}, nil
}

func TestParseLengthGuidance(t *testing.T) {
	cases := []struct {
		in   any
		want int
	}{
		{"one page", 1}, {"1 page", 1}, {"single page", 1}, {"no more than 1 page", 1},
		{"two pages", 2}, {"2 pages", 2}, {"1-2 pages", 2}, {"1–2 pages", 2}, {"3 pages", 3},
		{"", 2}, {nil, 2}, {"as long as needed", 2},
	}
	for _, c := range cases {
		if got := parseLengthGuidance(c.in); got != c.want {
			t.Errorf("parseLengthGuidance(%v)=%d，期望 %d", c.in, got, c.want)
		}
	}
}

func TestCondenseRatio(t *testing.T) {
	if got := condenseRatio(2, 2.6); got != 0.35 {
		t.Errorf("2.6→2 页 ratio=%.3f，期望 0.35", got)
	}
	if got := condenseRatio(2, 3); got != 0.45 {
		t.Errorf("3→2 页 ratio=%.3f，期望 0.45", got)
	}
	if got := condenseRatio(2, 2); got != 0 {
		t.Errorf("不超页 ratio=%.3f，期望 0", got)
	}
}

func condenseFixtureResume(short bool) map[string]any {
	bullet := "Rebuilt the checkout service, cutting p99 latency by 40% while handling 50,000 orders per day for Northwind Commerce."
	if short {
		bullet = "Rebuilt checkout, cutting p99 latency 40% on 50,000 daily orders."
	}
	return map[string]any{
		"schema_version": "1.0",
		"resume": map[string]any{
			"header": map[string]any{
				"name":     "Alex Chen",
				"headline": map[string]any{"text": "Backend Engineer"},
				"contacts": []any{map[string]any{"type": "email", "value": "alex@example.com"}},
			},
			"sections": []any{
				map[string]any{"id": "summary", "type": "paragraphs", "title": "Summary",
					"items": []any{map[string]any{"text": "Backend engineer focused on payments."}}},
				map[string]any{"id": "experience", "type": "experience", "title": "Experience",
					"entries": []any{map[string]any{
						"organization": "Northwind Commerce", "role": "Senior Backend Engineer", "period": "2021 - Present",
						"bullets": []any{map[string]any{"text": bullet}},
					}}},
				map[string]any{"id": "skills", "type": "skills", "title": "Skills",
					"groups": []any{
						map[string]any{"label": "Languages", "items": []any{map[string]any{"text": "Go, Python, SQL"}}},
						map[string]any{"label": "Systems", "items": []any{map[string]any{"text": "PostgreSQL, Kafka"}}},
					}},
				map[string]any{"id": "education", "type": "education", "title": "Education",
					"entries": []any{map[string]any{"institution": "Example University", "credential": "B.S. Computer Science"}}},
			},
		},
	}
}

func TestCondenseInvariants(t *testing.T) {
	orig := condenseFixtureResume(false)
	good := condenseFixtureResume(true)
	p1 := map[string]bool{"go": true}
	if err := validateCondenseInvariants(orig, good, p1); err != nil {
		t.Fatalf("合法压缩不应被拦截: %v", err)
	}

	badNum := condenseFixtureResume(true)
	// 直接删除 50,000 → 数字集合变化
	raw := jsonString(badNum)
	badNum = parseJSONForTest(t, strings.ReplaceAll(raw, "50,000", ""))
	if err := validateCondenseInvariants(orig, badNum, p1); err == nil || !strings.Contains(err.Error(), "numbers") {
		t.Fatalf("丢数字应被拦截，实际 %v", err)
	}

	badKW := condenseFixtureResume(true)
	secs := arr(strMap(badKW["resume"])["sections"])
	skills := strMap(secs[2])
	skills["groups"] = []any{map[string]any{"label": "Languages", "items": []any{map[string]any{"text": "Go, Python"}}}}
	if err := validateCondenseInvariants(orig, badKW, p1); err == nil || !strings.Contains(err.Error(), "keywords") {
		t.Fatalf("丢关键词应被拦截，实际 %v", err)
	}

	badEdu := condenseFixtureResume(true)
	secs = arr(strMap(badEdu["resume"])["sections"])
	edu := strMap(secs[3])
	edu["entries"] = []any{arr(edu["entries"])[0], arr(edu["entries"])[0]} // 教育条目 1→2（名字集合不变）
	if err := validateCondenseInvariants(orig, badEdu, p1); err == nil || !strings.Contains(err.Error(), "education") {
		t.Fatalf("教育条目减少应被拦截，实际 %v", err)
	}

	badOrder := condenseFixtureResume(true)
	secs = arr(strMap(badOrder["resume"])["sections"])
	secs[1], secs[2] = secs[2], secs[1]
	if err := validateCondenseInvariants(orig, badOrder, p1); err == nil || !strings.Contains(err.Error(), "section order") {
		t.Fatalf("章节顺序变化应被拦截，实际 %v", err)
	}
}

func parseJSONForTest(t *testing.T, s string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCondenseRetriesBadOutputThenAccepts(t *testing.T) {
	orig := condenseFixtureResume(false)
	good := condenseFixtureResume(true)
	bad := parseJSONForTest(t, strings.ReplaceAll(jsonString(good), "50,000", ""))
	f := &condenseLLM{replies: []string{jsonString(bad), jsonString(good)}}
	svc := &Service{LLM: f}
	render := func(m map[string]any) (int, error) {
		if strings.Contains(renderResumeText(m["resume"]), "daily orders") {
			return 1, nil
		}
		return 2, nil
	}
	out := svc.condenseForFit(context.Background(), "a1", "en", orig, 3, 1,
		map[string]any{"length_guidance": "one page"}, p1KeywordSet(orig), render)
	if out.Attempts != 2 {
		t.Fatalf("attempts=%d，期望 2（第一次坏输出被拦，第二次成功）", out.Attempts)
	}
	if len(out.Candidates) != 1 || out.Final == nil || out.Final.Pages != 1 {
		t.Fatalf("candidates=%d final=%+v，期望 1 个且 1 页", len(out.Candidates), out.Final)
	}
	if len(out.Errors) != 1 || !strings.Contains(out.Errors[0], "numbers") {
		t.Fatalf("应记录坏输出原因，实际 %v", out.Errors)
	}
	if f.slots[0] != "CONDENSE_EN" || len(f.slots) != 2 {
		t.Fatalf("slots=%v", f.slots)
	}
}

func TestCondenseTwiceBadLeavesNoVersion(t *testing.T) {
	orig := condenseFixtureResume(false)
	bad := parseJSONForTest(t, strings.ReplaceAll(jsonString(condenseFixtureResume(true)), "40%", ""))
	f := &condenseLLM{replies: []string{jsonString(bad), jsonString(bad)}}
	svc := &Service{LLM: f}
	out := svc.condenseForFit(context.Background(), "a1", "zh", orig, 3, 1, nil,
		p1KeywordSet(orig), func(m map[string]any) (int, error) { return 2, nil })
	if out.Attempts != 2 || len(out.Candidates) != 0 || out.Final != nil {
		t.Fatalf("两次坏输出应无版本: attempts=%d candidates=%d final=%+v", out.Attempts, len(out.Candidates), out.Final)
	}
	if f.slots[0] != "CONDENSE_ZH" {
		t.Fatalf("中文链路应选 CONDENSE_ZH，实际 %s", f.slots[0])
	}
}

func TestSaveCondensedVersionsKeepsOriginalAndMarksFinalMaster(t *testing.T) {
	svc, _ := rewriteSvc(t, "standard")
	ts := "2026-11-23T10:00:00Z"
	if _, err := svc.DB.Exec(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,status,quota_counted,created_at)
		VALUES('rw_c','a1','rv_1','sub_c','queued',1,?)`, ts); err != nil {
		t.Fatal(err)
	}
	orig := condenseFixtureResume(false)
	origID, err := svc.finalizeRewrite(rewriteFinalize{
		RewriteID: "rw_c", AccountID: "a1", TemplateID: "t01", Text: "ORIGINAL P2 TEXT",
		Status: "done", P2Input: "{}", P2Output: jsonString(orig), Validation: "{}",
	})
	if err != nil {
		t.Fatalf("finalize: %v", err)
	}
	c1 := condenseCandidate{Output: condenseFixtureResume(true), Text: "CONDENSED ONE", Pages: 2, Ratio: 0.45}
	c2 := condenseCandidate{Output: condenseFixtureResume(true), Text: "CONDENSED TWO", Pages: 1, Ratio: 0.60}
	validation := map[string]any{"target_pages": 1, "actual_pages": 1, "over_length": false,
		"condense_attempts": 2, "condense_ratio": 0.45}
	finalID, err := svc.saveCondensedVersions("a1", "rw_c", origID, "t01", []condenseCandidate{c1, c2}, validation, 2, 0.45)
	if err != nil {
		t.Fatalf("save condensed: %v", err)
	}
	if finalID == "" || finalID == origID {
		t.Fatalf("finalID=%q orig=%q", finalID, origID)
	}
	var n int
	if err := svc.DB.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE account_id='a1' AND source='condensed'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("condensed rows=%d err=%v，期望 2", n, err)
	}
	var origSource string
	var origMaster int
	if err := svc.DB.QueryRow(`SELECT source,is_master FROM resume_history WHERE id=?`, origID).Scan(&origSource, &origMaster); err != nil {
		t.Fatal(err)
	}
	if origSource != "review_rewrite" || origMaster != 0 {
		t.Fatalf("原始版本应保留且非 master: source=%s master=%d", origSource, origMaster)
	}
	var masterID string
	if err := svc.DB.QueryRow(`SELECT id FROM resume_history WHERE account_id='a1' AND is_master=1`).Scan(&masterID); err != nil {
		t.Fatal(err)
	}
	if masterID != finalID {
		t.Fatalf("master=%s，期望最终压缩版 %s", masterID, finalID)
	}
	var newHist, p2, validationJSON, condensedCol string
	var attempts int
	var ratio float64
	if err := svc.DB.QueryRow(`SELECT new_history_id,p2_output_json,validation_json,condense_attempts,condense_ratio,condensed_history_id FROM rewrite_runs WHERE id='rw_c'`).
		Scan(&newHist, &p2, &validationJSON, &attempts, &ratio, &condensedCol); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 || ratio != 0.45 || condensedCol != finalID {
		t.Fatalf("rewrite_runs 压缩列不正确: attempts=%d ratio=%v id=%q", attempts, ratio, condensedCol)
	}
	if newHist != finalID {
		t.Fatalf("new_history_id=%s，期望 %s", newHist, finalID)
	}
	if !strings.Contains(p2, "daily orders") {
		t.Fatalf("rewrite p2_output_json 未切到压缩版: %s", p2[:min(len(p2), 200)])
	}
	if !strings.Contains(validationJSON, finalID) {
		t.Fatalf("validation 缺 condensed_history_id: %s", validationJSON)
	}
	pub, err := svc.RewritePublic("a1", "rw_c")
	if err != nil {
		t.Fatal(err)
	}
	if pub["over_length"] != false || pub["target_pages"] != float64(1) || pub["condensed_history_id"] != finalID {
		t.Fatalf("RewritePublic 未暴露页数字段: %v", pub)
	}
}

// TestRunRewriteOverflowTriggersCondense 端到端：P1 要求 1 页 → 200 条 bullet 的 P2
// 排版到底仍超页 → 调 CONDENSE → 新 condensed 版本行（不覆盖原版本）→ 实测 1 页交付。
func TestRunRewriteOverflowTriggersCondense(t *testing.T) {
	svc, db := newP2TruncationSvc(t)
	p1 := parseJSONForTest(t, r28RunP1)
	p1["structure_recommendations"] = map[string]any{"length_guidance": "one page"}
	if _, err := db.Exec(`UPDATE review_runs SET p1_output=? WHERE id='rv_trunc'`, jsonString(p1)); err != nil {
		t.Fatal(err)
	}
	bullet := "Built a payment service, cutting p99 latency by 40% while handling 50,000 orders per day at Northwind Commerce."
	many := make([]any, 0, 200)
	for i := 0; i < 200; i++ {
		many = append(many, map[string]any{"text": bullet})
	}
	p2 := map[string]any{
		"schema_version": "4.3", "status": "ok", "language": "en",
		"resume": map[string]any{
			"header": map[string]any{"name": "Alex Chen", "headline": map[string]any{"text": "Backend Engineer"}, "contacts": []any{}, "links": []any{}},
			"sections": []any{
				map[string]any{"id": "summary", "type": "paragraphs", "title": "Summary", "items": []any{map[string]any{"text": "Backend engineer focused on payments."}}},
				map[string]any{"id": "experience", "type": "experience", "title": "Experience", "entries": []any{map[string]any{
					"organization": "Northwind Commerce", "role": "Senior Backend Engineer", "period": "2021 - Present", "bullets": many,
				}}},
				map[string]any{"id": "skills", "type": "skills", "title": "Skills", "groups": []any{
					map[string]any{"label": "Languages", "items": []any{map[string]any{"text": "Go, Python, SQL"}}},
					map[string]any{"label": "Systems", "items": []any{map[string]any{"text": "PostgreSQL, Kafka"}}},
				}},
			},
		},
		"applied_operations": []any{map[string]any{"revision_id": "E001", "outcome": "applied"}},
		"dropped_units":      []any{}, "warnings": []any{},
	}
	condensed := map[string]any{
		"schema_version": "1.0",
		"resume": map[string]any{
			"header": map[string]any{"name": "Alex Chen", "headline": map[string]any{"text": "Backend Engineer"}, "contacts": []any{}, "links": []any{}},
			"sections": []any{
				map[string]any{"id": "summary", "type": "paragraphs", "title": "Summary", "items": []any{map[string]any{"text": "Backend engineer focused on payments."}}},
				map[string]any{"id": "experience", "type": "experience", "title": "Experience", "entries": []any{map[string]any{
					"organization": "Northwind Commerce", "role": "Senior Backend Engineer", "period": "2021 - Present",
					"bullets": []any{map[string]any{"text": "Cut p99 latency 40% on 50,000 daily orders at Northwind."}},
				}}},
				map[string]any{"id": "skills", "type": "skills", "title": "Skills", "groups": []any{
					map[string]any{"label": "Languages", "items": []any{map[string]any{"text": "Go, Python, SQL"}}},
					map[string]any{"label": "Systems", "items": []any{map[string]any{"text": "PostgreSQL, Kafka"}}},
				}},
			},
		},
		"changes_summary": []any{"shortened experience bullets"},
	}
	fake := &seqLLM{texts: []string{jsonString(p2), jsonString(condensed)}}
	svc.LLM = fake

	svc.RunRewrite("rw_trunc")

	var status string
	var p2In, p2Out, validationJSON string
	if err := db.QueryRow(`SELECT status,p2_input_json,p2_output_json,validation_json FROM rewrite_runs WHERE id='rw_trunc'`).
		Scan(&status, &p2In, &p2Out, &validationJSON); err != nil {
		t.Fatal(err)
	}
	if status != "done" {
		t.Fatalf("status=%s", status)
	}
	if !strings.Contains(p2In, `"max_pages":1`) {
		t.Fatalf("P2 输入 constraints.max_pages 未采用 P1 的 1 页: %s", p2In[:min(len(p2In), 300)])
	}
	if !strings.Contains(p2Out, "Cut p99 latency") {
		t.Fatalf("最终 p2_output_json 应是压缩版: %s", p2Out[:min(len(p2Out), 240)])
	}
	var validation map[string]any
	if err := json.Unmarshal([]byte(validationJSON), &validation); err != nil {
		t.Fatal(err)
	}
	if got := int(validation["target_pages"].(float64)); got != 1 {
		t.Fatalf("target_pages=%v，期望 1", validation["target_pages"])
	}
	if got := int(validation["actual_pages"].(float64)); got > 1 {
		t.Fatalf("actual_pages=%v，期望 ≤1", validation["actual_pages"])
	}
	if validation["over_length"] != false {
		t.Fatalf("over_length=%v，期望 false", validation["over_length"])
	}
	if got := int(validation["condense_attempts"].(float64)); got != 1 {
		t.Fatalf("condense_attempts=%v，期望 1", validation["condense_attempts"])
	}
	if validation["condensed_history_id"] == nil || validation["condensed_history_id"] == "" {
		t.Fatal("缺 condensed_history_id")
	}
	var condensedRows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE account_id='acc_trunc' AND source='condensed'`).Scan(&condensedRows); err != nil || condensedRows != 1 {
		t.Fatalf("condensed rows=%d err=%v，期望 1", condensedRows, err)
	}
	var masters int
	if err := db.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE account_id='acc_trunc' AND is_master=1`).Scan(&masters); err != nil || masters != 1 {
		t.Fatalf("masters=%d err=%v，期望 1", masters, err)
	}
}

// TestRunRewriteCondenseTwiceFailsOverLength 端到端兜底：两次压缩都被不变量拦截 →
// 按字号/行距下限交付原内容，validation 写 over_length=true + target/actual，不删内容。
func TestRunRewriteCondenseTwiceFailsOverLength(t *testing.T) {
	svc, db := newP2TruncationSvc(t)
	p1 := parseJSONForTest(t, r28RunP1)
	p1["structure_recommendations"] = map[string]any{"length_guidance": "one page"}
	if _, err := db.Exec(`UPDATE review_runs SET p1_output=? WHERE id='rv_trunc'`, jsonString(p1)); err != nil {
		t.Fatal(err)
	}
	bullet := "Built a payment service, cutting p99 latency by 40% while handling 50,000 orders per day at Northwind Commerce."
	many := make([]any, 0, 200)
	for i := 0; i < 200; i++ {
		many = append(many, map[string]any{"text": bullet})
	}
	p2 := map[string]any{
		"schema_version": "4.3", "status": "ok", "language": "en",
		"resume": map[string]any{
			"header": map[string]any{"name": "Alex Chen", "headline": map[string]any{"text": "Backend Engineer"}},
			"sections": []any{
				map[string]any{"id": "experience", "type": "experience", "title": "Experience", "entries": []any{map[string]any{
					"organization": "Northwind Commerce", "role": "Senior Backend Engineer", "bullets": many,
				}}},
			},
		},
		"applied_operations": []any{map[string]any{"revision_id": "E001", "outcome": "applied"}},
		"dropped_units":      []any{}, "warnings": []any{},
	}
	bad := map[string]any{"schema_version": "1.0", "resume": map[string]any{
		"header": map[string]any{"name": "Alex Chen", "headline": map[string]any{"text": "Backend Engineer"}},
		"sections": []any{map[string]any{"id": "experience", "type": "experience", "title": "Experience", "entries": []any{map[string]any{
			"organization": "Northwind Commerce", "role": "Senior Backend Engineer",
			"bullets": []any{map[string]any{"text": "Short bullet."}}, // 丢数字/关键词
		}}}},
	}}
	fake := &seqLLM{texts: []string{jsonString(p2), jsonString(bad), jsonString(bad)}}
	svc.LLM = fake

	svc.RunRewrite("rw_trunc")

	var status, validationJSON string
	if err := db.QueryRow(`SELECT status,validation_json FROM rewrite_runs WHERE id='rw_trunc'`).Scan(&status, &validationJSON); err != nil {
		t.Fatal(err)
	}
	if status != "done" {
		t.Fatalf("压缩失败不应丢掉原交付: status=%s", status)
	}
	var validation map[string]any
	if err := json.Unmarshal([]byte(validationJSON), &validation); err != nil {
		t.Fatal(err)
	}
	if validation["over_length"] != true {
		t.Fatalf("over_length=%v，期望 true", validation["over_length"])
	}
	if int(validation["actual_pages"].(float64)) <= 1 {
		t.Fatalf("actual_pages=%v，期望 >1（排版到下限仍超）", validation["actual_pages"])
	}
	if int(validation["condense_attempts"].(float64)) != 2 {
		t.Fatalf("condense_attempts=%v，期望 2", validation["condense_attempts"])
	}
	if _, ok := validation["condensed_history_id"]; ok {
		t.Fatalf("两次坏输出不应有 condensed_history_id: %v", validation["condensed_history_id"])
	}
	layout := strMap(validation["layout"])
	// r114：下限收紧（body ≥9.4、行高 ≥1.38、边距 ≥48），只断言"已到下限附近"，
	// 不再锁死旧版 9.5/0.9/24 的历史数值。
	if bs, ok := layout["body_size"].(float64); !ok || bs > 9.5 {
		t.Fatalf("应接近字号下限，实际 %v", layout)
	}
	if lh, ok := layout["line_height"].(float64); !ok || lh > 1.42 {
		t.Fatalf("应接近行距下限，实际 %v", layout)
	}
	if gf, ok := layout["gap_factor"].(float64); !ok || gf > 0.45 {
		t.Fatalf("应接近段距下限，实际 %v", layout)
	}
	var rows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM resume_history WHERE account_id='acc_trunc'`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("只应保留原版本 1 行，实际 %d err=%v", rows, err)
	}
}
