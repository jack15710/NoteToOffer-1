// azure_openai_test.go — Azure OpenAI 供应商适配测试（v7.1 ACA 灰度）。
//
// 全部走 httptest 假 Azure 端点：不依赖真实 Azure 订阅/密钥，验证
//  1. 路径 /openai/deployments/<deployment>/chat/completions + api-version；
//  2. 鉴权头 api-key（绝不发 Authorization: Bearer）；
//  3. 请求体 model=部署名、stream=true、stream_options.include_usage；
//  4. 流式 delta/usage/截断解析与既有 OpenAI 兼容链路一致；
//  5. 环境变量兜底（ENDPOINT/API_KEY/DEPLOYMENT/API_VERSION）与 DB 模型条目接入；
//  6. 网关错误（401）直报、不吞成空内容。
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"pivotpath/server/internal/config"
)

const azureTestKey = "az-test-key-1234567890"

// azureSSE 假 Azure OpenAI 流式响应（delta + 尾块 usage + [DONE]）
func azureSSE(t *testing.T, w http.ResponseWriter, finish string) {
	t.Helper()
	w.Header().Set("Content-Type", "text/event-stream")
	for _, chunk := range []string{
		`data: {"choices":[{"delta":{"content":"{\"ok\":"},"finish_reason":null}]}` + "\n\n",
		`data: {"choices":[{"delta":{"content":"true}"},"finish_reason":"` + finish + `"}]}` + "\n\n",
		`data: {"choices":[],"usage":{"prompt_tokens":321,"completion_tokens":77,"prompt_tokens_details":{"cached_tokens":210}}}` + "\n\n",
		"data: [DONE]\n\n",
	} {
		if _, err := w.Write([]byte(chunk)); err != nil {
			t.Fatalf("写假流失败: %v", err)
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
}

// TestAzureOpenAIStreamingRequestShape 配置走供应商级（server.json model.providers.azure_openai），
// 断言真实 Azure 协议形态。
func TestAzureOpenAIStreamingRequestShape(t *testing.T) {
	var gotPath, gotVersion, gotAPIKey, gotAuth, gotModel string
	var gotStream, gotIncludeUsage bool
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotVersion = r.URL.Path, r.URL.Query().Get("api-version")
		gotAPIKey, gotAuth = r.Header.Get("api-key"), r.Header.Get("Authorization")
		var body struct {
			Model         string         `json:"model"`
			Stream        bool           `json:"stream"`
			StreamOptions *streamOptions `json:"stream_options"`
			Messages      []chatMessage  `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("请求体不是合法 JSON: %v", err)
		}
		gotModel, gotStream = body.Model, body.Stream
		gotIncludeUsage = body.StreamOptions != nil && body.StreamOptions.IncludeUsage
		if len(body.Messages) != 2 || body.Messages[0].Role != "system" || body.Messages[1].Role != "user" {
			t.Errorf("消息装配异常: %+v", body.Messages)
		}
		azureSSE(t, w, "stop")
	}, func(cfg map[string]any) {
		model := cfg["model"].(map[string]any)
		provs := model["providers"].(map[string]any)
		az := provs["azure_openai"].(map[string]any)
		az["api_version"] = "" // 明确走环境变量 api-version
	})
	t.Setenv("AZURE_OPENAI_API_VERSION", "2025-01-01-preview")

	resp, err := m.completeVia(context.Background(), AzureOpenAIProvider, nil, Req{
		Slot: "AZ", Model: "my-deployment", System: "sys", User: "hello",
		Temperature: 0.2, MaxTokens: 256,
	})
	if err != nil {
		t.Fatalf("Azure 流式调用应成功: %v", err)
	}
	if gotPath != "/openai/deployments/my-deployment/chat/completions" {
		t.Fatalf("路径错误: %s", gotPath)
	}
	if gotVersion != "2025-01-01-preview" {
		t.Fatalf("api-version 应取环境变量: %s", gotVersion)
	}
	if gotAPIKey != "sk-test-1234567890abcdef" {
		t.Fatalf("api-key 头错误: %q", gotAPIKey)
	}
	if gotAuth != "" {
		t.Fatalf("Azure 不应发 Authorization: Bearer（实际 %q）", gotAuth)
	}
	if gotModel != "my-deployment" {
		t.Fatalf("请求体 model 应为部署名: %s", gotModel)
	}
	if !gotStream || !gotIncludeUsage {
		t.Fatalf("应流式 + include_usage: stream=%v include_usage=%v", gotStream, gotIncludeUsage)
	}
	if resp.Text != `{"ok":true}` || resp.TokensIn != 321 || resp.TokensOut != 77 || resp.CachedTokens != 210 {
		t.Fatalf("流式解析/usage 错误: %+v", resp)
	}
	if resp.CacheMode != "implicit" {
		t.Fatalf("cached_tokens>0 应标 implicit: %q", resp.CacheMode)
	}
}

// TestAzureOpenAIEnvFallback 供应商配置完全缺失时，环境变量必须能独立接起来
// （ACA 部署形态：只注入 AZURE_OPENAI_*，不写 server.json）。
func TestAzureOpenAIEnvFallback(t *testing.T) {
	var gotPath, gotAPIKey, gotModel string
	m, srv := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAPIKey = r.URL.Path, r.Header.Get("api-key")
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotModel = body.Model
		azureSSE(t, w, "stop")
	}, func(cfg map[string]any) {
		model := cfg["model"].(map[string]any)
		delete(model["providers"].(map[string]any), "azure_openai")
	})
	t.Setenv("AZURE_OPENAI_ENDPOINT", srv.URL)
	t.Setenv("AZURE_OPENAI_API_KEY", azureTestKey)
	t.Setenv("AZURE_OPENAI_DEPLOYMENT", "env-deployment")
	t.Setenv("AZURE_OPENAI_API_VERSION", "")

	// model 留空 → 回退 AZURE_OPENAI_DEPLOYMENT
	resp, err := m.completeVia(context.Background(), AzureOpenAIProvider, nil, Req{
		Slot: "AZ", User: "hello", MaxTokens: 64,
	})
	if err != nil {
		t.Fatalf("纯环境变量应可调用: %v", err)
	}
	if gotPath != "/openai/deployments/env-deployment/chat/completions" {
		t.Fatalf("环境变量部署名未生效: %s", gotPath)
	}
	if gotAPIKey != azureTestKey || gotModel != "env-deployment" {
		t.Fatalf("环境变量 key/deployment 未生效: key=%q model=%q", gotAPIKey, gotModel)
	}
	if resp.Text != `{"ok":true}` {
		t.Fatalf("流式解析异常: %+v", resp)
	}
}

// TestAzureOpenAIDBModelEntry DB 模型库条目（provider/base_url/model=deployment/api_key_env）
// 必须能直接路由——后台热配条目是运营常态。
func TestAzureOpenAIDBModelEntry(t *testing.T) {
	var gotPath, gotAPIKey string
	m, srv := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAPIKey = r.URL.Path, r.Header.Get("api-key")
		azureSSE(t, w, "stop")
	}, nil)
	t.Setenv("AZ_DB_KEY", "db-entry-key")

	if _, err := m.DB.Exec(`CREATE TABLE wf_models(
		id TEXT PRIMARY KEY, name TEXT, provider TEXT, model TEXT, base_url TEXT,
		api_key_env TEXT, api_key TEXT, temperature REAL, max_tokens INTEGER, enabled INTEGER)`); err != nil {
		t.Fatalf("建 wf_models: %v", err)
	}
	if _, err := m.DB.Exec(`INSERT INTO wf_models(id,name,provider,model,base_url,api_key_env,api_key,temperature,max_tokens,enabled)
		VALUES('wm_az','Azure 部署','azure_openai','db-deployment',?,'AZ_DB_KEY','',0.1,512,1)`, srv.URL); err != nil {
		t.Fatalf("插 wf_models: %v", err)
	}
	rt, ok := m.routeFromDBModel("wm_az", "S11")
	if !ok {
		t.Fatal("DB 条目应解析成功")
	}
	if rt.Provider != AzureOpenAIProvider || rt.Model != "db-deployment" || rt.Endpoint == nil || rt.Endpoint.APIKeyEnv != "AZ_DB_KEY" {
		t.Fatalf("DB 条目路由字段丢失: %+v", rt)
	}
	req := Req{Slot: "S11", Model: rt.Model, User: "hi", MaxTokens: 128}
	sup, err := m.supplierFor(context.Background(), rt, &req)
	if err != nil {
		t.Fatalf("supplierFor: %v", err)
	}
	resp, err := sup.Complete(context.Background(), req)
	if err != nil {
		t.Fatalf("DB 条目调用应成功: %v", err)
	}
	if gotPath != "/openai/deployments/db-deployment/chat/completions" || gotAPIKey != "db-entry-key" {
		t.Fatalf("DB 条目接入参数未生效: path=%s key=%q", gotPath, gotAPIKey)
	}
	if resp.Text == "" {
		t.Fatal("DB 条目应返回内容")
	}
}

// TestAzureOpenAITruncation 截断铁证：finish_reason=length → TruncatedError（不吞半截 JSON）。
func TestAzureOpenAITruncation(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		azureSSE(t, w, "length")
	}, nil)
	_, err := m.completeVia(context.Background(), AzureOpenAIProvider, nil, Req{
		Slot: "AZ", Model: "dep", User: "hi", MaxTokens: 100, NoRetry: true,
	})
	var te *TruncatedError
	if !errors.As(err, &te) {
		t.Fatalf("finish=length 应报 TruncatedError，实际 %v", err)
	}
	if te.Max != 100 {
		t.Fatalf("截断预算错误: %+v", te)
	}
}

// TestAzureOpenAIGatewayError 401 直报（不重试、不落成空内容），错误里带网关原文。
func TestAzureOpenAIGatewayError(t *testing.T) {
	var hits int32
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"401","message":"Access denied due to invalid subscription key"}}`))
	}, nil)
	_, err := m.completeVia(context.Background(), AzureOpenAIProvider, nil, Req{
		Slot: "AZ", Model: "dep", User: "hi", MaxTokens: 100,
	})
	if err == nil || !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "invalid subscription key") {
		t.Fatalf("401 应直报网关原文: %v", err)
	}
	if hits != 1 {
		t.Fatalf("401 不应重试: hits=%d", hits)
	}
}

// TestAzureOpenAINonStreamBuffered 网关不理 stream:true 时透明按 buffered JSON 解析（复用既有链路）。
func TestAzureOpenAINonStreamBuffered(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"ok":true}`}, "finish_reason": "stop"}},
			"usage":   map[string]any{"prompt_tokens": 11, "completion_tokens": 7},
		})
	}, nil)
	resp, err := m.completeVia(context.Background(), AzureOpenAIProvider, nil, Req{
		Slot: "AZ", Model: "dep", User: "hi", MaxTokens: 100,
	})
	if err != nil || resp.Text != `{"ok":true}` || resp.TokensIn != 11 || resp.TokensOut != 7 {
		t.Fatalf("buffered 解析失败: resp=%+v err=%v", resp, err)
	}
}

// TestAzureChatURL 路径归一化（无路径 / 已带 /openai / 完整部署路径）+ api-version 保留。
func TestAzureChatURL(t *testing.T) {
	cases := []struct{ base, deployment, version, want string }{
		{"https://res.openai.azure.com", "dep-1", "2024-10-21", "https://res.openai.azure.com/openai/deployments/dep-1/chat/completions?api-version=2024-10-21"},
		{"https://res.openai.azure.com/", "dep-1", "", "https://res.openai.azure.com/openai/deployments/dep-1/chat/completions"},
		{"https://res.openai.azure.com/openai", "dep-1", "2025-01-01-preview", "https://res.openai.azure.com/openai/deployments/dep-1/chat/completions?api-version=2025-01-01-preview"},
		{"https://res.openai.azure.com/openai/deployments/old", "dep 2", "2024-10-21", "https://res.openai.azure.com/openai/deployments/dep%202/chat/completions?api-version=2024-10-21"},
		{"https://res.openai.azure.com/base?api-version=2024-06-01", "dep-1", "2024-10-21", "https://res.openai.azure.com/base/openai/deployments/dep-1/chat/completions?api-version=2024-10-21"},
	}
	for _, c := range cases {
		got, err := azureChatURL(c.base, c.deployment, c.version)
		if err != nil {
			t.Fatalf("%s: %v", c.base, err)
		}
		if got != c.want {
			t.Fatalf("azureChatURL(%q) = %q, want %q", c.base, got, c.want)
		}
	}
	if _, err := azureChatURL("", "dep", "v"); err == nil {
		t.Fatal("空接入点应报错")
	}
	if _, err := azureChatURL("https://res.openai.azure.com", "", "v"); err == nil {
		t.Fatal("空部署名应报错")
	}
}

// TestAzureOpenAIEntryEndpoint 条目级 base_url + api_key_env 覆盖供应商级（DB/模型库热配语义）。
func TestAzureOpenAIEntryEndpoint(t *testing.T) {
	var gotPath, gotAPIKey string
	m, srv := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAPIKey = r.URL.Path, r.Header.Get("api-key")
		azureSSE(t, w, "stop")
	}, nil)
	t.Setenv("AZ_ENTRY_KEY", "entry-key")
	ep := &config.ModelEndpoint{BaseURL: srv.URL, APIKeyEnv: "AZ_ENTRY_KEY"}
	_, err := m.completeVia(context.Background(), AzureOpenAIProvider, ep, Req{
		Slot: "AZ", Model: "entry-deployment", User: "hi", MaxTokens: 32,
	})
	if err != nil {
		t.Fatalf("条目级接入应成功: %v", err)
	}
	if gotPath != "/openai/deployments/entry-deployment/chat/completions" || gotAPIKey != "entry-key" {
		t.Fatalf("条目级参数未生效: path=%s key=%q", gotPath, gotAPIKey)
	}
}

// TestAzureMissingKeyErrorNamesEnv 缺密钥时报错必须指到 AZURE_OPENAI_API_KEY（可操作）。
func TestAzureMissingKeyErrorNamesEnv(t *testing.T) {
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {}, func(cfg map[string]any) {
		model := cfg["model"].(map[string]any)
		az := model["providers"].(map[string]any)["azure_openai"].(map[string]any)
		az["api_key"] = ""
		az["api_key_env"] = "AZURE_OPENAI_API_KEY"
	})
	t.Setenv("AZURE_OPENAI_API_KEY", "")
	_, err := m.completeVia(context.Background(), AzureOpenAIProvider,
		&config.ModelEndpoint{BaseURL: "https://res.openai.azure.com"},
		Req{Slot: "AZ", Model: "dep", User: "hi", MaxTokens: 32})
	if err == nil || !strings.Contains(err.Error(), "AZURE_OPENAI_API_KEY") {
		t.Fatalf("缺密钥错误应指到 AZURE_OPENAI_API_KEY: %v", err)
	}
}

// TestAzureDeploymentEnvFallbackInRoute 条目 model 留空时，路由层用 AZURE_OPENAI_DEPLOYMENT 补齐
// （普通 OpenAI 兼容条目仍保持「未填模型名即报错」，不改变既有纪律）。
func TestAzureDeploymentEnvFallbackInRoute(t *testing.T) {
	t.Setenv("AZURE_OPENAI_DEPLOYMENT", "route-env-dep")
	rt := routeFromEntry(config.ModelEntry{Provider: AzureOpenAIProvider, Model: ""})
	if rt.Model != "route-env-dep" {
		t.Fatalf("azure 条目空 model 应由环境变量补齐，got %q", rt.Model)
	}
	other := routeFromEntry(config.ModelEntry{Provider: "openai", Model: ""})
	if other.Model != "" {
		t.Fatalf("非 azure 条目不得被 AZURE_OPENAI_DEPLOYMENT 影响，got %q", other.Model)
	}
}

// TestAzureOpenAICapabilities 能力矩阵/流式 usage 开关不得回归。
func TestAzureOpenAICapabilities(t *testing.T) {
	if !supportsUsageInStream(AzureOpenAIProvider) {
		t.Fatal("azure_openai 应支持 stream_options.include_usage")
	}
	found := false
	for _, c := range Capabilities {
		if c.Provider == AzureOpenAIProvider {
			found = true
			if c.Protocol != "openai-compat" || c.Name == "" || c.CacheNote == "" {
				t.Fatalf("azure_openai 能力条目不完整: %+v", c)
			}
		}
	}
	if !found {
		t.Fatal("Capabilities 应包含 azure_openai")
	}
}

// TestAzureProviderKeyNotLeakedInLog 留证文件不得出现明文 key，且 curl 用 api-key 头。
func TestAzureProviderKeyNotLeakedInLog(t *testing.T) {
	logDir := t.TempDir()
	m, _ := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		azureSSE(t, w, "stop")
	}, nil)
	m.SetDataDir(logDir)
	t.Setenv("AZ_LOG_KEY", "super-secret-azure-key-0001")
	// 条目只给 api_key_env，接入点走供应商级（testManager 已指向假网关）
	ep := &config.ModelEndpoint{APIKeyEnv: "AZ_LOG_KEY"}
	if _, err := m.completeVia(context.Background(), AzureOpenAIProvider, ep, Req{
		Slot: "AZ", Model: "dep", User: "hi", MaxTokens: 32,
	}); err != nil {
		t.Fatalf("调用应成功: %v", err)
	}
	files := walkFiles(t, logDir)
	if len(files) == 0 {
		t.Fatal("应生成留证文件")
	}
	sawCurl := false
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("读留证文件 %s: %v", f, err)
		}
		if strings.Contains(string(b), "super-secret-azure-key-0001") {
			t.Fatalf("留证文件泄漏明文 key: %s", f)
		}
		if strings.Contains(string(b), "api-key: $LLM_API_KEY") {
			sawCurl = true
		}
	}
	if !sawCurl {
		t.Fatal("Azure 留证 curl 应使用 api-key 头")
	}
}

// 小工具：递归收集留证文件（避免测试依赖外部包）
func walkFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			out = append(out, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("遍历留证目录: %v", err)
	}
	return out
}
