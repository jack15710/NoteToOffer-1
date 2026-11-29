// screening_routes.go — v4.2 D13 投递预演路由组（PRD §4.5 三端点）。
// POST /api/deepdig/screening          启动预演（body {source:{dig_id|history_id}, jd_text, intent?}）→ 201
// GET  /api/deepdig/screening          状态机 + 结果（?screening_id=；缺省取最近一条；免费层按 §4.6 裁剪）
// GET  /api/deepdig/screening/resumes  可预演对象列表（E1/E3 选择器数据源）
// 鉴权：requireAuthOrDevice（与 dig 同派，按账号/设备号归属隔离）；购买通道仍走 requireAuth 既有纪律。
package httpapi

import (
	"encoding/json"
	"net/http"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/deepdig"
)

func (s *Server) routesScreening() {
	m := s.mux
	m.HandleFunc("POST /api/deepdig/screening", s.requireAuthOrDevice(s.handleScreeningStart))
	m.HandleFunc("GET /api/deepdig/screening", s.requireAuthOrDevice(s.handleScreeningGet))
	m.HandleFunc("GET /api/deepdig/screening/resumes", s.requireAuthOrDevice(s.handleScreeningResumes))
	m.HandleFunc("GET /api/deepdig/screening/list", s.requireAuthOrDevice(s.handleScreeningList)) // v4.2 E3：预演记录列表
}

// handleScreeningStart POST {source:{dig_id|history_id}, jd_text, intent?}
func (s *Server) handleScreeningStart(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	s.Cfg.MaybeReload() // 灰度键 screening_enabled 热更（与 paywall/config 同模式）
	var req struct {
		Source struct {
			DigID     string `json:"dig_id"`
			HistoryID string `json:"history_id"`
		} `json:"source"`
		JDText string `json:"jd_text"`
		Intent string `json:"intent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	ic := s.inputClamp()
	req.JDText = clampRunes(req.JDText, ic.jd)
	req.Intent = clampRunes(req.Intent, ic.generic)
	res, err := s.Dig.StartScreening(deepdig.ScreeningStartInput{
		AccountID: acc.ID,
		Tier:      s.tier(acc.ID),
		DigID:     req.Source.DigID,
		HistoryID: req.Source.HistoryID,
		JDText:    req.JDText,
		Intent:    req.Intent,
	})
	if err != nil {
		writeDigErr(w, err)
		return
	}
	if reused, ok := res["reused"].(bool); ok && reused {
		WriteJSON(w, http.StatusOK, res) // 7 天复用：不新建（200 既有报告视图）
		return
	}
	WriteJSON(w, http.StatusCreated, res)
}

// handleScreeningGet GET ?screening_id=（缺省取最近一条）
func (s *Server) handleScreeningGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	s.Cfg.MaybeReload() // 灰度键 screening_enabled 热更（与 paywall/config 同模式）
	screeningID := r.URL.Query().Get("screening_id")
	v, err := s.Dig.ScreeningStatus(acc.ID, screeningID, s.tier(acc.ID))
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

// handleScreeningResumes GET 可预演对象列表
func (s *Server) handleScreeningResumes(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	s.Cfg.MaybeReload() // 灰度键 screening_enabled 热更（与 paywall/config 同模式）
	v, err := s.Dig.ScreeningResumes(acc.ID)
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"resumes": v})
}

// handleScreeningList GET 预演记录列表（E3 分区数据源）
func (s *Server) handleScreeningList(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	s.Cfg.MaybeReload() // 灰度键 screening_enabled 热更（与 paywall/config 同模式）
	v, err := s.Dig.ScreeningList(acc.ID)
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"items": v})
}
