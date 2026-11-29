// admin_llm_policy.go — GET /api/admin/llm/routes 的「每个 tier 实际模型」自查（r69）。
package httpapi

import (
	"strings"

	"pivotpath/server/internal/configcatalog"
	"pivotpath/server/internal/llm"
)

type tierModelRoute struct {
	Tier     string              `json:"tier"`
	SKU      string              `json:"sku"`
	Policy   map[string]string   `json:"policy"`
	P1       llm.RouteResolution `json:"p1"`
	P2       llm.RouteResolution `json:"p2"`
	P1Source string              `json:"p1_source"` // sku_policy | global | node | config
	P2Source string              `json:"p2_source"`
}

// llmTierRoutes 展示 free / brag / standard / invite 四个 tier 的 P1/P2 实际解析结果。
// 这只是一条只读自查：不调用模型、不写库；source=sku_policy 表示策略命中，
// source=global/node/config 表示回落（Fallback 里带 requested/used/reason）。
func (s *Server) llmTierRoutes() []tierModelRoute {
	if s.LLM == nil {
		return nil
	}
	tiers := []string{"free", "brag", "standard", "invite"}
	out := make([]tierModelRoute, 0, len(tiers))
	for _, tier := range tiers {
		policy, sku := s.tierModelPolicy(tier)
		if policy == nil {
			policy = map[string]string{}
		}
		p1 := s.LLM.ResolveRouteWithPolicy("P1_REVIEW_EN", policy[configcatalog.ModelPolicyP1])
		p2 := s.LLM.ResolveRouteWithPolicy("P2_REWRITE_EN", policy[configcatalog.ModelPolicyP2])
		out = append(out, tierModelRoute{Tier: tier, SKU: sku, Policy: policy, P1: p1, P2: p2, P1Source: p1.SourceDisplay, P2Source: p2.SourceDisplay})
	}
	return out
}

func (s *Server) tierModelPolicy(tier string) (map[string]string, string) {
	if s.Entitlements != nil {
		if p, sku, ok := s.Entitlements.ModelPolicyForTier(tier); ok {
			return p, sku
		}
	}
	if tier == "free" {
		return configcatalog.DefaultFreeModelPolicy(), "free"
	}
	if s.Store == nil {
		return nil, ""
	}
	items := configcatalog.LoadCatalogSKUs(s.Store.DB)
	for _, it := range items {
		switch tier {
		case "standard":
			if it.ID == "std_monthly" {
				return configcatalog.CloneModelPolicy(it.ModelPolicy), it.ID
			}
		case "brag":
			if it.ID == "brag_monthly" || strings.HasPrefix(it.ID, "brag_") {
				return configcatalog.CloneModelPolicy(it.ModelPolicy), it.ID
			}
		case "invite":
			if it.ID == configcatalog.InviteSKUID {
				return configcatalog.CloneModelPolicy(it.ModelPolicy), it.ID
			}
		}
	}
	if tier == "invite" {
		return configcatalog.DefaultBragModelPolicy(), "gray_invite"
	}
	if tier == "standard" {
		return configcatalog.DefaultStandardModelPolicy(), "standard"
	}
	return nil, ""
}
