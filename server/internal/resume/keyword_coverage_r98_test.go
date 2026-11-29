// keyword_coverage_r98_test.go — r98：无证据关键词的「必须落入 + 只允许通用能力句」新语义。
//
// 背景（真实事故）：P1 的禁用词原始串带内部注解（例：产品路线图（简历未提供…证据）），
// 旧实现把整串发给 P2，模型把注解一起抄进技能区；校验器又按整串匹配 → 两次重试全挂，
// 用户拿不到任何版本。新语义：
//   ① 下发/校验一律用裸词；
//   ② 无证据词允许且必须出现在「熟悉/了解/掌握 + 词」的通用能力句里；
//   ③ 出现在经历/成果句里才算违规；
//   ④ 模型漏词 → 服务端补模板句（100% 覆盖）。
package resume

import (
	"strings"
	"testing"
)

const annotatedTermZH = "产品路线图（简历未提供具体路线图制定方法证据）"

func bareKP() map[string]any {
	return map[string]any{
		"terms_not_to_claim_without_evidence": []any{annotatedTermZH, "团队管理规模（未量化，需候选人确认）"},
	}
}

// minimalP2 构造一个只含技能区的极小 resume（validateP2 的其余条件都满足）。
func minimalP2(skills ...string) map[string]any {
	items := []any{}
	for _, s := range skills {
		items = append(items, map[string]any{"text": s, "src": []any{}, "ops": []any{}})
	}
	return map[string]any{
		"schema_version": "v1",
		"resume": map[string]any{
			"header": map[string]any{"name": "Alex Chen"},
			"sections": []any{
				map[string]any{
					"id": "skills", "type": "skills", "title": "技能", "src": []any{},
					"groups": []any{map[string]any{
						"label": nil,
						"items": items,
					}},
				},
			},
		},
		"applied_operations": []any{},
	}
}

func TestNoEvidenceShortTermStripsAnnotation(t *testing.T) {
	cases := map[string]string{
		annotatedTermZH:              "产品路线图",
		"团队管理规模（未量化，需候选人确认）":        "团队管理规模",
		"Kubernetes (no evidence yet)": "Kubernetes",
		"Figma - 未量化":                 "Figma",
		"产品路线图：简历未明确呈现路线图制定方法": "产品路线图",
		"团队规模: 未量化直接下属人数":          "团队规模",
	}
	for in, want := range cases {
		if got := noEvidenceShortTerm(in); got != want {
			t.Fatalf("noEvidenceShortTerm(%q)=%q，期望 %q", in, got, want)
		}
	}
}

func TestBareNoEvidenceTerms(t *testing.T) {
	got := bareNoEvidenceTerms(bareKP())
	if len(got) != 2 {
		t.Fatalf("裸词数量=%d %v", len(got), got)
	}
	for _, g := range got {
		if strings.ContainsAny(g, "（）()") {
			t.Fatalf("裸词仍带注解: %q", g)
		}
	}
	if got[0] != "产品路线图" || got[1] != "团队管理规模" {
		t.Fatalf("裸词=%v", got)
	}
}

func TestFamiliarStatementDeterministic(t *testing.T) {
	if got := familiarStatement("产品路线图", LangChinese); got != "熟悉产品路线图" {
		t.Fatalf("中文模板=%q", got)
	}
	if got := familiarStatement("Kubernetes", LangEnglish); got != "Familiar with Kubernetes" {
		t.Fatalf("英文模板=%q", got)
	}
}

func TestValidateP2AllowsGenericCapabilityLine(t *testing.T) {
	out := minimalP2("熟悉产品路线图", "了解团队管理规模")
	if _, err := validateP2(out, nil, Profile{Name: "Alex Chen"}, nil, nil, nil, bareKP(), nil); err != nil {
		t.Fatalf("通用能力句应放行，实际失败: %v", err)
	}
}

func TestValidateP2AllowsEnglishGenericLine(t *testing.T) {
	out := minimalP2("Familiar with Kubernetes", "Knowledge of Terraform")
	kp := map[string]any{"terms_not_to_claim_without_evidence": []any{"Kubernetes", "Terraform"}}
	if _, err := validateP2(out, nil, Profile{Name: "Alex Chen"}, nil, nil, nil, kp, nil); err != nil {
		t.Fatalf("英文通用句应放行，实际失败: %v", err)
	}
}

func TestValidateP2RejectsExperienceClaim(t *testing.T) {
	out := minimalP2("负责产品路线图的制定与落地，覆盖 3 条产品线")
	_, err := validateP2(out, nil, Profile{Name: "Alex Chen"}, nil, nil, nil, bareKP(), nil)
	if err == nil || !strings.Contains(err.Error(), "keyword_overclaim") {
		t.Fatalf("经历式声称应判违规，实际 err=%v", err)
	}
}

func TestValidateP2RejectsAnnotationLeak(t *testing.T) {
	out := minimalP2("熟悉" + annotatedTermZH)
	_, err := validateP2(out, nil, Profile{Name: "Alex Chen"}, nil, nil, nil, bareKP(), nil)
	if err == nil || !strings.Contains(err.Error(), "internal_annotation_leak") {
		t.Fatalf("内部注解泄漏应判违规，实际 err=%v", err)
	}
}

func TestValidateP2AllowsClaimWhenUserHasMaterial(t *testing.T) {
	out := minimalP2("负责产品路线图的制定与落地，覆盖 3 条产品线")
	answers := []map[string]any{{"answer": "我负责产品路线图，带着 3 个产品线做了 12 个月的规划"}}
	if _, err := validateP2(out, nil, Profile{Name: "Alex Chen"}, nil, answers, nil, bareKP(), nil); err != nil {
		t.Fatalf("用户补过素材后应允许当经历写，实际失败: %v", err)
	}
}

func TestApplyKeywordBackfillAddsMissing(t *testing.T) {
	out := minimalP2("Go", "Kubernetes")
	added := applyKeywordBackfill(out, []RequiredKeyword{
		{Term: "产品路线图", GapStatement: "熟悉产品路线图", GenericOnly: true},
		{Term: "团队管理规模", GapStatement: "熟悉团队管理规模", GenericOnly: true},
		{Term: "有素材的词", UserMaterial: "真实素材"}, // 有材料不补
	}, LangChinese)
	if len(added) != 2 {
		t.Fatalf("应补 2 个词，实际 %d: %v", len(added), added)
	}
	text := renderResumeText(out["resume"])
	if !strings.Contains(text, "熟悉产品路线图") || !strings.Contains(text, "熟悉团队管理规模") {
		t.Fatalf("补词后正文缺词:\n%s", text)
	}
	// 幂等：再跑一次不应重复补
	if again := applyKeywordBackfill(out, []RequiredKeyword{
		{Term: "产品路线图", GenericOnly: true},
		{Term: "团队管理规模", GenericOnly: true},
	}, LangChinese); len(again) != 0 {
		t.Fatalf("重复补词: %v", again)
	}
	// 补完之后校验应直接通过
	if _, err := validateP2(out, nil, Profile{Name: "Alex Chen"}, nil, nil, nil, bareKP(), nil); err != nil {
		t.Fatalf("补词后校验应通过，实际: %v", err)
	}
}

func TestApplyKeywordBackfillCreatesSkillsSection(t *testing.T) {
	out := map[string]any{
		"schema_version": "v1",
		"resume": map[string]any{
			"header": map[string]any{"name": "Alex Chen"},
			"sections": []any{
				map[string]any{"id": "summary", "type": "paragraphs", "title": "概述",
					"items": []any{map[string]any{"text": "工程师", "src": []any{}}}},
			},
		},
	}
	added := applyKeywordBackfill(out, []RequiredKeyword{{Term: "Kubernetes", GenericOnly: true}}, LangEnglish)
	if len(added) != 1 {
		t.Fatalf("应补 1 个词，实际 %v", added)
	}
	if text := renderResumeText(out["resume"]); !strings.Contains(text, "Familiar with Kubernetes") {
		t.Fatalf("缺 skills 章节时未自动创建/补词:\n%s", text)
	}
}

// TestRunRewriteGuaranteesKeywordCoverage r98 端到端：真实 RunRewrite 路径下
// ① P2 prompt 收到的是裸词（不含 P1 内部注解）；
// ② 模型只写了一个词 → 服务端自动补另一个；
// ③ 版本照样落库（不会因为缺词判失败）。
func TestRunRewriteGuaranteesKeywordCoverage(t *testing.T) {
	svc, db := newNoEvidenceP2Svc(t)
	setNoEvidenceDerived(t, db, map[string]any{
		"no_evidence_terms": []string{rawK8s, rawTerraform},
	})
	// 模型输出只带了 Kubernetes 的通用能力句，Terraform 漏了。
	p2 := `{"schema_version":"4.3","status":"ok","language":"en","resume":{"header":{"name":"Alex Chen","headline":{"text":"Backend Engineer"},"contacts":[],"links":[]},"sections":[
		{"id":"summary","type":"paragraphs","title":"Summary","items":[{"text":"Backend engineer focused on payments reliability."}]},
		{"id":"skills","type":"skills","title":"Skills","groups":[{"label":null,"items":[{"text":"Familiar with Kubernetes"}]}]}
	]},"applied_operations":[{"revision_id":"E001","outcome":"applied"}],"dropped_units":[],"warnings":[]}`
	stub := &captureLLM{texts: []string{p2}}
	svc.LLM = stub
	svc.RunRewrite("rw_trunc")

	if stub.calls != 1 {
		t.Fatalf("只应调 P2 一次，实际 %d（slots=%v）", stub.calls, stub.slots)
	}
	// ① prompt 不得带 P1 的内部注解
	if strings.Contains(stub.prompts[0], "not evidenced anywhere") ||
		strings.Contains(stub.prompts[0], "no IaC evidence") {
		t.Fatalf("P2 prompt 泄漏了 P1 内部注解:\n%s", stub.prompts[0])
	}
	// ② 服务端补了漏掉的 Terraform
	val := readRewriteValidation(t, db)
	backfill, _ := val["keyword_backfill"].([]any)
	found := false
	for _, b := range backfill {
		if strings.Contains(marshal(b), "Terraform") {
			found = true
		}
	}
	if !found {
		t.Fatalf("应服务端补词 Terraform，validation=%v", val["keyword_backfill"])
	}
	// ③ 版本落库
	var status, hist string
	if err := db.QueryRow(`SELECT status, COALESCE(new_history_id,'') FROM rewrite_runs WHERE id='rw_trunc'`).
		Scan(&status, &hist); err != nil {
		t.Fatal(err)
	}
	if status != "done" || hist == "" {
		t.Fatalf("应正常完成并落版本：status=%s hist=%s", status, hist)
	}
}
