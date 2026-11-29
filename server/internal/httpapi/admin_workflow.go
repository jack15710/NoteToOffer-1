// admin_workflow.go — v3.9 工作流编排 + 模型库 CRUD + 配置版本删除。
//
// 需求口径（用户原话）：
//   - 配置记录应该可以删除（现在只能增加不能删除）；
//   - 配置方式以数据流（调用大模型的节点）为流程：每个节点下拉选已有大模型/ASR/TTS，
//     只显示该节点可调用的类型；选「端侧」= App 本地处理（零云成本）；
//   - 模型统一列表：预置主流条目（智谱 GLM-5.3 / 5.3-Flash 各自单列），参数逐项可编辑，
//     名字可自定义（如"智谱小爱"），支持完全手动创建（自部署 OpenAI 兼容模型）；
//   - 全局默认统一配置：未绑定节点自动继承，不从零开始；
//   - 配置完成手动「保存为使用版本」；版本表带成本计算（可排序/看明细）；
//   - 节点可直接点开提示词编辑——与提示词工坊同一份数据（prompts/*.json），双向实时同步。
//
// 写入纪律：所有写操作走原子写四步管线（tmp+rename → 热重载 → 严校验 → 失败回滚）+ 全程审计。
// 工作流/模型库编辑不自动形成版本记录——版本由「保存为使用版本」按钮显式生成（POST /config/versions）。
package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/llm"
)

/* ---------- 读取 ---------- */

// handleModelList GET /api/admin/models —— 模型库全量 + 节点目录 + 泳道 + 条目接入状态
// v3.9.11 纪律：密钥明文永不回传（endpoint 里 api_key/secret_id 置空，另给 key_set/secret_id_set 布尔）。
func (s *Server) handleModelList(w http.ResponseWriter, r *http.Request) {
	s.Cfg.MaybeReload()
	sc := s.Cfg.Server()
	// 脱敏副本（前端编辑表单用；密钥空值回写=保持不变，见 handleModelUpdate）
	sanitized := make([]config.ModelEntry, 0, len(sc.Registry.Models))
	for _, m := range sc.Registry.Models {
		cp := m
		if cp.Endpoint.APIKey != "" {
			cp.Endpoint.APIKey = "" // 已配置——不回传明文；编辑时留空=保持
			cp.Endpoint.KeySet = true
		}
		if cp.Endpoint.SecretID != "" {
			cp.Endpoint.SecretID = ""
			cp.Endpoint.SecretIDSet = true
		}
		if cp.Endpoint.APIKeyEnv != "" && os.Getenv(cp.Endpoint.APIKeyEnv) != "" {
			cp.Endpoint.EnvHit = true // 环境变量已命中（生产推荐方式）
		}
		sanitized = append(sanitized, cp)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"models":        sanitized,
		"node_catalog":  activeNodeCatalog(),
		"lanes":         config.WorkflowLanes,
		"asr_providers": providerKeys(sc.ASR.Providers),
		"tts_providers": providerKeys(sc.TTS.Providers),
		"llm_providers": providerKeys(sc.Model.Providers),
		"note":          "v3.9.11：key 粒度=模型条目（endpoint 字段）；密钥明文永不回传（key_set=true 表示已配，编辑时留空=保持不变）",
	})
}

func providerKeys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// handleWorkflowGet GET /api/admin/workflow —— 工作流（全局默认+节点绑定）+ 每节点当前生效路由 + 成本测算
func (s *Server) handleWorkflowGet(w http.ResponseWriter, r *http.Request) {
	s.Cfg.MaybeReload()
	sc := s.Cfg.Server()
	// 每节点当前生效路由（显式绑定 → 全局默认 → 旧链；from 标注来源）
	effective := map[string]map[string]any{}
	for _, nd := range config.WorkflowNodeCatalog {
		if nd.Kind == "llm" {
			// v9.15.3：与真实 resolveRoute 同序（DB 节点绑定 → 本条线全局绑定 → server.json 节点/默认 → legacy），
			// 保证「后台显示 = 实际调用」；from 新增 db_node / line 两种来源。
			p, m, src := s.effectiveLLMRoute(nd.ID)
			effective[nd.ID] = map[string]any{"provider": p, "model": m, "from": src}
			continue
		}
		sessType := "standard"
		if nd.ID == "iv_asr" {
			sessType = "sprint" // ASR 生效口径按冲刺场展示（云端声学卖点）
		}
		track, sup, entry := voiceTrackFull(*sc, nd.ID, sessType)
		effective[nd.ID] = map[string]any{"track": track, "supplier": orStr2(sup), "model": entryModel(entry), "from": trackFrom(*sc, nd.ID, entry)}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"workflow":  sc.Workflow,
		"effective": effective,
		"estimate":  llm.CostEstimate(*sc),
		"catalog":   activeNodeCatalog(),
		"lanes":     config.WorkflowLanes,
	})
}

// voiceTrackFull 语音节点解析（track, supplier, entry）
func voiceTrackFull(sc config.ServerConfig, node, sessType string) (track, sup string, entry *config.ModelEntry) {
	// 复用 llm 包静态解析（estimate.go voiceTrackOf）
	return llm.VoiceTrackView(sc, node, sessType)
}

func entryModel(e *config.ModelEntry) string {
	if e == nil {
		return ""
	}
	return e.Model
}

func trackFrom(sc config.ServerConfig, node string, entry *config.ModelEntry) string {
	if entry == nil {
		return "legacy"
	}
	if b, ok := sc.Workflow.Nodes[node]; ok && b.ModelID != "" {
		return "node"
	}
	return "default"
}

func orStr2(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

/* ---------- 写入（原子四步管线） ---------- */

// mutateServerJSON 读当前 server.json 原文 → map 级定点修改 → 原子写回 + 热更 + 严校验 + 回滚。
// map 级修改保留未知字段（不走 typed round-trip 丢字段）。
func (s *Server) mutateServerJSON(w http.ResponseWriter, r *http.Request, action string, mutate func(root map[string]any) error) bool {
	s.Cfg.MaybeReload()
	raw := s.Cfg.ServerRaw()
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "当前 server.json 不可解析: "+err.Error())
		return false
	}
	before := string(raw)
	// v3.9：文件里还没有 model_registry（旧配置）时，先把运行时模型库固化进来——
	// ① 后续节点绑定校验能找到条目；② 本次起版本快照/回滚携带完整模型库。
	if _, ok := root["model_registry"]; !ok {
		if b, err := json.Marshal(s.Cfg.Server().Registry); err == nil {
			var reg map[string]any
			if json.Unmarshal(b, &reg) == nil {
				root["model_registry"] = reg
			}
		}
	}
	if err := mutate(root); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, err.Error())
		return false
	}
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "序列化失败: "+err.Error())
		return false
	}
	if err := s.atomicConfigWrite(w, r, "server.json", out, action, before, string(out)); err != nil {
		return false // 已写错误响应（含回滚）
	}
	return true
}

// entryToMap 条目 → map（写回用）
func entryToMap(e config.ModelEntry) map[string]any {
	b, _ := json.Marshal(e)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

var idSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

// newEntryID 展示名 → slug id（ASCII 用尽时回退 provider-model；去重追加序号）
func newEntryID(models []any, name, fallback string) string {
	base := idSlugRe.ReplaceAllString(strings.ToLower(name), "-")
	base = strings.Trim(base, "-")
	if base == "" && fallback != "" {
		base = idSlugRe.ReplaceAllString(strings.ToLower(fallback), "-")
		base = strings.Trim(base, "-")
	}
	if base == "" {
		base = "model"
	}
	if len(base) > 48 {
		base = base[:48]
	}
	have := map[string]bool{}
	for _, m := range models {
		if mm, ok := m.(map[string]any); ok {
			if id, _ := mm["id"].(string); id != "" {
				have[id] = true
			}
		}
	}
	if !have[base] {
		return base
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if !have[cand] {
			return cand
		}
	}
}

// handleModelCreate POST /api/admin/models —— 新建条目（v3.9.11：接入参数直接随条目 endpoint 携带；
// key 粒度=模型——同一供应商多 key 各条目各配各的；供应商级 provider_config 已废除）
func (s *Server) handleModelCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DisplayName string               `json:"display_name"`
		Kind        string               `json:"kind"` // llm | asr | tts
		Provider    string               `json:"provider"`
		Model       string               `json:"model"`
		Endpoint    config.ModelEndpoint `json:"endpoint"` // v3.9.11 条目级接入（接入点/Key/env）
		Params      config.ModelParams   `json:"params"`
		Pricing     config.ModelPricing  `json:"pricing"`
		Note        string               `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	if strings.TrimSpace(req.DisplayName) == "" {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "需要 display_name（条目名，可随时改）")
		return
	}
	// v9.15.3：环境变量栏只接受变量名（真实事故：把 Key 粘到这一栏 → os.Getenv 取不到，报错还回显 Key）
	if env := strings.TrimSpace(req.Endpoint.APIKeyEnv); env != "" && !config.ValidEnvName(env) {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "endpoint.api_key_env 必须是环境变量名（字母/数字/下划线，如 ZHIPU_API_KEY）；你填的看起来是 Key 本体——请把 Key 填到 endpoint.api_key。为安全起见错误信息不回显该值")
		return
	}
	switch req.Kind {
	case "llm", "asr", "tts":
	default:
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "kind 必须为 llm | asr | tts")
		return
	}
	if req.Provider == "" {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "需要 provider（供应商：ark | zhipu | dashscope | deepseek | tencent | azure | bytedance | aliyun | client_side）")
		return
	}
	req.Endpoint.KeySet, req.Endpoint.SecretIDSet, req.Endpoint.EnvHit = false, false, false // 状态位不落盘
	createdID := ""                                                                          // 新建条目 id（响应回传，供前端一键接入后绑定默认）
	ok := s.mutateServerJSON(w, r, "model_create", func(root map[string]any) error {
		// llm 条目：接入可用性预检（条目级接入点 或 供应商级 legacy base_url 至少一个在）
		if req.Kind == "llm" {
			if req.Endpoint.BaseURL == "" {
				provs, _ := root["model"].(map[string]any)
				legacy := false
				if provs != nil {
					if ps, _ := provs["providers"].(map[string]any); ps != nil {
						if pm, _ := ps[req.Provider].(map[string]any); pm != nil {
							legacy = fmt.Sprint(pm["base_url"]) != ""
						}
					}
				}
				if !legacy {
					return fmt.Errorf("llm 条目需要接入点：endpoint.base_url 不能为空（OpenAI 兼容根，如 https://open.bigmodel.cn/api/paas/v4）")
				}
			}
		}
		reg, _ := root["model_registry"].(map[string]any)
		if reg == nil {
			reg = map[string]any{}
			root["model_registry"] = reg
		}
		models, _ := reg["models"].([]any)
		now := time.Now().UTC().Format(time.RFC3339)
		entry := config.ModelEntry{
			ID: newEntryID(models, req.DisplayName, req.Provider+"-"+req.Model), CreatedAt: now,
			DisplayName: req.DisplayName, Kind: req.Kind, Provider: req.Provider,
			Model: req.Model, Endpoint: req.Endpoint, Params: req.Params, Pricing: req.Pricing, Note: req.Note,
		}
		reg["models"] = append(models, entryToMap(entry))
		createdID = entry.ID
		return nil
	})
	if !ok {
		return
	}
	s.auditLight(r, "model_create", req.DisplayName)
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "id": createdID})
}

// handleModelUpdate PUT /api/admin/models/{id} —— 编辑条目（名称/模型名/接入参数/价目/note 全部可改）
// v3.9.11 密钥纪律：密钥类字段（api_key/secret_id）空值=保持不变（前端不回传明文）；
// 非密钥字段（base_url/env 名/region/app_id/cluster）非空才覆盖（空=保持，防误清）。
// 状态位（key_set 等）由服务端剥除，永不落盘。
func (s *Server) handleModelUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req config.ModelEntry
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	// v9.15.3：环境变量栏只接受变量名（防止 Key 被当变量名；错误信息不回显该值）
	if env := strings.TrimSpace(req.Endpoint.APIKeyEnv); env != "" && !config.ValidEnvName(env) {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "endpoint.api_key_env 必须是环境变量名（字母/数字/下划线，如 ZHIPU_API_KEY）；你填的看起来是 Key 本体——请把 Key 填到 endpoint.api_key。为安全起见错误信息不回显该值")
		return
	}
	ok := s.mutateServerJSON(w, r, "model_update", func(root map[string]any) error {
		reg, _ := root["model_registry"].(map[string]any)
		models, _ := reg["models"].([]any)
		for i, m := range models {
			mm, _ := m.(map[string]any)
			if mm == nil || fmt.Sprint(mm["id"]) != id {
				continue
			}
			// v3.9.12 部分更新安全语义：顶层字段（kind/provider/model/display_name/note/
			// params/pricing）未提供（零值）= 保持原值——curl/API 只改 endpoint 不再清空条目；
			// 提供了才覆盖。系统条目保护不变。
			if req.Kind == "" {
				req.Kind = fmt.Sprint(mm["kind"])
			}
			if req.Provider == "" {
				req.Provider = fmt.Sprint(mm["provider"])
			}
			if req.Model == "" {
				req.Model = fmt.Sprint(mm["model"])
			}
			if req.DisplayName == "" {
				req.DisplayName = fmt.Sprint(mm["display_name"])
			}
			if req.Note == "" {
				req.Note = fmt.Sprint(mm["note"])
			}
			// params/pricing 零值=保持原值（部分更新不清定价与参数）
			if req.Params == (config.ModelParams{}) {
				if b, err := json.Marshal(mm["params"]); err == nil {
					_ = json.Unmarshal(b, &req.Params)
				}
			}
			if req.Pricing == (config.ModelPricing{}) {
				if b, err := json.Marshal(mm["pricing"]); err == nil {
					_ = json.Unmarshal(b, &req.Pricing)
				}
			}
			// 系统条目保护：kind/provider 不可改（端侧底座）；其余全量可编辑
			if sys, _ := mm["system"].(bool); sys {
				if req.Kind != "" && req.Kind != fmt.Sprint(mm["kind"]) {
					return fmt.Errorf("系统条目（端侧）kind 不可改")
				}
				if req.Provider != "" && req.Provider != fmt.Sprint(mm["provider"]) {
					return fmt.Errorf("系统条目 provider 不可改（client_side 底座）")
				}
			}
			// 旧条目 endpoint（密钥保持语义的基准）
			var oldEP config.ModelEndpoint
			if em, _ := mm["endpoint"].(map[string]any); em != nil {
				if b, err := json.Marshal(em); err == nil {
					_ = json.Unmarshal(b, &oldEP)
				}
			}
			newEP := req.Endpoint
			if newEP.APIKey == "" {
				newEP.APIKey = oldEP.APIKey // 留空=保持已配密钥（明文永不回传→回写不丢）
			}
			if newEP.SecretID == "" {
				newEP.SecretID = oldEP.SecretID
			}
			if newEP.BaseURL == "" {
				newEP.BaseURL = oldEP.BaseURL
			}
			if newEP.APIKeyEnv == "" {
				newEP.APIKeyEnv = oldEP.APIKeyEnv
			}
			if newEP.Region == "" {
				newEP.Region = oldEP.Region
			}
			if newEP.AppID == "" {
				newEP.AppID = oldEP.AppID
			}
			if newEP.Cluster == "" {
				newEP.Cluster = oldEP.Cluster
			}
			newEP.KeySet, newEP.SecretIDSet, newEP.EnvHit = false, false, false
			upd := entryToMap(req)
			if epm, err := json.Marshal(newEP); err == nil {
				var epMap map[string]any
				if json.Unmarshal(epm, &epMap) == nil {
					upd["endpoint"] = epMap
				}
			}
			upd["id"] = id
			if v, had := mm["system"]; had {
				upd["system"] = v
			}
			if v, had := mm["created_at"]; had {
				upd["created_at"] = v // 创建时间不可改（排序锚点）
			}
			models[i] = upd
			return nil
		}
		return fmt.Errorf("条目 %s 不存在", id)
	})
	if !ok {
		return
	}
	s.auditLight(r, "model_update", id)
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleModelDelete DELETE /api/admin/models/{id} —— 删除条目
// 纪律：系统条目（端侧）不可删；被工作流节点或全局默认引用的条目不可删（先解绑）。
func (s *Server) handleModelDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ok := s.mutateServerJSON(w, r, "model_delete", func(root map[string]any) error {
		reg, _ := root["model_registry"].(map[string]any)
		models, _ := reg["models"].([]any)
		var target map[string]any
		idx := -1
		for i, m := range models {
			mm, _ := m.(map[string]any)
			if mm != nil && fmt.Sprint(mm["id"]) == id {
				target, idx = mm, i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("条目 %s 不存在", id)
		}
		if sys, _ := target["system"].(bool); sys {
			return fmt.Errorf("系统条目（端侧底座）不可删除")
		}
		// 引用检查：workflow.nodes + workflow.defaults
		wf, _ := root["workflow"].(map[string]any)
		if wf != nil {
			if nodes, _ := wf["nodes"].(map[string]any); nodes != nil {
				for node, v := range nodes {
					nb, _ := v.(map[string]any)
					if nb == nil {
						continue
					}
					if fmt.Sprint(nb["model_id"]) == id {
						return fmt.Errorf("条目被工作流节点 %s 引用——先在节点上换绑或解绑再删除", node)
					}
				}
			}
			if defs, _ := wf["defaults"].(map[string]any); defs != nil {
				for kind, v := range defs {
					if fmt.Sprint(v) == id {
						return fmt.Errorf("条目是 %s 的全局默认——先清掉全局默认再删除", kind)
					}
				}
			}
		}
		reg["models"] = append(models[:idx], models[idx+1:]...)
		return nil
	})
	if !ok {
		return
	}
	s.auditLight(r, "model_delete", id)
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleWorkflowPut PUT /api/admin/workflow —— 保存全局默认 + 节点绑定（不自动形成版本记录；
// 「保存为使用版本」走 POST /api/admin/config/versions 显式具名快照）
func (s *Server) handleWorkflowPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Defaults map[string]string            `json:"defaults"` // kind → entry id
		Nodes    map[string]map[string]string `json:"nodes"`    // node → {model_id}（v3.9.13：fallback 已移除）
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法")
		return
	}
	ok := s.mutateServerJSON(w, r, "workflow_write", func(root map[string]any) error {
		// 校验：条目存在 + kind 匹配
		var sc config.ServerConfig
		rawNow, _ := json.Marshal(root)
		if err := json.Unmarshal(rawNow, &sc); err != nil {
			return fmt.Errorf("server.json 结构异常: %w", err)
		}
		entryKind := map[string]string{}
		for _, m := range sc.Registry.Models {
			entryKind[m.ID] = m.Kind
		}
		for kind, id := range req.Defaults {
			switch kind {
			case "llm", "asr", "tts":
			default:
				return fmt.Errorf("defaults 键必须为 llm|asr|tts（收到 %q）", kind)
			}
			if id == "" {
				continue // 清空该类默认
			}
			if entryKind[id] != kind {
				return fmt.Errorf("全局默认 %s 需选 %s 类型条目（%s 不是）", kind, kind, id)
			}
		}
		for node, nb := range req.Nodes {
			nd, found := config.NodeDescByID(node)
			if !found {
				return fmt.Errorf("未知工作流节点 %q", node)
			}
			mid := nb["model_id"]
			if mid == "" {
				continue // 解绑
			}
			if entryKind[mid] != nd.Kind {
				return fmt.Errorf("节点 %s 只能绑定 %s 类型条目（%s 是 %s）", node, nd.Kind, mid, entryKind[mid])
			}
		}
		wf, _ := root["workflow"].(map[string]any)
		if wf == nil {
			wf = map[string]any{}
			root["workflow"] = wf
		}
		// defaults
		defs := map[string]any{}
		for k, v := range req.Defaults {
			if v != "" {
				defs[k] = v
			}
		}
		if len(defs) > 0 {
			wf["defaults"] = defs
		} else {
			delete(wf, "defaults")
		}
		// nodes
		nodes := map[string]any{}
		for node, nb := range req.Nodes {
			mid := nb["model_id"]
			if mid == "" {
				continue
			}
			entry := map[string]any{"model_id": mid} // v3.9.13：fallback 字段已移除（失败不回退）
			nodes[node] = entry
		}
		if len(nodes) > 0 {
			wf["nodes"] = nodes
		} else {
			delete(wf, "nodes")
		}
		return nil
	})
	if !ok {
		return
	}
	s.auditLight(r, "workflow_write", "defaults+nodes")
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "reloaded": true})
}

// handleConfigVersionDelete DELETE /api/admin/config/versions/{id} —— 删除配置记录
// 纪律：启用中的版本不可删（先切别的版本）；删除进审计。
func (s *Server) handleConfigVersionDelete(w http.ResponseWriter, r *http.Request) {
	id := atoiOr(r.PathValue("id"), 0)
	if id <= 0 {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺版本 id")
		return
	}
	if err := s.CfgVer.Delete(int64(id)); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, err.Error())
		return
	}
	s.audit(r, "config_version_delete", fmt.Sprintf("v%d", id), "", "")
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": id})
}

// auditLight 轻审计（不记前后值——原子写管线已记全量）
func (s *Server) auditLight(r *http.Request, action, target string) {
	s.audit(r, action, target, "", "")
}

// retiredNodeIDs 已退役节点：代码保留（历史回放/兼容），配置页不展示。
// 注意：s38 不在此列——v9.14 核对发现它仍是面试线「终场终评」的真实调用点
// （interview/report_v50.go 首读报告时调用 S38，prompt 文件 config/prompts/s38.json 亦为终评实文），
// 旧注释「S38 已由 S53 取代」只对方向画像成立，对面试终评不成立。
var retiredNodeIDs = map[string]bool{
	"s30": true, "l30": true, "l1": true,
	// v9.15.2：资产工坊九槽位下线（前端入口/API/图都不再出现；数据保留但不进主链）
	"s13": true, "s15": true, "s16": true, "s17": true, "s18": true,
	"s19": true, "s20": true, "s21": true, "s26": true,
	// 旧盘点/教练槽位（S54/S55/S34V2 取代）：不出现主链
	"s39": true, "s40": true, "s41": true,
}

// activeNodeCatalog 过滤退役节点，并清理指向退役节点的 Next。
func activeNodeCatalog() []config.NodeDesc {
	out := make([]config.NodeDesc, 0, len(config.WorkflowNodeCatalog))
	for _, nd := range config.WorkflowNodeCatalog {
		if retiredNodeIDs[strings.ToLower(nd.ID)] || retiredNodeIDs[strings.ToLower(nd.Slot)] {
			continue
		}
		nxt := make([]string, 0, len(nd.Next))
		for _, n := range nd.Next {
			if !retiredNodeIDs[strings.ToLower(n)] {
				nxt = append(nxt, n)
			}
		}
		nd.Next = nxt
		out = append(out, nd)
	}
	return out
}
