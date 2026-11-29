// model_policy.go — r69 SKU 级模型策略解析（LLM 层，只读）。
//
// 解析顺序（用户拍板）：
//
//	SKU model_policy[slot]  →  节点绑定  →  wf_global_default  →  server.json 默认
//
// 策略指定模型“不可用”（条目缺失/禁用/供应商 key 未配置）→ 自动回落现有全局链，
// 返回 ModelFallback{requested,used,reason}；review/rewrite 把它写进 validation。
package llm

import (
	"database/sql"
	"log"
	"os"
	"strings"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/configcatalog"
)

// ModelPolicyResolver 账号 → SKU 策略槽位模型。由 httpapi 注入 entitlements.ModelPolicyFor。
type ModelPolicyResolver func(accountID, policyKey string) (modelID, sku string, ok bool)

// SetModelPolicyResolver 注入账号 SKU 模型策略读取器；nil = 不启用（旧测试/旧调用）。
func (m *Manager) SetModelPolicyResolver(fn ModelPolicyResolver) {
	if m == nil {
		return
	}
	m.modelPolicyResolver = fn
}

// ModelPolicyKeyForSlot 实际槽位 → SKU model_policy 键；无策略的槽位返回空。
// P1_STUDENT_ZH / STUDENT_P1_* 等学生槽位也归到 p1/p2（同一条产品策略）。
func ModelPolicyKeyForSlot(slot string) string {
	u := strings.ToUpper(strings.TrimSpace(slot))
	switch {
	case strings.Contains(u, "KEYWORD_FAMILIAR"):
		return configcatalog.ModelPolicyKeywordFamiliar
	case strings.Contains(u, "INTERVIEW_REPORT"):
		return configcatalog.ModelPolicyInterviewReport
	case strings.HasPrefix(u, "P1_"), strings.Contains(u, "_P1_"):
		return configcatalog.ModelPolicyP1
	case strings.HasPrefix(u, "P2_"), strings.Contains(u, "_P2_"):
		return configcatalog.ModelPolicyP2
	default:
		return ""
	}
}

// ModelFallback 策略模型不可用时的回落留痕（写 review/rewrite validation）。
type ModelFallback struct {
	Requested string `json:"requested"` // SKU policy 指定的模型库条目 id
	Used      string `json:"used"`      // 实际回落到的 provider/model
	Reason    string `json:"reason"`    // model_not_found/model_disabled/missing_key:ENV/...
}

// resolveRouteFor 带账号策略的路由解析；无策略时与原 resolveRoute 完全一致。
func (m *Manager) resolveRouteFor(slot, accountID string) (routeInfo, *ModelFallback, error) {
	key := ModelPolicyKeyForSlot(slot)
	if key != "" && strings.TrimSpace(accountID) != "" && m != nil && m.modelPolicyResolver != nil {
		modelID, sku, ok := m.modelPolicyResolver(accountID, key)
		if ok && strings.TrimSpace(modelID) != "" {
			if rt, reason := m.routeFromPolicy(modelID, slot); reason == "" {
				rt.Source = RouteSourceSKUPolicy
				return rt, nil, nil
			} else {
				rt, err := m.resolveRoute(slot)
				if err != nil {
					return rt, nil, err
				}
				fb := &ModelFallback{Requested: modelID, Used: RouteLabel(rt.Provider, rt.Model), Reason: reason}
				log.Printf("[llm] model_fallback slot=%s sku=%s requested=%s used=%s reason=%s",
					slot, sku, fb.Requested, fb.Used, fb.Reason)
				return rt, fb, nil
			}
		}
	}
	rt, err := m.resolveRoute(slot)
	return rt, nil, err
}

// resolveRouteWithPolicy 强制按某模型策略解析（管理接口按 tier 自查；不走账号）。
func (m *Manager) resolveRouteWithPolicy(slot, modelID string) (routeInfo, *ModelFallback, error) {
	if strings.TrimSpace(modelID) == "" {
		rt, err := m.resolveRoute(slot)
		return rt, nil, err
	}
	policyRT, reason := m.routeFromPolicy(modelID, slot)
	if reason == "" {
		policyRT.Source = RouteSourceSKUPolicy
		return policyRT, nil, nil
	}
	rt, err := m.resolveRoute(slot)
	if err != nil {
		return rt, nil, err
	}
	return rt, &ModelFallback{Requested: modelID, Used: RouteLabel(rt.Provider, rt.Model), Reason: reason}, nil
}

// routeFromPolicy 解析策略指定的模型库条目；不可用时返回非空 reason（不回落）。
func (m *Manager) routeFromPolicy(modelID, slot string) (routeInfo, string) {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return routeInfo{}, "model_not_found"
	}
	if m == nil || m.cfg == nil {
		return routeInfo{}, "llm_manager_unavailable"
	}
	if m.DB != nil {
		var enabled int
		err := m.DB.QueryRow(`SELECT enabled FROM wf_models WHERE id=?`, modelID).Scan(&enabled)
		if err == nil {
			if enabled == 0 {
				return routeInfo{}, "model_disabled"
			}
			rt, ok := m.routeFromDBModel(modelID, slot)
			if !ok {
				return routeInfo{}, "model_incomplete"
			}
			if reason := m.routeUnavailableReason(rt); reason != "" {
				return routeInfo{}, reason
			}
			return rt, ""
		}
		if err != sql.ErrNoRows {
			return routeInfo{}, "model_lookup_failed"
		}
	}
	if e, ok := m.cfg.EntryByID(modelID); ok {
		if e.Disabled {
			return routeInfo{}, "model_disabled"
		}
		rt := routeFromEntry(e)
		if strings.TrimSpace(rt.Model) == "" {
			return routeInfo{}, "model_incomplete"
		}
		if reason := m.routeUnavailableReason(rt); reason != "" {
			return routeInfo{}, reason
		}
		return rt, ""
	}
	return routeInfo{}, "model_not_found"
}

// routeUnavailableReason 条目是否真的可用：接入点 + 供应商 key（env 命中或明文）。
func (m *Manager) routeUnavailableReason(rt routeInfo) string {
	if strings.TrimSpace(rt.Provider) == "" || strings.TrimSpace(rt.Model) == "" {
		return "model_incomplete"
	}
	pc := m.providerCfg(rt.Provider)
	base := ""
	if rt.Endpoint != nil {
		base = strings.TrimSpace(rt.Endpoint.BaseURL)
	}
	if base == "" {
		base = strings.TrimSpace(pc.BaseURL)
	}
	if base == "" {
		return "missing_endpoint"
	}
	if m.routeKeyConfigured(rt, pc) {
		return ""
	}
	if env := m.routeKeyEnv(rt, pc); env != "" {
		return "missing_key:" + env
	}
	return "missing_key"
}

// routeKeyEnv 返回条目/供应商声明的 key 环境变量名（错误文案用）。
func (m *Manager) routeKeyEnv(rt routeInfo, pc config.LLMProvider) string {
	if rt.Endpoint != nil && strings.TrimSpace(rt.Endpoint.APIKeyEnv) != "" {
		return strings.TrimSpace(rt.Endpoint.APIKeyEnv)
	}
	if strings.TrimSpace(pc.APIKeyEnv) != "" {
		return strings.TrimSpace(pc.APIKeyEnv)
	}
	return ""
}

// routeKeyConfigured 供应商 key 是否配置：条目级 env 命中/明文优先，其次供应商级。
func (m *Manager) routeKeyConfigured(rt routeInfo, pc config.LLMProvider) bool {
	if rt.Endpoint != nil {
		if strings.TrimSpace(rt.Endpoint.APIKey) != "" {
			return true
		}
		if env := strings.TrimSpace(rt.Endpoint.APIKeyEnv); env != "" && os.Getenv(env) != "" {
			return true
		}
	}
	if strings.TrimSpace(pc.APIKey) != "" {
		return true
	}
	if env := strings.TrimSpace(pc.APIKeyEnv); env != "" && os.Getenv(env) != "" {
		return true
	}
	return false
}

// ResolveRouteFor 管理/测试用：带账号 SKU 策略的实际路由解析（只读）。
func (m *Manager) ResolveRouteFor(accountID, slot string) RouteResolution {
	res := RouteResolution{Slot: strings.ToUpper(strings.TrimSpace(slot))}
	if m == nil || m.cfg == nil {
		res.Error = "llm manager unavailable"
		return res
	}
	rt, fb, err := m.resolveRouteFor(slot, accountID)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.Provider, res.Model, res.Source, res.OK = rt.Provider, rt.Model, rt.Source, true
	res.SourceDisplay = RouteSourceDisplay(rt.Source)
	res.Fallback = fb
	return res
}

// ResolveRouteWithPolicy 管理接口按 tier 自查：强制按指定模型策略解析（空=原全局链）。
func (m *Manager) ResolveRouteWithPolicy(slot, modelID string) RouteResolution {
	res := RouteResolution{Slot: strings.ToUpper(strings.TrimSpace(slot))}
	if m == nil || m.cfg == nil {
		res.Error = "llm manager unavailable"
		return res
	}
	rt, fb, err := m.resolveRouteWithPolicy(slot, modelID)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.Provider, res.Model, res.Source, res.OK = rt.Provider, rt.Model, rt.Source, true
	res.SourceDisplay = RouteSourceDisplay(rt.Source)
	res.Fallback = fb
	return res
}
