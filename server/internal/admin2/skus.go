// skus.go — Admin SKU 目录 CRUD（config_items `catalog.skus`，不新增表）。
//
// 口径（父任务 r20）：
//   - 目录只有一份：config_items.catalog.skus（JSON 数组）；Admin 增/改/复制/停用/排序；
//   - 校验失败/冲突返回 BAD_REQUEST（HTTP 400），错误信息可直接展示给运营；
//   - 每次写都写 admin_audit（action=sku_create / sku_update / sku_archive）；
//   - 不建表、不改 schema；config_items 里继续按 JSON 字符串存（兼容配置中心的类型校验）。
package admin2

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"pivotpath/server/internal/configcatalog"
)

// SKUListResult 目录读取结果（含来源，便于后台区分“生效目录/内置回退/坏 JSON”）。
type SKUListResult struct {
	Items     []configcatalog.CatalogSKU `json:"items"`
	Count     int                        `json:"count"`
	Source    string                     `json:"source"` // config_items | defaults | fallback
	UpdatedAt string                     `json:"updated_at,omitempty"`
	Warning   string                     `json:"warning,omitempty"`
}

// SKUInput 新建/更新/复制的输入（指针字段 = 未传则保留原值/默认值）。
type SKUInput struct {
	ID             *string            `json:"id"`
	Name           *string            `json:"name"`
	Kind           *string            `json:"kind"`
	Tier           *string            `json:"tier"`
	Price          *float64           `json:"price"`
	Currency       *string            `json:"currency"`
	PeriodDays     *int               `json:"period_days"`
	StoreProductID *string            `json:"store_product_id"`
	IntroPrice     *float64           `json:"intro_price"`
	Active         *bool              `json:"active"`
	Sort           *int               `json:"sort"`
	Badge          *string            `json:"badge"`
	Description    *string            `json:"description"`
	Grants         *map[string]int    `json:"grants"`
	ModelPolicy    *map[string]string `json:"model_policy"`
}

// SKUList 读取统一 SKU 目录。
func (s *Service) SKUList() (*SKUListResult, error) {
	res := &SKUListResult{Items: []configcatalog.CatalogSKU{}, Source: "defaults"}
	var raw, updated string
	err := s.DB.QueryRow(`SELECT value_json, updated_at FROM config_items WHERE key=?`, configcatalog.SKUsKey).
		Scan(&raw, &updated)
	if err == sql.ErrNoRows {
		res.Items = configcatalog.DefaultCatalogSKUs()
		res.Count = len(res.Items)
		return res, nil
	}
	if err != nil {
		return nil, err
	}
	res.UpdatedAt = updated
	items, perr := configcatalog.ParseCatalogSKUs(raw)
	if perr != nil {
		res.Source = "fallback"
		res.Warning = "catalog.skus 当前不可用，运行时已回退内置目录：" + perr.Error()
		res.Items = configcatalog.DefaultCatalogSKUs()
		res.Count = len(res.Items)
		return res, nil
	}
	res.Items = items
	res.Count = len(items)
	res.Source = "config_items"
	return res, nil
}

// CreateSKU 新建 SKU。copyFrom 非空时以该 SKU 为底稿复制（未传字段沿用底稿）。
func (s *Service) CreateSKU(actor string, in SKUInput, copyFrom string) (configcatalog.CatalogSKU, error) {
	listRes, err := s.SKUList()
	if err != nil {
		return configcatalog.CatalogSKU{}, err
	}
	items := listRes.Items
	copyFrom = strings.ToLower(strings.TrimSpace(copyFrom))
	var sku configcatalog.CatalogSKU
	if copyFrom != "" {
		cp := copyFrom
		base, ok := findSKU(items, cp)
		if !ok {
			return configcatalog.CatalogSKU{}, Err("NOT_FOUND", "要复制的 SKU 不存在: "+cp)
		}
		sku = base
		sku.Grants = cloneGrantMap(base.Grants)
		sku.ModelPolicy = configcatalog.CloneModelPolicy(base.ModelPolicy)
		if sku.Name != "" {
			sku.Name += "（副本）"
		}
		sku.ID = ""
		// store_product_id 全局唯一；复制件必须由运营显式改成新商品 ID（空可重复）。
		sku.StoreProductID = ""
		sku.Sort = nextSort(items)
	} else {
		sku = configcatalog.CatalogSKU{
			Kind: "subscription", Tier: "standard", Currency: "USD", Active: true,
			Sort: nextSort(items), Grants: map[string]int{},
		}
	}
	applySKUInput(&sku, in)
	sku.ID = strings.ToLower(strings.TrimSpace(sku.ID))
	if sku.ID == "" {
		if copyFrom != "" {
			sku.ID = uniqueCopyID(items, copyFrom)
		} else {
			return configcatalog.CatalogSKU{}, Err("BAD_REQUEST", "id 必填（小写 a-z/0-9/_）")
		}
	}
	if _, exists := findSKU(items, sku.ID); exists {
		return configcatalog.CatalogSKU{}, Err("BAD_REQUEST", "SKU id 已存在: "+sku.ID)
	}
	items = append(items, sku)
	if err := s.saveSKUs(actor, "sku_create", sku.ID, "新建 SKU "+sku.ID, items); err != nil {
		return configcatalog.CatalogSKU{}, err
	}
	return sku, nil
}

// UpdateSKU 更新 SKU（id 不可改；未传字段保留原值）。
func (s *Service) UpdateSKU(actor, id string, in SKUInput) (configcatalog.CatalogSKU, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	listRes, err := s.SKUList()
	if err != nil {
		return configcatalog.CatalogSKU{}, err
	}
	items := listRes.Items
	idx := -1
	for i := range items {
		if items[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return configcatalog.CatalogSKU{}, Err("NOT_FOUND", "SKU 不存在: "+id)
	}
	if in.ID != nil && strings.ToLower(strings.TrimSpace(*in.ID)) != id {
		return configcatalog.CatalogSKU{}, Err("BAD_REQUEST", "id 不允许修改（路径与请求体不一致）")
	}
	before := items[idx]
	sku := before
	sku.Grants = cloneGrantMap(before.Grants)
	sku.ModelPolicy = configcatalog.CloneModelPolicy(before.ModelPolicy)
	applySKUInput(&sku, in)
	sku.ID = id
	items[idx] = sku
	if err := s.saveSKUs(actor, "sku_update", id, "更新 SKU "+id, items); err != nil {
		return configcatalog.CatalogSKU{}, err
	}
	return sku, nil
}

// ArchiveSKU 归档（active=false；不物理删除，历史购买/权益仍可读）。
func (s *Service) ArchiveSKU(actor, id, note string) (configcatalog.CatalogSKU, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	listRes, err := s.SKUList()
	if err != nil {
		return configcatalog.CatalogSKU{}, err
	}
	items := listRes.Items
	idx := -1
	for i := range items {
		if items[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return configcatalog.CatalogSKU{}, Err("NOT_FOUND", "SKU 不存在: "+id)
	}
	items[idx].Active = false
	msg := "停用 SKU " + id
	if strings.TrimSpace(note) != "" {
		msg += "：" + strings.TrimSpace(note)
	}
	if err := s.saveSKUs(actor, "sku_archive", id, msg, items); err != nil {
		return configcatalog.CatalogSKU{}, err
	}
	return items[idx], nil
}

// PreviewSKUs 校验并返回付费墙投影（不落库）。
func (s *Service) PreviewSKUs(items []configcatalog.CatalogSKU) ([]configcatalog.CatalogSKU, error) {
	if len(items) == 0 {
		listRes, err := s.SKUList()
		if err != nil {
			return nil, err
		}
		items = listRes.Items
	}
	items = append([]configcatalog.CatalogSKU(nil), items...)
	configcatalog.NormalizeCatalogSKUs(items)
	if err := configcatalog.ValidateCatalogSKUs(items); err != nil {
		return nil, Err("BAD_REQUEST", err.Error())
	}
	configcatalog.SortCatalogSKUs(items)
	return items, nil
}

/* ---------- 内部 ---------- */

func (s *Service) saveSKUs(actor, action, target, note string, items []configcatalog.CatalogSKU) error {
	if actor = strings.TrimSpace(actor); actor == "" {
		actor = "admin"
	}
	if err := configcatalog.ValidateCatalogSKUs(items); err != nil {
		return Err("BAD_REQUEST", err.Error())
	}
	// 写前再归一化一次，避免大小写/空格/id 重复绕过校验。
	configcatalog.NormalizeCatalogSKUs(items)
	if err := configcatalog.ValidateCatalogSKUs(items); err != nil {
		return Err("BAD_REQUEST", err.Error())
	}
	configcatalog.SortCatalogSKUs(items)
	raw, err := json.Marshal(items)
	if err != nil {
		return Err("INTERNAL", "SKU 目录序列化失败: "+err.Error())
	}
	// config_items 的值保持 JSON 字符串类型（与配置中心既有类型/校验一致）。
	val, _ := json.Marshal(string(raw))
	now := s.nowStr()
	var before string
	_ = s.DB.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, configcatalog.SKUsKey).Scan(&before)
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json, updated_at=excluded.updated_at`,
		configcatalog.SKUsKey, string(val), now); err != nil {
		return err
	}
	after := auditJSON(items, note)
	if _, err := tx.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, action, target, before, after, now); err != nil {
		return err
	}
	return tx.Commit()
}

func findSKU(items []configcatalog.CatalogSKU, id string) (configcatalog.CatalogSKU, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, it := range items {
		if it.ID == id {
			return it, true
		}
	}
	return configcatalog.CatalogSKU{}, false
}

func cloneGrantMap(in map[string]int) map[string]int {
	out := map[string]int{}
	for k, v := range in {
		out[k] = v
	}
	return out
}

func nextSort(items []configcatalog.CatalogSKU) int {
	max := 0
	for _, it := range items {
		if it.Sort > max {
			max = it.Sort
		}
	}
	if max <= 0 {
		return 10
	}
	return max + 10
}

func uniqueCopyID(items []configcatalog.CatalogSKU, base string) string {
	if base == "" {
		base = "sku"
	}
	for i := 1; i < 1000; i++ {
		id := fmt.Sprintf("%s_copy", base)
		if i > 1 {
			id = fmt.Sprintf("%s_copy%d", base, i)
		}
		if _, ok := findSKU(items, id); !ok {
			return id
		}
	}
	return base + "_copy999"
}

func applySKUInput(sku *configcatalog.CatalogSKU, in SKUInput) {
	if in.ID != nil {
		sku.ID = strings.ToLower(strings.TrimSpace(*in.ID))
	}
	if in.Name != nil {
		sku.Name = strings.TrimSpace(*in.Name)
	}
	if in.Kind != nil {
		sku.Kind = strings.ToLower(strings.TrimSpace(*in.Kind))
	}
	if in.Tier != nil {
		sku.Tier = strings.ToLower(strings.TrimSpace(*in.Tier))
	}
	if in.Price != nil {
		sku.Price = *in.Price
	}
	if in.Currency != nil {
		sku.Currency = strings.ToUpper(strings.TrimSpace(*in.Currency))
	}
	if in.PeriodDays != nil {
		sku.PeriodDays = *in.PeriodDays
	}
	if in.StoreProductID != nil {
		sku.StoreProductID = strings.TrimSpace(*in.StoreProductID)
	}
	if in.IntroPrice != nil {
		sku.IntroPrice = *in.IntroPrice
	}
	if in.Active != nil {
		sku.Active = *in.Active
	}
	if in.Sort != nil {
		sku.Sort = *in.Sort
	}
	if in.Badge != nil {
		sku.Badge = strings.TrimSpace(*in.Badge)
	}
	if in.Description != nil {
		sku.Description = strings.TrimSpace(*in.Description)
	}
	if in.Grants != nil {
		sku.Grants = cloneGrantMap(*in.Grants)
	}
	if in.ModelPolicy != nil {
		sku.ModelPolicy = configcatalog.NormalizeModelPolicy(*in.ModelPolicy)
	}
}

// SKUGrantsText 把 grants 渲染成 "review=3, generate=3, ..."（后台表格展示/编辑）。
func SKUGrantsText(grants map[string]int) string {
	keys := make([]string, 0, len(grants))
	for k := range grants {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, grants[k]))
	}
	return strings.Join(parts, ", ")
}
