package jobs

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestSearchClosesRowsBeforeNestedQuery 回归 v7.1 连接池挂起（同类根因）：
// Search 先 Query job_postings（rows 持有连接），再调 savedMap/LoadH1BAliases 查库。
// 若 rows 在 defer 里等到函数返回才 Close，单连接池（MaxOpenConns(1)）下必然自锁；
// SQLite 池 4 / PG 池 10 下 C=4/10 并发同样会永久挂起。
// 用 1 连接池 + 4 并发 + 看门狗把“持 rows 再查库”钉死为测试失败。
func TestSearchClosesRowsBeforeNestedQuery(t *testing.T) {
	svc, db := testSvc(t)
	now := time.Now().UTC().Format(time.RFC3339)
	insert := func(id, company, title, desc, skills, posted string) {
		t.Helper()
		_, err := db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,location,remote,url,description,posted_at,fetched_at,active,dedupe_hash,skills_json,visa_signal,created_at)
			VALUES(?,?,?,?,?,'Remote',1,?,?,?,?,1,?,?, 'unknown', ?)`,
			id, "greenhouse", id, company, title, "https://example.com/"+id, desc, posted, now, id, skills, now)
		if err != nil {
			t.Fatal(err)
		}
	}
	insert("pool_job_1", "Stripe", "Backend Engineer", "Go Kubernetes PostgreSQL", `["Go","Kubernetes"]`, "2026-11-10T00:00:00Z")
	insert("pool_job_2", "Airbnb", "Data Scientist", "Python machine learning SQL", `["Python","SQL"]`, "2026-11-11T00:00:00Z")
	insert("pool_job_3", "Figma", "Product Designer", "Figma UX research", `["Figma","UX"]`, "2026-11-12T00:00:00Z")

	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	const workers = 4
	done := make(chan struct{}, workers)
	for i := 0; i < workers; i++ {
		go func(n int) {
			defer func() { done <- struct{}{} }()
			page, err := svc.Search(context.Background(), "acc_pool", Filter{Limit: 3})
			if err != nil {
				t.Errorf("Search #%d: %v", n, err)
				return
			}
			if len(page.Items) == 0 {
				t.Errorf("Search #%d: 空结果（期望 3 条 job_postings）", n)
			}
		}(i)
	}
	deadline := time.After(5 * time.Second)
	for i := 0; i < workers; i++ {
		select {
		case <-done:
		case <-deadline:
			t.Fatal(fmt.Sprintf("Search 在 MaxOpenConns(1) 下 5s 未完成：rows 未关闭就查 savedMap/H1B（连接池自锁，%d/%d 完成）", i, workers))
		}
	}
}
