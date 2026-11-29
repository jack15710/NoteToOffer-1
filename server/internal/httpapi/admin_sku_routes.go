// admin_sku_routes.go — Admin SKU 目录 API（r20）。
//
// 端点（Bearer admin token）：
//
//	GET  /api/admin/skus                 列表（含来源/归档项）
//	POST /api/admin/skus                 新建 / 复制（body.copy_from）
//	PUT  /api/admin/skus/{id}            更新（价格/权益/周期/active/sort/...）
//	POST /api/admin/skus/{id}/archive    归档（active=false）
//	POST /api/admin/skus/preview         预览 paywall 投影（不落库）
//
// 写操作统一走 admin2.SKUs（config_items + admin_audit，不建表）。
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"pivotpath/server/internal/admin2"
	"pivotpath/server/internal/commerce"
	"pivotpath/server/internal/configcatalog"
)

func (s *Server) routesAdminSKUs() {
	m := s.mux
	m.HandleFunc("GET /api/admin/skus", s.requireAdmin(s.handleAdminSKUList))
	m.HandleFunc("POST /api/admin/skus", s.requireAdmin(s.handleAdminSKUCreate))
	m.HandleFunc("POST /api/admin/skus/preview", s.requireAdmin(s.handleAdminSKUPreview))
	m.HandleFunc("PUT /api/admin/skus/{id}", s.requireAdmin(s.handleAdminSKUUpdate))
	m.HandleFunc("POST /api/admin/skus/{id}/archive", s.requireAdmin(s.handleAdminSKUArchive))
}

func (s *Server) handleAdminSKUList(w http.ResponseWriter, r *http.Request) {
	res, err := s.Admin2.SKUList()
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": res.Items, "count": res.Count, "source": res.Source,
		"updated_at": res.UpdatedAt, "warning": res.Warning,
		"paywall_skus": s.Commerce.V71SKUs(),
		"note": "catalog.skus 是唯一 SKU 目录；source=config_items 为生效目录，defaults/fallback 为内置回退。" +
			"active=false=归档（付费墙不展示、不可购买）。",
	})
}

func (s *Server) handleAdminSKUCreate(w http.ResponseWriter, r *http.Request) {
	in, copyFrom, actor, note, err := decodeSKURequest(w, r)
	if err != nil {
		return
	}
	sku, err := s.Admin2.CreateSKU(actor, in, copyFrom)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	res, _ := s.Admin2.SKUList()
	WriteJSON(w, http.StatusOK, map[string]any{"item": sku, "items": skuItemsOf(res), "count": skuCountOf(res),
		"note": noteOr(note, "SKU 已新建/复制；下一次 /api/paywall/config 立即生效")})
}

func (s *Server) handleAdminSKUUpdate(w http.ResponseWriter, r *http.Request) {
	in, _, actor, note, err := decodeSKURequest(w, r)
	if err != nil {
		return
	}
	sku, uerr := s.Admin2.UpdateSKU(actor, r.PathValue("id"), in)
	if uerr != nil {
		s.writeAdmin2Err(w, uerr)
		return
	}
	res, _ := s.Admin2.SKUList()
	WriteJSON(w, http.StatusOK, map[string]any{"item": sku, "items": skuItemsOf(res), "count": skuCountOf(res),
		"note": noteOr(note, "SKU 已更新；价格/权益/周期下一次请求立即生效")})
}

func (s *Server) handleAdminSKUArchive(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Actor string `json:"actor"`
		Note  string `json:"note"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	sku, err := s.Admin2.ArchiveSKU(actor, r.PathValue("id"), req.Note)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	res, _ := s.Admin2.SKUList()
	WriteJSON(w, http.StatusOK, map[string]any{"item": sku, "items": skuItemsOf(res), "count": skuCountOf(res),
		"note": "已归档（active=false）；付费墙不再展示、购买端点拒绝；历史购买/权益仍可读"})
}

func (s *Server) handleAdminSKUPreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SKUs       []configcatalog.CatalogSKU `json:"skus"`
		ActiveOnly *bool                      `json:"active_only"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法（需要 {\"skus\":[...]}）")
		return
	}
	items, err := s.Admin2.PreviewSKUs(req.SKUs)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	activeOnly := true
	if req.ActiveOnly != nil {
		activeOnly = *req.ActiveOnly
	}
	skus := commerce.V71SKUsFromCatalog(items, activeOnly)
	WriteJSON(w, http.StatusOK, map[string]any{
		"valid": true, "count": len(skus), "v71_skus": skus,
		"paywall": map[string]any{"v71_skus": skus, "payments_enabled": s.paymentsEnabled()},
		"note":    "仅预览，不写 config_items；确认后走 POST/PUT /api/admin/skus",
	})
}

/* ---------- 请求解析 ---------- */

// decodeSKURequest 支持两种 body：
//  1. {"copy_from":"std_monthly","actor":"ops","note":"","sku":{...}}（推荐，字段可部分传）
//  2. 直接 {...sku 字段..., "copy_from":"", "actor":""}（方便 curl）
func decodeSKURequest(w http.ResponseWriter, r *http.Request) (admin2.SKUInput, string, string, string, error) {
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&raw); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return admin2.SKUInput{}, "", "", "", err
	}
	copyFrom := rawString(raw["copy_from"])
	actor := rawString(raw["actor"])
	note := rawString(raw["note"])
	var in admin2.SKUInput
	if skuRaw, ok := raw["sku"]; ok && len(skuRaw) > 0 && string(skuRaw) != "null" {
		if err := json.Unmarshal(skuRaw, &in); err != nil {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "sku 字段不合法: "+err.Error())
			return in, copyFrom, actor, note, err
		}
	} else {
		// 直接从整个 body 解（未知字段忽略）。
		b, _ := json.Marshal(raw)
		if err := json.Unmarshal(b, &in); err != nil {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "SKU 字段不合法: "+err.Error())
			return in, copyFrom, actor, note, err
		}
	}
	if strings.TrimSpace(actor) == "" {
		actor = "admin"
	}
	return in, copyFrom, strings.TrimSpace(actor), strings.TrimSpace(note), nil
}

func rawString(raw json.RawMessage) string {
	var s string
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &s)
	}
	return strings.TrimSpace(s)
}

func noteOr(note, fallback string) string {
	if strings.TrimSpace(note) != "" {
		return note
	}
	return fallback
}

func skuItemsOf(res *admin2.SKUListResult) []configcatalog.CatalogSKU {
	if res == nil {
		return []configcatalog.CatalogSKU{}
	}
	return res.Items
}

func skuCountOf(res *admin2.SKUListResult) int {
	if res == nil {
		return 0
	}
	return res.Count
}
