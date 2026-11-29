package httpapi

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// r45b：导出缺失联系方式 → DOCX 占位 + missing_fields（JSON/响应头）；PDF 不占位。
func TestExportMissingFieldsPlaceholders(t *testing.T) {
	s, db, _ := testV71Server(t)
	setQuota(t, db, "quota.std.review_per_month", 20)
	setQuota(t, db, "quota.std.generate_per_month", 20)
	acc, pair, err := s.Accounts.LoginDevice("r45b-device", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	grantStandard(t, db, acc.ID)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	code, body, raw := v71JSON(t, ts, pair.AccessToken, http.MethodPost, "/api/resume/snapshots",
		map[string]any{"text": v71ResumeText, "source": "paste"})
	if code != http.StatusOK {
		t.Fatalf("snapshot: %d %s", code, raw)
	}
	snapID := apiString(body["snapshot_id"])
	if code, _, raw := v71JSON(t, ts, pair.AccessToken, http.MethodPut, "/api/resume/profile",
		map[string]any{"name": "Alex Chen", "email": "alex@example.com", "phone": "+1 415 555 0100",
			"location": "San Francisco, CA", "work_authorization": "OPT",
			"contacts": []any{}, "links": []any{}}); code != http.StatusOK {
		t.Fatalf("profile: %d %s", code, raw)
	}
	// 三列保存/读取（r45b）。
	code, body, raw = v71JSON(t, ts, pair.AccessToken, http.MethodGet, "/api/resume/profile", nil)
	if code != http.StatusOK {
		t.Fatalf("profile get: %d %s", code, raw)
	}
	if body["email"] != "alex@example.com" || body["phone"] != "+1 415 555 0100" || body["work_authorization"] != "OPT" {
		t.Fatalf("profile 字段读回不符: %v", body)
	}
	code, body, raw = v71JSON(t, ts, pair.AccessToken, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "Backend Engineer",
			"jd_text": "We need a backend engineer for checkout services.", "report_language": "en"})
	if code != http.StatusAccepted {
		t.Fatalf("review: %d %s", code, raw)
	}
	reviewID := apiString(body["review_id"])
	if st := waitRowStatus(t, db, "review_runs", reviewID); st != "done" {
		t.Fatalf("review status=%s", st)
	}
	code, body, raw = v71JSON(t, ts, pair.AccessToken, http.MethodPost, "/api/resume/reviews/"+reviewID+"/submit",
		map[string]any{"approved_revision_ids": []string{"E001"}, "confirmations": []any{}})
	if code != http.StatusOK {
		t.Fatalf("submit: %d %s", code, raw)
	}
	subID := apiString(body["submission_id"])
	code, body, raw = v71JSON(t, ts, pair.AccessToken, http.MethodPost, "/api/resume/reviews/"+reviewID+"/generate",
		map[string]any{"submission_id": subID, "template_id": "ats_classic"})
	if code != http.StatusAccepted {
		t.Fatalf("generate: %d %s", code, raw)
	}
	rewriteID := apiString(body["rewrite_id"])
	if st := waitRowStatus(t, db, "rewrite_runs", rewriteID); st != "done" {
		t.Fatalf("rewrite status=%s", st)
	}

	// 结构化 resume：missing_fields 应为 email/phone/linkedin（fake P2 header 无 contacts/links）。
	code, body, raw = v71JSON(t, ts, pair.AccessToken, http.MethodGet, "/api/resume/rewrites/"+rewriteID+"/resume", nil)
	if code != http.StatusOK {
		t.Fatalf("resume get: %d %s", code, raw)
	}
	mf, _ := body["missing_fields"].([]any)
	if len(mf) != 3 {
		t.Fatalf("missing_fields=%v，期望 [email phone linkedin]", body["missing_fields"])
	}
	for i, want := range []string{"email", "phone", "linkedin"} {
		if mf[i] != want {
			t.Fatalf("missing_fields[%d]=%v，期望 %s", i, mf[i], want)
		}
	}

	// DOCX：响应头 + 正文占位。
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/resume/rewrites/"+rewriteID+"/export?format=docx&template_id=ats_classic", nil)
	req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	docx, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("docx export status=%d body=%s", resp.StatusCode, string(docx))
	}
	if got := resp.Header.Get("X-PP-Missing-Fields"); got != "email,phone,linkedin" {
		t.Fatalf("X-PP-Missing-Fields=%q", got)
	}
	xml := docxDocument(t, docx)
	for _, want := range []string{"Email:__________", "Phone:__________", "LinkedIn:__________"} {
		if !strings.Contains(xml, want) {
			t.Fatalf("DOCX 缺占位 %q", want)
		}
	}

	// PDF：不含占位。
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/resume/rewrites/"+rewriteID+"/export?format=pdf&template_id=ats_classic", nil)
	req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	pdf, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Fatalf("pdf export: %d len=%d", resp.StatusCode, len(pdf))
	}
	if bytes.Contains(pdf, []byte("__________")) {
		t.Fatal("PDF 不应包含缺失占位")
	}
}

func docxDocument(t *testing.T, data []byte) string {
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
