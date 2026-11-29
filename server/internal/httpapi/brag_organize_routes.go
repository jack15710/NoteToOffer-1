// brag_organize_routes.go — v7.1 r16「整理进简历」（Brag 素材整理）HTTP 层。
//
//	POST /api/brag/organize {target_direction*, role?, company?, jd_text?, capture_ids?}
//	  → 200 {organize_id, tier, fit_summary, materials[], not_recommended[], warnings[], quota}
//	  → 402 PAYWALL_REQUIRED（免费层，不跑模型）
//	  → 422 VALIDATION_FAILED（缺 target_direction / 没有 brag 记录）
//	  → 429 QUOTA_EXCEEDED（Brag/标准本月次数用完）
//
// 同步返回；不新增表/迁移；结果由 iOS 持有。
package httpapi

import (
	"encoding/json"
	"net/http"

	"pivotpath/server/internal/account"
)

func (s *Server) routesBragOrganize() {
	s.mux.HandleFunc("POST /api/brag/organize", s.requireAuth(s.handleBragOrganize))
}

func (s *Server) handleBragOrganize(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		TargetDirection string   `json:"target_direction"`
		Role            string   `json:"role"`
		Company         string   `json:"company"`
		JDText          string   `json:"jd_text"`
		JD              string   `json:"jd"` // 兼容别名
		CaptureIDs      []string `json:"capture_ids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法")
		return
	}
	jd := req.JDText
	if jd == "" {
		jd = req.JD
	}
	out, err := s.Resume.OrganizeMaterials(acc.ID, req.TargetDirection, req.Role, req.Company, jd, req.CaptureIDs)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}
