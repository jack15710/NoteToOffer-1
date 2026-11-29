// admin_page.go — 运营后台页（v3.9）：自包含单文件 HTML，零构建零外链。
//
// 打开 http://127.0.0.1:18080/admin 即可：
//
//	· 运营看板：总览卡 / LLM 成本与缓存命中率 / 语音账本 / 转化漏斗
//	· 工作流编排（v3.9 主视图）：产品数据流泳道（节点=调用大模型的阶段，下拉选模型；
//	  语音节点可选端侧=App 本地零成本）+ 全局默认（未绑定节点自动继承，不从零开始）
//	  + 模型库（预置 GLM-5.3/Flash/豆包/DeepSeek/Qwen+语音，参数价目可编辑可自建）
//	  + 节点内直接改提示词（与提示词工坊同一份数据，双向实时同步）+ 保存为使用版本（成本可排序/可删除）
//	· 行业过审台：AI 日更手动触发 / draft 过审 / 驳回 / 日更审计
//	· 提示词工坊：槽位浏览与 JSON 热更
//	· 试发台：LLM 槽位试发 / ASR 试转写 / TTS 试合成（走完整网关链路与记账）
//	· 使用手册：后台内嵌手把手指引（快速上手/页签地图/六大任务/红线/排障）
//
// 鉴权：页面壳公开，数据接口全部 Bearer admin token（data/admin-token.txt）。
package httpapi

import "net/http"

const adminPageHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>PivotPath 运营后台</title>
<style>
:root{--bg:#F5F7FB;--card:#FFFFFF;--card-hi:#F8FAFC;--text:#0F172A;--mid:#64748B;--low:#64748B;--acc:#2563EB;--acc-soft:#EFF6FF;--green:#16A34A;--yellow:#D97706;--red:#DC2626;--blue:#2563EB}
*{box-sizing:border-box;margin:0;padding:0}
body{background:var(--bg);color:var(--text);font:14px/1.6 -apple-system,"PingFang SC","Microsoft YaHei",sans-serif;padding:18px}
a{color:var(--blue)}
h1{font-size:20px;margin-bottom:4px}
h2{font-size:15px;margin:0 0 10px}
.sub{color:#475569;font-size:12px;margin-bottom:14px}
.bar{display:flex;gap:8px;flex-wrap:wrap;align-items:center;background:var(--card);border-radius:12px;padding:10px 12px;margin-bottom:14px;position:sticky;top:8px;z-index:9;box-shadow:0 4px 18px rgba(15,23,42,.08)}
.bar input[type=password],.bar input[type=text]{background:var(--card-hi);border:1px solid #CBD5E1;color:var(--text);border-radius:8px;padding:7px 10px;font-size:12px;width:240px}
.bar input:focus{outline:1px solid var(--acc)}
.btn{background:var(--acc);color:#fff;border:none;border-radius:8px;padding:7px 13px;font-size:12px;font-weight:700;cursor:pointer}
.btn:hover{filter:brightness(1.1)}
.btn.ghost{background:var(--card-hi);color:var(--mid);font-weight:600}
.btn.mini{padding:4px 9px;font-size:11px}
.btn.g{background:#15803D;color:#FFFFFF}.btn.y{background:#B45309;color:#FFFFFF}.btn.r{background:#DC2626;color:#fff}
.tabs{display:flex;gap:6px;flex-wrap:wrap;margin-bottom:12px}
.tab{background:var(--card);color:var(--mid);border:none;border-radius:9px;padding:8px 14px;font-size:13px;cursor:pointer;font-weight:600}
.tab.on{background:var(--acc);color:#fff}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(168px,1fr));gap:10px;margin-bottom:14px}
.kpi{background:var(--card);border-radius:12px;padding:12px 14px}
.kpi .v{font-size:22px;font-weight:800;color:var(--acc)}
.kpi .l{font-size:11px;color:var(--low);margin-top:2px}
.card{background:var(--card);border-radius:12px;padding:14px;margin-bottom:14px}
table{width:100%;border-collapse:collapse;font-size:12px}
th{color:var(--low);text-align:left;font-weight:600;padding:7px 8px;border-bottom:1px solid #E2E8F0;white-space:nowrap}
td{padding:7px 8px;border-bottom:1px solid #E2E8F0;vertical-align:top}
tr:hover td{background:var(--card-hi)}
.tag{display:inline-block;border-radius:99px;padding:1px 9px;font-size:11px;font-weight:700}
.tag.hiring{background:#DCFCE7;color:#166534}
.tag.layoff{background:#FEE2E2;color:#991B1B}
.tag.draft{background:#FEF3C7;color:#92400E}
.tag.approved{background:#DCFCE7;color:#166534}
.tag.rejected{background:#F1F5F9;color:#475569}
.tag.hidden{background:#F1F5F9;color:#64748B}
.tag.hit{background:var(--acc-soft);color:var(--acc)}
textarea{width:100%;min-height:300px;background:#F8FAFC;color:#0F172A;border:1px solid #CBD5E1;border-radius:10px;padding:12px;font:12px/1.5 ui-monospace,Consolas,monospace}
textarea:focus{outline:1px solid var(--acc)}
.row{display:flex;gap:10px;flex-wrap:wrap;align-items:center;margin-bottom:10px}
.hint{font-size:11px;color:var(--low)}
.spark{height:46px;display:flex;align-items:flex-end;gap:2px}
.spark div{background:linear-gradient(180deg,var(--acc),rgba(37,99,235,.2));border-radius:2px 2px 0 0;min-width:10px;flex:1}
.spark .lb{font-size:9px;color:var(--low);writing-mode:vertical-rl;margin-top:3px}
.muted{color:var(--mid);font-size:12px}
.ok{color:#15803D}.bad{color:#DC2626}
.pill{background:var(--card-hi);border-radius:99px;padding:4px 12px;font-size:12px;color:var(--mid);cursor:pointer}
.pill.on{background:var(--acc-soft);color:var(--acc);font-weight:700}
#toast{position:fixed;right:16px;bottom:16px;background:var(--card-hi);border-left:3px solid var(--acc);border-radius:10px;padding:11px 16px;font-size:13px;display:none;box-shadow:0 6px 24px rgba(15,23,42,.18);max-width:420px}
.two{display:grid;grid-template-columns:1fr 1fr;gap:14px}
@media(max-width:900px){.two{grid-template-columns:1fr}}
select{background:var(--card-hi);color:var(--text);border:1px solid #CBD5E1;border-radius:8px;padding:6px 9px;font-size:12px;max-width:340px}
.card input[type=text],.card input[type=number]{background:var(--card-hi);border:1px solid #CBD5E1;color:var(--text);border-radius:8px;padding:6px 9px;font-size:12px}
.card input:focus,.card select:focus{outline:1px solid var(--acc)}
.node{background:var(--card-hi);border:1px solid #CBD5E1;border-radius:10px;padding:9px 11px;cursor:pointer;min-width:210px;max-width:290px;flex:1}
.node:hover{border-color:var(--acc)}
.node.sel{border-color:var(--acc);background:var(--acc-soft)}
.node.unwired{opacity:.6}
th.sortable{cursor:pointer}th.sortable:hover{color:var(--acc)}
/* ═══ v3.9.2 以节点为核心的流程图 ═══ */
#wfCanvas{position:relative;background:#FFFFFF;border:1px solid #E2E8F0;border-radius:12px;overflow:auto;padding:0}
.wf-lanehead{position:absolute;left:0;width:150px;display:flex;flex-direction:column;justify-content:center;padding:0 12px;border-right:1px dashed #E2E8F0;z-index:2;background:rgba(255,255,255,.96)}
.wf-lanehead b{font-size:13px}
.wf-node{position:absolute;width:172px;background:var(--card-hi);border:1px solid #E2E8F0;border-radius:10px;padding:7px 9px;cursor:grab;user-select:none;font-size:11px;z-index:3;touch-action:none}
.wf-node:hover{border-color:var(--acc)}
.wf-node.sel{border-color:var(--acc);box-shadow:0 0 0 2px var(--acc-soft)}
.wf-node.unwired{opacity:.55;border-style:dashed}
.wf-node.drag{cursor:grabbing;box-shadow:0 8px 22px rgba(15,23,42,.18)}
.wf-node .nn{font-weight:800;font-size:12px;display:flex;gap:5px;align-items:center;flex-wrap:wrap}
.wf-node .stg{font-size:9px;color:var(--low);margin:3px 0 2px;line-height:1.4}
.wf-node select{width:100%;margin:3px 0 2px;font-size:10px;padding:3px 5px;max-width:none}
.wf-node .eff{font-size:9px;color:var(--low);line-height:1.5}
.wf-inchip{position:absolute;font-size:9px;color:var(--low);background:#F8FAFC;border:1px dashed #CBD5E1;border-radius:8px;padding:3px 8px;z-index:2;white-space:nowrap}
#wfSvg{position:absolute;left:0;top:0;z-index:1;pointer-events:none}
.wf-edge{stroke:#2563EB;stroke-width:1.7;fill:none;marker-end:url(#wfArrow)}
.wf-edge.loop{stroke:#2563EB}
.wf-edge.flow{stroke-dasharray:7 5;animation:wfflow 1.1s linear infinite}
@keyframes wfflow{to{stroke-dashoffset:-12}}
#wfDrawer{position:fixed;right:-460px;top:0;bottom:0;width:450px;max-width:94vw;background:#FFFFFF;border-left:2px solid var(--acc);z-index:99;overflow-y:auto;padding:16px 18px;box-shadow:-8px 0 30px rgba(15,23,42,.18);transition:right .18s ease}
#wfDrawer.on{right:0}
.wf-kv{font-size:11px;margin:5px 0;line-height:1.7}
.wf-kv b{color:var(--acc)}
.wf-io{background:var(--card);border-radius:8px;padding:8px 10px;margin:4px 0;font-size:11px;line-height:1.8}
.wf-io .t{color:var(--low);font-size:10px;margin-bottom:2px}
.wf-call{font-family:ui-monospace,Consolas,monospace;font-size:10px;color:var(--green);background:#F8FAFC;border-radius:8px;padding:6px 9px;margin:4px 0;word-break:break-all}
.wf-tool{display:flex;gap:8px;align-items:center;flex-wrap:wrap;margin:6px 0}
.card,.kpi,.bar{background:#fff;border:1px solid var(--line);box-shadow:0 1px 3px rgba(15,23,42,.06)}
.bar{box-shadow:0 4px 16px rgba(15,23,42,.08)}
.tab{border:1px solid var(--line)}
.btn.g{background:#15803D;color:#fff}.btn.y{background:#B45309;color:#fff}.btn.r{background:#DC2626;color:#fff}
.wf-call{color:#166534}
#toast{background:#fff;color:var(--text)}
</style>
</head>
<body>
<h1>PivotPath 运营后台 <span class="muted" id="ver"></span></h1>
<div class="sub">工作流模型编排（数据流节点选模型 · 语音云端/端侧切换）· 模型库 · 版本与成本核算 · 行业动态过审 · 提示词工坊——全部实时热更，改完即生效，无需重启</div>
<div class="bar">
  <input type="password" id="tok" placeholder="粘贴 admin token（data/admin-token.txt）">
  <button class="btn" onclick="saveTok()">连接</button>
  <span id="conn" class="muted">未连接</span>
  <span style="flex:1"></span>
  <span class="hint">token 仅存本机 localStorage</span>
</div>
<div class="tabs">
  <button class="tab on" data-t="ops">运营看板</button>
  <button class="tab" data-t="workflow">工作流编排</button>
  <button class="tab" data-t="traces">数据动线</button>
  <button class="tab" data-t="industry">行业过审台</button>
  <button class="tab" data-t="prompts">提示词工坊</button>
  <button class="tab" data-t="lab">试发台</button>
  <button class="tab" data-t="promptlab">提示词优化</button>
  <button class="tab" data-t="manual">📖 使用手册</button>
</div>

<div id="p-ops"></div>
<div id="p-workflow" style="display:none"></div>
<div id="p-traces" style="display:none"></div>
<div id="p-industry" style="display:none"></div>
<div id="p-prompts" style="display:none"></div>
<div id="p-lab" style="display:none"></div>
<div id="p-promptlab" style="display:none"></div>
<div id="p-manual" style="display:none">

<div class="card" style="border-left:3px solid var(--blue)">
<h2>快速上手：三步进入后台</h2>
<table>
<tr><td style="white-space:nowrap"><b>第 1 步 · 启动服务</b></td><td>终端进入解压目录运行 <b>./run.sh</b>，看到「✅ PivotPath 服务已就绪」面板即成功（默认地址 <b>http://127.0.0.1:18080</b>；换端口 <b>./run.sh 18081</b>；停止 <b>./stop.sh</b> 或 Ctrl-C）</td></tr>
<tr><td><b>第 2 步 · 取 admin token</b></td><td>打开 <b>data/admin-token.txt</b> 复制整行（首启自动生成，重启不变；也可用环境变量 <b>PIVOTPATH_ADMIN_TOKEN</b> 覆盖）。启动面板里也会直接打印</td></tr>
<tr><td><b>第 3 步 · 连接后台</b></td><td>浏览器打开 <b>http://127.0.0.1:18080/admin</b>，token 粘贴到顶部输入框 → 点「连接」→ 右侧显示 <span class="ok">已连接</span> 与版本号即成功（token 只存本机 localStorage，不会上传）。显示「token 无效」=粘错了，重新复制一次</td></tr>
</table>
<div class="hint" style="margin-top:6px">v3.9.13 起无默认模型降级：<b>必须先在模型库配好接入点+Key，并在工作流绑定模型</b>，业务调用才会发生；未配置的节点一律直接报错（红线卡见排查路径）</div>
</div>

<div class="card">
<h2>八个页签各自干什么（先看这张地图）</h2>
<table>
<tr><th>页签</th><th>用途一句话</th><th>最常用动作</th></tr>
<tr><td><b>运营看板</b></td><td>经营总览：用户/漏斗/营收/LLM 与语音成本/每场成本/供应商能力矩阵；LLM 失败时顶部出红条</td><td>每日开盘巡检：先看红条再看「今日 LLM 成本」</td></tr>
<tr><td><b>工作流编排</b></td><td><b>以流程节点为核心的主视图</b>：产品数据流流程图（简历线/面试线/运营线/全局/资产区，箭头=数据流向，蓝色回环=评估→出题循环）；每个节点卡片上直接选模型，点节点开右侧抽屉看<b>阶段说明/输入数据/产出/源码调用点</b>并改提示词；语音节点可选「端侧」=App 本地零成本；模型库降为下方参考区，内有 <b>🔌 快速接入（三参数：接入点·模型名·Key，预填智谱演示格式，放个 Key 即用；接入完成自动试发验证）</b>；v3.9.11 起 <b>Key 粒度=模型条目</b>（同一供应商多个 Key 各条目各配各的，点「编辑」直接改接入点/模型名/Key）</td><td>先设「全局默认」一次配齐 → 「⚡ 试发」验证通不通 → 流程图里对个别节点单独覆盖；固化与解除固化随时可切不锁死；配好点「💾 保存为使用版本」</td></tr>
<tr><td><b>数据动线</b></td><td><b>运行态证据页</b>（与工作流编排互补不重复）：图谱（业务→阶段→槽位→实测调用点 file:line）+ 动线步骤树 + L3 提示词拼装预览——改配置去工作流编排，看实际调用/耗时/失败来本页</td><td>查「这次调用大模型发生在哪行代码」：点动线「步骤树」</td></tr>
<tr><td><b>行业过审台</b></td><td>行业动态 AI 日更手动触发 + 草稿过审/驳回/隐藏 + 日更审计</td><td>每天点一次「▶ 立即触发 AI 日更」再逐条过审</td></tr>
<tr><td><b>提示词工坊</b></td><td><b>全部提示词的唯一数据源（与工作流节点内编辑同一份——任一处保存即热更，不存在两份副本）</b>：本页保留常用<b>业务槽位</b>（S14 补题/S22 分轮评估/S25 行业摘编）+ <b>解析修复</b>（REPAIR / REPAIR_EN / REPAIR_ZH；JSON 解析失败自动修复指令，llm 修复二发实时取用）。其余方向/学生/多语言/退役槽位请到 <a href="/admin/platform/prompts" target="_blank">/admin/platform/prompts</a> 按产品线查看；本页不再硬编码退役槽位。</td><td>点槽位 pill → 改 JSON → 「保存并热更」</td></tr>
<tr><td><b>提示词优化</b></td><td><b>v3.12.0 新增：GPT 优化流水线</b>——槽位选择（含 L1 纪律片段逐键）→ ⚡一键优化（产草稿永不直接生效）→ 左右对照/人工编辑 → 🤖 AI 评估（五维分 + ACCEPT/REVISE/REJECT，程序复算为最终口径）→ ✅ 采纳才落盘热更（程序硬闸：占位符守恒/结构守恒/version+1，不靠 GPT 自觉）；元提示词（优化/评估两条）后台可编辑可热更</td><td>想改某槽位但怕改坏：在这里优化+评估，闸门全过再采纳</td></tr>
<tr><td><b>试发台</b></td><td><b>🔌 连通性试发</b>：发一句话验证「我配的 Key 到底通不通」（真实调用接入点、报告路由与密钥来源；内容由你定——默认空，系统不代写）+ LLM 槽位试发 / ASR 试转写 / TTS 试合成（走完整网关链路并记账，不混入业务成本；ASR/TTS 可指定条目）</td><td>配完 Key 到试发台发一句自己写的；改完提示词再槽位试发验证输出结构</td></tr>
<tr><td><b>📖 使用手册</b></td><td>本页：手把手操作指引</td><td>—</td></tr>
</table>
</div>

<div class="card">
<h2>六大高频任务 · 手把手</h2>
<table>
<tr><th style="width:130px">任务</th><th>操作步骤（点哪里 → 看什么）</th></tr>
<tr><td><b>① 接入真实大模型 / 换模型</b></td><td><b>我有一个 Key，三步接通</b>：「工作流编排」→ ⑤ 模型库参考 → <b>🔌 快速接入</b>：三参数（接入点·模型名·Key）已预填智谱演示格式，粘上 Key 点「⚡ 一键接入」＝建条目（<b>Key 存在条目上</b>）+设为全局默认+接入后到<b>试发台</b>发一句自己写的内容验证，通没通当场看到。已有条目改 Key/接入点/模型名：模型表点「编辑」（每个模型单独一套接入参数）。切换默认：「① 全局默认」LLM 下拉选目标条目→「保存默认」→「⚡ 试发」再验一次。个别节点想用别的 → 流程图<b>节点卡片上的下拉</b>选（立即热更生效）。语音节点选「端侧」= App 本地零成本。切换前看「③ 每场成本测算」比价</td></tr>
<tr><td><b>② 看节点详情 / 热更提示词</b></td><td>流程图上<b>点节点卡片</b>（勿拖动）→ 右侧抽屉：<b>阶段说明</b>（第几次调用大模型/发生在哪）·<b>输入数据</b>（如 S11=简历原文+意向+JD）·<b>产出</b>·<b>源码调用点</b>（文件·函数）·模型绑定 ·<b>📝 提示词分段编辑</b>（与提示词工坊同一份数据，两边改实时同步）。验证：「数据动线」图谱行点「L3 预览」看拼装全文；「试发台」填 vars 试发。改坏了？版本表可回滚（全程审计见 data/ 下 admin_audit）</td></tr>
<tr><td><b>③ 存方案 / 切形态 / 删除记录</b></td><td>「工作流编排」→ 流程图各节点配好 → 方案名填如「全端侧零成本形态」→「💾 保存为使用版本」＝具名快照（永不自动删，可手动删）。切换形态：版本表目标行「启用此版本」＝配置整体回到快照时刻（模型库+工作流+价目一起切）；不要的记录点「删除」（启用中不可删，删除进审计）</td></tr>
<tr><td><b>④ 排查 LLM 失败</b></td><td>看红条（运营看板/数据动线顶部，失败&gt;0 才显示）→「数据动线」→「最近数据动线」找失败行点「步骤树」→ 红字步骤即故障点（含 函数/file:line/错误原文）。调用原文与 curl 复现在 <b>data/llm_logs/日期/</b>（KEY 已脱敏），解析被拒原文在 data/parse-fails/</td></tr>
<tr><td><b>⑤ 核对每场成本</b></td><td>测算（不用跑量）：「工作流编排」→「③ 每场成本测算」即当前配置比价；版本表面试/深挖/冲刺列头可点<b>排序</b>，行尾「测算明细」看逐槽位 token 结构×单价。实测：「运营看板」→「每场成本」表。口径：每场=（LLM+云语音）/场次；端侧语音=0 元</td></tr>
<tr><td><b>⑥ 行业日更与过审</b></td><td>「行业过审台」→「▶ 立即触发 AI 日更」→ 表格出现新 draft → 逐条「过审」（下发首页轮播）/「驳回」/「隐藏」。<b>红线：无信源条目不得过审</b>（编造一条裁员＝信任崩塌）。每日 08:00 也会自动跑，runs 表全程审计</td></tr>
<tr><td><b>⑦ 调钱途档位标尺</b></td><td>「工作流编排」→ 底部「高级模式」server.json 编辑区 <b>salary</b> 块（P1-P5：band/label/range/min_ability）→ 改锚点 → 保存即全产品钱途标尺即刻切换（App 首页实力分下方、简历页评分卡、成长重验卡同步）。档位由能力分确定性换算（模型不拍数字）：改 min_ability＝改升档门槛，改 range＝改区间展示；预期效果可先在「试发台」S11 看方向卡的 salary_estimate 是否跟新口径一致</td></tr>
</table>
</div>

<div class="two">
<div class="card">
<h2>安全与红线（务必背下）</h2>
<table>
<tr><td>🔐</td><td>admin token 等同后台钥匙：只走 HTTPS/本机使用，不进聊天工具/截图外发；泄露则换 PIVOTPATH_ADMIN_TOKEN 重启</td></tr>
<tr><td>🚫</td><td>密钥明红线：api_key 写进 server.json 会明文落盘——生产一律走环境变量（ARK_API_KEY / ZHIPU_API_KEY / DASHSCOPE_API_KEY / DEEPSEEK_API_KEY / TENCENT_* / AZURE_SPEECH_KEY / BYTEDANCE_TTS_TOKEN）</td></tr>
<tr><td>📦</td><td>下发区红线：public.json 只允许 flow/copy 顶层键，驻留区键（密钥/配额）永不下发 App</td></tr>
<tr><td>📰</td><td>信源红线：行业条目无真实信源不得过审；App 内不跳外链</td></tr>
<tr><td>🧾</td><td>全程留痕：每次写操作进 admin_audit（前后值可查）；每次 LLM 调用进 llm_calls + llm_logs</td></tr>
</table>
</div>
<div class="card">
<h2>常见问题排查</h2>
<table>
<tr><th>现象</th><th>原因与解法</th></tr>
<tr><td>「token 无效」</td><td>token 粘错/带空格；重新复制 data/admin-token.txt 整行。仍是→服务用了 PIVOTPATH_ADMIN_TOKEN 启动，用那个值</td></tr>
<tr><td>页面打开空白/拒绝连接</td><td>服务没起（./run.sh）或端口不是 18080：看启动面板地址；被占用则 ./run.sh 18081</td></tr>
<tr><td>保存配置报「重载校验失败已回滚」</td><td>JSON 结构不合法（如删了 model 节/schema_version 不是 server_v3）——这是保护机制，旧配置仍在生效，改好再存</td></tr>
<tr><td>动线/账本是空的</td><td>正常：还没有业务量。跑一次深挖/面试/试发即形成（带归因的调用自动开账）</td></tr>
<tr><td>改了提示词设生效？</td><td>保存即热更（无需重启）；不确定就去「数据动线」→ 图谱行「L3 预览」看当前拼装全文</td></tr>
<tr><td>红条一直不消</td><td>按任务④定位；v3.9.13 失败不回退——密钥未配/额度用尽就是真实失败，修好配置红条自消</td></tr>
<tr><td><b>配了 Key 但「不起作用」？</td><td>三步定位：① 点「⚡ 试发」跳试发台（输入你自己的内容）——密钥来源列会告诉你是 entry（条目 Key）/provider（供应商级）/none（没配上）；② 401/403=Key 无效或额度用尽；③ 手机端没反应＝节点未绑定模型（调用被硬报错拒绝）——到工作流编排把该节点绑到真实条目</td></tr>
</table>
</div>
</div>

<div class="hint" style="margin:4px 0 18px">📖 交付包内有配图完整版：《运营后台-手把手使用说明书.docx》（含每个页签截图与 API 速查表）；启动/App 侧另有《README-手把手启动教程》《iOS-零基础手把手教程》</div>

</div>
<div id="wfDrawer"></div>
<div id="toast"></div>

<script>
let TOK=localStorage.getItem('pp_admin_tok')||'';
const $=s=>document.querySelector(s), $$=s=>document.querySelectorAll(s);
let CFG=null, PROMPTS=null;

function toast(msg,ok=true){const t=$('#toast');t.textContent=msg;t.style.display='block';t.style.borderLeftColor=ok?'var(--green)':'var(--red)';setTimeout(()=>t.style.display='none',3800)}
function saveTok(){TOK=$('#tok').value.trim();localStorage.setItem('pp_admin_tok',TOK);loadAll()}
function H(){return{'Authorization':'Bearer '+TOK,'Content-Type':'application/json'}}
async function api(method,path,body){
  const r=await fetch(path,{method,headers:H(),body:body?JSON.stringify(body):undefined});
  let d={};try{d=await r.json()}catch(e){}
  if(!r.ok||d.ok===false){const em=d.error_msg||d.message||('HTTP '+r.status);toast('❌ '+em,false);throw new Error(em)}
  return d.data!==undefined?d.data:d;
}

/* tabs */
$$('.tab').forEach(b=>b.onclick=()=>{
  $$('.tab').forEach(x=>x.classList.remove('on'));b.classList.add('on');
  ['ops','workflow','traces','industry','prompts','lab','promptlab','manual'].forEach(p=>$('#p-'+p).style.display=p===b.dataset.t?'':'none');
  if(b.dataset.t==='workflow'){location.href='/admin/os/workflow';return}  // v9.6.1：旧图停用，跳新数据流图（旧渲染代码保留不接线）
  if(b.dataset.t==='industry')loadIndustry();
  if(b.dataset.t==='prompts')loadPrompts();
  if(b.dataset.t==='lab')loadLab();
  if(b.dataset.t==='traces')loadTraces();
  if(b.dataset.t==='promptlab')loadPromptlab();
});

async function loadAll(){
  if(!TOK){$('#conn').textContent='未连接';return}
  $('#conn').innerHTML='<span class="ok">已连接</span>';
  try{const v=await api('GET','/api/version');$('#ver').textContent='· '+v.version}catch(e){$('#conn').innerHTML='<span class="bad">token 无效</span>';return}
  loadOps();
}
async function loadOps(){
  const [ov,fun,llm,voice,caps,cost,errs]=await Promise.all([
    api('GET','/api/admin/ops/overview'),api('GET','/api/admin/ops/funnel'),
    api('GET','/api/admin/ops/llm?days=14'),api('GET','/api/admin/ops/voice?days=14'),
    api('GET','/api/admin/llm/capabilities'),api('GET','/api/admin/ops/cost'),
    api('GET','/api/admin/llm/errors?days=14').catch(()=>({errors:[],total_fails:0}))]);
  // v3.5.2 红条：LIVE 失败一眼可见（主控纪律）
  if(errs.total_fails>0){
    h0='<div class="card" style="border-left:3px solid var(--red)"><h2 style="color:var(--red)">⚠ LLM 调用失败 '+errs.total_fails+' 次（14 日）</h2><table><tr><th>业务</th><th>槽位</th><th>供应商</th><th>失败</th><th>最近</th></tr>'+
      errs.errors.map(e=>'<tr><td>'+e.biz+'</td><td><b>'+e.slot+'</b></td><td>'+e.provider+'</td><td>'+e.fails+'</td><td>'+e.last_at+'</td></tr>').join('')+
      '</table><div class="hint" style="margin-top:6px">LIVE 场次有真实报错（失败不回退）——到「数据动线」看步骤树定位，或 llm_logs 看原文</div></div>';
    const old=$('#p-ops').innerHTML;$('#p-ops').innerHTML=h0+old;
  }
  const kpi=(v,l)=>'<div class="kpi"><div class="v">'+v+'</div><div class="l">'+l+'</div></div>';
  let h='<div class="grid">'+
    kpi(ov.accounts_total,'注册用户')+kpi(ov.digs_total,'深挖报告')+kpi(ov.iv_total,'面试场次')+
    kpi('¥'+(ov.revenue_yuan||0).toFixed(1),'营收合计')+kpi(ov.pro_subs,'活跃订阅')+kpi(ov.sprint_packs,'冲刺包售出')+
    kpi(ov.iv_today,'今日面试')+kpi('¥'+(ov.llm_cost_today||0).toFixed(3),'今日 LLM 成本')+'</div>';
  h+='<div class="two"><div class="card"><h2>转化漏斗</h2><table>'+
    [['注册',fun.registered],['启动深挖',fun.dig_started],['完成深挖报告',fun.dig_reported],['开过面试',fun.iv_started],['完成面试报告',fun.iv_reported],['任意付费',fun.paid_any],['活跃订阅',fun.pro_active],['买过冲刺包',fun.sprint_bought]]
    .map((r,i)=>'<tr><td>'+(i+1)+'. '+r[0]+'</td><td><b>'+r[1]+'</b></td><td>'+(fun.registered?Math.round(r[1]*100/fun.registered):0)+'%</td></tr>').join('')+'</table></div>';
  h+='<div class="card"><h2>LLM 14 日成本</h2><div class="spark">'+
    llm.by_day.map(d=>'<div style="height:'+Math.max(4,d.cost_yuan/llm.by_day.reduce((m,x)=>Math.max(m,x.cost_yuan),0.001)*44)+'px" title="'+d.day+' ¥'+d.cost_yuan+' · '+d.calls+' 次"></div>').join('')+'</div>'+
    '<div class="hint" style="margin-top:6px">缓存命中 token 合计 <b class="ok">'+llm.cached_tokens+'</b> · 估算节省 <b class="ok">¥'+llm.saved_yuan_est+'</b>（'+llm.note+'）</div></div></div>';
  h+='<div class="card"><h2>LLM 分槽位账本（14 日）</h2><table><tr><th>槽位</th><th>供应商</th><th>调用</th><th>输入 tok</th><th>输出 tok</th><th>缓存命中</th><th>命中率</th><th>成本 ¥</th></tr>'+
    llm.by_slot.map(r=>'<tr><td><b>'+r.slot+'</b></td><td>'+r.provider+'</td><td>'+r.calls+'</td><td>'+r.tokens_in+'</td><td>'+r.tokens_out+'</td><td>'+r.cached_tokens+'</td><td>'+(r.calls?'<span class="tag hit">'+r.hit_rate+'</span>':'-')+'</td><td>'+r.cost_yuan+'</td></tr>').join('')+'</table></div>';
  h+='<div class="card"><h2>语音账本（云轨：冲刺包/后台）</h2><div class="two"><div>ASR<table><tr><th>供应商</th><th>调用</th><th>音频秒</th><th>成本 ¥</th></tr>'+
    (voice.asr.length?voice.asr.map(a=>'<tr><td>'+a.supplier+'</td><td>'+a.calls+'</td><td>'+a.audio_sec+'</td><td>'+a.cost_yuan+'</td></tr>').join(''):'<tr><td colspan=4 class="muted">暂无调用</td></tr>')+'</table></div>'+
    '<div>TTS<table><tr><th>供应商</th><th>调用</th><th>缓存命中</th><th>成本 ¥</th></tr>'+
    (voice.tts.length?voice.tts.map(t=>'<tr><td>'+t.supplier+'</td><td>'+t.calls+'</td><td>'+t.cached+'</td><td>'+t.cost_yuan+'</td></tr>').join(''):'<tr><td colspan=4 class="muted">暂无调用</td></tr>')+'</table></div></div>'+
    '<div class="hint" style="margin-top:8px">'+voice.note+'；ASR 表格空=正常（日常面试全端侧）</div></div>';
  h+='<div class="card"><h2>每场成本（按配置版本实测——切换方案前后对比直接看这张表）</h2>'+
    '<div class="hint" style="margin-bottom:8px">当前生效版本 #'+cost.active_version+'；业务：interview=面试场 deepdig=简历深挖 growth=重验 industry=行业日更（sessions=场/次数）</div><table><tr><th>版本</th><th>业务</th><th>场次</th><th>LLM 调用</th><th>命中 tok</th><th>LLM 成本</th><th>语音成本</th><th>每场成本</th><th>缓存节省</th></tr>'+
    (()=>{const rows=[];for(const[ver,byBiz]of Object.entries(cost.by_version||{})){for(const[biz,c]of Object.entries(byBiz||{})){rows.push('<tr><td>#'+ver+(Number(ver)===cost.active_version?' <span class="tag approved">在用</span>':'')+'</td><td>'+biz+'</td><td>'+c.sessions+'</td><td>'+c.calls+'</td><td>'+c.cached_tokens+'</td><td>¥'+c.cost_yuan+'</td><td>¥'+c.voice_cost_yuan+'</td><td><b>¥'+c.per_session_yuan+'</b></td><td>'+(c.saved_yuan_est>0?'¥'+c.saved_yuan_est:'-')+'</td></tr>')}}
    return rows.length?rows.join(''):'<tr><td colspan=9 class="muted">暂无归因数据（跑一场面试/深挖即有）</td></tr>'})()+'</table>'+
    '<div class="hint" style="margin-top:8px">口径：每场=（LLM+云语音成本）/场次（去重 biz_id）；缓存节省=命中 token×（输入价−命中价）；切换方案请到「工作流编排」页的版本表</div></div>';
  h+='<div class="card"><h2>供应商能力矩阵（缓存模式核查结论 · 纪要 §6.2）</h2><table><tr><th>供应商</th><th>缓存</th><th>口径备注</th><th>接入状态</th></tr>'+
    caps.capabilities.map(c=>'<tr><td><b>'+c.provider+'</b> · '+c.name+'</td><td><span class="tag approved">'+c.cache+'</span></td><td class="muted">'+c.cache_note+'</td><td class="muted">'+c.status_note+'</td></tr>').join('')+'</table></div>';
  $('#p-ops').innerHTML=h;
}

/* ═══════════ v3.9 工作流编排（数据流节点配置 + 全局默认 + 模型库 + 版本成本） ═══════════ */
let WF=null,MODELS=null,SELNODE=null,MQ='',MSORT={k:'created_at',d:-1},VSORT={k:'id',d:-1};
const KNAME={llm:'LLM',asr:'ASR',tts:'TTS'};
const fmtT=s=>String(s||'').replace('T',' ').slice(0,19);
const modelById=id=>(MODELS.models||[]).find(m=>m.id===id);

async function loadWorkflow(){
  const [wf,md]=await Promise.all([api('GET','/api/admin/workflow'),api('GET','/api/admin/models')]);
  WF=wf;MODELS=md;
  renderWF();
  loadVersions();
}

function renderWF(){
  const wf=WF.workflow||{},defs=wf.defaults||{},nodes=wf.nodes||{},eff=WF.effective||{};
  // ① 全局默认（紧凑条：三下拉 + 固化/解除/重置——固化可随时解除，不再单向锁死）
  let h='<div class="card" style="border-left:3px solid var(--acc)"><h2>① 全局默认（未绑定节点自动继承——先选好，流程图里再对个别节点单独覆盖）</h2><div class="row">';
  for(const k of ['llm','asr','tts']){
    h+='<span class="hint" style="width:46px">'+KNAME[k]+'</span><select id="gdef-'+k+'">'+
      '<option value="">（跟随旧路由）</option>'+
      (MODELS.models||[]).filter(m=>m.kind===k&&!m.disabled).map(m=>'<option value="'+m.id+'"'+(defs[k]===m.id?' selected':'')+'>'+esc(m.display_name)+'</option>').join('')+'</select>';
  }
  h+='<button class="btn mini" onclick="saveDefaults()">保存默认</button></div>'+
    '<div class="row" style="margin-top:8px"><span class="hint" style="width:46px">试发</span>'+
    '<input id="probeText" type="text" value="" style="flex:1;max-width:300px" placeholder="输入试发内容（内容由你定——默认空）" oninput="probeSyncGo()">'+
    '<button id="probeGoBtn" class="btn g" onclick="probeDefault()" disabled>⚡ 试发（验证当前 LLM 默认路由通不通）</button></div>'+
    '<div class="hint">真实调用当前默认条目的接入点与 Key——结果看密钥来源：entry=条目 Key · provider=供应商级旧配置 · none=没配上</div>'+
    '<div id="probeOut"></div>'+
    '<div class="wf-tool" style="margin-top:8px">'+
    ['llm','asr','tts'].map(k=>'<span class="tag '+(k==='llm'?'hit':(k==='tts'?'approved':'layoff'))+'">'+KNAME[k]+'</span>'+
      '<button class="btn mini ghost" onclick="applyDefaultsToAll(\''+k+'\')">固化为全部'+KNAME[k]+'节点</button>'+
      '<button class="btn mini ghost" onclick="releaseNodes(\''+k+'\')">解除固化</button>').join('')+
    '<button class="btn mini r" onclick="resetAllWF()">↺ 全部重置（回出厂基线）</button></div>'+
    '<div class="hint">固化=把当前默认写成每节点显式绑定（随后改默认不影响它们）；解除固化=删掉该类节点显式绑定，重新跟随全局默认；全部重置=清空绑定+默认（此后未绑定节点调用直接报错，需重新配置）。三个动作随时可切，不锁死</div></div>';
  // ② 流程图（以节点为核心的主视图）
  h+='<div class="card"><h2>② 产品数据流流程图（节点上直接选模型 · 点节点看详情与提示词 · 可拖拽布局）</h2>'+
    '<div id="wfCanvas"><svg id="wfSvg"></svg></div>'+
    '<div class="hint" style="margin-top:6px">箭头=数据流向（流动动画）；蓝色回环=面试评估后回到出题（循环直至终场报告）；资产区九节点 v3.9.6 已接线（实线）：App 简历 Tab →「资产工坊」可直接运行；节点可拖到顺手位置（本机记忆），错乱点「↺ 恢复自动布局」</div>'+
    '<div class="wf-tool"><button class="btn mini ghost" onclick="resetLayout()">↺ 恢复自动布局</button>'+
    '<button class="btn mini ghost" onclick="drawEdges()">↻ 重画连线</button></div></div>';
  // ③ 成本测算
  h+='<div class="card"><h2>③ 每场成本测算（当前流程图路由 × 条目价，选定即可见，不用跑量）</h2><div id="costKpi"></div></div>';
  // ④ 配置版本
  h+='<div class="card"><h2>④ 配置版本（流程配好点「保存为使用版本」——一键切换产品形态；成本列可排序；可删除）</h2><div class="row">'+
    '<input id="verLabel" type="text" placeholder="方案名（如：全端侧零成本形态 / GLM-5.3 全旗舰形态 / 冲刺云端形态）" style="flex:1">'+
    '<button class="btn g" onclick="saveAsVersion()">💾 保存为使用版本</button>'+
    '<span class="hint">工作流编辑即时生效；具名快照=版本核算的归因锚点</span></div><div id="verTable">加载中…</div></div>';
  h+='<div id="estPanel" class="card" style="display:none"></div>';
  // ⑤ 模型库（降级为参考区：节点下拉候选的管理处）
  h+='<details class="card" id="modelLibBox"><summary style="cursor:pointer;font-weight:700">📦 ⑤ 模型库参考（流程图节点下拉的候选条目都来自这里：'+(MODELS.models||[]).length+' 条 · 🔌快速接入 / 编辑价目 / 自建 / 禁用删除）</summary>'+
    '<div class="card" style="border:1px dashed var(--acc);margin:12px 0 4px">'+
    '<h2>🔌 快速接入真实大模型（三参数：接入点 · 模型名 · Key）</h2>'+
    '<div class="row"><span class="hint" style="width:70px">供应商快选</span><span id="qaPills"></span></div>'+
    '<div class="row"><span class="hint" style="width:70px">接入点</span><input id="qaUrl" type="text" style="flex:1" placeholder="OpenAI 兼容根地址（如 https://open.bigmodel.cn/api/paas/v4）"></div>'+
    '<div class="row"><span class="hint" style="width:70px">模型名</span><input id="qaModel" type="text" style="flex:1" placeholder="供应商侧模型标识（如 glm-5.3）"></div>'+
    '<div class="row"><span class="hint" style="width:70px">API Key</span><input id="qaKey" type="password" style="flex:1" placeholder="粘贴 Key 即可用（写入本机 server.json；生产建议环境变量）">'+
    '<span class="hint">或环境变量</span><input id="qaKeyEnv" type="text" style="width:210px" placeholder="ZHIPU_API_KEY 等（二选一）"></div>'+
    '<div class="row"><button class="btn g" onclick="quickAdd()">⚡ 一键接入（建条目+写入条目 Key → 设为全局默认 → 跳试发台验证）</button>'+
    '<label style="font-size:11px;color:var(--low);display:flex;gap:5px;align-items:center;cursor:pointer"><input type="checkbox" id="qaAsDefault" checked>同时设为全局默认 LLM（未绑定节点即刻走它）</label></div>'+
    '<div class="hint">演示格式已预填「智谱 GLM」：接入点/模型名都填好了，<b>只放一个 Key 即可全链路使用</b>；换厂商点上方快选自动预填；价格按公开价预填（表格里可改）。v3.9.11 起 Key 配在<b>条目上</b>（同一供应商多个 Key：各建各的条目，各配各的 Key）。</div></div>'+
    '<div class="row" style="margin-top:10px"><input id="mSearch" type="text" placeholder="搜索名称/供应商/模型名" value="'+esc(MQ)+'" oninput="MQ=this.value;renderModels()">'+
    '<button class="btn g" onclick="editModel(null)">＋ 新建模型（自部署 OpenAI 兼容）</button>'+
    '<span class="hint">点列头排序；系统条目（端侧）不可删；被节点引用的条目先解绑再删</span></div>'+
    '<div id="modelTable"></div><div id="modelProbeOut"></div><div id="modelFormBox"></div></details>';
  h+='<details class="card"><summary style="cursor:pointer;font-weight:700">高级模式：server.json 全量 JSON 编辑（兜底；保存即热更+严校验+自动存档）</summary>'+
    '<textarea id="cfgEditor" spellcheck="false"></textarea>'+
    '<div class="row" style="margin-top:10px"><button class="btn" onclick="saveCfg()">保存并热更</button>'+
    '<button class="btn ghost" onclick="estimateDraft()">💰 测算编辑区配置每场成本</button>'+
    '<span class="hint">密钥写在这里会明文落盘——生产走环境变量</span></div></details>';
  $('#p-workflow').innerHTML=h;
  buildCanvas();renderModels();renderCostKpi();qaPick(QAP);
  api('GET','/api/admin/config/server').then(raw=>{CFG=raw;const ed=$('#cfgEditor');if(ed)ed.value=JSON.stringify(raw,null,2)}).catch(()=>{});
}

/* ---------- v3.9.2 流程画布：自动布局 + SVG 流动箭头 + 拖拽 ---------- */
const POSKEY='pp_wf_pos';
const LANE_INCHIP={resume:'📥 用户输入：简历原文 · 方向意向 · JD（可选）',interview:'🎤 候选人 + 题库/简历/JD 抽题',ops:'📰 白名单信源抓取',global:'⚙ 任意槽位解析失败自动触发',assets:'🗄 资产工坊（v3.9.6 已接线 · App 内可跑）'};
function buildCanvas(){
  const cv=$('#wfCanvas');if(!cv)return;
  const pos=JSON.parse(localStorage.getItem(POSKEY)||'{}');
  const lanes=WF.lanes||[],cat=WF.catalog||[];
  const LANE_H=150,HEAD_W=158,NODE_W=172,GAP_X=212,LEFT=HEAD_W+18,TOP=16;
  let html='',maxR=LEFT+240,maxB=TOP;
  lanes.forEach((ln,li)=>{
    const laneY=TOP+li*LANE_H;
    html+='<div class="wf-lanehead" style="top:'+laneY+'px;height:'+LANE_H+'px"><b>'+ln.name+'</b><div class="hint" style="font-size:10px;margin-top:4px;line-height:1.6">'+LANE_INCHIP[ln.key]+'</div></div>';
    const nds=cat.filter(x=>x.lane===ln.key);
    nds.forEach((n,idx)=>{
      let ax,ay;
      if(ln.key==='assets'){const row=Math.floor(idx/5),col=idx%5;ax=LEFT+col*GAP_X;ay=laneY+20+row*112}
      else{ax=LEFT+idx*GAP_X;ay=laneY+22}
      const p=pos[n.id]||[ax,ay];
      maxR=Math.max(maxR,p[0]+NODE_W+34);maxB=Math.max(maxB,p[1]+128);
      html+=nodeCard(n,p);
    });
    maxB=Math.max(maxB,laneY+LANE_H);
  });
  cv.innerHTML='<svg id="wfSvg" style="width:'+maxR+'px;height:'+maxB+'px"></svg>'+html;
  cv.style.height=(maxB+14)+'px';cv.style.minWidth='760px';
  drawEdges();
}
function nodeCard(n,p){
  const wf=WF.workflow||{},defs=wf.defaults||{},nodes=wf.nodes||{},eff=WF.effective||{};
  const bind=nodes[n.id],e=eff[n.id]||{};
  const cur=bind?bind.model_id:'';
  const opts=(MODELS.models||[]).filter(m=>m.kind===n.kind&&!m.disabled)
    .map(m=>'<option value="'+m.id+'"'+(cur===m.id?' selected':'')+'>'+esc(m.display_name)+(m.system?'·系统':'')+'</option>').join('');
  const effline=n.kind==='llm'?('→ '+esc(e.provider)+' / '+esc(e.model))
    :('→ '+(e.track==='client'?'端侧（App 本地 · 0 元）':'云端'+(e.supplier&&e.supplier!=='-'?' · '+esc(e.supplier):'')));
  const src=bind?'显式绑定':(defs[n.kind]?'跟全局默认':'跟旧路由');
  return '<div id="nd-'+n.id+'" class="wf-node'+(SELNODE===n.id?' sel':'')+(n.wired?'':' unwired')+'" style="left:'+p[0]+'px;top:'+p[1]+'px" '+
    'onpointerdown="wfPointerDown(event,\''+n.id+'\')" onpointermove="wfPointerMove(event)" onpointerup="wfPointerUp(event)" onpointercancel="wfPointerUp(event)">'+
    '<div class="nn">'+esc(n.name)+'<span class="tag '+(n.kind==='llm'?'hit':(n.kind==='tts'?'approved':'layoff'))+'">'+KNAME[n.kind]+'</span>'+(n.slot?'<span class="tag draft">'+n.slot+'</span>':'')+(n.wired?'':'<span class="tag hidden">未接线</span>')+'</div>'+
    '<div class="stg">'+esc(n.stage||'')+'</div>'+
    '<select onchange="quickBind(\''+n.id+'\',this.value)" onclick="event.stopPropagation()" onpointerdown="event.stopPropagation()" onpointermove="event.stopPropagation()" onpointerup="event.stopPropagation()">'+
    '<option value="">（跟随全局默认；未配置时调用直接报错）</option>'+opts+'</select>'+
    '<div class="eff">'+effline+' · '+src+'</div></div>';
}
function drawEdges(){
  const cv=$('#wfCanvas'),svg=$('#wfSvg');if(!cv||!svg)return;
  const cb=cv.getBoundingClientRect();
  let h='<defs><marker id="wfArrow" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0 0L10 5L0 10z" fill="#2563EB"/></marker></defs>';
  for(const nd of (WF.catalog||[])){
    for(const nx of (nd.next||[])){
      const a=$('#nd-'+nd.id),b=$('#nd-'+nx);if(!a||!b)continue;
      const ra=a.getBoundingClientRect(),rb=b.getBoundingClientRect();
      const ox=v=>v-cb.left+cv.scrollLeft,oy=v=>v-cb.top+cv.scrollTop;
      const x1=ox(ra.right),y1=oy(ra.top)+ra.height/2,x2=ox(rb.left),y2=oy(rb.top)+rb.height/2;
      let d,loop=false;
      if(Math.abs(y1-y2)<10){d='M '+x1+' '+y1+' L '+(x2-2)+' '+y2}
      else{ // 回环（评估→回到出题）：从底边绕行
        loop=true;
        const ax=ox(ra.left)+ra.width/2,ay=oy(ra.bottom),bx=ox(rb.left)+rb.width/2,by=oy(rb.bottom);
        d='M '+ax+' '+ay+' C '+ax+' '+(ay+44)+' '+bx+' '+(by+44)+' '+bx+' '+(by+3);
      }
      h+='<path class="wf-edge flow'+(loop?' loop':'')+'" d="'+d+'"/>';
    }
  }
  svg.innerHTML=h;
}
/* 拖拽（pointer 统一）：拖动=挪位置本机记忆；单击=打开节点抽屉 */
let DRAG=null;
function wfPointerDown(e,id){
  if(e.target.tagName==='SELECT'||e.target.tagName==='OPTION'||e.target.tagName==='BUTTON'||e.target.tagName==='INPUT'||e.target.tagName==='TEXTAREA')return;
  const el=e.currentTarget;
  DRAG={id,el,sx:e.clientX,sy:e.clientY,ox:parseFloat(el.style.left),oy:parseFloat(el.style.top),moved:false};
  try{el.setPointerCapture(e.pointerId)}catch(x){}
  el.classList.add('drag');
}
function wfPointerMove(e){
  if(!DRAG)return;
  const dx=e.clientX-DRAG.sx,dy=e.clientY-DRAG.sy;
  if(Math.abs(dx)+Math.abs(dy)>4)DRAG.moved=true;
  if(!DRAG.moved)return;
  DRAG.el.style.left=Math.max(162,DRAG.ox+dx)+'px';
  DRAG.el.style.top=Math.max(2,DRAG.oy+dy)+'px';
  drawEdges();
}
function wfPointerUp(e){
  if(!DRAG)return;
  const d=DRAG;DRAG=null;d.el.classList.remove('drag');
  if(!d.moved){openNode(d.id);return}
  const pos=JSON.parse(localStorage.getItem(POSKEY)||'{}');
  pos[d.id]=[Math.round(parseFloat(d.el.style.left)),Math.round(parseFloat(d.el.style.top))];
  localStorage.setItem(POSKEY,JSON.stringify(pos));
}
function resetLayout(){localStorage.removeItem(POSKEY);buildCanvas();toast('已恢复自动布局')}

/* ---------- 节点抽屉（点节点打开：阶段/输入/产出/调用点/绑定/提示词） ---------- */
function openNode(id){
  SELNODE=id;buildCanvas();
  const n=(WF.catalog||[]).find(x=>x.id===id);if(!n)return;
  const bind=(((WF.workflow||{}).nodes)||{})[id]||{};
  let h='<div class="row" style="margin-bottom:4px"><h2 style="margin:0;flex:1">'+esc(n.name)+' <span class="muted" style="font-size:11px">'+n.id+(n.slot?' · '+n.slot:'')+' · '+KNAME[n.kind]+'</span></h2>'+
    '<button class="btn mini ghost" onclick="closeDrawer()">✕ 关闭</button></div>';
  if(n.stage)h+='<div class="wf-kv"><b>阶段</b>：'+esc(n.stage)+'</div>';
  if((n.inputs||[]).length)h+='<div class="wf-io"><div class="t">📥 输入数据（进本节点的原料）</div>'+n.inputs.map(x=>'· '+esc(x)).join('<br>')+'</div>';
  if((n.outputs||[]).length)h+='<div class="wf-io"><div class="t">📤 本节点产出</div>'+n.outputs.map(x=>'· '+esc(x)).join('<br>')+'</div>';
  if(n.calls)h+='<div class="wf-call">⚙ 源码调用点：'+esc(n.calls)+'</div>';
  if(n.desc)h+='<div class="wf-kv" style="color:var(--mid)">'+esc(n.desc)+'</div>';
  h+='<h2 style="margin-top:14px">模型绑定</h2><div class="row">'+
    '<select id="ndModel" style="max-width:none;flex:1"><option value="">（跟随全局默认/旧路由）</option>'+
    (MODELS.models||[]).filter(m=>m.kind===n.kind&&!m.disabled).map(m=>'<option value="'+m.id+'"'+(bind.model_id===m.id?' selected':'')+'>'+esc(m.display_name)+(m.system?'（系统）':'')+'</option>').join('')+'</select>';
  if(n.kind==='llm')h+='<div class="hint" style="margin-top:4px">绑定即生效：节点显式绑定优先于全局默认；失败不回退（v3.9.13 纪律）</div>';
  h+='<button class="btn g" onclick="saveNode()">保存节点</button></div>';
  if(n.kind!=='llm')h+='<div class="hint" style="margin-top:4px">选「端侧」条目 = App 本地处理（零云成本）；选云端条目 = 服务端调该供应商</div>';
  if(n.slot)h+='<h2 style="margin-top:14px">提示词</h2><div class="row"><button class="btn" onclick="loadNodePrompt(\''+n.slot+'\')">📝 查看/编辑本节点提示词（与提示词工坊同一份数据，两边改实时同步）</button></div><div id="nodePrompt"></div>';
  const dr=$('#wfDrawer');dr.innerHTML=h;dr.classList.add('on');
}
function closeDrawer(){$('#wfDrawer').classList.remove('on');SELNODE=null;buildCanvas()}
async function quickBind(id,mid){
  const wf=JSON.parse(JSON.stringify(WF.workflow||{}));wf.nodes=wf.nodes||{};
  if(mid){wf.nodes[id]={model_id:mid}}
  else delete wf.nodes[id];
  await putWorkflow(wf);
  toast('节点 '+id+' 已'+(mid?'绑定 '+mid:'解绑（跟随全局默认）')+' · 热更生效');await loadWorkflow();
}

async function putWorkflow(wf){await api('PUT','/api/admin/workflow',{defaults:wf.defaults||{},nodes:wf.nodes||{}})}
async function saveDefaults(){
  const wf=JSON.parse(JSON.stringify(WF.workflow||{}));wf.defaults=wf.defaults||{};
  for(const k of ['llm','asr','tts']){const v=$('#gdef-'+k).value;if(v)wf.defaults[k]=v;else delete wf.defaults[k]}
  await putWorkflow(wf);
  toast('全局默认已保存并热更生效（未绑定节点即刻继承）');await loadWorkflow();
}
async function applyDefaultsToAll(kind){
  const def=(WF.workflow||{}).defaults||{};
  if(!def[kind]){toast('❌ 请先设置 '+KNAME[kind]+' 的全局默认',false);return}
  const wf=JSON.parse(JSON.stringify(WF.workflow||{}));wf.nodes=wf.nodes||{};
  let n=0;for(const nd of (WF.catalog||[]))if(nd.kind===kind){wf.nodes[nd.id]={model_id:def[kind]};n++}
  await putWorkflow(wf);
  toast('已把 '+n+' 个 '+KNAME[kind]+' 节点固化为 '+def[kind]);await loadWorkflow();
}
// 解除固化（v3.9.2：固化可逆——删掉该类节点显式绑定，重新跟随全局默认）
async function releaseNodes(kind){
  const wf=JSON.parse(JSON.stringify(WF.workflow||{}));wf.nodes=wf.nodes||{};
  let n=0;for(const nd of (WF.catalog||[])){if(nd.kind===kind&&wf.nodes[nd.id]){delete wf.nodes[nd.id];n++}}
  if(!n){toast('该类节点本就没有显式绑定（全部在跟随全局默认/旧路由）');return}
  await putWorkflow(wf);
  toast('已解除 '+n+' 个 '+KNAME[kind]+' 节点的显式绑定——重新跟随全局默认');await loadWorkflow();
}
// 全部重置：清空全部节点绑定+全局默认（未绑定节点将直接报错；随时可重新配置，不锁死）
async function resetAllWF(){
  if(!confirm('确认全部重置？将清空：① 全部节点显式绑定 ② LLM/ASR/TTS 全局默认\n（此后未绑定节点的业务调用将直接报错；模型库条目不受影响；随时可重新配置）'))return;
  await putWorkflow({defaults:{},nodes:{}});
  toast('已全部重置：节点绑定与全局默认清空（回出厂基线）');await loadWorkflow();
}
async function saveNode(){
  const wf=JSON.parse(JSON.stringify(WF.workflow||{}));wf.nodes=wf.nodes||{};
  const mid=$('#ndModel').value,id=SELNODE;
  if(mid){wf.nodes[id]={model_id:mid}}
  else delete wf.nodes[id];
  await putWorkflow(wf);
  toast('节点 '+id+' 已保存并热更生效');await loadWorkflow();openNode(id);
}
async function loadNodePrompt(slot){
  const raw=await api('GET','/api/admin/prompts/'+slot);
  let h='<div class="card" style="border-left:3px solid var(--blue);margin:0"><h2>槽位 '+slot+' v'+raw.version+' · 分段正文编辑（保存即热更）</h2>'+
    '<div class="hint" style="margin-bottom:8px">段引用的 L1 纪律片段（人设/证据闸/JSON 纪律）只读展示——改 L1 到提示词工坊；此处直接改每段正文，保存写同一份槽位文件</div>';
  (raw.sections||[]).forEach((s,i)=>{
    h+='<div style="margin-bottom:10px"><div class="row" style="margin-bottom:4px"><b>'+s.section_id+'</b>'+
      (s.cache?'<span class="tag '+(String(s.cache).startsWith('prefix')?'hit':'')+'">'+s.cache+'</span>':'')+
      (s.refs||[]).map(r=>'<span class="tag draft">L1·'+r+'</span>').join('')+
      (s.variables||[]).map(v=>'<span class="tag hidden">${'+v+'}</span>').join('')+'</div>'+
      '<textarea id="sec-'+i+'" spellcheck="false" style="min-height:90px">'+esc(s.body)+'</textarea></div>';
  });
  h+='<div class="row"><button class="btn g" onclick="saveNodePrompt(\''+slot+'\')">保存提示词（写入槽位文件 · 工坊同步可见）</button>'+
    '<button class="btn ghost" onclick="goTab(\'prompts\');editSlot(\''+slot+'\')">整槽位 JSON（跳到提示词工坊）</button></div></div>';
  $('#nodePrompt').innerHTML=h;
}
async function saveNodePrompt(slot){
  const raw=await api('GET','/api/admin/prompts/'+slot);
  (raw.sections||[]).forEach((s,i)=>{s.body=$('#sec-'+i).value});
  await api('PUT','/api/admin/prompts/'+slot,raw);
  toast('槽位 '+slot+' 提示词已热更（与提示词工坊同一份数据）');
}
function goTab(t){$$('.tab').forEach(x=>{x.classList.toggle('on',x.dataset.t===t)});['ops','workflow','traces','industry','prompts','lab','promptlab','manual'].forEach(p=>$('#p-'+p).style.display=p===t?'':'none')}
async function saveCfg(){
  let cfg;try{cfg=JSON.parse($('#cfgEditor').value)}catch(e){toast('❌ JSON 语法错误：'+e.message,false);return}
  await api('PUT','/api/admin/config/server',cfg);CFG=cfg;
  toast('server.json 已写入并热更生效（已形成一条自动存档）');await loadWorkflow();
}

/* ---------- 连通性试发（v3.14.0 FR-D：内容由 PM 定——默认空、零系统注入、空禁发） ---------- */
function probeHTML(p,err){
  if(err)return '<div style="color:var(--red);font-size:12px;line-height:1.8">❌ '+esc(err)+'</div>'+
    '<div class="hint">排查：① 密钥来源=none → 条目没填 Key（模型表点「编辑」填接入点+Key）；② 401/403 → Key 无效或额度用尽；③ 网络错/超时 → 检查接入点 URL（OpenAI 兼容根，不带 /chat/completions）</div>';
  if(!p)return '';
  let h='<div style="font-size:12px;line-height:1.9">';

  h+='<div>路由：<b>'+esc(p.provider)+' / '+esc(p.model||'-')+'</b>'+(p.entry_id?'（条目 '+esc(p.entry_id)+'）':'（旧路由链）')+'</div>'+
    '<div>密钥来源：<b>'+esc(p.key_source)+'</b>'+(p.base_url?' · 接入点 '+esc(p.base_url):'')+'</div>'+
    '<div>回复：<b style="color:var(--green)">'+esc(p.reply||'')+'</b></div>'+
    '<div class="hint">'+p.latency_ms+' ms · 入 '+p.tokens_in+' tok · 出 '+p.tokens_out+' tok · 成本 ¥'+(p.cost_yuan||0)+'</div></div>';
  return h;
}
/* v3.14.0 FR-D：试发主权归 PM——输入默认空、无任何系统注入/兜底；空内容禁发（按钮置灰）。
   所见即所发：结果区回显「本次已发送内容」原文（透明性）。 */
function probeSyncGo(){
  const t=($('#probeText')?$('#probeText').value.trim():'');
  const b=$('#probeGoBtn');if(b)b.disabled=!t;
  const t2=($('#labText')?$('#labText').value.trim():'');
  const b2=$('#labGoBtn');if(b2)b2.disabled=!t2;
}
function sentEcho(txt,entryId){
  let h='<div class="hint" style="margin-bottom:6px">本次已发送内容：'+esc(txt)+(entryId?('（条目 '+esc(entryId)+'）'):'（LLM 全局默认）')+'</div>';
  return h;
}
async function probeDefault(){
  const box=$('#probeOut');if(!box)return;
  const txt=($('#probeText')?$('#probeText').value.trim():'');
  if(!txt){box.innerHTML='<span class="muted">请输入试发内容（默认空——内容全由你定）</span>';return}
  box.innerHTML='<span class="muted">试发中…真实调用当前默认路由（可能数秒）</span>';
  try{const out=await api('POST','/api/admin/llm/probe',{text:txt});box.innerHTML=sentEcho(txt,'')+probeHTML(out.probe)}
  catch(e){box.innerHTML=sentEcho(txt,'')+probeHTML(null,e.message)}
}
/* v3.14.0 FR-D D4：⚡试发/保存并试发 一律改道试发台——预选条目、编辑区为空、不代发任何内容 */
async function probeEntry(id){
  goTab('lab');
  await new Promise(r=>setTimeout(r,30));
  if($('#labEntry')){$('#labEntry').value=id;}
  if($('#labText')){$('#labText').value='';}
  probeSyncGo();
  const box=$('#labProbeOut');
  if(box){box.innerHTML='<span class="muted">已预选条目 '+esc(id)+'——输入你自己的内容后点「⚡ 试发」（系统不提供默认提示词）</span>';}
  if($('#labText')){$('#labText').focus();}
}

function renderModels(){
  const ms=(MODELS.models||[]).filter(m=>!MQ||[m.display_name,m.provider,m.model,m.note].join(' ').toLowerCase().includes(MQ.toLowerCase()));
  const price=m=>m.kind==='llm'?(m.pricing.in_yuan_per_m+' / '+m.pricing.out_yuan_per_m+' / 命中 '+m.pricing.cache_hit_yuan_per_m):m.kind==='asr'?(m.pricing.asr_yuan_per_hour+' 元/时'):(m.pricing.tts_yuan_per_kilo_chars+' 元/千字');
  const pk=m=>m.kind==='llm'?m.pricing.out_yuan_per_m:m.kind==='asr'?m.pricing.asr_yuan_per_hour:m.pricing.tts_yuan_per_kilo_chars;
  ms.sort((a,b)=>{const va=MSORT.k==='price'?pk(a):a[MSORT.k],vb=MSORT.k==='price'?pk(b):b[MSORT.k];
    return (String(va)>String(vb)?1:String(va)<String(vb)?-1:0)*MSORT.d});
  const th=(id,label)=>'<th class="sortable" onclick="MSORT={k:\''+id+'\',d:(MSORT.k===\''+id+'\'?-MSORT.d:-1)};renderModels()">'+label+(MSORT.k===id?(MSORT.d>0?' ▲':' ▼'):'')+'</th>';
  // v3.9.11 条目级接入列（key 粒度=模型）：接入点/密钥状态都在条目上（密钥明文永不回传）
  const epCell=m=>{
    const ep=m.endpoint||{};
    if(m.provider==='client_side')return '<span class="muted">端侧（App 本地）</span>';
    if(m.provider==='client_side')return '<span class="muted">端侧（App 本地，零云成本）</span>';
    let ks;
    if(ep.key_set)ks='<span class="ok">Key 已配</span>';
    else if(ep.env_hit)ks='<span class="ok">env 已命中</span>';
    else if(ep.api_key_env)ks='<span class="muted">env '+esc(ep.api_key_env)+'</span>';
    else ks='<span class="bad">未配 Key</span>';
    return ks+(ep.base_url?'<div class="hint">'+esc(String(ep.base_url).replace(/^https?:\/\//,''))+'</div>':'<div class="hint">（编辑条目填接入点）</div>');
  };
  let h='<table><tr>'+th('created_at','创建时间')+th('display_name','名称')+th('kind','类型')+th('provider','供应商')+th('model','模型名')+'<th>接入 · 密钥（条目级）</th>'+th('price','价格（元）')+'<th>调用参数</th><th>状态</th><th>操作</th></tr>';
  for(const m of ms){
    h+='<tr><td class="muted">'+fmtT(m.created_at)+'</td><td><b>'+esc(m.display_name)+'</b>'+(m.note?'<div class="hint">'+esc(m.note)+'</div>':'')+'</td>'+
      '<td><span class="tag '+(m.kind==='llm'?'hit':(m.kind==='tts'?'approved':'layoff'))+'">'+KNAME[m.kind]+'</span></td>'+
      '<td>'+m.provider+'</td><td class="muted">'+esc(m.model||'-')+'</td>'+
      '<td style="font-size:11px">'+epCell(m)+'</td>'+
      '<td style="font-size:11px">'+price(m)+'</td>'+
      '<td style="font-size:11px">'+((m.params.temperature||m.params.max_tokens)?('t='+(m.params.temperature||'-')+' max='+(m.params.max_tokens||'-')+' 流式'):'<span class="muted">继承全局·流式</span>')+'</td>'+
      '<td>'+(m.system?'<span class="tag approved">系统</span> ':'')+(m.disabled?'<span class="tag rejected">禁用</span>':'')+'</td>'+
      '<td><button class="btn mini" onclick="editModel(\''+m.id+'\')">编辑</button> '+
      (m.kind==='llm'?'<button class="btn mini" onclick="probeEntry(\''+m.id+'\')">⚡试发</button> ':'')+
      (m.system?'':'<button class="btn mini ghost" onclick="toggleModel(\''+m.id+'\')">'+(m.disabled?'启用':'禁用')+'</button> <button class="btn mini r" onclick="delModel(\''+m.id+'\')">删除</button>')+'</td></tr>';
  }
  h+='</table><div class="hint" style="margin-top:8px">排序点列头；价格口径：LLM 元/百万 tok（入/出/命中）· ASR 元/时 · TTS 元/千字；<b>Key 粒度=模型条目</b>：每个模型单独一套接入点/模型名/Key（同一供应商多个 Key 各配各的）——点「编辑」改；「⚡试发」跳转试发台预选该条目（内容由你输入——默认空）</div>';
  $('#modelTable').innerHTML=h;
}

/* ---------- v3.9.2 快速接入（三参数：接入点 · 模型名 · Key——预填演示格式，放个 Key 就能用） ---------- */
const QA_PRESETS=[
  {k:'zhipu',label:'智谱 GLM',url:'https://open.bigmodel.cn/api/paas/v4',model:'glm-5.3',env:'ZHIPU_API_KEY',name:'GLM-5.3（快速接入）',price:{in:8,out:28,cache:2}},
  {k:'zhipu-flash',label:'智谱 Flash',url:'https://open.bigmodel.cn/api/paas/v4',model:'glm-5.3-flash',env:'ZHIPU_API_KEY',name:'GLM-5.3-Flash（快速接入）',price:{in:0.8,out:2.8,cache:0.23}},
  {k:'deepseek',label:'DeepSeek',url:'https://api.deepseek.com/v1',model:'deepseek-chat',env:'DEEPSEEK_API_KEY',name:'DeepSeek Chat（快速接入）',price:{in:1,out:3,cache:0.1}},
  {k:'dashscope',label:'阿里 Qwen',url:'https://dashscope.aliyuncs.com/compatible-mode/v1',model:'qwen-plus',env:'DASHSCOPE_API_KEY',name:'Qwen Plus（快速接入）',price:{in:0.8,out:2,cache:0.2}},
  {k:'ark',label:'火山豆包',url:'https://ark.cn-beijing.volces.com/api/v3',model:'doubao-seed-1-6',env:'ARK_API_KEY',name:'豆包 Seed（快速接入）',price:{in:0.8,out:2,cache:0.16}},
  {k:'openai',label:'OpenAI 官方',url:'https://api.openai.com/v1',model:'gpt-5.6-terra',env:'OPENAI_API_KEY',name:'GPT-5.6 Terra（快速接入）',price:{in:14.2,out:85.2,cache:1.42}},
  {k:'custom',label:'自定义 OpenAI 兼容',url:'',model:'',env:'',name:'自部署模型（快速接入）',price:{in:1,out:2,cache:0}}];
let QAP='zhipu';
function renderQAPills(){
  const box=$('#qaPills');if(!box)return;
  box.innerHTML=QA_PRESETS.map(p=>'<span class="pill'+(QAP===p.k?' on':'')+'" onclick="qaPick(\''+p.k+'\')">'+p.label+'</span>').join(' ');
}
function qaPick(k){
  QAP=k;const p=QA_PRESETS.find(x=>x.k===k)||QA_PRESETS[0];
  if(!$('#qaUrl'))return; // 页面未渲染
  $('#qaUrl').value=p.url;$('#qaModel').value=p.model;$('#qaKeyEnv').value=p.env;
  renderQAPills();
}
// v9.15.3：环境变量栏只接受变量名；真实事故是用户把 Key 粘到这里 → os.Getenv 取不到，
// 且旧错误信息把 Key 回显到 UI/SSE/日志。检测到「像 Key」时自动挪到 API Key 栏并提示。
const ENV_RE=/^[A-Za-z_][A-Za-z0-9_]{0,47}$/;
function looksLikeKey(v){return !!v && !ENV_RE.test(v);}
async function quickAdd(){
  let url=$('#qaUrl').value.trim(),model=$('#qaModel').value.trim(),key=$('#qaKey').value.trim(),env=$('#qaKeyEnv').value.trim();
  if(!url||!model){toast('❌ 请填接入点与模型名（或点供应商快选自动预填）',false);return}
  if(env&&looksLikeKey(env)){
    if(!key){key=env;env='';$('#qaKey').value=key;$('#qaKeyEnv').value='';
      toast('⚠️ 你填在「环境变量」里的是 Key 本体——已自动改填到「API Key」（生产更推荐：导出 ZHIPU_API_KEY 后这里填变量名）',true);}
    else{toast('❌「环境变量」只能填变量名（如 ZHIPU_API_KEY）——Key 请填左侧「API Key」',false);return}
  }
  if(!key&&!env){toast('❌ 请填 API Key 或环境变量名（二选一）',false);return}
  const p=QA_PRESETS.find(x=>x.k===QAP)||QA_PRESETS[0];
  const prov=QAP==='custom'?('self-'+model.toLowerCase().replace(/[^a-z0-9]+/g,'-').replace(/^-+|-+$/g,'')):(QAP==='zhipu-flash'?'zhipu':QAP);
  // v3.9.11：接入参数随条目走（endpoint）——Key 配在条目上，同一供应商多个 Key 各条目各配各的
  const body={display_name:p.name,kind:'llm',provider:prov,model:model,
    endpoint:{base_url:url,api_key:key,api_key_env:env},
    pricing:{in_yuan_per_m:p.price.in,out_yuan_per_m:p.price.out,cache_hit_yuan_per_m:p.price.cache},
    note:'快速接入：'+(p.label||'')};
  const r=await api('POST','/api/admin/models',body);
  const nid=(r&&(r.id||r.data&&r.data.id))||'';
  let setDef=false;
  if($('#qaAsDefault').checked&&nid){
    const wf=JSON.parse(JSON.stringify(WF.workflow||{}));wf.defaults=wf.defaults||{};wf.defaults.llm=nid;
    await putWorkflow(wf);setDef=true;
  }
  toast('✅ 已接入 '+model+'（条目 '+(nid||'?')+'）'+(setDef?'· 已设为全局默认 LLM':'（未设默认）')+'——已跳转试发台：输入你自己的内容验证');
  $('#qaKey').value='';
  await loadWorkflow();
  // v3.14.0 FR-D：不再自动代发 hello——改道试发台（预选新条目、编辑区为空，内容由 PM 输入）
  if(nid){await probeEntry(nid)}
}
// epFields v3.9.11 条目级接入表单区（key 粒度=模型）：按条目类型/供应商显示对应字段。
// 密钥已配置时 placeholder 提示「留空=保持不变」（明文永不回传，回写空值服务端保持旧值）。
function epFields(m){
  const ep=(m&&m.endpoint)||{};
  const keyPh=(ep.key_set?'已配置——留空保持不变':'粘贴该模型的 API Key');
  const envV=esc(ep.api_key_env||'');
  const keyRow=(id)=>'<div class="row"><span class="hint" style="width:64px">API Key</span><input id="feKey" type="password" style="flex:1" placeholder="'+keyPh+'">'+
    '<span class="hint">或环境变量</span><input id="feKeyEnv" type="text" style="width:200px" placeholder="如 ZHIPU_API_KEY（可选）" value="'+envV+'"></div>';
  const regRow='<div class="row"><span class="hint" style="width:64px">区域</span><input id="feRegion" type="text" style="width:170px" placeholder="如 eastasia" value="'+esc(ep.region||'')+'"><span class="hint">Azure 区域；其他供应商留空</span></div>';
  if(!m||m.kind==='llm'){
    return '<div class="row"><span class="hint" style="width:64px">接入点</span><input id="feUrl" type="text" style="flex:1" placeholder="OpenAI 兼容根地址（如 https://open.bigmodel.cn/api/paas/v4）" value="'+esc(ep.base_url||'')+'"></div>'+keyRow();
  }
  if(m.kind==='asr'){
    return keyRow()+
      (m.provider==='tencent'?'<div class="row"><span class="hint" style="width:64px">SecretId</span><input id="feSid" type="text" style="width:220px" placeholder="'+(ep.secret_id_set?'已配置——留空保持不变':'腾讯云 SecretId（与 SecretKey 成对）')+'"><span class="hint">腾讯云专用</span></div>':'')+
      (m.provider==='azure'?regRow:'');
  }
  // tts
  return keyRow()+
    (m.provider==='bytedance'?'<div class="row"><span class="hint" style="width:64px">字节</span>App ID <input id="feAppId" type="text" style="width:150px" placeholder="App ID" value="'+esc(ep.app_id||'')+'"> Cluster <input id="feCluster" type="text" style="width:150px" placeholder="volcano_tts" value="'+esc(ep.cluster||'')+'"></div>':'')+
    (m.provider==='azure'?regRow:'');
}
function editModel(id){
  const m=id?modelById(id):null;
  const box=$('#modelFormBox');box.style.display='';
  box.innerHTML='<div class="card" style="border-left:3px solid var(--acc);margin-top:10px"><h2>'+(id?'编辑条目 · '+esc(m.display_name)+(m.system?'（系统：类型/供应商不可改）':''):'新建模型条目（自部署 OpenAI 兼容直接建）')+'</h2>'+
    '<div class="row"><span class="hint" style="width:64px">名称</span><input id="fmName" type="text" placeholder="如：智谱小爱" value="'+esc(m?m.display_name:'')+'"></div>'+
    '<div class="row"><span class="hint" style="width:64px">类型</span><select id="fmKind"'+((m&&m.system)?' disabled':'')+'>'+['llm','asr','tts'].map(k=>'<option value="'+k+'"'+((m?m.kind:'llm')===k?' selected':'')+'>'+KNAME[k]+'</option>').join('')+'</select>'+
    '<span class="hint" style="width:64px">供应商</span><input id="fmProv" type="text"'+((m&&m.system)?' disabled':'')+' value="'+esc(m?m.provider:'')+'" placeholder="llm: zhipu/ark/deepseek/dashscope/自定 · asr: tencent/azure · tts: bytedance/aliyun/azure"></div>'+
    '<div class="row"><span class="hint" style="width:64px">模型名</span><input id="fmModel" type="text" style="flex:1" value="'+esc(m?m.model:'')+'" placeholder="如 glm-5.3 / 自部署模型名"></div>'+
    '<div style="border:1px dashed var(--acc);border-radius:10px;padding:10px;margin:8px 0"><b style="font-size:12px">🔌 本模型的接入（接入点 · 模型名 · Key——每个模型单独一套，同供应商多 Key 各配各的）</b>'+
    epFields(m)+
    '<div class="hint">密钥写在本机 server.json（明文落盘，自行保管）；生产推荐环境变量名方式。留空=保持已配值不变</div></div>'+
    '<div class="row"><span class="hint" style="width:64px">调用参数</span> temperature <input id="fmTemp" type="number" step="0.1" style="width:76px" value="'+(m&&m.params.temperature||'')+'"> max_tokens <input id="fmMax" type="number" style="width:96px" value="'+(m&&m.params.max_tokens||'')+'"><span class="hint">留空=继承全局 · LLM 调用一律流式（连续 60s 无任何数据才超时；只要还在返回数据就永不超时，无需配置）</span></div>'+
    '<div class="row"><span class="hint" style="width:64px">价目</span> LLM 入 <input id="fmIn" type="number" step="0.01" style="width:76px" value="'+(m&&m.pricing.in_yuan_per_m||'')+'"> 出 <input id="fmOut" type="number" step="0.01" style="width:76px" value="'+(m&&m.pricing.out_yuan_per_m||'')+'"> 命中 <input id="fmCache" type="number" step="0.01" style="width:76px" value="'+(m&&m.pricing.cache_hit_yuan_per_m||'')+'"> 元/M；'+
    'ASR <input id="fmAsr" type="number" step="0.01" style="width:76px" value="'+(m&&m.pricing.asr_yuan_per_hour||'')+'"> 元/时；TTS <input id="fmTts" type="number" step="0.01" style="width:76px" value="'+(m&&m.pricing.tts_yuan_per_kilo_chars||'')+'"> 元/千字</div>'+
    '<div class="row"><span class="hint" style="width:64px">备注</span><input id="fmNote" type="text" style="flex:1" value="'+esc(m?m.note||'':'')+'"></div>'+
    '<div class="row"><button class="btn g" onclick="saveModel(\''+(id||'')+'\')">'+(id?'保存条目':'创建条目')+'</button>'+
    (id&&m&&m.kind==='llm'?'<button class="btn" onclick="saveModel(\''+(id||'')+'\',true)">保存并去试发</button>':'')+
    '<button class="btn ghost" onclick="$(\'#modelFormBox\').style.display=\'none\'">收起</button></div></div>';
  box.scrollIntoView({behavior:'smooth'});
}
// epCollect 收集接入表单（存在哪个输入框取哪个；asr/tts 字段按供应商显示，取不到的字段不下发）
function epCollect(){
  const g=x=>$(x)?$(x).value.trim():'';
  const ep={base_url:g('#feUrl'),api_key:g('#feKey'),api_key_env:g('#feKeyEnv')};
  if($('#feSid'))ep.secret_id=g('#feSid');
  if($('#feRegion'))ep.region=g('#feRegion');
  if($('#feAppId'))ep.app_id=g('#feAppId');
  if($('#feCluster'))ep.cluster=g('#feCluster');
  return ep;
}
async function saveModel(id,probe){
  const g=x=>$(x).value;
  const params={temperature:parseFloat(g('#fmTemp'))||0,max_tokens:parseInt(g('#fmMax'))||0};
  const pricing={in_yuan_per_m:parseFloat(g('#fmIn'))||0,out_yuan_per_m:parseFloat(g('#fmOut'))||0,cache_hit_yuan_per_m:parseFloat(g('#fmCache'))||0,asr_yuan_per_hour:parseFloat(g('#fmAsr'))||0,tts_yuan_per_kilo_chars:parseFloat(g('#fmTts'))||0};
  const endpoint=epCollect();
  if(endpoint.api_key_env&&looksLikeKey(endpoint.api_key_env)){
    if(!endpoint.api_key){endpoint.api_key=endpoint.api_key_env;endpoint.api_key_env='';$('#feKey').value=endpoint.api_key;$('#feKeyEnv').value='';
      toast('⚠️「环境变量」里是 Key 本体——已自动改填到「API Key」',true);}
    else{toast('❌「环境变量」只能填变量名（如 ZHIPU_API_KEY）——Key 请填「API Key」',false);return}
  }
  let nid=id;
  if(id){
    const m=modelById(id);
    await api('PUT','/api/admin/models/'+id,{...m,display_name:g('#fmName'),model:g('#fmModel'),endpoint,params,pricing,note:g('#fmNote')});
    toast('条目已保存（接入/名称/参数/价目即时生效——热更无需重启）');
  }else{
    const body={display_name:g('#fmName'),kind:g('#fmKind'),provider:g('#fmProv'),model:g('#fmModel'),endpoint,params,pricing,note:g('#fmNote')};
    const r=await api('POST','/api/admin/models',body);
    nid=(r&&r.id)||'';
    toast('新条目已创建——工作流节点下拉即可选用');
  }
  await loadWorkflow();
  if(probe&&nid){await probeEntry(nid);return}
  $('#modelFormBox').style.display='none';
}
async function delModel(id){
  if(!confirm('确认删除模型条目 '+id+'？（系统条目不可删；被节点引用先解绑）'))return;
  await api('DELETE','/api/admin/models/'+id);
  toast('已删除条目 '+id);await loadWorkflow();
}
async function toggleModel(id){
  const m=modelById(id);
  await api('PUT','/api/admin/models/'+id,{...m,disabled:!m.disabled});
  toast((m.disabled?'已启用 ':'已禁用 ')+id);await loadWorkflow();
}
function renderCostKpi(){
  const e=WF.estimate||{};
  const kpi=(v,l)=>'<div class="kpi"><div class="v">¥'+v+'</div><div class="l">'+l+'</div></div>';
  $('#costKpi').innerHTML='<div class="grid">'+
    kpi((e.interview||{}).per_session_yuan??0,'标准面试每场（测算）')+
    kpi((e.deepdig||{}).per_session_yuan??0,'简历深挖每次（测算）')+
    kpi((e.sprint||{}).per_session_yuan??0,'冲刺包每场（LLM+语音）')+'</div>'+
    '<div class="hint">语音轨：'+esc(((e.sprint||{}).voice_track)||'-')+'</div>'+
    '<div class="hint">测算=当前工作流路由×条目价（含端侧 0 元）；实测口径见「运营看板 · 每场成本」；明细点版本表「测算明细」</div>';
}
async function loadVersions(){
  const d=await api('GET','/api/admin/config/versions?limit=50');
  const vs=d.versions||[];
  const box=$('#verTable');if(!box)return;
  if(!vs.length){box.innerHTML='<span class="muted">暂无版本记录（配置完成后点「💾 保存为使用版本」）</span>';return}
  const estIv=v=>((v.estimate||{}).interview||{}).per_session_yuan??0;
  const estDd=v=>((v.estimate||{}).deepdig||{}).per_session_yuan??0;
  const estSp=v=>((v.estimate||{}).sprint||{}).per_session_yuan??0;
  const keyOf=v=>({id:v.id,time:v.created_at||'',iv:estIv(v),dd:estDd(v),sp:estSp(v)})[VSORT.k];
  vs.sort((a,b)=>{const va=keyOf(a),vb=keyOf(b);return (va>vb?1:va<vb?-1:0)*VSORT.d});
  const th=(id,label)=>'<th class="sortable" onclick="VSORT={k:\''+id+'\',d:(VSORT.k===\''+id+'\'?-VSORT.d:-1)};loadVersions()">'+label+(VSORT.k===id?(VSORT.d>0?' ▲':' ▼'):'')+'</th>';
  let h='<table><tr>'+th('id','#')+th('label','方案名')+th('time','时间')+'<th>状态</th>'+th('iv','面试每场<br><span class="hint">实测 / 测算</span>')+th('dd','深挖每场')+th('sp','冲刺包测算')+'<th>缓存节省</th><th>操作</th></tr>';
  for(const v of vs){
    const est=v.estimate||{},iv=est.interview||{},dd=est.deepdig||{},sp=est.sprint||{};
    const c=v.cost||{},ci=c.interview||{},cd=c.deepdig||{};
    h+='<tr'+(v.active?' style="background:var(--acc-soft)"':'')+'><td>'+v.id+'</td>'+
      '<td><b>'+(v.label||(v.auto?'自动存档':''))+'</b>'+(v.note?'<div class="hint">'+v.note+'</div>':'')+'</td>'+
      '<td class="muted">'+fmtT(v.created_at)+'</td>'+
      '<td>'+(v.active?'<span class="tag approved">启用中</span>':'')+'</td>'+
      '<td>'+(ci.sessions?('¥'+ci.per_session_yuan):'<span class="muted">未跑</span>')+' / <b>¥'+(iv.per_session_yuan??0)+'</b></td>'+
      '<td>'+(cd.sessions?('¥'+cd.per_session_yuan):'<span class="muted">未跑</span>')+' / <b>¥'+(dd.per_session_yuan??0)+'</b></td>'+
      '<td>¥'+(sp.per_session_yuan??0)+'<div class="hint">LLM ¥'+(sp.llm_per_session_yuan??0)+' + 语音 ¥'+(sp.voice_per_session_yuan??0)+'</div></td>'+
      '<td>'+(((ci.saved_yuan_est||0)+(cd.saved_yuan_est||0))>0?'¥'+((ci.saved_yuan_est||0)+(cd.saved_yuan_est||0)).toFixed(4):'-')+'</td>'+
      '<td>'+(v.active?'':'<button class="btn mini" onclick="activateVer('+v.id+')">启用此版本</button> ')+
      '<button class="btn mini ghost" onclick="estimateVer('+v.id+')">测算明细</button> '+
      (v.active?'':'<button class="btn mini r" onclick="delVer('+v.id+')">删除</button>')+'</td></tr>';
  }
  h+='</table><div class="hint" style="margin-top:8px">实测=该版本下真实跑量聚合；测算=快照路由×价目立即算；启用中版本不可删（先切别的）；删除进审计</div>';
  box.innerHTML=h;
}
async function activateVer(id){
  await api('POST','/api/admin/config/versions/'+id+'/activate',{});
  CFG=null;toast('已启用版本 #'+id+'（配置已热更生效）');await loadWorkflow();
}
async function estimateVer(id){
  const d=await api('GET','/api/admin/config/versions?limit=50');
  const v=(d.versions||[]).find(x=>x.id===id);
  if(!v||!v.estimate){toast('❌ 该版本无测算数据',false);return}
  renderEstimate('版本 #'+id+' '+(v.label||'')+' 测算明细',v.estimate);
}
async function estimateDraft(){
  let cfg;try{cfg=JSON.parse($('#cfgEditor').value)}catch(e){toast('❌ JSON 语法错误：'+e.message,false);return}
  const est=await api('POST','/api/admin/llm/cost-estimate',{config:cfg});
  renderEstimate('高级模式草稿配置测算（未保存，先比价再定）',est);
}
async function saveAsVersion(){
  const label=($('#verLabel').value||'').trim();
  if(!label){toast('❌ 请填方案名（如「全端侧零成本形态」）',false);return}
  await api('POST','/api/admin/config/versions',{label,note:'工作流编排页手动保存'});
  toast('已保存为使用版本「'+label+'」——版本表可随时一键启用切换产品形态');
  $('#verLabel').value='';loadVersions();
}
async function delVer(id){
  if(!confirm('确认删除配置记录 #'+id+'？（启用中的版本不可删；删除进审计日志）'))return;
  await api('DELETE','/api/admin/config/versions/'+id);
  toast('已删除配置记录 #'+id);loadVersions();
}
function renderEstimate(title,est){
  const row=c=>'<tr><td><b>'+c.slot+'</b></td><td>'+c.provider+' / '+(c.model||'')+'</td><td>'+c.calls+'</td><td>'+c.miss_tokens_per_call+'</td><td>'+c.cached_tokens_per_call+'</td><td>'+c.out_tokens_per_call+'</td><td><b>¥'+c.cost_yuan+'</b></td><td class="hint">'+(c.note||'')+'</td></tr>';
  let h='<h2>💰 '+title+'</h2><div class="grid">'+
    '<div class="kpi"><div class="v">¥'+(est.interview?.per_session_yuan??0)+'</div><div class="l">标准面试每场（测算）</div></div>'+
    '<div class="kpi"><div class="v">¥'+(est.deepdig?.per_session_yuan??0)+'</div><div class="l">简历深挖每次（测算）</div></div>'+
    '<div class="kpi"><div class="v">¥'+(est.sprint?.per_session_yuan??0)+'</div><div class="l">冲刺包每场（测算：LLM ¥'+(est.sprint?.llm_per_session_yuan??0)+' + 语音 ¥'+(est.sprint?.voice_per_session_yuan??0)+'）</div></div></div>';
  h+='<table><tr><th>槽位</th><th>路由</th><th>次数</th><th>未命中 tok/次</th><th>命中 tok/次</th><th>输出 tok/次</th><th>成本</th><th>备注</th></tr>';
  for(const c of (est.interview?.calls||[]))h+=row(c);
  for(const c of (est.deepdig?.calls||[]))h+=row(c);
  h+='</table><div class="hint" style="margin-top:6px">'+(est.note||'')+'</div>';
  const p=$('#estPanel');p.style.display='';p.innerHTML=h;p.scrollIntoView({behavior:'smooth'});
}

/* ---------- 行业过审 ---------- */
async function loadIndustry(){
  const[ev,runs]=await Promise.all([api('GET','/api/admin/industry/events'),api('GET','/api/admin/industry/runs')]);
  let h='<div class="card"><div class="row"><button class="btn" onclick="refreshIndustry()">▶ 立即触发 AI 日更</button>'+
    '<span class="hint">白名单信源抓取 → S25 摘编 → 草稿（需过审后下发）</span></div>'+
    '<table><tr><th>公司</th><th>方向</th><th>类型</th><th>规模</th><th>摘要</th><th>信源</th><th>行动尾巴</th><th>状态</th><th>操作</th></tr>';
  for(const e of (ev.events||[])){
    h+='<tr><td><b>'+e.company+'</b></td><td>'+e.direction+'</td><td><span class="tag '+e.kind+'">'+(e.kind==='hiring'?'扩招':'裁员')+'</span></td><td>'+e.number_label+'</td>'+
      '<td class="muted">'+(e.summary||e.note||'')+'</td><td>'+e.source_name+'</td><td class="muted">'+(e.action_hint||'')+'</td>'+
      '<td><span class="tag '+e.status+'">'+e.status+'</span></td>'+
      '<td>'+(e.status!=='approved'?'<button class="btn mini g" onclick="setEvent(\''+e.id+'\',\'approved\')">过审</button> ':'')+
      (e.status!=='rejected'?'<button class="btn mini y" onclick="setEvent(\''+e.id+'\',\'rejected\')">驳回</button> ':'')+
      '<button class="btn mini ghost" onclick="setEvent(\''+e.id+'\',\'hidden\')">隐藏</button></td></tr>';
  }
  h+='</table><div class="hint" style="margin-top:8px">红线：无信源条目不得过审（信任基线：编造一条裁员=产品信任崩塌）</div></div>';
  h+='<div class="card"><h2>日更审计</h2><table><tr><th>日期</th><th>触发</th><th>抓取</th><th>摘编</th><th>过审</th><th>结果</th><th>备注</th></tr>'+
    (runs.runs||[]).map(r=>'<tr><td>'+r.day+'</td><td>'+r.trigger+'</td><td>'+r.fetched+'</td><td>'+r.drafted+'</td><td>'+r.approved+'</td><td>'+(r.ok?'<span class="ok">ok</span>':'<span class="bad">fail</span>')+'</td><td class="muted">'+(r.note||'')+'</td></tr>').join('')+'</table></div>';
  $('#p-industry').innerHTML=h;
}
async function refreshIndustry(){const r=await api('POST','/api/admin/industry/refresh',{});toast('日更完成：抓取 '+r.detail.fetched+' · 摘编 '+r.detail.drafted+' · '+(r.detail.ok?'LLM 摘编成功':'LLM 摘编失败（见 note，不回退）'));loadIndustry()}
async function setEvent(id,st){await api('POST','/api/admin/industry/status',{id,status:st});toast('事件 '+st);loadIndustry()}

/* ---------- 提示词 ---------- */
async function loadPrompts(){
  const pl=await api('GET','/api/admin/prompts');
  const byId={};(pl.slots||[]).forEach(s=>byId[String(s.slot_id).toUpperCase()]=s);
  const pill=s=>'<span class="pill" onclick="editSlot(\''+s.slot_id+'\')">'+s.slot_id+' v'+s.version+' · '+s.sections+' 段</span>';
  const groups=[
    ['业务槽位（在线链路 · 与工作流节点同一份数据）',['S14','S22','S25']],
    ['解析修复（全槽位共用兜底）',['REPAIR','REPAIR_EN','REPAIR_ZH']]];
  let h='<div class="card" style="border-left:3px solid var(--blue)"><h2>📌 本页是全部提示词的唯一数据源（与工作流编排同一份，原子性说明）</h2>'+
    '<table><tr><th style="width:210px">入口</th><th>定位</th><th>改哪边</th></tr>'+
    '<tr><td><b>工作流编排 · 节点抽屉</b></td><td>按流程节点就地编辑——先看该节点吃什么输入、调哪行代码，再改提示词（推荐主入口）</td><td rowspan="2" style="vertical-align:middle">✅ <b>同一份数据</b>：两处读写同一个槽位文件（config/prompts/*.json），任一处保存即热更全局生效——<b>不存在第二份副本，不会不同步</b>；每次写操作自动存档可回滚，全程审计</td></tr>'+
    '<tr><td><b>提示词工坊（本页）</b></td><td>全部槽位的集中编辑处：批量浏览/整文件 JSON 热更（含资产工坊九槽位；改 L1 纪律片段也只能在这里）</td></tr></table>'+
    '<div class="hint" style="margin-top:6px">「数据动线」页不编辑提示词——那是运行态证据页（实际调了哪行代码/耗时/失败）；要看拼装全文去数据动线点「L3 预览」。</div></div>';
  h+='<div class="card"><h2>槽位目录（点击编辑 · 保存即热更）</h2>';
  for(const g of groups){
    h+='<div class="row" style="margin-top:8px"><span class="hint" style="width:290px">'+g[0]+'</span>'+
      g[1].map(id=>byId[id]?pill(byId[id]):'').join(' ')+'</div>';
  }
  h+='<div class="hint" style="margin-top:8px">缓存纪律：section 里 cache="prefix" 的段落进稳定前缀（同场字节稳定→隐式缓存命中）；动态量（转写/时间戳）只进 cache="tail"。S22 已按此重构（v2）</div></div>'+
    '<div id="slotEditor" class="card" style="display:none"></div>';
  $('#p-prompts').innerHTML=h;
  if(!PROMPTS)PROMPTS=pl;
}
async function editSlot(id){
  const raw=await api('GET','/api/admin/prompts/'+id);
  const box=$('#slotEditor');box.style.display='';
  box.innerHTML='<h2>槽位 '+id.toUpperCase()+'（JSON 整文件热更）</h2><textarea id="slotTA" spellcheck="false">'+JSON.stringify(raw,null,2)+'</textarea>'+
    '<div class="row" style="margin-top:10px"><button class="btn g" onclick="saveSlot(\''+id+'\')">保存并热更</button></div>';
  box.scrollIntoView({behavior:'smooth'});
}
async function saveSlot(id){
  let v;try{v=JSON.parse($('#slotTA').value)}catch(e){toast('❌ JSON 语法错误：'+e.message,false);return}
  if(v.slot_id!==id){toast('❌ slot_id 与路径不一致（须 '+id+'）',false);return}
  await api('PUT','/api/admin/prompts/'+id,v);toast('槽位 '+id+' 已热更');PROMPTS=null;
}

/* ---------- 试发台 ---------- */
async function loadLab(){
  const caps=await api('GET','/api/admin/llm/capabilities');
  const md=await api('GET','/api/admin/models');
  const llmOpts='<option value="">（按 LLM 全局默认路由）</option>'+((md.models||[]).filter(m=>m.kind==='llm'&&!m.disabled).map(m=>'<option value="'+m.id+'">'+esc(m.display_name)+'</option>').join(''));
  const asrOpts='<option value="">（自动：按 iv_asr 绑定/全局）</option>'+((md.models||[]).filter(m=>m.kind==='asr'&&!m.disabled).map(m=>'<option value="'+m.id+'">'+esc(m.display_name)+'</option>').join(''));
  const ttsOpts='<option value="">（自动：按 iv_tts 绑定/全局）</option>'+((md.models||[]).filter(m=>m.kind==='tts'&&!m.disabled).map(m=>'<option value="'+m.id+'">'+esc(m.display_name)+'</option>').join(''));
  let h='<div class="two">';
  h+='<div class="card" style="border-left:3px solid var(--green)"><h2>🔌 连通性试发（验证「我配的 Key 到底通不通」——内容由你定）</h2>'+
    '<div class="row">条目 <select id="labEntry" style="max-width:240px">'+llmOpts+'</select>'+
    '<input id="labText" type="text" value="" style="flex:1;max-width:240px" placeholder="输入试发内容（默认空——内容全由你定）" oninput="probeSyncGo()">'+
    '<button id="labGoBtn" class="btn g" onclick="testHello()" disabled>⚡ 试发</button></div>'+
    '<div class="hint">真实调用所选条目的接入点与 Key；结果显示路由/密钥来源（entry=条目 Key · provider=供应商级旧配置 · none=没配上）/真实回复/耗时</div>'+
    '<div id="labProbeOut" style="margin-top:8px"></div></div>';
  h+='<div class="card"><h2>LLM 槽位试发（走完整链路：装配→路由→缓存模拟→记账）</h2>'+
    '<div class="row">槽位 <input id="tSlot" type="text" value="S22" style="width:80px;background:var(--card-hi);border:1px solid #CBD5E1;color:var(--text);border-radius:8px;padding:6px 8px">'+
    '<button class="btn" onclick="testLLM()">试发</button></div>'+
    '<div class="hint">vars 用 JSON 填充（如 S22 需 qa_pairs）；节点未绑定模型时试发直接报错</div>'+
    '<textarea id="tVars" style="min-height:110px">{\n  "qa_pairs": "问：讲一段量化结果\\n答：转化率提升15%\\n",\n  "batch_size": "1",\n  "persona_directive": "温和引导",\n  "scene_eval_tip": "",\n  "direction": "数据方向",\n  "resume_snapshot": "张三 · 5年后端 · 支付网关重构",\n  "jd_snapshot": "资深后端"\n}</textarea>'+
    '<pre id="llmOut" style="margin-top:10px;font-size:11px;color:var(--mid);white-space:pre-wrap"></pre></div>';
  h+='<div class="card"><h2>ASR 试转写</h2><div class="row">条目 <select id="asrEntry" style="max-width:240px">'+asrOpts+'</select></div>'+
    '<textarea id="tASR" style="min-height:80px" placeholder="粘贴 16k mono wav 的 base64"></textarea>'+
    '<div class="row" style="margin-top:8px"><button class="btn" onclick="testASR()">转写</button><span class="hint" id="asrOut"></span></div></div>';
  h+='<div class="card"><h2>TTS 试合成</h2><div class="row">条目 <select id="ttsEntry" style="max-width:240px">'+ttsOpts+'</select></div>'+
    '<div class="row" style="margin-top:8px"><input id="tTTS" type="text" placeholder="合成文本" style="flex:1;background:var(--card-hi);border:1px solid #CBD5E1;color:var(--text);border-radius:8px;padding:7px 10px">'+
    '<button class="btn" onclick="testTTS()">合成</button></div><div class="hint" id="ttsOut"></div></div>';
  h+='</div>';
  $('#p-lab').innerHTML=h;
  probeSyncGo();
}
async function testHello(){
  const box=$('#labProbeOut');if(!box)return;
  const txt=($('#labText')?$('#labText').value.trim():'');
  const eid=$('#labEntry')?$('#labEntry').value:'';
  if(!txt){box.innerHTML='<span class="muted">请输入试发内容（默认空——内容全由你定）</span>';return}
  box.innerHTML='<span class="muted">试发中…（真实调用所选条目的接入点与 Key，可能数秒）</span>';
  try{const out=await api('POST','/api/admin/llm/probe',{text:txt,entry_id:eid});box.innerHTML=sentEcho(txt,eid)+probeHTML(out.probe)}
  catch(e){box.innerHTML=sentEcho(txt,eid)+probeHTML(null,e.message)}
}
async function testLLM(){
  let vars={};try{vars=JSON.parse($('#tVars').value)}catch(e){}
  const out=await api('POST','/api/admin/llm/test',{slot:$('#tSlot').value.toUpperCase(),vars});
  $('#llmOut').textContent=JSON.stringify(out,null,2);
}
async function testASR(){
  const eid=$('#asrEntry')?$('#asrEntry').value:'';
  const out=await api('POST','/api/admin/asr/test',{audio_b64:$('#tASR').value.trim(),mime:'audio/wav',entry_id:eid});
  $('#asrOut').innerHTML='<span class="ok">'+out.supplier+'</span>：'+out.text.slice(0,60)+'…（'+out.audio_ms+'ms · ¥'+out.cost_yuan.toFixed(4)+(out.via_entry?' · 条目 '+esc(out.via_entry):'')+'）';
}
async function testTTS(){
  const eid=$('#ttsEntry')?$('#ttsEntry').value:'';
  const out=await api('POST','/api/admin/tts/test',{text:$('#tTTS').value,entry_id:eid});
  $('#ttsOut').innerHTML='<span class="ok">'+out.supplier+'</span> 合成成功：'+Math.round(out.audio_b64?out.audio_b64.length/1400:0)+' 秒量级音频（¥'+out.cost_yuan.toFixed(4)+'）'+(out.via_entry?' · 条目 '+esc(out.via_entry):'')+'——base64 已回传（试发台仅显示计量）';
}

/* ═══════════ v3.12.0 提示词优化（FR-A：一键优化 → 对照/编辑 → AI 评估 → 采纳才落盘） ═══════════ */
let PLT=null,PLC=null,PLRUN=null;
const plFmtUnix=s=>{const d=new Date(s*1000);return d.toISOString().replace('T',' ').slice(0,19)};
async function loadPromptlab(){
  const [tg,cf]=await Promise.all([api('GET','/api/admin/promptlab/slots'),api('GET','/api/admin/promptlab/config')]);
  PLT=tg.targets;PLC=cf;
  renderPromptlab();
}
function renderPromptlab(){
  const groups={};(PLT||[]).forEach(t=>{(groups[t.group]=groups[t.group]||[]).push(t)});
  const order=['业务槽位','资产槽位','系统指令','L1 纪律片段'];
  let opts='';
  for(const g of order){
    if(!groups[g])continue;
    opts+='<optgroup label="'+g+'（'+groups[g].length+'）">'+groups[g].map(t=>'<option value="'+t.id+'">'+t.id+' v'+t.version+' · '+esc(t.purpose)+'</option>').join('')+'</optgroup>';
  }
  let h='<div class="card" style="border-left:3px solid var(--acc)"><h2>⚡ 一键优化（GPT 产草稿——永不直接生效，采纳才落盘热更）</h2>'+
    '<div class="row">优化对象 <select id="plSlot" style="max-width:340px" onchange="plLoadRuns()">'+opts+'</select>'+
    '目标语言 <select id="plLang" style="max-width:230px"><option value="zh-CN">zh-CN（只优化不改语言）</option><option value="en-US">en-US（翻译+本地化）</option></select></div>'+
    '<div class="row" style="margin-top:8px"><input id="plExtra" type="text" placeholder="附加指令（可空，如：压缩篇幅 15% / 转美式薪资口径）" style="flex:1;max-width:520px">'+
    '<button class="btn g" onclick="plOptimize()">⚡ 一键优化</button></div>'+
    '<div class="hint" style="margin-top:6px">流程：一键优化 → 左右对照/人工编辑 → 🤖 AI 评估（五维 + ACCEPT/REVISE/REJECT）→ ✅ 采纳并热更。程序硬闸不靠 GPT 自觉：G1 占位符守恒 · G2 结构守恒（slot_id/refs/section 骨架逐项相等，仅 body 可变）· G3 version+1；带 L1 引用的槽位在优化视图里用 <b>&gt;&gt;&gt; [L1:key] 标记</b>包裹共享纪律——采纳时按标记剥离，L1 只能走 L1: 键对象单独优化。评估分与 verdict 以<b>程序复算</b>为最终口径。</div></div>';
  h+='<div id="plWork"></div>';
  h+='<div class="card"><h2>⚙️ 元提示词设置（优化/评估两条 · 后台可编辑可热更——改完下次调用即生效）</h2>'+
    '<div class="row"><button class="btn mini" onclick="plMetaToggle()">展开 / 收起编辑区</button><span class="hint">当前绑定：空 = 继承 LLM 全局默认条目（现网 GPT）</span></div>'+
    '<div id="plMeta" style="display:none;margin-top:8px">'+
    '<div class="hint">优化元提示词（内置默认 = PRD A4 全文，英文）</div><textarea id="plOptP" spellcheck="false" style="min-height:230px">'+esc(PLC.optimizer_prompt)+'</textarea>'+
    '<div class="hint" style="margin-top:8px">评估元提示词（内置默认 = PRD A5 全文，英文）</div><textarea id="plEvP" spellcheck="false" style="min-height:230px">'+esc(PLC.evaluator_prompt)+'</textarea>'+
    '<div class="row" style="margin-top:8px"><button class="btn g" onclick="plMetaSave()">💾 保存并热更</button>'+
    '<button class="btn" onclick="plMetaReset()">↩ 恢复内置默认</button>'+
    '<span class="hint">「恢复默认」= 两条元提示词清空回内置值（PUT 空串语义）</span></div></div></div>';
  h+='<div class="card"><h2>📜 优化历史（当前槽位 · 最近 '+PLC.history_limit+' 条）</h2><div id="plRuns"><span class="muted">加载中…</span></div></div>';
  $('#p-promptlab').innerHTML=h;
  plLoadRuns();
}
async function plOptimize(){
  const slot=$('#plSlot').value,lang=$('#plLang').value;
  const ex=$('#plExtra')?$('#plExtra').value.trim():'';
  toast('⏳ 优化中…（真实调用 LLM，长文槽位可能 1–2 分钟）');
  const out=await api('POST','/api/admin/promptlab/optimize',{slot_id:slot,target_language:lang,extra_instructions:ex});
  PLRUN=await api('GET','/api/admin/promptlab/runs/'+out.run_id);
  plRenderWork(out);
  plLoadRuns();
  const pc=out.placeholders_check||{};
  if((pc.missing&&pc.missing.length)||(pc.added&&pc.added.length)){
    toast('⚠️ 占位符 diff：缺失 '+JSON.stringify(pc.missing)+' / 新增 '+JSON.stringify(pc.added)+'（G1 会在采纳时硬拦）',false);
  }else{toast('✅ 优化完成 run#'+out.run_id+'（草稿）——占位符守恒预检通过')}
}
function plPhHTML(pc){
  if(!pc)return '';
  const ok=!((pc.missing||[]).length||(pc.added||[]).length);
  return '<span class="hint" style="color:'+(ok?'var(--green)':'var(--red)')+'">占位符：保留 '+((pc.kept||[]).length)+' · 缺失 '+JSON.stringify(pc.missing||[])+' · 新增 '+JSON.stringify(pc.added||[])+'</span>';
}
function plRenderWork(opt){
  let base={};try{base=JSON.parse(PLRUN.base_snapshot)}catch(e){}
  let h='<div class="card" style="margin-top:12px"><h2>run#'+PLRUN.id+' · '+PLRUN.slot_id+' · '+PLRUN.target_language+
    ' · 状态 <span style="color:'+(PLRUN.status==='adopted'?'var(--green)':PLRUN.status==='rejected'?'var(--red)':'var(--blue)')+'">'+PLRUN.status+'</span></h2>'+
    '<div class="two">'+
    '<div><div class="hint">原稿（只读 · 优化时快照；带 &gt;&gt;&gt;[L1:key] 标记 = 共享纪律，优化器不改、采纳时剥离）</div>'+
    '<textarea readonly spellcheck="false" style="min-height:340px">'+esc(base.l3||'')+'</textarea></div>'+
    '<div><div class="hint">优化稿（可编辑 · 💾 保存编辑回写 run）</div>'+
    '<textarea id="plCand" spellcheck="false" style="min-height:340px">'+esc(PLRUN.candidate||'')+'</textarea>'+
    '<div class="row" style="margin-top:6px"><button class="btn mini" onclick="plSaveCand()">💾 保存编辑</button>'+(opt?plPhHTML(opt.placeholders_check):'')+'</div></div></div>';
  if(opt){
    if(opt.notes&&opt.notes.length)h+='<div class="hint" style="margin-top:6px">优化器 notes：'+opt.notes.map(esc).join('；')+'</div>';
    if(opt.flags&&opt.flags.length)h+='<div class="hint" style="margin-top:4px;color:var(--yellow)">⚠ flags：'+opt.flags.map(esc).join('；')+'</div>';
    if(opt.meta)h+='<div class="hint" style="margin-top:4px">本次调用：'+esc(opt.meta.provider+' / '+opt.meta.model)+' · 出 '+opt.meta.tokens_out+' tok · '+opt.meta.latency_ms+'ms · ¥'+Number(opt.meta.cost_yuan||0).toFixed(5)+'（biz=admin 归因，不混业务成本）</div>';
  }
  h+='<div id="plEval">'+(PLRUN.eval_result?plEvalHTML(PLRUN.eval_result):'')+'</div>';
  const closed=PLRUN.status==='adopted'||PLRUN.status==='rejected';
  if(!closed){
    h+='<div class="row" style="margin-top:10px">'+
      '<button class="btn" onclick="plEvaluate()">🤖 AI 评估</button>'+
      '<button class="btn g" onclick="plAdopt()">✅ 采纳并热更</button>'+
      '<button class="btn" style="border-color:var(--red);color:var(--red)" onclick="plReject()">✕ 放弃</button>'+
      '<span class="hint">评估不强制（可跳过直接采纳）；verdict=REJECT 时采纳需二次确认。采纳走既有热更四步管线 + 自动版本快照 + 审计</span></div>';
  }
  h+='</div>';
  $('#plWork').innerHTML=h;
}
async function plSaveCand(){
  const c=$('#plCand').value;
  if(!c.trim()){toast('❌ candidate 不能为空',false);return}
  await api('PUT','/api/admin/promptlab/runs/'+PLRUN.id,{candidate:c});
  PLRUN.candidate=c;
  toast('✅ 编辑已保存到 run#'+PLRUN.id);
}
function plEvalHTML(raw){
  let ev=null;try{ev=typeof raw==='string'?JSON.parse(raw):raw}catch(e){}
  if(!ev||!ev.verdict)return '';
  const dims=[['contract_preservation','契约守恒（硬闸：非 5 必 REJECT）'],['semantic_fidelity','语义保真'],['target_language_quality','目标语言质量'],['robustness','健壮性'],['efficiency','效率']];
  const vc={ACCEPT:'var(--green)',REVISE:'var(--yellow)',REJECT:'var(--red)'};
  let h='<div class="card" style="margin-top:10px;border-left:3px solid '+(vc[ev.verdict]||'var(--mid)')+'"><h2>🤖 评估：<b style="color:'+(vc[ev.verdict]||'')+'">'+ev.verdict+'</b> · 加权 '+ev.weighted_average+
    (ev.corrected_by_program?' <span class="hint" style="color:var(--yellow)">（评估器判定被程序复核修正：LLM 原判 '+ev.llm_weighted_average+'）</span>':'')+'</h2>';
  h+=dims.map(d=>{const s=ev.scores&&ev.scores[d[0]]?ev.scores[d[0]]:0;
    return '<div class="row" style="margin:3px 0"><span class="hint" style="width:220px">'+d[1]+'</span>'+
    '<div style="flex:1;height:8px;background:var(--card-hi);border-radius:4px;overflow:hidden"><div style="width:'+(s/5*100)+'%;height:8px;background:'+(s>=4?'var(--green)':s>=3?'var(--yellow)':'var(--red)')+'"></div></div>'+
    '<b style="width:26px;text-align:right">'+s+'</b></div>'}).join('');
  if(ev.issues&&ev.issues.length)h+='<table style="margin-top:8px"><tr><th>级别</th><th>位置</th><th>问题</th><th>修法</th></tr>'+
    ev.issues.map(i=>'<tr><td><span class="tag '+(i.severity==='blocker'?'rejected':i.severity==='major'?'pending':'hit')+'">'+esc(i.severity)+'</span></td><td class="muted" style="max-width:260px">'+esc(i.location||'')+'</td><td>'+esc(i.problem||'')+'</td><td>'+esc(i.fix||'')+'</td></tr>').join('')+'</table>';
  if(ev.summary)h+='<div class="hint" style="margin-top:6px">'+esc(ev.summary)+'</div>';
  return h+'</div>';
}
async function plEvaluate(){
  const c=$('#plCand')?$('#plCand').value:PLRUN.candidate;
  if(c!==PLRUN.candidate){await api('PUT','/api/admin/promptlab/runs/'+PLRUN.id,{candidate:c});PLRUN.candidate=c}
  toast('⏳ 评估中…（对照原稿逐行审优化稿，约半分钟）');
  const out=await api('POST','/api/admin/promptlab/runs/'+PLRUN.id+'/evaluate',{});
  PLRUN.eval_result=JSON.stringify(out.eval);PLRUN.status='evaluated';
  $('#plEval').innerHTML=plEvalHTML(out.eval);
  toast('🤖 评估完成：'+out.eval.verdict+'（加权 '+out.eval.weighted_average+'）'+(out.eval.corrected_by_program?'——已按程序复算修正':''));
  plLoadRuns();
}
async function plAdopt(){
  const c=$('#plCand')?$('#plCand').value:PLRUN.candidate;
  if(c!==PLRUN.candidate){await api('PUT','/api/admin/promptlab/runs/'+PLRUN.id,{candidate:c});PLRUN.candidate=c}
  let body={};
  if(PLRUN.eval_result){
    let ev=null;try{ev=JSON.parse(PLRUN.eval_result)}catch(e){}
    if(ev&&ev.verdict==='REJECT'){
      const majors=(ev.issues||[]).filter(i=>i.severity==='blocker'||i.severity==='major').map(i=>'['+i.severity+'] '+i.problem).join('\n');
      if(!confirm('评估判定 REJECT，仍要采纳？\n\n'+(majors||'（评估器未给出明细）')+'\n\n带病上线风险自负——建议先按 issues 修改草稿再评估。'))return;
      body.confirm_reject=true;
    }
  }
  const out=await api('POST','/api/admin/promptlab/runs/'+PLRUN.id+'/adopt',body);
  toast('✅ 已采纳并热更：'+out.written+'（自动版本快照 #'+out.snapshot_id+'，可回滚）');
  if(out.merge_notes&&out.merge_notes.length)toast('⚠️ 段落对齐提示：'+out.merge_notes.join('；'),false);
  PLRUN.status='adopted';
  plRenderWork(null);
  plLoadRuns();
}
async function plReject(){
  if(!confirm('放弃 run#'+PLRUN.id+'？（草稿保留在历史，可随时回看）'))return;
  await api('POST','/api/admin/promptlab/runs/'+PLRUN.id+'/reject',{});
  PLRUN.status='rejected';plRenderWork(null);plLoadRuns();
  toast('已放弃 run#'+PLRUN.id);
}
async function plLoadRuns(){
  const box=$('#plRuns');if(!box)return;
  const slot=$('#plSlot')?$('#plSlot').value:'';
  const lim=PLC?PLC.history_limit:50;
  const out=await api('GET','/api/admin/promptlab/runs?slot_id='+(slot?encodeURIComponent(slot):'')+'&limit='+lim);
  const stc={draft:'var(--mid)',evaluated:'var(--blue)',adopted:'var(--green)',rejected:'var(--red)'};
  box.innerHTML=(out.runs||[]).map(r=>'<div class="row" style="padding:5px 0;border-bottom:1px solid #E2E8F0">'+
    '<b>#'+r.id+'</b><span class="hint" style="width:90px">'+r.slot_id+'</span><span class="hint" style="width:56px">'+r.target_language+'</span>'+
    (r.eval?'<span class="hint" style="width:120px;color:'+(r.eval.verdict==='ACCEPT'?'var(--green)':r.eval.verdict==='REJECT'?'var(--red)':'var(--yellow)')+'">'+r.eval.verdict+' '+r.eval.weighted_average+'</span>':'<span class="hint" style="width:120px">未评估</span>')+
    '<span style="color:'+(stc[r.status]||'')+';width:70px">'+r.status+'</span>'+
    '<span class="hint" style="width:150px">'+plFmtUnix(r.created_at)+'</span>'+
    '<span class="hint" style="flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">'+esc(r.candidate_head||'')+'</span>'+
    '<button class="btn mini" onclick="plOpen('+r.id+')">回看</button></div>').join('')||
    '<div class="hint">暂无记录（对该对象点「⚡ 一键优化」即产生）</div>';
}
async function plOpen(id){
  PLRUN=await api('GET','/api/admin/promptlab/runs/'+id);
  plRenderWork(null);
  toast('已载入 run#'+id+'（'+PLRUN.status+'）'+(PLRUN.status==='adopted'||PLRUN.status==='rejected'?'——历史只读':'——可继续编辑/评估/采纳'));
}
function plMetaToggle(){const m=$('#plMeta');m.style.display=m.style.display==='none'?'':'none'}
async function plMetaSave(){
  const o=$('#plOptP').value,e=$('#plEvP').value;
  await api('PUT','/api/admin/promptlab/config',{optimizer_prompt:o,evaluator_prompt:e,model_binding:PLC.model_binding,target_language_default:PLC.target_language_default,history_limit:PLC.history_limit});
  PLC=await api('GET','/api/admin/promptlab/config');
  toast('✅ 元提示词已保存并热更（下次优化/评估调用即用新文）');
}
async function plMetaReset(){
  if(!confirm('两条元提示词恢复内置默认（PRD A4/A5 全文）？'))return;
  await api('PUT','/api/admin/promptlab/config',{optimizer_prompt:'',evaluator_prompt:'',model_binding:PLC.model_binding,target_language_default:PLC.target_language_default,history_limit:PLC.history_limit});
  PLC=await api('GET','/api/admin/promptlab/config');
  $('#plOptP').value=PLC.optimizer_prompt;$('#plEvP').value=PLC.evaluator_prompt;
  toast('↩ 已恢复内置默认并热更');
}

$('#tok').value=TOK;
loadAll();

/* ═══════════ v3.5.2 数据动线（链路检测与定位） ═══════════ */
async function loadTraces(){
  const [pl,trs,errs]=await Promise.all([
    api('GET','/api/admin/pipeline'),
    api('GET','/api/admin/traces?limit=50'),
    api('GET','/api/admin/llm/errors?days=14')]);
  let h='';
  // v3.9.2 定位说明：本页=运行态证据，与工作流编排（配置态）互补不重复
  h+='<div class="card" style="border-left:3px solid var(--blue)"><h2>📌 本页 = 运行态证据（与「工作流编排」互补，不重复配置）</h2>'+
    '<table><tr><th style="width:400px">你想干什么</th><th>去哪里</th></tr>'+
    '<tr><td>改某个节点用哪个模型 / 改提示词（<b>配置态</b>：设计上该用谁）</td><td><b>工作流编排</b>：节点卡片选模型；节点抽屉改提示词（与提示词工坊同一份数据）</td></tr>'+
    '<tr><td>看刚才实际发生了什么：哪行代码、耗时、失败原因、真实成本（<b>运行态</b>：实际用了谁）</td><td><b>本页</b>：链路图谱（实测调用点）+ 动线步骤树（含 file:line）；改完配置下一次调用即刻在这里反映</td></tr></table></div>';
  // 错误红条
  if(errs.total_fails>0){
    h+='<div class="card" style="border-left:3px solid var(--red)"><h2 style="color:var(--red)">⚠ LLM 调用失败 '+errs.total_fails+' 次（14 日）——LIVE 场次可能已降级</h2><table><tr><th>业务</th><th>槽位</th><th>供应商</th><th>失败</th><th>最近</th></tr>'+
      errs.errors.map(e=>'<tr><td>'+e.biz+'</td><td><b>'+e.slot+'</b></td><td>'+e.provider+'</td><td>'+e.fails+'</td><td>'+e.last_at+'</td></tr>').join('')+'</table></div>';
  }
  // 静态链路图谱 × 实测调用点
  h+='<div class="card"><h2>数据链路图谱（业务 → 阶段 → 槽位 → 实测调用点）</h2>'+
    '<div class="hint" style="margin-bottom:8px">实测调用点来自 llm_calls.caller（runtime.Caller 运行时捕获——代码挪行号自动跟）；点「L3 预览」看槽位拼装全文；点动线看完整步骤树</div>'+
    '<table><tr><th>业务</th><th>阶段</th><th>槽位</th><th>传入变量</th><th>缓存</th><th>实测调用点（函数 · file:line）</th><th></th></tr>'+
    pl.pipeline.map(p=>{
      const lcs=(p.live_callers||[]).map(c=>
        '<div>['+(c.biz||'')+'] '+esc(c.caller||'（未记录）')+' · <b>'+c.calls+'</b> 次'+(c.fail>0?' · <span style="color:var(--red)">失败 '+c.fail+'</span>':'')+' · ¥'+c.cost_yuan+' · 至 '+String(c.last_at).slice(0,16)+'</div>').join('')||'<span class="muted">14 日内无调用</span>';
      return '<tr><td>'+p.biz+'</td><td>'+p.stage+'</td><td><b>'+p.slot+'</b></td><td class="muted">'+(p.vars||[]).join('、')+'</td><td>'+
        (p.cached?'<span class="tag hit">前缀缓存</span>':'-')+'</td><td style="font-size:11px">'+lcs+'</td>'+
        '<td>'+(p.slot&&!p.slot.includes('任意')?'<button class="btn mini" onclick="previewSlot(\''+p.slot+'\')">L3 预览</button>':'')+'</td></tr>';
    }).join('')+'</table></div>';
  // 动线列表
  h+='<div class="card"><h2>最近数据动线（50 条）</h2><table><tr><th>时间</th><th>业务</th><th>归因</th><th>耗时</th><th>步骤</th><th>结果</th><th></th></tr>'+
    (trs.traces||[]).map(t=>'<tr><td>'+String(t.created_at).replace('T',' ').slice(0,19)+'</td><td><b>'+t.kind+'</b></td><td class="muted">'+esc(t.biz_id||t.account||'')+'</td><td>'+t.total_ms+' ms</td><td>'+t.steps+'</td><td>'+
      (t.ok?'<span class="tag approved">OK</span>':'<span class="tag rejected" title="'+esc(t.error||'')+'">失败</span>')+'</td>'+
      '<td><button class="btn mini" onclick="showTrace(\''+t.id+'\')">步骤树</button></td></tr>').join('')+
    ((trs.traces||[]).length?'':'<tr><td colspan=7 class="muted">暂无动线（跑一次深挖/面试/试发即形成；带 Biz 归因的调用自动开账）</td></tr>')+
    '</table><div class="hint" style="margin-top:8px">步骤树含每步 code_ref（file:line）——数据在哪个节点、哪个函数、哪一行传输与调用大模型，一眼定位</div></div>';
  h+='<div class="card" id="traceDetail"></div>';
  h+='<div class="card" id="previewBox"></div>';
  $('#p-traces').innerHTML=h;
}
function stepRow(st,depth){
  const pad=depth*18;
  let r='<tr style="'+(st.error?'color:var(--red)':'')+'"><td style="padding-left:'+pad+'px">'+(depth>0?'└ ':'')+st.id+'</td><td>'+esc(st.title)+'</td>'+
    '<td style="font-size:11px;font-family:monospace">'+esc(st.fn||'')+'<br>'+esc(st.code_ref||'')+'</td><td>'+st.dur_ms+' ms</td>';
  const metas=Object.entries(st.meta||{}).map(([k,v])=>k+'='+esc(v)).join(' · ');
  r+='<td style="font-size:11px">'+(st.decision?'判定：'+esc(st.decision)+'<br>':'')+(st.note?'备注：'+esc(st.note)+'<br>':'')+metas+
    (st.output?'<br>产出：'+esc(st.output):'')+(st.error?'<br>错误：'+esc(st.error):'')+'</td></tr>';
  (st.children||[]).forEach(c=>{r+=stepRow(c,depth+1)});
  return r;
}
async function showTrace(id){
  const t=await api('GET','/api/admin/traces/'+id);
  let h='<h2>动线 '+t.id+'（'+t.kind+' · '+t.total_ms+' ms · '+(t.ok?'成功':'失败：'+esc(t.error||''))+'）</h2>'+
    '<table><tr><th>步骤</th><th>说明</th><th>函数 / 代码位置</th><th>耗时</th><th>判定 / 产出 / 用量</th></tr>';
  (t.steps||[]).forEach(st=>{h+=stepRow(st,0)});
  h+='</table><div class="hint" style="margin-top:6px">code_ref 为运行时 runtime.Caller 捕获（代码挪行号自动跟）；调用原文/完整输出在 data/llm_logs/（body/res 成对 + curl 复现）；解析被拒原文在 data/parse-fails/</div>';
  $('#traceDetail').innerHTML=h;
  $('#traceDetail').scrollIntoView({behavior:'smooth'});
}
async function previewSlot(slot){
  const p=await api('GET','/api/admin/prompts/'+slot+'/preview');
  let h='<h2>槽位 '+p.slot_id+' v'+p.version+' L3 拼装预览（前缀 '+p.prefix_chars+' 字 / 尾部 '+p.tail_chars+' 字）</h2>'+
    '<div class="hint" style="margin-bottom:8px">前缀=缓存命中区（场内字节稳定→隐式缓存直接命中，命中价约输入价 10%-20%）；示例值仅预览用，产物永不下发客户端</div>'+
    '<table><tr><th>段</th><th>cache 区</th><th>L1 引用</th><th>变量</th><th>字数</th></tr>'+
    p.sections.map(s=>'<tr><td>'+s.section_id+'</td><td><span class="tag '+(String(s.cache).startsWith('prefix')?'hit':'')+'">'+s.cache+'</span></td><td class="muted">'+(s.refs||[]).join(',')+'</td><td class="muted">'+(s.variables||[]).join(',')+'</td><td>'+s.chars+'</td></tr>').join('')+'</table>'+
    '<h3 style="margin-top:10px">前缀（system · 缓存区）</h3><pre style="white-space:pre-wrap;background:var(--bg);padding:10px;border-radius:8px;max-height:260px;overflow:auto">'+esc(p.prefix)+'</pre>'+
    '<h3 style="margin-top:10px">尾部（user · 每轮全价）</h3><pre style="white-space:pre-wrap;background:var(--bg);padding:10px;border-radius:8px;max-height:260px;overflow:auto">'+esc(p.tail)+'</pre>';
  $('#previewBox').innerHTML=h;
  $('#previewBox').scrollIntoView({behavior:'smooth'});
}
function esc(s){return String(s??'').replace(/[&<>"]/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c]))}
</script>
</body>
</html>`

// handleAdminPage GET /admin —— 运营后台页（自包含；数据接口走 admin 鉴权）
func (s *Server) handleAdminPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(adminPageHTML))
}
