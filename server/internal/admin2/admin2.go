// Package admin2 运营后台 2.0 域：配置中心 / 发布单（模拟→审批→灰度→发布→回滚）/ 指标与事件字典。
//
// 纪律（12 §2/§3）：
//   - 所有商业与产品参数进 config_parameters，禁止代码常量；价格/权益/开关必须可热更；
//   - 发布只能走 draft → simulation → approval → canary → publish → rollback；
//   - 每次变更写 config_audit；配置版本号做成客户端可见的 cfg_* 戳。
package admin2

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

/* ---------- 错误 ---------- */

// CodedError 业务错误。
type CodedError struct{ Code, Msg string }

func (e *CodedError) Error() string { return e.Code + ": " + e.Msg }

// Err 构造。
func Err(code, msg string) error { return &CodedError{Code: code, Msg: msg} }

// AsErr 提取。
func AsErr(err error) (code, msg string, ok bool) {
	if ce, is := err.(*CodedError); is {
		return ce.Code, ce.Msg, true
	}
	return "", "", false
}

// Service 后台域服务。
type Service struct {
	DB  *sql.DB
	Now func() time.Time
}

// New 构造。
func New(db *sql.DB) *Service { return &Service{DB: db} }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) nowStr() string { return s.now().UTC().Format(time.RFC3339) }

/* ---------- 参数 ---------- */

// Param 配置参数（含影响说明/成本公式/风险/审批级别/回滚说明）。
type Param struct {
	Key            string  `json:"key"`
	Section        string  `json:"section"`
	Label          string  `json:"label"`
	ValueType      string  `json:"value_type"`
	Value          any     `json:"value"`
	Default        any     `json:"default"`
	Min            float64 `json:"min"`
	Max            float64 `json:"max"`
	Unit           string  `json:"unit"`
	Scope          string  `json:"scope"`
	Impact         string  `json:"impact"`
	CostFormula    string  `json:"cost_formula"`
	RevenueFormula string  `json:"revenue_formula"`
	Risk           string  `json:"risk"`
	Owner          string  `json:"owner"`
	ApprovalLevel  string  `json:"approval_level"`
	RollbackNote   string  `json:"rollback_note"`
	Editable       bool    `json:"editable"`
	UpdatedAt      string  `json:"updated_at"`
}

// paramDef 注册定义（15+ 核心 key，13 §3 冻结清单）。
type paramDef struct {
	Key, Section, Label, Type, Unit, Scope string
	Value                                  any
	Min, Max                               float64
	Impact, Cost, Revenue, Risk, Owner     string
	Approval, Rollback                     string
}

var registry = []paramDef{
	{"free.ai_actions_per_month", "free", "Free 每月 AI 教练次数", "int", "次/月", "plan=free", 50, 0, 200,
		"Free 用户的教练/活动/周复盘次数；越高越容易养成习惯，但成本线性上涨",
		"每 +1 ≈ $0.006/活跃/月（模型：flash 教练 1 次 ≈ 1.2k in + 0.6k out）",
		"间接：提升 Free→Pro 转化（目标 5–8%）", "medium", "product", "single",
		"回滚到上一发布值即可；客户端按 /api/student/entitlements 实时读取，无需发版"},
	{"free.direction_per_90d", "free", "Free 方向重匹配次数", "int", "次/90天", "plan=free", 50, 0, 200,
		"方向重新探索预算；过低会让换方向的学生流失", "每次 ≈ $0.01–0.03（s51 一次调用）",
		"间接：方向确定率 ≥60% 是学校续约指标", "medium", "product", "single", "回滚同上"},
	{"free.resume_exports_per_month", "free", "Free 每月导出次数", "int", "次/月", "plan=free", 50, 0, 200,
		"PDF/DOCX 导出；PDF 导出是付费点之一", "无直接 AI 成本（客户端渲染）",
		"每多 1 次免费导出 ≈ -0.4% 付费转化", "low", "product", "single", "回滚同上"},
	{"free.interviews_per_month", "free", "Free 每月模拟面试", "int", "场/月", "plan=free", 50, 0, 200,
		"面试是最贵的能力；直接决定 AI 成本", "每场 ≈ $0.03–0.08（出题+追问+终评）",
		"Free 1 场是转化钩子（第一场后再想第二场）", "high", "product", "dual",
		"回滚后立即生效；护栏：激活率/7 日留存"},
	{"free.template_count", "free", "Free 可用模板数", "int", "套", "plan=free", 50, 1, 200,
		"模板是 Free/Pro 差异点之一", "无", "每减少 1 套模板 ≈ +0.2% 升级动机", "low", "design", "single", "回滚同上"},
	{"student.season.price_usd", "pricing", "投递季通行证价格", "usd", "USD/90天", "market=US", 14.99, 9.99, 29.99,
		"主推价格；影响 checkout 与收入", "无直接成本", "每 1000 名付费 ≈ $14,990/季",
		"high", "finance", "dual", "价格变更保留 grandfathering：老用户按购买时价格续期"},
	{"student.season.days", "pricing", "投递季时长", "int", "天", "market=US", 90, 30, 365,
		"覆盖一个投递季（秋招/春招）", "延长会增加 AI 成本暴露窗口", "无", "medium", "finance", "single", "回滚同上"},
	{"student.season.ai_actions", "pricing", "投递季 AI 次数", "int", "次/季", "plan=season", 60, 10, 200,
		"季卡权益核心", "60 次 ≈ $0.36–0.6/季", "季卡毛利需 ≥80%", "medium", "finance", "single", "回滚同上"},
	{"student.season.interviews", "pricing", "投递季面试场次", "int", "场/季", "plan=season", 6, 1, 20,
		"季卡权益", "6 场 ≈ $0.18–0.48", "季卡毛利护栏", "high", "finance", "dual", "回滚同上"},
	{"student.annual.price_usd", "pricing", "学生年卡价格", "usd", "USD/年", "market=US", 29.99, 19.99, 59.99,
		"长期用户", "无直接成本", "年卡 ARPU 需 > 季卡×2", "high", "finance", "dual", "grandfathering 同上"},
	{"student.annual.ai_actions", "pricing", "年卡 AI 次数", "int", "次/年", "plan=annual", 150, 20, 500,
		"年卡权益", "150 次 ≈ $0.9–1.5/年", "年卡毛利护栏", "medium", "finance", "single", "回滚同上"},
	{"student.annual.interviews", "pricing", "年卡面试场次", "int", "场/年", "plan=annual", 12, 1, 50,
		"年卡权益", "12 场 ≈ $0.36–0.96/年", "年卡毛利护栏", "high", "finance", "dual", "回滚同上"},
	{"interview_pack.price_usd", "pricing", "面试包价格", "usd", "USD/5场", "market=US", 9.99, 4.99, 19.99,
		"只练面试的低门槛加购", "5 场成本 ≈ $0.15–0.4", "毛利率 ≥85%", "medium", "finance", "single", "回滚同上"},
	{"interview_pack.size", "pricing", "面试包场次", "int", "场", "market=US", 5, 1, 20,
		"加购包容量", "线性", "无", "medium", "finance", "single", "回滚同上"},
	{"campus_crew.pro_days", "growth", "Campus Crew 免费 Pro 天数", "int", "天", "program=campus_crew", 90, 0, 365,
		"校园小队激励（不发钱）", "90 天 Pro ≈ $1–2 AI 成本/人", "Crew 带来 referral K>0.3 才可持续", "medium", "growth", "single", "回滚同上"},
	{"org_code.pro_days", "growth", "社团 code 赠送 Pro 天数", "int", "天", "program=org_code", 30, 0, 180,
		"社团成员 30 天体验", "≈$0.3–0.6/人", "转化到季卡为目标", "medium", "growth", "single", "回滚同上"},
	{"student.verify.required_for_discount", "student", "学生价是否必须验证身份", "bool", "开关", "student", true, 0, 1,
		"打开后：未验证学校邮箱的账户不能购买学生价商品（Free 功能不受影响）",
		"无直接成本", "防止非学生薅学生价；误伤会降低转化", "medium", "product", "single",
		"回滚：改回 false 即恢复（发布单一次操作）"},
	{"referral.reward_ai_actions", "growth", "推荐奖励 AI 次数", "int", "次/人", "program=referral", 3, 0, 10,
		"双方各得 N 次；比现金返利便宜且不违规", "3 次 ≈ $0.02", "K 因子目标 >0.3", "low", "growth", "single", "回滚同上"},
}

// SeedParams 注册 15+ 核心参数（幂等：只插不覆盖已发布值）。
func (s *Service) SeedParams() (int, error) {
	now := s.nowStr()
	n := 0
	for _, d := range registry {
		vj, _ := json.Marshal(d.Value)
		_, err := s.DB.Exec(`INSERT INTO config_parameters
			(key,section,label,value_type,value_json,default_json,min_value,max_value,unit,scope,impact,
			 cost_formula,revenue_formula,risk,owner,approval_level,rollback_note,editable,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,1,?)
			ON CONFLICT(key) DO UPDATE SET section=excluded.section, label=excluded.label,
			 value_type=excluded.value_type, min_value=excluded.min_value, max_value=excluded.max_value,
			 unit=excluded.unit, scope=excluded.scope, impact=excluded.impact, cost_formula=excluded.cost_formula,
			 revenue_formula=excluded.revenue_formula, risk=excluded.risk, owner=excluded.owner,
			 approval_level=excluded.approval_level, rollback_note=excluded.rollback_note`,
			d.Key, d.Section, d.Label, d.Type, string(vj), string(vj), d.Min, d.Max, d.Unit, d.Scope,
			d.Impact, d.Cost, d.Revenue, d.Risk, d.Owner, d.Approval, d.Rollback, now)
		if err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// Params 全部参数（按 section/key 排序）。
func (s *Service) Params() ([]Param, error) {
	rows, err := s.DB.Query(`SELECT key,section,label,value_type,value_json,default_json,min_value,max_value,
		unit,scope,impact,cost_formula,revenue_formula,risk,owner,approval_level,rollback_note,editable,updated_at
		FROM config_parameters`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Param{}
	for rows.Next() {
		p, err := scanParam(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Section != out[j].Section {
			return out[i].Section < out[j].Section
		}
		return out[i].Key < out[j].Key
	})
	return out, rows.Err()
}

type scanner interface{ Scan(dest ...any) error }

func scanParam(sc scanner) (Param, error) {
	var p Param
	var vj, dj string
	var editable int
	if err := sc.Scan(&p.Key, &p.Section, &p.Label, &p.ValueType, &vj, &dj, &p.Min, &p.Max,
		&p.Unit, &p.Scope, &p.Impact, &p.CostFormula, &p.RevenueFormula, &p.Risk, &p.Owner,
		&p.ApprovalLevel, &p.RollbackNote, &editable, &p.UpdatedAt); err != nil {
		return p, err
	}
	_ = json.Unmarshal([]byte(vj), &p.Value)
	_ = json.Unmarshal([]byte(dj), &p.Default)
	p.Editable = editable == 1
	return p, nil
}

// Param 单参数。
func (s *Service) Param(key string) (*Param, error) {
	row := s.DB.QueryRow(`SELECT key,section,label,value_type,value_json,default_json,min_value,max_value,
		unit,scope,impact,cost_formula,revenue_formula,risk,owner,approval_level,rollback_note,editable,updated_at
		FROM config_parameters WHERE key=?`, key)
	p, err := scanParam(row)
	if err == sql.ErrNoRows {
		return nil, Err("NOT_FOUND", "配置项不存在: "+key)
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// Get 读取已发布值（供学生域/成长域注入 Params）。
func (s *Service) Get(key string) (any, bool) {
	var vj string
	if err := s.DB.QueryRow(`SELECT value_json FROM config_parameters WHERE key=?`, key).Scan(&vj); err != nil || vj == "" {
		return nil, false
	}
	var v any
	if json.Unmarshal([]byte(vj), &v) != nil {
		return nil, false
	}
	return v, true
}

func (s *Service) validateValue(p *Param, v any) error {
	if p.ValueType == "int" || p.ValueType == "float" || p.ValueType == "usd" {
		f, ok := toFloat(v)
		if !ok {
			return Err("BAD_REQUEST", fmt.Sprintf("%s 需要数值", p.Key))
		}
		if f < p.Min || f > p.Max {
			return Err("CONFIG_OUT_OF_RANGE", fmt.Sprintf("%s 取值 %.4g 超出允许范围 [%.4g, %.4g]", p.Key, f, p.Min, p.Max))
		}
		return nil
	}
	if p.ValueType == "bool" {
		if _, ok := v.(bool); !ok {
			return Err("BAD_REQUEST", p.Key+" 需要布尔值")
		}
	}
	return nil
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

/* ---------- 发布单 ---------- */

// ReleaseItem 一条变更。
type ReleaseItem struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Old    any    `json:"old"`
	New    any    `json:"new"`
	OldRaw string `json:"-"`
	NewRaw string `json:"-"`
}

// Approval 审批记录。
type Approval struct {
	Actor string `json:"actor"`
	At    string `json:"at"`
	Note  string `json:"note"`
}

// Release 发布单。
type Release struct {
	ID           string         `json:"id"`
	Status       string         `json:"status"` // draft|approved|canary|published|rolled_back
	Note         string         `json:"note"`
	Items        []ReleaseItem  `json:"items"`
	Simulation   map[string]any `json:"simulation"`
	Approvals    []Approval     `json:"approvals"`
	CanaryPct    int            `json:"canary_pct"`
	CreatedBy    string         `json:"created_by"`
	PublishedAt  string         `json:"published_at"`
	RolledBackAt string         `json:"rolled_back_at"`
	CreatedAt    string         `json:"created_at"`
	UpdatedAt    string         `json:"updated_at"`
}

// CreateRelease 建发布单（draft）。items 为 key → 新值。
func (s *Service) CreateRelease(actor, note string, items map[string]any) (*Release, error) {
	if len(items) == 0 {
		return nil, Err("BAD_REQUEST", "发布单至少包含一个参数")
	}
	rel := &Release{ID: newID("cfgrel_"), Status: "draft", Note: note, CreatedBy: actor,
		CreatedAt: s.nowStr(), UpdatedAt: s.nowStr(), Items: []ReleaseItem{}, Approvals: []Approval{}}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	keys := make([]string, 0, len(items))
	for k := range items {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		p, err := s.Param(k)
		if err != nil {
			return nil, err
		}
		if !p.Editable {
			return nil, Err("CONFIG_LOCKED", k+" 不可编辑")
		}
		if err := s.validateValue(p, items[k]); err != nil {
			return nil, err
		}
		oldRaw, _ := json.Marshal(p.Value)
		newRaw, _ := json.Marshal(items[k])
		rel.Items = append(rel.Items, ReleaseItem{Key: k, Label: p.Label, Old: p.Value, New: items[k],
			OldRaw: string(oldRaw), NewRaw: string(newRaw)})
		if _, err := tx.Exec(`INSERT INTO config_release_items (id,release_id,key,old_json,new_json) VALUES(?,?,?,?,?)`,
			newID("cfgitem_"), rel.ID, k, string(oldRaw), string(newRaw)); err != nil {
			return nil, err
		}
	}
	sim, err := s.simulate(rel.Items)
	if err != nil {
		return nil, err
	}
	rel.Simulation = sim
	simJSON, _ := json.Marshal(sim)
	if _, err := tx.Exec(`INSERT INTO config_releases
		(id,status,note,diff_json,simulation_json,approvals_json,canary_pct,created_by,created_at,updated_at)
		VALUES(?,?,?,?,?,'[]',0,?,?,?)`,
		rel.ID, rel.Status, note, mustJSON(rel.Items), string(simJSON), actor, rel.CreatedAt, rel.UpdatedAt); err != nil {
		return nil, err
	}
	return rel, tx.Commit()
}

// simulate 影响模拟（口径可解释；不是黑箱）。
func (s *Service) simulate(items []ReleaseItem) (map[string]any, error) {
	perUserCost := map[string]float64{
		"free.ai_actions_per_month":     0.006,
		"free.direction_per_90d":        0.02,
		"free.resume_exports_per_month": 0.0,
		"free.interviews_per_month":     0.055,
		"free.template_count":           0.0,
		"student.season.ai_actions":     0.006,
		"student.season.interviews":     0.055,
		"student.annual.ai_actions":     0.006,
		"student.annual.interviews":     0.055,
	}
	priceKeys := map[string]bool{
		"student.season.price_usd": true, "student.annual.price_usd": true,
		"interview_pack.price_usd": true,
	}
	out := map[string]any{}
	itemOut := []map[string]any{}
	var costDelta, revenueDelta float64
	for _, it := range items {
		oldF, _ := toFloat(it.Old)
		newF, ok := toFloat(it.New)
		row := map[string]any{"key": it.Key, "old": it.Old, "new": it.New, "delta": nil, "impact": ""}
		if ok {
			d := newF - oldF
			row["delta"] = round4(d)
			if c, has := perUserCost[it.Key]; has {
				cost := d * c
				costDelta += cost
				row["impact"] = fmt.Sprintf("每活跃用户每月成本变化 ≈ $%.4f", cost)
				row["est_cost_delta_usd_per_active"] = round4(cost)
			}
			if priceKeys[it.Key] {
				rev := d * 100 // 每 100 名付费的情景区间
				revenueDelta += rev
				row["impact"] = fmt.Sprintf("每 100 名付费收入变化 ≈ $%.2f（未计转化率弹性）", rev)
				row["est_revenue_delta_usd_per_100_paid"] = round4(rev)
			}
		}
		itemOut = append(itemOut, row)
	}
	out["items"] = itemOut
	out["est_monthly_cost_delta_usd_per_1k_active"] = round4(costDelta * 1000)
	out["est_monthly_revenue_delta_usd_per_100_paid"] = round4(revenueDelta)
	out["note"] = "模拟为线性估算（口径写在参数的 cost_formula / revenue_formula），用于审批前 sanity check，不是预测模型。"
	out["guardrails"] = []string{"退订率", "投诉率", "AI 成本/活跃", "激活率", "7 日留存"}
	return out, nil
}

// GetRelease 读发布单。
func (s *Service) GetRelease(id string) (*Release, error) {
	var rel Release
	var diff, sim, appr string
	err := s.DB.QueryRow(`SELECT id,status,note,diff_json,simulation_json,approvals_json,canary_pct,created_by,
		published_at,rolled_back_at,created_at,updated_at FROM config_releases WHERE id=?`, id).
		Scan(&rel.ID, &rel.Status, &rel.Note, &diff, &sim, &appr, &rel.CanaryPct, &rel.CreatedBy,
			&rel.PublishedAt, &rel.RolledBackAt, &rel.CreatedAt, &rel.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, Err("NOT_FOUND", "发布单不存在")
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(diff), &rel.Items)
	_ = json.Unmarshal([]byte(sim), &rel.Simulation)
	_ = json.Unmarshal([]byte(appr), &rel.Approvals)
	if rel.Items == nil {
		rel.Items = []ReleaseItem{}
	}
	if rel.Approvals == nil {
		rel.Approvals = []Approval{}
	}
	return &rel, nil
}

// ListReleases 最近发布单。
func (s *Service) ListReleases(limit int) ([]Release, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	// v7.1：配置项草稿（cfgitemrel_）与参数发布单共用本表，但列表口径分开——
	// 系统→发布与审计只展示 config_parameters 发布单，避免出现无 label 的配置项草稿。
	rows, err := s.DB.Query(`SELECT id FROM config_releases WHERE id NOT LIKE 'cfgitemrel_%' ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []Release{}
	for _, id := range ids {
		if r, err := s.GetRelease(id); err == nil && r != nil {
			out = append(out, *r)
		}
	}
	return out, nil
}

// requiredApprovals 发布单需要的审批人数（双人审批 = 2）。
func (s *Service) requiredApprovals(rel *Release) int {
	for _, it := range rel.Items {
		if p, err := s.Param(it.Key); err == nil && p.ApprovalLevel == "dual" {
			return 2
		}
	}
	return 1
}

// Approve 审批（同一人不能重复计数）。
func (s *Service) Approve(id, actor, note string) (*Release, error) {
	rel, err := s.GetRelease(id)
	if err != nil {
		return nil, err
	}
	if rel.Status != "draft" && rel.Status != "approved" {
		return nil, Err("BAD_REQUEST", "当前状态不可审批: "+rel.Status)
	}
	for _, a := range rel.Approvals {
		if a.Actor == actor {
			return nil, Err("BAD_REQUEST", "同一人不能重复审批（双人审批要求两个不同账号）")
		}
	}
	rel.Approvals = append(rel.Approvals, Approval{Actor: actor, At: s.nowStr(), Note: note})
	if len(rel.Approvals) >= s.requiredApprovals(rel) {
		rel.Status = "approved"
	}
	appr, _ := json.Marshal(rel.Approvals)
	if _, err := s.DB.Exec(`UPDATE config_releases SET status=?,approvals_json=?,updated_at=? WHERE id=?`,
		rel.Status, string(appr), s.nowStr(), id); err != nil {
		return nil, err
	}
	s.audit(actor, "config_release_approve", id, string(appr))
	return s.GetRelease(id)
}

// Canary 灰度（approved → canary）。
func (s *Service) Canary(id, actor string, pct int) (*Release, error) {
	rel, err := s.GetRelease(id)
	if err != nil {
		return nil, err
	}
	if rel.Status != "approved" {
		return nil, Err("BAD_REQUEST", "只有已审批的发布单可以灰度（当前 "+rel.Status+"）")
	}
	if pct <= 0 || pct > 100 {
		return nil, Err("BAD_REQUEST", "canary_pct 必须在 1–100")
	}
	if _, err := s.DB.Exec(`UPDATE config_releases SET status='canary',canary_pct=?,updated_at=? WHERE id=?`,
		pct, s.nowStr(), id); err != nil {
		return nil, err
	}
	s.audit(actor, "config_release_canary", id, fmt.Sprintf("pct=%d", pct))
	return s.GetRelease(id)
}

// Publish 发布（approved / canary → published）：把新值写入 config_parameters 并推进配置版本。
func (s *Service) Publish(id, actor string) (*Release, error) {
	rel, err := s.GetRelease(id)
	if err != nil {
		return nil, err
	}
	if rel.Status != "approved" && rel.Status != "canary" {
		return nil, Err("BAD_REQUEST", "只有已审批/灰度的发布单可以发布（当前 "+rel.Status+"）")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := s.nowStr()
	for _, it := range rel.Items {
		// 注意：Items 由 diff_json 反序列化，OldRaw/NewRaw 不参与 JSON（json:"-"）——
		// 必须从 Old/New 重新序列化，否则会把空串写进配置（历史 bug：发布后值被清空）。
		nj, _ := json.Marshal(it.New)
		if _, err := tx.Exec(`UPDATE config_parameters SET value_json=?, updated_at=? WHERE key=?`, string(nj), now, it.Key); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO config_audit (actor,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, "config_publish", id, mustJSON(rel.Items), fmt.Sprintf("publish %s", id), now); err != nil {
		return nil, err
	}
	version := "cfg_" + s.now().UTC().Format("20060102T150405") + "_" + strings.TrimPrefix(id, "cfgrel_")[:6]
	if _, err := tx.Exec(`INSERT INTO kv(key,value) VALUES('config_version',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		version); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE config_releases SET status='published',published_at=?,updated_at=? WHERE id=?`,
		now, now, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetRelease(id)
}

// Rollback 回滚（published / canary → rolled_back），恢复旧值并推进版本号。
func (s *Service) Rollback(id, actor, reason string) (*Release, error) {
	rel, err := s.GetRelease(id)
	if err != nil {
		return nil, err
	}
	if rel.Status != "published" && rel.Status != "canary" && rel.Status != "approved" {
		return nil, Err("BAD_REQUEST", "当前状态不可回滚: "+rel.Status)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := s.nowStr()
	for _, it := range rel.Items {
		oj, _ := json.Marshal(it.Old)
		if _, err := tx.Exec(`UPDATE config_parameters SET value_json=?, updated_at=? WHERE key=?`, string(oj), now, it.Key); err != nil {
			return nil, err
		}
	}
	version := "cfg_" + s.now().UTC().Format("20060102T150405") + "_rb"
	if _, err := tx.Exec(`INSERT INTO kv(key,value) VALUES('config_version',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`,
		version); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO config_audit (actor,action,target,before_json,after_json,created_at)
		VALUES(?,?,?,?,?,?)`, actor, "config_rollback", id, mustJSON(rel.Items), reason, now); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE config_releases SET status='rolled_back',rolled_back_at=?,updated_at=? WHERE id=?`,
		now, now, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetRelease(id)
}

// Version 当前配置版本（客户端可见的 cfg_* 戳）。
func (s *Service) Version() string {
	var v string
	if err := s.DB.QueryRow(`SELECT value FROM kv WHERE key='config_version'`).Scan(&v); err == nil && v != "" {
		return v
	}
	return "cfg_bootstrap"
}

// AuditLog 最近变更审计。
func (s *Service) AuditLog(limit int) ([]map[string]string, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.DB.Query(`SELECT actor,action,target,after_json,created_at FROM config_audit
		ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]string{}
	for rows.Next() {
		var actor, action, target, after, at string
		if err := rows.Scan(&actor, &action, &target, &after, &at); err != nil {
			return nil, err
		}
		out = append(out, map[string]string{"actor": actor, "action": action, "target": target, "after": after, "at": at})
	}
	return out, rows.Err()
}

func (s *Service) audit(actor, action, target, after string) {
	_, _ = s.DB.Exec(`INSERT INTO config_audit (actor,action,target,after_json,created_at) VALUES(?,?,?,?,?)`,
		actor, action, target, after, s.nowStr())
}

/* ---------- 工具 ---------- */

func newID(prefix string) string {
	return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func round4(f float64) float64 { return math.Round(f*10000) / 10000 }
