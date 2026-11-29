// route_observability.go — 槽位实际路由可观测（启动自检 + 管理接口 + 评审留证）。
//
// 背景（用户反馈）：同一份简历评审结果和关键词「大相径庭」，怀疑底层用了智谱而不是 DeepSeek，
// 但 review_runs.model 一直为空，无法自证。这里把「每个槽位实际解析到哪个 provider/model、
// 依据哪条优先级」暴露出来；评审/生成完成后把实际路由写进 *_runs.model。
//
// 优先级（resolveRoute 的解析顺序，source 如实反映）：
//
//	node_binding  >  db_global（DB wf_global_default，覆盖 server.json）  >  config_default（server.json）
package llm

import (
	"log"
	"strings"
)

// 路由来源（source 字段取值）。
const (
	RouteSourceSKUPolicy     = "sku_policy"     // 账号当前 SKU 的 model_policy（r69，最高优先）
	RouteSourceNodeBinding   = "node_binding"   // 节点显式绑定（DB wf_node_models 或 server.json workflow.nodes）
	RouteSourceDBGlobal      = "db_global"      // DB wf_global_default（会覆盖 server.json 默认）
	RouteSourceConfigDefault = "config_default" // server.json workflow.defaults[kind]
)

// RouteSourceDisplay 后台展示口径（用户要的 sku_policy/global/node/config）。
func RouteSourceDisplay(source string) string {
	switch source {
	case RouteSourceSKUPolicy:
		return "sku_policy"
	case RouteSourceNodeBinding:
		return "node"
	case RouteSourceDBGlobal:
		return "global"
	case RouteSourceConfigDefault:
		return "config"
	default:
		return source
	}
}

// KeyRouteSlots 启动自检 / 管理接口关注的关键槽位（评审、主简历生成、关键词补句）。
// 顺序固定，便于日志与测试断言。
var KeyRouteSlots = []string{
	"P1_REVIEW_EN", "P1_REVIEW_ZH",
	"P2_REWRITE_EN", "P2_REWRITE_ZH",
	"KEYWORD_FAMILIAR_EN", "KEYWORD_FAMILIAR_ZH",
}

// RouteResolution 一个槽位的实际路由解析结果（管理接口 JSON / 启动自检返回值）。
type RouteResolution struct {
	Slot          string         `json:"slot"`
	Provider      string         `json:"provider"`
	Model         string         `json:"model"`
	Source        string         `json:"source"`         // sku_policy | node_binding | db_global | config_default；未配置时为空
	SourceDisplay string         `json:"source_display"` // sku_policy | node | global | config（后台展示口径）
	OK            bool           `json:"ok"`
	Error         string         `json:"error,omitempty"`
	Fallback      *ModelFallback `json:"model_fallback,omitempty"` // 策略不可用回落时的留痕
}

// Label "provider/model"（provider 或 model 缺一个时退化为非空那个）。
func (r RouteResolution) Label() string {
	return RouteLabel(r.Provider, r.Model)
}

// RouteLabel 路由展示口径："deepseek/deepseek-chat"；只有一半时返回非空那个。
// 用于 review_runs.model / rewrite_runs.model（表里没有 provider 列，合并成 provider/model）。
func RouteLabel(provider, model string) string {
	provider = strings.TrimSpace(provider)
	model = strings.TrimSpace(model)
	switch {
	case provider != "" && model != "":
		return provider + "/" + model
	case model != "":
		return model
	default:
		return provider
	}
}

// ResolveRoute 解析槽位实际路由（只读，不调用模型、不写库）。
func (m *Manager) ResolveRoute(slot string) RouteResolution {
	res := RouteResolution{Slot: strings.ToUpper(strings.TrimSpace(slot))}
	if m == nil || m.cfg == nil {
		res.Error = "llm manager unavailable"
		return res
	}
	rt, err := m.resolveRoute(slot)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.Provider, res.Model, res.Source, res.OK = rt.Provider, rt.Model, rt.Source, true
	res.SourceDisplay = RouteSourceDisplay(rt.Source)
	return res
}

// LogRouteSelfCheck 启动自检：每个关键槽位打一行实际路由；
// 解析到非 DeepSeek 供应商时额外打一条 WARN（这是「结果大相径庭」最可能的原因）。
func (m *Manager) LogRouteSelfCheck() []RouteResolution {
	out := make([]RouteResolution, 0, len(KeyRouteSlots))
	if m == nil {
		return out
	}
	for _, slot := range KeyRouteSlots {
		res := m.ResolveRoute(slot)
		out = append(out, res)
		if !res.OK {
			log.Printf("[llm] slot=%s provider= model= source=unconfigured err=%v", slot, res.Error)
			continue
		}
		log.Printf("[llm] slot=%s provider=%s model=%s source=%s", slot, res.Provider, res.Model, res.Source)
		if !strings.EqualFold(res.Provider, "deepseek") {
			log.Printf("[llm] WARN slot=%s 使用非 DeepSeek 供应商 provider=%s model=%s source=%s",
				slot, res.Provider, res.Model, res.Source)
		}
	}
	return out
}
