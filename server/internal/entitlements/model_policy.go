// model_policy.go — r69 账号/SKU 级模型策略解析（不做任何 LLM 调用）。
//
// 口径（用户 2026-11-23 拍板）：
//   - P1/P2/关键词补句/面试报告用哪个模型，由账号**当前生效 SKU** 的
//     catalog.skus.<sku>.model_policy 决定；
//   - 免费（无 SKU）默认全 DeepSeek；brag/gray_invite 默认全 DeepSeek；
//     standard/student 默认 P1/P2 = Claude Sonnet 4（可运营改）；
//   - SKU 上 model_policy 为空 = 不指定，调用层回到现有节点绑定/全局默认；
//   - 每次请求实时读 catalog.skus，运营改完下一次调用即生效。
package entitlements

import (
	"sort"
	"strings"
	"time"

	"pivotpath/server/internal/configcatalog"
)

// ModelPolicySKUForTier 管理接口展示用的“该 tier 的代表 SKU”。
// 只读：不做账号解析、不改变业务状态。
func (s *Service) ModelPolicyForTier(tier string) (policy map[string]string, sku string, found bool) {
	tier = strings.ToLower(strings.TrimSpace(tier))
	if tier == "free" {
		return configcatalog.DefaultFreeModelPolicy(), "free", true
	}
	if s == nil || s.DB == nil {
		return nil, "", false
	}
	items := configcatalog.LoadCatalogSKUs(s.DB)
	find := func(id string) (configcatalog.CatalogSKU, bool) {
		for _, it := range items {
			if it.ID == id {
				return it, true
			}
		}
		return configcatalog.CatalogSKU{}, false
	}
	switch tier {
	case "brag":
		if it, ok := find("brag_monthly"); ok {
			return configcatalog.CloneModelPolicy(it.ModelPolicy), it.ID, true
		}
		for _, it := range items {
			if strings.HasPrefix(it.ID, "brag_") {
				return configcatalog.CloneModelPolicy(it.ModelPolicy), it.ID, true
			}
		}
		return configcatalog.DefaultBragModelPolicy(), "brag", true
	case "standard":
		for _, id := range []string{"std_monthly", "std_quarterly", "std_annual"} {
			if it, ok := find(id); ok {
				return configcatalog.CloneModelPolicy(it.ModelPolicy), it.ID, true
			}
		}
		for _, it := range items {
			if it.Tier == "standard" && it.Kind == "subscription" {
				return configcatalog.CloneModelPolicy(it.ModelPolicy), it.ID, true
			}
		}
		return nil, "", false
	case "invite", "gray", "gray_invite":
		if it, ok := configcatalog.LoadInviteSKU(s.DB); ok {
			return configcatalog.CloneModelPolicy(it.ModelPolicy), it.ID, true
		}
		return configcatalog.DefaultBragModelPolicy(), "gray_invite", true
	default:
		return nil, "", false
	}
}

// AccountModelPolicy 账号当前生效 SKU 的模型策略。
// found=true 表示“账号有生效 SKU”（policy 可能为空 = 明确走全局）；
// found=false 表示没有可用的 SKU 策略（调用层继续现有节点/全局路由）。
func (s *Service) AccountModelPolicy(accountID string) (policy map[string]string, sku string, found bool) {
	if s == nil || s.DB == nil {
		return configcatalog.DefaultFreeModelPolicy(), "free", true
	}
	ents, err := s.activeEntitlements(accountID)
	if err != nil {
		return nil, "", false
	}
	now := time.Now().UTC().Format(time.RFC3339)
	items := configcatalog.LoadCatalogSKUs(s.DB)
	byID := make(map[string]configcatalog.CatalogSKU, len(items))
	for _, it := range items {
		byID[strings.ToLower(strings.TrimSpace(it.ID))] = it
	}
	invite, hasInvite := configcatalog.LoadInviteSKU(s.DB)
	grayIDs := configcatalog.GraySKUCompatibleIDs(s.DB)

	type cand struct {
		sku    string
		rank   int
		sort   int
		policy map[string]string
	}
	cands := []cand{}
	for _, e := range ents {
		if e.exp != "" && e.exp < now {
			continue
		}
		id := strings.ToLower(strings.TrimSpace(e.sku))
		if id == "" {
			continue
		}
		if it, ok := byID[id]; ok {
			if it.Kind == "one_off" || it.Tier == "pack" {
				continue // 单次包不是“当前 tier”的模型策略来源
			}
			rank := 1
			if it.Tier == "standard" || it.Kind == "invite" {
				rank = 2
			}
			cands = append(cands, cand{sku: it.ID, rank: rank, sort: it.Sort, policy: configcatalog.CloneModelPolicy(it.ModelPolicy)})
			continue
		}
		// 旧邀请权益行 gray_invite_30d / std_invite_30d：目录里没有精确 id，
		// 统一按新目录的 invite SKU 读策略（与 Tier 的 gray 兼容口径一致）。
		if graySKUPrefix(id, grayIDs) {
			if hasInvite {
				cands = append(cands, cand{sku: invite.ID, rank: 2, sort: invite.Sort, policy: configcatalog.CloneModelPolicy(invite.ModelPolicy)})
			} else {
				// 目录里连 invite SKU 都没有（极旧库）：按灰度默认全 DeepSeek，别落到 free 之外的全局。
				cands = append(cands, cand{sku: "gray_invite", rank: 2, sort: 90, policy: configcatalog.DefaultBragModelPolicy()})
			}
		}
	}
	if len(cands) > 0 {
		sort.SliceStable(cands, func(i, j int) bool {
			if cands[i].rank != cands[j].rank {
				return cands[i].rank > cands[j].rank
			}
			if cands[i].sort != cands[j].sort {
				return cands[i].sort < cands[j].sort
			}
			return cands[i].sku < cands[j].sku
		})
		c := cands[0]
		return c.policy, c.sku, true
	}
	// 没有可用 SKU：免费默认 DeepSeek；brag 旧行无目录时也按 brag 默认。
	tier, _ := s.Tier(accountID)
	switch tier {
	case "free":
		return configcatalog.DefaultFreeModelPolicy(), "free", true
	case "brag":
		return configcatalog.DefaultBragModelPolicy(), "brag", true
	default:
		return nil, "", false
	}
}

// ModelPolicyFor 解析账号在某个策略槽位（p1/p2/keyword_familiar/interview_report）的模型 id。
// ok=false：该账号没有配置策略（或该槽位为空），调用层走现有节点/全局路由。
func (s *Service) ModelPolicyFor(accountID, key string) (modelID, sku string, ok bool) {
	key = strings.ToLower(strings.TrimSpace(key))
	if key == "" {
		return "", "", false
	}
	policy, sku, found := s.AccountModelPolicy(accountID)
	if !found {
		return "", sku, false
	}
	modelID = strings.TrimSpace(policy[key])
	if modelID == "" {
		return "", sku, false
	}
	return modelID, sku, true
}
