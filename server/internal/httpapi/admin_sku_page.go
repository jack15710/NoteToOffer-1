// admin_sku_page.go — 后台「SKU 与权益」页的统一 SKU 目录卡片（r20，最小可用）。
//
// 页面动作（admin cookie/token 走 finalAuthed）：
//
//	POST /admin/product/skus/update   编辑价格/周期/排序/active/grants/badge
//	POST /admin/product/skus/create   新建
//	POST /admin/product/skus/copy     复制
//	POST /admin/product/skus/archive  停用
package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"pivotpath/server/internal/admin2"
)

func (s *Server) routesAdminSKUPage() {
	m := s.mux
	m.HandleFunc("POST /admin/product/skus/update", s.handleProductSKUUpdateForm)
	m.HandleFunc("POST /admin/product/skus/create", s.handleProductSKUCreateForm)
	m.HandleFunc("POST /admin/product/skus/copy", s.handleProductSKUCopyForm)
	m.HandleFunc("POST /admin/product/skus/archive", s.handleProductSKUArchiveForm)
}

// skuCardHTML 统一 SKU 目录：每个 SKU 一张卡（基础/价格/权益/状态），避免旧表格里表单互相挤压。
func (s *Server) skuCardHTML() string {
	res, err := s.Admin2.SKUList()
	if err != nil {
		return `<div class="pp-card"><h3>产品 SKU 目录</h3><div class="pp-muted">读取失败：` + esc(err.Error()) + `</div></div>`
	}
	var b strings.Builder
	modelOpts := s.modelOptions()
	b.WriteString(`<div class="pp-card" id="v71-skus"><h3>产品 SKU 目录（catalog.skus · 统一目录）</h3>`)
	fmt.Fprintf(&b, `<div class="pp-muted">来源：<code>%s</code> · %d 个 SKU · 更新于 %s。改价格/权益/周期/排序/active/Store ID 后 <b>下一次请求立即生效</b>，App 不用发版；停用=active=false（付费墙不展示、不可购买，历史购买/权益仍可读）。面试额度 <code>interview_full</code>（完整面试）/ <code>interview_quick</code>（快面）/ 旧键 <code>interview</code>（full 别名）按 grants <b>实际扣减</b>；有 active SKU 且配置了面试额度时 SKU 额度优先，不与免费终身 1 次叠加（brag 可写 interview_full:0）。其余次数仍按 <code>quota.&lt;tier&gt;.*</code>；one_off/invite 的 grants 是实际发放口径。</div>`,
		esc(res.Source), res.Count, esc(emptyDash(res.UpdatedAt)))
	if res.Warning != "" {
		b.WriteString(`<div class="pp-card" style="border-left:3px solid #D97706">⚠️ ` + esc(res.Warning) + `</div>`)
	}
	b.WriteString(s.skuGrantHelpHTML())
	b.WriteString(`<div class="pp-card" style="border-left:3px solid #2563EB"><b>模型策略（r69）</b><div class="pp-muted">每个 SKU 的 P1/P2/关键词补句/面试报告可指定模型库条目；解析顺序 <code>SKU model_policy → 节点绑定 → wf_global_default → server.json 默认</code>。留空=不指定；模型条目缺失/禁用/供应商 key 未配置时自动回落全局，并在 review/rewrite 的 <code>validation.model_fallback</code> 记 <code>{requested,used,reason}</code>。默认：免费/brag/gray_invite 全 DeepSeek；standard/student P1/P2 Claude Sonnet 4。</div></div>`)
	b.WriteString(`<div class="sku-list">`)
	for _, it := range res.Items {
		badge := ""
		if it.Badge != "" {
			badge = ` <span class="pp-badge">` + esc(it.Badge) + `</span>`
		}
		state := `<span class="pp-badge ok">active</span>`
		cls := "sku-card"
		if !it.Active {
			state = `<span class="pp-badge low">archived</span>`
			cls += " archived"
		}
		fmt.Fprintf(&b, `<div class="%s"><div class="sku-head"><div><code class="prompt-id">%s</code> <b>%s</b> %s</div><div class="pp-muted">%s / %s · %s · %d 天 · sort %d · Store <code>%s</code> %s</div></div>`,
			cls, esc(it.ID), esc(it.Name), badge, esc(it.Kind), esc(it.Tier), esc(commerceFormat(it.Currency, it.Price)), it.PeriodDays, it.Sort, esc(orStr3(it.StoreProductID, "—")), state)
		// 编辑（字段分组；grants 整体替换，提示明确）
		fmt.Fprintf(&b, `<form method="post" action="/admin/product/skus/update" class="sku-form">
<input type="hidden" name="id" value="%s">
<div class="sku-grid">
<label>价格<input class="pp-input" name="price" value="%.2f" inputmode="decimal"></label>
<label>币种<input class="pp-input" name="currency" value="%s" maxlength="8"></label>
<label>周期天数<input class="pp-input" name="period_days" value="%d" inputmode="numeric"></label>
<label>排序<input class="pp-input" name="sort" value="%d" inputmode="numeric"></label>
<label>状态<select class="pp-input" name="active"><option value="1"%s>active</option><option value="0"%s>archived</option></select></label>
<label>badge<input class="pp-input" name="badge" value="%s" placeholder="如：首月体验"></label>
<label class="sku-wide">Store 商品 ID<input class="pp-input" name="store_product_id" value="%s" placeholder="上架后不可改；空=不售卖/邀请"></label>
<label class="sku-wide">grants<input class="pp-input" name="grants" value="%s" placeholder="review=3, generate=3, coach=10, interview_full=1, interview_quick=1"><span class="model-hint">整体替换：只改一个键也要带上其它键</span></label>
%s
<label>操作人<input class="pp-input" name="actor" placeholder="ops"></label>
</div>
<div class="sku-actions"><button class="pp-btn" type="submit">保存（立即生效）</button></div></form>
<div class="sku-actions">`,
			esc(it.ID), it.Price, esc(it.Currency), it.PeriodDays, it.Sort,
			checkedAttr(it.Active), checkedAttr(!it.Active), esc(it.Badge), esc(it.StoreProductID), esc(admin2.SKUGrantsText(it.Grants)),
			skuModelPolicyFieldsHTML(modelOpts, it.ModelPolicy))
		fmt.Fprintf(&b, `<details><summary class="pp-muted" style="cursor:pointer">复制此 SKU</summary><form method="post" action="/admin/product/skus/copy" class="sku-form">
<input type="hidden" name="copy_from" value="%s">
<div class="sku-grid"><label>新 ID<input class="pp-input" name="id" placeholder="空=自动"></label><label>新名称<input class="pp-input" name="name" placeholder="空=副本"></label><label>操作人<input class="pp-input" name="actor" placeholder="ops"></label></div>
<button class="pp-btn ghost">复制</button></form></details>`, esc(it.ID))
		if it.Active {
			fmt.Fprintf(&b, `<form method="post" action="/admin/product/skus/archive" style="display:inline"><input type="hidden" name="id" value="%s"><input class="pp-input" name="actor" placeholder="操作人" style="width:90px"><button class="pp-btn ghost">停用</button></form>`, esc(it.ID))
		}
		b.WriteString(`</div></div>`)
	}
	b.WriteString(`</div>`)
	// 新建
	b.WriteString(`<details class="pp-card" style="margin-top:14px"><summary style="cursor:pointer;font-weight:600">＋ 新建 SKU</summary>
<form method="post" action="/admin/product/skus/create" class="sku-form" style="margin-top:10px">
<div class="sku-grid">
<label>id<input class="pp-input" name="id" placeholder="a-z/0-9/_" required></label>
<label>名称<input class="pp-input" name="name" required></label>
<label>kind<select class="pp-input" name="kind"><option>subscription</option><option>one_off</option><option>invite</option></select></label>
<label>tier<select class="pp-input" name="tier"><option>brag</option><option>standard</option><option selected>pack</option></select></label>
<label>价格<input class="pp-input" name="price" value="9.99"></label>
<label>币种<input class="pp-input" name="currency" value="USD"></label>
<label>周期天数<input class="pp-input" name="period_days" value="0"></label>
<label>Store 商品 ID<input class="pp-input" name="store_product_id"></label>
<label>sort<input class="pp-input" name="sort" placeholder="空=末尾"></label>
<label class="sku-wide">grants<input class="pp-input" name="grants" placeholder="review=1 或 interview_full=5"></label>
<label class="sku-wide">描述<input class="pp-input" name="description" placeholder="用户面描述"></label>
<label>操作人<input class="pp-input" name="actor" placeholder="ops"></label>
</div>
<button class="pp-btn">新建</button></form>
<div class="pp-muted" style="margin-top:4px">kind=subscription 必须 period_days&gt;0 且 store_product_id 非空；one_off/invite 可 0 天。invite 不售卖（购买端点返回 SKU_NOT_SELLABLE）。grants 格式：<code>review=3, generate=3, coach=10, interview_full=1, interview_quick=1</code>。</div></details>`)
	b.WriteString(`</div>`)
	return b.String()
}

// skuGrantHelpHTML grants 字段说明（按代码真实消费点；可点击到对应 Prompt 槽位）。
func (s *Server) skuGrantHelpHTML() string {
	type spec struct {
		Key, Label, Unit, Slot, Desc string
	}
	specs := []spec{
		{"review", "完整评审", "次 / 计费周期（one_off=一次性发放）", "P1_REVIEW_EN", "创建 review（kind=full）时 ConsumeReview；P1 五席评审。review_pack 购买也转为 review 次数。"},
		{"generate", "完整简历生成（P2）", "次 / 计费周期", "P2_REWRITE_EN", "每次新 submission 生成扣 1；同 submission 重试/改模板不扣；失败退款。"},
		{"align", "岗位对齐（ALIGN）", "次 / 计费周期", "ALIGN_JD_EN / ALIGN_LIGHT_EN", "POST /api/resume/variants：有 JD 走 ALIGN_JD_EN；mode=light 走 ALIGN_LIGHT_EN（还受 feature.light_align 开关约束）。"},
		{"diag", "简历体检", "次 / 计费周期", "P1_REVIEW_EN", "创建 review kind=diag；同一 P1 五席链路，报告为体检投影。"},
		{"direction", "方向探索", "次 / 计费周期", "DIRECTION_EXPLORE", "POST /api/resume/variants 的方向探索路径；失败退款。"},
		{"coach", "教练卡", "次 / 月 + 次 / 日", "S34V2", "POST /api/coach/generate 与 /api/brag/{note_id}/coach；计数按 brag_coach_versions(source=ai/legacy) 月/日行数（r45a）。"},
		{"organize", "Brag 素材整理", "次 / 计费周期", "BRAG_ORGANIZE_EN", "POST /api/resume/organize；只整理用户已有素材，不生成新简历。"},
		{"tailor", "投递版（1 页精简）", "次 / 月", "TAILOR_JD_EN", "POST /api/resume/tailor；独立表 tailor_runs，只读 master、不覆盖；失败退款。"},
		{"interview_full", "完整面试", "场 / 计费周期（或 one_off 包）", "S14 / S22 / S38", "面试开始扣；S14 出题、S22 分轮评估、S38 终场终评。"},
		{"interview_quick", "3 分钟快面", "场 / 计费周期（不消耗面试包）", "S14 / S22 / S38", "快面 session；不占用完整面试包；同样走面试链路。"},
		{"interview", "旧键·模拟面试（full 别名）", "场 / 计费周期", "S14 / S22 / S38", "仅当 interview_full 缺省时作为 full 别名兼容；新目录请用 interview_full。"},
		{"student_review", "学生评审（独立线）", "次 / 月（无 SKU 时免费 1）", "P1_STUDENT_EN", "studentresume 独立评审；不扣普通 review 额度、不写普通 review_runs。"},
		{"student_generate", "学生重写（独立线）", "次 / 月（无 SKU 时免费 1）", "P2_STUDENT_EN", "studentresume 独立重写；不扣普通 generate 额度、不写普通 rewrite_runs。"},
		{"student_roundtable", "学生圆桌（已退役）", "次 / 月（默认 0）", "—", "r53 下线；学生报告统一使用 P1 五席 panel，不再单独消耗。"},
		{"student_align", "学生岗位变体", "次 / 月（无 SKU 时免费 1）", "P2_STUDENT_EN", "学生变体独立 student_variant_runs；不扣普通 align 额度。"},
	}
	var b strings.Builder
	b.WriteString(`<details class="pp-card" style="margin-top:10px"><summary style="cursor:pointer;font-weight:600">grants 每个字段是什么意思？对应哪个 Prompt 槽位？</summary><div class="pp-muted" style="margin:8px 0">数值单位是“每个计费周期可用的次数/场次”；one_off 包为一次性发放。点击槽位跳到 Prompt 编辑抽屉；实际扣减以 <code>entitlements</code> 与对应 handler 为准。</div><div class="table-scroll"><table><tr><th>grants 键</th><th>含义</th><th>单位</th><th>对应槽位</th><th>代码消费点</th></tr>`)
	for _, sp := range specs {
		links := []string{}
		for _, slot := range strings.Split(sp.Slot, " / ") {
			slot = strings.TrimSpace(slot)
			links = append(links, `<a href="/admin/platform/prompts?slot=`+url.QueryEscape(slot)+`"><code>`+esc(slot)+`</code></a>`)
		}
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td>%s</td><td>%s</td><td class="pp-muted">%s</td></tr>`,
			esc(sp.Key), esc(sp.Label), esc(sp.Unit), strings.Join(links, " · "), esc(sp.Desc))
	}
	b.WriteString(`</table></div><div class="pp-muted" style="margin-top:6px">未列出的自定义 grants 键不会被运行时消费；请使用以上键。SKU 的 grants 整体替换，编辑时不要漏掉其它键。</div></details>`)
	return b.String()
}

func emptyDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func checkedAttr(on bool) string {
	if on {
		return " selected"
	}
	return ""
}

func commerceFormat(currency string, amount float64) string {
	// 避免 page 文件依赖 commerce 全量；价格格式化与 paywall 同规则。
	switch strings.ToUpper(strings.TrimSpace(currency)) {
	case "CNY", "RMB", "¥":
		return fmt.Sprintf("¥%.2f", amount)
	case "", "USD", "$":
		return fmt.Sprintf("$%.2f", amount)
	}
	return fmt.Sprintf("%.2f %s", amount, currency)
}

/* ---------- 表单处理 ---------- */

func (s *Server) handleProductSKUUpdateForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	id := strings.TrimSpace(r.FormValue("id"))
	actor := strings.TrimSpace(r.FormValue("actor"))
	in, err := skuInputFromForm(r)
	if err != nil {
		s.redirectSKUPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	if _, err := s.Admin2.UpdateSKU(actor, id, in); err != nil {
		s.redirectSKUPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	s.redirectSKUPage(w, r, "msg="+url.QueryEscape("SKU "+id+" 已更新；下一次请求立即生效"))
}

func (s *Server) handleProductSKUCreateForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	actor := strings.TrimSpace(r.FormValue("actor"))
	id := strings.TrimSpace(r.FormValue("id"))
	name := strings.TrimSpace(r.FormValue("name"))
	if id == "" || name == "" {
		s.redirectSKUPage(w, r, "err="+url.QueryEscape("id 和 name 必填"))
		return
	}
	kind := strings.TrimSpace(r.FormValue("kind"))
	tier := strings.TrimSpace(r.FormValue("tier"))
	price, err := parseFloatField(r, "price", 0)
	if err != nil {
		s.redirectSKUPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	period, err := parseIntField(r, "period_days", 0)
	if err != nil {
		s.redirectSKUPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	sortN := 0
	if strings.TrimSpace(r.FormValue("sort")) != "" {
		sortN, err = parseIntField(r, "sort", 0)
		if err != nil {
			s.redirectSKUPage(w, r, "err="+url.QueryEscape(err.Error()))
			return
		}
	}
	grants, err := parseGrantsText(r.FormValue("grants"))
	if err != nil {
		s.redirectSKUPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	in := admin2.SKUInput{
		ID: &id, Name: &name, Kind: &kind, Tier: &tier, Price: &price,
		Currency: strPtr(defaultStr(r.FormValue("currency"), "USD")), PeriodDays: &period,
		StoreProductID: strPtr(strings.TrimSpace(r.FormValue("store_product_id"))),
		Active:         boolPtr(true), Grants: &grants,
		Description: strPtr(strings.TrimSpace(r.FormValue("description"))),
	}
	if sortN > 0 {
		in.Sort = &sortN
	}
	if _, err := s.Admin2.CreateSKU(actor, in, ""); err != nil {
		s.redirectSKUPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	s.redirectSKUPage(w, r, "msg="+url.QueryEscape("SKU "+id+" 已新建"))
}

func (s *Server) handleProductSKUCopyForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	from := strings.TrimSpace(r.FormValue("copy_from"))
	actor := strings.TrimSpace(r.FormValue("actor"))
	in := admin2.SKUInput{}
	if id := strings.TrimSpace(r.FormValue("id")); id != "" {
		in.ID = &id
	}
	if name := strings.TrimSpace(r.FormValue("name")); name != "" {
		in.Name = &name
	}
	sku, err := s.Admin2.CreateSKU(actor, in, from)
	if err != nil {
		s.redirectSKUPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	s.redirectSKUPage(w, r, "msg="+url.QueryEscape("已复制为 "+sku.ID))
}

func (s *Server) handleProductSKUArchiveForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	id := strings.TrimSpace(r.FormValue("id"))
	if _, err := s.Admin2.ArchiveSKU(strings.TrimSpace(r.FormValue("actor")), id, "后台 SKU 页停用"); err != nil {
		s.redirectSKUPage(w, r, "err="+url.QueryEscape(err.Error()))
		return
	}
	s.redirectSKUPage(w, r, "msg="+url.QueryEscape("SKU "+id+" 已停用（active=false）"))
}

func (s *Server) redirectSKUPage(w http.ResponseWriter, r *http.Request, query string) {
	http.Redirect(w, r, "/admin/product/skus?"+query, http.StatusFound)
}

// skuModelPolicyFieldsHTML 四个模型策略下拉（选项来自后台模型库；当前值即使已停用也保留，
// 避免保存时静默丢策略）。空选项 = 不指定，走节点绑定/全局默认。
func skuModelPolicyFieldsHTML(opts []struct{ ID, Name, Model string }, policy map[string]string) string {
	labels := []struct{ key, label string }{
		{"p1", "P1 评审"},
		{"p2", "P2 重写"},
		{"keyword_familiar", "关键词补句"},
		{"interview_report", "面试报告"},
	}
	have := map[string]bool{}
	for _, o := range opts {
		have[o.ID] = true
	}
	var b strings.Builder
	b.WriteString(`<div class="sku-wide"><b>模型策略（model_policy）</b><span class="model-hint">按账号当前 SKU 优先；留空=跟随节点绑定/全局默认。模型不可用会自动回落并在 validation 记 model_fallback。</span><div class="sku-grid" style="margin-top:6px">`)
	for _, l := range labels {
		cur := strings.TrimSpace(policy[l.key])
		fmt.Fprintf(&b, `<label>%s<select class="pp-input" name="model_policy_%s"><option value="">跟随全局/节点</option>`, esc(l.label), l.key)
		seen := false
		for _, o := range opts {
			sel := ""
			if o.ID == cur {
				sel = " selected"
				seen = true
			}
			fmt.Fprintf(&b, `<option value="%s"%s>%s（%s）</option>`, esc(o.ID), sel, esc(o.Name), esc(o.Model))
		}
		if cur != "" && !seen {
			fmt.Fprintf(&b, `<option value="%s" selected>%s（当前，模型库无此条目）</option>`, esc(cur), esc(cur))
		}
		b.WriteString(`</select></label>`)
	}
	b.WriteString(`</div></div>`)
	return b.String()
}

func skuInputFromForm(r *http.Request) (admin2.SKUInput, error) {
	in := admin2.SKUInput{}
	price, err := parseFloatField(r, "price", 0)
	if err != nil {
		return in, err
	}
	period, err := parseIntField(r, "period_days", 0)
	if err != nil {
		return in, err
	}
	sortN, err := parseIntField(r, "sort", 0)
	if err != nil {
		return in, err
	}
	grants, err := parseGrantsText(r.FormValue("grants"))
	if err != nil {
		return in, err
	}
	active := r.FormValue("active") == "1"
	in.Price = &price
	in.PeriodDays = &period
	in.Sort = &sortN
	in.Active = &active
	in.Grants = &grants
	badge := strings.TrimSpace(r.FormValue("badge"))
	in.Badge = &badge
	if name := strings.TrimSpace(r.FormValue("name")); name != "" {
		in.Name = &name
	}
	// 关键热更字段：Store ID / 币种（旧页没有，导致 D 项无法从 UI 改）。
	if _, ok := r.Form["store_product_id"]; ok {
		v := strings.TrimSpace(r.FormValue("store_product_id"))
		in.StoreProductID = &v
	}
	if _, ok := r.Form["currency"]; ok {
		v := strings.ToUpper(strings.TrimSpace(r.FormValue("currency")))
		if v == "" {
			v = "USD"
		}
		in.Currency = &v
	}
	if desc := strings.TrimSpace(r.FormValue("description")); desc != "" {
		in.Description = &desc
	}
	// r69：模型策略四个槽位（整体替换；全空 = {} = 明确跟随全局/节点）。
	if _, ok := r.Form["model_policy_p1"]; ok {
		mp := map[string]string{}
		for _, key := range []string{"p1", "p2", "keyword_familiar", "interview_report"} {
			if v := strings.TrimSpace(r.FormValue("model_policy_" + key)); v != "" {
				mp[key] = v
			}
		}
		in.ModelPolicy = &mp
	}
	return in, nil
}

func parseFloatField(r *http.Request, key string, fallback float64) (float64, error) {
	raw := strings.TrimSpace(r.FormValue(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, fmt.Errorf("%s 不是合法数字: %s", key, raw)
	}
	return v, nil
}

func parseIntField(r *http.Request, key string, fallback int) (int, error) {
	raw := strings.TrimSpace(r.FormValue(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s 不是合法整数: %s", key, raw)
	}
	return v, nil
}

// parseGrantsText 支持两种写法：
//   - "review=3, generate=3, coach=10"
//   - `{"review":3,"generate":3}`
func parseGrantsText(raw string) (map[string]int, error) {
	raw = strings.TrimSpace(raw)
	out := map[string]int{}
	if raw == "" {
		return out, nil
	}
	if strings.HasPrefix(raw, "{") {
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return nil, fmt.Errorf("grants JSON 不合法: %v", err)
		}
		return out, nil
	}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kv := strings.FieldsFunc(part, func(r rune) bool { return r == '=' || r == ':' })
		if len(kv) != 2 {
			return nil, fmt.Errorf("grants 项 %q 格式应为 key=次数", part)
		}
		k := strings.ToLower(strings.TrimSpace(kv[0]))
		n, err := strconv.Atoi(strings.TrimSpace(kv[1]))
		if err != nil || n < 0 {
			return nil, fmt.Errorf("grants.%s 必须是非负整数", k)
		}
		out[k] = n
	}
	return out, nil
}

func defaultStr(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return strings.TrimSpace(v)
}

func strPtr(v string) *string { return &v }
func boolPtr(v bool) *bool    { return &v }
