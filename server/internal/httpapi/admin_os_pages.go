// admin_os_pages.go — Admin Console 2.0 服务端渲染页面（Go html/template）。
// 页面：/admin/os/{overview,config,experiments,llm,metrics,growth,tasks}
// 鉴权：admin token 表单登录 → HttpOnly cookie（pp_admin），与 Bearer API 同一 token。
package httpapi

import (
	"bytes"
	"crypto/subtle"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"pivotpath/server/internal/admin2"
	"pivotpath/server/internal/growthos"
	"pivotpath/server/internal/payment"
)

const adminOSCookie = "pp_admin"

func timeNowUTC() time.Time { return time.Now().UTC() }

const osTemplates = `
{{define "os_layout"}}<!DOCTYPE html>
<html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}} · Admin Console 2.0</title>
<style>` + consoleCSS + `
.param td{vertical-align:top}
.small{font-size:11px;color:var(--low)}
.jsonbox{background:#F8FAFC;border:1px solid #E2E8F0;border-radius:8px;padding:8px;font:11px/1.5 ui-monospace,Menlo,monospace;color:var(--mid);white-space:pre-wrap;max-height:220px;overflow:auto}
form.inline{display:inline}
nav.subnav{display:flex;flex-wrap:wrap;gap:4px;padding:8px 24px;background:#fff;border-bottom:1px solid #E2E8F0}
nav.subnav a{padding:5px 10px;border-radius:8px;color:#64748B;font-size:12.5px}
nav.subnav a.on{background:#EFF6FF;color:#1D4ED8;font-weight:600}
` + adminOSThemeCSS + `
</style></head><body>
<header>
  <span class="brand">NotetoOffer · Admin Console 2.0</span>
  <span class="school">config {{.Version}}</span>
  <span class="spacer"></span>
  {{if .Authed}}<a class="btn ghost" href="/admin/os/logout">Log out</a>{{end}}
</header>
{{if .Authed}}
<nav>
  {{$sec := sectionOf .Tab}}
  {{range navSections}}<a href="{{.Href}}" class="{{if eq .Key $sec}}on{{end}}">{{.Label}}</a>{{end}}
</nav>
{{$subs := subNavFor $sec}}{{if $subs}}
<nav class="subnav">{{range $subs}}<a href="{{.Href}}" class="{{if eq .Key $.Tab}}on{{end}}">{{.Label}}</a>{{end}}</nav>
{{end}}
{{end}}
<main>{{.BodyHTML}}</main>
</body></html>{{end}}

{{define "os_login"}}
<div class="login">
  <h1>Admin Console 2.0</h1>
  <p>用运营后台 token 登录（首启生成 data/admin-token.txt）。</p>
  {{if .Flash}}<div class="note">{{.Flash}}</div>{{end}}
  <form method="post" action="/admin/os/login">
    <input type="password" name="token" placeholder="Admin token" autofocus>
    <button class="btn" type="submit">Sign in</button>
  </form>
</div>
{{end}}

{{define "os_overview"}}
<h1>总览</h1>
<div class="sub">Student + Professional + Revenue + AI 成本，同一后台两个 audience。</div>
<div class="grid">
  <div class="kpi"><div class="v">{{.Overview.students}}</div><div class="l">学生档案</div><div class="d">激活 {{.Overview.activated}}</div></div>
  <div class="kpi"><div class="v">{{.Overview.weekly_active}}</div><div class="l">学生周活</div><div class="d">last 7 days</div></div>
  <div class="kpi"><div class="v">{{.Overview.brags}}</div><div class="l">brag 总数</div></div>
  <div class="kpi"><div class="v">{{.Overview.resume_accounts}}</div><div class="l">有简历的账户</div></div>
  <div class="kpi"><div class="v">{{.Overview.interview_accounts}}</div><div class="l">完成面试的账户</div></div>
  <div class="kpi"><div class="v">{{.Overview.dig_sessions}}</div><div class="l">职场深挖会话</div><div class="d">报告 {{.Overview.review_reports}}</div></div>
  <div class="kpi"><div class="v">{{.Overview.paid_accounts}}</div><div class="l">付费账户（权益生效）</div><div class="d">{{.Overview.purchases}} 笔购买</div></div>
  <div class="kpi"><div class="v">${{printf "%.2f" .Overview.revenue_usd_mock}}</div><div class="l">购买流水（mock）</div></div>
  <div class="kpi"><div class="v">{{printf "%.2f" .Overview.ai_cost_usd_30d}}</div><div class="l">AI 成本 30 天 (USD)</div><div class="d">{{.Overview.ai_calls_30d}} calls</div></div>
  <div class="kpi"><div class="v">{{.Overview.contacts}}</div><div class="l">CRM 联系人</div></div>
  <div class="kpi"><div class="v">{{.Overview.open_tasks}}</div><div class="l">未完成人工待办</div></div>
</div>
<div class="card"><h2>快捷动作</h2>
<form class="inline" method="post" action="/admin/os/seed"><button class="btn" type="submit">种子/刷新字典（幂等）</button></form>
<a class="btn ghost" href="/admin/os/config">去改配置（走发布单）</a>
<a class="btn ghost" href="/admin/os/experiments">看实验</a>
<a class="btn ghost" href="/admin/os/llm">AI 路由与成本</a>
<a class="btn ghost" href="/admin/os/tasks">人工待办</a>
</div>
<div class="card"><h2>商业化 Plan（价格来自配置，不写死）</h2>
<table><tr><th>Plan</th><th>类型</th><th>周期</th><th>价格</th><th>市场</th><th>Tier</th></tr>
{{range .Overview.plans}}<tr><td>{{.name}}<div class="small">{{.id}}</div></td><td>{{.kind}}</td><td>{{.period}}</td>
<td>{{.price}}</td><td>{{.market}}</td><td>{{.tier}}</td></tr>{{end}}
</table>
<div class="small">学生 Free/Season/Annual/Interview Pack 的额度与价格见「配置中心」的 free.* / student.* / interview_pack.*；发布走 draft→approval→canary→publish。</div>
</div>
<div class="card"><h2>指标口径</h2>
<div class="small">每个指标都有定义/公式/数据源/刷新时间/样本规则，见「指标字典」。cohort 样本 &lt;10 不展示百分比（学生端与学校 Console 同口径）。</div>
</div>
{{end}}

{{define "os_config"}}
<h1>配置中心</h1>
<div class="sub">价格/额度/权益/开关全部在这里；发布走 draft → 模拟 → 审批 → 灰度 → 发布 → 回滚。当前版本 {{.Version}}</div>
{{if .Flash}}<div class="note">{{.Flash}}</div>{{end}}
<div class="card"><h2>新建发布单</h2>
<form method="post" action="/admin/os/config/release" class="row">
  <select name="key" style="min-width:280px">
  {{range .Params}}<option value="{{.Key}}">{{.Key}}（当前 {{.Value}}）</option>{{end}}
  </select>
  <input name="value" placeholder="新值" style="width:140px" required>
  <input name="note" placeholder="变更说明（为什么改）" style="min-width:260px">
  <button class="btn" type="submit">创建 draft</button>
</form>
<div class="small">数值型参数有上下限校验；dry-run 失败会在下方提示里看到原因。</div>
</div>
<div class="card"><h2>参数表（{{len .Params}}）</h2>
<table class="param"><tr><th>Key</th><th>当前值</th><th>范围</th><th>影响</th><th>成本公式</th><th>风险/审批</th></tr>
{{range .Params}}<tr><td><b>{{.Key}}</b><div class="small">{{.Label}}</div></td><td>{{.Value}}</td>
<td class="small">{{.Min}} – {{.Max}} {{.Unit}}</td><td class="small">{{.Impact}}</td><td class="small">{{.CostFormula}}</td>
<td class="small"><span class="tag {{if eq .Risk "high"}}at_risk{{else if eq .Risk "medium"}}watch{{else}}ok{{end}}">{{.Risk}}</span> {{.ApprovalLevel}}</td></tr>{{end}}
</table></div>
<div class="card"><h2>发布单</h2>
<table><tr><th>ID</th><th>状态</th><th>变更</th><th>模拟</th><th>操作</th></tr>
{{range .Releases}}<tr>
<td class="small">{{.ID}}</td>
<td><span class="tag {{if eq .Status "published"}}ok{{else if eq .Status "rolled_back"}}at_risk{{else}}watch{{end}}">{{.Status}}</span>
  <div class="small">canary {{.CanaryPct}}% · 审批 {{len .Approvals}}</div></td>
<td class="small">{{range .Items}}{{.Key}}: {{.Old}} → {{.New}}<br>{{end}}</td>
<td><div class="jsonbox">{{.Simulation}}</div></td>
<td>
{{if or (eq .Status "draft") (eq .Status "approved")}}
<form class="inline" method="post" action="/admin/os/config/{{.ID}}/approve"><button class="btn ghost" type="submit">批准</button></form>{{end}}
{{if eq .Status "approved"}}
<form class="inline" method="post" action="/admin/os/config/{{.ID}}/canary"><input name="pct" value="5" style="width:56px"><button class="btn ghost" type="submit">灰度</button></form>
<form class="inline" method="post" action="/admin/os/config/{{.ID}}/publish"><button class="btn" type="submit">发布</button></form>{{end}}
{{if eq .Status "canary"}}
<form class="inline" method="post" action="/admin/os/config/{{.ID}}/publish"><button class="btn" type="submit">全量发布</button></form>{{end}}
{{if or (eq .Status "published") (eq .Status "canary")}}
<form class="inline" method="post" action="/admin/os/config/{{.ID}}/rollback"><input name="reason" placeholder="回滚原因" style="width:130px"><button class="btn r" type="submit">回滚</button></form>{{end}}
</td></tr>{{end}}
</table></div>
<div class="card"><h2>审计</h2>
<table><tr><th>时间</th><th>谁</th><th>动作</th><th>目标</th></tr>
{{range .Audit}}<tr><td class="small">{{.at}}</td><td>{{.actor}}</td><td>{{.action}}</td><td class="small">{{.target}}</td></tr>{{end}}
</table></div>
{{end}}

{{define "os_experiments"}}
<h1>实验</h1>
<div class="sub">对象：内容/文案/prompt/模型/渠道/发送时间。分配持久化；低样本不宣布 winner。</div>
<div class="card"><h2>新建实验</h2>
<form method="post" action="/admin/os/experiment" class="row">
  <input name="name" placeholder="实验名" style="min-width:200px" required>
  <input name="hypothesis" placeholder="假设" style="min-width:240px">
  <select name="unit"><option value="account">account</option><option value="contact">contact</option><option value="campaign">campaign</option></select>
  <input name="min_sample" value="100" style="width:90px">
  <button class="btn" type="submit">创建（A/B 各 50%）</button>
</form></div>
{{range .Experiments}}
<div class="card"><h2>{{.Name}} <span class="tag {{if eq .Status "running"}}ok{{else}}watch{{end}}">{{.Status}}</span></h2>
<div class="small">假设：{{.Hypothesis}} · 对象 {{.Unit}} · 主指标 {{.PrimaryMetric}} · 最小样本 {{.MinSample}}</div>
{{with index $.Results .ID}}
<table><tr><th>变体</th><th>曝光</th><th>转化</th><th>转化率</th><th>Lift</th><th>p</th><th></th></tr>
{{range .Variants}}<tr><td>{{.Key}} {{.Name}}</td><td>{{.Exposures}}</td><td>{{.Conversions}}</td><td>{{.Rate}}%</td>
<td>{{.LiftPct}}%</td><td>{{.PValue}}</td><td>{{if .IsWinner}}<span class="tag ok">winner</span>{{end}}</td></tr>{{end}}
</table>
<div class="note">{{.Note}}<br>{{.GuardrailNote}}</div>
{{end}}
</div>
{{end}}
{{end}}

{{define "os_llm"}}
<h1>AI / LLM</h1>
<div class="sub">Profiles（provider/model/温度/兜底/预算）→ 路由（task+audience+platform+language+campaign）→ 成本归因。</div>
<div class="card"><h2>Profiles</h2>
<table><tr><th>Name</th><th>Provider/Model</th><th>温度</th><th>预算/次</th><th>日预算</th><th>任务</th><th>状态</th></tr>
{{range .Profiles}}<tr><td>{{.Name}}<div class="small">{{.ID}}</div></td><td>{{.Provider}} / {{.Model}}</td>
<td>{{.Temperature}}</td><td>${{.CostCapUSD}}</td><td>${{.DailyBudgetUSD}}</td><td class="small">{{join .AllowedTasks ", "}}</td>
<td><span class="tag {{if eq .Status "active"}}ok{{else}}watch{{end}}">{{.Status}}</span></td></tr>{{end}}
</table></div>
<div class="card"><h2>路由</h2>
<table><tr><th>Task</th><th>Audience</th><th>Platform</th><th>Campaign</th><th>Profile</th><th>Weight</th><th>Enabled</th></tr>
{{range .Routes}}<tr><td>{{.TaskType}}</td><td>{{.Audience}}</td><td>{{.Platform}}</td><td>{{.Campaign}}</td>
<td class="small">{{.ProfileID}}</td><td>{{.Weight}}</td><td>{{if .Enabled}}yes{{else}}no{{end}}</td></tr>{{end}}
</table></div>
<div class="card"><h2>成本（30 天）</h2>
<table><tr><th>Feature</th><th>Calls</th><th>Cost USD</th><th>Failures</th></tr>
{{range .Usage}}<tr><td>{{.feature}}</td><td>{{.calls}}</td><td>{{.cost_usd}}</td><td>{{.failures}}</td></tr>{{end}}
</table></div>
{{end}}

{{define "os_metrics"}}
<h1>指标字典</h1>
<div class="sub">每个指标都有定义、公式、数据源、刷新与样本规则；事件字典是埋点契约。</div>
<div class="card"><h2>Metrics（{{len .Metrics}}）</h2>
<table><tr><th>Key</th><th>Scope</th><th>定义</th><th>公式</th><th>来源</th><th>刷新</th><th>样本规则</th></tr>
{{range .Metrics}}<tr><td>{{.key}}</td><td>{{.scope}}</td><td>{{.definition}}</td><td class="small">{{.formula}}</td>
<td class="small">{{.source}}</td><td>{{.refresh}}</td><td class="small">{{.sample_rule}}</td></tr>{{end}}
</table></div>
<div class="card"><h2>Events（{{len .Events}}）</h2>
<table><tr><th>Name</th><th>Scope</th><th>触发</th><th>属性</th></tr>
{{range .Events}}<tr><td>{{.name}}</td><td>{{.scope}}</td><td class="small">{{.trigger}}</td><td class="small">{{.props}}</td></tr>{{end}}
</table></div>
{{end}}

{{define "os_growth"}}
<h1>增长（Growth OS）</h1>
<div class="sub">CRM / 内容工坊 / 排期 / 收件箱 / 自动化 / 归因。所有需要人的动作进「人工待办」。</div>
{{with .Analytics}}
<div class="grid">
  <div class="kpi"><div class="v">{{.Contacts}}</div><div class="l">联系人</div><div class="d">7 天新增 {{.NewContacts7d}}</div></div>
  <div class="kpi"><div class="v">{{.EmailSent}}</div><div class="l">邮件发送</div><div class="d">打开 {{.EmailOpened}} · 点击 {{.EmailClicked}}</div></div>
  <div class="kpi"><div class="v">{{printf "%.2f" .ReferralK}}</div><div class="l">referral K</div></div>
  <div class="kpi"><div class="v">{{.TasksDone}}/{{.TasksOpen}}</div><div class="l">待办 完成/未完成</div></div>
  <div class="kpi"><div class="v">{{.InboxOpen}}</div><div class="l">收件箱未结</div><div class="d">自动解决 {{.AutoResolved}}</div></div>
  <div class="kpi"><div class="v">{{printf "%.0f" .AssistedAvgMinutes}}</div><div class="l">assisted 发布中位分钟</div></div>
</div>
{{end}}
<div class="card"><h2>内容工坊</h2>
<form method="post" action="/admin/os/growth/generate" class="row">
  <select name="platform"><option value="x">x</option><option value="reddit">reddit</option><option value="email">email</option><option value="tiktok">tiktok</option><option value="linkedin">linkedin</option></select>
  <input name="goal" placeholder="目标（如：学生注册）" style="min-width:180px">
  <input name="audience" placeholder="受众（如：大二 CS）" style="min-width:160px">
  <input name="brief" placeholder="简报" style="min-width:260px">
  <button class="btn" type="submit">生成 3 版</button>
</form>
<table><tr><th>平台</th><th>标题</th><th>状态</th><th>风险</th><th>操作</th></tr>
{{range .Content}}<tr><td>{{.Platform}}</td><td>{{.Title}}<div class="small">{{.ID}}</div></td>
<td><span class="tag {{if eq .Status "approved"}}ok{{else if eq .Status "rejected"}}at_risk{{else}}watch{{end}}">{{.Status}}</span></td>
<td class="small">{{join .RiskFlags ", "}}</td>
<td>
<form class="inline" method="post" action="/admin/os/growth/content/{{.ID}}/approve"><button class="btn ghost" type="submit">通过</button></form>
<form class="inline" method="post" action="/admin/os/growth/content/{{.ID}}/schedule"><input type="hidden" name="platform" value="{{.Platform}}"><input name="at" placeholder="2026-11-12T10:00" style="width:150px"><button class="btn" type="submit">排期</button></form>
</td></tr>{{end}}
</table>
</div>
<div class="card"><h2>Campaigns</h2>
<table><tr><th>名称</th><th>目标</th><th>受众</th><th>状态</th></tr>
{{range .Campaigns}}<tr><td>{{.Name}}</td><td>{{.Goal}}</td><td>{{.Audience}}</td><td>{{.Status}}</td></tr>{{end}}
</table></div>
<div class="card"><h2>联系人（合法来源）</h2>
<table><tr><th>Email</th><th>校园</th><th>专业</th><th>来源</th><th>UTM</th><th>退订</th></tr>
{{range .Contacts}}<tr><td>{{.Email}}</td><td>{{.Campus}}</td><td>{{.Major}}</td><td>{{.Source}}</td>
<td class="small">{{.UTMSource}}/{{.UTMMedium}}</td><td>{{if .Suppression}}<span class="tag at_risk">yes</span>{{else}}-{{end}}</td></tr>{{end}}
</table></div>
{{end}}

{{define "os_payments"}}
<h1>商业化</h1>
<div class="sub">价格/额度来自配置中心；这里看订单、优惠券、退款与锁价。金额单位：分。</div>
{{if .Flash}}<div class="note">{{.Flash}}</div>{{end}}
<div class="card"><h2>优惠券</h2>
<form method="post" action="/admin/os/payments/coupon" class="row">
  <input name="code" placeholder="CODE（大写）" style="width:150px" required>
  <select name="kind"><option value="percent">percent</option><option value="amount">amount</option><option value="days">days</option></select>
  <input name="percent" placeholder="off %" style="width:90px">
  <input name="amount_cents" placeholder="减免（分）" style="width:110px">
  <input name="bonus_days" placeholder="加天" style="width:80px">
  <input name="max_redemptions" placeholder="名额(0=不限)" style="width:120px">
  <select name="scope"><option value="all">all</option><option value="student_season">student_season</option><option value="student_annual">student_annual</option><option value="student_interview_pack">student_interview_pack</option></select>
  <button class="btn" type="submit">创建</button>
</form>
<table><tr><th>Code</th><th>类型</th><th>力度</th><th>范围</th><th>已用/名额</th><th>启用</th></tr>
{{range .Coupons}}<tr><td>{{.Code}}</td><td>{{.Kind}}</td>
<td>{{if eq .Kind "percent"}}{{.Percent}}%{{else if eq .Kind "amount"}}{{.AmountCents}} 分{{else}}+{{.BonusDays}} 天{{end}}</td>
<td>{{.PlanScope}}</td><td>{{.Redeemed}}/{{if eq .MaxRedemptions 0}}不限{{else}}{{.MaxRedemptions}}{{end}}</td>
<td>{{if .Active}}<span class="tag ok">yes</span>{{else}}<span class="tag at_risk">no</span>{{end}}</td></tr>{{end}}
</table>
</div>
<div class="card"><h2>订单（近 50）</h2>
<table><tr><th>订单</th><th>商品</th><th>金额</th><th>优惠</th><th>状态</th><th>时间</th><th>退款</th></tr>
{{range .Orders}}<tr>
<td class="small">{{.ID}}<div class="small">{{.AccountID}}</div></td>
<td>{{.SKU}}</td>
<td>{{.AmountCents}} 分<div class="small">原价 {{.ListAmountCents}}</div></td>
<td class="small">{{if .CouponCode}}{{.CouponCode}}{{else}}-{{end}}</td>
<td><span class="tag {{if eq .Status "paid"}}ok{{else if or (eq .Status "refunded") (eq .Status "failed")}}at_risk{{else}}watch{{end}}">{{.Status}}</span></td>
<td class="small">{{.CreatedAt}}</td>
<td>
{{if eq .Status "paid"}}
<form class="inline" method="post" action="/admin/os/payments/{{.ID}}/refund">
  <input name="amount_cents" placeholder="金额(分,空=全额)" style="width:120px">
  <input name="reason" placeholder="原因（必填）" style="width:130px">
  <button class="btn r" type="submit">退款</button>
</form>
{{end}}
</td></tr>{{end}}
</table>
</div>
<div class="card"><h2>退款记录</h2>
<table><tr><th>订单</th><th>金额</th><th>原因</th><th>操作人</th><th>时间</th></tr>
{{range .Refunds}}<tr><td class="small">{{.OrderID}}</td><td>{{.AmountCents}} 分</td><td>{{.Reason}}</td><td>{{.Actor}}</td><td class="small">{{.CreatedAt}}</td></tr>{{end}}
</table>
<div class="small">全额退款撤权益（active=0）；部分退款保留权益。所有退款写 config_audit。</div>
</div>
{{end}}
{{define "os_tasks"}}
<div class="card" style="border-left:3px solid #D97706"><b>这个页面用来做什么：</b>assisted 发布、养号/评论、outreach 跟进、异常处理、live URL 回填。 <span class="small">· 每天 10 分钟 · 运营/增长</span></div>
<h1>任务</h1>
<table><tr><th>优先级</th><th>类型</th><th>标题</th><th>为什么</th><th>平台</th><th>截止</th><th>状态</th><th>live URL</th><th>操作</th></tr>
{{range .Tasks}}<tr>
<td>{{.Priority}}</td><td><code>{{.Kind}}</code></td><td>{{.Title}}</td><td class="small">{{.Why}}</td><td>{{.Platform}}</td><td>{{.DueAt}}</td><td>{{.Status}}</td><td class="small">{{.LiveURL}}</td>
<td>
{{if ne .Status "done"}}
<form class="inline" method="post" action="/admin/os/task/{{.ID}}/claim"><button class="btn ghost">领取</button></form>
<form class="inline" method="post" action="/admin/os/task/{{.ID}}/complete"><input name="live_url" placeholder="live URL" style="width:150px"><button class="btn">完成</button></form>
<form class="inline" method="post" action="/admin/os/task/{{.ID}}/skip"><input name="reason" placeholder="跳过原因" style="width:110px"><button class="btn ghost">跳过</button></form>
{{end}}
</td></tr>{{else}}<tr><td colspan="9" class="small">暂无任务（运营计划失败/assisted 发布会自动建任务）。</td></tr>{{end}}
</table>
{{end}}
`

var osTmpl = template.Must(template.New("os").Funcs(template.FuncMap{
	"join":        func(list []string, sep string) string { return strings.Join(list, sep) },
	"sectionOf":   finalSectionOf,
	"navSections": func() []finalNavItem { return finalTopNav },
	"subNavFor":   func(sec string) []finalNavItem { return finalSubNav[sec] },
}).Parse(osTemplates))

type osPage struct {
	Title       string
	Tab         string
	Authed      bool
	BodyHTML    template.HTML
	Flash       string
	Version     string
	Overview    map[string]any
	Params      []admin2.Param
	Releases    []admin2.Release
	Audit       []map[string]string
	Profiles    []admin2.Profile
	Routes      []admin2.Route
	Usage       []map[string]any
	Experiments []admin2.Experiment
	Results     map[string]*admin2.ExperimentResult
	Metrics     []map[string]string
	Events      []map[string]any
	Tasks       []growthos.Task
	Orders      []payment.Order
	Refunds     []payment.Refund
	Coupons     []payment.Coupon
	Contacts    []growthos.Contact
	Campaigns   []growthos.Campaign
	Content     []growthos.ContentVariant
	Analytics   *growthos.Analytics
}

func (s *Server) osAuthed(r *http.Request) bool {
	tok := ""
	if c, err := r.Cookie(adminOSCookie); err == nil {
		tok = c.Value
	}
	if tok == "" {
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
			tok = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
		}
	}
	if tok == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(tok), []byte(s.AdminToken)) == 1
}

func (s *Server) renderOS(w http.ResponseWriter, tab string, page *osPage) {
	var body bytes.Buffer
	if err := osTmpl.ExecuteTemplate(&body, tab, page); err != nil {
		http.Error(w, "render: "+err.Error(), http.StatusInternalServerError)
		return
	}
	page.Tab = tab
	page.BodyHTML = template.HTML(body.String())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if err := osTmpl.ExecuteTemplate(w, "os_layout", page); err != nil {
		http.Error(w, "layout: "+err.Error(), http.StatusInternalServerError)
	}
}

func (s *Server) handleOSLoginPage(w http.ResponseWriter, r *http.Request) {
	if s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/overview", http.StatusFound)
		return
	}
	s.renderOS(w, "os_login", &osPage{Title: "Sign in"})
}

func (s *Server) handleOSLoginSubmit(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	tok := strings.TrimSpace(r.FormValue("token"))
	if subtle.ConstantTimeCompare([]byte(tok), []byte(s.AdminToken)) != 1 {
		s.renderOS(w, "os_login", &osPage{Title: "Sign in", Flash: "Token 无效（见 data/admin-token.txt）"})
		return
	}
	http.SetCookie(w, &http.Cookie{Name: adminOSCookie, Value: tok, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: 8 * 60 * 60})
	next := strings.TrimSpace(r.FormValue("next"))
	if next == "" || !strings.HasPrefix(next, "/admin") {
		next = "/admin"
	}
	http.Redirect(w, r, next, http.StatusFound)
}

func (s *Server) handleOSLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: adminOSCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	http.Redirect(w, r, "/admin/os/login", http.StatusFound)
}

func (s *Server) handleOSPage(defaultTab string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.osAuthed(r) {
			http.Redirect(w, r, "/admin/os/login", http.StatusFound)
			return
		}
		tab := r.PathValue("tab")
		if tab == "" {
			tab = defaultTab
		}
		ov, _ := s.osOverview()
		page := &osPage{Authed: true, Version: s.Admin2.Version(), Overview: ov, Results: map[string]*admin2.ExperimentResult{}}
		page.Title = tab
		switch tab {
		case "overview":
		case "config":
			page.Params, _ = s.Admin2.Params()
			page.Releases, _ = s.Admin2.ListReleases(20)
			page.Audit, _ = s.Admin2.AuditLog(30)
		case "experiments":
			page.Experiments, _ = s.Admin2.ListExperiments()
			for _, e := range page.Experiments {
				if res, err := s.Admin2.Results(e.ID); err == nil {
					page.Results[e.ID] = res
				}
			}
		case "llm":
			page.Profiles, _ = s.Admin2.Profiles()
			page.Routes, _ = s.Admin2.Routes()
			page.Usage, _ = s.Admin2.LLMUsage()
		case "metrics":
			page.Metrics, _ = s.Admin2.Metrics("")
			page.Events, _ = s.Admin2.Events()
		case "growth":
			a, _ := s.GrowthOS.Analytics()
			page.Analytics = &a
			page.Contacts, _ = s.GrowthOS.ListContacts("", 50)
			page.Campaigns, _ = s.GrowthOS.ListCampaigns()
			page.Content, _ = s.GrowthOS.ListContent("", "")
		case "tasks":
			page.Tasks, _ = s.GrowthOS.ListTasks("")
		case "payments":
			page.Orders, _ = s.Payment.Orders("", 50)
			page.Refunds, _ = s.Payment.Refunds("", 50)
			page.Coupons, _ = s.Payment.Coupons()
		default:
			tab = "overview"
		}
		s.renderOS(w, "os_"+tab, page)
	}
}

/* ---------- 表单动作 ---------- */

func (s *Server) handleOSCreateRelease(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	key := strings.TrimSpace(r.FormValue("key"))
	raw := strings.TrimSpace(r.FormValue("value"))
	var val any = raw
	var i int
	var f float64
	if _, err := fmt.Sscanf(raw, "%d", &i); err == nil && fmt.Sprintf("%d", i) == raw {
		val = i
	} else if _, err := fmt.Sscanf(raw, "%f", &f); err == nil && strings.ContainsAny(raw, "0123456789") {
		val = f
	}
	// v9.15.2：配置归口校验（产品/平台各改各的 key，不允许混）。
	scope := strings.TrimSpace(r.FormValue("scope"))
	back := strings.TrimSpace(r.FormValue("back"))
	if back == "" {
		back = "/admin/product/skus"
	}
	prefixOK := func(k, s string) bool { return strings.HasPrefix(strings.ToLower(k), s) }
	allowed := true
	switch scope {
	case "product":
		allowed = prefixOK(key, "pricing.") || prefixOK(key, "free.") || prefixOK(key, "student.") ||
			prefixOK(key, "entitlement.") || prefixOK(key, "referral.") || prefixOK(key, "campaign.") ||
			prefixOK(key, "trial.") || prefixOK(key, "coupon.") || prefixOK(key, "template.")
	case "platform":
		allowed = prefixOK(key, "llm.") || prefixOK(key, "prompt.") || prefixOK(key, "workflow.") ||
			prefixOK(key, "content.") || prefixOK(key, "compliance.") || prefixOK(key, "publish.") ||
			prefixOK(key, "retention.") || prefixOK(key, "unsubscribe.") || prefixOK(key, "feature.")
	}
	if key == "" || !allowed {
		http.Redirect(w, r, back+"?err="+url.QueryEscape("key 不在本页归口范围："+key), http.StatusFound)
		return
	}
	rel, err := s.Admin2.CreateRelease("admin", r.FormValue("note"), map[string]any{key: val})
	if err != nil {
		http.Redirect(w, r, back+"?err="+url.QueryEscape("创建发布单失败："+err.Error()), http.StatusFound)
		return
	}
	http.Redirect(w, r, "/admin/system/releases?msg="+url.QueryEscape("已创建 draft "+rel.ID+"（下一步：Product+Finance 双签 → 发布）"), http.StatusFound)
}

func (s *Server) renderOSFlash(w http.ResponseWriter, tab, flash string) {
	ov, _ := s.osOverview()
	page := &osPage{Authed: true, Version: s.Admin2.Version(), Overview: ov, Flash: flash, Title: tab,
		Results: map[string]*admin2.ExperimentResult{}}
	switch tab {
	case "config":
		page.Params, _ = s.Admin2.Params()
		page.Releases, _ = s.Admin2.ListReleases(20)
		page.Audit, _ = s.Admin2.AuditLog(30)
	case "experiments":
		page.Experiments, _ = s.Admin2.ListExperiments()
		for _, e := range page.Experiments {
			if res, err := s.Admin2.Results(e.ID); err == nil {
				page.Results[e.ID] = res
			}
		}
	case "tasks":
		page.Tasks, _ = s.GrowthOS.ListTasks("")
	case "payments":
		page.Orders, _ = s.Payment.Orders("", 50)
		page.Refunds, _ = s.Payment.Refunds("", 50)
		page.Coupons, _ = s.Payment.Coupons()
	case "growth":
		a, _ := s.GrowthOS.Analytics()
		page.Analytics = &a
		page.Contacts, _ = s.GrowthOS.ListContacts("", 50)
		page.Campaigns, _ = s.GrowthOS.ListCampaigns()
		page.Content, _ = s.GrowthOS.ListContent("", "")
	}
	s.renderOS(w, "os_"+tab, page)
}

func (s *Server) handleOSReleaseAction(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	id, action := r.PathValue("id"), r.PathValue("action")
	var err error
	switch action {
	case "approve":
		_, err = s.Admin2.Approve(id, "admin", r.FormValue("note"))
	case "canary":
		pct := 5
		fmt.Sscanf(r.FormValue("pct"), "%d", &pct)
		_, err = s.Admin2.Canary(id, "admin", pct)
	case "publish":
		_, err = s.Admin2.Publish(id, "admin")
	case "rollback":
		_, err = s.Admin2.Rollback(id, "admin", r.FormValue("reason"))
	default:
		err = fmt.Errorf("未知动作")
	}
	if err != nil {
		s.renderOSFlash(w, "config", action+" 失败："+err.Error())
		return
	}
	s.renderOSFlash(w, "config", action+" 成功（当前版本 "+s.Admin2.Version()+"）")
}

func (s *Server) handleOSCreateExperiment(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	minSample := 100
	fmt.Sscanf(r.FormValue("min_sample"), "%d", &minSample)
	_, err := s.Admin2.CreateExperiment(admin2.Experiment{
		Name: r.FormValue("name"), Hypothesis: r.FormValue("hypothesis"), Unit: r.FormValue("unit"),
		Status: "draft", PrimaryMetric: "student.brag_created_rate", MinSample: minSample,
		Guardrails: []string{"退订率", "7 日留存"},
		Variants: []admin2.Variant{
			{Key: "A", Name: "control", Weight: 50, IsControl: true, Payload: map[string]any{"cta": "记一条证据"}},
			{Key: "B", Name: "treatment", Weight: 50, Payload: map[string]any{"cta": "10 秒记一条"}},
		},
	})
	if err != nil {
		s.renderOSFlash(w, "experiments", "创建失败："+err.Error())
		return
	}
	s.renderOSFlash(w, "experiments", "实验已创建")
}
