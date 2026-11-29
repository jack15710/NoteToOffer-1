// account_delete.go — r126 合规：App 内删除账号（Apple 5.1.1(v)）。
//
// 语义：软删除 + 立即清除可识别信息与会话；业务内容按表尽力清理（表/列不存在时跳过）。
// 30 天宽限期后由运维做物理删除（与客户端文案一致）。
package httpapi

import (
	"log"
	"net/http"
	"strings"
	"time"

	"pivotpath/server/internal/account"
)

// 与账号相关的业务表；统一按 account_id 清理。缺表/缺列时忽略。
var accountPurgeTables = []string{
	"resume_snapshots", "resume_history", "resume_versions", "resume_units",
	"resume_drafts", "resume_exports", "resume_jobs", "resume_profiles",
	"review_runs", "review_reports", "review_assets", "review_submissions",
	"rewrite_runs", "variant_runs",
	"student_resume_history", "student_resume_versions", "student_review_runs",
	"student_rewrite_runs", "student_resume_profiles",
	"keyword_plans", "saved_jobs", "merge_sessions", "sessions",
	"interview_sessions", "interview_plans", "discovery_sessions",
	"brag_coach_threads", "growth_actions", "inbox_messages", "inbox_threads",
	"asset_runs", "notifications", "device_tokens",
}

// handleAccountDelete DELETE /api/account —— 账号删除（需登录）。
func (s *Server) handleAccountDelete(w http.ResponseWriter, r *http.Request, acc *account.Account) {
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.Store.DB.Begin()
	if err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "删除失败，请稍后重试")
		return
	}
	defer func() { _ = tx.Rollback() }()

	// 1) 软删除 + 立即匿名化可识别信息（保留行以便 30 天内可恢复/审计）。
	if _, err := tx.Exec(`UPDATE accounts SET deleted_at=?, email=?, pass_hash='', siwa_sub=NULL,
		device_id='', username='', display_name='', updated_at=? WHERE id=?`,
		now, "deleted+"+acc.ID+"@invalid", now, acc.ID); err != nil {
		log.Printf("[account] delete anonymize failed id=%s err=%v", acc.ID, err)
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "删除失败，请稍后重试")
		return
	}

	// 2) 业务内容清理（尽力而为：表/列缺失不影响整体删除）。
	purged, skipped := 0, 0
	for _, t := range accountPurgeTables {
		if _, err := tx.Exec(`DELETE FROM `+t+` WHERE account_id=?`, acc.ID); err != nil {
			skipped++
			continue
		}
		purged++
	}
	if err := tx.Commit(); err != nil {
		WriteErr(w, http.StatusInternalServerError, CodeInternal, "删除失败，请稍后重试")
		return
	}
	log.Printf("[account] deleted id=%s tables_purged=%d skipped=%d", acc.ID, purged, skipped)
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_at": now, "grace_days": 30})
}

var _ = strings.TrimSpace
