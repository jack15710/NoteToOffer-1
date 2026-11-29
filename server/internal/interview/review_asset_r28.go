// review_asset_r28.go — 面试 Create 复用「所选简历版本」的评审资产。
//
// 规则（用户拍板）：
//   - 有资产：S14 注入 review_asset（该席描述/关注点 + 本版 findings/risks/evidence）+ 该席 persona；
//   - 无资产（免费/未评审/上传）：回退 seat persona + 简历 + 岗位，明确不得编造评审发现；
//   - 绝不按账号取「最近一份 reported」深挖——那会把 A 版简历的问题带进 B 版的面试。
package interview

import (
	"database/sql"
	"encoding/json"
	"strings"

	"pivotpath/server/internal/reviewasset"
)

// historyIDFromRequest 本场选中的简历版本（resume_id 优先，兼容 v4.5 resume_history_id）。
// 快面（无简历）返回空 → 无资产回退。
func historyIDFromRequest(req CreateRequest) string {
	id := strings.TrimSpace(req.ResumeID)
	if id == "" {
		id = strings.TrimSpace(req.ResumeHistoryID)
	}
	return id
}

// noReviewAssetText 无资产时的明确口径（写进 S14，禁止编造）。
func noReviewAssetText(seat string) string {
	return "本场没有该简历版本的评审资产（免费/未评审/上传版本）：只按「" + SeatDisplay(seat) +
		"」的席位镜头 + 简历 + 目标岗位出题；不得编造评审发现、不得引用不存在的评审报告，也不得引用其他简历版本的评审内容。"
}

// reviewAssetDigest 读取本场简历版本的资产并生成所选主面试官的 ReviewDigest。
// 旧版本（r28 之前生成、尚无资产）在这里做一次懒回填（只从 rewrite/variant 确定性来源推导）。
// 返回 (摘要文本, 资产 id, 本版问题数)；无资产返回空文本。
func (s *Service) reviewAssetDigest(accountID, historyID, seat string) (string, string, int) {
	if s.DB == nil || strings.TrimSpace(accountID) == "" || strings.TrimSpace(historyID) == "" {
		return "", "", 0
	}
	a, err := reviewasset.GetByHistory(s.DB, accountID, historyID)
	if err == sql.ErrNoRows {
		if _, eerr := reviewasset.EnsureForHistory(s.DB, accountID, historyID); eerr == nil {
			a, err = reviewasset.GetByHistory(s.DB, accountID, historyID)
		}
	}
	if err != nil || a == nil {
		return "", "", 0
	}
	text, _ := reviewasset.DigestText(a, seat)
	return strings.TrimSpace(text), a.ID, len(a.Findings())
}

// reviewAssetMeta 本场版本对应的资产 id / 问题数（报告/历史投影；无资产为空/0）。
func (s *Service) reviewAssetMeta(accountID, historyID string) (string, int) {
	if s.DB == nil || strings.TrimSpace(accountID) == "" || strings.TrimSpace(historyID) == "" {
		return "", 0
	}
	var id, findings string
	if err := s.DB.QueryRow(`SELECT id, COALESCE(findings_json,'[]') FROM review_assets WHERE account_id=? AND history_id=?`,
		accountID, historyID).Scan(&id, &findings); err != nil {
		return "", 0
	}
	var arr []any
	_ = json.Unmarshal([]byte(findings), &arr)
	return id, len(arr)
}

// reviewAssetMetaBySession 会话详情/房间视图用：按 session 的 account + resume_history_id 反查资产。
func (s *Service) reviewAssetMetaBySession(sid string) (string, int) {
	if s.DB == nil || strings.TrimSpace(sid) == "" {
		return "", 0
	}
	var accountID, historyID string
	if err := s.DB.QueryRow(`SELECT account_id, COALESCE(resume_history_id,'') FROM interview_sessions WHERE id=?`,
		sid).Scan(&accountID, &historyID); err != nil {
		return "", 0
	}
	return s.reviewAssetMeta(accountID, historyID)
}
