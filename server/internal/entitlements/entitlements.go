// Package entitlements — v7.1 权益/配额唯一入口（tier + quota + feature gate）。
//
// 口径（AUDIT-config-parameters-v7.1 §5.2）：
//   - tier 只在这里算一次（resume.Tier 委托本包，不复制逻辑）；
//   - 配额键统一为 quota.<tier>.<feature>_per_month / _per_day / _total；
//   - 所有 handler（review / diag / align / direction / coach / discovery / mining）只调
//     Check/Consume，禁止各自写 cap；merge 走 Check（层级闸），不再散落硬编码 402；
//   - 配额落现有 quota_wallets + quota_ledger_entries（不建新表）；失败退配额（Refund 幂等）；
//   - 每次操作实时读 config_items（cfgval），后台改完下一次请求即生效。
//
// 计数口径：
//   - 钱包类 feature：quota_wallets 的 balance/cap（cap 跟随配置热变，按差额调整余额）；
//   - coach：按 brag_coach_versions(source='ai'|'legacy') 的当月/当日行数计数（r45a 起；旧 notes_coach_cards 仅兼容回填，配额表只写审计 ledger，不重复计数）；
//   - interview_pack：不是次数上限，按每个 pack 的 size × 已购包数 − 已用场次计算。
package entitlements

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"pivotpath/server/internal/cfgval"
	"pivotpath/server/internal/configcatalog"
)

// 标准错误码（与 httpapi 错误枚举同义）。
const (
	CodePaywallRequired = "PAYWALL_REQUIRED"
	CodeQuotaExceeded   = "QUOTA_EXCEEDED"
	CodeFeatureDisabled = "FEATURE_DISABLED"
)

// 规范 feature 名。
const (
	FeatureReview        = "review"
	FeatureGenerate      = "generate" // P2 完整简历生成（每次新版本扣 1；同 submission 重试/模板切换不扣）
	FeatureDiag          = "diag"
	FeatureAlign         = "align"
	FeatureDirection     = "direction"
	FeatureCoach         = "coach"
	FeatureMerge         = "merge"
	FeatureDiscovery     = "discovery"
	FeatureMining        = "mining"
	FeatureMiningDeep    = "mining_deep" // 免费 S55 深度分析（月 1 次，可配）
	FeatureInterviewPack = "interview_pack"
	FeatureOrganize      = "organize" // r16：Brag 素材整理（整理进简历；只整理素材，不生成简历）
	FeatureTailor        = "tailor"   // r45e：投递版 1+1（独立权益；失败退款）

	// r26：面试额度拆分为两项配置（catalog.skus.grants）。
	//   - interview_full：完整面试（旧键 interview 仅作 full 别名兼容）；
	//   - interview_quick：3 分钟快面（不消耗面试包）。
	FeatureInterviewFull  = "interview_full"
	FeatureInterviewQuick = "interview_quick"
	// legacyInterviewGrant 旧目录 grants 键：仅当 interview_full 缺省时按 full 别名读取。
	legacyInterviewGrant = "interview"

	// r20：one_off 单次包充值到的 lifetime 钱包 kind（不新增表；复用 quota_wallets/quota_ledger_entries）。
	FeatureReviewPack = "review_pack" // review_single 购买 → 完整评审次数；review 月度额度用尽后回退它
	PackKindInterview = "interview_pack"
)

// 周期。
const (
	PeriodMonth    = "month"
	PeriodDay      = "day"
	PeriodLifetime = "lifetime"
)

// Service 权益/配额服务（轻量，无状态；每次读库）。
type Service struct {
	DB *sql.DB
}

// New 构造。
func New(db *sql.DB) *Service { return &Service{DB: db} }

/* ---------- 错误 ---------- */

// Error 业务错误（明确 code，不让客户端猜）。
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Feature string `json:"feature"`
	Tier    string `json:"tier"`
	Period  string `json:"period,omitempty"`
	Limit   int    `json:"limit,omitempty"`
	Used    int    `json:"used,omitempty"`
}

func (e *Error) Error() string { return e.Message }

// HTTPStatus 建议 HTTP 状态码（httpapi 统一按此写信封）。
func (e *Error) HTTPStatus() int {
	switch e.Code {
	case CodePaywallRequired:
		return 402
	case CodeQuotaExceeded:
		return 429
	case CodeFeatureDisabled:
		return 409
	}
	return 400
}

// AsError 提取 *Error。
func AsError(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}

/* ---------- Decision ---------- */

// Decision 一次 Check/Consume 的结果（可直接 JSON 下发，便于验收与客户端展示）。
type Decision struct {
	Feature     string         `json:"feature"`
	Tier        string         `json:"tier"`
	Allowed     bool           `json:"allowed"`
	Limit       int            `json:"limit"`
	Used        int            `json:"used"`
	Remaining   int            `json:"remaining"`
	Period      string         `json:"period,omitempty"`
	PeriodStart string         `json:"period_start,omitempty"`
	Limits      map[string]int `json:"limits,omitempty"`
	RemainingBy map[string]int `json:"remaining_by,omitempty"`
}

/* ---------- tier（唯一实现） ---------- */

// entRow 账号一条生效权益（sku + expires_at 原文）。
type entRow struct {
	sku string
	exp string
}

// activeEntitlements 读账号生效权益行；函数返回时 rows 一定已关闭。
//
// 纪律：本函数只做“取数”，调用方拿到切片后才可发起下一次查询。
// 不允许在 rows 未 Close 时再查库——database/sql 的 rows 会独占一条连接，
// SQLite 池上限 4 / PG 池上限 10，并发请求同时进入“持 rows 再等第二条连接”
// 会互相占满池并永久等待（v7.1 首页 /api/home/status 挂起根因；见 qa/v71/db-pool-audit.md）。
func (s *Service) activeEntitlements(accountID string) ([]entRow, error) {
	rows, err := s.DB.Query(`SELECT sku, COALESCE(expires_at,'') FROM entitlements
		WHERE account_id=? AND active=1 AND COALESCE(revoked_at,'')=''`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []entRow
	for rows.Next() {
		var e entRow
		if rows.Scan(&e.sku, &e.exp) != nil {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// Tier 当前层级：standard > brag > free（学生旧 SKU 视为 free；pro_ 视为 standard 兼容）。
// 唯一实现：resume.Tier 委托本函数，commerce 的 tier 投影也以 entitlements.sku 前缀为准。
func (s *Service) Tier(accountID string) (string, error) {
	if s.DB == nil {
		return "free", nil
	}
	// 先取完权益并关闭 rows（activeEntitlements 内部 defer Close），再做 gray sku 兼容解析：
	// grayIDs 读取本身要查 config_items，绝不能发生在 rows 仍占用连接时（见 activeEntitlements 注释）。
	ents, err := s.activeEntitlements(accountID)
	if err != nil {
		return "free", err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	grayIDs := configcatalog.GraySKUCompatibleIDs(s.DB)
	tier := "free"
	for _, e := range ents {
		if e.exp != "" && e.exp < now {
			continue
		}
		l := strings.ToLower(e.sku)
		if graySKUPrefix(l, grayIDs) {
			// r17/r20：邀请制 SKU（新目录 gray_invite_<days>d 旧 std_invite_<days>d）→ 标准层级。
			return "standard", nil
		}
		switch {
		case strings.HasPrefix(l, "std_"), strings.HasPrefix(l, "pro_"), strings.HasPrefix(l, "student_"):
			return "standard", nil
		case strings.HasPrefix(l, "brag_"):
			if tier == "free" {
				tier = "brag"
			}
		}
	}
	return tier, nil
}

/* ---------- feature 规格 ---------- */

type featureSpec struct {
	name        string
	gateOnly    bool   // merge：只做层级/开关判断，不计次
	recordTable string // coach：按 brag_coach_versions 行数计数（source=ai/legacy）
	// 非 tier 作用域的显式键（discovery/mining）；空则按 quota.<tier>.<feature>_* 生成。
	monthKey, dayKey, totalKey string
}

var specs = map[string]featureSpec{
	FeatureReview:        {name: FeatureReview},
	FeatureGenerate:      {name: FeatureGenerate},
	FeatureDiag:          {name: FeatureDiag},
	FeatureAlign:         {name: FeatureAlign},
	FeatureDirection:     {name: FeatureDirection},
	FeatureCoach:         {name: FeatureCoach, recordTable: "brag_coach_versions"},
	FeatureMerge:         {name: FeatureMerge, gateOnly: true},
	FeatureDiscovery:     {name: FeatureDiscovery, monthKey: "", dayKey: "quota.discovery.daily", totalKey: "quota.discovery.total"},
	FeatureMining:        {name: FeatureMining, monthKey: "quota.mining.per_month"},
	FeatureMiningDeep:    {name: FeatureMiningDeep},
	FeatureInterviewPack: {name: FeatureInterviewPack, gateOnly: true},
	FeatureOrganize:      {name: FeatureOrganize},
	FeatureTailor:        {name: FeatureTailor},
}

var featureLabels = map[string]string{
	FeatureReview: "完整评审", FeatureGenerate: "完整简历生成", FeatureDiag: "简历体检", FeatureAlign: "岗位对齐",
	FeatureDirection: "方向探索", FeatureCoach: "教练卡", FeatureMerge: "证据合并",
	FeatureDiscovery: "方向发现", FeatureMining: "盘点", FeatureMiningDeep: "深度分析",
	FeatureInterviewPack: "面试包", FeatureInterviewFull: "完整面试", FeatureInterviewQuick: "快面",
	FeatureOrganize: "素材整理", FeatureTailor: "投递版",
}

// stdMonthlyPriceText 标准会员月付展示价（读 config_items，文案不再写死 $19.99）。
func (s *Service) stdMonthlyPriceText() string {
	if s.DB == nil {
		return "$19.99"
	}
	amount := cfgval.Float(s.DB, "pricing.std_monthly.amount", 0)
	if amount <= 0 {
		amount = cfgval.Float(s.DB, "pricing.std_monthly", 19.99)
	}
	currency := cfgval.String(s.DB, "pricing.std_monthly.currency", "USD")
	if currency == "CNY" {
		return fmt.Sprintf("¥%.2f", amount)
	}
	return fmt.Sprintf("$%.2f", amount)
}

// FeatureLabel 中文名（错误文案用）。
func FeatureLabel(feature string) string {
	if v, ok := featureLabels[feature]; ok {
		return v
	}
	return feature
}

func tierLabel(tier string) string {
	switch tier {
	case "brag":
		return "Brag 会员"
	case "standard":
		return "标准会员"
	default:
		return "免费用户"
	}
}

func (s *Service) spec(feature string) featureSpec {
	if sp, ok := specs[feature]; ok {
		return sp
	}
	return featureSpec{name: feature}
}

// configTier 配置键里的层级段：standard → std（历史键名 quota.std.*，不另造新键）。
func configTier(tier string) string {
	if tier == "standard" {
		return "std"
	}
	return tier
}

// Key 返回某 tier/feature/period 的配额键（目录/后台展示复用）。
func Key(tier, feature, period string) string {
	tier = configTier(tier)
	sp := specs[feature]
	switch period {
	case PeriodMonth:
		if sp.monthKey != "" {
			return sp.monthKey
		}
		return configcatalog.QuotaKey(tier, feature, PeriodMonth)
	case PeriodDay:
		if sp.dayKey != "" {
			return sp.dayKey
		}
		return configcatalog.QuotaKey(tier, feature, PeriodDay)
	default:
		if sp.totalKey != "" {
			return sp.totalKey
		}
		return configcatalog.QuotaKey(tier, feature, PeriodLifetime)
	}
}

// Limit 实时读某 tier/feature/period 的 cap（0 = 该周期不含此权益）。无账号上下文（目录/文案用）。
func (s *Service) Limit(tier, feature, period string) int {
	return s.limit("", tier, feature, period)
}

// limit 账号上下文配额：持有邀请制灰度 SKU 权益的账号，月配额实时读 catalog.gray_sku.grants
// （r17：灰度档 = standard 层级 + 低配额，产品定义在 config_items 里，不写死 30 天/3 次）。
func (s *Service) limit(accountID, tier, feature, period string) int {
	if s.DB == nil {
		return 0
	}
	// r49b：month base = 账号「付费/已购 tier」配额（邀请权益不算 base，邀请 grants 只做叠加）；
	// day/lifetime 仍用当前 tier，避免 invite 账号被 free 的终身额度（如 review_total=1）压住展示。
	baseTier := tier
	if accountID != "" && period == PeriodMonth {
		baseTier = s.baseTier(accountID)
	}
	key := Key(baseTier, feature, period)
	base := cfgval.Int(s.DB, key, configcatalog.IntDefault(key, 0))
	if base < 0 {
		base = 0
	}
	if accountID == "" {
		return base
	}
	// r49b：邀请权益叠加 —— 基础 tier 配额 + 所有 active invite 的 SKU grants（含 legacy gray 每条一次）。
	return base + s.inviteExtras(accountID, feature, period)
}

// baseTier 账号「付费/已购」层级（排除 source=invite）：无购买 → free。
// 邀请权益只通过 inviteExtras 叠加，不抬高 base，避免免费用户拿到两份标准 base。
func (s *Service) baseTier(accountID string) string {
	if s.DB == nil || strings.TrimSpace(accountID) == "" {
		return "free"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	rows, err := s.DB.Query(`SELECT COALESCE(sku,'') FROM entitlements
		WHERE account_id=? AND active=1 AND source<>'invite' AND COALESCE(revoked_at,'')=''
		  AND (COALESCE(expires_at,'')='' OR expires_at>?)`, accountID, now)
	if err != nil {
		return "free"
	}
	defer rows.Close()
	tier := "free"
	for rows.Next() {
		var sku string
		if rows.Scan(&sku) != nil {
			continue
		}
		l := strings.ToLower(strings.TrimSpace(sku))
		switch {
		case strings.HasPrefix(l, "std_"), strings.HasPrefix(l, "pro_"), strings.HasPrefix(l, "student_"):
			return "standard"
		case strings.HasPrefix(l, "brag_"):
			if tier == "free" {
				tier = "brag"
			}
		}
	}
	return tier
}

// inviteGrantPeriodKey SKU grants 的周期键：月=feature、日=feature_day、终身=feature_total。
func inviteGrantPeriodKey(feature, period string) string {
	switch period {
	case PeriodDay:
		return feature + "_day"
	case PeriodLifetime:
		return feature + "_total"
	}
	return feature
}

// inviteExtras 所有 active、未过期、source=invite、sku 非空的权益逐条求和（不重置/不 decrease）。
// legacy gray（gray_invite_<days>d 等）每条算一次 gray grants；非 gray 按 catalog.skus 的 grants 求和。
func (s *Service) inviteExtras(accountID, feature, period string) int {
	if s.DB == nil || strings.TrimSpace(accountID) == "" {
		return 0
	}
	now := time.Now().UTC().Format(time.RFC3339)
	rows, err := s.DB.Query(`SELECT COALESCE(sku,'') FROM entitlements
		WHERE account_id=? AND active=1 AND source='invite' AND COALESCE(revoked_at,'')=''
		  AND COALESCE(sku,'')<>'' AND (COALESCE(expires_at,'')='' OR expires_at>?)`, accountID, now)
	if err != nil {
		return 0
	}
	skus := []string{}
	for rows.Next() {
		var sku string
		if rows.Scan(&sku) == nil {
			skus = append(skus, sku)
		}
	}
	rows.Close()
	if len(skus) == 0 {
		return 0
	}
	key := inviteGrantPeriodKey(feature, period)
	grayIDs := configcatalog.GraySKUCompatibleIDs(s.DB)
	gray := configcatalog.LoadGraySKU(s.DB)
	byID := map[string]configcatalog.CatalogSKU{}
	for _, it := range configcatalog.LoadCatalogSKUs(s.DB) {
		byID[strings.ToLower(it.ID)] = it
	}
	extra := 0
	for _, sku := range skus {
		l := strings.ToLower(strings.TrimSpace(sku))
		if l == "" {
			continue
		}
		// r50b：先精确匹配 catalog.skus —— 自定义 SKU 可能以 gray_invite_ 开头
		// （例如复制 gray_invite 后改名 gray_invite_hejie_test），不能把它误判成
		// legacy gray 前缀而回退到全局 gray grants。
		if it, ok := byID[l]; ok {
			extra += it.Grants[key]
			continue
		}
		if graySKUPrefix(l, grayIDs) {
			extra += gray.Grants[key]
		}
	}
	return extra
}

// inviteGrant 月维度快捷方式（兼容旧调用/测试）；返回 (extras, 是否有 active invite)。
func (s *Service) inviteGrant(accountID, feature string) (int, bool) {
	n := s.inviteExtras(accountID, feature, PeriodMonth)
	return n, n > 0
}

// grayGrant 邀请权益账号的月配额：只对 active 的灰度 SKU 生效，只认账号当前有效的
// `<gray.id>` / `<gray.id>_*` 权益行（普通付费 std_monthly 不受影响）。
func (s *Service) grayGrant(accountID, feature string) (int, bool) {
	g := configcatalog.LoadGraySKU(s.DB)
	// active=false 只停止“新兑换”；已激活的邀请权益仍按其 grants 生效（不回收）。
	if g.Tier != "standard" {
		return 0, false
	}
	n, ok := g.Grant(feature)
	if !ok {
		return 0, false
	}
	if !s.holdsGraySKU(accountID, configcatalog.GraySKUCompatibleIDs(s.DB)) {
		return 0, false
	}
	return n, true
}

func (s *Service) holdsGraySKU(accountID string, grayIDs []string) bool {
	rows, err := s.DB.Query(`SELECT sku, COALESCE(expires_at,'') FROM entitlements
		WHERE account_id=? AND active=1 AND COALESCE(revoked_at,'')=''`, accountID)
	if err != nil {
		return false
	}
	defer rows.Close()
	now := time.Now().UTC().Format(time.RFC3339)
	for rows.Next() {
		var sku, exp string
		if rows.Scan(&sku, &exp) != nil {
			continue
		}
		if exp != "" && exp < now {
			continue
		}
		if graySKUPrefix(strings.ToLower(sku), grayIDs) {
			return true
		}
	}
	return false
}

// graySKUPrefix 判断 entitlement.sku 是否属于任一邀请 SKU 前缀（`<id>` 或 `<id>_...`）。
func graySKUPrefix(sku string, ids []string) bool {
	for _, gid := range ids {
		gid = strings.ToLower(strings.TrimSpace(gid))
		if gid == "" {
			continue
		}
		if sku == gid || strings.HasPrefix(sku, gid+"_") {
			return true
		}
	}
	return false
}

// PaymentsEnabled 付费模式总开关（feature.payments；false=邀请制灰度，不收费）。
func (s *Service) PaymentsEnabled() bool {
	if s.DB == nil {
		return configcatalog.BoolDefault("feature.payments", false)
	}
	return cfgval.Bool(s.DB, "feature.payments", configcatalog.BoolDefault("feature.payments", false))
}

// Enabled 功能开关（缺省读 catalog 默认值）。
func (s *Service) Enabled(key string) bool {
	if s.DB == nil {
		return configcatalog.BoolDefault(key, false)
	}
	return cfgval.Bool(s.DB, key, configcatalog.BoolDefault(key, false))
}

// PackSize 面试包每包场次（quota.interview_pack.size，钳制 1..1000）。
// 注意：r26 新购买的实际到账次数由 catalog.skus.interview_pack.grants.interview_full 决定
// （PurchaseMockV71 直接发 lifetime credits）；本函数只服务旧 entitlement 行的折算。
func (s *Service) PackSize() int {
	n := cfgval.IntCat(s.DB, "quota.interview_pack.size", 5)
	if n < 1 {
		n = 1
	}
	if n > 1000 {
		n = 1000
	}
	return n
}

// TierQuota 一个 tier 的配额投影（paywall 文案生成用；数字全部来自 config_items）。
type TierQuota struct {
	Tier           string `json:"tier"`
	ReviewMonth    int    `json:"review_per_month"`
	ReviewTotal    int    `json:"review_total"`
	GenerateMonth  int    `json:"generate_per_month"`
	AlignMonth     int    `json:"align_per_month"`
	DiagMonth      int    `json:"diag_per_month"`
	DirectionMonth int    `json:"direction_per_month"`
	DirectionTotal int    `json:"direction_total"`
	CoachMonth     int    `json:"coach_per_month"`
	CoachDay       int    `json:"coach_per_day"`
}

// TierQuotaOf 读 tier 配额投影（paywall Includes 文案）。
// r17：灰度模式（feature.payments=false）且灰度 SKU active 时，standard 档按月展示
// 灰度 SKU 的 grants（用户实际能用的次数），而不是付费档 quota.std.*。
func (s *Service) TierQuotaOf(tier string) TierQuota {
	gray := configcatalog.GraySKU{}
	if tier == "standard" && !s.PaymentsEnabled() {
		gray = configcatalog.LoadGraySKU(s.DB)
		if !gray.InviteEnabled() {
			gray = configcatalog.GraySKU{}
		}
	}
	get := func(feature, period string) int {
		if period == PeriodMonth && gray.Kind == "invite" {
			if n, ok := gray.Grant(feature); ok {
				if n < 0 {
					return 0
				}
				return n
			}
		}
		return s.Limit(tier, feature, period)
	}
	return TierQuota{
		Tier:           tier,
		ReviewMonth:    get(FeatureReview, PeriodMonth),
		ReviewTotal:    s.Limit(tier, FeatureReview, PeriodLifetime),
		GenerateMonth:  get(FeatureGenerate, PeriodMonth),
		AlignMonth:     get(FeatureAlign, PeriodMonth),
		DiagMonth:      get(FeatureDiag, PeriodMonth),
		DirectionMonth: get(FeatureDirection, PeriodMonth),
		DirectionTotal: s.Limit(tier, FeatureDirection, PeriodLifetime),
		CoachMonth:     get(FeatureCoach, PeriodMonth),
		CoachDay:       s.Limit(tier, FeatureCoach, PeriodDay),
	}
}

/* ---------- 周期/钱包 ---------- */

type capPeriod struct {
	Period string
	Cap    int
	Key    string
}

// caps 该账号/tier 生效的周期 cap（只保留 cap>0 的周期；全部为 0 = 该层级不含此功能）。
func (s *Service) caps(accountID, tier, feature string) []capPeriod {
	sp := s.spec(feature)
	periods := []string{PeriodMonth, PeriodDay, PeriodLifetime}
	if sp.monthKey != "" || sp.dayKey != "" || sp.totalKey != "" {
		periods = nil
		if sp.monthKey != "" {
			periods = append(periods, PeriodMonth)
		}
		if sp.dayKey != "" {
			periods = append(periods, PeriodDay)
		}
		if sp.totalKey != "" {
			periods = append(periods, PeriodLifetime)
		}
	}
	out := []capPeriod{}
	for _, p := range periods {
		if c := s.limit(accountID, tier, feature, p); c > 0 {
			out = append(out, capPeriod{Period: p, Cap: c, Key: Key(tier, feature, p)})
		}
	}
	return out
}

func periodStart(period string, now time.Time) string {
	switch period {
	case PeriodDay:
		return now.UTC().Format("2006-01-02")
	case PeriodLifetime:
		return "lifetime"
	default:
		return now.UTC().Format("2006-01") + "-01"
	}
}

func periodPrefix(period string, now time.Time) string {
	switch period {
	case PeriodDay:
		return now.UTC().Format("2006-01-02")
	case PeriodLifetime:
		return ""
	default:
		return now.UTC().Format("2006-01")
	}
}

func periodResetLabel(period string, now time.Time) string {
	switch period {
	case PeriodDay:
		return "明日 00:00 UTC 重置"
	case PeriodLifetime:
		return "终身额度"
	default:
		return now.UTC().AddDate(0, 1, 0).Format("2006-01") + "-01 00:00 UTC 重置"
	}
}

// walletKind 钱包 kind（沿用历史 kind 名，保证旧钱包/账本可继续累计）。
func walletKind(feature, tier, period string) string {
	switch feature {
	case FeatureReview:
		if tier == "free" && period == PeriodLifetime {
			return "review_free"
		}
		if tier == "brag" {
			return "review_brag"
		}
		return "review"
	case FeatureAlign:
		if tier == "brag" {
			return "align_brag"
		}
		if tier == "free" {
			return "align_free"
		}
		return "align"
	case FeatureDiag:
		if tier == "free" {
			return "diag_free"
		}
		return "diag"
	case FeatureDirection:
		if tier == "free" && period == PeriodLifetime {
			return "direction_free"
		}
		if tier == "brag" {
			return "direction_brag"
		}
		return "direction"
	case FeatureGenerate:
		if tier == "brag" {
			return "generate_brag"
		}
		if tier == "free" {
			return "generate_free"
		}
		return "generate"
	case FeatureDiscovery:
		if period == PeriodDay {
			return "discovery_day"
		}
		return "discovery"
	case FeatureMining:
		return "mining"
	case FeatureOrganize:
		if tier == "brag" {
			return "organize_brag"
		}
		if tier == "free" {
			return "organize_free"
		}
		return "organize"
	}
	kind := feature
	if period == PeriodDay {
		kind += "_day"
	}
	if period == PeriodLifetime {
		kind += "_total"
	}
	return kind
}

/* ---------- Check / Consume ---------- */

// Check 只判断不扣减（用于展示/预检）；额度为 0 → PAYWALL_REQUIRED。只读，不写钱包。
func (s *Service) Check(accountID, feature string) (Decision, error) {
	tier, err := s.Tier(accountID)
	if err != nil {
		return Decision{Feature: feature, Tier: "free"}, err
	}
	if feature == FeatureMerge {
		return s.checkMerge(accountID, tier)
	}
	dec := s.Status(accountID, feature)
	if len(dec.Limits) == 0 {
		return dec, &Error{Code: CodePaywallRequired, Feature: feature, Tier: tier,
			Message: fmt.Sprintf("%s当前层级（%s）不含「%s」；升级会员后可用", tierLabel(tier), tier, FeatureLabel(feature))}
	}
	return dec, nil
}

// Consume 扣减 1 次（ref 为业务单号，写 ledger 审计）。
// r20：FeatureReview 在层级额度用尽后自动回退 review_pack（调用方拿不到 source 时仍可用；
// 需要区分退款路径的业务（resume.CreateReview）用 ConsumeReview）。
func (s *Service) Consume(accountID, feature, ref string) (Decision, error) {
	dec, _, err := s.consumeWithSource(accountID, feature, ref)
	return dec, err
}

func (s *Service) consumeWithSource(accountID, feature, ref string) (Decision, string, error) {
	dec, err := s.consume(accountID, feature, ref, true)
	if err == nil {
		return dec, "quota", nil
	}
	if feature != FeatureReview {
		return dec, "", err
	}
	e, ok := AsError(err)
	if !ok || (e.Code != CodePaywallRequired && e.Code != CodeQuotaExceeded) {
		return dec, "", err
	}
	pdec, perr := s.consumeReviewPack(accountID, ref)
	if perr != nil {
		return dec, "", err // 保留原始配额错误（客户端按 PAYWALL_REQUIRED/QUOTA_EXCEEDED 分支）
	}
	return pdec, "review_pack", nil
}

func (s *Service) consume(accountID, feature, ref string, spend bool) (Decision, error) {
	tier, err := s.Tier(accountID)
	if err != nil {
		return Decision{Feature: feature, Tier: "free"}, err
	}
	dec := Decision{Feature: feature, Tier: tier, Limits: map[string]int{}, RemainingBy: map[string]int{}}
	if feature == FeatureMerge {
		return s.checkMerge(accountID, tier)
	}
	now := time.Now().UTC()
	caps := s.caps(accountID, tier, feature)
	if len(caps) == 0 {
		return dec, &Error{Code: CodePaywallRequired, Feature: feature, Tier: tier,
			Message: fmt.Sprintf("%s当前层级（%s）不含「%s」；升级会员后可用", tierLabel(tier), tier, FeatureLabel(feature))}
	}
	sp := s.spec(feature)

	if sp.recordTable != "" {
		// 记录表计数（coach）：月/日分别数实际生成的卡片行。
		for _, cp := range caps {
			used, cerr := s.countRecords(sp.recordTable, accountID, cp.Period, now)
			if cerr != nil {
				return dec, cerr
			}
			dec.Limits[cp.Period] = cp.Cap
			rem := cp.Cap - used
			if rem < 0 {
				rem = 0
			}
			dec.RemainingBy[cp.Period] = rem
			if rem == 0 && spend {
				return dec, &Error{Code: exhaustedCode(tier, feature), Feature: feature, Tier: tier, Period: cp.Period,
					Limit: cp.Cap, Used: used,
					Message: fmt.Sprintf("%s%s额度已用完（%s %d/%d，%s）", tierLabel(tier), FeatureLabel(feature),
						periodName(cp.Period), used, cp.Cap, periodResetLabel(cp.Period, now))}
			}
		}
		if spend {
			if _, err := s.DB.Exec(`INSERT OR IGNORE INTO quota_ledger_entries(account_id,kind,delta,reason,ref_id,created_at)
				VALUES(?,?,?,?,?,?)`, accountID, "coach", -1, "spend", ref, now.Format(time.RFC3339)); err != nil {
				return dec, err
			}
			// 本次生成占 1 次：decision 按“消耗后”返回（卡片行由调用方随后写入）。
			for p, rem := range dec.RemainingBy {
				if rem > 0 {
					dec.RemainingBy[p] = rem - 1
				}
			}
		}
		fillDecision(&dec, caps)
		return dec, nil
	}

	// 钱包计数：事务内 ensure(cap 热变按差额调整) → 逐个周期扣减；任一周期不足则整单回滚。
	tx, err := s.DB.Begin()
	if err != nil {
		return dec, err
	}
	defer tx.Rollback()
	for _, cp := range caps {
		kind := walletKind(feature, tier, cp.Period)
		bal, cerr := ensureWallet(tx, accountID, kind, periodStart(cp.Period, now), cp.Cap, now)
		if cerr != nil {
			return dec, cerr
		}
		dec.Limits[cp.Period] = cp.Cap
		rem := bal
		if rem < 0 {
			rem = 0
		}
		dec.RemainingBy[cp.Period] = rem
		if rem == 0 && spend {
			return dec, &Error{Code: exhaustedCode(tier, feature), Feature: feature, Tier: tier, Period: cp.Period,
				Limit: cp.Cap, Used: cp.Cap - rem,
				Message: fmt.Sprintf("%s%s额度已用完（%s %d/%d，%s）", tierLabel(tier), FeatureLabel(feature),
					periodName(cp.Period), cp.Cap-rem, cp.Cap, periodResetLabel(cp.Period, now))}
		}
	}
	if spend {
		for _, cp := range caps {
			kind := walletKind(feature, tier, cp.Period)
			ps := periodStart(cp.Period, now)
			if _, err := tx.Exec(`UPDATE quota_wallets SET balance=balance-1, updated_at=?
				WHERE account_id=? AND kind=? AND period_start=? AND balance>0`, now.Format(time.RFC3339), accountID, kind, ps); err != nil {
				return dec, err
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO quota_ledger_entries(account_id,kind,delta,reason,ref_id,created_at)
				VALUES(?,?,?,?,?,?)`, accountID, kind, -1, "spend", ref, now.Format(time.RFC3339)); err != nil {
				return dec, err
			}
			if r, ok := dec.RemainingBy[cp.Period]; ok && r > 0 {
				dec.RemainingBy[cp.Period] = r - 1
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return dec, err
	}
	fillDecision(&dec, caps)
	return dec, nil
}

// checkMerge 层级/开关闸（不计次）。
func (s *Service) checkMerge(accountID, tier string) (Decision, error) {
	dec := Decision{Feature: FeatureMerge, Tier: tier}
	if !s.Enabled("feature.merge") {
		return dec, &Error{Code: CodeFeatureDisabled, Feature: FeatureMerge, Tier: tier,
			Message: "证据合并当前未开放（后台 feature.merge）"}
	}
	if tier == "free" {
		return dec, &Error{Code: CodePaywallRequired, Feature: FeatureMerge, Tier: tier,
			Message: fmt.Sprintf("证据合并需要标准会员（%s/月）", s.stdMonthlyPriceText())}
	}
	if tier == "brag" && s.Enabled("feature.merge_requires_standard") {
		return dec, &Error{Code: CodePaywallRequired, Feature: FeatureMerge, Tier: tier,
			Message: "Brag 会员不含完整评审与证据合并；升级标准会员"}
	}
	dec.Allowed = true
	return dec, nil
}

func fillDecision(dec *Decision, caps []capPeriod) {
	best := -1
	for _, cp := range caps {
		rem, ok := dec.RemainingBy[cp.Period]
		if !ok {
			continue
		}
		if best < 0 || rem < best {
			best = rem
			dec.Remaining = rem
			dec.Limit = cp.Cap
			dec.Period = cp.Period
			dec.Used = cp.Cap - rem
			dec.PeriodStart = periodStart(cp.Period, time.Now().UTC())
		}
	}
	dec.Allowed = best > 0
}

func ensureWallet(tx *sql.Tx, accountID, kind, period string, cap int, now time.Time) (int, error) {
	var bal, oldCap int
	err := tx.QueryRow(`SELECT balance,cap FROM quota_wallets WHERE account_id=? AND kind=? AND period_start=?`,
		accountID, kind, period).Scan(&bal, &oldCap)
	if err == sql.ErrNoRows {
		if _, err := tx.Exec(`INSERT INTO quota_wallets(account_id,kind,period_start,balance,cap,updated_at)
			VALUES(?,?,?,?,?,?)`, accountID, kind, period, cap, cap, now.Format(time.RFC3339)); err != nil {
			return 0, err
		}
		return cap, nil
	}
	if err != nil {
		return 0, err
	}
	if oldCap != cap {
		// cap 热变：余额按差额平移（升额补差、降额扣差），钳制 0..cap。
		nb := bal + (cap - oldCap)
		if nb < 0 {
			nb = 0
		}
		if nb > cap {
			nb = cap
		}
		if _, err := tx.Exec(`UPDATE quota_wallets SET balance=?, cap=?, updated_at=?
			WHERE account_id=? AND kind=? AND period_start=?`, nb, cap, now.Format(time.RFC3339), accountID, kind, period); err != nil {
			return 0, err
		}
		bal = nb
	}
	return bal, nil
}

func (s *Service) countRecords(table, accountID, period string, now time.Time) (int, error) {
	var n int
	q := ""
	args := []any{accountID}
	switch table {
	case "brag_coach_versions":
		// r45a：每次 AI 生成一行（source=ai）；legacy 回填行保留原 created_at，切换计数源时月度额度不重置。
		q = `SELECT COUNT(*) FROM brag_coach_versions WHERE account_id=? AND source IN ('ai','legacy')`
	case "notes_coach_cards":
		// 兼容旧库/旧测试（r45a 后运行时不走这里）。
		q = `SELECT COUNT(*) FROM notes_coach_cards WHERE account_id=?`
	default:
		return 0, fmt.Errorf("entitlements: 未知计数表 %s", table)
	}
	if p := periodPrefix(period, now); p != "" {
		q += ` AND created_at LIKE ?`
		args = append(args, p+"%")
	}
	if err := s.DB.QueryRow(q, args...).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// exhaustedCode 额度用尽的业务码：免费层的付费权益用尽 = 升级入口（PAYWALL_REQUIRED），
// 付费层/全局预算（discovery、mining）用尽 = 额度用完（QUOTA_EXCEEDED）。
func exhaustedCode(tier, feature string) string {
	if tier != "free" {
		return CodeQuotaExceeded
	}
	switch feature {
	case FeatureReview, FeatureGenerate, FeatureDiag, FeatureAlign, FeatureDirection, FeatureCoach, FeatureMiningDeep, FeatureOrganize:
		return CodePaywallRequired
	}
	return CodeQuotaExceeded
}

func periodName(period string) string {
	switch period {
	case PeriodDay:
		return "每日"
	case PeriodLifetime:
		return "终身"
	default:
		return "每月"
	}
}

/* ---------- 单次包（one_off）额度 ---------- */

// PackKindFor 把目录 grants 键映射到 lifetime 钱包 kind。
// r26：interview_full → interview_pack（面试包只发完整面试次数，快面不消耗包）；
// 旧 interview 兼容为 full 别名；interview_quick 若单独成包则落到独立钱包。
func PackKindFor(grant string) string {
	switch strings.ToLower(strings.TrimSpace(grant)) {
	case "review":
		return FeatureReviewPack
	case "interview", "interview_full":
		return PackKindInterview
	case "interview_quick":
		return FeatureInterviewQuick
	}
	return "pack_" + strings.ToLower(strings.TrimSpace(grant))
}

// AddPackCredit 给账号的 lifetime 钱包充值 n 次（one_off 购买；不新增表）。
// ref 为 purchases.id，quota_ledger_entries 的 (account,kind,ref,reason) 唯一，重复调用幂等。
func (s *Service) AddPackCredit(accountID, kind string, n int, ref, note string) error {
	if s.DB == nil || n <= 0 || strings.TrimSpace(kind) == "" {
		return nil
	}
	if kind == PackKindInterview {
		n *= UnitsPerInterview // r72：面试包钱包按半次单位存
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO quota_wallets(account_id,kind,period_start,balance,cap,updated_at)
		VALUES(?,?,'lifetime',?,?,?)
		ON CONFLICT(account_id,kind,period_start) DO UPDATE SET balance=quota_wallets.balance+excluded.balance,
			cap=quota_wallets.cap+excluded.cap, updated_at=excluded.updated_at`, accountID, kind, n, n, nowStr); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR IGNORE INTO quota_ledger_entries(account_id,kind,delta,reason,ref_id,created_at)
		VALUES(?,?,?,?,?,?)`, accountID, kind, n, "purchase", ref, nowStr); err != nil {
		return err
	}
	return tx.Commit()
}

// PackCredit 当前 lifetime 钱包余额（review_pack / interview_pack）。
func (s *Service) PackCredit(accountID, kind string) int {
	if s.DB == nil {
		return 0
	}
	var bal int
	if err := s.DB.QueryRow(`SELECT balance FROM quota_wallets
		WHERE account_id=? AND kind=? AND period_start='lifetime'`, accountID, kind).Scan(&bal); err != nil {
		return 0
	}
	if bal < 0 {
		return 0
	}
	return bal
}

// ReviewPackRemaining 单次评审包剩余次数。
func (s *Service) ReviewPackRemaining(accountID string) int {
	return s.PackCredit(accountID, FeatureReviewPack)
}

// ConsumeReview 完整评审消费：优先现有 tier 月度/终身配额；额度为 0/用尽时回退
// review_single 购买产生的 review_pack 次数（lifetime 钱包）。
// 返回 source："quota" 或 "review_pack"（review_runs.quota_counted 用 1/2 区分，失败退款走不同路径）。
func (s *Service) ConsumeReview(accountID, ref string) (Decision, string, error) {
	return s.consumeWithSource(accountID, FeatureReview, ref)
}

func (s *Service) consumeReviewPack(accountID, ref string) (Decision, error) {
	tier, _ := s.Tier(accountID)
	dec := Decision{Feature: FeatureReview, Tier: tier}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	tx, err := s.DB.Begin()
	if err != nil {
		return dec, err
	}
	defer tx.Rollback()
	var bal, capN int
	err = tx.QueryRow(`SELECT balance,cap FROM quota_wallets
		WHERE account_id=? AND kind=? AND period_start='lifetime'`, accountID, FeatureReviewPack).Scan(&bal, &capN)
	if err != nil || bal <= 0 {
		return dec, &Error{Code: CodeQuotaExceeded, Feature: FeatureReview, Tier: tier,
			Message: "本次评审没有可用额度（月额度已用尽，且没有单次评审包次数）"}
	}
	if _, err := tx.Exec(`UPDATE quota_wallets SET balance=balance-1, updated_at=?
		WHERE account_id=? AND kind=? AND period_start='lifetime' AND balance>0`,
		nowStr, accountID, FeatureReviewPack); err != nil {
		return dec, err
	}
	res, err := tx.Exec(`INSERT OR IGNORE INTO quota_ledger_entries(account_id,kind,delta,reason,ref_id,created_at)
		VALUES(?,?,?,?,?,?)`, accountID, FeatureReviewPack, -1, "spend", ref, nowStr)
	if err != nil {
		return dec, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return dec, &Error{Code: CodeQuotaExceeded, Feature: FeatureReview, Tier: tier,
			Message: "本次评审的单次包次数已被占用，请重试"}
	}
	if err := tx.Commit(); err != nil {
		return dec, err
	}
	dec.Allowed = true
	dec.Limit = capN
	dec.Used = capN - (bal - 1)
	if dec.Used < 0 {
		dec.Used = 0
	}
	dec.Remaining = bal - 1
	dec.Period = PeriodLifetime
	dec.Limits = map[string]int{PeriodLifetime: capN}
	dec.RemainingBy = map[string]int{PeriodLifetime: dec.Remaining}
	return dec, nil
}

// hasPackSpend 该 ref 是否真的扣过某 lifetime 钱包（用于退款分流，避免凭空补额度）。
func (s *Service) hasPackSpend(accountID, kind, ref string) bool {
	if s.DB == nil || strings.TrimSpace(ref) == "" {
		return false
	}
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM quota_ledger_entries
		WHERE account_id=? AND kind=? AND ref_id=? AND reason='spend'`, accountID, kind, ref).Scan(&n)
	return n > 0
}

// RefundReviewPack 评审失败退回单次包次数（幂等：只有存在同 ref 的 spend 才退，
// 且 refund ledger 唯一键保证重复调用只回补一次）。
func (s *Service) RefundReviewPack(accountID, ref string) {
	if s.DB == nil || strings.TrimSpace(ref) == "" {
		return
	}
	if !s.hasPackSpend(accountID, FeatureReviewPack, ref) {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := s.DB.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT OR IGNORE INTO quota_ledger_entries(account_id,kind,delta,reason,ref_id,created_at)
		VALUES(?,?,?,?,?,?)`, accountID, FeatureReviewPack, 1, "refund", ref, now)
	if err != nil {
		return
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return
	}
	if _, err := tx.Exec(`UPDATE quota_wallets SET balance=CASE WHEN balance+1>cap THEN cap ELSE balance+1 END,
		updated_at=? WHERE account_id=? AND kind=? AND period_start='lifetime'`, now, accountID, FeatureReviewPack); err != nil {
		return
	}
	_ = tx.Commit()
}

/* ---------- 退款 ---------- */

// Refund 失败退配额（幂等：refund ledger 唯一键去重；钱包只加不超 cap）。
// 记录表类（coach）没有卡片行就天然没扣，只补一条 refund 审计 ledger。
func (s *Service) Refund(accountID, feature, ref string) {
	if s.DB == nil || feature == FeatureMerge || feature == FeatureInterviewPack {
		return
	}
	// r20：review 失败时如果扣的是单次包 credit，走 review_pack 退款（不能再补月额度）。
	if feature == FeatureReview && s.hasPackSpend(accountID, FeatureReviewPack, ref) {
		s.RefundReviewPack(accountID, ref)
		return
	}
	tier, err := s.Tier(accountID)
	if err != nil {
		return
	}
	now := time.Now().UTC()
	caps := s.caps(accountID, tier, feature)
	if len(caps) == 0 {
		return
	}
	sp := s.spec(feature)
	if sp.recordTable != "" {
		_, _ = s.DB.Exec(`INSERT OR IGNORE INTO quota_ledger_entries(account_id,kind,delta,reason,ref_id,created_at)
			VALUES(?,?,?,?,?,?)`, accountID, feature, 1, "refund", ref, now.Format(time.RFC3339))
		return
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	for _, cp := range caps {
		kind := walletKind(feature, tier, cp.Period)
		ps := periodStart(cp.Period, now)
		res, err := tx.Exec(`INSERT OR IGNORE INTO quota_ledger_entries(account_id,kind,delta,reason,ref_id,created_at)
			VALUES(?,?,?,?,?,?)`, accountID, kind, 1, "refund", ref, now.Format(time.RFC3339))
		if err != nil {
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue // 已退过
		}
		// 钱包可能因 cap 调整/历史数据不存在：先确保行存在，再 +1（不超 cap）。
		if _, err := ensureWallet(tx, accountID, kind, ps, cp.Cap, now); err != nil {
			return
		}
		if _, err := tx.Exec(`UPDATE quota_wallets SET balance=CASE WHEN balance+1>cap THEN cap ELSE balance+1 END,
			updated_at=? WHERE account_id=? AND kind=? AND period_start=?`, now.Format(time.RFC3339), accountID, kind, ps); err != nil {
			return
		}
	}
	_ = tx.Commit()
}

/* ---------- 展示 ---------- */

// Remaining 剩余次数（取所有生效周期的最小值；0 = 不可用）。只读，不创建钱包行。
func (s *Service) Remaining(accountID, feature string) int {
	dec := s.Status(accountID, feature)
	return dec.Remaining
}

// Status 只读状态（首页/接口展示用）。
func (s *Service) Status(accountID, feature string) Decision {
	tier, err := s.Tier(accountID)
	if err != nil {
		return Decision{Feature: feature, Tier: "free"}
	}
	dec := Decision{Feature: feature, Tier: tier, Limits: map[string]int{}, RemainingBy: map[string]int{}}
	if feature == FeatureMerge {
		dec.Allowed = s.Enabled("feature.merge") &&
			(tier == "standard" || (tier == "brag" && !s.Enabled("feature.merge_requires_standard")))
		return dec
	}
	now := time.Now().UTC()
	caps := s.caps(accountID, tier, feature)
	if len(caps) == 0 {
		return dec
	}
	sp := s.spec(feature)
	for _, cp := range caps {
		var used int
		if sp.recordTable != "" {
			used, _ = s.countRecords(sp.recordTable, accountID, cp.Period, now)
		} else {
			kind := walletKind(feature, tier, cp.Period)
			var bal, oldCap int
			err := s.DB.QueryRow(`SELECT balance,cap FROM quota_wallets WHERE account_id=? AND kind=? AND period_start=?`,
				accountID, kind, periodStart(cp.Period, now)).Scan(&bal, &oldCap)
			if err == sql.ErrNoRows {
				used = 0
			} else if err != nil {
				used = 0
			} else {
				if oldCap != cp.Cap {
					bal += cp.Cap - oldCap
					if bal < 0 {
						bal = 0
					}
					if bal > cp.Cap {
						bal = cp.Cap
					}
				}
				used = cp.Cap - bal
			}
		}
		if used < 0 {
			used = 0
		}
		if used > cp.Cap {
			used = cp.Cap
		}
		dec.Limits[cp.Period] = cp.Cap
		dec.RemainingBy[cp.Period] = cp.Cap - used
	}
	fillDecision(&dec, caps)
	return dec
}
