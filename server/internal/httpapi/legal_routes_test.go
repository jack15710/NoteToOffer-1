package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLegalPagesRenderPublic(t *testing.T) {
	s, _ := testServer(t)
	s.routesLegal()
	for _, c := range []struct {
		path string
		want []string
	}{
		{"/legal/privacy", []string{
			"Privacy Policy", "Version 1.0", "Effective date 2026-11-23", "Information We Collect",
			"Third-Party", "Retention", "Children", "Delete", "Export",
			"support@notetooffer.com", "13",
		}},
		{"/legal/terms", []string{
			"Terms of Service", "Version 1.0", "Effective date 2026-11-23", "Eligibility", "13",
			"Subscriptions", "Termination", "Limitation of Liability", "backups are purged within 30 days",
		}},
	} {
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, c.path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d: %s", c.path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
			t.Fatalf("%s Content-Type=%q", c.path, ct)
		}
		body := rec.Body.String()
		for _, w := range c.want {
			if !strings.Contains(body, w) {
				t.Errorf("%s 缺 %q", c.path, w)
			}
		}
	}
}

func TestLegalPageConfigOverride(t *testing.T) {
	s, _ := testServer(t)
	dir := filepath.Join(s.Cfg.Dir(), "legal")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"version":"9.9","effective_date":"2030-01-01","title":"Privacy Policy","intro":"Override intro","sections":[{"heading":"1. Custom section","paragraphs":["Custom body"]}]}`
	if err := os.WriteFile(filepath.Join(dir, "privacy.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	s.routesLegal()
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/legal/privacy", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("override = %d", rec.Code)
	}
	out := rec.Body.String()
	for _, w := range []string{"9.9", "2030-01-01", "Override intro", "Custom section", "Custom body"} {
		if !strings.Contains(out, w) {
			t.Errorf("override 页面缺 %q", w)
		}
	}
}
