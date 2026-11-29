package httpapi

import (
	"fmt"
	"os"
	"strings"

	"pivotpath/server/internal/config"
)

// wfModelRow 模型库一行的可编辑字段（api_key 只用于判断“已配置”，永不回显正文）。
type wfModelRow struct {
	ID          string
	Name        string
	Provider    string
	Model       string
	BaseURL     string
	APIKeyEnv   string
	HasAPIKey   bool
	Enabled     bool
	Temperature float64
	MaxTokens   int
	TimeoutSec  int
}

// modelRows 读取全部模型（含 disabled；后台需要能重新启用）。
func (s *Server) modelRows() ([]wfModelRow, error) {
	rows, err := s.Admin2.DB.Query(`SELECT id,name,provider,model,base_url,api_key_env,api_key,temperature,max_tokens,timeout_seconds,enabled
		FROM wf_models ORDER BY enabled DESC, provider, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []wfModelRow{}
	for rows.Next() {
		var m wfModelRow
		var key string
		var en int
		if err := rows.Scan(&m.ID, &m.Name, &m.Provider, &m.Model, &m.BaseURL, &m.APIKeyEnv, &key,
			&m.Temperature, &m.MaxTokens, &m.TimeoutSec, &en); err != nil {
			return nil, err
		}
		m.HasAPIKey = strings.TrimSpace(key) != ""
		m.Enabled = en == 1
		out = append(out, m)
	}
	return out, rows.Err()
}

// writeModelCard 渲染一个模型编辑卡。
// 所有字段都用 label 包裹、full-width，避免旧表格 input 相互重叠；保存/试发固定在底部。
func writeModelCard(b *strings.Builder, m wfModelRow, cost float64, isNew bool) {
	keyEnv := strings.TrimSpace(m.APIKeyEnv)
	envSet := keyEnv != "" && os.Getenv(keyEnv) != ""
	envState := "未配置"
	envValue := keyEnv
	if keyEnv != "" && !config.ValidEnvName(keyEnv) {
		envState = "⚠️ 不是合法变量名（疑似把 Key 填进了 env 栏）；保存时会自动移到 API Key"
		envValue = ""
	} else if keyEnv != "" {
		if envSet {
			envState = "已设置（值不回显）"
		} else {
			envState = "变量名已填，但当前进程没有该环境变量"
		}
	}
	keyState := "未配置"
	if m.HasAPIKey && envSet {
		keyState = "来源：条目直填（DB，优先于 env）；值不回显"
	} else if m.HasAPIKey {
		keyState = "来源：条目直填（DB）；值不回显"
	} else if envSet {
		keyState = "来源：环境变量 " + keyEnv + "；值不回显"
	}
	status := `<span class="pp-badge ok">enabled</span>`
	if !m.Enabled {
		status = `<span class="pp-badge low">disabled</span>`
	}
	action := "新增模型"
	if !isNew {
		action = "保存模型"
	}
	probe := ""
	if !isNew {
		probe = fmt.Sprintf(`<button class="pp-btn ghost" type="button" data-pp-probe="%s" data-pp-probe-name="%s" data-pp-probe-provider="%s" data-pp-probe-model="%s" data-pp-probe-base="%s">试发（Probe，独立抽屉）</button>`,
			esc(m.ID), esc(m.Name), esc(m.Provider), esc(m.Model), esc(m.BaseURL))
	}
	fmt.Fprintf(b, `<form method="post" action="/admin/platform/ai/models/save" class="model-card">
<input type="hidden" name="id" value="%s">
<div class="model-head">
  <div><div class="model-name">%s</div><div class="pp-muted"><code>%s</code> · <code>%s</code> %s</div></div>
  <div class="model-meta">30 天成本 <b>%s</b> 元</div>
</div>
<div class="model-grid">
  <fieldset class="model-group model-basic"><legend>基础</legend><div class="model-fields">
    <label>名称<input class="pp-input" name="name" value="%s" placeholder="例如：智谱 GLM-5.3" required></label>
    <label>provider<input class="pp-input" name="provider" value="%s" placeholder="zhipu / deepseek / azure_openai …" required></label>
    <label>model<input class="pp-input" name="model" value="%s" placeholder="模型名；Azure 填部署名" required></label>
    <label class="wide">base_url<input class="pp-input" name="base_url" value="%s" placeholder="https://…（Azure 可留空走环境变量）"></label>
  </div></fieldset>
  <fieldset class="model-group model-auth"><legend>鉴权</legend><div class="model-fields">
    <label>API Key 环境变量<input class="pp-input" name="api_key_env" value="%s" placeholder="ZHIPU_API_KEY" autocomplete="off"><span class="model-hint">%s</span></label>
    <label>API Key（直接填，可留空）<input class="pp-input" type="password" name="api_key" value="" placeholder="%s" autocomplete="new-password"><span class="model-hint">%s</span></label>
    <label class="model-clear"><span>清除已存 API Key</span><input type="checkbox" name="api_key_clear" value="1"></label>
  </div></fieldset>
  <fieldset class="model-group model-params"><legend>参数</legend><div class="model-fields">
    <label>temperature<input class="pp-input" name="temperature" value="%.2f" inputmode="decimal"></label>
    <label>max_tokens<input class="pp-input" name="max_tokens" value="%d" inputmode="numeric"><span class="model-hint">0 = 按槽位预算</span></label>
    <label>timeout_seconds<input class="pp-input" name="timeout_seconds" value="%d" inputmode="numeric"></label>
  </div></fieldset>
  <fieldset class="model-group model-state"><legend>状态 / 成本</legend><div class="model-fields">
    <label>启用<select class="pp-input" name="enabled"><option value="1"%s>enabled</option><option value="0"%s>disabled</option></select></label>
    <label>30 天真实成本<span class="model-cost">%s 元</span></label>
    <label>模型 ID<span class="model-hint"><code>%s</code></span></label>
  </div></fieldset>
</div>
<div class="model-actions">
  <button class="pp-btn" type="submit">%s</button>
  %s
  <span class="pp-muted">保存后即时热更；Key 不会回显。</span>
</div>
</form>`,
		esc(m.ID), esc(orStr3(m.Name, "（未命名）")), esc(orStr3(m.Provider, "-")), esc(orStr3(m.Model, "-")), status,
		moneyF(cost), esc(m.Name), esc(m.Provider), esc(m.Model), esc(m.BaseURL),
		esc(envValue), esc(envState), esc(keyState), esc(keyState),
		m.Temperature, m.MaxTokens, m.TimeoutSec,
		map[bool]string{true: " selected", false: ""}[m.Enabled], map[bool]string{true: " selected", false: ""}[!m.Enabled],
		moneyF(cost), esc(m.ID), action, probe,
	)
}
