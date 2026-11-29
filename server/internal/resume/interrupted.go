// interrupted.go — r133：重启后 running 僵尸清理（评审/重写）。
//
// 容器重启会杀掉 P1/P2 goroutine，DB 行永远停在 running，前端无限转圈且额度被占。
// 启动后立即扫一次，之后每 2 分钟扫一次：status='running' 且 created_at < now-15min
// → failed / error_code=INTERRUPTED，并按原失败路径退还配额（Refund 幂等）。
package resume

import (
	"log"
	"strings"
	"time"

	"pivotpath/server/internal/entitlements"
)

// InterruptedSweepResult 本轮清理计数（日志/测试用）。
type InterruptedSweepResult struct {
	Reviews  int
	Rewrites int
}

// StartInterruptedSweep 启动即扫一次，随后每 2 分钟扫一次（进程生命周期）。
func (s *Service) StartInterruptedSweep() {
	go func() {
		if _, err := s.SweepInterruptedRuns(15 * time.Minute); err != nil {
			log.Printf("[resume] interrupted sweep failed: %v", err)
		}
		t := time.NewTicker(2 * time.Minute)
		defer t.Stop()
		for range t.C {
			if _, err := s.SweepInterruptedRuns(15 * time.Minute); err != nil {
				log.Printf("[resume] interrupted sweep failed: %v", err)
			}
		}
	}()
}

// SweepInterruptedRuns 标记超过 olderThan 仍在 running 的评审/重写为失败并退额。
// 只更新仍为 running 的行（RowsAffected=1 才退款），并发安全且幂等。
func (s *Service) SweepInterruptedRuns(olderThan time.Duration) (InterruptedSweepResult, error) {
	var out InterruptedSweepResult
	if s == nil || s.DB == nil {
		return out, nil
	}
	if olderThan <= 0 {
		olderThan = 15 * time.Minute
	}
	now := time.Now().UTC()
	cutoff := now.Add(-olderThan).Format(time.RFC3339)
	done := now.Format(time.RFC3339)

	type reviewRow struct {
		id, accountID, kind string
		quotaCounted        int
	}
	reviewRows := []reviewRow{}
	rows, err := s.DB.Query(`SELECT id,account_id,kind,quota_counted FROM review_runs
		WHERE status='running' AND created_at < ?`, cutoff)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var r reviewRow
		if rows.Scan(&r.id, &r.accountID, &r.kind, &r.quotaCounted) == nil {
			reviewRows = append(reviewRows, r)
		}
	}
	rows.Close()
	for _, r := range reviewRows {
		res, uerr := s.DB.Exec(`UPDATE review_runs SET status='failed', error=?, error_code='INTERRUPTED',
			error_detail=?, completed_at=? WHERE id=? AND status='running'`,
			"服务重启导致评审中断，请重新发起", "服务重启导致评审中断，请重新发起", done, r.id)
		if uerr != nil {
			return out, uerr
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		switch {
		case r.quotaCounted == 2:
			s.ent().RefundReviewPack(r.accountID, r.id)
		case r.quotaCounted == 1:
			feature := entitlements.FeatureReview
			switch r.kind {
			case "diag":
				feature = entitlements.FeatureDiag
			case "align":
				feature = entitlements.FeatureAlign
			}
			s.ent().Refund(r.accountID, feature, r.id)
		}
		out.Reviews++
	}

	type rewriteRow struct {
		id, accountID string
		quotaCounted  int
	}
	rewriteRows := []rewriteRow{}
	rows, err = s.DB.Query(`SELECT id,account_id,quota_counted FROM rewrite_runs
		WHERE status='running' AND created_at < ?`, cutoff)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var r rewriteRow
		if rows.Scan(&r.id, &r.accountID, &r.quotaCounted) == nil {
			rewriteRows = append(rewriteRows, r)
		}
	}
	rows.Close()
	for _, r := range rewriteRows {
		res, uerr := s.DB.Exec(`UPDATE rewrite_runs SET status='failed', error=?, error_code='INTERRUPTED',
			error_detail=?, completed_at=? WHERE id=? AND status='running'`,
			"服务重启导致生成中断，请重新发起", "服务重启导致生成中断，请重新发起", done, r.id)
		if uerr != nil {
			return out, uerr
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		if r.quotaCounted == 1 {
			s.ent().Refund(r.accountID, entitlements.FeatureGenerate, r.id)
		}
		out.Rewrites++
	}

	if out.Reviews > 0 || out.Rewrites > 0 {
		log.Printf("[resume] interrupted sweep: reviews=%d rewrites=%d (older_than=%s)",
			out.Reviews, out.Rewrites, strings.TrimSpace(olderThan.String()))
	}
	return out, nil
}
