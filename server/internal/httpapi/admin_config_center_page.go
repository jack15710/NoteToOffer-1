// admin_config_center_page.go — 后台「SKU 与权益」页内的 v7.1 配置中心卡片。
//
// 最小可用：配置项列表 + 单行编辑（直接生效，写 admin_audit）+ 草稿创建/发布/回滚。
// 页面走 admin token cookie（osAuthed），表单动作复用后台 AJAX（fetch + 就地替换 .pp-wrap）。
package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"pivotpath/server/internal/configcatalog"
)

func (s *Server) routesAdminConfigCenterPage() {
	m := s.mux
	m.HandleFunc("POST /admin/product/config-item/save", s.handleProductConfigItemSave)
	m.HandleFunc("POST /admin/product/config-item/draft", s.handleProductConfigItemDraft)
	m.HandleFunc("POST /admin/product/config-item/draft/publish", s.handleProductConfigItemDraftPublish)
	m.HandleFunc("POST /admin/product/config-item/draft/rollback", s.handleProductConfigItemDraftRollback)
}

// configCenterCardHTML 配置中心卡片（r11：按四域分组 + 每键定义/默认/读取点/热生效/legacy）。
func (s *Server) configCenterCardHTML() string {
	items, _ := s.Admin2.ConfigItems()
	drafts, _ := s.Admin2.ListConfigDrafts(10)
	cur := map[string]any{}
	configured := map[string]bool{}
	for _, it := range items {
		cur[it.Key] = it.Value
		configured[it.Key] = true
	}
	defs := configcatalog.All()
	known := map[string]bool{}
	missing := []string{}
	for _, d := range defs {
		known[d.Key] = true
		if d.Seed && !configured[d.Key] {
			missing = append(missing, d.Key)
		}
	}
	undefined := []string{}
	for k := range cur {
		if !known[k] {
			undefined = append(undefined, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(undefined)

	sectionOf := func(d configcatalog.Def) string {
		k := d.Key
		switch {
		case strings.HasPrefix(k, "jobs."):
			return "jobs"
		case k == "catalog.skus" || k == "catalog.gray_sku":
			return "invite"
		case strings.HasPrefix(k, "pricing."):
			return "pricing"
		case strings.HasPrefix(k, "quota."):
			return "quota"
		case strings.HasPrefix(k, "feature."):
			return "feature"
		case strings.HasPrefix(k, "model."):
			return "model"
		case strings.HasPrefix(k, "analytics."):
			return "analytics"
		}
		return d.Scope
	}
	order := []string{"pricing", "quota", "feature", "model", "jobs", "invite", "analytics"}
	labels := map[string]string{
		"pricing": "定价 / SKU（pricing.*）", "quota": "配额（quota.*）", "feature": "功能开关（feature.*）",
		"model": "模型预算（model.*）", "jobs": "岗位发现（jobs.*；目录 scope 仍标 feature）",
		"invite": "邀请 / SKU 目录（catalog.*）", "analytics": "埋点 / ETL（无 config_items 键）",
	}
	notes := map[string]string{
		"pricing":   "改价格/周期/Store ID 优先用上方 SKU 目录行内编辑；catalog.skus 是唯一 SKU 事实源。",
		"quota":     "按 tier（free/brag/standard）逐项；面试额度 interview_full / interview_quick；改完下一次请求生效。",
		"feature":   "灰度/功能开关；feature.payments=false 时购买端点 403 PAYMENTS_DISABLED（预期）。",
		"model":     "模型 token 预算；模型库/Key 在「平台 → AI 模型与路由」。",
		"jobs":      "后端 jobs.LoadSources/LoadH1BAliases/LoadDiscoveryConfig 消费；后台页面「产品 → 岗位发现」。",
		"invite":    "catalog.skus.gray_invite 优先；catalog.gray_sku 仅兼容回退；邀请码页面「产品 → SKU 与权益」。",
		"analytics": "事件字典、12 步漏斗、ETL 由代码定义，不是 config_items；只读页面「数据 → 漏斗」，API POST /api/admin/analytics/etl。",
	}
	seen := map[string]bool{}
	bySection := map[string][]configcatalog.Def{}
	for _, d := range defs {
		seen[d.Key] = true
		bySection[sectionOf(d)] = append(bySection[sectionOf(d)], d)
	}

	var b strings.Builder
	b.WriteString(`<div class="pp-card" id="v71-config"><h3>v7.1 参数目录 · 按实际消费点分组</h3>`)
	b.WriteString(`<div class="pp-muted" style="margin-bottom:8px">唯一登记来源：<code>configcatalog.All()</code>；当前值来自 <code>config_items</code>。每个键有类型/范围/默认/读取点/热生效；<code>legacy=true</code> 表示运行时不主读（旧文件价/未实现功能），默认折叠。目录 API：<code>GET /api/admin/config/catalog</code>。</div>`)
	fmt.Fprintf(&b, `<div class="pp-muted" style="margin-bottom:10px">登记 %d 键 · 已落库 %d · legacy %d · 缺失 %d · 未登记 %d</div>`,
		len(defs), len(items), func() int {
			n := 0
			for _, d := range defs {
				if d.Legacy {
					n++
				}
			}
			return n
		}(), len(missing), len(undefined))
	if len(missing) > 0 {
		b.WriteString(`<div class="pp-card" style="border-left:3px solid #D97706"><b>缺失（catalog seed 应落库但当前没有）</b><div class="pp-muted">` + esc(strings.Join(missing, ", ")) + `</div></div>`)
	}
	if len(undefined) > 0 {
		b.WriteString(`<div class="pp-card" style="border-left:3px solid #D97706"><b>未登记（config_items 有键但 configcatalog 无定义）</b><div class="pp-muted">` + esc(strings.Join(undefined, ", ")) + `</div></div>`)
	}

	renderTable := func(rows []configcatalog.Def, legacy bool) {
		if len(rows) == 0 {
			b.WriteString(`<div class="pp-muted">（无）</div>`)
			return
		}
		b.WriteString(`<div class="table-scroll"><table class="config-table"><tr><th>键 / 定义</th><th>类型</th><th>当前值</th><th>默认</th><th>范围</th><th>读取点</th><th>热/状态</th><th>编辑</th></tr>`)
		for _, d := range rows {
			val := fmt.Sprintf("%v", d.Default)
			if v, ok := cur[d.Key]; ok {
				val = fmt.Sprintf("%v", v)
			}
			if d.Legacy && d.CurrentSource == "server.json" {
				val = fmt.Sprintf("%v（server.json）", d.Default)
			}
			hot := "热生效"
			if d.Legacy {
				hot = "legacy · 运行时不主读"
			} else if !d.Hot {
				hot = "需重载"
			}
			state := hot
			if !configured[d.Key] {
				state += " · 未落库"
			}
			rangeText := "—"
			if d.Min != nil || d.Max != nil {
				lo, hi := "—", "—"
				if d.Min != nil {
					lo = fmt.Sprintf("%v", *d.Min)
				}
				if d.Max != nil {
					hi = fmt.Sprintf("%v", *d.Max)
				}
				rangeText = lo + " ~ " + hi
			}
			desc := esc(d.Description)
			if len([]rune(d.Description)) > 160 {
				desc = esc(shortText(d.Description, 160))
			}
			fmt.Fprintf(&b, `<tr><td style="min-width:240px"><code>%s</code><div class="pp-muted" style="font-size:12px">%s</div>`,
				esc(d.Key), desc)
			fmt.Fprintf(&b, `</td><td>%s</td><td><code style="word-break:break-word">%s</code></td><td>%v</td><td class="pp-muted">%s %s</td><td class="pp-muted" style="font-size:12px;max-width:280px">%s</td><td>%s</td><td>`,
				esc(orStr3(d.Type, "string")), esc(val), d.Default, rangeText, esc(d.Unit), esc(d.Reference), esc(state))
			if legacy {
				b.WriteString(`<span class="pp-muted">只读（legacy 折叠）</span>`)
			} else {
				fmt.Fprintf(&b, `<form method="post" action="/admin/product/config-item/save" style="display:flex;gap:5px;align-items:center" class="pp-muted"><input type="hidden" name="key" value="%s"><input class="pp-input" name="value" value="%s" style="width:92px"><button class="pp-btn ghost">保存</button></form>`, esc(d.Key), esc(val))
			}
			b.WriteString(`</td></tr>`)
		}
		b.WriteString(`</table></div>`)
	}

	for _, sec := range order {
		rows := bySection[sec]
		if len(rows) == 0 {
			if sec == "analytics" {
				b.WriteString(`<div class="pp-card" style="margin-top:14px"><h3>` + esc(labels[sec]) + `</h3><div class="pp-muted">` + esc(notes[sec]) + `</div></div>`)
			}
			continue
		}
		activeRows, legacyRows := []configcatalog.Def{}, []configcatalog.Def{}
		for _, d := range rows {
			if d.Legacy {
				legacyRows = append(legacyRows, d)
			} else {
				activeRows = append(activeRows, d)
			}
		}
		fmt.Fprintf(&b, `<h3 style="margin-top:18px">%s（%d 键）</h3><div class="pp-muted" style="margin-bottom:6px">%s</div>`, esc(labels[sec]), len(rows), esc(notes[sec]))
		renderTable(activeRows, false)
		if len(legacyRows) > 0 {
			fmt.Fprintf(&b, `<details class="pp-card" style="margin-top:8px"><summary style="cursor:pointer;font-weight:600">legacy / 兼容项（%d）— 默认折叠，运行时不主读</summary>`, len(legacyRows))
			renderTable(legacyRows, true)
			b.WriteString(`</details>`)
		}
	}
	if len(undefined) > 0 {
		b.WriteString(`<div class="pp-card"><h3>未登记键（只读）</h3><div class="pp-muted">` + esc(strings.Join(undefined, ", ")) + `</div></div>`)
	}
	b.WriteString(`<div class="pp-card"><h3>相关入口</h3><div class="pp-muted">Prompt 槽位（运行时 7 + 配置 48，含 P1 4.3 / P2 最新）：<a href="/admin/platform/prompts">/admin/platform/prompts</a> · 模型/Key：<a href="/admin/platform/ai">/admin/platform/ai</a> · 数据/漏斗：<a href="/admin/data?tab=funnel">/admin/data?tab=funnel</a> · 岗位：<a href="/admin/product/jobs">/admin/product/jobs</a></div></div>`)

	// r20：统一 SKU 目录投影（金额/币种/周期/权益文案全部来自 catalog.skus；active 项）。
	if skus := s.Commerce.V71SKUs(); len(skus) > 0 {
		b.WriteString(`<h3 style="margin-top:16px">v7.1 SKU 目录（/api/paywall/config → v71_skus；Includes 由 catalog.skus.grants 实时生成）</h3><table><tr><th>SKU</th><th>名称</th><th>kind</th><th>价格</th><th>周期</th><th>Store 商品 ID</th><th>tier</th><th>权益说明（自动生成）</th></tr>`)
		for _, sku := range skus {
			fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td>%s</td><td>%s</td><td>%d 天</td><td class="pp-muted">%s</td><td>%s</td><td class="pp-muted" style="font-size:12px">%s</td></tr>`,
				esc(sku.ID), esc(sku.Name), esc(sku.Kind), esc(sku.Price), sku.PeriodDays, esc(sku.StoreProductID), esc(sku.Tier), esc(sku.Includes))
		}
		b.WriteString(`</table>`)
	}

	// 建草稿（单 key；够用即可）
	b.WriteString(`<h3 style="margin-top:16px">草稿（发布后写 config_items；回滚恢复草稿前值）</h3>`)
	b.WriteString(`<form method="post" action="/admin/product/config-item/draft" style="display:flex;gap:6px;align-items:center;flex-wrap:wrap;margin-bottom:10px">
<select class="pp-input" name="key" style="width:320px">`)
	for _, d := range defs {
		if d.Legacy {
			continue
		}
		fmt.Fprintf(&b, `<option value="%s">%s</option>`, esc(d.Key), esc(d.Key))
	}
	b.WriteString(`</select>
<input class="pp-input" name="value" placeholder="新值（数字/true/false/字符串）" style="width:220px">
<input class="pp-input" name="note" placeholder="变更原因（建议必填）" style="width:220px">
<button class="pp-btn">建草稿</button></form>`)
	b.WriteString(`<table><tr><th>草稿 ID</th><th>状态</th><th>变更</th><th>note</th><th>操作</th></tr>`)
	if len(drafts) == 0 {
		b.WriteString(`<tr><td colspan="5" class="pp-muted">暂无配置项草稿；先在上面建一张。</td></tr>`)
	}
	for _, d := range drafts {
		changes := []string{}
		for _, it := range d.Items {
			changes = append(changes, fmt.Sprintf("%s: %v → %v", it.Key, it.Old, it.New))
		}
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td class="pp-muted">%s</td><td class="pp-muted">%s</td><td>`,
			esc(d.ID), esc(d.Status), esc(strings.Join(changes, "；")), esc(d.Note))
		if d.Status == "draft" {
			fmt.Fprintf(&b, `<form method="post" action="/admin/product/config-item/draft/publish" style="display:inline"><input type="hidden" name="id" value="%s"><button class="pp-btn">发布</button></form>`, esc(d.ID))
		}
		if d.Status == "published" {
			fmt.Fprintf(&b, `<form method="post" action="/admin/product/config-item/draft/rollback" style="display:inline"><input type="hidden" name="id" value="%s"><input class="pp-input" name="reason" placeholder="回滚原因" style="width:130px"><button class="pp-btn ghost">回滚</button></form>`, esc(d.ID))
		}
		b.WriteString(`</td></tr>`)
	}
	b.WriteString(`</table>`)
	b.WriteString(`<div class="pp-muted" style="margin-top:8px">API（Bearer admin token）：<code>GET /api/admin/config</code> · <code>GET /api/admin/config/catalog</code> · <code>PUT /api/admin/config/{key}</code> · <code>POST /api/admin/config/drafts</code> · <code>GET/POST /api/admin/config/drafts/{id}/publish|rollback</code> · <code>GET/POST /api/admin/config/p2-input-map</code> · <code>GET /api/admin/config/prompt-versions</code>（全部槽位总览）· <code>POST /api/admin/config/prompt-versions</code>（任意 slot 新建版本，publish=true 即发布）· <code>GET/PUT /api/admin/config/prompt-versions/{id}</code> · <code>POST .../{id}/publish</code></div>`)
	b.WriteString(`</div>`)
	return b.String()
}

/* ---------- 表单动作 ---------- */

func (s *Server) configFormAuthed(w http.ResponseWriter, r *http.Request) bool {
	if s.osAuthed(r) {
		return true
	}
	http.Redirect(w, r, "/admin/os/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusFound)
	return false
}

func configFormBack(w http.ResponseWriter, r *http.Request, msg string, isErr bool) {
	back := strings.TrimSpace(r.FormValue("back"))
	if back == "" {
		if ref, err := url.Parse(r.Referer()); err == nil && strings.HasPrefix(ref.Path, "/admin/") {
			back = ref.Path // 回当前 section，避免在配置页保存后跳到 SKU 页、导航仍高亮旧页
		}
	}
	if back == "" {
		back = "/admin/product/skus"
	}
	q := "msg="
	if isErr {
		q = "err="
	}
	sep := "?"
	if strings.Contains(back, "?") {
		sep = "&"
	}
	http.Redirect(w, r, back+sep+q+url.QueryEscape(msg), http.StatusFound)
}

// coerceConfigText 把表单文本按现有值类型转回 JSON 值（数字/布尔/字符串/对象）。
func coerceConfigText(cur any, raw string) (any, error) {
	raw = strings.TrimSpace(raw)
	switch cur.(type) {
	case bool:
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("需要 true/false")
		}
		return v, nil
	case float64, int, int64:
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil, fmt.Errorf("需要数字")
		}
		return v, nil
	case string:
		return raw, nil
	default:
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, fmt.Errorf("需要合法 JSON")
		}
		return v, nil
	}
}

func (s *Server) handleProductConfigItemSave(w http.ResponseWriter, r *http.Request) {
	if !s.configFormAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	key := strings.TrimSpace(r.FormValue("key"))
	cur, err := s.Admin2.ConfigItem(key)
	if err != nil {
		configFormBack(w, r, "❌ "+err.Error(), true)
		return
	}
	val, err := coerceConfigText(cur.Value, r.FormValue("value"))
	if err != nil {
		configFormBack(w, r, "❌ "+key+"："+err.Error(), true)
		return
	}
	if _, err := s.Admin2.SetConfigItem("admin", key, val, r.FormValue("note")); err != nil {
		configFormBack(w, r, "❌ "+err.Error(), true)
		return
	}
	configFormBack(w, r, "✅ 已更新 "+key+"（立即生效；审计已写 admin_audit）", false)
}

func (s *Server) handleProductConfigItemDraft(w http.ResponseWriter, r *http.Request) {
	if !s.configFormAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	key := strings.TrimSpace(r.FormValue("key"))
	cur, err := s.Admin2.ConfigItem(key)
	if err != nil {
		configFormBack(w, r, "❌ "+err.Error(), true)
		return
	}
	val, err := coerceConfigText(cur.Value, r.FormValue("value"))
	if err != nil {
		configFormBack(w, r, "❌ "+key+"："+err.Error(), true)
		return
	}
	d, err := s.Admin2.CreateConfigDraft("admin", r.FormValue("note"), map[string]any{key: val})
	if err != nil {
		configFormBack(w, r, "❌ "+err.Error(), true)
		return
	}
	configFormBack(w, r, "✅ 草稿已建："+d.ID+"（发布后生效）", false)
}

func (s *Server) handleProductConfigItemDraftPublish(w http.ResponseWriter, r *http.Request) {
	if !s.configFormAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	d, err := s.Admin2.PublishConfigDraft(strings.TrimSpace(r.FormValue("id")), "admin")
	if err != nil {
		configFormBack(w, r, "❌ "+err.Error(), true)
		return
	}
	configFormBack(w, r, "✅ 已发布 "+d.ID+"：config_items 已更新（立即生效）", false)
}

func (s *Server) handleProductConfigItemDraftRollback(w http.ResponseWriter, r *http.Request) {
	if !s.configFormAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	d, err := s.Admin2.RollbackConfigDraft(strings.TrimSpace(r.FormValue("id")), "admin", r.FormValue("reason"))
	if err != nil {
		configFormBack(w, r, "❌ "+err.Error(), true)
		return
	}
	configFormBack(w, r, "✅ 已回滚 "+d.ID+"：config_items 恢复草稿前值", false)
}

// handleProductConfigPage 独立配置项审计页：避免把 99 键矩阵塞进 SKU 页。
func (s *Server) handleProductConfigPage(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	var b strings.Builder
	b.WriteString(introLine("配置项逐项对齐：key、类型/范围、默认、页面入口、后端消费点、是否落库/生效；legacy 折叠。", "低频（调配置/审计时）", "平台工程 + 产品负责人"))
	b.WriteString(`<h1>配置项全审计</h1>`)
	b.WriteString(`<div class="pp-card"><div class="pp-muted">全量矩阵 CSV：<code>R34-CONFIG-MATRIX.csv</code>（随包交付）。页面数据来自 <code>configcatalog.All()</code> + <code>config_items</code>；改值仍走配置项草稿→发布→回滚，写 <code>admin_audit</code>。</div></div>`)
	b.WriteString(s.configCenterCardHTML())
	b.WriteString(`<div class="pp-card"><a class="pp-btn" href="/admin/product/skus">← 返回 SKU 与权益</a> <span class="pp-muted">SKU 价格/权益请在 SKU 页用卡片编辑；本页是审计/高级配置。</span></div>`)
	s.finalPage(w, r, "config", "配置项全审计", "配置项 key/类型/范围/默认/页面/消费点/生效状态；legacy 默认折叠", b.String())
}
