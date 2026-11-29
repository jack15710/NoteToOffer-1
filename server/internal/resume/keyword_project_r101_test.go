// keyword_project_r101_test.go — r101：无证据关键词的项目锚点建议。
package resume

import (
	"context"
	"strings"
	"testing"
)

func derivedWithSuggestion() map[string]any {
	return map[string]any{
		"no_evidence_terms": []string{"敏捷开发（简历未提供迭代证据）"},
		"keyword_suggestions": []any{map[string]any{
			"term":              "敏捷开发",
			"project_source_id": "R012",
			"project_title":     "华润 · 智能客服",
			"rationale":         "该项目涉及工单与多轮对话迭代",
			"draft_bullet":      "在智能客服项目中落地敏捷开发：双周迭代、每日站会，用 Jira 管理需求，交付准时率提升到 [建议: 92%]。",
		}},
	}
}

func TestKeywordPrepUsesProjectBulletByDefault(t *testing.T) {
	svc := &Service{}
	prep := svc.prepareNoEvidenceKeywords(context.Background(), "acc", derivedWithSuggestion(), "产品经理", "zh")
	if len(prep.Keywords) != 1 {
		t.Fatalf("keywords=%d", len(prep.Keywords))
	}
	k := prep.Keywords[0]
	if k.ProjectSourceID != "R012" || !strings.Contains(k.ProjectBullet, "智能客服") {
		t.Fatalf("应采用项目锚点: %+v", k)
	}
	if k.GenericOnly || k.GapStatement != "" {
		t.Fatalf("不应退化为通用句: %+v", k)
	}
	if b := prep.AllowedBullets[normalizeKeywordTerm("敏捷开发")]; b == "" {
		t.Fatalf("allowed bullets 未记录: %v", prep.AllowedBullets)
	}
}

func TestKeywordPrepDiscardedFallsBackToGeneric(t *testing.T) {
	d := derivedWithSuggestion()
	d["no_evidence_bullets"] = map[string]any{
		normalizeKeywordTerm("敏捷开发"): map[string]any{"term": "敏捷开发", "discarded": true, "text": ""},
	}
	svc := &Service{}
	prep := svc.prepareNoEvidenceKeywords(context.Background(), "acc", d, "产品经理", "zh")
	k := prep.Keywords[0]
	if !k.GenericOnly || k.GapStatement != "熟悉敏捷开发" {
		t.Fatalf("弃用后应退回「熟悉X」: %+v", k)
	}
	if k.ProjectBullet != "" {
		t.Fatalf("弃用后不得再带项目句: %+v", k)
	}
}

func TestKeywordPrepUserEditedBulletWins(t *testing.T) {
	d := derivedWithSuggestion()
	d["no_evidence_bullets"] = map[string]any{
		normalizeKeywordTerm("敏捷开发"): map[string]any{
			"term": "敏捷开发", "project_source_id": "R020", "discarded": false,
			"text": "在支付中台项目里用敏捷开发管理 6 个迭代。", "source": "user",
		},
	}
	svc := &Service{}
	prep := svc.prepareNoEvidenceKeywords(context.Background(), "acc", d, "产品经理", "zh")
	k := prep.Keywords[0]
	if k.ProjectSourceID != "R020" || !strings.Contains(k.ProjectBullet, "支付中台") {
		t.Fatalf("用户改过的应优先: %+v", k)
	}
}

func TestValidateP2AllowsConfirmedProjectBullet(t *testing.T) {
	bullet := "在智能客服项目中落地敏捷开发：双周迭代、每日站会，用 Jira 管理需求。"
	out := minimalP2(bullet)
	kp := map[string]any{"terms_not_to_claim_without_evidence": []any{"敏捷开发"}}
	allowed := map[string]string{normalizeKeywordTerm("敏捷开发"): bullet}
	if _, err := validateP2(out, nil, Profile{Name: "Alex Chen"}, nil, nil, nil, kp, allowed); err != nil {
		t.Fatalf("已确认的项目锚点应放行: %v", err)
	}
	// 没有确认时同样的句子仍应判违规（防止模型自己编项目）
	if _, err := validateP2(out, nil, Profile{Name: "Alex Chen"}, nil, nil, nil, kp, nil); err == nil {
		t.Fatal("未确认时不应放行")
	}
}

// r102：项目选择器候选——只保留 experience/projects，标签优先用父标题。
func TestAnchorUnitsForProjectPicker(t *testing.T) {
	units := []Unit{
		{ID: "R010", Section: "experience", Kind: "heading", Text: "华润万象生活 — AI 方向总监"},
		{ID: "R011", Section: "experience", Kind: "bullet", Text: "主导智能客服", ParentID: "R010"},
		{ID: "R012", Section: "skills", Kind: "skills", Text: "Go, Kubernetes"},
		{ID: "R020", Section: "projects", Kind: "heading", Text: "智能客服 Agent 平台"},
		{ID: "R021", Section: "projects", Kind: "bullet", Text: "从 0 到 1 搭建", ParentID: "R020"},
	}
	got := anchorUnits(units)
	if len(got) != 4 {
		t.Fatalf("应保留 4 个经历/项目单元，实际 %d: %v", len(got), got)
	}
	for _, x := range got {
		if x["id"] == "R012" {
			t.Fatal("skills 段不应进项目选择器")
		}
	}
	// R021 的标签应来自父标题 R020
	labels := map[string]string{}
	for _, x := range got {
		labels[str(x["id"])] = str(x["label"])
	}
	if !strings.Contains(labels["R021"], "智能客服 Agent") {
		t.Fatalf("子单元应继承父标题: %v", labels)
	}
}
