// gray_sku.go — 邀请制灰度 SKU 定义（config_items 可配置产品，r17）。
//
// 口径（用户 2026-11-16 拍板）：灰度不收费、邀请码准入、限制「权益时间 + 次数」。
//   - 灰度档是一个**可配置产品**而不是代码常量：id/名称/kind=invite/tier/period_days/
//     price=0/grants{次数}/active/description 全部放在 config_items 的 catalog.gray_sku；
//   - 邀请码默认发放天数（Admin 未显式指定时）与邀请用户的月配额都读这里，改完下一次请求生效；
//   - 权益 sku 由 `<id>_<days>d` 派生（默认 std_invite_30d），不再写死 30 天/3 次；
//   - 后续付费 SKU builder 可直接复用本结构（本轮不做完整 SKU 后台）。
package configcatalog

import (
	"database/sql"
	"encoding/json"
	"strings"
)

// GraySKUKey 灰度 SKU 在 config_items 的键（唯一事实源）。
const GraySKUKey = "catalog.gray_sku"

// GraySKU 灰度产品定义（JSON 值；admin 可改）。
type GraySKU struct {
	ID          string         `json:"id"`          // 权益 sku 前缀（默认 std_invite → std_invite_30d）
	Name        string         `json:"name"`        // 展示名
	Kind        string         `json:"kind"`        // invite（邀请制；本轮唯一合法值）
	Tier        string         `json:"tier"`        // standard（灰度档 = 标准层级 + 低配额）
	PeriodDays  int            `json:"period_days"` // 默认发放天数（邀请码未指定 days 时使用）
	Price       float64        `json:"price"`       // 0 = 免费
	Grants      map[string]int `json:"grants"`      // 月配额：review/generate/align/diag/direction/coach/organize
	Active      bool           `json:"active"`      // false = 内测关闭（停止新兑换）
	Description string         `json:"description"` // 用户面文案
}

// GraySKUDefaultJSON 出厂默认值（Seed 写入 config_items；后台可改）。
const GraySKUDefaultJSON = `{"id":"std_invite","name":"邀请制内测 · 标准权益","kind":"invite","tier":"standard","period_days":30,"price":0,"grants":{"review":3,"generate":3,"align":2,"diag":1,"direction":1,"coach":10,"organize":1,"interview_full":1,"interview_quick":1,"tailor":3},"active":true,"description":"邀请码免费开通标准权益：完整评审/完整生成/岗位对齐/简历体检/方向探索/教练卡/素材整理按下列次数计，到期自动回到免费档，不自动续期。"}`

// DefaultGraySKU 解析出厂默认值（解析失败时返回一个安全兜底，不会 panic）。
func DefaultGraySKU() GraySKU {
	g, err := ParseGraySKU(GraySKUDefaultJSON)
	if err != nil {
		return GraySKU{ID: "std_invite", Name: "邀请制内测", Kind: "invite", Tier: "standard",
			PeriodDays: 30, Grants: map[string]int{"review": 3, "generate": 3, "align": 2, "diag": 1,
				"direction": 1, "coach": 10, "organize": 1, "interview_full": 1, "interview_quick": 1, "tailor": 3}, Active: true}
	}
	return g
}

// ParseGraySKU 解析 + 归一化/钳制（后台改了非法值也不会打挂运行时）。
func ParseGraySKU(raw string) (GraySKU, error) {
	def := GraySKU{ID: "std_invite", Name: "邀请制内测 · 标准权益", Kind: "invite", Tier: "standard",
		PeriodDays: 30, Grants: map[string]int{"review": 3, "generate": 3, "align": 2, "diag": 1,
			"direction": 1, "coach": 10, "organize": 1, "interview_full": 1, "interview_quick": 1, "tailor": 3}, Active: true,
		Description: "邀请码免费开通标准权益；到期自动回到免费档，不自动续期。"}
	var g GraySKU
	if err := json.Unmarshal([]byte(raw), &g); err != nil {
		return def, err
	}
	g.ID = strings.TrimSpace(g.ID)
	if g.ID == "" {
		g.ID = def.ID
	}
	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" {
		g.Name = def.Name
	}
	g.Kind = strings.ToLower(strings.TrimSpace(g.Kind))
	if g.Kind != "invite" {
		g.Kind = "invite"
	}
	g.Tier = strings.ToLower(strings.TrimSpace(g.Tier))
	if g.Tier != "standard" {
		g.Tier = "standard"
	}
	if g.PeriodDays < 1 || g.PeriodDays > 3650 {
		g.PeriodDays = def.PeriodDays
	}
	if g.Price < 0 {
		g.Price = 0
	}
	// grants：只保留已知配额键，数值钳 0..100000；整段缺失回退默认。
	known := []string{"review", "generate", "align", "diag", "direction", "coach", "organize", "interview_full", "interview_quick"}
	out := map[string]int{}
	for _, k := range known {
		v, ok := g.Grants[k]
		if !ok {
			v = def.Grants[k]
		}
		if v < 0 {
			v = 0
		}
		if v > 100000 {
			v = 100000
		}
		out[k] = v
	}
	g.Grants = out
	g.Description = strings.TrimSpace(g.Description)
	if g.Description == "" {
		g.Description = def.Description
	}
	return g, nil
}

// LoadGraySKU 读邀请制 SKU：优先统一目录 catalog.skus（id=gray_invite，其次任一 invite），
// 缺失时才回退旧键 catalog.gray_sku；两者冲突时新目录优先（r20 口径）。
// 每次读库：后台改完同进程下一次请求即生效。
func LoadGraySKU(db *sql.DB) GraySKU {
	if db == nil {
		return DefaultGraySKU()
	}
	if it, ok := LoadInviteSKU(db); ok {
		return GraySKUFromCatalog(it)
	}
	if g, ok := loadLegacyGraySKU(db); ok {
		return g
	}
	return DefaultGraySKU()
}

// loadLegacyGraySKU 只读旧键 catalog.gray_sku（r17 兼容；失败返回 false）。
func loadLegacyGraySKU(db *sql.DB) (GraySKU, bool) {
	if db == nil {
		return GraySKU{}, false
	}
	var raw string
	if err := db.QueryRow(`SELECT value_json FROM config_items WHERE key=?`, GraySKUKey).Scan(&raw); err != nil {
		return GraySKU{}, false
	}
	// 正常是 JSON 字符串（"..."）；也容忍直接写对象（手工改库）——两种都能读。
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil && strings.TrimSpace(s) != "" {
		raw = s
	}
	g, err := ParseGraySKU(raw)
	if err != nil {
		return GraySKU{}, false
	}
	return g, true
}

// Grant 某 feature 的灰度月配额（0=不含；缺失 → ok=false）。
func (g GraySKU) Grant(feature string) (int, bool) {
	if g.Grants == nil {
		return 0, false
	}
	v, ok := g.Grants[feature]
	return v, ok
}

// InviteEnabled 内测是否开放新兑换（active=true 且 kind=invite）。
func (g GraySKU) InviteEnabled() bool { return g.Active && g.Kind == "invite" }

// EntitlementSKU 邀请权益 sku：`<id>_<days>d`（默认 std_invite_30d；天数来自邀请码 grant_days）。
func (g GraySKU) EntitlementSKU(days int) string {
	id := strings.TrimSpace(g.ID)
	if id == "" {
		id = "std_invite"
	}
	if days < 1 {
		days = g.PeriodDays
	}
	return id + "_" + itoa(days) + "d"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
