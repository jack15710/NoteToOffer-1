// admin2_routes.go — 运营后台 2.0 API：配置中心 / 发布单 / LLM / 实验 / 指标字典 / 审计。
// 鉴权沿用 Bearer admin token（data/admin-token.txt）。
package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"pivotpath/server/internal/admin2"
	"pivotpath/server/internal/llm"
)

func (s *Server) routesAdmin2() {
	m := s.mux
	// 配置中心
	m.HandleFunc("GET /api/admin/config/parameters", s.requireAdmin(s.handleCfgParams))
	m.HandleFunc("POST /api/admin/config/parameters", s.requireAdmin(s.handleCfgParamUpsert))
	m.HandleFunc("POST /api/admin/config/releases", s.requireAdmin(s.handleCfgReleaseCreate))
	m.HandleFunc("GET /api/admin/config/releases", s.requireAdmin(s.handleCfgReleaseList))
	m.HandleFunc("GET /api/admin/config/releases/{id}", s.requireAdmin(s.handleCfgReleaseGet))
	m.HandleFunc("POST /api/admin/config/releases/{id}/simulate", s.requireAdmin(s.handleCfgReleaseSimulate))
	m.HandleFunc("POST /api/admin/config/releases/{id}/approve", s.requireAdmin(s.handleCfgReleaseApprove))
	m.HandleFunc("POST /api/admin/config/releases/{id}/canary", s.requireAdmin(s.handleCfgReleaseCanary))
	m.HandleFunc("POST /api/admin/config/releases/{id}/publish", s.requireAdmin(s.handleCfgReleasePublish))
	m.HandleFunc("POST /api/admin/config/releases/{id}/rollback", s.requireAdmin(s.handleCfgReleaseRollback))
	m.HandleFunc("GET /api/admin/config/audit", s.requireAdmin(s.handleCfgAudit))
	// LLM profiles / routes / 成本
	m.HandleFunc("GET /api/admin/llm/profiles", s.requireAdmin(s.handleLLMProfiles))
	m.HandleFunc("POST /api/admin/llm/profiles", s.requireAdmin(s.handleLLMProfileCreate))
	m.HandleFunc("GET /api/admin/llm/routes", s.requireAdmin(s.handleLLMRoutes))
	m.HandleFunc("POST /api/admin/llm/routes", s.requireAdmin(s.handleLLMRouteUpsert))
	m.HandleFunc("GET /api/admin/llm/usage", s.requireAdmin(s.handleLLMUsage))
	// 实验
	m.HandleFunc("GET /api/admin/experiments", s.requireAdmin(s.handleExpList))
	m.HandleFunc("POST /api/admin/experiments", s.requireAdmin(s.handleExpCreate))
	m.HandleFunc("POST /api/admin/experiments/{id}/status", s.requireAdmin(s.handleExpStatus))
	m.HandleFunc("GET /api/admin/experiments/{id}/results", s.requireAdmin(s.handleExpResults))
	m.HandleFunc("POST /api/admin/experiments/{id}/assign", s.requireAdmin(s.handleExpAssign))
	m.HandleFunc("POST /api/admin/experiments/{id}/convert", s.requireAdmin(s.handleExpConvert))
	// Prompt 版本注册
	m.HandleFunc("GET /api/admin/prompts/versions", s.requireAdmin(s.handlePromptVersions))
	m.HandleFunc("POST /api/admin/prompts/versions/seed", s.requireAdmin(s.handlePromptVersionsSeed))
	m.HandleFunc("GET /api/admin/prompts/sync", s.requireAdmin(s.handlePromptSync))
	// 指标 / 事件字典 / 审计 / 种子
	m.HandleFunc("GET /api/admin/metrics/dictionary", s.requireAdmin(s.handleMetricDict))
	m.HandleFunc("GET /api/admin/events/dictionary", s.requireAdmin(s.handleEventDict))
	m.HandleFunc("GET /api/admin/os/overview", s.requireAdmin(s.handleOSOverview))
	m.HandleFunc("POST /api/admin/os/seed", s.requireAdmin(s.handleOSSeed))
	// 页面（服务端渲染）
	// r99：平台 → LLM 调用（每次调用的请求/响应全文；只读）
	m.HandleFunc("GET /admin/os/llm-logs", s.handleLLMLogsPage)
	m.HandleFunc("GET /admin/os/llm-logs/view", s.handleLLMLogViewPage)
	m.HandleFunc("GET /admin/os/login", s.handleOSLoginPage)
	// v9.15.3：兼容旧文档/书签的 /admin/login，统一到真实登录页。
	m.HandleFunc("GET /admin/login", redirectHandler("/admin/os/login", http.StatusFound))
	m.HandleFunc("POST /admin/os/login", s.handleOSLoginSubmit)
	m.HandleFunc("GET /admin/os/logout", s.handleOSLogout)
	// 页面表单动作
	m.HandleFunc("POST /admin/os/config/release", s.handleOSCreateRelease)
	m.HandleFunc("POST /admin/os/config/{id}/{action}", s.handleOSReleaseAction)
	m.HandleFunc("POST /admin/os/experiment", s.handleOSCreateExperiment)
}

func (s *Server) writeAdmin2Err(w http.ResponseWriter, err error) {
	if code, msg, ok := admin2.AsErr(err); ok {
		status := http.StatusBadRequest
		switch code {
		case "NOT_FOUND":
			status = http.StatusNotFound
		case "CONFIG_LOCKED", "COMPLIANCE_BLOCKED":
			status = http.StatusForbidden
		case "LLM_BUDGET_EXCEEDED":
			status = http.StatusTooManyRequests
		}
		WriteErr(w, status, code, msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
}

/* ---------- 配置中心 ---------- */

func (s *Server) handleCfgParams(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Admin2.Params()
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"parameters": ps, "config_version": s.Admin2.Version()})
}

// handleCfgParamUpsert 直接改值（仅演示/紧急；正规路径是发布单）。
func (s *Server) handleCfgParamUpsert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key   string `json:"key"`
		Value any    `json:"value"`
		Note  string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	rel, err := s.Admin2.CreateRelease("admin", orStr(req.Note, "direct upsert"), map[string]any{req.Key: req.Value})
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"release": rel,
		"note": "已生成发布单（draft）；必须 approve → publish 才生效（安全路径）"})
}

func (s *Server) handleCfgReleaseCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Note  string         `json:"note"`
		Items map[string]any `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	rel, err := s.Admin2.CreateRelease("admin", req.Note, req.Items)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, rel)
}

func (s *Server) handleCfgReleaseList(w http.ResponseWriter, r *http.Request) {
	rels, err := s.Admin2.ListReleases(30)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"releases": rels, "config_version": s.Admin2.Version()})
}

func (s *Server) handleCfgReleaseGet(w http.ResponseWriter, r *http.Request) {
	rel, err := s.Admin2.GetRelease(r.PathValue("id"))
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, rel)
}

// handleCfgReleaseSimulate 重新计算影响模拟（只读，不改状态）。
func (s *Server) handleCfgReleaseSimulate(w http.ResponseWriter, r *http.Request) {
	rel, err := s.Admin2.GetRelease(r.PathValue("id"))
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"release_id": rel.ID, "simulation": rel.Simulation,
		"note": "模拟为线性估算，口径见参数 cost_formula / revenue_formula"})
}

func (s *Server) handleCfgReleaseApprove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Actor string `json:"actor"`
		Note  string `json:"note"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	rel, err := s.Admin2.Approve(r.PathValue("id"), orStr(req.Actor, "admin"), req.Note)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, rel)
}

func (s *Server) handleCfgReleaseCanary(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Pct   int    `json:"pct"`
		Actor string `json:"actor"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.Pct == 0 {
		req.Pct = 5
	}
	rel, err := s.Admin2.Canary(r.PathValue("id"), orStr(req.Actor, "admin"), req.Pct)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, rel)
}

func (s *Server) handleCfgReleasePublish(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Actor string `json:"actor"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	rel, err := s.Admin2.Publish(r.PathValue("id"), orStr(req.Actor, "admin"))
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"release": rel, "config_version": s.Admin2.Version(),
		"hot_reload": "配置已写入 config_parameters；学生端下一次请求即读到新值（无需重启）"})
}

func (s *Server) handleCfgReleaseRollback(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Actor  string `json:"actor"`
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	rel, err := s.Admin2.Rollback(r.PathValue("id"), orStr(req.Actor, "admin"), req.Reason)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"release": rel, "config_version": s.Admin2.Version()})
}

func (s *Server) handleCfgAudit(w http.ResponseWriter, r *http.Request) {
	logs, err := s.Admin2.AuditLog(100)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"audit": logs})
}

/* ---------- LLM ---------- */

func (s *Server) handleLLMProfiles(w http.ResponseWriter, r *http.Request) {
	ps, err := s.Admin2.Profiles()
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"profiles": ps,
		"note": "api_key 只存掩码；真实 key 走环境变量（api_key_env）"})
}

func (s *Server) handleLLMProfileCreate(w http.ResponseWriter, r *http.Request) {
	var p admin2.Profile
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	out, err := s.Admin2.CreateProfile(p)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleLLMRoutes GET /api/admin/llm/routes
//
// 返回两块：
//   - routes：admin2 既有路由表（兼容旧后台）；
//   - slots：关键槽位（P1/P2/KEYWORD_FAMILIAR）**实际解析结果**（provider/model/source/ok/error）；
//   - db_global_default / config_default_llm：优先级自查——DB 的 wf_global_default 会覆盖
//     server.json 的 workflow.defaults.llm（source 字段如实反映本次生效的是哪条）。
func (s *Server) handleLLMRoutes(w http.ResponseWriter, r *http.Request) {
	// routes 是老 admin2 路由表；它缺表/读失败不应该把「实际用哪个模型」一起挡住（这是自查主信息）。
	rs, routesErr := s.Admin2.Routes()
	routesError := ""
	if routesErr != nil {
		rs = []admin2.Route{}
		routesError = routesErr.Error()
	}
	slots := make([]llm.RouteResolution, 0, len(llm.KeyRouteSlots))
	if s.LLM != nil {
		for _, slot := range llm.KeyRouteSlots {
			slots = append(slots, s.LLM.ResolveRoute(slot))
		}
	}
	dbGlobal := ""
	if s.Store != nil {
		_ = s.Store.DB.QueryRow(`SELECT COALESCE(model_id,'') FROM wf_global_default WHERE id=1`).Scan(&dbGlobal)
	}
	configDefault := ""
	if s.Cfg != nil {
		configDefault = s.Cfg.Server().Workflow.Defaults["llm"]
	}
	payload := map[string]any{
		"routes":             rs,
		"slots":              slots,
		"tiers":              s.llmTierRoutes(),
		"db_global_default":  dbGlobal,
		"config_default_llm": configDefault,
		"source_note":        "优先级：SKU model_policy > node_binding > db_global(DB wf_global_default，覆盖 server.json) > config_default(server.json)；策略不可用回落全局并返回 model_fallback",
	}
	if routesError != "" {
		payload["routes_error"] = routesError
	}
	WriteJSON(w, http.StatusOK, payload)
}

func (s *Server) handleLLMRouteUpsert(w http.ResponseWriter, r *http.Request) {
	var rt admin2.Route
	if err := json.NewDecoder(r.Body).Decode(&rt); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	out, err := s.Admin2.UpsertRoute(rt)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleLLMUsage(w http.ResponseWriter, r *http.Request) {
	u, err := s.Admin2.LLMUsage()
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"usage": u})
}

/* ---------- 实验 ---------- */

func (s *Server) handleExpList(w http.ResponseWriter, r *http.Request) {
	exps, err := s.Admin2.ListExperiments()
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"experiments": exps})
}

func (s *Server) handleExpCreate(w http.ResponseWriter, r *http.Request) {
	var e admin2.Experiment
	if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	out, err := s.Admin2.CreateExperiment(e)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleExpStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Status string `json:"status"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	out, err := s.Admin2.SetStatus(r.PathValue("id"), req.Status)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleExpResults(w http.ResponseWriter, r *http.Request) {
	res, err := s.Admin2.Results(r.PathValue("id"))
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, res)
}

func (s *Server) handleExpAssign(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UnitID string `json:"unit_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	key, err := s.Admin2.TrackExposure(r.PathValue("id"), req.UnitID, "")
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"variant": key})
}

func (s *Server) handleExpConvert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		UnitID string `json:"unit_id"`
		Metric string `json:"metric"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if err := s.Admin2.TrackConversion(r.PathValue("id"), req.UnitID, req.Metric); err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

/* ---------- Prompt 版本 ---------- */

func (s *Server) handlePromptVersions(w http.ResponseWriter, r *http.Request) {
	vs, err := s.Admin2.PromptVersions()
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"versions": vs})
}

func (s *Server) handlePromptVersionsSeed(w http.ResponseWriter, r *http.Request) {
	n, err := s.Admin2.SeedPromptVersions(s.CfgDir + "/prompts")
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"registered": n})
}

func (s *Server) handlePromptSync(w http.ResponseWriter, r *http.Request) {
	diffs, err := admin2.VerifyPromptSync(s.CfgDir+"/prompts", s.CfgDir+"/prompts")
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"in_sync": len(diffs) == 0, "diffs": diffs,
		"note": "服务端只校验自身目录；镜像目录由部署脚本/CI 校验（本仓库 server/config 与 onekey/config 必须一致）"})
}

/* ---------- 字典 / 概览 / 种子 ---------- */

func (s *Server) handleMetricDict(w http.ResponseWriter, r *http.Request) {
	ms, err := s.Admin2.Metrics(r.URL.Query().Get("scope"))
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"metrics": ms})
}

func (s *Server) handleEventDict(w http.ResponseWriter, r *http.Request) {
	es, err := s.Admin2.Events()
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"events": es})
}

// handleOSOverview 后台总览（学生/职场/收入/AI 成本）。
func (s *Server) handleOSOverview(w http.ResponseWriter, r *http.Request) {
	ov, err := s.osOverview()
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, ov)
}

func (s *Server) handleOSSeed(w http.ResponseWriter, r *http.Request) {
	out, err := s.Admin2.SeedAll()
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) osOverview() (map[string]any, error) {
	db := s.Store.DB
	var students, activated, weeklyActive, brags, resumes, interviews int
	_ = db.QueryRow(`SELECT COUNT(1) FROM student_profiles`).Scan(&students)
	_ = db.QueryRow(`SELECT COUNT(1) FROM student_profiles WHERE onboarded_at<>''`).Scan(&activated)
	_ = db.QueryRow(`SELECT COUNT(DISTINCT account_id) FROM student_events WHERE occurred_at>=?`,
		nowMinusDays(7)).Scan(&weeklyActive)
	_ = db.QueryRow(`SELECT COUNT(1) FROM work_events WHERE status='active'`).Scan(&brags)
	_ = db.QueryRow(`SELECT COUNT(DISTINCT account_id) FROM resume_history`).Scan(&resumes)
	_ = db.QueryRow(`SELECT COUNT(DISTINCT account_id) FROM interview_sessions WHERE state='reported'`).Scan(&interviews)
	var aiCost float64
	var aiCalls int
	_ = db.QueryRow(`SELECT COALESCE(SUM(cost_usd_real),0),COUNT(1) FROM llm_calls WHERE created_at>=?`,
		nowMinusDays(30)).Scan(&aiCost, &aiCalls)
	var contacts, posts, openTasks int
	_ = db.QueryRow(`SELECT COUNT(1) FROM contacts`).Scan(&contacts)
	_ = db.QueryRow(`SELECT COUNT(1) FROM scheduled_posts WHERE status IN ('published','assisted_pending')`).Scan(&posts)
	_ = db.QueryRow(`SELECT COUNT(1) FROM ops_tasks WHERE status NOT IN ('done','skipped')`).Scan(&openTasks)

	// 职场版口径（现有产品，不因学生版改变）
	var digSessions, reviewReports, ivSessions int
	_ = db.QueryRow(`SELECT COUNT(1) FROM deep_digs`).Scan(&digSessions)
	_ = db.QueryRow(`SELECT COUNT(1) FROM review_reports`).Scan(&reviewReports)
	_ = db.QueryRow(`SELECT COUNT(1) FROM interview_sessions`).Scan(&ivSessions)

	// 商业口径（mock 通道；真实 IAP 接入后同表）
	var paidAccounts, purchases int
	var revenueUSD float64
	_ = db.QueryRow(`SELECT COUNT(DISTINCT account_id) FROM entitlements WHERE active=1`).Scan(&paidAccounts)
	_ = db.QueryRow(`SELECT COUNT(1), COALESCE(SUM(price_usd),0) FROM purchases WHERE state IN ('verified','pending')`).
		Scan(&purchases, &revenueUSD)

	return map[string]any{
		// 学生版
		"students": students, "activated": activated, "weekly_active": weeklyActive,
		"brags": brags, "resume_accounts": resumes, "interview_accounts": interviews,
		// 职场版
		"dig_sessions": digSessions, "review_reports": reviewReports, "interview_sessions": ivSessions,
		// 商业
		"paid_accounts": paidAccounts, "purchases": purchases, "revenue_usd_mock": revenueUSD,
		"plans": s.planCatalog(),
		// AI
		"ai_cost_usd_30d": aiCost, "ai_calls_30d": aiCalls,
		// 增长
		"contacts": contacts, "published_posts": posts, "open_tasks": openTasks,
		"config_version": s.Admin2.Version(),
		"generated_at":   timeNowUTC().Format(time.RFC3339),
	}, nil
}

// planCatalog 商业化 Plan 目录（价格来自 server.json pricing → 配置中心口径一致）。
func (s *Server) planCatalog() []map[string]any {
	var out []map[string]any
	raw := s.Cfg.Server().Pricing
	var doc struct {
		Table []struct {
			ID       string  `json:"id"`
			Name     string  `json:"name"`
			Kind     string  `json:"kind"`
			Period   string  `json:"period"`
			Price    string  `json:"price"`
			PriceNum float64 `json:"price_num"`
			Tier     string  `json:"tier"`
			Market   string  `json:"market"`
		} `json:"table"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return out
	}
	for _, t := range doc.Table {
		out = append(out, map[string]any{"id": t.ID, "name": t.Name, "kind": t.Kind, "period": t.Period,
			"price": t.Price, "price_num": t.PriceNum, "tier": t.Tier, "market": t.Market})
	}
	return out
}

func nowMinusDays(d int) string {
	return time.Now().UTC().AddDate(0, 0, -d).Format("2006-01-02")
}

var _ = strconv.Itoa
var _ = strings.TrimSpace
