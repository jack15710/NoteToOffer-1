// llm_test.go — v3.9.14 流式默认纪律单元测试（零密钥：httptest 假网关 + 工作流显式绑定）。
//
// 覆盖移植自主控的四件套 + v3.9.14 流式纪律：
//  1. 退避重试：500 → 退避 → 200 成功（重试计数落日志）；
//  2. 截断检测 + 预算自愈：finish=length → TruncatedError → 预算翻倍重发 → 成功（槽位粘性记忆）；
//  3. SSE 流式（无条件默认，无开关）：data: 块逐块累积 + 尾块 usage 捕获（成本记账不丢）；
//  4. 网关不理 stream:true：回 buffered JSON → 透明按非流式解析（非降级，响应模式而已）；
//  5. 调用留证：body/res 成对落盘 + KEY 只出现脱敏掩码；
//  6. 流式空闲超时（无总超时）：断流超过空闲窗口才报超时；持续吐数据（总时长超过窗口）永不超时；
//     响应头等待超过空闲窗口同样报空闲超时。
package llm

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/trace"

	_ "modernc.org/sqlite"
)

/* ---------- 测试脚手架：临时配置目录 + 假网关 ---------- */

func testManager(t *testing.T, gateway http.HandlerFunc, mutate func(map[string]any)) (*Manager, *httptest.Server) {
	t.Helper()
	// 复制真实 config 目录到临时区（保持 schema 合法），再把供应商指向假网关
	tmp := t.TempDir()
	src := "../../config"
	for _, f := range []string{"server.json", "public.json"} {
		b, err := os.ReadFile(filepath.Join(src, f))
		if err != nil {
			t.Fatalf("读 %s: %v", f, err)
		}
		if err := os.WriteFile(filepath.Join(tmp, f), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(tmp, "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(src, "prompts"))
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(src, "prompts", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "prompts", e.Name()), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	srv := httptest.NewServer(gateway)
	t.Cleanup(srv.Close)

	// 改 server.json：全部供应商指向假网关 +
	// 工作流全局默认绑定 zhipu-glm-5-3（测试必须显式配置）
	var cfg map[string]any
	b, _ := os.ReadFile(filepath.Join(tmp, "server.json"))
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	model, _ := cfg["model"].(map[string]any)
	provs, _ := model["providers"].(map[string]any)
	for _, raw := range provs {
		p, _ := raw.(map[string]any)
		if p == nil {
			continue
		}
		p["base_url"] = srv.URL
		p["api_key"] = "sk-test-1234567890abcdef"
		p["api_key_env"] = "" // 强制走明文（测试）
	}
	model["backoff_seconds"] = []int{0} // 测试退避零等待
	// 条目级接入点也指向假网关（条目级优先于供应商级）
	reg, _ := cfg["model_registry"].(map[string]any)
	if models, _ := reg["models"].([]any); models != nil {
		for _, raw := range models {
			mm, _ := raw.(map[string]any)
			if mm == nil || fmt.Sprint(mm["kind"]) != "llm" {
				continue
			}
			ep, _ := mm["endpoint"].(map[string]any)
			if ep == nil {
				ep = map[string]any{}
				mm["endpoint"] = ep
			}
			ep["base_url"] = srv.URL
			ep["api_key"] = "sk-test-1234567890abcdef"
		}
	}
	// 工作流：llm 全局默认 → GLM-5.3（测试全部 LLM 节点继承）
	cfg["workflow"] = map[string]any{"defaults": map[string]any{"llm": "zhipu-glm-5-3"}}
	if mutate != nil {
		mutate(cfg)
	}
	nb, _ := json.Marshal(cfg)
	if err := os.WriteFile(filepath.Join(tmp, "server.json"), nb, 0o644); err != nil {
		t.Fatal(err)
	}

	cm, err := config.New(tmp)
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	db, err := sql.Open("sqlite", "file::memory:?cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// 最小 llm_calls 表（logCall 写入用；含 v3.5.2 caller 链路定位列 + v9.15.2 事实表归因列
	// feature/campaign_id/route_id/cost_usd_real——缺列会让 logCall 插入静默失败，测试查不到行）
	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS llm_calls(
                id INTEGER PRIMARY KEY AUTOINCREMENT, account_id TEXT DEFAULT '', slot TEXT, prompt_version INTEGER DEFAULT 0,
                supplier TEXT, tokens_in INTEGER DEFAULT 0, tokens_out INTEGER DEFAULT 0, latency_ms INTEGER DEFAULT 0,
                cost_usd REAL DEFAULT 0, ok INTEGER DEFAULT 1, trace_id TEXT DEFAULT '',
                provider TEXT DEFAULT '', model TEXT DEFAULT '', cached_tokens INTEGER DEFAULT 0, cache_mode TEXT DEFAULT '',
                prefix_hash TEXT DEFAULT '', cost_yuan REAL DEFAULT 0, config_version INTEGER DEFAULT 0,
                biz_type TEXT DEFAULT '', biz_id TEXT DEFAULT '', caller TEXT DEFAULT '', created_at TEXT DEFAULT '',
		feature TEXT DEFAULT '', campaign_id TEXT DEFAULT '', route_id TEXT DEFAULT '', cost_usd_real REAL DEFAULT 0)`)
	m := NewManager(db, cm)
	m.backoffOverride = []time.Duration{0}
	m.Traces = trace.NewStore(t.TempDir()) // v3.5.2：数据动线开账（测试链路检测与定位）
	return m, srv
}

func okBody(content string) map[string]any {
	return map[string]any{
		"choices": []map[string]any{
			{"message": map[string]any{"content": content}, "finish_reason": "stop"},
		},
		"usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 50},
	}
}

/* ---------- 1. 退避重试 ---------- */

func TestBackoffRetryOn500(t *testing.T) {
	var hits int32
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"boom"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(okBody(`{"ok":true}`))
	}, nil)
	var out map[string]any
	if err := m.CompleteJSON(context.Background(), "", "S22", map[string]string{
		"qa_pairs": "问：x\n答：y", "batch_size": "1", "persona_directive": "温和", "scene_eval_tip": "",
		"direction": "后端", "resume_snapshot": "r", "jd_snapshot": "j",
	}, &out); err != nil {
		t.Fatalf("退避重试后应成功: %v", err)
	}
	if hits != 2 {
		t.Fatalf("期望 2 次尝试（500→退避→200），实际 %d", hits)
	}
}

// TestBackoffSleepHonoursConfiguredDuration r61 回归：
// 退避时长必须就是 model.backoff_seconds（毫秒级覆盖也能在毫秒级醒来）。
// 旧实现把已经是 time.Duration 的 backoff 又乘了一次 time.Second——20s → 2e19ns
// 溢出 int64，等于「永久睡眠」：网络错误/429/5xx 永远不会真正重试，
// brag digest 会一直停在 queued、organize 权益既不打勾也不退款。
func TestBackoffSleepHonoursConfiguredDuration(t *testing.T) {
	var hits int32
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(okBody(`{"ok":true}`))
	}, nil)
	// 关键：非零退避（既有用例用 0，正好绕开溢出分支，所以没暴露这个 bug）
	m.backoffOverride = []time.Duration{40 * time.Millisecond}

	done := make(chan error, 1)
	go func() {
		var out map[string]any
		done <- m.CompleteJSON(context.Background(), "", "S22", map[string]string{
			"qa_pairs": "问：x\n答：y", "batch_size": "1", "persona_directive": "温和", "scene_eval_tip": "",
			"direction": "后端", "resume_snapshot": "r", "jd_snapshot": "j",
		}, &out)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("退避重试后应成功: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("退避没有在 3s 内结束（配置 40ms）：Duration 被二次乘 Second，溢出成近乎永久睡眠")
	}
	if got := atomic.LoadInt32(&hits); got != 2 {
		t.Fatalf("期望 2 次尝试（500→退避→200），实际 %d", got)
	}
}

// TestBackoffSleepCancellable 退避期间父 ctx 取消必须立刻返回（不能把取消也睡死）。
func TestBackoffSleepCancellable(t *testing.T) {
	var hits int32
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
	}, nil)
	m.backoffOverride = []time.Duration{30 * time.Second} // 故意很长，只验证可取消

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		var out map[string]any
		done <- m.CompleteJSON(ctx, "", "S22", map[string]string{
			"qa_pairs": "问：x\n答：y", "batch_size": "1", "persona_directive": "温和", "scene_eval_tip": "",
			"direction": "后端", "resume_snapshot": "r", "jd_snapshot": "j",
		}, &out)
	}()
	time.Sleep(120 * time.Millisecond) // 等它进入退避
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("父 ctx 取消后应返回错误")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("父 ctx 取消后 3s 仍未返回：退避没有响应取消")
	}
}

func TestRequestBodyCarries300kMaxTokens(t *testing.T) {
	var gotMax int
	var gotStream bool
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if v, ok := body["max_tokens"].(float64); ok {
			gotMax = int(v)
		}
		gotStream, _ = body["stream"].(bool)
		_ = json.NewEncoder(w).Encode(okBody(`{"ok":true}`))
	}, nil)
	if _, err := m.CompleteText(context.Background(), "acct", "S22", "", "hi", 300000, 0.2); err != nil {
		t.Fatal(err)
	}
	if gotMax != 300000 {
		t.Fatalf("请求 body max_tokens = %d，期望 300000", gotMax)
	}
	if !gotStream {
		t.Fatal("请求 body stream 应为 true")
	}
}

/* ---------- r46a：provider 拒绝 300k max_tokens → 降级 65536 重试 ---------- */

func TestMaxTokensDowngradeOnProvider400(t *testing.T) {
	var hits int32
	seen := []int{}
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		seen = append(seen, body.MaxTokens)
		if atomic.AddInt32(&hits, 1) == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"max_tokens too large","type":"invalid_request_error"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(okBody(`{"ok":true}`))
	}, nil)
	resp, err := m.CompleteText(context.Background(), "acct", "S22", "", "hi", 300000, 0.2)
	if err != nil {
		t.Fatalf("降级后应成功: %v", err)
	}
	if len(seen) != 2 || seen[0] != 300000 || seen[1] != 65536 {
		t.Fatalf("max_tokens 请求序列 = %v，期望 [300000 65536]", seen)
	}
	if resp.MaxTokensDowngraded != 65536 {
		t.Fatalf("resp.MaxTokensDowngraded = %d，期望 65536", resp.MaxTokensDowngraded)
	}
}

/* ---------- 2. 截断检测 + 预算自愈 ---------- */

func TestTruncationBudgetSelfHeal(t *testing.T) {
	var hits int32
	var sawMaxTokens []int
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			MaxTokens int `json:"max_tokens"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sawMaxTokens = append(sawMaxTokens, body.MaxTokens)
		n := atomic.AddInt32(&hits, 1)
		if n == 1 {
			// 首发截断：finish=length 半截输出
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{"message": map[string]any{"content": `{"items":[{"qid":"q1","sco`}, "finish_reason": "length"},
				},
				"usage": map[string]any{"prompt_tokens": 100, "completion_tokens": 4096},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(okBody(`{"items":[{"qid":"q1","score":8,"comment":"好"}],"weakest_qid":"q1","followup":false,"reason":"r"}`))
	}, nil)
	var out map[string]any
	if err := m.CompleteJSON(context.Background(), "", "S22", map[string]string{
		"qa_pairs": "问：x\n答：y", "batch_size": "1", "persona_directive": "温和", "scene_eval_tip": "",
		"direction": "后端", "resume_snapshot": "r", "jd_snapshot": "j",
	}, &out); err != nil {
		t.Fatalf("截断后预算翻倍重发应成功: %v", err)
	}
	if len(sawMaxTokens) < 2 || sawMaxTokens[1] <= sawMaxTokens[0] {
		t.Fatalf("第二次请求预算应翻倍: %v", sawMaxTokens)
	}
	// 粘性记忆：同槽位后续调用直接从高预算起步
	if b := m.workingBudget("S22", sawMaxTokens[0]); b <= sawMaxTokens[0] {
		t.Fatalf("粘性记忆应生效: budget=%d 首=%d", b, sawMaxTokens[0])
	}
}

/* ---------- 3. SSE 流式 + usage 尾块捕获 ---------- */

func TestSSEStreamWithUsage(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"items\\\":\"},\"finish_reason\":null}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"[{\\\"qid\\\":\\\"q1\\\",\\\"score\\\":8}],\\\"weakest_qid\\\":\\\"q1\\\",\\\"followup\\\":false,\\\"reason\\\":\\\"r\\\"}\"},\"finish_reason\":\"stop\"}]}\n\n"))
		_, _ = w.Write([]byte("data: {\"choices\":[],\"usage\":{\"prompt_tokens\":321,\"completion_tokens\":77,\"prompt_tokens_details\":{\"cached_tokens\":210}}}\n\n"))
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
	}, nil) // v3.9.14：流式无条件默认——无需任何配置
	var out map[string]any
	if err := m.CompleteJSON(context.Background(), "", "S22", map[string]string{
		"qa_pairs": "问：x\n答：y", "batch_size": "1", "persona_directive": "温和", "scene_eval_tip": "",
		"direction": "后端", "resume_snapshot": "r", "jd_snapshot": "j",
	}, &out); err != nil {
		t.Fatalf("SSE 流式应成功: %v", err)
	}
	// 验证 usage 尾块捕获落账（cached_tokens=210）
	var cached int
	var mode string
	_ = m.DB.QueryRow(`SELECT cached_tokens, cache_mode FROM llm_calls ORDER BY id DESC LIMIT 1`).Scan(&cached, &mode)
	if cached != 210 || mode != "implicit" {
		t.Fatalf("SSE 尾块 usage 应落账 cached=210/implicit，实际 %d/%s", cached, mode)
	}
}

/* ---------- 4. 网关不理 stream:true → 透明按 buffered 解析（非降级，响应模式而已） ---------- */

func TestGatewayIgnoresStreamStillParses(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		// 忽略 stream:true，直接回 buffered JSON（200）——客户端透明解析
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(okBody(`{"items":[{"qid":"q1","score":8,"comment":"好"}],"weakest_qid":"q1","followup":false,"reason":"r"}`))
	}, nil) // v3.9.14：流式无条件默认——无需任何配置
	var out map[string]any
	if err := m.CompleteJSON(context.Background(), "", "S22", map[string]string{
		"qa_pairs": "问：x\n答：y", "batch_size": "1", "persona_directive": "温和", "scene_eval_tip": "",
		"direction": "后端", "resume_snapshot": "r", "jd_snapshot": "j",
	}, &out); err != nil {
		t.Fatalf("网关不理 stream 应回 buffered 200 并透明解析: %v", err)
	}
}

/* ---------- 6a. 流式空闲超时：断流超过窗口才报；首块之后断流 → 报空闲超时 ---------- */

func TestStreamIdleTimeout(t *testing.T) {
	oldIdle := streamIdleTimeout
	streamIdleTimeout = 200 * time.Millisecond // 测试注入毫秒级窗口（生产 60s）
	defer func() { streamIdleTimeout = oldIdle }()
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		// 先吐两块（数据在流动），然后中途静默 >1 个窗口：必须按空闲超时报错。
		for i := 0; i < 2; i++ {
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"{\"},\"finish_reason\":null}]}\n\n"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			time.Sleep(60 * time.Millisecond)
		}
		select { // 中途断流：之后再也不吐任何字节
		case <-r.Context().Done(): // 客户端空闲超时断开
		case <-time.After(2 * time.Second):
		}
	}, nil)
	var out map[string]any
	err := m.CompleteJSON(context.Background(), "", "S22", map[string]string{
		"qa_pairs": "问：x\n答：y", "batch_size": "1", "persona_directive": "温和", "scene_eval_tip": "",
		"direction": "后端", "resume_snapshot": "r", "jd_snapshot": "j",
	}, &out)
	if err == nil || !strings.Contains(err.Error(), "空闲超时") {
		t.Fatalf("断流超过空闲窗口应报流式空闲超时，实际: %v", err)
	}
	// 错误文案必须说清「无任何数据」并带上实际窗口（生产是 60s）。
	msg := err.Error()
	if !strings.Contains(msg, "无任何数据") || !strings.Contains(msg, "200ms") {
		t.Fatalf("空闲超时文案应含「无任何数据」+ 实际窗口 200ms，实际: %s", msg)
	}
}

// TestStreamIdleTimeoutDefaultIs60s 生产默认口径：连续 60s 无任何字节才报空闲超时；
// 文案里要能直接看到 60s，且 streamIdleTimeout 仍是可注入的 var（上面两个用例已证明可注入）。
func TestStreamIdleTimeoutDefaultIs60s(t *testing.T) {
	if streamIdleTimeout != 60*time.Second {
		t.Fatalf("默认空闲窗口应为 60s，实际 %v", streamIdleTimeout)
	}
	if got := idleWindowLabel(streamIdleTimeout); got != "60s" {
		t.Fatalf("空闲窗口文案应为 60s，实际 %q", got)
	}
	msg := errIdleTimeout("deepseek").Error()
	for _, want := range []string{"60s", "无任何数据", "绝不超时"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("空闲超时文案缺 %q: %s", want, msg)
		}
	}
}

/* ---------- 6b. 无总超时：持续吐数据（总时长 > 空闲窗口）也绝不超时 ---------- */

func TestStreamNoTotalTimeoutWhileDataFlows(t *testing.T) {
	oldIdle := streamIdleTimeout
	streamIdleTimeout = 200 * time.Millisecond // 空闲窗口 200ms（生产 60s）
	defer func() { streamIdleTimeout = oldIdle }()
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		chunks := []string{
			"data: {\"choices\":[{\"delta\":{\"content\":\"{\"},\"finish_reason\":null}]}\n\n",
			"data: {\"choices\":[{\"delta\":{\"content\":\"\\\"items\\\":[{\\\"qid\\\":\\\"q1\\\",\\\"score\\\":8}],\"},\"finish_reason\":null}]}\n\n",
			"data: {\"choices\":[{\"delta\":{\"content\":\"\\\"weakest_qid\\\":\\\"q1\\\",\"},\"finish_reason\":null}]}\n\n",
			"data: {\"choices\":[{\"delta\":{\"content\":\"\\\"followup\\\":false,\"},\"finish_reason\":null}]}\n\n",
			"data: {\"choices\":[{\"delta\":{\"content\":\"\\\"reason\\\":\\\"r\\\"}\"},\"finish_reason\":\"stop\"}]}\n\n",
			"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":321,\"completion_tokens\":77}}\n\n",
			"data: [DONE]\n\n",
		}
		for i, c := range chunks {
			if i > 0 {
				time.Sleep(120 * time.Millisecond) // 每块间隔 120ms < 窗口 200ms：数据在流动
			}
			_, _ = w.Write([]byte(c))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
	}, nil)
	started := time.Now()
	var out map[string]any
	if err := m.CompleteJSON(context.Background(), "", "S22", map[string]string{
		"qa_pairs": "问：x\n答：y", "batch_size": "1", "persona_directive": "温和", "scene_eval_tip": "",
		"direction": "后端", "resume_snapshot": "r", "jd_snapshot": "j",
	}, &out); err != nil {
		t.Fatalf("数据在流动就绝不超时（总时长 %.0fms > 窗口 400ms 也不该报）: %v", float64(time.Since(started).Milliseconds()), err)
	}
	if d := time.Since(started); d < 600*time.Millisecond {
		t.Fatalf("测试语义不自洽：总时长应超过 3 个空闲窗口（3×200ms，实际 %v）", d)
	}
}

/* ---------- 6c. 响应头空闲超时：连首字节都不来 → 报空闲超时 ---------- */

func TestStreamHeaderIdleTimeout(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		select { // 握手后一个字节都不发（连响应头都不来）
		case <-r.Context().Done(): // 客户端 ResponseHeaderTimeout 到点断开
		case <-time.After(2 * time.Second):
		}
	}, nil)
	tr := newLLMTransport()
	tr.ResponseHeaderTimeout = 250 * time.Millisecond // 测试注入毫秒级窗口（生产 3 分钟）
	m.hc.Transport = tr
	var out map[string]any
	err := m.CompleteJSON(context.Background(), "", "S22", map[string]string{
		"qa_pairs": "问：x\n答：y", "batch_size": "1", "persona_directive": "温和", "scene_eval_tip": "",
		"direction": "后端", "resume_snapshot": "r", "jd_snapshot": "j",
	}, &out)
	if err == nil || !strings.Contains(err.Error(), "空闲超时") {
		t.Fatalf("响应头等待超过空闲窗口应报空闲超时，实际: %v", err)
	}
}

/* ---------- 5. 调用留证（body/res 成对 + KEY 脱敏） ---------- */

func TestCallLoggingWithMaskedKey(t *testing.T) {
	logDir := t.TempDir()
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(okBody(`{"items":[{"qid":"q1","score":8,"comment":"好"}],"weakest_qid":"q1","followup":false,"reason":"r"}`))
	}, nil)
	m.SetDataDir(logDir)
	var out map[string]any
	_ = m.CompleteJSON(context.Background(), "", "S22", map[string]string{
		"qa_pairs": "问：x\n答：y", "batch_size": "1", "persona_directive": "温和", "scene_eval_tip": "",
		"direction": "后端", "resume_snapshot": "r", "jd_snapshot": "j",
	}, &out)
	// 找当天目录（结构：llm_logs/YYYY-MM-DD/ 两层）
	dirs, _ := os.ReadDir(logDir)
	if len(dirs) == 0 {
		t.Fatal("留证目录未创建")
	}
	dayDir := filepath.Join(logDir, dirs[0].Name())
	if sub, err := os.ReadDir(dayDir); err == nil && len(sub) > 0 && sub[0].IsDir() {
		dayDir = filepath.Join(dayDir, sub[0].Name())
	}
	files, _ := os.ReadDir(dayDir)
	var bodies, results int
	for _, f := range files {
		b, _ := os.ReadFile(filepath.Join(dayDir, f.Name()))
		s := string(b)
		if strings.Contains(s, "sk-test-1234567890abcdef") {
			t.Fatalf("KEY 明文落盘！文件 %s", f.Name())
		}
		if strings.HasSuffix(f.Name(), "_body.json") {
			bodies++
		}
		if strings.HasSuffix(f.Name(), "_res.json") {
			results++
			if !strings.Contains(s, "curl") {
				t.Fatal("res 文件缺 curl 复现命令")
			}
			if !strings.Contains(s, "sk-tes****cdef") {
				t.Fatal("res 文件缺脱敏 KEY 形态")
			}
		}
	}
	if bodies == 0 || results == 0 {
		t.Fatalf("body/res 应成对落盘: bodies=%d results=%d", bodies, results)
	}
}

/* ---------- 6. Biz 归因 + 版本锚点落账 ---------- */

func TestBizAttributionInLog(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(okBody(`{"items":[{"qid":"q1","score":8,"comment":"好"}],"weakest_qid":"q1","followup":false,"reason":"r"}`))
	}, nil)
	m.VersionStamp = func() int64 { return 7 }
	ctx := WithBiz(context.Background(), Biz{Type: "interview", ID: "iv_test_1"})
	var out map[string]any
	_ = m.CompleteJSON(ctx, "", "S22", map[string]string{
		"qa_pairs": "问：x\n答：y", "batch_size": "1", "persona_directive": "温和", "scene_eval_tip": "",
		"direction": "后端", "resume_snapshot": "r", "jd_snapshot": "j",
	}, &out)
	var ver int64
	var bizType, bizID string
	_ = m.DB.QueryRow(`SELECT config_version, biz_type, biz_id FROM llm_calls ORDER BY id DESC LIMIT 1`).Scan(&ver, &bizType, &bizID)
	if ver != 7 || bizType != "interview" || bizID != "iv_test_1" {
		t.Fatalf("归因落账错误: ver=%d biz=%s/%s", ver, bizType, bizID)
	}
}

/* ---------- 8. 数据动线（链路检测与定位） ---------- */

func TestTracePipelineAndCaller(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(okBody(`{"items":[{"qid":"q1","score":8,"comment":"好"}],"weakest_qid":"q1","followup":false,"reason":"r"}`))
	}, nil)
	m.VersionStamp = func() int64 { return 7 }
	ctx := WithBiz(context.Background(), Biz{Type: "interview", ID: "iv_tr_1"})
	var out map[string]any
	if err := m.CompleteJSON(ctx, "acct1", "S22", map[string]string{
		"qa_pairs": "问：x\n答：y", "batch_size": "1", "persona_directive": "温和", "scene_eval_tip": "",
		"direction": "后端", "resume_snapshot": "r", "jd_snapshot": "j",
	}, &out); err != nil {
		t.Fatalf("调用应成功: %v", err)
	}
	// 1) llm_calls.caller：业务调用点落账（含函数名与 file:line）
	var caller string
	_ = m.DB.QueryRow(`SELECT caller FROM llm_calls ORDER BY id DESC LIMIT 1`).Scan(&caller)
	if !strings.Contains(caller, "llm_test.go") || !strings.Contains(caller, ":") {
		t.Fatalf("caller 应含测试文件与行号: %q", caller)
	}
	// 2) 动线落盘：步骤含 code_ref（链路定位锚点）且树形结构含 http 子步骤
	trs := m.Traces.List(10)
	if len(trs) == 0 {
		t.Fatal("动线应落盘")
	}
	tr := trs[0]
	if tr.Kind != "interview" || tr.BizID != "iv_tr_1" || !tr.OK {
		t.Fatalf("动线归因错误: kind=%s biz=%s ok=%v", tr.Kind, tr.BizID, tr.OK)
	}
	ids := map[string]bool{}
	var walk func(sts []trace.Step)
	walk = func(sts []trace.Step) {
		for _, st := range sts {
			ids[st.ID] = true
			if st.CodeRef == "" {
				t.Fatalf("步骤 %s 缺 code_ref", st.ID)
			}
			walk(st.Children)
		}
	}
	walk(tr.Steps)
	for _, want := range []string{"entry", "assemble", "route", "llm_call", "http_a0"} {
		if !ids[want] {
			t.Fatalf("动线缺步骤 %s（有: %v）——链路检测与定位断裂", want, ids)
		}
	}
	// 3) 动线详情 Get
	if _, ok := m.Traces.Get(tr.ID); !ok {
		t.Fatalf("动线详情应可取: %s", tr.ID)
	}
}

/* ---------- 9. 解析被拒原文落盘（parse-fails） ---------- */

func TestParseFailDump(t *testing.T) {
	var hits int32
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			_ = json.NewEncoder(w).Encode(okBody(`这不是 JSON 而是一段散文`))
			return
		}
		_ = json.NewEncoder(w).Encode(okBody(`{"items":[{"qid":"q1","score":8,"comment":"好"}],"weakest_qid":"q1","followup":false,"reason":"r"}`))
	}, nil)
	m.SetDataDir(t.TempDir()) // 留证目录接线（parse-fails 落盘前提）
	var out map[string]any
	_ = m.CompleteJSON(context.Background(), "", "S22", map[string]string{
		"qa_pairs": "问：x\n答：y", "batch_size": "1", "persona_directive": "温和", "scene_eval_tip": "",
		"direction": "后端", "resume_snapshot": "r", "jd_snapshot": "j",
	}, &out)
	if hits < 2 {
		t.Fatalf("应发生修复二发: %d", hits)
	}
	// 被拒原文应落盘 parse-fails（目录名以 parse-fails 结尾）
	entries, _ := os.ReadDir(m.parseFailDir)
	if len(entries) == 0 {
		t.Fatal("解析被拒原文应落盘 data/parse-fails（不留痕=盲调）")
	}
	if !strings.HasSuffix(entries[0].Name(), "-s22-p1.txt") {
		t.Fatalf("快照命名应为 {时间}-s22-p1.txt: %s", entries[0].Name())
	}
}

/* ---------- 7. 测算器 ---------- */

func TestCostEstimate(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {}, nil)
	sc := *m.cfg.Server()
	out := CostEstimate(sc)
	iv, _ := out["interview"].(EstResult)
	if iv.PerSessionYuan <= 0 {
		t.Fatalf("真实供应商路由的面试每场测算应 >0: %+v", iv)
	}
	if len(iv.Calls) == 0 {
		t.Fatal("测算明细应含槽位条目（口径透明）")
	}
	// s22 经全局默认路由到 zhipu 条目：确认明细里路由正确
	found := false
	for _, c := range iv.Calls {
		if c.Slot == "S22" && c.Provider == "zhipu" && c.Model == "glm-5.3" {
			found = true
		}
	}
	if !found {
		t.Fatalf("S22 应经全局默认路由到 zhipu/glm-5.3: %+v", iv.Calls)
	}
}
