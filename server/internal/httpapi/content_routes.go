// content_routes.go — Content Intelligence Engine 的管理页与 API（真实数据，不是壳）。
package httpapi

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	"pivotpath/server/internal/contentintel"
)

func (s *Server) routesContent() {
	m := s.mux
	// API
	m.HandleFunc("POST /api/admin/content/sources", s.requireAdmin(s.handleCIESourceAdd))
	m.HandleFunc("GET /api/admin/content/sources", s.requireAdmin(s.handleCIESources))
	m.HandleFunc("POST /api/admin/content/trends/refresh", s.requireAdmin(s.handleCIERefresh))
	m.HandleFunc("GET /api/admin/content/trends", s.requireAdmin(s.handleCIETrends))
	m.HandleFunc("POST /api/admin/content/clusters/{id}/angles", s.requireAdmin(s.handleCIEAngles))
	m.HandleFunc("POST /api/admin/content/candidates", s.requireAdmin(s.handleCIECandidate))
	m.HandleFunc("POST /api/admin/content/candidates/{id}/generate", s.requireAdmin(s.handleCIEGenerate))
	m.HandleFunc("POST /api/admin/content/candidates/{id}/approve", s.requireAdmin(s.handleCIEApprove))
	m.HandleFunc("POST /api/admin/content/candidates/{id}/reject", s.requireAdmin(s.handleCIEReject))
	m.HandleFunc("POST /api/admin/content/candidates/{id}/push", s.requireAdmin(s.handleCIEPush))
	m.HandleFunc("POST /api/admin/content/candidates/{id}/performance", s.requireAdmin(s.handleCIEPerformance))
	m.HandleFunc("GET /api/admin/content/candidates/{id}/performance", s.requireAdmin(s.handleCIEPerformanceList))
	m.HandleFunc("POST /api/admin/content/f5bot/ingest", s.requireAdmin(s.handleF5BotIngestAPI))

	// Pages
	// v9.0.4：旧雷达 URL 301 到内容中心
	m.HandleFunc("GET /admin/content/radar", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin/content?tab=trends", http.StatusMovedPermanently)
	})
	m.HandleFunc("GET /admin/content/clusters/{id}", s.handleCIEClusterPage)
	m.HandleFunc("POST /admin/content/select", s.handleCIESelectForm)
	m.HandleFunc("POST /admin/content/approve", s.handleCIEApproveForm)
	m.HandleFunc("POST /admin/content/push", s.handleCIEPushForm)
	m.HandleFunc("POST /admin/content/refresh", s.handleCIERefreshForm)
	m.HandleFunc("POST /admin/content/sources", s.handleCIESourceForm)
	m.HandleFunc("POST /admin/content/bootstrap", s.handleCIEBootstrapForm)
	m.HandleFunc("POST /api/admin/content/sources/bootstrap", s.requireAdmin(s.handleCIEBootstrapAPI))
}

/* ---------- API ---------- */

func (s *Server) handleCIESourceAdd(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, Type, URL string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	src, err := s.CIE.AddSource(in.Name, in.Type, in.URL)
	if err != nil {
		writeCIEErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, src)
}

func (s *Server) handleCIESources(w http.ResponseWriter, r *http.Request) {
	rows, err := s.CIE.ListSources()
	if err != nil {
		writeCIEErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"sources": rows})
}

func (s *Server) handleCIERefresh(w http.ResponseWriter, r *http.Request) {
	saved, errs := s.CIE.Refresh(r.Context())
	WriteJSON(w, http.StatusOK, map[string]any{"saved": saved, "errors": errs})
}

func (s *Server) handleCIETrends(w http.ResponseWriter, r *http.Request) {
	clusters, err := s.CIE.Cluster(r.Context(), windowOf(r.URL.Query().Get("window")))
	if err != nil {
		writeCIEErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"clusters": clusters})
}

func (s *Server) handleCIEAngles(w http.ResponseWriter, r *http.Request) {
	angles, err := s.CIE.Angles(r.PathValue("id"))
	if err != nil {
		writeCIEErr(w, err)
		return
	}
	s.track("", "", "content_generated", map[string]any{"feature": "content", "cluster_id": r.PathValue("id"), "angles": len(angles)})
	WriteJSON(w, http.StatusOK, map[string]any{"angles": angles})
}

func (s *Server) handleCIECandidate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ClusterID string `json:"cluster_id"`
		AngleID   string `json:"angle_id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	c, err := s.CIE.SelectAngle(body.ClusterID, body.AngleID)
	if err != nil {
		writeCIEErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, c)
}

func (s *Server) handleCIEGenerate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Platforms []string `json:"platforms"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	vs, err := s.CIE.GenerateFor(r.PathValue("id"), in.Platforms)
	if err != nil {
		writeCIEErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"variants": vs})
}

func (s *Server) handleCIEApprove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		VariantID string `json:"variant_id"`
		Title     string `json:"title"`
		Body      string `json:"body"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	if err := s.CIE.Approve(r.PathValue("id"), in.VariantID, in.Title, in.Body); err != nil {
		writeCIEErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"status": "approved"})
}

func (s *Server) handleCIEReject(w http.ResponseWriter, r *http.Request) {
	var in struct {
		VariantID string `json:"variant_id"`
		Reason    string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	if err := s.CIE.Reject(r.PathValue("id"), in.VariantID, in.Reason); err != nil {
		writeCIEErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"status": "rejected"})
}

func (s *Server) handleCIEPush(w http.ResponseWriter, r *http.Request) {
	var in struct {
		VariantID   string `json:"variant_id"`
		Platform    string `json:"platform"`
		Subreddit   string `json:"subreddit"`
		ScheduledAt string `json:"scheduled_at"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	out, err := s.CIE.Push(r.PathValue("id"), in.VariantID, in.Platform, in.Subreddit, in.ScheduledAt)
	if err != nil {
		writeCIEErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

/* ---------- Pages ---------- */

func (s *Server) handleCIERadarPage(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	clusters, err := s.CIE.Cluster(r.Context(), windowOf(r.URL.Query().Get("window")))
	sources, _ := s.CIE.ListSources()
	var b strings.Builder
	b.WriteString(`<!doctype html><meta charset="utf-8"><title>内容雷达</title><style>
body{background:#F5F7FB;color:#0F172A;font:14px -apple-system,system-ui;margin:0;padding:24px}
a{color:#2563EB}.card{background:#FFFFFF;border:1px solid #E2E8F0;border-radius:12px;padding:14px;margin:12px 0}
.tag{display:inline-block;padding:2px 8px;border-radius:999px;background:#F1F5F9;margin-right:6px;font-size:12px}
.hi{background:#FEE2E2;color:#991B1B;padding:2px 8px;border-radius:999px}.btn{background:#2563EB;color:#fff;border:0;border-radius:8px;padding:6px 10px;cursor:pointer;text-decoration:none;display:inline-block}
input,select{background:#FFFFFF;color:#0F172A;border:1px solid #CBD5E1;border-radius:8px;padding:6px}</style>
<div style="margin-bottom:10px"><a href="/admin">← 运营后台</a></div>` + adminNav("content") + `<h1>内容雷达</h1>`)
	fmt.Fprintf(&b, `<div class="card"><form method="post" action="/admin/content/sources">
<input name="name" placeholder="来源名" required> <select name="type"><option>rss</option><option>reddit</option><option>hn</option></select>
<input name="url" placeholder="feed URL / r/college / 关键词" size="40" required> <button class="btn">添加来源</button></form>
<form method="post" action="/admin/content/refresh" style="margin-top:8px"><button class="btn">立即抓取</button>
<a href="/admin/content/radar?window=24h">24h</a> · <a href="/admin/content/radar?window=7d">7d</a></div>`)
	if len(sources) == 0 {
		b.WriteString(`<div class="card"><h3>先从推荐来源开始</h3><div class="muted">还没有任何来源。一键添加下面 3 个公开来源并抓取：</div>`)
		for _, r := range contentintel.RecommendedSources() {
			fmt.Fprintf(&b, `<div style="margin:8px 0">• <b>%s</b> <span class="tag">%s</span><div class="muted">%s</div></div>`,
				html.EscapeString(r.Name), r.Type, html.EscapeString(r.Note))
		}
		b.WriteString(`<form method="post" action="/admin/content/bootstrap"><button class="btn">全部添加并抓取</button></form></div>`)
	} else if err != nil {
		fmt.Fprintf(&b, `<div class="card"><b>还没有可用的热点簇</b><div class="muted">已有 %d 个来源，点「立即抓取」刷新；若仍为空，检查网络或来源地址。</div>
<form method="post" action="/admin/content/refresh" style="margin-top:8px"><button class="btn">立即抓取</button></form></div>`, len(sources))
	} else {
		for _, c := range clusters {
			fmt.Fprintf(&b, `<div class="card"><b>%s</b> <span class="tag">score %d</span><span class="tag">%s</span><span class="tag risk %s">risk</span>
<div>%s</div><div style="color:#475569">%s</div>
<div style="margin-top:6px">来源 %d · 条目 %d · <a href="/admin/content/clusters/%s">生成 5 个角度 →</a></div></div>`,
				html.EscapeString(c.Title), c.Score, c.Confidence, c.Risk, html.EscapeString(c.WhyNow),
				html.EscapeString(c.Summary), len(c.Sources), c.Count, c.ID)
		}
	}
	b.WriteString(`<div class="card"><h3>发布任务（publish jobs）</h3>`)
	if posts, perr := s.GrowthOS.ListPosts("", 20); perr == nil && len(posts) > 0 {
		b.WriteString(`<table><tr><th>状态</th><th>平台</th><th>板块</th><th>计划时间</th><th>live URL</th></tr>`)
		for _, p := range posts {
			live := "—"
			if p.LiveURL != "" {
				live = `<a href="` + html.EscapeString(p.LiveURL) + `" target="_blank">打开</a>`
			}
			fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>`,
				html.EscapeString(p.Status), html.EscapeString(p.Platform), html.EscapeString(p.Subreddit),
				html.EscapeString(p.ScheduledAt), live)
		}
		b.WriteString(`</table>`)
	} else {
		b.WriteString(`<div class="muted">还没有发布任务：在候选页点「批准」→「推入工作流」后这里会出现 job。</div>`)
	}
	b.WriteString(`</div></main></body>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) handleCIEClusterPage(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	id := r.PathValue("id")
	angles, err := s.CIE.Angles(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var b strings.Builder
	b.WriteString(`<!doctype html><meta charset="utf-8"><title>角度板</title><style>
body{background:#F5F7FB;color:#0F172A;font:14px -apple-system,system-ui;padding:24px}
.card{background:#FFFFFF;border:1px solid #E2E8F0;border-radius:12px;padding:14px;margin:12px 0}
.btn{background:#2563EB;color:#fff;border:0;border-radius:8px;padding:6px 10px;cursor:pointer}.tag{background:#F1F5F9;padding:2px 8px;border-radius:999px;font-size:12px;margin-right:6px}</style>
<div style="margin-bottom:10px"><a href="/admin">← 运营后台</a> · <a href="/admin/content/radar">内容雷达</a></div>` + adminNav("content") + `<h1>角度板</h1>`)
	fmt.Fprintf(&b, `<p><a href="/admin/content/radar">← 回雷达</a></p>`)
	for _, a := range angles {
		fmt.Fprintf(&b, `<div class="card"><span class="tag">%s</span><b>%s</b>
<div style="color:#475569;margin:6px 0">why it travels: %s</div>
<div>proof: %s · risk %s · novelty %d</div>
<form method="post" action="/admin/content/select" style="margin-top:8px">
<input type="hidden" name="cluster_id" value="%s"><input type="hidden" name="angle_id" value="%s">
<button class="btn">选这个角度</button></form></div>`,
			html.EscapeString(a.Angle), html.EscapeString(a.Hook), html.EscapeString(a.WhyTravels),
			html.EscapeString(strings.Join(a.ProofNeeded, "；")), a.Risk, a.Novelty, id, a.ID)
	}
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) handleCIESelectForm(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	c, err := s.CIE.SelectAngle(r.FormValue("cluster_id"), r.FormValue("angle_id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	vs, err := s.CIE.Generate(c.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.renderCandidate(w, c, vs, "")
}

func (s *Server) handleCIEApproveForm(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if err := s.CIE.Approve(r.FormValue("candidate_id"), r.FormValue("variant_id"), "", ""); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.track("", "", "content_approved", map[string]any{"candidate_id": r.FormValue("candidate_id")})
	http.Redirect(w, r, "/admin/content?tab=candidates&approved=1", http.StatusFound)
}

func (s *Server) handleCIEPushForm(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	out, err := s.CIE.Push(r.FormValue("candidate_id"), r.FormValue("variant_id"),
		r.FormValue("platform"), r.FormValue("subreddit"), "")
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.track("", "", "content_published", map[string]any{"candidate_id": r.FormValue("candidate_id"), "platform": r.FormValue("platform")})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, `<meta charset="utf-8"><body style="background:#F5F7FB;color:#0F172A;font:14px system-ui;padding:24px">
<h1>已推入工作流</h1><pre>%s</pre><p><a style="color:#2563EB" href="/admin/content/radar">回内容雷达</a></p></body>`,
		html.EscapeString(fmt.Sprintf("%v", out)))
}

func (s *Server) handleCIERefreshForm(w http.ResponseWriter, r *http.Request) {
	saved, errs := s.CIE.Refresh(r.Context())
	s.track("", "", "source_fetched", map[string]any{"saved": saved, "errors": len(errs), "first_error": func() string {
		if len(errs) > 0 {
			return errs[0]
		}
		return ""
	}()})
	http.Redirect(w, r, fmt.Sprintf("/admin/content?tab=trends&refreshed=%d", saved), http.StatusFound)
}

func (s *Server) handleCIESourceForm(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	_, _ = s.CIE.AddSource(r.FormValue("name"), r.FormValue("type"), r.FormValue("url"))
	http.Redirect(w, r, "/admin/content?tab=trends", http.StatusFound)
}

func (s *Server) renderCandidate(w http.ResponseWriter, c *contentintel.Candidate, vs []contentintel.Variant, msg string) {
	var b strings.Builder
	b.WriteString(`<!doctype html><meta charset="utf-8"><title>候选</title><style>
body{background:#F5F7FB;color:#0F172A;font:14px -apple-system,system-ui;padding:24px}
.card{background:#FFFFFF;border:1px solid #E2E8F0;border-radius:12px;padding:14px;margin:12px 0}
.btn{background:#2563EB;color:#fff;border:0;border-radius:8px;padding:6px 10px;cursor:pointer}
.rej{background:#DC2626;color:#fff}.tag{background:#F1F5F9;padding:2px 8px;border-radius:999px;font-size:12px;margin-right:6px}</style>`)
	fmt.Fprintf(&b, `<h1>候选 %s</h1><p>%s</p><div class="card"><b>sources</b><br>%s</div>`,
		html.EscapeString(c.ID), html.EscapeString(c.Summary), html.EscapeString(strings.Join(c.Sources, "<br>")))
	if perf, err := s.CIE.ListPerformance(c.ID); err == nil && len(perf) > 0 {
		b.WriteString(`<div class="card"><b>表现回流（24h/7d）</b><table style="width:100%;border-collapse:collapse"><tr><th>window</th><th>平台</th><th>曝光</th><th>点击</th><th>注册</th><th>removal</th></tr>`)
		for _, p := range perf {
			fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%d</td><td>%d</td><td>%d</td><td>%d</td></tr>`,
				html.EscapeString(p.Window), html.EscapeString(p.Platform), p.Impressions, p.Clicks, p.Signups, p.Removals)
		}
		b.WriteString(`</table></div>`)
	}
	for _, v := range vs {
		cls := ""
		if v.Status == "rejected" {
			cls = " rej"
		}
		fmt.Fprintf(&b, `<div class="card%s"><span class="tag">%s %s</span><span class="tag">novelty %d</span><span class="tag">sim %.2f</span><span class="tag">risk %s</span>
<div style="margin:8px 0"><b>%s</b></div><pre style="white-space:pre-wrap">%s</pre>
<div style="color:#475569">%s</div>
<div style="margin-top:8px;display:flex;gap:8px">`,
			cls, v.Platform, v.Label, v.Novelty, v.Similarity, v.Risk,
			html.EscapeString(v.Title), html.EscapeString(v.Body), html.EscapeString(v.NoveltyReason))
		if v.Status != "rejected" {
			fmt.Fprintf(&b, `<form method="post" action="/admin/content/approve"><input type="hidden" name="candidate_id" value="%s"><input type="hidden" name="variant_id" value="%s"><button class="btn">批准</button></form>`, c.ID, v.ID)
			fmt.Fprintf(&b, `<form method="post" action="/admin/content/push"><input type="hidden" name="candidate_id" value="%s"><input type="hidden" name="variant_id" value="%s"><input type="hidden" name="platform" value="%s"><input type="hidden" name="subreddit" value="college"><button class="btn">推入工作流</button></form>`, c.ID, v.ID, v.Platform)
		}
		b.WriteString(`</div></div>`)
	}
	_, _ = w.Write([]byte(b.String()))
}

func writeCIEErr(w http.ResponseWriter, err error) {
	code := CodeBadRequest
	status := http.StatusBadRequest
	if ce, ok := err.(*contentintel.Err); ok {
		code = ce.Code
		if ce.Code == "CLUSTER_EMPTY" || ce.Code == "NOT_FOUND" {
			status = http.StatusNotFound
		}
	}
	WriteErr(w, status, code, err.Error())
}

func windowOf(w string) time.Duration {
	switch w {
	case "7d":
		return 7 * 24 * time.Hour
	case "24h":
		return 24 * time.Hour
	default:
		return 72 * time.Hour
	}
}

func (s *Server) handleCIEPerformance(w http.ResponseWriter, r *http.Request) {
	var in contentintel.Performance
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	in.CandidateID = r.PathValue("id")
	out, err := s.CIE.RecordPerformance(in)
	if err != nil {
		writeCIEErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleCIEPerformanceList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.CIE.ListPerformance(r.PathValue("id"))
	if err != nil {
		writeCIEErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"performance": rows})
}

func (s *Server) handleCIEBootstrapForm(w http.ResponseWriter, r *http.Request) {
	added, saved, errs := s.CIE.BootstrapRecommendedSources(r.Context())
	_ = errs
	http.Redirect(w, r, fmt.Sprintf("/admin/content?tab=trends&added=%d&saved=%d", added, saved), http.StatusFound)
}

func (s *Server) handleCIEBootstrapAPI(w http.ResponseWriter, r *http.Request) {
	added, saved, errs := s.CIE.BootstrapRecommendedSources(r.Context())
	var items int
	_ = s.CIE.DB.QueryRow(`SELECT COUNT(1) FROM trend_items`).Scan(&items)
	WriteJSON(w, http.StatusOK, map[string]any{"added": added, "saved": saved, "items_total": items, "errors": errs})
}

// handleF5BotIngestAPI v9.15.2：F5Bot 邮件入站（真实来源；不自动评论/不自动发帖）。
func (s *Server) handleF5BotIngestAPI(w http.ResponseWriter, r *http.Request) {
	var in struct{ Mailbox, Subject, Body string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	n, err := s.CIE.IngestF5Bot(in.Mailbox, in.Subject, in.Body)
	if err != nil {
		writeCIEErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"saved": n})
}
