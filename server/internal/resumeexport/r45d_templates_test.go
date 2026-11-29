package resumeexport

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
)

func sampleTemplateResume() *Resume {
	return &Resume{
		Name:     "Alex Chen",
		Headline: "Backend Engineer",
		Contacts: []string{"alex@example.com", "+1 415 555 0100"},
		Links:    []string{"linkedin.com/in/alexchen"},
		Location: "San Francisco, CA",
		Sections: []Section{
			{ID: "summary", Title: "Summary", Type: "paragraphs", Items: []string{"Backend engineer with six years of experience."}},
			{ID: "experience", Title: "Experience", Type: "experience", Entries: []Entry{
				{Organization: "Northwind", Role: "Senior Backend Engineer", Period: "2021 - Present",
					Bullets: []string{"Rebuilt checkout, cutting p99 latency by 40 percent."}},
			}},
			{ID: "skills", Title: "Skills", Type: "skills", Groups: []SkillGroup{{Items: []string{"Go, Python, PostgreSQL"}}}},
		},
	}
}

func sha(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func styleFingerprint(t Template) string {
	return fmt.Sprintf("pdf=%v|docx=%s/%d/%d/%d/%d/%d/%s/%d/%v/%d/%d", t.PDF, t.DOCX.Font,
		t.DOCX.BodyHalf, t.DOCX.NameHalf, t.DOCX.SectionHalf, t.DOCX.MetaHalf, t.DOCX.MarginTop,
		t.DOCX.AccentHex, t.DOCX.RuleSize, t.DOCX.CapsSections, t.DOCX.ParagraphAfter, t.DOCX.BodyLineSpacing)
}

func TestTwentyTemplatesRenderAndDiffer(t *testing.T) {
	ids := TemplateIDs()
	if len(ids) != 20 {
		t.Fatalf("templates=%d，期望 20", len(ids))
	}
	r := sampleTemplateResume()
	pdfSeen := map[string]string{}
	docxSeen := map[string]string{}
	var t01PDF, t01DOCX string
	for i, id := range ids {
		if NormalizeTemplateID(id) != id {
			t.Fatalf("有效 id %s 被归一化成 %s（静默回退）", id, NormalizeTemplateID(id))
		}
		if TemplateByID(id).ID != id {
			t.Fatalf("TemplateByID(%s).ID=%s", id, TemplateByID(id).ID)
		}
		pdf := RenderPDF(r, id)
		docx, err := RenderDOCX(r, id)
		if err != nil {
			t.Fatalf("%s DOCX: %v", id, err)
		}
		if len(pdf) == 0 || len(docx) == 0 {
			t.Fatalf("%s 渲染为空", id)
		}
		ph, dh := sha(pdf), sha(docx)
		if prev, dup := pdfSeen[ph]; dup {
			t.Fatalf("PDF 重复：%s 与 %s", prev, id)
		}
		pdfSeen[ph] = id
		if prev, dup := docxSeen[dh]; dup {
			t.Fatalf("DOCX 重复：%s 与 %s", prev, id)
		}
		docxSeen[dh] = id
		if i == 0 {
			t01PDF, t01DOCX = ph, dh
			continue
		}
		// 每个 id 都不能落到 t01（旧 ats_classic）样式/字节。
		if ph == t01PDF || bytes.Equal(pdf, RenderPDF(r, "t01")) {
			t.Fatalf("%s 渲染结果与 t01 相同（回退到 ats_classic）", id)
		}
		if dh == t01DOCX {
			t.Fatalf("%s DOCX 与 t01 相同（回退到 ats_classic）", id)
		}
	}
}

func TestTemplateStyleFingerprintsUnique(t *testing.T) {
	seen := map[string]string{}
	for _, tmpl := range Templates() {
		fp := styleFingerprint(tmpl)
		if prev, dup := seen[fp]; dup {
			t.Fatalf("样式重复：%s 与 %s", prev, tmpl.ID)
		}
		seen[fp] = tmpl.ID
	}
}

func TestTemplateAliasesAndMetadata(t *testing.T) {
	// 旧 id 原样保留（旧样式/旧文件名契约），不再重映射到 t01/t05/t09。
	aliases := []string{"ats_classic", "modern", "executive"}
	for _, alias := range aliases {
		if got := NormalizeTemplateID(alias); got != alias {
			t.Fatalf("Normalize(%s)=%s，期望原样保留", alias, got)
		}
		if TemplateByID(alias).ID != alias {
			t.Fatalf("TemplateByID(%s).ID=%s，期望 %s", alias, TemplateByID(alias).ID, alias)
		}
		if !IsAliasID(alias) || !IsKnownTemplateID(alias) {
			t.Fatalf("别名 %s 未识别", alias)
		}
	}
	// 未知 id：按旧行为回退 ats_classic，但可被识别（调用方回显实际 id）。
	if got := NormalizeTemplateID("does_not_exist"); got != "ats_classic" {
		t.Fatalf("未知 id 回退=%s，期望 ats_classic", got)
	}
	if IsKnownTemplateID("does_not_exist") {
		t.Fatal("未知 id 不应被视为有效")
	}
	if !IsKnownTemplateID("T20") {
		t.Fatal("IsKnownTemplateID 应大小写不敏感")
	}

	wantNames := map[string]string{
		"t01": "哈佛经典", "t02": "沃顿简洁", "t03": "耶鲁学术", "t04": "华尔街一页",
		"t05": "现代留白", "t06": "瑞士网格", "t07": "编辑杂志", "t08": "轻奢衬线",
		"t09": "高管摘要", "t10": "董事会", "t11": "P&L 负责人", "t12": "转型领袖",
		"t13": "工程栈", "t14": "数据科学", "t15": "AI 产品", "t16": "云与安全",
		"t17": "应届一页", "t18": "实习直通", "t19": "转行叙事", "t20": "校园领导",
	}
	validCat := map[string]bool{"ATS": true, "Modern": true, "Executive": true, "Technical": true, "Early": true}
	for _, tmpl := range Templates() {
		if wantNames[tmpl.ID] != tmpl.Name {
			t.Fatalf("%s name=%q，期望 %q", tmpl.ID, tmpl.Name, wantNames[tmpl.ID])
		}
		if tmpl.NameEN == "" {
			t.Fatalf("%s 缺 name_en", tmpl.ID)
		}
		if !tmpl.ATSSafe {
			t.Fatalf("%s 应标记 ATS-safe", tmpl.ID)
		}
		if !validCat[tmpl.Category] {
			t.Fatalf("%s category=%q 非法", tmpl.ID, tmpl.Category)
		}
	}
}
