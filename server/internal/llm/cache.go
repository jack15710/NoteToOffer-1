// cache.go — 上下文缓存管理（v3.5 核心任务）。
//
// 面试重度多轮交互的成本结构（需求原话口径）：
//
//	简历 + JD 是大头、场内固定不变；后续每轮不带就难以控制交互内容，带上成本就高。
//	→ 前缀缓存把"每轮都重发的大头"的计费单价压到输入价的 10%-20%。
//
// 两种模式：
//
//	implicit  隐式：DeepSeek/OpenAI/Qwen 自动按前缀命中，零接口改动，usage 报 cached_tokens；
//	explicit  显式：火山方舟 context/create 登记前缀 → chat/completions 带 context_id 引用，
//	          前缀只发一次，同一场内多轮/多评估轮全部引用；失效自动降级隐式重发。
//
// 工程纪律（纪要 §6.3）：
//  1. 前缀逐字节稳定——时间戳/trace_id/轮次计数绝不进前缀；
//  2. 单次调用不显式建缓存（写入有 25% 溢价），只给"同前缀会重复调用"的场景开；
//  3. cached_tokens 记入 llm_calls，账单对账走运营分析端点。
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

/* ---------- 显式缓存登记表（prefix_hash → cache_id，TTL 内复用） ---------- */

func (m *Manager) arkCacheID(prefixHash string) (string, bool) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	e, ok := m.cacheIDs[prefixHash]
	if !ok || time.Now().After(e.Expires) {
		return "", false
	}
	return e.ID, true
}

func (m *Manager) rememberArkCache(prefixHash, id string) {
	ttl := time.Duration(m.cfg.Server().Model.Cache.ExplicitTTLMinutes) * time.Minute
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	m.cacheIDs[prefixHash] = arkCacheEntry{ID: id, Expires: time.Now().Add(ttl)}
	// 防膨胀：超限清理过期项
	if len(m.cacheIDs) > 1024 {
		for k, e := range m.cacheIDs {
			if time.Now().After(e.Expires) {
				delete(m.cacheIDs, k)
			}
		}
	}
}

// createArkCache POST {base}/context/create：前缀（system 消息）登记为可引用缓存。
// 失败静默返回错误（调用方降级隐式——显式缓存是优化不是依赖）。
func (m *Manager) createArkCache(ctx context.Context, c *OAIClient, req Req) (string, error) {
	pc := m.providerCfg("ark")
	key := envKey(pc.APIKeyEnv, pc.APIKey)
	if key == "" || pc.BaseURL == "" {
		return "", fmt.Errorf("llm ark: 显式缓存需要密钥与 base_url")
	}
	ttl := m.cfg.Server().Model.Cache.ExplicitTTLMinutes
	if ttl <= 0 {
		ttl = 30
	}
	payload := map[string]any{
		"model":    req.Model,
		"messages": []chatMessage{{Role: "system", Content: req.System}},
		"ttl":      ttl * 60, // 秒
	}
	raw, _ := json.Marshal(payload)
	url := trimSuffix(pc.BaseURL) + "/context/create"
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Authorization", "Bearer "+key)
	// context/create 是登记类管理调用（非生成）：固定 60s 足够；
	// v3.9.14 起生成调用的超时=流断 60s 空闲超时，与本处无关。
	hc := &http.Client{Timeout: 60 * time.Second}
	resp, err := hc.Do(hreq)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("llm ark context/create http %d: %.200s", resp.StatusCode, string(body))
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.ID == "" {
		return "", fmt.Errorf("llm ark context/create 响应缺 id")
	}
	return out.ID, nil
}

func trimSuffix(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}

/* ---------- 供应商能力矩阵（运营分析/管理页展示用；口径见纪要 §6.2） ---------- */

// ProviderCapabilities 供应商缓存能力静态描述（真实命中数以 llm_calls 计量为准）
type ProviderCapability struct {
	Provider   string `json:"provider"`
	Name       string `json:"name"`
	Cache      string `json:"cache"`       // implicit | explicit | implicit+explicit | none
	CacheNote  string `json:"cache_note"`  // 命中价口径备注
	Protocol   string `json:"protocol"`    // openai-compat
	StatusNote string `json:"status_note"` // 接入状态备注
}

// Capabilities 供应商能力清单（管理页/运营端点下发展示）
var Capabilities = []ProviderCapability{
	{Provider: "ark", Name: "火山方舟（豆包/DeepSeek/GLM/Kimi 托管）", Cache: "implicit+explicit",
		CacheNote: "价目表自带缓存命中列（1/5~1/50 不等）；显式缓存存储费另计",
		Protocol:  "openai-compat", StatusNote: "已接入：context/create 显式 + usage 记账"},
	{Provider: "zhipu", Name: "智谱开放平台（GLM）", Cache: "implicit",
		CacheNote: "平台侧上下文缓存以官方最新文档计费口径为准（纪要 §6.2 待复核项）",
		Protocol:  "openai-compat", StatusNote: "已接入：/api/paas/v4 同协议；命中数以 usage 为准"},
	{Provider: "dashscope", Name: "阿里百炼（Qwen）", Cache: "implicit+explicit",
		CacheNote: "隐式命中 20%、显式命中 10%（创建 125%）；隐式自动开启不可关",
		Protocol:  "openai-compat", StatusNote: "已接入：compatible-mode/v1；隐式自动命中记账"},
	{Provider: "deepseek", Name: "DeepSeek 官方", Cache: "implicit",
		CacheNote: "硬盘缓存自动命中，命中价约输入价 1/10，分时计价",
		Protocol:  "openai-compat", StatusNote: "已接入：prompt_cache_hit_tokens 记账"},
	// v3.14.0 FR-C C4：OpenAI 官方入列（GPT-6 Astra / GPT-5.6 Sol/Terra/Luna 四条出厂条目）
	{Provider: "openai", Name: "OpenAI 官方（GPT 系列）", Cache: "implicit",
		CacheNote: "Prompt Caching 自动命中（≥1024 tok 前缀）；缓存输入 10% 价；stream_options.include_usage 记账",
		Protocol:  "openai-compat", StatusNote: "已接入：api.openai.com/v1；密钥 env=OPENAI_API_KEY 或条目级"},
	// v7.1：Azure OpenAI（ACA 灰度可选；同一 OpenAI 兼容协议，差异=部署路径 + api-key 头）
	{Provider: "azure_openai", Name: "Azure OpenAI（部署名路由）", Cache: "implicit",
		CacheNote: "Prompt Caching 按 Azure 区域/部署定价；usage.cached_tokens 同口径记账",
		Protocol:  "openai-compat", StatusNote: "已接入：/openai/deployments/<deployment>/chat/completions；api-key 头；endpoint env=AZURE_OPENAI_ENDPOINT"},
}
