// etl.go — §10.6 日聚合（按需求 SQL 逐字实现；先删当天再重算，单事务，重跑不翻倍）。
package analytics

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// nextDayUTC 返回 day 的次日（YYYY-MM-DD）；day 已在 RunETL 入口校验过格式。
func nextDayUTC(day string) string {
	d, err := time.Parse("2006-01-02", day)
	if err != nil {
		return day
	}
	return d.AddDate(0, 0, 1).Format("2006-01-02")
}

// RunETL 依次跑：llm/revenue 回填 → fact_user_day → fact_feature_day →
// agg_daily_overview → agg_funnel_daily；返回各表行数（幂等校验用）。
func RunETL(db *sql.DB, day string) (map[string]int, error) {
	if _, err := time.Parse("2006-01-02", day); err != nil {
		return nil, fmt.Errorf("day 必须是 YYYY-MM-DD：%w", err)
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339)
	var jobID int64
	if res, e := tx.Exec(`INSERT INTO job_runs(job,date,status,started_at) VALUES('daily_agg',?,'running',?)`, day, now); e == nil {
		jobID, _ = res.LastInsertId()
	}
	fail := func(e error) (map[string]int, error) {
		if jobID > 0 {
			_, _ = db.Exec(`UPDATE job_runs SET status='failed',error=?,finished_at=? WHERE id=?`, e.Error(), time.Now().UTC().Format(time.RFC3339), jobID)
		}
		return nil, e
	}
	exec := func(q string, args ...any) error { _, e := tx.Exec(q, args...); return e }

	// 1) 原始事实回填（幂等；缺列用 COALESCE/空串，不让日聚合失败）
	if err := exec(`INSERT OR IGNORE INTO fact_llm_call(call_id,account_id,occurred_at,feature,slot,provider,model,route_id,tokens_in,tokens_out,cached_tokens,cost_usd,latency_ms,success,campaign_id)
		SELECT 'llm_'||id, account_id, created_at, COALESCE(feature,''), COALESCE(slot,''), COALESCE(supplier,''), COALESCE(model,''),
		 COALESCE(route_id,''), COALESCE(tokens_in,0), COALESCE(tokens_out,0), COALESCE(cached_tokens,0),
		 COALESCE(cost_usd_real,cost_usd,0), COALESCE(latency_ms,0), COALESCE(ok,1), COALESCE(campaign_id,'')
		FROM llm_calls WHERE created_at>=?||'T00:00:00Z' AND created_at<date(?,'+1 day')||'T00:00:00Z'`, day, day); err != nil {
		return fail(err)
	}
	// 订单正数 + 退款负数（状态枚举以代码为准：paid/partially_refunded/refunded；不存在 succeeded/completed）
	// v9.15.3 修复：payment_orders.id 本身已带 po_ 前缀（newID("po_")）——旧写法 'po_'||id 会生成
	// po_po_* 与 analytics.Backfill 的 id 写法重复入账（同笔订单两行、收入翻倍）。
	if err := exec(`INSERT OR IGNORE INTO fact_revenue(transaction_id,account_id,billing_account_id,occurred_at,type,plan,market,gross_usd,net_usd,payment_fee_usd,coupon,channel)
		SELECT id, account_id, account_id, COALESCE(NULLIF(paid_at,''),created_at), 'purchase', sku, 'US',
		 amount_cents/100.0, amount_cents/100.0, 0, coupon_code, provider
		FROM payment_orders WHERE status IN ('paid','partially_refunded','refunded')
		 AND COALESCE(NULLIF(paid_at,''),created_at)>=?||'T00:00:00Z' AND COALESCE(NULLIF(paid_at,''),created_at)<date(?,'+1 day')||'T00:00:00Z'`, day, day); err != nil {
		return fail(err)
	}
	if err := exec(`INSERT OR IGNORE INTO fact_revenue(transaction_id,account_id,billing_account_id,occurred_at,type,plan,market,gross_usd,net_usd,payment_fee_usd,coupon,channel)
		SELECT r.id, o.account_id, o.account_id, r.created_at, 'refund', o.sku, 'US',
		 -r.amount_cents/100.0, -r.amount_cents/100.0, 0, '', o.provider
		FROM refunds r JOIN payment_orders o ON o.id=r.order_id
		WHERE r.status='succeeded' AND r.created_at>=?||'T00:00:00Z' AND r.created_at<date(?,'+1 day')||'T00:00:00Z'`, day, day); err != nil {
		return fail(err)
	}

	// 2) fact_user_day（§10.6.2 原文）
	if err := exec(`DELETE FROM fact_user_day WHERE date=?`, day); err != nil {
		return fail(err)
	}
	if err := exec(`INSERT INTO fact_user_day(date,account_id,mode,plan,opened,used,features_used_json,brags_created,coach_calls,resume_exports,interviews_completed,llm_calls,llm_cost_usd,revenue_usd,is_paid)
		WITH accounts AS (
		 SELECT account_id FROM dim_account
		 UNION SELECT account_id FROM fact_event WHERE occurred_at>=?||'T00:00:00Z' AND occurred_at<date(?,'+1 day')||'T00:00:00Z'
		 UNION SELECT account_id FROM fact_llm_call WHERE occurred_at>=?||'T00:00:00Z' AND occurred_at<date(?,'+1 day')||'T00:00:00Z'
		 UNION SELECT account_id FROM fact_revenue WHERE occurred_at>=?||'T00:00:00Z' AND occurred_at<date(?,'+1 day')||'T00:00:00Z'
		), ev AS (
		 SELECT account_id,
		  MAX(CASE WHEN event_name='app_open' THEN 1 ELSE 0 END) AS opened,
		  MAX(CASE WHEN event_name='feature_used' THEN 1 ELSE 0 END) AS used,
		  SUM(CASE WHEN event_name='brag_created' THEN 1 ELSE 0 END) AS brags_created,
		  SUM(CASE WHEN event_name='resume_exported' THEN 1 ELSE 0 END) AS resume_exports,
		  SUM(CASE WHEN event_name='interview_completed' THEN 1 ELSE 0 END) AS interviews_completed
		 FROM fact_event WHERE occurred_at>=?||'T00:00:00Z' AND occurred_at<date(?,'+1 day')||'T00:00:00Z' GROUP BY account_id
		), feat AS (
		 SELECT account_id,feature,COUNT(*) cnt FROM fact_event
		 WHERE event_name='feature_used' AND feature<>'' AND occurred_at>=?||'T00:00:00Z' AND occurred_at<date(?,'+1 day')||'T00:00:00Z'
		 GROUP BY account_id,feature
		), featj AS (
		 SELECT account_id,json_group_object(feature,cnt) features_used_json FROM feat GROUP BY account_id
		), llm AS (
		 SELECT account_id,COUNT(*) llm_calls,COALESCE(SUM(cost_usd),0) llm_cost_usd,
		  SUM(CASE WHEN feature='brag_coach' OR slot='S34V2' THEN 1 ELSE 0 END) coach_calls
		 FROM fact_llm_call WHERE occurred_at>=?||'T00:00:00Z' AND occurred_at<date(?,'+1 day')||'T00:00:00Z' GROUP BY account_id
		), rev AS (
		 SELECT account_id,COALESCE(SUM(net_usd),0) revenue_usd FROM fact_revenue
		 WHERE occurred_at>=?||'T00:00:00Z' AND occurred_at<date(?,'+1 day')||'T00:00:00Z' GROUP BY account_id
		)
		SELECT ?,a.account_id,COALESCE(d.mode_current,''),COALESCE(d.plan_current,'free'),
		 COALESCE(ev.opened,0),COALESCE(ev.used,0),COALESCE(featj.features_used_json,'{}'),
		 COALESCE(ev.brags_created,0),COALESCE(llm.coach_calls,0),COALESCE(ev.resume_exports,0),COALESCE(ev.interviews_completed,0),
		 COALESCE(llm.llm_calls,0),COALESCE(llm.llm_cost_usd,0),COALESCE(rev.revenue_usd,0),
		 CASE WHEN COALESCE(d.plan_current,'free')<>'free' THEN 1 WHEN COALESCE(rev.revenue_usd,0)>0 THEN 1 ELSE 0 END
		FROM accounts a LEFT JOIN dim_account d ON d.account_id=a.account_id
		LEFT JOIN ev ON ev.account_id=a.account_id LEFT JOIN featj ON featj.account_id=a.account_id
		LEFT JOIN llm ON llm.account_id=a.account_id LEFT JOIN rev ON rev.account_id=a.account_id`,
		day, day, day, day, day, day, day, day, day, day, day, day, day, day, day); err != nil {
		return fail(err)
	}

	// 3) fact_feature_day（§10.6.3）
	if err := exec(`DELETE FROM fact_feature_day WHERE date=?`, day); err != nil {
		return fail(err)
	}
	if err := exec(`INSERT INTO fact_feature_day(date,account_id,feature,uses,last_used_at)
		SELECT ?,account_id,feature,COUNT(*),MAX(occurred_at) FROM fact_event
		WHERE event_name='feature_used' AND feature<>'' AND occurred_at>=?||'T00:00:00Z' AND occurred_at<date(?,'+1 day')||'T00:00:00Z'
		GROUP BY account_id,feature`, day, day, day); err != nil {
		return fail(err)
	}

	// 4) agg_daily_overview（§10.6.4）
	if err := exec(`DELETE FROM agg_daily_overview WHERE date=?`, day); err != nil {
		return fail(err)
	}
	if err := exec(`INSERT INTO agg_daily_overview(date,downloads,first_opens,new_accounts,dau_open,dau_use,payers,revenue_usd,llm_cost_usd,posts_published)
		SELECT ?,
		 COALESCE((SELECT SUM(downloads) FROM fact_store_download WHERE date=?),0),
		 COALESCE((SELECT COUNT(*) FROM dim_account WHERE substr(first_open_at,1,10)=?),0),
		 COALESCE((SELECT COUNT(*) FROM dim_account WHERE substr(created_at,1,10)=?),0),
		 COALESCE((SELECT SUM(opened) FROM fact_user_day WHERE date=?),0),
		 COALESCE((SELECT SUM(used) FROM fact_user_day WHERE date=?),0),
		 COALESCE((SELECT COUNT(*) FROM fact_user_day WHERE date=? AND revenue_usd>0),0),
		 COALESCE((SELECT SUM(revenue_usd) FROM fact_user_day WHERE date=?),0),
		 COALESCE((SELECT SUM(llm_cost_usd) FROM fact_user_day WHERE date=?),0),
		 COALESCE((SELECT COUNT(*) FROM fact_event WHERE event_name='content_published' AND occurred_at>=?||'T00:00:00Z' AND occurred_at<date(?,'+1 day')||'T00:00:00Z'),0)`,
		day, day, day, day, day, day, day, day, day, day, day); err != nil {
		return fail(err)
	}

	// 5) agg_funnel_daily（v7.1：固定 12 行，当天参与人数；没有事件的步也写 0）
	// 步名/顺序/事件名唯一来源 = FunnelSteps（funnel.go），ETL 与 Admin 页面共用。
	// day 已校验为 YYYY-MM-DD，事件 occurred_at 统一写 RFC3339 UTC → 可直接字典序比较。
	if err := exec(`DELETE FROM agg_funnel_daily WHERE date=?`, day); err != nil {
		return fail(err)
	}
	dayStart, dayEnd := day+"T00:00:00Z", nextDayUTC(day)+"T00:00:00Z"
	values := make([]string, 0, len(FunnelSteps))
	args := make([]any, 0, 1+len(FunnelSteps)*3+2)
	for _, st := range FunnelSteps {
		values = append(values, "(?,?,?)")
		args = append(args, st.Step, st.Ord, st.EventName)
	}
	args = append(args, day, dayStart, dayEnd)
	if err := exec(`INSERT INTO agg_funnel_daily(date,step,users)
		WITH steps(step,ord,event_name) AS (VALUES `+strings.Join(values, ",")+`)
		SELECT ?,s.step,COUNT(DISTINCT e.account_id) FROM steps s
		LEFT JOIN fact_event e ON e.event_name=s.event_name AND e.occurred_at>=? AND e.occurred_at<?
		GROUP BY s.step,s.ord ORDER BY s.ord`, args...); err != nil {
		return fail(err)
	}

	counts := map[string]int{}
	for k, q := range map[string]string{
		"fact_user_day":      `SELECT COUNT(*) FROM fact_user_day WHERE date=?`,
		"fact_feature_day":   `SELECT COUNT(*) FROM fact_feature_day WHERE date=?`,
		"agg_daily_overview": `SELECT COUNT(*) FROM agg_daily_overview WHERE date=?`,
		"agg_funnel_daily":   `SELECT COUNT(*) FROM agg_funnel_daily WHERE date=?`,
		"fact_llm_call":      `SELECT COUNT(*) FROM fact_llm_call WHERE substr(occurred_at,1,10)=?`,
		"fact_revenue":       `SELECT COUNT(*) FROM fact_revenue WHERE substr(occurred_at,1,10)=?`,
	} {
		var n int
		if err := tx.QueryRow(q, day).Scan(&n); err != nil {
			return fail(err)
		}
		counts[k] = n
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	if jobID > 0 {
		_, _ = db.Exec(`UPDATE job_runs SET status='done',finished_at=? WHERE id=?`, time.Now().UTC().Format(time.RFC3339), jobID)
	}
	return counts, nil
}

// RecordStoreDownload 商店后台下载导入（按日，非 per-user）。
func RecordStoreDownload(db *sql.DB, day, platform, country string, downloads int) error {
	_, err := db.Exec(`INSERT INTO fact_store_download(date,platform,country,downloads,source) VALUES(?,?,?,?,'store')
		ON CONFLICT(date,platform,country) DO UPDATE SET downloads=excluded.downloads`, day, platform, country, downloads)
	return err
}
