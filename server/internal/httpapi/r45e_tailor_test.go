package httpapi

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/llm"
)

type tailorHTTPStub struct {
	reply string
	err   error
}

func (s *tailorHTTPStub) CompleteText(_ context.Context, _, _, _, _ string, _ int, _ float64) (llm.Resp, error) {
	if s.err != nil {
		return llm.Resp{}, s.err
	}
	return llm.Resp{Text: s.reply}, nil
}

func TestTailorEndpointsAndExport(t *testing.T) {
	t.Skip("r68: /api/resume/tailor* 已下线（410）；服务层代码保留，路由下线测试见 TestTailorRoutesRetired")
	s, db, _ := testV71Server(t)
	s.Resume.LLM = &tailorHTTPStub{reply: tailorOutputJSONForHTTP}
	s.routesTailor()
	acc, pair, err := s.Accounts.LoginDevice("r45e-device", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,full_text,text_hash,created_at)
		VALUES('hist_e','`+acc.ID+`','d','resume_1','Alex Chen master','h_e',?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO rewrite_runs(id,account_id,review_id,submission_id,template_id,status,new_history_id,p2_output_json,created_at)
		VALUES('rw_e','`+acc.ID+`','rv_e','sub_e','ats_classic','done','hist_e',?,?)`, tailorMasterJSONForHTTP, now); err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	code, body, raw := v71JSON(t, ts, pair.AccessToken, http.MethodPost, "/api/resume/tailor",
		map[string]any{"history_id": "hist_e", "jd": "We need a backend engineer for checkout services in a payments team.",
			"company": "Northwind", "position": "Backend Engineer", "template_id": "modern"})
	if code != http.StatusAccepted {
		t.Fatalf("tailor create: %d %s", code, raw)
	}
	id, _ := body["tailor_id"].(string)
	if id == "" {
		t.Fatalf("缺 tailor_id: %s", raw)
	}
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
	if code != http.StatusOK || body["status"] != "done" {
		t.Fatalf("tailor get: %d %s", code, raw)
	}
	if body["output"] == nil || body["dropped"] == nil {
		t.Fatalf("tailor get 缺 output/dropped: %s", raw)
	}
	if dropped, _ := body["dropped"].([]any); len(dropped) < 2 {
		t.Fatalf("dropped 应可审计: %v", body["dropped"])
	}
	code, body, raw = v71JSON(t, ts, pair.AccessToken, http.MethodGet, "/api/resume/tailors?history_id=hist_e", nil)
	if code != http.StatusOK {
		t.Fatalf("tailor list: %d %s", code, raw)
	}
	if items, _ := body["tailors"].([]any); len(items) != 1 {
		t.Fatalf("tailors=%v", body["tailors"])
	}

	// DOCX 导出：200 + 文本层含姓名 + missing_fields 头。
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/resume/tailor/"+id+"/export?format=docx", nil)
	req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	docx, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("docx export: %d %s", resp.StatusCode, string(docx))
	}
	if !strings.Contains(docxDocument(t, docx), "Alex Chen") {
		t.Fatal("DOCX 文本层缺姓名")
	}
	if got := resp.Header.Get("X-PP-Missing-Fields"); got != "phone,linkedin" {
		t.Fatalf("X-PP-Missing-Fields=%q", got)
	}

	// PDF 导出：200 + 文本层含姓名。
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/resume/tailor/"+id+"/export?format=pdf", nil)
	req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	pdf, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.HasPrefix(pdf, []byte("%PDF")) || !bytes.Contains(pdf, []byte("Alex Chen")) {
		t.Fatalf("pdf export: %d len=%d", resp.StatusCode, len(pdf))
	}

	// master 未被覆盖。
	var p2 string
	if err := db.QueryRow(`SELECT p2_output_json FROM rewrite_runs WHERE id='rw_e'`).Scan(&p2); err != nil {
		t.Fatal(err)
	}
	if p2 != tailorMasterJSONForHTTP {
		t.Fatal("master p2_output_json 被覆盖")
	}
}

const tailorMasterJSONForHTTP = `{"resume":{"header":{"name":"Alex Chen","headline":{"text":"Backend Engineer"},"contacts":[{"type":"email","value":"alex@example.com"}],"links":[]},"sections":[{"id":"summary","type":"paragraphs","title":"Summary","items":[{"text":"Backend engineer with six years of experience."}]},{"id":"experience","type":"experience","title":"Experience","entries":[{"organization":"Northwind Commerce","role":"Senior Backend Engineer","period":"2021 - Present","bullets":[{"text":"Rebuilt the checkout service, cutting p99 latency by 40 percent."},{"text":"Designed an inventory reservation system handling 50,000 orders per day."},{"text":"Mentored four engineers."}]}]},{"id":"skills","type":"skills","title":"Skills","groups":[{"items":[{"text":"Go, Python, PostgreSQL"}]}]}]}}`

const tailorOutputJSONForHTTP = `{"resume":{"header":{"name":"Alex Chen","headline":{"text":"Backend Engineer"},"contacts":[{"type":"email","value":"alex@example.com"}],"links":[]},"sections":[{"id":"summary","type":"paragraphs","title":"Summary","items":[{"text":"Backend engineer focused on checkout reliability."}]},{"id":"experience","type":"experience","title":"Experience","entries":[{"organization":"Northwind Commerce","role":"Senior Backend Engineer","period":"2021 - Present","bullets":[{"text":"Rebuilt the checkout service, cutting p99 latency by 40 percent."}]}]},{"id":"skills","type":"skills","title":"Skills","groups":[{"items":[{"text":"Go, Python, PostgreSQL"}]}]}]},"dropped":[{"section":"experience","entry":"Northwind Commerce — Senior Backend Engineer","text":"Designed an inventory reservation system handling 50,000 orders per day.","reason":"low_signal"},{"section":"experience","entry":"Northwind Commerce — Senior Backend Engineer","text":"Mentored four engineers.","reason":"budget"}],"page_estimate":1,"warnings":[]}`
