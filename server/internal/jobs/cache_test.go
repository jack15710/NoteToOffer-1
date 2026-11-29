package jobs

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func cacheSeedJobs(t *testing.T, db *sql.DB, n int) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	for i := 0; i < n; i++ {
		id := "cachejob_" + string(rune('a'+i%26)) + string(rune('a'+i/26))
		_, err := db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,location,remote,url,description,posted_at,fetched_at,last_seen_at,active,dedupe_hash,skills_json,created_at)
			VALUES(?,?,?,?,?, 'Remote',1,'https://x/','','',?, ?,1,?,'[]',?)`,
			id, "greenhouse", id, "Acme", "Backend Engineer", now, now, id, now)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestCacheHitDoesNotRecomputeAndTTL(t *testing.T) {
	svc, db := testSvc(t)
	cacheSeedJobs(t, db, 25)
	key := normalizeCacheKey("engineering", "", "")
	ids, total, err := svc.getOrBuildPage(context.Background(), key, 0)
	if err != nil || len(ids) != 10 || total != 25 {
		t.Fatalf("build ids=%d total=%d err=%v", len(ids), total, err)
	}
	// 篡改缓存内容；未过期时命中应原样返回，不重算。
	_, _ = db.Exec(`UPDATE job_listing_cache SET job_ids_json='["sentinel"]' WHERE cache_key=? AND page=0`, key)
	ids, _, _ = svc.getOrBuildPage(context.Background(), key, 0)
	if len(ids) != 1 || ids[0] != "sentinel" {
		t.Fatalf("应命中旧缓存，got %v", ids)
	}
	// 过期：先返回旧值，再后台刷新。
	old := time.Now().UTC().Add(-25 * time.Hour).Format(time.RFC3339)
	_, _ = db.Exec(`UPDATE job_listing_cache SET computed_at=? WHERE cache_key=? AND page=0`, old, key)
	ids, _, _ = svc.getOrBuildPage(context.Background(), key, 0)
	if len(ids) != 1 || ids[0] != "sentinel" {
		t.Fatalf("过期应返回旧值，got %v", ids)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		var at string
		_ = db.QueryRow(`SELECT computed_at FROM job_listing_cache WHERE cache_key=? AND page=0`, key).Scan(&at)
		if at != old {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("过期后未触发后台刷新")
}

func TestRefreshDailyCachesCoversDefaultsAndCustom(t *testing.T) {
	svc, db := testSvc(t)
	cacheSeedJobs(t, db, 15)
	if err := svc.AddDirectionWithFilters("acc", "custom", "", "", true); err != nil {
		t.Fatal(err)
	}
	n, err := svc.RefreshDailyCaches(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n != (3+1)*5 {
		t.Fatalf("刷新页数=%d，期望 20", n)
	}
	var cnt int
	_ = db.QueryRow(`SELECT COUNT(*) FROM job_listing_cache`).Scan(&cnt)
	if cnt != 20 {
		t.Fatalf("cache rows=%d", cnt)
	}
	// 自定义方向 key 存在。
	var key string
	_ = db.QueryRow(`SELECT cache_key FROM job_listing_cache WHERE cache_key LIKE 'custom|%' LIMIT 1`).Scan(&key)
	if key == "" {
		t.Fatal("自建方向未刷新")
	}
}

func TestDirectionCachedPageAndQRealtime(t *testing.T) {
	svc, db := testSvc(t)
	cacheSeedJobs(t, db, 12)
	v, ok, err := svc.CachedDirectionPage(context.Background(), "acc", "engineering", 1, 10)
	if err != nil || !ok || v["total"].(int) != 12 {
		t.Fatalf("cached page ok=%v err=%v v=%v", ok, err, v)
	}
	before := 0
	_ = db.QueryRow(`SELECT COUNT(*) FROM job_listing_cache`).Scan(&before)
	if _, err := svc.SearchDirectionPage(context.Background(), "acc", "engineering", "Acme backend", 1, 10); err != nil {
		t.Fatal(err)
	}
	after := 0
	_ = db.QueryRow(`SELECT COUNT(*) FROM job_listing_cache`).Scan(&after)
	if after != before {
		t.Fatalf("q 搜索不应写缓存: before=%d after=%d", before, after)
	}
}
