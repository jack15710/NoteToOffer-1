package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/resume"
	"pivotpath/server/internal/studentresume"
)

// promptVersionRow prompt_versions 的展示行（含正文；只在后台页使用，不写日志）。
type promptVersionRow struct {
	Slot      string
	Version   int
	Status    string
	Checksum  string
	Notes     string
	CreatedAt string
	Body      string
}

// promptSlotView 后台“Prompt 槽位”一行：运行时/配置/DB 三方合并后的唯一视图。
type promptSlotView struct {
	Slot          string
	Kind          string // runtime | config | aux
	Purpose       string
	Caller        string
	Node          string
	Stage         string
	Variables     []string
	Status        string // active | retired | compat | missing
	Language      string // en/zh/...；空=语言中立
	UserFlow      string // 用户动线/阶段（后台展示，不参与路由）
	CurrentID     string
	CurrentVer    int
	CurrentBody   string
	CurrentSum    string
	DefaultBody   string
	DefaultSource string
	DefaultSum    string
	RuntimeSource string // db | embed | file | missing
	Versions      int
	LatestAt      string
	Stale         bool // 当前 DB active 与当前 embed 默认不一致（仅 runtime 标记）
	Notes         string
}

func sum16(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])[:16]
}

// legacyFlowSlots 旧 deepdig/资产线槽位：仍可能被 /api/deepdig/*、旧报告读取，但不在 v7.1
// snapshot→P1→report→confirm→P2 主流程；后台默认折叠为 legacy，不冒充当前主链。
// toolPromptSlots 图片/工具入口专属槽位：入口从 iOS 移除后统一退役，后台单独分组。
var toolPromptSlots = map[string]bool{
	"ALIGN_JD_EN": true, "ALIGN_JD_ZH": true,
	"ALIGN_LIGHT_EN": true, "ALIGN_LIGHT_ZH": true,
	"DIRECTION_EXPLORE": true,
	"BRAG_ORGANIZE_EN":  true,
}

func isToolPromptSlot(slot string) bool {
	return toolPromptSlots[strings.ToUpper(strings.TrimSpace(slot))]
}

var legacyFlowSlots = map[string]bool{
	// 旧 deepdig / 资产 / 圆桌 / 润色 / 预演 / 盘点 / 随记整理 / 落版评分 / 卡片改写：
	// 代码仍有兼容调用，但不在 v7.1 主流程；后台默认折叠，不冒充 Active。
	"S11": true, "S12": true, "S13": true, "S15": true, "S16": true, "S17": true, "S18": true, "S19": true,
	"S20": true, "S21": true, "S26": true, "S27": true, "S30": true, "S31": true, "S32": true, "S33": true,
	"S34": true, "S35": true, "S36": true, "S37": true, "S39": true, "S40": true, "S41": true,
	"S54": true, "S55": true, "S58": true, "S59": true,
	"S36A": true, "S36B": true, "S36D": true,
	// 已并入 variant/digest，不再作为独立主流程槽位。
	"ALIGN_LIGHT_EN": true, "ALIGN_LIGHT_ZH": true,
	"BRAG_ORGANIZE_EN": true,
}

func shortText(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func uniqueVars(body string) []string {
	seen := map[string]bool{}
	out := []string{}
	for {
		i := strings.Index(body, "{{")
		if i < 0 {
			break
		}
		j := strings.Index(body[i+2:], "}}")
		if j < 0 {
			break
		}
		v := strings.TrimSpace(body[i+2 : i+2+j])
		// P1 正文里 {{NAME}} 是“无姓名”示例字面量，不是输入变量；不要误报为变量。
		if strings.EqualFold(v, "NAME") {
			body = body[i+2+j+2:]
			continue
		}
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
		body = body[i+2+j+2:]
	}
	sort.Strings(out)
	return out
}

// promptSlotViews 从三个真实来源生成槽位清单：
//   - 运行时注册表 resume.EmbeddedRuntimePromptSlots（含 P1/P2/align/direction/brag/job）；
//   - config.Manager.Slots()（配置目录里的 S*/G*/REPAIR）；
//   - prompt_versions（当前 active/历史版本/来源/最近发布）。
//
// 页面不再手写槽位 ID 列表；退役状态来自 NodeLifecycle + 文件 status。
func (s *Server) promptSlotViews() []promptSlotView {
	versions := map[string][]promptVersionRow{}
	if rows, err := s.Store.DB.Query(`SELECT slot,version,status,checksum,COALESCE(notes,''),created_at,COALESCE(body,'')
		FROM prompt_versions ORDER BY slot,version`); err == nil {
		for rows.Next() {
			var v promptVersionRow
			if rows.Scan(&v.Slot, &v.Version, &v.Status, &v.Checksum, &v.Notes, &v.CreatedAt, &v.Body) == nil {
				key := strings.ToUpper(strings.TrimSpace(v.Slot))
				versions[key] = append(versions[key], v)
			}
		}
		rows.Close()
	}

	bySlot := map[string]*promptSlotView{}
	put := func(v promptSlotView) { bySlot[strings.ToUpper(v.Slot)] = &v }

	// 1) 运行时槽位（embed 默认 + metadata）。
	for _, sl := range resume.EmbeddedRuntimePromptSlots() {
		body, _ := resume.DefaultRuntimePromptBody(sl.Slot)
		view := promptSlotView{
			Slot: sl.Slot, Kind: "runtime", Purpose: sl.Purpose, Caller: sl.Caller,
			Node: sl.Node, Stage: sl.Stage, Language: sl.Language, UserFlow: sl.UserFlow,
			Variables: uniqueVars(body), DefaultBody: body, DefaultSource: sl.Source, DefaultSum: sum16(body),
		}
		if legacyFlowSlots[strings.ToUpper(sl.Slot)] {
			view.Status = "legacy"
			view.Purpose = "已并入 variant/退役（不在 v7.1 主流程）：" + view.Purpose
		}
		put(view)
	}

	// 1.5) 学生线独立槽位（不混入普通流程）。
	for _, sl := range studentresume.PromptSlots() {
		body, _ := studentresume.DefaultBody(sl.Slot)
		put(promptSlotView{
			Slot: sl.Slot, Kind: "student", Purpose: sl.Purpose, Caller: sl.Caller,
			Node: sl.Node, Stage: sl.Stage, Language: sl.Language, UserFlow: sl.UserFlow,
			Variables: uniqueVars(body), DefaultBody: body, DefaultSource: sl.Source, DefaultSum: sum16(body),
		})
	}

	// 2) 配置目录槽位（file 默认 + Slot 变量/状态 + NodeCatalog 用途/调用方）。
	for id, sl := range s.Cfg.Slots() {
		if sl == nil {
			continue
		}
		body := ""
		if raw, ok := s.Cfg.SlotRaw(id); ok {
			body = string(raw)
		}
		view := promptSlotView{
			Slot: sl.SlotID, Kind: "config", Variables: append([]string(nil), sl.Variables...),
			Language: sl.Language, DefaultBody: body, DefaultSource: "file:prompts/" + strings.ToLower(sl.SlotID) + ".json",
			DefaultSum: sum16(body), Status: sl.Status,
		}
		if len(view.Variables) == 0 {
			view.Variables = uniqueVars(body)
		}
		if nd, ok := config.NodeDescByID(strings.ToLower(sl.SlotID)); ok {
			view.Purpose = nd.Name + "：" + shortText(nd.Desc, 100)
			view.Caller = nd.Calls
			view.Node = nd.Name + (" (" + nd.ID + ")")
			view.Stage = nd.Stage
			view.UserFlow = laneLabel(nd.Lane) + " · " + nd.Stage
			view.Status = config.NodeLifecycle(strings.ToLower(sl.SlotID))
		}
		if legacyFlowSlots[strings.ToUpper(sl.SlotID)] {
			view.Status = "legacy"
			view.Purpose = "旧 deepdig/资产线兼容（不在 v7.1 简历主链）：" + view.Purpose
		}
		if ov := promptUserFlowOverride(sl.SlotID); ov != "" {
			view.UserFlow = ov
		}
		if view.Purpose == "" {
			if p, ok := promptLabPurposes[sl.SlotID]; ok {
				view.Purpose = p
			} else {
				view.Purpose = "配置槽位（无节点绑定，按 Prompt 正文消费）"
			}
		}
		if view.Caller == "" {
			view.Caller = "配置槽位 / runtimecfg"
		}
		put(view)
	}

	// 3) 合并 DB 版本信息（active 取最高 version；统计/最近发布取全部行）。
	for slot, vs := range versions {
		v, ok := bySlot[slot]
		if !ok {
			// 历史 DB 行但当前代码不再注册：保留展示，标 missing/retired。
			v = &promptSlotView{Slot: slot, Kind: "aux", Purpose: "历史/未注册槽位（当前注册表无此项，保留只读）", Status: "missing"}
			bySlot[slot] = v
		}
		v.Versions = len(vs)
		active := -1
		for i := range vs {
			if vs[i].Status == "active" && (active < 0 || vs[i].Version > vs[active].Version) {
				active = i
			}
			if vs[i].CreatedAt > v.LatestAt {
				v.LatestAt = vs[i].CreatedAt
			}
		}
		if active >= 0 {
			v.CurrentID = "pv_" + strings.ToLower(vs[active].Slot) + "_v" + fmt.Sprint(vs[active].Version)
			v.CurrentVer = vs[active].Version
			v.CurrentBody = vs[active].Body
			v.CurrentSum = vs[active].Checksum
			v.Notes = vs[active].Notes
			if v.Status == "" {
				v.Status = "active"
			}
			switch {
			case v.CurrentBody != "":
				v.RuntimeSource = "db"
			case strings.HasPrefix(vs[active].Notes, "embed:"):
				v.RuntimeSource = "embed"
			default:
				v.RuntimeSource = "file"
			}
		} else if v.Status == "" || v.Status == "active" {
			v.Status = "retired"
		}
		if v.RuntimeSource == "" {
			if v.Kind == "runtime" {
				v.RuntimeSource = "embed (fallback)"
			} else if v.DefaultBody != "" {
				v.RuntimeSource = "file (fallback)"
			} else {
				v.RuntimeSource = "missing"
			}
		}
		if v.Kind == "runtime" && v.CurrentBody != "" && v.DefaultBody != "" && v.CurrentSum != v.DefaultSum {
			v.Stale = true
		}
	}
	out := make([]promptSlotView, 0, len(bySlot))
	for _, v := range bySlot {
		out = append(out, *v)
	}
	priority := map[string]int{"P1_REVIEW_EN": 0, "P2_REWRITE_EN": 1}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind == "runtime"
		}
		if out[i].Kind == "runtime" {
			pi, oki := priority[out[i].Slot]
			pj, okj := priority[out[j].Slot]
			if oki || okj {
				if !oki {
					pi = 2
				}
				if !okj {
					pj = 2
				}
				if pi != pj {
					return pi < pj
				}
			}
		}
		return out[i].Slot < out[j].Slot
	})
	return out
}

func promptStatusBadge(v promptSlotView) string {
	switch v.Status {
	case "active":
		return `<span class="pp-badge ok">active</span>`
	case "retired":
		return `<span class="pp-badge low">retired</span>`
	case "compat":
		return `<span class="pp-badge low">compat</span>`
	case "legacy":
		return `<span class="pp-badge low">legacy</span>`
	default:
		return `<span class="pp-badge risk-mid">` + esc(orStr3(v.Status, "missing")) + `</span>`
	}
}

func promptSourceLabel(v promptSlotView) string {
	src := v.RuntimeSource
	if src == "" {
		src = "missing"
	}
	return src + " ← " + orStr3(v.DefaultSource, "unknown")
}

func (s *Server) promptSlotCard(b *strings.Builder, v promptSlotView) {
	vars := "—"
	if len(v.Variables) > 0 {
		vars = strings.Join(v.Variables, ", ")
	}
	fmt.Fprintf(b, `<div class="prompt-row" id="slot-%s">
<div class="prompt-row-main">
  <div><code class="prompt-id">%s</code> %s <span class="pp-badge">%s</span> <span class="pp-badge low">%s</span> <span class="pp-badge low">%s</span></div>
  <div class="prompt-purpose">%s</div>
  <div class="prompt-meta"><b>用户动线/阶段：</b>%s</div>
  <div class="prompt-meta"><b>调用方：</b>%s · <b>节点/阶段：</b>%s%s</div>
  <div class="prompt-meta"><b>变量（%d）：</b>%s</div>
  <div class="prompt-meta"><b>当前：</b>v%d · %s · 默认 %s · checksum %s · 最近发布 %s</div>
  %s
</div>
<div class="prompt-row-action"><button type="button" class="pp-btn ghost" data-pp-prompt-edit="%s">编辑正文</button></div>
</div>`,
		esc(v.Slot), esc(v.Slot), promptStatusBadge(v), esc(orStr3(v.Kind, "config")), esc(orStr3(v.Status, "missing")),
		esc(languageLabel(v.Language)),
		esc(orStr3(v.Purpose, "（未登记用途）")), esc(orStr3(v.UserFlow, "未登记（请补 NodeDesc/UserFlow）")),
		esc(orStr3(v.Caller, "—")), esc(orStr3(v.Node, "—")),
		func() string {
			if v.Stage == "" {
				return ""
			}
			return " · " + esc(v.Stage)
		}(),
		len(v.Variables), esc(vars), v.CurrentVer, esc(promptSourceLabel(v)), esc(v.DefaultSource),
		esc(orStr3(v.CurrentSum, v.DefaultSum)), esc(orStr3(v.LatestAt, "—")),
		func() string {
			if v.Stale {
				return `<div class="prompt-warn">⚠️ DB active 与当前默认 checksum 不同；P1/P2 必须使用最新英文默认。</div>`
			}
			return ""
		}(),
		esc(v.Slot))
}

// promptDrawer 单一编辑抽屉（drawer 在页面末尾、只含一个 form；列表不再嵌套 form/details）。
func promptDrawerHTML() string {
	return `<div class="pp-probe-backdrop" id="ppPromptBackdrop">
  <div class="pp-probe-panel" role="dialog" aria-modal="true" aria-labelledby="ppPromptTitle">
    <div class="pp-probe-head"><b id="ppPromptTitle">编辑 Prompt 槽位</b><button type="button" class="pp-btn ghost" id="ppPromptClose">关闭</button></div>
    <div class="pp-probe-body">
      <div class="pp-probe-meta" id="ppPromptMeta"></div>
      <form method="post" action="/admin/platform/prompts/publish" id="ppPromptForm" data-pp-native="1">
        <input type="hidden" name="slot" id="ppPromptSlot">
        <input type="hidden" name="mode" id="ppPromptMode" value="save">
        <label class="pp-muted" style="display:flex;flex-direction:column;gap:6px">正文
          <textarea class="pp-input prompt-body" name="body" id="ppPromptBody" spellcheck="false"></textarea>
        </label>
        <div class="prompt-form-row">
          <input class="pp-input" name="note" id="ppPromptNote" placeholder="变更说明（会写审计）">
          <input class="pp-input" name="actor" id="ppPromptActor" placeholder="操作人" value="ops" style="max-width:120px">
          <button class="pp-btn" type="submit">发布新版本</button>
          <button class="pp-btn ghost" type="button" id="ppPromptReset">恢复当前默认</button>
        </div>
        <div class="pp-muted">默认来源：<span id="ppPromptDefaultSource">—</span>。发布后旧 active 保留为 retired；恢复默认使用当前代码 embed/file 正文。</div>
      </form>
    </div>
  </div>
</div>
<script>
(function(){
  var cur=null;
  function id(x){return document.getElementById(x);}
  function esc(x){return String(x==null?'':x).replace(/[&<>"']/g,function(c){return {'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c];});}
  function close(){id('ppPromptBackdrop').style.display='none';}
  function open(slot){
    id('ppPromptMeta').textContent='加载中…'; id('ppPromptBody').value=''; id('ppPromptBackdrop').style.display='block';
    fetch('/admin/platform/prompts/slot?slot='+encodeURIComponent(slot),{credentials:'same-origin'})
      .then(function(r){return r.json();}).then(function(x){
        if(!x||!x.data){throw new Error((x&&x.message)||'加载失败');}
        cur=x.data; id('ppPromptSlot').value=cur.slot; id('ppPromptMode').value='save';
        id('ppPromptBody').value=cur.edit_body||''; id('ppPromptMeta').innerHTML=
          '<div><b>槽位</b>'+esc(cur.slot)+'</div><div><b>用途</b>'+esc(cur.purpose||'—')+'</div>'+
          '<div><b>当前/来源</b>v'+esc(cur.current_version||0)+' · '+esc(cur.runtime_source||'—')+'</div>'+
          '<div><b>默认</b>'+esc(cur.default_source||'—')+'</div><div><b>checksum</b>'+esc(cur.current_checksum||cur.default_checksum||'—')+'</div>'+
          '<div><b>Key/调用</b>'+esc(cur.caller||'—')+'</div>';
        id('ppPromptDefaultSource').textContent=cur.default_source||'—';
        id('ppPromptNote').value='';
      }).catch(function(e){id('ppPromptMeta').textContent='加载失败：'+e;});
  }
  document.addEventListener('click',function(e){
    var b=e.target && e.target.closest ? e.target.closest('[data-pp-prompt-edit]') : null;
    if(b){e.preventDefault();open(b.getAttribute('data-pp-prompt-edit'));}
    if(e.target===id('ppPromptBackdrop'))close();
  });
  id('ppPromptClose').addEventListener('click',close);
  id('ppPromptReset').addEventListener('click',function(){
    if(!cur)return; if(!confirm('用当前默认正文发布一个新版本？旧 active 会保留为 retired。'))return;
    id('ppPromptMode').value='reset'; id('ppPromptBody').value=cur.default_body||''; id('ppPromptForm').submit();
  });
  var q=new URLSearchParams(location.search).get('slot');
  if(q){ setTimeout(function(){open(q);},100); }
})();
</script>`
}

func disabledAttr(missing bool) string {
	if missing {
		return " disabled"
	}
	return ""
}

func selectedAttr(ok bool) string {
	if ok {
		return " selected"
	}
	return ""
}

// PromptLanguageOption 语言筛选器：All 在最上；没有对应 Prompt 的语言 disabled。
type PromptLanguageOption struct {
	Code, Label string
	Available   bool
}

var promptLanguageCatalog = []struct{ Code, Label string }{
	{"all", "All（全部）"},
	{"en", "English"},
	{"zh", "中文"},
	{"ja", "日本語"},
	{"ko", "한국어"},
	{"es", "Español"},
	{"de", "Deutsch"},
	{"fr", "Français"},
	{"pt", "Português"},
	{"it", "Italiano"},
	{"ru", "Русский"},
}

func languageLabel(code string) string {
	code = strings.ToLower(strings.TrimSpace(code))
	if code == "" {
		return "语言中立"
	}
	for _, it := range promptLanguageCatalog {
		if it.Code == code {
			return it.Label
		}
	}
	return strings.ToUpper(code)
}

func laneLabel(lane string) string {
	switch strings.ToLower(strings.TrimSpace(lane)) {
	case "resume":
		return "简历/方向线"
	case "interview":
		return "面试线"
	case "ops":
		return "运营后台"
	case "global":
		return "全局"
	default:
		return orStr3(lane, "通用")
	}
}

// promptUserFlowOverrides 把少数容易被误解的槽位写清“用户动线/阶段”。
var promptUserFlowOverrides = map[string]string{
	"S53":            "方向探索线 · DiscoveryFlowView「照镜子」：S53→岗位画像（keywords/requirements/screening_line/interview_focus/sample_writing）→用户逐条标记并填写→material_items(answer)→assemble manifest+粗稿→/api/deepdig/start（旧 deepdig；不是 P1/P2，也不是面试线）",
	"S57":            "导出线 · TemplatePicker 预览/导出：S57→ResumeContent→20 套模板渲染→最终 PDF/DOCX；P2 已有结构化 JSON 时可跳过，当前是兜底",
	"S14":            "面试线 · 建场出题（准备阶段）",
	"S22":            "面试线 · 分轮评估（每轮作答后）",
	"S23":            "面试线 · 追问引擎（作答后）",
	"S38":            "面试线 · 终场终评（报告首读一次）",
	"CONDENSE_EN":    "简历线 · P2 后置压缩兜底（英文；排版到下限仍超目标页时最多调 2 次）",
	"CONDENSE_ZH":    "简历线 · P2 后置压缩兜底（中文；同 CONDENSE_EN）",
	"S34S":           "学生线 · 活动教练（S34V2 回退）",
	"S34V2":          "学生线 · 活动教练/整理",
	"S51":            "简历/方向线 · 方向匹配（语言中立兜底；学生/方向发现）",
	"S51_EN":         "简历/方向线 · 英文简历方向匹配（/api/discovery/match；证据/差距/匹配度；缺失时回退 S51）",
	"S51_ZH":         "简历/方向线 · 中文简历方向匹配（/api/discovery/match；证据/差距/匹配度；缺失时回退 S51）",
	"S51S":           "学生线 · 方向卡增强",
	"P1_STUDENT_ZH":  "学生线 · 中文简历评审 P1（学生独立服务；语言 zh 时优先于专业线 P1_REVIEW_ZH）",
	"P2_STUDENT_ZH":  "学生线 · 中文简历重写 P2（学生独立服务；语言 zh 时优先于专业线 P2_REWRITE_ZH）",
	"BRAG_COACH_EN":  "成长账本 · 单条问教练：BragCoachInline→/api/brag/{note}/coach→教练版本（用户可编辑/再问）；每次调用扣 coach",
	"BRAG_DIGEST_EN": "成长账本 · 30 条批量摘要：digest→top5 摘要→用户选 note→merge session→P1；付费，扣 organize",
	"BRAG_DIGEST_ZH": "成长账本 · 30 条批量摘要（中文）：digest→top5 摘要→用户选 note→merge session→P1；付费，扣 organize",
	"TAILOR_JD_EN":   "简历结果页 · 投递版 1+1：读 master→生成一页投递版→tailor_runs/导出；不覆盖 master",
	"TAILOR_JD_ZH":   "简历结果页 · 投递版 1+1（中文）：读 master→生成一页投递版→tailor_runs/导出；不覆盖 master",
	"G1":             "运营/Growth 后台 · 内容/外联草稿",
	"G2":             "运营/Growth 后台 · 收件箱分类",
	"S25":            "运营后台 · 行业动态摘编",
	"S60":            "运营后台 · 内容情报 S60",
	"S61":            "运营后台 · 内容情报 S61",
	"S62":            "运营后台 · 内容情报 S62",
	"S63":            "运营后台 · 内容情报 S63",
	"REPAIR":         "基础设施 · JSON 修复二发（不直接面向用户）",
}

func promptUserFlowOverride(slot string) string {
	return promptUserFlowOverrides[strings.ToUpper(strings.TrimSpace(slot))]
}

func promptLanguageOptions(views []promptSlotView) []PromptLanguageOption {
	have := map[string]bool{}
	for _, v := range views {
		if v.Language != "" {
			have[strings.ToLower(v.Language)] = true
		}
	}
	out := []PromptLanguageOption{}
	for _, it := range promptLanguageCatalog {
		if it.Code == "all" {
			out = append(out, PromptLanguageOption{Code: it.Code, Label: it.Label, Available: true})
			continue
		}
		out = append(out, PromptLanguageOption{Code: it.Code, Label: it.Label, Available: have[it.Code]})
	}
	return out
}

func promptLanguageVisible(v promptSlotView, lang string) bool {
	if lang == "" || lang == "all" {
		return true
	}
	return v.Language == "" || strings.EqualFold(v.Language, lang)
}

func (s *Server) renderPromptsPage(w http.ResponseWriter, r *http.Request, flash ...string) {
	lang := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("lang")))
	if lang == "" {
		lang = "en" // 默认英文，避免中英文混排；可切 zh/all
	}
	if lang != "en" && lang != "zh" && lang != "all" {
		lang = "en"
	}
	allViews := s.promptSlotViews()
	// r59：工具入口已从 UI 下线，相关槽位统一退役，后台单独分组。
	for i := range allViews {
		if isToolPromptSlot(allViews[i].Slot) {
			allViews[i].Status = "retired"
			allViews[i].UserFlow = "工具入口已从 UI 移除（暂退役）；保留历史 Prompt 便于恢复"
			if !strings.HasPrefix(allViews[i].Purpose, "工具已退役") {
				allViews[i].Purpose = "工具已退役：" + allViews[i].Purpose
			}
		}
	}
	views := make([]promptSlotView, 0, len(allViews))
	for _, v := range allViews {
		if promptLanguageVisible(v, lang) {
			views = append(views, v)
		}
	}
	runtime, active, retired, student, toolRetired := []promptSlotView{}, []promptSlotView{}, []promptSlotView{}, []promptSlotView{}, []promptSlotView{}
	for _, v := range views {
		switch {
		// r55：先判退役/兼容——旧的 runtime 槽位（ALIGN_LIGHT / BRAG_ORGANIZE 等）
		// 即使仍有历史调用，也不能混在 Active 列表里。
		case v.Status == "retired" || v.Status == "compat" || v.Status == "legacy" || v.Status == "missing":
			if isToolPromptSlot(v.Slot) {
				toolRetired = append(toolRetired, v)
			} else {
				retired = append(retired, v)
			}
		case v.Kind == "runtime":
			runtime = append(runtime, v)
		case v.Kind == "student":
			student = append(student, v)
		default:
			active = append(active, v)
		}
	}
	p1Slot, p2Slot := "P1_REVIEW_EN", "P2_REWRITE_EN"
	if lang == "zh" {
		p1Slot, p2Slot = "P1_REVIEW_ZH", "P2_REWRITE_ZH"
	}
	p1ok, p2ok := false, false
	for _, v := range runtime {
		if v.Slot == p1Slot && !v.Stale {
			p1ok = true
		}
		if v.Slot == p2Slot && !v.Stale {
			p2ok = true
		}
	}
	// r62：顶部两处统计统一口径——与下方“每条产品线 Active + 退役/兼容”的实际分组数量对齐：
	//   Active = 运行时 + Active 配置 + 学生独立槽位；
	//   退役/兼容 = 产品线折叠区里的全部槽位（含 6 个工具退役槽，旧代码只数了非工具槽）。
	retiredAll := len(retired) + len(toolRetired)
	slotTotal := len(runtime) + len(active) + len(student) + retiredAll
	var b strings.Builder
	b.WriteString(`<div class="pp-card"><h3>槽位来源与统计</h3><div class="pp-muted">清单不是手写：运行时槽位来自 <code>resume.EmbeddedRuntimePromptSlots()</code>，配置槽位来自 <code>config.Manager.Slots()</code>，当前版本/来源/最近发布来自 <code>prompt_versions</code>。保存会创建并发布新版本（旧 active → retired，历史不删），保存后运行时缓存立即失效。</div>`)
	fmt.Fprintf(&b, `<div class="pp-grid"><div class="pp-card"><b>%d</b><div class="pp-muted">运行时槽位（P1/P2/ALIGN/DIRECTION/BRAG/JOB）</div></div><div class="pp-card"><b>%d</b><div class="pp-muted">Active 配置槽位</div></div><div class="pp-card"><b>%d</b><div class="pp-muted">学生槽位（kind=student，独立服务）</div></div><div class="pp-card"><b>%d</b><div class="pp-muted">退役/兼容（默认折叠，含工具槽）</div></div><div class="pp-card"><b>%s</b><div class="pp-muted">P1 默认 4.3</div></div><div class="pp-card"><b>%s</b><div class="pp-muted">P2 最新 embed</div></div></div>`,
		len(runtime), len(active), len(student), retiredAll, map[bool]string{true: "✅", false: "⚠️"}[p1ok], map[bool]string{true: "✅", false: "⚠️"}[p2ok])
	b.WriteString(`</div>`)
	// r55：Prompt 语言筛选（输入/输出语言，不是 UI 语言）。
	var langOpts strings.Builder
	for _, it := range promptLanguageOptions(allViews) {
		fmt.Fprintf(&langOpts, `<option value="%s"%s%s>%s%s</option>`,
			esc(it.Code), selectedAttr(lang == it.Code), disabledAttr(!it.Available),
			esc(it.Label), map[bool]string{true: "", false: "（暂无 Prompt）"}[it.Available])
	}
	b.WriteString(`<div class="pp-card"><form method="get" action="/admin/platform/prompts" style="display:flex;gap:10px;align-items:center"><b>Prompt 语言</b><select name="lang" class="pp-input" onchange="this.form.submit()" style="width:280px">` + langOpts.String() + `</select><span class="pp-muted">按槽位的 Language 属性筛选；空属性=语言中立，任何语言下都显示。暂无 Prompt 的语言置灰。</span></form></div>`)
	// r55：把槽位审计结果直接标在页面上，避免把“旧槽位仍可配置”误认为 Active。
	fmt.Fprintf(&b, `<div class="pp-card" style="border-left:3px solid #2563EB"><b>r61 按产品线分组</b><div class="pp-muted">当前语言：共 %d 个槽位 — Active 运行时 %d · Active 配置 %d · 学生槽位 %d · 退役/兼容 %d（含工具槽 %d；每条线内单独折叠）。分组顺序：简历线 → 面试线 → Brag 线 → 学生线 → 运营线 → 其它；工具槽位（变体对齐/方向挖掘/旧整理）归回各自业务线，不再单独成组。</div></div>`,
		slotTotal, len(runtime), len(active), len(student), retiredAll, len(toolRetired))
	if !p1ok || !p2ok {
		b.WriteString(`<div class="pp-card" style="border-left:3px solid #B45309"><b>默认正文告警</b><div class="pp-muted">P1 应为英文 4.3（<code>p1_review_en.txt</code>），P2 应为当前 embed（<code>p2_rewrite_en.txt</code>）。下方标 ⚠️ 的槽位 DB active 与当前默认 checksum 不同；用“恢复当前默认”发布最新版，或确认是否为有意自定义。</div></div>`)
	}
	if msg := strings.TrimSpace(r.URL.Query().Get("msg")); msg != "" {
		b.WriteString(`<div class="pp-card">✅ ` + esc(msg) + `</div>`)
	}
	if msg := strings.TrimSpace(r.URL.Query().Get("err")); msg != "" {
		b.WriteString(`<div class="pp-card" style="border-left:3px solid #DC2626">❌ ` + esc(msg) + `</div>`)
	}
	if len(flash) > 0 && flash[0] != "" {
		b.WriteString(`<div class="pp-card">` + esc(flash[0]) + `</div>`)
	}
	group := func(title, desc string, list []promptSlotView) {
		b.WriteString(`<div class="pp-card"><h3>` + esc(title) + `</h3><div class="pp-muted" style="margin-bottom:8px">` + esc(desc) + `</div>`)
		if len(list) == 0 {
			b.WriteString(`<div class="pp-muted">（无）</div>`)
		}
		for _, v := range list {
			s.promptSlotCard(&b, v)
		}
		b.WriteString(`</div>`)
	}
	// r61：按**产品线**分组（简历线 / 面试线 / Brag 线 / 学生线 / 运营线 / 其它）。
	// 每条线内部：Active 在前，退役/兼容在折叠区；工具槽位不再单独成组（归到所属业务线）。
	lineActive := map[string][]promptSlotView{}
	lineRetired := map[string][]promptSlotView{}
	for _, v := range views {
		line := promptLineOf(v.Slot, v.Kind)
		if v.Status == "retired" || v.Status == "compat" || v.Status == "legacy" || v.Status == "missing" {
			lineRetired[line] = append(lineRetired[line], v)
			continue
		}
		lineActive[line] = append(lineActive[line], v)
	}
	for _, line := range promptLineOrder() {
		act, ret := lineActive[line], lineRetired[line]
		group(sectionTitle(line, len(act), len(ret)), promptLineDesc(line), act)
		if len(ret) > 0 {
			b.WriteString(`<details class="pp-card"><summary style="cursor:pointer;font-weight:600">` + esc(line) +
				` · 退役 / 兼容（` + fmt.Sprint(len(ret)) + `）— 默认折叠，不删除历史</summary><div class="pp-muted" style="margin:8px 0">这些槽位仍可查看/恢复；产品主流程不再使用（NodeLifecycle/Slot.status 判定）。</div>`)
			for _, v := range ret {
				s.promptSlotCard(&b, v)
			}
			b.WriteString(`</details>`)
		}
	}
	// r62：不再追加旧的“全局退役/兼容”折叠块——退役槽位已经在各自产品线的折叠区渲染。
	// （旧块会让每个非工具退役槽位出现两次，重复的 id="slot-XXX" 会让抽屉/锚点取错。）
	b.WriteString(promptDrawerHTML())
	s.finalPage(w, r, "prompts", "Prompt", "运行时注册表 + 配置槽位 + prompt_versions 的单一视图；保存即发布热更", b.String())
}

func (s *Server) handlePlatformPromptPublish(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	slot := strings.ToUpper(strings.TrimSpace(r.FormValue("slot")))
	mode := strings.TrimSpace(r.FormValue("mode"))
	note := strings.TrimSpace(r.FormValue("note"))
	actor := strings.TrimSpace(r.FormValue("actor"))
	if actor == "" {
		actor = "ops"
	}
	body := strings.TrimSpace(r.FormValue("body"))
	if mode == "reset" {
		def, ok := resume.DefaultRuntimePromptBody(slot)
		if !ok {
			// 配置槽位：从当前 config 文件取默认 JSON。
			if raw, ok := s.Cfg.SlotRaw(slot); ok {
				def = string(raw)
				ok = true
			}
		}
		if !ok {
			// r46c：学生线 2 槽（P1_STUDENT_EN/P2_STUDENT_EN）走 embed 默认正文。
			if body, dok := studentresume.DefaultBody(slot); dok && strings.TrimSpace(body) != "" {
				def, ok = body, true
			}
		}
		if !ok || strings.TrimSpace(def) == "" {
			http.Redirect(w, r, "/admin/platform/prompts?err="+urlQuery("找不到该槽位的默认正文"), http.StatusFound)
			return
		}
		body = def
		note = strings.TrimSpace(note + " reset-to-current-default")
	}
	if slot == "" || body == "" {
		http.Redirect(w, r, "/admin/platform/prompts?err="+urlQuery("槽位/正文不能为空"), http.StatusFound)
		return
	}
	pv, err := s.Admin2.CreatePromptVersion(actor, slot, body, note, true)
	if err != nil {
		http.Redirect(w, r, "/admin/platform/prompts?err="+urlQuery(err.Error()), http.StatusFound)
		return
	}
	http.Redirect(w, r, "/admin/platform/prompts?msg="+urlQuery(fmt.Sprintf("已发布 %s v%d（checksum %s）", slot, pv.Version, pv.Checksum)), http.StatusFound)
}

// handleAdminPromptSlotJSON 供编辑抽屉按需加载一个槽位（不把 55 份正文塞进列表 HTML）。
func (s *Server) handleAdminPromptSlotJSON(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	slot := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("slot")))
	if slot == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺 slot")
		return
	}
	for _, v := range s.promptSlotViews() {
		if !strings.EqualFold(v.Slot, slot) {
			continue
		}
		editBody := v.CurrentBody
		if strings.TrimSpace(editBody) == "" {
			editBody = v.DefaultBody
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"slot": v.Slot, "kind": v.Kind, "purpose": v.Purpose, "caller": v.Caller, "node": v.Node, "stage": v.Stage,
			"status": v.Status, "variables": v.Variables, "current_version": v.CurrentVer, "current_id": v.CurrentID,
			"current_checksum": v.CurrentSum, "default_checksum": v.DefaultSum, "default_source": v.DefaultSource,
			"runtime_source": v.RuntimeSource, "version_count": v.Versions, "latest_at": v.LatestAt, "stale": v.Stale,
			"edit_body": editBody, "default_body": v.DefaultBody,
		})
		return
	}
	WriteErr(w, http.StatusNotFound, CodeNotFound, "槽位不存在："+slot)
}
