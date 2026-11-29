package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/studentresume"
)

type srFakeLLM struct{}

func (srFakeLLM) CompleteText(_ context.Context, _, slot, _, _ string, _ int, _ float64) (llm.Resp, error) {
	if slot == "P1_STUDENT_EN" {
		return llm.Resp{Text: `{"schema_version":"student-1.0","consolidated_findings":[{"finding_id":"F1"}],"candidate_questions":[],"revision_operations":[{"revision_id":"E1","replacement_text":"student project"}],"scorecard":{"original_overall":1}}`}, nil
	}
	if slot == "ROUNDTABLE_STUDENT" {
		return llm.Resp{Text: `{"schema_version":"student_roundtable_1.0","panel":[{"seat":"recruiter","view":"ok"}],"opinions":["ok"],"findings":[{"finding_id":"RF1"}],"risks":[{"risk_id":"R1"}]}`}, nil
	}
	return llm.Resp{Text: `{"resume":{"header":{"name":"Student","contacts":[],"links":[]},"sections":[{"id":"education","type":"education","title":"Education","entries":[{"organization":"University","role":"B.S.","bullets":["Course project"]}]}]},"warnings":[]}`}, nil
}

func TestStudentResumeV2HTTPFlow(t *testing.T) {
	s, db := testServer(t)
	if err := studentresume.EnsureSchema(db); err != nil {
		t.Fatal(err)
	}
	if _, err := studentresume.EnsurePromptSlots(db); err != nil {
		t.Fatal(err)
	}
	svc := studentresume.New(db, srFakeLLM{})
	svc.Async = false
	s.StudentResume = svc
	s.Accounts = account.New(db)
	s.routesStudentResumeV2()
	_, pair, err := s.Accounts.LoginDevice("sr-http-device", "ios")
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec
	}
	rec := call("POST", "/api/student/resume/v2/snapshots", `{"source":"pasted","text":"STUDENT A\nSUMMARY\nComputer science student interested in backend systems.\nEDUCATION\nUniversity of Example - B.S. Computer Science\nPROJECTS\n- Built a Go course project with SQL.\n- Presented results to a class of 30 students.\nSKILLS\nGo, SQL, Git"}`)
	if rec.Code != 200 {
		t.Fatalf("snapshot=%d %s", rec.Code, rec.Body.String())
	}
	var snap struct {
		Data struct {
			SnapshotID string `json:"snapshot_id"`
		} `json:"data"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &snap) != nil || snap.Data.SnapshotID == "" {
		t.Fatalf("snapshot response %s", rec.Body.String())
	}
	rec = call("GET", "/api/student/resume/v2/quota", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "student_review") || !strings.Contains(rec.Body.String(), "remaining") {
		t.Fatalf("quota=%d %s", rec.Code, rec.Body.String())
	}
	rec = call("POST", "/api/student/resume/v2/reviews", `{"snapshot_id":"`+snap.Data.SnapshotID+`","target_role":"Backend Intern","input_language":"en"}`)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"report_language":"en"`) || !strings.Contains(rec.Body.String(), `"input_language":"en"`) {
		t.Fatalf("review create=%d %s", rec.Code, rec.Body.String())
	}
	var rr struct {
		Data struct {
			ReviewID string `json:"review_id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &rr)
	svc.RunReview(rr.Data.ReviewID)
	rec = call("GET", "/api/student/resume/v2/reviews/"+rr.Data.ReviewID, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"done"`) || !strings.Contains(rec.Body.String(), `"report_language":"en"`) || !strings.Contains(rec.Body.String(), `"limitations"`) {
		t.Fatalf("review get=%d %s", rec.Code, rec.Body.String())
	}
	// r53：学生圆桌已下线 → 固定 410 ROUNDTABLE_RETIRED。
	rec = call("GET", "/api/student/resume/v2/reviews/"+rr.Data.ReviewID+"/roundtable", "")
	if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "ROUNDTABLE_RETIRED") {
		t.Fatalf("roundtable GET=%d %s", rec.Code, rec.Body.String())
	}
	rec = call("POST", "/api/student/resume/v2/reviews/"+rr.Data.ReviewID+"/roundtable", "")
	if rec.Code != http.StatusGone {
		t.Fatalf("roundtable POST=%d %s", rec.Code, rec.Body.String())
	}
	rec = call("GET", "/api/student/resume/v2/reviews/"+rr.Data.ReviewID+"/roundtable-view", "")
	if rec.Code != http.StatusGone {
		t.Fatalf("roundtable-view=%d %s", rec.Code, rec.Body.String())
	}
	rec = call("POST", "/api/student/resume/v2/reviews/"+rr.Data.ReviewID+"/submit", `{"approved_revision_ids":["E1"]}`)
	if rec.Code != 200 {
		t.Fatalf("submit=%d %s", rec.Code, rec.Body.String())
	}
	var sub struct {
		Data struct {
			SubmissionID string `json:"submission_id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &sub)
	rec = call("POST", "/api/student/resume/v2/reviews/"+rr.Data.ReviewID+"/generate", `{"submission_id":"`+sub.Data.SubmissionID+`","template_id":"ats_classic"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("generate=%d %s", rec.Code, rec.Body.String())
	}
	var rw struct {
		Data struct {
			RewriteID string `json:"rewrite_id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &rw)
	svc.RunRewrite(rw.Data.RewriteID)
	rec = call("GET", "/api/student/resume/v2/rewrites/"+rw.Data.RewriteID, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"done"`) {
		t.Fatalf("rewrite get=%d %s", rec.Code, rec.Body.String())
	}
	var wj struct {
		Data struct {
			NewHistoryID string `json:"new_history_id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &wj)
	rec = call("GET", "/api/student/resume/v2/history", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), wj.Data.NewHistoryID) {
		t.Fatalf("history=%d %s", rec.Code, rec.Body.String())
	}
	rec = call("GET", "/api/student/resume/v2/history/"+wj.Data.NewHistoryID+"/export?format=txt", "")
	if rec.Code != 200 || !strings.Contains(strings.ToUpper(rec.Body.String()), "EDUCATION") {
		t.Fatalf("export=%d %s", rec.Code, rec.Body.String())
	}
	rec = call("GET", "/api/student/resume/v2/history/"+wj.Data.NewHistoryID+"/export?format=pdf&template=modern", "")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/pdf" || !strings.HasPrefix(rec.Body.String(), "%PDF") {
		t.Fatalf("pdf export=%d type=%s body=%q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String()[:min(20, rec.Body.Len())])
	}
	rec = call("GET", "/api/student/resume/v2/history/"+wj.Data.NewHistoryID+"/export?format=docx", "")
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "wordprocessingml") || rec.Body.Len() < 1000 {
		t.Fatalf("docx export=%d type=%s bytes=%d", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
	zr, zerr := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if zerr != nil {
		t.Fatalf("docx zip: %v", zerr)
	}
	foundText := false
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			rc, _ := f.Open()
			var b bytes.Buffer
			_, _ = b.ReadFrom(rc)
			rc.Close()
			foundText = strings.Contains(b.String(), "Course project") || strings.Contains(b.String(), "CS student")
		}
	}
	if !foundText {
		t.Fatal("docx 文本层缺少学生内容")
	}
	rec = call("GET", "/api/student/resume/v2/reviews/"+rr.Data.ReviewID+"/review-asset", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "student_review") {
		t.Fatalf("asset=%d %s", rec.Code, rec.Body.String())
	}
	for _, table := range []string{"review_runs", "rewrite_runs", "resume_history", "review_assets"} {
		var n int
		_ = db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n)
		if n != 0 {
			t.Fatalf("普通表 %s 被写入 %d", table, n)
		}
	}
}

// r131：学生线 units 接口（三栏编辑器）owner / 非 owner 契约。
func TestStudentReviewUnitsHTTP(t *testing.T) {
	s, db := testServer(t)
	if err := studentresume.EnsureSchema(db); err != nil {
		t.Fatal(err)
	}
	s.StudentResume = studentresume.New(db, srFakeLLM{})
	s.Accounts = account.New(db)
	s.routesStudentResumeV2()

	owner, ownerPair, err := s.Accounts.LoginDevice("sr-units-owner", "ios")
	if err != nil {
		t.Fatal(err)
	}
	_, otherPair, err := s.Accounts.LoginDevice("sr-units-other", "ios")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	units := `[{"id":"R001","kind":"heading","section":"summary","text":"# SUMMARY"},` +
		`{"id":"R002","kind":"summary","section":"summary","text":"Backend-focused CS student."}]`
	if _, err := db.Exec(`INSERT INTO student_resume_snapshots(id,account_id,source,cleaned_text,preprocessing_notes,profile_json,units_json,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, "srs_units_http", owner.ID, "pasted", "Backend-focused CS student.", "[]", "{}", units, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO student_review_runs(id,account_id,snapshot_id,status,created_at)
		VALUES(?,?,?,?,?)`, "srr_units_http", owner.ID, "srs_units_http", "done", now); err != nil {
		t.Fatal(err)
	}

	call := func(token, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec
	}

	path := "/api/student/resume/v2/reviews/srr_units_http/units"
	rec := call(ownerPair.AccessToken, path)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner units=%d %s", rec.Code, rec.Body.String())
	}
	var env struct {
		Data struct {
			Units []struct {
				ID, Kind, Section, Text string
			} `json:"units"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("units 响应不合法: %v (%s)", err, rec.Body.String())
	}
	if len(env.Data.Units) != 2 || env.Data.Units[0].ID != "R001" ||
		env.Data.Units[0].Kind != "heading" || env.Data.Units[0].Section != "summary" ||
		env.Data.Units[1].Text != "Backend-focused CS student." {
		t.Fatalf("units 字段不符合契约: %+v", env.Data.Units)
	}

	if rec := call(otherPair.AccessToken, path); rec.Code != http.StatusNotFound {
		t.Fatalf("非 owner 应 404，实际 %d %s", rec.Code, rec.Body.String())
	}
}
