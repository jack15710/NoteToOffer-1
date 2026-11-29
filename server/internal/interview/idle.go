// idle.go — 面试沉默超时（r69）：前端 20s 提示 / 再 20s 自动结束；后端 sweeper 兜底。
//
// 规则（用户拍板）：
//   - 前端到 idle_prompt_seconds（默认 20s）无输入 → 提示「可以跳过或说说思路」；
//   - 再 idle_abandon_seconds（默认 20s）仍无输入 → 自动结束本场，按已答内容出报告；
//   - 后端兜底：last_activity_at 超过 prompt+abandon+缓冲（30s）无任何 turn/心跳 →
//     自动走 Finish 出报告（ended_reason=idle_timeout）；超过场次时长上限 → ended_reason=expired。
//   - 任何结束都以 interview_reports 是否存在为唯一「已完成」判据。
package interview

import (
	"database/sql"
	"strings"
	"sync"
	"time"
)

// idleSweepBufferSeconds 后端兜底缓冲：给前端最后一次心跳/网络抖动留出余量。
const idleSweepBufferSeconds = 30

// idleSweepInterval 后台 sweeper 周期。
const idleSweepInterval = 30 * time.Second

var idleSweeperOnce sync.Once

// IdleWindows 返回（提示阈值, 提示后等待）秒；配置缺失/非法回退 20/20。
func (s *Service) IdleWindows() (prompt, abandon int) {
	if s == nil || s.Cfg == nil {
		return 20, 20
	}
	iv := s.Cfg.Server().Interview
	prompt, abandon = iv.IdlePromptSeconds, iv.IdleAbandonSeconds
	if prompt <= 0 {
		prompt = 20
	}
	if abandon <= 0 {
		abandon = 20
	}
	return
}

// IdleCutoff 后端判定弃场的时间点（prompt + abandon + 缓冲）。
func (s *Service) IdleCutoff(now time.Time) time.Time {
	prompt, abandon := s.IdleWindows()
	hard := s.Cfg.Server().Interview.HardStopSeconds
	if hard <= 0 {
		hard = 120
	}
	return now.Add(-time.Duration(prompt+abandon+hard) * time.Second)
}

// Touch 心跳只刷新连接时间（updated_at），**不刷新 last_activity_at**（r72）。
func (s *Service) Touch(accountID, sid string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	res, execErr := s.DB.Exec(`UPDATE interview_sessions SET updated_at=?
		WHERE id=? AND account_id=? AND state IN ('asking','followup','finished','in_progress')`,
		now, sid, accountID)
	if execErr != nil {
		return err("INTERNAL", execErr.Error())
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return err("NOT_FOUND", "会话不存在或已结束")
	}
	return nil
}

// TouchUserInput 真实用户输入/作答（ASR partial、文本作答）才刷新活动时间（r72）。
func (s *Service) TouchUserInput(accountID, sid string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, execErr := s.DB.Exec(`UPDATE interview_sessions SET last_activity_at=?, updated_at=?
		WHERE id=? AND account_id=? AND state IN ('asking','followup','finished','in_progress')`,
		now, now, sid, accountID)
	if execErr != nil {
		return err("INTERNAL", execErr.Error())
	}
	return nil
}

// Heartbeat 客户端心跳（面试间每几秒一次/关键交互时调用）：返回当前状态与两个阈值。
// 规则：只有 asking 阶段的会话能续命；已出报告的会话不再续命。
func (s *Service) Heartbeat(accountID, sid string) (map[string]any, error) {
	if terr := s.Touch(accountID, sid); terr != nil {
		return nil, terr
	}
	prompt, abandon := s.IdleWindows()
	sess, ok := s.session(accountID, sid)
	if !ok {
		return nil, err("NOT_FOUND", "会话不存在")
	}
	return map[string]any{
		"session_id": sid, "state": sess.State,
		"idle_prompt_seconds": prompt, "idle_abandon_seconds": abandon,
		"server_timeout_seconds": prompt + abandon + idleSweepBufferSeconds,
	}, nil
}

// SweepIdleSessions 全账号兜底扫描：把沉默超时/超时长的进行中场次自动结束并出报告。
// 返回本轮结束的场次数（幂等：已出报告的场次不会被重复处理）。
func (s *Service) SweepIdleSessions(now time.Time) int {
	return s.sweepIdle("", now)
}

// sweepIdle accountID 为空 = 全账号；返回结束场次数。
func (s *Service) sweepIdle(accountID string, now time.Time) int {
	if s == nil || s.DB == nil {
		return 0
	}
	q := `SELECT id, account_id, created_at,
		COALESCE(NULLIF(last_activity_at,''), NULLIF(updated_at,''), created_at)
		FROM interview_sessions
		WHERE state IN ('asking','followup','finished','in_progress','reported')
		  AND NOT EXISTS (SELECT 1 FROM interview_reports r WHERE r.session_id=interview_sessions.id)`
	args := []any{}
	if strings.TrimSpace(accountID) != "" {
		q += ` AND account_id=?`
		args = append(args, accountID)
	}
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return 0
	}
	type cand struct{ id, account, created, last string }
	cands := []cand{}
	for rows.Next() {
		var c cand
		if rows.Scan(&c.id, &c.account, &c.created, &c.last) == nil {
			cands = append(cands, c)
		}
	}
	rows.Close()

	idleCut := s.IdleCutoff(now)
	maxMinutes := s.Cfg.Server().Interview.SessionMaxMinutes
	if maxMinutes <= 0 {
		maxMinutes = 30
	}
	expiredCut := now.Add(-time.Duration(maxMinutes) * time.Minute)
	ended := 0
	for _, c := range cands {
		last, lerr := time.Parse(time.RFC3339, c.last)
		if lerr != nil {
			last, lerr = time.Parse(time.RFC3339, c.created)
			if lerr != nil {
				continue
			}
		}
		created, cerr := time.Parse(time.RFC3339, c.created)
		if cerr != nil {
			created = last
		}
		reason := ""
		switch {
		case last.Before(idleCut):
			reason = "idle_timeout"
		case created.Before(expiredCut):
			reason = "expired"
		}
		if reason == "" {
			continue
		}
		if _, ferr := s.finishWithReason(c.account, c.id, reason); ferr == nil {
			ended++
		}
	}
	return ended
}

// StartIdleSweeper 启动后台兜底（生产启动时调用一次；测试直接调 SweepIdleSessions）。
func (s *Service) StartIdleSweeper() {
	if s == nil {
		return
	}
	idleSweeperOnce.Do(func() {
		go func() {
			t := time.NewTicker(idleSweepInterval)
			defer t.Stop()
			for range t.C {
				s.SweepIdleSessions(time.Now())
			}
		}()
	})
}

// sessionReportExists 报告存在 = 已结束（唯一判据）。
func (s *Service) sessionReportExists(sid string) bool {
	if s == nil || s.DB == nil {
		return false
	}
	var n sql.NullInt64
	if err := s.DB.QueryRow(`SELECT COUNT(1) FROM interview_reports WHERE session_id=?`, sid).Scan(&n); err != nil {
		return false
	}
	return n.Int64 > 0
}
