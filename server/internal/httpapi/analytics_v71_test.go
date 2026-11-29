// analytics_v71_test.go — v7.1 服务端埋点 + 漏斗端到端验收（r19 P0-2）。
//
// 用临时 SQLite + 假 LLM（不发起任何真实模型调用）跑真实 HTTP 主链路：
//
//	snapshot → review_started →（完成/失败）→ report_viewed → submit → template →
//	generated → export → merge 创建/采用 → brag 整理 → 方向 → 体检
//
// 再跑一次 ETL，断言 agg_funnel_daily 固定 12 行与每一步人数。
package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/analytics"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/resume"
)

/* ---------- 假 LLM（挂起网关替身） ---------- */

type v71FakeLLM struct {
	mu    sync.Mutex
	fail  map[string]error
	calls map[string]int

	p1, p2, organize, variant, direction string
}

func (f *v71FakeLLM) CompleteText(_ context.Context, accountID, slot, system, user string, maxTokens int, temperature float64) (llm.Resp, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[slot]++
	if err := f.fail[slot]; err != nil {
		return llm.Resp{}, err
	}
	switch slot {
	case "P1_REVIEW_EN":
		return llm.Resp{Text: f.p1, TokensIn: 1200, TokensOut: 800, CostUSD: 0.012}, nil
	case "P2_REWRITE_EN":
		return llm.Resp{Text: f.p2, TokensIn: 1500, TokensOut: 900, CostUSD: 0.02}, nil
	case "ALIGN_JD_EN", "ALIGN_LIGHT_EN":
		return llm.Resp{Text: f.variant, TokensIn: 900, TokensOut: 500, CostUSD: 0.01}, nil
	case "DIRECTION_EXPLORE":
		return llm.Resp{Text: f.direction, TokensIn: 700, TokensOut: 300, CostUSD: 0.005}, nil
	case "BRAG_ORGANIZE_EN":
		return llm.Resp{Text: f.organize, TokensIn: 600, TokensOut: 400, CostUSD: 0.004}, nil
	default:
		return llm.Resp{}, fmt.Errorf("v71FakeLLM: unexpected slot %q", slot)
	}
}

func (f *v71FakeLLM) setFail(slot string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		delete(f.fail, slot)
		return
	}
	f.fail[slot] = err
}

/* ---------- 固定模型输出 ---------- */

// 合法 P1（schema 4.3）：5 席 + findings + 1 个 ready_to_apply 修订（E001 → R001）。
const v71P1JSON = `{
  "schema_version": "4.3",
  "input_status": {"jd_source": "provided"},
  "job_description_basis": {"target_role": "Backend Engineer"},
  "context": {"target_seniority": "mid"},
  "panel": [
    {"expert_id": "AI_SCREENING_EXPERT"}, {"expert_id": "HR_EXPERT"},
    {"expert_id": "INITIAL_INTERVIEWER"}, {"expert_id": "HIRING_MANAGER"},
    {"expert_id": "COMPANY_EXECUTIVE"}
  ],
  "expert_assessments": [
    {"expert_id": "AI_SCREENING_EXPERT", "criterion_scores": [3,3,3,3,3], "observations": ["R001"]},
    {"expert_id": "HR_EXPERT", "criterion_scores": [3,3,3,3,3]},
    {"expert_id": "INITIAL_INTERVIEWER", "criterion_scores": [3,3,3,3,3]},
    {"expert_id": "HIRING_MANAGER", "criterion_scores": [3,3,3,3,3]},
    {"expert_id": "COMPANY_EXECUTIVE", "criterion_scores": [3,3,3,3,3]}
  ],
  "job_requirements": [],
  "requirement_alignment": [],
  "missing_evidence_items": [],
  "consolidated_findings": [
    {"finding_id": "F001", "type": "evidence_gap", "priority": "P1", "expert_ids": ["AI_SCREENING_EXPERT"], "jd_requirement_ids": ["J001"]}
  ],
  "candidate_questions": [
    {"question_id": "Q001", "related_finding_ids": ["F001"]}
  ],
  "revision_operations": [
    {"revision_id": "E001", "operation": "replace", "target_source_id": "R001", "target_text_head": "",
     "replacement_text": "Backend engineer with six years of experience building payment and checkout platforms for high-traffic marketplaces.",
     "finding_ids": ["F001"], "placeholder_tokens": [], "application_status": "ready_to_apply", "application_order": 1}
  ],
  "keyword_plan": {"terms_to_add_or_strengthen": [], "terms_not_to_claim_without_evidence": []},
  "structure_recommendations": {},
  "do_not_change": [],
  "scorecard": {"primary_projection_revision_ids": ["E001"], "dimensions": [
    {"dimension_id": "JOB_ALIGNMENT", "original_score": 60, "projected_score": 70},
    {"dimension_id": "EVIDENCE_AND_CREDIBILITY", "original_score": 60, "projected_score": 70},
    {"dimension_id": "ACHIEVEMENT_AND_BUSINESS_IMPACT", "original_score": 60, "projected_score": 70},
    {"dimension_id": "SCREENING_READINESS", "original_score": 60, "projected_score": 70},
    {"dimension_id": "CLARITY_AND_POSITIONING", "original_score": 60, "projected_score": 70}
  ]},
  "synthesis": {},
  "limitations": []
}`

// 合法 P2（英文简历；无占位符/Markdown；header.name 与 profile 一致）。
const v71P2JSON = `{
  "schema_version": "4.3",
  "status": "done",
  "resume": {
    "header": {"name": "Alex Chen", "headline": {"text": "Backend Engineer"}, "contacts": [], "links": []},
    "sections": [
      {"id": "summary", "type": "paragraphs", "title": "Summary", "items": [
        {"text": "Backend engineer with six years of experience building payment and checkout platforms for high-traffic marketplaces."}
      ]},
      {"id": "experience", "type": "experience", "title": "Experience", "entries": [
        {"organization": "Northwind Commerce", "role": "Senior Backend Engineer", "period": "2021 - Present",
         "summary": [], "bullets": [{"text": "Rebuilt the checkout service in Go, cutting p99 latency by 40 percent."}]}
      ]},
      {"id": "education", "type": "education", "title": "Education", "entries": [
        {"institution": "State University", "credential": "B.S. Computer Science", "period": "2015 - 2019", "details": []}
      ]},
      {"id": "skills", "type": "skills", "title": "Skills", "groups": [
        {"label": "", "items": [{"text": "Go"}, {"text": "PostgreSQL"}, {"text": "Kafka"}]}
      ]}
    ]
  },
  "applied_operations": [{"revision_id": "E001", "outcome": "applied"}],
  "dropped_units": []
}`

const v71VariantJSON = `{
  "schema_version": "4.3",
  "resume": {
    "header": {"name": "Alex Chen", "headline": {"text": "Backend Engineer"}, "contacts": [], "links": []},
    "sections": [
      {"id": "summary", "type": "paragraphs", "title": "Summary", "items": [
        {"text": "Backend engineer focused on payment platforms and reliable checkout services."}
      ]},
      {"id": "experience", "type": "experience", "title": "Experience", "entries": [
        {"organization": "Northwind Commerce", "role": "Senior Backend Engineer", "period": "2021 - Present",
         "summary": [], "bullets": [{"text": "Rebuilt checkout services in Go for high-traffic marketplaces."}]}
      ]}
    ]
  },
  "change_log": ["aligned summary to the job description"],
  "keyword_coverage": {"Go": true},
  "unapproved_changes": [],
  "warnings": []
}`

const v71DirectionJSON = `{"directions": [
  {"title": "Payments Platform Engineer", "reason": "checkout depth"},
  {"title": "Backend Engineer", "reason": "core services"}
]}`

const v71OrganizeJSON = `{
  "fit_summary": {"overall": "strong", "gaps": []},
  "materials": [
    {"brag_id": "we_v71_1", "section": "experience", "strength": "high",
     "bullet": "Rebuilt the checkout flow, cutting p99 latency by 40 percent.",
     "why_fit": "Shows checkout platform ownership with measurable latency impact.",
     "missing_facts": []}
  ],
  "not_recommended": []
}`

// 真实可解析的英文简历（≥6 行、无多栏/乱序特征，TextQualityIssue 应放行）。
const v71ResumeText = `Alex Chen
Backend Engineer
alex.chen@example.com | San Francisco, CA

# Summary
Backend engineer with six years of experience building payment and checkout platforms for high-traffic marketplaces.
- Reduced checkout p99 latency from 800ms to 300ms by rewriting the pricing service in Go.
- Led four engineers to migrate the order pipeline to an event-driven architecture.

# Experience
Senior Backend Engineer · Northwind Commerce · 2021 - Present
- Rebuilt the checkout service, cutting p99 latency by 40 percent and reducing error rates.
- Designed an inventory reservation system handling 50,000 orders per day.

Software Engineer · Blue Harbor Labs · 2019 - 2021
- Implemented a real-time pricing pipeline that processed two million events per day.

# Education
B.S. Computer Science · State University · 2015 - 2019

# Skills
Go · Python · PostgreSQL · Kafka · Kubernetes`

/* ---------- 测试脚手架 ---------- */

func testV71Server(t *testing.T) (*Server, *sql.DB, *v71FakeLLM) {
	t.Helper()
	s, db := testServer(t) // 临时 config 副本 + 临时 SQLite + configcatalog.Seed
	fake := &v71FakeLLM{
		fail: map[string]error{}, calls: map[string]int{},
		p1: v71P1JSON, p2: v71P2JSON, organize: v71OrganizeJSON,
		variant: v71VariantJSON, direction: v71DirectionJSON,
	}
	s.Accounts = account.New(db)
	s.Resume = resume.New(db, nil, s.Cfg, t.TempDir())
	s.Resume.Ent = s.Entitlements
	s.Resume.LLM = fake
	// 生产同款钩子（router.go）：resume 域事件写 fact_event。
	s.Resume.Emit = func(name, accountID string, props map[string]any) {
		_ = analytics.Record(db, accountID, "", name, props, time.Now())
	}
	s.AdminToken = "v71-admin-token"
	s.mux = http.NewServeMux()
	s.routesResumeV71()
	s.routesResumeV71More()
	s.routesMerge()
	s.routesBragOrganize()
	s.mux.HandleFunc("POST /api/events", s.requireAuth(s.handleEventsBatch)) // 客户端上报通道（app_open 等）
	s.mux.HandleFunc("GET /admin/data", s.handleDataPage)                    // Admin 漏斗页（验证按 ord 展示）
	return s, db, fake
}

// v71JSON 发 JSON 请求；返回状态码 + 解析后的 body（非 JSON 时为 nil）。
func v71JSON(t *testing.T, ts *httptest.Server, token, method, path string, body any) (int, map[string]any, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, ts.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if d, ok := m["data"].(map[string]any); ok { // 统一信封：成功 {"ok":true,"data":...}
		m = d
	}
	return resp.StatusCode, m, raw
}

func waitRowStatus(t *testing.T, db *sql.DB, table, id string) string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var st string
		if err := db.QueryRow(`SELECT status FROM `+table+` WHERE id=?`, id).Scan(&st); err == nil {
			if st == "done" || st == "failed" || st == "needs_attention" {
				return st
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待 %s(%s) 终态超时", table, id)
	return ""
}

// waitEvents 等待某事件达到期望行数（异步 goroutine 在状态翻 done 之后才写事件）。
func waitEvents(t *testing.T, db *sql.DB, name string, want int) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	last := -1
	for time.Now().Before(deadline) {
		var n int
		if err := db.QueryRow(`SELECT COUNT(*) FROM fact_event WHERE event_name=?`, name).Scan(&n); err == nil {
			last = n
			if n >= want {
				return n
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("事件 %s 行数 = %d，期望 ≥%d", name, last, want)
	return last
}

func eventProps(t *testing.T, db *sql.DB, name string) []map[string]any {
	t.Helper()
	rows, err := db.Query(`SELECT properties_json FROM fact_event WHERE event_name=? ORDER BY occurred_at, event_id`, name)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		m := map[string]any{}
		if json.Unmarshal([]byte(raw), &m) != nil {
			t.Fatalf("事件 %s 的 properties_json 非法：%q", name, raw)
		}
		out = append(out, m)
	}
	return out
}

func setQuota(t *testing.T, db *sql.DB, key string, n int) {
	t.Helper()
	b, _ := json.Marshal(n)
	res, err := db.Exec(`UPDATE config_items SET value_json=? WHERE key=?`, string(b), key)
	if err != nil {
		t.Fatal(err)
	}
	if k, _ := res.RowsAffected(); k == 0 {
		t.Fatalf("配额键 %s 不存在（configcatalog.Seed 未跑？）", key)
	}
}

func grantStandard(t *testing.T, db *sql.DB, accountID string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES(?,?, 'std_monthly','grant',1,'',?)`, "ent_"+accountID, accountID, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

/* ---------- 端到端 ---------- */

func TestV71AnalyticsHTTPChainAndFunnel(t *testing.T) {
	s, db, fake := testV71Server(t)
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	// 配额放宽（标准档；灰度 grants 不参与——用 std_monthly 普通权益，月配额读 quota.std.*）。
	for _, key := range []string{"quota.std.review_per_month", "quota.std.generate_per_month",
		"quota.std.organize_per_month", "quota.std.align_per_month", "quota.std.diag_per_month",
		"quota.std.direction_per_month"} {
		setQuota(t, db, key, 20)
	}

	accA, pairA, err := s.Accounts.LoginDevice("v71-device-a", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	grantStandard(t, db, accA.ID)
	tokA := pairA.AccessToken
	accB, pairB, err := s.Accounts.LoginDevice("v71-device-b", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	tokB := pairB.AccessToken
	_ = accB

	/* 1. snapshot（A） */
	code, body, raw := v71JSON(t, ts, tokA, http.MethodPost, "/api/resume/snapshots",
		map[string]any{"source": "paste", "text": v71ResumeText})
	if code != http.StatusOK {
		t.Fatalf("snapshot: %d %s", code, raw)
	}
	snapID := apiString(body["snapshot_id"])
	if snapID == "" {
		t.Fatalf("snapshot 响应缺 snapshot_id：%s", raw)
	}
	if got := waitEvents(t, db, "resume_snapshot_created", 1); got != 1 {
		t.Fatalf("resume_snapshot_created = %d", got)
	}
	sp := eventProps(t, db, "resume_snapshot_created")[0]
	if sp["source"] != "paste" || sp["units"] == nil || sp["cleaned_len"] == nil {
		t.Fatalf("snapshot 事件属性不完整：%v", sp)
	}

	// profile.name（P2 生成前置条件）
	if code, _, raw := v71JSON(t, ts, tokA, http.MethodPut, "/api/resume/profile",
		map[string]any{"name": "Alex Chen", "contacts": []any{}, "links": []any{}}); code != http.StatusOK {
		t.Fatalf("profile: %d %s", code, raw)
	}

	/* 2. review（A）→ review_started / review_completed */
	code, body, raw = v71JSON(t, ts, tokA, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "Backend Engineer",
			"jd_text": "We need a backend engineer for checkout services.", "report_language": "en"})
	if code != http.StatusAccepted {
		t.Fatalf("review: %d %s", code, raw)
	}
	reviewID := apiString(body["review_id"])
	if st := waitRowStatus(t, db, "review_runs", reviewID); st != "done" {
		t.Fatalf("review 状态 = %s", st)
	}
	waitEvents(t, db, "review_started", 1)
	waitEvents(t, db, "review_completed", 1)
	rc := eventProps(t, db, "review_completed")[0]
	if rc["findings"].(float64) < 1 || rc["ops"].(float64) < 1 || rc["duration_ms"] == nil {
		t.Fatalf("review_completed 属性异常：%v", rc)
	}
	if rc["jd_source"] != "provided" {
		t.Fatalf("review_completed.jd_source = %v，期望 provided", rc["jd_source"])
	}

	/* 3. report_viewed（首次读取；重复读取不重复计数） */
	if code, _, raw := v71JSON(t, ts, tokA, http.MethodGet, "/api/resume/reviews/"+reviewID, nil); code != http.StatusOK {
		t.Fatalf("report: %d %s", code, raw)
	}
	if code, _, raw := v71JSON(t, ts, tokA, http.MethodGet, "/api/resume/reviews/"+reviewID, nil); code != http.StatusOK {
		t.Fatalf("report 二次读取: %d %s", code, raw)
	}
	if got := waitEvents(t, db, "report_viewed", 1); got != 1 {
		t.Fatalf("重复读取后 report_viewed = %d，期望 1（幂等失效）", got)
	}
	rp := eventProps(t, db, "report_viewed")[0]
	if rp["review_id"] != reviewID || rp["tier"] != "standard" {
		t.Fatalf("report_viewed 属性异常：%v", rp)
	}

	/* 4. submit → confirmation_submitted */
	code, body, raw = v71JSON(t, ts, tokA, http.MethodPost, "/api/resume/reviews/"+reviewID+"/submit",
		map[string]any{"approved_revision_ids": []string{"E001"}, "confirmations": []any{}})
	if code != http.StatusOK {
		t.Fatalf("submit: %d %s", code, raw)
	}
	subID := apiString(body["submission_id"])
	waitEvents(t, db, "confirmation_submitted", 1)
	cf := eventProps(t, db, "confirmation_submitted")[0]
	if cf["approved_count"].(float64) != 1 || cf["review_id"] != reviewID {
		t.Fatalf("confirmation_submitted 属性异常：%v", cf)
	}

	/* 5. generate → resume_generated */
	code, body, raw = v71JSON(t, ts, tokA, http.MethodPost, "/api/resume/reviews/"+reviewID+"/generate",
		map[string]any{"submission_id": subID, "template_id": "ats_classic"})
	if code != http.StatusAccepted {
		t.Fatalf("generate: %d %s", code, raw)
	}
	rewriteID := apiString(body["rewrite_id"])
	if st := waitRowStatus(t, db, "rewrite_runs", rewriteID); st != "done" {
		t.Fatalf("rewrite 状态 = %s", st)
	}
	waitEvents(t, db, "resume_generated", 1)
	rg := eventProps(t, db, "resume_generated")[0]
	if rg["rewrite_id"] != rewriteID || rg["applied"].(float64) != 1 || rg["duration_ms"] == nil {
		t.Fatalf("resume_generated 属性异常：%v", rg)
	}
	histID := apiString(rg["history_id"])
	if histID == "" {
		t.Fatalf("resume_generated 缺 history_id：%v", rg)
	}

	/* 6. template 保存（同 rewrite+template 只记一次） */
	for i := 0; i < 2; i++ {
		if code, _, raw := v71JSON(t, ts, tokA, http.MethodPost, "/api/resume/rewrites/"+rewriteID+"/template",
			map[string]any{"template_id": "modern"}); code != http.StatusOK {
			t.Fatalf("template: %d %s", code, raw)
		}
	}
	if got := waitEvents(t, db, "template_selected", 1); got != 1 {
		t.Fatalf("template_selected = %d，期望 1（重复保存不刷）", got)
	}
	tsProps := eventProps(t, db, "template_selected")[0]
	// r45d：旧 id modern 原样保留（旧样式/旧契约）；埋点记实际使用的 id。
	if tsProps["template_id"] != "modern" {
		t.Fatalf("template_selected 属性异常：%v", tsProps)
	}

	/* 7. export（PDF）→ resume_exported */
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/resume/rewrites/"+rewriteID+"/export?format=pdf&template_id=modern", nil)
	req.Header.Set("Authorization", "Bearer "+tokA)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	pdf, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Fatalf("export: %d len=%d", resp.StatusCode, len(pdf))
	}
	waitEvents(t, db, "resume_exported", 1)
	ex := eventProps(t, db, "resume_exported")[0]
	if ex["format"] != "pdf" || ex["rewrite_id"] != rewriteID {
		t.Fatalf("resume_exported 属性异常：%v", ex)
	}

	/* 8. P2 失败 → resume_generation_failed（新 submission = 新版本） */
	code, body, raw = v71JSON(t, ts, tokA, http.MethodPost, "/api/resume/reviews/"+reviewID+"/submit",
		map[string]any{"approved_revision_ids": []string{"E001"}})
	if code != http.StatusOK {
		t.Fatalf("submit#2: %d %s", code, raw)
	}
	subID2 := apiString(body["submission_id"])
	fake.setFail("P2_REWRITE_EN", errors.New("p2 upstream timeout"))
	code, body, raw = v71JSON(t, ts, tokA, http.MethodPost, "/api/resume/reviews/"+reviewID+"/generate",
		map[string]any{"submission_id": subID2})
	if code != http.StatusAccepted {
		t.Fatalf("generate#2: %d %s", code, raw)
	}
	failRewrite := apiString(body["rewrite_id"])
	if st := waitRowStatus(t, db, "rewrite_runs", failRewrite); st != "failed" {
		t.Fatalf("失败用例 rewrite 状态 = %s", st)
	}
	waitEvents(t, db, "resume_generation_failed", 1)
	gf := eventProps(t, db, "resume_generation_failed")[0]
	if gf["error_code"] != "llm_error" {
		t.Fatalf("resume_generation_failed.error_code = %v，期望 llm_error", gf["error_code"])
	}
	fake.setFail("P2_REWRITE_EN", nil)

	/* 9. P1 失败 → review_failed */
	fake.setFail("P1_REVIEW_EN", errors.New("gateway timeout"))
	// r43b：同一份简历二次评审会先返回 requires_confirmation；这里显式确认（模拟客户端点「确认重新评审」）。
	code, body, raw = v71JSON(t, ts, tokA, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "Backend Engineer", "report_language": "en",
			"confirm_similar": true})
	if code != http.StatusAccepted {
		t.Fatalf("review#2: %d %s", code, raw)
	}
	failReview := apiString(body["review_id"])
	if st := waitRowStatus(t, db, "review_runs", failReview); st != "failed" {
		t.Fatalf("失败用例 review 状态 = %s", st)
	}
	waitEvents(t, db, "review_failed", 1)
	rf := eventProps(t, db, "review_failed")[0]
	if rf["error_code"] != "llm_error" || rf["kind"] != "full" {
		t.Fatalf("review_failed 属性异常：%v", rf)
	}
	fake.setFail("P1_REVIEW_EN", nil)

	/* 10. 体检 → review_completed + diagnostic_completed */
	code, body, raw = v71JSON(t, ts, tokA, http.MethodPost, "/api/resume/diagnostics",
		map[string]any{"snapshot_id": snapID, "target_role": "Backend Engineer", "report_language": "en"})
	if code != http.StatusAccepted {
		t.Fatalf("diagnostic: %d %s", code, raw)
	}
	diagID := apiString(body["diagnostic_id"])
	if st := waitRowStatus(t, db, "review_runs", diagID); st != "done" {
		t.Fatalf("diagnostic 状态 = %s", st)
	}
	waitEvents(t, db, "diagnostic_completed", 1)
	if code, _, raw := v71JSON(t, ts, tokA, http.MethodGet, "/api/resume/diagnostics/"+diagID, nil); code != http.StatusOK {
		t.Fatalf("diagnostic get: %d %s", code, raw)
	}
	if got := waitEvents(t, db, "report_viewed", 2); got != 2 {
		t.Fatalf("report_viewed = %d，期望 2（review + 体检各一次）", got)
	}

	/* 11. merge 创建 + 被评审采用 → merge_created / merge_confirmed */
	now := time.Now().UTC().Format(time.RFC3339)
	for i, txt := range []string{
		"Led the checkout platform rebuild for a high-traffic marketplace, cutting p99 latency by 40 percent.",
		"Designed an inventory reservation system that handled 50,000 orders per day.",
	} {
		if _, err := db.Exec(`INSERT INTO work_events(id,account_id,occurred_at,captured_at,transcript_text,tags,dedup_hash,status,origin,created_at)
			VALUES(?,?,?,?,?,?,?,'active','capture',?)`,
			fmt.Sprintf("we_v71_%d", i+1), accA.ID, now, now, txt, "[]", fmt.Sprintf("dedup_v71_%d", i+1), now); err != nil {
			t.Fatal(err)
		}
	}
	code, body, raw = v71JSON(t, ts, tokA, http.MethodPost, "/api/merge/sessions", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("merge create: %d %s", code, raw)
	}
	mergeSession := ""
	if ms, ok := body["merge_session"].(map[string]any); ok {
		mergeSession = apiString(ms["id"])
	}
	if mergeSession == "" {
		t.Fatalf("merge 响应缺 session id：%s", raw)
	}
	waitEvents(t, db, "merge_created", 1)
	mc := eventProps(t, db, "merge_created")[0]
	if mc["session_id"] != mergeSession || mc["captures"] == nil || mc["tokens"] == nil {
		t.Fatalf("merge_created 属性异常：%v", mc)
	}
	// r43b：同一份简历二次评审需确认相似（merge 场景同样走 confirm_similar）。
	code, body, raw = v71JSON(t, ts, tokA, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "Backend Engineer", "merge_session_id": mergeSession,
			"report_language": "en", "confirm_similar": true})
	if code != http.StatusAccepted {
		t.Fatalf("merge review: %d %s", code, raw)
	}
	mergeReview := apiString(body["review_id"])
	if st := waitRowStatus(t, db, "review_runs", mergeReview); st != "done" {
		t.Fatalf("merge review 状态 = %s", st)
	}
	waitEvents(t, db, "merge_confirmed", 1)
	mcf := eventProps(t, db, "merge_confirmed")[0]
	if mcf["session_id"] != mergeSession || mcf["review_id"] != mergeReview || mcf["captures"].(float64) < 1 {
		t.Fatalf("merge_confirmed 属性异常：%v", mcf)
	}

	/* 12. Brag 整理 → brag_organized（done + failed 两种 status） */
	code, body, raw = v71JSON(t, ts, tokA, http.MethodPost, "/api/brag/organize",
		map[string]any{"target_direction": "Backend Engineer"})
	if code != http.StatusOK {
		t.Fatalf("brag organize: %d %s", code, raw)
	}
	waitEvents(t, db, "brag_organized", 1)
	bo := eventProps(t, db, "brag_organized")[0]
	if bo["status"] != "done" || bo["materials"].(float64) != 1 || bo["run_id"] == "" {
		t.Fatalf("brag_organized(done) 属性异常：%v", bo)
	}
	fake.setFail("BRAG_ORGANIZE_EN", errors.New("organize upstream timeout"))
	if code, _, raw := v71JSON(t, ts, tokA, http.MethodPost, "/api/brag/organize",
		map[string]any{"target_direction": "Backend Engineer"}); code == http.StatusOK {
		t.Fatalf("brag organize 失败用例仍返回 200：%s", raw)
	}
	if got := waitEvents(t, db, "brag_organized", 2); got != 2 {
		t.Fatalf("brag_organized = %d，期望 2", got)
	}
	// 两条事件可能同秒写入，不能按行序取；按 status 找失败那条。
	var boFail map[string]any
	for _, p := range eventProps(t, db, "brag_organized") {
		if p["status"] == "failed" {
			boFail = p
		}
	}
	if boFail == nil || boFail["error_code"] != "llm_error" {
		t.Fatalf("brag_organized(failed) 属性异常：%v", boFail)
	}
	fake.setFail("BRAG_ORGANIZE_EN", nil)

	/* 13. 旧变体接口已下线（r119 / f9678fe 移除 POST /api/resume/variants）。
	   原 variant_created 断言随之删除，避免测试调用不存在的路由；岗位对齐能力现由
	   /api/resume/reviews 的 target_role 评审链路覆盖（本测试第 2 步起已验证）。 */

	/* 14. 方向探索 → direction_explored */
	code, body, raw = v71JSON(t, ts, tokA, http.MethodPost, "/api/directions/explore",
		map[string]any{"resume_text": v71ResumeText, "target_context": "payments platforms"})
	if code != http.StatusAccepted {
		t.Fatalf("direction: %d %s", code, raw)
	}
	directionID := apiString(body["direction_id"])
	if st := waitRowStatus(t, db, "direction_runs", directionID); st != "done" {
		t.Fatalf("direction 状态 = %s", st)
	}
	waitEvents(t, db, "direction_explored", 1)
	de := eventProps(t, db, "direction_explored")[0]
	if de["direction_id"] != directionID || de["cards"].(float64) != 2 {
		t.Fatalf("direction_explored 属性异常：%v", de)
	}

	/* 15. 账号 B：客户端事件（open/onboarding/paywall）+ 快照（验证漏斗跨账号去重） */
	code, _, raw = v71JSON(t, ts, tokB, http.MethodPost, "/api/events", map[string]any{
		"events": []any{
			map[string]any{"event_id": "evt_b_open", "event_name": "app_open", "platform": "ios"},
			map[string]any{"event_id": "evt_b_onboard", "event_name": "onboarding_completed", "mode": "professional"},
			map[string]any{"event_id": "evt_b_paywall", "event_name": "paywall_viewed", "properties": map[string]any{"reason": "export_gate"}},
		},
	})
	if code != http.StatusOK {
		t.Fatalf("client events: %d %s", code, raw)
	}
	if code, _, raw := v71JSON(t, ts, tokB, http.MethodPost, "/api/resume/snapshots",
		map[string]any{"source": "file", "text": v71ResumeText}); code != http.StatusOK {
		t.Fatalf("snapshot B: %d %s", code, raw)
	}

	/* 16. ETL（与 admin 手动重算同一函数）→ 固定 12 行 + 每步人数 */
	today := time.Now().UTC().Format("2006-01-02")
	counts, err := analytics.RunETL(db, today)
	if err != nil {
		t.Fatalf("RunETL: %v", err)
	}
	if counts["agg_funnel_daily"] != 12 {
		t.Fatalf("ETL 后 agg_funnel_daily = %d 行，期望 12", counts["agg_funnel_daily"])
	}
	got := map[string]int{}
	rows, err := db.Query(`SELECT step,users FROM agg_funnel_daily WHERE date=?`, today)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var step string
		var n int
		if err := rows.Scan(&step, &n); err != nil {
			t.Fatal(err)
		}
		got[step] = n
	}
	rows.Close()
	want := map[string]int{
		"open": 1, "onboarding": 1, "snapshot": 2,
		"review_started": 1, "review_completed": 1, "report_viewed": 1,
		"confirmation": 1, "template": 1, "generated": 1, "exported": 1,
		"paywall": 1, "purchase": 0,
	}
	for step, n := range want {
		if got[step] != n {
			t.Errorf("漏斗 %s = %d，期望 %d（12 步全量：%v）", step, got[step], n, got)
		}
	}
	// Admin 漏斗页：固定 12 行、按 ord 展示（无事件的步也显示 0）。
	areq, _ := http.NewRequest(http.MethodGet, ts.URL+"/admin/data?tab=funnel", nil)
	areq.Header.Set("Authorization", "Bearer "+s.AdminToken)
	aresp, err := http.DefaultClient.Do(areq)
	if err != nil {
		t.Fatal(err)
	}
	ahtml, _ := io.ReadAll(aresp.Body)
	aresp.Body.Close()
	if aresp.StatusCode != http.StatusOK {
		t.Fatalf("admin funnel 页: %d", aresp.StatusCode)
	}
	if !strings.Contains(string(ahtml), "<th>ord</th>") {
		t.Fatalf("admin 漏斗页缺 ord 列")
	}
	for _, st := range analytics.FunnelSteps {
		cell := fmt.Sprintf("<td>%d</td><td>%s <code>%s</code></td>", st.Ord, st.Label, st.Step)
		if !strings.Contains(string(ahtml), cell) {
			t.Errorf("admin 漏斗页缺第 %d 步（%s）固定行", st.Ord, st.Step)
		}
	}

	// ETL 幂等：重跑行数/计数不变。
	if _, err := analytics.RunETL(db, today); err != nil {
		t.Fatalf("RunETL 重跑: %v", err)
	}
	var after int
	_ = db.QueryRow(`SELECT COUNT(*) FROM agg_funnel_daily WHERE date=?`, today).Scan(&after)
	if after != 12 {
		t.Fatalf("重跑后 agg_funnel_daily = %d 行，期望 12", after)
	}

	/* 17. P0-2 红线：事件属性不得含简历正文/姓名/邮箱/电话 */
	rows, err = db.Query(`SELECT event_name, properties_json FROM fact_event WHERE properties_json<>'{}'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name, pj string
		if err := rows.Scan(&name, &pj); err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"alex.chen@example.com", "example.com", "@", "555 0123", "Alex Chen", "Northwind Commerce"} {
			if strings.Contains(pj, bad) {
				t.Errorf("事件 %s 属性含 PII/正文片段 %q：%s", name, bad, pj)
			}
		}
	}

	/* 18. 事件字典/白名单可查（admin 契约） */
	var dictN int
	_ = db.QueryRow(`SELECT COUNT(*) FROM event_dictionary`).Scan(&dictN)
	if dictN == 0 {
		t.Log("event_dictionary 未种（本测试不跑 admin 种子；由 admin2 单测覆盖）")
	}
}
