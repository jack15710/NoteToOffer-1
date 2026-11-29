// Package commerce 商业化域：SKU 校验 → 权益/订阅 → 账本（全部事务化，原子铁律）。
// MVP 支付形态：payment_mock=true 时 POST /api/purchase/mock 直接落账（真实 IAP 接入时换通道不改账本）。
// 注意：mock 仅限购买解锁域（账本/权益动线演示）——大模型调用无任何 mock，与本项目 v3.9.13 红线无关。
// v12 定价（钱途主线）：单档订阅。新玩家优惠 ¥9.9/月 终身锁价、按季度扣费（¥29.7/季，founding 名额内）；
// 恢复价 ¥29.9/月（¥89.7/季，锚点 anchor_pro_quarterly）。首次付费一次性全量交付 A/B 两版简历，不再分档。
package commerce

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/entitlements"
)

/* ---------- 模型 ---------- */

// Entitlement 权益（active=当前生效；expires_at NULL=永久）
type Entitlement struct {
	ID        string
	AccountID string
	SKU       string // basic | pro_quarterly | pro_yearly | campaign
	Source    string // iap | founding | grant
	Active    bool
	ExpiresAt *time.Time
	CreatedAt time.Time
}

// Subscription 订阅（自动续订；v9：订阅制自动续订、随时一键取消）
type Subscription struct {
	ID          string
	AccountID   string
	SKU         string // pro_quarterly | pro_yearly
	PeriodStart time.Time
	PeriodEnd   time.Time
	AutoRenew   bool
	CancelAt    *time.Time
	LockedPrice float64 // founding 锁价（0=非锁价）
}

/* ---------- 错误 ---------- */

type cErr struct {
	Code string
	Msg  string
}

func (e *cErr) Error() string { return e.Code + ": " + e.Msg }

func Err(code, msg string) error { return &cErr{Code: code, Msg: msg} }

// AsErr 提取业务错误码
func AsErr(err error) (code, msg string, ok bool) {
	if ce, is := err.(*cErr); is {
		return ce.Code, ce.Msg, true
	}
	return "", "", false
}

/* ---------- Service ---------- */

// Service 商业化服务
type Service struct {
	DB              *sql.DB
	SKUs            func() map[string]SKUInfo // 从配置解析的 SKU 目录（热更感知）
	PaymentMock     func() bool               // mock 购买通道开关（flags.payment_mock；真实 IAP 接入前置 false）
	FoundingCap     int                       // founding 名额（1000）
	QuarterlyPeriod time.Duration             // 季周期
	YearlyPeriod    time.Duration             // 年周期

	// v3.14.1 FR-A7 购买防刷（进程内存态；mock 单实例场景下足够）：
	// lastBuy：同账号同 SKU → 60s 去重窗内首次回执（重复请求原样返回 + already_owned=true）；
	// buyTimes：同账号 1 小时窗内购买时刻（限流 10 次，超限 429）。
	mu       sync.Mutex
	lastBuy  map[string]buyRecord
	buyTimes map[string][]time.Time
}

// buyRecord v3.14.1 FR-A7：60s 去重窗内的首次购买回执
type buyRecord struct {
	at  time.Time
	res *PurchaseResult
}

// NewFromConfig 从配置构造（热更感知：每次调用闭包实时读配置）
func NewFromConfig(db *sql.DB, cfg *config.Manager) *Service {
	// v4.0 附录 D6：旧 SKU 存量迁移——sprint_pack ¥9.9 / campaign ¥29 停售；
	// 存量购买者一次性赠送 30 天完整 pro（tier=pro + expires_at，不发明新权益键）。
	// 幂等：kv.rt_sku_migrated_v4 标记（重复启动不重复赠送）。
	migrateLegacySKUs(db)
	return &Service{
		DB: db,
		SKUs: func() map[string]SKUInfo {
			out := map[string]SKUInfo{}
			for _, it := range config.ParsePricingTable(cfg.Server().Pricing) {
				if it.Kind == "" {
					continue
				}
				out[it.ID] = SKUInfo{
					ID: it.ID, Name: it.Name, Price: it.Price, PriceNum: it.PriceNum,
					Kind: it.Kind, Period: it.Period, Tier: it.Tier,
				}
			}
			return out
		},
		PaymentMock:     func() bool { return cfg.Server().Flags.PaymentMock },
		FoundingCap:     1000,
		QuarterlyPeriod: 90 * 24 * time.Hour,
		YearlyPeriod:    365 * 24 * time.Hour,
		lastBuy:         map[string]buyRecord{},
		buyTimes:        map[string][]time.Time{},
	}
}

// SKUInfo 计费 SKU（从 pricing.table 带 kind 的条目解析）
type SKUInfo struct {
	ID       string
	Name     string
	Price    string
	PriceNum float64
	Kind     string // one_off | subscription
	Period   string // quarterly | yearly（subscription）
	Tier     string // basic | pro | campaign | anchor
}

// FoundingRemaining v3.11.0 PRD v1.5 FR-E：founding 剩余名额（付费墙稀缺感展示）。
// v4.2 F12.3：mock 与生产 founding 计数隔离（mock_founding_count 独立键）；
// 展示口径 = 两键取大（mock 时代的稀缺感不被生产键永久抹平；生产键不被 mock 购买烧）。
func (s *Service) FoundingRemaining() int {
	var v int
	_ = s.DB.QueryRow(`SELECT MAX(CAST(value AS INTEGER)) FROM kv WHERE key IN ('founding_count','mock_founding_count')`).Scan(&v)
	r := s.FoundingCap - v
	if r < 0 {
		return 0
	}
	return r
}

// foundingUsedEffective 名额已用口径（生产键与 mock 键取大——隔离不重复计数：
// mock 购买只写 mock 键；生产购买（真实 IAP 接入后）只写生产键；售罄判定与展示同源）
func foundingUsedEffective(tx *sql.Tx) int {
	var v int
	_ = tx.QueryRow(`SELECT MAX(CAST(value AS INTEGER)) FROM kv WHERE key IN ('founding_count','mock_founding_count')`).Scan(&v)
	return v
}

// StandardQuarterly founding 后标准价（恢复价锚点：¥29.9/月 × 3 = ¥89.7/季，从 anchor 条目读）
func (s *Service) StandardQuarterly() float64 {
	if sku, ok := s.SKUs()["anchor_pro_quarterly"]; ok {
		return sku.PriceNum
	}
	return 89.7
}

// PurchaseResult 购买结果（真实 IAP 验票通过后落账）
type PurchaseResult struct {
	SKU               string         `json:"sku"`
	Kind              string         `json:"kind,omitempty"` // subscription | one_off
	Price             float64        `json:"price"`
	EntitlementID     string         `json:"entitlement_id,omitempty"`
	SubscriptionID    string         `json:"subscription_id,omitempty"`
	PeriodEnd         time.Time      `json:"period_end,omitempty"`
	LockedPrice       float64        `json:"locked_price,omitempty"`
	Granted           map[string]int `json:"granted,omitempty"`   // one_off 实际到账次数（review/interview）
	CreditID          string         `json:"credit_id,omitempty"` // one_off 的购买流水（purchases.id）
	Founding          bool           `json:"founding"`
	FoundingRemaining int            `json:"founding_remaining"`
	AlreadyOwned      bool           `json:"already_owned"`
}

/* ---------- 购买（mock 通道：真实 IAP 接入前唯一购买解锁动线） ---------- */

// PurchaseMock mock 购买：SKU 校验 → 单事务落 [purchase + entitlement + (subscription) + ledger]。
// 真实 IAP（App Store 服务端验票据）接入后由验票通过的同构落账替换，账本结构不变。
// v3.14.1 资金语义加固：
//   - FR-A7-1 同账号同 SKU 60s 去重——重复请求返回首次回执 + already_owned=true（Bug1 报错重试风暴不再重落账）；
//   - FR-A7-2 founding 扣占只在「首次订阅且名额内」发生——续订/已有活跃订阅不再 +1（锁价语义不变）；
//   - FR-A7-3 同账号购买限流 10 次/小时，超限 429（去重命中不计入，防误伤重试风暴的去重回执）；
//   - FR-A7-2' 已有活跃订阅幂等回执——不再堆叠 90 天、不落新 purchase 行；
//   - FR-B1 sprint_pack 消耗品语义——未用完拒买（不落账），用尽复购座位累加（新权益行）；
//   - FR-B2 founding 售罄真实换价——StandardQuarterly ¥89.7，res.Price 与 purchases 落账同价；
//   - 全路径先检查后落账——AlreadyOwned/拒买回执一律不产生 purchase 流水。
func (s *Service) PurchaseMock(accountID, skuID string) (*PurchaseResult, error) {
	if !s.PaymentMock() {
		return nil, Err("PAYMENT_DISABLED", "当前支付通道未开放")
	}
	sku, ok := s.SKUs()[skuID]
	if !ok || sku.Kind == "" {
		return nil, Err("SKU_UNKNOWN", "购买项不存在: "+skuID)
	}
	if sku.Tier == "anchor" {
		return nil, Err("SKU_UNKNOWN", "锚点价不可购买")
	}
	// v4.0 §5.7 停售硬闸：sprint_pack ¥9.9 / campaign ¥29 停售下架（存量购买者已由
	// migrateLegacySKUs 一次性赠送 30 天完整 pro）；付费墙 SKU 表只列 pro_quarterly。
	if sku.ID == "sprint_pack" || sku.ID == "campaign" {
		return nil, Err("SKU_UNKNOWN", "该商品已停售——存量用户已获赠 30 天完整会员，新用户请订阅全能季卡")
	}

	// FR-B1：sprint_pack 消耗品拒买前置（在 60s 去重窗与限流之前）——语义一致性：
	// 未用完就是拒买，无论首次还是 60s 内重试（旧序会让窗内重买命中去重回执 200、窗外 409，
	// 同一状态两种响应）；拒买不落 purchase 行、不占限流计数（明确告知非购买尝试）。
	if sku.Kind == "one_off" && sku.ID == "sprint_pack" {
		var packs, used int
		_ = s.DB.QueryRow(`SELECT COUNT(*) FROM entitlements WHERE account_id=? AND sku='sprint_pack' AND active=1`, accountID).Scan(&packs)
		_ = s.DB.QueryRow(`SELECT used FROM sprint_usage WHERE account_id=?`, accountID).Scan(&used)
		if packs > used {
			return nil, Err("ALREADY_OWNED", "已购未使用——冲刺包用完再买（当前还有未用的冲刺座位）")
		}
	}

	// FR-A7-1：60s 去重（窗口内重复请求 → 首次回执 + already_owned=true；不重复落账/扣名额/顺延）。
	// 仅对非消耗品生效（sprint_pack 拒买已在前置分支收口）。
	key := accountID + "|" + sku.ID
	s.mu.Lock()
	if rec, seen := s.lastBuy[key]; seen && time.Since(rec.at) < 60*time.Second {
		dup := *rec.res
		dup.AlreadyOwned = true
		s.mu.Unlock()
		return &dup, nil
	}
	// FR-A7-3：限流（1 小时窗 10 次；去重命中不计入——重试风暴的去重回执不受限流误伤）
	nowT := time.Now()
	kept := s.buyTimes[accountID][:0]
	for _, t := range s.buyTimes[accountID] {
		if nowT.Sub(t) < time.Hour {
			kept = append(kept, t)
		}
	}
	if len(kept) >= 10 {
		s.buyTimes[accountID] = kept
		s.mu.Unlock()
		return nil, Err("RATE_LIMITED", "购买请求过于频繁（每小时最多 10 次），请稍后再试")
	}
	s.buyTimes[accountID] = append(kept, nowT)
	s.mu.Unlock()

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, Err("INTERNAL", err.Error())
	}
	defer tx.Rollback()
	now := time.Now().UTC()

	res := &PurchaseResult{SKU: sku.ID}
	effectivePrice := sku.PriceNum
	lockedPrice := 0.0
	source := "mock"
	isFirstSub := false
	var subID string
	var subLocked float64

	// FR-A7-2'：订阅先查存量（活跃订阅幂等回执——不堆叠/不扣 founding/不落新行）
	if sku.Kind == "subscription" {
		var startStr, endStr string
		qerr := tx.QueryRow(`SELECT id, period_start, period_end, locked_price FROM subscriptions
                        WHERE account_id=? AND sku=? ORDER BY period_end DESC LIMIT 1`, accountID, sku.ID).
			Scan(&subID, &startStr, &endStr, &subLocked)
		if qerr == nil {
			curEnd, _ := time.Parse(time.RFC3339, endStr)
			if curEnd.After(now) {
				// 已有进行中的订阅 → 幂等回执（period_end 增量 ≤ 单周期铁律）
				res.SubscriptionID = subID
				res.PeriodEnd = curEnd
				res.LockedPrice = subLocked
				res.AlreadyOwned = true
				res.Price = subLocked
				if res.Price <= 0 {
					res.Price = sku.PriceNum
				}
				if n := foundingUsedEffective(tx); n < s.FoundingCap {
					res.FoundingRemaining = s.FoundingCap - n
				}
				return res, nil
			}
			// 到期续订：按锁价续（founding 锁价语义不变——老玩家续订仍按 locked_price；不重复扣名额）
			effectivePrice = subLocked
			if effectivePrice <= 0 {
				effectivePrice = sku.PriceNum
			}
		} else {
			isFirstSub = true
		}
	}

	// FR-A7-2 + FR-B2：founding 判定（只在「首次订阅且名额内」扣占；售罄真实换价）
	// v4.2 F12.3：mock 通道计数隔离——扣占写 mock_founding_count 独立键（生产 founding_count 不被 mock 购买烧）；
	// 判定与回显口径 = foundingUsedEffective（两键取大）。
	// v6.0：founding 只属于职场 Pro（tier=pro）——学生季卡同为 quarterly 订阅，
	// 但绝不是「新玩家终身价」活动（否则会误扣 founding 名额、把 source 记成 founding）。
	if sku.Kind == "subscription" && sku.Period == "quarterly" && isFirstSub && sku.Tier == "pro" {
		if n := foundingUsedEffective(tx); n < s.FoundingCap {
			lockedPrice = sku.PriceNum // ¥29.7/季 新玩家终身价即锁价（¥9.9/月）
			source = "founding"
			mockN, _ := kvInt(tx, "mock_founding_count")
			_ = setKV(tx, "mock_founding_count", fmt.Sprint(mockN+1))
			res.Founding = true
			res.FoundingRemaining = s.FoundingCap - n - 1
			effectivePrice = sku.PriceNum
		} else {
			// FR-B2：名额用尽 → 恢复价 ¥89.7/季（¥29.9/月）真实换价（res.Price + purchases 落账同价）
			effectivePrice = s.StandardQuarterly()
			res.FoundingRemaining = 0
		}
	}
	// 非季订阅（年付）/到期续订的首购价即续期锁价（恢复价玩家续订按恢复价，founding 玩家按锁价）
	if sku.Kind == "subscription" && isFirstSub && lockedPrice == 0 && source != "founding" {
		lockedPrice = effectivePrice
	}
	res.Price = effectivePrice

	// FR-B1：one_off 前置检查（拒买与幂等回执都不落 purchase 行——先检查后落账）
	if sku.Kind == "one_off" {
		if sku.ID == "sprint_pack" {
			// 消耗品座位检查已在前置分支（去重/限流前）完成——此处只剩「用尽复购」路径：
			// 座位累加（新权益行 + purchases 落账，见下方 one_off 落账分支）。
		} else {
			// 永久 one_off 幂等：已有永久权益直接回执（不落新行）
			var exist string
			if err := tx.QueryRow(`SELECT id FROM entitlements WHERE account_id=? AND sku=? AND active=1 AND expires_at IS NULL`,
				accountID, sku.ID).Scan(&exist); err == nil {
				res.EntitlementID = exist
				res.AlreadyOwned = true
				return res, nil
			}
		}
	}

	// purchase 记录（只在真实扣费路径落行；金额 = effectivePrice——B2 售罄换价落账一致）
	purchaseID, _ := newID("buy")
	if _, err := tx.Exec(`INSERT INTO purchases(id,account_id,sku,price_usd,currency,state,receipt_hash,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		purchaseID, accountID, sku.ID, effectivePrice, "USD", "mock", "mock:"+purchaseID, now.Format(time.RFC3339)); err != nil {
		return nil, Err("INTERNAL", err.Error())
	}

	switch sku.Kind {
	case "one_off":
		entID, _ := newID("ent")
		if _, err := tx.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at) VALUES(?,?,?,?,1,NULL,?)`,
			entID, accountID, sku.ID, source, now.Format(time.RFC3339)); err != nil {
			return nil, Err("INTERNAL", err.Error())
		}
		res.EntitlementID = entID
		ledger(tx, accountID, kindFor(sku.ID), 1, 1, purchaseID, "mock one_off "+sku.ID)

	case "subscription":
		period := s.QuarterlyPeriod
		if sku.Period == "yearly" {
			period = s.YearlyPeriod
		}
		if !isFirstSub {
			// 到期续订：从 now 起新周期（不堆叠）、保留锁价
			newEnd := now.Add(period)
			if _, err := tx.Exec(`UPDATE subscriptions SET period_start=?, period_end=?, auto_renew=1, updated_at=? WHERE id=?`,
				now.Format(time.RFC3339), newEnd.Format(time.RFC3339), now.Format(time.RFC3339), subID); err != nil {
				return nil, Err("INTERNAL", err.Error())
			}
			if _, err := tx.Exec(`UPDATE entitlements SET expires_at=?, active=1 WHERE account_id=? AND sku=?`,
				newEnd.Format(time.RFC3339), accountID, sku.ID); err != nil {
				return nil, Err("INTERNAL", err.Error())
			}
			res.SubscriptionID = subID
			res.PeriodEnd = newEnd
			res.LockedPrice = subLocked
		} else {
			subID, _ = newID("sub")
			end := now.Add(period)
			if _, err := tx.Exec(`INSERT INTO subscriptions(id,account_id,sku,period_start,period_end,auto_renew,locked_price,created_at,updated_at) VALUES(?,?,?,?,?,1,?,?,?)`,
				subID, accountID, sku.ID, now.Format(time.RFC3339), end.Format(time.RFC3339), lockedPrice, now.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
				return nil, Err("INTERNAL", err.Error())
			}
			entID, _ := newID("ent")
			if _, err := tx.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at) VALUES(?,?,?,?,1,?,?)`,
				entID, accountID, sku.ID, source, end.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
				return nil, Err("INTERNAL", err.Error())
			}
			res.EntitlementID = entID
			res.SubscriptionID = subID
			res.PeriodEnd = end
			res.LockedPrice = lockedPrice
		}
		ledger(tx, accountID, kindFor(sku.ID), 1, 1, purchaseID, "mock subscription "+sku.ID)
	}

	if err := tx.Commit(); err != nil {
		return nil, Err("INTERNAL", err.Error())
	}

	// FR-A7-1：成功落账后记录 60s 去重窗回执
	s.mu.Lock()
	s.lastBuy[key] = buyRecord{at: time.Now(), res: res}
	s.mu.Unlock()
	return res, nil
}

/* ---------- 查询 ---------- */

// EntitlementsView 用户视角权益快照（付费墙/我的订阅页用）
type EntitlementsView struct {
	Tier          string            `json:"tier"`     // free | basic | pro（旧商业口径）
	V71Tier       string            `json:"v71_tier"` // free | brag | standard（v7.1 两档）
	Entitlements  []EntitlementView `json:"entitlements"`
	Subscription  *SubscriptionView `json:"subscription,omitempty"`
	FoundingCount int               `json:"founding_used"` // founding 名额已用
	FoundingCap   int               `json:"founding_cap"`
}

// EntitlementView 权益视图
type EntitlementView struct {
	SKU       string `json:"sku"`
	Source    string `json:"source"`
	ExpiresAt string `json:"expires_at,omitempty"` // 空=永久
}

// SubscriptionView 订阅视图
type SubscriptionView struct {
	SKU         string  `json:"sku"`
	PeriodStart string  `json:"period_start"`
	PeriodEnd   string  `json:"period_end"`
	AutoRenew   bool    `json:"auto_renew"`
	LockedPrice float64 `json:"locked_price"`
}

// View 拉取权益快照（过期权益自动置 inactive，订阅到期收回 pro 权益）
func (s *Service) View(accountID string) (*EntitlementsView, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	// 收敛过期状态（简单 UPDATE，幂等）
	_, _ = s.DB.Exec(`UPDATE entitlements SET active=0 WHERE account_id=? AND expires_at IS NOT NULL AND expires_at < ?`, accountID, now)
	_, _ = s.DB.Exec(`UPDATE subscriptions SET auto_renew=0 WHERE account_id=? AND period_end < ? AND cancel_at IS NULL`, accountID, now)

	v := &EntitlementsView{FoundingCap: s.FoundingCap}
	v.FoundingCount, _ = s.kvGetInt("founding_count") // 生产口径（v4.2 F12.3：mock 扣占走独立键不烧此数）
	if mockN, _ := s.kvGetInt("mock_founding_count"); mockN > v.FoundingCount {
		v.FoundingCount = mockN // 展示口径 = 两键取大（与 FoundingRemaining/售罄判定同源）
	}

	rows, err := s.DB.Query(`SELECT sku, source, COALESCE(expires_at,'') FROM entitlements WHERE account_id=? AND active=1`, accountID)
	if err != nil {
		return nil, Err("INTERNAL", err.Error())
	}
	defer rows.Close()
	tier := "free"
	v71tier := "free"
	for rows.Next() {
		var sku, source, exp string
		_ = rows.Scan(&sku, &source, &exp)
		v.Entitlements = append(v.Entitlements, EntitlementView{SKU: sku, Source: source, ExpiresAt: exp})
		switch {
		case strings.HasPrefix(sku, "pro"):
			tier = "pro"
		// r133：v7.1 标准订阅（std_*，含 Creem/邀请/mock）在旧商业口径里等同付费会员 pro；
		// 原实现只认 pro*/basic，导致 v71_tier=standard 但 tier=free。
		case strings.HasPrefix(sku, "std_"):
			tier = "pro"
		case sku == "basic" && tier == "free":
			tier = "basic"
		}
		// v7.1：standard 优先于 brag（与 resume.Tier 同口径）
		switch v71TierOf(sku) {
		case "standard":
			v71tier = "standard"
		case "brag":
			if v71tier == "free" {
				v71tier = "brag"
			}
		}
	}
	// r17：v7.1 层级唯一实现 = entitlements.Tier（含灰度 sku `<gray.id>_<days>d` 映射；
	// 管理员改 catalog.gray_sku.id 后 iOS/付费墙仍正确显示 standard）。
	if t, terr := entitlements.New(s.DB).Tier(accountID); terr == nil {
		v71tier = t
	}
	v.Tier = tier
	v.V71Tier = v71tier

	// v3.14.1 FR-E2 契约修复（E2 套件抓到的存量缺陷）：无权益账号 Entitlements 为 nil
	// → JSON 序列化成 null → iOS `let entitlements: [EntitlementView]` 非 Optional 解码必败
	// （新注册用户拉 /api/paywall/entitlements 一直失败——付费墙状态卡/我的页空态缺失）。
	// 空数组是稳定契约（客户端空态正常渲染）。
	if v.Entitlements == nil {
		v.Entitlements = []EntitlementView{}
	}

	var subID, sku, start, end string
	var auto bool
	var locked float64
	var cancel sql.NullString
	err = s.DB.QueryRow(`SELECT id, sku, period_start, period_end, auto_renew, locked_price, cancel_at FROM subscriptions
                WHERE account_id=? AND period_end > ? ORDER BY period_end DESC LIMIT 1`, accountID, now).
		Scan(&subID, &sku, &start, &end, &auto, &locked, &cancel)
	if err == nil {
		v.Subscription = &SubscriptionView{SKU: sku, PeriodStart: start, PeriodEnd: end, AutoRenew: auto, LockedPrice: locked}
	}
	return v, nil
}

// SetAutoRenew 一键开/关自动续订（v9：随时取消）
func (s *Service) SetAutoRenew(accountID string, on bool) error {
	res, err := s.DB.Exec(`UPDATE subscriptions SET auto_renew=?, updated_at=? WHERE account_id=? AND period_end > ?`,
		on, time.Now().UTC().Format(time.RFC3339), accountID, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return Err("INTERNAL", err.Error())
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Err("ENTITLEMENT_MISSING", "没有进行中的订阅")
	}
	return nil
}

/* ---------- 内部 ---------- */

func kindFor(sku string) string {
	switch sku {
	case "basic":
		return "basic_buy"
	case "campaign":
		return "campaign_buy"
	case "pro_quarterly":
		return "pro_period"
	case "pro_yearly":
		return "pro_yearly_period"
	}
	return "buy_" + sku
}

func ledger(tx *sql.Tx, accountID, kind string, delta, balance int, ref, note string) {
	_, _ = tx.Exec(`INSERT INTO ledger_entries(account_id,kind,delta,balance_after,ref_id,note,created_at) VALUES(?,?,?,?,?,?,?)`,
		accountID, kind, delta, balance, ref, note, time.Now().UTC().Format(time.RFC3339))
}

func (s *Service) kvGetInt(key string) (int, error) {
	var v string
	err := s.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, key).Scan(&v)
	if err != nil {
		return 0, err
	}
	n := 0
	fmt.Sscanf(v, "%d", &n)
	return n, nil
}

func kvInt(tx *sql.Tx, key string) (int, error) {
	var v string
	err := tx.QueryRow(`SELECT value FROM kv WHERE key=?`, key).Scan(&v)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, nil
		}
		return 0, err
	}
	n := 0
	fmt.Sscanf(v, "%d", &n)
	return n, nil
}

func setKV(tx *sql.Tx, key, value string) error {
	_, err := tx.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
                ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

func newID(prefix string) (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b), nil
}

// migrateLegacySKUs v4.0（§5.7/附录 D6）：旧 SKU 停售 + 存量赠送 30 天完整 pro。
// 「30 天赠送 = 完整 pro 订阅 grant」——tier=pro + expires_at（30 天）；
// 接受 30 天窗口内的边际 LLM 成本（工程最简、心智最简）。文案「赠送 30 天完整会员」。
func migrateLegacySKUs(db *sql.DB) {
	var done int
	if err := db.QueryRow(`SELECT COUNT(*) FROM kv WHERE key='rt_sku_migrated_v4'`).Scan(&done); err != nil || done > 0 {
		return
	}
	now := time.Now().UTC()
	expires := now.Add(30 * 24 * time.Hour).Format(time.RFC3339)
	nowStr := now.Format(time.RFC3339)
	// 存量 sprint_pack / campaign 购买者 → 各自一条 30 天 pro 权益行
	rows, err := db.Query(`SELECT DISTINCT account_id FROM purchases WHERE sku IN ('sprint_pack','campaign')`)
	if err == nil {
		var ids []string
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		granted := 0
		for _, id := range ids {
			// 修复：列名对齐 entitlements 真实 schema（id/account_id/sku/source/active/expires_at/created_at）
			if _, err := db.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at) VALUES(?,?,?,?,1,?,?)`,
				id+"-grant30d", id, "pro_legacy_grant_30d", "grant", expires, nowStr); err == nil {
				granted++
			} else {
				log.Printf("[commerce] v4.0 迁移落库失败 account=%s：%v", id, err)
			}
		}
		log.Printf("[commerce] v4.0 旧 SKU 迁移：存量 %d 位购买者，成功赠送 %d 份 30 天完整 pro（至 %s）", len(ids), granted, expires)
	}
	_, _ = db.Exec(`INSERT INTO kv(key,value) VALUES('rt_sku_migrated_v4','1')`)
}

// RTRereviewNeeded v4.0：解锁重评触发判定（.roundtableRole 购买来源 → 自动播续评）
func (s *Service) RTRereviewNeeded(accountID string) bool { return true }
