// brag_coach_routes.go — r45a 随手记「问教练」v2 路由。
//
// 口径（R45-IMPLEMENTATION-SPEC §1.2）：
//   - GET  /api/brag/{note_id}/coach            最新 + 最多 3 版
//   - POST /api/brag/{note_id}/coach            {previous_note?, user_update?, idempotency_key?} → 扣 1 次 coach
//   - PUT  /api/brag/{note_id}/coach            {edited_text} → 保存编辑（不扣权益）
//   - GET  /api/brag/{note_id}/coach/versions   最多 3 版
//
// 旧 /api/coach/generate|card|check 保留在 v51_routes.go，内部委托同一 Service（双写旧表）。
package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/bragcoach"
)

// bragAdhocNoteID 旧 /api/coach/generate 只给 text 时，用内容 hash 作为稳定 note_id（同文本可复用线程）。
func bragAdhocNoteID(text string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(text)))
	return "adhoc_" + hex.EncodeToString(sum[:6])
}

func (s *Server) routesBragCoach() {
	m := s.mux
	m.HandleFunc("GET /api/brag/{note_id}/coach", s.requireAuthOrDevice(s.handleBragCoachGet))
	m.HandleFunc("POST /api/brag/{note_id}/coach", s.requireAuthOrDevice(s.handleBragCoachAsk))
	m.HandleFunc("PUT /api/brag/{note_id}/coach", s.requireAuthOrDevice(s.handleBragCoachSave))
	m.HandleFunc("POST /api/brag/{note_id}/coach/consume", s.requireAuthOrDevice(s.handleBragCoachConsume))
	m.HandleFunc("GET /api/brag/{note_id}/coach/versions", s.requireAuthOrDevice(s.handleBragCoachVersions))
}

// bragCoach 懒构造（测试可直接替换 s.BragCoach）。
func (s *Server) bragCoach() *bragcoach.Service {
	if s.BragCoach == nil {
		var l bragcoach.LLM
		if s.LLM != nil {
			l = s.LLM
		}
		s.BragCoach = bragcoach.New(s.Store.DB, l, s.Entitlements)
	}
	return s.BragCoach
}

func writeBragCoachErr(w http.ResponseWriter, err error) {
	if be, ok := bragcoach.AsErr(err); ok {
		WriteErr(w, be.HTTP, be.Code, be.Msg)
		return
	}
	writeEntitlementErr(w, err)
}

func (s *Server) handleBragCoachGet(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	noteID := strings.TrimSpace(r.PathValue("note_id"))
	if noteID == "" {
		WriteErr(w, http.StatusBadRequest, bragcoach.CodeBadRequest, "note_id 必填")
		return
	}
	st, err := s.bragCoach().Get(acc.ID, noteID)
	if err != nil {
		writeBragCoachErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, st.View())
}

func (s *Server) handleBragCoachAsk(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	noteID := strings.TrimSpace(r.PathValue("note_id"))
	if noteID == "" {
		WriteErr(w, http.StatusBadRequest, bragcoach.CodeBadRequest, "note_id 必填")
		return
	}
	var req struct {
		PreviousNote   string `json:"previous_note"`
		UserUpdate     string `json:"user_update"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)
	}
	st, quota, err := s.bragCoach().Ask(r.Context(), acc.ID, noteID, "", req.PreviousNote, req.UserUpdate, req.IdempotencyKey)
	if err != nil {
		writeBragCoachErr(w, err)
		return
	}
	out := st.View()
	out["generated"] = true
	out["quota"] = quota
	s.maybeAutoDigest(acc.ID)
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleBragCoachSave(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	noteID := strings.TrimSpace(r.PathValue("note_id"))
	if noteID == "" {
		WriteErr(w, http.StatusBadRequest, bragcoach.CodeBadRequest, "note_id 必填")
		return
	}
	var req struct {
		EditedText string `json:"edited_text"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)
	}
	st, err := s.bragCoach().SaveEdit(acc.ID, noteID, req.EditedText)
	if err != nil {
		writeBragCoachErr(w, err)
		return
	}
	out := st.View()
	out["saved"] = true
	WriteJSON(w, http.StatusOK, out)
}

// handleBragCoachConsume（r89）：某条建议被「补进记录」后从教练卡删除并持久化。
func (s *Server) handleBragCoachConsume(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	noteID := strings.TrimSpace(r.PathValue("note_id"))
	if noteID == "" {
		WriteErr(w, http.StatusBadRequest, bragcoach.CodeBadRequest, "note_id 必填")
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req)
	}
	st, err := s.bragCoach().ConsumeSuggestion(acc.ID, noteID, req.Text)
	if err != nil {
		writeBragCoachErr(w, err)
		return
	}
	out := st.View()
	out["consumed"] = true
	WriteJSON(w, http.StatusOK, out)
}

func (s *Server) handleBragCoachVersions(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	noteID := strings.TrimSpace(r.PathValue("note_id"))
	if noteID == "" {
		WriteErr(w, http.StatusBadRequest, bragcoach.CodeBadRequest, "note_id 必填")
		return
	}
	vs, err := s.bragCoach().Versions(acc.ID, noteID)
	if err != nil {
		writeBragCoachErr(w, err)
		return
	}
	views := make([]map[string]any, 0, len(vs))
	for _, v := range vs {
		views = append(views, v.View())
	}
	WriteJSON(w, http.StatusOK, map[string]any{"note_id": noteID, "versions": views})
}
