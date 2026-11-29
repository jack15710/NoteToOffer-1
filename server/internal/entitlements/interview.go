// interview.go — r26 面试权益（完整面试 / 快面 / 面试包）唯一解析与扣减入口。
//
// 产品口径（用户 2026-11-17 拍板）：
//   - 面试额度是 catalog.skus.grants 的配置项：interview_full（完整面试）、
//     interview_quick（3 分钟快面）；旧键 interview 仅作 full 别名兼容；
//   - 有 active SKU 且配置了面试额度时，SKU 额度优先，**不与免费终身 1 次叠加**
//     （brag_* 显式 interview_full:0 即表示不含完整面试，不会回退免费次数）；
//   - 无 SKU / free 才回退免费额度：完整 1 次 + 快面 1 次（终身）；
//   - 开始即扣：Create 在参数/简历/方向校验通过后、出题前调用 ConsumeInterview，
//     ledger ref_id = session_id（同一 session 重进不重复扣）；中途放弃/失败不退款；
//   - 面试包（interview_pack 钱包，lifetime credits）只抵扣完整面试，快面不消耗包；
//   - 钱包/账本沿用 quota_wallets + quota_ledger_entries（与 r20 interview_pack 一致），
//     (account,kind,ref,reason) 唯一键同时承担“同 session 幂等”与失败可审计。
package entitlements

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"pivotpath/server/internal/cfgval"
	"pivotpath/server/internal/configcatalog"
)

// 面试权益来源。
// UnitsPerInterview 1 次面试 = 2 个半次单位（r72 钱包内部整数）。
const UnitsPerInterview = 2

const (
	InterviewSourceSKU  = "sku"
	InterviewSourceFree = "free"
	InterviewSourcePack = "pack"
)

// 面试钱包 kind（沿用 quota_wallets.kind 文本；与旧 interview_pack 账本同一套表）。
const (
	walletInterviewFull      = FeatureInterviewFull
	walletInterviewQuick     = FeatureInterviewQuick
	walletInterviewFullFree  = FeatureInterviewFull + "_free"
	walletInterviewQuickFree = FeatureInterviewQuick + "_free"
	walletInterviewPack      = FeatureInterviewPack
)

// InterviewGrant 单项面试额度（可直接 JSON 下发：remaining/limit/source 三件套）。
type InterviewGrant struct {
	Feature   string `json:"feature"`       // interview_full | interview_quick
	Source    string `json:"source"`        // sku | free
	SKU       string `json:"sku,omitempty"` // source=sku 时生效的权益 SKU
	Limit     int    `json:"limit"`         // 本周期上限（0=不含）
	Remaining int    `json:"remaining"`     // 本周期剩余
	Period    string `json:"period"`        // month | lifetime
	ExpiresAt string `json:"expires_at,omitempty"`

	walletKind string // 内部：quota_wallets.kind
}

// InterviewEntitlement 账号面试权益全景（Create/Quota/付费墙共用）。
type InterviewEntitlement struct {
	Tier     string         `json:"tier"`
	Source   string         `json:"source"` // sku | free（包只出现在 pack_left）
	SKU      string         `json:"sku,omitempty"`
	Full     InterviewGrant `json:"full"`
	Quick    InterviewGrant `json:"quick"`
	PackLeft int            `json:"pack_left"`
}

// RemainingOf 取 kind 对应的 grant（kind=full|quick；未知按 full）。
func (e InterviewEntitlement) RemainingOf(feature string) int {
	if feature == FeatureInterviewQuick {
		return e.Quick.Remaining
	}
	return e.Full.Remaining
}

// InterviewFeatureFor 模式 → 权益 feature（quick=快面，其余=完整面试）。
func InterviewFeatureFor(mode string) string {
	if strings.EqualFold(strings.TrimSpace(mode), "quick") {
		return FeatureInterviewQuick
	}
	return FeatureInterviewFull
}

// ResolveInterview 解析账号当前生效的面试权益（只读；不改钱包）。
func (s *Service) ResolveInterview(accountID string) InterviewEntitlement {
	ent := InterviewEntitlement{Tier: "free", Source: InterviewSourceFree}
	if s.DB == nil {
		ent.Full = freeGrant(FeatureInterviewFull, 1*UnitsPerInterview)
		ent.Quick = freeGrant(FeatureInterviewQuick, 1*UnitsPerInterview)
		return ent
	}
	tier, err := s.Tier(accountID)
	if err != nil {
		tier = "free"
	}
	ent.Tier = tier

	// 生效权益行（先取完并关闭 rows，再读 catalog——与 activeEntitlements 的池纪律一致）。
	ents, _ := s.activeEntitlements(accountID)
	now := time.Now().UTC().Format(time.RFC3339)
	items := s.catalogSKUs()
	best := -1
	var govSku string
	var govFull, govQuick int
	var govExpiry string
	for _, e := range ents {
		if e.exp != "" && e.exp < now {
			continue
		}
		def, ok := matchCatalogSKU(items, e.sku)
		if !ok {
			// 旧 gray 权益行（std_invite_30d 等）没有独立目录项：按旧 gray_sku 配置兜底。
			if g, isGray := s.legacyGrayGrants(e.sku); isGray {
				full, hasFull, quick, hasQuick := grayInterviewGrants(g)
				if !hasFull && !hasQuick {
					continue
				}
				rank := 3
				if rank > best {
					best, govSku, govFull, govQuick, govExpiry = rank, e.sku, full, quick, e.exp
				}
			}
			continue
		}
		// one_off 商品（interview_pack）不是订阅额度，只作为包余额计数（见 packLeft）。
		if def.Kind == "one_off" {
			continue
		}
		full, hasFull, quick, hasQuick := interviewGrantsOf(def)
		if !hasFull && !hasQuick {
			continue
		}
		rank := skuTierRank(def)
		if rank > best || (rank == best && laterExpiry(e.exp, govExpiry)) {
			best, govSku, govFull, govQuick, govExpiry = rank, e.sku, full, quick, e.exp
		}
	}

	if best >= 0 {
		ent.Source = InterviewSourceSKU
		ent.SKU = govSku
		ent.Full = s.grantStatus(accountID, FeatureInterviewFull, walletInterviewFull, PeriodMonth, govSku, govExpiry, govFull)
		ent.Quick = s.grantStatus(accountID, FeatureInterviewQuick, walletInterviewQuick, PeriodMonth, govSku, govExpiry, govQuick)
	} else {
		// r90：免费终身面试额度默认 50（测试期不设墙；线上以 config_items 为准）。
		freeFull := cfgval.Int(s.DB, "quota.free.interview_full_total", 50) * UnitsPerInterview
		freeQuick := cfgval.Int(s.DB, "quota.free.interview_quick_total", 50) * UnitsPerInterview
		ent.Full = s.grantStatus(accountID, FeatureInterviewFull, walletInterviewFullFree, PeriodLifetime, "", "", freeFull)
		ent.Quick = s.grantStatus(accountID, FeatureInterviewQuick, walletInterviewQuickFree, PeriodLifetime, "", "", freeQuick)
	}
	ent.PackLeft = s.InterviewPackLeft(accountID)
	return ent
}

// Resolve 面试权益解析的简写（与 ResolveInterview 同义；Consume/Remaining 见
// ConsumeInterview/InterviewRemaining——旧 Consume/Remaining 是通用配额签名，不能重载）。
func (s *Service) Resolve(accountID string) InterviewEntitlement {
	return s.ResolveInterview(accountID)
}

// InterviewRemaining 某项面试权益的剩余次数（0=不可用）。
func (s *Service) InterviewRemaining(accountID, feature string) int {
	return s.ResolveInterview(accountID).RemainingOf(feature)
}

// InterviewPackLeft 面试包剩余（与旧 /api/interview/pack 同源的口径）：
// 旧 entitlement 行数 × 每包场次 − 旧 interview_pack_use 已用 + lifetime 钱包余额。
func (s *Service) InterviewPackLeft(accountID string) int {
	if s.DB == nil {
		return 0
	}
	var packs, used, credits int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id=? AND sku=? AND active=1`,
		accountID, walletInterviewPack).Scan(&packs)
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(-delta),0) FROM ledger_entries WHERE account_id=? AND kind='interview_pack_use'`, accountID).Scan(&used)
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(balance),0) FROM quota_wallets WHERE account_id=? AND kind=? AND period_start='lifetime'`,
		accountID, walletInterviewPack).Scan(&credits)
	if credits < 0 {
		credits = 0
	}
	left := packs*s.PackSize()*UnitsPerInterview + credits - used
	if left < 0 {
		left = 0
	}
	return left
}

// ConsumeInterview 兼容旧调用：扣 1 次（=2 半次单位）。
func (s *Service) ConsumeInterview(accountID, feature, ref string) (InterviewEntitlement, bool, error) {
	return s.ConsumeInterviewUnits(accountID, feature, ref, UnitsPerInterview)
}

// ConsumeInterviewUnits 事务内扣 units 个半次单位并绑定 ref（session_id）。
// 返回扣减后的权益快照 + already（同一 ref 已扣过，未再扣）。
func (s *Service) ConsumeInterviewUnits(accountID, feature, ref string, units int) (InterviewEntitlement, bool, error) {
	if feature != FeatureInterviewFull && feature != FeatureInterviewQuick {
		return InterviewEntitlement{}, false, &Error{Code: CodeFeatureDisabled, Feature: feature,
			Message: "未知的面试权益类型: " + feature}
	}
	ref = strings.TrimSpace(ref)
	if units <= 0 {
		units = UnitsPerInterview
	}
	if ref == "" {
		return InterviewEntitlement{}, false, &Error{Code: CodeQuotaExceeded, Feature: feature, Message: "缺少会话标识，无法扣减面试权益"}
	}
	if s.DB == nil {
		return InterviewEntitlement{}, false, &Error{Code: CodePaywallRequired, Feature: feature, Message: "面试权益不可用"}
	}
	// 同一 session 重进 / 重试：ledger 已有本 ref 的 spend → 不重复扣。
	if _, ok := s.InterviewChargeOf(accountID, ref); ok {
		return s.ResolveInterview(accountID), true, nil
	}
	ent := s.ResolveInterview(accountID)

	var bucket InterviewGrant
	useLegacyPack := false
	switch feature {
	case FeatureInterviewQuick:
		if ent.Quick.Remaining <= 0 {
			return ent, false, s.interviewQuotaError(ent, feature)
		}
		bucket = ent.Quick
	case FeatureInterviewFull:
		// 有 SKU：SKU 额度优先；额度用尽后再用已购买的面试包，不再回退免费次数。
		// 无 SKU（free）：先用已购买的面试包，再回退免费终身 1 次（与 r25 前“包优先”一致）。
		if ent.Source == InterviewSourceSKU {
			if ent.Full.Remaining > 0 {
				bucket = ent.Full
			} else if ent.PackLeft >= units {
				useLegacyPack = s.packWalletBalance(accountID) == 0
				bucket = InterviewGrant{Feature: FeatureInterviewFull, Source: InterviewSourcePack,
					Limit: ent.PackLeft, Remaining: ent.PackLeft, Period: PeriodLifetime, walletKind: walletInterviewPack}
			}
		} else {
			if ent.PackLeft >= units {
				useLegacyPack = s.packWalletBalance(accountID) == 0
				bucket = InterviewGrant{Feature: FeatureInterviewFull, Source: InterviewSourcePack,
					Limit: ent.PackLeft, Remaining: ent.PackLeft, Period: PeriodLifetime, walletKind: walletInterviewPack}
			} else if ent.Full.Remaining > 0 {
				bucket = ent.Full
			}
		}
		if bucket.Remaining <= 0 {
			return ent, false, s.interviewQuotaError(ent, feature)
		}
	}

	if bucket.Remaining < units {
		return ent, false, s.interviewQuotaError(ent, feature)
	}
	if err := s.chargeInterviewBucket(accountID, ref, bucket, useLegacyPack, units); err != nil {
		return ent, false, err
	}
	return s.ResolveInterview(accountID), false, nil
}

// InterviewChargeOf 读某 ref（session_id）的面试扣减记录（审计/报告 source 用）。
func (s *Service) InterviewChargeOf(accountID, ref string) (string, bool) {
	if s.DB == nil || strings.TrimSpace(ref) == "" {
		return "", false
	}
	var kind string
	err := s.DB.QueryRow(`SELECT kind FROM quota_ledger_entries
		WHERE account_id=? AND ref_id=? AND reason='spend'
		  AND kind IN (?,?,?,?,?)
		LIMIT 1`, accountID, ref,
		walletInterviewFull, walletInterviewQuick, walletInterviewFullFree, walletInterviewQuickFree, walletInterviewPack).Scan(&kind)
	if err != nil {
		return "", false
	}
	return kind, true
}

// RefundInterview 建场失败回滚一次已扣的面试权益（用户拍板：这是**唯一**允许退款的路径；幂等）。
// 只退 Create 在落库前失败的那一次；正常开局后中途放弃/内容为 0 都不退。
func (s *Service) RefundInterview(accountID, feature, ref string) {
	ref = strings.TrimSpace(ref)
	if s.DB == nil || ref == "" {
		return
	}
	kind, ok := s.InterviewChargeOf(accountID, ref)
	if !ok {
		return
	}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.DB.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	units := UnitsPerInterview
	_ = tx.QueryRow(`SELECT COALESCE(-delta,?) FROM quota_ledger_entries
		WHERE account_id=? AND kind=? AND ref_id=? AND reason='spend' LIMIT 1`, units, accountID, kind, ref).Scan(&units)
	if units <= 0 {
		units = UnitsPerInterview
	}
	res, err := tx.Exec(`INSERT OR IGNORE INTO quota_ledger_entries(account_id,kind,delta,reason,ref_id,created_at)
		VALUES(?,?,?,'refund',?,?)`, accountID, kind, units, ref, nowStr)
	if err != nil {
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return // 已退过
	}
	if kind == walletInterviewPack {
		var bal int
		_ = tx.QueryRow(`SELECT COALESCE(SUM(-delta),0) FROM ledger_entries WHERE account_id=? AND kind='interview_pack_use'`, accountID).Scan(&bal)
		_, _ = tx.Exec(`INSERT INTO ledger_entries(account_id,kind,delta,balance_after,ref_id,note,created_at)
			VALUES(?,?,?,?,?,?,?)`, accountID, "interview_pack_use", units, bal+units, ref, "建场失败退回", nowStr)
	} else {
		// 钱包余额 +1（不超过 cap；免费/月额度都适用）。
		_, _ = tx.Exec(`UPDATE quota_wallets SET balance=CASE WHEN balance+?>cap THEN cap ELSE balance+? END, updated_at=?
			WHERE account_id=? AND kind=?`, units, units, nowStr, accountID, kind)
	}
	_ = tx.Commit()
}

/* ---------- 内部 ---------- */

func freeGrant(feature string, limit int) InterviewGrant {
	if limit < 0 {
		limit = 0
	}
	return InterviewGrant{Feature: feature, Source: InterviewSourceFree, Limit: limit, Remaining: limit,
		Period: PeriodLifetime, walletKind: feature + "_free"}
}

// grantStatus 读钱包余额并把 cap 热变按差额投影（只读，不写钱包）。
func (s *Service) grantStatus(accountID, feature, kind, period, sku, expiry string, limit int) InterviewGrant {
	if limit < 0 {
		limit = 0
	}
	g := InterviewGrant{Feature: feature, Source: InterviewSourceSKU, SKU: sku, Limit: limit,
		Remaining: limit, Period: period, ExpiresAt: expiry, walletKind: kind}
	if strings.HasPrefix(kind, feature+"_free") {
		g.Source = InterviewSourceFree
		g.SKU = ""
		g.ExpiresAt = ""
	}
	if s.DB == nil || limit == 0 {
		g.Remaining = 0
		return g
	}
	var bal, oldCap int
	err := s.DB.QueryRow(`SELECT balance,cap FROM quota_wallets WHERE account_id=? AND kind=? AND period_start=?`,
		accountID, kind, periodStart(period, time.Now().UTC())).Scan(&bal, &oldCap)
	if err == sql.ErrNoRows {
		g.Remaining = limit
		return g
	}
	if err != nil {
		g.Remaining = 0
		return g
	}
	if oldCap != limit {
		bal += limit - oldCap
	}
	if bal < 0 {
		bal = 0
	}
	if bal > limit {
		bal = limit
	}
	g.Remaining = bal
	return g
}

// chargeInterviewBucket 事务内扣减一个额度桶：
//  1. 先以 (account,kind,ref,'spend') 唯一键插入 ledger——已存在 = 同 session 已扣，直接返回；
//  2. 钱包行 ensure（cap 热变按差额调整）→ balance-1（>0 才算）；
//  3. 旧 entitlement 面试包（无钱包行）走 ledger_entries interview_pack_use 记账。
func (s *Service) chargeInterviewBucket(accountID, ref string, g InterviewGrant, legacyPack bool, units int) error {
	if units <= 0 {
		units = UnitsPerInterview
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	tx, err := s.DB.Begin()
	if err != nil {
		return &Error{Code: CodeQuotaExceeded, Feature: g.Feature, Message: "面试权益扣减失败，请重试"}
	}
	defer tx.Rollback()

	// 幂等：同一 ref 已有 spend → 回滚本次，按“已扣”处理（调用方已提前查过一次，防并发）。
	res, err := tx.Exec(`INSERT OR IGNORE INTO quota_ledger_entries(account_id,kind,delta,reason,ref_id,created_at)
		VALUES(?,?,?,?,?,?)`, accountID, g.walletKind, -units, "spend", ref, nowStr)
	if err != nil {
		return &Error{Code: CodeQuotaExceeded, Feature: g.Feature, Message: "面试权益扣减失败，请重试"}
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil // 已扣过：不再扣钱包
	}

	if g.Source == InterviewSourcePack && legacyPack {
		var balanceAfter int
		_ = tx.QueryRow(`SELECT COALESCE(SUM(-delta),0) FROM ledger_entries WHERE account_id=? AND kind='interview_pack_use'`, accountID).Scan(&balanceAfter)
		if _, err := tx.Exec(`INSERT INTO ledger_entries(account_id,kind,delta,balance_after,ref_id,note,created_at)
			VALUES(?,?,?,?,?,?,?)`, accountID, "interview_pack_use", -units, balanceAfter-units, ref, "面试包扣次", nowStr); err != nil {
			return &Error{Code: CodeQuotaExceeded, Feature: g.Feature, Message: "面试包扣减失败，请重试"}
		}
		return tx.Commit()
	}

	if g.Source == InterviewSourcePack {
		// lifetime credits：cap 不因单次消耗改变。
		var capN int
		err := tx.QueryRow(`SELECT cap FROM quota_wallets WHERE account_id=? AND kind=? AND period_start='lifetime'`,
			accountID, g.walletKind).Scan(&capN)
		if err != nil {
			return &Error{Code: CodeQuotaExceeded, Feature: g.Feature, Message: "面试包次数不足，请先在付费墙购买面试包"}
		}
		res, err := tx.Exec(`UPDATE quota_wallets SET balance=balance-?, updated_at=?
			WHERE account_id=? AND kind=? AND period_start='lifetime' AND balance>=?`,
			units, nowStr, accountID, g.walletKind, units)
		if err != nil {
			return &Error{Code: CodeQuotaExceeded, Feature: g.Feature, Message: "面试包扣减失败，请重试"}
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return &Error{Code: CodeQuotaExceeded, Feature: g.Feature, Message: "面试包次数不足，请先在付费墙购买面试包"}
		}
		return tx.Commit()
	}

	period := periodStart(g.Period, now)
	bal, err := ensureWallet(tx, accountID, g.walletKind, period, g.Limit, now)
	if err != nil {
		return &Error{Code: CodeQuotaExceeded, Feature: g.Feature, Message: "面试权益读取失败，请重试"}
	}
	if bal < units {
		return &Error{Code: CodeQuotaExceeded, Feature: g.Feature, Limit: g.Limit, Used: g.Limit,
			Message: fmt.Sprintf("%s额度不足（%s 剩 %d/%d 半次单位）", FeatureLabel(g.Feature), periodName(g.Period), bal, g.Limit)}
	}
	if _, err := tx.Exec(`UPDATE quota_wallets SET balance=balance-?, updated_at=?
		WHERE account_id=? AND kind=? AND period_start=? AND balance>=?`,
		units, nowStr, accountID, g.walletKind, period, units); err != nil {
		return &Error{Code: CodeQuotaExceeded, Feature: g.Feature, Message: "面试权益扣减失败，请重试"}
	}
	return tx.Commit()
}

func (s *Service) packWalletBalance(accountID string) int {
	var bal int
	_ = s.DB.QueryRow(`SELECT COALESCE(balance,0) FROM quota_wallets
		WHERE account_id=? AND kind=? AND period_start='lifetime'`, accountID, walletInterviewPack).Scan(&bal)
	if bal < 0 {
		return 0
	}
	return bal
}

func (s *Service) interviewQuotaError(ent InterviewEntitlement, feature string) error {
	code := CodeQuotaExceeded
	if ent.Tier == "free" && ent.Source == InterviewSourceFree {
		code = CodePaywallRequired
	}
	msg := fmt.Sprintf("面试额度已用完（完整面试 %d/%d · 快面 %d/%d）——面试包/邀请名额可在付费墙查看；开始后消耗 1 次，中途退出不退",
		ent.Full.Remaining, ent.Full.Limit, ent.Quick.Remaining, ent.Quick.Limit)
	if ent.Source == InterviewSourceSKU {
		msg = fmt.Sprintf("%s额度已用完（完整面试 %d/%d · 快面 %d/%d）——可在付费墙购买面试包；开始后消耗 1 次，中途退出不退",
			ent.SKU, ent.Full.Remaining, ent.Full.Limit, ent.Quick.Remaining, ent.Quick.Limit)
	}
	return &Error{Code: code, Feature: feature, Tier: ent.Tier, Limit: ent.Full.Limit + ent.Quick.Limit,
		Used: (ent.Full.Limit - ent.Full.Remaining) + (ent.Quick.Limit - ent.Quick.Remaining), Message: msg}
}

func (s *Service) catalogSKUs() []configcatalog.CatalogSKU {
	items, source, _ := configcatalog.LoadCatalogSKUsWithSource(s.DB)
	if source != "config_items" {
		return configcatalog.DefaultCatalogSKUs()
	}
	return items
}

func matchCatalogSKU(items []configcatalog.CatalogSKU, sku string) (configcatalog.CatalogSKU, bool) {
	sku = strings.ToLower(strings.TrimSpace(sku))
	if sku == "" {
		return configcatalog.CatalogSKU{}, false
	}
	var best configcatalog.CatalogSKU
	bestLen := -1
	for _, it := range items {
		id := strings.ToLower(it.ID)
		if sku == id || strings.HasPrefix(sku, id+"_") {
			if len(id) > bestLen {
				best, bestLen = it, len(id)
			}
		}
	}
	return best, bestLen >= 0
}

// interviewGrantsOf 读目录某个 SKU 的面试额度：interview_full 优先，旧 interview 作 full 别名；
// hasFull/hasQuick 表示“目录显式配置过”（值为 0 也算配置——brag 的 full:0 不得回退免费）。
func interviewGrantsOf(it configcatalog.CatalogSKU) (full int, hasFull bool, quick int, hasQuick bool) {
	if n, ok := it.Grants[FeatureInterviewFull]; ok {
		full, hasFull = n, true
	} else if n, ok := it.Grants[legacyInterviewGrant]; ok {
		full, hasFull = n, true
	}
	if n, ok := it.Grants[FeatureInterviewQuick]; ok {
		quick, hasQuick = n, true
	}
	if full < 0 {
		full = 0
	}
	if quick < 0 {
		quick = 0
	}
	return full * UnitsPerInterview, hasFull, quick * UnitsPerInterview, hasQuick
}

func grayInterviewGrants(g configcatalog.GraySKU) (full int, hasFull bool, quick int, hasQuick bool) {
	if n, ok := g.Grant(FeatureInterviewFull); ok {
		full, hasFull = n, true
	} else if n, ok := g.Grant(legacyInterviewGrant); ok {
		full, hasFull = n, true
	}
	if n, ok := g.Grant(FeatureInterviewQuick); ok {
		quick, hasQuick = n, true
	}
	if full < 0 {
		full = 0
	}
	if quick < 0 {
		quick = 0
	}
	return full * UnitsPerInterview, hasFull, quick * UnitsPerInterview, hasQuick
}

// legacyGrayGrants 历史邀请权益行（std_invite_30d 等）没有独立目录项时的兜底。
func (s *Service) legacyGrayGrants(sku string) (configcatalog.GraySKU, bool) {
	lower := strings.ToLower(strings.TrimSpace(sku))
	if lower == "" {
		return configcatalog.GraySKU{}, false
	}
	ids := configcatalog.GraySKUCompatibleIDs(s.DB)
	for _, id := range ids {
		id = strings.ToLower(strings.TrimSpace(id))
		if id != "" && (lower == id || strings.HasPrefix(lower, id+"_")) {
			return configcatalog.LoadGraySKU(s.DB), true
		}
	}
	return configcatalog.GraySKU{}, false
}

func skuTierRank(it configcatalog.CatalogSKU) int {
	switch strings.ToLower(strings.TrimSpace(it.Tier)) {
	case "standard":
		return 3
	case "brag":
		return 2
	case "pack":
		return 1
	}
	if it.Kind == "invite" {
		return 3
	}
	return 0
}

func laterExpiry(a, b string) bool {
	if strings.TrimSpace(a) == "" {
		return true // 永久权益优先
	}
	if strings.TrimSpace(b) == "" {
		return false
	}
	return a > b
}
