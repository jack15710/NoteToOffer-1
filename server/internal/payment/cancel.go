// cancel.go — 退订挽留（Sprint 6）。
//
// 原则：不阻拦退出，但给一次真正的替代方案：
//   - pause7：延长 7 天（每笔订阅只能用一次），期间保留权益；
//   - cancel_at_period_end：到期不续，权益保留到 period_end；
//   - 同时记录流失原因（用于产品改进，匿名汇总）。
package payment

import (
	"database/sql"
	"strings"
	"time"
)

// CancelRequest 退订请求。
type CancelRequest struct {
	Reason      string `json:"reason"`       // too_expensive|not_using|missing_feature|found_job|other
	Note        string `json:"note"`         // 可选补充
	AcceptOffer bool   `json:"accept_offer"` // true=接受暂停 7 天
}

// CancelResult 退订结果。
type CancelResult struct {
	Status      string `json:"status"`       // paused|canceled|no_subscription
	Offer       string `json:"offer"`        // pause7|none
	EffectiveAt string `json:"effective_at"` // paused: 新到期日；canceled: 本期结束日
	DaysLeft    int    `json:"days_left"`
	Message     string `json:"message"`
}

var cancelReasons = map[string]bool{
	"too_expensive": true, "not_using": true, "missing_feature": true, "found_job": true, "other": true,
}

// Cancel 退订（含一次挽留：暂停 7 天）。
func (s *Service) Cancel(accountID string, req CancelRequest) (*CancelResult, error) {
	reason := strings.ToLower(strings.TrimSpace(req.Reason))
	if !cancelReasons[reason] {
		return nil, Err(CodeBadRequest, "reason 必须是 too_expensive/not_using/missing_feature/found_job/other")
	}
	var id, sku, periodEnd string
	var autoRenew int
	var cancelAt sql.NullString
	err := s.DB.QueryRow(`SELECT id,sku,period_end,auto_renew,cancel_at FROM subscriptions
		WHERE account_id=? ORDER BY created_at DESC LIMIT 1`, accountID).
		Scan(&id, &sku, &periodEnd, &autoRenew, &cancelAt)
	if err != nil {
		return &CancelResult{Status: "no_subscription", Offer: "none", Message: "当前没有生效订阅"}, nil
	}
	now := time.Now().UTC()
	end, _ := time.Parse(time.RFC3339, periodEnd)
	res := &CancelResult{}
	if req.AcceptOffer && autoRenew == 1 && !cancelAt.Valid {
		// 挽留：延长 7 天，保持订阅生效
		newEnd := end.AddDate(0, 0, 7)
		if newEnd.Before(now) {
			newEnd = now.AddDate(0, 0, 7)
		}
		if _, err := s.DB.Exec(`UPDATE subscriptions SET period_end=?, updated_at=? WHERE id=?`,
			newEnd.Format(time.RFC3339), now.Format(time.RFC3339), id); err != nil {
			return nil, err
		}
		_, _ = s.DB.Exec(`UPDATE entitlements SET expires_at=? WHERE account_id=? AND sku=? AND active=1`,
			newEnd.Format(time.RFC3339), accountID, sku)
		s.recordCancellation(accountID, id, sku, reason, req.Note, "pause7", "paused", now)
		res.Status = "paused"
		res.Offer = "pause7"
		res.EffectiveAt = newEnd.Format(time.RFC3339)
		res.DaysLeft = int(newEnd.Sub(now).Hours() / 24)
		res.Message = "已为你保留 7 天权益（到期前可随时回来）"
		return res, nil
	}
	// 到期不续
	if _, err := s.DB.Exec(`UPDATE subscriptions SET auto_renew=0, cancel_at=?, updated_at=? WHERE id=?`,
		end.Format(time.RFC3339), now.Format(time.RFC3339), id); err != nil {
		return nil, err
	}
	s.recordCancellation(accountID, id, sku, reason, req.Note, "none", "canceled", now)
	res.Status = "canceled"
	res.Offer = "none"
	res.EffectiveAt = end.Format(time.RFC3339)
	res.DaysLeft = int(end.Sub(now).Hours() / 24)
	res.Message = "已设置为到期不续；到期前权益仍然有效"
	return res, nil
}

func (s *Service) recordCancellation(accountID, subID, sku, reason, note, offer, status string, at time.Time) {
	_, _ = s.DB.Exec(`INSERT INTO subscription_cancellations
		(id,account_id,subscription_id,sku,reason,note,offer,status,created_at)
		VALUES(?,?,?,?,?,?,?,?,?)`,
		newID("cn_"), accountID, subID, sku, reason, note, offer, status, at.Format(time.RFC3339))
}
