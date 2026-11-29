package httpapi

// brag_digest_routes.go — r54 Brag 批量 digest API。

import (
	"encoding/json"
	"net/http"
	"strings"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/bragcoach"
	"pivotpath/server/internal/resume"
)

func (s *Server) routesBragDigest() {
	m := s.mux
	m.HandleFunc("POST /api/brag/digests", s.requireAuthOrDevice(s.handleBragDigestCreate))
	m.HandleFunc("GET /api/brag/digests", s.requireAuthOrDevice(s.handleBragDigestList))
	m.HandleFunc("GET /api/brag/digests/quota", s.requireAuthOrDevice(s.handleBragDigestQuota))
	m.HandleFunc("GET /api/brag/digests/detail/{id}", s.requireAuthOrDevice(s.handleBragDigestGet))
	// r63：把勾选的材料保存成方向版本（确定性聚合；不调模型、不扣权益）。
	// brag / standard 会员都可用（不要求 standard）。
	m.HandleFunc("POST /api/brag/digests/{id}/save-version", s.requireAuthOrDevice(s.handleBragDigestSaveVersion))
}

func (s *Server) bragDigest() *bragcoach.DigestService {
	if s.BragDigest == nil {
		s.BragDigest = bragcoach.NewDigest(s.Store.DB, s.LLM, s.Entitlements)
	}
	return s.BragDigest
}

func (s *Server) maybeAutoDigest(accountID string) {
	if s.BragDigest == nil {
		s.BragDigest = bragcoach.NewDigest(s.Store.DB, s.LLM, s.Entitlements)
	}
	s.BragDigest.MaybeAutoDigest(accountID)
}

func writeBragDigestErr(w http.ResponseWriter, err error) {
	if be, ok := bragcoach.AsErr(err); ok {
		WriteErr(w, be.HTTP, be.Code, be.Msg)
		return
	}
	writeEntitlementErr(w, err)
}

func (s *Server) handleBragDigestCreate(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	d, err := s.bragDigest().StartDigest(r.Context(), acc.ID, false)
	if err != nil {
		writeBragDigestErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"digest": d})
}

func (s *Server) handleBragDigestList(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	limit := 5
	if v := strings.TrimSpace(r.URL.Query().Get("limit")); v != "" {
		if n, err := jsonNumber(v); err == nil {
			limit = n
		}
	}
	items, err := s.bragDigest().ListDigests(acc.ID, r.URL.Query().Get("direction"), r.URL.Query().Get("jd"), limit)
	if err != nil {
		writeBragDigestErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"items": items, "count": len(items)})
}

func (s *Server) handleBragDigestGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	d, err := s.bragDigest().GetDigest(acc.ID, strings.TrimSpace(r.PathValue("id")))
	if err != nil {
		writeBragDigestErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"digest": d})
}

func (s *Server) handleBragDigestQuota(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	WriteJSON(w, http.StatusOK, s.bragDigest().DigestQuota(acc.ID))
}

// handleBragDigestSaveVersion POST /api/brag/digests/{id}/save-version
//
// 会员口径（与 digest 创建一致）：仅 brag / standard 可用；free（含过期降级）→
// 402 PAYWALL_REQUIRED，且**不扣任何权益**（保存不消耗 organize）。
// body {"note_ids":[...],"direction":"..."}。校验：digest 不存在 404、属于别人 403、
// note_ids ⊆ digest 的 notes（否则 400）。确定性聚合后写 resume_history
// （source='brag_digest'，position=direction，dig_id 为空），返回 {version_id,chars,line_count}。
// 不调用 LLM——brag 会员即可用，不要求 standard。
func (s *Server) handleBragDigestSaveVersion(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	// r63：会员 gate 放在最前（free 对任何 digest 都先 402，不泄露他人资源是否存在）。
	// 统一入口：entitlements.Tier（与 brag digest 创建同源），只读不扣减。
	tier, terr := s.Entitlements.Tier(acc.ID)
	if terr != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "读取会员状态失败")
		return
	}
	if tier != "brag" && tier != "standard" {
		WriteErr(w, http.StatusPaymentRequired, CodePaywallRequired,
			"Brag 方向版本为付费功能（Brag/标准版），免费用户不可保存")
		return
	}
	var req struct {
		NoteIDs   []string `json:"note_ids"`
		Direction string   `json:"direction"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	selected, err := s.bragDigest().SelectNotes(acc.ID, strings.TrimSpace(r.PathValue("id")), req.NoteIDs)
	if err != nil {
		writeBragDigestErr(w, err)
		return
	}
	notes := make([]resume.BragSelectedNote, 0, len(selected))
	for _, n := range selected {
		notes = append(notes, resume.BragSelectedNote{
			Title: n.Title, Summary: n.Summary, Metrics: n.Metrics, Skills: n.Skills,
		})
	}
	out, err := s.Resume.SaveBragDigestVersion(acc.ID, req.Direction, notes)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}

func jsonNumber(s string) (int, error) {
	var n int
	if err := json.Unmarshal([]byte(s), &n); err != nil {
		return 0, err
	}
	return n, nil
}
