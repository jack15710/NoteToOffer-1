// writeback.go — v4.5 D7 回写管线（MASTER-42 04 §7：六路三进两出首发）。
//
// 三进（v4.5 首发）：
//
//	dig_confirm      深挖确认（interact_segments adopted/edited → career_facts conf=70）
//	interview_verify 面试检验（场次 finish → claims 结果入队 → 验证事实置信上调）
//	capture_organize 随记整理（work_event → S34 → organized_json 回填 + career_facts conf=60）
//
// 消费器与 roundtable job 引擎同构：INSERT pending → 4s 轮询 → 单事务 handler → done；
// 失败 retries+1，maxRetries 后置 failed 终态（退避防死循环打爆 LLM 配额——R7 预案）。
// 幂等键 = (account_id, kind, source_ref)——UNIQUE 索引兜底，重放安全（04 §7）。
package writeback

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"pivotpath/server/internal/config"
	"pivotpath/server/internal/llm"
	"pivotpath/server/internal/store"
)

const (
	pollInterval = 4 * time.Second
	batchLimit   = 10
	maxRetries   = 3
)

// Service 回写管线消费器。
type Service struct {
	DB  *sql.DB
	St  *store.Store
	LLM *llm.Manager
	Cfg *config.Manager

	stop chan struct{}
}

func New(db *sql.DB, st *store.Store, lm *llm.Manager, cfg *config.Manager) *Service {
	return &Service{DB: db, St: st, LLM: lm, Cfg: cfg, stop: make(chan struct{})}
}

// Start 启动 4s 轮询消费循环（幂等：服务侧调用一次）。
func (s *Service) Start() {
	go func() {
		t := time.NewTicker(pollInterval)
		defer t.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-t.C:
				s.pollOnce()
			}
		}
	}()
}

func (s *Service) Stop() { close(s.stop) }

func (s *Service) pollOnce() {
	events, err := s.St.PollWriteback(batchLimit)
	if err != nil {
		log.Printf("[writeback] poll: %v", err)
		return
	}
	for _, e := range events {
		if err := s.handle(e); err != nil {
			log.Printf("[writeback] %s %s: %v", e.Kind, e.SourceRef, err)
			_ = s.St.FinishWriteback(e.ID, false, maxRetries)
		} else {
			_ = s.St.FinishWriteback(e.ID, true, maxRetries)
		}
	}
}

// handle 三进分发（04 §7.1）。handler 全单事务（R7：消费器与 handler 全单事务；失败幂等重放）。
func (s *Service) handle(e store.WritebackEvent) error {
	switch e.Kind {
	case "capture_organize":
		return s.handleCaptureOrganize(e)
	case "dig_confirm":
		return s.handleDigConfirm(e)
	case "interview_verify":
		return s.handleInterviewVerify(e)
	default:
		// 未知 kind：终态 done（不重放——契约向前兼容；日志留痕）
		log.Printf("[writeback] 未知 kind=%s（跳过置 done）", e.Kind)
		return nil
	}
}

/* ---------- S34 输出契约（04 §5——≤300 tokens 结构化 JSON） ---------- */

type S34Output struct {
	Kind           string   `json:"kind"`            // project | achievement | skill | evidence | context
	Title          string   `json:"title"`           // ≤12 字
	Summary        string   `json:"summary"`         // ≤60 字
	Tags           []string `json:"tags"`            // qbank role_family 词表 ≤3
	Quantifiers    []string `json:"quantifiers"`     // 原文量化结果
	SensitiveLevel string   `json:"sensitive_level"` // normal | high
	OccurredHint   string   `json:"occurred_hint"`
}

// s34KindToFactsKind S34 整理分类 → career_facts.kind 词表映射
// （S34: project/achievement/skill/evidence/context；facts: experience/achievement/skill/project/education/certificate/preference）。
var s34KindToFactsKind = map[string]string{
	"project": "project", "achievement": "achievement", "skill": "skill",
	"evidence": "achievement", "context": "experience",
}

// handleCaptureOrganize 随记整理（随记五拍之「理」+「长」）：
// S34 → organized_json/tags/sensitive_level 回填 work_event（时间线就地升级呈现）→
// career_facts(source=capture, conf=60, 幂等键 we:{id}) 落库（敏感级 high 不物化——信任红线）。
func (s *Service) handleCaptureOrganize(e store.WritebackEvent) error {
	// r53：S34 已退役；旧队列事件直接 no-op（保留历史，不再调模型/回填）。
	_ = e
	return nil
}

func (s *Service) handleCaptureOrganizeLegacy(e store.WritebackEvent) error {
	var we store.WorkEvent
	row := s.DB.QueryRow(`SELECT id,occurred_at,captured_at,transcript_text,organized_json,tags,sensitive_level,origin,created_at
		FROM work_events WHERE id=? AND status='active'`, e.SourceRef)
	if err := scanWorkEvent(row.Scan, &we); err == sql.ErrNoRows {
		return nil // 已删（幂等终态——不重放）
	} else if err != nil {
		return err
	}
	if we.OrganizedJSON != "" {
		// 可能上次已回填 organized_json、但「长」这一步写 facts 失败。
		// 重放时不再调用 S34；按已保存结果补齐/更新 facts，不能把半成功误判成完整成功。
		if we.SensitiveLevel == "high" {
			return s.removeCaptureFact(e.AccountID, we.ID)
		}
		var saved S34Output
		if err := json.Unmarshal([]byte(we.OrganizedJSON), &saved); err != nil {
			return fmt.Errorf("decode saved S34 output: %w", err)
		}
		kind := s34KindToFactsKind[saved.Kind]
		if kind == "" {
			kind = "experience"
		}
		return s.insertCaptureFact(e.AccountID, we.ID, kind, we.OrganizedJSON)
	}
	// 日整理护栏：超限顺延（pending 留队列，下一轮（次日）再消费——04 §9 无付费提示）
	if n, err := s.St.CountWorkEventsToday(e.AccountID); err == nil {
		var limit int = 40
		if s.Cfg != nil && s.Cfg.Server().DeepDig.Capture.OrganizeDailyLimit > 0 {
			limit = s.Cfg.Server().DeepDig.Capture.OrganizeDailyLimit
		}
		if n > limit {
			return fmt.Errorf("organize daily limit deferred (today=%d > %d)", n, limit)
		}
	}
	ctx := llm.WithBiz(context.Background(), llm.Biz{Type: "capture", ID: we.ID})
	var out S34Output
	if err := s.LLM.CompleteJSON(ctx, e.AccountID, "S34", map[string]string{"transcript_text": we.TranscriptText}, &out); err != nil {
		return fmt.Errorf("S34: %w", err)
	}
	// 契约清洗：tags 只收词表值（宁缺勿错——S34 提示词已约束，服务端兜底）
	tags := filterTags(out.Tags)
	if out.SensitiveLevel != "high" {
		out.SensitiveLevel = "normal"
	}
	oj, _ := json.Marshal(out)
	tj, _ := json.Marshal(tags)
	if err := s.St.MarkWorkEventOrganized(we.ID, string(oj), string(tj), out.SensitiveLevel); err != nil {
		return err
	}
	// 「长」：敏感级 high 不物化（永不进任何简历物化 / digest / 雷达——06 §4.4）。
	// 若这条随记此前曾是 normal（用户编辑后重新整理），必须同步撤下旧事实。
	if out.SensitiveLevel == "high" {
		return s.removeCaptureFact(e.AccountID, we.ID)
	}
	factsKind := s34KindToFactsKind[out.Kind]
	if factsKind == "" {
		factsKind = "experience"
	}
	return s.insertCaptureFact(e.AccountID, we.ID, factsKind, string(oj))
}

func (s *Service) insertCaptureFact(acc, weID, kind, contentJSON string) error {
	dh := store.DedupHash(contentJSON)
	id := "cf_" + strings.TrimPrefix(weID, "we_")
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// career_facts 的 dedup 索引覆盖所有状态（不仅 active）。要先释放同 hash 的旧行，
	// 否则「先 superseded、再 INSERT OR IGNORE」会被唯一索引静默吞掉；方向生成也就看不到新事实。
	// 保留旧行审计信息，给旧 hash 加来源行后缀；当前随记始终复用稳定 cf_{work_event_id}。
	if _, err := tx.Exec(`UPDATE career_facts
		SET status='superseded', dedup_hash=dedup_hash || ':superseded:' || id, updated_at=datetime('now')
		WHERE account_id=? AND dedup_hash=? AND id != ?`, acc, dh, id); err != nil {
		return err
	}
	// 同一条随记编辑后重整，必须更新原事实而非 INSERT OR IGNORE（后者会保留旧内容）。
	if _, err := tx.Exec(`INSERT INTO career_facts(id,account_id,kind,content_json,source,source_ref,confidence,status,dedup_hash,created_at,updated_at)
		VALUES(?,?,?,?,'capture',?,60,'active',?,datetime('now'),datetime('now'))
		ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, content_json=excluded.content_json,
			source='capture', source_ref=excluded.source_ref, confidence=excluded.confidence,
			status='active', dedup_hash=excluded.dedup_hash, updated_at=excluded.updated_at`,
		id, acc, kind, contentJSON, "we:"+weID, dh); err != nil {
		return err
	}
	return tx.Commit()
}

// removeCaptureFact 落实敏感级 high 信任边界，也处理「normal→high」重新整理时撤下旧物化。
func (s *Service) removeCaptureFact(acc, weID string) error {
	_, err := s.DB.Exec(`UPDATE career_facts SET status='deleted', updated_at=datetime('now')
		WHERE account_id=? AND source='capture' AND source_ref=?`, acc, "we:"+weID)
	return err
}

// handleDigConfirm 深挖确认三进（增量路径；存量一次性迁移在 store.migrateLegacyFacts）：
// payload = segment ids；adopted/edited 的素材文本 → career_facts(source=dig, conf=70)。
func (s *Service) handleDigConfirm(e store.WritebackEvent) error {
	var payload struct {
		SegmentIDs []string `json:"segment_ids"`
		DigID      string   `json:"dig_id"`
	}
	_ = json.Unmarshal([]byte(e.PayloadJSON), &payload)
	for _, segID := range payload.SegmentIDs {
		var quote, verdict, status, edited string
		err := s.DB.QueryRow(`SELECT quote,verdict,status,edited_text FROM interact_segments WHERE id=?`, segID).
			Scan(&quote, &verdict, &status, &edited)
		if err == sql.ErrNoRows {
			continue
		} else if err != nil {
			return err
		}
		if status != "adopted" && status != "edited" {
			continue // rejected 不进（A2 借口纪律：被拒素材不是事实）
		}
		text := quote
		if status == "edited" && edited != "" {
			text = edited
		}
		cj, _ := json.Marshal(map[string]any{"text": text, "verdict": verdict, "origin": "dig"})
		dh := store.DedupHash(text)
		if _, err := s.DB.Exec(`UPDATE career_facts SET status='superseded', updated_at=datetime('now') WHERE account_id=? AND dedup_hash=? AND status='active'`, e.AccountID, dh); err != nil {
			return err
		}
		if _, err := s.DB.Exec(`INSERT OR IGNORE INTO career_facts(id,account_id,kind,content_json,source,source_ref,confidence,status,dedup_hash,created_at,updated_at)
			VALUES(?,?,?,?, 'dig', ?, 70, 'active', ?, datetime('now'), datetime('now'))`,
			"cf_"+strings.TrimPrefix(segID, "isg_"), e.AccountID, "experience", string(cj), segID, dh); err != nil {
			return err
		}
	}
	return nil
}

// handleInterviewVerify 面试检验三进（04 §7.1：既有 claims 状态机制照跑；只加队列投递）：
// payload = session_id；场次 finished → 已验证的 claims（status=verified）→ career_facts 置信上调（70→80）。
func (s *Service) handleInterviewVerify(e store.WritebackEvent) error {
	var payload struct {
		SessionID string `json:"session_id"`
	}
	_ = json.Unmarshal([]byte(e.PayloadJSON), &payload)
	if payload.SessionID == "" {
		return nil
	}
	// 面试验证事实 = 该场次 claims 里 verified 的主张；facts 层置信上调（面试检验上调——04 §2.2）
	res, err := s.DB.Exec(`UPDATE career_facts SET confidence=MAX(confidence,80), updated_at=datetime('now')
		WHERE account_id=? AND source='dig' AND status='active' AND source_ref IN (
			SELECT claim_id FROM claims WHERE session_id=? AND status='verified')`, e.AccountID, payload.SessionID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("[writeback] interview_verify %s：上调 %d 条事实置信", payload.SessionID, n)
	}
	return nil
}

/* ---------- 工具 ---------- */

var roleFamilyVocab = map[string]bool{"data-analyst": true, "product-manager": true, "java-backend": true}

func filterTags(tags []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, t := range tags {
		if roleFamilyVocab[t] && !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

func scanWorkEvent(scan func(...any) error, w *store.WorkEvent) error {
	var tags string
	if err := scan(&w.ID, &w.OccurredAt, &w.CapturedAt, &w.TranscriptText, &w.OrganizedJSON,
		&tags, &w.SensitiveLevel, &w.Origin, &w.CreatedAt); err != nil {
		return err
	}
	_ = json.Unmarshal([]byte(tags), &w.Tags)
	if w.Tags == nil {
		w.Tags = []string{}
	}
	return nil
}
