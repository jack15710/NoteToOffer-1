// admin_jobs_page.go — /admin/product/jobs：岗位发现 + H-1B 公开数据的运营后台（r21，最小可用）。
//
// 页面能力：
//   - 岗位源列表/新增/编辑/停用（jobs.sources）+ 上次抓取统计；
//   - 一键抓取（POST /admin/product/jobs/ingest，等价 /api/admin/jobs/ingest）与 USCIS CSV 导入；
//   - H-1B 别名列表/新增/删除（config_items.jobs.h1b_aliases）；
//   - 概览：active jobs / H-1B history 比例 / 最近抓取 / H-1B 行数 FY / 未匹配公司 Top N；
//   - 岗位分页列表 + 软下架/恢复。
//
// 所有表单：finalAuthed（后台 cookie 或 Bearer）→ 302 回页面；所有 API：requireAdmin。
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

func (s *Server) routesAdminJobsPage() {
	m := s.mux
	m.HandleFunc("GET /admin/product/jobs", s.handleProductJobsPage)
	m.HandleFunc("POST /admin/product/jobs/source/save", s.handleJobsSourceSaveForm)
	m.HandleFunc("POST /admin/product/jobs/source/delete", s.handleJobsSourceDeleteForm)
	m.HandleFunc("POST /admin/product/jobs/alias/save", s.handleJobsAliasSaveForm)
	m.HandleFunc("POST /admin/product/jobs/alias/delete", s.handleJobsAliasDeleteForm)
	m.HandleFunc("POST /admin/product/jobs/ingest", s.handleJobsIngestForm)
	m.HandleFunc("POST /admin/product/jobs/ingest-h1b", s.handleJobsH1BIngestForm)
	m.HandleFunc("POST /admin/product/jobs/recommend", s.handleJobsRecommendForm)
	m.HandleFunc("POST /admin/product/jobs/discovery-config", s.handleJobsDiscoveryConfigForm)
	m.HandleFunc("POST /admin/product/jobs/discovery-test", s.handleJobsDiscoveryTestForm)
	m.HandleFunc("POST /admin/product/jobs/visa-refresh", s.handleJobsVisaRefreshForm)
	m.HandleFunc("POST /admin/product/jobs/job/active", s.handleJobsJobActiveForm)
	m.HandleFunc("POST /admin/product/jobs/settings", s.handleJobsSettingsForm)
}

func (s *Server) jobsSettingsCardHTML() string {
	set := jobs.LoadSettings(s.Store.DB)
	var b strings.Builder
	b.WriteString(`<div class="pp-card"><h3>岗位发现参数（运营配置 · 保存热更）</h3><form method="post" action="/admin/product/jobs/settings"><table>`)
	row := func(key, label, value, desc, reader string) {
		fmt.Fprintf(&b, `<tr><td><code>%s</code><div class="pp-muted">%s</div></td><td><input class="pp-input" name="%s" value="%s"></td><td class="pp-muted">%s（读取：%s）</td></tr>`, esc(key), esc(label), esc(key), esc(value), esc(desc), esc(reader))
	}
	row("jobs.stale_days", "连续未出现下架天数", fmt.Sprint(set.StaleDays), "抓取后连续 N 天未出现 → active=0", "jobs.Jobs.MarkStale / storePostings")
	row("jobs.probe_batch", "每批探测家数 (≤50)", fmt.Sprint(set.ProbeBatch), "每批候选探测上限", "jobs.ProbeBatch")
	row("jobs.probe_interval_hours", "探测间隔（小时）", fmt.Sprint(set.ProbeInterval), "后台探测调度周期", "jobs.StartProbeScheduler")
	row("jobs.probe_min_jobs", "探测通过最少在招", fmt.Sprint(set.ProbeMinJobs), "低于该数量进灰名单 pending", "jobs.ProbeCandidate")
	row("jobs.probe_retries", "探测失败重试次数", fmt.Sprint(set.ProbeRetries), "超过后进 failed 列表", "jobs.ProbeCandidate")
	row("jobs.ingest_concurrency", "抓取并发数 (1-32)", fmt.Sprint(set.IngestConcurrency), "每日抓取同时请求的公司数；单家 15s 超时", "jobs.Ingest")
	row("jobs.us_ratio_min", "美国岗位占比下限 (0-1)", fmt.Sprintf("%.2f", set.USRatioMin), "低于该值进灰名单", "jobs.ProbeCandidate")
	row("jobs.staffing_keywords", "猎头词表（JSON 数组）", strings.Join(set.StaffingWords, ","), "命中公司名/标题视为猎头", "jobs.ProbeCandidate")
	row("jobs.public_list_url", "公开清单 URL", set.PublicListURL, "同步公开清单的远程 JSON", "jobs.SyncPublicList")
	defJSON, _ := json.Marshal(set.DefaultDirections)
	row("jobs.default_directions", "三大类默认方向（JSON）", string(defJSON), "direction/label/terms；方向卡首次创建使用", "jobs.LoadDefaultDirections")
	b.WriteString(`<tr><td>操作人</td><td><input class="pp-input" name="actor" placeholder="ops"></td><td><button class="pp-btn">保存并热更</button></td></tr></table></form></div>`)
	return b.String()
}

func (s *Server) handleJobsSettingsForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	actor := strings.TrimSpace(r.FormValue("actor"))
	if actor == "" {
		actor = "ops"
	}
	set := jobs.LoadSettings(s.Store.DB)
	intVal := func(key string, cur int) int {
		v := strings.TrimSpace(r.FormValue(key))
		if v == "" {
			return cur
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return cur
		}
		return n
	}
	updates := map[string]any{
		"jobs.stale_days":           intVal("jobs.stale_days", set.StaleDays),
		"jobs.probe_batch":          intVal("jobs.probe_batch", set.ProbeBatch),
		"jobs.probe_interval_hours": intVal("jobs.probe_interval_hours", set.ProbeInterval),
		"jobs.probe_min_jobs":       intVal("jobs.probe_min_jobs", set.ProbeMinJobs),
		"jobs.probe_retries":        intVal("jobs.probe_retries", set.ProbeRetries),
		"jobs.ingest_concurrency":   intVal("jobs.ingest_concurrency", set.IngestConcurrency),
	}
	if v := strings.TrimSpace(r.FormValue("jobs.us_ratio_min")); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			updates["jobs.us_ratio_min"] = f
		}
	}
	if v := strings.TrimSpace(r.FormValue("jobs.staffing_keywords")); v != "" {
		parts := strings.Split(v, ",")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		raw, _ := json.Marshal(parts)
		updates["jobs.staffing_keywords"] = string(raw)
	}
	if v := strings.TrimSpace(r.FormValue("jobs.public_list_url")); v != "" {
		updates["jobs.public_list_url"] = v
	}
	if v := strings.TrimSpace(r.FormValue("jobs.default_directions")); v != "" && json.Valid([]byte(v)) {
		updates["jobs.default_directions"] = v
	}
	for key, val := range updates {
		if _, err := s.Admin2.SetConfigItem(actor, key, val, "jobs settings page"); err == nil {
			continue
		}
		// 配置项未登记时直接落 config_items（jobs.LoadSettings 下一次读取即生效）。
		b, _ := json.Marshal(val)
		now := time.Now().UTC().Format(time.RFC3339)
		_, _ = s.Store.DB.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES(?,?,?)
			ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json, updated_at=excluded.updated_at`,
			key, string(b), now)
	}
	s.redirectJobsPage(w, r, "msg="+url.QueryEscape("岗位参数已保存并热更"))
}

func (s *Server) redirectJobsPage(w http.ResponseWriter, r *http.Request, query string) {
	http.Redirect(w, r, "/admin/product/jobs?"+query, http.StatusFound)
}

func (s *Server) handleProductJobsPage(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	ctx := r.Context()
	stats, err := s.Jobs.Stats(ctx)
	if err != nil {
		s.finalPage(w, r, "jobs", "岗位发现 / H-1B", "", `<div class="pp-card">❌ 读取概览失败：`+esc(err.Error())+`</div>`)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	activeRaw := strings.TrimSpace(r.URL.Query().Get("active"))
	var active *bool
	if activeRaw != "" {
		b := truthy(activeRaw)
		active = &b
	}
	pageNo, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if pageNo < 1 {
		pageNo = 1
	}
	const pageSize = 50
	list, err := s.Jobs.AdminList(ctx, jobs.AdminFilter{Q: q, Active: active, Limit: pageSize, Offset: (pageNo - 1) * pageSize})
	if err != nil {
		list = &jobs.AdminJobPage{}
	}
	aliases, _ := s.Jobs.ListAliases()

	var b strings.Builder
	b.WriteString(introLine("岗位源、公开 ATS 抓取、USCIS H-1B 公开历史与别名、岗位上下架。", "每周 / 调源时", "产品运营 + 数据"))
	b.WriteString(`<h1>岗位发现 / H-1B</h1>`)
	if e := r.URL.Query().Get("err"); e != "" {
		b.WriteString(`<div class="pp-card">❌ ` + esc(e) + `</div>`)
	}
	if m := r.URL.Query().Get("msg"); m != "" {
		b.WriteString(`<div class="pp-card">` + esc(m) + `</div>`)
	}
	b.WriteString(s.jobsSettingsCardHTML())
	b.WriteString(`<div class="pp-card"><div class="pp-muted">用户端：<code>GET /api/jobs</code> · 详情 <code>GET /api/jobs/{id}</code> · 保存 <code>POST /api/jobs/{id}/save</code>。数据只来自公司公开 ATS（Greenhouse/Lever）与 USCIS 公开 CSV；不抓 LinkedIn/Indeed、不代投。H-1B 未命中永远是 unknown，不会标 no_sponsor。</div></div>`)

	// 概览
	fmt.Fprintf(&b, `<div class="pp-card"><h3>数据概览</h3><table>
<tr><th>active 岗位</th><th>H-1B history 岗位</th><th>history 占比</th><th>H-1B 行数</th><th>H-1B 雇主数</th><th>H-1B 最新 FY</th></tr>
<tr><td>%d</td><td>%d</td><td>%.1f%%</td><td>%d</td><td>%d</td><td>%s</td></tr></table>`,
		stats.ActiveJobs, stats.HistoryJobs, stats.HistoryRatio, stats.H1BRows, stats.H1BEmployers, fyText(stats.H1BFiscalYear))
	b.WriteString(`<div class="pp-muted" style="margin-top:8px">最近岗位抓取：` + esc(auditTime(stats.LastIngest)) +
		` · 最近 H-1B 导入：` + esc(auditTime(stats.LastH1BIngest)) + `</div>`)
	b.WriteString(`<div style="display:flex;gap:8px;flex-wrap:wrap;margin-top:10px">
<form method="post" action="/admin/product/jobs/ingest"><input class="pp-input" name="actor" placeholder="操作人" style="width:100px"><button class="pp-btn">抓取岗位（run ingest）</button></form>
<form method="post" action="/admin/product/jobs/ingest-h1b"><input class="pp-input" name="actor" placeholder="操作人" style="width:100px"><button class="pp-btn">导入 USCIS H-1B CSV</button></form>
<form method="post" action="/admin/product/jobs/visa-refresh"><input class="pp-input" name="actor" placeholder="操作人" style="width:100px"><button class="pp-btn ghost">重算 visa_signal</button></form>
</div><div class="pp-muted" style="margin-top:6px">抓取 = <code>POST /api/admin/jobs/ingest</code>（90s 总预算，逐源统计）；CSV 默认 FY2023（约 3.3 万行，2.1MB）。按钮走后台表单，结果 302 回本页并显示统计。</div></div>`)

	// 最近一次 ingest 的逐源统计（与 sources 行的 last 一致）
	if stats.LastIngest != nil && len(stats.LastIngest.Data) > 0 {
		var rep jobs.IngestReport
		if json.Unmarshal(stats.LastIngest.Data, &rep) == nil {
			fmt.Fprintf(&b, `<div class="pp-card"><h3>最近一次岗位抓取</h3><div class="pp-muted">%s · 总耗时 %dms · 新增 %d / 更新 %d / 跳过 %d / 下线 %d / visa 重算 %d</div>`,
				esc(stats.LastIngest.CreatedAt), rep.DurationMS, rep.Inserted, rep.Updated, rep.Skipped, rep.Deactivated, rep.VisaUpdated)
			b.WriteString(`<table style="margin-top:6px"><tr><th>源</th><th>状态</th><th>抓取</th><th>新增</th><th>更新</th><th>跳过</th><th>下线</th><th>耗时</th><th>错误</th></tr>`)
			for _, sr := range rep.Sources {
				fmt.Fprintf(&b, `<tr><td><code>%s/%s</code><div class="pp-muted">%s</div></td><td>%s</td><td>%d</td><td>%d</td><td>%d</td><td>%d</td><td>%d</td><td>%dms</td><td class="pp-muted">%s</td></tr>`,
					esc(sr.Type), esc(sr.Token), esc(sr.Company), esc(sr.Status), sr.Fetched, sr.Inserted, sr.Updated, sr.Skipped, sr.Deactivated, sr.DurationMS, esc(sr.Error))
			}
			b.WriteString(`</table></div>`)
		}
	}
	if stats.LastH1BIngest != nil && len(stats.LastH1BIngest.Data) > 0 {
		var rep jobs.H1BReport
		if json.Unmarshal(stats.LastH1BIngest.Data, &rep) == nil {
			fmt.Fprintf(&b, `<div class="pp-card"><h3>最近一次 H-1B 导入</h3><div class="pp-muted">%s · 行数 %d / 解析 %d / 跳过 %d / 雇主 %d / 聚合行 %d / FY %v / visa 重算 %d / %dms</div><div class="pp-muted" style="margin-top:4px">来源：<code>%s</code></div></div>`,
				esc(stats.LastH1BIngest.CreatedAt), rep.Rows, rep.Parsed, rep.Skipped, rep.Employers, rep.Imported, rep.FiscalYears, rep.VisaUpdated, rep.DurationMS, esc(rep.SourceURL))
		}
	}

	// AI 发现 · 可配置搜索 Provider（与 /admin/platform/sources 的 RSS/F5Bot 内容源分开）
	disc, _ := jobs.DiscoveryAdminStatus(s.Store.DB)
	lastDisc, _ := jobs.LatestAudit(s.Store.DB, jobs.ActionDiscoveryTest)
	var discTest jobs.DiscoveryTestResult
	hasDiscTest := lastDisc != nil && len(lastDisc.Data) > 0 && json.Unmarshal(lastDisc.Data, &discTest) == nil
	b.WriteString(`<div class="pp-card" id="jobs-admin-discovery"><h3>AI 发现 · 搜索 Provider（可配置）</h3>`)
	b.WriteString(`<div class="pp-muted">与 <code>/admin/platform/sources</code> 的 RSS/F5Bot「对外内容来源」是两套 IA；这里只服务岗位源发现。只存环境变量名，不存明文 key；没有 key 时状态为未配置，推荐自动回退「LLM 提名 + 服务端 ATS 实测」，不阻塞。</div>`)
	if disc != nil {
		color := "#D97706"
		if disc.Configured {
			color = "#16A34A"
		}
		fmt.Fprintf(&b, `<div style="margin-top:8px">状态：<b style="color:%s">%s</b> · provider=<code>%s</code> · key env=<code>%s</code>（%s） · 本月已用 %d / %d，剩余 %d · 今日搜索调用 %d · 自动补源上限 %d/天</div>`,
			color, esc(disc.Status), esc(disc.Config.Provider), esc(disc.Config.APIKeyEnv),
			map[bool]string{true: "环境变量存在", false: "环境变量缺失"}[disc.APIKeyPresent],
			disc.UsedThisMonth, disc.Config.MonthlyCreditLimit, disc.Remaining, disc.UsedToday, disc.DailyLimit)
		b.WriteString(`<form method="post" action="/admin/product/jobs/discovery-config" style="display:flex;gap:6px;flex-wrap:wrap;align-items:center;margin-top:10px">
<select class="pp-input" name="provider" style="width:130px">`)
		for _, p := range disc.Providers {
			sel := ""
			if p == disc.Config.Provider {
				sel = " selected"
			}
			fmt.Fprintf(&b, `<option value="%s"%s>%s</option>`, esc(p), sel, esc(p))
		}
		fmt.Fprintf(&b, `</select>
<input class="pp-input" name="api_key_env" value="%s" placeholder="TAVILY_API_KEY（只填变量名）" style="width:220px">
<input class="pp-input" name="base_url" value="%s" placeholder="base_url（可空）" style="width:230px">
<input class="pp-input" name="monthly_credit_limit" value="%d" style="width:95px" title="本月 credit 上限">
<label class="pp-muted" style="display:flex;gap:4px;align-items:center"><input type="checkbox" name="auto" value="1"%s>自动补源</label>
<input class="pp-input" name="min_sources" value="%d" style="width:75px" title="源不足阈值">
<input class="pp-input" name="daily_limit" value="%d" style="width:70px" title="每日自动推荐上限">
<input class="pp-input" name="actor" placeholder="操作人" style="width:80px">
<button class="pp-btn">保存 AI 发现配置</button></form>`,
			esc(disc.Config.APIKeyEnv), esc(disc.Config.BaseURL), disc.Config.MonthlyCreditLimit,
			checkedAttr(disc.Config.AutoRecommendEnabled), disc.Config.MinSources, disc.Config.DailyLimit)
		b.WriteString(`<form method="post" action="/admin/product/jobs/discovery-test" style="display:flex;gap:6px;flex-wrap:wrap;align-items:center;margin-top:8px">
<input class="pp-input" name="query" value="US backend engineer jobs site:boards.greenhouse.io OR site:jobs.lever.co" style="width:430px">
<input class="pp-input" name="actor" placeholder="操作人" style="width:80px">
<button class="pp-btn ghost">测试搜索（1 credit）</button></form>`)
		if hasDiscTest {
			result := "失败"
			if discTest.OK {
				result = "成功"
			}
			fmt.Fprintf(&b, `<div class="pp-muted" style="margin-top:8px">最近测试：%s · %s · latency %dms · credit %d · 结果 %d · 本月已用 %d / 剩余 %d · %s</div>`,
				esc(lastDisc.CreatedAt), esc(result), discTest.LatencyMS, discTest.CreditEstimate, discTest.ResultsCount,
				discTest.UsedThisMonth, discTest.Remaining, esc(discTest.Error))
			if len(discTest.Results) > 0 {
				b.WriteString(`<table style="margin-top:6px"><tr><th>标题</th><th>URL</th><th>摘要</th></tr>`)
				for _, rr := range discTest.Results {
					fmt.Fprintf(&b, `<tr><td>%s</td><td class="pp-muted"><code>%s</code></td><td class="pp-muted">%s</td></tr>`,
						esc(rr.Title), esc(rr.URL), esc(truncateText(rr.Snippet, 180)))
				}
				b.WriteString(`</table>`)
			}
		}
	}
	b.WriteString(`</div>`)

	// LLM 推荐岗位源（自动验证/自动加入，无人工审批）
	lastRec, _ := jobs.LatestAudit(s.Store.DB, jobs.ActionRecommend)
	var recRep jobs.RecommendReport
	hasRec := lastRec != nil && len(lastRec.Data) > 0 && json.Unmarshal(lastRec.Data, &recRep) == nil
	b.WriteString(`<div class="pp-card" id="jobs-admin-recommend"><h3>AI 推荐岗位源 · JOB_SOURCE_DISCOVERY_EN</h3>`)
	b.WriteString(`<div class="pp-muted">LLM 只提名；服务端实测公开 ATS（HTTP 200 且 jobs&gt;0）后 <b>自动写入 jobs.sources 并 ingest</b>，不需要逐条审批。404 / 0 岗位 / 超时 / 解析失败自动跳过；已有 token/company 自动去重；公司名与 token 不一致只记 <code>company_mismatch_warning</code>，不阻断。</div>`)
	b.WriteString(`<form method="post" action="/admin/product/jobs/recommend" style="display:flex;gap:6px;flex-wrap:wrap;align-items:center;margin-top:10px">
<input class="pp-input" name="direction" value="software engineering / 软件工程" style="width:260px" placeholder="目标方向">
<input class="pp-input" name="role" value="Software Engineer" style="width:190px" placeholder="目标岗位">
<input class="pp-input" name="count" value="10" style="width:70px" placeholder="数量 ≤20">
<input class="pp-input" name="actor" placeholder="操作人" style="width:90px">
<button class="pp-btn">AI 推荐岗位源</button></form>`)
	if hasRec {
		ingestLine := ""
		if recRep.Ingest != nil {
			ingestLine = fmt.Sprintf(" · 自动抓取：新增 %d / 更新 %d / 耗时 %dms", recRep.Ingest.Inserted, recRep.Ingest.Updated, recRep.Ingest.DurationMS)
		}
		fmt.Fprintf(&b, `<div class="pp-muted" style="margin-top:8px">最近推荐：%s · 生成 %d / 验证通过 %d / 拒绝 %d / 自动加入 %d%s</div>`,
			esc(lastRec.CreatedAt), recRep.Generated, recRep.Verified, recRep.Rejected, recRep.Added, esc(ingestLine))
		b.WriteString(`<table style="margin-top:6px"><tr><th>公司</th><th>ATS / token</th><th>验证状态</th><th>岗位数</th><th>已加入</th><th>来源/时间</th><th>原因/警示</th></tr>`)
		for _, it := range recRep.Items {
			status := `<span class="pp-badge low">rejected</span>`
			if it.Status == "verified" {
				status = `<span class="pp-badge ok">verified</span>`
			}
			added := "—"
			if it.Added {
				added = "是"
			}
			meta := it.VerifiedAt
			if it.Confidence != "" {
				meta = "confidence=" + it.Confidence + " · " + meta
			}
			note := it.Error
			if it.CompanyMismatchWarn != "" {
				if note != "" {
					note += " / "
				}
				note += it.CompanyMismatchWarn
			}
			fmt.Fprintf(&b, `<tr><td>%s</td><td><code>%s/%s</code></td><td>%s</td><td>%d</td><td>%s</td><td class="pp-muted">%s</td><td class="pp-muted">%s</td></tr>`,
				esc(it.Company), esc(it.ATS), esc(it.Token), status, it.VerifiedJobCount, added, esc(meta), esc(note))
		}
		b.WriteString(`</table>`)
	}
	b.WriteString(`</div>`)

	// 源管理
	b.WriteString(`<div class="pp-card" id="jobs-admin-sources"><h3>岗位源（config_items.jobs.sources）</h3>`)
	b.WriteString(`<table><tr><th>源</th><th>公司</th><th>enabled</th><th>上次抓取</th><th>上次统计</th><th>操作</th></tr>`)
	for _, sv := range stats.Sources {
		last := "—"
		lastStat := "—"
		if sv.Last != nil {
			last = sv.Last.Status
			if sv.Last.At != "" {
				last = sv.Last.Status + " · " + sv.Last.At
			}
			lastStat = fmt.Sprintf("抓取 %d / 新增 %d / 更新 %d / 下架 %d", sv.Last.Fetched, sv.Last.Inserted, sv.Last.Updated, sv.Last.Deactivated)
			if sv.Last.Error != "" {
				lastStat += " / 错误：" + sv.Last.Error
			}
		}
		enabled := `<span class="pp-badge ok">启用</span>`
		if !sv.Enabled {
			enabled = `<span class="pp-badge low">停用</span>`
		}
		meta := ""
		if sv.Origin == "llm_recommended" {
			meta = fmt.Sprintf(`<div class="pp-muted">LLM 推荐 · 验证 %d 岗位 · %s</div>`, sv.VerifiedJobCount, esc(sv.VerifiedAt))
		}
		if sv.CompanyMismatchWarn != "" {
			meta += `<div class="pp-muted" style="color:#B45309">` + esc(sv.CompanyMismatchWarn) + `</div>`
		}
		fmt.Fprintf(&b, `<tr><td><code>%s/%s</code></td><td>%s%s</td><td>%s</td><td>%s</td><td class="pp-muted">%s</td><td>
<form method="post" action="/admin/product/jobs/source/save" style="display:flex;gap:4px;flex-wrap:wrap;align-items:center">
<input type="hidden" name="type" value="%s"><input type="hidden" name="token" value="%s">
<input class="pp-input" name="company" value="%s" style="width:100px">
<select class="pp-input" name="enabled" style="width:90px"><option value="1"%s>启用</option><option value="0"%s>停用</option></select>
<input class="pp-input" name="actor" placeholder="操作人" style="width:80px"><button class="pp-btn ghost">保存</button></form>
<form method="post" action="/admin/product/jobs/source/delete" style="margin-top:4px"><input type="hidden" name="type" value="%s"><input type="hidden" name="token" value="%s"><input class="pp-input" name="actor" placeholder="操作人" style="width:80px"><button class="pp-btn ghost">删除</button></form>
</td></tr>`, esc(sv.Type), esc(sv.Token), esc(sv.Company), meta, enabled, esc(last), esc(lastStat),
			esc(sv.Type), esc(sv.Token), esc(sv.Company), checkedAttr(sv.Enabled), checkedAttr(!sv.Enabled),
			esc(sv.Type), esc(sv.Token))
	}
	b.WriteString(`</table>`)
	b.WriteString(`<h3 style="margin-top:12px">新增 / 编辑岗位源</h3>
<form method="post" action="/admin/product/jobs/source/save" style="display:flex;gap:6px;flex-wrap:wrap;align-items:center">
<select class="pp-input" name="type" style="width:130px"><option>greenhouse</option><option>lever</option></select>
<input class="pp-input" name="token" placeholder="board token（如 stripe / spotify）" style="width:220px" required>
<input class="pp-input" name="company" placeholder="展示公司名（如 Stripe）" style="width:170px" required>
<select class="pp-input" name="enabled" style="width:90px"><option value="1">启用</option><option value="0">停用</option></select>
<input class="pp-input" name="actor" placeholder="操作人" style="width:90px"><button class="pp-btn">保存</button></form>
<div class="pp-muted" style="margin-top:4px">同一 type+token 再保存 = 编辑；enabled=false = 停用（不删除历史岗位）。只允许 greenhouse / lever 公开 board。</div></div>`)

	// H-1B 别名
	b.WriteString(`<div class="pp-card" id="jobs-admin-aliases"><h3>H-1B 公司名别名（config_items.jobs.h1b_aliases）</h3>`)
	b.WriteString(`<div class="pp-muted">ATS 公司名 → USCIS Employer 名称。只在公司名归一化后仍匹配不上时使用；未命中仍是 unknown。</div>`)
	b.WriteString(`<table style="margin-top:8px"><tr><th>ATS 公司名</th><th>H-1B 名称</th><th>归一化 key → target</th><th>删除</th></tr>`)
	keys := make([]string, 0, len(aliases))
	for k := range aliases {
		keys = append(keys, k)
	}
	sortStringsLocal(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td class="pp-muted"><code>%s</code> → <code>%s</code></td><td>
<form method="post" action="/admin/product/jobs/alias/delete"><input type="hidden" name="ats_name" value="%s"><input class="pp-input" name="actor" placeholder="操作人" style="width:80px"><button class="pp-btn ghost">删除</button></form></td></tr>`,
			esc(k), esc(aliases[k]), esc(jobs.NormalizeEmployer(k)), esc(jobs.NormalizeEmployer(aliases[k])), esc(k))
	}
	b.WriteString(`</table>
<form method="post" action="/admin/product/jobs/alias/save" style="display:flex;gap:6px;flex-wrap:wrap;align-items:center;margin-top:10px">
<input class="pp-input" name="ats_name" placeholder="ATS 公司名（如 Amazon）" style="width:200px" required>
<input class="pp-input" name="h1b_name" placeholder="USCIS Employer（如 AMAZON.COM SERVICES LLC）" style="width:300px" required>
<input class="pp-input" name="actor" placeholder="操作人" style="width:90px"><button class="pp-btn">新增/更新别名</button></form></div>`)

	// 未匹配公司 Top
	b.WriteString(`<div class="pp-card"><h3>未匹配 H-1B 的公司 Top 10</h3>`)
	if len(stats.UnmatchedCompanies) == 0 {
		b.WriteString(`<div class="pp-muted">全部 active 岗位公司都匹配到了 H-1B 历史（或还没有岗位）。</div>`)
	} else {
		b.WriteString(`<table><tr><th>公司</th><th>active 岗位</th></tr>`)
		for _, c := range stats.UnmatchedCompanies {
			fmt.Fprintf(&b, `<tr><td>%s</td><td>%d</td></tr>`, esc(c.Company), c.Jobs)
		}
		b.WriteString(`</table><div class="pp-muted" style="margin-top:4px">未匹配 ≠ 不 sponsor；可加别名修正。</div>`)
	}
	b.WriteString(`</div>`)

	// 岗位列表
	b.WriteString(`<div class="pp-card" id="jobs-admin-list"><h3>岗位列表（分页）</h3>
<form method="get" action="/admin/product/jobs" style="display:flex;gap:6px;flex-wrap:wrap;align-items:center">
<input class="pp-input" name="q" value="` + esc(q) + `" placeholder="搜索 title/company" style="width:240px">
<select class="pp-input" name="active" style="width:130px"><option value=""` + selAttr(activeRaw == "") + `>全部</option><option value="1"` + selAttr(activeRaw == "1") + `>active</option><option value="0"` + selAttr(activeRaw == "0") + `>已下架</option></select>
<button class="pp-btn ghost">筛选</button><span class="pp-muted">共 ` + strconv.Itoa(list.Total) + ` 条 · 第 ` + strconv.Itoa(pageNo) + ` 页</span>
</form><table style="margin-top:8px"><tr><th>岗位</th><th>公司</th><th>来源</th><th>地点</th><th>H-1B</th><th>active</th><th>操作</th></tr>`)
	for _, it := range list.Items {
		visa := `unknown`
		if it.VisaSignal == "history" {
			visa = fmt.Sprintf(`history · %d 件 FY%d`, it.H1BApprovals, it.H1BFY)
		}
		activeBadge := `<span class="pp-badge ok">active</span>`
		op := `<form method="post" action="/admin/product/jobs/job/active" style="margin:0"><input type="hidden" name="id" value="` + esc(it.ID) + `"><input type="hidden" name="active" value="0"><input class="pp-input" name="actor" placeholder="操作人" style="width:70px"><button class="pp-btn ghost">下架</button></form>`
		if !it.Active {
			activeBadge = `<span class="pp-badge low">inactive</span>`
			op = `<form method="post" action="/admin/product/jobs/job/active" style="margin:0"><input type="hidden" name="id" value="` + esc(it.ID) + `"><input type="hidden" name="active" value="1"><input class="pp-input" name="actor" placeholder="操作人" style="width:70px"><button class="pp-btn ghost">恢复</button></form>`
		}
		fmt.Fprintf(&b, `<tr><td><a href="%s" target="_blank" rel="noreferrer">%s</a><div class="pp-muted" style="font-size:12px">%s</div></td><td>%s</td><td><code>%s</code></td><td class="pp-muted">%s</td><td class="pp-muted">%s</td><td>%s</td><td>%s</td></tr>`,
			esc(it.URL), esc(it.Title), esc(it.ID), esc(it.Company), esc(it.Source), esc(it.Location), esc(visa), activeBadge, op)
	}
	if len(list.Items) == 0 {
		b.WriteString(`<tr><td colspan="7" class="pp-muted">没有匹配的岗位（先运行一次抓取）。</td></tr>`)
	}
	b.WriteString(`</table>`)
	totalPages := (list.Total + pageSize - 1) / pageSize
	if totalPages > 1 {
		b.WriteString(`<div style="display:flex;gap:8px;margin-top:8px">`)
		for _, pg := range []int{pageNo - 1, pageNo + 1} {
			if pg < 1 || pg > totalPages {
				continue
			}
			label := "上一页"
			if pg > pageNo {
				label = "下一页"
			}
			b.WriteString(`<a class="pp-btn ghost" href="` + jobsPageURL(q, activeRaw, pg) + `">` + label + `</a>`)
		}
		b.WriteString(`</div>`)
	}
	b.WriteString(`</div>`)
	s.finalPage(w, r, "jobs", "岗位发现 / H-1B", "公开 ATS 岗位源 + USCIS 公开历史；只读公开数据，不做法律建议", b.String())
}

func fyText(fy int) string {
	if fy <= 0 {
		return "—"
	}
	return strconv.Itoa(fy)
}

func auditTime(ev *jobs.AuditEvent) string {
	if ev == nil {
		return "—"
	}
	return ev.CreatedAt
}

func jobsPageURL(q, active string, page int) string {
	v := url.Values{}
	if q != "" {
		v.Set("q", q)
	}
	if active != "" {
		v.Set("active", active)
	}
	v.Set("page", strconv.Itoa(page))
	return "/admin/product/jobs?" + v.Encode()
}

func sortStringsLocal(in []string) {
	for i := 1; i < len(in); i++ {
		for j := i; j > 0 && strings.ToLower(in[j-1]) > strings.ToLower(in[j]); j-- {
			in[j-1], in[j] = in[j], in[j-1]
		}
	}
}

func selAttr(on bool) string {
	if on {
		return " selected"
	}
	return ""
}

/* ---------- 表单处理 ---------- */

func (s *Server) handleJobsSourceSaveForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	in := jobs.Source{Type: r.FormValue("type"), Token: r.FormValue("token"),
		Company: r.FormValue("company"), Enabled: r.FormValue("enabled") != "0"}
	if _, err := s.Jobs.UpsertSource(formActor(r), in); err != nil {
		s.redirectJobsPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	s.redirectJobsPage(w, r, "msg="+url.QueryEscape("岗位源 "+in.Type+"/"+in.Token+" 已保存；下一次抓取生效"))
}

func (s *Server) handleJobsSourceDeleteForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	typ, token := r.FormValue("type"), r.FormValue("token")
	if _, err := s.Jobs.DeleteSource(formActor(r), typ, token); err != nil {
		s.redirectJobsPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	s.redirectJobsPage(w, r, "msg="+url.QueryEscape("岗位源 "+typ+"/"+token+" 已删除"))
}

func (s *Server) handleJobsAliasSaveForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	ats, h1b := r.FormValue("ats_name"), r.FormValue("h1b_name")
	if _, err := s.Jobs.UpsertAlias(formActor(r), ats, h1b); err != nil {
		s.redirectJobsPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	s.redirectJobsPage(w, r, "msg="+url.QueryEscape("别名已保存："+ats+" → "+h1b))
}

func (s *Server) handleJobsAliasDeleteForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	ats := r.FormValue("ats_name")
	if _, err := s.Jobs.DeleteAlias(formActor(r), ats); err != nil {
		s.redirectJobsPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	s.redirectJobsPage(w, r, "msg="+url.QueryEscape("别名已删除："+ats))
}

func (s *Server) handleJobsIngestForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	ctx, cancel := context.WithTimeout(r.Context(), jobs.IngestTimeout)
	defer cancel()
	sources, err := jobs.LoadSources(s.Store.DB)
	if err != nil {
		s.redirectJobsPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	rep := s.Jobs.Ingest(ctx, sources)
	_ = jobs.RecordAudit(s.Store.DB, formActor(r), jobs.ActionIngest, "jobs.ingest", nil, rep)
	s.kickAutoRecommendJobs(sources)
	errs := 0
	for _, sr := range rep.Sources {
		if sr.Status == "error" {
			errs++
		}
	}
	msg := fmt.Sprintf("抓取完成：抓取 %d 条 / 新增 %d / 更新 %d / 下线 %d / 错误源 %d / 耗时 %dms",
		rep.TotalFetched, rep.Inserted, rep.Updated, rep.Deactivated, errs, rep.DurationMS)
	s.redirectJobsPage(w, r, "msg="+url.QueryEscape(msg))
}

func (s *Server) handleJobsH1BIngestForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	ctx, cancel := context.WithTimeout(r.Context(), jobs.IngestTimeout)
	defer cancel()
	rep, err := s.Jobs.IngestH1B(ctx, "")
	if err != nil {
		s.redirectJobsPage(w, r, "err="+url.QueryEscape("H-1B 导入失败："+err.Error()))
		return
	}
	_ = jobs.RecordAudit(s.Store.DB, formActor(r), jobs.ActionH1BIngest, "jobs.ingest-h1b", nil, rep)
	msg := fmt.Sprintf("H-1B 导入完成：CSV 行 %d / 解析 %d / 跳过 %d / 雇主 %d / 聚合行 %d / FY %v / visa 重算 %d / %dms",
		rep.Rows, rep.Parsed, rep.Skipped, rep.Employers, rep.Imported, rep.FiscalYears, rep.VisaUpdated, rep.DurationMS)
	s.redirectJobsPage(w, r, "msg="+url.QueryEscape(msg))
}

func (s *Server) handleJobsVisaRefreshForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	n, err := s.Jobs.RefreshVisaSignals(r.Context())
	if err != nil {
		s.redirectJobsPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	_ = jobs.RecordAudit(s.Store.DB, formActor(r), jobs.ActionVisaRefresh, "jobs.visa", nil, map[string]any{"updated": n})
	s.redirectJobsPage(w, r, "msg="+url.QueryEscape(fmt.Sprintf("visa_signal 已重算 %d 行", n)))
}

func (s *Server) handleJobsJobActiveForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	id := strings.TrimSpace(r.FormValue("id"))
	active := r.FormValue("active") == "1"
	if err := s.Jobs.SetJobActive(formActor(r), id, active); err != nil {
		s.redirectJobsPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	word := "已下架"
	if active {
		word = "已恢复"
	}
	s.redirectJobsPage(w, r, "msg="+url.QueryEscape("岗位 "+id+" "+word))
}

func (s *Server) handleJobsRecommendForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	count, _ := strconv.Atoi(r.FormValue("count"))
	ctx, cancel := context.WithTimeout(r.Context(), 150*time.Second)
	defer cancel()
	rep, err := s.Jobs.RecommendSources(ctx, jobs.RecommendInput{
		Direction: r.FormValue("direction"), Role: r.FormValue("role"), Count: count,
	})
	if err != nil {
		s.redirectJobsPage(w, r, "err="+url.QueryEscape("岗位源推荐失败："+err.Error()))
		return
	}
	_ = jobs.RecordAudit(s.Store.DB, formActor(r), jobs.ActionRecommend, "jobs.recommend-sources", nil, rep)
	ing := ""
	if rep.Ingest != nil {
		ing = fmt.Sprintf(" / 自动抓取新增 %d、更新 %d", rep.Ingest.Inserted, rep.Ingest.Updated)
	}
	msg := fmt.Sprintf("AI 推荐完成：生成 %d / 验证通过 %d / 拒绝 %d / 自动加入 %d%s",
		rep.Generated, rep.Verified, rep.Rejected, rep.Added, ing)
	s.redirectJobsPage(w, r, "msg="+url.QueryEscape(msg))
}

func (s *Server) handleJobsDiscoveryConfigForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	monthly, _ := strconv.Atoi(r.FormValue("monthly_credit_limit"))
	minSrc, _ := strconv.Atoi(r.FormValue("min_sources"))
	daily, _ := strconv.Atoi(r.FormValue("daily_limit"))
	in := jobs.DiscoveryConfig{
		Provider: r.FormValue("provider"), APIKeyEnv: r.FormValue("api_key_env"),
		BaseURL: r.FormValue("base_url"), MonthlyCreditLimit: monthly,
		AutoRecommendEnabled: r.FormValue("auto") == "1", MinSources: minSrc, DailyLimit: daily,
	}
	before, _ := jobs.LoadDiscoveryConfig(s.Store.DB)
	cfg, err := jobs.SaveDiscoveryConfig(s.Store.DB, in)
	if err != nil {
		s.redirectJobsPage(w, r, "err="+url.QueryEscape("AI 发现配置保存失败："+err.Error()))
		return
	}
	_ = jobs.RecordAudit(s.Store.DB, formActor(r), jobs.ActionDiscoveryConfig, "jobs.discovery-config", before, cfg)
	s.redirectJobsPage(w, r, "msg="+url.QueryEscape("AI 发现配置已保存（provider="+cfg.Provider+"；未保存明文 key）"))
}

func (s *Server) handleJobsDiscoveryTestForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, err := s.Jobs.RunDiscoveryTest(ctx, formActor(r), r.FormValue("query"))
	if err != nil {
		s.redirectJobsPage(w, r, "err="+url.QueryEscape("搜索测试失败："+err.Error()))
		return
	}
	msg := fmt.Sprintf("搜索测试：provider=%s · ok=%v · latency=%dms · credit=%d · 结果=%d",
		res.Provider, res.OK, res.LatencyMS, res.CreditEstimate, res.ResultsCount)
	if res.Error != "" {
		msg += " / " + res.Error
	}
	s.redirectJobsPage(w, r, "msg="+url.QueryEscape(msg))
}

func truncateText(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func formActor(r *http.Request) string {
	if a := strings.TrimSpace(r.FormValue("actor")); a != "" {
		return a
	}
	return "admin"
}
