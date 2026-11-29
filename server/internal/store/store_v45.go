// store_v45.go — v4.5 数据层（MASTER-42 04 文件）：存量回填 + 随记/方向/回写/冲刺 DAO + timeline 聚合。
// 纪律：单一写入口（录音页「记下了」→ POST /api/captures 是随记唯一用户写口）；
// timeline 读时聚合永不物化（04 §6.4：禁止第二真源）；软删不物理删（保审计链）。
package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"time"
)

/* ---------- 归一化与哈希（dedup 键——与 resume_history.text_hash 同思路） ---------- */

// NormalizeDedup 归一化：去空白 + 小写（dedup_hash 基础；中英混排稳定）。
func NormalizeDedup(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '　' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// DedupHash 归一化文本 SHA-256 前 16 位（work_events / career_facts 同口径）。
func DedupHash(text string) string {
	sum := sha256.Sum256([]byte(NormalizeDedup(text)))
	return hex.EncodeToString(sum[:])[:16]
}

func nowISO() string { return time.Now().UTC().Format(time.RFC3339) }

/* ---------- v4.5 D1-2：存量回填（幂等；二次启动零写入） ---------- */

// migrateLegacyData 三步回填（MASTER-42 04 §3）：
//  1. interact_segments adopted/edited → career_facts（confidence=70，source=dig；幂等键 = source_ref）
//  2. interview_sessions 旧行按 dig → 最新 resume_history 回填 resume_history_id（+direction_id 透传；无法映射不硬凑）
//  3. roundtable_opinions 旧行按所属方向首版回填 history_id（first-version = 该 dig 的 original 行）
//
// claims 旧行不动（04 §3：M1 迁移合并，v4.5 不动旧行——新行走新口径）。
const legacyMigrationMarker = "migration.v45_legacy.v1"

func (s *Store) migrateLegacyData() error {
	// 一次性数据迁移：首次成功后打 marker，之后冷启动不再扫描大表（interact_segments/career_facts）。
	var done string
	if err := s.DB.QueryRow(`SELECT value FROM kv WHERE key=?`, legacyMigrationMarker).Scan(&done); err == nil && done == "1" {
		if os.Getenv("PIVOTPATH_BOOT_TRACE") == "1" {
			log.Printf("[boot] store.legacy skipped (marker)")
		}
		return nil
	}
	// 旧库无 marker 时先用一条 anti-join 判断是否真的还有未导入行；没有则补 marker 直接跳过，
	// 避免每次冷启动把 interact_segments/career_facts 全量读进 Go。
	var factsPending, opinionsPending int
	if err := s.DB.QueryRow(`SELECT
		COALESCE((SELECT 1 FROM interact_segments s
			WHERE s.status IN ('adopted','edited') AND s.dig_id<>''
			  AND NOT EXISTS (SELECT 1 FROM career_facts c WHERE c.source='dig' AND c.source_ref=s.id)
			LIMIT 1), 0),
		COALESCE((SELECT 1 FROM roundtable_opinions o
			WHERE o.history_id='' AND o.dig_id<>''
			  AND EXISTS (SELECT 1 FROM resume_history rh WHERE rh.dig_id=o.dig_id)
			LIMIT 1), 0)`).Scan(&factsPending, &opinionsPending); err == nil &&
		factsPending == 0 && opinionsPending == 0 {
		_, _ = s.DB.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value`, legacyMigrationMarker, "1")
		if os.Getenv("PIVOTPATH_BOOT_TRACE") == "1" {
			log.Printf("[boot] store.legacy skipped (no pending rows)")
		}
		return nil
	}
	// v4.5.0 QA2（F-A12）：三步回填包单事务——崩溃全有或全无（叠加幂等键双保险：
	// source_ref / history_id='' 预筛——事务回滚后重跑也不重复写入）。
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	if err := s.migrateLegacyFacts(tx); err != nil {
		tx.Rollback()
		return fmt.Errorf("facts: %w", err)
	}
	if err := s.migrateLegacySessions(tx); err != nil {
		tx.Rollback()
		return fmt.Errorf("sessions: %w", err)
	}
	if err := s.migrateLegacyOpinions(tx); err != nil {
		tx.Rollback()
		return fmt.Errorf("opinions: %w", err)
	}
	if _, err := tx.Exec(`INSERT INTO kv(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, legacyMigrationMarker, "1"); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (s *Store) migrateLegacyFacts(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT id, account_id, quote, verdict, status, edited_text FROM interact_segments
                WHERE status IN ('adopted','edited') AND dig_id != ''`)
	if err != nil {
		return err
	}
	type seg struct {
		id, acc, quote, verdict, status, edited string
	}
	var segs []seg
	for rows.Next() {
		var g seg
		if err := rows.Scan(&g.id, &g.acc, &g.quote, &g.verdict, &g.status, &g.edited); err != nil {
			rows.Close()
			return err
		}
		segs = append(segs, g)
	}
	rows.Close()
	if len(segs) == 0 {
		return nil
	}
	// 幂等预筛：已导入的 source_ref 跳过
	imported := map[string]bool{}
	r2, err := tx.Query(`SELECT source_ref FROM career_facts WHERE source='dig' AND source_ref != ''`)
	if err != nil {
		return err
	}
	for r2.Next() {
		var ref string
		_ = r2.Scan(&ref)
		imported[ref] = true
	}
	r2.Close()
	n := 0
	for _, g := range segs {
		if imported[g.id] {
			continue
		}
		text := g.quote
		if g.status == "edited" && g.edited != "" {
			text = g.edited
		}
		cj, _ := json.Marshal(map[string]any{"text": text, "verdict": g.verdict, "origin": "dig"})
		dh := DedupHash(text)
		// 同 hash 冲突：合并来源取高置信（04 §7.3 冻结策略）——旧行 superseded，新行落位
		if _, err := tx.Exec(`UPDATE career_facts SET status='superseded', updated_at=? WHERE account_id=? AND dedup_hash=? AND status='active'`,
			nowISO(), g.acc, dh); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO career_facts(id,account_id,kind,content_json,source,source_ref,confidence,status,dedup_hash,created_at,updated_at)
                        VALUES(?,?,?,?, 'dig', ?, 70, 'active', ?, ?, ?)`,
			"cf_"+strings.TrimPrefix(g.id, "isg_"), g.acc, "experience", string(cj), g.id, dh, nowISO(), nowISO()); err != nil {
			return err
		}
		n++
	}
	if n > 0 {
		fmt.Printf("[v4.5 legacy] interact_segments → career_facts 导入 %d 条\n", n)
	}
	return nil
}

// migrateLegacySessions 04 §3 规格的「按 session.dig_id → 最新 resume_history 回填」经实测为文档误判：
// interview_sessions 表从无 dig_id 列（store.go:264-285 原生结构 + 历次迁移均未增列）——
// 旧行无关联键，按 04 §3 防御条款「无法映射的旧行不硬凑」保持 resume_history_id=”，
// 聚合归「更早的面试」防御性分组（03 P-40）；新行由 v4.5 Create 请求落库（direction_id/resume_history_id）。
// 保留函数（幂等 no-op）以维持回填三步结构与后续 M1 合并扩展位。
func (s *Store) migrateLegacySessions(tx *sql.Tx) error { return nil }

func (s *Store) migrateLegacyOpinions(tx *sql.Tx) error {
	// 旧行按所属方向首版回填 history_id（首版 = 该 dig 的 original 行；无 original 行 → 最新行；无法映射不硬凑）
	// v9.14 修复（真实走查：深挖在 S12 失败后重启服务直接起不来）：
	// 子查询无行时 COALESCE 两路皆 NULL → history_id NOT NULL 违约；补 '' 兜底，
	// 且只回填「本 dig 确有 resume_history」的行（无版本可映射的旧行保持 ''，不硬凑）。
	res, err := tx.Exec(`UPDATE roundtable_opinions SET
                history_id = COALESCE((SELECT rh.id FROM resume_history rh WHERE rh.dig_id = roundtable_opinions.dig_id AND rh.source='original' LIMIT 1),
                        (SELECT rh.id FROM resume_history rh WHERE rh.dig_id = roundtable_opinions.dig_id ORDER BY rh.created_at DESC LIMIT 1),
                        '')
                WHERE history_id = '' AND dig_id != ''
                  AND EXISTS (SELECT 1 FROM resume_history rh WHERE rh.dig_id = roundtable_opinions.dig_id)`)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		fmt.Printf("[v4.5 legacy] roundtable_opinions 回填 %d 行\n", n)
	}
	return nil
}

/* ---------- v4.5 D5：随记 work_events DAO ---------- */

type WorkEvent struct {
	ID             string   `json:"id"`
	AccountID      string   `json:"-"`
	OccurredAt     string   `json:"occurred_at"`
	CapturedAt     string   `json:"captured_at"`
	TranscriptText string   `json:"transcript_text"`
	OrganizedJSON  string   `json:"organized_json,omitempty"`
	Tags           []string `json:"tags"`
	SensitiveLevel string   `json:"sensitive_level"`
	Origin         string   `json:"origin"`
	OriginRef      string   `json:"origin_ref,omitempty"`
	CreatedAt      string   `json:"created_at"`
	CoachText      string   `json:"coach_text,omitempty"`   // r53：最新教练版正文（只读投影，不改源字段）
	DisplayText    string   `json:"display_text,omitempty"` // r53：展示正文；有教练版用教练版，否则原文
}

func scanWorkEvent(scan func(...any) error) (*WorkEvent, error) {
	var w WorkEvent
	var tags string
	// v4.5.0 QA2 修复（F-B04 尾）：origin_ref 补进读模板（此前仅写不读——复活/幂等/详情/导出全丢来源位）。
	if err := scan(&w.ID, &w.OccurredAt, &w.CapturedAt, &w.TranscriptText, &w.OrganizedJSON,
		&tags, &w.SensitiveLevel, &w.Origin, &w.OriginRef, &w.CreatedAt); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(tags), &w.Tags)
	return &w, nil
}

// InsertWorkEvent 随记写入（防重复：同账号同 dedup_hash → 返回既有行 id + DUPLICATE 标记）。
// v4.5.0 QA2 修复（F-A07/B03/D04）：软删后同文重记不再撞 idx_work_events_dedup 唯一索引报 500——
// 预筛改查全 status（含 deleted）：命中已删行 → 复活该行（status='active'，重置整理，时间戳刷新）。
// v4.5.0 QA2 修复（F-B04/D09）：origin/origin_ref 落库（原被 handler 静默丢弃——interview_harvest 等来源永不可辨）。
func (s *Store) InsertWorkEvent(acc, transcript, occurredAt, origin, originRef string) (*WorkEvent, bool, error) {
	dh := DedupHash(transcript)
	var existID, existStatus string
	err := s.DB.QueryRow(`SELECT id, status FROM work_events WHERE account_id=? AND dedup_hash=? ORDER BY CASE WHEN status='active' THEN 0 ELSE 1 END, captured_at DESC LIMIT 1`, acc, dh).Scan(&existID, &existStatus)
	if err == nil {
		if existStatus == "active" {
			w, getErr := s.GetWorkEvent(acc, existID)
			if getErr != nil {
				return nil, true, getErr
			}
			if w == nil {
				return nil, true, sql.ErrNoRows
			}
			return w, true, nil // 幂等：重复提交返回既有行
		}
		// 软删行同文重记 → 复活（QA「删错重记」天然后续不再 500）
		now := nowISO()
		if occurredAt == "" {
			occurredAt = now
		}
		if _, uerr := s.DB.Exec(`UPDATE work_events SET status='active', occurred_at=?, captured_at=?, transcript_text=?, organized_json='', tags='[]', sensitive_level='normal', origin=?, origin_ref=? WHERE id=?`,
			occurredAt, now, transcript, origin, originRef, existID); uerr != nil {
			return nil, false, uerr
		}
		w, getErr := s.GetWorkEvent(acc, existID)
		if getErr != nil {
			return nil, false, getErr
		}
		if w == nil {
			return nil, false, sql.ErrNoRows
		}
		w.OccurredAt, w.CapturedAt = occurredAt, now
		return w, false, nil
	}
	if err != sql.ErrNoRows {
		return nil, false, err
	}
	if origin == "" {
		origin = "capture"
	}
	now := nowISO()
	// v4.5.0 QA2 模板修正①：id 生成与行时间戳同一 now（原模板 nowISO() 调两次——μs 漂移可追查性差）。
	id := "we_" + fmt.Sprintf("%x", sha256.Sum256([]byte(acc+dh+now)))[:20]
	if occurredAt == "" {
		occurredAt = now
	}
	if _, err := s.DB.Exec(`INSERT INTO work_events(id,account_id,occurred_at,captured_at,transcript_text,dedup_hash,origin,origin_ref,created_at)
                VALUES(?,?,?,?,?,?,?,?,?)`, id, acc, occurredAt, now, transcript, dh, origin, originRef, now); err != nil {
		return nil, false, err
	}
	// v5.0 D50-W2-04：user_actions 动态流（首页「随手记录工作一条」——零泄漏口径）
	_, _ = s.DB.Exec(`INSERT INTO user_actions(id,account_id,kind,summary,occurred_at) VALUES(?,?,?,?,?)`,
		"act_"+id[3:], acc, "capture", "随手记录工作一条", now)
	return &WorkEvent{ID: id, AccountID: acc, OccurredAt: occurredAt, CapturedAt: now,
		TranscriptText: transcript, Tags: []string{}, Origin: origin, OriginRef: originRef, CreatedAt: now}, false, nil
}

func (s *Store) GetWorkEvent(acc, id string) (*WorkEvent, error) {
	// v4.5.0 QA2 模板修正②：列模板补 origin_ref（原 9 列旧模板——F-B04 落库后读口丢失来源位）。
	row := s.DB.QueryRow(`SELECT id,occurred_at,captured_at,transcript_text,organized_json,tags,sensitive_level,origin,origin_ref,created_at
                FROM work_events WHERE id=? AND account_id=? AND status='active'`, id, acc)
	w, err := scanWorkEvent(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return w, err
}

// UpdateWorkEvent 用户编辑（唯一写口转写文本 + 日期）→ 返整理队列（dedup_hash 重算）。
// v4.5.0 QA2 修复（F-A07）：编辑成与任一（含已删）行同文 → 撞唯一索引。处理：UPDATE 撞 UNIQUE 时
// 把被撞行（含已删）的 dedup_hash 加 del: 前缀腾位后重试（旧行保留可辨识审计位）。
func (s *Store) UpdateWorkEvent(acc, id, transcript, occurredAt string) (*WorkEvent, error) {
	dh := DedupHash(transcript)
	upd := func() (int64, error) {
		res, err := s.DB.Exec(`UPDATE work_events SET transcript_text=?, occurred_at=?, organized_json='', tags='[]', dedup_hash=? WHERE id=? AND account_id=? AND status='active'`,
			transcript, occurredAt, dh, id, acc)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		return n, nil
	}
	n, err := upd()
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		// 腾位：被撞行 dedup_hash 加前缀（不物理删——审计链保留），重试一次
		if _, terr := s.DB.Exec(`UPDATE work_events SET dedup_hash='del:'||dedup_hash WHERE account_id=? AND dedup_hash=? AND id != ?`, acc, dh, id); terr == nil {
			n, err = upd()
		}
	}
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, sql.ErrNoRows
	}
	return s.GetWorkEvent(acc, id)
}

// SoftDeleteWorkEvent 随记删除级联（04 §6.8 信任红线）：work_event 软删 + source=capture 的
// career_facts 同事务软删（不物理删——保审计链）；不追溯改写已冻结版本快照。
func (s *Store) SoftDeleteWorkEvent(acc, id string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE work_events SET status='deleted' WHERE id=? AND account_id=?`, id, acc); err != nil {
		tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`UPDATE career_facts SET status='deleted', updated_at=? WHERE account_id=? AND source='capture' AND source_ref=?`,
		nowISO(), acc, "we:"+id); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// MarkWorkEventOrganized S34 整理回填（organized_json + tags + sensitive_level 落库）。
func (s *Store) MarkWorkEventOrganized(id, organizedJSON, tagsJSON, sensitive string) error {
	_, err := s.DB.Exec(`UPDATE work_events SET organized_json=?, tags=?, sensitive_level=? WHERE id=?`, organizedJSON, tagsJSON, sensitive, id)
	return err
}

// CountWorkEventsToday 日整理护栏（organize_daily_limit=40 判定基础；超限顺延）。
// v4.5.0 QA2 修复（F-B02）：计数口径改「当日已完成的整理动作」（writeback done 行 applied_at）
// ——旧口径数当日全部 active work_events（含未整理），第 41 条记录当日直接让全部条目（含前 40）超限。
func (s *Store) CountWorkEventsToday(acc string) (int, error) {
	var n int
	day := time.Now().UTC().Format("2006-01-02")
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM writeback_events WHERE account_id=? AND kind='capture_organize' AND status='done' AND applied_at >= ?`, acc, day).Scan(&n)
	return n, err
}

// ListWorkEventsExport 随记原文逐字导出（不经 timeline 聚合——导出契约 = 原文逐字；04 §6.6）。
// v4.5.0 QA2 模板修正③：同 GetWorkEvent 补 origin_ref 列。
func (s *Store) ListWorkEventsExport(acc string) ([]WorkEvent, error) {
	rows, err := s.DB.Query(`SELECT id,occurred_at,captured_at,transcript_text,organized_json,tags,sensitive_level,origin,origin_ref,created_at
                FROM work_events WHERE account_id=? AND status='active' ORDER BY occurred_at DESC, captured_at DESC LIMIT 5000`, acc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkEvent
	for rows.Next() {
		w, err := scanWorkEvent(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, nil
}

/* ---------- v4.5 D1：方向 directions DAO ---------- */

type Direction struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	RoleFamily      string `json:"role_family"`
	Origin          string `json:"origin"`
	LatestHistoryID string `json:"latest_history_id"`
	CreatedAt       string `json:"created_at"`
}

func (s *Store) InsertDirection(acc, title, roleFamily, origin, originRef string) (*Direction, error) {
	id := "dir_" + fmt.Sprintf("%x", sha256.Sum256([]byte(acc+title+roleFamily+nowISO())))[:20]
	if _, err := s.DB.Exec(`INSERT INTO directions(id,account_id,title,role_family,origin,origin_ref,created_at)
                VALUES(?,?,?,?,?,?,?)`, id, acc, title, roleFamily, origin, originRef, nowISO()); err != nil {
		return nil, err
	}
	return &Direction{ID: id, Title: title, RoleFamily: roleFamily, Origin: origin, CreatedAt: nowISO()}, nil
}

func (s *Store) ListDirections(acc string) ([]Direction, error) {
	rows, err := s.DB.Query(`SELECT id,title,role_family,latest_history_id,created_at FROM directions
                WHERE account_id=? AND status='active' ORDER BY created_at DESC`, acc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Direction
	for rows.Next() {
		var d Direction
		if err := rows.Scan(&d.ID, &d.Title, &d.RoleFamily, &d.LatestHistoryID, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

func (s *Store) GetDirection(acc, id string) (*Direction, error) {
	var d Direction
	var origin string
	err := s.DB.QueryRow(`SELECT id,title,role_family,latest_history_id,created_at,origin FROM directions
                WHERE id=? AND account_id=? AND status='active'`, id, acc).Scan(&d.ID, &d.Title, &d.RoleFamily, &d.LatestHistoryID, &d.CreatedAt, &origin)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	d.Origin = origin
	return &d, err
}

func (s *Store) SetDirectionLatestHistory(acc, dirID, historyID string) error {
	_, err := s.DB.Exec(`UPDATE directions SET latest_history_id=? WHERE id=? AND account_id=?`, historyID, dirID, acc)
	return err
}

// CountDirections 方向配额墙（首方向免费；L1 配额）判定基础。
func (s *Store) CountDirections(acc string) (int, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM directions WHERE account_id=? AND status='active'`, acc).Scan(&n)
	return n, err
}

/* ---------- v4.5 D7：回写队列 writeback_events DAO ---------- */

type WritebackEvent struct {
	ID          string `json:"id"`
	AccountID   string `json:"-"`
	SourceRef   string `json:"source_ref"`
	Kind        string `json:"kind"`
	PayloadJSON string `json:"-"`
	Status      string `json:"status"`
	Retries     int    `json:"retries"`
	CreatedAt   string `json:"created_at"`
}

// EnqueueWriteback 幂等入队（UNIQUE(account_id,kind,source_ref)——重放安全；04 §7）。
func (s *Store) EnqueueWriteback(acc, kind, sourceRef string, payload any) error {
	pj, _ := json.Marshal(payload)
	id := "wb_" + fmt.Sprintf("%x", sha256.Sum256([]byte(acc+kind+sourceRef)))[:20]
	if _, err := s.DB.Exec(`INSERT OR IGNORE INTO writeback_events(id,account_id,source_ref,kind,payload_json,status,retries,created_at)
                VALUES(?,?,?,?,?, 'pending', 0, ?)`, id, acc, sourceRef, kind, string(pj), nowISO()); err != nil {
		return err
	}
	// v4.5 修复：已终态（done/failed）行重新入队时重置 pending+retries=0（PUT 重整理 / 手动 retry
	// 的语义就是「再来一次」——纯 INSERT OR IGNORE 不重置会让重整理变死信）。
	_, err := s.DB.Exec(`UPDATE writeback_events SET status='pending', retries=0, payload_json=?
                WHERE account_id=? AND kind=? AND source_ref=? AND status != 'pending'`, string(pj), acc, kind, sourceRef)
	return err
}

// PollWriteback 拉一批 pending（轮询消费；4s 节奏由 writeback 服务层控制）。
func (s *Store) PollWriteback(limit int) ([]WritebackEvent, error) {
	rows, err := s.DB.Query(`SELECT id,account_id,source_ref,kind,payload_json,status,retries,created_at
                FROM writeback_events WHERE status='pending' ORDER BY created_at LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WritebackEvent
	for rows.Next() {
		var e WritebackEvent
		if err := rows.Scan(&e.ID, &e.AccountID, &e.SourceRef, &e.Kind, &e.PayloadJSON, &e.Status, &e.Retries, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// FinishWriteback 终态写回（done / failed；failed 终态条件 retries ≥ maxRetries）。
func (s *Store) FinishWriteback(id string, done bool, maxRetries int) error {
	if done {
		_, err := s.DB.Exec(`UPDATE writeback_events SET status='done', applied_at=? WHERE id=?`, nowISO(), id)
		return err
	}
	_, err := s.DB.Exec(`UPDATE writeback_events SET retries=retries+1,
                status=CASE WHEN retries+1 >= ? THEN 'failed' ELSE 'pending' END WHERE id=?`, maxRetries, id)
	return err
}

/* ---------- v4.5：冲刺 sprints DAO（L2 冲刺实体） ---------- */

type Sprint struct {
	ID          string `json:"id"`
	DirectionID string `json:"direction_id"`
	StartedAt   string `json:"started_at"`
	EndsAt      string `json:"ends_at"`
}

// StartSprint 激活冲刺（started_at = 现在；ends_at = +7 天——01 §4.3 L2 冲刺窗口）。
func (s *Store) StartSprint(acc, directionID string) (*Sprint, error) {
	id := "spr_" + fmt.Sprintf("%x", sha256.Sum256([]byte(acc+directionID+nowISO())))[:20]
	start := time.Now().UTC()
	end := start.Add(7 * 24 * time.Hour)
	if _, err := s.DB.Exec(`INSERT INTO sprints(id,account_id,direction_id,started_at,ends_at,created_at)
                VALUES(?,?,?,?,?,?)`, id, acc, directionID, start.Format(time.RFC3339), end.Format(time.RFC3339), nowISO()); err != nil {
		return nil, err
	}
	return &Sprint{ID: id, DirectionID: directionID, StartedAt: start.Format(time.RFC3339), EndsAt: end.Format(time.RFC3339)}, nil
}

// ActiveSprint 三判定点共用（开面月 2 场豁免 / 重评 3 轮豁免 / 投递预演配额豁免——04 §2.6）。
// QA2 修复（F-A10）：ends_at 存 RFC3339（含 T/Z），直接字符串比较 datetime('now')（空格分隔）
// 同日恒真——改 datetime(ends_at) > datetime('now') 规范比较（冲刺末日最多多挂 24h bug）。
func (s *Store) ActiveSprint(acc string) (*Sprint, error) {
	var sp Sprint
	err := s.DB.QueryRow(`SELECT id,direction_id,started_at,ends_at FROM sprints
                WHERE account_id=? AND status='active' AND datetime(ends_at) > datetime('now') ORDER BY started_at DESC LIMIT 1`, acc).Scan(&sp.ID, &sp.DirectionID, &sp.StartedAt, &sp.EndsAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &sp, err
}

// ArchiveSprint offer 申报归档（冲刺实体 → archived + archived_at 时点 + 认证卡 + timeline 里程碑即时呈现）。
func (s *Store) ArchiveSprint(acc, sprintID string) error {
	_, err := s.DB.Exec(`UPDATE sprints SET status='archived', archived_at=? WHERE id=? AND account_id=?`, nowISO(), sprintID, acc)
	return err
}

/* ---------- v4.5：账号级聚合（新方向生成「秒出」的数据源——career_facts L0 聚合） ---------- */

// CareerFactLite 聚合快照用轻量行（confidence 过滤 + kind 分组）。
type CareerFactLite struct {
	ID          string
	Kind        string
	ContentJSON string
	Confidence  float64
}

// AggregateFactsForSnapshot 账号级 L0 聚合（每 kind 取 confidence 最高前 N 条；敏感/已删/已废弃除外）。
func (s *Store) AggregateFactsForSnapshot(acc string, perKind int) ([]CareerFactLite, error) {
	rows, err := s.DB.Query(`SELECT id, kind, content_json, confidence FROM career_facts
                WHERE account_id=? AND status='active' AND kind IN ('experience','achievement','skill','project','education','certificate','preference')
                ORDER BY confidence DESC, updated_at DESC LIMIT ?`, acc, perKind*7)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	var out []CareerFactLite
	for rows.Next() {
		var f CareerFactLite
		if err := rows.Scan(&f.ID, &f.Kind, &f.ContentJSON, &f.Confidence); err != nil {
			return nil, err
		}
		if counts[f.Kind] < perKind {
			counts[f.Kind]++
			out = append(out, f)
		}
	}
	return out, nil
}

/* ---------- v4.5 D7-3：timeline 读时聚合（04 §6.4/§8——六源 union，复合游标单调） ---------- */

type TimelineEvent struct {
	Kind  string `json:"kind"` // version|completed_interview|review_summary|capture|delivery|milestone
	ID    string `json:"id"`
	At    string `json:"at"`
	Title string `json:"title"`
	Sub   string `json:"sub,omitempty"`
	RefID string `json:"ref_id,omitempty"` // 版本跳转 / 面试报告跳转 / 投递预演报告跳转目标
	// r89：capture 行标注是否已问过教练（随手记列表「已问过教练」置灰态）。
	HasCoach bool `json:"has_coach,omitempty"`
}

// timelinePageSQL 六源 union（04 §6.4 事件类清单：版本诞生/面试完成/评审意见/随记/投递事件/里程碑）。
// v4.5.0 QA2 修复（F-B06）：① 补第六源 screenings（reported → 「投递预演」事件——原仅五源，
// §6.4 表格明列六类）；② 游标改 (at,id) 复合键（§8 验收：分页单调不重复不跳空——
// 纯 at 游标在同刻多事件时会跳行）。各源统一谓词 (at < ?2 OR (at = ?2 AND id < ?3))。
const timelinePageSQL = `
SELECT id, at, kind, title, sub, ref_id FROM (
        SELECT rh.id AS id, rh.created_at AS at, 'version' AS kind,
                '你的『' || COALESCE((SELECT title FROM directions WHERE id = rh.direction_id AND account_id = rh.account_id), '方向') || '』简历第' ||
                (SELECT COUNT(*) FROM resume_history h2 WHERE h2.account_id = rh.account_id AND h2.dig_id = rh.dig_id AND h2.created_at <= rh.created_at) || ' 版诞生了' AS title,
                '' AS sub, rh.id AS ref_id
        FROM resume_history rh WHERE rh.account_id = ?1 AND rh.source != 'original'
                AND (rh.created_at < ?2 OR (rh.created_at = ?2 AND rh.id < ?3))
        UNION ALL
        SELECT s.id, s.created_at, 'completed_interview',
                '完成一场' || COALESCE(NULLIF(s.persona_key,''), NULLIF(s.interviewer_id,''), '面试') || '模拟面试 · 总分 ' ||
                CAST(COALESCE((SELECT AVG(t.score) FROM interview_turns t WHERE t.session_id=s.id AND t.score>0), 0) AS INTEGER), '', s.id
        FROM interview_sessions s WHERE s.account_id = ?1 AND s.state = 'reported'
                AND (s.created_at < ?2 OR (s.created_at = ?2 AND s.id < ?3))
        UNION ALL
        SELECT 'op_' || o.history_id, MAX(o.created_at), 'review_summary',
                '评审团对第' || (SELECT COUNT(*) FROM resume_history h3 WHERE h3.account_id = o.account_id AND h3.dig_id = o.dig_id AND h3.created_at <= (SELECT created_at FROM resume_history WHERE id = o.history_id)) || ' 版提出了' || COUNT(*) || ' 条意见', '', o.history_id
        FROM roundtable_opinions o WHERE o.account_id = ?1 AND o.history_id != ''
        -- PostgreSQL：GROUP BY 外的列不能被子查询引用（SQLite 允许裸列）；history_id 决定 account/dig，等价分组。
        GROUP BY o.history_id, o.account_id, o.dig_id
        HAVING SUM(CASE WHEN o.status = 'pending' THEN 1 ELSE 0 END) = 0
           AND (MAX(o.created_at) < ?2 OR (MAX(o.created_at) = ?2 AND 'op_' || o.history_id < ?3))
        UNION ALL
        SELECT we.id, we.occurred_at, 'capture',
                -- r94（用户口径）：随手记列表永远显示**原文**；教练生成的内容只在 Ava 教练页里看。
                substr(we.transcript_text, 1, 40),
                CASE WHEN EXISTS(SELECT 1 FROM brag_coach_versions bcv
                                 WHERE bcv.note_id=we.id AND bcv.account_id=we.account_id
                                   AND bcv.edited_text<>'' AND bcv.status='done') THEN '教练笔记' ELSE '随记' END,
                we.id
        FROM work_events we WHERE we.account_id = ?1 AND we.status = 'active'
                AND (we.occurred_at < ?2 OR (we.occurred_at = ?2 AND we.id < ?3))
        UNION ALL
        SELECT scr.id, scr.updated_at, 'delivery',
                CASE WHEN scr.score >= 0 THEN '投递预演完成 · 吻合度 ' || scr.score ELSE '投递预演完成' END,
                scr.jd_digest, scr.id
        FROM screenings scr WHERE scr.account_id = ?1 AND scr.status = 'reported'
                AND (scr.updated_at < ?2 OR (scr.updated_at = ?2 AND scr.id < ?3))
        UNION ALL
        SELECT spr.id, spr.ends_at, 'milestone', '通关认证：offer 到手', '冲刺归档', spr.id
        FROM sprints spr WHERE spr.account_id = ?1 AND spr.status = 'archived'
                AND (spr.ends_at < ?2 OR (spr.ends_at = ?2 AND spr.id < ?3))
) AS tl ORDER BY at DESC, id DESC LIMIT ?4`

// TimelinePage 读时聚合分页（游标 = (at, id) 复合——单调不重复不跳空；无缓存无物化）。
// next 游标编码为 "at|id"（旧客户端纯 at 游标仍兼容：id 位空 → 退化为 at < 纯比较）。
func (s *Store) TimelinePage(acc, cursorAt, cursorID string, limit int) ([]TimelineEvent, string, error) {
	if limit <= 0 || limit > 50 {
		limit = 7
	}
	rows, err := s.DB.Query(timelinePageSQL, acc, cursorAt, cursorID, limit+1)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []TimelineEvent
	for rows.Next() {
		var e TimelineEvent
		if err := rows.Scan(&e.ID, &e.At, &e.Kind, &e.Title, &e.Sub, &e.RefID); err != nil {
			return nil, "", err
		}
		out = append(out, e)
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		last := out[limit-1]
		next = last.At + "|" + last.ID // 复合游标（at|id）——同刻多事件不跳不重
	}
	return out, next, nil
}

/* ---------- v4.5 合规：账号删除级联（04 §10——DELETE /api/me 单事务全删） ---------- */

// DeleteAccountCascade 账号删除（Apple 5.1.1(v)）：事务内全表按账号删除后返回；失败整体回滚。
// 级联清单（04 §10 逐表）：accounts → sessions → entitlements → purchases → subscriptions →
// ledger_entries → deep_digs → gap_items → direction_cards → growth 域 → resume_versions(deprecated) →
// interview_sessions/turns/reports → qbank 触达 → roundtable_* → screenings → interact_segments →
// fact_snapshots → resume_jobs → claims → score_audit → career_facts → directions → fact_links →
// writeback_events（先清队列）→ work_events → sprints。
// DeleteAccountCascade 注释更新：级联清单 = 04 §10 全表 + QA2 补齐（llm/asr/tts_calls、sprint_usage、
// asset_runs、resume_drafts、iv_ledgers、interview_plans、radar_hints）
// + dig_id 级预清（roundtable_events/analytics_events——两表无 account_id 列，见下注）。Apple 5.1.1(v)：事务内全删。
func (s *Store) DeleteAccountCascade(acc string) error {
	// v4.5：与 4s writeback 消费器并发时长事务会撞 SQLite 写锁（qa V45-37 实测 BUSY）——
	// 删除队列与账号资产必须处于同一事务；事务失败重试 3 次退避，不能留下「账号还在、队列已删」的半状态。
	var lastErr error
	for i := 0; i < 3; i++ {
		lastErr = s.deleteAccountCascadeOnce(acc)
		if lastErr == nil {
			return nil
		}
		time.Sleep(time.Duration(i+1) * 300 * time.Millisecond)
	}
	return lastErr
}

func (s *Store) deleteAccountCascadeOnce(acc string) error {
	// 先开单事务：所有预清理、队列清理和账号资产删除一并提交或回滚。
	// FK 纪律（子先行）：interview_turns/partials 按场次级联必须在 interview_sessions 删除前——
	// qa V45-37 根因：先删 sessions 时 turns 行仍持 FK 引用 → violation → 全事务回滚。
	// dig_id 级孤儿表（roundtable_events/analytics_events）无 account_id，需按 deep_digs 归属在同事务预清。
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	for _, sql := range []string{
		`DELETE FROM writeback_events WHERE account_id=?`,
		`DELETE FROM interview_turns WHERE session_id IN (SELECT id FROM interview_sessions WHERE account_id=?)`,
		`DELETE FROM interview_partials WHERE sid IN (SELECT id FROM interview_sessions WHERE account_id=?)`, // 列名 sid（非 session_id）
		`DELETE FROM roundtable_events WHERE dig_id IN (SELECT id FROM deep_digs WHERE account_id=?)`,
		`DELETE FROM analytics_events WHERE dig_id IN (SELECT id FROM deep_digs WHERE account_id=?)`,
	} {
		if _, err := tx.Exec(sql, acc); err != nil {
			tx.Rollback()
			return fmt.Errorf("cascade pre: %w", err)
		}
	}
	// v4.5.0 QA2 补齐（QA-B01 全表枚举比对 store.go 全部 CREATE TABLE）：llm_calls/asr_calls/tts_calls/
	// sprint_usage/asset_runs/resume_drafts/iv_ledgers/interview_plans 均含 account_id 列——先前
	// 遗漏导致「删号后简历草稿全文/成本台账/能力分账本/备考卡/资产运行记录」残留
	//（Apple 5.1.1(v) 不达标；resume_drafts 曾致 FK 回滚 500）。
	// v4.5.0 QA2 修复（F-A11/V45-37）：roundtable_events 无 account_id 列（仅 dig_id 键）——
	// 误入本清单致整事务「no such column: account_id」回滚 500；其归属清理由上方 dig_id 级预清承担。
	tables := []string{
		"sessions", "entitlements", "purchases", "subscriptions", "ledger_entries",
		"deep_digs", "gap_items", "direction_cards",
		"daily_questions", "confidence_events", "position_scores",
		"resume_versions", "interview_sessions", "interview_reports",
		"roundtable_jobs", "roundtable_opinions", "screenings", "interact_segments",
		"fact_snapshots", "resume_jobs", "claims", "score_audit",
		"career_facts", "directions", "work_events", "sprints",
		"llm_calls", "asr_calls", "tts_calls", "sprint_usage",
		"asset_runs", "resume_drafts", "iv_ledgers", "interview_plans", "radar_hints",
	}
	for _, t := range tables {
		if _, err := tx.Exec(fmt.Sprintf(`DELETE FROM %s WHERE account_id=?`, t), acc); err != nil {
			tx.Rollback()
			return fmt.Errorf("cascade %s: %w", t, err)
		}
	}
	// r70：email_verifications 只有 email 键（无 account_id）——先按账号邮箱清理验证码，
	// 避免删号后仍残留邮箱/验证码哈希（上架隐私验收）。
	var accountEmail string
	_ = tx.QueryRow(`SELECT email FROM accounts WHERE id=?`, acc).Scan(&accountEmail)
	if strings.TrimSpace(accountEmail) != "" {
		if _, err := tx.Exec(`DELETE FROM email_verifications WHERE email=?`, accountEmail); err != nil {
			tx.Rollback()
			return fmt.Errorf("cascade email_verifications: %w", err)
		}
	}
	// fact_links 无 account_id——按 history_id ∈ 该账号版本级联
	if _, err := tx.Exec(`DELETE FROM fact_links WHERE history_id IN (SELECT id FROM resume_history WHERE account_id=?)`, acc); err != nil {
		tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`DELETE FROM resume_history WHERE account_id=?`, acc); err != nil {
		tx.Rollback()
		return err
	}
	if _, err := tx.Exec(`DELETE FROM accounts WHERE id=?`, acc); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}
