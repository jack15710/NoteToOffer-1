// admin_config_center_routes.go — v7.1 配置中心 API（config_items / 草稿 / P2 Input Map / Prompt body）。
//
// 鉴权沿用 Bearer admin token（requireAdmin）。
// 口径：config_items 是生效值；草稿复用 config_releases/config_release_items；
// 发布/回滚写 admin_audit；schema 保持 54（不建新表）。
package httpapi

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"pivotpath/server/internal/admin2"
	"pivotpath/server/internal/configcatalog"
)

func (s *Server) routesAdminConfigCenter() {
	m := s.mux
	// config_items 生效值
	m.HandleFunc("GET /api/admin/config", s.requireAdmin(s.handleAdminConfigItems))
	// r11：标准参数目录（每键定义/默认/当前/单位/范围/读取点/热生效/legacy）
	m.HandleFunc("GET /api/admin/config/catalog", s.requireAdmin(s.handleAdminConfigCatalog))
	m.HandleFunc("PUT /api/admin/config/{key}", s.requireAdmin(s.handleAdminConfigItemPut))
	// 草稿（config_releases + config_release_items）
	m.HandleFunc("POST /api/admin/config/drafts", s.requireAdmin(s.handleAdminConfigDraftCreate))
	m.HandleFunc("GET /api/admin/config/drafts", s.requireAdmin(s.handleAdminConfigDraftList))
	m.HandleFunc("GET /api/admin/config/drafts/{id}", s.requireAdmin(s.handleAdminConfigDraftGet))
	m.HandleFunc("POST /api/admin/config/drafts/{id}/publish", s.requireAdmin(s.handleAdminConfigDraftPublish))
	m.HandleFunc("POST /api/admin/config/drafts/{id}/rollback", s.requireAdmin(s.handleAdminConfigDraftRollback))
	// P2 Input Map 版本（读取 / 发布）
	m.HandleFunc("GET /api/admin/config/p2-input-map", s.requireAdmin(s.handleAdminP2InputMapList))
	m.HandleFunc("POST /api/admin/config/p2-input-map", s.requireAdmin(s.handleAdminP2InputMapCreate))
	m.HandleFunc("GET /api/admin/config/p2-input-map/{id}", s.requireAdmin(s.handleAdminP2InputMapGet))
	m.HandleFunc("POST /api/admin/config/p2-input-map/{id}/publish", s.requireAdmin(s.handleAdminP2InputMapPublish))
	// r35：模型路由/override 只读查询 + 幂等清除（后台页面复用同一套 DB 语义）
	m.HandleFunc("GET /api/admin/model-routes", s.requireAdmin(s.handleAdminModelRoutes))
	m.HandleFunc("POST /api/admin/model-overrides/clear", s.requireAdmin(s.handleAdminModelOverridesClear))
	// Prompt 版本 body 编辑 / 发布（不替换既有版本行）
	m.HandleFunc("GET /api/admin/config/prompt-versions/{id}", s.requireAdmin(s.handleAdminPromptVersionGet))
	m.HandleFunc("PUT /api/admin/config/prompt-versions/{id}", s.requireAdmin(s.handleAdminPromptVersionPut))
	m.HandleFunc("POST /api/admin/config/prompt-versions/{id}/publish", s.requireAdmin(s.handleAdminPromptVersionPublish))
	// r10：新建版本（默认 draft；publish=true 时创建即发布并 retire 旧 active）
	m.HandleFunc("POST /api/admin/config/prompt-versions", s.requireAdmin(s.handleAdminPromptVersionCreate))
	// r10：全部槽位总览（含启动时新注册的 P1/P2/ALIGN/DIRECTION；?slot=S57 附带版本列表）
	m.HandleFunc("GET /api/admin/config/prompt-versions", s.requireAdmin(s.handleAdminPromptVersionList))
}

func adminActor(r *http.Request) string {
	var req struct {
		Actor string `json:"actor"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if strings.TrimSpace(req.Actor) == "" {
		return "admin"
	}
	return strings.TrimSpace(req.Actor)
}

/* ---------- 标准参数目录（r11） ---------- */

// catalogEntry 目录项 = 标准定义 + 当前生效值 + 是否已写入 config_items。
type catalogEntry struct {
	configcatalog.Def
	Current       any    `json:"current"`
	CurrentSource string `json:"current_source"`
	UpdatedAt     string `json:"updated_at,omitempty"`
	Configured    bool   `json:"configured"`
}

// handleAdminConfigCatalog GET /api/admin/config/catalog
// 返回全部键（config_items 现有键 + 目录新增键 + 旧 SKU legacy），按四域分组统计。
func (s *Server) handleAdminConfigCatalog(w http.ResponseWriter, r *http.Request) {
	items, err := s.Admin2.ConfigItems()
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	cur := map[string]any{}
	updated := map[string]string{}
	for _, it := range items {
		cur[it.Key] = it.Value
		updated[it.Key] = it.UpdatedAt
	}
	serverSKUs := map[string]float64{}
	if s.Commerce != nil {
		for id, sku := range s.Commerce.SKUs() {
			serverSKUs[id] = sku.PriceNum
		}
	}
	out := []catalogEntry{}
	seen := map[string]bool{}
	missing := []string{}
	for _, d := range configcatalog.All() {
		e := catalogEntry{Def: d, Current: d.Default, CurrentSource: d.CurrentSource}
		if e.CurrentSource == "" {
			e.CurrentSource = "config_items"
		}
		if d.Legacy && d.CurrentSource == "server.json" {
			if v, ok := serverSKUs[strings.TrimPrefix(d.Key, "pricing.")]; ok {
				e.Current = v
			}
		}
		if v, ok := cur[d.Key]; ok {
			e.Current = v
			e.CurrentSource = "config_items"
			e.Configured = true
			e.UpdatedAt = updated[d.Key]
		}
		if d.Seed && !e.Configured {
			missing = append(missing, d.Key)
		}
		out = append(out, e)
		seen[d.Key] = true
	}
	// 防御：config_items 里出现未登记键时也要出现在目录里（并明确标 undefined），
	// 避免“后台看得到、目录查不到”。
	undefined := []string{}
	for k, v := range cur {
		if seen[k] {
			continue
		}
		undefined = append(undefined, k)
		scope := k
		if i := strings.Index(k, "."); i > 0 {
			scope = k[:i]
		}
		out = append(out, catalogEntry{
			Def: configcatalog.Def{Key: k, Label: k, Description: "未登记定义（需补 configcatalog；运行时读取点未知）",
				Unit: "", Scope: scope, Type: "unknown", Default: nil, Hot: false, Reference: "未登记", Seed: false},
			Current: v, CurrentSource: "config_items", Configured: true, UpdatedAt: updated[k],
		})
	}
	sort.Strings(missing)
	sort.Strings(undefined)
	type domainInfo struct {
		Name  string `json:"name"`
		Label string `json:"label"`
		Count int    `json:"count"`
		Hot   int    `json:"hot_count"`
	}
	domains := []domainInfo{}
	for _, name := range configcatalog.Domains {
		di := domainInfo{Name: name, Label: configcatalog.DomainLabels[name]}
		for _, e := range out {
			if e.Scope != name {
				continue
			}
			di.Count++
			if e.Hot && !e.Legacy {
				di.Hot++
			}
		}
		domains = append(domains, di)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": out, "count": len(out), "domains": domains,
		"missing_in_db": missing, "undefined_in_catalog": undefined,
		"domains_order": configcatalog.Domains,
		"note": "current 为 config_items 实时值；legacy=true 表示运行时不读（旧文件价/未实现功能）；" +
			"hot=true 表示改完同进程下一次请求生效，无需重启。",
	})
}

/* ---------- config_items ---------- */

func (s *Server) handleAdminConfigItems(w http.ResponseWriter, r *http.Request) {
	items, err := s.Admin2.ConfigItems()
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	v71 := s.Commerce.V71SKUs()
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":          items,
		"count":          len(items),
		"config_version": s.Admin2.Version(),
		"v71_skus":       v71,
		"note":           "config_items 是业务生效值（quota./pricing./model./feature.）；改价请走草稿→发布，发布后立即生效",
	})
}

// handleAdminConfigItemPut 直接改单个生效值（紧急路径；正规路径 = 草稿→发布）。
func (s *Server) handleAdminConfigItemPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Value any    `json:"value"`
		Note  string `json:"note"`
		Actor string `json:"actor"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法（需要 {\"value\":...,\"note\":\"\"}）")
		return
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	it, err := s.Admin2.SetConfigItem(actor, r.PathValue("key"), req.Value, req.Note)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"item": it, "hot": true,
		"note": "已直接写 config_items（立即生效）；需要审计链/回滚时请改用草稿"})
}

/* ---------- 草稿 ---------- */

func (s *Server) handleAdminConfigDraftCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Note  string         `json:"note"`
		Actor string         `json:"actor"`
		Items map[string]any `json:"items"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法（需要 {\"items\":{\"key\":value}}）")
		return
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	d, err := s.Admin2.CreateConfigDraft(actor, req.Note, req.Items)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"draft": d, "note": "草稿已建；POST .../publish 才写生效值"})
}

func (s *Server) handleAdminConfigDraftList(w http.ResponseWriter, r *http.Request) {
	list, err := s.Admin2.ListConfigDrafts(30)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"drafts": list, "count": len(list)})
}

func (s *Server) handleAdminConfigDraftGet(w http.ResponseWriter, r *http.Request) {
	d, err := s.Admin2.GetConfigDraft(r.PathValue("id"))
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, d)
}

func (s *Server) handleAdminConfigDraftPublish(w http.ResponseWriter, r *http.Request) {
	actor := adminActor(r)
	d, err := s.Admin2.PublishConfigDraft(r.PathValue("id"), actor)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	items := map[string]any{}
	for _, it := range d.Items {
		if cur, err := s.Admin2.ConfigItem(it.Key); err == nil {
			items[it.Key] = cur.Value
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"draft": d, "effective": items, "hot": true,
		"note": "已写入 config_items（业务下一次请求即读到新值，无需重启）"})
}

func (s *Server) handleAdminConfigDraftRollback(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Actor  string `json:"actor"`
		Reason string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	d, err := s.Admin2.RollbackConfigDraft(r.PathValue("id"), actor, req.Reason)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	items := map[string]any{}
	for _, it := range d.Items {
		if cur, err := s.Admin2.ConfigItem(it.Key); err == nil {
			items[it.Key] = cur.Value
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{"draft": d, "effective": items, "hot": true,
		"note": "已回滚到草稿建立前的生效值"})
}

/* ---------- P2 Input Map ---------- */

func (s *Server) handleAdminP2InputMapList(w http.ResponseWriter, r *http.Request) {
	list, err := s.Admin2.P2InputMaps()
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"versions": list, "count": len(list)})
}

func (s *Server) handleAdminP2InputMapGet(w http.ResponseWriter, r *http.Request) {
	v, err := s.Admin2.P2InputMap(r.PathValue("id"))
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleAdminP2InputMapCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Blocks json.RawMessage `json:"blocks"`
		Note   string          `json:"note"`
		Actor  string          `json:"actor"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法（需要 {\"blocks\":[...]}）")
		return
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	v, err := s.Admin2.CreateP2InputMapDraft(actor, req.Blocks)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"version": v, "note": "新版本为 draft；POST .../publish 发布"})
}

func (s *Server) handleAdminP2InputMapPublish(w http.ResponseWriter, r *http.Request) {
	v, err := s.Admin2.PublishP2InputMap(r.PathValue("id"), adminActor(r))
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"version": v, "note": "已发布；旧 published 版本归档为 archived"})
}

/* ---------- Prompt 版本 body ---------- */

// handleAdminPromptVersionList 全部槽位总览（GET /api/admin/config/prompt-versions[?slot=S57]）。
// 返回每个 slot 的 active 版本/正文大小/运行时来源（db|file|embed|missing），
// 便于确认“所有 LLM 调用点都有 prompt_versions 行 + 后台入口”。
func (s *Server) handleAdminPromptVersionList(w http.ResponseWriter, r *http.Request) {
	slots, err := s.Admin2.PromptSlotSummaries()
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	out := map[string]any{
		"slots": slots, "count": len(slots),
		"note": "运行时来源：db = prompt_versions active body（发布后下一次调用生效）；file/embed = 兜底",
	}
	if slot := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("slot"))); slot != "" {
		all, verr := s.Admin2.PromptVersions()
		if verr != nil {
			s.writeAdmin2Err(w, verr)
			return
		}
		filtered := []admin2.PromptVersion{}
		for _, v := range all {
			if strings.EqualFold(v.Slot, slot) {
				filtered = append(filtered, v)
			}
		}
		out["slot"] = slot
		out["versions"] = filtered
	}
	WriteJSON(w, http.StatusOK, out)
}

// handleAdminPromptVersionCreate 新建版本（POST /api/admin/config/prompt-versions）。
// 请求：{"slot":"P1_REVIEW_EN","body":"...","note":"why","publish":true,"actor":"ops"}
// publish 缺省 false（draft，不影响线上）；true 时创建即发布（同 slot 旧 active → retired）。
func (s *Server) handleAdminPromptVersionCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Slot    string `json:"slot"`
		Body    string `json:"body"`
		Note    string `json:"note"`
		Publish bool   `json:"publish"`
		Actor   string `json:"actor"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法（需要 {\"slot\":\"...\",\"body\":\"...\"}）")
		return
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	p, err := s.Admin2.CreatePromptVersion(actor, req.Slot, req.Body, req.Note, req.Publish)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	note := "新版本为 draft；POST .../publish 发布后才影响运行时"
	if req.Publish {
		note = "已创建并发布为 active；同 slot 旧 active 标记 retired（行与正文保留），下一次调用即用新正文"
	}
	WriteJSON(w, http.StatusOK, map[string]any{"version": p, "published": req.Publish, "note": note})
}

func (s *Server) handleAdminPromptVersionGet(w http.ResponseWriter, r *http.Request) {
	p, err := s.Admin2.PromptVersionDetail(r.PathValue("id"))
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, p)
}

func (s *Server) handleAdminPromptVersionPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Body  string `json:"body"`
		Actor string `json:"actor"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法（需要 {\"body\":\"...\"}）")
		return
	}
	actor := strings.TrimSpace(req.Actor)
	if actor == "" {
		actor = "admin"
	}
	p, err := s.Admin2.UpdatePromptVersionBody(r.PathValue("id"), req.Body, actor)
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"version": p, "note": "body 已保存（未发布；不影响线上版本）"})
}

func (s *Server) handleAdminPromptVersionPublish(w http.ResponseWriter, r *http.Request) {
	p, err := s.Admin2.PublishPromptVersion(r.PathValue("id"), adminActor(r))
	if err != nil {
		s.writeAdmin2Err(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"version": p, "note": "已标记 active；同 slot 旧 active 版本标记 retired（行与正文保留）"})
}
