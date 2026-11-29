// Package promo — r127 推广钱包（独立钱包：先扣赠送，再扣原配额）。
//
// 记账方式：append-only 流水；余额 = SUM(amount)。消耗写负数，退款写正数，均带幂等键。
package promo

import (
	"database/sql"
	"time"

	"pivotpath/server/internal/entitlements"
)

// KindOf 把权益特性映射成钱包类型；非推广覆盖的特性返回空串。
func KindOf(feature string) string {
	switch feature {
	case entitlements.FeatureAlign:
		return "align"
	case entitlements.FeatureDirection:
		return "direction"
	case entitlements.FeatureCoach:
		return "coach"
	}
	return ""
}

// Balance 返回某类权益余额。
func Balance(db *sql.DB, accountID, kind string) int {
	if db == nil || kind == "" {
		return 0
	}
	var n int
	_ = db.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM promo_grants WHERE account_id=? AND type=?`, accountID, kind).Scan(&n)
	return n
}

// Take 先从钱包扣 1 次；成功返回 true（调用方不再走原配额）。幂等：同一 ref+kind 只扣一次。
func Take(db *sql.DB, accountID, kind, ref string) bool {
	if db == nil || kind == "" {
		return false
	}
	if Balance(db, accountID, kind) <= 0 {
		return false
	}
	idem := "consume:" + kind + ":" + ref
	_, err := db.Exec(`INSERT INTO promo_grants(id,account_id,type,amount,source,ref,idempotency_key,created_at)
		VALUES(?,?,?,?,?,?,?,?)`,
		"pg_c_"+ref+"_"+kind, accountID, kind, -1, "consume", ref, idem,
		time.Now().UTC().Format(time.RFC3339))
	return err == nil
}

// Refund 退回一次钱包消耗（幂等）。
func Refund(db *sql.DB, accountID, kind, ref string) {
	if db == nil || kind == "" {
		return
	}
	_, _ = db.Exec(`INSERT OR IGNORE INTO promo_grants(id,account_id,type,amount,source,ref,idempotency_key,created_at)
		VALUES(?,?,?,?,?,?,?,?)`,
		"pg_r_"+ref+"_"+kind, accountID, kind, 1, "refund", ref, "refund:"+kind+":"+ref,
		time.Now().UTC().Format(time.RFC3339))
}
