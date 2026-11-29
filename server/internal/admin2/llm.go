// llm.go — LLM Profiles / 路由 / 成本上限（12 §5）。
// 执行层仍走 internal/llm；本域只负责「可配置的路由决策」与「成本归因账本」。
package admin2

import (
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"time"
)

// Profile LLM 档案（provider/model/温度/兜底/成本上限）。
type Profile struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Provider          string   `json:"provider"`
	BaseURL           string   `json:"base_url"`
	APIKeyEnv         string   `json:"api_key_env"`
	APIKeyMask        string   `json:"api_key_mask"`
	Model             string   `json:"model"`
	Temperature       float64  `json:"temperature"`
	MaxTokens         int      `json:"max_tokens"`
	TimeoutSeconds    int      `json:"timeout_seconds"`
	Fallback          []string `json:"fallback"`
	CostCapUSD        float64  `json:"cost_cap_usd"`
	DailyBudgetUSD    float64  `json:"daily_budget_usd"`
	AllowedTasks      []string `json:"allowed_tasks"`
	JSONSchema        string   `json:"json_schema"`
	ExternalRetrieval bool     `json:"external_retrieval"`
	Status            string   `json:"status"`
	CreatedAt         string   `json:"created_at"`
	UpdatedAt         string   `json:"updated_at"`
}

// Route 路由（task_type + audience + platform + language + campaign → profile）。
type Route struct {
	ID        string `json:"id"`
	TaskType  string `json:"task_type"`
	Audience  string `json:"audience"`
	Platform  string `json:"platform"`
	Language  string `json:"language"`
	Campaign  string `json:"campaign"`
	ProfileID string `json:"profile_id"`
	Weight    int    `json:"weight"`
	Priority  int    `json:"priority"`
	Enabled   bool   `json:"enabled"`
	UpdatedAt string `json:"updated_at"`
}

// SeedLLM 预置 3 个 profile + 6 条路由（幂等：按 name 判重）。
func (s *Service) SeedLLM() (int, error) {
	now := s.nowStr()
	profiles := []Profile{
		{ID: "llmp_student_flash", Name: "Student Coach · flash", Provider: "zhipu",
			BaseURL: "https://open.bigmodel.cn/api/paas/v4", APIKeyEnv: "ZHIPU_API_KEY", Model: "glm-5.3-flash",
			Temperature: 0.4, MaxTokens: 2048, TimeoutSeconds: 60, CostCapUSD: 0.002, DailyBudgetUSD: 5,
			AllowedTasks: []string{"student_direction", "student_path", "student_activity", "student_course"},
			Status:       "active"},
		{ID: "llmp_growth_content", Name: "Growth Content · flash", Provider: "zhipu",
			BaseURL: "https://open.bigmodel.cn/api/paas/v4", APIKeyEnv: "ZHIPU_API_KEY", Model: "glm-5.3-flash",
			Temperature: 0.7, MaxTokens: 3000, TimeoutSeconds: 90, CostCapUSD: 0.01, DailyBudgetUSD: 8,
			AllowedTasks: []string{"growth_content", "growth_inbox"}, Status: "active"},
		{ID: "llmp_quality", Name: "Quality · flagship", Provider: "zhipu",
			BaseURL: "https://open.bigmodel.cn/api/paas/v4", APIKeyEnv: "ZHIPU_API_KEY", Model: "glm-5.3",
			Temperature: 0.3, MaxTokens: 8192, TimeoutSeconds: 180, CostCapUSD: 0.05, DailyBudgetUSD: 20,
			AllowedTasks: []string{"student_resume", "interview_final"}, Status: "active"},
	}
	n := 0
	for _, p := range profiles {
		var id string
		if err := s.DB.QueryRow(`SELECT id FROM llm_profiles WHERE name=?`, p.Name).Scan(&id); err == nil && id != "" {
			continue
		}
		fb, _ := json.Marshal([]string{})
		tasks, _ := json.Marshal(p.AllowedTasks)
		if _, err := s.DB.Exec(`INSERT INTO llm_profiles
			(id,name,provider,base_url,api_key_env,api_key_mask,model,temperature,max_tokens,timeout_seconds,
			 fallback_json,cost_cap_usd,daily_budget_usd,allowed_tasks_json,json_schema,external_retrieval,status,created_at,updated_at)
			VALUES(?,?,?,?,?,'',?,?,?,?,?,?,?,?,'',0,?,?,?)`,
			p.ID, p.Name, p.Provider, p.BaseURL, p.APIKeyEnv, p.Model, p.Temperature, p.MaxTokens, p.TimeoutSeconds,
			string(fb), p.CostCapUSD, p.DailyBudgetUSD, string(tasks), p.Status, now, now); err != nil {
			return n, err
		}
		n++
	}
	// v9.15.2：单次 cap 标准（0.002 / 0.01 / 0.05 USD）——cap 是单次预算，不是单价。
	for _, kv := range [][2]any{{"llmp_student_flash", 0.002}, {"llmp_growth_content", 0.01}, {"llmp_quality", 0.05}} {
		_, _ = s.DB.Exec(`UPDATE llm_profiles SET cost_cap_usd=? WHERE id=?`, kv[1], kv[0])
	}
	routes := []Route{
		{ID: "llmr_student_direction", TaskType: "student_direction", Audience: "student", ProfileID: "llmp_student_flash", Weight: 100},
		{ID: "llmr_student_path", TaskType: "student_path", Audience: "student", ProfileID: "llmp_student_flash", Weight: 100},
		{ID: "llmr_student_activity", TaskType: "student_activity", Audience: "student", ProfileID: "llmp_student_flash", Weight: 100},
		{ID: "llmr_student_course", TaskType: "student_course", Audience: "student", ProfileID: "llmp_student_flash", Weight: 100},
		{ID: "llmr_growth_content", TaskType: "growth_content", Audience: "ops", ProfileID: "llmp_growth_content", Weight: 80},
		{ID: "llmr_growth_content_alt", TaskType: "growth_content", Audience: "ops", ProfileID: "llmp_student_flash", Weight: 20},
		{ID: "llmr_growth_inbox", TaskType: "growth_inbox", Audience: "ops", ProfileID: "llmp_growth_content", Weight: 100},
	}
	for _, r := range routes {
		if _, err := s.DB.Exec(`INSERT INTO llm_routes
			(id,task_type,audience,platform,language,campaign,profile_id,weight,priority,enabled,updated_at)
			VALUES(?,?,?,'all','all','',?,?,0,1,?)
			ON CONFLICT(id) DO NOTHING`,
			r.ID, r.TaskType, r.Audience, r.ProfileID, r.Weight, now); err != nil {
			return n, err
		}
	}
	return n, nil
}

// Profiles 档案列表（密钥只回掩码）。
func (s *Service) Profiles() ([]Profile, error) {
	rows, err := s.DB.Query(`SELECT id,name,provider,base_url,api_key_env,api_key_mask,model,temperature,max_tokens,
		timeout_seconds,fallback_json,cost_cap_usd,daily_budget_usd,allowed_tasks_json,json_schema,external_retrieval,
		status,created_at,updated_at FROM llm_profiles ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Profile{}
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func scanProfile(sc scanner) (Profile, error) {
	var p Profile
	var fb, tasks string
	var ext int
	if err := sc.Scan(&p.ID, &p.Name, &p.Provider, &p.BaseURL, &p.APIKeyEnv, &p.APIKeyMask, &p.Model,
		&p.Temperature, &p.MaxTokens, &p.TimeoutSeconds, &fb, &p.CostCapUSD, &p.DailyBudgetUSD, &tasks,
		&p.JSONSchema, &ext, &p.Status, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return p, err
	}
	_ = json.Unmarshal([]byte(fb), &p.Fallback)
	_ = json.Unmarshal([]byte(tasks), &p.AllowedTasks)
	p.ExternalRetrieval = ext == 1
	if p.Fallback == nil {
		p.Fallback = []string{}
	}
	if p.AllowedTasks == nil {
		p.AllowedTasks = []string{}
	}
	return p, nil
}

// CreateProfile 新建档案（api_key 永不回显，只存掩码）。
func (s *Service) CreateProfile(p Profile) (*Profile, error) {
	if p.Name == "" || p.Provider == "" || p.Model == "" {
		return nil, Err("BAD_REQUEST", "name/provider/model 必填")
	}
	if p.Temperature < 0 || p.Temperature > 2 {
		return nil, Err("BAD_REQUEST", "temperature 必须在 0–2")
	}
	if p.MaxTokens <= 0 {
		p.MaxTokens = 2048
	}
	if p.TimeoutSeconds <= 0 {
		p.TimeoutSeconds = 90
	}
	if p.ID == "" {
		p.ID = newID("llmp_")
	}
	fb, _ := json.Marshal(p.Fallback)
	tasks, _ := json.Marshal(p.AllowedTasks)
	ext := 0
	if p.ExternalRetrieval {
		ext = 1
	}
	now := s.nowStr()
	if _, err := s.DB.Exec(`INSERT INTO llm_profiles
		(id,name,provider,base_url,api_key_env,api_key_mask,model,temperature,max_tokens,timeout_seconds,
		 fallback_json,cost_cap_usd,daily_budget_usd,allowed_tasks_json,json_schema,external_retrieval,status,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.ID, p.Name, p.Provider, p.BaseURL, p.APIKeyEnv, maskKey(p.APIKeyMask), p.Model, p.Temperature, p.MaxTokens,
		p.TimeoutSeconds, string(fb), p.CostCapUSD, p.DailyBudgetUSD, string(tasks), p.JSONSchema, ext, "active", now, now); err != nil {
		return nil, err
	}
	return s.Profile(p.ID)
}

// Profile 单个档案。
func (s *Service) Profile(id string) (*Profile, error) {
	row := s.DB.QueryRow(`SELECT id,name,provider,base_url,api_key_env,api_key_mask,model,temperature,max_tokens,
		timeout_seconds,fallback_json,cost_cap_usd,daily_budget_usd,allowed_tasks_json,json_schema,external_retrieval,
		status,created_at,updated_at FROM llm_profiles WHERE id=?`, id)
	p, err := scanProfile(row)
	if err == sql.ErrNoRows {
		return nil, Err("NOT_FOUND", "profile 不存在")
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// Routes 路由列表。
func (s *Service) Routes() ([]Route, error) {
	rows, err := s.DB.Query(`SELECT id,task_type,audience,platform,language,campaign,profile_id,weight,priority,enabled,updated_at
		FROM llm_routes ORDER BY task_type,priority DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Route{}
	for rows.Next() {
		var r Route
		var en int
		if err := rows.Scan(&r.ID, &r.TaskType, &r.Audience, &r.Platform, &r.Language, &r.Campaign,
			&r.ProfileID, &r.Weight, &r.Priority, &en, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Enabled = en == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpsertRoute 新建/更新路由。
func (s *Service) UpsertRoute(r Route) (*Route, error) {
	if r.TaskType == "" || r.ProfileID == "" {
		return nil, Err("BAD_REQUEST", "task_type 与 profile_id 必填")
	}
	if _, err := s.Profile(r.ProfileID); err != nil {
		return nil, err
	}
	if r.Audience == "" {
		r.Audience = "all"
	}
	if r.Platform == "" {
		r.Platform = "all"
	}
	if r.Language == "" {
		r.Language = "all"
	}
	if r.Weight <= 0 {
		r.Weight = 100
	}
	if r.ID == "" {
		r.ID = newID("llmr_")
	}
	en := 0
	if r.Enabled {
		en = 1
	}
	_, err := s.DB.Exec(`INSERT INTO llm_routes
		(id,task_type,audience,platform,language,campaign,profile_id,weight,priority,enabled,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET task_type=excluded.task_type,audience=excluded.audience,platform=excluded.platform,
		 language=excluded.language,campaign=excluded.campaign,profile_id=excluded.profile_id,weight=excluded.weight,
		 priority=excluded.priority,enabled=excluded.enabled,updated_at=excluded.updated_at`,
		r.ID, r.TaskType, r.Audience, r.Platform, r.Language, r.Campaign, r.ProfileID, r.Weight, r.Priority, en, s.nowStr())
	if err != nil {
		return nil, err
	}
	s.audit("admin", "llm_route_upsert", r.ID, mustJSON(r))
	return &r, nil
}

// ResolveLLM 路由决策：task+audience+platform+language+campaign → profile。
// unitKey 决定加权选择（同一 unit 稳定命中同一 profile，便于 A/B 与缓存）。
// 预算超限 → LLM_BUDGET_EXCEEDED；无路由 → LLM_ROUTE_MISSING。
func (s *Service) ResolveLLM(taskType, audience, platform, language, campaign, unitKey string) (*Profile, *Route, error) {
	if audience == "" {
		audience = "all"
	}
	if platform == "" {
		platform = "all"
	}
	if language == "" {
		language = "all"
	}
	rows, err := s.DB.Query(`SELECT id,task_type,audience,platform,language,campaign,profile_id,weight,priority,enabled,updated_at
		FROM llm_routes WHERE task_type=? AND enabled=1 ORDER BY priority DESC, id`, taskType)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	type cand struct {
		r      Route
		weight int
	}
	var cands []cand
	for rows.Next() {
		var r Route
		var en int
		if err := rows.Scan(&r.ID, &r.TaskType, &r.Audience, &r.Platform, &r.Language, &r.Campaign,
			&r.ProfileID, &r.Weight, &r.Priority, &en, &r.UpdatedAt); err != nil {
			return nil, nil, err
		}
		if matchDim(r.Audience, audience) && matchDim(r.Platform, platform) &&
			matchDim(r.Language, language) && (r.Campaign == "" || r.Campaign == campaign) {
			cands = append(cands, cand{r: r, weight: r.Weight})
		}
	}
	if len(cands) == 0 {
		return nil, nil, Err("LLM_ROUTE_MISSING", "没有匹配的 LLM 路由（task="+taskType+"）")
	}
	total := 0
	for _, c := range cands {
		total += c.weight
	}
	h := sha256.Sum256([]byte(taskType + "|" + unitKey))
	pos := int(binary.BigEndian.Uint32(h[:4])) % total
	picked := cands[0]
	for _, c := range cands {
		if pos < c.weight {
			picked = c
			break
		}
		pos -= c.weight
	}
	prof, err := s.Profile(picked.r.ProfileID)
	if err != nil {
		return nil, nil, err
	}
	if prof.Status != "active" {
		return nil, nil, Err("LLM_ROUTE_MISSING", "路由指向的 profile 未启用: "+prof.ID)
	}
	if prof.DailyBudgetUSD > 0 && s.SpendToday(prof.ID) >= prof.DailyBudgetUSD {
		return nil, nil, Err("LLM_BUDGET_EXCEEDED", "LLM 日预算已用尽: "+prof.Name)
	}
	return prof, &picked.r, nil
}

func matchDim(rule, want string) bool {
	return rule == "" || rule == "all" || rule == want
}

// SpendToday 某 profile 今日成本（USD；按 route 归因）。
func (s *Service) SpendToday(profileID string) float64 {
	day := time.Now().UTC().Format("2006-01-02")
	var v float64
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(cost_usd_real),0) FROM llm_calls
		WHERE route_id IN (SELECT id FROM llm_routes WHERE profile_id=?) AND created_at>=?`, profileID, day).Scan(&v)
	return v
}

// RecordLLMCall 记一次调用（带 feature/campaign/route 归因 + 成本）。
func (s *Service) RecordLLMCall(accountID, slot, feature, campaignID, routeID, model string,
	tokensIn, tokensOut int, latencyMs int64, costUSD float64, ok bool, errMsg string) error {
	if slot == "" {
		slot = "G?"
	}
	okInt := 0
	if ok {
		okInt = 1
	}
	_, err := s.DB.Exec(`INSERT INTO llm_calls
		(account_id,slot,prompt_version,supplier,tokens_in,tokens_out,latency_ms,cost_usd,ok,trace_id,created_at,
		 feature,campaign_id,route_id,cost_usd_real)
		VALUES(?,?,0,?,?,?,?,?,?,?,?,?,?,?,?)`,
		accountID, slot, model, tokensIn, tokensOut, latencyMs, costUSD, okInt, "growth:"+errMsg,
		time.Now().UTC().Format(time.RFC3339), feature, campaignID, routeID, costUSD)
	return err
}

// LLMUsage 成本看板（按 feature/route 聚合）。
func (s *Service) LLMUsage() ([]map[string]any, error) {
	rows, err := s.DB.Query(`SELECT COALESCE(NULLIF(feature,''),'uncategorized'), COUNT(1), SUM(cost_usd_real),
		SUM(CASE WHEN ok=0 THEN 1 ELSE 0 END) FROM llm_calls
		WHERE created_at>=? GROUP BY 1 ORDER BY 3 DESC`,
		time.Now().UTC().AddDate(0, 0, -30).Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var feature string
		var calls, fails int
		var cost float64
		if err := rows.Scan(&feature, &calls, &cost, &fails); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"feature": feature, "calls": calls, "cost_usd": round4(cost), "failures": fails})
	}
	return out, rows.Err()
}

func maskKey(s string) string {
	if len(s) <= 8 {
		if s == "" {
			return ""
		}
		return "****"
	}
	return s[:4] + "****" + s[len(s)-4:]
}
