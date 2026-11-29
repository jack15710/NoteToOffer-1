// v904_pages.go — v9.0.4 统一 IA：内容中心（4 tab）+ 设置页 + 旧 URL 301。
package httpapi

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"

	"pivotpath/server/internal/contentintel"
)

func (s *Server) routesV904() {
	m := s.mux
	m.HandleFunc("GET /admin/content", s.handleContentCenter)
	m.HandleFunc("POST /admin/os/settings/llm/save", s.handleLLMProfileSave)
	m.HandleFunc("POST /admin/os/settings/llm/test", s.handleLLMProfileTest)
	m.HandleFunc("GET /admin/content/candidates/{id}", s.handleCIECandidateDetail)
	// 旧 URL 301（按 V9.0.4 §1）
	redirects := map[string]string{
		"/admin/os/growth": "/admin/content?tab=candidates",
		"/admin/workflow":  "/admin/platform/flow",
	}
	for from, to := range redirects {
		to := to
		m.HandleFunc("GET "+from, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, to, http.StatusMovedPermanently)
		})
	}
}

func (s *Server) handleContentCenter(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login?next=/admin/content", http.StatusFound)
		return
	}
	tab := r.URL.Query().Get("tab")
	if tab == "" {
		tab = "trends"
	}
	sources, _ := s.CIE.ListSources()
	var b strings.Builder
	var profN int
	_ = s.Admin2.DB.QueryRow(`SELECT COUNT(1) FROM llm_profiles WHERE status='active'`).Scan(&profN)
	keyOK := strings.TrimSpace(os.Getenv("ZHIPU_API_KEY")) != ""
	b.WriteString(`<div class="pp-card" style="border-left:3px solid #2563EB;margin-bottom:12px"><b>这个页面用来做什么：</b>来源健康 → 热点簇 → 选题 → 生成/审核 → 素材/记忆；一键刷新/推送运营计划。 <span class="pp-muted">· 每天 10 分钟 · 内容负责人</span></div>`)
	fmt.Fprintf(&b, `<div class="pp-card" style="display:flex;justify-content:space-between;align-items:center">
<div><b>AI 配置</b> <span class="pp-muted">当前 %d 个 LLM Profile；API Key：%s</span></div>
<a class="pp-btn" href="/admin/platform/ai">配置 LLM / Routing</a></div>`, profN, map[bool]string{true: "已配置", false: "未配置（生成会回落模板）"}[keyOK])
	b.WriteString(`<div style="display:flex;gap:8px;margin-bottom:14px">`)
	for _, t := range []struct{ k, label string }{{"trends", "热点"}, {"clusters", "选题"}, {"candidates", "生成/审核"}, {"memory", "素材/记忆"}} {
		cls := "pp-nav-item"
		if t.k == tab {
			cls += " on"
		}
		fmt.Fprintf(&b, `<a class="%s" href="/admin/content?tab=%s">%s</a>`, cls, t.k, t.label)
	}
	b.WriteString(`</div>`)
	switch tab {
	case "trends":
		b.WriteString(`<div class="pp-card"><h3>热点来源</h3>`)
		if len(sources) == 0 {
			b.WriteString(`<div class="pp-muted">还没有来源。一键添加 3 个公开来源并抓取：</div>`)
			for _, rs := range recommendedSources() {
				fmt.Fprintf(&b, `<div style="margin:6px 0">• <b>%s</b> <span class="pp-badge">%s</span> <span class="pp-muted">%s</span></div>`,
					html.EscapeString(rs[0]), rs[1], html.EscapeString(rs[2]))
			}
			b.WriteString(`<form method="post" action="/admin/content/bootstrap" style="margin-top:10px"><button class="pp-btn">全部添加并抓取</button></form>`)
		} else {
			b.WriteString(`<table><tr><th>来源</th><th>类型</th><th>地址</th><th>最后抓取</th><th>错误</th></tr>`)
			for _, x := range sources {
				fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>`,
					html.EscapeString(x.Name), x.Type, html.EscapeString(x.URL), html.EscapeString(x.LastFetchAt), html.EscapeString(x.LastError))
			}
			b.WriteString(`</table><form method="post" action="/admin/content/refresh" style="margin-top:10px"><button class="pp-btn">立即抓取</button></form>`)
			if add, sv := r.URL.Query().Get("added"), r.URL.Query().Get("saved"); add != "" || sv != "" {
				fmt.Fprintf(&b, `<div class="pp-badge ok" style="margin-top:8px">抓取完成：新增来源 %s，新增条目 %s</div>`, html.EscapeString(add), html.EscapeString(sv))
			}
			rows, _ := s.CIE.DB.Query(`SELECT i.title,i.community,i.url,i.published_at,s.name FROM trend_items i
				LEFT JOIN trend_sources s ON s.id=i.source_id ORDER BY i.fetched_at DESC LIMIT 30`)
			if rows != nil {
				b.WriteString(`<h4 style="margin-top:14px">最近抓到的条目</h4><table><tr><th>标题</th><th>来源</th><th>社区</th><th>时间</th></tr>`)
				for rows.Next() {
					var t, com, u, pub, sn string
					if rows.Scan(&t, &com, &u, &pub, &sn) == nil {
						fmt.Fprintf(&b, `<tr><td><a href="%s" target="_blank">%s</a></td><td>%s</td><td>%s</td><td>%s</td></tr>`,
							html.EscapeString(u), html.EscapeString(t), html.EscapeString(sn), html.EscapeString(com), html.EscapeString(pub))
					}
				}
				rows.Close()
				b.WriteString(`</table>`)
			}
		}
		b.WriteString(`</div>`)
	case "clusters":
		clusters, err := s.CIE.Cluster(r.Context(), windowOf(r.URL.Query().Get("window")))
		b.WriteString(`<div class="pp-card"><h3>选题（Top 5）</h3>`)
		if err != nil {
			b.WriteString(`<div class="pp-muted">` + html.EscapeString(err.Error()) + ` · 先到「热点」添加来源并抓取</div>`)
		} else {
			for _, c := range clusters {
				fmt.Fprintf(&b, `<div style="margin:10px 0"><a href="/admin/content/clusters/%s"><b>%s</b></a> <span class="pp-badge">score %d</span> <span class="pp-badge">%s</span> <span class="pp-badge">risk %s</span>
<div class="pp-muted">%s</div><div class="pp-muted">与产品关系：受众匹配 %d / 产品匹配 %d（内容要能落到「选方向/写简历/投递/面试」之一）</div></div>`,
					c.ID, html.EscapeString(c.Title), c.Score, c.Confidence, c.Risk, html.EscapeString(c.WhyNow), c.Audience, c.Product)
			}
		}
		b.WriteString(`</div>`)
	case "candidates":
		rows, _ := s.CIE.DB.Query(`SELECT c.id,c.summary,MIN(COALESCE(v.platform,'')),MIN(COALESCE(v.status,'')),COALESCE(MAX(v.novelty_score),0)
			FROM content_candidates c LEFT JOIN cie_content_variants v ON v.candidate_id=c.id
			WHERE c.status<>'rejected' GROUP BY c.id ORDER BY c.created_at DESC LIMIT 30`)
		b.WriteString(`<div class="pp-card"><h3>生成 / 审核</h3><div class="pp-muted">真实候选（来自内容雷达，不含 demo_cv_*）</div>`)
		if rows != nil {
			b.WriteString(`<table><tr><th>候选</th><th>摘要</th><th>平台</th><th>状态</th><th>novelty</th></tr>`)
			for rows.Next() {
				var id, sum, plat, st string
				var nov int
				if rows.Scan(&id, &sum, &plat, &st, &nov) == nil {
					fmt.Fprintf(&b, `<tr><td><a href="/admin/content/candidates/%s">%s</a></td><td>%s</td><td>%s</td><td>%s</td><td>%d</td></tr>`,
						id, id, html.EscapeString(sum), plat, st, nov)
				}
			}
			rows.Close()
			b.WriteString(`</table>`)
		} else {
			b.WriteString(`<div class="pp-muted">还没有候选：选题 → 生成 5 个角度 → 选角度。</div>`)
		}
		b.WriteString(`</div>`)
	case "memory":
		rows, _ := s.CIE.DB.Query(`SELECT action,COALESCE(reason,''),COALESCE(created_at,'') FROM content_feedback ORDER BY created_at DESC LIMIT 50`)
		b.WriteString(`<div class="pp-card"><h3>素材 / 记忆</h3><div class="pp-muted">这里记录：审核动作、拒绝原因、生成指纹（用于 90 天去重）与表现回流。内容生成会读它避免重复。</div>`)
		if rows != nil {
			b.WriteString(`<table><tr><th>动作</th><th>原因/备注</th><th>时间</th></tr>`)
			for rows.Next() {
				var a, reason, at string
				if rows.Scan(&a, &reason, &at) == nil {
					fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%s</td></tr>`, a, html.EscapeString(reason), at)
				}
			}
			rows.Close()
			b.WriteString(`</table>`)
		} else {
			b.WriteString(`<div class="pp-muted">暂无记录。</div>`)
		}
		b.WriteString(`</div>`)
	}
	s.writeAdminShell(w, "content", "内容中心", "热点 → 选题 → 生成/审核 → 素材/记忆（雷达与工坊合并，旧 URL 301 到此）。", b.String())
}

// recommendedSources 内容页兜底展示（与 contentintel.RecommendedSources 同源：3 个 RSS + F5Bot）。
func recommendedSources() [][3]string {
	out := [][3]string{}
	for _, r := range contentintel.RecommendedSources() {
		out = append(out, [3]string{r.Name, r.Type, r.Note})
	}
	out = append(out, [3]string{"F5Bot 关键词邮件", "f5bot", "5 个关键词（internship/new grad/hiring/resume/interview）；邮件正文入站 → 30 条候选"})
	return out
}

func (s *Server) handleSettingsPage(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login?next=/admin/os/settings", http.StatusFound)
		return
	}
	tab := r.URL.Query().Get("tab")
	if tab == "" {
		tab = "business"
	}
	var b strings.Builder
	var profN int
	_ = s.Admin2.DB.QueryRow(`SELECT COUNT(1) FROM llm_profiles WHERE status='active'`).Scan(&profN)
	keyOK := strings.TrimSpace(os.Getenv("ZHIPU_API_KEY")) != ""
	fmt.Fprintf(&b, `<div class="pp-card" style="display:flex;justify-content:space-between;align-items:center">
<div><b>AI 配置</b> <span class="pp-muted">当前 %d 个 LLM Profile；API Key：%s</span></div>
<a class="pp-btn" href="/admin/os/settings?tab=ai">配置 LLM / Routing</a></div>`, profN, map[bool]string{true: "已配置", false: "未配置（生成会回落模板）"}[keyOK])
	b.WriteString(`<div style="display:flex;gap:8px;margin-bottom:14px">`)
	for _, t := range []struct{ k, label string }{
		{"business", "商业与权益"}, {"ai", "AI 与内容"},
		{"channels", "渠道与来源"}, {"compliance", "合规与团队"}, {"publish", "发布与审计"},
	} {
		cls := "pp-nav-item"
		if t.k == tab {
			cls += " on"
		}
		fmt.Fprintf(&b, `<a class="%s" href="/admin/os/settings?tab=%s">%s</a>`, cls, t.k, t.label)
	}
	b.WriteString(`</div>`)
	switch tab {
	case "business":
		rows, _ := s.Admin2.DB.Query(`SELECT key,value_json,value_type FROM config_parameters ORDER BY key LIMIT 100`)
		b.WriteString(`<div class="pp-card"><h3>商业与权益（配置参数）</h3><table><tr><th>key</th><th>当前值</th><th>类型</th></tr>`)
		if rows != nil {
			for rows.Next() {
				var k, v, t string
				if rows.Scan(&k, &v, &t) == nil {
					fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td>%s</td></tr>`, html.EscapeString(k), html.EscapeString(v), t)
				}
			}
			rows.Close()
		}
		b.WriteString(`</table><div class="pp-muted">改值走 draft → 审批 → canary → 发布 → 回滚（发布单在「数据/发布」区块）。</div></div>`)
	case "ai":
		rows, _ := s.Admin2.DB.Query(`SELECT id,name,provider,model,base_url,api_key_env,temperature,max_tokens,cost_cap_usd,daily_budget_usd,status FROM llm_profiles ORDER BY id`)
		b.WriteString(`<div class="pp-card"><h3>LLM Profiles（可就地修改）</h3><div class="pp-muted">API Key 只存环境变量名，不落库；成本 cap 是单次预算上限。</div>`)
		if rows != nil {
			for rows.Next() {
				var id, name, prov, model, base, keyEnv, status string
				var temp, cap, day float64
				var maxTok int
				if rows.Scan(&id, &name, &prov, &model, &base, &keyEnv, &temp, &maxTok, &cap, &day, &status) == nil {
					haveKey := strings.TrimSpace(os.Getenv(keyEnv)) != ""
					fmt.Fprintf(&b, `<form method="post" action="/admin/os/settings/llm/save" style="border-top:1px solid #E2E8F0;padding:10px 0;display:grid;grid-template-columns:repeat(4,1fr);gap:8px">
<input type="hidden" name="id" value="%s">
<div><div class="pp-muted">%s</div><b>%s</b><div class="pp-muted">%s · key %s</div></div>
<label>model<input class="pp-input" name="model" value="%s"></label>
<label>temperature<input class="pp-input" name="temperature" value="%.2f"></label>
<label>max_tokens<input class="pp-input" name="max_tokens" value="%d"></label>
<label>cap USD<input class="pp-input" name="cost_cap_usd" value="%.3f"></label>
<label>日预算<input class="pp-input" name="daily_budget_usd" value="%.2f"></label>
<label>api_key_env<input class="pp-input" name="api_key_env" value="%s"></label>
<label>status<select name="status"><option%s>active</option><option%s>disabled</option></select></label>
<div><button class="pp-btn">保存</button></div></form>`,
						id, html.EscapeString(name), html.EscapeString(prov), html.EscapeString(prov),
						map[bool]string{true: "✅ " + keyEnv, false: "❌ 缺 " + keyEnv}[haveKey],
						html.EscapeString(model), temp, maxTok, cap, day, html.EscapeString(keyEnv),
						map[bool]string{true: " selected", false: ""}[status == "active"],
						map[bool]string{true: " selected", false: ""}[status != "active"])
				}
			}
			rows.Close()
		}
		b.WriteString(`<div class="pp-muted">保存后立即生效（内容生成按 Routing 选 profile）。Test 会检查环境变量是否存在。</div>
<form method="post" action="/admin/os/settings/llm/test"><button class="pp-btn ghost">Test 全部 Profile</button></form></div>`)
		rrows, _ := s.Admin2.DB.Query(`SELECT task_type,COALESCE(platform,''),COALESCE(language,''),profile_id,priority FROM llm_routes ORDER BY priority LIMIT 30`)
		b.WriteString(`<div class="pp-card"><h3>Routing 矩阵</h3><table><tr><th>task</th><th>platform</th><th>language</th><th>profile</th><th>priority</th></tr>`)
		if rrows != nil {
			for rrows.Next() {
				var t, p, l, pid string
				var pr int
				if rrows.Scan(&t, &p, &l, &pid, &pr) == nil {
					fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%d</td></tr>`, t, p, l, pid, pr)
				}
			}
			rrows.Close()
		}
		b.WriteString(`</table></div>`)
		b.WriteString(`<div class="pp-card"><h3>LLM 成本（修正口径）</h3>
<div class="pp-muted">cost_cap_usd 是<b>单次预算上限</b>，不是单价。实际成本 = tokens × 价目 + cache。</div>
<table><tr><th>任务</th><th>单次预算上限</th><th>最近 30 天实际成本/次</th></tr>
<tr><td>flash 教练（1.2k in + 0.6k out）</td><td>≤ $0.002</td><td>≈ $0.00037（按价目 0.8/2.8 元/M 估算）</td></tr>
<tr><td>growth 内容生成</td><td>≤ $0.01</td><td>需接入 llm_logs 聚合（当前无数据）</td></tr>
<tr><td>quality 评审</td><td>≤ $0.05</td><td>需接入 llm_logs 聚合（当前无数据）</td></tr></table>
<div class="pp-muted">禁止显示“$0.01/次”。5 次/月 ≈ $0.002/用户/月；1 万免费活跃 ≈ $18/月。</div></div>`)
	case "channels":
		b.WriteString(`<div class="pp-card"><h3>渠道与来源</h3><ul>
<li>Reddit：<a href="/admin/growth/accounts">账号连接 / 测试 / 测试帖</a></li>
<li>X：<a href="/admin/os/settings?tab=ai">OAuth2 PKCE 配置（X_CLIENT_ID）</a></li>
<li>Email：Resend（RESEND_API_KEY + NOTIFY_FROM）</li>
<li>来源：<a href="/admin/content?tab=trends">内容中心 · 热点</a>（RSS/Reddit/HN/Google News）</li></ul></div>`)
	case "compliance":
		b.WriteString(`<div class="pp-card"><h3>合规与团队</h3><div class="pp-muted">禁用词/承诺词在内容生成时强制；退订名单/数据删除在 Growth；双人审批用于价格/额度改动。</div></div>`)
	case "publish":
		b.WriteString(`<div class="pp-card"><h3>发布与审计</h3><div class="pp-muted">发布单状态 draft→approved→canary→published→rolled_back；逐字段 diff 与回滚在数据/发布区块。</div>
<ul><li><a href="/admin/os/plans">运营计划（排期/发布）</a></li><li><a href="/admin/content?tab=candidates">内容审核</a></li></ul></div>`)
	}
	s.writeAdminShell(w, "settings", "设置", "统一设置：商业/AI/渠道/合规/发布（替代旧配置中心与 LLM 页）。", b.String())
}

func (s *Server) handleCIECandidateDetail(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login?next=/admin/content", http.StatusFound)
		return
	}
	id := r.PathValue("id")
	var clusterID, angleID, summary, status, srcJSON string
	if err := s.CIE.DB.QueryRow(`SELECT cluster_id,angle_id,summary,status,sources_json FROM content_candidates WHERE id=?`, id).
		Scan(&clusterID, &angleID, &summary, &status, &srcJSON); err != nil {
		http.Error(w, "候选不存在", http.StatusNotFound)
		return
	}
	var sources []string
	_ = json.Unmarshal([]byte(srcJSON), &sources)
	isJSON := strings.Contains(r.Header.Get("Accept"), "application/json")
	rows, _ := s.CIE.DB.Query(`SELECT id,platform,title,body,status,novelty_score,similarity,novelty_reason,risk
		FROM cie_content_variants WHERE candidate_id=? ORDER BY platform,created_at`, id)
	var b strings.Builder
	b.WriteString(`<div class="pp-card"><h3>候选 ` + html.EscapeString(id) + `</h3><div class="pp-muted">` + html.EscapeString(summary) + `</div>
<div class="pp-muted">cluster ` + html.EscapeString(clusterID) + ` · angle ` + html.EscapeString(angleID) + ` · 状态 ` + html.EscapeString(status) + `</div>
<div class="pp-muted">来源：` + html.EscapeString(strings.Join(sources, " ")) + `</div></div>`)
	b.WriteString(`<div class="pp-card"><h3>平台稿</h3><table><tr><th>平台</th><th>状态</th><th>novelty</th><th>similarity</th><th>risk</th><th>标题</th><th>操作</th></tr>`)
	if rows != nil {
		for rows.Next() {
			var vid, plat, title, body, st, reason, risk string
			var nov int
			var sim float64
			if rows.Scan(&vid, &plat, &title, &body, &st, &nov, &sim, &reason, &risk) == nil {
				ops := ""
				if st != "rejected" {
					ops = fmt.Sprintf(`<form method="post" action="/admin/content/approve" style="display:inline"><input type="hidden" name="candidate_id" value="%s"><input type="hidden" name="variant_id" value="%s"><button class="pp-btn">批准</button></form>
<form method="post" action="/admin/content/push" style="display:inline"><input type="hidden" name="candidate_id" value="%s"><input type="hidden" name="variant_id" value="%s"><input type="hidden" name="platform" value="%s"><input type="hidden" name="subreddit" value="college"><button class="pp-btn ghost">推运营计划</button></form>`, id, vid, id, vid, plat)
				}
				fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%d</td><td>%.2f</td><td>%s</td><td>%s</td><td>%s</td></tr>`,
					plat, st, nov, sim, risk, html.EscapeString(clipStr(title, 40)), ops)
			}
		}
		rows.Close()
	}
	b.WriteString(`</table><div class="pp-muted">与历史相似度 >0.90 会被拒绝（上面显示 rejected）。批准后可推入运营计划生成 publish job。</div></div>`)
	if isJSON {
		WriteJSON(w, http.StatusOK, map[string]any{"candidate_id": id, "status": status, "summary": summary})
		return
	}
	s.writeAdminShell(w, "content", "候选 · "+id, "编辑/批准/推运营计划", b.String())
}

func clipStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func (s *Server) handleLLMProfileSave(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	id := r.FormValue("id")
	if strings.TrimSpace(id) == "" {
		http.Error(w, "缺 id", http.StatusBadRequest)
		return
	}
	temp, _ := strconv.ParseFloat(r.FormValue("temperature"), 64)
	cap, _ := strconv.ParseFloat(r.FormValue("cost_cap_usd"), 64)
	day, _ := strconv.ParseFloat(r.FormValue("daily_budget_usd"), 64)
	maxTok, _ := strconv.Atoi(r.FormValue("max_tokens"))
	status := r.FormValue("status")
	if status != "active" && status != "disabled" {
		status = "active"
	}
	_, err := s.Admin2.DB.Exec(`UPDATE llm_profiles SET model=?,api_key_env=?,temperature=?,max_tokens=?,cost_cap_usd=?,daily_budget_usd=?,status=?,updated_at=datetime('now') WHERE id=?`,
		strings.TrimSpace(r.FormValue("model")), strings.TrimSpace(r.FormValue("api_key_env")), temp, maxTok, cap, day, status, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/platform/ai", http.StatusFound)
}

func (s *Server) handleLLMProfileTest(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	rows, _ := s.Admin2.DB.Query(`SELECT id,api_key_env FROM llm_profiles`)
	var b strings.Builder
	b.WriteString(`<div class="pp-card"><h3>LLM Test 结果</h3><table><tr><th>profile</th><th>key_env</th><th>状态</th></tr>`)
	if rows != nil {
		for rows.Next() {
			var id, env string
			if rows.Scan(&id, &env) == nil {
				ok := strings.TrimSpace(os.Getenv(env)) != ""
				fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%s</td></tr>`, id, env, map[bool]string{true: "✅ 环境变量存在", false: "❌ 未设置（生成回落模板）"}[ok])
			}
		}
		rows.Close()
	}
	b.WriteString(`</table><p><a href="/admin/os/settings?tab=ai">返回 AI 设置</a></p></div>`)
	s.writeAdminShell(w, "settings", "LLM Test", "只检查 key 是否存在；真实调用会消耗额度。", b.String())
}

// legacyEmbed 把旧配置中心（简历优化/面试工作流）内联进新后台（非 iframe）。
func (s *Server) legacyEmbed(r *http.Request) (string, string) {
	rec := httptest.NewRecorder()
	s.handleAdminPage(rec, r)
	raw := rec.Body.String()
	var styles strings.Builder
	reStyle := regexp.MustCompile(`(?s)<style>(.*?)</style>`)
	for _, m := range reStyle.FindAllStringSubmatch(raw, -1) {
		styles.WriteString("<style>" + m[1] + "</style>")
	}
	body := raw
	if i := strings.Index(raw, "<body"); i >= 0 {
		body = raw[i:]
	}
	if i := strings.Index(body, ">"); i >= 0 {
		body = body[i+1:]
	}
	if i := strings.Index(body, "</body>"); i >= 0 {
		body = body[:i]
	}
	// 旧页可能带自己的 <h1> 标题，保留内容即可
	return styles.String(), `<div class="pp-card"><h3>主流程配置（简历优化 / 面试工作流）</h3>
<div class="pp-muted">原配置中心已内嵌（同一页面，非 iframe）；Prompt/模型/工作流参数仍在原位置。</div></div>` + body
}
