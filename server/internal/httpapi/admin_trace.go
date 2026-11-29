// admin_trace.go — v3.5.2 数据链路检测与定位（admin 端点组）。
//
// 需求原话口径：数据链路检测与定位——写清楚数据调用在什么节点、什么函数、哪一行
// 进行传输和调用大模型。四个端点：
//
//   - GET /api/admin/pipeline       静态链路图谱（业务→阶段→槽位→变量）× 实测调用点
//     （llm_calls.caller 按 biz×slot 聚合——runtime.Caller
//     捕获，代码挪行号自动跟）；
//   - GET /api/admin/traces         最近数据动线列表（每条 = 一次业务动作的完整步骤树）；
//   - GET /api/admin/traces/{id}    动线详情（步骤树含 code_ref/fn/耗时/判定/用量）；
//   - GET /api/admin/prompts/{slot}/preview  槽位 L3 拼装预览（注入示例变量，
//     前缀/尾部两段式 + cache 分节标记——提示词热配置的
//     "改完长什么样"闭环）；
//   - GET /api/admin/llm/errors     按槽位错误聚合（红条：live 已降级一眼可见）。
//
// 设计基准（主控/alpha14 纪律）：管理台是"第二个产品"——看链路不猜链路。
package httpapi

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"pivotpath/server/internal/llm"
)

/* ---------- 静态链路图谱（语义结构）+ 实测调用点（动态聚合） ---------- */

// pipelineStage 图谱节点（静态语义 + 实测锚点）
type pipelineStage struct {
	Biz    string   `json:"biz"`    // deepdig | interview | growth | industry | admin
	Stage  string   `json:"stage"`  // 业务阶段（中文）
	Slot   string   `json:"slot"`   // 提示词槽位
	Vars   []string `json:"vars"`   // 传入变量（数据形状）
	Note   string   `json:"note"`   // 业务语义
	Cached bool     `json:"cached"` // 是否参与前缀缓存（场内复用省成本）
}

// 静态图谱：业务 → 阶段清单（语义说明；调用点以 llm_calls.caller 实测聚合为准）
var pipelineStages = []pipelineStage{
	{Biz: "deepdig", Stage: "两火·简历深挖（主产出）", Slot: "S11",
		Vars: []string{"resume", "intent", "jd", "previous_percentile"},
		Note: "简历文本 + 意图 + JD → 实力分/简历分/候选池分位；重验同槽位（growth 复用）", Cached: false},
	{Biz: "deepdig", Stage: "两火·方向卡", Slot: "S12",
		Vars: []string{"resume", "intent", "jd"},
		Note: "三方向建议卡（方向/差距/行动尾巴）", Cached: false},
	{Biz: "interview", Stage: "面试舱·出题（缺口补题）", Slot: "S14",
		Vars: []string{"resume_text", "jd_text", "session_type", "question_count", "scene_tip", "mode"},
		Note: "题库不足时贴 JD 现场生成（live 模式核心价值）", Cached: false},
	{Biz: "interview", Stage: "面试舱·分轮评估", Slot: "S22",
		Vars: []string{"qa_pairs", "batch_size", "persona_directive", "scene_eval_tip", "direction", "resume_snapshot", "jd_snapshot"},
		Note: "简历/JD/方向/人格快照进 cache:prefix 前缀段（同场字节稳定→隐式缓存命中）；每轮只付 qa_pairs 尾部全价", Cached: true},
	{Biz: "growth", Stage: "成长飞轮·重验（S11 复用）", Slot: "S11",
		Vars: []string{"resume", "intent", "jd", "previous_percentile"},
		Note: "简历变更后重跑定位（previous_percentile 对照上次分位）", Cached: false},
	{Biz: "industry", Stage: "行业动态库·AI 摘编", Slot: "S25",
		Vars: []string{"raw_feeds", "date"},
		Note: "白名单信源抓取 → 摘编 draft → 过审 → 首页轮播（无信源不得过审）", Cached: false},
	{Biz: "admin", Stage: "试发台·槽位试发", Slot: "（任意槽位）",
		Vars: []string{"（手动传入）"},
		Note: "后台提示词调试；归因 admin——不混入业务每场成本", Cached: false},
}

// handlePipeline GET /api/admin/pipeline —— 静态图谱 × 实测调用点（按槽位聚合 caller；同一槽位可被多业务调用）
func (s *Server) handlePipeline(w http.ResponseWriter, r *http.Request) {
	// 实测调用点：最近 14 日 llm_calls 按 (slot, caller) 聚合（biz 随条目显示——同槽位可被多业务复用）
	live := map[string][]map[string]any{} // slot → [{biz, caller, calls, ...}]
	rows, err := s.Store.DB.Query(`SELECT COALESCE(biz_type,''), slot, COALESCE(caller,''), COUNT(*),
                        MAX(created_at), SUM(ok), SUM(tokens_in), SUM(tokens_out), SUM(cached_tokens), SUM(cost_yuan)
                        FROM llm_calls WHERE created_at >= datetime('now', '-14 days')
                        GROUP BY slot, biz_type, caller ORDER BY slot, COUNT(*) DESC`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var biz, slot, caller string
			var calls int
			var lastAt string
			var okSum, tin, tout, cached int
			var cost float64
			if err := rows.Scan(&biz, &slot, &caller, &calls, &lastAt, &okSum, &tin, &tout, &cached, &cost); err != nil {
				continue
			}
			live[slot] = append(live[slot], map[string]any{
				"biz": biz, "caller": caller, "calls": calls, "last_at": lastAt,
				"ok": okSum, "fail": calls - okSum,
				"tokens_in": tin, "tokens_out": tout, "cached_tokens": cached,
				"cost_yuan": round2(cost),
			})
		}
	}
	out := []map[string]any{}
	for _, st := range pipelineStages {
		out = append(out, map[string]any{
			"biz": st.Biz, "stage": st.Stage, "slot": st.Slot, "vars": st.Vars,
			"note": st.Note, "cached": st.Cached, "live_callers": live[st.Slot],
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{"pipeline": out,
		"note": "静态图谱=业务语义（槽位/变量/缓存口径）；实测调用点=llm_calls.caller（runtime.Caller 捕获，代码挪行自动跟；同槽位可被多业务调用）；点开任一动线看完整步骤树"})
}

/* ---------- 数据动线（trace） ---------- */

// handleTraces GET /api/admin/traces?limit=50 —— 最近动线列表
func (s *Server) handleTraces(w http.ResponseWriter, r *http.Request) {
	limit := atoiOr(r.URL.Query().Get("limit"), 50)
	trs := s.Traces.List(limit)
	out := []map[string]any{}
	for _, tr := range trs {
		steps := 0
		var lastErr string
		for _, st := range tr.Steps {
			steps += 1 + len(st.Children)
			if st.Error != "" && lastErr == "" {
				lastErr = st.Error
			}
		}
		out = append(out, map[string]any{
			"id": tr.ID, "kind": tr.Kind, "account": tr.Account, "biz_id": tr.BizID,
			"created_at": tr.CreatedAt, "total_ms": tr.TotalMs, "steps": steps,
			"ok": tr.OK, "error": tr.ErrorMsg, "first_step_error": lastErr,
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{"traces": out,
		"note": "每条动线=一次业务动作（深挖/面试评估/出题/重验/行业日更/试发）；详情含每步 code_ref（file:line）——数据在哪行传输/调用一眼定位"})
}

// handleTraceDetail GET /api/admin/traces/{id} —— 动线详情（完整步骤树）
func (s *Server) handleTraceDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tr, ok := s.Traces.Get(id)
	if !ok {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "动线不存在: "+id)
		return
	}
	WriteJSON(w, http.StatusOK, tr)
}

/* ---------- 提示词 L3 拼装预览（热配置闭环：改完长什么样） ---------- */

// handleSlotPreview GET /api/admin/prompts/{slot}/preview?vars=... ——
// L1 片段展开 → L2 段拼接 → 变量注入示例值 → 前缀/尾部两段式产物（只回管理员，永不下发客户端）
func (s *Server) handleSlotPreview(w http.ResponseWriter, r *http.Request) {
	slotID := strings.ToUpper(r.PathValue("slot"))
	sl := s.Cfg.Slot(slotID)
	if sl == nil {
		WriteErr(w, http.StatusNotFound, CodeNotFound, "槽位不存在: "+slotID)
		return
	}
	// 示例变量：声明变量注入【示例】占位（真实业务值以调用时 vars 为准）
	vars := map[string]string{}
	for _, v := range sl.Variables {
		vars[v] = "【示例】" + v
	}
	// 常用业务变量补真实感示例（主控 PromptPreview 同款思路）
	for k, v := range map[string]string{
		"resume":   "张三 · 5年后端 · 支付网关重构 · 转化率提升15%",
		"jd":       "资深后端工程师 · 支付方向 · 要求分布式经验",
		"intent":   "后端/支付方向",
		"qa_pairs": "问：讲一段量化结果\n答：转化率提升15%，QPS 从 800 到 2000\n",
	} {
		if _, ok := vars[k]; ok {
			vars[k] = v
		}
	}
	prefix, tail := llm.AssembleSplit(sl, s.Cfg, vars)

	// 分节标记（cache 纪律可视化：哪段进前缀哪段进尾部）
	sections := []map[string]any{}
	for i := range sl.Sections {
		sec := &sl.Sections[i]
		zone := sec.Cache
		if zone == "" {
			if len(sec.Variables) == 0 && !strings.Contains(sec.Body, "${") {
				zone = "prefix（自动：静态段）"
			} else {
				zone = "tail（自动：动态段）"
			}
		}
		sections = append(sections, map[string]any{
			"section_id": sec.SectionID, "cache": zone, "refs": sec.Refs, "variables": sec.Variables,
			"chars": len(sec.Body),
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"slot_id": slotID, "version": sl.Version, "status": sl.Status,
		"sections": sections,
		"prefix":   prefix, "tail": tail, "full": llm.Assemble(sl, s.Cfg, vars),
		"prefix_chars": len(prefix), "tail_chars": len(tail),
		"sample_vars": vars,
		"note":        "L1 片段展开→L2 段拼接→变量注入示例值后的 L3 全文；前缀=缓存命中区（场内复用，命中价约输入价 10%-20%）；产物只回管理员永不下发",
	})
}

/* ---------- LLM 错误红条（live 降级一眼可见） ---------- */

// handleLLMErrors GET /api/admin/llm/errors?days=14 —— 按槽位错误聚合
func (s *Server) handleLLMErrors(w http.ResponseWriter, r *http.Request) {
	days := atoiOr(r.URL.Query().Get("days"), 14)
	rows, err := s.Store.DB.Query(`SELECT COALESCE(biz_type,''), slot, COALESCE(provider,''), COUNT(*),
                        MAX(created_at)
                        FROM llm_calls WHERE ok=0 AND created_at >= datetime('now', ?)
                        GROUP BY biz_type, slot, provider ORDER BY COUNT(*) DESC`, fmt.Sprintf("-%d days", days))
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, err.Error())
		return
	}
	defer rows.Close()
	out := []map[string]any{}
	total := 0
	for rows.Next() {
		var biz, slot, provider string
		var n int
		var lastAt string
		if err := rows.Scan(&biz, &slot, &provider, &n, &lastAt); err != nil {
			continue
		}
		total += n
		out = append(out, map[string]any{"biz": biz, "slot": slot, "provider": provider, "fails": n, "last_at": lastAt})
	}
	WriteJSON(w, http.StatusOK, map[string]any{"errors": out, "total_fails": total, "days": days,
		"note": "红条口径（主控纪律）：失败>0 = LIVE 场次有真实报错（失败不回退），查动线与 llm_logs 定位"})
}

/* ---------- 路由注册 ---------- */

func (s *Server) routesTrace() {
	m := s.mux
	m.HandleFunc("GET /api/admin/pipeline", s.requireAdmin(s.handlePipeline))
	m.HandleFunc("GET /api/admin/traces", s.requireAdmin(s.handleTraces))
	m.HandleFunc("GET /api/admin/traces/{id}", s.requireAdmin(s.handleTraceDetail))
	m.HandleFunc("GET /api/admin/prompts/{slot}/preview", s.requireAdmin(s.handleSlotPreview))
	m.HandleFunc("GET /api/admin/llm/errors", s.requireAdmin(s.handleLLMErrors))
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}

var _ = sort.Strings // 保留 sort 引用（占位；未来扩展排序用）
