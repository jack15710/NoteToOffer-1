package resumeexport

import (
	"archive/zip"
	"bytes"
	"io"
	"reflect"
	"strings"
	"testing"
)

func docxXMLOf(t *testing.T, data []byte) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("zip: %v", err)
	}
	for _, f := range zr.File {
		if f.Name != "word/document.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		return string(b)
	}
	t.Fatal("word/document.xml not found")
	return ""
}

func TestMissingFieldsAndDocxPlaceholders(t *testing.T) {
	r := &Resume{Name: "Alex Chen", Sections: []Section{{ID: "summary", Title: "Summary", Type: "paragraphs", Items: []string{"Backend engineer."}}}}
	if got, want := r.MissingFields(), []string{"email", "phone", "linkedin"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("missing_fields=%v，期望 %v", got, want)
	}
	for _, tmpl := range TemplateIDs() {
		docx, err := RenderDOCX(r, tmpl)
		if err != nil {
			t.Fatalf("docx %s: %v", tmpl, err)
		}
		xml := docxXMLOf(t, docx)
		for _, want := range []string{"Email:__________", "Phone:__________", "LinkedIn:__________"} {
			if !strings.Contains(xml, want) {
				t.Fatalf("模板 %s 的 DOCX 缺少占位 %q", tmpl, want)
			}
		}
		// PDF 永不出现占位（r45b）。
		pdf := RenderPDF(r, tmpl)
		if bytes.Contains(pdf, []byte("__________")) {
			t.Fatalf("模板 %s 的 PDF 不应包含占位", tmpl)
		}
	}
}

func TestCompleteContactsHaveNoMissingFields(t *testing.T) {
	r := &Resume{
		Name:     "Alex Chen",
		Contacts: []string{"alex@example.com", "+1 415 555 0100"},
		Links:    []string{"linkedin.com/in/alexchen"},
	}
	if got := r.MissingFields(); len(got) != 0 {
		t.Fatalf("完整信息不应有缺失项: %v", got)
	}
	docx, _ := RenderDOCX(r, "ats_classic")
	xml := docxXMLOf(t, docx)
	if strings.Contains(xml, "__________") {
		t.Fatal("完整信息不应出现占位")
	}
}

func TestContactLineIncludesLocationAndWorkAuth(t *testing.T) {
	r := &Resume{
		Contacts:          []string{"alex@example.com"},
		Links:             []string{"linkedin.com/in/alexchen"},
		Location:          "San Francisco, CA",
		WorkAuthorization: "OPT",
	}
	line := r.ContactLine()
	for _, want := range []string{"alex@example.com", "San Francisco, CA", "linkedin.com/in/alexchen", "OPT"} {
		if !strings.Contains(line, want) {
			t.Fatalf("ContactLine 缺 %q: %q", want, line)
		}
	}
}

func TestParseHeaderLocationAndWorkAuth(t *testing.T) {
	raw := `{"resume":{"header":{"name":"Alex Chen","headline":{"text":"Backend Engineer"},
		"location":{"city":"San Francisco","state":"CA","country":"US"},
		"work_authorization":{"status":"OPT","requires_sponsorship":false},
		"contacts":[{"type":"email","value":"alex@example.com"}],"links":[]},"sections":[]}}`
	r, err := ParseJSON([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if r.Location != "San Francisco, CA, US" {
		t.Fatalf("location=%q", r.Location)
	}
	if r.WorkAuthorization != "OPT" {
		t.Fatalf("work_authorization=%q", r.WorkAuthorization)
	}
	if line := r.ContactLine(); !strings.Contains(line, "San Francisco") || !strings.Contains(line, "OPT") {
		t.Fatalf("ContactLine 未拼入 location/work auth: %q", line)
	}
	// 缺 phone/linkedin → 占位只缺这两项。
	if got, want := r.MissingFields(), []string{"phone", "linkedin"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("missing=%v，期望 %v", got, want)
	}
}

func TestParseHeaderLocationStringFallback(t *testing.T) {
	raw := `{"resume":{"header":{"name":"A","location":"Shanghai","work_authorization":"requires sponsorship"},"sections":[]}}`
	r, err := ParseJSON([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if r.Location != "Shanghai" || r.WorkAuthorization != "requires sponsorship" {
		t.Fatalf("字符串 header 解析失败: %+v", r)
	}
}
