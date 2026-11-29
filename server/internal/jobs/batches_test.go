package jobs

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

type fakeVariantGen struct{ fail bool }

func (f fakeVariantGen) EnsureJobVariant(_ context.Context, _, jobID, _, _ string) (string, string, error) {
	if f.fail {
		return "", "failed", nil
	}
	return "vr_" + jobID, "done", nil
}

func batchSeed(t *testing.T, db *sql.DB) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = db.Exec(`INSERT INTO accounts(id,email,created_at,updated_at) VALUES('acc_b','b@test.local',?,?) ON CONFLICT DO NOTHING`, now, now)
	_, _ = db.Exec(`INSERT INTO resume_history(id,account_id,dig_id,source,parent_id,full_text,text_hash,position,created_at)
		VALUES('hist_b','acc_b','','upload','','Master resume text','h','Backend Engineer',?) ON CONFLICT DO NOTHING`, now)
	_, _ = db.Exec(`INSERT INTO review_assets(id,account_id,history_id,created_at) VALUES('ra_b','acc_b','hist_b',?) ON CONFLICT DO NOTHING`, now)
	for i, id := range []string{"jb1", "jb2", "jb3"} {
		_, _ = db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,location,remote,url,description,posted_at,fetched_at,last_seen_at,active,dedupe_hash,created_at)
			VALUES(?,?,?,?,?, 'Remote',1,'https://example.com/'||?,'', '','','',1,?,?)`, id, "greenhouse", id, "Acme", "Backend Engineer", id, id, now)
		_ = i
	}
}

func waitBatch(t *testing.T, svc *Service, account, id string) *Batch {
	t.Helper()
	for i := 0; i < 100; i++ {
		b, err := svc.GetBatch(account, id)
		if err == nil && b.Status == "completed" {
			return b
		}
		time.Sleep(20 * time.Millisecond)
	}
	b, _ := svc.GetBatch(account, id)
	return b
}

func TestBatchEnqueueRunCompleteAndApplications(t *testing.T) {
	svc, db := testSvc(t)
	batchSeed(t, db)
	svc.VariantGen = fakeVariantGen{}
	if err := svc.SetDirectionMaster("acc_b", "engineering", "hist_b"); err != nil {
		t.Fatalf("master: %v", err)
	}
	b, err := svc.CreateBatch(context.Background(), "acc_b", "engineering", []string{"jb1", "jb2"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitBatch(t, svc, "acc_b", b.ID)
	if done.Status != "completed" || len(done.Items) != 2 {
		t.Fatalf("batch=%+v", done)
	}
	for _, it := range done.Items {
		if it.Status != "variant_ready" || it.VariantID == "" {
			t.Fatalf("item=%+v", it)
		}
	}
	apps, _ := svc.ListApplications("acc_b", "variant_ready")
	if len(apps) != 2 {
		t.Fatalf("apps=%v", apps)
	}
	// 状态流转。
	if err := svc.SetApplicationStatus("acc_b", "jb1", "applied", "sent"); err != nil {
		t.Fatal(err)
	}
	apps, _ = svc.ListApplications("acc_b", "applied")
	if len(apps) != 1 {
		t.Fatalf("applied=%v", apps)
	}
}

func TestBatchQueueLimitAndCancel(t *testing.T) {
	svc, db := testSvc(t)
	batchSeed(t, db)
	svc.VariantGen = fakeVariantGen{}
	// 人为占 3 个 queued，模拟队列满（不启动 worker）。
	now := time.Now().UTC().Format(time.RFC3339)
	for i := 0; i < 3; i++ {
		_, _ = db.Exec(`INSERT INTO job_batches(id,account_id,direction,job_ids_json,items_json,status,created_at,updated_at)
			VALUES(?,?,'engineering','[]','[]','queued',?,?)`, "qb"+string(rune('a'+i)), "acc_b", now, now)
	}
	if _, err := svc.CreateBatch(context.Background(), "acc_b", "engineering", []string{"jb1"}); err != ErrBatchQueueFull {
		t.Fatalf("队列满应 ErrBatchQueueFull，实际 %v", err)
	}
	// 直接插入 queued 后取消。
	_, _ = db.Exec(`INSERT INTO job_batches(id,account_id,direction,job_ids_json,items_json,status,created_at,updated_at)
		VALUES('qb_cancel','acc_b','engineering','["jb1"]','[{"job_id":"jb1","status":"todo"}]','queued',?,?)`, now, now)
	if err := svc.CancelBatch("acc_b", "qb_cancel"); err != nil {
		t.Fatal(err)
	}
	b, _ := svc.GetBatch("acc_b", "qb_cancel")
	if b.Status != "cancelled" {
		t.Fatalf("status=%s", b.Status)
	}
}
