// growthos_routes.go — Growth OS API（CRM / 内容工坊 / 排期发布 / 人工待办 / 收件箱 / 自动化 / 归因）。
// 边界（11 §1/§5）：assisted 平台永不自动登录；所有需要人的动作进 Human Task Center。
package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"pivotpath/server/internal/growthos"
)

func (s *Server) routesGrowthOS() {
	m := s.mux
	// CRM
	m.HandleFunc("GET /api/admin/growth/contacts", s.requireAdmin(s.handleGrowthContacts))
	m.HandleFunc("POST /api/admin/growth/contacts", s.requireAdmin(s.handleGrowthContactCreate))
	m.HandleFunc("POST /api/admin/growth/contacts/{email}/unsubscribe", s.requireAdmin(s.handleGrowthUnsubscribe))
	// Campaigns
	m.HandleFunc("GET /api/admin/growth/campaigns", s.requireAdmin(s.handleGrowthCampaigns))
	m.HandleFunc("POST /api/admin/growth/campaigns", s.requireAdmin(s.handleGrowthCampaignCreate))
	// Content Studio
	m.HandleFunc("POST /api/admin/growth/content/generate", s.requireAdmin(s.handleGrowthContentGenerate))
	m.HandleFunc("GET /api/admin/growth/content", s.requireAdmin(s.handleGrowthContentList))
	m.HandleFunc("POST /api/admin/growth/content/{id}/approve", s.requireAdmin(s.handleGrowthContentApprove))
	m.HandleFunc("POST /api/admin/growth/content/{id}/reject", s.requireAdmin(s.handleGrowthContentReject))
	// Schedule / publish
	// v7.0 Reddit 真实发布
	m.HandleFunc("GET /api/admin/growth/accounts", s.requireAdmin(s.handleGrowthAccounts))
	m.HandleFunc("POST /api/admin/growth/accounts/reddit", s.requireAdmin(s.handleGrowthRedditConnect))
	m.HandleFunc("GET /api/admin/growth/oauth/x/start", s.requireAdmin(s.handleGrowthXStart))
	m.HandleFunc("GET /api/admin/growth/oauth/x/callback", s.handleGrowthXCallback)
	m.HandleFunc("POST /api/admin/growth/accounts/{id}/test", s.requireAdmin(s.handleGrowthRedditTest))
	m.HandleFunc("POST /api/admin/growth/publish/run", s.requireAdmin(s.handleGrowthPublishRun))
	m.HandleFunc("GET /api/admin/growth/posts", s.requireAdmin(s.handleGrowthPosts))
	// v7.1 社区发现 + outreach
	m.HandleFunc("POST /api/admin/growth/discovery/scan", s.requireAdmin(s.handleGrowthDiscoveryScan))
	m.HandleFunc("GET /api/admin/growth/discovery", s.requireAdmin(s.handleGrowthDiscoveryList))
	m.HandleFunc("POST /api/admin/growth/discovery/manual", s.requireAdmin(s.handleGrowthDiscoveryManual))
	m.HandleFunc("POST /api/admin/growth/outreach/draft", s.requireAdmin(s.handleGrowthOutreachDraft))
	m.HandleFunc("GET /api/admin/growth/outreach", s.requireAdmin(s.handleGrowthOutreachList))
	m.HandleFunc("POST /api/admin/growth/outreach/{id}/send", s.requireAdmin(s.handleGrowthOutreachSend))
	m.HandleFunc("POST /api/admin/growth/outreach/unsubscribe", s.requireAdmin(s.handleGrowthUnsubscribeEmail))
	m.HandleFunc("GET /api/admin/growth/outreach/suppressions", s.requireAdmin(s.handleGrowthSuppressions))
	m.HandleFunc("POST /api/admin/growth/email/send", s.requireAdmin(s.handleGrowthEmailSend))
	m.HandleFunc("GET /api/admin/growth/email/sends", s.requireAdmin(s.handleGrowthEmailSends))
	m.HandleFunc("POST /api/admin/growth/discovery/feed", s.requireAdmin(s.handleGrowthDiscoverFeed))
	m.HandleFunc("GET /api/admin/growth/posts/{id}/assisted", s.requireAdmin(s.handleGrowthAssistedKit))
	m.HandleFunc("POST /api/admin/growth/posts/{id}/verify", s.requireAdmin(s.handleGrowthRecordLive))
	m.HandleFunc("POST /api/admin/growth/schedule", s.requireAdmin(s.handleGrowthSchedule))
	m.HandleFunc("POST /api/admin/growth/publish/{id}", s.requireAdmin(s.handleGrowthPublish))
	// Human Task Center
	m.HandleFunc("GET /api/admin/tasks", s.requireAdmin(s.handleTaskList))
	m.HandleFunc("POST /api/admin/tasks", s.requireAdmin(s.handleTaskCreate))
	m.HandleFunc("GET /api/admin/tasks/{id}/events", s.requireAdmin(s.handleTaskEvents))
	m.HandleFunc("POST /api/admin/tasks/{id}/claim", s.requireAdmin(s.handleTaskAction("claim")))
	m.HandleFunc("POST /api/admin/tasks/{id}/complete", s.requireAdmin(s.handleTaskAction("complete")))
	m.HandleFunc("POST /api/admin/tasks/{id}/skip", s.requireAdmin(s.handleTaskAction("skip")))
	m.HandleFunc("POST /api/admin/tasks/{id}/snooze", s.requireAdmin(s.handleTaskAction("snooze")))
	// Inbox
	m.HandleFunc("GET /api/admin/growth/inbox", s.requireAdmin(s.handleInboxList))
	m.HandleFunc("POST /api/admin/growth/inbox", s.requireAdmin(s.handleInboxCreate))
	m.HandleFunc("GET /api/admin/growth/inbox/{id}", s.requireAdmin(s.handleInboxGet))
	m.HandleFunc("POST /api/admin/growth/inbox/{id}/draft", s.requireAdmin(s.handleInboxDraft))
	m.HandleFunc("POST /api/admin/growth/inbox/{id}/reply", s.requireAdmin(s.handleInboxReply))
	m.HandleFunc("POST /api/admin/growth/inbox/{id}/auto-reply", s.requireAdmin(s.handleInboxAutoReply))
	// Automations / analytics
	m.HandleFunc("GET /api/admin/growth/automations", s.requireAdmin(s.handleAutomationList))
	m.HandleFunc("POST /api/admin/growth/automations", s.requireAdmin(s.handleAutomationCreate))
	m.HandleFunc("POST /api/admin/growth/automations/trigger", s.requireAdmin(s.handleAutomationTrigger))
	m.HandleFunc("GET /api/admin/growth/analytics", s.requireAdmin(s.handleGrowthAnalytics))
	// 页面表单动作（Human Task Center + 内容工坊）
	m.HandleFunc("POST /admin/os/task/{id}/{action}", s.handleOSTaskAction)
	m.HandleFunc("POST /admin/os/growth/generate", s.handleOSGrowthGenerate)
	m.HandleFunc("POST /admin/os/growth/content/{id}/approve", s.handleOSGrowthApprove)
	m.HandleFunc("POST /admin/os/growth/content/{id}/schedule", s.handleOSGrowthSchedule)
}

func (s *Server) writeGrowthOSErr(w http.ResponseWriter, err error) {
	if code, msg, ok := growthos.AsErr(err); ok {
		status := http.StatusBadRequest
		switch code {
		case "NOT_FOUND":
			status = http.StatusNotFound
		case "COMPLIANCE_BLOCKED":
			status = http.StatusForbidden
		}
		WriteErr(w, status, code, msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
}

/* ---------- CRM ---------- */

func (s *Server) handleGrowthContacts(w http.ResponseWriter, r *http.Request) {
	items, err := s.GrowthOS.ListContacts(r.URL.Query().Get("segment"), 200)
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	total, _ := s.GrowthOS.CountContacts(r.URL.Query().Get("segment"))
	WriteJSON(w, http.StatusOK, map[string]any{"contacts": items, "count": len(items), "total": total})
}

func (s *Server) handleGrowthContactCreate(w http.ResponseWriter, r *http.Request) {
	var in growthos.ContactInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	c, err := s.GrowthOS.CreateContact(in)
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, c)
}

func (s *Server) handleGrowthUnsubscribe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if err := s.GrowthOS.Unsubscribe(r.PathValue("email"), req.Reason); err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "email": r.PathValue("email"),
		"note": "已进入抑制名单：此后不再产生任何营销动作"})
}

/* ---------- Campaigns ---------- */

func (s *Server) handleGrowthCampaigns(w http.ResponseWriter, r *http.Request) {
	items, err := s.GrowthOS.ListCampaigns()
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"campaigns": items})
}

func (s *Server) handleGrowthCampaignCreate(w http.ResponseWriter, r *http.Request) {
	var in growthos.CampaignInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	c, err := s.GrowthOS.CreateCampaign(in)
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, c)
}

/* ---------- Content ---------- */

func (s *Server) handleGrowthContentGenerate(w http.ResponseWriter, r *http.Request) {
	var b growthos.ContentBrief
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	items, err := s.GrowthOS.GenerateContent(r.Context(), b)
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"variants": items,
		"note": "合规 lint 命中承诺词 → 状态 pending（人工必审）；email 缺退订说明会被标 flag"})
}

func (s *Server) handleGrowthContentList(w http.ResponseWriter, r *http.Request) {
	items, err := s.GrowthOS.ListContent(r.URL.Query().Get("campaign"), r.URL.Query().Get("status"))
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"content": items})
}

func (s *Server) handleGrowthContentApprove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Actor string `json:"actor"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	c, err := s.GrowthOS.ApproveContent(r.PathValue("id"), orStr(req.Actor, "admin"))
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, c)
}

func (s *Server) handleGrowthContentReject(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Actor  string `json:"actor"`
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	c, err := s.GrowthOS.RejectContent(r.PathValue("id"), orStr(req.Actor, "admin"), req.Reason)
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, c)
}

/* ---------- Schedule / publish ---------- */

func (s *Server) handleGrowthSchedule(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ContentID   string `json:"content_id"`
		Platform    string `json:"platform"`
		ScheduledAt string `json:"scheduled_at"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	p, err := s.GrowthOS.Schedule(req.ContentID, req.Platform, req.ScheduledAt)
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, p)
}

func (s *Server) handleGrowthPublish(w http.ResponseWriter, r *http.Request) {
	p, err := s.GrowthOS.PublishPost(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"post": p,
		"note": "direct（x/email）已发布；assisted（reddit/tiktok/linkedin/instagram）生成人工待办，不自动登录平台"})
}

/* ---------- Human Task Center ---------- */

func (s *Server) handleTaskList(w http.ResponseWriter, r *http.Request) {
	items, err := s.GrowthOS.ListTasks(r.URL.Query().Get("status"))
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"tasks": items})
}

func (s *Server) handleTaskCreate(w http.ResponseWriter, r *http.Request) {
	var in growthos.TaskInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	t, err := s.GrowthOS.CreateTask(in)
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, t)
}

func (s *Server) handleTaskEvents(w http.ResponseWriter, r *http.Request) {
	items, err := s.GrowthOS.TaskEvents(r.PathValue("id"))
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"events": items})
}

func (s *Server) handleTaskAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Actor   string `json:"actor"`
			LiveURL string `json:"live_url"`
			Reason  string `json:"reason"`
			Until   string `json:"until"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		actor := orStr(req.Actor, "admin")
		id := r.PathValue("id")
		var (
			t   *growthos.Task
			err error
		)
		switch action {
		case "claim":
			t, err = s.GrowthOS.ClaimTask(id, actor)
		case "complete":
			t, err = s.GrowthOS.CompleteTask(id, actor, req.LiveURL)
		case "skip":
			t, err = s.GrowthOS.SkipTask(id, actor, req.Reason)
		case "snooze":
			t, err = s.GrowthOS.SnoozeTask(id, actor, req.Until)
		}
		if err != nil {
			s.writeGrowthOSErr(w, err)
			return
		}
		WriteJSON(w, http.StatusOK, t)
	}
}

// handleOSTaskAction 页面表单（redirect 回任务中心）。
func (s *Server) handleOSTaskAction(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	id := r.PathValue("id")
	action := r.PathValue("action")
	var err error
	switch action {
	case "claim":
		_, err = s.GrowthOS.ClaimTask(id, "admin")
	case "complete":
		_, err = s.GrowthOS.CompleteTask(id, "admin", r.FormValue("live_url"))
	case "skip":
		_, err = s.GrowthOS.SkipTask(id, "admin", r.FormValue("reason"))
	}
	if err != nil {
		s.renderOSFlash(w, "tasks", action+" 失败："+err.Error())
		return
	}
	if action == "complete" {
		s.track("", "", "admin_task_completed", map[string]any{"feature": "task", "task_type": id})
	}
	s.renderOSFlash(w, "tasks", action+" 成功")
}

/* ---------- 页面表单（Growth） ---------- */

func (s *Server) handleOSGrowthGenerate(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	_, err := s.GrowthOS.GenerateContent(r.Context(), growthos.ContentBrief{
		Platform: orStr(r.FormValue("platform"), "x"),
		Goal:     r.FormValue("goal"),
		Audience: r.FormValue("audience"),
		Brief:    r.FormValue("brief"),
		Variants: 3,
	})
	if err != nil {
		s.renderOSFlash(w, "growth", "生成失败："+err.Error())
		return
	}
	s.renderOSFlash(w, "growth", "已生成 3 版内容（合规 lint 已跑；命中承诺词会标 pending）")
}

func (s *Server) handleOSGrowthApprove(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	if _, err := s.GrowthOS.ApproveContent(r.PathValue("id"), "admin"); err != nil {
		s.renderOSFlash(w, "growth", "审批失败："+err.Error())
		return
	}
	s.renderOSFlash(w, "growth", "内容已通过审批")
}

func (s *Server) handleOSGrowthSchedule(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	platform := r.FormValue("platform")
	if platform == "" {
		platform = "x"
	}
	if _, err := s.GrowthOS.Schedule(r.PathValue("id"), platform, r.FormValue("at")); err != nil {
		s.renderOSFlash(w, "growth", "排期失败："+err.Error())
		return
	}
	s.renderOSFlash(w, "growth", "已排期；到点发布（assisted 平台会生成人工待办）")
}

/* ---------- Inbox ---------- */

func (s *Server) handleInboxList(w http.ResponseWriter, r *http.Request) {
	items, err := s.GrowthOS.ListThreads(r.URL.Query().Get("status"), 100)
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"threads": items})
}

func (s *Server) handleInboxCreate(w http.ResponseWriter, r *http.Request) {
	var in growthos.ThreadInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	t, err := s.GrowthOS.CreateThread(in)
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, t)
}

func (s *Server) handleInboxGet(w http.ResponseWriter, r *http.Request) {
	t, err := s.GrowthOS.GetThread(r.PathValue("id"))
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, t)
}

func (s *Server) handleInboxDraft(w http.ResponseWriter, r *http.Request) {
	draft, err := s.GrowthOS.DraftReply(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"draft": draft,
		"note": "草稿需人工确认；退款/法律/签证类不自动发送"})
}

func (s *Server) handleInboxReply(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Body  string `json:"body"`
		Actor string `json:"actor"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	t, err := s.GrowthOS.Reply(r.PathValue("id"), req.Body, orStr(req.Actor, "admin"))
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, t)
}

func (s *Server) handleInboxAutoReply(w http.ResponseWriter, r *http.Request) {
	t, err := s.GrowthOS.AutoReply(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, t)
}

/* ---------- Automations / analytics ---------- */

func (s *Server) handleAutomationList(w http.ResponseWriter, r *http.Request) {
	rules, err := s.GrowthOS.ListRules()
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"rules": rules})
}

func (s *Server) handleAutomationCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string         `json:"name"`
		Trigger    string         `json:"trigger"`
		Conditions map[string]any `json:"conditions"`
		Actions    []string       `json:"actions"`
		FreqCap    int            `json:"freq_cap_week"`
		Enabled    bool           `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	r0, err := s.GrowthOS.CreateRule(req.Name, req.Trigger, req.Conditions, req.Actions, req.FreqCap, req.Enabled)
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, r0)
}

func (s *Server) handleAutomationTrigger(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Trigger   string `json:"trigger"`
		SubjectID string `json:"subject_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	n, err := s.GrowthOS.Trigger(r.Context(), req.Trigger, req.SubjectID)
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"applied": n})
}

func (s *Server) handleGrowthAnalytics(w http.ResponseWriter, r *http.Request) {
	a, err := s.GrowthOS.Analytics()
	if err != nil {
		s.writeGrowthOSErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, a)
}

/* ---------- v7.0 Reddit 发布 ---------- */

func (s *Server) handleGrowthAccounts(w http.ResponseWriter, r *http.Request) {
	rows, err := s.GrowthOS.ListRedditAccounts()
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"accounts": rows})
}

func (s *Server) handleGrowthRedditConnect(w http.ResponseWriter, r *http.Request) {
	var in growthos.RedditConnectInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	v, err := s.GrowthOS.ConnectReddit(r.Context(), in)
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleGrowthRedditTest(w http.ResponseWriter, r *http.Request) {
	v, err := s.GrowthOS.TestRedditAccount(r.Context(), r.PathValue("id"))
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleGrowthPublishRun(w http.ResponseWriter, r *http.Request) {
	due, err := s.GrowthOS.DuePosts(time.Now().UTC(), 20)
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	type result struct {
		ID      string `json:"id"`
		Status  string `json:"status"`
		LiveURL string `json:"live_url"`
		Error   string `json:"error"`
	}
	out := make([]result, 0, len(due))
	for _, p := range due {
		post, err := s.GrowthOS.PublishPost(r.Context(), p.ID)
		rr := result{ID: p.ID}
		if err != nil {
			rr.Status = "failed"
			rr.Error = err.Error()
		} else {
			rr.Status = post.Status
			rr.LiveURL = post.LiveURL
		}
		out = append(out, rr)
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ran": len(due), "results": out})
}

func (s *Server) handleGrowthPosts(w http.ResponseWriter, r *http.Request) {
	rows, err := s.GrowthOS.ListPosts(r.URL.Query().Get("status"), 100)
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"posts": rows})
}

func (s *Server) handleGrowthAssistedKit(w http.ResponseWriter, r *http.Request) {
	kit, err := s.GrowthOS.AssistedKitFor(r.PathValue("id"))
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, kit)
}

func (s *Server) handleGrowthRecordLive(w http.ResponseWriter, r *http.Request) {
	var req struct {
		LiveURL string `json:"live_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	p, err := s.GrowthOS.RecordLiveURL(r.Context(), r.PathValue("id"), req.LiveURL)
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, p)
}

/* ---------- v7.1 社区发现 / outreach ---------- */

func (s *Server) handleGrowthDiscoveryScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query     string   `json:"query"`
		Platforms []string `json:"platforms"`
		Limit     int      `json:"limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Query) == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "query 必填")
		return
	}
	if len(req.Platforms) == 0 {
		req.Platforms = []string{"reddit", "hackernews"}
	}
	client := growthos.NewDiscoveryClient()
	all := []growthos.Opportunity{}
	errs := []string{}
	for _, p := range req.Platforms {
		var opps []growthos.Opportunity
		var err error
		switch strings.ToLower(p) {
		case "reddit":
			opps, err = client.DiscoverReddit(r.Context(), req.Query, req.Limit)
		case "hackernews", "hn":
			opps, err = client.DiscoverHN(r.Context(), req.Query, req.Limit)
		default:
			errs = append(errs, "不支持的平台："+p)
			continue
		}
		if err != nil {
			errs = append(errs, p+": "+err.Error())
			continue
		}
		all = append(all, opps...)
	}
	saved, err := s.GrowthOS.SaveOpportunities(all)
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"found": len(all), "saved": saved, "errors": errs})
}

func (s *Server) handleGrowthDiscoveryList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.GrowthOS.ListOpportunities(r.URL.Query().Get("platform"), 100)
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"opportunities": rows})
}

func (s *Server) handleGrowthDiscoveryManual(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Platform  string `json:"platform"`
		Community string `json:"community"`
		SourceURL string `json:"source_url"`
		Contact   string `json:"contact"`
		Note      string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	o, err := s.GrowthOS.AddOpportunityManual(req.Platform, req.Community, req.SourceURL, req.Contact, req.Note)
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, o)
}

func (s *Server) handleGrowthOutreachDraft(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OpportunityID string `json:"opportunity_id"`
		Channel       string `json:"channel"`
		Goal          string `json:"goal"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	o, err := s.GrowthOS.DraftOutreach(r.Context(), req.OpportunityID, req.Channel, req.Goal)
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, o)
}

func (s *Server) handleGrowthOutreachList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.GrowthOS.ListOutreach(r.URL.Query().Get("status"), 100)
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"outreach": rows})
}

func (s *Server) handleGrowthOutreachSend(w http.ResponseWriter, r *http.Request) {
	o, err := s.GrowthOS.SendOrCopyOutreach(r.Context(), r.PathValue("id"))
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, o)
}

func (s *Server) handleGrowthUnsubscribeEmail(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email  string `json:"email"`
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	if err := s.GrowthOS.Suppress(req.Email, req.Reason); err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"email": strings.ToLower(req.Email), "suppressed": true})
}

func (s *Server) handleGrowthSuppressions(w http.ResponseWriter, r *http.Request) {
	rows, err := s.GrowthOS.ListSuppressions()
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"suppressions": rows})
}

func (s *Server) handleGrowthDiscoverFeed(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FeedURL string `json:"feed_url"`
		PageURL string `json:"page_url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || (req.FeedURL == "" && req.PageURL == "") {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "feed_url 或 page_url 必填")
		return
	}
	dc := growthos.NewDiscoveryClient()
	emails := []string{}
	feedURL := req.FeedURL
	if req.PageURL != "" {
		e, feeds, err := dc.FindContacts(r.Context(), req.PageURL)
		if err != nil {
			writeGrowthErr(w, growthos.Err("UPSTREAM", err.Error()))
			return
		}
		emails = e
		if feedURL == "" && len(feeds) > 0 {
			feedURL = feeds[0]
		}
	}
	if feedURL == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "未在页面找到 RSS，请直接给 feed_url")
		return
	}
	feed, err := dc.FetchFeed(r.Context(), feedURL)
	if err != nil {
		writeGrowthErr(w, growthos.Err("UPSTREAM", err.Error()))
		return
	}
	saved, err := s.GrowthOS.SaveBlogOpportunities(feed, emails, feedURL)
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"feed": feed.Title, "items": len(feed.Items), "saved": saved, "emails": emails})
}

func (s *Server) handleGrowthEmailSend(w http.ResponseWriter, r *http.Request) {
	var in struct{ To, Subject, Body string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	out, err := s.GrowthOS.SendEmail(in.To, in.Subject, in.Body)
	if err != nil {
		if ce, ok := err.(*growthos.CodedError); ok {
			status := http.StatusBadRequest
			if ce.Code == "PROVIDER_NOT_CONFIGURED" {
				status = http.StatusNotImplemented
			}
			WriteErr(w, status, ce.Code, ce.Msg)
			return
		}
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleGrowthEmailSends(w http.ResponseWriter, r *http.Request) {
	rows, err := s.GrowthOS.ListEmailSends(100)
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"sends": rows})
}

func (s *Server) handleGrowthXStart(w http.ResponseWriter, r *http.Request) {
	redirect := r.URL.Query().Get("redirect")
	if redirect == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		redirect = scheme + "://" + r.Host + "/api/admin/growth/oauth/x/callback"
	}
	u, err := s.GrowthOS.XStartURL(redirect)
	if err != nil {
		if ce, ok := err.(*growthos.CodedError); ok {
			status := http.StatusBadRequest
			if ce.Code == "PROVIDER_NOT_CONFIGURED" {
				status = http.StatusNotImplemented
			}
			WriteErr(w, status, ce.Code, ce.Msg)
			return
		}
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"auth_url": u, "redirect_uri": redirect})
}

func (s *Server) handleGrowthXCallback(w http.ResponseWriter, r *http.Request) {
	state, code := r.URL.Query().Get("state"), r.URL.Query().Get("code")
	if state == "" || code == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 state/code")
		return
	}
	if _, err := s.GrowthOS.XCallback(r.Context(), state, code); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	http.Redirect(w, r, "/admin/os/growth", http.StatusFound)
}
