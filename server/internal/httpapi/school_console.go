// school_console.go — 学校 Console Lite 页面模板（Go html/template，零构建零外链）。
//
// 技术选型（09 §1 冻结）：Go html/template + 少量内联 JS，不做 React。
// 语言：Console 英文；数据口径中文定义在 Metric Dictionary 页脚注。
package httpapi

import "html/template"

const consoleCSS = `
:root{--bg:#0b1626;--card:#122238;--card2:#172c45;--text:#e9eef7;--mid:#a9bcd6;--low:#6f88a8;--acc:#3d8bfd;--ok:#34d399;--warn:#fbbf24;--risk:#f87171}
*{box-sizing:border-box;margin:0;padding:0}
body{background:var(--bg);color:var(--text);font:14px/1.6 -apple-system,"Segoe UI","PingFang SC",sans-serif}
a{color:var(--acc);text-decoration:none}
header{display:flex;align-items:center;gap:14px;padding:14px 22px;background:var(--card);border-bottom:1px solid #1e3452}
header .brand{font-weight:800;letter-spacing:.4px}
header .school{color:var(--mid);font-size:13px}
header .spacer{flex:1}
header a.btn,header form button{font-size:12px}
nav{display:flex;gap:6px;padding:10px 22px;background:#0e1c2f;border-bottom:1px solid #1b304c;flex-wrap:wrap}
nav a{padding:7px 14px;border-radius:9px;color:var(--mid);font-weight:600;font-size:13px}
nav a.on{background:var(--acc);color:#fff}
main{padding:22px;max-width:1180px;margin:0 auto}
h1{font-size:20px;margin-bottom:4px}
.sub{color:var(--low);font-size:12px;margin-bottom:16px}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(170px,1fr));gap:12px;margin-bottom:18px}
.kpi{background:var(--card);border-radius:12px;padding:14px}
.kpi .v{font-size:24px;font-weight:800;color:var(--acc)}
.kpi .l{font-size:11px;color:var(--low);margin-top:2px}
.kpi .d{font-size:10px;color:var(--low);margin-top:6px}
.card{background:var(--card);border-radius:12px;padding:16px;margin-bottom:16px}
.card h2{font-size:14px;margin-bottom:12px;color:var(--mid);letter-spacing:.3px;text-transform:uppercase}
table{width:100%;border-collapse:collapse;font-size:12.5px}
th{color:var(--low);text-align:left;font-weight:600;padding:7px 8px;border-bottom:1px solid #26405f;white-space:nowrap}
td{padding:7px 8px;border-bottom:1px solid #1c3149}
tr:hover td{background:var(--card2)}
.tag{display:inline-block;border-radius:99px;padding:1px 9px;font-size:11px;font-weight:700}
.tag.ok{background:rgba(52,211,153,.15);color:var(--ok)}
.tag.watch{background:rgba(251,191,36,.15);color:var(--warn)}
.tag.at_risk{background:rgba(248,113,113,.16);color:var(--risk)}
.tag.demo{background:rgba(61,139,253,.18);color:#9cc4ff}
.bar{height:9px;background:#1b2f49;border-radius:99px;overflow:hidden}
.bar i{display:block;height:100%;background:var(--acc)}
.row{display:flex;gap:8px;align-items:center;flex-wrap:wrap}
.btn{background:var(--acc);color:#fff;border:none;border-radius:8px;padding:7px 13px;font-size:12px;font-weight:700;cursor:pointer}
.btn.ghost{background:var(--card2);color:var(--mid)}
input,select,textarea{background:var(--card2);border:1px solid #27415f;color:var(--text);border-radius:8px;padding:7px 10px;font-size:12px}
.foot{color:var(--low);font-size:11px;padding:18px 22px;max-width:1180px;margin:0 auto}
.note{background:rgba(61,139,253,.08);border-left:3px solid var(--acc);padding:10px 12px;border-radius:8px;color:var(--mid);font-size:12px;margin-bottom:14px}
.login{max-width:420px;margin:12vh auto;background:var(--card);padding:26px;border-radius:14px}
.login h1{font-size:18px;margin-bottom:6px}
.login p{color:var(--low);font-size:12px;margin-bottom:16px}
.login input{width:100%;margin-bottom:10px}
.login button{width:100%}
`

// 页面模板：layout + 每种 tab 的 body。
const consoleTemplates = `
{{define "layout"}}<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Title}} · Career Center Console</title>
<style>` + consoleCSS + `</style></head><body>
<header>
  <span class="brand">NotetoOffer · Career Center Console</span>
  {{if .Admin}}<span class="school">{{.Admin.SchoolName}} · {{.Admin.Email}}{{if .Overview}}{{if .Overview.Demo}} <span class="tag demo">DEMO DATA</span>{{end}}{{end}}</span>{{end}}
  <span class="spacer"></span>
  {{if .Admin}}<a class="btn ghost" href="/school/logout">Log out</a>{{end}}
</header>
{{if .Admin}}
<nav>
  <a href="/school/{{.Admin.SchoolID}}/overview" class="{{if eq .Tab "overview"}}on{{end}}">Overview</a>
  <a href="/school/{{.Admin.SchoolID}}/students" class="{{if eq .Tab "students"}}on{{end}}">Students</a>
  <a href="/school/{{.Admin.SchoolID}}/roster" class="{{if eq .Tab "roster"}}on{{end}}">Roster</a>
  <a href="/school/{{.Admin.SchoolID}}/reports" class="{{if eq .Tab "reports"}}on{{end}}">Reports</a>
  <a href="/school/{{.Admin.SchoolID}}/content" class="{{if eq .Tab "content"}}on{{end}}">Content</a>
  <a href="/school/{{.Admin.SchoolID}}/settings" class="{{if eq .Tab "settings"}}on{{end}}">Settings</a>
</nav>
{{end}}
<main>{{.BodyHTML}}</main>
<div class="foot">Privacy: this console never receives student brag text or resume full text — only aggregates and flags.
 Metrics definitions are shown on the Reports page. Data delay ≤ 1 day. Cohorts with sample &lt; 10 never show percentages.</div>
</body></html>{{end}}

{{define "login"}}
<div class="login">
  <h1>Career Center Console</h1>
  <p>Sign in with your school admin token. Demo school token is in the seed docs (never use demo tokens in production).</p>
  {{if .Flash}}<div class="note">{{.Flash}}</div>{{end}}
  <form method="post" action="/school/login">
    <input type="password" name="token" placeholder="School admin token" autofocus>
    <button class="btn" type="submit">Sign in</button>
  </form>
</div>
{{end}}

{{define "overview"}}
<h1>Cohort Overview</h1>
<div class="sub">Engagement, evidence, readiness and risk for {{.Admin.SchoolName}}. Aggregates only.</div>
<div class="grid">
  <div class="kpi"><div class="v">{{.Overview.Invited}}</div><div class="l">Invited students</div></div>
  <div class="kpi"><div class="v">{{.Overview.Activated}}</div><div class="l">Activated</div><div class="d">{{printf "%.1f" .Overview.ActivationRate}}% of invited</div></div>
  <div class="kpi"><div class="v">{{.Overview.WeeklyActive}}</div><div class="l">Weekly active</div><div class="d">last 7 days</div></div>
  <div class="kpi"><div class="v">{{.Overview.BragTotal}}</div><div class="l">Brags recorded</div><div class="d">{{printf "%.2f" .Overview.BragPerStudent}} / active student</div></div>
  <div class="kpi"><div class="v">{{printf "%.1f" .Overview.ResumeRate}}%</div><div class="l">Resume completion</div></div>
  <div class="kpi"><div class="v">{{printf "%.1f" .Overview.InterviewRate}}%</div><div class="l">Interview completion</div></div>
  <div class="kpi"><div class="v">{{printf "%.1f" .Overview.DirectionRate}}%</div><div class="l">Direction selected</div></div>
  <div class="kpi"><div class="v">{{.Overview.AtRisk}}</div><div class="l">At-risk students</div><div class="d">no evidence / inactive &gt;14d</div></div>
</div>
<div class="card"><h2>4-week trend</h2>
<table><tr><th>Week starting</th><th>Weekly active</th><th></th><th>Brags</th><th></th></tr>
{{range .Overview.Trend}}
<tr><td>{{.Week}}</td><td>{{.Active}}</td><td style="width:34%"><div class="bar"><i style="width:{{pctBar .Active $.MaxActive}}%"></i></div></td>
<td>{{.Brags}}</td><td style="width:34%"><div class="bar"><i style="width:{{pctBar .Brags $.MaxBrags}}%;background:#34d399"></i></div></td></tr>
{{end}}</table></div>
<div class="card"><h2>By major</h2>
<table><tr><th>Major</th><th>Students</th><th>Activated</th><th>Brags</th><th>Brag/active</th><th>Direction %</th><th>Resume %</th></tr>
{{range .Overview.ByMajor}}
<tr><td>{{.Major}}</td><td>{{.Students}}</td><td>{{.Activated}}</td><td>{{.BragTotal}}</td><td>{{printf "%.2f" .BragPerHead}}</td>
<td>{{if lt .Activated 10}}<span class="tag watch">sample &lt; 10</span>{{else}}{{printf "%.1f" .DirectionPct}}%{{end}}</td>
<td>{{if lt .Activated 10}}<span class="tag watch">sample &lt; 10</span>{{else}}{{printf "%.1f" .ResumePct}}%{{end}}</td></tr>
{{end}}</table></div>
<div class="note">{{.Overview.SampleRule}}</div>
{{end}}

{{define "roster"}}
<h1>Roster import</h1>
<div class="sub">Paste CSV (email,major,grad_year,cohort). Each student gets one single-use code; emails are masked here. Students claim the code in the app to join this school and become verified.</div>
{{if .RosterMsg}}<div class="note">{{.RosterMsg}}</div>{{end}}
{{if .RosterErr}}<div class="note" style="border-color:#7f1d1d;color:#fca5a5">{{.RosterErr}}</div>{{end}}
<div class="card">
  <form method="post" action="/school/{{.Admin.SchoolID}}/roster/import">
    <textarea name="csv" rows="6" style="width:100%;background:#0b1220;color:#e5e7eb;border:1px solid #1f2a44;border-radius:10px;padding:10px;font-family:ui-monospace,monospace"
      placeholder="email,major,grad_year,cohort&#10;alice@demo.edu,Information Systems,2027,cohort_2027"></textarea>
    <div style="margin-top:10px;display:flex;gap:10px">
      <button class="btn" type="submit">Import roster</button>
      <a class="btn ghost" href="/school/{{.Admin.SchoolID}}/roster.csv">Export CSV</a>
    </div>
  </form>
</div>
<div class="card"><h2>Invites ({{len .Invites}})</h2>
<table><tr><th>Email (masked)</th><th>Major</th><th>Grad</th><th>Cohort</th><th>Code</th><th>Status</th></tr>
{{range .Invites}}
<tr><td>{{.Email}}</td><td>{{.Major}}</td><td>{{.GradYear}}</td><td>{{.Cohort}}</td><td><code>{{.Code}}</code></td>
<td>{{if eq .Status "claimed"}}<span class="tag ok">claimed</span>{{else}}<span class="tag">issued</span>{{end}}</td></tr>
{{end}}</table></div>
{{end}}

{{define "students"}}
<h1>Students</h1>
<div class="sub">Anonymous rows: major, grad year, verification, last activity, evidence count, readiness flags and risk. Only verified students count toward cohort aggregates. No names, emails or private text.</div>
<form class="row" method="get" style="margin-bottom:14px">
  <select name="risk"><option value="">All students</option><option value="at_risk" {{if eq .RiskFilter "at_risk"}}selected{{end}}>At risk only</option></select>
  <select name="major"><option value="">All majors</option>{{range .Majors}}<option value="{{.}}" {{if eq . $.MajorFilter}}selected{{end}}>{{.}}</option>{{end}}</select>
  <select name="verified"><option value="">All students</option><option value="1" {{if .VerifiedOnly}}selected{{end}}>Verified only</option></select>
  <button class="btn ghost" type="submit">Filter</button>
  <a class="btn ghost" href="/api/school/{{.Admin.SchoolID}}/report.csv">CSV (aggregate)</a>
</form>
<div class="card"><table>
<tr><th>Student</th><th>Major</th><th>Grad</th><th>Verified</th><th>Last active</th><th>Brags</th><th>Resume</th><th>Direction</th><th>Interview</th><th>Risk</th></tr>
{{range .Students}}
<tr><td>{{.AnonID}}</td><td>{{.Major}}</td><td>{{.GradYear}}</td>
<td>{{if .Verified}}<span class="tag ok">yes</span>{{else}}<span class="tag watch">no</span>{{end}}</td><td>{{shortTime .LastActive}}</td><td>{{.BragCount}}</td>
<td>{{.Resume}}</td><td>{{.Direction}}</td><td>{{if .Interview}}yes{{else}}-{{end}}</td>
<td><span class="tag {{.Risk}}">{{.Risk}}</span></td></tr>
{{end}}</table></div>
<div class="note">「Mark for follow-up」 is stored in the school's own CRM notes and never written into the student record.</div>
{{end}}

{{define "reports"}}
<h1>Reports</h1>
<div class="sub">One-page PDF for deans / funders, aggregate CSV, and the metric dictionary behind every number.</div>
<div class="row" style="margin-bottom:16px">
  <a class="btn" href="/api/school/{{.Admin.SchoolID}}/report.pdf">Download one-page PDF</a>
  <a class="btn ghost" href="/api/school/{{.Admin.SchoolID}}/report.csv">Download CSV</a>
</div>
<div class="card"><h2>Metric dictionary</h2>
<table><tr><th>Metric</th><th>Definition</th><th>Formula</th><th>Refresh</th><th>Sample rule</th></tr>
{{range .Metrics}}<tr><td>{{.key}}</td><td>{{.definition}}</td><td>{{.formula}}</td><td>{{.refresh}}</td><td>{{.sample_rule}}</td></tr>{{end}}
</table></div>
<div class="note">Exports contain aggregates only. Student-level PII is never included unless the student explicitly authorises it in a signed data agreement.</div>
{{end}}

{{define "content"}}
<h1>Content</h1>
<div class="sub">School activities, deadlines and local path nodes. Published items appear in the student app immediately.</div>
<div class="card"><h2>Add activity</h2>
<form class="row" method="post" action="/school/{{.Admin.SchoolID}}/content/activity">
  <input name="title" placeholder="Activity title" style="min-width:240px" required>
  <select name="type"><option value="career_fair">career_fair</option><option value="competition">competition</option><option value="workshop">workshop</option><option value="volunteer">volunteer</option><option value="research">research</option></select>
  <input name="deadline" type="date">
  <input name="evidence" placeholder="Evidence to capture (comma separated)" style="min-width:260px">
  <label style="color:var(--mid);font-size:12px"><input type="checkbox" name="publish" value="1"> publish now</label>
  <button class="btn" type="submit">Add</button>
</form></div>
<div class="card"><h2>Activities</h2>
<table><tr><th>Title</th><th>Type</th><th>Deadline</th><th>Status</th><th>Evidence to capture</th></tr>
{{range .Activities}}<tr><td>{{.Title}}</td><td>{{.Type}}</td><td>{{.Deadline}}</td><td><span class="tag {{if eq .Status "published"}}ok{{else}}watch{{end}}">{{.Status}}</span></td><td>{{join .EvidencePrompts " / "}}</td></tr>{{end}}
</table></div>
<div class="card"><h2>School paths</h2>
<form class="row" method="post" action="/school/{{.Admin.SchoolID}}/content/path" style="margin-bottom:10px">
  <input name="major" placeholder="Major" required>
  <input name="direction" placeholder="Direction" required>
  <input name="sample_size" type="number" min="0" placeholder="Sample size" style="width:130px">
  <select name="confidence"><option value="low">low</option><option value="mid">mid</option><option value="high">high</option></select>
  <button class="btn" type="submit">Add path</button>
</form>
<table><tr><th>Major</th><th>Direction</th><th>Title</th><th>Sample</th><th>Source</th><th>Confidence</th></tr>
{{range .Paths}}<tr><td>{{.Major}}</td><td>{{.Direction}}</td><td>{{.Title}}</td><td>{{.SampleSize}}</td><td>{{.Source}}</td><td>{{.Confidence}}</td></tr>{{end}}
</table></div>
{{end}}

{{define "settings"}}
<h1>Settings</h1>
<div class="sub">Branding and visibility. Student private data is never configurable here.</div>
<div class="card"><h2>School</h2>
<table><tr><th>Key</th><th>Value</th></tr>
{{range .SettingRows}}<tr><td>{{.K}}</td><td>{{.V}}</td></tr>{{end}}
</table></div>
<form method="post" action="/school/{{.Admin.SchoolID}}/settings">
<div class="card"><h2>Update</h2>
<div class="row"><input name="brand_color" placeholder="#3d8bfd" value="{{.BrandColor}}"><input name="term" placeholder="Fall 2026" value="{{.Term}}"><button class="btn" type="submit">Save</button></div>
</div></form>
<div class="note">Data ownership: students own their detail records. This console only reads aggregates; contracts can terminate without breaking student accounts.</div>
{{end}}
`

var consoleTmpl = template.Must(template.New("console").Funcs(template.FuncMap{
	"pctBar": func(v, max int) int {
		if max <= 0 {
			return 0
		}
		p := v * 100 / max
		if p > 100 {
			p = 100
		}
		return p
	},
	"shortTime": func(s string) string {
		if len(s) >= 10 {
			return s[:10]
		}
		return s
	},
	"join": func(list []string, sep string) string {
		out := ""
		for i, v := range list {
			if i > 0 {
				out += sep
			}
			out += v
		}
		return out
	},
}).Parse(consoleTemplates))
