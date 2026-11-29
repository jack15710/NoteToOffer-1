package httpapi

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/resume"
	"pivotpath/server/internal/studentresume"
)

// nodeRouteRow 父级路由审计行：node、当前生效、来源、是否有 override。
type nodeRouteRow struct {
	Slot          string
	Label         string
	Model         string
	Source        string // override | global | server-node | server-default | unconfigured
	Override      bool
	BadOverride   bool
	OverrideModel string
}

func (s *Server) nodeOverrideCount() int {
	if s == nil || s.Admin2 == nil || s.Admin2.DB == nil {
		return 0
	}
	var n int
	_ = s.Admin2.DB.QueryRow(`SELECT COUNT(*) FROM wf_node_models`).Scan(&n)
	return n
}

// nodeRouteRows 运行时主链节点 + 所有显式 override 的合并视图。
// 这里不枚举全部 55 个配置槽位，避免把 AI 页变成巨型表；override 行即使不在主链也会列出。
func (s *Server) nodeRouteRows() []nodeRouteRow {
	type ov struct {
		modelID, name, prov, model string
		enabled                    int
	}
	overrides := map[string]ov{}
	if s != nil && s.Admin2 != nil && s.Admin2.DB != nil {
		rows, err := s.Admin2.DB.Query(`SELECT b.node_id,b.model_id,COALESCE(w.name,''),COALESCE(w.provider,''),COALESCE(w.model,''),COALESCE(w.enabled,0)
			FROM wf_node_models b LEFT JOIN wf_models w ON w.id=b.model_id`)
		if err == nil {
			for rows.Next() {
				var node string
				var o ov
				if rows.Scan(&node, &o.modelID, &o.name, &o.prov, &o.model, &o.enabled) == nil {
					overrides[strings.ToUpper(node)] = o
				}
			}
			rows.Close()
		}
	}
	slotSet := map[string]bool{}
	for _, sl := range resume.EmbeddedRuntimePromptSlots() {
		slotSet[strings.ToUpper(sl.Slot)] = true
	}
	for _, sl := range studentresume.PromptSlots() {
		slotSet[strings.ToUpper(sl.Slot)] = true
	}
	// 配置槽位里非 retired 的节点也列出（含 S14/S22/S38 等面试节点）。
	for _, nd := range config.WorkflowNodeCatalog {
		if nd.Slot == "" || strings.EqualFold(config.NodeLifecycle(nd.ID), "retired") {
			continue
		}
		slotSet[strings.ToUpper(nd.Slot)] = true
	}
	for node := range overrides {
		slotSet[node] = true
	}
	slots := make([]string, 0, len(slotSet))
	for slot := range slotSet {
		slots = append(slots, slot)
	}
	sort.Strings(slots)
	labels := map[string]string{}
	for _, sl := range resume.EmbeddedRuntimePromptSlots() {
		labels[strings.ToUpper(sl.Slot)] = sl.Purpose
	}
	for _, sl := range studentresume.PromptSlots() {
		labels[strings.ToUpper(sl.Slot)] = sl.Purpose
	}
	out := make([]nodeRouteRow, 0, len(slots))
	for _, slot := range slots {
		prov, model, from := s.effectiveLLMRoute(slot)
		current := strings.TrimSpace(strings.TrimPrefix(prov+"/"+model, "/"))
		if current == "" {
			current = "未配置（调用即报错）"
		}
		source := from
		switch from {
		case "db_node":
			source = "override"
		case "global":
			source = "global"
		case "node":
			source = "server-node"
		case "default":
			source = "server-default"
		case "legacy":
			source = "unconfigured"
		}
		label := labels[slot]
		if label == "" {
			if nd, ok := config.NodeDescByID(strings.ToLower(slot)); ok {
				label = nd.Name
			}
		}
		if label == "" {
			label = "（非运行时主链 / 历史节点）"
		}
		o, has := overrides[slot]
		row := nodeRouteRow{Slot: slot, Label: label, Model: current, Source: source, Override: has}
		if has {
			row.OverrideModel = o.name + "（" + o.prov + "/" + o.model + "）"
			if o.enabled != 1 || o.name == "" || o.model == "" {
				row.BadOverride = true
				if row.OverrideModel != "" && o.name != "" {
					// 条目存在但 disabled；effective 已回落 global。
				}
				if source == "override" {
					// 不应发生（JOIN 已要求 enabled），保留防御。
					row.Source = "override(invalid)"
				}
			}
		}
		out = append(out, row)
	}
	return out
}

func routeSourceBadge(src string) string {
	switch src {
	case "override":
		return `<span class="pp-badge warn">override</span>`
	case "global":
		return `<span class="pp-badge ok">global</span>`
	case "server-node":
		return `<span class="pp-badge low">server.json node</span>`
	case "server-default":
		return `<span class="pp-badge low">server.json default</span>`
	case "override(invalid)":
		return `<span class="pp-badge risk-mid">override 失效</span>`
	}
	return `<span class="pp-badge low">未配置</span>`
}

// modelRouteAuditHTML AI 模型页 / 数据流页共用的全局默认 + 节点覆盖审计卡。
// r43a：returnTo = 本页路径（AI 页 / 数据流页），随表单 hidden return_to 提交，动作完成后回原页。
func (s *Server) modelRouteAuditHTML(line, returnTo string) string {
	if line == "" {
		line = "resume"
	}
	if returnTo == "" {
		returnTo = "/admin/platform/flow?line=" + urlQuery(line)
	}
	opts := s.modelOptions()
	nOver := s.nodeOverrideCount()
	rows := s.nodeRouteRows()
	var b strings.Builder
	b.WriteString(`<div class="pp-card" id="model-route-audit"><h3>全局默认模型 / 节点覆盖</h3>`)
	b.WriteString(`<div class="pp-muted">全局默认存在 <code>wf_global_default</code>；节点显式绑定存在 <code>wf_node_models</code>，优先级高于全局默认。干净库默认不写死任何节点绑定；已有库保留用户绑定，但在此显式提示。</div>`)
	if nOver > 0 {
		fmt.Fprintf(&b, `<div class="pp-card" style="border-left:3px solid #B45309;margin:10px 0"><b>⚠️ %d 个节点使用独立绑定，不跟随全局默认</b><div class="pp-muted">这些节点即使改全局默认也不会变；需要跟随全局默认，请清除对应 override 或点下方“清除所有节点覆盖”。</div></div>`, nOver)
	} else {
		b.WriteString(`<div class="pp-success" style="margin:10px 0">✅ 当前没有节点 override，所有主链节点继承全局默认。</div>`)
	}
	var curGlobal string
	if s.Admin2 != nil && s.Admin2.DB != nil {
		_ = s.Admin2.DB.QueryRow(`SELECT model_id FROM wf_global_default WHERE id=1`).Scan(&curGlobal)
	}
	globalLabel := "（未设置——未绑定节点调用即报错）"
	if curGlobal != "" {
		if name, prov, model, ok := s.dbModelInfo(curGlobal); ok {
			globalLabel = fmt.Sprintf("%s（%s/%s）", name, prov, model)
		} else {
			globalLabel = curGlobal + "（条目不存在或已禁用）"
		}
	}
	fmt.Fprintf(&b, `<div class="pp-muted" style="margin:4px 0 8px">当前全局默认：<b>%s</b></div>`, esc(globalLabel))
	b.WriteString(`<form method="post" action="/admin/platform/flow/global-default" style="display:flex;gap:8px;align-items:center;flex-wrap:wrap;margin:8px 0">
<input type="hidden" name="line" value="` + esc(line) + `">
<input type="hidden" name="return_to" value="` + esc(returnTo) + `">
<select name="model_id" class="pp-input" style="min-width:260px">`)
	for _, o := range opts {
		sel := ""
		if o.ID == curGlobal {
			sel = " selected"
		}
		fmt.Fprintf(&b, `<option value="%s"%s>%s（%s）</option>`, esc(o.ID), sel, esc(o.Name), esc(o.Model))
	}
	b.WriteString(`</select>
<label class="pp-muted" style="display:flex;gap:6px;align-items:center"><input type="checkbox" name="clear_overrides" value="1"> 同时清除所有节点覆盖</label>
<button class="pp-btn">设为全局默认（热更）</button></form>`)
	b.WriteString(`<form method="post" action="/admin/platform/flow/clear-bindings" onsubmit="return confirm('清除全部节点 override？清除后所有节点回到全局默认；此操作写审计，不会删除模型库条目。')" style="margin:8px 0">
<input type="hidden" name="line" value="` + esc(line) + `">
<button class="pp-btn ghost" type="submit"` + map[bool]string{true: "", false: " disabled"}[nOver > 0] + `>清除所有节点覆盖（` + fmt.Sprint(nOver) + `）</button></form>`)
	b.WriteString(`<details class="pp-muted" style="margin:6px 0"><summary style="cursor:pointer">节点 → 当前模型 → 来源（` + fmt.Sprint(len(rows)) + ` 个主链/override 节点）</summary><div class="table-scroll"><table><tr><th>节点</th><th>用途</th><th>当前生效模型</th><th>来源</th><th>override 详情</th></tr>`)
	for _, r := range rows {
		detail := "—"
		if r.Override {
			detail = esc(r.OverrideModel)
			if r.BadOverride {
				detail += ` <span class="pp-badge risk-mid">条目失效，已回落</span>`
			}
		}
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td class="pp-muted">%s</td><td><code>%s</code></td><td>%s</td><td class="pp-muted">%s</td></tr>`,
			esc(r.Slot), esc(shortText(r.Label, 90)), esc(r.Model), routeSourceBadge(r.Source), detail)
	}
	b.WriteString(`</table></div></details>`)
	b.WriteString(`<div class="pp-muted" style="margin-top:8px">清除/改绑会写 <code>admin_audit</code>，before_json 保留旧绑定；模型库条目和已发布配置不删。现有 config release 机制只管 <code>config_items</code>，不适用 <code>wf_node_models</code>，因此回滚方式是按审计 before_json 重新绑定；不伪造自动回滚。</div></div>`)
	return b.String()
}

// handleAdminModelRoutes GET /api/admin/model-routes：只读路由审计（不返回 Key/正文）。
func (s *Server) handleAdminModelRoutes(w http.ResponseWriter, r *http.Request) {
	s.ensureModelTables()
	globalID, globalName, globalProv, globalModel := "", "", "", ""
	_ = s.Admin2.DB.QueryRow(`SELECT COALESCE(g.model_id,''),COALESCE(w.name,''),COALESCE(w.provider,''),COALESCE(w.model,'')
		FROM wf_global_default g LEFT JOIN wf_models w ON w.id=g.model_id WHERE g.id=1`).
		Scan(&globalID, &globalName, &globalProv, &globalModel)
	overrides := []map[string]string{}
	if rows, err := s.Admin2.DB.Query(`SELECT b.node_id,b.model_id,COALESCE(w.name,''),COALESCE(w.provider,''),COALESCE(w.model,''),COALESCE(w.enabled,0)
		FROM wf_node_models b LEFT JOIN wf_models w ON w.id=b.model_id ORDER BY b.node_id`); err == nil {
		for rows.Next() {
			var node, mid, name, prov, model string
			var en int
			if rows.Scan(&node, &mid, &name, &prov, &model, &en) == nil {
				overrides = append(overrides, map[string]string{"node_id": node, "model_id": mid, "name": name,
					"provider": prov, "model": model, "enabled": map[bool]string{true: "1", false: "0"}[en == 1]})
			}
		}
		rows.Close()
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"global":         map[string]string{"model_id": globalID, "name": globalName, "provider": globalProv, "model": globalModel},
		"override_count": len(overrides),
		"overrides":      overrides,
		"nodes":          s.nodeRouteRows(),
		"note":           "source=override 表示节点独立绑定，优先于 global；清除后回落 wf_global_default。",
	})
}

// handleAdminModelOverridesClear POST /api/admin/model-overrides/clear：幂等清除节点覆盖，写审计。
func (s *Server) handleAdminModelOverridesClear(w http.ResponseWriter, r *http.Request) {
	n, err := s.clearNodeOverrides("api-clear")
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, "INTERNAL", "清除节点覆盖失败："+err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"cleared": n, "override_count": s.nodeOverrideCount(),
		"audit_action": "model_node_overrides_clear", "note": "旧绑定保留在 admin_audit.before_json；config release 不适用 wf_node_models"})
}
