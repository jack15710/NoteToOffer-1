// jobs_batch_routes.go — r72 主简历/变体/投递/批次 API。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/jobs"
)

func (s *Server) routesJobsBatch() {
	m := s.mux
	m.HandleFunc("PUT /api/job-directions/{direction}/master", s.requireAuth(s.handleJobsDirectionMaster))
	m.HandleFunc("POST /api/job-batches", s.requireAuth(s.handleJobsBatchCreate))
	m.HandleFunc("GET /api/job-batches/queue", s.requireAuth(s.handleJobsBatchQueue))
	m.HandleFunc("GET /api/job-batches/{id}", s.requireAuth(s.handleJobsBatchGet))
	m.HandleFunc("POST /api/job-batches/{id}/interrupt", s.requireAuth(s.handleJobsBatchInterrupt))
	m.HandleFunc("POST /api/job-batches/{id}/cancel", s.requireAuth(s.handleJobsBatchCancel))
	m.HandleFunc("POST /api/job-batches/{id}/resume", s.requireAuth(s.handleJobsBatchResume))
	m.HandleFunc("POST /api/jobs/{id}/variant", s.requireAuth(s.handleJobVariantCreate))
	m.HandleFunc("GET /api/jobs/{id}/variant", s.requireAuth(s.handleJobVariantGet))
	m.HandleFunc("POST /api/jobs/{id}/apply", s.requireAuth(s.handleJobApply))
	m.HandleFunc("GET /api/job-applications", s.requireAuth(s.handleJobApplications))
	m.HandleFunc("GET /api/jobs/applications", s.requireAuth(s.handleJobApplications))
	m.HandleFunc("GET /api/job-directions/{direction}", s.requireAuth(s.handleJobDirectionSearch))
}

func (s *Server) handleJobsDirectionDetail(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.Jobs.DirectionDetail(r.Context(), acc.ID, r.PathValue("direction"), r.URL.Query().Get("q"), r.URL.Query().Get("location"))
	if err != nil {
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleJobsDirectionMaster(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		HistoryID string `json:"history_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	if err := s.Jobs.SetDirectionMaster(acc.ID, r.PathValue("direction"), req.HistoryID); err != nil {
		if errors.Is(err, jobs.ErrMasterNotReady) {
			WriteErr(w, http.StatusUnprocessableEntity, "MASTER_NOT_REVIEWED", "主简历尚未评审")
			return
		}
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleJobsBatchCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Direction string   `json:"direction"`
		JobIDs    []string `json:"job_ids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	b, err := s.Jobs.CreateBatch(r.Context(), acc.ID, req.Direction, req.JobIDs)
	if err != nil {
		if errors.Is(err, jobs.ErrBatchQueueFull) {
			WriteErr(w, http.StatusTooManyRequests, "BATCH_QUEUE_FULL", "队列已满（最多 3 个待处理批次）")
			return
		}
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusAccepted, b)
}

func (s *Server) handleJobsBatchQueue(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	q, err := s.Jobs.BatchQueue(acc.ID)
	if err != nil {
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"batches": q})
}

func (s *Server) handleJobsBatchGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	b, err := s.Jobs.GetBatch(acc.ID, r.PathValue("id"))
	if err != nil {
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, b)
}

func (s *Server) handleJobsBatchInterrupt(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if err := s.Jobs.InterruptBatch(acc.ID, r.PathValue("id")); err != nil {
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *Server) handleJobsBatchCancel(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if err := s.Jobs.CancelBatch(acc.ID, r.PathValue("id")); err != nil {
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *Server) handleJobsBatchResume(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if err := s.Jobs.ResumeBatch(acc.ID, r.PathValue("id")); err != nil {
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// jobVariantGenerator 把 resume.Service 适配成 jobs.VariantGenerator。
type jobVariantGenerator struct{ s *Server }

func (g *jobVariantGenerator) EnsureJobVariant(ctx context.Context, accountID, jobID, direction, resumeHistoryID string) (string, string, error) {
	if g.s.Resume == nil {
		return "", "failed", errors.New("resume service unavailable")
	}
	var title, company, desc string
	if err := g.s.Store.DB.QueryRow(`SELECT title,company,COALESCE(description,'') FROM job_postings WHERE id=?`, jobID).Scan(&title, &company, &desc); err != nil {
		if err == sql.ErrNoRows {
			return "", "failed", jobs.ErrNotFound
		}
		return "", "failed", err
	}
	master := strings.TrimSpace(resumeHistoryID)
	if master != "" {
		var owner string
		if err := g.s.Store.DB.QueryRow(`SELECT account_id FROM resume_history WHERE id=?`, master).Scan(&owner); err != nil {
			return "", "failed", jobs.ErrNotFound
		}
		if owner != accountID {
			return "", "failed", jobs.ErrResumeForbidden
		}
	} else {
		_ = g.s.Store.DB.QueryRow(`SELECT master_history_id FROM direction_masters WHERE account_id=? AND direction=?`, accountID, direction).Scan(&master)
		if master == "" {
			return "", "failed", jobs.ErrMasterNotReady
		}
	}
	id, err := g.s.Resume.StartJobVariant(accountID, jobID, master, title+"\n\n"+desc, company, title, "en")
	if err != nil {
		return "", "failed", err
	}
	for i := 0; i < 600; i++ {
		v, verr := g.s.Resume.JobVariant(accountID, jobID)
		if verr == nil {
			status, _ := v["status"].(string)
			if status == "done" {
				return id, "done", nil
			}
			if status == "failed" {
				return id, "failed", nil
			}
		}
		select {
		case <-ctx.Done():
			return id, "failed", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return id, "failed", errors.New("variant timeout")
}

func (s *Server) handleJobVariantCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	direction := strings.TrimSpace(r.URL.Query().Get("direction"))
	resumeID := strings.TrimSpace(r.URL.Query().Get("resume_history_id"))
	if direction == "" || resumeID == "" {
		var req struct {
			Direction       string `json:"direction"`
			ResumeHistoryID string `json:"resume_history_id"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req)
			if direction == "" {
				direction = strings.TrimSpace(req.Direction)
			}
			if resumeID == "" {
				resumeID = strings.TrimSpace(req.ResumeHistoryID)
			}
		}
	}
	if direction == "" {
		// 未显式传方向时，从 direction_masters 找该岗位匹配的方向（有多个则取第一个）。
		_ = s.Store.DB.QueryRow(`SELECT direction FROM direction_masters WHERE account_id=? ORDER BY set_at DESC LIMIT 1`, acc.ID).Scan(&direction)
	}
	if resumeID != "" {
		var owner string
		if err := s.Store.DB.QueryRow(`SELECT account_id FROM resume_history WHERE id=?`, resumeID).Scan(&owner); err != nil {
			WriteErr(w, http.StatusNotFound, CodeNotFound, "简历不存在")
			return
		}
		if owner != acc.ID {
			WriteErr(w, http.StatusForbidden, "FORBIDDEN", "只能使用自己的简历")
			return
		}
	}
	gen := &jobVariantGenerator{s: s}
	runID, status, err := gen.EnsureJobVariant(r.Context(), acc.ID, r.PathValue("id"), direction, resumeID)
	if err != nil {
		if errors.Is(err, jobs.ErrResumeForbidden) {
			WriteErr(w, http.StatusForbidden, "FORBIDDEN", "只能使用自己的简历")
			return
		}
		writeJobsErr(w, err)
		return
	}
	if status == "done" {
		s.Jobs.UpsertApplicationVariant(acc.ID, r.PathValue("id"), direction, runID)
	} else {
		_ = s.Jobs.EnsureJobApplication(acc.ID, r.PathValue("id"), direction)
	}
	WriteJSON(w, http.StatusOK, map[string]any{"variant_run_id": runID, "status": status})
}

func (s *Server) handleJobVariantGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if s.Resume == nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "not found")
		return
	}
	v, err := s.Resume.JobVariant(acc.ID, r.PathValue("id"))
	if err != nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "该岗位尚未生成变体")
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleJobApply(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Status          string `json:"status"`
		Note            string `json:"note"`
		ResumeHistoryID string `json:"resume_history_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	jobID := r.PathValue("id")
	hasResume := false
	if strings.TrimSpace(req.ResumeHistoryID) != "" {
		var n int
		_ = s.Store.DB.QueryRow(`SELECT COUNT(1) FROM resume_history WHERE id=? AND account_id=?`, req.ResumeHistoryID, acc.ID).Scan(&n)
		hasResume = n > 0
	}
	if !hasResume {
		var n int
		_ = s.Store.DB.QueryRow(`SELECT COUNT(1) FROM variant_runs WHERE account_id=? AND job_id=?`, acc.ID, jobID).Scan(&n)
		hasResume = n > 0
	}
	if !hasResume {
		WriteErr(w, http.StatusUnprocessableEntity, "RESUME_REQUIRED", "投递前请选择简历或先生成岗位变体")
		return
	}
	if err := s.Jobs.SetApplicationStatus(acc.ID, jobID, req.Status, req.Note); err != nil {
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleJobDirectionSearch(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	size, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	v, err := s.Jobs.SearchDirectionPage(r.Context(), acc.ID, r.PathValue("direction"), r.URL.Query().Get("q"), page, size)
	if err != nil {
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleJobApplications(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	list, err := s.Jobs.ListApplications(acc.ID, r.URL.Query().Get("status"))
	if err != nil {
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"applications": list})
}
