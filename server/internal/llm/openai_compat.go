// openai_compat.go — OpenAI 兼容 chat/completions 客户端（v3.5.1 生产纪律版）。
//
// 四家国产供应商同协议接入（需求原文：国内的几家主要大模型火山、智谱、阿里、deepseek 都要写成完整模块）：
//   - ark       火山方舟   https://ark.cn-beijing.volces.com/api/v3   （豆包/DeepSeek/GLM/Kimi 全家托管）
//   - zhipu     智谱开放平台 https://open.bigmodel.cn/api/paas/v4      （GLM 系列）
//   - dashscope 阿里百炼   https://dashscope.aliyuncs.com/compatible-mode/v1 （Qwen 系列；隐式缓存自动开不可关）
//   - deepseek  DeepSeek   https://api.deepseek.com/v1                 （硬盘缓存自动命中，命中价约 1/10）
//
// v3.9.14 移植主控生产纪律（主控已在真实供应商上长期使用）：
//  1. 退避重试——网络错误/429/5xx 按 model.backoff_seconds（默认 [20,45,60]）重试；
//  2. SSE 流式无条件默认（无开关、无例外）——一律 stream:true 逐块消费（长 JSON 产线不再被中间层掐断）；
//     网关不理 stream 回 buffered JSON（200）→ 透明按非流式解析；不降级重发（失败就是失败）；
//  3. 超时=空闲超时（无总超时，v3.9.14）：只要流还在吐数据（哪怕心跳注释行）就永不超时；
//     响应头 60s 不来（Transport.ResponseHeaderTimeout）或流断 60s 无任何字节
//     （idleWatchdogReader 空闲看门狗逐读续命）才报超时——timeout_seconds / stream_enabled 配置项随之废除；
//  4. 截断检测——finish_reason=length 一律报 TruncatedError（半截 JSON 静默下传是"十分钟黑洞"源头），
//     Manager 侧预算自愈（翻倍重试，槽位粘性记忆）；
//  5. 调用留证——body/res 成对落盘 data/llm_logs/（curl 可复现；KEY 只出现脱敏掩码）。
//
// 缓存记账归一化：各家 usage 字段差异在此抹平——
//
//	prompt_tokens_details.cached_tokens（OpenAI/Ark/DashScope 系）| prompt_cache_hit_tokens（DeepSeek 系）。
//
// 密钥：env 优先（api_key_env），server.json 明文兜底（后台可热配，但生产推荐环境变量）。
package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/trace"
)

/* ---------- 请求/响应结构 ---------- */

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type jsonMode struct {
	Type string `json:"type"`
}

type chatRequest struct {
	Model          string         `json:"model"`
	ResponseFormat *jsonMode      `json:"response_format,omitempty"`
	Messages       []chatMessage  `json:"messages"`
	Temperature    float64        `json:"temperature"`
	MaxTokens      int            `json:"max_tokens,omitempty"`
	CacheID        string         `json:"context_id,omitempty"` // 火山方舟显式缓存引用（仅 ark 发送）
	Stream         bool           `json:"stream,omitempty"`
	StreamOptions  *streamOptions `json:"stream_options,omitempty"`
	// ReasoningEffort 思考力度（v3.9.12：GLM-5.2+ 顶层参数 reasoning_effort，GLM-5.3 系列
	// 默认 max 深度思考会吃光大预算任务的 tokens；空值 omitempty 不发——兼容 4.6 等旧模型）
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}

// usageEnvelope 各家 usage 的并集（多余字段解码时自然丢弃）
type usageEnvelope struct {
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		// OpenAI / Ark / DashScope 风格
		PromptTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
		// DeepSeek 风格
		PromptCacheHitTokens  *int `json:"prompt_cache_hit_tokens"`
		PromptCacheMissTokens *int `json:"prompt_cache_miss_tokens"`
	} `json:"usage"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Code    any    `json:"code"`
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error,omitempty"`
}

// TruncatedError 输出触及 max_tokens 上限被截断（主控 alpha10 纪律：一律显式报，
// 半截 JSON 静默进解析是"输出 2000 多字就不动了"十分钟黑洞的源头）。
// 思考模型的 reasoning 段也计入输出 token——max_tokens 是"思考+正文"总预算。
type TruncatedError struct {
	Have    int    // 正文已输出字数
	Max     int    // 本次请求的 max_tokens
	Partial string // 已输出的半截内容（留证）
}

func (e *TruncatedError) Error() string {
	return fmt.Sprintf("输出被截断：正文已出 %d 字，触及 max_tokens=%d 上限（思考模型的思考也计入输出 token；预算自愈将翻倍重试，可在后台调大 model.max_output_tokens）", e.Have, e.Max)
}

/* ---------- 客户端 ---------- */

// OAIClient OpenAI 兼容客户端标识（协议收发在 Manager.completeVia——配置热感知需读 Manager）
type OAIClient struct {
	provider string
}

// Name 供应商标识
func (c *OAIClient) Name() string { return c.provider }

// managerClient Manager 背书的供应商适配器（Supplier 接口落地）
// v3.9.11：ep=条目级接入参数（nil=用供应商级配置）；条目级优先于供应商级。
type managerClient struct {
	m        *Manager
	provider string
	ep       *config.ModelEndpoint
}

func (mc *managerClient) Name() string { return mc.provider }

func (mc *managerClient) Complete(ctx context.Context, req Req) (Resp, error) {
	resp, err := mc.m.completeVia(ctx, mc.provider, mc.ep, req)
	if errors.Is(err, errArkCacheMiss) {
		// 显式缓存失效 → 抹去 cache_id 降级隐式重发（不阻塞业务）
		req.CacheID = ""
		return mc.m.completeVia(ctx, mc.provider, mc.ep, req)
	}
	return resp, err
}

/* ---------- Manager 侧的协议收发（配置热感知） ---------- */

// providerCfg 当前供应商配置（热感知）。
// Azure OpenAI 额外做环境变量兜底（AZURE_OPENAI_ENDPOINT 等）：ACA 部署只需注入环境变量，
// 不必把接入点/密钥写进 server.json；后台显式配置仍优先。
func (m *Manager) providerCfg(provider string) config.LLMProvider {
	pc := m.cfg.Server().Model.Providers[provider]
	if isAzureOpenAI(provider) {
		return m.azureProviderCfg(pc)
	}
	return pc
}

/* ---------- v3.9.14 流式空闲超时（无总超时纪律） ---------- */

// streamIdleTimeout 流式空闲超时窗口（用户纪律：连续 60s 无任何字节 → 空闲超时；
// 只要还在返回数据就永不超时，不设总超时）。这是我们自己实现的看门狗口径（idleWatchdogReader
// 每读到字节就续命），与供应商无关。
// var 而非 const——包内测试注入毫秒级窗口用。
var streamIdleTimeout = 60 * time.Second

// newLLMTransport LLM 专用传输层：ResponseHeaderTimeout=空闲窗口——请求写出后连续 60s
// 连响应头都没来即超时（h1/h2 同语义；TCP 连接/TLS 握手沿用缺省拨号超时）。
func newLLMTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = streamIdleTimeout
	// v9.15.2：IPv6 路由抖动会导致流读取 "no route to host"（真实测试实测）。
	// LLM 出站统一走 IPv4（本机 IPv4 到供应商稳定），并保留拨号/握手超时。
	dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp4", addr)
	}
	return t
}

// idleWatchdogReader 流式空闲看门狗：只要有字节到达就刷新活跃时间（数据块或 SSE
// 心跳注释行都算）——流在吐数据就永不超时；连续 idle 无任何字节 → 主动 Close 响应体，
// 让阻塞中的 Read 立即失败（TimedOut 置位，调用方按空闲超时报错——不依赖错误文本判别）。
// 背景：Go 1.23 的 HTTP/1.1 客户端响应体不实现 SetReadDeadline，无法用连接截止实现，
// 只能自建看门狗（h2 响应体同样不暴露读截止）。
type idleWatchdogReader struct {
	inner    io.Reader
	closeFn  func() // 掐断响应体（幂等）
	idle     time.Duration
	mu       sync.Mutex
	last     time.Time // 最后一次收到字节的时刻
	timedOut atomic.Bool
	stopCh   chan struct{}
	stopOnce sync.Once
}

func newIdleWatchdog(resp *http.Response, idle time.Duration) *idleWatchdogReader {
	r := &idleWatchdogReader{
		inner:   resp.Body,
		closeFn: func() { _ = resp.Body.Close() },
		idle:    idle,
		last:    time.Now(),
		stopCh:  make(chan struct{}),
	}
	go r.watch()
	return r
}

// watch 看门狗主循环：检查粒度=窗口/4（下限 20ms；生产 60s→15s 粒度）
func (r *idleWatchdogReader) watch() {
	gran := r.idle / 4
	if gran < 20*time.Millisecond {
		gran = 20 * time.Millisecond
	}
	t := time.NewTicker(gran)
	defer t.Stop()
	for {
		select {
		case <-r.stopCh:
			return
		case <-t.C:
			r.mu.Lock()
			idleFor := time.Since(r.last)
			r.mu.Unlock()
			if idleFor >= r.idle {
				r.timedOut.Store(true)
				r.closeFn() // 断开连接：阻塞中的 Read 立即失败
				return
			}
		}
	}
}

func (r *idleWatchdogReader) Read(p []byte) (int, error) {
	n, err := r.inner.Read(p)
	if n > 0 {
		r.mu.Lock()
		r.last = time.Now()
		r.mu.Unlock()
	}
	return n, err
}

// Stop 停看门狗（幂等；读完响应体后必须调用，防止 goroutine 泄漏）
func (r *idleWatchdogReader) Stop() { r.stopOnce.Do(func() { close(r.stopCh) }) }

// TimedOut 是否因断流空闲超时被看门狗掐断
func (r *idleWatchdogReader) TimedOut() bool { return r.timedOut.Load() }

// isIdleDeadline 是否流断空闲超时（响应头等待到点 / 传输层读截止到点；正文断流由 TimedOut 判别）
func isIdleDeadline(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "i/o timeout") || strings.Contains(s, "awaiting response headers")
}

// idleWindowLabel 空闲窗口文案：整秒用「60s」这种写法（避免 1m0s），其它（测试注入的毫秒窗口）用 duration.String。
func idleWindowLabel(d time.Duration) string {
	if d > 0 && d%time.Second == 0 {
		return fmt.Sprintf("%ds", int64(d/time.Second))
	}
	return d.String()
}

// errIdleTimeout 流断空闲超时统一报错口径（用户纪律：连续 60s 无任何字节才报超时；
// 只要还在返回数据就永不超时——不依赖供应商，也不设总超时）。
func errIdleTimeout(provider string) error {
	window := idleWindowLabel(streamIdleTimeout)
	return fmt.Errorf("llm %s 流式空闲超时：连续 %s 无任何数据到达（只要流式接口还在返回数据就绝不超时；断流超过 %s 才报超时）", provider, window, window)
}

// supportsUsageInStream 网关是否接受 stream_options.include_usage（实测口径）：
// ark/dashscope/deepseek/openai/azure_openai 支持；zhipu 保守不发（usage 若随尾块自然到达则照收）
// v3.14.0 FR-C：openai 官方支持（Prompt Caching 场景下 usage 随尾块到达，记账需要）
// v7.1：Azure OpenAI 的 2024-10-21 API 同源支持 stream_options（流式记账不丢）
func supportsUsageInStream(provider string) bool {
	switch provider {
	case "ark", "dashscope", "deepseek", "openai", AzureOpenAIProvider:
		return true
	}
	return false
}

// resolveEndpoint 接入点与密钥解析（v3.9.11：条目级优先，供应商级 legacy 兜底）。
// 返回合并后的 base_url 与密钥；接入点/密钥任一缺失直接报错（密钥是硬门槛——没有就是没接）。
func (m *Manager) resolveEndpoint(provider string, ep *config.ModelEndpoint) (baseURL, key string, err error) {
	pc := m.providerCfg(provider)
	baseURL = strings.TrimRight(pc.BaseURL, "/")
	key = envKey(pc.APIKeyEnv, pc.APIKey)
	if ep != nil {
		if b := strings.TrimRight(ep.BaseURL, "/"); b != "" {
			baseURL = b
		}
		if k := envKey(ep.APIKeyEnv, ep.APIKey); k != "" {
			key = k
		}
	}
	if baseURL == "" {
		return "", "", fmt.Errorf("llm: 供应商 %s 未配置接入点（编辑模型条目填「接入点 + API Key」）", provider)
	}
	if key == "" {
		// Azure：条目可能只填 base_url，密钥走供应商级/环境变量——错误文案要指到真正该导出的变量名。
		if isAzureOpenAI(provider) {
			env := pc.APIKeyEnv
			if ep != nil && ep.APIKeyEnv != "" {
				env = ep.APIKeyEnv
			}
			if env == "" {
				env = envAzureOpenAIAPIKey
			}
			if config.ValidEnvName(env) {
				return "", "", fmt.Errorf("llm azure_openai: 缺少密钥（设置环境变量 %s，或在模型条目/供应商配置填 API Key）", env)
			}
		}
		return "", "", missingKeyErr(provider, ep)
	}
	return baseURL, key, nil
}

// missingKeyErr 缺密钥错误（v9.15.3：只有合法环境变量名才回显）。
// 真实事故：用户把 API Key 粘到「环境变量」栏 → 旧文案把 Key 原样写进 UI/SSE/日志。
func missingKeyErr(provider string, ep *config.ModelEndpoint) error {
	if ep != nil && ep.APIKeyEnv != "" {
		if !config.ValidEnvName(ep.APIKeyEnv) {
			return fmt.Errorf("llm: 供应商 %s 缺少密钥（模型条目的「环境变量」填的不是变量名——请把 Key 填到「API Key」，或填 ZHIPU_API_KEY 这样的变量名；出于安全不回显你填的值）", provider)
		}
		return fmt.Errorf("llm: 供应商 %s 缺少密钥（环境变量 %s 未设置——在条目里直接填 API Key，或导出该环境变量后重试）", provider, ep.APIKeyEnv)
	}
	return fmt.Errorf("llm: 供应商 %s 缺少密钥（编辑模型条目填 API Key）", provider)
}

// completeVia Manager 统一收发：四家供应商同一 OpenAI 兼容协议。
// 纪律：只在开流前（状态码/网络错）退避重试；已开始吐字后中断直接报错（修复二发会整体重跑）。
// v3.9.11：接入点/密钥按条目级优先解析（同一供应商多 key：不同条目各走各的）。
func (m *Manager) completeVia(ctx context.Context, provider string, ep *config.ModelEndpoint, req Req) (Resp, error) {
	pc := m.providerCfg(provider)
	baseURL, key, kerr := m.resolveEndpoint(provider, ep)
	if kerr != nil {
		return Resp{}, kerr
	}
	var msgs []chatMessage
	if req.CacheID != "" {
		// 火山显式缓存：前缀已存缓存侧（context/create），此处只发动态尾部
		msgs = []chatMessage{{Role: "user", Content: req.User}}
	} else {
		msgs = make([]chatMessage, 0, 2)
		if req.System != "" {
			msgs = append(msgs, chatMessage{Role: "system", Content: req.System})
		}
		msgs = append(msgs, chatMessage{Role: "user", Content: req.User})
	}

	if strings.Contains(strings.ToLower(baseURL), "anthropic") || provider == "anthropic" {
		return m.anthropicChat(ctx, req.Model, msgs, req.Temperature, req.MaxTokens, baseURL, key)
	}

	// Azure OpenAI：model 字段=部署名，路径/鉴权头与 OpenAI 兼容协议不同；
	// 其余（流式消费/usage/截断/退避/留证）完全复用下方同一套收发。
	modelName := req.Model
	url := baseURL + "/chat/completions"
	authHeader, authValue, authShown := "Authorization", "Bearer "+key, "Bearer "+MaskKey(key)
	if isAzureOpenAI(provider) {
		modelName = azureDeployment(req.Model)
		azureURL, uerr := azureChatURL(baseURL, modelName, azureAPIVersion(pc))
		if uerr != nil {
			return Resp{}, uerr
		}
		url = azureURL
		// Azure OpenAI 走 api-key 头（官方不支持 Bearer；Bearer 会被 401）
		authHeader, authValue, authShown = "api-key", key, azureAuthShown(key)
	}
	// v3.9.14：流式无条件默认——无开关、无例外（显式缓存引用同样走流式）。
	backoff := m.backoff()

	var lastErr error
	for attempt := 0; ; attempt++ {
		body := chatRequest{
			Model:           modelName,
			Messages:        msgs,
			Temperature:     req.Temperature,
			MaxTokens:       req.MaxTokens,
			CacheID:         req.CacheID,
			ReasoningEffort: req.ReasoningEffort,
		}
		if req.JSONMode {
			body.ResponseFormat = &jsonMode{Type: "json_object"}
		}
		body.Stream = true // 无条件流式（v3.9.14：默认即流式，无开关）
		if supportsUsageInStream(provider) {
			body.StreamOptions = &streamOptions{IncludeUsage: true}
		}
		raw, _ := json.Marshal(body)
		// v3.5.2 数据链路：本行发起 HTTP 传输（code_ref 自动捕获本行号——“哪一行传输/调大模型”）
		spH := trace.SpanFrom(ctx).Child(fmt.Sprintf("http_a%d", attempt), "HTTP 传输（POST chat/completions）")
		spH.In(fmt.Sprintf("%s · stream=true · max_tokens=%d · cache_id=%s", url, req.MaxTokens, orStr(req.CacheID)))
		bodyFile := m.log.LogRequest(req.Slot, attempt, modelName, raw) // 发出前先落盘（hang 住也有据可查）

		// v3.9.14 无总超时：仅可取消（父 ctx 取消 → 中止）。空闲超时由传输层（响应头
		// ResponseHeaderTimeout）+ idleWatchdogReader（响应体空闲看门狗逐读续命）把关——
		// 流在吐数据就永不超时，断流 60s 才报。
		callCtx, cancel := context.WithCancel(ctx)
		hreq, err := http.NewRequestWithContext(callCtx, http.MethodPost, url, bytes.NewReader(raw))
		if err != nil {
			spH.Fail2(err.Error()).End()
			cancel()
			return Resp{}, err
		}
		hreq.Header.Set("Content-Type", "application/json")
		hreq.Header.Set(authHeader, authValue)
		hreq.Header.Set("User-Agent", "pivotpath-server/3.9")
		hreq.Header.Set("Accept", "text/event-stream")
		for k, v := range pc.ExtraHeaders {
			hreq.Header.Set(k, v)
		}

		started := time.Now()
		resp, err := m.hc.Do(hreq)
		if err != nil {
			cancel()
			if isIdleDeadline(err) {
				lastErr = errIdleTimeout(provider) // 60s 连响应头都没来（首字节空闲超时）
			} else {
				lastErr = fmt.Errorf("llm %s 请求失败: %w", provider, err)
			}
			spH.Fail2(lastErr.Error())
			m.log.LogResult(CallResult{Kind: req.Slot, Model: req.Model, Attempt: attempt, Stream: true,
				StartedAt: started.Format(time.RFC3339), DurationMS: time.Since(started).Milliseconds(),
				URL: url, Error: lastErr.Error(), MaxTokens: req.MaxTokens,
				AuthShown: authShown}, bodyFile)
			if attempt >= len(backoff) || req.NoRetry {
				spH.End()
				return Resp{}, lastErr
			}
			// r61 修复：backoff 已经是 []time.Duration（m.backoff() 里乘过 Second），
			// 这里再乘一次 time.Second 会让 20s 变成 2e19ns，溢出 int64 后变成「近乎永久」的睡眠，
			// 于是任何网络错误/429/5xx 都不会真正重试（digest 会永远停在 queued 且不退款）。
			spH.Meta("decision", fmt.Sprintf("网络错误 → 退避 %s 后重试（第 %d/%d 次）", backoff[attempt], attempt+1, len(backoff)))
			spH.End()
			if !sleepCtx(ctx, backoff[attempt]) {
				return Resp{}, ctx.Err()
			}
			continue
		}

		// 开流失败（非 200）：429/5xx 退避重试；其余 4xx 直接报错。
		// v3.9.14：网关拒收 stream（400 提到 stream）不再降级重发——失败就是失败
		// （四家国产网关均支持流式；不支持流式的接入点应换掉，而不是悄悄退回非流式）。
		if resp.StatusCode != http.StatusOK {
			data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			cancel()
			if req.CacheID != "" && isArkCacheMiss(data) {
				spH.Fail2("显式缓存引用失效 → 降级隐式重发").End()
				return Resp{}, errArkCacheMiss
			}
			lastErr = fmt.Errorf("llm %s 网关 %d: %.300s", provider, resp.StatusCode, string(data))
			spH.Fail2(lastErr.Error())
			m.log.LogResult(CallResult{Kind: req.Slot, Model: req.Model, Attempt: attempt, Stream: true,
				StartedAt: started.Format(time.RFC3339), DurationMS: time.Since(started).Milliseconds(),
				URL: url, HTTPStatus: resp.StatusCode, Error: lastErr.Error(), MaxTokens: req.MaxTokens,
				AuthShown: authShown}, bodyFile)
			if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500) && attempt < len(backoff) && !req.NoRetry {
				spH.Meta("decision", fmt.Sprintf("HTTP %d → 退避 %s 后重试（第 %d/%d 次）", resp.StatusCode, backoff[attempt], attempt+1, len(backoff)))
				spH.End()
				if !sleepCtx(ctx, backoff[attempt]) {
					return Resp{}, ctx.Err()
				}
				continue
			}
			spH.End()
			return Resp{}, lastErr
		}

		// 200：SSE 流式 or buffered（网关不理 stream:true 时回普通 JSON——透明解析）
		ct := resp.Header.Get("Content-Type")
		// 空闲看门狗：断流超过窗口才掐断；有字节（含心跳注释行）永不超时
		idleBody := newIdleWatchdog(resp, streamIdleTimeout)
		var out Resp
		var serr error
		var finish string
		var stats streamStats // v3.5.2：提升作用域（attempt 收口记录 SSE 块数）
		if strings.Contains(ct, "text/event-stream") {
			var usage *usageInfo
			out.Text, stats, usage, serr = consumeSSE(callCtx, idleBody)
			idleBody.Stop() // 读完停看门狗（防 goroutine 泄漏；幂等）
			finish = stats.Finish
			out.LatencyMs = time.Since(started).Milliseconds()
			if usage != nil {
				out.TokensIn, out.TokensOut = usage.PromptTokens, usage.CompletionTokens
				out.CachedTokens = usage.CachedTokens
			} else {
				// 流式多数网关不给 usage：字数粗估记账（4 字符≈1 token；trace 可观测口径）
				out.TokensIn = (len(req.System) + len(req.User)) / 4
				out.TokensOut = runeLen(out.Text) / 4
			}
			out.FinishReason = finish
			m.log.LogResult(CallResult{Kind: req.Slot, Model: req.Model, Attempt: attempt, Stream: true,
				StartedAt: started.Format(time.RFC3339), DurationMS: out.LatencyMs,
				URL: url, HTTPStatus: resp.StatusCode, FinishReason: finish,
				MaxTokensDowngraded: req.MaxTokensDowngraded,
				ContentChars:        runeLen(out.Text), SSEChunks: stats.Chunks,
				TokensIn: out.TokensIn, TokensOut: out.TokensOut, CachedTokens: out.CachedTokens,
				Error: errStr(serr), MaxTokens: req.MaxTokens, AuthShown: authShown,
				Content: out.Text}, bodyFile)
		} else {
			rawResp, rerr := io.ReadAll(io.LimitReader(idleBody, 8<<20))
			idleBody.Stop() // 读完停看门狗（防 goroutine 泄漏；幂等）
			resp.Body.Close()
			if rerr != nil {
				msg := fmt.Errorf("llm %s 响应读取失败: %w", provider, rerr)
				if idleBody.TimedOut() || isIdleDeadline(rerr) {
					msg = errIdleTimeout(provider) // buffered 响应断流 60s 无字节
				}
				spH.Fail2(msg.Error()).End()
				cancel()
				return Resp{}, msg
			}
			out.LatencyMs = time.Since(started).Milliseconds()
			var env usageEnvelope
			if jerr := json.Unmarshal(rawResp, &env); jerr != nil {
				spH.Fail2("响应解析失败: " + jerr.Error()).End()
				cancel()
				return Resp{}, fmt.Errorf("llm %s 响应解析失败: %w", provider, jerr)
			}
			if env.Error != nil {
				spH.Fail2(fmt.Sprintf("业务错误 %v: %s", env.Error.Code, env.Error.Message)).End()
				cancel()
				return Resp{}, fmt.Errorf("llm %s 业务错误 %v: %s", provider, env.Error.Code, env.Error.Message)
			}
			if len(env.Choices) == 0 {
				spH.Fail2("响应无 choices").End()
				cancel()
				return Resp{}, fmt.Errorf("llm %s 响应无 choices", provider)
			}
			out.Text = env.Choices[0].Message.Content
			CharsFrom(ctx).Add(int64(len(out.Text))) // v3.11.0 FR-B：非流式网关一次性计全量（粗粒度但同口径）
			finish = env.Choices[0].FinishReason
			out.FinishReason = finish
			out.TokensIn = env.Usage.PromptTokens
			out.TokensOut = env.Usage.CompletionTokens
			if env.Usage.PromptTokensDetails != nil && env.Usage.PromptTokensDetails.CachedTokens > 0 {
				out.CachedTokens = env.Usage.PromptTokensDetails.CachedTokens
			} else if env.Usage.PromptCacheHitTokens != nil && *env.Usage.PromptCacheHitTokens > 0 {
				out.CachedTokens = *env.Usage.PromptCacheHitTokens
			}
			m.log.LogResult(CallResult{Kind: req.Slot, Model: req.Model, Attempt: attempt, Stream: false,
				StartedAt: started.Format(time.RFC3339), DurationMS: out.LatencyMs,
				URL: url, HTTPStatus: resp.StatusCode, FinishReason: finish,
				MaxTokensDowngraded: req.MaxTokensDowngraded,
				ContentChars:        runeLen(out.Text), TokensIn: out.TokensIn, TokensOut: out.TokensOut,
				CachedTokens: out.CachedTokens, Error: errStr(serr), MaxTokens: req.MaxTokens,
				AuthShown: authShown, Content: out.Text}, bodyFile)
		}
		resp.Body.Close()
		cancel()

		// v3.5.2：本 attempt 收口（200 成功口径：token 用量/耗时/finish）
		spH.Meta("http_status", "200").Meta("finish_reason", orStr(finish))
		spH.Out(fmt.Sprintf("输入 %d / 输出 %d tok（cached %d）· %d ms · SSE 块数 %d", out.TokensIn, out.TokensOut, out.CachedTokens, out.LatencyMs, stats.Chunks))
		spH.End()

		// 缓存命中归一化（mode 标注：隐式 usage 报数 / 显式 context_id 引用）
		if out.CachedTokens > 0 {
			out.CacheMode = "implicit"
		} else if req.CacheID != "" {
			out.CacheMode = "explicit"
		}

		if serr != nil {
			if idleBody.TimedOut() || isIdleDeadline(serr) {
				return Resp{}, errIdleTimeout(provider) // 断流 60s 无数据（有数据就永不超时）
			}
			return Resp{}, fmt.Errorf("llm %s 流中断: %w", provider, serr)
		}
		// 截断一律报（含内容非空——半截 JSON 静默下传是解析黑洞源头；Manager 侧预算自愈翻倍重试）
		if finish == "length" {
			return Resp{}, &TruncatedError{Have: runeLen(out.Text), Max: req.MaxTokens, Partial: out.Text}
		}
		if strings.TrimSpace(out.Text) == "" {
			return Resp{}, fmt.Errorf("llm %s 返回空内容（finish=%s）", provider, finish)
		}
		return out, nil
	}
}

/* ---------- SSE 流式消费（移植主控 consumeSSE + usage 尾块捕获） ---------- */

type streamStats struct {
	Finish string // finish_reason（length = 截断铁证）
	Chunks int    // SSE 块数
}

type usageInfo struct {
	PromptTokens     int
	CompletionTokens int
	CachedTokens     int
}

// consumeSSE 逐行吃 SSE 流：data: {json} 累积 delta.content；
// 尾块 usage（choices 为空、usage 有值）照收——流式成本记账靠它；
// [DONE] 收尾；注释行（心跳）跳过；单块坏行不殃整流。
func consumeSSE(ctx context.Context, body io.Reader) (string, streamStats, *usageInfo, error) {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var content strings.Builder
	var stats streamStats
	var usage *usageInfo
	for sc.Scan() {
		if ctx.Err() != nil {
			return "", stats, usage, ctx.Err()
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			break
		}
		stats.Chunks++
		var chunk struct {
			Error *struct {
				Message string `json:"message"`
				Code    any    `json:"code"`
			} `json:"error"`
			Usage *struct {
				PromptTokens        int `json:"prompt_tokens"`
				CompletionTokens    int `json:"completion_tokens"`
				PromptTokensDetails *struct {
					CachedTokens int `json:"cached_tokens"`
				} `json:"prompt_tokens_details"`
				PromptCacheHitTokens *int `json:"prompt_cache_hit_tokens"`
			} `json:"usage"`
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content string `json:"content"`
				} `json:"delta"`
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			continue // 单块坏行不殃整流
		}
		if chunk.Error != nil {
			msg := chunk.Error.Message
			if msg == "" {
				msg = fmt.Sprintf("%v", chunk.Error.Code)
			}
			return "", stats, usage, fmt.Errorf("LLM 流中报错: %s", msg)
		}
		if chunk.Usage != nil && chunk.Usage.PromptTokens > 0 {
			cached := 0
			if chunk.Usage.PromptTokensDetails != nil {
				cached = chunk.Usage.PromptTokensDetails.CachedTokens
			} else if chunk.Usage.PromptCacheHitTokens != nil {
				cached = *chunk.Usage.PromptCacheHitTokens
			}
			usage = &usageInfo{PromptTokens: chunk.Usage.PromptTokens, CompletionTokens: chunk.Usage.CompletionTokens, CachedTokens: cached}
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		ch := chunk.Choices[0]
		if ch.FinishReason != "" {
			stats.Finish = ch.FinishReason
		}
		if ch.Delta.Content != "" {
			content.WriteString(ch.Delta.Content)
			emitStream(ctx, ch.Delta.Content)
			CharsFrom(ctx).Add(int64(len(ch.Delta.Content))) // v3.11.0 FR-B：流式字符计数（未挂载时零开销）
		}
		if ch.Message.Content != "" { // 个别网关最后一块用 message 而非 delta
			content.WriteString(ch.Message.Content)
			CharsFrom(ctx).Add(int64(len(ch.Message.Content)))
		}
	}
	if err := sc.Err(); err != nil {
		return "", stats, usage, fmt.Errorf("流读取中断: %w", err)
	}
	return strings.TrimSpace(content.String()), stats, usage, nil
}

func errStr(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func runeLen(s string) int { return len([]rune(s)) }

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func isArkCacheMiss(body []byte) bool {
	s := string(body)
	return bytes.Contains(body, []byte("InvalidParameter")) ||
		(strings.Contains(s, "context") && strings.Contains(s, "not exist"))
}

var errArkCacheMiss = fmt.Errorf("llm ark: 显式缓存引用失效")
