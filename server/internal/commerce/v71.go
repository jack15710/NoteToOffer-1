// v71.go — v7.1/v7.1-r20 统一 SKU 目录与 mock 购买。
//
// 口径（父任务 r20）：
//   - 所有产品 SKU 的唯一来源 = config_items 的 catalog.skus（JSON 数组）；
//     缺失/坏 JSON 回退 internal/configcatalog 的内置定义（6 订阅 + interview_pack +
//     review_single + gray_invite）；
//   - 目录按 sort 升序；active=false（归档）的商品不出现在付费墙、不可购买；
//   - Includes 由 SKU 的 grants 生成（不手写次数）；
//   - kind 分派：subscription → 现有 entitlement tier + 周期；one_off → 购买次数/额度
//     （review_single → review_pack；interview_pack → interview 次数），不写订阅；
//     invite → 不售卖，只发邀请码；
//   - mock 购买只写 purchases / subscriptions / entitlements / quota_wallets /
//     quota_ledger_entries / ledger_entries，不写假埋点；feature.payments=false 的 403 在
//     httpapi.handlePurchaseMock 统一硬闸。
package commerce

import (
	"fmt"
	"strings"
	"time"

	"pivotpath/server/internal/cfgval"
	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/entitlements"
)

// V71SKU v7.1 付费墙 SKU（全部参数来自 catalog.skus，实时读取）。
type V71SKU struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Price          string         `json:"price"`     // 带币种符号的展示价
	PriceNum       float64        `json:"price_num"` // = Amount（兼容旧客户端字段）
	Amount         float64        `json:"amount"`
	Currency       string         `json:"currency"`
	Period         string         `json:"period"` // monthly | quarterly | yearly | one_off | invite | custom
	PeriodDays     int            `json:"period_days"`
	StoreProductID string         `json:"store_product_id"`
	IntroPrice     float64        `json:"intro_price"`
	Kind           string         `json:"kind"` // subscription | one_off | invite
	Tier           string         `json:"tier"` // brag | standard | pack
	Badge          string         `json:"badge,omitempty"`
	Description    string         `json:"description,omitempty"`
	Grants         map[string]int `json:"grants,omitempty"`
	Active         bool           `json:"active"`
	Sort           int            `json:"sort"`
	Includes       string         `json:"includes"`
	IncludesSource string         `json:"includes_source"` // 固定 "config_items:catalog.skus.grants"
	ConfigKey      string         `json:"config_key"`      // catalog.skus
	AliasKey       string         `json:"alias_key,omitempty"`
	Legacy         bool           `json:"legacy"` // v7.1 SKU 恒为 false
}

// skuAmount 售价：pricing.<sku>.amount 与旧别名 pricing.<sku> 都接受，按“最后修改时间”
// 取较新的那个（last write wins）。只用于 r20 之前的旧库回退（catalog.skus 缺失时）。
func (s *Service) skuAmount(sku configcatalog.SKUDef) float64 {
	av, aAt, aok := cfgval.RawWithUpdated(s.DB, configcatalog.AmountKey(sku.ID))
	bv, bAt, bok := cfgval.RawWithUpdated(s.DB, configcatalog.AliasKey(sku.ID))
	a := numOf(av)
	b := numOf(bv)
	useAlias := false
	if aok && a > 0 && bok && b > 0 {
		useAlias = bAt > aAt // 同时间戳优先新键
	} else if bok && b > 0 && !(aok && a > 0) {
		useAlias = true
	}
	if useAlias {
		return b
	}
	if a > 0 {
		return a
	}
	if b > 0 {
		return b
	}
	return sku.Amount
}

func numOf(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	}
	return 0
}

// legacySKUParams r20 之前的旧库回退：按 pricing.<sku>.* 生成订阅 SKU。
func (s *Service) legacySKUParams(sku configcatalog.SKUDef) V71SKU {
	amount := s.skuAmount(sku)
	currency := strings.ToUpper(strings.TrimSpace(
		cfgval.String(s.DB, configcatalog.PricingKey(sku.ID, "currency"), sku.Currency)))
	if currency == "" {
		currency = "USD"
	}
	days := cfgval.Int(s.DB, configcatalog.PricingKey(sku.ID, "period_days"), sku.PeriodDays)
	if days < 1 || days > 3660 {
		days = sku.PeriodDays
	}
	storeID := strings.TrimSpace(cfgval.String(s.DB, configcatalog.PricingKey(sku.ID, "store_product_id"), sku.StoreProductID))
	intro := cfgval.Float(s.DB, configcatalog.PricingKey(sku.ID, "intro_price"), sku.IntroPrice)
	if intro < 0 {
		intro = 0
	}
	return V71SKU{
		ID: sku.ID, Name: sku.Name, Price: formatMoney(currency, amount), PriceNum: amount,
		Amount: amount, Currency: currency, Period: periodOf(days), PeriodDays: days,
		StoreProductID: storeID, IntroPrice: intro, Kind: "subscription", Tier: sku.Tier,
		Active: true, Sort: 10, Grants: configcatalog.DefaultGrantsForTier(sku.Tier),
		ConfigKey: configcatalog.AmountKey(sku.ID), AliasKey: configcatalog.AliasKey(sku.ID),
		IncludesSource: "config_items:quota." + sku.Tier + ".*",
	}
}

// legacyV71SKUs 旧库回退（catalog.skus 缺失/坏 JSON）：6 个内置订阅 + 旧 quota 文案。
func (s *Service) legacyV71SKUs() []V71SKU {
	skus := configcatalog.SKUs()
	ent := entitlements.New(s.DB)
	quotas := map[string]entitlements.TierQuota{}
	out := make([]V71SKU, 0, len(skus))
	for i, def := range skus {
		v := s.legacySKUParams(def)
		v.Sort = (i + 1) * 10
		q, ok := quotas[def.Tier]
		if !ok {
			q = ent.TierQuotaOf(def.Tier)
			quotas[def.Tier] = q
		}
		v.Includes = legacyIncludes(v, q)
		out = append(out, v)
	}
	return out
}

// V71SKUs 返回 v7.1 目录（只含 active，按 sort 升序；缺失/坏 JSON 回退内置 6 订阅）。
func (s *Service) V71SKUs() []V71SKU {
	items, source, _ := configcatalog.LoadCatalogSKUsWithSource(s.DB)
	if source != "config_items" {
		return s.legacyV71SKUs()
	}
	return V71SKUsFromCatalog(items, true)
}

// V71SKUsFromCatalog 把统一目录投影成付费墙 SKU（activeOnly=false 时含归档项，供后台/预览）。
func V71SKUsFromCatalog(items []configcatalog.CatalogSKU, activeOnly bool) []V71SKU {
	items = append([]configcatalog.CatalogSKU(nil), items...)
	configcatalog.SortCatalogSKUs(items)
	out := make([]V71SKU, 0, len(items))
	for _, it := range items {
		if activeOnly && !it.Active {
			continue
		}
		out = append(out, v71FromCatalog(it))
	}
	return out
}

func v71FromCatalog(it configcatalog.CatalogSKU) V71SKU {
	grants := map[string]int{}
	for k, v := range it.Grants {
		grants[k] = v
	}
	kind := it.Kind
	if kind == "" {
		kind = "subscription"
	}
	v := V71SKU{
		ID: it.ID, Name: it.Name, Price: formatMoney(it.Currency, it.Price), PriceNum: it.Price,
		Amount: it.Price, Currency: it.Currency, Period: periodOf(it.PeriodDays),
		PeriodDays: it.PeriodDays, StoreProductID: it.StoreProductID, IntroPrice: it.IntroPrice,
		Kind: kind, Tier: it.Tier, Badge: it.Badge, Description: it.Description, Grants: grants,
		Active: it.Active, Sort: it.Sort,
		IncludesSource: "config_items:catalog.skus.grants", ConfigKey: configcatalog.SKUsKey,
	}
	if kind == "one_off" {
		v.Period = "one_off"
	} else if kind == "invite" {
		v.Period = "invite"
	}
	v.Includes = includesFromGrants(v)
	return v
}

// V71SKU 按 ID 查目录（只返回 active；购买/付费墙同源）。
func (s *Service) V71SKU(id string) (V71SKU, bool) {
	sku, ok := s.V71SKUAny(id)
	if !ok || !sku.Active {
		return V71SKU{}, false
	}
	return sku, true
}

// V71SKUAny 按 ID 查目录（含归档项；购买端点先判定是否目录商品，避免归档后落到旧 SKU 购买路径）。
func (s *Service) V71SKUAny(id string) (V71SKU, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	items, source, _ := configcatalog.LoadCatalogSKUsWithSource(s.DB)
	if source != "config_items" {
		for _, v := range s.legacyV71SKUs() {
			if v.ID == id {
				return v, true
			}
		}
		return V71SKU{}, false
	}
	for _, it := range items {
		if it.ID == id {
			return v71FromCatalog(it), true
		}
	}
	return V71SKU{}, false
}

func periodOf(days int) string {
	switch days {
	case 30:
		return "monthly"
	case 90:
		return "quarterly"
	case 365:
		return "yearly"
	case 0:
		return ""
	default:
		return "custom"
	}
}

/* ---------- Includes（由 grants 生成，不手写次数） ---------- */

var grantLabels = map[string]string{
	"review": "完整评审", "generate": "完整简历生成", "align": "岗位对齐",
	"diag": "简历体检", "direction": "方向探索", "coach": "教练卡",
	"organize": "素材整理",
	// r26：面试额度拆成两项（旧键 interview 仅作 full 别名兼容）。
	"interview_full": "完整面试", "interview_quick": "快面", "interview": "模拟面试",
}

// 展示顺序固定，未知 grant 键按字母序追加（仍显示，不静默丢）。
var grantOrder = []string{"review", "generate", "align", "diag", "direction", "coach", "organize", "interview_full", "interview_quick", "interview"}

func includesFromGrants(v V71SKU) string {
	parts := []string{}
	unit := "次/月"
	switch v.Kind {
	case "one_off":
		unit = "次"
	case "invite":
		unit = "次/月"
	}
	if v.Kind == "subscription" && v.Tier == "brag" {
		parts = append(parts, "证据/亮点/每日记录")
	}
	if v.Kind == "one_off" {
		parts = append(parts, "单次包")
	}
	if v.Kind == "invite" {
		parts = append(parts, "邀请制（不售卖）")
	}
	seen := map[string]bool{}
	emit := func(key string) {
		if seen[key] {
			return
		}
		seen[key] = true
		n := v.Grants[key]
		label, ok := grantLabels[key]
		if !ok {
			label = key
		}
		switch {
		case key == "coach":
			if n > 0 {
				s := fmt.Sprintf("教练卡 %d 次/月", n)
				if d := v.Grants["coach_day"]; d > 0 {
					s += fmt.Sprintf("（每日 %d 次）", d)
				}
				parts = append(parts, s)
			} else if v.Kind == "subscription" && v.Tier == "standard" {
				parts = append(parts, "教练卡按次")
			}
		case key == "interview_full", key == "interview_quick", key == "interview":
			if n > 0 {
				parts = append(parts, fmt.Sprintf("%s %d 场", label, n))
			} else if v.Kind == "subscription" && key == "interview_full" {
				parts = append(parts, "不含完整面试")
			}
		default:
			if n > 0 {
				parts = append(parts, fmt.Sprintf("%s %d %s", label, n, unit))
			} else if v.Kind == "subscription" && (key == "review" || key == "generate" || key == "direction") {
				parts = append(parts, "不含"+label)
			}
		}
	}
	for _, key := range grantOrder {
		if _, ok := v.Grants[key]; ok {
			emit(key)
		}
	}
	extra := []string{}
	for key := range v.Grants {
		if key == "coach_day" {
			continue
		}
		known := false
		for _, k := range grantOrder {
			if k == key {
				known = true
				break
			}
		}
		if !known {
			extra = append(extra, key)
		}
	}
	if len(extra) > 0 {
		sortStrings(extra)
		for _, key := range extra {
			emit(key)
		}
	}
	out := strings.Join(parts, " + ")
	if v.Kind == "subscription" && v.PeriodDays > 0 {
		out += fmt.Sprintf(" · 计费周期 %d 天", v.PeriodDays)
	}
	if v.Kind == "invite" {
		out += " · 邀请码开通，到期自动回免费档"
	}
	if !v.Active {
		out += " · 已停用"
	}
	return out
}

func sortStrings(list []string) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j] < list[j-1]; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

// legacyIncludes 旧库回退文案（quota.<tier>.*；r20 前行为）。
func legacyIncludes(v V71SKU, q entitlements.TierQuota) string {
	parts := []string{}
	add := func(n int, format string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf(format, n))
		}
	}
	switch v.Tier {
	case "standard":
		if q.ReviewMonth > 0 {
			add(q.ReviewMonth, "完整评审 %d 次/月")
		} else if q.ReviewTotal > 0 {
			add(q.ReviewTotal, "完整评审 %d 次（终身）")
		}
		add(q.AlignMonth, "岗位对齐 %d 次/月")
		add(q.DiagMonth, "简历体检 %d 次/月")
		if q.DirectionMonth > 0 {
			add(q.DirectionMonth, "方向探索 %d 次/月")
		} else if q.DirectionTotal > 0 {
			add(q.DirectionTotal, "方向探索 %d 次（终身）")
		}
		if q.CoachMonth > 0 {
			s := fmt.Sprintf("教练卡 %d 次/月", q.CoachMonth)
			if q.CoachDay > 0 {
				s += fmt.Sprintf("（每日 %d 次）", q.CoachDay)
			}
			parts = append(parts, s)
		}
		if q.GenerateMonth > 0 {
			add(q.GenerateMonth, "完整简历生成 %d 次/月")
		} else {
			parts = append(parts, "完整简历生成按次计费")
		}
	case "brag":
		parts = append(parts, "证据/亮点/每日记录")
		add(q.AlignMonth, "岗位对齐 %d 次/月")
		add(q.DiagMonth, "简历体检 %d 次/月")
		if q.CoachMonth > 0 {
			s := fmt.Sprintf("教练卡 %d 次/月", q.CoachMonth)
			if q.CoachDay > 0 {
				s += fmt.Sprintf("（每日 %d 次）", q.CoachDay)
			}
			parts = append(parts, s)
		}
		if q.ReviewMonth > 0 {
			add(q.ReviewMonth, "完整评审 %d 次/月")
		} else if q.ReviewTotal > 0 {
			add(q.ReviewTotal, "完整评审 %d 次（终身）")
		} else {
			parts = append(parts, "不含完整评审")
		}
		if q.GenerateMonth > 0 {
			add(q.GenerateMonth, "完整简历生成 %d 次/月")
		} else {
			parts = append(parts, "不含完整简历生成")
		}
	}
	// r26：旧库回退路径也显示面试额度（新键优先，旧 interview=full 别名兼容）。
	full, hasFull := v.Grants["interview_full"]
	if !hasFull {
		full, hasFull = v.Grants["interview"]
	}
	if hasFull && full > 0 {
		parts = append(parts, fmt.Sprintf("完整面试 %d 场", full))
	} else if hasFull && v.Kind == "subscription" {
		parts = append(parts, "不含完整面试")
	}
	if q := v.Grants["interview_quick"]; q > 0 {
		parts = append(parts, fmt.Sprintf("快面 %d 场", q))
	}
	out := strings.Join(parts, " + ")
	if v.PeriodDays > 0 {
		out += fmt.Sprintf(" · 计费周期 %d 天", v.PeriodDays)
	}
	return out
}

// FormatMoney 币种符号格式化（paywall/面试包/购买回执共用）。
func FormatMoney(currency string, amount float64) string { return formatMoney(currency, amount) }

func formatMoney(currency string, amount float64) string {
	switch strings.ToUpper(strings.TrimSpace(currency)) {
	case "USD", "$":
		return fmt.Sprintf("$%.2f", amount)
	case "CNY", "RMB", "¥":
		return fmt.Sprintf("¥%.2f", amount)
	case "":
		return fmt.Sprintf("$%.2f", amount)
	}
	return fmt.Sprintf("%.2f %s", amount, currency)
}

func v71LedgerKind(sku string) string {
	if strings.HasPrefix(sku, "std_") {
		return "std_period"
	}
	return "brag_period"
}

/* ---------- mock 购买 ---------- */

// PurchaseMockV71 统一目录 mock 购买：
//   - 校验 SKU/支付通道/active → 分派 subscription / one_off / invite；
//   - subscription：purchases + subscriptions + entitlements + ledger_entries；
//   - one_off：purchases + quota_wallets（lifetime credits）+ quota_ledger_entries，不写订阅；
//   - invite：拒绝售卖（SKU_NOT_SELLABLE），邀请码走 /api/invite/redeem；
//   - 金额/币种/周期全部来自 catalog.skus（单事务读取同一次快照）。
func (s *Service) PurchaseMockV71(accountID, skuID string) (*PurchaseResult, error) {
	if !s.PaymentMock() {
		return nil, Err("PAYMENT_DISABLED", "当前支付通道未开放")
	}
	sku, ok := s.V71SKU(skuID)
	if !ok {
		return nil, Err("SKU_UNKNOWN", "购买项不存在或已停用: "+skuID)
	}
	switch sku.Kind {
	case "invite":
		return nil, Err("SKU_NOT_SELLABLE", "邀请制商品不售卖；请使用邀请码兑换")
	case "one_off":
		return s.purchaseOneOffV71(accountID, sku)
	default:
		return s.purchaseSubscriptionV71(accountID, sku)
	}
}

// checkAndMarkBuyRate 同账号 10 次/小时限流（返回 false = 已超限；成功时记录一次）。
func (s *Service) checkAndMarkBuyRate(accountID string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.buyTimes[accountID][:0]
	for _, t := range s.buyTimes[accountID] {
		if now.Sub(t) < time.Hour {
			kept = append(kept, t)
		}
	}
	if len(kept) >= 10 {
		s.buyTimes[accountID] = kept
		return false
	}
	s.buyTimes[accountID] = append(kept, now)
	return true
}

func (s *Service) purchaseSubscriptionV71(accountID string, sku V71SKU) (*PurchaseResult, error) {
	now := time.Now().UTC()

	// 60s 去重（与旧 SKU 共用同一张表；重试风暴返回首次回执）
	key := accountID + "|" + sku.ID
	s.mu.Lock()
	if rec, seen := s.lastBuy[key]; seen && time.Since(rec.at) < 60*time.Second {
		dup := *rec.res
		dup.AlreadyOwned = true
		s.mu.Unlock()
		return &dup, nil
	}
	s.mu.Unlock()
	if !s.checkAndMarkBuyRate(accountID, now) {
		return nil, Err("RATE_LIMITED", "购买请求过于频繁（每小时最多 10 次），请稍后再试")
	}

	// 首月体验每个账号限一次（历史 purchases 即证据）
	if sku.ID == "brag_intro_first_month" {
		var n int
		_ = s.DB.QueryRow(`SELECT COUNT(1) FROM purchases WHERE account_id=? AND sku=?`, accountID, sku.ID).Scan(&n)
		if n > 0 {
			return nil, Err("ALREADY_OWNED", "首月体验价每个账号限一次；请选择 Brag 月付/年付")
		}
	}
	if sku.PeriodDays <= 0 {
		return nil, Err("SKU_UNKNOWN", "订阅商品缺少有效周期: "+sku.ID)
	}

	tx, err := s.DB.Begin()
	if err != nil {
		return nil, Err("INTERNAL", err.Error())
	}
	defer tx.Rollback()
	nowStr := now.Format(time.RFC3339)
	res := &PurchaseResult{SKU: sku.ID, Price: sku.Amount, Kind: "subscription", Granted: map[string]int{}}

	// 已有同 SKU 进行中订阅 → 幂等回执（不堆叠周期/不重复落账）
	var subID, endStr string
	var locked float64
	qerr := tx.QueryRow(`SELECT id, period_end, locked_price FROM subscriptions
		WHERE account_id=? AND sku=? ORDER BY period_end DESC LIMIT 1`, accountID, sku.ID).Scan(&subID, &endStr, &locked)
	if qerr == nil {
		if end, perr := time.Parse(time.RFC3339, endStr); perr == nil && end.After(now) {
			res.SubscriptionID = subID
			res.PeriodEnd = end
			res.LockedPrice = locked
			res.AlreadyOwned = true
			res.Price = locked
			if res.Price <= 0 {
				res.Price = sku.Amount
			}
			return res, nil
		}
	}

	purchaseID, _ := newID("buy")
	if _, err := tx.Exec(`INSERT INTO purchases(id,account_id,sku,price_usd,currency,state,receipt_hash,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, purchaseID, accountID, sku.ID, sku.Amount, sku.Currency, "mock",
		"mock:"+purchaseID, nowStr); err != nil {
		return nil, Err("INTERNAL", err.Error())
	}

	end := now.Add(time.Duration(sku.PeriodDays) * 24 * time.Hour)
	subID, _ = newID("sub")
	if _, err := tx.Exec(`INSERT INTO subscriptions(id,account_id,sku,period_start,period_end,auto_renew,locked_price,created_at,updated_at)
		VALUES(?,?,?,?,?,1,?,?,?)`, subID, accountID, sku.ID, nowStr, end.Format(time.RFC3339),
		sku.Amount, nowStr, nowStr); err != nil {
		return nil, Err("INTERNAL", err.Error())
	}
	entID, _ := newID("ent")
	if _, err := tx.Exec(`INSERT INTO entitlements(id,account_id,sku,source,active,expires_at,created_at)
		VALUES(?,?,?,'mock',1,?,?)`, entID, accountID, sku.ID, end.Format(time.RFC3339), nowStr); err != nil {
		return nil, Err("INTERNAL", err.Error())
	}
	ledger(tx, accountID, v71LedgerKind(sku.ID), 1, 1, purchaseID, "mock v71 "+sku.ID)
	if err := tx.Commit(); err != nil {
		return nil, Err("INTERNAL", err.Error())
	}

	res.EntitlementID = entID
	res.SubscriptionID = subID
	res.PeriodEnd = end
	res.LockedPrice = sku.Amount
	s.mu.Lock()
	s.lastBuy[key] = buyRecord{at: time.Now(), res: res}
	s.mu.Unlock()
	return res, nil
}

func (s *Service) purchaseOneOffV71(accountID string, sku V71SKU) (*PurchaseResult, error) {
	now := time.Now().UTC()
	if !s.checkAndMarkBuyRate(accountID, now) {
		return nil, Err("RATE_LIMITED", "购买请求过于频繁（每小时最多 10 次），请稍后再试")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, Err("INTERNAL", err.Error())
	}
	defer tx.Rollback()
	nowStr := now.Format(time.RFC3339)
	purchaseID, _ := newID("buy")
	if _, err := tx.Exec(`INSERT INTO purchases(id,account_id,sku,price_usd,currency,state,receipt_hash,created_at)
		VALUES(?,?,?,?,?,?,?,?)`, purchaseID, accountID, sku.ID, sku.Amount, sku.Currency, "mock",
		"mock:"+purchaseID, nowStr); err != nil {
		return nil, Err("INTERNAL", err.Error())
	}
	granted := map[string]int{}
	for grant, n := range sku.Grants {
		if n <= 0 {
			continue
		}
		kind := entitlements.PackKindFor(grant)
		if _, err := tx.Exec(`INSERT INTO quota_wallets(account_id,kind,period_start,balance,cap,updated_at)
			VALUES(?,?,'lifetime',?,?,?)
			ON CONFLICT(account_id,kind,period_start) DO UPDATE SET balance=quota_wallets.balance+excluded.balance,
				cap=quota_wallets.cap+excluded.cap, updated_at=excluded.updated_at`, accountID, kind, n, n, nowStr); err != nil {
			return nil, Err("INTERNAL", err.Error())
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO quota_ledger_entries(account_id,kind,delta,reason,ref_id,created_at)
			VALUES(?,?,?,?,?,?)`, accountID, kind, n, "purchase", purchaseID, nowStr); err != nil {
			return nil, Err("INTERNAL", err.Error())
		}
		granted[grant] = n
	}
	if err := tx.Commit(); err != nil {
		return nil, Err("INTERNAL", err.Error())
	}
	return &PurchaseResult{SKU: sku.ID, Price: sku.Amount, Kind: "one_off", Granted: granted,
		CreditID: purchaseID, PeriodEnd: time.Time{}}, nil
}

// v71TierOf 由 entitlements.sku 前缀推导 v7.1 层级（standard 优先于 brag）。
func v71TierOf(sku string) string {
	switch {
	case strings.HasPrefix(sku, "std_"), strings.HasPrefix(sku, "pro_"), strings.HasPrefix(sku, "student_"):
		return "standard"
	case strings.HasPrefix(sku, "brag_"):
		return "brag"
	}
	return ""
}
