package resume

import "testing"

func TestValidateDerive(t *testing.T) {
	units := []Unit{
		{ID: "R001", Seq: 1, Section: "summary", Kind: "paragraph", Text: "中级 Java 后端开发工程师"},
		{ID: "R002", Seq: 2, Section: "experience", Kind: "bullet", Text: "- 负责库存同步系统，日均 5 万条。"},
	}
	raw := map[string]any{
		"schema_version":        "4.3",
		"input_status":          map[string]any{"jd_source": "generated_generic"},
		"job_description_basis": map[string]any{}, "context": map[string]any{"target_seniority": "mid"},
		"panel":            []any{map[string]any{"expert_id": "AI_SCREENING_EXPERT"}, map[string]any{"expert_id": "HR_EXPERT"}, map[string]any{"expert_id": "INITIAL_INTERVIEWER"}, map[string]any{"expert_id": "HIRING_MANAGER"}, map[string]any{"expert_id": "COMPANY_EXECUTIVE"}},
		"job_requirements": []any{}, "requirement_alignment": []any{}, "limitations": []any{},
		"expert_assessments": []any{
			map[string]any{"expert_id": "AI_SCREENING_EXPERT", "criterion_scores": []any{3, 3, 3, 3, 3}, "observations": []any{"R002 缺量化"}},
			map[string]any{"expert_id": "HR_EXPERT", "criterion_scores": []any{3, 3, 3, 3, 3}},
			map[string]any{"expert_id": "INITIAL_INTERVIEWER", "criterion_scores": []any{3, 3, 3, 3, 3}},
			map[string]any{"expert_id": "HIRING_MANAGER", "criterion_scores": []any{3, 3, 3, 3, 3}},
			map[string]any{"expert_id": "COMPANY_EXECUTIVE", "criterion_scores": []any{3, 3, 3, 3, 3}},
		},
		"consolidated_findings": []any{
			map[string]any{"finding_id": "F001", "type": "evidence_gap", "priority": "P1", "expert_ids": []any{"AI_SCREENING_EXPERT"}, "jd_requirement_ids": []any{"J001"}},
		},
		"candidate_questions": []any{map[string]any{"question_id": "Q001", "related_finding_ids": []any{"F001"}}},
		"revision_operations": []any{
			map[string]any{"revision_id": "E001", "operation": "replace", "target_source_id": "R002", "target_text_head": "负责库存同步系统，日均 5 万条", "replacement_text": "负责库存同步系统，日均 5 万条，积压率下降 90%。", "finding_ids": []any{"F001"}, "placeholder_tokens": []any{}, "application_status": "ready_to_apply", "application_order": 1},
			map[string]any{"revision_id": "E002", "operation": "replace", "target_source_id": "R001", "target_text_head": "错误的开头", "replacement_text": "x", "finding_ids": []any{"F001"}, "application_status": "ready_to_apply", "application_order": 2},
		},
		"keyword_plan":              map[string]any{"terms_to_add_or_strengthen": []any{}, "terms_not_to_claim_without_evidence": []any{}},
		"structure_recommendations": map[string]any{}, "do_not_change": []any{},
		"scorecard": map[string]any{"primary_projection_revision_ids": []any{"E001", "E002"}, "dimensions": []any{
			map[string]any{"dimension_id": "JOB_ALIGNMENT", "original_score": 60.0, "projected_score": 70.0},
			map[string]any{"dimension_id": "EVIDENCE_AND_CREDIBILITY", "original_score": 60.0, "projected_score": 70.0},
			map[string]any{"dimension_id": "ACHIEVEMENT_AND_BUSINESS_IMPACT", "original_score": 60.0, "projected_score": 70.0},
			map[string]any{"dimension_id": "SCREENING_READINESS", "original_score": 60.0, "projected_score": 70.0},
			map[string]any{"dimension_id": "CLARITY_AND_POSITIONING", "original_score": 60.0, "projected_score": 70.0},
		}},
		"synthesis": map[string]any{},
	}
	derived, validation, score, err := validateAndDerive(raw, units)
	if err != nil {
		t.Fatalf("err=%v validation=%v", err, validation)
	}
	ops := derived["operations"].([]map[string]any)
	if len(ops) != 2 {
		t.Fatalf("ops=%d", len(ops))
	}
	if ops[0]["original_text"] != units[1].Text {
		t.Fatalf("original_text=%v", ops[0]["original_text"])
	}
	if ops[0]["expert_ids"].([]string)[0] != "AI_SCREENING_EXPERT" {
		t.Fatalf("expert_ids=%v", ops[0]["expert_ids"])
	}
	if ops[1]["hidden"] != true {
		t.Fatalf("target mismatch not hidden: %v", ops[1])
	}
	if score["original_overall"].(float64) != 60.0 || score["projected_overall"].(float64) != 70.0 {
		t.Fatalf("score=%v", score)
	}
}

// TestParseJSONObjectMergesSplitObjects r10：模型把 P1 输出拆成多个顶层对象时，
// 合并缺失的键（而不是只取第一个对象导致 synthesis/limitations 丢失）。
func TestParseJSONObjectMergesSplitObjects(t *testing.T) {
	// 1) 两个对象：第二个补齐 synthesis/limitations
	got, err := parseJSONObject(`{"schema_version":"4.3","panel":[1]}
{"scorecard":{"a":1},"synthesis":{"verdict":"ok"},"limitations":[{"note":"x"}]}`)
	if err != nil {
		t.Fatalf("合并失败: %v", err)
	}
	for _, k := range []string{"schema_version", "panel", "scorecard", "synthesis", "limitations"} {
		if _, ok := got[k]; !ok {
			t.Fatalf("合并后缺 key %s: %v", k, got)
		}
	}
	// 2) 第一个是坏片段（括号平衡但内容非法）→ 忽略，至少解析出第二个
	got, err = parseJSONObject(`{"broken": } 
{"synthesis":{"verdict":"ok"},"limitations":[]}`)
	if err != nil {
		t.Fatalf("坏片段后仍应解析成功: %v", err)
	}
	if _, ok := got["synthesis"]; !ok {
		t.Fatalf("第二个对象未被采用: %v", got)
	}
	// 3) r63c：根对象按「命中必需键数/体量」选（无 required 时体量大者优先），
	// 其它对象只补缺键；同分才保留先出现者。这里第二个对象 3 键 > 第一个 2 键 → 第二个为根。
	got, err = parseJSONObject(`{"a":{"x":1},"b":2}{"a":{"y":2},"b":9,"c":3}`)
	if err != nil {
		t.Fatal(err)
	}
	a := got["a"].(map[string]any)
	if a["x"].(float64) != 1 || a["y"].(float64) != 2 {
		t.Fatalf("嵌套补缺不对: %v", a)
	}
	if got["b"].(float64) != 9 || got["c"].(float64) != 3 {
		t.Fatalf("根对象选择不对（应取体量更大的第二个对象，其它对象补缺）: %v", got)
	}
	// 4) 字符串里的括号不干扰切分；代码围栏/散文被剥掉
	got, err = parseJSONObject("```json\n{\"a\":\"}{ not a brace\",\"b\":1}\n```\n解释文字")
	if err != nil || got["a"] != "}{ not a brace" {
		t.Fatalf("字符串括号处理不对: %v err=%v", got, err)
	}
	// 5) 单个对象行为不变
	got, err = parseJSONObject(`{"a":1}`)
	if err != nil || got["a"].(float64) != 1 {
		t.Fatalf("单对象解析变了: %v err=%v", got, err)
	}
}
