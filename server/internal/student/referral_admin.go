// referral_admin.go — 推荐奖励对账（后台）。
// 目的：推荐是「双方各得 AI 次数」的支出项，必须有账可对：谁邀请、谁兑换、奖励是否真的发放。
package student

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// ReferralRow 对账行（不含任何学生私文/邮箱）。
type ReferralRow struct {
	ID          string `json:"id"`
	Code        string `json:"code"`
	InviterAnon string `json:"inviter_anon"`
	InvitedAnon string `json:"invited_anon"`
	Status      string `json:"status"`
	RewardAI    int    `json:"reward_ai"`
	RewardSent  bool   `json:"reward_applied"`
	CreatedAt   string `json:"created_at"`
	RedeemedAt  string `json:"redeemed_at"`
}

// ReferralSummary 汇总。
type ReferralSummary struct {
	Issued   int `json:"issued"`
	Redeemed int `json:"redeemed"`
	Rewards  int `json:"rewards_applied"`
	RewardAI int `json:"ai_per_side"`
	TotalAI  int `json:"ai_granted_total"`
}

// ListReferrals 对账列表（status: all|issued|redeemed；limit 默认 100）。
func (s *Service) ListReferrals(status string, limit int) ([]ReferralRow, *ReferralSummary, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	status = strings.ToLower(strings.TrimSpace(status))
	where := ""
	args := []any{}
	if status == "issued" || status == "redeemed" {
		where = " WHERE status=?"
		args = append(args, status)
	}
	args = append(args, limit)
	rows, err := s.DB.Query(`SELECT id,code,inviter_account,invited_account,status,reward_applied,created_at,redeemed_at
		FROM referrals`+where+` ORDER BY created_at DESC LIMIT ?`, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := make([]ReferralRow, 0, limit)
	for rows.Next() {
		var r ReferralRow
		var applied int
		if err := rows.Scan(&r.ID, &r.Code, &r.InviterAnon, &r.InvitedAnon, &r.Status, &applied,
			&r.CreatedAt, &r.RedeemedAt); err != nil {
			return nil, nil, err
		}
		r.InviterAnon = refAnon(r.InviterAnon)
		if r.InvitedAnon != "" {
			r.InvitedAnon = refAnon(r.InvitedAnon)
		}
		r.RewardAI = s.ReferralRewardAI()
		r.RewardSent = applied == 1
		out = append(out, r)
	}
	sum := &ReferralSummary{RewardAI: s.ReferralRewardAI()}
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM referrals WHERE status='issued'`).Scan(&sum.Issued)
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM referrals WHERE status='redeemed'`).Scan(&sum.Redeemed)
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM referrals WHERE reward_applied=1`).Scan(&sum.Rewards)
	sum.TotalAI = sum.Rewards * sum.RewardAI * 2 // 双方各得
	return out, sum, nil
}


// refAnon 后台对账用的匿名 id（与学校 Console 的 anonID 同思路：不可逆、不暴露账户）。
func refAnon(accountID string) string {
	if accountID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("pivotpath-anon|" + accountID))
	return "stu_" + hex.EncodeToString(sum[:])[:10]
}
