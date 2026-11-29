// resume_v71_edit.go — v7.1 r16 P2 结果的无模型编辑（数字 warning 的 inline 修改/删除）。
//
//	POST /api/resume/rewrites/{id}/edit {edits:[{from,to}]}
//	  → 200 {rewrite_id, full_text, edits_applied, number_warnings, warnings}
//	  → 409 CONFLICT（P2 未完成）
//	  → 422 VALIDATION_FAILED（没有匹配原文 / 编辑后正文为空）
//	不调模型、不扣配额；替换后同步 resume_history.full_text（导出立即用新文本）。
package httpapi

import (
	"encoding/json"
	"net/http"

	"pivotpath/server/internal/account"
	"pivotpath/server/internal/resume"
)

func (s *Server) handleRewriteEdit(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	var req struct {
		Edits []resume.TextEdit `json:"edits"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		WriteErr(w, http.StatusBadRequest, CodeValidationFailed, "请求体不合法（{\"edits\":[{\"from\":\"35%\",\"to\":\"30%\"}]}）")
		return
	}
	out, err := s.Resume.EditRewriteText(acc.ID, r.PathValue("id"), req.Edits)
	if err != nil {
		writeResumeErr(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, out)
}
