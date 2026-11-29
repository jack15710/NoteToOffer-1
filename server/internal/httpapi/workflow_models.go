// workflow_models.go — 模型参数库 + 节点→模型绑定（持久化，供热更新下发）。
package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/llm"
)

// hasColumn 判断表是否已有列（幂等 ALTER 用）。
func (s *Server) hasColumn(table, col string) bool {
	rows, err := s.Admin2.DB.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk) == nil && name == col {
			return true
		}
	}
	return false
}

// urlQuery 表单跳转消息转义
func urlQuery(v string) string { return url.QueryEscape(v) }

const wfModelsSeedVersion = "r135.1"

func (s *Server) ensureModelTables() {
	var stored string
	_ = s.Admin2.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, "wf.models.seed.version").Scan(&stored)
	if stored == wfModelsSeedVersion {
		return
	}
	if stored == "" {
		// 旧库无 marker：一次计数确认表/种子已存在且 api_key 列已补，避免 Neon 上 20+ 条 DDL/INSERT。
		var models, global int
		if err := s.Admin2.DB.QueryRow(`SELECT
			(SELECT COUNT(*) FROM wf_models),
			(SELECT COUNT(*) FROM wf_global_default)`).Scan(&models, &global); err == nil && models > 0 && global > 0 &&
			s.hasColumn("wf_models", "api_key") {
			_, _ = s.Admin2.DB.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
				ON CONFLICT(key) DO UPDATE SET value=excluded.value`, "wf.models.seed.version", wfModelsSeedVersion)
			return
		}
	}
	_, _ = s.Admin2.DB.Exec(`CREATE TABLE IF NOT EXISTS wf_models (
		id TEXT PRIMARY KEY,name TEXT NOT NULL,provider TEXT NOT NULL DEFAULT '',
		model TEXT NOT NULL,base_url TEXT NOT NULL DEFAULT '',api_key_env TEXT NOT NULL DEFAULT '',
		temperature REAL NOT NULL DEFAULT 0.7,max_tokens INTEGER NOT NULL DEFAULT 2048,
		timeout_seconds INTEGER NOT NULL DEFAULT 60,enabled INTEGER NOT NULL DEFAULT 1,
		updated_at TEXT NOT NULL DEFAULT '')`)
	_, _ = s.Admin2.DB.Exec(`CREATE TABLE IF NOT EXISTS wf_global_default (
		id INTEGER PRIMARY KEY CHECK (id=1),model_id TEXT NOT NULL DEFAULT '',updated_at TEXT NOT NULL DEFAULT '')`)
	// v9.15.3：模型行支持直接填 API Key（存 DB；界面不回显）。旧库需补列。
	if !s.hasColumn("wf_models", "api_key") {
		_, _ = s.Admin2.DB.Exec(`ALTER TABLE wf_models ADD COLUMN api_key TEXT NOT NULL DEFAULT ''`)
	}
	_, _ = s.Admin2.DB.Exec(`CREATE TABLE IF NOT EXISTS wf_node_models (
		node_id TEXT PRIMARY KEY,model_id TEXT NOT NULL,updated_at TEXT NOT NULL DEFAULT '')`)
	s.seedMainstreamModels()
	s.ensureDeepSeekGlobalDefault()
	// 旧 Profile 行与“智谱 ·”行重复，隐藏旧行（保留数据，便于回滚）
	_, _ = s.Admin2.DB.Exec(`UPDATE wf_models SET enabled=0 WHERE id LIKE 'wm_llmp_%'`)
	// r35：不在 seed 写死任何节点绑定。干净库默认全部继承 wf_global_default；
	// 已有库的 wf_node_models 保留（可能是用户绑定），后台用 override 徽章提示，不自动清。
	// 从既有 llm_profiles 初始化（幂等）
	_, _ = s.Admin2.DB.Exec(`INSERT INTO wf_models(id,name,provider,model,base_url,api_key_env,temperature,max_tokens,timeout_seconds,enabled,updated_at)
		SELECT 'wm_'||id,name,provider,model,base_url,api_key_env,temperature,max_tokens,timeout_seconds,1,datetime('now')
		FROM llm_profiles WHERE NOT EXISTS(SELECT 1 FROM wf_models WHERE wf_models.id='wm_'||llm_profiles.id)`)
	_, _ = s.Admin2.DB.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, "wf.models.seed.version", wfModelsSeedVersion)
}

// seedMainstreamModels 预置主流模型（幂等；key 留空由用户填 env）。
func (s *Server) seedMainstreamModels() {
	seeds := []struct{ name, prov, model, base, key string }{
		{"OpenAI · GPT-4.1", "openai", "gpt-4.1", "https://api.openai.com/v1", "OPENAI_API_KEY"},
		{"OpenAI · GPT-4.1 mini", "openai", "gpt-4.1-mini", "https://api.openai.com/v1", "OPENAI_API_KEY"},
		{"OpenAI · GPT-4o", "openai", "gpt-4o", "https://api.openai.com/v1", "OPENAI_API_KEY"},
		{"OpenAI · o4-mini", "openai", "o4-mini", "https://api.openai.com/v1", "OPENAI_API_KEY"},
		{"Anthropic · Claude Sonnet 4", "anthropic", "claude-sonnet-4-20250514", "https://api.anthropic.com", "ANTHROPIC_API_KEY"},
		{"Anthropic · Claude Opus 4", "anthropic", "claude-opus-4-20250514", "https://api.anthropic.com", "ANTHROPIC_API_KEY"},
		{"Anthropic · Claude Haiku 3.5", "anthropic", "claude-3-5-haiku-20241022", "https://api.anthropic.com", "ANTHROPIC_API_KEY"},
		{"火山方舟 · Doubao 1.5 Pro", "volcengine", "doubao-1-5-pro-32k-250115", "https://ark.cn-beijing.volces.com/api/v3", "ARK_API_KEY"},
		{"火山方舟 · Doubao 1.5 Lite", "volcengine", "doubao-1-5-lite-32k-250115", "https://ark.cn-beijing.volces.com/api/v3", "ARK_API_KEY"},
		{"火山方舟 · Doubao Seed 1.6", "volcengine", "doubao-seed-1-6-250615", "https://ark.cn-beijing.volces.com/api/v3", "ARK_API_KEY"},
		{"DeepSeek · Chat", "deepseek", "deepseek-chat", "https://api.deepseek.com/v1", "DEEPSEEK_API_KEY"},
		{"DeepSeek · Reasoner", "deepseek", "deepseek-reasoner", "https://api.deepseek.com/v1", "DEEPSEEK_API_KEY"},
		{"智谱 · GLM-5.3-Flash", "zhipu", "glm-5.3-flash", "https://open.bigmodel.cn/api/paas/v4", "ZHIPU_API_KEY"},
		{"智谱 · GLM-5.3", "zhipu", "glm-5.3", "https://open.bigmodel.cn/api/paas/v4", "ZHIPU_API_KEY"},
		{"智谱 · GLM-4.6", "zhipu", "glm-4.6", "https://open.bigmodel.cn/api/paas/v4", "ZHIPU_API_KEY"},
	}
	for _, x := range seeds {
		_, _ = s.Admin2.DB.Exec(`INSERT INTO wf_models(id,name,provider,model,base_url,api_key_env,temperature,max_tokens,timeout_seconds,enabled,updated_at)
			SELECT ?,?,?,?,?,?,0.7,0,60,1,datetime('now')
			WHERE NOT EXISTS(SELECT 1 FROM wf_models WHERE name=?)`,
			"wm_"+strings.NewReplacer(" ", "_", "·", "_").Replace(x.name), x.name, x.prov, x.model, x.base, x.key, x.name)
	}
}

func (s *Server) modelOptions() []struct{ ID, Name, Model string } {
	rows, _ := s.Admin2.DB.Query(`SELECT id,name,model FROM wf_models WHERE enabled=1 ORDER BY name`)
	out := []struct{ ID, Name, Model string }{}
	if rows != nil {
		for rows.Next() {
			var a, b, c string
			if rows.Scan(&a, &b, &c) == nil {
				out = append(out, struct{ ID, Name, Model string }{a, b, c})
			}
		}
		rows.Close()
	}
	return out
}

func (s *Server) hasNodeOverride(slot string) bool {
	if s == nil || s.Admin2 == nil || s.Admin2.DB == nil || strings.TrimSpace(slot) == "" {
		return false
	}
	var n int
	_ = s.Admin2.DB.QueryRow(`SELECT COUNT(*) FROM wf_node_models WHERE UPPER(node_id)=?`, strings.ToUpper(slot)).Scan(&n)
	return n > 0
}

func (s *Server) boundModel(nodeID string) string {
	var mid string
	if err := s.Admin2.DB.QueryRow(`SELECT model_id FROM wf_node_models WHERE node_id=?`, nodeID).Scan(&mid); err != nil {
		return ""
	}
	var name string
	if err := s.Admin2.DB.QueryRow(`SELECT name FROM wf_models WHERE id=?`, mid).Scan(&name); err != nil {
		return mid
	}
	return name
}

func (s *Server) handleWorkflowModelsPage(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login?next=/admin/os/workflow", http.StatusFound)
		return
	}
	msg := ""
	if saved := strings.TrimSpace(r.URL.Query().Get("saved")); saved != "" {
		msg = "✅ 已保存：" + saved
	}
	s.renderModelsPage(w, r, msg)
}

func (s *Server) renderModelsPage(w http.ResponseWriter, r *http.Request, result string) {
	s.ensureModelTables()
	var b strings.Builder
	b.WriteString(`<div style="display:flex;gap:8px;margin-bottom:14px">`)
	for _, ln := range []struct{ k, label string }{{"resume", "简历优化"}, {"interview", "面试线"}, {"student", "学生线"}, {"models", "模型参数"}} {
		cls := "pp-nav-item"
		if ln.k == "models" {
			cls += " on"
		}
		fmt.Fprintf(&b, `<a class="%s" href="/admin/os/workflow?line=%s">%s</a>`, cls, ln.k, ln.label)
	}
	b.WriteString(`</div>`)
	if result != "" {
		fmt.Fprintf(&b, `<div class="pp-card"><h3>结果</h3><pre style="white-space:pre-wrap">%s</pre></div>`, html.EscapeString(result))
	}
	b.WriteString(`<div class="pp-card"><h3>模型库已合并</h3><div class="pp-muted">模型条目的新增/编辑/试发统一在「平台 → AI 模型与路由」；本旧页只保留兼容入口，不再提供嵌套表格 form。</div><div style="margin-top:8px"><a class="pp-btn" href="/admin/platform/ai">打开 AI 模型与路由 →</a></div></div>`)
	s.writeAdminShell(w, "workflow", "模型参数", "模型库 + 节点绑定（持久化）", b.String())
}

// modelInput 模型库一行（新增/编辑共用；校验与落库分离，便于单测）。
type modelInput struct {
	ID          string
	Name        string
	Provider    string
	Model       string
	BaseURL     string
	KeyEnv      string
	Temperature float64
	MaxTokens   int
	TimeoutSec  int
	Enabled     int
}

// validateModelInput 新增/编辑校验（v9.15 P1-4）：
//   - 名称必填且不与其他行重名（大小写不敏感）；
//   - provider / model 必填（空 model 的条目无法路由，属于「配了也不通」）；
//   - 参数范围：temperature 0–2、max_tokens 0–200000（0=按槽位预算）、timeout 5–600 秒。
//
// existing = id → name（同 id 视为编辑自身，不报重名）。
func validateModelInput(in modelInput, existing map[string]string) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return fmt.Errorf("名称必填")
	}
	if strings.TrimSpace(in.Provider) == "" {
		return fmt.Errorf("provider 必填（openai / anthropic / zhipu / volcengine / deepseek …）")
	}
	if strings.TrimSpace(in.Model) == "" {
		return fmt.Errorf("model（供应商模型名）必填——空 model 的条目无法路由")
	}
	if in.Temperature < 0 || in.Temperature > 2 {
		return fmt.Errorf("temperature 需在 0–2（当前 %.2f）", in.Temperature)
	}
	if in.MaxTokens < 0 || in.MaxTokens > 200000 {
		return fmt.Errorf("max_tokens 需在 0–200000（0=按槽位预算；当前 %d）", in.MaxTokens)
	}
	if in.TimeoutSec < 5 || in.TimeoutSec > 600 {
		return fmt.Errorf("timeout_seconds 需在 5–600（当前 %d）", in.TimeoutSec)
	}
	for id, name := range existing {
		if id == in.ID {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(name), in.Name) {
			return fmt.Errorf("名称「%s」已存在（%s）——换个名字，或直接编辑那一行", in.Name, id)
		}
	}
	return nil
}

func (s *Server) handleWorkflowModelSave(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	s.ensureModelTables()
	_ = r.ParseForm()
	id := strings.TrimSpace(r.FormValue("id"))
	if id == "" {
		id = fmt.Sprintf("wm_%d", timeNowUnixNano())
	}
	in := modelInput{
		ID: id, Name: r.FormValue("name"), Provider: r.FormValue("provider"), Model: r.FormValue("model"),
		BaseURL: strings.TrimSpace(r.FormValue("base_url")), KeyEnv: strings.TrimSpace(r.FormValue("api_key_env")),
		Temperature: parseF(r.FormValue("temperature"), 0.7), MaxTokens: parseI(r.FormValue("max_tokens"), 0),
		TimeoutSec: parseI(r.FormValue("timeout_seconds"), 60), Enabled: parseI(r.FormValue("enabled"), 1),
	}
	existing := map[string]string{}
	if rows, err := s.Admin2.DB.Query(`SELECT id,name FROM wf_models`); err == nil {
		for rows.Next() {
			var rid, rname string
			if rows.Scan(&rid, &rname) == nil {
				existing[rid] = rname
			}
		}
		rows.Close()
	}
	if in.KeyEnv != "" && !config.ValidEnvName(in.KeyEnv) {
		w.WriteHeader(http.StatusBadRequest)
		s.handlePlatformAI(w, r, "❌ 保存失败：key env 必须是环境变量名（如 ZHIPU_API_KEY）；你填的看起来是 Key 本体——请改到「API Key」栏（出于安全不回显该值）")
		return
	}
	if verr := validateModelInput(in, existing); verr != nil {
		w.WriteHeader(http.StatusBadRequest)
		s.renderModelsPage(w, r, "❌ 保存失败："+verr.Error())
		return
	}
	_, err := s.Admin2.DB.Exec(`INSERT INTO wf_models(id,name,provider,model,base_url,api_key_env,temperature,max_tokens,timeout_seconds,enabled,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,datetime('now'))
		ON CONFLICT(id) DO UPDATE SET name=excluded.name,provider=excluded.provider,model=excluded.model,base_url=excluded.base_url,
		api_key_env=excluded.api_key_env,temperature=excluded.temperature,max_tokens=excluded.max_tokens,timeout_seconds=excluded.timeout_seconds,enabled=excluded.enabled,updated_at=datetime('now')`,
		in.ID, strings.TrimSpace(in.Name), strings.TrimSpace(in.Provider), strings.TrimSpace(in.Model), in.BaseURL, in.KeyEnv,
		in.Temperature, in.MaxTokens, in.TimeoutSec, in.Enabled)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		s.renderModelsPage(w, r, "❌ 落库失败："+err.Error())
		return
	}
	http.Redirect(w, r, "/admin/os/workflow?line=models&saved="+url.QueryEscape(strings.TrimSpace(in.Name)), http.StatusFound)
}

func (s *Server) handleWorkflowBind(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	s.ensureModelTables()
	_ = r.ParseForm()
	node, model := r.FormValue("node_id"), r.FormValue("model_id")
	line := r.FormValue("line")
	before := s.bindingsSnapshot()
	if node != "" && model == "" {
		// v9.15.3：选择「继承全局默认」= 清除该节点的显式绑定
		_, _ = s.Admin2.DB.Exec(`DELETE FROM wf_node_models WHERE node_id=?`, node)
		s.modelAudit("model_node_override_clear", "wf_node_models:"+node, before, s.bindingsSnapshot())
		http.Redirect(w, r, "/admin/platform/flow?line="+line+"&msg="+urlQuery("已清除 "+node+" 的显式绑定，回落到全局默认"), http.StatusFound)
		return
	}
	if node != "" && model != "" {
		// v9.15.3：绑定必须指向真实存在的条目——否则 resolveRoute 的 JOIN 落空，
		// 静默回退全局默认（「绑了 A 却跑 B」）。
		var exists int
		_ = s.Admin2.DB.QueryRow(`SELECT COUNT(*) FROM wf_models WHERE id=? AND enabled=1`, model).Scan(&exists)
		if exists == 0 {
			WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "模型条目不存在或已禁用："+model+"（请先在模型库创建/启用，再绑定）")
			return
		}
		_, _ = s.Admin2.DB.Exec(`INSERT INTO wf_node_models(node_id,model_id,updated_at) VALUES(?,?,datetime('now'))
			ON CONFLICT(node_id) DO UPDATE SET model_id=excluded.model_id,updated_at=datetime('now')`, node, model)
		s.modelAudit("model_node_override_set", "wf_node_models:"+node, before, s.bindingsSnapshot())
	}
	http.Redirect(w, r, "/admin/os/workflow?line="+r.FormValue("line"), http.StatusFound)
}

func parseF(v string, def float64) float64 {
	var f float64
	_, err := fmt.Sscanf(v, "%f", &f)
	if err != nil {
		return def
	}
	return f
}
func parseI(v string, def int) int {
	var i int
	_, err := fmt.Sscanf(v, "%d", &i)
	if err != nil {
		return def
	}
	return i
}
func timeNowUnixNano() int64 { return timeNow().UnixNano() }

func timeNow() time.Time { return time.Now() }

// testModel 试发：固定问句，返回模型回复（anthropic 走 messages，其余 OpenAI 兼容）。
func (s *Server) testModel(id string) (string, error) {
	var name, prov, model, base, keyEnv, apiKey string
	if err := s.Admin2.DB.QueryRow(`SELECT name,provider,model,base_url,api_key_env,api_key FROM wf_models WHERE id=?`, id).Scan(&name, &prov, &model, &base, &keyEnv, &apiKey); err != nil {
		return "", fmt.Errorf("模型不存在: %w", err)
	}
	key := ""
	if keyEnv != "" {
		key = strings.TrimSpace(osGetenv(keyEnv))
	}
	if key == "" {
		key = strings.TrimSpace(apiKey)
	}
	if key == "" {
		return "", fmt.Errorf("该模型没有 Key：在模型行「API Key」栏填一个，或在服务器环境设置 %s", orDefaultStr(keyEnv, "对应的环境变量"))
	}
	q := "你好，你是哪个模型？你知道你的版本号么？"
	start := timeNow()
	var body map[string]any
	url := strings.TrimRight(base, "/") + "/chat/completions"
	headers := map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + key}
	if prov == "anthropic" || strings.Contains(strings.ToLower(base), "anthropic") {
		url = strings.TrimRight(base, "/") + "/v1/messages"
		headers = map[string]string{"Content-Type": "application/json", "x-api-key": key, "anthropic-version": "2023-06-01"}
		body = map[string]any{"model": model, "max_tokens": 300, "messages": []map[string]string{{"role": "user", "content": q}}}
	} else {
		body = map[string]any{"model": model, "messages": []map[string]string{{"role": "user", "content": q}}, "max_tokens": 300, "stream": false}
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	hc := &http.Client{Timeout: 60 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("请求失败: %w", err)
	}
	defer resp.Body.Close()
	rb, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	ms := timeNow().Sub(start).Milliseconds()
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(rb[:min(len(rb), 300)]))
	}
	var text string
	if prov == "anthropic" {
		var r struct {
			Content []struct{ Text string } `json:"content"`
		}
		_ = json.Unmarshal(rb, &r)
		for _, c := range r.Content {
			text += c.Text
		}
	} else {
		var r struct {
			Choices []struct{ Message struct{ Content string } } `json:"choices"`
		}
		_ = json.Unmarshal(rb, &r)
		if len(r.Choices) > 0 {
			text = r.Choices[0].Message.Content
		}
	}
	if strings.TrimSpace(text) == "" {
		text = strings.TrimSpace(string(rb))
	}
	return fmt.Sprintf("模型 %s（%s）\n耗时 %d ms\n\n%s", name, model, ms, text), nil
}

func osGetenv(k string) string { return os.Getenv(k) }

func (s *Server) handleWorkflowModelTest(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	out, err := s.testModel(r.FormValue("id"))
	if err != nil {
		out = "❌ " + err.Error()
	}
	s.renderModelsPage(w, r, out)
}

// bindingsSnapshot 当前 wf_node_models 全量快照（审计/回滚证据，不含 Key/模型正文）。
func (s *Server) bindingsSnapshot() string {
	out := []map[string]string{}
	if s.Admin2 != nil && s.Admin2.DB != nil {
		if rows, err := s.Admin2.DB.Query(`SELECT node_id,model_id,updated_at FROM wf_node_models ORDER BY node_id`); err == nil {
			for rows.Next() {
				var node, model, at string
				if rows.Scan(&node, &model, &at) == nil {
					out = append(out, map[string]string{"node_id": node, "model_id": model, "updated_at": at})
				}
			}
			rows.Close()
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func (s *Server) modelAudit(action, target, before, after string) {
	if s == nil || s.Admin2 == nil || s.Admin2.DB == nil {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.Admin2.DB.Exec(`INSERT INTO admin_audit(admin_id,action,target,before_json,after_json,created_at)
		VALUES('admin',?,?,?,?,?)`, action, target, before, after, now)
}

// clearNodeOverrides 幂等清除 wf_node_models；before_json 保留旧绑定，供按审计手工回绑。
func (s *Server) clearNodeOverrides(reason string) (int, error) {
	before := s.bindingsSnapshot()
	res, err := s.Admin2.DB.Exec(`DELETE FROM wf_node_models`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	after := s.bindingsSnapshot()
	s.modelAudit("model_node_overrides_clear", "wf_node_models:"+reason, before, after)
	return int(n), nil
}

// adminReturnTo 后台表单动作完成后的回跳地址（r43a）：hidden return_to 优先，其次 Referer 的 path。
// 只允许站内 /admin/ 前缀（防 open redirect：绝对 URL / 协议相对 //host / 反斜杠 / .. 一律拒绝）。
// 都不合法 → 返回 ""，调用方回落到默认页。
func adminReturnTo(r *http.Request) string {
	if v := strings.TrimSpace(r.FormValue("return_to")); v != "" {
		if p, ok := safeAdminPath(v); ok {
			return p
		}
	}
	ref := strings.TrimSpace(r.Header.Get("Referer"))
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	// Referer 的 host 可能因反代/端口与当前请求不同；只取 path+query，且必须是 /admin/。
	if p, ok := safeAdminPath(u.RequestURI()); ok {
		return p
	}
	return ""
}

// safeAdminPath 校验并归一为「站内 /admin/ 路径（可带 query）」；不合法返回 ok=false。
func safeAdminPath(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "\\\r\n\t") {
		return "", false
	}
	u, err := url.Parse(s)
	if err != nil || u.IsAbs() || u.Host != "" || u.Scheme != "" {
		return "", false // 绝对 URL / //evil.com 一律拒绝
	}
	p := u.Path
	if !strings.HasPrefix(p, "/admin/") || strings.Contains(p, "..") {
		return "", false
	}
	if u.RawQuery != "" {
		return p + "?" + u.RawQuery, true
	}
	return p, true
}

// handleWorkflowGlobalDefault 唯一的「全局默认绑定」：所有业务线共用，存 DB（热更）。
// 改这里 = 未单独绑定节点统一走该模型；逐节点绑定仍可覆盖，页面会提示数量并可同时清除。
func (s *Server) handleWorkflowGlobalDefault(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	s.ensureModelTables()
	_ = r.ParseForm()
	line := r.FormValue("line")
	if line == "" {
		line = "resume"
	}
	model := strings.TrimSpace(r.FormValue("model_id"))
	if model == "" {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "请选择模型")
		return
	}
	var exists int
	_ = s.Admin2.DB.QueryRow(`SELECT COUNT(*) FROM wf_models WHERE id=? AND enabled=1`, model).Scan(&exists)
	if exists == 0 {
		WriteErr(w, http.StatusBadRequest, CodeConfigInvalid, "模型条目不存在或已禁用："+model)
		return
	}
	beforeGlobal := ""
	_ = s.Admin2.DB.QueryRow(`SELECT COALESCE(model_id,'') FROM wf_global_default WHERE id=1`).Scan(&beforeGlobal)
	_, _ = s.Admin2.DB.Exec(`INSERT INTO wf_global_default(id,model_id,updated_at) VALUES(1,?,datetime('now'))
		ON CONFLICT(id) DO UPDATE SET model_id=excluded.model_id,updated_at=datetime('now')`, model)
	afterGlobal := ""
	_ = s.Admin2.DB.QueryRow(`SELECT COALESCE(model_id,'') FROM wf_global_default WHERE id=1`).Scan(&afterGlobal)
	s.modelAudit("model_global_default_set", "wf_global_default", `{"model_id":"`+beforeGlobal+`"}`, `{"model_id":"`+afterGlobal+`"}`)
	name, prov, mdl, _ := s.dbModelInfo(model)
	msg := fmt.Sprintf("全局默认已切到 %s（%s/%s）", name, prov, mdl)
	if r.FormValue("clear_overrides") == "1" {
		n, cerr := s.clearNodeOverrides("global-default-set")
		if cerr != nil {
			msg += "；但清除节点覆盖失败：" + cerr.Error()
		} else {
			msg += fmt.Sprintf("；已清除 %d 个节点覆盖（旧绑定写入审计 before_json）", n)
		}
	} else {
		var n int
		_ = s.Admin2.DB.QueryRow(`SELECT COUNT(*) FROM wf_node_models`).Scan(&n)
		if n > 0 {
			msg += fmt.Sprintf("；注意：%d 个节点仍使用独立绑定，不跟随全局默认（页面可清除）", n)
		} else {
			msg += "；所有节点继承全局默认"
		}
	}
	// r43a：优先回原页面（AI 页 / 数据流页），不再固定跳 flow。msg 统一带上。
	target := adminReturnTo(r)
	if target == "" {
		target = "/admin/platform/flow?line=" + line
	}
	sep := "?"
	if strings.Contains(target, "?") {
		sep = "&"
	}
	http.Redirect(w, r, target+sep+"msg="+urlQuery(msg), http.StatusFound)
}

// handleWorkflowClearBindings 清除全部逐节点绑定（回到唯一全局默认）。幂等、写审计。
func (s *Server) handleWorkflowClearBindings(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	_ = r.ParseForm()
	line := r.FormValue("line")
	if line == "" {
		line = "resume"
	}
	n, err := s.clearNodeOverrides("manual-clear")
	if err != nil {
		http.Redirect(w, r, "/admin/platform/flow?line="+line+"&err="+urlQuery(err.Error()), http.StatusFound)
		return
	}
	msg := fmt.Sprintf("已清除 %d 个节点覆盖，全部回落全局默认；旧绑定已写入 admin_audit", n)
	if n == 0 {
		msg = "当前没有节点覆盖（幂等操作，未删除任何内容）"
	}
	http.Redirect(w, r, "/admin/platform/flow?line="+line+"&msg="+urlQuery(msg), http.StatusFound)
}

// SSE：把 llm 的流式增量推到浏览器（圆桌直播/管理台试跑用）。
// v9.14：不再只塞一个没人用的 {"prompt":...} —— 按槽位声明的 variables 注入试跑样值，
// 否则 ${qa_pairs}/${resume_text} 全空，模型会花 60-90 秒解释「模板变量未被填充」。
func (s *Server) handleWorkflowStream(w http.ResponseWriter, r *http.Request) {
	if !s.osAuthed(r) {
		http.Redirect(w, r, "/admin/os/login", http.StatusFound)
		return
	}
	slot := r.URL.Query().Get("slot")
	if slot == "" {
		http.Error(w, "缺 slot", 400)
		return
	}
	fl, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no") // 反代不缓冲（否则浏览器拿不到增量）
	ctx := llm.WithStream(r.Context(), func(d string) {
		b, _ := json.Marshal(map[string]string{"delta": d})
		fmt.Fprintf(w, "data: %s\n\n", b)
		if fl != nil {
			fl.Flush()
		}
	})
	vars := s.slotSampleVars(slot)
	var out map[string]any
	err := s.LLM.CompleteJSON(ctx, "admin-stream", slot, vars, &out)
	if err != nil {
		b, _ := json.Marshal(map[string]string{"error": err.Error()})
		fmt.Fprintf(w, "data: %s\n\n", b)
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	if fl != nil {
		fl.Flush()
	}
}

// slotSampleVars 试跑样值：只填槽位声明过的变量（保持 prompt 原样，不伪造生产数据）。
func (s *Server) slotSampleVars(slot string) map[string]string {
	sample := map[string]string{
		"qa_pairs":          "[1] qid=q1\n问：讲讲一次你主导的重构\n答：把掉单率从千分之三压到万分之五，AB 实验两周，每周 20 万样本。",
		"batch_size":        "1",
		"resume_text":       "张三，5 年后端，Go/微服务；主导中台改造，QPS 提升 5 倍，带过 2 人小组。",
		"resume_snapshot":   "张三，5 年后端，Go/微服务；主导中台改造，QPS 提升 5 倍。",
		"jd_text":           "资深后端工程师：精通 Go、分布式、高并发，负责核心链路稳定性。",
		"jd_snapshot":       "资深后端：Go、分布式、高并发。",
		"intent":            "后端工程师",
		"direction":         "后端工程师",
		"position":          "后端工程师",
		"seat":              "ruth",
		"seat_name":         "Ruth · 守门人",
		"seat_role_desc":    "全景初筛：项目/产出/基本技能/年限/硬性条件",
		"seat_charter":      "全景初筛：项目/产出/基本技能/年限/硬性条件",
		"tier":              "mid",
		"session_type":      "standard",
		"persona_directive": "温和引导：先给结构再追问细节。",
		"transcript":        "问：讲讲一次你主导的重构\n答：把掉单率从千分之三压到万分之五，AB 实验两周。",
		"question_count":    "1",
		"scene_tip":         "混合出题：简历深挖 + 行为面 + 方向职责。",
		"scene_eval_tip":    "全维度均衡评估。",
		"expected_signals":  "量化结果、个人动作边界",
		// S11/S12 深挖线的变量形状（与 deepdig/s11Vars 同形：manifest 以简历原文承载）
		"resume":       "张三\n5 年后端工程师（支付中台）\n- 主导退款链路重构，掉单率千分之三 → 万分之五，QPS 从 2k 到 10k\n- 带 2 人小组，负责 CI/CD 与容量评估",
		"manifest":     "resume:\n张三\n5 年后端工程师（支付中台）\n- 主导退款链路重构，掉单率千分之三 → 万分之五，QPS 从 2k 到 10k\n- 带 2 人小组，负责 CI/CD 与容量评估",
		"profile":      "主方向：后端工程师",
		"prior":        "（无历史评分）",
		"prior_scores": "（无历史评分）",
		"fingerprint":  "Go、微服务、高并发、支付、CI/CD",
	}
	vars := map[string]string{}
	if sl := s.Cfg.Slot(strings.ToUpper(slot)); sl != nil {
		for _, v := range sl.Variables {
			if x, ok := sample[v]; ok {
				vars[v] = x
			} else {
				vars[v] = "（试跑样值）"
			}
		}
	}
	if len(vars) == 0 {
		vars["prompt"] = "请用一句话自我介绍"
	}
	return vars
}

// orDefaultStr 空值兜底（仅用于提示文案）。
func orDefaultStr(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

// ensureDeepSeekGlobalDefault 启动时若全局默认未设置，自动写 DeepSeek Chat（已存在不覆盖）。
func (s *Server) ensureDeepSeekGlobalDefault() {
	if s == nil || s.Admin2 == nil || s.Admin2.DB == nil {
		return
	}
	var cur string
	if err := s.Admin2.DB.QueryRow(`SELECT COALESCE(model_id,'') FROM wf_global_default WHERE id=1`).Scan(&cur); err == nil && strings.TrimSpace(cur) != "" {
		return
	}
	var n int
	_ = s.Admin2.DB.QueryRow(`SELECT COUNT(1) FROM wf_models WHERE id='wm_DeepSeek___Chat' AND enabled=1`).Scan(&n)
	if n == 0 {
		return
	}
	_, err := s.Admin2.DB.Exec(`INSERT INTO wf_global_default(id,model_id,updated_at) VALUES(1,'wm_DeepSeek___Chat',datetime('now'))
		ON CONFLICT(id) DO UPDATE SET model_id=excluded.model_id,updated_at=excluded.updated_at
		WHERE COALESCE(wf_global_default.model_id,'')=''`)
	if err == nil {
		log.Printf("[llm] 全局默认模型为空，已自动设为 wm_DeepSeek___Chat")
	}
}
