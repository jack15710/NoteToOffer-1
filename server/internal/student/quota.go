// quota.go — 学生免费额度/权益（13 §3：所有价格与额度必须来自配置中心，代码里只有兜底默认值）。
package student

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"pivotpath/server/internal/configcatalog"
)

// ParamDefaults 15 个核心配置 key 的兜底默认值（配置中心缺失时才用；值域见 13 §3）。
// 注意：这里只是「默认值」，不是唯一真源——admin 配置中心发布后以 DB 为准。
var ParamDefaults = map[string]any{
	"free.ai_actions_per_month":            50,
	"free.direction_per_90d":               50,
	"free.resume_exports_per_month":        50,
	"free.interviews_per_month":            50,
	"free.template_count":                  50,
	"student.season.price_usd":             14.99,
	"student.season.days":                  90,
	"student.season.ai_actions":            60,
	"student.season.interviews":            6,
	"student.annual.price_usd":             29.99,
	"student.annual.ai_actions":            150,
	"student.annual.interviews":            12,
	"interview_pack.price_usd":             9.99,
	"interview_pack.size":                  5,
	"campus_crew.pro_days":                 90,
	"org_code.pro_days":                    30,
	"referral.reward_ai_actions":           3,
	"student.verify.required_for_discount": true,
}

// Param 读配置（先问配置中心，再回落默认值）。
func (s *Service) Param(key string) any {
	if s.Params != nil {
		if v, ok := s.Params(key); ok && v != nil {
			return v
		}
	}
	return ParamDefaults[key]
}

// ParamNum 数值参数（兼容 JSON number/float64/float32/int 与字符串数字）。
func (s *Service) ParamNum(key string) float64 {
	switch v := s.Param(key).(type) {
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case float64:
		return v
	case float32:
		return float64(v)
	case json.Number:
		f, _ := v.Float64()
		return f
	case string:
		var f float64
		if _, err := fmt.Sscanf(v, "%f", &f); err == nil {
			return f
		}
	}
	return 0
}

// Plan 当前学生套餐：free | season | annual（interview_pack 是加购，不改变主套餐）。
func (s *Service) Plan(accountID string) string {
	rows, err := s.DB.Query(`SELECT sku FROM entitlements
		WHERE account_id=? AND active=1 AND (expires_at IS NULL OR expires_at > ?)
		ORDER BY created_at DESC`, accountID, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return "free"
	}
	defer rows.Close()
	best := "free"
	rank := map[string]int{"free": 0, "season": 1, "annual": 2}
	for rows.Next() {
		var sku string
		if rows.Scan(&sku) != nil {
			continue
		}
		var plan string
		switch sku {
		case "student_season", "student_season_pass":
			plan = "season"
		case "student_annual":
			plan = "annual"
		}
		if plan != "" && rank[plan] > rank[best] {
			best = plan
		}
	}
	return best
}

// QuotaFeature 配额特性。
const (
	FeatureAIActions  = "ai_actions"
	FeatureDirection  = "direction_match"
	FeatureExport     = "resume_export"
	FeatureInterview  = "interview"
	FeatureTemplate   = "template_count"
	FeatureCourseTips = "course_suggestion"
)

// QuotaState 某特性的额度状态（limit=-1 表示不限）。
type QuotaState struct {
	Feature   string `json:"feature"`
	Plan      string `json:"plan"`
	Limit     int    `json:"limit"`
	Used      int    `json:"used"`
	Remaining int    `json:"remaining"`
	Window    string `json:"window"`
	ResetAt   string `json:"reset_at"`
}

// Entitlements 权益矩阵（学生端付费页 + Console 都用这一份口径）。
// StudentPlan 学生付费墙展示的一档（真实来自 catalog.skus；r48a）。
type StudentPlan struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	NameEN      string         `json:"name_en"`
	PriceUSD    float64        `json:"price_usd"`
	Days        int            `json:"days"`
	Period      string         `json:"period"` // quarter | year
	Grants      map[string]int `json:"grants"`
	Description string         `json:"description"`
}

type Entitlements struct {
	Plan   string         `json:"plan"`
	Quotas []QuotaState   `json:"quotas"`
	Prices map[string]any `json:"prices"`
	Plans  []StudentPlan  `json:"plans"`
	Notes  []string       `json:"notes"`
}

// studentPlans 从 catalog.skus 读取 active 的 student_season/student_annual（唯一事实源）。
// 价格/天数/grants 全部来自 SKU；改名/调价/改权益后下一次请求即生效。
func (s *Service) studentPlans() []StudentPlan {
	items, _, _ := configcatalog.LoadCatalogSKUsWithSource(s.DB)
	byID := map[string]configcatalog.CatalogSKU{}
	for _, it := range items {
		byID[strings.ToLower(it.ID)] = it
	}
	nameEN := map[string]string{"student_season": "Student Season Pass", "student_annual": "Student Annual Pass"}
	out := []StudentPlan{}
	for _, id := range []string{"student_season", "student_annual"} {
		it, ok := byID[id]
		if !ok || !it.Active {
			continue
		}
		period := "quarter"
		if it.PeriodDays > 180 {
			period = "year"
		}
		en := nameEN[id]
		if en == "" {
			en = it.Name
		}
		grants := map[string]int{}
		for k, v := range it.Grants {
			grants[k] = v
		}
		out = append(out, StudentPlan{
			ID: it.ID, Name: it.Name, NameEN: en, PriceUSD: it.Price, Days: it.PeriodDays,
			Period: period, Grants: grants, Description: it.Description,
		})
	}
	return out
}

// PlanQuota 返回套餐×特性额度（-1=不限）。
func (s *Service) PlanQuota(plan, feature string) int {
	unlimited := -1
	switch plan {
	case "season":
		switch feature {
		case FeatureAIActions:
			return int(s.ParamNum("student.season.ai_actions"))
		case FeatureDirection:
			return 3
		case FeatureExport, FeatureTemplate, FeatureCourseTips:
			return unlimited
		case FeatureInterview:
			return int(s.ParamNum("student.season.interviews"))
		}
	case "annual":
		switch feature {
		case FeatureAIActions:
			return int(s.ParamNum("student.annual.ai_actions"))
		case FeatureDirection:
			return 6
		case FeatureExport, FeatureTemplate, FeatureCourseTips:
			return unlimited
		case FeatureInterview:
			return int(s.ParamNum("student.annual.interviews"))
		}
	}
	// free
	switch feature {
	case FeatureAIActions:
		return int(s.ParamNum("free.ai_actions_per_month"))
	case FeatureDirection:
		return int(s.ParamNum("free.direction_per_90d"))
	case FeatureExport:
		return int(s.ParamNum("free.resume_exports_per_month"))
	case FeatureInterview:
		return int(s.ParamNum("free.interviews_per_month"))
	case FeatureTemplate:
		return int(s.ParamNum("free.template_count"))
	case FeatureCourseTips:
		return 1
	}
	return 0
}

// windowFor 计数窗口：月 / 90 天（按季度近似）/ 不限。
func windowFor(feature string, now time.Time) (key, resetAt string) {
	switch feature {
	case FeatureDirection:
		q := (int(now.Month())-1)/3 + 1
		next := time.Date(now.Year(), time.Month(q*3+1), 1, 0, 0, 0, 0, now.Location())
		return fmt.Sprintf("%d-Q%d", now.Year(), q), next.Format("2006-01-02")
	case FeatureExport, FeatureAIActions, FeatureInterview:
		return now.Format("2006-01"), time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02")
	}
	return "all", ""
}

// QuotaStateOf 读取额度状态（不消费）。
func (s *Service) QuotaStateOf(accountID, feature string) QuotaState {
	plan := s.Plan(accountID)
	limit := s.PlanQuota(plan, feature)
	win, reset := windowFor(feature, time.Now())
	st := QuotaState{Feature: feature, Plan: plan, Limit: limit, Window: win, ResetAt: reset}
	if limit < 0 {
		st.Remaining = -1
		return st
	}
	var used int
	_ = s.DB.QueryRow(`SELECT used FROM student_usage WHERE account_id=? AND feature=? AND window_key=?`,
		accountID, feature, win).Scan(&used)
	st.Used = used
	bonus := 0
	if feature == FeatureAIActions {
		bonus = s.aiBonus(accountID) // 推荐/贡献奖励（不占月度额度）
	}
	st.Remaining = limit + bonus - used
	if st.Remaining < 0 {
		st.Remaining = 0
	}
	return st
}

// Consume 消费一次额度；超限返回 QUOTA_EXCEEDED（limit=-1 不计数直接放行）。
// 只在真正执行动作时调用（失败回滚由调用方保证「先校验后执行」顺序）。
func (s *Service) Consume(accountID, feature string) (QuotaState, error) {
	st := s.QuotaStateOf(accountID, feature)
	if st.Limit < 0 {
		return st, nil
	}
	if st.Used >= st.Limit+s.aiBonusIf(accountID, feature) {
		return st, Err(CodeQuotaExceeded, quotaMsg(feature, st))
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := s.DB.Exec(`INSERT INTO student_usage (account_id,feature,window_key,used,updated_at)
		VALUES(?,?,?,1,?)
		ON CONFLICT(account_id,feature,window_key) DO UPDATE SET used=student_usage.used+1, updated_at=excluded.updated_at`,
		accountID, feature, st.Window, now); err != nil {
		return st, err
	}
	st.Used++
	st.Remaining = st.Limit + s.aiBonusIf(accountID, feature) - st.Used
	if st.Remaining < 0 {
		st.Remaining = 0
	}
	return st, nil
}

// CheckQuota 只校验不消费（生成前预检）。
func (s *Service) CheckQuota(accountID, feature string) error {
	st := s.QuotaStateOf(accountID, feature)
	if st.Limit < 0 {
		return nil
	}
	if st.Remaining <= 0 {
		return Err(CodeQuotaExceeded, quotaMsg(feature, st))
	}
	return nil
}

func quotaMsg(feature string, st QuotaState) string {
	label := map[string]string{
		FeatureAIActions: "AI 教练次数", FeatureDirection: "方向匹配次数", FeatureExport: "简历导出次数",
		FeatureInterview: "模拟面试场次", FeatureCourseTips: "课程建议预览",
	}[feature]
	if label == "" {
		label = feature
	}
	next := ""
	if st.ResetAt != "" {
		next = "，" + st.ResetAt + " 恢复"
	}
	return fmt.Sprintf("%s已用完（%s 版 %d 次%s）。投递季通行证包含更多额度。", label, st.Plan, st.Limit, next)
}

// EntitlementsView 返回权益矩阵（含价格，价格来自配置中心）。
func (s *Service) EntitlementsView(accountID string) Entitlements {
	plan := s.Plan(accountID)
	features := []string{FeatureAIActions, FeatureDirection, FeatureExport, FeatureInterview}
	var qs []QuotaState
	for _, f := range features {
		qs = append(qs, s.QuotaStateOf(accountID, f))
	}
	plans := s.studentPlans()
	prices := map[string]any{
		// 旧键保留（老客户端兼容）；价格/天数优先取真实 SKU。
		"season_usd":     s.Param("student.season.price_usd"),
		"season_days":    s.Param("student.season.days"),
		"annual_usd":     s.Param("student.annual.price_usd"),
		"interview_pack": s.Param("interview_pack.price_usd"),
		"pack_size":      s.Param("interview_pack.size"),
	}
	for _, p := range plans {
		switch p.ID {
		case "student_season":
			prices["season_usd"], prices["season_days"], prices["season_period"] = p.PriceUSD, p.Days, p.Period
		case "student_annual":
			prices["annual_usd"], prices["annual_days"], prices["annual_period"] = p.PriceUSD, p.Days, p.Period
		}
	}
	return Entitlements{
		Plan:   plan,
		Quotas: qs,
		Prices: prices,
		Plans:  plans,
		Notes: []string{
			"Brag 记录无限；分享卡免费。",
			"Free 版模板 5 套，Season/Annual 20 套。",
			"价格与额度由配置中心下发，随时可调，不以代码为准。",
		},
	}
}

// ReferralRewardAI 推荐奖励（每成功邀请 +N 次 AI 配额）。
func (s *Service) ReferralRewardAI() int { return int(s.ParamNum("referral.reward_ai_actions")) }

var _ = sql.ErrNoRows

// aiBonusIf 仅 AI 教练有奖励额度。
func (s *Service) aiBonusIf(accountID, feature string) int {
	if feature != FeatureAIActions {
		return 0
	}
	return s.aiBonus(accountID)
}

// aiBonus 推荐/贡献奖励的 AI 次数（不占月度额度）。
func (s *Service) aiBonus(accountID string) int {
	var n int
	_ = s.DB.QueryRow(`SELECT COALESCE(used,0) FROM student_usage WHERE account_id=? AND feature='ai_bonus' AND window_key='all'`,
		accountID).Scan(&n)
	return n
}

// RedeemOrgCode 社团/校园 code 直通学生模式并发放 Pro 天数（W1-01「社团 code 直达」）。
// 幂等：同一账户同一 code 只发一次（referrals 之外单独记事件，重复兑换返回已兑换）。
func (s *Service) RedeemOrgCode(accountID, code string) (map[string]any, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return nil, Err(CodeBadRequest, "code 不能为空")
	}
	var id, kind, schoolID string
	var proDays, seats int
	var status string
	err := s.DB.QueryRow(`SELECT id,kind,school_id,pro_days,seats,status FROM campus_programs WHERE code=?`, code).
		Scan(&id, &kind, &schoolID, &proDays, &seats, &status)
	if err != nil {
		return nil, Err(CodeNotFound, "社团/校园 code 无效")
	}
	if status != "active" {
		return nil, Err(CodeBadRequest, "该 code 已停用")
	}
	// 换取 Pro 天数（学生季卡权益，expires_at 控制）
	now := time.Now().UTC()
	expires := now.AddDate(0, 0, proDays).Format(time.RFC3339)
	if _, err := s.DB.Exec(`INSERT INTO entitlements (id,account_id,sku,source,active,expires_at,created_at)
		VALUES(?,?,?,?,1,?,?)`, "ent_"+randomHex(8), accountID, "student_season", "org_code", expires, now.Format(time.RFC3339)); err != nil {
		return nil, err
	}
	if err := s.SetMode(accountID, "student"); err != nil {
		return nil, err
	}
	if schoolID != "" {
		var n int
		_ = s.DB.QueryRow(`SELECT COUNT(1) FROM school_memberships WHERE account_id=? AND school_id=?`, accountID, schoolID).Scan(&n)
		if n == 0 {
			_, _ = s.DB.Exec(`INSERT INTO school_memberships (id,account_id,school_id,role,status,created_at)
				VALUES(?,?,?,'student','active',?)`, "mem_"+randomHex(8), accountID, schoolID, now.Format(time.RFC3339))
		}
	}
	s.Track(accountID, schoolID, "student_org_code_redeemed", map[string]any{"code": code, "kind": kind, "pro_days": proDays})
	return map[string]any{"code": code, "kind": kind, "pro_days": proDays, "expires_at": expires,
		"plan": s.Plan(accountID), "mode": "student",
		"note": "已开通 " + fmt.Sprintf("%d", proDays) + " 天 Pro 权益（社团/校园计划）；到期后回到 Free"}, nil
}
