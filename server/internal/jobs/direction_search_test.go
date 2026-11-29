package jobs

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func seedSearchJob(t *testing.T, db *sql.DB, id, company, title, loc string) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,location,remote,url,description,posted_at,fetched_at,last_seen_at,active,dedupe_hash,skills_json,created_at)
		VALUES(?,?,?,?,?,?,0,'https://x/','','',?, ?,1,?, '[]', ?)`,
		id, "greenhouse", id, company, title, loc, now, now, id, now)
	if err != nil {
		t.Fatal(err)
	}
}

func TestParseDirectionQueryCompanyLocationRole(t *testing.T) {
	svc, db := testSvc(t)
	seedSearchJob(t, db, "q1", "Stripe", "Backend Engineer", "San Francisco, CA")
	seedSearchJob(t, db, "q2", "Stripe", "Frontend Engineer", "Remote")
	seedSearchJob(t, db, "q3", "Figma", "Product Designer", "New York, NY")
	cases := []struct{ q, company, loc, role string }{
		{"Stripe backend", "Stripe", "", "backend"},
		{"remote frontend", "", "remote", "frontend"},
		{"Figma designer", "Figma", "", "designer"},
		{"san francisco backend", "", "san francisco", "backend"},
		{"Stripe San Francisco backend engineer", "Stripe", "san francisco", "backend engineer"},
	}
	for _, c := range cases {
		p := svc.ParseDirectionQuery(c.q)
		if p["company"] != c.company || p["location"] != c.loc || p["role"] != c.role {
			t.Errorf("%q parsed=%v，期望 company=%q loc=%q role=%q", c.q, p, c.company, c.loc, c.role)
		}
	}
}

func TestSearchDirectionPagePagination(t *testing.T) {
	svc, db := testSvc(t)
	for i := 0; i < 23; i++ {
		seedSearchJob(t, db, "pg"+string(rune('a'+i)), "Acme", "Backend Engineer", "Remote")
	}
	v, err := svc.SearchDirectionPage(context.Background(), "acc", "engineering", "Acme backend remote", 2, 10)
	if err != nil {
		t.Fatal(err)
	}
	if v["total"].(int) != 23 || v["page"].(int) != 2 || v["pages"].(int) != 3 || len(v["items"].([]Item)) != 10 {
		t.Fatalf("page=%v total=%v pages=%v items=%d", v["page"], v["total"], v["pages"], len(v["items"].([]Item)))
	}
}
