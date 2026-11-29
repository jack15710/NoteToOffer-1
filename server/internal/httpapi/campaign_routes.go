// 作战包路由组：GET /api/campaign（权益门控：campaign 买断或 pro）。
package httpapi

import (
	"encoding/json"
	"net/http"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/campaign"
)

func (s *Server) routesCampaign() {
	s.mux.HandleFunc("GET /api/campaign", s.requireAuth(s.handleCampaign))
}

func (s *Server) handleCampaign(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	v, err := s.Campaign.Get(acc.ID, s.tier(acc.ID))
	if err != nil {
		if code, msg, ok := campaign.AsErr(err); ok {
			writeDomainErr(w, code, msg)
			return
		}
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "服务开小差了")
		return
	}
	WriteJSON(w, http.StatusOK, v)
}

var _ = json.Marshal
