// admin 路由组：配置热更（cfg）+ 提示词槽位（prm）+ 审计。
// 鉴权：Bearer admin token（首启自动生成 data/admin-token.txt，0600；环境变量 PIVOTPATH_ADMIN_TOKEN 可覆盖）。
// 写入管线（继承 alpha14 四步纪律）：结构预检 → 原子写（tmp+rename）→ 热重载 → 严校验 → 失败回滚。
// 两区制红线：public.json 只允许 schema_version/flow/copy 三个顶层键（下发区禁含驻留区键）。
package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pivotpath/server/internal/asr"
	"pivotpath/server/internal/config"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/tts"
)

func (s *Server) routesAdmin() {
	m := s.mux
	m.HandleFunc("GET /api/admin/config/server", s.requireAdmin(s.handleAdminGetServer))
	m.HandleFunc("PUT /api/admin/config/server", s.requireAdmin(s.handleAdminPutServer))
	m.HandleFunc("GET /api/admin/config/public", s.requireAdmin(s.handleAdminGetPublic))
	m.HandleFunc("PUT /api/admin/config/public", s.requireAdmin(s.handleAdminPutPublic))
	m.HandleFunc("POST /api/admin/config/versions", s.requireAdmin(s.handleConfigVersionSnapshot))
	m.HandleFunc("GET /api/admin/config/versions", s.requireAdmin(s.handleConfigVersionList))
	m.HandleFunc("POST /api/admin/config/versions/{id}/activate", s.requireAdmin(s.handleConfigVersionActivate))
	m.HandleFunc("DELETE /api/admin/config/versions/{id}", s.requireAdmin(s.handleConfigVersionDelete)) // v3.9：配置记录可删除
	m.HandleFunc("GET /api/admin/models", s.requireAdmin(s.handleModelList))                            // v3.9：模型库
	m.HandleFunc("POST /api/admin/models", s.requireAdmin(s.handleModelCreate))
	m.HandleFunc("PUT /api/admin/models/{id}", s.requireAdmin(s.handleModelUpdate))
	m.HandleFunc("DELETE /api/admin/models/{id}", s.requireAdmin(s.handleModelDelete))
	m.HandleFunc("GET /api/admin/workflow", s.requireAdmin(s.handleWorkflowGet)) // v3.9：工作流编排
	m.HandleFunc("GET /api/admin/llm/ping", s.requireAdmin(s.handleLLMPing)) // r133：出网/供应商连通性自检
	m.HandleFunc("PUT /api/admin/workflow", s.requireAdmin(s.handleWorkflowPut))
	m.HandleFunc("GET /api/admin/prompts", s.requireAdmin(s.handleAdminListPrompts))
	m.HandleFunc("GET /api/admin/prompts/{slot}", s.requireAdmin(s.handleAdminGetSlot))
	m.HandleFunc("PUT /api/admin/prompts/{slot}", s.requireAdmin(s.handleAdminPutSlot))
	m.HandleFunc("GET /api/admin/audit", s.requireAdmin(s.handleAdminAudit))
	s.routesAdminSKUs()    // r20：统一 SKU 目录 API（catalog.skus）
	s.routesAdminSKUPage() // r20：SKU 页表单动作（编辑价格/grants/active/排序/新建/复制/停用）
	s.routesTrace()        // v3.5.2：数据链路检测与定位（图谱/动线/提示词L3预览/错误红条）
	s.routesOps()
	s.routesIndustryAdmin()
}

// base64Decode/base64Encode admin 试发端点工具
func base64Decode(s string) ([]byte, error) { return base64.StdEncoding.DecodeString(s) }
func base64Encode(b []byte) string          { return base64.StdEncoding.EncodeToString(b) }

// DigLLM 供 llm/test 端点复用的 Manager 句柄（经由 Dig 服务持有）
func (s *Server) DigLLM() *llm.Manager { return s.Dig.LLM }

// requireAdmin admin 鉴权中间件
func (s *Server) requireAdmin(next func(w http.ResponseWriter, r *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := bearerToken(r)
		if tok == "" || !constantTimeEqStr(tok, s.AdminToken) {
			WriteErr(w, http.StatusUnauthorized, CodeAdminDenied, "admin 鉴权失败")
			return
		}
		next(w, r)
	}
}

func constantTimeEqStr(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := range a {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

/* ---------- handlers ---------- */

func (s *Server) handleAdminGetServer(w http.ResponseWriter, r *http.Request) {
	s.Cfg.MaybeReload()
	WriteJSON(w, http.StatusOK, json.RawMessage(s.Cfg.ServerRaw()))
}

func (s *Server) handleAdminPutServer(w http.ResponseWriter, r *http.Request) {
	body, ok := readBodyConfig(w, r)
	if !ok {
		return
	}
	// 预检 1：合法 JSON
	var probe map[string]any
	if err := json.Unmarshal(body, &probe); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "不是合法 JSON: "+err.Error())
		return
	}
	// 预检 2：schema_version 必须保留且为 server_v3
	if sv, _ := probe["schema_version"].(string); sv != "server_v3" {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "schema_version 必须为 server_v3")
		return
	}
	// 预检 3：关键字段健全性（model/quotas 至少存在）
	if _, ok := probe["model"]; !ok {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "缺少 model 节")
		return
	}
	before := s.Cfg.ServerRaw()
	if err := s.atomicConfigWrite(w, r, "server.json", body, "config_write", string(before), string(body)); err != nil {
		return // 已写响应
	}
	// v3.5.1：保存成功即形成一条配置记录（需求：选定方案后在下面形成一条配置记录）。
	// ?label=方案名 → 具名方案；缺省自动存档（滚动留 100 条，具名永不自动删）。
	var verID int64
	label := strings.TrimSpace(r.URL.Query().Get("label"))
	if label != "" {
		verID, _, _ = s.CfgVer.Snapshot(label, "后台保存时具名", false)
	} else {
		verID, _, _ = s.CfgVer.Snapshot("", "后台保存自动存档", true)
	}
	WriteJSON(w, http.StatusOK, map[string]any{"written": "server.json", "reloaded": true, "version_id": verID})
}

func (s *Server) handleAdminGetPublic(w http.ResponseWriter, r *http.Request) {
	s.Cfg.MaybeReload()
	WriteJSON(w, http.StatusOK, json.RawMessage(s.Cfg.PublicRaw()))
}

func (s *Server) handleAdminPutPublic(w http.ResponseWriter, r *http.Request) {
	body, ok := readBodyConfig(w, r)
	if !ok {
		return
	}
	// 两区制红线：只允许 schema_version/flow/copy
	var probe map[string]any
	if err := json.Unmarshal(body, &probe); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "不是合法 JSON: "+err.Error())
		return
	}
	for k := range probe {
		switch k {
		case "schema_version", "flow", "copy":
		default:
			WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "下发区红线：禁止顶层键 "+k+"（驻留区键永不下发）")
			return
		}
	}
	if _, ok := probe["flow"]; !ok {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "缺少 flow 节")
		return
	}
	before := s.Cfg.PublicRaw()
	if err := s.atomicConfigWrite(w, r, "public.json", body, "config_write", string(before), string(body)); err != nil {
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"written": "public.json", "reloaded": true, "etag": s.Cfg.ETag()})
}

func (s *Server) handleAdminListPrompts(w http.ResponseWriter, r *http.Request) {
	s.Cfg.MaybeReload()
	slots := s.Cfg.Slots()
	list := make([]map[string]any, 0, len(slots))
	for id, sl := range slots {
		list = append(list, map[string]any{
			"slot_id": id, "version": sl.Version, "status": sl.Status,
			"sections": len(sl.Sections),
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{"slots": list, "fragments": s.Cfg.Fragments()})
}

func (s *Server) handleAdminGetSlot(w http.ResponseWriter, r *http.Request) {
	slot := r.PathValue("slot")
	s.Cfg.MaybeReload()
	raw, ok := s.Cfg.SlotRaw(slot)
	if !ok {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "槽位不存在: "+slot)
		return
	}
	WriteJSON(w, http.StatusOK, json.RawMessage(raw))
}

func (s *Server) handleAdminPutSlot(w http.ResponseWriter, r *http.Request) {
	slot := r.PathValue("slot")
	body, ok := readBodyConfig(w, r)
	if !ok {
		return
	}
	var probe struct {
		SlotID string `json:"slot_id"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "不是合法 JSON: "+err.Error())
		return
	}
	if probe.SlotID == "" || probe.SlotID != slot {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "slot_id 与路径不一致（必须 "+slot+"）")
		return
	}
	before, _ := s.Cfg.SlotRaw(slot)
	fname := "prompts/" + strings.ToLower(slot) + ".json"
	if err := s.atomicConfigWrite(w, r, fname, body, "slot_write", string(before), string(body)); err != nil {
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"written": fname, "reloaded": true})
}

func (s *Server) handleAdminAudit(w http.ResponseWriter, r *http.Request) {
	rows, err := s.Store.DB.Query(`SELECT id, admin_id, action, target, before_json, after_json, created_at
                FROM admin_audit ORDER BY id DESC LIMIT 100`)
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "审计查询失败")
		return
	}
	defer rows.Close()
	list := []map[string]any{}
	for rows.Next() {
		var id int
		var adminID, action, target, before, after, created string
		_ = rows.Scan(&id, &adminID, &action, &target, &before, &after, &created)
		list = append(list, map[string]any{
			"id": id, "admin_id": adminID, "action": action, "target": target,
			"before": trunc(before, s.Cfg.Server().Trace.MaxChars),
			"after":  trunc(after, s.Cfg.Server().Trace.MaxChars),
			"at":     created,
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{"entries": list})
}

/* ---------- 原子写入四步管线 ---------- */

// atomicConfigWrite 预检通过后执行：原子写 → 热重载 → 严校验 → 失败回滚 + 全程审计。
// 失败时已写好错误响应并返回非 nil error（调用方直接 return）。
func (s *Server) atomicConfigWrite(w http.ResponseWriter, r *http.Request, relPath string, body []byte, action, before, after string) error {
	full := filepath.Join(s.Cfg.Dir(), relPath)
	// 第 1 步：原子写（tmp + rename；同目录保证 rename 原子性）
	tmp := full + ".tmp"
	if err := os.WriteFile(tmp, append(normalizeJSON(body), '\n'), 0o644); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "写入失败: "+err.Error())
		return errWriteFailed
	}
	if err := os.Rename(tmp, full); err != nil {
		_ = os.Remove(tmp)
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "替换失败: "+err.Error())
		return errWriteFailed
	}
	// 第 2 步：热重载
	s.Cfg.ForceReload()
	// 第 3 步：严校验（reload 失败时 Manager 静默保留旧配置，这里必须显式发现）
	if loadErr := s.Cfg.LastLoadError(); loadErr != nil {
		// 第 4 步：回滚（恢复 before 内容并重载）
		_ = os.WriteFile(full, []byte(before), 0o644)
		s.Cfg.ForceReload()
		s.audit(r, action+"_rollback", relPath, before, "RELOAD FAILED: "+loadErr.Error())
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "重载校验失败，已回滚: "+loadErr.Error())
		return errWriteFailed
	}
	// 第 5 步：ETag 变化确认（public 写入后客户端应拉到新值）
	s.audit(r, action, relPath, before, after)
	return nil
}

var errWriteFailed = fmt.Errorf("write failed")

func (s *Server) audit(r *http.Request, action, target, before, after string) {
	_, _ = s.Store.DB.Exec(`INSERT INTO admin_audit(admin_id, action, target, before_json, after_json, created_at) VALUES(?,?,?,?,?,?)`,
		"admin", action, target, trunc(before, 4000), trunc(after, 4000), time.Now().UTC().Format(time.RFC3339))
}

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	dec := json.NewDecoder(r.Body)
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return nil, false
	}
	return raw, true
}

// readBodyConfig admin 配置写入口专用：坏 JSON 统一 CONFIG_INVALID（区别于普通请求的 BAD_REQUEST）
func readBodyConfig(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	dec := json.NewDecoder(r.Body)
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "不是合法 JSON: "+err.Error())
		return nil, false
	}
	return raw, true
}

func normalizeJSON(b []byte) []byte {
	var out bytes.Buffer
	if err := json.Indent(&out, b, "", "  "); err == nil {
		return out.Bytes()
	}
	return b
}

func trunc(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

/* ---------- v3.5.1 配置版本中心（快照 / 列表+每场成本 / 一键启用） ---------- */

// handleConfigVersionSnapshot POST /api/admin/config/versions {label, note}
// 把当前生效配置具名快照成一条“方案”记录（需求：选定方案后形成配置记录，随时可启用）
func (s *Server) handleConfigVersionSnapshot(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label string `json:"label"`
		Note  string `json:"note"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if strings.TrimSpace(req.Label) == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "需要 label（方案名）")
		return
	}
	id, raw, err := s.CfgVer.Snapshot(req.Label, req.Note, false)
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "快照失败: "+err.Error())
		return
	}
	s.audit(r, "config_version_snapshot", fmt.Sprintf("v%d:%s", id, req.Label), "", trunc(raw, 4000))
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "version_id": id, "label": req.Label})
}

// handleConfigVersionList GET /api/admin/config/versions?limit=50
// 版本列表 + 每场成本（实测：按版本×业务聚合；测算：该版本路由×价目表立即算）
func (s *Server) handleConfigVersionList(w http.ResponseWriter, r *http.Request) {
	limit := atoiOr(r.URL.Query().Get("limit"), 50)
	versions := s.CfgVer.List(limit)
	costs := s.Ops.CostByVersions()
	out := []map[string]any{}
	for _, v := range versions {
		item := map[string]any{
			"id": v.ID, "label": v.Label, "note": v.Note, "auto": v.Auto,
			"active": v.Active, "created_at": v.CreatedAt, "activated_at": v.ActivatedAt,
			"cost": costs[v.ID],
		}
		// 测算：该版本快照的工作流路由×价目表 → 面试/深挖/冲刺包每场成本（选定即可见，不等跑量）
		if raw, ok := s.CfgVer.ConfigJSON(v.ID); ok {
			var sc config.ServerConfig
			if err := json.Unmarshal([]byte(raw), &sc); err == nil {
				item["estimate"] = llm.CostEstimate(sc)
			}
		}
		out = append(out, item)
	}
	WriteJSON(w, http.StatusOK, map[string]any{"versions": out,
		"note": "实测=按版本×业务聚合账本（llm_calls/asr_calls/tts_calls 的 config_version+biz 归因）；测算=该版本路由×价目表立即算；成本口径：元"})
}

// handleConfigVersionActivate POST /api/admin/config/versions/{id}/activate
// 一键启用历史版本（原子写回→热重载→严校验→失败回滚；需求：随时直接使用历史版本）
func (s *Server) handleConfigVersionActivate(w http.ResponseWriter, r *http.Request) {
	id := atoiOr(r.PathValue("id"), 0)
	if id <= 0 {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺版本 id")
		return
	}
	before := s.Cfg.ServerRaw()
	raw, err := s.CfgVer.Activate(int64(id))
	if err != nil {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, err.Error())
		return
	}
	s.audit(r, "config_version_activate", fmt.Sprintf("v%d", id), trunc(string(before), 4000), trunc(raw, 4000))
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "version_id": id, "reloaded": true})
}

/* ---------- v3.5 运营分析 + 供应商网关端点 ---------- */

func (s *Server) routesOps() {
	m := s.mux
	m.HandleFunc("GET /api/admin/ops/overview", s.requireAdmin(s.handleOpsOverview))
	m.HandleFunc("GET /api/admin/ops/llm", s.requireAdmin(s.handleOpsLLM))
	m.HandleFunc("GET /api/admin/ops/voice", s.requireAdmin(s.handleOpsVoice))
	m.HandleFunc("GET /api/admin/ops/funnel", s.requireAdmin(s.handleOpsFunnel))
	m.HandleFunc("GET /api/admin/ops/cost", s.requireAdmin(s.handleOpsCost))
	m.HandleFunc("GET /api/admin/llm/capabilities", s.requireAdmin(s.handleLLMCapabilities))
	m.HandleFunc("POST /api/admin/llm/test", s.requireAdmin(s.handleLLMTest))
	m.HandleFunc("POST /api/admin/llm/probe", s.requireAdmin(s.handleLLMProbe)) // v3.9.11 连通性试发（hello 直达，永不回退）
	m.HandleFunc("POST /api/admin/llm/cost-estimate", s.requireAdmin(s.handleLLMCostEstimate))
	m.HandleFunc("POST /api/admin/asr/test", s.requireAdmin(s.handleASRTest))
	m.HandleFunc("POST /api/admin/tts/test", s.requireAdmin(s.handleTTSTest))
	m.HandleFunc("GET /api/admin/interview/sprint-seats/{account}", s.requireAdmin(s.handleSprintSeats))
}

func (s *Server) handleOpsOverview(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, s.Ops.Overview())
}

func (s *Server) handleOpsLLM(w http.ResponseWriter, r *http.Request) {
	days := atoiOr(r.URL.Query().Get("days"), 14)
	WriteJSON(w, http.StatusOK, s.Ops.LLMDashboard(days))
}

func (s *Server) handleOpsVoice(w http.ResponseWriter, r *http.Request) {
	days := atoiOr(r.URL.Query().Get("days"), 14)
	WriteJSON(w, http.StatusOK, s.Ops.VoiceDashboard(days))
}

func (s *Server) handleOpsFunnel(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, s.Ops.Funnel())
}

// handleOpsCost GET /api/admin/ops/cost —— 按配置版本×业务的每场成本（实测账本）
func (s *Server) handleOpsCost(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"by_version": s.Ops.CostByVersions(),
		"active_version": s.CfgVer.Stamp(),
		"note":           "归因锚点：llm_calls/asr_calls/tts_calls 的 config_version + biz_type + biz_id；每场=场次去重 biz_id"})
}

// handleLLMCostEstimate POST /api/admin/llm/cost-estimate {config?}
// 每场成本测算器：body 带 config（编辑区草稿 server.json）→ 按草稿算；缺省按当前生效配置算。
// 切换方案前就能比价（需求：选定方案即可见每场成本）。
func (s *Server) handleLLMCostEstimate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Config json.RawMessage `json:"config"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	sc := s.Cfg.Server()
	if len(req.Config) > 0 {
		var draft config.ServerConfig
		if err := json.Unmarshal(req.Config, &draft); err != nil {
			WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "config 不是合法 server.json: "+err.Error())
			return
		}
		sc = &draft
	}
	WriteJSON(w, http.StatusOK, llm.CostEstimate(*sc))
}

// handleLLMCapabilities 供应商能力矩阵（缓存模式/协议/接入状态；纪要 §6.2 口径）
func (s *Server) handleLLMCapabilities(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"capabilities": llm.Capabilities})
}

// handleLLMTest POST /api/admin/llm/test {slot, vars} —— 槽位试发（后台提示词调试；
// 走完整 Manager 链路：装配/路由/记账；归因 admin——不混入业务每场成本）。
// v3.9.13：失败不回退——密钥对不对必须看到真实结果（静默回退=伪装成功，v3.9.10 事故）。
func (s *Server) handleLLMTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Slot string            `json:"slot"`
		Vars map[string]string `json:"vars"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Slot == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "需要 slot（可选 vars）")
		return
	}
	var out any
	ctx := llm.WithBiz(r.Context(), llm.Biz{Type: "admin"})
	if cerr := s.DigLLM().CompleteJSON(ctx, "", req.Slot, req.Vars, &out); cerr != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, cerr.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
}

// handleLLMProbe POST /api/admin/llm/probe {text, entry_id?} —— 连通性试发（hello 直达）。
// 「我配的 key 到底通不通」一步验证：text 直发当前路由（默认=LLM 全局默认条目），
// 不槽位装配、不修复二发、永不回退；响应带路由（供应商/模型/接入点/密钥来源）与真实回复。
func (s *Server) handleLLMProbe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text    string `json:"text"`
		EntryID string `json:"entry_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不合法（可选 text / entry_id）")
		return
	}
	res, perr := s.DigLLM().Probe(r.Context(), req.EntryID, req.Text)
	if perr != nil {
		// 信封纪律：失败必须 {"ok":false,...} 顶层信封（WriteJSON 会再包一层 ok:true——禁止）。
		// 路由摘要拼进 message：前端 toast 之外能看到「走的哪条路 + 密钥来源」定位线索。
		msg := perr.Error()
		if res != nil {
			msg += "｜路由: " + res.Provider + "/" + orStrSup(res.Model) +
				"｜密钥来源: " + res.KeySource +
				"｜接入点: " + orStrSup(res.BaseURL)
		}
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, msg)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"probe": res})
}

// handleASRTest POST /api/admin/asr/test {audio_b64, mime, entry_id?} —— ASR 试转写
// v3.9.11：条目感知——entry_id 指定条目，缺省按工作流 iv_asr 绑定（未绑定走全局 asr.supplier）；
// 条目级 key/region 优先（key 粒度=模型）。
func (s *Server) handleASRTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AudioB64 string `json:"audio_b64"`
		Mime     string `json:"mime"`
		EntryID  string `json:"entry_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.AudioB64 == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "需要 audio_b64")
		return
	}
	audio, derr := base64Decode(req.AudioB64)
	if derr != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "audio_b64 解码失败")
		return
	}
	sup, entry := "", (*config.ModelEntry)(nil)
	if req.EntryID != "" {
		e, ok := s.Cfg.EntryByID(req.EntryID)
		if !ok {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "条目 "+req.EntryID+" 不存在")
			return
		}
		if e.Kind != "asr" {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "条目 "+req.EntryID+" 不是 asr 类型")
			return
		}
		sup, entry = e.Provider, &e
	} else if e, ok := s.Cfg.ResolveNodeModel("iv_asr"); ok && e.Provider != "client_side" {
		sup, entry = e.Provider, &e // 工作流绑定优先（与业务同路由）
	}
	resp, terr := s.ASRSvc.TranscribeVia(r.Context(), sup, entry, asr.TranscribeReq{Audio: audio, Mime: req.Mime, Stage: "admin_test"})
	if terr != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, terr.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "text": resp.Text,
		"supplier": s.ASRSvc.Supplier(), "latency_ms": resp.LatencyMs, "audio_ms": resp.AudioMs, "cost_yuan": resp.CostYuan,
		"via_supplier": orStrSup(sup), "via_entry": entryIDOf(entry)})
}

func orStrSup(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func entryIDOf(e *config.ModelEntry) string {
	if e == nil {
		return ""
	}
	return e.ID
}

// handleTTSTest POST /api/admin/tts/test {text, voice, entry_id?} —— TTS 试合成（返回 base64 + 计量）
// v3.9.11：条目感知（同 ASR：entry_id → iv_tts 绑定 → 全局 tts.supplier）；条目级 key 优先。
func (s *Server) handleTTSTest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text    string `json:"text"`
		Voice   string `json:"voice"`
		EntryID string `json:"entry_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Text == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "需要 text")
		return
	}
	sup, entry := "", (*config.ModelEntry)(nil)
	if req.EntryID != "" {
		e, ok := s.Cfg.EntryByID(req.EntryID)
		if !ok {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "条目 "+req.EntryID+" 不存在")
			return
		}
		if e.Kind != "tts" {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "条目 "+req.EntryID+" 不是 tts 类型")
			return
		}
		sup, entry = e.Provider, &e
	} else if e, ok := s.Cfg.ResolveNodeModel("iv_tts"); ok && e.Provider != "client_side" {
		sup, entry = e.Provider, &e
	}
	resp, terr := s.TTSSvc.SynthesizeVia(r.Context(), sup, entry, tts.SynthReq{Text: req.Text, Voice: req.Voice, Stage: "admin_test"})
	if terr != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, terr.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "audio_b64": base64Encode(resp.Audio),
		"mime": resp.Mime, "supplier": s.TTSSvc.Supplier(), "latency_ms": resp.LatencyMs, "cost_yuan": resp.CostYuan,
		"via_supplier": orStrSup(sup), "via_entry": entryIDOf(entry)})
}

// handleSprintSeats GET /api/admin/interview/sprint-seats/{account} —— 冲刺包座位视图
func (s *Server) handleSprintSeats(w http.ResponseWriter, r *http.Request) {
	acc := r.PathValue("account")
	if acc == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺 account")
		return
	}
	WriteJSON(w, http.StatusOK, s.IV.SprintSeats(acc))
}

func atoiOr(v string, def int) int {
	n := 0
	for _, c := range v {
		if c < '0' || c > '9' {
			return def
		}
		n = n*10 + int(c-'0')
	}
	if n > 0 {
		return n
	}
	return def
}
