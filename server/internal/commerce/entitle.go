// entitle.go — v5.0.0 FR-50-82 / QA-F11：权益检查中间件（三处统一入口）。
//
// 「看免费，导出付费」单一判定源（06 §2.2）：评审报告导出 / 面试报告导出 / 简历定稿导出 /
// 方向润色 / 面试名额五类检查全部走本文件函数——禁止调用方各自读 entitlements 拼判定
// （防墙位漂移成「隐形墙」，FR-50-83 墙位清单为唯一清单）。
//
// SKU 数值占位（README §1：定价待裁决）——本文件不涉金额；P50-06 付费墙按钮在 SKU
// 空缺时显示「即将推出」，此处只判「是否付费」。
package commerce

import (
	"time"
)

// paidTier 判定账号是否持有有效付费权益（pro/basic；过期行先收敛再计数）。
// View() 的 tier 推导同源逻辑收敛于此——三处检查共用（QA-F11 同函数断言依据）。
func (s *Service) hasActivePaid(accountID string) bool {
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.DB.Exec(`UPDATE entitlements SET active=0 WHERE account_id=? AND expires_at IS NOT NULL AND expires_at < ?`, accountID, now)
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM entitlements
		WHERE account_id=? AND active=1 AND (sku LIKE 'pro%' OR sku='basic')
		  AND (expires_at IS NULL OR expires_at >= ?)`, accountID, now).Scan(&n)
	return n > 0
}

// CanExport 导出墙统一判定（FR-50-81/83：评审报告/面试报告/简历定稿三类 + 方向导出同源）。
// 返回 ok=false 时 reason 为用户面文案（P50-06 统一墙头文案语义字段，QA-F06 断言）。
func (s *Service) CanExport(accountID, kind string) (bool, string) {
	if s.hasActivePaid(accountID) {
		return true, ""
	}
	subject := "报告"
	switch kind {
	case "review_report":
		subject = "报告"
	case "interview_report":
		subject = "报告"
	case "resume":
		subject = "简历定稿"
	case "direction":
		subject = "方向"
	}
	return false, subject + "已完整生成——付费解锁导出与面试额度（面试按 SKU 配置计次）"
}

// InterviewQuotaState 面试名额三态（快面/完整面试余量；免费漏斗 FR-50-47）。
// paid 恒 true（不限次，沿用日闸公平使用——日闸在 interview 域，权益层只判付费）。
func (s *Service) InterviewQuotaState(accountID string) (paid bool) {
	return s.hasActivePaid(accountID)
}

// DirectionPolishAllowed 方向润色额度（FR-50-29：免费=1 个降级润色方向；付费无限——
// 全部走降级模型，全功能模型只在首跑用一次）。
func (s *Service) DirectionPolishAllowed(accountID string) (paid bool) {
	return s.hasActivePaid(accountID)
}
