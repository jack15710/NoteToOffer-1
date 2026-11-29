package jobs

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"
)

func TestJobDirectionTagsClassifier(t *testing.T) {
	cases := []struct {
		title  string
		skills string
		desc   string
		want   []string
	}{
		{"Backend Engineer", `["Go"]`, "Build services", []string{"engineering"}},
		{"前端开发工程师", `["React"]`, "负责前端页面", []string{"engineering"}},
		{"数据科学家", `["Python","ML"]`, "模型训练", []string{"engineering"}},
		{"DevOps Engineer", `["Kubernetes"]`, "运维平台", []string{"engineering"}},
		{"Security Engineer", `["IAM"]`, "安全合规", []string{"engineering"}},
		{"Growth Marketing Manager", `["SEO"]`, "品牌增长", []string{"marketing"}},
		{"内容营销", `["Content"]`, "市场推广", []string{"marketing"}},
		{"品牌经理", `["Brand"]`, "公关", []string{"marketing"}},
		{"市场运营", `["Growth"]`, "活动", []string{"marketing"}},
		{"SEO Specialist", `["Content"]`, "内容增长", []string{"marketing"}},
		{"行政助理", `["Excel"]`, "协调会议", []string{"admin"}},
		{"Executive Assistant", `["Calendar"]`, "行政支持", []string{"admin"}},
		{"运营专员", `["Operations"]`, "协调", []string{"admin"}},
		{"Office Manager", `["Admin"]`, "前台", []string{"admin"}},
		{"Coordinator", `["Admin"]`, "行政协调", []string{"admin"}},
		{"Solutions Engineer", `["Go"]`, "客户方案", []string{"engineering"}},
		{"Marketing Operations", `["Marketo"]`, "营销运营", []string{"marketing", "admin"}},
	}
	for _, c := range cases {
		got := JobDirectionTags(c.title, c.skills, c.desc)
		if fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%q tags=%v，期望 %v", c.title, got, c.want)
		}
	}
}

func TestRebuildDirectionTagsAndQuery(t *testing.T) {
	svc, db := testSvc(t)
	now := time.Now().UTC().Format(time.RFC3339)
	insert := func(i int, title, skills, desc string) {
		id := fmt.Sprintf("tagjob_%03d", i)
		_, err := db.Exec(`INSERT INTO job_postings(id,source,source_job_id,company,title,location,remote,url,description,posted_at,fetched_at,last_seen_at,active,dedupe_hash,skills_json,created_at)
			VALUES(?,?,?,?,?,'Remote',1,'https://x/',''||?,'',?, ?,1,?,?,?)`,
			id, "greenhouse", id, "Acme", title, desc, now, now, id, skills, now)
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 50; i++ {
		insert(i, "Backend Engineer", `["Go"]`, "services")
	}
	for i := 50; i < 100; i++ {
		insert(i, "Marketing Manager", `["SEO"]`, "growth")
	}
	jobsN, tagsN, err := svc.RebuildDirectionTags(context.Background())
	if err != nil || jobsN != 100 || tagsN < 100 {
		t.Fatalf("rebuild jobs=%d tags=%d err=%v", jobsN, tagsN, err)
	}
	page, err := svc.Search(context.Background(), "acc", Filter{Direction: "engineering", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 50 || len(page.Items) == 0 {
		t.Fatalf("engineering total=%d items=%d", page.Total, len(page.Items))
	}
	page, _ = svc.Search(context.Background(), "acc", Filter{Direction: "marketing", Limit: 20})
	if page.Total != 50 {
		t.Fatalf("marketing total=%d", page.Total)
	}
}

func TestDirectionTagsConfigOverride(t *testing.T) {
	_, db := testSvc(t)
	raw := `{"engineering":["quantum"],"marketing":["seo"],"admin":["coordinator"]}`
	if _, err := db.Exec(`INSERT INTO config_items(key,value_json,updated_at) VALUES('jobs.direction_keywords',?,?)
		ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`, mustJSONString(raw), time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if got := JobDirectionTags("Quantum Engineer", "", ""); len(got) != 0 {
		// 包级函数走内置词表；服务读取才走配置。
		t.Fatalf("内置分类不应识别 quantum: %v", got)
	}
	words := LoadDirectionKeywords(db)
	if len(words["engineering"]) != 1 || words["engineering"][0] != "quantum" {
		t.Fatalf("config words=%v", words)
	}
}

func mustJSONString(s string) string {
	b := []byte(s)
	// config_items 存 JSON 字符串（值本身是 JSON 文本）
	out := make([]byte, 0, len(b)+2)
	out = append(out, '"')
	for _, c := range b {
		if c == '"' || c == '\\' {
			out = append(out, '\\')
		}
		out = append(out, c)
	}
	out = append(out, '"')
	return string(out)
}

var _ = sql.ErrNoRows
