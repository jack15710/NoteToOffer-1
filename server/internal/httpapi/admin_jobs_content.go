// admin_jobs_content.go — r72 运营 → 岗位源 / 岗位审核。
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"pivotpath/server/internal/jobs"
)

func (s *Server) routesAdminJobsContent() {
	m := s.mux
	m.HandleFunc("GET /admin/content/jobs", s.handleAdminJobsContentPage)
	m.HandleFunc("POST /admin/content/jobs/ingest", s.handleAdminJobsContentIngest)
	m.HandleFunc("POST /admin/content/jobs/sync", s.handleAdminJobsContentSync)
	m.HandleFunc("POST /admin/content/jobs/rebuild-tags", s.handleAdminJobsRebuildTags)
	m.HandleFunc("GET /admin/content/jobs/catalog/export", s.handleJobsCatalogExport)
	m.HandleFunc("POST /admin/content/jobs/catalog/import", s.handleJobsCatalogImport)
	m.HandleFunc("POST /admin/content/jobs/seed/load", s.handleAdminJobsSeedLoad)
	m.HandleFunc("POST /admin/content/jobs/candidate/add", s.handleAdminJobsCandidateAddForm)
	m.HandleFunc("POST /admin/content/jobs/candidate/action", s.handleAdminJobsCandidateAction)
	m.HandleFunc("GET /admin/content/jobs/review", s.handleAdminJobsReviewPage)
	m.HandleFunc("POST /admin/content/jobs/review/action", s.handleAdminJobsReviewAction)

	m.HandleFunc("GET /api/admin/jobs/candidates", s.requireAdmin(s.handleAdminJobsCandidates))
	m.HandleFunc("POST /api/admin/jobs/candidates", s.requireAdmin(s.handleAdminJobsCandidateAdd))
	m.HandleFunc("POST /api/admin/jobs/candidates/{id}/probe", s.requireAdmin(s.handleAdminJobsCandidateProbe))
	m.HandleFunc("POST /api/admin/jobs/candidates/{id}/review", s.requireAdmin(s.handleAdminJobsCandidateReview))
}

func (s *Server) handleAdminJobsCandidates(w http.ResponseWriter, r *http.Request) {
	list, err := s.Jobs.ListCandidates(r.URL.Query().Get("status"))
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "读取候选失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"candidates": list, "stats": s.Jobs.StatsCandidates()})
}

func (s *Server) handleAdminJobsCandidateAdd(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name, ATS, Token, Source string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	if err := s.Jobs.AddCandidate(req.Name, req.ATS, req.Token, "manual"); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminJobsCandidateProbe(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	c, err := s.Jobs.ProbeCandidate(ctx, r.PathValue("id"))
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"candidate": c})
}

func (s *Server) handleAdminJobsCandidateReview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Action string `json:"action"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req)
	if req.Action != "approve" && req.Action != "reject" {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "action 只支持 approve/reject")
		return
	}
	if err := s.Jobs.ReviewCandidate(r.PathValue("id"), req.Action); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "候选审核失败")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminJobsContentPage(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	pageNo, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("page")))
	if pageNo < 1 {
		pageNo = 1
	}
	stats := s.Jobs.StatsCandidates()
	pending, _ := s.Jobs.ListCandidates("pending")
	failed, _ := s.Jobs.ListCandidates("failed")
	seedPage, seedErr := s.Jobs.SeedCatalog(pageNo, jobs.SeedPageSize)
	var b strings.Builder
	if m := strings.TrimSpace(r.URL.Query().Get("msg")); m != "" {
		b.WriteString(`<div class="pp-card">` + esc(m) + `</div>`)
	}
	if e := strings.TrimSpace(r.URL.Query().Get("err")); e != "" {
		b.WriteString(`<div class="pp-card">❌ ` + esc(e) + `</div>`)
	}
	fmt.Fprintf(&b, `<div class="pp-card"><h3>岗位源</h3><div class="pp-muted">在线公司 <b>%d</b> · 今日新增 <b>%d</b> · 待审 <b>%d</b> · 失败 <b>%d</b></div>
<form method="post" action="/admin/content/jobs/ingest"><input class="pp-input" name="actor" placeholder="操作人" style="width:120px"><button class="pp-btn">立即抓取</button></form>
<a class="pp-btn" href="/admin/content/jobs/catalog/export">导出岗位库</a>
<form method="post" action="/admin/content/jobs/catalog/import" enctype="multipart/form-data"><input type="file" name="file" accept=".gz,.ndjson"><input class="pp-input" name="actor" placeholder="操作人" style="width:120px"><button class="pp-btn">导入岗位库</button></form>
<form method="post" action="/admin/content/jobs/rebuild-tags"><input class="pp-input" name="actor" placeholder="操作人" style="width:120px"><button class="pp-btn">重建方向标签</button></form>
<form method="post" action="/admin/content/jobs/sync"><input class="pp-input" name="actor" placeholder="操作人" style="width:120px"><button class="pp-btn">同步公开清单</button></form>
<form method="post" action="/admin/content/jobs/candidate/add"><input class="pp-input" name="name" placeholder="公司名"><input class="pp-input" name="ats" placeholder="greenhouse/lever"><input class="pp-input" name="token" placeholder="board token"><input class="pp-input" name="actor" placeholder="操作人"><button class="pp-btn">+ 手动添加</button></form></div>`,
		stats["online"], stats["today"], stats["pending"], stats["failed"])
	b.WriteString(s.seedCatalogCardHTML(seedPage, seedErr))
	b.WriteString(`<div class="pp-card"><h3>待审（灰名单）</h3><table><tr><th>公司</th><th>ATS/token</th><th>原因</th><th>操作</th></tr>`)
	for _, c := range pending {
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%s / %s</td><td class="pp-muted">%s</td><td><form method="post" action="/admin/content/jobs/candidate/action"><input type="hidden" name="id" value="%s"><input type="hidden" name="actor" value="ops"><button class="pp-btn" name="action" value="approve">通过</button> <button class="pp-btn" name="action" value="reject">拒绝</button></form></td></tr>`,
			esc(c.Name), esc(c.ATS), esc(c.Token), esc(c.ProbeResult), esc(c.ID))
	}
	b.WriteString(`</table></div><div class="pp-card"><h3>失败</h3><table><tr><th>公司</th><th>原因</th><th>操作</th></tr>`)
	for _, c := range failed {
		fmt.Fprintf(&b, `<tr><td>%s</td><td class="pp-muted">%s</td><td><form method="post" action="/admin/content/jobs/candidate/action"><input type="hidden" name="id" value="%s"><input type="hidden" name="actor" value="ops"><button class="pp-btn" name="action" value="retry">重试</button> <button class="pp-btn" name="action" value="reject">停用</button></form></td></tr>`,
			esc(c.Name), esc(c.ProbeResult), esc(c.ID))
	}
	b.WriteString(`</table></div>`)
	s.finalPage(w, r, "jobs", "岗位源", "运营 → 岗位源", b.String())
}

// seedCatalogCardHTML 生产种子清单：汇总 + 三个加载按钮 + 分页列表（含勾选）。
func (s *Server) seedCatalogCardHTML(p *jobs.SeedPage, loadErr error) string {
	var b strings.Builder
	b.WriteString(`<div class="pp-card" id="jobs-seed"><h3>生产种子清单（config/jobs/seed_companies.full.json）</h3>`)
	if loadErr != nil {
		fmt.Fprintf(&b, `<div class="pp-muted">❌ 读取种子清单失败：%s</div><div class="pp-muted">文件：<code>%s</code></div></div>`,
			esc(loadErr.Error()), esc(s.Jobs.SeedFullPath()))
		return b.String()
	}
	lastAt, lastActor, lastAdded := "—", "—", 0
	if p.LastLoad != nil {
		lastAt = p.LastLoad.CreatedAt
		if a := strings.TrimSpace(p.LastLoad.Actor); a != "" {
			lastActor = a
		}
		var rep jobs.SeedLoadResult
		if len(p.LastLoad.Data) > 0 && json.Unmarshal(p.LastLoad.Data, &rep) == nil {
			lastAdded = rep.Added
		}
	}
	fmt.Fprintf(&b, `<div class="pp-muted">种子总数 <b>%d</b> 家 · 已上线 <b>%d</b> 家 · 未上线 <b>%d</b> 家 · 最近一次加载 <b>%s</b>（操作人 <b>%s</b>，新增 %d 家）</div>`,
		p.Total, p.Online, p.Total-p.Online, esc(lastAt), esc(lastActor), lastAdded)
	b.WriteString(`<div class="pp-muted" style="margin-top:4px">数据来自已确认 live 的公开目录：加载 = 直接写成 enabled 的岗位源（<b>不逐家探测</b>）；同 type+token 已存在则跳过（幂等）；写入后记 admin_audit，并后台按 8 路并发 ingest 新加载的公司，单源失败隔离，不阻塞本页。</div>`)
	b.WriteString(`<form method="post" action="/admin/content/jobs/seed/load" style="margin-top:10px">`)
	fmt.Fprintf(&b, `<input type="hidden" name="page" value="%d">`, p.Page)
	b.WriteString(`<div style="display:flex;gap:8px;flex-wrap:wrap;align-items:center">`)
	b.WriteString(`<input class="pp-input" name="actor" placeholder="操作人" style="width:110px">`)
	fmt.Fprintf(&b, `<button class="pp-btn" name="mode" value="all">加载全量</button><span class="pp-muted">%d 家</span>`, p.Total)
	fmt.Fprintf(&b, `<button class="pp-btn" name="mode" value="page">加载本页</button><span class="pp-muted">第 %d 页 %d 家</span>`, p.Page, len(p.Items))
	b.WriteString(`<button class="pp-btn ghost" name="mode" value="selected">加载选中</button><span class="pp-muted">勾选下方 ☑ 的公司</span></div>`)

	b.WriteString(`<table style="margin-top:10px"><tr><th>选择</th><th>#</th><th>公司名</th><th>ATS</th><th>token</th><th>open_roles</th><th>当前是否已上线</th></tr>`)
	for _, it := range p.Items {
		status := `<span class="pp-badge low">未上线</span>`
		if it.Online {
			status = `<span class="pp-badge ok">已上线</span>`
		} else if it.Disabled {
			status = `<span class="pp-badge warn">已停用</span>`
		}
		fmt.Fprintf(&b, `<tr><td><input type="checkbox" name="tokens" value="%s"></td><td class="pp-muted">%d</td><td>%s</td><td><code>%s</code></td><td><code>%s</code></td><td>%d</td><td>%s</td></tr>`,
			esc(it.Token), it.Index, esc(it.Name), esc(it.ATS), esc(it.Token), it.OpenRoles, status)
	}
	b.WriteString(`</table></form>`)
	b.WriteString(`<div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap;margin-top:10px">`)
	if p.Page > 1 {
		fmt.Fprintf(&b, `<a class="pp-btn ghost" href="%s">上一页</a>`, seedPageHref(p.Page-1))
	} else {
		b.WriteString(`<span class="pp-btn ghost" style="opacity:.45">上一页</span>`)
	}
	fmt.Fprintf(&b, `<span class="pp-muted">第 %d / %d 页 · 每页 %d 家 · 共 %d 家</span>`, p.Page, p.TotalPages, p.PageSize, p.Total)
	if p.Page < p.TotalPages {
		fmt.Fprintf(&b, `<a class="pp-btn ghost" href="%s">下一页</a>`, seedPageHref(p.Page+1))
	} else {
		b.WriteString(`<span class="pp-btn ghost" style="opacity:.45">下一页</span>`)
	}
	b.WriteString(`</div>`)
	if p.TotalPages > 1 {
		b.WriteString(`<div style="display:flex;gap:6px;flex-wrap:wrap;margin-top:6px">`)
		for i := 1; i <= p.TotalPages; i++ {
			if i == p.Page {
				fmt.Fprintf(&b, `<span class="pp-btn" style="pointer-events:none">%d</span>`, i)
				continue
			}
			fmt.Fprintf(&b, `<a class="pp-btn ghost" href="%s">%d</a>`, seedPageHref(i), i)
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`</div>`)
	return b.String()
}

func seedPageHref(page int) string {
	return "/admin/content/jobs?page=" + strconv.Itoa(page) + "#jobs-seed"
}

// handleAdminJobsSeedLoad 加载生产种子：mode=all|page|selected，tokens=a,b,c。
// 幂等跳过已存在 type+token；写 admin_audit；302 回列表页并带 msg=。
func (s *Server) handleAdminJobsSeedLoad(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	mode := strings.ToLower(strings.TrimSpace(r.FormValue("mode")))
	pageNo, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("page")))
	if pageNo < 1 {
		pageNo = 1
	}
	res, err := s.Jobs.LoadSeedCompanies(mode, pageNo, seedTokensFromForm(r), formActor(r))
	if err != nil {
		http.Redirect(w, r, fmt.Sprintf("/admin/content/jobs?page=%d&err=%s", pageNo, url.QueryEscape(err.Error())), http.StatusFound)
		return
	}
	if res.Page > 0 {
		pageNo = res.Page
	}
	label := map[string]string{"all": "全量", "page": "本页", "selected": "选中"}[res.Mode]
	msg := fmt.Sprintf("种子%s加载完成：新增 %d 家 / 已存在跳过 %d 家 / 无效 %d 家；种子共 %d 家，已上线 %d 家；后台已触发 ingest（%d 路并发，失败隔离）",
		label, res.Added, res.Skipped, res.Invalid, res.TotalSeeds, res.OnlineAfter, jobs.SeedIngestConcurrency)
	if res.Added == 0 {
		msg = fmt.Sprintf("种子%s加载完成：没有新增（%d 家都已在岗位源中）；当前已上线 %d 家", label, res.Skipped, res.OnlineAfter)
	}
	if res.Limited > 0 {
		msg += fmt.Sprintf("；岗位源已达 1000 上限，跳过 %d 家", res.Limited)
	}
	http.Redirect(w, r, fmt.Sprintf("/admin/content/jobs?page=%d&msg=%s", pageNo, url.QueryEscape(msg)), http.StatusFound)
}

// seedTokensFromForm 收集勾选 token（复选框重复字段 + 逗号分隔两种形态都支持）。
func seedTokensFromForm(r *http.Request) []string {
	var out []string
	appendRaw := func(raw string) {
		for _, part := range strings.Split(raw, ",") {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
	}
	for _, raw := range r.Form["tokens"] {
		appendRaw(raw)
	}
	if len(out) == 0 {
		appendRaw(r.FormValue("tokens"))
	}
	return out
}

func (s *Server) handleAdminJobsContentIngest(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	sources, err := jobs.LoadSources(s.Store.DB)
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), jobs.IngestTimeout)
		defer cancel()
		rep := s.Jobs.Ingest(ctx, sources)
		_, _ = s.Jobs.MarkStale(3)
		_ = rep
	}
	http.Redirect(w, r, "/admin/content/jobs?msg=ingested", http.StatusFound)
}

func (s *Server) handleJobsCatalogExport(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="catalog_seed.ndjson.gz"`)
	_, _, _ = s.Jobs.ExportCatalog(w)
}

func (s *Server) handleJobsCatalogImport(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 512<<20)
	if err := r.ParseMultipartForm(512 << 20); err != nil {
		http.Redirect(w, r, "/admin/content/jobs?err="+url.QueryEscape("上传文件过大或格式不合法"), http.StatusFound)
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		http.Redirect(w, r, "/admin/content/jobs?err="+url.QueryEscape("缺少 file"), http.StatusFound)
		return
	}
	defer f.Close()
	jobsN, tagsN, err := s.Jobs.ImportCatalog(f)
	if err != nil {
		http.Redirect(w, r, "/admin/content/jobs?err="+url.QueryEscape("导入失败: "+err.Error()), http.StatusFound)
		return
	}
	http.Redirect(w, r, "/admin/content/jobs?msg="+url.QueryEscape(fmt.Sprintf("导入完成: jobs=%d tags=%d", jobsN, tagsN)), http.StatusFound)
}

func (s *Server) handleAdminJobsRebuildTags(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	jobsN, tagsN, err := s.Jobs.RebuildDirectionTags(ctx)
	if err != nil {
		http.Redirect(w, r, "/admin/content/jobs?err="+url.QueryEscape(err.Error()), http.StatusFound)
		return
	}
	http.Redirect(w, r, "/admin/content/jobs?msg="+url.QueryEscape(fmt.Sprintf("tags rebuilt: %d jobs / %d tags", jobsN, tagsN)), http.StatusFound)
}

func (s *Server) handleAdminJobsContentSync(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	n, err := s.Jobs.SyncPublicList(ctx)
	if err != nil {
		http.Redirect(w, r, "/admin/content/jobs?err="+url.QueryEscape(err.Error()), http.StatusFound)
		return
	}
	http.Redirect(w, r, "/admin/content/jobs?msg="+url.QueryEscape(fmt.Sprintf("synced %d companies", n)), http.StatusFound)
}

func (s *Server) handleAdminJobsCandidateAddForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	_ = s.Jobs.AddCandidate(r.FormValue("name"), r.FormValue("ats"), r.FormValue("token"), "manual")
	http.Redirect(w, r, "/admin/content/jobs?msg=added", http.StatusFound)
}

func (s *Server) handleAdminJobsCandidateAction(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	id, action := r.FormValue("id"), r.FormValue("action")
	if action == "retry" {
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		_, _ = s.Jobs.ProbeCandidate(ctx, id)
		cancel()
	} else {
		_ = s.Jobs.ReviewCandidate(id, action)
	}
	http.Redirect(w, r, "/admin/content/jobs?msg=reviewed", http.StatusFound)
}

func (s *Server) handleAdminJobsReviewPage(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	list, _ := s.Jobs.ListSuspiciousJobs(r.Context(), 100)
	var b strings.Builder
	b.WriteString(`<div class="pp-card"><h3>可疑岗位</h3><div class="pp-muted">规则：猎头词 / 同 URL 重复 / 公司为空 / 标题全大写或符号过多；白名单公司跳过。</div><table><tr><th>公司</th><th>标题</th><th>原因</th><th>状态</th><th>操作</th></tr>`)
	for _, it := range list {
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td class="pp-muted">%s</td><td>%v</td><td><form method="post" action="/admin/content/jobs/review/action"><input type="hidden" name="id" value="%s"><input type="hidden" name="actor" value="ops"><input type="hidden" name="active" value="%s"><input class="pp-input" name="reason" placeholder="原因" style="width:100px"><button class="pp-btn">%s</button></form></td></tr>`,
			esc(it.Company), esc(it.Title), esc(it.Reasons), it.Active, esc(it.ID),
			map[bool]string{true: "0", false: "1"}[it.Active], map[bool]string{true: "隐藏", false: "恢复"}[it.Active])
	}
	b.WriteString(`</table></div>`)
	s.finalPage(w, r, "jobs", "岗位审核", "运营 → 岗位审核", b.String())
}

func (s *Server) handleAdminJobsReviewAction(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	active, _ := strconv.ParseBool(r.FormValue("active"))
	_ = s.Jobs.ModerateJob(r.FormValue("actor"), r.FormValue("id"), active, r.FormValue("reason"))
	http.Redirect(w, r, "/admin/content/jobs/review?msg=updated", http.StatusFound)
}

func suspiciousJob(company, title string) bool {
	t := strings.ToLower(title)
	for _, w := range []string{"test", "apply", "hiring immediately", "work from home", "lorem"} {
		if strings.Contains(t, w) {
			return true
		}
	}
	return false
}
