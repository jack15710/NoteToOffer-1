// 深挖路由组：start / state / report / export。
package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"pivotpath/server/internal/account"
)

func (s *Server) routesDeepDig() {
	m := s.mux
	// v3.9.12：深挖全动线软鉴权（付费墙前体验——无 token 静默设备号建号，动线永不断）
	m.HandleFunc("POST /api/deepdig/start", s.requireAuthOrDevice(s.handleDigStart))
	m.HandleFunc("GET /api/deepdig/state", s.requireAuthOrDevice(s.handleDigState))
	m.HandleFunc("GET /api/deepdig/report", s.requireAuthOrDevice(s.handleDigReport))
	m.HandleFunc("GET /api/resume/version/{id}/export", s.requireAuthOrDevice(s.handleResumeExport))
	m.HandleFunc("POST /api/deepdig/export", s.requireAuthOrDevice(s.handleDigExportByVer))              // v3.8 起；v3.14.0 FR-B：输出最新 1+1 产物
	m.HandleFunc("GET /api/resume/history/{id}/export", s.requireAuthOrDevice(s.handleHistoryRowExport)) // v3.14.0 FR-B B6-3：版本全文导出
	m.HandleFunc("POST /api/deepdig/history-diff", s.requireAuthOrDevice(s.handleHistoryDiff))           // v3.14.0 FR-B B6-3：相邻版本跨代对照
}

// tier 权益档位（free/basic/pro）
func (s *Server) tier(accountID string) string {
	v, err := s.Commerce.View(accountID)
	if err != nil || v == nil {
		return "free"
	}
	return v.Tier
}

func writeDigErr(w http.ResponseWriter, err error) {
	if code, msg, ok := deepdigAsErr(err); ok {
		writeDomainErr(w, code, msg)
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
}

func (s *Server) handleDigStart(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Mode       string   `json:"mode"`
		ResumeText string   `json:"resume_text"`
		JDText     string   `json:"jd_text"`
		Intent     string   `json:"intent"`
		Positions  []string `json:"positions"` // v5.0 FR-50-13：岗位/方向必填可多个（join 进 intent 列——只加不改）
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	// v3.9.5 入参防滥用：简历/JD/意向先截断再进业务校验（超长不再拒单）
	ic := s.inputClamp()
	req.ResumeText = clampRunes(req.ResumeText, ic.resume)
	req.JDText = clampRunes(req.JDText, ic.jd)
	req.Intent = clampRunes(req.Intent, ic.generic)
	// v5.0 FR-50-13：positions[] ≥1 必填；join 进 intent（deep_digs.intent 列语义不动）
	if len(req.Positions) > 0 {
		clean := make([]string, 0, len(req.Positions))
		for _, p := range req.Positions {
			if t := strings.TrimSpace(p); t != "" {
				clean = append(clean, t)
			}
		}
		if len(clean) == 0 {
			WriteErr(w, http.StatusBadRequest, CodeBadRequest, "岗位/方向为必填字段，可以填几个方向，至少一个")
			return
		}
		req.Intent = strings.Join(clean, "、")
	}
	digID, reuseKind, err := s.Dig.Start(acc.ID, s.tier(acc.ID), req.Mode, req.ResumeText, req.JDText, req.Intent)
	if err != nil {
		writeDigErr(w, err)
		return
	}
	// v3.11.0 FR-C：already_running——幂等复用（不扣额不重建），App 端静默续看
	alreadyRunning := reuseKind == "running"
	// v4.2 F12.1（D7 复用信号）：区分「同指纹复用」（fingerprint）与「进行中复用」（running）；
	// fingerprint 字段透传该 dig 的 resume_hash（客户端 D7 双按钮卡：「查看那次纪要」/「作为新简历重新评审」）
	fingerprint := ""
	if reuseKind != "" {
		_ = s.Store.DB.QueryRow(`SELECT resume_hash FROM deep_digs WHERE id=?`, digID).Scan(&fingerprint)
	}
	// v3.9.12 异步动线：真模型 3 秒未完返回 running——
	// App 端动画页轮询 /api/deepdig/state 直到终态（不再 30 秒长挂 HTTP——真模型必超时）
	state := s.Dig.WaitReport(acc.ID, 3*time.Second)
	// v3.9.12 契约修复：补 dig 包裹（App DigStartBox 解码 {"dig":{id,state,phases}}；
	// 旧扁平字段 dig_id/state 保留——curl/冒烟脚本/旧客户端不受影响）
	phases := []string{}
	if m, err := s.Dig.LatestState(acc.ID); err == nil {
		if ps, ok := m["phases"].([]string); ok {
			phases = ps
		} else if psa, ok := m["phases"].([]any); ok {
			for _, pv := range psa {
				if phStr, ok := pv.(string); ok {
					phases = append(phases, phStr)
				}
			}
		}
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"dig_id": digID, "state": state, "already_running": alreadyRunning, // v3.11.0 FR-C
		"reused":        reuseKind != "", // v4.2 F12.1：复用信号（true=复用既有单）
		"reuse_kind":    reuseKind,       // v4.2 F12.1："fingerprint" | "running" | ""
		"fingerprint":   fingerprint,     // v4.2 F12.1：该 dig 简历指纹（复用回执附带）
		"dig":           map[string]any{"id": digID, "state": state, "phases": phases},
		"reuse_message": reuseMessageOf(reuseKind),
	})
}

func (s *Server) handleDigState(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.Dig.LatestState(acc.ID)
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleDigReport(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.Dig.Report(acc.ID, s.tier(acc.ID))
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

func (s *Server) handleResumeExport(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	versionID := r.PathValue("id")
	ver, text, err := s.Dig.ExportText(acc.ID, versionID, s.tier(acc.ID))
	if err != nil {
		writeDigErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=pivotpath-resume-"+ver+".txt")
	_, _ = w.Write([]byte(text))
}

// handleDigExportByVer 按版本字母导出（v3.8）：iOS 导出按钮以 {"version":"A|B"} 直调，
// 返回标准信封（旧 GET 路由是纯文本附件流，两者并存——信封给 App，附件流给浏览器/curl）。
func (s *Server) handleDigExportByVer(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "请求体不是合法 JSON")
		return
	}
	ver, text, err := s.Dig.ExportLatest(acc.ID, req.Version, s.tier(acc.ID))
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"version":      ver,
		"text":         text,
		"filename":     "pivotpath-resume-" + ver + ".txt",
		"job_keywords": s.Dig.LatestPrimaryKeywords(acc.ID), // v3.8：导出→去投递一站式（首选方向搜索词）
	})
}

// handleHistoryRowExport GET /api/resume/history/{id}/export —— 版本史单行导出（纯文本附件）
func (s *Server) handleHistoryRowExport(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	rowID := r.PathValue("id")
	src, text, err := s.Dig.HistoryRowExport(acc.ID, rowID, s.tier(acc.ID)) // v3.14.1 FR-A6：free 层付费行 403
	if err != nil {
		writeDigErr(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=pivotpath-resume-"+src+".txt")
	_, _ = w.Write([]byte(text))
}

// handleHistoryDiff POST /api/deepdig/history-diff {left_id, right_id} —— 跨代对照（复用行级 diff 纯函数）
func (s *Server) handleHistoryDiff(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		LeftID  string `json:"left_id"`
		RightID string `json:"right_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.LeftID == "" || req.RightID == "" {
		WriteErr(w, http.StatusBadRequest, CodeBadRequest, "left_id 与 right_id 必填（版本史行 id）")
		return
	}
	d, err := s.Dig.HistoryRowDiff(acc.ID, req.LeftID, req.RightID, s.tier(acc.ID)) // v3.14.1 FR-A6：free 层仅 stats
	if err != nil {
		writeDigErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, d)
}

// reuseMessageOf v5.0：复用拒绝的用户面文案（fingerprint/fingerprint_threshold 双按钮语义；running/空=nil）
func reuseMessageOf(kind string) any {
	switch kind {
	case "fingerprint", "fingerprint_threshold":
		return "这份简历我们已经评审过——去改简历，或查看报告"
	}
	return nil
}
