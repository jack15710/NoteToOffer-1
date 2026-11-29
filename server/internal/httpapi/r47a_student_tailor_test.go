package httpapi

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/studentresume"
)

const r47aStudentMaster = `{"header":{"name":"Student Chen","headline":{"text":"CS Student"},"contacts":[{"type":"email","value":"student@example.com"}],"links":[]},"sections":[{"id":"summary","type":"paragraphs","title":"Summary","items":[{"text":"Computer science student with two projects."}]},{"id":"projects","type":"bullets","title":"Projects","items":[{"text":"Built a Go course project with SQL."},{"text":"Presented results to 30 students."}]}]}`

const r47aStudentOutput = `{"resume":{"header":{"name":"Student Chen","headline":{"text":"CS Student"},"contacts":[{"type":"email","value":"student@example.com"}],"links":[]},"sections":[{"id":"summary","type":"paragraphs","title":"Summary","items":[{"text":"CS student focused on backend projects."}]},{"id":"projects","type":"bullets","title":"Projects","items":[{"text":"Built a Go course project with SQL."}]}]},"dropped":[{"section":"projects","entry":"","text":"Presented results to 30 students.","reason":"budget"}],"page_estimate":1,"warnings":[]}`

func TestStudentTailorLineFlowAndExport(t *testing.T) {
	t.Skip("r68: /api/resume/tailor* 已下线（410）；服务层代码保留，路由下线测试见 TestTailorRoutesRetired")
	s, db, _ := testV71Server(t)
	if err := studentresume.EnsureSchema(db); err != nil {
		t.Fatal(err)
	}
	s.Resume.LLM = &tailorHTTPStub{reply: r47aStudentOutput}
	s.routesTailor()
	acc, pair, err := s.Accounts.LoginDevice("r47a-device", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO student_resume_history
		(id,account_id,source,parent_id,full_text,text_hash,resume_json,template_id,review_id,rewrite_id,created_at)
		VALUES('srh_1',?,'review_rewrite','','Student Chen resume','h_srh',?,'t01','','',?)`,
		acc.ID, r47aStudentMaster, now); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	code, body, raw := v71JSON(t, ts, pair.AccessToken, http.MethodPost, "/api/resume/tailor",
		map[string]any{"history_id": "srh_1", "line": "student",
			"jd": "We need a backend intern for a payments team.", "template_id": "t01"})
	if code != http.StatusAccepted || body["line"] != "student" {
		t.Fatalf("student tailor create: %d %s", code, raw)
	}
	id := apiString(body["tailor_id"])
	status := ""
	for i := 0; i < 100; i++ {
		_ = db.QueryRow(`SELECT status FROM tailor_runs WHERE id=?`, id).Scan(&status)
		if status == "done" || status == "failed" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if status != "done" {
		var emsg string
		_ = db.QueryRow(`SELECT error FROM tailor_runs WHERE id=?`, id).Scan(&emsg)
		t.Fatalf("tailor status=%s error=%s", status, emsg)
	}
	code, body, raw = v71JSON(t, ts, pair.AccessToken, http.MethodGet, "/api/resume/tailor/"+id, nil)
	if code != http.StatusOK || body["line"] != "student" || body["output"] == nil {
		t.Fatalf("tailor get: %d %s", code, raw)
	}
	// master 不变。
	var master string
	if err := db.QueryRow(`SELECT resume_json FROM student_resume_history WHERE id='srh_1'`).Scan(&master); err != nil {
		t.Fatal(err)
	}
	if master != r47aStudentMaster {
		t.Fatal("student master resume_json 被覆盖")
	}
	// DOCX / PDF 导出含姓名。
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/resume/tailor/"+id+"/export?format=docx", nil)
	req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	docx, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Contains([]byte(docxDocument(t, docx)), []byte("Student Chen")) {
		t.Fatalf("docx export: %d", resp.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/resume/tailor/"+id+"/export?format=pdf", nil)
	req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	pdf, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.HasPrefix(pdf, []byte("%PDF")) || !bytes.Contains(pdf, []byte("Student Chen")) {
		t.Fatalf("pdf export: %d len=%d", resp.StatusCode, len(pdf))
	}

	// 专业线 history 用 student line → 拒绝。
	if _, err := db.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,full_text,text_hash,created_at)
		VALUES('hist_pro','`+acc.ID+`','d','resume_1','pro','h_pro',?)`, now); err != nil {
		t.Fatal(err)
	}
	code, _, _ = v71JSON(t, ts, pair.AccessToken, http.MethodPost, "/api/resume/tailor",
		map[string]any{"history_id": "hist_pro", "line": "student", "jd": "We need a backend intern for a payments team."})
	if code == http.StatusAccepted || code == http.StatusOK {
		t.Fatalf("专业线 history 不应被 student line 接受，code=%d", code)
	}
	// 非法 line → 400。
	code, _, _ = v71JSON(t, ts, pair.AccessToken, http.MethodPost, "/api/resume/tailor",
		map[string]any{"history_id": "srh_1", "line": "weird", "jd": "We need a backend intern for a payments team."})
	if code != http.StatusBadRequest {
		t.Fatalf("非法 line code=%d，期望 400", code)
	}
}

func TestStudentSeasonTailorQuota(t *testing.T) {
	_, db, _ := testV71Server(t)
	now := time.Now().UTC()
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_ss','ss@test.local',?,?)`,
		now.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES('ent_ss','acc_ss','student_season','payment',1,?,?)`,
		now.Add(90*24*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	ent := entitlements.New(db)
	if got := ent.Status("acc_ss", entitlements.FeatureTailor).Limits[entitlements.PeriodMonth]; got != 3 {
		t.Fatalf("student_season tailor 月额度=%d，期望 3", got)
	}
}
