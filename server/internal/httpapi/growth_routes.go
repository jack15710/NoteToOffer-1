// 成长路由组：today / answer / got-it / next / gaps / curve / reverify。
package httpapi

import (
	"encoding/json"
	"net/http"

	"pivotpath/server/internal/account"
)

func (s *Server) routesGrowth() {
	m := s.mux
	// v3.9.12：成长动线软鉴权（付费墙前体验——付费权益在业务层校验 tier，不在鉴权层拦）
	m.HandleFunc("GET /api/today", s.requireAuthOrDevice(s.handleToday))
	m.HandleFunc("POST /api/today/answer", s.requireAuthOrDevice(s.handleTodayAnswer))
	m.HandleFunc("POST /api/today/got-it", s.requireAuthOrDevice(s.handleTodayGotIt))
	m.HandleFunc("POST /api/today/next", s.requireAuthOrDevice(s.handleTodayNext))
	m.HandleFunc("GET /api/growth/gaps", s.requireAuthOrDevice(s.handleGrowthGaps))
	m.HandleFunc("GET /api/growth/curve", s.requireAuthOrDevice(s.handleGrowthCurve))
	m.HandleFunc("POST /api/growth/reverify", s.requireAuthOrDevice(s.handleGrowthReverify))
}

func writeGrowthErr(w http.ResponseWriter, err error) {
	if code, msg, ok := growthAsErr(err); ok {
		writeDomainErr(w, code, msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
}

func (s *Server) handleToday(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.Growth.Today(acc.ID, s.tier(acc.ID))
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	// v4.5 Wave A 遗留收口（P-48）：today.sprint 下发——开始页冲刺卡数据源
	// （TodayBox.sprint 可选解码：有 active 冲刺才渲染卡，无字段/nil 不渲染——旧客户端零影响）。
	if sp, serr := s.Store.ActiveSprint(acc.ID); serr == nil && sp != nil {
		v["sprint"] = sp
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleTodayAnswer(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		QuestionID string   `json:"question_id"`
		Answer     string   `json:"answer"`
		ConfBefore *float64 `json:"conf_before"`
		ConfAfter  *float64 `json:"conf_after"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.QuestionID == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 question_id 或请求体不合法")
		return
	}
	v, err := s.Growth.Answer(acc.ID, req.QuestionID, req.Answer, req.ConfBefore, req.ConfAfter, s.tier(acc.ID))
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleTodayGotIt(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		QuestionID string `json:"question_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.QuestionID == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "缺少 question_id")
		return
	}
	v, err := s.Growth.GotIt(acc.ID, req.QuestionID)
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleTodayNext(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	qs, err := s.Growth.NextBatch(acc.ID, s.tier(acc.ID))
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"questions": qs})
}

func (s *Server) handleGrowthGaps(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	qs, err := s.Growth.Gaps(acc.ID)
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"gaps": qs})
}

func (s *Server) handleGrowthCurve(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if t := s.tier(acc.ID); t != "pro" {
		WriteErr(w, http.StatusForbidden, CodeEntMissing, "成长分析（曲线/热力/重验）属于高级版权益（$29.9/季）")
		return
	}
	v, err := s.Growth.Curve(acc.ID)
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleGrowthReverify(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.Growth.Reverify(acc.ID, s.tier(acc.ID))
	if err != nil {
		writeGrowthErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}
