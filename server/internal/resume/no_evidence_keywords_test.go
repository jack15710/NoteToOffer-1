package resume

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// 关键词流程（唯一来源 terms_not_to_claim）行为测试：
//   - P1 完成 → GET review 原样下发 no_evidence_terms；
//   - PUT 只存材料（done 才可写）；
//   - P2 前：有材料不调模型、没材料只调一次 KEYWORD_FAMILIAR，失败降级不阻塞；
//   - 通用句必须是「熟悉/了解」口径且含 term。

const (
	rawK8s       = "Kubernetes — not evidenced anywhere in the resume."
	rawTerraform = "Terraform — no IaC evidence in any unit."
)

const familiarTerraformReply = `{"items":[{"term":"Terraform","statement":"Familiar with Terraform: providers, resources and the plan/apply workflow."}]}`

func setNoEvidenceDerived(t *testing.T, db *sql.DB, derived map[string]any) {
	t.Helper()
	if _, err := db.Exec(`UPDATE review_runs SET derived_json=? WHERE id='rv_trunc'`, marshal(derived)); err != nil {
		t.Fatal(err)
	}
}

func readRewriteValidation(t *testing.T, db *sql.DB) map[string]any {
	t.Helper()
	var raw string
	if err := db.QueryRow(`SELECT COALESCE(validation_json,'') FROM rewrite_runs WHERE id='rw_trunc'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	_ = json.Unmarshal([]byte(raw), &m)
	return m
}

func TestReviewStoresAndExposesNoEvidenceTerms(t *testing.T) {
	svc, _, _ := newNoEvidenceReviewSvc(t)
	out := runNoEvidenceReview(t, svc)

	terms := strListOf(out["no_evidence_terms"])
	if len(terms) != 2 || terms[0] != rawK8s || terms[1] != rawTerraform {
		t.Fatalf("no_evidence_terms 应原样下发 P1 字符串，实际 %v", out["no_evidence_terms"])
	}
	materials := strMap(out["no_evidence_materials"])
	if materials == nil || len(materials) != 0 {
		t.Fatalf("初始 no_evidence_materials 应为空 map，实际 %v", out["no_evidence_materials"])
	}
	// 旧的缺口/补句机制必须彻底消失。
	for _, gone := range []string{"keyword_gap", "keyword_gap_status", "keyword_coverage"} {
		if _, ok := out[gone]; ok {
			t.Fatalf("旧字段 %s 不应再下发", gone)
		}
	}
}

func TestSaveNoEvidenceMaterialsSemantics(t *testing.T) {
	svc, st, _ := newNoEvidenceReviewSvc(t)
	runNoEvidenceReview(t, svc)

	materials, updated, err := svc.SaveNoEvidenceMaterials("acc_ne", "rv_ne", []NoEvidenceMaterialEdit{
		{Term: rawK8s, UserMaterial: "  课程项目里用 minikube 跑过服务  "},
		{Term: "unknown — not in list", UserMaterial: "should be ignored"},
	})
	if err != nil {
		t.Fatalf("SaveNoEvidenceMaterials: %v", err)
	}
	if updated != 1 {
		t.Fatalf("只应更新已知的 1 条，updated=%d", updated)
	}
	if materials[rawK8s] != "课程项目里用 minikube 跑过服务" {
		t.Fatalf("材料未保存: %v", materials)
	}
	if _, ok := materials["unknown — not in list"]; ok {
		t.Fatal("未知 term 不应被保存")
	}
	out, err := svc.ReviewPublic("acc_ne", "rv_ne")
	if err != nil {
		t.Fatal(err)
	}
	if got := strMap(out["no_evidence_materials"])[rawK8s]; got != "课程项目里用 minikube 跑过服务" {
		t.Fatalf("GET review 应带回已保存材料，实际 %v", got)
	}

	// 空材料 = 删除该条。
	materials, updated, err = svc.SaveNoEvidenceMaterials("acc_ne", "rv_ne", []NoEvidenceMaterialEdit{{Term: rawK8s}})
	if err != nil || updated != 1 || len(materials) != 0 {
		t.Fatalf("空材料应删除条目：updated=%d materials=%v err=%v", updated, materials, err)
	}

	// 未 done 不可写。
	if _, err := st.DB.Exec(`UPDATE review_runs SET status='running' WHERE id='rv_ne'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.SaveNoEvidenceMaterials("acc_ne", "rv_ne", []NoEvidenceMaterialEdit{{Term: rawK8s, UserMaterial: "x"}}); err == nil {
		t.Fatal("评审未 done 时应拒绝写入")
	}
	// 他人评审不可写（owner 校验 → 记录不存在语义）。
	if _, _, err := svc.SaveNoEvidenceMaterials("acc_other", "rv_ne", []NoEvidenceMaterialEdit{{Term: rawK8s, UserMaterial: "x"}}); err == nil {
		t.Fatal("非 owner 应拒绝写入")
	}
}

// TestP2PrepNoFamiliarCallDeterministicGapStatement r98：P2 前不再单独调模型，
// 无材料词用确定性模板（Familiar with X）当 gap_statement，P2 只调一次。
func TestP2PrepNoFamiliarCallDeterministicGapStatement(t *testing.T) {
	svc, db := newNoEvidenceP2Svc(t)
	setNoEvidenceDerived(t, db, map[string]any{
		"no_evidence_terms":     []string{rawK8s, rawTerraform},
		"no_evidence_materials": map[string]string{rawK8s: "课程项目里用 minikube 跑过服务"},
	})
	stub := &captureLLM{texts: []string{p2CompleteForTruncation}}
	svc.LLM = stub
	svc.RunRewrite("rw_trunc")

	if stub.calls != 1 || stub.slots[0] != P2SlotForLanguage(LangEnglish) {
		t.Fatalf("r98 只应调 P2 一次（不再调 KEYWORD_FAMILIAR），实际 calls=%d slots=%v", stub.calls, stub.slots)
	}
	p2Prompt := stub.prompts[0]
	for _, want := range []string{
		`"term":"Kubernetes"`, `"user_material":"课程项目里用 minikube 跑过服务"`,
		`"term":"Terraform"`, `"gap_statement":"Familiar with Terraform"`,
	} {
		if !strings.Contains(p2Prompt, want) {
			t.Fatalf("P2 提示词缺 %s", want)
		}
	}
	var status string
	if err := db.QueryRow(`SELECT status FROM rewrite_runs WHERE id='rw_trunc'`).Scan(&status); err != nil || status != "done" {
		t.Fatalf("P2 应正常完成：status=%s err=%v", status, err)
	}
}

// TestP2PrepSkipsFamiliarCallWhenAllTermsHaveMaterial 所有 term 都有材料 → 不调通用句模型。
func TestP2PrepSkipsFamiliarCallWhenAllTermsHaveMaterial(t *testing.T) {
	svc, db := newNoEvidenceP2Svc(t)
	setNoEvidenceDerived(t, db, map[string]any{
		"no_evidence_terms": []string{rawK8s, rawTerraform},
		"no_evidence_materials": map[string]string{
			rawK8s: "课程项目里用 minikube 跑过服务", rawTerraform: "用 Terraform 管过测试环境",
		},
	})
	stub := &captureLLM{texts: []string{p2CompleteForTruncation}}
	svc.LLM = stub
	svc.RunRewrite("rw_trunc")

	if stub.calls != 1 || stub.slots[0] != P2SlotForLanguage(LangEnglish) {
		t.Fatalf("全部有材料时应只调 P2 一次，实际 calls=%d slots=%v", stub.calls, stub.slots)
	}
	for _, want := range []string{"课程项目里用 minikube 跑过服务", "用 Terraform 管过测试环境", `"term":"Terraform"`} {
		if !strings.Contains(stub.prompts[0], want) {
			t.Fatalf("P2 提示词缺材料 %q", want)
		}
	}
}

// TestP2PrepNoFamiliarSlotUsed r98：即使 KEYWORD_FAMILIAR 槽位报错，也不影响生成
//（因为根本不再调用它）；validation 里不应出现 no_evidence_familiar_* 降级 warning。
func TestP2PrepNoFamiliarSlotUsed(t *testing.T) {
	svc, db := newNoEvidenceP2Svc(t)
	setNoEvidenceDerived(t, db, map[string]any{
		"no_evidence_terms":     []string{rawK8s, rawTerraform},
		"no_evidence_materials": map[string]string{rawK8s: "课程项目里用 minikube 跑过服务"},
	})
	stub := &captureLLM{
		texts:     []string{p2CompleteForTruncation},
		failSlots: map[string]error{FamiliarSlotEN: errors.New("upstream 500")},
	}
	svc.LLM = stub
	svc.RunRewrite("rw_trunc")

	if stub.calls != 1 || stub.slots[0] != P2SlotForLanguage(LangEnglish) {
		t.Fatalf("不应调用通用句槽位，实际 calls=%d slots=%v", stub.calls, stub.slots)
	}
	var status, histID string
	if err := db.QueryRow(`SELECT status, COALESCE(new_history_id,'') FROM rewrite_runs WHERE id='rw_trunc'`).
		Scan(&status, &histID); err != nil {
		t.Fatal(err)
	}
	if status != "done" || histID == "" {
		t.Fatalf("应正常完成：status=%s hist=%s", status, histID)
	}
	val := readRewriteValidation(t, db)
	warns := strings.Join(strListOf(val["warnings"]), " | ")
	if strings.Contains(warns, "no_evidence_familiar_failed") {
		t.Fatalf("r98 不应再出现通用句降级 warning: %v", warns)
	}
}

// TestFamiliarStatementToneAndTermGate r98：generateFamiliarStatements 作为「可选路径」保留，
// 仍要做「必须含 term / 熟悉了解口径」的过滤（默认流程不再调用它）。
func TestFamiliarStatementToneAndTermGate(t *testing.T) {
	svc, _ := newNoEvidenceP2Svc(t)
	reply := `{"items":[
	 {"term":"Kubernetes","statement":"Familiar with Kubernetes: pods, deployments and services."},
	 {"term":"Terraform","statement":"Familiar with infrastructure as code practices."}]}`
	svc.LLM = &captureLLM{texts: []string{reply}}
	got, warns, _ := svc.generateFamiliarStatements(context.Background(), "acc", "Backend Engineer", "en",
		[]string{"Kubernetes", "Terraform"})

	if !strings.HasPrefix(got["Kubernetes"], "Familiar with Kubernetes") {
		t.Fatalf("含 term 的句子应保留: %q", got["Kubernetes"])
	}
	if _, ok := got["Terraform"]; ok {
		t.Fatalf("不含 term 的句子不应采用: %q", got["Terraform"])
	}
	joined := strings.Join(warns, " | ")
	if !strings.Contains(joined, "no_evidence_statement_missing_term: Terraform") {
		t.Fatalf("缺 term 硬闸应记 warning: %v", warns)
	}
}

func strListOf(v any) []string {
	out := []string{}
	for _, x := range arr(v) {
		if s := str(x); s != "" {
			out = append(out, s)
		}
	}
	return out
}
