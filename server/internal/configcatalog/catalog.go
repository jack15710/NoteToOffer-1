// Package configcatalog — 运营参数的标准目录（唯一事实源）。
//
// 口径（AUDIT-config-parameters-v7.1 §5）：
//   - 每个 config_items 键都必须在这里登记：key / 中文 label / 中文定义 / 单位 / 四域之一 /
//     类型 / 默认值 / 允许范围 / 是否热生效 / 运行时唯一读取点 / legacy 标记；
//   - 默认值只写一次：启动种子（Seed）与缺省回退（cfgval）共用；改默认值只改这里；
//   - SKU 身份（ID/名称/tier/周期/默认价）也只在这里定义一次，commerce 的 v7.1 目录、
//     pricing.<sku>.* 键、paywall 文案全部由它派生，避免“文案写一套、代码跑另一套”；
//   - Legacy=true 表示该键/该 SKU 已不由 config_items 驱动（旧文件价/未实现功能），
//     后台目录会明确标注；Seed=false 的 legacy 键不会写进 clean DB。
package configcatalog

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
)

// 四域（后台按此分组展示；顺序即展示顺序）。
var Domains = []string{"pricing", "quota", "model", "feature"}

// JobsSourcesDefault 岗位发现默认公司源（r21）。
// 只用实际可访问的公开 ATS board（2026-11-17 curl 实测）：Greenhouse 7 家 + Lever 2 家。
// Notion（greenhouse token=notion）返回 404，未放进默认启用的源；运营可在后台 jobs.sources 自行增删。
const JobsSourcesDefault = `[{"type":"greenhouse","token":"stripe","company":"Stripe","enabled":true},{"type":"greenhouse","token":"figma","company":"Figma","enabled":true},{"type":"greenhouse","token":"datadog","company":"Datadog","enabled":true},{"type":"greenhouse","token":"duolingo","company":"Duolingo","enabled":true},{"type":"greenhouse","token":"airbnb","company":"Airbnb","enabled":true},{"type":"greenhouse","token":"coinbase","company":"Coinbase","enabled":true},{"type":"greenhouse","token":"reddit","company":"Reddit","enabled":true},{"type":"lever","token":"spotify","company":"Spotify","enabled":true},{"type":"lever","token":"gopuff","company":"Gopuff","enabled":true}]`

// JobsH1BAliasesDefault 常见 ATS 简称 → USCIS Employer 名称（可被后台 jobs.h1b_aliases 覆盖/补充）。
// 只修正“名字归一化后仍对不上”的情况；未命中仍然是 unknown，不推断 sponsor。
const JobsH1BAliasesDefault = `{"Amazon":"AMAZON.COM SERVICES LLC","AWS":"AMAZON WEB SERVICES INC","Facebook":"META PLATFORMS, INC.","Google":"GOOGLE LLC","Meta":"META PLATFORMS, INC.","Microsoft":"MICROSOFT CORPORATION"}`

// DomainLabels 四域中文名（后台分组标题用）。
var DomainLabels = map[string]string{
	"pricing": "定价（pricing.*）",
	"quota":   "配额（quota.*）",
	"model":   "模型预算（model.*）",
	"feature": "功能开关（feature.*）",
}

// Def 一个运营参数的标准定义。
type Def struct {
	Key           string   `json:"key"`
	Label         string   `json:"label"`
	Description   string   `json:"description"` // 清晰中文定义（做什么、单位、0 的含义）
	Unit          string   `json:"unit"`
	Scope         string   `json:"scope"` // pricing | quota | model | feature
	Type          string   `json:"type"`  // number | bool | string
	Default       any      `json:"default"`
	Min           *float64 `json:"min,omitempty"`
	Max           *float64 `json:"max,omitempty"`
	Hot           bool     `json:"hot"`       // 改完是否同进程下一次请求生效
	Reference     string   `json:"reference"` // 运行时唯一读取点（标准引用点）
	Legacy        bool     `json:"legacy"`    // true = 运行时不读（旧文件价/未实现功能）
	Seed          bool     `json:"seed"`      // true = 启动幂等写入 config_items
	AliasOf       string   `json:"alias_of,omitempty"`
	CurrentSource string   `json:"current_source,omitempty"` // config_items | server.json
}

// SKUDef v7.1 付费墙 SKU 的唯一身份定义（commerce 目录由它派生）。
type SKUDef struct {
	ID             string
	Name           string
	Tier           string // brag | standard
	Period         string // monthly | quarterly | yearly
	PeriodDays     int
	Amount         float64
	IntroPrice     float64
	StoreProductID string
	Currency       string
}

// SKUs v7.1 目录（顺序 = 付费墙展示顺序）。
func SKUs() []SKUDef {
	return []SKUDef{
		{"brag_monthly", "Brag 会员 · 月付", "brag", "monthly", 30, 3.99, 0, storeProductIDBragMonthly, "USD"},
		{"brag_intro_first_month", "Brag 首月体验", "brag", "monthly", 30, 1.99, 1.99, storeProductIDBragIntro, "USD"},
		{"brag_annual", "Brag 会员 · 年付", "brag", "yearly", 365, 29.99, 0, storeProductIDBragAnnual, "USD"},
		{"std_monthly", "标准会员 · 月付", "standard", "monthly", 30, 19.99, 0, storeProductIDStdMonthly, "USD"},
		{"std_quarterly", "标准会员 · 季付", "standard", "quarterly", 90, 39.99, 0, storeProductIDStdQuarterly, "USD"},
		{"std_annual", "标准会员 · 年付", "standard", "yearly", 365, 99.99, 0, storeProductIDStdAnnual, "USD"},
	}
}

// SKU pricing 字段（每 SKU 5 个键：pricing.<sku>.<field>）。
var skuFields = []string{"amount", "currency", "period_days", "store_product_id", "intro_price"}

// PricingKey 生成 pricing.<sku>.<field>。
func PricingKey(skuID, field string) string { return "pricing." + skuID + "." + field }

// AmountKey 售价键（新口径）。
func AmountKey(skuID string) string { return PricingKey(skuID, "amount") }

// AliasKey 旧口径 pricing.<sku>（amount 兼容别名）。
func AliasKey(skuID string) string { return "pricing." + skuID }

func f(v float64) *float64 { return &v }

// quotaPeriodSuffix 周期后缀（与 entitlements 的键规则一致）。
var quotaPeriodSuffix = map[string]string{"month": "_per_month", "day": "_per_day", "lifetime": "_total"}

// QuotaKey 层级配额键：quota.<tier>.<feature>_per_month|_per_day|_total。
func QuotaKey(tier, feature, period string) string {
	return "quota." + tier + "." + feature + quotaPeriodSuffix[period]
}

func build() []Def {
	defs := []Def{}
	// r17：灰度 SKU（邀请制内测）的 grants 是邀请用户的月配额来源。
	// 标准档配额默认值从它派生（单一来源：catalog.gray_sku.grants），
	// 同时 quota.std.* 仍逐键登记、可在后台单独调整（付费档用）。
	gray := DefaultGraySKU()
	grant := func(feature string, fallback int) int {
		if n, ok := gray.Grant(feature); ok {
			return n
		}
		return fallback
	}

	// ---------- pricing：旧口径别名（仍作为 amount 兼容回退） ----------
	for _, sku := range SKUs() {
		d := Def{
			Key: AliasKey(sku.ID), Label: sku.Name + " · 售价（兼容别名）",
			Description: fmt.Sprintf("%s 的旧口径售价（USD）。仅在新键 %s 缺失时作为 amount 回退；新改价请改 %s（后台目录会把两者都显示）。",
				sku.Name, AmountKey(sku.ID), AmountKey(sku.ID)),
			Unit: "USD/期", Scope: "pricing", Type: "number", Default: sku.Amount,
			Min: f(0.01), Max: f(100000), Hot: true,
			Reference: "commerce.V71SKUs → cfgval.Float(pricing.<sku>.amount 缺失时回退本键)",
			Seed:      true, AliasOf: AmountKey(sku.ID), CurrentSource: "config_items",
		}
		defs = append(defs, d)
	}

	// ---------- pricing：v7.1 SKU 五参数 ----------
	for _, sku := range SKUs() {
		name := sku.Name
		defs = append(defs, []Def{
			{
				Key: PricingKey(sku.ID, "amount"), Label: name + " · 售价",
				Description: fmt.Sprintf("%s 的实际售价，单位 USD/计费周期。付费墙、mock 购买回执、purchases.price_usd 全部读它；改完下一次请求即生效。", name),
				Unit:        "USD/期", Scope: "pricing", Type: "number", Default: sku.Amount,
				Min: f(0.01), Max: f(100000), Hot: true,
				Reference: "commerce.V71SKUs / commerce.PurchaseMockV71（cfgval.Float）", Seed: true, CurrentSource: "config_items",
			},
			{
				Key: PricingKey(sku.ID, "currency"), Label: name + " · 币种",
				Description: fmt.Sprintf("%s 的结算币种（ISO 4217，如 USD/CNY）。付费墙价格符号与 purchases.currency 读它；当前 mock 通道只支持 USD。", name),
				Unit:        "币种码", Scope: "pricing", Type: "string", Default: sku.Currency,
				Hot: true, Reference: "commerce.V71SKUs（Currency）→ purchases.currency", Seed: true, CurrentSource: "config_items",
			},
			{
				Key: PricingKey(sku.ID, "period_days"), Label: name + " · 计费周期",
				Description: fmt.Sprintf("%s 的计费周期天数。订阅到期时间 = 购买时刻 + period_days（月=30、季=90、年=365），不再写死代码。", name),
				Unit:        "天", Scope: "pricing", Type: "number", Default: float64(sku.PeriodDays),
				Min: f(1), Max: f(3660), Hot: true,
				Reference: "commerce.PurchaseMockV71 → subscriptions.period_end / entitlements.expires_at", Seed: true, CurrentSource: "config_items",
			},
			{
				Key: PricingKey(sku.ID, "store_product_id"), Label: name + " · App Store 商品 ID",
				Description: fmt.Sprintf("%s 的 StoreKit 2 商品标识。真实 IAP 验票按它映射 tier；mock 购买只回显不校验。", name),
				Unit:        "字符串", Scope: "pricing", Type: "string", Default: sku.StoreProductID,
				Hot: true, Reference: "commerce.V71SKUs（StoreProductID）→ /api/paywall/config", Seed: true, CurrentSource: "config_items",
			},
			{
				Key: PricingKey(sku.ID, "intro_price"), Label: name + " · 首期优惠价",
				Description: fmt.Sprintf("%s 的首期优惠价（USD）；0 = 无首期优惠。首月体验是独立 SKU（brag_intro_first_month），本键用于客户端展示划线价/首期价。", name),
				Unit:        "USD", Scope: "pricing", Type: "number", Default: sku.IntroPrice,
				Min: f(0), Max: f(100000), Hot: true,
				Reference: "commerce.V71SKUs（IntroPrice）→ /api/paywall/config", Seed: true, CurrentSource: "config_items",
			},
		}...)
	}

	// ---------- pricing：面试包（一次性消耗品） ----------
	defs = append(defs,
		Def{
			Key: "pricing.interview_pack.amount", Label: "面试包 · 售价",
			Description: "面试包（一次性）售价，单位 USD。GET /api/interview/pack 的 price 与 mock 购买金额读它；改完立即生效。",
			Unit:        "USD/包", Scope: "pricing", Type: "number", Default: 9.99,
			Min: f(0.01), Max: f(100000), Hot: true,
			Reference: "httpapi.handleInterviewPack / /api/paywall/config（interview_pack 覆盖旧文件价）", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "pricing.interview_pack.currency", Label: "面试包 · 币种",
			Description: "面试包结算币种（ISO 4217）；价格符号由它决定。",
			Unit:        "币种码", Scope: "pricing", Type: "string", Default: "USD",
			Hot: true, Reference: "httpapi.handleInterviewPack", Seed: true, CurrentSource: "config_items",
		},
	)

	// ---------- pricing：统一产品 SKU 目录（r20） ----------
	defs = append(defs, Def{
		Key: SKUsKey, Label: "产品 SKU 目录（统一目录）",
		Description: "所有可售卖/可发放产品的唯一目录（JSON 数组）：id、name、kind=subscription|one_off|invite、tier=brag|standard|pack、price、currency、period_days、store_product_id、intro_price、active、sort、badge、description、grants{review,generate,align,diag,direction,coach,organize,interview_full,interview_quick,...}、model_policy{p1,p2,keyword_familiar,interview_report → wf_models.id}。订阅 = 现有 entitlement tier + 周期；one_off = 发次数/额度（review_single → review_pack；interview_pack → interview_full 次数）；面试额度 interview_full=完整面试、interview_quick=快面，旧键 interview 仅作 full 别名兼容，不写订阅；invite = 不售卖，只发邀请码。V71SKUs/付费墙/购买/邀请权益都读它；改完下一次请求生效。缺键/坏 JSON 回退内置 9 个默认 SKU。",
		Unit:        "JSON", Scope: "pricing", Type: "string", Default: DefaultCatalogSKUsJSON, Hot: true,
		Reference: "commerce.V71SKUs / V71SKU / PurchaseMockV71、invite.Service（gray_invite）、entitlements.Limit / ModelPolicyFor、llm.resolveRouteFor、GET /api/paywall/config.v71_skus、/api/admin/skus",
		Seed:      true, CurrentSource: "config_items",
	})

	// ---------- pricing：灰度 SKU（邀请制内测，r17；r20 起为兼容回退） ----------
	defs = append(defs, Def{
		Key: GraySKUKey, Label: "灰度 SKU（邀请制内测）",
		Description: "旧版邀请制内测定义（JSON 字符串，r20 兼容回退）。新目录 catalog.skus 中 id=gray_invite 存在时以新目录为准；仅当新目录缺失/无 invite SKU 时才读本键。字段：id（权益 sku 前缀，历史默认 std_invite）、period_days（邀请码未指定天数时的默认发放天数）、grants（邀请用户月配额）、active（false=停止新兑换）。改完下一次请求生效（已发出的邀请码保留发放时的 grant_days）。",
		Unit:        "JSON", Scope: "pricing", Type: "string", Default: GraySKUDefaultJSON, Hot: true,
		Reference: "invite.Service.Generate/Redeem、entitlements.Limit（邀请权益）、GET /api/invite/status、/api/paywall/config.gray_sku",
		Seed:      true, CurrentSource: "config_items",
	})

	// ---------- quota：层级配额（tier = free | brag | standard） ----------
	quota := func(key, label, desc, unit string, def float64, min, max float64, ref string) Def {
		return Def{Key: key, Label: label, Description: desc, Unit: unit, Scope: "quota",
			Type: "number", Default: def, Min: f(min), Max: f(max), Hot: true,
			Reference: ref, Seed: true, CurrentSource: "config_items"}
	}
	defs = append(defs,
		quota("quota.free.review_total", "免费 · 终身完整评审",
			"免费会员每个账号终身可发起的完整评审（P1）次数。0=不含；单位 次/终身。读取点 entitlements.Consume(feature=review)，失败退配额。",
			"次/终身", 50, 0, 100000, "entitlements.Consume(feature=review) ← resume.CreateReview；GET /api/home/status 剩余量"),
		quota("quota.free.generate_per_month", "免费 · 每月生成完整简历",
			"免费会员每个自然月（UTC）可用 P2 生成完整主简历的次数。默认 0=不含（P1 评审免费、P2 生成收费）；单位 次/月。扣减在 resume.StartRewrite 新建版本时；同 submission 重试/模板切换/导出不扣。0=PAYWALL_REQUIRED。",
			"次/月", 50, 0, 100000, "entitlements.Consume(feature=generate) ← resume.StartRewrite；GET /api/resume/generate/quota"),
		quota("quota.free.organize_per_month", "免费 · 每月 Brag 素材整理",
			"免费会员每月可用「整理进简历」（Brag 素材整理，r16）的次数。默认 0=不含（免费点整理返回 402 PAYWALL_REQUIRED，不跑模型）；单位 次/月。只整理素材，不生成简历、不出五席、不出分。失败自动退款（幂等）。",
			"次/月", 50, 0, 100000, "entitlements.Consume(feature=organize) ← resume.OrganizeMaterials；POST /api/brag/organize"),
		quota("quota.free.coach_per_month", "免费 · 每月教练卡",
			"免费会员每个自然月（UTC）可生成的 AI 教练卡次数。0=不含；单位 次/月。计数用 brag_coach_versions（source=ai/legacy）当月行数。",
			"次/月", 50, 0, 100000, "entitlements.Consume(feature=coach) ← httpapi.handleCoachGenerate"),
		quota("quota.free.coach_per_day", "免费 · 每日教练卡",
			"免费会员每个自然日（UTC）可生成的 AI 教练卡次数（与月额度同时生效，取更严者）。0=当日不可生成；单位 次/日。",
			"次/日", 50, 0, 10000, "entitlements.Consume(feature=coach) ← httpapi.handleCoachGenerate"),
		quota("quota.free.mining_deep_per_month", "免费 · 每月深度分析",
			"免费会员每个自然月（UTC）可发起的 S55 方向深度分析次数。默认 1；0=关闭；单位 次/月。Brag/标准会员不按此键限制（不受影响）。",
			"次/月", 50, 0, 100000, "entitlements.Consume(feature=mining_deep) ← httpapi.handleMiningDeepAnalysis"),
		quota("quota.free.direction_total", "免费 · 终身方向探索",
			"免费会员每个账号终身可发起的完整方向探索次数。0=不含；单位 次/终身；brag=0 表示 Brag 不含方向探索。",
			"次/终身", 50, 0, 100000, "entitlements.Consume(feature=direction) ← resume.StartDirection"),
		quota("quota.free.align_per_month", "免费 · 每月岗位对齐",
			"免费会员每月岗位对齐次数。0=不含（默认，免费需升级）；改成正数即对免费开放，无需改代码。",
			"次/月", 50, 0, 100000, "entitlements.Consume(feature=align) ← resume.StartVariant"),
		quota("quota.free.diag_per_month", "免费 · 每月简历体检",
			"免费会员每月简历体检（diag）次数。0=不含（默认）；单位 次/月。",
			"次/月", 50, 0, 100000, "entitlements.Consume(feature=diag) ← resume.CreateReview(kind=diag)"),
		quota("quota.free.tailor_per_month", "免费 · 每月投递版",
			"免费会员每个自然月（UTC）可生成的投递版（1 页精简版）次数。默认 1；单位 次/月。失败自动退款（幂等）；不覆盖主简历。",
			"次/月", 50, 0, 100000, "entitlements.Consume(feature=tailor) ← resume.StartTailor；POST /api/resume/tailor"),
		quota("quota.brag.review_total", "Brag · 终身完整评审",
			"Brag 会员终身完整评审次数。默认 0（Brag 不含完整评审）；与 review_per_month 同为 0 时返回 PAYWALL_REQUIRED。改成 >0 即对 Brag 开放对应额度。",
			"次/终身", 0, 0, 100000, "entitlements.Consume(feature=review) ← resume.CreateReview"),
		quota("quota.brag.review_per_month", "Brag · 每月完整评审",
			"Brag 会员每月完整评审次数。默认 0（Brag 不含完整评审）；改成 >0 后 Brag 用户下一次请求即可用，无需发布代码。",
			"次/月", 0, 0, 100000, "entitlements.Consume(feature=review) ← resume.CreateReview"),
		quota("quota.brag.generate_per_month", "Brag · 每月生成完整简历",
			"Brag 会员每个自然月（UTC）可用 P2 生成完整主简历的次数。默认 0（Brag 不含生成；即便 P1 配额被运营打开也要单独打开本键才能生成）；单位 次/月。同 submission 重试/模板切换/导出不扣。",
			"次/月", 0, 0, 100000, "entitlements.Consume(feature=generate) ← resume.StartRewrite；GET /api/resume/generate/quota"),
		quota("quota.brag.organize_per_month", "Brag · 每月 Brag 素材整理",
			"Brag 会员每月可用「整理进简历」（Brag 素材整理，r16）的次数。默认 1；单位 次/月。0=PAYWALL_REQUIRED；次数用完 → 429 QUOTA_EXCEEDED。只整理素材（materials/not_recommended/fit_summary），不生成简历、不出五席、不出分。",
			"次/月", 1, 0, 100000, "entitlements.Consume(feature=organize) ← resume.OrganizeMaterials；POST /api/brag/organize"),
		quota("quota.brag.coach_per_month", "Brag · 每月教练卡",
			"Brag 会员每个自然月（UTC）可生成的 AI 教练卡次数。默认 50；单位 次/月。计数用 notes_coach_cards 当月行数，改完下一次请求生效。",
			"次/月", 50, 0, 100000, "entitlements.Consume(feature=coach) ← httpapi.handleCoachGenerate"),
		quota("quota.brag.coach_per_day", "Brag · 每日教练卡",
			"Brag 会员每个自然日（UTC）可生成的 AI 教练卡次数。默认 10；与月额度同时生效（取更严者）。",
			"次/日", 10, 0, 10000, "entitlements.Consume(feature=coach) ← httpapi.handleCoachGenerate"),
		quota("quota.brag.align_per_month", "Brag · 每月岗位对齐",
			"Brag 会员每月岗位对齐次数。默认 1；单位 次/月。",
			"次/月", 1, 0, 100000, "entitlements.Consume(feature=align) ← resume.StartVariant"),
		quota("quota.brag.diag_per_month", "Brag · 每月简历体检",
			"Brag 会员每月简历体检次数。默认 1；单位 次/月。",
			"次/月", 1, 0, 100000, "entitlements.Consume(feature=diag) ← resume.CreateReview(kind=diag)"),
		quota("quota.brag.tailor_per_month", "Brag · 每月投递版",
			"Brag 会员每个自然月可生成的投递版次数。默认 0（Brag 不含投递版）；改成 >0 即开放。",
			"次/月", 0, 0, 100000, "entitlements.Consume(feature=tailor) ← resume.StartTailor"),
		quota("quota.brag.direction_total", "Brag · 终身方向探索",
			"Brag 会员方向探索次数。默认 0（Brag 不含方向探索）；改成 >0 即开放。",
			"次/终身", 0, 0, 100000, "entitlements.Consume(feature=direction) ← resume.StartDirection"),
		quota("quota.std.review_per_month", "标准 · 每月完整评审",
			"标准档每个自然月（UTC）可发起的完整评审次数。默认取灰度 SKU 的 grants.review（3）；单位 次/月。邀请制灰度下，持有邀请权益的账号月配额实时读 catalog.gray_sku.grants；付费档读本键。paywall 的 Includes 文案由该值实时生成。",
			"次/月", float64(grant("review", 3)), 0, 100000, "entitlements.Consume(feature=review) ← resume.CreateReview；commerce.V71SKUs Includes"),
		quota("quota.std.generate_per_month", "标准 · 每月生成完整简历",
			"标准档每个自然月（UTC）可用 P2 生成完整主简历的次数（每次新版本扣 1 次）。默认取灰度 SKU 的 grants.generate（3）；单位 次/月。邀请权益账号实时读 catalog.gray_sku.grants。同 submission 重试/模板切换/导出不扣；P2 失败自动退款（幂等）。paywall 的 Includes 文案实时读它。",
			"次/月", float64(grant("generate", 3)), 0, 100000, "entitlements.Consume(feature=generate) ← resume.StartRewrite；commerce.V71SKUs Includes"),
		quota("quota.std.organize_per_month", "标准 · 每月 Brag 素材整理",
			"标准档每月可用「整理进简历」（Brag 素材整理，r16）的次数。默认取灰度 SKU 的 grants.organize（1）；单位 次/月。邀请权益账号实时读 catalog.gray_sku.grants。拿到结果后可勾选素材 → 一键 merge 预览 → 进入评审主流程（不自动写简历）。次数用完 → 429 QUOTA_EXCEEDED。",
			"次/月", float64(grant("organize", 1)), 0, 100000, "entitlements.Consume(feature=organize) ← resume.OrganizeMaterials；POST /api/brag/organize"),
		quota("quota.std.coach_per_month", "标准 · 每月教练卡",
			"标准档每个自然月（UTC）可生成的 AI 教练卡次数。默认取灰度 SKU 的 grants.coach（10）；计数用 brag_coach_versions（source=ai/legacy）当月行数。邀请权益账号实时读 catalog.gray_sku.grants。",
			"次/月", float64(grant("coach", 10)), 0, 100000, "entitlements.Consume(feature=coach) ← httpapi.handleCoachGenerate"),
		quota("quota.std.coach_per_day", "标准 · 每日教练卡",
			"标准会员每个自然日（UTC）可生成的 AI 教练卡次数。默认 10；与月额度同时生效。",
			"次/日", 10, 0, 10000, "entitlements.Consume(feature=coach) ← httpapi.handleCoachGenerate"),
		quota("quota.std.align_per_month", "标准 · 每月岗位对齐",
			"标准档每月岗位对齐（standard/light）次数。默认取灰度 SKU 的 grants.align（2）；单位 次/月；paywall 文案实时读它。邀请权益账号实时读 catalog.gray_sku.grants。",
			"次/月", float64(grant("align", 2)), 0, 100000, "entitlements.Consume(feature=align) ← resume.StartVariant"),
		quota("quota.std.diag_per_month", "标准 · 每月简历体检",
			"标准档每月简历体检次数。默认取灰度 SKU 的 grants.diag（1）；单位 次/月。邀请权益账号实时读 catalog.gray_sku.grants。",
			"次/月", float64(grant("diag", 1)), 0, 100000, "entitlements.Consume(feature=diag) ← resume.CreateReview(kind=diag)"),
		quota("quota.std.tailor_per_month", "标准 · 每月投递版",
			"标准档每个自然月（UTC）可生成的投递版（1 页精简版）次数。默认取灰度 SKU 的 grants.tailor（3）；单位 次/月。失败自动退款；不覆盖主简历。",
			"次/月", float64(grant("tailor", 3)), 0, 100000, "entitlements.Consume(feature=tailor) ← resume.StartTailor；POST /api/resume/tailor"),
		quota("quota.std.direction_per_month", "标准 · 每月方向探索",
			"标准档每月方向探索次数。默认取灰度 SKU 的 grants.direction（1）；单位 次/月；paywall 文案实时读它。邀请权益账号实时读 catalog.gray_sku.grants。",
			"次/月", float64(grant("direction", 1)), 0, 100000, "entitlements.Consume(feature=direction) ← resume.StartDirection"),
		Def{
			Key: "quota.review.rerun_soft_cap", Label: "评审 rerun 软上限（预留）",
			Description: "预留键：同一份评审允许重新生成的软上限次数。当前版本 rerun/staleness 尚未实现，运行时未读取；不是死代码而是未开发功能，已在目录标注 legacy。",
			Unit:        "次", Scope: "quota", Type: "number", Default: float64(10), Min: f(0), Max: f(100), Hot: false,
			Reference: "未读取（rerun 未实现；IMPLEMENTATION-STATUS §2）", Legacy: true, Seed: true, CurrentSource: "config_items",
		},
		quota("quota.discovery.total", "方向发现 · 终身总预算",
			"方向发现 S51（initial_match）每个账号的终身调用预算。默认 50；单位 次/终身。用尽后给确定性兜底卡，不堵路。",
			"次/终身", 50, 0, 1000000, "entitlements.Consume(feature=discovery) ← httpapi.handleDiscoveryMatch"),
		quota("quota.discovery.daily", "方向发现 · 每日预算",
			"方向发现 S51 每个账号每个自然日（UTC）的调用预算。默认 20；单位 次/日；与终身总预算同时生效。",
			"次/日", 20, 0, 100000, "entitlements.Consume(feature=discovery) ← httpapi.handleDiscoveryMatch"),
		quota("quota.mining.per_month", "盘点 · 每月次数",
			"挖掘/盘点（mining run）每个账号每个自然月的次数。默认 10；单位 次/月；所有 tier 共用。0=关闭盘点。",
			"次/月", 10, 0, 100000, "entitlements.Consume(feature=mining) ← httpapi.handleMiningRun；v51MiningGate"),
		quota("quota.interview_pack.size", "面试包 · 每包场次",
			"一个面试包含的完整模拟面试场次数（interview_full）。默认 5；GET /api/interview/pack 的 total/left 与 paywall 面试包文案读它。",
			"场/包", 5, 1, 1000, "httpapi.handleInterviewPack / /api/paywall/config（interview_pack includes）"),
	)

	// ---------- model：P1/P2 预算与 B001 上限 ----------
	defs = append(defs,
		Def{
			Key: "model.p1_budget_in", Label: "P1 输入预算",
			Description: "P1 评审单次输入的硬上限（token）。构建 prompt 后按 4 字符/token 估算，超限截断并打 [INPUT TRUNCATED] 标记 + 服务端日志；默认 100000。",
			Unit:        "token", Scope: "model", Type: "number", Default: float64(100000), Min: f(1000), Max: f(1000000), Hot: true,
			Reference: "resume.p1BudgetIn → resume.capInputPrompt，在 resume.RunReview 调用模型前", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "model.p1_budget_out", Label: "P1 输出预算",
			Description: "P1 评审单次输出的 max_tokens（思考+正文总预算）。默认 300000（DeepSeek 输出上限 384k，不人为卡在 80k）；改完下一次 P1 调用即用新值（服务端日志 [resume] P1 max_tokens=... 与 data/llm_logs/*_res.json 的 max_tokens 可证）。",
			Unit:        "token", Scope: "model", Type: "number", Default: float64(300000), Min: f(1000), Max: f(300000), Hot: true,
			Reference: "resume.p1BudgetOut → llm.CompleteText(maxTokens)", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "model.p2_budget_in", Label: "P2 输入预算",
			Description: "P2 简历重写单次输入的硬上限（token）。超限按 4 字符/token 截断并标记；默认 100000。",
			Unit:        "token", Scope: "model", Type: "number", Default: float64(100000), Min: f(1000), Max: f(1000000), Hot: true,
			Reference: "resume.p2BudgetIn → resume.capInputPrompt，在 resume.RunRewrite 调用模型前", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "model.p2_budget_out", Label: "P2 输出预算",
			Description: "P2 简历重写单次输出的 max_tokens。默认 300000；改完下一次 P2 调用即生效。",
			Unit:        "token", Scope: "model", Type: "number", Default: float64(300000), Min: f(1000), Max: f(300000), Hot: true,
			Reference: "resume.p2BudgetOut → llm.CompleteText(maxTokens)", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "model.brag_context_max_tokens", Label: "B001 上下文上限",
			Description: "Merge 生成的 B001 证据上下文 token 上限（钳制 1000–5000，>5000 按 5000）。默认 5000；注入 P1 时使用。",
			Unit:        "token", Scope: "model", Type: "number", Default: float64(5000), Min: f(1000), Max: f(5000), Hot: true,
			Reference: "resume.b001MaxTokens → resume.buildCandidateContext / P1 注入", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "model.brag_organize_budget_out", Label: "Brag 素材整理输出预算",
			Description: "「整理进简历」（Brag 素材整理，r16）单次输出的 max_tokens。默认 8000：输出是 materials/not_recommended/fit_summary 的结构化 JSON（≤12 条素材），不是完整简历。改完下一次请求即生效。",
			Unit:        "token", Scope: "model", Type: "number", Default: float64(8000), Min: f(1000), Max: f(20000), Hot: true,
			Reference: "resume.OrganizeMaterials → llm.CompleteText(maxTokens)（POST /api/brag/organize）", Seed: true, CurrentSource: "config_items",
		},
	)

	// ---------- feature：功能开关（写清关闭后影响哪个入口） ----------
	defs = append(defs,
		Def{
			Key: "feature.merge", Label: "证据合并总开关",
			Description: "Merge（证据合并 / B001）总开关。关闭后 POST /api/merge/sessions 返回 FEATURE_DISABLED，P1 不再注入 B001；默认开。",
			Unit:        "布尔", Scope: "feature", Type: "bool", Default: true, Hot: true,
			Reference: "resume.requireMergeTier（resume.CreateMergeSession）", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "feature.merge_requires_standard", Label: "证据合并仅限标准会员",
			Description: "true 时 Brag 会员调用 Merge 返回 PAYWALL_REQUIRED；false 时 Brag 也可合并（仍受 feature.merge 总开关约束）。",
			Unit:        "布尔", Scope: "feature", Type: "bool", Default: true, Hot: true,
			Reference: "resume.requireMergeTier", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "feature.ask_ledger", Label: "评审 ask 卡回写开关",
			Description: "评审报告里 ask 卡（向用户补问）回写开关。关闭后 POST /api/review/card/ask 返回 FEATURE_DISABLED；默认开。",
			Unit:        "布尔", Scope: "feature", Type: "bool", Default: true, Hot: true,
			Reference: "httpapi.handleReviewAsk", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "feature.direction_mining", Label: "方向挖掘（S55 深度分析）开关",
			Description: "方向挖掘 / 深度分析入口开关。关闭后 POST /api/mining/deep-analysis 返回 FEATURE_DISABLED；默认开。",
			Unit:        "布尔", Scope: "feature", Type: "bool", Default: true, Hot: true,
			Reference: "httpapi.handleMiningDeepAnalysis", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "feature.light_align", Label: "轻量岗位对齐开关",
			Description: "轻量岗位对齐（align mode=light）开关。关闭后 POST /api/resume/variants（mode=light）返回 FEATURE_DISABLED；默认开。",
			Unit:        "布尔", Scope: "feature", Type: "bool", Default: true, Hot: true,
			Reference: "resume.StartVariant（mode=light）", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "feature.payments", Label: "付费模式总开关",
			Description: "false=邀请制灰度（不收费）：POST /api/purchase/mock（含 v7.1 SKU）返回 403 PAYMENTS_DISABLED；iOS 付费墙隐藏购买按钮与价格、改为邀请码兑换；首页/权益卡显示「邀请制内测 · 剩余 N 天」。true=恢复付费（价格/SKU 配置原样保留，改回即可售卖）。默认 false。",
			Unit:        "布尔", Scope: "feature", Type: "bool", Default: false, Hot: true,
			Reference: "httpapi.handlePurchaseMock（403 PAYMENTS_DISABLED）、/api/paywall/config.payments_enabled、/api/home/status、iOS PaywallView",
			Seed:      true, CurrentSource: "config_items",
		},
		Def{
			Key: "iap.enabled", Label: "IAP 购买入口开关",
			Description: "true=以后在 App 内展示购买入口（正式付费墙）；false=不显示任何购买入口（邀请码解锁维持现状）。只影响 UI；/api/iap/verify 与 /notify 始终可用（便于联调/调试页）。默认 false。",
			Unit:        "布尔", Scope: "feature", Type: "bool", Default: false, Hot: true,
			Reference: "GET /api/iap/products.enabled、iOS（以后正式 UI 读它；当前仅 DEBUG 调试页）", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "feature.student_mode", Label: "学生模式入口开关",
			Description: "学生模式入口开关。关闭后 GET /api/student/entry 与 POST /api/student/mode 返回 FEATURE_DISABLED（学生域其它读写端点不单独逐个关，避免半开状态）；默认开。",
			Unit:        "布尔", Scope: "feature", Type: "bool", Default: true, Hot: true,
			Reference: "httpapi.handleStudentEntry / handleStudentMode", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "feature.student_review_v2", Label: "学生评审 v2 开关",
			Description: "学生评审/重写独立线（/api/student/resume/v2/*）总开关。关闭后所有 v2 路由返回 409 FEATURE_DISABLED；默认开。与 feature.student_mode（模式入口）区分。",
			Unit:        "布尔", Scope: "feature", Type: "bool", Default: true, Hot: true,
			Reference: "httpapi.requireStudentV2（routesStudentResumeV2 统一 gate）", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "jobs.sources", Label: "岗位发现 · 公开 ATS 公司源",
			Description: "岗位发现 MVP 的公司源清单（JSON 字符串）。每项字段：type=greenhouse|lever、token=公司 board token、company=展示公司名、enabled=是否抓取（缺省 true）。只允许公开 ATS 公共 API（Greenhouse boards-api / Lever postings），不抓 LinkedIn/Indeed、不代理投递。改完下一次 POST /api/admin/jobs/ingest 生效（不在启动时抓取）；不可用的源会在 ingest 响应里逐源报错。",
			Unit:        "JSON 数组", Scope: "feature", Type: "string", Default: JobsSourcesDefault, Hot: true,
			Reference: "jobs.LoadSources → POST /api/admin/jobs/ingest / GET /api/jobs", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "jobs.h1b_aliases", Label: "H-1B 公司名手动别名",
			Description: "ATS 公司名 → USCIS Employer 名称的手动映射（JSON 对象，如 {\"Stripe\":\"STRIPE INC\"}）。用于修正公司名归一化后仍匹配不上的情况；保存后下一次岗位查询/刷新生效。只影响 historic 匹配，不会把未命中写成 no_sponsor。后台入口：/admin/product/jobs。",
			Unit:        "JSON 对象", Scope: "feature", Type: "string", Default: JobsH1BAliasesDefault, Hot: true,
			Reference: "jobs.LoadH1BAliases → jobs.LookupH1B / RefreshVisaSignals", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "jobs.discovery.provider", Label: "AI 发现 · 搜索 Provider",
			Description: "岗位源 AI 发现使用的公开搜索服务：tavily / brave / serpapi / none。none=不调用外部搜索（推荐仍可用 LLM 直接提名 + 服务端 ATS 实测）。与 /admin/platform/sources（RSS/F5Bot 出站内容来源）是两套 IA，互不影响。改完下一次推荐/测试生效。",
			Unit:        "tavily|brave|serpapi|none", Scope: "feature", Type: "string", Default: "none", Hot: true,
			Reference: "jobs.LoadDiscoveryConfig / jobs.NewSearchProvider（AI 发现卡片 / recommend-sources）", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "jobs.discovery.api_key_env", Label: "AI 发现 · API Key 环境变量名",
			Description: "只存环境变量名（如 TAVILY_API_KEY），不存明文 key；服务端测试/推荐时从 env 读取，接口不回显。环境变量缺失时状态为「未配置」，自动回退服务端 ATS 源验证，不阻塞。",
			Unit:        "环境变量名", Scope: "feature", Type: "string", Default: "TAVILY_API_KEY", Hot: true,
			Reference: "jobs.LoadDiscoveryConfig / jobs.NewSearchProvider（os.Getenv）", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "jobs.discovery.base_url", Label: "AI 发现 · 搜索 API Base URL",
			Description: "可选；留空用 provider 默认官方地址。填写时必须 http(s)://，用于代理/自建网关；仅 admin 可改。",
			Unit:        "URL", Scope: "feature", Type: "string", Default: "", Hot: true,
			Reference: "jobs.NewSearchProvider（Tavily/Brave/SerpAPI base）", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "jobs.discovery.monthly_credit_limit", Label: "AI 发现 · 本月搜索额度",
			Description: "公开搜索 API 的每月 credit 上限（默认 1000）。每次测试/搜索按 1 credit 估算，写 admin_audit；用尽后测试/搜索拒绝，不影响岗位/LLM 推荐主流程。",
			Unit:        "credit/月", Scope: "feature", Type: "number", Default: float64(1000), Min: f(1), Max: f(100000), Hot: true,
			Reference: "jobs.RunDiscoveryTest / jobs.DiscoveryUsage", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "jobs.discovery.auto_recommend_enabled", Label: "AI 发现 · 自动补源开关",
			Description: "true 时，admin ingest 后若启用岗位源少于 jobs.discovery.min_sources，后台自动跑一次岗位源推荐（LLM 提名 + ATS 实测，验证通过自动加入）；受 jobs.discovery.daily_limit 限制。默认 false，不默认烧 LLM/搜索额度。",
			Unit:        "布尔", Scope: "feature", Type: "bool", Default: false, Hot: true,
			Reference: "httpapi.kickAutoRecommendJobs", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "jobs.discovery.min_sources", Label: "AI 发现 · 源不足阈值",
			Description: "启用岗位源少于该数量时，且 jobs.discovery.auto_recommend_enabled=true，才自动补源；默认 8，范围 1–50。",
			Unit:        "个", Scope: "feature", Type: "number", Default: float64(8), Min: f(1), Max: f(50), Hot: true,
			Reference: "httpapi.kickAutoRecommendJobs", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "jobs.discovery.daily_limit", Label: "AI 发现 · 每日自动推荐次数",
			Description: "自动补源的每日上限（默认 1，范围 1–24）。按 UTC 当天 admin_audit 的 jobs_recommend_sources_auto 行数计数；手动按钮不受此限制。",
			Unit:        "次/天", Scope: "feature", Type: "number", Default: float64(1), Min: f(1), Max: f(24), Hot: true,
			Reference: "httpapi.kickAutoRecommendJobs", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "jobs.auto_recommend_enabled", Label: "岗位源 LLM 自动推荐开关",
			Description: "true 时，每次 admin 抓取岗位后若启用源数量低于 jobs.auto_recommend_min_sources，后台会用 JOB_SOURCE_DISCOVERY_EN 自动推荐一次（每 24 小时最多一次，验证通过自动加入并抓取）；默认 false，避免默认烧 LLM。改完下一次 admin ingest 生效。",
			Unit:        "布尔", Scope: "feature", Type: "bool", Default: false, Hot: true,
			Reference: "httpapi.kickAutoRecommendJobs（POST /api/admin/jobs/ingest 成功后）", Seed: true, CurrentSource: "config_items",
		},
		Def{
			Key: "jobs.auto_recommend_min_sources", Label: "岗位源不足阈值",
			Description: "启用岗位源少于该数量时，auto_recommend_enabled=true 才触发自动推荐；默认 6，范围 1–20。只影响 admin ingest 后的自动补源，不影响用户端。",
			Unit:        "个", Scope: "feature", Type: "number", Default: float64(6), Min: f(1), Max: f(20), Hot: true,
			Reference: "httpapi.kickAutoRecommendJobs", Seed: true, CurrentSource: "config_items",
		},
	)

	// ---------- legacy：旧 SKU（价格在 server.json，不在 config_items） ----------
	legacy := func(key, label, desc, unit string, def float64) Def {
		return Def{
			Key: key, Label: label, Description: desc, Unit: unit, Scope: "pricing",
			Type: "number", Default: def, Hot: false,
			Reference: "config/server.json → pricing.table（旧 SKU 文件价，运行时不读 config_items；改配置中心不生效）",
			Legacy:    true, Seed: false, CurrentSource: "server.json",
		}
	}
	defs = append(defs,
		legacy("pricing.pro_quarterly", "旧 SKU · Pro 季度订阅（legacy）",
			"v12 旧 CN 订阅 SKU（¥29.7/季），价格在 config/server.json；v7.1 运行时不再读 config_items。保留仅用于存量兼容与目录说明。", "CNY", 29.7),
		legacy("pricing.campaign", "旧 SKU · 作战包（legacy）",
			"v12 旧一次性 SKU（¥29），已停售；价格在 config/server.json，运行时不再读 config_items。", "CNY", 29),
		legacy("pricing.sprint_pack", "旧 SKU · 高品质冲刺包（legacy）",
			"v12 旧一次性 SKU（¥9.9），已停售；价格在 config/server.json，运行时不再读 config_items。", "CNY", 9.9),
		legacy("pricing.interview_pack", "旧 · 面试包文件价（legacy）",
			"config/server.json 里的面试包旧价（$9.99）。v7.1 运行时改读 config_items：pricing.interview_pack.amount + quota.interview_pack.size；本键仅目录留档。", "USD", 9.99),
	)
	return defs
}

var (
	once    sync.Once
	all     []Def
	byKey   map[string]Def
	skuByID map[string]SKUDef
)

func initOnce() {
	once.Do(func() {
		all = build()
		byKey = make(map[string]Def, len(all))
		for _, d := range all {
			if _, dup := byKey[d.Key]; dup {
				panic("configcatalog: 重复键 " + d.Key)
			}
			byKey[d.Key] = d
		}
		skuByID = make(map[string]SKUDef)
		for _, sku := range SKUs() {
			skuByID[sku.ID] = sku
		}
	})
}

// All 全部键定义（顺序固定：pricing → quota → model → feature → legacy）。
func All() []Def {
	initOnce()
	out := make([]Def, len(all))
	copy(out, all)
	return out
}

// ByKey 按键查定义。
func ByKey(key string) (Def, bool) {
	initOnce()
	d, ok := byKey[key]
	return d, ok
}

// SKUByID 按 SKU ID 查身份定义。
func SKUByID(id string) (SKUDef, bool) {
	initOnce()
	s, ok := skuByID[id]
	return s, ok
}

// DefaultFor 默认值（缺省回退用）。
func DefaultFor(key string) (any, bool) {
	d, ok := ByKey(key)
	if !ok {
		return nil, false
	}
	return d.Default, true
}

// IntDefault 数值键默认值（缺失/类型不符 → fallback）。
func IntDefault(key string, fallback int) int {
	d, ok := ByKey(key)
	if !ok {
		return fallback
	}
	switch v := d.Default.(type) {
	case int:
		return v
	case float64:
		return int(v)
	}
	return fallback
}

// BoolDefault 布尔键默认值（缺失 → fallback）。
func BoolDefault(key string, fallback bool) bool {
	d, ok := ByKey(key)
	if !ok {
		return fallback
	}
	if v, ok := d.Default.(bool); ok {
		return v
	}
	return fallback
}

// StringDefault 字符串键默认值（缺失 → fallback）。
func StringDefault(key string, fallback string) string {
	d, ok := ByKey(key)
	if !ok {
		return fallback
	}
	if v, ok := d.Default.(string); ok {
		return v
	}
	return fallback
}

// CheckValue 类型与范围校验（后台改值前调用；pricing 金额必须 > 0）。
func CheckValue(key string, value any) error {
	d, ok := ByKey(key)
	if !ok {
		return fmt.Errorf("未登记的配置键 %s（先在 configcatalog 登记定义再改）", key)
	}
	switch d.Type {
	case "bool":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("%s 需要布尔值 true/false", key)
		}
	case "string":
		if _, ok := value.(string); !ok {
			return fmt.Errorf("%s 需要字符串", key)
		}
	case "number":
		var fv float64
		switch v := value.(type) {
		case float64:
			fv = v
		case int:
			fv = float64(v)
		case int64:
			fv = float64(v)
		default:
			return fmt.Errorf("%s 需要数值", key)
		}
		if d.Min != nil && fv < *d.Min {
			return fmt.Errorf("%s 不能小于 %v（当前 %v）", key, *d.Min, fv)
		}
		if d.Max != nil && fv > *d.Max {
			return fmt.Errorf("%s 不能大于 %v（当前 %v）", key, *d.Max, fv)
		}
		if strings.HasPrefix(key, "pricing.") && fv <= 0 {
			return fmt.Errorf("%s 价格必须大于 0", key)
		}
	}
	return nil
}

/* ---------- 启动种子 ---------- */

// Seed 幂等写入全部 Seed=true 的默认值（INSERT OR IGNORE，不覆盖已有值）。
// 升级兼容：pricing.<sku>.amount 缺失时，若旧别名 pricing.<sku> 已有运营改过的值，
// 用别名值作为 amount 初值，避免升级把已调价悄悄打回默认价。
func Seed(db *sql.DB) int {
	initOnce()
	seedDefs := make([]Def, 0, len(all))
	for _, d := range all {
		if d.Seed {
			seedDefs = append(seedDefs, d)
		}
	}
	rawDefs, _ := json.Marshal(seedDefs)
	sum := sha256.Sum256(rawDefs)
	seedHash := hex.EncodeToString(sum[:])
	var stored string
	_ = db.QueryRow(`SELECT value FROM kv WHERE key=?`, "configcatalog.seed.hash").Scan(&stored)
	skipInsert := stored == seedHash
	if !skipInsert && stored == "" && len(seedDefs) > 0 {
		// 旧库无 marker：一次 IN 查询确认所有默认键都在，是则只补 marker，不逐条 INSERT。
		ph := make([]string, len(seedDefs))
		args := make([]any, len(seedDefs))
		for i, d := range seedDefs {
			ph[i] = "?"
			args[i] = d.Key
		}
		var have int
		if err := db.QueryRow(`SELECT COUNT(*) FROM config_items WHERE key IN (`+strings.Join(ph, ",")+`)`, args...).Scan(&have); err == nil && have == len(seedDefs) {
			skipInsert = true
		}
	}
	n := 0
	now := time.Now().UTC().Format(time.RFC3339)
	if !skipInsert {
		for _, d := range seedDefs {
			def := d.Default
			if d.AliasOf == "" && strings.HasPrefix(d.Key, "pricing.") && strings.HasSuffix(d.Key, ".amount") {
				skuID := strings.TrimSuffix(strings.TrimPrefix(d.Key, "pricing."), ".amount")
				if v, ok := legacyAliasAmount(db, AliasKey(skuID)); ok {
					def = v
				}
			}
			b, err := json.Marshal(def)
			if err != nil {
				continue
			}
			res, err := db.Exec(`INSERT OR IGNORE INTO config_items(key,value_json,updated_at) VALUES(?,?,?)`,
				d.Key, string(b), now)
			if err != nil {
				log.Printf("[configcatalog] seed %s 失败: %v", d.Key, err)
				continue
			}
			if k, _ := res.RowsAffected(); k > 0 {
				n++
			}
		}
	}
	// r46a：旧库 model.p1/p2_budget_out 若仍是旧默认 80000 → 一次性升级 300000
	// （管理员显式改成别的值不覆盖；幂等）。
	if un := UpgradeLegacyBudgetDefaults(db); un > 0 {
		log.Printf("[configcatalog] model.p1/p2_budget_out 旧默认 80000 → 300000：升级 %d 个键", un)
	}
	// r27：存量库的 catalog.skus 是 r20 形态（没有 interview_full/interview_quick）。
	// INSERT OR IGNORE 不会改已有值，这里再做一次幂等、非破坏性的按 SKU 补齐；
	// 有变更时走配置中心发布单 + admin_audit，可在后台回滚。失败只告警、不阻塞启动。
	if m, merr := EnsureCatalogSKUInterviewGrants(db); merr != nil {
		log.Printf("[configcatalog] catalog.skus 面试额度自动补齐跳过（保留原值，下次启动重试）: %v", merr)
	} else if m.SKUsChanged > 0 {
		log.Printf("[configcatalog] catalog.skus 面试额度自动补齐：%d 个 SKU / %d 个键（release=%s）",
			m.SKUsChanged, m.GrantsAdded, m.ReleaseID)
	}
	// r69：存量目录补齐 SKU 模型策略（只补缺失键；已有/运营清空的 {} 绝不覆盖）。
	if n, merr := EnsureCatalogSKUModelPolicies(db); merr != nil {
		log.Printf("[configcatalog] catalog.skus 模型策略自动补齐跳过（保留原值，下次启动重试）: %v", merr)
	} else if n > 0 {
		log.Printf("[configcatalog] catalog.skus 模型策略自动补齐：%d 个 SKU", n)
	}
	// r30：非学生 SKU StoreKit 商品 ID 改名（com.pivotpath.* → com.notetooffer.app.*）。
	// 干净库出厂默认已是新 ID，0 变化；存量库按已知旧 ID 精确替换，走发布单 + 审计，可回滚。
	// 失败只告警、不阻塞启动。
	if m, merr := EnsureCatalogSKUStoreProductIDs(db); merr != nil {
		log.Printf("[configcatalog] catalog.skus 商品 ID 改名跳过（保留原值，下次启动重试）: %v", merr)
	} else if m.SKUsChanged > 0 {
		log.Printf("[configcatalog] catalog.skus 商品 ID 改名：%d 个 SKU（release=%s）",
			m.SKUsChanged, m.ReleaseID)
	}
	// r48a：存量库补齐新默认 SKU（student_season/student_annual 等），只追加缺失 ID，不改已有价格/grants。
	if m, merr := EnsureCatalogSKUMissingDefaults(db); merr != nil {
		log.Printf("[configcatalog] catalog.skus 缺失默认 SKU 追加跳过（保留原值，下次启动重试）: %v", merr)
	} else if len(m.Added) > 0 {
		log.Printf("[configcatalog] catalog.skus 追加缺失默认 SKU：%v（release=%s）", m.Added, m.ReleaseID)
	}
	_, _ = db.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, "configcatalog.seed.hash", seedHash)
	return n
}

// SeedStartup 是启动路径专用快路径：已有数据且无版本变化时连目录升级检查也跳过。
// 测试/迁移路径继续用 Seed（保留“改 catalog.skus 后再 Seed 会触发迁移”的语义）。
func SeedStartup(db *sql.DB) int {
	initOnce()
	seedDefs := make([]Def, 0, len(all))
	for _, d := range all {
		if d.Seed {
			seedDefs = append(seedDefs, d)
		}
	}
	rawDefs, _ := json.Marshal(seedDefs)
	sum := sha256.Sum256(rawDefs)
	seedHash := hex.EncodeToString(sum[:])
	var stored string
	_ = db.QueryRow(`SELECT value FROM kv WHERE key=?`, "configcatalog.seed.hash").Scan(&stored)
	if stored == seedHash {
		return 0
	}
	if stored == "" && len(seedDefs) > 0 {
		ph := make([]string, len(seedDefs))
		args := make([]any, len(seedDefs))
		for i, d := range seedDefs {
			ph[i] = "?"
			args[i] = d.Key
		}
		var have int
		if err := db.QueryRow(`SELECT COUNT(*) FROM config_items WHERE key IN (`+strings.Join(ph, ",")+`)`, args...).Scan(&have); err == nil && have == len(seedDefs) {
			_, _ = db.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
				ON CONFLICT(key) DO UPDATE SET value=excluded.value`, "configcatalog.seed.hash", seedHash)
			return 0
		}
	}
	return Seed(db)
}

// UpgradeLegacyBudgetDefaults r46a：把仍等于旧默认 80000 的 P1/P2 输出预算升级到 300000。
// 只精确匹配旧默认值；管理员显式改过（如 60000/120000）一律不动。返回升级键数（幂等）。
func UpgradeLegacyBudgetDefaults(db *sql.DB) int {
	if db == nil {
		return 0
	}
	pairs := []string{"model.p1_budget_out", "model.p2_budget_out"}
	n := 0
	for _, key := range pairs {
		var raw string
		if err := db.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, key).Scan(&raw); err != nil {
			continue
		}
		var v float64
		if json.Unmarshal([]byte(raw), &v) != nil || v != 80000 {
			continue
		}
		if _, err := db.Exec(`UPDATE config_items SET value_json=?, updated_at=? WHERE key=?`,
			"300000", time.Now().UTC().Format(time.RFC3339), key); err != nil {
			log.Printf("[configcatalog] %s 旧默认升级失败: %v", key, err)
			continue
		}
		n++
	}
	return n
}

func legacyAliasAmount(db *sql.DB, key string) (float64, bool) {
	var raw string
	if err := db.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, key).Scan(&raw); err != nil {
		return 0, false
	}
	var v float64
	if json.Unmarshal([]byte(raw), &v) != nil || v <= 0 {
		return 0, false
	}
	return v, true
}
