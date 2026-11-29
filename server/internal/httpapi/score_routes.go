// score_routes.go — v3.10.0 PRD v1.4：赋分体系只读端点（FR6.6-D 契约）+ 深挖交互/Round2 动线。
//
//	POST /api/deepdig/interact          交互确认层增量提交（FR2）
//	POST /api/deepdig/oneplus1          P3 主按钮唯一提交流水线（快照冻结 + Round 2 幂等任务）
//	GET  /api/deepdig/oneplus1/status   1+1 生成轮询（免费=部分预览；订阅=全量+三件套）
//	POST /api/deepdig/ondemand          按需生成（订阅；10 次/日额度）
//	GET  /api/score/ability/curve       能力分曲线（baseline + 各场实测/官方分/三档计数）
//	GET  /api/score/claims              主张核验地图全量（四态分组）
//
// 计分一律在赋分模块（score 包）完成；本文件零计算逻辑（R10）。
package httpapi

import (
	"encoding/json"
	"net/http"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/deepdig"
	"pivotpath/server/internal/interview"
)

func (s *Server) routesScore() {
	m := s.mux
	m.HandleFunc("POST /api/deepdig/interact", s.requireAuthOrDevice(s.handleInteractSubmit))
	m.HandleFunc("POST /api/deepdig/oneplus1", s.requireAuthOrDevice(s.handleOnePlus1Start))
	m.HandleFunc("GET /api/deepdig/oneplus1/status", s.requireAuthOrDevice(s.handleOnePlus1Status))
	m.HandleFunc("POST /api/deepdig/ondemand", s.requireAuthOrDevice(s.handleOnDemand))
	m.HandleFunc("GET /api/score/ability/curve", s.requireAuthOrDevice(s.handleAbilityCurve))
	m.HandleFunc("GET /api/score/claims", s.requireAuthOrDevice(s.handleClaims))
}

func writeScoreErr(w http.ResponseWriter, err error) {
	if code, msg, ok := deepdig.AsErr(err); ok {
		writeDomainErr(w, code, msg)
		return
	}
	// 面试域错误（curve/claims：AbilityCurve 的 NOT_FOUND 等）
	if code, msg, ok := interview.AsErr(err); ok {
		writeDomainErr(w, code, msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
}

// handleInteractSubmit 增量提交：每条操作即保存（乐观更新失败回滚由客户端处理，服务端权威）
func (s *Server) handleInteractSubmit(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Updates []deepdig.InteractUpdate `json:"updates"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	v, err := s.Dig.SubmitInteract(acc.ID, req.Updates)
	if err != nil {
		writeScoreErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

// handleOnePlus1Start P3 唯一提交流水线：增量提交由 /interact 先行完成；
// 此处 = 冻结快照（版本+1）→ 幂等发起 Round 2 → 立即返回 job（客户端 push 1+1 页轮询）。
func (s *Server) handleOnePlus1Start(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.Dig.StartOnePlus1(acc.ID)
	if err != nil {
		writeScoreErr(w, err)
		return
	}
	WriteJSON(w, http.StatusAccepted, v)
}

func (s *Server) handleOnePlus1Status(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.Dig.OnePlus1Status(acc.ID, s.tier(acc.ID))
	if err != nil {
		writeScoreErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleOnDemand(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Direction string `json:"direction"`
		JDText    string `json:"jd_text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	if req.Direction == "" && req.JDText == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "direction 与 jd_text 至少给一个")
		return
	}
	v, err := s.Dig.StartOnDemand(acc.ID, s.tier(acc.ID), req.Direction, req.JDText)
	if err != nil {
		writeScoreErr(w, err)
		return
	}
	WriteJSON(w, http.StatusAccepted, v)
}

func (s *Server) handleAbilityCurve(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.IV.AbilityCurve(acc.ID)
	if err != nil {
		writeScoreErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleClaims(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.IV.ClaimsView(acc.ID)
	if err != nil {
		writeScoreErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}
