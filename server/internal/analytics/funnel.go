// funnel.go — v7.1 完整漏斗定义（agg_funnel_daily 的唯一来源）。
//
// 口径（PRODUCTION-READINESS-v7.1 §2 P0-2）：
//   - 固定 12 行，按 Ord 展示；当天没有事件的步也写 0（Admin 固定行，不因缺事件断档）；
//   - step 名是聚合表的主键列，改名会断历史查询：旧 5 步里的 open / onboarding / paywall /
//     purchase 原样保留；旧第 3 步 feature 被更细的简历步骤替代（feature_used 事实仍在
//     fact_event / fact_feature_day，可直接查，不在本漏斗里重复）。
//   - 本文件只定义「步名 ↔ 事件名 ↔ 顺序」，不写 SQL；ETL 与 Admin 页面都从这里取顺序。
package analytics

// FunnelStep 漏斗的一步：Ord 为展示顺序（1 起），Step 为 agg_funnel_daily.step，
// EventName 为 fact_event.event_name（COUNT DISTINCT account_id）。
type FunnelStep struct {
	Ord       int
	Step      string
	EventName string
	Label     string
}

// FunnelSteps v7.1 完整漏斗（固定 12 行；顺序即 ord）。
//
// 语义：open → onboarding → snapshot → review_started → review_completed → report_viewed →
// confirmation → template → generated → exported；paywall / purchase 是并行的商业化两步。
var FunnelSteps = []FunnelStep{
	{1, "open", "app_open", "打开"},
	{2, "onboarding", "onboarding_completed", "完成 onboarding"},
	{3, "snapshot", "resume_snapshot_created", "创建简历快照"},
	{4, "review_started", "review_started", "发起评审"},
	{5, "review_completed", "review_completed", "评审完成"},
	{6, "report_viewed", "report_viewed", "首次看报告"},
	{7, "confirmation", "confirmation_submitted", "确认修改"},
	{8, "template", "template_selected", "选择模板"},
	{9, "generated", "resume_generated", "生成简历"},
	{10, "exported", "resume_exported", "导出简历"},
	{11, "paywall", "paywall_viewed", "看到付费墙"},
	{12, "purchase", "purchase_succeeded", "付费成功"},
}

// FunnelOrd 返回 step 的展示顺序；未知 step 返回 999（排在固定行之后，不丢行）。
func FunnelOrd(step string) int {
	for _, s := range FunnelSteps {
		if s.Step == step {
			return s.Ord
		}
	}
	return 999
}

// FunnelLabel 返回 step 的中文展示名；未知 step 原样返回（旧/自定义行也能显示）。
func FunnelLabel(step string) string {
	for _, s := range FunnelSteps {
		if s.Step == step {
			return s.Label
		}
	}
	return step
}
