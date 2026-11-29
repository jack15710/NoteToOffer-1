package resumeexport

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strings"
	"testing"
)

const sampleP2 = `{
  "schema_version": "1.0",
  "status": "ok",
  "resume": {
    "header": {
      "name": "Alex Chen",
      "headline": {"text": "Backend Engineer | Shanghai, China"},
      "contacts": [{"type": "email", "value": "alex.chen@example.com"}, {"type": "phone", "value": "+86 138 0000 0000"}],
      "links": [{"label": "LinkedIn", "url": "linkedin.com/in/alexchen"}]
    },
    "sections": [
      {"id": "summary", "type": "paragraphs", "title": "Summary", "items": [{"text": "Backend engineer with 4 years of experience in reliability and performance."}]},
      {"id": "skills", "type": "skills", "title": "Skills", "groups": [{"label": null, "items": [{"text": "Java, Spring Boot, MySQL, Redis"}]}]},
      {"id": "experience", "type": "experience", "title": "Experience", "entries": [
        {"organization": "Beichen Supply Chain", "role": "Backend Engineer", "location": null, "period": "Sep 2023 – Present",
         "summary": [], "bullets": [{"text": "Own the inventory sync service processing 50,000 messages per day."}, {"text": "Cut P95 latency from 800ms to 300ms."}]}
      ]},
      {"id": "projects", "type": "bullets", "title": "Projects", "items": [{"text": "Inventory Sync System: built idempotent retries with an exception ledger."}]},
      {"id": "education", "type": "education", "title": "Education", "entries": [
        {"institution": "Hangzhou University", "credential": "B.Eng. in Computer Science", "period": "2015 - 2019", "details": []}
      ]}
    ]
  }
}`

func TestParseP2Resume(t *testing.T) {
	r, err := ParseJSON([]byte(sampleP2))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Name != "Alex Chen" {
		t.Fatalf("name = %q", r.Name)
	}
	if len(r.Contacts) != 2 || !strings.Contains(r.ContactLine(), "alex.chen@example.com") {
		t.Fatalf("contacts = %v", r.Contacts)
	}
	if !strings.Contains(r.ContactLine(), "linkedin.com/in/alexchen") {
		t.Fatalf("links missing: %q", r.ContactLine())
	}
	if len(r.Sections) != 5 {
		t.Fatalf("sections = %d", len(r.Sections))
	}
	if r.Sections[0].DisplayTitle() != "Summary" || r.Sections[4].DisplayTitle() != "Education" {
		t.Fatalf("titles = %q %q", r.Sections[0].DisplayTitle(), r.Sections[4].DisplayTitle())
	}
	if len(r.Sections[1].Groups) != 1 || r.Sections[1].Groups[0].Label != "" {
		t.Fatalf("skills groups = %+v", r.Sections[1].Groups)
	}
	if len(r.Sections[2].Entries) != 1 || r.Sections[2].Entries[0].Organization != "Beichen Supply Chain" {
		t.Fatalf("experience = %+v", r.Sections[2].Entries)
	}
}

func TestParseTolerant(t *testing.T) {
	r, err := ParseJSON([]byte(`{"resume":{"header":{},"sections":[null,{"id":"x"}]}}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if r.Name != "" || len(r.Sections) != 0 {
		t.Fatalf("empty resume should project to zero value: %+v", r)
	}
	r2 := Parse(nil)
	if r2 == nil {
		t.Fatal("Parse(nil) should return empty resume, not nil")
	}
}

func TestRenderPDFHasTextAndValidHeader(t *testing.T) {
	r, _ := ParseJSON([]byte(sampleP2))
	for _, id := range TemplateIDs() {
		b := RenderPDF(r, id)
		if !bytes.HasPrefix(b, []byte("%PDF-1.4")) {
			t.Fatalf("%s: missing PDF header", id)
		}
		if !bytes.Contains(b, []byte("%%EOF")) {
			t.Fatalf("%s: missing EOF", id)
		}
		for _, want := range []string{"Alex Chen", "alex.chen@example.com", "Beichen Supply Chain", "Java, Spring Boot"} {
			if !bytes.Contains(b, []byte(want)) {
				t.Fatalf("%s: PDF text layer missing %q", id, want)
			}
		}
		// r45d：20 套模板里 caps 模板会把节标题大写，两种形态都接受。
		for _, want := range []string{"Summary", "Skills", "Experience", "Projects", "Education"} {
			if !bytes.Contains(b, []byte(want)) && !bytes.Contains(b, []byte(strings.ToUpper(want))) {
				t.Fatalf("%s: PDF text layer missing section %q", id, want)
			}
		}
	}
}

func TestRenderPDFPaginates(t *testing.T) {
	r := &Resume{Name: "Alex Chen"}
	sec := Section{ID: "experience", Title: "Experience", Type: "experience"}
	for i := 0; i < 80; i++ {
		sec.Entries = append(sec.Entries, Entry{
			Organization: "Company Number " + strings.Repeat("X", i%5+1),
			Role:         "Engineer",
			Period:       "2020 - 2024",
			Bullets:      []string{strings.Repeat("Delivered a measurable improvement to a production system. ", 3)},
		})
	}
	r.Sections = []Section{sec}
	b := RenderPDF(r, "ats_classic")
	n := bytes.Count(b, []byte("/Type /Page /Parent"))
	if n < 2 {
		t.Fatalf("long resume should paginate, pages=%d", n)
	}
	if !bytes.Contains(b, []byte("Page 1 of ")) {
		t.Fatal("page footer missing")
	}
}

func TestTemplatesDifferInPDF(t *testing.T) {
	r, _ := ParseJSON([]byte(sampleP2))
	ats := RenderPDF(r, "ats_classic")
	modern := RenderPDF(r, "modern")
	exec := RenderPDF(r, "executive")
	if bytes.Equal(ats, modern) || bytes.Equal(modern, exec) || bytes.Equal(ats, exec) {
		t.Fatal("templates must produce different PDF bytes")
	}
	// r45d：断言使用模板元数据里的实际字号/边距/颜色，不再硬编码旧样式。
	for alias, pdf := range map[string][]byte{"ats_classic": ats, "modern": modern, "executive": exec} {
		tmpl := TemplateByID(alias)
		if !bytes.Contains(pdf, []byte(fmt.Sprintf("/F1 %.1f Tf", tmpl.PDF.BodySize))) {
			t.Fatalf("%s: body size %.1f missing", alias, tmpl.PDF.BodySize)
		}
		if !bytes.Contains(pdf, []byte(fmt.Sprintf(" %.1f ", tmpl.PDF.Margin))) {
			t.Fatalf("%s: margin %.1f missing", alias, tmpl.PDF.Margin)
		}
		if !bytes.Contains(pdf, []byte(fmt.Sprintf("%.3f %.3f %.3f rg", tmpl.PDF.SectionColor.R, tmpl.PDF.SectionColor.G, tmpl.PDF.SectionColor.B))) {
			t.Fatalf("%s: accent color missing", alias)
		}
		if tmpl.PDF.SectionRule && !bytes.Contains(pdf, []byte(fmt.Sprintf("%.2f w", tmpl.PDF.RuleWidth))) {
			t.Fatalf("%s: section rule width %.2f missing", alias, tmpl.PDF.RuleWidth)
		}
	}
	if !bytes.Contains(exec, []byte("EXPERIENCE")) {
		t.Fatal("executive alias should uppercase section titles")
	}
	// 未知模板回退 t01（旧 ats_classic），字节一致。
	if !bytes.Equal(RenderPDF(r, "not_a_template"), ats) {
		t.Fatal("unknown template must fall back to t01 (ats_classic) byte-for-byte")
	}
}

func TestRenderDOCXStructure(t *testing.T) {
	r, _ := ParseJSON([]byte(sampleP2))
	data, err := RenderDOCX(r, "modern")
	if err != nil {
		t.Fatalf("render docx: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("zip open: %v", err)
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		files[f.Name] = b
	}
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "word/document.xml", "word/_rels/document.xml.rels", "word/styles.xml"} {
		if len(files[name]) == 0 {
			t.Fatalf("docx missing %s", name)
		}
	}
	doc := string(files["word/document.xml"])
	for _, want := range []string{"Alex Chen", "Summary", "Experience", "Beichen Supply Chain", "w:pgMar", "B.Eng. in Computer Science"} {
		if !strings.Contains(doc, want) {
			t.Fatalf("document.xml missing %q", want)
		}
	}
	modernTmpl := TemplateByID("modern")
	if !strings.Contains(doc, fmt.Sprintf(`w:left="%d"`, modernTmpl.DOCX.MarginLeft)) {
		t.Fatalf("modern margin should be %d twips", modernTmpl.DOCX.MarginLeft)
	}
	if !strings.Contains(doc, fmt.Sprintf(`w:color w:val="%s"`, modernTmpl.DOCX.AccentHex)) {
		t.Fatal("modern accent color missing")
	}
	// XML 必须 well-formed（逐 token 解码，不允许错误）
	dec := xml.NewDecoder(strings.NewReader(doc))
	for {
		_, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("document.xml malformed: %v", err)
		}
	}
}

func TestDOCXTemplatesDiffer(t *testing.T) {
	r, _ := ParseJSON([]byte(sampleP2))
	ats, _ := RenderDOCX(r, "ats_classic")
	modern, _ := RenderDOCX(r, "modern")
	exec, _ := RenderDOCX(r, "executive")
	if bytes.Equal(ats, modern) || bytes.Equal(modern, exec) {
		t.Fatal("docx templates must differ")
	}
	docOf := func(data []byte) string {
		zr, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		for _, f := range zr.File {
			if f.Name == "word/document.xml" {
				rc, _ := f.Open()
				b, _ := io.ReadAll(rc)
				rc.Close()
				return string(b)
			}
		}
		return ""
	}
	execTmpl := TemplateByID("executive")
	if !strings.Contains(docOf(exec), fmt.Sprintf(`w:left="%d"`, execTmpl.DOCX.MarginLeft)) {
		t.Fatalf("executive margin %d missing", execTmpl.DOCX.MarginLeft)
	}
	if !strings.Contains(docOf(exec), "EXPERIENCE") {
		t.Fatal("executive should uppercase headings in docx")
	}
	if !strings.Contains(docOf(exec), "Georgia") {
		t.Fatal("executive font family missing")
	}
	unknown, _ := RenderDOCX(r, "bogus")
	if !bytes.Equal(unknown, ats) {
		t.Fatal("unknown docx template must fall back to ats_classic")
	}
}

func TestDOCXEscapesText(t *testing.T) {
	r := &Resume{Name: "A & B <C>", Contacts: []string{"a@example.com"}}
	r.Sections = []Section{{ID: "summary", Title: "Summary", Type: "paragraphs", Items: []string{`Quotes "x" & <tags> must be escaped.`}}}
	data, err := RenderDOCX(r, "ats_classic")
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	zr, _ := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	for _, f := range zr.File {
		if f.Name != "word/document.xml" {
			continue
		}
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		if bytes.Contains(b, []byte("<tags>")) {
			t.Fatal("raw <tags> must not appear in document.xml")
		}
		dec := xml.NewDecoder(bytes.NewReader(b))
		for {
			_, err := dec.Token()
			if err == io.EOF {
				return
			}
			if err != nil {
				t.Fatalf("malformed xml after escaping: %v", err)
			}
		}
	}
	t.Fatal("document.xml not found")
}

func TestRenderEmptyResume(t *testing.T) {
	pdfBytes := RenderPDF(&Resume{}, "ats_classic")
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-1.4")) || len(pdfBytes) < 500 {
		t.Fatalf("empty PDF invalid (%d bytes)", len(pdfBytes))
	}
	if !bytes.Contains(pdfBytes, []byte("no content yet")) {
		t.Fatal("empty PDF should explain no content")
	}
	docxBytes, err := RenderDOCX(&Resume{}, "executive")
	if err != nil || len(docxBytes) < 500 {
		t.Fatalf("empty DOCX invalid: %v (%d bytes)", err, len(docxBytes))
	}
}
