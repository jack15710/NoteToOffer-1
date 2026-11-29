// store_v50.go — v5.0.0 数据层（MASTER-50 04）：评审报告 / 整合任务 / 用户动作流 DAO
// + 免费面试漏斗名额计数（FR-50-47）。
//
// 纪律（继承 store_v45）：单一写入口；只加不改（DDL 见 store.go 迁移 #29）；软删不物理删。
//
// 名额存储决策（PROGRESS-v5 决策记录）：04 §3 要求 entitlements 增列 free_*_used（照加），
// 但 entitlements 是「每授权一行」且免费用户通常无行——按行累加会因多行而重复计数。
// 因此计数落 kv 表键 `v5.interview_quota:<account_id>`（JSON {"quick":n,"full":n}），
// 事务内读改写保证幂等；扣减唯一性由调用方以 interview_sessions.status 翻转
// （running→done 仅成功一次）保证——同 iid 重复 finish 只扣一次（QA-F02）。
package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// newID 包内 id 生成（act_/rr_ 前缀；与 deepdig/interview 包各自的 newID 同构——跨包不复用以免环依赖）
func newID(prefix string) (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}

/* ---------- 用户动作流（首页最新动态卡，FR-50-14 / QA-F12） ---------- */

// RecordUserAction 记录一条用户动作（kind: interview|capture|review；summary 用户面零泄漏文案）。
// 写入点：面试完成、随记保存、评审落版三处（D50-W2-04）。
func (s *Store) RecordUserAction(accountID, kind, summary string) error {
	id, err := newID("act")
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`INSERT INTO user_actions(id,account_id,kind,summary,occurred_at) VALUES(?,?,?,?,?)`,
		id, accountID, kind, summary, nowISO())
	return err
}

// ListUserActions 倒序最近 N 条（首页动态卡）。
func (s *Store) ListUserActions(accountID string, limit int) ([]map[string]any, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := s.DB.Query(`SELECT kind, summary, occurred_at FROM user_actions
		WHERE account_id=? ORDER BY occurred_at DESC, rowid DESC LIMIT ?`, accountID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var kind, summary, at string
		if err := rows.Scan(&kind, &summary, &at); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"kind": kind, "summary": summary, "occurred_at": at})
	}
	return out, rows.Err()
}

/* ---------- 评审报告（review_reports，FR-50-21 两段产出） ---------- */

// CreateReviewReport 段一就绪时建行（stage2 pending）。
func (s *Store) CreateReviewReport(id, accountID, fingerprint, stage1JSON string) error {
	_, err := s.DB.Exec(`INSERT INTO review_reports(id,account_id,resume_version_id,fingerprint,stage1_json,stage2_json,stage2_status,score_snapshot)
		VALUES(?,?,?,?,?,?, 'pending', 0)`, id, accountID, "", fingerprint, stage1JSON, "")
	return err
}

// SetReviewStage2 段二状态推进（streaming→ready；失败→failed——段一完整可用不回滚深挖单）。
func (s *Store) SetReviewStage2(id, status, stage2JSON string) error {
	_, err := s.DB.Exec(`UPDATE review_reports SET stage2_status=?, stage2_json=? WHERE id=?`, status, stage2JSON, id)
	return err
}

// BindReviewVersion 落版回填关联版本 + 分数快照（版本分=快照、禁读实时分——QA-F08）。
func (s *Store) BindReviewVersion(id, versionID string, score float64) error {
	_, err := s.DB.Exec(`UPDATE review_reports SET resume_version_id=?, score_snapshot=? WHERE id=?`, versionID, score, id)
	return err
}

// ReviewReportRow 单条读取（GET /api/review/report/{id}）。
func (s *Store) ReviewReportRow(id string) (accountID, resumeVersionID, fingerprint, stage1JSON, stage2JSON, stage2Status string, score float64, createdAt string, err error) {
	err = s.DB.QueryRow(`SELECT account_id, resume_version_id, fingerprint, stage1_json, stage2_json, stage2_status, score_snapshot, created_at
		FROM review_reports WHERE id=?`, id).
		Scan(&accountID, &resumeVersionID, &fingerprint, &stage1JSON, &stage2JSON, &stage2Status, &score, &createdAt)
	return
}

// LatestReviewReportID 账号最新评审报告（深挖 state 端点下发 review_report_id 的单源查询）。
func (s *Store) LatestReviewReportID(accountID string) string {
	var id string
	_ = s.DB.QueryRow(`SELECT id FROM review_reports WHERE account_id=? ORDER BY created_at DESC, rowid DESC LIMIT 1`,
		accountID).Scan(&id)
	return id
}

/* ---------- 整合任务（integration_runs，FR-50-37/38）——DAO 在 W4 落端点时补充 ---------- */

// HasIntegrationForVersion 该版本是否已整合过（首次 full / 后续 flash 档位判定，QA-F09）。
func (s *Store) HasIntegrationForVersion(accountID, versionID string) bool {
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM integration_runs WHERE account_id=? AND resume_version_id=? AND status IN ('ready','confirmed')`,
		accountID, versionID).Scan(&n)
	return n > 0
}

// SetIntegration 整合任务状态推进（running→ready/failed）
func (s *Store) SetIntegration(id, status, cardsJSON string) error {
	_, err := s.DB.Exec(`UPDATE integration_runs SET status=?, cards_json=? WHERE id=?`, status, cardsJSON, id)
	return err
}

/* ---------- 免费面试漏斗名额（FR-50-47 / QA-F02） ---------- */

type InterviewQuota struct {
	QuickUsed int `json:"quick_used"`
	FullUsed  int `json:"full_used"`
}

const interviewQuotaKeyPrefix = "v5.interview_quota:"

func interviewQuotaKey(accountID string) string { return interviewQuotaKeyPrefix + accountID }

func parseQuota(v string) InterviewQuota {
	var q InterviewQuota
	_ = json.Unmarshal([]byte(v), &q)
	if q.QuickUsed < 0 {
		q.QuickUsed = 0
	}
	if q.FullUsed < 0 {
		q.FullUsed = 0
	}
	return q
}

// InterviewQuotaOf 读取账号名额消耗（免费漏斗横幅/墙判定单源）。
func (s *Store) InterviewQuotaOf(accountID string) InterviewQuota {
	var v string
	_ = s.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, interviewQuotaKey(accountID)).Scan(&v)
	return parseQuota(v)
}

// ConsumeInterviewQuotaTx 事务内扣减（kind: quick|full）。调用方保证幂等（status 翻转唯一成功）。
func ConsumeInterviewQuotaTx(tx *sql.Tx, accountID, kind string) error {
	var v string
	scanErr := tx.QueryRow(`SELECT value FROM kv WHERE key=?`, interviewQuotaKey(accountID)).Scan(&v)
	if scanErr != nil && scanErr != sql.ErrNoRows {
		return scanErr
	}
	q := parseQuota(v)
	switch kind {
	case "quick":
		q.QuickUsed++
	case "full":
		q.FullUsed++
	default:
		return fmt.Errorf("unknown quota kind %q", kind)
	}
	raw, merr := json.Marshal(q)
	if merr != nil {
		return merr
	}
	if scanErr == sql.ErrNoRows {
		_, ierr := tx.Exec(`INSERT INTO kv(key, value) VALUES(?, ?)`, interviewQuotaKey(accountID), string(raw))
		return ierr
	}
	_, uerr := tx.Exec(`UPDATE kv SET value=? WHERE key=?`, string(raw), interviewQuotaKey(accountID))
	return uerr
}

// InterviewQuotaTx 事务内读数（Create 前置校验用——与扣减同事务隔离级别）。
func InterviewQuotaTx(tx *sql.Tx, accountID string) (InterviewQuota, error) {
	var v string
	err := tx.QueryRow(`SELECT value FROM kv WHERE key=?`, interviewQuotaKey(accountID)).Scan(&v)
	if err == sql.ErrNoRows {
		return InterviewQuota{}, nil
	}
	if err != nil {
		return InterviewQuota{}, err
	}
	return parseQuota(v), nil
}

// MarkInterviewDone 会话终态翻转 + 名额扣减（原子；幂等：仅 running 翻转成功的那次扣减）。
// mode: quick|full（quick=快面 mini 轨；full=完整面试）。返回是否本次调用完成了扣减。
func (s *Store) MarkInterviewDone(sessionID, accountID, mode string) (bool, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE interview_sessions SET status='done', updated_at=? WHERE id=? AND status='running'`,
		nowISO(), sessionID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, nil // 已 done/abandoned：重复 finish 不重复扣（QA-F02 幂等）
	}
	if err := ConsumeInterviewQuotaTx(tx, accountID, mode); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// MarkInterviewAbandoned 放弃场（四轮未完 → 名额不退，QA-F02/2.4）。
func (s *Store) MarkInterviewAbandoned(sessionID string) error {
	_, err := s.DB.Exec(`UPDATE interview_sessions SET status='abandoned', updated_at=? WHERE id=? AND status='running'`,
		nowISO(), sessionID)
	return err
}
