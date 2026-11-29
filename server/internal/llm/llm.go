// Package llm LLM 编排层（v3.9.13 生产纪律版）：
//
//	槽位装配（L1 片段 + L2 段落 + 变量替换，前缀/尾部两段式）
//	→ 路由解析（配置后台工作流：节点显式绑定 → workflow.defaults 全局默认 → 未配置即报错）
//	→ 供应商调用（ark 火山方舟 | zhipu 智谱 | dashscope 阿里百炼 | deepseek）
//	  生产纪律（v3.5.1 移植主控）：退避重试 / SSE 流式 / 截断检测+预算自愈 / 调用留证
//	→ 缓存计量（隐式前缀缓存自动命中记账；火山显式 context 缓存按需创建）
//	→ JSON 提取/修复二发 → llm_calls 落库（含 cached_tokens/prefix_hash/cost_yuan
//	  + config_version/biz_type/biz_id——每场成本核算的归因锚点）。
//
// v3.9.13 红线（产品生死线，用户明确要求）：
//  1. 失败回退（fallback）链路全部移除——失败就是失败，直接报错；
//  2. 旧路由链（model.supplier / routes / default_route / names 的 glm-4.6 缺省）全部移除；
//  3. 模型唯一来源 = 配置后台（模型库条目 + 工作流绑定/全局默认）。未配置的节点调用
//     一律硬报错并指路配置后台，绝不静默降级到任何默认模型。
//
// 成本核算归因（v3.5.1）：
//
//	每条 llm_calls 记录 (config_version, biz_type, biz_id)——配置版本由 cfgver 服务注入
//	（VersionStamp 闭包），业务归因由调用方 ctx 携带（WithBiz）：
//	面试场 sid / 深挖 digID / 行业日更日 / admin 试发。运营端按版本×业务聚合出"每场成本"。
package llm

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/trace"
)

/* ---------- 业务归因（ctx 携带） ---------- */

type ctxKeyBiz struct{}

// Biz 业务归因（每场成本核算的锚点）
type Biz struct {
	Type string // interview | deepdig | growth | industry | admin
	ID   string // 面试 sid / 深挖 digID / 行业日更日 / ""
}

// CharsCounter v3.11.0（PRD v1.5 FR-B）：流式输出字符计数器——等待页真实进度的燃料。
// 调用方 WithCharsCounter 拿到派生 ctx + 计数器，把 ctx 传给 CompleteJSON；
// SSE 消费循环每收到一块 delta 就 Add（毫秒级实时）；非流式网关在响应解析后一次性 Add 全量。
// 并发安全（atomic）；nil 接收者安全（未挂计数器的调用零开销）。
type CharsCounter struct{ n atomic.Int64 }

func (c *CharsCounter) Add(delta int64) {
	if c != nil && delta > 0 {
		c.n.Add(delta)
	}
}

func (c *CharsCounter) Load() int64 {
	if c == nil {
		return 0
	}
	return c.n.Load()
}

type ctxKeyChars struct{}

// WithCharsCounter 挂载计数器（返回派生 ctx；每次调用新计数器从 0 起）
func WithCharsCounter(ctx context.Context) (context.Context, *CharsCounter) {
	c := &CharsCounter{}
	return context.WithValue(ctx, ctxKeyChars{}, c), c
}

// CharsFrom 取出计数器（未挂载返回 nil——Add/Load 均安全）
func CharsFrom(ctx context.Context) *CharsCounter {
	c, _ := ctx.Value(ctxKeyChars{}).(*CharsCounter)
	return c
}

// WithBiz 把业务归因塞进 ctx（调用方包裹；Manager 落库时取出）
func WithBiz(ctx context.Context, biz Biz) context.Context {
	return context.WithValue(ctx, ctxKeyBiz{}, biz)
}

// BizFrom 取出归因（未携带时零值）
func BizFrom(ctx context.Context) Biz {
	if ctx == nil {
		return Biz{}
	}
	if b, ok := ctx.Value(ctxKeyBiz{}).(Biz); ok {
		return b
	}
	return Biz{}
}

/* ---------- 供应商接口 ---------- */

// Req 单次调用请求
type Req struct {
	Slot            string
	Provider        string // 解析后的供应商（路由结果）
	Model           string
	System          string // 稳定前缀（缓存命中区；空则全部走 User）
	User            string // 动态尾部
	Prompt          string // 兼容拼接（System + User）
	Vars            map[string]string
	MaxTokens       int
	Temperature     float64
	PrefixHash      string // 前缀指纹（计量用）
	PrefixTokens    int    // 前缀粗估 token 数
	NoRetry         bool   // v3.9.11 probe 专用：快速失败不退避重试（连通性诊断要的是快与真）
	CacheID         string // 火山显式缓存 ID（空=隐式）
	ReasoningEffort string // v3.9.12 思考力度（GLM-5.2+ reasoning_effort；空=不发参数）
	JSONMode        bool   // v7.1：OpenAI 兼容 JSON mode（P1/P2 用；供应商不支持时省略）
	// r46a：provider 拒绝 max_tokens（400/参数错误）后降级到安全值的标记（0=未降级）。
	MaxTokensDowngraded int
}

// Resp 单次调用响应
type Resp struct {
	Text         string
	TokensIn     int
	TokensOut    int
	CachedTokens int    // 前缀缓存命中 token（账单按命中价计）
	CacheMode    string // implicit | explicit | none
	LatencyMs    int64
	CostUSD      float64
	Provider     string // r46a：实际供应商/模型/finish_reason（失败诊断日志用）
	Model        string
	FinishReason string
	// MaxTokensDowngraded 非 0 表示本次调用因 provider 400 降级到了该 max_tokens。
	MaxTokensDowngraded int
	// Fallback SKU model_policy 指定的模型不可用 → 回落全局路由时记录
	// {requested,used,reason}；正常策略命中为 nil。由 review/rewrite 写进 validation.
	Fallback *ModelFallback
}

// Supplier 供应商适配器
type Supplier interface {
	Name() string
	Complete(ctx context.Context, req Req) (Resp, error)
}

/* ---------- Manager ---------- */

// escalationCap 预算自愈翻倍上限（思考模型思考段烧 token 的兜底；超过报错由人工调配置）
const escalationCap = 32768

// Manager 编排器：路由 + 缓存记账 + 生产纪律（重试/截断自愈/留证）
type Manager struct {
	DB     *sql.DB
	cfg    *config.Manager
	hc     *http.Client // 共享 HTTP 客户端（流式空闲超时：头等 ResponseHeaderTimeout + 体读截止逐读后推；无总超时）
	log    *CallLogger  // 调用留证（data/llm_logs；SetDataDir 后启用）
	Traces *trace.Store // v3.5.2：数据动线存储（data/traces；llm 层自动开账）

	parseFailDir string // v3.5.2：解析闸拒绝原文快照目录（data/parse-fails）

	// VersionStamp 当前生效配置版本 id（cfgver 服务注入；0=未启用版本化）
	VersionStamp func() int64

	// 预算自愈粘性记忆（主控 beta3.1 纪律）：slot → 工作预算（思考模型截断后翻倍的记忆）
	budgetMu sync.Mutex
	budgets  map[string]int

	// 火山显式缓存登记表：prefix_hash → cacheID
	cacheMu  sync.Mutex
	cacheIDs map[string]arkCacheEntry

	// backoffOverride 测试用退避覆盖（包内测试注入毫秒级退避；nil=读配置）
	backoffOverride []time.Duration

	// promptResolver（r10）运行时可热改的槽位正文来源：返回 prompt_versions 当前 active 的
	// 非空 body（body 是整份 slot JSON）。未注入/无行/坏 JSON/空 body → 回退 config/prompts 文件。
	// 由 httpapi 注入 runtimecfg 读取器；llm 包本身不依赖具体存储。
	promptResolver func(slot string) (body, versionID string, ok bool)
	// modelPolicyResolver（r69）账号当前 SKU 的模型策略：key=p1/p2/... → model id。
	// 由 httpapi 注入 entitlements.ModelPolicyFor；未注入 = 只走原节点/全局链（测试/旧调用兼容）。
	modelPolicyResolver func(accountID, policyKey string) (modelID, sku string, ok bool)
}

// SetPromptResolver 注入“DB 优先”的槽位正文解析器（r10 统一热改）。
// 解析器只应返回 prompt_versions 已发布（active）的非空 body；文件回退由本包负责。
func (m *Manager) SetPromptResolver(fn func(slot string) (body, versionID string, ok bool)) {
	m.promptResolver = fn
}

// slotFor 取本次调用应使用的槽位：DB active body（整份 slot JSON）优先，文件兜底。
// 返回值 source：file | db:<prompt_versions.id>；找不到任何来源时 sl=nil。
func (m *Manager) slotFor(slot string) (sl *config.Slot, source string) {
	fileSlot := m.cfg.Slot(slot)
	if m.promptResolver != nil {
		if body, id, ok := m.promptResolver(slot); ok {
			var dbSlot config.Slot
			if err := json.Unmarshal([]byte(body), &dbSlot); err == nil && len(dbSlot.Sections) > 0 {
				return &dbSlot, "db:" + id
			}
			log.Printf("[llm] slot=%s prompt_versions(%s) body 不是合法 slot JSON（回退 config/prompts 文件）", slot, id)
		}
	}
	if fileSlot == nil {
		return nil, ""
	}
	return fileSlot, "file"
}

type arkCacheEntry struct {
	ID      string
	Expires time.Time
}

// NewManager 构造
func NewManager(db *sql.DB, cfg *config.Manager) *Manager {
	return &Manager{
		DB: db, cfg: cfg,
		cacheIDs: map[string]arkCacheEntry{},
		budgets:  map[string]int{},
		hc:       &http.Client{Transport: newLLMTransport()},
	}
}

// SetDataDir 接线调用留证目录（data/llm_logs + data/parse-fails；不调用则不留证）
func (m *Manager) SetDataDir(dir string) {
	m.parseFailDir = filepath.Join(dir, "parse-fails")
	m.log = &CallLogger{
		Dir: filepath.Join(dir, "llm_logs"),
		Enabled: func() bool {
			lc := m.cfg.Server().Model.LLMLog
			return lc.Enabled == nil || *lc.Enabled
		},
		KeepF: func() int { return m.cfg.Server().Model.LLMLog.KeepFiles },
		KeepD: func() int { return m.cfg.Server().Model.LLMLog.KeepDays },
	}
}

/* ---------- 预算自愈（主控 beta3.1 thinking-budget self-heal） ---------- */

// workingBudget 槽位工作预算：max(路由配置值, 粘性记忆值)——截断翻倍只增不减
func (m *Manager) workingBudget(slot string, cfgMax int) int {
	m.budgetMu.Lock()
	defer m.budgetMu.Unlock()
	if b, ok := m.budgets[slot]; ok && b > cfgMax {
		return b
	}
	return cfgMax
}

func (m *Manager) rememberBudget(slot string, budget int) {
	m.budgetMu.Lock()
	defer m.budgetMu.Unlock()
	m.budgets[slot] = budget
}

/* ---------- 退避（model.backoff_seconds，热感知） ---------- */

func (m *Manager) backoff() []time.Duration {
	if m.backoffOverride != nil {
		return m.backoffOverride
	}
	secs := m.cfg.Server().Model.Backoff
	if len(secs) == 0 {
		secs = []int{20, 45, 60} // 主控生产默认
	}
	out := make([]time.Duration, len(secs))
	for i, s := range secs {
		out[i] = time.Duration(s) * time.Second
	}
	return out
}

/* ---------- 路由 ---------- */

// route 槽位 → 模型库条目（v3.9.13 无默认纪律版；r35 DB 优先级明确）。
// 唯一路径：DB wf_node_models 节点 override → DB wf_global_default → server.json
// workflow.nodes[slot] → workflow.defaults[kind] → 报错。
// 旧路由链（model.supplier 全局开关 / routes[slot] / default_route / names 的 glm-4.6 缺省）
// 已全部移除——未配置就是未配置，直接硬报错指路配置后台，绝不静默降级。
type routeInfo struct {
	Provider        string
	Model           string
	Temperature     float64
	MaxTokens       int
	ReasoningEffort string                // v3.9.12 思考力度透传（条目 params.reasoning_effort；空=不发）
	Entry           *config.ModelEntry    // 工作流绑定解析出的模型库条目（nil=不可能——未绑定直接报错）
	Endpoint        *config.ModelEndpoint // v3.9.11：条目级接入（key 粒度=模型；优先于供应商级 legacy）
	// Source 本次路由的来源（可观测）：node_binding | db_global | config_default。
	// 优先级即解析顺序：node_binding > db_global（DB，覆盖 server.json）> config_default（server.json）。
	Source string
}

// errUnconfigured 未配置错误（统一口径，指路配置后台）
func errUnconfigured(node, kind string) error {
	if kind == "" {
		kind = "llm"
	}
	return fmt.Errorf("llm: 节点 %s 未配置模型（后台 → 工作流编排 → 给该节点绑定模型库条目，或设 %s 全局默认）——未配置一律拒绝调用，不再回退任何默认模型", node, kind)
}

// legacySeedMaxTokens 旧版模型参数库的出厂 max_tokens（全模型同一值）——见 resolveRoute 第 0 步。
const legacySeedMaxTokens = 2048

func (m *Manager) resolveRoute(slot string) (routeInfo, error) {
	slot = strings.ToLower(slot)
	// 0) 后台「模型参数 + 节点绑定」DB 优先（热更新：改完立即生效，无需重启）
	if m.DB != nil {
		var name, prov, model, base, keyEnv, apiKey string
		var temp float64
		var maxTok int
		err := m.DB.QueryRow(`SELECT w.name,w.provider,w.model,w.base_url,w.api_key_env,w.api_key,w.temperature,w.max_tokens
			FROM wf_node_models b JOIN wf_models w ON w.id=b.model_id
			WHERE UPPER(b.node_id)=? AND w.enabled=1`, strings.ToUpper(slot)).Scan(&name, &prov, &model, &base, &keyEnv, &apiKey, &temp, &maxTok)
		if err == nil && base != "" && model != "" {
			ep := config.ModelEndpoint{BaseURL: base, APIKeyEnv: keyEnv, APIKey: apiKey}
			// v9.14：旧版模型参数库把 max_tokens 出厂写死 2048（全模型同一值）——S11 需要 24000，
			// 2048 会把结构化 JSON 截断成坏 JSON。仍等于旧默认值的行按「自动」处理：
			// max_tokens=0 → routeParams 用 config.max_output_tokens[slot]（槽位级预算，推荐）。
			if maxTok == legacySeedMaxTokens {
				maxTok = 0
			}
			// v9.14：DB 模型库不存 reasoning_effort（思考力度）——同 provider+model 的注册表条目
			// 若声明了它（出厂 glm-5.3/5.3-flash = low），沿用它。否则 GLM-5.x 这类思考模型会把
			// max_tokens 全烧在 reasoning_content 上、content 为空 → JSON 解析失败（真实走查复现）。
			effort := ""
			for _, re := range m.cfg.Server().Registry.Models {
				if re.Provider == prov && re.Model == model {
					effort = re.Params.ReasoningEffort
					break
				}
			}
			e := config.ModelEntry{ID: "db:" + name, DisplayName: name, Kind: "llm", Provider: prov, Model: model, Endpoint: ep,
				Params: config.ModelParams{Temperature: temp, MaxTokens: maxTok, ReasoningEffort: effort}}
			return routeInfo{Provider: prov, Model: model, Temperature: temp, MaxTokens: maxTok, ReasoningEffort: strings.ToLower(strings.TrimSpace(effort)), Entry: &e, Endpoint: &ep,
				Source: RouteSourceNodeBinding}, nil
		}
	}
	// 0.5) 全局默认绑定（产品数据流页唯一一个「全局绑定」，所有业务线共用）：
	// 存 wf_global_default（DB，热更），可在后台改成任意模型库条目（wm_*）。
	if m.DB != nil {
		var globalModel string
		if err := m.DB.QueryRow(`SELECT model_id FROM wf_global_default WHERE id=1`).Scan(&globalModel); err == nil && globalModel != "" {
			if rt, ok := m.routeFromDBModel(globalModel, slot); ok {
				rt.Source = RouteSourceDBGlobal // 已有库的 wf_global_default 会覆盖 server.json 默认
				return rt, nil
			}
		}
	}
	// 1) 节点显式绑定（绑定即用户意图；条目失效/被禁用 → 报错，不向下继承防意外漂移）
	if b, ok := m.cfg.NodeBinding(slot); ok && b.ModelID != "" {
		e, found := m.cfg.EntryByID(b.ModelID)
		if !found || e.Disabled {
			return routeInfo{}, fmt.Errorf("llm: 节点 %s 绑定的条目 %s 不存在或已禁用（后台 → 模型库检查，或重新绑定）", slot, b.ModelID)
		}
		rt := routeFromEntry(e)
		rt.Source = RouteSourceNodeBinding
		return rt, nil
	}
	// 2) 全局默认（kind → 条目）：未绑定节点自动继承。
	// v9.15.3：默认值可以是 server.json 模型库 id（zhipu-glm-5-3-flash），
	// 也可以是后台「AI 模型库」的 DB 条目 id（wm_…）——数据流页与 AI 模型库共用同一个默认。
	if nd, ok := config.NodeDescByID(slot); ok {
		if def := m.cfg.Server().Workflow.Defaults[nd.Kind]; def != "" {
			if e, found := m.cfg.EntryByID(def); found && !e.Disabled {
				rt := routeFromEntry(e)
				rt.Source = RouteSourceConfigDefault // server.json workflow.defaults（DB 未覆盖时才生效）
				return rt, nil
			}
			// 回落：DB 模型库条目（wf_models）——同一份「模型库」数据，避免两套默认互相打架
			if rt, ok := m.routeFromDBModel(def, slot); ok {
				rt.Source = RouteSourceConfigDefault
				return rt, nil
			}
			return routeInfo{}, fmt.Errorf("llm: %s 全局默认条目 %s 不存在或已禁用（后台 → 产品数据流/AI 模型库检查）", nd.Kind, def)
		}
	}
	// 3) 未配置 → 硬报错（无默认模型、无回退）
	kind := "llm"
	if nd, ok := config.NodeDescByID(slot); ok {
		kind = nd.Kind
	}
	return routeInfo{}, errUnconfigured(slot, kind)
}

// routeFromDBModel 从后台「AI 模型库」DB 条目（wf_models）解析路由。
// 用于全局默认引用 wm_*（产品数据流页选的默认模型就是模型库条目）——与节点绑定同一份数据源。
func (m *Manager) routeFromDBModel(modelID, slot string) (routeInfo, bool) {
	if m.DB == nil || strings.TrimSpace(modelID) == "" {
		return routeInfo{}, false
	}
	var name, prov, model, base, keyEnv, apiKey string
	var temp float64
	var maxTok int
	err := m.DB.QueryRow(`SELECT w.name,w.provider,w.model,w.base_url,w.api_key_env,w.api_key,w.temperature,w.max_tokens
		FROM wf_models w WHERE w.id=? AND w.enabled=1`, modelID).Scan(&name, &prov, &model, &base, &keyEnv, &apiKey, &temp, &maxTok)
	if err != nil || model == "" {
		return routeInfo{}, false
	}
	if maxTok == legacySeedMaxTokens {
		maxTok = 0
	}
	effort := ""
	for _, re := range m.cfg.Server().Registry.Models {
		if re.Provider == prov && re.Model == model {
			effort = re.Params.ReasoningEffort
			break
		}
	}
	ep := config.ModelEndpoint{BaseURL: base, APIKeyEnv: keyEnv, APIKey: apiKey}
	e := config.ModelEntry{ID: "db:" + name, DisplayName: name, Kind: "llm", Provider: prov, Model: model, Endpoint: ep,
		Params: config.ModelParams{Temperature: temp, MaxTokens: maxTok, ReasoningEffort: effort}}
	return routeInfo{Provider: prov, Model: model, Temperature: temp, MaxTokens: maxTok,
		ReasoningEffort: strings.ToLower(strings.TrimSpace(effort)), Entry: &e, Endpoint: &ep}, true
}

// routeFromEntry 条目 → 路由信息（模型名缺失 = 条目不完整，硬报错）。
// Azure OpenAI 例外：model 空时允许用 AZURE_OPENAI_DEPLOYMENT 兜底（部署名环境变量
// 与条目 model 同义；条目显式填了 model 仍以条目为准）。
func routeFromEntry(e config.ModelEntry) routeInfo {
	if e.Provider == AzureOpenAIProvider && strings.TrimSpace(e.Model) == "" {
		if d := azureDeployment(""); d != "" {
			e.Model = d
		}
	}
	ep := e.Endpoint // 拷贝快照（避免持有切片元素指针被后续热更变动）
	return routeInfo{Provider: e.Provider, Model: e.Model,
		Temperature:     e.Params.Temperature,
		MaxTokens:       e.Params.MaxTokens,
		ReasoningEffort: strings.ToLower(strings.TrimSpace(e.Params.ReasoningEffort)), // 仅 low|high|max 合法（GLM-5.2+；空=不发，兼容旧模型）
		Entry:           &e, Endpoint: &ep}
}

func (m *Manager) maxOut(slot string) int {
	mc := m.cfg.Server().Model
	if v, ok := mc.MaxOut[strings.ToLower(slot)]; ok {
		return v
	}
	return mc.MaxOut["default"]
}

// routeParams 条目参数 0 值回填全局缺省（温度/预算）——参数默认不属于“模型降级”，仅数值补齐
// isMaxTokensRejected provider 是否因 max_tokens 参数超限拒绝（400/参数错误）。
func isMaxTokensRejected(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	paramish := strings.Contains(s, "400") || strings.Contains(s, "invalid_request") ||
		strings.Contains(s, "parameter") || strings.Contains(s, "invalid")
	if !paramish {
		return false
	}
	return strings.Contains(s, "max_tokens") || strings.Contains(s, "max output") ||
		strings.Contains(s, "maximum") || strings.Contains(s, "too large") || strings.Contains(s, "exceed")
}

func (m *Manager) routeParams(rt routeInfo, slot string) routeInfo {
	mc := m.cfg.Server().Model
	if rt.Temperature == 0 {
		rt.Temperature = mc.Temperature
	}
	if rt.MaxTokens == 0 {
		rt.MaxTokens = m.maxOut(slot)
	}
	return rt
}

/* ---------- 主入口 ---------- */

// failInfo 修复二发的上下文（REPAIR 槽位注入用）：上一次被拒的输出原文（截断）+ 解析错误
type failInfo struct {
	Text string // 上一次输出（截断保留）
	Err  string // 解析错误
}

// CompleteJSON 装配槽位 → 调供应商 → 提取 JSON → 解析到 out；全程 llm_calls 落库（含缓存计量与归因）。
// 原子纪律：调用失败不产生半写业务状态（由调用方保证），本方法只负责可观测（trace）。
// 生产纪律（v3.5.1）：
//   - 截断预算自愈——TruncatedError 时预算翻倍重试（最多 2 次，槽位粘性记忆）；
//   - 修复二发——JSON 解析失败按 repair_max 次数重发（v3.6：修复指令改由 REPAIR 槽位装配，
//     注入解析错误与上次被拒原文；槽位缺失时退回内置一行指令；前缀不动——缓存纪律）。
func (m *Manager) CompleteJSON(ctx context.Context, accountID, slot string, vars map[string]string, out any) error {
	return m.completeJSON(ctx, accountID, slot, vars, out, 0, failInfo{})
}

// CompleteText v7.1：按槽位路由直接调模型，返回原始文本（P1/P2 大提示词用，不解析 JSON）。
// 与 CompleteJSON 的差异：不做槽位模板装配/JSON 修复；system+user 由调用方组装（P1/P2 的
// MATERIALS 块用 {{VAR}} 渲染）。仍写 llm_calls（slot/prompt 版本/成本/耗时）。
func (m *Manager) CompleteText(ctx context.Context, accountID, slot, system, user string, maxTokens int, temperature float64) (Resp, error) {
	rt, fallback, err := m.resolveRouteFor(slot, accountID)
	if err != nil {
		m.logCall(ctx, accountID, slot, 0, "", "", "", 0, 0, 0, "", 0, 0, false, err.Error(), "resume."+slot)
		return Resp{}, err
	}
	if rt.Model == "" {
		err = fmt.Errorf("llm: 槽位 %s 未绑定模型（后台 → 产品数据流/AI 模型库）", slot)
		m.logCall(ctx, accountID, slot, 0, rt.Provider, "", "", 0, 0, 0, "", 0, 0, false, err.Error(), "resume."+slot)
		return Resp{}, err
	}
	rt = m.routeParams(rt, slot)
	if temperature > 0 {
		rt.Temperature = temperature
	}
	if maxTokens <= 0 {
		maxTokens = rt.MaxTokens
	}
	req := Req{Slot: slot, Provider: rt.Provider, Model: rt.Model, System: system, User: user,
		Prompt: system + "\n\n" + user, Temperature: rt.Temperature, MaxTokens: maxTokens,
		ReasoningEffort: rt.ReasoningEffort}
	req.PrefixHash, req.PrefixTokens = prefixFingerprint(system)
	sup, serr := m.supplierFor(ctx, rt, &req)
	if serr != nil {
		m.logCall(ctx, accountID, slot, 0, rt.Provider, rt.Model, req.PrefixHash, 0, 0, 0, "", 0, 0, false, serr.Error(), "resume."+slot)
		return Resp{}, serr
	}
	resp, cerr := sup.Complete(ctx, req)
	// r46a：CompleteText（P1/P2）也走 provider 400 max_tokens 降级一次；正常 200 不降级。
	if cerr != nil && req.MaxTokens > 65536 && isMaxTokensRejected(cerr) {
		safe := 65536
		log.Printf("[llm] max_tokens_downgraded slot=%s %d→%d reason=%v", slot, req.MaxTokens, safe, cerr)
		req.MaxTokensDowngraded = safe
		req.MaxTokens = safe
		resp, cerr = sup.Complete(ctx, req)
	}
	if req.MaxTokensDowngraded > 0 {
		resp.MaxTokensDowngraded = req.MaxTokensDowngraded
	}
	resp.Provider, resp.Model = rt.Provider, rt.Model
	resp.Fallback = fallback
	cost := m.costYuanOf(rt, resp.TokensIn, resp.TokensOut, resp.CachedTokens)
	m.logCall(ctx, accountID, slot, 0, rt.Provider, rt.Model, req.PrefixHash, resp.TokensIn, resp.TokensOut, resp.LatencyMs, resp.CacheMode, resp.CachedTokens, cost, cerr == nil, errStrOf(cerr), "resume."+slot)
	if cerr != nil {
		return resp, cerr
	}
	return resp, nil
}

// RegenerateJSON v3.10.0：业务级校验拒收后的重生成通道（R12 无依据不入账的工程落点）。
// 与 CompleteJSON 的区别：注入业务校验错误（如 score_card 对账不过）作为修复指令，
// 并把上次被拒的结构化产物作为参考传入——模型拿到精确的违规明细后定向修正。
// prev 以 JSON 序列化注入（结构化产物）；out 接收重生成结果。
func (m *Manager) RegenerateJSON(ctx context.Context, accountID, slot string, vars map[string]string, prev any, bizErr string, out any) error {
	prevJSON, _ := json.Marshal(prev)
	fi := failInfo{Text: clipRunes(string(prevJSON), 6000), Err: "业务校验拒收：" + bizErr}
	// 复用修复二发链（attempt=1 → 尾部附修复指令；前缀不动——缓存纪律）
	return m.completeJSON(ctx, accountID, slot, vars, out, 1, fi)
}

func (m *Manager) completeJSON(ctx context.Context, accountID, slot string, vars map[string]string, out any, attempt int, fail failInfo) (err error) {
	// r10 统一运行时：prompt_versions active body（整份 slot JSON）优先，config/prompts 文件兜底。
	// 后台发布后 runtimecfg 缓存失效 → 同进程下一次调用即用新正文；坏 JSON/空 body 自动回退文件。
	sl, src := m.slotFor(slot)
	if sl == nil {
		return fmt.Errorf("llm: 槽位不存在 %s", slot)
	}
	if attempt == 0 {
		if strings.HasPrefix(src, "db:") {
			log.Printf("[llm] slot=%s source=%s", slot, src)
		} else {
			log.Printf("[llm] slot=%s source=%s v%d", slot, src, sl.Version)
		}
	}
	// v3.5.2 数据链路定位：业务调用点。调用链：业务 → CompleteJSON → completeJSON(a0)
	// [→ completeJSON(a1)…修复二发]；skip = 2 + attempt（修复二发时链路多一层）
	// ——落到 llm_calls.caller + 动线 entry 步骤；“哪个函数哪一行调大模型”一眼可查
	caller := ""
	if pc, file, line, ok := runtime.Caller(2 + attempt); ok {
		caller = fmt.Sprintf("%s:%d", shortPathOf(file), line)
		if f := runtime.FuncForPC(pc); f != nil {
			caller = shortFnOf(f.Name()) + " " + caller
		}
	}
	// v3.5.2 数据动线：attempt==0 时若 ctx 已有 Rec（业务层开账）则续用同一条动线
	// （不代收口——收口归开账方）；否则带 Biz 归因的调用自动开账+自动收口（业务零改动）。
	var rec *trace.Rec
	if attempt == 0 && m.Traces != nil {
		if existing := trace.RecFrom(ctx); existing != nil {
			rec = existing // 业务层已开账：续用（一次深挖 = 一条动线，S11/S12 同挂）
		} else if biz := BizFrom(ctx); biz.Type != "" {
			rec, ctx = m.Traces.Ensure(ctx, biz.Type, accountID, biz.ID)
			defer func() { rec.Finish(err == nil, errStrOf(err)) }() // 自动开账者自动收口
		}
	} else if r := trace.RecFrom(ctx); r != nil {
		rec = r // 修复二发：续用外层动线（不再开账/收口）
	}
	if rec != nil {
		spOpen := rec.Begin("entry", "业务入口（CompleteJSON 装配入口）")
		spOpen.In(fmt.Sprintf("slot=%s v%d vars=%d attempt=%d", slot, sl.Version, len(vars), attempt))
		spOpen.Meta("caller", caller)
		spOpen.Out(fmt.Sprintf("vars keys: %s", varKeys(vars)))
		spOpen.End()
	}
	prefix, tail := AssembleSplit(sl, m.cfg, vars)
	rt, fallback, rerr := m.resolveRouteFor(slot, accountID)
	if rerr != nil {
		// v3.9.13 红线：未配置/绑定失效 → 硬报错（无默认模型、无回退）
		if rec != nil {
			spR := rec.Begin("route", "路由解析（工作流绑定 → 全局默认 → 未配置即报错）")
			spR.Fail2(rerr.Error())
			spR.End()
		}
		m.logCall(ctx, accountID, slot, sl.Version, "", "", "", 0, 0, 0, "", 0, 0, false, rerr.Error(), caller)
		return rerr
	}
	if fallback != nil {
		log.Printf("[llm] model_fallback slot=%s requested=%s used=%s reason=%s", slot, fallback.Requested, fallback.Used, fallback.Reason)
	}
	if rt.Model == "" {
		h, _ := prefixFingerprint(prefix)
		rerr = fmt.Errorf("llm: 条目 %s 未填模型名（后台 → 模型库 → 编辑条目补「供应商模型名」）", rt.EntryID())
		m.logCall(ctx, accountID, slot, sl.Version, rt.Provider, "", h, 0, 0, 0, "", 0, 0, false, rerr.Error(), caller)
		return rerr
	}
	rt = m.routeParams(rt, slot)

	req := Req{
		Slot: slot, Provider: rt.Provider, Model: rt.Model,
		System: prefix, User: tail, Prompt: prefix + "\n\n" + tail,
		Vars: vars, Temperature: rt.Temperature,
		ReasoningEffort: rt.ReasoningEffort,
	}
	req.PrefixHash, req.PrefixTokens = prefixFingerprint(prefix)
	budget := m.workingBudget(slot, rt.MaxTokens)
	req.MaxTokens = budget
	if rec != nil {
		spA := rec.Begin("assemble", "槽位装配（L1 片段+L2 段落 → 前缀/尾部两段式）")
		spA.Meta("prefix_hash", req.PrefixHash).Meta("prefix_tokens", strconv.Itoa(req.PrefixTokens))
		spA.Out(fmt.Sprintf("前缀 %d 字（缓存命中区，场内复用）/ 尾部 %d 字（每轮全价）", len(prefix), len(tail)))
		spA.End()
		spR := rec.Begin("route", "路由解析（工作流绑定 → 全局默认）")
		spR.Decide(fmt.Sprintf("%s/%s max_tokens=%d（条目 %s）", rt.Provider, rt.Model, rt.MaxTokens, rt.EntryID()))
		spR.End()
	}

	sup, err := m.supplierFor(ctx, rt, &req)
	if err != nil {
		m.logCall(ctx, accountID, slot, sl.Version, rt.Provider, rt.Model, req.PrefixHash, 0, 0, 0, "", 0, 0, false, err.Error(), caller)
		return err
	}
	if attempt > 0 {
		// 修复二发（v3.6）：修复指令由 REPAIR 槽位装配（后台可热改），注入解析错误+上次被拒原文；
		// 槽位缺失/装配失败时退回内置一行指令（永不阻塞修复路径）。前缀不动——缓存纪律。
		dir := m.repairDirective(fail, slot)
		req.User += "\n\n" + dir
		req.Prompt += "\n\n" + dir
	}

	// 调用 + 截断预算自愈（最多 2 次翻倍；修复二发共用同一供应商解析结果）
	var spCall *trace.Span
	if rec != nil {
		spCall = rec.Begin("llm_call", fmt.Sprintf("供应商调用 %s/%s", rt.Provider, rt.Model))
		ctx = trace.WithSpan(ctx, spCall) // completeVia 挂 http attempt 子步骤（"哪一行发起传输"）
	}
	var resp Resp
	downgraded := false
	for esc := 0; ; esc++ {
		var cerr error
		resp, cerr = sup.Complete(ctx, req)
		// r46a：provider 拒绝 max_tokens（如 300k 超上限 → 400/参数错误）时自动降级一次，
		// 不要把 300k 的 400 直接抛给用户；正常 200 永不降级。
		if cerr != nil && !downgraded && req.MaxTokens > 65536 && isMaxTokensRejected(cerr) {
			safe := 65536
			log.Printf("[llm] max_tokens_downgraded slot=%s %d→%d reason=%v", slot, req.MaxTokens, safe, cerr)
			req.MaxTokensDowngraded = safe
			req.MaxTokens = safe
			budget = safe
			downgraded = true
			continue
		}
		var te *TruncatedError
		if errors.As(cerr, &te) && esc < 2 {
			nb := budget * 2
			if nb > escalationCap {
				nb = escalationCap
			}
			if nb > budget {
				m.rememberBudget(slot, nb) // 粘性记忆：后续同槽位调用直接从高预算起步
				budget, req.MaxTokens = nb, nb
				if spCall != nil {
					spCall.Note(fmt.Sprintf("第 %d 次截断 → 预算自愈翻倍 %d→%d（粘性记忆）", esc+1, budget/2, nb))
				}
				continue
			}
		}
		if cerr != nil {
			// v3.9.13 红线：供应商失败直接报错——无回退、无降级（静默回退会把
			// 「未接入」伪装成「成功」，v3.9.10 事故教训）。
			m.logCall(ctx, accountID, slot, sl.Version, rt.Provider, rt.Model, req.PrefixHash, resp.TokensIn, resp.TokensOut, resp.LatencyMs, resp.CacheMode, resp.CachedTokens, 0, false, cerr.Error(), caller)
			if spCall != nil {
				spCall.Fail2(cerr.Error())
				spCall.End()
			}
			return fmt.Errorf("llm %s: %w", slot, cerr)
		}
		break
	}
	resp.Provider, resp.Model = rt.Provider, rt.Model
	if req.MaxTokensDowngraded > 0 {
		resp.MaxTokensDowngraded = req.MaxTokensDowngraded
	}
	if spCall != nil {
		spCall.Meta("tokens_in", strconv.Itoa(resp.TokensIn)).Meta("tokens_out", strconv.Itoa(resp.TokensOut))
		spCall.Meta("cached_tokens", strconv.Itoa(resp.CachedTokens)).Meta("cache_mode", orStr(resp.CacheMode))
		spCall.Meta("latency_ms", strconv.FormatInt(resp.LatencyMs, 10))
		spCall.Out(fmt.Sprintf("输出 %d 字（cached=%d tok / %s）", runeLen(resp.Text), resp.CachedTokens, orStr(resp.CacheMode)))
		spCall.End()
	}

	// JSON 提取（容错：markdown 围栏/前后噪声）+ 确定性结构修复 + 修复二发
	text := ExtractJSON(resp.Text)
	if jerr := json.Unmarshal([]byte(text), out); jerr != nil {
		// v3.10.2 确定性结构修复：实测 glm-5.3 长 JSON 两类高频畸形（多余闭合符/根提前闭合）
		// 只修分隔符不动内容，修好必须整份重新 parse 成功——业务层校验（R12）照常把闸。
		if fixed, rok, rnote := RepairJSON(text, jerr); rok {
			if err2 := json.Unmarshal([]byte(fixed), out); err2 == nil {
				if rec != nil {
					spR := rec.Begin("json_repair", "确定性 JSON 结构修复（分隔符级，零内容改动）")
					spR.Out(rnote + "；原始畸形文本已存 data/parse-fails/")
					spR.End()
				}
				log.Printf("[llm] JSON 结构修复成功 slot=%s attempt=%d：%s", slot, attempt, rnote)
				m.dumpParseFail(slot, attempt, resp.Text) // 留痕：修复前的原文仍落盘（审计）
				text = fixed
				jerr = nil
			}
		}
		if jerr != nil {
			// v9.15.2：宽容解析兜底——超长输出常见括号/逗号错乱，严格解析失败的文本
			// 按 key/value 重新抽取成合法 JSON（用户要求：直接解析，不假设模型一定给对 JSON）。
			if fixed, lerr := LenientJSON(resp.Text); lerr == nil {
				if err2 := json.Unmarshal(fixed, out); err2 == nil {
					if rec != nil {
						spL := rec.Begin("lenient_json", "宽容解析（结构错误容错：按 key/value 重抽取）")
						spL.Out(fmt.Sprintf("原文 %d 字 → 重抽取 %d 字", runeLen(resp.Text), len(fixed)))
						spL.End()
					}
					log.Printf("[llm] 宽容解析成功 slot=%s attempt=%d（原文 %d 字，结构不严格）", slot, attempt, runeLen(resp.Text))
					m.dumpParseFail(slot, attempt, resp.Text) // 留痕：被拒原文
					text = string(fixed)
					jerr = nil
				}
			}
		}
		if jerr != nil {
			repairMax := m.cfg.Server().Model.RepairMax
			m.dumpParseFail(slot, attempt, resp.Text) // v3.5.2：被拒原文落盘（coldstart 事故教训：不留痕=盲调）
			if rec != nil {
				spP := rec.Begin("parse", "JSON 提取与校验（剥围栏/前后噪声）")
				spP.Fail2("解析失败: " + jerr.Error())
				if attempt < repairMax {
					spP.Decide(fmt.Sprintf("发起修复二发（第 %d/%d 次）——尾部附 JSON 纪律重申，前缀不动（缓存纪律）", attempt+1, repairMax))
				}
				spP.Out(fmt.Sprintf("原文 %d 字已存 data/parse-fails/", runeLen(resp.Text)))
				spP.End()
			}
			if attempt < repairMax {
				m.logCall(ctx, accountID, slot, sl.Version, rt.Provider, rt.Model, req.PrefixHash, resp.TokensIn, resp.TokensOut, resp.LatencyMs, resp.CacheMode, resp.CachedTokens, 0, false, "json decode: "+jerr.Error(), caller)
				return m.completeJSON(ctx, accountID, slot, vars, out, attempt+1, failInfo{Text: clipRunes(resp.Text, 3000), Err: jerr.Error()})
			}
			m.logCall(ctx, accountID, slot, sl.Version, rt.Provider, rt.Model, req.PrefixHash, resp.TokensIn, resp.TokensOut, resp.LatencyMs, "", 0, 0, false, "json decode: "+jerr.Error(), caller)
			return fmt.Errorf("llm %s: JSON 解析失败: %w", slot, jerr)
		}
	}
	if rec != nil && attempt > 0 {
		spP := rec.Begin("parse", "JSON 提取与校验（修复二发后成功）")
		spP.Out(fmt.Sprintf("第 %d 次尝试解析成功（%d 字）", attempt+1, runeLen(resp.Text)))
		spP.End()
	}

	cost := m.costYuanOf(rt, resp.TokensIn, resp.TokensOut, resp.CachedTokens)
	m.logCall(ctx, accountID, slot, sl.Version, rt.Provider, rt.Model, req.PrefixHash, resp.TokensIn, resp.TokensOut, resp.LatencyMs, resp.CacheMode, resp.CachedTokens, cost, true, "", caller)
	return nil
}

// repairDirective 修复指令装配：**按槽位语言**选 REPAIR_ZH / REPAIR_EN，
// 再回退到语言中立的 REPAIR（旧库只有 REPAIR 时行为不变），最后才是内置兜底。
//
// 纪律（r61）：输入英文简历的链路，连「修复二发」的指令也必须是英文——
// 否则一次 JSON 畸形就会让英文链路被中文指令带偏（与中文链路被英文模板带偏同源）。
func (m *Manager) repairDirective(fail failInfo, slot string) string {
	if m != nil && m.cfg != nil {
		for _, name := range repairSlotChain(slot, m.cfg) {
			if sl, _ := m.slotFor(name); sl != nil {
				if dir := Assemble(sl, m.cfg, map[string]string{"error": fail.Err, "prev_output": fail.Text}); strings.TrimSpace(dir) != "" {
					return dir
				}
			}
		}
	}
	return repairFallback(slot)
}

// repairSlotChain 槽位语言 → 修复槽位优先级（语言专属在前，REPAIR 兜底兼容旧库）。
// r62：优先读槽位自身的 Language 属性（config.Slot.Language）；属性为空时才用
// _EN/_ZH 后缀兜底（S22 这类无 language 属性的旧槽位行为不变）。
func repairSlotChain(slot string, cfg *config.Manager) []string {
	lang := ""
	if cfg != nil {
		if sl := cfg.Slot(slot); sl != nil {
			lang = strings.ToLower(strings.TrimSpace(sl.Language))
		}
	}
	if lang == "" {
		switch {
		case strings.HasSuffix(strings.ToUpper(strings.TrimSpace(slot)), "_ZH"):
			lang = "zh"
		case strings.HasSuffix(strings.ToUpper(strings.TrimSpace(slot)), "_EN"):
			lang = "en"
		}
	}
	switch lang {
	case "zh":
		return []string{"REPAIR_ZH", "REPAIR"}
	case "en":
		return []string{"REPAIR_EN", "REPAIR"}
	}
	return []string{"REPAIR"}
}

// repairFallback 槽位整体缺失时的内置一行指令（永不让修复路径阻塞）。
// _EN 走英文；其余（含语言中立/中文槽位）保持原有中文一行，避免改变既有行为。
func repairFallback(slot string) string {
	if strings.HasSuffix(strings.ToUpper(strings.TrimSpace(slot)), "_EN") {
		return "【Repair directive】Your previous output was not valid JSON. Return one valid JSON object only — no markdown fences, no commentary — and keep all natural-language values in English."
	}
	return "【修复指令】上一次输出不是合法 JSON。只输出一个合法 JSON 对象，不要 markdown 代码块，不要任何解释文字。"
}

// clipRunes 按字数截断（尾部加省略号）
func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…（已截断）"
}

// supplierFor 路由解析 → 火山显式缓存武装 → 供应商适配器。
// 接入点判定条目级优先（rt.Endpoint.BaseURL）
// ——条目自带接入点即视为已配置；条目未带时回退供应商级 legacy（model.providers）。
func (m *Manager) supplierFor(ctx context.Context, rt routeInfo, req *Req) (Supplier, error) {
	if rt.Provider == "" {
		return nil, fmt.Errorf("llm: 路由未解析（未配置模型条目）")
	}
	if rt.Endpoint == nil && m.providerCfg(rt.Provider).BaseURL == "" {
		return nil, fmt.Errorf("llm: 条目 %q 未配置接入点（编辑模型条目填「接入点 + API Key」；或供应商级 model.providers.%s.base_url）", orStr(rt.EntryID()), rt.Provider)
	}
	if rt.Endpoint != nil && rt.Endpoint.BaseURL == "" && m.providerCfg(rt.Provider).BaseURL == "" {
		return nil, fmt.Errorf("llm: 条目 %q 未配置接入点（编辑模型条目填「接入点 + API Key」）", orStr(rt.EntryID()))
	}
	// 缓存模式：auto | implicit | explicit | off（explicit 仅火山方舟支持 context/create）
	mode := m.cfg.Server().Model.Cache.Mode
	if mode == "" {
		mode = "auto"
	}
	if mode == "explicit" && rt.Provider == "ark" && req.PrefixTokens >= m.cfg.Server().Model.Cache.MinPrefixTokens {
		// 同前缀复用 cache_id；未登记则创建（失败静默降级隐式——显式缓存是优化不是依赖）
		if id, ok := m.arkCacheID(req.PrefixHash); ok {
			req.CacheID = id
		} else if id, err := m.createArkCache(ctx, &OAIClient{provider: "ark"}, *req); err == nil {
			m.rememberArkCache(req.PrefixHash, id)
			req.CacheID = id
		}
	}
	return &managerClient{m: m, provider: rt.Provider, ep: rt.Endpoint}, nil
}

// EntryID 路由条目 id（未解析为空）
func (rt routeInfo) EntryID() string {
	if rt.Entry == nil {
		return ""
	}
	return rt.Entry.ID
}

/* ---------- 前缀指纹 ---------- */

func prefixFingerprint(prefix string) (hash string, tokens int) {
	if prefix == "" {
		return "", 0
	}
	sum := sha256.Sum256([]byte(prefix))
	return hex.EncodeToString(sum[:16]), len(prefix) / 4 // 4 字符≈1 token 粗估
}

/* ---------- 成本核算 ---------- */

// costYuanOf 按路由核算单次调用成本（元）。
// v3.9：工作流绑定的条目价优先（条目可逐参数编辑——供应商调价只改条目价即可）;
// 未绑定时回退 model.pricing 价目表（旧口径不变）。
func (m *Manager) costYuanOf(rt routeInfo, tin, tout, cached int) float64 {
	if rt.Entry != nil && (rt.Entry.Pricing.InYuanPerM > 0 || rt.Entry.Pricing.OutYuanPerM > 0) {
		if cached > tin {
			cached = tin
		}
		miss := tin - cached
		return float64(miss)/1e6*rt.Entry.Pricing.InYuanPerM +
			float64(cached)/1e6*rt.Entry.Pricing.CacheHitYuanPerM +
			float64(tout)/1e6*rt.Entry.Pricing.OutYuanPerM
	}
	return m.costYuan(rt.Provider, rt.Model, tin, tout, cached)
}

// costYuan 按 pricing 表核算单次调用成本（元）
func (m *Manager) costYuan(provider, model string, tin, tout, cached int) float64 {
	mc := m.cfg.Server().Model
	var price *config.LLMPrice
	for i := range mc.Pricing {
		if mc.Pricing[i].Provider == provider && (mc.Pricing[i].Model == model || model == "") {
			price = &mc.Pricing[i]
			break
		}
	}
	if price == nil {
		for i := range mc.Pricing {
			if mc.Pricing[i].Provider == provider {
				price = &mc.Pricing[i]
				break
			}
		}
	}
	if price == nil {
		return 0
	}
	if cached > tin {
		cached = tin
	}
	miss := tin - cached
	return float64(miss)/1e6*price.InYuanPerM +
		float64(cached)/1e6*price.CacheHitYuanPerM +
		float64(tout)/1e6*price.OutYuanPerM
}

// PricingYuan 暴露给路由层的成本查询（admin/运营分析用）
func (m *Manager) PricingYuan(provider, model string, tin, tout, cached int) float64 {
	return m.costYuan(provider, model, tin, tout, cached)
}

/* ---------- 槽位装配（两段式：前缀逐字节稳定 / 动态尾部） ---------- */

// AssembleSplit 槽位 → (前缀, 尾部)。
// 规则（v3.5 缓存纪律）：
//   - L1 片段恒进前缀（静态）；
//   - Section.cache=="prefix" 强制前缀（如 S22 的简历/JD 快照段——场内稳定）；
//   - Section.cache=="tail" 强制尾部；
//   - 缺省自动：未声明变量且正文无 ${ 占位 → 前缀；否则尾部。
func AssembleSplit(sl *config.Slot, cfg *config.Manager, vars map[string]string) (prefix, tail string) {
	var p, t strings.Builder
	writeSection := func(sec *config.Section, into *strings.Builder) {
		for _, ref := range sec.Refs {
			if f := cfg.Fragment(ref); f != nil {
				into.WriteString(f.Body)
				into.WriteString("\n\n")
			}
		}
		body := sec.Body
		for k, v := range vars {
			body = strings.ReplaceAll(body, "${"+k+"}", v)
		}
		into.WriteString(body)
		into.WriteString("\n\n")
	}
	for i := range sl.Sections {
		sec := &sl.Sections[i]
		switch sec.Cache {
		case "prefix":
			writeSection(sec, &p)
		case "tail":
			writeSection(sec, &t)
		default:
			if len(sec.Variables) == 0 && !strings.Contains(sec.Body, "${") {
				writeSection(sec, &p) // 静态段 → 前缀
			} else {
				writeSection(sec, &t) // 动态段 → 尾部
			}
		}
	}
	// L1 片段引用恒为前缀成分（writeSection 内已归位）
	return strings.TrimRight(p.String(), "\n"), strings.TrimRight(t.String(), "\n")
}

// Assemble 槽位 → 最终 prompt（兼容旧口径：前缀+尾部拼接）
func Assemble(sl *config.Slot, cfg *config.Manager, vars map[string]string) string {
	p, t := AssembleSplit(sl, cfg, vars)
	if p == "" {
		return t
	}
	if t == "" {
		return p
	}
	return p + "\n\n" + t
}

/* ---------- JSON 提取 ---------- */

// ExtractJSON 从模型输出中提取 JSON 对象文本（剥围栏/前后噪声）
func ExtractJSON(s string) string {
	s = strings.TrimSpace(s)
	// 剥 ```json ... ``` 围栏
	if i := strings.Index(s, "```json"); i >= 0 {
		s = s[i+len("```json"):]
		if j := strings.Index(s, "```"); j >= 0 {
			s = s[:j]
		}
	} else if i := strings.Index(s, "```"); i >= 0 {
		s = s[i+3:]
		if j := strings.Index(s, "```"); j >= 0 {
			s = s[:j]
		}
	}
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

/* ---------- trace ---------- */

func (m *Manager) logCall(ctx context.Context, accountID, slot string, pver int, provider, model, prefixHash string, tin, tout int, latencyMs int64, cacheMode string, cached int, cost float64, ok bool, errMsg, caller string) {
	traceID := fmt.Sprintf("%s|%s|%s|%d", slot, provider, model, time.Now().UnixMilli())
	biz := BizFrom(ctx)
	ver := int64(0)
	if m.VersionStamp != nil {
		ver = m.VersionStamp()
	}
	callTime := time.Now().UTC().Format(time.RFC3339)
	res, lerr := m.DB.Exec(`INSERT INTO llm_calls(account_id,slot,prompt_version,supplier,tokens_in,tokens_out,latency_ms,cost_usd,ok,trace_id,provider,model,cached_tokens,cache_mode,prefix_hash,cost_yuan,config_version,biz_type,biz_id,caller,created_at,feature,campaign_id,route_id,cost_usd_real)
                VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		accountID, slot, pver, provider, tin, tout, latencyMs, cost, b2i(ok), traceID, provider, model, cached, cacheMode, prefixHash, cost, ver, biz.Type, biz.ID, caller, callTime, biz.Type, biz.ID, traceID, cost)
	if lerr != nil {
		// 落库失败不能静默：否则测试/对账查不到行却看不到原因（v9.15.3 回归修复）
		log.Printf("[llm] llm_calls 落库失败 slot=%s account=%s: %v", slot, accountID, lerr)
	} else {
		if id, e := res.LastInsertId(); e == nil {
			// v9.15.2：事实表（数据→成本）与 llm_calls 同 id；best-effort，不阻塞调用。
			feature := biz.Type
			if feature == "" {
				feature = strings.ToLower(slot)
			}
			ts := time.Now().UTC().Format(time.RFC3339)
			_, _ = m.DB.Exec(`INSERT OR REPLACE INTO fact_llm_call(call_id,account_id,occurred_at,feature,slot,provider,model,tokens_in,tokens_out,cached_tokens,cost_usd,latency_ms,success,campaign_id)
				VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, fmt.Sprintf("llm_%d", id), accountID, ts, feature, slot, provider, model,
				tin, tout, cached, cost, latencyMs, b2i(ok), biz.ID)
			_, _ = m.DB.Exec(`INSERT OR IGNORE INTO fact_event(event_id,occurred_at,account_id,event_name,feature,mode,platform,source,properties_json,schema_version)
				VALUES(?,?,?,'llm_call','llm','','server','server',?,1)`,
				fmt.Sprintf("llm_%d", id), ts, accountID,
				fmt.Sprintf(`{"slot":%q,"provider":%q,"model":%q,"cost_usd":%f}`, slot, provider, model, cost))
		}
	}
	// v3.5.2：trace_id 与动线对齐（动线 id 从 ctx 取；同一条动线可串起修复二发多次调用）
	_ = errMsg // 细节进服务端日志即可；llm_calls.ok=false 已标记
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

/* ---------- v3.5.2 辅助（动线/链路定位） ---------- */

func errStrOf(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func orStr(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func varKeys(vars map[string]string) string {
	if len(vars) == 0 {
		return "（无）"
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

func shortPathOf(p string) string {
	if i := strings.Index(p, "internal/"); i > 0 {
		return p[i:]
	}
	return p
}

func shortFnOf(full string) string {
	if i := strings.LastIndex(full, "/"); i >= 0 {
		return full[i+1:]
	}
	return full
}

// dumpParseFail 解析闸拒绝的原始回复落盘 data/parse-fails/{时间}-{slot}-p{pass}.txt
// （coldstart 两次线上事故教训：被拒回复不留痕=盲调；修复重试成功也留快照）
func (m *Manager) dumpParseFail(slot string, attempt int, raw string) {
	if m.parseFailDir == "" || strings.TrimSpace(raw) == "" {
		return
	}
	_ = os.MkdirAll(m.parseFailDir, 0o755)
	name := fmt.Sprintf("%s-%s-p%d.txt", time.Now().Format("20060102-150405.000"), strings.ToLower(slot), attempt+1)
	_ = os.WriteFile(filepath.Join(m.parseFailDir, name), []byte(raw), 0o644)
	// 滚动保留 200 条（防长跑膨胀）
	if entries, err := os.ReadDir(m.parseFailDir); err == nil && len(entries) > 200 {
		for _, e := range entries[:len(entries)-200] {
			_ = os.Remove(filepath.Join(m.parseFailDir, e.Name()))
		}
	}
}

// CallerSite 返回指定深度调用点描述（供 admin 试发等场景标注入口）
func CallerSite(skip int) string {
	pc, file, line, ok := runtime.Caller(skip + 1)
	if !ok {
		return ""
	}
	fn := ""
	if f := runtime.FuncForPC(pc); f != nil {
		fn = shortFnOf(f.Name()) + " "
	}
	return fn + shortPathOf(file) + ":" + strconv.Itoa(line)
}

/* ---------- v3.5.2 业务级开账（一次业务动作 = 一条动线） ---------- */

// OpenTrace 业务层开账：把动线 Rec 挂进 ctx 返回；后续同 ctx 的 CompleteJSON 自动续挂
// 同一动线（步骤互不路覆）。与自动模式互不冲突：业务开过账的，llm 层只续不收。
func (m *Manager) OpenTrace(ctx context.Context, kind, account, bizID string) (*trace.Rec, context.Context) {
	if m == nil || m.Traces == nil {
		return nil, ctx
	}
	return m.Traces.Ensure(ctx, kind, account, bizID)
}

// envKey 环境变量优先取密钥（生产推荐；server.json 明文密钥仅开发用）
func envKey(envName, fallback string) string {
	if envName != "" {
		if v := os.Getenv(envName); v != "" {
			return v
		}
	}
	return fallback
}

/* ---------- 连通性试发（v3.14.0 FR-D：请求体只含 PM 输入原文，无隐藏 System、无空文本兜底） ---------- */

// ProbeResult 连通性试发结果（admin 试发台「发一句话」用）
type ProbeResult struct {
	EntryID         string  `json:"entry_id"`          // 路由到的模型库条目
	Provider        string  `json:"provider"`          // 供应商
	Model           string  `json:"model"`             // 模型名
	BaseURL         string  `json:"base_url"`          // 实际使用的接入点（条目级或供应商级）
	KeySource       string  `json:"key_source"`        // entry | provider-env | provider | none（密钥来源）
	KeySourceDetail string  `json:"key_source_detail"` // entry:db / env:NAME / provider / provider-env:NAME / none
	Reply           string  `json:"reply"`             // 模型回复原文
	LatencyMs       int64   `json:"latency_ms"`
	TokensIn        int     `json:"tokens_in"`
	TokensOut       int     `json:"tokens_out"`
	CostYuan        float64 `json:"cost_yuan"`
}

// Probe 连通性试发：text 直发当前路由（entry_id 指定条目；缺省=LLM 全局默认；再缺省=报错）。
// 纪律（v3.9.13）：不槽位装配、不修复二发、永不回退——密钥对不对必须看到真实结果。
// 记账走 llm_calls（slot=PROBE，biz=admin）——试发也进账本与红条，口径一致。
func (m *Manager) Probe(ctx context.Context, entryID, text string) (*ProbeResult, error) {
	// v3.14.0 FR-D D3：空文本不再兜底 hello——试发内容为空直接报错（提示词主权归 PM，
	// 所见即所发：系统不代写任何试发内容）。
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("试发内容为空——请输入你想发的内容（系统不提供默认提示词）")
	}
	// 路由解析：指定条目 → 全局默认 llm → 硬报错（无默认模型）
	var rt routeInfo
	if entryID != "" {
		e, ok := m.cfg.EntryByID(entryID)
		if !ok || e.Disabled {
			return nil, fmt.Errorf("llm: 条目 %s 不存在或已禁用", entryID)
		}
		if e.Kind != "llm" {
			return nil, fmt.Errorf("llm: 条目 %s 是 %s 类型（试发需要 llm 条目）", entryID, e.Kind)
		}
		rt = routeFromEntry(e)
	} else if def := m.cfg.Server().Workflow.Defaults["llm"]; def != "" {
		e, ok := m.cfg.EntryByID(def)
		if !ok || e.Disabled {
			return nil, fmt.Errorf("llm: 全局默认条目 %s 不存在或已禁用（后台 → 工作流编排检查）", def)
		}
		rt = routeFromEntry(e)
	} else {
		return nil, errUnconfigured("llm 全局默认", "llm")
	}
	if rt.Model == "" {
		return nil, fmt.Errorf("llm: 条目 %s 未填模型名（后台 → 模型库 → 编辑条目）", rt.EntryID())
	}
	if rt.Temperature == 0 {
		rt.Temperature = 0.3
	}
	if rt.MaxTokens == 0 {
		rt.MaxTokens = 512
	}

	return m.probeRoute(ctx, rt, text)
}

// probeRoute 试发已解析路由（Probe/ProbeDBModel 共用；日志/统计口径一致）。
func (m *Manager) probeRoute(ctx context.Context, rt routeInfo, text string) (*ProbeResult, error) {
	// 密钥来源标注（不回传明文，只报来源——用户能看出「走的是我配的那个 key」）
	res := &ProbeResult{EntryID: rt.EntryID(), Provider: rt.Provider, Model: rt.Model}
	pc := m.providerCfg(rt.Provider)
	switch {
	case rt.Endpoint != nil && rt.Endpoint.APIKey != "":
		res.BaseURL, res.KeySource = rt.Endpoint.BaseURL, "entry"
		res.KeySourceDetail = "entry:db"
	case rt.Endpoint != nil && rt.Endpoint.APIKeyEnv != "" && os.Getenv(rt.Endpoint.APIKeyEnv) != "":
		res.BaseURL, res.KeySource = rt.Endpoint.BaseURL, "entry"
		res.KeySourceDetail = "env:" + rt.Endpoint.APIKeyEnv
	case pc.APIKey != "":
		res.BaseURL, res.KeySource = pc.BaseURL, "provider"
		res.KeySourceDetail = "provider"
	case pc.APIKeyEnv != "" && os.Getenv(pc.APIKeyEnv) != "":
		res.BaseURL, res.KeySource = pc.BaseURL, "provider-env"
		res.KeySourceDetail = "provider-env:" + pc.APIKeyEnv
	default:
		res.BaseURL = orStr(rt.EndpointBase())
		if res.BaseURL == "" {
			res.BaseURL = pc.BaseURL
		}
		res.KeySource = "none"
		res.KeySourceDetail = "none"
	}
	// 条目只配了密钥、接入点走供应商级/环境变量时，回显真正会用的接入点
	// （Azure OpenAI 常见：条目 base_url 空 + AZURE_OPENAI_ENDPOINT 注入）。
	if res.BaseURL == "" {
		res.BaseURL = pc.BaseURL
	}
	if res.BaseURL == "" {
		res.BaseURL = orStr(rt.EndpointBase())
	}

	// v3.14.0 FR-D D2：移除隐藏 System 提示词——请求体只含 PM 输入文本（user 原文直发），
	// 不注入任何未在编辑区明示的内容；空 System ⇒ 网关不构造 system 消息。
	req := Req{
		Slot: "PROBE", Provider: rt.Provider, Model: rt.Model,
		User: text, Prompt: text, Temperature: rt.Temperature,
		MaxTokens: rt.MaxTokens, NoRetry: true,
		ReasoningEffort: rt.ReasoningEffort,
	}
	sup, serr := m.supplierFor(ctx, rt, &req)
	if serr != nil {
		m.logCall(ctx, "admin-probe", "PROBE", 0, rt.Provider, rt.Model, "", 0, 0, 0, "", 0, 0, false, serr.Error(), "admin Probe")
		return res, serr
	}
	resp, cerr := sup.Complete(ctx, req)
	if cerr != nil {
		m.logCall(ctx, "admin-probe", "PROBE", 0, rt.Provider, rt.Model, "", resp.TokensIn, resp.TokensOut, resp.LatencyMs, resp.CacheMode, resp.CachedTokens, 0, false, cerr.Error(), "admin Probe")
		return res, cerr
	}
	res.Reply, res.LatencyMs, res.TokensIn, res.TokensOut = resp.Text, resp.LatencyMs, resp.TokensIn, resp.TokensOut
	res.CostYuan = m.costYuanOf(rt, resp.TokensIn, resp.TokensOut, resp.CachedTokens)
	m.logCall(ctx, "admin-probe", "PROBE", 0, rt.Provider, rt.Model, "", resp.TokensIn, resp.TokensOut, resp.LatencyMs, resp.CacheMode, resp.CachedTokens, res.CostYuan, true, "", "admin Probe")
	return res, nil
}

// ProbeDBModel 用后台 wf_models 条目直接试发（条目内直接填 Key 时热读 DB，不重启）。
func (m *Manager) ProbeDBModel(ctx context.Context, modelID, text string) (*ProbeResult, error) {
	if m.DB == nil {
		return nil, fmt.Errorf("llm: DB 不可用")
	}
	var name, prov, model, base, keyEnv, apiKey string
	var temp float64
	var maxTok int
	err := m.DB.QueryRow(`SELECT name,provider,model,base_url,api_key_env,api_key,temperature,max_tokens
		FROM wf_models WHERE id=? AND enabled=1`, strings.TrimSpace(modelID)).
		Scan(&name, &prov, &model, &base, &keyEnv, &apiKey, &temp, &maxTok)
	if err != nil {
		return nil, fmt.Errorf("模型条目不存在或已禁用: %s", modelID)
	}
	if strings.TrimSpace(base) == "" || strings.TrimSpace(model) == "" {
		return nil, fmt.Errorf("模型条目缺 base_url/model")
	}
	effort := ""
	for _, re := range m.cfg.Server().Registry.Models {
		if re.Provider == prov && re.Model == model {
			effort = re.Params.ReasoningEffort
			break
		}
	}
	ep := config.ModelEndpoint{BaseURL: base, APIKeyEnv: keyEnv, APIKey: apiKey}
	e := config.ModelEntry{ID: "db:" + name, DisplayName: name, Kind: "llm", Provider: prov, Model: model, Endpoint: ep,
		Params: config.ModelParams{Temperature: temp, MaxTokens: maxTok, ReasoningEffort: effort}}
	return m.probeRoute(ctx, routeFromEntry(e), text)
}

// PromptLabResult v3.12.0（FR-A）：管理台提示词优化/评估的元提示词调用结果。
type PromptLabResult struct {
	EntryID   string  `json:"entry_id"`
	Provider  string  `json:"provider"`
	Model     string  `json:"model"`
	Reply     string  `json:"reply"`
	LatencyMs int64   `json:"latency_ms"`
	TokensIn  int     `json:"tokens_in"`
	TokensOut int     `json:"tokens_out"`
	CostYuan  float64 `json:"cost_yuan"`
}

// MetaCall v3.12.0（FR-A）管理台提示词优化/评估的元提示词调用。
// 与 Probe 同款路由纪律：entryID 指定条目 → LLM 全局默认 → 硬报错（无回退）。
// 差异：System/User 完全由调用方给定（元提示词 + 结构化输入 JSON）、maxTokens 可指定
// （优化器要整槽位长文输出，预算远大于连通性试发）。
// 记账 slot=PROMPTLAB、biz 从 ctx 读（调用方 WithBiz admin）——不混入业务每场成本（G6 归因）。
func (m *Manager) MetaCall(ctx context.Context, entryID, system, user string, maxTokens int) (*PromptLabResult, error) {
	var rt routeInfo
	if entryID != "" {
		e, ok := m.cfg.EntryByID(entryID)
		if !ok || e.Disabled {
			return nil, fmt.Errorf("llm: 条目 %s 不存在或已禁用", entryID)
		}
		if e.Kind != "llm" {
			return nil, fmt.Errorf("llm: 条目 %s 是 %s 类型（元提示词调用需要 llm 条目）", entryID, e.Kind)
		}
		rt = routeFromEntry(e)
	} else if def := m.cfg.Server().Workflow.Defaults["llm"]; def != "" {
		e, ok := m.cfg.EntryByID(def)
		if !ok || e.Disabled {
			return nil, fmt.Errorf("llm: 全局默认条目 %s 不存在或已禁用（后台 → 工作流编排检查）", def)
		}
		rt = routeFromEntry(e)
	} else {
		return nil, errUnconfigured("llm 全局默认", "llm")
	}
	if rt.Model == "" {
		return nil, fmt.Errorf("llm: 条目 %s 未填模型名（后台 → 模型库 → 编辑条目）", rt.EntryID())
	}
	if rt.Temperature == 0 {
		rt.Temperature = 0.3
	}
	if maxTokens <= 0 {
		maxTokens = 16384 // 优化器输出=整槽位优化稿全文，预算给足（低于 escalationCap）
	}
	res := &PromptLabResult{EntryID: rt.EntryID(), Provider: rt.Provider, Model: rt.Model}
	req := Req{
		Slot: "PROMPTLAB", Provider: rt.Provider, Model: rt.Model,
		System: system, User: user, Prompt: system + "\n\n" + user,
		Temperature: rt.Temperature, MaxTokens: maxTokens,
		ReasoningEffort: rt.ReasoningEffort,
	}
	sup, serr := m.supplierFor(ctx, rt, &req)
	if serr != nil {
		m.logCall(ctx, "admin-promptlab", "PROMPTLAB", 0, rt.Provider, rt.Model, "", 0, 0, 0, "", 0, 0, false, serr.Error(), "admin PromptLab")
		return res, serr
	}
	resp, cerr := sup.Complete(ctx, req)
	if cerr != nil {
		m.logCall(ctx, "admin-promptlab", "PROMPTLAB", 0, rt.Provider, rt.Model, "", resp.TokensIn, resp.TokensOut, resp.LatencyMs, resp.CacheMode, resp.CachedTokens, 0, false, cerr.Error(), "admin PromptLab")
		return res, cerr
	}
	res.Reply, res.LatencyMs, res.TokensIn, res.TokensOut = resp.Text, resp.LatencyMs, resp.TokensIn, resp.TokensOut
	res.CostYuan = m.costYuanOf(rt, resp.TokensIn, resp.TokensOut, resp.CachedTokens)
	m.logCall(ctx, "admin-promptlab", "PROMPTLAB", 0, rt.Provider, rt.Model, "", resp.TokensIn, resp.TokensOut, resp.LatencyMs, resp.CacheMode, resp.CachedTokens, res.CostYuan, true, "", "admin PromptLab")
	return res, nil
}

// EndpointBase 条目接入点（空=未配）
func (rt routeInfo) EndpointBase() string {
	if rt.Endpoint == nil {
		return ""
	}
	return rt.Endpoint.BaseURL
}
