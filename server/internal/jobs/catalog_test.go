package jobs

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func seedCatalogJobs(t *testing.T, db *sql.DB, n int) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("cat_%03d", i)
		if _, err := db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,location,remote,url,description,posted_at,fetched_at,last_seen_at,active,dedupe_hash,skills_json,visa_signal,created_at)
			VALUES(?,?,?,?,?,?,1,'https://x/','secret description',?,?,?,1,?,?, 'unknown',?)`,
			id, "greenhouse", id, "Acme", "Backend Engineer", "Remote", now, now, now, id, `["Go"]`, now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO job_direction_tags(job_id,tag) VALUES(?,?)`, id, "engineering"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCatalogExportImportRoundTripAndIdempotent(t *testing.T) {
	svc, db := testSvc(t)
	seedCatalogJobs(t, db, 100)
	var buf bytes.Buffer
	jobsN, tagsN, err := svc.ExportCatalog(&buf)
	if err != nil || jobsN != 100 || tagsN != 100 {
		t.Fatalf("export jobs=%d tags=%d err=%v", jobsN, tagsN, err)
	}
	if _, err := db.Exec(`DELETE FROM job_direction_tags`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM job_postings`); err != nil {
		t.Fatal(err)
	}
	added, tagsAdded, err := svc.ImportCatalog(bytes.NewReader(buf.Bytes()))
	if err != nil || added != 100 || tagsAdded != 100 {
		t.Fatalf("import jobs=%d tags=%d err=%v", added, tagsAdded, err)
	}
	var desc, skillsStr string
	var active int
	if err := db.QueryRow(`SELECT COALESCE(description,''),skills_json,active FROM job_postings WHERE id='cat_000'`).Scan(&desc, &skillsStr, &active); err != nil {
		t.Fatal(err)
	}
	if desc != "" || skillsStr != `["Go"]` || active != 1 {
		t.Fatalf("fields desc=%q skills=%q active=%d", desc, skillsStr, active)
	}
	// 重复导入幂等。
	added, tagsAdded, err = svc.ImportCatalog(bytes.NewReader(buf.Bytes()))
	if err != nil || added != 0 || tagsAdded != 0 {
		t.Fatalf("repeat import jobs=%d tags=%d err=%v", added, tagsAdded, err)
	}
}

func TestCatalogAutoImportEmptyDB(t *testing.T) {
	svc, db := testSvc(t)
	seedCatalogJobs(t, db, 100)
	var buf bytes.Buffer
	if _, _, err := svc.ExportCatalog(&buf); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "catalog_seed.ndjson.gz")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM job_direction_tags`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM job_postings`); err != nil {
		t.Fatal(err)
	}
	svc.CatalogSeedFile = path
	svc.StartCatalogImport()
	for i := 0; i < 100; i++ {
		var n int
		_ = db.QueryRow(`SELECT COUNT(1) FROM job_postings`).Scan(&n)
		if n == 100 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("空库未自动导入 catalog seed")
}
