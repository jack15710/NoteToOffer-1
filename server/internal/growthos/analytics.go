package growthos

import (
	"database/sql"
	"math"
	"strings"
	"time"
)

/* ---------- 归因 ---------- */

// execer 兼容 *sql.DB / *sql.Tx。
type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

// insertAttribution 写一条归因（全部参数化；事件名小写归一）。
func insertAttribution(ex execer, subjectID, subjectKind, channel, campaign, utmSource, utmMedium, utmContent, referralCode, event string, at time.Time) error {
	subjectID = strings.TrimSpace(subjectID)
	event = strings.ToLower(strings.TrimSpace(event))
	if subjectID == "" || event == "" {
		return Err("BAD_REQUEST", "归因 subject_id 与 event 必填")
	}
	subjectKind = strings.ToLower(strings.TrimSpace(subjectKind))
	if subjectKind == "" {
		subjectKind = "contact"
	}
	if _, err := ex.Exec(`INSERT INTO growth_attribution(
		id, subject_id, subject_kind, channel, campaign, utm_source, utm_medium, utm_content,
		referral_code, event, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		newID("attr"), clipRunes(subjectID, 200), clipRunes(subjectKind, 40),
		clipRunes(strings.TrimSpace(channel), 80), clipRunes(strings.TrimSpace(campaign), 200),
		clipRunes(strings.TrimSpace(utmSource), 120), clipRunes(strings.TrimSpace(utmMedium), 120),
		clipRunes(strings.TrimSpace(utmContent), 200), clipRunes(strings.TrimSpace(referralCode), 120),
		clipRunes(event, 80), ts(at)); err != nil {
		return internalErr("写归因", err)
	}
	return nil
}

// TrackAttribution 归因事件写入（路由/渠道回调均走这里）。
func (s *Service) TrackAttribution(subjectID, subjectKind, channel, campaign, utmSource, utmMedium, utmContent, referralCode, event string) error {
	return insertAttribution(s.DB, subjectID, subjectKind, channel, campaign,
		utmSource, utmMedium, utmContent, referralCode, event, s.now())
}

// trackAttributionTx 事务内写归因（自动化/退订/任务完成与主状态同事务）。
func trackAttributionTx(tx *sql.Tx, subjectID, subjectKind, channel, campaign, utmSource, utmMedium, utmContent, referralCode, event string, at time.Time) error {
	return insertAttribution(tx, subjectID, subjectKind, channel, campaign,
		utmSource, utmMedium, utmContent, referralCode, event, at)
}

/* ---------- 指标 ---------- */

// Analytics 运营指标（口径见各字段注释）。
type Analytics struct {
	Contacts           int            `json:"contacts"`
	NewContacts7d      int            `json:"new_contacts_7d"`
	ByChannel          map[string]int `json:"by_channel"`
	EmailSent          int            `json:"email_sent"`
	EmailOpened        int            `json:"email_opened"`
	EmailClicked       int            `json:"email_clicked"`
	EmailUnsub         int            `json:"email_unsub"`
	ReferralK          float64        `json:"referral_k"`
	TasksDone          int            `json:"tasks_done"`
	TasksOpen          int            `json:"tasks_open"`
	AssistedAvgMinutes float64        `json:"assisted_avg_minutes"`
	InboxOpen          int            `json:"inbox_open"`
	AutoResolved       int            `json:"auto_resolved"`
}

// Analytics 聚合指标。
//
// 口径：
//   - ByChannel：联系人来源渠道（source 优先，回落 utm_source，空记 direct）；
//   - Email*：growth_attribution 对应事件计数（email_sent/opened/clicked/unsub 及常见别名）；
//   - ReferralK：referral_success 去重人数 ÷ 发出过 referral（referral_sent 且有 referral_code）的去重人数；
//   - TasksOpen：非 done/skipped/expired；AssistedAvgMinutes：assisted_publish 完成耗时分均；
//   - AutoResolved：存在 auto=1 outbound 消息的线程数；InboxOpen：status=open 线程数。
func (s *Service) Analytics() (Analytics, error) {
	a := Analytics{ByChannel: map[string]int{}}
	now := s.now()
	weekAgo := ts(now.Add(-7 * 24 * time.Hour))

	count := func(q string, args ...any) (int, error) {
		var n int
		if err := s.DB.QueryRow(q, args...).Scan(&n); err != nil {
			return 0, internalErr("统计指标", err)
		}
		return n, nil
	}

	var err error
	if a.Contacts, err = count(`SELECT COUNT(*) FROM contacts`); err != nil {
		return a, err
	}
	if a.NewContacts7d, err = count(`SELECT COUNT(*) FROM contacts WHERE created_at>=?`, weekAgo); err != nil {
		return a, err
	}

	rows, err := s.DB.Query(`SELECT COALESCE(NULLIF(source,''), NULLIF(utm_source,''), 'direct') ch, COUNT(*)
		FROM contacts GROUP BY ch ORDER BY ch ASC`)
	if err != nil {
		return a, internalErr("统计指标", err)
	}
	for rows.Next() {
		var ch string
		var n int
		if err := rows.Scan(&ch, &n); err != nil {
			rows.Close()
			return a, internalErr("统计指标", err)
		}
		a.ByChannel[ch] = n
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return a, internalErr("统计指标", err)
	}
	rows.Close()

	if err := s.DB.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN event IN ('email_sent','email_send','sent','send') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN event IN ('email_opened','email_open','opened','open') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN event IN ('email_clicked','email_click','clicked','click') THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN event IN ('email_unsub','email_unsubscribe','unsubscribe','unsubscribed','unsub') THEN 1 ELSE 0 END),0)
		FROM growth_attribution`).Scan(&a.EmailSent, &a.EmailOpened, &a.EmailClicked, &a.EmailUnsub); err != nil {
		return a, internalErr("统计指标", err)
	}

	var referrers, referred int
	if referrers, err = count(`SELECT COUNT(DISTINCT subject_id) FROM growth_attribution
		WHERE event='referral_sent' AND referral_code<>''`); err != nil {
		return a, err
	}
	if referred, err = count(`SELECT COUNT(DISTINCT subject_id) FROM growth_attribution
		WHERE event='referral_success'`); err != nil {
		return a, err
	}
	if referrers > 0 {
		a.ReferralK = math.Round(float64(referred)/float64(referrers)*100) / 100
	}

	if a.TasksDone, err = count(`SELECT COUNT(*) FROM ops_tasks WHERE status='done'`); err != nil {
		return a, err
	}
	if a.TasksOpen, err = count(`SELECT COUNT(*) FROM ops_tasks WHERE status NOT IN ('done','skipped','expired')`); err != nil {
		return a, err
	}

	var assistedAvg float64
	if err := s.DB.QueryRow(`SELECT COALESCE(AVG((julianday(done_at)-julianday(created_at))*1440.0),0) FROM (
			SELECT t.created_at AS created_at,
				(SELECT MIN(e.created_at) FROM ops_task_events e
				 WHERE e.task_id=t.id AND e.action IN ('complete','completed','done')) AS done_at
			FROM ops_tasks t WHERE t.kind='assisted_publish' AND t.status='done'
		) AS t WHERE done_at IS NOT NULL AND done_at<>''`).Scan(&assistedAvg); err != nil {
		return a, internalErr("统计指标", err)
	}
	a.AssistedAvgMinutes = math.Round(assistedAvg*10) / 10

	if a.InboxOpen, err = count(`SELECT COUNT(*) FROM inbox_threads WHERE status='open'`); err != nil {
		return a, err
	}
	if a.AutoResolved, err = count(`SELECT COUNT(DISTINCT thread_id) FROM inbox_messages WHERE direction='out' AND auto=1`); err != nil {
		return a, err
	}
	return a, nil
}
