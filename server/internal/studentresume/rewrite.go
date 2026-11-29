package studentresume

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"strings"

	"pivotpath/server/internal/jsonout"
	"pivotpath/server/internal/resume"
	"pivotpath/server/internal/resumeexport"
)

type Rewrite struct {
	ID            string
	AccountID     string
	ReviewID      string
	SubmissionID  string
	TemplateID    string
	Status        string
	P2Output      string
	NewHistoryID  string
	AppliedCount  int
	SkippedCount  int
	PromptVersion string
	Error         string
	QuotaCounted  int
	CreatedAt     string
	CompletedAt   string
}

func (s *Service) Generate(accountID, reviewID, submissionID, templateID string) (*Rewrite, error) {
	if err := s.ensureReady(); err != nil {
		return nil, err
	}
	r, err := s.GetReview(accountID, reviewID)
	if err != nil {
		return nil, err
	}
	if r.Status != "done" {
		return nil, errf("CONFLICT", "学生评审未完成")
	}
	subReview, approved, _, _, err := s.GetSubmission(accountID, submissionID)
	if err != nil {
		return nil, err
	}
	if subReview != reviewID || len(approved) == 0 {
		return nil, errf("VALIDATION_FAILED", "submission 不属于该评审或没有确认项")
	}
	if err := s.consume(accountID, "student_generate", ""); err != nil {
		return nil, err
	}
	id := newID("srw_")
	if strings.TrimSpace(templateID) == "" {
		templateID = "ats_classic"
	}
	w := &Rewrite{ID: id, AccountID: accountID, ReviewID: reviewID, SubmissionID: submissionID,
		TemplateID: templateID, Status: "queued", QuotaCounted: 1, CreatedAt: nowISO()}
	_, err = s.DB.Exec(`INSERT INTO student_rewrite_runs
		(id,account_id,review_id,submission_id,template_id,status,quota_counted,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, w.ID, w.AccountID, w.ReviewID, w.SubmissionID, w.TemplateID, w.Status, 1, w.CreatedAt)
	if err != nil {
		s.refund(accountID, "student_generate")
		return nil, err
	}
	if s.Async {
		go s.RunRewrite(w.ID)
	}
	return w, nil
}

func (s *Service) GetRewrite(accountID, id string) (*Rewrite, error) {
	var w Rewrite
	err := s.DB.QueryRow(`SELECT id,account_id,review_id,submission_id,template_id,status,p2_output_json,new_history_id,
		applied_count,skipped_count,prompt_version,error,quota_counted,created_at,completed_at
		FROM student_rewrite_runs WHERE id=? AND account_id=?`, id, accountID).
		Scan(&w.ID, &w.AccountID, &w.ReviewID, &w.SubmissionID, &w.TemplateID, &w.Status, &w.P2Output, &w.NewHistoryID,
			&w.AppliedCount, &w.SkippedCount, &w.PromptVersion, &w.Error, &w.QuotaCounted, &w.CreatedAt, &w.CompletedAt)
	if err == sql.ErrNoRows {
		return nil, errf("NOT_FOUND", "学生重写不存在")
	}
	return &w, err
}

func (s *Service) getRewriteByID(id string) (*Rewrite, error) {
	var acc string
	if err := s.DB.QueryRow(`SELECT account_id FROM student_rewrite_runs WHERE id=?`, id).Scan(&acc); err != nil {
		return nil, err
	}
	return s.GetRewrite(acc, id)
}

func (s *Service) RunRewrite(id string) {
	w, err := s.getRewriteByID(id)
	if err != nil {
		return
	}
	_, _ = s.DB.Exec(`UPDATE student_rewrite_runs SET status='running' WHERE id=?`, id)
	fail := func(msg string) {
		_, _ = s.DB.Exec(`UPDATE student_rewrite_runs SET status='failed',error=?,completed_at=? WHERE id=?`, msg, nowISO(), id)
		if w.QuotaCounted == 1 {
			s.refund(w.AccountID, "student_generate")
		}
	}
	r, err := s.GetReview(w.AccountID, w.ReviewID)
	if err != nil || r.Status != "done" {
		fail("review unavailable")
		return
	}
	_, approved, answers, userText, err := s.GetSubmission(w.AccountID, w.SubmissionID)
	if err != nil || len(approved) == 0 {
		fail("submission unavailable")
		return
	}
	sn, err := s.GetSnapshot(w.AccountID, r.SnapshotID)
	if err != nil {
		fail("snapshot unavailable")
		return
	}
	var p1 map[string]any
	_ = json.Unmarshal([]byte(r.P1Output), &p1)
	ops := []any{}
	if arr, ok := p1["revision_operations"].([]any); ok {
		byID := map[string]any{}
		for _, o := range arr {
			if m, ok := o.(map[string]any); ok {
				byID[asString(m["revision_id"])] = m
			}
		}
		for _, id := range approved {
			if o, ok := byID[id]; ok {
				ops = append(ops, o)
			}
		}
	}
	// r63：按 review 记录的简历语言选学生线 P2；旧行 resume_language 可能缺省 en，
	// 用成品正文 CJK 占比兜底（与 r52a 之前的行为一致）。缺失时函数内部回退专业线。
	p2Lang := r.ResumeLanguage
	if resume.CJKRatio(sn.CleanedText) > 0.30 {
		p2Lang = "zh"
	}
	p2Slot := RewriteSlotForLanguage(p2Lang)
	body, ver := ActiveBody(s.DB, p2Slot)
	target := map[string]any{"target_role": r.TargetRole, "company": r.CompanyName, "jd": r.JDText,
		"language": studentLangOr(r.ResumeLanguage)}
	prompt := fillPrompt(body, map[string]string{
		"PROFILE": jsonText(sn.Profile), "TARGET": jsonText(target), "RESUME_UNITS": resumeUnitsText(sn.Units),
		"APPROVED_OPERATIONS": jsonText(ops), "CANDIDATE_ANSWERS": jsonText(answers),
		"DO_NOT_CHANGE": "[]", "TERMS_NOT_TO_CLAIM": "[]", "KEYWORD_GUIDANCE": "[]",
		"STRUCTURE_GUIDANCE": `{"education_first":true}`, "EMPHASIS_HINTS": jsonText(userText),
	})
	// 流式纪律（用户拍板）：学生 P2 不设总超时，只按 LLM 层断流 60s 判定。
	ctx := context.Background()
	resp, err := s.LLM.CompleteText(ctx, w.AccountID, p2Slot, "", prompt, 12000, 0.2)
	if err != nil {
		fail("llm: " + err.Error())
		return
	}
	// r61：统一解析梯子（能修就不重发）。
	raw, jrep, jerr := jsonout.Parse(resp.Text, []string{"resume"})
	if jerr != nil {
		fail("P2 JSON invalid: " + jerr.Error())
		return
	}
	if jrep.Repaired {
		log.Printf("[studentresume] P2 json repaired level=%s note=%s missing=%v", jrep.Level, jrep.Note, jrep.Missing)
	}
	if raw["resume"] == nil {
		fail("P2 missing resume object")
		return
	}
	full := renderStudentResume(raw)
	histID := newID("srh_")
	_, err = s.DB.Exec(`INSERT INTO student_resume_history
		(id,account_id,source,parent_id,full_text,resume_json,text_hash,template_id,review_id,rewrite_id,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, histID, w.AccountID, "review_rewrite", "", full, jsonText(raw["resume"]), hashText(full), w.TemplateID,
		w.ReviewID, w.ID, nowISO())
	if err != nil {
		fail("history write failed: " + err.Error())
		return
	}
	applied := len(ops)
	_, err = s.DB.Exec(`UPDATE student_rewrite_runs SET status='done',p2_output_json=?,validation_json=?,new_history_id=?,
		applied_count=?,skipped_count=?,prompt_version=?,completed_at=? WHERE id=?`,
		resp.Text, jsonText(map[string]any{"warnings": []string{}, "resume_language": studentLangOr(r.ResumeLanguage)}), histID, applied, 0, ver, nowISO(), w.ID)
	if err != nil {
		fail("rewrite update failed: " + err.Error())
		return
	}
	_, _ = s.DB.Exec(`UPDATE student_review_assets SET history_id=? WHERE review_id=? AND history_id=''`, histID, w.ReviewID)
}

func (s *Service) RewritePublic(accountID, id string) (map[string]any, error) {
	w, err := s.GetRewrite(accountID, id)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"rewrite_id": w.ID, "status": w.Status, "template_id": w.TemplateID, "new_history_id": w.NewHistoryID,
		"applied_count": w.AppliedCount, "skipped_count": w.SkippedCount, "prompt_version": w.PromptVersion, "error": w.Error,
		"quota_counted": w.QuotaCounted == 1, "created_at": w.CreatedAt, "completed_at": w.CompletedAt}
	if w.P2Output != "" {
		var raw map[string]any
		if json.Unmarshal([]byte(w.P2Output), &raw) == nil {
			out["resume"] = raw["resume"]
			out["warnings"] = raw["warnings"]
			out["full_text"] = renderStudentResume(raw)
		}
	}
	return out, nil
}

func (s *Service) SetTemplate(accountID, rewriteID, templateID string) error {
	if strings.TrimSpace(templateID) == "" {
		templateID = "ats_classic"
	}
	res, err := s.DB.Exec(`UPDATE student_rewrite_runs SET template_id=? WHERE id=? AND account_id=?`, templateID, rewriteID, accountID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return errf("NOT_FOUND", "学生重写不存在")
	}
	_, _ = s.DB.Exec(`UPDATE student_resume_history SET template_id=? WHERE rewrite_id=? AND account_id=?`, templateID, rewriteID, accountID)
	return nil
}

type HistoryRow struct {
	ID         string `json:"history_id"`
	Source     string `json:"source"`
	TemplateID string `json:"template_id"`
	TextHash   string `json:"text_hash"`
	CreatedAt  string `json:"created_at"`
	FullText   string `json:"full_text,omitempty"`
	ResumeJSON string `json:"-"`
}

func (s *Service) History(accountID string) ([]HistoryRow, error) {
	rows, err := s.DB.Query(`SELECT id,source,template_id,text_hash,created_at,full_text,resume_json FROM student_resume_history
		WHERE account_id=? ORDER BY created_at DESC`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HistoryRow{}
	for rows.Next() {
		var h HistoryRow
		if rows.Scan(&h.ID, &h.Source, &h.TemplateID, &h.TextHash, &h.CreatedAt, &h.FullText, &h.ResumeJSON) == nil {
			out = append(out, h)
		}
	}
	return out, rows.Err()
}

func (s *Service) HistoryOne(accountID, id string) (*HistoryRow, error) {
	var h HistoryRow
	err := s.DB.QueryRow(`SELECT id,source,template_id,text_hash,created_at,full_text,resume_json FROM student_resume_history
		WHERE id=? AND account_id=?`, id, accountID).Scan(&h.ID, &h.Source, &h.TemplateID, &h.TextHash, &h.CreatedAt, &h.FullText, &h.ResumeJSON)
	if err != nil {
		return nil, errf("NOT_FOUND", "学生版本不存在")
	}
	return &h, nil
}

func (s *Service) Asset(accountID, reviewID string) (map[string]any, error) {
	var id, rid, hid, findings, risks, panel, score, source, created string
	err := s.DB.QueryRow(`SELECT id,review_id,history_id,findings_json,risks_json,panel_json,score_json,source,created_at
		FROM student_review_assets WHERE account_id=? AND (review_id=? OR history_id=?) LIMIT 1`, accountID, reviewID, reviewID).
		Scan(&id, &rid, &hid, &findings, &risks, &panel, &score, &source, &created)
	if err != nil {
		return nil, errf("NOT_FOUND", "学生评审资产不存在")
	}
	var f, r, p, sc any
	_ = json.Unmarshal([]byte(findings), &f)
	_ = json.Unmarshal([]byte(risks), &r)
	_ = json.Unmarshal([]byte(panel), &p)
	_ = json.Unmarshal([]byte(score), &sc)
	return map[string]any{"id": id, "review_id": rid, "history_id": hid, "findings": f, "risks": r, "panel": p, "score": sc, "source": source, "created_at": created}, nil
}

func renderStudentResume(raw map[string]any) string {
	if rm, ok := raw["resume"].(map[string]any); ok {
		// 尽量提取可读文本；找不到结构化字段时保留 JSON（不丢数据）。
		var b strings.Builder
		if n, _ := rm["name"].(string); strings.TrimSpace(n) != "" {
			b.WriteString(n + "\n")
		}
		if s, _ := rm["summary"].(string); strings.TrimSpace(s) != "" {
			b.WriteString("SUMMARY\n" + s + "\n")
		}
		if arr, ok := rm["sections"].([]any); ok {
			for _, x := range arr {
				if m, ok := x.(map[string]any); ok {
					if title, _ := m["title"].(string); title != "" {
						b.WriteString("\n" + strings.ToUpper(title) + "\n")
					}
					if items, ok := m["items"].([]any); ok {
						for _, y := range items {
							if mm, ok := y.(map[string]any); ok {
								if t, _ := mm["text"].(string); t != "" {
									b.WriteString("- " + t + "\n")
								}
							}
						}
					}
					if entries, ok := m["entries"].([]any); ok {
						for _, y := range entries {
							if mm, ok := y.(map[string]any); ok {
								if org, _ := mm["organization"].(string); org != "" {
									b.WriteString(org + "\n")
								}
								if role, _ := mm["role"].(string); role != "" {
									b.WriteString(role + "\n")
								}
								if bullets, ok := mm["bullets"].([]any); ok {
									for _, z := range bullets {
										if t, _ := z.(string); t != "" {
											b.WriteString("- " + t + "\n")
										}
									}
								}
							}
						}
					}
				}
			}
		}
		if b.Len() > 0 {
			return strings.TrimSpace(b.String())
		}
	}
	return jsonText(raw)
}

// CreateVariant 学生岗位变体：独立 student_variant_runs/新 history，只调用 P2_STUDENT_EN，
// 不读普通 ALIGN 节点/表。同步执行便于 v2 API 首版；失败退学生 align 额度。
func (s *Service) CreateVariant(accountID, historyID, mode, jd, company, position string) (map[string]any, error) {
	if err := s.ensureReady(); err != nil {
		return nil, err
	}
	h, err := s.HistoryOne(accountID, historyID)
	if err != nil {
		return nil, err
	}
	if err := s.consume(accountID, "student_align", ""); err != nil {
		return nil, err
	}
	id := newID("sva_")
	r := &studentVariant{ID: id, AccountID: accountID, HistoryID: historyID, Mode: mode, JD: jd, Company: company,
		Position: position, TargetRole: position, QuotaCounted: 1, CreatedAt: nowISO()}
	_, err = s.DB.Exec(`INSERT INTO student_variant_runs
		(id,account_id,history_id,mode,jd_text,company,position,target_role,status,quota_counted,created_at)
		VALUES(?,?,?,?,?,?,?,?,'running',1,?)`, r.ID, accountID, historyID, r.Mode, r.JD, r.Company, r.Position, r.TargetRole, r.CreatedAt)
	if err != nil {
		s.refund(accountID, "student_align")
		return nil, err
	}
	// 变体没有 review 行的 resume_language；用成品正文判断语言，再走同一套 P2 选择/回退。
	lang := "en"
	if resume.CJKRatio(h.FullText) > 0.30 {
		lang = "zh"
	}
	p2Slot := RewriteSlotForLanguage(lang)
	body, ver := ActiveBody(s.DB, p2Slot)
	prompt := fillPrompt(body, map[string]string{
		"PROFILE": "{}", "TARGET": jsonText(map[string]any{"target_role": position, "company": company, "jd": jd}),
		"RESUME_UNITS": h.FullText, "APPROVED_OPERATIONS": "[]", "CANDIDATE_ANSWERS": "[]",
		"DO_NOT_CHANGE": "[]", "TERMS_NOT_TO_CLAIM": "[]", "KEYWORD_GUIDANCE": "[]",
		"STRUCTURE_GUIDANCE": `{"education_first":true}`, "EMPHASIS_HINTS": "{}",
	})
	// 流式纪律（用户拍板）：学生岗位变体不设总超时，只按 LLM 层断流 60s 判定。
	ctx := context.Background()
	resp, err := s.LLM.CompleteText(ctx, accountID, p2Slot, "", prompt, 12000, 0.2)
	if err != nil {
		_, _ = s.DB.Exec(`UPDATE student_variant_runs SET status='failed',error=?,completed_at=? WHERE id=?`, "llm: "+err.Error(), nowISO(), id)
		s.refund(accountID, "student_align")
		return nil, errf("INTERNAL", "学生变体生成失败: "+err.Error())
	}
	// r61：统一解析梯子（能修就不重发）。
	var raw map[string]any
	if v, _, jerr := jsonout.Parse(resp.Text, []string{"resume"}); jerr == nil {
		raw = v
	}
	if raw["resume"] == nil {
		_, _ = s.DB.Exec(`UPDATE student_variant_runs SET status='failed',error=?,completed_at=? WHERE id=?`, "P2 JSON invalid", nowISO(), id)
		s.refund(accountID, "student_align")
		return nil, errf("INTERNAL", "学生变体 JSON 不合法")
	}
	full := renderStudentResume(raw)
	histID := newID("srh_")
	_, err = s.DB.Exec(`INSERT INTO student_resume_history
		(id,account_id,source,parent_id,full_text,resume_json,text_hash,template_id,created_at)
		VALUES(?,?,?,?,?,?,?,?,?)`, histID, accountID, "variant", historyID, full, jsonText(raw["resume"]), hashText(full), "ats_classic", nowISO())
	if err != nil {
		s.refund(accountID, "student_align")
		return nil, err
	}
	_, _ = s.DB.Exec(`UPDATE student_variant_runs SET status='done',output_json=?,new_history_id=?,prompt_version=?,completed_at=? WHERE id=?`,
		resp.Text, histID, ver, nowISO(), id)
	return map[string]any{"variant_id": id, "status": "done", "new_history_id": histID, "prompt_version": ver, "quota_counted": true}, nil
}

type studentVariant struct {
	ID, AccountID, HistoryID, Mode, JD, Company, Position, TargetRole string
	QuotaCounted                                                      int
	CreatedAt                                                         string
}

// ExportFile 用学生版本渲染 PDF/DOCX；只读 student_resume_history，不触普通历史表。
func (s *Service) ExportFile(accountID, historyID, format, templateID string) ([]byte, string, string, error) {
	h, err := s.HistoryOne(accountID, historyID)
	if err != nil {
		return nil, "", "", err
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format != "pdf" && format != "docx" {
		return nil, "", "", errf("VALIDATION_FAILED", "format 支持 pdf/docx")
	}
	templateID = resumeexport.NormalizeTemplateID(templateID)
	var doc *resumeexport.Resume
	if strings.TrimSpace(h.ResumeJSON) != "" && strings.TrimSpace(h.ResumeJSON) != "{}" {
		doc, _ = resumeexport.ParseJSON([]byte(h.ResumeJSON))
	}
	if doc == nil || (doc.Name == "" && len(doc.Sections) == 0) {
		lines := strings.Split(strings.TrimSpace(h.FullText), "\n")
		items := []any{}
		for _, ln := range lines {
			ln = strings.TrimSpace(ln)
			if ln != "" {
				items = append(items, map[string]any{"text": ln})
			}
		}
		doc = resumeexport.Parse(map[string]any{
			"header":   map[string]any{"name": "Student Resume", "contacts": []any{}, "links": []any{}},
			"sections": []any{map[string]any{"id": "resume", "type": "paragraphs", "title": "Resume", "items": items}},
		})
	}
	var data []byte
	contentType := ""
	if format == "pdf" {
		data = resumeexport.RenderPDF(doc, templateID)
		contentType = "application/pdf"
	} else {
		data, err = resumeexport.RenderDOCX(doc, templateID)
		if err != nil {
			return nil, "", "", errf("INTERNAL", "DOCX 渲染失败: "+err.Error())
		}
		contentType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	}
	filename := "student-resume-" + templateID + "." + format
	return data, contentType, filename, nil
}
