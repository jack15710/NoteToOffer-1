// v71_analytics.go — v7.1 服务端埋点接线（HTTP 层真实成功点）。
//
// 分工：
//   - resume 域内的异步/同步业务（快照 / P1 / P2 / 整理 / 变体 / 方向 / 体检）在 resume 包
//     的真实成功/失败点通过 Service.Emit 上报（见 internal/resume/events.go）；
//   - 纯 HTTP 动作（首次看报告 / 提交确认 / 选模板 / 导出 / merge 创建与采用）在本文件接线。
//
// 纪律（P0-2）：
//   - 只在业务成功/失败点写，不写假事件；属性只放 ID/枚举/计数/时长；
//   - 同一次动作不重复刷：里程碑事件用 deterministic event_id + INSERT OR IGNORE 去重
//     （report_viewed 按 review_id、template_selected 按 rewrite+template、merge_confirmed 按 session）；
//   - 埋点失败不影响业务响应（best-effort）。
package httpapi

import (
	"time"

	"pivotpath/server/internal/analytics"
)

// trackV71 记一条服务端事件（best-effort；事件名必须在 analytics.EventNames 白名单内）。
func (s *Server) trackV71(accountID, name string, props map[string]any) {
	if s == nil || s.Store == nil || accountID == "" {
		return
	}
	_ = analytics.Record(s.Store.DB, accountID, "", name, props, time.Now())
}

// trackV71Once 记一条「里程碑」事件：event_id 由业务键固定，重复调用 INSERT OR IGNORE 不重复计数。
// eventID 必须包含业务唯一键（例如 "report_viewed:<review_id>"）。
func (s *Server) trackV71Once(accountID, eventID, name string, props map[string]any) {
	if s == nil || s.Store == nil || accountID == "" || eventID == "" {
		return
	}
	_ = analytics.Ingest(s.Store.DB, analytics.EventInput{
		EventID:    eventID,
		EventName:  name,
		OccurredAt: time.Now(),
		AccountID:  accountID,
		Source:     "server",
		Platform:   "server",
		Properties: props,
	})
}

// tierOf 账号当前层级（埋点属性用；失败回落 free，不影响业务）。
func (s *Server) tierOf(accountID string) string {
	if s.Resume == nil {
		return ""
	}
	tier, err := s.Resume.Tier(accountID)
	if err != nil || tier == "" {
		return "free"
	}
	return tier
}

// trackReportViewed 报告首次读取埋点：同一 review_id 只记一次（幂等 event_id）。
// 首次成功读取 = 用户真正看到报告（GET 返回 200 之后）；重复刷新/多端读取不重复计数。
func (s *Server) trackReportViewed(accountID string, out map[string]any) {
	if out == nil {
		return
	}
	rid := apiString(out["review_id"])
	if rid == "" {
		return
	}
	props := map[string]any{"review_id": rid}
	if tier := s.tierOf(accountID); tier != "" {
		props["tier"] = tier
	}
	if kind := apiString(out["kind"]); kind != "" {
		props["kind"] = kind
	}
	s.trackV71Once(accountID, "report_viewed:"+rid, "report_viewed", props)
}
