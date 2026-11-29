package httpapi

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/resume"
	"pivotpath/server/internal/studentresume"
)

// requireStudentV2 学生评审 v2 统一 gate（feature.student_review_v2；关闭 → 409 FEATURE_DISABLED）。
func (s *Server) requireStudentV2(fn func(http.ResponseWriter, *http.Request, *account.Account)) http.HandlerFunc {
	return s.requireAuthOrDevice(func(w http.ResponseWriter, r *http.Request, acc *account.Account) {
		if !s.Entitlements.Enabled("feature.student_review_v2") {
			WriteErr(w, http.StatusConflict, "FEATURE_DISABLED", "学生评审 v2 当前未开放（后台 feature.student_review_v2）")
			return
		}
		fn(w, r, acc)
	})
}

func (s *Server) routesStudentResumeV2() {
	m := s.mux
	m.HandleFunc("GET /api/student/resume/v2/quota", s.requireStudentV2(s.handleSRVQuota))
	m.HandleFunc("POST /api/student/resume/v2/snapshots", s.requireStudentV2(s.handleSRVSnapshot))
	m.HandleFunc("POST /api/student/resume/v2/parse", s.requireStudentV2(s.handleSRVParse)) // r43b：LLM 解析（学生表）
	m.HandleFunc("POST /api/student/resume/v2/reviews", s.requireStudentV2(s.handleSRVReviewCreate))
	m.HandleFunc("GET /api/student/resume/v2/reviews/{id}", s.requireStudentV2(s.handleSRVReviewGet))
	m.HandleFunc("GET /api/student/resume/v2/reviews/{id}/units", s.requireStudentV2(s.handleSRVUnits))
	m.HandleFunc("GET /api/student/resume/v2/reviews/{id}/roundtable-view", s.requireStudentV2(s.handleSRVRoundtableRetired)) // r53 retired
	m.HandleFunc("POST /api/student/resume/v2/reviews/{id}/submit", s.requireStudentV2(s.handleSRVSubmit))
	m.HandleFunc("POST /api/student/resume/v2/reviews/{id}/generate", s.requireStudentV2(s.handleSRVGenerate))
	m.HandleFunc("POST /api/student/resume/v2/reviews/{id}/roundtable", s.requireStudentV2(s.handleSRVRoundtableRetired))
	m.HandleFunc("GET /api/student/resume/v2/reviews/{id}/roundtable", s.requireStudentV2(s.handleSRVRoundtableRetired))
	m.HandleFunc("GET /api/student/resume/v2/rewrites/{id}", s.requireStudentV2(s.handleSRVRewriteGet))
	m.HandleFunc("POST /api/student/resume/v2/rewrites/{id}/template", s.requireStudentV2(s.handleSRVTemplate))
	m.HandleFunc("GET /api/student/resume/v2/rewrites/{id}/export", s.requireStudentV2(s.handleSRVRewriteExport))
	m.HandleFunc("GET /api/student/resume/v2/history", s.requireStudentV2(s.handleSRVHistory))
	m.HandleFunc("GET /api/student/resume/v2/history/{id}/export", s.requireStudentV2(s.handleSRVHistoryExport))
	m.HandleFunc("GET /api/student/resume/v2/reviews/{id}/review-asset", s.requireStudentV2(s.handleSRVAsset))
	m.HandleFunc("POST /api/student/resume/v2/variants", s.requireStudentV2(s.handleSRVVariant))
}

func writeSRVErr(w http.ResponseWriter, err error) {
	if le, ok := err.(*resume.LangContractError); ok {
		WriteErr(w, le.HTTP, le.Code, le.Msg)
		return
	}
	if ce, ok := err.(*studentresume.CodedError); ok {
		status := http.StatusBadRequest
		switch ce.Code {
		case "NOT_FOUND":
			status = http.StatusNotFound
		case "CONFLICT":
			status = http.StatusConflict
		case "QUOTA_EXCEEDED":
			status = http.StatusTooManyRequests
		case "INTERNAL":
			status = http.StatusInternalServerError
		}
		WriteErr(w, status, ce.Code, ce.Msg)
		return
	}
	if err == sql.ErrNoRows {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "not found")
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, err.Error())
}

func (s *Server) handleSRVQuota(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	q := s.StudentResume.AllQuotas(acc.ID)
	WriteJSON(w, http.StatusOK, map[string]any{"quotas": q,
		"note": "学生线独立额度：student_review/student_generate/student_roundtable/student_align；period=month；无 SKU 时免费兜底，不读普通 quota。"})
}

// handleSRVParse POST /api/student/resume/v2/parse —— r43b：学生解析（同一 resume.Parse，
// 落 student_resume_snapshots；不写普通 resume_snapshots/resume_history）。
func (s *Server) handleSRVParse(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Text     string `json:"text"`
		Base64   string `json:"base64"`
		FileName string `json:"file_name"`
		Source   string `json:"source"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 12<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" && req.Base64 != "" {
		raw, derr := base64.StdEncoding.DecodeString(req.Base64)
		if derr != nil {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "base64 解码失败")
			return
		}
		name := strings.ToLower(req.FileName)
		if strings.HasSuffix(name, ".docx") {
			t, xerr := extractDocxTextV71(raw)
			if xerr != nil {
				WriteErr(w, http.StatusUnprocessableEntity, CodeValidationFailed, "DOCX 解析失败："+xerr.Error())
				return
			}
			text = t
		} else if strings.HasSuffix(name, ".pdf") {
			WriteErr(w, http.StatusUnprocessableEntity, CodeValidationFailed, "PDF 请在 App 内解析后以 text 上传（服务端暂不解析 PDF）")
			return
		} else {
			text = string(raw)
		}
	}
	if n := len([]rune(strings.TrimSpace(text))); n < 50 {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "简历太短（≥50 字）")
		return
	}
	out, err := s.Resume.ParseOnly(r.Context(), acc.ID, text)
	if err != nil {
		if _, ok := err.(*resume.NotResumeError); ok {
			WriteErr(w, http.StatusUnprocessableEntity, CodeNotAResume, "这看起来不是简历，请检查粘贴内容")
			return
		}
		writeSRVErr(w, err)
		return
	}
	snap, err := s.StudentResume.SaveParsedSnapshot(acc.ID, req.Source, text, out)
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"snapshot_id":    snap.SnapshotID,
		"parse":          snap.Parse,
		"units":          snap.Units,
		"display":        snap.Display,
		"warnings":       snap.Warnings,
		"fallback":       snap.Fallback,
		"parse_version":  snap.ParseVersion,
		"prompt_version": snap.PromptVersion,
		"reused":         snap.Reused,
		"source":         orStr(strings.TrimSpace(req.Source), "paste"),
	})
}

func (s *Server) handleSRVSnapshot(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Source   string `json:"source"`
		FileName string `json:"file_name"`
		Text     string `json:"text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	sn, err := s.StudentResume.CreateSnapshot(acc.ID, req.Source, req.FileName, req.Text)
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"snapshot": sn, "snapshot_id": sn.ID})
}

func (s *Server) handleSRVReviewCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		SnapshotID     string `json:"snapshot_id"`
		TargetRole     string `json:"target_role"`
		CompanyName    string `json:"company_name"`
		JDText         string `json:"jd_text"`
		InputLanguage  string `json:"input_language"`
		ReportLanguage string `json:"report_language"`
		ResumeLanguage string `json:"resume_language"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	rv, err := s.StudentResume.CreateReview(acc.ID, req.SnapshotID, req.TargetRole, req.CompanyName, req.JDText, req.InputLanguage,
		req.ReportLanguage, req.ResumeLanguage)
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{"review_id": rv.ID, "status": rv.Status, "estimated_seconds": 120,
		"input_language": rv.InputLanguage, "report_language": rv.ReportLanguage, "resume_language": rv.ResumeLanguage})
}

// handleSRVRoundtableRetired r53：学生圆桌下线；主流程统一走 P1 五席 panel。
// 保留旧表只读，接口固定 410，避免旧客户端继续消耗 student_roundtable 额度。
func (s *Server) handleSRVRoundtableRetired(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	WriteErr(w, http.StatusGone, "ROUNDTABLE_RETIRED", "学生圆桌已下线，请使用评审报告中的五席意见")
}

// handleSRVRoundtableView GET /api/student/resume/v2/reviews/{id}/roundtable-view（r43b）。
func (s *Server) handleSRVRoundtableView(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.StudentResume.RoundtableView(acc.ID, r.PathValue("id"))
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleSRVReviewGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.StudentResume.ReviewPublic(acc.ID, r.PathValue("id"))
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleSRVUnits GET /api/student/resume/v2/reviews/{id}/units —— 学生线三栏编辑器数据源。
// 学生评审行没有 units_json，units 存在对应 student_resume_snapshots 行；
// owner 不匹配/评审不存在一律 404（不泄露存在性）。
func (s *Server) handleSRVUnits(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var unitsJSON string
	err := s.Store.DB.QueryRow(`
		SELECT COALESCE(s.units_json,'[]')
		FROM student_review_runs r
		JOIN student_resume_snapshots s ON s.id = r.snapshot_id AND s.account_id = r.account_id
		WHERE r.id = ? AND r.account_id = ?`,
		r.PathValue("id"), acc.ID).Scan(&unitsJSON)
	if err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "评审不存在")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"units": reviewUnitsView(unitsJSON)})
}

func (s *Server) handleSRVSubmit(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		ApprovedRevisionIDs []string          `json:"approved_revision_ids"`
		Confirmations       []map[string]any  `json:"confirmations"`
		UserText            map[string]string `json:"user_text"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	id, err := s.StudentResume.Submit(acc.ID, r.PathValue("id"), req.ApprovedRevisionIDs, req.Confirmations, req.UserText)
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"submission_id": id, "approved_count": len(req.ApprovedRevisionIDs)})
}

func (s *Server) handleSRVRoundtableGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.StudentResume.LatestRoundtable(acc.ID, r.PathValue("id"))
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleSRVRoundtable(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.StudentResume.Roundtable(acc.ID, r.PathValue("id"))
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleSRVGenerate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		SubmissionID string `json:"submission_id"`
		TemplateID   string `json:"template_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	rw, err := s.StudentResume.Generate(acc.ID, r.PathValue("id"), req.SubmissionID, req.TemplateID)
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{"rewrite_id": rw.ID, "status": rw.Status, "quota_counted": rw.QuotaCounted == 1})
}

func (s *Server) handleSRVRewriteGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.StudentResume.RewritePublic(acc.ID, r.PathValue("id"))
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleSRVTemplate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		TemplateID string `json:"template_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	if err := s.StudentResume.SetTemplate(acc.ID, r.PathValue("id"), req.TemplateID); err != nil {
		writeSRVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"rewrite_id": r.PathValue("id"), "template_id": req.TemplateID, "requires_llm": false})
}

func (s *Server) handleSRVHistory(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	rows, err := s.StudentResume.History(acc.ID)
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"versions": rows})
}

func (s *Server) handleSRVExport(w http.ResponseWriter, r *http.Request, acc *account.Account, id string) {
	h, err := s.StudentResume.HistoryOne(acc.ID, id)
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" || format == "txt" || format == "text" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="student-resume.txt"`)
		_, _ = w.Write([]byte(h.FullText))
		return
	}
	if format == "json" {
		WriteJSON(w, http.StatusOK, map[string]any{"history_id": h.ID, "template_id": h.TemplateID, "text": h.FullText})
		return
	}
	if format == "pdf" || format == "docx" {
		data, contentType, filename, err := s.StudentResume.ExportFile(acc.ID, id, format, r.URL.Query().Get("template"))
		if err != nil {
			writeSRVErr(w, err)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
		_, _ = w.Write(data)
		return
	}
	WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "format 支持 json/txt/pdf/docx")
}

func (s *Server) handleSRVHistoryExport(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	s.handleSRVExport(w, r, acc, r.PathValue("id"))
}

func (s *Server) handleSRVRewriteExport(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	rw, err := s.StudentResume.GetRewrite(acc.ID, r.PathValue("id"))
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	if strings.TrimSpace(rw.NewHistoryID) == "" {
		WriteErr(w, http.StatusConflict, CodeConflict, "学生重写尚未完成")
		return
	}
	s.handleSRVExport(w, r, acc, rw.NewHistoryID)
}

func (s *Server) handleSRVAsset(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	out, err := s.StudentResume.Asset(acc.ID, r.PathValue("id"))
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleSRVVariant(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		HistoryID string `json:"history_id"`
		Mode      string `json:"mode"`
		JDText    string `json:"jd_text"`
		Company   string `json:"company"`
		Position  string `json:"position"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	out, err := s.StudentResume.CreateVariant(acc.ID, req.HistoryID, req.Mode, req.JDText, req.Company, req.Position)
	if err != nil {
		writeSRVErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}
