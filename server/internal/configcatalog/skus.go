// skus.go — 统一产品 SKU 目录（r20）：config_items key `catalog.skus`。
//
// 口径（父任务 r20）：
//   - 所有可售卖/可发放产品（订阅 / 单次包 / 邀请制）都由同一份 JSON 数组定义；
//     Admin 可增/改/复制/停用/排序，改价格/权益/周期后 App 不用发版；
//   - 缺键/坏 JSON 时回退到本文件里的内置定义（6 订阅 + interview_pack + review_single +
//     gray_invite），保证旧库/脏配置不会打挂付费墙；
//   - 邀请制灰度也纳入同一结构：catalog.skus 中 id=gray_invite 优先；旧键
//     catalog.gray_sku 保留兼容，冲突时新目录优先；
//   - 校验：id 唯一、kind 合法、price>=0、period_days>0（invite/one_off 可 0）、grants 非负、
//     store_product_id 唯一（空可重复）。
package configcatalog

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
)

// SKUsKey 产品 SKU 目录在 config_items 的键（唯一事实源）。
const SKUsKey = "catalog.skus"

// InviteSKUID 默认邀请制 SKU 的 id（catalog.skus 中优先识别它）。
const InviteSKUID = "gray_invite"

// r30：非学生 SKU 的 StoreKit 商品 ID（产品改名 NoteToOffer、bundle id 改
// com.notetooffer.app；App Store 商品 ID 上架后不可改，现在商品未创建，是最后改名窗口）。
// 唯一事实源：内置默认目录 / r30 迁移映射 / 测试统一引用这些常量，避免默认与迁移漂移。
const (
	storeProductIDBragMonthly   = "com.notetooffer.app.brag.monthly"
	storeProductIDBragIntro     = "com.notetooffer.app.brag.intro"
	storeProductIDBragAnnual    = "com.notetooffer.app.brag.annual"
	storeProductIDStdMonthly    = "com.notetooffer.app.std.monthly"
	storeProductIDStdQuarterly  = "com.notetooffer.app.std.quarterly"
	storeProductIDStdAnnual     = "com.notetooffer.app.std.annual"
	storeProductIDInterviewPack = "com.notetooffer.app.pack.interview"
	storeProductIDReviewSingle  = "com.notetooffer.app.pack.review"
	storeProductIDStudentSeason = "com.notetooffer.app.student.season"
	storeProductIDStudentAnnual = "com.notetooffer.app.student.annual"
)

// 合法 kind / tier。
var (
	SKUKinds = []string{"subscription", "one_off", "invite"}
	SKUTiers = []string{"brag", "standard", "pack"}
)

// CatalogSKU 一个可配置产品（JSON 数组元素）。
type CatalogSKU struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Kind           string         `json:"kind"` // subscription | one_off | invite
	Tier           string         `json:"tier"` // brag | standard | pack
	Price          float64        `json:"price"`
	Currency       string         `json:"currency"`
	PeriodDays     int            `json:"period_days"`
	StoreProductID string         `json:"store_product_id"`
	IntroPrice     float64        `json:"intro_price"`
	Active         bool           `json:"active"`
	Sort           int            `json:"sort"`
	Badge          string         `json:"badge"`
	Description    string         `json:"description"`
	Grants         map[string]int `json:"grants"`
	// ModelPolicy SKU 级模型策略：p1/p2/keyword_familiar/interview_report → wf_models.id。
	// 空对象/缺省 = 走现有节点绑定 → wf_global_default → server.json 默认。
	ModelPolicy map[string]string `json:"model_policy"`
}

// DefaultCatalogSKUs 出厂目录（顺序 = 付费墙展示顺序）。
//   - 6 个订阅沿用现有 SKU 身份/价格/周期；
//   - 面试额度是 grants 配置项（r26）：interview_full=完整面试、interview_quick=3 分钟快面；
//     旧键 interview 仅作 full 别名兼容（新目录不再写它）；
//   - interview_pack：$9.99 / 5 场完整面试（one_off）；
//   - review_single：$9.99 / 1 次完整评审（one_off）；
//   - gray_invite：邀请制 / 30 天 / 3/3/2/1/1/10/1 + 完整 1 / 快面 1（invite，不售卖）。
//   - r69：model_policy 默认 — 免费/ brag / gray_invite 全 DeepSeek；standard/student
//     P1/P2 = Claude Sonnet 4、辅助槽位 DeepSeek；one_off 显式空对象（不继承 tier）。
func DefaultCatalogSKUs() []CatalogSKU {
	stdGrants := map[string]int{
		"review": 3, "generate": 3, "align": 2, "diag": 1, "direction": 1, "coach": 10, "organize": 1,
		"interview_full": 1, "interview_quick": 1,
	}
	bragGrants := map[string]int{
		"review": 0, "generate": 0, "align": 1, "diag": 1, "direction": 0, "coach": 50, "coach_day": 10, "organize": 1,
		// r26：Brag 不含完整面试（显式 0 —— 有 SKU 配置时不再回退免费终身 1 次），快面 1 次/月。
		"interview_full": 0, "interview_quick": 1,
	}
	// r69：免费（含 brag）全 DeepSeek；standard/student 的 P1/P2 Claude Sonnet 4。
	stdPolicy := DefaultStandardModelPolicy()
	bragPolicy := DefaultBragModelPolicy()
	subDesc := map[string]string{
		"brag_monthly":           "Brag 会员：证据/亮点记录、岗位对齐、简历体检；按月续费。",
		"brag_intro_first_month": "Brag 首月体验价，每个账号限一次；续费按 Brag 月付。",
		"brag_annual":            "Brag 会员年付：记录/对齐/体检，折合月价更低。",
		"std_monthly":            "标准会员：完整评审 + 完整简历生成 + 模板/PDF/DOCX。",
		"std_quarterly":          "标准会员季付：覆盖一个求职季。",
		"std_annual":             "标准会员年付：完整评审/生成/导出，全年可用。",
	}
	out := []CatalogSKU{}
	for i, def := range SKUs() {
		tier := def.Tier
		grants := stdGrants
		desc := subDesc[def.ID]
		badge := ""
		policy := stdPolicy
		if tier == "brag" {
			grants = bragGrants
			policy = bragPolicy
		}
		if def.ID == "brag_intro_first_month" {
			badge = "首月体验"
		}
		out = append(out, CatalogSKU{
			ID: def.ID, Name: def.Name, Kind: "subscription", Tier: tier,
			Price: def.Amount, Currency: def.Currency, PeriodDays: def.PeriodDays,
			StoreProductID: def.StoreProductID, IntroPrice: def.IntroPrice,
			Active: true, Sort: (i + 1) * 10, Badge: badge, Description: desc,
			Grants: cloneGrants(grants), ModelPolicy: CloneModelPolicy(policy),
		})
	}
	// r46b：学生订阅进统一目录（tier=standard；grants 叠加学生线额度），邀请码可选。
	studentGrants := cloneGrants(stdGrants)
	studentGrants["student_review"] = 3
	studentGrants["student_generate"] = 3
	studentGrants["student_roundtable"] = 2
	studentGrants["student_align"] = 1
	studentGrants["tailor"] = 3
	out = append(out,
		CatalogSKU{
			ID: "student_season", Name: "学生投递季通行证", Kind: "subscription", Tier: "standard",
			Price: 14.99, Currency: "USD", PeriodDays: 90,
			StoreProductID: storeProductIDStudentSeason, IntroPrice: 0,
			Active: true, Sort: 65, Badge: "学生",
			Description: "学生季卡：标准权益 + 学生线额度（评审/生成/圆桌/对齐），90 天。",
			Grants:      cloneGrants(studentGrants), ModelPolicy: CloneModelPolicy(stdPolicy),
		},
		CatalogSKU{
			ID: "student_annual", Name: "学生年卡", Kind: "subscription", Tier: "standard",
			Price: 29.99, Currency: "USD", PeriodDays: 365,
			StoreProductID: storeProductIDStudentAnnual, IntroPrice: 0,
			Active: true, Sort: 66, Badge: "学生",
			Description: "学生年卡：标准权益 + 学生线额度，365 天。",
			Grants:      cloneGrants(studentGrants), ModelPolicy: CloneModelPolicy(stdPolicy),
		},
		CatalogSKU{
			ID: "interview_pack", Name: "面试包 · 5 场", Kind: "one_off", Tier: "pack",
			Price: 9.99, Currency: "USD", PeriodDays: 0,
			StoreProductID: storeProductIDInterviewPack, IntroPrice: 0,
			Active: true, Sort: 70, Badge: "单次包",
			Description: "一次性购买 5 场完整模拟面试；用完后可再买，不自动续费。",
			Grants:      map[string]int{"interview_full": 5}, ModelPolicy: map[string]string{},
		},
		CatalogSKU{
			ID: "review_single", Name: "单次完整评审", Kind: "one_off", Tier: "pack",
			Price: 9.99, Currency: "USD", PeriodDays: 0,
			StoreProductID: storeProductIDReviewSingle, IntroPrice: 0,
			Active: true, Sort: 80, Badge: "单次包",
			Description: "一次性购买 1 次完整评审；月额度用尽后可继续使用，不自动续费。",
			Grants:      map[string]int{"review": 1}, ModelPolicy: map[string]string{},
		},
		CatalogSKU{
			ID: InviteSKUID, Name: "邀请制内测 · 标准权益", Kind: "invite", Tier: "standard",
			Price: 0, Currency: "USD", PeriodDays: 30,
			StoreProductID: "", IntroPrice: 0,
			Active: true, Sort: 90, Badge: "邀请制",
			Description: "邀请码免费开通标准权益；到期自动回到免费档，不自动续期。",
			Grants: map[string]int{
				"review": 3, "generate": 3, "align": 2, "diag": 1, "direction": 1, "coach": 10, "organize": 1,
				"interview_full": 1, "interview_quick": 1,
			},
			ModelPolicy: CloneModelPolicy(bragPolicy),
		},
	)
	return out
}

// DefaultCatalogSKUsJSON 出厂目录的 JSON 数组文本（Seed 默认值）。
var DefaultCatalogSKUsJSON = mustCatalogJSON(DefaultCatalogSKUs())

func mustCatalogJSON(items []CatalogSKU) string {
	b, err := json.Marshal(items)
	if err != nil {
		panic("configcatalog: 默认 SKU 目录无法序列化: " + err.Error())
	}
	return string(b)
}

func cloneGrants(in map[string]int) map[string]int {
	out := make(map[string]int, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

/* ---------- 解析 / 校验 ---------- */

// ParseCatalogSKUs 解析目录（接受 JSON 数组或 config_items 里的 JSON 字符串包装），
// 归一化后做严格校验；任何非法项都返回 error（加载路径会回退默认值）。
func ParseCatalogSKUs(raw string) ([]CatalogSKU, error) {
	raw = unwrapJSONString(strings.TrimSpace(raw))
	if raw == "" {
		return nil, fmt.Errorf("catalog.skus 为空")
	}
	if !strings.HasPrefix(raw, "[") {
		return nil, fmt.Errorf("catalog.skus 必须是 JSON 数组")
	}
	// 先按原始对象读，用于区分 active 字段缺失（默认 true）。
	var rawItems []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &rawItems); err != nil {
		return nil, fmt.Errorf("catalog.skus JSON 非法: %v", err)
	}
	items := make([]CatalogSKU, 0, len(rawItems))
	for i, obj := range rawItems {
		var it CatalogSKU
		b, _ := json.Marshal(obj)
		if err := json.Unmarshal(b, &it); err != nil {
			return nil, fmt.Errorf("第 %d 个 SKU 字段非法: %v", i+1, err)
		}
		if _, has := obj["active"]; !has {
			it.Active = true
		}
		items = append(items, it)
	}
	NormalizeCatalogSKUs(items)
	if err := ValidateCatalogSKUs(items); err != nil {
		return nil, err
	}
	SortCatalogSKUs(items)
	return items, nil
}

func unwrapJSONString(raw string) string {
	if raw == "" {
		return ""
	}
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	return raw
}

// NormalizeCatalogSKUs 归一化：去空格、id/kind/tier 小写、币种大写、缺省值补齐、
// grants 键规范化；不负责拒绝非法值（Validate 负责）。
func NormalizeCatalogSKUs(items []CatalogSKU) {
	for i := range items {
		it := &items[i]
		it.ID = strings.ToLower(strings.TrimSpace(it.ID))
		it.Name = strings.TrimSpace(it.Name)
		it.Kind = strings.ToLower(strings.TrimSpace(it.Kind))
		if it.Kind == "" {
			it.Kind = "subscription"
		}
		it.Tier = strings.ToLower(strings.TrimSpace(it.Tier))
		if it.Tier == "" {
			switch it.Kind {
			case "invite", "subscription":
				it.Tier = "standard"
			default:
				it.Tier = "pack"
			}
		}
		it.Currency = strings.ToUpper(strings.TrimSpace(it.Currency))
		if it.Currency == "" {
			it.Currency = "USD"
		}
		it.StoreProductID = strings.TrimSpace(it.StoreProductID)
		it.Badge = strings.TrimSpace(it.Badge)
		it.Description = strings.TrimSpace(it.Description)
		out := map[string]int{}
		for k, v := range it.Grants {
			key := strings.ToLower(strings.TrimSpace(k))
			if key == "" {
				continue
			}
			out[key] = v
		}
		it.Grants = out
		it.ModelPolicy = NormalizeModelPolicy(it.ModelPolicy)
		if it.Sort == 0 {
			it.Sort = (i + 1) * 10
		}
	}
}

// ValidateCatalogSKUs 严格校验（Admin 保存/预览前调用；错误直接展示给运营）。
func ValidateCatalogSKUs(items []CatalogSKU) error {
	if len(items) == 0 {
		return fmt.Errorf("SKU 目录不能为空")
	}
	ids := map[string]bool{}
	storeIDs := map[string]string{}
	for i, it := range items {
		where := fmt.Sprintf("第 %d 个 SKU", i+1)
		if it.ID == "" {
			return fmt.Errorf("%s缺少 id", where)
		}
		if !validSKUIdent(it.ID) {
			return fmt.Errorf("SKU id %q 非法（只能 a-z/0-9/_，1–64 字符）", it.ID)
		}
		if ids[it.ID] {
			return fmt.Errorf("SKU id 重复: %s", it.ID)
		}
		ids[it.ID] = true
		where = fmt.Sprintf("SKU %s", it.ID)
		if strings.TrimSpace(it.Name) == "" {
			return fmt.Errorf("%s缺少名称", where)
		}
		if !contains(SKUKinds, it.Kind) {
			return fmt.Errorf("%s kind=%q 非法（只允许 subscription/one_off/invite）", where, it.Kind)
		}
		if !contains(SKUTiers, it.Tier) {
			return fmt.Errorf("%s tier=%q 非法（只允许 brag/standard/pack）", where, it.Tier)
		}
		if it.Price < 0 {
			return fmt.Errorf("%s price 不能为负（当前 %v）", where, it.Price)
		}
		if it.IntroPrice < 0 {
			return fmt.Errorf("%s intro_price 不能为负（当前 %v）", where, it.IntroPrice)
		}
		if it.Kind == "subscription" && it.PeriodDays <= 0 {
			return fmt.Errorf("%s 是订阅，period_days 必须 > 0", where)
		}
		if it.Kind != "subscription" && it.PeriodDays < 0 {
			return fmt.Errorf("%s period_days 不能为负", where)
		}
		if it.StoreProductID != "" {
			if prev, dup := storeIDs[it.StoreProductID]; dup {
				return fmt.Errorf("store_product_id 重复：%s 与 %s 都用了 %s", prev, it.ID, it.StoreProductID)
			}
			storeIDs[it.StoreProductID] = it.ID
		}
		for k, v := range it.Grants {
			if !validGrantKey(k) {
				return fmt.Errorf("%s grants 键 %q 非法（只能 a-z/0-9/_）", where, k)
			}
			if v < 0 {
				return fmt.Errorf("%s grants.%s 不能为负（当前 %d）", where, k, v)
			}
		}
		if err := ValidateModelPolicy(it.ID, it.ModelPolicy); err != nil {
			return err
		}
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func validSKUIdent(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

func validGrantKey(s string) bool {
	if len(s) == 0 || len(s) > 32 {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

// SortCatalogSKUs 按 sort 升序；sort 相同时保持原顺序（稳定）。
func SortCatalogSKUs(items []CatalogSKU) {
	sort.SliceStable(items, func(i, j int) bool { return items[i].Sort < items[j].Sort })
}

/* ---------- 读取 / 回退 ---------- */

// LoadCatalogSKUsWithSource 读 catalog.skus：
//   - 键不存在 → 内置默认目录，source=defaults；
//   - JSON 非法/校验失败 → 内置默认目录，source=fallback，并返回解析错误（运行时忽略错误）；
//   - 正常 → source=config_items。
func LoadCatalogSKUsWithSource(db *sql.DB) (items []CatalogSKU, source string, parseErr error) {
	if db == nil {
		return DefaultCatalogSKUs(), "defaults", nil
	}
	var raw string
	err := db.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, SKUsKey).Scan(&raw)
	if err == sql.ErrNoRows {
		return DefaultCatalogSKUs(), "defaults", nil
	}
	if err != nil {
		return DefaultCatalogSKUs(), "fallback", err
	}
	items, perr := ParseCatalogSKUs(raw)
	if perr != nil {
		log.Printf("[configcatalog] %s 不可用，回退内置目录: %v", SKUsKey, perr)
		return DefaultCatalogSKUs(), "fallback", perr
	}
	return items, "config_items", nil
}

// LoadCatalogSKUs 读目录（缺失/坏 JSON 回退内置定义）。
func LoadCatalogSKUs(db *sql.DB) []CatalogSKU {
	items, _, _ := LoadCatalogSKUsWithSource(db)
	return items
}

// LoadCatalogSKU 按 id 查目录（返回所有状态）。
func LoadCatalogSKU(db *sql.DB, id string) (CatalogSKU, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, it := range LoadCatalogSKUs(db) {
		if it.ID == id {
			return it, true
		}
	}
	return CatalogSKU{}, false
}

// LoadInviteSKU 邀请制 SKU：优先 catalog.skus 中 id=gray_invite，其次任一 kind=invite；
// 目录里没有邀请 SKU 时返回 false（调用方回退旧 catalog.gray_sku）。
func LoadInviteSKU(db *sql.DB) (CatalogSKU, bool) {
	if db == nil {
		return CatalogSKU{}, false
	}
	items, source, _ := LoadCatalogSKUsWithSource(db)
	if source != "config_items" {
		return CatalogSKU{}, false // 目录键缺失/坏 JSON：交给旧 catalog.gray_sku 兼容回退
	}
	for _, it := range items {
		if it.ID == InviteSKUID {
			return it, true
		}
	}
	for _, it := range items {
		if it.Kind == "invite" {
			return it, true
		}
	}
	return CatalogSKU{}, false
}

// GraySKUFromCatalog 把统一目录里的邀请 SKU 投影成旧 GraySKU（invite 包只认七项月配额 +
// r26 的面试额度两项；目录里没写的 grant 一律视为 0——显式“不含”）。
func GraySKUFromCatalog(it CatalogSKU) GraySKU {
	grants := map[string]int{}
	for _, k := range []string{"review", "generate", "align", "diag", "direction", "coach", "organize", "interview_full", "interview_quick"} {
		// 目录里没写的 grant 视为 0（显式“不含”），不再回退到 quota.std 的旧默认值。
		grants[k] = it.Grants[k]
	}
	period := it.PeriodDays
	if period <= 0 {
		period = 30
	}
	return GraySKU{
		ID: it.ID, Name: it.Name, Kind: "invite", Tier: "standard",
		PeriodDays: period, Price: 0, Grants: grants, Active: it.Active,
		Description: it.Description,
	}
}

// GraySKUCompatibleIDs 邀请权益 sku 前缀兼容集合：
// 新目录的邀请 id + 旧 gray_sku id + 历史默认 std_invite（旧权益行仍要能识别为 standard）。
func GraySKUCompatibleIDs(db *sql.DB) []string {
	seen := map[string]bool{"std_invite": true, InviteSKUID: true}
	out := []string{"std_invite", InviteSKUID}
	add := func(v string) {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" || seen[v] {
			return
		}
		seen[v] = true
		out = append(out, v)
	}
	if it, ok := LoadInviteSKU(db); ok {
		add(it.ID)
	}
	if g, ok := loadLegacyGraySKU(db); ok {
		add(g.ID)
	}
	return out
}

// DefaultGrantsForTier 内置订阅档的默认 grants（供 Includes 文案与后台复制参考）。
func DefaultGrantsForTier(tier string) map[string]int {
	for _, it := range DefaultCatalogSKUs() {
		if it.Kind == "subscription" && it.Tier == tier {
			return cloneGrants(it.Grants)
		}
	}
	return map[string]int{}
}
