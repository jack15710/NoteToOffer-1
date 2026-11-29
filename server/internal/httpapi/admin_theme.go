// admin_theme.go — 运营后台浅色（蓝白）主题覆盖。
//
// 说明：学校 Console 使用 school_console.go 的 consoleCSS，保持原样；
// 运营后台 Admin Console 2.0 在 osTemplates 中追加 adminOSThemeCSS，覆盖为蓝白主题。
// 新的运营后台（admin_final / SKU / 岗位 / Prompt / 工作流）使用 admin_shell.go 的 adminCSS。
package httpapi

const adminOSThemeCSS = `
:root{--bg:#F5F7FB;--card:#FFFFFF;--card2:#F8FAFC;--text:#0F172A;--mid:#64748B;--low:#64748B;--acc:#2563EB;--ok:#16A34A;--warn:#D97706;--risk:#DC2626}
body{background:var(--bg);color:var(--text)}
a{color:var(--acc)}a:hover{text-decoration:underline}
header{background:#fff;border-bottom:1px solid #E2E8F0;box-shadow:0 1px 2px rgba(15,23,42,.04)}
header .school{color:var(--mid)}
nav{background:#fff;border-bottom:1px solid #E2E8F0}
nav a{color:var(--mid)}
nav a:hover{background:#F1F5F9;color:var(--text)}
nav a.on{background:var(--acc);color:#fff}
nav.subnav{background:#fff;border-bottom:1px solid #E2E8F0}
nav.subnav a{color:var(--mid)}
nav.subnav a.on{background:#EFF6FF;color:#1D4ED8;font-weight:600}
main{max-width:1180px;margin:0 auto;padding:22px}
h1{font-size:22px;margin-bottom:4px;letter-spacing:-.01em}
.sub{color:#475569;font-size:12px;margin-bottom:16px}
.grid{gap:12px}
.kpi{background:#fff;border:1px solid #E2E8F0;border-radius:12px;box-shadow:0 1px 3px rgba(15,23,42,.05)}
.kpi .v{color:var(--acc)}.kpi .l,.kpi .d{color:var(--mid)}
.card{background:#fff;border:1px solid #E2E8F0;border-radius:12px;box-shadow:0 1px 3px rgba(15,23,42,.05)}
.card h2{color:var(--mid)}
table{color:var(--text)}
th{color:var(--mid);background:#F8FAFC;border-bottom:1px solid #E2E8F0}
td{border-bottom:1px solid #E2E8F0}
tr:hover td{background:#F8FAFC}
.tag.ok{background:#DCFCE7;color:#166534}
.tag.watch{background:#FEF3C7;color:#92400E}
.tag.at_risk{background:#FEE2E2;color:#991B1B}
.tag.demo{background:#EFF6FF;color:#1D4ED8}
.bar{background:#E2E8F0}.bar i{background:var(--acc)}
.btn{background:var(--acc);border:1px solid var(--acc);color:#fff}
.btn:hover{background:#1D4ED8;border-color:#1D4ED8}
.btn.ghost{background:#fff;color:var(--text);border:1px solid #CBD5E1}
.btn.ghost:hover{background:#F8FAFC}
input,select,textarea{background:#fff;border:1px solid #CBD5E1;color:var(--text)}
input:focus,select:focus,textarea:focus{outline:none;border-color:var(--acc);box-shadow:0 0 0 3px rgba(37,99,235,.14)}
.note{background:#EFF6FF;border-left:3px solid var(--acc);color:#1E40AF}
.login{background:#fff;border:1px solid #E2E8F0;border-radius:14px;box-shadow:0 10px 30px rgba(15,23,42,.08)}
.login p{color:var(--mid)}
.jsonbox{background:#F8FAFC;border:1px solid #E2E8F0;color:#334155}
.small{color:var(--mid)}
.foot{color:#475569}
`
