// batches.go — r72 按方向批量投递（主简历/变体/投递记录/批次 worker）。
package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"pivotpath/server/internal/cfgval"
)

var (
	ErrBatchQueueFull = errors.New("batch queue full")
	ErrMasterNotReady = errors.New("master resume not reviewed")
	ErrBatchState     = errors.New("invalid batch state")
)

// VariantGenerator 由 httpapi 注入（resume.Service 适配）：生成/复用岗位变体，返回 run id 与状态。
type VariantGenerator interface {
	EnsureJobVariant(ctx context.Context, accountID, jobID, direction, resumeHistoryID string) (runID, status string, err error)
}

var ErrResumeForbidden = errors.New("resume belongs to another account")

var batchWorkerMu sync.Mutex

type batchItem struct {
	JobID     string `json:"job_id"`
	Status    string `json:"status"` // todo|running|variant_ready|failed
	VariantID string `json:"variant_run_id,omitempty"`
	Error     string `json:"error,omitempty"`
}

type Batch struct {
	ID         string      `json:"id"`
	AccountID  string      `json:"account_id"`
	Direction  string      `json:"direction"`
	JobIDs     []string    `json:"job_ids"`
	Items      []batchItem `json:"items"`
	Status     string      `json:"status"`
	CreatedAt  string      `json:"created_at"`
	UpdatedAt  string      `json:"updated_at"`
	StartedAt  string      `json:"started_at"`
	FinishedAt string      `json:"finished_at"`
}

func (s *Service) batchSize() int {
	n := cfgval.Int(s.DB, "jobs.batch_size", 5)
	if n < 1 {
		n = 5
	}
	if n > 50 {
		n = 50
	}
	return n
}
func (s *Service) queueMax() int {
	n := cfgval.Int(s.DB, "jobs.batch_queue_max", 3)
	if n < 1 {
		n = 3
	}
	return n
}

// SetDirectionMaster 设置方向主简历（必须属于本账号且已评审）。
func (s *Service) SetDirectionMaster(accountID, direction, historyID string) error {
	direction, historyID = strings.TrimSpace(direction), strings.TrimSpace(historyID)
	if direction == "" || historyID == "" {
		return ErrBadSource
	}
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM resume_history WHERE id=? AND account_id=?`, historyID, accountID).Scan(&n)
	if n == 0 {
		return ErrNotFound
	}
	// 已评审：有 review_assets 或 review_runs 指向该版本（懒生成场景也接受）。
	var reviewed int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM review_assets WHERE account_id=? AND history_id=?`, accountID, historyID).Scan(&reviewed)
	if reviewed == 0 {
		_ = s.DB.QueryRow(`SELECT COUNT(1) FROM review_runs WHERE account_id=? AND target_role!=''`, accountID).Scan(&reviewed)
	}
	if reviewed == 0 {
		return ErrMasterNotReady
	}
	_, err := s.DB.Exec(`INSERT INTO direction_masters(account_id,direction,master_history_id,set_at) VALUES(?,?,?,?)
		ON CONFLICT(account_id,direction) DO UPDATE SET master_history_id=excluded.master_history_id, set_at=excluded.set_at`,
		accountID, direction, historyID, s.now().UTC().Format(time.RFC3339))
	return err
}

// DirectionDetail 方向详情。
func (s *Service) DirectionDetail(ctx context.Context, accountID, direction, q, location string) (map[string]any, error) {
	direction = strings.TrimSpace(direction)
	if direction == "" {
		return nil, ErrBadSource
	}
	var masterID, setAt string
	_ = s.DB.QueryRow(`SELECT master_history_id,set_at FROM direction_masters WHERE account_id=? AND direction=?`,
		accountID, direction).Scan(&masterID, &setAt)
	var version, reviewedAt string
	if masterID != "" {
		_ = s.DB.QueryRow(`SELECT COALESCE(position,''),COALESCE(created_at,'') FROM resume_history WHERE id=? AND account_id=?`,
			masterID, accountID).Scan(&version, &reviewedAt)
	}
	page, _ := s.Search(ctx, accountID, Filter{Direction: direction, Q: q, Location: location, Limit: 50})
	if page == nil {
		page = &Page{}
	}
	items := []Item{}
	applied := 0
	for _, it := range page.Items {
		var status string
		err := s.DB.QueryRow(`SELECT status FROM job_applications WHERE account_id=? AND job_id=?`, accountID, it.ID).Scan(&status)
		if err == nil && status == "applied" {
			applied++
			continue
		}
		if len(items) < 10 {
			items = append(items, it)
		}
	}
	if page != nil {
		for _, it := range page.Items {
			if it.SaveStatus == "applied" {
				applied++
			}
		}
	}
	return map[string]any{"direction": direction, "master_history_id": masterID, "master_position": version,
		"reviewed_at": reviewedAt, "set_at": setAt, "pending": items,
		"applied_count": applied, "batch_size": s.batchSize()}, nil
}

// CreateBatch 入队；队列已满返回 ErrBatchQueueFull；无 running 立即启动。
func (s *Service) CreateBatch(ctx context.Context, accountID, direction string, jobIDs []string) (*Batch, error) {
	direction = strings.TrimSpace(direction)
	if direction == "" || len(jobIDs) == 0 {
		return nil, ErrBadSource
	}
	var queued int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM job_batches WHERE account_id=? AND status IN ('queued','running')`, accountID).Scan(&queued)
	if queued >= s.queueMax() {
		return nil, ErrBatchQueueFull
	}
	items := make([]batchItem, 0, len(jobIDs))
	uniq := map[string]bool{}
	ids := []string{}
	for _, id := range jobIDs {
		id = strings.TrimSpace(id)
		if id == "" || uniq[id] {
			continue
		}
		uniq[id] = true
		ids = append(ids, id)
		items = append(items, batchItem{JobID: id, Status: "todo"})
		now := s.now().UTC().Format(time.RFC3339)
		_, _ = s.DB.Exec(`INSERT INTO job_applications(id,account_id,job_id,direction,status,created_at,updated_at)
			VALUES(?,?,?,?,'todo',?,?) ON CONFLICT(account_id,job_id) DO UPDATE SET direction=excluded.direction, updated_at=excluded.updated_at`,
			fmt.Sprintf("app_%d", time.Now().UnixNano()), accountID, id, direction, now, now)
	}
	idsJSON, _ := json.Marshal(ids)
	itemsJSON, _ := json.Marshal(items)
	id := fmt.Sprintf("batch_%d", time.Now().UnixNano())
	now := s.now().UTC().Format(time.RFC3339)
	if _, err := s.DB.Exec(`INSERT INTO job_batches(id,account_id,direction,job_ids_json,items_json,status,created_at,updated_at)
		VALUES(?,?,?,?,?,'queued',?,?)`, id, accountID, direction, idsJSON, itemsJSON, now, now); err != nil {
		return nil, err
	}
	b := &Batch{ID: id, AccountID: accountID, Direction: direction, JobIDs: ids, Items: items, Status: "queued", CreatedAt: now, UpdatedAt: now}
	// 无 running 立即开始（异步）。
	var running int
	_ = s.DB.QueryRow(`SELECT COUNT(1) FROM job_batches WHERE account_id=? AND status='running'`, accountID).Scan(&running)
	if running == 0 {
		s.StartBatchWorker(id)
	}
	return b, nil
}

func (s *Service) GetBatch(accountID, id string) (*Batch, error) {
	var b Batch
	var idsJSON, itemsJSON string
	err := s.DB.QueryRow(`SELECT id,account_id,direction,job_ids_json,items_json,status,created_at,updated_at,started_at,finished_at
		FROM job_batches WHERE id=? AND account_id=?`, id, accountID).Scan(&b.ID, &b.AccountID, &b.Direction, &idsJSON, &itemsJSON, &b.Status, &b.CreatedAt, &b.UpdatedAt, &b.StartedAt, &b.FinishedAt)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(idsJSON), &b.JobIDs)
	_ = json.Unmarshal([]byte(itemsJSON), &b.Items)
	return &b, nil
}

func (s *Service) BatchQueue(accountID string) ([]Batch, error) {
	rows, err := s.DB.Query(`SELECT id FROM job_batches WHERE account_id=? AND status IN ('running','queued') ORDER BY created_at`, accountID)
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
	out := []Batch{}
	for _, id := range ids {
		if b, err := s.GetBatch(accountID, id); err == nil {
			out = append(out, *b)
		}
	}
	return out, nil
}

func (s *Service) InterruptBatch(accountID, id string) error {
	b, err := s.GetBatch(accountID, id)
	if err != nil {
		return err
	}
	if b.Status != "running" && b.Status != "queued" {
		return ErrBatchState
	}
	for i := range b.Items {
		if b.Items[i].Status == "todo" || b.Items[i].Status == "running" {
			b.Items[i].Status = "failed"
		}
	}
	itemsJSON, _ := json.Marshal(b.Items)
	now := s.now().UTC().Format(time.RFC3339)
	_, err = s.DB.Exec(`UPDATE job_batches SET status='interrupted', items_json=?, updated_at=?, finished_at=? WHERE id=? AND account_id=?`,
		string(itemsJSON), now, now, id, accountID)
	return err
}

func (s *Service) CancelBatch(accountID, id string) error {
	b, err := s.GetBatch(accountID, id)
	if err != nil {
		return err
	}
	if b.Status != "queued" {
		return ErrBatchState
	}
	now := s.now().UTC().Format(time.RFC3339)
	_, err = s.DB.Exec(`UPDATE job_batches SET status='cancelled', updated_at=?, finished_at=? WHERE id=? AND account_id=?`, now, now, id, accountID)
	return err
}

func (s *Service) ResumeBatch(accountID, id string) error {
	b, err := s.GetBatch(accountID, id)
	if err != nil {
		return err
	}
	if b.Status != "interrupted" {
		return ErrBatchState
	}
	now := s.now().UTC().Format(time.RFC3339)
	_, err = s.DB.Exec(`UPDATE job_batches SET status='queued', updated_at=?, started_at='', finished_at='' WHERE id=? AND account_id=?`, now, id, accountID)
	if err == nil {
		s.StartBatchWorker(id)
	}
	return err
}

// StartBatchWorker 账号级串行 worker（单批次内串行；完成后自动取下一个 queued）。
func (s *Service) StartBatchWorker(id string) {
	go func() {
		batchWorkerMu.Lock()
		defer batchWorkerMu.Unlock()
		ctx := context.Background()
		_ = s.runBatch(ctx, id)
		b, err := s.GetBatchByID(id)
		if err != nil {
			return
		}
		for {
			next := s.nextQueued(b.AccountID)
			if next == "" {
				break
			}
			_ = s.runBatch(ctx, next)
		}
	}()
}

func (s *Service) GetBatchByID(id string) (*Batch, error) {
	var account string
	if err := s.DB.QueryRow(`SELECT account_id FROM job_batches WHERE id=?`, id).Scan(&account); err != nil {
		return nil, err
	}
	return s.GetBatch(account, id)
}

func (s *Service) nextQueued(accountID string) string {
	var id string
	_ = s.DB.QueryRow(`SELECT id FROM job_batches WHERE account_id=? AND status='queued' ORDER BY created_at LIMIT 1`, accountID).Scan(&id)
	return id
}

func (s *Service) runBatch(ctx context.Context, id string) error {
	b, err := s.GetBatchByID(id)
	if err != nil {
		return err
	}
	now := s.now().UTC().Format(time.RFC3339)
	res, err := s.DB.Exec(`UPDATE job_batches SET status='running', started_at=?, updated_at=? WHERE id=? AND status='queued'`, now, now, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil
	}
	for i := range b.Items {
		if ctx.Err() != nil {
			break
		}
		if b.Items[i].Status != "todo" {
			continue
		}
		b.Items[i].Status = "running"
		s.saveBatchItems(b)
		runID, status, gerr := "", "failed", error(nil)
		if s.VariantGen != nil {
			runID, status, gerr = s.VariantGen.EnsureJobVariant(ctx, b.AccountID, b.Items[i].JobID, b.Direction, "")
		} else {
			gerr = fmt.Errorf("variant generator unavailable")
		}
		if gerr != nil || status != "done" {
			b.Items[i].Status = "failed"
			if gerr != nil {
				b.Items[i].Error = gerr.Error()
			}
		} else {
			b.Items[i].Status = "variant_ready"
			b.Items[i].VariantID = runID
			s.setApplicationVariant(b.AccountID, b.Items[i].JobID, b.Direction, runID)
		}
		s.saveBatchItems(b)
	}
	now = s.now().UTC().Format(time.RFC3339)
	// 被中断的批次不要覆盖 interrupted 状态。
	_, _ = s.DB.Exec(`UPDATE job_batches SET status='completed', items_json=?, updated_at=?, finished_at=? WHERE id=? AND status='running'`,
		batchJSON(b.Items), now, now, id)
	return nil
}

func (s *Service) saveBatchItems(b *Batch) {
	_, _ = s.DB.Exec(`UPDATE job_batches SET items_json=?, updated_at=? WHERE id=?`, batchJSON(b.Items), s.now().UTC().Format(time.RFC3339), b.ID)
}

func (s *Service) setApplicationVariant(accountID, jobID, direction, variantID string) {
	s.UpsertApplicationVariant(accountID, jobID, direction, variantID)
}

// UpsertApplicationVariant 直连变体成功后置 variant_ready（不存在则创建）。
func (s *Service) UpsertApplicationVariant(accountID, jobID, direction, variantID string) {
	now := s.now().UTC().Format(time.RFC3339)
	_, _ = s.DB.Exec(`INSERT INTO job_applications(id,account_id,job_id,direction,variant_run_id,status,created_at,updated_at)
		VALUES(?,?,?,?,?,'variant_ready',?,?)
		ON CONFLICT(account_id,job_id) DO UPDATE SET direction=excluded.direction, variant_run_id=excluded.variant_run_id,
			status='variant_ready', updated_at=excluded.updated_at`,
		fmt.Sprintf("app_%d", time.Now().UnixNano()), accountID, jobID, direction, variantID, now, now)
}

// SetApplicationStatus 投递状态流转。
func (s *Service) SetApplicationStatus(accountID, jobID, status, note string) error {
	allowed := map[string]bool{"todo": true, "variant_ready": true, "applied": true, "interviewing": true, "offer": true, "rejected": true}
	if !allowed[status] {
		return ErrBadSource
	}
	now := s.now().UTC().Format(time.RFC3339)
	appliedAt := ""
	if status == "applied" {
		appliedAt = now
	}
	res, err := s.DB.Exec(`UPDATE job_applications SET status=?, note=?, applied_at=CASE WHEN ?<>'' THEN ? ELSE applied_at END, updated_at=?
		WHERE account_id=? AND job_id=?`, status, note, appliedAt, appliedAt, now, accountID, jobID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) ListApplications(accountID, status string) ([]map[string]any, error) {
	q := `SELECT job_id,direction,variant_run_id,status,applied_at,note,created_at,updated_at FROM job_applications WHERE account_id=?`
	args := []any{accountID}
	if strings.TrimSpace(status) != "" {
		q += ` AND status=?`
		args = append(args, status)
	}
	q += ` ORDER BY updated_at DESC LIMIT 200`
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var jobID, direction, variantID, st, applied, note, created, updated string
		if rows.Scan(&jobID, &direction, &variantID, &st, &applied, &note, &created, &updated) == nil {
			out = append(out, map[string]any{"job_id": jobID, "direction": direction, "variant_run_id": variantID,
				"status": st, "applied_at": applied, "note": note, "created_at": created, "updated_at": updated})
		}
	}
	return out, nil
}

// EnsureJobApplication 创建/获取岗位投递记录（变体接口用）。
func (s *Service) EnsureJobApplication(accountID, jobID, direction string) error {
	now := s.now().UTC().Format(time.RFC3339)
	_, err := s.DB.Exec(`INSERT INTO job_applications(id,account_id,job_id,direction,status,created_at,updated_at)
		VALUES(?,?,?,?,'todo',?,?) ON CONFLICT(account_id,job_id) DO NOTHING`,
		fmt.Sprintf("app_%d", time.Now().UnixNano()), accountID, jobID, direction, now, now)
	return err
}

func batchJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// InterruptRunningBatches 服务启动时把上次残留的 running 批次标记 interrupted（不自动续跑）。
func (s *Service) InterruptRunningBatches() int {
	now := s.now().UTC().Format(time.RFC3339)
	res, err := s.DB.Exec(`UPDATE job_batches SET status='interrupted', updated_at=?, finished_at=? WHERE status='running'`, now, now)
	if err != nil {
		return 0
	}
	n, _ := res.RowsAffected()
	return int(n)
}
