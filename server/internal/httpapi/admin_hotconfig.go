// admin_hotconfig.go — v9.15.3 配置热下发通道（server.json 白名单写入）。
//
// 背景（真实审计）：后台部分配置页此前只写 config_parameters（例如 pricing.*/template.*/flow.*），
// 但计费/付费墙/模板根本不读这些键 —— 页面能点、服务端不生效。本文件提供两条受控写入通道：
//
//	POST /admin/product/pricing/save  调价（server.json pricing.table；双签 + 审计 + 热重载）
//	POST /admin/platform/gate/save    灰度/模块开关（deepdig.screening_enabled / rt_live_enabled / flags.*）
//
// 纪律：只允许白名单路径；不允许直接 POST 任意 JSON；写入走 mutateServerJSON
// （tmp+rename 原子写 → ForceReload → 重载失败回滚 → admin_audit 留痕）。
package httpapi

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// handleProductPricingSave 调价：pricing.table 条目（展示价 + 计费数字）。
// 双签：actor / approver 必须填写且不同（Product + Finance）。
func (s *Server) handleProductPricingSave(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	id := strings.TrimSpace(r.FormValue("id"))
	price := strings.TrimSpace(r.FormValue("price"))
	priceNumRaw := strings.TrimSpace(r.FormValue("price_num"))
	actor := strings.TrimSpace(r.FormValue("actor"))
	approver := strings.TrimSpace(r.FormValue("approver"))

	if id == "" || price == "" || priceNumRaw == "" {
		s.handleProductSKUs(w, r, "❌ 调价失败：SKU / 展示价 / 计费数字都必填")
		return
	}
	priceNum, err := strconv.ParseFloat(priceNumRaw, 64)
	if err != nil || priceNum < 0 || priceNum > 100000 {
		s.handleProductSKUs(w, r, "❌ 调价失败：计费数字需为 0–100000 的数字")
		return
	}
	if actor == "" || approver == "" || strings.EqualFold(actor, approver) {
		s.handleProductSKUs(w, r, "❌ 调价失败：需要 Product + Finance 两个不同的签署人（双签）")
		return
	}
	ok := s.mutateServerJSON(w, r, "pricing_save", func(root map[string]any) error {
		pr, _ := root["pricing"].(map[string]any)
		if pr == nil {
			return fmt.Errorf("server.json 缺 pricing 段")
		}
		tbl, _ := pr["table"].([]any)
		for _, it := range tbl {
			m, _ := it.(map[string]any)
			if m == nil || fmt.Sprint(m["id"]) != id {
				continue
			}
			m["price"] = price
			m["price_num"] = priceNum
			return nil
		}
		return fmt.Errorf("SKU %s 不在 pricing.table（只允许改已存在的条目）", id)
	})
	if !ok {
		return // mutateServerJSON 已写错误响应
	}
	// 双签留痕（audit 的 action 里带签署人；before/after 由原子写通道记录）
	_, _ = s.Store.DB.Exec(`INSERT INTO admin_audit(admin_id, action, target, before_json, after_json, created_at)
		VALUES(?,?,?,?,?,datetime('now'))`,
		actor, "pricing_dual_sign", id, "", "approver="+approver+" price="+price+" price_num="+priceNumRaw)
	s.handleProductSKUs(w, r, "✅ 已保存并热更："+id+" → "+price+"（$"+priceNumRaw+"）；付费墙/下单立即生效")
}

// handlePlatformGateSave 灰度/模块开关：只允许白名单键，写入 server.json 并热重载。
func (s *Server) handlePlatformGateSave(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	key := strings.TrimSpace(r.FormValue("key"))
	val := strings.TrimSpace(r.FormValue("value"))
	actor := strings.TrimSpace(r.FormValue("actor"))
	if actor == "" {
		actor = "admin"
	}
	on := val == "on" || val == "1" || strings.EqualFold(val, "true")
	if r.FormValue("confirm") != "1" {
		s.handleProductJourney(w, r, "❌ 请勾选确认：已了解开关影响与关闭后果")
		return
	}
	// 白名单：路径 → 期望的父级 JSON 对象键
	type gate struct {
		parent []string
		field  string
	}
	gates := map[string]gate{
		"screening_enabled":      {[]string{"deepdig"}, "screening_enabled"},
		"rt_live_enabled":        {[]string{"deepdig", "roundtable"}, "rt_live_enabled"},
		"flags.deepdig_module":   {[]string{"flags"}, "deepdig_module"},
		"flags.campaign_module":  {[]string{"flags"}, "campaign_module"},
		"flags.growth_module":    {[]string{"flags"}, "growth_module"},
		"flags.interview_module": {[]string{"flags"}, "interview_module"},
	}
	g, ok := gates[key]
	if !ok {
		s.handleProductJourney(w, r, "❌ 不支持的开关："+key)
		return
	}
	ok = s.mutateServerJSON(w, r, "gate_save", func(root map[string]any) error {
		cur := root
		for _, p := range g.parent {
			next, _ := cur[p].(map[string]any)
			if next == nil {
				return fmt.Errorf("server.json 缺 %s 段", p)
			}
			cur = next
		}
		cur[g.field] = on
		return nil
	})
	if !ok {
		return
	}
	_, _ = s.Store.DB.Exec(`INSERT INTO admin_audit(admin_id, action, target, before_json, after_json, created_at)
		VALUES(?,?,?,?,?,datetime('now'))`, actor, "gate_toggle", key, "", fmt.Sprint(on))
	state := "开启"
	if !on {
		state = "关闭"
	}
	s.handleProductJourney(w, r, "✅ 已"+state+"并热更："+key+"（请求处理立即按新值，无需重启）")
}

// handleProductFeatureSave 功能开关（feature.*）保存：二次确认、白名单、审计、回当前页。
func (s *Server) handleProductFeatureSave(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	key := strings.TrimSpace(r.FormValue("key"))
	allowed := map[string]bool{
		"feature.payments": true, "feature.merge": true, "feature.merge_requires_standard": true,
		"feature.ask_ledger": true, "feature.direction_mining": true, "feature.light_align": true,
		"feature.student_mode": true,
	}
	if !allowed[key] {
		http.Redirect(w, r, "/admin/product/journey?err="+urlQuery("不支持的 feature 开关："+key), http.StatusFound)
		return
	}
	if r.FormValue("confirm") != "1" {
		http.Redirect(w, r, "/admin/product/journey?err="+urlQuery("请勾选确认：已了解该开关的影响与关闭后果"), http.StatusFound)
		return
	}
	val := strings.EqualFold(strings.TrimSpace(r.FormValue("value")), "true")
	actor := strings.TrimSpace(r.FormValue("actor"))
	if actor == "" {
		actor = "admin"
	}
	if _, err := s.Admin2.ConfigItem(key); err != nil {
		http.Redirect(w, r, "/admin/product/journey?err="+urlQuery("配置项不存在："+key), http.StatusFound)
		return
	}
	if _, err := s.Admin2.SetConfigItem(actor, key, val, "功能开关页确认切换"); err != nil {
		http.Redirect(w, r, "/admin/product/journey?err="+urlQuery(err.Error()), http.StatusFound)
		return
	}
	state := "on"
	if !val {
		state = "off"
	}
	http.Redirect(w, r, "/admin/product/journey?msg="+urlQuery("已切换 "+key+" = "+state+"（立即生效，审计已写）"), http.StatusFound)
}
