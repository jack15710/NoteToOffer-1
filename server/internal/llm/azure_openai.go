// azure_openai.go — Azure OpenAI 供应商适配（v7.1 ACA 灰度）。
//
// 与 OpenAI 兼容协议的唯一差异都在这里，协议收发完全复用 completeVia：
//   - 接入点：https://<resource>.openai.azure.com
//   - 路径：  /openai/deployments/<deployment>/chat/completions?api-version=...
//   - 鉴权：  api-key: <key>（不是 Authorization: Bearer）
//   - 模型：  条目 model 字段=Azure 部署名（部署名可与底层模型名不同）
//
// 配置优先级（条目 > 供应商 > 环境变量）：
//   - 条目级：模型库条目 endpoint.base_url / endpoint.api_key_env
//   - 供应商级：server.json model.providers.azure_openai（base_url / api_key / api_key_env / api_version）
//   - 环境变量（ACA 部署推荐，避免把密钥写进 server.json）：
//     AZURE_OPENAI_ENDPOINT / AZURE_OPENAI_API_KEY /
//     AZURE_OPENAI_DEPLOYMENT / AZURE_OPENAI_API_VERSION
//
// 环境变量只在对应配置为空时兜底——后台显式配置永远优先（热更不重启即生效）。
package llm

import (
	"fmt"
	"net/url"
	"os"
	"strings"

	"pivotpath/server/internal/config"
)

const (
	// AzureOpenAIProvider 供应商 key（server.json model.providers / DB 模型库 provider 字段）
	AzureOpenAIProvider = "azure_openai"
	// DefaultAzureOpenAIAPIVersion Azure OpenAI chat/completions 稳定版 API 版本
	DefaultAzureOpenAIAPIVersion = "2024-10-21"

	envAzureOpenAIEndpoint   = "AZURE_OPENAI_ENDPOINT"
	envAzureOpenAIAPIKey     = "AZURE_OPENAI_API_KEY"
	envAzureOpenAIDeployment = "AZURE_OPENAI_DEPLOYMENT"
	envAzureOpenAIAPIVersion = "AZURE_OPENAI_API_VERSION"
)

// isAzureOpenAI 是否 Azure OpenAI 供应商
func isAzureOpenAI(provider string) bool { return provider == AzureOpenAIProvider }

// azureEnv 读取 Azure OpenAI 环境变量（空串=未设置）
func azureEnv(name string) string { return strings.TrimSpace(os.Getenv(name)) }

// azureProviderCfg 供应商配置 + Azure 环境变量兜底。
// 仅在配置为空时用环境变量补齐，保证后台显式配置优先、热更可控。
func (m *Manager) azureProviderCfg(pc config.LLMProvider) config.LLMProvider {
	if strings.TrimSpace(pc.BaseURL) == "" {
		pc.BaseURL = azureEnv(envAzureOpenAIEndpoint)
	}
	if strings.TrimSpace(pc.APIKeyEnv) == "" && strings.TrimSpace(pc.APIKey) == "" {
		// 统一指向 AZURE_OPENAI_API_KEY——缺密钥时报错文案能直接指出该导出的变量名。
		// 注意：显式配了明文 api_key 时不强塞 env 名，保持「明文兜底」的既有语义。
		pc.APIKeyEnv = envAzureOpenAIAPIKey
	}
	if strings.TrimSpace(pc.APIVersion) == "" {
		pc.APIVersion = azureEnv(envAzureOpenAIAPIVersion)
	}
	return pc
}

// azureDeployment 部署名：条目 model 优先，空则回退 AZURE_OPENAI_DEPLOYMENT。
func azureDeployment(model string) string {
	if d := strings.TrimSpace(model); d != "" {
		return d
	}
	return azureEnv(envAzureOpenAIDeployment)
}

// azureAPIVersion API 版本：配置（供应商级/环境变量）优先，最终回退稳定版。
func azureAPIVersion(pc config.LLMProvider) string {
	if v := strings.TrimSpace(pc.APIVersion); v != "" {
		return v
	}
	return DefaultAzureOpenAIAPIVersion
}

// azureChatURL 组装 Azure OpenAI chat/completions 路径。
// base 允许三种写法（都归一化到同一个规范路径）：
//
//	https://res.openai.azure.com
//	https://res.openai.azure.com/openai
//	https://res.openai.azure.com/openai/deployments/<deployment>
//
// 已有 query（如 api-version）保留；没有则补 api-version。
func azureChatURL(base, deployment, apiVersion string) (string, error) {
	base = strings.TrimSpace(base)
	if base == "" {
		return "", fmt.Errorf("llm azure_openai: 未配置接入点（填模型条目 endpoint.base_url，或导出 AZURE_OPENAI_ENDPOINT）")
	}
	deployment = strings.TrimSpace(deployment)
	if deployment == "" {
		return "", fmt.Errorf("llm azure_openai: 未配置部署名（模型条目 model=Azure 部署名，或导出 AZURE_OPENAI_DEPLOYMENT）")
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("llm azure_openai: 接入点不是合法 URL: %q", base)
	}
	p := strings.TrimRight(u.Path, "/")
	// 用户直接粘了完整部署路径：截到 /openai 之前，下面统一拼
	if i := strings.Index(p, "/openai/deployments/"); i >= 0 {
		p = p[:i]
	}
	if !strings.HasSuffix(p, "/openai") {
		p += "/openai"
	}
	u.Path = p + "/deployments/" + deployment + "/chat/completions"
	q := u.Query()
	if strings.TrimSpace(apiVersion) != "" {
		q.Set("api-version", strings.TrimSpace(apiVersion))
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// azureAuthShown 留证日志里的鉴权形态（Azure 用 api-key 头，不是 Bearer）
func azureAuthShown(key string) string { return "api-key: " + MaskKey(key) }
