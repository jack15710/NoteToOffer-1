// asset_routes.go — v3.9.6 资产工坊：9 个回迁资产槽位（S13/S15-S21/S26）真接线。
//
// 背景：v3.6 迁回了旧版主控 9 条提示词资产，但一直停留在「可编辑/可预选模型」——
// 业务链路从未调用（工作流图里虚线灰置，即用户在配置台看到的「没接线」）。本文件补上最后一环：
//
//	统一入口  POST /api/assets/run        组装 vars → 槽位 LLM 调用 → 落 asset_runs → 回 JSON 全文
//	历史       GET  /api/assets/runs/{slot}  最近 20 条（App 内可回看）
//	目录       GET  /api/assets/slots      九宫格卡片定义（App 渲染；无需登录）
//
// 配额：server.json assets.daily_run_limit（默认 20 次/账号/日，跨槽位合计，0=不限）——
// 计成功次数（失败不扣）；llm_calls 由 Manager 自动记账（含 biz 归因与配置版本）。
// 输入防滥用：每输入项按 spec.max_chars 截断（clampRunes 中文友好）；body 全局闸仍在 wrapBodyLimit。
package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"pivotpath/server/internal/account"
)

/* ---------- 九槽位目录（与 config 工作流资产区节点一一对应） ---------- */

type assetInput struct {
	Key         string `json:"key"`         // 提示词变量名
	Label       string `json:"label"`       // App 表单标签
	Required    bool   `json:"required"`    // 必填（≥5 字）
	MaxChars    int    `json:"max_chars"`   // 截断上限（rune）
	Placeholder string `json:"placeholder"` // App 输入框占位文案
}

type assetSlotSpec struct {
	Slot   string       `json:"slot"`   // S13 / S15 … S26
	Name   string       `json:"name"`   // 卡片名
	Desc   string       `json:"desc"`   // 一句话说明
	Icon   string       `json:"icon"`   // SF Symbol（App 渲染）
	Inputs []assetInput `json:"inputs"` // 输入表单
}

var assetSlotSpecs = []assetSlotSpec{
	{Slot: "S13", Name: "简历结构化", Desc: "任意形态简历 → 机器可排版结构化 JSON（搬运不改写）", Icon: "doc.badge.gearshape",
		Inputs: []assetInput{
			{Key: "source_text", Label: "简历原文", Required: true, MaxChars: 3000, Placeholder: "粘贴任意形态的简历全文"},
			{Key: "template_structure", Label: "目标结构说明（可选）", Required: false, MaxChars: 800, Placeholder: "想套用的区块结构，留空用默认七类"},
		}},
	{Slot: "S15", Name: "简历编辑", Desc: "在结构化简历上按建议/JD 缺口收紧内容", Icon: "slider.horizontal.3",
		Inputs: []assetInput{
			{Key: "source_doc", Label: "结构化简历 JSON", Required: true, MaxChars: 3000, Placeholder: "「简历结构化」的输出 JSON，粘贴在这"},
			{Key: "advice", Label: "编辑指令（可选）", Required: false, MaxChars: 400, Placeholder: "如：把经历都改成成果句"},
			{Key: "jd", Label: "目标 JD（可选）", Required: false, MaxChars: 500, Placeholder: "按这个 JD 收紧"},
			{Key: "gaps", Label: "缺口清单（可选）", Required: false, MaxChars: 400, Placeholder: "深挖给出的差距条目"},
		}},
	{Slot: "S16", Name: "简历诊断", Desc: "30 秒打分：总分/五维子分/问题清单（逐字证据）", Icon: "stethoscope",
		Inputs: []assetInput{
			{Key: "resume_text", Label: "简历原文", Required: true, MaxChars: 3000, Placeholder: "粘贴简历全文"},
		}},
	{Slot: "S17", Name: "押题二十", Desc: "冲着简历字面出 20 道：含回答思路与原文引文锚点", Icon: "list.number",
		Inputs: []assetInput{
			{Key: "resume_text", Label: "简历原文", Required: true, MaxChars: 3000, Placeholder: "粘贴简历全文"},
			{Key: "jd_text", Label: "目标 JD（可选）", Required: false, MaxChars: 500, Placeholder: "有 JD 就按 JD 出场景题"},
		}},
	{Slot: "S18", Name: "JD 关键词", Desc: "JD → 10-20 个可核查关键词带权重", Icon: "key.fill",
		Inputs: []assetInput{
			{Key: "jd_text", Label: "目标 JD", Required: true, MaxChars: 500, Placeholder: "粘贴岗位 JD 全文"},
		}},
	{Slot: "S19", Name: "速记卡", Desc: "面试前 24 小时：3 条 pitch + 5 组数字口径 + 3 个弱点应答", Icon: "rectangle.stack.fill",
		Inputs: []assetInput{
			{Key: "resume_text", Label: "简历原文", Required: true, MaxChars: 3000, Placeholder: "粘贴简历全文"},
			{Key: "predict_questions", Label: "押题清单（可选）", Required: false, MaxChars: 800, Placeholder: "「押题二十」的题面列表，弱点应答更准"},
		}},
	{Slot: "S20", Name: "英文简历", Desc: "中文简历字段级英文重写（动词前置/量化/去国内字段）", Icon: "globe.asia.australia.fill",
		Inputs: []assetInput{
			{Key: "resume_text", Label: "中文简历原文", Required: true, MaxChars: 3000, Placeholder: "粘贴中文简历全文"},
		}},
	{Slot: "S21", Name: "打招呼", Desc: "BOSS 直聘开聊三版：应届 / 社招 / 转行", Icon: "bubble.left.and.bubble.right.fill",
		Inputs: []assetInput{
			{Key: "resume_text", Label: "简历原文", Required: true, MaxChars: 3000, Placeholder: "粘贴简历全文（事实只能来自这里）"},
			{Key: "jd_text", Label: "目标 JD", Required: true, MaxChars: 500, Placeholder: "粘贴岗位 JD（招呼语要呼应它）"},
			{Key: "company", Label: "公司名（可选）", Required: false, MaxChars: 60, Placeholder: "如：字节跳动"},
			{Key: "position", Label: "岗位名（可选）", Required: false, MaxChars: 60, Placeholder: "如：数据分析师"},
		}},
	{Slot: "S26", Name: "投递去向", Desc: "18-22 家真实存在目标单位清单（跨城市/渠道/节奏）", Icon: "paperplane.fill",
		Inputs: []assetInput{
			{Key: "direction_json", Label: "所选方向卡 JSON", Required: true, MaxChars: 800, Placeholder: "深挖方向卡的 JSON（标题+why 即可）"},
			{Key: "user_materials", Label: "个人素材", Required: true, MaxChars: 1000, Placeholder: "城市/学历/年限/核心技能等真实背景"},
		}},
}

func findAssetSlot(slot string) *assetSlotSpec {
	for i := range assetSlotSpecs {
		if assetSlotSpecs[i].Slot == strings.ToUpper(strings.TrimSpace(slot)) {
			return &assetSlotSpecs[i]
		}
	}
	return nil
}

/* ---------- 路由 ---------- */

func (s *Server) routesAssets() {
	m := s.mux
	// v9.15.2：资产工坊下线（ADMIN-CONSOLE-FINAL-REQUIREMENT §2）——入口/接口一律 410。
	// 评审资产与报告内证据保留，不删历史数据。
	gone := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusGone)
		_, _ = w.Write([]byte(`{"ok":false,"error":{"code":"ASSET_STUDIO_RETIRED","message":"资产工坊已下线（v9.15.2）；评审资产在深挖报告内保留"}}`))
	}
	m.HandleFunc("GET /api/assets/slots", gone)
	m.HandleFunc("POST /api/assets/run", gone)
	m.HandleFunc("GET /api/assets/runs/{slot}", gone)
	m.HandleFunc("GET /api/assets/{rest...}", gone)
}

// handleAssetSlots 目录（公开；App 渲染九宫格 + 顶部配额提示）。
func (s *Server) handleAssetSlots(w http.ResponseWriter, r *http.Request) {
	s.Cfg.MaybeReload()
	limit := s.Cfg.Server().Assets.DailyRunLimit
	WriteJSON(w, http.StatusOK, map[string]any{
		"slots":       assetSlotSpecs,
		"daily_limit": limit,                   // 0=不限
		"daily_used":  s.assetRunsToday(r, ""), // 仅登录后才有意义；匿名返回 0
	})
}

// handleAssetRun 统一运行入口：spec 校验 → 截断组装 vars → 槽位调用 → 落库 → 回全文。
func (s *Server) handleAssetRun(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	s.Cfg.MaybeReload()
	var req struct {
		Slot   string            `json:"slot"`
		Inputs map[string]string `json:"inputs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	spec := findAssetSlot(req.Slot)
	if spec == nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "资产槽位不存在（S13/S15-S21/S26 九选一）")
		return
	}
	// 配额：当日成功次数（失败不扣）
	if limit := s.Cfg.Server().Assets.DailyRunLimit; limit > 0 {
		if used := s.assetRunsToday(r, acc.ID); used >= limit {
			WriteErr(w, http.StatusTooManyRequests, CodeQuotaExceeded,
				"今日资产工坊 "+strconv.Itoa(limit)+" 次已用完（跨槽位合计），明天再来")
			return
		}
	}
	// 组装 vars：必填校验（≥5 字）+ 按 spec 截断
	vars := map[string]string{}
	if req.Inputs != nil {
		for _, in := range spec.Inputs {
			v := strings.TrimSpace(req.Inputs[in.Key])
			if in.Required && utf8.RuneCountInString(v) < 5 {
				WriteErr(w, http.StatusBadRequest, CodeBadRequest, "「"+in.Label+"」不能少于 5 个字")
				return
			}
			vars[in.Key] = clampRunes(v, in.MaxChars)
		}
	} else {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 inputs")
		return
	}
	var out map[string]any
	if err := s.LLM.CompleteJSON(r.Context(), acc.ID, spec.Slot, vars, &out); err != nil {
		_ = s.insertAssetRun(acc.ID, spec.Slot, vars, nil, false, err.Error()) // 失败也留审计
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "资产生成失败："+err.Error())
		return
	}
	id, _ := newAssetRunID()
	if err := s.insertAssetRun(acc.ID, spec.Slot, vars, out, true, ""); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "结果保存失败："+err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":          id,
		"slot":        spec.Slot,
		"name":        spec.Name,
		"output":      out,
		"daily_used":  s.assetRunsToday(r, acc.ID),
		"daily_limit": s.Cfg.Server().Assets.DailyRunLimit,
	})
}

// handleAssetRuns 某槽位最近 20 条成功记录（App 历史列表）。
func (s *Server) handleAssetRuns(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	slot := strings.ToUpper(strings.TrimSpace(r.PathValue("slot")))
	if slot == "" || findAssetSlot(slot) == nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "槽位不合法")
		return
	}
	rows, err := s.Store.DB.Query(`SELECT id, output_json, created_at FROM asset_runs
                WHERE account_id=? AND slot=? AND ok=1 ORDER BY created_at DESC LIMIT 20`, acc.ID, slot)
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "读取历史失败")
		return
	}
	defer rows.Close()
	type run struct {
		ID        string          `json:"id"`
		Slot      string          `json:"slot"`
		Output    json.RawMessage `json:"output"`
		CreatedAt string          `json:"created_at"`
	}
	list := []run{}
	for rows.Next() {
		var one run
		var out string
		if err := rows.Scan(&one.ID, &out, &one.CreatedAt); err != nil {
			continue
		}
		one.Slot = slot
		one.Output = json.RawMessage(out)
		list = append(list, one)
	}
	WriteJSON(w, http.StatusOK, map[string]any{"runs": list})
}

/* ---------- 内部 ---------- */

// assetRunsToday 当日成功运行数（accID 空 = 0；UTC 日界，MVP 口径）
func (s *Server) assetRunsToday(r *http.Request, accID string) int {
	if accID == "" {
		return 0
	}
	var n int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM asset_runs
                WHERE account_id=? AND ok=1 AND substr(created_at,1,10)=substr(datetime('now'),1,10)`, accID).Scan(&n)
	return n
}

func (s *Server) insertAssetRun(accID, slot string, vars map[string]string, out map[string]any, ok bool, errMsg string) error {
	id, err := newAssetRunID()
	if err != nil {
		return err
	}
	inJSON, _ := json.Marshal(vars)
	outJSON := "{}"
	if out != nil {
		if b, err := json.Marshal(out); err == nil {
			outJSON = string(b)
		}
	}
	_, err = s.Store.DB.Exec(`INSERT INTO asset_runs(id,account_id,slot,inputs_json,output_json,ok,error,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		id, accID, slot, string(inJSON), outJSON, boolInt(ok), errMsg, time.Now().UTC().Format(time.RFC3339))
	return err
}

func newAssetRunID() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "arun_" + hex.EncodeToString(b), nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
