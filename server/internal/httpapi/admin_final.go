// admin_final.go — v9.15.2 管理后台最终重构（唯一执行口径 ADMIN-CONSOLE-FINAL-REQUIREMENT.md）。
//
// 一级导航只允许 6 个：总览 / 运营 / 产品 / 平台 / 数据 / 系统。
// 旧 URL 全部 301/302，不允许 404；未在需求页面处置表内的页面不新增。
// 配置归口：产品（价格/权益/流程/模板）↔ 平台（模型/Prompt/数据流/渠道/来源/合规）↔ 系统（团队/发布/租户/归档）。
package httpapi

import (
	"os"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/admin2"
	"pivotpath/server/internal/analytics"
	"pivotpath/server/internal/config"
	"pivotpath/server/internal/contentintel"
	"pivotpath/server/internal/version"
)

/* ---------- 外壳 ---------- */

func (s *Server) finalAuthed(w http.ResponseWriter, r *http.Request) bool {
	if s.osAuthed(r) {
		return true
	}
	next := url.QueryEscape(r.URL.RequestURI())
	http.Redirect(w, r, "/admin/os/login?next="+next, http.StatusFound)
	return false
}

// introLine 每个页面顶部固定一句：做什么 / 多久看一次 / 谁负责。
func introLine(what, cadence, owner string) string {
	return fmt.Sprintf(`<div class="pp-card" style="border-left:3px solid #2563EB;margin-bottom:14px"><b>这个页面用来做什么：</b>%s <span class="pp-muted">· 看多久一次：%s · 谁负责：%s</span></div>`,
		html.EscapeString(what), html.EscapeString(cadence), html.EscapeString(owner))
}

func (s *Server) finalPage(w http.ResponseWriter, r *http.Request, active, title, sub, body string) {
	s.writeAdminShell(w, active, title, sub, body)
}

func redirectHandler(to string, code int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, to, code)
	}
}

func redirectKeepQuery(base string, code int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.RawQuery; q != "" {
			http.Redirect(w, r, base+"?"+q, code)
			return
		}
		http.Redirect(w, r, base, code)
	}
}

/* ---------- 小工具 ---------- */

func nowUTC() time.Time { return time.Now().UTC() }

func esc(s string) string { return html.EscapeString(s) }

func moneyF(f float64) string { return fmt.Sprintf("%.2f", f) }

func topN(m map[string]int, n int) []struct {
	Key string
	N   int
} {
	out := make([]struct {
		Key string
		N   int
	}, 0, len(m))
	for k, v := range m {
		out = append(out, struct {
			Key string
			N   int
		}{k, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].N > out[j].N })
	if len(out) > n {
		out = out[:n]
	}
	return out
}

/* ---------- 旧后台：只读归档 ---------- */

// handleLegacyReadOnly /admin/legacy 冻结为只读：保留旧页面内容供排查/对照，
// 注入横幅并禁用所有表单提交（写操作只允许走 6 域新页面）。
func (s *Server) handleLegacyReadOnly(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login?next=/admin/legacy", http.StatusFound)
		return
	}
	rec := httptest.NewRecorder()
	s.handleAdminPage(rec, r)
	body := rec.Body.String()
	banner := `<div style="position:sticky;top:0;z-index:99;background:#FEF2F2;color:#991B1B;border-bottom:1px solid #FECACA;padding:10px 18px;font:14px -apple-system,system-ui">
旧后台归档 · 只读：此页不再写生产配置（表单已禁用）。改配置请回 <a style="color:#B91C1C" href="/admin/os/overview">总览</a> 的 产品/平台/系统 三域。</div>`
	body = strings.Replace(body, "<body>", "<body>"+banner, 1)
	script := `<script>document.querySelectorAll('form').forEach(function(f){f.addEventListener('submit',function(e){e.preventDefault();alert('旧后台只读，请到新后台对应域修改');});});
document.querySelectorAll('button[type=submit],input[type=submit]').forEach(function(b){b.disabled=true;b.title='旧后台只读';});</script>`
	body = strings.Replace(body, "</body>", script+"</body>", 1)
	for k, vs := range rec.Header() {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

/* ---------- 路由 ---------- */

func (s *Server) routesAdminFinal() {
	m := s.mux

	// 总览
	m.HandleFunc("GET /admin/os/overview", s.handleFinalOverview)
	m.HandleFunc("GET /admin/os/tasks", s.handleOSPage("tasks"))

	// 运营（内容/计划已有；计划页新增 duplicate 路由）
	m.HandleFunc("POST /admin/os/plans/{id}/duplicate", s.handlePlanDuplicate)

	// 产品
	m.HandleFunc("GET /admin/product/skus", func(w http.ResponseWriter, r *http.Request) { s.handleProductSKUs(w, r) })
	m.HandleFunc("GET /admin/product/config", func(w http.ResponseWriter, r *http.Request) { s.handleProductConfigPage(w, r) })
	m.HandleFunc("GET /admin/product/journey", func(w http.ResponseWriter, r *http.Request) { s.handleProductJourney(w, r) })
	m.HandleFunc("POST /admin/product/pricing/save", s.handleProductPricingSave)
	m.HandleFunc("POST /admin/platform/gate/save", s.handlePlatformGateSave)
	m.HandleFunc("POST /admin/product/feature/save", s.handleProductFeatureSave)
	m.HandleFunc("GET /admin/product/templates", s.handleProductTemplates)
	m.HandleFunc("GET /admin/product/experiments", s.handleProductExperiments)
	m.HandleFunc("GET /admin/product/student", s.handleStudentLinePage)

	// 平台
	m.HandleFunc("GET /admin/platform/ai", func(w http.ResponseWriter, r *http.Request) { s.handlePlatformAI(w, r) })
	m.HandleFunc("GET /admin/platform/interview", s.handlePlatformInterview)
	m.HandleFunc("POST /admin/platform/interview/save", s.handlePlatformInterviewSave)
	m.HandleFunc("GET /api/admin/interview/config", s.requireAdmin(s.handleAdminInterviewConfigJSON))
	m.HandleFunc("POST /admin/platform/ai/models/save", s.handlePlatformAIModelSave)
	m.HandleFunc("POST /admin/platform/ai/models/test", s.handlePlatformAIModelTest)
	// r118 开发端点：任意提示词打任意模型（提示词实验用，admin 鉴权，不落库）
	if strings.TrimSpace(os.Getenv("PIVOTPATH_DEV_LLM")) != "0" {
		m.HandleFunc("POST /api/admin/dev/llm", s.requireAdmin(s.handleDevLLM))
	}
	m.HandleFunc("POST /admin/platform/ai/models/probe", s.handleAdminModelProbe)
	m.HandleFunc("POST /admin/platform/ai/profiles/save", s.handleLLMProfileSave)
	m.HandleFunc("GET /admin/platform/prompts", func(w http.ResponseWriter, r *http.Request) { s.handlePlatformPrompts(w, r) })
	m.HandleFunc("GET /admin/platform/prompts/slot", s.handleAdminPromptSlotJSON)
	m.HandleFunc("POST /admin/platform/prompts/save", s.handlePlatformPromptSave)
	m.HandleFunc("POST /admin/platform/prompts/publish", s.handlePlatformPromptPublish)
	m.HandleFunc("GET /admin/platform/flow", s.handleWorkflowGraphPage)
	m.HandleFunc("POST /admin/platform/flow/bind", s.handleWorkflowBind)
	m.HandleFunc("POST /admin/platform/flow/global-default", s.handleWorkflowGlobalDefault)
	m.HandleFunc("POST /admin/platform/flow/clear-bindings", s.handleWorkflowClearBindings)
	m.HandleFunc("GET /admin/platform/flow/stream", s.handleWorkflowStream)
	m.HandleFunc("GET /admin/platform/channels", s.handleGrowthAccountsPage)
	m.HandleFunc("POST /admin/platform/channels/connect", s.handleGrowthAccountsConnect)
	m.HandleFunc("POST /admin/platform/channels/{id}/test", s.handleGrowthAccountsTest)
	m.HandleFunc("POST /admin/platform/channels/{id}/testpost", s.handleGrowthAccountsTestPost)
	m.HandleFunc("GET /admin/platform/sources", func(w http.ResponseWriter, r *http.Request) { s.handlePlatformSources(w, r) })
	m.HandleFunc("POST /admin/platform/sources/add", s.handlePlatformSourceAdd)
	m.HandleFunc("POST /admin/platform/sources/refresh", s.handlePlatformSourceRefresh)
	m.HandleFunc("POST /admin/platform/sources/f5bot", s.handlePlatformSourceF5Bot)
	m.HandleFunc("GET /admin/platform/compliance", s.handlePlatformCompliance)

	// 数据
	m.HandleFunc("GET /admin/data", s.handleDataPage)
	m.HandleFunc("GET /admin/data/{$}", s.handleDataPage)

	// 系统
	m.HandleFunc("GET /admin/system/team", s.handleSystemTeam)
	m.HandleFunc("GET /admin/system/releases", func(w http.ResponseWriter, r *http.Request) { s.handleSystemReleases(w, r) })
	m.HandleFunc("POST /admin/system/releases/{id}/approve", s.handleSystemReleaseApprove)
	m.HandleFunc("POST /admin/system/releases/{id}/canary", s.handleSystemReleaseCanary)
	m.HandleFunc("POST /admin/system/releases/{id}/publish", s.handleSystemReleasePublish)
	m.HandleFunc("POST /admin/system/releases/{id}/rollback", s.handleSystemReleaseRollback)
	m.HandleFunc("GET /admin/system/tenants", s.handleSystemTenants)
	m.HandleFunc("GET /admin/system/archive", s.handleSystemArchive)

	// 客户端事件埋点（白名单 20 事件）
	m.HandleFunc("POST /api/analytics/event", s.requireAuthOrDevice(s.handleAnalyticsEvent))
	m.HandleFunc("POST /api/events", s.requireAuthOrDevice(s.handleEventsBatch))
	m.HandleFunc("POST /api/admin/analytics/etl", s.requireAdmin(s.handleAnalyticsETL))
	m.HandleFunc("POST /api/admin/analytics/downloads", s.requireAdmin(s.handleAnalyticsDownloads))
	m.HandleFunc("POST /admin/data/etl", s.handleDataETLForm)

	// 旧 URL：301/302（页面处置表逐条）
	m.HandleFunc("GET /admin/os", redirectHandler("/admin/os/overview", http.StatusFound))
	m.HandleFunc("GET /admin/os/", redirectHandler("/admin/os/overview", http.StatusFound))
	m.HandleFunc("GET /admin/legacy", s.handleLegacyReadOnly)
	m.HandleFunc("GET /admin/legacy/", s.handleLegacyReadOnly)
	m.HandleFunc("GET /admin/os/settings", s.handleLegacySettingsRedirect)
	m.HandleFunc("GET /admin/os/config", redirectHandler("/admin/product/skus", http.StatusMovedPermanently))
	m.HandleFunc("GET /admin/os/llm", redirectHandler("/admin/platform/ai", http.StatusMovedPermanently))
	m.HandleFunc("GET /admin/os/experiments", redirectHandler("/admin/product/experiments", http.StatusMovedPermanently))
	m.HandleFunc("GET /admin/os/metrics", redirectHandler("/admin/data", http.StatusMovedPermanently))
	m.HandleFunc("GET /admin/os/payments", redirectHandler("/admin/product/skus?tab=revenue", http.StatusMovedPermanently))
	m.HandleFunc("GET /admin/os/workflow", redirectKeepQuery("/admin/platform/flow", http.StatusMovedPermanently))
	m.HandleFunc("GET /admin/os/workflow/models", redirectHandler("/admin/platform/ai", http.StatusMovedPermanently))
	m.HandleFunc("GET /admin/growth/accounts", redirectHandler("/admin/platform/channels", http.StatusMovedPermanently))
	m.HandleFunc("GET /admin/config/{rest...}", redirectHandler("/admin/product/skus", http.StatusMovedPermanently))
	// 旧 OS 泛路由：剩余旧 tab 全部 302 到新家（不 404）
	m.HandleFunc("GET /admin/os/{tab}", s.handleLegacyOSTab)
}

// handleLegacySettingsRedirect /admin/os/settings 按原 tab 拆到产品/平台/系统。
func (s *Server) handleLegacySettingsRedirect(w http.ResponseWriter, r *http.Request) {
	tab := r.URL.Query().Get("tab")
	to := "/admin/platform/ai"
	switch tab {
	case "business", "pricing", "sku":
		to = "/admin/product/skus"
	case "channels":
		to = "/admin/platform/channels"
	case "compliance":
		to = "/admin/platform/compliance"
	case "publish", "release", "releases":
		to = "/admin/system/releases"
	case "mainflow":
		to = "/admin/platform/flow"
	}
	http.Redirect(w, r, to, http.StatusMovedPermanently)
}

// handleLegacyOSTab 未迁移的旧 tab → 新家（旧 URL 不 404）。
func (s *Server) handleLegacyOSTab(w http.ResponseWriter, r *http.Request) {
	to := map[string]string{
		"config": "/admin/product/skus", "llm": "/admin/platform/ai",
		"growth": "/admin/content?tab=candidates", "experiments": "/admin/product/experiments",
		"metrics": "/admin/data", "payments": "/admin/product/skus?tab=revenue",
		"settings": "/admin/platform/ai", "workflow": "/admin/platform/flow",
		"overview": "/admin/os/overview",
	}[r.PathValue("tab")]
	if to == "" {
		to = "/admin/os/overview"
	}
	http.Redirect(w, r, to, http.StatusFound)
}

/* ---------- 总览 ---------- */

func (s *Server) handleFinalOverview(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	ov, _ := s.osOverview()
	today := nowUTC().Format("2006-01-02")
	q := func(query string, args ...any) int {
		var n int
		_ = s.Store.DB.QueryRow(query, args...).Scan(&n)
		return n
	}
	qf := func(query string, args ...any) float64 {
		var f float64
		_ = s.Store.DB.QueryRow(query, args...).Scan(&f)
		return f
	}
	appOpen := q(`SELECT COUNT(*) FROM fact_user_day WHERE date=? AND opened=1`, today)
	paidToday := qf(`SELECT COALESCE(SUM(gross_usd),0) FROM fact_revenue WHERE substr(occurred_at,1,10)=?`, today)
	llmToday := qf(`SELECT COALESCE(SUM(cost_usd),0) FROM fact_llm_call WHERE substr(occurred_at,1,10)=?`, today)
	contentToday := q(`SELECT COUNT(*) FROM cie_content_variants WHERE substr(created_at,1,10)=?`, today)
	pendingReview := q(`SELECT COUNT(*) FROM content_candidates WHERE status IN ('draft','pending','review')`)
	tasksOpen := q(`SELECT COUNT(*) FROM ops_tasks WHERE status NOT IN ('done','complete','cancelled')`)
	releaseDraft := q(`SELECT COUNT(*) FROM config_releases WHERE status IN ('draft')`)

	alerts := []string{}
	var srcFail int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM trend_sources WHERE last_error<>''`).Scan(&srcFail)
	if srcFail > 0 {
		alerts = append(alerts, fmt.Sprintf("内容来源失败 %d 个（去 平台→内容来源 修）", srcFail))
	}
	var pubFail int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM ops_plan_runs WHERE status='failed' AND datetime(started_at) > datetime('now','-1 day')`).Scan(&pubFail)
	if pubFail > 0 {
		alerts = append(alerts, fmt.Sprintf("过去 24h 发布失败 %d 次（去 运营→运营计划 看日志）", pubFail))
	}
	var capHit int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM llm_calls WHERE ok=0 AND datetime(created_at) > datetime('now','-1 day')`).Scan(&capHit)
	if capHit > 0 {
		alerts = append(alerts, fmt.Sprintf("过去 24h LLM 异常 %d 次（去 平台→AI 模型与路由）", capHit))
	}
	if releaseDraft > 0 {
		alerts = append(alerts, fmt.Sprintf("配置待发布 %d 单（去 系统→发布与审计）", releaseDraft))
	}

	var b strings.Builder
	b.WriteString(introLine("今日下载/打开、付费/收入/成本、内容与待办一眼看完；有红色告警先处理。", "每天 2 分钟", "运营负责人"))
	b.WriteString(`<h1>总览</h1>`)
	if len(alerts) > 0 {
		b.WriteString(`<div class="pp-card" style="border-left:3px solid #DC2626"><b>红色告警</b><ul>`)
		for _, a := range alerts {
			b.WriteString(`<li>` + esc(a) + `</li>`)
		}
		b.WriteString(`</ul></div>`)
	}
	b.WriteString(`<div class="pp-grid">`)
	kpi := func(v, l, d string) {
		b.WriteString(`<div class="pp-card"><div style="font-size:26px;font-weight:700">` + v + `</div><div class="pp-muted">` + l + `</div><div class="pp-muted">` + d + `</div></div>`)
	}
	kpi(itoa(intOf(ov["students"])), "学生档案", "激活 "+itoa(intOf(ov["activated"])))
	kpi(itoa(intOf(ov["weekly_active"])), "学生周活", "last 7 days")
	kpi(itoa(appOpen), "今日打开（事实表）", today)
	kpi(itoa(intOf(ov["brags"])), "brag 总数", "学生证据")
	kpi(itoa(intOf(ov["interview_accounts"])), "完成面试账户", "面试线")
	kpi(moneyF(paidToday), "今日收入", "事实表")
	kpi(moneyF(llmToday), "今日 LLM 成本", "USD")
	kpi(itoa(contentToday), "今日内容产出", "variants")
	kpi(itoa(pendingReview), "待审内容", "运营→内容")
	kpi(itoa(tasksOpen), "未完成待办", "运营→任务")
	kpi(itoa(releaseDraft), "配置待发布", "系统→发布")
	b.WriteString(`</div>`)
	b.WriteString(`<div class="pp-card"><h3>往哪走</h3><div class="pp-muted">每天：总览 2 分钟 → 运营（内容/计划/任务）→ 有红点先修。每周：数据 15 分钟。低频：产品/平台/系统只改配置，不写代码。</div></div>`)
	s.finalPage(w, r, "overview", "总览", "今日下载/打开/付费/收入/成本/内容/待办 + 红色告警", b.String())
}

func intOf(v any) int {
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	}
	return 0
}
func itoa(n int) string { return strconv.Itoa(n) }

// handlePlanDuplicate 复制计划（运营 → 运营计划 · Duplicate）。
func (s *Server) handlePlanDuplicate(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	if _, err := s.OSPlan.Duplicate(r.PathValue("id")); err != nil {
		http.Error(w, "复制失败："+err.Error(), http.StatusBadRequest)
		return
	}
	http.Redirect(w, r, "/admin/os/plans", http.StatusFound)
}

/* ---------- 产品：SKU 与权益 ---------- */

type pricingDoc struct {
	Table []config.PricingItem `json:"table"`
}

func (s *Server) pricingTable() []config.PricingItem {
	var doc pricingDoc
	_ = json.Unmarshal(s.Cfg.Server().Pricing, &doc)
	return doc.Table
}

func (s *Server) productParams() []admin2.Param {
	all, _ := s.Admin2.Params()
	out := []admin2.Param{}
	for _, p := range all {
		k := strings.ToLower(p.Key)
		if strings.HasPrefix(k, "free.") || strings.HasPrefix(k, "student.") || strings.HasPrefix(k, "entitlement.") ||
			strings.HasPrefix(k, "referral.") || strings.HasPrefix(k, "campaign.") || strings.HasPrefix(k, "pricing.") ||
			strings.HasPrefix(k, "trial.") || strings.HasPrefix(k, "coupon.") {
			out = append(out, p)
		}
	}
	return out
}

func (s *Server) releaseFormHTML(action, scope, back string) string {
	scopeKey := "platform"
	if strings.Contains(scope, "pricing.") || strings.Contains(scope, "free.") || strings.Contains(scope, "entitlement.") ||
		strings.Contains(scope, "referral.") || strings.Contains(scope, "campaign.") || strings.Contains(scope, "template.") ||
		strings.Contains(scope, "flow.") || strings.Contains(scope, "journey.") || strings.Contains(scope, "onboarding.") ||
		strings.Contains(scope, "paywall.") || strings.Contains(scope, "trial.") || strings.Contains(scope, "coupon.") {
		scopeKey = "product"
	}
	opts := strings.Builder{}
	for _, p := range s.productParams() {
		fmt.Fprintf(&opts, `<option value="%s">%s</option>`, esc(p.Key), esc(p.Label))
	}
	return fmt.Sprintf(`<form method="post" action="%s" class="row" style="margin-top:10px">
<input type="hidden" name="scope" value="%s"><input type="hidden" name="back" value="%s">
<input class="pp-input" name="key" list="ppParamKeys" placeholder="参数 key（%s）" style="width:280px">
<datalist id="ppParamKeys">%s</datalist>
<input class="pp-input" name="value" placeholder="新值（JSON 或文本）" style="width:220px">
<input class="pp-input" name="note" placeholder="变更原因（必填）" style="width:240px">
<button class="pp-btn">建发布单（draft → 双人审批 → canary → 发布）</button></form>
<div class="pp-muted" style="margin-top:6px">只允许 %s 归口的 key（下拉里是已注册、且业务真正会读取的参数）；改完走发布单；价格/免费额度/权益需 Product+Finance 双人审批。</div>`,
		esc(action), scopeKey, esc(back), esc(scope), opts.String(), esc(scope))
}

func (s *Server) handleProductSKUs(w http.ResponseWriter, r *http.Request, flash ...string) {
	if !s.finalAuthed(w, r) {
		return
	}
	table := s.pricingTable()
	var b strings.Builder
	b.WriteString(introLine("SKU、价格、币种、周期、权益矩阵、免费额度、校园 code、推荐奖励；价格只在这里改。", "低频（调价/上新时）", "产品负责人 + 财务第二签"))
	b.WriteString(`<h1>SKU 与权益</h1>`)
	if e := r.URL.Query().Get("err"); e != "" {
		b.WriteString(`<div class="pp-card">❌ ` + esc(e) + `</div>`)
	}
	if m := r.URL.Query().Get("msg"); m != "" {
		b.WriteString(`<div class="pp-card">` + esc(m) + `</div>`)
	}
	if len(flash) > 0 && flash[0] != "" {
		b.WriteString(`<div class="pp-card">` + esc(flash[0]) + `</div>`)
	}
	// v7.1 主入口：统一 SKU 目录（catalog.skus）放在最前；旧 pricing/quota 只作为折叠对照。
	b.WriteString(s.skuCardHTML())
	b.WriteString(`<details class="pp-card"><summary style="cursor:pointer;font-weight:600">旧价格表（config pricing.table · legacy，仅对照；v7.1 计费不读它）</summary><div class="pp-muted" style="margin:8px 0">改价请用下方「产品 SKU 目录（catalog.skus）」；此处仅保留历史对照。</div><table><tr><th>ID</th><th>名称</th><th>价格</th><th>周期</th><th>类型</th><th>市场</th><th>权益</th></tr>`)
	for _, it := range table {
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td>%s</td><td class="pp-muted">%s</td></tr>`,
			esc(it.ID), esc(it.Name), esc(it.Price), esc(it.Period), esc(it.Kind), esc(it.Market), esc(it.Includes))
	}
	b.WriteString(`</table></details>`)
	b.WriteString(`<details class="pp-card"><summary style="cursor:pointer;font-weight:600">旧权益矩阵 / 免费额度（config_parameters · legacy，仅对照）</summary><div class="pp-muted" style="margin:8px 0">v7.1 配额/SKU 权益以 <code>config_items</code> 的 <code>quota.*</code> 与 <code>catalog.skus.grants</code> 为准；本表只读对照。</div><table><tr><th>key</th><th>当前值</th><th>默认</th><th>范围</th><th>说明</th></tr>`)
	for _, p := range s.productParams() {
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%v</td><td>%v</td><td>%v – %v %s</td><td class="pp-muted">%s</td></tr>`,
			esc(p.Key), p.Value, p.Default, p.Min, p.Max, esc(p.Unit), esc(p.Label))
	}
	b.WriteString(`</table></details>`)
	// v9.15.3：调价走 server.json pricing.table（保存即热更 + 审计 + 回滚），
	// 不再给「发布单」——旧入口只能写 config_parameters.pricing.*，而计费/付费墙根本不读那些键。
	b.WriteString(`<details class="pp-card"><summary style="cursor:pointer;font-weight:600">旧调价入口（server.json pricing.table · legacy，仅兼容）</summary><div class="pp-muted" style="margin:8px 0">v7.1 改价请用上方 SKU 卡片；此入口保留给旧 server.json 价格表，保存后只影响 legacy 展示。</div>
<form method="post" action="/admin/product/pricing/save" class="row" style="margin-top:6px">
<select class="pp-input" name="id" style="width:220px">`)
	for _, it := range table {
		fmt.Fprintf(&b, `<option value="%s">%s（%s）</option>`, esc(it.ID), esc(it.ID), esc(it.Price))
	}
	b.WriteString(`</select>
<input class="pp-input" name="price" placeholder="展示价，如 ¥29.7" style="width:150px">
<input class="pp-input" name="price_num" placeholder="计费数字，如 29.7" style="width:120px">
<input class="pp-input" name="actor" placeholder="发起人（Product）" style="width:150px">
<input class="pp-input" name="approver" placeholder="审批人（Finance）" style="width:150px">
<button class="pp-btn">保存并热更</button></form>
<div class="pp-muted" style="margin-top:6px">写入 server.json pricing.table → 原子写 + 热重载 + 审计；付费墙/下单立即读取新价（无需重启）。两个签署人必须不同。</div></details>`)
	// r21：岗位发现 / H-1B 公开数据管理入口。
	b.WriteString(`<div class="pp-card"><h3>岗位发现 / H-1B</h3><div class="pp-muted">公开 ATS 公司源（Greenhouse/Lever）、一键抓取、USCIS H-1B 公开历史导入、别名与岗位下架。</div><div style="margin-top:8px"><a class="pp-btn" href="/admin/product/jobs">打开岗位发现管理页 →</a></div></div>`)
	// 配置项全审计是独立页面（99 键矩阵）；SKU 页只保留入口，避免 30k 长页。
	b.WriteString(`<div class="pp-card"><h3>配置项全审计（99 键）</h3><div class="pp-muted">pricing / quota / feature / model / jobs / invite 的 key、类型、默认、范围、读取点、热生效、落库状态与草稿发布/回滚。</div><div style="margin-top:8px"><a class="pp-btn" href="/admin/product/config">打开配置项审计 →</a></div></div>`)
	// r17：邀请制灰度——批量生成/看/撤销邀请码（最小可用）。
	b.WriteString(s.inviteCardHTML())
	b.WriteString(`<div class="pp-card"><h3>免费额度/学生价（config_parameters 发布单）</h3>`)
	b.WriteString(s.releaseFormHTML("/admin/os/config/release", "free./student./interview_pack./referral.", "/admin/product/skus"))
	b.WriteString(`<div class="pp-muted" style="margin-top:6px">这些键由学生域额度层逐次读 DB，发布后立即生效（已接线）。</div></div>`)
	b.WriteString(`<div class="pp-card"><h3>待审批发布单</h3><div class="pp-muted">在 <a href="/admin/system/releases">系统→发布与审计</a> 完成 Product+Finance 双签、canary、发布、回滚。</div></div>`)
	s.finalPage(w, r, "skus", "SKU 与权益", "价格/权益/免费额度唯一编辑处（发布单 + 双人审批）", b.String())
}

/* ---------- 产品：功能开关 ---------- */

// publicFlow 读取 public.json 的 flow 命名空间（下发区唯一定义）。
func (s *Server) publicFlow() map[string]any {
	var doc struct {
		Flow map[string]any `json:"flow"`
	}
	if raw := s.Cfg.PublicRaw(); len(raw) > 0 {
		_ = json.Unmarshal(raw, &doc)
	}
	if doc.Flow == nil {
		return map[string]any{}
	}
	return doc.Flow
}

func (s *Server) handleProductJourney(w http.ResponseWriter, r *http.Request, flash ...string) {
	if !s.finalAuthed(w, r) {
		return
	}
	var b strings.Builder
	b.WriteString(introLine("功能开关/灰度控制已接线的模块与端点；它不是流程编辑器，不改变 snapshot→P1→…→面试 的代码顺序。", "低频（上线/应急灰度时）", "产品负责人 + 平台工程"))
	b.WriteString(`<h1>功能开关 / 灰度</h1>`)
	b.WriteString(`<div class="pp-card" style="border-left:3px solid #2563EB"><b>先说清楚：这不是流程编辑器。</b><div class="pp-muted">流程顺序、节点和 API 由代码定义；本页只切换“已接线”的服务器开关。关闭开关会改变功能可用性，但不会重排流程。每次变更都要勾选确认，写 <code>admin_audit</code>。</div></div>`)
	if e := r.URL.Query().Get("err"); e != "" {
		b.WriteString(`<div class="pp-card" style="border-left:3px solid #DC2626">❌ ` + esc(e) + `</div>`)
	}
	if m := r.URL.Query().Get("msg"); m != "" {
		b.WriteString(`<div class="pp-card">✅ ` + esc(m) + `</div>`)
	}
	if len(flash) > 0 && flash[0] != "" {
		b.WriteString(`<div class="pp-card">` + esc(flash[0]) + `</div>`)
	}

	srv := s.Cfg.Server()
	gates := []struct {
		Key, Label, Impact, Off string
		On                      bool
	}{
		{"screening_enabled", "投递预演（screening）", "控制投递预演入口与 /api/deepdig/screening 端点；影响简历投递前对照。", "关闭后三入口隐藏、端点返回 NOT_FOUND（应急灰度）；已生成的 screening 报告仍可读。", srv.DeepDig.ScreeningEnabled},
		{"rt_live_enabled", "圆桌直播（rt_live）", "控制圆桌直播实时事件流；影响面试/深挖直播层。", "关闭后纪要页降级为静态简版（应急回退），不删除历史事件。", srv.DeepDig.Roundtable.RtLiveEnabled},
		{"flags.deepdig_module", "深挖模块", "模块级入口；影响深挖/简历线旧入口。", "关闭后深挖入口不可用；不影响已完成的报告读取。", srv.Flags.DeepDigModule},
		{"flags.campaign_module", "战役模块", "活动/战役报名与运营入口。", "关闭后战役入口不可用，已有 campaign 数据保留。", srv.Flags.CampaignModule},
		{"flags.growth_module", "增长模块", "Growth OS 运营工具入口。", "关闭后增长工具不可用；不删除 CRM 数据。", srv.Flags.GrowthModule},
		{"flags.interview_module", "面试模块", "面试创建/答题/报告入口。", "关闭后不能新建面试；已有 session/report 仍可读。", srv.Flags.InterviewModule},
	}
	b.WriteString(`<div class="pp-card"><h3>server.json · 模块/灰度开关（保存即热更）</h3><div class="pp-muted" style="margin-bottom:8px">真实读取点：<code>deepdig.screening_enabled</code>、<code>deepdig.roundtable.rt_live_enabled</code>、<code>flags.*_module</code>。关闭前请确认影响范围。</div>`)
	for _, g := range gates {
		state := `<span class="pp-badge low">off</span>`
		if g.On {
			state = `<span class="pp-badge ok">on</span>`
		}
		nextVal, btn := "on", "开启"
		if g.On {
			nextVal, btn = "off", "关闭"
		}
		fmt.Fprintf(&b, `<div class="switch-card"><div class="switch-head"><div><code>%s</code> <b>%s</b> %s</div><div class="pp-muted">当前：%s</div></div>
<div class="pp-muted"><b>影响：</b>%s</div><div class="pp-muted"><b>关闭后果：</b>%s</div>
<form method="post" action="/admin/platform/gate/save" class="switch-form">
<input type="hidden" name="key" value="%s"><input type="hidden" name="value" value="%s">
<input class="pp-input" name="actor" placeholder="操作人" style="width:120px">
<label class="pp-muted switch-confirm"><input type="checkbox" name="confirm" value="1" required> 我确认已了解影响与关闭后果</label>
<button class="pp-btn ghost">%s（%s）</button></form></div>`,
			esc(g.Key), esc(g.Label), state, map[bool]string{true: "on", false: "off"}[g.On], esc(g.Impact), esc(g.Off), esc(g.Key), nextVal, btn, nextVal)
	}
	b.WriteString(`</div>`)

	// config_items feature.*：同样是真实开关，但不是流程顺序。
	features := []struct{ Key, Label, Impact, Off string }{
		{"feature.payments", "付费模式总开关", "控制购买端点与付费墙；false=邀请制灰度，iOS 隐藏购买/价格，改邀请码。", "关闭后购买端点 403 PAYMENTS_DISABLED；已购权益、SKU 价格配置保留。"},
		{"feature.merge", "证据合并总开关", "控制 Merge/B001 注入；影响 P1 前的证据合并。", "关闭后 /api/merge/sessions 返回 FEATURE_DISABLED，P1 不注入 B001。"},
		{"feature.merge_requires_standard", "证据合并仅限标准会员", "限制 Brag 会员使用 Merge；不影响总开关。", "开启时 Brag 使用 Merge 返回 PAYWALL_REQUIRED；关闭 Brag 可用。"},
		{"feature.ask_ledger", "评审 ask 卡回写", "控制报告 ask 卡向用户补问的回写。", "关闭后 /api/review/card/ask 返回 FEATURE_DISABLED。"},
		{"feature.direction_mining", "方向挖掘（S55）", "控制方向挖掘/深度分析入口。", "关闭后 /api/mining/deep-analysis 返回 FEATURE_DISABLED。"},
		{"feature.light_align", "轻量岗位对齐", "控制 variants mode=light；影响 ALIGN_LIGHT_EN。", "关闭后轻量对齐 409 FEATURE_DISABLED；标准 ALIGN_JD 不受影响。"},
		{"feature.student_mode", "学生模式入口", "控制学生模式入口与模式切换。", "关闭后 /api/student/entry 和 /api/student/mode 返回 FEATURE_DISABLED；其它学生端点不半开。"},
	}
	b.WriteString(`<div class="pp-card"><h3>config_items · feature.* 开关（保存即热更）</h3><div class="pp-muted" style="margin-bottom:8px">这些键由 <code>entitlements.Enabled</code> / handler 读取；与 server.json 模块开关不同，但同属“功能开关”，都不是流程编辑器。改值走配置项审计。</div>`)
	for _, f := range features {
		on := false
		if s.Entitlements != nil {
			if f.Key == "feature.payments" {
				on = s.Entitlements.PaymentsEnabled()
			} else {
				on = s.Entitlements.Enabled(f.Key)
			}
		}
		state := `<span class="pp-badge low">off</span>`
		if on {
			state = `<span class="pp-badge ok">on</span>`
		}
		nextVal, btn := "true", "开启"
		if on {
			nextVal, btn = "false", "关闭"
		}
		fmt.Fprintf(&b, `<div class="switch-card"><div class="switch-head"><div><code>%s</code> <b>%s</b> %s</div><div class="pp-muted">当前：%s</div></div>
<div class="pp-muted"><b>影响：</b>%s</div><div class="pp-muted"><b>关闭后果：</b>%s</div>
<form method="post" action="/admin/product/feature/save" class="switch-form" data-pp-native="1">
<input type="hidden" name="key" value="%s"><input type="hidden" name="value" value="%s">
<input class="pp-input" name="actor" placeholder="操作人" style="width:120px">
<label class="pp-muted switch-confirm"><input type="checkbox" name="confirm" value="1" required> 我确认已了解影响与关闭后果</label>
<button class="pp-btn ghost">%s</button></form></div>`,
			esc(f.Key), esc(f.Label), state, map[bool]string{true: "on", false: "off"}[on], esc(f.Impact), esc(f.Off), esc(f.Key), nextVal, btn)
	}
	b.WriteString(`</div>`)

	// public.flow 只读；明确 legacy，不冒充流程编辑器。
	flow := s.publicFlow()
	keys := make([]string, 0, len(flow))
	for k := range flow {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	b.WriteString(`<details class="pp-card"><summary style="cursor:pointer;font-weight:600">legacy / 只读：public.flow 阶段定义（不控制流程）</summary><div class="pp-muted" style="margin:8px 0">这是客户端下发的阶段文案/配置，不是可编辑的流程编排；不要把它当流程编辑器。当前所有开关以 server.json + config_items 为准。</div><table><tr><th>key</th><th>value</th></tr>`)
	for _, k := range keys {
		v, _ := json.Marshal(flow[k])
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td class="pp-muted">%s</td></tr>`, esc(k), esc(string(v)))
	}
	b.WriteString(`</table></details>`)
	b.WriteString(`<div class="pp-card"><h3>相关配置</h3><div class="pp-muted">功能开关值可在 <a href="/admin/product/config">配置项全审计</a> 查看/草稿发布；Prompt/模型绑定在 <a href="/admin/platform/prompts">Prompt</a> / <a href="/admin/platform/ai">AI 模型与路由</a>。</div></div>`)
	s.finalPage(w, r, "journey", "功能开关 / 灰度", "控制已接线模块与端点；不是流程编辑器", b.String())
}

/* ---------- 产品：模板与资产 ---------- */

func (s *Server) handleProductTemplates(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	rows, err := s.Store.DB.Query(`SELECT COALESCE(template_id,'（未指定）'), COUNT(*) FROM resume_history GROUP BY template_id ORDER BY 2 DESC`)
	type row struct {
		ID string
		N  int
	}
	list := []row{}
	if err == nil {
		for rows.Next() {
			var x row
			if rows.Scan(&x.ID, &x.N) == nil {
				list = append(list, x)
			}
		}
		rows.Close()
	}
	var b strings.Builder
	b.WriteString(introLine("简历模板的排序/可见性（config），以及各模板真实使用量；资产工坊已下线，评审资产保留在报告里。", "低频（上新模板时）", "产品负责人"))
	b.WriteString(`<h1>模板与资产</h1>`)
	b.WriteString(`<div class="pp-card"><h3>模板使用量（resume_history.template_id，真实数据）</h3><table><tr><th>template_id</th><th>简历数</th></tr>`)
	for _, x := range list {
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%d</td></tr>`, esc(x.ID), x.N)
	}
	b.WriteString(`</table><div class="pp-muted" style="margin-top:8px">20 套 ATS 模板由 iOS 客户端内置；服务端只存 template_id / template_attrs。排序与可见性走 config 发布单（template.*）。</div></div>`)
	b.WriteString(`<div class="pp-card"><h3>资产工坊已下线</h3><div class="pp-muted">九槽位（S13/S15–S21/S26）前端入口与数据流图已移除；<code>/api/assets/*</code> 返回 410。深挖报告内的评审资产与证据链保留，不删除。</div></div>`)
	// v9.15.3：模板排序/可见性由 iOS 内置模板清单决定，服务端没有对应消费点——
	// 移除旧的「发布单」入口（旧入口写 template.* 参数，但没有任何 reader，也不会生效）。
	b.WriteString(`<div class="pp-card"><h3>模板排序/可见性</h3><div class="pp-muted">由 iOS 客户端内置模板清单决定（服务端只存 <code>template_id</code>/<code>template_attrs</code> 并做使用量统计）；当前没有可热更的服务端模板配置，故本页只读。新增模板需随 App 发版。</div></div>`)
	s.finalPage(w, r, "templates", "模板与资产", "模板排序/可见性 + 真实使用量；资产工坊只下线不删数据", b.String())
}

/* ---------- 产品：实验 ---------- */

func (s *Server) handleProductExperiments(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	exps, _ := s.Admin2.ListExperiments()
	var b strings.Builder
	b.WriteString(introLine("功能开关/灰度与 A/B 实验；样本不足不宣布 winner。", "低频（每个实验一次）", "产品负责人"))
	b.WriteString(`<h1>实验</h1>`)
	b.WriteString(`<div class="pp-card" style="border-left:3px solid #D97706"><b>接线状态：</b>实验当前只做登记与结果记录（admin2），<b>没有业务分流读取</b>——建实验不会自动改线上行为；灰度/开关请到「产品 → 功能开关/灰度」用真实 server.json 开关（已接线热更）。</div>`)
	b.WriteString(`<div class="pp-card"><h3>实验列表</h3><table><tr><th>ID</th><th>名称</th><th>状态</th><th>主指标</th><th>最小样本</th><th>结果</th></tr>`)
	for _, e := range exps {
		res := ""
		if rr, err := s.Admin2.Results(e.ID); err == nil && rr != nil {
			parts := []string{}
			for _, v := range rr.Variants {
				parts = append(parts, fmt.Sprintf("%s %.1f%%(n=%d)", v.Key, v.Rate, v.Exposures))
			}
			res = strings.Join(parts, " / ") + " · " + rr.Decision
			if rr.Winner != "" {
				res += " · winner=" + rr.Winner
			}
		}
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td>%s</td><td>%s</td><td>%d</td><td class="pp-muted">%s</td></tr>`,
			esc(e.ID), esc(e.Name), esc(e.Status), esc(e.PrimaryMetric), e.MinSample, esc(res))
	}
	b.WriteString(`</table></div>`)
	b.WriteString(`<div class="pp-card"><h3>新建实验</h3><form method="post" action="/admin/os/experiment" class="row">
<input class="pp-input" name="name" placeholder="实验名" style="width:180px">
<input class="pp-input" name="hypothesis" placeholder="假设" style="width:260px">
<input class="pp-input" name="unit" value="account" style="width:90px">
<input class="pp-input" name="min_sample" value="100" style="width:80px">
<button class="pp-btn">创建（draft）</button></form></div>`)
	s.finalPage(w, r, "experiments", "实验", "功能开关/灰度/A-B；低样本不宣布 winner", b.String())
}

/* ---------- 平台：AI 模型与路由 ---------- */

func (s *Server) handlePlatformAI(w http.ResponseWriter, r *http.Request, flash ...string) {
	if !s.finalAuthed(w, r) {
		return
	}
	s.ensureModelTables()
	msg := ""
	if len(flash) > 0 {
		msg = flash[0]
	}
	// 30 天真实成本（llm_calls）按 model 聚合
	cost := map[string]float64{}
	if rows, err := s.Store.DB.Query(`SELECT COALESCE(model,''), COALESCE(SUM(cost_yuan),0) FROM llm_calls WHERE datetime(created_at)>datetime('now','-30 day') GROUP BY model`); err == nil {
		for rows.Next() {
			var m string
			var f float64
			if rows.Scan(&m, &f) == nil {
				cost[m] = f
			}
		}
		rows.Close()
	}
	profiles, _ := s.Admin2.Profiles()
	routes, _ := s.Admin2.Routes()
	var b strings.Builder
	b.WriteString(introLine("模型库（接入点/模型名/API Key 或 key env/预算）与路由、真实成本；模型与 Key 只在这里改，保存即热更。", "低频（换模型/调预算）", "平台工程"))
	b.WriteString(`<h1>AI 模型与路由</h1>`)
	if msg != "" {
		b.WriteString(`<div class="pp-card">` + esc(msg) + `</div>`)
	}
	b.WriteString(s.modelRouteAuditHTML("resume", "/admin/platform/ai"))
	b.WriteString(`<div class="pp-card"><h3>模型库（wf_models；保存即时热更）</h3>
<div class="pp-muted" style="margin-bottom:10px">按「基础 / 鉴权 / 参数 / 状态」分组；API Key 不回显。Azure OpenAI 的 model 填部署名，base_url 可留空走 <code>AZURE_OPENAI_ENDPOINT</code>。保存/试发在每张卡底部。</div>
<div class="model-list">`)
	models, merr := s.modelRows()
	if merr != nil {
		b.WriteString(`<div class="pp-card">读取模型库失败：` + esc(merr.Error()) + `</div>`)
	} else if len(models) == 0 {
		b.WriteString(`<div class="pp-muted">还没有模型条目；用下方「新增模型」建第一条。</div>`)
	} else {
		for _, m := range models {
			writeModelCard(&b, m, cost[m.Model], false)
		}
	}
	b.WriteString(`</div><details class="pp-card" style="margin-top:14px"><summary style="cursor:pointer;font-weight:600">＋ 新增模型</summary>`)
	writeModelCard(&b, wfModelRow{Temperature: 0.7, TimeoutSec: 60, Enabled: true}, 0, true)
	b.WriteString(`</details>
<div class="pp-muted" style="margin-top:6px">max_tokens：0 = 按槽位预算（推荐）；cap 是单次成本预算，不是单价；成本=真实 token×价目表，30 天实际显示在卡片右上角。</div></div>`)

	// 全局默认/override 已由顶部 modelRouteAuditHTML 统一展示；这里不再重复旧 global 表。
	b.WriteString(`<div class="pp-card"><h3>LLM Profiles（cap = 单次预算上限，不是单价）</h3><div class="pp-muted" style="margin-bottom:8px">Profile 是旧调用层的预算/接入配置；模型库里直接填 Key 的条目优先用于节点路由。每张卡保存独立，不嵌套表格 form。</div><div class="model-list">`)
	for _, p := range profiles {
		keyOK := "未配置"
		if p.APIKeyEnv != "" {
			keyOK = "env:" + p.APIKeyEnv
		}
		fmt.Fprintf(&b, `<form method="post" action="/admin/platform/ai/profiles/save" class="model-card">
<input type="hidden" name="id" value="%s">
<div class="model-head"><div><div class="model-name">%s</div><div class="pp-muted"><code>%s</code> · %s · key %s</div></div><div class="model-meta">cap $%.4f / 日 $%.2f</div></div>
<div class="model-grid">
<fieldset class="model-group"><legend>路由 / 鉴权</legend><div class="model-fields">
<label>model<input class="pp-input" name="model" value="%s"></label>
<label>API Key 环境变量<input class="pp-input" name="api_key_env" value="%s" autocomplete="off"></label>
<label>单次 cap USD<input class="pp-input" name="cost_cap_usd" value="%.4f" inputmode="decimal"></label>
<label>日预算 USD<input class="pp-input" name="daily_budget_usd" value="%.2f" inputmode="decimal"></label>
</div></fieldset>
<fieldset class="model-group"><legend>参数 / 状态</legend><div class="model-fields">
<label>temperature<input class="pp-input" name="temperature" value="%.2f"></label>
<label>max_tokens<input class="pp-input" name="max_tokens" value="%d"></label>
<label>status<select class="pp-input" name="status"><option value="active"%s>active</option><option value="disabled"%s>disabled</option></select></label>
</div></fieldset>
</div>
<div class="model-actions"><button class="pp-btn" type="submit">保存 Profile</button><span class="pp-muted">cap 命中会拒绝该次调用；不静默降级。</span></div>
</form>`, esc(p.ID), esc(p.Name), esc(p.ID), esc(p.Provider), esc(keyOK), p.CostCapUSD, p.DailyBudgetUSD,
			esc(p.Model), esc(p.APIKeyEnv), p.CostCapUSD, p.DailyBudgetUSD, p.Temperature, p.MaxTokens,
			map[bool]string{true: " selected", false: ""}[p.Status == "active"], map[bool]string{true: " selected", false: ""}[p.Status == "disabled"])
	}
	b.WriteString(`</div></div>`)
	b.WriteString(`<div class="pp-card"><h3>路由（task → profile）</h3><table><tr><th>路由</th><th>task</th><th>mode</th><th>profile</th><th>weight</th><th>启用</th></tr>`)
	for _, rt := range routes {
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td>%s/%s</td><td>%s</td><td>%d</td><td>%v</td></tr>`,
			esc(rt.ID), esc(rt.TaskType), esc(rt.Audience), esc(rt.Platform), esc(rt.ProfileID), rt.Weight, rt.Enabled)
	}
	b.WriteString(`</table></div>`)
	s.finalPage(w, r, "ai", "AI 模型与路由", "模型库 + Profile cap + 路由 + 30 天真实成本", b.String())
}

func (s *Server) handlePlatformAIModelSave(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	s.ensureModelTables()
	_ = r.ParseForm()
	id := strings.TrimSpace(r.FormValue("id"))
	if id == "" {
		id = fmt.Sprintf("wm_%d", time.Now().UnixNano())
	}
	keyEnv := strings.TrimSpace(r.FormValue("api_key_env"))
	apiKeyIn := strings.TrimSpace(r.FormValue("api_key"))
	autoMoved := false
	if keyEnv != "" && !config.ValidEnvName(keyEnv) {
		// v9.15.3：用户把 Key 粘进「key env」栏——自动当成 API Key 存下，不再 400 卡住。
		// 环境变量栏只接受变量名；错误/日志都不回显该值。
		if apiKeyIn == "" {
			apiKeyIn = keyEnv
		}
		keyEnv = ""
		autoMoved = true
	}
	in := modelInput{ID: id, Name: r.FormValue("name"), Provider: r.FormValue("provider"), Model: r.FormValue("model"),
		BaseURL: strings.TrimSpace(r.FormValue("base_url")), KeyEnv: keyEnv,
		Temperature: parseF(r.FormValue("temperature"), 0.7), MaxTokens: parseI(r.FormValue("max_tokens"), 0),
		TimeoutSec: parseI(r.FormValue("timeout_seconds"), 60), Enabled: parseI(r.FormValue("enabled"), 1)}
	existing := map[string]string{}
	if rows, err := s.Admin2.DB.Query(`SELECT id,name FROM wf_models`); err == nil {
		for rows.Next() {
			var rid, rname string
			if rows.Scan(&rid, &rname) == nil {
				existing[rid] = rname
			}
		}
		rows.Close()
	}
	if verr := validateModelInput(in, existing); verr != nil {
		w.WriteHeader(http.StatusBadRequest)
		s.handlePlatformAI(w, r, "❌ 保存失败："+verr.Error())
		return
	}
	// API Key：留空=保持原值；填了=覆盖；勾选「清除」=清空。永不回显。
	var oldKey string
	_ = s.Admin2.DB.QueryRow(`SELECT api_key FROM wf_models WHERE id=?`, in.ID).Scan(&oldKey)
	newKey := oldKey
	if apiKeyIn != "" {
		newKey = apiKeyIn
	}
	if r.FormValue("api_key_clear") == "1" {
		newKey = ""
	}
	_, err := s.Admin2.DB.Exec(`INSERT INTO wf_models(id,name,provider,model,base_url,api_key_env,api_key,temperature,max_tokens,timeout_seconds,enabled,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,datetime('now'))
		ON CONFLICT(id) DO UPDATE SET name=excluded.name,provider=excluded.provider,model=excluded.model,base_url=excluded.base_url,
		api_key_env=excluded.api_key_env,api_key=excluded.api_key,temperature=excluded.temperature,max_tokens=excluded.max_tokens,
		timeout_seconds=excluded.timeout_seconds,enabled=excluded.enabled,updated_at=datetime('now')`,
		in.ID, strings.TrimSpace(in.Name), strings.TrimSpace(in.Provider), strings.TrimSpace(in.Model), in.BaseURL, in.KeyEnv, newKey,
		in.Temperature, in.MaxTokens, in.TimeoutSec, in.Enabled)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		s.handlePlatformAI(w, r, "❌ 落库失败："+err.Error())
		return
	}
	msg := "✅ 已保存：" + strings.TrimSpace(in.Name)
	if autoMoved {
		msg += "（检测到你填的是 Key，已自动存到 API Key 栏；环境变量栏只填变量名）"
	}
	if newKey != "" && apiKeyIn != "" {
		msg += "；API Key 已更新（不回显）"
	}
	s.handlePlatformAI(w, r, msg)
}

func (s *Server) handlePlatformAIModelTest(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	out, err := s.testModel(r.FormValue("id"))
	if err != nil {
		out = "❌ " + err.Error()
	}
	s.handlePlatformAI(w, r, out)
}

/* ---------- 平台：Prompt ---------- */

func (s *Server) handlePlatformPrompts(w http.ResponseWriter, r *http.Request, flash ...string) {
	if !s.finalAuthed(w, r) {
		return
	}
	s.renderPromptsPage(w, r, flash...)
}

func (s *Server) handlePlatformPromptSave(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	slot := strings.TrimSpace(r.FormValue("slot"))
	body := strings.TrimSpace(r.FormValue("body"))
	if slot == "" || body == "" {
		w.WriteHeader(http.StatusBadRequest)
		s.handlePlatformPrompts(w, r, "❌ 槽位/实文不能为空")
		return
	}
	var probe struct {
		SlotID string `json:"slot_id"`
	}
	if err := json.Unmarshal([]byte(body), &probe); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		s.handlePlatformPrompts(w, r, "❌ 不是合法 JSON："+esc(err.Error()))
		return
	}
	if probe.SlotID != slot {
		w.WriteHeader(http.StatusBadRequest)
		s.handlePlatformPrompts(w, r, "❌ slot_id 与槽位不一致（必须 "+esc(slot)+"）")
		return
	}
	before, _ := s.Cfg.SlotRaw(slot)
	fname := "prompts/" + strings.ToLower(slot) + ".json"
	if err := s.atomicConfigWrite(w, r, fname, []byte(body), "slot_write", string(before), body); err != nil {
		return
	}
	s.handlePlatformPrompts(w, r, "✅ 已保存 "+esc(slot))
}

/* ---------- 平台：内容来源 ---------- */

func (s *Server) handlePlatformSources(w http.ResponseWriter, r *http.Request, flash ...string) {
	if !s.finalAuthed(w, r) {
		return
	}
	srcs, _ := s.CIE.ListSources()
	msg := ""
	if len(flash) > 0 {
		msg = flash[0]
	}
	items := 0
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM trend_items`).Scan(&items)
	var b strings.Builder
	b.WriteString(introLine("RSS/F5Bot 来源健康、最后抓取、条数与错误；来源失败必须在这里看见。", "每天（内容前）", "内容负责人"))
	b.WriteString(`<h1>内容来源</h1>`)
	if msg != "" {
		b.WriteString(`<div class="pp-card">` + msg + `</div>`)
	}
	b.WriteString(`<div class="pp-card"><h3>来源健康</h3><table><tr><th>名称</th><th>类型</th><th>URL</th><th>最后抓取</th><th>最后错误</th></tr>`)
	for _, src := range srcs {
		fmt.Fprintf(&b, `<tr><td>%s</td><td><code>%s</code></td><td class="pp-muted">%s</td><td>%s</td><td class="%s">%s</td></tr>`,
			esc(src.Name), esc(src.Type), esc(src.URL), esc(src.LastFetchAt), map[bool]string{true: "pp-red", false: "pp-muted"}[src.LastError != ""], esc(src.LastError))
	}
	b.WriteString(`</table><div class="pp-muted" style="margin-top:6px">库内条目：` + itoa(items) + ` 条；3 个默认 RSS = r/college、r/cscareerquestions、r/EngineeringStudents（www→old.reddit→limit 三次回退，仍失败如实报错，不伪造）+ F5Bot 关键词邮件。</div></div>`)
	inboxTotal, inboxPending := s.CIE.CountInbox()
	kw := strings.Join(contentintel.F5BotKeywords, ", ")
	fmt.Fprintf(&b, `<div class="pp-card"><h3>F5Bot 关键词邮件（真实来源，不依赖 Reddit App）</h3>
<div class="pp-muted">邮箱：<code>%s</code> · 关键词（5）：<code>%s</code> · 已收邮件 %d 封 / 待处理 %d 封</div>
<div class="pp-muted" style="margin-top:6px">把 F5Bot 邮件正文粘到下面，立即转成候选（公开链接，不自动评论/不自动发帖）：</div>
<form method="post" action="/admin/platform/sources/f5bot" style="display:grid;gap:8px;margin-top:8px">
<input class="pp-input" name="subject" placeholder="邮件主题（如 F5Bot: internship）">
<textarea class="pp-input" name="body" placeholder="邮件正文（含帖子标题 + 公开链接）" style="height:110px"></textarea>
<button class="pp-btn">导入这封邮件</button></form></div>`,
		esc(contentintel.F5BotMailbox()), esc(kw), inboxTotal, inboxPending)
	b.WriteString(`<div class="pp-card"><h3>添加来源</h3><form method="post" action="/admin/platform/sources/add" class="row">
<input class="pp-input" name="name" placeholder="名称" style="width:170px">
<select class="pp-input" name="type"><option value="reddit_rss">reddit_rss</option><option value="rss">rss</option><option value="hn">hn</option><option value="reddit">reddit</option></select>
<input class="pp-input" name="url" placeholder="r/college 或 RSS URL" style="width:360px">
<button class="pp-btn">添加</button></form>
<form method="post" action="/admin/platform/sources/refresh" style="margin-top:8px"><button class="pp-btn">立即抓取全部来源</button></form></div>`)
	s.finalPage(w, r, "sources", "内容来源", "RSS/F5Bot 来源健康与抓取", b.String())
}

func (s *Server) handlePlatformSourceAdd(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	name, typ, u := r.FormValue("name"), r.FormValue("type"), r.FormValue("url")
	if _, err := s.CIE.AddSource(name, typ, u); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		s.handlePlatformSources(w, r, "❌ "+esc(err.Error()))
		return
	}
	s.handlePlatformSources(w, r, "✅ 已添加："+esc(name))
}

func (s *Server) handlePlatformSourceF5Bot(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	n, err := s.CIE.IngestF5Bot(r.FormValue("mailbox"), r.FormValue("subject"), r.FormValue("body"))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		s.handlePlatformSources(w, r, "❌ F5Bot 导入失败："+esc(err.Error()))
		return
	}
	s.handlePlatformSources(w, r, fmt.Sprintf("✅ F5Bot 邮件已导入：新增 %d 条候选", n))
}

func (s *Server) handlePlatformSourceRefresh(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	n, errs := s.CIE.Refresh(r.Context())
	msg := fmt.Sprintf("✅ 抓取完成：新增 %d 条", n)
	if len(errs) > 0 {
		msg = fmt.Sprintf("⚠️ 抓取完成：新增 %d 条；错误 %d 个（见上表 last_error）", n, len(errs))
	}
	s.handlePlatformSources(w, r, msg)
}

/* ---------- 平台：合规 ---------- */

func (s *Server) handlePlatformCompliance(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	all, _ := s.Admin2.Params()
	var b strings.Builder
	b.WriteString(introLine("禁用词/发布前检查/退订/数据保留与红线开关；这里只读 + 发布单，不允许绕过。", "低频（每月）", "平台工程 + 合规"))
	b.WriteString(`<h1>合规</h1><div class="pp-card"><h3>合规参数（config_parameters）</h3><table><tr><th>key</th><th>当前值</th><th>说明</th></tr>`)
	for _, p := range all {
		k := strings.ToLower(p.Key)
		if strings.HasPrefix(k, "compliance.") || strings.HasPrefix(k, "publish.") || strings.HasPrefix(k, "retention.") || strings.HasPrefix(k, "unsubscribe.") {
			fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%v</td><td class="pp-muted">%s</td></tr>`, esc(p.Key), p.Value, esc(p.Label))
		}
	}
	b.WriteString(`</table></div><div class="pp-card"><h3>红线（不可在后台关闭）</h3><ul>
<li>不自动登录/自动发帖/自动 DM/爬私域；assisted 永远可用。</li>
<li>无信源的内容不得过审；AI 成本 cap 不是单价。</li>
<li>学生明细 school_console 永远拿不到；低样本（<10）不展示比例。</li>
</ul></div>`)
	b.WriteString(`<div class="pp-card"><h3>改合规参数（发布单）</h3>` + s.releaseFormHTML("/admin/os/config/release", "compliance./publish./retention./unsubscribe.", "/admin/platform/compliance") + `</div>`)
	s.finalPage(w, r, "compliance", "合规", "红线 + 合规参数（发布单）", b.String())
}

/* ---------- 数据 ---------- */

func (s *Server) handleDataPage(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	tab := r.URL.Query().Get("tab")
	if tab == "" {
		tab = "overview"
	}
	var b strings.Builder
	b.WriteString(introLine("打开/使用/付费漏斗、功能渗透、留存、收入/成本/毛利、内容效果；低样本不展示比例。", "每周 15 分钟", "数据/运营"))
	b.WriteString(`<h1>数据</h1><div class="pp-row" style="display:flex;gap:6px;flex-wrap:wrap;margin-bottom:12px">`)
	tabs := []struct{ k, label string }{{"overview", "总览"}, {"funnel", "漏斗"}, {"feature", "功能"}, {"retention", "留存"}, {"revenue", "收入"}, {"cost", "成本"}, {"content", "内容效果"}}
	for _, t := range tabs {
		cls := "pp-btn ghost"
		if t.k == tab {
			cls = "pp-btn"
		}
		fmt.Fprintf(&b, `<a class="%s" href="/admin/data?tab=%s">%s</a>`, cls, t.k, t.label)
	}
	b.WriteString(`</div>`)
	today := nowUTC().Format("2006-01-02")
	b.WriteString(`<form method="post" action="/admin/data/etl" style="margin-bottom:10px"><input type="hidden" name="day" value="` + today + `"><button class="pp-btn">重算今日 ETL（先删后算）</button> <span class="pp-muted">报表只读 agg_* / fact_user_day / fact_feature_day</span></form>`)

	q := func(query string, args ...any) int {
		var n int
		_ = s.Store.DB.QueryRow(query, args...).Scan(&n)
		return n
	}
	qf := func(query string, args ...any) float64 {
		var f float64
		_ = s.Store.DB.QueryRow(query, args...).Scan(&f)
		return f
	}
	switch tab {
	case "overview":
		var dDownloads, dFirst, dNew, dOpen, dUse, dPay, dPosts int
		var dRev, dCost float64
		aggErr := s.Store.DB.QueryRow(`SELECT downloads,first_opens,new_accounts,dau_open,dau_use,payers,revenue_usd,llm_cost_usd,posts_published FROM agg_daily_overview WHERE date=?`, today).
			Scan(&dDownloads, &dFirst, &dNew, &dOpen, &dUse, &dPay, &dRev, &dCost, &dPosts)
		b.WriteString(`<div class="pp-card"><h3>核心数字（agg_daily_overview，ETL 产出）</h3><div class="pp-grid">`)
		if aggErr != nil {
			b.WriteString(`<div class="pp-muted">今日还没有聚合：先点上方「重算今日 ETL」。</div>`)
		} else {
			for _, kv := range [][2]string{
				{itoa(dDownloads), "下载（商店后台）"}, {itoa(dFirst), "首次打开"}, {itoa(dNew), "新账号"},
				{itoa(dOpen), "DAU-打开"}, {itoa(dUse), "DAU-使用"}, {itoa(dPay), "付费人数"},
				{moneyF(dRev), "收入 USD"}, {moneyF(dCost), "LLM 成本 USD"}, {itoa(dPosts), "内容发布"},
			} {
				fmt.Fprintf(&b, `<div class="pp-card"><div style="font-size:24px;font-weight:700">%s</div><div class="pp-muted">%s</div></div>`, kv[0], kv[1])
			}
		}
		b.WriteString(`</div></div>`)
		b.WriteString(`<div class="pp-card"><h3>核心数字（事实表，原始）</h3><div class="pp-grid">`)
		for _, kv := range [][2]string{
			{itoa(q(`SELECT COUNT(*) FROM dim_account`)), "账号维度"},
			{itoa(q(`SELECT COUNT(*) FROM fact_event`)), "事件总数"},
			{itoa(q(`SELECT COUNT(*) FROM fact_user_day WHERE date=? AND opened=1`, today)), "今日活跃"},
			{itoa(q(`SELECT COUNT(*) FROM fact_event WHERE substr(occurred_at,1,10)=?`, today)), "今日事件"},
			{moneyF(qf(`SELECT COALESCE(SUM(gross_usd),0) FROM fact_revenue WHERE substr(occurred_at,1,10)=?`, today)), "今日收入"},
			{moneyF(qf(`SELECT COALESCE(SUM(cost_usd),0) FROM fact_llm_call WHERE substr(occurred_at,1,10)=?`, today)), "今日 LLM 成本(USD)"},
		} {
			fmt.Fprintf(&b, `<div class="pp-card"><div style="font-size:24px;font-weight:700">%s</div><div class="pp-muted">%s</div></div>`, kv[0], kv[1])
		}
		b.WriteString(`</div></div>`)
	case "funnel":
		// v7.1：漏斗固定 12 步（顺序唯一来源 analytics.FunnelSteps；旧 open/onboarding/paywall/purchase
		// 步名不变；旧第 3 步 feature 由更细的简历步骤替代，feature_used 事实仍可在「功能渗透」看）。
		b.WriteString(`<div class="pp-card"><h3>当日参与漏斗（agg_funnel_daily，v7.1 固定 12 步）</h3>`)
		rows, ferr := s.Store.DB.Query(`SELECT step,users FROM agg_funnel_daily WHERE date=?`, today)
		if ferr != nil {
			b.WriteString(`<div class="pp-muted">还没有聚合：先点「重算今日 ETL」。</div>`)
		} else {
			users := map[string]int{}
			found := 0
			for rows.Next() {
				var step string
				var n int
				if rows.Scan(&step, &n) == nil {
					users[step] = n
					found++
				}
			}
			rows.Close()
			if found == 0 {
				b.WriteString(`<div class="pp-muted">还没有聚合：先点「重算今日 ETL」。</div>`)
			} else {
				var downloads int
				_ = s.Store.DB.QueryRow(`SELECT downloads FROM agg_daily_overview WHERE date=?`, today).Scan(&downloads)
				b.WriteString(`<table><tr><th>ord</th><th>step</th><th>用户数</th><th>相对下载(商店后台基线)</th></tr>`)
				for _, st := range analytics.FunnelSteps {
					n := users[st.Step] // 没有事件的 step 也显示 0（ETL 固定 12 行；旧日期缺行同样兜 0）
					pct := 0.0
					if downloads > 0 {
						pct = float64(n) / float64(downloads) * 100
					}
					fmt.Fprintf(&b, `<tr><td>%d</td><td>%s <code>%s</code></td><td>%d</td><td class="pp-muted">%.1f%%</td></tr>`,
						st.Ord, esc(analytics.FunnelLabel(st.Step)), esc(st.Step), n, pct)
				}
				b.WriteString(`</table><div class="pp-muted">固定 12 步按 ord 展示；全部来自真实事件（ETL 重跑幂等，同一 day 先删后算）。</div>`)
			}
		}
		b.WriteString(`</div>`)
	case "feature":
		b.WriteString(`<div class="pp-card"><h3>功能渗透（feature_used.props.feature）</h3><table><tr><th>feature</th><th>事件数</th><th>账号数</th></tr>`)
		if rows, err := s.Store.DB.Query(`SELECT COALESCE(NULLIF(feature,''),'(未标注)'), COUNT(*), COUNT(DISTINCT account_id)
			FROM fact_event WHERE event_name='feature_used' GROUP BY 1 ORDER BY 2 DESC LIMIT 40`); err == nil {
			for rows.Next() {
				var f string
				var n, a int
				if rows.Scan(&f, &n, &a) == nil {
					fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%d</td><td>%d</td></tr>`, esc(f), n, a)
				}
			}
			rows.Close()
		}
		b.WriteString(`</table></div>`)
	case "retention":
		b.WriteString(`<div class="pp-card"><h3>次日/7 日留存（dim_account.first_seen_at × fact_user_day）</h3><table><tr><th>cohort</th><th>人数</th><th>次日回访</th><th>7 日回访</th></tr>`)
		for _, d := range []int{1, 7} {
			var cohort, back int
			_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM dim_account WHERE substr(created_at,1,10)=date('now', ?)`, fmt.Sprintf("-%d day", d)).Scan(&cohort)
			_ = s.Store.DB.QueryRow(`SELECT COUNT(DISTINCT a.account_id) FROM dim_account a JOIN fact_user_day f ON f.account_id=a.account_id
				WHERE substr(a.created_at,1,10)=date('now', ?) AND f.date=date(substr(a.created_at,1,10), ?)`, fmt.Sprintf("-%d day", d), fmt.Sprintf("+%d day", d)).Scan(&back)
			rate := "样本<10"
			if cohort >= 10 {
				rate = fmt.Sprintf("%.1f%%", float64(back)/float64(cohort)*100)
			}
			fmt.Fprintf(&b, `<tr><td>D%d</td><td>%d</td><td>%d（%s）</td><td>—</td></tr>`, d, cohort, back, rate)
		}
		b.WriteString(`</table></div>`)
	case "revenue":
		b.WriteString(`<div class="pp-card"><h3>收入（fact_revenue，30 天）</h3><table><tr><th>日期</th><th>SKU</th><th>金额</th><th>笔数</th></tr>`)
		if rows, err := s.Store.DB.Query(`SELECT substr(occurred_at,1,10), plan, ROUND(SUM(gross_usd),2), COUNT(*) FROM fact_revenue
			WHERE datetime(occurred_at)>datetime('now','-30 day') GROUP BY 1,2 ORDER BY 1 DESC,3 DESC LIMIT 100`); err == nil {
			for rows.Next() {
				var d, sku string
				var amt float64
				var n int
				if rows.Scan(&d, &sku, &amt, &n) == nil {
					fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%.2f</td><td>%d</td></tr>`, esc(d), esc(sku), amt, n)
				}
			}
			rows.Close()
		}
		b.WriteString(`</table><div class="pp-muted">退款/毛利：payment_refunds 与模型价目表；cap 不当单价。</div></div>`)
	case "cost":
		b.WriteString(`<div class="pp-card"><h3>LLM 成本（fact_llm_call，30 天）</h3><table><tr><th>日期</th><th>slot</th><th>调用</th><th>失败</th><th>成本 USD</th></tr>`)
		if rows, err := s.Store.DB.Query(`SELECT substr(occurred_at,1,10), slot, COUNT(*), SUM(CASE WHEN success=0 THEN 1 ELSE 0 END), ROUND(SUM(cost_usd),4)
			FROM fact_llm_call WHERE datetime(created_at)>datetime('now','-30 day') GROUP BY 1,2 ORDER BY 1 DESC, 5 DESC LIMIT 100`); err == nil {
			for rows.Next() {
				var d, slot string
				var n, fail int
				var cost float64
				if rows.Scan(&d, &slot, &n, &fail, &cost) == nil {
					fmt.Fprintf(&b, `<tr><td>%s</td><td><code>%s</code></td><td>%d</td><td>%d</td><td>%.4f</td></tr>`, esc(d), esc(slot), n, fail, cost)
				}
			}
			rows.Close()
		}
		b.WriteString(`</table></div>`)
	case "content":
		b.WriteString(`<div class="pp-card"><h3>内容效果（事件 + CIE 表现回流）</h3><table><tr><th>事件</th><th>次数</th></tr>`)
		if rows, err := s.Store.DB.Query(`SELECT event_name, COUNT(*) FROM fact_event WHERE event_name LIKE 'content_%' GROUP BY event_name ORDER BY 2 DESC`); err == nil {
			for rows.Next() {
				var n string
				var c int
				if rows.Scan(&n, &c) == nil {
					fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%d</td></tr>`, esc(n), c)
				}
			}
			rows.Close()
		}
		b.WriteString(`</table><div class="pp-muted">真实表现回流：content_performance（曝光/点击/移除）；低样本不宣布效果。</div></div>`)
	}
	s.finalPage(w, r, "data", "数据", "周报口径：漏斗/功能/留存/收入/成本/内容效果", b.String())
}

/* ---------- 系统：团队与权限 ---------- */

func (s *Server) handleSystemTeam(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = analytics.EnsureRoles(s.Store.DB)
	var b strings.Builder
	b.WriteString(introLine("谁负责哪个域、能改什么不能改什么；角色与审批规则在这里看。", "低频（加人/换岗）", "Founder"))
	b.WriteString(`<h1>团队与权限</h1>`)
	b.WriteString(`<div class="pp-card"><h3>当前登录</h3><div class="pp-muted">Admin token（Super Admin）· 单 token 后台；8 角色矩阵见下。价格/免费额度/权益必须 Product + Finance 双人审批（同一人不能重复审批）。</div></div>`)
	b.WriteString(`<div class="pp-card"><h3>角色矩阵（admin_roles）</h3><table><tr><th>角色</th><th>负责人</th><th>能做</th><th>不能做</th></tr>`)
	for _, role := range analytics.RoleMatrix {
		fmt.Fprintf(&b, `<tr><td><b>%s</b></td><td>%s</td><td class="pp-muted">%s</td><td class="pp-muted">%s</td></tr>`,
			esc(role.Role), esc(role.Owner), esc(role.Can), esc(role.Cannot))
	}
	b.WriteString(`</table></div>`)
	b.WriteString(`<div class="pp-card"><h3>审计（最近 30 条）</h3><table><tr><th>时间</th><th>actor</th><th>action</th><th>target</th></tr>`)
	if audit, err := s.Admin2.AuditLog(30); err == nil {
		for _, a := range audit {
			fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td><code>%s</code></td><td>%s</td></tr>`,
				esc(fmt.Sprint(a["at"])), esc(fmt.Sprint(a["actor"])), esc(fmt.Sprint(a["action"])), esc(fmt.Sprint(a["target"])))
		}
	}
	b.WriteString(`</table></div>`)
	s.finalPage(w, r, "team", "团队与权限", "8 角色矩阵 + 双重审批规则 + 审计", b.String())
}

/* ---------- 系统：发布与审计 ---------- */

func (s *Server) handleSystemReleases(w http.ResponseWriter, r *http.Request, flash ...string) {
	if !s.finalAuthed(w, r) {
		return
	}
	rels, _ := s.Admin2.ListReleases(30)
	audit, _ := s.Admin2.AuditLog(30)
	msg := ""
	if len(flash) > 0 {
		msg = flash[0]
	}
	if qm := r.URL.Query().Get("msg"); qm != "" {
		msg = qm
	}
	var b strings.Builder
	b.WriteString(introLine("配置变更单：draft → 双人审批 → canary → 发布 → 回滚；审计可查。", "每次改配置", "Product/Platform + Finance"))
	b.WriteString(`<h1>发布与审计</h1>`)
	if msg != "" {
		b.WriteString(`<div class="pp-card">` + esc(msg) + `</div>`)
	}
	b.WriteString(`<table><tr><th>ID</th><th>状态</th><th>审批</th><th>note</th><th>操作</th></tr>`)
	for _, rel := range rels {
		appr := []string{}
		for _, a := range rel.Approvals {
			appr = append(appr, a.Actor)
		}
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td>%s</td><td class="pp-muted">%s</td><td>`,
			esc(rel.ID), esc(rel.Status), esc(strings.Join(appr, " + ")), esc(rel.Note))
		if rel.Status == "draft" || rel.Status == "approved" {
			fmt.Fprintf(&b, `<form method="post" action="/admin/system/releases/%s/approve" style="display:inline"><input class="pp-input" name="actor" placeholder="审批人（Product/Finance）" style="width:150px"><input class="pp-input" name="note" placeholder="备注" style="width:110px"><button class="pp-btn ghost">审批</button></form>`, esc(rel.ID))
		}
		if rel.Status == "approved" {
			fmt.Fprintf(&b, `<form method="post" action="/admin/system/releases/%s/canary" style="display:inline"><input class="pp-input" name="pct" value="5" style="width:56px"><button class="pp-btn ghost">灰度</button></form>`, esc(rel.ID))
		}
		if rel.Status == "canary" {
			fmt.Fprintf(&b, `<form method="post" action="/admin/system/releases/%s/publish" style="display:inline"><button class="pp-btn">发布</button></form>`, esc(rel.ID))
		}
		if rel.Status == "published" || rel.Status == "canary" {
			fmt.Fprintf(&b, `<form method="post" action="/admin/system/releases/%s/rollback" style="display:inline"><input class="pp-input" name="reason" placeholder="回滚原因" style="width:120px"><button class="pp-btn ghost">回滚</button></form>`, esc(rel.ID))
		}
		b.WriteString(`</td></tr>`)
	}
	b.WriteString(`</table>`)
	b.WriteString(`<div class="pp-card"><h3>审计</h3><table><tr><th>时间</th><th>actor</th><th>action</th><th>target</th></tr>`)
	for _, a := range audit {
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td><code>%s</code></td><td>%s</td></tr>`,
			esc(fmt.Sprint(a["at"])), esc(fmt.Sprint(a["actor"])), esc(fmt.Sprint(a["action"])), esc(fmt.Sprint(a["target"])))
	}
	b.WriteString(`</table></div>`)
	s.finalPage(w, r, "releases", "发布与审计", "变更单状态机 + 双人审批 + 回滚", b.String())
}

func (s *Server) handleSystemReleaseApprove(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	actor := strings.TrimSpace(r.FormValue("actor"))
	if actor == "" {
		actor = "Product"
	}
	if _, err := s.Admin2.Approve(r.PathValue("id"), actor, r.FormValue("note")); err != nil {
		s.handleSystemReleases(w, r, "审批失败："+err.Error())
		return
	}
	s.handleSystemReleases(w, r, "已审批（"+actor+"）")
}

func (s *Server) handleSystemReleaseCanary(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	pct := parseI(r.FormValue("pct"), 5)
	if _, err := s.Admin2.Canary(r.PathValue("id"), "admin", pct); err != nil {
		s.handleSystemReleases(w, r, "灰度失败："+err.Error())
		return
	}
	s.handleSystemReleases(w, r, "已进入灰度 "+itoa(pct)+"%")
}

func (s *Server) handleSystemReleasePublish(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	if _, err := s.Admin2.Publish(r.PathValue("id"), "admin"); err != nil {
		s.handleSystemReleases(w, r, "发布失败："+err.Error())
		return
	}
	s.handleSystemReleases(w, r, "已发布")
}

func (s *Server) handleSystemReleaseRollback(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	if _, err := s.Admin2.Rollback(r.PathValue("id"), "admin", r.FormValue("reason")); err != nil {
		s.handleSystemReleases(w, r, "回滚失败："+err.Error())
		return
	}
	s.handleSystemReleases(w, r, "已回滚")
}

/* ---------- 系统：环境与租户 ---------- */

func (s *Server) handleSystemTenants(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	rows, err := s.Store.DB.Query(`SELECT sc.id, sc.name, sc.domain,
		(SELECT COUNT(*) FROM student_profiles sp WHERE sp.school_id=sc.id),
		(SELECT COUNT(*) FROM school_memberships sm WHERE sm.school_id=sc.id AND sm.status='active')
		FROM schools sc ORDER BY sc.name`)
	type trow struct {
		ID, Name, Domain string
		Students, Active int
	}
	list := []trow{}
	if err == nil {
		for rows.Next() {
			var x trow
			if rows.Scan(&x.ID, &x.Name, &x.Domain, &x.Students, &x.Active) == nil {
				list = append(list, x)
			}
		}
		rows.Close()
	}
	var b strings.Builder
	b.WriteString(introLine("环境与学校租户：学校 Console 数据隔离、名单与聚合；低样本（<10）不展示比例。", "低频", "平台工程 + 学校运营"))
	b.WriteString(`<h1>环境与租户</h1><div class="pp-card"><h3>学校租户（schools）</h3><table><tr><th>ID</th><th>名称</th><th>域名</th><th>学生档案</th><th>有效成员</th><th>Console</th></tr>`)
	for _, x := range list {
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td class="pp-muted">%s</td><td>%d</td><td>%d</td><td><a href="/school/%s/overview">打开</a></td></tr>`,
			esc(x.ID), esc(x.Name), esc(x.Domain), x.Students, x.Active, esc(x.ID))
	}
	b.WriteString(`</table><div class="pp-muted" style="margin-top:6px">服务端运行：` + esc(version.Version) + `；配置目录：` + esc(s.CfgDir) + `；数据与 token 在 onekey/data。</div></div>`)
	s.finalPage(w, r, "tenants", "环境与租户", "学校租户 + 环境信息", b.String())
}

/* ---------- 系统：旧后台归档（只读） ---------- */

func (s *Server) handleSystemArchive(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	old := [][3]string{
		{"/admin", "302 → /admin/os/overview", "旧首页已移除"},
		{"/admin/legacy", "200 只读（表单禁用）", "旧后台 UI 冻结；写配置走新页面（系统→归档链接可打开）"},
		{"/admin/os/config", "301 → /admin/product/skus", "配置中心拆分"},
		{"/admin/os/llm", "301 → /admin/platform/ai", "AI/LLM 合并"},
		{"/admin/os/settings", "302 拆分", "产品/平台/系统"},
		{"/admin/os/workflow", "301 → /admin/platform/flow", "改名产品数据流"},
		{"/admin/os/workflow/models", "301 → /admin/platform/ai", "模型库合并"},
		{"/admin/os/experiments", "301 → /admin/product/experiments", ""},
		{"/admin/os/metrics", "301 → /admin/data", ""},
		{"/admin/os/payments", "301 → /admin/product/skus", ""},
		{"/admin/content/radar", "301 → /admin/content?tab=trends", ""},
		{"/admin/os/growth", "301 → /admin/content?tab=candidates", ""},
		{"/admin/growth/accounts", "301 → /admin/platform/channels", ""},
		{"/admin/config/*", "301 → /admin/product/skus", ""},
		{"/api/assets/*", "410 Gone", "资产工坊下线（评审资产保留在报告）"},
	}
	var b strings.Builder
	b.WriteString(introLine("旧后台只读归档：路由处置表 + 现行入口；这里不提供任何写操作。", "只在排查旧链接时", "平台工程"))
	b.WriteString(`<h1>旧后台归档</h1><div class="pp-card"><h3>页面处置表（旧 URL 不允许 404）</h3><table><tr><th>旧路由</th><th>处置</th><th>说明</th></tr>`)
	for _, x := range old {
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td class="pp-muted">%s</td></tr>`, esc(x[0]), esc(x[1]), esc(x[2]))
	}
	b.WriteString(`</table></div><div class="pp-card"><h3>只读快照</h3><div class="pp-muted">旧后台的模型/Prompt/工作流数据已经迁到 平台 三页；这里不再渲染旧表单。需要历史值去 系统→发布与审计 看。</div><p><a class="pp-btn" href="/admin/legacy">打开旧后台只读快照（表单禁用）</a></p></div>`)
	s.finalPage(w, r, "archive", "旧后台归档", "旧 URL 处置表（只读）", b.String())
}

/* ---------- 客户端事件 ---------- */

// track 内部埋点（best-effort；事件白名单见 analytics.EventNames）。
func (s *Server) track(accountID, mode, name string, props map[string]any) {
	_ = analytics.Record(s.Store.DB, accountID, mode, name, props, time.Now())
}

// handleEventsBatch POST /api/events（§10.4：批量 20–50 条，event_id 幂等，单条失败不阻塞整批）。
func (s *Server) handleEventsBatch(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Events []struct {
			EventID     string         `json:"event_id"`
			EventName   string         `json:"event_name"`
			OccurredAt  string         `json:"occurred_at"`
			SessionID   string         `json:"session_id"`
			Feature     string         `json:"feature"`
			Mode        string         `json:"mode"`
			Plan        string         `json:"plan"`
			Platform    string         `json:"platform"`
			AppVersion  string         `json:"app_version"`
			Properties  map[string]any `json:"properties"`
			AnonymousID string         `json:"anonymous_id"`
		} `json:"events"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Events) == 0 {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "events 不能为空")
		return
	}
	accepted, failed := 0, []string{}
	for _, e := range req.Events {
		at := time.Now()
		if e.OccurredAt != "" {
			if t, err := time.Parse(time.RFC3339, e.OccurredAt); err == nil {
				at = t
			}
		}
		err := analytics.Ingest(s.Store.DB, analytics.EventInput{
			EventID: e.EventID, EventName: e.EventName, OccurredAt: at, AccountID: acc.ID,
			AnonymousID: e.AnonymousID, SessionID: e.SessionID, Feature: e.Feature, Mode: e.Mode,
			Plan: e.Plan, Platform: e.Platform, AppVersion: e.AppVersion, Source: "client", Properties: e.Properties,
		})
		if err != nil {
			failed = append(failed, e.EventName+": "+err.Error())
			continue
		}
		accepted++
	}
	WriteJSON(w, http.StatusOK, map[string]any{"accepted": accepted, "failed": failed})
}

// handleAnalyticsETL POST /api/admin/analytics/etl {day}（§10.6 日聚合；幂等）。
func (s *Server) handleAnalyticsETL(w http.ResponseWriter, r *http.Request) {
	var in struct{ Day string }
	_ = json.NewDecoder(r.Body).Decode(&in)
	if in.Day == "" {
		in.Day = nowUTC().Format("2006-01-02")
	}
	counts, err := analytics.RunETL(s.Store.DB, in.Day)
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"day": in.Day, "counts": counts})
}

// handleAnalyticsDownloads POST /api/admin/analytics/downloads（商店后台按日导入；非 per-user）。
func (s *Server) handleAnalyticsDownloads(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Day, Platform, Country string
		Downloads              int
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	if in.Day == "" {
		in.Day = nowUTC().Format("2006-01-02")
	}
	if in.Platform == "" {
		in.Platform = "ios"
	}
	if err := analytics.RecordStoreDownload(s.Store.DB, in.Day, in.Platform, in.Country, in.Downloads); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDataETLForm(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	day := strings.TrimSpace(r.FormValue("day"))
	if day == "" {
		day = nowUTC().Format("2006-01-02")
	}
	if _, err := analytics.RunETL(s.Store.DB, day); err != nil {
		http.Redirect(w, r, "/admin/data?err="+url.QueryEscape(err.Error()), http.StatusFound)
		return
	}
	http.Redirect(w, r, "/admin/data?msg="+url.QueryEscape("ETL 完成："+day), http.StatusFound)
}

func (s *Server) handleAnalyticsEvent(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Name  string         `json:"name"`
		Mode  string         `json:"mode"`
		Props map[string]any `json:"props"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "name 必填")
		return
	}
	if err := analytics.Record(s.Store.DB, acc.ID, req.Mode, req.Name, req.Props, time.Now()); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}
