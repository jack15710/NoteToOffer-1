package studentresume

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"strings"

	"pivotpath/server/internal/jsonout"
	"pivotpath/server/internal/resume"
)

type Review struct {
	ID             string
	AccountID      string
	SnapshotID     string
	TargetRole     string
	CompanyName    string
	JDText         string
	InputLanguage  string
	ReportLanguage string
	ResumeLanguage string
	Status         string
	P1Output       string
	ReportJSON     string
	ScoreJSON      string
	ValidationJSON string
	PromptVersion  string
	Error          string
	QuotaCounted   int
	CreatedAt      string
	CompletedAt    string
}

func (s *Service) CreateReview(accountID, snapshotID, targetRole, company, jd, inputLanguage string, langs ...string) (*Review, error) {
	if err := s.ensureReady(); err != nil {
		return nil, err
	}
	sn, serr := s.GetSnapshot(accountID, snapshotID)
	if serr != nil {
		return nil, serr
	}
	if strings.TrimSpace(targetRole) == "" {
		return nil, errf("VALIDATION_FAILED", "target_role 必填")
	}
	// r52a：报告/简历同语言；调模型前拦截语言不匹配。
	reportArg, resumeArg := "", ""
	if len(langs) > 0 {
		reportArg = langs[0]
	}
	if len(langs) > 1 {
		resumeArg = langs[1]
	}
	reportLanguage, resumeLanguage, _, lerr := resume.ValidateLanguageContract(reportArg, resumeArg, inputLanguage)
	if lerr != nil {
		return nil, lerr
	}
	if err := resume.ValidateInputLanguage(sn.CleanedText, resumeLanguage); err != nil {
		return nil, err
	}
	if err := s.consume(accountID, "student_review", ""); err != nil {
		return nil, err
	}
	id := newID("srv_")
	inputLanguage = normalizeInputLanguage(inputLanguage)
	r := &Review{ID: id, AccountID: accountID, SnapshotID: snapshotID, TargetRole: strings.TrimSpace(targetRole),
		CompanyName: strings.TrimSpace(company), JDText: strings.TrimSpace(jd), InputLanguage: inputLanguage,
		ReportLanguage: reportLanguage, ResumeLanguage: resumeLanguage,
		Status: "queued", QuotaCounted: 1, CreatedAt: nowISO()}
	_, err := s.DB.Exec(`INSERT INTO student_review_runs
		(id,account_id,snapshot_id,target_role,company_name,jd_text,input_language,report_language,resume_language,status,quota_counted,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, r.ID, r.AccountID, r.SnapshotID, r.TargetRole, r.CompanyName, r.JDText, r.InputLanguage,
		r.ReportLanguage, r.ResumeLanguage, r.Status, 1, r.CreatedAt)
	if err != nil {
		s.refund(accountID, "student_review")
		return nil, err
	}
	if s.Async {
		go s.RunReview(r.ID)
	}
	return r, nil
}

func (s *Service) GetReview(accountID, id string) (*Review, error) {
	var r Review
	err := s.DB.QueryRow(`SELECT id,account_id,snapshot_id,target_role,company_name,jd_text,input_language,
		COALESCE(report_language,'en'),COALESCE(resume_language,'en'),status,p1_output,report_json,
		score_json,validation_json,prompt_version,error,quota_counted,created_at,completed_at
		FROM student_review_runs WHERE id=? AND account_id=?`, id, accountID).
		Scan(&r.ID, &r.AccountID, &r.SnapshotID, &r.TargetRole, &r.CompanyName, &r.JDText, &r.InputLanguage,
			&r.ReportLanguage, &r.ResumeLanguage, &r.Status, &r.P1Output,
			&r.ReportJSON, &r.ScoreJSON, &r.ValidationJSON, &r.PromptVersion, &r.Error, &r.QuotaCounted, &r.CreatedAt, &r.CompletedAt)
	if err == sql.ErrNoRows {
		return nil, errf("NOT_FOUND", "学生评审不存在")
	}
	return &r, err
}

func (s *Service) RunReview(id string) {
	r, err := s.getReviewByID(id)
	if err != nil {
		return
	}
	_, _ = s.DB.Exec(`UPDATE student_review_runs SET status='running' WHERE id=?`, id)
	fail := func(msg string) {
		_, _ = s.DB.Exec(`UPDATE student_review_runs SET status='failed',error=?,completed_at=? WHERE id=?`, msg, nowISO(), id)
		if r.QuotaCounted == 1 {
			s.refund(r.AccountID, "student_review")
		}
	}
	sn, err := s.GetSnapshot(r.AccountID, r.SnapshotID)
	if err != nil {
		fail("snapshot unavailable")
		return
	}
	// r63：学生线中文槽位（P1_STUDENT_ZH）；缺失时函数内部回退专业线 P1_REVIEW_ZH。
	p1Slot := ReviewSlotForLanguage(r.ResumeLanguage)
	body, ver := ActiveBody(s.DB, p1Slot)
	_, reportCode, reportLabel, rules := studentLanguageVars(r.ReportLanguage)
	_, resumeCode, resumeLabel, _ := studentLanguageVars(r.ResumeLanguage)
	prompt := fillPrompt(body, map[string]string{
		"CANDIDATE_RESUME_UNITS": resumeUnitsText(sn.Units), "PREPROCESSING_NOTES": strings.Join(sn.PreprocessingNotes, "; "),
		"JOB_DESCRIPTION": r.JDText, "COMPANY_NAME": r.CompanyName, "JOB_TITLE": r.TargetRole,
		"OPTIONAL_CANDIDATE_CONTEXT": "", "OPTIONAL_VERIFIED_COMPANY_INFORMATION": "", "EXTERNAL_RESEARCH_AUTHORIZATION": "NO",
		"REPORT_LANGUAGE": reportLabel, "REPORT_LANGUAGE_CODE": reportCode, "RESUME_LANGUAGE": resumeLabel,
		"REPORT_LANGUAGE_RULES":       rules,
		"REPORT_LANGUAGE_CODE_RESUME": resumeCode,
	})
	// 流式纪律（用户拍板）：学生 P1 不设总超时，只按 LLM 层断流 60s 判定。
	ctx := context.Background()
	resp, err := s.LLM.CompleteText(ctx, r.AccountID, p1Slot, "", prompt, 16000, 0.2)
	if err != nil {
		fail("llm: " + err.Error())
		return
	}
	// r61：统一解析梯子（结构修复 / 宽容解析 / 必需字段提取），能修就不重发。
	raw, jrep, jerr := jsonout.Parse(resp.Text, []string{"revision_operations", "panel", "synthesis"})
	if jerr != nil {
		fail("P1 JSON invalid: " + jerr.Error())
		return
	}
	if jrep.Repaired {
		log.Printf("[studentresume] P1 json repaired level=%s note=%s missing=%v", jrep.Level, jrep.Note, jrep.Missing)
	}
	if _, ok := raw["revision_operations"].([]any); !ok {
		fail("P1 missing revision_operations")
		return
	}
	report := jsonText(raw)
	score := jsonText(raw["scorecard"])
	validation := jsonText(map[string]any{"warnings": []string{}, "schema_version": raw["schema_version"]})
	_, err = s.DB.Exec(`UPDATE student_review_runs SET status='done',p1_output=?,report_json=?,score_json=?,validation_json=?,
		prompt_version=?,completed_at=? WHERE id=?`, resp.Text, report, score, validation, ver, nowISO(), id)
	if err != nil {
		fail("write failed: " + err.Error())
		return
	}
	_, _ = s.DB.Exec(`INSERT INTO student_review_assets(id,account_id,review_id,findings_json,risks_json,panel_json,score_json,source,created_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, newID("sra_"), r.AccountID, id, jsonText(raw["findings"]), jsonText(raw["risks"]),
		jsonText(raw["panel"]), score, "student_review", nowISO())
}

func (s *Service) getReviewByID(id string) (*Review, error) {
	var r Review
	err := s.DB.QueryRow(`SELECT id,account_id,snapshot_id,target_role,company_name,jd_text,input_language,
		COALESCE(report_language,'en'),COALESCE(resume_language,'en'),status,p1_output,report_json,
		score_json,validation_json,prompt_version,error,quota_counted,created_at,completed_at
		FROM student_review_runs WHERE id=?`, id).
		Scan(&r.ID, &r.AccountID, &r.SnapshotID, &r.TargetRole, &r.CompanyName, &r.JDText, &r.InputLanguage,
			&r.ReportLanguage, &r.ResumeLanguage, &r.Status, &r.P1Output,
			&r.ReportJSON, &r.ScoreJSON, &r.ValidationJSON, &r.PromptVersion, &r.Error, &r.QuotaCounted, &r.CreatedAt, &r.CompletedAt)
	return &r, err
}

func (s *Service) ReviewPublic(accountID, id string) (map[string]any, error) {
	r, err := s.GetReview(accountID, id)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"review_id": r.ID, "status": r.Status, "target_role": r.TargetRole,
		"company_name": r.CompanyName, "prompt_version": r.PromptVersion, "error": r.Error, "created_at": r.CreatedAt, "completed_at": r.CompletedAt,
		"input_language": r.InputLanguage, "report_language": studentLangOr(r.ReportLanguage), "resume_language": studentLangOr(r.ResumeLanguage)}
	if strings.TrimSpace(r.P1Output) == "" {
		return out, nil
	}
	var raw map[string]any
	if json.Unmarshal([]byte(r.P1Output), &raw) == nil {
		// 标准 P1 schema 使用 consolidated_findings / candidate_questions；学生线沿用同一 schema，
		// 这里做兼容映射，避免真实 P1 已产出但 UI 的 findings/questions 为空。
		if raw["findings"] == nil {
			raw["findings"] = raw["consolidated_findings"]
		}
		if raw["questions"] == nil {
			raw["questions"] = raw["candidate_questions"]
		}
		for _, k := range []string{"findings", "questions", "revision_operations", "scorecard", "panel", "expert_assessments", "synthesis", "keyword_plan", "limitations"} {
			if v, ok := raw[k]; ok {
				out[k] = v
			}
		}
		out["operations"] = raw["revision_operations"]
		// 明确空值契约，UI 可隐藏；不要伪造中文报告。
		if out["findings"] == nil {
			out["findings"] = []any{}
		}
		if out["questions"] == nil {
			out["questions"] = []any{}
		}
		if out["operations"] == nil {
			out["operations"] = []any{}
		}
		if out["scorecard"] == nil {
			out["scorecard"] = map[string]any{}
		}
		if out["panel"] == nil {
			out["panel"] = []any{}
		}
		if out["expert_assessments"] == nil {
			out["expert_assessments"] = []any{}
		}
		if out["synthesis"] == nil {
			out["synthesis"] = map[string]any{}
		}
		if out["keyword_plan"] == nil {
			out["keyword_plan"] = map[string]any{}
		}
		if out["limitations"] == nil {
			out["limitations"] = []any{}
		}
		out["schema_version"] = raw["schema_version"]
	}
	return out, nil
}

func (s *Service) Submit(accountID, reviewID string, approved []string, answers []map[string]any, userText map[string]string) (string, error) {
	r, err := s.GetReview(accountID, reviewID)
	if err != nil {
		return "", err
	}
	if r.Status != "done" {
		return "", errf("CONFLICT", "学生评审未完成")
	}
	if len(approved) == 0 {
		return "", errf("VALIDATION_FAILED", "approved_revision_ids 不能为空")
	}
	var raw map[string]any
	if json.Unmarshal([]byte(r.P1Output), &raw) != nil {
		return "", errf("INTERNAL", "P1 输出不可读")
	}
	ops, _ := raw["revision_operations"].([]any)
	known := map[string]bool{}
	for _, o := range ops {
		if m, ok := o.(map[string]any); ok {
			known[strings.TrimSpace(asString(m["revision_id"]))] = true
		}
	}
	for _, id := range approved {
		if !known[id] {
			return "", errf("VALIDATION_FAILED", "未知 revision: "+id)
		}
	}
	if answers == nil {
		answers = []map[string]any{}
	}
	if userText == nil {
		userText = map[string]string{}
	}
	id := newID("srsb_")
	_, err = s.DB.Exec(`INSERT INTO student_review_submissions(id,review_id,approved_json,answers_json,user_text_json,created_at)
		VALUES(?,?,?,?,?,?)`, id, reviewID, jsonText(approved), jsonText(answers), jsonText(userText), nowISO())
	return id, err
}

func (s *Service) GetSubmission(accountID, id string) (reviewID string, approved []string, answers []map[string]any, userText map[string]string, err error) {
	var aj, ans, ut string
	err = s.DB.QueryRow(`SELECT review_id,approved_json,answers_json,user_text_json FROM student_review_submissions
		WHERE id=? AND review_id IN (SELECT id FROM student_review_runs WHERE account_id=?)`, id, accountID).Scan(&reviewID, &aj, &ans, &ut)
	if err != nil {
		return "", nil, nil, nil, errf("NOT_FOUND", "学生 submission 不存在")
	}
	_ = json.Unmarshal([]byte(aj), &approved)
	_ = json.Unmarshal([]byte(ans), &answers)
	_ = json.Unmarshal([]byte(ut), &userText)
	if userText == nil {
		userText = map[string]string{}
	}
	return
}

func resumeUnitsText(units []resume.Unit) string {
	var b strings.Builder
	for _, u := range units {
		b.WriteString("[" + u.ID + "] " + u.Text + "\n")
	}
	return b.String()
}

func asString(v any) string { s, _ := v.(string); return s }

func fillPrompt(body string, vars map[string]string) string {
	for k, v := range vars {
		body = strings.ReplaceAll(body, "{{"+k+"}}", v)
	}
	return body
}

// studentLangOr 空值回退 en（旧行）。
func studentLangOr(s string) string {
	if strings.EqualFold(strings.TrimSpace(s), "zh") {
		return "zh"
	}
	return "en"
}

// studentLanguageVars 报告语言 → prompt 变量（label/code/rules）。
func studentLanguageVars(lang string) (langCode, code, label, rules string) {
	if studentLangOr(lang) == "zh" {
		return "zh", "zh", "Chinese", "Use Chinese for all natural-language report values; keep JSON keys and enum values in English."
	}
	return "en", "en", "English", "Use English for report; keep JSON keys/enums in English."
}

func normalizeInputLanguage(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "zh" || s == "zh-cn" || s == "chinese" {
		return "zh"
	}
	return "en"
}
