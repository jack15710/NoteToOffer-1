// admin_shell.go — 统一运营后台外壳（导航 + 仪表盘）。把配置中心/实验/LLM/指标/Growth/内容雷达合并到一个入口。
package httpapi

import (
	"fmt"
	"html"
	"net/http"
	"strings"
)

// 最终一级导航（v9.15.2 唯一口径）：只允许 6 个一级域。
type finalNavItem struct{ Key, Label, Href string }

var finalTopNav = []finalNavItem{
	{"overview", "总览", "/admin/os/overview"},
	{"ops", "运营", "/admin/content"},
	{"product", "产品", "/admin/product/skus"},
	{"platform", "平台", "/admin/platform/ai"},
	{"data", "数据", "/admin/data"},
	{"system", "系统", "/admin/system/team"},
}

var finalSubNav = map[string][]finalNavItem{
	"ops":      {{"content", "内容", "/admin/content"}, {"plans", "运营计划", "/admin/os/plans"}, {"tasks", "任务", "/admin/os/tasks"}},
	"product":  {{"skus", "SKU 与权益", "/admin/product/skus"}, {"config", "配置项审计", "/admin/product/config"}, {"jobs", "岗位发现", "/admin/product/jobs"}, {"journey", "功能开关/灰度", "/admin/product/journey"}, {"student", "学生线", "/admin/product/student"}, {"templates", "模板与资产", "/admin/product/templates"}, {"experiments", "实验", "/admin/product/experiments"}},
	"platform": {{"ai", "AI 模型与路由", "/admin/platform/ai"}, {"llmlogs", "LLM 调用", "/admin/os/llm-logs"}, {"interview", "面试参数", "/admin/platform/interview"}, {"prompts", "Prompt", "/admin/platform/prompts"}, {"flow", "产品数据流", "/admin/platform/flow"}, {"channels", "渠道账号", "/admin/platform/channels"}, {"sources", "内容来源", "/admin/platform/sources"}, {"compliance", "合规", "/admin/platform/compliance"}},
	"data":     {{"overview", "总览", "/admin/data"}, {"funnel", "漏斗", "/admin/data?tab=funnel"}, {"feature", "功能", "/admin/data?tab=feature"}, {"retention", "留存", "/admin/data?tab=retention"}, {"revenue", "收入", "/admin/data?tab=revenue"}, {"cost", "成本", "/admin/data?tab=cost"}, {"content", "内容效果", "/admin/data?tab=content"}},
	"system":   {{"team", "团队与权限", "/admin/system/team"}, {"releases", "发布与审计", "/admin/system/releases"}, {"tenants", "环境与租户", "/admin/system/tenants"}, {"archive", "旧后台归档", "/admin/system/archive"}},
}

// finalSectionOf 旧页面 key → 6 段之一（旧导航高亮兼容）。
func finalSectionOf(active string) string {
	switch active {
	case "overview", "adminhome":
		return "overview"
	case "content", "plans", "tasks":
		return "ops"
	case "skus", "config", "jobs", "journey", "student", "templates", "experiments", "product":
		return "product"
	case "ai", "llmlogs", "interview", "prompts", "flow", "channels", "sources", "compliance", "platform", "workflow", "models", "growthaccounts", "settings":
		return "platform"
	case "data", "metrics":
		return "data"
	case "team", "releases", "tenants", "archive", "system", "legacy":
		return "system"
	}
	return ""
}

func finalTopNavHTML(active string) string {
	sec := finalSectionOf(active)
	var b strings.Builder
	b.WriteString(`<nav class="pp-nav pp-topnav">`)
	for _, it := range finalTopNav {
		cls := "pp-nav-item"
		if it.Key == sec {
			cls += " on"
		}
		fmt.Fprintf(&b, `<a class="%s" href="%s">%s</a>`, cls, it.Href, it.Label)
	}
	b.WriteString(`</nav>`)
	if subs := finalSubNav[sec]; len(subs) > 0 {
		b.WriteString(`<div class="pp-subnav">`)
		for _, it := range subs {
			cls := "pp-subnav-item"
			if it.Key == active || (active == "ai" && it.Key == "ai") || (sec == "data" && it.Key == "overview" && (active == "data" || active == "overview")) {
				cls += " on"
			}
			fmt.Fprintf(&b, `<a class="%s" href="%s">%s</a>`, cls, it.Href, it.Label)
		}
		b.WriteString(`</div>`)
	}
	return b.String()
}

// 兼容旧调用点：adminNav(active) 现在返回 6 段一级 + 子导航。
func adminNav(active string) string { return finalTopNavHTML(active) }

const adminCSS = `<style>
:root{--bg:#F5F7FB;--card:#FFFFFF;--card-2:#F8FAFC;--line:#E2E8F0;--hi:#0F172A;--mid:#64748B;--low:#64748B;--accent:#2563EB;--accent-soft:#EFF6FF;--accent-dark:#1D4ED8;--ok:#16A34A;--ok-soft:#DCFCE7;--warn:#D97706;--warn-soft:#FEF3C7;--danger:#DC2626;--danger-soft:#FEE2E2;--shadow:0 1px 3px rgba(15,23,42,.07),0 10px 24px rgba(15,23,42,.05)}
*{box-sizing:border-box}
body{background:var(--bg);color:var(--hi);font:14px/1.55 -apple-system,system-ui,"PingFang SC",sans-serif;margin:0}
a{color:var(--accent);text-decoration:none}a:hover{text-decoration:underline}
.pp-nav{position:sticky;top:0;z-index:9;display:flex;flex-wrap:wrap;gap:6px;padding:10px 18px;background:rgba(255,255,255,.94);backdrop-filter:blur(8px);border-bottom:1px solid var(--line);box-shadow:0 1px 2px rgba(15,23,42,.04)}
.pp-nav-item{padding:6px 10px;border-radius:8px;color:var(--mid);font-size:13px}
.pp-nav-item:hover{background:#F1F5F9;color:var(--hi)}
.pp-nav-item.on{background:var(--accent);color:#fff}
.pp-subnav{position:sticky;top:44px;z-index:8;display:flex;flex-wrap:wrap;gap:4px;padding:8px 18px;background:#fff;border-bottom:1px solid var(--line)}
.pp-subnav-item{padding:5px 10px;border-radius:8px;color:var(--mid);font-size:12.5px}
.pp-subnav-item:hover{background:#F8FAFC;color:var(--hi)}
.pp-subnav-item.on{background:var(--accent-soft);color:var(--accent-dark);font-weight:600}
.pp-wrap{max-width:1180px;margin:0 auto;padding:22px 18px 60px}
.pp-title{font-size:24px;font-weight:700;margin:6px 0 4px;letter-spacing:-.01em}
.pp-sub{color:#475569;margin-bottom:18px}
.pp-grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(300px,1fr));gap:14px}
.pp-card{background:#fff;border:1px solid var(--line);border-radius:14px;padding:16px;box-shadow:var(--shadow)}
.pp-card h3{margin:0 0 6px;font-size:16px;color:var(--hi)}
.pp-muted{color:var(--mid);font-size:13px}
.card{background:#fff;border:1px solid var(--line);border-radius:14px;padding:16px;box-shadow:var(--shadow);margin-bottom:14px}
.card h3{margin:0 0 6px;font-size:16px;color:var(--hi)}
.row{display:flex;gap:10px;flex-wrap:wrap;align-items:center;margin-bottom:10px}
.muted{color:var(--mid);font-size:13px}
.small{color:var(--mid);font-size:12px}
.pp-badge{display:inline-block;padding:2px 8px;border-radius:999px;background:#F1F5F9;color:#475569;border:1px solid var(--line);font-size:12px;margin-right:6px}
.pp-badge.risk-high{background:#FEE2E2;color:#991B1B;border-color:#FECACA}
.pp-badge.risk-mid{background:#FEF3C7;color:#92400E;border-color:#FDE68A}
.pp-badge.ok{background:#DCFCE7;color:#166534;border-color:#BBF7D0}
.pp-badge.low{background:#F1F5F9;color:#475569;border-color:var(--line)}
.pp-badge.warn{background:#FEF3C7;color:#92400E;border-color:#FDE68A}
.pp-badge.risk-mid{background:#FEF3C7;color:#B45309;border-color:#FDE68A}
.pp-success{background:#F0FDF4;border:1px solid #BBF7D0;color:#166534;border-radius:8px;padding:8px 10px;font-size:13px}
.switch-card{border:1px solid var(--line);border-radius:10px;padding:12px;margin:10px 0;background:#fff}
.switch-head{display:flex;justify-content:space-between;gap:10px;align-items:flex-start;flex-wrap:wrap;margin-bottom:4px}
.switch-form{display:flex;gap:8px;align-items:center;flex-wrap:wrap;margin-top:8px;padding-top:8px;border-top:1px solid var(--line)}
.switch-confirm{display:flex;align-items:center;gap:5px;font-size:12px}
.f-life.f-override{background:#FEF3C7;color:#92400E;border-color:#FDE68A}
.model-list{display:flex;flex-direction:column;gap:14px}
.model-card{background:#fff;border:1px solid var(--line);border-radius:14px;padding:16px;box-shadow:var(--shadow)}
.model-head{display:flex;justify-content:space-between;gap:12px;align-items:flex-start;flex-wrap:wrap;margin-bottom:12px}
.model-name{font-size:16px;font-weight:700;color:var(--hi)}
.model-meta{font-size:12px;color:#475569;text-align:right}
.model-grid{display:grid;grid-template-columns:repeat(12,minmax(0,1fr));gap:12px}
.model-group{grid-column:1/-1;min-width:0;margin:0;border:1px solid var(--line);border-radius:10px;padding:10px 12px 12px}
.model-group legend{font-size:12px;font-weight:700;color:#2563EB;padding:0 5px}
.model-fields{display:grid;grid-template-columns:repeat(auto-fit,minmax(190px,1fr));gap:10px;min-width:0}
.model-fields label{display:flex;flex-direction:column;gap:4px;min-width:0;font-size:12px;color:#475569}
.model-fields label .pp-input,.model-fields label select{width:100%;min-width:0}
.model-fields label.wide{grid-column:1/-1}
.model-hint{font-size:11px;color:#64748B;line-height:1.35;word-break:break-word}
.model-cost{font-size:15px;font-weight:700;color:#0F172A}
.model-clear{flex-direction:row!important;align-items:center;gap:8px!important;padding-top:20px;color:#475569!important}
.model-actions{display:flex;align-items:center;gap:10px;flex-wrap:wrap;margin-top:14px;padding-top:12px;border-top:1px solid var(--line)}
.pp-probe-backdrop{display:none;position:fixed;inset:0;background:rgba(15,23,42,.38);z-index:10020;padding:5vh 3vw}
.pp-probe-panel{max-width:920px;margin:0 auto;background:#fff;border:1px solid #E2E8F0;border-radius:16px;box-shadow:0 24px 60px rgba(15,23,42,.22);max-height:90vh;display:flex;flex-direction:column;overflow:hidden}
.pp-probe-head{display:flex;justify-content:space-between;align-items:center;padding:14px 16px;border-bottom:1px solid #E2E8F0}
.pp-probe-body{padding:14px 16px;overflow:auto}
.pp-probe-meta{display:grid;grid-template-columns:repeat(auto-fit,minmax(180px,1fr));gap:8px;margin-bottom:10px;padding:10px;background:#F8FAFC;border:1px solid #E2E8F0;border-radius:10px;font-size:12px}
.pp-probe-meta b{display:block;color:#475569;font-weight:600}
.pp-probe-result{white-space:pre-wrap;max-height:300px;overflow:auto;background:#0F172A;color:#E2E8F0;border-radius:10px;padding:10px;font:12px/1.5 ui-monospace,Menlo,monospace;margin-top:10px}
.pp-probe-status{font-size:13px;font-weight:600;margin:8px 0}
@media(min-width:1200px){.model-basic{grid-column:span 7}.model-auth{grid-column:span 5}.model-params{grid-column:span 7}.model-state{grid-column:span 5}}
.table-scroll{overflow-x:auto}
.config-table{table-layout:auto;min-width:1100px}
.config-table th:nth-child(1){width:260px}
.config-table th:nth-child(2){width:70px}
.config-table th:nth-child(3){width:110px}
.config-table th:nth-child(4){width:80px}
.config-table th:nth-child(5){width:110px}
.config-table th:nth-child(6){width:240px}
.config-table th:nth-child(7){width:80px}
.config-table th:nth-child(8){width:150px}
.config-table form{flex-wrap:wrap!important}
.prompt-slot{border:1px solid var(--line);border-radius:10px;padding:12px;margin:10px 0;background:#fff}
.prompt-slot-head{display:flex;flex-direction:column;gap:4px;min-width:0}
.prompt-id{font-size:14px;font-weight:700;color:#1D4ED8}
.prompt-purpose{font-size:14px;font-weight:600;color:var(--hi);line-height:1.5}
.prompt-meta{font-size:12px;color:#475569;line-height:1.55;word-break:break-word}
.prompt-warn{margin-top:8px;background:#FFFBEB;border-left:3px solid #D97706;border-radius:6px;padding:8px 10px;color:#92400E;font-size:12px;line-height:1.5}
.prompt-edit{margin-top:8px}
.prompt-edit summary{cursor:pointer;color:#2563EB;font-size:13px;font-weight:600}
.prompt-form{margin-top:8px}
.prompt-body{width:100%;min-height:240px;font:12px/1.55 ui-monospace,Menlo,Consolas,monospace;white-space:pre-wrap;overflow:auto}
.prompt-form-row{display:flex;gap:8px;align-items:center;flex-wrap:wrap;margin-top:8px}
.prompt-row{display:flex;gap:12px;align-items:flex-start;justify-content:space-between;border:1px solid var(--line);border-radius:10px;padding:10px 12px;margin:8px 0;background:#fff}
.prompt-row-main{display:flex;flex-direction:column;gap:3px;min-width:0}
.prompt-row-action{flex:0 0 auto}
@media(max-width:700px){.prompt-row{flex-direction:column}.prompt-row-action{width:100%}}
.sku-list{display:flex;flex-direction:column;gap:12px;margin-top:10px}
.sku-card{border:1px solid var(--line);border-radius:12px;padding:12px;background:#fff}
.sku-card.archived{background:#F8FAFC;opacity:.85}
.sku-head{display:flex;flex-direction:column;gap:3px;margin-bottom:8px}
.sku-head .prompt-id{font-size:14px}
.sku-form{margin:6px 0}
.sku-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(150px,1fr));gap:8px}
.sku-grid label{display:flex;flex-direction:column;gap:3px;font-size:12px;color:#475569;min-width:0}
.sku-grid label .pp-input,.sku-grid label select{width:100%;min-width:0}
.sku-grid label.sku-wide{grid-column:1/-1}
.sku-actions{display:flex;gap:8px;align-items:center;flex-wrap:wrap;margin-top:6px}
.pp-btn{display:inline-block;background:var(--accent);color:#fff;border:1px solid var(--accent);border-radius:9px;padding:8px 12px;cursor:pointer;font-size:13px;font-weight:600}
.pp-btn:hover{background:var(--accent-dark);border-color:var(--accent-dark)}
.pp-btn.ghost{background:#fff;color:var(--hi);border:1px solid #CBD5E1;font-weight:500}
.pp-btn.ghost:hover{background:#F8FAFC}
.pp-input,select,textarea{background:#fff;color:var(--hi);border:1px solid #CBD5E1;border-radius:9px;padding:8px;font-size:13px}
.pp-input:focus,select:focus,textarea:focus{outline:none;border-color:var(--accent);box-shadow:0 0 0 3px rgba(37,99,235,.14)}
table{width:100%;border-collapse:collapse;background:#fff;table-layout:fixed}th,td{text-align:left;padding:8px 6px;border-bottom:1px solid var(--line);font-size:13px;word-break:break-word;overflow-wrap:anywhere}
th{color:var(--mid);font-weight:600;background:#F8FAFC}
tr:hover td{background:#F8FAFC}
pre{white-space:pre-wrap;background:#F8FAFC;color:var(--hi);border:1px solid var(--line);border-radius:10px;padding:10px;font-size:12.5px}
code{background:#F1F5F9;color:#334155;border-radius:4px;padding:1px 4px;font-size:.92em}
hr{border:0;border-top:1px solid var(--line)}
</style>`

// adminAjax 后台表单 AJAX 拦截（v9.15.3）：
// 旧版所有配置表单都是原生 POST → 整页跳转刷新并回到顶部，连续改多项配置体验很差。
// 现在提交改为 fetch，成功后「就地替换 .pp-wrap」并恢复滚动位置（不刷新、不回顶），
// 失败/成功都用右下角 toast 提示；服务端 302 重定向照常跟随（fetch follow）。
const adminAjax = `<div id="ppToast" style="position:fixed;right:18px;bottom:18px;max-width:440px;background:#ECFDF5;color:#065F46;border:1px solid #A7F3D0;padding:10px 14px;border-radius:10px;font-size:13px;box-shadow:0 8px 28px rgba(15,23,42,.16);display:none;z-index:9999;white-space:pre-wrap"></div>
<div id="ppModal" style="display:none;position:fixed;inset:0;background:rgba(15,23,42,.35);z-index:10000;padding:6vh 4vw">
  <div style="max-width:900px;margin:0 auto;background:#fff;border:1px solid #E2E8F0;border-radius:14px;padding:16px;box-shadow:0 20px 50px rgba(15,23,42,.2);max-height:88vh;display:flex;flex-direction:column">
    <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:10px"><b style="color:#0F172A">操作结果</b><button class="pp-btn ghost" onclick="document.getElementById('ppModal').style.display='none'">关闭</button></div>
    <pre id="ppModalText" style="overflow:auto;margin:0;flex:1"></pre>
  </div>
</div>
<div class="pp-probe-backdrop" id="ppProbeBackdrop">
  <div class="pp-probe-panel" role="dialog" aria-modal="true" aria-labelledby="ppProbeTitle">
    <div class="pp-probe-head"><b id="ppProbeTitle">模型试发 / Probe</b><button type="button" class="pp-btn ghost" id="ppProbeClose">关闭</button></div>
    <div class="pp-probe-body">
      <div class="pp-probe-meta" id="ppProbeMeta"></div>
      <label class="pp-muted" style="display:flex;flex-direction:column;gap:6px">试发内容（空内容不会自动补 hello；所见即所发）
        <textarea id="ppProbePrompt" class="pp-input" rows="5" placeholder="输入你要发给这个模型的实际内容…"></textarea>
      </label>
      <div style="display:flex;gap:8px;align-items:center;margin-top:10px;flex-wrap:wrap">
        <button type="button" class="pp-btn" id="ppProbeRun">试发（真实调用）</button>
        <span class="pp-muted" id="ppProbeHint">试发不会保存模型；与保存表单完全独立。</span>
      </div>
      <div class="pp-probe-status" id="ppProbeStatus"></div>
      <pre class="pp-probe-result" id="ppProbeResult" style="display:none"></pre>
    </div>
  </div>
</div>
<script>
(function(){
  var probeId='', probeMeta=null, loading=false;
  function byId(id){ return document.getElementById(id); }
  function showProbe(btn){
    probeId=btn.getAttribute('data-pp-probe')||'';
    probeMeta={name:btn.getAttribute('data-pp-probe-name')||'',provider:btn.getAttribute('data-pp-probe-provider')||'',model:btn.getAttribute('data-pp-probe-model')||'',base:btn.getAttribute('data-pp-probe-base')||''};
    byId('ppProbeMeta').innerHTML='<div><b>模型</b>'+esc0(probeMeta.name)+'</div><div><b>provider / model</b>'+esc0(probeMeta.provider)+' / '+esc0(probeMeta.model)+'</div><div><b>route</b>wf_models:'+esc0(probeId)+'</div><div><b>接入点</b>'+esc0(probeMeta.base||'（条目/供应商默认）')+'</div><div><b>Key 来源</b>试发后由服务端解析并显示（不回显 Key）</div>';
    byId('ppProbeStatus').textContent=''; byId('ppProbeResult').style.display='none'; byId('ppProbePrompt').value='';
    byId('ppProbeBackdrop').style.display='block'; setTimeout(function(){byId('ppProbePrompt').focus();},50);
  }
  function esc0(s){ return String(s==null?'':s).replace(/[&<>"']/g,function(c){return {'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c];}); }
  function closeProbe(){ if(loading) return; byId('ppProbeBackdrop').style.display='none'; }
  document.addEventListener('click',function(e){
    var b=e.target && e.target.closest ? e.target.closest('[data-pp-probe]') : null;
    if(b){ e.preventDefault(); e.stopPropagation(); showProbe(b); }
    if(e.target===byId('ppProbeBackdrop')) closeProbe();
  });
  byId('ppProbeClose').addEventListener('click',closeProbe);
  byId('ppProbeBackdrop').addEventListener('click',function(e){ if(e.target===this) closeProbe(); });
  byId('ppProbeRun').addEventListener('click',function(){
    if(loading) return;
    var prompt=byId('ppProbePrompt').value;
    if(!prompt.trim()){ byId('ppProbeStatus').textContent='请输入试发内容'; return; }
    loading=true; var run=byId('ppProbeRun'); run.disabled=true; run.textContent='调用中…'; byId('ppProbeStatus').textContent='正在请求真实模型…'; byId('ppProbeResult').style.display='none';
    fetch('/admin/platform/ai/models/probe',{method:'POST',credentials:'same-origin',headers:{'Content-Type':'application/json'},body:JSON.stringify({id:probeId,prompt:prompt})})
      .then(function(r){ return r.json().then(function(j){return {ok:r.ok,status:r.status,j:j};}); })
      .then(function(x){
        var j=(x.j&&x.j.data)?x.j.data:(x.j||{}); loading=false; run.disabled=false; run.textContent='试发（真实调用）';
        var meta='模型：'+(j.name||probeMeta.name)+'　provider/model：'+(j.provider||probeMeta.provider)+' / '+(j.model||probeMeta.model)+'　route：'+(j.route||('wf_models:'+probeId))+'　Key 来源：'+(j.key_source_detail||j.key_source||'未知');
        byId('ppProbeMeta').innerHTML='<div><b>模型</b>'+esc0(j.name||probeMeta.name)+'</div><div><b>provider / model</b>'+esc0(j.provider||probeMeta.provider)+' / '+esc0(j.model||probeMeta.model)+'</div><div><b>route</b>'+esc0(j.route||('wf_models:'+probeId))+'</div><div><b>接入点</b>'+esc0(j.base_url||probeMeta.base||'（条目/供应商默认）')+'</div><div><b>Key 来源</b>'+esc0(j.key_source_detail||j.key_source||'未知')+'</div>';
        if(j.ok){
          byId('ppProbeStatus').textContent='✅ 成功 · 延迟 '+(j.latency_ms||0)+' ms · tokens '+(j.tokens_in||0)+' in / '+(j.tokens_out||0)+' out · 成本 ¥'+(Number(j.cost_yuan||0).toFixed(6));
          byId('ppProbeResult').textContent=j.reply||'（模型返回空文本）'; byId('ppProbeResult').style.display='block';
        }else{
          byId('ppProbeStatus').textContent='❌ 失败 · '+(j.error||('HTTP '+x.status));
        }
      }).catch(function(err){ loading=false; run.disabled=false; run.textContent='试发（真实调用）'; byId('ppProbeStatus').textContent='❌ 请求失败：'+err; });
  });
})();
</script>
<script>
(function(){
  function toast(msg, ok){
    // 长结果（试发/模型回复）用弹层展示，短提示用右下 toast
    if(msg && msg.length>320){
      var m=document.getElementById('ppModal'), p=document.getElementById('ppModalText');
      if(m&&p){ p.textContent=msg; m.style.display='block'; return; }
    }
    var t=document.getElementById('ppToast'); if(!t) return;
    t.textContent=msg; t.style.background=ok?'#ECFDF5':'#FEF2F2'; t.style.color=ok?'#065F46':'#991B1B'; t.style.borderColor=ok?'#A7F3D0':'#FECACA';
    t.style.display='block'; clearTimeout(window.__ppToastT);
    window.__ppToastT=setTimeout(function(){ t.style.display='none'; }, 3600);
  }
  function ppPost(action, body, btn, y){
    if(btn){btn.disabled=true;}
    var opts={method:'POST', credentials:'same-origin', redirect:'follow'};
    if(body instanceof FormData){ opts.body=body; }
    else { opts.body=body; opts.headers={'Content-Type':'application/x-www-form-urlencoded;charset=UTF-8'}; }
    fetch(action, opts)
      .then(function(r){ return r.text().then(function(t){ return {ok:r.ok, status:r.status, text:t, url:r.url||location.href}; }); })
      .then(function(x){
        if(btn){btn.disabled=false;}
        if(!x.ok){
          var em='提交失败：HTTP '+x.status;
          try { var j=JSON.parse(x.text); if(j && j.message) em='❌ '+j.message; }
          catch(e){
            // HTML 错误页（后台表单 400 走整页渲染）：抽出 ❌ 开头的可见文案，别只报 HTTP 码
            try {
              var dv=document.createElement('div'); dv.innerHTML=x.text||'';
              var cards=dv.querySelectorAll('.pp-card'), t='';
              for(var i=0;i<cards.length;i++){
                var ct=(cards[i].textContent||'').trim();
                if(ct.indexOf('❌')===0||ct.indexOf('✅')===0){ t=ct.slice(0,200); break; }
              }
              if(!t){ t=(dv.textContent||'').replace(/\s+/g,' ').trim().slice(0,160); }
              if(t){ em +='：'+t; }
            } catch(e2){}
          }
          toast(em, false); return;
        }
        var target=null;
        try{ target=new URL(x.url||location.href, location.href); }catch(e){}
        if(target && target.pathname!==location.pathname){ location.assign(target.href); return; }
        var doc=new DOMParser().parseFromString(x.text,'text/html');
        var fresh=doc.querySelector('.pp-wrap'), cur=document.querySelector('.pp-wrap');
        var msg='已保存（页面不刷新）';
        if(fresh){
          var cards=fresh.querySelectorAll('.pp-card');
          for(var i=0;i<cards.length;i++){
            var t=(cards[i].textContent||'').trim();
            if(t.indexOf('✅')===0||t.indexOf('❌')===0||t.indexOf('⚠️')===0){ msg=t.slice(0,4000); break; }
          }
        }
        if(fresh && cur){ cur.innerHTML=fresh.innerHTML; window.scrollTo(0, y); }
        toast(msg, true);
      })
      .catch(function(err){ if(btn){btn.disabled=false;} toast('提交失败：'+err, false); });
  }
  // 表格行内的具名控件按行收集（foster-parent 的 form 在部分浏览器里不可靠，按钮直接带 action）
  document.addEventListener('click', function(e){
    var btn=e.target && e.target.closest ? e.target.closest('button[data-pp-post]') : null;
    if(!btn) return;
    e.preventDefault();
    var action=btn.getAttribute('data-pp-post'); if(!action) return;
    var tr=btn.closest('tr');
    var body=new URLSearchParams();
    if(tr){
      if(btn.getAttribute('data-pp-only-id')==='1'){
        var hid=tr.querySelector('input[name=id]');
        if(hid){ body.append('id', hid.value); }
      } else {
        tr.querySelectorAll('input,select,textarea').forEach(function(el){
          if(!el.name || el.disabled) return;
          if((el.type==='checkbox'||el.type==='radio') && !el.checked) return;
          body.append(el.name, el.value);
        });
      }
    }
    ppPost(action, body, btn, window.scrollY);
  });
  document.addEventListener('submit', function(e){
    var f=e.target; if(!f || f.tagName!=='FORM') return;
    if(f.getAttribute('data-pp-native')==='1') return;
    var m=(f.getAttribute('method')||'get').toLowerCase(); if(m!=='post') return;
    e.preventDefault();
    var y=window.scrollY, action=f.getAttribute('action')||location.pathname;
    var fd=new FormData(f);
    // 修复历史 markup：表格里的 <form> 被浏览器 foster-parent 出 <tr>，行内 input 不在表单里，
    // 直接提交只会带 hidden id → 服务端 400 / 静默丢字段。这里把同一行内的具名控件补进来（不覆盖已有值）。
    var tr=(e.submitter && e.submitter.closest && e.submitter.closest('tr')) || f.closest('tr');
    if(tr){
      var seen={}; fd.forEach(function(v,k){seen[k]=true;});
      tr.querySelectorAll('input,select,textarea').forEach(function(el){
        if(!el.name || el.disabled || seen[el.name]) return;
        if((el.type==='checkbox'||el.type==='radio') && !el.checked) return;
        fd.append(el.name, el.value); seen[el.name]=true;
      });
    }
    var hasFile=false; f.querySelectorAll('input[type=file]').forEach(function(el){ if(el.files&&el.files.length) hasFile=true; });
    var body;
    if(hasFile){ body=fd; }
    else { body=new URLSearchParams(); fd.forEach(function(v,k){ body.append(k, v); }); }
    ppPost(action, body, f.querySelector('button'), y);
  }, true);
})();
</script>`

func adminShell(active, title, sub, body string) string {
	return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">` +
		`<title>` + html.EscapeString(title) + ` · NotetoOffer 运营后台</title>` + adminCSS + `</head><body>` +
		adminNav(active) + `<div class="pp-wrap"><div class="pp-title">` + html.EscapeString(title) + `</div>` +
		`<div class="pp-sub">` + html.EscapeString(sub) + `</div>` + body + `</div>` + adminAjax + `</body></html>`
}

func (s *Server) writeAdminShell(w http.ResponseWriter, active, title, sub, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(adminShell(active, title, sub, body)))
}

// handleAdminHome v9.15.2：/admin 不再有旧首页，直接 302 到总览。
func (s *Server) handleAdminHome(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/admin/os/overview", http.StatusFound)
}
