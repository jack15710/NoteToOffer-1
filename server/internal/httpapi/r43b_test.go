package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/resume"
	"pivotpath/server/internal/studentresume"
)

// r43b 集成测试：/api/resume/parse（LLM 解析 + 去重）、roundtable-view、
// 相似确认（requires_confirmation → confirm_similar）+ idempotency_key。

type r43LLM struct {
	parse string
	p1    string
}

func (f *r43LLM) CompleteText(_ context.Context, _, slot, _, _ string, _ int, _ float64) (llm.Resp, error) {
	switch slot {
	case "RESUME_PARSE_EN":
		return llm.Resp{Text: f.parse}, nil
	case "P1_REVIEW_EN":
		return llm.Resp{Text: f.p1}, nil
	}
	return llm.Resp{Text: "{}"}, nil
}

func r43Fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "resume", "testdata", "parse", name))
	if err != nil {
		t.Fatalf("读 fixture %s: %v", name, err)
	}
	return strings.TrimSpace(string(b))
}

func r43Setup(t *testing.T) (*Server, *sql.DB, *r43LLM, string, string) {
	t.Helper()
	s, db, _ := testV71Server(t)
	s.routesResume() // 老入口注册表（POST /api/resume/parse 在这里）
	stub := &r43LLM{parse: r43Fixture(t, "standard_en.json"), p1: v71P1JSON}
	s.Resume.LLM = stub
	setQuota(t, db, "quota.std.review_per_month", 20)
	acc, pair, err := s.Accounts.LoginDevice("r43-device", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	grantStandard(t, db, acc.ID)
	return s, db, stub, pair.AccessToken, acc.ID
}

func TestResumeParseEndpointDedupeAndNotResume(t *testing.T) {
	s, db, stub, tok, _ := r43Setup(t)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	text := r43Fixture(t, "standard_en.txt")

	code, body, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/parse",
		map[string]any{"text": text, "source": "paste"})
	if code != http.StatusOK {
		t.Fatalf("parse = %d %s", code, raw)
	}
	snapID, _ := body["snapshot_id"].(string)
	if snapID == "" {
		t.Fatalf("缺 snapshot_id：%s", raw)
	}
	if body["fallback"] == true {
		t.Fatalf("正常解析不应 fallback：%s", raw)
	}
	units, _ := body["units"].([]any)
	if len(units) < 20 {
		t.Fatalf("units = %d，期望 ≥20：%s", len(units), raw)
	}
	disp, _ := body["display"].(map[string]any)
	rows, _ := disp["numbered_lines"].([]any)
	if len(rows) != len(units) {
		t.Fatalf("display 行数 %d != units %d", len(rows), len(units))
	}
	first, _ := rows[0].(map[string]any)
	if first["no"] != float64(1) {
		t.Fatalf("display[0].no = %v，期望 1", first["no"])
	}
	// 不写 resume_history；parse_json/text_hash 落库。
	var history int
	_ = db.QueryRow(`SELECT COUNT(*) FROM resume_history`).Scan(&history)
	if history != 0 {
		t.Fatalf("解析不应写 resume_history，实际 %d", history)
	}
	var parseJSON, textHash string
	if err := db.QueryRow(`SELECT parse_json, text_hash FROM resume_snapshots WHERE id=?`, snapID).Scan(&parseJSON, &textHash); err != nil {
		t.Fatalf("快照未落库：%v", err)
	}
	if !strings.Contains(parseJSON, "us_resume_1.0") || textHash == "" {
		t.Fatalf("parse_json/text_hash 未写：parse=%d hash=%q", len(parseJSON), textHash)
	}
	// r61：解析响应必须回传 profile（姓名/邮箱/电话/链接），否则客户端只能拿空 profile
	// 去覆盖账号资料，最终简历/PDF 会丢联系方式（实测 Shovon 简历导出无 email/phone/link）。
	prof, _ := body["profile"].(map[string]any)
	if prof == nil {
		t.Fatalf("parse 响应缺 profile：%s", raw)
	}
	if name, _ := prof["name"].(string); strings.TrimSpace(name) == "" {
		t.Fatalf("profile.name 为空：%s", raw)
	}
	if email, _ := prof["email"].(string); strings.TrimSpace(email) == "" {
		t.Fatalf("profile.email 为空（联系方式没解析出来？）：%s", raw)
	}
	var snaps int
	_ = db.QueryRow(`SELECT COUNT(*) FROM resume_snapshots`).Scan(&snaps)
	if snaps != 1 {
		t.Fatalf("快照数 = %d，期望 1", snaps)
	}

	// 同文本再次解析：reused=true 且同一 snapshot。
	code, body2, raw2 := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/parse",
		map[string]any{"text": text, "source": "paste"})
	if code != http.StatusOK || body2["reused"] != true || body2["snapshot_id"] != snapID {
		t.Fatalf("重复解析应 reused 同一快照：code=%d body=%s", code, raw2)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM resume_snapshots`).Scan(&snaps)
	if snaps != 1 {
		t.Fatalf("重复解析后快照数 = %d，期望 1", snaps)
	}

	// not_resume → 422 NOT_A_RESUME，不建快照。
	stub.parse = r43Fixture(t, "not_resume.json")
	code, body3, _ := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/parse",
		map[string]any{"text": r43Fixture(t, "not_resume.txt"), "source": "paste"})
	if code != http.StatusUnprocessableEntity {
		t.Fatalf("not_resume code = %d，期望 422", code)
	}
	if body3["error_code"] != CodeNotAResume && body3["code"] != CodeNotAResume {
		t.Fatalf("not_resume code = %v", body3)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM resume_snapshots`).Scan(&snaps)
	if snaps != 1 {
		t.Fatalf("not_resume 不应建快照，实际 %d", snaps)
	}
}

func TestReviewSimilarityConfirmAndIdempotency(t *testing.T) {
	s, db, stub, tok, accID := r43Setup(t)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	// 1) 解析 → 首次评审（不弹相似；额度 1 次）
	_ = accID
	_, parseBody, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/parse",
		map[string]any{"text": r43Fixture(t, "standard_en.txt"), "source": "paste"})
	snapID, _ := parseBody["snapshot_id"].(string)
	if snapID == "" {
		t.Fatalf("parse 失败：%s", raw)
	}
	code, body, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "Backend Engineer", "idempotency_key": "k1"})
	if code != http.StatusAccepted {
		t.Fatalf("首次评审 = %d %s", code, raw)
	}
	if body["requires_confirmation"] == true {
		t.Fatalf("首次评审不应弹相似确认：%s", raw)
	}
	reviewID, _ := body["review_id"].(string)
	if st := waitRowStatus(t, db, "review_runs", reviewID); st != "done" {
		t.Fatalf("首评状态 = %s", st)
	}

	// 2) 同一 snapshot 再评（不 confirm）→ 200 requires_confirmation，不建 run、不扣额
	beforeRuns, beforeSpend := 0, 0
	_ = db.QueryRow(`SELECT COUNT(*) FROM review_runs`).Scan(&beforeRuns)
	_ = db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE kind LIKE 'review%' AND delta<0`).Scan(&beforeSpend)
	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "Backend Engineer", "idempotency_key": "k2"})
	if code != http.StatusOK || body["requires_confirmation"] != true {
		t.Fatalf("二次评审应弹相似确认：code=%d body=%s", code, raw)
	}
	sim, _ := body["similar_to"].(map[string]any)
	if sim == nil || sim["similarity"] != float64(1) {
		t.Fatalf("similar_to 不对：%v", sim)
	}
	var afterRuns, afterSpend int
	_ = db.QueryRow(`SELECT COUNT(*) FROM review_runs`).Scan(&afterRuns)
	_ = db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE kind LIKE 'review%' AND delta<0`).Scan(&afterSpend)
	if afterRuns != beforeRuns {
		t.Fatalf("取消相似确认仍建了 run：%d → %d", beforeRuns, afterRuns)
	}
	if afterSpend != beforeSpend {
		t.Fatalf("取消相似确认仍扣了额度：%d → %d", beforeSpend, afterSpend)
	}

	// 3) 同 key + confirm_similar=true → 建新 run（扣 1 次）
	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "Backend Engineer",
			"idempotency_key": "k2", "confirm_similar": true})
	if code != http.StatusAccepted {
		t.Fatalf("确认后评审 = %d %s", code, raw)
	}
	newID, _ := body["review_id"].(string)
	if newID == "" || newID == reviewID {
		t.Fatalf("确认后应建新 run：old=%s new=%s", reviewID, newID)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM review_runs`).Scan(&afterRuns)
	if afterRuns != beforeRuns+1 {
		t.Fatalf("确认后 run 数 = %d，期望 %d", afterRuns, beforeRuns+1)
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE kind LIKE 'review%' AND delta<0`).Scan(&afterSpend)
	if afterSpend != beforeSpend+1 {
		t.Fatalf("确认后应扣 1 次：%d → %d", beforeSpend, afterSpend)
	}

	// 4) 同 key k1 重放 → 返回同一 run，不重复扣
	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "Backend Engineer", "idempotency_key": "k1"})
	if code != http.StatusAccepted || body["review_id"] != reviewID {
		t.Fatalf("同 key 重放应返回同一 run：code=%d body=%s", code, raw)
	}
	var replayRuns, replaySpend int
	_ = db.QueryRow(`SELECT COUNT(*) FROM review_runs`).Scan(&replayRuns)
	_ = db.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries WHERE kind LIKE 'review%' AND delta<0`).Scan(&replaySpend)
	if replayRuns != afterRuns || replaySpend != afterSpend {
		t.Fatalf("重放不应再建 run/扣额：runs %d→%d spend %d→%d", afterRuns, replayRuns, afterSpend, replaySpend)
	}

	// 5) 不同文本 → 不弹
	stub.parse = r43Fixture(t, "messy_columns.json")
	_, parseBody2, raw2 := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/parse",
		map[string]any{"text": r43Fixture(t, "messy_columns.txt"), "source": "paste"})
	snap2, _ := parseBody2["snapshot_id"].(string)
	if snap2 == "" {
		t.Fatalf("第二个 parse 失败：%s", raw2)
	}
	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snap2, "target_role": "Data Analyst", "idempotency_key": "k3"})
	if code != http.StatusAccepted || body["requires_confirmation"] == true {
		t.Fatalf("不同简历不应弹相似：code=%d body=%s", code, raw)
	}
}

func TestRoundtableViewEndpoint(t *testing.T) {
	s, db, _, tok, accID := r43Setup(t)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	_, parseBody, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/parse",
		map[string]any{"text": r43Fixture(t, "standard_en.txt"), "source": "paste"})
	snapID, _ := parseBody["snapshot_id"].(string)
	code, body, raw2 := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "Backend Engineer", "idempotency_key": "rt1"})
	if code != http.StatusAccepted {
		t.Fatalf("评审创建失败：%d %s %s", code, raw, raw2)
	}
	reviewID, _ := body["review_id"].(string)
	if st := waitRowStatus(t, db, "review_runs", reviewID); st != "done" {
		t.Fatalf("评审终态 = %s", st)
	}

	code, rt, rawRT := v71JSON(t, ts, tok, http.MethodGet, "/api/resume/reviews/"+reviewID+"/roundtable-view", nil)
	if code != http.StatusOK {
		t.Fatalf("roundtable-view = %d %s", code, rawRT)
	}
	seats, _ := rt["seats"].([]any)
	if len(seats) != 5 {
		t.Fatalf("seats = %d，期望 5：%s", len(seats), rawRT)
	}
	first, _ := seats[0].(map[string]any)
	if first["seat"] != "AI_SCREENING_EXPERT" {
		t.Fatalf("seat[0].seat = %v", first["seat"])
	}
	if first["title"] == "" || first["name"] == "" || first["opinion"] == nil {
		t.Fatalf("seat[0] 字段不全：%v", first)
	}
	if obs, _ := first["observations"].([]any); len(obs) == 0 || first["quote"] == "" {
		t.Fatalf("seat[0] observations/quote 缺：%v", first)
	}
	for _, k := range []string{"highlights", "concerns"} {
		if _, ok := first[k].([]any); !ok {
			t.Fatalf("seat[0].%s 应为数组：%v", k, first[k])
		}
	}

	// queued 场次：200 + 空 seats（客户端继续轮询，不 500）
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO review_runs(id,account_id,snapshot_id,resume_hash,mode,target_role,status,created_at)
		VALUES('rv_queued',?,?,'h','professional','Role','queued',?)`, accID, snapID, now); err != nil {
		t.Fatal(err)
	}
	code, q, _ := v71JSON(t, ts, tok, http.MethodGet, "/api/resume/reviews/rv_queued/roundtable-view", nil)
	if code != http.StatusOK || q["status"] != "queued" {
		t.Fatalf("queued roundtable-view = %d %v", code, q)
	}
	if seats, _ := q["seats"].([]any); len(seats) != 0 {
		t.Fatalf("queued seats 应为空：%v", q["seats"])
	}

	// 跨账号 → 404
	_, otherPair, err := s.Accounts.LoginDevice("r43-other-device", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	code, _, _ = v71JSON(t, ts, otherPair.AccessToken, http.MethodGet,
		"/api/resume/reviews/"+reviewID+"/roundtable-view", nil)
	if code != http.StatusNotFound {
		t.Fatalf("跨账号 roundtable-view = %d，期望 404", code)
	}
}

func TestStudentParseAndRoundtableViewEndpoint(t *testing.T) {
	s, db := testServer(t)
	if err := studentresume.EnsureSchema(db); err != nil {
		t.Fatal(err)
	}
	if _, err := studentresume.EnsurePromptSlots(db); err != nil {
		t.Fatal(err)
	}
	s.Accounts = account.New(db)
	s.Resume = resume.New(db, nil, s.Cfg, t.TempDir())
	s.Resume.LLM = &r43LLM{parse: r43Fixture(t, "standard_zh.json"), p1: v71P1JSON}
	s.StudentResume = studentresume.New(db, &r43LLM{parse: r43Fixture(t, "standard_zh.json"), p1: v71P1JSON})
	s.StudentResume.Async = false
	s.routesStudentResumeV2()
	acc, pair, err := s.Accounts.LoginDevice("r43-student-device", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	_ = acc
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec
	}

	rec := call(http.MethodPost, "/api/student/resume/v2/parse",
		`{"text":`+jsonQuote(t, r43Fixture(t, "standard_zh.txt"))+`,"source":"paste"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("student parse = %d %s", rec.Code, rec.Body.String())
	}
	var parsed struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatal(err)
	}
	sid, _ := parsed.Data["snapshot_id"].(string)
	if sid == "" {
		t.Fatalf("student parse 缺 snapshot_id：%s", rec.Body.String())
	}
	var studentSnaps, normalSnaps, histories int
	_ = db.QueryRow(`SELECT COUNT(*) FROM student_resume_snapshots`).Scan(&studentSnaps)
	_ = db.QueryRow(`SELECT COUNT(*) FROM resume_snapshots`).Scan(&normalSnaps)
	_ = db.QueryRow(`SELECT COUNT(*) FROM student_resume_history`).Scan(&histories)
	if studentSnaps != 1 || normalSnaps != 0 || histories != 0 {
		t.Fatalf("学生解析落表不对：student=%d normal=%d history=%d", studentSnaps, normalSnaps, histories)
	}
	// 学生 roundtable-view（直接塞一条 done 评审）
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO student_review_runs(id,account_id,snapshot_id,target_role,status,p1_output,created_at)
		VALUES('srv_done',?,?,'Backend Intern','done',?,?)`, acc.ID, sid, v71P1JSON, now); err != nil {
		t.Fatal(err)
	}
	// r53：学生圆桌/视图已下线 → 410。
	rec = call(http.MethodGet, "/api/student/resume/v2/reviews/srv_done/roundtable-view", "")
	if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "ROUNDTABLE_RETIRED") {
		t.Fatalf("student roundtable-view = %d %s", rec.Code, rec.Body.String())
	}
}

// r62 回归（P1-2 服务端契约）：POST /api/resume/parse 返回的 profile 必须是「合并后」的
// 账号 profile（fillProfileOnly(existing, parsed) 之后），不是纯解析结果。
// 用户在库里已有 email/phone/name/headline/links 时，解析值不得覆盖；客户端拿它 PUT 回去
// 才不会把用户手改的邮箱/电话/联系方式回滚。
func TestResumeParseReturnsMergedAccountProfile(t *testing.T) {
	s, _, _, tok, accID := r43Setup(t)
	want := resume.Profile{
		Name:              "李雷",
		HeadlineOverride:  "Staff Engineer",
		Email:             "kept@example.com",
		Phone:             "+86 138 0000 0000",
		Location:          "Shanghai",
		WorkAuthorization: "citizen",
		Contacts:          []resume.Contact{{Type: "email", Value: "kept@example.com"}},
		Links:             []resume.Link{{Label: "portfolio", URL: "portfolio.example.com"}},
	}
	if err := s.Resume.SaveProfile(accID, want); err != nil {
		t.Fatal(err)
	}
	stored, err := s.Resume.GetProfile(accID)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	decodeProfile := func(body map[string]any) resume.Profile {
		t.Helper()
		profRaw, err := json.Marshal(body["profile"])
		if err != nil {
			t.Fatalf("序列化响应 profile: %v", err)
		}
		var got resume.Profile
		if err := json.Unmarshal(profRaw, &got); err != nil {
			t.Fatalf("解析响应 profile: %v (%s)", err, string(profRaw))
		}
		return got
	}

	code, body, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/parse",
		map[string]any{"text": r43Fixture(t, "standard_en.txt"), "source": "paste"})
	if code != http.StatusOK {
		t.Fatalf("parse = %d %s", code, raw)
	}
	got := decodeProfile(body)
	if !reflect.DeepEqual(got, stored) {
		t.Fatalf("parse 响应 profile 应等于合并后的账号 profile\n got=%+v\nwant=%+v", got, stored)
	}
	if got.Email != "kept@example.com" || strings.Contains(got.Phone, "415") {
		t.Fatalf("解析值覆盖了用户已有 email/phone: %+v", got)
	}
	if got.Name != "李雷" || got.HeadlineOverride != "Staff Engineer" || got.WorkAuthorization != "citizen" {
		t.Fatalf("解析值覆盖了用户已有 name/headline/work_authorization: %+v", got)
	}
	if len(got.Links) != 1 || got.Links[0].URL != "portfolio.example.com" {
		t.Fatalf("解析值覆盖了用户手工加的 links: %+v", got.Links)
	}

	// 复用快照（reused=true）同样返回账号当前 profile。
	code, body2, raw2 := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/parse",
		map[string]any{"text": r43Fixture(t, "standard_en.txt"), "source": "paste"})
	if code != http.StatusOK || body2["reused"] != true {
		t.Fatalf("重复解析应 reused：code=%d %s", code, raw2)
	}
	if got2 := decodeProfile(body2); !reflect.DeepEqual(got2, stored) {
		t.Fatalf("复用快照的响应 profile 应等于账号 profile\n got=%+v\nwant=%+v", got2, stored)
	}
}

func jsonQuote(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
