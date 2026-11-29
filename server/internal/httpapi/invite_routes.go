// invite_routes.go — 邀请制灰度：用户兑换 + 管理员邀请码 + 状态（r17）。
//
// 端点：
//
//	POST /api/invite/redeem            登录态兑换（一码一账号；不写 purchases/不扣钱）
//	GET  /api/invite/status            登录态：tier / 到期 / 剩余天数 / 七项剩余次数 / payments_enabled
//	POST /api/admin/invites            {count,days,note[,expires_in_days,actor]} 批量生成
//	GET  /api/admin/invites            ?status=&limit= 列表
//	POST /api/admin/invites/{code}/revoke  撤销
//	POST /admin/product/invites/generate|revoke  后台 SKU 页表单（最小可用）
package httpapi

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/entitlements"
	"pivotpath/server/internal/invite"
)

// paymentsEnabled feature.payments（false=邀请制灰度；购买端点硬闸）。
func (s *Server) paymentsEnabled() bool {
	if s.Entitlements == nil {
		return false
	}
	return s.Entitlements.PaymentsEnabled()
}

func (s *Server) routesInvite() {
	m := s.mux
	m.HandleFunc("POST /api/invite/redeem", s.requireAuth(s.handleInviteRedeem))
	m.HandleFunc("GET /api/invite/status", s.requireAuth(s.handleInviteStatus))

	m.HandleFunc("POST /api/admin/invites", s.requireAdmin(s.handleAdminInviteGenerate))
	m.HandleFunc("POST /api/admin/invite-batches", s.requireAdmin(s.handleAdminInviteBatchCreate))
	m.HandleFunc("GET /api/admin/invite-batches", s.requireAdmin(s.handleAdminInviteBatchList))
	m.HandleFunc("POST /api/admin/invite-batches/{id}/active", s.requireAdmin(s.handleAdminInviteBatchActive))
	m.HandleFunc("GET /api/admin/invites", s.requireAdmin(s.handleAdminInviteList))
	m.HandleFunc("POST /api/admin/invites/{code}/revoke", s.requireAdmin(s.handleAdminInviteRevoke))

	// 后台页面（同一份服务；最小可用：批量生成 / 看 / 撤销）。
	m.HandleFunc("POST /admin/product/invites/generate", s.handleAdminInviteGenerateForm)
	m.HandleFunc("POST /admin/product/invites/revoke", s.handleAdminInviteRevokeForm)
	m.HandleFunc("POST /admin/product/invite-batches/create", s.handleAdminInviteBatchCreateForm)
	m.HandleFunc("POST /admin/product/invite-batches/toggle", s.handleAdminInviteBatchToggleForm)
}

/* ---------- 视图 ---------- */

type inviteQuotaView struct {
	Feature   string `json:"feature"`
	Label     string `json:"label"`
	Limit     int    `json:"limit"`
	Used      int    `json:"used"`
	Remaining int    `json:"remaining"`
	Period    string `json:"period,omitempty"`
}

type inviteStateView struct {
	Active        bool   `json:"active"`
	SKU           string `json:"sku,omitempty"`
	Source        string `json:"source,omitempty"`
	ExpiresAt     string `json:"expires_at,omitempty"`
	DaysRemaining int    `json:"days_remaining"`
	ExpiringSoon  bool   `json:"expiring_soon"` // 到期前 3 天提示
	Expired       bool   `json:"expired"`       // 有过邀请权益但已到期 → 「内测已结束，可申请新的邀请码」
}

type inviteStatusView struct {
	PaymentsEnabled bool                       `json:"payments_enabled"`
	Tier            string                     `json:"tier"`
	Invite          inviteStateView            `json:"invite"`
	GraySKU         configcatalog.GraySKU      `json:"gray_sku"`
	Quotas          map[string]inviteQuotaView `json:"quotas"`
}

type inviteRedeemView struct {
	Code          string                     `json:"code"`
	Channel       string                     `json:"channel,omitempty"`
	Campaign      string                     `json:"campaign,omitempty"`
	AlreadyActive bool                       `json:"already_active"`
	GrantDays     int                        `json:"grant_days"`
	SKU           string                     `json:"sku"`
	Tier          string                     `json:"tier"`
	ExpiresAt     string                     `json:"expires_at"`
	DaysRemaining int                        `json:"days_remaining"`
	GraySKU       configcatalog.GraySKU      `json:"gray_sku"`
	Quotas        map[string]inviteQuotaView `json:"quotas"`
}

// inviteFeatures 首页/付费墙展示的七项（顺序固定）。
func inviteFeatures() []string {
	return []string{
		entitlements.FeatureReview, entitlements.FeatureGenerate, entitlements.FeatureAlign,
		entitlements.FeatureDiag, entitlements.FeatureDirection, entitlements.FeatureCoach,
		entitlements.FeatureOrganize,
	}
}

func (s *Server) inviteQuotas(accountID string) map[string]inviteQuotaView {
	out := map[string]inviteQuotaView{}
	for _, f := range inviteFeatures() {
		dec := s.Entitlements.Status(accountID, f)
		out[f] = inviteQuotaView{Feature: f, Label: entitlements.FeatureLabel(f),
			Limit: dec.Limit, Used: dec.Used, Remaining: dec.Remaining, Period: dec.Period}
	}
	return out
}

// inviteStatusPayload 权益状态（用户兑换回执 / 状态端点 / 首页 共用同一个投影）。
func (s *Server) inviteStatusPayload(accountID string) inviteStatusView {
	now := time.Now().UTC()
	tier, _ := s.Entitlements.Tier(accountID)
	v := inviteStatusView{
		PaymentsEnabled: s.Entitlements.PaymentsEnabled(),
		Tier:            tier,
		GraySKU:         configcatalog.LoadGraySKU(s.Store.DB),
		Quotas:          s.inviteQuotas(accountID),
	}
	sku, exp, exists := s.Invite.LatestInvite(accountID)
	if exists {
		v.Invite.SKU = sku
		v.Invite.Source = "invite"
		v.Invite.ExpiresAt = exp
		v.Invite.DaysRemaining = invite.DaysRemaining(exp, now)
		if exp != "" && exp > now.Format(time.RFC3339) && tier == "standard" {
			v.Invite.Active = true
			v.Invite.ExpiringSoon = v.Invite.DaysRemaining > 0 && v.Invite.DaysRemaining <= 3
		} else if tier != "standard" {
			// 只有「确实已回到免费档」才显示内测已结束；若账号另有付费 standard 权益，不误报。
			v.Invite.Expired = true
		}
	}
	return v
}

/* ---------- 用户端点 ---------- */

func (s *Server) handleInviteStatus(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	WriteJSON(w, http.StatusOK, s.inviteStatusPayload(acc.ID))
}

func (s *Server) handleInviteRedeem(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法（需要 {\"code\":\"...\"}）")
		return
	}
	res, err := s.Invite.Redeem(acc.ID, req.Code)
	if err != nil {
		s.writeInviteErr(w, err)
		return
	}
	st := s.inviteStatusPayload(acc.ID)
	WriteJSON(w, http.StatusOK, inviteRedeemView{
		Code:          res.Code,
		Channel:       res.Channel,
		Campaign:      res.Campaign,
		AlreadyActive: res.AlreadyActive,
		GrantDays:     res.Days,
		SKU:           res.SKU,
		Tier:          st.Tier,
		ExpiresAt:     res.ExpiresAt,
		DaysRemaining: invite.DaysRemaining(res.ExpiresAt, time.Now().UTC()),
		GraySKU:       st.GraySKU,
		Quotas:        st.Quotas,
	})
}

func (s *Server) writeInviteErr(w http.ResponseWriter, err error) {
	if e, ok := invite.AsError(err); ok {
		log.Printf("[invite] %s: %s", e.Code, e.Msg)
		WriteErr(w, e.HTTP, e.Code, e.Msg)
		return
	}
	log.Printf("[invite] internal: %v", err)
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "邀请码服务开小差了，请稍后再试")
}

/* ---------- 管理端点（JSON） ---------- */

func (s *Server) handleAdminInviteGenerate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Count         int    `json:"count"`
		Days          int    `json:"days"`
		Note          string `json:"note"`
		ExpiresInDays int    `json:"expires_in_days"`
		Actor         string `json:"actor"`
		BatchID       string `json:"batch_id"`
		SKU           string `json:"sku_id"`
		Channel       string `json:"channel"`
		Campaign      string `json:"campaign"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法（需要 {\"count\":N,\"days\":D,\"note\":\"\"}）")
		return
	}
	var codes []invite.Code
	var err error
	if strings.TrimSpace(req.BatchID) != "" {
		codes, err = s.Invite.GenerateInBatch(req.Actor, req.BatchID, req.Count, req.ExpiresInDays, req.Note)
	} else {
		codes, err = s.Invite.Generate(req.Actor, req.Count, req.Days, req.ExpiresInDays, req.Note, req.SKU, req.Channel, req.Campaign)
	}
	if err != nil {
		s.writeInviteErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"codes": codes, "count": len(codes),
		"grant_days": codes[0].GrantDays, "expires_at": codes[0].ExpiresAt,
		"gray_sku": configcatalog.LoadGraySKU(s.Store.DB),
		"note":     "邀请码免费；兑换只写 entitlements（source=invite），不写 purchases/不扣钱",
	})
}

func (s *Server) handleAdminInviteBatchCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name  string `json:"name"`
		SKU   string `json:"sku_id"`
		Days  int    `json:"days"`
		Note  string `json:"note"`
		Actor string `json:"actor"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	b, err := s.Invite.CreateBatch(req.Actor, req.Name, req.SKU, req.Days, req.Note)
	if err != nil {
		s.writeInviteErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"batch": b})
}

func (s *Server) handleAdminInviteBatchList(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := s.Invite.ListBatches(limit)
	if err != nil {
		s.writeInviteErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
}

func (s *Server) handleAdminInviteBatchActive(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Active bool   `json:"active"`
		Actor  string `json:"actor"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req)
	b, err := s.Invite.SetBatchActive(r.PathValue("id"), req.Active, req.Actor)
	if err != nil {
		s.writeInviteErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"batch": b})
}

func (s *Server) handleAdminInviteList(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	status := r.URL.Query().Get("status")
	items, err := s.Invite.List(limit, status)
	if err != nil {
		s.writeInviteErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": items, "count": len(items),
		"statuses": []string{"unused", "used", "revoked", "expired"},
		"gray_sku": configcatalog.LoadGraySKU(s.Store.DB),
	})
}

func (s *Server) handleAdminInviteRevoke(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Note  string `json:"note"`
		Actor string `json:"actor"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&req)
	c, err := s.Invite.Revoke(req.Actor, r.PathValue("code"), req.Note)
	if err != nil {
		s.writeInviteErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"code": c, "note": "已撤销；已激活的权益不回收"})
}

/* ---------- 后台页面表单（/admin/product/skus） ---------- */

func (s *Server) handleAdminInviteGenerateForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	count, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("count")))
	days, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("days")))
	expires, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("expires_in_days")))
	actor := strings.TrimSpace(r.FormValue("actor"))
	note := strings.TrimSpace(r.FormValue("note"))
	batchID := strings.TrimSpace(r.FormValue("batch_id"))
	var codes []invite.Code
	var err error
	if batchID != "" {
		codes, err = s.Invite.GenerateInBatch(actor, batchID, count, expires, note)
	} else {
		codes, err = s.Invite.Generate(actor, count, days, expires, note,
			strings.TrimSpace(r.FormValue("sku_id")), strings.TrimSpace(r.FormValue("channel")), strings.TrimSpace(r.FormValue("campaign")))
	}
	if err != nil {
		s.redirectInvitePage(w, r, "err="+inviteEscape(err.Error()))
		return
	}
	list := make([]string, 0, len(codes))
	for _, c := range codes {
		list = append(list, c.Code)
	}
	s.redirectInvitePage(w, r, "msg="+urlQuery(strings.Join(list, " "))+"&count="+strconv.Itoa(len(codes)))
}

func (s *Server) handleAdminInviteBatchCreateForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	days, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("days")))
	b, err := s.Invite.CreateBatch(strings.TrimSpace(r.FormValue("actor")), strings.TrimSpace(r.FormValue("name")),
		strings.TrimSpace(r.FormValue("sku_id")), days, strings.TrimSpace(r.FormValue("note")))
	if err != nil {
		s.redirectInvitePage(w, r, "err="+inviteEscape(err.Error()))
		return
	}
	s.redirectInvitePage(w, r, "msg="+inviteEscape("已创建批次 "+b.Name+"（"+b.ID+"）"))
}

func (s *Server) handleAdminInviteBatchToggleForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	active := strings.TrimSpace(r.FormValue("active")) == "1"
	if _, err := s.Invite.SetBatchActive(strings.TrimSpace(r.FormValue("id")), active, strings.TrimSpace(r.FormValue("actor"))); err != nil {
		s.redirectInvitePage(w, r, "err="+inviteEscape(err.Error()))
		return
	}
	s.redirectInvitePage(w, r, "msg="+inviteEscape("批次状态已更新"))
}

func (s *Server) handleAdminInviteRevokeForm(w http.ResponseWriter, r *http.Request) {
	if !s.finalAuthed(w, r) {
		return
	}
	_ = r.ParseForm()
	code := strings.TrimSpace(r.FormValue("code"))
	c, err := s.Invite.Revoke(strings.TrimSpace(r.FormValue("actor")), code, strings.TrimSpace(r.FormValue("note")))
	if err != nil {
		s.redirectInvitePage(w, r, "err="+inviteEscape(err.Error()))
		return
	}
	s.redirectInvitePage(w, r, "msg="+inviteEscape("已撤销 "+c.Code))
}

func (s *Server) redirectInvitePage(w http.ResponseWriter, r *http.Request, query string) {
	http.Redirect(w, r, "/admin/product/skus?"+query, http.StatusFound)
}

func inviteEscape(s string) string { return urlQuery(strings.TrimSpace(s)) }

/* ---------- 后台页面卡片（/admin/product/skus） ---------- */

// inviteCardHTML 邀请码管理（最小可用：批量生成 / 看 / 撤销）。
func (s *Server) inviteCardHTML() string {
	g := configcatalog.LoadGraySKU(s.Store.DB)
	var b strings.Builder
	b.WriteString(`<div class="pp-card"><h3>邀请码（邀请制内测）</h3>`)
	mode := `<span class="pp-badge low">off</span>`
	if s.paymentsEnabled() {
		mode = `<span class="pp-badge ok">on</span>`
	}
	fmt.Fprintf(&b, `<div class="pp-muted">付费模式 feature.payments = %s（false=灰度不收费：购买端点 403 PAYMENTS_DISABLED，iOS 付费墙只出邀请码兑换）。邀请码免费，只写 entitlements（source=invite），不写 purchases、不扣钱。</div>`, mode)
	fmt.Fprintf(&b, `<div class="pp-muted" style="margin-top:6px">旧 gray SKU（<code>catalog.skus</code> 的 <code>id=gray_invite</code>；旧 <code>catalog.gray_sku</code> 兼容回退）：<code>%s</code> · %s · kind=%s · tier=%s · %d 天 · active=%v；grants: review=%d generate=%d align=%d diag=%d direction=%d coach=%d organize=%d。</div>`,
		esc(g.ID), esc(g.Name), esc(g.Kind), esc(g.Tier), g.PeriodDays, g.Active,
		g.Grants["review"], g.Grants["generate"], g.Grants["align"], g.Grants["diag"],
		g.Grants["direction"], g.Grants["coach"], g.Grants["organize"])
	b.WriteString(`<div class="pp-muted" style="margin-top:4px">选 SKU 生成：兑换后按该 SKU 的 grants 叠加到账号月配额（不覆盖/不清零）；SKU 权益改完下一次请求即生效。</div>`)

	var skuOpts strings.Builder
	skuOpts.WriteString(`<option value="">旧 gray（默认，兼容）</option>`)
	for _, it := range configcatalog.LoadCatalogSKUs(s.Store.DB) {
		if !it.Active || (it.Kind != "invite" && it.Kind != "subscription") {
			continue
		}
		fmt.Fprintf(&skuOpts, `<option value="%s">%s（%s / %s / %d 天）</option>`,
			esc(it.ID), esc(it.Name), esc(it.ID), esc(it.Tier), it.PeriodDays)
	}
	fmt.Fprintf(&b, `<form method="post" action="/admin/product/invites/generate" class="row" style="margin-top:10px">
<input class="pp-input" name="count" value="5" placeholder="数量" style="width:80px">
<select class="pp-input" name="sku_id" style="width:280px">%s</select>
<input class="pp-input" name="days" placeholder="天数（空=SKU 默认 %d）" style="width:180px">
<input class="pp-input" name="expires_in_days" placeholder="码有效期(天，空=不过期)" style="width:200px">
<input class="pp-input" name="note" placeholder="备注" style="width:170px">
<input class="pp-input" name="actor" placeholder="操作人" style="width:110px">
<button class="pp-btn">批量生成</button></form>`, skuOpts.String(), g.PeriodDays)

	items, _ := s.Invite.List(50, "")
	b.WriteString(`<table style="margin-top:10px"><tr><th>邀请码</th><th>状态</th><th>SKU</th><th>天数</th><th>已用</th><th>创建</th><th>到期</th><th>备注</th><th></th></tr>`)
	if len(items) == 0 {
		b.WriteString(`<tr><td colspan="9" class="pp-muted">还没有邀请码</td></tr>`)
	}
	badge := map[string]string{"unused": `<span class="pp-badge ok">未用</span>`, "used": `<span class="pp-badge low">已用</span>`,
		"revoked": `<span class="pp-badge low">已撤销</span>`, "expired": `<span class="pp-badge low">已过期</span>`}
	for _, c := range items {
		exp := c.ExpiresAt
		if exp == "" {
			exp = "不过期"
		}
		skuLabel := c.SKU
		if skuLabel == "" {
			skuLabel = "gray（旧）"
		}
		fmt.Fprintf(&b, `<tr><td><code>%s</code></td><td>%s</td><td class="pp-muted">%s</td><td>%d</td><td>%d/%d</td><td class="pp-muted">%s</td><td class="pp-muted">%s</td><td class="pp-muted">%s</td><td>`,
			esc(c.Code), badge[c.Status], esc(skuLabel), c.GrantDays, c.UsedCount, c.MaxUses, esc(c.CreatedAt), esc(exp), esc(c.Note))
		if c.Status == "unused" || c.Status == "expired" {
			fmt.Fprintf(&b, `<form method="post" action="/admin/product/invites/revoke" style="margin:0"><input type="hidden" name="code" value="%s"><input class="pp-input" name="actor" placeholder="操作人" style="width:90px"><button class="pp-btn ghost">撤销</button></form>`, esc(c.Code))
		}
		b.WriteString(`</td></tr>`)
	}
	b.WriteString(`</table></div>`)
	return b.String()
}
