package resume

import (
	"strings"
	"testing"
)

func TestIsAnonymizedText(t *testing.T) {
	yes := []string{
		"2015.09-2019.06杭州某高校计算机科学与技术本科",
		"北京某大学 信息管理",
		"上海某公司 后端开发",
		"某集团财务共享中心",
		"上海北辰供应链科技有限公司（虚构）中级Java开发工程师",
		"北京远岚咨询有限公司(虚构)行政主管",
		"某银行数据中心",
	}
	for _, s := range yes {
		if !IsAnonymizedText(s) {
			t.Fatalf("应识别为匿名机构: %q", s)
		}
	}
	no := []string{
		"上海北辰供应链科技有限公司 中级Java开发工程师",
		"杭州云禾软件有限公司 Java开发工程师",
		"浙江大学 计算机科学与技术",
		"负责库存同步系统开发",
	}
	for _, s := range no {
		if IsAnonymizedText(s) {
			t.Fatalf("不应识别为匿名机构: %q", s)
		}
	}
}

func TestIsGenericEntityName(t *testing.T) {
	generic := []string{
		"", "a university in Hangzhou", "A university in Hangzhou", "an e-commerce company in Shanghai",
		"the company", "a software company in Shanghai", "university in Hangzhou", "company in Shanghai",
		"University in Hangzhou", "Company at Shanghai",
	}
	for _, s := range generic {
		if !IsGenericEntityName(s) {
			t.Fatalf("应视为泛化: %q", s)
		}
	}
	specific := []string{
		"Hangzhou University", "Shanghai Beichen Supply Chain Technology Co., Ltd.",
		"Zhejiang University", "Beichen Technology Company", "University of Hangzhou",
		"Shanghai Haiyue E-commerce SaaS Co., Ltd.",
	}
	for _, s := range specific {
		if IsGenericEntityName(s) {
			t.Fatalf("不应视为泛化: %q", s)
		}
	}
}

func anonUnits() []Unit {
	return []Unit{
		{ID: "R003", Seq: 3, Section: "education", Kind: "paragraph", Text: "2015.09-2019.06杭州某高校计算机科学与技术本科"},
		{ID: "R005", Seq: 5, Section: "experience", Kind: "paragraph", Text: "2023.09-至今上海北辰供应链科技有限公司（虚构）中级Java开发工程师"},
		{ID: "R007", Seq: 7, Section: "projects", Kind: "paragraph", Text: "库存同步与异常补偿系统"},
	}
}

func TestValidateAnonymizedOperations(t *testing.T) {
	raw := map[string]any{"revision_operations": []any{
		map[string]any{"revision_id": "E001", "target_source_id": "R003", "replacement_text": "Sep 2015 - Jun 2019 Hangzhou University B.Eng. in Computer Science"},
		map[string]any{"revision_id": "E002", "target_source_id": "R005", "replacement_text": "Sep 2023 - Present Shanghai Beichen Supply Chain Technology Co., Ltd. Mid-level Java Developer"},
		map[string]any{"revision_id": "E003", "target_source_id": "R003", "replacement_text": "Sep 2015 - Jun 2019 a university in Hangzhou B.Eng. in Computer Science"},
		map[string]any{"revision_id": "E004", "target_source_id": "R007", "replacement_text": "Inventory Synchronization and Exception Compensation System"},
	}}
	got := ValidateAnonymizedOperations(raw, anonUnits())
	if len(got) != 2 {
		t.Fatalf("want 2 issues, got %v", got)
	}
	joined := strings.Join(got, " | ")
	if !strings.Contains(joined, "E001") || !strings.Contains(joined, "Hangzhou University") {
		t.Fatalf("E001 specific school not flagged: %v", got)
	}
	if !strings.Contains(joined, "E002") || !strings.Contains(joined, "Shanghai Beichen") {
		t.Fatalf("E002 specific company not flagged: %v", got)
	}
	if strings.Contains(joined, "E003") || strings.Contains(joined, "E004") {
		t.Fatalf("generic/non-anonymized op wrongly flagged: %v", got)
	}
}

func TestValidateAnonymizedEntities(t *testing.T) {
	resume := map[string]any{
		"header": map[string]any{"name": "Yu Chen"},
		"sections": []any{
			map[string]any{"id": "experience", "type": "experience", "title": "Work Experience", "entries": []any{
				map[string]any{"organization": "Shanghai Beichen Supply Chain Technology Co., Ltd.", "src": []any{"R005"},
					"bullets": []any{map[string]any{"text": "Built APIs at Shanghai Beichen Supply Chain Technology Co., Ltd."}}},
				map[string]any{"organization": "a supply chain technology company in Shanghai", "src": []any{"R005"},
					"bullets": []any{map[string]any{"text": "Built inventory sync APIs handling 50,000 messages per day."}}},
			}},
			map[string]any{"id": "education", "type": "education", "title": "Education", "entries": []any{
				map[string]any{"institution": "Hangzhou University", "src": []any{"R003"}},
				map[string]any{"institution": "a university in Hangzhou", "src": []any{"R003"}},
			}},
			map[string]any{"id": "projects", "type": "projects", "title": "Projects", "entries": []any{
				map[string]any{"organization": "Inventory Synchronization System", "src": []any{"R007"},
					"bullets": []any{map[string]any{"text": "Designed idempotency checks."}}},
			}},
		},
	}
	issues := ValidateAnonymizedEntities(resume, anonUnits())
	// 具体公司（org + bullet 各一次）+ 具体学校 = 3 条；泛化/非匿名不报。
	if len(issues) != 3 {
		t.Fatalf("want 3 issues, got %+v", issues)
	}
	values := []string{}
	for _, it := range issues {
		values = append(values, it.Value)
	}
	joined := strings.Join(values, " | ")
	if !strings.Contains(joined, "Shanghai Beichen") || !strings.Contains(joined, "Hangzhou University") {
		t.Fatalf("specific names not flagged: %+v", issues)
	}
	if strings.Contains(joined, "Inventory Synchronization System") {
		t.Fatalf("non-anonymized project wrongly flagged: %+v", issues)
	}
	if ws := AnonymizedEntityWarnings(issues); len(ws) != 1 || !strings.Contains(ws[0], "匿名机构") {
		t.Fatalf("warning text wrong: %v", ws)
	}
}

func TestValidateAnonymizedEntitiesNoUnits(t *testing.T) {
	if got := ValidateAnonymizedEntities(map[string]any{"sections": []any{}}, nil); len(got) != 0 {
		t.Fatalf("no anonymized units should produce no issues: %+v", got)
	}
}

func TestGenericizeAnonymizedEntities(t *testing.T) {
	resume := map[string]any{
		"sections": []any{
			map[string]any{"id": "experience", "type": "experience", "entries": []any{
				map[string]any{"organization": "Shanghai Beichen Supply Chain Technology Co., Ltd.", "src": []any{"R005"},
					"bullets": []any{map[string]any{"text": "Built APIs for Shanghai Beichen Supply Chain Technology Co., Ltd. handling 50,000 messages."}}},
				map[string]any{"organization": "Shanghai Haiyue E-commerce SaaS Co., Ltd.", "src": []any{"R005"}},
				map[string]any{"organization": "Hangzhou Yunhe Software Co., Ltd.", "src": []any{"R005"}},
			}},
			map[string]any{"id": "education", "type": "education", "entries": []any{
				map[string]any{"institution": "Hangzhou University", "src": []any{"R003"}},
			}},
			map[string]any{"id": "projects", "type": "projects", "entries": []any{
				map[string]any{"organization": "Inventory Synchronization System", "src": []any{"R007"}},
			}},
		},
	}
	changes := GenericizeAnonymizedEntities(resume, anonUnits())
	if len(changes) != 5 { // 3 companies + 1 bullet + 1 university
		t.Fatalf("want 5 changes, got %d: %v", len(changes), changes)
	}
	secs := resume["sections"].([]any)
	exp := secs[0].(map[string]any)["entries"].([]any)
	gotOrgs := []string{}
	for _, e := range exp {
		gotOrgs = append(gotOrgs, e.(map[string]any)["organization"].(string))
	}
	wantOrgs := []string{"a company in Shanghai", "a company in Shanghai", "a company in Hangzhou"}
	for i := range wantOrgs {
		if gotOrgs[i] != wantOrgs[i] {
			t.Fatalf("org[%d]=%q want %q", i, gotOrgs[i], wantOrgs[i])
		}
	}
	edu := secs[1].(map[string]any)["entries"].([]any)[0].(map[string]any)["institution"]
	if edu != "a university in Hangzhou" {
		t.Fatalf("education=%q", edu)
	}
	// 项目（非匿名）不动。
	proj := secs[2].(map[string]any)["entries"].([]any)[0].(map[string]any)["organization"]
	if proj != "Inventory Synchronization System" {
		t.Fatalf("non-anonymized project changed: %q", proj)
	}
	bullet := exp[0].(map[string]any)["bullets"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Contains(bullet, "Beichen") || !strings.Contains(bullet, "a company in Shanghai") {
		t.Fatalf("bullet not genericized: %q", bullet)
	}
	if !strings.Contains(bullet, "50,000") {
		t.Fatalf("bullet lost number: %q", bullet)
	}
	// 泛化后校验应 0 问题。
	if issues := ValidateAnonymizedEntities(resume, anonUnits()); len(issues) != 0 {
		t.Fatalf("genericized resume still flagged: %+v", issues)
	}
	if w := AnonymizedGenericizedWarning(changes); !strings.Contains(w, "匿名机构已按泛化名称输出 5 处") || strings.Contains(w, "Beichen") {
		t.Fatalf("warning text wrong（不得回显具体公司名）: %q", w)
	}
}
