package httpapi

import (
	"fmt"
	"strings"
	"testing"
)

func TestExportFilename(t *testing.T) {
	cases := []struct {
		name, template, format, want string
	}{
		{"Alex Chen", "ats_classic", "pdf", "Alex-Chen-ats_classic.pdf"},
		{"Alex  Chen", "modern", "docx", "Alex-Chen-modern.docx"},
		{"", "executive", "pdf", "resume-executive.pdf"},
		{"张三", "modern", "pdf", "resume-modern.pdf"},
		{"O'Neil / Smith", "ats_classic", "docx", "O-Neil-Smith-ats_classic.docx"},
	}
	for _, c := range cases {
		if got := exportFilename(c.name, c.template, c.format); got != c.want {
			t.Fatalf("exportFilename(%q) = %q, want %q", c.name, got, c.want)
		}
	}
	long := strings.Repeat("A", 120)
	got := exportFilename(long, "modern", "pdf")
	if len(got) > 80 || strings.Contains(got, " ") {
		t.Fatalf("long filename not truncated/clean: %q", got)
	}
}

func TestTemplateSummaries(t *testing.T) {
	list := templateSummaries()
	if len(list) != 20 {
		t.Fatalf("templates = %d，期望 20", len(list))
	}
	for i := 0; i < 20; i++ {
		want := fmt.Sprintf("t%02d", i+1)
		if list[i]["id"] != want {
			t.Fatalf("template[%d] = %v, want %s", i, list[i], want)
		}
		if list[i]["category"] == "" || list[i]["ats_safe"] != true {
			t.Fatalf("template[%d] 元数据缺失: %v", i, list[i])
		}
	}
}
