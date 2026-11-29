// jobs_routes.go — r21 岗位发现（公开 ATS）+ H-1B 公开历史。
//
// 用户端：
//
//	GET  /api/jobs?q=&direction=&location=&remote=&visa=&limit=&cursor=&resume_id=
//	GET  /api/jobs/{id}?q=&direction=&resume_id=
//	POST /api/jobs/{id}/save {status:saved|applied}
//
// Admin API（requireAdmin）：
//
//	POST /api/admin/jobs/ingest             抓取 jobs.sources 的公开 ATS 岗位
//	POST /api/admin/jobs/ingest-h1b         下载/解析 USCIS FY2023 H-1B CSV
//	GET  /api/admin/jobs/sources            源列表 + 上次抓取统计
//	POST /api/admin/jobs/sources            新增/编辑/停用（upsert type+token）
//	DELETE /api/admin/jobs/sources          删除源（至少保留一个）
//	GET/POST/DELETE /api/admin/jobs/h1b-aliases
//	GET  /api/admin/jobs/stats              概览
//	GET  /api/admin/jobs                    岗位分页列表
//	POST /api/admin/jobs/{id}/deactivate    软下架
//	POST /api/admin/jobs/{id}/activate      恢复
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/jobs"
)

func (s *Server) routesJobs() {
	m := s.mux
	m.HandleFunc("GET /api/jobs", s.requireAuth(s.handleJobsList))
	m.HandleFunc("GET /api/jobs/by-direction", s.requireAuth(s.handleJobsByDirection))
	m.HandleFunc("POST /api/job-directions", s.requireAuth(s.handleJobsDirectionAdd))
	m.HandleFunc("DELETE /api/job-directions", s.requireAuth(s.handleJobsDirectionDelete))
	m.HandleFunc("PATCH /api/job-directions/{direction}", s.requireAuth(s.handleJobsDirectionPatch))
	m.HandleFunc("GET /api/jobs/{id}", s.requireAuth(s.handleJobDetail))
	m.HandleFunc("POST /api/jobs/{id}/save", s.requireAuth(s.handleJobSave))

	m.HandleFunc("POST /api/admin/jobs/ingest", s.requireAdmin(s.handleAdminJobsIngest))
	m.HandleFunc("POST /api/admin/jobs/ingest-h1b", s.requireAdmin(s.handleAdminH1BIngest))
	m.HandleFunc("POST /api/admin/jobs/recommend-sources", s.requireAdmin(s.handleAdminJobsRecommend))
	m.HandleFunc("GET /api/admin/jobs/sources", s.requireAdmin(s.handleAdminJobsSources))
	m.HandleFunc("POST /api/admin/jobs/sources", s.requireAdmin(s.handleAdminJobsSourceUpsert))
	m.HandleFunc("DELETE /api/admin/jobs/sources", s.requireAdmin(s.handleAdminJobsSourceDelete))
	m.HandleFunc("GET /api/admin/jobs/discovery-config", s.requireAdmin(s.handleAdminDiscoveryConfigGet))
	m.HandleFunc("PUT /api/admin/jobs/discovery-config", s.requireAdmin(s.handleAdminDiscoveryConfigPut))
	m.HandleFunc("POST /api/admin/jobs/discovery-test", s.requireAdmin(s.handleAdminDiscoveryTest))
	m.HandleFunc("GET /api/admin/jobs/h1b-aliases", s.requireAdmin(s.handleAdminH1BAliases))
	m.HandleFunc("POST /api/admin/jobs/h1b-aliases", s.requireAdmin(s.handleAdminH1BAliasUpsert))
	m.HandleFunc("DELETE /api/admin/jobs/h1b-aliases", s.requireAdmin(s.handleAdminH1BAliasDelete))
	m.HandleFunc("GET /api/admin/jobs/stats", s.requireAdmin(s.handleAdminJobsStats))
	m.HandleFunc("GET /api/admin/jobs", s.requireAdmin(s.handleAdminJobsList))
	m.HandleFunc("POST /api/admin/jobs/{id}/deactivate", s.requireAdmin(s.handleAdminJobDeactivate))
	m.HandleFunc("POST /api/admin/jobs/{id}/activate", s.requireAdmin(s.handleAdminJobActivate))

	s.routesAdminJobsPage()
	s.routesAdminJobsContent()
	s.routesJobsBatch()
	s.Jobs.VariantGen = &jobVariantGenerator{s: s}
}

func writeJobsErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, jobs.ErrNotFound):
		WriteErr(w, http.StatusNotFound, CodeNotFound, "not found")
	case errors.Is(err, jobs.ErrBadCursor):
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "cursor 不合法，请从第一页重新加载")
	case errors.Is(err, jobs.ErrBadSource):
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, err.Error())
	default:
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "岗位服务开小差了")
	}
}

func jobAdminActor(r *http.Request) string {
	if a := strings.TrimSpace(r.Header.Get("X-Admin-Actor")); a != "" {
		return a
	}
	if a := strings.TrimSpace(r.URL.Query().Get("actor")); a != "" {
		return a
	}
	return "admin"
}

func jobsFilterFromQuery(r *http.Request) jobs.Filter {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	return jobs.Filter{
		Q:         q.Get("q"),
		Direction: q.Get("direction"),
		Location:  q.Get("location"),
		Remote:    truthy(q.Get("remote")),
		Visa:      q.Get("visa"),
		Limit:     limit,
		Cursor:    q.Get("cursor"),
		ResumeID:  q.Get("resume_id"),
	}
}

func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on", "remote":
		return true
	}
	return false
}

func (s *Server) handleJobsList(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	f := jobsFilterFromQuery(r)
	if r.URL.Query().Get("mixed") == "1" {
		page, err := s.Jobs.HomeMixed(r.Context(), acc.ID, 2)
		if err != nil {
			writeJobsErr(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, page)
		return
	}
	page, err := s.Jobs.Search(r.Context(), acc.ID, f)
	if err != nil {
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, page)
}

// handleJobsByDirection GET /api/jobs/by-direction（r72 首页方向卡，≤5 张）。
func (s *Server) handleJobsByDirection(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	limit := 5
	if r.URL.Query().Get("cards") == "1" {
		limit = 1
	}
	cards, err := s.Jobs.ListDirectionCards(r.Context(), acc.ID, limit)
	if err != nil {
		writeJobsErr(w, err)
		return
	}
	var pending int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(1) FROM job_company_candidates WHERE status='pending'`).Scan(&pending)
	WriteJSON(w, http.StatusOK, map[string]any{"cards": cards, "pending_review": pending})
}

func (s *Server) handleJobsDirectionAdd(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Direction      string `json:"direction"`
		CompanyFilter  string `json:"company_filter"`
		PositionFilter string `json:"position_filter"`
		PushEnabled    *bool  `json:"push_enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	push := true
	if req.PushEnabled != nil {
		push = *req.PushEnabled
	}
	if err := s.Jobs.AddDirectionWithFilters(acc.ID, req.Direction, req.CompanyFilter, req.PositionFilter, push); err != nil {
		if errors.Is(err, jobs.ErrDirectionLimit) {
			WriteErr(w, http.StatusConflict, "DIRECTION_LIMIT", "方向卡最多 5 张")
			return
		}
		writeJobsErr(w, err)
		return
	}
	cards, _ := s.Jobs.ListDirectionCards(r.Context(), acc.ID, 5)
	WriteJSON(w, http.StatusOK, map[string]any{"cards": cards})
}

func (s *Server) handleJobsDirectionPatch(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		CompanyFilter  *string `json:"company_filter"`
		PositionFilter *string `json:"position_filter"`
		PushEnabled    *bool   `json:"push_enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	if err := s.Jobs.UpdateDirection(acc.ID, r.PathValue("direction"), req.CompanyFilter, req.PositionFilter, req.PushEnabled); err != nil {
		writeJobsErr(w, err)
		return
	}
	cards, _ := s.Jobs.ListDirectionCards(r.Context(), acc.ID, 5)
	WriteJSON(w, http.StatusOK, map[string]any{"cards": cards})
}

func (s *Server) handleJobsDirectionDelete(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	direction := strings.TrimSpace(r.URL.Query().Get("direction"))
	if direction == "" {
		var req struct {
			Direction string `json:"direction"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req)
		direction = req.Direction
	}
	if err := s.Jobs.DeleteDirection(acc.ID, direction); err != nil {
		writeJobsErr(w, err)
		return
	}
	cards, _ := s.Jobs.ListDirectionCards(r.Context(), acc.ID, 5)
	WriteJSON(w, http.StatusOK, map[string]any{"cards": cards})
}

func (s *Server) handleJobDetail(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	q := r.URL.Query()
	f := jobs.Filter{Q: q.Get("q"), Direction: q.Get("direction"), ResumeID: q.Get("resume_id")}
	d, err := s.Jobs.Get(r.Context(), acc.ID, r.PathValue("id"), f)
	if err != nil {
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, d)
}

func (s *Server) handleJobSave(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Status string `json:"status"`
	}
	if r.Body != nil {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
			return
		}
	}
	res, err := s.Jobs.Save(acc.ID, r.PathValue("id"), req.Status)
	if err != nil {
		if errors.Is(err, jobs.ErrNotFound) {
			writeJobsErr(w, err)
			return
		}
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

/* ---------- AI 发现 · 可配置搜索 Provider ---------- */

func (s *Server) handleAdminDiscoveryConfigGet(w http.ResponseWriter, r *http.Request) {
	st, err := jobs.DiscoveryAdminStatus(s.Store.DB)
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "读取 AI 发现配置失败")
		return
	}
	WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleAdminDiscoveryConfigPut(w http.ResponseWriter, r *http.Request) {
	var in jobs.DiscoveryConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	before, _ := jobs.LoadDiscoveryConfig(s.Store.DB)
	cfg, err := jobs.SaveDiscoveryConfig(s.Store.DB, in)
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, err.Error())
		return
	}
	_ = jobs.RecordAudit(s.Store.DB, jobAdminActor(r), jobs.ActionDiscoveryConfig, "jobs.discovery-config", before, cfg)
	st, _ := jobs.DiscoveryAdminStatus(s.Store.DB)
	WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleAdminDiscoveryTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query string `json:"query"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, err := s.Jobs.RunDiscoveryTest(ctx, jobAdminActor(r), req.Query)
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "搜索测试失败："+err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

/* ---------- admin JSON API ---------- */

// handleAdminJobsRecommend：LLM 提名 → 服务端验证 → verified 自动写入 jobs.sources + ingest。
// 无人工审批；rejected 只记录原因，不写入。
func (s *Server) handleAdminJobsRecommend(w http.ResponseWriter, r *http.Request) {
	var in jobs.RecommendInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法（direction/role/count）")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 150*time.Second)
	defer cancel()
	rep, err := s.Jobs.RecommendSources(ctx, in)
	if err != nil {
		WriteErr(w, http.StatusBadGateway, CodeInternal, "岗位源推荐失败："+err.Error())
		return
	}
	_ = jobs.RecordAudit(s.Store.DB, jobAdminActor(r), jobs.ActionRecommend, "jobs.recommend-sources", nil, rep)
	WriteJSON(w, http.StatusOK, rep)
}

/* ---------- admin JSON API ---------- */

func (s *Server) handleAdminJobsIngest(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), jobs.IngestTimeout)
	defer cancel()
	sources, err := jobs.LoadSources(s.Store.DB)
	if err != nil {
		writeJobsErr(w, err)
		return
	}
	rep := s.Jobs.Ingest(ctx, sources)
	_ = jobs.RecordAudit(s.Store.DB, jobAdminActor(r), jobs.ActionIngest, "jobs.ingest", nil, rep)
	s.kickAutoRecommendJobs(sources)
	WriteJSON(w, http.StatusOK, rep)
}

func (s *Server) handleAdminH1BIngest(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), jobs.IngestTimeout)
	defer cancel()
	rep, err := s.Jobs.IngestH1B(ctx, "")
	if err != nil {
		WriteErr(w, http.StatusBadGateway, CodeInternal, "H-1B 导入失败："+err.Error())
		return
	}
	_ = jobs.RecordAudit(s.Store.DB, jobAdminActor(r), jobs.ActionH1BIngest, "jobs.ingest-h1b", nil, rep)
	WriteJSON(w, http.StatusOK, rep)
}

func (s *Server) handleAdminJobsSources(w http.ResponseWriter, r *http.Request) {
	st, err := s.Jobs.Stats(r.Context())
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "读取岗位源失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"items": st.Sources, "count": len(st.Sources),
		"last_ingest": st.LastIngest})
}

func (s *Server) handleAdminJobsSourceUpsert(w http.ResponseWriter, r *http.Request) {
	var in jobs.Source
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	list, err := s.Jobs.UpsertSource(jobAdminActor(r), in)
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"items": list, "count": len(list)})
}

func (s *Server) handleAdminJobsSourceDelete(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.Jobs.DeleteSource(jobAdminActor(r), q.Get("type"), q.Get("token"))
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"items": list, "count": len(list)})
}

func (s *Server) handleAdminH1BAliases(w http.ResponseWriter, r *http.Request) {
	aliases, err := s.Jobs.ListAliases()
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "读取别名失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"aliases": aliases, "count": len(aliases)})
}

func (s *Server) handleAdminH1BAliasUpsert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ATSName string `json:"ats_name"`
		H1BName string `json:"h1b_name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	aliases, err := s.Jobs.UpsertAlias(jobAdminActor(r), req.ATSName, req.H1BName)
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"aliases": aliases, "count": len(aliases)})
}

func (s *Server) handleAdminH1BAliasDelete(w http.ResponseWriter, r *http.Request) {
	aliases, err := s.Jobs.DeleteAlias(jobAdminActor(r), r.URL.Query().Get("ats_name"))
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"aliases": aliases, "count": len(aliases)})
}

func (s *Server) handleAdminJobsStats(w http.ResponseWriter, r *http.Request) {
	st, err := s.Jobs.Stats(r.Context())
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "读取岗位概览失败")
		return
	}
	WriteJSON(w, http.StatusOK, st)
}

func (s *Server) handleAdminJobsList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := jobs.AdminFilter{Q: q.Get("q")}
	if v := strings.TrimSpace(q.Get("active")); v != "" {
		b := truthy(v)
		f.Active = &b
	}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.Offset, _ = strconv.Atoi(q.Get("offset"))
	page, err := s.Jobs.AdminList(r.Context(), f)
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "读取岗位列表失败")
		return
	}
	WriteJSON(w, http.StatusOK, page)
}

func (s *Server) handleAdminJobDeactivate(w http.ResponseWriter, r *http.Request) {
	if err := s.Jobs.SetJobActive(jobAdminActor(r), r.PathValue("id"), false); err != nil {
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"job_id": r.PathValue("id"), "active": false})
}

func (s *Server) handleAdminJobActivate(w http.ResponseWriter, r *http.Request) {
	if err := s.Jobs.SetJobActive(jobAdminActor(r), r.PathValue("id"), true); err != nil {
		writeJobsErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"job_id": r.PathValue("id"), "active": true})
}

var _ = time.Second

// kickAutoRecommendJobs 可选自动补源（jobs.auto_recommend_enabled，默认 false）：
// 只在 admin ingest 成功后检查；源不足阈值且 24h 内未自动推荐过，才在后台 goroutine 里跑一次，
// 不阻塞 ingest 响应、不在启动时执行、默认不烧 LLM。
func (s *Server) kickAutoRecommendJobs(sources []jobs.Source) {
	if s.Jobs == nil || s.Jobs.LLM == nil {
		return
	}
	enabled, min := jobs.AutoRecommendConfig(s.Store.DB)
	disc, _ := jobs.LoadDiscoveryConfig(s.Store.DB)
	if disc.AutoRecommendEnabled {
		enabled = true
	}
	if disc.MinSources > 0 {
		min = disc.MinSources
	}
	if !enabled {
		return
	}
	if jobs.AutoRecommendCountToday(s.Store.DB) >= disc.DailyLimit {
		return
	}
	active := 0
	for _, src := range sources {
		if src.Enabled {
			active++
		}
	}
	if active >= min {
		return
	}
	count := min - active
	if count < 5 {
		count = 5
	}
	if count > jobs.RecommendMaxCount {
		count = jobs.RecommendMaxCount
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
		defer cancel()
		rep, err := s.Jobs.RecommendSources(ctx, jobs.RecommendInput{
			Direction: "software engineering / 软件工程",
			Role:      "Software Engineer",
			Count:     count,
		})
		if err != nil {
			log.Printf("[jobs] auto recommend 失败（不影响 ingest）: %v", err)
			return
		}
		_ = jobs.RecordAudit(s.Store.DB, "system", jobs.ActionRecommendAuto, "jobs.auto-recommend", nil, rep)
		log.Printf("[jobs] auto recommend: generated=%d verified=%d added=%d", rep.Generated, rep.Verified, rep.Added)
	}()
}
