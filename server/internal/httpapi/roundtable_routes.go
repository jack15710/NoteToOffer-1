// roundtable_routes.go — v4.0 圆桌评审路由组（§5.4 端点清单）。
// GET  /api/deepdig/roundtable            直播事件流（?cursor=）+ 座位状态 + finished 标志
// GET  /api/deepdig/roundtable/minutes    会议纪要结构
// GET  /api/deepdig/roundtable/role-intro 五角色档案卡（§3.1 静态内容，服务端下发便于热更）
// POST /api/deepdig/roundtable/polish     润色任务（S31，body {scope:[section_ids]}）pro
// GET  /api/deepdig/roundtable/polish     润色任务状态/结果（?task_id=）
// POST /api/deepdig/roundtable/direction  方向重评任务（S32，body {direction_title}）pro
// GET  /api/deepdig/roundtable/direction  方向重评状态/结果（?direction_title= / ?task_id=）
// POST /api/analytics/batch               埋点批量上报（失败静默丢弃，永不阻塞主流程）
package httpapi

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/roundtable"
	"pivotpath/server/internal/score"
)

func (s *Server) routesRoundtable() {
	m := s.mux
	m.HandleFunc("GET /api/deepdig/roundtable", s.requireAuthOrDevice(s.handleRTLive))
	m.HandleFunc("GET /api/deepdig/roundtable/minutes", s.requireAuthOrDevice(s.handleRTMinutes))
	m.HandleFunc("GET /api/deepdig/roundtable/role-intro", s.requireAuthOrDevice(s.handleRTRoleIntro))
	m.HandleFunc("POST /api/deepdig/roundtable/polish", s.requireAuthOrDevice(s.handleRTPolishStart))
	m.HandleFunc("GET /api/deepdig/roundtable/polish", s.requireAuthOrDevice(s.handleRTPolishGet))
	m.HandleFunc("POST /api/deepdig/roundtable/direction", s.requireAuthOrDevice(s.handleRTDirectionStart))
	m.HandleFunc("GET /api/deepdig/roundtable/direction", s.requireAuthOrDevice(s.handleRTDirectionGet))
	m.HandleFunc("POST /api/analytics/batch", s.requireAuthOrDevice(s.handleAnalyticsBatch))
	// v4.0 §5.7：解锁重评 job 状态（纪要页常驻重试卡轮询；?task_id= 或最新）
	m.HandleFunc("GET /api/deepdig/roundtable/rereview", s.requireAuthOrDevice(s.handleRTRereviewGet))
}

// rtDigID 当前账号最新深挖单（任意 state——直播/纪要/任务都挂在最新单上；
// 进行中单的终态检查由各视图自带：LiveView 按 ROUNDTABLE_NOT_READY/finished 表达）
func (s *Server) rtDigID(acc *account.Account) (string, error) {
	return s.Dig.LatestDigIDAnyState(acc.ID)
}

func (s *Server) handleRTLive(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	s.Cfg.MaybeReload() // v4.2 F9：rt_live_enabled 灰度热更（与 paywall/config 同模式）
	cursor := 0
	if c := r.URL.Query().Get("cursor"); c != "" {
		if v, err := strconv.Atoi(c); err == nil && v >= 0 {
			cursor = v
		}
	}
	digID, derr := s.rtDigID(acc)
	if derr != nil {
		writeDigErr(w, derr)
		return
	}
	v, err := s.Roundtable.LiveView(acc.ID, digID, s.tier(acc.ID), cursor)
	if err != nil {
		writeRoundtableErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleRTMinutes(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	s.Cfg.MaybeReload() // v4.2 F9：rt_live_enabled 灰度热更（与 paywall/config 同模式）
	digID, derr := s.rtDigID(acc)
	if derr != nil {
		writeDigErr(w, derr)
		return
	}
	v, err := s.Roundtable.MinutesView(acc.ID, digID, s.tier(acc.ID))
	if err != nil {
		writeRoundtableErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleRTRoleIntro(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	WriteJSON(w, http.StatusOK, map[string]any{
		"roles":      roundtable.RoleIntroCards(),
		"you":        map[string]any{"seat": "you", "label": "你", "note": "免费层你的座位永远亮着——编辑循环就是你的发言位"},
		"disclosure": "评审团队由 AI 驱动，按真实招聘流程建模",
	})
}

// handleRTPolishStart POST {scope:[section_ids]}（pro 权益——ENTITLEMENT_MISSING）
func (s *Server) handleRTPolishStart(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if t := s.tier(acc.ID); t == "free" {
		WriteErr(w, http.StatusForbidden, CodeEntMissing, "轻量润色属于 Pro 权益（¥29.7/季）——先在纪要处理几条意见，解锁后立即可用")
		return
	}
	var req struct {
		Scope []string `json:"scope"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	digID, derr := s.rtDigID(acc)
	if derr != nil {
		writeDigErr(w, derr)
		return
	}
	jobID, err := s.Roundtable.StartPolish(acc.ID, digID, req.Scope)
	if err != nil {
		writeRoundtableErr(w, err)
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{"task_id": jobID, "state": "running"})
}

func (s *Server) handleRTPolishGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	taskID := r.URL.Query().Get("task_id")
	v, err := s.Roundtable.JobStatus(acc.ID, taskID, "")
	if err != nil {
		writeRoundtableErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

// handleRTDirectionStart POST {direction_title}（pro 权益 + 30 份/月公平使用额度）
func (s *Server) handleRTDirectionStart(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if t := s.tier(acc.ID); t == "free" {
		WriteErr(w, http.StatusForbidden, CodeEntMissing, "方向重评属于 Pro 权益（¥29.7/季，每月 30 份，覆盖任何真实求职计划）")
		return
	}
	var req struct {
		DirectionTitle string `json:"direction_title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.DirectionTitle == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "direction_title 必填")
		return
	}
	digID, derr := s.rtDigID(acc)
	if derr != nil {
		writeDigErr(w, derr)
		return
	}
	// S32 输入：冻结快照事实（已含用户落地修改）+ 主评审摘要
	snap, serr := s.Dig.SnapshotFacts(acc.ID, digID)
	if serr != nil {
		writeDigErr(w, serr)
		return
	}
	digest, _ := s.Roundtable.MainDigest(digID)
	jobID, err := s.Roundtable.StartDirection(acc.ID, digID, req.DirectionTitle, snap, digest)
	if err != nil {
		writeRoundtableErr(w, err)
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{"task_id": jobID, "state": "running", "direction_title": req.DirectionTitle})
}

func (s *Server) handleRTDirectionGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	taskID := r.URL.Query().Get("task_id")
	title := r.URL.Query().Get("direction_title")
	v, err := s.Roundtable.JobStatus(acc.ID, taskID, title)
	if err != nil {
		writeRoundtableErr(w, err)
		return
	}
	// v4.2 F12.4（D9 裁决语义恢复）：服务端真调用 score.go 方向加权纯函数
	// Σ(w_i×dim_i)/Σ(w_i)（与客户端同公式同源，消除双实现漂移；roundtable_routes.go:160
	// 旧版「pro 侧组装」假注释随之兑现）。
	if res, ok := v["result"].(map[string]any); ok {
		weights, wok := res["direction_weights"].(map[string]any)
		dims, dok := res["dimension_scores"].(map[string]any)
		if wok && dok && len(weights) > 0 && len(dims) > 0 {
			wf := map[string]float64{}
			for k, val := range weights {
				if f, ok := toFloat64(val); ok {
					wf[k] = f
				}
			}
			df := map[string]float64{}
			for k, val := range dims {
				if f, ok := toFloat64(val); ok {
					df[k] = f
				}
			}
			if len(wf) > 0 && len(df) > 0 {
				ws := score.DirectionWeightedScore(wf, df)
				v["weighted_score"] = math.Round(ws*10) / 10
				v["weighted_score_formula"] = "Σ(w_i×dim_i)/Σ(w_i)"
			}
		}
	}
	WriteJSON(w, http.StatusOK, v)
}

// toFloat64 JSON any → float64（接口解码数值均为 float64；字符串容错解析）
func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case string:
		var f float64
		if _, err := strconv.ParseFloat(n, 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

// handleAnalyticsBatch 埋点批量上报（§5.10：30s 或 20 条批量；失败静默丢弃）
func (s *Server) handleAnalyticsBatch(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Events []map[string]any `json:"events"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteJSON(w, http.StatusOK, map[string]any{"stored": 0}) // 静默丢弃——埋点永不阻塞主流程
		return
	}
	n := s.Roundtable.AnalyticsBatch(req.Events)
	WriteJSON(w, http.StatusOK, map[string]any{"stored": n})
}

// handleRTRereviewGet 解锁重评 job 状态（?task_id=；缺省取该账号最新 rereview job）
func (s *Server) handleRTRereviewGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	taskID := r.URL.Query().Get("task_id")
	if taskID == "" {
		var id string
		err := s.Store.DB.QueryRow(`SELECT id FROM roundtable_jobs WHERE account_id=? AND kind LIKE 'rereview%' ORDER BY created_at DESC, rowid DESC LIMIT 1`, acc.ID).Scan(&id)
		if err != nil {
			WriteJSON(w, http.StatusOK, map[string]any{"state": "none"})
			return
		}
		taskID = id
	}
	v, err := s.Roundtable.JobStatus(acc.ID, taskID, "")
	if err != nil {
		writeRoundtableErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

// writeRoundtableErr 圆桌域错误 → 信封（ROUNDTABLE_NOT_READY 走 409；QUOTA 429；ENT 403）
func writeRoundtableErr(w http.ResponseWriter, err error) {
	msg := err.Error()
	const prefix = "roundtable "
	if len(msg) > len(prefix) && msg[:len(prefix)] == prefix {
		code := ""
		rest := msg[len(prefix):]
		if i := len(rest); i > 0 {
			for j := 0; j < len(rest); j++ {
				if rest[j] == ':' {
					code = rest[:j]
					break
				}
			}
		}
		body := stringsTrimPrefix(rest, code+": ")
		switch code {
		case "ROUNDTABLE_NOT_READY":
			WriteErr(w, http.StatusConflict, CodeRoundtableNotReady, body)
			return
		case "NOT_FOUND":
			WriteErr(w, http.StatusNotFound, CodeNotFound, body)
			return
		case "BAD_REQUEST":
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, body)
			return
		case "QUOTA_EXCEEDED":
			WriteErr(w, http.StatusTooManyRequests, CodeQuotaExceeded, body)
			return
		case "INVALID_SCOPE": // v4.2 F12.2：空 scope 拒绝（润色至少落地一段修改）
			WriteErr(w, http.StatusBadRequest, "INVALID_SCOPE", body)
			return
		case "ENTITLEMENT_MISSING":
			WriteErr(w, http.StatusForbidden, CodeEntMissing, body)
			return
		}
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
}

func stringsTrimPrefix(s, p string) string {
	if len(s) >= len(p) && s[:len(p)] == p {
		return s[len(p):]
	}
	return s
}
