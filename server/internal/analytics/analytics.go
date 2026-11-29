// Package analytics —— 管理后台数据底座（5 张核心表 + 事件白名单）。
//
// 口径：ADMIN-CONSOLE-FINAL-REQUIREMENT §10（表字段逐字；r18 起事件白名单由 20 个
// 扩展为「20 个基线 + v7.1 主链路 15 个」，见 EventNames）。
// 原则：OLTP 与报表分开；事实表 append-only；事件不含正文/邮箱/PII；成本/收入以服务端为准。
package analytics

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// EventNames 事件字典白名单（Ingest 只接受这里的名字；改名会断历史漏斗）。
//
// 分组：① 20 个基线事件（v9.15.2，原样保留，不改名不删除）；② v7.1 主链路事件（r19 补齐）。
// 注意：resume_exported 是基线事件，v7.1 直接复用（不再重复定义）。
// 新增事件的 label/触发点/属性说明在 admin2.eventDefs（event_dictionary 初始化）里维护；
// 两处必须同步（admin2 单测断言白名单 ⊂ 字典）。
var EventNames = []string{
	// ① 基线 20（v9.15.2）
	"app_open", "onboarding_started", "onboarding_completed", "mode_selected",
	"feature_used", "brag_created", "resume_exported", "interview_completed",
	"paywall_viewed", "purchase_started", "purchase_succeeded", "subscription_renewed",
	"content_generated", "content_approved", "content_published", "admin_task_completed",
	"source_fetched", "llm_call", "referral_accepted", "data_deleted",
	// ② v7.1 主链路 15（服务端真实业务点上报；P0-2）
	"resume_snapshot_created",
	"review_started", "review_completed", "review_failed",
	"report_viewed", "confirmation_submitted", "template_selected",
	"resume_generated", "resume_generation_failed",
	"merge_created", "merge_confirmed", "brag_organized",
	"variant_created", "direction_explored", "diagnostic_completed",
}

func validEvent(name string) bool {
	for _, n := range EventNames {
		if n == name {
			return true
		}
	}
	return false
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// EventInput 上报事件（§10.4 字段；account_id 由服务端认证补）。
type EventInput struct {
	EventID     string
	EventName   string
	OccurredAt  time.Time
	AccountID   string
	AnonymousID string
	SessionID   string
	Feature     string
	Mode        string
	Plan        string
	Platform    string
	AppVersion  string
	Source      string
	Properties  map[string]any
}

// Ingest 幂等写一条事件（event_id 重复不重复计数），并更新 dim_account/fact_user_day 的当日计数。
func Ingest(db *sql.DB, in EventInput) error {
	if db == nil || !validEvent(in.EventName) {
		return fmt.Errorf("analytics: 未知事件 %q", in.EventName)
	}
	if in.OccurredAt.IsZero() {
		in.OccurredAt = time.Now().UTC()
	}
	if in.EventID == "" {
		in.EventID = newID()
	}
	ts := in.OccurredAt.UTC().Format(time.RFC3339)
	pj := "{}"
	if in.Properties != nil {
		if b, err := json.Marshal(in.Properties); err == nil {
			pj = string(b)
		}
	}
	if in.Source == "" {
		in.Source = "server"
	}
	if in.Platform == "" {
		in.Platform = "server"
	}
	res, err := db.Exec(`INSERT OR IGNORE INTO fact_event(event_id,occurred_at,account_id,anonymous_id,session_id,event_name,feature,mode,plan,platform,app_version,source,properties_json,schema_version)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,1)`, in.EventID, ts, in.AccountID, in.AnonymousID, in.SessionID,
		in.EventName, in.Feature, in.Mode, in.Plan, in.Platform, in.AppVersion, in.Source, pj)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil // 幂等：重复 event_id 不重复计数
	}
	// dim_account：首次出现/当前模式；app_open 记录首次打开
	_, _ = db.Exec(`INSERT INTO dim_account(account_id,created_at,mode_first,mode_current,first_open_at)
		VALUES(?,?,?,?,?) ON CONFLICT(account_id) DO UPDATE SET
		mode_current=CASE WHEN excluded.mode_current<>'' THEN excluded.mode_current ELSE dim_account.mode_current END,
		first_open_at=CASE WHEN dim_account.first_open_at='' AND excluded.first_open_at<>'' THEN excluded.first_open_at ELSE dim_account.first_open_at END`,
		in.AccountID, ts, in.Mode, in.Mode, func() string {
			if in.EventName == "app_open" {
				return ts
			}
			return ""
		}())
	day := in.OccurredAt.UTC().Format("2006-01-02")
	_, _ = db.Exec(`INSERT OR IGNORE INTO fact_user_day(date,account_id,mode,plan) VALUES(?,?,?,?)`,
		day, in.AccountID, in.Mode, func() string {
			if in.Plan == "" {
				return "free"
			}
			return in.Plan
		}())
	switch in.EventName {
	case "app_open":
		_, _ = db.Exec(`UPDATE fact_user_day SET opened=1 WHERE date=? AND account_id=?`, day, in.AccountID)
	case "feature_used":
		_, _ = db.Exec(`UPDATE fact_user_day SET used=1 WHERE date=? AND account_id=?`, day, in.AccountID)
		if in.Feature != "" {
			_, _ = db.Exec(`UPDATE fact_user_day SET features_used_json=json_set(
				CASE WHEN json_valid(features_used_json) THEN features_used_json ELSE '{}' END,
				'$.'||?, COALESCE(CAST(json_extract(features_used_json,'$.'||?) AS REAL),0)+1) WHERE date=? AND account_id=?`,
				in.Feature, in.Feature, day, in.AccountID)
		}
	case "brag_created":
		_, _ = db.Exec(`UPDATE fact_user_day SET brags_created=brags_created+1, used=1 WHERE date=? AND account_id=?`, day, in.AccountID)
	case "resume_exported":
		_, _ = db.Exec(`UPDATE fact_user_day SET resume_exports=resume_exports+1, used=1 WHERE date=? AND account_id=?`, day, in.AccountID)
	case "interview_completed":
		_, _ = db.Exec(`UPDATE fact_user_day SET interviews_completed=interviews_completed+1, used=1 WHERE date=? AND account_id=?`, day, in.AccountID)
	case "purchase_succeeded", "subscription_renewed":
		_, _ = db.Exec(`UPDATE fact_user_day SET is_paid=1 WHERE date=? AND account_id=?`, day, in.AccountID)
	}
	return nil
}

// Record 便捷入口：服务端内部事件（自动生成 event_id）。
func Record(db *sql.DB, accountID, mode, name string, props map[string]any, at time.Time) error {
	feature := ""
	if props != nil {
		feature = strings.TrimSpace(fmt.Sprint(props["feature"]))
	}
	return Ingest(db, EventInput{EventName: name, AccountID: accountID, Mode: mode, Feature: feature,
		Properties: props, OccurredAt: at, Source: "server", Platform: "server"})
}

// MarkPlan 更新账号当前 plan（购买/订阅成功时调用）。
func MarkPlan(db *sql.DB, accountID, plan string) {
	if db == nil || accountID == "" || plan == "" {
		return
	}
	_, _ = db.Exec(`UPDATE dim_account SET plan_current=? WHERE account_id=?`, plan, accountID)
	_, _ = db.Exec(`UPDATE fact_user_day SET plan=? WHERE account_id=?`, plan, accountID)
}

// MarkLLM 把当日 LLM 调用/成本累加到 fact_user_day（与 fact_llm_call 同源）。
func MarkLLM(db *sql.DB, accountID string, at time.Time, cost float64) {
	if db == nil || accountID == "" {
		return
	}
	day := at.UTC().Format("2006-01-02")
	_, _ = db.Exec(`INSERT OR IGNORE INTO fact_user_day(date,account_id) VALUES(?,?)`, day, accountID)
	_, _ = db.Exec(`UPDATE fact_user_day SET llm_calls=llm_calls+1, llm_cost_usd=llm_cost_usd+? WHERE date=? AND account_id=?`, cost, day, accountID)
}

// RoleMatrix 8 个角色（系统 → 团队与权限；与需求 §5 对齐）。
var RoleMatrix = []struct{ Role, Owner, Can, Cannot string }{
	{"Super Admin", "Founder", "全部；发布/回滚；角色授予", "不能单人批准价格/免费额度（需 Product+Finance）"},
	{"Ops", "运营负责人", "内容/运营计划/任务/数据", "不能改价格/权益/LLM Key"},
	{"Product", "产品负责人", "SKU/权益/用户流程/模板/实验（提案）", "不能改 LLM Key/渠道密钥；价格需 Finance 第二签"},
	{"Platform", "平台工程", "AI 模型与路由/Prompt/渠道/来源/合规", "不能改 SKU 价格"},
	{"Finance", "财务", "价格/退款/收入/对账（第二签）", "不能改 Prompt/渠道"},
	{"Content", "内容负责人", "内容生成/审核/发布", "不能改价格/模型"},
	{"Support", "客服", "只读 + 工单", "不能改配置"},
	{"School Admin", "学校管理员", "学校 Console（聚合/名单/报表）", "不能进主后台"},
}

// EnsureRoles 幂等写入角色矩阵。
func EnsureRoles(db *sql.DB) error {
	if db == nil {
		return nil
	}
	for _, r := range RoleMatrix {
		cj, _ := json.Marshal([]string{r.Can})
		nj, _ := json.Marshal([]string{r.Cannot})
		if _, err := db.Exec(`INSERT INTO admin_roles(role,can_json,cannot_json,owner,note) VALUES(?,?,?,?,?)
			ON CONFLICT(role) DO UPDATE SET can_json=excluded.can_json,cannot_json=excluded.cannot_json,owner=excluded.owner,note=excluded.note`,
			r.Role, string(cj), string(nj), r.Owner, r.Role+" 默认职责"); err != nil {
			return err
		}
	}
	return nil
}

// Backfill 一次性回填（幂等）：账号维度 / LLM 调用 / 收入事实。只补事实表，不改业务表。
func Backfill(db *sql.DB) error {
	if db == nil {
		return nil
	}
	_, _ = db.Exec(`INSERT OR IGNORE INTO dim_account(account_id,created_at,mode_current,plan_current,first_source)
		SELECT id, COALESCE(created_at,''), COALESCE(account_mode,''), 'free', 'backfill' FROM accounts`)
	_, _ = db.Exec(`INSERT OR IGNORE INTO fact_llm_call(call_id,account_id,occurred_at,feature,slot,provider,model,tokens_in,tokens_out,cached_tokens,cost_usd,latency_ms,success,campaign_id)
		SELECT 'llm_'||id, account_id, created_at, biz_type, slot, provider, model, tokens_in, tokens_out, cached_tokens, cost_usd, latency_ms, ok, biz_id
		FROM llm_calls`)
	_, _ = db.Exec(`INSERT OR IGNORE INTO fact_revenue(transaction_id,account_id,occurred_at,type,plan,market,gross_usd,net_usd,channel)
		SELECT id, account_id, COALESCE(NULLIF(paid_at,''),created_at), 'purchase', sku, currency, amount_cents/100.0, amount_cents/100.0, provider
		FROM payment_orders WHERE status IN ('paid','succeeded')`)
	return nil
}
