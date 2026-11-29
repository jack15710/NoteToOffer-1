package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"pivotpath/server/internal/llm"
)

type r52LangStub struct {
	slots   []string
	prompts []string
	p1      string
	p2      string
	parse   string
}

func (s *r52LangStub) CompleteText(_ context.Context, _, slot, _, user string, _ int, _ float64) (llm.Resp, error) {
	s.slots = append(s.slots, slot)
	s.prompts = append(s.prompts, user)
	switch {
	case strings.HasPrefix(slot, "P1_REVIEW"):
		return llm.Resp{Text: s.p1}, nil
	case strings.HasPrefix(slot, "P2_REWRITE"):
		return llm.Resp{Text: s.p2}, nil
	case strings.HasPrefix(slot, "RESUME_PARSE"):
		return llm.Resp{Text: s.parse}, nil
	}
	return llm.Resp{Text: "{}"}, nil
}

const r52ChineseResume = `陈晨
后端工程师
工作经历
某某公司 — 软件工程师
2022.06 — 至今
- 负责对账服务，日均处理 5 万条，失败率从 2% 降到 0.5%。
教育
某大学 — 计算机科学 本科
2018 — 2022
技能
Go, SQL`

const r52P1ZH = `{"schema_version":"4.3","input_status":{"jd_source":"provided"},"job_description_basis":{},"context":{"target_seniority":"mid"},"panel":[{"expert_id":"AI_SCREENING_EXPERT"},{"expert_id":"HR_EXPERT"},{"expert_id":"INITIAL_INTERVIEWER"},{"expert_id":"HIRING_MANAGER"},{"expert_id":"COMPANY_EXECUTIVE"}],"job_requirements":[],"requirement_alignment":[],"limitations":[],"expert_assessments":[{"expert_id":"AI_SCREENING_EXPERT","criterion_scores":[3,3,3,3,3],"observations":[]},{"expert_id":"HR_EXPERT","criterion_scores":[3,3,3,3,3],"observations":[]},{"expert_id":"INITIAL_INTERVIEWER","criterion_scores":[3,3,3,3,3],"observations":[]},{"expert_id":"HIRING_MANAGER","criterion_scores":[3,3,3,3,3],"observations":[]},{"expert_id":"COMPANY_EXECUTIVE","criterion_scores":[3,3,3,3,3],"observations":[]}],"consolidated_findings":[],"candidate_questions":[],"revision_operations":[{"revision_id":"E001","operation":"replace","target_source_id":"R002","target_text_head":"负责对账服务","replacement_text":"负责对账服务，日均处理 5 万条，失败率从 2% 降到 0.5%，并补充自动化校验。","finding_ids":[],"placeholder_tokens":[],"application_status":"ready_to_apply","application_order":1}],"keyword_plan":{"terms_to_add_or_strengthen":[],"terms_not_to_claim_without_evidence":[]},"structure_recommendations":{},"do_not_change":[],"scorecard":{"primary_projection_revision_ids":["E001"],"dimensions":[{"dimension_id":"JOB_ALIGNMENT","original_score":60,"projected_score":70},{"dimension_id":"EVIDENCE_AND_CREDIBILITY","original_score":60,"projected_score":70},{"dimension_id":"ACHIEVEMENT_AND_BUSINESS_IMPACT","original_score":60,"projected_score":70},{"dimension_id":"SCREENING_READINESS","original_score":60,"projected_score":70},{"dimension_id":"CLARITY_AND_POSITIONING","original_score":60,"projected_score":70}]},"interview_preparation":[],"synthesis":{},"limitations":[]}`

const r52P2ZH = `{"schema_version":"1.0","status":"ok","language":"zh","resume":{"header":{"name":"陈晨","headline":{"text":"后端工程师","src":[],"ops":[]},"contacts":[{"type":"email","value":"chen@example.com"}],"links":[]},"sections":[{"id":"experience","type":"experience","title":"工作经历","src":[],"entries":[{"organization":"某某公司","role":"软件工程师","period":"2022.06 — 至今","summary":[],"bullets":[{"text":"负责对账服务，日均处理 5 万条，失败率从 2% 降到 0.5%。","src":["R002"],"ops":["E001"]}]}]}]},"applied_operations":[{"revision_id":"E001","outcome":"applied","note":""}],"dropped_units":[],"polish_log":[],"changes_summary":[],"warnings":[]}`

const r52ParseZH = `{"schema_version":"us_resume_1.0","language":"zh","contact":{"full_name":"陈晨","name_en":"","headline":"后端工程师","email":"","phone":"","location":{"city":"","state":"","country":""},"links":[],"work_authorization":{"status":"unknown","requires_sponsorship":null,"note":""}},"sections":[{"type":"experience","heading":"工作经历","entries":[{"entry_key":"E1","company":"某某公司","title":"软件工程师","start":"2022-06","end":"present","current":true,"raw_dates":"2022.06 — 至今","bullets":[{"text":"负责对账服务，日均处理 5 万条，失败率从 2% 降到 0.5%。","metrics":[{"raw":"5 万","kind":"count"}],"skills":[]}],"tech":[]}]}],"warnings":[],"completeness":{"has_contact":true,"has_summary":false,"has_skills":false,"has_experience":true,"has_education":false,"bullet_count":1,"metric_count":1,"missing":["summary","skills","education"]}}`

func r52Setup(t *testing.T) (*Server, *r52LangStub, string, string, *httptest.Server, *sql.DB) {
	t.Helper()
	s, db, _ := testV71Server(t)
	stub := &r52LangStub{p1: r52P1ZH, p2: r52P2ZH, parse: r52ParseZH}
	s.Resume.LLM = stub
	s.routesResume() // /api/resume/parse（r43b 入口在旧注册表）
	setQuota(t, db, "quota.std.review_per_month", 20)
	setQuota(t, db, "quota.std.generate_per_month", 20)
	acc, pair, err := s.Accounts.LoginDevice("r52-device", "ios-test")
	if err != nil {
		t.Fatal(err)
	}
	grantStandard(t, db, acc.ID)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return s, stub, pair.AccessToken, acc.ID, ts, db
}

func TestLanguageContractAndInputRejection(t *testing.T) {
	_, stub, tok, _, ts, _ := r52Setup(t)
	code, body, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/snapshots",
		map[string]any{"text": r52ChineseResume, "source": "paste"})
	if code != http.StatusOK {
		t.Fatalf("snapshot: %d %s", code, raw)
	}
	snapID := apiString(body["snapshot_id"])
	// 中文文本 + resume_language=en → 422，不调 LLM。
	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "后端工程师", "jd_text": "负责后端服务开发与稳定性。",
			"report_language": "en", "resume_language": "en"})
	if code != http.StatusUnprocessableEntity || body["error_code"] != "RESUME_LANGUAGE_MISMATCH" {
		t.Fatalf("语言不匹配应 422: %d %s", code, raw)
	}
	if len(stub.slots) != 0 {
		t.Fatalf("语言不匹配不应调 LLM: %v", stub.slots)
	}
	// report != resume → 400。
	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "后端工程师", "jd_text": "负责后端服务开发与稳定性。",
			"report_language": "en", "resume_language": "zh"})
	if code != http.StatusBadRequest || body["error_code"] != "REPORT_LANGUAGE_MUST_MATCH_RESUME" {
		t.Fatalf("report/resume 不一致应 400: %d %s", code, raw)
	}
	if len(stub.slots) != 0 {
		t.Fatalf("report/resume 不一致不应调 LLM: %v", stub.slots)
	}
}

func TestChineseReviewUsesZHSlotsAndP2ZH(t *testing.T) {
	_, stub, tok, _, ts, db := r52Setup(t)
	code, body, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/snapshots",
		map[string]any{"text": r52ChineseResume, "source": "paste"})
	if code != http.StatusOK {
		t.Fatalf("snapshot: %d %s", code, raw)
	}
	snapID := apiString(body["snapshot_id"])
	if code, _, raw := v71JSON(t, ts, tok, http.MethodPut, "/api/resume/profile",
		map[string]any{"name": "陈晨"}); code != http.StatusOK {
		t.Fatalf("profile: %d %s", code, raw)
	}
	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews",
		map[string]any{"snapshot_id": snapID, "target_role": "后端工程师",
			"jd_text": "负责后端服务开发与稳定性。", "report_language": "zh", "resume_language": "zh"})
	if code != http.StatusAccepted {
		t.Fatalf("review: %d %s", code, raw)
	}
	revID := apiString(body["review_id"])
	if st := waitRowStatus(t, db, "review_runs", revID); st != "done" && st != "failed" {
		t.Fatalf("review status=%s", st)
	}
	foundP1ZH := false
	for _, sl := range stub.slots {
		if sl == "P1_REVIEW_ZH" {
			foundP1ZH = true
		}
	}
	if !foundP1ZH {
		t.Fatalf("zh review 未用 P1_REVIEW_ZH: %v", stub.slots)
	}
	for i, sl := range stub.slots {
		if sl == "P1_REVIEW_ZH" {
			if !strings.Contains(stub.prompts[i], "简体中文") || strings.Contains(stub.prompts[i], "Write ALL natural-language") {
				t.Fatalf("P1_ZH prompt 不是中文单语言: %s", stub.prompts[i][:200])
			}
		}
	}
	// P2 也必须走 ZH 槽位。
	if st := waitRowStatus(t, db, "review_runs", revID); st != "done" {
		t.Fatalf("review status=%s", st)
	}
	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews/"+revID+"/submit",
		map[string]any{"approved_revision_ids": []string{"E001"}, "confirmations": []any{}})
	if code != http.StatusOK {
		t.Fatalf("submit: %d %s", code, raw)
	}
	subID := apiString(body["submission_id"])
	code, body, raw = v71JSON(t, ts, tok, http.MethodPost, "/api/resume/reviews/"+revID+"/generate",
		map[string]any{"submission_id": subID, "template_id": "ats_classic"})
	if code != http.StatusAccepted {
		t.Fatalf("generate: %d %s", code, raw)
	}
	rwID := apiString(body["rewrite_id"])
	if st := waitRowStatus(t, db, "rewrite_runs", rwID); st != "done" && st != "failed" {
		t.Fatalf("rewrite status=%s", st)
	}
	foundP2ZH := false
	for _, sl := range stub.slots {
		if sl == "P2_REWRITE_ZH" {
			foundP2ZH = true
		}
	}
	if !foundP2ZH {
		t.Fatalf("zh 生成未用 P2_REWRITE_ZH: %v", stub.slots)
	}
}

func TestParseLanguageSelectsZHSlot(t *testing.T) {
	_, stub, tok, _, ts, _ := r52Setup(t)
	code, body, raw := v71JSON(t, ts, tok, http.MethodPost, "/api/resume/parse",
		map[string]any{"text": r52ChineseResume, "language": "zh", "source": "paste"})
	if code != http.StatusOK {
		t.Fatalf("parse: %d %s", code, raw)
	}
	if body["parse"] == nil {
		t.Fatalf("parse 响应缺 parse: %s", raw)
	}
	found := false
	for _, sl := range stub.slots {
		if sl == "RESUME_PARSE_ZH" {
			found = true
		}
	}
	if !found {
		t.Fatalf("zh parse 未用 RESUME_PARSE_ZH: %v", stub.slots)
	}
}
