package resume

// quota.go — v7.1 配额/层级适配层（r11）。
//
// 单一事实源已移到 internal/entitlements：本文件只保留 resume.Service 的薄委托，
// 禁止再在这里写 cap 或 wallet SQL（review/diag/align/direction 全部走
// entitlements.Consume → quota.<tier>.<feature>_per_month/_per_day/_total）。

import (
	"crypto/sha256"
	"encoding/hex"

	"pivotpath/server/internal/cfgval"
	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/entitlements"
)

// sha256Hex 内容指纹（review hash / prompt checksum 用）。
func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// ent 配额服务（测试里直接构造 Service 字面量时懒建，生产由 New 注入同一实例）。
func (s *Service) ent() *entitlements.Service {
	if s.Ent != nil {
		return s.Ent
	}
	return entitlements.New(s.DB)
}

// Tier 当前层级（free|brag|standard）；唯一实现委托 entitlements.Tier，不复制逻辑。
func (s *Service) Tier(accountID string) (string, error) {
	return s.ent().Tier(accountID)
}

// cfgInt 读 config_items 数值（缺键 → catalog 默认 → def）。
func (s *Service) cfgInt(key string, def int) int {
	if _, ok := configcatalog.DefaultFor(key); ok {
		return cfgval.IntCat(s.DB, key, def)
	}
	return cfgval.Int(s.DB, key, def)
}

// Remaining 剩余额度（首页/状态展示用）。
func (s *Service) Remaining(accountID, feature string) int {
	return s.ent().Remaining(accountID, feature)
}

// QuotaStatus 配额状态（接口展示用）。
func (s *Service) QuotaStatus(accountID, feature string) entitlements.Decision {
	return s.ent().Status(accountID, feature)
}

// EnsureV71Config 写入 v7.1 默认配置（幂等；不覆盖已有值）。
// 默认值/键目录唯一来源：internal/configcatalog（启动种子与缺省回退共用）。
func (s *Service) EnsureV71Config() int {
	return configcatalog.SeedStartup(s.DB)
}
