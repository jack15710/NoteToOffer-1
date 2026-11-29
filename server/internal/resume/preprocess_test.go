package resume

import (
	"strings"
	"testing"
)

func TestPreprocessMojibakeAndArtifacts(t *testing.T) {
	raw := "CafÃ© Manager\r\n\r\n\r\nBuilt APIs with Spring Boot.<br/>\r\n\r\nPage 1 of 2\r\n\r\nLed a 5-\nperson team.\r\n\r\nï»¿Summary\r\n"
	out, notes := Preprocess(raw)
	if strings.Contains(out, "Ã") || strings.Contains(out, "ï»¿") {
		t.Fatalf("mojibake not repaired: %q", out)
	}
	if strings.Contains(out, "<br") {
		t.Fatalf("html not removed: %q", out)
	}
	if strings.Contains(out, "Page 1 of 2") {
		t.Fatalf("page marker not removed: %q", out)
	}
	if strings.Contains(out, "\n\n") {
		t.Fatalf("blank lines remain: %q", out)
	}
	if !strings.Contains(out, "5-person") {
		t.Fatalf("hyphen break not joined: %q", out)
	}
	if len(notes) == 0 {
		t.Fatalf("expected preprocessing notes")
	}
}

func TestCleanRemovesBlankLines(t *testing.T) {
	raw := "Alex Chen\n\n\nBackend Engineer\n\nEXPERIENCE\n\n- Did X.\n\n- Did Y.\n"
	clean, notes, _ := Clean(raw)
	if strings.Contains(clean, "\n\n") {
		t.Fatalf("blank lines remain in cleaned: %q", clean)
	}
	if len(notes) == 0 {
		t.Fatalf("expected notes")
	}
}
