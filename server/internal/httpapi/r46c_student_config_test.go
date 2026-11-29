package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/studentresume"
)

type srLangLLM struct{ prompts []string }

func (s *srLangLLM) CompleteText(_ context.Context, _, slot, _, user string, _ int, _ float64) (llm.Resp, error) {
	s.prompts = append(s.prompts, user)
	switch slot {
	case "P1_STUDENT_EN":
		return llm.Resp{Text: `{"schema_version":"student-1.0","consolidated_findings":[],"candidate_questions":[],"revision_operations":[{"revision_id":"E1","replacement_text":"student project"}],"scorecard":{"original_overall":1}}`}, nil
	default:
		return llm.Resp{Text: `{"resume":{"header":{"name":"Student","contacts":[],"links":[]},"sections":[{"id":"education","type":"education","title":"Education","entries":[{"organization":"University","role":"B.S.","bullets":["Course project"]}]}]}}`}, nil
	}
}

func r46cSetup(t *testing.T, stub interface {
	CompleteText(context.Context, string, string, string, string, int, float64) (llm.Resp, error)
}) (*Server, *studentresume.Service, string) {
	t.Helper()
	s, db := testServer(t)
	if err := studentresume.EnsureSchema(db); err != nil {
		t.Fatal(err)
	}
	if _, err := studentresume.EnsurePromptSlots(db); err != nil {
		t.Fatal(err)
	}
	svc := studentresume.New(db, stub)
	svc.Async = false
	s.StudentResume = svc
	s.Accounts = account.New(db)
	s.routesStudentResumeV2()
	_, pair, err := s.Accounts.LoginDevice("r46c-device", "ios")
	if err != nil {
		t.Fatal(err)
	}
	return s, svc, pair.AccessToken
}

func r46cCall(s *Server, tok, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec
}

func TestStudentV2GateFeatureFlag(t *testing.T) {
	s, _, tok := r46cSetup(t, srFakeLLM{})
	if _, err := s.Store.DB.Exec(`UPDATE config_items SET value_json='false' WHERE key='feature.student_review_v2'`); err != nil {
		t.Fatal(err)
	}
	rec := r46cCall(s, tok, "GET", "/api/student/resume/v2/quota", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "FEATURE_DISABLED") ||
		!strings.Contains(rec.Body.String(), "feature.student_review_v2") {
		t.Fatalf("关闭后 = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := s.Store.DB.Exec(`UPDATE config_items SET value_json='true' WHERE key='feature.student_review_v2'`); err != nil {
		t.Fatal(err)
	}
	if rec := r46cCall(s, tok, "GET", "/api/student/resume/v2/quota", ""); rec.Code != http.StatusOK {
		t.Fatalf("开启后 = %d %s", rec.Code, rec.Body.String())
	}
}

func TestStudentReviewLanguageParam(t *testing.T) {
	stub := &srLangLLM{}
	s, svc, tok := r46cSetup(t, stub)
	rec := r46cCall(s, tok, "POST", "/api/student/resume/v2/snapshots",
		`{"source":"pasted","text":"STUDENT A\nSUMMARY\nComputer science student.\nEDUCATION\nUniversity of Example - B.S. Computer Science\nPROJECTS\n- Built a Go course project with SQL.\n- Presented to 30 students.\nSKILLS\nGo, SQL"}`)
	if rec.Code != 200 {
		t.Fatalf("snapshot=%d %s", rec.Code, rec.Body.String())
	}
	var snap struct {
		Data struct {
			SnapshotID string `json:"snapshot_id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	rec = r46cCall(s, tok, "POST", "/api/student/resume/v2/reviews",
		`{"snapshot_id":"`+snap.Data.SnapshotID+`","target_role":"Backend Intern","input_language":"en","report_language":"en","resume_language":"en"}`)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"report_language":"en"`) {
		t.Fatalf("review create=%d %s", rec.Code, rec.Body.String())
	}
	var rr struct {
		Data struct {
			ReviewID string `json:"review_id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &rr)
	svc.RunReview(rr.Data.ReviewID)
	// r125 重写后，学生线按简历语言选择独立槽位（P1_STUDENT_EN / P1_STUDENT_ZH），
	// 语言约束由槽位正文直接给出，不再使用旧的 "Use English for report" 变量文案。
	if len(stub.prompts) == 0 || !strings.Contains(stub.prompts[0], "Write ALL natural-language report values") {
		t.Fatalf("P1 学生英文槽位缺少英文报告语言约束: %q", stub.prompts)
	}
	rec = r46cCall(s, tok, "GET", "/api/student/resume/v2/reviews/"+rr.Data.ReviewID, "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"report_language":"en"`) {
		t.Fatalf("review get=%d %s", rec.Code, rec.Body.String())
	}
}

func TestStudentPromptResetToEmbedDefault(t *testing.T) {
	s, _, _ := r46cSetup(t, srFakeLLM{})
	for _, slot := range []string{"P1_STUDENT_EN", "P2_STUDENT_EN"} {
		form := url.Values{"slot": {slot}, "mode": {"reset"}}
		req := httptest.NewRequest("POST", "/admin/platform/prompts/publish", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Authorization", "Bearer "+s.AdminToken)
		rec := httptest.NewRecorder()
		s.handlePlatformPromptPublish(rec, req)
		if rec.Code != http.StatusFound {
			t.Fatalf("%s reset status=%d body=%s", slot, rec.Code, rec.Body.String())
		}
		var body, status string
		if err := s.Store.DB.QueryRow(`SELECT body,status FROM prompt_versions WHERE slot=? AND status='active' ORDER BY version DESC LIMIT 1`, slot).
			Scan(&body, &status); err != nil {
			t.Fatalf("%s 无 active 版本: %v", slot, err)
		}
		want, ok := studentresume.DefaultBody(slot)
		if !ok || strings.TrimSpace(body) != strings.TrimSpace(want) {
			t.Fatalf("%s reset 后正文不等于 embed 默认", slot)
		}
	}
}

func TestStudentSeasonSKUTierStandard(t *testing.T) {
	s, db := testServer(t)
	_ = s
	acc := "acc_student_sku"
	now := time.Now().UTC()
	if _, err := db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES(?,?,?,?)`,
		acc, acc+"@test.local", now.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES('ent_sku',?,'student_season','invite',1,?,?)`, acc,
		now.Add(90*24*time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	ent := entitlements.New(db)
	if tier, err := ent.Tier(acc); err != nil || tier != "standard" {
		t.Fatalf("student_season tier=%s err=%v", tier, err)
	}
	if lim := ent.Status(acc, entitlements.FeatureReview).Limits[entitlements.PeriodMonth]; lim != 3 {
		t.Fatalf("student_season review 月额度=%d", lim)
	}
	item, ok := configcatalog.LoadCatalogSKU(db, "student_season")
	if !ok || item.Tier != "standard" || item.Grants["student_review"] < 1 || item.Grants["student_generate"] < 1 {
		t.Fatalf("catalog student_season=%+v ok=%v", item, ok)
	}
}
