// ledger_routes.go — v7.1 brag 账本 API（r10）：
//
//	episodes（CRUD/列表/证据归属）、weekly digests（生成/读取/列表）、
//	growth actions（创建/完成/列表）、账本概览。
//
// 纪律：只聚合 work_events（capture / brag / interview_harvest）与账本自身表；
// 不写任何埋点/事件表；不返回学校 Console 范围的原文（本接口仅本人）。
package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/ledger"
)

func (s *Server) routesLedger() {
	m := s.mux
	m.HandleFunc("GET /api/ledger", s.requireAuth(s.handleLedgerSummary))
	// v7.1 Brag 可用性 P0（零 LLM / 零新表 / 零 schema）：
	//	P0-1 检索筛选、P0-2 待补全 + 证据补全写口、P0-3 活动热力图。
	m.HandleFunc("GET /api/ledger/entries", s.requireAuth(s.handleLedgerEntries))
	m.HandleFunc("PUT /api/ledger/entries/{id}/evidence", s.requireAuth(s.handleLedgerEntryEvidence))
	m.HandleFunc("GET /api/ledger/activity", s.requireAuth(s.handleLedgerActivity))
	m.HandleFunc("GET /api/ledger/episodes", s.requireAuth(s.handleEpisodeList))
	m.HandleFunc("POST /api/ledger/episodes", s.requireAuth(s.handleEpisodeCreate))
	m.HandleFunc("GET /api/ledger/episodes/{id}", s.requireAuth(s.handleEpisodeGet))
	m.HandleFunc("PUT /api/ledger/episodes/{id}", s.requireAuth(s.handleEpisodeUpdate))
	m.HandleFunc("DELETE /api/ledger/episodes/{id}", s.requireAuth(s.handleEpisodeArchive))
	m.HandleFunc("POST /api/ledger/weekly-digests", s.requireAuth(s.handleWeeklyDigestGenerate))
	m.HandleFunc("GET /api/ledger/weekly-digests", s.requireAuth(s.handleWeeklyDigestList))
	m.HandleFunc("GET /api/ledger/weekly-digests/{id}", s.requireAuth(s.handleWeeklyDigestGet))
	m.HandleFunc("GET /api/ledger/growth-actions", s.requireAuth(s.handleGrowthActionList))
	m.HandleFunc("POST /api/ledger/growth-actions", s.requireAuth(s.handleGrowthActionCreate))
	m.HandleFunc("GET /api/ledger/growth-actions/{id}", s.requireAuth(s.handleGrowthActionGet))
	m.HandleFunc("POST /api/ledger/growth-actions/{id}/complete", s.requireAuth(s.handleGrowthActionComplete))
}

func writeLedgerErr(w http.ResponseWriter, err error) {
	if le, ok := err.(*ledger.Error); ok {
		switch le.Code {
		case "NOT_FOUND":
			WriteErr(w, http.StatusNotFound, CodeNotFound, le.Msg)
		case "CONFLICT":
			WriteErr(w, http.StatusConflict, CodeConflict, le.Msg)
		default:
			WriteErr(w, http.StatusBadRequest, CodeValidationFailed, le.Msg)
		}
		return
	}
	WriteErr(w, http.StatusInternalServerError, CodeInternal, "账本服务开小差了")
}

/* ---------- summary ---------- */

func (s *Server) handleLedgerSummary(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	sum, err := s.Ledger.Summary(acc.ID)
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	tier, _ := s.Resume.Tier(acc.ID)
	WriteJSON(w, http.StatusOK, map[string]any{"summary": sum, "tier": tier,
		"note": "数据全部来自你真实记录的 brag/capture；周整理为确定性聚合（不调模型）"})
}

/* ---------- entries：检索 / 筛选 / 待补全（P0-1 / P0-2） ---------- */

// handleLedgerEntries GET /api/ledger/entries?q=&kind=&tag=&from=&to=&missing=&cursor=&limit=
// 只读 work_events(active)；owner 校验在服务层按 account_id 强制；不返回任何学校 Console 字段。
func (s *Server) handleLedgerEntries(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	f := ledger.EntryFilter{
		Q:       r.URL.Query().Get("q"),
		Kind:    r.URL.Query().Get("kind"),
		Tag:     r.URL.Query().Get("tag"),
		From:    r.URL.Query().Get("from"),
		To:      r.URL.Query().Get("to"),
		Missing: r.URL.Query().Get("missing"),
		Cursor:  r.URL.Query().Get("cursor"),
		Limit:   limit,
	}
	items, next, total, err := s.Ledger.ListEntries(acc.ID, f)
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items":          items,
		"next_cursor":    next,
		"total_estimate": total,
	})
}

// handleLedgerEntryEvidence PUT /api/ledger/entries/{id}/evidence
// 用户主动补全证据（P0-2 的唯一写口：只 UPDATE evidence_json，不新增行、不写事件表/埋点）。
func (s *Server) handleLedgerEntryEvidence(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var ev ledger.Evidence
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&ev); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法（需要 evidence 六字段）")
		return
	}
	e, err := s.Ledger.UpdateEntryEvidence(acc.ID, r.PathValue("id"), ev)
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"entry": e,
		"note": "只保存你自己填的证据字段；不会自动编造数字，也不会写事件表"})
}

/* ---------- activity：活动热力图（P0-3） ---------- */

// handleLedgerActivity GET /api/ledger/activity?days=90
// 按 UTC 日期 GROUP BY 计数；total 与 /api/ledger 的 captures_total 同口径（全部 active 记录）。
func (s *Server) handleLedgerActivity(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	a, err := s.Ledger.Activity(acc.ID, days)
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"days":   a.Days,
		"series": a.Series,
		"streak": a.Streak,
		"total":  a.Total,
		"note":   "按 UTC 日期聚合；streak = 连续有记录天数（今天没有记录时从昨天往回数）",
	})
}

/* ---------- episodes ---------- */

func (s *Server) handleEpisodeList(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	list, err := s.Ledger.ListEpisodes(acc.ID, r.URL.Query().Get("status"))
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"episodes": list, "count": len(list)})
}

func (s *Server) handleEpisodeCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var in ledger.EpisodeInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法（需要 {\"title\":\"...\"}）")
		return
	}
	ep, err := s.Ledger.CreateEpisode(acc.ID, in)
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"episode": ep})
}

func (s *Server) handleEpisodeGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	ep, err := s.Ledger.GetEpisode(acc.ID, r.PathValue("id"))
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	caps, err := s.Ledger.EpisodeCaptures(acc.ID, ep.ID)
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"episode": ep, "captures": caps, "capture_count": len(caps)})
}

func (s *Server) handleEpisodeUpdate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var in ledger.EpisodeInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	ep, err := s.Ledger.UpdateEpisode(acc.ID, r.PathValue("id"), in)
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"episode": ep, "note": "capture_ids 传入时会整体替换该 episode 的证据归属"})
}

func (s *Server) handleEpisodeArchive(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	if err := s.Ledger.ArchiveEpisode(acc.ID, r.PathValue("id")); err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"archived": true,
		"note": "软归档：episode 行与证据原文保留，不硬删历史"})
}

/* ---------- weekly digests ---------- */

func (s *Server) handleWeeklyDigestGenerate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		WeekStart string `json:"week_start"`
		Tier      string `json:"tier"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req)
	tier := req.Tier
	if tier == "" {
		tier, _ = s.Resume.Tier(acc.ID)
	}
	d, err := s.Ledger.GenerateWeeklyDigest(acc.ID, req.WeekStart, tier)
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"digest": d,
		"note": "同一 (account, week_start, tier) 重复生成会原地刷新（不新增重复行）"})
}

func (s *Server) handleWeeklyDigestList(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.Ledger.ListWeeklyDigests(acc.ID, limit)
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"digests": list, "count": len(list)})
}

func (s *Server) handleWeeklyDigestGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	d, err := s.Ledger.GetWeeklyDigest(acc.ID, r.PathValue("id"))
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, d)
}

/* ---------- growth actions ---------- */

func (s *Server) handleGrowthActionList(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.Ledger.ListGrowthActions(acc.ID, r.URL.Query().Get("status"), limit)
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"growth_actions": list, "count": len(list)})
}

func (s *Server) handleGrowthActionCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var in ledger.GrowthActionInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法（需要 {\"title\":\"...\"}）")
		return
	}
	a, err := s.Ledger.CreateGrowthAction(acc.ID, in)
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"growth_action": a})
}

func (s *Server) handleGrowthActionGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	a, err := s.Ledger.GetGrowthAction(acc.ID, r.PathValue("id"))
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, a)
}

func (s *Server) handleGrowthActionComplete(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	a, err := s.Ledger.CompleteGrowthAction(acc.ID, r.PathValue("id"))
	if err != nil {
		writeLedgerErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"growth_action": a, "completed": a.Status == "done"})
}
